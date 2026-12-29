# Other ways to install Olivares AI

The [README](../README.md#install) has the short commands of each system. This page has every way in detail:
the signed package repository by hand, a downloaded package, Docker, macOS, Windows, a ready-made server image and
the source. The systems each release is tested on are in [`INSTALL.md`](../INSTALL.md#installation-qualification).

After any of them, read the one-time setup token and open `https://<server>:8443`:

```sh
# a package
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
# Docker
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
```

`olivares quickstart` prints the token itself. If the server has a firewall, open its ports:

```sh
# firewalld
sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
# ufw
sudo ufw allow 'Olivares AI'
```

## The signed package repository

<img src="../.github/assets/marks/almalinux.svg" width="20" height="20" align="absmiddle" alt=""> **AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 and Fedora 45**, from the signed package repository:

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

The `.rpm` package adds a hardened `olivares` service with its SELinux policy, brings `git`, and on a running systemd host it starts the service. On Enterprise Linux, its SELinux policy needs version 10, so version 9 cannot install it.

<img src="../.github/assets/marks/debian.svg" width="20" height="20" align="absmiddle" alt=""> <img src="../.github/assets/marks/ubuntu.svg" width="20" height="20" align="absmiddle" alt=""> **Debian 12 and 13, Ubuntu 24.04 and 26.04**, from the signed package repository:

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

The `.deb` package adds a hardened `olivares` service, and on a running systemd host it starts it. On Ubuntu 24.04 and later it also loads the AppArmor profile that sessions need.

<img src="../.github/assets/marks/opensuse.svg" width="20" height="20" align="absmiddle" alt=""> **openSUSE Leap 16.0**, from the signed package repository:

```sh
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

The `.rpm` package adds a hardened `olivares` service with its SELinux policy, brings `git`, and on a running systemd host it starts the service.

<img src="../.github/assets/marks/alpine.svg" width="20" height="20" align="absmiddle" alt=""> **Alpine Linux** (published release package outside the qualified host list in `packaging/supported-systems.json`), from the signed package repository, as root (a new Alpine has no `sudo`):

```sh
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

Run in a POSIX shell (`bash`, `sh`, or `zsh`; not `fish`).

The OpenPGP repository key's fingerprint is `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`, and the APK public key `olivares-packages-apk.rsa.pub` has SHA-256 `467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0`. Each release then arrives with the system's own updates.

## Docker

<img src="../.github/assets/marks/docker.svg" width="20" height="20" align="absmiddle" alt=""> **Docker**, on any host with Docker Engine, `curl` and [`cosign`](https://docs.sigstore.dev/cosign/system_config/installation/):

```sh
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img=docker.io/olivaresai/olivares:$tag && { docker pull $img || { img=ghcr.io/olivaresai/olivares:$tag && docker pull $img; }; } &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' $img) &&
cosign verify "$img" \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.json > olivares-sessions.json &&
apparmor= &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf >olivares-sessions.apparmor &&
  test -s olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --name olivares --hostname olivares --restart unless-stopped -p 8443:8443 -p 8444:8444 \
  --security-opt no-new-privileges --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined --device /dev/net/tun \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  "$img" \
  serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```

The block finds the latest release, verifies its image signature with `cosign` against that release's tag, loads the session seccomp and AppArmor profiles from it, and runs the verified digest as non-root uid 65532. On hosts where AppArmor mediates user namespaces (Ubuntu 24.04 and later, Debian 13), the block loads `olivares-sessions` into the kernel first: [full Docker steps](../INSTALL.md#docker). The same multi-arch image, with the same signatures, is at `ghcr.io/olivaresai/olivares:$tag`: the block takes it from there when Docker Hub does not have it, as in the first minutes of a release.

## The installer, on Linux and macOS without root, and on Windows

<img src="../.github/assets/marks/macos.svg" width="20" height="20" align="absmiddle" alt=""> <img src="../.github/assets/marks/windows.svg" width="20" height="20" align="absmiddle" alt=""> **Everything else**, in one command. On Linux and macOS it finds your system, checks the release with `cosign` and installs the binary in `~/.local/bin` (in `/usr/local/bin` when it can write there); `olivares quickstart` then starts the server:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
olivares quickstart
```

On hosts whose kernel restricts unprivileged user namespaces through AppArmor (the default on Ubuntu 24.04 and 26.04 hosts), `| sh` shows the command that installs the signed `.deb` with its AppArmor profile (`curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh`) and asks whether to run it; `sudo` runs only after a yes at the terminal, and without one nothing is installed. The APT repository above is the other way. On Alpine, run `apk add curl` as root first.

On Windows, in PowerShell run as administrator, it installs the Linux build in a WSL 2 distribution of its own, starts it with Windows and opens the console:

```powershell
irm https://olivares.ai/olivares/install.ps1 | iex
```

## The `.rpm` file

AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 and Fedora 45, with its SELinux policy.

```sh
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares_${tag}_linux_amd64.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares-selinux_${tag}_linux_noarch.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep -E " olivares(-selinux)?_${tag}_linux_(amd64|noarch).rpm\$" checksums.txt | sha256sum -c &&
sudo dnf install -y ./olivares-selinux_${tag}_linux_noarch.rpm ./olivares_${tag}_linux_amd64.rpm && sudo systemctl enable --now olivares
```

On a running systemd host the package starts the service itself. On ARM servers, use the `arm64` file.

## openSUSE Leap 16

The `.rpm` file with `zypper`, with its SELinux policy.

```sh
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares_${tag}_linux_amd64.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares-selinux_${tag}_linux_noarch.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep -E " olivares(-selinux)?_${tag}_linux_(amd64|noarch).rpm\$" checksums.txt | sha256sum -c &&
sudo zypper install -y --allow-unsigned-rpm ./olivares-selinux_${tag}_linux_noarch.rpm ./olivares_${tag}_linux_amd64.rpm && sudo systemctl enable --now olivares
```

The release signs `checksums.txt`, not each `.rpm`, so `zypper` needs `--allow-unsigned-rpm`; it is safe only after the `cosign` and `sha256sum` checks above. On a running systemd host the package starts the service itself.

## The `.deb` file

Debian, Ubuntu and their derivatives.

```sh
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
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

On a running systemd host the package starts the service itself, and on Ubuntu 24.04 and later it loads the AppArmor profile that sessions need. On ARM servers, use the `arm64` file.

## Arch Linux

`.pkg.tar.zst`.

```sh
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares_${tag}_linux_amd64.pkg.tar.zst" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep " olivares_${tag}_linux_amd64.pkg.tar.zst\$" checksums.txt | sha256sum -c &&
sudo pacman -U ./olivares_${tag}_linux_amd64.pkg.tar.zst && sudo systemctl enable --now olivares
```

Our own package, for amd64. It never starts the service; the last command does.

## Alpine Linux

The `.apk` file.

As root:

```sh
apk add curl cosign &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares_${tag}_linux_amd64.apk" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep " olivares_${tag}_linux_amd64.apk\$" checksums.txt | sha256sum -c &&
apk add --allow-untrusted ./olivares_${tag}_linux_amd64.apk &&
rc-update add olivares default && rc-service olivares start
```

The package adds an OpenRC service. `--allow-untrusted` only skips the package's own signature: the lines before it check the file against the signed `checksums.txt`. On ARM servers, use the `arm64` file.

## macOS and Homebrew


On macOS, Olivares AI runs the CLI and the web console; agent sessions need a Linux host, or Docker Desktop on the Mac ([Docker Desktop on macOS](../deploy/compose/README.md#session-confinement-on-docker-desktop)).

```sh
brew install olivaresai/tap/olivares && olivares quickstart
```

The one-command installer above and the `darwin` archive below install the same signed binary.

## Windows

Setup program, WSL 2 or Docker Desktop.

Each way runs the Linux build ([install on Windows](https://docs.olivares.ai/how-to/install-on-windows/)). **The setup program** turns on WSL 2, installs Olivares AI in an environment of its own, starts it with Windows and opens the console. It needs 64-bit Windows 11 version 22H2 or later, 4 GB of memory and 10 GB free. In PowerShell:

```powershell
$tag = (curl.exe -fsSI -o NUL -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) -replace '.*/'
if (-not $tag) { throw "could not read the latest release" }
$rel = "https://github.com/olivaresai/olivares/releases/download/$tag"
$exe = "OlivaresAI-Setup-$tag-x64.exe"
curl.exe --fail-early -fsSLO "$rel/$exe" -fsSLO "$rel/checksums.txt" -fsSLO "$rel/checksums.txt.sig" -fsSLO "$rel/checksums.txt.pem"
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig `
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" `
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
if ($LASTEXITCODE -ne 0) { throw "cosign verification failed" }
$expected = ((Get-Content checksums.txt | Where-Object { $_ -like "* $exe" }) -split '\s+')[0]
if ((Get-FileHash $exe -Algorithm SHA256).Hash -ine $expected) { throw "SHA-256 mismatch" }
& ".\$exe"
```

**WSL 2 in one command** is the `install.ps1` line above. **Docker Desktop**, from a clone of this repository:

```powershell
$tag = (curl.exe -fsSI -o NUL -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) -replace '.*/'
if (-not $tag) { throw "could not read the latest release" }
git clone --depth 1 --branch $tag https://github.com/olivaresai/olivares.git
cd olivares
$name = [string][System.Net.Dns]::GetHostEntry('').HostName
if (-not ((Test-Path deploy/compose/.env) -and (Select-String -Quiet -Pattern '^OLIVARES_PUBLIC_URL=' -Path deploy/compose/.env))) {
  Add-Content deploy/compose/.env "OLIVARES_PUBLIC_URL=https://$($name.ToLowerInvariant()):8443"
}
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

## Docker Compose

One node, SQLite, optional PostgreSQL and backups.

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
git clone --depth 1 --branch "$tag" https://github.com/olivaresai/olivares.git && cd olivares &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  sudo install -m 0644 deploy/apparmor/olivares-sessions.conf /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  export OLIVARES_APPARMOR_PROFILE=olivares-sessions
fi &&
{ grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env; } &&
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

If Docker answers that the image is not found, as in the first minutes of a release, run `export OLIVARES_IMAGE=ghcr.io/olivaresai/olivares:$tag` and `up` again: it is the same image.

Sessions work on one host folder: set `OLIVARES_PROJECT_DIR` to its absolute path before `up`.

## Olivares AI Server

ISO, qcow2 or OVA.

An AlmaLinux 10 image that installs Olivares AI Community and starts it at first boot: an ISO for a server or a virtual machine (also with a GNOME desktop), a qcow2 disk for KVM, libvirt or Proxmox, and an OVA for VMware or VirtualBox. It needs a CPU with x86-64-v3, a 12 GB disk and a network during the install. The [Server releases](https://github.com/olivaresai/olivares-server/releases) page on GitHub carries the release notes and a link to each image; download the image and `SHA256SUMS-server` of the same release from [downloads.olivares.ai/server](https://downloads.olivares.ai/server/) (the file of that name attached on GitHub lists only the two Server `.rpm` packages, not the images) and verify `SHA256SUMS-server` before booting:

```sh
v=$(curl -fsSLI -o /dev/null -w '%{url_effective}' https://github.com/olivaresai/olivares-server/releases/latest | awk -F/ '{print $NF}')
curl -fsSLO "https://downloads.olivares.ai/server/$v/olivares-appliance-server-amd64.iso"
```

The other images are `olivares-appliance-server-gnome-amd64.iso`, `olivares-appliance-server-amd64.qcow2` and `olivares-appliance-server-amd64.ova`, beside `SHA256SUMS-server`: [check the image](https://docs.olivares.ai/how-to/verify-a-release/#verifying-a-server-image) before you boot it.

## The binary alone

`.tar.gz` for Linux and macOS, amd64 and arm64.

```sh
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares_${tag}_linux_amd64.tar.gz" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep " olivares_${tag}_linux_amd64.tar.gz\$" checksums.txt | sha256sum -c &&
tar -xzf "olivares_${tag}_linux_amd64.tar.gz" olivares && ./olivares quickstart
```

For the other three, put `linux_arm64`, `darwin_amd64` or `darwin_arm64` in the file name.

## From source

Go 1.27 or later, Node.js 24, Task and pnpm.

```sh
git clone --depth 1 https://github.com/olivaresai/olivares.git && cd olivares
task build && ./bin/olivares quickstart
```

How the tree is laid out and how to build each part: [`CONTRIBUTING.md`](../.github/CONTRIBUTING.md).

## Check what you downloaded

Every release is signed with Sigstore. To check a file you download by hand with `cosign` and `sha256sum`: [verifying a release](../INSTALL.md#verifying-a-release). Every file of the release: the [latest release page](https://github.com/olivaresai/olivares/releases/latest). Upgrades, PostgreSQL, the qualified systems, and every other option: [`INSTALL.md`](../INSTALL.md).
