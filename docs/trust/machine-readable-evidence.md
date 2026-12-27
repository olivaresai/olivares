<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# Machine-readable evidence (FedRAMP-20x-style, without the FedRAMP claim)

> FedRAMP 20x's durable idea (verified against fedramp.gov on 2026-06-12) is
> that security evidence should be **machine-readable, continuously validatable,
> and programmatically accessible** (Key Security Indicators as JSON; the
> Authorization Data Sharing standard requires providers to share authorization
> data "in both human-readable and machine-readable formats" with "documented
> programmatic access"). We adopt that model for **commercial buyers**.
>
> **What we are NOT claiming:** any FedRAMP status. On 2026-07-09, 20x was in Phase 3
> ([fedramp-ready-posture.md](./fedramp-ready-posture.md)), and, decisively,
> FedRAMP's *Minimum Assessment Scope* places software "delivered separately for
> installation on agency systems and not operated in a shared responsibility
> model … **entirely outside the scope of FedRAMP**". A self-hosted Olivares AI
> deployment is that case. FedRAMP/ATO pursuit remains explicitly out of the
> roadmap. A managed (SaaS) offering would change the scope analysis; there is none.

## The evidence API surface (pull this, don't read prose)

All endpoints are tenant-scoped, RBAC-gated, and the sensitive reads are
themselves audited (reading evidence leaves evidence).

The `/v1/m/compliance` routes, the AIBOM, the GPAI supplier posture and the posture export
are in Olivares AI Business. The model card, the signed-admission verdicts and the
least-privilege drift are in Olivares AI Engineer. Below its edition a route refuses and
names the edition. The release-side evidence below is published with each Olivares AI
Community release. `olivares audit verify` for the signed record is in every edition.
[Editions](../editions.md) places each one.

| Evidence | Endpoint | Formats |
|---|---|---|
| Framework catalogs (version-pinned, with disclaimers) | `GET /v1/m/compliance/frameworks` | JSON |
| Live control status / gap analysis per framework | `GET /v1/m/compliance/frameworks/{id}/status` · `…/gaps` | JSON |
| Posture summary | `GET /v1/m/compliance/summary` | JSON, CSV |
| Sealed evidence packages (append-only, ledger-anchored) | `GET /v1/m/compliance/evidence/{id}/export` | JSON, CSV, **OSCAL** (NIST 1.1.3) |
| Regulatory calendar (dates as data: source + verified-on + status) | `GET /v1/m/compliance/calendar` | JSON |
| ICT-risk register (DORA-shaped, self-audited read) | `GET /v1/m/compliance/dora` | JSON |
| Risk classifications | `GET /v1/m/compliance/risk` | JSON |
| Residency attestation | `GET /v1/m/compliance/residency` | JSON |
| Model AIBOM (sealed) / SPDX AI profile | `GET /v1/m/models/owned-models/{id}/aibom` | CycloneDX 1.6; `?format=spdx` → SPDX 3.0.1 JSON-LD |
| Model card | `GET /v1/m/models/owned-models/{id}/model-card` | JSON; `?format=md` |
| Signed-admission verdicts | `GET /v1/m/models/model-admissions` | JSON |
| GPAI supplier posture (operator-verified) | `GET /v1/m/models/gpai-posture` | JSON |
| Inventory/posture export (for external governance tools; Olivares AI Business) | `GET /v1/m/posture/export` | JSON |
| Least-privilege drift | `GET /v1/m/accessmap/drift` | JSON |

Release-side machine-readable evidence (per release):
SBOM (SPDX, in-toto attestation) · OpenVEX · SLSA Build L3 (SLSA v1.2) provenance ·
cosign signatures · checksums. `scripts/verify-release.sh` (keyless or air-gapped modes) verifies
the signature, the checksums and the SLSA provenance; the SBOM and OpenVEX attestations verify
against the container image by digest (`cosign verify-attestation`; `docs/RELEASE-VERIFICATION.md`).

## Continuous-validation pattern (KSI-style)

A buyer's GRC pipeline can poll the status endpoints and alert on regression:
the same loop 20x KSIs formalize. Suggested minimal probe set: framework `status`
(per framework you care about), `drift` (least privilege), ledger verify, release
verification on upgrade. The product's own rules on claims guarantee the signal is
meaningful: operational capabilities report only against **real tenant evidence**;
design-only evidence reports `by_design`, never `satisfied`.

> Olivares AI does not pursue a FedRAMP authorization: software that you install and operate
> yourself is outside its scope ([fedramp-ready-posture.md](./fedramp-ready-posture.md)).
