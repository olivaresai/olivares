#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# REUSE-IgnoreStart
# (Like the gate it drives, this file legitimately contains the string
#  SPDX-License-Identifier in fixtures and assertions. Its own licence is the header
#  above, outside this block.)
#
# test-check-spdx.sh — the battery for scripts/check-spdx.sh.
#
# WHAT IT IS FOR. On 2026-08-14 the gate was measured blind to 44 tracked files: the same
# 200 bytes (a commercial identifier inside AGPL web/) answered `MISMATCH … rc=1` as `.js`
# and `SPDX check OK: 4855 source files … rc=0` as `.mjs`, `.cjs`, `.mts` or `.cts`. Nothing
# in the repository could have told anyone that, because the gate had no battery at all: a
# licence gate whose enumeration nobody tests can only be measured by walking into it.
#
# HOW IT IS SHAPED, and why the shape is not the obvious one.
#
#   * The FIXTURE legs (F*) run against throwaway repositories and assert on the LINES the
#     gate prints about a planted file. A fixture is a handful of files, so the gate's
#     population floor fires by construction and the exit code is 2 for all of them — that
#     is correct behaviour, not a limitation being worked around, and the exit-code ladder
#     gets legs of its own (F8, F9).
#   * The REAL-TREE leg (R1) is the contrafactual proper, and it is ONE run of the gate over
#     the actual repository with TWO defects planted at once: `.mjs` (the coverage that was
#     missing) and `.js` (the coverage that already existed and must not be lost). One run,
#     both directions, ~20s — the cost is real and it buys the only measurement that speaks
#     for the tree that ships.
#   * Every green case has a MUTANT with a NAMED WITNESS. A mutant that cannot be applied is
#     a FAILURE, never a skip: the leg that silently disappears is the defect this file
#     exists to refuse.
#
# Exit 0 = every case passed. Exit 1 = a case failed (named). Exit 2 = could not run — NOT a pass.
# export-closure: absent-by-design scripts/gen-dodo-product-art.mjs — this battery asserts on the
# DIAGNOSTIC TEXT the gate prints for the D-2 licence debt and writes that debt line into a
# disposable fixture. Both are bytes compared as data; nothing here executes the generator.

set -u

HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)"

# mktemp + git in the same script: without this the throwaway repositories below are driven
# into the LIVE repository, because GIT_DIR is exported to hooks from every linked worktree
# and OUTRANKS `-C`. See lib/git-env.sh.
# shellcheck source=/dev/null
. "$HERE/lib/git-env.sh" || {
	echo "FATAL: cannot source $HERE/lib/git-env.sh (git-env isolation)" >&2
	exit 2
}

command -v git >/dev/null 2>&1 || { echo "test-check-spdx: no git — could not run. NOT a pass." >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "test-check-spdx: no python3 — could not run. NOT a pass." >&2; exit 2; }
ROOT="$(git rev-parse --show-toplevel 2>/dev/null)" || { echo "test-check-spdx: not in a repo — NOT a pass." >&2; exit 2; }
GATE="$ROOT/scripts/check-spdx.sh"
[ -f "$GATE" ] || { echo "test-check-spdx: $GATE not found — NOT a pass." >&2; exit 2; }

WORK="$(mktemp -d -p "${TMPDIR:-/tmp}" check-spdx-tests.XXXXXX)" || {
	echo "test-check-spdx: cannot create a scratch directory — NOT a pass." >&2; exit 2; }

# Probes planted in the LIVE tree for R1. Named so a leftover is unmistakable, and removed
# by the same trap that removes the scratch directory — including on interrupt.
PROBE_BASE="ng-spdx-selftest-probe-$$"
PROBE_DIR="$ROOT/web/$PROBE_BASE"
# Open the self-test window (see check-spdx.sh) only around R1. review found
# that leaving it open for the whole suite suppresses real defects too long (C1).
# Include the PID in its filename to prevent concurrent self-tests colliding (C3).
INFLIGHT="$(git rev-parse --git-dir 2>/dev/null)/ng-spdx-selftest-inflight.$$"
cleanup() { rm -rf "$WORK" "$PROBE_DIR"; rm -f "$INFLIGHT"; }
trap cleanup EXIT INT TERM

fails=0
pass() { printf '  ok   %s\n' "$1"; }
fail() {
	printf '  FAIL %s\n' "$1" >&2
	printf '       %s\n' "$2" >&2
	fails=$((fails + 1))
}

# --- fixtures ----------------------------------------------------------------------------
# A throwaway repository the gate calls clean. Files live under web/ because the module map
# maps web/ to AGPL-3.0-only; PUBLIC-EXPORT.md is present because it is the gate's own
# sanctioned marker for "this tree legitimately does not carry the D-1 debt subject", and
# without it every fixture would also print an unrelated STALE line.
mkrepo() {
	local d="$WORK/$1"
	rm -rf "$d"
	mkdir -p "$d/web"
	git init -q "$d" 2>/dev/null || return 1
	printf 'curated-export marker fixture\n' >"$d/PUBLIC-EXPORT.md"
	hdr_file "$d/web/ok.ts" AGPL-3.0-only
	hdr_file "$d/web/ok.mjs" AGPL-3.0-only
	printf '%s' "$d"
}

# The holder line every first-party header carries.
HOLDER_LINE='// SPDX-FileCopyrightText: 2026 Olivares AI'

# hdr_file <path> <identifier> — a source file whose declared licence is <identifier>.
hdr_file() {
	{
		printf '// SPDX-FileCopyrightText: 2026 Olivares AI\n'
		printf '// SPDX-License-Identifier: %s\n' "$2"
		printf 'export const x = 1;\n'
	} >"$1"
}

# run_gate <dir> <gate> [args...] — echo combined output; return the gate's exit code.
run_gate() {
	local dir="$1" gate="$2" out rc
	shift 2
	out="$(cd "$dir" && sh "$gate" "$@" 2>&1)"
	rc=$?
	printf '%s' "$out"
	return $rc
}

