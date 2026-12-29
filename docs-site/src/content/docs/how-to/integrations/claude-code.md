---
title: Integrate Claude Code
description: >-
  For a Claude Code that a person starts outside Olivares AI: record what it does on your
  server, and make it ask the server before each tool call.
---

A session that you start in Olivares AI needs nothing from this page. See
[Run Claude Code with Olivares AI](/how-to/run-claude-code-with-olivares/).

This page is for a Claude Code that a person starts in their own terminal, on the computer where
the server runs. It has two parts. Each one works without the other, and every edition has both.

| Part | What it does | What it does not do |
|---|---|---|
| The `claude` connector | It records each session: the tools, the files read and written, the tokens and the cost. | It stops nothing. |
| The `olivares claude-hook` hook | It asks the server before each tool call. Without an answer, the tool does not run. | It does not follow a program that Claude Code has started. |

## Record what Claude Code does

1. In the console, open **People > Administration > Connectors** and select **Add connector**. You need an
   account that administers the whole installation.
2. Choose the connector `claude`, write a name and choose your organization in **Tenant**. Leave
   the rest as it is.
3. Select **Save connector**. The connector starts without a restart.
4. Each person adds this to `settings.json` in the folder `~/.claude` of their own home. If the file
   already has an `env` block, add the lines to that block.

   ```json
   {
     "env": {
       "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
       "OTEL_METRICS_EXPORTER": "otlp",
       "OTEL_LOGS_EXPORTER": "otlp",
       "OTEL_EXPORTER_OTLP_PROTOCOL": "grpc",
       "OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4317"
     }
   }
   ```

5. Start Claude Code and give it a task. An administrator sees the session in **Sessions** as
   **Observed**.

The connector keeps tool names, paths, token counts and costs. It does not keep prompts, tool
output or API bodies.

It listens only on this computer: `127.0.0.1:4317` for gRPC and `127.0.0.1:4318` for HTTP. Two
cases need more settings, which you write with **Add setting**:

- **You also use the Codex or the Grok connector.** They can use port 4318 too. Give each connector
  its own address: `http_addr` in this one, `otlp_http_addr` in those two.
- **Claude Code runs on other computers.** Set `grpc_addr` to an address of this server,
  `allow_public_bind` to `true` and `auth_token` to a secret. Each Claude Code sends the secret in
  `OTEL_EXPORTER_OTLP_HEADERS`. The receiver does not encrypt the data, so put a VPN or a proxy with
  TLS in front of it.

## Ask the server before each tool call

These steps are for the Linux packages. Run the commands on the server, signed in with
`olivares login` as an administrator.

1. Write the rules in `/etc/olivares/claude-rules.json`. The ID of your organization is in the line
   `TENANT` of `olivares auth status`. This example refuses web pages and allows the rest:

   ```json
   {
     "listen": "127.0.0.1:8447",
     "tenants": [
       {
         "tenant": "<organization-id>",
         "require_firm_identity": true,
         "policy": {
           "version": "1",
           "default": "allow",
           "rules": [
             {
               "tool": "WebFetch",
               "decision": "deny",
               "reason": "Web pages are not allowed here"
             }
           ]
         }
       }
     ]
   }
   ```

2. Give the file to the server and restart it. If the file is missing or is not correct, the server
   does not start, and `journalctl -u olivares` says why.

   ```sh
   echo 'OLIVARES_HOOK_PEP_CONFIG=/etc/olivares/claude-rules.json' | sudo tee -a /etc/olivares/olivares.env
   sudo systemctl restart olivares
   ```

3. Create one token for each person. The command shows it once.

   ```sh
   olivares tokens issue --name claude-code-ana
   ```

4. The person keeps the token in a file that only they can read, and sets two variables before they
   start Claude Code:

   ```sh
   export OLIVARES_HOOK_PEP_URL=http://127.0.0.1:8447
   export OLIVARES_HOOK_PEP_TOKEN="$(cat ~/.config/olivares/claude-code.token)"
   ```

5. Install the hook for everyone on this computer. The command replaces the file, so save your own
   version first if you have one. The two timeouts leave time to answer the approvals of the
   sessions that run in Olivares AI.

   ```sh
   sudo mkdir -p /etc/claude-code
   sudo olivares agent managed-settings \
     --pep-command 'olivares claude-hook --timeout 15m30s' --timeout 990 \
     --out /etc/claude-code/managed-settings.json
   ```

From now on, every Claude Code on this computer asks the server before each tool call. People cannot
turn this off in their own settings. The hooks that they or a project added no longer run, and a
Claude Code without the two variables runs no tool.

To test it, run this in the person's shell:

```sh
printf '%s\n' '{"hook_event_name":"PreToolUse","tool_name":"WebFetch","tool_input":{"url":"https://example.com"}}' | olivares claude-hook
```

The answer contains `"permissionDecision":"deny"` and the reason from your rule. If the reason is
`governed PEP endpoint not configured (deny-closed)`, the variables are not set.

### The rules

The first rule that matches decides. Restart the server after each change to the file.

| Field | What it holds |
|---|---|
| `tool` | The name of a tool, or its start and `*`: `Bash`, `mcp__*`. |
| `resource_kind`, `mode` | What the tool touches (`file`, `shell`, `http.url`, `mcp.tool`), and if it reads or writes (`read`, `write`). |
| `subtree`, `paths` | The folder, or the list of paths, that the rule covers. Both are absolute. |
| `decision` | `allow`, `ask` or `deny`. |
| `reason` | The text that the agent and the person read. |
| `default` | The decision when no rule matches. If it is missing, the decision is `deny`. |

- **They also apply inside Olivares AI.** The sessions that Olivares AI starts in that organization
  follow the same rules. A session that gets 3 refusals in a row, or 20 in total, stops and waits for
  a person. `denial_budget` changes those numbers.
- **`ask` waits for a person.** In a session that Olivares AI starts, the session shows the request. For
  a Claude Code started outside, Claude Code asks the person who uses it, and the request also appears
  in **Rules > Approvals**.
- **Paths are strict.** With a rule for paths, a call whose path the server cannot determine is an
  `ask`. An example is a shell command that builds its path.
- **You can try the rules first.** Beside `policy`, write `"enforcement": "observe"` and
  `"observe_until": "2027-01-31T00:00:00Z"`. Until that date, the server records what it would refuse
  and lets it run.
- **Kill switch.** After **Stop all agents**, the server refuses every tool call.

## What you see in the console

The signed ledger holds each answer of the server, and **Sessions** shows the recorded sessions to
administrators. Olivares AI Engineer adds the **Access map**, the findings in **Security** and the state
of the connector in **Health**. Olivares AI Business adds budgets and cost reports in
**Cost & FinOps**.

<img class="light:sl-hidden" src="/overview/09-budgets-finops-dark.webp" alt="Cost & FinOps in Olivares AI Business: the spend of the month, its trend, and what it went to.">
<img class="dark:sl-hidden" src="/overview/09-budgets-finops-light.webp" alt="Cost & FinOps in Olivares AI Business: the spend of the month, its trend, and what it went to.">

## Limits

- The hook sees the tool calls of Claude Code, not what a program does after Claude Code starts it.
  To keep an agent inside a folder, start the session in Olivares AI. See
  [what the confinement of each tool depends on](/reference/supported-tools/#confinement-depends-on-the-connection).
- The record depends on the settings of each person, who can remove the block. Another program on
  the computer can send false data unless you set `auth_token`.
