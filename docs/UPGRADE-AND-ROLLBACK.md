<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->
# Upgrading, rolling back, and reconfiguring

The operator runbook for moving an Olivares AI deployment between versions safely, and
for knowing which configuration changes take effect live versus needing a restart. It
covers all three self-hosted paths (Docker / Compose, native systemd packages, and the
Helm chart) and the single static binary they all share.

It assumes the secure-by-default posture from [`SECURITY-HARDENING.md`](SECURITY-HARDENING.md)
and the disaster-recovery procedure in [`DR-RUNBOOK.md`](DR-RUNBOOK.md); back up before any
upgrade.

---

## 0. The model in one paragraph

The engine is a single binary; an upgrade is a **new image/binary over the same data
directory** (the SQLite store or your Postgres, the audit signing key and the TLS
material persist). On boot the engine applies any new schema migrations itself,
idempotently, using the **expand-contract** model. An older binary refuses a core schema
version newer than it supports, including additive migrations. Take a DR backup before
upgrading; returning to an older release after a schema advance requires restoring that
pre-upgrade point (§5).

A restore checks the target's effective execution-environment identity before writing.
If `OLIVARES_EXECUTION_ENVIRONMENT_ID` differs from the identity in the bundle, the
command now refuses, including with `--force`. Remove the target override or set it to
the source identity for both `dr restore` and `serve`, then retry. Restore does not
change service configuration or create a new identity during this check. An unreadable
or malformed target identity also refuses. For a bundle without an identity, supply the
source identity through that variable or add the provider accounts again. Restore the account files as well, and keep the source server stopped;
the [DR runbook](DR-RUNBOOK.md) describes what the bundle carries.