# expect_says <label> <dir> <gate> <substring> — the output must CONTAIN it.
expect_says() {
	local label="$1" dir="$2" gate="$3" want="$4" out
	out="$(run_gate "$dir" "$gate")"
	case "$out" in
	*"$want"*) pass "$label" ;;
	*) fail "$label" "the verdict never says '$want'. Got: $(printf '%s' "$out" | tr '\n' ' ' | cut -c1-200)" ;;
	esac
}

# expect_silent <label> <dir> <gate> <substring> — the output must NOT contain it.
expect_silent() {
	local label="$1" dir="$2" gate="$3" nope="$4" out
	out="$(run_gate "$dir" "$gate")"
	case "$out" in
	*"$nope"*) fail "$label" "the verdict says '$nope' and must not. Got: $(printf '%s' "$out" | tr '\n' ' ' | cut -c1-200)" ;;
	*) pass "$label" ;;
	esac
}

# expect_rc <label> <dir> <gate> <want-rc> <substring> [args...]
expect_rc() {
	local label="$1" dir="$2" gate="$3" wrc="$4" want="$5" out rc
	shift 5
	out="$(run_gate "$dir" "$gate" "$@")"
	rc=$?
	if [ "$rc" != "$wrc" ]; then
		fail "$label" "exit $rc, wanted $wrc — $(printf '%s' "$out" | tr '\n' ' ' | cut -c1-200)"
		return
	fi
	case "$out" in
	*"$want"*) pass "$label" ;;
	*) fail "$label" "exit code right ($rc) but the verdict never says '$want'. Got: $(printf '%s' "$out" | tr '\n' ' ' | cut -c1-200)" ;;
	esac
}

# mutate <name> <old> <new> — write a mutated copy of the gate, echo its path, fail loudly
# if the text it targets has moved. A mutant that cannot be applied did NOT run.
mutate() {
	local mname="$1" mold="$2" mnew="$3"
	local m="$WORK/mutant-$mname.sh"
	if ! python3 - "$GATE" "$m" "$mold" "$mnew" <<'PY'; then
import sys
src, dst, old, new = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4]
s = open(src, encoding="utf-8").read()
if s.count(old) != 1:
    sys.exit(3)
open(dst, "w", encoding="utf-8").write(s.replace(old, new, 1))
PY
		return 1
	fi
	sh -n "$m" 2>/dev/null || return 1
	printf '%s' "$m"
}

# expect_mutant <name> <old> <new> <label> <dir> <mode> <arg>
#   mode=says     -> the mutated gate's output must contain <arg>
#   mode=silent   -> the mutated gate's output must NOT contain <arg>  (the usual witness:
#                    the mutant makes the gate stop saying the true thing)
expect_mutant() {
	local mname="$1" mold="$2" mnew="$3" mlabel="$4" mdir="$5" mmode="$6" marg="$7" m
	if ! m="$(mutate "$mname" "$mold" "$mnew")" || [ -z "$m" ]; then
		fail "$mlabel" "the mutation did not apply (text absent, ambiguous, or the mutant is not valid sh). The leg did NOT run, which is a failure and not a skip"
		return
	fi
	case "$mmode" in
	says) expect_says "$mlabel" "$mdir" "$m" "$marg" ;;
	silent) expect_silent "$mlabel" "$mdir" "$m" "$marg" ;;
	rc0ok) expect_rc "$mlabel" "$mdir" "$m" 0 "$marg" ;;
	rc1) expect_rc "$mlabel" "$mdir" "$m" 1 "$marg" ;;
	esac
}

printf 'test-check-spdx: the enumeration, the third answer, the floor and the order\n'

# ---------------------------------------------------------------- F1 negative control
# Without this leg, every leg below could be passing because the gate is always red.
R="$(mkrepo clean)" || { echo "test-check-spdx: could not build a fixture — NOT a pass." >&2; exit 2; }
expect_silent "F1  a clean fixture names no MISMATCH (negative control)" "$R" "$GATE" "MISMATCH"
expect_silent "F1b a clean fixture names no MISSING" "$R" "$GATE" "MISSING"
expect_silent "F1c a clean fixture names no UNCLASSIFIED" "$R" "$GATE" "UNCLASSIFIED"

# ---------------------------------------------- F2 the family that was blind, one by one
R="$(mkrepo family)" || exit 2
for ext in mjs cjs mts cts; do
	hdr_file "$R/web/bad.$ext" LicenseRef-Olivares-Commercial
	expect_says "F2  a commercial identifier in AGPL web/ is caught as .$ext" \
		"$R" "$GATE" "MISMATCH web/bad.$ext"
	rm -f "$R/web/bad.$ext"
done

# ------------------------------------------------------------- F3 the control positive
# The extensions the gate already covered must still be covered. Widening an enumeration is
# also a way to lose coverage, and nothing else in this file would notice.
R="$(mkrepo covered)" || exit 2
for ext in js ts tsx jsx go py sh css html java; do
	hdr_file "$R/web/bad.$ext" LicenseRef-Olivares-Commercial
	expect_says "F3  still caught as .$ext (control positive)" "$R" "$GATE" "MISMATCH web/bad.$ext"
	rm -f "$R/web/bad.$ext"
done

# ------------------------------------------------------ F4 a missing header, not a wrong one
R="$(mkrepo missing)" || exit 2
printf 'export const x = 1;\n' >"$R/web/nohdr.mjs"
expect_says "F4  an .mjs with no identifier at all is MISSING" "$R" "$GATE" "MISSING  web/nohdr.mjs"

# ------------------------------------------------------------------- F5 the third answer
R="$(mkrepo unknownext)" || exit 2
hdr_file "$R/web/thing.vue" AGPL-3.0-only
expect_rc "F5  an extension with no rule is UNCLASSIFIED and the gate refuses to rule" \
	"$R" "$GATE" 2 "UNCLASSIFIED web/thing.vue"
expect_says "F5b and the message names the extension, not just the file" "$R" "$GATE" "Extensions: .vue"

