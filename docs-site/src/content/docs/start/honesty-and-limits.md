---
title: Limits
description: >-
  What Olivares AI does today, what is design-stage or post-v1, and what the
  product deliberately does not do. No fabricated capabilities.
---

:::note[Olivares AI Business]
Audit export (`GET /v1/audit/export`, `olivares audit export`), tree proofs (`olivares audit tree verify`, `olivares audit tree prove`), directory archives and external archive verification require Olivares AI Business. Every edition keeps the signed ledger, its reads, `olivares dr backup` and the check of your own record (`olivares audit verify`, `GET /v1/audit/verify`); the Olivares AI Business routes and commands return HTTP 501 or exit 9 in the other editions. Audit forwarding and DDIL transfers carrying audit segments also require Olivares AI Business.
:::

Olivares AI governs AI tools that run on your hosts. If it overstates what it covers, it
gives a false sense of safety, which is worse than no tool at all. So this page is
the explicit contract about **what runs today, what is planned, and what is out of
scope on purpose.** The rest of the documentation holds to it: commands in tutorials
and how-to guides are meant to be run as written, and where the product does not yet
cover something, the page says so rather than implying it does.

**NATS event delivery:** The Core NATS bridge and NATS JetStream require Olivares AI Business Identity & Scale. Olivares AI Community uses in-process delivery.

## What runs today

- **The single binary builds, boots and runs a first session.** The
  `olivares` binary compiles to one static artifact with the web UI embedded.
  The [first-hour tutorial](/tutorials/zero-to-graph/) takes a fresh install to the
  first administrator, a session on a folder and a verified signed record. Its last
  section reaches the access map, which needs Olivares AI Engineer.
- **First-run setup is credential-free.** A fresh install has **no default
  credentials**; the engine prints a one-time, single-use setup token on first boot.
- **Official Claude Code, Antigravity, Codex, Grok Build, OpenCode, Cursor CLI, and curated ACP Registry CLIs can run as provider sessions.**
  The engine registers these drivers at boot. At launch, it uses the newest
  verified managed install, then the CLI on the engine's `PATH`.
  `OLIVARES_SESSION_RUNTIME_CLAUDE_BIN`, `OLIVARES_SESSION_RUNTIME_ANTIGRAVITY_BIN`,
  `OLIVARES_SESSION_RUNTIME_CODEX_BIN`, `OLIVARES_SESSION_RUNTIME_GROK_BIN` and
  `OLIVARES_SESSION_RUNTIME_OPENCODE_BIN` override executable resolution.
  If no executable resolves, launch is refused. Launches go through a
  [provider profile](/how-to/operate-provider-sessions/).
  Grok Build runs only on its own sign-in (a device code at `accounts.x.ai`,
  relayed under **AI tools**), never on a key from Providers.
- **The REST API and audit ledger are real.** The [API reference](/reference/api/)
  is rendered from the product's own OpenAPI 3.1 contract. The audit ledger is
  append-only and hash-chained with Ed25519-signed checkpoints, and can be exported
  in several SIEM formats.
- **Releases are signed and verifiable.** Signatures, SLSA provenance, SBOM and OpenVEX can all be
  [verified](/how-to/verify-a-release/). Keyless verification checks Sigstore trusted-root
  material online, while air-gapped bundles support offline verification for offline updates. The current release is **<!-- release -->1.0.0<!-- /release -->**.

## Open core: what is open vs commercial

The product is **open core**: the default (AGPL) binary is Olivares AI Community, and an
**additive** commercial line (Olivares AI Engineer and Olivares AI Business;
private code that is not in the public repository) holds the capabilities of the paid
editions. Two
boundaries matter for day-to-day use, and the open build answers for them
rather than faking them:

- **SSO is Olivares AI Business.** Configuring sign-in with an organization identity provider (**OIDC** (Authorization Code
  + PKCE) or **SAML 2.0** (signed responses, anti-replay)) is Olivares AI Business (Identity & Scale); below Olivares AI Business the
  configuration routes answer an edition refusal (`403 edition_required`) that names Olivares AI Business. The Community build signs no one in through SSO: a login answers `501 sso_not_configured`, even when a provider was stored earlier. A stored identity provider stays readable, and an administrator can remove it.
  **More than one active IdP** (per-tenant / by-domain), **SSO enforcement** (require-SSO / block password login)
  and the inbound **SCIM** server are Olivares AI Business too; activating a second active IdP returns
  `multi_idp_requires_enterprise`: an explicit product limit, never a fake 501.
- **There is no user cap: accounts are unlimited in every edition.** Olivares AI Community,
  Olivares AI Engineer and Olivares AI Business self-hosted all admit an unlimited number of
  user accounts, whatever the license state: valid, expired, or none at all. The cap of
  three active accounts that shipped before 2026-07-27 was removed outright (the seat
  seam is still in the code, as a compatibility no-op that refuses nothing), and a
  license lapse never caps, disables or deletes an account. The commercial model is a
  term-based entitlement to the modules, never a per-seat charge.
- **What Community holds.** Sessions and chat, your own providers, a terminal, files, changes
  and Git, the built-in roles and deny rules, the sealed audit ledger with
  `olivares audit verify` and the deny-closed MCP checks run in the open binary. The
  inventory and the R/RW access map are Olivares AI Engineer: the open build answers
  `403 edition_required` naming Engineer. FinOps budgets and spend analysis, compliance frameworks and reports, SIEM push,
  active-passive HA leader routing and the edge collector are Olivares AI Business. The open build refuses
  them and names Olivares AI Business: an API route answers `501`, a CLI command exits with code 9, and a
  server started with an HA leader-routing switch set refuses to start. The edition is the build
  you run, not a license check in the open binary.
  The commercial capabilities are new code that was never in
  the open product, not features removed from it; which capability is in which edition
  is written once, in
  `docs/editions.md` in the repository.
  License validation in the open binary is **attestation-only**: it never enables, disables
  or blocks anything, except that installing an update bundle that does not state the
  community edition needs a live license (see
  [Open core & licensing](/explanation/open-core-and-licensing/)).

## What is design-stage

The product design documents are explicit that much of
the platform is at the design stage in parts even where the engine already runs.
Treat module-level depth as **work in progress** unless a page states otherwise.

- **Coverage of the R/RW map is tiered, by design.** Fidelity depends on what the
  source can prove. It is **clean** on stores with native audit (SQL via pgAudit,
  object storage via CloudTrail, warehouses/lakes), **lossy** on some stores
  (document/vector), and **impossible to reconstruct passively** on others (e.g.
  Redis, SQLite, D1), where read vs write cannot be determined, the edge is marked
  `unknown`. Attribution is **firm** when a source carries per-agent identity and
  collapses to **`approximate`** when a shared service account hides it. The product
  shows these; it does not fabricate certainty.
- **The canonical R/RW sources are wired in the stock `serve`.** The composition
  root registers the host-level observers (`pgaudit`, `s3cloudtrail`, `ebpf`,
  `runtime` and the `mcp` introspection source) alongside the warehouse/lake
  observers (snowflake/databricks/bigquery/mssql/mongo/redshift/gcs/
  azure-blob/iceberg/openlineage/delta-sharing), all configurable through
  `OLIVARES_SOURCES_CONFIG` (the
  [connectors reference](/reference/connectors/) shows the configuration of each kind). The knowledge **document sources**
  (gdrive/notion/s3content) are deliberately *not* runtime
  sources: they are loaded on demand by knowledge ingest requests. The
  [connectors reference](/reference/connectors/) marks each kind.
- **The default is a single binary; the distributed event bus exists and states
  its semantics.** The default runs as one binary with an **in-process** event
  bus. The **remote collector→core data path is built and shipped**: edge collectors
  run source connectors locally and push observations to a central core over
  verified-client-cert mutual TLS, with no inbound listener (the `collector` mode,
  an Olivares AI Business feature).
  The **distributed event bus** shipped with the scale-out work: a hybrid
  that keeps the in-process fan-out for local delivery (blocking backpressure, no
  local loss) and bridges events across nodes over **NATS**, enabled by
  `OLIVARES_BUS_CONFIG` (a misconfigured bus config **fails the boot** rather than
  silently partitioning the bus). Cross-node delivery is documented as
  **at-most-once**: bridge disconnects and drops are counted in dedicated metrics,
  never silent ([monitoring](/how-to/monitor-with-prometheus/)).
