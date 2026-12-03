#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-primitive-restyle-ratchet.sh - the battery of check-primitive-restyle-ratchet.sh.
#
# The script is run as a COPY inside a throwaway git repository at the default layout, with
# refs/remotes/origin/main pointing at a commit that holds the base baseline: the real script reads no
# override, so the battery needs none.
set -u

HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)"
# shellcheck source=lib/git-env.sh
. "$HERE/lib/git-env.sh" || { echo "FATAL: cannot source $HERE/lib/git-env.sh" >&2; exit 2; }
SCRIPT="$HERE/check-primitive-restyle-ratchet.sh"
REL="web/eslint-rules/primitive-restyle-baseline.json"

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
pass=0
fail=0

# A repository whose origin/main holds $1 as the baseline ("-" for none), and whose working tree holds $2.
fresh() {
	local base="$1" now="$2" dir
	dir="$(mktemp -d "$WORK/repo.XXXXXX")"
	git init -q "$dir"
	git -C "$dir" config user.email t@example.invalid
	git -C "$dir" config user.name t
	mkdir -p "$dir/scripts/lib" "$dir/web/eslint-rules"
	cp "$SCRIPT" "$dir/scripts/"
	cp "$HERE/lib/git-env.sh" "$dir/scripts/lib/"
	if [ "$base" != "-" ]; then printf '%s\n' "$base" > "$dir/$REL"; fi
	git -C "$dir" add -A
	git -C "$dir" commit -q -m base
	git -C "$dir" update-ref refs/remotes/origin/main HEAD
	if [ "$now" = "-" ]; then rm -f "$dir/$REL"; else printf '%s\n' "$now" > "$dir/$REL"; fi
	printf '%s' "$dir"
}

# expect NAME WANTED_RC OUTPUT_PATTERN BASE NOW
expect() {
	local name="$1" want="$2" pattern="$3" dir out rc
	dir="$(fresh "$4" "$5")"
	out="$(bash "$dir/scripts/check-primitive-restyle-ratchet.sh" 2>&1)"
	rc=$?
	if [ "$rc" -eq "$want" ] && printf '%s\n' "$out" | grep -Eq -- "$pattern"; then
		pass=$((pass + 1)); printf 'ok    %s\n' "$name"
	else
		fail=$((fail + 1)); printf 'FAIL  %s (rc %s, want %s)\n%s\n' "$name" "$rc" "$want" "$out"
	fi
}

BASE='{"src/a.tsx": 2, "src/b.tsx": 1}'
expect "unchanged passes"                            0 "no file rose"                                   "$BASE" "$BASE"
expect "a lower count passes and is said"            0 "baseline fell by 1"                             "$BASE" '{"src/a.tsx": 1, "src/b.tsx": 1}'
expect "a deleted row passes"                        0 "baseline fell by 1"                             "$BASE" '{"src/a.tsx": 2}'
expect "a raised count in the same diff fails"       1 "src/a.tsx: 2 -> 3"                              "$BASE" '{"src/a.tsx": 3, "src/b.tsx": 1}'
expect "a file the base did not hold fails"          1 "src/c.tsx: 0 -> 1.*did not hold"                "$BASE" '{"src/a.tsx": 2, "src/b.tsx": 1, "src/c.tsx": 1}'
expect "a raise cannot hide behind a fall elsewhere" 1 "src/c.tsx: 0 -> 1"                              "$BASE" '{"src/a.tsx": 1, "src/b.tsx": 1, "src/c.tsx": 1}'
expect "a baseline absent at the base is a landing"  0 "initial landing"                                "-"     "$BASE"
expect "an unreadable baseline is 2"                 2 "COULD NOT LOOK: cannot read"                    "$BASE" "-"
expect "a baseline that is not JSON is 2"            2 "COULD NOT LOOK: the baseline is unreadable"     "$BASE" 'not json'
expect "a zero or fractional count is 2"             2 "COULD NOT LOOK: the baseline is unreadable"     "$BASE" '{"src/a.tsx": 0}'
expect "a base that is not JSON is 2"                2 "COULD NOT LOOK: the baseline at origin/main"    'nope'  "$BASE"