# The DNF template is source, while unrelated template formats remain unknown.
R="$(mkrepo dnf-template)" || exit 2
mkdir -p "$R/packaging/repositories"
hdr_file "$R/packaging/repositories/dnf-repo.template" AGPL-3.0-only
expect_silent "F5c the licensed DNF template is recognized" "$R" "$GATE" "UNCLASSIFIED"
printf '[repo]\n' >"$R/packaging/repositories/dnf-repo.template"
expect_says "F5d the DNF template requires its source header" "$R" "$GATE" "MISSING  packaging/repositories/dnf-repo.template"
hdr_file "$R/packaging/repositories/dnf-repo.template" Apache-2.0
expect_says "F5e the DNF template requires the packaging license" "$R" "$GATE" "MISMATCH packaging/repositories/dnf-repo.template"
hdr_file "$R/packaging/repositories/other.template" AGPL-3.0-only
expect_says "F5f another template format stays unknown" "$R" "$GATE" "UNCLASSIFIED packaging/repositories/other.template"

# ------------------------------------------- F6 extension-less files: a CONTENT test
R="$(mkrepo shebang)" || exit 2
mkdir -p "$R/scripts/githooks"
{
	printf '#!/bin/sh\n'
	printf '# SPDX-FileCopyrightText: 2026 Olivares AI\n'
	printf '# SPDX-License-Identifier: LicenseRef-Olivares-Commercial\n'
	printf 'exit 0\n'
} >"$R/scripts/githooks/probe"
expect_says "F6  an extension-less file WITH a shebang is source" "$R" "$GATE" "MISMATCH scripts/githooks/probe"
printf 'v1.2.3\n' >"$R/RELEASE-VERSION"
expect_silent "F6b an extension-less file WITHOUT a shebang is not" "$R" "$GATE" "RELEASE-VERSION"

# ------------------------------------------- F7 the floor: a small tree is not a green tree
R="$(mkrepo small)" || exit 2
expect_rc "F7  a tree far below the measured population is CANNOT LOOK, not OK" \
	"$R" "$GATE" 2 "CANNOT LOOK"
expect_says "F7b and it says how many it read and what it expected" "$R" "$GATE" "the enumeration stopped working"

# ------------------------------------------------------------ F8 the zero case, unchanged
EMPTY="$WORK/empty"
mkdir -p "$EMPTY"
expect_rc "F8  an empty directory is CANNOT LOOK (exit 2)" "$EMPTY" "$GATE" 2 "zero licensed source files"

# ------------------------------------- F9 could-not-look OUTRANKS the licence verdict
# In an empty tree the D-1 debt subject is also absent, so the gate has two things to say.
# The one that must win is "I read nothing" — exit 2 — and not "licence violation" (exit 1).
expect_silent "F9  and it does not blame a licence debt for an empty read" "$EMPTY" "$GATE" "SPDX check FAILED"

# ------------------------- F10 the named licence debts: ONE path each, never a pattern
# D-2 (2026-08-14) excepts scripts/gen-dodo-product-art.mjs to LicenseRef-Olivares-Internal,
# because that file carries the commercial price table and AGPL-3.0-only is a licence to
# republish what it covers. The property that has to hold is that the exception is a PATH and
# not an extension: the day it becomes `scripts/*.mjs`, the 16 correctly-AGPL siblings stop
# being checkable and this gate's widening has been spent undoing itself. F10b is the leg that
# says so, and it is the witness the widening mutant has to walk into.
R="$(mkrepo debt)" || exit 2
mkdir -p "$R/scripts/sub"
hdr_file "$R/scripts/gen-dodo-product-art.mjs" LicenseRef-Olivares-Commercial
expect_silent "F10  the named debt path may declare LicenseRef-Olivares-Commercial" \
	"$R" "$GATE" "MISMATCH scripts/gen-dodo-product-art.mjs"
hdr_file "$R/scripts/other-generator.mjs" LicenseRef-Olivares-Commercial
expect_says "F10b a SIBLING .mjs may not — the exception is one path, not the extension" \
	"$R" "$GATE" "MISMATCH scripts/other-generator.mjs"
hdr_file "$R/scripts/sub/gen-dodo-product-art.mjs" LicenseRef-Olivares-Commercial
expect_says "F10c nor the same BASENAME elsewhere — it is the exact path, matched whole" \
	"$R" "$GATE" "MISMATCH scripts/sub/gen-dodo-product-art.mjs"

# F10d the ratchet, on the second debt as on the first: an exception that outlives its subject
# is a permanent hole, so a tree that is NOT a stamped export and no longer has the file must
# say so and name which entry to delete. PUBLIC-EXPORT.md is removed here precisely because
# its presence is what sanctions the absence.
R="$(mkrepo debtgone)" || exit 2
rm -f "$R/PUBLIC-EXPORT.md"
expect_says "F10d a non-export tree without the subject reports the D-2 exception STALE" \
	"$R" "$GATE" "named licence debt D-2 whose subject no longer exists"

# ------------------------------------------ F11 REUSE sidecars carry the companion licence
R="$(mkrepo sidecar)" || exit 2
printf '{}\n' >"$R/web/config.json"
printf 'SPDX-FileCopyrightText: 2026 Olivares AI\nSPDX-License-Identifier: AGPL-3.0-only\n' >"$R/web/config.json.license"
expect_silent "F11 a REUSE sidecar is classified" "$R" "$GATE" "UNCLASSIFIED web/config.json.license"
expect_silent "F11a the companion's licence is accepted" "$R" "$GATE" "MISMATCH web/config.json.license"
printf 'SPDX-License-Identifier: LicenseRef-Olivares-Commercial\n' >"$R/web/config.json.license"
expect_says "F11b a wrong companion licence is rejected" "$R" "$GATE" "MISMATCH web/config.json.license"
printf 'SPDX-FileCopyrightText: 2026 Olivares AI\n' >"$R/web/config.json.license"
expect_says "F11c a sidecar without a licence identifier is rejected" "$R" "$GATE" "MISSING  web/config.json.license"

