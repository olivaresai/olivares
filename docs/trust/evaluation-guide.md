<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# Evaluation guide: proof of value in 10 business days

Edition placement: `olivares audit verify` proves your own record intact in every edition, and `olivares dr backup` is in every edition. Export of the record, SIEM push, tree proofs (`olivares audit tree verify`, `olivares audit tree prove`), directory archives and external archive verification are Olivares AI Business. The access map and the findings are Olivares AI Engineer. See [edition placement](../editions.md).

> For platform engineering, security and compliance teams evaluating Olivares AI.
> Every step runs against the real binary serving real data. The demo estate is
> synthetic; the engine, the enforcement and the audit trail are not.

## Prerequisites

| Requirement | Detail |
|---|---|
| Hardware | 2 CPU cores, 4 GB RAM (evaluation; production sizing in `docs/SIZING-AND-CAPACITY.md`) |
| OS | Linux amd64 or arm64 |
| Go | 1.27.5 or later (build from source) |
| Task | [taskfile.dev](https://taskfile.dev) (the build runner) |
| pnpm | for the embedded web console build |

For steps 1.3 and 1.4: `cosign` and `slsa-verifier`. Without `slsa-verifier`,
`scripts/verify-release.sh` stops with an error at its provenance step unless you pass
`--no-provenance`. Optional: Docker (container path), Postgres (HA topology evaluation,
Olivares AI Business).

---

## Phase 1: Day 1-2: Deploy and verify supply chain

Build from source, boot the demo estate, and confirm that the supply chain is
verifiable before anything else. If the binary does not boot or the signatures do
not check, stop here.

| # | Criterion | Action | Expected result | Reference |
|---|---|---|---|---|
| 1.1 | Build from source | `task build` | Binary appears at `./bin/olivares`; exit 0 | [Development setup](../../.github/CONTRIBUTING.md#development-setup) |
| 1.2 | Boot the demo estate | `./bin/olivares serve --seed-demo --insecure --listen 127.0.0.1:8901 --grpc-listen 127.0.0.1:8902 --data-dir "$(mktemp -d)"` | `=== DEMO MODE (SYNTHETIC DATA) ===` banner with the public demo credentials; console at `http://127.0.0.1:8901` (loopback-only; `--insecure` turns TLS off, demo only, refused on non-loopback addresses) | [Development setup](../../.github/CONTRIBUTING.md#development-setup) |
| 1.2b | Secure first run (no demo) | `./bin/olivares quickstart` | TLS on at the printed URL (default `https://127.0.0.1:8443`), **one-time setup token** printed, no default credentials: this is the credential-free-first-run property; it belongs to a fresh estate, not the seeded demo | [Development setup](../../.github/CONTRIBUTING.md#development-setup) |
| 1.3 | Verify cosign signature | `scripts/verify-release.sh --source-tag <tag>` | For release <!-- release -->1.0.6<!-- /release -->, steps 1/2/5 pass (signature, checksums, SLSA provenance; the final banner omits SBOM/VEX; without `slsa-verifier`, step 5 stops with an error) and steps 3/4 print "(skipped: no *.sbom.sigstore.json present)" / "(skipped: no *.vex.sigstore.json present)": the one SBOM and OpenVEX attest to the container image by digest, not per archive; the next row verifies them. | [RELEASE-VERIFICATION.md](../RELEASE-VERIFICATION.md) |
| 1.4 | Check SBOM attestation | Parse `olivares.spdx.sbom.json`; verify its attestation on the image with `cosign verify-attestation --type spdxjson`, the OpenVEX `olivares.vex.openvex.json` the same way with `--type openvex` | One SPDX SBOM (`olivares.spdx.sbom.json`), present and parseable; its attestation and the OpenVEX attestation verify against the image | [RELEASE-VERIFICATION.md](../RELEASE-VERIFICATION.md) |
| 1.5 | Inspect security.txt | `curl -fsSL https://olivares.ai/.well-known/security.txt` (this repo's copy: `docs-site/public/.well-known/security.txt`, a docs-site asset that the engine does not serve; the apex is served by the web site) | RFC 9116-valid `security.txt` with contact, expiry and policy fields; consistency with `SECURITY.md` is CI-checked by `scripts/check-security-txt.sh` | [SECURITY.md](../../SECURITY.md) |
| 1.6 | FIPS build (optional) | `GOFIPS140=v1.0.0 task build` | Binary boots with FIPS module loaded (CMVP cert 5247, Level 1); `olivares version` prints `fips140=on`. The packaged FIPS build is Olivares AI Business | [SCP-09-FIPS-STIG.md](../SCP-09-FIPS-STIG.md) |

**Pass/fail:** the binary builds, boots with TLS and no default credentials, and
the supply-chain artifacts verify offline.

---

## Phase 2: Day 3-6: Governance loop

Walk through the observe-map-govern-audit cycle end to end, first on the demo estate and
then on your own sources. The binary that you built from this repository is Olivares AI
Community, and it refuses a step that names Olivares AI Engineer or Olivares AI Business.
Those steps need the licensed build and a license of that edition.

| # | Criterion | Action | Expected result | Reference |
|---|---|---|---|---|
| 2.1 | Explore the access map (Olivares AI Engineer) | Open the console, navigate to the access map | Permitted-vs-observed drift visible: the demo estate seeds 20 nodes, 13 edges and 8 unexpected accesses in the drift panel | [Architecture](../ARCHITECTURE.md) |
| 2.2 | Write a Cedar deny policy (Olivares AI Business) | Create a `forbid` policy via the console or `POST /v1/m/governance/policies` (`PUT /policies/{id}` is update, not create) | The denied tool returns 403 on the next governed request; the deny event appears in the audit ledger | [Cedar policies how-to](../../docs-site/src/content/docs/how-to/cookbook/deny-closed-policies.md) |
| 2.3 | Configure Claude Code hooks PEP | Wire a `PreToolUse` hook pointing at the engine (the reference has the steps) | Hook fires deny on a configured tool; the governed session shows the block in the console | [Claude Code hooks](../../docs-site/src/content/docs/how-to/connectors/claude-code-hooks-pep.md) |
| 2.4 | Trigger HITL approval flow | Submit a request that hits a `require_approval` policy | Approval request visible in the console; approve/deny completes the flow; the decision is hash-chained in the ledger | [HITL approvals](../../docs-site/src/content/docs/how-to/cookbook/hitl-approvals.md) |
| 2.5 | Test the kill switch | As an administrator, open **Kill switch** in the console and select **Stop all agents** | Every governed session ends and every agent action is refused. Starting again needs the approval of two other administrators: create both accounts before you start | [Kill switch drill](../../docs-site/src/content/docs/how-to/cookbook/kill-switch-drill.md) |
| 2.6 | Export audit ledger (Olivares AI Business) | `olivares audit export --tenant <tenant-id> --format cef` (`--tenant` is required; add `--data-dir` when the estate does not use the default data directory; formats: `cef\|leef\|syslog\|otlp\|otlp_envelope\|otlp_log_record\|ocsf`, `olivares audit export --help` prints the list from the engine registry; `otlp` is a complete, postable OTLP/HTTP export request (`otlp_envelope` is an exact alias, and `otlp_log_record` is the bare one-LogRecord-per-line projection); `otlp`/`otlp_envelope`/`otlp_log_record`/`ocsf` stream as NDJSON, one JSON document per line, while the segmented `*.jsonl` files are a different artifact that exists only in the audit *archive* path) | CEF event lines; the ledger behind them is append-only and hash-chained with Ed25519-signed checkpoints; `olivares audit verify --tenant <tenant-id>` passes | [SECURITY-HARDENING.md](../SECURITY-HARDENING.md) |
| 2.7 | Wire a SIEM sink (Olivares AI Business) | Configure a syslog or OTLP push forwarder in the console | Events flow to the external collector within seconds; formats: CEF, LEEF, syslog, OTLP, OCSF | [Editions](../editions.md) |
| 2.8 | Create a FinOps budget (Olivares AI Business) | Set a spend ceiling on a workspace or model surface | Budget hit triggers deny (hard cap) or throttle (soft cap); the event is recorded with cost evidence | [Editions](../editions.md) |
| 2.9 | Run a guardian rule (Olivares AI Business: AI Runtime Security) | Create a rule that stops an agent when a finding matches, and trigger that finding | The finding appears in the console and the agent stops, at once or after one person approves, as the rule says | [Editions](../editions.md) |
| 2.10 | Write managed settings for Claude Code (Olivares AI Engineer; publishing them to a fleet is Olivares AI Business) | In the console, open **Managed policy**, write the settings and select **Dry-run** | The editor shows the errors of the policy. The preview shows its effect and publishes nothing | [Managed settings](../../docs-site/src/content/docs/how-to/connectors/claude-code-hooks-pep.md) |

**Pass/fail:** every step produces verifiable evidence in the audit ledger. If
any step silently succeeds without an audit event, that is a bug: report it.

---

## Phase 3: Day 7-10: Compliance and enterprise readiness

Validate the evidence, compliance and identity surfaces. Steps 3.1 to 3.3, and the steps
marked with an Olivares AI Business family name, need the licensed build of Olivares AI
Business, with that family turned on for the marked steps. There is no self-serve paid
trial license. Olivares AI Community is free open source (AGPL-3.0) for a full self-hosted
evaluation, and an organization that evaluates Olivares AI Engineer or Olivares AI Business
can write to `enterprise@olivares.ai` to discuss an evaluation arrangement.
[Editions](../editions.md) says which family each capability belongs to.

| # | Criterion | Action | Expected result | Reference |
|---|---|---|---|---|
| 3.1 | Export OSCAL evidence bundle | Seal an evidence package (console, or `POST /v1/m/compliance/frameworks/{id}/evidence`), then `GET /v1/m/compliance/evidence/{id}/export?format=oscal` | Valid OSCAL JSON (component-definition + assessment-results + control-mapping); parseable by an OSCAL validator | [machine-readable-evidence.md](./machine-readable-evidence.md) |
| 3.2 | Review compliance dashboard | Open the compliance section of the console | The framework catalogs are visible (EU AI Act, NIST AI RMF, ISO 42001, SOC 2, ISO 27001, GDPR, OWASP Agentic, and others) with per-control status and evidence pointers | Compliance catalogs (Olivares AI Business) |
| 3.3 | Wire identity source (OIDC) (Business: base line) | Configure an OIDC provider (Okta, Entra, Google, etc.) via the console | SSO login works; the identity source appears in the roster; user attributes are reconciled. A Community server cannot do this step: configuring a provider and signing in through one answer `403 edition_required` | SSO how-to (Olivares AI Business) |
| 3.4 | Backup/restore cycle | `olivares dr backup --passphrase-file <file>` then `olivares dr restore` (exactly one of `--passphrase-file` or `--kek-key-file`; the passphrase is never passed inline) | `.drbundle` created; restore succeeds; `olivares audit verify` passes post-restore (chain continuity preserved) | [DR-RUNBOOK.md](../DR-RUNBOOK.md) |
| 3.5 | Verify there is NO user cap | Create a 4th, 10th and 50th active user account, with and without a license installed; then let a license lapse (or remove it) and create another | Every creation succeeds: user accounts are unlimited in every edition and a license lapse never caps or deletes accounts | [LICENSING.md](../../LICENSING.md) |
| 3.6 | SSO enforcement (Olivares AI Business: Identity & Scale) | Enable require-SSO and block password login | Password login blocked; SSO remains the only login path; the SSO config API reports `enforced_by: "enterprise"` for the deployment-wide primary IdP (Olivares AI Community answers `403 edition_required` to every SSO configuration route). Set the posture on the deployment-wide primary: a per-tenant IdP, or a second IdP under another alias, reports `"out_of_scope"`; the engine resolves the deployment-wide primary's posture only, so a posture stored elsewhere is definitively not the one applied | [SSO enforcement](../../docs-site/src/content/docs/explanation/open-core-and-licensing.md) |
| 3.7 | Content firewall (Olivares AI Business: AI Runtime Security) | Enable the content firewall and send a prompt with a known injection pattern | Injection detected and blocked across message, retrieval and MCP render channels; the event shows the detection detail | [Content firewall](../../docs-site/src/content/docs/explanation/open-core-and-licensing.md) |
| 3.8 | Multi-IdP federation (Olivares AI Business: Identity & Scale) | Configure a second active IdP (OIDC or SAML) | Both IdPs active; login routes to the correct IdP by tenant or domain | [Multi-IdP federation](../../docs-site/src/content/docs/explanation/open-core-and-licensing.md) |
| 3.9 | Review the Limits page | Read `docs-site/src/content/docs/start/honesty-and-limits.md` | Every listed gap and limitation matches real product behavior; no overclaimed capability | [Limits](../../docs-site/src/content/docs/start/honesty-and-limits.md) |

**Pass/fail:** the compliance evidence is machine-readable, the backup restores
with cryptographic verification, and the limits page matches observed
behavior. Criteria marked with an Olivares AI Business family name need Olivares AI Business
with that family turned on.

---

## After the evaluation

- **Feature matrix:** see [feature-matrix.md](./feature-matrix.md) for the
  comparison of the three editions and capabilities available by contract.
- **Editions:** see [editions.md](../editions.md) for what Olivares AI Community, Olivares AI Engineer and Olivares AI Business include, and for the scope of an Olivares AI Enterprise contract.
- **Reference architecture:** see [reference-architecture.md](./reference-architecture.md)
  for deployment topologies, HA/DR numbers and sizing.
- **Vendor viability:** see [vendor-viability.md](./vendor-viability.md) for the
  single-vendor risk mitigation (AGPL survival guarantee, escrow, and what depends on
  the vendor).

Questions? enterprise@olivares.ai
