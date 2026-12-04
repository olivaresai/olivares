#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# check-commit-attribution.sh <base> <head> — the commit messages of base..head (a pull request's own commits, its merge
# commits included) carry no Co-Authored-By trailer, no «Generated with» line and no robot emoji. AGENTS.md says «No
# Co-Authored-By or generated-with trailers»; an agent account's default attribution kept adding them, and the one gate that
# refused them (check-commit-trailers.sh in pr-ci) is skipped on the development repository. pr-check runs it on every pull
# request push, a merge train's batch included, so what a lander lands is judged as each member's pull request is.
# Merge commits are judged on their own message like every other commit: a «Merge origin/main» written with an agent's
# default attribution carried Co-Authored-By to main. The commits a merge brings are in range only when they are newer than
# the base. Exit 0 clean, 1 refused (the commit and the marker named), 2 could not look.
#
# THE CUT-OFF. Only commits whose COMMITTER date is on or after 2026-11-16T00:00:00Z are judged (CUTOFF below): the agent
# accounts stopped adding the trailer at 23:08Z on 2026-11-15, and a batch carries every car's commits, so judging the older
# ones would turn the next batch red for history that is not rewritten (an accepted pull request is not reworded for it).
# THE RANGE. <base> is the BASE BRANCH (origin/main, or the stacked branch), not the event's base sha: the range is the merge
# base of the two to the head, so a pull request branch that merged main in is not judged on main's commits.
set -euo pipefail
export LC_ALL=C
CUTOFF=1794787200   # 2026-11-16T00:00:00Z
[ "$#" = 2 ] || { echo "usage: check-commit-attribution.sh <base> <head>" >&2; exit 2; }
base=$1 head=$2
git rev-parse --verify --quiet "${base}^{commit}" >/dev/null || { echo "check-commit-attribution: cannot read base $base" >&2; exit 2; }
git rev-parse --verify --quiet "${head}^{commit}" >/dev/null || { echo "check-commit-attribution: cannot read head $head" >&2; exit 2; }
mb="$(git merge-base "$base" "$head")" \
  || { echo "check-commit-attribution: cannot find a merge base of $base and $head" >&2; exit 2; }
commits="$(git --no-replace-objects -c core.useReplaceRefs=false rev-list "$mb..$head")" \
  || { echo "check-commit-attribution: cannot list $mb..$head" >&2; exit 2; }
robot="$(printf '\xf0\x9f\xa4\x96')"
refused=0
refuse() { echo "check-commit-attribution: commit $(git rev-parse --short "$1") carries $2; remove it from the message (AGENTS.md: no Co-Authored-By or generated-with trailers)" >&2; refused=1; }
for c in $commits; do
  # The commit object alone: its committer date and its message. pr-check runs this in a history-only checkout
  # (filter tree:0) that holds no credentials, and `git show -s` of a merge commit still reads its parents' trees for the
  # combined diff it suppresses: there that is a lazy fetch, which fails («could not fetch … from promisor remote»).
  raw="$(git --no-replace-objects -c core.useReplaceRefs=false cat-file commit "$c")" \
    || { echo "check-commit-attribution: cannot read commit $c" >&2; exit 2; }
  when="$(sed -n 's/^committer .* \([0-9][0-9]*\) [-+][0-9][0-9][0-9][0-9]$/\1/p' <<<"${raw%%$'\n\n'*}")"
  [ -n "$when" ] || { echo "check-commit-attribution: commit $c names no committer date" >&2; exit 2; }
  [ "$when" -ge "$CUTOFF" ] || continue
  case "$raw" in *$'\n\n'*) msg="${raw#*$'\n\n'}" ;; *) msg="" ;; esac
  if grep -Eiq '^[[:space:]]*co-authored-by[[:space:]]*:' <<<"$msg"; then refuse "$c" "a Co-Authored-By trailer"; fi
  if grep -Eiq '(^|[^[:alnum:]])generated with([^[:alnum:]]|$)[[:space:]]*(\[|claude|codex|chatgpt|gpt|an? |ai|copilot|gemini|cursor)' <<<"$msg"; then refuse "$c" "a «Generated with» line"; fi
  if grep -Fq "$robot" <<<"$msg"; then refuse "$c" "the robot emoji"; fi
done
exit "$refused"
