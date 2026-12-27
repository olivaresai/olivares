<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# Cloud Controls Matrix v4: Self-assessment

> **Status:** Self-assessment as of 2026-07-06. NOT submitted to CSA STAR Registry. This document contains Olivares AI's self-assessment in its own words: the CSA questionnaire is proprietary and not reproduced here.

This is a buyer due-diligence artifact for a self-hosted product. It is not a
certification, audit opinion, or external attestation.

## A&A: Audit & Assurance

Scope note: Olivares AI supplies the audit-evidence substrate inside customer-operated deployments; independent assurance programs and buyer audit scheduling remain organizational activities.

| Control area | Posture | Evidence |
|---|---|---|
| Tamper-evident audit evidence substrate | Implemented | Compliance Packs catalog (Olivares AI Business); `docs/SECURITY-HARDENING.md`; `docs/trust/machine-readable-evidence.md` |
| Machine-readable control status and evidence packages | Implemented | `docs/trust/machine-readable-evidence.md` |
| External assurance / CSA STAR submission | Not submitted, no date | `docs/trust/README.md`; `docs/trust/csa-star-ai-readiness.md` |

## AIS: Application & Interface Security

Scope note: The engine and embedded console are self-hosted; customers operate the ingress, WAF, TLS termination choices beyond the engine, and any edge rate limits.

| Control area | Posture | Evidence |
|---|---|---|
| Secure application/API defaults | Implemented | `docs/SECURITY-HARDENING.md` |
| Agent/application guardrail detection and red-team coverage | Partial | Compliance Packs catalog (Olivares AI Business); `docs/trust/penetration-testing.md` |
| Anonymous login/setup edge protection | Partial | `docs/SECURITY-HARDENING.md` |

## BCR: Business Continuity & Resilience

Scope note: Olivares AI ships backup/restore tooling and DR verification guidance; customers schedule backups, store bundles off-site, run drills, and operate HA infrastructure.

| Control area | Posture | Evidence |
|---|---|---|
| Verified DR bundle and continuity checks | Implemented | `docs/DR-RUNBOOK.md` |
| RPO/RTO tiers and restore procedure | Partial | `docs/DR-RUNBOOK.md`; `docs/trust/reference-architecture.md` |
| Customer backup cadence and crisis-management process | N-A (customer responsibility) | Customer responsibility in self-hosted deployments; `docs/DR-RUNBOOK.md`; Compliance Packs catalog (Olivares AI Business) |

## CCC: Change Control & Configuration

Scope note: Olivares AI controls its source, build, release, and product change features; customers control deployment configuration, rollout approval, and environment drift.

| Control area | Posture | Evidence |
|---|---|---|
| Secure default configuration | Implemented | `docs/SECURITY-HARDENING.md`; Compliance Packs catalog (Olivares AI Business) |
| Change/deploy ledger and online migration posture | Partial | Compliance Packs catalog (Olivares AI Business); `docs/trust/soc2-readiness.md` |
| Signed release and artifact verification contract | Partial | `docs/RELEASE-VERIFICATION.md` |

## CEK: Cryptography, Encryption & Key Management

Scope note: The product provides transport encryption, signing, and key-custody seams; at-rest encryption and many key-management procedures depend on the customer deployment.

| Control area | Posture | Evidence |
|---|---|---|
| TLS/mTLS and authenticated local plugin channel posture | Implemented | `docs/SECURITY-HARDENING.md`; `docs/trust/reference-architecture.md` |
| At-rest encryption | Partial | `docs/SECURITY-HARDENING.md`; `docs/trust/reference-architecture.md` |
| Offline license-signing and DR key custody model | Partial | `LICENSING.md`; `docs/DR-RUNBOOK.md` |

## DSP: Data Security & Privacy

Scope note: The server minimizes what it stores and produces privacy evidence; customers remain controllers/operators for production data, legal bases, notices, and data-subject workflows.

