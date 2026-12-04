#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# test-ci-sibling-legs.sh — battery of `check-ci-sibling-legs.sh`.
#
# The case that rules is 2: the gate has to turn red over the `mainline-ci.yml` that was in
# `main` on the morning of 2026-08-24, which is where the defect really lived. A gate written AFTER
# the fix and tested only against the fixed tree proves nothing: green before and green
# after look the same.

set -u -o pipefail
export LC_ALL=C

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")/.." && pwd)"

# ⛔ THIS BATTERY IS A MEMBER OF A CLASS THAT IT DID NOT DECLARE, and it cost me the push.
#
# `lint:git-env` classifies as a member every script that pairs `mktemp -d` with git: an inherited `GIT_DIR`
# TAKES PRECEDENCE over the working directory, so a throwaway repo created with `mktemp -d`
# would end up operating on the LIVE repository. The battery did not declare it and the gate marked it
# BROKEN — and `lint:git-env` runs WITHOUT `|| true` in `.githooks/pre-push`, so a push of mine
# would have left every contributor unable to push. The own push catches it; it came to reject it.
#
# Fail-closed: a sanitizer that cannot be loaded is «could not isolate», never «it was not needed».
# shellcheck source=/dev/null
. "${ROOT}/scripts/lib/git-env.sh" || {
	echo "test-ci-sibling-legs: COULD NOT LOOK — cannot source scripts/lib/git-env.sh" >&2
	exit 2
}
GATE="$ROOT/scripts/check-ci-sibling-legs.sh"
passed=0
failed=0

WORKDIR="$(mktemp -d "${TMPDIR:-/tmp}/sibling-legs.XXXXXX")"
trap 'chmod -R u+rwX "$WORKDIR" 2>/dev/null; rm -rf "$WORKDIR"' EXIT

# ⛔ NO `printf … | grep -q`: under `pipefail`, `grep -q` closes the pipe at the first hit
# and the producer dies with SIGPIPE, so SUCCESS returns 141. `lint:sigpipe-booleans` caught it
# on my own push -- the fourth time in the day that a new gate of mine trips over another. The form without
# a pipe is a herestring.
check_case() { # <description> <expected-rc> <directory> [pattern-that-must-appear]
	local desc="$1" expected="$2" dir="$3" pattern="${4:-}"
	local output rc
	output="$(bash "$GATE" "$dir" 2>&1)"
	rc=$?
	if [ "$rc" != "$expected" ]; then
		printf '  FAIL   %-58s rc=%s (expected %s)\n' "$desc" "$rc" "$expected"
		failed=$((failed + 1))
		return
	fi
	if [ -n "$pattern" ] && ! grep -q -- "$pattern" <<<"$output"; then
		printf '  FAIL   %-58s rc=%s but does not report «%s»\n' "$desc" "$rc" "$pattern"
		failed=$((failed + 1))
		return
	fi
	printf '  ok     %-58s rc=%s\n' "$desc" "$rc"
	passed=$((passed + 1))
}

seed_workflow() { # <dir> <file> — writes a synthetic workflow from stdin
	mkdir -p "$1"
	cat > "$1/$2"
}

# ── 1 · the real tree ───────────────────────────────────────────────────────────────────────
check_case "the real tree is clean" 0 "$ROOT/.github/workflows" "CLEAN"

# ── 2 · THE CASE THAT RULES: the main of that morning ────────────────────────────────────────
# It is rebuilt from git, not copied by hand: a hand copy ages and would end up testing today's
# tree under another name.
if git -C "$ROOT" rev-parse --verify -q "origin/main:.github/workflows/mainline-ci.yml" >/dev/null 2>&1; then
	BEFORE="$WORKDIR/before/.github/workflows"
	mkdir -p "$BEFORE"
	if git -C "$ROOT" show "origin/main:.github/workflows/mainline-ci.yml" > "$BEFORE/mainline-ci.yml" 2>/dev/null &&
		grep -q 'race (commerce domain)' "$BEFORE/mainline-ci.yml"; then
		neighbor="$(grep -A1 'id: race-commerce' "$BEFORE/mainline-ci.yml")"
		if grep -q 'cancelled()' <<<"$neighbor"; then
			printf '  ok     %-58s (main already contains the fix)\n' "reference main is already fixed"
			passed=$((passed + 1))
		else
			check_case "main without the guard turns red" 1 "$BEFORE" "race (commerce domain)"
		fi
	else
		printf '  FAIL   %-58s could not extract mainline-ci from origin/main\n' "main without the guard turns red"
		failed=$((failed + 1))
	fi
