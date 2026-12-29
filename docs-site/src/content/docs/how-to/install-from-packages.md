---
title: Install from a package
description: >-
  Install Olivares AI from the .deb, .rpm or .apk on a hardened Linux host: verify the
  release before you trust it, run it under the packaged systemd unit or, on Alpine,
  under OpenRC, take your first source, and upgrade: online, pinned, or fully
  air-gapped.
draft: false
---

Olivares AI ships `.deb`, `.rpm`, and `.apk` packages for `linux/amd64` and `linux/arm64`. Verify each package against the signed `checksums.txt` manifest before installing it.

:::note[Published package names]
Each Olivares AI GitHub release publishes `.deb`, `.rpm` and `.apk` assets for both `amd64`
and `arm64`, with `checksums.txt`, `checksums.txt.sig` and `checksums.txt.pem`. The
commands below use the `amd64` file names; replace `amd64` with `arm64` on a 64-bit
ARM host.

**Installer qualification.** When a release is published, CI installs it with the verified
shell installer (`install.sh`) and runs its service and doctor checks in Debian stable,
Ubuntu 24.04 LTS, Fedora, openSUSE Leap and Alpine container userlands and on macOS 14.
That qualification does not certify native package-manager installation: installing a
package file with `apt`, `dnf`, `pacman` or `apk`, as this guide does, is not part of it.

