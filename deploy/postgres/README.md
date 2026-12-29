<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->
# Postgres deployment & disaster recovery

The Olivares AI server runs on SQLite (single-node/air-gap) or **Postgres**
(multi-tenant scale, RLS backstop). This directory holds the Postgres operational
artifacts.

## Files

| File | Purpose |
|---|---|
| `01-app-role.sql` | Provision the least-privilege `olivares_app` role + `olivares` database. The engine **refuses to start** against a superuser/BYPASSRLS role (`docs/SECURITY-HARDENING.md`), so this is how you bootstrap correctly. Apply it with a superuser/maintenance DSN: `psql "$SUPERUSER_DSN" -v app_password=… -f 01-app-role.sql`. |
| `backup/pg-dump.sh` | Logical backup → ledger-continuity-safe DR bundle (RPO = run interval). |
| `backup/pg-restore.sh` | Restore a DR bundle and verify ledger continuity (non-zero exit if unsafe). |
| `backup/pitr-setup.md` | Point-in-time recovery (WAL archiving) for near-zero RPO. |

## Onboarding from the binary (no psql by hand)

`01-app-role.sql` is the transparent, reviewable bootstrap; the binary does the same
thing idempotently and verifies it, which is what `olivares setup` (the guided
installer) drives for you:

```sh
# Provision the role(s) + database with a superuser/maintenance DSN (idempotent):
olivares db init --superuser-dsn "postgres://postgres@db:5432/postgres" \
  --app-role olivares_app --app-password-file /run/secrets/app_password
#   add --owner-role olivares_owner  for the least-privilege owner/app split (--owner-dsn)
#   add --admin-role olivares_admin  for the cross-tenant read role (--admin-dsn); Olivares AI
#                                    Community needs it, or the tenant inventory below, to start
#   --print-sql                       previews the exact statements without connecting

# Verify the RLS posture BEFORE booting (predicts the boot guard exactly):
olivares db check --dsn "postgres://olivares_app@db:5432/olivares?sslmode=verify-full"
```

`db init` reconnects as each provisioned role to confirm the engine will accept it,
and prints ready-to-use, password-free DSNs. Store each password in a 0600 file and
point `serve` at it as `--dsn=file:/etc/olivares/secrets/app.dsn` so no credential
sits in the systemd env file. `olivares setup` writes those files for you.

> **Adopting the owner/app split on an _existing_ single-role database** is not a
> drop-in `--owner-role` re-run: the existing tables are still **owned by the app
> role**, so the new owner cannot run migrations against them. Provision the split on
> a **fresh** database, or first reassign ownership by hand
> (`REASSIGN OWNED BY olivares_app TO olivares_owner;` in the target database) before
> pointing `--owner-dsn` at it.

## What a start needs on PostgreSQL

Olivares AI Community reads the list of every tenant at each start, so on PostgreSQL it starts only with
the administration role (`--admin-dsn`) or with the tenant inventory of the next section. With the
application role alone, the first start creates the tables and then stops with
`cross-tenant enumeration is not authoritative on this store`. Pass `--admin-dsn`, or install the
inventory and start the engine again.

## Jobs that need the tenant inventory

Some background jobs must cover every tenant: the retention sweep (Olivares AI Business; Olivares AI Community runs
none), the audit checkpoints, continuous audit archival and the long-horizon legal hold. The application role reads one
tenant at a time (row-level security), so these jobs need a way to list every tenant:

- the **tenant inventory**: a closed, attested database routine owned by a `NOLOGIN` role. It
  lists tenant ids only and no tenant data. The application role can only execute it.
- or the administration role (`--admin-dsn`, `NOSUPERUSER BYPASSRLS`), which is needed anyway
  for DR backups, retirement and eventing egress.

The routine reads tables the engine creates at its first start, so it is installed after that
start, also when the start stopped for lack of it, with a superuser DSN:

