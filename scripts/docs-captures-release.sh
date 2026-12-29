#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Regenerate the published console, README and gallery images from a digest-pinned candidate.
# The managed MCP view needs a binary serving Olivares AI Engineer. The full gallery also
# includes views served by Olivares AI Business. A missing reference fails on every edition.
# Usage: scripts/docs-captures-release.sh <release tag> <image digest>             a PUBLISHED image
#        scripts/docs-captures-release.sh "$release_tag" "$image_digest"
#        scripts/docs-captures-release.sh --binary <binary> <sha256 of the binary> <version>   not published yet
#        scripts/docs-captures-release.sh --archive <OCI image archive> <image digest> <version>
# The digest comes from the release record (or, for a candidate, from the build that made it); the run refuses a tag,
# a binary or an archive whose digest is another. A binary or an archive also names the version it carries, the
# candidate's number MAJOR.MINOR-rc.N (1.0-rc.1) or a release's MAJOR.MINOR[.PATCH], and the binary must answer exactly
# that version: rc.1 is not rc.10, and a SNAPSHOT built under a candidate's draft is no candidate. An archive is an OCI layout (`docker save`, or skopeo's oci-archive):
# its index.json names the one image, whose digest is the manifest's, and the binary comes out of its layers.
# Needs curl (published only), jq and tar. The binary comes out of the image's layers over the registry HTTP API, or out of
# the archive, so no container runtime is required. The run is then scripts/docs-captures.sh with OLIVARES_BIN set and
# PUBLICAR=1: it boots the released binary on loopback, seeds the demo estate, drives Chromium through
# every view in both themes, copies the PNGs and manifest.json to docs-site/public/console, and records
# the image reference in the manifest. It also writes the README and gallery WebP pairs listed in
# scripts/docs-captures-publications.txt at their paths. It finishes by checking that every capture a docs page references
# was taken by this invocation and has the recorded bytes at its published path.
# The estate it photographs is the demo dataset (scripts/seed-demo-dataset.py): its AI tools, Claude Code and
# Antigravity first, then OpenCode, Kimi Code, Codex, Grok Build, Qwen Code, DeepSeek and Mistral Vibe, answer
# recorded conversations through stand-ins (scripts/demo-tools), so no vendor account and no network are involved.
# ponytail: the released binary runs with your environment, in your worktree. The image is ours and digest-pinned;
# run this from a disposable worktree and a user without credentials. Upgrade trigger: before it runs any image
# the Olivares organization did not publish, put every binary call behind `env -i` and a sandbox.
# A capture whose visible text shows a path of this host fails the run; pass a TMPDIR outside /workspace and /home
# when a view needs one. The run boots an engine and a browser: on a shared host start it under that host's job
# wrapper so that two heavy runs do not overlap.
# The Settings view prints the language names in their own scripts: the host needs a font that covers Chinese, Japanese
# and Korean (Debian: fonts-noto-cjk). Without one the run stops on that view, because a capture of missing-glyph boxes
# is not published.
# DOCS_CAPTURE_ALLOW_PAID_CAPABILITIES=1 photographs the other views of a Community binary that serves the paid
# access graph or identity inventory (the harness refuses such a binary otherwise).
# scripts/docs-captures-held.txt lists the views every run leaves out (id, UTC date, decision maker, reason), so
# their published captures stay as they are: run as written above, the command never overwrites a held image.
# DOCS_CAPTURE_SKIP='id|id' leaves further views out of one run.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
REPO=olivaresai/olivares
REGISTRY=https://registry-1.docker.io/v2
MODE=published
case "${1:-}" in
  --binary | --archive)
    MODE="${1#--}"
    LOCAL="${2:-}"
    EXPECT_DIGEST="${3:-}"
    CANDIDATE="${4:-}"
    [[ "$CANDIDATE" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*))?(-rc\.[1-9][0-9]*)?$ ]] || EXPECT_DIGEST=""
    [ -f "$LOCAL" ] && [ ! -L "$LOCAL" ] || { echo "$1 names no regular file: $LOCAL" >&2; exit 2 ;}
    ;;
  *)
    TAG="${1:-}"
    EXPECT_DIGEST="${2:-}"
    [[ "$TAG" =~ ^[0-9]+\.[0-9]+(\.[0-9]+)?$ ]] || EXPECT_DIGEST=""
    ;;
