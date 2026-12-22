---
title: Modules catalog overview
description: >-
  The 37 selectable modules of Olivares AI (plus 3 non-selectable module descriptors
  across editions), organized by the nine capability areas with each module's maturity.
  Olivares AI integrates, manages and secures AI in the enterprise, one ground truth:
  Claude Code, Antigravity, Codex and Grok Build alongside; this is the per-module
  reference.
---

Olivares AI integrates, manages and secures AI in the enterprise, one ground truth:
Claude Code, Antigravity, Codex and Grok Build alongside. It is a **modular platform** (one engine, one
console, and **37 selectable modules** in the catalog across `core/modulespec/modules.json`,
9 Community, 18 Engineer, and 13 Business when including 3 non-selectable module descriptors) that observes where
agents run, governs what they are allowed to do, and (on a growing subset) acts
on your real infrastructure. Every module (a) consumes normalized events/data
from the core, (b) declares its entities in the shared data model, and (c)
exposes its own API endpoints and UI views, without touching the core or other
modules.

These 37 selectable modules are implemented by **33 module packages** (36 packages
in all including the 3 non-selectable descriptors `session-cockpit`, `aiterms`, and
`agentroles`); the governance package provides four separately selectable modules. They are organized by the **nine capability areas** below. Read each
module's status as **two halves**: *Govern/Observe* (catalog, observe, gate,
report) is built and wired today; *Actuate* (acting on real infrastructure,
deploy, dispatch, send, enforce, run) falls into states, **live** in the
default binary for a subset, **on-demand** for several (the backend is built and
wired to an injection point but stays deny-closed or degraded until an operator
provisions it via env config), **PARTIAL** where the surface is gated/opt-in,
and a declared **deny-closed seam** for the rest. In particular **deploy** plans
and governs deployments but does **not** apply them to live infrastructure until
an executor is provisioned: `apply`/`retire` return a clear `503`. Deploy is an Olivares AI Business feature; Olivares AI Community answers `501` on every deploy route. Depth varies
by module, and parts of the product are design-stage where noted (see
[Limits](/start/honesty-and-limits/)).

The **access map** (`iii-access-map`) (the read/read-write graph of what each
agent can and does touch, with least-privilege drift = `Permitted ≠ Observed`)
is **one of the most useful capabilities among the 37**, not the whole product.
The breadth is the point: nine areas, one engine, one console.

## The 37 selectable modules, by capability area

This catalog spans all editions. Olivares AI Community rows link to their module pages;
paid rows name Olivares AI Engineer or Olivares AI Business. The **Actuate**
column is the state of the acting half; `-` means the module
governs/observes by nature and has no actuation surface.

### Observe

| Module | Actuate | Purpose |
|---|---|---|
| [Documents](/reference/modules/documents/) | local | Local MarkItDown conversion to Markdown; originals retained, no network. |
| [Scanned documents (OCR)](/reference/modules/ocr/) | on-demand | Optional Unlimited-OCR 2 backend; local endpoint, off by default. |
| Inventory & discovery (Olivares AI Engineer) | - | Discover and catalog the agents, sessions, MCP servers, tools, models and identities that connectors observed. |
| [Live operation & sessions](/reference/modules/ii-sessions/) | - | Real-time state of each agent and session; also hosts the governed Claude Code session runtime. |
| Access & resource map (R/RW) (Olivares AI Engineer) | - | What each agent accesses, and whether it reads or writes; least-privilege drift = `Permitted ≠ Observed`. |
| Orchestration & A2A (Olivares AI Business) | on-demand | Observe-and-govern the live delegation/communication graph; dispatch is wired on-demand, deny-closed until provisioned. |
| MCP, skills & capabilities (Olivares AI Engineer) | - | Govern agents' tools and capabilities, visually. |
| Health, SLA & uptime (Olivares AI Engineer) | - | Reliability of the estate's agents and MCP servers; checks, incidents, dependency map. |
| Observability read-model (Olivares AI Engineer) | - | The engine's read-model of itself: pinned interop standards, W3C-correlated ledger/trace view, supply-chain attestation. |
| Claude Code adoption (Olivares AI Business) | - | Read-model of Claude Code adoption/productivity: sessions, lines of code, commits, PRs, tool accept-reject, per-model tokens, by team/developer/day; per-team default, per-developer drill-down opt-in. Claude-API-only boundary; never carries cost. |
| [Live-ingest](/reference/modules/live-ingest/) | PARTIAL | In-process producer of detective events a connector can't emit; env-gated, deny-closed, minimal-data. |