- `olivares quickstart --postgres <superuser DSN>` installs it when it provisions a new database.
- After `olivares db init` (or `olivares setup`) and the first start, install it once, then
  restart the engine. `db init` reads the database and role names from the data directory it
  saved; `setup` prints the command with its names:

  ```sh
  olivares db init --superuser-dsn "postgres://postgres@db:5432/postgres" \
    --data-dir /var/lib/olivares --install-directory-inventory
  ```

  For a database provisioned by hand or by the Helm chart, name the database and roles
  (`--database olivares --app-role olivares_app --owner-role olivares_owner`).

This step only installs the routine. It grants nothing to the application or owner roles, so it
is safe to run again.

In an engine that runs without the inventory or the administration role, these jobs do not run, and
they do not report a pass over tenants they did not see. The engine says so:

- `GET /v1/server-info` lists them in `jobs_not_running` with the reason `no_tenant_inventory`;
- the retention page in the console of an Olivares AI Business engine shows "Retention is not running: this
  database cannot list every tenant.";
- `olivares doctor` reports them in its `background-jobs` check;
- the engine log names each job at start.

Every other background job (scheduled reports, notifications, webhooks, SIEM forwarding,
orchestration schedules) runs without the inventory.

**Managed PostgreSQL without a superuser:** the install creates a `NOLOGIN BYPASSRLS` role,
which only a superuser can create. If your provider refuses it, retention, the audit
checkpoints, archival and the legal hold do not run, and the engine says so as above. If your
provider lets you create a `NOSUPERUSER BYPASSRLS` login role, provision it and pass it as
`--admin-dsn` (preferably `--admin-dsn=file:/etc/olivares/secrets/admin.dsn`) to enable them.

## Upgrades in the owner/app split: the effective-privilege preflight

In the split the OWNER creates the tables and the APP role only holds DML on them, so an
upgrade that adds a relation depends on the app role acquiring privileges on an object
that did not exist when the grants were written. Boot now measures that **before its first
durable change**, inside the migration advisory lock, and refuses with
`ErrPostgresUpgradePrivilegePreflight` if the answer is no, leaving the trackers,
relations and receipts exactly as it found them. Previously the migration committed and
the deployment then failed with `SQLSTATE 42501`, which is not recoverable by rolling the
binary back.

It measures **effective** privilege: a grant held directly, through a group role or
through `PUBLIC` all count. `pg_default_acl` is neither consulted nor required. An estate
whose grants were applied by hand passes exactly as it should.

Two supported ways to satisfy it, and there is deliberately no `--force`:

```sh
# A — let the grants reach FUTURE tables (what `db init --owner-role …` configures):
psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'ALTER DEFAULT PRIVILEGES IN SCHEMA public
     GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO olivares_app'

# B — separate the phases: migrate, grant, then serve.
olivares migrate apply --dsn env:DATABASE_URL --owner-dsn env:OWNER_DSN
psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app'
olivares serve --engine postgres --dsn env:DATABASE_URL --owner-dsn env:OWNER_DSN
```

`migrate apply` applies the schema and **stops**: no service, no leader election, no
listeners, no epoch backfill. Exit 0 means the schema was applied, **not** that the node
is ready. It does not accept `--admin-dsn`, because the phase performs no cross-tenant
read and an admin credential is therefore never opened. Full procedure:
[`docs/UPGRADE-AND-ROLLBACK.md` §3.1](../../docs/UPGRADE-AND-ROLLBACK.md).

## Disaster recovery

The audit ledger is a per-tenant hash-chain where **every event is Ed25519-signed**
and periodically checkpointed (`docs/SECURITY-HARDENING.md`). Restoring it safely is **not a naive
`pg_dump`**: you also need the signing key (the per-event key is always on-box) and
a way to prove the restored chain is intact. The `dr` tooling wraps `pg_dump`/PITR
to do exactly that. Under the `postgres-prod` profile the signing key is the one IT
holds (`OLIVARES_AUDIT_SIGNING_KEY_FILE`, a PKCS#8 PEM made with
`openssl genpkey -algorithm ed25519`): keep a copy of it with the bundles, because the
restored server must be given the same key.