esac
if ! [[ "$EXPECT_DIGEST" =~ ^sha256:[0-9a-f]{64}$ ]]; then
  echo "usage: $0 <release tag> <image digest, sha256:...>" >&2
  echo "       $0 --binary <binary> <sha256 of the binary> <version, MAJOR.MINOR-rc.N or MAJOR.MINOR[.PATCH]>" >&2
  echo "       $0 --archive <OCI image archive> <image digest> <version, MAJOR.MINOR-rc.N or MAJOR.MINOR[.PATCH]>" >&2
  exit 2
fi

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
HDR="$WORK/auth.hdr"
# HTTP/1.1: over HTTP/2 the registry's CDN refuses the connection for some layers (curl 35 before the first byte).
CURL=(curl -q -fsSL --http1.1 --proto '=https' --proto-redir '=https' --tlsv1.2 --max-redirs 3 --max-time 900
  --max-filesize 700000000 --retry 8 --retry-delay 3 --retry-all-errors)

# An anonymous pull token, valid for about five minutes, so each request gets a fresh one. It travels in a
# header file, never in argv.
auth() {
  local token
  { set +x; } 2>/dev/null
  token="$("${CURL[@]}" "https://auth.docker.io/token?service=registry.docker.io&scope=repository:$REPO:pull" | jq -er .token)" || return 1
  (umask 077 && printf 'Authorization: Bearer %s\n' "$token" >"$HDR")
}
reg() { auth || return 1; "${CURL[@]}" -H "@$HDR" "$@"; }
# The CDN also cuts some layers mid-transfer, and one curl invocation does not get past the cut. Resume with a fresh
# token until the file has the size the manifest declares. A failed token request, an HTTP error or a size limit stops
# the run at once with the real cause; only a cut connection is retried (at most 40 times, one line per cut). The digest
# check that follows decides whether the bytes are right.
fetch_layer() {
  local digest="$1" want="$2" out="$3" try=0 rc
  [[ "$want" =~ ^[1-9][0-9]*$ ]] || { echo "layer $digest: the manifest declares no usable size: '$want'" >&2; return 1; }
  : >"$out"
  while [ "$(stat -c %s "$out")" -lt "$want" ]; do
    try=$((try + 1))
    [ "$try" -le 40 ] || { echo "layer $digest stopped at $(stat -c %s "$out") of $want bytes after 40 tries" >&2; return 1; }
    auth || { echo "layer $digest: the registry token request failed" >&2; return 1; }
    rc=0
    "${CURL[@]}" -H "@$HDR" -C - -o "$out" "$REGISTRY/$REPO/blobs/$digest" 2>"$WORK/curl.err" || rc=$?
    case "$rc" in
      0) ;;
      22 | 63) echo "layer $digest: curl exit $rc, not a cut connection: $(tail -n 1 "$WORK/curl.err")" >&2; return 1 ;;
      *) echo "layer ${digest:7:12}: connection cut at $(stat -c %s "$out") of $want bytes (curl $rc, try $try), resuming" >&2 ;;
    esac
  done
}

sha() { sha256sum "$1" | cut -d' ' -f1; }

ACCEPT_INDEX='Accept: application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json'
ACCEPT_MANIFEST='Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json'

# Where a layer comes from. Published: the registry, resumed over cut connections. Archive: its blob, read out of the tar.
get_layer() { # digest, declared size, output file
  if [ "$MODE" = published ]; then fetch_layer "$1" "$2" "$3"; else tar -xOf "$LOCAL" "${PFX}blobs/sha256/${1#sha256:}" >"$3"; fi
}

