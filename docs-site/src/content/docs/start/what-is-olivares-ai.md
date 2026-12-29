---
title: What is Olivares AI?
description: >-
  Olivares AI is one AI server for several people: the official AI tools and local models on
  a Linux machine you own, used from the browser. What each edition holds.
---

Olivares AI is one AI server for several people: a family, a small team or a company.
Install it once on a Linux machine, and each person works with Claude Code, Antigravity,
OpenCode, Codex or a local model from the browser. The server and its web console are one program.

It sends no telemetry. You choose the model providers, and whether it sends logs,
webhooks or text for embeddings to another service.

<img class="light:sl-hidden" src="/overview/01-hero-now-dark.webp" alt="Overview: what waits for your answer, what is running, and your accounts.">
<img class="dark:sl-hidden" src="/overview/01-hero-now-light.webp" alt="Overview: what waits for your answer, what is running, and your accounts.">

## The three editions

There is no limit on the number of people in any edition. A license is active
on one server at a time.

- **Olivares AI Community** is free (AGPL-3.0). It runs the official AI tools on
  your own server and lets you work with them from the browser: sessions, chat,
  your own providers, a terminal, files, changes and Git. Sessions are confined
  by the operating system, and the signed record can be verified with
  `olivares audit verify`.
- **Olivares AI Engineer** adds what an advanced person or a small team manages:
  the cockpit of many sessions, the access map, rules, skills, knowledge, MCP
  servers, usage and limits, folders granted to people, shared providers and the secrets your
  agents use.
- **Olivares AI Business** adds what a company needs: each person signs in with
  the organization's identity and finds what IT assigned to them or to their
  department, with oversight of other people, export and retention of the
  record, compliance and the fleet. Its four families are switches an
  administrator turns on.

A license on the server turns on Engineer or Business
([install a license](/how-to/install-a-license/)). Which capability belongs to
which edition is written in one place, `docs/editions.md` in the repository.
Each page of this site that describes a paid capability names its edition.

The cockpit of Olivares AI Engineer shows several sessions at the same time:

<img class="light:sl-hidden" src="/overview/02-cockpit-dark.webp" alt="The cockpit: several sessions side by side, each with its tool, its state and its cost.">
<img class="dark:sl-hidden" src="/overview/02-cockpit-light.webp" alt="The cockpit: several sessions side by side, each with its tool, its state and its cost.">

Its **Conversations** view shows up to four conversations side by side, and one message box writes to the session you select:

<img class="light:sl-hidden" src="/overview/13-cockpit-parallel-dark.webp" alt="Cockpit (Olivares AI Engineer): several sessions side by side, each with its own conversation.">
<img class="dark:sl-hidden" src="/overview/13-cockpit-parallel-light.webp" alt="Cockpit (Olivares AI Engineer): several sessions side by side, each with its own conversation.">

The executive overview of Olivares AI Business shows cost, use, risk and compliance on one page:

<img class="light:sl-hidden" src="/overview/12-executive-overview-dark.webp" alt="The executive overview of Olivares AI Business: cost, use, risk and compliance on one page.">
<img class="dark:sl-hidden" src="/overview/12-executive-overview-light.webp" alt="The executive overview of Olivares AI Business: cost, use, risk and compliance on one page.">

## The access map (Olivares AI Engineer)

The access map is part of Olivares AI Engineer and Olivares AI Business.
It is one capability among several, not the whole product.

<img class="light:sl-hidden" src="/overview/08-access-map-dark.webp" alt="The access map of one folder: the people, their sessions, and what each session reads or writes.">
<img class="dark:sl-hidden" src="/overview/08-access-map-light.webp" alt="The access map of one folder: the people, their sessions, and what each session reads or writes.">

The R/RW access map links each observed origin (agent, non-human identity or
session) to a resource. An edge is read, write, read-write or unknown and carries:

- **where the signal came from** (`SignalSource`): OpenTelemetry from a
  cooperative agent, a Postgres pgAudit READ/WRITE classification, an AWS
  CloudTrail record, a kernel-level eBPF/Tetragon backstop, an MCP annotation
  (treated as **untrusted** and corroborated, never trusted alone), a declared
  policy grant, or an agent-to-agent (A2A) signal; and
- **how much to trust the attribution** (`Confidence`): `attributed` when it is
  firmly tied to a per-agent identity, `approximate` when it is inferred (a shared
  service account, or a lossy store).

At its center is the diff: **Permitted vs Observed**. Permitted edges come
from declared grants; observed edges come from real telemetry and audit. Comparing
them surfaces *unexpected accesses* (an agent reading a table it was never granted),
*unused grants* (a permission no agent ever exercised), and *reconciliation-pending*
edges (an access the system cannot yet firmly attribute).

The product states its **fidelity**. Coverage is **tiered**: clean on stores
with native audit (SQL, object storage, warehouses), lossy on some stores
(document/vector), and impossible to reconstruct passively on others (e.g. Redis,
SQLite, D1). Where the read/write nature cannot be determined, the mode is
`unknown`: the product never invents a classification.

## What the modules cover

The 33 modules cover inventory, sessions, resource access, orchestration (in
development), MCP and skills, identity, deployment, knowledge, security, models
and providers, costs, evals, sandboxing, red-teaming, compliance, catalogs,
output integrations, voice and health. The API belongs to the
engine in every edition. Manage-as-code and executive dashboards are part of
Olivares AI Business, and several organizations in one deployment are part of
Olivares AI Enterprise, a contract. There are 135
integrations; that count does not establish the readiness of each one. Some
capabilities are partial, planned or require configuration.

Olivares AI Community covers sessions and chat, providers, files, changes, Git, local users,
backup and update, and the signed record. Local traces and metrics, webhooks and
alerting are part of Olivares AI Engineer. SIEM and ITSM push, posture export,
reporting and compliance are part of Olivares AI Business.

See the [modules catalog](/reference/modules/overview/) for the full list, and the
[architecture overview](/explanation/architecture/overview/) for how the engine and
modules fit together.

## How it observes: read-first, minimal-data

The access map observes logs, OpenTelemetry and eBPF out of band. A failure of
an observation collector creates a gap in visibility; it does not gate agent
traffic. The access graph stores relations (origin → resource, read/write,
source, confidence, timestamp) never payloads, SQL bodies, secrets or PII.

Enforcement points are inline and deny closed. Managed Claude Code sessions
install tool-call hooks that call the engine's policy enforcement point (PEP).
The engine mounts this hook PEP by default. If it is unreachable during an engine
outage or restart, every governed tool call is denied. Plan engine availability
accordingly. The inline inference proxy, MCP tools/call gate and A2A delegation
gate enforce the traffic routed through them; model calls do not pass through
the inference proxy by default.

The vendor is outside the observation data path. `olivares upgrade` and
commercial downloads reach the vendor when requested. Use `olivares upgrade --endpoint`
for your own mirror or carry an update bundle into an air-gapped environment.

## Where to go next

- **Try it:** the [first-hour tutorial](/tutorials/zero-to-graph/) boots the
  single binary, creates the first administrator and runs a session on a folder.
  Its last section reaches the Permitted-vs-Observed graph, which needs
  Olivares AI Engineer.
- **Understand it:** the [architecture overview](/explanation/architecture/overview/)
  and the [security & threat model](/explanation/security/threat-model/).
- **Operate it:** [self-hosting](/how-to/self-hosting/) and
  [air-gapped installation](/how-to/air-gap-install/).

:::note[Status]
Several capabilities remain design-stage or planned.
Check [Limits](/start/honesty-and-limits/) for their status.
:::
