---
title: Install on Windows
description: >-
  Install Olivares AI on a Windows PC with its setup: Next, I Agree, Finish. The setup turns on
  WSL 2, installs the server, starts it with Windows and opens it to the LAN. Docker Desktop and the
  Server ISO in a virtual machine are the other methods.
draft: false
---

On Windows, Olivares AI installs like any other Windows program: download one setup, click Next,
I Agree and Finish. The setup does the rest by itself.

There is no native Windows build, by decision. What keeps a session safe is built on the Linux kernel: Landlock folder
confinement, per-session user and network namespaces, seccomp, a systemd scope (cgroup v2), and a
Linux PTY (SQLite and PostgreSQL storage are portable and are not the obstacle). A native Windows
server would behave like the macOS server does today and refuse every session with HTTP 502
(`this server cannot confine sessions`); matching Linux natively would require building and
maintaining a second confinement engine alongside the Linux one. So the setup
runs the same Linux build of Olivares AI in its own WSL 2 environment, which Windows manages for you.
Linux stays the first platform: see [Install from a package](/how-to/install-from-packages/) and
[Deploy with Docker](/how-to/docker-deployment/).

## The setup

Needs 64-bit Windows 11 version 22H2 (build 22621) or later, 4 GB of memory, 10 GB free on the
system drive and virtualization on in the firmware. On Windows 10 (version 2004 or later) the setup
installs for this PC only (`LAN=0`). In a virtual machine, turn on nested virtualization first.

