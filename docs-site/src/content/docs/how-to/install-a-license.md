---
title: Install a license and move to Olivares AI Engineer or Olivares AI Business
description: >-
  Where a purchased license goes, how to install it without restarting the engine,
  how to check what is installed, and the in-place swap from Olivares AI Community to Olivares AI Engineer or Olivares AI Business.
  Verification is offline Ed25519: no network call establishes entitlement.
---

You bought a plan and received a license. This page is what to do with it: where the file
goes, how to apply it to a running engine, how to read what is installed, and, if you
bought an Olivares AI Engineer or Olivares AI Business plan, how to swap the Olivares AI Community binary for the licensed one
without reinstalling anything.

:::note[The license, not the binary, turns the commercial capabilities on]
**The licensed build (Olivares AI Engineer and Olivares AI Business are one build) runs a
commercial capability only while a valid license whose grants include it is installed.** It checks the license offline, on the machine, each time. With no
license, or an expired or revoked one, that capability's new work answers
`403 edition_required`; reading, verifying and exporting your data keep working, and no
license caps user accounts: self-hosted users are unlimited in every tier. The Olivares AI Community
binary never reads a license to turn anything on or off.

**A live license grants access to commercial artifacts.** Offline bundle installation (`olivares upgrade --bundle`) requires the Olivares AI Enterprise binary. Olivares AI Enterprise installs a signed Olivares AI Community bundle without a license; a commercial bundle requires a live license, verified offline. Olivares AI Community, Olivares AI Engineer and Olivares AI Business support `--bundle --check` without reading a license or installing the bundle.
:::

## What you received

| You bought | What arrives | What you do with it |
|---|---|---|
| Olivares AI Community | nothing to install | already running: nothing on this page applies |
| Olivares AI Engineer, self-hosted | a **license file** and a **download token** | install the license, then swap to the licensed binary |
| Olivares AI Business (including deployments under an Olivares AI Enterprise contract), self-hosted | a **license file** and a **download token** | install the license, then swap to the licensed binary |

The license is a single signed blob. Save it as a file (`customer.license`, any name) and
keep the download token from the same email: they are used at different steps and only the
license is installed.

## Verify without installing

Read the credential from its file to keep it out of the process arguments and shell history:

```sh
olivares license verify --file ./customer.license
```

Verification reports the signed claims and current status without installing or changing the
license. To read it from standard input instead:

```sh
olivares license verify - < ./customer.license
```

## 1 · Install the license

```sh
sudo olivares license install ./customer.license --data-dir /var/lib/olivares
```

On a deb or rpm install the data directory `/var/lib/olivares` belongs to the service account `olivares`, and no other account can read it: run the commands on this page with `sudo`. What they write there is handed to that account, as the engine's own files are. Run by any other account, they refuse before they read anything and name the two commands that work. To run them as the service account instead, give the license on standard input: `sudo -u olivares olivares license install - --data-dir /var/lib/olivares < ./customer.license`.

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

A running engine picks the new license up in place. Any one of these does it:

```sh
sudo systemctl reload olivares                # a package install: its unit signals the engine
kill -HUP "$(pidof olivares)"                 # an engine you started yourself
curl -X POST .../v1/console/runtime/reload    # the API half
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
sealed to that machine and that deployment. The server renews it every 12 hours while it can reach
the license service, and it keeps its edition until the lease it holds ends. The license service
can end the lease at once: when it refuses a renewal because this server may no longer hold the
lease, the edition ends at that renewal, and the hours left do not count.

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
move an installation to that build. The build comes by one of two routes. A binary or container
install uses the download token from your license email (below). A package install and the Olivares AI Server image use
the connection of this server to your purchase, which the next part describes; an installation
that is connected needs no token either.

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

The server needs a route to the licensing service for this (`https://licenses.olivares.ai`; `--endpoint` names
another origin at the first run, and the data directory keeps it). The connection is made only by the commands on
this page and never at boot. An offline or air-gapped edition change is an Olivares AI Enterprise matter by contract.

