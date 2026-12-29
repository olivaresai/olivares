<div align="center">
<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/readme-hero-dark.webp">
  <img src=".github/assets/readme-hero-light.webp" width="880" alt="Olivares AI. Every AI tool. One server. Any browser. The console Overview shows a request that needs approval, six sessions at work in Claude Code, Antigravity, OpenCode, Kimi Code, Codex and a local model, the tools that are ready and the verified signed record.">
</picture></a><br><sub>Drawn with example data.</sub>

**Your own AI server.** Install it once on Linux, and everyone works with the official AI tools and your local models from the browser: one person, a team or a whole company.

[**Install**](#install) · [First session](#first-session) · [What you get](#what-you-get) · [Editions](#editions) · [Live demo](https://demo.olivares.ai) · [Documentation](https://docs.olivares.ai/)

[![Latest release](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=release)](https://github.com/olivaresai/olivares/releases/latest)
[![AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-28282B)](LICENSING.md)
[![Discussions](https://img.shields.io/badge/questions-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

**English** · [Español](docs/i18n/README.es.md) · [简体中文](docs/i18n/README.zh.md) · [Русский](docs/i18n/README.ru.md) · [日本語](docs/i18n/README.ja.md) · [Deutsch](docs/i18n/README.de.md) · [Français](docs/i18n/README.fr.md) · [Українська](docs/i18n/README.uk.md) · [한국어](docs/i18n/README.ko.md) · [Português](docs/i18n/README.pt.md)

</div>

## Install

<p>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/almalinux-dark.png"><img src=".github/assets/systems/almalinux-light.png" height="34" alt="AlmaLinux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/rocky-dark.png"><img src=".github/assets/systems/rocky-light.png" height="34" alt="Rocky Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/redhat-dark.png"><img src=".github/assets/systems/redhat-light.png" height="34" alt="Red Hat Enterprise Linux"></picture></a>
<a href="#rpm"><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/fedora-dark.png"><img src=".github/assets/systems/fedora-light.png" height="34" alt="Fedora"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/debian-dark.png"><img src=".github/assets/systems/debian-light.png" height="34" alt="Debian"></picture></a>
<a href="#deb"><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/ubuntu-dark.png"><img src=".github/assets/systems/ubuntu-light.png" height="34" alt="Ubuntu"></picture></a>
<a href="#opensuse"><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/opensuse-dark.png"><img src=".github/assets/systems/opensuse-light.png" height="34" alt="openSUSE"></picture></a>
<a href="#alpine"><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/alpine-dark.png"><img src=".github/assets/systems/alpine-light.png" height="34" alt="Alpine Linux"></picture></a>
<a href="docs/INSTALL-OTHER-WAYS.md#arch-linux"><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/arch-dark.png"><img src=".github/assets/systems/arch-light.png" height="34" alt="Arch Linux"></picture></a>
<a href="#docker"><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/docker-dark.png"><img src=".github/assets/systems/docker-light.png" height="34" alt="Docker"></picture></a>
<a href="#windows"><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/windows-dark.png"><img src=".github/assets/systems/windows-light.png" height="34" alt="Windows"></picture></a>
<a href="#macos"><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/macos-dark.png"><img src=".github/assets/systems/macos-light.png" height="34" alt="macOS"></picture></a>
<a href="#server"><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/systems/server-dark.png"><img src=".github/assets/systems/server-light.png" height="34" alt="Olivares AI Server"></picture></a>
</p>

**On a Linux server, one command.** It finds your system, installs the signed package and starts the service:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
```

The packages are tested on AlmaLinux, Rocky Linux and RHEL 10, Fedora 44 and 45, Debian 12 and 13, Ubuntu 24.04 and 26.04, and openSUSE Leap 16. The commands are for `bash`, `sh` and `zsh`. In `fish`, run `bash` first.

Then open `https://<server>:8443` from any computer and follow [First session](#first-session). To use your system's own package manager, or another platform, open its block:

<details>
<summary><a id="rpm"></a><b>AlmaLinux, Rocky Linux, RHEL and Fedora</b></summary>

AlmaLinux 10, Rocky Linux 10, RHEL 10, Fedora 44 and Fedora 45. The SELinux policy is included.

```sh
sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/yum.repos.d/olivares.repo && sudo dnf install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="deb"></a><b>Debian and Ubuntu</b></summary>

Debian 12 and 13, Ubuntu 24.04 and 26.04. The AppArmor profile is included.

```sh
sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="opensuse"></a><b>openSUSE Leap 16</b></summary>

```sh
sudo install -d -m 0755 /etc/pki/rpm-gpg && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages.asc -o /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && (echo 'd78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository' | sudo sha256sum -c || { sudo rm -f /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository; false; }) && sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo && sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares && sudo systemctl enable --now olivares
```

</details>

<details>
<summary><a id="alpine"></a><b>Alpine Linux</b></summary>

As root:

```sh
apk add --no-cache ca-certificates curl && curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares-packages-apk.rsa.pub -o /etc/apk/keys/olivares-packages-apk.rsa.pub && (echo '467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0  /etc/apk/keys/olivares-packages-apk.rsa.pub' | sha256sum -c || { rm -f /etc/apk/keys/olivares-packages-apk.rsa.pub; false; }) && printf 'https://packages.olivares.ai/stable/apk\n' >> /etc/apk/repositories && apk update && apk add olivares && rc-update add olivares default && rc-service olivares start
```

</details>

<details>
<summary><a id="docker"></a><b>Docker</b></summary>

On any host with Docker Engine. The block takes the latest release, reads the security profiles of the sessions from the image and starts the server:

```sh
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
img=docker.io/olivaresai/olivares:$tag && { docker pull $img || img=ghcr.io/olivaresai/olivares:$tag; } && apparmor= &&
docker run --rm --entrypoint cat $img \
  /usr/share/olivares/olivares-sessions.json > olivares-sessions.json &&
if docker info --format '{{.SecurityOptions}}' | grep -q apparmor; then
  docker run --rm --entrypoint cat $img \
    /usr/share/olivares/olivares-sessions.conf > olivares-sessions.apparmor &&
  sudo install -m 0644 olivares-sessions.apparmor /etc/apparmor.d/olivares-sessions &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --name olivares --hostname olivares --restart unless-stopped \
  -p 8443:8443 -p 8444:8444 -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  --device /dev/net/tun --security-opt no-new-privileges \
  --security-opt systempaths=unconfined \
  --security-opt seccomp=olivares-sessions.json $apparmor \
  $img serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```

The setup token is in the log of the container:

```sh
docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
```

The same image is at `ghcr.io/olivaresai/olivares:$tag`, for amd64 and arm64. With a file you can keep in Git, PostgreSQL and backups: [Docker Compose](docs/INSTALL-OTHER-WAYS.md#docker-compose).

</details>

<details>
<summary><a id="windows"></a><b>Windows</b></summary>

In PowerShell, as administrator. It installs the Linux build in its own WSL 2 environment, starts it with Windows and opens the console:

```powershell
irm https://olivares.ai/olivares/install.ps1 | iex
```

There is also a setup program, `OlivaresAI-Setup-<version>-x64.exe`, in the [latest release](https://github.com/olivaresai/olivares/releases/latest). Windows 11 22H2 or later: [the full steps](https://docs.olivares.ai/how-to/install-on-windows/).

</details>

<details>
<summary><a id="macos"></a><b>macOS</b></summary>

The command line and the console, with Homebrew:

```sh
brew install olivaresai/tap/olivares && olivares quickstart
```

To run sessions on the Mac, use [Docker Desktop](deploy/compose/README.md#session-confinement-on-docker-desktop).

</details>

<details>
<summary><a id="server"></a><b>Olivares AI Server: ISO, qcow2 and OVA</b></summary>

The operating system and Olivares AI in one image, for a machine with nothing on it. It starts ready on the first boot. Download it from the [latest Server release](https://github.com/olivaresai/olivares-server/releases/latest).

| Where | Image |
|---|---|
| A physical server, or any virtual machine | `olivares-appliance-server-amd64.iso` |
| The same, with a GNOME desktop | `olivares-appliance-server-gnome-amd64.iso` |
| Proxmox, KVM and libvirt | `olivares-appliance-server-amd64.qcow2` |
| VMware and VirtualBox | `olivares-appliance-server-amd64.ova` |

From 2 vCPUs (x86-64-v3), 4 GB of memory and 12 GB of disk: [Proxmox and vSphere, step by step](https://docs.olivares.ai/how-to/deploy-olivares-ai-server-appliance-on-proxmox-ve-and-vmware-vsphere/).

</details>

With a package, new releases arrive with the updates of the system. The fingerprint of the repository key is `AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8`.

More ways, each with its commands: [Arch Linux, a downloaded `.rpm`, `.deb` or `.apk`, the binary alone, from source](docs/INSTALL-OTHER-WAYS.md). To check what you download: [verify a release](INSTALL.md#verifying-a-release).

## First session

1. **Print the setup token** on the server:

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   ```

2. **Open `https://<server>:8443`** in any browser, on any computer or phone. The server signs its own certificate: trust it once at `https://<server>:8443/trust`.

   <details>
   <summary>If a firewall runs, open its ports</summary>

   ```sh
   # firewalld: AlmaLinux, Rocky Linux, RHEL, Fedora, openSUSE
   sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload
   # ufw: Debian, Ubuntu
   sudo ufw allow 'Olivares AI'
   ```

   </details>

3. **Create the administrator** with the token.
4. Under **AI tools**, install a tool and sign in to it. An API key or a local model goes under **Providers**.
5. Under **Sessions**, choose a folder and start.

Every screen of it: [Your first hour](https://docs.olivares.ai/how-to/first-hour/).

## What you get

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/readme-session-dark.webp">
  <img src=".github/assets/readme-session-light.webp" width="880" alt="A Claude Code session in the console: the conversation with a push that waits for approval, a main agent with three subagents, the diff of a Go file with the Commit and Create PR buttons, and two terminals that run go test and git diff.">
</picture><br><sub>One session: the conversation, its subagents, the diff, the pull request and the terminals. Drawn with example data.</sub>
</p>

- **Every official tool, side by side.** Each one is installed unmodified, and each person uses their own account. GLM Agent is a community project, not a Z.ai product.
- **Your keys and your models.** An API key stays on the server, and each session gets a token of its own. Local models run on Ollama, vLLM, llama.cpp or LM Studio.
- **Work that goes on.** Close the laptop and the session continues on the server. Pick it up on your phone.
- **Terminal, files and Git.** Several terminals, the diff of every change, and Git through to the pull request.
- **Sessions confined by Linux.** Namespaces, seccomp and Landlock around each one. Each person's sessions and accounts are their own.
- **You decide.** Approve what matters from the browser, stop every session with one switch, and check the signed record with `olivares audit verify`.
- **No limit on people,** in any edition.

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

What each tool can do in a session: [supported tools](https://docs.olivares.ai/reference/supported-tools/).

## Editions

The price is for the server, with no limit on people. Each edition includes the one before it, and a license turns it on in the server you already have.

| | For | Adds |
|---|---|---|
| **Olivares&nbsp;AI&nbsp;Community**<br>Free,&nbsp;AGPL-3.0 | One person, a family, a first team | Sessions, chat, your own providers, terminal, files, Git, approvals, and the signed record |
| **Olivares&nbsp;AI&nbsp;Engineer**<br>US$19&nbsp;a&nbsp;month | An advanced person or a small team | Many sessions on one screen, the access map, rules, skills, knowledge, memory, MCP servers, usage and limits, shared providers, folders granted to people, and secrets that agents use and nobody reads |
| **Olivares&nbsp;AI&nbsp;Business**<br>US$99&nbsp;a&nbsp;month | A company | Sign-in with your directory (LDAP, SAML, OIDC, SCIM), groups and departments, connections to your servers, databases and APIs, a portal for people who do not code, cost per person and department, and evidence for audits |
| **Olivares&nbsp;AI&nbsp;Enterprise**<br>By&nbsp;contract | Several organizations, or a site with no internet | Many organizations on one deployment, and air-gapped installs |

### Olivares AI Engineer

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/readme-engineer-dark.webp">
  <img src=".github/assets/readme-engineer-light.webp" width="880" alt="Olivares AI Engineer: six sessions at work on one screen in Claude Code, Antigravity, Kimi Code, Codex, OpenCode and Grok Build, with tests, a diff, a push that waits for approval and a local model. Below, the work items, the handoffs between agents, and a map of what each session read, wrote and called.">
</picture>
</p>

### Olivares AI Business

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/readme-business-dark.webp">
  <img src=".github/assets/readme-business-light.webp" width="880" alt="Olivares AI Business: one server for engineering, finance, operations and legal, with people from the company directory. A deploy waits for a second approval, finance matches invoices to orders without a terminal, a signed event starts an agent, and a workflow compares contracts. The server holds the keys to GitHub, SSH servers, PostgreSQL, HTTP APIs and MCP servers, and keeps the signed record.">
</picture>
</p>

### Olivares AI Server

The system, the engine and the tools in one image, for a machine with nothing on it. [Install it](#server).

<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/readme-server-dark.webp">
  <img src=".github/assets/readme-server-light.webp" width="880" alt="What Olivares AI Server holds: people, programs, SSH and the administrator come in through the ports that firewalld opens. The engine holds sign-in, roles, approvals, the emergency stop, stored keys, the session proxy, the signed record and certificates. Each tool runs behind namespaces, seccomp and Landlock, on AlmaLinux 10 with SELinux, firewalld and Cockpit.">
</picture>
</p>

[Compare the editions](https://olivares.ai/pricing) · [Turn on a license](https://docs.olivares.ai/how-to/install-a-license/) · [Try the demo](https://demo.olivares.ai)

## Documentation

[Quickstart](https://docs.olivares.ai/start/quickstart/) · [Your first hour](https://docs.olivares.ai/how-to/first-hour/) · [On your network](https://docs.olivares.ai/how-to/install-on-your-network/) · [Docker](https://docs.olivares.ai/how-to/docker-deployment/) · [Back up and restore](https://docs.olivares.ai/how-to/backup-and-restore/) · [Upgrade](https://docs.olivares.ai/how-to/upgrade-and-rollback/) · [Harden](https://docs.olivares.ai/how-to/security-hardening/) · [Security model](https://docs.olivares.ai/explanation/security/security-model/) · [Architecture](docs/ARCHITECTURE.md) · [Roadmap](docs/ROADMAP.md) · [Changelog](CHANGELOG.md)

Olivares AI Community needs no license key, sends no telemetry and never calls us.

## Community

- A question, or an install that got stuck: [Discussions](https://github.com/olivaresai/olivares/discussions).
- A bug: [open an issue](https://github.com/olivaresai/olivares/issues/new/choose). A vulnerability: in private, through [`SECURITY.md`](SECURITY.md).
- A change: [`CONTRIBUTING.md`](.github/CONTRIBUTING.md) has the setup and the sign-off.

<div align="center">

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

<a href="https://olivares.ai"><img src=".github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="44" height="44"></a>

<sub><strong>Every AI tool. One server. Any browser.</strong><br>
Server and console: AGPL-3.0. SDK, connectors and clients: Apache-2.0. <a href="LICENSING.md">Licensing</a> · <a href="DISCLAIMER.md">Disclaimer</a> · <a href="https://olivares.ai">olivares.ai</a></sub>

</div>