| Control area | Posture | Evidence |
|---|---|---|
| Data minimization and redaction | Implemented | `docs/trust/reference-architecture.md`; `docs/trust/questionnaire-answer-bank.md`; `docs/SECURITY-HARDENING.md` |
| PII/sensitivity discovery and DLP posture | Implemented | Compliance Packs catalog (Olivares AI Business); `README.md` |
| Residency, retention, legal hold, and erasure support | Partial | `docs/trust/questionnaire-answer-bank.md`; `cmd/olivares/wire_noenterprise.go`; `docs/trust/reference-architecture.md` |

## GRC: Governance, Risk & Compliance

Scope note: Olivares AI provides framework catalogs, risk classifications, and evidence exports; certification decisions, statements of applicability, and buyer governance ownership remain organizational.

| Control area | Posture | Evidence |
|---|---|---|
| Versioned framework catalog and the rule on claims | Implemented | Compliance Packs catalog (Olivares AI Business); `docs/trust/README.md`; `docs/trust/machine-readable-evidence.md` |
| Compliance APIs, gaps, and evidence exports | Implemented | `docs/trust/machine-readable-evidence.md`; `README.md` |
| Formal certifications and attestations | Not started, no date | `docs/trust/README.md` |

## HRS: Human Resources

Scope note: For customer deployments, personnel screening, onboarding, offboarding, and training are customer controls; Olivares AI also discloses its current single-maintainer vendor posture.

| Control area | Posture | Evidence |
|---|---|---|
| Customer HR security controls for operators and users | N-A (customer responsibility) | Self-hosted software; Compliance Packs catalog (Olivares AI Business); `docs/trust/soc2-readiness.md` |
| Olivares AI vendor personnel maturity | Partial | `docs/trust/questionnaire-answer-bank.md`; `docs/trust/vendor-viability.md` |
| Formal people-control evidence | Not started, no date | `docs/trust/soc2-readiness.md`; `docs/trust/iso-27001-readiness.md` |

## IAM: Identity & Access Management

Scope note: Olivares AI enforces product RBAC and tenant isolation and integrates with customer IdPs; customers own identity source accuracy, MFA policy, and endpoint login posture.

| Control area | Posture | Evidence |
|---|---|---|
| RBAC, tenant isolation, and access observability | Implemented | `docs/SECURITY-HARDENING.md`; Compliance Packs catalog (Olivares AI Business); `README.md` |
| SSO (Olivares AI Business) and the multi-IdP boundary (Olivares AI Business: Identity & Scale) | Partial | [Editions](../editions.md); `LICENSING.md`; `cmd/olivares/wire_noenterprise.go` |
| User accounts (no cap in any edition) | Implemented | `LICENSING.md`; `core/auth/seatcap.go`; `cmd/olivares/wire_noenterprise.go` |

## IPY: Interoperability & Portability

Scope note: Olivares AI exports evidence and operational data in open formats; portability of customer AI workloads, cloud infrastructure, or model providers is a deployment architecture responsibility.

| Control area | Posture | Evidence |
|---|---|---|
| Open evidence and telemetry export formats | Implemented | `docs/trust/machine-readable-evidence.md`; `docs/trust/vendor-viability.md` |
| Product source and rebuild portability | Implemented | `docs/trust/vendor-viability.md`; `README.md` |
| Customer AI workload/provider portability | N-A (customer responsibility) | Self-hosted deployment architecture; Compliance Packs catalog (Olivares AI Business) |

## IVS: Infrastructure & Virtualization Security

Scope note: Olivares AI secures the server process, tenant boundary, and deployment defaults; host, hypervisor, Kubernetes, and network-layer hardening belong to the customer environment.

| Control area | Posture | Evidence |
|---|---|---|
| Server trust zones and tenant isolation | Implemented | `docs/trust/reference-architecture.md`; `docs/SECURITY-HARDENING.md` |
| Secure factory posture | Implemented | `docs/SECURITY-HARDENING.md`; `docs/trust/reference-architecture.md` |
| Host, hypervisor, and cluster hardening | N-A (customer responsibility) | Self-hosted infrastructure; Compliance Packs catalog (Olivares AI Business) |

