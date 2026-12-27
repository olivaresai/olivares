---
title: "The server, for the sysadmin"
description: >-
  What the Olivares AI server holds and where it keeps it, how its secret store
  is sealed and how to change the key, who reaches the server, what happens when
  a person leaves, what the network decides, and how to watch, back up, restore
  and update it.
---

This page is for the person who installs and looks after the server. It says
what the server keeps, where, and who can reach it. Each capability names its
edition: Olivares AI Community, Olivares AI Engineer or Olivares AI Business.
The store, its sealing, the key change, backup, restore and update are in every
edition.

## What the server holds, and where

The data directory holds everything the server keeps. A package uses
`/var/lib/olivares`. The container image uses a volume mounted at the same path.
A binary that runs with no `--data-dir` uses `$OLIVARES_DATA_DIR`. With that
unset, it uses `./olivares-data` when an installation already sits there (the
old default), else `$XDG_DATA_HOME/olivares`, else `~/.local/share/olivares`. For a package, the
service settings are in `/etc/olivares/olivares.env`.

| In the data directory | What it is |
| --- | --- |
| `olivares.db` | The store: people, organizations, settings, session records, the secret store and the audit record. With `--engine postgres` the store is the PostgreSQL database and the files below stay here. |
| `audit-signing.key` and the other `*-signing.key` files | The server's signing keys. |
| `secret-store.key`, `totp-seed.key`, `sso-secret.key`, `eventing-secret.key` | The keys that seal provider keys and secrets, authenticator seeds, single sign-on secrets and event secrets. The server refuses a key file that other users can read. |
| `tls.crt`, `tls.key`, `tls.crt.ca`, `tls.key.ca` | The server's certificate and its own certificate authority. |
| `setup.token` | The hash of the one-time setup token. It is removed when the first administrator exists. |
| `accounts/`, `tool-logins/`, `profile-homes/` | The homes and sign-ins of the AI tools, described below. |
| `tools/` | The official tools that the server installed. |
| `backups/` and `dr-recovery.key` | The scheduled backup bundles and the key that seals them. |

A session never reaches the data directory except its own account homes and its
folder. The server confines every session so that it cannot read the database,
`secret-store.key`, the server's configuration or the tool sign-ins of the user
that runs the server. A host that cannot confine sessions refuses to start them.

## What runs as root

The server runs as the user `olivares`. Its systemd unit gives it one capability,
`CAP_NET_BIND_SERVICE`, so that the console can listen on a port below 1024 such
as 443. No session, terminal or Git command gets it.

With the `.deb` and `.rpm` packages, `olivares.service` runs two short commands
as root at each start, before the server. The first one checks that no
interrupted rollback left the data half restored. The second one gives the
license and activation files back to `olivares` when a command that ran with
`sudo` left root as their owner. It works on a fixed list of files in
`/var/lib/olivares` and changes only the owner and the mode.

These packages also install one service that runs as root,
`olivares-edition-switch.service`. It replaces the Olivares AI Community package
with the licensed package, so that an administrator can change the edition from
the console.

- **When it runs.** The package enables `olivares-edition-switch.path`, which
  watches the file `/var/lib/olivares/public/license.changed`. The server changes
  it when someone activates or removes a license, and when the license renews or
  ends. A server that never had a license does not start the service.
- **What it trusts.** It ignores the content of that file. It checks the
  signature of the license and of the package credential with the key inside the
  program, and it follows no symbolic link.
- **What it changes.** With a valid license, it writes the package repository of
  Olivares AI and installs `olivares-business` with `apt-get`, `dnf` or `zypper`,
  never an older version than the one that runs. Without a valid license, it
  turns that repository off and removes no package.
- **How to turn it off.** Run
  `sudo systemctl disable --now olivares-edition-switch.path`. An update keeps
  your choice. To change the edition later, run `sudo olivares edition-switch`.

The Arch Linux package has the same files and does not enable them. Olivares AI
Server has its own service for this and does not use this one.

## How the secret store is sealed

Every secret that the server holds is one row of the store, sealed with
AES-256-GCM under one key, the secret store key. The row is bound to its scope,
so a sealed value cannot be moved to another scope. The rows are provider keys,
the secrets that sessions use, MCP and connection credentials, git-host
credentials and vault items. If no key is available, the server refuses to store
or open a secret. It never stores one in clear text.

The key is the file `secret-store.key` in the data directory, made at first
start. When several servers share one store, set `OLIVARES_SECRET_STORE_KEY`
instead (32 bytes, base64) to the same value on every server.

