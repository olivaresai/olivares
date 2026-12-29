<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->

# Supply Chain Security, Provenance & SBOM Verification

This guide explains how Olivares AI builds, signs, and attests its releases, and how you can cryptographically verify every artifact before running it.

All verification commands below use the exact artifact names, Cosign certificate identities, and attestation types emitted by `.goreleaser.yaml`, `.github/workflows/release.yml`, and `scripts/publish-native-release-packages.sh`.

> **`curl | sh`, or download first.** The install script checks what it installs: the signing key of the package repository, or the signature of the release and the SHA-256 of the archive. Nothing checks the script itself before it runs. When your policy needs that check, download the release artifacts, verify the signature and checksums first, and only then install or run them.

---

## 1. Release Artifacts & Trust Chain

Every tagged release (`MAJOR.MINOR.PATCH`) produces a single signed `checksums.txt` manifest covering all binary archives, native Linux packages, the Windows installer, the version-pinned installer script, and the build-context evidence files:

| Artifact | Scope / Format | Verification Method |
|---|---|---|
| `checksums.txt` (+ `.sig`, `.pem`) | SHA-256 manifest covering all archives, packages, `OlivaresAI-Setup-<version>-x64.exe`, `olivares-install-<version>.sh`, `release-commit.txt`, and `release-build-context.json` | Keyless Cosign (`cosign verify-blob`) |
| `olivares_<version>_<os>_<arch>.tar.gz` | Static binary archives (`linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`) | `sha256sum --check` against verified `checksums.txt` + SLSA provenance |
| `olivares_<version>_linux_{amd64,arm64}.deb` | Debian / Ubuntu packages (with systemd unit) | `sha256sum --check` against verified `checksums.txt` |
| `olivares_<version>_linux_{amd64,arm64}.rpm` & `olivares-selinux_<version>_linux_noarch.rpm` | RHEL / Fedora / AlmaLinux packages & SELinux policy | `sha256sum --check` against verified `checksums.txt` |
| `olivares_<version>_linux_{amd64,arm64}.apk` | Alpine Linux packages (with OpenRC unit) | `sha256sum --check` against verified `checksums.txt` |
| `olivares_<version>_linux_amd64.pkg.tar.zst` | Arch Linux package | `sha256sum --check` against verified `checksums.txt` |
| `OlivaresAI-Setup-<version>-x64.exe` | Windows x64 setup executable | `sha256sum --check` against verified `checksums.txt` |
| `docker.io/olivaresai/olivares` / `ghcr.io/olivaresai/olivares` | Multi-arch container image (`amd64`, `arm64`), pinned by digest | Keyless Cosign (`cosign verify`) + attestations + SLSA |
| `olivares.spdx.sbom.json` | Release SBOM in SPDX-JSON (generated from the shipped container image by `syft`) | `cosign verify-attestation --type spdxjson` on image by digest |
| `olivares.vex.openvex.json` | Reachability-driven OpenVEX document (`govulncheck -format openvex`) | `cosign verify-attestation --type openvex` on image by digest |
| `*.intoto.jsonl` (e.g. `multiple.intoto.jsonl`) | SLSA Build L3 (SLSA v1.2) provenance (`slsa-github-generator`) | `slsa-verifier verify-artifact` / `slsa-verifier verify-image` |
| `olivares-appliance-server-*.iso` (and QCOW2 / OVA) | Olivares AI Server installable system images (`downloads.olivares.ai/server/`) | `sha256sum --check` against `SHA256SUMS-server` |

**Note on SBOM formats:** A release ships **one** SPDX-JSON SBOM (`olivares.spdx.sbom.json`) generated from the shipped container image (whose binary embeds the same Go module set as every archive) and attested to that image by digest. There are no per-archive SBOM files; the signed `checksums.txt` covers all archives and native packages. Inside the running product, model AI Bills of Materials (AIBOMs) support CycloneDX 1.6 and SPDX 3.0.1 AI profiles.

---

