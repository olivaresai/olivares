---
title: "Back up and restore"
description: >-
  Encrypted, ledger-continuity-safe backups with olivares dr: scheduled
  bundles for SQLite and Postgres, the restore that verifies the chain, the
  drill you can run without touching production, and the two keys that
  decide whether your evidence survives.
---

An Olivares AI backup has a harder job than most: it must come back with
its **tamper-evident ledger provably intact**. `olivares dr` is built
around that requirement: every bundle records per-tenant chain tips, restore
**fails non-zero if the restored ledger is not continuity-safe**, and
`dr drill` checks backup-to-restore ledger continuity on a synthetic ledger
in a scratch directory and prints the measured RTO; with `--scratch-dsn` it
runs the same round trip on PostgreSQL, in throwaway databases, and prints that
RTO next to the SQLite one. It does not check grants, key custody or effects
after the restore point, and it does not touch a production data directory.

The bundle is encrypted under a **KEK you provide**: an Argon2id-derived
passphrase (`--passphrase-file`) or a raw 32-byte key from your KMS
(`--kek-key-file`); exactly one is required. The audit and catalog signing
keys travel **sealed** inside the bundle, and so does the server's certificate:
the company certificate uploaded in Settings › Server address › Certificate, the
server's own authority and its key. The restored server serves the certificate
the server had, so every browser that trusted it reaches it at the same name.
A certificate the deployment names outside the data directory (`--tls-cert`,
`--tls-key`) stays the deployment's; `dr restore` then says so in one line.

The server's license travels sealed in the bundle too, with the trust document
that verifies it. Restored on the server it was made on, the license comes back
and keeps working, and a license that server holds now is kept. The server is
known by its machine ID (`/etc/machine-id`): a virtual machine cloned with the
same machine ID counts as the same server and gets the license back, so give a
clone its own ID (`sudo rm /etc/machine-id && sudo systemd-machine-id-setup`)
before you restore onto it. A license is
active on one server at a time and the license service moves it, so a bundle
restored on another server brings only the trust document: the restore says,
before it starts and on its last line, that the server comes back without an
active license, and gives the command that activates it there
(`sudo olivares activate --transfer`, or `sudo olivares license install <file>`
for a license file). Bundles made before 1.0.2<!-- release-fixed --> carry no license, and on a paid
edition the restore says so. A license the deployment supplies through
`OLIVARES_LICENSE_PATH` or `OLIVARES_LICENSE` stays the deployment's: the backup
names it among what it leaves out.

**The enrolled DR restore control supports PostgreSQL 15, 16, 17 and 18** (measured on 15.19, 16.15, 17.11 and 18.6). Other majors refuse with `DR restore control contract: PostgreSQL major <major> is unsupported (verified contracts: 15, 16, 17, 18)`, where `<major>` is the detected server major. A control is never repaired: after an in-place major upgrade, a control that does not match the new major's catalog and permissions is refused.

## What a backup carries and what it leaves out

Every entry in the data directory has a rule: the bundle either carries it or leaves it out for a stated reason.

