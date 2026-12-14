#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# race-full-yield.sh — the step after checkout in race-full's setup job (owner decision 2026-11-12).
# race-full holds the self-hosted hosts for hours (a measured dispatch: 126 jobs, still open 4 h 47 min after it started),
# and in their shared concurrency queue every battery that arrives meanwhile waits behind it. So a race-full run yields when
#   - a battery is running or waiting: a development merge-gate or train integration run that is not completed;
#   - it is the nightly schedule and it started outside the quiet window, 23:00 to 05:00 UTC. GitHub starts this
#     repository's schedules 4.5 to 8 hours after their cron time (measured on five workflows, 2026-10 to 2026-11), so the
#     cron is set where that delay usually lands inside the window, and a start outside it races nothing;
#   - it cannot read the runs: no answer is not "no battery". A 404 is: the workflow is not in this repository (the
#     public tree has neither).
# A dispatch is for a release candidate: its release_candidate input must be the dispatched commit (full SHA).
# RACE_FULL_YIELD_SCOPE=job is the same check at the start of each race job: a battery that started
# after setup raced stops the rest of the sweep there, since the cancel ends the whole run, the race jobs already
# running included. That check is the battery's alone: the dispatched commit and the quiet window were read once, by
# setup, and a nightly that started inside the window keeps starting jobs after 05:00 UTC. What remains: a battery
# runs beside the race jobs that are running when it starts, until the next race job starts (three per matrix at a
# time) and yields.
# Yielding writes one line saying why and cancels this run, so the run ends "cancelled", never "success": the release
# evidence (require-green-run.sh, race-full-evidence.sh) reads a successful run as a green race sweep. If the cancel is
# refused, or the run is still alive RACE_FULL_CANCEL_WAIT seconds later, the step fails instead: red, never green.
# Env: GH_TOKEN, GITHUB_REPOSITORY, GITHUB_RUN_ID, GITHUB_EVENT_NAME, GITHUB_SHA, RELEASE_CANDIDATE (dispatch only),
#      RACE_FULL_YIELD_SCOPE (run, the default, in setup; job in a race job);
#      GITHUB_STEP_SUMMARY (optional); tests: GITHUB_API_URL, RACE_FULL_NOW (epoch seconds), RACE_FULL_CANCEL_WAIT.
# RACE_FULL_YIELD (input `yield` of a dispatch, default true; empty on the schedule): false skips every yield of a
# dispatch, in setup and in each race job, and says so in its first line. The owner uses it to run the sweep on purpose
# in a window of their choosing while batches keep CI busy; the schedule ignores it and keeps yielding.
# exit 0  go on · exit 1  yielded (cancel refused or not yet effective), a dispatch that names another commit,
#         or a RACE_FULL_YIELD that is neither true nor false
set +x
set -euo pipefail
api=${GITHUB_API_URL:-https://api.github.com}
repo=${GITHUB_REPOSITORY:?} run=${GITHUB_RUN_ID:?} event=${GITHUB_EVENT_NAME:?} sha=${GITHUB_SHA:?}
[[ ${GH_TOKEN:-} =~ ^[A-Za-z0-9_.-]+$ ]] || { echo 'race-full: no GitHub token for the battery check' >&2; exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
say() {
  echo "race-full: $*"
  [[ -z ${GITHUB_STEP_SUMMARY:-} ]] || echo "race-full: $*" >> "$GITHUB_STEP_SUMMARY"
}
call() {   # <method> <path>: the body in $tmp/body, the HTTP status on stdout (000 when there was no answer)
  # The header is read from stdin; the token never appears in curl's argv or logs.
  printf 'header = "Authorization: Bearer %s"\n' "$GH_TOKEN" |
    curl --config - --silent --show-error --connect-timeout 10 --max-time 60 -X "$1" -o "$tmp/body" -w '%{http_code}' \
      --header 'Accept: application/vnd.github+json' --url "$api/repos/$repo/$2" 2>/dev/null || echo 000
}
yield() {
  local code
  say "YIELDS, racing nothing: $1. The nightly schedule runs again tomorrow; a release candidate is dispatched again once the battery has finished."
  echo "::notice title=race-full yields::$1"
  code=$(call POST "actions/runs/$run/cancel")
  if [[ $code != 202 ]]; then
    echo "race-full: the cancel of run $run was refused (HTTP $code); failing this step so the run cannot read as green" >&2
    exit 1
  fi
  # GitHub stops this job when the cancel takes effect; until then nothing after this step may start.
  sleep "${RACE_FULL_CANCEL_WAIT:-300}"
  echo "race-full: run $run was still running ${RACE_FULL_CANCEL_WAIT:-300} s after its cancel; failing this step" >&2
  exit 1
}
scope=${RACE_FULL_YIELD_SCOPE:-run}
[[ $scope == run || $scope == job ]] || { echo "race-full: RACE_FULL_YIELD_SCOPE is '$scope', not run or job" >&2; exit 1; }
if [[ $scope == run && $event == workflow_dispatch && ${RELEASE_CANDIDATE:-} != "$sha" ]]; then
  echo "race-full: release_candidate '${RELEASE_CANDIDATE:-}' is not the dispatched commit $sha: dispatch race-full on the release candidate and name its full SHA" >&2
  exit 1
fi
case ${RACE_FULL_YIELD:-} in
  '' | true) ;;
  false)
    if [[ $event == workflow_dispatch ]]; then
      say "not yielding: dispatched with yield=false; racing $sha beside any battery that runs or waits"
      exit 0
    fi
    ;;
  *) echo "race-full: RACE_FULL_YIELD is '$RACE_FULL_YIELD', not true or false" >&2; exit 1 ;;
