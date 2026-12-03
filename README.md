<div align="center">

<a href="https://olivares.ai"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-banner-dark.svg">
  <img src=".github/assets/olivares-banner-light.svg" alt="Olivares AI: Every AI tool. One server. Any browser." width="720">
</picture></a>

### Every AI tool. One server. Any browser.

Run the official AI coding agents and local models on a Linux server you own, for one builder, an engineering team or every department, with nothing installed on anyone's desktop.

<a href="https://olivares.ai/business"><picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/hero-showcase-dark.webp">
  <img src=".github/assets/hero-showcase-light.webp" alt="Olivares AI: every AI tool, one server, any browser. A Claude Code session in the Olivares AI console, with tabs for Antigravity, OpenCode, Kimi Code, Codex and Ollama, running on a server on your own network" width="840">
</picture></a>

**Languages:** **English** · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

[Why Olivares AI](#why-olivares-ai) · [What you get](#what-olivares-ai-community-gives-you) · [Tools](#the-tools-olivares-ai-runs) · [Architecture](#architecture) · [Editions](#editions) · [Install](#install-on-linux) · [First hour](#the-first-hour) · [Docs](https://docs.olivares.ai)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSING.md)
[![SDK & connectors: Apache-2.0](https://img.shields.io/badge/SDK%20%26%20connectors-Apache--2.0-blue)](LICENSING.md) <!-- release -->
[![Latest release: 1.0.0](https://img.shields.io/badge/release-1.0.0-28282B)](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->
[![Contributor Covenant](https://img.shields.io/badge/Contributor%20Covenant-2.1-4baaaa)](CODE_OF_CONDUCT.md)

</div>

## Why Olivares AI

Most teams adopt AI tools one laptop at a time: a different CLI on each machine, API keys copied into dotfiles, sessions that die when a lid closes, and no way for IT or the non-technical departments to join safely.

Olivares AI is the AI server of an organization. IT installs it once on a machine in the network and manages it there. Everyone else opens `https://<host>:8443` from any browser, and nothing is installed on their desktops. It serves one person, a team of ten or a company of hundreds.

It runs the official AI tools as their vendors ship them, Claude Code first, and does not re-implement them. Olivares AI starts each tool, connects it to people, folders, accounts and local models, holds the secrets it needs, confines it with the Linux kernel and records what ran in a signed ledger.

| Principle | What it means in practice |
|---|---|
| **Official tools, unmodified** | Each vendor's own program, as shipped, beside the local model runtimes you run. |
| **Sessions on the server** | Work runs where your repositories, GPUs, hosts and databases are. A session keeps running when a laptop closes and opens again from any browser. |
| **Private by the kernel** | Each person's sessions, transcripts and accounts are their own, the administrator's included, and each session runs confined on Linux. |
| **Keys agents use, nobody reads** | A stored provider key stays on the server: each session gets a token of its own, never the key. |
| **Unlimited people in every edition** | Start free with Olivares AI Community (AGPL-3.0) for one person or a whole company. No edition counts seats. |

This repository is **Olivares AI Community**: the open-source server, engine and embedded web console. Run the official AI tools on your own server and work with them from the browser: sessions, chat, your own providers, a terminal, files, changes and Git.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-overview-dark.webp">
  <img src=".github/assets/console-overview-light.webp" width="840" alt="The Overview screen of the Olivares AI Community console for the Larkspur Freight organization: today's sessions and approvals, the requests that need you, and the sessions at work across the official AI tools">
</picture>
<br><sub><b>Overview</b>: what needs you, matched to your rules, and every session at work with its tool, model and cost.</sub>
<br><br>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/console-changed-files-dark.webp">
  <img src=".github/assets/console-changed-files-light.webp" width="840" alt="A Claude Code session in the Olivares AI Community console: the conversation, the diff of the edit it made to the checkout component, and the Changes pane with the files it changed">
</picture>
<br><sub><b>Session</b>: the conversation, the diff of each edit, and the files the session changed, ready for Git and a pull request.</sub>
</div>

## What Olivares AI Community gives you

- **Sessions, chat and subagents.** Start, follow, steer, stop and resume sessions of the official tools from the browser, and follow every tool call and subagent as it runs. [The tools](#the-tools-olivares-ai-runs) lists the ones this build runs.
- **Your own providers and local models.** A vendor sign-in, an API key, an endpoint or a local model (Ollama, vLLM, llama.cpp). A stored key stays on the server: the tool gets a token for its session, never the key.
- **A real terminal** in each session, on the Linux host beside the agent, with several terminals, tabs and split view.
- **Files, changes and Git.** Browse, upload and download files, read what the session changed as a diff, and take it through Git to the pull request.
- **Local users, backup and update.** No limit on people. Every install backs itself up daily and tests a restore weekly.
- **Sessions confined by the operating system.** On Linux each session runs confined, and each person's sessions, transcripts and accounts are their own, the administrator's included. Confinement depends on the tool and the connection: see [supported tools](https://docs.olivares.ai/reference/supported-tools/#confinement-depends-on-the-connection). The network is your organization's: its router, firewall, DNS and Linux, not Olivares AI, decide which addresses a session reaches ([network destinations per tool](https://docs.olivares.ai/reference/network-destinations/)).
- **Your own approvals, the emergency stop and the signed record.** You answer the confirmations and questions your agent raises, one switch stops every session, and a hash-chained, Ed25519-signed record of what ran can be verified with `olivares audit verify`.
- **Deny-closed checks.** Olivares AI has four deny-closed enforcement points that check an action before it runs. Olivares AI Community holds two: the Claude Code hook and the MCP tool-call gate. The model proxy is part of Olivares AI Engineer, and delegation between agents is part of Olivares AI Business.

## The tools Olivares AI runs

Olivares AI runs each tool unmodified, the vendor's own program, and the models you choose, under one workspace and one set of rules:

| Kind | In this build | How it connects |
|---|---|---|
| **Official AI tools** | **Claude Code** first; **Codex**, **Antigravity** (Google's tool), **Grok Build**, **OpenCode** and **Cursor CLI** | The vendor's own sign-in, an API key, or a provider you add to Olivares AI. |
| **From the ACP Registry** | **Muse Code**, **Qwen Code**, **Mistral Vibe**, **Kimi Code**, **GLM Agent** and **GitHub Copilot** | Qwen Code, Mistral Vibe, Kimi Code and GLM Agent also run on a provider you add to Olivares AI, and GitHub Copilot signs in through Olivares AI with a device code. Muse Code runs on the login its profile's home already holds: signing it in through Olivares AI is not in this build yet. |
| **Providers and local models** | Anthropic, OpenAI, Google, xAI, DeepSeek, Mistral, Kimi and Z.ai keys; OpenAI-compatible endpoints; **Ollama**, **vLLM** and **llama.cpp** | Added once on the server, so cloud accounts and the models on your own GPUs sit side by side in one picker. |

Every session runs confined by the operating system; how far the confinement reaches depends on the tool and on how it signs in or connects. What each tool can do in a session, and the confinement per sign-in kind: [supported tools](https://docs.olivares.ai/reference/supported-tools/).

## Architecture

Olivares AI is one self-hosted Go binary for Linux with the web console embedded: **33 modules** and **136 integrations** behind a REST API, a focused gRPC subset, a CLI and a Terraform provider. It stores its data in SQLite out of the box, or in PostgreSQL with forced row-level security.

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/02-architecture-dark.svg">
  <img src=".github/assets/02-architecture-light.svg" width="840" alt="Olivares AI architecture: official AI tools, local models, MCP servers, skills and memory, and 136 integrations connect to one self-hosted Linux server; inside it, one Go binary with an embedded web console, 33 confined modules, policy at four deny-closed enforcement points and a signed audit ledger over SQLite or PostgreSQL; it serves the web console, the REST and gRPC APIs, host terminals and Git, and the CLI">
</picture>
</div>

How it fits together, its trust boundaries and its package map: [`ARCHITECTURE.md`](ARCHITECTURE.md).

## Editions

There is no limit on the number of people in any edition. A license is active on one server at a time.

| Edition | Price | What it is |
|---|---|---|
| **Olivares AI Community** | Free, AGPL-3.0 | Run the official AI tools on your own server and work with them from the browser: everything listed above. |
| **Olivares AI Engineer** | US$19 a month or US$190 a year | Everything in Olivares AI Community, plus what an advanced person or a small team manages: the **cockpit** of many sessions, the **access map**, **rules**, **skills**, **knowledge**, agent **memory**, **MCP servers**, the model proxy enforcement point, usage and limits (your own, and for administrators each person's and the total), folders granted to people, shared providers and the secrets your agents use. |
| **Olivares AI Business** | US$99 a month or US$990 a year | Everything in Olivares AI Engineer, plus what a company needs: each person signs in with the organization's identity (internal users, LDAP/AD, Keycloak or any SSO), **groups and departments**, folders, providers, connections and secrets granted to people, groups and departments, the **member portal** for people who never open a terminal, usage per department, cost per person and per department, oversight, export and retention of the record, and the fleet. Its Compliance Packs map evidence to **26 framework catalogs** and produce reports for your security team and auditors. |
| **Olivares AI Enterprise** | By contract | Several organizations on one deployment and air-gapped sites. |
| **Olivares AI Server** | Olivares AI Community; a license adds Olivares AI Engineer or Olivares AI Business | The installable system on AlmaLinux 10 with SELinux enforcing (an ISO, a qcow2 disk and an OVA) that boots into the editions above. |

A license on the server turns on Olivares AI Engineer or Olivares AI Business in the licensed build ([install a license](https://docs.olivares.ai/how-to/install-a-license/)). [Compare editions and buy](https://olivares.ai/pricing) · [Olivares AI Business](https://olivares.ai/business) · [What is open and what is commercial](LICENSING.md)

## Install on Linux

Linux is the server platform: sessions need a Linux host, and everyone else connects from a browser on any system. Pick one method and copy its block. Every release is signed. The package blocks verify what they download before they install it, and the Docker image has its own verification step ([verify a download yourself](INSTALL.md#verifying-a-release)). The release install gate covers the `.rpm` package on AlmaLinux 10, the `.deb` package on Debian 12 and 13 and Ubuntu 24.04 and 26.04 LTS, and the container image: see [what is qualified](INSTALL.md#installation-qualification).

**Before you copy a package block:** it checks the release signature with `cosign` (Sigstore), which a fresh AlmaLinux, Debian or Ubuntu machine does not have; install cosign first ([verifying a release](INSTALL.md#verifying-a-release)).

<!-- install-blocks -->
**AlmaLinux 10.** The package adds a no-login `olivares` user and a hardened service, brings `git`, and on a running systemd host it starts the service.

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares-selinux_1.0.0_linux_noarch.rpm" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep -E ' olivares(-selinux)?_1.0.0_linux_(amd64|noarch).rpm$' checksums.txt | sha256sum -c &&
sudo dnf install -y ./olivares-selinux_1.0.0_linux_noarch.rpm ./olivares_1.0.0_linux_amd64.rpm && sudo systemctl enable --now olivares
```
<!-- /release -->

**Debian 12, Debian 13, Ubuntu 24.04 LTS and Ubuntu 26.04 LTS.** The package adds a no-login `olivares` user and a hardened service, and on a running systemd host it starts it. The block runs `apt-get update` first: the package depends on `git`, which a fresh machine's package lists may not offer yet. On Ubuntu 24.04 and later the package also loads the AppArmor profile that lets sessions create their user namespaces; nothing else is needed.

<!-- release -->
```sh
curl --fail-early -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/olivares_1.0.0_linux_amd64.deb" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.sig" \
  -fsSLO "https://github.com/olivaresai/olivares/releases/download/1.0.0/checksums.txt.pem" &&
cosign verify-blob --certificate checksums.txt.pem --signature checksums.txt.sig \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt &&
grep ' olivares_1.0.0_linux_amd64.deb$' checksums.txt | sha256sum -c &&
sudo apt-get update && sudo apt-get install -y ./olivares_1.0.0_linux_amd64.deb && sudo systemctl enable --now olivares
```
<!-- /release -->

On a host that runs firewalld, the default of an AlmaLinux Server install, other machines reach the console only after you open its ports: `sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload`. On Ubuntu with ufw: `sudo ufw allow 'Olivares AI'`. The package's install message prints the matching command.

Every file of the release: the <!-- release -->[release page](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->.

**Docker.** Multi-arch. The image is based on AlmaLinux 10, the system of Olivares AI Server (with Node.js 24 for the agent tools), and runs as a non-root user. On amd64 it needs a CPU with x86-64-v2, which every 64-bit Intel and AMD processor from about 2009 on has; older processors and the qemu64 and kvm64 CPU models of virtual machines are not supported, so give a virtual machine the host's CPU model or x86-64-v2. It listens on every host interface; put `127.0.0.1:` before each `-p` to keep it local. Pull the image:

<!-- release -->
```sh
docker pull docker.io/olivaresai/olivares:1.0.0 &&
img=$(docker image inspect --format '{{index .RepoDigests 0}}' docker.io/olivaresai/olivares:1.0.0) &&
cosign verify "$img" \
  --certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null &&
docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.json >olivares-sessions.json &&
apparmor= &&
if grep -qsw userns_create /sys/kernel/security/apparmor/features/namespaces/mask; then
  docker run --rm --entrypoint cat "$img" /usr/share/olivares/olivares-sessions.conf |
    sudo tee /etc/apparmor.d/olivares-sessions >/dev/null &&
  sudo apparmor_parser -r /etc/apparmor.d/olivares-sessions &&
  apparmor=--security-opt=apparmor=olivares-sessions
fi &&
docker run -d --restart unless-stopped --name olivares --hostname olivares -p 8443:8443 -p 8444:8444 \
  --security-opt no-new-privileges --security-opt seccomp=olivares-sessions.json $apparmor \
  --security-opt systempaths=unconfined \
  -v olivares-data:/var/lib/olivares \
  -e OLIVARES_PUBLIC_URL="https://$(hostname -f):8443" \
  "$img" \
  serve --listen :8443 --grpc-listen :8444 --data-dir /var/lib/olivares
```
<!-- /release -->

`OLIVARES_PUBLIC_URL` is the address people open from other machines. Inside the container the server sees only the container's own name and addresses, so its certificate, the address it prints and its passkeys follow this setting: `hostname -f` gives this host's full name, the one the packages print. If people reach the server by another name, put that name there, with the port the first `-p` publishes.

Every image is signed keylessly with Sigstore. The block checks the signature of the digest you just pulled with cosign (which must be installed) and stops if the check fails. Before the container runs, it extracts the profiles from the image, because sessions need the seccomp profile the image ships, and, on hosts whose AppArmor restricts user namespaces (Debian 13, Ubuntu 24.04 and later), the AppArmor profile, which it loads with `sudo`. `--security-opt systempaths=unconfined` lets multi-user confined sessions mount their own `/proc`, while the session AppArmor profile blocks the host paths Docker stops masking. It runs the image by the digest it verified, not by the tag: see [Docker](INSTALL.md#docker) for Docker Compose (`deploy/compose/docker-compose.yml`), and [Windows](https://docs.olivares.ai/how-to/install-on-windows/) for `OlivaresAI-Setup-<version>-x64.exe` (verified via `checksums.txt` and `cosign`), `install.ps1` (WSL 2), Docker Desktop, and the Server ISO.
<!-- /install-blocks -->

## The first hour

1. **Read the one-time setup token.** It is printed once and stored only as a hash. Use the line for your install method:

   ```sh
   sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
   docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
   ```

   The first line is for a package: the journal, which other accounts than root can read, never shows the token, so this command mints one and prints it once on your terminal. The second line is for Docker.
2. **Open the console from another machine:** `https://<name>:8443`, where `<name>` is the server's host name or address. A browser accepts the certificate only for a name it carries. If people will type another name, declare it with `OLIVARES_PUBLIC_URL` before the first start, or under **Settings**, **Server address** later: [install on your network](https://docs.olivares.ai/how-to/install-on-your-network/).
3. **Trust the server's certificate authority.** The server made its own certificate authority and signed its certificate with it, so the browser warns. Download the authority from `https://<name>:8443/v1/server/ca.crt` or open `https://<name>:8443/trust`, compare its fingerprints with the setup panel's, and add it to the browser or system of each machine once. If your company already has a certificate authority, upload the company's certificate under **Settings**, **Certificate**, instead.
4. **Create the first administrator** with the setup token, your email and a password.
5. **Sign in a tool or add a model.** Open **AI tools**, install the tool you want and complete its own sign-in, or add an API key or a local model under **AI tools**.
6. **Start a session.** Open **Sessions**, choose **New session**, a ready tool and a folder, and press **Start**.
7. **Add the people who will use it.** Open **People**, invite each person and set an initial password. Each person chooses their own password at the first sign-in, and their sessions, accounts and vault stay theirs.

The same steps with every screen: [Quickstart](https://docs.olivares.ai/start/quickstart/) · [Your first hour](https://docs.olivares.ai/how-to/first-hour/).

## Documentation

Everything is at [docs.olivares.ai](https://docs.olivares.ai):

- **Start:** [What is Olivares AI](https://docs.olivares.ai/start/what-is-olivares-ai/) · [Quickstart](https://docs.olivares.ai/start/quickstart/) · [Your first hour](https://docs.olivares.ai/how-to/first-hour/)
- **Run it:** [Install on your network](https://docs.olivares.ai/how-to/install-on-your-network/) · [Back up and restore](https://docs.olivares.ai/how-to/backup-and-restore/) · [Upgrade and roll back](https://docs.olivares.ai/how-to/upgrade-and-rollback/) · [Harden an install](https://docs.olivares.ai/how-to/security-hardening/)
- **Reference:** [Supported tools](https://docs.olivares.ai/reference/supported-tools/) · [Network destinations](https://docs.olivares.ai/reference/network-destinations/) · Olivares AI has 33 modules and 136 integrations: [every module](https://docs.olivares.ai/reference/modules/overview/) · [every connector](connectors/README.md) · How it fits together: [`ARCHITECTURE.md`](ARCHITECTURE.md)
- **Releases:** [GitHub](https://github.com/olivaresai/olivares/releases) · [`CHANGELOG.md`](CHANGELOG.md)

## Security

Found a vulnerability? Report it privately through [`SECURITY.md`](SECURITY.md). Olivares AI has no mandatory telemetry. Olivares AI Community never calls Olivares AI. A server activated with an Olivares AI Engineer or Olivares AI Business license renews its lease with the license service; a server licensed by file makes no call. When a check at one of the four deny-closed enforcement points cannot decide, the action does not run. [Security model](https://docs.olivares.ai/explanation/security/security-model/) · [Harden an install](https://docs.olivares.ai/how-to/security-hardening/).

## Contribute

Contributions are welcome. [`CONTRIBUTING.md`](CONTRIBUTING.md) explains the setup, the sign-off and how connectors fit in. [Code of conduct](CODE_OF_CONDUCT.md) · [Governance](GOVERNANCE.md).

## Support

Bugs and questions go to GitHub issues and discussions: [`SUPPORT.md`](SUPPORT.md) says which. Olivares AI is built in the open. If it helps you, support its development on GitHub Sponsors or tip us on Ko-fi. Sponsors who want to be named appear in [`SUPPORTERS.md`](SUPPORTERS.md). Sponsorship is not a support contract.

[![GitHub Sponsors](https://img.shields.io/badge/GitHub%20Sponsors-Sponsor-EA4AAA?logo=githubsponsors&logoColor=white)](https://github.com/sponsors/olivaresai)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/Z1R625SAD2)

## License

The engine, modules and console are **AGPL-3.0-only**; the SDK, connectors and clients are **Apache-2.0**. Commercial code is built separately and is not in this repository; commercial licensing: `enterprise@olivares.ai`. Contributions need a DCO sign-off (`git commit -s`) and the [CLA](CLA.md).

> Provided **as is**, without warranty of any kind and without liability for loss of data, business interruption or lost profits. See [`DISCLAIMER.md`](DISCLAIMER.md).

---

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-mark-dark.svg">
  <img src=".github/assets/olivares-mark-light.svg" alt="Olivares AI" width="44">
</picture>

<sub><strong>Every AI tool. One server. Any browser.</strong> · Ground truth for enterprise AI · <a href="https://olivares.ai">olivares.ai</a> · <a href="LICENSING.md">AGPL-3.0 + commercial</a></sub>

</div>
