<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# Public Roadmap

> **Direction, not a commitment.** This roadmap describes the direction of Olivares AI over the next 12 months without invented delivery dates or binding commitments. Priorities may change as the product, open standards, and user evidence evolve. An item is factual and shipped only when it appears in [`CHANGELOG.md`](../CHANGELOG.md).

This document is the repository companion to [https://olivares.ai/roadmap](https://olivares.ai/roadmap). Both surfaces follow the same rule: roadmap status expresses direction, while [`CHANGELOG.md`](../CHANGELOG.md) is the factual record of published releases.

## Current Stable Line (`1.x`)

Olivares AI is on the **current GA stable line (`1.x`)**. Security fixes and maintenance patches land on `main` and ship as signed `1.x` maintenance releases (see [`CHANGELOG.md`](../CHANGELOG.md) for published releases and [`SECURITY.md`](../SECURITY.md) for supported versions and vulnerability reporting).

Olivares AI is built on a single open-source core:

- **Olivares AI Community (`AGPL-3.0-only`):** The open-source server, engine, and browser console for running official AI coding tools and local models on a Linux host, with no per-user seat limits. Every edition includes the same trust floor: OS-level session confinement on Linux, user approvals, emergency stop with dual-person recovery, and a hash-chained, Ed25519-signed audit record verifiable with `olivares audit verify`.
- **SDK, connectors, and client libraries (`Apache-2.0`):** Permissively licensed interfaces and open connectors for extending Olivares AI without copyleft friction.
- **Olivares AI Engineer and Business (commercial editions), plus Enterprise (by contract):** Additional team, organization, identity, oversight, compliance evidence, and fleet capabilities built on top of Community on the same server, also with no per-user seat limits in self-hosted editions.

## Next 12 Months: Planned Focus Areas (`1.x`)

Over the next 12 months, development focuses on stability, platform depth, and open-ecosystem growth across the following areas:

### 1. Go Toolchain Updates and Platform Maintenance

- Track supported Go toolchain releases and maintain Node.js and web console dependencies with timely security updates.
- Maintain Linux session confinement profiles (AppArmor, SELinux, seccomp, Landlock, and Linux user/network namespaces) across supported Linux distributions.
- Keep native packaging (`.deb`, `.rpm`, `.apk`), multi-arch container images, and Olivares AI Server images aligned on synchronized releases.
- Adopt signed release tags (`git tag -s`) for upcoming releases alongside existing Sigstore keyless artifact signing, and continue strengthening OpenSSF Best Practices compliance.

### 2. PostgreSQL Performance and Connection Pooling

- Improve PostgreSQL query performance, indexing, and connection pooling behavior under concurrent multi-session and multi-department workloads.
- Harden schema migration, backup, and clean-host restore workflows across both SQLite (single-node) and PostgreSQL deployments.

### 3. Governance and Policy Depth

- Deepen managed policy workflows, deny-closed enforcement coverage, and review tooling across supported AI tools and MCP servers.
- Advance live agent-identity federation from operator-declared read-only rules toward live integration with generally available hyperscaler agent-identity registries.
- Connect real session sources for evaluation sampling and ordered history sources for faithful sandbox replay.
- Continue refining compliance evidence mapping across established framework catalogs, keeping the strict boundary that Olivares AI produces verifiable evidence rather than formal certification.

### 4. Observability and Integrations

- Expand the open connector ecosystem through the Apache-2.0 SDK while keeping every catalog entry tied to verifiable source evidence.
- Broaden coverage and integration depth for official AI coding tools and agents from the ACP Registry.
- Improve operational telemetry, OTLP/SIEM export workflows, and diagnostic tooling for self-hosted operators.

### 5. Accessibility, Internationalization, and Contributor Experience

- Maintain WCAG 2.2 AA accessibility and multi-language console and documentation quality.
- Improve contributor onboarding, automated test coverage, and public architecture documentation.

## Exploring (No Committed Scope or Timeline)

The following directions are under consideration, consistent with [https://olivares.ai/roadmap](https://olivares.ai/roadmap), with no committed scope or schedule:

- **Server-executed fine-tuning jobs:** Olivares AI Engineer records owned models, datasets, fine-tune jobs, and inference deployments; running model training directly on the server is being explored and is not available today.
- **Formal assurance and certification:** SOC 2 Type II and ISO 27001 are planned; ISO/IEC 42001 remains readiness-mapped and not certified unless a formal engagement begins.
- **Broader connector coverage:** Continuing to expand open source and destination connectors through the Apache-2.0 SDK.

## Explicit Non-Goals (Next 12 Months)

To keep the product focused and predictable, Olivares AI explicitly does **not** intend to pursue the following over the next 12 months:

- **No desktop client or workstation agent installation:** End users access Olivares AI through a browser. We do not intend to require installing client software on user desktops.
- **No re-implementation or forks of vendor AI tools:** Olivares AI runs official vendor tools unmodified and preserves their sign-in flows. We do not intend to build a proprietary replacement for those tools.
- **No mandatory telemetry or cloud lock-in in Community:** Olivares AI Community has no mandatory telemetry and makes no outbound calls to Olivares AI. We will not add required phone-home telemetry to Community.
- **No per-user seat limits in self-hosted editions:** Self-hosted editions differ by capability, never by how many people use the server.
- **No general-purpose network firewall replacement:** Which external network addresses a session may reach remains the responsibility of the organization's own router, firewall, DNS, and Linux networking. Olivares AI focuses on isolating sessions from the host itself, its local link, and stored server secrets.
- **No AI token resale or usage billing:** Organizations connect their own vendor accounts, API keys, and local models. Olivares AI does not resell or bill AI provider usage.
- **No binding delivery dates or unverified security claims:** Roadmap entries are not delivery promises, and readiness or evidence mappings are never represented as third-party certifications.

## How Priorities Change and How to Participate

Olivares AI is currently maintainer-led. Technical direction, release scope, and prioritization decisions follow the process documented in [`.github/GOVERNANCE.md`](../.github/GOVERNANCE.md).

- **Feature proposals and bug reports:** Open an issue on [GitHub Issues](https://github.com/olivaresai/olivares/issues) or join [GitHub Discussions](https://github.com/olivaresai/olivares/discussions).
- **Security vulnerabilities:** Report security issues privately by following [`SECURITY.md`](../SECURITY.md). Do not open public issues for suspected vulnerabilities.
- **Shipped changes:** Review [`CHANGELOG.md`](../CHANGELOG.md) and [GitHub Releases](https://github.com/olivaresai/olivares/releases) for the factual record of released work.
- **Web roadmap:** See [https://olivares.ai/roadmap](https://olivares.ai/roadmap) for the live public direction summary.
