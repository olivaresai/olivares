---
title: "Configure PostgreSQL connection pooling and major-version upgrades"
description: >-
  Size Olivares AI PostgreSQL connection pools with OLIVARES_DB_MAX_CONNS,
  enforce session-mode pooling and least-privilege roles, run online
  expand-contract migrations, and execute verified PostgreSQL 15-18 major
  version upgrades.
---

**Executive summary:** Olivares AI bounds each node's PostgreSQL application pool to **20 connections by default** via `OLIVARES_DB_MAX_CONNS`, plus dedicated connections for HA leader election, schema migrations, and optional cross-tenant administration (`--admin-dsn`). If you deploy a connection pooler such as PgBouncer, you **must use session pooling (`pool_mode = session`)** - transaction pooling breaks both the engine's fail-closed `search_path` pin and session-level advisory locks. For major PostgreSQL upgrades across supported versions (**PostgreSQL 15, 16, 17, and 18**), pair an encrypted `olivares dr` backup and scratch verification drill with `olivares db check --strict` and `olivares migrate status`.

## Architecture and prerequisites

Olivares AI uses PostgreSQL for multi-tenant scale, row-level security (`FORCE ROW LEVEL SECURITY`), and active-passive HA coordination. Before tuning pools or planning a major-version upgrade, confirm these prerequisites:

- **Supported PostgreSQL major versions:** PostgreSQL **15, 16, 17, and 18** (verified DR restore control contracts cover 15, 16, 17, and 18).
- **Matching client tools:** Install `postgresql-client-<major>` so `pg_dump --version` and `pg_restore --version` match the target PostgreSQL server major version.
- **Least-privilege role model:**
  - `--dsn` (application role, e.g., `olivares_app`): must be `NOSUPERUSER NOBYPASSRLS`. The engine refuses to start against a superuser or `BYPASSRLS` role.
  - `--owner-dsn` (optional owner/app split, e.g., `olivares_owner`): must be `NOSUPERUSER NOBYPASSRLS`; owns tables and runs DDL migrations.
  - `--admin-dsn` (cross-tenant admin role, e.g., `olivares_admin`; Olivares AI Community needs it or the tenant inventory routine to start): must be `NOSUPERUSER BYPASSRLS`; used for DR backups, tenant inventory, and cross-tenant operations.
- **Secret-safe DSN references:** Pass DSNs via `file:/etc/olivares/secrets/app.dsn` (`0600`) or `env:DATABASE_URL`, never as raw credentials in process arguments.

## 1. Size PostgreSQL connection pools

Each Olivares AI node opens more than just its application pool. Size PostgreSQL `max_connections` to cover every connection class across all nodes:

| Connection class | Controlled by | Per-node footprint | Purpose |
| --- | --- | --- | --- |
| Application pool | `OLIVARES_DB_MAX_CONNS` (default `20`) | Up to `OLIVARES_DB_MAX_CONNS` | Tenant-scoped runtime reads and writes under RLS |
| HA leader lock | Dedicated keepalive session | `1` persistent connection | Holds session-level advisory lock `olivares.leader.v1` |
| Cross-tenant admin pool | `--admin-dsn` | Bounded admin pool | Background tenant inventory, DR dumps, cross-tenant jobs |
| DDL / migration session | `--owner-dsn` (or `--dsn` in single-role mode) | Transient at boot or `migrate apply` | Runs expand-contract migrations under an advisory lock |
| DR coordination lock | Dedicated single session | Transient during `olivares dr` | Serializes backup/restore operations without competing with the app pool |

Use the following capacity formula for `max_connections`:

```text
max_connections >= (nodes * (OLIVARES_DB_MAX_CONNS + admin_conns + 4)) + superuser_reserved_connections + ops_headroom
```

For a two-node active-passive HA deployment using the default `OLIVARES_DB_MAX_CONNS=20` and a small admin pool, the default PostgreSQL `max_connections = 100` provides adequate headroom. For high-concurrency multi-tenant clusters, increase `OLIVARES_DB_MAX_CONNS` in your service environment and raise PostgreSQL `max_connections` accordingly:

```bash
# Example: systemd drop-in or environment file (/etc/olivares/olivares.env)
OLIVARES_DB_MAX_CONNS=32
```

If `OLIVARES_DB_MAX_CONNS` is unset, non-positive, or non-numeric, Olivares AI logs a warning and falls back to `20` rather than running an unbounded pool.

## 2. Configure external connection poolers safely

Olivares AI is designed to work cleanly through a session-mode connection pooler (such as PgBouncer) without fragile startup-packet hacks:

