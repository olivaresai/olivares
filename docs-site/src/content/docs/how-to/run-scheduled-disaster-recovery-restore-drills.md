---
title: "Run scheduled disaster recovery and restore drills"
description: >-
  Schedule automated backups and verification, run non-destructive restore
  drills on an isolated staging host or throwaway database, verify restored
  audit chains, and document RPO and RTO.
---

Scheduled backups, offsite replication, `olivares dr verify`, `olivares dr drill`,
`olivares dr restore`, and `olivares audit verify` are available in **every edition**: **Olivares AI Community**, **Olivares AI Engineer**, and **Olivares AI Business**.
**Olivares AI Engineer** adds local traces, metrics, and health monitoring;
**Olivares AI Business** adds external audit export (`olivares audit export`,
`GET /v1/audit/export`), tree proofs, compliance reporting, SIEM/ITSM push, and
KMS-sealed signing keys (CMEK, BYOK, and HYOK).

An untested backup is not a backup. Regular non-destructive restore drills
prove that your encrypted `.drbundle` files decrypt with your stored KEK, restore
cleanly, and preserve a continuity-safe audit ledger within your RPO and RTO
targets.

## Schedule automated backups and verification

Configure automated backups from the console **Backups** screen (`/backups`) or
via `PUT /v1/console/dr/schedule` with a system administrator (`system:admin`)
token. The engine runs a leader-gated periodic pump (`dr-backup-schedule`,
controlled by `OLIVARES_DR_SCHEDULE_INTERVAL`, default `1m`; `"0"` disables the
pump) that evaluates the 5-field cron expressions and records outcomes in the
audit ledger.

| Schedule field | Purpose | Notes |
|---|---|---|
| `enabled` and `cron` | Backup cadence | 5-field cron expression (for example `0 2 * * *`). |
| `retain_days` | Local retention | Non-negative integer controlling local bundle retention. |
| `local_target` | Managed backup directory | Must be mounted and writable; requires superadmin. |
| `verify_cron` | Scheduled restore test cadence | Runs automated verification of the newest scheduled backup and records `last_verify_rto_ms`. |
| `rpo_hours` and `rto_minutes` | Recovery targets | Used to compute `rpo_exceeded` and `rto_exceeded`. |
| `offsite` | S3-compatible offsite copy | Accepts `endpoint`, `bucket`, `region`, `prefix`, `credential_ref`, and `gfs` (`daily`, `weekly`, `monthly`, `yearly`, `keep_last`). |
| `require_dual_control_restore` | Console restore gate | Requires a second administrator account to approve console restores (arming is immediate; disarming waits). |

Read `GET /v1/console/dr/schedule` to monitor `last_run`, `next_run`,
`last_run_status`, `last_run_error`, `last_backup`, `backup_age_seconds`,
`last_verify`, `last_verify_status`, `last_verify_rto_ms`, `rpo_exceeded`,
`rto_exceeded`, and `offsite_lock` (`compliance`, `governance`, `no_default`,
`none`, or `unknown`).

A scheduled backup or restore test that a server stop or restart cuts short ends
as `failed` with the reason `interrupted` (`last_run_failure_reason`,
`last_verify_failure_reason`), and runs again once, within a few minutes of the
next start. A server that ended without warning (a crash, a power cut) records
this when it starts again. If the second try is cut short too, the next one runs
at its scheduled time. With several nodes on one PostgreSQL database, only the
active node runs it. A server restored from a scheduled backup also starts with
that backup marked `interrupted`, because the copy was made while it ran, and
makes a new one.

A restore test that comes due before the first scheduled backup has nothing to
test yet. It records no result, `olivares dr status` and the Backups page say so,
and it runs after that backup. If a backup was due and there is none, or if
scheduled backups are off, the test ends as `failed`.

## Run non-destructive restore drills

### Synthetic continuity drill

Run `olivares dr drill` to seed an ephemeral signed ledger in a scratch
directory, back it up, destroy the ephemeral estate, restore it, and verify the
full chain without touching any production data directory:

```bash
olivares dr drill --events 100
```