## 2. Verifying Checksums, Binaries, Native Packages & Windows `.exe`

### One-Command Verification (from a source checkout)

If you have a source checkout of the release tag, `scripts/verify-release.sh` runs the chain from the directory containing your downloaded release files:

```bash
# Default: keyless (Sigstore). Requires Rekor and Sigstore trusted-root material.
/path/to/olivares/scripts/verify-release.sh

# Pin SLSA provenance to a specific source tag:
/path/to/olivares/scripts/verify-release.sh --source-tag <release-tag>
```

### Manual Verification (without a source checkout)

1. **Verify the keyless Cosign signature on `checksums.txt`:**

   ```bash
   cosign verify-blob \
     --certificate checksums.txt.pem \
     --signature checksums.txt.sig \
     --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com \
     checksums.txt
   ```

2. **Verify the SHA-256 digest of every downloaded artifact:**

   This covers `.tar.gz` archives, `.deb`, `.rpm`, `.apk`, `.pkg.tar.zst`, `OlivaresAI-Setup-<version>-x64.exe`, and `olivares-install-<version>.sh`:

   ```bash
   sha256sum --check --ignore-missing checksums.txt
   ```

   Ensure every file you downloaded appears in the output with `OK`.

3. **Verify SLSA Build L3 provenance for an archive or package:**

   Requires [`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier#installation):

   ```bash
   slsa-verifier verify-artifact <artifact> \
     --provenance-path multiple.intoto.jsonl \
     --source-uri github.com/olivaresai/olivares
   ```

---

## 3. Verifying Container Images, SBOM & OpenVEX Attestations

Always resolve and pin container images **by digest** (`@sha256:...`), never by a mutable tag. The image is built and signed on `ghcr.io/olivaresai/olivares` and copied to `docker.io/olivaresai/olivares` by digest using `cosign copy`, so both registries carry identical digests, signatures, and attestations.

```bash
IMAGE=docker.io/olivaresai/olivares   # fallback: ghcr.io/olivaresai/olivares
TAG="<release-tag>"                             # replace with the target release tag
DIGEST="$(crane digest "$IMAGE:$TAG")"
REF="$IMAGE@$DIGEST"

# 1. Verify the keyless Cosign image signature
cosign verify "$REF" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$TAG" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

# 2. Verify the SPDX-JSON SBOM attestation (olivares.spdx.sbom.json)
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$TAG" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

# 3. Verify the OpenVEX reachability attestation (olivares.vex.openvex.json)
cosign verify-attestation "$REF" --type openvex \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$TAG" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

# 4. Verify SLSA Build L3 provenance for the image
slsa-verifier verify-image "$REF" \
  --source-uri github.com/olivaresai/olivares \
  --source-tag "$TAG"
```

---

## 4. Verifying Olivares AI Server Images

Olivares AI Server is the installable system image that sets up a machine with Olivares AI Community (upgradable via license to Olivares AI Engineer or Olivares AI Business). Because GitHub Releases caps individual assets at 2 GiB, Server images are hosted at [`downloads.olivares.ai/server/`](https://downloads.olivares.ai/server/) alongside `SHA256SUMS-server`. The page of each release in [Olivares AI Server releases](https://github.com/olivaresai/olivares-server/releases) links each image.

Download the image and `SHA256SUMS-server` from the **same release** into one directory and verify:

```bash
set -euo pipefail
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) { print iso " is not in this SHA256SUMS-server: use the one at https://downloads.olivares.ai/server/" > "/dev/stderr"; exit 1 } }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

For the desktop ISO, set `ISO=olivares-appliance-server-gnome-amd64.iso`; the same check applies to QCOW2 and OVA files listed in `SHA256SUMS-server`.

> **Scope note:** Checking against `SHA256SUMS-server` proves the image matches the checksum table, but no Cosign signature check is currently published for the Server ISO/QCOW2/OVA images.

---

## 5. Build Integrity, Toolchain Pinning & Vulnerability Gating

