---
title: "Configure systemd service isolation and structured journald logging"
description: >-
  Enterprise playbook for hardening the Olivares AI systemd unit with drop-in
  overrides, least-privilege file permissions, seccomp and namespace isolation,
  and structured UTC logfmt and journald JSON pipelines.
---

## Executive summary

On packaged Linux deployments, Olivares AI runs as the `olivares.service` systemd unit under the dedicated `olivares` service account with `NoNewPrivileges=true`, a minimal `CAP_NET_BIND_SERVICE` capability set, `ProtectSystem=full`, namespace restrictions (`user net mnt pid ipc uts`), a seccomp filter with `SystemCallErrorNumber=EPERM`, and `UMask=0027`. The engine emits a single structured UTC logfmt format (`time=…Z level=… msg=…`) controlled by `OLIVARES_LOG_LEVEL` to stdout/stderr, which `systemd-journald` captures for structured JSON querying (`journalctl -o json`) and SIEM forwarding. Use drop-in overrides under `/etc/systemd/system/olivares.service.d/` and `/etc/olivares/olivares.env` so package upgrades never overwrite your site hardening.

## Architecture and prerequisites

The packaged unit separates immutable OS files, operator configuration, runtime sockets, and persistent state across four distinct boundaries:

| Path | Owner / Mode | Role |
|---|---|---|
| `/usr/lib/systemd/system/olivares.service` | `root:root` (`0644`) | Packaged base unit managed by RPM/DEB upgrades; never edit directly |
| `/etc/systemd/system/olivares.service.d/*.conf` | `root:root` (`0644`) | Site drop-in overrides applied on top of the base unit |
| `/etc/olivares/olivares.env` | `root:olivares` (`0640`) | `config\|noreplace` environment file loaded via `EnvironmentFile=-/etc/olivares/olivares.env` |
| `/var/lib/olivares` | `olivares:olivares` (`0750`) | `StateDirectory=olivares` holding the store, audit signing key, and TLS material |
| `/run/olivares` | `olivares:olivares` (`0755`) | `RuntimeDirectory=olivares` publishing non-secret `console.json` and `tls.crt`; per-session proxy sockets stay in `0700` subdirectories |

**Prerequisites:**

- A packaged Linux installation of Olivares AI managed by systemd (`systemctl status olivares`).
- Root or `sudo` privileges on the host.
- `jq` installed if you filter `journalctl -o json` locally.

## Step 1: Audit the packaged systemd isolation posture

The base `olivares.service` unit ships with defense-in-depth directives tuned for both the engine and its confined session children:

| Directive | Packaged value | Operational reason |
|---|---|---|
| `User=` / `Group=` / `UMask=` | `olivares` / `olivares` / `0027` | Isolates engine files from other local accounts |
| `CapabilityBoundingSet=` / `AmbientCapabilities=` | `CAP_NET_BIND_SERVICE` | Allows binding ports below 1024 (such as 443); stripped before spawning session children |
| `NoNewPrivileges=` | `true` | Prevents privilege escalation through setuid/setgid binaries or file capabilities |
| `ProtectSystem=` / `ProtectHome=` / `PrivateTmp=` | `full` / `false` / `false` | Keeps OS directories read-only while letting the engine apply per-folder Landlock rules to session and MCP children |
| `PrivateDevices=` / `DeviceAllow=` | `true` / `/dev/net/tun rw` | Hides host devices while allowing `pasta` or `slirp4netns` to attach user-mode session network stacks via `BindPaths=-/dev/net/tun` |
| `ProtectClock=` / `ProtectKernelModules=` / `ProtectControlGroups=` | `true` | Blocks clock, module, and cgroup tampering; `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` protects kernel debugfs/tracefs without covering `/proc` |
| `RestrictNamespaces=` | `user net mnt pid ipc uts` | Permits only the namespace types required for per-session isolation and `pasta` |
| `MemoryDenyWriteExecute=` | `false` | Required for Node/V8 JIT execution in agent and MCP runtimes |
| `SystemCallFilter=` / `SystemCallErrorNumber=` | `@system-service` + Landlock/session syscalls / `EPERM` | Denies privileged syscalls with `EPERM` instead of killing interactive shells and tools |
| `KillMode=` / `TimeoutStopSec=` | `mixed` / `90s` | Gives the engine up to 89 seconds to drain listeners, write the final audit checkpoint, stop sessions, flush traces, and close the store |
| `Restart=` / `RestartPreventExitStatus=` | `on-failure` / `15` | Restarts transient crashes (5 tries per 120 seconds) but stops on exit code 15 (operator-actionable configuration or store refusal) |

:::note[Why `ProtectKernelTunables` and `ProtectKernelLogs` are omitted]
Both directives mount read-only overlays on entries inside `/proc`, which prevents the Linux kernel from granting confined session children a private `/proc` mount. Instead, the packaged unit protects kernel filesystems with `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`, hides `/dev/kmsg` with `PrivateDevices=true`, and filters `syslog(2)` via seccomp.
:::

