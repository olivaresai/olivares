---
title: "Back up and restore Olivares AI state"
description: >-
  Complete state inventory and recovery playbook for Olivares AI workstations and
  servers: SQLite and PostgreSQL snapshots, KEK and sealer-key custody, offsite
  replication, key rotation, and verified restoration with olivares dr.
---

In Olivares AI, full backup and restore on a clean machine, scheduled backups, offsite replication, and store-key rotation belong to **Olivares AI Community** and work in **every edition** (Olivares AI Community, Olivares AI Engineer, and Olivares AI Business). Under Olivares AI edition data-custody rules, any data written by capabilities placed above Olivares AI Community remains stored in the database and inside `olivares dr backup` bundles, so restoring on a licensed server restores access to it without data loss. **Olivares AI Business** adds off-box checkpoint signing (`OLIVARES_LEDGER_SIGNER`), enforced KMS key custody (`OLIVARES_KEY_CUSTODY`, `OLIVARES_LEDGER_CUSTODY`). Both `GET /v1/audit/verify` and `olivares audit verify` are available in every edition.

An Olivares AI backup is not a raw database copy. Every bundle (`*.drbundle`) must preserve **per-tenant hash-chain continuity** and **signing-key custody** so the restored audit ledger verifies end to end. If a restore cannot prove ledger continuity, `olivares dr restore` exits non-zero.

## 1. What Olivares AI state includes

`olivares dr backup` packages the store snapshot, cryptographic identity, and host-local state into a gzip-compressed bundle whose store snapshot is sealed in 1 MiB AES-256-GCM chunks (`aes-256-gcm-chunked-v1`) and whose manifest is authenticated under your key-encryption key (`hmac-sha256-kek-v1`).

| State class | What the bundle carries | Notes and custody rules |
|---|---|---|
| **Store snapshot** | SQLite (`VACUUM INTO`) or PostgreSQL (`pg_dump --format=custom`), or a `--pitr-ref` metadata pointer | Supported PostgreSQL majors are **15, 16, 17, and 18**; PITR companions omit store bytes and pair with WAL archiving |
| **Signing keys & keyrings** | `*-signing.key` (`audit-signing.key`, `catalog-signing.key`, `policy-signing.key`), `memory-portability.key`, `communication-content-keyring.json`, `communication-cursor-keyring.json` | Encrypted under the bundle KEK; keyrings must be regular files with mode `0400`, `0440`, `0600`, or `0640`. Operator-held `OLIVARES_AUDIT_SIGNING_KEY_FILE` and BYOK/CMEK wrapped keys stay outside the bundle (`operator_keys`) |
| **Sealer keys & probes** | `secret-store.key`, `totp-seed.key`, `sso-secret.key`, `eventing-secret.key`, plus HMAC-SHA-256 probes | Keys supplied by `OLIVARES_SECRET_STORE_KEY`, `OLIVARES_TOTP_SEED_KEY`, `OLIVARES_SSO_SECRET_KEY`, or `OLIVARES_EVENTING_SECRET_KEY` are deployment-owned and are not escrowed; set the same values on restore |
| **Execution identity** | `execution-environment-id` | Binds provider accounts; if `OLIVARES_EXECUTION_ENVIRONMENT_ID` is set differently on the target, restore refuses before writing |
| **TLS & ACME material** | Data-directory `tls.crt`, `tls.key`, local CA, `.local` backup pair, and ACME renewal state (`acme.json`, `acme-account.key`, `acme-credential-namespace`) | External `--tls-cert` / `--tls-key` paths stay deployment-owned and appear in `not_included` |
| **Server state files** | `sftp-host-key`, `enterprise-activation.audit.jsonl`, `enterprise-activation.audit.draining.jsonl`, `upgrade-audit.log` | Sealed under the bundle KEK (`O_NOFOLLOW`: symlinked files are left out and named in `not_included`); restored with mode `0600`, engine ownership, and host SELinux labels |
| **License custody** | `license.key`, `license-trust.json`, `activation-refresh.json`, `channel-credential.tok`, `connect/` (identity files) | Restored active only on the matching `/etc/machine-id`; a new host receives only the trust document (`sudo olivares activate --transfer` or `sudo olivares license install <file>`). Host-bound locks in `connect/` are left out by rule. `OLIVARES_LICENSE_PATH` / `OLIVARES_LICENSE` overrides stay deployment-owned |
| **Tool homes, module stores & folders** | Copies of `profile-homes`, `tool-logins`, `tools`, `tools.jobs`, `session-skill-homes`, `accounts`, `gitpublish`, `skills`, `enterprise-activation.d`, `session-checkpoints`, `outside-stores`, edition-declared module stores (`session-cockpit` on Engineer/Business, snapshotted via `VACUUM INTO` on SQLite and carrying the node key/cert on PostgreSQL), and registered folders. In the data directory's own folders, session tokens and the values the server's secret store holds are masked. The AI tools' own sign-ins there, and the registered folders, are carried as they are, sealed under the bundle KEK | Excluded and named in `not_included`: `session-attachments`, `session-worktrees` (including uncommitted work), `terminal-history`, `connect/` as a data tree, registered folders with `backup: false` or symlinked paths, ad-hoc session folders (`session-workspaces`, `local-node-workspaces`), model downloads (`ollama`, `model-servers`), and SMB `/etc/olivares/netfolders/<name>.cred`. Symlinked data-directory subtree roots are followed and restored as real folders. Any undeclared top-level file or folder is recorded with kind `unknown`: the bundle is written and kept without it, CLI exits `7`, and API jobs end as `failed` with `failure_reason: "unknown_content"` unless listed in `OLIVARES_DR_LEAVE_OUT` |

