---
title: Integrate GitHub Copilot
description: >-
  Run unmodified GitHub Copilot CLI under Olivares AI from any browser: ACP Registry install, private device-code sign-in, OS confinement, inline approvals, and Ed25519 audit.
---

Olivares AI runs the **official GitHub Copilot CLI** (`@github/copilot`, `copilot --acp`) unmodified on your Linux server and exposes it in your browser console. Every session runs in its own confined OS process with inline approvals, a private profile home, and a tamper-evident Ed25519 hash-chained audit record.

Complete [Your first hour](/how-to/first-hour/) before starting here. For day-to-day session controls, see [Operate a provider session](/how-to/operate-provider-sessions/).

## Install and verify GitHub Copilot

Olivares AI installs GitHub Copilot from the official Agent Client Protocol (ACP) Registry (`github-copilot-cli`, supported `>=1.0.115 <2.0.0`, which loads the platform's native binary `@github/copilot-linux-x64` or `@github/copilot-linux-arm64`). It never modifies or vendors the upstream package.

From **AI tools** (`/agent-tools`) in the console, or from the server CLI:

```sh
olivares tool install github-copilot
olivares tool list -o json
```

The install receipt records the package version, measured digest, and `--version` probe. Every launch re-verifies the binary before starting.

## Sign in with your GitHub account

GitHub Copilot runs **only on its own GitHub sign-in** in the user's private profile home (`COPILOT_HOME`, default `~/.copilot`). It cannot run on a key from **Providers** because GitHub Copilot's requests go directly to GitHub's endpoints rather than through the server's sealed-key proxy, and personal vendor subscriptions are never shared between users.

1. Open **AI tools** (`/agent-tools`), select **GitHub Copilot**, and start sign-in (`copilot login --device-code`).
2. Olivares AI displays the device code and `github.com` verification link so you can authorize from any browser, even when the server is remote or headless.
3. Credentials are stored inside your private `COPILOT_HOME` and isolated from every other user on the server.

## Start a governed session

Open **Sessions → New session**, select **GitHub Copilot**, choose your signed-in profile and project folder, and start. Or use the CLI:

```sh
olivares session start /path/to/project --tool github-copilot --name copilot-work
olivares session send copilot-work "Audit the Makefile targets and explain how releases are packaged."
olivares session follow copilot-work
```

Olivares AI launches `copilot --acp` in its `agent` ask mode (`https://agentclientprotocol.com/protocol/session-modes#agent`) with `allow_all` forced off (`OffOptions`), so GitHub Copilot cannot bypass approval prompts. Managed MCP servers (Olivares AI Engineer) configured for the session are wired over ACP (`SessionMCP`).

## Confinement, approvals, and audit

- **Linux OS confinement:** Each session runs in per-session Linux user, network, and mount namespaces with seccomp filtering, Landlock folder confinement restricting writes to the selected project folder, and host SELinux or AppArmor enforcement.
- **Inline approvals:** In **Supervised** mode, file edits and shell commands pause for your explicit **Approve once** or **Deny** in the browser console (with Web Push notifications when the tab is closed) or `Allow? [y/N]` in the CLI. See [Govern and approve](/how-to/govern-and-approve/).
- **Ed25519 signed audit:** Every session launch, approval decision, and tool execution is recorded in the append-only, hash-chained, Ed25519-signed audit ledger under **Audit** (`/audit`), with tokens and credentials redacted.

## Edition boundaries

| Capability | Community (AGPL-3.0) | Engineer | Business |
|---|---|---|---|
| Official GitHub Copilot CLI install, device-code sign-in, and private `COPILOT_HOME` | Included | Included | Included |
| Browser console, real multi-tab terminal, files, diff, Git, and PRs | Included | Included | Included |
| Linux namespace, Landlock, SELinux/AppArmor confinement, inline approvals, Ed25519 audit | Included | Included | Included |
| Multi-session cockpit, managed MCP servers, egress DLP/guardrails, per-person budgets | - | Included | Included |
| SSO/LDAP/Keycloak, department grants, custom Cedar policies, AI runtime firewall, audit export, fleet management | - | - | Included |

For host hardening and ledger export, see [Security hardening](/how-to/security-hardening/).
