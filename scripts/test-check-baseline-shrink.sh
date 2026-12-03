#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Battery for scripts/check-baseline-shrink.sh — the META-GATE, the one that protects against SILENCING other
# gates. Its job is that a commit that removes entries from a ratchet baseline must also have touched
# something of what it removes, because «a commit that ONLY deletes lines is indistinguishable from silencing
# the gate».
#
# ⛔ WHY THIS BATTERY EXISTS. The subject carries its own incident in its header (2026-08-18: a
#    branch committed «tighten the drift baseline from 75 to 35» — one file, 40 lines fewer, ZERO
#    translations touched— and on integration, `main` turned red over files that nobody had touched, at
#    a cost of a working day for every contributor). It is a LIVE leg of the hook and until today it had
#    NO test of its own: neither battery nor `--selftest`. The lesson was written down and was defenseless.
#
# ⛔ AND THE EXPENSIVE PART IS WHEN IT IS NOTICED, which the script itself explains: on the branch the gate is GREEN —baseline and
#    tree agree there— and turns red on LANDING, when it already blocks everyone.
#
# NINE ROWS, EIGHT CREDITED BY MUTATION — each one dies with its mutant and ONLY with its own:
#   · remove WITHOUT touching the subject ⇒ 1        mutant: always accept             (FALSE GREEN)
#   · remove WHILE touching the subject ⇒ 0          mutant: never see work            (over-firing)
#   · hide it behind comments ⇒ 1                    mutant: count the RAW file        (FALSE GREEN)
#   · no trunk ⇒ 2                                   mutant: return 1
#   · outside a git tree ⇒ 2                         mutant: return 1
#   · poisoned GIT_DIR changes nothing               mutant: remove the environment sanitizing
#   · DTO census: removed while its feature changes ⇒ 0   mutant: read the type name as a path
#   · DTO census: removed while another feature changes ⇒ 1   mutant: accept any touched feature
# The seventh —«growing is not shrinking»— is NOT credited and says so in its place: it survived two
# mutants because the property is protected twice. Green does not credit; saying so is the remedy.
#
# LIFE CONTROL, measured: substituting the subject with an `exit 0`, the battery turns red
#   (5 rows fall). ⚠ BUT 2 SURVIVE, and it is not a defect that can be removed: they are the
#   ones that assert «clean», and a decoy that does nothing also exits 0. ⇒ The discriminating power
#   of this battery lives in the rows that expect 1 or 2; the rc 0 ones count as a positive control
#   —without them the reds would prove nothing— but they do NOT distinguish a live subject from a dead one.
#
# HERMETIC: it builds throwaway repositories and hands the subject its trunk and its list of baselines
# through the environment (`OLIVARES_BASELINE_TRUNK`, `OLIVARES_BASELINES`). It does not touch the live repository.
set -uo pipefail

_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# ⛔ GIT ISOLATION BEFORE ANYTHING: `GIT_DIR` beats `-C`, and a battery that sets up throwaway repos
#    WITHOUT isolating operates on the live repository. The subject already does it; its battery too.
. "$_env" || { echo "FATAL: cannot load $_env" >&2; exit 2; }
unset _env

GATE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/check-baseline-shrink.sh"
[ -f "$GATE" ] || { echo "FATAL: cannot find the subject at $GATE" >&2; exit 2; }
WORK="$(mktemp -d "${TMPDIR:-/tmp}/shrink-bat.XXXXXX")" || exit 2
trap 'rm -rf "$WORK"' EXIT INT TERM
pass=0; fail=0

repo() { # repo <name> <baseline-lines-on-the-trunk...>  -> prints the path
	local d="$WORK/$1"; shift
	mkdir -p "$d/docs" "$d/scripts"
	git -C "$d" init -q -b trunk
	git -C "$d" config user.email t@e; git -C "$d" config user.name t
	printf '%s\n' "$@" >"$d/docs/base.txt"
	printf 'x\n' >"$d/scripts/subject-one.sh"
	printf 'y\n' >"$d/scripts/subject-two.sh"
	git -C "$d" add -A . >/dev/null; git -C "$d" commit -qm base
	git -C "$d" checkout -q -b branch
	printf '%s' "$d"
}

