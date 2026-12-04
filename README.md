<div align="center">

<a href="https://olivares.ai"><img src=".github/assets/olivares-icon-badge.svg" alt="Olivares AI" width="64" height="64"></a>

# Olivares AI

**Every AI tool. One server. Any browser.**

[Install](#install) · [Docs](https://docs.olivares.ai) · [Releases](https://github.com/olivaresai/olivares/releases) · [Architecture](ARCHITECTURE.md)

[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSING.md) <!-- release -->[![Latest release: 1.0.0](https://img.shields.io/badge/release-1.0.0-28282B)](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->

**English** · [Español](./README.es.md) · [简体中文](./README.zh.md) · [Русский](./README.ru.md) · [日本語](./README.ja.md) · [Deutsch](./README.de.md) · [Français](./README.fr.md) · [Українська](./README.uk.md) · [한국어](./README.ko.md) · [Português](./README.pt.md)

<img src=".github/assets/console-overview-dark.webp" width="840" alt="The Overview screen of the Olivares AI Community console for the Larkspur Freight organization: today's sessions and approvals, the requests that need you, and the sessions at work across the official AI tools">

</div>

Olivares AI runs the official AI coding agents and your local models on a Linux server you own, and everyone works with them from a browser. It starts Claude Code, Codex, Antigravity, Grok Build, OpenCode, Cursor CLI and the tools of the ACP Registry as their vendors ship them, beside models on Ollama, vLLM or llama.cpp, confines each session with the Linux kernel and records what ran in a signed ledger. This repository is Olivares AI Community: the open-source server, engine and web console.

## What you get

- **Sessions in the browser.** Start, follow, steer, stop and resume sessions of the official tools, and follow every tool call and subagent as it runs. A session keeps running when a laptop closes.
- **Your own providers and local models.** A vendor sign-in, an API key, an OpenAI-compatible endpoint, or Ollama, vLLM and llama.cpp. A stored key stays on the server: each session gets a token of its own, never the key.
- **A terminal, files and Git.** Terminals on the Linux host beside the agent, a file browser, the diff of every change, and Git through to the pull request.
- **Sessions confined by the kernel.** Each session runs confined on Linux, and each person's sessions, transcripts and accounts are their own, the administrator's included. How far the confinement reaches depends on the tool: [supported tools](https://docs.olivares.ai/reference/supported-tools/).
- **Approvals, an emergency stop and a signed record.** You answer the questions your agent raises, one switch stops every session, and `olivares audit verify` checks the hash-chained, Ed25519-signed record of what ran.
- **Deny-closed checks.** Olivares AI checks an action before it runs at four deny-closed enforcement points. Olivares AI Community holds two of them: the Claude Code hook and the MCP tool-call gate.
- **No limit on people.** Local users without seat counts. Every install backs itself up daily and tests a restore weekly.
- **One Go binary.** 33 modules and 136 integrations behind a REST API, a gRPC subset, a CLI and a Terraform provider, on SQLite or on PostgreSQL with row-level security.

## Install

Olivares AI runs on a Linux server, and people use it from a browser on any system. Every release is signed with Sigstore.

<!-- install-blocks -->
**AlmaLinux 10.** The `.rpm` package adds a hardened `olivares` service with its SELinux policy, brings `git`, and on a running systemd host it starts the service.

**Debian 12, Debian 13, Ubuntu 24.04 LTS and Ubuntu 26.04 LTS.** The `.deb` package adds a hardened `olivares` service, and on a running systemd host it starts it. On Ubuntu 24.04 and later it also loads the AppArmor profile that sessions need.

The package steps in `INSTALL.md` verify the signed checksums with `cosign` and the package with `sha256sum` before they install it, and show how to open the firewall. Every file of the release: the <!-- release -->[release page](https://github.com/olivaresai/olivares/releases/tag/1.0.0)<!-- /release -->.

**Docker.** A multi-arch image based on AlmaLinux 10 that runs as a non-root user. The [Docker steps](INSTALL.md#docker) verify the image signature with `cosign`, load the session profiles and run the verified digest. On Windows: the `OlivaresAI-Setup-<version>-x64.exe` installer, `install.ps1` (WSL 2) or Docker Desktop, in [install on Windows](https://docs.olivares.ai/how-to/install-on-windows/).
<!-- /install-blocks -->

The first start, the one-time setup token and the server's certificate: [`INSTALL.md`](INSTALL.md) and [install on your network](https://docs.olivares.ai/how-to/install-on-your-network/).

## Documentation

Everything is at [docs.olivares.ai](https://docs.olivares.ai): [Quickstart](https://docs.olivares.ai/start/quickstart/) · [Your first hour](https://docs.olivares.ai/how-to/first-hour/) · [Back up and restore](https://docs.olivares.ai/how-to/backup-and-restore/) · [Upgrade and roll back](https://docs.olivares.ai/how-to/upgrade-and-rollback/) · [Network destinations](https://docs.olivares.ai/reference/network-destinations/) · [Every module](https://docs.olivares.ai/reference/modules/overview/).

How it fits together: [`ARCHITECTURE.md`](ARCHITECTURE.md). Every connector: [`connectors/README.md`](connectors/README.md). What changed: [`CHANGELOG.md`](CHANGELOG.md).

## Security

Report a vulnerability privately through [`SECURITY.md`](SECURITY.md). Olivares AI has no mandatory telemetry, and Olivares AI Community never calls Olivares AI. A server activated with an Olivares AI Engineer or Olivares AI Business license renews its lease with the license service; a server licensed by file makes no call. When a check at one of the four deny-closed enforcement points cannot decide, the action does not run. [Security model](https://docs.olivares.ai/explanation/security/security-model/) · [Harden an install](https://docs.olivares.ai/how-to/security-hardening/).

## Contributing

Contributions are welcome. [`CONTRIBUTING.md`](CONTRIBUTING.md) covers the setup, the sign-off and how connectors fit in. [Code of conduct](CODE_OF_CONDUCT.md) · [Governance](GOVERNANCE.md) · [`SUPPORT.md`](SUPPORT.md) says where questions and bugs go.

## License

The engine, modules and console are **AGPL-3.0-only**; the SDK, connectors and clients are **Apache-2.0**: [`LICENSING.md`](LICENSING.md). Contributions need a DCO sign-off (`git commit -s`) and the [CLA](CLA.md). Provided **as is**, without warranty of any kind and without liability for loss of data, business interruption or lost profits: [`DISCLAIMER.md`](DISCLAIMER.md).
