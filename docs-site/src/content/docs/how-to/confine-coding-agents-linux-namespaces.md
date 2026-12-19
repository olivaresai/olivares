---
title: "Confine coding agents with Linux namespaces"
description: >-
  How Olivares AI isolates every coding-agent session using Linux user, mount,
  and network namespaces, Landlock, seccomp-BPF, pasta/slirp4netns, SELinux, and
  AppArmor.
---

Running autonomous coding tools on a shared Linux host requires hard OS-level
boundaries between sessions, users, and the host engine. **Olivares AI
Community** includes full operating-system confinement for every session by
default - each user keeps a private home, and sessions are isolated from the host
and from other users.

## Confinement layers per session

Every Linux session launched by Olivares AI passes through a dedicated
confinement helper that stacks multiple kernel isolation primitives:

| Layer | Mechanism | What it blocks |
|---|---|---|
| **User and mount namespaces** | Fresh user and mount namespaces per session | Isolates filesystem visibility and user-ID mappings from the host and other sessions. |
| **Landlock LSM** | Kernel Landlock ruleset (Linux 5.13+) | Restricts filesystem access to explicit `ReadOnly`, `ReadWrite`, `Protect`, `Sealed`, and `NoDelete` grants (with `KeepWritable` exceptions such as `.git` lock-file renames). |
| **Capabilities and `no_new_privs`** | `PR_SET_NO_NEW_PRIVS` and dropped capability sets | Prevents privilege escalation via setuid binaries or retained Linux capabilities. |
| **Seccomp-BPF** | Syscall filter on `amd64` and `arm64` | Blocks `setns`, `unshare`, `ptrace`, `process_vm_readv`, `process_vm_writev`, `pidfd_getfd`, `io_uring_*`, `clone3`, x32 ABI calls, and unconnected `AF_UNIX` datagram socket pairs. |
| **Network namespace** | Isolated netns with `169.254.1.0/24` link-local addressing | Isolates session sockets from host loopback (`127.0.0.1`), cloud metadata (`169.254.169.254`), and `10.0.2.0/24`. |

## Network routing with `pasta` (`passt`) and `slirp4netns`

For sessions with network access, the engine attaches a user-mode network stack
over `/dev/net/tun` inside the session's network namespace:

- **`pasta` (from `passt`)** is preferred when installed. The engine runs it
  with `--no-map-gw` and no inbound port forwards (`-T`/`-U`).
- **`slirp4netns`** is used as a fallback if `pasta` is unavailable, launched
  with `--disable-host-loopback`.

Because host loopback is never mapped into the session namespace, an agent
cannot reach local databases or internal engine listeners directly. DNS queries
to `169.254.1.3` are relayed to the host's resolver, while HTTP(S) traffic
passes through the session egress proxy so provider keys stay on the server. In
offline mode, the session keeps an empty network namespace with no external
route.

## SELinux on EL 10, Fedora, and openSUSE

On RPM-based distributions running SELinux in `targeted` enforcing mode, the
`olivares-selinux` package installs the `olivares` policy module (at priority
200) alongside `container-selinux` and `passt-selinux`:

- Confines the Olivares AI engine, session helpers, terminals, AI tools, and
  data directories in dedicated domains without relabeling unrelated host
  services.
- Uses `passt-selinux` (`pasta_t`) so `pasta` can attach user-mode networking to
  session namespaces under enforcing mode.
- Exposes booleans such as `olivares_engine_bind_http` (port `8443`) and
  `olivares_engine_connect_local_models` (ports `1234`, `8000`, `8080`), both
  enabled by default.

Verify SELinux status on the host:

```bash
getenforce
semodule -l | grep -E 'olivares|passt'
```

## AppArmor on Ubuntu 24.04+ and Debian 13+

Ubuntu 24.04+ and newer Debian kernels restrict unprivileged user namespaces by
default. Olivares AI ships an AppArmor profile (`olivares-engine` for
`/usr/bin/olivares`) that grants `userns` to the engine's session sandbox while
leaving the host's global unprivileged user-namespace restriction intact.

Verify that the profile is loaded:

```bash
sudo aa-status | grep olivares-engine
```

## Verify host prerequisites

1. **Kernel Landlock:** run on Linux kernel 5.13 or later with `landlock`
   enabled in the kernel LSM list.
2. **TUN device:** ensure `/dev/net/tun` is present (and passed via
   `--device /dev/net/tun` if running the engine inside a container).
3. **User-mode network stack:** install `passt` (providing `pasta`) or
   `slirp4netns`.
4. **Mandatory Access Control:** keep SELinux `Enforcing` on EL 10 / Fedora /
   openSUSE, or keep the `olivares-engine` AppArmor profile active on Ubuntu
   24.04+ / Debian 13+.

## Related

- [Harden a deployment](/how-to/security-hardening/): secure defaults and
  approval gates.
- [Threat model](/explanation/security/threat-model/): assets, trust
  boundaries, and coverage tiers.