:::note[Operator-held audit key in production PostgreSQL]
Under the `postgres-prod` setup profile, the server signs events with `/etc/olivares/pki/audit-ed25519.pem` (`OLIVARES_AUDIT_SIGNING_KEY_FILE`). Because the bundle records only its public fingerprint (`operator_keys`) and never escrows that private key, back up `/etc/olivares/pki/audit-ed25519.pem` alongside your bundles (in a different location from the DR KEK).
:::

## 2. Choose and protect your DR KEK

Every `olivares dr backup`, `dr verify`, and `dr restore` requires **exactly one** key-encryption key (KEK) source:

- **Argon2id passphrase file:** `--passphrase-file <path>` or `OLIVARES_DR_PASSPHRASE_FILE`
- **Raw or base64 32-byte key file (KMS-unwrapped path):** `--kek-key-file <path>` or `OLIVARES_DR_KEK_FILE`

Without the KEK, neither the signing keys nor the store snapshot can be decrypted. Keep the KEK in a separate system from the `.drbundle` files.

On first boot, an installation with no stored backup schedule creates a daily schedule (`02:00 UTC`, 30-day retention, weekly verify on Sunday `03:00 UTC`) writing to `<data-dir>/backups/` and sealed with `<data-dir>/dr-recovery.key` unless `OLIVARES_DR_PASSPHRASE_FILE` is set. Inspect that state and move copies off-box:

```bash
sudo -u olivares olivares dr status
```

To direct scheduled backups to a dedicated local mountpoint (such as `/mnt/olivares-backups/<uuid>`):

```bash
sudo olivares dr target /mnt/olivares-backups/<filesystem-uuid>
# Or revert to the data directory's backups/ folder:
sudo olivares dr target --default
```

## 3. Take consistent backups

When `olivares serve` is running, `olivares dr backup` records the backup event in the system audit ledger through the engine API. Sign in as a superadmin (`sudo olivares login` for root-owned package installs) or pass `--token-file <file>` / `OLIVARES_TOKEN` with a superadmin token (`olivares tokens issue --superadmin`).

### SQLite (workstations and single-node servers)

SQLite backups use `VACUUM INTO` over WAL, which is safe while `serve` is running:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-sqlite-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

If any sealer key in effect (such as `OLIVARES_SECRET_STORE_KEY` or `secret-store.key`) does not match the store, `dr backup` refuses before writing a bundle.

### PostgreSQL (logical snapshot or PITR companion)

