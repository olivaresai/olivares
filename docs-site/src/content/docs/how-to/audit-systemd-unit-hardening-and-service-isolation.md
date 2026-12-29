---
title: "Audit systemd unit hardening and service isolation"
description: >-
  Inspect and verify the Olivares AI systemd unit security posture, capability
  bounding sets, syscall filters, and per-session Linux confinement.
---

:::note[Edition]
Service-level `systemd` hardening and per-session Linux kernel confinement (Landlock, seccomp, user/network/mount/PID/IPC namespaces, and SELinux or AppArmor integration) are part of the security floor in **every edition** (Olivares AI Community, Engineer, and Business).
:::

When you install Olivares AI from `.deb`, `.rpm`, Arch packages, or `install-service.sh --system`, the server runs under a hardened `olivares.service` unit. Security and Linux operations teams often need to audit that unit against internal baselines (`systemd-analyze security`), confirm why specific directives are set as they are, and verify that per-session kernel confinement is active on the host. This guide provides the exact inspection commands, directive-by-directive verification table, and safe drop-in patterns.

## 1. Two layers of Linux isolation

Olivares AI isolates workloads at two distinct layers rather than relying on a single unit-wide sandbox:

1. **The service layer (`olivares.service`):** Confines the long-lived engine process under a dedicated `olivares` system user and group, strict umask, minimal capabilities, read-only OS paths, namespace restrictions, and a native syscall filter.
2. **The per-session layer (kernel confinement):** Before launching any agent tool, folder terminal, Git command, or stdio MCP server, the engine confines the child inside its own Linux user and network namespace behind a per-session proxy, applies a Landlock filesystem policy scoped to the session folder and tool home, and attaches a seccomp filter that blocks host Unix sockets and namespace escapes. On servers with two or more people, each session also receives its own PID and IPC namespace.

A failed namespace, seccomp, or Landlock setup refuses the session launch before the tool executes. On Alpine Linux, `.apk` packages run under OpenRC rather than `systemd`, so `systemd` unit directives do not apply there, while per-session kernel confinement remains enforced.

## 2. Inspect the live unit and host posture

Run these read-only commands on the Olivares AI host to capture the active unit definition, `systemd` exposure score, effective properties, and kernel confinement diagnostics:

```bash
# 1. Print the effective unit file plus any drop-in overrides
systemctl cat olivares.service

# 2. Evaluate the unit's systemd exposure score and per-control breakdown
systemd-analyze security olivares.service

# 3. Inspect exact effective values of key hardening directives
systemctl show olivares.service \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p ProtectSystem -p ProtectHome -p PrivateTmp \
  -p PrivateDevices -p DeviceAllow -p BindPaths \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p ReadOnlyPaths -p ReadWritePaths \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber \
  -p CapabilityBoundingSet -p AmbientCapabilities

# 4. Run Olivares AI's built-in host and confinement health check
olivares doctor
```

Use `systemctl show` as your source of truth for auditing: it reflects both the packaged unit and any local `/etc/systemd/system/olivares.service.d/*.conf` drop-in overrides.

## 3. Verify each shipped `systemd` hardening directive

Compare the output of `systemctl show olivares.service` against the shipped `olivares.service` baseline:

| Directive | Shipped value | Security purpose |
|---|---|---|
| `User` / `Group` | `olivares` / `olivares` | Runs the engine as a dedicated unprivileged service account |
| `UMask` | `0027` | Prevents world-readable files created by the service |
| `NoNewPrivileges` | `true` | Blocks privilege escalation via SUID/SGID binaries or file capabilities |
| `RestrictSUIDSGID` | `true` | Prevents creating SUID or SGID files and directories |
| `RestrictRealtime` | `true` | Blocks realtime scheduling classes |
| `LockPersonality` | `true` | Prevents changing the Linux execution domain |
| `ProtectSystem` | `full` | Mounts `/usr`, `/boot`, `/efi`, and `/etc` read-only while allowing operator-chosen session folders |
| `StateDirectory` / `StateDirectoryMode` | `olivares` / `0750` | Creates `/var/lib/olivares` with restricted permissions (`ReadWritePaths=/var/lib/olivares`) |
| `RuntimeDirectory` / `RuntimeDirectoryMode` | `olivares` / `0755` (packages) or `0700` (installer) | Ephemeral `/run/olivares` for per-session proxy sockets (`0700` per proxy) and non-secret `console.json` / `tls.crt` |
| `PrivateDevices` | `true` | Isolates `/dev` so physical host devices and `/dev/kmsg` are inaccessible |
| `BindPaths` / `DeviceAllow` | `-/dev/net/tun` / `/dev/net/tun rw` | Exposes only TUN read/write (no `mknod`) for user-mode `pasta` or `slirp4netns` session routing |
| `ProtectClock` | `true` | Prevents modifying the host hardware or system clock |
| `ProtectKernelModules` | `true` | Blocks loading or unloading kernel modules |
| `ProtectControlGroups` | `true` | Mounts `/sys/fs/cgroup` read-only |
| `ReadOnlyPaths` | `-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` | Keeps kernel BPF, debug, and tracing filesystems read-only |
| `RestrictNamespaces` | `user net mnt pid ipc uts` | Permits only the namespaces required by sessions, mount helpers, and `pasta`; denies all others |
| `SystemCallArchitectures` | `native` | Blocks foreign-architecture syscalls |
| `SystemCallFilter` | `@system-service` + Landlock + named helpers; `~@privileged @resources` | Allows Landlock setup and namespace-local helper calls while denying privileged and resource syscalls |
| `SystemCallErrorNumber` | `EPERM` | Returns `EPERM` on refused calls instead of killing ordinary shell/tool subprocesses with `SIGSYS` |
| `CapabilityBoundingSet` / `AmbientCapabilities` | `CAP_NET_BIND_SERVICE` | Allows binding ports below 1024 (such as `443`); dropped before spawning any session tool or shell |

Confirm that `CapabilityBoundingSet` holds only `CAP_NET_BIND_SERVICE` (and is empty for a user-level service). The engine retains `CAP_NET_BIND_SERVICE` only for its own listeners and clears it before starting any child process; combined with `NoNewPrivileges=true`, no agent tool, terminal shell, or Git command receives host capabilities.

## 4. Why specific controls are intentionally relaxed

Automated scanners such as `systemd-analyze security` flag several directives that Olivares AI leaves relaxed on purpose. Document these exceptions in your audit record alongside the compensating controls:

- **`ProtectHome=false` and `PrivateTmp=false`:** Operators frequently register workspaces under `/home` or use shared temporary paths. A unit-wide home or `/tmp` mask would hide operator-selected folders. Instead, Olivares AI applies a per-session **Landlock** policy before executing each tool or stdio MCP server, restricting writes to the session folder, tool home, and session temporary directory while blocking `/var/lib/olivares`, `/etc/olivares`, and the engine account's own credentials.
- **`MemoryDenyWriteExecute=false`:** Node.js and V8-based agent tools and MCP servers require writable-to-executable JIT memory pages. Enabling `MemoryDenyWriteExecute=true` breaks JIT-based runtimes.
- **No `ProtectKernelTunables=` and no `ProtectKernelLogs=`:** Both directives bind-mount over entries inside `/proc`. On Linux, the kernel refuses to let a session mount its own `/proc` when any entry of the parent's `/proc` is covered, which prevents sessions from starting on servers with two or more people. Their non-`/proc` protections are preserved explicitly: `/sys/fs/bpf`, `/sys/kernel/debug`, and `/sys/kernel/tracing` stay read-only via `ReadOnlyPaths=`, `/dev/kmsg` is absent under `PrivateDevices=true`, and `syslog` is excluded from `SystemCallFilter`.
- **`BindPaths=-/dev/net/tun` with `DeviceAllow=/dev/net/tun rw`:** Required so `pasta` or `slirp4netns` can attach a user-mode network stack inside each session's own network namespace (for non-HTTP traffic such as Git over SSH). Opening `/dev/net/tun` grants no host network privilege because the engine holds no host `CAP_NET_ADMIN`; `CAP_NET_ADMIN` exists only inside the session's user/network namespace.
- **No unit-wide `RestrictAddressFamilies=` override for sessions:** Rather than breaking legitimate local/IPv4/IPv6 listeners in the engine, session socket restrictions are enforced per session by the engine's seccomp filter, which denies `AF_UNIX` `socket` creation (blocking `ssh-agent`, `gpg-agent`, and the Docker socket) and non-IP socket families while permitting anonymous `socketpair` IPC.

