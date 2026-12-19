---
title: Supply chain integrity & verifiable builds
description: >-
  How Olivares AI builds, signs, and attests its releases—from keyless Cosign
  signatures and SLSA Build L3 provenance to SPDX SBOMs, OpenVEX, and
  edition-specific verification workflows.
---

Olivares AI runs on infrastructure you control, with direct access to your repositories, terminals, and AI tools. Trusting a binary or container image should not require trusting a vendor promise: every release ships cryptographic proof of what was built, from which source commit, and by which automated workflow.

## The verifiable build chain

Every tagged release (`MAJOR.MINOR.PATCH`) is produced from a pinned toolchain and verified before publication:

1. **Pinned source and actions:** Third-party GitHub Actions in the release workflow are pinned to full 40-character commit SHAs, while the reusable `slsa-github-generator` workflow is pinned by semver tag so `slsa-verifier` can validate its builder identity.
2. **Pinned Go toolchain and static builds:** `core/go.mod` pins the Go toolchain (`go 1.26.6`), and `CGO_ENABLED=0` with pure-Go SQLite (`modernc.org/sqlite`), `-trimpath`, `-buildid=`, and commit-pinned `mod_timestamp` ensures deterministic, static binaries for Linux and macOS (`amd64` and `arm64`). Rebuilding from source with `-tags release` and the two published public verification anchors (`OLIVARES_LICENSE_PUBKEY` and `OLIVARES_OTA_PUBKEY`) reproduces the published binary SHA-256.
3. **Pre-publication security gates:** Before any artifact is signed or promoted, CI runs `govulncheck` across every Go module (blocking on reachable, unwaived vulnerabilities), `gitleaks` secret scanning, and `scripts/sbom-check-cisa.sh` against the generated SBOM.

## Artifact signing, SBOM, and OpenVEX

| Artifact | Format / Standard | How it is verified |
|---|---|---|
| `checksums.txt` (+ `.sig`, `.pem`) | SHA-256 manifest signed with keyless Cosign (Fulcio + Rekor) | `cosign verify-blob` against the release workflow's GitHub OIDC identity, then `sha256sum --check` |
| Binaries, `.tar.gz`, `.deb`, `.rpm`, `.apk`, `.pkg.tar.zst`, Windows `.exe` | Native packages and archives | Covered by `checksums.txt` and `slsa-verifier verify-artifact` against `multiple.intoto.jsonl` |
| Container image (`docker.io/olivaresai/olivares` / `ghcr.io/olivaresai/olivares`) | Multi-arch OCI image (`amd64`, `arm64`), pinned by `@sha256:...` digest | `cosign verify` and `slsa-verifier verify-image` |
| `olivares.spdx.sbom.json` | Single release SBOM in SPDX-JSON (`syft` over the shipped container image) | `cosign verify-attestation --type spdxjson` on the image by digest |
| `olivares.vex.openvex.json` | Reachability-driven OpenVEX (`govulncheck -format openvex`) | `cosign verify-attestation --type openvex` on the image by digest |
| Olivares AI Server images (ISO, QCOW2, OVA) | Hosted at `downloads.olivares.ai/server/` | `sha256sum --check` against `SHA256SUMS-server` (no Cosign signature is published for Server images) |

A release publishes **one** SPDX-JSON SBOM (`olivares.spdx.sbom.json`) attested to the container image by digest, rather than per-archive SBOM files; the signed `checksums.txt` covers every archive, native package, and the Windows setup executable.

:::note[Never pipe an installer into a shell]
Do not run `curl | bash` against any release URL. Download the artifacts, verify the Cosign signature and SHA-256 checksums as shown in [Verify what you downloaded](/how-to/verify-a-release/), and only then install.
:::

## How verification maps across editions

Supply chain verification is part of the trust floor and never gated behind a paid license:

- **Olivares AI Community:** Free, AGPL-3.0-only, with no user limit. Includes all signed binaries, native Linux packages, Windows `.exe`, multi-arch container images, Olivares AI Server installation images, and `olivares upgrade --bundle ./release-bundle --check` to verify an offline update bundle without a license.
- **Olivares AI Engineer:** Adds the agent artifacts registry and bill of materials on top of Community while running on the same signed release foundation.
- **Olivares AI Business:** Adds Helm charts, Kubernetes operators, Terraform modules, model governance records (including in-product model AIBOMs in CycloneDX 1.6 and SPDX 3.0.1 AI profiles), and FIPS 140-3 (`GOFIPS140=v1.0.0`, `GODEBUG=fips140=on`) / STIG container image variants distributed through the Business channel.
- **Olivares AI Enterprise:** Covers full air-gapped installation (`olivares upgrade --bundle` without `--check`), operator-signed air-gap bundles verified with an independent `cosign.pub` key, and custom LTS or mirror arrangements.

For step-by-step verification commands, see [Verify what you downloaded](/how-to/verify-a-release/). For licensing and edition boundaries, see [Open core & licensing](/explanation/open-core-and-licensing/).
