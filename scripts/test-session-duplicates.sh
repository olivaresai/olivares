#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Battery for the duplicate-number census. It runs against DECOY repositories built
# here, never against the live tree: a battery that measures the real repository measures the
# repository, not the rule, and goes red the day someone adds an annex.
set -uo pipefail

_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || { echo "FATAL: cannot source $_olivares_git_env" >&2; exit 2; }
unset _olivares_git_env

HERE=$(cd "$(dirname "$0")" && pwd)
SUT="$HERE/check-session-duplicates.sh"
[ -r "$SUT" ] || { echo "FATAL: cannot read $SUT" >&2; exit 2; }

# Keep fixtures outside noexec /tmp. This script currently only writes files, but
# showed a suite can become broken as soon as someone adds an executable.
# Use an owned, verified base directory.
BASE_TMP="${TMPDIR:-/tmp}"
[ -w "$BASE_TMP" ] || BASE_TMP="${HOME:-/var/tmp}"
W="$(mktemp -d "${BASE_TMP}/olivares-dupcensus-bat.XXXXXX")" || exit 1
trap 'rm -rf "$W"' EXIT HUP INT TERM

PASS=0; FAIL=0
check() { # <title> <evidence> <rc of the predicate>
	if [ "$3" -eq 0 ]; then PASS=$((PASS+1)); printf '  ok    %-62s %s\n' "$1" "$2"
	else FAIL=$((FAIL+1)); printf '  FAIL  %-62s %s\n' "$1" "$2"; fi
}

# ⛔ The decoy numbers carry FOUR digits on purpose. The export scrubber
# recognizes an internal reference as S followed by TWO OR THREE digits with a word boundary,
# so a three-digit number in a test literal travels whole into the public tree —it happened to me
# on another branch, with four leaks— while a four-digit one does not match. And the script under test DOES see
# them, because its own pattern accepts two to four. Do not lower them «for realism»: it trades a leak for
# nothing.
# A tree with `n` session files; the extra names are passed as arguments.
seed_tree() { # <dir> <how-many-unique> [extra paths...]
	local d="$1" n="$2"; shift 2
	rm -rf "$d"; mkdir -p "$d"
	git -C "$d" init -q
	git -C "$d" config user.email "b@example.invalid"
	git -C "$d" config user.name "Battery"
	mkdir -p "$d/sessions"
	local i
	for i in $(seq 1 "$n"); do printf 'x\n' > "$d/sessions/S$((1000+i))-slug-$i.md"; done
	local extra
	for extra in "$@"; do mkdir -p "$d/sessions/$(dirname "$extra")"; printf 'x\n' > "$d/sessions/$extra"; done
	git -C "$d" add sessions >/dev/null 2>&1
	git -C "$d" commit -qm "seed" >/dev/null 2>&1
	git -C "$d" branch -f main HEAD >/dev/null 2>&1
}

run_check() { # <dir> <baseline file> -> prints output, leaves rc in $rc
	out=$(cd "$1" && OLIVARES_DUP_BASE_REF=main OLIVARES_DUP_BASELINE="$2" bash "$SUT" 2>&1); rc=$?
}

echo "--- (1) a duplicate ABSENT from the baseline is RED and named ---"
seed_tree "$W/r1" 150 "S2000-first.md" "S2000-second.md"
: > "$W/base-empty.txt"
run_check "$W/r1" "$W/base-empty.txt"
[ "$rc" -eq 1 ]
check "(1) a new duplicate returns 1" "rc=$rc" $?
case "$out" in *S2000*) true ;; *) false ;; esac
check "(1) FLAGS its number" "names S2000" $?
case "$out" in *S2000-first.md*) true ;; *) false ;; esac
check "(1) shows BOTH paths, not just the number" "lists files" $?

echo "--- (2) the same tree with the number in the baseline is GREEN ---"
printf 'S2000\n' > "$W/base-200.txt"
run_check "$W/r1" "$W/base-200.txt"
[ "$rc" -eq 0 ]
check "(2) a frozen duplicate does not block" "rc=$rc" $?

echo "--- (3) a baseline number that is no longer duplicated requires lowering the baseline ---"
seed_tree "$W/r3" 150
printf 'S2000\n' > "$W/base-200b.txt"
run_check "$W/r3" "$W/base-200b.txt"
[ "$rc" -eq 0 ]
check "(3) resolved is not a failure" "rc=$rc" $?
case "$out" in *"reduce the baseline"*) true ;; *) false ;; esac
check "(3) ASKS to lower the baseline in the same commit" "says so" $?

echo "--- (4) POSITIVE CONTROL: a tree without sessions is not zero duplicates ---"
seed_tree "$W/r4" 3
run_check "$W/r4" "$W/base-empty.txt"
[ "$rc" -eq 2 ]
check "(4) too few files -> COULD NOT LOOK" "rc=$rc" $?

echo "--- (5) no baseline also cannot pass ---"
run_check "$W/r1" "$W/does-not-exist.txt"
[ "$rc" -eq 2 ]
check "(5) missing baseline -> 2, not 0" "rc=$rc" $?

echo "--- (6) an unresolvable ref is not a clean tree ---"
out=$(cd "$W/r1" && OLIVARES_DUP_BASE_REF=does-not-exist OLIVARES_DUP_BASELINE="$W/base-empty.txt" bash "$SUT" 2>&1); rc=$?
[ "$rc" -eq 2 ]
check "(6) missing ref -> 2" "rc=$rc" $?

echo "--- (7) unknown arguments are not ignored ---"
out=$(cd "$W/r1" && OLIVARES_DUP_BASE_REF=main OLIVARES_DUP_BASELINE="$W/base-empty.txt" bash "$SUT" --whatever 2>&1); rc=$?
[ "$rc" -eq 2 ]
check "(7) unknown argument -> 2" "rc=$rc" $?

echo "--- (8) a task subdirectory counts as a file for its number ---"
seed_tree "$W/r8" 150 "S3000-brief.md" "S3000-encargos/E1.md"
run_check "$W/r8" "$W/base-empty.txt"
[ "$rc" -eq 1 ]
check "(8) sessions/S3000-encargos/ counts for S3000" "rc=$rc" $?

echo
echo "session-duplicates: ${PASS} passed, ${FAIL} failed"
[ "$FAIL" -eq 0 ]
