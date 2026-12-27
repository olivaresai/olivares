<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# Single-vendor risk: the viability objection, answered

> One person maintains Olivares AI today. This page answers the question that
> follows: what happens to you if the vendor disappears?

## 1. The AGPL survival guarantee (structural, not contractual)

The core product (core, modules, web console) is **AGPL-3.0-only** (`LICENSING.md`):
the public binary, Olivares AI Community, runs with no license check; the edition is
the build you run (`docs/editions.md`). Olivares AI Engineer and Olivares AI Business
add the capabilities that `docs/editions.md` places above Community; their code is private
and is not in the public repository. A license is both an AGPL *license exception* and the entitlement
to those editions. What changed for a Community server at 1.0 is the entry "Upgrading a
Community server" under 1.0 in `CHANGELOG.md`.

**If you run Olivares AI Community and Olivares AI disappears tomorrow:**

- You already have the complete source of everything you run, and you can build it.
- The license lets you run, patch and fork it, and pay somebody else to maintain it.
  That right does not end with the vendor.
- Nothing stops. Olivares AI Community needs no license key and never calls the vendor.

**If you run a paid edition:**

- Olivares AI Engineer and Olivares AI Business bought online renew a 72-hour lease with
  `licenses.olivares.ai`. If that service disappears, the paid capabilities stop when the
  current lease ends.
- The server, the Community capabilities and your stored data keep working.
- An Olivares AI Enterprise contract can include a license that your server verifies
  locally, without a call to the vendor.

`LICENSING.md` describes each case.

## 2. Escrow, scoped to where it actually applies

Escrow only matters for the private code of the commercial editions. It is **offered on
request in an Olivares AI Enterprise contract**; no escrow agent is contracted today. For
everything under the AGPL, escrow adds nothing (§1).

## 3. You can verify and rebuild what we ship

- Releases are signed (cosign), with SBOM, **SLSA Build L3 (SLSA v1.2) provenance**, OpenVEX, and
  checksums. `scripts/verify-release.sh` verifies the signature, the checksums and the SLSA
  provenance end to end, including an **air-gapped** mode; the SBOM and OpenVEX attestations
  verify against the container image by digest (`cosign verify-attestation`).
- Builds are **reproducible** (`task build:repro`: two builds, identical SHA-256),
  so a third party can confirm the binary matches the source you'd be maintaining.
- A single static Go binary on a conventional stack (Go, Postgres/SQLite,
  React): the maintenance market for these skills is as deep as it gets.

## 4. What depends on the vendor

You run the server and its stores. No request of yours passes through the vendor, and
there is no mandatory telemetry. Olivares AI Community makes no call to the vendor and has
no remote kill switch. A paid edition bought online calls `licenses.olivares.ai` to
activate and to renew its lease (§1). Everything else that leaves your network is what you
configure: calls to your model APIs, the SIEM and webhook outputs that you set, and an
external embedding provider if you add one.
Data is in standard stores (SQLite/Postgres) with documented schema and
migrations, and exports in open formats (JSON, CSV, OSCAL, CycloneDX, SPDX, CEF/
syslog/OTLP/OCSF): exit was designed in, not bolted on.

## 5. Continuity engineering (the bus-factor mitigations that exist today)

- **The repository holds what another team needs to continue:** the architecture
  documents (`docs/`), how to contribute (`CONTRIBUTING.md`) and how decisions are made
  (`GOVERNANCE.md`).
- **Quality gates are automated** (lint/SPDX/license-boundary/build/test, vuln +
  secret scanning, reproducible release pipeline): continuity does not depend on
  one person's memory of how to ship safely.
- **Public process:** vulnerability remediation targets, advisories (GHSA→OSV) and
  coordinated disclosure, all published and survivable.

## 6. What we will not pretend

- The bus factor **is 1**. There is no 24×7 team and no SLA, and the support policy says
  so (`SUPPORT.md`).
- A larger company can spend more on integrations. What §1–§4 give you is software that
  keeps working and that others can maintain. For the paid capabilities, read §1 first.
