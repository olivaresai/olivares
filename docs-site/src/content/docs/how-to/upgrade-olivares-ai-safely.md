---
title: "Upgrade Olivares AI safely"
description: >-
  Controlled upgrades across DEB, RPM, Docker Compose, and Olivares AI
  Server, pre-upgrade snapshots and DR backups, health verification, safe
  rollback, and edition transitions between Community, Engineer, and Business.
---

An Olivares AI upgrade replaces the engine binary while preserving your data directory, audit signing keys, and TLS material. The engine applies forward schema migrations automatically at startup. Because an older binary refuses a newer core schema, always take a verified backup before upgrading.

For detailed channel and air-gapped bundle options, see [Upgrade and roll back](/how-to/upgrade-and-rollback/).

## 1. Pre-upgrade snapshot and backup best practices

Before any upgrade - including routine patch releases - take a disaster-recovery backup with the **currently installed** release:

While the engine is running, `olivares dr backup` records the backup on the
audit ledger through the engine. Sign the CLI in once under the same account
that runs the backup (`sudo` runs as `root`, so signing in as your own non-root
account is not enough), or pass `--token-file <file>` (or `OLIVARES_TOKEN`):

```bash
sudo olivares login
```

Sign in with a superadmin account, or use a superadmin's token (`olivares tokens issue --superadmin`): the backup's ledger entry is the whole server's, so an organization's token, whatever its role, is refused before the backup starts.

```sh
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --out /var/backups/olivares/pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

For PostgreSQL deployments, pass `--engine postgres` with `--dsn`, `--owner-dsn`, and `--admin-dsn` (required by `pg_dump` against `FORCE ROW LEVEL SECURITY` tables). Verify the bundle before touching the binary:

```sh
sudo olivares dr verify \
  --in /var/backups/olivares/pre-upgrade-<timestamp>.drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

Keep the passphrase file or KMS key (`--kek-key-file`) off-box. On systemd DEB and RPM hosts, package upgrades also capture a local pre-migration snapshot under `/var/lib/olivares/backups/pre-upgrade/` (retaining the last 3); PostgreSQL hosts require `--admin-dsn` in `/etc/olivares/olivares.env` and `pg_dump`.

## 2. Upgrade by installation method

### Debian and Ubuntu (DEB)

Community:

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares
```

Engineer or Business (from the licensed channel configured by `olivares activate`):

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares-business
```

### RHEL, AlmaLinux, Rocky Linux, and Fedora (RPM)

Community or paid editions (updates `olivares` or `olivares-business` together with `olivares-selinux` on SELinux targeted hosts):

```sh
sudo dnf upgrade 'olivares*'
```

Package upgrades restart a running `olivares` service on the new version after capturing the pre-migration snapshot, and leave a stopped service stopped.

### Docker and Docker Compose

Pull the target image tag and recreate the container against the same persistent data volume:

```sh
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up -d
```

Containers activated for Engineer or Business automatically download the matching licensed build into `ota/` inside the data volume before serving. Do not run `olivares upgrade` against a package-managed `/usr/bin/olivares` binary (it exits `2` by design).

### Olivares AI Server (appliance) and standalone binaries

On Olivares AI Server, trigger the appliance update unit:

```sh
# Licensed Olivares AI Engineer or Business builds only (without a license, this unit exits without updating):
sudo systemctl start olivares-appliance-update.service

# Community builds (unlicensed):
sudo dnf upgrade
```

On standalone binary installs (`install.sh`), preview the plan first, then apply:

```sh
olivares upgrade --check
sudo olivares upgrade
```

For licensed standalone binaries, specify the active edition (`--edition engineer` or `--edition business`) so the binary does not pull the Community-only public channel.

## 3. Verify health after the upgrade

Confirm the running version, channel status, and host checks:

```sh
olivares version
olivares upgrade --check
sudo olivares doctor
```

Verify both liveness and readiness endpoints on the engine's HTTPS listener:

```sh
curl -fsS -k https://127.0.0.1:8443/healthz
curl -fsS -k https://127.0.0.1:8443/readyz
```

`/healthz` confirms the HTTP server is responding (`200 {"status":"ok"}`); `/readyz` confirms the store ping (and HA leadership where applicable) is healthy before you route traffic back to the node.

## 4. Safe rollback

`olivares upgrade --force-rollback` allows installing an older executable and logs an audit entry, **but an older binary refuses a core schema newer than it supports** (including additive migrations). Never edit migration history.

To roll back after a schema advance:

1. Stop the engine (`sudo systemctl stop olivares` or stop the container).
2. Preserve the upgraded data directory, configuration, TLS material, and external sealer keys for reconciliation.
3. Use the **previous release's binary** to restore the pre-upgrade `.drbundle` taken in step 1 (see [Back up and restore](/how-to/backup-and-restore/)).
4. Confirm ledger continuity and audit key verification succeed, then start the previous release and re-check `/readyz`.

## 5. Edition transitions (Community → Engineer → Business)

Per the edition model:

- **Community** (free, AGPL-3.0) provides single-user and small-server essentials: sessions, chat, personal providers, terminal, files, Git, local users, backup, update, OS confinement, and the signed audit record.
- **Engineer** (US$19/month or US$190/year, 1 active server) includes everything in Community plus the multi-session cockpit, access map, rules, skills, knowledge, MCP servers, usage and limits, folder grants to people, shared providers, and agent-used secrets.
- **Business** (US$99/month or US$990/year, 1 active server) includes everything in Engineer plus organization identity (SSO/LDAP), groups and departments, admin-assigned providers and limits, member portal, cross-person oversight, connections, record export/retention, compliance, and fleet management. All four Business families are included with no per-user limit.

To transition in place from Community to Engineer or Business:

```sh
sudo olivares activate
sudo olivares license status --data-dir /var/lib/olivares
```

On DEB and RPM hosts, `olivares activate` configures the licensed channel and switches the package to `olivares-business` (which carries both Engineer and Business). If the licensed channel does not yet have your current engine version, run `sudo olivares edition-switch` once published. To move a license to another server, run `sudo olivares deactivate` on the old host (or `sudo olivares activate --transfer` on the new one, up to 3 transfers per 30 days).

If a license is deactivated or lapses, stored data remains readable, exportable, and removable; paid routes return `403 edition_required` until reactivated.