### Govern & enforce

| Module | Actuate | Purpose |
|---|---|---|
| [Identity, permissions & governance](/reference/modules/vi-governance/) | - | Who and what can do what, granular: Cedar RBAC + deny-overlay + scoped grants, roster reconciliation, scoped admin/custom roles, break-glass, kill-switch. |
| [Identity (`identity`)](/reference/modules/identity/) | - | Read-only workload identity federation, SSO, external-key and residency posture. |
| Source & credential scoping (Olivares AI Engineer) | - | Bind sources to a workspace/agent-group; deny-closed scoped resolver + scoped credentials at resolution time. |
| Deployment & integration (Olivares AI Business) | Olivares AI Business, on-demand (503) | Olivares AI Business feature: Olivares AI Community answers `501`. Plan and govern deployments to real infrastructure; the executor is on-demand: live `apply`/`retire` return `503` until provisioned. |
| [Governed Git publication](/reference/modules/gitpublish/) | on-demand | Push commits, open pull requests and merge through approved Git-host bindings, with current caller authority and retained intent outcomes. |

> **Identity** is a separately selectable module for the read-only identity
> posture console. It shares the governance package and requires
> [governance](/reference/modules/vi-governance/), which owns the authorization
> model and identity lifecycle. A shared package does not mean a shared module switch.

### Claude & agent ecosystem

| Module | Actuate | Purpose |
|---|---|---|
| Claude Code managed policy (`claude-policy`) (Olivares AI Engineer) | - | Validate and preview managed policy; Olivares AI Business publishes it fleet-wide and inspects distribution and observed drift. |
| [Claude agent confirmations (`claude-agents`)](/reference/modules/claude-agents/) | - | Read managed-agent thread events and approve or reject a pending tool confirmation. |
| Skills catalog & assignments (Olivares AI Engineer) | - | Immutable skills catalog and pinned assignments: digest-validated skill packs installed under `/v1/m/skills/packs`, pinned per target, never edited in place. |
| Model & provider management (Olivares AI Engineer) | on-demand (503) | Govern across the whole model/provider stack: model-access, per-surface context-window, model-group gate; model *execution* is on-demand, `503` until an inference credential is provisioned. |
| Inline inference proxy (Olivares AI Engineer) | PARTIAL | Per-tenant inference-egress config + DLP for the inline `/v1/messages` PEP proxy; module config is live, the listener is opt-in, loopback-default, fail-CLOSED. |
| Internal catalog & marketplace (Olivares AI Business) | - | Curated marketplace of approved/signed agents, MCP servers and skills. |
| Voice & realtime agents (Olivares AI Engineer) | on-demand | Observe-and-govern conversational/realtime agents (default-DENY, two-phase HITL); never opens a media stream; dispatch on-demand. |

### Security & data protection

| Module | Actuate | Purpose |
|---|---|---|
| Security, guardrails & audit (Olivares AI Engineer) | live | Guardrails (PII/injection/jailbreak), anomalies, incident timelines; BYOK/DLP/RTBF/retention/WORM/residency live in this plane. |
| Privileged-session recording (Olivares AI Business) | live | PAM-aligned recording of privileged sessions: hash-chained frames, redact-on-write, ledger-anchored. |
| Data, knowledge & context (Olivares AI Engineer) | on-demand | Governed data plane: KBs + RAG, governed retrieval, lineage, prompt registry, agent memory; model-backed semantic embeddings are on-demand. |

