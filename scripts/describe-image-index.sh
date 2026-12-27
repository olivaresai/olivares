#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# describe-image-index.sh: put the description, source and license on the release's multi-architecture index,
# where a container registry reads them, and sign the result.
#
# GitHub's package page takes them from the annotations of the index, not from the labels of the images in it.
# GoReleaser builds the index with `docker manifest create`, which cannot write annotations. This script writes the
# same index again with them.
#
# Artifact Hub reads an index the other way round: as soon as the index carries any of the keys it needs, it takes
# its metadata from the index annotations ALONE and never looks at the labels of the images inside. So the index
# carries the whole set the images carry (OCI: created, title, description, version, vendor, source, licenses;
# Artifact Hub: readme-url, logo-url, license, category, keywords), taken from the same text as the images:
# the static ones from Dockerfile.release, the version-bound ones from the release tag. The images inside keep their digests; the index gets a new one, so it is signed here
# and its digest is what provenance and attestations must name.
#
# Env in:
#   OCI_IMAGE_REPO         e.g. ghcr.io/olivaresai/olivares
#   RELEASE_VERSION        version without a leading v
#   SRC_DIGEST             digest of the index GoReleaser pushed (scripts/resolve-bare-manifest-digest.sh)
#   SOURCE_REPOSITORY_URL  the repository the image is built from
#   RELEASE_TAG            optional; the tag the README and logo URLs are bound to (default: RELEASE_VERSION)
#   RELEASE_CREATED        optional; UTC timestamp YYYY-MM-DDTHH:MM:SSZ (default: the commit date of HEAD, which is
#                          what GoReleaser puts in the images' org.opencontainers.image.created)
# Outputs (stdout + $GITHUB_OUTPUT when set): image, digest.
set -euo pipefail

fail() {
	printf '::error::describe-image-index: %s\n' "$*" >&2
	exit 1
}

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
for v in OCI_IMAGE_REPO RELEASE_VERSION SOURCE_REPOSITORY_URL; do
	[ -n "${!v:-}" ] || fail "$v is empty"
done
[[ "${SRC_DIGEST:-}" =~ ^sha256:[0-9a-f]{64}$ ]] || fail "SRC_DIGEST '${SRC_DIGEST:-}' is not a sha256 digest"

DOCKERFILE="$ROOT/packaging/container/Dockerfile.release"
# One text: the labels the images already carry. label KEY prints the value of the one LABEL line holding KEY.
label() {
	local key="${1//./\\.}" out
	out="$(sed -En "s/^(LABEL +| +)${key}=\"(.*)\"( \\\\)?\$/\\2/p" "$DOCKERFILE")"
	[ -n "$out" ] && [[ "$out" != *$'\n'* ]] || fail "Dockerfile.release does not carry exactly one $1 label"
	printf '%s' "$out"
}
description="$(sed -n 's/^ *org\.opencontainers\.image\.description="\(.*\)" \\$/\1/p' "$DOCKERFILE")"
[ -n "$description" ] && [[ "$description" != *$'\n'* ]] || fail "Dockerfile.release does not carry exactly one image description"
[ "${#description}" -le 512 ] || fail "the image description has ${#description} characters; GitHub shows at most 512"

tag_ref="${RELEASE_TAG:-$RELEASE_VERSION}"
created="${RELEASE_CREATED:-}"
if [ -z "$created" ]; then
	created="$(TZ=UTC "${GIT_BIN:-git}" -C "$ROOT" log -1 --date=format-local:%Y-%m-%dT%H:%M:%SZ --format=%cd HEAD 2>/dev/null)" ||
		fail "cannot read the commit date; set RELEASE_CREATED"
fi
[[ "$created" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ ]] || fail "created '${created}' is not a UTC timestamp"
case "$SOURCE_REPOSITORY_URL" in
https://github.com/*/*) raw="https://raw.githubusercontent.com/${SOURCE_REPOSITORY_URL#https://github.com/}/${tag_ref}" ;;
*) fail "SOURCE_REPOSITORY_URL '${SOURCE_REPOSITORY_URL}' is not a https://github.com/<owner>/<name> URL" ;;
esac

# The whole set, in one place: the annotation key and its value. The same keys are asked of the index on the way back.
want='{}'
annotations=()
ann() {
	annotations+=(--annotation "index:$1=$2")
	want="$(jq -c --arg k "$1" --arg v "$2" '.[$k] = $v' <<<"$want")"
}
# Assigned first, not read inside the call: a missing label must stop the script, and a failure inside a
# command substitution that is only an argument would not.
title="$(label org.opencontainers.image.title)"
vendor="$(label org.opencontainers.image.vendor)"
licenses="$(label org.opencontainers.image.licenses)"
hub_license="$(label io.artifacthub.package.license)"
hub_category="$(label io.artifacthub.package.category)"
hub_keywords="$(label io.artifacthub.package.keywords)"
ann org.opencontainers.image.created "$created"
ann org.opencontainers.image.title "$title"
ann org.opencontainers.image.description "$description"
ann org.opencontainers.image.version "$RELEASE_VERSION"
ann org.opencontainers.image.vendor "$vendor"
ann org.opencontainers.image.source "$SOURCE_REPOSITORY_URL"
ann org.opencontainers.image.licenses "$licenses"
ann io.artifacthub.package.readme-url "${raw}/README.md"
ann io.artifacthub.package.logo-url "${raw}/.github/assets/olivares-icon-badge.svg"
ann io.artifacthub.package.license "$hub_license"
ann io.artifacthub.package.category "$hub_category"
ann io.artifacthub.package.keywords "$hub_keywords"

src="${OCI_IMAGE_REPO}@${SRC_DIGEST}"
tag="${OCI_IMAGE_REPO}:${RELEASE_VERSION}"
children="$(docker buildx imagetools inspect --raw "$src" | jq -ecS .manifests)" || fail "cannot read the images of ${src}"

docker buildx imagetools create "${annotations[@]}" \
	--tag "$tag" "$src" || fail "cannot write the described index to ${tag}"

digest="$(docker buildx imagetools inspect "$tag" --format '{{json .Manifest}}' | jq -er .digest)" || fail "cannot resolve ${tag}"
[[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]] || fail "resolved '${digest}' for ${tag}, which is not a sha256 digest"
ref="${OCI_IMAGE_REPO}@${digest}"
# Read back before signing: the same images, and every annotation a registry or Artifact Hub will read.
docker buildx imagetools inspect --raw "$ref" |
	jq -e --argjson children "$children" --argjson want "$want" \
		'.manifests == $children and (.annotations as $a | all($want | to_entries[]; $a[.key] == .value))' >/dev/null ||
	fail "${ref} does not hold the images of ${src} with its annotations; nothing is signed"

bash "$ROOT/scripts/cosign-verified.sh" sign --yes "$ref"

echo "described ${tag} -> ${digest}"
if [ -n "${GITHUB_OUTPUT:-}" ]; then
	printf 'image=%s\ndigest=%s\n' "$OCI_IMAGE_REPO" "$digest" >>"$GITHUB_OUTPUT"
fi