With a license installed, the licensed binary is one command away. Nothing is
reinstalled and no data moves. `olivares license install` and `olivares license status`
print the exact command for how this installation was installed, and the console's
**Settings › Edition** view shows the same step as one button, **Switch to Olivares AI Business**, for an Olivares AI Engineer license too (Olivares AI Engineer and Olivares AI Business are one build): the
engine downloads the build, verifies it, swaps it in place and restarts on it.

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>   # not needed once this installation is connected
olivares upgrade --edition engineer   # an Engineer license; use business for a Business license
```

The download token is on the **Downloads** page of the
[licensed download portal](https://licenses.olivares.ai/portal/downloads), next to these same
commands, and in your license email. Pass it by name, as above, so it stays out of the process
list. An installation that is connected (see above) needs no token: its own
identity fetches one. The console button needs one of the two, the token in the engine's own
environment or this connection; with neither, the view shows the command instead.
`--enterprise` is the older spelling of the same route and keeps working.
Later releases come the same way, with `olivares upgrade` or the console's
**Operations → Updates** page (`/updates`).

:::caution[Package installs]
On a deb, rpm, apk or AUR install the package manager owns `/usr/bin/olivares`, so this command is
refused: it exits 2 before it downloads anything. A deb or rpm install takes the licensed package from the entitled
package channel instead, after the connection above is complete:

1. As root, ask the licensing service for the channel's download credential and write the repository:
   `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares` on Debian and Ubuntu,
   `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares` on Fedora, RHEL and AlmaLinux. The package
   repository's public key must already be in place (`/etc/apt/keyrings/olivares-package-repository.asc`, or
   `/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository`). The credential is valid for 24 hours: run the command
   again before a later package update. Without a connection it ends `not_bound`.
2. Install the licensed package: `sudo apt-get install olivares-business` (it replaces `olivares`) or
   `sudo dnf swap olivares olivares-business`. One build serves an Engineer and a Business license. Your data directory
   and configuration stay.

Until the channel serves your license, the step the install command prints names the file yourself:
`sudo --preserve-env=OLIVARES_UPGRADE_TOKEN olivares upgrade --edition business --target /usr/bin/olivares --data-dir /var/lib/olivares`.
The package database then no longer matches that file, and a later package upgrade puts the
Olivares AI Community build back: run the command again after it. `--check` still shows the plan.

On the Olivares AI Server image the same connection is all you do: its edition unit refreshes the channel and swaps the
package on its own (see its install guide, "Update and edition").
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

Restart the service. With an Olivares AI Business license, turn the modules on:

```sh
olivares enterprise enable <preset>     # starter | regulated | full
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

The public `docker.io/olivaresai/olivares` image is Olivares AI Community. In a container,
`olivares upgrade` installs the release into the data volume, not into the image, so
recreating the container starts it again. This applies the licensed release when it is newer
than the image or has the same version (`--check` names the move as `edition: community -> enterprise`);
building the image yourself, as described below, is the alternative. With the license installed (section 2),
run the upgrade in the running container and restart it. The token comes from the Downloads
page or your fulfilment email; pass it by name so it stays out of the process list. The console's
**Switch to Olivares AI Business** button (the same for an Olivares AI Engineer license) does the same and restarts the container's engine itself:

```sh
export OLIVARES_UPGRADE_TOKEN=<TOKEN>
docker compose exec -e OLIVARES_UPGRADE_TOKEN olivares olivares upgrade --edition business --yes
docker compose restart olivares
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
`docker compose exec olivares olivares ...` runs the applied release too. The volume keeps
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
COPY --chmod=0755 olivares /usr/local/bin/olivares
```

Build with the digest of the Olivares AI Community image for that version, verified as in
[Verify a release](/how-to/verify-a-release/). The result keeps that image's non-root
user, entrypoint and ports, so the `Dockerfile` needs no `USER` line:

```sh
docker build --build-arg COMMUNITY_IMAGE=docker.io/olivaresai/olivares@sha256:<digest> \
  --tag olivares-business-local:X.Y .
```

Keep this image private and retain the commercial license and notices supplied with
the download. Do not put your license file or download token into the build context.
Set your Compose service's `image` to `olivares-business-local:X.Y`, then recreate
that service with `docker compose up -d --no-deps --force-recreate olivares`. For
standalone Docker, recreate the container with this image and the same volume and
arguments. Keep the data volume: do not use `down --volumes`.

Check **Settings › Edition** after the restart: the edition should read **Olivares AI Business** for an Olivares AI Engineer license too (one build; the license, shown separately, names your plan), and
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
- **The purchase → refund rehearsal** (sandbox fixtures, not a live card) is
  [Rehearse the commercial cycle](/how-to/rehearse-commercial-cycle/).