1. **Require `pool_mode = session`:** Never point Olivares AI at a transaction-mode (`pool_mode = transaction`) or statement-mode pooler.
   - **Fail-closed `search_path` pinning:** On every new physical connection, Olivares AI pins `search_path` to the engine schema via `SELECT pg_catalog.set_config('search_path', $1, false)` during both connection validation and post-connect admission, and verifies the returned value. It deliberately adds nothing to `RuntimeParams` in the startup packet so poolers never reject connections with `FATAL: unsupported startup parameter`. Under transaction pooling, session-scoped `search_path` state is lost or reset between transactions.
   - **Session-level advisory locks:** HA leader election (`olivares.leader.v1`), schema migration serialization, and DR restore coordination rely on PostgreSQL session-level advisory locks (`pg_try_advisory_lock`). Transaction pooling multiplexes backend sessions and breaks advisory lock ownership.
2. **Do not strip startup parameters silently:** Avoid `ignore_startup_parameters` workarounds intended to drop security-sensitive settings; Olivares AI verifies `search_path` on every physical connection and refuses connections if an intermediary rewrites it.
3. **Preserve TCP keepalives:** Ensure idle timeouts between Olivares AI, the pooler, and PostgreSQL do not sever the leader-election session silently.

Minimal PgBouncer configuration excerpt for Olivares AI:

```ini
[pgbouncer]
pool_mode = session
max_client_conn = 200
default_pool_size = 40
server_reset_query =
tcp_keepalive = 1
```

## 3. Validate roles and manage expand-contract migrations

Before any engine or PostgreSQL upgrade, verify the role posture and inspect applied migrations.

### Verify role posture without modifying state

```bash
olivares db check \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --strict
```

- Exit `0`: all probed roles satisfy boot guards.
- Exit `1`: a role fails a boot requirement (for example, `SUPERUSER`, `BYPASSRLS` on `--dsn`/`--owner-dsn`, or missing `BYPASSRLS` on `--admin-dsn`).
- Exit `6`: a connection or access error prevented a verdict.

### Inspect migration history

```bash
olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
```

Olivares AI uses an online **expand-contract** schema model (`schema_migrations_core` plus per-module tracking tables). Rolling the binary back across a `contract` migration is unsafe; always check `migrate status` before planning a downgrade.

### Satisfy the owner/app split privilege preflight

In the owner/app split, boot verifies before its first durable schema change that `olivares_app` will hold effective DML privileges on newly created relations. Choose one of the two supported workflows:

```bash
# Option A: Default privileges for future tables (configured automatically by `olivares db init --owner-role`)
psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'ALTER DEFAULT PRIVILEGES IN SCHEMA public
     GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO olivares_app;'

# Option B: Explicit three-phase rollout (migrate -> grant -> serve) for manual-grant environments
olivares migrate apply \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn

psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app;'

olivares serve \
  --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn
```

`olivares migrate apply` applies the schema and exits without opening listeners, running leader election, or accepting `--admin-dsn`.

## 4. Execute a PostgreSQL major-version upgrade (15 to 16, 17, or 18)

When upgrading PostgreSQL across major versions, plan for three Olivares AI specifics:

1. **DR restore control contract:** Enrolled DR restore controls are bound to the PostgreSQL major version (verified contracts: **15, 16, 17, and 18**). A control is never auto-repaired after an in-place `pg_upgrade`; if its catalog or permissions no longer match the new major version, DR verification refuses it.
2. **PostgreSQL 17+ `pg_maintain` guard:** Starting in PostgreSQL 17, the predefined `pg_maintain` role grants `MAINTAIN` privileges. Olivares AI checks `server_version_num` and refuses application roles that hold effective `MAINTAIN` / `pg_maintain` privileges. Ensure your upgrade scripts do not grant `pg_maintain` to `olivares_app`.
3. **Client binary parity:** Ensure `pg_dump` and `pg_restore` on the Olivares AI host match the new PostgreSQL major version before running post-upgrade backups.

### Step-by-step upgrade procedure

