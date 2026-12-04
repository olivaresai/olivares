<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

<a id="feature-matrix--open-core-agpl-vs-commercial-add-ons"></a>

# Feature matrix for the three editions and the Olivares AI Enterprise contract

The AGPL build is Olivares AI Community. Olivares AI Engineer and Olivares AI Business add
scale-operation and risk-mitigation capabilities that Olivares AI Community does not
include. One Olivares AI Business subscription includes the
Olivares AI Business base line and four capability families (Regulated Operations, AI
Runtime Security, Compliance Packs and Identity & Scale); none of them is sold
separately, and an administrator turns each family on or off. With Olivares AI Enterprise, a company agrees by contract on the capabilities and service it needs on top of Olivares AI Business. [Editions](../editions.md) places every
capability; this matrix adds the detail. The Engineer and Business modules are in this
repository's `modules/` tree and the Community binary refuses them below their
edition; the rest of the commercial code is private and absent from this repository.

> **In 1.0:**
>
> 1. Below its edition a capability refuses new work with `403 edition_required`.
>    What you stored stays readable and removable, and a view computed from
>    other data closes.
> 2. No edition limits the number of people. The inbound rate limit is the same
>    in every edition, and an operator sets it with `OLIVARES_RATELIMIT_CONFIG`.
> 3. [Editions](../editions.md) places every capability. The access map and the
>    inference proxy, with its guardrails and data-loss prevention, are in Olivares AI
>    Engineer, not in Community.

---

## Identity and access

| Capability | Olivares AI Community (AGPL) | Olivares AI Engineer, Olivares AI Business and contractual scope |
|---|---|---|
| SSO (one identity provider) | Not available: the Olivares AI Community build links no sign-in provider, so every SSO login answers `501 sso_not_configured`. Configuring a provider answers `403 edition_required`; a provider stored earlier signs no one in and can still be read and removed | **Olivares AI Business: base line.** Sign-in with the organization's identity over OIDC (Authorization Code + PKCE) or SAML 2.0 (signed responses, anti-replay) |
| Multi-IdP federation | Not available: configuring any provider answers `403 edition_required` | **Olivares AI Business: Identity & Scale.** Per-tenant multi-IdP resolution: more than one active OIDC/SAML identity provider, routing by tenant or domain (`enterprise/federation`) |
| SSO enforcement policy | Stored posture (require-SSO, IP allow-list) but not enforced (`enforced_by=unavailable`) | **Olivares AI Business: Identity & Scale.** Enforced over the engine's login surface: block password login, network/IP allow-list (`enterprise/ssoenforce`) |
| SAML SP-metadata endpoint | Not available: the Olivares AI Community build links no sign-in provider, so the endpoint answers `501 sso_not_configured` | **Olivares AI Business: base line.** Unauthenticated `GET /v1/auth/federation/saml/metadata` publishes the SP metadata of the active SAML IdP for IdP configuration, after first-boot setup (`501 sso_not_configured` while no SAML IdP is active; `500 sso_provider_unavailable`, with the cause in the server log, when a configured IdP cannot be built or its metadata cannot be produced) |
| User accounts | **Unlimited**, no cap in any edition (licensing decision of 2026-07-27) | **Unlimited**, Olivares AI Engineer, Olivares AI Business and Olivares AI Enterprise entitlements never count seats |
| CyberArk Conjur vault | Not available (`conjur` is an unknown source kind) | **Olivares AI Business: Identity & Scale.** In-process source connector, identity roster provider, and NHI lifecycle actuator for CyberArk Conjur (`enterprise/connectors/conjur`) |
| WebAuthn/FIDO2, AAL step-up | Full support | Olivares AI Community |
| PIV/CAC smart-card sign-in | Not available (`501 piv_not_configured`) | **Olivares AI Business: Identity & Scale.** PIV/CAC certificate verification and smart-card sign-in |
| Non-human identity lifecycle | Not available: the Olivares AI Community build has no store of non-human identities | **Olivares AI Business: Identity & Scale.** The lifecycle of non-human identities: expiry, restore, audit. Rotating, offboarding and finishing the offboarding of a stored identity stay open without a license in the Olivares AI Engineer and Business build |
| Agent-identity federation | Not available | **Olivares AI Business: Identity & Scale.** Entra Agent ID, AWS AgentCore, Google and SPIFFE/SPIRE rosters, and workload identity federation |
| Roster reconciliation (SCIM) | Reading the identity inventory is open in every edition; the inbound SCIM server and the directory sources that fill it are not available | **Olivares AI Business: Identity & Scale.** Inbound SCIM 2.0 server and the AD/LDAP, Okta and Entra directory sources |

