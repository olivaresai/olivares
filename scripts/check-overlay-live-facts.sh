#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-overlay-live-facts.sh — THE single live contract for the three overlay facts the
# 2026-08-20 actas froze as absences. 0 CLEAN · 1 finding · 2 COULD NOT LOOK.
#
# ⛔ WHY IT EXISTS, and it is not one more fourth check: THREE red gates asserted a
# LACK that the integrated code no longer has. `daa083e56f331af6158475fc304fee633acbfc2b`
# (2026-09-02, «feat(activation): enable packs and modules, refuse unpurchased») added the
# purchase composition to `durableLicensed` and the `iso42001` row to the catalog. The three records
# of 08-20 were TRUE about their pin `bada7f7` and stopped describing today's main.
#
# The overlay-fact adjudication of 2026-09-05 separates the two things
# that were fused in a single script:
#
#   · the HISTORICAL RECORD: kept by `check-c03-06-needs-decision.sh` and the two
#     `check-c13-01-iso42001-*.sh`, which from today check the integrity of THEIR record and do NOT
#     compare that absence against any live file. Their messages say so.
#   · the PRESENT FACT: this script, and only this one. One live contract, not three.
#
# ⛔ THREE RULES THAT THIS READER CANNOT BREAK, each for a measured defect:
#
#   1. IT READS SEALED BLOBS, NOT THE TREE. The three old scripts read files of the working
#      tree under `OLIVARES_ENT_DIR`: a modified local file changed their verdict without
#      moving `main`, so they could not prove that anything «landed on main». Here the
#      freshness seal is demanded (a repository gate), THAT `origin/main` is pinned and its objects are read with
#      `git --no-replace-objects`. The index, the tree and a HEAD of another branch do not take part.
#   2. IT IS NOT A CENSUS OF TOKENS. A comment that names `addonGate` cannot turn the
#      legal-hold evaluation red, and keeping `fromGrants(` / `StatusExpired` / the AIMS call
#      cannot make a body pass that no longer decides what the contract asserts.
#      `scripts/overlay-ast` parses the blobs with go/parser+go/ast, judges predicates over
#      the tree and compares the digest of the reviewed closed form. A new readable form
#      that the contract does not know how to verify is 1, «structure not verified». The catalog
#      row is read as DATA of the `[]AddonSpec` literal. That comparison lives in
#      `scripts/lib/overlay-facts.py`, the evaluator that this reader SHARES with
#      `check-overlay-candidate-facts.sh`; the candidate reader does not reimplement any predicate.
#   3. A SHA ADVANCE IS ONLY ACCEPTED IF THE PROPERTIES REMAIN TRUE. The record
#      pins `overlay_main_sha`, which `remeasure-overlay-actas.sh` already knows how to re-measure; if a
#      capability DISAPPEARS, the re-measured candidate stays red and the tool declares it
#      «CHANGED FACT … needs a decision» instead of curing it. Its allowlist is not widened.
#
# ⚠ WHAT THIS GATE DOES NOT ACCREDIT, said here so that it is not cited too much: it does not accredit a commercial
# panel, release signature, presence of bytes in a published artifact, ISO
# certification or production readiness. `panel_executed` is still false and `u_f`/`u_d` UNKNOWN, and
# this script DEMANDS that they stay so: a contract of facts cannot close a decision.
#
# ⛔ `go run` COLLAPSES THE EXIT CODE (a reader's Exit(2) becomes 1). The binary is built
# with GOWORK=off and run; 126/127 (noexec) is «could not look».

set -euo pipefail
NAME=check-overlay-live-facts
say() { printf '%s\n' "$*"; }
fail() { say "$NAME: FAIL — $*" >&2; exit 1; }
cannot() { say "$NAME: COULD NOT LOOK — $*" >&2; exit 2; }

# ⛔ ISOLATION OF INHERITED GIT SELECTORS, before the first git. This reader invokes git
# against TWO repositories (overlay and Community) and reserves scratch; `GIT_DIR` rules over
# `-C`, so an inherited selector would read ANOTHER object store. Fail-closed: not being able to
# load the sanitizer is «could not look», never CLEAN. OLIVARES_ROOT is not touched.
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	cannot "cannot source $_olivares_git_env (git-env isolation)"
}
unset _olivares_git_env

ROOT="${OLIVARES_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
cd "$ROOT" || cannot "cannot enter $ROOT"

JSON="${OLIVARES_OVERLAY_LIVE_FACTS_JSON:-design/overlay-live-facts.json}"
DOC="${OLIVARES_OVERLAY_LIVE_FACTS_DOC:-design/OVERLAY-LIVE-FACTS-2026-09-05.md}"

[ -f "$JSON" ] || cannot "missing $JSON"
[ -f "$DOC" ] || cannot "missing $DOC"
command -v python3 >/dev/null 2>&1 || cannot "python3 is not on PATH"
command -v git >/dev/null 2>&1 || cannot "git is not on PATH"
command -v go >/dev/null 2>&1 || cannot "go is not on PATH: the AST reader was not built"

AST_SRC="$ROOT/scripts/overlay-ast"
[ -d "$AST_SRC" ] && [ -f "$AST_SRC/main.go" ] && [ -f "$AST_SRC/go.mod" ] \
	|| cannot "missing $AST_SRC: the live contract cannot look without its AST reader"
FACTS="$ROOT/scripts/lib/overlay-facts.py"
[ -r "$FACTS" ] || cannot "missing $FACTS: the live contract cannot look without its fact evaluator"

