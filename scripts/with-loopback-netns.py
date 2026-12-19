#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Run a loopback-only command inside a private, non-root Linux network namespace.

Why this exists:
  Shared CI runner hosts running concurrent container jobs constantly create and
  destroy Docker/Podman veth and bridge interfaces. Each change emits a kernel
  NETLINK_ROUTE event in the host network namespace. Chromium's
  NetworkChangeNotifierLinux listens to those events and aborts in-flight HTTP
  fetches—even to 127.0.0.1 / localhost—with net::ERR_NETWORK_CHANGED. When a
  browser run fetches ES module chunks or holds an SSE stream over loopback, a
  single container interface event can drop the connection and fail the walk or
  journey. Concurrent runners also share Linux's ephemeral port range
  (32768-60999), so ephemeral bind(0) + (port + 1) pairs can collide with host
  outbound sockets.

How it works without root or setuid:
  1. The child calls unshare(CLONE_NEWUSER | CLONE_NEWNET) to create a private
     user + network namespace in which it holds CAP_NET_ADMIN and
     CAP_NET_BIND_SERVICE before execve.
  2. /proc/self/{setgroups,uid_map,gid_map} maps the caller's UID and GID 1:1
     so the child keeps its exact non-root identity (never UID 0).
  3. lo is brought UP via SIOCSIFFLAGS, and a static dummy0 interface with
     RFC 5737 TEST-NET-1 (192.0.2.1/24) is configured via NETLINK_ROUTE so
     Chromium reports navigator.onLine === true while seeing zero host route
     churn and zero external connectivity.
  4. Any UDP DNS nameserver listed in /etc/resolv.conf is bound on port 53
     inside the isolated namespace and passed back to the host-netns parent via
     SCM_RIGHTS so DNS-only checks (such as session egress policy hostname
     resolution) still work without exposing host interfaces or routes.
  5. os.execvp() launches the target command; because UID != 0, the kernel
     drops all effective/permitted capabilities automatically across execve.
  6. --address CIDR (repeatable) adds an IPv4 address to dummy0 before that
     drop, for a test that serves on an address the product does not refuse
     as reserved (a local Git source, for one). The address exists only inside
     this namespace, which has no route out. --address implies --require: it
     never runs in the host network namespace.

Usage:
  python3 -I scripts/with-loopback-netns.py [--require] [--address CIDR]... -- <command> [args...]