## Content and data security

| Capability | Olivares AI Community (AGPL) | Olivares AI Engineer, Olivares AI Business and contractual scope |
|---|---|---|
| Inline guardrails | Not available: the inference proxy is part of Olivares AI Engineer | **Engineer.** PII scanning, prompt-injection detection, jailbreak detection, deterministic, on every governed request |
| DLP egress gate | Not available: the inference proxy is part of Olivares AI Engineer | **Engineer.** Deny-closed DLP egress with persistent sensitivity labels |
| Content firewall / DLP | Not available: core text DLP is part of Olivares AI Engineer | **Olivares AI Business: AI Runtime Security.** Deep prompt-injection, exfiltration and unsafe-action inspection across message, retrieval and MCP render channels (`enterprise/contentfirewall`) |
| Hook content inspector | Tool_input reduced to sanitized resource ref for decisions; no deep inspection of arguments | **Olivares AI Business: AI Runtime Security.** DLP firewall for Claude Code hook `tool_input`: deep inspection of hook arguments for sensitive values and dangerous structure (`enterprise/hookhardening`) |
| Legal hold and right to erasure with key shred | Every `/v1/m/compliance` hold, erasure, data-subject and Claude Files erase route answers `403 edition_required` naming Olivares AI Business; a hold an Olivares AI Business engine stored still vetoes every purge and deletion | **Olivares AI Business: Regulated Operations.** Dual-control legal holds with a custody trail, right to erasure with per-subject key shred and ledger-anchored receipts (`modules/compliance`) |
| RTBF crypto-shred coordinator | None (erasure itself is Olivares AI Business, see above) | **Olivares AI Business: Regulated Operations.** Policy readiness checks, WORM coordination and enhanced verification for right-to-erasure compliance (`enterprise/rtbf`) |
| Computer-use gate | Response-side audit (action extraction + typed-text DLP) runs unconditionally; computer-use tool declarations pass ungoverned | **Olivares AI Business: AI Runtime Security.** OCR, timeline and deep-DLP governance for computer-use tool declarations (`enterprise/computerusegate`) |
| Operator-provided signing keys | Shared values or mounted files for audit, catalog and policy keys; `keys status` | - |
| BYOK and HYOK custody, off-box ledger signer, key transition | Refuses `OLIVARES_KEY_CUSTODY=byok`, `OLIVARES_LEDGER_CUSTODY=hyok` and an off-box `OLIVARES_LEDGER_SIGNER` with exit code 9; `olivares audit key-transition` answers that Olivares AI Business is required | **Olivares AI Business: base line.** Custody assertions that stop the start when the posture is not met, checkpoints signed by a key in your own KMS or HSM, and the signed key-transition boundary. |
| CMEK envelope encryption | Refuses a configured CMEK installation without changing its keys or store | **Olivares AI Business: base line.** AWS KMS, Google Cloud KMS and Azure Key Vault; sealed signing keys and operator configs. Data recovery works without an active license. |
| Privileged-session recording | Every `/v1/m/recording/` route answers `403 edition_required` naming Olivares AI Business and records nothing; sessions already stored stay in the store | **Olivares AI Business: Regulated Operations.** Hash-chained, redacted, ledger-anchored recording of privileged sessions with notice and consent, replay, export and seal (`modules/recording`) |
| Post-quantum TLS | X25519MLKEM768 hybrid key establishment is the default | - |

## Threat and incident

