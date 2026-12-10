---
title: Verify what you downloaded
description: >-
  Verify a release's signature, SLSA provenance, SBOM and OpenVEX attestations
  before you run it. Never pipe an installer straight into a shell.
---

> Olivares AI Business deployment packages are supplied through the Olivares AI Business channel; their publication is unverified here. Verify the chart package and its publisher using the channel instructions before using the local chart below. The flat manifest example uses an Olivares AI Business-supplied file named `business-install.yaml`. Air-gapped installation requires Olivares AI Enterprise.


> Helm, Kubernetes operators, Terraform, and FIPS/STIG images are Olivares AI Business deployment artifacts. The source paths below are in the Olivares AI Business distribution. Olivares AI Server, the installable system image, is not one of them: it installs Olivares AI Community, and a license upgrades it to Olivares AI Engineer or Olivares AI Business. Its images have their own verification steps in this guide. Air-gapped installation requires Olivares AI Enterprise.

Verify every Olivares AI release archive, package, and container image against its signed `checksums.txt` manifest, SBOM, OpenVEX, and SLSA provenance before use.

Olivares AI runs on your hosts, so the first thing you should do with a
release is **prove it is the one the project published**. Olivares AI releases ship
everything you need to verify cryptographically: a signature over the checksums, a
SLSA provenance attestation, and one SBOM (SPDX) and one OpenVEX document, both
attested to the container image: all referenced **by digest, never by tag**.

:::danger[Never `curl | bash`]
Do not pipe an installer into a shell. Download the artifacts, **verify them**, and
only then run them. The steps below are how.
:::

## What ships with a release

| Artifact | What it is |
|---|---|
| `checksums.txt` (+ `.sig`, `.pem`) | SHA-256 of the archives, packages, installer, `release-commit.txt` and `release-build-context.json`, with a cosign signature and certificate |
| `*_<os>_<arch>.tar.gz` | the release archive(s) |
| `olivares.spdx.sbom.json` | the release SBOM (SPDX), generated from the container image and attested to it by digest |
| `olivares.vex.openvex.json` | the release OpenVEX, attested to the container image by digest |
| `*.intoto.jsonl` | SLSA Build L3 provenance |
| container image | published to GHCR and Docker Hub, pinned and verified by digest |
| Helm chart source | install from `./business-chart`; its OCI publication is unverified (`publication-unverified`: never published from this repository) |

## The one-command path

The repository ships `scripts/verify-release.sh`, which runs the full chain:
verifies the signature over `checksums.txt`, re-computes every artifact's SHA-256,
and verifies the SLSA provenance. Its per-archive SBOM and OpenVEX steps report
"skipped": the release attests both documents to the container image instead (see below).

```bash
# The verifier is in a source checkout of the release tag, not a release asset; running it
# trusts the checkout. Without one, INSTALL.md shows the cosign + sha256sum commands.
# Run it from the directory that holds the downloaded files.

# Default: keyless (Sigstore). Needs Rekor and Sigstore trusted-root material.
/path/to/olivares/scripts/verify-release.sh

# Pin the SLSA provenance to the latest (or a specific) source tag.
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
/path/to/olivares/scripts/verify-release.sh --source-tag "$tag"

# Key-based: only for files signed with a private key you control.
# Releases are signed keyless and do not publish a public key.
/path/to/olivares/scripts/verify-release.sh --key /path/to/your-cosign.pub

# Skip the SLSA provenance on purpose. The script says provenance was NOT verified.
/path/to/olivares/scripts/verify-release.sh --no-provenance
```