The server starts only with the key that the store is sealed under. The store
records a check value of its key, a keyed MAC of a fixed label and never the key
itself, and every server of the store reads the same value. At start,
`olivares serve` compares the key it was given with that value before it opens a
listener. If they differ, the server does not start and exits non-zero. It
prints this, where `<source>` is the key file path or `OLIVARES_SECRET_STORE_KEY`:

```text
Error: secret store key does not match the key in effect for this store: this node reads it from <source>. Give this node the key the store's other nodes use: set OLIVARES_SECRET_STORE_KEY to their value (after `olivares keys rotate-store`, the key in its --next-key-file), or put back the secret-store.key this store was sealed under (a backup taken with it holds it). No stored secret was opened or written.
```

The refusal opens no secret and writes none. A store made before the check value
existed has none: the server then starts only if its key opens a stored secret,
and records the value at that start. A store with no secret records it at its
first start. A key that opens none of the secrets is refused, and nothing is
recorded. A PostgreSQL server that is not the active writer records nothing and
is not refused for that. A command other than `serve` that is given a key that is
not the store's runs with the secret store closed, so it opens and stores no
secret. The write that seals a secret also checks the key against the store's
check value in its own transaction, and the API reports a refusal as
`503 secret_store_key_mismatch`. `olivares doctor` says the same sentence with its
check `secret-store-key` and changes nothing:
[Troubleshooting](/how-to/troubleshooting/#secret-store-key-check) has its
statuses.

To change the key, stop the server, take a backup, then rotate:

```sh
sudo olivares dr backup --data-dir /var/lib/olivares --out /srv/backups/before-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase
sudo olivares keys rotate-store --data-dir /var/lib/olivares --backup /srv/backups/before-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase --actor ops-oncall --reason scheduled-rotation
sudo olivares dr backup --data-dir /var/lib/olivares --out /srv/backups/after-rotation.drbundle --passphrase-file /run/secrets/dr-passphrase
```

The command refuses to run while a server answers on the data directory. It
checks the backup, opens every secret with the key in effect and seals it again
under the new key in one database transaction, then replaces the key file. It
works on SQLite and on PostgreSQL. If it stops half way, run it again to finish,
or add `--abandon` to keep the old key when no secret was sealed with the new
one. Until one of the two is done, the server does not start. When the key comes
from the variable, the command writes the new key to the file named by
`--next-key-file` and seals the secrets only with
`--confirm-every-node-gets-the-next-key`: set the variable on every server from
that file before you start any of them. The backup taken before the change holds
the old key. The backup taken after it is the first that holds the new one. The
command also moves the store's check value to the new key in the same
transaction, so after a rotation the server starts with the new key and refuses
the old one.

## The kinds of secret, and who can do what

The server holds two kinds. A secret that agents use is opened by the server for
a session, a connector or a provider. Nobody reads it back, an administrator
included. A secret that people read is a vault item: its owner, or a person with
a grant on a shared vault, reads it back, and no session is ever given it.

| Secret | Who enters it | Who reads the value | What uses it | Edition |
| --- | --- | --- | --- | --- |
| A deployment-wide secret, named `store:<name>` in a configuration | A superadmin, in the console or with `olivares secrets` | Nobody | The server, for connectors and other configuration | Olivares AI Community |
| A provider key | The person or administrator who adds it under Providers | Nobody | The server, for sessions on that key (next section) | Olivares AI Community; a provider shared with everyone on the server is Olivares AI Engineer |
| A secret for sessions, registered with its variable and one HTTPS address, then granted | An organization administrator stores, registers and grants it | Nobody | The sessions of each person it is granted to, on the tools named below the table | Olivares AI Engineer for a person; Olivares AI Business for a group or a department |
| A personal vault item | That person | That person | Nothing: no session receives it | Olivares AI Community |
| A shared vault item | A person with the editor grant | People with a viewer grant | Nothing: no session receives it | Olivares AI Business to make and share a vault |


A granted secret never enters the session. The session holds a stand-in value,
and the server adds the real value to requests that go to the one HTTPS address
the secret declares. The server asks again on each request whether the grant
still covers the person and which value the store holds, so a removed or expired
grant stops the next use and a replaced value is used at once. Removing a grant
stops the sessions that it no longer covers. The first use of a secret by a
session is one entry of the audit record, with the person, the session, the
secret and the address, and never the value.

In Olivares AI Engineer and Business, the server also writes each use of a
stored secret in the signed audit record before it hands the value over. The
`secret.use` entry names the kind of use, the person, the session, the grant
the secret came through and, in Olivares AI Business, the person's department.
It never holds the value. This covers the secrets of a session, granted or
attached, the credentials of MCP servers and Git publications, the credentials
of connections (Olivares AI Business), and `store:` references in a
configuration. There is one entry per secret and session, and outside a session
one per secret and consumer each time the server starts. A use whose entry cannot be written is refused, and a refused use is a
`secret.use.refused` entry with its reason. The secret's last use, with the
person and the session, is stored with the secret, survives a restart and is in
the answer of `GET /v1/console/secrets`. Olivares AI Community writes no use
entry and keeps the last use only until the server stops. In every edition, each
opening of a person's own vault item is one entry of the audit record.

A granted secret is available in every native session on this server (every native
session runs behind the per-session proxy) and in declared-policy container sessions.
OpenCode on its own sign-in starts only with a model from OpenCode Zen, OpenCode Go
or a ChatGPT login; with any other model, or with none named in the launch or in
OpenCode's configuration, the launch is refused with the reason. Unbound container
sessions and sessions running on another node start without granted secrets, and the
session says so in one sentence.

On SQLite, run `olivares secrets` against a stopped server. The console and the
API work while the server runs.

## The organization's provider key and what a tool receives

The key stays in the server. A session on a key from Providers receives a token
of its own, made for that start, in the variable its tool reads the key from. The
server's session proxy holds the key and puts it in place of the token, on the
provider's own address only. A token copied out of the session gets no answer
from the provider. Another session's proxy refuses it, and no proxy holds it
after the session ends. This works for Claude Code on an Anthropic key, Codex on
an OpenAI or OpenAI-compatible key, Antigravity on a
Gemini key, OpenCode on an Anthropic, OpenAI, xAI or OpenAI-compatible key, Qwen Code on an
OpenAI or OpenAI-compatible key, Mistral Vibe on an OpenAI-compatible key, and Kimi Code or
GLM Agent on an Anthropic or OpenAI-compatible key. For any other tool or kind of
key, the session is refused with the reason. It never falls back to a key in the
environment. A provider shared with everyone on the server is Olivares AI
Engineer. Assigning providers and tools to people, groups or departments is
Olivares AI Business.

## What stays outside the store

Two things are not in the store, and each has a reason.

A vendor's own login, the sign-in of a subscription, belongs to its owner. The
tool writes it in its own files in a home under `accounts/`, `tool-logins/` or
`profile-homes/`. A home under `accounts/` has mode 0700, so only the user that
runs the server can read it. An account made as one person's own login is used
only by that person. No other person reaches it, and an administrator sees only
its metadata. The server does not copy the login into the store.

The server's own keys are files in the data directory: the signing keys, the four
sealer keys and the TLS key. A key cannot sit in the store that it seals.

## The network, as it is

Your organization's router, firewall, DNS and Linux decide which addresses this
server and its sessions reach. Olivares AI keeps a session from one place only, the
server itself: a session's tool and its terminal reach your organization's network
and the internet, never the server's own loopback or its own addresses, the
networks of the containers it runs on (a Compose or bridge network) or the cloud
metadata service and any other link-local address. A refusal says which of these
it was. The organization's provider key never
enters a session: the session holds a token of its own, which only the server turns
into the key, on the provider's own address. What each tool calls, for your
firewall, is listed in [Network destinations per tool](/reference/network-destinations/).

A session keeps a network of its own, routed to the server's network by pasta
(package `passt`), or by slirp4netns where pasta is missing or cannot join a
session (the older pasta of Debian 12); the packages
require one of them. When `/dev/net/tun` is visible to the engine (the packages' systemd unit, which keeps
`PrivateDevices=true` and binds in that one device, a foreground binary, Alpine OpenRC,
or a container run with `--device /dev/net/tun`), every
protocol goes out: Git over SSH, a database on your network, any TCP or UDP. The
server's own loopback (its API, a local database) is out of a session's reach, and
nothing on the server is forwarded into a session. Without `/dev/net/tun` (a host, or a container run without
`--device /dev/net/tun`, that has none), native sessions and folder
terminals reach HTTP and HTTPS through the session proxy only.

## Who reaches the server

The server listens on every interface by default: port 8443 for the console and
the API, and port 8444 for the gRPC listener that collectors use. Browsers need
only 8443. Set `--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` in
`OLIVARES_EXTRA_ARGS` to keep the server to its own machine. Behind a reverse
proxy, list the proxy in `--login-trusted-proxies`.
To move the console to another port or serve your company's certificate, see [Change the port and the certificate](/how-to/change-port-and-certificate/).

There is no default account. The first administrator comes from the one-time
setup token, as in [Install Olivares AI on your network](/how-to/install-on-your-network/).
People sign in with an email address and a password. An administrator can ask
for an authenticator code or a passkey as an extra check for administrative
actions. Signing in with the organization's own identity provider is Olivares AI
Business.

## What a person reaches

In Olivares AI Engineer the console answers one question for an administrator: what does this person reach, and through which grant? In People, choose **What <name> reaches** on a person's row. The view lists the folders, the providers, the secrets that agents use and the MCP servers the person reaches, and names the grant each one comes through: "Through Engineering", "Through the member role", "Granted to <name>", "Every session".

The server computes the view by the rules that decide a session, so it cannot list something a session would not get. It shows names and labels, never a secret value, a credential or an address, and nothing that is the person's own: their personal folder, their own vault, their own sign-in to a tool. A person reads their own reach. Another person's is read by an administrator of people, and each list only with the permission of the page where that kind of thing is administered. A suspended or removed person reaches nothing, and the view says so.

A group's and a department's reach, and the connections and shared vaults of a person, are part of Olivares AI Business; under Olivares AI Engineer the view names them as such. Olivares AI Community does not have the view.

## When a person leaves

An administrator removes a person from the organization in the console (People,
Remove) or with `DELETE /v1/members/{id}`. No `olivares members` command removes
one. Removing a person is in every edition. What a person reached through a
secret for sessions is Olivares AI Engineer, and what came to them through a
group or a department is Olivares AI Business. The parts below say which part
needs which edition. The server refuses to remove the administrator's own
account, a person above the administrator's own role, and the organization's
last active owner.

The removal is one act. In one transaction the server deletes the person's
membership and their rows in the organization's groups, takes them out of the
targets of the organization's MCP servers that name them (MCP servers are Olivares
AI Engineer), and revokes the tokens and sign-in sessions that were scoped to the organization. Their token is refused
from then on. The account itself and the person's other organizations are not
changed. In Olivares AI Business, a directory that deprovisions or deactivates the person
runs the same act with no administrator.