**The package repository.** Signed APT (`deb822`), DNF (`rpm-md`), and APK package
repositories are live at `https://packages.olivares.ai` (OpenPGP fingerprint
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`; APK key `olivares-packages-apk.rsa.pub`),
and [the package repository section](#from-the-package-repository-apt-dnf-and-apk) shows how
to add it to a host. The verified GitHub Release assets below remain available as a direct
fallback.

**Qualified host systems.** The release install gate qualifies only the host systems listed in
`packaging/supported-systems.json`: AlmaLinux 10, Rocky Linux 10, Red Hat Enterprise Linux 10
(UBI), Fedora 44 and 45, openSUSE Leap 16.0, Debian 12 and 13, and Ubuntu 24.04 and 26.04.
The `.apk` (Alpine) and `.pkg.tar.zst` (Arch) packages below are published release packages
outside that qualified list.
:::

This is the path for a normal Linux host where you want the engine as a service, not in a
container. Debian, Ubuntu and AlmaLinux 10 default to **systemd**. Alpine's default init
is **OpenRC**, not systemd. For containers see [Docker deployment](/how-to/docker-deployment/);
for a host with no route out at all, [Install in an air-gapped environment](/how-to/air-gap-install/),
which this page links back to at the upgrade step.

## 1. Verify the release before you trust it

Because Olivares AI runs on your hosts, the build pipeline is part of the trust model, so nothing here asks
you to take the download on faith. Put the package, `checksums.txt` and the signature in one
directory and run the verifier **from that directory**:

```bash
# The verifier is in a source checkout of the release tag, not a release asset; running it
# trusts the checkout. Without one, INSTALL.md shows the cosign + sha256sum commands.
# keyless / Sigstore (default; reaches Rekor over the network)
/path/to/olivares/scripts/verify-release.sh
```

Releases are signed keyless and do not publish a cosign public key, so use the keyless command
for packages downloaded from a release. It needs Sigstore trusted-root material, which cosign
fetches unless it is already cached. `--offline` removes only the Rekor lookup; it does not make
verification network-free. `--key` is only for files signed with your own private key, and
you must obtain that public key separately from the files it verifies.

What each step checks, how it behaves on a partial release, and how to verify the container
image instead is [Verify what you downloaded](/how-to/verify-a-release/).

## 2. Install the package

The three package formats carry the binary at `/usr/bin/olivares`, a commented
environment file at `/etc/olivares/olivares.env` (marked `config|noreplace`, so your edits
survive an upgrade), the data directory `/var/lib/olivares`, and the license texts (
`LICENSE`, `NOTICE`, `LICENSING.md`, `DISCLAIMER.md`) under `/usr/share/doc/olivares/`.
`.deb` and `.rpm` ship the hardened **systemd** unit at
`/usr/lib/systemd/system/olivares.service`. The `.apk` puts an executable **OpenRC** unit at
`/etc/init.d/olivares`, with an explicit `package-init` stamp so hooks do not guess from host
`systemctl` presence. The Linux archives carry the same service adapters:
`scripts/install-service.sh` and `packaging/service/`.

Install from the signed package repository (`https://packages.olivares.ai`, OpenPGP fingerprint
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`):

```bash
# AlmaLinux 10 (dnf)
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu (apt)
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Run in a POSIX shell (`bash`, `sh`, or `zsh`; not `fish`).

Or install directly from the package file you verified in step 1, in a directory that holds no
package file of another release:

```bash
# Debian / Ubuntu (include olivares-documents for offline PDF/Office/CSV conversion)
sudo apt-get update && sudo apt-get install -y ./olivares_*_linux_amd64.deb ./olivares-documents_*_linux_amd64.deb

# RHEL / AlmaLinux / Fedora
# With the SELinux policy package the rpm requires on a host with SELinux's targeted policy
# and olivares-documents for offline PDF/Office/CSV conversion
sudo dnf install -y ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm ./olivares-documents_*_linux_amd64.rpm

# openSUSE Leap 16 (SELinux's targeted policy too). The release signs checksums.txt, not each rpm:
# --allow-unsigned-rpm only after the cosign and sha256sum checks
sudo zypper install -y --allow-unsigned-rpm ./olivares-selinux_*_linux_noarch.rpm ./olivares_*_linux_amd64.rpm ./olivares-documents_*_linux_amd64.rpm

# Arch Linux (amd64 only; start the service as shown below)
sudo pacman -U ./olivares_*_linux_amd64.pkg.tar.zst

# Alpine (as root)
apk add --allow-untrusted ./olivares_*_linux_amd64.apk
```

On Alpine, a package installed from its file stays at that version: `apk upgrade olivares` prints `OK` and changes
nothing. To upgrade from the signed repository, add it as shown below, then run `apk add olivares` once as root. That
keeps the installed version, and `apk upgrade olivares` upgrades it from then on.

On `.deb` and `.rpm` hosts using the signed `packages.olivares.ai` repository, `olivares` recommends `olivares-documents` so `apt install olivares`, `apt-get install --only-upgrade olivares`, `dnf install olivares`, and `dnf upgrade olivares` install the offline document converter (`/usr/lib/olivares/markitdown`, bundling a standalone Python 3.12 runtime and the hash-locked MarkItDown wheel closure) automatically; minimal hosts can opt out with `--no-install-recommends` or `--setopt=install_weak_deps=False`. Upgrades run through `apt-get upgrade` (without `--with-new-pkgs`), `unattended-upgrades`, or `zypper update olivares` do not install newly recommended packages automatically: install the converter once with `sudo apt install olivares-documents` or `sudo zypper install --allow-unsigned-rpm ./olivares-documents_*_linux_amd64.rpm` (`sudo zypper install olivares-documents` from a repository). Document conversion requires a Linux kernel with Landlock enabled (ABI 1 or later, covering Debian 12 and later supported Linux systems). Arch Linux, `.apk`, tarball, and macOS installs do not bundle the converter.

The Arch Linux package is published for `amd64` only and is not in the Arch repositories or on the AUR. It
carries the same binary and the systemd unit at `/usr/lib/systemd/system/olivares.service`, creates
`/etc/olivares/olivares.env` from the example it ships when there is none, depends on `git` and `passt`, and
never starts the service.

The `.rpm` requires `bubblewrap`, which Grok Build's own sandbox runs, on every system but RHEL, where it recommends
it: the repositories of the RHEL 10 UBI image do not carry it. dnf installs a recommended package where an enabled
repository carries it; where none does, the product installs and starts without it, and a Grok Build session is
refused, naming the package, until you install `bubblewrap`.

Installing **creates the system user and group `olivares`** (with `/usr/sbin/nologin` as
its shell and `/var/lib/olivares` as its home), creates `/var/lib/olivares` mode `0750`
owned by that user, and creates `/etc/olivares`. systemd packages reload systemd when
`systemctl` is present. A new `.deb` or `.rpm` install on a running systemd host also enables
and starts the service, so it answers at once, and prints the address to open from another
machine, the SHA-256 of the server's certificate authority and the command that mints the one-time
setup token. It starts nothing in a chroot, a container build or an installer, where the unit is
masked, or on an OpenRC `.apk`, which never enables or starts the service. An upgrade restarts a service
that was running, after a pre-migration snapshot, and leaves a stopped one stopped. See also
[what the package does not do](#8-what-the-package-does-not-do).

### Start the engine

On Debian, Ubuntu, AlmaLinux, Rocky Linux, Fedora and openSUSE Leap, a new install on a running systemd host has
already started the service: `systemctl status olivares` shows it. Where the package did not start it (the cases above),
and on Arch Linux, whose package never enables or starts the service:

```bash
sudo systemctl enable --now olivares
```

On **OpenRC** (`.apk` built from this source):

```bash
rc-update add olivares default && rc-service olivares start
```

On a systemd package the one-time setup token is in no log and not in the journal: mint it on
your terminal, as root, with `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`.
The same command mints a new one while no administrator exists. On OpenRC, the first start writes the token
to `/var/log/olivares.log`, which only root and the `olivares` account read (0640); as root:
`sed -n '/FIRST-BOOT SETUP/,/========================/p' /var/log/olivares.log`. Extra flags in
`OLIVARES_EXTRA_ARGS` are appended with globbing disabled and split on spaces;
nested quoting is not interpreted, and the env file is not sourced as shell.

### Open the ports on a host firewall

The service listens on every interface: port 8443 for the console and the API, and port 8444 for the gRPC
listener that collectors use. The package opens nothing in a host firewall. On a host that runs firewalld,
the default of an AlmaLinux 10 Server install, the console stays unreachable from another
machine until you open the ports. The `.deb` and `.rpm` ship a firewalld service named `olivares`
(`/usr/lib/firewalld/services/olivares.xml`, 8443/tcp and 8444/tcp):

```bash
sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
```

On a host that runs ufw, the `.deb` ships an application profile named «Olivares AI»
(`/etc/ufw/applications.d/olivares`, 8443,8444/tcp):

```bash
sudo ufw allow 'Olivares AI'
```

The install message of a new install prints the matching command when firewalld or ufw is running and
admits neither. On a packaged install, run `sudo olivares doctor` so it inspects the system installation
rather than your personal user directory; its `host-firewall` check (not required) warns when the host
firewall keeps the ports closed and gives the command, reports `unknown` when it cannot read the
firewall without root, and is `not_applicable` when the listeners are on
loopback only. Browsers need only 8443.

## 3. The hardened systemd unit

The packaged systemd unit runs the engine as the unprivileged `olivares` user with one
capability, the one that lets the console listen on a port below 1024 such as 443
(`olivares port set 443`): `CapabilityBoundingSet=CAP_NET_BIND_SERVICE` and
`AmbientCapabilities=CAP_NET_BIND_SERVICE`. The engine keeps it for its own listeners and
takes it out of what it passes on when it starts, so a person's shell, an agent tool or git
holds no capability at all, and `NoNewPrivileges=true` keeps anything it launches from
gaining one. On top of that it carries
`ProtectSystem=full` (`/usr`, `/boot`, `/efi` and `/etc` are read-only),
`PrivateDevices=true` with one device put back, `BindPaths=-/dev/net/tun` and `DeviceAllow=/dev/net/tun rw` (the TUN device a session's route to your network needs; read and write, no other device), `ProtectClock=true`, `ProtectKernelModules=true`,
`ProtectControlGroups=true`, `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`,
`RestrictNamespaces=user net mnt pid ipc uts` (a session gets its own user and network namespace,
the helper that keeps a folder's Git hooks and configuration read-only gets its own mount
namespace, where the syscall filter allows `mount`, and on a server of two or more people
every session also gets its own PID and IPC namespace, where it sees only its own processes;
pasta, a session's route to your network, puts its own daemon in a UTS namespace;
every other namespace type is denied), `RestrictSUIDSGID=true`, `RestrictRealtime=true`,
`LockPersonality=true`, `SystemCallArchitectures=native`, a `@system-service` syscall
filter that drops `@privileged` and `@resources` and then admits by name what the session helper and a person's own tools need (`capset`, `mount`, `setpriority`, pasta's `pivot_root` and `umount2` in its own mount namespace, the `chown` and `setuid` families, `setgroups`, `setrlimit`, `sched_setaffinity` and `ioprio_set`; the kernel still refuses each use that needs a capability, which the engine never passes on), and `UMask=0027`.

The unit sets neither `ProtectKernelTunables=` nor `ProtectKernelLogs=`. Each of them covers
entries of `/proc`, and the kernel then refuses a session a `/proc` of its own, so no session
starts on a server of two or more people. What the two lines gave outside `/proc` stays:
`/sys/fs/bpf`, `/sys/kernel/debug` and `/sys/kernel/tracing` stay read-only, the unit has no
`/dev/kmsg`, and its syscall filter has no `syslog`.
[SECURITY.md](https://github.com/olivaresai/olivares/blob/main/SECURITY.md) has the
measurement.

The unit does **not** hide home or temporary directories, and it allows executable memory:
it sets `ProtectHome=false`, `PrivateTmp=false` and `MemoryDenyWriteExecute=false`. The
engine can reach whatever ordinary file permissions allow the `olivares` account, including
`/home`, `/tmp` and `/var/tmp`, so the folders you choose for sessions stay reachable. The
confinement is per session instead: before each agent tool or stdio MCP server runs, the
engine applies a Landlock policy that lets it write to its session folder, its tool home
and its temporary directory, and never reach the engine's data directory, `/etc/olivares`
or the engine account's own credentials. Node/V8 agent and MCP runtimes need executable
JIT memory, which is why `MemoryDenyWriteExecute=false`. On a kernel without Landlock the
engine refuses to start sessions; `olivares doctor` names the cause.

A drop-in (`systemctl edit olivares`) can make the unit stricter:

```ini
[Service]
# ProtectSystem=strict: the whole file system read-only except the data directory
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
MemoryDenyWriteExecute=true
```

Session folders under homes or `/tmp` and JIT-based tools then stop working, and
with a read-only file system every session folder outside the data directory needs its own
`ReadWritePaths=` line.

On Alpine those systemd directives do not apply: the `.apk` runs under OpenRC. It uses
the `olivares` account, writes the first-boot token to `/var/log/olivares.log`, and does
not implement systemd sandbox directives.

**The listeners accept connections from the network by default**: `--listen=:8443` for
HTTP (REST plus the embedded console) and `--grpc-listen=:8444` for gRPC, the dual-stack
wildcard. This is a server, and what protects it is TLS on, no default credentials and a
single-use setup token. Restrict it deliberately with
`OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` in
`/etc/olivares/olivares.env` (those flags are appended after the unit's own and the later
flag wins) and front the result with your own TLS termination for a certificate browsers
trust. For IPv6 loopback use `--listen=[::1]:8443`.

### Executable scratch mount

This is the failure worth knowing in advance on a systemd host, because the symptom does
not name its cause.

Out-of-process first-party connectors ship **embedded in the binary**. At boot the engine
extracts the ones it needs into private scratch and executes them as subprocesses. When
`TMPDIR` is unset, scratch is created under `<data-dir>/tmp`; only an unwritable data
directory makes the engine fall back to the system temporary directory. An explicit
`TMPDIR` always wins.

The packaged systemd service therefore uses `/var/lib/olivares/tmp`, not `/tmp`, by default.
Check the mount that will actually hold the executable scratch:

```bash
check_scratch_mount() {
  target=${1:-/var/lib/olivares}
  opts=$(findmnt -no OPTIONS --target "$target") || {
    printf '%s\n' "cannot read mount options for $target (missing path or permission)" >&2
    return 1
  }
  [ -n "$opts" ] || {
    printf '%s\n' "mount options for $target are unknown" >&2
    return 1
  }
  case ",$opts," in
    *,noexec,*) printf '%s\n' 'noexec — set TMPDIR' ;;
    *) printf '%s\n' 'exec-capable — nothing to do' ;;
  esac
}
check_scratch_mount /var/lib/olivares
```

If it says `noexec`, point `TMPDIR` at a directory that the `olivares` user can write
**and** that lies on an exec-capable mount:

```bash
sudo install -d -o olivares -g olivares -m 0750 /run/olivares-exec-tmp
sudo systemctl edit olivares      # creates a drop-in; do not edit the shipped unit
```

```ini
[Service]
Environment=TMPDIR=/run/olivares-exec-tmp
ReadWritePaths=/run/olivares-exec-tmp
```

Then restart. If an exec is rejected with `EACCES` or `ENOEXEC`, the engine's error names
the extraction mount and the two relocation settings (`TMPDIR` and data-dir); it does not
report a noexec mount as a missing connector.

Use `systemctl edit`, never a direct edit of `/usr/lib/systemd/system/olivares.service`:
that file belongs to the package and an upgrade replaces it.

## 4. First boot: `olivares quickstart`

`quickstart` is `serve` with friendly defaults and a guided banner. It never invents
default credentials; it points you at the embedded console to create your first
administrator with a **one-time token**.

Running under the packaged systemd unit you are already serving, so you do not run
`quickstart`. The engine's output there is the journal, which other accounts than root can
read (the `adm` and `wheel` groups), so **the journal never shows the setup token**: its
first-start panel names the command that mints one. Run it as root, on your terminal; it prints
the token once:

```bash
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

If you started `serve` in the foreground (default Alpine), the same banner is on stdout.

Open the console at `https://127.0.0.1:8443` (a self-signed certificate is generated on
first start), present that token, and create the administrator. The token is single-use.

On a workstation, to look around without installing a service, `olivares quickstart` does
the same thing in the foreground with `--listen`/`--grpc-listen`/`--data-dir` if you need
to move it off the defaults.

### The CLI on the server

The service's own account owns `/var/lib/olivares` and needs no sign-in: its commands reach
the engine as the local operator, also with `--server` naming the server's own address.
Root and the other administrators sign in once; `olivares login` with no flags finds the
packaged engine. After the server has a name and a certificate for it (the server's own
authority or the company's, set in Settings › Server address), the CLI still dials the
engine on this host and checks the certificate as that name. An account with a second
factor is asked for its authenticator code; a script passes it, or one of the account's
recovery codes, with `--totp-code-file` (`-` reads standard input).

```bash
sudo -u olivares olivares agent workspace add /srv/accounting --name accounting --dlp off
sudo olivares login
olivares login --email it@example.com --password-file ./pw --totp-code-file -
```

`--dlp off` registers the folder without content classification, which Olivares AI Community does not include. From Olivares AI Engineer up, you can leave the flag out and the content that is read gets labeled.

## 5. Your first source: pgAudit

A source is where the engine ingests observations from. The verbs are split by what each one
costs, and it is worth using them in that order: `plan` says what would change and writes
nothing, `validate` says the configuration is coherent by itself **without touching the
network**, `test` opens the source for real to prove it answers, and `set` applies.
Configuration carries secret **references** (`store:<name>`), never values.

pgAudit reads the PostgreSQL audit log, so `log_path` is the only required field:

```bash
# coherent by itself? (writes nothing, opens no socket)
sudo -u olivares olivares sources validate --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# Open the source with its settings; the answer says whether it was contacted
sudo -u olivares olivares sources test --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --data-dir /var/lib/olivares

# apply it
sudo -u olivares olivares sources set --name pg-prod --kind pgaudit \
  --tenant <your-tenant-id> \
  --config log_path=/var/log/postgresql/postgresql.log \
  --actor "$(id -un)" --reason "onboard the production audit log" \
  --data-dir /var/lib/olivares
```

Three things the command line above is not padding:

- **`--tenant` is required.** A source must name the business tenant its observations belong
  to; without it the command refuses rather than guessing an owner for your audit data.
- **`--actor` and `--reason` are required by `set`, and only by `set`.** A privileged offline
  operation has to record who did it and why. `validate` needs neither, because it writes
  nothing: the asymmetry is the point.
- **`format` defaults to `csvlog` and `follow` to `true`**, so a standard pgAudit deployment
  needs neither.

Applying prints what changed, field by field, and tells you how to make a **running** engine
pick it up without a restart: `POST /v1/console/runtime/reload`, or a `SIGHUP`. Under the
packaged systemd unit that is `sudo systemctl reload olivares`. If you started `serve` in
the foreground, send `SIGHUP` to that process.

The service user needs read access to that log file; on most distributions that means adding
`olivares` to the `adm` or `postgres` group: a deliberate grant you make, not something the
package does for you.

## 6. Upgrading

### From the package repository (apt, dnf, and apk)

Signed APT (`deb822`), DNF (`rpm-md`), and APK package repositories are live at
`https://packages.olivares.ai`. A host that adds the repository takes each Olivares AI release
with the commands of the operating system's own updates, when you run them. `apt` verifies the
signed repository metadata, which carries the hash of every package; `dnf` verifies that metadata
and the signature of each package; and `apk` verifies the RSA-signed `APKINDEX.tar.gz` index. The repository carries
`amd64` and `arm64` for apt, `x86_64` and `aarch64` for dnf, and `x86_64` and `aarch64` for
apk. For apt, the `.sources` file you download names the repository and carries the OpenPGP
key inline. For dnf, you store the OpenPGP key first, then download the `.repo` file that names
it. For Alpine apk, you store `olivares-packages-apk.rsa.pub` and add the `stable/apk`
repository URL.

```bash
# AlmaLinux 10
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares

# Debian / Ubuntu
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares

# Alpine Linux (as root)
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

```bash
# openSUSE Leap 16
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

Run in a POSIX shell (`bash`, `sh`, or `zsh`; not `fish`). If the SHA-256 check fails, the command stops and removes the file at that path (on an existing install this is harmless for `dnf`, which already imported the key, while on `apt` it removes `/etc/apt/sources.list.d/olivares.sources` until the next verified run).

**What you trust.** The keys come from the same address as the repository files, so the host
trusts `https://packages.olivares.ai` on first use. The OpenPGP fingerprint and APK key
SHA-256 below are the checks that do not depend on that address. Compare them before you
install; `gpg` prints the OpenPGP fingerprint in groups of four.

```bash
sudo apt update && sudo apt install -y ca-certificates curl gnupg && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint    # Debian/Ubuntu; with dnf: sudo dnf install -y gnupg2 && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc | gpg --show-keys --fingerprint
# fingerprint: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8
```

On Alpine, as root, after the Alpine block's `curl` line has saved the APK key:

```bash
sha256sum /etc/apk/keys/olivares-packages-apk.rsa.pub
# 467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0
```

On dnf, `dnf` shows the fingerprint of the key you stored when it imports that key on the first
install: compare it with the one above, and do not add `-y`
to that first install. dnf keeps the keys it imports, in the rpm database, where a key applies to
every repository on the host that checks signatures, and under `/var/cache/dnf`; `dnf clean all`
does not remove them. The repository file you installed names the stored key file and no address,
so a later `dnf upgrade`, with or without `-y`, and `dnf-automatic` never ask the repository for a
key: metadata signed by another key is refused. To move to a new key, compare its fingerprint and
replace that file yourself. After that, `sudo apt-get update && sudo apt-get install --only-upgrade olivares`,
`sudo dnf upgrade`, and, as root, `apk upgrade olivares` move the host to the newest release.
Use that apt command, not `apt-get upgrade`: when a release adds a dependency (git, since 1.0),
`apt-get upgrade` keeps it back and the host stays on the old version.

On an Alpine host that installed the `.apk` file, run `apk add olivares` once first; without it, `apk upgrade olivares`
prints `OK` and changes nothing.

Use one updater per host. A host installed from a package or from the repository updates with
its package manager (`apt`, `dnf`, `apk`, or a newer package file); `olivares upgrade` refuses
to replace the package-owned binary, as the next section says.

On systemd deb and rpm hosts, package upgrades and edition switches capture a pre-migration
snapshot under `/var/lib/olivares/backups/pre-upgrade/` before any schema migration runs,
keeping the last 3 completed snapshots (if the data volume is full, the start refuses before
migrating and names that directory). On PostgreSQL, install `pg_dump` and configure
`--admin-dsn=file:<path>` in `OLIVARES_EXTRA_ARGS` in `/etc/olivares/olivares.env` before
upgrading or switching to `olivares-business`: plain upgrades refuse cleanly before unpack
if either is missing, console/CLI edition switches refuse before invoking the package
manager leaving Community running, and manual package-manager swaps leave `olivares-business`
installed with PostgreSQL untouched and `olivares` stopped until you add the missing
prerequisite and run `sudo systemctl start olivares`. Reinstalling the same version and
edition (`apt install --reinstall`, `apt remove && apt install`, or `dnf remove && dnf
install`) runs no migration, needs no snapshot, and is not refused.

### Automatic updates

**No Olivares AI release installs itself on a system as shipped, a security release included.** The
package turns nothing on: the service restarts by itself only where an administrator asked for it.
Until then, run the upgrade command above after each release.

`sudo olivares doctor` says whether this server takes releases by itself: yes, no or unknown, with the reason,
the next run, and the command that changes a no on this system. A no is not a fault, so the exit code stays
the same.

These steps need the Olivares AI package repository on the host. If you installed from a downloaded file,
add it first: [apt, dnf, zypper and apk](#from-the-package-repository-apt-dnf-and-apk). With an Olivares AI Engineer or
Business license, `olivares activate` adds the [licensed channel](/how-to/install-a-license/) instead.

The package manager's own tool turns it on. The release then installs at that tool's hour, by the
host's clock, and a running service restarts right after it:

| System | Turn it on | Installs and restarts |
|---|---|---|
| Debian, Ubuntu | `sudo apt-get install -y unattended-upgrades` and the first file below | Between 06:00 and 07:00 |
| AlmaLinux, Rocky Linux, RHEL | The key command below and `sudo dnf install -y dnf-automatic && sudo systemctl enable --now dnf-automatic-install.timer` | Between 06:00 and 07:00 |
| Fedora | The key command below, `sudo dnf install -y dnf5-plugin-automatic`, the second file below, and `sudo systemctl enable --now dnf5-automatic.timer` | Between 06:00 and 07:00 |
| openSUSE Leap | The key command below and `sudo zypper install -y os-update && sudo systemctl enable --now os-update.timer` | Between 00:00 and 02:00 |
| Alpine Linux | As root: `apk add apk-cron && rc-update add crond default && rc-service crond start` | Between 02:00 and 04:00 |
| Arch Linux | `pacman` installs nothing by itself | When you restart the service |
| Olivares AI Server | Its nightly AlmaLinux updates leave `olivares*` out. [Upgrade it yourself](/explanation/the-server-for-the-sysadmin/) | When you run the upgrade |

On AlmaLinux, Rocky Linux, RHEL, Fedora and openSUSE, also run this once. The scheduled tool cannot
accept the repository's signing key for you: where rpm does not hold it, as after an installation from a
downloaded file, no Olivares AI release installs, and on Fedora the tool can still exit with success:

```bash
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
```

On Debian and Ubuntu, `unattended-upgrades` takes only the origins it is given. The second line is the
channel of an Olivares AI Engineer or Business license:

```text
// /etc/apt/apt.conf.d/52olivares
Unattended-Upgrade::Origins-Pattern {
    "origin=Olivares AI,suite=stable,site=packages.olivares.ai";
    "origin=Olivares AI,suite=entitled-stable,site=licenses.olivares.ai";
};
```

On Fedora, the tool as shipped downloads updates and installs none:

```ini
# /etc/dnf/automatic.conf
[commands]
apply_updates = yes
```

- On Debian and Ubuntu a release that needs a system package from an origin not on the list stays back.
  `/var/log/unattended-upgrades/` says which.
- The other tools install every update of the enabled repositories, not Olivares AI alone. On AlmaLinux,
  Rocky Linux, RHEL and Fedora, `upgrade_type = security` takes no Olivares AI release. `os-update` also
  reboots the host when an update asks for it, unless `/etc/os-update.conf` says `REBOOT_CMD=none`.
- A host that is off at that hour updates after its next start on Debian, Ubuntu, AlmaLinux, Rocky Linux,
  RHEL and Fedora, and the next night on openSUSE and Alpine.
- The restart stops the sessions that are running; you can resume them afterwards. On PostgreSQL the upgrade
  is refused until both prerequisites [above](#from-the-package-repository-apt-dnf-and-apk) are there.

To choose the hour on a systemd host, run `sudo systemctl edit` with the timer's name
(`apt-daily-upgrade.timer`, `dnf-automatic-install.timer`, `dnf5-automatic.timer` or `os-update.timer`).
These lines make it Sunday at 03:00; `systemctl list-timers` shows the next run:

```ini
[Timer]
OnCalendar=
OnCalendar=Sun *-*-* 03:00
RandomizedDelaySec=0
```

On Alpine the hour is in the `daily` line of `/etc/crontabs/root`, and `apk-cron` starts up to two hours
after it.

### `olivares upgrade` on a package install

The package manager owns `/usr/bin/olivares` on every package install (deb, rpm, apk, Arch).
Replacing that file in place would leave the package database describing a file it no longer
has, so `olivares upgrade` refuses: it exits 2 before it downloads anything and names the
package route. Upgrade with the package manager, as above. `olivares upgrade --check` still
works; it shows the plan and changes nothing:

```bash
sudo olivares upgrade --check    # what would change, without changing anything
```

Where no package manager owns the binary (one placed by `install.sh` or by hand),
`olivares upgrade` replaces it in place, and the safety properties are the reason to use it:
it **never replaces the binary until the downloaded candidate has been exec-probed
successfully**, it keeps a timestamped backup, and it **reverts to that backup if the
post-swap probe fails**. `--target <path>` is the operator override: it replaces the file you
name, `/usr/bin/olivares` included, and from then on the package database no longer matches
that file.

Three flags matter to `--check` and to a `--target` run:

- **`--endpoint`**: take updates from your own GitHub repository rather than the
  default. This is the escape hatch for a mirror or a fork.
- **`--bundle`**: Offline installation requires Olivares AI Enterprise. Olivares AI Community verifies a bundle with `--bundle --check` without reading a license or installing it.
- **`--install-timer`**: emit an **opt-in systemd** timer and service that check for updates
  on a schedule. Nothing installs this for you; see
  [what the package does not do](#8-what-the-package-does-not-do). It is a systemd generator.
  On a package install it refuses: `/usr/bin/olivares` belongs to the package manager, so
  `--install-timer` exits 2 and writes no unit. Upgrade with the package manager (on the Olivares AI
  appliance, `systemctl start olivares-appliance-update.service` for licensed builds — without a license it exits without updating; Community updates with `sudo dnf upgrade`).

Note that the staging and the exec-probe happen **in the install directory, next to the
target, not in `/tmp`**, so the `noexec` mount discussed [above](#executable-scratch-mount)
does not break an upgrade. A `noexec` mount on the **install** directory is a different
matter and makes the installed version unmeasurable; that case, the release channels, staged
rollout and rolling back are [Upgrade and roll back](/how-to/upgrade-and-rollback/).

## 7. Uninstall or migrate without guessing paths

The package writes `/var/lib/olivares/install-manifest.json`. The uninstaller validates
the complete manifest against the signed distribution index before touching the service or
filesystem; an unexpected path returns 2. Inspect first, then choose retention explicitly:

```bash
sudo olivares uninstall --plan --data-dir /var/lib/olivares
sudo olivares uninstall --preserve --data-dir /var/lib/olivares
sudo olivares uninstall --purge --data-dir /var/lib/olivares --yes
```

Preserve is the package-removal policy: it retains configuration, data, logs, keys and
their service identity. Reinstalling the same package version afterwards (even on
PostgreSQL without `--admin-dsn`) runs no migration and is not refused. On systemd packages the removal hook runs `--preserve`. On OpenRC
`.apk` packages built from this source the hook stops the service if it is active, removes
the default runlevel entry without failing if it was never enabled, validates the complete
manifest with `--plan`, and lets apk remove package-owned files.
Run `--purge` before removing the package only when erasure is the intent. It requires
confirmation and deletes only indexed paths.

On a host with SELinux's targeted policy, erasing `olivares-selinux` removes its policy module and every local
SELinux record that names one of its types or booleans: its port records, the records of folders you labeled for
Olivares AI, and booleans you set. Those folders' files get the labels their paths have by default. If SELinux
refuses to remove the module, the erase shows SELinux's answer and names the command that shows it again. An
update keeps the module, the records and the labels.

For an estate move, create a backup first with `sudo olivares dr backup` (the data directory belongs to the service account), install the destination and run
`olivares dr restore` there. Current bundles use `hmac-sha256-kek-v1` to authenticate the
manifest and every payload under your KEK. A newer-engine export is refused before writes;
a separately authenticated bundle without the keyed manifest signature needs `--allow-legacy-unsigned` explicitly.
The [backup and restore guide](/how-to/backup-and-restore/) covers KEK custody and the
post-import continuity proof.

## 8. What the package does not do

Stated plainly, because software that is vague here does not deserve the install:

- **It does not add a repository.** Nothing is written to `/etc/apt/sources.list.d`,
  `/etc/yum.repos.d` or `/etc/apk/repositories`. You installed one file; only that file was
  installed. Upgrades are yours to trigger: by a new package, or by adding the
  [package repository](#from-the-package-repository-apt-dnf-and-apk) yourself;
  `olivares upgrade` refuses to replace a package-owned binary.
- **It starts the service only on a new `.deb` or `.rpm` install on a running systemd host.**
  There it enables and starts the service. Where systemd is not running (a chroot, a container
  build, an installer), where the unit is masked, and on every other package, it starts nothing and
  prints `systemctl enable --now olivares` (`rc-service olivares start` on OpenRC, which it does not
  `rc-update add`; the Arch Linux package never enables or starts the service). An upgrade restarts a service that was
  running; an inactive service stays inactive.
- **Olivares AI Community never calls Olivares AI; self-serve paid licenses activate once and renew their lease.**
  License signature verification is local Ed25519, and no license key gates or degrades the
  AGPL Olivares AI Community build. A self-serve Olivares AI Engineer or Olivares AI Business
  license requires one online activation with `licenses.olivares.ai` (`olivares activate` with the activation key,
  or `olivares license connect start` with the license file) and renews a 72-hour lease about every 12 hours and when the engine starts, while reachable; `apt-refresh`, `dnf-refresh`, and
  `olivares upgrade` also contact the service when you run them. To run without outbound calls
  to Olivares AI, use Olivares AI Community or an offline Olivares AI Enterprise contract license.
  There is **no mandatory telemetry**: beyond the licensing calls above on self-serve paid
  installations, what crosses your perimeter is what you configure to cross it: calls to your
  model APIs, the SIEM/webhook outputs you wire, an external embedding provider if you provision
  one, and any source a connector polls (its `addr`, `base_url` or `endpoint`) at the interval you set.
- **`olivares upgrade` makes a network call when you run it**,
  that is the point of an update check, and `--check` shows you the plan before anything
  moves. Use `--bundle` (Olivares AI Enterprise) if you want the update path to make
  no network call either.
- **It opens a port to the network.** The unit binds every interface until you restrict
  it yourself.

## See also

- [Verify what you downloaded](/how-to/verify-a-release/): the full verification path
- [Upgrade and roll back](/how-to/upgrade-and-rollback/): channels, staged rollout, rollback
- [Harden a deployment](/how-to/security-hardening/): beyond what the unit already does
- [Install in an air-gapped environment](/how-to/air-gap-install/)
- [Deploy with Docker](/how-to/docker-deployment/)
- [Connect a source](/how-to/connect-a-source/)
- [Back up and restore](/how-to/backup-and-restore/)
