#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Drives scripts/docs-captures-release.sh (or $RELEASE_SCRIPT) through a fake registry: a curl shim that answers the
# token, the index, the manifest and the layer, so the script runs from its first request to the check of the version
# of the extracted binary, with no network and without starting an engine. It exists because the script broke at run
# time (an edit removed three definitions) and `bash -n` could not see it. Each case is refused or accepted as the
# script's own checks say: a cut layer is resumed, a corrupt one fails its digest, an HTTP error stops with its cause,
# a manifest with no size is refused, a tag that resolves to another image is refused.
set -euo pipefail
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
SCRIPT="${RELEASE_SCRIPT:-$ROOT/scripts/docs-captures-release.sh}"
for tool in jq tar gzip sha256sum; do command -v "$tool" >/dev/null || { echo "FAIL $tool is needed" >&2; exit 2; }; done
# The shim and the fake binary must execute, and /tmp is noexec in these containers: use the repository's own probe.
. "$ROOT/scripts/lib/exec-tmpdir.sh"
EXEC_TMP="$(olivares_exec_tmpdir)" || { echo "FAIL no executable temporary directory; set OLIVARES_EXEC_TMPDIR" >&2; exit 2; }
T="$(mktemp -d "$EXEC_TMP/release-test.XXXXXX")"
trap 'rm -rf "$T"' EXIT

# A registry in $T/<name>: one layer holding usr/local/bin/olivares (it prints a version that is NOT the tag, so the
# run ends at the version check), a manifest, an index, and the curl shim.
registry() { # name, layer mode, declared size ("" = the real one)
  local d="$T/$1" size layer manifest
  mkdir -p "$d/tree/usr/local/bin" "$d/bin"
  printf '#!/bin/sh\necho "olivares 9.9 (fake)"\n' >"$d/tree/usr/local/bin/olivares"
  chmod 0755 "$d/tree/usr/local/bin/olivares"
  tar -czf "$d/layer.tgz" -C "$d/tree" usr
  layer="$(sha256sum "$d/layer.tgz" | cut -d' ' -f1)"
  size="${3:-$(stat -c %s "$d/layer.tgz")}"
  printf '{"layers":[{"digest":"sha256:%s","size":%s}]}' "$layer" "$size" >"$d/manifest.json"
  manifest="$(sha256sum "$d/manifest.json" | cut -d' ' -f1)"
  printf '{"manifests":[{"platform":{"os":"linux","architecture":"amd64"},"digest":"sha256:%s"}]}' "$manifest" >"$d/index.json"
  sha256sum "$d/index.json" | cut -d' ' -f1 >"$d/index.digest"
  printf '%s' "$2" >"$d/blob.mode"
  cat >"$d/bin/curl" <<'SHIM'
#!/usr/bin/env bash
out="" hdr="" url=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift ;;
    -D) hdr="$2"; shift ;;
    -C | -H | --max-time | --max-filesize | --retry | --retry-delay | --max-redirs | --proto | --proto-redir) shift ;;
    -*) ;;
    *) url="$1" ;;
  esac
  shift