```sh
# Backup (logical, RPO = interval):
OLIVARES_DSN=postgres://olivares_app:***@host:5432/olivares \
OLIVARES_ADMIN_DSN=postgres://olivares_admin:***@host:5432/olivares \
OLIVARES_OWNER_DSN=postgres://olivares_owner:***@host:5432/olivares \
OLIVARES_DATA_DIR=/var/lib/olivares \
OLIVARES_DR_PASSPHRASE_FILE=/run/secrets/dr-pass \
  ./backup/pg-dump.sh /backups/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle

# Test the backup WITHOUT touching production (the DR drill — do this on a cadence).
# --scratch-dsn (a file:/env: reference to a maintenance DSN that may create databases and
# roles) restores the bundle into a throwaway database and re-verifies the whole ledger there;
# without it only the digest and the keys are checked, and the output says so:
olivares dr verify --in /backups/olivares-dr-….drbundle --passphrase-file /run/secrets/dr-pass \
  --scratch-dsn file:/run/secrets/scratch.dsn

# Restore into an empty target and PROVE continuity:
OLIVARES_DSN=postgres://olivares_app:***@dr-host:5432/olivares \
OLIVARES_OWNER_DSN=postgres://olivares_owner:***@dr-host:5432/olivares \
OLIVARES_DR_PASSPHRASE_FILE=/run/secrets/dr-pass \
  ./backup/pg-restore.sh /backups/olivares-dr-….drbundle
```

> **`OLIVARES_OWNER_DSN` is REQUIRED IN THE OWNER/APP SPLIT and must be OMITTED in the
> single-role posture.** In the split the application role has **no `CREATE` on the
> engine schema by design**, so as that role `pg_restore` cannot create the restored
> schema and the boot that verifies the ledger cannot run its DDL preflight. Measured
> on PostgreSQL 16.15, all four documented paths (logical backup, logical restore, PITR
> companion backup, PITR companion restore) fail with `SQLSTATE 42501`. With it set, the
> owner role is both the `pg_restore` target and the boot's DDL connection, which is
> also what makes the restored tables **owner-owned** and therefore reproduces this
> estate's append-only ACL posture. In the single-role posture the app role owns the
> schema and is its own DDL connection, so setting it would be wrong.
>
> Both `--dsn` and `--owner-dsn` must be `NOSUPERUSER NOBYPASSRLS`; `--admin-dsn` must
> be `BYPASSRLS` and **not** a superuser. `olivares dr backup`/`restore` check all of
> this themselves and refuse **before** installing the bundle's signing keys or running
> `pg_restore`, leaving the target and the data dir unchanged. To check without running
> a DR command at all:
> `olivares db check --dsn … --owner-dsn … --admin-dsn … --strict`.

- For **near-zero RPO**, use PITR (`backup/pitr-setup.md`) + a `dr backup --pitr-ref`
  companion bundle (keys + chain-tip manifest).
- For **Kubernetes**, the Helm chart ships an opt-in backup CronJob
  (`backup.enabled=true` in Olivares AI Business Helm distribution); a postgres-client initContainer runs
  `pg_dump` through the dedicated NOSUPERUSER BYPASSRLS admin DSN, then the engine
  bundles the complete multi-tenant dump. The NOBYPASSRLS app DSN cannot perform
  this dump against FORCE-RLS tables. In the owner/app split, also set
  `postgres.ownerDsnKey` so the CronJob's boot has its DDL connection. The core
  StatefulSet does **not** yet wire an owner DSN, so the chart alone cannot run the
  engine in the split posture.
- **Mirror bundles OFFSITE** and keep the KEK separate from them. A same-host
  backup is not disaster recovery.

The authoritative procedure (RPO/RTO targets, key custody, failure modes, DR test
cadence) is **`docs/DR-RUNBOOK.md`**.