# ================================ MUTANTS =================================================
# Each names the witness that kills it. A witness that could be killed by another mutant is
# not a witness, so they are deliberately different legs.

# M1 — the defect of 2026-08-14, reproduced exactly: the ESM/CJS family moved back out of
# `source` and into the silent bucket. WITNESS: F2's .mjs leg.
R="$(mkrepo family)" || exit 2
hdr_file "$R/web/bad.mjs" LicenseRef-Olivares-Commercial
expect_mutant esm-blind \
	'*.go|*.ts|*.tsx|*.mts|*.cts|*.js|*.jsx|*.mjs|*.cjs|*.html|*.css|*.py|*.java|*.sh|*.awk)
      kind=source; return ;;' \
	'*.mjs|*.cjs|*.mts|*.cts) kind=data; return ;;
    *.go|*.ts|*.tsx|*.js|*.jsx|*.html|*.css|*.py|*.java|*.sh|*.awk)
      kind=source; return ;;' \
	"M1  mutant (ESM/CJS back in the silent bucket) stops seeing the .mjs offender [witness F2]" \
	"$R" silent "MISMATCH web/bad.mjs"

# M2 — the third answer neutered: unknown extensions become data, which is precisely the
# fail-open the classifier replaced. WITNESS: F5.
R="$(mkrepo unknownext)" || exit 2
hdr_file "$R/web/thing.vue" AGPL-3.0-only
expect_mutant no-third-answer \
	'      kind=unknown; return ;;' \
	'      kind=data; return ;;' \
	"M2  mutant (unknown -> data) stops reporting the unclassified extension [witness F5]" \
	"$R" silent "UNCLASSIFIED"

# M3 — the population floor neutered. WITNESS: F7 — the gate PRINTS OK over a three-file
# tree, which is the whole failure the floor exists to refuse.
R="$(mkrepo small)" || exit 2
expect_mutant no-floor \
	'SPDX_MIN_CHECKED=4200' \
	'SPDX_MIN_CHECKED=0' \
	"M3  mutant (floor removed) approves a three-file tree in green [witness F7]" \
	"$R" rc0ok "SPDX check OK"

# M4 — the shebang sniff neutered, so extension-less programs go back to being invisible.
# WITNESS: F6.
R="$(mkrepo shebang)" || exit 2
mkdir -p "$R/scripts/githooks"
{
	printf '#!/bin/sh\n'
	printf '# SPDX-FileCopyrightText: 2026 Olivares AI\n'
	printf '# SPDX-License-Identifier: LicenseRef-Olivares-Commercial\n'
	printf 'exit 0\n'
} >"$R/scripts/githooks/probe"
expect_mutant no-shebang \
	"      if [ \"\$(head -n 1 \"\$1\" 2>/dev/null | cut -c1-2)\" = '#!' ]; then" \
	"      if false; then" \
	"M4  mutant (shebang sniff removed) stops checking the extension-less hook [witness F6]" \
	"$R" silent "MISMATCH scripts/githooks/probe"

# M5 — the ORDER: the licence verdict decided before the could-not-look verdict, which is
# what the gate did until 2026-08-14. WITNESS: F9 — an empty tree starts answering with a
# licence failure instead of admitting it read nothing.
expect_mutant verdict-order \
	'if [ "$cannot_look" -ne 0 ]; then
  exit 2
fi' \
	'if [ "$cannot_look" -ne 0 ] && [ "$((missing + mismatch + orphan + stale))" -eq 0 ]; then
  exit 2
fi' \
	"M5  mutant (licence verdict first) blames a debt for an empty read [witness F9]" \
	"$EMPTY" rc1 "SPDX check FAILED"