done
d="$FAKE_REGISTRY"
case "$url" in
  *auth.docker.io/token*) printf '{"token":"fake"}' ;;
  */manifests/sha256:*) cp "$d/manifest.json" "$out" ;;
  */manifests/*)
    cp "$d/index.json" "$out"
    printf 'HTTP/2 200\r\ndocker-content-digest: sha256:%s\r\n\r\n' "$(cat "$d/index.digest")" >"$hdr" ;;
  */blobs/*)
    case "$(cat "$d/blob.mode")" in
      http-error) echo "curl: (22) The requested URL returned error: 404" >&2; exit 22 ;;
      cut-once)
        if [ ! -e "$d/cut.done" ]; then
          touch "$d/cut.done"
          head -c "$(($(stat -c %s "$d/layer.tgz") / 2))" "$d/layer.tgz" >"$out"
          echo "curl: (18) transfer closed with bytes remaining to read" >&2
          exit 18
        fi
        tail -c +"$(($(stat -c %s "$out") + 1))" "$d/layer.tgz" >>"$out" ;;
      corrupt) head -c "$(stat -c %s "$d/layer.tgz")" /dev/zero >"$out" ;;
      *) cp "$d/layer.tgz" "$out" ;;
    esac ;;
  *) echo "fake curl: unexpected url $url" >&2; exit 99 ;;
esac
SHIM
  chmod +x "$d/bin/curl"
}

fail=0
expect() { # case name, registry name, wanted text, [expected digest]
  local d="$T/$2" digest="${4:-sha256:$(cat "$T/$2/index.digest")}" out
  out="$(TMPDIR="$T" FAKE_REGISTRY="$d" PATH="$d/bin:$PATH" bash "$SCRIPT" 1.0.0 "$digest" 2>&1)" && out="(it exited 0) $out"
  if [[ "$out" == *"$3"* ]]; then printf 'ok   %s\n' "$1"; else printf 'FAIL %s: wanted "%s" in:\n%s\n' "$1" "$3" "$out" >&2; fail=1; fi
}

registry cut cut-once;       expect 'a layer cut once is resumed to the declared size and the run reaches the version check' cut 'is not release 1.0'
registry cutmsg cut-once;    expect 'the cut is reported, not hidden'                                                       cutmsg 'connection cut'
registry bad corrupt;        expect 'a corrupt layer fails its digest'                                                      bad 'failed its digest'
registry http http-error;    expect 'an HTTP error stops the run with its cause'                                            http 'curl exit 22'
registry nosize whole 0;     expect 'a manifest with no usable size is refused'                                             nosize 'declares no usable size'
registry other whole;        expect 'a tag that resolves to another image is refused'                                       other 'expected sha256:0000' "sha256:$(printf '0%.0s' {1..64})"

# A candidate that is not published: a binary with its sha256, or an OCI image archive with its digest. The harness
# itself is replaced by a stub that reports what it was given and stops (the wrapper's own checks after a real run are
# the publication checks below), so no engine or browser starts.
STUB="$T/harness-stub.sh"
printf '#!/usr/bin/env bash\necho "HARNESS bin=$OLIVARES_BIN image=$DOCS_CAPTURE_IMAGE publicar=$PUBLICAR"\nexit 7\n' >"$STUB"
expect_local() { # case name, wanted text, wrapper arguments...
  local name="$1" want="$2" out
  shift 2
  out="$(TMPDIR="$T" DOCS_CAPTURES_RUN="$STUB" bash "$SCRIPT" "$@" 2>&1)" && out="(it exited 0) $out"
  if [[ "$out" == *"$want"* ]]; then printf 'ok   %s\n' "$name"; else printf 'FAIL %s: wanted "%s" in:\n%s\n' "$name" "$want" "$out" >&2; fail=1; fi
}
ZERO="sha256:$(printf '0%.0s' {1..64})"
mkdir -p "$T/local"
printf '#!/bin/sh\necho "olivares 9.9-rc.1 Olivares AI Community (candidate)"\n' >"$T/local/olivares"
chmod 0755 "$T/local/olivares"
BINSHA="sha256:$(sha256sum "$T/local/olivares" | cut -d' ' -f1)"
expect_local 'a binary whose sha256 is another is refused' "expected $ZERO" --binary "$T/local/olivares" "$ZERO" 9.9-rc.1
expect_local 'a binary with its sha256 runs the harness, recorded as a local candidate, and publishes' \
  "HARNESS bin=$T/local/olivares image=local-candidate@$BINSHA publicar=1" --binary "$T/local/olivares" "$BINSHA" 9.9-rc.1
expect_local 'a binary that is not there is refused' 'names no regular file' --binary "$T/local/nothing" "$BINSHA" 9.9-rc.1
# A candidate run names the candidate it photographs, and the binary must answer exactly that number: rc.1 is not
# rc.10, and a SNAPSHOT built under a candidate's draft is no candidate.
expect_local 'a candidate run without its number is refused' 'usage:' --binary "$T/local/olivares" "$BINSHA"
expect_local 'a malformed candidate number is refused' 'usage:' --binary "$T/local/olivares" "$BINSHA" 9.9-rc.01
expect_local 'a candidate number that is a tag name is refused' 'usage:' --binary "$T/local/olivares" "$BINSHA" community-9.9-rc.1
expect_local 'a binary that answers rc.1 is not candidate rc.10' 'is not candidate 9.9-rc.10' --binary "$T/local/olivares" "$BINSHA" 9.9-rc.10
printf '#!/bin/sh\necho "olivares 9.9-SNAPSHOT-0123abcd Olivares AI Community (snapshot)"\n' >"$T/local/snapshot"
chmod 0755 "$T/local/snapshot"
SNAPSHA="sha256:$(sha256sum "$T/local/snapshot" | cut -d' ' -f1)"
expect_local 'a SNAPSHOT binary is not candidate rc.1' 'is not candidate 9.9-rc.1' --binary "$T/local/snapshot" "$SNAPSHA" 9.9-rc.1
printf '#!/bin/sh\necho "olivares 9.9 Olivares AI Community (release)"\n' >"$T/local/release"
chmod 0755 "$T/local/release"
RELSHA="sha256:$(sha256sum "$T/local/release" | cut -d' ' -f1)"
expect_local 'a release binary not yet published runs under its own number' \
  "HARNESS bin=$T/local/release image=local-candidate@$RELSHA publicar=1" --binary "$T/local/release" "$RELSHA" 9.9
expect_local 'a release binary is not candidate rc.1' 'is not candidate 9.9-rc.1' --binary "$T/local/release" "$RELSHA" 9.9-rc.1

# An OCI layout archive: index.json -> manifest -> one layer holding usr/local/bin/olivares.
oci_archive() { # name, layer blob content: real | corrupt
  local d="$T/oci-$1" layer manifest
  mkdir -p "$d/tree/usr/local/bin" "$d/root/blobs/sha256"
  printf '#!/bin/sh\necho "olivares 9.9-rc.1 Olivares AI Community (candidate)"\n' >"$d/tree/usr/local/bin/olivares"
  chmod 0755 "$d/tree/usr/local/bin/olivares"
  tar -czf "$d/layer.tgz" -C "$d/tree" usr
  layer="$(sha256sum "$d/layer.tgz" | cut -d' ' -f1)"
  if [ "$2" = corrupt ]; then head -c "$(stat -c %s "$d/layer.tgz")" /dev/zero >"$d/root/blobs/sha256/$layer"; else cp "$d/layer.tgz" "$d/root/blobs/sha256/$layer"; fi
  printf '{"layers":[{"digest":"sha256:%s","size":%s}]}' "$layer" "$(stat -c %s "$d/layer.tgz")" >"$d/manifest.json"
  manifest="$(sha256sum "$d/manifest.json" | cut -d' ' -f1)"
  cp "$d/manifest.json" "$d/root/blobs/sha256/$manifest"
  printf '{"schemaVersion":2,"manifests":[{"digest":"sha256:%s"}]}' "$manifest" >"$d/root/index.json"
  printf '{"imageLayoutVersion":"1.0.0"}' >"$d/root/oci-layout"
  tar -cf "$d/image.tar" -C "$d/root" .
  tar -cf "$d/image-plain.tar" -C "$d/root" index.json oci-layout blobs
  printf 'sha256:%s' "$manifest" >"$d/digest"
}
oci_archive good real
oci_archive bad corrupt
expect_local 'an archive whose digest is another is refused' "expected $ZERO" --archive "$T/oci-good/image.tar" "$ZERO" 9.9-rc.1
expect_local 'an archive with its digest runs the harness on the binary out of its layer, recorded as a local candidate' \
  "image=local-candidate@$(cat "$T/oci-good/digest") publicar=1" --archive "$T/oci-good/image.tar" "$(cat "$T/oci-good/digest")" 9.9-rc.1
expect_local 'an archive whose members have no ./ prefix is read too' \
  "image=local-candidate@$(cat "$T/oci-good/digest") publicar=1" --archive "$T/oci-good/image-plain.tar" "$(cat "$T/oci-good/digest")" 9.9-rc.1
expect_local 'an archive whose binary answers another number is not that candidate' 'is not candidate 9.9-rc.2' \
  --archive "$T/oci-good/image.tar" "$(cat "$T/oci-good/digest")" 9.9-rc.2
expect_local 'an archive layer that fails its digest is refused' 'failed its digest' --archive "$T/oci-bad/image.tar" "$(cat "$T/oci-bad/digest")" 9.9-rc.1
printf 'not a tar' >"$T/not-a-tar"
expect_local 'a file that is not an archive is refused' 'not a readable tar archive' --archive "$T/not-a-tar" "$ZERO" 9.9-rc.1

# Run the real wrapper entry point against a disposable publication tree.
fixture="$T/freshness"
public="$fixture/docs-site/public/console"
run="$fixture/web/playwright-report/docs"
mkdir -p "$fixture/scripts/lib" "$fixture/docs-site/src" "$public" "$run/publish/gallery" "$fixture/gallery"
cp "$SCRIPT" "$fixture/scripts/docs-captures-release.sh"
cp "$ROOT/scripts/lib/"{capture-refs,capture-publications}.sh "$fixture/scripts/lib/"
printf 'console/stop-light.png console/stop-dark.png\n' >"$fixture/docs-site/src/guide.md"
printf 'account community gallery/account\n' >"$fixture/scripts/docs-captures-publications.txt"
printf 'pending 2026-11-18 | Test Maintainer | needs a connected peer\n' >"$fixture/scripts/docs-captures-held.txt"
for theme in light dark; do
  echo "$theme" >"$run/stop-$theme.png"
  cp "$run/stop-$theme.png" "$public/stop-$theme.png"
  echo "$theme" >"$run/publish/gallery/account-$theme.webp"
  cp "$run/publish/gallery/account-$theme.webp" "$fixture/gallery/account-$theme.webp"
done
cat >"$T/emit-capture" <<'EMIT'
set -eu
run="$FIXTURE/web/playwright-report/docs"
takes='[]'
for theme in $THEMES; do
  hash="$(sha256sum "$run/stop-$theme.png" | cut -d' ' -f1)"
  takes="$(jq -c --arg theme "$theme" --arg hash "$hash" '. + [{id:"stop",theme:$theme,sha256:$hash}]' <<<"$takes")"
done
jq -n --argjson takes "$takes" --arg image "$DOCS_CAPTURE_IMAGE" \
  --arg sha "$(sha256sum "$OLIVARES_BIN" | cut -d' ' -f1)" \
  '{take:$takes,release_image:$image,binary_sha256:$sha,tree_dirty:false}' >"$DOCS_CAPTURE_RECEIPT"
cp "$DOCS_CAPTURE_RECEIPT" "$FIXTURE/docs-site/public/console/manifest.json"
EMIT
freshness() {
  local name="$1" themes="$2" expected="$3" message="$4" rc=0 out
  out="$(FIXTURE="$fixture" THEMES="$themes" DOCS_CAPTURES_RUN="$T/emit-capture" \
    bash "$fixture/scripts/docs-captures-release.sh" --binary "$T/local/olivares" "$BINSHA" 9.9-rc.1 2>&1)" || rc=$?
  if [ "$rc" = "$expected" ] && [[ "$out" == *"$message"* ]]; then printf 'ok   %s\n' "$name"
  else printf 'FAIL %s: rc=%s, wanted %s and %s in:\n%s\n' "$name" "$rc" "$expected" "$message" "$out" >&2; fail=1; fi
}
rc=0
out="$(DOCS_CAPTURES_RUN="$STUB" bash "$fixture/scripts/docs-captures-release.sh" --binary "$T/local/olivares" "$BINSHA" 9.9-rc.1 2>&1)" || rc=$?
if [ "$rc" = 7 ] && [[ "$out" == *'/console/stop-dark.png'* && "$out" == *'/console/stop-light.png'* ]]; then
  echo 'ok   a missing run receipt names both referenced images and preserves the harness failure'
else
  echo "FAIL missing receipt: rc=$rc, both referenced names required" >&2; fail=1
fi
freshness 'a dated hold is reported with the decision maker and reason' 'light dark' 0 'pending 2026-11-18 | Test Maintainer | needs a connected peer'
freshness 'a referenced dark image on disk without a dark take is named and refused' light 1 'not taken by this run: /console/stop-dark.png'
printf 'stop 2026-11-18 | Test Maintainer | repair the fixture\n' >>"$fixture/scripts/docs-captures-held.txt"
freshness 'holding a referenced image still fails when its take is missing' light 1 'not taken by this run: /console/stop-dark.png'

# The console review set (web/e2e/console-review-captures.spec.ts) covers 26 screens, each at
# 1280 px light (L), 1280 px dark (D) and, where the layout changes, 390 px light (M). Written out here so a screen
# dropped from the spec, or a size changed there, fails this test.
want_screens='C01 LDM
C02 LD
C03 LDM
C04 LDM
C05 LDM
C06 L
C07 LDM
C08 LD
C09 LD
C10 LD
C11 L
C12 LD
C13 L
C14 LD
C15 LD
C16 LD
C17 LD
C18 LDM
C19 LD
C20 L
C21 LD
C22 LM
C23 L
C24 L
C25 L
C26 L'
# Whitespace collapsed first: prettier lays an entry out on one line or several.
got_screens="$(tr -s ' \n' ' ' <"$ROOT/web/e2e/console-review-captures.spec.ts" | grep -oE "\{ id: 'C[0-9]{2}', sizes: '[LDM]+'" |
  sed -E "s/\{ id: '(C[0-9]{2})', sizes: '([LDM]+)'/\1 \2/" || true)"
if [ "$got_screens" = "$want_screens" ]; then
  printf 'ok   %s\n' 'the review spec declares the 26 console screens at their sizes'
else
  printf 'FAIL %s:\n%s\n' 'the review spec does not declare the 26 console screens at their sizes' \
    "$(diff <(printf '%s\n' "$want_screens") <(printf '%s\n' "$got_screens"))" >&2
  fail=1
fi
# The README and gallery images (lint:capture-release runs this file; Taskfile.yml needs no second entry).
bash "$ROOT/scripts/test-docs-captures-publications.sh" || fail=1
[ "$fail" = 0 ]