| Capability | Olivares AI Community (AGPL) | Olivares AI Engineer, Olivares AI Business and contractual scope |
|---|---|---|
| Guardian loops | Not available: security findings are part of Olivares AI Engineer | **Engineer.** Finding detection, reporting, anti-spiral dedup, HITL escalation |
| Guardrail findings | Estate kill switch with two-person re-enable | **Engineer.** OWASP Agentic ASI01-ASI10 findings catalog |
| Threat-intel catalog ingestion | No threat-intel catalog surface; the detection engine runs on its own signals and named rule families (the open build can load operator-signed rulepacks, `connectors/threatfeed/rulepack.go`) | **Olivares AI Business: base line.** A base catalog compiled into the Olivares AI Business build, plus optional signed, versioned feed artifacts the operator pins a key for and applies, anti-rollback, last-known-good retained, an expired artifact ignored (`enterprise/threatintel`). Olivares AI operates no curated distribution and publishes no cadence. |
| Incident close-loop | Not available: alerting is part of Olivares AI Engineer | **Olivares AI Business: Regulated Operations.** Governance-to-incident bidirectional sync + Teams bot connector (`enterprise/incidentloop`) |
| Circuit-breaker engine | Kill switch and tier-floor enforcement; no threshold-based auto-suspension | **Olivares AI Business: AI Runtime Security.** Threshold-based automatic agent suspension with auto-reset, cooldown and kill-switch escalation (`enterprise/circuitbreaker`) |
| Attack-graph scanner | Not available | **Engineer.** Access-path queries over the access graph. The scanner itself is not in this release. Planned post-release: `enterprise/attackgraph` does not exist in either tree (product decision of 2026-08-26). |


## Compliance and regulatory

| Capability | Olivares AI Community (AGPL) | Olivares AI Engineer, Olivares AI Business and contractual scope |
|---|---|---|
| Compliance evidence | Not available (`403 edition_required`); risk, residency, records management and JSON/CSV exports of stored evidence stay available | **Business: Compliance Packs.** Sealed, append-only evidence mapped to 26 framework catalogs; OSCAL export (component-definition + assessment-results + control-mapping) |
| OSCAL profile resolver + POA&M | Not available (`403 edition_required`) | **Olivares AI Business: Compliance Packs.** FedRAMP-adjacent SSP ingestion and plan-of-action-and-milestones builder (`enterprise/oscalingest`) |
| DORA regulatory register | Not available (`403 edition_required`) | **Olivares AI Business: Compliance Packs.** Register-of-Information generator structured to Commission Implementing Regulation (EU) 2024/2956 + major-incident classifier and report drafter (`enterprise/doraregister`) |
| ISO 42001 AIMS packager | Not available (`403 edition_required`) | **Olivares AI Business: Compliance Packs.** Statement of Applicability, AI policy, risk register, impact assessments, lifecycle controls, supplier governance (`enterprise/iso42001`) |
| Compliance-depth overlays | Not available (`403 edition_required`) | **Olivares AI Business: Compliance Packs.** TX TRAIGA, CA SB 53, IL HB 3773, CO SB 26-189, HIPAA, PCI DSS 4.0.1, FINRA GenAI overlays, CCM, FedRAMP 20x KSIs (`enterprise/compliancedepth`) |
| SIEM/ITSM push | Not available: the routes answer `403 edition_required` naming Olivares AI Business | **Business.** Pull export (CEF/LEEF/syslog/OTLP/OCSF) + push forwarder to external sinks |


## Operations and resilience

| Capability | Olivares AI Community (AGPL) | Olivares AI Engineer, Olivares AI Business and contractual scope |
|---|---|---|
| Audit ledger | Append-only, hash-chained, Ed25519 per-event-signed; offline verification; 7-year default retention | - |
| WORM archival | Not available: archive and export of the record are part of Olivares AI Business | **Olivares AI Business: Regulated Operations.** S3 Object Lock COMPLIANCE-mode delivery |
| WORM retention governor | Reads the retention classes, stored schedules and destruction certificates; authoring schedules and the hold-checked sweep are Olivares AI Business (base line) | **Olivares AI Business: Regulated Operations.** Named regulatory floors (SEC 17a-4, FINRA 4511, CFTC 1.31), compliance-mode lock (`enterprise/wormretention`) |
| WORM long-horizon hold | None (the legal-hold plane is Olivares AI Business, see above) | **Olivares AI Business: Regulated Operations.** Long-horizon legal-hold orchestration: object-lock legal holds on archived segments reconciled with engine holds (`enterprise/wormretention`) |
| WORM evidence bundle | Not available: archive and export of the record are part of Olivares AI Business | **Olivares AI Business: Regulated Operations.** Examiner-grade evidence bundle: native records + verification verdict + human-readable report + manifest + chain-of-custody (`enterprise/wormretention`) |
| WORM archive sinks | Not available: archive and export of the record are part of Olivares AI Business | **Olivares AI Business: Regulated Operations.** S3 Object Lock, Azure immutable-LOCKED and GCS Bucket-Lock WORM sinks (`enterprise/wormsinks`) |
| HA durable event bus | In-process bus | **Olivares AI Business: Identity & Scale.** Core-NATS bridge (at-most-once cross-node delivery); at-least-once + dedup over NATS JetStream for enforcement events; RAFT-replicated stream (`enterprise/durablebus`) |
| Report generation | Not available: reports are part of Olivares AI Business | **Olivares AI Business: base line.** Scheduled periodic reports, custom logo/colors/footer, operator-uploaded HTML templates (`enterprise/reporting`) |
| Server-tool egress control | Observe-only: `req.Tools` visible but not enforced in the inference PEP | **Olivares AI Business: AI Runtime Security.** Enforce `req.Tools` in the inference PEP: deny-closed on undeclared server-side tools (`enterprise/servertoolegress`) |
| Backup/DR | Encrypted `.drbundle` backups, verify-on-restore, chain continuity preservation | - |
| FinOps budgets | A stored budget keeps being enforced, read and removed; creating or changing one answers `403 edition_required` | **Business.** Create and change budgets that deny or throttle spend per workspace, model, surface |

