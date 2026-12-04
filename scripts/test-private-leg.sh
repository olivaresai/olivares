#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-private-leg.sh — both halves of scripts/private-leg.sh on throwaway trees:
# the guard must RUN (and propagate exit codes exactly) when the directory
# exists, say NOT APPLICABLE visibly when the tree is a stamped public export,
# and refuse to guess when it is neither. Every red row is exercised, not
# assumed: the battery builds each tree shape and asserts the exit code AND the
# words the operator would read. Hermetic: no network, no toolchain, bash +
# coreutils only; safe under a noexec TMPDIR (the guard is always read by bash,
# never execve'd from the fixture tree).
set -u

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
pass=0
fail=0
check() { # check <label> <expect> <rc>
	if [ "$3" -eq 0 ]; then
		pass=$((pass + 1))
		printf '  ok    %s\n' "$1"
	else
		fail=$((fail + 1))
		printf '  FAIL  %-58s %s\n' "$1" "$2"
	fi
}

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

mk_tree() { # mk_tree <name> [marker] -> a tree carrying the REAL guard script
	local t="$TMP/$1"
	mkdir -p "$t/scripts"
	cp "$ROOT/scripts/private-leg.sh" "$t/scripts/"
	[ "${2:-}" = marker ] && echo "# public-export marker (fixture)" >"$t/PUBLIC-EXPORT.md"
	echo "$t"
}

# 1) directory present: the command executes INSIDE the directory, not beside it
t="$(mk_tree hub)"
# WITH CONTENT, and not a bare `mkdir -p`: since 2026-08-19 an EMPTY directory counts as
# absent, because go-task MANUFACTURES the `dir:` of a task that fails and that leftover made the
# guard blind forever (see the header of private-leg.sh). A truly present leg has
# files; an empty directory is exactly the poisoned state that is now rejected.
mkdir -p "$t/cloud/control-plane"
: >"$t/cloud/control-plane/go.mod"
out="$(bash "$t/scripts/private-leg.sh" probe cloud/control-plane pwd)"
[ "$out" = "$t/cloud/control-plane" ]
check "dir present: command executes inside the leg directory" "pwd inside the leg dir" $?

# 2) directory present: the command's exit code survives untouched (the go-run
#    lesson: a wrapper that flattens exit codes turns three answers into two)
bash "$t/scripts/private-leg.sh" probe cloud/control-plane sh -c 'exit 7'
[ $? -eq 7 ]
check "dir present: exit 7 propagates as 7, not as 1" "exact exit code" $?

# 2-bis) EMPTY directory in a PUBLIC tree: counts as absent. It is the leftover go-task
#        leaves when a leg declared with `dir:` fails, and without this case nobody tests the behavior
#        that closes that loop.
t="$(mk_tree pub marker)"
mkdir -p "$t/cloud/control-plane"
out="$(bash "$t/scripts/private-leg.sh" probe cloud/control-plane false 2>&1)"; rc=$?
[ "$rc" -eq 0 ] && printf '%s' "$out" | grep -q 'NOT APPLICABLE'
check "empty dir in a public tree: NOT APPLICABLE, payload not executed" "rc=$rc" $?

# 3) public tree: NOT APPLICABLE, exit 0, and the command is NOT run (`false`
#    as the payload: if the guard wrongly executed it, this row goes red)
t="$(mk_tree pub marker)"
out="$(bash "$t/scripts/private-leg.sh" probe cloud/control-plane false)"
rc=$?
[ "$rc" -eq 0 ] && printf '%s' "$out" | grep -q "NOT APPLICABLE"
check "public tree: NOT APPLICABLE, exit 0, payload not executed" "marker honoured" $?

# 4) public tree: the note reaches the job summary when CI offers one — the
#    whole point is that 'not applicable' is read, not buried in a step log
sum="$TMP/summary"
: >"$sum"
GITHUB_STEP_SUMMARY="$sum" bash "$t/scripts/private-leg.sh" probe cloud/control-plane false >/dev/null
grep -q "NOT APPLICABLE" "$sum"
check "public tree: the note lands in GITHUB_STEP_SUMMARY" "summary written" $?

# 5) neither tree: no directory, no marker -> refuse loudly, exit 1
t="$(mk_tree bare)"
out="$(bash "$t/scripts/private-leg.sh" probe cloud/control-plane true 2>&1)"
rc=$?
[ "$rc" -eq 1 ] && printf '%s' "$out" | grep -q "Refusing to guess"
check "no dir, no marker: exit 1 with an explanation" "fail-closed refusal" $?

# 6) misuse is 'could not look' (exit 2), never a pass
bash "$ROOT/scripts/private-leg.sh" only-two-args 2>/dev/null
[ $? -eq 2 ]
check "fewer than three arguments: usage error, exit 2" "exit 2" $?

# 7) RED half of the marker design: deleting the marker in a public clone must
#    degrade to the loud refusal (answer 3), never to a silent green (answer 2)
t="$(mk_tree pub2 marker)"
rm "$t/PUBLIC-EXPORT.md"
bash "$t/scripts/private-leg.sh" probe cloud/control-plane true 2>/dev/null
[ $? -eq 1 ]
check "deleted marker degrades to red, not to green" "loud degradation" $?

# 8) THE BLIND ONE SAYS WHERE TO FIX IT, AND THE SCOPE MATTERS. `node_modules` lives in the working
#    tree and is in .gitignore, so it is PER WORKTREE; this clone has 561. The message said
#    «once per container» and cost a whole night of blindness to whoever followed it to the letter.
#    Here the word that changes the behavior is pinned, not the whole sentence.
t="$(mk_tree deps)"
mkdir -p "$t/commercial/license-worker"
: >"$t/commercial/license-worker/package.json"
out="$(bash "$t/scripts/private-leg.sh" probe commercial/license-worker true 2>&1)"
rc=$?
[ "$rc" -eq 3 ] && printf '%s' "$out" | grep -q "CANNOT LOOK"
check "package.json without node_modules: unavailable evidence, exit 3" "exit 3 + CANNOT LOOK" $?
printf '%s' "$out" | grep -q "per worktree, not per container"
check "unavailable evidence names the correct SCOPE (worktree, not container)" "actionable advice" $?

# 9) INERT, and it is the one that gives 8 its value: a leg WITH node_modules must not print any of this.
#    Without this case, a message that always prints would pass 8 and be noise on every good run.
mkdir -p "$t/commercial/license-worker/node_modules"
: >"$t/commercial/license-worker/node_modules/.keep"
out="$(bash "$t/scripts/private-leg.sh" probe commercial/license-worker true 2>&1)"
printf '%s' "$out" | grep -q "per worktree" && rc=1 || rc=0
check "with node_modules: does NOT print the advice" "silence in the passing case" "$rc"

printf 'private-leg: %d ok, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