On PostgreSQL, `pg_dump` keeps `row_security=off` and aborts under `FORCE ROW LEVEL SECURITY` if run as the application role. Pass `--dsn`, `--owner-dsn` (in the owner/app split), and `--admin-dsn` (`NOSUPERUSER BYPASSRLS`) using `file:` or `env:` references:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out /var/backups/olivares/olivares-pg-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

Two alternative PostgreSQL flows exist in `olivares dr backup`:

- **Pre-made dump (`--snapshot-file <path>`):** wraps an externally created `pg_dump --format=custom` file with keys and chain-tip manifest (still pass `--admin-dsn` so the cross-tenant manifest is complete).
- **Point-in-time recovery companion (`--pitr-ref <uri>`):** writes a keys-and-manifest companion bundle with no store bytes to pair with continuous WAL archiving (`deploy/postgres/backup/pitr-setup.md`).

For a detailed walkthrough of standard and containerized schedules, see [Back up and restore](/how-to/backup-and-restore/).

## 4. Replicate offsite and enforce retention (3-2-1)

A bundle stored only on the host it protects is not disaster recovery. Replicate directly to an S3-compatible bucket (AWS S3, Cloudflare R2, MinIO, Wasabi) and prune with Grandfather-Father-Son (GFS) retention:

```bash
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --offsite-bucket olivares-dr \
  --offsite-region eu-west-1 \
  --offsite-prefix prod \
  --offsite-access-key-id-file /run/secrets/dr-akid \
  --offsite-secret-access-key-file /run/secrets/dr-secret \
  --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3
```

For ransomware-resistant storage on an S3 Object Lock bucket, separate the writer and pruner credentials:

1. Run `dr backup ... --offsite-immutable` with at least one `--gfs-*` period tier using a writer credential that lacks `s3:DeleteObject`. Each bundle is locked in `COMPLIANCE` mode for the shortest GFS tier.
2. Run `olivares dr prune --offsite --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3` from an administrative host using a separate pruner credential.

Manage existing offsite bundles directly with `olivares dr push`, `olivares dr ls --offsite`, and `olivares dr pull`:

```bash
olivares dr ls --offsite --offsite-bucket olivares-dr --offsite-region eu-west-1
olivares dr pull --name olivares-dr-20261214T020000Z.drbundle \
  --out /var/backups/olivares/restore.drbundle \
  --offsite-bucket olivares-dr --offsite-region eu-west-1
```

## 5. Inspect, verify, and drill before an incident

Inspect a bundle's non-secret manifest (engine, tenants, chain tips, `not_included` paths) without decrypting it:

```bash
olivares dr inspect --in /var/backups/olivares/olivares-dr-<ts>.drbundle
```

Verify a bundle non-destructively (extracts, decrypts, restores into a scratch target, and verifies every event signature, checkpoint, and chain tip):

```bash
# SQLite (no database server required):
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase

# PostgreSQL (uses a temporary database and roles via --scratch-dsn):
sudo olivares dr verify \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

To measure RTO and record a signed `dr.drill` audit event on a real SQLite bundle against your SLO targets:

```bash
sudo olivares dr drill \
  --from /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --data-dir /var/lib/olivares \
  --rto-target 15m --rpo-target 24h
