<div align="center">
<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/readme-hero-dark.webp">
  <img src=".github/assets/readme-hero-light.webp" width="840" alt="Olivares AI. Every AI tool. One server. Any browser. Where your AI comes together. The Olivares AI console Overview at example.olivares.ai showing inline approval, six concurrent sessions across workspaces, ready tools and a verified signed record, with Claude Code, Antigravity, OpenCode, Kimi Code, Codex, Grok Build, Qwen Code, Mistral Vibe and Ollama">
</picture></a>

Run the official AI coding agents and your local models on a Linux server you own, for one builder, an engineering team or every department, with nothing installed on anyone's desktop.

[Install](#install) · [First session](#first-session) · [Editions](#editions) · [Documentation](https://docs.olivares.ai) · [Releases](https://github.com/olivaresai/olivares/releases)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSING.md)
[![SDK & connectors: Apache-2.0](https://img.shields.io/badge/SDK%20%26%20connectors-Apache--2.0-blue)](LICENSING.md)
[![Latest release](https://img.shields.io/github/v/release/olivaresai/olivares?color=28282B&label=release)](https://github.com/olivaresai/olivares/releases/latest)
[![OpenSSF Best Practices](https://www.bestpractices.dev/projects/13231/badge)](https://www.bestpractices.dev/projects/13231)
[![Contributor Covenant](https://img.shields.io/badge/Contributor%20Covenant-2.1-4baaaa)](.github/CODE_OF_CONDUCT.md)

**English** · [Español](docs/i18n/README.es.md) · [简体中文](docs/i18n/README.zh.md) · [Русский](docs/i18n/README.ru.md) · [日本語](docs/i18n/README.ja.md) · [Deutsch](docs/i18n/README.de.md) · [Français](docs/i18n/README.fr.md) · [Українська](docs/i18n/README.uk.md) · [한국어](docs/i18n/README.ko.md) · [Português](docs/i18n/README.pt.md)

</div>

This repository is **Olivares AI Community**: the open-source server, engine and web console. It is free under AGPL-3.0, with no limit on people. Olivares AI Engineer and Olivares AI Business add more on the same server: see [editions](#editions).

## Quick install

**Linux server** (AlmaLinux 10, Rocky Linux 10, RHEL 10, Debian 12 and 13, Ubuntu 24.04 and 26.04: signed package with its service):

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
```

**Other Linux** (user-only binary, hosts without AppArmor userns restriction) or **macOS** (CLI and web console; agent sessions need a Linux host or Docker Desktop):

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
olivares quickstart
```

**Windows (WSL 2, PowerShell as administrator)**:

```powershell
irm https://olivares.ai/olivares/install.ps1 | iex
```

Signed package repository one-liners, Docker, Compose, Olivares AI Server ISO/qcow2/OVA, Homebrew, and source builds are in [Install](#install) and [`INSTALL.md`](INSTALL.md).

### First session

1. **Read the one-time setup token.** `olivares quickstart` prints it directly. After a package or Docker install:

   ```sh
   # after a package install
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   # after Docker
   docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
   ```

2. **Open `https://<server>:8443` from any browser** and trust the server CA once at `https://<server>:8443/trust`. On a host running `firewalld` or `ufw`, open the service ports first:

   ```sh
   # firewalld
   sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
   # ufw
   sudo ufw allow 'Olivares AI'
   ```

3. **Create the first administrator** with the token, add a tool or provider under **Tools**, and start a session under **Sessions**.

Walkthrough with screenshots: [Your first hour](https://docs.olivares.ai/how-to/first-hour/) · [Install on your network](https://docs.olivares.ai/how-to/install-on-your-network/).

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/readme-session-dark.webp">
  <img src=".github/assets/readme-session-light.webp" width="840" alt="An active Claude Code session in the Olivares AI console for Larkspur Freight: conversation with inline approval, native subagent lineage across four agents, an inline Go diff in internal/store/invoice.go with Commit and Create PR actions, and a split host terminal running go test and git diff">
</picture>
<br><sub><b>A session at work.</b> Native subagent lineage, inline approvals, inline Go diffs ready for Commit and Create PR, and a split host terminal beside the agent.</sub>
</p>

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/readme-overview-dark.webp">
  <img src=".github/assets/readme-overview-light.webp" width="840" alt="The Overview of the Olivares AI Community console for Larkspur Freight: today's sessions and approvals, the requests that need an answer, the sessions at work in Claude Code, Antigravity and OpenCode, and each account's 5-hour and weekly limits">
</picture>
<br><sub><b>Overview.</b> What needs your answer, the sessions at work across tools, and your own accounts' 5-hour and weekly limit windows (included in Community; the full Usage page, per-person quotas, and shared-account limits are in Engineer).</sub>
</p>

## What you get

- **Sessions in the browser.** Start, follow, stop and resume sessions, and follow every tool call and subagent as it runs. A session keeps running on the server when a laptop closes.
- **Your own providers and local models.** A vendor sign-in, an API key, an OpenAI-compatible endpoint, or a model on your own GPUs. A stored key stays on the server: each session gets a token of its own, never the key.
- **A terminal, files and Git.** Several terminals on the Linux host beside the agent, a file browser, the diff of every change, and Git through to the pull request.
- **Sessions confined by the kernel.** Each session runs confined on Linux, and each person's sessions, transcripts and accounts are their own, the administrator's included. How far the confinement reaches depends on the tool: [supported tools](https://docs.olivares.ai/reference/supported-tools/).
- **Approvals, an emergency stop and a signed record.** You answer the questions your agent raises, one switch stops every session, and [`olivares audit verify`](https://docs.olivares.ai/start/quickstart/#7-check-the-signed-record) checks the hash-chained, Ed25519-signed record of what ran.
- **Deny-closed checks.** Olivares AI checks an action before it runs at four deny-closed enforcement points. Olivares AI Community holds two of them: the Claude Code hook and the MCP tool-call gate.
- **No limit on people.** Local users without seat counts. Every install backs itself up daily and tests a restore weekly.

## The tools it runs

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools/claude-code-dark.png"><img src=".github/assets/tools/claude-code-light.png" height="34" alt="Claude Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools/antigravity-dark.png"><img src=".github/assets/tools/antigravity-light.png" height="34" alt="Antigravity"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools/opencode-dark.png"><img src=".github/assets/tools/opencode-light.png" height="34" alt="OpenCode"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools/kimi-code-dark.png"><img src=".github/assets/tools/kimi-code-light.png" height="34" alt="Kimi Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools/codex-dark.png"><img src=".github/assets/tools/codex-light.png" height="34" alt="Codex"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools/grok-build-dark.png"><img src=".github/assets/tools/grok-build-light.png" height="34" alt="Grok Build"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools/qwen-code-dark.png"><img src=".github/assets/tools/qwen-code-light.png" height="34" alt="Qwen Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools/mistral-vibe-dark.png"><img src=".github/assets/tools/mistral-vibe-light.png" height="34" alt="Mistral Vibe"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools/cursor-cli-dark.png"><img src=".github/assets/tools/cursor-cli-light.png" height="34" alt="Cursor CLI"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools/github-copilot-dark.png"><img src=".github/assets/tools/github-copilot-light.png" height="34" alt="GitHub Copilot"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools/muse-code-dark.png"><img src=".github/assets/tools/muse-code-light.png" height="34" alt="Muse Code"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools/glm-agent-dark.png"><img src=".github/assets/tools/glm-agent-light.png" height="34" alt="GLM Agent"></picture>
</p>

Each tool is its vendor's own program, unmodified, from its vendor or the ACP Registry. It signs in with each person's own account, or runs on a provider you add once on the server where the tool accepts one: an Anthropic, OpenAI, Google Gemini, xAI, DeepSeek, Mistral, Moonshot, Z.ai or OpenRouter key, an OpenAI-compatible endpoint, or a local model on Ollama, vLLM, llama.cpp or LM Studio. What each tool can do in a session: [supported tools](https://docs.olivares.ai/reference/supported-tools/).

## Install

The server runs on Linux (or in Docker Desktop on macOS and Windows); people use the console from a browser on any system.

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/almalinux-dark.png"><img src=".github/assets/systems/almalinux-light.png" height="34" alt="AlmaLinux"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/debian-dark.png"><img src=".github/assets/systems/debian-light.png" height="34" alt="Debian"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/ubuntu-dark.png"><img src=".github/assets/systems/ubuntu-light.png" height="34" alt="Ubuntu"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/macos-dark.png"><img src=".github/assets/systems/macos-light.png" height="34" alt="macOS"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/windows-dark.png"><img src=".github/assets/systems/windows-light.png" height="34" alt="Windows"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/docker-dark.png"><img src=".github/assets/systems/docker-light.png" height="34" alt="Docker"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/server-dark.png"><img src=".github/assets/systems/server-light.png" height="34" alt="Olivares AI Server"></picture>
</p>

<img src=".github/assets/marks/almalinux.svg" width="20" height="20" align="absmiddle" alt=""> **AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 and Fedora 45**, from the signed package repository:

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

The `.rpm` package adds a hardened `olivares` service with its SELinux policy, brings `git`, and on a running systemd host it starts the service. On Enterprise Linux, its SELinux policy needs version 10, so version 9 cannot install it.

<img src=".github/assets/marks/debian.svg" width="20" height="20" align="absmiddle" alt=""> <img src=".github/assets/marks/ubuntu.svg" width="20" height="20" align="absmiddle" alt=""> **Debian 12 and 13, Ubuntu 24.04 and 26.04**, from the signed package repository:

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

The `.deb` package adds a hardened `olivares` service, and on a running systemd host it starts it. On Ubuntu 24.04 and later it also loads the AppArmor profile that sessions need.

<img src=".github/assets/marks/alpine.svg" width="20" height="20" align="absmiddle" alt=""> **Alpine Linux** (published release package outside the qualified host list in `packaging/supported-systems.json`), from the signed package repository, as root (a new Alpine has no `sudo`):

```sh
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

Run in a POSIX shell (`bash`, `sh`, or `zsh`; not `fish`).

The OpenPGP repository key's fingerprint is `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`, and the APK public key `olivares-packages-apk.rsa.pub` has SHA-256 `467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0`. Each release then arrives with the system's own updates.

<img src=".github/assets/marks/docker.svg" width="20" height="20" align="absmiddle" alt=""> **Docker**, on any host with Docker Engine, `curl` and `cosign`:

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
docker pull docker.io/olivaresai/olivares:$tag &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' docker.io/olivaresai/olivares:$tag) &&
cosign verify "$img" \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.json > olivares-sessions.json &&
apparmor= &&
if [ -r /sys/kernel/security/apparmor/features/namespaces/mask ] &&
   grep -qw userns_create /sys/kernel/security/apparmor/features/namespaces/mask; then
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

The block finds the latest release, verifies its image signature with `cosign` against that release's tag, loads the session seccomp and AppArmor profiles from it, and runs the verified digest as non-root uid 65532. On hosts where AppArmor mediates user namespaces (Ubuntu 24.04 and later, Debian 13), the block loads `olivares-sessions` into the kernel first: [full Docker steps](INSTALL.md#docker). The same multi-arch image, with the same signatures, is at `ghcr.io/olivaresai/olivares:$tag`: replace `docker.io` with `ghcr.io` in the two lines that name the image.

<img src=".github/assets/marks/macos.svg" width="20" height="20" align="absmiddle" alt=""> <img src=".github/assets/marks/windows.svg" width="20" height="20" align="absmiddle" alt=""> **Everything else**, in one command. On Linux and macOS it finds your system, checks the release with `cosign` and installs the binary in `~/.local/bin` (in `/usr/local/bin` when it can write there); `olivares quickstart` then starts the server:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sh
export PATH="$HOME/.local/bin:$PATH"
olivares quickstart
```

On hosts whose kernel restricts unprivileged user namespaces through AppArmor (the default on Ubuntu 24.04 and 26.04 hosts), `| sh` installs nothing and prints the command to run instead (`curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh`, which installs the signed `.deb` with its AppArmor profile), or use the APT repository above. On Alpine, run `apk add curl` as root first.

On Windows, in PowerShell run as administrator, it installs the Linux build in a WSL 2 distribution of its own, starts it with Windows and opens the console:

```powershell
irm https://olivares.ai/olivares/install.ps1 | iex
```

Every other route:

<details>
<summary><img src=".github/assets/marks/almalinux.svg" width="20" height="20" align="absmiddle" alt=""> <b>The <code>.rpm</code> file</b> · AlmaLinux 10, Rocky Linux 10, RHEL 10 (UBI), Fedora 44 and Fedora 45, with its SELinux policy</summary>

```sh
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

</details>

<details>
<summary><img src=".github/assets/marks/opensuse.svg" width="20" height="20" align="absmiddle" alt=""> <b>openSUSE Leap 16</b> · the <code>.rpm</code> file with <code>zypper</code>, with its SELinux policy</summary>

```sh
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

</details>

<details>
<summary><img src=".github/assets/marks/debian.svg" width="20" height="20" align="absmiddle" alt=""> <img src=".github/assets/marks/ubuntu.svg" width="20" height="20" align="absmiddle" alt=""> <b>The <code>.deb</code> file</b> · Debian, Ubuntu and their derivatives</summary>

```sh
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

</details>

<details>
<summary><img src=".github/assets/marks/arch.svg" width="20" height="20" align="absmiddle" alt=""> <b>Arch Linux</b> · <code>.pkg.tar.zst</code></summary>

```sh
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

</details>

<details>
<summary><img src=".github/assets/marks/alpine.svg" width="20" height="20" align="absmiddle" alt=""> <b>Alpine Linux</b> · the <code>.apk</code> file</summary>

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

</details>

<details>
<summary><img src=".github/assets/marks/macos.svg" width="20" height="20" align="absmiddle" alt=""> <img src=".github/assets/marks/homebrew.svg" width="20" height="20" align="absmiddle" alt=""> <b>macOS and Homebrew</b></summary>

On macOS, Olivares AI runs the CLI and the web console; agent sessions need a Linux host, or Docker Desktop on the Mac ([Docker Desktop on macOS](deploy/compose/README.md#session-confinement-on-docker-desktop)).

```sh
brew install olivaresai/tap/olivares && olivares quickstart
```

The one-command installer above and the `darwin` archive below install the same signed binary.

</details>

<details>
<summary><img src=".github/assets/marks/windows.svg" width="20" height="20" align="absmiddle" alt=""> <b>Windows</b> · setup program, WSL 2 or Docker Desktop</summary>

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

</details>

<details>
<summary><img src=".github/assets/marks/docker.svg" width="20" height="20" align="absmiddle" alt=""> <b>Docker Compose</b> · one node, SQLite, optional PostgreSQL and backups</summary>

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
git clone --depth 1 --branch "$tag" https://github.com/olivaresai/olivares.git && cd olivares &&
if grep -qsw userns_create /sys/kernel/security/apparmor/features/namespaces/mask; then
  sudo install -m 0644 deploy/apparmor/olivares-sessions.conf /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  export OLIVARES_APPARMOR_PROFILE=olivares-sessions
fi &&
{ grep -qs '^OLIVARES_PUBLIC_URL=' deploy/compose/.env ||
  printf 'OLIVARES_PUBLIC_URL=https://%s:8443\n' "$(hostname -f)" >> deploy/compose/.env; } &&
docker compose -f deploy/compose/docker-compose.yml up --wait --wait-timeout 120
```

Sessions work on one host folder: set `OLIVARES_PROJECT_DIR` to its absolute path before `up`.

</details>

<details>
<summary><img src=".github/assets/marks/server.svg" width="20" height="20" align="absmiddle" alt=""> <b>Olivares AI Server</b> · ISO, qcow2 or OVA</summary>

An AlmaLinux 10 image that installs Olivares AI Community and starts it at first boot: an ISO for a server or a virtual machine (also with a GNOME desktop), a qcow2 disk for KVM, libvirt or Proxmox, and an OVA for VMware or VirtualBox. It needs a CPU with x86-64-v3, a 12 GB disk and a network during the install. Download from [Server releases](https://github.com/olivaresai/olivares-server/releases) and verify `SHA256SUMS-server` before booting:

```sh
v=$(curl -fsSLI -o /dev/null -w '%{url_effective}' https://github.com/olivaresai/olivares-server/releases/latest | awk -F/ '{print $NF}')
curl -fsSLO "https://downloads.olivares.ai/server/$v/olivares-appliance-server-amd64.iso"
```

The other images are `olivares-appliance-server-gnome-amd64.iso`, `olivares-appliance-server-amd64.qcow2` and `olivares-appliance-server-amd64.ova`, beside `SHA256SUMS-server`: [check the image](https://docs.olivares.ai/how-to/verify-a-release/#verifying-a-server-image) before you boot it.

</details>

<details>
<summary><img src=".github/assets/marks/archive.svg" width="20" height="20" align="absmiddle" alt=""> <b>The binary alone</b> · <code>.tar.gz</code> for Linux and macOS, amd64 and arm64</summary>

```sh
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

</details>

<details>
<summary><img src=".github/assets/marks/source.svg" width="20" height="20" align="absmiddle" alt=""> <b>From source</b> · Go 1.27 or later, Node.js 24, Task and pnpm</summary>

```sh
git clone --depth 1 https://github.com/olivaresai/olivares.git && cd olivares
task build && ./bin/olivares quickstart
```

How the tree is laid out and how to build each part: [`CONTRIBUTING.md`](.github/CONTRIBUTING.md).

</details>

Every release is signed with Sigstore. To check a file you download by hand with `cosign` and `sha256sum`: [verifying a release](INSTALL.md#verifying-a-release). Every file of the release: the [latest release page](https://github.com/olivaresai/olivares/releases/latest). Upgrades, PostgreSQL, the qualified systems, and every other option: [`INSTALL.md`](INSTALL.md).

## Editions

No edition counts people. Each edition includes the one before it, and a license is active on one server at a time.

| Edition | What it adds |
|---|---|
| **Olivares AI Community**<br>Free, AGPL-3.0 | Everything on this page: the official tools in the browser, your own providers and local models, a terminal, files and Git, confined sessions, your approvals, the emergency stop and the signed record. |
| **Olivares AI Engineer**<br>US$19 a month or US$190 a year | For an advanced person or a small team: the cockpit of many sessions, the access map, rules, skills, knowledge, agent memory, MCP servers, usage and limits, folders granted to people, shared providers and the secrets your agents use. |
| **Olivares AI Business**<br>US$99 a month or US$990 a year | For a company: sign-in with the organization's identity (LDAP/AD, Keycloak or any SSO), groups and departments, the folders, providers, connections and secrets IT assigns to them, the member portal, cost per person and per department, oversight, export and retention of the record, the fleet, and Compliance Packs that map evidence to 26 framework catalogs. |
| **Olivares AI Enterprise**<br>By contract | Several organizations on one deployment, and air-gapped sites. |

**Olivares AI Server** is the installable system: an AlmaLinux 10 image (an ISO, a qcow2 disk or an OVA) that installs Olivares AI Community and starts it at first boot. A license on it turns on Olivares AI Engineer or Olivares AI Business.

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/readme-cockpit-dark.webp">
  <img src=".github/assets/readme-cockpit-light.webp" width="840" alt="Multi-agent cockpit and access map in the Olivares AI console for Larkspur Freight: concurrent sessions across tools in a cockpit grid with inline approval, an inline Go diff in internal/store/invoice.go, a host terminal running go test, and the Audit access map comparing permitted against observed access across folders, endpoints and MCP servers">
</picture>
<br><sub><b>Multi-agent cockpit and access map.</b> Parallel sessions across tools, inline diffs and host terminals, and permitted-against-observed access in Olivares AI Engineer and Olivares AI Business.</sub>
</p>

[Compare editions and buy](https://olivares.ai/pricing) · [Install a license](https://docs.olivares.ai/how-to/install-a-license/) · [What is open and what is commercial](LICENSING.md)

## Documentation

Everything is at [docs.olivares.ai](https://docs.olivares.ai):

- **Start:** [What is Olivares AI](https://docs.olivares.ai/start/what-is-olivares-ai/) · [Quickstart](https://docs.olivares.ai/start/quickstart/) · [Your first hour](https://docs.olivares.ai/how-to/first-hour/)
- **Run it:** [Reach it from other machines](INSTALL.md#the-address-a-browser-reaches-the-console-at) · [Back up and restore](https://docs.olivares.ai/how-to/backup-and-restore/) · [Upgrade and roll back](https://docs.olivares.ai/how-to/upgrade-and-rollback/) · [Harden an install](https://docs.olivares.ai/how-to/security-hardening/)
- **Reference:** [Supported tools](https://docs.olivares.ai/reference/supported-tools/) · [Network destinations](https://docs.olivares.ai/reference/network-destinations/) · Olivares AI has 33 modules (37 selectable modules across editions) and 136 integrations: [every module](https://docs.olivares.ai/reference/modules/overview/) · [every connector](connectors/README.md) · How it fits together: [`ARCHITECTURE.md`](docs/ARCHITECTURE.md)
- **Releases:** [GitHub](https://github.com/olivaresai/olivares/releases) · [`CHANGELOG.md`](CHANGELOG.md)
- **Roadmap:** [`docs/ROADMAP.md`](docs/ROADMAP.md) · [olivares.ai/roadmap](https://olivares.ai/roadmap)

## Security

Found a vulnerability? Report it privately through [`SECURITY.md`](SECURITY.md). Olivares AI has no mandatory telemetry. Olivares AI Community never calls Olivares AI. A self-serve Olivares AI Engineer or Olivares AI Business license requires one online activation with the licensing service (`licenses.olivares.ai`) and renews a 72-hour lease every 12 hours while reachable; update and package-channel commands also contact the service when you run them. To run without outbound calls to Olivares AI, use Olivares AI Community or an offline Olivares AI Enterprise contract license. When a check at one of the four deny-closed enforcement points cannot decide, the action does not run. [Security model](https://docs.olivares.ai/explanation/security/security-model/) · [Harden an install](https://docs.olivares.ai/how-to/security-hardening/).

## Contribute

Contributions are welcome. [`CONTRIBUTING.md`](.github/CONTRIBUTING.md) explains the setup, the sign-off and how connectors fit in. [Code of conduct](.github/CODE_OF_CONDUCT.md) · [Governance](.github/GOVERNANCE.md).

## Support

Bugs and questions go to GitHub issues and discussions: [`SUPPORT.md`](.github/SUPPORT.md) says which. Olivares AI is built in the open. If it helps you, support its development on GitHub Sponsors or tip us on Ko-fi. Sponsors who want to be named appear in [`SUPPORTERS.md`](.github/SUPPORTERS.md). Sponsorship is not a support contract.

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

## License

The engine, modules and console are **AGPL-3.0-only**; the SDK, connectors and clients are **Apache-2.0**. Commercial code is built separately and is not in this repository; commercial licensing: `enterprise@olivares.ai`. Contributions need a DCO sign-off (`git commit -s`) and the [CLA](.github/CLA.md).

> Provided **as is**, without warranty of any kind and without liability for loss of data, business interruption or lost profits. See [`DISCLAIMER.md`](DISCLAIMER.md).

---

<div align="center">

<a href="https://olivares.ai"><img src=".github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="44" height="44"></a>

<sub><strong>Every AI tool. One server. Any browser.</strong> · Where your AI comes together. · <a href="https://olivares.ai">olivares.ai</a> · <a href="LICENSING.md">AGPL-3.0 + commercial</a></sub>

</div>
