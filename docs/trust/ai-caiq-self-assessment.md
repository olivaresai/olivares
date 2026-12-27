<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# AI Controls Matrix v1.1 / AI-CAIQ: Self-assessment

> **Status:** Self-assessment as of 2026-07-06. NOT submitted to CSA STAR Registry. This document contains Olivares AI's self-assessment in its own words: the CSA AI-CAIQ questionnaire is proprietary and not reproduced here.

This is a domain-level self-assessment for enterprise due diligence, aligned to
**CSA AICM v1.1**: the version the in-repo catalog pins as the maintained source
of truth (Compliance Packs catalog (Olivares AI Business); AICM v1.1 ships with AI-CAIQ v1.1
and keeps the same 18-domain structure). Answers are in Olivares AI's own words,
without reproducing CSA proprietary questionnaire text.

## A&A: Audit & Assurance

Scope note: Olivares AI supplies audit evidence for AI-agent governance inside customer-operated deployments; independent audit execution remains outside the product.

| Control area | Posture | Evidence |
|---|---|---|
| AI governance evidence substrate | Implemented | Compliance Packs catalog (Olivares AI Business); `docs/trust/machine-readable-evidence.md` |
| Evidence package sealing and export | Implemented | `docs/trust/eu-ai-act-annex-iv.md`; `docs/trust/machine-readable-evidence.md` |
| STAR for AI / AI-CAIQ submission | Not submitted, no date | `docs/trust/csa-star-ai-readiness.md`; `docs/trust/README.md` |

## AIS: Application & Interface Security

Scope note: Olivares AI secures its API, console, and governed agent interfaces; customers operate network ingress and any external application security tooling.

| Control area | Posture | Evidence |
|---|---|---|
| Secure defaults for API and console | Implemented | `docs/SECURITY-HARDENING.md`; `README.md` |
| AI application guardrails and adversarial testing | Partial | Compliance Packs catalog (Olivares AI Business); `docs/trust/agent-safety-case.md` |
| Public edge protections | Partial | `docs/SECURITY-HARDENING.md` |

## BCR: Business Continuity & Resilience

Scope note: The product ships verifiable DR mechanics; customers are responsible for scheduling, off-site custody, restore exercises, and infrastructure failover.

| Control area | Posture | Evidence |
|---|---|---|
| Ledger-safe backup and restore | Implemented | `docs/DR-RUNBOOK.md` |
| AI evidence continuity after restore | Implemented | `docs/DR-RUNBOOK.md` |
| Customer continuity program | N-A (customer responsibility) | Customer-operated deployment; `docs/DR-RUNBOOK.md`; Compliance Packs catalog (Olivares AI Business) |

## CCC: Change Control & Configuration

Scope note: Olivares AI records and governs product and AI-system changes where it is integrated; customer release boards and environment change windows remain customer processes.

| Control area | Posture | Evidence |
|---|---|---|
| AI deployment/change records | Partial | `docs/trust/eu-ai-act-annex-iv.md`; Compliance Packs catalog (Olivares AI Business) |
| AI model/change lifecycle hooks | Partial | `docs/trust/soc2-readiness.md`; `docs/trust/questionnaire-answer-bank.md` |
| Release verification for product changes | Partial | `docs/RELEASE-VERIFICATION.md` |

## CEK: Cryptography, Encryption & Key Management

Scope note: Product-controlled channels and signatures are covered; customer storage encryption, KMS policy, and cloud key lifecycle remain deployment controls.

| Control area | Posture | Evidence |
|---|---|---|
| Transport encryption and mTLS posture | Implemented | `docs/SECURITY-HARDENING.md`; `docs/trust/reference-architecture.md` |
| AI/model evidence signing | Implemented | `docs/trust/questionnaire-answer-bank.md`; Compliance Packs catalog (Olivares AI Business) |
| Storage encryption and key-management operations | Partial | `docs/SECURITY-HARDENING.md`; Compliance Packs catalog (Olivares AI Business); `docs/DR-RUNBOOK.md` |

## DSP: Data Security & Privacy

Scope note: The product minimizes and labels governed data paths; customers remain responsible for lawful processing, notices, data-source stewardship, and legal decisions.

