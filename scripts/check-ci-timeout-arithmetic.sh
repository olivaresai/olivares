#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# That the `timeout-minutes` of a JOB be greater than the SUM of those of its steps.
#
# Why it exists, with the case that motivated it written by the workflow itself: the comment of
# `control-plane` says its job ceiling is «absolute backstop only» because when it fires
# «a JOB-level timeout cancels remaining steps, so the failure reporter never posts — SILENT RED»,
# and that the real guards are the STEP `timeout-minutes`. On 2026-08-22 that backstop was 75
# and its steps added up to 150: it was GUARANTEED to fire first. Measured result: ZERO successes in
# fourteen runs, nine pinned at 75.4 min, on one of the FOUR contexts that branch protection
# REQUIRES. The protection of `main` was unsatisfiable and nothing said so.
#
# It is not a heuristic: the steps of a job run in SERIES, so their sum is the worst case. A
# ceiling below that sum is not a backstop, it is the effective limit — and the one that does not report.
#
# ⛔ THE READING OF THE WORKFLOWS LIVES IN `scripts/ci-timeouts.py`, AND IT IS NOT A REFACTOR (2026-08-23).
# This script had `import yaml` as its only route and exited 2 as soon as PyYAML was missing. Measured today in
# a development container WITHOUT PyYAML, on pure `origin/main`: `rc=2`, and
# `task lint:ci-timeout-arithmetic` -> 201. The pre-push hook of that day ran the task in its fast
# lane, which ran for every branch, so it refused every push from a box without PyYAML, and there
# was no `pip` here in any form. That hook was rewritten on 2026-10-05 (8dfa44cb0) and no longer
# runs the task; see "Where it runs" below. It is the SAME defect that `taskfile-shape.py:14-27`
# diagnosed and closed on 2026-08-20, two days before this gate existed: the lesson was written
# down and not applied.
# And it was not seen because the gate IS NOT REPRODUCIBLE ACROSS BOXES: the same commit gives CLEAN where PyYAML
# is present and 2 where it is not — on 2026-08-23 the person merging published `CLEAN` while this box gave `rc=2`
# on the same tree.
#
# WHERE IT RUNS. On every development pull request, in the `ci-timeouts` job of
# `.github/workflows/main-suite.yml`, which installs PyYAML first; and in the integration harness
# through `ci/kept-checks.txt`, on a manual dispatch only. The pre-push hook does not run it. That
# hook and `pr-ci` are not a placement: the hook stopped calling the task in 8dfa44cb0, and
# `pr-ci` is skipped on development pull requests.
#
# Three answers: 0 clean · 1 finding · 2 COULD NOT LOOK.
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DIR="${OLIVARES_CI_WORKFLOWS_DIR:-$ROOT/.github/workflows}"
MARGIN="${OLIVARES_CI_TIMEOUT_MARGIN:-0}"

# ⛔ THE MARGIN IS VALIDATED BEFORE USING IT, and it is not defensive: without this it DISABLES the invariant.
# Codex `sol max` cross-check, 2026-08-23, measured on a job with ceiling 30 and two steps of 20:
# default                       -> rc=1, finding 30 against 40
# OLIVARES_CI_TIMEOUT_MARGIN=-20    -> rc=0, CLEAN
# The margin enters into `ceiling <= sum + margin`, so a NEGATIVE one relaxes the predicate until it
# certifies a defective tree — inherited from the environment or set by hand, it makes no difference. A margin
# exists to be STRICTER (demand slack above the sum), never less.
#
# And a non-integer value is not a finding either: `int()` blew up with a traceback and the shell
# returned 1, that is «there is a defect» when what there is is an invalid configuration. Both
# things are «could not look» and exit 2, which is what the contract of this script promises.
case "$MARGIN" in
  ''|*[!0-9]*)
    echo "check-ci-timeout-arithmetic: 2 COULD NOT CHECK — OLIVARES_CI_TIMEOUT_MARGIN=$MARGIN must be a nonnegative integer. A negative margin weakens the invariant and can approve an invalid tree; an unreadable value is invalid configuration, not a finding." >&2
    exit 2 ;;
esac
HELPER="$ROOT/scripts/ci-timeouts.py"

[ -d "$DIR" ] || { echo "check-ci-timeout-arithmetic: 2 COULD NOT CHECK — missing $DIR" >&2; exit 2; }
[ -f "$HELPER" ] || { echo "check-ci-timeout-arithmetic: 2 COULD NOT CHECK — missing $HELPER" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "check-ci-timeout-arithmetic: 2 COULD NOT CHECK — python3 is not installed" >&2; exit 2; }

