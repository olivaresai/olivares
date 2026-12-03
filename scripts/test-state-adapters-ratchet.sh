#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-state-adapters-ratchet.sh - the battery of check-state-adapters-ratchet.sh.
#
# The script is run as a COPY inside a throwaway git repository at the default layout, with
# refs/remotes/origin/main pointing at a commit that holds the base baseline: the real script reads no
# override, so the battery needs none.
set -u

HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)"
# shellcheck source=lib/git-env.sh
. "$HERE/lib/git-env.sh" || { echo "FATAL: cannot source $HERE/lib/git-env.sh" >&2; exit 2; }
SCRIPT="$HERE/check-state-adapters-ratchet.sh"
REL="web/src/components/ui/state-adapters.baseline.json"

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
	mkdir -p "$dir/scripts/lib" "$dir/web/src/components/ui"
	cp "$SCRIPT" "$dir/scripts/"
	cp "$HERE/lib/git-env.sh" "$dir/scripts/lib/"
	if [ "$base" != "-" ]; then printf '%s\n' "$base" > "$dir/$REL"; fi
	git -C "$dir" add -A
	git -C "$dir" commit -q -m base
	git -C "$dir" update-ref refs/remotes/origin/main HEAD
	if [ "$now" = "-" ]; then rm -f "$dir/$REL"; else printf '%s\n' "$now" > "$dir/$REL"; fi
	printf '%s' "$dir"
}

check() {
	local name="$1" want="$2" pattern="$3" out="$4" rc="$5"
	if [ "$rc" -eq "$want" ] && printf '%s\n' "$out" | grep -Eq -- "$pattern"; then
		pass=$((pass + 1)); printf 'ok    %s\n' "$name"
	else
		fail=$((fail + 1)); printf 'FAIL  %s (rc %s, want %s)\n%s\n' "$name" "$rc" "$want" "$out"
	fi
}

# expect NAME WANTED_RC OUTPUT_PATTERN BASE NOW
expect() {
	local dir out rc
	dir="$(fresh "$4" "$5")"
	out="$(bash "$dir/scripts/check-state-adapters-ratchet.sh" 2>&1)"
	rc=$?
	check "$1" "$2" "$3" "$out" "$rc"
}

BASE='["a.tsx", "b.tsx"]'
expect "unchanged passes"                           0 "no file was added"                          "$BASE" "$BASE"
expect "a deleted row passes and is said"           0 "the baseline fell by 1"                     "$BASE" '["a.tsx"]'
expect "a file the base did not hold fails"         1 "c.tsx.*did not hold"                        "$BASE" '["a.tsx", "b.tsx", "c.tsx"]'
expect "an addition cannot hide behind a deletion"  1 "c.tsx.*did not hold"                        "$BASE" '["a.tsx", "c.tsx"]'
expect "a baseline absent at the base is a landing" 0 "initial landing"                            "-"     "$BASE"
expect "an unreadable baseline is 2"                2 "COULD NOT LOOK: cannot read"                "$BASE" "-"
expect "a baseline that is not JSON is 2"           2 "COULD NOT LOOK: the baseline is unreadable" "$BASE" 'not json'
expect "a baseline that is not a list of paths is 2" 2 "COULD NOT LOOK: the baseline is unreadable" "$BASE" '{"a.tsx": 1}'
expect "a base that is not JSON is 2"               2 "COULD NOT LOOK: the baseline at origin/main" 'nope'  "$BASE"

# A repository whose base holds web/src/a.tsx and web/src/b.tsx (both in the baseline), and whose working
# tree then runs the commands in $1; $2 is the new baseline. Rename detection needs content to compare.
moved() {
	local setup="$1" now="$2" dir
	dir="$(fresh "$BASE" "$BASE")"
	for f in a b; do seq 1 40 | sed "s/^/const $f = /" > "$dir/web/src/$f.tsx"; done
	git -C "$dir" add -A && git -C "$dir" commit -q -m files
	git -C "$dir" update-ref refs/remotes/origin/main HEAD
	(cd "$dir" && eval "$setup")
	printf '%s\n' "$now" > "$dir/$REL"
	printf '%s' "$dir"
}

# expect_moved NAME WANTED_RC OUTPUT_PATTERN SETUP NOW
expect_moved() {
	local dir out rc
	dir="$(moved "$4" "$5")"
	out="$(bash "$dir/scripts/check-state-adapters-ratchet.sh" 2>&1)"
	rc=$?
	check "$1" "$2" "$3" "$out" "$rc"
}

MV='mkdir -p web/src/moved && git mv web/src/a.tsx web/src/moved/a.tsx'
expect_moved "a renamed file keeps its row under the new name" 0 "a.tsx moved to moved/a.tsx" \
	"$MV" '["b.tsx", "moved/a.tsx"]'
expect_moved "a renamed file whose old row stays is new"       1 "moved/a.tsx.*did not hold" \
	"$MV" '["a.tsx", "b.tsx", "moved/a.tsx"]'
expect_moved "a copy is new, not a rename"                     1 "c.tsx.*did not hold" \
	'cp web/src/a.tsx web/src/c.tsx && git add web/src/c.tsx' '["a.tsx", "b.tsx", "c.tsx"]'
expect_moved "a committed rename is seen as well"              0 "no file was added" \
	"$MV && git commit -q -m mv" '["b.tsx", "moved/a.tsx"]'

# No origin/main ref: could not look, never a pass.
dir="$(fresh "$BASE" "$BASE")"
git -C "$dir" update-ref -d refs/remotes/origin/main
out="$(bash "$dir/scripts/check-state-adapters-ratchet.sh" 2>&1)"; rc=$?
check "a missing origin/main is 2" 2 "origin/main is not a ref" "$out" "$rc"

# A hook's GIT_DIR must not redirect the comparison to another repository.
dir="$(fresh "$BASE" '["a.tsx", "b.tsx", "c.tsx"]')"
out="$(GIT_DIR=/nonexistent bash "$dir/scripts/check-state-adapters-ratchet.sh" 2>&1)"; rc=$?
check "an ambient GIT_DIR does not change the verdict" 1 "c.tsx.*did not hold" "$out" "$rc"

echo "test-state-adapters-ratchet: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
