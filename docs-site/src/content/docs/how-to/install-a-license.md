---
title: Install a license and move to Olivares AI Engineer or Olivares AI Business
description: >-
  Where a purchased license goes, how to install it without restarting the engine,
  how to check what is installed, and the in-place swap from Olivares AI Community to Olivares AI Engineer or Olivares AI Business.
  Signatures are verified locally with Ed25519; self-serve licenses activate on one server at a time and renew an online lease.
---

You bought a plan and received a license. This page is what to do with it: where the file
goes, how to apply it to a running engine, how to read what is installed, and, if you
bought an Olivares AI Engineer or Olivares AI Business plan, how to swap the Olivares AI Community binary for the licensed one
without reinstalling anything.

:::note[The license, not the binary, turns the commercial capabilities on]
**The licensed build (Olivares AI Engineer and Olivares AI Business are one build) runs a
commercial capability only while a valid license whose grants include it is installed.** It verifies
the license signature locally on the machine; self-serve Olivares AI Engineer and Olivares AI Business
servers also renew a 72-hour online activation lease every 12 hours and at each start with
`licenses.olivares.ai` (see below), and `olivares upgrade`, `apt-refresh`, and `dnf-refresh` contact
the service when you run them. To run paid capabilities with no outbound calls to Olivares AI, use an
offline Olivares AI Enterprise contract license. With no
license, or an expired or revoked one, that capability's new work answers
`403 edition_required`; reading, verifying and exporting your data keep working, and no
license caps user accounts: self-hosted users are unlimited in every tier. The Olivares AI Community
binary never calls Olivares AI and never reads a license to turn anything on or off.

**A live license grants access to commercial artifacts.** Offline bundle installation (`olivares upgrade --bundle`) requires the Olivares AI Enterprise binary. Olivares AI Enterprise installs a signed Olivares AI Community bundle without a license; a commercial bundle requires a live license, verified offline. Olivares AI Community, Olivares AI Engineer and Olivares AI Business support `--bundle --check` without reading a license or installing the bundle.
:::

## What you received

| You bought | What arrives | What you do with it |
|---|---|---|
| Olivares AI Community | nothing to install | already running: nothing on this page applies |
| Olivares AI Engineer, self-hosted | a **license file** (`olivares-license.key`) by email and portal access | install the license, connect the server, then swap to the licensed build |
| Olivares AI Business (including deployments under an Olivares AI Enterprise contract), self-hosted | a **license file** (`olivares-license.key`) by email and portal access | install the license, connect the server, then swap to the licensed build |

The license is a single signed blob attached as `olivares-license.key`. Save it on your server, in the directory where you run the commands below, as `olivares-license.key`; the download token for binary or Docker switches is shown on your customer portal's **Downloads** page (not in the email), and only the license file is installed.

## Verify without installing

Read the credential from its file to keep it out of the process arguments and shell history:

```sh
olivares license verify --file ./olivares-license.key
```

Verification reports the signed claims and current status without installing or changing the
license. To read it from standard input instead:

```sh
olivares license verify - < ./olivares-license.key
```

## 1 · Install the license

```sh
sudo olivares license install ./olivares-license.key --data-dir /var/lib/olivares
```

On a deb or rpm install the data directory `/var/lib/olivares` belongs to the service account `olivares`, and no other account can read it: run the commands on this page with `sudo`. What they write there is handed to that account, as the engine's own files are. Run by any other account, they refuse before they read anything and name the two commands that work.

The command **verifies the blob before it writes anything**, against the Ed25519 public key
embedded in your build, so a truncated copy-paste fails here rather than at the next boot.
On success it writes `<data-dir>/license.key` with mode `0600`: the canonical at-rest
license the engine reads by default.

Pass `-` instead of a path to read the blob from standard input:

```sh
pbpaste | sudo olivares license install - --data-dir /var/lib/olivares
```

Installing over an existing license **replaces** it, atomically, and prints which one it
replaced.

### Apply it to a running engine, no restart

A running engine picks the new license up in place. Use the command for your install method (systemd package, Alpine OpenRC package, a binary you started yourself, or the API):

```sh
sudo systemctl kill --signal=HUP olivares
sudo rc-service olivares restart
kill -HUP "$(pidof olivares)"
curl -X POST .../v1/console/runtime/reload
```