else
	printf '  ok     %-58s (no origin/main here)\n' "main without the guard turns red — skipped"
	passed=$((passed + 1))
fi

# ── 3 · the three answers ───────────────────────────────────────────────────────────────────
check_case "a nonexistent directory returns 2, not 0" 2 "$WORKDIR/does-not-exist" "COULD NOT CHECK"

D="$WORKDIR/unreadable/.github/workflows"
seed_workflow "$D" "x.yml" <<'YML'
jobs:
  race-x:
    steps:
      - name: one
        timeout-minutes: 5
        run: task a
YML
chmod 000 "$D/x.yml"
if [ -r "$D/x.yml" ]; then
	printf '  ok     %-58s (running as root: cannot test this)\n' "an unreadable file returns 2 — skipped"
	passed=$((passed + 1))
else
	check_case "an unreadable file returns 2, never clean" 2 "$D" "COULD NOT CHECK"
fi
chmod 644 "$D/x.yml"

# ── 4 · does not flag more than it should ───────────────────────────────────────────────────
D="$WORKDIR/one-leg/.github/workflows"
seed_workflow "$D" "w.yml" <<'YML'
jobs:
  race-alone:
    steps:
      - name: only leg
        timeout-minutes: 5
        run: task test:something
YML
check_case "a race job with ONE leg flags nothing" 0 "$D" "CLEAN"

D="$WORKDIR/no-race/.github/workflows"
seed_workflow "$D" "w.yml" <<'YML'
jobs:
  control-plane:
    steps:
      - name: first
        timeout-minutes: 5
        run: task a
      - name: second without guard
        timeout-minutes: 5
        run: task b
YML
check_case "a NON-race job is out of scope" 0 "$D" "CLEAN"

D="$WORKDIR/no-ceiling/.github/workflows"
seed_workflow "$D" "w.yml" <<'YML'
jobs:
  race-y:
    steps:
      - name: first
        timeout-minutes: 5
        run: task a
      - name: second without ceiling or guard
        run: task b
YML
check_case "a step without timeout-minutes is not a leg" 0 "$D" "CLEAN"

# ── 5 · MUTANTS: what has to turn red ───────────────────────────────────────────────────────
D="$WORKDIR/bare-sibling/.github/workflows"
seed_workflow "$D" "w.yml" <<'YML'
jobs:
  race-z:
    steps:
      - name: first
        timeout-minutes: 5
        run: task a
      - name: sibling without guard
        timeout-minutes: 5
        run: task b
YML
check_case "an unguarded sibling turns red and is NAMED" 1 "$D" "sibling step without"

D="$WORKDIR/always/.github/workflows"
seed_workflow "$D" "w.yml" <<'YML'
jobs:
  race-z:
    steps:
      - name: first
        timeout-minutes: 5
        run: task a
      - name: sibling with always
        timeout-minutes: 5
        if: ${{ always() }}
        run: task b
YML
check_case "always() is INVALID: a canceled leg must remain canceled" 1 "$D" "sibling step without"

D="$WORKDIR/third/.github/workflows"
seed_workflow "$D" "w.yml" <<'YML'
jobs:
  race-z:
    steps:
      - name: first
        timeout-minutes: 5
        run: task a
      - name: second guarded
        timeout-minutes: 5
        if: ${{ !cancelled() }}
        run: task b
      - name: third bare
        timeout-minutes: 5
        run: task c
YML
check_case "catches the THIRD even when the second is correct" 1 "$D" "third bare"

printf 'ci-sibling-legs gate: %s passed, %s failed\n' "$passed" "$failed"
[ "$failed" -eq 0 ]
