#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# ensure-shellcheck.sh — resolves a HASH-PINNED `shellcheck` and prints its path.
#
# ⛔ WHY IT EXISTS, with the measurement up front. `actionlint` delegates its shell rules to
#    `shellcheck` and, if the binary is NOT there, SKIPS that check silently and exits 0.
#    Measured on 2026-08-31 on `main`, same tree and same command, changing only the PATH:
#
#        task lint:actions  WITHOUT shellcheck ..  rc=0    (green)
#        task lint:actions  WITH shellcheck 0.10.0  rc=201  (45 findings)
#
#    And with a decoy workflow of three unquoted `$VAR`: 0 findings blind, 3 SC2086 sighted.
#    That is: our boxes had spent the whole day declaring clean a gate that the mirror's CI
#    reported red, and the `rc 0` was not a verdict but a «could not look» in disguise.
#
# ⛔ THE HASH IS PINNED TO A BINARY WHOSE PROVENANCE WAS VERIFIED, not to whichever one you find.
#    On 2026-08-31 there were two copies on the box, downloaded by two different lanes, with the SAME
#    sha256 — that is corroboration, not provenance. The official release tarball was downloaded
#    over TLS and compared: they match. Those are the two values below.
set -euo pipefail

VER=0.10.0
TARBALL_SHA=6c881ab0698e4e6ea235245f22832860544f17ba386442fe7e9d629f8cbedf87
BIN_SHA=f35ae15a4677945428bdfe61ccc297490d89dd1e544cc06317102637638c6deb
URL="https://github.com/koalaman/shellcheck/releases/download/v${VER}/shellcheck-v${VER}.linux.x86_64.tar.xz"

digest() { command sha256sum "$1" 2>/dev/null | command cut -d' ' -f1; }

# A binary is accepted ONLY if its digest matches. A `shellcheck` of another version on the PATH
# would give other findings and make the figures incomparable between boxes.
accepts() { [ -x "${1:-}" ] && [ "$(digest "$1")" = "$BIN_SHA" ]; }

# --- THE DESTINATION IS A FACT OF THE EXECUTION ENVIRONMENT, NOT A FIXED PATH (2026-09-16) ----------
# `dest=/workspace/.olivares-bin` was the path of ONE container. On the VM runners and on the
# GitHub-hosted ones `/workspace` does not exist and cannot be created, and the gate answered «could not
# look» instead of looking: mainline-ci 35127191064 job control-plane on home-vm-1-2 and 35127694552
# on ubuntu-latest, `mkdir: cannot create directory '/workspace': Permission denied` → rc 2 →
# red job, with the SAME tree green four hours earlier on a Hetzner runner. A verdict that
# depends on which machine the job lands on is not a verdict. The destination is chosen, in this order:
#   1. OLIVARES_BIN_DIR              explicit; if it cannot be written it is REFUSED by name, it does not
#                                    silently fall back to a place the caller did not ask for
#   2. $RUNNER_TEMP/olivares-bin     the CI runner, ephemeral and private to each job
#   3. /workspace/.olivares-bin      this container's convention (OLIVARES_HUB_BIN_DIR displaces it
#                                    ONLY in the battery, to simulate that it does not exist)
#   4. ${XDG_CACHE_HOME:-$HOME/.cache}/olivares-bin
#   5. ${TMPDIR:-/tmp}/olivares-bin
# The first one that can be created and written wins; if none, rc 2 with ALL those tried.
# `--destino` prints the choice without downloading anything: it is the port through which the battery measures it.
HUB_BIN="${OLIVARES_HUB_BIN_DIR:-/workspace/.olivares-bin}"
writable() { [ -n "${1:-}" ] && command mkdir -p -- "$1" 2>/dev/null && [ -w "$1" ]; }
destination_candidates() {
	[ -n "${RUNNER_TEMP:-}" ] && printf '%s\n' "$RUNNER_TEMP/olivares-bin"
	printf '%s\n' "$HUB_BIN"
	printf '%s\n' "${XDG_CACHE_HOME:-${HOME:-/nonexistent}/.cache}/olivares-bin"
	printf '%s\n' "${TMPDIR:-/tmp}/olivares-bin"
}
pick_destination() {
	if [ -n "${OLIVARES_BIN_DIR:-}" ]; then
		if writable "$OLIVARES_BIN_DIR"; then printf '%s\n' "$OLIVARES_BIN_DIR"; return 0; fi
		echo "ensure-shellcheck: COULD NOT LOOK: OLIVARES_BIN_DIR=$OLIVARES_BIN_DIR cannot be created or written to." >&2
		return 2
	fi
	local d tried=""
	while IFS= read -r d; do
		if writable "$d"; then printf '%s\n' "$d"; return 0; fi
		tried="$tried $d"
	done < <(destination_candidates)
	echo "ensure-shellcheck: COULD NOT LOOK: no writable destination for shellcheck v${VER}; tried:$tried" >&2
	return 2
}
if [ "${1:-}" = "--destino" ]; then pick_destination; exit $?; fi

