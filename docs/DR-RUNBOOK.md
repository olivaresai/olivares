<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->
# Disaster Recovery runbook: Olivares AI server

**Date:** 2026-06-09 · **Status:**
implemented and tested (SQLite end-to-end; Postgres via documented standard
mechanism, see §9 Limits).

> **Thesis.** A product whose integrity IS a per-event hash-chained and signed
> ledger cannot treat backup/restore as a naive `pg_dump`. Restoring
> must **preserve chain continuity** and **key custody**, and
> the restore must **prove** that it did through its built-in verification in every edition.
> Independent post-restore verification through `/v1/audit/verify` requires Olivares AI Business.
> This runbook is the procedure; the tool is `olivares dr`.

**The enrolled DR restore control supports PostgreSQL 15, 16, 17 and 18 in 26.10** (measured on 15.19, 16.15, 17.11 and 18.6). What is measured on those four servers, and by what, is in §9 "What is measured, on which major". Other majors refuse with `DR restore control contract: PostgreSQL major <major> is unsupported (verified contracts: 15, 16, 17, 18)`, where `<major>` is the detected server major. A control is never repaired: after an in-place major upgrade, a control that does not match the new major's catalog and permissions is refused.

Logical PostgreSQL restore re-establishes the compiled custody-table permissions before booting the recovered store: the separate application role receives SELECT only, while the backup administrator retains read access. The ACL changes commit together with the existing authority and login-capability privilege restoration. A malformed custody schema or guard refuses restore and rolls back those privilege changes; normal boot continues to refuse permission drift.

For a logical PostgreSQL backup containing the isolated tenant-inventory function, also pass `--superuser-dsn env:RESTORE_DBA_DSN` (or a `file:` reference). This explicit DBA credential must connect directly to the **target database**; it is never saved, used by `pg_restore`, or substituted for the application, owner or read-only backup administrator. It restores the inventory function's dedicated `NOLOGIN BYPASSRLS` owner and compiled grants. Missing or mismatched DBA authority is refused before custody installation or import. Backups without that function do not require it.

```sh
olivares dr restore --engine postgres --data-dir /srv/olivares-restored \
  --dsn file:/run/secrets/restored-app.dsn \
  --owner-dsn file:/run/secrets/restored-owner.dsn \
  --admin-dsn file:/run/secrets/restored-admin.dsn \
  --superuser-dsn env:RESTORE_DBA_DSN \
  --in /srv/backups/estate.drbundle --passphrase-file /run/secrets/dr-passphrase
```

The DBA step accepts only the exact compiled inventory function imported under the target schema owner with stripped grants. Ordinary boot and `db init --install-directory-inventory` continue to refuse drift. If post-import verification refuses a changed definition or unsafe inventory role, its authority transaction rolls back, but the imported database and restored keys remain for recovery; the command returns failure and does not claim ledger continuity. Correct the reported cause and repeat recovery into a new empty target.


---

## 1. Why a signed ledger needs more than a dump

The ledger (`core/audit`, `docs/SECURITY-HARDENING.md`) is, per tenant, an append-only chain with
hash chaining where **each event carries an Ed25519 signature** over its chain
hash, periodically anchored by **signed checkpoints**. Three hazards are
exclusive to restoring it:

1. **Key omission.** The **per-event** signing key ALWAYS lives on-box (the
   hot path is never routed off-box, not even with KMS checkpoints:
   `core/audit/eventsig.go`). If you restore the store **without** that key, **all**
   per-event signatures fail; worse: a clean boot mints a **new** key and
   subsequent events chain under it with no rotation record. The key is an
   **inevitable** part of the DR set.
2. **Inconsistent snapshot.** Tail-truncation detection depends on the
   `audit_heads` row matching the last row of `audit_events`. A per-table copy or
   a file copied hot without consistency turns a recoverable restore
   into a (correctly) detected break.
3. **Silent incomplete restore.** A restore that loads a bundle older or
   more partial than expected is cryptographically valid on its own: it takes an
   out-of-band assertion of the expected tip to know the restore is complete.

`olivares dr` answers all three: the **manifest** records per tenant the tip
(seq+hash) and the key fingerprint at the moment of the backup and **refuses to certify**
a backup whose chain is not already green; the **bundle** carries the store snapshot
and the signing keys **encrypted** under an operator KEK; and `dr restore`/`dr verify` **re-verify**
chain + per-event signatures + checkpoints against the restored store **and** check
that the tip and the key fingerprint match the manifest. New bundles also bind the
complete manifest and every non-manifest payload with `hmac-sha256-kek-v1` under that
operator KEK, so metadata and payload tampering is rejected before restore writes.

---

## 2. The DR bundle (what is backed up)

A bundle (`*.drbundle`) is a `tar.gz` with a fixed layout:

```
manifest.json      control record (NOT secret): tips per tenant, public key
                   fingerprints, snapshot method and digest, instant (RPO),
                   per-file digest inventory and keyed authentication tag.
keys/kek.json      KDF parameters to re-derive the KEK (Argon2id salt; no secret).
keys/*.enc         installation custody, AES-256-GCM under the KEK.
store/<snapshot>.enc   the consistent store snapshot, AES-256-GCM in chunks under the
                   KEK (absent in PITR mode).
files/<kind>-<name>.tar.enc   one sealed tar per directory of files the database does
                   not hold, in the same chunked format; the manifest lists every file
                   by path, size, SHA-256 and mode.
```

- **Files:** the bundle also carries the sign-ins and homes of the AI tools under the
  data dir (`profile-homes`, `tool-logins`, `tools`, `session-skill-homes`,
  `accounts`, `gitpublish`, `skills`), the stores a module keeps outside the database
  (`outside-stores`, and the folder of the data directory an edition keeps its own store
  in, such as `session-cockpit` on Olivares AI Engineer and Business), and every registered
  folder, read-only, so a restore on another host returns the work and the sign-ins, not
  only the rows. The list of those stores is the one the erasure reads: every store a
  module declares is carried. A store's database file is carried as a snapshot taken the
  way the main store's is (SQLite's `VACUUM INTO`), safe while the server runs; the files
  SQLite keeps beside it are not carried, as the snapshot holds what they hold.
  `accounts` holds each person's own homes, those of their sessions on a shared provider
  profile included (`.persons/<organization>/<person>/profile-homes/<profile>`, and
  `.persons/<organization>/.session-<id>/profile-homes/<profile>` for a session that keeps
  a home of its own), and
  `profile-homes/.retired/<profile>` holds the tool state an upgrade moved out of a shared
  profile's home (see the changelog's **Security** entry).
  A folder registered with `backup: false` (a scratch folder) is not copied, and neither is
  a registered folder whose stored path no longer resolves to itself (it, or a folder above
  it, became a symlink since it was registered: register it again at its real path, or use
  a bind mount). Data-directory subtrees (`profile-homes`, `session-cockpit`, and the rest)
  follow a symlinked subtree root at backup time and restore as a real directory, while
  symlinks inside a tree are preserved as symlinks; regular custody and state files (signing
  keys, TLS, ACME, `sftp-host-key`, `upgrade-audit.log`) are opened with `O_NOFOLLOW`, so a
  symlinked regular file is not copied and is named in `not_included`. Excluded folders —
  including `session-attachments` (message attachments), `session-worktrees` (session Git
  worktrees, including uncommitted work), `terminal-history` (terminal output history),
  `connect/` (license-service binding directory; its identity files travel via license
  custody on the same host, while host-bound locks stay behind), `ollama`, and
  `model-servers` — are listed by name under `not_included` in the manifest (`olivares dr inspect`). Owner, mode, times and POSIX
  ACLs are restored as far as the restoring user may set them: run the restore as root
  to keep owners. A file written to while it was copied is flagged
  `changed_during_backup`; the copy of a running estate is crash-consistent for files,
  so for a clean copy pause the sessions first. On PostgreSQL the backup reads the folder
  registry from the dump it carries, with the `pg_restore` beside `pg_dump`, as a SQLite
  backup reads it from its snapshot. Where there is no `pg_restore`, as in the container
  image, the engine reads the dump itself. It always reads a dump given with
  `--snapshot-file` to its end, because `pg_restore` gives no error for one that is cut
  short after the registry. A dump that it cannot read, or that is not whole, refuses the
  backup. A PITR
  companion (`--pitr-ref`) carries no dump, so it lists the registry under `not_included`:
  copy the registered folders with the base backup.
- **Restore of files:** `dr restore` puts each folder back at its registered path and
  the data subtrees into the data dir, and refuses before writing anything if a
  destination already holds files; pass `--files-root <dir>` to restore the folders
  under `<dir>/folder-<ref>` on a new host, or `--force` to replace files of the same
  name. `--in-place` and the console restore move the live data subtrees aside as
  `*.pre-restore-*`.
  A restore does not follow a symbolic link that another account can have put in its way.
  When the path of a registered folder goes through one, the restore stops before it writes
  anything and names the link: put the folder itself, or a bind mount, in its place, or pass
  `--files-root <dir>`. It follows a link that only root, or the account that runs the
  restore, can have made: one of the two owns the link and every folder above it, and nobody
  else may write in those folders. On SELinux, the file-context rule and the labels of a folder
  behind such a link are for its real path, which the restore names: the policy does not look at
  the path of a link. Where the backup holds an empty folder and there is a link
  now, the restore leaves the link as it is and names it. A folder that a link replaces while
  the restore runs stops the restore: it takes back what it wrote, except in that folder, and
  names it.
  A restore into a data directory at another path than the backed-up server's brings the
  store back as the backup holds it and records which subtrees it moved
  (`restored-homes.pending`); the restored server's first start then moves the paths the
  store keeps of the AI tools' homes in them (each provider profile's homes and the homes
  each session ran in) to the data directory it serves, records the move in the audit log
  and removes the file, so the sessions the restore brought back resume there.
  A folder above a registered folder that the host does not have (`/srv/larkspur` on a
  clean machine) is made. A restore run as root (the CLI) gives it the mode and owner the
  backup found it with, the owner taken as the folder's own entries are, and the label the
  host's SELinux policy names for it (`restorecon`). The console restore runs as the
  engine: it gives the recorded mode, keeps the engine's account as owner and leaves the
  label the policy gives a folder on creation; run `restorecon` on the folders it names if
  your policy labels them otherwise. A bundle taken before backups recorded these folders
  gets the default mode 0755 applied. The restore names every folder it made and any it
  left as made because it was replaced while the restore ran.
  The session checkpoints travel with the data subtrees, masked as they are, so a restored
  session shows its turns. A checkpoint whose Git objects a backup left out (a pack, which it
  cannot look inside, or an object holding a value it masks) is named in `not_included` with
  that reason: after a restore, the session cannot be reverted to that turn. The engine keeps
  each checkpoint's objects loose, so only a repository someone packed by hand loses its pack.
  **On another server, a restore run as root gives the service account's files to this
  host's `olivares`**, inside the data directory and in the registered folders outside it,
  with the ACL entries that named the account. It takes the account's numbers from the
  bundle, never from a name on this host, and says how many entries it changed, with one
  example. Files of any other account keep their number. When that number is this host's
  `olivares`, as the owner, the group or a name in the ACL, the last lines of the restore
  warn of it, with the count and up to five paths: find out whose they are and give them
  back. When the bundle does not show the account's numbers, the files keep the recorded
  ones and the restore says so. A second run of the same restore changes no owner, and
  warns again while a file is still so.
  **A restore run with an earlier version leaves the numbers of the backup's host on the
  registered folders outside the data directory.** Debian 13
  package 1.0.0<!-- release-fixed --> gave the account 999:989 and 1.0.3<!-- release-fixed --> gives 987:987, so a
  server first installed with 1.0.0<!-- release-fixed --> or 1.0.1<!-- release-fixed -->, and any
  host whose account has another number, meets it: the folder's files are there and the
  service answers that it has no permission to open the folder (an earlier version,
  `workspace root is not a directory on this node`). With the
  service stopped, compare and then give away only what carries the old numbers (here
  999 and 989), once for each such folder:

  ```sh
  stat -c '%u:%g %n' /var/lib/olivares /srv/larkspur/platform-api
  find /srv/larkspur/platform-api -xdev -uid 999 -exec chown -h olivares {} +
  find /srv/larkspur/platform-api -xdev -gid 989 -exec chgrp -h olivares {} +
  ```

  Entries of any other number, the target of a link and the contents of a filesystem
  mounted inside the folder are left alone. The engine adds no ACL entry to these folders; one an operator
  gave the account still names the old number, and is replaced by hand
  (`setfacl -x u:999 -m u:olivares:rw <file>`).
- **A restore that stops half-way:** a CLI `olivares dr restore` writes
  `dr-restore.in-progress` in the target data directory before its first write. It removes
  that file only after the store, keys, data subtrees and license have all finished
  restoring and are on the disks. If the restore is killed or the power fails, or if it
  fails and cannot put back everything it had replaced, `olivares serve` and
  `olivares dr backup` refuse to run on that data directory until
  `olivares dr restore --force` finishes (or you restore into a clean data directory).
