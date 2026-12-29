---
title: Perform controlled upgrades with pre-upgrade checks and rollback verification
description: >-
  Enterprise upgrade and rollback playbook for self-hosted Olivares AI:
  pre-upgrade doctor and channel checks, encrypted DR backup verification,
  90-second graceful drain semantics, binary/package/Docker Compose upgrades,
  PostgreSQL migration checks, and rehearsed rollback recovery.
---

## Executive summary

Performing a controlled Olivares AI upgrade requires five sequential phases: validating host posture and upgrade eligibility with `olivares doctor`, `olivares migrate status`, and `olivares upgrade --check`; capturing and verifying an encrypted disaster-recovery (DR) bundle with the **currently installed** binary before modifying anything; honoring the 90-second graceful shutdown and drain window during service handover; executing the deployment-specific upgrade (package manager, `olivares upgrade`, or digest-pinned Docker Compose rollout); and proving post-upgrade readiness alongside a rehearsed rollback path.

Because an older Olivares AI binary **refuses to boot against a core schema version newer than it supports**, binary downgrade alone is never a data rollback. A verified pre-upgrade DR bundle and its passphrase or KEK are mandatory whenever a release advances the core schema.

## Architecture and prerequisites

Olivares AI supports five upgrade paths, each preserving the data directory (`/var/lib/olivares`), audit signing keys, and TLS material while applying idempotent online expand-contract migrations at boot:

| Deployment type | Supported upgrade route | Pre-upgrade snapshot behavior |
|---|---|---|
| Native `deb`, `rpm`, `apk`, or Arch package | Host package manager (`olivares upgrade` exits `2` on package installs) | On systemd `deb` and `rpm` hosts, upgrades capture a local pre-migration snapshot under `/var/lib/olivares/backups/pre-upgrade/` (retaining the last 3; PostgreSQL hosts require `--admin-dsn` in `/etc/olivares/olivares.env` and `pg_dump`) |
| Standalone host binary under systemd | `olivares upgrade` followed by `systemctl restart olivares` | Keeps a timestamped executable backup beside the binary; does **not** take a database backup - run `olivares dr backup` first |
| Licensed Olivares AI Engineer or Business | Licensed package channel on `deb`/`rpm`; `olivares upgrade --edition engineer` or `--edition business` on standalone binaries | Plain `olivares upgrade` refuses on licensed builds so the public Community channel cannot drop the edition |
| Docker or Docker Compose | Pull the verified digest-pinned image and recreate the container on the same `olivares-data` volume | Licensed containers download the matching licensed build into `ota/` inside the data volume before serving |
| Kubernetes / Helm (Olivares AI Business) | Declarative image update (`helm upgrade` or `ControlPlane` `spec.image`) | Never run `olivares upgrade` inside a pod; the next rollout replaces it |

### Graceful shutdown and drain budget (90 seconds)

Both `packaging/systemd/olivares.service` (`TimeoutStopSec=90s`, `KillMode=mixed`) and `deploy/compose/docker-compose.yml` (`stop_grace_period: 90s`) provide a **90-second** graceful stop window. During a controlled stop, the engine executes an up-to-89-second sequence:

1. Drains primary HTTP/gRPC listeners (up to 20 s) and auxiliary edition listeners (up to 5 s).
2. Writes the final audit ledger checkpoint (up to 10 s).
3. Closes managed agent tools (up to 5 s).
4. Waits for runtime loops to stop active sessions and revoke session credentials (up to 30 s).
5. Resigns HA leadership (up to 5 s) and releases edition resources (up to 2 s).
6. Flushes traces and closes the event bus and pools (up to 5 s).
7. Closes the store cleanly (up to 7 s).

Do not lower `TimeoutStopSec` or `stop_grace_period` below `90s`. Docker's default 10-second grace period sends `SIGKILL` mid-drain and turns routine upgrades into unclean stops.

## Step 1: Run pre-upgrade health, schema, and channel checks

Verify the running service's baseline posture, current migration state, and target release plan before taking any write action:

```bash
# 1. Confirm baseline host/container posture and session confinement
olivares doctor

# 2. Confirm local readiness (exit 0 = ready)
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 3. Inspect current schema migration state (read-only; applies nothing)
olivares migrate status --data-dir /var/lib/olivares

# 4. Preview the upgrade plan without modifying files
olivares upgrade --check
```

Check the status line printed by `olivares upgrade --check`:

- `up to date` or `upgrade available`: proceed when ready.
- `DOWNGRADE (blocked unless --force-rollback)`: stop and verify the target channel (`--channel stable` or `--channel security`).
- `UNKNOWN`: the installed version could not be measured (for example on a `noexec` mount or custom build). Supply `--current-version <installed-version>` so the anti-rollback and minimum-version guards stay active.