…or the console's own reload control. Restarting also works; it is just not necessary.

### Where the engine looks, in order

If you already inject the license some other way, know that the data-dir file is the
**lowest** of four sources. The engine resolves, highest first:

1. `--license <path>` (or `LicenseFile` in the config file)
2. `OLIVARES_LICENSE_PATH=<path>`
3. `OLIVARES_LICENSE=<blob>`: the license inline in the environment
4. `<data-dir>/license.key`: what `license install` writes

`license install` **refuses** when it can see that an override outranks the file it is about
to write: installing under one would leave a file the engine never reads, and you would see
exit 0 and no change. It says which override it found, and `--force` stages the file anyway:
the legitimate case being an override you are about to remove.

:::caution[What that refusal can and cannot see]
It reads `OLIVARES_LICENSE_PATH` and `OLIVARES_LICENSE` **from its own environment**. It
cannot see a `--license` flag (or a `LicenseFile` config entry) given to an engine that is
already running as a separate process: `install` and `uninstall` do not take a `--license`
flag at all. So on a host where the service was started with an explicit path, both commands
can succeed while changing nothing the engine reads.

Run `olivares license status` after either one. It resolves by the same precedence the engine
uses and tells you which source is actually in effect, which is the question that matters.
:::

## 2 · Check what is installed

```sh
sudo olivares license status --data-dir /var/lib/olivares
```

On the engine's host, or with `--data-dir`, `status` is offline and resolves the license by the same precedence the engine uses, so it
answers the question that matters, *which license is actually in effect*, rather than
"is there a file". It reports the source it resolved, the holder, the plan and the
expiry. Signed in to an engine on another host, it asks that engine instead.

Run it after every install, and after removing an override.

An Olivares AI Business or Olivares AI Engineer license activated on a server gives it a 72-hour lease. The lease is
sealed to that machine and that deployment. The server renews it every 12 hours and at each start while it can reach
the license service (to renew at once, restart the engine), and it keeps its edition until the lease it holds ends. The license service
can end the lease at once: when it refuses a renewal because this server may no longer hold the
lease, the edition ends at that renewal, and the hours left do not count. One server may hold a license at a time: releasing from a reachable server frees its lease immediately, whereas recovering a lost key (`connect recover`) or releasing in the portal waits out any remaining 72-hour lease on the previous server before the new server's lease starts renewing.

When something is wrong with the lease, `status` and **Settings › Edition** show one of these
sentences. `status` also names the state in its `renewal` field.

- `license renewal failed: N hours left; connect this server to renew` (state `failing`). A renewal
  failed. The lease still runs for the hours shown.
- `license renewal refused by the license service: <reason>; N hours left` (state `refused`). The
  license service answered and refused the renewal. The reason is one of
  `this server is no longer the one this license is activated on`,
  `the license no longer covers this server` or
  `another server holds the lease of this license`.
  `; N hours left` ends the sentence only while a lease still runs. A refusal that ended the lease
  shows no hours. A refusal with a reason that is not in this list shows no reason:
  `license renewal refused by the license service`, with `; N hours left` added while a lease runs.
  The refusal `another server holds the lease of this license` does not end a running lease. Other
  refusals can end it at once.
- `license not renewed: connect this server to renew` (state `not_renewed`). The lease ended without
  a renewal.

When no lease runs, the paid pages and routes refuse. They answer `license_renewal_refused` when the
license service refused the renewal, and `license_not_renewed` otherwise. They stay refused until a
renewal succeeds.

`status` also says how the next paid term reaches this server, in its `renewed_by` field and the
sentence in `renewal_note`. **Settings › Edition** shows the same as **Renewal**.

- `service`: this server renews the license itself with the license service. A renewed
  subscription reaches it with no new file, no reinstall and no restart. There is nothing to do.
- `file`: nothing on this server renews the license. It does not connect to the license service,
  or the license comes from an override outside the data directory. The installed file ends on its
  **Expires** date, and each new term is a new license file, which the renewal email carries.
  Install it before that date. From 30 days before, every administrator sees a notice saying so.

## 3 · Community → Business, in place