# First look for one that is already valid: the explicit one, the one on the PATH and the one each possible destination already has.
# NO directory is created here: looking is not writing.
_cands=("${OLIVARES_SHELLCHECK:-}" "$(command -v shellcheck 2>/dev/null || true)")
[ -n "${OLIVARES_BIN_DIR:-}" ] && _cands+=("$OLIVARES_BIN_DIR/shellcheck")
while IFS= read -r d; do _cands+=("$d/shellcheck"); done < <(destination_candidates)
for cand in "${_cands[@]}"; do
	if accepts "$cand"; then printf '%s\n' "$cand"; exit 0; fi
done

# There is no valid one: it is downloaded and VERIFIED before use. If that is not possible, it is refused
# loudly — it never continues without it, which is exactly the failure this script closes.
dest="$(pick_destination)" || exit 2
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
if ! command curl -fsSL --retry 3 -o "$tmp/sc.tar.xz" "$URL" 2>/dev/null; then
	# github.com's release-download front answered 504 for hours on 2026-11-08 and 2026-11-09 while the release
	# API served the same asset. Only the source changes: the pinned hashes below still decide what is installed.
	api="https://api.github.com/repos/koalaman/shellcheck/releases/tags/v${VER}"
	echo "ensure-shellcheck: $URL could not be downloaded; fetching the same asset through $api" >&2
	asset="$(command curl -fsSL --retry 3 "$api" |
		jq -er --arg name "${URL##*/}" '.assets[] | select(.name == $name) | .url')" &&
		command curl -fsSL --retry 3 -H 'Accept: application/octet-stream' -o "$tmp/sc.tar.xz" "$asset" || {
		echo "ensure-shellcheck: COULD NOT LOOK: shellcheck v${VER} is unavailable and could not be downloaded." >&2
		exit 2
	}
fi
if [ "$(digest "$tmp/sc.tar.xz")" != "$TARBALL_SHA" ]; then
	echo "ensure-shellcheck: COULD NOT LOOK: the downloaded tarball does NOT match the pinned hash." >&2
	echo "    expected $TARBALL_SHA" >&2
	echo "    received $(digest "$tmp/sc.tar.xz")" >&2
	exit 2
fi
command tar -xJf "$tmp/sc.tar.xz" -C "$tmp"
if [ "$(digest "$tmp/shellcheck-v${VER}/shellcheck")" != "$BIN_SHA" ]; then
	echo "ensure-shellcheck: COULD NOT LOOK: the extracted binary does NOT match the pinned hash." >&2
	exit 2
fi
command install -m 0755 "$tmp/shellcheck-v${VER}/shellcheck" "$dest/shellcheck"
printf '%s\n' "$dest/shellcheck"
