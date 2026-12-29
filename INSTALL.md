# Installing Olivares AI

The engine is a **single static Go binary** (`olivares`) with the web console embedded. IT or a solo
builder installs it once on a Linux server; everyone else opens the console from a browser on port
`8443` with nothing installed on their desktop. This page covers the native packages and standalone
container qualified by the release install gate; the [README](README.md#install) has the commands of
each system, and [`docs/INSTALL-OTHER-WAYS.md`](docs/INSTALL-OTHER-WAYS.md) every other way.

**Fastest path to your first session:**

1. Install using one of the qualified routes below (signed `.rpm` or `.deb` native package, or
   standalone Docker; see the qualification table).
2. Read the one-time setup token: `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`
   after a package install, or `docker logs olivares` after Docker.
3. Open `https://<server>:8443` from another machine, trust the server certificate authority once at
   `https://<server>:8443/trust` (open port `8443` on `firewalld` or `ufw` first if active), create
   the first administrator, add a tool under **AI tools** or a provider under **Providers**, and start a
   session under **Sessions**.

For server and browser destinations, see [Network destinations per tool](docs-site/src/content/docs/reference/network-destinations.md).

Everything is self-hosted, with no mandatory telemetry and no mandatory outbound calls at boot in
Olivares AI Community: Olivares AI Community needs no license key and never calls us. An Olivares AI
Engineer or Olivares AI Business license bought online is activated online with `licenses.olivares.ai`
and renews a 72-hour lease every 12 hours; an offline Olivares AI Enterprise contract license makes no
call to the license service. `olivares upgrade` fetches from the update channel unless `--endpoint` or
`--bundle` points it elsewhere, and commercial packages and updates are downloaded with your
subscription as the credential ([`LICENSING.md`](LICENSING.md#what-the-subscription-does-and-does-not-call-home-for)).

**Verify before you run.** The software runs on your hosts, so the supply chain is part of the trust
model. A cosign-signed checksum manifest covers the native packages; container images are signed
and SBOM-attested by digest, with the OpenVEX attested the same way. SLSA provenance covers the
release set. For manual downloads use [`scripts/verify-release.sh`](scripts/verify-release.sh) (see
[Verifying a release](#verifying-a-release)).

## Installation qualification

The release install gate installs the release candidate's own files by each route in the table
below, on a digest-pinned system from the list, starts the service (`systemctl enable --now
olivares`, or `docker run -p 8443` for the standalone image), reads the one-time setup token,
posts `/v1/setup` from a second container and fetches `/readyz` there with the instance's own CA.
It runs on the release candidate, and a green run on the candidate's commit is required before the
release is cut. A job or a published artifact alone does not establish a passing result for a
release; the release's own journey must pass on its exact image.

**Installer qualification.** The HTTPS shell installer has a matrix of its own, described in
[`docs/RELEASE-INSTALLER.md`](docs/RELEASE-INSTALLER.md): it installs an archive built from a pull
request's head, or the published release, in container userlands, and checks the installed binary,
its service adapter and `olivares doctor`. That matrix is not a route of the release install gate,
so this page does not list the installer. It does not certify native package-manager installation:
the release install gate qualifies `.rpm` and `.deb` on the systems below.

The systems the release install gate qualifies are declared once, in
[`packaging/supported-systems.json`](packaging/supported-systems.json); this table is generated
from that list:

<!-- supported-systems -->
| Route | System | Qualified by the release install gate |
| --- | --- | --- |
| Native package, `.rpm` (`dnf install ./olivares-selinux_*.rpm ./olivares_*.rpm`) | AlmaLinux 10 | yes |
| Native package, `.rpm` (`dnf install ./olivares-selinux_*.rpm ./olivares_*.rpm`) | Rocky Linux 10 | yes |
| Native package, `.rpm` (`dnf install ./olivares-selinux_*.rpm ./olivares_*.rpm`) | RHEL 10 (UBI) | yes |
| Native package, `.rpm` (`dnf install ./olivares-selinux_*.rpm ./olivares_*.rpm`) | Fedora 44 | yes |
| Native package, `.rpm` (`dnf install ./olivares-selinux_*.rpm ./olivares_*.rpm`) | Fedora 45 | yes |
| Native package, `.rpm` with zypper (`zypper install --allow-unsigned-rpm ./olivares-selinux_*.rpm ./olivares_*.rpm`) | openSUSE Leap 16.0 | yes |
| Native package, `.deb` (`apt-get update`, then `apt install ./olivares_*.deb`) | Debian 12 | yes |
| Native package, `.deb` (`apt-get update`, then `apt install ./olivares_*.deb`) | Debian 13 | yes |
| Native package, `.deb` (`apt-get update`, then `apt install ./olivares_*.deb`) | Ubuntu 24.04 LTS | yes |
| Native package, `.deb` (`apt-get update`, then `apt install ./olivares_*.deb`) | Ubuntu 26.04 LTS | yes |
| Standalone Docker (`docker run -p 8443`) | Docker Engine, candidate image | yes |
<!-- /supported-systems -->

## Versioning

Releases use **MAJOR.MINOR.PATCH** only: `1.0.0`, `1.0.1`, `1.1.0`, `1.10.0`.
A compatible fix increments PATCH; a backward-compatible feature release increments MINOR; a breaking release increments MAJOR (for example, `2.0.0`).
Tags have no `v` prefix. Olivares AI Community and the licensed build share the release version.
Olivares AI Community container tags follow the release tag and `:latest`. FIPS and STIG images are distributed with Olivares AI Business.


---

## The address a browser reaches the console at

A **bind is not an address.** `--listen :8443` asks the kernel for every interface;
`--listen 127.0.0.1:8443` names a loopback socket. Neither tells the engine the URL your
operators actually type, and behind a reverse proxy the two are never the same thing. Tell
it, with the flag or with the environment key:

```sh
olivares serve --listen :8443 --public-url https://olivares.example.com
# or, the same thing, in the env file / Compose / your orchestrator:
OLIVARES_PUBLIC_URL=https://olivares.example.com
```

A reverse proxy that reaches the engine over plain HTTP, or that rewrites the `Host` header and
sends the browser's in `X-Forwarded-Host`, must also be listed by the address it connects from in
`--login-trusted-proxies` / `OLIVARES_LOGIN_TRUSTED_PROXIES` (for example `127.0.0.1/32` for a
proxy on the same host), because the engine honors `X-Forwarded-Host` and `X-Forwarded-Proto` only
from a listed proxy and otherwise refuses browser sign-in. The page then says that the server does
not trust the proxy, and the server's log names the address the proxy connects from.

Two things depend on it.

1. **The first-boot panel prints it.** Without it the panel falls back to the bind, which
   on a wildcard bind can only offer a same-machine URL: true on the host, useless in the
   message you paste to a colleague.
2. **Passkeys need it.** A passkey relying party has to be a domain name, and the two ways
   an address fails that are refused in different places, by different things:
   - at an **IP address** (`https://10.0.0.7:8443`): the *browser* refuses the ceremony. The
     console still asks the engine for options first, so a request does leave; what the browser
     refuses is the ceremony that would follow.
   - at a **single-label name** other than `localhost` (`https://olivares`): this build's
     *verifier* refuses, and the engine answers the options request with a 503 carrying the
     remedy. That limit is the installed library's, not a rule of the WebAuthn specification.
   - at a **dotted name that is not a valid domain** (`https://my_host.example.com`,
     `https://-lead.example`): the strict-domain rule refuses it. Adding a dot is not the
     remedy here: the name already has one.

   `localhost` is a working relying party, so a local install needs nothing here. Declare
   the name and privileged login works at it **provided** the console is reached at that
   name, over a secure context (https, or the loopback family over http).

The rules, in full:

| | |
|---|---|
| accepted value | an absolute origin, `scheme://host[:port]`, `https` or `http`. No path, no query, no fragment, no credentials: those are refused at start-up and the value is **not** echoed into the log |
| precedence | `--public-url` wins over `OLIVARES_PUBLIC_URL`. Passing the flag **empty** (`--public-url=`) clears an environment setting rather than falling back to it |
| default | empty, no declared address, and the behavior is exactly what it was before |
| scope | `serve`, `quickstart` and `quickstart governed-rag`, each with its own flag |
| when it is read | start-up only. **A change takes a restart**; there is no hot reload and nothing is stored |
| relation to `--listen` | none. It changes no bind, no port and no TLS setting |
| scheme vs transport | declaring `https` while the engine serves plain HTTP, or the reverse, is legitimate when something in front of the engine changes the transport. The panel names the difference, states only the protocol **this** process is serving, and never refuses the combination or claims a particular topology |

If your deployment already pins `OLIVARES_WEBAUTHN_RPID` **and** `OLIVARES_WEBAUTHN_ORIGINS`,
that pair still wins: it is how you keep one relying party across several panel host names.
An origin in that list is **not required to be under the relying-party ID**: WebAuthn Level 3
allows related origins, validated by the browser against
`https://<rp-id>/.well-known/webauthn`. The engine accepts such a pair as configuration; it
neither fetches nor publishes that document, so acceptance at start-up is not evidence that a
browser will complete the ceremony.
The pair is **validated at start-up**: half a pair, an IP, or a name no browser
will accept now refuses the boot with the key to fix, instead of being taken on trust and
failing every ceremony later. Correct the pair, or clear **both** keys, and restart.

## Prerequisite: Git

Git publication is on by default on a fresh installation, and it runs the `git` that is on the engine's `PATH`. The container image includes Git, and the native packages depend on it, so `apt-get install ./…deb` and `dnf install ./…rpm` bring it; `dpkg -i` and `rpm -i` resolve no dependency and stop on a missing one.

---

## Install

<!-- install-methods -->
### Native package: `.rpm` (AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 and Fedora 45)

Install from the signed package repository (`https://packages.olivares.ai`, OpenPGP fingerprint
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`):

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

Run in a POSIX shell (`bash`, `sh`, or `zsh`; not `fish`). If the SHA-256 check fails, the command stops and removes `/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository` (harmless on an existing install, where `rpm` already imported the key).

`dnf` prints its own summary after the package's message. Whatever is left on the screen,
`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` prints the address of the console and the one-time
setup token.

Or download the release `.rpm` directly (qualified by the release install gate on AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 and Fedora 45), verify it
([Verifying a release](#verifying-a-release)), and install it with `dnf`, which brings its
dependencies:

```sh
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} &&
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares_${tag}_linux_amd64.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares-documents_${tag}_linux_amd64.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares-selinux_${tag}_linux_noarch.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep -E " olivares(-documents|-selinux)?_${tag}_linux_(amd64|noarch).rpm\$" checksums.txt | sha256sum -c &&
sudo dnf install -y ./olivares-selinux_${tag}_linux_noarch.rpm ./olivares_${tag}_linux_amd64.rpm ./olivares-documents_${tag}_linux_amd64.rpm && sudo systemctl enable --now olivares
```

The `.rpm` recommends `htop`, which AlmaLinux ships only in EPEL: enable EPEL first
(`sudo dnf install epel-release`) to get it, otherwise dnf skips it and the install goes on.
On AlmaLinux `sftp-server` comes only with `openssh-server`, which the `.rpm` suggests but never
installs, because the default preset enables `sshd` at the next boot; install `openssh-server`
yourself for SFTP.

The `.rpm` requires `bubblewrap`, which Grok Build's own sandbox runs, on every system but RHEL, where it recommends
it: the repositories of the RHEL 10 UBI image do not carry it. dnf installs a recommended package where an enabled
repository carries it; where none does, the product installs and starts without it, and a Grok Build session is
refused, naming the package, until you install `bubblewrap`.

**SELinux (AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 and Fedora 45).** On a host with SELinux's targeted policy the `.rpm` requires
`olivares-selinux`, the product's policy module, which the release publishes beside it as
`olivares-selinux_<version>_linux_noarch.rpm`: download both files and install them together, as the block above does.
The engine then runs in its own SELinux domain (`olivares_t`), and each session, terminal and tool in a confined one.
If the system's SELinux refuses the module, the install fails and names `semodule`'s error. On openSUSE, an install
that also brings in `container-selinux` or `passt-selinux` loads the module at the end of the transaction: when it
loads, `zypper` exits 0; when SELinux refuses it, `zypper` ends with a non-zero exit status while both packages stay
installed, and where SELinux enforces the engine starts no session until the module loads.
An engine that runs outside `olivares_t` on an enforcing host with the module's package installed starts no session,
and `olivares doctor` names the cause.
The package changes no port record another service holds. It labels what it installs and the folders the engine makes
under `/var/lib/olivares`; a folder you add elsewhere (under `/srv`, for example) keeps the type its path has, which the
engine may not use, so label it once, as root, before you add it (`semanage` is in `policycoreutils-python-utils`):

```bash
sudo stat -c %C /srv/team | awk -F: '$3 !~ /^((cephfs|cifs|default|fusefs|mnt|nfs|tmp|unlabeled|user_home|user_tmp|usr|var)_t|olivares_workspace_t)$/ {print; n=1} END {exit (n || !NR)}' && sudo semanage fcontext -a -t olivares_workspace_t '/srv/team(/.*)?' && sudo restorecon -RF /srv/team
```

If the command prints a label, the folder belongs to another service or to the system, and nothing changes: use another
folder. Changing that label would take the folder from its service. `semanage` takes no
space in that expression: write `[[:space:]]` for each one (for `/srv/my team`,
`'/srv/my[[:space:]]team(/.*)?'`), and quote the path for `restorecon`. The console's
refusal of an unlabeled folder names this command with the folder's path, and `olivares dr restore` labels the
folders it restores outside `/var/lib/olivares` this way. Two booleans, on by
default, let the product use the ports the base policy keeps: `olivares_engine_bind_http` lets the engine listen on
8443 (`http_port_t`), and `olivares_engine_connect_local_models` lets a session use a local model runtime on 1234, 8000
or 8080 (LM Studio, vLLM and llama.cpp's defaults): the engine and the session's tool connect to it, and the session
listens on its port inside its own network namespace. If you do not need one, turn it
off with `sudo setsebool -P <boolean> off`. Erasing `olivares-selinux` removes its module and every local SELinux
record that names one of its types or booleans: its port records, the records of the folders you labeled, and the
booleans you set. The files in those folders then get the labels their paths have by default. An update keeps the
module, the records and the labels.

### Native package: `.rpm` with zypper (openSUSE Leap 16.0)

The release install gate qualifies the `.rpm` with `zypper` on openSUSE Leap 16.0. openSUSE Leap 16 runs SELinux with
the targeted policy, so the `.rpm` requires `olivares-selinux`, the product's policy module: download both files,
verify them ([Verifying a release](#verifying-a-release)) and install them together:

```sh
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} &&
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares_${tag}_linux_amd64.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares-documents_${tag}_linux_amd64.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares-selinux_${tag}_linux_noarch.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep -E " olivares(-documents|-selinux)?_${tag}_linux_(amd64|noarch).rpm\$" checksums.txt | sha256sum -c &&
sudo zypper install -y --allow-unsigned-rpm ./olivares-selinux_${tag}_linux_noarch.rpm ./olivares_${tag}_linux_amd64.rpm ./olivares-documents_${tag}_linux_amd64.rpm && sudo systemctl enable --now olivares
```

Then `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token` prints the address of the console and the
one-time setup token.

The release signs `checksums.txt`, not each `.rpm`, so `zypper` sees packages with no signature of their own and
refuses them unless told otherwise: `--allow-unsigned-rpm` is safe only after the `cosign` and `sha256sum` checks
above have passed. `zypper` brings the dependencies from the distribution's repositories (`container-selinux`,
`passt-selinux` and `policycoreutils-python-utils` among them). The engine then runs in its own SELinux domain
(`olivares_t`), as on the RHEL family, with the same two booleans. On a running systemd host the package starts the
service; the last command does when it did not. When upgrading an existing installation with `zypper update olivares`,
`zypper` does not install newly recommended packages automatically: pass `./olivares-documents_${tag}_linux_amd64.rpm`
beside `olivares` as shown above (or run `sudo zypper install olivares-documents` when using a repository). If firewalld runs, open the port with
`sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`. SUSE Linux Enterprise Server is
not qualified by the release install gate.

### Native package: `.deb` (Debian 12, Debian 13, Ubuntu 24.04 LTS and Ubuntu 26.04 LTS)

Install from the signed package repository (`https://packages.olivares.ai`, OpenPGP fingerprint
`AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`):

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

Run in a POSIX shell (`bash`, `sh`, or `zsh`; not `fish`). If the SHA-256 check fails, the command stops and removes `/etc/apt/sources.list.d/olivares.sources` (on an existing install, this removes the repository configuration until the next verified run).

The package's last lines are the address of the console and the command that prints the one-time setup token,
`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`; on Ubuntu, `needrestart` may add its own lines after
them.

Or download the release `.deb` directly (qualified by the release install gate on Debian 12, Debian 13, Ubuntu 24.04 LTS and Ubuntu 26.04 LTS), verify it
([Verifying a release](#verifying-a-release)), and install it with `apt-get` after
`apt-get update`: a machine whose package lists are empty cannot resolve the package's
dependencies.

```sh
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} &&
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares_${tag}_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/olivares-documents_${tag}_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/$tag/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep -E " olivares(-documents)?_${tag}_linux_amd64.deb\$" checksums.txt | sha256sum -c &&
sudo apt-get update && sudo apt-get install -y ./olivares_${tag}_linux_amd64.deb ./olivares-documents_${tag}_linux_amd64.deb && sudo systemctl enable --now olivares
```

The `.deb` recommends `olivares-documents` (the offline MarkItDown document converter for PDF, Office, CSV, and other documents, installed automatically on fresh installs from `packages.olivares.ai`, on `apt-get install --only-upgrade olivares`, or passed beside `olivares` above; omit it on minimal hosts with `--no-install-recommends`; hosts upgraded with plain `apt-get upgrade` or `unattended-upgrades` do not pull newly recommended packages automatically and install it once with `sudo apt install olivares-documents`) and `htop`. It only suggests `openssh-sftp-server`, which only the SFTP listener
(`OLIVARES_SESSIONS_SFTP_LISTEN`) needs: install it with `sudo apt install --no-install-recommends openssh-sftp-server`,
so that it brings no SSH server.

### What the packages install

Each package installs the binary to `/usr/bin/olivares`, an example env file, a no-login
`olivares` service user, the data dir `/var/lib/olivares` and a **hardened systemd unit**. On `.deb` and `.rpm` hosts, `olivares` also recommends `olivares-documents`, which installs the offline MarkItDown converter (`/usr/lib/olivares/markitdown`) with a self-contained Python 3.12 runtime and the hash-locked wheel closure so local document conversion works regardless of the distribution's system Python version. Document conversion requires a Linux kernel with Landlock enabled (ABI 1 or later, covering Debian 12 and all later supported Linux systems); on kernels without Landlock, document conversion is refused and **Settings > Modules** reports Documents as unavailable. Tarball, `.apk`, Arch Linux, and macOS installs do not bundle the converter. A new
install on a running systemd host enables and starts the service and prints the address to open
from another machine and the command that shows the one-time setup token; it never prints the
token itself. In a container build, a chroot or an installer, or when the unit is masked, it does
not start it.
The packages open nothing in a host firewall. The `.rpm` and `.deb` ship the firewalld service `olivares` (8443/tcp and
8444/tcp): `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`. The `.deb` also ships the
ufw application profile «Olivares AI»: `sudo ufw allow 'Olivares AI'`. The install message prints the matching command when
firewalld or ufw is running and admits neither port, and `sudo olivares doctor` warns about it (check `host-firewall`; on a packaged install, run `olivares doctor` with `sudo` so it checks the system install rather than a user-mode directory).

Each package also installs the command documentation, written from the same text as
`--help`: a section 1 man page per command (`man olivares`, `man olivares-session-start`)
under `/usr/share/man/man1`, and shell completions for bash
(`/usr/share/bash-completion/completions/olivares`), zsh (`_olivares` in
`/usr/share/zsh/vendor-completions` on Debian and Ubuntu, `/usr/share/zsh/site-functions`
elsewhere) and fish (`/usr/share/fish/vendor_completions.d/olivares.fish`). Bash needs the
`bash-completion` package; zsh needs `compinit` in your `~/.zshrc`.

A person's terminal uses `htop`, and the SFTP listener uses the system's `sftp-server`. The
packages name them as weak dependencies, which `dpkg -i` and `rpm -i` ignore; install with
`apt-get` or `dnf` as above to get them.

Start it and read the one-time setup token:

```sh
# systemd hosts (the console answers on every interface; see the env file to restrict it)
sudo systemctl enable --now olivares
# The journal, which other accounts than root can read, never shows the one-time setup token:
# mint it on this terminal, as root.
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

**Configure it the guided way (recommended).** Rather than hand-editing the env file,
run the expert installer: it picks a profile, asks only what that profile needs,
validates every value, and writes a structured env file with secrets kept out of it
(referenced as `file:<path>`).

```sh
sudo olivares setup            # interactive: eval | single-node-prod | postgres-prod | k8s
# …then apply it:
sudo systemctl restart olivares
```

For **Postgres**, provision the least-privilege roles from the binary first (no SQL by
hand) and verify them before you boot:

```sh
olivares db init  --superuser-dsn "postgres://postgres@db:5432/postgres" \
  --app-role olivares_app --app-password-file /run/secrets/app_password \
  --admin-role olivares_admin --admin-password-file /run/secrets/admin_password
#   add --owner-role for the owner-split role
olivares db check --dsn "postgres://olivares_app@db:5432/olivares?sslmode=verify-full"
```

Olivares AI Community reads the list of every tenant at each start, so give the server the admin role too
(`--admin-dsn`). With the application role alone the first start creates the tables and then stops with
`cross-tenant enumeration is not authoritative on this store`.

On a stock distribution cluster (Debian's `postgresql` package, for one) the `postgres`
role signs in only by peer authentication on the local socket and has no password, so
neither `olivares setup` nor `db init`, run as root, can use it. Give it a password once;
`psql` asks for it without showing it:

```sh
sudo -u postgres psql -c '\password postgres'
```

Then answer setup's «Superuser / maintenance DSN» with
`postgres://postgres:<password>@localhost:5432/postgres` (percent-encode `@`, `:` and `/`
in the password), which is not shown as you type, or with a `file:<path>` or `env:<VAR>`
reference to it, such as a 0600 file holding the DSN, as `db init --superuser-dsn` takes.
Setup reads every password with echo off at a terminal; scripted setup, with answers piped
on standard input, still takes each secret as a line of text, or as such a reference. The server must accept passwords on local TCP connections, as Debian's
`pg_hba.conf` does (`scram-sha-256`): where its `host` lines for `127.0.0.1/32` and
`::1/128` say `ident` or `peer`, change them to `scram-sha-256` and reload PostgreSQL,
because the service's own roles sign in with passwords too.

The `postgres-prod` profile also asks for an audit signing key that IT holds: the key that
signs every event of the record. Make it once and keep a copy with your backups, since a
restore on another machine needs the same key:

```sh
sudo install -d -m 0750 -g olivares /etc/olivares/pki
sudo openssl genpkey -algorithm ed25519 -out /etc/olivares/pki/audit-ed25519.pem
sudo chgrp olivares /etc/olivares/pki/audit-ed25519.pem
sudo chmod 0640 /etc/olivares/pki/audit-ed25519.pem
```

Setup reads every key file it is given as the engine will, as the `olivares` account, and
asks again with the fix when the engine would refuse it (an operator TLS key must be
`olivares`-owned at 0600).

`olivares config generate …` is the non-interactive twin for CI/config-management.
Prefer to edit `/etc/olivares/olivares.env` directly? It is preserved across upgrades:

```sh
# restrict the console to this host, or switch to Postgres, pin a TLS cert, etc.
# These flags are appended after the unit's own, and the later flag wins.
OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444
```

The default listeners are the **dual-stack wildcard** (`:8443` / `:8444`) with a self-signed
cert generated on first boot. Secure by default is the TLS, the absence of any default
credential and the single-use setup token, not the bind
([`docs/SECURITY-HARDENING.md`](docs/SECURITY-HARDENING.md)). Uninstalling never
deletes `/var/lib/olivares`: it holds the append-only audit ledger and signing key; remove
it by hand if you really mean to.

### Docker

**Qualified** by the release install gate (see [qualification](#installation-qualification)).

Multi-arch (amd64/arm64), non-root (uid 65532), on a digest-pinned AlmaLinux 10 base, the system of
Olivares AI Server, with Node.js 24, Python 3 and uv for the agent tools that Olivares AI installs into
the data volume. On amd64 the image needs a processor with x86-64-v2, which every 64-bit Intel and AMD
processor from about 2009 on has; older processors and the qemu64 and kvm64 CPU models of virtual
machines are not supported, so give a virtual machine the host's CPU model or x86-64-v2. On a processor
without it the container prints what the processor lacks and stops with exit code 15.
Run it: secure by default (TLS on, no default credentials, a one-time setup token) with a
persistent data volume:

```sh
command -v cosign >/dev/null || { echo 'Install cosign first: https://docs.sigstore.dev/cosign/system_config/installation/' >&2; false; } &&
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img=docker.io/olivaresai/olivares:$tag && { docker pull $img || { img=ghcr.io/olivaresai/olivares:$tag && docker pull $img; }; } &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' $img) &&
cosign verify "$img" \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf >olivares-sessions.apparmor &&
  test -s olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares --hostname olivares -p 8443:8443 -p 8444:8444 \
  --security-opt no-new-privileges --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined --device /dev/net/tun \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  "$img" \
  serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```

`OLIVARES_PUBLIC_URL` is the address people open from other machines. Inside the container the server sees only the container's own name and addresses, so its certificate, the address it prints and its passkeys follow this setting: `hostname -f` gives this host's full name. If people reach the server by another name, put that name there, with the port the first `-p` publishes.

The block runs the image by the digest it verified, not by the tag. Docker Hub gets a new release some
minutes after GitHub; until then the block takes the same image, with the same digest and signatures, from
`ghcr.io`.

A session runs its agent tool in its own user, network and mount namespaces, and on a server of
two or more people in its own PID and IPC namespaces too, so it sees only its own processes. Docker's
default seccomp profile refuses them. The image ships the profile that allows exactly those, the one in
`deploy/seccomp/olivares-sessions.json`, and the first `docker run` reads it from the
image you verified. Where Docker uses AppArmor (Debian and Ubuntu, among others), its default AppArmor
profile refuses the mounts of a session and, on Debian 13, Ubuntu 24.04 and later with Docker before
29.5, its user namespaces too, so the block also loads the session AppArmor profile from the image and
selects it.

A container started without these options serves the console, but its terminals and tool sessions do
not start. If only the AppArmor profile is missing and the user namespaces are allowed, the sessions
of one person start, and no session starts when the server has a second person. The first steps of the
console, the **People** page and the refusal itself name the option that is missing. A platform that
creates the container from a template cannot load an AppArmor profile: load it on the host yourself,
once, with the commands in the block.

The option `--security-opt systempaths=unconfined` is for that server of two or more people:
each session mounts a `/proc` of its own there, and the kernel refuses that mount while Docker covers
entries of the container's `/proc`. Without the option such a session is not started, and the refusal
names the option. The session AppArmor profile refuses the paths Docker stops covering;
[SECURITY.md](SECURITY.md#what-a-sessions-own-view-of-processes-changes-in-each-deployment) lists what
was measured, with and without AppArmor, on Ubuntu 24.04 with Docker 29.

`--device /dev/net/tun` gives each session a network of its own (pasta, in the image) with a route to your
network. Without it a session reaches HTTP and HTTPS through its proxy only, and Git over SSH or a database on
your network does not answer.

Then ask the container where it is, and finish setup:

```sh
docker exec olivares olivares first-boot
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
```

The first prints the address or addresses the console answers at and whether setup is still
pending; the second prints the one-time token, which is shown once and stored only as a hash.
If that token is gone and no administrator exists yet, mint a replacement with
`docker exec olivares olivares first-boot --new-token`, no restart, and the previous token
stops working.

You can also choose the token, for example on a platform that generates a value and shows it on its
form. Start the container with at least 32 random characters in `OLIVARES_SETUP_TOKEN` (`openssl rand
-hex 32` prints 64), or put them in a file in the container and name it in `OLIVARES_SETUP_TOKEN_FILE`.
The server then prints no token. It refuses to start with a short or guessable one, and it no longer
reads the setting when the first account exists. A person who administers Docker can read a variable
with `docker inspect`, so use the file where you can.

**Olivares AI Engineer or Olivares AI Business.** Keep this image and activate the license in the
running container:

```sh
docker exec -it olivares olivares activate
```

Paste the activation key from your license email when it asks. The command activates the key,
downloads the licensed build of the image's version, verifies it with the key that the image carries,
keeps it in the data volume and restarts the server on it. The container keeps its ID, its data and
its configuration, and it keeps the licensed build after a restart, a recreate and a new image. The
command is the same with Compose. To activate at the first start with no prompt, set
`OLIVARES_ACTIVATION_KEY_FILE` to a file in the container that holds the key.
[Install a license](docs-site/src/content/docs/how-to/install-a-license.md#docker-and-compose) says
what each refusal means.

**Back up and restore.** The server keeps its data in the `olivares-data` volume and runs as the
image's user, uid 65532: back it up and restore it with one-off containers of the same image on
that volume, with the passphrase and the bundles in host directories that user owns
([Back up and restore](docs-site/src/content/docs/how-to/backup-and-restore.md#in-a-container)
says why each step is there). Once, on the server:

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo sh -c 'umask 077; openssl rand -base64 32 > /srv/olivares-dr/passphrase'
sudo chown 65532:65532 /srv/olivares-dr/passphrase
```

Back up and verify, while the server keeps running:

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups \
  --entrypoint olivares "$img" dr backup --data-dir /var/lib/olivares --engine sqlite \
  --out /backups/olivares-dr.drbundle --passphrase-file /dr/passphrase
docker run --rm -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr verify --in /backups/olivares-dr.drbundle \
  --passphrase-file /dr/passphrase
```

On the second machine, after starting a new server there with the block above and copying the
bundle and the passphrase to it:

```bash
sudo install -d -m 0700 -o 65532 -g 65532 /srv/olivares-dr /srv/olivares-backups
sudo install -m 0600 -o 65532 -g 65532 olivares-dr.drbundle /srv/olivares-backups/
sudo install -m 0600 -o 65532 -g 65532 passphrase /srv/olivares-dr/
```

```bash
img=$(docker inspect --format '{{.Image}}' olivares)
docker stop olivares
docker run --rm -v olivares-data:/var/lib/olivares \
  -v /srv/olivares-dr:/dr:ro -v /srv/olivares-backups:/backups:ro \
  --entrypoint olivares "$img" dr restore --in /backups/olivares-dr.drbundle \
  --data-dir /var/lib/olivares --engine sqlite --passphrase-file /dr/passphrase \
  --force --operator "<your name>" --reason "<why>"
docker start olivares
```

`--listen :8443` is the container-safe bind: Go listens dual-stack (IPv4+IPv6), and on
IPv6-disabled kernels it still serves IPv4. `0.0.0.0:8443` would bind IPv4 only. The host
mapping decides exposure: `-p 8443:8443` publishes on every host interface, which is the
default for a server; use `-p 127.0.0.1:8443:8443` (or `-p [::1]:8443:8443` for IPv6) to keep
it on the host itself. A published Docker port is DNAT'd ahead of a host firewall's INPUT
chain, so restricting it here, not with `ufw deny 8443`, is what closes it.

**Behind a proxy in a container.** Traefik, nginx or Caddy in a container of its own, or the proxy of
a platform, can hold the certificate and connect to the server over plain HTTP on a Docker network
that both share. In the block above, make these changes:

- Leave out both `-p` options. Nothing on those ports is encrypted then, so never publish them.
- Add `--network <network of the proxy>` and `-e OLIVARES_PLAIN_HTTP_BEHIND_PROXY=true`.
- Set `OLIVARES_PUBLIC_URL` to the `https://` address of the proxy. The server refuses to start
  without it.
- Add `-e OLIVARES_LOGIN_TRUSTED_PROXIES=<range of that network>`. This command prints the range:
  `docker network inspect <network of the proxy> --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}'`.

Then send the domain to `http://olivares:8443`.
[Deploy with Docker](docs-site/src/content/docs/how-to/docker-deployment.md#the-proxy-runs-in-a-container)
has the same deployment as one file.

The synthetic demo estate is **loopback-only by construction** and cannot be published: it mints
a superadmin whose password is in the public source tree, so the engine refuses `--seed-demo` on
any non-loopback bind, and refuses `--insecure` there too. In Docker that means sharing the
host's network namespace (Linux):

```sh
docker run --rm --network host --tmpfs /data:uid=65532,gid=65532 \
  docker.io/olivaresai/olivares:latest \
  serve --seed-demo --insecure --listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444 --data-dir /data
```

If you would rather not share the network namespace, run the demo from the binary instead:
`olivares` with the same `serve` line, and an empty folder of your own after `--data-dir`.

The packaged systemd unit binds `--listen=:8443`: every interface, like the engine's own default.
To restrict the service to its own host, put
`--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444` in `OLIVARES_EXTRA_ARGS` in
`/etc/olivares/olivares.env`: those flags are appended after the unit's own, and the later flag
on the command line wins.

The official image is `docker.io/olivaresai/olivares` (Docker Hub). `ghcr.io/olivaresai/olivares`
is the **fallback**: the release pipeline builds and signs on ghcr.io and then copies the same
content to Docker Hub **by digest** (`cosign copy`), so both coordinates resolve to identical
layers, signatures and attestations. Docker Hub applies a rate limit to **anonymous** pulls;
ghcr.io does not rate-limit anonymous pulls of public images: `docker login` on Docker Hub, or
switch the host to `ghcr.io`, if a CI node or a large fleet hits the ceiling. Tags: one per
release, such as `:$tag` in the block above (pin a release), and `:latest`. Both are
multi-arch (amd64/arm64). The Olivares AI Business FIPS and STIG variants (STIG-profiled UBI base,
amd64 only) are distributed with Olivares AI Business, not on these coordinates: see
[SCP-09](docs/SCP-09-FIPS-STIG.md). **For production, pin by digest**
(`docker.io/olivaresai/olivares@sha256:…`); the mutable tags above are for evaluation only. Verify
a pinned digest against the release it came from (`$tag` in the block above): `cosign verify
docker.io/olivaresai/olivares@sha256:<digest> --certificate-identity
https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag
--certificate-oidc-issuer
https://token.actions.githubusercontent.com` (the same verification works identically against the
`ghcr.io/olivaresai/olivares` fallback: same digest, signatures and attestations).
<!-- /install-methods -->

Once it is installed, the four outcomes an operator actually has (connect Claude Code
under governance, launch a governed session, verify the evidence ledger, and recover a
failed delivery) are written as CLI recipes in
[`docs/CLI-RECIPES-BY-OUTCOME.md`](docs/CLI-RECIPES-BY-OUTCOME.md). Each one crosses
several command groups, so no single `--help` can hold it; every command on that page is
gated against the real command tree by a test.

## Verifying a release

The two required links need only cosign and `sha256sum`, run in the directory holding the
downloaded artifacts, as the [package blocks](#install) above do: `cosign
verify-blob` checks that this repository's release workflow signed `checksums.txt` on the tag
you name, then `sha256sum --ignore-missing -c checksums.txt` checks each download against it.
A fresh AlmaLinux, Debian or Ubuntu machine has `sha256sum` but not cosign: install cosign 2 first,
from your distribution if it packages it or from Sigstore's
[installation page](https://docs.sigstore.dev/cosign/system_config/installation/).

For the full chain, run [`scripts/verify-release.sh`](scripts/verify-release.sh) from a source
checkout of the release tag, in that same directory. It is not a release asset: running it
trusts the checkout, so read it first.

```sh
/path/to/olivares/scripts/verify-release.sh                  # keyless / Sigstore (default)
/path/to/olivares/scripts/verify-release.sh --key /path/to/operator-cosign.pub # key-based (your own key pair)
/path/to/olivares/scripts/verify-release.sh --offline --key /path/to/operator-cosign.pub
```

It checks, in order: the cosign signature over `checksums.txt`, the SHA-256 of each
artifact, the SBOM and OpenVEX attestations of the container image by digest, and the SLSA build provenance. The provenance step
fails, for every release version, when `slsa-verifier` is not installed, the release's
`*.intoto.jsonl` is absent, or no archive is there to check it against; only `--no-provenance`
skips it, and the run then says provenance was NOT verified. Details: [`docs/RELEASE-VERIFICATION.md`](docs/RELEASE-VERIFICATION.md).

## Upgrading & uninstalling

Schema migrations apply **automatically and idempotently on boot** (the online
expand-contract model), so an upgrade is just a new binary/image over the same data
directory. The full procedure (verifying the new image, the per-path steps, **rolling
back safely** (roll back the binary, not the schema), inspecting migration state with
`sudo -u olivares olivares migrate status --data-dir /var/lib/olivares`, and which config changes need a restart) is the
[Upgrade & rollback runbook](docs/UPGRADE-AND-ROLLBACK.md). The short version:

- **Automatic updates:** no release installs itself on a system as shipped, a security release included.
  [How to turn that on](https://docs.olivares.ai/how-to/install-from-packages/#automatic-updates) with each package manager, and at
  what hour the service then restarts.
- **Packages:** `sudo apt-get update`, then `apt-get install ./…deb` / `dnf install ./…rpm` the new version, then `systemctl restart
  olivares`; your `/etc/olivares/olivares.env` is preserved. On systemd package upgrades
  and edition switches, the first start captures a pre-migration snapshot under
  `/var/lib/olivares/backups/pre-upgrade/` (keeping the last 3 completed snapshots; a full
  disk refuses before any migration). On PostgreSQL, configure `--admin-dsn` in
  `/etc/olivares/olivares.env` and install `pg_dump` before upgrading or switching
  editions; same-version reinstalls need no snapshot and are not refused. `apt remove` / `rpm -e`
  applies the same validated preserve policy and **keeps** `/var/lib/olivares`,
  its configuration, audit ledger and keys. The hook also stops and disables the service.
  Run the manifest-checked purge before removing the package if erasure is intended; never
  replace it with an unbounded `rm -rf`. On the rpm systems a configuration file you changed is kept as
  `/etc/olivares/olivares.env.rpmsave`. Installing the package again later enables and starts
  the service on the data that was kept, as on a first install. On Debian and Ubuntu a service you had
  disabled stays disabled, and stopped if it was not running, until you purge the package; on the rpm systems
  the removal ends that choice, as for every package there. On a licensed server, release the
  license with `sudo olivares deactivate` before removing the package.
- **Docker:** pull and verify the new `docker.io/olivaresai/olivares` digest (the
  `ghcr.io/olivaresai/olivares` fallback is identical by digest) and recreate the
  container; the data volume persists.

Every install **backs itself up daily** (02:00 UTC, 30 days kept) and **tests a restore
weekly** from its first start. The bundles go to `backups/` in the data directory, sealed
with the generated `dr-recovery.key` beside it unless `OLIVARES_DR_PASSPHRASE_FILE` names
your own passphrase file. An upgrade never replaces a schedule you changed or turned off,
and an install that already holds bundles in `backups/` keeps every one: its retention
stays off until you set it (on an active-passive pair, see the runbook). The bundles share free space with the live data, so watch
that disk on a large install.
Before upgrading, run `sudo -u olivares olivares dr status` (or `olivares dr status` after `olivares login`) and check that the last backup completed. That
copy and its key are on the same disk as the data, so keep one of each off the host
([`docs/DR-RUNBOOK.md`](docs/DR-RUNBOOK.md)), and re-verify the new artifact before you
switch to it.

For a local removal, inspect the exact ownership record first. The command validates the
whole record against the `install_layout` in the distribution index before its first
mutation; an unexpected path returns 2. A custom data directory (`layout: custom`) is
admitted by shape, not by list, and only when the installed unit's `ExecStart=` executes
the engine with the same directory, or when a preserve already removed that unit and left
its uninstall witness beside the service configuration; preserve then purge therefore
works in that order, and a purge interrupted inside the data tree can be retried. An
explicitly selected external workspace is listed as kept and never removed. Preserve
keeps configuration, data, logs and keys. Purge requires a TTY confirmation or `--yes`
and removes only indexed paths:

```sh
sudo olivares uninstall --plan --data-dir /var/lib/olivares
sudo olivares uninstall --preserve --data-dir /var/lib/olivares
sudo olivares uninstall --purge --data-dir /var/lib/olivares --yes
```

A quickstart or `serve` installation writes no ownership manifest: `olivares
uninstall` names that and refuses. Remove such an installation by stopping the engine,
removing the `olivares` binary and deleting its data directory.

To move an estate, create a DR bundle before purge, install the destination, then use
`olivares dr restore`. The bundle authenticates its manifest and every payload with
`hmac-sha256-kek-v1`; restore refuses an export from a newer engine before writing. A
separately authenticated bundle without the keyed manifest signature needs the explicit
migration exception `--allow-legacy-unsigned`. See the DR runbook for custody and
continuity verification.

**Olivares AI Community → commercial build (in place).** With a valid license installed,
`olivares upgrade --edition engineer` for an Olivares AI Engineer license, or `olivares upgrade --edition business`
for an Olivares AI Business license (with `OLIVARES_UPGRADE_TOKEN` set from the portal's Downloads page, or
on a connected installation with nothing set; `--enterprise` is the older spelling of `--edition business`) downloads the
signed commercial binary (the flag names the commercial artifact channel, not the edition),
verifies its signature **offline** (a tamper aborts, the running binary untouched) and swaps
it in atomically with a kept backup. Then restart and, on Olivares AI Business, turn on the add-ons with
`olivares enterprise enable <preset>` (`starter` / `regulated` / `full`): a governed,
audited activation that shows a diff first and stages any add-on needing a secret or a review.
The preset names are command arguments; they are not editions and do not map one to one to
the four Olivares AI Business capability families.
On a deb, rpm or openSUSE install the package manager owns `/usr/bin/olivares`, so this command is refused, with or
without `--target` (exit 2, before any download): the next package update would put the Community build back over a
swapped file. On a package install the edition switch is a package switch: `sudo olivares activate` asks for your
activation key and installs `olivares-business` through apt, dnf or zypper, which replaces `olivares` and stays across
package updates. With a license file instead of a key, the licensed package comes from the entitled package channel,
after `olivares license connect start` has bound the server to your purchase and the purchase owner has approved it in
the customer portal; then `olivares license connect apt-refresh` or `dnf-refresh` (as root) writes the channel's
repository, and you install `olivares-business` with the package manager
(steps in [Install a license](https://docs.olivares.ai/how-to/install-a-license/)). On PostgreSQL, ensure `--admin-dsn`
is configured in `/etc/olivares/olivares.env` and `pg_dump` is installed first: the console and CLI switcher refuse before
touching packages if either is missing, while a manual package-manager swap installs `olivares-business`, leaves
PostgreSQL untouched and unmigrated, and leaves `olivares` stopped with instructions to add the missing prerequisite and
run `sudo systemctl start olivares`. A server switched with `--target`
before 1.0.2<!-- release-fixed --> comes out of that state with `sudo olivares activate` (a server still on the older
build, which has no `activate`, takes the ordinary package update first). `--check` still shows the plan.
See the [Upgrade & rollback runbook §7](docs/UPGRADE-AND-ROLLBACK.md#7-editions-and-the-in-place-upgrade-community--commercial-build).