Installing a valid Olivares AI Engineer, Olivares AI Business or Olivares AI Enterprise license on an Olivares AI Community build keeps that
build running. The session cockpit and the other commercial pages appear only after
you switch this installation to the licensed build: the cockpit needs Olivares AI Engineer,
the Olivares AI Business pages need Olivares AI Business. The console's **Settings › Edition** view
names the installed license separately from the build. **Expires** is the paid term;
**Lease until**, when shown, is the separate provisional instance lease. Running in
Docker? Go to [Docker and Compose](#docker-and-compose) below.

A license file turns the commercial capabilities on only in the licensed build, and it does not
move an installation to that build. Every Engineer or Business server is connected (below). A binary or container
install then switches with the download token from your customer portal's **Downloads** page (or through its
connection without a token). A deb or rpm package install uses
the connection of this server to your purchase to fetch the licensed package from the entitled channel.

### Connect this server to the purchase

```sh
sudo olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
```

The three identifiers are the ones the customer portal shows for the purchase. The command creates this
server's own key, asks the licensing service to bind it, and prints an approval URL and the key's fingerprint.
The purchase owner opens the URL in any browser signed in to the customer portal, checks that it shows the same
fingerprint, and approves. Then run the same command again: it learns of the approval, completes the binding and
installs the verified credential. `olivares license connect status` shows the binding without calling the service.

The server needs a route to the licensing service for activation (`https://licenses.olivares.ai`; `--endpoint` names
another origin at the first run, and the data directory keeps it). Once activated, a self-serve Engineer or Business server renews its 72-hour lease every 12 hours and at each start while reachable, and `olivares upgrade`, `apt-refresh`, and `dnf-refresh` call the service when you run them. Running without outbound calls to Olivares AI is available on Olivares AI Community or with an offline Olivares AI Enterprise contract license.

With a license installed, the licensed binary is one command away. Nothing is
reinstalled and no data moves. `olivares license install` and `olivares license status`
print the exact command for how this installation was installed. On a binary or Docker install,
the console's **Settings › Edition** view shows the same step as one button named for your license
(**Switch to Olivares AI Engineer** or **Switch to Olivares AI Business**; both editions run the
same licensed build): the engine downloads the build, verifies it, swaps it in place and restarts on
it. On a deb or rpm package install, switch from the package channel using the commands below.

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
olivares upgrade --edition engineer
```

If the engine is installed at `/usr/bin/olivares` (the single-node guide installs it there), name the file, keep the token, and restart the service:

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition engineer --target /usr/bin/olivares --data-dir /var/lib/olivares
sudo systemctl restart olivares
```

Use `--edition business` for an Olivares AI Business license.

The download token is on the **Downloads** page of the
[licensed download portal](https://licenses.olivares.ai/portal/downloads), next to these same
commands (it is not sent in email). Pass it by name, as above, so it stays out of the process
list. An installation that is connected (see above) needs no token: its own
identity fetches one. The console button on binary and Docker installs needs one of the two, the
token in the engine's own environment or this connection; with neither, the view shows the command
instead.
`--enterprise` is the older spelling of the same route and keeps working.
Later releases come the same way, with `olivares upgrade` or the console's
**Operations → Updates** page (`/updates`).

:::caution[Package installs]
On a deb, rpm, Alpine (apk) or Arch Linux package install, or any install whose engine is `/usr/bin/olivares`, this command is
refused: it exits 2 before it downloads anything. A deb or rpm install takes the licensed package from the entitled
package channel instead, after the connection above is complete:

1. Put the package repository's public key where the channel's repository file names it. It is the
   packages.olivares.ai key, fingerprint `AE27 B5B8 18C9 BCFE 485B 4D8B 155E 5EC6 550A 6EF8` (`gpg --show-keys` on
   the file prints it). On Debian and Ubuntu:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/apt/keyrings/olivares-package-repository.asc)
   ```

   On AlmaLinux 10 a host set up from the packages.olivares.ai repository already has the file;
   otherwise:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository)
   ```

2. As root, ask the licensing service for the channel's download credential and write the repository:
   `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares` on Debian and Ubuntu,
   `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares` on AlmaLinux 10. The
   credential is valid for 24 hours: run the command again before a later package update. Without a connection it ends `not_bound`.
