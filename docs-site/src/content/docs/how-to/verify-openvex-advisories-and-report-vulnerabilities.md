---
title: "Verify OpenVEX advisories, SBOMs, and report vulnerabilities"
description: >-
  End-to-end guide to verifying Olivares AI release signatures, SPDX and
  CycloneDX SBOMs, and OpenVEX reachability statements in CI, and responsibly
  disclosing security findings via SECURITY.md.
---

Every edition shares the same cryptographic release verification and vulnerability disclosure workflow: **Olivares AI Community** (the free, AGPL-3.0 base edition) publishes signed checksums, SLSA Build L3 provenance, SPDX SBOMs, and OpenVEX statements on its public releases, while **Olivares AI Engineer** adds the agent artifacts registry and bill of materials and **Olivares AI Business** adds in-product compliance evidence APIs (including model AIBOMs in CycloneDX 1.6 and SPDX 3.0.1 AI profile) on top of the same verified build pipeline.

## 1. Release assurance artifacts

Each standard Olivares AI release publishes the following verifiable artifacts:

| Artifact | Purpose | Verification method |
|---|---|---|
| `checksums.txt`, `checksums.txt.sig`, `checksums.txt.pem` | SHA-256 manifest for archives, packages, and installers | `cosign verify-blob` (keyless Sigstore) + `sha256sum --check` |
| `multiple.intoto.jsonl` | SLSA Build L3 provenance | `slsa-verifier verify-artifact` / `verify-image` |
| `olivares.spdx.sbom.json` | Release Software Bill of Materials (SPDX JSON) | `cosign verify-attestation --type spdxjson` |
| `olivares.vex.openvex.json` | Reachability-based OpenVEX vulnerability statement | `cosign verify-attestation --type openvex` |
| Container image (`@sha256:…`) | Signed OCI image on GHCR and Docker Hub | `cosign verify` pinned by digest |

Always pin container images and verification commands by immutable digest (`@sha256:…`), never by mutable tag alone.

## 2. Verify release signatures and checksums in CI

In CI pipelines, verify the `checksums.txt` signature against the project's GitHub Actions OIDC identity before trusting any downloaded binary or package:

```bash
set -euo pipefail

cosign verify-blob \
  --certificate checksums.txt.pem \
  --signature checksums.txt.sig \
  --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt

sha256sum --check --ignore-missing checksums.txt
```

For container deployments, resolve the digest and verify the image signature and SLSA provenance:

```bash
IMAGE="docker.io/olivaresai/olivares"
TAG="<release-tag>"
DIGEST="$(crane digest "${IMAGE}:${TAG}")"
REF="${IMAGE}@${DIGEST}"

cosign verify "${REF}" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

slsa-verifier verify-image "${REF}" \
  --source-uri github.com/olivaresai/olivares \
  --source-tag "${TAG}"
```

## 3. Verify and consume SPDX and CycloneDX SBOMs

Olivares AI attaches `olivares.spdx.sbom.json` to each release and attests it to the container image digest. Verify the attestation in CI and extract the payload:

```bash
cosign verify-attestation "${REF}" \
  --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.spdx.sbom.json
```

If your vulnerability scanner or procurement pipeline requires **CycloneDX 1.6** (`cyclonedx-json@1.6`) alongside SPDX, generate a CycloneDX SBOM directly from the verified image digest using `syft`:

```bash
syft "${REF}" -o "cyclonedx-json@1.6=olivares.image.cdx.json"
```

## 4. Consume OpenVEX vulnerability statements

Olivares AI generates `olivares.vex.openvex.json` using Go's `govulncheck -format openvex` call-graph reachability analysis. When a dependency CVE is present in `go.mod` or the container image but is not reachable in the compiled call graph, the OpenVEX document records `status: "not_affected"` with justification `vulnerable_code_not_in_execute_path`.

### Verify the OpenVEX attestation

```bash
cosign verify-attestation "${REF}" \
  --type openvex \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > verified.vex.openvex.json
```

### Filter scanner findings with OpenVEX

Pass the verified OpenVEX document to your container/SBOM scanner in CI so unreachable transitive CVEs are suppressed with an auditable justification rather than ignored manually:

```bash
# Example with Trivy: scan the verified SPDX SBOM and apply the verified OpenVEX document
trivy sbom verified.spdx.sbom.json --vex verified.vex.openvex.json
```

```bash
# Inspect any statements in the OpenVEX document that report status != not_affected
jq '.statements[] | select(.status != "not_affected")' verified.vex.openvex.json
```

## 5. Report vulnerabilities via SECURITY.md

If you discover a security vulnerability in Olivares AI, follow the coordinated disclosure process published in `SECURITY.md` and advertised machine-readably at [`/.well-known/security.txt`](https://olivares.ai/.well-known/security.txt) (RFC 9116):

- **Private channel**: send reports to **`security@olivares.ai`**. Do **not** open a public GitHub issue, pull request, or discussion for a suspected vulnerability.
- **Encryption**: if you want to encrypt your report, request the PGP key from `security@olivares.ai` before sending sensitive details.
- **What to include**:
  - Clear description of the issue and its security impact.
  - Affected component(s) and exact version or commit (`olivares version`).
  - Minimal reproduction steps, proof of concept, and relevant configuration.
  - Any suggested remediation.
- **Supported versions**: security fixes are applied to `main` and shipped in the next signed `1.x` release. Earlier releases are not patched; upgrade to the latest release.
- **Coordinated disclosure targets** (single-maintainer targets, not a contractual SLA):
  - **Acknowledgement**: within 3 business days.
  - **Initial assessment / triage**: within 10 business days.
  - **Disclosure window**: up to 90 days from acknowledgement (shortened when a fix ships earlier, or extended by mutual agreement for complex issues).
- **Safe harbor**: `SECURITY.md` states a good-faith safe harbor for researchers who stay within scope, test only systems they own or have permission to test, and allow a reasonable window to fix the issue before public disclosure.

## Related guides

- [Verify what you downloaded](/how-to/verify-a-release/)
- [Security hardening](/how-to/security-hardening/)
- [Trust & procurement](/explanation/security/trust-and-procurement/)