- **Carried:** the main store (`VACUUM INTO` on SQLite, `pg_dump` on PostgreSQL) and every module store declared in the data directory — including `session-cockpit` on Olivares AI Engineer and Business (snapshotted with `VACUUM INTO` on SQLite; on PostgreSQL the database carries the rows and `session-cockpit` carries the node key and certificate); the signing keys, sealer keys, local communication keyrings, `execution-environment-id`, data-directory TLS files, ACME renewal files (`acme.json`, `acme-account.key`, `acme-credential-namespace`), SFTP listener host key (`sftp-host-key`), offline activation audit journals (`enterprise-activation.audit.jsonl`, `enterprise-activation.audit.draining.jsonl`), forced-downgrade audit log (`upgrade-audit.log`), and license custody; the data trees (`profile-homes`, `tool-logins`, `tools`, `tools.jobs`, `session-skill-homes`, `accounts`, `gitpublish`, `skills`, `enterprise-activation.d`, `session-checkpoints`, `outside-stores`, `session-cockpit`); and every registered folder unless marked `backup: false`.
- **Left out by rule (named in `not_included`):** message attachments (`session-attachments`), session Git worktrees including any uncommitted work (`session-worktrees`), terminal output history (`terminal-history`), the license-service binding directory `connect/` (its identity files travel via license custody on the same host, while host-bound locks stay behind; on another host re-activate to bind), ad-hoc session folders (`session-workspaces` and, on Engineer and Business, `local-node-workspaces` — run sessions in a registered folder or copy those folders beside each backup if you need them), temporary, runtime, lock, log (`olivares.log`), and host-metrics files, downloaded model weights (`ollama`, `model-servers`), `backups/` and `dr-recovery.key`, erasure tombstones (`erasure-tombstones.jsonl`, `erasure-tombstone.key`, which never leave the host), and mount-point entries (`lost+found`, quota files, `.snapshots`, `.snapshot`, `.zfs`).
- **Symlinks:** a registered folder whose path or parent became a symlink since registration is refused and listed in `not_included` (re-register at its real path or use a bind mount). A symlinked data-directory subtree root (`profile-homes`, `session-cockpit`, etc.) is followed at backup time and restored as a real directory (symlinks inside a tree are preserved as symlinks). Regular custody and state files (`*.key`, TLS, ACME, `sftp-host-key`, `upgrade-audit.log`) are opened with `O_NOFOLLOW`: a symlinked file is not copied and is named in `not_included`.
- **Unknown files or folders (CLI exit `7`, API `failed`):** every top-level file and folder is decided individually (no wildcard skips a file silently). If the data directory holds any file or folder that no version of the server declares, both CLI and API still write and keep the bundle without it and list each path in `not_included` (kind `unknown`). `olivares dr backup`, `dr verify`, and `dr drill --from` exit `7`; console and scheduled backups and scheduled verifies end as `failed` with `failure_reason: "unknown_content"` and the omitted paths. Move your own files out of the data directory, or list their top-level names in `OLIVARES_DR_LEAVE_OUT` (comma-separated) so backups record them as left out and exit `0`. A name the server keeps is never left out. A folder that holds a registered folder and something beside it is decided the same way, and its reason names what lies beside.
- **Bundles from 1.0.0<!-- release-fixed --> to 1.0.5<!-- release-fixed -->:** they still restore. Because those bundles do not record `edition`, `dr restore` and `dr verify` on Engineer or Business warn before writing when `session-cockpit` is absent (for both SQLite and the PostgreSQL node key and certificate). Newer bundles record `edition`, so restoring a Community bundle on Business produces no false warning. Bundles from 1.0.0<!-- release-fixed --> to 1.0.5<!-- release-fixed --> did not carry `acme.json`, `acme-account.key`, `acme-credential-namespace`, `sftp-host-key`, `upgrade-audit.log`, or `session-cockpit`; on 1.0.5<!-- release-fixed -->, keep copies of those files beside each backup and put them back into `/var/lib/olivares/` (mode `0600` for files, owned by `olivares:olivares`, and `restorecon` on SELinux) after `dr restore` and before the first start. `dr restore`, `dr verify` and the notes of a restore from the console name these files in one warning, except `session-cockpit`, which has a warning of its own on Olivares AI Engineer and Olivares AI Business. A restore over a server that has its own ACME files leaves them in place, since the bundle holds none to replace them.

## Back up

While the engine is running, `olivares dr backup` records the backup on the
audit ledger through the engine. Sign the CLI in once under the same account
that runs the backup (`sudo` runs as `root`, so signing in as your own non-root
account is not enough), or pass `--token-file <file>` (or `OLIVARES_TOKEN`):

```bash
sudo olivares login
```

Sign in with a superadmin account, or use a superadmin's token (`olivares tokens issue --superadmin`): the backup's ledger entry is the whole server's, so an organization's token, whatever its role, is refused before the backup starts.

**SQLite** (single node): safe while `serve` is running (the snapshot uses
`VACUUM INTO`; WAL allows the concurrent read). On a package install the data
directory and its keys belong to the `olivares` service account, so run the
backup with `sudo`, as the restore below does, and write it to a directory that
exists. Create one once, owned by root and closed to everyone else:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

When the output directory is missing the command says so and names the directory;
when a file of the data directory is not readable it says which and asks for `sudo`.