## Integration

| Capability | Olivares AI Community (AGPL) | Olivares AI Engineer, Olivares AI Business and contractual scope |
|---|---|---|
| CAEP/SSF SET transmitter | Not available: the CAEP receiver and SET emission are Olivares AI Business | **Olivares AI Business: AI Runtime Security.** Emit CAEP agent-risk events to external SSF receivers (signed SETs, RFC 8935) (`enterprise/caeptransmit`) |
| Upstream credential provider | Static operator-configured credential for each upstream target | **Olivares AI Enterprise.** RFC 8693 token-exchange: short-lived, audience-bound tokens instead of static credentials (`enterprise/credminter`). Scoped per contract; the credential minter is absent from the Olivares AI Business build |
| Tool-pin verifier | Tools/call gate proceeds without pin verification | **Olivares AI Business: base line.** Deny-closed on tool-definition change / rug-pull detection: stores and compares definition fingerprints (`enterprise/toolpinstore`) |
| MCP elicitation mediator | Elicitation capability advertisement inventoried; prompts/responses pass ungoverned | **Olivares AI Business: AI Runtime Security.** Runtime governance of MCP elicitation prompts, user responses and sampling injection (`enterprise/elicitationmediator`) |
| Terraform provider | Not available | **Business.** Full support |
| Client SDKs | Go, Java, Python, TypeScript (generated) | - |
| Webhooks | Not available | **Engineer.** Typed platform webhooks with retries/replay (cursor-based), SSRF-hardened |

---

## Notes

- **No user cap, in any edition.** Self-hosted user accounts are unlimited in
  Olivares AI Community, Olivares AI Engineer and Olivares AI Business, whatever the license
  state: a valid license, an expired one, or none. A seat figure in a license of an
  older format is read for display only and refuses nothing; a license credential of
  the current format that sets one is refused. The commercial model is term-based,
  never per-seat.

- Olivares AI Business and Olivares AI Enterprise add commercial code that is not in the public binary.

- **Olivares AI Community runtime capabilities are never license-gated.** A license never
  enables, disables or caps Olivares AI Community features or user accounts. `MaxUsers`
  remains a display-only wire value in every edition. The current exception is
  installing a local update bundle (`olivares upgrade --bundle`), which needs a
  current license; bundle verification with `--check`, network upgrades, and
  installing a new package or container image remain available without one.
  [Editions](../editions.md#where-the-product-differs-from-this-page-today)
  records that exception. Commercially,
  Olivares AI Engineer, Olivares AI Business and Olivares AI Enterprise are a **paid-term-limited right**, and the commercial
  build enforces the term on selected operations: once the paid term and any
  signed grace have ended, an entitlement gate refuses new work of the
  capabilities it covers (for example packaging a new compliance bundle,
  generating a new posture or risk report, minting a credential or a new LDAP/AD
  directory sign-in) with
  `403 addon_requires_license`. Coverage is per capability, not for every
  capability: the gate never covers reading, verifying or exporting what you
  already produced, and never the evaluation of a deny-closed security control,
  so an expired license does not drop require-SSO. Olivares AI Community features, your
  data and your export keep working.

See [Editions](../editions.md) for what each edition and each Olivares AI Business family
includes, and [evaluation-guide.md](./evaluation-guide.md) for the 10-day
proof-of-value procedure.