## LOG: Logging & Monitoring

Scope note: Olivares AI produces and protects product and AI-estate logs inside the customer deployment; customers operate SIEM retention, alert routing, and SOC workflows.

| Control area | Posture | Evidence |
|---|---|---|
| Append-only signed audit ledger | Implemented | `docs/SECURITY-HARDENING.md`; Compliance Packs catalog (Olivares AI Business); `docs/trust/reference-architecture.md` |
| WORM/SIEM export and posture export | Implemented | `docs/trust/reference-architecture.md`; `docs/trust/questionnaire-answer-bank.md` |
| Evidence-read auditing and continuous validation | Implemented | `docs/trust/machine-readable-evidence.md` |

## SEF: Security Incident Management & Forensics

Scope note: The product supplies vulnerability disclosure, forensic reconstruction, and evidence export; customer incident command, notification decisions, and regulator reporting are customer-owned.

| Control area | Posture | Evidence |
|---|---|---|
| Vulnerability disclosure and remediation process | Partial | `SECURITY.md` |
| Forensic timeline and incident evidence | Implemented | Compliance Packs catalog (Olivares AI Business); `docs/SECURITY-HARDENING.md`; `docs/trust/questionnaire-answer-bank.md` |
| Third-party penetration test program | Not started, no date | `docs/trust/penetration-testing.md` |

## STA: Supply Chain Management & Transparency

Scope note: Olivares AI controls its release, license, and component transparency; customers control admission policy, registry mirroring, and approval of deployed artifacts.

| Control area | Posture | Evidence |
|---|---|---|
| Release artifacts, SBOM, VEX, SLSA, and verification | Partial | `docs/RELEASE-VERIFICATION.md` |
| Open-core licensing and connector boundary transparency | Implemented | `README.md`; `LICENSING.md`; `cmd/olivares/wire_noenterprise.go` |
| Model/provider supply-chain evidence hooks | Partial | Compliance Packs catalog (Olivares AI Business); `docs/trust/questionnaire-answer-bank.md` |

## TVM: Threat & Vulnerability Management

Scope note: Olivares AI maintains its vulnerability program and threat model; customers remain responsible for scanning and patching their operating systems, clusters, databases, endpoints, and ingress.

| Control area | Posture | Evidence |
|---|---|---|
| Threat model and hardening verification | Implemented | `docs/SECURITY-HARDENING.md` |
| Dependency and release vulnerability handling | Partial | `SECURITY.md`; `docs/SECURITY-HARDENING.md`; Compliance Packs catalog (Olivares AI Business) |
| External penetration testing | Not started, no date | `docs/trust/penetration-testing.md` |

## UEM: Universal Endpoint Management

Scope note: Olivares AI is not an endpoint-management platform and does not manage customer laptops, mobile devices, EDR posture, or MDM enrollment.

| Control area | Posture | Evidence |
|---|---|---|
| Endpoint/device fleet management | N-A (customer responsibility) | Customer responsibility: self-hosted software. Compliance Packs catalog (Olivares AI Business); `docs/trust/reference-architecture.md` |
| Device posture enforcement for operators | N-A (customer responsibility) | Customer responsibility: self-hosted software. Product IAM integrates with customer identity controls; `README.md` |

## DCS: Datacenter Security

Scope note: Olivares AI does not operate the datacenter or cloud region for self-hosted deployments; physical and environmental controls belong to the customer or their infrastructure provider.

| Control area | Posture | Evidence |
|---|---|---|
| Physical datacenter security | N-A (customer responsibility) | Customer responsibility: self-hosted software. Compliance Packs catalog (Olivares AI Business); `docs/trust/README.md` |
| Environmental controls and physical media handling | N-A (customer responsibility) | Customer responsibility: self-hosted software. The product runs inside the customer perimeter; `docs/trust/reference-architecture.md` |
