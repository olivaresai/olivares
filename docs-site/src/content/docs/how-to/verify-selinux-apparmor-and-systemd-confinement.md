---
title: "Verify SELinux, AppArmor, and systemd confinement"
description: >-
  Verify SELinux enforcing mode and targeted policy domains, Ubuntu AppArmor
  user-namespace profiles, systemd service hardening directives, and non-root
  filesystem boundaries for Linux package installations of Olivares AI.
---

**Edition:** The packaged non-root `olivares` service account, hardened `olivares.service` systemd unit, `olivares-selinux` targeted SELinux policy package (`olivares` module), Ubuntu AppArmor `olivares-engine` user-namespace profile, per-session Landlock and Linux namespace confinement, and `olivares doctor` confinement checks are included in **Olivares AI Community** and every higher edition. **Olivares AI Engineer** and **Olivares AI Business** keep the same Linux host confinement model while adding managed runtime, governance, and compliance capabilities (and Business adds FIPS/STIG container artifacts, SIEM/WORM audit export, and posture export). **Olivares AI Enterprise** (contract) covers air-gapped package mirroring, multiple legal entities, and multiple active instances. On the Olivares AI Server appliance, `olivares-appliance-selinux` (`olivares_appliance` module) accompanies `olivares-selinux` to confine appliance-specific services and port records.

## How Olivares AI separates confinement observation from deny-closed enforcement

Verifying Linux host confinement requires distinguishing between what administrators *inspect* out of band and what the kernel and engine *enforce* when a boundary is violated:

- **Out-of-band observation:** Running `sudo olivares doctor`, `systemctl show olivares`, `ps -eZ`, `semodule -lfull`, `getsebool`, `aa-status`, `stat`, and `ausearch -m AVC` inspects host confinement state, SELinux contexts, AppArmor profiles, systemd properties, and kernel denials without modifying agent or console traffic.
- **Deny-closed enforcement:** Under enforcing SELinux, the engine (`olivares_t`) and its child domains (`olivares_tool_t`, `olivares_cmd_t`, `olivares_terminal_t`, `olivares_container_hook_t`, `olivares_container_relay_t`) are restricted by kernel Mandatory Access Control (with MCS isolation on `olivares_tool_t` and `olivares_cmd_t`). Before launching any agent tool or stdio MCP server, the engine strips `CAP_NET_BIND_SERVICE` and applies per-session Landlock and Linux namespaces; on a kernel without Landlock (or without the required namespaces), session startup **denies closed** rather than running unconfined. Similarly, engine-backed enforcement hooks such as Claude Code hooks deny closed when the engine is unreachable.

## Edition boundaries

| Capability | Community | Engineer | Business | Enterprise (contract) |
|---|---|---|---|---|
| Packaged non-root `olivares` user, hardened `olivares.service` unit, `olivares-selinux` targeted policy, Ubuntu AppArmor `olivares-engine` profile, per-session Landlock + namespaces, `sudo olivares doctor` confinement checks | Yes | Yes | Yes | Yes |
| Local trace/metrics views, managed MCP secret binding, person-level session-secret grants | No | Yes | Yes | Yes |
| FIPS/STIG container artifacts, OpenSCAP harness, SIEM/WORM audit export, posture export | No | No | Yes | Yes |
| Air-gapped offline mirrors, multiple legal entities, multiple active instances | No | No | No | Yes |

## Linux confinement layers at a glance