There are **two ways to move the binary forward**, both landing on that same
image/binary-over-the-same-data model: **(a)** your platform's package/image swap (Docker,
Compose, systemd package, Helm: §4), and **(b)** the self-serve **`olivares upgrade`**
command, which downloads the next signed release for your **channel**, verifies it
**offline** against the embedded OTA key, and swaps the binary atomically. Automatic
rollback covers a failed executable version probe, not database recovery (§7). The
Kubernetes/Helm path is **declarative**: you set the image and the
Olivares AI Business operator source rolls it, so you do not run `olivares upgrade` inside a pod; the
command is for binary/systemd/compose installs. In a Docker or Podman container the image
cannot change, so `olivares upgrade` stores the release in the data volume (`ota/` under the
data directory) and every start of the image binary runs it while it is newer than the image or the same version built differently;
there is no swap and no `.bak-*` backup there, and removing `ota/` returns to the image's
binary. The release runs only when `ota/` belongs to the engine's account. The engine takes
write access to `ota/` away from its group and from others; where the volume does not let it,
or `ota/` belongs to another account, each start logs the reason and runs the image's binary,
and `olivares upgrade` refuses the directory. Run commands as the engine's account, not as another one
([Docker and Compose](https://docs.olivares.ai/how-to/install-a-license/#docker-and-compose)).
On a package install (deb, rpm, apk, Arch) the package manager owns `/usr/bin/olivares`, so
there `olivares upgrade` refuses to replace it in place (exit 2, before any download) and names
the package route (the package manager, as in §4; on the Olivares AI appliance its update
service); `--check` still shows the plan, and `--target` still replaces a path you name.

> **No hot-patching, ever.** A Go binary is **not** live-patched in place. An upgrade
> always installs a new binary and restarts the process. "Zero downtime" is a graceful
> **drain + handover** (§9), not an in-process patch. What *does* apply live is **data and
> configuration**: sources, connectors, secrets, policy and the license all hot-reload
> without a restart (§6); that is data/config reload, not code patching.

---

## 1. Versioning and the image coordinate

Release and container tags use bare `MAJOR.MINOR`: release <!-- release -->`1.0.7`<!-- /release -->, image tags <!-- release -->`:1.0.7`<!-- /release --> and `:latest`;
FIPS/STIG variants are Olivares AI Business artifacts. See [versioning](../INSTALL.md#versioning).

The official registry is **Docker Hub**:

```
docker.io/olivaresai/olivares
```

`ghcr.io/olivaresai/olivares` is the fallback and carries identical content **by digest**:
GoReleaser builds and signs on ghcr.io, then, once the release is published, the release's
`mirror-dockerhub` job copies that exact digest to Docker Hub with `cosign copy`, signatures and
attestations included.
Reach for it when Docker Hub is unreachable or its **anonymous-pull rate limit** bites:
ghcr.io does not rate-limit anonymous pulls of public images. **In production, pin by
digest**; a tag is mutable, a digest is exactly what you verified:

<!-- release -->
```sh
cosign verify docker.io/olivaresai/olivares:1.0.7 \
  --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
# then resolve and use the digest you verified (same value on either registry):
crane digest docker.io/olivaresai/olivares:1.0.7   # -> sha256:<…>
```
<!-- /release -->

---

## 2. How schema migrations work (so you can trust the upgrade)

- **Applied automatically at boot**, idempotently: a version already recorded is skipped,
  so re-running the same image is a no-op. A transactional migration commits with its
  tracking row in one transaction; the one exception is an online `CREATE INDEX CONCURRENTLY`
  migration, which runs outside a transaction and, on mid-way failure, leaves a droppable
  `INVALID` index (and no tracking row) that a re-run retries. Either way the bookkeeping is
  never left inconsistent.
- **Expand-contract (parallel change).** An `expand` is additive and online-safe (a new
  nullable column, a new table/index, a backfill); a `contract` is the destructive cleanup
  (drop a column, `SET NOT NULL`, drop a table) and ships **a release after** the expand it
  completes. A CI linter enforces that expands are additive-only.
- **HA-safe, with a deadline you should know about.** On Postgres, schema changes run under a
  cluster-wide advisory lock, so when several replicas boot at once exactly one migrates and
  the others wait. On SQLite there is a single writer, so there is nothing to serialize.

  **A waiting replica gives up after 5 minutes and exits non-zero.** That budget is a
  constant, and it is *smaller* than what the migrating replica is allowed to take: the
  migrating one gets **10 minutes per guard unit** (not for all of them together), plus 3+2
  minutes to close the guard rollout, plus a `migrate.Apply` leg with no ceiling of its own.
  So on a large or contended database it is entirely possible, with nothing broken, for the
  leader to be inside its own limits while every other replica fails to start.

  **What you see, and what to do.** Each waiting replica logs
  `waiting for the migration coordination lock; another node is migrating`, naming the
  holder's pid, every attempt and then every tenth. If it gives up, the pod exits with an
  error naming the holder and Kubernetes restarts it: **with a fresh 5-minute budget each
  time**. That is a crash-loop that resolves itself the moment the leader finishes; it is not
  a stuck deployment, and it needs no intervention beyond patience proportional to the
  migration. Watch the leader's log to know how long that is.

  **The one case that does not resolve itself** is a leader that dies *without closing its
  TCP connection* (host loss, a power cut, a destroyed VM, or a network partition) rather
  than being killed (a kill sends FIN, PostgreSQL reaps the backend and the lock is released
  immediately). The server-side backend then survives holding the advisory lock until the
  server's own TCP keepalives reap it, which with default settings is **hours**. Every
  replica that boots meanwhile burns its 5 minutes and exits, and the log line will tell you
  `another node is migrating`, which in this case is **false**: nobody is migrating, the
  holder is a corpse. Confirm it (the named pid is not a live node of yours), then release it
  deliberately:

  ```sh
  psql "$DSN" -c "SELECT pg_terminate_backend(<pid-from-the-error>)"
  ```

  Only ever do that against a pid you have confirmed is not a running instance: terminating a
  live migrator is how two nodes end up running DDL at once, which is the exact thing this
  lock exists to prevent.

You can see exactly what a database carries, without a SQL client, with the read-only:

```sh
olivares migrate status --data-dir /var/lib/olivares          # sqlite
olivares migrate status --engine postgres --dsn "$DSN"        # postgres (file:/env: refs ok)
```

It lists every applied migration, its **phase** (`expand`/`contract`) and apply time, and
flags any that were reverted. It opens a transient read-only connection and is safe to run
against a live engine. For a deployment under systemd, run it as the service user, e.g.
`sudo -u olivares olivares migrate status --data-dir /var/lib/olivares`; in a container,
`docker exec olivares /usr/local/bin/olivares migrate status --data-dir /var/lib/olivares`.

---

## 3. Before you upgrade

> [!IMPORTANT]
> **Configuration compatibility note.** A configured-but-unreadable file or malformed JSON now aborts startup, instead of warning and silently omitting the requested control, for `OLIVARES_AGENTCORE_EXPORT_CONFIG`, `OLIVARES_AGENT_GATEWAY_CONFIG`, `OLIVARES_APPROVAL_BRIDGE_CONFIG`, `OLIVARES_AUDIT_ARCHIVE_CONFIG`, `OLIVARES_CLAUDE_ADMIN_ACTUATOR_CONFIG`, `OLIVARES_CLAUDE_ERASER_CONFIG`, `OLIVARES_CLAUDE_FILES_CONFIG`, `OLIVARES_DEPLOY_EXECUTOR_CONFIG`, `OLIVARES_HITL_CONFIG`, `OLIVARES_HOOK_PEP_CONFIG`, `OLIVARES_INFERENCE_PROXY_CONFIG`, `OLIVARES_NHI_ACTUATORS_CONFIG`, `OLIVARES_NOTIFY_CONFIG`, `OLIVARES_ORCH_DISPATCH_CONFIG`, `OLIVARES_PIV_CONFIG`, `OLIVARES_RATELIMIT_CONFIG`, `OLIVARES_SANDBOX_RUNTIME_CONFIG`, `OLIVARES_SOURCES_CONFIG`, `OLIVARES_VOICE_CALL_CONFIG`, and `OLIVARES_VOICE_DISPATCH_CONFIG`; invalid `OLIVARES_AUDIT_SPOOL_MAX_BYTES` likewise aborts. Unset values remain optional. The new `OLIVARES_SESSION_BUDGET_AVAILABILITY` and `OLIVARES_SESSION_CONTEXT_AVAILABILITY` controls accept `fail-open` or `fail-closed`; when unset, both are `fail-closed` in every edition, and an invalid posture resolves fail-closed.

1. **Record the current digest** so you have an exact rollback target:
   ```sh
   docker inspect --format '{{index .RepoDigests 0}}' olivares   # Docker
   # Compose: note the OLIVARES_IMAGE digest in your .env; Helm: the live image.digest value
   ```
2. **Back up.** Before upgrading, use the currently installed release to take a DR bundle
   (store snapshot + signing and sealer keys + chain tips): see [`DR-RUNBOOK.md`](DR-RUNBOOK.md).
   Keep its passphrase separately, along with the original TLS material, any sealer key
   supplied by an environment variable, and configuration; the bundle does not replace those. `olivares upgrade` backs up the
   executable only, not the database.
   For the PostgreSQL recovery route in §5, use native `pg_dump` and `pg_restore` tools
   whose major version matches both the source and restore servers. Confirm all four
   versions before taking the backup. PostgreSQL does not guarantee that output from a
   newer `pg_dump` will load into an older server, even when the dump came from that server
   ([PostgreSQL notes](https://www.postgresql.org/docs/17/app-pgdump.html#APP-PGDUMP-NOTES)).
   Restores across PostgreSQL major versions need separate validation.
3. **Note the current migration state:** `olivares migrate status …` (above). After the
   upgrade you compare. Migration phases alone do not establish that an older binary can
   open the upgraded store (§5).

### 3.1 PostgreSQL owner/app split: the effective-privilege preflight

**This only concerns PostgreSQL deployments that run a separate owner role
(`--owner-dsn`).** Single-role PostgreSQL and SQLite are unaffected: there the application
role owns the schema it creates, so there is nothing for a later grant to miss.

In the split the OWNER creates the tables and the APP role only holds DML on them. An
upgrade that adds a relation therefore depends on the app role acquiring privileges on an
object that did not exist when the grants were written. If it does not, the old behavior
was the worst possible one: the migration **committed** (the tracking table advanced and
the relations were created) and the deployment then failed with `SQLSTATE 42501`. Rolling
the binary back does not undo a tracking row, so the estate was left in a state neither
release could serve.

Since this release, boot measures that **before its first durable change**, inside the
migration advisory lock:

- for relations that **already exist**, it measures the app role's *effective* privileges
  on their OIDs;
- for relations this upgrade **still has to create**, the owner session creates one
  ordinary probe table inside a transaction that is **always rolled back**, and measures
  the app role's effective privileges on that fresh OID.

*Effective* is the operative word. A privilege held **directly, through a group role, or
through `PUBLIC`** all count, because all three work at runtime. `pg_default_acl` is
neither consulted nor required: it is a convenient way to provision, not the contract, so
an estate whose grants were applied by hand passes exactly as it should.

If the check fails, boot stops with `ErrPostgresUpgradePrivilegePreflight` and **nothing
has been migrated**: the trackers, relations and receipts are exactly as they were. The
message names the relations, the privileges and the OID it measured. There is deliberately
**no `--force` and no `--skip-preflight`**: a flag on `serve` would mix "I authorize schema
commits" with "I authorize serving" and leave you without an observable boundary.

> [!NOTE]
> **Why `DELETE` on `audit_spool_gaps` is asked for even with the audit spool disabled.**
> That table holds *degrade episodes*: durable records that some evidence was dropped. A
> node only ever **creates** one while `OLIVARES_AUDIT_SPOOL_MAX_BYTES` is positive and
> `on_full` is `degrade`, but the record **outlives the process**. Whichever node starts
> next has to seal it into the signed ledger as a gap marker and remove it, and that
> happens on the first ordinary write regardless of the budget, including after you have
> turned the option off. So the engine asks for `SELECT` and `DELETE` there
> unconditionally, and for `INSERT`/`UPDATE` (the ones that *record* new losses) only
> when the option is actually on.
>
> It asks rather than checks on purpose: deciding whether an episode is pending is a
> cross-tenant read of a `FORCE ROW LEVEL SECURITY` table, which the least-privilege owner
> cannot perform, and the engine will not acquire an admin credential or relax a guard in
> order to look. The standard grants in
> [`deploy/postgres/01-app-role.sql`](../deploy/postgres/01-app-role.sql) already cover
> this; you only meet it on an estate whose grants were narrowed by hand.

**Two supported ways forward.**

**A: let the grants reach future tables** (the convenient route, and what
`olivares db init --owner-role …` sets up for you):

```sh
psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'ALTER DEFAULT PRIVILEGES IN SCHEMA public
     GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO olivares_app'
# then start the service again; nothing else is needed
```

**B: separate the phases deliberately** (`migrate` → `grant` → `serve`), which is the
route for estates whose grants are provisioned by hand or by a change-controlled script:

```sh
# 1. Apply the schema and STOP. No service is opened, no leader election, no listeners.
olivares migrate apply --dsn env:DATABASE_URL --owner-dsn env:OWNER_DSN

# 2. Grant on the relations that NOW EXIST — which is the whole point of the phase.
psql "$OWNER_DSN" -v ON_ERROR_STOP=1 -c \
  'GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO olivares_app'

# 3. Only now start the service.
olivares serve --engine postgres --dsn env:DATABASE_URL --owner-dsn env:OWNER_DSN
```

> [!IMPORTANT]
> **`migrate apply` exiting 0 means the schema was applied. It does NOT mean the node is
> ready.** It never reports `serving_ready`, and it deliberately does not accept
> `--admin-dsn`: the phase performs no cross-tenant read, so an admin credential is not
> merely unused: it is never opened. Step 2 is yours, and step 3 re-runs the full
> preflight against the relations that now exist.

`migrate apply` is idempotent and safe to re-run. It applies the same schema `serve` would,
including the fencing-epoch relation used by leader election, which is materialized in
this phase precisely so your step-2 grant can cover it, and it stops before every runtime
step: no epoch backfill, no audit-spool recompute, no metadata-blinding actuation, no
elector, no listeners. Every connection it opened is closed before it returns.

---

**Variables forwarded to sessions before 1.0.2<!-- release-fixed -->.** Before 1.0.2<!-- release-fixed -->, a variable of the server's
environment forwarded to a session (`env_allow`) could stay readable to the next session in a home
that people share (a profile on the tool's own login, or one with no authorized source). 1.0.2<!-- release-fixed --> masks
it when a session ends, masks at its first start what its records name as forwarded, and masks a
variable forwarded by hand with `olivares session mask-forwarded <variable>...` (`--dry-run` first
lists the files it would touch). A secret forwarded that way before should be changed.

## 4. Upgrade

Pull and **verify** the new image/package first (§1), then:

**Docker (`docker run`)**

The new container starts with the options of this block and with none of the old container's. They are
those of [INSTALL.md](../INSTALL.md#docker): give it the ports, the `OLIVARES_PUBLIC_URL` and any other
option that you installed with. `docker inspect olivares` shows them while the old container exists.

**As written, the block publishes the console on every address of the host.** A container started with the
command of the Docker Hub page, or with this block in the guide of 1.0.6<!-- release-fixed --> or earlier, answers on the host only.
Run `docker port olivares` first. If it shows `127.0.0.1`, write `-p 127.0.0.1:8443:8443 -p 127.0.0.1:8444:8444`
in the block, and leave the `OLIVARES_PUBLIC_URL` line out if the old container had none.

```sh
docker run --rm --entrypoint cat docker.io/olivaresai/olivares@sha256:<new-digest> \
  /usr/share/olivares/olivares-sessions.json >olivares-sessions.json && # the new release's session profiles
test -s olivares-sessions.json &&
apparmor= &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat docker.io/olivaresai/olivares@sha256:<new-digest> /usr/share/olivares/olivares-sessions.conf >olivares-sessions.apparmor &&
  test -s olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
if docker container inspect olivares >/dev/null 2>&1; then
  docker stop olivares && docker rm olivares # the named data volume is NOT removed
fi &&
docker run -d --restart unless-stopped --name olivares --hostname olivares -p 8443:8443 -p 8444:8444 \
  --security-opt no-new-privileges --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined --device /dev/net/tun \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  docker.io/olivaresai/olivares@sha256:<new-digest> \
  serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```
If a step fails, correct what it names and run the whole block again: it stops at the first failure, and
a container already removed is not a failure.
(`--listen :8443` listens dual-stack inside the container; the `-p` host mapping decides who reaches it.)
Without `--device /dev/net/tun` a session reaches HTTP and HTTPS only, and with another
`OLIVARES_PUBLIC_URL` the certificate and the passkeys follow the new address.

`docker run` needs `--security-opt systempaths=unconfined` and the shipped `olivares-sessions.json`: on a
server of two or more people a session mounts a `/proc` of its own, and without them the session does not
start and the refusal names the option or the profile to change. See [INSTALL.md, Docker](../INSTALL.md#docker).

**Docker Compose**

Keep every Compose override used for installation, including
`-f deploy/compose/docker-compose.postgres.yml` for PostgreSQL. The commands below
are for the base SQLite installation; dropping the PostgreSQL override changes
the engine's database selection.

```sh
# set OLIVARES_IMAGE to the new digest in deploy/compose/.env, then:
docker compose -f deploy/compose/docker-compose.yml pull
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
# recreates with the data volume reused and returns only after /readyz is healthy
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares version
```

**Native DEB/RPM packages (systemd)**

```sh
sudo apt-get update
sudo apt-get install -y ./olivares_<new>_linux_amd64.deb      # or: sudo dnf install -y ./olivares-selinux_<new>_linux_noarch.rpm ./olivares_<new>_linux_amd64.rpm
# From the Olivares AI package repository instead of a downloaded file:
sudo apt-get update && sudo apt-get install --only-upgrade olivares   # or: sudo dnf upgrade olivares
sudo systemctl status olivares
sudo journalctl -u olivares --since '5 minutes ago'
```

Do not use `apt-get upgrade` for this: when a release adds a dependency (git, since 1.0), it keeps the
release back and the host stays on the old version; `apt-get install --only-upgrade olivares` installs it.

An upgrade requests a restart of an active, unmasked service without
changing its enablement. A stopped service stays stopped; its next start performs
the snapshot. The appliance package-phase owner still owns its restart. Configuration,
data, and operator-edited systemd drop-ins persist. Fresh installation does not start
the service. Older packages whose removal script stops/disables the service still
print their existing recovery instruction.

If the restart fails, inspect `journalctl -u olivares` and repair the reported cause.
Retry package configuration, then run `sudo systemctl start olivares`. Configuration
retry alone does not start a service left failed or inactive by the unsuccessful
restart. The explicit start preserves the service's enablement.

Before the installed `/usr/bin/olivares serve` opens the store or applies migrations,
it consumes the package's durable request using the service's resolved database
configuration. It writes one completed snapshot per package transaction and database
under `<data-dir>/backups/pre-upgrade/<request-digest>/`: `olivares.db` for SQLite
(`VACUUM INTO`, including committed WAL data), or `dump.pgcustom` for PostgreSQL.
Directories are private and snapshot files are mode `0600`. A service restart reuses
that transaction's completed snapshot; another package upgrade creates a new snapshot
and retains the **last 3** completed snapshots (the current boot's snapshot is always
kept, and older completed snapshots beyond 3 are pruned only after the new snapshot is
durably published and synced). An installation that has never created its SQLite store
has nothing to copy. Same-version package reinstalls (such as `apt install --reinstall`,
`apt remove && apt install`, or `dnf remove && dnf install` of the same version and
edition) run no migration, take no snapshot, and do not require `--admin-dsn` or
`pg_dump`.

On the Olivares AI appliance, the update (`olivares-appliance-update.service`) and the edition
swap (`olivares-edition.service`) also take a read-only btrfs snapshot of the whole
`/var/lib/olivares` volume **before** the package manager starts, when the channel offers a
package to install: they stop a running product, write the snapshot to
`/var/lib/olivares-snapshots/<request-digest>` and start the product again afterwards. The
package request they publish names that volume snapshot, and the engine takes its database
snapshot from that request; a later upgrade outside them (`rpm -Uvh` or `dnf upgrade` by
hand) gets a new request, as above. An edition swap installs another package rather than
upgrading one, so it takes the volume snapshot only. The last three volume snapshots are
kept. With the data volume 95% full or more, the update refuses before it stops the
product or starts the package manager, and says so in its journal; free space and run it
again. The kept snapshots still hold the blocks of data deleted since they were taken, so
deleting files may not bring the volume under 95%: as root, `btrfs subvolume delete
/var/lib/olivares-snapshots/<oldest-digest>` frees the oldest (digests sort by time).
These snapshots are local restore points, not backups: they live on the same disk, so
keep the DR bundle.

The update also keeps, beside its snapshot, the installed version of every Olivares AI
package (`olivares*`: the product, the appliance layer and its SELinux policy), in
`/var/lib/olivares-snapshots/<request-digest>.package/`, downloaded again from the channel
before the package manager starts; a channel that no longer offers those versions does
not hold the update back, and the journal says that a rollback to that point will refuse.
To return to the state before the last update, run `olivares upgrade rollback` as root
(it starts `olivares-appliance-rollback.service` and waits for it), or use the Updates
page's rollback act. It restores the snapshot the last package transaction's request
names and reinstalls the kept packages in one `rpm` transaction (signature required),
then starts the product. Data written since that update is lost, except this server's
current license activation (`activation-refresh.json`, `license.key`,
`channel-credential.tok` and `instance-fingerprint`): rollback takes the activation
request lock (`activation.request.lock`) and keeps the activation the server holds now
so a newer refresh token rotated since the update is never replaced by a retired token
from the restore point (the snapshot's activation files are restored only when the server
holds none). Rolling back to a version below the edition-switch version floor never
weakens that floor: the kept packages are reinstalled, and the edition switch continues
to enforce its floor on any subsequent package swap. It refuses, before it
stops anything, and says why, when the last transaction took no snapshot (an upgrade by
hand or an edition swap), the snapshot is gone, no package is kept, or `rpm`'s test
transaction shows the kept versions cannot go back together. A rollback uses the kept
packages up, so a second one refuses instead of wiping what was written since. A failure
after the stop leaves the product stopped; run the rollback again. A power loss during the
restore leaves a marker, `/var/lib/olivares-snapshots/rollback-in-progress`: the product
does not start while it exists, and an update refuses until the rollback run again finishes
the restore and removes it.

For PostgreSQL, install the matching PostgreSQL client (`pg_dump`) and configure the
service's `--admin-dsn` with a cross-tenant backup role on the same live database as
`--dsn`/`--owner-dsn` (see [DR-RUNBOOK.md](DR-RUNBOOK.md)). Secret `file:`/`env:` references
are resolved by boot, and dump credentials never enter process arguments. An explicit
`--allow-privileged-db-role` remains supported: a proven privileged application
connection may supply the dump when no admin DSN is configured. An ordinary
RLS-limited application connection is never a backup fallback.

The deb and rpm packages check this before they replace anything on plain upgrades: on a
PostgreSQL host with no `--admin-dsn` in the service's `OLIVARES_EXTRA_ARGS` (or in the
PostgreSQL files saved in the data directory), or with no `pg_dump` on the path, the
package refuses the upgrade in one line naming the setting, and the installed version
keeps running. `--allow-privileged-db-role` skips only the admin-DSN check: such a host is
still refused when `pg_dump` is missing. SQLite hosts, fresh installs, and same-version
Debian reinstalls (`apt install --reinstall` and `apt remove && apt install`) are not
refused.

Switching editions (`olivares` → `olivares-business`) on a PostgreSQL host needs the same
`--admin-dsn` and `pg_dump` prerequisites so the first start of `olivares-business` can
capture a pre-migration `pg_dump` before applying commercial migrations:

- **Through the console or CLI switcher (`olivares edition-switch` / `olivares activate`):**
  the switcher checks `/etc/olivares/olivares.env`, saved PostgreSQL files, `--admin-dsn`,
  and `pg_dump` **before** writing private channel files or invoking `apt`, `dnf`, or
  `zypper`. If a prerequisite is missing, it refuses up front in CLI output and in the
  console's switch status while leaving `olivares` (Community) installed, configured, and
  serving.
- **By running the package manager by hand (`apt-get install olivares-business`, `dnf swap
  olivares olivares-business`):** the package manager completes the swap to
  `olivares-business` (so the host never ends with neither edition installed), stages the
  pre-migration snapshot request, leaves the PostgreSQL database untouched and unmigrated,
  leaves `olivares` stopped, and prints one message naming the missing prerequisite
  (`--admin-dsn` or `pg_dump`) and the single act that starts it (`add --admin-dsn=...` in
  `/etc/olivares/olivares.env` or install the PostgreSQL client, then run
  `sudo systemctl start olivares`). Starting `olivares` before fixing the prerequisite
  still refuses before any migration runs (exit 15).

When the distribution ships a `pg_dump` of a different major version than the server's, install a
matching one from the PostgreSQL project's signed PGDG repository:
[apt.postgresql.org](https://wiki.postgresql.org/wiki/Apt) for Debian and Ubuntu
(`postgresql-client-<major>`), [yum.postgresql.org](https://yum.postgresql.org/) for EL
(`postgresql<major>`). Check that `pg_dump --version` on the service's path reports the server's
major before you upgrade.

A snapshot error, including a failure to sync the snapshot or its directory entries to
storage or running out of disk space (`ENOSPC`), blocks that boot before any migration is
applied; the refusal names `<data-dir>/backups/pre-upgrade/` and asks you to free space
(older snapshots there may be removed) and restart `olivares`. A retry syncs the completed
snapshot's directories again without replacing the original database copy. Package-manager
success only means the restart was requested: verify `/readyz` and the new running version
afterward. Keep sufficient disk space for the database copy; up to 3 completed pre-upgrade
snapshots are retained automatically under `<data-dir>/backups/pre-upgrade/` (the newest
is always kept), and you may remove older ones after the start completes. A start that is
killed while it takes the snapshot leaves an unfinished copy there, in a `.snapshot-<number>`
folder; the next start that takes a snapshot removes it first. A `.snapshot-*` folder that may
belong to something else stays, and the log names it. Once that start
has opened the migrated store, the engine records the request as done in
`<data-dir>/upgrade-snapshot.consumed`, so removing the snapshot is safe: a later start
neither copies the migrated store again nor refuses for lack of space. They protect the
local package startup path, not concurrent migrations initiated by another binary or
another host.
They contain the database only, so retain a full DR backup with the installation's
signing keys for disaster recovery. No automatic database rollback or additional
package downgrade guard is introduced; the store's existing downgrade refusal still
applies (§5). APK/OpenRC keeps its existing upgrade procedure.

**Helm (Olivares AI Business)**

Use the chart supplied with the Olivares AI Business distribution.
```sh
# from the source chart of a checkout at the release you upgrade to: the OCI chart's
# publication is unverified, so no remote chart is offered here
helm upgrade olivares ./business-chart \
  --set image.digest=<new-sha256> --reuse-values
```
On a Postgres HA release (`replicaCount>1`) this is a rolling update: the StatefulSet
replaces pods one at a time, the advisory lock serializes any migration, and the leader
election keeps a single active writer throughout.

> **Several replicas, chart up to version 1.0.5<!-- release-fixed -->:** each replica keeps its data
> directory in an `emptyDir` volume, so this command deletes people's files, the sign-ins and
> conversations of their tools and the keys of the second factor with the pods. First
> [move the data directory to shared storage](https://docs.olivares.ai/how-to/high-availability/#move-running-replicas-to-one-data-directory).
> The chart of later versions refuses the upgrade until then, and changes
> nothing on the cluster.

**Then verify:**
```sh
curl -fsSk https://127.0.0.1:8443/readyz && echo OK
olivares migrate status --data-dir /var/lib/olivares    # confirm the new versions applied
```

---

## 5. Rollback: roll back the binary, not the schema

> **Login enforcement.** Before you go back to a build that cannot enforce require-SSO or the
> login-surface IP allow-list, turn both off in Olivares AI Business. If one of them is still
> stored, an Olivares AI Community server starts, opens sign-in only to administrators, and
> answers everyone else with `503 login_enforcement_unavailable`. A superadmin reads what is
> stored with `olivares governance restrictions show login-posture` and lifts it with
> `olivares governance restrictions lift login-posture --yes`, which opens sign-in to everyone.
> For a superadmin who signs in only through single sign-on, `olivares admin password` on the
> host sets a one-time password. Releases before 1.0.2<!-- release-fixed --> refuse to start
> instead.

An older binary refuses to open a store whose core or module schema version exceeds the
newest one it ships, and exits with code 15 before it writes anything. This applies even
to adjacent releases and additive migrations. Reinstalling the old binary or image does
not undo a schema advance; do not edit migration history or bypass the refusal.

Exit code 15 means the engine refused startup for a permanent condition that restarting
the same binary cannot cure — including a schema ahead of the binary, a PostgreSQL package
upgrade without `--admin-dsn`, or a permanent store-guard refusal (an incompatible edition
or guard history, invalid bootstrap receipts, a divergent guard control-plane shape or
function, a broken or operator-blocked guard gate, a receipt conflict, or an unsupported
PostgreSQL major version). The packaged systemd unit sets `RestartPreventExitStatus=15` so
it stops instead of restart-looping; after you fix the underlying cause, start the service
explicitly with `sudo systemctl start olivares`. Transient database or guard-ledger read
errors (such as a dropped connection, failover, or a concurrent change between reads) keep
exit code 1 so systemd retries automatically.

Going back after an upgrade means restoring the backup taken before it: an earlier build cannot refuse a
store a newer one migrated, so never start it on upgraded data.

To recover after a schema advance, stop every engine using the store and preserve the
upgraded data. Use the previous release's binary to restore the DR bundle taken before
the upgrade, following [`DR-RUNBOOK.md`](DR-RUNBOOK.md):

- SQLite: use `dr restore --in-place --force` with `--operator` and `--reason` when restoring
  over the existing data directory. `--force` is what lets the restore write where the upgraded
  install still has its files: it preserves the data directory's current files as
  `*.pre-restore-<time>` first, and it replaces the files of each registered folder with their
  copies in the bundle (without it, a registered folder that still holds files refuses the
  restore). Keep the preserved pre-restore files until recovery is confirmed.
- PostgreSQL: provision an empty restore target with `olivares db init`. In the owner/app
  split, supply the target's `--dsn`, `--owner-dsn` and `--admin-dsn` to `dr restore`,
  together with a fresh data directory for the restored signing key.

Use your private passphrase file for the restore. Require successful ledger and audit-key
verification before starting the old release.

Before restarting any PostgreSQL engine, point every runtime DSN reference (app, owner
and any admin) at the verified restored target. Update service configuration, environment files and
Compose/Helm secrets or values. Point the data-dir, volume and signing-key mappings at
the matching restored signing custody, or deliberately promote it into the original path.
Keep the original configuration backup, TLS material and sealer keys.

Once the store is compatible with the old release, redeploy the digest recorded in §3:

- Docker / Compose: recreate with the *previous* `@sha256:` digest (§4 with the old digest).
  If this container ever ran `olivares upgrade`, remove `<data-dir>/ota` first, or the applied
  release outranks the older image.
- systemd: install the previous package using the package manager's downgrade procedure,
  then restart the service.
- Helm: use `helm rollback olivares <previous-revision>` only if that revision's DSNs and
  volume/key mappings already select the restored target and signing custody. Otherwise
  use `helm upgrade … --set image.digest=<old>` with the corrected restore-target values.

After restarting, sign in and check the recovered data.

> [!IMPORTANT]
> **Recovery returns to the saved point.** Writes made after the pre-upgrade backup are
> absent from the recovered store. Preserve the upgraded store for reconciliation. A
> missing pre-upgrade bundle or passphrase cannot be replaced by the executable backup.
> A `contract` migration can remove data an older release needs, and an additive migration
> can still advance the core schema beyond that release's supported version.

A binary swap alone is accepted only while the old release supports the store's core
schema version, which a release pair may or may not advance. Do not plan on it: the
restore above is the route that is always available.

### Checking an upgrade and its rollback

The check every merge to main runs, and every release candidate must pass, is
`scripts/userspace/compat.sh`. From the previous release's published archive (its signed
checksums verified), on SQLite and on PostgreSQL, it upgrades a server that holds two people,
a folder with a file, a vault item, a session secret, a sealed provider key and a session that
answered a turn. It then checks that every stored row is unchanged, that both people sign in,
that each secret opens (the vault item reveals its value, the provider key reaches its
provider), that the session resumes and answers, and that `olivares audit verify` passes. It
checks that the previous binary refuses the upgraded store. Last, it restores the upgraded
server's `dr backup`, and a backup the previous release took, on clean second servers. A
restore without the backup passphrase refuses and writes nothing.

`scripts/upgrade-journey.py` runs §3 to §5 on a real old and a real new engine over one
data directory: it seeds two accounts, one provider key (kept sealed, then proved by a
test against a provider that accepts only that key) and three sessions on the old engine,
takes the old engine's DR bundle, runs the new engine over the same data, and checks that
`olivares version` is the new release, every row is present (accounts and their roles,
the folder, the Claude Code account, the sessions by name and folder), both accounts sign
in, the key still opens its provider, the audit chain verifies, and one session resumes and
answers a turn. It then writes one account after the bundle, restarts the new engine to
read that write back from disk, and rolls back: the swap alone is only reported, and the
restore of §5 must bring the old engine back on the seeded data without that account.
Exit 0 means all of it held, 1 names the step that did not, 2 means the check could not
look (no docker, no engine).

```sh
# two engine binaries over a data directory (any host with python3 and Landlock for the sessions)
python3 -I scripts/upgrade-journey.py process --old ./olivares-previous --new ./olivares --new-version <X.Y>
# two images through deploy/compose/docker-compose.yml and one named volume (needs docker)
python3 -I scripts/upgrade-journey.py compose \
  --old docker.io/olivaresai/olivares@sha256:<previous-digest> \
  --new docker.io/olivaresai/olivares@sha256:<new-digest> --new-version <X.Y>
```

On a host that cannot confine sessions the engine refuses to start one; add `--skip-turns`
to check the rows without the turn, and the output says the turn was not run.

### 5.1 Rolling back past the egress writer fence

The writer fence refuses any mutation that introduces or moves an event destination unless the
writer proves, in the same transaction, that it consults the egress destination control. Once it
is **armed**, a binary that predates it cannot author or re-point a subscription: its write fails
with `olivares: eventing egress writer fence: this write carries no capability attestation …`.

That is the fence working, not a fault, and it has three consequences worth knowing before you
roll back rather than after:

- **Installing the fence is never breaking.** On a deployment whose fleet predates it, the fence
  is classified DORMANT and every existing writer keeps working. Only `olivares eventing fence
  arm` closes it, and that is a deliberate act.
- **There is no disarm.** The arming ceremony has no `--mode` flag and compatibility is not a
  target: the fence exists because an un-upgraded writer can author a destination nothing
  governed, and a lever that reopens that would be shipping the hole with a switch on it.
- **So a rollback across an armed fence is a rollback of *authoring*, not of delivery.** The
  delivery rail is deliberately not fenced (an un-replaced node keeps delivering, and its
  events, deliveries and cursors keep being written) so a rolled-back node continues to serve.
  What it cannot do is create or re-point a subscription. If you need that from the older binary,
  the answer is to restore from a DR backup taken before the arming
  ([`DR-RUNBOOK.md`](DR-RUNBOOK.md) §9.5), not to reopen the fence.

**Order, when both controls are pending.** Arm the fence **before** actuating the destination
control. `olivares eventing egress actuate --mode enforced` refuses while the fence is dormant and
says so, because `--assert-writers-upgraded` would otherwise be recorded with nothing enforcing
it. The order is not a preference: interrupted between the two steps, "fence armed, destinations
still in compatibility" is more restrictive and authorizes nothing silently, whereas the reverse
leaves exactly the gap the fence exists to close. A fleet that genuinely cannot converge yet
proceeds with `--accept-unfenced`, and the gap is recorded with the decision.

```sh
olivares eventing fence status                     # posture, and what the database really does
olivares eventing fence arm --reason "CHG-…" --assert-writers-upgraded
olivares eventing egress actuate --mode enforced --reason "CHG-…" --assert-writers-upgraded
```

For a genuinely reversible expand during an incident, the engine's migration runner has a
`Revert` path (it runs a migration's down-statements and marks it reverted, keeping the
history). It is intentionally **not** exposed as a destructive CLI subcommand: most
migrations are forward-only by design (you cannot un-`FORCE` row-level security without a
tenant-leak window, and you do not silently drop data), and the rollback for those
is a binary rollback or a restore, not a schema reversal.

---

## 6. Reconfiguration: what applies live, and what requires a restart

Changing configuration is **not** the same as upgrading. Much of the runtime is
**hot-reconfigurable**, no restart, no downtime:

| Configuration | Applies live? | How |
|---|---|---|
| Observation **sources** (add / remove / edit / rotate credentials) | **Yes** | Console **Sources** tab, the runtime-reload API, or `SIGHUP` to the process |
| **Connectors** + their sealed credentials | **Yes** | Console connector onboarding (test → seal → reference → apply) |
| **Secrets** in the sealed store (`store:` references) | **Yes** | Console **Secrets**, resolved on next use |
| Active policy / PDP | **Yes** | Reloaded in place (per-tenant) |
| **Commercial license / edition entitlements** (renew, install, remove) | **Yes** | Console **Settings › Edition**, `olivares license install` / `olivares license uninstall` + reload/`SIGHUP`, or `OLIVARES_LICENSE*` + reload: see §7 |

Trigger a roster reconcile out-of-band with **`sudo systemctl reload olivares`** (the unit's
`ExecReload` sends `SIGHUP`); for a container, **`docker kill --signal=HUP olivares`**, or the authenticated
runtime-reload API. The engine logs what it added, removed, rotated and rejected, and each
reload report also states, every time, the domains it does **not** cover.

Everything below is **read once at boot** and changes only with a **process restart**. This
list mirrors the engine's own `requires_restart` report (`cmd/olivares/reconcile.go`), so it
cannot silently drift from the code:

| Configuration | Why a restart | Change it via |
|---|---|---|
| **Identity / roster providers** (`OLIVARES_SOURCES_CONFIG.identity`) | Identity wiring is built at boot | edit the sources config, restart |
| **Knowledge document sources** (`…sources.documents`) | Document ingest is wired at boot | edit the sources config, restart |
| **External connector trust policy** (`…connector_trust`) | Trust anchors are loaded at boot | edit the sources config, restart |
| **HTTP/gRPC listeners and TLS** (`--listen`, `--grpc-listen`, `tls.crt`/`tls.key`) | Sockets and TLS material are bound at boot | env file / serve flags, restart |
| **Database DSN, the event bus, the sealer (KEK) config** (`--engine`, `--dsn`, `OLIVARES_KEY_WRAP`, sealed configs) | The store, bus and key custody are opened at boot | env file, restart |
| **Data directory** (`--data-dir`) | Holds the store, keys and TLS: fixed for a process | env file, restart |

### What a restart costs (HA / SQLite)

- **SQLite single-node (default).** The process *is* the single writer (the store is pinned
  to one connection). A restart is a brief, **full availability gap** for its duration
  (seconds): there is no second node to take over. No data is lost: the data directory
  persists across the restart.
- **Postgres active-passive HA** (`replicaCount>1` + a shared audit signing key and one data
  directory that all servers mount). Restarting the **leader** is a fast handoff: it ends its
  sessions and resigns, `/readyz` drains it, and a hot standby acquires leadership via the Postgres
  advisory-lock elector, serves, and continues the sessions that ran. The design is
  CP-over-AP (*at most one* active writer ever, even at the cost of a few seconds of
  unavailability on a hard crash) so the signed audit hash-chain can never fork. Restart
  standbys freely; restart the leader to trigger an intentional failover.

> Live reconfiguration of sources/connectors/secrets (the table above) and live
> license/edition hot-apply (§7) are implemented. Broader hot-reload (e.g. listeners,
> identity) is not yet implemented; this table is the boundary until it is.

---

## 7. Editions and the in-place upgrade (community ↔ commercial build)

The edition is a function of **(a) which binary runs** and **(b) a valid commercial
license for the additive add-ons**: never a re-install or a data migration. This is the Grafana/GitLab/Elastic
model: one installation, the data directory and config untouched, the edition swapped under
it.

- **The Community (default, AGPL) binary** is Olivares AI Community. It **never reads a
  license to change behavior**, it never blocks a boot on a license check, and it runs
  air-gapped (see [`LICENSING.md`](../LICENSING.md)). It *does*
  install, display and hot-apply the license **artifact** (so you can stage it before the
  swap), but the only consumer of an attested claim is the licensed build. The Community
  binary does not carry the capabilities of Olivares AI Engineer and Olivares AI Business. It
  refuses them, reads included, with `403 edition_required`, which names the edition. What you
  stored with them stays in the database and in `olivares dr backup`, and the licensed binary
  reads it again ([How a capability is placed](editions.md#how-a-capability-is-placed) gives
  the exceptions).
- **The licensed binary** serves both Olivares AI Engineer and Olivares AI Business. The installed license determines its capabilities, including any agreed under an Olivares AI Enterprise contract. This build reads the
  **same** store and config. Where this section says «Business build», it means this licensed build,
  and an Engineer license upgrades the same way. Without a valid license it runs the capabilities of
  Olivares AI Community and refuses new work of the ones above it. What you stored with those
  stays readable, and you can export and remove it. User accounts are unlimited in every
  edition. It is therefore a safe drop-in *first*, license *after*.

**The upgrade from Community to the licensed build is therefore: stop, swap the binary (same version),
start: one restart.** The license itself needs no restart (below).

After Olivares AI Community has started successfully, stop it cleanly and start Olivares AI Business with the same data directory.
Olivares AI Business keeps your accounts, settings and audit history and initializes its additional store tables automatically.

### Provider keys after the upgrade

A provider key is its adder's own: a key a person adds is theirs in every edition, and nobody
else, an administrator included, lists, tests or starts a session on it. A key with no owner,
such as one stored before keys recorded their owner, belongs to the organization. On
Olivares AI Community, a provider key with no owner is used by administrators only; each
person adds their own provider, and Olivares AI Engineer shares one key with everyone. A
person who is no administrator and starts a session on such a key is answered
`403 edition_required` naming Olivares AI Engineer, with the way to add their own provider,
and the console's Providers page says why the key is not offered. On Olivares AI Engineer an
administrator shares an organization key with everyone (`shared: true` on
`PATCH /v1/m/sessions/providers/{ref}`); on Olivares AI Business they assign it to people,
groups and departments. Before you upgrade an installation where people start sessions on a
shared key, ask each of them to add their own provider, or plan the licence that shares it.

### Self-serve upgrades: `olivares upgrade`

`olivares upgrade` is the self-serve OTA path for **both builds** (Community and the licensed one). It moves the running
binary to the next signed release of the **same build** on a **channel** (§8), verified
offline and swapped atomically with a kept backup. On the **public channel** the community
edition needs **no license and no token**; `--enterprise` adds the license gate and the
gated download. A **Olivares AI Business build reads `olivares upgrade` as `olivares upgrade --enterprise`**:
it never installs from the public channel, because that channel is signed by the same key and a
Olivares AI Community release would replace the Olivares AI Business binary. Without a license it refuses and says to
install one. With `--endpoint` and no `--enterprise` it refuses too, because the licensed download
token must not travel to a host nobody chose for it. The default follows the edition of the binary
that runs `upgrade`, not the one named by `--target`. An Olivares AI Community binary on the public channel refuses a `--target` that reports the Olivares AI Business
build (exit 2, before any download, `--check` included): the channel carries Olivares AI Community only, so the swap would drop the
edition. The refusal names `olivares upgrade --edition business`, the way to the licensed build with a license. A target
that reports no edition upgrades as before. Olivares AI Business is cut from the same version as
Olivares AI Community, so `upgrade --enterprise` on an Olivares AI Community binary installs the Olivares AI Business build of the
version it already runs: the plan prints `edition: Community -> Business`, `status: upgrade available`,
and `-o json` carries `edition_current` and `edition_available`. An Olivares AI Business binary over the same
Olivares AI Business version is up to date. Anti-rollback and `min_version` read versions, so they apply
unchanged to this move. The running binary answers for itself; another `--target` is asked with
`<target> version -o json`. A target that does not report its edition (a build from before this
check) cannot be told from Olivares AI Community, so the licensed route installs the Olivares AI Business build over it
(`edition:   unknown -> Business`, `edition_current` is `unknown`); the same command run again
finds the Olivares AI Business build and is up to date, provided that build reports its edition (every build
from this change on does; an Olivares AI Business build cut before it does not, and is moved again by every run
that names it with `--target` until a newer build replaces it). `edition_current` and `edition_available` are empty
off the licensed route (public channel, `--bundle`). Installing from `--bundle` requires the Olivares AI Enterprise binary (§10); Olivares AI Community refuses before reading a license or bundle.
`--bundle --check` is never gated because it installs nothing.
On a package install (deb, rpm, openSUSE, apk, Arch) every run in this section except `--check` exits 2 before any
download, because the package manager owns `/usr/bin/olivares`, `--enterprise` (the Olivares AI Community → Olivares AI Business
switch) included. The licensed package comes from the entitled package channel: a license file alone does not move the
installation to it. `olivares license connect start` binds the server to the purchase, the purchase owner approves it in
the customer portal, and `olivares license connect apt-refresh` or `dnf-refresh` (as root) then writes the channel's
repository, from which the package manager installs `olivares-business`; `sudo olivares activate` does the same with an
activation key, through apt, dnf or zypper. On a PostgreSQL host, configure `--admin-dsn` in
`/etc/olivares/olivares.env` and install `pg_dump` before switching so the first start of `olivares-business` can
capture its pre-migration snapshot (§4). An explicit `--target` that a package owns is refused the same way: the next
package update would put the package's build back over the swapped file, a licensed build becoming Community again. A
licensed build that an earlier `--target` swapped over the Community package's file (before 1.0.2<!-- release-fixed -->)
is told so by `olivares upgrade`, and `sudo olivares activate` takes the server to `olivares-business`. The older
licensed build has no `activate`: a server still running it takes the ordinary package update first, which brings the
1.0.2<!-- release-fixed --> `olivares` with the command.

```bash
olivares upgrade --check                      # community: show the plan (current -> available, CVEs), no swap
olivares upgrade                              # community: install the latest stable release
olivares upgrade --channel security           # take only security releases (§8)
olivares upgrade --edition engineer           # licensed build for an Engineer license (needs a live license)
olivares upgrade --edition business           # licensed build for a Business license (needs a live license)
olivares upgrade --enterprise --token <TOKEN> # the same licensed route, with a pasted download token
olivares upgrade --enterprise --connect --data-dir /var/lib/olivares  # connected enterprise: no pasted token
# → after any swap, restart the service to run the new binary (§9 for zero downtime)
```

- **Signed per-channel manifest (TUF-lite).** The command fetches the channel's
  `manifest.json` + a detached Ed25519 signature, verifies the signature against the
  **OTA key embedded in this binary**, then picks the artifact for this OS/arch and
  confirms its SHA-256 matches the signed manifest before executing anything. A tampered
  manifest, a tampered artifact, a wrong key, or a build with no embedded OTA key
  **aborts with the running binary untouched**: there is no "skip verification" path. For an
  air-gapped or self-signed mirror, pass `--pubkey <base64|@file>`.
- **Anti-rollback.** The updater refuses to install a version **older** than the one running
  unless you pass **`--force-rollback`**, which records an audit entry
  (`<data-dir>/upgrade-audit.log`) before proceeding. A manifest's `min_version` can also
  require you to step through an intermediate release rather than jump directly.
- **Both of those are claims about the version you are ON, so the updater refuses to guess
  it.** It learns the installed version by running `<target> version`. When that cannot
  answer: a `noexec` mount, a binary staged for another platform with `--os/--arch`, an
  install that left the file non-executable, or a **build from source**, which carries no
  version stamp: the upgrade **fails closed** and says which of those it hit. It does not
  fall back to the version of the binary running the command: that is a different binary,
  and feeding it to anti-rollback made every older release look like a step forward.
  Declare it instead with **`--current-version <version>`**, which keeps both guards armed
  (and the audit record truthful) rather than bypassing them:

  <!-- release -->
  ```bash
  olivares upgrade --target /opt/olivares/olivares --current-version 1.0.7
  ```
  <!-- /release -->

  Released binaries are unaffected: every published artifact is stamped at build time, so
  this only ever applies to a binary you compiled yourself or staged for another platform.
- **The swap is atomic with a kept backup.** The new binary is written beside the current
  one, **exec-probed** (`<new> version` must run) BEFORE anything is replaced, then renamed
  into place; the previous binary is kept at `<path>.bak-<ts>-<unique>`. If the installed
  binary fails its post-swap `version` probe it is **rolled back automatically**. This
  does not test engine startup or restore the database. The running process is untouched
  until you restart it. Before a later rollback, follow the data recovery procedure in §5.
  This describes a host install; a container keeps the release in `ota/` with no backup
  (see the start of this document).
- **One upgrade agent per binary, and the guards are re-checked against the file that is
  still there.** The command takes an exclusive lock on the target across the whole
  prepare → download → swap sequence, so a second concurrent run **exits `5` (Conflict)**
  and installs nothing. Run **one** timer and change `--channel` on it; do not run a timer
  per channel. This is not tidiness: the backup path was derived from the clock in whole
  seconds, so two installs finishing in the same second wrote the **same** backup file, and
  the loser's automatic rollback then restored the winner's binary and reported success.
  The lock is a `flock`, so the kernel releases it if the process dies: there is no stale
  lock to clear by hand. And because a package manager or an image rollout does **not** take
  that lock, the command re-reads the target's bytes immediately before swapping and refuses
  if they are not the ones it planned against: anti-rollback and `min_version` are claims
  about one specific installed file, and a verdict about a file that has since been replaced
  is not a verdict about anything.
- **The security boundary is the signature, not the transport**: a hostile or plain-HTTP
  endpoint cannot substitute a binary it did not sign, so the offline check is the trust
  anchor (TLS is defense in depth). Air-gapped installs use `--bundle` (§10).
- **Staged rollout.** A manifest may roll a release out to a percentage of the fleet; a node
  self-selects deterministically. A manual `olivares upgrade` proceeds regardless (explicit
  intent); the opt-in timer below respects the cohort with `--if-eligible`.
- **`--token`** (enterprise) comes from your license/fulfillment email; it authorizes the
  gated download from `licenses.olivares.ai` (override with `--endpoint`). It travels in the
  `Authorization` header, **never the query string, argv or a redirect**: set it with `--token`
  or the `OLIVARES_UPGRADE_TOKEN` environment variable (the systemd timer reads the latter from an
  `EnvironmentFile`, so no download token ever appears in a unit's command line). After an
  enterprise upgrade, restart the service. To turn on more add-ons than the license does by
  itself, run `olivares enterprise enable <preset>` (Activation, below).
- **`--download-protocol`** (enterprise) selects the gated download protocol: `release-v1` (the
  default first-party flow) resolves ONE consistent `{version, set, manifest, signature}` tuple and
  corroborates it on every request, so the manifest, its signature and the artifact are one
  release even if the channel advances mid-download (a mismatch is a named conflict, never mixed
  bytes). `legacy` keeps the existing per-request `/download` route for a custom or older gateway;
  it gains no permission to bypass the token version, the manifest signature or the artifact SHA. A
  `404` from the new route is a compatibility diagnostic, not an automatic downgrade.
- **`--connect`** (enterprise) replaces a pasted token with the deployment's own identity. Once
  `olivares license connect start` has bound the data directory (the purchase owner approves its
  key once in the customer portal, from any browser), `upgrade --enterprise --connect` first
  refreshes the credential and download token by proof of possession, then runs the unchanged
  gated download. It works when the installed credential has expired, as long as the purchase is
  current. The returned credential replaces `license.key` only after it verifies against the data
  directory's license trust and confers a current right; a refusal, a timeout or an unverifiable
  answer leaves the license, the token and the binary unchanged. `--connect` is refused together
  with `--bundle` (which stays offline) and with `--token`.

**Opt-in automatic checks (systemd timer).** Auto-update is **never on by default**: a
server does not change under an operator without a maintenance window. `olivares
upgrade --install-timer` emits an opt-in `systemd` service + timer that runs a rollout-aware
`upgrade --if-eligible` in a window you choose:

```bash
olivares upgrade --install-timer --channel security --timer-dir /etc/systemd/system
sudo systemctl daemon-reload && sudo systemctl enable --now olivares-upgrade.timer
```

On a package install (deb, rpm, apk, Arch) `--install-timer` refuses: `/usr/bin/olivares` belongs to the
package manager, so the command exits 2, writes no unit and names the route (the host's package manager,
and on the Olivares AI appliance `systemctl start olivares-appliance-update.service`). With
`--enterprise --connect` it also says that no timer refreshes the connected credential here: run
`olivares license connect refresh` yourself, on your own schedule. The check is by path: a binary that `install.sh --bindir /usr/bin` placed at
`/usr/bin/olivares` is refused too. Any other path keeps getting its units.

The enterprise token, if any, is read from an `EnvironmentFile`: never inlined into the
unit. A connected unit (`--enterprise --connect`) needs neither a token nor an
`EnvironmentFile`: it pins `--data-dir`, `--connect` and any `--license` or `--pubkey` you gave,
and each run proves possession of the key stored under that data directory. It refreshes the
connected credential only when the timer fires on its `OnCalendar` schedule. It does not schedule
itself from the credential's refresh planning boundary (`olivares license connect status`,
`last.effective_until`): the earliest boundary among the credential's active signed lines, such as
an add-on's provisional lease, and not the end of every line's right. When `--timer-schedule` is
omitted, a connected unit runs daily (`*-*-* 03:00:00`, with the same random delay of up to 30 minutes
and `Persistent=true`); the Olivares AI Community timer and any explicit `--timer-schedule` are unchanged. A
provisional lease lasts 72 h, and its refresh is meant to happen 12 h before it ends. A daily run leaves
room for that only while the host and the service can actually run: it is a fixed cadence, not a
deadline-driven scheduler, and it promises nothing through a long outage. With a slower explicit
schedule, run `olivares license connect refresh` on its own shorter schedule. Upgrading the binary does
not rewrite a unit that is already installed; regenerate it with
`olivares upgrade --install-timer --enterprise --connect --data-dir <dir> --timer-dir /etc/systemd/system`,
then `sudo systemctl daemon-reload`. The service runs
`--if-eligible`, so a node upgrades only when it is in the manifest's rollout cohort and in the
window.

On an Olivares AI Business build the unit always runs the licensed route, with or without `--enterprise` in its
`ExecStart`: the command applies that default itself. A unit written by an older Olivares AI Business binary
therefore stops reading the public channel once the binary is replaced, but it has no
`EnvironmentFile` line and no `--connect`. Without an inherited `OLIVARES_UPGRADE_TOKEN`, it refuses
for the missing token and installs nothing; with one, it can fetch from the licensed channel.
Regenerate it with `olivares upgrade --install-timer` (or `--install-timer --connect`).
An Olivares AI Business binary built before this default still reads the public channel on its own; take it to a
current Olivares AI Business release with `olivares upgrade --enterprise`, and regenerate its unit.

### Activation: `olivares enterprise enable <preset>` (buying turns something ON)

Without a valid license, the commercial binary turns on no add-on. When it first runs with an
Olivares AI Business license, it turns on the add-ons that the license includes and that are
safe without your input: `olivares enterprise status` lists them as `active`, with the preset
`licensed-defaults`. A server where you already used `enable` or `disable` keeps your choice.
The other add-ons stay off until you turn them on. The activation pack does that in one step,
governed and auditable:

```bash
olivares enterprise enable regulated       # shows a diff, then activates/stages the add-ons
olivares enterprise status                 # per-add-on state (active / pending / available)
olivares enterprise promote <add-on>       # activate a staged add-on after filling its config
olivares enterprise disable <preset>       # symmetric; keeps the staged config files
```

Each preset includes the one before it: **`starter`** (reporting, PQC posture, onboarding,
threat intelligence, NIS 2 incident classification, tool pinning), **`regulated`** (+ RTBF depth,
retention floors, WORM archive, legal-hold reconciliation, incident loop), **`full`** (+ the
add-ons of AI Runtime Security, Compliance Packs and Identity & Scale, such as the content and
hook firewalls, the egress, computer-use, render and elicitation gates, and login enforcement).
The credential minter is in no preset: it needs an Olivares AI Enterprise contract.

`enable` writes a governed **activation manifest** (`<data-dir>/enterprise-activation.json`) and
each add-on's config under `<data-dir>/enterprise-activation.d/`. An add-on activates only when
its default is safe without operator input. One that needs a **secret** (WORM archive, incident
routing, credential minter) or a **policy review** (computer-use, render inspection) is
**staged**: it stays off until you fill or review its template and run `promote`.
`olivares enterprise catalog` lists every add-on with its config.

Sign the CLI in to a running server first (`olivares login`). The server then applies the change
by itself: at once when the add-on can follow it, and with a graceful restart when it cannot.
Without that sign-in, or with the server stopped, the change applies at the next start. The
console shows the same table and the same diff in **Settings › Edition**. A superadmin can read
it; a change also needs an AAL3 step-up.

### Installing / changing a license: multi-surface, hot-applied

| Surface | How |
|---|---|
| **CLI** | `olivares license install <file\|->` writes `<data-dir>/license.key` (0600, atomically) after verifying it, and names the license it replaced; `olivares license uninstall --yes` removes it and reports what the engine resolves afterwards; `olivares license status` prints the at-rest status as JSON (signed in to an engine on another host, it prints that engine's license state instead) Both REFUSE while a `--license`/`OLIVARES_LICENSE*` override outranks the data-dir file (`install --force` stages it anyway) |
| **Console** | **Settings › Edition** → paste or upload the blob (superadmin + AAL3 step-up) |
| **File / env** | The engine reads, in precedence order, `--license <path>` > `OLIVARES_LICENSE_PATH` > `OLIVARES_LICENSE` (inline) > `<data-dir>/license.key` |
| **Connected** | `olivares license connect start` creates the deployment's Ed25519 key under `<data-dir>/connect/` (0700; files 0600), requests the owner's approval and prints the approval URL and key fingerprint; running it again after approval completes the binding. `refresh`, `rotate-key`, `recover`, `reactivate`, `deactivate`, `status` and `abandon` follow. Every step is recorded before it is sent and repeated with the same operation id after a crash or timeout. A verified `rotate-key`, `recover` or `reactivate` is recorded before the new key replaces the old one; after an interruption, running the same command again completes it without contacting the service, and `abandon` refuses to discard it. A NEW `recover`, `reactivate` or `deactivate --owner-approval` request needs the current purchase credential with `--evidence <file>` (or `--evidence -` for stdin); the installed license is not used as that evidence, and finishing a recorded request repeats it without reading evidence again. No key, credential, token or approval reference is printed or placed in a URL or argument |
| **Trust** | `olivares license trust status\|set\|fence` manages `<data-dir>/license-trust.json`: keys added to the embedded anchor, retired to verify-only, revoked, or pinned to a `key_epoch`, plus a minimum-epoch fence. Boot, reload, both install surfaces, the enterprise upgrade and `--bundle` gates, doctor and the connected client verify through this one keyring; it reloads with the license, also when a configured license source cannot be read: the live license is then kept and verified under the current trust |

A **renewal or a fresh install applies live: zero downtime.** The console install
hot-applies immediately; a file install applies on the next `SIGHUP` /
`systemctl reload` / runtime-reload API (the same triggers that reconcile sources), or on
the next start. User accounts are never part of the entitlement: they are unlimited in every
edition, so no install, renewal, expiry or removal can cap them. *The license file is managed in the data dir; if a `--license`/`OLIVARES_LICENSE*`
override is set, it OUTRANKS the data-dir file and the console/CLI install is refused (the
license is managed out-of-band): never a silently shadowed file.*

### Expiry and downgrade: graceful, never destructive

- **Expiry / invalidation.** The engine **does not crash or lose data**. After any signed
  grace, the capabilities above Olivares AI Community refuse new work, and the answer says why.
  What you stored with them stays readable, and you can export and remove it. A restriction that
  your organization stored keeps holding. The engine logs a `WARN`, and the console shows a
  renewal banner. To restore the edition, bring the renewed license to the engine; how depends
  on how the license got there:
  - *Activated with your key* (`olivares activate`): there is nothing to do while the
    subscription runs. The server renews the license by itself while it can reach the license
    service
    ([What renews the license](https://docs.olivares.ai/how-to/install-a-license/#what-renews-the-license)).
    After a final refusal it does not ask again, for example because the subscription ended or
    the license moved to another server: `olivares license status` shows `stopped` and says why.
    When you have paid or bought again, run `sudo olivares activate`.
  - *Connected* (`olivares license connect`): there is no file to fetch and nothing to do.
    While it runs, the commercial engine refreshes the credential installed in its data
    directory with the license service by itself, halfway to the credential's end and at
    least once a day, and swaps the renewed credential in live: no reload, no restart. A
    renewed subscription therefore reaches the server on its own (`renewed_by: service` in
    `olivares license status`). `olivares license connect refresh` does the same by hand: it
    proves possession of the key bound to this deployment and installs the current
    credential, also after the installed one has expired, as long as the purchase is current;
    a connected upgrade timer (`olivares upgrade --install-timer --enterprise --connect`)
    runs it too. Neither refreshes while a `--license`/`OLIVARES_LICENSE*` override outranks
    the data-dir file.
  - *Installed from a file* (`olivares license install`, or the console), on a server that
    does not connect: the server has no way to learn of the renewal (`renewed_by: file`).
    From 30 days before the installed file ends, the console tells every administrator. The
    renewal email of a license bought online carries no file: run `olivares activate` with your
    key before that date, and the server renews the license by itself from then on. Under a
    contract, each term is a new license file. Install it before that date; the console applies
    it at once, a file install on the next reload or start. A server that uses a file gets no
    signed grace: a grace reaches only a connected server.

  When the payment of a renewal fails, a server that renews by itself keeps its edition for 7
  days after the paid term, once in 365 days for each subscription. After that it goes on asking
  as long as the subscription is not canceled, and its edition comes back without a command when
  the late payment is booked. If you were charged and it does not come back, open a support ticket
  in the customer portal.

  **Your user accounts are untouched**: they are unlimited in every edition, so a lapse
  never caps, disables or deletes one.
- **Downgrade-acknowledge (inert).** The `acknowledge=true` round-trip is still accepted by
  the API and the console, but nothing triggers it: no license limits the number of user
  accounts, so there is no seat downgrade to confirm.

### Schema parity makes the swap safe

Both binaries register the **identical** schema for their modules: same tables, columns, indexes
and migrations, through the **same** module chain (no tag-gated fork). It is enforced in CI, and
you can check it yourself the same way CI does: diff `olivares migrate manifest` between the two
builds and expect no difference. The licensed build also keeps a few tables of its own, which it
creates when it starts. The Community binary leaves them as they are. A binary swap in **either**
direction can therefore never land in a partial-upgrade state.

### Rollback commercial build → community

Swap only the binary, for the community one of the same version; the schema stays as it is (§5). A
community **server** starts on a data directory that a commercial build has written and keeps every stored
row. It refuses the capabilities above it with an answer that names the edition, and the commercial binary
opens the directory again unchanged. User accounts are unaffected.

Before the swap:

- Release the license: `olivares deactivate`, or `olivares license uninstall --yes` when you installed a file.
  The add-ons that the license turned on by itself go off with it.
- Turn off the add-ons that you turned on yourself: `olivares enterprise disable <add-on>`. Olivares AI Community
  refuses to start while a protection that it cannot enforce is configured, and the message names it.

[Return to Olivares AI Community](https://docs.olivares.ai/how-to/install-a-license/#return-to-olivares-ai-community)
gives the commands for each kind of installation.

After the swap, run `olivares governance restrictions show`. It lists the stored protections that the community
build cannot enforce. The server refuses what each one governs until an administrator lifts it. Some stored
settings, such as budgets and spend limits, stop applying
([Where the product differs](editions.md#where-the-product-differs-from-this-page-today)).

The store admission of the community build compares the stored history with the histories it was built with, a
commercial build's among them. A directory with any other history is refused before login and changed in nothing;
`olivares dr backup` and `olivares dr verify` of the community build open and export it.

---

## 8. Release channels

`olivares upgrade` follows a **channel**. Each published channel publishes a signed
`manifest.json` describing its current release; you pick one with `--channel` (default
`stable`).

| Channel | What it carries | Who it is for |
|---|---|---|
| **`stable`** (default) | Every general-availability release on the current line. | The default: current features + fixes. |
| **`security`** | Only security releases (may be published out-of-band, ahead of a feature release). | Operators who want the smallest change surface but must take security fixes fast. |

**There is no `lts` line.** The command accepts `--channel lts`, but no `lts` manifest is produced
or published, so the update host has nothing to answer. A security fix ships in the next
release, and earlier releases get no backport
([Supported versions](../SECURITY.md#supported-versions)). A frozen line exists only when an
Olivares AI Enterprise contract says so, with its version and its window.

When a manifest sets an end-of-life date (`eol_at`), `--check` prints it. The date is a note, and
nothing enforces it.

**Anti-rollback across channels.** Version comparison is by semantic version, not by
channel, so switching `--channel` never downgrades silently: a lower target still requires
`--force-rollback` (audited). The `security` channel is a subset of what is also on `stable`
except during an embargoed out-of-band push, when it may lead briefly.

### Hotfix releases

A fix that cannot wait for the next feature release is published as the **next release number**
(there is no third number); [Release cadence](editions.md#release-cadence) defines it. It carries **no schema
migration**, so rolling the binary back to the release before it (§5) needs no data step. It is delivered on
`stable`, and on `security` too when it declares an advisory. The ordinary rules apply to it:
`olivares upgrade --check` shows it, and anti-rollback refuses to go below it without `--force-rollback`.

---

## 9. Zero-downtime restarts and upgrades

An upgrade installs a new binary; running it requires a **restart**. How much (if any)
downtime that restart costs depends on the topology:

- **HA (recommended for zero downtime).** Behind a load balancer with `replicaCount>1`
  (Postgres, a shared audit signing key and one shared data directory), do a **rolling restart**:
  upgrade and restart one node at a time, the leader last. `/readyz` drains the node being
  replaced and the load balancer routes around it, so the fleet never has an accept gap. Running
  sessions stop with the leader, and the next leader continues them. This is the same mechanism as
  the Helm rolling update (§4) and the durable-bus HA design.

  > **On Kubernetes, mind the readiness layout.** With the leader-only readiness layout
  > (`Legacy`, the operator's default and an option of the Helm chart) a StatefulSet
  > *rolling update* cannot finish on its own: the replaced pod comes back as a standby,
  > never becomes Ready, and never satisfies the update barrier, so drive that restart pod
  > by pod (highest ordinal first, leader last). In Olivares AI Business, `LeaderRouting` (the Helm
  > chart's default, and `spec.haRouting` of the operator) removes the constraint: readiness becomes
  > `/pod-readyz` (pod health) and client traffic follows a leader-selecting Service, so
  > `kubectl rollout` completes unattended.

- **Single node, overlapping handover (`--reuse-port`).** Start the engine with
  `olivares serve --reuse-port` (Linux/BSD: it binds listeners with `SO_REUSEPORT`). To hand
  over: install the new binary (`olivares upgrade`), start a **second** process with the same
  flags (it binds the **same** ports alongside the first), confirm it is healthy, then send
  the old process `SIGTERM` (it stops accepting, finishes in-flight requests, and exits).
  Because both processes accept during the overlap, the measured **listener-wide accept gap is
  ~0** (bounded automated test: 0 refused connections across a handover, both the old and new
  server serving, far under the <5 s single-node target). This does **not** guarantee that every
  fresh TCP attempt survives listener retirement: on Linux, connections already assigned to the
  old accept queue may be reset when it closes because `tcp_migrate_req` defaults to disabled
  ([kernel documentation](https://docs.kernel.org/networking/ip-sysctl.html#tcp-migrate-req-boolean)).
  Retrying clients recover; workloads requiring zero request loss should use the HA topology
  above rather than claiming that property from `SO_REUSEPORT` alone. Without `--reuse-port` (or
  on a platform without
  `SO_REUSEPORT`) a single-node restart is a brief full-availability gap (seconds): no data
  is lost; the data directory persists.

- **Graceful drain always.** On `SIGTERM`/`SIGINT` the engine stops accepting, finishes
  in-flight requests within the shutdown deadline, writes a final signed audit checkpoint,
  and closes the store cleanly, so an ungraceful kill is never required to restart.

Kubernetes gets this for free from the rolling StatefulSet update; `--reuse-port` is for
bare-metal/VM single-node and compose deployments that want a near-zero-gap restart.

### The rolling-upgrade window: indexed IdP home-realm routing

Home-realm discovery routes an email domain through the derived
`federation_domain_claims` index: one row per claimed domain points to a configuration, and
each domain is unique. The configuration's JSON `claimed_domains` column remains the
operator-facing, authoritative list. The table is only a routing index. It is maintained
transactionally on every configuration write and reconciled at every startup.
`ReconcileDomainClaims` runs once during boot; it reports problems but does not fail the
boot.

During a rolling upgrade, the fleet temporarily contains pre-index and post-index nodes. If
an old node writes or claims a domain, it cannot create the index row because its binary does
not know the table. Until an updated node next starts, home-realm discovery for that domain
falls back to the global login. This is deny-closed: the user is not routed to the wrong IdP;
automatic domain routing is simply unavailable. It is a safe, temporary degradation, not a
defect.

At the next boot of an updated node, reconciliation converges the index from
`claimed_domains`: it backfills missing domains, prunes orphaned or stale rows, and
places any domain claimed by more than one configuration in deny-closed quarantine until the
operator resolves the conflict. Reconciliation is idempotent and tolerates concurrent
multi-node boots.

During this window:

- Avoid creating or editing domain claims from old nodes. Do so after the rollout completes
  or from an already-updated node.
- If a domain loses automatic routing mid-rollout, this window is the cause. Restart an
  updated node, or wait for one to boot; reconciliation restores the routing.
- The fallback is always the deny-closed global login: never the wrong IdP and never a hard
  login failure.

As described in §5, the index is derived: rolling back the binary does not corrupt it, and
reconciliation at the next startup converges it again.

---

## 10. Air-gapped updates

Offline bundle installation is an Olivares AI Enterprise capability. Olivares AI Community verifies a bundle without
reading a license or installing anything:

```sh
olivares upgrade --bundle olivares-update.tar.gz --pubkey <release.pub> --check
```

Verification checks the signature, channel, freshness and version ordering and prints the
upgrade plan. An install request from an Olivares AI Community binary refuses even when the signed manifest
says `community` or a live license is installed. The bundle producer and installation journey
are distributed with Olivares AI Enterprise; see [editions](editions.md).

### Which bundles need a license

Olivares AI Community reads no license for a bundle. Olivares AI Enterprise retains offline verification of its
installed license for commercial bundles. Checking a bundle requires no license in either
edition. The online Olivares AI Community update channel remains available without a license.

---

## 11. The update indicator (console)

When an update endpoint is configured (`OLIVARES_UPDATE_ENDPOINT`, optionally
`OLIVARES_UPDATE_CHANNEL`), the engine runs a periodic, offline-verified check of the
configured channel's manifest and the console's **System health** tab shows whether a newer
release is available, with a **security** badge when the available release carries a
security fix. The check is read-only: it never changes the binary (that stays the operator's
explicit `olivares upgrade`).

It is **air-gap safe**: with no endpoint configured, the indicator makes **no outbound call**.
The console explains why **Check now** is unavailable and offers **Update instructions**,
which can be read without a network request. Use an official release with an embedded OTA
verification key, set `OLIVARES_UPDATE_ENDPOINT` to an approved signed channel in the service
configuration, and restart to enable checks. Leave it unset to keep checks off. A development
build without that key cannot check a signed channel. For a manual package or image upgrade,
back up, verify the replacement, and keep the same data directory (§4).

The unconfigured check-now API continues to return **501**, never an "up to date" result.
A transient configured check failure remains visible and retryable. The check verifies the manifest against
the embedded OTA key exactly as `olivares upgrade` does, so "an update is available"
identifies a verified newer release. Installation still requires the upgrade CLI's
eligibility and artifact integrity checks.

### The Updates page (Operations → Updates)

A system administrator can also install the update from the console. **Operations → Updates**
(`/updates`; the old `/settings?section=updates` address lands there)
shows the version the engine runs, the newest signed release in the instance's channel with its
release notes (and its security advisories), and **Update to X**. The page adds no update
mechanism: the engine runs `olivares upgrade --check` for the status and `olivares upgrade --yes`
for the install, so the console verifies, swaps atomically and refuses exactly as the CLI does,
and `olivares upgrade --check` shows the same facts. It reads the same channel settings as the
indicator above (`OLIVARES_UPDATE_CHANNEL`, `OLIVARES_UPDATE_ENDPOINT`); with neither set it reads
the public releases channel that `olivares upgrade` uses by default. An Olivares AI Business build runs
`olivares upgrade --enterprise --connect`.

An Olivares AI Community build with a live Olivares AI Business license moves to the Olivares AI Business build (`olivares upgrade
--edition business`) only where the console can run that switch: a download token in the engine's
environment or a connected installation, no unconnected `OLIVARES_UPDATE_ENDPOINT`, and an install
the engine can swap in place. The page then offers **Switch to Olivares AI Business** in place of **Update to
X**. Everywhere else it keeps checking and installing from the public channel exactly as a build
without a license does, so a security release is never held back, and it shows the switch step
(the exact command, and what is missing) next to **Update to X**.

- The page checks the channel only while an administrator has it open or presses **Check again**;
  the engine still makes no background calls (above). When the channel cannot be reached or
  verified the page keeps the running version and shows the reason `olivares upgrade` gives.
- **Update to X** needs the administrative step-up, asks first (naming how many running sessions
  the restart stops; each can be resumed), installs, restarts the engine on the new binary and
  waits for it to answer. The install is recorded in the audit ledger as
  `deployment.update.apply`.
- A binary the engine's user cannot replace (an install directory it cannot write, such as an
  image-baked container or a root-owned package path) is refused with `olivares upgrade`'s own
  reason and installs nothing: update those by their own route (§4). A platform that cannot restart the process
  in place reports that the new version is installed and must be restarted by its service manager.
- Forward only: there is no rollback control. The previous binary stays next to the new one
  (`olivares.bak-*`; none in a container, where `ota/` holds the release); §5 describes
  restoring it.

---

## 12. Uninstall

Removing the package or container **never** deletes the data directory (`/var/lib/olivares`
or the `olivares-data` volume): it holds the append-only audit ledger and the signing key.
Remove it by hand only if you really mean to. See [`../INSTALL.md`](../INSTALL.md#upgrading--uninstalling).

---

## 13. Security updates: CRA statement

Security updates are distributed as signed releases, free of charge, and without undue
delay according to the remediation targets in [`SECURITY.md`](../SECURITY.md). They are
verifiable with [`scripts/verify-release.sh`](../scripts/verify-release.sh), shipped as
patch releases when the security fix is separable from feature upgrades, and can be
rolled back using the binary/image rollback procedure above. The CRA reporting and
support-period readiness pack is [`CRA-READINESS.md`](CRA-READINESS.md).

---

## See also

- [`DR-RUNBOOK.md`](DR-RUNBOOK.md): backup/restore, RPO/RTO, key custody, the DR drill.
- [`SECURITY-HARDENING.md`](SECURITY-HARDENING.md): the secure-by-default posture.
- [`../INSTALL.md`](../INSTALL.md): the per-OS install matrix and the image coordinate.
- [`RELEASE-VERIFICATION.md`](RELEASE-VERIFICATION.md): verifying a release (cosign / SBOM / SLSA).

## Core v10 directory User authority

[Directory User authority](DIRECTORY-USER-AUTHORITY.md) describes the required
stopped-store ceremony for staged and already enforced legacy installations,
the PostgreSQL noAdmin inventory role, exact retry and commit reconciliation.
Core v10 preserves v1–v9 history; its activation advances protocol, H coverage and
business G atomically. This foundation does not claim whole F2 readiness.

The local `./business-chart` examples refer to an extracted, verified Olivares AI Business chart package supplied through the Olivares AI Business channel. Publication is unverified here; obtain and authenticate the package using that channel’s instructions.
