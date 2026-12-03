#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-branch-protection.sh — branch protection is APPLIED and nobody checked that it was still in place.
#
# CENSUS-SUBJECT: external
#   Its subject is the LIVE CONFIGURATION of the repository on GitHub, not the tree. Passing on an empty
#   repo would be correct; what it can NOT do is pass without having read it.
#
# WHY THIS EXISTS, 2026-08-19. `scripts/apply-branch-protection.sh` has APPLIED the protection for a
# while; nothing checked that it is still applied. A configuration that is only written is
# a configuration that nobody knows whether someone undid — and one click in the UI undoes it, leaving no
# trace in the tree or in the history.
#
# The push came from outside: that day the person integrating measured that the `Deploy-protection audit` of the WEB
# REPO had gone 17 days without passing —49 failures, 0 successes— because the credential is missing, and its workflow
# **refuses to go green instead of faking it**. Here it was not even attempted.
#
# ⭐ THE ORACLE COMES FROM THE SCRIPT THAT APPLIES, NOT FROM A COPY. The required contexts are read from
# `apply-branch-protection.sh` (profile `hub`), so when someone changes the list there, this
# check changes with it. Copying them here would have created the second figure that rots.
#
# ⚠ AND IT DOES NOT CHECK `enforce_admins` NOR THE NUMBER OF REVIEWS, on purpose and with the reason from the
# script itself in front: in the development repository `approvals` is **0** because every contributor pushes with the
# SAME identity and GitHub forbids approving your own PR (measured in #458 on 2026-08-01), so
# requiring ≥1 would block ALL merges. A gate that asked for the opposite would be asking for the repo to
# get stuck, which is the most expensive way to be right.
#
# THE THREE ANSWERS
#   CLEAN (0)              the live protection matches what is declared
#   BROKEN (1)             a context is missing, `strict` is off, or force-pushes/deletions are allowed
#   COULD_NOT_LOOK (2)     no `gh`/`jq`, no permission to read the protection, or the declaration cannot be read

set -uo pipefail
cd "$(dirname "$0")/.."

APPLY_SCRIPT="${OLIVARES_PROTECTION_SOURCE:-scripts/apply-branch-protection.sh}"
BRANCH="${OLIVARES_PROTECTED_BRANCH:-main}"

cannot_check() {
  echo "check-branch-protection: COULD NOT CHECK — $1" >&2
  echo "  An unreadable configuration cannot be reported as valid." >&2
  exit 2
}

command -v gh >/dev/null 2>&1 || cannot_check "no 'gh' in PATH"
command -v jq >/dev/null 2>&1 || cannot_check "no 'jq' in PATH"
[ -r "$APPLY_SCRIPT" ] || cannot_check "cannot read $APPLY_SCRIPT, which declares the required check contexts"

# ⛔ IT IS ANCHORED TO THE `hub)` BLOCK, not to the first `CONTEXTS=` in the file. The first is that of the
# PUBLIC profile and its value is a VARIABLE (`$DEFAULT_PUBLIC_CONTEXTS`), so a `head -1` reads the
# wrong profile. This gate's own fail-closed behavior caught it on its first run: it said «I could not
# read the contexts» instead of comparing against the list of another profile, which is exactly
# the difference between not looking and looking wrongly.
declared="$(awk '/^  hub\)/{d=1} d && /CONTEXTS="\$\{CONTEXTS:-/{print; exit}' "$APPLY_SCRIPT" \
  | sed -E 's/.*:-//; s/\}".*$//')"
case "$declared" in
  ''|*[!a-zA-Z0-9,_-]*) cannot_check "cannot read the check contexts declared in $APPLY_SCRIPT" ;;
esac

if [ -n "${OLIVARES_PROTECTION_JSON:-}" ]; then
  # TEST path: the battery injects the API response so that it can be hermetic.
  [ -r "$OLIVARES_PROTECTION_JSON" ] || cannot_check "cannot read $OLIVARES_PROTECTION_JSON"
  live="$(cat "$OLIVARES_PROTECTION_JSON")"
  REPO="(injected file)"
else
  REPO="${OLIVARES_PROTECTED_REPO:-$(gh repo view --json nameWithOwner -q .nameWithOwner 2>/dev/null || true)}"
  [ -n "$REPO" ] || cannot_check "cannot resolve the repository (is this a clone with a remote?)"
  live="$(gh api "repos/$REPO/branches/$BRANCH/protection" 2>/dev/null)" \
    || cannot_check "the API cannot read protection for $REPO@$BRANCH (does the token have admin permission?)"
fi
[ -n "$live" ] || cannot_check "the protection response was EMPTY for $REPO@$BRANCH"
printf '%s' "$live" | jq -e . >/dev/null 2>&1 || cannot_check "the protection response is not JSON"

# ⛔ NO `// "absent"` HERE, and it cost me a BROKEN on the CORRECT configuration: in jq the
# `//` operator returns the alternative when the left side is null **OR FALSE**. Since the three
# fields that matter are booleans that are `false` when things are right, `false // "absent"` gave
# "absent" and the gate accused a flawless protection of being broken. A guardian that shouts at what is
# correct is switched off within a week. null is distinguished from false with an `if . == null`.
failures=""
add() { failures="${failures}
  ✖ $1"; }

strict="$(printf '%s' "$live" | jq -r '.required_status_checks.strict | if . == null then "missing" else tostring end')"
[ "$strict" = "true" ] || add "required_status_checks.strict = $strict (without strict mode, merges use an unverified base)"

force="$(printf '%s' "$live" | jq -r '.allow_force_pushes.enabled | if . == null then "missing" else tostring end')"
[ "$force" = "false" ] || add "allow_force_pushes = $force (must be false)"

deletes="$(printf '%s' "$live" | jq -r '.allow_deletions.enabled | if . == null then "missing" else tostring end')"
[ "$deletes" = "false" ] || add "allow_deletions = $deletes (must be false)"

missing_inputs=""
while IFS= read -r c; do
  [ -n "$c" ] || continue
  printf '%s' "$live" | jq -e --arg c "$c" '.required_status_checks.contexts // [] | index($c)' >/dev/null 2>&1 \
    || missing_inputs="${missing_inputs} $c"
done <<EOF
$(printf '%s' "$declared" | tr ',' '\n')
EOF
[ -z "$missing_inputs" ] || add "missing required check contexts:${missing_inputs} (declared in $APPLY_SCRIPT)"

if [ -n "$failures" ]; then
  echo "check-branch-protection: FAIL — live protection for $REPO@$BRANCH differs from the declaration:$failures" >&2
  echo "  Compared with $APPLY_SCRIPT (declared check contexts: $declared)." >&2
  exit 1
fi

echo "check-branch-protection: OK — $REPO@$BRANCH uses strict mode, disallows force pushes and deletions, and has"
echo "                          all declared check contexts ($declared)."