esac
if [[ $scope == run && $event == schedule ]]; then
  hour=$(date -u -d "@${RACE_FULL_NOW:-$(date +%s)}" +%H)
  hour=$((10#$hour))
  (( hour >= 23 || hour < 5 )) || yield "the nightly started at $(printf '%02d' "$hour"):xx UTC, outside the quiet window 23:00-05:00 UTC"
fi
# Only runs that are not completed, asked by status so the lists are short, and every page of each: a battery on a later
# page is still a battery (review of: the first 50 runs of all statuses could miss one).
# Battery workflows come from RACE_FULL_BATTERY_WORKFLOWS (when supplied) or the withheld private CI config.
# In a public export neither is set, so there are no private battery workflows to yield to.
battery_workflows=()
if [[ -n ${RACE_FULL_BATTERY_WORKFLOWS:-} ]]; then
  read -r -a battery_workflows <<<"$RACE_FULL_BATTERY_WORKFLOWS"
else
  # export-closure: absent-by-design .github/ci/ci-evidence-private.json — development-only CI battery config; the export withholds it and the read below is guarded by file existence
  _private_ci_cfg="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)/.github/ci/ci-evidence-private.json"
  if [[ -r $_private_ci_cfg ]]; then
    mapfile -t battery_workflows < <(jq -r '.race_battery_sources[]?[0] // empty' "$_private_ci_cfg")
  fi
fi
for workflow in "${battery_workflows[@]}"; do
  for status in in_progress queued waiting pending requested; do
    page=1
    while :; do
      code=$(call GET "actions/workflows/$workflow/runs?status=$status&per_page=100&page=$page")
      case $code in
        200) ;;
        404) continue 3 ;;
        *) yield "it could not read the $workflow runs (HTTP $code), and no answer is not no battery" ;;
      esac
      n=$(jq -r '.workflow_runs | length' "$tmp/body" 2>/dev/null) || n=unreadable
      [[ $n =~ ^[0-9]+$ ]] || yield "it could not parse the $workflow runs"
      hit=$(jq -r '[.workflow_runs[] | select(.status != "completed")
        | "run \(.id) (\(.status))"] | .[0] // empty' "$tmp/body") || yield "it could not parse the $workflow runs"
      [[ -z $hit ]] || yield "a battery is running or waiting: $workflow $hit"
      (( n == 100 )) || break
      (( ++page <= 50 )) || yield "the $workflow $status runs did not end within 50 pages, and an unread page is not no battery"
    done
  done
done
say "no battery running or waiting; racing $sha"