The retirement pass that the removal wakes then finishes the work. It deletes
the grants that were made to the person, stops the person's live sessions with
the reason `Access ended for <person>`, ends their terminals, retires the
person's own AI tool accounts and removes their login homes from this node. The
person's work is kept: the session records, folders and files stay, stopped, for
an administrator to hand off. A session whose tool process may still run keeps
the retirement open until the process is gone.

A person who leaves a group or a department (Olivares AI Business) keeps their own grants,
but not what came to them through the group. A secret for sessions that was
granted to a group is held by each live session of its members, and taking one
member out of the group changes no grant. So the server asks instead: every five
seconds or sooner, it asks each live session that holds a granted secret whether
its person is still granted it. A session whose person is not stops with this
reason:

```text
stopped because <secret> is no longer granted to the person who started this session; resume it to continue without that secret
```

This holds for every way out of a group: an administrator, SCIM or LDAP. A
session that the person starts afterwards holds nothing of the group, and the
people who stay in it keep theirs.

A person who could read a password still knows it after they leave. The removal
keeps, by name, what the organization should replace. An administrator reads it
after the person is gone with `GET /v1/members/{id}/to-replace` (permission
`user:write`). The answer holds `session_secrets`, the secrets that the person's
sessions were given, and `vault_items`, the items of the shared vaults that the
person could read. The second list is always empty outside Olivares AI Business, which is the
only edition with shared vaults. It also holds `removed_at`, and `unread` when
the lists could not be read before the removal. It holds names only, never a
value. The route answers 404 for a person who was never removed. Each read is
one entry of the audit record. No console screen and no command shows this list
yet, so read it through the API. If the server stops between the removal and the
saving of the list, the list is lost.

