<div align="center">

<h1><picture><source media="(prefers-color-scheme: dark)" srcset=".github/assets/olivares-mark-dark.svg"><img src=".github/assets/olivares-mark-light.svg" height="34" align="absmiddle" alt=""></picture> Olivares AI</h1>

**Olivares AI is one AI server for several people: a family, a small team or a company.** Install it once on a Linux machine, and each person works with Claude Code, Antigravity, OpenCode, Codex or a local model from the browser.

Each person has their own login, accounts and sessions. The work goes on when you close the laptop, and you can pick it up on your phone.

[![Latest release](https://img.shields.io/github/v/release/olivaresai/olivares?color=f08000&label=release)](https://github.com/olivaresai/olivares/releases/latest)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-28282B)](LICENSING.md)
[![Questions: Discussions](https://img.shields.io/badge/questions-Discussions-28282B?logo=github)](https://github.com/olivaresai/olivares/discussions)

**English** · [Español](docs/i18n/README.es.md) · [简体中文](docs/i18n/README.zh.md) · [Русский](docs/i18n/README.ru.md) · [日本語](docs/i18n/README.ja.md) · [Deutsch](docs/i18n/README.de.md) · [Français](docs/i18n/README.fr.md) · [Українська](docs/i18n/README.uk.md) · [한국어](docs/i18n/README.ko.md) · [Português](docs/i18n/README.pt.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/readme-session-dark.webp">
  <img src=".github/assets/readme-session-light.webp" width="880" alt="A Claude Code session in the Olivares AI console. It has fixed a late certificate alert, edited two Go files and run the tests. A panel on the right lists its two subagents, and the sidebar lists three more sessions.">
</picture>

<sub>A Claude Code session on Olivares AI. The tool, the edits and the tests are real; the model's words are scripted.</sub>

</div>

## Install

On the Linux server:

```sh
curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh
sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
```

The first command installs the signed package and starts the service. The second prints a one-time setup token.

1. Open `https://<server>:8443` on any computer. The browser warns you once, because the server signs its own certificate: `https://<server>:8443/trust` shows how to trust it. If the server has a firewall, open port 8443.
2. Paste the token and create the administrator.
3. Under **AI tools**, install a tool and sign in to it. An API key or a local model goes under **Providers**.
4. Under **Sessions**, choose a folder and start.

It is tested on AlmaLinux, Rocky Linux and RHEL 10, Fedora 44 and 45, Debian 12 and 13, Ubuntu 24.04 and 26.04, and openSUSE Leap 16 (with [its own steps](INSTALL.md#native-package-rpm-with-zypper-opensuse-leap-160)).

**Another way:** [Docker](INSTALL.md#docker) · [Windows](https://docs.olivares.ai/how-to/install-on-windows/) · [macOS](docs/INSTALL-OTHER-WAYS.md#macos-and-homebrew) · [apt, dnf and apk repositories](docs/INSTALL-OTHER-WAYS.md#the-signed-package-repository) · [a ready-made server image](docs/INSTALL-OTHER-WAYS.md#olivares-ai-server) · [from source](docs/INSTALL-OTHER-WAYS.md#from-source) · [all of them](docs/INSTALL-OTHER-WAYS.md)

## How it differs from a tool you start with `npx`

- **Linux confines every session.** Each one gets its own user, network and process namespaces, with Landlock and seccomp on top. If the server cannot set that up, the session does not start.
- **Your API keys never reach the agent.** The key stays in the server. The agent gets a token that is good for its own session and nothing else.
- **One server for several people and several vendors' tools.** There is no limit on people. Start in Claude Code and go on in OpenCode or Codex: a new session begins with a summary of the first one, which you can edit.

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

We install each tool unmodified, from its publisher or the ACP Registry. GLM Agent is a community project, not a Z.ai product. Local models run through Ollama, vLLM, llama.cpp or LM Studio. Beside the agent you have terminals on the server, the files, the diff of every change, and Git up to the pull request. You answer its questions from the browser, you can stop every session with one switch, and a signed record keeps what ran. [What each tool can do](https://docs.olivares.ai/reference/supported-tools/).

## What it does not do

- **It brings no AI of its own.** You use your subscriptions, your API keys or your own models, and you pay their vendors directly.
- **It does not run sessions on macOS or Windows by itself.** There it needs Docker Desktop or WSL 2.
- **It is not a firewall.** A session reaches what your network lets it reach, except the server itself.
- **It does not hide a personal login from its own tool.** When you sign in to Claude Code with your subscription, that login lives in your private home on the server, as it would on your laptop.
- **It is not the quickest way for one person on one laptop.** For that, use the vendor's tool directly.

## Editions

- **Olivares AI Community**, free and open source: everything on this page.
- **Olivares AI Engineer**, US$19 a month: many sessions on one screen, shared providers and folders, rules, skills, knowledge and usage limits.
- **Olivares AI Business**, US$99 a month: sign-in with your company's identity, departments, cost per person, and evidence for audits.

The price is per server, never per person. [Compare them](https://olivares.ai/pricing). For several organizations, or a site without internet, there is Olivares AI Enterprise, by contract.

## Ask, or tell us where it stopped

- A question, or an install that got stuck: [Discussions](https://github.com/olivaresai/olivares/discussions).
- A bug: [open an issue](https://github.com/olivaresai/olivares/issues/new/choose).
- A vulnerability: in private, as [`SECURITY.md`](SECURITY.md) says.

## More

[Quickstart](https://docs.olivares.ai/start/quickstart/) · [Documentation](https://docs.olivares.ai) · [Security model](https://docs.olivares.ai/explanation/security/security-model/) · [Architecture](docs/ARCHITECTURE.md) · [Roadmap](docs/ROADMAP.md) · [Changelog](CHANGELOG.md) · [Contribute](.github/CONTRIBUTING.md) · [Sponsor](https://github.com/sponsors/olivaresai)

Olivares AI Community needs no license key and sends no telemetry. The server and the console are AGPL-3.0; the SDK, the connectors and the clients are Apache-2.0 ([licensing](LICENSING.md)). It comes without warranty ([disclaimer](DISCLAIMER.md)).
