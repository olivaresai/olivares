---
title: Glossary
description: >-
  The words that Olivares AI uses in the console, on the command line and in this documentation,
  each explained in one or two sentences.
---

These are the words of the console, the command line and this documentation. The first list has the
words of everyday work. The second list has the words of the access map and of the connectors.

## Everyday work

### Session

One conversation with one AI tool in one workspace. It keeps running on the server when you close
the browser. See [Sessions](/reference/modules/ii-sessions/).

### Workspace

A folder on the server where sessions work. You register it once in **Workspaces**, and then you
choose it for each session.

### AI tool

An official program that does the work in a session, such as Claude Code, Antigravity or OpenCode.
See [Supported tools](/reference/supported-tools/).

### Agent

The AI that acts in a session: it reads files, runs commands and makes changes.

### Provider

Who runs the AI model: a company, such as Anthropic, Google or OpenAI, or a program on your own
machine, such as Ollama.

### Provider profile

One AI tool with its own settings and its own sign-in on the server. With two profiles, the same
tool can work with two accounts.

### Permission

What a session can do without asking you, from **Read only** to **Full**. See [Session
permissions](/reference/permission-modes/).

### Approval

Your answer when an agent asks before it acts: approve once, allow for this session, or deny. See
[Approvals](/how-to/cookbook/hitl-approvals/).

### Kill switch

It stops agents immediately: all of them, one agent, or those of a person, a group, a provider or a
server. See [Kill switch](/how-to/cookbook/kill-switch-drill/).

### Signed record (ledger)

The signed list of what happened on the server: who did what, and when. The console calls it
**Ledger**. `olivares audit verify` shows if someone changed it.

### Role

What a person can do on the server. A **Viewer** reads. A **Member** (Olivares AI Business) works
only in the folders that they are given, with sessions and the file browser. A **Developer** reads
and writes in the whole organization. An **Admin** also manages people and settings. An **Owner**
has every permission.

### Organization

The people, workspaces, keys and record that belong together. The API calls it `tenant`. Several
organizations on one server are part of Olivares AI Enterprise.

### Passkey

A sign-in with your fingerprint, your face or the PIN of your device, without a password.

### Setup token

The code that creates the first administrator. The server shows it when it starts for the first
time. It starts with `olst_` and works once.

### API key

A secret that a script uses in place of a password. It starts with `olvk_`, and you can revoke it at
any time. See [API
keys](/how-to/manage-service-account-api-keys-scopes-and-zero-downtime-rotation/).

### Worktree

A second working copy of a Git repository, on its own branch. Two sessions in two worktrees do not
change the same files.

### Module

A part of the server that an administrator turns on or off in **Settings > Modules**. See
[Modules](/reference/modules/).

### Edition

What your server includes: Olivares AI Community, Engineer, Business or Enterprise. See [Open core
and licensing](/explanation/open-core-and-licensing/).

### Backup bundle

One encrypted file with the data and the keys of the server. Nobody can open it without its recovery
key, so keep that key in another place. See [Back up and restore](/how-to/backup-and-restore/).

## The access map and the connectors

### Access map

It shows which agent reads or writes which resource, such as a file, a database or a service. Part
of Olivares AI Engineer.

### Attribution

How surely the access map knows which agent acted. **Exact**: the agent has its own identity.
**Approximate**: the account is shared. **Unknown**: the resource does not record who used it.

### Drift

The difference between what agents may do and what they did: an unexpected access, an access that is
allowed but never used, or one that the server cannot decide yet.

### Identity

A person, or a program with its own credential, such as a service account. The second kind is also
called a non-human identity (NHI).

### Estate

Everything that the server knows: agents, identities, models, resources and how they depend on each
other. The console shows it in **Resources**.

### Finding

Something that the server noticed and that a person should look at, such as a secret in a command.

### Connector

A program that connects the server to another system. A source reads from it, for example the audit
log of a database. A destination (`sink`) sends to it, for example a message to Slack.

### Coverage

How much of the real reads and writes a source can see. **Clean**: all. **Lossy**: part. **Opaque**:
none. **Mixed**: several sources, and each one sees a different part.

### Collector

A program, `olivares collector`, that runs next to the systems you observe and sends what it sees to
the server. It opens no port. Part of Olivares AI Business.

### MCP server

A program that gives agents more tools through the Model Context Protocol. What it says about its
own tools, such as `readOnlyHint`, is a hint and not a proof.

### Emergency access (break-glass)

A permission that a person gets for a short time and with a reason. It cannot start agents again
after a kill switch. Part of Olivares AI Business.
