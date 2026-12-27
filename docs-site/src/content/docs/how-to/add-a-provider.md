---
title: Add a provider and launch Claude Code, Codex, Antigravity or OpenCode
description: >-
  Register an API key with the server, test the connection without
  spending anything, bind it to a provider profile, and launch the first
  session, from the console and from the CLI.
---

This page is the first hour of the **provider** plane: where your API key goes, how
you know it works, and how a session launches with it.

A server environment variable is still one answer to the first question, and those
variables still work. They are no longer the only path, and they are no longer how a new
operator starts.

## What the three words mean

One sentence each, because the product used to blur them and the refusals it gives
you name them apart.

| Word | What it is |
|---|---|
| **Provider** | An API key or a local model endpoint, an optional `base_url`, and its kind (`anthropic`, `openai`, `xai`, `gemini`, `openai_compatible`, `ollama`). |
| **Provider profile** | An identity on this machine: which official CLI runs, and under which configuration home and user home. |
| **Session** | One launched child process, under one profile, using one provider's credential. |

## First session from the console

On a fresh installation, an administrator can add an Anthropic or OpenAI key, or
an Ollama endpoint, on **Providers** under **Tools**. After the connection test succeeds, Olivares AI
prepares Claude Code, Codex or OpenCode respectively: it installs the tool if
needed and resolves its profile using homes inside the data volume. Choose
**New session**, enter a prompt and start. No filesystem path is required.

If preparation fails, the provider stays saved. **Retry setup** reuses the installed
tool and matching profile; it does not ask for the key again. Tool installation
still requires system administration permission, and profile resolution requires
profile write permission. Existing-home registration remains available for
advanced setups. Existing tool logins and profile-selection rules keep applying.

## 1. Add the provider

### From the console

1. Open **Tools** in the top bar and choose **Providers**.
2. Select **Add an API key** in the page's header.
3. Choose the provider, give it a name you will recognize in a picker, and paste the
   key. Leave the endpoint empty unless you are pointing at your own gateway; an
   `openai_compatible` provider requires one, because there is no official endpoint
   to assume.
4. Confirm.

The engine seals the key at rest and returns a four-character hint. **The key is
never returned again**, including immediately after you write it. If you lose it,
rotate it: there is no read that recovers it.

### From the CLI

```sh
# The key is read from stdin. It is never a flag value: a flag lands the credential
# in your shell history and in the process table.
olivares provider add --kind anthropic --name "Anthropic (prod)" < key.txt

# Or from a named environment variable of your own shell:
OPENAI_KEY=sk-... olivares provider add \
  --kind openai --name "Codex" --key-env OPENAI_KEY

# A local Ollama has no key. Without --base-url it is http://127.0.0.1:11434.
olivares provider add --kind ollama
```

## 2. Test the connection

```sh
olivares provider test prv_01J8ABCDEF
```

The test asks the provider which models it serves. **It sends no completion and
spends nothing.**

It answers one of three things, and they are three different questions:

| Outcome | What it means | What to do |
|---|---|---|
| `ok` | The provider answered and accepted the credential. | Nothing. Bind it. |
| `refused` | The provider answered and rejected the credential. | Rotate the key. |
| `unreachable` | No answer was obtained. | Check the endpoint, the network and any proxy. **This says nothing about the key**: do not regenerate it. |

A provider you have not tested is shown as **not tested**, never as working.
Registering a credential is an intention; a test is a fact.

### Check a self-hosted model

For a self-hosted `openai_compatible` provider without a vendor preset, run
`olivares provider test <ref> --deep`. The API equivalent is
`POST /v1/m/sessions/providers/{ref}/test?deep=true`.
This opt-in check generates tokens and can incur usage: three requests, each capped
at 64 output tokens, within the probe's ten-second timeout. Set a default model
first if the server lists more than one model.

The saved `capabilities` observation names the tested model and reports `tools`,
`streaming`, `usage`, and `max_context`. Context length comes from the server's
`max_model_len` or `context_length` metadata; zero means unknown. It is not a
measured maximum. The console shows these results next to the default model.
A failed capability check exits 7. Missing results from an older engine exit 8.
Ordinary tests keep their existing connection exit codes and send no completion.
Retesting, changing the default model, rotating the key, or changing the endpoint
clears the previous capability observation.

