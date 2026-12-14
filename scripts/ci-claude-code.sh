#!/usr/bin/env bash
# Purpose: Installs the named Claude Code releases for the real-binary session tests, each verified before anything runs and kept in the runner's cache.
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# ci-claude-code.sh [--cache-dir <dir>] <dir> <version>...   (a version is a pinned X.Y.Z, latest or stable)
#
# A pinned release (PINS below) is its Linux x64 binary, pinned by size and SHA-256 as its signed
# manifest gives them (checked against the release key the product pins when the pin was added).
# latest and stable name a release through Anthropic's release bucket: its manifest's detached
# signature is checked with gpg against the release key the product pins
# (cmd/olivares/internal/toolinstall/claude_key.go, its fingerprint included), and the binary is
# then pinned by the size and SHA-256 of that signed manifest. Either way scripts/fetch-pinned.sh
# provides the binary: from --cache-dir when it holds the pinned bytes (so a night without the
# download host still runs what it has), else over HTTPS with bounded retries, and checks size and
# digest before anything runs it; nothing unverified is ever cached or run. The script runs no
# binary it installs. Each lands in <dir>/<version>/claude.
#
# It prints the lines a workflow appends to $GITHUB_ENV:
#   OLIVARES_TEST_CLAUDE_BINS=<path list>        the releases it provides, for the real-binary tests
#                                                (modules/sessions TestRealClaudeCode*);
#   OLIVARES_TEST_REQUIRE_CLAUDE=1               so those tests fail instead of skipping;
#   OLIVARES_CLAUDE_CODE_COULD_NOT_LOOK=<list>   the versions it could not provide, empty when none:
#                                                the run is red for them («could not look»), never green.
# A signature that does not hold, or a pin the bucket's bytes do not match, exits 65 at once.
set -euo pipefail

# The pinned releases: the oldest this server supports (core/driverfacts SupportedFrom) and the
# newest qualified, which refuses every write when its configuration home is out of reach.
declare -A PIN_SIZE=([2.1.275]=232059192 [2.1.341]=300528488)
declare -A PIN_SHA256=(
  [2.1.275]=13586f3150a7ca1655f36e1dba759fb404e0f7cf7021d4a3dcd5e6f604e56156
  [2.1.341]=7ed575937424744e244f16560d71438c1f4e77f3d1487b24d153d2750eb4baaa
)

base=https://downloads.claude.ai/claude-code-releases
cache=
if [[ ${1:-} == --cache-dir ]]; then
  cache=${2:?usage: ci-claude-code.sh [--cache-dir <dir>] <dir> <version>...}
  shift 2