| Control area | Posture | Evidence |
|---|---|---|
| AI data minimization and lineage | Implemented | `docs/trust/reference-architecture.md`; Compliance Packs catalog (Olivares AI Business); `docs/trust/eu-ai-act-annex-iv.md` |
| PII/DLP and residency controls | Partial | `docs/trust/questionnaire-answer-bank.md`; Compliance Packs catalog (Olivares AI Business); `docs/trust/reference-architecture.md` |
| Privacy rights and erasure evidence | Partial | `docs/trust/questionnaire-answer-bank.md`; Compliance Packs catalog (Olivares AI Business); `cmd/olivares/wire_noenterprise.go` |

## GRC: Governance, Risk & Compliance

Scope note: Olivares AI provides AI governance evidence and catalogs; customers decide applicability, risk acceptance, and compliance filings.

| Control area | Posture | Evidence |
|---|---|---|
| AI framework catalog and risk classification | Implemented | Compliance Packs catalog (Olivares AI Business); `docs/trust/machine-readable-evidence.md` |
| EU AI Act / Annex IV evidence packaging | Partial | `docs/trust/eu-ai-act-annex-iv.md` |
| Formal AI governance certifications | Not started, no date | `docs/trust/iso-42001-readiness.md` |

## HRS: Human Resources

Scope note: AI operator training, employee screening, and HR lifecycle controls are not provided by self-hosted software; Olivares AI discloses its vendor maturity gaps.

| Control area | Posture | Evidence |
|---|---|---|
| Customer AI user training and HR controls | N-A (customer responsibility) | Self-hosted customer process; Compliance Packs catalog (Olivares AI Business) |
| Olivares AI vendor personnel maturity | Partial | `docs/trust/questionnaire-answer-bank.md`; `docs/trust/vendor-viability.md`; `docs/trust/soc2-readiness.md` |

## IAM: Identity & Access Management

Scope note: Product RBAC, tenant isolation, and non-human identity governance are built into the server; customer IdP policy and MFA enforcement remain external.

| Control area | Posture | Evidence |
|---|---|---|
| Agent/non-human identity governance | Implemented | `README.md`; Compliance Packs catalog (Olivares AI Business) |
| RBAC and tenant isolation | Implemented | `docs/SECURITY-HARDENING.md`; `README.md` |
| Customer IdP/MFA policy enforcement | Partial | `LICENSING.md`; `cmd/olivares/wire_noenterprise.go`; Compliance Packs catalog (Olivares AI Business) |

## IPY: Interoperability & Portability

Scope note: Olivares AI supports evidence and artifact portability; moving customer AI workloads or models between providers is outside the product boundary.

| Control area | Posture | Evidence |
|---|---|---|
| AI evidence export formats | Implemented | `docs/trust/machine-readable-evidence.md`; `docs/trust/eu-ai-act-annex-iv.md` |
| AIBOM/SPDX AI evidence portability | Partial | `docs/trust/machine-readable-evidence.md`; `docs/trust/questionnaire-answer-bank.md`; Compliance Packs catalog (Olivares AI Business) |
| AI workload/provider portability | N-A (customer responsibility) | Customer deployment architecture; Compliance Packs catalog (Olivares AI Business) |

## IVS: Infrastructure & Virtualization Security

Scope note: Olivares AI secures its own deployment posture and tenant boundary; customer hosts, clusters, hypervisors, and network controls are customer responsibilities.

| Control area | Posture | Evidence |
|---|---|---|
| Secure deployment posture | Implemented | `docs/SECURITY-HARDENING.md`; `docs/trust/reference-architecture.md` |
| Multi-tenant isolation and RLS backstop | Implemented | `docs/SECURITY-HARDENING.md`; `docs/trust/reference-architecture.md` |
| Host and virtualization hardening | N-A (customer responsibility) | Customer-operated infrastructure; Compliance Packs catalog (Olivares AI Business) |

## LOG: Logging & Monitoring

Scope note: Olivares AI logs and monitors governed AI activity; customers operate downstream SIEM, SOC, retention, and alert handling.

| Control area | Posture | Evidence |
|---|---|---|
| AI action audit ledger | Implemented | `docs/SECURITY-HARDENING.md`; `docs/trust/questionnaire-answer-bank.md`; Compliance Packs catalog (Olivares AI Business) |
| AI access and drift monitoring | Implemented | `README.md`; `docs/trust/machine-readable-evidence.md` |
| Monitoring operations and alert response | Partial | `docs/trust/reference-architecture.md`; `docs/trust/questionnaire-answer-bank.md` |

## SEF: Security Incident Management & Forensics

Scope note: Product evidence supports incident analysis; customers decide incident classification, notification, and regulatory reporting.