3. Install the licensed package: `sudo apt-get update && sudo apt-get install olivares-business` (it replaces `olivares`) or
   `sudo dnf swap olivares olivares-business && sudo systemctl enable --now olivares` (which starts the service and keeps
   it enabled across reboots after the swap). One build serves an Engineer and a Business license. Your data directory
   and configuration stay. The first start after switching packages can take several minutes while the server migrates
   its store; wait for it to come up rather than restarting the service.
4. Keep routine OS updates clean after the switch. The download credential written by `apt-refresh` or `dnf-refresh`
   expires after 24 hours; leaving the channel file behind causes `apt-get update`, `unattended-upgrades`, or
   `dnf upgrade` to receive HTTP `401` the next day. Remove it once `olivares-business` is installed:

   On Debian and Ubuntu:

   ```sh
   sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   On AlmaLinux 10:

   ```sh
   sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   To take a later paid package update, run `apt-refresh` or `dnf-refresh` again, install the update, and remove the
   channel file again.

On Windows WSL 2, activate first from Windows PowerShell (`Get-Content -Raw olivares-license.key | wsl.exe -d Olivares -u root -- olivares license install --data-dir /var/lib/olivares -`, `wsl.exe -d Olivares -u root -- olivares license connect start --data-dir /var/lib/olivares --business-id <id> --holder-id <id> --license-id <id>`, then `wsl.exe -d Olivares -u root -- systemctl kill --signal=HUP olivares`), then switch the package from the same PowerShell. The first command fetches the key with Windows' own `curl.exe`, so it needs nothing from the Linux environment, checks its SHA-256 there and puts it in place; the second runs `apt-refresh` and installs `olivares-business`; the third removes the 24-hour channel files. `--exec` hands each command to the Linux environment unchanged, so a step that fails leaves a non-zero `$LASTEXITCODE`:

```powershell
curl.exe --proto =https --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | wsl.exe -d Olivares -u root --exec sh -c 'set -f; t=$(mktemp) || exit 1; tr -d \\r >$t && printf %s\\040\\040%s\\n d78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3 $t | sha256sum -c - && install -D -m 0644 $t /etc/apt/keyrings/olivares-package-repository.asc.new && mv -f /etc/apt/keyrings/olivares-package-repository.asc.new /etc/apt/keyrings/olivares-package-repository.asc; rc=$?; rm -f $t /etc/apt/keyrings/olivares-package-repository.asc.new; exit $rc'
wsl.exe -d Olivares -u root --exec sh -c 'olivares license connect apt-refresh --data-dir /var/lib/olivares && apt-get update && apt-get install -y olivares-business'
wsl.exe -d Olivares -u root --exec rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
```

`zypper` is not supported for the paid switch in 1.0.0<!-- release-fixed -->; use the `--target /usr/bin/olivares` command below.

On Alpine (apk), Arch Linux, or `zypper` (replacing `business` with `engineer` for an Engineer license):
`sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition business --target /usr/bin/olivares --data-dir /var/lib/olivares`,
then restart (`sudo systemctl restart olivares`, or `sudo rc-service olivares restart` on Alpine OpenRC).
The package database then no longer matches that file, and a later package upgrade puts the
Olivares AI Community build back: run the command again after it. `--check` still shows the plan.

On Olivares AI Server 1.0.0<!-- release-fixed -->, the edition switch is done with us: write to `enterprise@olivares.ai` with your order number after connecting the server above.
:::

:::danger[Package updates overwrite the fallback binary with Community]
Using `--target /usr/bin/olivares` on a package-managed host leaves the `olivares` Community package installed in the package database. The next package update (including automatic `unattended-upgrades`, `apt-get upgrade`, or `dnf upgrade`) silently replaces `/usr/bin/olivares` with the Olivares AI Community binary and stops Engineer and Business capabilities until you swap again or switch to the `olivares-business` package. On Debian and Ubuntu, hold the Community package with `sudo apt-mark hold olivares` (and run `sudo apt-mark unhold olivares` before installing `olivares-business`); on AlmaLinux 10, install the versionlock plugin and lock it with `sudo dnf install -y 'dnf-command(versionlock)' && sudo dnf versionlock add olivares` (and run `sudo dnf versionlock delete olivares` before swapping to `olivares-business`).
:::