fi
dir=${1:?usage: ci-claude-code.sh [--cache-dir <dir>] <dir> <version>...}
shift
[[ $# -gt 0 ]] || { echo "ci-claude-code.sh: name at least one version" >&2; exit 64; }
root=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$dir"
dir=$(cd "$dir" && pwd)
if [[ -n $cache ]]; then
  mkdir -p "$cache"
  cache=$(cd "$cache" && pwd -P)
fi

tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
# signed_pin <version> prints "<size> <sha256>" of the Linux x64 binary from the manifest of
# <version>, once its signature by the pinned key holds; it returns 2 when the bucket does not
# answer (could not look) and exits 65 when the signature or the manifest does not hold.
signed_pin() {
  local version=$1 out keyfile fpr status gnupg=$tmp/gnupg
  keyfile=$root/cmd/olivares/internal/toolinstall/claude_key.go
  fpr=$(sed -n 's/^const ClaudeReleaseKeyFingerprint = "\([0-9A-F]\{40\}\)"$/\1/p' "$keyfile")
  [[ -n $fpr ]] || { echo "ci-claude-code.sh: no pinned fingerprint in $keyfile" >&2; exit 65; }
  if [[ ! -d $gnupg ]]; then
    mkdir -m 0700 "$gnupg"
    # The key is a Go raw string: the backquotes are literal (SC2016).
    # shellcheck disable=SC2016
    sed -n '/-----BEGIN PGP PUBLIC KEY BLOCK-----/,/-----END PGP PUBLIC KEY BLOCK-----/p' "$keyfile" | sed 's/^.*`//; s/`.*$//' |
      GNUPGHOME=$gnupg gpg --batch --quiet --import
  fi
  out=$tmp/$version
  mkdir -p "$out"
  if ! curl -fsSL --proto '=https' --retry 3 --retry-connrefused --max-time 60 "$base/$version/manifest.json" -o "$out/manifest.json" ||
    ! curl -fsSL --proto '=https' --retry 3 --retry-connrefused --max-time 60 "$base/$version/manifest.json.sig" -o "$out/manifest.json.sig"; then
    echo "ci-claude-code.sh: COULD NOT LOOK — the manifest of $version could not be downloaded from $base" >&2
    return 2
  fi
  status=$(GNUPGHOME=$gnupg gpg --batch --status-fd 1 --verify "$out/manifest.json.sig" "$out/manifest.json" 2>/dev/null || true)
  grep -Eq "^\[GNUPG:\] VALIDSIG ([^ ]+ ){9}$fpr\$|^\[GNUPG:\] VALIDSIG $fpr " <<<"$status" ||
    { echo "ci-claude-code.sh: the manifest of $version is not signed by the pinned key $fpr" >&2; exit 65; }
  python3 -I -c 'import json,sys; m=json.load(open(sys.argv[1])); assert m["version"]==sys.argv[2], m["version"]; p=m["platforms"]["linux-x64"]; print(int(p["size"]), p["checksum"])' "$out/manifest.json" "$version" ||
    { echo "ci-claude-code.sh: the signed manifest of $version names no Linux x64 binary of $version" >&2; exit 65; }
}

bins=() missed=()
for want in "$@"; do
  version=$want
  if [[ $want == latest || $want == stable ]]; then
    if ! version=$(curl -fsSL --proto '=https' --retry 3 --retry-connrefused --max-time 60 "$base/$want"); then
      echo "ci-claude-code.sh: COULD NOT LOOK — $base/$want did not answer" >&2
      missed+=("$want")
      continue
    fi
  fi
  [[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "ci-claude-code.sh: $want is not a release version: $version" >&2; exit 65; }
  if [[ -n ${PIN_SHA256[$version]:-} ]]; then
    size=${PIN_SIZE[$version]} sum=${PIN_SHA256[$version]}
  elif [[ $want == "$version" ]]; then
    echo "ci-claude-code.sh: $version is not pinned here; pin its size and SHA-256 from its signed manifest" >&2
    exit 65
  else
    pin=$(signed_pin "$version") && rc=0 || rc=$?
    if ((rc == 2)); then
      missed+=("$want")
      continue
    fi
    ((rc == 0)) || exit 65
    read -r size sum <<<"$pin"
  fi
  mkdir -p "$dir/$version"
  if bash "$root/scripts/fetch-pinned.sh" --url "$base/$version/linux-x64/claude" --size "$size" --sha256 "$sum" \
    --out "$dir/$version/claude" ${cache:+--cache-dir "$cache"}; then
    chmod 0755 "$dir/$version/claude"
    echo "ci-claude-code.sh: Claude Code $version ($want) verified: $size bytes, SHA-256 $sum" >&2
    bins+=("$dir/$version/claude")
  else
    echo "ci-claude-code.sh: COULD NOT LOOK — Claude Code $version ($want) could not be provided with its pinned bytes" >&2
    missed+=("$want")
  fi
done
(IFS=:; echo "OLIVARES_TEST_CLAUDE_BINS=${bins[*]}")
echo "OLIVARES_TEST_REQUIRE_CLAUDE=1"
(IFS=,; echo "OLIVARES_CLAUDE_CODE_COULD_NOT_LOOK=${missed[*]}")
