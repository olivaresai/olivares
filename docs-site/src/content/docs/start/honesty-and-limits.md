---
title: Limits
description: >-
  What Olivares AI does not do today: the AI it needs, the servers it runs on, its size limits, what
  is not finished and the certificates it does not have.
---

This page says what Olivares AI does not do.
The current release is **<!-- release -->1.0.7<!-- /release -->**.

## The AI

- **Olivares AI has no AI model of its own.** You bring an account or a key for each tool, or you run
  a local model.
- **Claude, Gemini, GPT and Grok run at their vendors.** What you ask them leaves your server. Only a
  model that you run yourself, for example with Ollama or vLLM, keeps everything on your machines and
  works without internet access.
- **Each person uses their own account or key.** To let several people use one key, add it as the
  organization's key with Olivares AI Engineer.
- **Grok Build, Cursor CLI, GitHub Copilot and Muse Code do not use the keys you save.** They work with
  their own sign-in. [Supported tools](/reference/supported-tools/) shows what each tool can do.
- **Olivares AI does not train or fine-tune models.**

## The server

- **Sessions need Linux.** On Windows, use WSL 2 or Docker Desktop. On macOS, use Docker Desktop: a
  server that runs directly on macOS starts no session and answers HTTP 502.
- **A session that Linux cannot confine does not start.** `olivares doctor` says what the server needs.
- **Olivares AI is not a firewall.** Your router, your firewall and your DNS decide what a session
  reaches on your network.
- **One installation is one server.** A standby server, remote collectors and Kubernetes are in
  Olivares AI Business.
- **There is no hosted version.** You run the server.
- **The server does not update itself.** The package manager of your system can
  [update it for you](/how-to/install-from-packages/#automatic-updates).
- **An older release does not open a database that a newer release changed.** Make a
  [backup](/how-to/backup-and-restore/) before each update.

## Sizes

| What | Limit |
|---|---|
| People | None, in any edition |
| Sessions at the same time | None by default. `OLIVARES_SESSION_MAX_PER_USER` sets one for each person |
| Memory of one session | Half of the server's memory by default, where the server can enforce it. `OLIVARES_SESSION_MEMORY_MAX` changes it |
| Image in a message | 3.75 MiB each, up to 100 in one message |
| Document in a message | 64 MiB |
| File that you open in the console or upload to a folder | 5 MiB by default. `olivares agent workspace add --max-read` sets another limit for a folder |

## Not finished

- **Most module routes of the API are beta.** The {{core-paths}} paths of the
  [stable API](/reference/api/) do not break within 1.x. The [beta routes](/reference/api-beta/) can
  change in any release.
- **The client libraries are not in npm, PyPI or Maven Central.**
  [Take them from the repository](/how-to/use-the-client-sdks/).
- **The access map (Olivares AI Engineer) does not guess.** Some stores, such as Redis, SQLite and D1,
  do not record who read or wrote: there the map says `unknown`. When several agents share one
  account, it says `approximate`.
- **Deploy (Olivares AI Business) changes nothing until you connect an executor.** Before that, it
  plans each change and asks for approval.
- **Splunk (Olivares AI Business) receives the record through HEC or a Universal Forwarder.** There is
  no native Splunk-to-Splunk output.

## Certificates and support

- **There is no SOC 2 report, no ISO 27001 certificate and no penetration test by a third party.**
  [Trust and procurement](/explanation/security/trust-and-procurement/) says what you can check
  yourself.
- **Olivares AI Community has no support desk.** Ask in
  [GitHub Discussions](https://github.com/olivaresai/olivares/discussions). Olivares AI Business
  includes support by e-mail.

If a command does not do what this documentation says,
[open an issue](https://github.com/olivaresai/olivares/issues). For a security problem, write to
**security@olivares.ai**.