**Postgres**: a consistent `pg_dump --format=custom` driven by the same
command (below), or hand it a pre-made dump
with `--snapshot-file`. Running the dump directly **requires `--admin-dsn`**:
`pg_dump` keeps `row_security=off` and aborts as the application role against
`FORCE ROW LEVEL SECURITY` tables, so the command refuses up front rather than
producing nothing. For near-zero RPO, `--pitr-ref` produces a keys+manifest
companion bundle that pairs with your WAL-archiving PITR setup
(`deploy/postgres/backup/pitr-setup.md`); the wrapper scripts
`deploy/postgres/backup/pg-dump.sh` / `pg-restore.sh` package the same flow.

On a postgres-prod install, run it as root (after `sudo olivares login`, or with `--token-file <file>` while the engine is running) with the connections `olivares setup`
wrote for the service in `/etc/olivares/secrets`:

```bash
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --out /var/backups/olivares/olivares-pg-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

`--owner-dsn` is the owner role postgres-prod keeps apart from the application
role: the backup runs its schema checks as that role and refuses without it. Leave
it out only on a single-role database.

Two switches worth knowing:

- The backup **refuses to capture a ledger that does not verify** at backup
  time: `--allow-unverified` exists, is logged, and is not recommended.
- With a **pre-made** snapshot (`--snapshot-file`/`--pitr-ref`) and no
  `--admin-dsn`, the backup warns that the captured tenant set may be
  RLS-limited and **incomplete**: the dump itself is fine, the manifest's
  cross-tenant inventory is what needs the admin role. (Running `pg_dump`
  *directly* is a different case: it is refused outright, see above.)

**Scheduling:** every install backs itself up from its first start. With no
stored schedule the engine stores a daily backup at 02:00 UTC kept 30 days, a
weekly restore test on Sunday at 03:00 UTC and a 24-hour RPO target. It writes
the bundles to `backups/` in the data directory and seals them with
`dr-recovery.key`, a key it generates beside them, unless
`OLIVARES_DR_PASSPHRASE_FILE` names your own passphrase file. Change or turn the
schedule off on the console's Backups page; a stored schedule, including one you
emptied, is never replaced on upgrade. An install that already holds bundles in
`backups/` when it first stores this schedule keeps every one: retention stays
off until you set it. The bundles share free space with the live data, so watch
that disk on a large install. `olivares dr status` shows the schedule,
the last backup and restore test, and says when every copy is on the data disk:

```bash
olivares dr status
```

`olivares dr status` talks to the running engine, so it uses your saved sign-in (or `--server` / `OLIVARES_SERVER_URL` in scripts). On the server, sign in once with `olivares login` (see [The CLI on the server](/how-to/install-from-packages/#the-cli-on-the-server)), or run it as the service account without signing in:

```bash
sudo -u olivares olivares dr status
```

Those copies and their key share a disk with the data, so a disk failure loses
all three. Add an offsite target on the Backups page (or copy a bundle with
`olivares dr push`) and keep the recovery key off the host. To verify a
scheduled bundle yourself, give `olivares dr verify` that key:
`--passphrase-file /var/lib/olivares/dr-recovery.key`.
If somebody may have read that key or a
bundle, [replace the keys of the server](/how-to/replace-the-keys-of-a-server/).

For your own cadence or target, the Compose stack also ships a
[backup profile](/tutorials/getting-started/docker-compose/#3-encrypted-dr-backups-the-backup-profile),
the Helm chart a
[CronJob](/tutorials/getting-started/kubernetes/#4-scheduled-encrypted-backups);
on bare metal, cron the command above. The figures in the table are
targets. For the cron tiers, the RPO target is the cron interval. `dr drill`
measures the RTO on a synthetic ledger (restore, boot and verify): SQLite
always, PostgreSQL when you give it `--scratch-dsn`. It does not measure RPO.
The measured RTO values, with their event counts and the host they were taken
on, are in `docs/DR-RUNBOOK.md`; they are not the targets in this table.

| Tier | Mechanism | Target RPO | Target RTO |
|---|---|---|---|
| SQLite | `dr backup` on cron | the cron interval | < 15 min |
| Postgres logical | `pg-dump.sh` on cron | the cron interval | < 30 min |
| Postgres PITR | base backup + WAL archiving | ≈ seconds | < 30 min |

Mirror bundles **offsite** and keep the KEK **separate from the bundles**
(3-2-1): a same-host backup is not disaster recovery, and a bundle traveling
with its passphrase is not encrypted in any sense that matters.

## Drill: before you need it

`dr verify` checks a bundle **without touching your data directory**.
On SQLite it restores into a scratch directory and verifies ledger continuity,
and exits non-zero when that check fails. On Postgres, give it a scratch
server with `--scratch-dsn`: it creates a throwaway database with its own
roles there, restores the bundle into it, verifies the ledger and drops
both. Run the check with:

```bash
sudo olivares dr verify --in /var/backups/olivares/olivares-dr-<ts>.drbundle \
  --passphrase-file <your-dr-passphrase-file>

