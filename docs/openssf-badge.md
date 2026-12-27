# OpenSSF Best Practices Badge: evidence map (targeting the passing level)

This document maps the **OpenSSF Best Practices Badge** *passing*-level criteria
to the artifacts in this repository. The maintainer uses it to complete the
self-certification of [project 13231](https://www.bestpractices.dev/projects/13231).

## What this is, and what it is NOT

- The **OpenSSF Best Practices Badge** is a **self-certification questionnaire**
  hosted at bestpractices.dev. A maintainer answers each criterion (Met / Unmet /
  N/A) with a justification or URL. It has three levels: **passing → silver →
  gold**. This document targets **passing**.
- It is not the **OpenSSF Scorecard**, which is an automated check of a public
  repository (`.github/workflows/scorecard.yml`). The Badge is a questionnaire
  that a person answers.

> **Status (2026-12-23):** the project is registered as
> [project 13231](https://www.bestpractices.dev/projects/13231). The questionnaire is
> not answered yet, so **no badge level is claimed**. Below, "Met" means that the
> supporting artifact exists today.

The passing criteria are organized by the badge's six categories: **Basics,
Change Control, Reporting, Quality, Security, Analysis**.

## Basics

| Criterion | Evidence in this repo | Status |
|---|---|---|
| `description_good` | `README.md`: what the project does and the differentiating pillar | Met |
| `interact` / `contribution` | `CONTRIBUTING.md` (how to contribute), `GOVERNANCE.md` | Met |
| `floss_license` | AGPL-3.0-only (`core/`,`modules/`,`web/`) + Apache-2.0 (`sdk/`,`connectors/`): OSI-approved | Met |
| `license_location` | `LICENSE`, `LICENSES/`, `LICENSING.md`, per-file SPDX (`scripts/check-spdx.sh`) | Met |
| `documentation_basics` | `README.md`, `ARCHITECTURE.md`, `docs/`, and the `docs-site/` Diátaxis site | Met |
| `documentation_interface` | OpenAPI 3.1 + AsyncAPI 3.0 reference rendered in `docs-site/` | Met |
| `sites_https` | Repository and badges over HTTPS | Met |
| `discussion` | GitHub Discussions / issue tracker | Met |
| `maintained` | Active development, frequent releases | Met |

## Change Control

| Criterion | Evidence | Status |
|---|---|---|
| `repo_public` | <https://github.com/olivaresai/olivares> | Met |
| `repo_track` / `repo_interim` | Git history; commits available between releases | Met |
| `version_unique` | `MAJOR.MINOR.PATCH`, one Git tag per release (`CHANGELOG.md`) | Met |
| `release_notes` | `CHANGELOG.md` (Keep a Changelog 1.1) and the notes of each GitHub release | Met |
| `release_notes_vulns` | `CHANGELOG.md` *Security* section + `docs/security-advisories.md` | Met (designed) |

## Reporting

| Criterion | Evidence | Status |
|---|---|---|
| `report_process` | `SUPPORT.md` + `.github/ISSUE_TEMPLATE/` (bug/feature + `config.yml`) | Met |
| `report_responses` | Maintainer triages issues (see `GOVERNANCE.md`) | Met (intent; demonstrated over time) |
| `report_archive` | The issue tracker is public | Met |
| `vulnerability_report_process` | `SECURITY.md`: private reporting to `security@olivares.ai` + PVR; machine-discoverable via RFC 9116 `/.well-known/security.txt` | Met |
| `vulnerability_report_response` | `SECURITY.md` acknowledgement/triage windows + remediation targets | Met |

## Quality

| Criterion | Evidence | Status |
|---|---|---|
| `build` | `task build`: single static Go binary, web embedded | Met |
| `test` / `test_invocation` | `task test` (Go + web suites); CI runs the same | Met |
| `test_policy` / `tests_are_added` | `CONTRIBUTING.md` requires tests; new code adds tests | Met |
| `warnings` / `warnings_fixed` | `golangci-lint` v2 + ESLint/Prettier, blocking in CI (`task lint`) | Met |

## Security

| Criterion | Evidence | Status |
|---|---|---|
| `know_secure_design` | `docs/SECURITY-HARDENING.md` + threat model (`docs-site/`); read-first/minimal-data design | Met |
| `know_common_errors` | Software that runs with host access; threat model + memory-safe Go + redaction guardrails | Met |
| `delivery_mitm` / `delivery_unsigned` | Signed releases (cosign/Sigstore), SBOM attestation, SLSA provenance, checksums; `scripts/verify-release.sh` | Met |
| `vulnerabilities_fixed_60_days` | The remediation targets in `SECURITY.md` are shorter than 60 days for High/Critical | Met (designed) |
| `no_leaked_credentials` | Secret scanning in CI (`.gitleaks.toml`); no secrets in tree | Met |
| `crypto_*` (conditional) | The project **does** use cryptography: Ed25519 audit-ledger signatures, Sigstore/cosign release signing, mTLS/AutoMTLS, opaque tokens. These use published, standard, FLOSS algorithms with adequate key lengths. | Applies: assess each `crypto_*` item at self-cert (e.g. `crypto_published`, `crypto_floss`, `crypto_keylength`, `crypto_random`, `crypto_working`; `crypto_password_storage` only if passwords are stored) |

## Analysis

| Criterion | Evidence | Status |
|---|---|---|
| `static_analysis` | `golangci-lint`, `govulncheck` (call-graph reachability), SPDX/boundary gates | Met |
| `static_analysis_fixed` | CI is blocking; findings are fixed before merge | Met |
| `dynamic_analysis` | **SUGGESTED** at passing (not required). E2E harness + image scanning (grype/trivy) | Partial: declared, not required for passing |

## Summary

The evidence above supports an answer for every *passing* criterion that it lists.
No level is earned until the maintainer answers the questionnaire of
[project 13231](https://www.bestpractices.dev/projects/13231).