Inspect the effective unit and all active drop-ins before making changes:

```bash
systemctl cat olivares
```

## Step 2: Harden `/etc/olivares/olivares.env` and secret permissions

Generate or update `/etc/olivares/olivares.env` with `sudo olivares setup` or `sudo olivares config generate` rather than pasting raw credentials into the environment file. Keep secrets in separate `0600` files owned by `olivares:olivares` (or `root:olivares` with `0640`) and reference them with `file:<path>` or `store:<name>`.

1. Lock down ownership and permissions on `/etc/olivares/olivares.env`:

   ```bash
   sudo chown root:olivares /etc/olivares/olivares.env
   sudo chmod 0640 /etc/olivares/olivares.env
   ```

2. Configure explicit network, proxy, and logging settings in `/etc/olivares/olivares.env`:

   ```ini
   # Restrict listeners to loopback when fronted by a local reverse proxy,
   # or supply your own TLS certificate and key.
   OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444 --tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key"

   # Bare browser origin (scheme://host[:port], no path or query).
   OLIVARES_PUBLIC_URL=https://olivares.example.com

   # Comma-separated proxy CIDRs trusted for X-Forwarded-Host and X-Forwarded-Proto.
   OLIVARES_LOGIN_TRUSTED_PROXIES=127.0.0.1/32

   # Minimum engine log level: debug, info (default), warn, or error.
   OLIVARES_LOG_LEVEL=info
   ```

3. Verify TLS private key permissions if you supply custom certificates:

   ```bash
   sudo chown root:olivares /etc/olivares/tls.key
   sudo chmod 0640 /etc/olivares/tls.key
   ```

## Step 3: Apply site-specific systemd drop-in overrides

Always use `systemctl edit olivares` to create `/etc/systemd/system/olivares.service.d/override.conf`. Never modify `/usr/lib/systemd/system/olivares.service` directly.

```bash
sudo systemctl edit olivares
```

Add only the directives your environment needs - for example, explicit workspace write paths, resource limits, and journald rate-limit tuning for high-volume clusters:

```ini
[Service]
# Allow writes to an additional managed workspace directory outside /var/lib/olivares.
ReadWritePaths=/srv/olivares-workspaces

# Bound file descriptors and process/memory ceilings for predictable multi-tenant operation.
LimitNOFILE=65536
TasksMax=4096

# Prevent journald from dropping structured error bursts during incident spikes.
LogRateLimitIntervalSec=30s
LogRateLimitBurst=10000
```

:::caution[Never clear `SystemCallErrorNumber=EPERM`]
If a custom unit or drop-in resets `SystemCallErrorNumber=` to empty or `SIGSYS`, refused syscalls such as `setfsuid` terminate interactive session shells immediately. Always keep `SystemCallErrorNumber=EPERM` intact.
:::

Reload systemd and restart the service:

```bash
sudo systemctl daemon-reload
sudo systemctl restart olivares
```

If the unit previously hit its `StartLimitBurst=5` limit while you were fixing a configuration error, clear the failure counter first:

```bash
sudo systemctl reset-failed olivares
sudo systemctl start olivares
```

## Step 4: Configure persistent journald storage and structured JSON queries

Olivares AI writes every engine log record in a single UTC logfmt shape (`time=2026-11-18T14:10:36.000Z level=INFO msg=…`) controlled by `OLIVARES_LOG_LEVEL` (`debug`, `info`, `warn`, `error`; `--quiet` forces `error` for a single CLI run). Systemd captures stdout and stderr in `systemd-journald` alongside unit metadata (`_SYSTEMD_UNIT`, `_PID`, `PRIORITY`, `__REALTIME_TIMESTAMP`), while the engine also maintains an in-memory 2,000-line log ring for the console.

1. Enable persistent, bounded journal storage by creating `/etc/systemd/journald.conf.d/olivares.conf`:

   ```bash
   sudo mkdir -p /etc/systemd/journald.conf.d
   sudo tee /etc/systemd/journald.conf.d/olivares.conf >/dev/null <<'EOF'
   [Journal]
   Storage=persistent
   Compress=yes
   SystemMaxUse=2G
   SystemKeepFree=4G
   MaxFileSec=1day
   MaxRetentionSec=30day
   EOF
   sudo systemctl restart systemd-journald
   ```

2. Query human-readable ISO-8601 UTC logs for the engine and its transient session scopes:

   ```bash
   journalctl -u olivares -u 'run-*.scope' --since "2 hours ago" --no-pager -o short-iso
   ```

3. Stream structured JSON from journald for SIEM pipelines or local `jq` triage:

   ```bash
   journalctl -u olivares --since "1 hour ago" --no-pager -o json \
     | jq -c '{ts: .["__REALTIME_TIMESTAMP"], pid: ._PID, unit: ._SYSTEMD_UNIT, msg: .MESSAGE}'
   ```

