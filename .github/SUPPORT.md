# Support

Thanks for using Olivares AI. This page explains **where to get help**, and,
just as importantly, **where not to report security problems**.

> **A question, or an install that got stuck?** Write in
> [Discussions](https://github.com/olivaresai/olivares/discussions). Support for Olivares AI Community and Olivares AI
> Engineer is public and best effort. Olivares AI Business includes email support in business hours, best effort, and
> Olivares AI Enterprise adds first-response targets. None of it is an SLA. [`SECURITY.md`](../SECURITY.md) says which
> versions get fixes.

## Do NOT use these channels for security issues

**Never report a suspected vulnerability in a public issue, pull request, or
discussion.** Olivares AI runs the AI tools your teams use, so a flaw in it can become a
flaw in the systems they reach. Report vulnerabilities **privately** through the
process in [`SECURITY.md`](../SECURITY.md) (private email to `security@olivares.ai`,
and GitHub Private Vulnerability Reporting, enabled with the public repository (Security → Report
a vulnerability)). Public disclosure before a fix puts users at risk.

## Where to get help

| You want to… | Use |
|---|---|
| **Report a bug** | [Open an issue](https://github.com/olivaresai/olivares/issues/new/choose). Three answers are enough: what happened, which version, and where it runs. |
| **Request a feature or change** | Write in [Ideas](https://github.com/olivaresai/olivares/discussions/categories/ideas) or open an issue. Before you write a large change, ask first: see [`CONTRIBUTING.md`](CONTRIBUTING.md). |
| **Ask a question / discuss usage** | Use [Discussions](https://github.com/olivaresai/olivares/discussions/categories/q-a). |
| **Read the documentation** | [docs.olivares.ai](https://docs.olivares.ai). Its source is in [`docs-site/`](../docs-site/). |
| **Contribute** | See [`CONTRIBUTING.md`](CONTRIBUTING.md) (setup, DCO/CLA, SPDX, the connector boundary) and [`GOVERNANCE.md`](GOVERNANCE.md) (how decisions are made). |
| **Report conduct concerns** | Email the dedicated conduct alias in [`CODE_OF_CONDUCT.md`](CODE_OF_CONDUCT.md) (`conduct@olivares.ai`). |

## Commercial support and licensing

Olivares AI Community (AGPL-3.0) is free: sessions and chat, your own providers, a
terminal, files, changes and Git. It does not include what the paid editions hold,
and no edition counts users. Olivares AI Engineer and Olivares AI Business add what
[`docs/editions.md`](../docs/editions.md) lists, with a commercial license on your server. Business-hours email support
comes with Olivares AI Business, and Olivares AI Enterprise adds negotiated terms. The
[offer page](https://olivares.ai/pricing) has the prices.
For a **commercial license** (a private exception to the AGPL) or to discuss the terms of an Olivares AI Enterprise contract, see [`LICENSING.md`](../LICENSING.md) or contact
`enterprise@olivares.ai`. Commercial and licensing inquiries go to `enterprise@`,
**not** to `security@` or the public issue tracker.

## Support by edition and response targets

> **Scale first.** Support is sized for what the vendor actually is: see the
> single-maintainer disclosure in
> [`docs/trust/vendor-viability.md`](../docs/trust/vendor-viability.md). It does not
> promise a support floor we don't operate.
>
> **This page is not a contract document and is not an offer.** Every target
> below is a non-binding aim point, not an SLA and not a warranty: no credit,
> penalty or other remedy attaches to missing one. What binds are the support terms
> of your commercial agreement; nothing on this page creates, extends or reduces an
> obligation under it.

### Support by edition and contract

| | **Olivares AI Community** (AGPL, free) | **Olivares AI Engineer** (commercial license) | **Olivares AI Business** (commercial) | **Olivares AI Enterprise** (by contract) |
|---|---|---|---|---|
| Channels | Public issues / discussions | Public issues / discussions | Email; contact `enterprise@olivares.ai` for support routing | Email; contact `enterprise@olivares.ai` for support routing |
| Hours | Best effort | Best effort | Business hours | Business hours; anything beyond that is agreed in the contract |
| Scope | The software as released | The software as released | The software as released, on supported versions | Olivares AI Business, plus what the contract adds (for example deployment review and upgrade planning) |
| Response targets | None (best effort) | None (best effort) | None (best effort) | Targets below (non-binding) |

Support covers the **product**; it does not operate the customer's deployment
(self-hosted). Security vulnerabilities always follow [`SECURITY.md`](../SECURITY.md)
regardless of edition (private channel, published remediation targets).

**How the editions map to the offer.** *Olivares AI Business* support comes with every Olivares AI Business
subscription ([`docs/editions.md`](../docs/editions.md)); it is best effort, with no
response target. *Olivares AI Enterprise* support terms are agreed in the contract. Unless the order
form states otherwise, the first-response targets below apply as non-binding aim points
sized for a single-maintainer vendor, not penalty-backed SLAs (see
[`docs/trust/vendor-viability.md`](../docs/trust/vendor-viability.md) §6). The
[offer page](https://olivares.ai/pricing) states the same per edition.

**The support label is attested in the license, for display only.** A commercial license
can carry an attested, free-form `support_tier` label (for example `business` or
`enterprise`) that the deployment's own console (**Settings › Edition**) and
`GET /v1/server-info` surface, so an operator can see which label their own license
records. Like every license claim in the **open (AGPL) binary** it is **display/record
only: it gates nothing there** ([`LICENSING.md`](../LICENSING.md)); commercial add-ons are a
paid-term entitlement under the commercial agreement. It is **not** how a support
entitlement is decided: per the key-custody rule, no vendor-side support or billing
decision trusts the engine's self-report. The actual entitlement is the commercial
agreement / billing record, never the self-attested label.

### Severity and first-response targets

Severity is the **single, shared** scale from the published incident model: the
authoritative definitions and examples live in
`docs/STATUS-AND-INCIDENT-COMMS.md` (Olivares AI Engineer) §2, the same
scale the error-budget policy in
[`docs/17-PRODUCTION-READINESS-SLO.md`](../docs/17-PRODUCTION-READINESS-SLO.md) §3 keys its
postmortems and `P0`/`P1` incident triggers off. The rows below add an **Olivares AI Enterprise
first-response** layer over that one scale; they do not redefine it (the glosses are a
quick reference only). Olivares AI Business support has no response target, so it has no column here:

| Severity | Definition | Olivares AI Enterprise: first response |
|---|---|---|
| **SEV1** | Server down or governance unsafe (enforcement/audit integrity broken) in a production deployment | **4 business hours** |
| **SEV2** | Degraded: SLO breached or at risk; server still serving | 1 business day |
| **SEV3** | Minor: no SLO impact, questions, cosmetic | 3 business days |

These are **response** targets, not resolution promises, and they are
**non-binding**: no result, resolution, availability or timeframe is guaranteed,
and missing a target carries no credit, penalty or other remedy. Resolution
effort is prioritized by severity, with workarounds first for SEV1/SEV2; fixes
ship as signed releases (out-of-band for SEV1 when warranted, mirroring the
KEV/Critical practice in `SECURITY.md`).

### Escalation path

1. Support channel (per edition): include `olivares version`, platform, and
   redacted config/logs.
2. Escalation: the founder/maintainer (the escalation chain is one level
   deep). An Olivares AI Enterprise contract can name a direct contact.
3. SEV1/SEV2 incidents are communicated through the channel of your edition. The
   update cadence in `docs/STATUS-AND-INCIDENT-COMMS.md` (Olivares AI Engineer)
   is an operating target for surfaces Olivares AI itself operates: the status
   page shipped with the product is **self-hostable** (`deploy/monitoring/status-page.gatus.yaml`)
   and a self-hosted deployment runs its own. Olivares AI neither operates nor
   updates it, and gives no timing commitment for it. Postmortems follow the
   error-budget policy in `docs/17-PRODUCTION-READINESS-SLO.md`, which states
   engineering objectives, not contractual commitments.

### Olivares AI Enterprise commercial terms: data residency, dedicated deployment, indemnification

These are commercial/legal facets of the **Olivares AI Enterprise** relationship: the deployment
review, the dedicated deployment and the indemnity are engagements and terms, not features
of the binary and not gated by the license key. The per-tenant residency pin named below is a capability of
Olivares AI Business, listed in [`docs/editions.md`](../docs/editions.md).


- **Data residency.** You run the server and its stores: no request of yours passes through Olivares AI, and there is
  **no mandatory telemetry**. Olivares AI Community makes no call to Olivares AI and has no remote kill switch. Olivares AI
  Engineer and Olivares AI Business bought online call `licenses.olivares.ai` to activate the license and to renew its
  72-hour lease; if they cannot renew it, the paid capabilities stop when the lease ends, and the server and your data
  keep working ([`docs/trust/vendor-viability.md`](../docs/trust/vendor-viability.md) §1 and §4). An Olivares AI
  Enterprise contract can include a license that your server verifies without that call.
  Everything else that leaves your network is what **you** configure: calls to your model
  APIs, the SIEM and webhook outputs that you set, and an external embedding provider if you add
  one. That is a property of the architecture and of your
  configuration; it is a description, **not a guarantee**. Olivares AI does not operate
  your deployment and warrants no outcome for it. For a multinational
  splitting EU/US data, the product also pins residency **per tenant**: a first-class
  `orgs.data_region` region pin with a deny-closed cross-region guard: the server
  physically refuses to serve a tenant outside its home region (`core/residency`;
  `docs/MULTI-REGION-RESIDENCY.md` (Olivares AI Business)). That mechanism is
  part of Olivares AI Business (data residency); what the Olivares AI Enterprise relationship adds is
  the **architecture and deployment support** to design the topology, not the capability.
  (The residency pin is enforced deny-closed; inference-region coherence is
  *observe-and-flag*, not routing enforcement: it makes a crossing visible, it does not
  block inference. We do not offer active/active multi-region DR.)
- **Single-tenant / dedicated deployment.** A self-hosted Olivares AI server is **single-tenant
  by construction**: you run your own instance in your own estate, and row-level security
  isolates tenants within it. There is no shared multi-tenant SaaS to carve a private
  tenant out of. The Olivares AI Enterprise "dedicated deployment" lever is therefore an **operational
  engagement** (dedicated-deployment review, a pinned region, upgrade planning) over that
  reality, not new code and not a license gate.
- **Indemnification, escrow agreement and certifications** *(not offered today)*. An Olivares AI Enterprise contract
  does not include an IP or AGPL-compliance indemnity today. No escrow agreement is signed, and Olivares AI holds no
  ISO 27001 certification and no SOC 2 report. What you can count on is in
  [`docs/trust/vendor-viability.md`](../docs/trust/vendor-viability.md): you have the AGPL source from day one, and
  escrow of the source of the commercial modules is offered on request.

### What is not offered

A 24×7 SLA or any out-of-hours commitment is **not** offered while the team is
one person (see `docs/trust/vendor-viability.md` §6; saying otherwise would be
fiction). Any commitment beyond this page is only what a signed Olivares AI Enterprise contract states.

## Before you open an issue

- Search existing issues first: yours may already be reported.
- Give enough to reproduce: version/commit, platform, configuration (with
  **secrets and personal data redacted**: see [`SECURITY.md`](../SECURITY.md)),
  and what you expected versus what happened.
- One issue per problem. Keep it focused; it gets resolved faster.