For air-gapped deployments (Olivares AI Enterprise for offline installation; Community can run `--check` read-only):

```bash
olivares upgrade --bundle ./olivares-release.tar.gz --check
```

## Step 2: Take and verify a pre-upgrade DR backup

Capture an encrypted, ledger-continuity-safe DR bundle using the **currently installed** release before upgrading. While the engine is running, `olivares dr backup` records the backup on the audit ledger, so sign in with a superadmin account (`sudo olivares login`) or pass `--token-file <file>`.

### SQLite host deployment

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### PostgreSQL deployment (owner/app/admin role split)

```bash
sudo install -d -m 0700 /var/backups/olivares
BUNDLE="/var/backups/olivares/olivares-pg-pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"

sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass

sudo olivares dr verify \
  --in "$BUNDLE" \
  --passphrase-file /srv/olivares-dr/dr-pass
```

### Docker Compose deployment

```bash
BACKUP_TS="$(date -u +%Y%m%dT%H%M%SZ)" \
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.backup.yml \
               -f - --profile backup run --rm backup <<'YAML'
services:
  backup:
    volumes:
      - /srv/olivares-dr/dr-pass:/run/secrets/dr-pass:ro
YAML
```

Copy the verified `.drbundle` and ensure your passphrase file is backed up offsite before proceeding.

## Step 3: Execute the controlled upgrade

### Path A: Standalone systemd binary (`olivares upgrade`)

`olivares upgrade` downloads the signed channel manifest, verifies its Ed25519 signature offline, enforces anti-rollback and minimum-version guards, binds the download to its signed SHA-256 digest, probes `version` on the candidate binary, swaps atomically while keeping a timestamped backup of the previous binary, and leaves the running process untouched until you restart:

```bash
sudo olivares upgrade --yes
sudo systemctl restart olivares
```

Use `--channel security` if you track out-of-band security releases, or `--if-eligible --yes` for staged-rollout cohorts.

### Path B: Native package (`deb`, `rpm`, `apk`, Arch)

Use your host's package manager to install the new release package (for example `apt-get install --only-upgrade olivares`, `dnf upgrade`, or `apk upgrade`). On systemd `deb` and `rpm` hosts, the package script captures a pre-upgrade snapshot under `/var/lib/olivares/backups/pre-upgrade/` and restarts the service cleanly within `TimeoutStopSec=90s`.

### Path C: Docker Compose (digest-pinned rollout)

Verify the new release image with `cosign verify`, update `OLIVARES_IMAGE` in `deploy/compose/.env` to the new `@sha256:<digest>`, and pull before recreating:

```bash
# Single-node SQLite:
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up -d --wait --wait-timeout 120

# Multi-tenant PostgreSQL override:
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml pull
docker compose -f deploy/compose/docker-compose.yml \
               -f deploy/compose/docker-compose.postgres.yml up -d --wait --wait-timeout 120
```

### Path D: PostgreSQL manual-grant owner/app split (`migrate -> grant -> serve`)

If your PostgreSQL deployment separates `olivares_owner` and `olivares_app` and provisions table grants manually (without `ALTER DEFAULT PRIVILEGES`), boot refuses to commit migrations that the app role cannot read. Apply the schema explicitly first, grant DML, and only then start the engine:

```bash
olivares migrate apply --dsn env:DATABASE_URL --owner-dsn env:OWNER_DSN
psql "$OWNER_DSN" -c 'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app'
sudo systemctl start olivares
```

## Step 4: Verify the upgraded deployment

Run all post-upgrade checks before closing the maintenance window:

```bash
# 1. Confirm the running version matches the target release
olivares version

# 2. Confirm the channel reports up to date
olivares upgrade --check

# 3. Confirm readiness returns HTTP 200 (exit 0)
olivares readyz --server https://127.0.0.1:8443 \
  --ca-cert /var/lib/olivares/public/tls.crt --timeout 3s

# 4. Inspect applied migrations (read-only)
olivares migrate status --data-dir /var/lib/olivares

# 5. Re-run doctor to confirm confinement and service health
olivares doctor
```

For Docker Compose, execute the same commands via `docker compose -f deploy/compose/docker-compose.yml exec olivares ...`.

## Step 5: Rehearse and execute rollback verification

### Pre-production recovery rehearsal

Before upgrading production, verify that your previous binary can restore the pre-upgrade DR bundle in a disposable directory:

```bash
# PREVIOUS and CANDIDATE point to the verified previous and new binaries.
# DATA, RESTORED, BUNDLE, and PASSPHRASE are scratch paths (RESTORED initially absent).
"$PREVIOUS" dr backup --engine sqlite --data-dir "$DATA" --out "$BUNDLE" --passphrase-file "$PASSPHRASE"
"$PREVIOUS" dr verify --in "$BUNDLE" --passphrase-file "$PASSPHRASE"

# Boot CANDIDATE on DATA, sign in, and stop it.
# If the core schema advanced, starting PREVIOUS on DATA must fail with:
#   core schema version newer than this binary supports: database=... binary=...

"$PREVIOUS" dr restore --engine sqlite --data-dir "$RESTORED" --in "$BUNDLE" --passphrase-file "$PASSPHRASE"
```

Confirm `dr restore` exits `0` with verified ledger continuity, start `$PREVIOUS` on `$RESTORED`, sign in with the original account, and confirm the original audit public key and data are intact. You can also run `olivares dr drill` (and `--scratch-dsn` for PostgreSQL) for non-destructive round-trip RTO checks.

### Production rollback procedure

If the upgraded release fails post-upgrade validation:

1. **Stop every engine** connected to the store and preserve the upgraded data directory, configuration, TLS material, and external sealer keys for post-incident reconciliation.
2. **Restore the pre-upgrade DR bundle using the previous release's binary**:
   - **SQLite:** restore into a fresh directory (`olivares dr restore --engine sqlite --data-dir <new-dir> --in <bundle> --passphrase-file <file>`), or use `--in-place --operator <name> --reason <ticket>` when replacing the original directory.
   - **PostgreSQL:** provision a clean empty target database with `olivares db init` and run `olivares dr restore` with `--engine postgres`, `--dsn`, `--owner-dsn`, `--admin-dsn`, and a fresh signing-key directory.
3. **Verify ledger and audit-key continuity** (require exit `0` from `dr restore`).
4. **Point the service or Compose volume** at the restored store, switch the binary or digest back to the previous release, start the service, and verify with `olivares readyz` and `olivares doctor`.

## Troubleshooting

| Symptom | Root cause | Resolution |
|---|---|---|
| `olivares upgrade` exits `2` on a Linux server | Binary is managed by `deb`, `rpm`, `apk`, or Arch (`/usr/bin/olivares`) | Use the host package manager; `olivares upgrade --check` still previews the plan |
| `olivares upgrade` exits `5` ("another olivares upgrade is already installing") | Exclusive upgrade lock is held by another upgrade process | Wait for the active upgrade to finish and retry; if crashed, the kernel releases the lock automatically |
| `olivares upgrade --check` prints `UNKNOWN` | Installed binary version could not be measured (`noexec` mount or source build) | Re-run with `--current-version <installed-version>` so anti-rollback and `min_ver` guards remain active |
| Previous binary refuses to start after rollback with `core schema version newer than this binary supports` | Candidate release advanced the core schema; downgrading only the binary cannot reverse schema migrations | Restore the pre-upgrade DR bundle using the previous release's binary; never edit migration history |
| Engine stops with exit code `15` and systemd does not restart it | `RestartPreventExitStatus=15` stops restart loops on operator-fixable config/store refusals | Inspect `journalctl -u olivares` to resolve the store or configuration refusal, then start the unit |
| `olivares.service` skips start via `ExecCondition` | Interrupted rollback left `/var/lib/olivares-snapshots/rollback-in-progress` | Re-run the rollback to finish restoring cleanly and remove the marker |

## Security and governance notes

- **No in-place hot patching:** Olivares AI never hot-patches a running binary. Live updates apply to data, sources, connectors, secrets, policy, and licenses; binary changes always use a controlled drain and restart.
- **Auditability of `--force-rollback`:** Passing `--force-rollback` allows installing an older executable and writes an audit entry, but it never bypasses the core schema ceiling or a manifest's `min_ver` gate.
- **One upgrade agent per binary:** Do not schedule overlapping timers across multiple channels; install at most one timer (`olivares upgrade --install-timer`) and change `--channel` on that single unit.

## Frequently asked questions

### Does `olivares upgrade` automatically back up my database?

No. `olivares upgrade` keeps a timestamped copy of the replaced executable only. Always run `olivares dr backup` and `olivares dr verify` before upgrading.

### What happens to writes made after the pre-upgrade backup if I roll back?

Restoring a pre-upgrade DR bundle returns the store and audit ledger to the exact point of that backup. Preserve the upgraded store before restoring so your team can reconcile any post-backup writes separately.

### How do I verify whether a release is safe to roll back by image swap alone?

Inspect `olivares migrate status --data-dir /var/lib/olivares` before and after upgrading, and always test the candidate release against a disposable backup first. Whenever a release advances the core schema version, an older binary refuses to open the database and rollback requires restoring the pre-upgrade DR bundle.