# Postgres: a superuser maintenance DSN of the server (the role olivares setup uses)
sudo olivares dr verify --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --passphrase-file <your-dr-passphrase-file> \
  --scratch-dsn file:/run/secrets/scratch.dsn
```

The DSN is a superuser's: an estate `olivares setup` provisioned carries the
tenant inventory, and restoring it is a superuser step, as `dr restore
--superuser-dsn` takes on a real target.

The DSN is a `file:` or `env:` reference, never an inline credential. Without
`--scratch-dsn` a Postgres bundle is checked for its digest and that its keys
decrypt, and the output says the ledger was not restored.

`dr inspect --in <bundle>` prints the manifest (no KEK needed, no secrets
shown): what engine, which tenants, which chain tips. Run the drill on the
same cadence as the backup; an unverified backup is a hope, not a control.

## Restore

Install the same release on the machine first, from the package or as
Olivares AI Server. The package starts the service as soon as it is installed,
so the machine already holds a new, empty server: the restore replaces it. That
takes `--force` and a declaration of who restores and why (`--operator` and
`--reason`), which is recorded in the restored ledger. The engine must not run
while its files are replaced: stop it, restore, then start it. A restore
refuses while an engine answers for the data directory, and changes nothing.

**SQLite:**

```bash
sudo systemctl stop olivares
sudo olivares dr restore --in /var/backups/olivares/olivares-dr-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine sqlite \
  --passphrase-file <your-dr-passphrase-file> \
  --force --operator "<your name>" --reason "<why>"
sudo systemctl start olivares
```

**PostgreSQL:** first put the audit key you kept with your backups, the first
machine's `/etc/olivares/pki/audit-ed25519.pem`, at the same path on this machine,
instead of making a new one as the install guide does for a new server:

```bash
sudo install -d -m 0750 -g olivares /etc/olivares/pki
sudo install -m 0640 -g olivares <kept-audit-key> /etc/olivares/pki/audit-ed25519.pem
```

The bundle names that key and does not carry it: with another key the restore
refuses and changes nothing. Then run `sudo olivares setup` with the postgres-prod
profile, as on the first machine, so this machine has its database, its roles and
their connection files, and give it that file when it asks for the audit signing
key. Then the same, with those connections and a database superuser's:

```bash
sudo systemctl stop olivares
sudo olivares dr restore --in /var/backups/olivares/olivares-pg-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine postgres \
  --dsn file:/etc/olivares/secrets/app.dsn \
  --owner-dsn file:/etc/olivares/secrets/owner.dsn \
  --admin-dsn file:/etc/olivares/secrets/admin.dsn \
  --superuser-dsn file:<dba-dsn-file> \
  --passphrase-file <your-dr-passphrase-file> \
  --force --operator "<your name>" --reason "<why>"