**1. Download and verify** `OlivaresAI-Setup-<version>-x64.exe` from the
[download page](https://olivares.ai/download) (or the GitHub release). Verify the signed
`checksums.txt` with `cosign verify-blob` and match the `.exe` SHA-256 (`Get-FileHash .\OlivaresAI-Setup-<version>-x64.exe -Algorithm SHA256`) against `checksums.txt`: see
[Verify a release](/how-to/verify-a-release/). Because the GA setup is not signed with a commercial
Authenticode certificate yet, Windows Defender SmartScreen shows an unknown publisher warning;
confirm the SHA-256 digest matches first, then click **More info -> Run anyway**. Sign in as the
Windows user who will own the server, with administrator rights.

**2. Next, I Agree.** Olivares AI Community is free software under the GNU Affero General Public
License 3.0. Engineer and Business are turned on later, in the console, with a license.

**3. Install.** The setup checks this PC, then does everything itself:

- It turns on the Windows feature WSL 2 needs (Virtual Machine Platform) and installs Microsoft's
  WSL, checked against its SHA-256 and Microsoft's signature. If Windows must restart for that, the
  Finish page offers to restart now, and after you sign in again the setup continues by itself.
- It imports the Olivares AI Linux environment that comes inside the setup: Debian with systemd and
  Olivares AI, built by the release. Nothing is downloaded from a third party. The environment does
  not mount the Windows drives and cannot start Windows programs, so a session cannot reach your
  Windows files.
- It starts the server with Windows, before anyone signs in.
- It opens the server to your local network: WSL mirrored networking and Windows Firewall rules for
  TCP 8443 and 8444 on private and domain networks (not on a network Windows marks public: the setup
  names each such network at the end, and other machines cannot reach this PC there until you set a
  network you trust to **Private network** in Settings > Network & internet > (your connection) >
  Properties). Other
  machines open `https://<pc-name>.<domain>:8443`, the PC's DNS name, or `https://<pc-name>.local:8443`
  when the PC has no domain. This PC opens the same address, so a passkey made here works everywhere:
  a passkey belongs to the name it was made at. `PUBLICHOST=<name>` sets another name.
- It keeps its folder, `C:\ProgramData\Olivares AI`, to administrators and SYSTEM: the server's disk
  (its database, secrets and keys), the logs and what the setup runs after a restart. Only the
  Windows user who owns the server is added on the disk's folder, which WSL needs.
- It makes this PC trust the server's own certificate authority, which can sign only for this
  server's names, so the browser opens the console without a warning.
- It adds **Olivares AI** to the Start menu and to Settings > Apps.

If a check fails, the setup says why and what to change (for example how to turn on virtualization
in the firmware, or nested virtualization in VMware or Hyper-V) and installs nothing.

**4. Finish.** Leave "Open Olivares AI and create the first administrator" checked. The browser opens
the first-administrator page with the one-time setup token already filled in. The token is never
shown, printed or written to a log; it reaches the browser in the address, so it appears for a moment
on the command line of the browser, as any address you open does, and it works once. Continue with
[Your first hour](/how-to/first-hour/).

Later, **Olivares AI** in the Start menu opens the console. While no administrator exists yet, it
opens the first-administrator page with a fresh token, for the Windows user who installed it.

### The server's command line, backups and folders

The server's own command line, `olivares`, runs inside its Linux environment. Open it as root from
PowerShell as administrator:

```powershell
wsl -d Olivares -u root
```

You are root there and there is no `sudo`: leave `sudo` out of the Linux commands on the other pages.

**Back up.** The running server records each backup in its signed record, so sign in once first
(it asks for your email and password), then run the SQLite block of
[Back up and restore](/how-to/backup-and-restore/) without `sudo`:

```sh
olivares login
install -d -m 0700 /var/backups/olivares
olivares dr backup \
  --data-dir /var/lib/olivares --engine sqlite \
  --out /var/backups/olivares/olivares-dr-$(date -u +%Y%m%dT%H%M%SZ).drbundle \
  --passphrase-file <your-dr-passphrase-file>
```

A script signs in with `olivares login --email <you> --password-file -` or `--token-file <file>`.

**A folder for the people of the server.** The environment does not see the Windows drives, so the
folder you register in the console (Files > Add folder) is made inside it, owned by the server's
account. In PowerShell as administrator, for example:

```powershell
wsl -d Olivares -u root -- install -d -o olivares -g olivares /srv/projects
```

Then add `/srv/projects` in Files > Add folder.

### Upgrade

Run the setup of the newer version. It upgrades the server in place and keeps people, folders,
secrets and the record. A setup older than the version on the PC, or than the data an uninstall
kept, refuses and changes nothing.

### Uninstall

Settings > Apps > Olivares AI > Uninstall. It asks whether to keep your data:

- **Yes** keeps the server's disk in `C:\ProgramData\Olivares AI\Kept data`. Installing Olivares AI
  again brings it back as it was.
- **No** deletes everything, also the `Olivares AI` folder each person's Start menu entry made in
  their `%LOCALAPPDATA%`. The uninstall's log stays in `%TEMP%\OlivaresAI-uninstall.log`.

Either way it removes the program, the Linux environment, the Start menu entry, the start with
Windows, the firewall rules and the trusted certificate authority. WSL itself stays, because other
programs may use it.

### Silent install

For IT: run the setup from an elevated prompt, signed in as the Windows user who will own the server.
The log is in `C:\ProgramData\Olivares AI\Logs`.

```powershell
.\OlivaresAI-Setup-<version>-x64.exe /quiet PUBLICHOST=ai.example.com
```

<!-- silent-options -->
| Option | Effect |
| --- | --- |
| `/quiet` | No window (`/S` is the same). Windows restarts by itself if WSL 2 needs it, and the setup finishes after the same user signs in again. |
| `/S` | The same as `/quiet`. |
| `/norestart` | Never restart. The exit code 3010 says a restart is due; the setup finishes at the next sign-in. |
| `/resume` | Used by the setup itself after the restart. |
| `PUBLICHOST=<name>` | The name other machines type, put in the server's certificate. The default is this PC's name. Passkeys need a DNS name. |
| `LAN=` | `LAN=0`: this PC only, no firewall rules. The default is `1`, the local network. |
| `AUTOSTART=` | `AUTOSTART=0`: do not start with Windows. The default is `1`. |
| `OPEN=` | `OPEN=1`: open the console at the end. The default is `1` with a window and `0` when silent. |
| `LOG=<file>` | Write the setup log to this file. |
| `KEEPDATA=` | For `uninstall.exe`: `KEEPDATA=0` deletes the data. The default when silent is `1`, keep it. |
| `/D=<folder>` | The program folder, last on the line. The default is `C:\Program Files\Olivares AI`. |
<!-- /silent-options -->

Exit codes: `0` installed, `3010` a restart is due, `1` failed (the cause is in the log), `2` cancelled.
Uninstall silently with `"C:\Program Files\Olivares AI\uninstall.exe" /S`; it keeps the data
unless you add `KEEPDATA=0`.

## One command in PowerShell (install.ps1)

The same result as the setup, from a script instead of an installer: `install.ps1` puts the Linux
build in its own WSL 2 distribution named `Olivares`, starts it with Windows, makes it reachable
from the LAN and opens the console in the browser. The requirements are those of the setup above.

Open PowerShell with **Run as administrator**, at this PC's desktop, signed in as the Windows user
who will own the server, and run both lines. The first lets Windows PowerShell 5.1 use TLS 1.2,
which the download needs; PowerShell 7 does not need it, and it does no harm there.

```powershell
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
irm https://olivares.ai/olivares/install.ps1 | iex
```

What it checks before it installs anything: the Debian base is Microsoft's Debian WSL image,
refused unless its SHA-256 equals the one in Microsoft's WSL distribution manifest; Olivares AI is
the release's own `.deb`, installed inside the distribution only after cosign has verified
`checksums.txt` against the release workflow's identity and the package matches its row there, as
on Linux. You do not install cosign yourself: the script fetches a pinned, checksum-verified copy
inside the distribution. It stops at the first failure and names its cause. Running it again is
safe: it keeps the distribution and its data, installs a newer release over the old one and
rewrites the settings.

To pass options, run the downloaded script as a script block:

```powershell
& ([scriptblock]::Create((irm https://olivares.ai/olivares/install.ps1))) -Network PortProxy
```

| Option | Default | What it does |
| --- | --- | --- |
| `-Version` | the latest release | The release to install, as `MAJOR.MINOR.PATCH` (from `1.0.0`<!-- release-fixed -->). |
| `-Network` | `Mirrored` | `Mirrored`: WSL mirrored networking (Windows 11 22H2 and later) and a Hyper-V firewall rule. `PortProxy`: a Windows port proxy to the distribution's address, refreshed at each start. `None`: this PC only, at `https://localhost:8443`. |
| `-PublicHost` | this PC's full name | The name or address other machines type. Passkeys need a DNS name; an IP address works for password sign-in only. |
| `-Name` | `Olivares` | The name of the WSL distribution. |
| `-Dir` | `%LOCALAPPDATA%\Olivares` | The folder that holds the distribution's disk. |
| `-NoAutostart` | off | Do not start Olivares AI when Windows starts. |
| `-NoBrowser` | off | Do not open the console at the end. |

To remove it, in PowerShell as administrator, take away the start task, the network rules and the
distribution. Unregistering the distribution deletes its disk with all of the server's data, so
back up first ([Back up and restore](/how-to/backup-and-restore/)). With another `-Name` or `-Dir`,
put yours in `$name` and `$dir`.

```powershell
$name = 'Olivares'; $dir = Join-Path $env:LOCALAPPDATA 'Olivares'
Unregister-ScheduledTask -TaskName "Olivares AI ($name)" -Confirm:$false -ErrorAction SilentlyContinue
Unregister-ScheduledTask -TaskName "Olivares AI ($name) port proxy" -Confirm:$false -ErrorAction SilentlyContinue
Get-NetFirewallHyperVRule -Name 'Olivares-AI' -ErrorAction SilentlyContinue | Remove-NetFirewallHyperVRule
Get-NetFirewallRule -DisplayName 'Olivares AI (WSL 2 port proxy)' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
foreach ($p in 8443, 8444) { netsh interface portproxy delete v4tov4 listenaddress=0.0.0.0 listenport=$p | Out-Null }
wsl --unregister $name
Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
```

In `Mirrored` mode the script also set `networkingMode=mirrored` and `hostAddressLoopback=true` in
`%USERPROFILE%\.wslconfig`. Those settings apply to every WSL distribution, so the removal leaves
them; delete the two lines yourself if nothing else needs them.

## Other methods

| Method | Use it when |
| --- | --- |
| [One command in PowerShell](#one-command-in-powershell-installps1) | You want the setup's result from a script, or need its options. |
| [WSL 2, step by step](#wsl-2-step-by-step) | You manage your own WSL distribution. |
| [Docker Desktop and Compose](#docker-desktop-and-compose-on-windows) | Docker Desktop is already installed. The published Compose file runs the container. |
| [The Server ISO in a virtual machine](#the-server-iso-in-hyper-v-or-vmware) | An organization wants a server image, on a Windows host with Hyper-V or VMware Workstation. |

## WSL 2, step by step

The same result in your own Ubuntu 24.04 distribution, a system the release install gate
qualifies for the `.deb` package (see
[installation qualification](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#installation-qualification)).

**1. Install the distribution.** In PowerShell as administrator. Restart if Windows asks, then open
Ubuntu once and create the Linux user:

```powershell
wsl --install -d Ubuntu-24.04
```

**2. Turn on systemd.** The package starts the server as a systemd service. In the Ubuntu shell:

```sh
ps -p 1 -o comm=
```

If it prints `systemd`, go to step 3. If it prints anything else, add the setting (if `/etc/wsl.conf`
already has a `[boot]` section, put the line there instead), then restart the distribution from
PowerShell and open Ubuntu again:

```sh
printf '[boot]\nsystemd=true\n' | sudo tee -a /etc/wsl.conf
```

```powershell
wsl --shutdown
```

**3. Install Olivares AI.** In the Ubuntu shell, run the Debian and Ubuntu blocks of the
[Install section of INSTALL.md](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#install). They verify the release before they install it, and the package starts the
service. They need `cosign` on the `PATH`: install it first, from the Sigstore project's releases,
because the blocks stop without it.

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} &&
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares_${tag}_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep " olivares_${tag}_linux_amd64.deb\$" checksums.txt | sha256sum -c &&
sudo apt-get update && sudo apt-get install -y ./olivares_${tag}_linux_amd64.deb && sudo systemctl enable --now olivares
```

**4. Mint the setup token and open the console.** In the Ubuntu shell (the journal never shows the token):

```sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
sudo olivares doctor --mode system --data-dir /var/lib/olivares
```

Then, in PowerShell, open the console in the Windows browser:

```powershell
Start-Process https://localhost:8443
```

In `doctor`, `session-confinement` `ok` means sessions run confined, as on Linux. If it fails, a
session is refused and never run unconfined. Continue with [Your first hour](/how-to/first-hour/).

**5. Reach it from another machine on the LAN.** WSL 2 puts the distribution behind NAT by default,
and a NAT address cannot be reached from the LAN. Use mirrored networking. In PowerShell:

```powershell
Add-Content "$env:USERPROFILE\.wslconfig" "[wsl2]`nnetworkingMode=mirrored`n[experimental]`nhostAddressLoopback=true"
wsl --shutdown
```

If `.wslconfig` already has a `[wsl2]` or an `[experimental]` section, put the line under it instead.
`hostAddressLoopback` lets this PC reach the server at its own name, as the other machines do. Mirrored mode sits behind the Hyper-V firewall, which refuses inbound traffic by default.
Allow the two ports, in PowerShell as administrator:

```powershell
New-NetFirewallHyperVRule -Name Olivares -DisplayName "Olivares AI (WSL 2)" -Direction Inbound `
  -VMCreatorId '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}' -Protocol TCP -LocalPorts 8443,8444 -Action Allow
```

Tell the server the address people type (see
[the address a browser reaches the console at](https://github.com/olivaresai/olivares/blob/main/INSTALL.md#the-address-a-browser-reaches-the-console-at)).
Use the Windows PC's full DNS name so passkeys work, or `<pc-name>.local` when it has no domain (an IP
address serves password sign-in only). In the Ubuntu shell:

```sh
echo 'OLIVARES_PUBLIC_URL=https://<windows-dns-name>:8443' | sudo tee -a /etc/olivares/olivares.env
sudo systemctl restart olivares
```

From then on, open `https://<windows-dns-name>:8443` on this PC too: a passkey belongs to the name it was
made at, and one made at `https://localhost:8443` does not work at the PC's name. Then follow
[your first hour](/how-to/first-hour/) from the other machine.

If the Windows build is older than 22621 or mirrored mode does not work, use a port proxy on the
default NAT setup. Remove the `networkingMode=mirrored` line first. In PowerShell as administrator:

```powershell
$wsl = ((wsl -d Ubuntu-24.04 hostname -I).Trim() -split ' ')[0]
foreach ($port in 8443, 8444) {
  netsh interface portproxy add v4tov4 listenaddress=0.0.0.0 listenport=$port connectaddress=$wsl connectport=$port
}
New-NetFirewallRule -DisplayName "Olivares AI (WSL 2)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow
```

The distribution gets a new address each time WSL starts, so repeat the first line and the loop
after each start.

**6. Start it with Windows.** A WSL 2 distribution runs only while something holds it open. A
scheduled task holds it open from boot, before anyone signs in. In PowerShell as administrator:

```powershell
$action = New-ScheduledTaskAction -Execute wsl.exe -Argument '-d Ubuntu-24.04 --exec /usr/bin/sleep infinity'
$trigger = New-ScheduledTaskTrigger -AtStartup
$principal = New-ScheduledTaskPrincipal -UserId $env:USERNAME -LogonType S4U
Register-ScheduledTask -TaskName 'Olivares AI (WSL 2)' -Action $action -Trigger $trigger -Principal $principal
```

## Docker Desktop and Compose on Windows

Needs Docker Desktop for Windows with the WSL 2 backend, and Git (see
[Git](https://git-scm.com/downloads)). Docker Desktop has its own license terms: read them before
you use it at work. This path runs the Compose stack of `deploy/compose/` from a clone of the
repository, without the AppArmor step a Linux host takes: that step tests for a file only a
Linux host has, and a Windows host has none to load a profile into.

**1. Start the stack.** In PowerShell, with Docker Desktop running. The clone takes the latest release's tag, so the Compose file matches the release:

```powershell
$tag = (curl.exe -fsSI -o NUL -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) -replace '.*/'
if (-not $tag) { throw "could not read the latest release" }
git clone --depth 1 --branch $tag https://github.com/olivaresai/olivares.git
cd olivares
$name = [string][System.Net.Dns]::GetHostEntry('').HostName
if (-not $name) { throw 'this PC has no name: give it one, or the name IT gives it in DNS, and run this block again' }
if (-not ((Test-Path deploy/compose/.env) -and (Select-String -Quiet -Pattern '^OLIVARES_PUBLIC_URL=' -Path deploy/compose/.env))) {
  Add-Content deploy/compose/.env "OLIVARES_PUBLIC_URL=https://$($name.ToLowerInvariant()):8443"
}
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

The `Add-Content` line records, in `deploy/compose/.env`, the address other machines open: this PC's
full name, as Windows resolves it. `Test-Path` comes first because a fresh clone has no `.env` yet, and
Windows PowerShell 5.1 stops `Select-String` on a missing file even with `-ErrorAction SilentlyContinue`;
the block works the same in PowerShell 7. Run again, the block keeps the line it wrote. Inside the container
the server sees only the container's own name, so its certificate, the address it prints and its
passkeys follow `OLIVARES_PUBLIC_URL`, and `https://localhost:8443` keeps working on this PC. Passkeys
need that name: a passkey belongs to a name, never to an IP address, so with an address declared here
no passkey could be registered or used, not even at localhost. Other machines must resolve the name:
the network's DNS (ask IT to add it) or each machine's hosts file. To use another name, edit that line
before `up`.

**2. Read the setup token and open the console:**

```powershell
docker compose -f deploy/compose/docker-compose.yml logs olivares | Select-String -Context 0,20 'FIRST-BOOT SETUP'
docker compose -f deploy/compose/docker-compose.yml exec olivares olivares doctor
Start-Process https://localhost:8443
```

In `doctor`, `session-confinement` `ok` means sessions run confined, as on Linux. If it fails,
Docker Desktop's kernel does not offer Landlock: the console and the API work, and a session is
refused and never run unconfined (see
session confinement on Docker Desktop in `deploy/compose/README.md`).

**3. Work on a project folder.** Set the folder before `up`, in the same PowerShell window, to a
dedicated folder under a path Docker Desktop shares:

```powershell
$env:OLIVARES_PROJECT_DIR = 'C:\Users\you\code\my-app'
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

Then test once that the container user can write to it, with the folder you will use:

```powershell
docker run --rm --user 65532:65532 -v "${env:OLIVARES_PROJECT_DIR}:/project" --entrypoint touch `
  (docker compose -f deploy/compose/docker-compose.yml config --images) /project/.olivares-write-test
Remove-Item "$env:OLIVARES_PROJECT_DIR\.olivares-write-test"
```

`Permission denied` means a session can read the folder and cannot change it. Do not widen the
folder's permissions to fix that. See
"Work on a host project folder" in `deploy/compose/README.md`.

**4. Reach it from another machine on the LAN.** Docker Desktop publishes the ports on every Windows
interface, and the Windows firewall decides who gets in. The address other machines open is the one
step 1 wrote into `deploy/compose/.env`. Open the two ports on private and domain networks, as the
setup does, in PowerShell as administrator:

```powershell
New-NetFirewallRule -DisplayName "Olivares AI (Docker Desktop)" -Direction Inbound -Protocol TCP -LocalPort 8443,8444 -Action Allow -Profile Domain,Private
```

The rule leaves a network Windows marks public closed. If other machines cannot reach this PC, check
the category of its network in Settings > Network & internet > (your connection) > Properties, and
set it to **Private network** when it is a network you trust.

**Start it with Windows.** The Compose file sets `restart: unless-stopped`, so Docker starts the
container again each time the Docker engine starts, unless you stopped it with `docker compose stop`
or `down`. Docker Desktop starts when a person signs in, not at boot. Set it to start when you sign
in (Settings, General).

## The Server ISO in Hyper-V or VMware

Olivares AI Server is a Linux image that installs Olivares AI Community on AlmaLinux 10 and starts
it at first boot. It needs a CPU with x86-64-v3 (in a virtual machine, give the guest the host's
CPU), 2 vCPUs, 2 GiB of memory, 12 GiB of disk and a network during the install: the installer
downloads its packages.

**1. Download and verify the image.** Download the ISO, `SHA256SUMS-server`,
`SHA256SUMS-server.sig` and `SHA256SUMS-server.pem` of one release from [downloads.olivares.ai/server](https://downloads.olivares.ai/server/) (the newest is marked «latest») into one folder, for
example `C:\iso`. The release's page in the [Server releases](https://github.com/olivaresai/olivares-server/releases) on GitHub carries the
same checksum files, the release notes and a link to each image. Run the verification block of
[verify a release](/how-to/verify-a-release/#verifying-a-server-image) in a
[WSL 2](#wsl-2-step-by-step) shell in that folder (`cd /mnt/c/iso`), with `cosign` installed there. Continue only if the signature check
succeeds and the ISO reports `OK`.

**2a. Hyper-V.** Needs Windows 11 Pro, Enterprise or Education with the Hyper-V feature on, and an
external virtual switch (Hyper-V Manager, Virtual Switch Manager) so that the LAN reaches the VM. In
PowerShell as administrator, replace `<external switch>` with its name:

```powershell
$name = 'olivares-server'
New-VM -Name $name -Generation 2 -MemoryStartupBytes 2GB -NewVHDPath "C:\Hyper-V\$name.vhdx" `
  -NewVHDSizeBytes 12GB -SwitchName '<external switch>'
Set-VMProcessor -VMName $name -Count 2
Add-VMDvdDrive -VMName $name -Path 'C:\iso\olivares-appliance-server-amd64.iso'
Set-VMFirmware -VMName $name -SecureBootTemplate MicrosoftUEFICertificateAuthority `
  -FirstBootDevice (Get-VMDvdDrive -VMName $name)
Start-VM -Name $name
vmconnect.exe localhost $name
```

The memory and disk are the minimums above. Give a server that you keep more of both.

**2b. VMware Workstation.** Create a virtual machine from the ISO with these settings: a Linux guest
of the 64-bit 6.x kernel type, UEFI firmware, 2 processors, 2 GiB of memory, a 12 GiB disk and a
bridged network adapter (VM, Settings, Network Adapter, Bridged). Then power it on.

**3. Install, then open the console.** The installer asks you to set a root password or leave root
locked and use the administrator it creates. An empty host name becomes `olivares`. After the
installed system boots, open `https://<address of the VM>:8443` from any machine on the LAN, and
follow [your first hour](/how-to/first-hour/).
