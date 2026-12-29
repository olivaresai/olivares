---
title: Activate Olivares AI Engineer or Olivares AI Business
description: >-
  Move a server from Olivares AI Community to Olivares AI Engineer or Olivares AI Business with your activation key,
  from the console or from the command line, and check that it worked. What changes and what stays, what renews the
  license, how to update, move or release it, and how to return to Olivares AI Community. The license-file route for
  Olivares AI Enterprise contracts follows.
---

Your server runs Olivares AI Community, and you want Olivares AI Engineer or Olivares AI Business on it. You keep the
same server and its data. You give it your activation key; it installs the licensed build and restarts on it.

1. Buy a plan on the [pricing page](https://olivares.ai/pricing). Your activation key (`OAI-…`) arrives by email.
2. In the console, open **Settings › Edition**, paste the key and select **Activate and switch**. Or run
   `sudo olivares activate` on the server.
3. Wait until the page says that Olivares AI Engineer or Olivares AI Business is active on this server.

This page shows each step, then what changes, what renews the license, how to update, and the way back.

## What you received

| You bought | What arrives | What you do with it |
|---|---|---|
| Olivares AI Community | nothing to install | already running: nothing on this page applies |
| Olivares AI Engineer or Olivares AI Business, self-hosted | one email with your **activation key** (`OAI-…`), the license file `olivares-license.key` attached, and the link to your customer portal | [activate with your key](#activate-with-your-key); the license file is for the [license-file route](#the-license-file-route) |
| Olivares AI Business under an Olivares AI Enterprise contract | a **license file** (`olivares-license.key`) under the contract's terms | the [license-file route](#the-license-file-route) |

The activation key is only in that email, and we cannot send it again. If you lose it, open **Licenses** in your
customer portal and select **Rotate activation key**: the portal shows a new key once, and the old one stops working. The server the license is active on
keeps it, unless you also select **Also release active server**. Never pass the key on a command line or keep it in a file you do not need: the
commands below ask for it without echo.

## Activate with your key

### Before you start

- The server runs version 1.0.2<!-- release-fixed --> or later. `olivares version` says which one.
  [Update an older server](/how-to/install-from-packages/#6-upgrading) first, or use the
  [license-file route](#the-license-file-route).
- The server reaches `licenses.olivares.ai` over HTTPS. The licensed packages come from the same address.
- You are a system administrator in the console, or you can use `sudo` on the server. One of the two is enough.
- No session is in the middle of a long task. The service restarts once, and that stops the command a session is
  running.

These steps are for a server installed from the deb or rpm packages: Debian, Ubuntu, AlmaLinux, Rocky Linux, RHEL,
Fedora and openSUSE Leap. For Docker, Kubernetes, Olivares AI Server, Alpine, Arch Linux or a binary that you
installed yourself, see [Other kinds of installation](#other-kinds-of-installation).

### From the console

1. Sign in as a system administrator and open **Settings › Edition**.
2. Paste the key under **Activate with your activation key** and select **Activate and switch**. When your
   organization requires a step-up confirmation, the console asks for it here.

   <img class="light:sl-hidden" src="/console/activation-key-dark.png" alt="The Edition page of an Olivares AI Community server: the activation key is pasted in its field, shown as dots, next to the Activate and switch button.">
   <img class="dark:sl-hidden" src="/console/activation-key-light.png" alt="The Edition page of an Olivares AI Community server: the activation key is pasted in its field, shown as dots, next to the Activate and switch button.">

3. Leave the page open. It shows each step while the server verifies the license, installs the package and restarts
   the service. The page connects again by itself. The first start can take several minutes while the server prepares
   its store: wait for it, and do not restart the service.

   <img class="light:sl-hidden" src="/console/activation-progress-dark.png" alt="The same page during the switch: Restarting service, reconnecting, with a note that the page continues when the server answers.">
   <img class="dark:sl-hidden" src="/console/activation-progress-light.png" alt="The same page during the switch: Restarting service, reconnecting, with a note that the page continues when the server answers.">

4. The page says which edition is active on this server and when the license renews next.

   <img class="light:sl-hidden" src="/console/activation-done-dark.png" alt="The Edition page after the switch: Olivares AI Engineer is active on this server, the license is valid and renews by itself, and the page lists what the plan includes.">
   <img class="dark:sl-hidden" src="/console/activation-done-light.png" alt="The Edition page after the switch: Olivares AI Engineer is active on this server, the license is valid and renews by itself, and the page lists what the plan includes.">

5. When the page also says that parts of your plan are turned off on this server, select **Turn on in Settings ›
   Modules**, turn on the ones you want and select **Apply**.
   [Modules to turn on](#modules-to-turn-on-when-you-add-the-license-later) says when each one starts.
6. With Olivares AI Business, select **Activate included capabilities** on the same page, read the list and select
   **Apply**. The page then marks the capabilities that need your input, such as a secret, before they start.

When the page shows a command instead of the progress, the `olivares-edition-switch` service is not enabled on that
server. Run the command there. It needs no key this time:

```sh
sudo olivares activate
```

### From the command line

On the server:

```sh
sudo olivares activate
```

Paste the key when the command asks for it. The key does not appear on the screen. A switch that worked prints these lines:

```text
Activation key:
Contacting https://licenses.olivares.ai...
License verified for Olivares AI Engineer (instance inst_…).
Switching package to olivares-business...
Olivares AI Engineer is active on this server.
```

`olivares-business` is the package of both editions; your license decides which one the server runs. The command
installs it at the version you run or newer, never an older one.

To give the key without typing it, `--key-file <path>` reads it from a file and `-` from standard input. The command
sends the license service this server's host name, version and a machine fingerprint, and verifies the signed license
and the package channel credential it receives before it writes anything.

### Check that it worked

```sh
sudo olivares license status --data-dir /var/lib/olivares
```

Look for these three lines:

```text
"licensed_edition": "engineer",
"renewed_by": "service",
"status": "valid",
```

Under `key_activation`, the output also gives the end of the current lease and the next renewal. **Settings › Edition**
shows the edition and the next renewal too.

### If the switch does not finish

Exit code `0` means that the license is in place on this server. When the licensed build still has to follow, the
output names the next step. A switch that fails ends with another exit code and the reason; the license stays in place,
and `sudo olivares activate` needs no key the next time.

After these two answers the server is as it was before:

| The command says | Exit code | What to do |
|---|---|---|
| `The license service refused the key (invalid_key)` | `2` | Copy the whole key from the email again, `OAI-` included. If someone rotated it, use the new one from your customer portal. |
| `Could not reach https://licenses.olivares.ai` | `6` | Allow the server to reach that address over HTTPS, then run the command again. |

When the license is already active on another server, `activate` changes nothing and says so: release it there, or
move it here with `--transfer` ([Move the license to another server](#move-the-license-to-another-server)).

## What changes and what stays

| | After the switch |
|---|---|
| People, roles and sign-ins | Stay. Nobody has to sign in again. |
| Sessions | Stay in the list with their messages. A session that was working stops its command; send it a message to go on. |
| Folders, files, providers and settings | Stay. The data directory is still `/var/lib/olivares`, and the configuration `/etc/olivares/olivares.env`. |
| Capabilities | Olivares AI Engineer adds, among others, the cockpit, the access map, guardrails, skills, knowledge, managed MCP servers, usage and limits, and webhooks. Olivares AI Business adds to those directories and single sign-on, departments, compliance and reporting, and fleet deployment. The [pricing page](https://olivares.ai/pricing) has the full list. |
| The program | The package `olivares-business` takes the place of `olivares`. The command and the service are still called `olivares`. |
| Updates | Come from the licensed package channel, with the same package manager. |
| Before the switch | The server keeps a copy of its SQLite database in `/var/lib/olivares/backups/pre-upgrade/`. |

:::note[The license, not the binary, turns the commercial capabilities on]
**The licensed build (Olivares AI Engineer and Olivares AI Business are one build) runs a
commercial capability only while a valid license whose grants include it is installed.** It verifies
the license signature locally on the machine; self-serve Olivares AI Engineer and Olivares AI Business
servers also renew a 72-hour online activation lease with `licenses.olivares.ai` about every 12 hours and
when the engine starts ([What renews the license](#what-renews-the-license)), and `olivares activate`,
`olivares deactivate`, `olivares upgrade`, `apt-refresh`, and `dnf-refresh` contact the service when you run
them. To run paid capabilities with no outbound calls to Olivares AI, use an
offline Olivares AI Enterprise contract license. With no
license, or an expired or revoked one, that capability's new work answers
`403 edition_required`; reading, verifying and exporting your data keep working, and no
license caps user accounts: self-hosted users are unlimited in every tier. The Olivares AI Community
binary never calls Olivares AI and never reads a license to turn anything on or off.

**A live license grants access to commercial artifacts.** Offline bundle installation (`olivares upgrade --bundle`) requires the Olivares AI Enterprise binary. Olivares AI Enterprise installs a signed Olivares AI Community bundle without a license; a commercial bundle requires a live license, verified offline. Olivares AI Community, Olivares AI Engineer and Olivares AI Business support `--bundle --check` without reading a license or installing the bundle.
:::

If you converted a SQLite store first created on Olivares AI Community, see [Channels, Inbox and Handoffs after converting from Community](#channels-inbox-and-handoffs-after-converting-from-community), which covers the two local key files.

## Modules to turn on when you add the license later

A server turns on the modules of its edition by itself: at its first start when the license is already there and, for
a server first installed without one, such as an Olivares AI Community server you activate later, when it takes the
license, by `olivares activate`, a reload or a restart. It does so once for each edition and only adds modules. A
module you turn off afterwards stays off through restarts and renewals.

Some can still be off: a server that already had its license on 1.0.5<!-- release-fixed --> or earlier keeps the selection an
administrator had changed, and `eventing` (webhooks; Channels, Inbox and Handoffs need it too) waits for the next start
when a session is running. While a module is off, the console does not show its pages.

Sign the CLI in to the server as an administrator and list the modules; `off` under `RUNNING` marks the ones that are
off:

```sh
olivares login
olivares modules ls
```

Turn on the ones you want, one name at a time. For these four:

```sh
olivares modules on capabilities
olivares modules on claude-policy
olivares modules on skills
olivares modules on eventing
```

In the console, open **Settings › Modules**, turn them on together and apply the change once.

Turn `eventing` on last. With no session running, the server then restarts itself once. With a session running, nothing
stops: the change is saved, the command ends with an error that says so, and `eventing` starts the next time the server
starts. Sessions receive the packs of Skills only after a start with `skills` on: if `eventing` was already on, restart
the service yourself when no session is running.

## What renews the license

A server activated with its key holds a 72-hour lease, sealed to that machine and that deployment. It renews the
lease itself with the license service about every 12 hours, and when the engine starts (a start asks the license
service at most once in 15 minutes). Each renewal also renews the package channel credential and rewrites the channel
files under `/etc/apt`, `/etc/yum.repos.d` or `/etc/zypp`. A renewed subscription reaches the server that way.

There is nothing to do. You never install a new license file, reinstall, restart the engine for the license, run
`license connect apt-refresh` or `dnf-refresh`, or remove the channel files `olivares activate` wrote: those
files say `olivares deactivate` removes them, and the package manager needs them for paid updates.

While the license service cannot be reached, the server keeps its edition until the lease it holds ends, and
retries. When the service refuses a renewal because this server may no longer hold the license, the edition ends at
that renewal, and the hours left do not count; stored data stays readable.
[Check what is installed](#2--check-what-is-installed) lists what `status` and **Settings › Edition** then say.

## Update to a later version

A deb or rpm install takes paid updates with its package manager, from the licensed channel that `olivares activate`
configured and the server keeps renewed, as it takes the operating system's own updates:

```sh
sudo apt-get update && sudo apt-get install --only-upgrade olivares-business
```

```sh
sudo dnf upgrade 'olivares*'
```

```sh
sudo zypper --non-interactive update olivares-business
```

The first line is for Debian and Ubuntu, the second for AlmaLinux, Rocky Linux, RHEL and Fedora, the third for
openSUSE Leap. The pattern on the second line takes `olivares-business` and, on a server with the SELinux targeted
policy, `olivares-selinux`. The upgrade restarts a service that was running, on the new version, after a pre-migration
snapshot, and leaves a stopped one stopped; `systemctl status olivares` shows the restart. `olivares upgrade` refuses
on a package install (exit 2): `/usr/bin/olivares` belongs to the package manager. On a binary or container install,
`olivares upgrade --edition business` takes the update, with the activation's own credential and no download token.

No update installs itself on a system as shipped, a security release included. To turn that on, see
[Automatic updates](/how-to/install-from-packages/#automatic-updates).

The licensed package channel keeps the current release and the one before it. The earlier release is left out when it
must no longer be offered. To go back to it, use the line for your system, in the same order as above:

```sh
sudo apt-get install --allow-downgrades olivares-business=<previous-version>
```

```sh
sudo dnf downgrade olivares-business-<previous-version>
```

```sh
sudo zypper install --oldpackage olivares-business=<previous-version>
```

The older release does not start on a database that a later one has migrated. Once it is installed, restore the backup
from before the upgrade, as [Rolling back](/how-to/upgrade-and-rollback/#rolling-back) describes. These steps are not
for Olivares AI Server, which has its own recovery procedure.

## Move the license to another server

A license is active on one server at a time.

1. On the server that holds it, release it. The command asks for the activation key:

   ```sh
   sudo olivares deactivate
   ```

   It frees the license at the license service without counting as a transfer, and only when the service confirms the
   release does it remove this server's license, package channel credential, activation state and channel files. The
   `olivares-business` package stays installed and the server keeps running with Olivares AI Community features;
   every stored record stays readable, exportable and removable.
2. On the new server, [activate with your key](#activate-with-your-key).

When the old server is gone, or cannot reach the license service, move the license from the new server:

```sh
sudo olivares activate --transfer
```

A license moves this way at most 3 times in 30 days. The old server stops using the paid edition at its next start or
renewal that reaches the license service, and at the latest when its lease ends, 72 hours after its last renewal. In
the console, the same refusal offers **Transfer to this server**. When the limit is reached, release the license on the
server that holds it with `sudo olivares deactivate`, or write to support.

Both key-activated servers (`olivares activate`) and servers connected by the license-file route
(`license connect start`) can be released in your customer portal: **Licenses** names every server holding the license
and offers **Release this server** (for an owner or admin; releasing a key-activated server requires a fresh sign-in
within 10 minutes). A portal release does not count against the 3-in-30-days `--transfer` limit.

## Return to Olivares AI Community

On the server, in this order. No data is deleted.

1. Release the license. The command asks for the activation key:

   ```sh
   sudo olivares deactivate
   ```

2. With Olivares AI Business, turn off the add-ons that you turned on yourself, those of **Activate included
   capabilities** too. Olivares AI Community does not start while one of them is on. This command needs no license:

   ```sh
   sudo olivares enterprise disable full --data-dir /var/lib/olivares --yes
   ```

3. Install the Olivares AI Community package at the same version, from the public package repository the server was
   installed from. The package manager says that it removes `olivares-business` and installs `olivares`: that is the
   exchange, so confirm it. Afterwards, `olivares version` says `Community`.

   On Debian and Ubuntu:

   ```sh
   sudo apt-get install olivares="$(dpkg-query -W -f='${Version}' olivares-business)" && sudo systemctl enable --now olivares
   ```

   On AlmaLinux, Rocky Linux, RHEL and Fedora:

   ```sh
   sudo dnf swap olivares-business "olivares = $(rpm -q --qf '%{VERSION}' olivares-business)" && sudo systemctl enable --now olivares
   ```

   On openSUSE Leap:

   ```sh
   sudo zypper install --force-resolution "olivares=$(rpm -q --qf '%{VERSION}' olivares-business)" && sudo systemctl enable --now olivares
   ```

On an openSUSE Leap server that was installed from the release files and has no public repository, remove
the paid package with `sudo zypper remove olivares-business` and install the verified `olivares` release `.rpm` at the
same version ([Install from packages](/how-to/install-from-packages/)). The data directory and configuration stay. On
openSUSE Leap, `zypper` first saves an `/etc/olivares/olivares.env` that you changed as
`/etc/olivares/olivares.env.rpmsave`, and the `olivares` package moves it back; if it is still there afterwards, copy
your settings from it. To activate again later, run `sudo olivares activate`, which turns the license's default add-ons
on again.

`sudo olivares deactivate` (above), or `sudo olivares license uninstall --data-dir /var/lib/olivares --yes` on the
license-file route, is the way back: the server keeps running with Olivares AI Community features, and the paid routes
answer `403 edition_required` to a create or a change while your data stays where it is. Both commands turn off the
add-ons the license turned on (`licensed-defaults`) automatically and journal the release to the audit log at the next
start. If `/etc/olivares/olivares.env` sets `OLIVARES_LICENSE` or `OLIVARES_LICENSE_PATH`, `olivares license uninstall`
refuses until you remove that line.

While the server still runs the licensed build, a page of the paid edition that stores data opens at its own address: it
names the edition, shows what is stored and lets you delete it. A page that only computes its answer, such as the access
map, shows the name of its edition alone.

Any add-on you enabled, promoted or configured by hand stays on, and Olivares AI Community refuses to start while one of
them is configured, so that nobody believes a protection is in force when it is not. The refusal names each add-on,
where it is set (the environment, `/etc/olivares/olivares.env` or the activation manifest), and the exact
`sudo olivares enterprise disable <add-on> --data-dir /var/lib/olivares --yes` command to turn it off (or
`sudo olivares enterprise disable full --data-dir /var/lib/olivares --yes` to turn off all five self-serve packs,
including hand-enabled self-serve add-ons, not Enterprise-pack add-ons). That command needs no license, keeps staged
configuration, and finishes in seconds without stopping the service or starting an engine; if interrupted mid-write, the
manifest stays readable by the service. The Olivares AI Community binary has `olivares enterprise disable` too, so an
add-on still on after the package swap is turned off with the binary the server then has. There it takes the add-on
keys the refusal names, or `full`, which turns off every add-on in the activation manifest, Enterprise-pack add-ons
included; it takes no preset or pack names (a name that is not on is reported as `not on`), and it never turns
anything on.

On Olivares AI Server, `sudo systemctl start olivares-edition.service` performs the swap back after the license is
removed, refusing before replacing `olivares-business` if `/etc/olivares/olivares.env` still sets a license variable, if
any operator-enabled add-on is still active, or if the public repository offers only an older Community release.

## Uninstall

Release the license first (`sudo olivares deactivate`, or `sudo olivares license uninstall --data-dir /var/lib/olivares --yes`
on the license-file route, removing `OLIVARES_LICENSE` or `OLIVARES_LICENSE_PATH` from `/etc/olivares/olivares.env`
first if set), so another server can take it without a transfer and the add-ons the license turned on are turned off
automatically. If you enabled any add-ons by hand, turn them off with
`sudo olivares enterprise disable <add-on> --data-dir /var/lib/olivares --yes` (finishes in seconds) so the Olivares AI
Community package starts on the kept data if you install it later. Then remove the package:
`sudo apt-get remove olivares-business` on Debian and Ubuntu, `sudo dnf remove olivares-business` on AlmaLinux, Rocky
Linux, RHEL and Fedora, `sudo zypper remove olivares-business` on openSUSE Leap. As for Olivares AI Community, removing
the package keeps `/var/lib/olivares`, its configuration, audit ledger and keys, and stops and disables the service;
[Uninstall or migrate without guessing paths](/how-to/install-from-packages/#7-uninstall-or-migrate-without-guessing-paths)
erases them when that is the intent; on the rpm systems (including openSUSE Leap) a configuration file you changed is
kept as `/etc/olivares/olivares.env.rpmsave`. Installing the package again later puts that file back, and enables and
starts the service on the data that was kept, as on a first install. On Debian and Ubuntu a service you had
disabled stays disabled, and stopped if it was not running, until you purge the package; on the rpm systems the removal
ends that choice, as for every package there.

## Other kinds of installation

The key and the license are the same everywhere. What differs is how the licensed build reaches the server.

- **Alpine (apk) and Arch Linux packages**: neither has a licensed package. `sudo olivares activate` stores the
  license and stops with `No supported package manager (apt, dnf, zypper) detected.`, and `olivares upgrade` refuses
  with or without `--target` (exit 2) while the `olivares` package owns `/usr/bin/olivares`. The licensed Linux archive
  (`olivares_<version>_linux_<arch>.tar.gz`) contains only the `olivares` binary and the license and documentation
  files (it does not include `scripts/install-service.sh`). Remove the package and run the licensed binary at a path no
  package owns, under a system service running as `olivares:olivares` so it can open the kept data directory
  (`/var/lib/olivares`, mode `0750`, owned by `olivares:olivares`, with all data, keys, and license files inside it
  owned by `olivares:olivares`) and configuration (`/etc/olivares/olivares.env`, mode `0640`, owned by
  `root:olivares`):
  1. Prepare and remove the package:
     - **Alpine** (as root, or with `sudo` where installed): `apk del olivares` also purges runtime dependencies that
       were installed only for `olivares`, so mark them explicitly installed first, then remove the package:
       `apk add git passt bubblewrap nodejs && apk del olivares`. This stops the service, removes it from the `default`
       runlevel, and deletes `/usr/bin/olivares`, `/etc/init.d/olivares`, and `/usr/lib/olivares/openrc-load-env.sh`.
     - **Arch Linux**: save an adapted copy of the packaged hardened systemd unit before removing `olivares` (`pacman -R`
       keeps `git`, `passt`, and `bubblewrap`):
       `sudo sed 's|/usr/bin/olivares|/usr/local/bin/olivares|g' /usr/lib/systemd/system/olivares.service | sudo tee /etc/olivares/olivares.service.licensed >/dev/null && sudo pacman -R olivares`.
       This stops and disables `olivares.service` and deletes `/usr/bin/olivares` and
       `/usr/lib/systemd/system/olivares.service`.
     Both keep `/var/lib/olivares` (`0750`, `olivares:olivares`), `/etc/olivares/olivares.env` (`0640`,
     `root:olivares`), `/var/lib/olivares/install-manifest.json` (`0640`, `root:olivares`), the `olivares` service
     account, and (on Alpine) `/var/log/olivares.log` (`0640`, `olivares:olivares`).
  2. Download the licensed Linux archive (`olivares_<version>_linux_<arch>.tar.gz`) from your customer portal's
     **Downloads** page, unpack it, and install the `olivares` binary to `/usr/local/bin/olivares` (`0755`,
     `root:root`): `sudo install -m 0755 -o root -g root olivares /usr/local/bin/olivares` (as root on Alpine).
  3. Recreate the system service running as `olivares:olivares` and update `/var/lib/olivares/install-manifest.json`
     (keeping mode `0640` and owner `root:olivares` so `olivares doctor` recognizes the new paths):
     - **Alpine (OpenRC)**: write `/etc/init.d/olivares` (`0755`, `root:root`):

       ```sh
       #!/sbin/openrc-run
       name="Olivares AI"
       description="Olivares AI server"
       olivares_config="/etc/olivares/olivares.env"
       command="/usr/local/bin/olivares"
       command_args_base="serve --data-dir=/var/lib/olivares --listen=:8443 --grpc-listen=:8444 --checkpoint-interval=1h"
       command_args="$command_args_base"
       command_user="olivares:olivares"
       command_background=true
       pidfile="/run/olivares.pid"
       output_log="/var/log/olivares.log"
       error_log="/var/log/olivares.log"

       depend() {
         use net
         after firewall
       }

       start_pre() {
         command_args="$command_args_base"
         olivares_extra_args=
         if [ -r "$olivares_config" ]; then
           while IFS= read -r line || [ -n "$line" ]; do
             case "$line" in
               ""|"#"*) continue ;;
               *=*)
                 key=${line%%=*}
                 val=${line#*=}
                 case "$key" in ""|*[!A-Za-z0-9_]*|[0-9]*) return 1 ;; esac
                 case "$val" in
                   \"*\") val=${val#\"}; val=${val%\"} ;;
                   \'*\') val=${val#\'}; val=${val%\'} ;;
                 esac
                 if [ "$key" = OLIVARES_EXTRA_ARGS ]; then
                   olivares_extra_args=$val
                 else
                   export "${key}=${val}" || return 1
                 fi
                 ;;
               *) return 1 ;;
             esac
           done <"$olivares_config"
         fi
         set -f
         command_args="$command_args_base $olivares_extra_args"
         set +f
         checkpath -d -m 0700 -o "$command_user" /run/olivares || return 1
         checkpath -f -m 0640 -o "$command_user" /var/log/olivares.log || return 1
         export RUNTIME_DIRECTORY=/run/olivares
         return 0
       }
       ```

       Then set its permissions and update the install manifest (as root):
       `chmod 0755 /etc/init.d/olivares && tmp=$(mktemp) && sed 's|/usr/bin/olivares|/usr/local/bin/olivares|g' /var/lib/olivares/install-manifest.json > "$tmp" && install -m 0640 -o root -g olivares "$tmp" /var/lib/olivares/install-manifest.json && rm -f "$tmp"`.
     - **Arch Linux (systemd)**: install the saved unit (which keeps `User=olivares`, `Group=olivares`, and all unit
       hardening), update the install manifest, and reload systemd:

       ```sh
       sudo install -m 0644 -o root -g root /etc/olivares/olivares.service.licensed /etc/systemd/system/olivares.service && sudo rm -f /etc/olivares/olivares.service.licensed
       tmp=$(mktemp) && sudo sed -e 's|/usr/bin/olivares|/usr/local/bin/olivares|g' -e 's|/usr/lib/systemd/system/olivares.service|/etc/systemd/system/olivares.service|g' /var/lib/olivares/install-manifest.json > "$tmp" && sudo install -m 0640 -o root -g olivares "$tmp" /var/lib/olivares/install-manifest.json && rm -f "$tmp"
       sudo systemctl daemon-reload
       ```

       If you already removed `olivares` before saving the unit on Arch Linux, extract `scripts/install-service.sh` and
       `packaging/service/` from the verified Community Linux archive (`olivares_<version>_linux_amd64.tar.gz` on
       GitHub Releases, verified against `checksums.txt`) and run
       `sudo scripts/install-service.sh --system --binary /usr/local/bin/olivares`.
  4. If this server is not yet activated, run `sudo /usr/local/bin/olivares activate --data-dir /var/lib/olivares`
     (as root on Alpine without `sudo`). Passing `--data-dir /var/lib/olivares` reuses the kept directory and hands
     ownership of the license files it writes to `olivares:olivares`.
  5. Enable at boot and start the service: `rc-update add olivares default && rc-service olivares start` on Alpine (as
     root, or with `sudo`; `rc-update add` is needed because `apk del olivares` removed `olivares` from the `default`
     runlevel), or `sudo systemctl enable --now olivares` on Arch Linux. The service then runs
     `/usr/local/bin/olivares` as `olivares:olivares` and starts automatically after a reboot.
- **A binary you installed yourself** (`install.sh`): it downloads the licensed build, verifies its signature and
  swaps it in place; then restart the service (`sudo systemctl restart olivares`).
- **Docker and Compose**: run it in the container
  (`docker compose -f deploy/compose/docker-compose.yml exec olivares olivares activate`, or
  `docker exec -it olivares olivares activate`). No container restart is needed: the command restarts the server inside
  the container on the licensed build automatically (if no server process is running, it starts on the licensed build
  at the next start). The release is kept in the data volume, as [Docker and Compose](#docker-and-compose) describes.
- **Kubernetes**, with the Helm chart of Olivares AI Business: you do not run `olivares activate`. Put the key in a Secret
  and name it in `license.activationKeySecret`. The server activates on its first start, as
  [Get started on Kubernetes](/tutorials/getting-started/kubernetes/) shows.
- **Olivares AI Server**: it refreshes the licensed package channel and starts `olivares-edition.service`, which
  installs `olivares-business`. It ends with `Olivares AI Business is active on this Olivares AI Server.` (or
  Engineer). When the channel does not give the package yet, it says that the server still runs Olivares AI Community,
  why, and the next command; the license is in place, and the server tries again every six hours.

## The license-file route

Use this route for an Olivares AI Enterprise contract license, and for a server set up before 1.0.2<!-- release-fixed -->, which has no
`olivares activate`. It installs the license file, connects the server to the purchase with three identifiers from
the customer portal and the purchase owner's approval, and then switches the build. The license is a single signed
blob attached to your license email as `olivares-license.key`. Save it on your server, in the directory where you run
the commands below, as `olivares-license.key`; the download token for binary or Docker switches is shown on your
customer portal's **Downloads** page (not in the email), and only the license file is installed.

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

### Apply it to a running engine

A running engine picks the new license up in place. Use the command for your install method (systemd package, Alpine OpenRC package, a binary you started yourself, or the API):

```sh
sudo systemctl kill --signal=HUP olivares
sudo rc-service olivares restart
kill -HUP "$(pidof olivares)"
curl -X POST .../v1/console/runtime/reload
```

…or the console's own reload control. The Alpine command restarts the service; the others reload the license in place.

On a server that already runs the licensed build, the reload also turns on the modules of your edition. For `eventing`
the server restarts itself once when no session is running; with a session running, nothing stops: the other modules
turn on now and `eventing` starts the next time the server starts. Restarting the service turns them on too: see
[Modules to turn on when you add the license later](#modules-to-turn-on-when-you-add-the-license-later).

### Where the engine looks, in order

If you already inject the license some other way, know which source wins. The engine resolves,
highest first:

1. `--license <path>` on the command that starts the engine
2. `<data-dir>/license.key` on a server activated with its key (`olivares activate`), which renews
   that file itself
3. `OLIVARES_LICENSE_PATH=<path>`
4. `OLIVARES_LICENSE=<blob>`: the license inline in the environment
5. `<data-dir>/license.key` on any other server: what `license install` writes

Only `--license` outranks an activation. `olivares activate` asks the running server which license
it uses. If its service starts with `--license`, the activation is stored but not used: the command
says so, names that license file and ends with exit code 7. Remove `--license` from the command that
starts the server and restart it. You do not need the key again.

`license install` **refuses** when it can see that an override outranks the file it is about
to write: installing under one would leave a file the engine never reads, and you would see
exit 0 and no change. It says which override it found, and `--force` stages the file anyway:
the legitimate case being an override you are about to remove.

:::caution[What that refusal can and cannot see]
It reads `OLIVARES_LICENSE_PATH` and `OLIVARES_LICENSE` **from its own environment**. It
cannot see a `--license` flag given to an engine that is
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
sealed to that machine and that deployment. The server renews it about every 12 hours and when the engine starts,
while it can reach the license service ([What renews the license](#what-renews-the-license)), and it keeps its edition
until the lease it holds ends. The license service
can end the lease at once: when it refuses a renewal because this server may no longer hold the
lease, the edition ends at that renewal, and the hours left do not count. One server may hold a license at a time, and what happens on release depends on how the server was activated:

- **Activated with an activation key (`olivares activate`)**: releasing from the server (`sudo olivares deactivate`) or
  from the customer portal deactivates that server immediately. Another server can activate with the key at once, with
  no wait. The previous server stops paid capabilities at its next renewal or start that reaches the license service,
  or when its 72-hour lease ends if it stays offline.
- **Connected by the license-file route (`license connect start`)**: releasing from a reachable server frees its lease
  custody at once. Releasing in the customer portal removes the binding and marks the live instance lease as released
  without shortening it: another server can bind right away, and a server activated with `olivares activate` can
  activate at once, while a new license-file server's instance lease waits until the previous server's remaining
  72-hour lease expires. Recovering a lost key (`connect recover`) replaces the binding epoch with owner approval, and
  any live lease on the previous binding keeps blocking a different binding until it expires.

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
  **Expires** date. The renewal email of a license bought online carries no file:
  [activate this server with your key](#activate-with-your-key) before that date, and it renews the license itself.
  Under a contract, each new term is a new license file; install it before that date. From 30 days before, every administrator sees a notice saying so.

## 3 · Community → Business, in place

With an activation key, [activate with your key](#activate-with-your-key): `olivares activate` and **Settings ›
Edition** do every step of this section for you. What follows is the license-file route.

Installing a valid Olivares AI Engineer, Olivares AI Business or Olivares AI Enterprise license on an Olivares AI Community build keeps that
build running. The session cockpit and the other commercial pages appear only after
you switch this installation to the licensed build: the cockpit needs Olivares AI Engineer,
the Olivares AI Business pages need Olivares AI Business. The console's **Settings › Edition** view
names the installed license separately from the build. **Expires** is the paid term;
**Lease until**, when shown, is the separate provisional instance lease. Running in
Docker? Go to [Docker and Compose](#docker-and-compose) below.

A license file turns the commercial capabilities on only in the licensed build, and it does not
move an installation to that build. In a container, `olivares activate` does both: see
[Docker and Compose](#docker-and-compose). Every other Engineer or Business server is connected (below). A binary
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
another origin at the first run, and the data directory keeps it). Once activated, a self-serve Engineer or Business server renews its 72-hour lease about every 12 hours and when the engine starts, while reachable, and `olivares upgrade`, `apt-refresh`, and `dnf-refresh` call the service when you run them. Running without outbound calls to Olivares AI is available on Olivares AI Community or with an offline Olivares AI Enterprise contract license.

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

If the engine is installed at `/usr/bin/olivares` from the archive (the single-node guide installs it there) and no package owns that file, name the file, keep the token, and restart the service:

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
On a deb, rpm, openSUSE, Alpine (apk) or Arch Linux package install this command is refused, with or without `--target`:
it exits 2 before it downloads anything, because the next package update would put the Community build back over a
swapped file. On a package install the edition switch is a package switch. On Debian, Ubuntu, AlmaLinux 10 and openSUSE
Leap 16 the recommended way is one command,
`sudo olivares activate`: it asks for your activation key, binds this server and installs `olivares-business` at the
version of the engine you run or newer, never an older one. When the channel does not hold that version yet, it changes
nothing and says so; once the release is published, run `sudo olivares activate` again (it finishes the switch from the
stored activation and needs no key) or let the server retry when its license renews. The same command finishes a switch
that stopped for any other reason, such as an unreachable repository or a busy package manager.

To switch by hand with a license file, a deb or rpm install takes the licensed package from the entitled package
channel, after the connection above is complete:

1. Put the package repository's public key where the channel's repository file names it. It is the
   packages.olivares.ai key, fingerprint `AE27 B5B8 18C9 BCFE 485B 4D8B 155E 5EC6 550A 6EF8` (`gpg --show-keys` on
   the file prints it). On Debian and Ubuntu:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/apt/keyrings/olivares-package-repository.asc)
   ```

   On AlmaLinux, Rocky Linux, RHEL and Fedora a host set up from the packages.olivares.ai repository already has the
   file; otherwise:

   ```sh
   (t=$(mktemp) || exit 1; trap 'rm -f "$t"' EXIT; curl --proto '=https' --tlsv1.2 -fsSL -o "$t" https://packages.olivares.ai/olivares-packages.asc && { ! command -v gpg >/dev/null 2>&1 || gpg --show-keys --with-colons "$t" | grep -q '^fpr:.*:AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8:'; } && printf '%s  %s\n' 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3' "$t" | sha256sum -c - && sudo install -D -m 0644 "$t" /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository)
   ```

2. As root, ask the licensing service for the channel's download credential and write the repository:
   `sudo olivares license connect apt-refresh --data-dir /var/lib/olivares` on Debian and Ubuntu,
   `sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares` on AlmaLinux, Rocky Linux, RHEL and Fedora. The
   credential is valid for 24 hours: run the command again before a later package update. Without a connection it ends `not_bound`.
3. **If this host stores its data in PostgreSQL**, make sure `pg_dump` is installed and
   `--admin-dsn=file:<path>` is set in `OLIVARES_EXTRA_ARGS` in `/etc/olivares/olivares.env`
   before switching, so the first start of `olivares-business` can capture a pre-migration
   snapshot (see [Upgrade and roll back](/how-to/upgrade-and-rollback/)). Switching through
   the console or `sudo olivares edition-switch` checks this before calling the package
   manager and refuses cleanly if either is missing, leaving `olivares` (Community)
   installed, configured, and serving. If you run the package manager by hand without
   them, `olivares-business` is installed, PostgreSQL stays untouched and unmigrated, and
   `olivares` is left stopped with one message naming what to add before
   `sudo systemctl start olivares`.
4. Install the licensed package at the version of the engine you run or newer, never an older one; it replaces
   `olivares`. On Debian and Ubuntu:

   ```sh
   sudo apt-get update &&
   v=$(dpkg-query -W -f='${Version}' olivares) &&
   c=$(LC_ALL=C apt-cache policy olivares-business | sed -n '/Candidate: [0-9]/s/^ *Candidate: //p') &&
   if dpkg --compare-versions "$c" ge "$v"; then sudo apt-get install olivares-business="$c"; else echo "No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed." >&2; fi
   ```

   On AlmaLinux, Rocky Linux, RHEL and Fedora (the second command starts the service and keeps it enabled across
   reboots after the swap):

   ```sh
   sudo dnf swap olivares "olivares-business >= $(rpm -q --qf '%{VERSION}' olivares)" && sudo systemctl enable --now olivares
   ```

   When the channel does not hold `olivares-business` at the version of the `olivares` you run yet, nothing changes:
   apt prints the line above and dnf stops with `No match for argument: olivares-business >=` and that version. Run the
   step again once the release is published. One build serves an Engineer and a Business license. Your data directory
   and configuration stay. The first start after switching packages captures a pre-migration snapshot
   under `/var/lib/olivares/backups/pre-upgrade/` (keeping the last 3 completed snapshots) and migrates the store,
   which can take several minutes; wait for it to come up rather than restarting the service.
5. Keep routine OS updates clean after the switch. The download credential written by `apt-refresh` or `dnf-refresh`
   expires after 24 hours; leaving the channel file behind causes `apt-get update`, `unattended-upgrades`, or
   `dnf upgrade` to receive HTTP `401` the next day. Remove it once `olivares-business` is installed. This step is for
   this route only: after `olivares activate` or **Settings › Edition**, keep the channel files, which the server
   renews with its license.

   On Debian and Ubuntu:

   ```sh
   sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   On AlmaLinux, Rocky Linux, RHEL and Fedora:

   ```sh
   sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   To take a later paid package update on this route, write the channel again, install the update and remove the
   channel files again. On Debian and Ubuntu:

   ```sh
   sudo olivares license connect apt-refresh --data-dir /var/lib/olivares && sudo apt-get update && sudo apt-get install --only-upgrade olivares-business; sudo rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
   ```

   On AlmaLinux, Rocky Linux, RHEL and Fedora:

   ```sh
   sudo olivares license connect dnf-refresh --data-dir /var/lib/olivares && sudo dnf upgrade --refresh olivares-business olivares-selinux; sudo rm -f /etc/yum.repos.d/olivares-entitled.repo
   ```

   The upgrade restarts a service that was running, on the new version, after a pre-migration snapshot.

On Windows WSL 2, activate first from Windows PowerShell (`Get-Content -Raw olivares-license.key | wsl.exe -d Olivares -u root -- olivares license install --data-dir /var/lib/olivares -`, `wsl.exe -d Olivares -u root -- olivares license connect start --data-dir /var/lib/olivares --business-id <id> --holder-id <id> --license-id <id>`, then `wsl.exe -d Olivares -u root -- systemctl kill --signal=HUP olivares`), then switch the package from the same PowerShell. The first command fetches the key with Windows' own `curl.exe`, so it needs nothing from the Linux environment, checks its SHA-256 there and puts it in place; the second runs `apt-refresh` and installs `olivares-business` at the engine's version or newer, or changes nothing and says so when the channel holds only older ones; the third removes the 24-hour channel files. `--exec` hands each command to the Linux environment unchanged, so a step that fails leaves a non-zero `$LASTEXITCODE`:

```powershell
curl.exe --proto =https --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | wsl.exe -d Olivares -u root --exec sh -c 'set -f; t=$(mktemp) || exit 1; tr -d \\r >$t && printf %s\\040\\040%s\\n d78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3 $t | sha256sum -c - && install -D -m 0644 $t /etc/apt/keyrings/olivares-package-repository.asc.new && mv -f /etc/apt/keyrings/olivares-package-repository.asc.new /etc/apt/keyrings/olivares-package-repository.asc; rc=$?; rm -f $t /etc/apt/keyrings/olivares-package-repository.asc.new; exit $rc'
wsl.exe -d Olivares -u root --exec sh -c 'set -f; olivares license connect apt-refresh --data-dir /var/lib/olivares && apt-get update && v=$(dpkg-query -W -f=\${Version} olivares) && c=$(LC_ALL=C apt-cache policy olivares-business | sed -n /Candidate:.[0-9]/s/.*Candidate:.//p) && if dpkg --compare-versions ${c:-0} ge $v; then apt-get install -y olivares-business=$c; else echo No olivares-business at version $v or newer in the channel, candidate ${c:-none}: nothing was changed. >&2; exit 1; fi'
wsl.exe -d Olivares -u root --exec rm -f /etc/apt/sources.list.d/olivares-entitled.sources /etc/apt/auth.conf.d/olivares-entitled.conf
```

On openSUSE Leap 16, `sudo olivares activate` is the switch: it installs `olivares-business` through zypper.

Alpine (apk) and Arch Linux have no licensed package. There the licensed build runs from the binary archive at a path no
package owns, such as `/usr/local/bin/olivares`, under a system service running as `olivares:olivares` so it can open
the kept `/var/lib/olivares` directory (`0750`, `olivares:olivares`) and `/etc/olivares/olivares.env` (`0640`,
`root:olivares`). Because removing `olivares` deletes the packaged service unit (and on Alpine removes `olivares` from
the `default` runlevel and purges unpinned dependencies), follow the full sequence in
[Activate with your key](#activate-with-your-key): on Alpine, pin `git passt bubblewrap nodejs` before
`apk del olivares`, write `/etc/init.d/olivares`, and re-add `olivares` to `default`; on Arch Linux, save an adapted
copy of `/usr/lib/systemd/system/olivares.service` before `sudo pacman -R olivares`, install it at
`/etc/systemd/system/olivares.service`, and run `sudo systemctl enable --now olivares`.

On Olivares AI Server 1.0.0<!-- release-fixed -->, the edition switch is done with us: write to `enterprise@olivares.ai` with your order number after connecting the server above.
:::

:::caution[A package install switched with `--target` before 1.0.2<!-- release-fixed -->]
Before 1.0.2<!-- release-fixed -->, this guide switched a package install with
`olivares upgrade --edition … --target /usr/bin/olivares`. That leaves the licensed build on the file of the `olivares`
Community package, and the next package update (`unattended-upgrades`, `apt-get upgrade`, `dnf upgrade`,
`zypper update`) puts the Community build back. One command, as root, takes such a server out of that state:

```sh
sudo olivares activate
```

It installs `olivares-business` through the package manager, which replaces `olivares`; from then on package updates
keep the licensed build. It asks for your activation key unless this server is already activated with one. If you held
or locked the `olivares` package as an earlier version of this page said, release it first: `sudo apt-mark unhold
olivares` on Debian and Ubuntu, `sudo dnf versionlock delete olivares` on AlmaLinux 10.

`olivares activate` comes with 1.0.2<!-- release-fixed -->. If this server answers `unknown command "activate"`, it still
runs the older licensed build: update the `olivares` package first with the system's ordinary update
(`sudo apt-get update && sudo apt-get install olivares` on Debian and Ubuntu, `sudo dnf upgrade olivares` on
AlmaLinux 10 and Fedora, `sudo zypper update olivares` on openSUSE), then run `sudo olivares activate`.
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
you want to see the plan without taking it; it names the move as `edition: Community -> Business`:

```sh
olivares upgrade --edition business --check
```

Restart the service. It turns on the modules of your edition at that start. If one is still off, see
[Modules to turn on when you add the license later](#modules-to-turn-on-when-you-add-the-license-later).

### Turn the Business modules on

On its first start with an Olivares AI Business license, the engine turns on every module your license includes that
runs safely without your input: `olivares enterprise status` lists them as `active`, with the preset
`licensed-defaults`. To turn on more (`starter`, `regulated`, or `full`), sign the CLI in to the server first
(`olivares login`); the command then asks the engine:

```sh
olivares enterprise enable <preset>
```

The command and the preset names are what the commercial binary accepts. The presets are
not editions and do not map one to one to the four Olivares AI Business capability families.
Activation is governed and audited: it shows you a diff first, and stages any module that
needs a secret or a review rather than half-enabling it. `olivares enterprise status` reports
what is active; on the engine's host without a sign-in, name the service's data directory, as for the license
commands: `sudo olivares enterprise status --data-dir /var/lib/olivares` on a deb or rpm install.
`olivares enterprise enable` and `olivares enterprise status` exist **only in the commercial binary**: if
`olivares enterprise status` is not a command, you are still running the Olivares AI Community build and the
swap above has not happened yet. (The Community binary has only `olivares enterprise disable`, which turns add-ons
off.)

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

The public `docker.io/olivaresai/olivares` image is Olivares AI Community. You keep that image: one
command in the running container activates your license, and the container then runs the licensed
build of the same version.

```sh
docker exec -it olivares olivares activate
```

`olivares` is the container name that the `docker run` block of the install guide and the
repository's Compose file give the container. If your container has another name, use that name or
the ID that `docker ps` shows. `olivares license status` in the container prints this command with the
container's own ID. The command is the same for Compose and for `docker run`, and it works from any
folder. Paste the activation key from your license email when it asks. The key is not shown and is
not stored.

The command does these steps:

1. It activates the key with the license service and writes the license to the data volume.
2. It downloads the licensed build of the image's version, verifies its signature with the key that
   the image carries, and keeps it in `ota/` in the data volume.
3. It restarts the server in the container on the licensed build. The container keeps its ID, its data
   and its configuration.

**Settings › Edition** then shows your edition and **Active on this server**. While the server runs,
it renews the license with the license service every 12 hours (the lease lasts 72 hours).

The licensed build stays after a restart, after a recreate and after a new image (a Compose `pull`
and `up -d`, or a new `docker run` on the same volume). At each start the image verifies the licensed
build in the volume again and starts it. When the image is newer, the server first downloads the
licensed build of the new version. If it cannot (no network, or that licensed build is not published
yet), it starts the licensed build that it already has, at its older version, and the log and
**Settings › Edition** say so. It then takes the new version by itself when it is available. While
`ota/` holds a licensed build that can start, a container with an active license does not start as
Olivares AI Community.

The licensed build starts only when `ota/` belongs to the account that the engine runs as (user id
65532, unless you set another one). At each start the engine takes write access to `ota/` away from
its group and from others. If the volume does not let it, or if `ota/` belongs to another account,
the container starts the program of the public image, which is Olivares AI Community, also with an
active license. The log then has a line that starts with
`olivares: ignoring the applied release in` and names the reason:

- `it belongs to user id` or `permission denied`: `ota/` belongs to another account, or the
  engine cannot read what it holds. Make the account that the engine runs as the owner of `ota/` and of
  everything in it, with full access, or remove `ota/`, and start the container again. If you removed it,
  the server downloads the licensed build again. On a volume that shows the same owner for every file,
  use a data volume that keeps owners instead.
- `it is writable by its group or by others`: the volume does not keep file modes. Use a data
  volume that keeps them, or run the licensed image from your own registry.

To activate with no prompt, for example at the first start of a new deployment, set
`OLIVARES_ACTIVATION_KEY_FILE` to a file in the container that holds the activation key, such as a
Compose secret. At a start with no activation in the data volume, the server activates with that key
before it serves. Later starts do not use the file.

If the activation is refused, nothing changes: the data volume and the running server stay as they
were, and the command says why:

- **The key was not recognized.** Check the key in your license email. If you lost it or replaced it,
  create a new one with **Rotate activation key** under **Licenses** in your customer portal.
- **The license is active on another server.** Run `olivares deactivate` on the other server, or run
  `olivares activate --transfer` here (at most 3 transfers in 30 days).
- **The license service could not be reached.** The container needs a route to
  `https://licenses.olivares.ai`. Run the command again when it has one.
- **The licensed build of this version is not available.** The license service has no licensed build
  for the image's version yet. Run the command again later, or use the image of the latest release.
- **The data volume does not allow executing files.** The volume is mounted `noexec`. A named volume
  allows it; remount the volume without `noexec`.
- **The licensed build cannot run from the data volume.** `ota/` belongs to another account, or its
  group or others can still write to it, and the command says which. If the command cannot open
  `ota/`, it says that the data volume could not be checked. Give `ota/` to the account that the
  engine runs as, or use a data volume that keeps file modes. Then run the command again as that
  account (`docker exec` without `-u root`).

To release the license on this server, run `docker exec -it olivares olivares deactivate`. The
server then serves the Olivares AI Community capabilities, and your data stays readable. To run the
image's own build again, remove `ota/` from the data volume and restart the container.

If you converted a SQLite store first created on Olivares AI Community, see [Channels, Inbox and Handoffs after converting from Community](#channels-inbox-and-handoffs-after-converting-from-community), which covers the two local key files.

## Removing a license

```sh
sudo olivares license uninstall --data-dir /var/lib/olivares --yes
```

It deletes `<data-dir>/license.key` and reports what it removed. Like `install`, it refuses
while it can see an `OLIVARES_LICENSE*` override (the file is not what is in effect, so
removing it would change nothing) and with the same blind spot: a flag passed to a
separately running engine is invisible to it. This is the offline half of the console's own
`DELETE /v1/console/license`.

On a server activated with its key, use `sudo olivares deactivate` instead: after
`license uninstall`, the server gets its license again from the license service within about an
hour. `license uninstall` ends with exit code `7` when the license is removed but an add-on it
turned on could not be turned off.

Without the license, the server keeps running with Olivares AI Community features: the paid pages
and routes answer `403 edition_required`, and your data stays where it is. The licensed build
stays installed until you [swap it back](#return-to-olivares-ai-community).

### What your organization stored keeps holding

A restriction your organization stored under a license keeps holding when that license is
removed, expires, or a backup is restored on a server without it:

- **Folders granted under Olivares AI Engineer** stay reached only through their grants:
  people without a grant neither list, read nor write them.
- **Providers assigned under Olivares AI Business** stay reached only by the people they were
  assigned to: nobody else starts a session on them or reads them.

An administrator can still remove a stored grant, and that is one-way: the grant cannot be given
back until the license is installed again. Without the license nobody can add or change a grant or an assignment, so an administrator
of the organization has two ways out: install the license again, or lift the restriction.
The console says so where folders and providers are listed. To lift it from the command line:

```sh
olivares governance restrictions show
olivares governance restrictions lift folders --yes
```

`show` lists exactly what a lift opens, and to whom; `lift` without `--yes` prints the same
list and changes nothing. Only an administrator or owner of the organization lifts, and the
audit log records who. After a lift every folder is reached by role again, or the
organization's providers are reached as without Olivares AI Business. Installing the
edition's license restores the restriction; while that license is in force the lift is
refused, and the restriction is changed grant by grant.

## Channels, Inbox and Handoffs after converting from Community

Channels, Inbox and Handoffs need two key files in the data directory (`/var/lib/olivares` on a package install): `communication-content-keyring.json` and `communication-cursor-keyring.json`. A server first installed as Olivares AI Community does not have them. Olivares AI Engineer and Olivares AI Business create both on SQLite, at the first start with the `eventing` module on. There is nothing to create by hand. Older versions do not create them: update the server first.

**1. Turn the `eventing` module on**, in **Settings › Modules** or, signed in as an administrator, with `olivares modules on eventing`. The three modules need it. See [Modules to turn on when you add the license later](#modules-to-turn-on-when-you-add-the-license-later) for when it starts.

**2. Check the server.**

```bash
sudo olivares doctor
```

The engine needs a moment before it answers. If `livez`, `readyz` or `store` fails, wait and run `sudo olivares doctor` again; its answer about `communication-keyrings` counts only when those three pass.

`olivares doctor` must not show `communication-keyrings`. Then open Channels, send a message and read it back, and start a session.

**3. Take and verify a new backup.** It now holds both key files. Keep it: if you lose the files and have no backup of them, the messages they sealed cannot be read again. Keep the backup passphrase in a file that only root can read, apart from the bundle.

```bash
sudo systemctl stop olivares
sudo install -d -m 0700 /var/backups/olivares
sudo olivares dr backup \
  --data-dir /var/lib/olivares \
  --out /var/backups/olivares/after-channel-keys.drbundle \
  --passphrase-file <passphrase-file>
sudo olivares dr verify \
  --in /var/backups/olivares/after-channel-keys.drbundle \
  --passphrase-file <passphrase-file>
sudo systemctl start olivares
```

**When the server creates no keys.** Messages sealed with one set of keys cannot be read with another. So the server creates both files or neither, and never replaces one. It creates none when:

- one of the two files is already there: restore the other from a backup;
- this server already holds channels, even of an organization that was deleted: restore both files from a backup;
- `/etc/olivares/olivares.env` sets an `OLIVARES_COMMUNICATION_...` variable or `OLIVARES_KEY_WRAP`: the engine then does not use key files in the data directory;
- the store is PostgreSQL, or the server serves one data region;
- the store is not ready for channels: with keys in place, the server would refuse every session. Contact Olivares AI support.

If neither file is there and no such variable is set, the log says why: `sudo journalctl -u olivares -b | grep 'were not created'`. `sudo olivares doctor` then shows the warning `communication-keyrings`.

**If sessions are refused after this.** The engine starts, but Channels, Inbox and Handoffs stay off and every new session fails with HTTP `503` and `session communication readiness is not effective; launch denied`. This happens when only one of the two files is there, when the `olivares` account cannot read one, when its permissions are not `0400`, `0440`, `0600` or `0640`, or when it is empty or not a valid keyring. `sudo olivares doctor` then fails with exit code 1 and names the file and the reason. The cause is also in the log: `sudo journalctl -u olivares -b | grep 'custody is unavailable'`. If `olivares doctor` only warns that the files are valid but not ready, and the log says `staged and not activated`, undo the change as described below and contact Olivares AI support.

**To undo, only while no channel exists:** stop the service, move both files out of `/var/lib/olivares`, and start the service. Sessions start again and Channels stay off. On a store that is ready for channels, that start creates both files again.

**To restore a missing key file from a backup,** use the newest backup that holds it. The commands unpack the backup into a separate directory and copy back only a file that is missing; they do not replace a key file that is there. If a file is there but damaged, move it out of `/var/lib/olivares` first. The disk needs room for a second copy of the store and of the registered folders.

```bash
sudo systemctl stop olivares
sudo install -d -m 0700 -o olivares -g olivares /var/lib/olivares-restored
sudo olivares dr restore \
  --in /var/backups/olivares/<backup>.drbundle \
  --passphrase-file <passphrase-file> \
  --data-dir /var/lib/olivares-restored \
  --files-root /var/lib/olivares-restored/registered-folders
for f in communication-content-keyring.json communication-cursor-keyring.json; do
  sudo test -e "/var/lib/olivares/$f" ||
    sudo install -o olivares -g olivares -m 0600 "/var/lib/olivares-restored/$f" "/var/lib/olivares/$f"
done
sudo systemctl start olivares
sudo olivares doctor
```

When `olivares doctor` passes `livez`, `readyz` and `store` and no longer shows `communication-keyrings`, remove the unpacked copy, which holds all of the server's keys: `sudo rm -rf /var/lib/olivares-restored`.

## What is *not* on this page

- **Issuing licenses** (`license keygen` / `sign`) is the vendor side of the same command.
  You do not need it as a customer.
- **What each plan contains** lives in the pricing pages, not here.
- **How the model works**, why a subscription is access to artifacts rather than a switch,
  is [Open core and licensing](/explanation/open-core-and-licensing/).
