---
title: "Govern AI agents with read-only DB roles and approvals"
description: "Pair least-privilege read-only SQL roles for AI investigation with Olivares AI approval gates and signed audit verification for schema migrations."
draft: false
---

AI coding agents can diagnose slow queries, inspect schemas, and draft SQL migrations in minutes, yet a single unreviewed `DROP TABLE`, `TRUNCATE`, or unindexed table lock in production can cause an outage. The safest operational pattern splits database work into two strict phases: **read-only investigation** with a least-privilege database role, and **human-approved migration execution** recorded in a tamper-evident audit ledger.

This playbook shows how to combine PostgreSQL role isolation with Olivares AI governance controls across Community, Engineer, and Business editions.

:::note[Edition mapping]
Every edition of Olivares AI (Community, Engineer, and Business) includes OS-confined sessions, deny-by-default RBAC, the approval engine with its two-distinct-human floor for critical actions, emergency stop, deny-closed hook and MCP checks, Git publication approval, the sealed secret store, and local ledger verification (`olivares audit verify`). Managed MCP servers, session secrets, the read-only PostgreSQL content connector, and the access map require **Olivares AI Engineer**. Managed database connections, custom approval policies, external Cedar/OPA policy engines, and off-box audit export require **Olivares AI Business**.
:::

## Architecture: separate investigation from mutation

Never give an interactive AI agent session direct write credentials to a production or staging database. Instead, enforce a hard boundary between reading state and mutating schema:

| Phase | Database privilege | Olivares AI control | Edition |
|---|---|---|---|
| **1. Schema and incident investigation** | Read-only SQL role (`SELECT` only, `default_transaction_read_only = on`, bounded `statement_timeout`) | OS-confined session, sealed secret store, deny-closed hook and MCP checks | Community, Engineer, Business |
| **2. Governed context and drift detection** | Read-only PostgreSQL content connector (`olivares.pg-content`) and `pgaudit` access-edge observation | Governed knowledge retrieval, managed MCP servers, permitted-vs-observed access map | Engineer, Business |
| **3. Migration authoring and review** | No live write connection in the agent session | Git publication approval (`push`, pull request, merge) for migration SQL files | Community, Engineer, Business |
| **4. Migration execution** | Dedicated migration role held outside interactive sessions | Plan-hash-bound, time-boxed approval request with server-side separation of duty; two-distinct-human floor for critical actions | Community (fixed floor), Business (custom approval policies, managed DB connections) |
| **5. Post-change verification** | Read-only verification queries | Tamper-evident Ed25519 audit ledger (`olivares audit verify`); SIEM pull export | Community (local verify), Business (off-box export) |

## 1. Create a least-privilege read-only SQL role

Start at the database layer so even a misconfigured prompt or tool call cannot modify data. In PostgreSQL, create a dedicated read-only role for AI investigation and pin both read-only transactions and a statement timeout directly on the role:

```sql
-- Run as a database administrator on the target database.
CREATE ROLE ai_investigator_ro LOGIN PASSWORD 'replace-with-strong-password';

-- Prevent any accidental writes or runaway analytical queries at the session level.
ALTER ROLE ai_investigator_ro SET default_transaction_read_only = on;
ALTER ROLE ai_investigator_ro SET statement_timeout = '30s';
ALTER ROLE ai_investigator_ro SET lock_timeout = '5s';

-- Restrict schema access explicitly; never grant CREATE on public.
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA app_schema TO ai_investigator_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA app_schema TO ai_investigator_ro;
ALTER DEFAULT PRIVILEGES IN SCHEMA app_schema
  GRANT SELECT ON TABLES TO ai_investigator_ro;
```

Verify that the role cannot write before storing its credential:

```bash
psql "postgresql://ai_investigator_ro@db.internal:5432/appdb?sslmode=require" \
  -c "SHOW default_transaction_read_only;" \
  -c "CREATE TEMP TABLE probe(id int);"
```

PostgreSQL must return `on` for `default_transaction_read_only` and reject `CREATE TEMP TABLE` with `ERROR: cannot execute CREATE TABLE in a read-only transaction`.