## Back up, and restore on another machine

A server backs itself up from its first start: a daily backup is stored as the
schedule, written to `backups/` and sealed with `dr-recovery.key` unless you name
your own passphrase file. Those files share a disk with the data, so copy bundles
to another place and keep the key off the server.
[Back up and restore](/how-to/backup-and-restore/) has the commands.

To restore on another machine:

1. Install Olivares AI on the new machine. A package starts the service at once: stop
   it with `sudo systemctl stop olivares`. A restore refuses while an engine answers
   for the data directory.
2. Copy a bundle and its passphrase or key file to it.
3. Run `sudo olivares dr restore --in <bundle> --passphrase-file <file> --data-dir /var/lib/olivares --force --operator "<your name>" --reason "<why>"`.
   `--force` and the declaration of who restores and why replace the new, empty
   server the package started. What the restore writes belongs to the service's
   account, as the engine's own files do.
   Add `--files-root <directory>` to put the registered folders under a directory
   of the new machine.
4. Read the last line. `key custody intact` means every sealed value opens. If it
   says `sealer keys NOT restored`, it names each key. A key that came from an
   `OLIVARES_*_KEY` variable on the old server is not in the bundle: set the same
   value on the new machine, for the restore and for the service. Do the same for
   `OLIVARES_EXECUTION_ENVIRONMENT_ID` if the old server set it.