| Layer | Packaged artifact or unit | Enforced boundary | Distro scope |
|---|---|---|---|
| **SELinux targeted policy** | `olivares-selinux` (`olivares` CIL module, priority 200) | Confines `/usr/bin/olivares` (`olivares_exec_t` → `olivares_t`), agent tools (`olivares_tool_t`), commands (`olivares_cmd_t`), terminals (`olivares_terminal_t`), and data paths (`/var/lib/olivares`, `/etc/olivares`, `/run/olivares`) | RHEL-family, Fedora, AlmaLinux, openSUSE Leap |
| **AppArmor profile** | `/etc/apparmor.d/usr.bin.olivares` (`packaging/apparmor/olivares-engine.conf`) | Permits `userns` for `/usr/bin/olivares` on hosts with restricted unprivileged user namespaces without granting host capabilities | Ubuntu / Debian hosts with AppArmor userns restriction |
| **Document converter profile** | `/etc/apparmor.d/olivares-documents` (package `olivares-documents`); `olivares_documents_t` in the SELinux policy | Keeps the document converter to reading its own Python, the system's libraries and fonts: no writing, network, other program, home or server data | Ubuntu / Debian hosts with AppArmor; SELinux hosts |
| **systemd unit hardening** | `/usr/lib/systemd/system/olivares.service` | Non-root `olivares:olivares`, `NoNewPrivileges=true`, `CAP_NET_BIND_SERVICE` only (dropped for children), `ProtectSystem=full`, `PrivateDevices=true` + `/dev/net/tun`, `RestrictNamespaces`, `@system-service` syscall filter with `SystemCallErrorNumber=EPERM`, `UMask=0027` | `.deb` and `.rpm` hosts running systemd |
| **Per-session Landlock & namespaces** | Applied in-process before tool/MCP `exec` | Restricts each session's writes to its session workspace, tool home, and temporary directory; isolates user, network, mount, PID, and IPC namespaces; denies access to `/var/lib/olivares` core files and `/etc/olivares` | All Linux hosts with Landlock-capable kernels |
| **Non-root filesystem custody** | Post-install maintainer scripts (`postinstall.sh`) | `/var/lib/olivares` owned by `olivares:olivares` (`0750`), `/etc/olivares/olivares.env` owned by `root:olivares` (`0640`), `/var/lib/olivares-package` owned by `root` | `.deb`, `.rpm`, and `.apk` (OpenRC) packages |

:::note[Alpine Linux and OpenRC]
The `.apk` package runs under OpenRC as the unprivileged `olivares` account and preserves filesystem custody (`/var/lib/olivares`, `/etc/olivares/olivares.env`, `/var/log/olivares.log`), but systemd sandbox directives do not apply under OpenRC.
:::

## Prerequisites

- A Linux host with Olivares AI installed from official `.rpm`, `.deb`, or `.apk` packages (see [Install from Linux packages](/how-to/install-from-packages/)).
- Root or `sudo` privileges to inspect system units, SELinux policy store, AppArmor status, and `/var/lib/olivares` ownership.
- On SELinux targeted-policy hosts: `policycoreutils`, `policycoreutils-python-utils`, `container-selinux`, `passt-selinux`, and `olivares-selinux` installed.

## Step 1: Run `olivares doctor` as root

On a packaged installation, always run `olivares doctor` with `sudo` so it inspects the system installation (`/var/lib/olivares`, `/usr/lib/systemd/system/olivares.service`, SELinux state, and host firewall) rather than your personal user directory:

```bash
sudo olivares doctor
```

Review the confinement-related checks in the output:

| Doctor check | What it verifies |
|---|---|
| `selinux-confinement` | Whether the running engine process is confined in `olivares_t` on an SELinux host |
| `selinux-policy` | Whether the installed `olivares-selinux` policy module is loaded and current |
| `selinux-tool-home-check` | Whether tool-home directories carry the expected `olivares_tool_home_t` / `olivares_tool_homes_t` labels |
| `selinux-named-homes` | Whether per-person named home directories under `/var/lib/olivares` are labeled for SELinux |
| `session-confinement` | Whether Landlock and required Linux namespaces are available for session launches |
| `document-converter-confinement` | Whether the document converter runs under its AppArmor profile or in its SELinux domain; without it the check warns and conversion keeps working |
| `service-unit` / `service-overrides` | Whether `olivares.service` is active and whether drop-in overrides alter confinement |
| `service-syscall-errno` | Whether `SystemCallErrorNumber=EPERM` is preserved so filtered syscalls return `EPERM` instead of killing shells |
| `service-account` / `ownership` / `data-directory` | Whether `olivares:olivares` exists and owns `/var/lib/olivares` with safe permissions |

## Step 2: Verify SELinux enforcing mode, domains, booleans, and labels

On RHEL, AlmaLinux, Fedora, or openSUSE Leap hosts running SELinux targeted policy:

1. **Confirm SELinux is enforcing and the `olivares` module is loaded:**

   ```bash
   getenforce
   sudo semodule -lfull | grep -E 'olivares'
   ```

   `getenforce` must report `Enforcing`, and `semodule -lfull` must list the `olivares` module (at priority `200`, installed as CIL from `/usr/share/selinux/packages/targeted/olivares.cil.bz2`). On an Olivares AI Server appliance, `olivares_appliance` is also listed.

