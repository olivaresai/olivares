#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-download-contract.sh — checks that `ci/download-contract.txt` is EXACTLY what its sources
# say today, by regenerating it and comparing. It does not read the file and trust it: it derives it again.
#
# ⛔ THIS IS THE ONLY PROPERTY THAT MATTERS, and its absence has already been paid for once. `sets.ts:24-25`:
# «adding a fifth add-on would have left ALLOWED_SET_SLUGS short (17 instead of 33) — 404 for its
# buyers — with the test GREEN, because it checked agreement against its own copy». A gate
# that compares the exported contract against itself repeats that failure under another name.
#
# THREE ANSWERS: 0 up to date · 1 divergence · 2 could not look.
set -uo pipefail
ROOT="${OLIVARES_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
GEN="$ROOT/scripts/render-download-contract.sh"
OUT="$ROOT/ci/download-contract.txt"
blind() { printf 'check-download-contract: COULD NOT CHECK — %s\n' "$*" >&2; exit 2; }

[ -x "$GEN" ] || blind "missing generator $GEN"
[ -r "$OUT" ] || blind "missing $OUT — the exported contract is absent; the mirror cannot check its producer"

TMP="$(mktemp "${TMPDIR:-/var/tmp}/dlcontract.XXXXXX")" || blind "could not create a temporary file"
trap 'rm -f "$TMP"' EXIT

if ! OLIVARES_ROOT="$ROOT" bash "$GEN" >"$TMP" 2>"$TMP.err"; then
	sed 's/^/    /' "$TMP.err" >&2; rm -f "$TMP.err"
	blind "the generator could not derive the contract from its sources"
fi
rm -f "$TMP.err"

if diff -u "$OUT" "$TMP" >/dev/null 2>&1; then
	printf 'check-download-contract: current — %s matches its sources today (%s slugs).\n' \
		"${OUT#"$ROOT"/}" "$(grep -m1 '^allowed_set_slugs=' "$OUT" | cut -d= -f2- | wc -w)"
	exit 0
fi

echo "check-download-contract: ⛔ MISMATCH — the exported contract differs from its current sources." >&2
echo "  Left: the versioned file. Right: the output of regenerating it now." >&2
diff -u "$OUT" "$TMP" | sed -n '1,20p' | sed 's/^/    /' >&2
echo "  Remedy: bash scripts/render-download-contract.sh > ci/download-contract.txt" >&2
echo "  Do not edit by hand: this file is derived from commercial/…/{artifacts,sets}.ts" >&2
exit 1