# A repository whose base holds web/src/a.tsx (counted 2) and web/src/b.tsx (counted 1), and whose working
# tree then runs the commands in $1; $2 is the new baseline. Rename detection needs content to compare.
moved() {
	local setup="$1" now="$2" dir
	dir="$(fresh "$BASE" "$BASE")"
	mkdir -p "$dir/web/src"
	for f in a b; do seq 1 40 | sed "s/^/const $f = /" > "$dir/web/src/$f.tsx"; done
	git -C "$dir" add -A && git -C "$dir" commit -q -m files
	git -C "$dir" update-ref refs/remotes/origin/main HEAD
	(cd "$dir" && eval "$setup")
	printf '%s\n' "$now" > "$dir/$REL"
	printf '%s' "$dir"
}

# expect_moved NAME WANTED_RC OUTPUT_PATTERN SETUP NOW
expect_moved() {
	local name="$1" want="$2" pattern="$3" dir out rc
	dir="$(moved "$4" "$5")"
	out="$(bash "$dir/scripts/check-primitive-restyle-ratchet.sh" 2>&1)"
	rc=$?
	if [ "$rc" -eq "$want" ] && printf '%s\n' "$out" | grep -Eq -- "$pattern"; then
		pass=$((pass + 1)); printf 'ok    %s\n' "$name"
	else
		fail=$((fail + 1)); printf 'FAIL  %s (rc %s, want %s)\n%s\n' "$name" "$rc" "$want" "$out"
	fi
}

MV='mkdir -p web/src/moved && git mv web/src/a.tsx web/src/moved/a.tsx'
expect_moved "a renamed file keeps its row under the new name" 0 "src/a.tsx moved to src/moved/a.tsx; its row is held to 2" \
	"$MV" '{"src/moved/a.tsx": 2, "src/b.tsx": 1}'
expect_moved "a renamed file's row cannot rise"                1 "src/moved/a.tsx: 2 -> 3" \
	"$MV" '{"src/moved/a.tsx": 3, "src/b.tsx": 1}'
expect_moved "a renamed file whose old row stays is new"       1 "src/moved/a.tsx: 0 -> 1.*did not hold" \
	"$MV" '{"src/a.tsx": 2, "src/moved/a.tsx": 1, "src/b.tsx": 1}'
expect_moved "a copy is new, not a rename"                     1 "src/c.tsx: 0 -> 2.*did not hold" \
	'cp web/src/a.tsx web/src/c.tsx && git add web/src/c.tsx' '{"src/a.tsx": 2, "src/b.tsx": 1, "src/c.tsx": 2}'
expect_moved "a committed rename is seen as well"              0 "no file rose" \
	"$MV && git commit -q -m mv" '{"src/moved/a.tsx": 2, "src/b.tsx": 1}'

# No origin/main ref: could not look, never a pass.
dir="$(fresh "$BASE" "$BASE")"
git -C "$dir" update-ref -d refs/remotes/origin/main
out="$(bash "$dir/scripts/check-primitive-restyle-ratchet.sh" 2>&1)"; rc=$?
if [ "$rc" -eq 2 ] && printf '%s\n' "$out" | grep -q "origin/main is not a ref"; then
	pass=$((pass + 1)); echo "ok    a missing origin/main is 2"
else
	fail=$((fail + 1)); printf 'FAIL  a missing origin/main is 2 (rc %s)\n%s\n' "$rc" "$out"
fi

# A hook's GIT_DIR must not redirect the comparison to another repository.
dir="$(fresh "$BASE" '{"src/a.tsx": 3, "src/b.tsx": 1}')"
out="$(GIT_DIR=/nonexistent bash "$dir/scripts/check-primitive-restyle-ratchet.sh" 2>&1)"; rc=$?
if [ "$rc" -eq 1 ]; then
	pass=$((pass + 1)); echo "ok    an ambient GIT_DIR does not change the verdict"
