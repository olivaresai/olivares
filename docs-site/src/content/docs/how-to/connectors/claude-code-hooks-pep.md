---
title: "Claude Code hooks & enforcement (the PEP)"
description: >-
  A short list of rules that the Claude Code connector answers by itself: refuse a tool call, or ask
  the person who uses Claude Code.
sidebar:
  order: 5
---

This page is for a Claude Code that a person starts outside Olivares AI. The connector `claude` can
answer its hooks from a short list of rules. Every edition has it.

There is a second way, the hook `olivares claude-hook`:

| | The connector (this page) | The hook `olivares claude-hook` |
|---|---|---|
| Who decides | The rules of the connector, the same for everyone. | The server, for the person who uses Claude Code. |
| What each person needs | The hook in the settings of Claude Code. | A token and two variables. |
| Approvals and the kill switch | It does not use them. | It uses them. |
| When nothing answers | The tool runs, unless the hook says `"onFailure": "block"`. | The tool does not run. |

For a team, choose the second way. The steps are in
[Integrate Claude Code](/how-to/integrations/claude-code/). Do not combine the two: the file that the
second way installs turns off the hooks that people add.

## Turn it on

1. Add the connector `claude`, as in [Integrate Claude Code](/how-to/integrations/claude-code/).
2. Edit the connector and select **Add setting**. The setting is `enforcement`, and its value is your
   rules:

   ```json
   {
     "rules": [
       { "tool": "Bash", "decision": "ask", "reason": "A person decides on shell commands" },
       {
         "resource_kind": "file",
         "mode": "write",
         "decision": "deny",
         "reason": "This computer only reads"
       }
     ]
   }
   ```

3. Select **Save connector**. If the rules are not correct, the connector does not start and its
   **Status** is **Failed**.
4. Add the hook to `settings.json` in the folder `~/.claude` for one person. For everyone on the
   computer, add it to the managed settings file, `/etc/claude-code/managed-settings.json` on Linux.

   ```json
   {
     "hooks": {
       "PreToolUse": [
         {
           "hooks": [
             {
               "type": "http",
               "url": "http://127.0.0.1:4318/hooks",
               "timeout": 10,
               "onFailure": "block"
             }
           ]
         }
       ]
     }
   }
   ```

`onFailure` needs Claude Code 2.1.295 or later. Without it, the tool runs when the connector does not
answer. If the connector has an `auth_token`, the hook must send it. See
[HTTP hook fields](https://code.claude.com/docs/en/hooks#http-hook-fields) in the documentation of
Claude Code.

If you configure the connectors in the file of `OLIVARES_SOURCES_CONFIG`, write the rules as one string
in `config.enforcement`.

## The rules

The first rule that matches decides. If none matches, Claude Code continues with its own permissions.

| Field | What it holds |
|---|---|
| `tool` | The name of a tool, or its start and `*`: `Bash`, `mcp__*`. |
| `resource_kind` | What the tool touches: `file`, `shell`, `http.url`, `web.search`, `mcp.tool` or `agent.task`. |
| `mode` | `read` or `write`. Only the tools for files and for the web have one. |
| `decision` | `deny` or `ask`. With `ask`, Claude Code asks the person who uses it. |
| `reason` | The text that Claude Code shows. |

A field that you leave out of a rule matches everything. Only `decision` is required.

## What you see in the console

An administrator opens the session in **Sessions** and finds each `deny` and `ask` under **Checks**.
The same list says when a session still calls the hook but has stopped sending its telemetry for 2
minutes. Olivares AI Engineer also collects these findings in **Security**.

## Watch the settings files

Three settings only read files on the computer of the server and report what they find:

| Connector | Setting | What it reports |
|---|---|---|
| `managed-settings` | `config_path` | The managed settings file is missing, cannot be read, or differs from `expected_policy`. |
| `claude` | `managed_mcp_path` | An MCP server is allowed only by its name. |
| `claude` | `sandbox_path` | The sandbox settings let a command run outside the sandbox. |

The reports appear in **Security**, a page of Olivares AI Engineer. Olivares AI Community has no page for
them. Olivares AI Engineer also checks and writes the managed settings file from the console, in
**Managed policy**.

<img class="light:sl-hidden" src="/console/claude-policy-dark.png" alt="Managed policy: two rules of the policy that are missing from the settings file of a computer.">
<img class="dark:sl-hidden" src="/console/claude-policy-light.png" alt="Managed policy: two rules of the policy that are missing from the settings file of a computer.">

## Limits

- The rules reach only a Claude Code that has the hook in its settings. People can remove it from their
  own file, but not from the managed settings file.
- A rule sees the tool call, not what a program does after Claude Code starts it. To keep an agent
  inside a folder, start the session in Olivares AI.