:::note[Olivares AI Business and the commercial artifact channel]
The flags `--edition engineer`, `--edition business` and `--enterprise` select the commercial artifact channel. The installed license determines which capabilities the licensed build serves.
The three editions are Olivares AI Community, Olivares AI Engineer and Olivares AI Business. With Olivares AI Enterprise, a company agrees by contract on the capabilities and service it needs on top of Olivares AI Business.
Olivares AI Business
includes Regulated Operations, AI Runtime Security, Compliance Packs, and Identity & Scale in
one subscription. Each family can be enabled or disabled; none is sold separately, and an
Olivares AI Engineer license does not enable them.
:::

It fetches the signed commercial build for your platform, **verifies the signature
offline**, a tampered artifact aborts the upgrade with the running binary untouched, and
swaps it in atomically, keeping a backup of the previous one. The licensed build has the same version
number as Olivares AI Community, so this also works when you already run that version. `--check` first if
you want to see the plan without taking it; it names the move as `edition: community -> enterprise`:

```sh
olivares upgrade --edition business --check
```

Restart the service. With an Olivares AI Business license, turn the modules on (`starter`, `regulated`, or `full`):

```sh
olivares enterprise enable <preset>
```

The command and the preset names are what the commercial binary accepts. The presets are
not editions and do not map one to one to the four Olivares AI Business capability families.
Activation is governed and audited: it shows you a diff first, and stages any module that
needs a secret or a review rather than half-enabling it. `olivares enterprise status` reports
what is active. These commands exist **only in the commercial binary**, if
`olivares enterprise` is not a command, you are still running the Olivares AI Community build and the
swap above has not happened yet.

The console does the same for each family: the **Settings › Edition** view lists every family
with how many of its modules are on. **Turn on** shows the same diff before it applies, and
**Turn off** names the modules that stop. A family your license does not include keeps
**Turn on** disabled and says so: *This license does not include* the family. The engine checks
the license again on every turn-on, from the console or the CLI, so a lapsed or missing
license cannot turn a family on.

:::caution[Back up before the swap]
The swap replaces a binary, not your data, but take the backup anyway, the same one
[Upgrade and roll back](/how-to/upgrade-and-rollback/) asks for. That page also covers
going back to the previous binary.
:::

### Docker and Compose

The public `docker.io/olivaresai/olivares` image is Olivares AI Community.

Install the license and connect the container inside it before switching. With Docker Compose, from the root of your clone of `olivaresai/olivares` (as `olivares.ai/download` sets it up):

```sh
cat olivares-license.key | docker compose -f deploy/compose/docker-compose.yml exec -T olivares olivares license install --data-dir /var/lib/olivares -
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
docker compose -f deploy/compose/docker-compose.yml kill -s HUP olivares
```

With standalone `docker run --name olivares` (if your container has another name, use that name or the ID from `docker ps`):

```sh
cat olivares-license.key | docker exec -i olivares olivares license install --data-dir /var/lib/olivares -
docker exec olivares olivares license connect start --data-dir /var/lib/olivares \
  --business-id <id> --holder-id <id> --license-id <id>
docker kill -s HUP olivares
```

Approve the fingerprint in the customer portal, run `connect start` a second time to finish the binding, and send `HUP` again (as in section 1 and above).

In a container, `olivares upgrade` installs the release into the data volume, not into the image, so
recreating the container starts it again. This applies the licensed release when it is newer
than the image or has the same version (`--check` names the move as `edition: community -> enterprise`);
building the image yourself, as described below, is the alternative. With the license installed (section 1)
and the container connected, run the upgrade in the running container and restart it (use `--edition engineer` for an Engineer license or `--edition business` for a Business license). The token comes from the portal's Downloads
page; pass it by name so it stays out of the process list. The console's **Switch to Olivares AI Engineer**
or **Switch to Olivares AI Business** button does the same and restarts the container's engine itself:

Docker Compose (from the root of your clone of `olivaresai/olivares`, as `olivares.ai/download` sets it up):

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
docker compose -f deploy/compose/docker-compose.yml exec -e OLIVARES_UPGRADE_TOKEN olivares olivares upgrade --edition business --yes
docker compose -f deploy/compose/docker-compose.yml restart olivares
```

Standalone Docker (`docker run --name olivares`):

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
docker exec -e OLIVARES_UPGRADE_TOKEN olivares olivares upgrade --edition business --yes
docker restart olivares
```