- **Network folders** (`olivares netfolder add`): the bundle carries each folder's two
  systemd units, as the data subtree `netfolders`, and not the share's files: a network
  folder is registered with `backup: false`, because its file server keeps the files and
  a daily copy of the whole share on this disk would fill it (`netfolder add --backup`
  copies them anyway). It carries no SMB user or password either: both are only in the
  credential file (`/etc/olivares/netfolders/<name>.cred`), which the bundle lists under
  `not_included` and `dr restore` prints at its end. Know the user and the password from
  elsewhere: the file server's administrator, or, for a folder that is one person's own,
  that person. A restore puts the units in `<data-dir>/netfolders/` with a `README.txt` that
  lists each folder. If the backup could not read the unit directory or a unit (the
  engine's own account may be refused it), `not_included` names what it could not read.
  To mount them again, as root on the restored host:

  ```sh
  cd <data-dir>/netfolders
  install -m 0644 ./*.mount ./*.automount /etc/systemd/system/
  install -d -m 0700 /etc/olivares/netfolders
  # for each SMB folder, with the share's user; the password is read, never an argument
  read -rs PASSWORD
  ( umask 077; printf 'username=%s\npassword=%s\n' '<user>' "$PASSWORD" > /etc/olivares/netfolders/<name>.cred )
  unset PASSWORD
  systemctl daemon-reload
  systemctl enable --now <unit>.automount   # once per folder
  ```

  A folder that is one person's own (`--owner`) needs that person's own SMB password. The
  units name the mount point, the `olivares` account and, on a host that enforces SELinux,
  the appliance's label; on a host that differs, add the folder again with
  `olivares netfolder add` instead. A network folder registered before 0.10 keeps the
  backup setting it had, which is on: turn it off with
  `PATCH /v1/m/sessions/workspaces/<ref>` and `{"backup": false}`.

- **Minimal data:** EVERY `*-signing.key` in the data dir (audit, catalog,
  policy, and any future signing-key class: captured by the glob, pinned by the
  backup-inventory test), `memory-portability.key`, and the default local
  `communication-content-keyring.json` and `communication-cursor-keyring.json`
  when present. The communication pair preserves sealed messages and signed inbox
  continuations after a clean restore. An incomplete pair, or a keyring that is not a
  regular file of permissions 0400, 0440, 0600 or 0640, refuses backup in every edition;
  Olivares AI Engineer and Olivares AI Business also refuse a pair that does not open. An Olivares AI Community server
  upgraded from a release where channels were Olivares AI Community backs up and restores the pair
  it holds, unopened: channels stay part of Olivares AI Engineer.
  The bundle also carries the sealer keys present in the data dir:
  `secret-store.key` (provider keys and runtime secrets), `totp-seed.key`,
  `sso-secret.key` and `eventing-secret.key`. What they sealed opens under no other
  key. A file that holds no whole key (a power cut can leave it empty) is left out and
  listed in `not_included`, and the backup is still made; run `olivares doctor` on that
  server. A sealer key supplied by `OLIVARES_SECRET_STORE_KEY`, `OLIVARES_TOTP_SEED_KEY`,
  `OLIVARES_SSO_SECRET_KEY` or `OLIVARES_EVENTING_SECRET_KEY` is not carried (the
  engine ignores a file beside it) and stays deployment-owned: set the same value on
  the source's `dr backup` and on the restored host, in the environment of `dr restore`
  and `serve`.
  The bundle also carries, sealed the same way, the server's execution-environment
  identity (`execution-environment-id`), to which every provider account is bound. A
  restore is the same server moved: the restored server carries the identity of the server
  that took the backup, its provider accounts and their sessions work there, and the
  original server must not keep running beside it. A restore onto a server that already
  has its own identity with a provider account bound to it refuses and changes nothing,
  even with `--force`. Restore resolves the target identity with the same function as
  `serve`, without creating an identity. If `OLIVARES_EXECUTION_ENVIRONMENT_ID` names
  an identity different from the bundle's, restore refuses before writing anything,
  even when a local identity file names the source server. Remove that override or
  set it to the source identity in both the restore command's environment and the
  service configuration, then retry. Restore does not change deployment configuration.
  An identity supplied by `OLIVARES_EXECUTION_ENVIRONMENT_ID` is not carried: set the
  same value on the restored host for both `dr restore` and `serve`. A bundle written
  by an earlier release also carries no identity. Supply the source identity this way, or
  add its provider accounts again before starting or resuming their sessions.
  The account's files must also be restored. An adopted account home outside the data
  directory needs its own backup coverage; an identity alone does not restore those files.
  The data directory's TLS files travel sealed with the keys: the certificate the
  server serves and its key, the server's own authority and its key, and the server's
  own pair kept while a company certificate is served. A restore sets the target's own
  TLS files aside, so the restored server serves the certificate the server had. TLS
  files the deployment names elsewhere (`--tls-cert`, `--tls-key`) and setup tokens
  remain deployment-owned; a bundle without TLS files makes `dr restore` say
  that the server serves its own certificate and what brings the address back. Only
  regular files are carried (a TLS name the data directory merely links is left out),
  and a restore refuses to write a key, the database or a marker of its own through a link
  in the target's data directory. With `--force`, a link in the place of the database is set
  aside as `olivares.db.pre-restore-*`, also when it leads to a disk that is not mounted.
- **The license travels sealed in its own section of the manifest** (`license`, members
  `license/<name>.enc`, from 1.0.2<!-- release-fixed -->): `license.key`, `license-trust.json`,
  `activation-refresh.json`, `channel-credential.tok` and the regular files of `connect/`
  (its lock excepted), each sealed under the bundle key, with a hash of the server's
  identity for the license service. A license is active on one server at a time and the
  license service moves it, so a restore gives the license back only on the server the
  bundle was made on, and never replaces a license file or a `connect/` that server already
  holds. On another server it restores only the trust document (when the target has none)
  and says, before it writes anything and on its last line, that the server comes back
  without an active license and the command that activates it there
  (`sudo olivares activate --transfer`, or `sudo olivares license install <file>` for a
  license file). The license never fails or stops a restore. A license an override supplies
  (`OLIVARES_LICENSE_PATH`, `OLIVARES_LICENSE`) stays the deployment's and is listed in
  `not_included`. Bundles made before 1.0.2<!-- release-fixed --> have no section and restore as before; on a paid
  build the restore then says when the server has no license.
- **The manifest records one probe per sealer key**, from its variable or its file: an
  HMAC-SHA-256 under that key, with no key material. `dr restore` recomputes each
  probe with the key `serve` will use and reports `key custody intact` only when every
  probe matches. Otherwise it reports `sealer keys NOT restored` and names each key, where
  `serve` reads it and why, for example a variable that holds another key. A sealer with no
  valid key in effect at backup (typically `dr backup` run without `serve`'s variables)
  gets an empty probe: `dr backup` prints a note naming it, and the restore names it too.
- **Bundles from 26.10.1<!-- release-fixed --> and earlier carry neither the sealer keys nor probes.** They still
  restore. Over the source's own data dir (`--in-place` or `--force`), recognized by the
  bundle's audit signing key, the kept sealer key files are the source's and custody is
  intact; a variable set since is not checked and is named.
  Anywhere else the restore names each file and its variable instead of `key custody intact`.
  Put the source's key files in the data dir (mode 0600) with the variables unset, or set the
  variables to the source's keys, before you start `serve`; otherwise provider keys,
  TOTP enrolments, SSO and eventing secrets do not open.
- **Changing the store's key.** `secret-store.key` is the one sealer key IT can change:
  `olivares keys rotate-store`, on the server, with the engine stopped. Take a backup first
  and pass it (`--backup <bundle>` with its `--passphrase-file` or `--kek-key-file`): the
  command checks it as `dr verify` does, refuses a bundle that was not made by this server
  under the key in effect, states the bundle and its time before it changes anything and
  again at the end, and names it in the record's `secret.store_key.rotate` entry. Every
  stored secret is then sealed again in one transaction and the key file is replaced.
  **Take a new backup right after it:** the backup taken before restores the store as it
  was, with the old key it carries, and the one taken after is the first that holds the new
  key. A restore that is given the other key names `secret-store.key` and says so. If the
  command is interrupted it leaves `secret-store-next.key` beside the key file; the engine
  then does not start (it names the file and this command), and a backup vouches for no store key, until the
  command is run again (it finishes) or with `--abandon` (it returns to the old key, when no
  secret was sealed with the new one). With the key in `OLIVARES_SECRET_STORE_KEY` the
  command writes the new key to `--next-key-file` (mode 0600) and seals the secrets again
  only with `--confirm-every-node-gets-the-next-key`; set the variable on every node from
  that file before you start any of them. The other three sealer keys are not rotated by
  this command.
- **The store snapshot is sealed under the KEK too.** It holds the accounts, policies,
  audit ledger and session metadata, so a bundle, including the copy `dr backup
  --offsite-bucket` uploads, reveals only its manifest to anyone without the KEK. It is
  sealed in 1 MiB chunks (AES-256-GCM, one random nonce per chunk, the chunk order and the
  end of the stream authenticated), streamed without loading the snapshot into memory. The
  manifest records `store.encryption` (`aes-256-gcm-chunked-v1`), the tar member is
  `store/<snapshot>.enc`, and `store.sha256` stays the digest of the plaintext snapshot.
  `dr inspect` still needs no KEK. `dr restore` and `dr verify` open the snapshot in their
  scratch directory first: a wrong KEK or an altered, truncated or reordered chunk fails
  there, before the data dir is touched. Sealing and opening each write a second copy of the
  snapshot in the command's scratch folder, so keep free space of about twice the snapshot
  there during `dr backup`, `dr restore` and `dr verify`. The scratch folder is made in
  `TMPDIR` when you set it; otherwise in `/var/tmp`, or in the data directory's `tmp` when
  `/var/tmp` is held in memory, cannot be written or has no room. On a new volume that has no
  `tmp` yet, the command makes it (mode 0700) and removes it when it ends. A `dr restore` that
  root runs over a data directory of another account does not use that `tmp`. Without `TMPDIR` a DR command never uses a
  folder held in memory, such as a tmpfs `/tmp`. When no folder has room for what the
  command writes there (the bundle, or the store), it stops before writing anything, with
  exit code 5, and names the bytes it needs and each folder's free space: set `TMPDIR` to
  a folder on a disk with room and run it again. `dr inspect` reads the manifest without a
  scratch folder.
- **Snapshots are gzip-compressed before sealing.** The authenticated manifest records
  `store.compression: "gzip"`. Restore and verify unseal, then decompress, check the
  original plaintext size and digest, and refuse expansion beyond that declared size.
  Bundles without `store.compression` still open as uncompressed snapshots. Use a binary
  at least as new as the backup producer to restore a compressed bundle.
  Compression reduces storage and upload size, but the sealed length reveals how well
  the combined snapshot compressed. A tenant who can write chosen ledger data and observe
  repeated bundle sizes may infer information about other data in the same snapshot.
  This format accepts that length leak: compression covers the whole snapshot, with no
  per-tenant separation or length padding. Keep bundle access and size observations limited
  to trusted backup operators; do not expose a size oracle to tenants. Encryption still
  protects snapshot contents, and `dr inspect` still needs no KEK.
- **Bundles taken before the snapshot was sealed (manifest `olivares.dr.manifest.v1`)
  still restore and verify,** and both commands warn that the snapshot is not encrypted.
  Take a new backup to seal it; the old bundles and their offsite copies stay readable by
  anyone who holds them until you delete them.
- **Content the backup has no rule for is named, and CLI backup exits 7 while API jobs fail.**
  Every file and folder at the top of the data directory ends in one of three states,
  decided per entry (never silently skipped by a wildcard): carried and verified in the
  bundle, left out by a named rule and listed by exact name in `not_included`, or unknown.
  A folder that holds a registered folder and something beside it is decided the same way,
  and its reason names what lies beside. A data directory that cannot be listed fails the
  backup.
  Mount-point entries — `lost+found` (ext2, ext3, ext4), `aquota.user`, `aquota.group`,
  `quota.user` and `quota.group` (disk quotas), `.snapshots` (snapper on Btrfs),
  `.snapshot` (an NFS server's snapshots) and `.zfs` (ZFS with `snapdir=visible`) — are
  left out by rule and listed in `not_included`, never treated as unknown. So is
  `.volume-owner.txt`, which the container image puts in each new Docker volume. So is the
  audit archive when `OLIVARES_AUDIT_ARCHIVE_DIR` (Olivares AI Business) names a folder of the
  data directory: the bundle carries the ledger, not the archive written from it, so copy the
  archive on its own. An archive you export by hand into a folder that this variable does not
  name is unknown content. A file or a
  folder of the data directory that no version of the server declares is not carried: both
  `dr backup` and the console/scheduled backup still write and keep the bundle (which omits
  the unknown paths), list each path in the manifest's `not_included` with the kind
  `unknown`, and report the paths. The CLI `dr backup`, `dr verify`, and `dr drill --from`
  exit 7 and add `unknown_content` to their JSON output. Through the API, terminal statuses
  stay `completed` and `failed`: a console or scheduled backup ends as `failed` with
  `failure_reason: "unknown_content"` (`last_run_status: "failed"`,
  `last_run_failure_reason: "unknown_content"`, `last_run_unknown_content`), and the
  scheduled restore test of such a bundle ends as `failed` with
  `last_verify_failure_reason: "unknown_content"`, `last_verify_unknown_content`, and
  ledger action `dr.verify.failed`. The console and `olivares dr status` name the same
  paths. For each such path: if it is yours, move it out of the data directory, or name it
  in `OLIVARES_DR_LEAVE_OUT` (names of entries at the top of the data directory, separated
  by commas, such as `OLIVARES_DR_LEAVE_OUT=notes.txt,old-exports`): in the environment of
  `dr backup`, and for the console's and the scheduled backups in the server's environment
  file (`/etc/olivares/olivares.env`), then restart the server. The next backup lists those
  names in `not_included` as the administrator's own, left out, and exits 0. A name the
  server keeps is never left out this way. If the server wrote it, keep a copy of it with
  the bundle and report it. Until 1.0.5<!-- release-fixed -->, a backup listed such a folder among what it left
  out, passed over such a file, and exited 0.
- **The folders sessions work in without a registered folder are left out.** A session
  that names no registered folder works in a folder of its own under
  `<data-dir>/session-workspaces`; on Olivares AI Engineer and Business, the sessions the
  server runs as its own node work under `<data-dir>/local-node-workspaces`, one folder per
  organization. A bundle carries neither: the manifest lists each in `not_included` with
  that reason, and a restore does not bring those folders back. To
  keep that work, run the sessions in a registered folder, which a backup carries unless
  it is registered with `backup: false`, or copy those folders yourself beside each
  backup, for example with the server stopped:
  `tar -C /var/lib/olivares -cpf session-folders.tar session-workspaces local-node-workspaces`
  (name only the folders that exist).
- **Bundles taken by 1.0.0<!-- release-fixed --> to 1.0.5<!-- release-fixed --> do not carry an edition's own store or node key.** On Olivares AI
  Engineer and Business with SQLite, they carry no `session-cockpit` folder: the session
  cockpit's store (its nodes, their enrollment tokens and the node CA, its policies). With
  PostgreSQL the database carries the rows, while `session-cockpit` on disk still held the
  node's key and certificate. Newer bundles record `edition` in the manifest,
  so restoring a Community bundle onto Engineer or Business produces no false warning. For
  bundles from 1.0.0<!-- release-fixed --> to 1.0.5<!-- release-fixed --> (which do not record `edition`), `dr restore` and `dr verify`
  warn before anything is written — both for SQLite and for the PostgreSQL node key and
  certificate — and the rest restores as it did; a restore in place leaves the folder that
  is there as it is. If you kept a copy of that folder taken with the server stopped
  (`tar -C /var/lib/olivares -cpf session-cockpit.tar session-cockpit`), put it back after
  the restore and before the restored server starts: remove the folder
  (`rm -rf /var/lib/olivares/session-cockpit`), extract the copy
  (`tar -C /var/lib/olivares -xpf session-cockpit.tar`) and, on a system with SELinux, run
  `restorecon -R /var/lib/olivares/session-cockpit`. If the restored server has already
  started, stop it and do the same: the copy replaces the node CA that start made.
- **What the bundle leaves out is named.** The manifest lists the real path and the
  reason of each directory it did not copy in `not_included`; `dr backup` and `dr inspect`
  print the same list on one line on stderr (`not included in this bundle ...`, so the
  text stdout stays as scripts know it) and the Backups page shows it in the backup's
  detail. Back those paths up yourself when you need them. A bundle taken before this
  list existed has no `not_included`: that means "not recorded", not "nothing left out".
- **The key fingerprint is the public one** (one-way); the private key never appears in
  the manifest, only encrypted in `keys/*.enc`. Non-signing communication keyrings
  have no public-key fingerprint; the bundle authenticates their encrypted bytes.
- **Every non-manifest payload is inventoried by path, size and SHA-256.** The manifest is
  authenticated with `hmac-sha256-kek-v1` under the operator KEK. This is keyed integrity,
  not a public signature: anyone holding the KEK can authenticate a bundle.

---

## 3. Key custody (the secure heart)

- The KEK is supplied by **the operator**: a **passphrase** (Argon2id, memory-hard) or a
  **raw 32-byte key** (the KMS-wrapped path). The
  bundle never contains the KEK; an incorrect passphrase **fails the GCM tag** (authenticated
  error, never a silently wrong key).
- **Without the KEK there is no restore at all.** The KEK seals the store snapshot as well
  as the keys, so a lost KEK loses the bundle's data, not only its verifiability. Keep it
  **separate** from the bundles
  (secrets manager / KMS / sealed envelope). Whoever holds a bundle **and** the KEK
  can re-sign the ledger: treat it as the signing key itself.
- **KMS/HSM seam.** Today the on-box keys are encrypted with the operator KEK.
  Later, the KEK can be a key wrapped by KMS/HSM (mode
  `--kek-key-file`), and checkpoints can already be signed off-box today
  (`OLIVARES_LEDGER_SIGNER`, `docs/SECURITY-HARDENING.md`; Olivares AI Business). The **per-event** signature will stay on-box by
  design, so the `audit-signing.key` encrypted in the bundle remains necessary.
- **A key the operator holds.** When the server signs with a key IT provides
  (`OLIVARES_AUDIT_SIGNING_KEY_FILE`, as the `postgres-prod` profile requires), the bundle
  does **not** carry it, and leaves out the `audit-signing.key` the package's first boot
  left in the data directory, since the ledger is not signed with that one. The manifest
  names the operator's key by its public fingerprint (`operator_keys`), and `dr backup`
  says so. `dr restore` and `dr verify` must then be given the same key through
  `OLIVARES_AUDIT_SIGNING_KEY_FILE`: without it, or with another key, they stop before
  anything is written and name the fingerprint they need. Keep that key with the bundles.
  The catalog and policy keys follow the same rule when their variables supply them.
  A key file in the data directory that `OLIVARES_AUDIT_SIGNING_KEY_WRAPPED_FILE`,
  `OLIVARES_CATALOG_SIGNING_KEY_WRAPPED_FILE` or `OLIVARES_POLICY_SIGNING_KEY_WRAPPED_FILE`
  (sealed envelopes; Olivares AI Business), or the matching `*_SIGNING_KEY_FILE`, names is
  left out by rule whatever its name is: the backup lists it in `not_included`, says to keep
  it with the bundles, and exits 0. An envelope that no variable names, such as the output
  of `olivares keys rotate` before you put it in place or a superseded one, is unknown
  content: move it out of the data directory.
- **A rotated audit key** (`olivares keys rotate`, Olivares AI Business). The sealed key keeps
  the public keys it retired, and a backup, a restore and `dr verify` check each part of the
  ledger with the key that signed it. A backup from before the rotation restores with the
  rotated key too. The manifest also lists the retired public keys (`prior_audit_keys`). A
  restore given the audit key without that history accepts one of them only where the ledger
  holds the boundary that `olivares audit key-transition` recorded with the key service, and
  otherwise stops and names the keys it lacks. So keep the sealed file, not only the key in it.
  A boundary whose signature does not verify stops a backup and a restore, as it fails
  `olivares audit verify`.
- **The server's own state travels sealed with the keys.** Beside the keys and the TLS
  files, `keys/*.enc` carries the ACME settings, account key and credential namespace the
  server keeps beside its own certificate (`acme.json`, `acme-account.key`,
  `acme-credential-namespace`), so a restored server keeps renewing it; the SFTP
  listener's host key (`sftp-host-key`), so its clients find the same server; and the
  activation audit records a command wrote with the server stopped
  (`enterprise-activation.audit.jsonl`), which the restored server appends to its audit
  ledger at its first start. Bundles taken by 1.0.0<!-- release-fixed --> to 1.0.5<!-- release-fixed --> carry none of them. A server
  restored from such a bundle makes a new SFTP host key; to keep the old one, put back a
  copy of `sftp-host-key` taken beside the backup before the restored server starts: mode
  0600, owned by `olivares:olivares`, and on a system with SELinux
  `restorecon /var/lib/olivares/sftp-host-key`. On a server that renews its certificate by
  ACME, a server restored from a 1.0.0<!-- release-fixed --> to 1.0.5<!-- release-fixed --> bundle serves the certificate and does not
  renew it (`GET /v1/server/acme` answers `enabled: false`): keep copies of `acme.json`,
  `acme-account.key` and `acme-credential-namespace` beside each backup and, after
  `olivares dr restore` and before the first start, put all three back into
  `/var/lib/olivares/` with mode 0600, owned by `olivares:olivares` (and on a system with
  SELinux run `restorecon -v /var/lib/olivares/acme.json /var/lib/olivares/acme-account.key /var/lib/olivares/acme-credential-namespace`),
  or set ACME up again after the restore. `dr restore` and `dr verify` of such a bundle, and
  the notes of a console restore, name in one warning every file it does not hold. A restore
  over a server that has its own `acme.json`, `acme-account.key` and
  `acme-credential-namespace` leaves them in place, since the bundle holds none to replace them.
- **3-2-1.** A backup on the same host/cluster **is not** disaster recovery: copy the
  bundles **off-site**. `dr backup --offsite-bucket …` replicates each bundle to an
  S3-compatible target in the same run; `dr
  push`/`dr pull`/`dr list --offsite` manage the mirror. Offsite credentials are
  passed **by reference** (a file or the standard `AWS_*` env), never inline. A push
  failure **fails** the backup: the operator is never left with only a local copy.

---

## 4. DR strategy and where this runbook fits

Mapping to the AWS DR whitepaper (*Disaster recovery options in the cloud*):

| Strategy | RPO/RTO | What it provides |
|---|---|---|
| **Backup & Restore** | hours → minutes | **this runbook**: bundles + verified restore |
| Pilot Light / **Warm Standby** | minutes | HA active-passive (Postgres leader election, intra-region): implemented; the operator `LeaderRouting` path awaits its recorded qualification run (`docs/HA-LEADER-ROUTING.md`) |
| Region-scoped residency (not a DR tier) | - | implemented: each tenant's data lives in exactly one regional backend, limiting blast radius and fixing data location (`docs/MULTI-REGION-RESIDENCY.md`); HA is intra-region |
| **Multi-site active/active** | ~zero | **not implemented / planned**: requires cross-region replication of the same tenant, conflict semantics and a tested failover; nothing today keeps a second active copy of a tenant |

Verified backup/restore is the **foundation**: without it being correct and tested, the
upper tiers have nothing to recover from.

---

## 5. Target RPO / RTO per tier

| Tier | Mechanism | Target RPO | Target RTO | Notes |
|---|---|---|---|---|
| SQLite (single-node/dev/air-gap) | `dr backup` (VACUUM INTO) by cron | = cron interval (e.g. 15 min–6 h) | < 15 min (small estate) | online snapshot, no downtime (WAL allows a concurrent reader) |
| Postgres (scale): logical | `pg-dump.sh` by cron | = cron interval (e.g. 1–6 h) | < 30 min | consistent dump; version-tolerant restore |
| Postgres (scale): PITR | `pg_basebackup` + WAL archiving | ≈ seconds (`archive_timeout` + lag) | < 30 min | near-zero RPO; companion bundle `--pitr-ref`; recovery to a chosen instant measured on 15, 16, 17 and 18 (§9) |

**RPO** in a disaster = (instant of the disaster − `created_at` of the last good bundle;
manifest field, visible with `dr inspect`). **RTO** = restore snapshot + verify
+ boot. `dr drill` measures SQLite RTO on a synthetic ledger and, given
`--scratch-dsn`, the PostgreSQL RTO of the logical tier too (tables below). It
does not measure RPO, and its PostgreSQL figure starts once the empty target
database exists. The PITR tier's RTO is the base-restore time plus WAL replay
plus `dr restore` of the companion; §9 gives what one run of each measured.
Record a measured RTO with its event count and host. Do not replace a target
above with an unmeasured figure.

**Measured RTO (SQLite, `task dr:drill` on the reference build container, 2026-07-09).**
The restore is verify-bound, the full ledger re-verification is a per-event Ed25519
check plus the tip-continuity comparison, so RTO scales with the event count on top
of a fixed engine-boot cost:

| Ledger events restored | Measured RTO (restore + boot + verify) |
|---|---|
| 500 | ≈ 0.15 s |
| 2 000 | ≈ 0.24 s |
| 5 000 | ≈ 0.44 s |

**Re-measured 2026-07-15** (SQLite, `go run ./cmd/olivares dr drill --events N`, same reference build
container, go 1.26.4, 16 vCPU), extended to a larger tier: the curve is ~linear in the event count on top of
a fixed boot cost, confirming the restore is verify-bound:

| Ledger events restored | Measured RTO (restore + boot + verify) |
|---|---|
| 500 | 123 ms |
| 2 000 | 211 ms |
| 5 000 | 388 ms |
| 10 000 | 663 ms |
| 20 000 | 1.257 s |

These are the real numbers a single drill printed on this container, not a target.
On production hardware with a larger estate the boot + per-event term dominate; re-run
`task dr:drill` on YOUR host and record the number your procurement pack cites.

**Measured RTO (PostgreSQL, `olivares dr drill --events N --scratch-dsn …`, 2026-10-25).**
The same synthetic-ledger round trip on a throwaway PostgreSQL database of each supported
major: seed, `pg_dump`, drop the source, provision an empty target as `olivares db init`
does, then `pg_restore` as the owner role, close the restored authority, boot and re-verify
the whole ledger. The clock starts once the empty target exists. One run per cell, on a
16-CPU shared build host (Go 1.26.10), loopback servers with default durability, the
engine's schema of 2556 relations. "Restored" is the ledger events the drill counted
(the seeded N plus 4 events the engine recorded itself).

| `--events` (restored) | PostgreSQL 15.19 | 16.15 | 17.11 | 18.6 | SQLite, same runs |
|---|---|---|---|---|---|
| 500 (504) | 7.36 s | 7.22 s | 4.31 s | 5.00 s | 0.86 s to 2.42 s |
| 2 000 (2 004) | 7.38 s | 5.24 s | 4.08 s | 4.00 s | 0.92 s to 1.09 s |
| 5 000 (5 004) | 5.23 s | 5.91 s | 4.24 s | 4.54 s | 1.17 s to 1.34 s |

At these sizes the PostgreSQL figure is a fixed cost of a few seconds (restoring and booting
the schema), not a function of the event count, so it does not extrapolate: restore time on a
real estate grows with the size of the data `pg_restore` loads, and that was not measured. The
tier table above keeps its targets; this is what one drill printed.

## 5.5 Retention (GFS)

`--retain-days N` is a flat age cut. For a professional retention curve use
**Grandfather-Father-Son** on the backup: `--gfs-daily 7 --gfs-weekly 4 --gfs-monthly
12 --gfs-yearly 3 [--gfs-keep-last 3]` keeps the newest bundle of each of the last 7
days, 4 ISO weeks, 12 months and 3 years, plus an absolute floor of the 3 newest. When
any `--gfs-*` tier is set it supersedes `--retain-days` and prunes **both** the local
directory **and** the offsite mirror in the same run. The policy is a pure, tested
function (`core/dr/retention.go`), so the local and offsite decisions are identical.
With `--offsite-immutable` the backup prunes only the local directory; the offsite
mirror is pruned by `olivares dr prune --offsite` with its own credential (below).

**Retention stops while a sealer key is lost.** When the new bundle does not carry
`secret-store.key`, `totp-seed.key`, `sso-secret.key` or `eventing-secret.key` because
the file holds no whole key, or is missing, an earlier bundle may hold the only copy
of that key. The backup is made and copied offsite, and no earlier bundle is deleted,
neither by `dr backup` nor by the server's own schedule, here or offsite. `dr backup`
counts a missing file once a start has recorded it as lost, or when an earlier bundle
in the folder of `--out` carries the key. With neither, the key may come from a variable
that only the server has, and retention runs, here and offsite. If the server now reads
the key from its variable, set that variable for `dr backup` too, and retention runs
again. The server's schedule also deletes
nothing while the server cannot use the key of its secret store (its file is readable
by others, for example), since its bundles then lack every data tree. The command says
so and lists the tiers in `retention.skipped`; the server's log says `retention
skipped`. `olivares dr prune --offsite` reads only the mirror and cannot know this:
stop it too. Retention runs again with the first backup after the key is back or was
started over (`olivares doctor` says which key and how), so watch the free space until
then. An erased person's data can stay in those bundles longer than the term below (§7).

---

## 6. Backup (procedure)

### SQLite (direct CLI)
```sh
printf 'a strong DR passphrase' > /run/secrets/dr-pass     # KEK; outside the repo/image
olivares dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /backups/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-pass
```
Safe to run with `serve` up (VACUUM INTO is a concurrent reader; it does not
open the live engine).
Olivares AI Community can also back up an existing Olivares AI Business SQLite installation offline.
Backup reads the snapshot and existing audit keys without migrating its module
schema, creating signing keys, or starting configured connectors.

### With offsite replication + GFS retention (recommended)
```sh
olivares dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /backups/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file /run/secrets/dr-pass \
  --offsite-endpoint https://<acct>.r2.cloudflarestorage.com \
  --offsite-bucket olivares-dr --offsite-region auto --offsite-prefix prod \
  --offsite-access-key-id-file /run/secrets/r2-akid \
  --offsite-secret-access-key-file /run/secrets/r2-secret \
  --gfs-daily 7 --gfs-weekly 4 --gfs-monthly 12 --gfs-keep-last 3
```
The bundle is written locally, streamed off-box (the "1" of 3-2-1), and both copies
are pruned to the GFS curve. Omit `--offsite-endpoint` for AWS S3 (derived from the
region); the `AWS_ACCESS_KEY_ID`/`AWS_SECRET_ACCESS_KEY` env are honored as a
fallback to the `*-file` flags.

### Immutable offsite copy (Object Lock)

With the command above, the credential that writes the backups can also delete them,
and so can anyone who steals it from this host. For one copy that ransomware cannot
delete, use a bucket created with S3 Object Lock and split the credentials:

- **Writer** (on this host): `dr backup … --offsite-immutable` with a GFS period tier.
  It checks that the bucket has Object Lock, puts each bundle in COMPLIANCE mode until
  now + the finest `--gfs-*` period (7 days for `--gfs-daily 7`), and never sends a
  DELETE. Grant it `s3:PutObject`, `s3:PutObjectRetention`, `s3:GetObject`,
  `s3:ListBucket` and `s3:GetBucketObjectLockConfiguration`, and **not**
  `s3:DeleteObject`.
- **Pruner** (elsewhere, its own credential): `olivares dr prune --offsite` with the
  same `--gfs-*` flags deletes the bundles the policy expires and extends the
  COMPLIANCE lock of the ones it keeps to their GFS span (a monthly keeper stays
  locked for the months the policy keeps it). A bucket lifecycle rule can replace it.
- **Checks**: `olivares dr ls --offsite` warns when the bucket has no Object Lock or
  defaults to GOVERNANCE retention, and `--max-age 26h` exits 7 when the newest
  offsite bundle is older than that (the missing-backup alert for a scheduler).

On a versioned Object Lock bucket the pruner's DELETE adds a delete marker; the locked
version stays until its retention ends, and a lifecycle rule for noncurrent versions
removes it after that. Cloudflare R2 documents its own bucket locks rather than the
S3 Object Lock API, so it is not qualified for this mode.

### Tested offsite targets

The [recorded qualification table](DR-OFFSITE-TARGETS.md) is generated by the same
runner as the nightly. Its dates identify that recorded run.

The [offsite nightly workflow](../.github/workflows/dr-offsite-nightly.yml) runs
against disposable MinIO and SeaweedFS containers. Open its latest run and read
the **Tested offsite targets** table in the job summary or download the
`offsite-targets` artifact (kept for one day; the job summary stays with the run). The script generates that table from the test results;
each passing row includes the target version, image ID and UTC pass date. The
header identifies the source commit. A failed or skipped test cannot produce a
passing row. Check the run's
result and date before using an older report.

The check creates an authenticated bucket, backs up a real SQLite estate to it,
prunes an older offsite bundle with GFS, lists and downloads the surviving bundle,
compares its bytes, removes the source and original local bundles, and restores
and verifies the downloaded ledger.
It also cuts a TCP upload after 64 KiB and checks that a new object is absent and
an existing complete object survives an interrupted overwrite.
On MinIO it also creates an Object Lock bucket and a write-only credential (an STS
session policy without delete), backs up twice with `--offsite-immutable`, checks that
a DELETE with that credential is refused by the bucket (HTTP 403), prunes with the
separate credential, fires the `dr ls --offsite --max-age` missing-backup alert, and
checks the warning and refusal for a bucket without Object Lock.

MinIO is a pinned, archived implementation used for compatibility testing. Its
[upstream repository](https://github.com/minio/minio) is archived; this result
does not recommend it for a new deployment. The test builds its pinned source
archive. SeaweedFS uses a pinned
image. Neither target requires a cloud account. Cloud services are not qualified
by this check.

To reproduce the same check on a disposable Docker host with curl and Go:

```sh
bash scripts/dr-offsite-targets.sh offsite-targets.md
```

The script generates temporary credentials, passes them through private files,
checks captured client and server logs before printing output, and removes its
containers, temporary files and newly pulled images. The nightly opens or updates
one tracking issue on failure. Scheduled runs require `CI_NIGHTLIES=true`; a manual
dispatch also runs the check.

### Postgres (logical) and PITR
Logical backup requires both DSNs: `OLIVARES_DSN` is the NOBYPASSRLS application
role used to boot the engine, while `OLIVARES_ADMIN_DSN` is the dedicated,
NOSUPERUSER BYPASSRLS + read-only role used by `pg_dump` and the cross-tenant
manifest inventory. Without the latter, FORCE RLS makes the dump fail or makes the
tenant inventory incomplete. See `deploy/postgres/README.md` and
`deploy/postgres/backup/{pg-dump.sh,pitr-setup.md}`.

**In the owner/app split, add a third: `OLIVARES_OWNER_DSN` (`--owner-dsn`).**
`dr backup` boots the engine to build the chain-tip manifest, and that boot runs
the schema's DDL preflight. In the split posture the application role is denied
`CREATE` on the engine schema **by design** (`deploy/postgres/01-app-role.sql`,
`olivares db init --owner-role`), so the boot cannot run as it: measured on
PostgreSQL 16.15, the backup fails with `SQLSTATE 42501`. With `--owner-dsn` the
DDL runs as the owner while runtime traffic stays on the app role. Leave it unset
in the **single-role** posture, where the app role owns the schema and is its own
DDL connection. Both roles must be NOSUPERUSER NOBYPASSRLS; check them first with
`olivares db check --dsn … --owner-dsn … --strict`.

**The `--admin-dsn` role must be able to `SELECT` EVERY relation the engine
creates: all of them, not most.** `pg_dump` opens its snapshot by locking the whole
schema in ONE `LOCK TABLE … IN ACCESS SHARE MODE` statement, so a single unreadable
relation does not shrink the dump, it aborts it:

    pg_dump: error: query failed: ERROR:  permission denied for table <relation>
    pg_dump: detail: Query was: LOCK TABLE public.<every relation> IN ACCESS SHARE MODE

`olivares db init --admin-role …` and `deploy/postgres/01-app-role.sql` establish that
read for present and future relations (`GRANT SELECT ON ALL TABLES IN SCHEMA public`
plus `ALTER DEFAULT PRIVILEGES … GRANT SELECT ON TABLES`), and every engine migration
leaves it in place. If a database was provisioned by hand, or its admin role was added
after the schema existed, re-run the pair before the first backup: the grant is
read-only and never gives the backup role a write:

    GRANT SELECT ON ALL TABLES IN SCHEMA public TO <admin>;
    ALTER DEFAULT PRIVILEGES FOR ROLE <owner> IN SCHEMA public GRANT SELECT ON TABLES TO <admin>;

### Kubernetes / Compose
- Helm: `--set backup.enabled=true --set backup.kekSecret=dr-kek` (CronJob; PG with
  a postgres-client initContainer for `pg_dump`; Postgres also requires
  `--set postgres.adminDsnKey=admin-dsn`, and in the owner/app split
  `--set postgres.ownerDsnKey=owner-dsn`). See Olivares AI Business chart documentation.
- Compose: `docker-compose.backup.yml`, profile `backup`. See `deploy/compose/README.md`.

The backup **aborts** if some tenant chain does not verify at the moment of the backup
(a corrupt ledger is not captured as if it were a good restore point); use
`--allow-unverified` only knowingly.

---

## 7. Restore (procedure) + continuity verification

Stop the engine first (`sudo systemctl stop olivares` on a package install or Olivares AI
Server, the container otherwise) and start it once the restore is verified. A restore
refuses, and changes nothing, while an engine answers at the address `serve` recorded in
the data dir (`console.json`, the check `keys rotate-store` makes): it would replace the
files of an engine that keeps them open.

Run it as root or as the account that owns the data dir. Run by root, every entry it
writes there (and a SQLite `--dsn` store outside it, with its `-wal`/`-shm`) is given to
the owner and group of the data dir, the account the unit runs as, with the modes the
engine writes; what root owned there before (the package's `install-manifest.json`) keeps
its owner. Data subtrees restored into the data dir give that account what the source's
engine owned (the ids of the subtree's own top directory), since numeric ids differ
between machines; every other recorded owner, and every registered folder's, is restored
as recorded. Any other account is refused before anything changes, with both commands.

A package install starts a new, empty server at once, so a restore on it replaces an
estate: it takes `--force`, `--operator` and `--reason`
([Back up and restore](../docs-site/src/content/docs/how-to/backup-and-restore.md)).

```sh
# Package install (RPM/DEB or Olivares AI Server, replacing the initial empty estate):
sudo systemctl stop olivares
sudo olivares dr restore \
  --in /var/backups/olivares/<backup>.drbundle \
  --data-dir /var/lib/olivares \
  --engine sqlite \
  --passphrase-file /etc/olivares/dr.passphrase \
  --force \
  --operator "<your name>" \
  --reason "<why you are restoring>"
sudo systemctl start olivares

# Restore into a FRESH data dir (the empty-target path):
olivares dr restore --in /backups/olivares-dr-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine sqlite \
  --passphrase-file /run/secrets/dr-pass
# (offsite: olivares dr pull --name <bundle> --out /tmp/b.drbundle --offsite-bucket … first)
# (Postgres: add --dsn=… to the EMPTY target; use deploy/postgres/backup/pg-restore.sh)
# (Postgres owner/app split: ALSO add --owner-dsn=… — it is the pg_restore target
#  AND the boot's DDL connection; without it the restore cannot create anything)
```

`dr restore` does, in order:
0. **Refuses a wrong or incoherent connection BEFORE anything is written.** On
   Postgres it opens **one probe per supplied pool (one pinned connection, one
   transaction**) and checks the facts the *server* reports on that session, not
   the DSN text, so a service alias or a connection pooler in front of one estate
   is read as the estate behind it. It refuses when:

   - the `--dsn` or `--owner-dsn` role is a superuser or `BYPASSRLS` (FORCE RLS
     would be inert), or the `--admin-dsn` role is a superuser or is **not**
     `BYPASSRLS`;
   - a required role is unreachable;
   - the DDL role (`--owner-dsn`, else `--dsn`) lacks `CREATE` on the engine
     schema;
   - a pool that must **write** cannot: its session is read-only, or its server is
     in recovery. That is not the same question as the grant: a session under
     `default_transaction_read_only`, and every session on a hot standby, holds
     `CREATE` in the catalog and still cannot execute one. The pools that must
     write are the **DDL** pool always, **and on a restore the application pool
     too**, because after the data lands the engine seals the restore declaration
     into the restored ledger through it. A **backup** is not restricted for that
     write, and `--admin-dsn` is never required to be writable: the cross-tenant
     reader is read-only by design;
   - the pools reached **different clusters**, compared by
     `pg_control_system().system_identifier`: PostgreSQL's own cluster identity,
     not the database name and not the postmaster's start time. An unrelated
     cluster that merely serves a same-named database is refused here;
   - **any pool is not on the same live server as the DDL pool.** This is proved,
     not inferred: the DDL connection takes a random advisory key and holds it
     while each other pool tries to take the same one. Advisory locks are
     cluster-scoped, so a pool that *acquires* it has proved it is a different
     server. It is the same challenge the engine runs at Open, asked earlier,
     and it is the only check that catches a **physical replica**, which reports
     its primary's cluster identifier and the same database name;
   - that identifier could **not be read**: an unverifiable identity is refused,
     never assumed to match. The refusal names the minimum grant
     (`GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO <role>`, metadata
     only) and the command never grants anything itself.

   The refusal names every problem at once and leaves the **target database and the
   data dir unchanged**, no signing key installed, no `pg_restore` run. The
   privilege half is the same verdict `olivares db check` prints and the boot guard
   enforces, asked one step earlier: the guard itself used to run *after*
   `pg_restore`, so a superuser `--dsn` wrote the whole estate before being refused.

   > **What this gate binds, and what it does not.** Each verdict is true of one
   > real session, which is then closed; `pg_restore` and the boot connect again.
   > It is therefore a sound gate on those later writes **only where every backend
   > reachable by a given DSN is uniform** in role authority, cluster identity,
   > database and writability: a direct route, or a pooler in front of one estate.
   > Behind a balancer free to answer a later dial with a different backend, this
   > catches static misconfiguration and nothing more. Binding the check to the
   > session that performs the first write is a different design and is not
   > implemented.

**Every DR pool must be on ONE LIVE SERVER, including `--admin-dsn`.** Reading
through a physical replica is **not supported**, and the pre-flight now refuses it
up front instead of letting a restore write and then failing at boot. The engine has
always required this: its directory activation runs the same advisory-key challenge
at Open and refuses with `directory activation admin DSN does not address the owner
database: … challenge_acquired=true`, with the database names *agreeing*. Supporting
a replica reader would need an authoritative snapshot/LSN contract for what the
tenant inventory it enumerates is a snapshot **of**, and how stale it may be; that
does not exist yet. Point every DSN at the same server.
1. **Extracts** regular entries into scratch, refusing absolute, non-canonical and
   traversing paths; no live path is touched.
2. **Refuses** an export from a **newer engine** before deriving keys or writing restore
   state, and names the minimum engine to install.
3. **Derives** the KEK, authenticates the complete manifest and checks every declared
   payload's path, size and digest. A separately authenticated bundle without the keyed manifest
   signature requires the explicit `--allow-legacy-unsigned` exception.
4. **Decrypts** the signing and sealer keys with the KEK and installs them 0600 in the
   data-dir (fail-closed on overwrite unless `--force`).
5. **Restores** the store snapshot (SQLite: copies the file; Postgres: `pg_restore`
   **into the `--owner-dsn` role when one is configured**, else `--dsn` (never
   `--admin-dsn`; PITR: skips) the store was recovered out-of-band by WAL replay).
   `pg_restore` is a separate process that connects again, so it is the same
   resolved **DSN** the pre-flight judged, not the same session: see the
   precondition under step 0.
   Restoring as the owner is also what makes the restored tables owner-owned, which
   is what reproduces the source estate's append-only ACL posture rather than a
   different one.
6. **Boots** the engine and runs `RestoreVerify`: for each tenant in the manifest,
   chain (`Verify`) + per-event signatures (`VerifyEvents` against the restored key)
   + checkpoints + **tip == manifest** + **key fingerprint == manifest**. **Exits with
   a non-zero code if the restore is NOT continuity-safe** (do not resume writes).
7. **Applies again the erasures the backup predates.** Every completed right-to-erasure
   leaves a tombstone in `<data-dir>/erasure-tombstones.jsonl`, sealed under
   `<data-dir>/erasure-tombstone.key`. Neither file is in a bundle, so no restore
   replaces them. For each tombstone whose erasure the restored store does not hold
   applied (no erasure receipt and no `compliance.erasure.replay` event), the restore
   runs the erasure targets, the account leg and the crypto-shred again, appends
   `compliance.erasure.replay` to the tenant chain and prints
   `erasure replay: <n> reapplied, <m> already in the backup`. That event is the
   store's record of the replay: a later restore of a backup taken after it counts the
   erasure as already in the backup, so a person who came back under the same email
   is not erased again. A tombstone of a tenant the restored store does not hold has
   nothing to erase: the line adds `, <k> of a tenant the backup does not hold`. With
   no tombstone file in the data dir the restore prints
   `erasure replay: no erasure tombstones in <data-dir>`. A tombstone file without its
   key stops the replay with an error that names the key file; the restore does not
   mint a new key. The provider leg is not
   repeated: the provider's copy is not in the backup. A legal hold in the restored
   store stops that erasure, as it stops a live one: the restore exits non-zero and
   names it. On SQLite the restore then writes the database file again, so that what
   the erasures deleted is not readable in its free space. Before it replaces the
   store the restore leaves `<data-dir>/erasure-replay.pending`; while that file
   exists, `olivares serve` runs the same replay before it serves and does not start if
   the replay fails. The marker also stays when only that last step, the database file,
   could not finish: the restore says so and succeeds, and the next start tries it
   again. Remove the file only to accept a hold's outcome on purpose.

**Beyond use until it expires.** A backup keeps a person erased after it was taken
until its retention removes it: the longest of `--retain-days` and the GFS policy
(§5.5) on every tier is the term after which no backup holds the person. Until then
step 7 keeps that data beyond use: no restore serves it. Declare that term in your
records of processing and in the reply to the data subject. To restore on another
host, copy `erasure-tombstones.jsonl` and `erasure-tombstone.key` into the target
data dir before `dr restore`; keep a copy of both apart from the backups. They hold
no identifier in clear, only ids, data classes, instants and the sealed subject.
The tombstone is the last write of the erasure's shred transaction. If that
transaction's commit fails after the write, the tombstone stays, and the next restore
completes the approved erasure that did not complete live.

**With a retired audit signing key.** When the ledger of the backup retired the key that
the backup restores with, a restore into an empty target signs nothing: it leaves step 7
to the next start, which signs with the current key (section D of
[`key-rotation.md`](../deploy/runbooks/key-rotation.md)).

### Restoring OVER a live data dir: `--in-place` (staged, atomic, self-preserving)
When you cannot take the data dir empty first (recovering a corrupted node), stop the
engine and add `--in-place` (SQLite). It refuses, like every restore, while an engine
answers for the data dir: the engine would keep writing the store it moves aside, and
leave its `-wal` beside the restored one.
```sh
olivares dr restore --in /backups/olivares-dr-<ts>.drbundle \
  --data-dir /var/lib/olivares --engine sqlite \
  --passphrase-file /run/secrets/dr-pass --in-place \
  --operator "daniel.brooks@larkspur.example" --reason "INC-42 ransomware recovery"
```
It **stages** the restored keys + store in the command's scratch folder, **boots and
re-verifies that staged ledger BEFORE touching production**, and only on a green verify
copies them into the data dir and **promotes**: it first moves the current store/keys aside
as `*.pre-restore-<ts>` (an automatic pre-restore backup) and then renames the staged files
into place atomically, rolling back on any promotion error. **A failed verify
leaves the live data dir completely untouched**: the destructive operation is
transactional. Remove the `*.pre-restore-<ts>` files once you are satisfied.

### Appliance backup defaults

On the appliance, the engine creates a private, random 32-byte recovery secret
at `/var/lib/olivares/dr-recovery.key` on the data volume. The existing passphrase
cipher derives the bundle KEK from this base64-encoded secret. The recovery file
is never included in the backup. Save it separately from the appliance and its
backup target; initial administrator setup requires confirmation of that copy.
An explicitly configured `OLIVARES_DR_PASSPHRASE_FILE` takes precedence.

The first boot seeds the existing schedule: daily at 02:00 UTC, 30 days of local
retention, a 24-hour recovery point target, and a weekly scratch-restore test on
Sunday at 03:00 UTC. Saved administrator choices survive restart. An existing
schedule or backups never cause a lost recovery key to be silently replaced.

Every other installation (packages, container, binary) creates the same
recovery file in its data directory at its first start unless
`OLIVARES_DR_PASSPHRASE_FILE` is set, and stores the same schedule at its first
scheduled check (within a minute), when no schedule is stored. Only the active
node stores it, from its own `backups/`. Its setup asks for no confirmation:
`olivares dr status` reports that the backups are on the data disk until an
offsite target or a managed backup disk is set. Earlier bundles made with an
operator passphrase keep that passphrase, and none is pruned: when the active
node's `backups/` already holds a bundle, or cannot be read, the stored schedule
keeps every bundle (retention 0) until an administrator sets one. On an
active-passive pair, the node that is active when the schedule is first stored
decides for both: if the other node holds earlier bundles, set the retention
before it becomes active, or copy them off first. The bundles share free space with the live data, so watch that disk on a
large install. A stored schedule, including one emptied on purpose, is never
replaced on upgrade.

Backups → Schedule edits `verify_cron`, `rpo_hours` and the offsite destination.
An empty verification cron disables only verification; an empty offsite bucket
disables only replication. Old clients that omit these settings preserve them.
Store the offsite credentials as a global secret with JSON fields `access_key_id`,
`secret_access_key`, and optional `session_token`, then enter its `store:<name>`
reference. Only the reference is saved in the schedule. Custom endpoints require
HTTPS without embedded credentials. With no endpoint, the region takes letters, digits and
hyphens only, since it then names the host; under a custom endpoint it only signs the requests.
A schedule saved before this rule with another region keeps copying, but the next save that
sends the offsite settings (every console Save) gets 400 until the region is corrected.
Registering an offsite target, changing its endpoint, region, prefix, bucket or credential
reference (a rotation that keeps the bucket included), or removing it
asks for the administrative step-up, whatever the GFS counts, and is recorded in the system
ledger (see "Deleting and downloading a backup from the console" below). Offsite GFS uses the existing daily, weekly,
monthly, yearly and minimum-copy policy. Replication or pruning errors are shown
as a failed scheduled run; a successfully written local bundle is retained.

Each scheduled copy also reads the bucket's Object Lock configuration and reports
it as `offsite_lock` (`compliance`, `governance`, `no_default`, `none` or
`unknown`). The engine's uploads carry no lock headers of their own, so only a
bucket with a default COMPLIANCE retention protects them from a stolen server
credential; for any other value the Backups page shows a warning. For the
immutable copy, give the schedule a credential without `s3:DeleteObject`, set the
offsite GFS counts to 0 and run `olivares dr prune --offsite` with its own
credential elsewhere (see "Immutable offsite copy" above). If the GFS counts stay
set, the bucket refuses the engine's DELETE, the run fails, and the refusal is
recorded in the system audit ledger as `dr.offsite.delete_failed`.

Weekly verification authenticates and restores the last scheduled bundle in a
throwaway SQLite store, checks ledger continuity, and removes that store. Manual
backups may use different passphrases and are not selected for this unattended
test. Verification runs independently of the backup toggle and records its result
in the system audit ledger (`dr.verify.completed` or `dr.verify.failed`) and in
schedule history. A corrupt bundle fails visibly. When a test comes due before the
first scheduled backup was due (a server installed on a Sunday between 02:00 and
03:00 UTC), there is nothing to test yet: no result is recorded, `olivares dr
status` and the Backups page say so, and the test runs after that backup. With a
backup that was due and left no bundle, or with scheduled backups off, the test
fails. A bundle whose backup found
content of the data directory no version of the server declares restores its
ledger but is not the whole server: the test ends as `failed` with
`last_verify_failure_reason: "unknown_content"`, as `dr verify` of it exits 7,
and names each path (`last_verify_unknown_content`). The Backups page reports the
last backup, age against the recovery point target, verification result and target
free space (Linux; unavailable readings are explicit). Bundle contents still follow
the inventory described earlier in this runbook.

A scheduled backup or restore test that a stop of the server cuts short ends as
`failed` with `last_run_failure_reason: "interrupted"` (or
`last_verify_failure_reason`). A server that is killed records nothing at that
moment: the run stays `running` until the server, or the node that takes over,
starts, and is then recorded the same way. Either way it runs again once, within
a few minutes of the start; a second try that is cut short too waits for its
scheduled time. With several nodes on one PostgreSQL database a node that loses
the leadership cancels its run, and the new leader waits before it starts one, so
two nodes never run the same backup. The store inside a scheduled bundle was
copied while that backup ran, so a restored server starts with it recorded as
`interrupted` and makes a new backup.

### One folder's files, beside the ones that are there

A person who deleted a file gets it back without a restore of the server. `dr restore-folder`
puts what a backup holds of one registered folder into a new subfolder of that folder,
`restored-<YYYYMMDD>` unless `--to` names another. It changes no file that is there, no other
folder and no database:

```sh
olivares dr restore-folder --in olivares-2026-07-14.drbundle --folder <folder-ref>
```

- With an engine running, the engine makes the copy from its own backups (`--in` names one) and
  opens it with the passphrase of its backup schedule, or with `--passphrase-file`. The folder's
  owner, an administrator of the organization for a shared folder of no department, and a
  superadministrator may ask; to who may not see the folder, it does not exist. The API is
  `GET /v1/m/sessions/workspaces/{ref}/backups` and `POST /v1/m/sessions/workspaces/{ref}/restore`.
- With the engine stopped, the command makes the copy itself from any bundle and needs the
  passphrase or the key file, as `dr restore` does.
- Symbolic links are left out and named; a superadministrator who restores another person's own
  folder gets their count alone. The whole bundle is verified first, and the restore is
  recorded in the audit ledger before a file is written: the backup, the folder and who asked.

`dr restore --folder` is the other act: it replaces the whole folder with its backup. It refuses,
and changes nothing, when a symbolic link of that folder leads out of it, as the absolute links of
a Python virtual environment do. Bring its files back with `dr restore-folder`, or every folder
with its links with `dr restore --files-root`.

### SQLite restore from the console

Create a backup, download it, then upload it under Backups → Restore and apply
it with its passphrase. The backup manifest records the exact snapshot's ledger
tips, so ordinary traffic during backup does not invalidate the bundle.

Restore authenticates and verifies the bundle in scratch before changing the
live installation, with the keys of the bundle and, for the two that no bundle carries,
with this server's: the key service that signs its checkpoints (`OLIVARES_LEDGER_SIGNER`,
Olivares AI Business) and an audit key the operator holds
(`OLIVARES_AUDIT_SIGNING_KEY_FILE`). A server without the same key refuses the bundle. When
the key service does not answer, the restore says that the checkpoints were not verified, not
that they failed: run it again when the service answers. A backup is still taken then; its
notes and its manifest (`verify_reason`: `checkpoints:checkpoint-key-unavailable`) name the
ledgers it could not verify. The scheduled restore test follows the same rules. The console's scratch folder is made in the backup directory, or in
the folder `TMPDIR` names in the engine's service environment, never in a `/tmp` held in
memory. It needs about the bundle's size plus the store's size free there; without that
room the restore stops before it writes anything and says how much to free. The engine
names its working folders there `olivares-dr-*` and, when it starts, removes those a crash
left; folders named `manifest-*`, `host-trees-*` or `dr-restore-*` that an engine before
1.0.4<!-- release-fixed --> left in the backup directory are not removed and can be deleted by hand when no backup
or restore is running. Before promotion it stops the live SQLite store and drains
its connections. The authorized job stream then reports `completed` with phase
`restart_required`. Restart the engine to reload the restored signing keys and
module state; readiness and store requests return `503 restore_restart_required`
until that restart. `/livez` and `/healthz` stay healthy so a supervisor cannot
interrupt promotion or custody recovery with an automatic restart.
This also prevents background writers from signing the restored ledger with
keys from the previous installation. The administrator who applied or approved
the restore may reconnect to that job's progress using the same credential for
ten minutes, or until restart. This is a read-only continuation receipt for that
job, not fresh authentication; the stopped store cannot recheck credential
expiry or revocation. It permits no other API access or writes.

The restart applies again the erasures the backup predates before it serves
(step 7 of the procedure above).

The SQLite console restore stages
all decrypted keys on the destination filesystem and checks their destination
paths before stopping the store. An invalid key path leaves the live store and
keys unchanged and available.

Before promotion it preserves a self-contained SQLite snapshot (including
committed WAL data) and each replaced key as `*.pre-restore-<job-id>` in the data
directory. Key copies have mode `0600`. The job's `notes`, shown in its progress
view, name that location and use the CLI's custody report: a legacy bundle or an
environment override that cannot prove the source's sealer custody names the
missing or mismatched keys. Follow that report before restarting; restored
provider credentials, TOTP, SSO and eventing secrets need the source's keys.
Remove the preserved files only after confirming the restored installation.

If draining, preservation or database promotion fails, the signing keys are
unchanged, but the store stays stopped: restart before retrying. If a key
promotion fails after the database was restored, the console rolls back the
previous keys and database and reports whether that rollback succeeded.
After a successful rollback, restart before retrying. If rollback fails, **do
not restart**: keep the engine stopped and recover the previous database and
keys from the preserved files, or recover the complete database and every
custody key from the same bundle with an offline CLI restore. The failed job
names the rollback error and the preservation location; recovering only one
key can leave signing or encryption custody from different installations.

While a SQLite console restore runs, the data directory holds
`console-restore.pending`, the record of what the restore replaces. If the restore is
interrupted (a stop, a crash), the file stays, and the next start puts the previous
state back from it, removes it and then serves. A start that cannot finish that, for
example because the filesystem of a registered folder is not mounted, refuses to serve
and says what to repair: repair it and start the engine again. **Do not remove
`console-restore.pending`** while a registered folder is not back yet: files of this
server may still be in copies named `*.pre-restore-<job-id>`, and only that record has
them put back. If that disk is gone for good, the message says how to go on without it.
A command that opens the store before the server does the same, except one that root runs
over a data directory of another account: it stops, changes nothing and says to start the
server first (`sudo systemctl start olivares`).

### PostgreSQL restore from the console

Prepare a **separate, empty database** with `olivares db init`, including its
backup administrator role, and **without `--data-dir`**: with that flag the command
prepares a new server's database and, with a separate owner role, creates the engine's
tables in it, so a restore finds it occupied. In Backups → Restore, upload a logical PostgreSQL
bundle and enter the target application, optional owner, backup administrator,
and scratch-maintenance connection references. Every value must be a `file:` or
`env:` reference available to the serving engine; do not paste connection passwords.
The scratch-maintenance credential needs permission to create databases and roles.

PostgreSQL console restore always requires a second, distinct administrator account,
including when the SQLite restore policy is disarmed. The pending request shows
the references that will be used; approval supplies only the backup passphrase.
An occupied or unreadable target is refused before writing it. To intentionally
replace an occupied database, use `olivares dr restore --force --operator ...
--reason ...` on the host instead.

The restore authenticates a private copy of the uploaded bundle, restores and
verifies it in a disposable PostgreSQL database, then runs the existing logical
restore workflow against the approved empty target. That workflow uses
`pg_restore --single-transaction`, restores the authority contracts, and verifies
the recovered ledger. Scratch databases and roles are removed before target import.
Bundles containing isolated directory inventory still require the CLI route,
because the scratch verifier refuses their DBA-dependent reconciliation.

The serving database and its keys remain available and unchanged. Restored keys
and files go into a new `restored-postgres-*` recovery directory under the serving
data directory. The job ends `completed` / `restart_required` and names that directory.
Stop the engine, configure the target connections and recovered data directory,
and restart on them. A failed target import retains its recovery directory for
inspection; it never promotes keys into the serving installation.

**Registered folders land in the recovery directory too**, not at their registered
paths: each one is `<recovery directory>/folders/<tree id>`, and the job does not move
it. `olivares dr inspect --in <bundle>` lists the trees as JSON; those of kind `folder`
carry the `id` (the directory's name) and the registered `path`. With the engine stopped
and before starting it on the recovered data, copy each folder to its path, the ones under
the data directory's own `files/` included, for example:

```sh
install -d -o olivares -g olivares -m 0770 /srv/larkspur/platform-api
cp -a <recovery directory>/folders/<tree id>/. /srv/larkspur/platform-api/
```

`cp -a` adds to what is already at the path and replaces files of the same name, so look
at the path first when it is not empty. Measured on Debian 13 with PostgreSQL: the
recovery directory took the place of `/var/lib/olivares` (the serving one was kept under
another name), five folders were copied this way to empty paths, and the engine started
on the recovered data and database with their files readable.

Measured on PostgreSQL 16: an installed engine restored its console backup into
an empty `db init` target, rejected self-approval and an occupied retry, reported
`restart_required`, then restarted and accepted the restored administrator login.
The restored ledger passed the restore workflow's continuity verification.

### Deleting and downloading a backup from the console

- **Both need the administrative step-up** (the deployment's `admin_step_up` policy,
  `PUT /v1/auth/step-up-policy`). With `totp` or `passkey`, a session signed in with a
  password alone is asked for its second factor first. An API token never meets the
  step-up, so a token, including the `<data>/operator.token` the engine writes at every
  start, can neither download nor delete a backup: it gets `403 step_up_required`.
- **Each is recorded in the system ledger before it takes effect.** A download writes
  `dr.backup.downloaded` (bundle and size) before the first byte leaves; a delete writes
  `dr.backup.deleted` (bundle) before the file is removed. A delete whose record cannot
  be written leaves the bundle where it was.
- **So does a schedule change that lets a prune remove more, or moves the backups.** A
  `PUT /v1/console/dr/schedule` needs the same step-up when it turns `retain_days` on or
  shortens it, when it registers or changes `local_target`, whether `retain_days` is on or off
  (the backup disk is where the product's data goes, and the next scheduled run prunes
  whatever directory is the target), when it registers, changes or removes the offsite target
  (its endpoint, region, prefix, bucket or credential reference, a rotation that keeps the
  bucket included), whatever the GFS counts, since every scheduled run copies every bundle there, and
  when it shortens an offsite GFS count: a lower daily, weekly, monthly, yearly or keep-last
  count, a tier dropped to zero, or counts that prune where none did (all zero keeps every
  copy). A token gets `403 step_up_required`. A change of `retain_days` is recorded as
  `dr.schedule.retention_shortened` and the others as `dr.schedule.changed`, each with the old
  and new values (`local_target_from`/`local_target_to`, `offsite_from`/`offsite_to`). An offsite
  target change adds `offsite_endpoint_from`/`offsite_endpoint_to`,
  `offsite_region_from`/`offsite_region_to`, `offsite_prefix_from`/`offsite_prefix_to`, `offsite_bucket_from`/`offsite_bucket_to` and `offsite_credential_ref_changed`: only whether the
  credential reference changed, never the reference or the secret behind it. A PUT that omits
  `offsite`, as `olivares dr target` does, or sends it as `null`, keeps the target. A PUT that changes none of these, or
  lengthens retention, is not asked for more. A backup disk is prepared and mounted in Cockpit's Storage page at
  `/mnt/olivares-backups/<filesystem UUID>`; the console's DR settings (Backups › Schedule,
  **Backup disk**) then register it as `local_target`, and `olivares dr target <mountpoint>`
  does the same from a terminal. Both send the administrator's own session and keep retention
  and the restore gate as they are. Whether `retain_days` is on or off, a token or a session
  that has not met the step-up gets `403 step_up_required` and the schedule is unchanged; the console then
  asks for the step-up and resumes the save, which is recorded as `dr.schedule.changed` with
  the old and new disk.
- **A delete that did not finish is put back.** A delete moves the bundle aside as
  `.<id>.drbundle.deleting`, records the delete, then removes the file. If the engine stops
  before the file is gone, or the remove fails, the next start puts the bundle back under its
  name. The ledger may then already hold `dr.backup.deleted` for it; a second delete records
  again.
- **With the dual-control switch on, a delete is held as a restore is.** The first
  administrator's delete answers `202` with a `request_id`, is recorded as
  `dr.backup.delete_requested`, and the backup list shows it as `delete_requested_by`.
  The bundle goes only when a distinct administrator account deletes the same backup;
  the entry then names both accounts. The switch's one-hour disarm applies, and never
  frees the account that asked for it. Held requests are kept in memory: after a
  restart, ask again. Retention (`retain_days`) is not held, and it never deletes the
  newest bundle.

### Who is allowed to restore, and where that control does and does not reach

A console restore needs the **administrative step-up**, as deleting and downloading a backup
do: both the request (`POST /v1/console/dr/restore/{id}/apply`) and, under dual control, the
second account's approval (`.../approve`), since either one starts the restore. With `totp` or
`passkey`, a session signed in with a password alone is asked for its second factor first, and
the console offers it. An API token never meets the step-up, so a token, including
`<data>/operator.token`, cannot restore from the console: it gets `403 step_up_required`.
`olivares dr restore` on the host is outside this gate.

The console has a **dual-control restore** switch (Backups → Schedule): with it on, a
SQLite restore started **from the console** is held until a **second, distinct administrator**
approves it. Two things about it have to be stated plainly, because the product used to
imply otherwise:

- **Turning it off is not immediate.** The request is recorded, stays visible in the
  schedule as `dual_control_disarm_effective_at`, and takes effect **one hour later**;
  until then the gate still holds, and re-enabling cancels it. Otherwise one
  administrator could switch the control off and restore in the next request, which is
  not a two-person control at all. Strengthening is immediate; only weakening waits.
- **And waiting is not a way past it.** A delay on its own is a one-person control with
  patience, so the disarm **never takes effect for the administrator who requested it**
  (`dual_control_disarm_requested_by`). Once the hour passes the gate is off for the
  estate, **any other administrator restores unencumbered**, and it keeps holding
  against the person whose own request opened it, until someone **re-arms** the switch.
  That is what makes it a two-person control rather than a wait.
  - Requiring two people *to disarm* was considered and rejected: with the gate armed
    and the second administrator gone, the estate could then neither restore nor
    disarm: a permanent lockout in exactly the disaster the control exists for. The
    estate is never locked here, and a genuinely solo operator still has the host path
    below.
  - What it does not reach, said plainly: an administrator who can **create** another
    superadmin can always manufacture a second person. That is true of every dual
    control in this product; the difference is that minting an admin is a loud,
    recorded act, and flipping a boolean and waiting was not.
- **It does not reach this command.** `olivares dr restore` runs on the host and has no
  session and no principal. A PostgreSQL restore from the console always needs a second
  administrator, whatever this switch says (see "PostgreSQL restore from the console").

Because of that, a `dr restore` that would **REPLACE an existing estate** refuses unless
you declare who is doing it and why:

```sh
--operator "daniel.brooks@larkspur.example" --reason "INC-42 ransomware recovery"
```

A restore counts as replacing an estate when **any** of these holds:

| Signal | Engine |
|---|---|
| the target data dir already holds this estate's `*-signing.key` files | both |
| the SQLite store file already exists, or `--in-place` was passed | sqlite |
| the target **database** already holds relations of its own | postgres |
| the target database **could not be read**: an unreadable target is not an empty one | postgres |

The last two are why a Postgres restore no longer slips through: a Postgres estate lives
at the far end of a DSN, and under **external key custody (BYOK/CMEK) the data dir is
legitimately empty**, so a filesystem-only check called every live database a clean
target. Restoring into a genuinely **empty** database still needs neither flag.
`olivares db init` without `--data-dir` makes one; with `--data-dir` it can already hold the
engine's tables, and then the restore counts as replacing an estate.

`pg_restore` is also run **`--single-transaction`** now, so a Postgres restore that hits
anything already in the target fails **whole**: **none of the backup's objects or rows are
written**. Without it, a restore that exits non-zero could still have written part of the
backup into a live database: measured on PostgreSQL 16, rc 1 with the backup's rows
inserted into the pre-existing tables. The cost is that a restore which used to limp to a
partial success now fails outright, which is the intended trade: a DR restore that
"mostly worked" leaves a ledger that is neither the old estate nor the backup.

**Replacing an occupied Postgres target needs `--force` and `--admin-dsn`, on top of the two
flags.** Without `--force`, a restore over a database that already holds an estate is refused:
with the keys still in the data dir at the keys check, and with an empty data dir (custody
arriving in the bundle) by the `pg_restore` transaction failing whole. With `--operator`,
`--reason` **and** `--force`, the restore first takes a `pg_dump` of the database it is about to
replace, through `--admin-dsn` (the BYPASSRLS role, as for a backup), and leaves it in the data
dir as `database.pgcustom.pre-restore-<ts>` with mode 0600, beside the previous signing keys
(`--pg-dump` names the executable). Without `--admin-dsn` it refuses before touching anything.
Then `pg_restore` also drops each object the dump replaces (`--clean --if-exists`) and creates
the dump's in its place, still in one transaction: the estate is **replaced whole or not at
all**, and a failed replacement puts the previous keys back and KEEPS the safety copy, naming it
in the error (a client-side failure does not prove the server rolled back, so the copy is only
removed by you, once you have confirmed the database is unchanged). The act is
sealed in the restored ledger as above. Objects the backup does not contain are left alone; one
that blocks a drop fails the restore whole. Measured on PostgreSQL 15.19, 16.15, 17.11 and 18.6,
in the single-role and the owner/app posture: without the declaration, and declared without
`--force`, the live estate (an organization created after the backup) and the signing key are
byte-for-byte where they were; declared and forced, the post-backup organization is gone, the
backup's are back, a table the live estate had lost is recreated, the restored tables are owned
by the posture's DDL role, the safety copy is one non-empty 0600 file, and the ledger holds
exactly one `dr.restore.cli` event naming the declared operator and reason.

> **That one transaction needs a lock table large enough for it, and the default is not
> large enough.** Dropping and recreating every relation holds a lock for each. With the server's
> defaults (`max_locks_per_transaction = 64`, `max_connections = 100`) the replacement of a 1.0.0<!-- release-fixed -->
> estate (**2729 relations** in `public`) completed on 15, 16 and 17 and failed on 18; the 1.0.4<!-- release-fixed -->
> estate holds **2874 relations**, and its replacement fails on **15, 16, 17 and 18** with
> `out of shared memory … You might need to increase max_locks_per_transaction`: the restore
> failed whole, the estate and the keys were untouched, and the error names the setting, its file
> (`SHOW config_file`, run as a PostgreSQL superuser on the database server, finds it) and the restart. With
> `max_locks_per_transaction = 256` it completed on all four. Raise it (a server restart) before
> replacing an estate, on every supported major; a restore into an **empty** target does not need
> it. The count grows with the schema: re-read it with
> `SELECT count(*) FROM pg_class WHERE relnamespace = 'public'::regnamespace`.

> **"Single transaction" is not "the target is untouched", and the difference is
> measured.** A few PostgreSQL effects are not transactional and survive the rollback:
> **sequence advances** (`nextval`/`setval`) above all, and whatever a **pre-existing event
> trigger** does while the restore runs. An external contrast forced exactly that: an event
> trigger on the target bumped a live sequence, `pg_restore` exited 1, the dump's table was
> rolled back and **the sequence stayed advanced**. So the guarantee to rely on is the one
> stated above (no backup object, no backup row), and after any failed Postgres restore you
> should still check the target rather than assume it is pristine.

Both flags are sealed into the **restored estate's own audit ledger** (`dr.restore.cli`),
because that is the only ledger that survives the restore. The event also carries
`bundle_dual_control_restore`: the dual-control setting **as recorded in the bundle**,
which is *not* the setting of the estate being replaced: by the time the record can be
written, that estate is gone. It carries `preserved_as` too: every file the restore moved
aside, by the name it has on disk (`<name>.pre-restore-<ts>`), which the restore's output
lists as well. If the record cannot be written, the command **fails**: a
destructive restore outside the two-person gate must not end in silence. Outside
`--in-place` the previous store and keys are moved aside as `*.pre-restore-<ts>` first,
so a failure after that point is recoverable.

> **This is a declaration, not an authentication.** Nothing checks the name you type.
> The real boundary on this path is **who can reach the host filesystem and the KEK**:
> anyone holding both can destroy the estate without this command, so control host
> access accordingly. What the flags buy is that the control cannot be bypassed
> *without knowing*, and that the act is no longer silent. A restore into a **clean**
> target destroys nothing and needs neither flag.

**Independent confirmation in Olivares AI Business** (recommended after starting the service; Olivares AI Community restore already verifies the restored ledger internally):
```sh
# via API:
curl -s https://host:8443/v1/audit/verify -H "Authorization: Bearer $TOK" -H "X-Olivares-Tenant: $TENANT"
# or via CLI, with the OFF-BOX key pinned (attacker-resistant check, docs/SECURITY-HARDENING.md):
olivares audit verify --tenant $TENANT --pubkey <base64> [--pubkey-alg …]
```

---

## 8. DR drill (test the backup, do not just have it)

An untested backup is not a backup. Two drills, escalating in fidelity:

**a) Verify an EXISTING bundle** (SQLite: ledger continuity in a scratch directory; Postgres: ledger continuity in a throwaway database, or digest and key decryption only when no scratch server is given), no prod:
```sh
olivares dr verify --in /backups/olivares-dr-<ts>.drbundle --passphrase-file /run/secrets/dr-pass
# SQLite: restores + verifies the full chain in a disposable dir → "DR drill PASSED".

olivares dr verify --in /backups/olivares-pg-<ts>.drbundle --passphrase-file /run/secrets/dr-pass \
  --scratch-dsn file:/run/secrets/scratch.dsn
# Postgres: creates a throwaway database with its own owner, app and admin roles on the
#           server the maintenance DSN reaches (the authority `olivares db init` needs),
#           pg_restores the bundle into it, boots, verifies chain + per-event signatures +
#           checkpoints + tips there → "DR drill PASSED", then drops database and roles.
#           The reference must be file: or env: (a DBA credential never goes in argv).
# Postgres without --scratch-dsn: checks digest + that the keys decrypt, and prints that the
#           ledger was NOT restored. A bundle whose payload was altered under a valid digest
#           passes that check and fails the scratch restore.
```

SQLite verification reads the restored snapshot offline, including Olivares AI Business
snapshots verified by Olivares AI Community. It proves ledger continuity; `dr restore` and
`serve` still apply the destination edition's runtime admission checks.

`dr inspect` is metadata inspection only: it does not receive the KEK and therefore does
not authenticate the manifest. Use `dr verify`, not `inspect`, for an integrity decision.
For a separately authenticated older bundle, add `--allow-legacy-unsigned` deliberately;
the default is deny-closed.

**b) Round-trip drill with a measured RTO** (synthetic-ledger continuity only; not grants, key custody or later effects), no prod:
```sh
task dr:drill                 # or: olivares dr drill --events 1000
# Seeds an ephemeral signed+checkpointed ledger → backs it up → DESTROYS the estate →
# restores into a clean dir → re-verifies chain + per-event signatures + checkpoints +
# tips → prints "DR drill PASSED — restored N events" and "measured RTO: …". It uses a
# throwaway scratch dir (never a real data dir), so it is CI-safe (it runs in the
# nightly drills workflow). Exit ≠ 0 = incident.

olivares dr drill --events 1000 --scratch-dsn env:OLIVARES_SCRATCH_DSN
# The same round trip on PostgreSQL, next to the SQLite one: a throwaway source database is
# seeded, backed up with pg_dump, DROPPED; a second throwaway database is provisioned as
# `olivares db init` would and the bundle is restored into it. Prints "DR drill PASSED
# (postgres) — restored N ledger events" and "measured RTO (postgres: restore + boot +
# verify): …". The RTO starts once the empty target exists, so provisioning it is not in it.
# Both databases and their roles are removed, also when the drill fails. Without
# --scratch-dsn the drill prints "postgres: not measured" instead of staying silent.
```
Record the result and the measured RTO (§5). A failed drill is an incident.

**c) Restore test of a real bundle, with a signed report against your targets** (SQLite bundles; no prod, no network):
```sh
olivares dr drill --from /backups/olivares-dr-<ts>.drbundle --passphrase-file /run/secrets/dr-pass \
  --rto-target 30m --rpo-target 24h
# Restores the bundle into a throwaway directory, re-verifies chain + per-event signatures +
# checkpoints + tips, and prints one JSON report: the measured RTO (extract + authenticate +
# decrypt + restore + verify), the RPO the bundle gives at that instant (now − taken_at), both
# next to your targets, and the bundle's SHA-256. The restore starts no engine, no provider and
# no connector and opens no network connection ("network": "none"). Afterwards the report is sealed
# as one `dr.drill` event in the system tenant of the estate that ran it, followed by a signed
# checkpoint (the off-box signer when OLIVARES_LEDGER_SIGNER is set), so `audit verify` checks it
# with the rest of the ledger and the audit archive and the Business evidence bundle carry it.
# Exit 7: the bundle restored but a target was missed (the report is sealed all the same).
# Exit 1: the restore failed. --no-record is a dry run that seals nothing.
```
`--from` drills SQLite bundles. A PostgreSQL bundle is restored into a throwaway database by
`dr verify --scratch-dsn` (a). Schedule `drill --from` from cron once a quarter or oftener: CIS
Control 11 asks for a restore test every quarter, and the sealed events are the dated record.

The scheduled restore test of the server (`verify_cron`, §3) measures the same way: set
`rto_minutes` next to `rpo_hours` in **Backups > Schedule** (or `PUT /v1/console/dr/schedule`).
Each completed test records `rto_ms`, `rto_target_ms` and `rto_exceeded` in its `dr.verify.*`
ledger event and shows the measured time in the console. When it exceeds the target the console
shows the schedule as exceeded (`rto_exceeded`) and a high-severity `dr_rto_exceeded` finding goes
to each organization's notification routes.

---

## 9. Failure modes and how they are detected

| Failure (DR done wrong) | Detection |
|---|---|
| Restore the store **without the key** (or the engine mints a new one) | `VerifyEvents` → `event-sig-invalid` **and** key fingerprint ≠ manifest. `dr restore` exits ≠ 0. |
| Restore with a **wrong key** | same as above (double detection: signatures + fingerprint). |
| **Inconsistent snapshot** (head/tail mismatched, torn copy) | `Verify` → `tail-truncated`/`head-mismatch`. |
| **Incomplete restore** (old/partial bundle, exact mode) | restored tip ≠ manifest tip → hard failure (SQLite). |
| **Corrupt/tampered bundle** | manifest HMAC or any per-file path/size/SHA-256 differs → restore rejected before writes. |
| Export from a **newer engine** | version comparison refuses before writes and names the minimum engine to install. |
| **Tamper** of a row after restoring | `Verify` → `hash-mismatch` (the ledger stays tamper-evident after the restore). |
| **Wrong passphrase/KEK** | the AES-GCM tag fails → authenticated error, never a silently bad key. |

Everything above is covered by tests (`core/dr/*_test.go`,
`cmd/olivares/cmd_dr_test.go`).

### What is measured, on which major

Measured on PostgreSQL **15.19, 16.15, 17.11 and 18.6** (PGDG builds), each started by the
test itself on loopback with the server's own defaults unless stated, on a 16-CPU shared
build host, 2026-10-25. One run each; the timings are of a small estate (three tenants plus
the system tenant) and are what one run printed, not targets.

| Path | Test | What it asserted | Majors |
|---|---|---|---|
| PITR to an instant between two audit events | `TestDRPostgresPITRRestoresToAnInstantBetweenTwoAuditEvents` (`task dr:pitr`) | WAL archived by the server, `pg_basebackup`, `dr backup --pitr-ref`, two events with the instant read from the server's clock between them; recovery with `recovery_target_time` stopped before the second (the server logs where); `dr restore` of the companion verified the chain; the recovered chain ends at the first event itself, and the act is sealed in the recovered ledger | 15, 16, 17, 18 |
| Restore over an occupied target | `TestDRRestoreOverAnOccupiedPostgresTarget` | refused without the declaration; refused with it but without `--force` (keys on disk, and fresh data dir where the one transaction fails whole); `--force` alone refused; a live object that blocks a drop fails the replacement whole; declared and forced replaces the estate, recreates a table the live estate had lost, keeps the previous keys and a 0600 safety `pg_dump`, seals one `dr.restore.cli` event and leaves the tables owned by the posture's DDL role. `max_locks_per_transaction = 256` | 15, 16, 17, 18, both postures |
| Replacement with a lock table too small | `TestDRRestoreReplaceFailsWholeWhenTheLockTableIsTooSmall` | `max_locks_per_transaction = 10`: fails whole, names the setting, estate and keys untouched, the safety copy kept and named | 15, 16, 17, 18 |
| Replacement with the default lock table | `TestDRRestoreReplaceIsWholeOrNotAtAllOnTheDefaultLockTable` | 64 × 100: completed on 15, 16, 17 and failed whole on 18 at 1.0.0<!-- release-fixed --> (2729 relations); **fails whole on 15, 16, 17 and 18** at 1.0.4<!-- release-fixed --> (2874 relations; see §7) | 15, 16, 17, 18 |
| `dr verify --scratch-dsn` | `TestDRVerifyPostgresRestoresIntoAScratchDatabase` | good bundle verifies and nothing is left; a payload altered under a valid digest passes the digest-only check and fails the scratch restore on a broken chain; a failing restore leaves nothing; an inline credential is refused | 16 |
| `dr drill --scratch-dsn` | `TestDRDrillPostgresPublishesItsRTONextToSQLite` and the measurement below | prints the PostgreSQL RTO next to the SQLite one; restored events ≥ seeded; a failing restore fails the drill and leaves nothing | 16 in the suite; 15-18 in the measurement |
| Logical backup → restore round trip, both postures | `TestDRPostgresRoundTripAcrossBothPostures` | as before | 16 |

PITR timings of the run on the final head (WAL replay to the instant plus promote; then
`dr restore` of the companion, which boots the engine and re-verifies): 15.19 1.6 s and
2.2 s; 16.15 1.9 s and 2.5 s; 17.11 1.7 s and 2.1 s; 18.6 2.1 s and 2.6 s. Three earlier runs
of the same cell on the same shared host printed 1.5 s to 2.6 s for the replay (8.7 s once, on
18.6) and 1.6 s to 10.8 s for the companion restore, so read these as "seconds on a small estate
on a shared host", not as a figure per major.

### Limits
- **What is exercised against a live Postgres, and what is not.** The Postgres leg
  of `cmd/olivares` runs against a real server wherever
  `OLIVARES_TEST_POSTGRES_SUPERUSER_DSN` is set (`mainline-ci` provides one) and
  **skips** where it is not: a skipped leg is not a passing one. It provisions the
  owner/app/admin roles through the product's own `db init` path and drives
  `dr backup` → `dr restore` end to end in **both** the single-role and the
  owner/app split postures, plus the wrong-role and mismatched-target refusals.
  PITR WAL replay, restore over an occupied target and `--force` are exercised on
  servers the test starts itself, one per major (`task dr:pitr`, which fails and does
  not skip when a major's binaries are missing): see "What is measured, on which
  major" below. Offsite bucket results are in "Tested offsite targets" above.
  Multi-node/HA behavior is not covered. The manifest/verification logic is
  **engine-agnostic** and is additionally tested over SQLite.
- **The owner/app split was UNSUPPORTED for DR before `--owner-dsn` existed, not
  merely untested.** Measured on PostgreSQL 16.15 at Olivares AI Community `b71ef8ef19`: the
  documented logical backup, logical restore, PITR companion backup and PITR
  companion restore all exited 1 with `SQLSTATE 42501`, because `dr` was the one
  boot path in the binary that never carried an owner DSN. It is recorded here
  rather than deleted so an operator running an older binary knows what they have.
- **Restoring as the owner does NOT close the pre-boot ACL window, and that window
  is still open.** Between `pg_restore` finishing and the engine's boot re-asserting
  the append-only guard, the restored tables carry whatever ACLs the target's
  ownership and `ALTER DEFAULT PRIVILEGES` produce: the product's dump is
  `--no-owner --no-privileges`, so the source's revokes are never in the bundle to
  begin with and the guard is **reconciled at boot**, not preserved by the restore.
  Measured on 16.15 with the product's own `pg_restore` argv: restoring as the
  **owner** leaves the app role with `UPDATE`/`DELETE` (but not `TRUNCATE`) on all 64
  append-only evidence tables in that window; restoring as the **app role** in the
  single-role posture additionally leaves it implicit `TRUNCATE`, and a
  `TRUNCATE public.audit_events` was accepted there. In a **successful** restore the
  window closes seconds later inside the same command and the end state is correct
  (verified). It becomes durable only if the command dies **between** those two
  steps. Closing it properly is separate, registered work; do not read `--owner-dsn`
  as having closed it.
- **A failed restore leaves the bundle's signing keys in the data dir, and the retry
  is harder than the first attempt.** Custody is installed before the store is
  touched and is rolled back only on the `--force` replacement path, so a
  `pg_restore` that fails into a *clean* target leaves `*-signing.key` behind: after
  which the identical command classifies the data dir as an existing estate and
  demands `--operator`/`--reason`. The target itself is untouched
  (`--single-transaction`). Registered separately; remove the keys by hand before
  retrying into a clean target.
- **A bundle produced by a build stamped with a bare commit hash can never be
  verified or restored, by any build including the one that wrote it.** The manifest
  is refused with `… is not an orderable release version`, and `dr backup` emits no
  warning. Release artifacts are stamped by goreleaser, so this bites DR drills run
  from a source build. Registered separately; use a released binary for a drill whose
  bundle must be restorable.
- **A bundle produced by a snapshot build (`MAJOR.MINOR-SNAPSHOT-<commit>`) is verified
  and restored only by that same build.** A snapshot has no place in the release order,
  so any other engine refuses its bundle, and a snapshot engine refuses every bundle it
  did not make, with `… a snapshot build restores only the backups it made itself`.
  Install the same package on the second machine to drill a restore from a snapshot.
- **Tip-match in Postgres is "advisory"** (the manifest is built from the live
  store, which can run ahead of the dump because of the online backup window). The
  verification of chain/signatures/checkpoints over the restored data is the real
  guarantee; the tip lag is reported as an RPO window, not as a failure.
- **`ListOrgs` in Postgres without `--admin-dsn`** runs RLS-limited and may **omit
  tenants** from the manifest → provision the BYPASSRLS role and pass `--admin-dsn` for a
  complete backup (the backup warns if it lacks it).
- **Offsite qualification is target-specific.** The nightly checks the pinned
  container versions in its generated target table, including interrupted uploads
  and GFS deletion. It does not qualify a cloud service or a different version.
  Run a backup, list, pull and verified restore against your own scratch bucket
  before relying on that destination. The signer also has a known-answer test
  against the published SigV4 example; the ordinary suite uses an in-process S3
  fake and tests the retention algebra.
- **`--in-place` is SQLite-only.** Postgres restores into a live database with
  `pg_restore` (the DB engine's own transaction is the atomicity boundary there); the
  staged-and-promote flow is for the single-file SQLite store.
- **A tenant created after the PITR companion was taken is reported, not passed.** The
  companion's manifest lists the tenants at the time of the base backup. `dr restore` of it
  against a recovered cluster that holds a later tenant fails with `restored store has
  tenant … not in the manifest`: take a new companion after creating a tenant, and recover
  to an instant after it. Measured on 15, 16, 17 and 18.
- **The PITR cell archives with `cp` into a local directory and restores a small estate.** It
  proves the product's part of the path (companion, boot, chain verification) on each major's
  own WAL replay, not pgBackRest, WAL-G or object-store archiving, and not the replay time of a
  large estate: measure that on your own archive.
- **A forced replacement leaves objects the backup does not contain.** `--clean --if-exists`
  drops what the dump replaces. A table, function or trigger in the live estate that the
  backup predates stays, and a live estate migrated past the backup keeps its newer objects
  beside the restored migration history. After a compromise restore into a fresh database
  (§7, empty target) instead of over the damaged one.
- **`dr verify`/`dr drill --scratch-dsn` refuse a bundle that carries the isolated directory
  inventory.** Restoring it needs a DBA step on the restored database, and in a throwaway
  restore the payload is not trusted yet; verify such a bundle with a real restore.
- **A killed `dr verify`/`dr drill` can leave its throwaway database behind.** An interrupt
  (Ctrl-C, SIGTERM) cancels the restore and drops the database and its three roles; `kill -9`
  or a host loss cannot. The leftovers are named `olvdr_<12 hex>` (database) and
  `olvdr_app_|olvdr_own_|olvdr_adm_<12 hex>` (roles): drop them with `DROP DATABASE … WITH
  (FORCE)` and `DROP ROLE`.
- **`--scratch-dsn` reaches only the server it names.** The derived DSNs keep the maintenance
  DSN's `sslmode`, certificate paths and `connect_timeout`, and nothing else from its query
  (`user`, `password`, `dbname`, `service` and `options` would override the scratch roles).

---

## 9.5 The egress writer fence after a restore

The writer fence is enforced by **database objects** (a trigger per governed table, plus a
function on PostgreSQL) while its **disposition** lives in a row (`control_rollout_state`). A
recovery can separate the two, and when it does, the deployment reports `ARMED` and enforces
nothing. That is the one failure mode this control has that the ledger's own verification cannot
see, because no row is missing or altered: the *rules* are.

**The check, after every recovery that produces a writable database:**

```sh
olivares eventing fence verify \
  --engine postgres --dsn "env:DATABASE_URL" --owner-dsn "env:DATABASE_OWNER_URL"
```

It does not read a catalog. It attempts the exact mutation the fence exists to stop, a
subscription carrying no capability attestation, inside a transaction it always rolls back, and
exits non-zero unless the engine refused it. A catalog query would report an object that exists;
only a refusal reports a fence that works.

| Recovery path | What happens to the fence | What to do |
|---|---|---|
| **`dr restore` into a fresh data dir** (SQLite) | The bundle carries the whole file, triggers included. | `fence verify`. It should report enforcing. |
| **`pg_restore` of a full dump** | `pg_dump` emits triggers and functions, so a complete restore carries them. A **data-only** restore (`--data-only`, or `--table` selections) carries the rows and NOT the rules, including the row that says `ARMED`. | `fence verify`. If it reports `MISSING`, restart a node against the database: the module's file migrations re-create the objects idempotently (`CREATE TRIGGER IF NOT EXISTS` / `CREATE OR REPLACE FUNCTION`), then verify again. |
| **PITR** (base backup + WAL replay) | Replays physical changes, so the objects come back with everything else. If the recovery target is a point **before** the fence's migrations were applied, the objects are absent and the rollout row is absent with them: consistent, and classified again at the next boot. | Boot a node, then `fence verify`. A target before the migrations gives a deployment with no fence; re-arm deliberately. |
| **Logical replication subscriber** | Rows replicate; the fence trigger is a **normal** trigger and deliberately not `ENABLE ALWAYS`, so a subscriber does **not** enforce it while applying. This is intentional: an `ALWAYS` trigger would reject every replicated governed row, because an apply transaction has no attestation of its own, and would break replication of the whole table. | Nothing while it is a subscriber. **On promotion it becomes an authoring writer**, and the promotion ceremony must run `fence verify` before it serves. This is the one case where the objects are present and correct and the guarantee still needs re-establishing. |
| **Restoring onto a node running an older binary** | The older binary does not carry the gate, so its own writes are refused by name. | Expected, and the point. Roll the binary forward; do not disarm: there is no disarm (see `docs/UPGRADE-AND-ROLLBACK.md` §5). |

**What this does not cover, stated rather than implied.** `fence verify` is a check an operator
runs; nothing verifies the objects **at every boot**. A trigger dropped or disabled between two
recoveries would not stop a node from starting: the migration stays recorded as applied
(`core/migrate/migrate.go`) and the engine's boot self-test checks the tenant guard, not module
triggers (`core/internal/store/sqlstore/selftest.go`). Closing that needs a generic extension of
the boot self-test, which is a known and tracked limitation rather than an oversight. Until it
lands, the verification points are **arming** and **recovery**, and silent drift between two
boots is not detected.

---

## 9.6 The local restore-coordination lock, and the read-only rollout prerequisite

Every installation carries a **stable coordination lock** beside the thing it fences:

| Anchor | Lock file | Durable record |
|---|---|---|
| the data directory (custody) | `<DATA_DIR>/.dr-control.lock` | `<DATA_DIR>/.dr-control` |
| a SQLite store file | `<canonical DB path>.dr-control.lock` | `<canonical DB path>.dr-control` |

They are two files on purpose. The lock's value is its **inode**: `flock()` is a property of
the inode, so a lock whose file gets replaced fences nothing. The record is replaced by
temp/write/fsync/rename on every transition, which gives it a new inode every time, so it
cannot be the lock. **The lock file is never truncated, chmod-repaired, replaced or unlinked**,
by the product or by an operator; the only supported operation on it is creating it once.

### The prerequisite, stated plainly

An ordinary boot **takes** that lock; it does not need to write to it. So the file is opened
read-only, and a deployment whose custody directory is not writable: the common shape for a
**remote-PostgreSQL** node with pre-installed signing keys: boots normally **as long as the
lock file already exists**.

**It must therefore be provisioned BEFORE the custody directory becomes read-only.** A node
that first meets this control on an already read-only directory is refused with a named
diagnosis that carries the exact path and the action. That refusal is deliberate: skipping the
fence on a permission error would publish a store with no restore coordination at all and no
symptom pointing at it, which is worse than a boot that stops and says what to do.

This is a **migration constraint**, not a claim that nothing changed. A pre-existing read-only
installation that has never run a writable boot of this version needs the step below.

### The step

Any ordinary writable boot of this version provisions the file as a side effect. To do it
explicitly, offline, with nothing else running, save the script below and run it once as the
account that owns the data directory, while the directory is still writable:

```sh
sh provision-dr-lock.sh '/var/lib/olivares/.dr-control.lock'
# SQLite installations ALSO need it beside the database file itself:
sh provision-dr-lock.sh '/var/lib/olivares/olivares.db.dr-control.lock'
```

**Quote the path, even though these examples do not need it.** A data directory whose
name contains a space (or a quote, a `$`, a `;`, a `*`) is a valid deployment, and an
unquoted operand is split by the shell before the script ever sees it: the script would
be handed two arguments and would provision neither of the files you meant. Inside single
quotes every byte but `'` is literal; for a path that itself contains one, close, escape
and reopen: `'/srv/olivares'\''s data/.dr-control.lock'`. The refusal the product prints
when the lock is missing already emits the pathname quoted this way.

<!-- BEGIN provision-dr-lock.sh: executed verbatim by opgate's tests; keep it and
     ProvisionLock making the same promise. -->

```sh
# provision-dr-lock.sh — create the DR coordination lock file, and nothing else.
# usage: sh provision-dr-lock.sh <lock-path>...
#
# CREATE-ONLY. An existing lock is left exactly as it is: same inode, same bytes,
# same mode. It is never truncated, replaced, unlinked or chmod-repaired, because
# the exclusion IS that inode and a live holder is fencing on it right now.
for lock in "$@"; do
	if [ -L "$lock" ] || { [ -e "$lock" ] && [ ! -f "$lock" ]; }; then
		echo "REFUSING $lock: it exists and is not a regular file. The product refuses it too; remove or repair it deliberately, with the service stopped." >&2
		exit 1
	elif [ -e "$lock" ]; then
		echo "already provisioned, left untouched: $lock"
	elif (umask 077; set -C; : > "$lock"); then
		echo "created $lock"
	else
		echo "could not create $lock — is the directory writable, and are you its owner?" >&2
		exit 1
	fi
done
```

<!-- END provision-dr-lock.sh -->

⛔ **Do not use `install ... /dev/null <lock>` for this, which is what this section said until
the F3 lot-A correction.** `install` opens the destination `O_CREAT|O_TRUNC` and falls back to
**unlinking and recreating** it when that open fails, so on an existing lock it resets the mode
and can hand the path a **new inode** while another process is still holding the old one. Two
holders would then each believe they were alone, which is precisely the exclusion this file
exists to provide. The recipe above uses the shell's `noclobber` (`set -C`), which creates with
`O_EXCL` and fails rather than touching anything that is already there.

Then make the directory read-only again. Verify with a boot: it either starts, or names the
file it still needs.

- The file is **empty and stays empty**. Nothing reads its contents; only its inode matters.
- An **existing** file is verified and left exactly as it is. Provisioning is idempotent and
  repairs nothing, if a file at that path is a symlink or is not a regular file, the boot
  refuses rather than replacing it, and so does the recipe above.
- One difference from the in-process `opgate.ProvisionLock`, which is what an ordinary
  writable boot runs: that one **fsyncs** the new file and its directory, and a shell cannot
  portably do either. If the machine loses power in the seconds after the script prints
  `created`, the name may not have reached the disk: re-run it, it is create-only.
- Do **not** point the lock somewhere else. There is one namespace, and a second one would mean
  two nodes fencing the same destination through two different inodes, which is no fence.

### Limits of this protocol, so nobody infers more than it gives

The lock is keyed by **pathname**, so a destination reachable under several names is refused
rather than half-fenced: an existing SQLite database with a link count greater than one is not
opened. Bind-mount aliases, a namespace that swaps the directory underneath a running process,
and a filesystem without working local `flock()` semantics are **outside** what this protocol
can see. Detecting a lock file replaced during acquisition is a check that catches an observed
race; it is not isolation from whoever owns the filesystem.

---

## 10. What it unlocks / next steps

- **HA:** Postgres leader election is implemented (intra-region); the operator's opt-in
  `LeaderRouting` deployment path awaits a recorded qualification run
  (`docs/HA-LEADER-ROUTING.md`).
- **Multi-region residency:** implemented as region-scoped instances
  (`docs/MULTI-REGION-RESIDENCY.md`): a data-location control, not a DR tier;
  cross-region replication of a single tenant (the active/active tier) is future work
  that would build on this base.
- **BYOK/HSM:** the bundle KEK wrapped by KMS/HSM; off-box checkpoints (already
  available via `OLIVARES_LEDGER_SIGNER`, Olivares AI Business).
- **SLO/procurement:** these RPO/RTO + the DR drill feed the SLOs and the
  procurement package (DORA/financial requires a DR plan that is defined **and tested**).
