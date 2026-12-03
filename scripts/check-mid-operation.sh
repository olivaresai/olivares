#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-mid-operation.sh — publishing from a half-finished operation publishes a PARTIAL tree.
#
# CENSUS-SUBJECT: repo
#   Its subject is THIS working tree. A clean repo passes; that is the correct answer.
#
# WHY IT EXISTS, measured on 2026-08-19 on this very session and not deduced.
#
# A PR was integrated with `git merge --no-ff`, its only conflict resolved and committed, and
# before publishing it ran `git rebase origin/main` as in every publication. **`git rebase`
# FLATTENS the merge commit** and replays the loose commits it brought. Three went in; the fourth
# hit the SAME line again, and the rebase stopped leaving HEAD detached in the intermediate
# intermedio.
#
# ⛔ AND THERE IS THE EDGE: the publication chain went on. It ran `lint:format-ratchet`,
# `lint:prose` and `lint:inbox` — all THREE passed, because the partial tree was internally
# consistent — and `git push HEAD:main` published that partial. The «gates OK» message was TRUE. It was
# true about a tree that was not the one the publisher believed they were publishing.
#
# `main` stayed consistent by luck, not by design: the missing commit was the one that resolved the
# conflict, so the previous version remained, which was also whole. Had the split
# fallen the other way around —half of a change in two files— `main` would have been left broken for the five
# lanes, published by a chain that said it was green.
#
# NO content gate can catch this, and that is why it is a separate gate: they all look at the tree, and
# the partial tree is well formed. What has to be looked at is the STATE OF THE OPERATION, which lives
# in `.git` and not in any versioned file.
#
# ⚠ IT DOES NOT DUPLICATE `lint:conflict-markers`, and the difference is exactly the case that cost the push:
# that one reads the CONTENT of the tracked files looking for `<<<<<<<`. A stopped rebase whose
# conflict HAS already been resolved and added to the index has not a single marker — and is still
# half-finished. This one reads the STATE OF THE OPERATION. Both are needed and neither covers the other.
#
# THREE ANSWERS, like all of ours: clean (0), half-finished (1), could not look (2).
set -euo pipefail

if ! command -v git >/dev/null 2>&1; then
	echo "check-mid-operation: NO_HE_PODIDO_MIRAR — git is not in PATH" >&2
	exit 2
fi
if ! git rev-parse --git-dir >/dev/null 2>&1; then
	echo "check-mid-operation: NO_HE_PODIDO_MIRAR — outside a Git repository" >&2
	exit 2
fi

# `--git-path` resolves CORRECTLY from a linked worktree, where the rebase state lives in
# .git/worktrees/<name>/ and NOT in the .git of the main clone. Building the path by hand with
# "$(git rev-parse --git-dir)/rebase-merge" also works today, but --git-path is the one git
# documents for this and does not depend on how the worktree is mounted.
findings=0
report() {
	echo "check-mid-operation: ⛔ $1"
	findings=$((findings + 1))
}

for op_state in rebase-merge rebase-apply; do
	op_path="$(git rev-parse --git-path "$op_state")"
	if [ -d "$op_path" ]; then
		report "INCOMPLETE REBASE ($op_state). Finish it with 'git rebase --continue' or cancel it with 'git rebase --abort' BEFORE publishing."
	fi
done
for op_state in MERGE_HEAD CHERRY_PICK_HEAD REVERT_HEAD BISECT_LOG; do
	op_path="$(git rev-parse --git-path "$op_state")"
	if [ -e "$op_path" ]; then
		report "INCOMPLETE OPERATION ($op_state). Finish or cancel it BEFORE publishing."
	fi
done

# An unresolved conflict can exist without any of the files above (for example after
# a `git checkout -m`), so the index is also looked at: a stage other than 0 IS the conflict.
if conflicts="$(git diff --name-only --diff-filter=U 2>/dev/null)" && [ -n "$conflicts" ]; then
	n="$(printf '%s\n' "$conflicts" | wc -l | tr -d ' ')"
	report "$n file(s) with UNRESOLVED CONFLICTS in the index:"
	printf '%s\n' "$conflicts" | sed 's/^/    /'
fi

if [ "$findings" -gt 0 ]; then
	echo "check-mid-operation: $findings finding(s). A partially updated tree can be internally consistent:"
	echo "                     content checks pass and publish an incomplete tree. Measured on 2026-08-19."
	exit 1
fi
echo "check-mid-operation: OK — no incomplete Git operations"
exit 0