run_gate() { # run_gate <dir> -> rc, output in $OUT
	OUT="$(cd "$1" && OLIVARES_BASELINE_TRUNK=trunk OLIVARES_BASELINES=docs/base.txt bash "$GATE" 2>&1)"
}

run_case() { # run_case <name> <expected-rc> <substring> <dir>
	local n="$1" want="$2" sub="$3" d="$4" rc=0
	run_gate "$d" || rc=$?
	if [ "$rc" -ne "$want" ]; then
		printf 'FAIL  %s: rc=%s, expected %s\n' "$n" "$rc" "$want"
		printf '%s\n' "$OUT" | head -4 | sed 's/^/        /'; fail=$((fail + 1)); return
	fi
	case "$OUT" in *"$sub"*) : ;; *)
		printf 'FAIL  %s: correct rc (%s) but did not report %s\n' "$n" "$rc" "$sub"
		printf '%s\n' "$OUT" | head -4 | sed 's/^/        /'; fail=$((fail + 1)); return ;;
	esac
	printf 'ok    %s (rc %s)\n' "$n" "$rc"; pass=$((pass + 1))
}

# --- 1 · REMOVING WITHOUT TOUCHING ITS SUBJECT = FINDING. It is the EXACT defect of the 2026-08-18 incident.
d="$(repo remove-without-touching scripts/subject-one.sh scripts/subject-two.sh)"
printf 'scripts/subject-one.sh\n' >"$d/docs/base.txt"
git -C "$d" add -A . >/dev/null; git -C "$d" commit -qm "shrink and nothing else" >/dev/null
run_case "removing an entry WITHOUT changing its subject is a finding" 1 "subject-two.sh" "$d"

# --- 2 · REMOVING WHILE TOUCHING ITS SUBJECT = CLEAN. Over-firing here blocks legitimate retirements, which is
#         the only healthy path to lower a ratchet debt.
d="$(repo quita-tocando scripts/subject-one.sh scripts/subject-two.sh)"
printf 'scripts/subject-one.sh\n' >"$d/docs/base.txt"
printf 'y arreglada\n' >"$d/scripts/subject-two.sh"
git -C "$d" add -A . >/dev/null; git -C "$d" commit -qm 'encoge Y toca su sujeto' >/dev/null
run_case "removing an entry WHILE changing its subject is clean" 0 "" "$d"

# --- 3 · GROWING IS NOT SHRINKING. A ratchet that goes up has nothing to justify.
#
#         ⚠ THIS ROW IS NOT CREDITED BY MUTATION, and it is said here so that nobody reads it as if
#           it were. TWO mutants were tried on it and it survived both:
#             · `-lt` -> `-ne` (any change is read as shrinkage): 0 deaths.
#             · `-gt 0` -> `-ge 0` in the guard of `n_quit`: 0 deaths.
#           The reason is that the property is protected TWICE: even if the first filter lets
#           growth through, `n_quit` comes out 0 —nothing has been removed— and the loop does not get to judge. That
#           is, the `-lt` is an OPTIMIZATION, not the decision.
#         ⇒ It is kept as a regression guard —if someone redoes the logic, this row notices— but
#           it does NOT count as coverage. A green row that kills no mutant is an ornament, and the
#           only honest remedy is to say so in its place.
d="$(repo grows scripts/subject-one.sh)"
printf 'scripts/subject-one.sh\nscripts/subject-two.sh\n' >"$d/docs/base.txt"
git -C "$d" add -A . >/dev/null; git -C "$d" commit -qm grows >/dev/null
run_case "a baseline that GROWS is not a reduction" 0 "" "$d"

