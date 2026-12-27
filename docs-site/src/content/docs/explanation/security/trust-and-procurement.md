---
title: Trust & procurement
description: >-
  What a buyer's security team can check today: certification readiness (no claims), the
  scope of a penetration test, support, accessibility and machine-readable compliance
  evidence, and what does not exist yet.
---

This page is the entry point for security, compliance and procurement teams
evaluating Olivares AI. One rule applies, in the code and in the text: **state what is
built and verifiable; never claim an attestation that does not exist.** In Olivares AI
Business, the compliance module reports a requirement that only design evidence supports
as `by_design`, never `satisfied`, and each framework in its catalog carries a disclaimer
that says what the mapping does not prove.

:::note[Current status, no surprises]
Olivares AI holds **no SOC 2 report, no ISO/IEC 27001 or 42001 certificate**, has
**not yet undergone a third-party penetration test**, and is **not** listed in the
CSA STAR Registry. There is no date for any of them. What exists is a readiness package
that you can check: it maps requirements to capabilities of the product and to evidence.
FedRAMP/ATO is explicitly out of scope for the self-hosted product.
:::

## The trust package

The full buyer-facing package lives in the repository under `docs/trust/`:

- **Certification readiness**: requirements of SOC 2 Type II, ISO/IEC 27001:2022 and
  ISO/IEC 42001:2023, each with the capability of the product and the evidence that
  supports it. It includes what an auditor asks about AI: logs of prompts and
  interactions, model versions, lineage and the list of LLM providers. The documents say
  which evidence needs a paid edition.
- **Questionnaire answer bank**: vendor answers for the domains of the Shared Assessments
  SIG 2026, with the date of their last review. The package also has self-assessments on
  the CSA CAIQ v4 and AI-CAIQ questionnaires.
- **Penetration testing**: no third-party test has been performed and none is contracted,
  so there is no date. The document says what a test will cover and what customers will
  receive. Findings will follow the CVE remediation targets published in `SECURITY.md`.
- **Reference architecture**: deployment topologies (single-node, HA
  active-passive, multi-region, air-gapped), trust zones, dated sizing measurements
  with workload limits, planning estimates, RPO/RTO targets, and the
  IdP/SIEM/ITSM/KMS integration surface.
- **EU procurement artifacts**: a template for the technical documentation of Annex IV of
  the EU AI Act, which says what evidence the server gives and what you write yourself,
  and a clause-by-clause crosswalk to the Commission's MCC-AI model contractual clauses
  (High-Risk and Light variants).
- **Agent safety case**: a forward-looking, CAE-style structured argument
  template with residual-risk columns.
- **Single-vendor risk**: what happens if the vendor disappears. Olivares AI Community,
  the AGPL build, keeps running: it needs no license key and never calls the vendor, and
  you can rebuild it from the public source. Olivares AI Engineer and Olivares AI Business
  are built separately and distributed privately. A license bought online renews a
  72-hour lease with our license service. Without that service, the paid capabilities stop
  when the lease ends; the server, the Community capabilities and your data stay.

## What you can verify without trusting us

You run the server, so you can check these points yourself:

- **Releases:** cosign signatures, SBOM, SLSA Build L3 (SLSA v1.2) provenance, OpenVEX, see
  [Verify a release](/how-to/verify-a-release/).
- **Security contact & disclosure:** the reporting channel, the coordinated-disclosure
  timeline and the CVE remediation targets are published in `SECURITY.md` and advertised
  machine-readably at [`/.well-known/security.txt`](https://olivares.ai/.well-known/security.txt)
  (RFC 9116), so a scanner or researcher discovers the channel without asking.
- **Tamper-evidence:** the append-only, hash-chained, per-event-signed audit
  ledger verifies offline: see the [security model](/explanation/security/security-model/).
- **Live compliance evidence (Olivares AI Business):** framework status, gap analysis,
  sealed evidence packages (JSON/CSV/OSCAL), model AIBOMs
  (CycloneDX 1.6 / SPDX 3.0.1 AI profile) and the regulatory calendar are API responses
  that a script can read. The product keeps compliance dates and mappings as
  version-pinned data. Model cards are in Olivares AI Engineer.
- **Operational claims:** distinguish operating targets, scoped historical
  measurements and customer commitments. SLO and RPO/RTO targets are not measured
  baselines; sizing observations apply only to their recorded workload and platform.
  The recorded SQLite restore timings do not qualify PostgreSQL recovery or a
  complete rebuild with keys, authority and external-effect reconciliation.
  Consult `deploy/support-matrix.md`, `docs/17-PRODUCTION-READINESS-SLO.md` and
  `docs/SIZING-AND-CAPACITY.md` for qualification status, provenance and limits.

## Support and accessibility

- Olivares AI Business includes business-hours email support, best effort with no response
  target. Olivares AI Enterprise adds non-binding first-response targets agreed in the contract.
  The support model and escalation path are published in `SUPPORT.md` and the
  [current offer](https://olivares.ai/pricing); the escalation chain is one person
  deep today.
- The accessibility conformance report is a self-assessment on **VPAT 2.5Rev INT**
  (WCAG 2.1/2.2 AA + Revised Section 508 + EN 301 549 V3.2.1) at
  `docs/accessibility/VPAT-olivares-admin.md`. No person has tested the console with a
  screen reader yet, and the report says so.
- The console is available in 11 languages: English, Spanish, German, French, Italian,
  Japanese, Korean, Russian, Chinese, Ukrainian and Portuguese. The language document of
  the trust package says which translations still wait for a review by a native speaker.

## Public Trust Center

The [Trust Center](https://olivares.ai/trust) on the product website explains the same
release evidence on one public page: SLSA Build L3 provenance, cosign signatures, the
SBOM, OpenVEX advisories and the verification script. If you hold a commercial license,
the [customer portal](https://licenses.olivares.ai/portal) also shows the verification
steps for the current release.

## Where to go next

- [Security model](/explanation/security/security-model/): how the platform
  defends itself.
- [Threat model](/explanation/security/threat-model/): adversaries and trust
  boundaries.
- [Limits](/start/honesty-and-limits/): what runs today versus what
  is planned, product-wide.
- [Trust Center](https://olivares.ai/trust): public supply-chain verification
  and compliance status.
