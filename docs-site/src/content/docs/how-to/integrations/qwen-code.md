---
title: Integrate Qwen Code
description: >-
  Run unmodified Qwen Code under Olivares AI from any browser: ACP Registry install, sealed-key proxy for OpenAI-compatible or Ollama models, OS confinement, inline approvals, and Ed25519 audit.
---

Olivares AI runs the **official Qwen Code CLI** (`@qwen-code/qwen-code`, `qwen --acp --experimental-skills`) unmodified on your Linux server and exposes it in your browser console. Every session runs in its own confined OS process with inline approvals, sealed provider credentials, and a tamper-evident Ed25519 hash-chained audit record.

Complete [Your first hour](/how-to/first-hour/) before starting here. For day-to-day session controls, see [Operate a provider session](/how-to/operate-provider-sessions/).

## Install and verify Qwen Code

Olivares AI installs Qwen Code from the official Agent Client Protocol (ACP) Registry (`qwen-code`, supported `>=0.28.4 <1.0.0`, running on Node.js 22 or newer). It does not modify or vendor the upstream CLI.

From **AI tools** (`/agent-tools`) in the console, or from the server CLI:

```sh
olivares tool install qwen-code
olivares tool list -o json
```

The install receipt records the package version, digest, and `--version` probe. Every session launch re-verifies the executable before starting.

## Choose how Qwen Code connects

Qwen Code authenticates via its `openai` ACP method or its private profile home (`QWEN_HOME`, default `~/.qwen`; workspace skills under `.agents/skills`):

1. **OpenAI or OpenAI-compatible provider (`openai`, `openai_compatible`):** Add your API key and endpoint under **Providers** (`/providers`). See [Add a provider](/how-to/add-a-provider/).
2. **Local models (`ollama`):** Point a provider record at a reachable Ollama endpoint with a model name - no API key required.

When running on a key from **Providers**, Olivares AI **keeps the real key in the server**. The Qwen Code process receives an ephemeral `olivares-session-...` token in `OPENAI_API_KEY` and the bound model in `OPENAI_MODEL` (defaulting to `qwen3.5-plus` for `openai_compatible` when no model is pinned). The engine's per-session proxy injects the real key only on the configured endpoint after TLS verification. The real key never enters the child environment, logs, transcripts, or backups, and the session token expires when the launch ends.

## Start a governed session

Open **Sessions → New session**, select **Qwen Code**, choose your provider profile and project folder, and start. Or use the CLI:

```sh
olivares session start /path/to/project --tool qwen-code --name qwen-work
olivares session send qwen-work "Review the API handlers and list missing input checks."
olivares session follow qwen-work
```

Olivares AI launches Qwen Code in `default` ask mode (never `auto`, `auto-edit`, or `yolo`), requiring explicit approval before file edits or shell commands. Model selection is carried over ACP `configOptions` (`CarriesModel`), and session MCP servers are wired over ACP (`SessionMCP`).

## Confinement, approvals, and audit

- **Linux OS confinement:** Each session runs in per-session Linux user, network, and mount namespaces with seccomp filtering, Landlock folder confinement limiting writes to the selected project folder, and host SELinux or AppArmor enforcement.
- **Inline approvals:** In **Supervised** mode, file edits and shell commands pause for your explicit **Approve once** or **Deny** in the browser console (with Web Push notifications if the tab is closed) or `Allow? [y/N]` in the CLI. See [Govern and approve](/how-to/govern-and-approve/).
- **Ed25519 signed audit:** Every session launch, approval decision, and tool execution is recorded in the append-only, hash-chained, Ed25519-signed audit ledger under **Audit** (`/audit`), with secrets and session tokens redacted.

## Edition boundaries

| Capability | Community (AGPL-3.0) | Engineer | Business |
|---|---|---|---|
| Official Qwen Code install and private `QWEN_HOME` | Included | Included | Included |
| Browser console, real multi-tab terminal, files, diff, Git, and PRs | Included | Included | Included |
| Own OpenAI, OpenAI-compatible, or Ollama providers with sealed-key proxy | Included | Included | Included |
| Linux namespace, Landlock, SELinux/AppArmor confinement, inline approvals, Ed25519 audit | Included | Included | Included |
| Multi-session cockpit, shared organization providers, managed MCP servers, egress DLP/guardrails, per-person budgets | - | Included | Included |
| SSO/LDAP/Keycloak, department grants, custom Cedar policies, AI runtime firewall, audit export, fleet management | - | - | Included |

For host hardening and ledger export, see [Security hardening](/how-to/security-hardening/).