else
	fail=$((fail + 1)); printf 'FAIL  an ambient GIT_DIR changed the verdict (rc %s)\n%s\n' "$rc" "$out"
fi

# check-class-ratchets.sh holds the tone-box and the text-px baselines against the base with the same script,
# told which baseline and what to call it. A repository with both at the base and in the working tree:
# classes BASE_TONE BASE_PX NOW_TONE NOW_PX ("-" for a file that is absent).
CLASS="$HERE/check-class-ratchets.sh"
TONE="web/src/lint/tone-box-baseline.json"
PX="web/src/lint/text-px-baseline.json"
classes() {
	local dir f i
	dir="$(mktemp -d "$WORK/repo.XXXXXX")"
	git init -q "$dir"
	git -C "$dir" config user.email t@example.invalid
	git -C "$dir" config user.name t
	mkdir -p "$dir/scripts/lib" "$dir/web/src/lint"
	cp "$SCRIPT" "$CLASS" "$dir/scripts/"
	cp "$HERE/lib/git-env.sh" "$dir/scripts/lib/"
	i=0
	for f in "$TONE" "$PX"; do
		i=$((i + 1))
		if [ "${!i}" != "-" ]; then printf '%s\n' "${!i}" > "$dir/$f"; fi
	done
	git -C "$dir" add -A
	git -C "$dir" commit -q -m base
	git -C "$dir" update-ref refs/remotes/origin/main HEAD
	i=2
	for f in "$TONE" "$PX"; do
		i=$((i + 1))
		if [ "${!i}" = "-" ]; then rm -f "$dir/$f"; else printf '%s\n' "${!i}" > "$dir/$f"; fi
	done
	printf '%s' "$dir"
}

# expect_classes NAME WANTED_RC OUTPUT_PATTERN BASE_TONE BASE_PX NOW_TONE NOW_PX
expect_classes() {
	local name="$1" want="$2" pattern="$3" dir out rc
	dir="$(classes "$4" "$5" "$6" "$7")"
	out="$(bash "$dir/scripts/check-class-ratchets.sh" 2>&1)"
	rc=$?
	if [ "$rc" -eq "$want" ] && printf '%s\n' "$out" | grep -Eq -- "$pattern"; then
		pass=$((pass + 1)); printf 'ok    %s\n' "$name"
	else
		fail=$((fail + 1)); printf 'FAIL  %s (rc %s, want %s)\n%s\n' "$name" "$rc" "$want" "$out"
	fi
}

T0='{"src/a.tsx": 2}'
P0='{"src/b.tsx": 3}'
expect_classes "both class baselines unchanged pass"          0 "tone-box-ratchet: no file rose"          "$T0" "$P0" "$T0" "$P0"
expect_classes "both fall and say so"                         0 "text-px-ratchet: no file rose; the baseline fell by 1" "$T0" "$P0" '{"src/a.tsx": 1}' '{"src/b.tsx": 2}'
expect_classes "a raised tone-box count fails, named"         1 "src/a.tsx: 2 -> 3" "$T0" "$P0" '{"src/a.tsx": 3}' "$P0"
expect_classes "a raised text-px count fails, named"          1 "src/b.tsx: 3 -> 4"                        "$T0" "$P0" "$T0" '{"src/b.tsx": 4}'
expect_classes "a new tone-box file fails"                    1 "src/c.tsx: 0 -> 1.*did not hold"          "$T0" "$P0" '{"src/a.tsx": 2, "src/c.tsx": 1}' "$P0"
expect_classes "a raise in one cannot hide behind a fall in the other" 1 "src/b.tsx: 3 -> 4" "$T0" "$P0" '{"src/a.tsx": 1}' '{"src/b.tsx": 4}'
expect_classes "both absent at the base are an initial landing" 0 "initial landing"                        "-" "-" "$T0" "$P0"
expect_classes "an unreadable class baseline is 2"            2 "COULD NOT LOOK: cannot read"              "$T0" "$P0" "$T0" "-"

echo "test-primitive-restyle-ratchet: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