"""

from __future__ import annotations

import array
import ctypes
import errno
import fcntl
import ipaddress
import json
import os
import selectors
import signal
import socket
import struct
import sys
import time

CLONE_NEWUSER = 0x10000000
CLONE_NEWNET = 0x40000000

SIOCSIFFLAGS = 0x8914
IFF_UP = 0x1
IFF_LOOPBACK = 0x8
IFF_RUNNING = 0x40

NETLINK_ROUTE = 0
NLMSG_ERROR = 2
NLM_F_REQUEST = 0x1
NLM_F_ACK = 0x4
NLM_F_EXCL = 0x200
NLM_F_CREATE = 0x400

RTM_NEWLINK = 16
RTM_NEWADDR = 20

IFLA_IFNAME = 3
IFLA_LINKINFO = 18
IFLA_INFO_KIND = 1

IFA_ADDRESS = 1
IFA_LOCAL = 2

DUMMY_IFNAME = "dummy0"
DUMMY_IPV4 = "192.0.2.1"  # RFC 5737 TEST-NET-1: strictly non-routable.
DUMMY_PREFIXLEN = 24

DNS_UPSTREAM_TIMEOUT_S = 5.0
MAX_DNS_PACKET = 4096


class UnshareUnavailableError(OSError):
    """Raised when unprivileged user/network namespace creation or setup is unsupported or denied."""


def _nla(attr_type: int, payload: bytes) -> bytes:
    raw_len = 4 + len(payload)
    padded = (raw_len + 3) & ~3
    return struct.pack("=HH", raw_len, attr_type) + payload + b"\x00" * (padded - raw_len)


def _nl_send_ack(sock: socket.socket, msg_type: int, flags: int, seq: int, body: bytes) -> None:
    hdr = struct.pack("=IHHII", 16 + len(body), msg_type, flags, seq, 0)
    sock.send(hdr + body)
    resp = sock.recv(4096)
    if len(resp) < 20:
        raise OSError(errno.EIO, f"short netlink response ({len(resp)} bytes)")
    _, rtype, _, _, _ = struct.unpack_from("=IHHII", resp, 0)
    if rtype != NLMSG_ERROR:
        raise OSError(errno.EIO, f"unexpected netlink message type {rtype}")
    nl_err = struct.unpack_from("=i", resp, 16)[0]
    if nl_err != 0:
        code = -nl_err
        raise OSError(code, os.strerror(code))


def _bring_up_loopback() -> None:
    sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    try:
        ifreq = struct.pack("16sH22x", b"lo", IFF_UP | IFF_LOOPBACK | IFF_RUNNING)
        fcntl.ioctl(sock.fileno(), SIOCSIFFLAGS, ifreq)
    finally:
        sock.close()


def _add_loopback_address(ip: ipaddress.IPv4Address | ipaddress.IPv6Address) -> None:
    nl = socket.socket(socket.AF_NETLINK, socket.SOCK_RAW, NETLINK_ROUTE)
    try:
        nl.bind((0, 0))
        ifindex = socket.if_nametoindex("lo")
        flags = NLM_F_REQUEST | NLM_F_ACK | NLM_F_CREATE
        if isinstance(ip, ipaddress.IPv4Address):
            family = socket.AF_INET
            prefixlen = 32
        else:
            family = socket.AF_INET6
            prefixlen = 128
        raw = ip.packed
        ifaddr = struct.pack("=BBBBI", family, prefixlen, 0, 0, ifindex)
        addr_body = ifaddr + _nla(IFA_LOCAL, raw) + _nla(IFA_ADDRESS, raw)
        _nl_send_ack(nl, RTM_NEWADDR, flags, 1, addr_body)
    finally:
        nl.close()


def _setup_static_dummy() -> tuple[bool, str]:
    """Create and UP dummy0 with 192.0.2.1/24 so Chromium stays navigator.onLine=true."""
    nl = socket.socket(socket.AF_NETLINK, socket.SOCK_RAW, NETLINK_ROUTE)
    try:
        nl.bind((0, 0))
        flags = NLM_F_REQUEST | NLM_F_ACK | NLM_F_EXCL | NLM_F_CREATE
        linkinfo = _nla(IFLA_INFO_KIND, b"dummy\x00")
        ifinfo = struct.pack("=BBHiII", socket.AF_UNSPEC, 0, 0, 0, IFF_UP, IFF_UP)
        link_body = ifinfo + _nla(IFLA_IFNAME, DUMMY_IFNAME.encode() + b"\x00") + _nla(IFLA_LINKINFO, linkinfo)
        _nl_send_ack(nl, RTM_NEWLINK, flags, 1, link_body)

        ifindex = socket.if_nametoindex(DUMMY_IFNAME)
        addr_bytes = socket.inet_aton(DUMMY_IPV4)
        ifaddr = struct.pack("=BBBBI", socket.AF_INET, DUMMY_PREFIXLEN, 0, 0, ifindex)
        addr_body = ifaddr + _nla(IFA_LOCAL, addr_bytes) + _nla(IFA_ADDRESS, addr_bytes)
        _nl_send_ack(nl, RTM_NEWADDR, flags, 2, addr_body)
        return True, f"{DUMMY_IFNAME}={DUMMY_IPV4}/{DUMMY_PREFIXLEN}"
    except OSError as exc:
        return False, f"dummy0 unavailable ({exc}); lo only"
    finally:
        nl.close()


def parse_resolv_conf(text: str) -> list[str]:
    """Return unique IPv4/IPv6 nameserver addresses from resolv.conf contents."""
    out: list[str] = []
    seen: set[str] = set()
    for raw_line in text.splitlines():
        line = raw_line.split("#", 1)[0].split(";", 1)[0].strip()
        if not line:
            continue
        parts = line.split()
        if len(parts) < 2 or parts[0] != "nameserver":
            continue
        addr = parts[1]
        if "%" in addr:
            continue
        try:
            ip = ipaddress.ip_address(addr)
        except ValueError:
            continue
        norm = str(ip)
        if norm not in seen:
            seen.add(norm)
            out.append(norm)
    return out


def _read_host_nameservers(resolv_conf: str = "/etc/resolv.conf") -> list[str]:
    try:
        with open(resolv_conf, encoding="utf-8", errors="ignore") as fh:
            return parse_resolv_conf(fh.read())
    except OSError:
        return []


def _bind_dns_relays(nameservers: list[str], port: int) -> list[tuple[str, socket.socket]]:
    bound: list[tuple[str, socket.socket]] = []
    for addr in nameservers:
        ip = ipaddress.ip_address(addr)
        family = socket.AF_INET if isinstance(ip, ipaddress.IPv4Address) else socket.AF_INET6
        try:
            if not ip.is_loopback:
                _add_loopback_address(ip)
            sock = socket.socket(family, socket.SOCK_DGRAM)
            try:
                sock.bind((addr, port))
            except OSError:
                sock.close()
                raise
            bound.append((addr, sock))
        except OSError:
            continue
    return bound


def _add_dummy_address(network: ipaddress.IPv4Interface) -> None:
    """Add one more IPv4 address to dummy0 (the --address option)."""
    nl = socket.socket(socket.AF_NETLINK, socket.SOCK_RAW, NETLINK_ROUTE)
    try:
        nl.bind((0, 0))
        ifindex = socket.if_nametoindex(DUMMY_IFNAME)
        raw = network.ip.packed
        ifaddr = struct.pack("=BBBBI", socket.AF_INET, network.network.prefixlen, 0, 0, ifindex)
        body = ifaddr + _nla(IFA_LOCAL, raw) + _nla(IFA_ADDRESS, raw)
        _nl_send_ack(nl, RTM_NEWADDR, NLM_F_REQUEST | NLM_F_ACK | NLM_F_EXCL | NLM_F_CREATE, 1, body)
    finally:
        nl.close()


def enter_loopback_netns(addresses: tuple[ipaddress.IPv4Interface, ...] = ()) -> str:
    if sys.platform != "linux":
        raise UnshareUnavailableError(
            errno.ENOSYS, f"private network namespaces require Linux (got {sys.platform})"
        )

    uid = os.getuid()
    gid = os.getgid()
    libc = ctypes.CDLL(None, use_errno=True)
    if libc.unshare(CLONE_NEWUSER | CLONE_NEWNET) != 0:
        code = ctypes.get_errno()
        raise UnshareUnavailableError(code, os.strerror(code))

    try:
        with open("/proc/self/setgroups", "w", encoding="ascii") as fh:
            fh.write("deny\n")
        with open("/proc/self/uid_map", "w", encoding="ascii") as fh:
            fh.write(f"{uid} {uid} 1\n")
        with open("/proc/self/gid_map", "w", encoding="ascii") as fh:
            fh.write(f"{gid} {gid} 1\n")

        _bring_up_loopback()
    except OSError as exc:
        if exc.errno in (errno.EPERM, errno.EACCES):
            raise UnshareUnavailableError(exc.errno, exc.strerror or str(exc), exc.filename) from exc
        raise
    dummy_ok, dummy_note = _setup_static_dummy()
    if addresses and not dummy_ok:
        raise OSError(errno.ENODEV, f"--address needs dummy0: {dummy_note}")
    for network in addresses:
        _add_dummy_address(network)
        dummy_note += f", {DUMMY_IFNAME}+={network}"
    return f"lo UP, {dummy_note}"


def _send_control(sock: socket.socket, payload: dict[str, object], fds: list[int] | None = None) -> None:
    data = json.dumps(payload).encode("utf-8")
    ancdata = []
    if fds:
        ancdata.append((socket.SOL_SOCKET, socket.SCM_RIGHTS, array.array("i", fds)))
    sock.sendmsg([data], ancdata)


def _recv_control(sock: socket.socket, max_fds: int = 16) -> tuple[dict[str, object], list[int]]:
    fds = array.array("i")
    msg, ancdata, _, _ = sock.recvmsg(8192, socket.CMSG_SPACE(max_fds * fds.itemsize))
    for cmsg_level, cmsg_type, cmsg_data in ancdata:
        if cmsg_level == socket.SOL_SOCKET and cmsg_type == socket.SCM_RIGHTS:
            usable = len(cmsg_data) - (len(cmsg_data) % fds.itemsize)
            fds.frombytes(cmsg_data[:usable])
    if not msg:
        return {}, list(fds)
    return json.loads(msg.decode("utf-8")), list(fds)


def _run_parent_relay(
    child_pid: int,
    dns_sockets: list[tuple[str, int, socket.socket]],
) -> int:
    wake_r, wake_w = os.pipe()
    os.set_blocking(wake_r, False)
    os.set_blocking(wake_w, False)

    def _on_sigchld(_signum: int, _frame: object) -> None:
        try:
            os.write(wake_w, b"x")
        except OSError:
            pass

    def _forward_signal(signum: int, _frame: object) -> None:
        try:
            os.kill(child_pid, signum)
        except OSError:
            pass

    prev_sigchld = signal.signal(signal.SIGCHLD, _on_sigchld)
    prev_sigterm = signal.signal(signal.SIGTERM, _forward_signal)
    prev_sigint = signal.signal(signal.SIGINT, _forward_signal)

    sel = selectors.DefaultSelector()
    pending: dict[socket.socket, tuple[socket.socket, tuple[object, ...], float]] = {}

    try:
        sel.register(wake_r, selectors.EVENT_READ, ("wake", None))
        for ns_ip, upstream_port, ns_sock in dns_sockets:
            ns_sock.setblocking(False)
            sel.register(ns_sock, selectors.EVENT_READ, ("dns", (ns_ip, upstream_port)))

        while True:
            done_pid, status = os.waitpid(child_pid, os.WNOHANG)
            if done_pid == child_pid:
                return _status_to_exitcode(status)

            timeout = 1.0 if pending else None
            try:
                events = sel.select(timeout=timeout)
            except InterruptedError:
                continue

            now = time.monotonic()
            for key, _ in events:
                kind, meta = key.data
                if kind == "wake":
                    try:
                        os.read(wake_r, 4096)
                    except OSError:
                        pass
                elif kind == "dns":
                    ns_sock = key.fileobj
                    ns_ip, upstream_port = meta
                    assert isinstance(ns_sock, socket.socket)
                    try:
                        packet, client_addr = ns_sock.recvfrom(MAX_DNS_PACKET)
                    except OSError:
                        continue
                    try:
                        up_sock = socket.socket(ns_sock.family, socket.SOCK_DGRAM)
                        up_sock.setblocking(False)
                        up_sock.sendto(packet, (ns_ip, upstream_port))
                    except OSError:
                        try:
                            up_sock.close()
                        except Exception:
                            pass
                        continue
                    pending[up_sock] = (ns_sock, client_addr, now + DNS_UPSTREAM_TIMEOUT_S)
                    sel.register(up_sock, selectors.EVENT_READ, ("upstream", None))
                elif kind == "upstream":
                    up_sock = key.fileobj
                    assert isinstance(up_sock, socket.socket)
                    entry = pending.pop(up_sock, None)
                    try:
                        sel.unregister(up_sock)
                    except Exception:
                        pass
                    if entry is not None:
                        ns_sock, client_addr, _ = entry
                        try:
                            reply, _ = up_sock.recvfrom(MAX_DNS_PACKET)
                            ns_sock.sendto(reply, client_addr)
                        except OSError:
                            pass
                    up_sock.close()

            if pending:
                expired = [s for s, (_, _, deadline) in pending.items() if deadline <= now]
                for up_sock in expired:
                    pending.pop(up_sock, None)
                    try:
                        sel.unregister(up_sock)
                    except Exception:
                        pass
                    up_sock.close()
    finally:
        signal.signal(signal.SIGCHLD, prev_sigchld)
        signal.signal(signal.SIGTERM, prev_sigterm)
        signal.signal(signal.SIGINT, prev_sigint)
        for up_sock in list(pending):
            try:
                sel.unregister(up_sock)
            except Exception:
                pass
            up_sock.close()
        for _, _, ns_sock in dns_sockets:
            try:
                sel.unregister(ns_sock)
            except Exception:
                pass
            ns_sock.close()
        try:
            sel.unregister(wake_r)
        except Exception:
            pass
        sel.close()
        os.close(wake_r)
        os.close(wake_w)


def _status_to_exitcode(status: int) -> int:
    if os.WIFEXITED(status):
        return os.WEXITSTATUS(status)
    if os.WIFSIGNALED(status):
        return 128 + os.WTERMSIG(status)
    return 1


def parse_args(argv: list[str]) -> tuple[bool, list[str], tuple[ipaddress.IPv4Interface, ...]]:
    require = False
    addresses: list[ipaddress.IPv4Interface] = []
    i = 0
    while i < len(argv):
        arg = argv[i]
        if arg == "--require":
            require = True
            i += 1
        elif arg == "--address" or arg.startswith("--address="):
            value = arg.split("=", 1)[1] if "=" in arg else (argv[i + 1] if i + 1 < len(argv) else "")
            i += 1 if "=" in arg else 2
            try:
                addresses.append(ipaddress.IPv4Interface(value))
            except ValueError as exc:
                raise ValueError(f"--address wants an IPv4 CIDR such as 203.0.113.7/32: {exc}") from exc
            require = True
        elif arg == "--":
            i += 1
            break
        elif arg.startswith("-"):
            raise ValueError(f"unknown option: {arg}")
        else:
            break
    cmd = argv[i:]
    if not cmd:
        raise ValueError("usage: with-loopback-netns.py [--require] [--address CIDR]... -- <command> [args...]")
    return require, cmd, tuple(addresses)


def _run_in_child_netns(
    cmd: list[str],
    nameservers: list[str],
    dns_bind_port: int,
    dns_upstream_port: int,
    addresses: tuple[ipaddress.IPv4Interface, ...] = (),
) -> tuple[str, int]:
    """Fork child into isolated netns, relay DNS in parent, and return (mode, exitcode)."""
    parent_ctl, child_ctl = socket.socketpair(socket.AF_UNIX, socket.SOCK_STREAM)
    pid = os.fork()
    if pid == 0:
        parent_ctl.close()
        bound: list[tuple[str, socket.socket]] = []
        try:
            detail = enter_loopback_netns(addresses)
            bound = _bind_dns_relays(nameservers, dns_bind_port)
            _send_control(
                child_ctl,
                {
                    "status": "ok",
                    "detail": detail,
                    "nameservers": [addr for addr, _ in bound],
                },
                [sock.fileno() for _, sock in bound],
            )
            for _, sock in bound:
                sock.close()
            bound.clear()
            ack = child_ctl.recv(1)
            child_ctl.close()
            if ack != b"G":
                os._exit(1)
        except UnshareUnavailableError as exc:
            try:
                _send_control(
                    child_ctl,
                    {"status": "unshare_unavailable", "errno": exc.errno, "message": str(exc)},
                )
            except OSError:
                pass
            os._exit(1)
        except OSError as exc:
            status = "unshare_unavailable" if exc.errno in (errno.EPERM, errno.EACCES) else "setup_error"
            try:
                _send_control(
                    child_ctl,
                    {"status": status, "errno": exc.errno, "message": str(exc)},
                )
            except OSError:
                pass
            os._exit(1)
        finally:
            for _, sock in bound:
                sock.close()

        try:
            os.execvp(cmd[0], cmd)
        except OSError as exc:
            print(f"with-loopback-netns: exec {cmd[0]} failed: {exc}", file=sys.stderr)
            os._exit(127)

    child_ctl.close()
    try:
        info, fds = _recv_control(parent_ctl, max_fds=max(16, len(nameservers)))
    except OSError as exc:
        parent_ctl.close()
        os.waitpid(pid, 0)
        raise OSError(errno.EIO, f"control channel failed: {exc}") from exc

    status = info.get("status")
    if status == "unshare_unavailable":
        parent_ctl.close()
        os.waitpid(pid, 0)
        raise UnshareUnavailableError(info.get("errno") or errno.EPERM, str(info.get("message", "")))
    if status != "ok":
        parent_ctl.close()
        os.waitpid(pid, 0)
        raise OSError(info.get("errno") or errno.EIO, str(info.get("message", "unknown setup failure")))

    relayed_addrs = list(info.get("nameservers") or [])
    dns_sockets: list[tuple[str, int, socket.socket]] = []
    for addr, fd in zip(relayed_addrs, fds):
        ip = ipaddress.ip_address(addr)
        family = socket.AF_INET if isinstance(ip, ipaddress.IPv4Address) else socket.AF_INET6
        sock = socket.socket(family=family, type=socket.SOCK_DGRAM, fileno=fd)
        dns_sockets.append((addr, dns_upstream_port, sock))

    dns_note = f"dns_relay={','.join(relayed_addrs)}" if relayed_addrs else "dns_relay=none"
    detail = f"{info.get('detail', '')}, {dns_note}"
    print(f"with-loopback-netns: isolated network namespace active ({detail})", file=sys.stderr)

    parent_ctl.sendall(b"G")
    parent_ctl.close()
    return "isolated", _run_parent_relay(pid, dns_sockets)


EXIT_NETNS_SETUP_FAILED = 125


def main(
    argv: list[str],
    *,
    resolv_conf: str = "/etc/resolv.conf",
    dns_bind_port: int = 53,
    dns_upstream_port: int = 53,
) -> int:
    try:
        require, cmd, addresses = parse_args(argv)
    except ValueError as exc:
        print(f"with-loopback-netns: {exc}", file=sys.stderr)
        return 2

    if sys.platform != "linux":
        exc = UnshareUnavailableError(
            errno.ENOSYS, f"private network namespaces require Linux (got {sys.platform})"
        )
        if require:
            print(f"with-loopback-netns: ERROR: cannot isolate network namespace ({exc})", file=sys.stderr)
            return EXIT_NETNS_SETUP_FAILED
        print(
            f"::warning::with-loopback-netns: network namespace unavailable ({exc}); running in host network namespace",
            file=sys.stderr,
        )
        os.execvp(cmd[0], cmd)

    nameservers = _read_host_nameservers(resolv_conf)
    try:
        _, rc = _run_in_child_netns(cmd, nameservers, dns_bind_port, dns_upstream_port, addresses)
        return rc
    except UnshareUnavailableError as exc:
        if require:
            print(f"with-loopback-netns: ERROR: cannot isolate network namespace ({exc})", file=sys.stderr)
            return EXIT_NETNS_SETUP_FAILED
        print(
            f"::warning::with-loopback-netns: network namespace unavailable ({exc}); running in host network namespace",
            file=sys.stderr,
        )
        os.execvp(cmd[0], cmd)
        return 127
    except OSError as exc:
        print(f"with-loopback-netns: ERROR: failed to configure isolated network namespace ({exc})", file=sys.stderr)
        return EXIT_NETNS_SETUP_FAILED


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