4. Filter specifically for `WARN` and `ERROR` engine events:

   ```bash
   journalctl -u olivares --since "24 hours ago" --no-pager -o json \
     | jq -r 'select(.MESSAGE | test("level=(WARN|ERROR)")) | .MESSAGE'
   ```

## Step 5: Verify isolation, service health, and logging

Run the following verification checks after applying drop-ins or journald configuration:

```bash
# 1. Validate unit syntax and drop-in merge
sudo systemd-analyze verify /usr/lib/systemd/system/olivares.service

# 2. Confirm active hardening properties on the running unit
systemctl show olivares \
  -p LoadState -p ActiveState -p SubState \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p CapabilityBoundingSet \
  -p ProtectSystem -p RestrictNamespaces -p SystemCallErrorNumber

# 3. Inspect sd_notify startup status and recent structured logfmt lines
systemctl status olivares --no-pager

# 4. Run the built-in host diagnostic (checks unit, drop-ins, permissions, and syscall errno)
sudo olivares doctor
```

Expected highlights:

- `SystemCallErrorNumber=1` (`EPERM`)
- `CapabilityBoundingSet=cap_net_bind_service`
- `NoNewPrivileges=yes`
- `sudo olivares doctor` exits `0` with `service-unit`, `service-account`, `ownership`, and `service-syscall-errno` all reporting `pass`.

## Troubleshooting

| Symptom | Diagnosis | Fix |
|---|---|---|
| `olivares.service` stops restarting after a config change | `systemctl status olivares` shows `status=15` (`RestartPreventExitStatus=15`) or `start-limit-hit` | Inspect `journalctl -u olivares -n 50 --no-pager`, fix the invalid config or store condition, run `sudo systemctl reset-failed olivares`, then `sudo systemctl start olivares` |
| Interactive session terminals close immediately at start | `sudo olivares doctor` flags `service-syscall-errno` or `systemctl show olivares -p SystemCallErrorNumber` is empty | Restore `SystemCallErrorNumber=EPERM` in your drop-in or remove conflicting overrides, then run `sudo systemctl daemon-reload && sudo systemctl restart olivares` |
| Service refuses to start after an interrupted rollback | `ExecCondition` detected `/var/lib/olivares-snapshots/rollback-in-progress` and skipped the unit | Complete the rollback procedure so it finishes restoring the data volume and removes the marker file |
| `olivares doctor` warns on `service-overrides` | `/etc/systemd/system/olivares.service.d/agentops.conf` is present from a native AgentOps layout | Review the drop-in with `systemctl cat olivares` to confirm its `HOME` and `ReadWritePaths` match your layout; hand-edited drop-ins are preserved across upgrades |
| `OLIVARES_LOG_LEVEL=debug` produces no extra output | Value was misspelled or service was not restarted after editing `/etc/olivares/olivares.env` | Set `OLIVARES_LOG_LEVEL=debug` (valid values: `debug`, `info`, `warn`, `error`) and run `sudo systemctl restart olivares` |

## Security and governance notes

- **Journal visibility and first-boot tokens:** On most Linux distributions, members of the `adm`, `wheel`, or `systemd-journal` groups can read the system journal. For this reason, Olivares AI never prints a first-boot setup token into journald; mint one interactively on the host with `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`.
- **No plaintext secrets in env files:** Keep `OLIVARES_EXTRA_ARGS` and `/etc/olivares/olivares.env` free of inline passwords or tokens. Use `file:<path>` or `store:<name>` references so neither `systemctl show` nor diagnostic exports expose secret values.
- **Graceful audit checkpointing:** Keep `KillMode=mixed` and `TimeoutStopSec=90s` so the engine always has time to flush its final audit checkpoint and record session stop state before systemd sends `SIGKILL`.

## FAQ

### Does `olivares serve` have a `--log-format=json` flag?

No. The engine standardizes on a single UTC logfmt format (`time=…Z level=… msg=…`) across `serve` and `quickstart` so timestamps and field names never diverge between modes. Use `journalctl -u olivares -o json` (or a journald SIEM shipper such as Fluent Bit, Vector, or Vector/rsyslog journald input) to consume structured JSON envelopes with full systemd metadata.

### Should I edit `/usr/lib/systemd/system/olivares.service` directly?

No. Package upgrades overwrite files in `/usr/lib/systemd/system/`. Place all site customizations in `/etc/systemd/system/olivares.service.d/override.conf` via `sudo systemctl edit olivares` and in `/etc/olivares/olivares.env`.

### How do I reload TLS certificates without dropping active sessions?

`olivares.service` defines `ExecReload=/usr/bin/env sh -c 'kill -HUP "$MAINPID"'`. Run `sudo systemctl reload olivares` after updating the certificate files referenced by `--tls-cert` and `--tls-key`. Changes to environment variables in `/etc/olivares/olivares.env` (such as `OLIVARES_PUBLIC_URL`, `OLIVARES_LOGIN_TRUSTED_PROXIES`, or `OLIVARES_LOG_LEVEL`) require a full `sudo systemctl restart olivares`.