The release is kept in `ota/` under the data directory (`/var/lib/olivares/ota` in the
shipped image) together with the signed manifest and artifact it was verified from. The
image binary starts that release when it is newer than the image, or the same version
built differently (an Olivares AI Community image of the version you applied as the licensed build). Nothing in
the volume is trusted on its own. A start checks the manifest's signature against the OTA
key embedded in the image, checks the artifact against the digest the manifest signs,
unpacks the binary from it and rewrites the applied binary if it differs. Unpacking takes
about a second, so the proof is kept in the container's temporary directory (the shipped
Compose file mounts a `tmpfs` there), not in the volume: later commands, the Compose
health probe included, check the signature and the version and reuse the proof while the
manifest and the applied binary are exactly as proved. A recreate empties it and the next
start proves again. Without a writable temporary directory every command proves in full.
If the image is newer than the applied release, for example after you pull a new image,
the image runs and the start log says so; run the upgrade again to apply a newer release.
Evidence that does not verify is ignored with a message and the image runs.
`docker compose -f deploy/compose/docker-compose.yml exec olivares olivares ...` and `docker exec olivares olivares ...` run the applied release too. The volume keeps
no backup of the previous binary: a start rebuilds the applied binary from its evidence, so
a backup would not roll anything back. To return to the image's binary, remove `ota/`.
This needs a build with an embedded OTA key, which every published image has, and a data
volume that allows executing files (a named volume does; on a `noexec` mount
`olivares serve` stops and says why instead of silently running the image's binary).

You can also build the image yourself instead. Download the **same version and Linux
architecture** of the licensed binary through the
[licensed download portal](https://licenses.olivares.ai/portal), and verify its signature
and checksum using the download's instructions. Then layer that verified binary onto the
matching Olivares AI Community runtime image on your own host. In a directory containing the verified
binary named `olivares`, use this `Dockerfile`:

```dockerfile
ARG COMMUNITY_IMAGE
FROM ${COMMUNITY_IMAGE}
COPY olivares /usr/local/bin/olivares
```

Build with the digest of the Olivares AI Community image for that version, verified as in
[Verify a release](/how-to/verify-a-release/). The result keeps that image's non-root
user, entrypoint and ports, so the `Dockerfile` needs no `USER` line:

```sh
chmod 0755 olivares
docker build --build-arg COMMUNITY_IMAGE=docker.io/olivaresai/olivares@sha256:<digest> \
  --tag olivares-business-local:X.Y .
```

Keep this image private and retain the commercial license and notices supplied with
the download. Do not put your license file or download token into the build context.
Set your Compose service's `image` to `olivares-business-local:X.Y`, then recreate
that service with `docker compose -f deploy/compose/docker-compose.yml up -d --no-deps --force-recreate olivares`. For
standalone Docker, recreate the container with this image and the same volume and
arguments. Keep the data volume: do not use `down --volumes`.

Check **Settings › Edition** after the restart: it shows your licensed edition (**Olivares AI Engineer** or **Olivares AI Business**) and **Active on this server**, and
the installed license remains in the data volume. Olivares AI Enterprise contracts use this
commercial build too; any contract-specific artifact follows its download instructions.

## Removing a license

```sh
sudo olivares license uninstall --data-dir /var/lib/olivares --yes
```

It deletes `<data-dir>/license.key` and reports what it removed. Like `install`, it refuses
while it can see an `OLIVARES_LICENSE*` override (the file is not what is in effect, so
removing it would change nothing) and with the same blind spot: a flag passed to a
separately running engine is invisible to it. This is the offline half of the console's own
`DELETE /v1/console/license`.

Removing the license does **not** disable anything you were running. It withdraws the
attestation; the commercial binary keeps behaving as the commercial binary until you swap it
back.

## What is *not* on this page

- **Issuing licenses** (`license keygen` / `sign`) is the vendor side of the same command.
  You do not need it as a customer.
- **What each plan contains** lives in the pricing pages, not here.
- **How the model works**, why a subscription is access to artifacts rather than a switch,
  is [Open core and licensing](/explanation/open-core-and-licensing/).