```

## 6. Restore state cleanly

Stop the running engine before restoring so no active writer conflicts with the restored store or files. If an engine is answering for `--data-dir`, `olivares dr restore` refuses and changes nothing.

### Pre-restore checks

1. Install the same (or newer compatible) Olivares AI release on the destination host.
2. Ensure `/etc/machine-id` is unique on cloned virtual machines (`sudo rm /etc/machine-id && sudo systemd-machine-id-setup`) before restoring if you do not intend to clone the source machine identity.
3. Export or configure any deployment-owned sealer keys (`OLIVARES_SECRET_STORE_KEY`, `OLIVARES_TOTP_SEED_KEY`, `OLIVARES_SSO_SECRET_KEY`, `OLIVARES_EVENTING_SECRET_KEY`) and `OLIVARES_EXECUTION_ENVIRONMENT_ID` so they match the source environment.
4. On PostgreSQL, place any operator-held audit signing key at `/etc/olivares/pki/audit-ed25519.pem` (`0640`, group `olivares`) and provision the database roles with `olivares setup` or `olivares db init`.
5. On PostgreSQL 15, 16, 17 and 18, set `max_locks_per_transaction = 256` in `postgresql.conf` and restart PostgreSQL before a restore that replaces an existing estate.

### Restore on SQLite

Use `--in-place` on an existing SQLite installation to stage and verify the restore before moving the live store and keys aside as `*.pre-restore-<timestamp>`:

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-sqlite-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --passphrase-file /run/secrets/dr-passphrase \
  --in-place --force \
  --operator "ops@example.com" --reason "Workstation recovery from nightly bundle"
sudo systemctl start olivares
```

If registered folders must land under a new parent directory on a replacement host, add `--files-root /srv/olivares-folders`.

### Restore on PostgreSQL

When restoring a bundle that includes the isolated directory inventory routine, pass `--superuser-dsn` pointing to the target database (for example, `.../olivares` rather than `.../postgres`), then delete that temporary superuser DSN file after verification:

```bash
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --data-dir /var/lib/olivares \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --superuser-dsn file:/run/secrets/target-dba.dsn \
  --passphrase-file /run/secrets/dr-passphrase \
  --force \
  --operator "ops@example.com" --reason "Disaster recovery restore"
sudo rm -f /run/secrets/target-dba.dsn
sudo systemctl start olivares
```

You can inspect local restore controls without starting the engine using `olivares dr restore-status --data-dir /var/lib/olivares -o json`.

### Post-restore verification

1. Confirm the service reports healthy and check `olivares doctor` and `olivares dr status`.
2. Re-verify the audit ledger from the CLI and compare against your off-box checkpoint pin:
   ```bash
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares
   ```
3. On PostgreSQL, if the deployment uses the eventing writer fence (**Olivares AI Engineer** and **Business**), verify it is enforcing:
   ```bash
   sudo olivares eventing fence verify --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn
   ```
4. If restored onto a different server on a paid edition, transfer or install the license (`sudo olivares activate --transfer` or `sudo olivares license install <file>`).

## 7. Rotate or recover store encryption keys

`secret-store.key` (which seals provider keys, secrets agents use, connection credentials, and vault items) can be rotated with the engine stopped using `olivares keys rotate-store`:

```bash
sudo systemctl stop olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
sudo olivares keys rotate-store \
  --data-dir /var/lib/olivares \
  --backup /var/backups/olivares/before-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase \
  --actor "ops-oncall" --reason "Scheduled store key rotation"
sudo systemctl start olivares
sudo olivares dr backup --data-dir /var/lib/olivares \
  --out /var/backups/olivares/after-rotation.drbundle \
  --passphrase-file /run/secrets/dr-passphrase
```

- When `OLIVARES_SECRET_STORE_KEY` supplies the key from the environment (such as across multi-node PostgreSQL replicas), pass `--next-key-file /run/secrets/next-store.key --confirm-every-node-gets-the-next-key`, then update `OLIVARES_SECRET_STORE_KEY` on every node before starting any of them.
- If a rotation is interrupted and leaves `secret-store-next.key`, re-run `olivares keys rotate-store` to complete it or pass `--abandon` when no secret was re-sealed.
- Only when the store key is permanently lost across all backups and nodes, run `olivares keys reset-store --confirm-lost-key --actor <name> --reason <why>` with the engine stopped to clear unopenable secrets and record the event in the audit ledger before re-entering credentials.
- Inspect signing-key custody and KMS envelopes anytime with `olivares keys status` (or `--verify-envelopes` to authenticate sealed envelopes against the configured KMS backend).

## Related guides

- [Back up and restore](/how-to/backup-and-restore/)
- [Upgrade and roll back](/how-to/upgrade-and-rollback/)
- [Harden a deployment](/how-to/security-hardening/)
- [Troubleshooting](/how-to/troubleshooting/)