- **Governed *actuation* has three states: live, on-demand, and seam.** The
  product observes and governs broadly today. A small set of actuations is **live in
  the default binary** with no provisioning: FinOps budget enforcement (an enforcing
  budget at its cap denies the spend), the notification dispatch transport (it routes
  once a destination is configured), the security detective findings/guardrails, and
  the in-process synthetic sandbox runner (isolated by construction). Creating budgets is
  Olivares AI Business; notification routing, the security findings and the sandbox are
  Olivares AI Engineer. Several more are
  **wired on-demand**: the backend is built and wired, but stays **deny-closed or
  degraded until an operator provisions it** via env config: module VII (deploy)
  `apply`/`retire` (Olivares AI Business only: `501` in Olivares AI Community, otherwise a `503` until an executor is provisioned), module IV orchestration
  *fire* and module XVI voice dispatch (both deny-closed until a dispatcher is
  configured), the OS-isolated sandbox/red-team runtime (synthetic / DEGRADED until
  provisioned), model-backed **semantic** retrieval (lexical and public-only by
  default), and model *execution* in module X (`503` until an inference credential is
  provisioned). What stays a **declared, deny-closed seam** with no backend at all is
  the dormant voice telemetry probe (the distributed event bus left this list when
  the NATS bridge shipped: see above). The
  [modules catalog](/reference/modules/overview/) marks each module's Govern/Observe
  and Actuate status; nothing claims to act where it does not.
- **Air-gap applies to the server, not to Claude inference.** The server
  runs fully self-hosted and can be air-gapped (SQLite single-node, signed offline
  release, air-gap bundle). **Claude itself is not self-hostable**, Anthropic does not
  publish weights, so any Claude *inference* reaches Anthropic's API, directly or via
  Bedrock/Vertex/Foundry. "Air-gapped" here means the *governance and observation* plane
  and its data stay inside your perimeter; it does **not** mean Claude runs offline.
  Models you genuinely self-host (e.g. via vLLM/Ollama under module XXIII) can run
  air-gapped; brokered frontier models cannot.
- **Most module routes are a separate, beta contract.** The module operations the core
  journeys use (session runs, workspaces, providers, tool installs, approvals and
  publishing) are stable. The other module endpoints (for
  example the access-map graph and drift) are not part of the {{core-paths}}-path stable
  contract; they are published as a separate **beta** document: the
  [module-route reference](/reference/api-beta/) (served at `/openapi.beta.json`).
  Beta means the shapes may change with notice, and field-level detail still lives
  in the product's typed interfaces. The [core API reference](/reference/api/)
  documents the stable surface; it is not the whole product surface.

## What the product deliberately does **not** do

- **No offensive features.** Olivares AI is **not** a command-and-control framework
  and does **not** scan other people's credentials. The access map is a powerful
  reconnaissance tool *for defenders to govern their own estate*: viewing it is a
  privileged, tenant-scoped, fully-audited action. This defensive line is
  intentional and kept explicit (see the
  [threat model](/explanation/security/threat-model/)).
- **No native Splunk S2S forwarder.** Forwarding to Splunk is a documented *posture*: point a Universal Forwarder at a file the server appends, or push over
  Splunk HEC. It is **not** a native Splunk-to-Splunk emitter. The
  Splunk how-to (Olivares AI Business) is explicit about which stream
  is which.
- **No outbound webhooks in the REST contract.** The OpenAPI document defines no
  `webhooks`. Outbound signed delivery exists as an internal notification
  *destination connector*, and the SCIM Security-Event-Token endpoint is an
  *inbound* receiver; neither is an OpenAPI webhook. See the
  [API reference](/reference/api/).
- **Model fine-tuning (module XXIII) is post-v1.** Its absence is a decision, not a
  gap.

If you find a command that does not behave as documented, that is a bug in the docs
or the product: please report it.
