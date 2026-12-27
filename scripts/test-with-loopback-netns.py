#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Tests for scripts/with-loopback-netns.py and its CI workflow wiring."""

from __future__ import annotations

import contextlib
import errno
import importlib.util
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import unittest
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "scripts" / "with-loopback-netns.py"
DRILLS_WORKFLOW = ROOT / ".github" / "workflows" / "drills-nightly.yml"
FIRST_USE_WORKFLOW = ROOT / ".github" / "workflows" / "console-first-use.yml"


def _load_module():
    spec = importlib.util.spec_from_file_location("with_loopback_netns", SCRIPT)
    assert spec is not None and spec.loader is not None
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


class WithLoopbackNetnsTests(unittest.TestCase):
    def test_parse_args(self) -> None:
        mod = _load_module()
        self.assertEqual(mod.parse_args(["--", "true"]), (False, ["true"], ()))
        self.assertEqual(
            mod.parse_args(["--require", "--", "bash", "-c", "echo hi"]),
            (True, ["bash", "-c", "echo hi"], ()),
        )
        require, cmd, addresses = mod.parse_args(
            ["--address", "198.51.100.7/32", "--address=203.0.113.9/24", "--", "true"]
        )
        self.assertTrue(require)
        self.assertEqual(cmd, ["true"])
        self.assertEqual([str(a) for a in addresses], ["198.51.100.7/32", "203.0.113.9/24"])
        with self.assertRaises(ValueError):
            mod.parse_args([])
        with self.assertRaises(ValueError):
            mod.parse_args(["--require", "--"])
        with self.assertRaises(ValueError):
            mod.parse_args(["--bogus", "true"])
        with self.assertRaises(ValueError):
            mod.parse_args(["--address", "not-an-address", "--", "true"])
        with self.assertRaises(ValueError):
            mod.parse_args(["--address"])

    def test_parse_resolv_conf(self) -> None:
        mod = _load_module()
        sample = """
        # systemd-resolved stub
        nameserver 127.0.0.53
        nameserver 1.1.1.1 ; inline comment
        nameserver 127.0.0.53
        nameserver ::1
        nameserver fe80::1%eth0
        nameserver not-an-ip
        search example.local
        """
        self.assertEqual(mod.parse_resolv_conf(sample), ["127.0.0.53", "1.1.1.1", "::1"])

    def test_require_refuses_when_unshare_denied(self) -> None:
        mod = _load_module()
        with (
            mock.patch.object(
                mod,
                "_run_in_child_netns",
                side_effect=mod.UnshareUnavailableError(errno.EPERM, "Operation not permitted"),
            ),
            mock.patch.object(mod.os, "execvp") as execvp,
        ):
            rc = mod.main(["--require", "--", "true"])
        self.assertEqual(rc, 125)
        execvp.assert_not_called()

    def test_fallback_runs_command_when_unshare_denied_without_require(self) -> None:
        mod = _load_module()
        stderr_buf = io.StringIO()
        with (
            mock.patch.object(
                mod,
                "_run_in_child_netns",
                side_effect=mod.UnshareUnavailableError(errno.EPERM, "Operation not permitted"),
            ),
            mock.patch.object(mod.os, "execvp", side_effect=SystemExit(0)) as execvp,
            contextlib.redirect_stderr(stderr_buf),
        ):
            with self.assertRaises(SystemExit) as ctx:
                mod.main(["--", "true"])
        self.assertEqual(ctx.exception.code, 0)
        execvp.assert_called_once_with("true", ["true"])
        self.assertIn("::warning::with-loopback-netns:", stderr_buf.getvalue())
        self.assertIn("running in host network namespace", stderr_buf.getvalue())

    def test_post_unshare_setup_failure_fails_closed_even_without_require(self) -> None:
        mod = _load_module()
        with (
            mock.patch.object(
                mod,
                "_run_in_child_netns",
                side_effect=OSError(errno.EINVAL, "loopback setup failed"),
            ),
            mock.patch.object(mod.os, "execvp") as execvp,
        ):
            rc = mod.main(["--", "true"])
        self.assertEqual(rc, 125)
        execvp.assert_not_called()

    def test_enter_loopback_netns_maps_post_unshare_permission_errors_to_unavailable(self) -> None:
        mod = _load_module()
        fake_libc = mock.MagicMock()
        fake_libc.unshare.return_value = 0

        def _open_uid_map_eperm(path: str, *args: object, **kwargs: object) -> io.StringIO:
            if path == "/proc/self/uid_map":
                raise PermissionError(errno.EPERM, "Operation not permitted", path)
            return io.StringIO()

        with (
            mock.patch.object(mod.sys, "platform", "linux"),
            mock.patch.object(mod.ctypes, "CDLL", return_value=fake_libc),
            mock.patch("builtins.open", side_effect=_open_uid_map_eperm),
        ):
            with self.assertRaises(mod.UnshareUnavailableError) as ctx:
                mod.enter_loopback_netns()
        self.assertEqual(ctx.exception.errno, errno.EPERM)

        def _open_gid_map_eacces(path: str, *args: object, **kwargs: object) -> io.StringIO:
            if path == "/proc/self/gid_map":
                raise PermissionError(errno.EACCES, "Permission denied", path)
            return io.StringIO()

        with (
            mock.patch.object(mod.sys, "platform", "linux"),
            mock.patch.object(mod.ctypes, "CDLL", return_value=fake_libc),
            mock.patch("builtins.open", side_effect=_open_gid_map_eacces),
        ):
            with self.assertRaises(mod.UnshareUnavailableError) as ctx:
                mod.enter_loopback_netns()
        self.assertEqual(ctx.exception.errno, errno.EACCES)

        with (
            mock.patch.object(mod.sys, "platform", "linux"),
            mock.patch.object(mod.ctypes, "CDLL", return_value=fake_libc),
            mock.patch("builtins.open", side_effect=lambda *_a, **_kw: io.StringIO()),
            mock.patch.object(
                mod,
                "_bring_up_loopback",
                side_effect=PermissionError(errno.EPERM, "SIOCSIFFLAGS Operation not permitted"),
            ),
        ):
            with self.assertRaises(mod.UnshareUnavailableError) as ctx:
                mod.enter_loopback_netns()
        self.assertEqual(ctx.exception.errno, errno.EPERM)

        with (
            mock.patch.object(mod.sys, "platform", "linux"),
            mock.patch.object(mod.ctypes, "CDLL", return_value=fake_libc),
            mock.patch("builtins.open", side_effect=lambda *_a, **_kw: io.StringIO()),
            mock.patch.object(
                mod,
                "_bring_up_loopback",
                side_effect=OSError(errno.EINVAL, "Invalid argument"),
            ),
        ):
            with self.assertRaises(OSError) as ctx:
                mod.enter_loopback_netns()
        self.assertNotIsInstance(ctx.exception, mod.UnshareUnavailableError)
        self.assertEqual(ctx.exception.errno, errno.EINVAL)

    @unittest.skipUnless(sys.platform == "linux", "Linux network namespaces only")
    def test_post_unshare_permission_error_falls_back_or_exits_125_with_require(self) -> None:
        mod = _load_module()
        cases = (
            PermissionError(errno.EPERM, "write /proc/self/uid_map: Operation not permitted"),
            PermissionError(errno.EACCES, "write /proc/self/gid_map: Permission denied"),
            PermissionError(errno.EPERM, "_bring_up_loopback: Operation not permitted"),
        )
        for err in cases:
            with self.subTest(err=err):
                stderr_buf = io.StringIO()
                with (
                    mock.patch.object(mod, "enter_loopback_netns", side_effect=err),
                    mock.patch.object(mod.os, "execvp", side_effect=SystemExit(0)) as execvp,
                    contextlib.redirect_stderr(stderr_buf),
                ):
                    with self.assertRaises(SystemExit) as ctx:
                        mod.main(["--", "true"])
                self.assertEqual(ctx.exception.code, 0)
                execvp.assert_called_once_with("true", ["true"])
                self.assertIn("::warning::with-loopback-netns:", stderr_buf.getvalue())
                self.assertIn("running in host network namespace", stderr_buf.getvalue())

                stderr_req = io.StringIO()
                with (
                    mock.patch.object(mod, "enter_loopback_netns", side_effect=err),
                    mock.patch.object(mod.os, "execvp") as execvp,
                    contextlib.redirect_stderr(stderr_req),
                ):
                    rc = mod.main(["--require", "--", "true"])
                self.assertEqual(rc, 125)
                execvp.assert_not_called()
                self.assertIn("cannot isolate network namespace", stderr_req.getvalue())

    def test_drills_nightly_wires_console_walk_through_loopback_netns(self) -> None:
        text = DRILLS_WORKFLOW.read_text(encoding="utf-8")
        start = text.index("console walk against a live engine")
        end = text.index("open/update tracking issue on any drill failure", start)
        block = text[start:end]
        self.assertIn("scripts/with-loopback-netns.py", block)
        self.assertNotIn("--require", block)
        self.assertIn("-eq 125", block)
        self.assertNotIn("127.0.0.1:18080", block)

    def test_console_first_use_wires_browser_journeys_through_loopback_netns(self) -> None:
        text = FIRST_USE_WORKFLOW.read_text(encoding="utf-8")
        for needle in (
            "scripts/console-first-use.sh",
            "scripts/web-e2e-demo.sh",
            "scripts/e2e-session-conversation.sh",
        ):
            self.assertIn(needle, text)
        self.assertGreaterEqual(text.count("scripts/with-loopback-netns.py"), 4)
        self.assertIn("OLIVARES_LOOPBACK_NETNS: '1'", text)
        self.assertIn("run: bash scripts/web-e2e-demo.sh", text)
        self.assertNotIn("--require", text)

        demo_script = (ROOT / "scripts" / "web-e2e-demo.sh").read_text(encoding="utf-8")
        self.assertIn("OLIVARES_LOOPBACK_NETNS", demo_script)
        self.assertIn("_OLIVARES_IN_LOOPBACK_NETNS", demo_script)
        self.assertIn('exec python3 -I "$ROOT/scripts/with-loopback-netns.py" -- bash "$ROOT/scripts/web-e2e-demo.sh"', demo_script)
        self.assertNotIn("--require", demo_script)

    @unittest.skipUnless(sys.platform == "linux", "Linux network namespaces only")
    def test_real_isolation_preserves_nonroot_uid_drops_caps_and_isolates_interfaces(self) -> None:
        probe = r"""
import json, os, socket
ifaces = sorted(name for _, name in socket.if_nameindex())
status = {}
with open("/proc/self/status", encoding="ascii") as fh:
    for line in fh:
        for key in ("Uid:", "Gid:", "CapEff:", "CapPrm:"):
            if line.startswith(key):
                status[key[:-1]] = line.split(":", 1)[1].strip()
srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
srv.bind(("127.0.0.1", 0))
srv.listen(1)
port = srv.getsockname()[1]
cli = socket.create_connection(("127.0.0.1", port), timeout=2)
conn, _ = srv.accept()
cli.close(); conn.close(); srv.close()
print(json.dumps({
    "uid": os.getuid(),
    "gid": os.getgid(),
    "ifaces": ifaces,
    "status": status,
}))
"""
        proc = subprocess.run(
            [sys.executable, "-I", str(SCRIPT), "--", sys.executable, "-I", "-c", probe],
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(proc.returncode, 0, f"stderr={proc.stderr}")
        if "running in host network namespace" in proc.stderr:
            self.skipTest(f"unprivileged userns unavailable here: {proc.stderr.strip()}")
        data = json.loads(proc.stdout)
        self.assertEqual(data["uid"], os.getuid())
        self.assertEqual(data["gid"], os.getgid())
        if os.getuid() != 0:
            self.assertEqual(data["status"]["CapEff"], "0000000000000000")
            self.assertEqual(data["status"]["CapPrm"], "0000000000000000")
        self.assertIn("lo", data["ifaces"])
        self.assertTrue(
            set(data["ifaces"]).issubset({"lo", "dummy0"}),
            f"host interfaces leaked into private netns: {data['ifaces']}",
        )

    @unittest.skipUnless(sys.platform == "linux", "Linux network namespaces only")
    def test_real_isolation_relays_udp_dns_to_host_nameserver(self) -> None:
        mod = _load_module()
        server_code = (
            "import socket, sys; "
            "s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); "
            "s.bind(('127.0.0.1', 0)); "
            "print(s.getsockname()[1], flush=True); "
            "s.settimeout(10.0); "
            "data, addr = s.recvfrom(4096); "
            "s.sendto(b'PONG:' + data, addr); "
            "print(data.decode('ascii'), flush=True)"
        )
        server = subprocess.Popen(
            [sys.executable, "-I", "-c", server_code],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        try:
            assert server.stdout is not None
            upstream_port = int(server.stdout.readline().strip())
            client_code = (
                "import socket, sys; "
                "s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); "
                "s.settimeout(3.0); "
                "s.sendto(b'QUERY42', ('127.0.0.1', 53)); "
                "resp, _ = s.recvfrom(4096); "
                "sys.exit(0 if resp == b'PONG:QUERY42' else 9)"
            )
            try:
                _, rc = mod._run_in_child_netns(
                    [sys.executable, "-I", "-c", client_code],
                    ["127.0.0.1"],
                    dns_bind_port=53,
                    dns_upstream_port=upstream_port,
                )
            except mod.UnshareUnavailableError as exc:
                self.skipTest(f"unprivileged userns unavailable here: {exc}")
            self.assertEqual(rc, 0)
            out, err = server.communicate(timeout=5)
            self.assertEqual(server.returncode, 0, f"mock server stderr={err}")
            self.assertEqual(out.strip(), "QUERY42")
        finally:
            if server.poll() is None:
                server.kill()
                server.wait()

    @unittest.skipUnless(sys.platform == "linux", "Linux network namespaces only")
    def test_added_address_is_on_dummy0_and_answers_inside(self) -> None:
        probe = r"""
import json, socket
srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
srv.bind(("198.51.100.7", 0))
srv.listen(1)
cli = socket.create_connection(srv.getsockname(), timeout=2)
conn, _ = srv.accept()
cli.close(); conn.close(); srv.close()
with open("/proc/net/route", encoding="ascii") as fh:
    routes = [line.split()[:3] for line in fh.readlines()[1:]]
print(json.dumps({"routes": routes}))
"""
        proc = subprocess.run(
            [sys.executable, "-I", str(SCRIPT), "--address", "198.51.100.7/32", "--",
             sys.executable, "-I", "-c", probe],
            capture_output=True,
            text=True,
            check=False,
        )
        if "cannot isolate network namespace" in proc.stderr:
            self.skipTest(f"unprivileged userns unavailable here: {proc.stderr.strip()}")
        self.assertEqual(proc.returncode, 0, f"stderr={proc.stderr}")
        self.assertIn("dummy0+=198.51.100.7/32", proc.stderr)
        routes = json.loads(proc.stdout)["routes"]
        self.assertFalse([r for r in routes if r[1] == "00000000"], routes)
        self.assertTrue(all(r[0] in {"lo", "dummy0"} and r[2] == "00000000" for r in routes), routes)

    @unittest.skipUnless(sys.platform == "linux", "Linux network namespaces only")
    def test_propagates_child_exit_code(self) -> None:
        proc = subprocess.run(
            [sys.executable, "-I", str(SCRIPT), "--", sys.executable, "-I", "-c", "raise SystemExit(42)"],
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(proc.returncode, 42, f"stderr={proc.stderr}")


if __name__ == "__main__":
    unittest.main()
