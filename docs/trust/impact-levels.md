<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# DoD Impact Levels: where self-hosted Olivares AI fits

> **Status: informational mapping, NOT a DoD Provisional Authorization and NOT an accreditation.**
> Impact Levels categorize **cloud service offerings** for DoD use; they are defined by the DISA
> Cloud Computing SRG family. Primary source re-read on **2026-07-09**: *Cloud Computing Mission
> Owner SRG — Overview*, DISA, **30 January 2025** (DoD Cyber Exchange, dl.dod.cyber.mil / DCCS
> library). Olivares AI is not a cloud service offering: it is software the Mission Owner installs
> and operates inside an environment that already has its authorization. So the question
> this page answers is: **what does the product bring to a system that must live at each IL, and
> what necessarily comes from the environment instead.**

## The Impact Levels as the SRG actually defines them (verbatim, 2025 edition)

The 2025 SRG restructure categorizes information into **Impact Levels 2, 4, 5 and 6**: §3.3.3,
*Choosing the Information Impact Level*:

- **IL2**: *"Non-Controlled Unclassified Information"*
- **IL4**: *"Controlled Unclassified Information"* (CUI)
- **IL5**: *"Controlled Unclassified Information requiring additional protection, including
  Unclassified National Security Systems (NSSs)"*
- **IL6**: *"Classified Information up to Secret"*

**There is no IL3** (and no IL1 for commercial CSOs): the January 2025 Mission Owner SRG contains
zero occurrences of "IL3": the historical level 3 was folded into today's IL4 years ago. Any
vendor material speaking of "IL3 support" is out of date. The 2025 updates also removed the old
"IL5 (non-NSS)" option: IL5 is the unclassified-NSS/CUI-plus level, full stop.

## What Olivares AI contributes per IL, and what is the environment's job

The pattern to internalize: **the product inherits the environment's IL; it never confers one.**
What it adds is the AI-governance control set inside that boundary
(see [dod-zero-trust-mapping.md](./dod-zero-trust-mapping.md) for the capability detail).

| IL | What the deployment looks like | What the product verifiably brings | What ONLY the environment can bring |
|---|---|---|---|
| IL2 | Self-host in any DoD-fit cloud/on-prem enclave | Full product; TLS-on defaults, audit ledger, scoping | Hosting authorization, CSSP monitoring |
| IL4 | Self-host inside an IL4-authorized environment | Everything above **plus** the FIPS build variant (below) and the STIG-hardened image (Olivares AI Business), and for CUI, DLP rules and document access references that travel with content into retrieval (Olivares AI Engineer) | The IL4 PA of the hosting CSO/enclave, CAP connectivity, incident reporting chain |
| IL5 | Self-host inside an IL5 environment (unclassified NSS) | Same binary/controls; personnel-independent evidence (audit chain; SIEM push in Olivares AI Business); credential-by-reference so secrets stay in the environment's approved store (`core/secret`) | U.S.-persons staffing rules the SRG sets for IL5 (control parameter PS-3(4): *"Users: U.S. citizens, U.S. nationals, or U.S. persons"*), NSS categorization, environment PA |
| IL6 | **Air-gapped / disconnected self-host**: the case this product was shaped for | Single static binary that can run with **no outbound call**: Olivares AI Community makes no call to Olivares AI, and an Olivares AI Enterprise contract can include a license that needs no call. Updates as **signed offline bundles**, installed under an Olivares AI Enterprise contract: the trust is in the signature, checked offline, and not in the transport. `olivares upgrade --bundle --check` verifies a bundle in every edition. The documentation is Markdown in the public repository, to carry in with the release. Deny-by-default egress for sandbox runs (Olivares AI Engineer) | SIPRNet connectivity/accreditation, classified handling, physical/personnel security, everything SECRET actually means |

Olivares AI Engineer and Olivares AI Business bought online do not fit a disconnected network: they activate their
license and renew a 72-hour lease with `licenses.olivares.ai`. Olivares AI Business includes what is in
Olivares AI Engineer ([Editions](../editions.md)).