case "$MODE" in
published)
  reg -H "$ACCEPT_INDEX" -D "$WORK/index.hdr" -o "$WORK/index.json" "$REGISTRY/$REPO/manifests/$TAG"
  IMAGE_DIGEST="$(tr -d '\r' <"$WORK/index.hdr" | awk -F': ' 'tolower($1) == "docker-content-digest" { print $2 }')"
  [[ "$IMAGE_DIGEST" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "no image digest for $REPO:$TAG" >&2; exit 1; }
  [ "sha256:$(sha "$WORK/index.json")" = "$IMAGE_DIGEST" ] || { echo "the image index does not hash to $IMAGE_DIGEST" >&2; exit 1; }
  [ "$IMAGE_DIGEST" = "$EXPECT_DIGEST" ] || { echo "$REPO:$TAG is $IMAGE_DIGEST, expected $EXPECT_DIGEST" >&2; exit 1; }
  echo "==> $REPO:$TAG = $IMAGE_DIGEST"

  AMD64="$(jq -er '.manifests[] | select(.platform.os == "linux" and .platform.architecture == "amd64") | .digest' "$WORK/index.json")"
  [[ "$AMD64" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "no linux/amd64 manifest in $IMAGE_DIGEST" >&2; exit 1; }
  reg -H "$ACCEPT_MANIFEST" -o "$WORK/manifest.json" "$REGISTRY/$REPO/manifests/$AMD64"
  [ "sha256:$(sha "$WORK/manifest.json")" = "$AMD64" ] || { echo "the amd64 manifest does not hash to $AMD64" >&2; exit 1; }
  IMAGE_REF="$REPO@$IMAGE_DIGEST"
  ;;
archive)
  tar -tf "$LOCAL" >"$WORK/archive.list" || { echo "$LOCAL is not a readable tar archive" >&2; exit 1; }
  # Some tools write the members as ./index.json.
  PFX=""
  grep -qxF ./index.json "$WORK/archive.list" && PFX=./
  grep -qxF "${PFX}index.json" "$WORK/archive.list" || { echo "$LOCAL is not an OCI layout archive: no index.json" >&2; exit 1; }
  tar -xOf "$LOCAL" "${PFX}index.json" >"$WORK/index.json"
  IMAGE_DIGEST="$(jq -er 'if (.manifests | length) == 1 then .manifests[0].digest else error("the archive holds more than one image") end' "$WORK/index.json")" ||
    { echo "$LOCAL names no single image in index.json" >&2; exit 1; }
  [[ "$IMAGE_DIGEST" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "bad image digest in $LOCAL: $IMAGE_DIGEST" >&2; exit 1; }
  [ "$IMAGE_DIGEST" = "$EXPECT_DIGEST" ] || { echo "$LOCAL is $IMAGE_DIGEST, expected $EXPECT_DIGEST" >&2; exit 1; }
  tar -xOf "$LOCAL" "${PFX}blobs/sha256/${IMAGE_DIGEST#sha256:}" >"$WORK/top.json" || { echo "$LOCAL holds no blob $IMAGE_DIGEST" >&2; exit 1; }
  [ "sha256:$(sha "$WORK/top.json")" = "$IMAGE_DIGEST" ] || { echo "the archive's image does not hash to $IMAGE_DIGEST" >&2; exit 1; }
  echo "==> $LOCAL = $IMAGE_DIGEST"
  if jq -e 'has("layers")' "$WORK/top.json" >/dev/null; then
    cp "$WORK/top.json" "$WORK/manifest.json"
  else
    AMD64="$(jq -er '.manifests[] | select(.platform.os == "linux" and .platform.architecture == "amd64") | .digest' "$WORK/top.json")"
    [[ "$AMD64" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "no linux/amd64 manifest in $IMAGE_DIGEST" >&2; exit 1; }
    tar -xOf "$LOCAL" "${PFX}blobs/sha256/${AMD64#sha256:}" >"$WORK/manifest.json" || { echo "$LOCAL holds no blob $AMD64" >&2; exit 1; }
    [ "sha256:$(sha "$WORK/manifest.json")" = "$AMD64" ] || { echo "the amd64 manifest does not hash to $AMD64" >&2; exit 1; }
  fi
  IMAGE_REF="local-candidate@$IMAGE_DIGEST"
  ;;
binary)
  [ -x "$LOCAL" ] || { echo "$LOCAL is not executable" >&2; exit 1; }
  [ "sha256:$(sha "$LOCAL")" = "$EXPECT_DIGEST" ] || { echo "$LOCAL is sha256:$(sha "$LOCAL"), expected $EXPECT_DIGEST" >&2; exit 1; }
  BIN="$LOCAL"
  IMAGE_REF="local-candidate@$EXPECT_DIGEST"
  echo "==> $LOCAL = $EXPECT_DIGEST"
  ;;
esac

# The binary is one regular file in one layer. Scan from the last layer; each blob is checked against its digest,
# an unreadable layer stops the run, and a layer that deletes the binary (an OCI whiteout) ends the scan.
[ "$MODE" = binary ] || BIN=""
LAYERS=""
[ "$MODE" = binary ] || LAYERS="$(jq -r '.layers | reverse | .[].digest' "$WORK/manifest.json")"
for layer in $LAYERS; do
  [[ "$layer" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "bad layer digest in the manifest: $layer" >&2; exit 1; }
  blob="$WORK/layer.tgz"
  size="$(jq -er --arg d "$layer" '.layers[] | select(.digest == $d) | .size' "$WORK/manifest.json")"
  get_layer "$layer" "$size" "$blob"
  [ "sha256:$(sha "$blob")" = "$layer" ] || { echo "layer $layer failed its digest" >&2; exit 1; }
  tar -tzf "$blob" >"$WORK/layer.list" || { echo "layer $layer is not a readable gzip tar" >&2; exit 1; }
  if grep -qxF 'usr/local/bin/.wh.olivares' "$WORK/layer.list"; then
    echo "layer $layer deletes usr/local/bin/olivares" >&2
    exit 1
  fi
  if grep -qxF 'usr/local/bin/olivares' "$WORK/layer.list"; then
    member="$(tar -tvzf "$blob" usr/local/bin/olivares | head -n 1)"
    [[ "$member" == -* ]] || { echo "usr/local/bin/olivares in layer $layer is not a regular file: $member" >&2; exit 1; }
    mkdir -p "$WORK/bin"
    tar -xzf "$blob" -C "$WORK/bin" --no-same-owner --no-same-permissions usr/local/bin/olivares
    BIN="$WORK/bin/usr/local/bin/olivares"
    chmod 0700 "$BIN"
    break
  fi
  rm -f "$blob"
done
[ -f "$BIN" ] && [ ! -L "$BIN" ] || { echo "no usr/local/bin/olivares in the amd64 layers of $IMAGE_REF" >&2; exit 1; }
VERSION="$(cd "$WORK" && env -i PATH=/usr/bin:/bin HOME="$WORK" "$BIN" version)"
# A published tag names its release, and a binary or an archive the version it was given; the binary answers
# «olivares <version> <edition> (…)», so the space after the version keeps rc.1 from matching rc.10.
if [ "$MODE" = published ]; then
  [[ "$VERSION" == "olivares $TAG "* ]] || { echo "the extracted binary is not release $TAG: $VERSION" >&2; exit 1; }
else
  [[ "$VERSION" == "olivares $CANDIDATE "* ]] || { echo "the binary is not candidate $CANDIDATE: $VERSION" >&2; exit 1; }
fi
echo "==> $VERSION"

# The record names the image by digest alone: JSON takes no release mark, so a tag there would
# be a version token the release census refuses once it equals the canon.
. "$ROOT/scripts/lib/capture-publications.sh"
. "$ROOT/scripts/lib/capture-refs.sh"
held="$(capture_hold_decisions "$ROOT/scripts/docs-captures-held.txt")" || exit 2
if [ -n "$held" ]; then
  printf 'Held captures (view, UTC date, decision maker, reason)\n%s\n' "$held"
else
  echo "Held captures: none"
fi
run="$ROOT/web/playwright-report/docs"
receipt="$WORK/manifest.json"
rc=0
OLIVARES_BIN="$BIN" DOCS_CAPTURE_IMAGE="$IMAGE_REF" DOCS_CAPTURE_RECEIPT="$receipt" PUBLICAR=1 \
  bash "${DOCS_CAPTURES_RUN:-$ROOT/scripts/docs-captures.sh}" || rc=$?
if [ ! -s "$receipt" ]; then
  echo "The capture harness produced no manifest for this invocation" >&2
  refs="$(referenced_captures "$ROOT")" || exit 2
  while IFS= read -r png; do
    [ -z "$png" ] || printf 'Referenced image was not taken by this run: /console/%s\n' "$png" >&2
  done <<<"$refs"
  targets="$(publication_targets "$ROOT")" || exit 2
  while read -r id _ stem; do
    [ -n "$id" ] || continue
    for theme in light dark; do printf 'Publication has no take: %s-%s.webp\n' "$stem" "$theme" >&2; done
  done <<<"$targets"
  [ "$rc" -ne 0 ] || rc=1
  exit "$rc"
fi
jq -e --arg sha "$(sha "$BIN")" --arg image "$IMAGE_REF" \
  '.binary_sha256 == $sha and .release_image == $image and .tree_dirty == false' "$receipt" >/dev/null ||
  { echo "Capture receipt does not identify the clean run of $IMAGE_REF" >&2; exit 1; }
jq '.commit = null' "$receipt" | cmp -s - "$ROOT/docs-site/public/console/manifest.json" ||
  { echo "The published manifest differs from the capture receipt" >&2; rc=1; }
check_referenced_takes "$ROOT" "$run" "$receipt" || rc=1
check_publications "$ROOT" "$run" || rc=1
exit "$rc"