5. Stop the old server. The restored server is the same server moved, with the
   same identity, so both must not run.
6. Start the new server (`sudo systemctl start olivares`). The bundle carries the
   server's TLS files, so the new server serves the certificate the old one had, at the
   names its authority was made for. Point those names at the new machine: the devices
   that trusted the old server need nothing. A device that trusted the new machine's
   first authority must trust the restored one, as in
   [Install Olivares AI on your network](/how-to/install-on-your-network/). The new
   machine's own files stay beside it as `*.pre-restore-<time>`.

## Watch the server in the console

The console has three screens for the person who runs the server. They are in
every edition. Backups and Updates are for a server administrator: the
superadmin account, permission `system:admin`. Operations opens for a person
with `health:status:read`, and shows the host only to a server administrator. A
person who can open it without that permission sees a note that says who can.

**Operations** (`/operations`). The Host section opens with one sentence. It is
"The host has enough disk and memory." unless the disk that holds the session
folders, or the memory, is 90% used or more. Then it names each one, for example
"The disk that holds your data is 95% full. Memory is 94% in use." Under it are
the load, CPU and memory over the last 24 hours, each filesystem and the disk
that each session folder uses. A host that is not Linux says that it cannot
report these figures. A person with `sessions:live:read` also sees the live
sessions by tool and by person. A server administrator also sees the last backup
among the figures at the top. It says how long ago it ran, or "None yet", or
"Older than your backup goal" when the schedule's recovery point target is
exceeded. It opens Backups.

**Backups** (`/backups`). The list shows each bundle with its date, size,
duration, engine and whether it was verified. You can create a backup (the
passphrase you give seals the bundle), download one, inspect its manifest, which
is what a restore would bring back and what is not in it, and delete one. The
Schedule tab sets the cron expression, the retention in days and dual control. To
restore, upload a `.drbundle` file, give its passphrase and type `RESTORE`. The
restore ends with the instruction to restart the server. With dual control on, a
restore that starts from the console waits for a second, distinct administrator
account to approve it, and so does the delete of a backup. Turning dual control
off takes effect one hour later. It does not cover `olivares dr restore` on the
host. A PostgreSQL store is restored only to a separate, empty target, and a
second administrator must approve it. [Back up and restore](/how-to/backup-and-restore/)
has the commands.

**Updates** (`/updates`). It shows the version that runs, the newest signed
release in the server's channel, whether its signature is verified and the first
five lines of its notes. **Check again** asks the channel over the network. The
page tells you to back up first. Its install button verifies the signed release,
replaces the binary and restarts the server once. The restart stops the running
sessions, and each can be resumed after it. Where the console cannot install, the
page says to run `olivares upgrade` on the server. To go back, restore the backup
you made first on the previous version. On the Olivares AI appliance,
`sudo olivares upgrade rollback` does it.

## Update

Take a backup first. Update a package with the package manager, or a binary with
`olivares upgrade`. A `.deb` or `.rpm` upgrade takes a snapshot of the store
before the server migrates it. On PostgreSQL, the package refuses the upgrade
before it unpacks unless the service has `--admin-dsn` in `OLIVARES_EXTRA_ARGS`
(or `--allow-privileged-db-role`) or, for the PostgreSQL that the server manages
itself, a saved `postgres/admin.dsn` in the data directory, and `pg_dump` is
installed. The refusal names the missing piece. [Upgrade and roll back](/how-to/upgrade-and-rollback/)
has the steps and the return path.
