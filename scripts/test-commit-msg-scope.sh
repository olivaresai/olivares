#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md
#
# test-commit-msg-scope.sh — the SCOPE of the subject, and why this battery exists.
#
# ⛔ THE DEFECT IT CLOSES, measured and not hypothetical. The `commit-msg` hook has TWO judges: it uses
#    `commitlint` if it finds `node_modules/.bin/commitlint` (`:79`, `:83`) and otherwise falls back to a regex
#    fallback (`:120`). That binary is NOT in the source repository clone, so the same message passes or not
#    **depending on the directory you commit from**.
#
#    FOOTPRINT ON `main`, re-measured on 2026-08-30 over 4000 commits: of **123 distinct scopes, the strict
#    judge rejected 14**: `i18n` `a11y` `c05` `e2e` `e2e-visual` `cfg05` `s1008` `s1021`
#    `lote-docs2` `lote80c` and the four `lot(e) r26-NN` with a SPACE. The eight commits of 27-08
#    (`531c10ef3` … `8ff1dd3f3`) got in through the permissive judge.
#
# ⛔ WHY COMMITLINT IS RELAXED INSTEAD OF HARDENING THE FALLBACK, with the measurement in front. commitlint's `kebab-case`
#    **does not allow digits glued to letters**, so it rejects `i18n`, `a11y`, `c05`,
#    `e2e` and `cfg05`, which are GOOD, used names. Measured by running commitlint (not by reading it)
#    over the 123 real scopes:
#
#        scope-case: kebab-case ....  accepts 109 · rejects 14
#        scope-case: lower-case ....  accepts 123 · rejects  0
#
#    Aligning the other way around (hardening the fallback to `[a-z0-9]+(-[a-z0-9]+)*` without touching commitlint) does NOT
#    bring the two judges together: it leaves them disagreeing on those fourteen. That route was tried on 2026-08-30 and
#    the measurement above refuted it.
#
# ⛔ THE TWO JUDGES DO NOT AGREE EXACTLY, AND THAT IS STATED INSTEAD OF PRETENDED. `lower-case` accepts `_`,
#    `.` and SPACE; this fallback does not. They agree on the 123 scopes the repo uses except the four
#    with a space, where the fallback is STRICTER **on purpose**: they are typos and having them stopped
#    is better than letting them through. Exact agreement would require ONE judge, which is another decision.
#
set -uo pipefail

HOOK="${HOOK_SRC:-.githooks/commit-msg}"
[ -r "$HOOK" ] || { echo "test-commit-msg-scope: 2 COULD NOT LOOK — cannot read $HOOK" >&2; exit 2; }

WORK="$(mktemp -d "${TMPDIR:-/tmp}/commitmsg-scope.XXXXXX")" || {
  echo "test-commit-msg-scope: 2 COULD NOT LOOK — no temporary directory" >&2; exit 2; }
# shellcheck disable=SC2064
trap "rm -rf -- $(printf '%q' "$WORK")" EXIT

pass=0; fail=0
ok()  { pass=$((pass+1)); printf '  ok    %-52s %s\n' "$1" "${2:-}"; }
bad() { fail=$((fail+1)); printf '  FAIL  %-52s %s\n' "$1" "${2:-}"; }

# Runs ONLY the fallback: it is forced by taking commitlint out of view, because what this battery
# governs is the fallback. Whether the other judge exists or not is precisely the defect above.
run_fallback() { # run_fallback <message> -> rc
  local m="$1" f="$WORK/msg"
  printf '%s\n\nSigned-off-by: Test <test@example.invalid>\n' "$m" > "$f"
  ( cd "$WORK" && PATH="/usr/bin:/bin" bash "$OLDPWD/$HOOK" "$f" >/dev/null 2>&1 )
  printf '%s' "$?"
}

# ⛔ POSITIVE CONTROL, AND IT IS FIRST ON PURPOSE. Three times on 2026-08-28 I read the silence of a
#    tool that had NOT run as an «accept»: `npx --no-install` aborted for a missing
#    package, and `--config` outside the tree made commitlint crash without judging. If this line
#    does not go red, none of the ones below mean anything.
if [ "$(run_fallback 'noesuntipo(x): y')" != "0" ]; then
  ok "POSITIVE CONTROL: an invalid type is REJECTED" "(if this passed, the rest would prove nothing)"
else
  bad "POSITIVE CONTROL: an invalid type PASSED" "the guard is not evaluating: the rest proves nothing"
fi

# The ones the repo USES — the first two are real commits on `main` that the strict judge rejected.
for m in \
  'fix(a11y): the contrast-debt origin is the JSX element line' \
  'fix(e2e-visual): route the two egress-policy fixtures' \
  'chore(hooks): a scope of plain letters' \
  'feat(web-ui): a scope with one hyphen' \
  'test(license-worker): a scope with one hyphen' \
  'docs(session): the scope this repo uses for session records' \
  'chore(s-1026): digits after a hyphen' \
  'chore(s1026): digits glued to letters — passes by RULE, discouraged by CONVENTION'
do
  if [ "$(run_fallback "$m")" = "0" ]; then ok "accepts: ${m%%:*}"; else bad "REJECTS a scope used by the repo: ${m%%:*}"; fi
done

# The ones that are NOT: uppercase, and the three where the fallback is STRICTER than `lower-case`, on purpose.
for m in \
  'chore(aB): uppercase in the scope' \
  'chore(a_b): underscore' \
  'chore(a.b): a dot' \
  'chore(a b): a space'
do
  if [ "$(run_fallback "$m")" != "0" ]; then ok "rejects: ${m%%:*}"; else bad "ACCEPTS invalid input: ${m%%:*}"; fi
done

# A subject with no scope is still valid: the rule is about the scope, not about its presence.
if [ "$(run_fallback 'docs: a subject with no scope at all')" = "0" ]; then
  ok "a subject WITHOUT a scope still passes"
else
  bad "a subject without a scope was rejected" "the rule concerns the scope, not its presence"
fi

printf '\ntest-commit-msg-scope: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" = "0" ]