If you want agents to search operational rows as governed knowledge documents rather than running ad-hoc SQL, connect the database with the read-only PostgreSQL content connector (`olivares.pg-content`, Olivares AI Engineer). It enforces `SELECT`-only validation, a `READ ONLY` session check at startup, and least-privilege role access. See Postgres as a governed context source (Olivares AI Engineer).

## 2. Keep database credentials out of agent transcripts

Never paste connection strings into prompts, `.env` files inside a shared repository, or shell history.

- **Community:** Store credentials in the server's sealed store and keep personal secrets inside your private vault. No secret held by Olivares AI is written in plain text to logs, transcripts, the audit ledger, or backups.
- **Engineer:** Register read-only database credentials as session secrets granted to specific people and expose database tooling through administrator-managed MCP servers. Every secret use is recorded in the audit ledger with the person and session, never the secret value.
- **Business:** Configure managed database connections and managed session credentials granted to people, groups, or departments so the agent never receives the underlying database credential directly.

## 3. Route schema migrations through Git and approval gates

When an agent diagnoses an issue that requires a schema change (such as adding an index, altering a column, or creating a migration file), keep the agent's session strictly on the read-only role and require two independent checkpoints before anything touches the database:

1. **Author the migration as code in Git.** Have the agent write the idempotent SQL migration (for example, `migrations/20261215_add_orders_idx.sql` using `CREATE INDEX CONCURRENTLY`) and review the diff in the session. Use Olivares AI Git publication approval so pushing and opening a pull request require explicit human sign-off.
2. **Open a plan-hash-bound approval request for execution.** Any governed action that mutates infrastructure or runs a migration passes through the Olivares AI approval engine. Each request is bound to the exact plan hash, opens deny-closed, and carries an expiration window.
3. **Enforce separation of duty.** Run the component or workflow that opens approval requests under a dedicated service account that is never a member of the human approver pool. Olivares AI enforces separation of duty, duplicate-decider prevention, and expiry server-side: the requester cannot approve their own request, a system token cannot approve at all, and an expired request can never bind.
4. **Apply the two-distinct-human floor for critical migrations.** In every edition, critical actions and re-enabling the emergency stop require two distinct human approvers. With Olivares AI Business, you can also attach custom approval policies to adjust risk tiers, bind approvals to a change record, or layer restrict-only Cedar/OPA rules (`OLIVARES_PDP_ENGINE=cedar` or `opa`) that block destructive DDL outside approved maintenance windows.

:::caution[Never reuse the migration role for investigation]
Keep the `ai_migrator` role out of interactive agent sessions. Execute approved migrations only from your controlled deployment runner or a dedicated, audited operator step after the approval decision is committed to the ledger.
:::

## 4. Monitor drift and verify the audit ledger

After a migration runs, verify both the database posture and the cryptographic integrity of the Olivares AI audit record:

1. **Check local audit integrity (every edition).** Run the local verifier on the Olivares AI host to confirm that the append-only, hash-chained, Ed25519-signed ledger has not been tampered with:

```bash
sudo -u olivares olivares audit verify \
  --data-dir /var/lib/olivares \
  --tenant <tenant-id>
```

2. **Review least-privilege drift (Olivares AI Engineer and Business).** Pair PostgreSQL `pgaudit` logging with the Olivares AI access map to compare permitted vs. observed R/RW edges. If an investigation identity ever shows an unexpected write attempt, trigger the emergency stop and revoke the credential.
3. **Archive proof off-box (Olivares AI Business).** Pull the signed ledger into your SIEM or WORM archive via `GET /v1/audit/export` (`cef`, `leef`, `syslog`, `otlp`, or `ocsf`) so compliance auditors can re-verify the approval chain offline.

## Related guides

- [Govern and approve (human-in-the-loop)](/how-to/govern-and-approve/): RBAC roles, the restrict-only Cedar/OPA policy seam, and approval engine guarantees.
- Postgres as a governed context source (Olivares AI Engineer): three-layer read-only PostgreSQL ingestion with ACL mapping and RLS passthrough.
- [Harden a deployment](/how-to/security-hardening/): secure defaults, approver service accounts, and off-box evidence.