2. **Verify the running engine domain and file contexts:**

   ```bash
   ps -eZ | grep -E 'olivares'
   ls -Zd /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares
   ```

   Expected contexts:
   - Running engine process: `system_u:system_r:olivares_t:s0`
   - `/usr/bin/olivares`: `olivares_exec_t`
   - `/etc/olivares`: `olivares_etc_t` (with `/etc/olivares/trust` as `olivares_trust_t` and `/etc/olivares/netfolders` as `olivares_netfolder_cred_t`)
   - `/var/lib/olivares`: `olivares_var_lib_t` (with `/var/lib/olivares/workspaces` and `session-workspaces` as `olivares_workspace_t`, `/var/lib/olivares/tools` as `olivares_tool_exec_t`, and `/var/lib/olivares/backups` as `olivares_backups_t`)
   - `/run/olivares`: `olivares_engine_tmp_t`

3. **Check Olivares SELinux booleans:**

   ```bash
   getsebool olivares_engine_bind_http olivares_engine_connect_local_models olivares_operate_runtime
   ```

   On standalone RPM installs, `olivares_engine_bind_http` and `olivares_engine_connect_local_models` default to `on` (so the engine can bind port `8443` and reach local model runtimes on `1234`, `8000`, `8080` without altering base policy port records), while `olivares_operate_runtime` defaults to `off`. On an Olivares AI Server appliance, `olivares-appliance-selinux` assigns dedicated port types and turns the first two booleans `off`.

4. **Audit recent AVC denials:**

   ```bash
   sudo ausearch -m AVC,USER_AVC -ts recent 2>/dev/null | grep -i olivares || echo "No recent Olivares AVC denials"
   ```

## Step 3: Verify AppArmor user-namespace profile on Ubuntu and Debian

Ubuntu 24.04+ and hardened Debian kernels restrict unprivileged user namespaces (`kernel.apparmor_restrict_unprivileged_userns=1`). The `.deb` package ships the `olivares-engine` AppArmor profile (`abi <abi/4.0>`) for `/usr/bin/olivares`, which permits `userns` for session sandboxes without granting any host capability or weakening the global sysctl.

1. **Check the sysctl and loaded AppArmor profile:**

   ```bash
   sysctl kernel.apparmor_restrict_unprivileged_userns 2>/dev/null || true
   sudo aa-status | grep -E 'olivares|profiles are'
   ```

2. **Confirm `/usr/bin/olivares` is attached to `olivares-engine`:**

   ```bash
   cat /proc/$(pidof olivares | awk '{print $1}')/attr/apparmor/current
   ```

   The output should report `olivares-engine (unconfined)` (meaning the profile uses `flags=(unconfined)` solely to permit `userns` while relying on systemd, Landlock, and namespaces for confinement). Site-specific overrides belong in `/etc/apparmor.d/local/usr.bin.olivares` so package upgrades preserve them.

## Step 4: Verify systemd hardening directives

Inspect the effective runtime properties of `olivares.service`:

```bash
systemctl show olivares \
  -p User -p Group -p NoNewPrivileges -p CapabilityBoundingSet -p AmbientCapabilities \
  -p ProtectSystem -p ProtectHome -p PrivateTmp -p PrivateDevices -p DeviceAllow \
  -p ProtectClock -p ProtectKernelModules -p ProtectControlGroups \
  -p RestrictNamespaces -p RestrictSUIDSGID -p RestrictRealtime -p LockPersonality \
  -p MemoryDenyWriteExecute -p SystemCallArchitectures -p SystemCallErrorNumber -p UMask
```

Verify that the key confinement settings match the packaged unit:

- `User=olivares`, `Group=olivares`, `NoNewPrivileges=yes`, `UMask=0027`
- `CapabilityBoundingSet=cap_net_bind_service` and `AmbientCapabilities=cap_net_bind_service` (allows binding ports below 1024 such as `443` via `olivares port set 443`; the engine strips this capability before launching any child process)
- `ProtectSystem=full`, `PrivateDevices=yes` with `DeviceAllow=/dev/net/tun rw` (required by `pasta`/`slirp4netns` for session network namespaces)
- `ProtectClock=yes`, `ProtectKernelModules=yes`, `ProtectControlGroups=yes`
- `RestrictNamespaces=user net mnt pid ipc uts`
- `RestrictSUIDSGID=yes`, `RestrictRealtime=yes`, `LockPersonality=yes`, `SystemCallArchitectures=native`, `SystemCallErrorNumber=EPERM`

