<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# ISO/IEC 42001:2023: AIMS readiness (NOT a certification)

> **Status: Olivares AI is not ISO/IEC 42001 certified and no certification audit
> has been engaged.** This maps ISO/IEC 42001:2023 Annex A (AI management system
> controls) to evidence the product produces. Machine-readable in Olivares AI Business:
> `GET /v1/m/compliance/frameworks/iso_42001` and `…/status` / `…/gaps`.
> Catalog note carried in the data itself: the standard's normative text is
> paywalled, so control titles were verified via secondary sources, disclosed,
> not hidden (the note on A.4.5 in the Compliance Packs catalog).

## Why ISO 42001 is the differentiator here

For most vendors, ISO 42001 is a management-system wrapper around *their own* use
of AI. For a **server that governs AI**, it is closer to the product's core
competence: the platform's job is to *produce* exactly the operational evidence an
AIMS requires: event logs of AI systems, oversight gates, impact/risk
classifications, supplier posture, provenance. Two consequences:

- A buyer running Olivares AI gets a head start on **their own** ISO 42001 program:
  the rows below are evidence feeds for the buyer's AIMS, regardless of our
  certification status.
- CSA **STAR for AI Level 2** is defined as ISO/IEC 42001 certification combined
  with a Valid-AI-ted AI-CAIQ (cloudsecurityalliance.org/star/ai, verified
  2026-06-12), so the 42001 decision also gates the highest STAR tier. See
  [csa-star-ai-readiness.md](./csa-star-ai-readiness.md).

## Annex A control mapping

Transcription verified against the Compliance Packs catalog (2026-06-12;
**re-verified 2026-08-17**: the catalog still carries these same 13 Annex A IDs in this
order, and still exactly two of them with no capability).
The two `nil`-capability rows are **deliberately shipped as gaps** in the
product catalog: the platform cannot evidence them, and says so.

Some rows need an edition above Olivares AI Community. Olivares AI Engineer adds the
inventory, findings, the access map and evals. Olivares AI Business adds the
`/v1/m/compliance` routes, the deploy ledger, the red-team module, AIBOM, GPAI posture,
FinOps, posture export, and SIEM and WORM export. [Editions](../editions.md) places each one.

| Annex A | Control | Product capability | Verifiable evidence |
|---|---|---|---|
| A.6.2.8 | AI system event logs | Per-tenant append-only audit of agent/AI activity; live hash-chain verify; WORM/SIEM export | Ledger, which no retention schedule deletes; export and Object Lock archival (Olivares AI Business) |
| A.6.2.6 | AI operation & monitoring | Guardrail/anomaly findings, least-privilege drift, eval results, residency attestation | Findings; `GET /v1/m/accessmap/drift`; evals; `GET /v1/m/compliance/residency` |
| A.6.2.5 | AI system deployment | Deployment/change ledger; secure-by-default posture | Module VII records; `docs/SECURITY-HARDENING.md` |
| A.6.2.4 | Verification & validation | Eval results + adversarial/red-team findings as auditable V&V evidence | Evals module XII; red-team module XVIII (probes leave only from a process that the kernel confines, and only to an authorized target) |
| A.5.2 | AI impact assessment process | Per-agent EU-AI-Act/NIST risk classifications feeding a documented impact/risk view | `GET /v1/m/compliance/risk`; each classification and each review is audited |
| A.7.5 | Data provenance | Sealed, ledger-anchored CycloneDX AIBOM (model + dataset lineage); SPDX 3.0.1 AI-Profile export | `GET /v1/m/models/owned-models/{id}/aibom` (`?format=spdx`); catalog note: evidences lineage, **not** dataset statistical quality, absent until a first AIBOM is sealed |
| A.4.5 | System & computing resources | Per-inference token/compute/cost accounting; RBAC + tenant isolation; governed NHIs | FinOps cost samples; identity governance |
| A.9.2 | Responsible-use processes | Deny-by-default HITL/approval gates; observed access; drift | Approvals (quorum/SoD); access map |
| A.10.3 | Suppliers | Operator-**verified** GPAI posture per brokered model provider (tech docs / training-data summary / copyright policy / downstream info / Code of Practice) | `GET /v1/m/models/gpai-posture` (verified by the operator, never self-reported by the vendor) |
| A.8.4 | Communication of incidents | Threat findings + reconstructable, integrity-verified incident timeline | Ledger forensics |
| A.8.2 | System documentation for users | System/agent inventory + transparency record | Inventory module I; posture export |
| A.3.2 | AI roles & responsibilities | **Gap**: organizational allocation of AI roles cannot be evidenced by the platform | `Capabilities: nil` in the catalog; reported as a gap, never `satisfied` |
| A.5.4 | Impact on individuals/groups | **Gap**: documented harms assessment (fairness/privacy/rights) is human work | Same gap treatment; risk classifications are an *input*, not the assessment |

## AIMS gaps (the management-system distance)

1. **AI policy, AIMS scope, SoA** (clauses 4–6): the formal artifacts.
2. **AI impact assessments** (A.5.4) actually performed and recorded for the
   product's own AI usage: note the product itself embeds limited AI (dictation and
   optional text recognition in every edition; LLM-as-judge evals and Ask Olivares in
   Olivares AI Engineer); the assessment is small but must exist.
3. **Roles & competence records** (A.3.2, clause 7).
4. **Internal audit / management review** on a cadence, as for ISO 27001.

> **No certification audit has started, and there is no date for one.** CSA STAR for AI
> **Level 2** needs an ISO/IEC 42001 certificate, so it waits for this one.
