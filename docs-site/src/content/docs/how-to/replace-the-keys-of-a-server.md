---
title: "Replace the keys of a server"
description: >-
  Replace a key of the data directory that somebody may have read or changed: what
  each key does, how to replace it, and what changes for people, devices and backups.
---

Use this page when you think that somebody read or changed a key in the server's data
directory. On a package installation that is `/var/lib/olivares`. Find the file in the
table, then follow its section.

A new key does not undo what somebody already read. If that person could read the whole
data directory, replace every key in the table that has steps here. Then change the provider keys and the
secrets that the server stores, at the service that issued them.

## Before you start

1. Close the way in: the account, the disk copy or the backup that somebody read.
2. [Take a backup](/how-to/backup-and-restore/) and keep it off the server.
3. Stop the server: `sudo systemctl stop olivares`. Only
   `olivares certificate replace-authority` needs it running.
4. If several servers use one database, stop all of them.

The `olivares keys` commands ask who you are (`--actor`) and why (`--reason`). The audit
record keeps both.

## The keys

| File | What it does | How to replace it | What changes |
|---|---|---|---|
| `totp-seed.key` | Protects the authenticator app enrollments | [`olivares keys rotate-totp`](#authenticator-apps-totp-seedkey) | Nobody enrolls again |
| `secret-store.key` | Protects the provider keys and other stored secrets | [`olivares keys rotate-store`](#stored-secrets-secret-storekey) | Nothing to enter again |
| `erasure-tombstone.key` | Protects the log of erased people, which a restored backup applies again | [`olivares keys rotate-erasure`](#log-of-erasures-erasure-tombstonekey) | Nothing: the log is kept |
| `sso-secret.key` | Protects the single sign-on secrets | [`olivares keys reset-sealer --key sso`](#single-sign-on-and-events) | Community: nothing. Business: enter each client secret again |
| `eventing-secret.key` | Protects the secrets of event subscriptions | [`olivares keys reset-sealer --key eventing`](#single-sign-on-and-events) | Community: nothing. Engineer and Business: give each subscription a new secret |
| `tls.key` and `tls.key.ca` | The server's key and the key of its own certificate authority | [`olivares certificate replace-authority`](#the-servers-certificate-tlskey-and-tlskeyca) | Every device must trust the server again |
| `audit-signing.key` | Signs the audit record | [No steps yet](#audit-record-audit-signingkey) | Not known |
| `dr-recovery.key` | Protects the scheduled backups | [By hand](#scheduled-backups-dr-recoverykey) | Older scheduled backups open only with the old key |
| `sftp-host-key` | Identifies the server to SFTP clients | [By hand](#other-keys) | SFTP clients report a changed host key |
| `policy-signing.key` | Signs the policy files that other computers pull | [By hand](#other-keys) | Those computers refuse new policy files until you pin the new key on each one |
| `catalog-signing.key` and `memory-portability.key` | Sign catalog entries and exported memory | [By hand](#other-keys) | Community: nothing. Engineer and Business: not known |
| `communication-content-keyring.json` and `communication-cursor-keyring.json` | Protect the messages (Engineer and Business) | [No steps here](#other-keys) | Without the old keys, the server cannot open older messages |
| `acme-account.key` | The server's account at the certificate service (ACME) | Not known | Not known |

### Authenticator apps (`totp-seed.key`)

```sh
sudo systemctl stop olivares
sudo olivares keys rotate-totp --data-dir /var/lib/olivares --actor <you> --reason "the key may have been read"
sudo systemctl start olivares
```

Everybody signs in with the authenticator app and the recovery codes they have. Take a new
backup afterwards. An older backup brings the old key back: after you restore one, run the
command again.

If the key comes from `OLIVARES_TOTP_SEED_KEY`, run the command with `--next-key-file <path>`
and follow what it prints.

### Stored secrets (`secret-store.key`)

This command needs a backup made just before it, with the server stopped:

```sh
sudo systemctl stop olivares
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/before-rotation.drbundle --passphrase-file <passphrase-file>
sudo olivares keys rotate-store --data-dir /var/lib/olivares \
  --backup /var/backups/olivares/before-rotation.drbundle --passphrase-file <passphrase-file> \
  --actor <you> --reason "the key may have been read"
sudo systemctl start olivares
```

The example is for SQLite. Take a new backup afterwards: it is the first one that holds the new
key.

### Log of erasures (`erasure-tombstone.key`)

```sh
sudo systemctl stop olivares
sudo olivares keys rotate-erasure --data-dir /var/lib/olivares --actor <you> --reason "the key may have been read"
sudo systemctl start olivares
```

A server that never erased a person has no such file, and the command says so. No backup holds
the log or its key. If you keep a copy of `erasure-tombstones.jsonl` and
`erasure-tombstone.key` for a restore on another host, copy both again.

### Single sign-on and events

No command opens these secrets with the old key. Olivares AI Community stores none of them, so it only
gets a new key. On Olivares AI Engineer and Business the server removes them, and you enter them again.

```sh
sudo systemctl stop olivares
sudo mv /var/lib/olivares/sso-secret.key /root/
sudo olivares keys reset-sealer --key sso --confirm-lost-key --data-dir /var/lib/olivares --actor <you> --reason "the key may have been read"
sudo systemctl start olivares
```

Then enter the client secret of each single sign-on configuration again. For events, move
`eventing-secret.key` and use `--key eventing`. Then give each subscription a new signing
secret and its delivery credential, and put the new secret in the program that receives the
events. We have not run these steps on Engineer or Business, and we
do not know what happens to browser notifications.

### The server's certificate (`tls.key` and `tls.key.ca`)

Run this while the server is running, signed in as an administrator:

```sh
olivares certificate replace-authority --reason "the key may have been read" --yes
```

The server restarts with a new authority and a new key. Every device refuses it until you open
`/trust` there and trust the new authority. Remove the old authority from each device, because
its key can still sign for the server's names.

If the server uses your company's certificate, ask your certificate authority for a new one
with a new key and revoke the old one. Then run `olivares certificate upload`. See
[Change the port and the certificate](/how-to/change-port-and-certificate/).

### Audit record (`audit-signing.key`)

Do not move or replace this file by hand. The older entries of the record would no longer verify with
the new key, and the server could refuse to make a backup. If you think that somebody read this key,
keep the server as it is.

If the key is in a sealed file or a KMS (Olivares AI Business), follow the
[key rotation runbook](https://github.com/olivaresai/olivares/blob/main/deploy/runbooks/key-rotation.md) instead.

### Scheduled backups (`dr-recovery.key`)

The server does not make this key again, so put a new one in its place:

```sh
sudo systemctl stop olivares
sudo mv /var/lib/olivares/dr-recovery.key /root/dr-recovery-old.key
openssl rand -base64 32 | sudo install -m 0600 -o olivares -g olivares /dev/stdin /var/lib/olivares/dr-recovery.key
sudo systemctl start olivares
```

Keep a copy of the new key off the server. Keep the old one with the older backups: they open
only with it. Whoever read the old key can open them too, so keep those backups out of reach.

### Other keys

For `sftp-host-key`, `catalog-signing.key`, `policy-signing.key` and `memory-portability.key`,
stop the server, move the file off it and start again. The server makes a new one. SFTP clients
warn about a changed host key until you accept it on each one.

After you replace `policy-signing.key`, every computer that pulls its policy from this server
(`olivares claude-policy pull`) refuses the new files. Put the new key's fingerprint on each one
with `--pin-key-fingerprint`. `olivares claude-policy publish` prints it.

Olivares AI Engineer and Business also keep two keyrings for messages: `communication-content-keyring.json`
and `communication-cursor-keyring.json`. This page has no steps for them. Do not move them or remove
a key from them: the server cannot open a message without the key that sealed it.
The [configuration reference](/reference/configuration/) describes both files.