# M6 — THE ONE THIS EXCEPTION EXISTS TO BE PROTECTED FROM: D-2 widened from a path to the
# extension. It is the cheapest way to make the gate green and it silently hands `scripts/`
# .mjs files back to the blind spot the widening had just closed — a glob never expires.
# WITNESS: F10b, the AGPL sibling that stops being reported.
R="$(mkrepo debt)" || exit 2
mkdir -p "$R/scripts"
hdr_file "$R/scripts/gen-dodo-product-art.mjs" LicenseRef-Olivares-Commercial
hdr_file "$R/scripts/other-generator.mjs" LicenseRef-Olivares-Commercial
expect_mutant debt-widened \
	'  if [ "$1" = "$INTERNAL_DEBT" ]; then
    want="LicenseRef-Olivares-Commercial"
    return
  fi' \
	'  case "$1" in
    scripts/*.mjs)
      want="LicenseRef-Olivares-Commercial"
      return ;;
  esac' \
	"M6  mutant (D-2 widened to scripts/*.mjs) stops checking the AGPL siblings [witness F10b]" \
	"$R" silent "MISMATCH scripts/other-generator.mjs"

# M7 — D-2 excepting nothing, i.e. the state this branch was in before the alignment: the
# gate demands AGPL-3.0-only of the file that carries the price table, and the only way to
# obey is to relicense it. WITNESS: F10 — the accepted path starts being reported.
R="$(mkrepo debt2)" || exit 2
mkdir -p "$R/scripts"
hdr_file "$R/scripts/gen-dodo-product-art.mjs" LicenseRef-Olivares-Commercial
expect_mutant debt-absent \
	"INTERNAL_DEBT='scripts/gen-dodo-product-art.mjs'" \
	"INTERNAL_DEBT='scripts/__d2_subject_that_is_not_there__.mjs'" \
	"M7  mutant (D-2 excepting nothing) demands AGPL of the price-table file [witness F10]" \
	"$R" says "MISMATCH scripts/gen-dodo-product-art.mjs"

# M8 — the D-2 ratchet removed, so the exception can outlive its subject: the file moves out
# of scripts/ one day and this line keeps blessing whatever is created at that path next.
# WITNESS: F10d. (M5's witness is the exit-code ORDER and M3's is the floor, so neither can
# stand in for this one.)
R="$(mkrepo debtgone)" || exit 2
rm -f "$R/PUBLIC-EXPORT.md"
expect_mutant debt-no-ratchet \
	'if [ "$files_mode" = 0 ] && [ ! -f "$INTERNAL_DEBT" ] && [ ! -f PUBLIC-EXPORT.md ]; then' \
	'if false; then' \
	"M8  mutant (D-2 ratchet removed) lets the exception outlive its subject [witness F10d]" \
	"$R" silent "named licence debt D-2 whose subject no longer exists"

# ======================= R1: THE CONTRAFACTUAL OVER THE REAL TREE =========================
# One run, two planted defects, the same 200 bytes in both. `.mjs` is the coverage that was
# missing on 2026-08-14; `.js` is the coverage that already existed. The gate must name BOTH
# and exit 1 — if only one appears, either the widening did not take or it cost us what we
# already had.
printf '%s\n' "$$" > "$INFLIGHT" 2>/dev/null || {
	echo "test-check-spdx: cannot declare the in-flight window ($INFLIGHT) — NOT a pass." >&2; exit 2; }
mkdir -p "$PROBE_DIR"
hdr_file "$PROBE_DIR/probe.mjs" LicenseRef-Olivares-Commercial
hdr_file "$PROBE_DIR/probe.js" LicenseRef-Olivares-Commercial
r1_out="$(cd "$ROOT" && sh "$GATE" 2>&1)"
r1_rc=$?
rm -rf "$PROBE_DIR"
rm -f "$INFLIGHT"
if [ "$r1_rc" != 1 ]; then
	# The probes' directory carries this shell's pid, so a run's message names it as <pid>: the same failure reads the
	# same on every run (kept-checks compares a failing task's output with its base's). A «could not look» names its
	# cause (the unclassified files), not the first probe lines.
	r1_why="$(printf '%s\n' "$r1_out" | grep -E '^(UNCLASSIFIED|SPDX check CANNOT LOOK)' | head -n 5)"
	[ -n "$r1_why" ] || r1_why="$r1_out"
	fail "R1  the real tree with two planted defects exits 1" \
		"exit $r1_rc — $(printf '%s' "$r1_why" | sed "s#$PROBE_BASE#ng-spdx-selftest-probe-<pid>#g" | tr '\n' ' ' | cut -c1-400)"
else
	pass "R1  the real tree with two planted defects exits 1"
fi
case "$r1_out" in
*"MISMATCH web/$PROBE_BASE/probe.mjs"*) pass "R1a .mjs is named (the coverage that was missing)" ;;
*) fail "R1a .mjs is named (the coverage that was missing)" "no MISMATCH line for the .mjs probe" ;;
esac
case "$r1_out" in
*"MISMATCH web/$PROBE_BASE/probe.js"*) pass "R1b .js is still named (control positive)" ;;
*) fail "R1b .js is still named (control positive)" "no MISMATCH line for the .js probe" ;;
esac

# F12 --files (the pre-push hook) checks only the named paths, and the population floor that
# guards the whole-tree walk does not apply to a list the caller chose.
d="$(mkrepo files)" || fail "F12 fixture" "could not build the fixture repository"
printf 'export const y = 2;\n' >"$d/web/bad.ts"
f12_out="$(cd "$d" && sh "$GATE" --files web/ok.ts 2>&1)"
f12_rc=$?
case "$f12_rc:$f12_out" in
"0:"*"SPDX check OK: 1 "*) pass "F12a --files over a clean file passes on exactly that file" ;;
*) fail "F12a --files over a clean file passes on exactly that file" "rc $f12_rc: $(printf '%s' "$f12_out" | tr '\n' ' ' | cut -c1-200)" ;;
esac
f12_out="$(cd "$d" && sh "$GATE" --files web/ok.ts web/bad.ts 2>&1)"
f12_rc=$?
case "$f12_rc:$f12_out" in
"1:"*"MISSING  web/bad.ts"*) pass "F12b --files names a missing header among the listed files" ;;
*) fail "F12b --files names a missing header among the listed files" "rc $f12_rc: $(printf '%s' "$f12_out" | tr '\n' ' ' | cut -c1-200)" ;;
esac

# F13 C is executable source: check valid, missing and wrong headers through the same
# --files path used by pre-push. Synthetic source keeps this battery usable in public exports.
R="$(mkrepo c-source)" || exit 2
c_path=commercial/probe.c
mkdir -p "$R/commercial"
printf '%s\n// SPDX-License-Identifier: LicenseRef-Olivares-Commercial\nint main(void) { return 0; }\n' "$HOLDER_LINE" >"$R/$c_path"
expect_rc "F13a C with its directory's required header is checked" \
	"$R" "$GATE" 0 "SPDX check OK: 1 source files" --files "$c_path"
printf 'int main(void) { return 0; }\n' >"$R/$c_path"
expect_rc "F13b C without a header is MISSING, not ignored" \
	"$R" "$GATE" 1 "MISSING  $c_path  (no license identifier; expected LicenseRef-Olivares-Commercial)" --files "$c_path"
printf '%s\n// SPDX-License-Identifier: AGPL-3.0-only\nint main(void) { return 0; }\n' "$HOLDER_LINE" >"$R/$c_path"
expect_rc "F13c C with another directory's header is MISMATCH" \
	"$R" "$GATE" 1 "MISMATCH $c_path  (found AGPL-3.0-only; expected LicenseRef-Olivares-Commercial)" --files "$c_path"
printf '%s\n// SPDX-License-Identifier: AGPL-3.0-only\nint main(void) { return 0; }\n' "$HOLDER_LINE" >"$R/web/probe.c"
expect_rc "F13d C in web uses the AGPL header" \
	"$R" "$GATE" 0 "SPDX check OK: 1 source files" --files web/probe.c
mkdir -p "$R/sdk"
printf '%s\n// SPDX-License-Identifier: Apache-2.0\nint main(void) { return 0; }\n' "$HOLDER_LINE" >"$R/sdk/probe.c"
expect_rc "F13e C in sdk uses the Apache header" \
	"$R" "$GATE" 0 "SPDX check OK: 1 source files" --files sdk/probe.c

# M9 removing C classification reproduces exit 2 for the SAME correctly licensed source.
printf '%s\n// SPDX-License-Identifier: LicenseRef-Olivares-Commercial\nint main(void) { return 0; }\n' "$HOLDER_LINE" >"$R/$c_path"
if m="$(mutate c-unclassified '    *.c) kind=source; return ;;' '')"; then
	expect_rc "M9 without C classification the same C fixture is UNCLASSIFIED" \
		"$R" "$m" 2 "UNCLASSIFIED $c_path" --files "$c_path"
else
	fail "M9 without C classification" "the mutation did not apply; this is a failure, not a skip"
fi

# Install recipes are executable source. A missing header must fail even in a scoped check.
R="$(mkrepo installers)" || exit 2
for path in appliance/images/anaconda/desktop.ks scripts/install.ps1; do
    mkdir -p "$R/${path%/*}"
    printf '# SPDX-FileCopyrightText: 2026 Olivares AI\n# SPDX-License-Identifier: AGPL-3.0-only\n' > "$R/$path"
    expect_rc "$path carries its public identifier" "$R" "$GATE" 0 "SPDX check OK: 1 source files" --files "$path"
    printf '# install recipe\n' > "$R/$path"
    expect_rc "$path needs a header" "$R" "$GATE" 1 "MISSING  $path" --files "$path"
done
sidecar=.claude/tdd/4283/list-1280-light.png.license
mkdir -p "$R/${sidecar%/*}"
printf 'SPDX-FileCopyrightText: 2026 Olivares AI\nSPDX-License-Identifier: LicenseRef-Olivares-Commercial\n' > "$R/$sidecar"
expect_rc "the private screenshot carries its commercial identifier" "$R" "$GATE" 0 "SPDX check OK: 1 source files" --files "$sidecar"
printf 'SPDX-FileCopyrightText: 2026 Olivares AI\nSPDX-License-Identifier: AGPL-3.0-only\n' > "$R/$sidecar"
expect_rc "a public identifier on that screenshot fails" "$R" "$GATE" 1 "MISMATCH $sidecar" --files "$sidecar"

# F14 the image's package keys and its libdnf5 actions file. An armored public key is a key, and a header in front of
# it stops it being that key: DATA, licensed in REUSE.toml. The actions file is read by the dnf actions plugin, which
# skips `#` lines: SOURCE, with its inline header. Both reached the tree with no rule, so the gate answered «could not
# look» (2) over the whole tree and R1 could never see its own exit 1.
R="$(mkrepo image-files)" || exit 2
mkdir -p "$R/appliance/images/kiwi/channel-keys" "$R/appliance/logos"
printf -- '-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nmQINBGqYDPABEADr\n-----END PGP PUBLIC KEY BLOCK-----\n' \
	>"$R/appliance/images/kiwi/channel-keys/release.asc"
printf '# SPDX-FileCopyrightText: 2026 Olivares AI\n# SPDX-License-Identifier: AGPL-3.0-only\n*:any:/usr/libexec/olivares-logos/os-release-variant\n' \
	>"$R/appliance/logos/os-release.action"
expect_rc "F14a a package key (.asc) is data and an actions file (.action) is source" \
	"$R" "$GATE" 0 "SPDX check OK: 1 source files" --files appliance/images/kiwi/channel-keys/release.asc appliance/logos/os-release.action
printf '*:any:/usr/libexec/olivares-logos/os-release-variant\n' >"$R/appliance/logos/os-release.action"
expect_rc "F14b an actions file without a header is MISSING, not ignored" \
	"$R" "$GATE" 1 "MISSING  appliance/logos/os-release.action" --files appliance/logos/os-release.action

# ------------------------------------------------------- F15 the holder
# Every SPDX-FileCopyrightText names «Olivares AI», and lint:spdx refuses any other holder. Each red
# leg is a --files run (the pre-push path, where the population floor does not apply), so its exit code is the verdict.
R="$(mkrepo holder)" || exit 2
holder_file() { # <path> <holder line, or empty for none>
	mkdir -p "$R/${1%/*}"
	{
		[ -z "$2" ] || printf '%s\n' "$2"
		printf '// SPDX-License-Identifier: AGPL-3.0-only\nexport const x = 1;\n'
	} >"$R/$1"
}
holder_file web/ours.ts '// SPDX-FileCopyrightText: 2026 Olivares AI'
expect_rc "F15a the holder Olivares AI passes" "$R" "$GATE" 0 "SPDX check OK: 1 source files" --files web/ours.ts
holder_file web/range.ts '// SPDX-FileCopyrightText: 2025-2026 Olivares AI'
expect_rc "F15a2 a year range before the holder passes" "$R" "$GATE" 0 "SPDX check OK: 1 source files" --files web/range.ts
holder_file web/dotted.ts '// SPDX-FileCopyrightText: 2026 Olivares.AI'
expect_rc "F15b the old spelling Olivares.AI fails" "$R" "$GATE" 1 \
	'HOLDER   web/dotted.ts  (found "Olivares.AI"; expected Olivares AI)' --files web/dotted.ts
holder_file web/labs.ts '// SPDX-FileCopyrightText: 2026 Olivares Labs'
expect_rc "F15c the retired name Olivares Labs fails" "$R" "$GATE" 1 \
	'HOLDER   web/labs.ts  (found "Olivares Labs"; expected Olivares AI)' --files web/labs.ts
holder_file web/none.ts ''
expect_rc "F15d a first-party source file without a holder fails" "$R" "$GATE" 1 \
	'HOLDER   web/none.ts  (no SPDX-FileCopyrightText; expected Olivares AI)' --files web/none.ts
holder_file web/acme.ts '// SPDX-FileCopyrightText: 2024 Example Corp'
expect_rc "F15e an unlisted holder fails" "$R" "$GATE" 1 \
	'HOLDER   web/acme.ts  (found "Example Corp"; expected Olivares AI)' --files web/acme.ts
printf '<!-- SPDX-FileCopyrightText: 2026 Olivares.AI -->\n# Notes\n' >"$R/web/notes.md"
expect_rc "F15f a data file's header line is read too" "$R" "$GATE" 1 'HOLDER   web/notes.md  (found "Olivares.AI"' --files web/notes.md
printf '%s\n// SPDX-License-Identifier: AGPL-3.0-only\nconst s = "// SPDX-FileCopyrightText: 2026 Olivares.AI";\n' \
	"$HOLDER_LINE" >"$R/web/fixture.ts"
expect_rc "F15g a string in code that contains the tag is not a header" "$R" "$GATE" 0 "SPDX check OK: 1 source files" --files web/fixture.ts
mkdir -p "$R/.github/ci" "$R/deploy"
printf '# SPDX-FileCopyrightText: Example Authors\n# SPDX-FileCopyrightText: 2026 Olivares AI\n# SPDX-License-Identifier: AGPL-3.0-only\nexit 0\n' \
	>"$R/deploy/derived.sh"
expect_rc "F15h an undeclared third-party holder fails" "$R" "$GATE" 1 'HOLDER   deploy/derived.sh  (found "Example Authors"' \
	--files deploy/derived.sh
printf 'deploy/derived.sh\tExample Authors\t-\texample/upstream v1.0 profiles/derived (Apache-2.0)\n' >"$R/.github/ci/spdx-holders.tsv"
expect_rc "F15i a third-party file declared in .github/ci/spdx-holders.tsv passes" "$R" "$GATE" 0 "SPDX check OK: 1 source files" \
	--files deploy/derived.sh
cp "$R/deploy/derived.sh" "$R/deploy/other.sh"
expect_rc "F15j the declaration excuses its own path, not the holder" "$R" "$GATE" 1 'HOLDER   deploy/other.sh  (found "Example Authors"' \
	--files deploy/other.sh
# The frozen legs run in a development tree: the stamped export does not compare frozen bytes (F15l2).
rm -f "$R/PUBLIC-EXPORT.md"
printf -- '-- SPDX-FileCopyrightText: 2026 Olivares.AI\n-- SPDX-License-Identifier: AGPL-3.0-only\nCREATE TABLE t (id INTEGER);\n' \
	>"$R/web/0001_init.sql"
printf 'web/0001_init.sql\tOlivares.AI\t%s\tan applied migration: append-only\n' \
	"$(sha256sum <"$R/web/0001_init.sql" | cut -c1-64)" >>"$R/.github/ci/spdx-holders.tsv"
expect_rc "F15k a frozen file passes for its exact bytes" "$R" "$GATE" 0 "SPDX check OK: 1 source files" --files web/0001_init.sql
printf -- '-- an edit\n' >>"$R/web/0001_init.sql"
expect_rc "F15l an edit to a frozen file makes its holder an offender" "$R" "$GATE" 1 "its frozen bytes changed" --files web/0001_init.sql
printf 'curated-export marker fixture\n' >"$R/PUBLIC-EXPORT.md"
expect_rc "F15l2 in the stamped export (whose comment scrub rewrites some frozen files) the row holds for path and holder" \
	"$R" "$GATE" 0 "SPDX check OK: 1 source files" --files web/0001_init.sql
rm -f "$R/PUBLIC-EXPORT.md"
printf 'web/labs.ts\tOlivares Labs\t-\ta row of the development tree\n' >"$R/.github/ci/spdx-holders-hub.tsv"
expect_rc "F15m .github/ci/spdx-holders-hub.tsv is read too" "$R" "$GATE" 0 "SPDX check OK: 1 source files" --files web/labs.ts
printf 'web/ours.ts\tExample Authors\t-\tx\nweb/ours.ts\tExample Authors\t-\tx\n' >"$R/.github/ci/spdx-holders-hub.tsv"
expect_rc "F15n a row named twice is a refusal to rule" "$R" "$GATE" 2 "an exception is named twice" --files web/ours.ts
printf 'web/ours.ts\tExample Authors\n' >"$R/.github/ci/spdx-holders-hub.tsv"
expect_rc "F15o a malformed row is a refusal to rule" "$R" "$GATE" 2 "expected path<TAB>holder<TAB>sha256|-<TAB>origin" --files web/ours.ts
printf 'web/ours.ts\tOlivares AI\t-\tours\n' >"$R/.github/ci/spdx-holders-hub.tsv"
expect_rc "F15p the holder itself is not an exception" "$R" "$GATE" 2 "Olivares AI is the holder, not an exception" --files web/ours.ts

# F16 the ratchet: a row that excuses nothing is STALE (whole-tree runs: the floor makes them exit 2, the lines are the
# verdict).
R="$(mkrepo holder-ratchet)" || exit 2
rm -f "$R/PUBLIC-EXPORT.md"   # a development tree: the ratchet is whole there
mkdir -p "$R/.github/ci"
hdr_file "$R/web/vendored.ts" AGPL-3.0-only
printf 'web/vendored.ts\tExample Authors\t-\texample/upstream v1.0\nweb/gone.ts\tExample Authors\t-\texample/upstream v1.0\n' \
	>"$R/.github/ci/spdx-holders.tsv"
expect_says "F16a a row whose file no longer names that holder is STALE" "$R" "$GATE" \
	'STALE    web/vendored.ts  (holder exception "Example Authors" in .github/ci/spdx-holders.tsv excuses nothing: the file no longer names that holder'
expect_says "F16b a row whose file is gone is STALE" "$R" "$GATE" \
	'STALE    web/gone.ts  (holder exception "Example Authors" in .github/ci/spdx-holders.tsv excuses nothing: the gate does not walk this path'
expect_rc "F16c a --files run does not judge the ratchet" "$R" "$GATE" 0 "SPDX check OK: 1 source files" --files web/vendored.ts
printf 'curated-export marker fixture\n' >"$R/PUBLIC-EXPORT.md"
expect_silent "F16d in the stamped export a path it does not ship is absent by design" "$R" "$GATE" "STALE    web/gone.ts"
expect_says "F16e and a row whose file ships but no longer names the holder is still STALE there" "$R" "$GATE" "STALE    web/vendored.ts"

# M10..M14 — the holder rule's mutants, each with its witness.
R="$(mkrepo holder-mutants)" || exit 2
rm -f "$R/PUBLIC-EXPORT.md"   # a development tree, where frozen bytes are compared
mkdir -p "$R/.github/ci"
hdr_file "$R/web/dotted.ts" AGPL-3.0-only
sed -i 's/Olivares AI/Olivares.AI/' "$R/web/dotted.ts"
printf '// SPDX-License-Identifier: AGPL-3.0-only\nexport const x = 1;\n' >"$R/web/none.ts"
printf '%s\n// SPDX-License-Identifier: AGPL-3.0-only\nconst s = "// SPDX-FileCopyrightText: 2026 Olivares.AI";\n' \
	"$HOLDER_LINE" >"$R/web/fixture.ts"
printf -- '-- SPDX-FileCopyrightText: 2026 Olivares.AI\n-- SPDX-License-Identifier: AGPL-3.0-only\nSELECT 1;\n' >"$R/web/0001_init.sql"
printf 'web/0001_init.sql\tOlivares.AI\t%s\tan applied migration\nweb/ok.ts\tExample Authors\t-\tx\n' \
	"$(sha256sum <"$R/web/0001_init.sql" | cut -c1-64)" >"$R/.github/ci/spdx-holders.tsv"
printf -- '-- an edit\n' >>"$R/web/0001_init.sql"
expect_says "F17 (the witnesses' control) the gate names all four" "$R" "$GATE" 'HOLDER   web/dotted.ts'
expect_says "F17b" "$R" "$GATE" 'HOLDER   web/none.ts  (no SPDX-FileCopyrightText'
expect_says "F17c" "$R" "$GATE" 'its frozen bytes changed'
expect_says "F17d" "$R" "$GATE" 'STALE    web/ok.ts'
expect_mutant holder-unread \
	'check_holders
stale=$((stale + holder_stale))' \
	'stale=$((stale + holder_stale))' \
	"M10 mutant (holder rule not run) stops naming the Olivares.AI header [witness F15b]" "$R" silent "HOLDER   web/dotted.ts"
expect_mutant holder-not-required \
	'      if (!($0 in named)) printf' \
	'      if (0) printf' \
	"M11 mutant (holder not required) stops naming the source file without one [witness F15d]" "$R" silent "HOLDER   web/none.ts"
expect_mutant holder-bytes-unchecked \
	'(sha[key] == "-" || sha[key] == actual[$1] || in_export == 1)' \
	'(1)' \
	"M12 mutant (frozen bytes not compared) lets an edited frozen file keep its old holder [witness F15l]" "$R" silent "its frozen bytes changed"
expect_mutant holder-no-ratchet \
	'        if (key in used) continue' \
	'        continue' \
	"M13 mutant (ratchet removed) lets a row outlive its subject [witness F16a]" "$R" silent "STALE    web/ok.ts"
expect_mutant holder-any-line \
	'  if (pre !~ /^[ \t]*(\/\/|#|\/\*|\*|<!--|;|--|rem)?[ \t]*("(_[a-z]+|\$comment)":[ \t]*")?$/) next' \
	'' \
	"M14 mutant (any line that names the tag) reads a string in code as a header [witness F15g]" "$R" says "HOLDER   web/fixture.ts"

# ------------------------------------------------ F18 bytes that are not text, and names that are not one line
R="$(mkrepo bytes)" || exit 2
marked() { # <path> <the generator's name, printf escapes> — a file under a wrong license that says it is generated
	{ printf '%s\n// Code generated by ' "$HOLDER_LINE"; printf "$2"; printf '. DO NOT EDIT\n// SPDX-License-Identifier: MIT\n'; } >"$1"
}
marked "$R/web/text.ts" 'Jos\303\251'
marked "$R/web/latin1.ts" 'Jos\351'
marked "$R/web/nul.ts" 'Jos\000'
printf '%s\n// SPDX-License-Identifier: MIT \351 License-Identifier: AGPL-3.0-only\n' "$HOLDER_LINE" >"$R/web/identifier.ts"
for l in C C.UTF-8; do
	export LC_ALL="$l"
	expect_rc "F18a a generator's mark in UTF-8 exempts the file ($l)" "$R" "$GATE" 0 "SPDX check OK" --files web/text.ts
	expect_rc "F18b a Latin-1 byte in the mark does not ($l)" "$R" "$GATE" 1 "MISMATCH web/latin1.ts  (found MIT" --files web/latin1.ts
	expect_rc "F18c nor does a NUL ($l)" "$R" "$GATE" 1 "MISMATCH web/nul.ts  (found MIT" --files web/nul.ts
	expect_rc "F18d a stray byte does not hide the first identifier of a line ($l)" "$R" "$GATE" 1 "MISMATCH web/identifier.ts" --files web/identifier.ts
done
unset LC_ALL
TABBED="$(printf 'web/ok.ts\tgenerated\tz.ts')"
SPLIT="$(printf 'web/a\nb.ts')"
for odd in "$TABBED" "$SPLIT"; do
	R="$(mkrepo oddname)" || exit 2
	expect_rc "F18e --files refuses a name with a tab or a newline" "$R" "$GATE" 2 "holds a tab or a newline" --files web/ok.ts "$odd"
	mkdir -p "$R/$(dirname "$odd")" && hdr_file "$R/$odd" MIT
	expect_rc "F18f so does the walk of a repository" "$R" "$GATE" 2 "holds a tab or a newline"
	rm -rf "$R/.git"
	expect_rc "F18g and the walk of an exported tree" "$R" "$GATE" 2 "holds a tab or a newline" "$R"
done

if [ "$fails" -ne 0 ]; then
	printf 'test-check-spdx: %d FAILED\n' "$fails" >&2
	exit 1
fi
printf 'test-check-spdx: OK\n'
exit 0
# REUSE-IgnoreEnd