The provenance step fails closed, whatever the release version. When
[slsa-verifier](https://github.com/slsa-framework/slsa-verifier#installation) is not installed, when the
release's `multiple.intoto.jsonl` is not in the directory, or when no `.tar.gz` or `.zip` archive is
there to check it against, the script exits with an error that says the provenance was **not
verified** and what to do. The only way to skip the provenance is `--no-provenance`; the script then
says that provenance was NOT verified, and its last line says it too in place of the success line.
Do not use the flag for a release you are about to run. The SBOM and OpenVEX steps are different:
they report "skipped" and the run still succeeds, because the release attests both
documents to the container image (see below).

`--key` checks signatures against a public key instead of the release workflow's identity, and
ignores the transparency log. It proves that the files were signed with the matching private
key, not that the project published them. Get that public key from its owner through a channel
separate from the files you verify.

`--offline` removes only the Rekor lookup from the cosign calls; it does not make verification
network-free. Keyless verification still needs Sigstore trusted-root material, which cosign
fetches unless it is already cached, and the script has no `--trusted-root` option. The SLSA step runs
`slsa-verifier` without an offline option.

## What it checks, step by step

If you prefer to run the checks yourself, this is what the script does:

1. **Signature over the checksums**: keyless, verified against the project's GitHub
   Actions identity and OIDC issuer:

   ```bash
   cosign verify-blob \
     --certificate checksums.txt.pem \
     --signature checksums.txt.sig \
     --certificate-identity-regexp '^https://github\.com/olivaresai/olivares/\.github/workflows/release\.yml@refs/tags/(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com \
     checksums.txt
   ```

2. **Artifact integrity**: every downloaded artifact must match `checksums.txt`:

   ```bash
   # checksums.txt lists all release artifacts; skip files you did not download.
   # Before use, ensure each downloaded artifact is listed and reports OK.
   # GNU sha256sum fails if no listed file is present or a checksum mismatches.
   sha256sum --check --ignore-missing checksums.txt
   ```

3. **SBOM (SPDX) and OpenVEX** (the project's reachability-based vulnerability statement): the
   release attests one of each to the container image; see *Verifying the container image* below.

4. **SLSA provenance** (needs [`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier#installation) installed first):

   ```bash
   slsa-verifier verify-artifact <artifact> \
     --provenance-path <artifact>.intoto.jsonl \
     --source-uri github.com/olivaresai/olivares
   ```

## Verifying the container image

For the published image, resolve the digest and verify against the GitHub Actions
identity (this path is keyless and needs network). The `spdxjson` and `openvex` attestations
are the release SBOM (`olivares.spdx.sbom.json`) and OpenVEX (`olivares.vex.openvex.json`),
attested to the image by digest:

```bash
IMAGE=docker.io/olivaresai/olivares
tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) && tag=${tag##*/} && : "${tag:?could not read the latest release}" &&
DIGEST="$(crane digest "$IMAGE:$tag")" &&
REF="$IMAGE@$DIGEST" &&
cosign verify "$REF" \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
cosign verify-attestation "$REF" --type openvex \
  --certificate-identity "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com &&
slsa-verifier verify-image "$REF" \
  --source-uri github.com/olivaresai/olivares --source-tag "$tag"
```

Always deploy the image **by digest** (`@sha256:…`), never by a mutable tag.

## Verifying a Server image

Download the ISO and `SHA256SUMS-server`, `SHA256SUMS-server.sig`, and
`SHA256SUMS-server.pem` of the **same release** from [downloads.olivares.ai/server/](https://downloads.olivares.ai/server/).
A file of a GitHub release cannot be larger than 2 GiB, so the images are served from there. The
release's page in [Olivares AI Server releases](https://github.com/olivaresai/olivares-server/releases) carries the same checksum files, the
release notes and a link to each image. Keep the files in one directory. Server images use a different signing workflow from
the Olivares AI Community archives. Verify the checksum table before checking the image:

```bash
set -euo pipefail
TAG='<tag>'   # the release tag: the last part of the address you downloaded from
cosign verify-blob \
  --certificate SHA256SUMS-server.pem \
  --signature SHA256SUMS-server.sig \
  --certificate-identity "https://github.com/olivaresai/olivares-enterprise/.github/workflows/fleet-appliance-image.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  SHA256SUMS-server

# Check the exact ISO you downloaded, and require it to be in the signed table.
ISO=olivares-appliance-server-amd64.iso
awk -v iso="$ISO" '$2 == iso { print; found = 1 } END { if (!found) exit 1 }' \
  SHA256SUMS-server > selected-image.sha256
sha256sum --check --strict selected-image.sha256
```

Continue only if signature verification succeeds and the ISO reports `OK`. For
the desktop ISO, set `ISO=olivares-appliance-server-gnome-amd64.iso`. The same
procedure checks a QCOW2 or OVA file named in the table.

The certificate identity above is the Server image workflow's run on that release
tag. A signature made by a run on a branch, such as `refs/heads/main`, belongs to a
nightly or candidate build and does not verify here. The table's signature also
covers the Server set's provenance document, which is one of its rows rather than a
file signed on its own. Do not use the Olivares AI Community `release.yml` identity for Server
images, or remove the identity check to make a failed verification pass.

## In an air-gapped environment

An operator builds the **air-gap bundle** with a cosign key they control, and the bundle
carries the matching `cosign.pub`. Its scripts check the Helm chart and the saved images
against that key without Rekor; an image passes only if it carries a signature made with that
key. A key read from the bundle it verifies does not authenticate that bundle: before you trust
the bundle, compare its key with a copy that the key owner gave you through a separate channel.
See [Install in an air-gapped environment](/how-to/air-gap-install/).

:::note[Attestation availability]
Verification is only as complete as the attestations a given release actually
published. The verifier reports each step it runs; if a release omits an artifact
(for example a build that did not attach an SBOM), the corresponding step has nothing
to check. The release workflow attaches the SBOM, OpenVEX and SLSA artifacts named
above for the standard build.
:::