# The helper never exits with anything but 0: it says what it knows, or says NOPUEDO on one line. Distinguishing
# «it printed nothing» from «it failed» matters, because they are 2 and 2 for different reasons and the message changes.
ROWS="$(python3 "$HELPER" "$DIR" 2>&1)" || {
  echo "check-ci-timeout-arithmetic: 2 COULD NOT CHECK — helper failed: $ROWS" >&2; exit 2; }

case "$ROWS" in
  NOPUEDO*)
    echo "check-ci-timeout-arithmetic: 2 COULD NOT CHECK — ${ROWS#NOPUEDO	}" >&2; exit 2 ;;
esac

[ -n "$ROWS" ] || { echo "check-ci-timeout-arithmetic: 2 COULD NOT CHECK — helper returned no jobs" >&2; exit 2; }

MARGIN="$MARGIN" ROWS="$ROWS" python3 - <<'PY'
import os, sys

margin = int(os.environ["MARGIN"])
findings, jobs_seen, jobs_total = [], 0, 0
for row in os.environ["ROWS"].split("\n"):
    if not row.strip():
        continue
    fields = row.split("\t")
    if fields[0] != "JOB" or len(fields) != 7:
        print("check-ci-timeout-arithmetic: 2 COULD NOT CHECK — unreadable helper row: %r"
              % row[:120], file=sys.stderr)
        raise SystemExit(2)
    file_name, name = fields[1], fields[2]
    try:
        ceiling, total, steps, guarded = (int(fields[3]), int(fields[4]),
                                         int(fields[5]), int(fields[6]))
    except ValueError:
        print("check-ci-timeout-arithmetic: 2 COULD NOT CHECK — row has nonnumeric fields: %r"
              % row[:120], file=sys.stderr)
        raise SystemExit(2)
    # A job with NO step guard at all does not enter this invariant: there is no sum to compare.
    # It is a REAL and named gap — the job ceiling is then the only one that can bite, and
    # it is the one that does not report — but it is ANOTHER invariant, with its own baseline, and mixing them here
    # would turn this gate red for thirteen jobs the day it lands.
    jobs_total += 1
    if not total:
        continue
    jobs_seen += 1
    if ceiling <= total + margin:
        findings.append((file_name, name, ceiling, total, steps - guarded))

if findings:
    print("check-ci-timeout-arithmetic: ⛔ %d job(s) have a timeout below the sum of their step timeouts." % len(findings))
    print("  This does not predict how long a job will run; it determines which timeout fires first")
    print("  if it runs slowly. Steps run sequentially, so their sum is the worst case.")
    print("  With a lower job limit, the job timeout always fires first. It cancels the remaining")
    print("  steps, including the failure reporter, so the reporter cannot publish a diagnostic.")
    print("  The failed run has no explanation, and GitHub labels it `cancelled`, the same status")
    print("  used for a run superseded by a newer one.")
    print("  ⇒ A job may never approach its limit and still have this defect: the problem is its")
    print("  failure behavior when a timeout eventually occurs.")
    for file_name, name, ceiling, total, unguarded in findings:
        print("    %-22s %-18s job limit %-4d sum of steps %-4d  (+%d step(s) without timeouts)"
              % (file_name, name, ceiling, total, unguarded))
    print("  Fix: raise the job limit above the sum, or lower the step limits.")
    raise SystemExit(1)

# ⛔ The count goes in the verdict, and with BOTH ITS NUMBERS. A «CLEAN» that does not say over how many
# subjects it ruled is the cheapest form of a blind gate: it exits 0, nobody looks at it and it certifies
# a tree it has not seen. Here the real blindness —the helper returning NO job at all— is
# already cut off by the shell before reaching this point; what remains is the distinction between «there were no subjects» and «the
# reading broke», and those two cases are written differently instead of being confused in a mute 0.
if jobs_seen == 0:
    print("check-ci-timeout-arithmetic: CLEAN — 0 of %d job(s) with timeouts have step timeouts, "
          "so this invariant does not apply here. This is not a verdict on those %d jobs: "
          "missing step timeouts are checked by a separate "
          "invariant." % (jobs_total, jobs_total))
    raise SystemExit(0)

print("check-ci-timeout-arithmetic: CLEAN — %d of %d job(s) with timeouts have step timeouts, "
      "all below their job limits." % (jobs_seen, jobs_total))
PY
