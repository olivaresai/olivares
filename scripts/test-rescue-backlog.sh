#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# test-rescue-backlog.sh — tests for check-rescue-backlog.sh.
# Use disposable repositories, never live refs/rescate/*: integration would change
# the verdict without changes to the gate.
# requested the essential positive control: a patch already in the base under
# another SHA. Zero pending alone cannot distinguish integration from an empty check.
# The first attempt used an ancestor commit, so git cherry returned no + or - rows:
# there was nothing to compare, and that silent zero proved no discrimination.
set -uo pipefail
LC_ALL=C
export LC_ALL

_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

REPO_ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)"
GATE="$REPO_ROOT/scripts/check-rescue-backlog.sh"
[ -r "$GATE" ] || { echo "test-rescue-backlog: ⛔ CANNOT INSPECT: $GATE does not exist" >&2; exit 2; }

BENCH="$(mktemp -d "${TMPDIR:-/tmp}/rescue-bench.XXXXXX")" || exit 2
trap 'rm -rf -- "${BENCH:-}"' EXIT INT TERM

pass_count=0; fail_count=0
assert_rc() { if [ "$3" -eq "$2" ]; then printf '  ok    %-56s rc=%s\n' "$1" "$3"; pass_count=$((pass_count+1))
	else printf '  FAIL %-56s rc=%s (expected %s)\n' "$1" "$3" "$2"; fail_count=$((fail_count+1)); fi; }
says() { if grep -q "$2" "$BENCH/output" 2>/dev/null; then printf '  ok    %-56s NAMES it\n' "$1"; pass_count=$((pass_count+1))
	else printf '  FAIL %-56s does not report «%s»\n' "$1" "$2"; fail_count=$((fail_count+1)); fi; }

stage_repo() {
	R="$BENCH/repo"; rm -rf -- "$R"; mkdir -p "$R"
	git -C "$R" init -q -b main 2>/dev/null || return 1
	git -C "$R" config user.email b@b; git -C "$R" config user.name b
	printf 'base\n' > "$R/a.txt"; git -C "$R" add -A >/dev/null 2>&1
	git -C "$R" commit -qm base >/dev/null 2>&1
	git -C "$R" branch -f rescate/empty main >/dev/null 2>&1
}
run_gate() { ( cd "$BENCH/repo" && OLIVARES_RESCUE_BASE=main OLIVARES_RESCUE_LEDGER="$BENCH/ledger.md" bash "$GATE" ) >"$BENCH/output" 2>&1; }

stage_repo || { echo "test-rescue-backlog: ⛔ CANNOT INSPECT: could not stage the repository" >&2; exit 2; }

# 1 · a rescue whose patch is NOT in the baseline: PENDING
git -C "$BENCH/repo" checkout -q -b rescate/pending main
printf 'something new\n' > "$BENCH/repo/b.txt"
git -C "$BENCH/repo" add -A >/dev/null 2>&1; git -C "$BENCH/repo" commit -qm "unintegrated work" >/dev/null 2>&1
git -C "$BENCH/repo" checkout -q main
run_gate; assert_rc "a rescue with patches outside the baseline is RED" 1 "$?"
says "and NAMES the branch" "rescate/pending"
says "and reports how many patches" "1 unintegrated patch"
says "and reports its AGE" "day(s)"

# 2 · ⛔ THE POSITIVE CONTROL: same patch, ANOTHER SHA (the rebase case)
#    ⛔ WITH `-x`, AND IT IS NOT COSMETIC. Without it, cherry-picking a commit with the SAME tree, the
#       SAME message, the SAME author and within the SAME second produces the SAME SHA: git
#       resolves it as a fast-forward and the case's premise —«another SHA»— is FALSE. Measured: with that
#       version, the mutant that swaps `git cherry` for `merge-base --is-ancestor` SURVIVED with
#       10/0, because the two predicates answered the same on a fixture that did not discriminate.
#       `-x` adds the «(cherry picked from ...)» line to the message: same patch, another SHA, which is
#       exactly the case this gate exists to tell apart.
git -C "$BENCH/repo" checkout -q main
git -C "$BENCH/repo" cherry-pick -x "$(git -C "$BENCH/repo" rev-parse rescate/pending)" >/dev/null 2>&1
# and the premise is CHECKED before judging: a control whose assumption does not hold proves nothing
if git -C "$BENCH/repo" merge-base --is-ancestor rescate/pending main 2>/dev/null; then
	printf '  FAIL %-56s the fixture did NOT produce another SHA: the case does not distinguish behaviors\n' "(positive-control premise)"
	fail_count=$((fail_count + 1))
else
	printf '  ok    %-56s the fixture DOES produce another SHA\n' "(positive-control premise)"
	pass_count=$((pass_count + 1))
fi
run_gate; assert_rc "the SAME patch already in the baseline, with another SHA, is no longer counted" 0 "$?"

# 3 · the direction that does NOT fire: an empty rescue
git -C "$BENCH/repo" branch -D rescate/pending >/dev/null 2>&1
run_gate; assert_rc "no rescues with their own patches => CLEAN" 0 "$?"

# 4 · the ledger's explicit exit (NOT identical integration: squash, review…)
git -C "$BENCH/repo" checkout -q -b rescate/squashed main
printf 'other\n' > "$BENCH/repo/c.txt"
git -C "$BENCH/repo" add -A >/dev/null 2>&1; git -C "$BENCH/repo" commit -qm "integrated squashed" >/dev/null 2>&1
git -C "$BENCH/repo" checkout -q main
run_gate; assert_rc "a squashed patch is still counted WITHOUT a declaration" 1 "$?"
printf 'rescue-integrated: rescate/squashed abc1234 2026-09-02\n' > "$BENCH/ledger.md"
run_gate; assert_rc "and with a ledger declaration, is no longer counted" 0 "$?"

# 5 · the two forms of COULD NOT LOOK, which are never green
( cd "$BENCH" && OLIVARES_RESCUE_BASE=main bash "$GATE" ) >"$BENCH/output" 2>&1
assert_rc "outside a repository means CANNOT INSPECT" 2 "$?"
( cd "$BENCH/repo" && OLIVARES_RESCUE_BASE=no-such-base bash "$GATE" ) >"$BENCH/output" 2>&1
assert_rc "a missing baseline means CANNOT INSPECT, not clean" 2 "$?"

echo "test-rescue-backlog: $pass_count passed, $fail_count failed"
[ "$fail_count" -eq 0 ] || exit 1
exit 0