## 5. Verify per-session Landlock, seccomp, SELinux, and AppArmor confinement

After auditing the `systemd` unit, verify the kernel-level confinement layers that protect every live session:

### Landlock and seccomp

1. Confirm the kernel supports Landlock ABI 3 or later (Linux 6.2+) so read-only workspace presets enforce file truncation protection:

```bash
uname -r
olivares doctor
```

2. Verify that the session seccomp and network boundary is active:
   - Every native session and folder terminal runs behind a per-session proxy that blocks host loopback (`127.0.0.0/8`, `::1`), link-local ranges (`169.254.0.0/16`, `fe80::/10`), cloud metadata endpoints (`169.254.169.254`, `fd00:ec2::254`, `fd00:ec2::23`, `fd20:ce::254`, `fd00:c1::a9fe:a9fe`, `fd00:a9fe:a9fe::1`, `fd00:42::42`, `100.100.100.200`, `168.63.129.16`, `192.0.0.192`), server interface addresses, and attached container bridges.
   - The session seccomp filter blocks `AF_UNIX` `socket` creation, `setns`, `unshare`, namespace `clone`/`clone3`, `ptrace`, `process_vm_readv`/`process_vm_writev`, `pidfd_getfd`, and `io_uring`.

### SELinux (RHEL, Fedora, Rocky, AlmaLinux, openSUSE Leap)

On distributions running SELinux in enforcing mode with the `olivares-selinux` targeted policy package, verify the policy module and running domain:

```bash
getenforce
semodule -l | grep olivares
ps -eZ | grep olivares
```

Confirm `getenforce` returns `Enforcing`, `olivares` is listed in loaded SELinux modules, and the main engine process runs in its confined domain rather than `unconfined_service_t`.

### AppArmor (Debian 13, Ubuntu 24.04+)

On AppArmor-enforcing hosts, verify AppArmor status and confirm that user-namespace profiles are loaded when running containerized deployments (where Debian 13 and Ubuntu 24.04+ restrict unprivileged user namespaces by default):

```bash
sudo aa-status | head -n 30
```

For Docker or Compose deployments on AppArmor hosts, follow the session seccomp and AppArmor profile instructions in [Docker deployment](/how-to/docker-deployment/).

## 6. Tighten the unit with a drop-in override

If your server keeps all workspaces under a single dedicated directory outside `/home` and `/tmp`, and you do not run JIT-based Node/V8 tools, you can tighten the unit further with a `systemd` drop-in override (`sudo systemctl edit olivares.service`):

```ini
[Service]
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/olivares /srv/olivares-workspaces
```

Apply and validate the override before restarting:

```bash
sudo systemd-analyze verify olivares.service
sudo systemctl daemon-reload
sudo systemctl restart olivares.service
olivares doctor
```

Do not add `ProtectKernelTunables=true` or `ProtectKernelLogs=true` on a multi-user host, and do not add `MemoryDenyWriteExecute=true` if your operators run Claude Code, Codex, or other Node/V8-based tools and MCP servers.

## Related

- [Harden a deployment](/how-to/security-hardening/): secure defaults, administrative step-up, mTLS for remote collectors, and off-box audit export.
- [Install from packages](/how-to/install-from-packages/): `.deb`, `.rpm`, Arch, and Alpine packaging details and SELinux policy behavior.
- [Docker deployment](/how-to/docker-deployment/): container seccomp and AppArmor profiles for session confinement.
- [Operate provider sessions](/how-to/operate-provider-sessions/): Landlock ABI requirements and read-only workspace presets.
- [Security model](/explanation/security/security-model/): trust boundaries, privilege separation, and cryptographic audit ledger guarantees.
