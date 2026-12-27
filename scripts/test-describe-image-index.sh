#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# scripts/describe-image-index.sh against a stubbed registry and signer (no network). The stub keeps one index per
# digest and writes what `imagetools create` was asked for.
# NO `set -e`: the battery reports through check().
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/olivares-describe.XXXXXX")" || exit 1
# A noexec temporary directory cannot hold the stubs (see test-resolve-bare-manifest-digest.sh).
printf '#!/bin/sh\nexit 0\n' >"$WORK/.probe" && chmod +x "$WORK/.probe"
if ! "$WORK/.probe" 2>/dev/null; then
	rm -rf "$WORK"
	WORK="$(mktemp -d "$ROOT/.tmpexec.XXXXXX")" || exit 1
fi
trap 'rm -rf "$WORK"' EXIT HUP INT TERM

pass=0
fail=0
check() {
	if [ "$2" -eq 0 ]; then
		pass=$((pass + 1))
		printf '  ok    %s\n' "$1"
	else
		fail=$((fail + 1))
		printf '  FAIL  %s\n' "$1"
		cat "$WORK/err"
	fi
}

# The script under test, beside a signer that only records what it was asked to sign.
mkdir -p "$WORK/repo/scripts" "$WORK/repo/packaging/container" "$WORK/bin" "$WORK/reg"
cp "$ROOT/scripts/describe-image-index.sh" "$WORK/repo/scripts/"
printf '#!/usr/bin/env bash\nprintf "%%s\\n" "$*" >>"$STUB/signed"\n' >"$WORK/repo/scripts/cosign-verified.sh"

cat >"$WORK/bin/docker" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
[ "$1 $2" = "buildx imagetools" ] || exit 9
verb="$3"
shift 3
case "$verb" in
inspect)
	if [ "$1" = --raw ]; then
		cat "$STUB/reg/${2##*@sha256:}"
	else
		jq -n --rawfile d "$STUB/tag" '{digest: ($d | rtrimstr("\n"))}'
	fi
	;;
create)
	filter=.
	while [ $# -gt 1 ]; do
		case "$1" in
		--annotation)
			kv="${2#index:}"
			filter="$filter | .annotations[$(jq -n --arg k "${kv%%=*}" '$k')] = $(jq -n --arg v "${kv#*=}" '$v')"
			;;
		esac
		shift 2
	done
	jq "${STUB_FILTER:-.} | $filter" "$STUB/reg/${1##*@sha256:}" >"$STUB/new"
	d="$(sha256sum <"$STUB/new" | cut -d' ' -f1)"
	mv "$STUB/new" "$STUB/reg/$d"
	echo "sha256:$d" >"$STUB/tag"
	;;
*) exit 9 ;;
esac
STUB
chmod +x "$WORK/bin/docker"

INDEX='{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[{"digest":"sha256:aa","platform":{"architecture":"amd64","os":"linux"}},{"digest":"sha256:bb","platform":{"architecture":"arm64","os":"linux"}}]}'
SRC="$(printf '%s' "$INDEX" | sha256sum | cut -d' ' -f1)"
printf '%s' "$INDEX" >"$WORK/reg/$SRC"
DOCKERFILE="$WORK/repo/packaging/container/Dockerfile.release"

run() { # run extra-env...
	: >"$WORK/out"
	: >"$WORK/signed"
	env PATH="$WORK/bin:$PATH" STUB="$WORK" OCI_IMAGE_REPO=ghcr.io/foo/bar RELEASE_VERSION=1.2.3 \
		SRC_DIGEST="sha256:$SRC" RELEASE_CREATED=2026-12-23T10:00:00Z SOURCE_REPOSITORY_URL=https://github.com/foo/bar GITHUB_OUTPUT="$WORK/out" "$@" \
		bash "$WORK/repo/scripts/describe-image-index.sh" >"$WORK/stdout" 2>"$WORK/err"
	rc=$?
}

echo "describe-image-index: the package page's text, on the index, signed"

