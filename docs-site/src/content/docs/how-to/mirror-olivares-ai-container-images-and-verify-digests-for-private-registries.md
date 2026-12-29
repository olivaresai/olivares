---
title: Mirror Olivares AI Container Images and Verify Digests for Private Registries
description: >-
  Resolve the immutable SHA-256 digest of an Olivares AI container image, verify
  its keyless Cosign signature, SPDX SBOM, OpenVEX, and SLSA provenance, mirror
  image and attestations to a private registry, and deploy by digest.
---

To mirror Olivares AI container images into a private registry without breaking supply-chain verification, resolve the release tag to its immutable `@sha256:<digest>` on Docker Hub or GHCR, verify the keyless Sigstore signature, `spdxjson` SBOM, `openvex`, and SLSA provenance against that digest, copy the image together with its signatures and attestations using `cosign copy`, confirm the mirrored digest is byte-for-byte identical, and deploy strictly by `@sha256:<digest>`.

> Standard connected mirroring from Docker Hub or GHCR works for every Olivares AI release. Hardened FIPS 140-3 and STIG container archives (delivered via `licenses.olivares.ai` for `docker load`, `linux/amd64`-only) are Olivares AI Business artifacts. Fully disconnected air-gapped installation using a signed offline bundle with an operator-controlled cosign key requires Olivares AI Enterprise (see [Install in an air-gapped environment](/how-to/air-gap-install/)).

## Prerequisites

- `curl`, `crane`, `cosign`, and `slsa-verifier` installed on a trusted staging workstation or CI runner with outbound access to GitHub, Sigstore Rekor, and the source registry.
- Push credentials (`docker login` or `crane auth login`) to your private OCI registry (for example, `registry.internal.example/platform/olivares`).
- An OCI 1.1-compatible private registry (such as Harbor, GitLab Container Registry, AWS ECR, Artifact Registry, or Azure Container Registry) that supports storing Cosign signature and attestation artifacts alongside multi-arch manifests.

## Upstream registries and image coordinates

Olivares AI publishes identical multi-arch images (`linux/amd64` requiring `x86-64-v2`, and `linux/arm64`) to two public registries:

| Registry | Coordinate | Notes |
|---|---|---|
| Docker Hub (primary) | `docker.io/olivaresai/olivares:<version>` | Official pull coordinate; anonymous pulls are subject to Docker Hub rate limits. |
| GHCR (fallback / build) | `ghcr.io/olivaresai/olivares:<version>` | Identical SHA-256 digest, signatures, and attestations (copied via `cosign copy`); no rate limit on anonymous pulls of public images. |
| Hardened variants (Business) | `licenses.olivares.ai` (`docker load` archives) | `linux/amd64` only; signed FIPS 140-3 and STIG container archives distributed under Olivares AI Business rather than public registry tags. |

Release tags carry **no leading `v`** (for example, `<MAJOR.MINOR.PATCH>`, not `v<version>`).

## 1. Resolve the release tag and immutable SHA-256 digest

Never verify a mutable tag and then pull or mirror the tag separately. Resolve the release tag to its immutable multi-arch index digest first:

```bash
SOURCE_REPO=docker.io/olivaresai/olivares
# Fallback with identical digest if Docker Hub rate-limits anonymous pulls:
# SOURCE_REPO=ghcr.io/olivaresai/olivares

tag=$(curl -fsSI -o /dev/null -w '%{redirect_url}' https://github.com/olivaresai/olivares/releases/latest) &&
tag=${tag##*/} &&
: "${tag:?could not read the latest release}" &&
DIGEST="$(crane digest "$SOURCE_REPO:$tag")" &&
REF="$SOURCE_REPO@$DIGEST" &&
printf 'Resolved %s -> %s\n' "$tag" "$REF"
```

## 2. Verify signature, SBOM, OpenVEX, and SLSA provenance

Verify the resolved digest against the project's GitHub Actions release workflow identity before mirroring anything into your private registry:

```bash
IDENTITY="https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/$tag"
ISSUER="https://token.actions.githubusercontent.com"

cosign verify "$REF" \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" &&
cosign verify-attestation "$REF" --type spdxjson \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" &&
cosign verify-attestation "$REF" --type openvex \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER" &&
slsa-verifier verify-image "$REF" \
  --source-uri github.com/olivaresai/olivares \
  --source-tag "$tag"
```

Every command must exit `0`. The `spdxjson` and `openvex` attestations correspond to the release SBOM (`olivares.spdx.sbom.json`) and OpenVEX (`olivares.vex.openvex.json`) bound to the image digest.

## 3. Mirror image, signatures, and attestations by digest

Use `cosign copy` so the multi-arch image index, layers, Cosign signatures, and attestations transfer together into your private registry while preserving the exact digest:

```bash
PRIVATE_REPO=registry.internal.example/platform/olivares

cosign copy "$REF" "$PRIVATE_REPO:$tag"
```

Confirm that the mirrored manifest digest matches the upstream digest exactly, then re-verify the Cosign signature directly against the private registry reference:

```bash
MIRROR_DIGEST="$(crane digest "$PRIVATE_REPO:$tag")"
test "$MIRROR_DIGEST" = "$DIGEST" || { echo "Digest mismatch: $MIRROR_DIGEST != $DIGEST" >&2; exit 1; }

MIRROR_REF="$PRIVATE_REPO@$MIRROR_DIGEST"
cosign verify "$MIRROR_REF" \
  --certificate-identity "$IDENTITY" \
  --certificate-oidc-issuer "$ISSUER"
```

## 4. Pin and deploy by digest

Configure your deployment manifests to reference `$MIRROR_REF` (`@sha256:<digest>`), never a floating tag:

| Target | Configuration |
|---|---|
| Docker Compose (`deploy/compose/.env`) | `OLIVARES_IMAGE=registry.internal.example/platform/olivares@sha256:<digest>` |
| Kubernetes StatefulSet / Deployment | `image: registry.internal.example/platform/olivares@sha256:<digest>` with `imagePullSecrets` |
| Olivares AI Business Helm chart | `--set image.repository=registry.internal.example/platform/olivares --set image.digest=sha256:<digest>` |

Leave `OLIVARES_TOOL_RELEASE_CHECK` unset (its default is off) so the served engine makes no outbound vendor release-channel checks inside your private network.

## 5. Supply-chain admission vs. runtime enforcement

Understand how mirroring and digest pinning interact with Olivares AI's runtime security model:

- **Image admission is deny-closed:** When your Kubernetes admission controller verifies Cosign signatures and `@sha256:<digest>` against your private registry, an unsigned or mutated image is blocked before a pod starts.
- **Runtime observation vs. enforcement:** Once running, Olivares AI observation (collectors and audit ingestion) is out-of-band, whereas engine-backed enforcement hooks (such as the Claude Code hook) fail **deny-closed** if the engine becomes unreachable. Mirroring verified images into an internal, highly available registry prevents node replacements or pod reschedules from stalling on upstream Docker Hub rate limits or external network outages.

## Verification summary

| Step | Command | Expected outcome |
|---|---|---|
| Digest equality | `test "$(crane digest "$PRIVATE_REPO:$tag")" = "$DIGEST"` | Exit code `0` (exact SHA-256 match) |
| Mirrored signature | `cosign verify "$PRIVATE_REPO@$DIGEST" --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | Verified keyless signature on private registry |
| Mirrored SBOM | `cosign verify-attestation "$PRIVATE_REPO@$DIGEST" --type spdxjson --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"` | Verified SPDX attestation on private registry |
| Architecture list | `crane manifest "$PRIVATE_REPO@$DIGEST" \| jq -r '.manifests[].platform \| "\(.os)/\(.architecture)"'` | Lists `linux/amd64` and `linux/arm64` |

## Troubleshooting

| Symptom | Likely cause | Resolution |
|---|---|---|
| `TOOMANYREQUESTS` from Docker Hub | Anonymous pull rate limit reached on `docker.io`. | Authenticate with `docker login` or switch `SOURCE_REPO` to `ghcr.io/olivaresai/olivares` (identical digest). |
| `cosign verify` fails on private registry after copy | Used `docker pull`/`docker push` or `crane copy`, which omits Cosign signature/attestation tags. | Use `cosign copy "$REF" "$PRIVATE_REPO:$tag"` to transfer signatures and attestations alongside the image. |
| Digest changes after pushing to private registry | Docker re-compressed layers or converted the manifest list to a single-platform manifest. | Avoid `docker pull`/`docker push` for mirroring; use `cosign copy` so the multi-arch OCI index digest stays identical. |
| `cosign verify` fails with certificate identity mismatch | `--certificate-identity` tag includes a leading `v` or does not match the resolved `$tag`. | Ensure `$tag` has no leading `v` and matches the exact GitHub release tag. |
| Private registry rejects OCI referrer artifacts | Legacy registry does not support Cosign tag-based or OCI 1.1 referrer storage. | Upgrade the registry or enable OCI artifact / Cosign support on the target repository. |

## Operational checklist

- Upstream release tag resolved to an immutable `@sha256:<digest>` before verification.
- Keyless Cosign signature, `spdxjson` SBOM, `openvex`, and `slsa-verifier` checks all exited `0`.
- Image, signatures, and attestations mirrored with `cosign copy` (never re-pushed via `docker push`).
- Mirrored digest confirmed identical to upstream digest and re-verified directly against the private registry.
- All Docker Compose, Kubernetes, and Helm deployments reference `@sha256:<digest>` with `OLIVARES_TOOL_RELEASE_CHECK` left unset.