For PostgreSQL estates, pass `--scratch-dsn` pointing to a superuser maintenance
DSN so `dr drill` runs the same round trip in throwaway databases alongside the
SQLite check:

```bash
olivares dr drill --events 100 --scratch-dsn env:OLIVARES_SCRATCH_DSN
```

### Real SQLite bundle drill (`--from`)

To drill an actual production SQLite `.drbundle` into a throwaway directory with
no engine and no network, re-verify its entire ledger, and seal a signed
`dr.drill` event in the estate's audit ledger:

```bash
sudo olivares dr drill \
  --from /var/backups/olivares/olivares-dr-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --rto-target 30m \
  --rpo-target 24h
```

Add `--no-record` to run the drill without appending a `dr.drill` event to the
ledger. Exit code `7` means the bundle restored cleanly and the chain verified,
but the measured RPO or RTO exceeded the target you passed.

### Non-destructive bundle verification (`dr verify`)

For both SQLite and PostgreSQL bundles, `olivares dr verify` extracts the bundle
to a temporary directory, authenticates it, decrypts its keys, and restores into
a scratch location:

```bash
# SQLite bundle
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-dr-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase

# PostgreSQL bundle (with throwaway scratch database)
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-pg-latest.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

Without `--scratch-dsn`, a PostgreSQL `dr verify` checks bundle integrity and
key decryption only, and reports that the ledger was not restored or
re-verified.

### Full isolated staging host drill

At least quarterly, restore a real `.drbundle` onto a clean, isolated staging
host (never onto the live production host) to test host preparation, service
startup, and operator runbooks end to end:

1. On a cloned VM, regenerate `/etc/machine-id` before restoring so the staging
   host does not impersonate the production machine identity:

   ```bash
   sudo rm -f /etc/machine-id && sudo systemd-machine-id-setup
   ```

2. Stop the Olivares AI service on the staging host and run `olivares dr restore`:

   ```bash
   sudo systemctl stop olivares
   sudo olivares dr restore \
     --in /srv/dr-staging/olivares-dr-latest.drbundle \
     --passphrase-file /run/secrets/dr-passphrase \
     --data-dir /var/lib/olivares \
     --operator "sre-oncall" \
     --reason "Quarterly DR restore drill"
   ```

   Pass `--force` if replacing an occupied target directory, or
   `--files-root <directory>` to restore registered folders under another path.
   On a different host, the restore completes without an active commercial
   license; you do not need to transfer your production license to verify
   database and ledger integrity on staging.

3. Start the staging engine (`sudo systemctl start olivares`) and verify health.

## Verify restored audit chains and database integrity

`olivares dr restore` authenticates the bundle (`hmac-sha256-kek-v1`), decrypts
the sealed signing keys, restores the SQLite or PostgreSQL store, and fails
non-zero if the restored ledger is not continuity-safe. After starting the
staging engine, run both checks to confirm operational and cryptographic
integrity:

```bash
sudo olivares doctor --data-dir /var/lib/olivares
sudo olivares audit verify --data-dir /var/lib/olivares
```

If you use `olivares audit verify -o json`, archive the output as drill
evidence (and optionally attach it to a support bundle with `--verify-report`).

## Document RPO and RTO

Record the following metrics after every scheduled verification and staging
drill:

1. **Bundle metadata**: bundle filename, timestamp (`taken_at`), and SHA-256
   digest (`bundle_sha256`).
2. **Measured RPO**: age of the newest verified backup (`backup_age_seconds` or
   `rpo_seconds` from `dr drill --from`) compared against `rpo_hours` /
   `--rpo-target`.
3. **Measured RTO**: total time to extract, authenticate, decrypt, restore,
   boot, and verify the ledger (`last_verify_rto_ms` or `rto_ms` from
   `dr drill`) compared against `rto_minutes` / `--rto-target`.
4. **Ledger proof**: `chain_ok`, tenant count, event count, and the `ledger_seq`
   of the sealed `dr.drill` audit event.

For full backup creation, key-custody rules, and PostgreSQL restore contracts,
see [Back up and restore](/how-to/backup-and-restore/) and
[Upgrade and roll back](/how-to/upgrade-and-rollback/).