Olivares AI's release pipeline enforces the following build-time controls:

- **Pinned GitHub Actions:** All third-party workflow actions in `.github/workflows/release.yml` are pinned by full 40-character commit SHA (with the exception of the reusable `slsa-github-generator` workflow, which is pinned by semver tag because `slsa-verifier` validates the builder ID against the tag).
- **Pinned Go Toolchain & Reproducible Binaries:** `core/go.mod` pins `go 1.26.6`, and `scripts/check-go-toolchain.sh` enforces toolchain alignment across modules. Release binaries build with `CGO_ENABLED=0` (pure-Go `modernc.org/sqlite`), `-trimpath`, `-ldflags="-s -w -buildid="`, `mod_timestamp` pinned to the commit timestamp, and `-tags release`.
- **Rebuilding from Source:** A third-party rebuild reproduces the published binary SHA-256 when given `-tags release` and the two published public verification anchors (`OLIVARES_LICENSE_PUBKEY` and `OLIVARES_OTA_PUBKEY`, documented in `docs/RELEASE-VERIFICATION.md`):
  ```bash
  git checkout <tag>
  OLIVARES_LICENSE_PUBKEY="<published-license-pubkey>" \
  OLIVARES_OTA_PUBKEY="<published-ota-pubkey>" \
  task build:repro
  sha256sum bin/olivares
  ```
- **FIPS 140-3 Mode (Olivares AI Business):** The standard Community build does not enable FIPS mode. For regulated environments, the Olivares AI Business FIPS variant builds with Go's native, CGO-free FIPS 140-3 mode (`GOFIPS140=v1.0.0`, CMVP certificate 5247) and runs with `GODEBUG=fips140=on`.
- **Blocking Vulnerability & Secret Gates:** Before any release candidate is signed or published, CI runs `scripts/govulncheck-gate.sh` across every Go module (failing on unwaived reachable vulnerabilities or expired allowlist entries), `scripts/npm-vuln-gate.sh` over the JavaScript packages that ship (failing on unwaived high and critical advisories), `gitleaks` secret scanning, and `scripts/sbom-check-cisa.sh` over the generated SPDX-JSON SBOM.

---

## 6. Offline & Air-Gapped Verification

- **Bundle pre-flight check (all editions):** Olivares AI Community can verify a carried update bundle without reading a license or installing it:
  ```bash
  olivares upgrade --bundle ./release-bundle --check
  ```
- **Full air-gapped installation (Olivares AI Enterprise):** Offline installation and air-gap bundle deployment require **Olivares AI Enterprise**. Operators sign air-gap bundles (including Helm charts and saved container images) with an operator-owned Cosign key (`cosign.pub`) and verify them without Rekor:
  ```bash
  /path/to/olivares/scripts/verify-release.sh --key /path/to/operator-cosign.pub
  ```
  Always obtain the operator public key through a channel separate from the bundle itself; a key bundled inside the archive it verifies does not authenticate that bundle.
- **Keyless `--offline` caveat:** Passing `--offline` to `verify-release.sh` skips the Rekor transparency-log lookup, but keyless verification still requires Sigstore trusted-root (TUF) material, and `slsa-verifier` has no offline mode.

---

## 7. Vulnerability Disclosure & OpenSSF Alignment

- **Responsible Disclosure:** Report security vulnerabilities privately to **security@olivares.ai** (or consult [`SECURITY.md`](../../SECURITY.md) and `https://olivares.ai/.well-known/security.txt` per RFC 9116). Do not open public issues or pull requests for suspected vulnerabilities.
- **OpenSSF Best Practices & Scorecard:** The project aligns with OpenSSF Scorecard and Best Practices principles - pinned workflow SHAs, branch protection, keyless Sigstore signing, SLSA Build L3 provenance, SPDX SBOMs, OpenVEX reachability attestations, and automated `govulncheck` / `gitleaks` gating - and publishes only controls that can be independently verified against shipped artifacts.
