#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# CENSUS of duplicate session numbers in `origin/main` — the gap that a DIFF gate
# can never close.
#
# `lint:session-numbers` asks *«does this change claim a number that is already taken?»*, and that is
# the right question for a push. But once both sides have already landed **there is no
# change to look at**, and no run names them again. Measured on 2026-08-20 with the
# two files of a session number inside `origin/main`: the gate is not broken, its question
# no longer applies. A census over the TREE is what is needed.
#
# ⛔ WHAT THIS SCRIPT DOES NOT DO, AND IT IS DELIBERATE: it does NOT decide whether a duplicate is a collision.
#
# It cannot, and the attempt is measured. Of the 52 numbers with more than one file, collapsing
# «annexes» by slug prefix and by `-encargos/` subdirectory leaves 37 — and among those 37
# there are sessions that simply wrote six documents (a session number-contraste-fable5-*`)
# alongside real collisions (a session number, a session number). **The file name does not tell an
# annex from a collision**, and any additional rule —`-INFORME`, `-RESULT`, `-mutantes`,
# `-ADJUDICACION`…— would be a vocabulary that I invent: a census that only counts what
# you name for it is not a census.
#
# ⇒ That is why the question of THIS gate is another one, and it can be answered exactly:
#
#        «has a number that was NOT ambiguous BEFORE entered `main`?»
#
# The baseline freezes the ones that already were.
#
# ⛔⛔ AND THAT IS WHY THIS SCRIPT IS **NOT IN THE FAST LANE**, which is the decision that cost me the
#     most and the one to read before «fixing» it by wiring it in:
#
#   1. `lint:session-numbers` already rejected the global rule, and its reason is written in its
#      Taskfile `desc:`: *«a global uniqueness rule reports forty non-collisions and
#      gets ignored»*. I have measured it again today and it comes out the same: **52 numbers with more than one
#      file, 37 after collapsing annexes, and among those 37 there are sessions with six
#      legitimate documents.** A gate that shouts forty times teaches people to ignore it.
#   2. And it has an edge of its own that the baseline does NOT cure: **a session that lands its brief
#      and its REPORT in the same push** makes its number go from zero files to two, it comes in
#      as a «new duplicate» and **turns a correct push red**. A gate that goes red
#      when you do the normal thing is worse than not having one.
#
#   ⇒ This is a **CENSUS that is run**, not a door that blocks: `task census:session-
#     duplicates`. It is what was asked for —*«a periodic census over main, not a
#     diff gate»*— and it is the only thing the measurement supports. If some day somebody finds
#     the discriminator that separates an annex from a collision **without an invented vocabulary**,
#     then it can be wired in; until then, wiring it would be trading a gap for
#     noise, and noise is ignored too. A new number in the list is a fact, not a
# judgment: yesterday that number had one file and today it has two. That is exactly what happened
# with a session number and what nobody saw.
set -uo pipefail

BASE_REF="${OLIVARES_DUP_BASE_REF:-origin/main}"
BASELINE="${OLIVARES_DUP_BASELINE:-docs/session-number-duplicates-baseline.txt}"

die_unreadable() {
	echo "check-session-duplicates: ⛔ COULD NOT CHECK: $1" >&2
	echo "                          An inventory that cannot read the tree has not found zero" >&2
	echo "                          duplicates; it has not inspected them." >&2
	exit 2
}

for _a in "$@"; do
	case "$_a" in
	--list) LIST=1 ;;
	*) die_unreadable "unknown argument: $_a" ;;
	esac
done

command -v git >/dev/null 2>&1 || die_unreadable "git is unavailable"
git rev-parse --git-dir >/dev/null 2>&1 || die_unreadable "not inside a repository"
git rev-parse --verify --quiet "$BASE_REF" >/dev/null 2>&1 ||
	die_unreadable "cannot resolve '${BASE_REF}' — a missing ref is not a clean tree"

PATHS="$(git ls-tree -r --name-only "$BASE_REF" -- sessions/ 2>/dev/null)" ||
	die_unreadable "git ls-tree on ${BASE_REF} failed"

# POSITIVE CONTROL, and it is needed: «0 duplicates of 0 files» and «0 duplicates of 749» are
# the same sentence with a different meaning, and the first is not a green. If the sweep stops
# reaching `sessions/` —another path, another layout— this script has to say so, not approve.
TOTAL="$(printf '%s\n' "$PATHS" | grep -c '^sessions/S[0-9]' || true)"
if [ "${TOTAL:-0}" -lt 100 ]; then
	die_unreadable "only ${TOTAL:-0} session file(s) in ${BASE_REF} (expected hundreds)"
fi

# A number is DUPLICATED when two distinct paths carry it. Without collapsing anything: see the
# header. `[a-z]?` because suffixes such as `S123b` exist.
CURRENT_DUPS="$(printf '%s\n' "$PATHS" \
	| sed -n 's|^sessions/\(S[0-9]\{2,4\}[a-z]\?\)[-/].*|\1|p' \
	| LC_ALL=C sort | uniq -d)"

if [ "${LIST:-0}" = "1" ]; then
	printf '%s\n' "$CURRENT_DUPS"
	exit 0
fi

[ -r "$BASELINE" ] || die_unreadable "cannot read baseline ${BASELINE}"

NEW_DUPS="$(printf '%s\n' "$CURRENT_DUPS" | grep -vxF -f "$BASELINE" 2>/dev/null | grep . || true)"
GONE_DUPS="$(grep -vxF -f <(printf '%s\n' "$CURRENT_DUPS") "$BASELINE" 2>/dev/null | grep . || true)"
n_act="$(printf '%s\n' "$CURRENT_DUPS" | grep -c . || true)"
n_base="$(grep -c . "$BASELINE" || true)"

echo "check-session-duplicates: ${n_act} number(s) shared by multiple files in ${BASE_REF}, out of ${TOTAL} file(s) · baseline ${n_base}"

if [ -n "$NEW_DUPS" ]; then
	echo "check-session-duplicates: ⛔ A PREVIOUSLY UNAMBIGUOUS NUMBER IS NOW AMBIGUOUS:" >&2
	printf '%s\n' "$NEW_DUPS" | while IFS= read -r _n; do
		[ -n "$_n" ] || continue
		echo "  ${_n}" >&2
		printf '%s\n' "$PATHS" | grep "^sessions/${_n}[-/]" | sed 's/^/      /' >&2
	done
	echo "check-session-duplicates:" >&2
	echo "  If these are TWO DISTINCT SESSIONS, rename the later one and fix it here," >&2
	echo "  before merging to main. If this is an appendix to the same session, add its number to ${BASELINE}" >&2
	echo "  IN THIS COMMIT and explain in the commit message why it is not a collision." >&2
	exit 1
fi

if [ -n "$GONE_DUPS" ]; then
	echo "check-session-duplicates: ✔ $(printf '%s\n' "$GONE_DUPS" | grep -c .) resolved — reduce the baseline in the same commit:"
	printf '%s\n' "$GONE_DUPS" | sed 's/^/    /'
	echo "  A baseline that does not shrink when a duplicate is fixed turns the ratchet into a ceiling."
fi

echo "check-session-duplicates: OK — no new number becomes ambiguous."