1. **Run pre-upgrade health and migration checks:**

   ```bash
   olivares doctor
   olivares db check --dsn file:/etc/olivares/secrets/app.dsn --owner-dsn file:/etc/olivares/secrets/owner.dsn --admin-dsn file:/etc/olivares/secrets/admin.dsn --strict
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

2. **Take and verify an encrypted DR backup before touching PostgreSQL:**

   ```bash
   sudo olivares login
   sudo install -d -m 0700 /var/backups/olivares
   BUNDLE="/var/backups/olivares/pre-pg-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle"
   sudo olivares dr backup \
     --data-dir /var/lib/olivares \
     --engine postgres \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --out "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass

   sudo olivares dr verify \
     --in "$BUNDLE" \
     --passphrase-file /run/secrets/dr-pass \
     --scratch-dsn file:/run/secrets/scratch.dsn
   ```

3. **Drain and stop Olivares AI nodes:**
   Stop standby nodes first, then the active leader. The leader resigns its advisory lock within the 5-second resignation deadline so no active sessions remain open against PostgreSQL.
4. **Upgrade PostgreSQL (recommended: clean target + logical restore, or staged `pg_upgrade`):**
   - **Clean target cluster (recommended for major jumps):** Provision the new PostgreSQL major instance, initialize roles with `olivares db init`, install matching `postgresql-client-<major>`, and restore the verified DR bundle (setting `--owner-dsn file:/etc/olivares/secrets/owner.dsn` if using the owner/app split).
   - **In-place `pg_upgrade`:** Follow the upstream PostgreSQL `pg_upgrade` procedure, run `VACUUM ANALYZE`, update `postgresql-client-<major>` on the Olivares AI host, and re-enroll/re-verify your DR restore posture before resuming scheduled backups.
5. **Re-verify roles, start Olivares AI, and run post-upgrade validation:**

   ```bash
   olivares db check \
     --dsn file:/etc/olivares/secrets/app.dsn \
     --owner-dsn file:/etc/olivares/secrets/owner.dsn \
     --admin-dsn file:/etc/olivares/secrets/admin.dsn \
     --strict

   # Start the service, then verify readiness and schema state
   curl -fsS https://olivares.internal:8443/readyz
   olivares status
   olivares doctor
   olivares migrate status --engine postgres --dsn file:/etc/olivares/secrets/app.dsn
   ```

6. **Capture a fresh baseline DR backup on the new PostgreSQL major version** and verify it with `olivares dr verify --scratch-dsn ...`.

## Troubleshooting

| Symptom | Likely cause | Resolution |
| --- | --- | --- |
| `FATAL: sorry, too many clients already` | `OLIVARES_DB_MAX_CONNS` × nodes plus leader/admin/ops connections exceed PostgreSQL `max_connections` | Lower `OLIVARES_DB_MAX_CONNS` or raise PostgreSQL `max_connections` using the capacity formula above |
| Boot fails with `search_path reads back as ...` or advisory lock instability | Pooler configured in `transaction` or `statement` mode, or middleware rewriting `search_path` | Switch PgBouncer to `pool_mode = session` and disable query/session rewrites |
| `olivares db check --strict` exits `1` after upgrade | `olivares_app` gained `SUPERUSER`, `BYPASSRLS`, or (on PostgreSQL 17+) `pg_maintain` | Revoke elevated roles from `olivares_app` and re-run `olivares db check --strict` |
| Boot refuses upgrade with privilege preflight error (`SQLSTATE 42501` prevented) | Owner/app split lacks default privileges or manual `GRANT` on new tables | Run `ALTER DEFAULT PRIVILEGES` or execute the `migrate apply` → `GRANT` → `serve` sequence |
| `DR restore control contract: PostgreSQL major <major> is unsupported` | Server major is outside 15-18, or in-place `pg_upgrade` left a stale major-version control | Upgrade to PostgreSQL 15-18 and validate a fresh DR backup/restore cycle on the target major |
| `pg_dump: server version mismatch` during backup | Host `postgresql-client` package is older than the upgraded PostgreSQL server | Install `postgresql-client-<major>` matching the server and confirm `pg_dump --version` |

## Security and governance notes

- **Row-level security integrity:** Never relax the `NOSUPERUSER NOBYPASSRLS` requirement on `--dsn` or `--owner-dsn` to work around a migration or upgrade error. Doing so silently disables `FORCE ROW LEVEL SECURITY`.
- **Credential hygiene:** Keep DSN files at mode `0600` owned by the service user, and never pass raw passwords in shell arguments or unit files.
- **Audit continuity:** Always pair major-version upgrades with an encrypted `olivares dr` backup and keep the audit signing key (`OLIVARES_AUDIT_SIGNING_KEY_FILE`) and KEK under separate custody.

## Frequently asked questions

### Can I use PgBouncer in transaction pooling mode with Olivares AI?

No. Olivares AI pins `search_path` per physical connection with fail-closed verification and uses session-level PostgreSQL advisory locks for HA leader election (`olivares.leader.v1`), migration serialization, and DR coordination. Use `pool_mode = session` or connect directly to PostgreSQL with `OLIVARES_DB_MAX_CONNS` tuned to your `max_connections` budget.

### What happens if I do not set `OLIVARES_DB_MAX_CONNS`?

Olivares AI automatically caps the PostgreSQL application pool at `20` connections per node. Setting a non-positive or invalid value logs a warning and falls back to `20`.

### Which PostgreSQL major versions are supported for DR restore controls?

PostgreSQL 15, 16, 17, and 18 have verified DR restore control contracts. Always keep your host `pg_dump` and `pg_restore` binaries aligned with the PostgreSQL server major version and run a scratch verification drill after every major upgrade.