# --- 4 · A REMOVED ENTRY DOES NOT HIDE BEHIND ADDED COMMENTS. The count is made over
#         USEFUL lines: if the RAW file were measured, removing one entry and adding two comments
#         would leave the file LONGER and the shrinkage would go unnoticed — FALSE GREEN, which is the
#         expensive direction. The first version of this row only added comments and killed NO
#         mutant: it passed without watching anything.
d="$(repo hide-behind-comments scripts/subject-one.sh scripts/subject-two.sh)"
printf '# note one\n# note two\n\nscripts/subject-one.sh\n' >"$d/docs/base.txt"
git -C "$d" add -A . >/dev/null; git -C "$d" commit -qm 'removes one and adds comments' >/dev/null
run_case "added comments do not hide a removed entry" 1 "subject-two.sh" "$d"

# --- 5 · NO TRUNK = COULD NOT LOOK (2), NEVER 1 OR 0. Collapsing «I could not» into «there is a failure» or into
#         «it is clean» is the failure that this house has seen most often.
d="$(repo no-trunk scripts/subject-one.sh)"
OUT="$(cd "$d" && OLIVARES_BASELINE_TRUNK=does-not-exist OLIVARES_BASELINES=docs/base.txt bash "$GATE" 2>&1)"; rc=$?
if [ "$rc" -eq 2 ] && case "$OUT" in *"COULD NOT CHECK"*) true ;; *) false ;; esac; then
	printf 'ok    no comparison trunk returns 2, not 1 or 0 (rc 2)\n'; pass=$((pass + 1))
else
	printf 'FAIL  no trunk: rc=%s, expected 2 with COULD NOT LOOK\n' "$rc"
	printf '%s\n' "$OUT" | head -3 | sed 's/^/        /'; fail=$((fail + 1))
fi

# --- 6 · OUTSIDE A GIT TREE = 2. Same reason: the third answer has its class.
OUT="$(cd "$WORK" && OLIVARES_BASELINE_TRUNK=trunk bash "$GATE" 2>&1)"; rc=$?
if [ "$rc" -eq 2 ]; then printf 'ok    outside a git tree returns 2 (rc 2)\n'; pass=$((pass + 1))
else printf 'FAIL  outside a git tree: rc=%s, expected 2\n' "$rc"; fail=$((fail + 1)); fi

# --- 7 · THE GIT ENVIRONMENT IS ISOLATED. `GIT_DIR` WINS over `-C` and `cd`: if the subject does not sanitize the
#         environment, a poisoned `GIT_DIR` makes it measure ANOTHER repository —the live one— while it believes it
#         measures the one in front of it. This gate COMPARES TREES, so that failure does not error: it gives a
#         verdict about the wrong tree, which is worse.
#
#         The case: same throwaway repo, same removal without touching the subject, but with `GIT_DIR`
#         pointing elsewhere. If the sanitizing works, the verdict does NOT change: it is still 1 and it still
#         names `subject-two.sh`.
d="$(repo poisoned-git-dir scripts/subject-one.sh scripts/subject-two.sh)"
printf 'scripts/subject-one.sh\n' >"$d/docs/base.txt"
git -C "$d" add -A . >/dev/null; git -C "$d" commit -qm "shrink and nothing else" >/dev/null
_poison="$WORK/poison.git"; git init -q --bare "$_poison" 2>/dev/null
OUT="$(cd "$d" && GIT_DIR="$_poison" GIT_WORK_TREE="$WORK" \
	OLIVARES_BASELINE_TRUNK=trunk OLIVARES_BASELINES=docs/base.txt bash "$GATE" 2>&1)"; rc=$?
if [ "$rc" -eq 1 ] && case "$OUT" in *subject-two.sh*) true ;; *) false ;; esac; then
	printf 'ok    poisoned GIT_DIR does NOT change the verdict: environment is sanitized (rc 1)\n'; pass=$((pass + 1))