| Control area | Posture | Evidence |
|---|---|---|
| AI forensics and timeline reconstruction | Implemented | Compliance Packs catalog (Olivares AI Business); `docs/trust/agent-safety-case.md`; `docs/SECURITY-HARDENING.md` |
| Security disclosure and remediation | Partial | `SECURITY.md` |
| Independent red-team / penetration engagement | Not started, no date | `docs/trust/agent-safety-case.md`; `docs/trust/penetration-testing.md` |

## STA: Supply Chain Management & Transparency

Scope note: Olivares AI covers product, connector, model-admission, and evidence-supply-chain transparency; customers enforce local admission policy and provider contracts.

| Control area | Posture | Evidence |
|---|---|---|
| Product release supply chain | Partial | `docs/RELEASE-VERIFICATION.md`; `docs/trust/vendor-viability.md` |
| AI model/data supply-chain evidence | Partial | Compliance Packs catalog (Olivares AI Business); `docs/trust/questionnaire-answer-bank.md`; `docs/trust/eu-ai-act-annex-iv.md` |
| Open-core and connector transparency | Implemented | `README.md`; `LICENSING.md`; `docs/trust/vendor-viability.md` |

## TVM: Threat & Vulnerability Management

Scope note: Olivares AI handles its own vulnerabilities and AI threat detections; customers handle vulnerability management for their underlying estate.

| Control area | Posture | Evidence |
|---|---|---|
| Agentic threat catalog mapping | Implemented | Compliance Packs catalog (Olivares AI Business); `docs/SECURITY-HARDENING.md` |
| Product vulnerability remediation targets and VEX process | Partial | `SECURITY.md`; `docs/SECURITY-HARDENING.md`; `docs/trust/penetration-testing.md` |
| Third-party penetration testing | Not started, no date | `docs/trust/penetration-testing.md` |

## UEM: Universal Endpoint Management

Scope note: Olivares AI does not enroll, patch, or posture-check customer endpoints; it can govern agent activity observed from those endpoints.

| Control area | Posture | Evidence |
|---|---|---|
| Endpoint fleet management | N-A (customer responsibility) | Customer responsibility: self-hosted software. Compliance Packs catalog (Olivares AI Business) |
| Operator device posture | N-A (customer responsibility) | Customer responsibility: self-hosted software. Product relies on customer IdP/device controls; `README.md` |

## DCS: Datacenter Security

Scope note: Physical datacenter and environmental controls are outside the product because Olivares AI is self-hosted software, not a hosted cloud service.

| Control area | Posture | Evidence |
|---|---|---|
| Datacenter physical security | N-A (customer responsibility) | Customer responsibility: self-hosted software. Compliance Packs catalog (Olivares AI Business); `docs/trust/README.md` |
| Facility operations and hardware disposal | N-A (customer responsibility) | Customer responsibility: self-hosted software. `docs/trust/reference-architecture.md` |

## MDS: Model Security

Scope note: Olivares AI governs models and model artifacts where the customer has artifacts or provider evidence to admit; closed-weight brokered models cannot have weights signed by Olivares AI and are tracked through supplier posture instead.

| Control area | Posture | Evidence |
|---|---|---|
| Model inventory and versioning | Implemented | `docs/trust/questionnaire-answer-bank.md`; `docs/trust/eu-ai-act-annex-iv.md`; `docs/trust/machine-readable-evidence.md` |
| Signed model admission with Sigstore/cosign | Implemented | Compliance Packs catalog (Olivares AI Business); `docs/RELEASE-VERIFICATION.md`; `docs/trust/soc2-readiness.md`; `docs/trust/questionnaire-answer-bank.md` |
| AIBOM / SPDX 3.0.1 AI Profile | Partial | `docs/trust/machine-readable-evidence.md`; `docs/trust/eu-ai-act-annex-iv.md`; Compliance Packs catalog (Olivares AI Business) |
| Model cards and lifecycle records | Partial | `docs/trust/machine-readable-evidence.md`; `docs/trust/eu-ai-act-annex-iv.md`; `docs/trust/soc2-readiness.md` |
| Guardrails for prompt injection, jailbreak, PII, exfiltration | Partial | Compliance Packs catalog (Olivares AI Business); `docs/trust/questionnaire-answer-bank.md` |
| Human oversight, HITL, and kill switch | Implemented | `docs/trust/agent-safety-case.md`; `docs/trust/questionnaire-answer-bank.md`; `README.md` |
| Agentic safety case | Partial | `docs/trust/agent-safety-case.md` |
