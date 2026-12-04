#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# kept-checks.sh BASE [LIST] — every task in LIST (ci/kept-checks.txt), the checks nothing else
# runs, as a ratchet against BASE. A task that passes here is fine. A task that fails here is
# run on a checkout of BASE too:
#   - it fails this script when BASE passes it, or when its output gained lines BASE's lacks
#     (paths, hex ids and numbers normalized, success lines dropped, repeats counted);
#   - it is a warning when BASE fails it with the same output;
#   - exit 2 ("could not look"), a timeout, or the same on BASE, always fails.
# Each task runs with `task -x`, so its own exit code counts, for KEPT_CHECK_TIMEOUT seconds
# (600). Prints one line per task and each failure's new lines; exits 1 when any task fails.
#
# A line is a Taskfile task's name, or a check's name, a tab and the command it runs (bash, from
# the checkout's root): a check that nothing but this list runs keeps its command here, in one
# place, and needs no Taskfile entry. The name is what this script prints and what the shard
# file names; the same command runs on BASE.
set -euo pipefail

[ "$#" -ge 1 ] && [ "$#" -le 2 ] || { echo "usage: $0 BASE [LIST]" >&2; exit 2; }
base="$1"
ROOT="$(git rev-parse --show-toplevel)"
cd "$ROOT"
. scripts/lib/git-env.sh
list="${2:-ci/kept-checks.txt}"
limit="${KEPT_CHECK_TIMEOUT:-600}"
work="$(mktemp -d)"
trap 'git worktree remove --force "$work/base" >/dev/null 2>&1; rm -rf "$work"' EXIT
git worktree add --quiet --detach "$work/base" "$base"

# The output's lines, comparable across the two checkouts and across runs: the checkout and
# temporary paths, hex ids and numbers normalized, success lines (ok, PASS, a check mark)
# dropped, so a check that now covers one more file is not a new failure. The go command's
# «go: downloading <module> <version>» lines are dropped too: they describe the module cache,
# which the head run fills and the base run finds filled. A failed download prints
# «go: <module>@<version>: ...» and is kept.
norm() {
	sed -E -e "s#$ROOT#<root>#g; s#$work/base#<root>#g; s#${TMPDIR:-/tmp}/[^/[:space:]:]*#<tmp>#g" \
		-e 's/\x1b\[[0-9;]*m//g' -e 's/[0-9a-f]{7,64}/<id>/g; s/[0-9]+/N/g' "$1" |
		awk '!/^[[:space:]]*(ok|PASS)([[:space:]]|$)/ && !/^[[:space:]]*(✓|✅)/ && !/^go: downloading [^[:space:]]+ [^[:space:]]+$/ { print $0 " #" ++n[$0] }' | sort
}
run() { # run DIR TASK COMMAND OUT: prints the check's exit code (the command's, or the task's)
	local rc=0
	if [ -n "$3" ]; then
		(cd "$1" && timeout -k 10 "$limit" bash -c "$3") >"$4" 2>&1 </dev/null || rc=$?
	else
		(cd "$1" && timeout -k 10 "$limit" task -x "$2") >"$4" 2>&1 </dev/null || rc=$?
	fi
	echo "$rc"
}
blind() { [ "$1" = 2 ] || [ "$1" -ge 124 ]; }

# KEPT_SHARD=1|2 runs one of two legs (the verifier's log of the whole list: 72 minutes): the tasks named in KEPT_SHARD_FILE
# (ci/kept-checks-shard-2.txt, split by measured seconds) are leg 2, every other task of the list is leg 1. Unset runs them all.
# A bad number, a missing shard file or a leg with nothing to run is «could not look» (2), never a pass.
shard="${KEPT_SHARD:-}"
shardfile="${KEPT_SHARD_FILE:-ci/kept-checks-shard-2.txt}"
case "$shard" in
'' | 1 | 2) ;;
*) echo "kept-checks: KEPT_SHARD must be 1 or 2, not '$shard'" >&2; exit 2 ;;
esac
if [ -n "$shard" ] && [ ! -f "$shardfile" ]; then
	echo "kept-checks: the shard file $shardfile is missing" >&2
	exit 2
fi
in_leg() { # in_leg TASK: is it run by this leg
	[ -z "$shard" ] && return 0
	if grep -qxF "$1" "$shardfile"; then [ "$shard" = 2 ]; else [ "$shard" = 1 ]; fi
}
ran=0
failed=0
tab=$'\t'
while IFS= read -r line; do
	case "$line" in '' | '#'*) continue ;; esac
	t="${line%%"$tab"*}"
	cmd=""
	if [ "$t" != "$line" ]; then
		cmd="${line#*"$tab"}"
		[ -n "$cmd" ] || { echo "kept-checks: $t has a tab and no command" >&2; exit 2; }
	fi
	in_leg "$t" || continue
	ran=$((ran + 1))
	s=$SECONDS
	rc="$(run "$ROOT" "$t" "$cmd" "$work/head.log")"
	took=$((SECONDS - s))
	if [ "$rc" = 0 ]; then
		echo "ok    $t (${took}s)"
		continue
	fi
	if blind "$rc"; then
		echo "FAIL  $t: could not look or timed out (rc $rc, ${took}s)"
		tail -20 "$work/head.log" | sed 's/^/      /'
		failed=1
		continue
	fi
	brc="$(run "$work/base" "$t" "$cmd" "$work/base.log")"
	if [ "$brc" = 0 ] || blind "$brc"; then
		echo "FAIL  $t: rc $rc here, rc $brc on $base (${took}s)"
		tail -20 "$work/head.log" | sed 's/^/      /'
		failed=1
		continue
	fi
	new="$(comm -13 <(norm "$work/base.log") <(norm "$work/head.log"))"
	if [ -n "$new" ]; then
		echo "FAIL  $t: new output since $base (rc $rc, ${took}s)"
		printf '%s\n' "$new" | sed 's/ #[0-9]*$//; s/^/      /' | head -20
		failed=1
	else
		echo "warn  $t: fails on $base the same way (rc $rc, ${took}s)"
	fi
done <"$list"
if [ "$ran" = 0 ]; then
	echo "kept-checks: leg ${shard:-all} has no task to run (the list or the shard file is wrong)" >&2
	exit 2
fi
exit "$failed"
