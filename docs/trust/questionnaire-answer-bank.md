<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# Security questionnaire answer bank (SIG-2026-aligned)

> Reusable vendor answers for third-party-risk questionnaires: Shared Assessments
> **SIG 2026**, CSA **AI-CAIQ**, and ad-hoc buyer questionnaires. Where a public
> artifact proves an answer, the answer names it. The answers were reviewed on
> **2026-12-23**; an answer that states another date was checked on that date. For
> external assurance, see the
> [attestation status](./README.md#current-attestation-status-no-surprises).
>
> **SIG licensing note (verified 2026-06-12):** the SIG questionnaire is paid,
> licensed content of Shared Assessments: a completed SIG may be delivered to
> specific authorized recipients, but the questionnaire itself may not be
> republished. This bank therefore contains **our
> answers in our own words**, organized so they transcribe directly into the SIG
> 2026 workbook (21 risk domains in 4 control areas, including the *Artificial
> Intelligence* domain; the 2026 release added an ISO/IEC 42001 mapping).

## A. Company & product profile

| Question theme | Answer |
|---|---|
| Legal entity | Olivares AI is the trade name of a sole proprietor (*autónomo*) in Spain (EU): [imprint](https://olivares.ai/imprint). Olivares AI is a registered EU trade mark (EUTM 019380363). |
| Product | Self-hosted server that integrates, manages and secures the AI tools a team uses: sessions, governance/HITL, the signed audit ledger, and, by edition, inventory, the R/RW access map (permitted-vs-observed drift), evals and guardrails (Olivares AI Engineer), FinOps and compliance evidence (Olivares AI Business). [Editions](../editions.md) places each. |
| Delivery model | **Self-hosted software**: one Go binary, packages and a container image. The Helm chart and the Kubernetes operator are in Olivares AI Business, and an offline bundle is part of an Olivares AI Enterprise contract. There is no hosted service. We never operate customer production. |
| Data we receive from customers | **None from your use of the product.** It runs on your servers and sends us no telemetry. A server with a license bought online sends `licenses.olivares.ai` its license key, a machine fingerprint, its host name and its version when you activate it, and identifies itself there again to renew its lease. The [privacy notice](https://olivares.ai/privacy) covers a purchase, the customer portal and the website. A support request may include diagnostics that you redacted. |
| Sub-processors of customer data | **None** for the data on your server (no hosted service). LLM providers are *your* vendors; Olivares AI Business inventories them for your TPRM (`GET /v1/m/models/data-governance`). |
| Personnel | Single maintainer (disclosed, with mitigations): see [vendor-viability.md](./vendor-viability.md). |

## B. Information protection

| Theme | Answer |
|---|---|
| Encryption in transit | TLS 1.2 or later; mTLS collector↔core; hybrid post-quantum key establishment (X25519MLKEM768) is the **default** on TLS 1.3 when the other end supports it. `docs/SEC-G3-CRYPTO-AGILITY-PQC.md` |
| Encryption at rest | Operator-provided (LUKS/filesystem/Postgres TDE). Olivares AI Business attests it per tenant, and it is a gap until attested in a given deployment. Signing keys are operator-provided in Olivares AI Community; BYOK and HYOK custody assertions and CMEK envelope encryption with AWS/GCP/Azure KMS are in Olivares AI Business: base line (0.1<!-- release-fixed -->). |
| FIPS | Optional FIPS 140-3 build in Olivares AI Business, linking the CMVP-validated Go module (cert **5247**, Level 1, active, sunset 2031-04-26). The validation covers the crypto module, not the product. `docs/SCP-09-FIPS-STIG.md` |
| Data minimization | The signed record and the access map hold **relations and hashes, not payloads**; fields declared `Redact` are SHA-256-hashed at write. The content of the work stays on your server: each AI tool keeps the transcript of its session in the server's data directory, the files attached to a session are kept with it, and so is the output of an open terminal. Content that you add to a knowledge base (Olivares AI Engineer) is stored and **minimized, not omitted**: the product's deterministic sensitivity catalog removes credentials and key material, email, IBAN, Luhn-valid cards, US SSN, ES NIF/NIE, IPv4, colon-form MAC and Bitcoin-like wallet addresses before the text is chunked, embedded or persisted. It does **not** remove what it cannot recognize: a name, a postal address, a free-text phone number or a national id outside the US/ES shapes will persist. |
| Data classification / DLP | Olivares AI Engineer: deterministic PII/sensitivity scanning with persistent labels; deny-closed DLP egress gate; append-only enforcement events. |
| Data residency | Olivares AI Business: region-pinned tenants with a deny-closed cross-region guard (403 `residency_violation`); residency attestation + egress scan. |
| Privacy / data subject rights | Olivares AI Business (Regulated Operations): erasure that two people approve, with a legal-hold veto and sealed receipts; legal hold + WORM archival. Retention schedules and the hold-checked sweep are Olivares AI Business (base line). |


## C. IT operations & business resilience

| Theme | Answer |
|---|---|
| Availability SLO | Operating targets, not an SLA: 99.5%/28d single-node (the current tier); 99.9%/28d for the HA tier (Olivares AI Business). `docs/17-PRODUCTION-READINESS-SLO.md` |
| HA | Olivares AI Business: active-passive leader election (Postgres advisory lock), automatic failover via `/readyz` drain, shared audit-signing key custody, online expand-contract migrations. |
| Backup/DR | Encrypted `.drbundle` backups (operator KEK), verify-on-restore (fails closed on chain/signature mismatch). Targets: RPO 15min–6h (cron tiers) down to ≈seconds (Postgres PITR); RTO <15–30min; drill cadence documented. `docs/DR-RUNBOOK.md` |
| Capacity | Published measured baseline of 2026-06-12, in durable writes/s with 1, 4 and 16 writers: SQLite ≈1.5k in all three; PostgreSQL ≈1.6k, 5.2k and 7.8k. `docs/SIZING-AND-CAPACITY.md` |
| Change management | Conventional commits + DCO; CI gates (lint/SPDX/boundary/build/test, `govulncheck`, secret scanning); signed releases. The change/deploy ledger inside the product is Olivares AI Business. |
| Vulnerability management | Published CVE remediation targets (Critical 7d / High 14d / Medium 30d / Low next release; KEV→Critical); reachability-first via `govulncheck`; OpenVEX for non-reachable; weekly rebuild+rescan. `SECURITY.md` |
| Penetration testing | **None performed, and no external test is contracted.** Every change is checked for secrets, with static analysis and for known vulnerabilities in the dependencies that it touches. What an external test will cover: [penetration-testing.md](./penetration-testing.md). |
| Commercial entitlement lifecycle & revocation | Olivares AI Community needs no license and never calls the vendor. Olivares AI Engineer and Olivares AI Business are licensed per **paid term**; an Olivares AI Enterprise contract sets its own scope. The server checks the Ed25519 signature of its license on the machine. A license bought online needs one activation with `licenses.olivares.ai`, and the server then renews a **72-hour lease** about every 12 hours. If it cannot reach that service, the paid capabilities keep working until the lease ends. If the service refuses the renewal (a refund, the end of the term, a server released in the customer portal), they stop at that renewal. If a renewal payment fails, the term can be extended once, by up to 168 hours, at most once in 365 days. An Olivares AI Enterprise contract can include a license that makes no call. **What the end of a license costs you:** the paid capabilities refuse new work. No user account is limited or deleted in any edition, Olivares AI Community capabilities keep working, and stored data stays readable, exportable and removable. There is no self-serve paid trial license: Olivares AI Community is free open source (AGPL-3.0) for a full self-hosted evaluation, and an organization that evaluates Olivares AI Engineer or Olivares AI Business can write to `enterprise@olivares.ai` to discuss an evaluation arrangement. `LICENSING.md` |


## D. Security incident & threat management

| Theme | Answer |
|---|---|
| Logging & audit | Append-only, hash-chained, Ed25519 per-event-signed ledger; offline verification; no retention schedule deletes it. S3 Object-Lock COMPLIANCE-mode archival with chained manifests is Olivares AI Business: Regulated Operations. |
| SIEM integration | Pull export (CEF/LEEF/syslog/OTLP/OCSF) + push forwarder to SIEM/ITSM sinks + posture export for external governance tools (all Olivares AI Business). |
| Incident response | The severity scale (SEV1/2/3) is in [SUPPORT.md](../../.github/SUPPORT.md). Only an Olivares AI Enterprise contract has first-response targets, and they are non-binding unless the contract says otherwise. Postmortem triggers are tied to the error budget: `docs/17-PRODUCTION-READINESS-SLO.md`. |
| Vulnerability disclosure | `SECURITY.md`: private reporting, safe harbor, acknowledgement ≤3 business days, triage ≤10, coordinated disclosure ≤90; GHSA→OSV advisories; machine-discoverable via RFC 9116 `/.well-known/security.txt`. |
| Threat detection | Olivares AI Engineer: guardrail/anomaly findings over agent surfaces (OWASP Agentic ASI01–ASI10 catalog). Every edition: the kill switch, with two-person re-enable. |

## E. Artificial intelligence (the SIG 2026 AI domain / AI-CAIQ Model Security)

| Theme | Answer |
|---|---|
| Does the vendor use AI in the product? | Yes, narrowly. In every edition, dictation uses a speech model in the browser, and text recognition of scanned documents (off by default) uses a model on your server. Dictation also has a "Browser speech" mode that a person can choose: the browser's own speech service may then process the audio. In Olivares AI Engineer, LLM-as-judge evals, Ask Olivares (off until an administrator chooses its model) and the embeddings of a knowledge base use the providers that you configure. The server's own logic is deterministic; no customer data is sent to any vendor-operated AI. |
| AI governance framework | The product *is* an AI-governance layer. The compliance catalog of Olivares AI Business maps the frameworks (EU AI Act, NIST AI RMF + GenAI profile, ISO 42001, SOC 2, ISO 27001, GDPR, OWASP Agentic, CISA/Five-Eyes guidance, …) as data with per-framework pins and disclaimers. |
| Model inventory & versioning | Olivares AI Engineer: model registry + versions; deny-closed signed model admission (Sigstore); deprecation/lifecycle tracking. |
| Model/data lineage | Olivares AI Business: sealed CycloneDX 1.6 AIBOM per model; SPDX 3.0.1 AI-Profile export. Olivares AI Engineer: model cards (JSON/Markdown) with explicit `not_recorded` for unknown fields. |
| Human oversight | In every edition: deny-by-default HITL approvals; a critical action needs two people, and nobody approves their own request. Olivares AI Business adds policies that change the risk tier or the number of approvals, and break-glass that is itself audited and floor-gated. An administrator can require an extra sign-in check, up to a passkey (AAL3), for privileged actions. |
| AI incident response | In every edition, the kill switch stops one agent, the sessions of one person or every agent in one click, and starting again needs the approval of two other people. Guardian rules that act on a finding are Olivares AI Business: AI Runtime Security. |
| ISO 42001 | Not certified; readiness mapping with two disclosed gaps: [iso-42001-readiness.md](./iso-42001-readiness.md). |
| Governing Claude in US-government deployments | The product is deployment-surface-aware for the governed provider (verified 2026-07-03 against Anthropic primary docs): FedRAMP-High paths exist via Claude for Government, Amazon Bedrock GovCloud, and Vertex AI Assured Workloads; ITAR only via Bedrock (IL5; Secret-region IL6). Limits we surface rather than hide: Claude Code and Cowork are NOT yet in Claude for Government ("on the roadmap this year" per Anthropic), and the Anthropic Compliance API does not cover Bedrock/Vertex-governed deployments, our per-surface catalog (`connectors/claude-api/surfaces.go`) and coverage findings state this instead of implying parity. |