cp "$ROOT/packaging/container/Dockerfile.release" "$DOCKERFILE"
run
new="$(sed -n 's/^digest=sha256://p' "$WORK/out")"
[ "$rc" -eq 0 ] && [ -n "$new" ] && [ "$new" != "$SRC" ] && grep -qx 'image=ghcr.io/foo/bar' "$WORK/out"
check "the shipped Dockerfile's description reaches the index, and the output is the new digest" $?
jq -e --argjson old "$INDEX" '.manifests == $old.manifests
	and .annotations["org.opencontainers.image.source"] == "https://github.com/foo/bar"
	and .annotations["org.opencontainers.image.licenses"] == "AGPL-3.0-only"
	and (.annotations["org.opencontainers.image.description"] | startswith("Olivares AI Community: "))' "$WORK/reg/${new:-none}" >/dev/null 2>>"$WORK/err"
check "the images keep their digests; description, source and license are there" $?
# Artifact Hub takes its metadata from the index alone once the index holds any key it reads, so the index must hold
# the whole set the images carry, and the same values as the images' labels.
jq -e '.annotations as $a
	| $a["org.opencontainers.image.created"] == "2026-12-23T10:00:00Z"
	and $a["org.opencontainers.image.title"] == "olivares"
	and $a["org.opencontainers.image.version"] == "1.2.3"
	and $a["org.opencontainers.image.vendor"] == "Olivares AI"
	and $a["io.artifacthub.package.readme-url"] == "https://raw.githubusercontent.com/foo/bar/1.2.3/README.md"
	and $a["io.artifacthub.package.logo-url"] == "https://raw.githubusercontent.com/foo/bar/1.2.3/.github/assets/olivares-icon-badge.svg"
	and $a["io.artifacthub.package.license"] == "AGPL-3.0-only"
	and $a["io.artifacthub.package.category"] == "ai-machine-learning"
	and ($a["io.artifacthub.package.keywords"] | contains("claude-code"))' "$WORK/reg/${new:-none}" >/dev/null 2>>"$WORK/err"
check "the index carries the OCI and Artifact Hub metadata the images carry, tag-bound URLs included" $?
[ "$(cat "$WORK/signed")" = "sign --yes ghcr.io/foo/bar@sha256:${new}" ]
check "exactly the new index is signed, by digest" $?

run STUB_FILTER='.manifests |= .[:1]'
[ "$rc" -ne 0 ] && [ ! -s "$WORK/signed" ] && [ ! -s "$WORK/out" ]
check "an index that lost an image is refused: no signature, no digest" $?

run SRC_DIGEST=latest
[ "$rc" -ne 0 ] && [ ! -s "$WORK/signed" ]
check "a source that is not a digest is refused" $?

run RELEASE_CREATED=yesterday
[ "$rc" -ne 0 ] && [ ! -s "$WORK/signed" ] && grep -q 'not a UTC timestamp' "$WORK/err"
check "a creation time that is not a UTC timestamp is refused" $?

run RELEASE_TAG=v9.9.9
new_tag="$(sed -n 's/^digest=sha256://p' "$WORK/out")"
[ "$rc" -eq 0 ] && jq -e '.annotations["io.artifacthub.package.readme-url"] == "https://raw.githubusercontent.com/foo/bar/v9.9.9/README.md"
	and .annotations["org.opencontainers.image.version"] == "1.2.3"' "$WORK/reg/${new_tag:-none}" >/dev/null 2>>"$WORK/err"
check "the README and logo URLs follow the release tag, the version annotation the version" $?

run SOURCE_REPOSITORY_URL=https://example.test/foo/bar
[ "$rc" -ne 0 ] && [ ! -s "$WORK/signed" ]
check "a source that is not a GitHub repository URL is refused" $?

cp "$ROOT/packaging/container/Dockerfile.release" "$DOCKERFILE"
sed -i '/io\.artifacthub\.package\.category=/d' "$DOCKERFILE"
run
[ "$rc" -ne 0 ] && [ ! -s "$WORK/signed" ] && grep -q 'exactly one io.artifacthub.package.category label' "$WORK/err"
check "a Dockerfile without an Artifact Hub label is refused" $?

cp "$ROOT/packaging/container/Dockerfile.release" "$DOCKERFILE"
sed -i '/image\.description=/d' "$DOCKERFILE"
run
[ "$rc" -ne 0 ] && [ ! -s "$WORK/signed" ] && grep -q 'exactly one image description' "$WORK/err"
check "a Dockerfile without the description is refused" $?

echo "$pass passed, $fail failed"
[ "$fail" -eq 0 ]
