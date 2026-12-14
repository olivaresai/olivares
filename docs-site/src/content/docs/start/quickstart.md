---
title: Quickstart
description: >-
  Install Olivares AI Community, open the console from another machine, create
  the first administrator, add a provider, work in a folder, and check the
  signed record.
---

This page takes you through the first hour on Olivares AI Community. Every step
uses only what the free edition includes. Steps that need Olivares AI Engineer are in
[their own section](#olivares-ai-engineer-the-access-map) at the end.
<!-- olv-edition: accessmap=engineer -->

The page is a learning path on one server. For the full install choices, see
[self-hosting](/how-to/self-hosting/). For the Docker Compose path in detail, see
[your first hour](/how-to/first-hour/).

:::note[Linux host or Docker Desktop required for sessions]
Sessions (steps 5 and 6) need a Linux host for OS-level confinement. A native macOS server refuses to start a session: it answers HTTP 502 with `this server cannot confine sessions`. On a Mac (or Windows), skip the native install below and run the server in Docker Desktop instead — see [Docker Desktop on macOS](https://github.com/olivaresai/olivares/blob/main/deploy/compose/README.md#session-confinement-on-docker-desktop).
:::

## 1. Install

On a Linux server, install from the signed package repository (`https://packages.olivares.ai`,
OpenPGP fingerprint `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`).

**AlmaLinux 10 (dnf):**

<!-- olv-check: skip: installs from the published package repository, not the binary built from this tree -->
```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

**Debian 12 and 13, Ubuntu 24.04 and 26.04 (apt):**

<!-- olv-check: skip: installs from the published package repository, not the binary built from this tree -->
```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Run in a POSIX shell (`bash`, `sh`, or `zsh`; not `fish`).

On a package install, mint the one-time setup token on the server terminal as root:
`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` (see
[Install from a package](/how-to/install-from-packages/)). The package has already started
the server (`systemctl status olivares`): go on to step 2 with this server's name or address.

To try Olivares AI on Linux in a single terminal without root (on macOS, use Docker Desktop above instead), download the installer,
read it, then run it. On Alpine, run `apk add curl` as root first.

<!-- olv-check: skip: installs the latest published release, not the build of this tree; the check runs the binary built from this tree as `olivares` -->
```bash
curl -fsSLo install.sh https://olivares.ai/olivares/install.sh
less install.sh
sh install.sh
export PATH="$HOME/.local/bin:$PATH"
```

The installer puts `olivares` in `~/.local/bin`, or in `/usr/local/bin` when it can write there. Where `~/.local/bin` is not on your `PATH` (as on Debian, Arch and Alpine), run the `export` line in the second terminal too. On hosts whose kernel restricts unprivileged user namespaces through AppArmor (the default on Ubuntu 24.04 and 26.04 hosts), the installer installs nothing and says why: install from the [APT repository](/how-to/install-from-packages/) instead.

After the installer, start the server and leave it running. Run the commands of the next steps in a second
terminal:

<!-- olv-check: background -->
```bash
olivares quickstart
```

`olivares quickstart` starts the server with the secure defaults: TLS with a
certificate the server makes for itself, no default credentials, and a SQLite
store. It listens on every interface, on port 8443 for the console and port 8444
for gRPC. It prints the console address and a one-time setup token.

To keep the console on this machine only, add the loopback addresses:

<!-- olv-check: skip: the loopback form of the block above, which the check already runs on the default ports -->
```bash
olivares quickstart --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444
```

Other install methods are in [INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md).
The first-hour check of a release runs on the Docker Compose path.

## 2. Open the console from another machine

On a second machine of the same network, open `https://<host>:8443` in a
browser. `<host>` is the name or address that `olivares quickstart` printed as
`Console (LAN)`, or, after a package, this server's name or address.

The browser warns about the certificate, because the server made it for itself.
To trust it once, download the server's own certificate authority and add it to
your browser or system:

```bash
curl -k -o olivares-ca.crt https://<host>:8443/v1/server/ca.crt
```

The download needs no sign-in. It crosses a channel you do not trust yet, so
make sure you are opening your own server before you add it.

Everyone who uses the console trusts the server once on their own computer, with
no command line: the page `https://<host>:8443/trust` offers the same file and the
steps for Windows, macOS, Linux, Firefox, Android and iPhone. If your company has a
certificate of its own, IT uploads it in **Settings**, **Server address**,
**Certificate**, and nobody installs anything. See
[install on your network](/how-to/install-on-your-network/).

## 3. Create the first administrator

In the console, enter the one-time token from step 1, your email, and a
password. The console signs you in and opens **Sessions**. Keep the token and
the password private.
<!-- olv-act: first-admin -->

Local users are free and have no limit. Invite more people from the console
when you are ready.

## 4. Add a provider

Open **AI tools** (`/agent-tools`). Each official tool shows whether it is
installed and signed in. Install the tool you want and complete its own sign-in.

To use an API key or a local model instead, open **Tools**, choose **Providers** and
press **Add an API key**. See [add a provider](/how-to/add-a-provider/).

## 5. Start a session on a folder

1. Open **Sessions** and choose **New session**.
2. Choose a ready tool and a folder on the server.
3. Press **Start** and send your first message in the conversation.

On Linux, the session runs inside the confinement of the operating system. Each
person's sessions and accounts are their own, the administrator's included.

## 6. Use the terminal, the diff and Git

Each session has a real terminal in its folder. Choose **Open terminal** in the
session. **New terminal** opens another.

The **Changes** tab shows what the session changed in the folder, as a diff. The
**Files** tab browses, views, uploads and downloads the files of the session. The
**Git** section stages, commits and switches branches. A push or a pull request
asks for one approval of the whole publication.

Git in the terminal runs only in a repository whose configuration cannot run a program or send credentials elsewhere, or one you accepted as it is now; any other repository is refused with the command that accepts it, `olivares git trust <path>`, or **Accept a Git repository…** in the terminal menu. A change to the configuration after you accept it ends the acceptance, and an agent can never accept. See [Git in a person's terminal](/reference/session-runtime-api/#git-in-a-persons-terminal-olivares-ai-community).

## 7. Check the signed record

Olivares AI writes a signed record of what ran. Open **Audit ledger** in the
console to read it. To check that the record is intact, verify it from the command
line.

The command line needs `curl`, `python3` and the `olivares-ca.crt` file you saved in
step 2. First read your tenant id from the server. Type your own email, then the
password at the prompt. The commands work in bash and in zsh:

```bash
BASE=https://<host>:8443
printf 'Email: '; read -r EMAIL
printf 'Password: '; stty -echo; read -r PASSWORD; stty echo; echo
TOKEN="$(EMAIL="$EMAIL" PASSWORD="$PASSWORD" python3 -c 'import json,os;print(json.dumps({"email":os.environ["EMAIL"],"password":os.environ["PASSWORD"]}))' \
  | curl -sf --cacert olivares-ca.crt -X POST "$BASE/v1/auth/login" \
      -H 'Content-Type: application/json' --data-binary @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')"
TENANT="$(printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sf --cacert olivares-ca.crt "$BASE/v1/auth/whoami" -H @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["grants"][0]["tenant"])')"
```

Then, on the server, as the user that runs it:

```bash
olivares audit verify --tenant "$TENANT"
```

Both audit commands read the data directory that `olivares quickstart` uses. A
server started from the packaged systemd unit keeps its data in `/var/lib/olivares`,
which only the `olivares` user can read: run them as that user and add
`--data-dir /var/lib/olivares`, for example
`sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$TENANT"`.

The report is JSON. `chain` and `event_sigs` cover every event. `status` is `ok`
when a signed checkpoint covers the chain, and `latest_attested_at` says when that
checkpoint was signed. The server signs one when setup completes, each time it starts
and on a schedule, so a new server already says `ok`. `unattested` means that no
signed checkpoint exists yet. That is not tampering. Entries written after the newest
checkpoint are covered by the next one. To cover them now, write a checkpoint and
verify again. With `--strict` the command exits with status 0 only when the status is
`ok`:

```bash
olivares audit checkpoint --tenant "$TENANT"
olivares audit verify --tenant "$TENANT" --strict
```

## Olivares AI Engineer: the access map

The access map needs Olivares AI Engineer. Nothing in the steps above uses it.
<!-- olv-edition: accessmap=engineer -->

An Olivares AI Community server refuses every access map request, reads included. It answers
`403` with the code `edition_required` and names Olivares AI Engineer.
<!-- olv-edition: accessmap=engineer -->

On a server with an Olivares AI Engineer license ([install a license](/how-to/install-a-license/)),
the access map is off on a fresh server. An administrator turns on **Access map**
in **Settings > Modules** and chooses **Apply**. The change applies at once and no
running session stops. Then two requests read the graph and its Permitted-vs-Observed
drift:

<!-- olv-edition: accessmap=engineer -->
<!-- olv-check: expect: edition_required -->
```bash
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/graph?limit=200" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
printf 'Authorization: Bearer %s\n' "$TOKEN" \
  | curl -sS --cacert olivares-ca.crt "$BASE/v1/m/accessmap/drift" \
      -H @- -H "X-Olivares-Tenant: $TENANT"
```

On an Olivares AI Community server, as in this check, the two requests print the `403`.

`$BASE`, `$TOKEN` and `$TENANT` are the ones from step 7. The graph is only as complete as the sources
you connect: see [connect a source](/how-to/connect-a-source/) and the
access map reference (Olivares AI Engineer). The Quickstart check
proves the refusal on Olivares AI Community. It does not measure the answers of an Olivares AI Engineer
server.

The `/v1/m/accessmap/*` routes are not in the {{core-paths}}-path stable core contract.
They are published as a separate beta document, the
[module-route reference](/reference/api-beta/).

## Check this page yourself

The commands of this page are the test. From a checkout of the repository,
`scripts/check-docs-commands.py` reads every `bash` block of this page and of the two
tutorials, and runs exactly those characters, in order, on a fresh install of a
binary built from the tree. A block that must not run is marked in the page's source
with its reason. The check does the browser step of creating the first administrator
with the setup request, and it starts no session, so steps 4 to 6 are not part of it.
A second test, `TestFirstHourPagesMatchThePlacement`, checks these pages' edition
markers and API command blocks against the server's placement, and checks named
paid editions against their paragraph's markers.

<!-- olv-check: skip: runs this check -->
```bash
task smoke:quickstart
```

## Next steps

- [Your first hour](/how-to/first-hour/): the Docker Compose install, step by step.
- [Single node (systemd)](/tutorials/getting-started/single-node/): a service on one Linux machine.
- [Back up and restore](/how-to/backup-and-restore/): back the server up and restore it on a second machine.
- [Security hardening](/how-to/security-hardening/): secure defaults and verifying a release.
- [Limits](/start/honesty-and-limits/): what runs today and what does not.
