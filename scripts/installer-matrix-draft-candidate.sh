#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The release train's installer qualification of a DRAFT (installer-matrix.yml, called by release-train.yml): the
# binary every leg runs after the installer (service, doctor, session journey) is the draft's own, extracted from
# the draft's archive whose digest checksums.txt lists, so the matrix qualifies the bytes the approval would publish.
# The train verified the signature of checksums.txt before it handed the assets over, and install.sh verifies it
# again inside every leg of a keyless draft. A key-signed draft (the preprod rehearsal) is installed with this script
# itself (the binary route) and the family's native package instead, since install.sh checks only the keyless identity.
#
# usage: installer-matrix-draft-candidate.sh ASSETS_DIR VERSION OS ARCH DEST_DIR
set -euo pipefail

fail() { printf 'installer-matrix: %s\n' "$1" >&2; exit "${2:-1}"; }

[[ "$#" -eq 5 ]] || fail 'usage: installer-matrix-draft-candidate.sh ASSETS_DIR VERSION OS ARCH DEST_DIR' 2
dir="$1" version="$2" os="$3" arch="$4" dest="$5"
[[ "$version" =~ ^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || fail "invalid release version: $version" 2
case "$os/$arch" in
	linux/amd64 | linux/arm64 | darwin/amd64 | darwin/arm64) ;;
	*) fail "unsupported platform: $os/$arch" 2 ;;
esac
archive="olivares_${version}_${os}_${arch}.tar.gz"
[[ -f "$dir/checksums.txt" && -f "$dir/$archive" ]] || fail "the draft's assets lack checksums.txt or $archive"
want="$(awk -v n="$archive" '$2 == n || $2 == "*" n { print $1 }' "$dir/checksums.txt")"
[[ "$want" =~ ^[0-9a-f]{64}$ ]] || fail "checksums.txt does not list $archive exactly once"
if command -v sha256sum >/dev/null 2>&1; then have="$(sha256sum "$dir/$archive")"; else have="$(shasum -a 256 "$dir/$archive")"; fi
have="${have%% *}"
[[ "$have" == "$want" ]] || fail "$archive has sha256 $have, checksums.txt lists $want"
work="$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/olivares-draft-candidate.XXXXXX")"
trap 'rm -rf -- "$work"' EXIT
tar -xzf "$dir/$archive" -C "$work" olivares || fail "$archive has no top-level olivares"
[[ -f "$work/olivares" && ! -L "$work/olivares" ]] || fail "$archive's olivares is not a regular file"
mkdir -p "$dest"
install -m 0755 "$work/olivares" "$dest/olivares"
printf 'installer-matrix: the candidate is the draft %s binary for %s/%s (sha256 of its archive %s)\n' "$version" "$os" "$arch" "$want"