# El documento del contrato vivo dice lo que el contrato NO cierra. Si pierde esa frase, el
# gate deja de ser legible como lo que es y se rehusa antes de mirar nada.
grep -q 'does not close the panel' "$DOC" || fail "$DOC lost the non-closure statement"
grep -q 'historical record' "$DOC" || fail "$DOC lost the link to the historical record"

# ⚠ `$OLIVARES_ENT_DIR` se resuelve AQUI, en codigo, para que el clasificador de actas siga
# viendo esta acta como VIVA (`check-overlay-actas-class.sh:56`).
ENT="${OLIVARES_ENT_DIR:-}"
[ -n "$ENT" ] || cannot "OLIVARES_ENT_DIR unset: no overlay is named, so nothing was measured"
[ -d "$ENT" ] || cannot "OLIVARES_ENT_DIR is not a directory: $ENT"
git -C "$ENT" rev-parse --git-dir >/dev/null 2>&1 || cannot "OLIVARES_ENT_DIR is not a git repo: $ENT"

# ⛔ FRESHNESS IS DEMANDED, NOT ASSUMED (a repository gate), and since LT1 the Module demands it, which is
# the one that captures: a frozen `origin/main` is not a verdict. On 2026-08-29 the whole box
# compared against a ref one merge behind and all the gates said CLEAN.
#
# ⛔ LT1 · THIS READER WAS ALREADY THE ONLY ONE OF THE SEVEN THAT READ EVERYTHING AT A CAPTURED 40-HEX, and it
# captured it from the RECORD (`pin = acta["overlay_main_sha"]`) after demanding that it match the live
# ref. That demand is exactly the coupling that LT1 removes: now the SHA is captured by the
# Module from the SEALED clone, and the record's `overlay_main_sha` becomes the BASELINE that the
# Module validates against its own objects (it exists, its distances are true of it, and it is an
# ANCESTOR of the captured main). The record is not rewritten so that this gate passes.
#
# ⚠ And its failure with an absent clone is NOT relaxed: this reader demands the clone and exits 2 without it. The
# `static-only` path that the other six keep does NOT exist here, on purpose.
. "$ROOT/scripts/lib/overlay-measurement.sh" || cannot "cannot load scripts/lib/overlay-measurement.sh"
trap _olivares_overlay_cleanup EXIT   # the measurement state, on every exit (the library leaves it to its caller)
_mrc=0
olivares_overlay_measure_open overlay-live-facts "$JSON" current "$ENT" || _mrc=$?
if [ "$_mrc" = 2 ]; then
	cannot "$OLIVARES_OVERLAY_MEASUREMENT_WHY"
elif [ "$_mrc" != 0 ]; then
	fail "$OLIVARES_OVERLAY_MEASUREMENT_WHY"
fi

[ -n "${TMPDIR:-}" ] && mkdir -p "$TMPDIR" 2>/dev/null
_bin_dir="$(mktemp -d "${TMPDIR:-/tmp}/overlayfacts-bin.XXXXXX")" \
	|| cannot "cannot create a scratch dir (TMPDIR=${TMPDIR:-unset})"
_err="$(mktemp "${TMPDIR:-/tmp}/overlayfacts.XXXXXX")" \
	|| cannot "cannot create a scratch file (TMPDIR=${TMPDIR:-unset})"
cleanup() { rm -rf "$_bin_dir" "$_err"; _olivares_overlay_cleanup; }
trap cleanup EXIT

AST_BIN="$_bin_dir/overlay-ast"
build_err="$(cd "$AST_SRC" && GOWORK=off go build -o "$AST_BIN" . 2>&1)" || {
	printf '%s\n' "$build_err" | sed 's/^/    /' >&2
	cannot "the overlay AST reader did not build"
}
if [ ! -x "$AST_BIN" ]; then
	cannot "built overlay-ast under TMPDIR=${TMPDIR:-/tmp} but it is not executable (noexec?)"
fi

_rc=0
# The fact evaluator is SHARED with `check-overlay-candidate-facts.sh` (OGL2 release-boundary
# decision 1): one file, the same predicates, digests and 0/1/2. This adapter hands it the
# Module's captured main and nothing else — there is no candidate SHA to override here.
python3 "$FACTS" main "$ENT" "$ROOT" "$JSON" "$AST_BIN" "$OLIVARES_OVERLAY_CURRENT_SHA" 2>"$_err" || _rc=$?

cat "$_err" >&2
# 126/127 is "python3 could not run": an unobserved input, so it enters the contracted
# translation as a 2 rather than as a code the record has no meaning for.
_reader_rc="$_rc"
if [ "$_rc" -eq 126 ] || [ "$_rc" -eq 127 ]; then
	say "$NAME: python3 could not run (exit $_rc)" >&2
	_reader_rc=2
fi
_frc=0
olivares_overlay_measure_finish "$_reader_rc" \
	"the captured current overlay main contradicts the live record: legal-hold consults no entitlement; durableLicensed applies the purchase composition; iso42001 catalogued with its build-tag cut; public slug map read at the CURRENT gitlink" \
	|| _frc=$?
case "$_frc" in
2) cannot "$OLIVARES_OVERLAY_FINAL_WHY" ;;
1) fail "$OLIVARES_OVERLAY_FINAL_WHY" ;;
esac

say "$NAME: CLEAN — on the SEALED overlay main: legal-hold override evaluation consults no"
say "  commercial entitlement; durableLicensed keeps the term AND applies the current"
say "  purchase composition to its pack; iso42001 is catalogued in compliance-packs with its"
say "  disposition and its build-tag cut. Panel/release stay OPEN (panel_executed=false,"
say "  u_f/u_d=UNKNOWN) and no certification is claimed. Bodies were judged by go/ast, not"
say "  by token presence."
exit 0