sudo systemctl start olivares
```

`--superuser-dsn` names a file, readable only by root, that holds a PostgreSQL
superuser connection to the Olivares AI database itself: the superuser connection
setup asked for, with `/olivares` at the end instead of `/postgres`. The restore
uses it only to reinstate the tenant inventory setup installed, which the
Olivares AI roles cannot recreate; delete the file once the restore is verified.
On a single-role database, leave out `--owner-dsn`.

On PostgreSQL 15, 16, 17 and 18, set `max_locks_per_transaction = 256` in the
server's `postgresql.conf` and restart PostgreSQL before the restore: replacing
the new server's estate drops and recreates every table in one transaction, and
the default lock table is too small for that. Without it the restore fails
whole, changes nothing and names the setting. To find that file, run `SHOW config_file` as a
PostgreSQL superuser on the database server; with a package install of PostgreSQL:
`sudo -u postgres psql -c 'SHOW config_file'`.

The restore runs as root, because the bundle and its passphrase are root's. The
service runs as its own account, `olivares`, which owns the data directory: every
file the restore writes there is given to that account, with the mode the engine
gives it, so the service starts on the restored files with nothing more to do.
What root owned there before keeps its owner.

In registered folders outside the data directory, the files that belonged to `olivares`
on the first server go to `olivares` on this one, whatever its number is here, and so do
the ACL entries that named it. The restore prints how many files and folders it changed,
with one example. Files of other accounts keep their numbers. When one of those numbers
is the one `olivares` has on this server, the last lines of the restore warn of it and
name up to five of the files: check whose they are.

A restore run with an earlier version does not do this: the files in those folders keep
the owner and group numbers they had on the first server. Where `olivares` has another
number on this server, the service cannot open such a folder and answers that it has no
permission to open it. An earlier version answers
`workspace root is not a directory on this node`. This happens when the first server was
installed with 1.0.0<!-- release-fixed --> or 1.0.1<!-- release-fixed --> and this one with a
later version, or when the account got another number for any other reason. After
the restore, compare the numbers, with your own folder's path:

```bash
sudo stat -c '%u:%g %n' /var/lib/olivares
sudo stat -c '%u:%g %n' /srv/larkspur/platform-api
```

If the second line shows the numbers `olivares` had on the first server and not the
ones of the first line, give those files to this server's account before you start
the service, once for each such folder. Here the old numbers are 999 and 989:

```bash
sudo find /srv/larkspur/platform-api -xdev -uid 999 -exec chown -h olivares {} +
sudo find /srv/larkspur/platform-api -xdev -gid 989 -exec chgrp -h olivares {} +
```

Only what carries those two numbers changes: another person's files keep their
owner, a symbolic link is changed and not the file it leads to, and the contents of
a filesystem mounted inside the folder are left alone. Olivares AI adds no ACL entries to these
folders; where you gave the account one yourself, replace it, with the permissions it
had: `sudo setfacl -x u:999 -m u:olivares:rw <file>`.

Before it writes anything, the restore checks what it needs outside the data directory and on each filesystem it writes to: that it can make and write every registered folder; on SELinux, that each folder has the rule that labels it; that each filesystem has room for everything that lands on it, the store, the folders and the data directory's files counted together when they share one (the space and the inodes the account that runs the restore can use: run as root, that includes the blocks the filesystem reserves for root); and that neither the data directory nor any folder lies under a mount point the system declares with nothing mounted there. A line of `/etc/fstab` declares its mount point unless it has `noauto`; a systemd mount unit declares it when it is enabled and not masked. When something is missing, it stops with exit code 5, names what is missing and what to run, and leaves the data directory as it was. For a mount point with nothing mounted it names every way through, in this order: the command that mounts it; `--files-root <directory>`, to restore the folders somewhere else; `--force`, to write on the disk underneath (the restore then prints one warning line for each such path, and the disk, once mounted, hides those files); and, for a disk that is gone, the `/etc/fstab` line or the unit that declares it. If another program fills a disk while the restore writes, a SQLite restore puts back the state it found and says so: the `*.pre-restore-*` copies return to their names, what it wrote is removed, and a file it replaced in a folder comes back.

The restore sequence is deliberate: signing keys first (fail-closed on
overwrite: `--force` is the explicit override), then the store snapshot,
then it **boots the restored store and proves ledger continuity**, exiting
non-zero if the chain is not safe. With `--force` the previous store and keys
stay beside the restored ones as `*.pre-restore-*`; remove them once you are
satisfied. After any restore, re-verify against your
**off-box** checkpoint pin: a restored older snapshot can pass a naive walk
yet fail the off-box comparison
([troubleshooting § ledger](/how-to/troubleshooting/#the-ledger-fails-verification)).

On Postgres, restoring into a database that already holds an estate is refused
unless you declare it: `--operator` and `--reason` (recorded in the restored
ledger) and `--force`. Then the backup's objects replace the database's in a
single transaction, so the old estate is replaced whole or not at all. Before
it touches anything it saves a `pg_dump` of the database (through `--admin-dsn`,
which is required here) beside the previous signing keys, which stay as
`*.pre-restore-*`; remove them once you are satisfied.

## In a container

A server started with `docker run` as [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) shows keeps its data in the
`olivares-data` volume and runs as the image's own user, uid 65532. Back it up
and restore it with one-off containers of the same image on that volume, so
every file is written as that user, and keep the passphrase and the bundles in
host directories that user owns.

Once, on the server:

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo sh -c 'umask 077; openssl rand -base64 32 > /srv/olivares-dr/passphrase'
sudo chown 65532:65532 /srv/olivares-dr/passphrase
```

