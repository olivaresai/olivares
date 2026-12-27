<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# Third-party penetration testing: program, cadence, remediation

> **Status: no third-party penetration test has been performed, and none is
> contracted.** There is no date for the first one. This document says what the test
> will cover, what customers will receive, and how findings are fixed.

## When a test runs

| Trigger | What runs |
|---|---|
| **First test** | One scoped third-party penetration test of the server. It has no date yet. |
| **Annual** | A full-scope re-test every 12 months after the first test. |
| **Event-driven re-test** | After material architectural change: new authentication surface, multi-tenancy/RLS changes, new network-exposed component, multi-region/HA topology changes, cryptographic custody changes. |
| **Continuous (already running)** | On every change: secret scanning, static analysis (`gosec`) and `govulncheck` on the dependencies that the change touches. On every release: `govulncheck` over the whole product. Every week: the container image is scanned with grype and trivy. These checks do not replace the third-party test. |

## Scope (what the first engagement covers)

1. **External/API surface:** the server REST/gRPC API, authn (setup token,
   opaque bearer tokens, step-up), authz (RBAC, tenant isolation. Postgres RLS
   bypass attempts), rate limiting.
2. **Web console:** the embedded SPA (session handling, XSS/CSRF, IDOR against
   tenant-scoped routes).
3. **Collector path:** mTLS enforcement, plugin boundary (`go-plugin` gRPC),
   attempts to spoof/poison ingest.
4. **Tamper-evidence:** attempts to forge/reorder the audit ledger, checkpoint and
   per-event signature verification, WORM archival manifest chain.
5. **Agentic surfaces:** abuse of governance flows (approval flooding, break-glass
   misuse, kill-switch bypass), aligned to OWASP Agentic Top 10 (ASI01–ASI10) and
   the in-catalog threat model (T1–T15).
6. **License/entitlement:** offline Ed25519 license forgery attempts.

Methodology: gray-box (the source of Olivares AI Community is public), aligned to
OWASP WSTG/ASVS for the web/API surface. Out of scope: customer deployments,
social engineering, physical, volumetric DoS (mirrors `SECURITY.md` scope).

## What customers receive

- **Summary attestation letter** from the testing firm (scope, dates, methodology,
  finding counts by severity, remediation status): shareable under NDA.
- Full technical reports remain internal; specific findings relevant to a
  customer's deployment are disclosed per the coordinated-disclosure policy.
- Re-test confirmation for Critical/High findings.

## Remediation workflow (findings → fixed, on the clock)

Pen-test findings follow **the same published remediation targets as CVEs**
(`SECURITY.md` §Vulnerability remediation targets). They are targets, not an SLA:

| Severity (CVSS v3.1) | Target to a patched, signed release |
|---|---|
| Critical (9.0–10.0) | 7 days |
| High (7.0–8.9) | 14 days |
| Medium (4.0–6.9) | 30 days |
| Low (< 4.0) | next scheduled release |

Per-finding record (template):

```
finding:      <id> — <title>
source:       <firm> engagement <date>, report ref <ref>
severity:     CVSS <score> (<vector>)
component:    <module/path>
status:       open → triaged → fix-in-review → released (<version>) → re-tested
clock:        starts when we confirm the finding; target per table above
disclosure:   GHSA/OSV advisory if the finding affects released artifacts
verification: <test/commit/re-test evidence>
```