### Compliance & evidence

| Module | Actuate | Purpose |
|---|---|---|
| Compliance & regulatory (Olivares AI Business) | - | 26 framework catalogs + sealed, ledger-derived evidence with live chain-verify. |
| SIEM/ITSM forwarder (Olivares AI Business) | live | Ships the sealed ledger + findings to SIEM towers (OCSF 1.8/CEF/LEEF/syslog/OTLP), leader-gated cursor walk, at-least-once. |
| Posture export (Olivares AI Business) | PARTIAL | Read-only posture/inventory pull for external governance tools (neutral JSON); does **not** claim a verified downstream push. |
| Reporting (Olivares AI Business) | - | Professional PDF/HTML report generation from the platform's compliance, audit and FinOps data: five built-in report types; an auditor downloads a document instead of copy-pasting JSON. |

### FinOps

| Module | Actuate | Purpose |
|---|---|---|
| Cost & AI FinOps (Olivares AI Business) | live | Acting budgets that deny/throttle at the cap, cost-per-outcome, cancellation-risk; budget firm to identity. |

### Evals & safety

| Module | Actuate | Purpose |
|---|---|---|
| Quality, evals & testing (Olivares AI Engineer) | - | Calibrated LLM-judge + a blocking CI regression gate; offline judge → SKIPPED, never a silent pass. |
| Agent sandbox (Olivares AI Engineer) | on-demand | Safe environment to test agents before production; real OS isolation (gVisor/Firecracker) is on-demand. |
| Red-teaming & adversarial testing (Olivares AI Business) | on-demand | Consent-gated adversarial battery; DEGRADED, never a false pass, until a sandbox runtime is provisioned. |

### Platform & integrations

| Module | Actuate | Purpose |
|---|---|---|
| Output integrations & notifications (Olivares AI Engineer) | live | Notification router to the systems the company already runs; dispatch is wired live, destinations operator-provisioned. |
| Eventing (Olivares AI Engineer) | live | External subscription surface over the bus: typed subscriptions, durable at-least-once delivery, retry/backoff, DLQ, cursor replay. |
| [Saved console views](/reference/modules/consoleviews/) | - | Named, shareable snapshots of console view state (filters, ranges), stored server-side per tenant: save an investigation, share it with the team. Accepts a size-capped (4096-byte) JSON object intended for view parameters: do not store sensitive data or query results in it. Create/update are owner-only; tenant admins/owners and superadmins can delete for cleanup; every mutation is audited. |

**Actuate** column: `live` = actuation is wired and live in the default binary,
no provisioning required (e.g. FinOps budget enforcement denies at the cap, the
notification router dispatches); `on-demand` / `on-demand (503)` = the backend is
built and wired to an injection point but stays **deny-closed or degraded until
an operator provisions it** via env config (deploy, an Olivares AI Business feature, answers `501` in Olivares AI Community and `503` until an
executor exists; orchestration/voice dispatch is deny-closed until configured;
red-team runs DEGRADED until a sandbox runtime is provisioned; model execution
and semantic embeddings return `503` until a credential is provisioned);
`PARTIAL` = the surface exists but is gated/opt-in or does not claim a verified
downstream (the inference-proxy listener is opt-in and loopback-default;
live-ingest is env-gated; posture-export is a neutral read-only projection); `-`
= the module governs/observes by nature and has no actuation surface. This split
is the contract: the product **observes and governs broadly today, and
actuates on a growing, mostly provision-gated subset**: see
[Limits](/start/honesty-and-limits/). The selectable catalog comes from
`core/modulespec/modules.json`, the same source used by `olivares modules ls`
and the console’s **Settings > Modules** list. `npm run test:modules` checks
each selectable namespace for a linked reference page and verifies the count.

## Edition availability seam (not counted among the 37 selectable modules)