## FIPS 140-3: the exact, current claim (re-verified 2026-12-23)

IL4+ expects FIPS-validated cryptography operating in FIPS mode. The FIPS variant is part of
Olivares AI Business and pins the module of CMVP certificate 5247 (`GOFIPS140=v1.0.0`). Our claim is
precise and deliberately narrow ([SCP-09](../SCP-09-FIPS-STIG.md)):

- The FIPS image builds with **`GOFIPS140=v1.0.0`**: the Go Cryptographic Module v1.0.0,
  **CMVP certificate 5247: FIPS 140-3, overall Level 1, status ACTIVE** (validated 2026-04-27,
  vendor Geomys, sunset 2031-04-26). Checked on the CMVP certificate page on 2026-12-23.
- The build does **not** use the newer `v1.26.0` module. That module is validated too, since
  2026-11-13 (**CMVP certificate 5581**: FIPS 140-3, overall Level 1, status ACTIVE, sunset
  2031-11-12). While the build pins `v1.0.0`, our claim is certificate 5247 only.
- Context every assessor should know: **since 2026-09-22 all FIPS 140-2 certificates are on the
  CMVP Historical List** (NIST FIPS 140-3 Transition Effort page: *"All FIPS 140-2 certificates are
  placed on the Historical List"*). On 2026-12-23 the CMVP search listed no active FIPS 140-2
  certificate. Agencies can keep historical modules *"for existing systems"* and should not put
  them in new ones. Olivares AI's FIPS variant is on a **140-3** certificate, so this does not
  change our claim.
- Notes: Level 1 (software module), not Level 2+; the FIPS build is a **separate,
  opt-in artifact**, not the default binary; FIPS mode covers the Go crypto the binary performs,
  not crypto done by external systems it talks to.

## STIG posture: what exists and what does not

- Olivares AI Business includes a hardened image variant, and the OpenSCAP scan and tailoring that
  evaluate it ([SCP-09](../SCP-09-FIPS-STIG.md)), so the hardening is **evaluated, not asserted**.
- **No product-specific STIG exists** for Olivares AI (DISA writes STIGs; vendors don't
  self-issue). What we provide: container/GPOS-baseline hardening plus the OpenSCAP evidence
  trail an ISSM can review. Calling this "STIG-compliant" without that nuance would overclaim;
  we don't.

## Declared out of scope (so nobody has to ask)

- **FedRAMP ATO / Marketplace**: see [fedramp-ready-posture.md](./fedramp-ready-posture.md):
  today's self-hosted product is *"entirely outside the scope of FedRAMP"* (FRR-MAS) by
  definition, and no authorization of any future cloud offering is claimed or pending.
- **Link-16 / MIL-STD tactical data links**: out of scope, permanently, as a claim: fielding
  those requires government test/certification regimes (spectrum/EMC certification via the
  cognizant program office and NTIA equipment authorization: processes that bind the *system*,
  including software, not just radios). Olivares AI governs IP-based AI estates; it has no MIL-STD
  data-link stack and will not pretend one via a connector.
- **"Satellite integration" (Starlink/pLEO/private 5G)**: these are **IP transport** under the
  product; there is nothing satellite-specific to integrate. What matters operationally (
  disconnected, denied, intermittent, limited bandwidth) is DDIL engineering: local-first
  operation, offline queues, reconciliation. We market DDIL behavior, not satellite logos.
- **IL6 accreditation itself**: we supply the air-gap-fit software above; the accreditation
  belongs to the deploying program.

*Primary sources. Read on 2026-07-09: DISA Cloud Computing Mission Owner SRG Overview (30 Jan 2025)
via the DoD Cyber Exchange DCCS library; FedRAMP FRR-MAS. Read on 2026-12-23: NIST CMVP certificates
5247 and 5581, the CMVP module search and the FIPS 140-3 Transition Effort page (csrc.nist.gov,
updated 2026-04-13); the FIPS 140-3 page of the Go project (go.dev/doc/security/fips140), which names
the certificate of each module version.*
