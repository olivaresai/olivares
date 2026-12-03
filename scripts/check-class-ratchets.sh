#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-class-ratchets.sh - the tone-box and the text-px baselines of the console only fall.
#
# web/src/lint/tone-box-baseline.json counts, per file, the hand-made tone boxes (a string literal with
# bg-*-soft and border-*-line) where Notice or Badge exists; web/src/lint/text-px-baseline.json counts the
# text-[Npx] sizes outside the type scale. web/src/lint/class-ratchets.test.ts holds both exact against the
# tree, which alone lets a pull request raise a number in the diff that adds the site. Each is compared with
# the base here by scripts/check-primitive-restyle-ratchet.sh, the comparison the restyle baseline already
# uses (origin/main, which a pull request's merge commit points at HEAD^1): a count that rose and a file
# that is new fail, whatever the new baseline says.
#
#   scripts/check-class-ratchets.sh
#
# Exit 0: neither baseline rose; 1: one did; 2: could not look at one (never a pass). Both are always
# compared, so a run says everything that is wrong at once.
set -uo pipefail

HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)"
RATCHET="$HERE/check-primitive-restyle-ratchet.sh"

rc=0
run() {
	bash "$RATCHET" "$@"
	local got=$?
	if [ "$got" -gt "$rc" ]; then rc="$got"; fi
}

run web/src/lint/tone-box-baseline.json tone-box-ratchet \
	"use Notice or Badge, not a hand-made tone box; do not raise a number."
run web/src/lint/text-px-baseline.json text-px-ratchet \
	"use a size of the type scale, not text-[Npx]; do not raise a number."
exit "$rc"