The catalog above covers the **37 selectable modules** in the shared module
spec (`core/modulespec/modules.json`). Alongside those 37, the spec defines
3 non-selectable module descriptors (`session-cockpit` in Olivares AI Engineer,
plus `aiterms` and `agentroles` in Olivares AI Business), spanning all editions
(9 Community, 18 Engineer, and 13 Business).
Olivares AI Community registers the availability descriptor under the
`session-cockpit` API namespace; it is not one of the 37 selectable modules.

- Session cockpit (availability), Olivares AI Engineer. The cockpit read, a
  person's own sessions in work with their counts, is
  `GET /v1/m/sessions/cockpit`. An Olivares AI Community server refuses that route and every
  route of the `session-cockpit` namespace with `403 edition_required` naming
  Olivares AI Engineer. The open build registers no handler under the `session-cockpit` namespace, so the
  cockpit is the route above. Each session stays readable in every edition
  through [Live operation & sessions](/reference/modules/ii-sessions/) and
  [Run Claude Code with Olivares AI](/how-to/run-claude-code-with-olivares/).

## Platform & core capabilities (not counted among the 37 selectable modules)

These are real, shipped capabilities, but they are **engine/core/web capabilities**,
not separately selectable modules, so they are not counted in the 37:

- [Own API + manage-as-code](/reference/modules/xix-api-manage-as-code/):
  **Engine/core capability.** The engine's own versioned REST/gRPC API, in every
  edition, plus the Terraform provider (Olivares AI Business); manage the
  server itself by API and IaC.
- [Multi-tenancy & org management](/reference/modules/xx-multi-tenancy/):
  **Engine/core capability.** Org hierarchy and delegated admin, with Postgres
  row-level-security tenant isolation. Several organizations in one deployment
  are part of Olivares AI Enterprise, a contract.
- Executive dashboards (Olivares AI Business): **Web capability.**
  Leadership console views alongside the technical UI. (Its report-generation
  backend is the reporting (Olivares AI Business) module, which IS
  counted among the 37.)
- Model operations (own models) (Olivares AI Engineer):
  **Capability of the models module** (counted through module X's row, not a
  separate row): the governed registry of owned models, signed-model admission,
  dataset/fine-tune-job lineage records, local-inference deployment governance
  and AIBOM/model-card evidence.

**Planned:** own-model fine-tuning and local-inference **execution**
(xxiii-fine-tuning (Olivares AI Engineer)): the platform
governs and records that work today (see model operations above) but does not
run training or serve inference itself; the executing half is documented
**planned** work, **not shipped** and not one of the 37.

## How modules show up in the API and the bus

- **REST.** The [API reference](/reference/api/) renders the stable core REST
  surface from the product's OpenAPI 3.1 contract, with the module operations that are
  stable (session runs, workspaces, providers, tool installs, approvals and
  publishing). The other module routes
  (`/v1/m/<ns>/…`) are published separately as a **beta** document: the
  [module-route reference](/reference/api-beta/); their field-level contracts live
  in the product's typed interfaces.
- **Events.** Modules react to the event bus (Olivares AI Engineer): the access
  map consumes `edge.observed`, FinOps consumes `cost.sampled`, and security
  consumes `finding.reported` and `guardrail.observed`.

## Layers

The 37 selectable modules build on layers over the engine, alongside the engine/core and
web capabilities above:

- **Engine (layer 0)**: the own-API/manage-as-code and multi-tenancy
  capabilities (core, not counted in the 37).
- **Core (layer 1)**: inventory, sessions, access-map, models, health,
  observability.
- **Management (layer 2)**: capabilities, governance, identity, claude-policy, claude-agents,
  skills, sourcescope, deploy, gitpublish, knowledge.
- **Intelligence (layer 3)**: orchestration, security, recording, inference
  proxy, finops, evals, compliance, reporting, siemforward, posture-export, catalog, notify,
  eventing, voice, sandbox, redteam, live-ingest, consoleviews.
- **Web (layer 4)**: the UI and the executive-dashboards capability.

See the [architecture overview](/explanation/architecture/overview/) for how the
engine and these layers compose.
