#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Battery for scripts/check-mid-operation.sh. Each case BUILDS the state it asserts —
# no case reads the real repo, and none takes for good a verdict that it has not provoked.
set -uo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SUT="$HERE/scripts/check-mid-operation.sh"
# ABSOLUTE path of bash, captured BEFORE touching the PATH. The «no git in the PATH» case invokes the
# SUT with an empty PATH, and with `bash "$SUT"` the one that did not find bash was the OUTER shell: it gave
# 127 (command not found) and looked like a failure of the gate. The 127 was the harness's.
BASH_BIN="$(command -v bash)"
# shellcheck source=scripts/lib/git-env.sh
. "$HERE/scripts/lib/git-env.sh"
olivares_git_env_isolate

passed=0; failed=0
check() {
	local label="$1" expected="$2" got="$3" extra="${4:-}"
	if [ "$expected" = "$got" ] && { [ -z "$extra" ] || [ "$extra" = "ok" ]; }; then
		printf '  ok    %-58s rc=%s\n' "$label" "$got"; passed=$((passed + 1))
	else
		printf '  FAIL  %-58s rc=%s (expected %s) %s\n' "$label" "$got" "$expected" "$extra"; failed=$((failed + 1))
	fi
}

W="$(mktemp -d)"
trap 'rm -rf "$W"' EXIT

# repo_with_conflict <dir> — leaves <dir> with two branches that collide on the SAME line.
repo_with_conflict() {
	local d="$1"
	mkdir -p "$d" && git -C "$d" init -q -b main
	printf 'original line\n' >"$d/f.txt"
	git -C "$d" add f.txt && git -C "$d" commit -q -m "base"
	git -C "$d" checkout -q -b other
	printf 'branch version\n' >"$d/f.txt"
	git -C "$d" commit -q -am "branch"
	git -C "$d" checkout -q main
	printf 'main version\n' >"$d/f.txt"
	git -C "$d" commit -q -am "main"
}

echo "CLEAN — a tree with no incomplete operations passes"
R="$W/clean"; mkdir -p "$R" && git -C "$R" init -q -b main
printf 'x\n' >"$R/f.txt"; git -C "$R" add f.txt; git -C "$R" commit -q -m "one"
out="$(cd "$R" && bash "$SUT" 2>&1)"; rc=$?
check "a freshly committed repository has no incomplete operations" 0 "$rc"
case "$out" in *"OK — no incomplete"*) e=ok ;; *) e="does not SAY so: $out" ;; esac
check "and explicitly reports it" 0 0 "$e"

echo "INCOMPLETE REBASE — the case that caused a partial push to main"
R="$W/rebase"; repo_with_conflict "$R"
git -C "$R" checkout -q other
git -C "$R" rebase main >/dev/null 2>&1 || true
out="$(cd "$R" && bash "$SUT" 2>&1)"; rc=$?
check "a rebase stopped by a conflict is RED" 1 "$rc"
case "$out" in *"INCOMPLETE REBASE"*) e=ok ;; *) e="does not name the rebase: $out" ;; esac
check "and NAMES the operation, not just the total" 1 1 "$e"
case "$out" in *"UNRESOLVED CONFLICTS"*) e=ok ;; *) e="does not list the files" ;; esac
check "and lists the conflicting files" 1 1 "$e"
# And the exact edge: the CONTENT gates pass over that same tree.
if [ -f "$R/f.txt" ] && grep -q '<<<<<<<' "$R/f.txt"; then e=ok; else e="the fixture did not leave markers"; fi
check "the partial tree exists and has markers (real fixture)" 1 1 "$e"
git -C "$R" rebase --abort >/dev/null 2>&1 || true
out="$(cd "$R" && bash "$SUT" 2>&1)"; rc=$?
check "after --abort it is clean again" 0 "$rc"

echo "INCOMPLETE MERGE — uncommitted MERGE_HEAD"
R="$W/merge"; repo_with_conflict "$R"
git -C "$R" merge other >/dev/null 2>&1 || true
out="$(cd "$R" && bash "$SUT" 2>&1)"; rc=$?
check "a merge with an unresolved conflict is RED" 1 "$rc"
case "$out" in *MERGE_HEAD*) e=ok ;; *) e="does not name MERGE_HEAD: $out" ;; esac
check "and names MERGE_HEAD" 1 1 "$e"

echo "INCOMPLETE CHERRY-PICK"
R="$W/pick"; repo_with_conflict "$R"
git -C "$R" cherry-pick other >/dev/null 2>&1 || true
out="$(cd "$R" && bash "$SUT" 2>&1)"; rc=$?
check "a cherry-pick with a conflict is RED" 1 "$rc"
case "$out" in *CHERRY_PICK_HEAD*) e=ok ;; *) e="does not name CHERRY_PICK_HEAD" ;; esac
check "and names CHERRY_PICK_HEAD" 1 1 "$e"

echo "LINKED WORKTREE — state is NOT in the main clone .git"
R="$W/wt-base"; repo_with_conflict "$R"
git -C "$R" worktree add -q "$W/wt-linked" other >/dev/null 2>&1
git -C "$W/wt-linked" rebase main >/dev/null 2>&1 || true
out="$(cd "$W/wt-linked" && bash "$SUT" 2>&1)"; rc=$?
check "an incomplete rebase IN A LINKED WORKTREE is detected" 1 "$rc"
out="$(cd "$R" && bash "$SUT" 2>&1)"; rc=$?
check "and the clean main clone is NOT affected" 0 "$rc"

echo "COULD NOT LOOK — never a pass"
out="$(cd "$W" && bash "$SUT" 2>&1)"; rc=$?
check "outside a git repository returns 2, not 0" 2 "$rc"
FAKE="$W/bin"; mkdir -p "$FAKE"
out="$(cd "$R" && PATH="$FAKE" "$BASH_BIN" "$SUT" 2>&1)"; rc=$?
check "without git in PATH returns 2, not 0" 2 "$rc"

echo
echo "check-mid-operation self-test: $passed passed, $failed failed"
[ "$failed" -eq 0 ]
