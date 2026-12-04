#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# BOUNDED battery for `classify()` in check-spdx.sh for the `.awk` extension.
#
# ⛔ WHY IT TESTS THE FUNCTION AND NOT THE WHOLE GATE, which was my first attempt and was wrong.
# `check-spdx.sh` carries a fail-closed floor (`SPDX_MIN_CHECKED=4200`): on a toy tree it
# answers **2 — CANNOT LOOK**, and with that 2 my rows «passed» for the wrong reason. A correct rc
# for another cause is indistinguishable from a correct one, so the battery would go green without
# accrediting anything. Here `classify()` is extracted and asked directly, which is exactly what
# this claim changes; the final row also checks the REAL gate end to end.
set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SCRIPT="$ROOT/scripts/check-spdx.sh"
[ -r "$SCRIPT" ] || { echo "COULD NOT LOOK: missing $SCRIPT"; exit 2; }

pass=0; fail=0
ok() { printf 'ok    %-58s %s\n' "$1" "${2:-}"; pass=$((pass+1)); }
no() { printf 'FAIL  %-58s %s\n' "$1" "${2:-}"; fail=$((fail+1)); }

# `classify()` is extracted by its exact boundaries and evaluated here. If the extraction fails, the
# battery REFUSES: a battery that cannot find its subject cannot say that it is fine.
FN="$(awk '/^classify\(\)/{f=1} f{print} f&&/^}$/{exit}' "$SCRIPT")"
case "$FN" in
	*"classify()"*"esac"*) ;;
	*) echo "COULD NOT LOOK: could not extract classify() from $SCRIPT" >&2; exit 2 ;;
esac
eval "$FN"

expect_bucket() { # <path> <expected bucket>
	r="$(classify "$1" 2>/dev/null)"
	[ "$r" = "$2" ] && ok "$1 -> $2" || no "$1: expected «$2» and got «${r:-<empty>}»"
}
# what this claim adds
expect_bucket 'scripts/lib/sigpipe-m2.awk' source
expect_bucket 'scripts/other.awk'           source
# and what must NOT move: its bucket neighbors and a data file
expect_bucket 'scripts/x.sh'               source
expect_bucket 'core/x.go'                  source
expect_bucket 'docs/x.csv'                 data

# ⛔ THE ROW THAT ACCREDITS THE CHANGE: without `.awk` in the bucket, `classify()` answers neither
# of the two —neither source nor data— and that is why the gate exits 2. It is the class «the first one to use
# a new shape exposes the shape»: the new file broke nothing, it made an unanswered question visible.
FN_WITHOUT="$(printf '%s\n' "$FN" | sed 's/|\*\.awk)/)/')"
case "$FN_WITHOUT" in
	*'*.awk)'*) no "mutation was not applied — an unbuilt mutant reports a pass" ;;
	*)
		( eval "$FN_WITHOUT"; r="$(classify 'scripts/lib/sigpipe-m2.awk' 2>/dev/null)"
		  [ "$r" != "source" ] && exit 0 || exit 1 ) &&
			ok "without classification, the SAME .awk is no longer source (so the gate returns 2)" ||
			no "classification has no effect: without it, the result is still source" ;;
esac

# integration, only once because it costs ~75 s: the REAL gate on the real tree, run as `task lint:spdx` runs it.
# ⛔ NOT the module map alone: since the holder gate, a file the export's edition gate withholds declares
# LicenseRef-Olivares-Commercial and is judged by scripts/check-spdx-edition.py, which hands its paths to the map in
# SPDX_EDITION_WITHHELD. The map alone over the development tree judges those files by their directory and named 2,314
# of them MISMATCH on main 652037505c (measured 2026-11-30), which is why this row was red in kept-checks. In the public
# export the edition gate is withheld with the files it judges, and the map runs alone, as lint:spdx does there.
# export-closure: hub-only scripts/check-spdx-edition.py — the licence-by-edition gate reads the edition gate, which the
#   export withholds (SCRIPTS_BLOCK); the call below runs only where the file exists.
if [ "${OLIVARES_SPDX_AWK_SKIP_E2E:-0}" = "1" ]; then
	ok "e2e skipped by request (OLIVARES_SPDX_AWK_SKIP_E2E=1)"
else
	withheld=""; erc=0
	if [ -f "$ROOT/scripts/check-spdx-edition.py" ]; then
		withheld="$(mktemp)"; trap 'rm -f "$withheld"' EXIT
		(cd "$ROOT" && python3 -I scripts/check-spdx-edition.py --withheld-out "$withheld") >/dev/null 2>&1 || erc=$?
	fi
	if [ "$erc" -ne 0 ]; then
		no "real edition gate (the licence-by-edition gate): rc=$erc"
	else
		out="$(cd "$ROOT" && SPDX_EDITION_WITHHELD="$withheld" sh "$SCRIPT" 2>&1)"; rc=$?
		case "$rc$out" in
			0*"SPDX check OK"*) ok "real gate on the tree: rc 0" ;;
			*) no "real gate: rc=$rc — $(printf '%s' "$out" | grep -E '^(MISSING|MISMATCH|ORPHAN|HOLDER|STALE|UNCLASSIFIED|SPDX check)' | head -n 3 | tr '\n' ' ')" ;;
		esac
	fi
fi

printf '\ntest-spdx-awk: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" = 0 ] || exit 1