:::caution[Do not add `ProtectKernelTunables=true` or `ProtectKernelLogs=true` via drop-in]
Both directives bind-mount over entries under `/proc`. When any entry of the engine's `/proc` is covered, the Linux kernel refuses to mount a private `/proc` inside multi-user session namespaces, causing sessions to fail to start. The packaged unit already protects `/sys/fs/bpf`, `/sys/kernel/debug`, and `/sys/kernel/tracing` via `ReadOnlyPaths=`, hides `/dev/kmsg` via `PrivateDevices=true`, and blocks `syslog` via `SystemCallFilter=`. Similarly, `ProtectHome=false`, `PrivateTmp=false`, and `MemoryDenyWriteExecute=false` are intentional so operator-selected session folders and Node/V8 JIT runtimes work while per-session Landlock enforces filesystem boundaries.
:::

To review systemd's overall exposure score (remembering that `ProtectHome`, `PrivateTmp`, and `MemoryDenyWriteExecute` are intentionally delegated to per-session Landlock):

```bash
systemd-analyze security olivares
```

## Step 5: Verify non-root filesystem boundaries and custody

Check ownership and permissions on every packaged directory and configuration file:

```bash
stat -c '%a %U:%G %n' \
  /var/lib/olivares \
  /etc/olivares \
  /etc/olivares/olivares.env \
  /run/olivares \
  /var/lib/olivares-package 2>/dev/null
```

Expected posture:

| Path | Expected mode | Expected owner:group | Purpose |
|---|---|---|---|
| `/var/lib/olivares` | `750` | `olivares:olivares` | Engine data directory (database, keys, workspaces); root maintainer scripts never `chown`/`chmod` recursively inside it |
| `/etc/olivares/olivares.env` | `640` | `root:olivares` | Environment overrides (`OLIVARES_EXTRA_ARGS`, TLS paths); readable by engine, writable only by `root` |
| `/run/olivares` | `755` | `olivares:olivares` | Runtime directory created by systemd; holds non-secret `console.json` and `tls.crt` for `olivares login`, while each session proxy uses a `0700` subdirectory |
| `/var/lib/olivares-package` | `755` or `700` | `root:root` | Root-owned package state separated from service-account custody |

Confirm that the service account has no interactive login shell:

```bash
getent passwd olivares
```

## Operational troubleshooting

| Symptom | Cause | Action |
|---|---|---|
| `olivares doctor` fails `selinux-confinement` or `ps -eZ` shows `unconfined_service_t` | `olivares-selinux` is not installed, or `/usr/bin/olivares` lost its `olivares_exec_t` label | Install `olivares-selinux`, run `sudo restorecon -Rv /usr/bin/olivares /etc/olivares /var/lib/olivares /run/olivares`, and restart `olivares`. |
| Sessions fail to start on Ubuntu 24.04+ with `EPERM` creating user namespaces | `kernel.apparmor_restrict_unprivileged_userns=1` is active and `olivares-engine` AppArmor profile is not loaded | Reload the profile with `sudo apparmor_parser -r /etc/apparmor.d/usr.bin.olivares` and restart `olivares`. |
| Sessions fail to start after adding a systemd drop-in override | Drop-in enabled `ProtectKernelTunables=true`, `ProtectKernelLogs=true`, or `ProtectSystem=strict` without `ReadWritePaths=` | Inspect with `systemctl cat olivares`, remove the incompatible `/proc`-masking directive, run `sudo systemctl daemon-reload`, and restart `olivares`. |
| Interactive terminals or tools exit immediately with `SIGSYS` | A drop-in removed `SystemCallErrorNumber=EPERM` or narrowed `SystemCallFilter=` | Restore `SystemCallErrorNumber=EPERM` and confirm `sudo olivares doctor` passes `service-syscall-errno`. |
| `olivares doctor` reports `session-confinement` failure for Landlock | Host kernel does not support Landlock (or Landlock is disabled in boot parameters) | Enable `landlock` in the kernel LSM list (`lsm=...,landlock`) or move to a Landlock-capable Linux kernel; Olivares AI denies session starts closed rather than running without confinement. |
| Service fails to start after manual edits to `/etc/olivares/olivares.env` | File permissions or group ownership prevent `olivares` from reading it | Run `sudo chown root:olivares /etc/olivares/olivares.env && sudo chmod 0640 /etc/olivares/olivares.env` and restore SELinux context with `sudo restorecon /etc/olivares/olivares.env`. |

## Related pages

- [Install from Linux packages](/how-to/install-from-packages/)
- [Change the port and TLS certificate](/how-to/change-port-and-certificate/)
- [Self-hosting guide](/how-to/self-hosting/)
- [Security model](/explanation/security/security-model/)
- [Threat model](/explanation/security/threat-model/)
- [Configuration reference](/reference/configuration/)
- [CLI reference](/reference/cli/)