else
	printf 'FAIL  poisoned GIT_DIR: rc=%s, expected 1 naming subject-two.sh\n' "$rc"
	printf '%s\n' "$OUT" | head -3 | sed 's/^/        /'; fail=$((fail + 1))
fi

# --- 8 and 9 · THE DTO CENSUS FORMAT. web/dto-census-baseline.txt is not a list of paths: a line is
#         `decl<TAB><feature><TAB><type>` or `call<TAB><feature><TAB><METHOD path><TAB><type>`, and its
#         last field is a type name, which no output of `git diff --name-only` ends in. Read as a path,
#         every honest lowering was «without work» (review of PR 6205, 2026-11-15: the first slice,
#         which converted exactly the types it removed, was refused). The subject of an entry is its
#         feature: a push that changes a file of that feature has done work on it; one that does not,
#         has not.
census_repo() { # census_repo <name> -> prints the path; the trunk lists two agentops types
	local d="$WORK/$1"
	mkdir -p "$d/web/src/features/agentops" "$d/web/src/features/sessions"
	git -C "$d" init -q -b trunk
	git -C "$d" config user.email t@e; git -C "$d" config user.name t
	printf 'decl\tagentops\tRunDTO\ndecl\tagentops\tRunPinDTO\n' >"$d/web/dto-census-baseline.txt"
	printf 'export interface RunDTO {}\nexport interface RunPinDTO {}\n' >"$d/web/src/features/agentops/types.ts"
	printf 'export interface Other {}\n' >"$d/web/src/features/sessions/types.ts"
	git -C "$d" add -A . >/dev/null; git -C "$d" commit -qm base
	git -C "$d" checkout -q -b branch
	printf '%s' "$d"
}
# export-closure: hub-only web/dto-census-baseline.txt — the export withholds the real baseline; each case reads the copy census_repo writes into its own repository
run_census_case() { # run_census_case <name> <expected-rc> <substring> <dir>
	local n="$1" want="$2" sub="$3" d="$4" rc=0
	if [ -f "$d/web/dto-census-baseline.txt" ]; then
		OUT="$(cd "$d" && OLIVARES_BASELINE_TRUNK=trunk OLIVARES_BASELINES=web/dto-census-baseline.txt bash "$GATE" 2>&1)" || rc=$?
	else
		OUT="no census baseline in the case's repository"; rc=2
	fi
	if [ "$rc" -ne "$want" ] || case "$OUT" in *"$sub"*) false ;; *) true ;; esac; then
		printf 'FAIL  %s: rc=%s, expected %s naming «%s»\n' "$n" "$rc" "$want" "$sub"
		printf '%s\n' "$OUT" | head -4 | sed 's/^/        /'; fail=$((fail + 1)); return
	fi
	printf 'ok    %s (rc %s)\n' "$n" "$rc"; pass=$((pass + 1))
}
d="$(census_repo census-honest)"
printf 'decl\tagentops\tRunDTO\n' >"$d/web/dto-census-baseline.txt"
printf 'export interface RunDTO {}\nexport type RunPinDTO = components["schemas"]["Pin"]\n' >"$d/web/src/features/agentops/types.ts"
git -C "$d" add -A . >/dev/null; git -C "$d" commit -qm "convert RunPinDTO and lower the census" >/dev/null
run_census_case "a census entry removed WHILE its feature changes is clean" 0 "" "$d"
d="$(census_repo census-silenced)"
printf 'decl\tagentops\tRunDTO\n' >"$d/web/dto-census-baseline.txt"
printf 'export interface Other { x?: string }\n' >"$d/web/src/features/sessions/types.ts"
git -C "$d" add -A . >/dev/null; git -C "$d" commit -qm "lower the census, change another feature" >/dev/null
run_census_case "a census entry removed while ANOTHER feature changes is a finding" 1 "RunPinDTO" "$d"

printf '\ntest-check-baseline-shrink: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