The tool check asks the model to call a harmless function with `tool_choice: auto`.
A forced named tool can bypass vLLM's automatic parser and conceal a missing setup
flag. If no usable tool call is observed, check `--enable-auto-tool-choice` and
`--tool-call-parser` for the selected model. See the
[vLLM tool-calling documentation](https://docs.vllm.ai/en/latest/features/tool_calling/).
No returned function is executed.

## 3. Register a profile and bind the provider

Leave out `--config-home` and `--user-home` and the server makes the profile's own homes.
Only an administrator of the organization can name them by path.

Explicit home paths must already exist on the machine that runs the server.
The server validates them there and does not create missing explicit homes: an empty
fallback home would give a session a provider identity nobody configured.

```sh
olivares agent profile create \
  --driver claude \
  --config-home /home/ops/.claude \
  --user-home /home/ops \
  --name "Claude (work)" \
  --auth-source managed_injection \
  --provider prv_01J8ABCDEF
```

`--auth-source` decides where the child's provider identity comes from, and the two
values are not a fallback chain:

- `provider_account_home`: the login already saved inside the profile's own homes.
  Olivares AI injects nothing and never reads that file.
- `managed_injection`: a credential the engine supplies. With a provider bound, it
  is that provider's.

The shortcut combines detection, registration and provider binding. If neither
`--config-home` nor `--user-home` is supplied, the engine manages the homes. Without
`--provider`, it selects the profile a new session of the driver would use; with
`--provider`, it creates a profile with its own homes:

```sh
olivares agent deploy claude --provider prv_01J8ABCDEF
```

Install the tool under **AI tools** before using this shortcut. It does not sign in
to your vendor account.

To bind (or rebind) later:

```sh
olivares provider bind prv_01J8ABCDEF --profile ppf_01J8ZZZZZZ
```

The engine refuses a credential the profile's driver cannot read. An OpenAI key on a
Claude profile is a refusal that names both, at bind time and again at launch, not a
session that fails halfway through a handshake.

| Provider kind | Drivers that read it | With a custom `base_url` |
|---|---|---|
| `anthropic` | `claude`, `opencode`, `kimi-code`, `glm-agent` | `claude`, `kimi-code`, `glm-agent` |
| `openai` | `codex`, `opencode`, `qwen-code` | `codex`, `qwen-code` |
| `xai` | `opencode` |  |
| `gemini` | `gemini-cli`, `antigravity` |  |
| `openai_compatible` | `codex`, `opencode`, `qwen-code`, `mistral-vibe`, `kimi-code`, `glm-agent` | `codex`, `qwen-code`, `mistral-vibe`, `kimi-code`, `glm-agent` |
| `ollama` | `codex`, `opencode`, `qwen-code` | `codex`, `opencode`, `qwen-code` |

Grok Build runs only on its own sign-in. It cannot run on a key from Providers: the key stays in the server, and Grok Build's requests do not go through the server. Use OpenCode with an `xai` key at xAI's own address, or sign Grok Build in under **AI tools**. In this release no tool runs on an `xai` key with a custom `base_url`.

For `anthropic`, `openai` and `xai`, OpenCode accepts only the vendor's own endpoint: leave `base_url` empty. Use `codex` for an `openai_compatible` gateway; use `codex` or `opencode` for `ollama`, and for a local `openai_compatible` server whose `base_url` is plain `http` at a loopback or private address, such as `http://127.0.0.1:8080/v1` (vLLM, llama.cpp). The `base_url` includes `/v1`.

Antigravity, Google's tool, uses a `gemini` provider key at Google's own API address; it
accepts no custom endpoint. Install it under **AI tools** or with
`olivares tool install antigravity`: it comes from the ACP Registry, as Google publishes it.
On its own sign-in it offers a Google account (`--method oauth-personal`, the default),
Gemini Enterprise on Google Cloud (`oauth-business`) and Vertex AI / Agent Platform
(`agent-platform`). The two Google Cloud methods also need `--gcp-project <project>` and
`--gcp-location <region>` (such as `us-central1` or `global`), and Vertex AI needs
Google Cloud credentials in the account's folder on the server: without them the sign-in is
refused, and the refusal names the file. After you sign in at the link it gives,
`olivares tool login antigravity --account <name>` asks for the redirect URL from your
browser's address bar.

## 4. Launch the first session

```sh
olivares agent workspace add /srv/projects/platform-api --name platform-api --mode ro --dlp off
olivares agent session create \
  --name platform-api-1 \
  --workspace ws-123 \
  --provider-profile ppf_01J8ZZZZZZ
olivares agent session attach run-123
```

`--dlp off` registers the folder without content classification, which Olivares AI Community does not include. From Olivares AI Engineer up, you can leave the flag out and the content that is read gets labeled.

`--provider-profile` selects a profile explicitly. When profiled launches are
enabled, omitting it lets the engine resolve a profile for Claude Code, the default
tool: it reuses or creates a profile for the tool's own login or, otherwise, a
compatible provider record. This requires `sessions:profile:write`; without that
permission, choose a profile explicitly. Profile resolution and launch refusals
still apply.

From the console, the same path is **Onboarding → Agents and the first session**, or
**Sessions → New session**.

## Rotation and revocation

```sh
olivares provider rotate prv_01J8ABCDEF < new-key.txt   # reseals in place
olivares provider rm prv_01J8ABCDEF --yes               # irreversible
```

Rotation replaces the value under the same reference, so every profile bound to it
keeps working and the **next** launch uses the new key. A session already running
keeps the credential it started with. The previous connection test is cleared: a
verdict measured on a credential that no longer exists is not evidence about the one
replacing it.

Revocation destroys the sealed value and refuses every future launch **by name**. The
record and the bindings are kept on purpose: a profile that silently stopped naming
anything would read as a profile nobody configured. Revoking here does not revoke the
key at the provider; do that in their own console.

## A local model runtime on the Olivares AI Server

On the Olivares AI Server (the appliance, SELinux enforcing), a session bound to a provider on a loopback address can reach it
only on a port the policy labels for local model runtimes: 11434 (Ollama), 1234 (LM Studio), 8000 (vLLM) and 8080
(llama.cpp's `llama-server`). For a runtime on another port, label it once, as root:

```bash
sudo semanage port -l | awk -v p=11435 -v t=tcp '$2==t && $1 !~ /(reserved|ephemeral)_port_t$/ {for (i=3; i<=NF; i++) {split($i, r, /[-,]/); if (p>=r[1] && p<=(r[2] ? r[2] : r[1])) {print; n=1}}} END {exit (n || !NR)}' && sudo semanage port -a -t olivares_model_runtime_port_t -p tcp 11435
```

If the command prints a line, the port already has a label and nothing changes. If that label belongs to another service, use another port: taking the label could cost that service its port.

Until then the session does not start, and its error names this command.

## What the engine refuses, and why

| You see | It means |
|---|---|
| `provider credentials cannot be stored on this deployment` | No sealed vault is wired. The engine refuses to store a key rather than storing one it cannot protect. |
| `the provider connection test is not available` | No probe is wired. **Launching is unaffected.** |
| `a … credential is not readable by driver …` | The kind and the driver do not match. See the table above. |
| `the provider this profile is bound to is revoked` | Bind an active provider. |
| `this launch has two endpoints` | The deployment's inference gateway and the provider's own `base_url` both apply. Clear one; the engine does not choose. |
| `the registered provider credential could not be opened` | The launch is denied. **It does not fall back to a host credential**: that would run your session on an account you did not select. |

## The environment variables, and where they still apply

For Claude profiles with `managed_injection` that name **no** provider,
`OLIVARES_SESSION_RUNTIME_WIF` or `OLIVARES_SESSION_RUNTIME_TOKEN_FILE` supplies
the host-wide inference credential. A profile bound to a Providers record uses
that record instead; if its credential cannot be opened, launch is refused
without falling back to the host credential. A `provider_account_home` profile
uses its authorized tool login and needs neither variable.

## Related

- [Providers and tools](/reference/providers-and-tools/)
- [Operate a provider session](/how-to/operate-provider-sessions/)
- [Your first hour](/how-to/first-hour/)
- [CLI reference](/reference/cli/)
