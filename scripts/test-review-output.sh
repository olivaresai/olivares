#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The capture harness starts each run with an empty output: the documentation captures, the review set
# and the directory REVIEW_CAPTURE_DIR names (relative to web/), where the wave A kit writes. A file left
# by an earlier run would otherwise sit beside the new pictures and stay listed in captures.txt. A
# REVIEW_CAPTURE_DIR outside web/playwright-report is refused, never removed. scripts/lib/review-output.sh
# holds the rule; this test pins it on a scratch tree and that docs-captures.sh applies it.
set -u -o pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
ok=0
fail=0
paso() { printf 'ok   %s\n' "$1"; ok=$((ok + 1)); }
malo() { printf 'FAIL %s\n' "$1"; fail=$((fail + 1)); }

if [ ! -f "$ROOT/scripts/lib/review-output.sh" ]; then
	malo "scripts/lib/review-output.sh does not exist"
	printf '\ntest-review-output: %d passed, %d failed\n' "$ok" "$fail"
	exit 1
fi

# A scratch repository root with the outputs of an earlier run in it.
tree() {
	rm -rf "$WORK/root"
	mkdir -p "$WORK/root/web/playwright-report/docs" "$WORK/root/web/playwright-report/review" \
		"$WORK/root/web/playwright-report/wave-a" "$WORK/root/web/keep"
	for d in docs review wave-a; do
		echo stale >"$WORK/root/web/playwright-report/$d/stale.png"
		echo "stale.png 0000" >"$WORK/root/web/playwright-report/$d/captures.txt"
	done
	echo mine >"$WORK/root/web/keep/notes.txt"
}
run() { # REVIEW_CAPTURE_DIR value; prints the rc
	(
		# shellcheck source=lib/review-output.sh
		. "$ROOT/scripts/lib/review-output.sh"
		REVIEW_CAPTURE_DIR="$1" clear_capture_outputs "$WORK/root"
	) >"$WORK/out.txt" 2>&1
	printf '%s' "$?"
}

tree
rc="$(run playwright-report/wave-a)"
if [ "$rc" = 0 ] && [ ! -e "$WORK/root/web/playwright-report/wave-a/stale.png" ] &&
	[ ! -e "$WORK/root/web/playwright-report/wave-a/captures.txt" ]; then
	paso "the directory REVIEW_CAPTURE_DIR names starts empty: no stale picture, no stale captures.txt"
else
	malo "a stale file survived in REVIEW_CAPTURE_DIR (rc $rc): $(ls "$WORK/root/web/playwright-report/wave-a" 2>&1)"
fi
if [ ! -e "$WORK/root/web/playwright-report/docs/stale.png" ] && [ ! -e "$WORK/root/web/playwright-report/review/stale.png" ]; then
	paso "the docs and review outputs start empty too"
else
	malo "a stale file survived in docs/ or review/"
fi

tree
rc="$(run "")"
if [ "$rc" = 0 ] && [ -e "$WORK/root/web/playwright-report/wave-a/stale.png" ] &&
	[ ! -e "$WORK/root/web/playwright-report/review/stale.png" ]; then
	paso "without REVIEW_CAPTURE_DIR only docs/ and review/ are emptied"
else
	malo "without REVIEW_CAPTURE_DIR the cleanup reached another directory (rc $rc)"
fi

for outside in ../keep .. playwright-report /tmp playwright-report/../keep; do
	tree
	rc="$(run "$outside")"
	if [ "$rc" != 0 ] && [ -e "$WORK/root/web/keep/notes.txt" ] &&
		[ -e "$WORK/root/web/playwright-report/docs/stale.png" ] && grep -q 'REVIEW_CAPTURE_DIR' "$WORK/out.txt"; then
		paso "REVIEW_CAPTURE_DIR=$outside is refused before anything is removed (rc $rc)"
	else
		malo "REVIEW_CAPTURE_DIR=$outside was not refused, or something was removed (rc $rc)"
	fi
done

# The harness asks for a valid directory before any engine starts, and empties the outputs before
# Playwright runs.
if python3 - "$ROOT/scripts/docs-captures.sh" <<'PY'; then
import sys
text = open(sys.argv[1], encoding="utf8").read()
checked = text.find('check_review_output "$ROOT" ||')
engine = text.find('"$BIN" serve')
cleared = text.find('clear_capture_outputs "$ROOT"')
playwright = text.find("pnpm exec playwright test")
sys.exit(0 if 0 <= checked < engine and 0 <= cleared < playwright else 1)
PY
	paso "docs-captures.sh checks REVIEW_CAPTURE_DIR before an engine starts and empties the outputs before Playwright"
else
	malo "docs-captures.sh does not apply the review output rule in that order"
fi

printf '\ntest-review-output: %d passed, %d failed\n' "$ok" "$fail"
[ "$fail" -eq 0 ] || exit 1
exit 0