Back up and verify, while the server keeps running:

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups \
  --entrypoint olivares "$img" dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /backups/olivares-dr.drbundle --passphrase-file /dr/passphrase
docker run --rm -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr verify --in /backups/olivares-dr.drbundle \
  --passphrase-file /dr/passphrase
```

Copy `/srv/olivares-backups/olivares-dr.drbundle` off the server, and keep
`/srv/olivares-dr/passphrase` apart from it.

To restore on a second machine, start a server there as [`INSTALL-OTHER-WAYS.md`](https://github.com/olivaresai/olivares/blob/main/docs/INSTALL-OTHER-WAYS.md#docker) shows (a new,
empty server on its own `olivares-data` volume). Copy the bundle and the
passphrase to it, and put them where that server's user reads them:

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo install -m 0600 -o 65532 -g 65532 olivares-dr.drbundle /srv/olivares-backups/
sudo install -m 0600 -o 65532 -g 65532 passphrase /srv/olivares-dr/
```

Then stop the server, restore into its volume and start it again. The restore
replaces the new, empty server, which takes `--force` and the declaration
(`--operator`, `--reason`):

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker stop olivares
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr restore --in /backups/olivares-dr.drbundle \
  --data-dir /var/lib/olivares --engine sqlite --passphrase-file /dr/passphrase \
  --force --operator "<your name>" --reason "<why>"
docker start olivares
```

The Compose stack has its own
[backup profile](/tutorials/getting-started/docker-compose/#3-encrypted-dr-backups-the-backup-profile).

## The two keys that decide everything

| Key | Rule |
|---|---|
| **The DR KEK** (passphrase or raw key) | without it every bundle is noise. Store it in a different system than the bundles; losing both at once is the failure mode |
| **`/etc/olivares/pki/audit-ed25519.pem`** (postgres-prod) | the server signs its ledger with this operator key, and a bundle names it without carrying it. Keep a copy with your bundles, in a different place than the DR KEK: a restore on another machine needs the same key |
| **`audit-signing.key`** (in the data dir) | back it up off-box at provisioning: the engine only **warns** on first boot, there is no enforced escrow, and a lost key makes the ledger permanently unverifiable. Pin the public key off-box too (`GET /v1/audit/pubkey`) |

## The sealer keys

Four more keys in the data directory seal what the server stores:
`secret-store.key` (the stored secrets), `totp-seed.key` (authenticator app
enrollments), `sso-secret.key` (single sign-on secrets) and
`eventing-secret.key` (event subscription secrets). The engine makes them at
its first start, and every bundle carries them sealed, so a restore brings them
back with what they sealed. A key the environment supplies
(`OLIVARES_SECRET_STORE_KEY` and its siblings) is the deployment's: keep it as
you keep the DR KEK.

Take the first backup once setup is done. A backup taken with a key is the only
way to get back what was sealed under it if the file is lost: up to
1.0.5<!-- release-fixed -->, a power cut in the first seconds after the first
start could leave these files empty. In the releases after it, the
engine writes every key to the disk before it uses it, and a start that finds a
key file empty says what was sealed under it and how to recover
([after a power cut](/how-to/troubleshooting/#after-a-power-cut-a-sealer-key-file-is-empty)).

For KMS-based custody of the signing keys themselves (BYOK envelopes,
rotation ceremonies, `olivares keys`), see the
[CLI reference](/reference/cli/); for the failure-mode walkthroughs, the
[troubleshooting page](/how-to/troubleshooting/).
