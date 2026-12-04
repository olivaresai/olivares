#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-race-full-yield.sh — scripts/race-full-yield.sh against a fake GitHub API (a curl on PATH that serves canned run lists
# and records the cancel): race-full goes on only at night with no battery running or waiting, yields (cancels itself) to
# a battery, on any page of the unfinished runs, or outside the window or when it cannot look, never reads as green when
# the cancel is refused, treats a missing workflow (the public tree) as no battery, and refuses a dispatch that names
# another commit. No network.
# exit 0  every case holds · exit 1  a case failed · exit 2  could not look
set -euo pipefail
LC_ALL=C; export LC_ALL
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
script=$root/scripts/race-full-yield.sh
[[ -f $script ]] || { echo "test-race-full-yield: could not look: $script is missing" >&2; exit 1; }
command -v jq >/dev/null || { echo 'test-race-full-yield: could not look: no jq' >&2; exit 2; }
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/bin" "$work/api"
cat > "$work/bin/curl" <<'EOF'
#!/usr/bin/env bash
# fake curl: -X METHOD, -o FILE, --url URL; answers from $FAKE_API/<workflow>.{code,json} and $FAKE_API/cancel.code.
# Like the API, a list answers only the runs of its ?status= and the ?page= slice of ?per_page= (default 30) of them.
method=GET out=/dev/null url=
while (($#)); do case $1 in -X) method=$2; shift ;; -o) out=$2; shift ;; --url) url=$2; shift ;; esac; shift; done
cat > /dev/null
if [[ $method == POST && $url == */cancel ]]; then echo "cancel $url" >> "$FAKE_API/calls"; cat "$FAKE_API/cancel.code" 2>/dev/null || printf 202; exit 0; fi
wf=${url##*/workflows/}; wf=${wf%%/*}
q() { local v; v=$(grep -o "[?&]$1=[^&]*" <<<"$url" | head -1); printf '%s' "${v#*=}"; }
status=$(q status) per=$(q per_page) page=$(q page)
echo "get $wf status=$status page=${page:-1}" >> "$FAKE_API/calls"
[[ -f $FAKE_API/$wf.json ]] && jq --arg s "$status" --argjson per "${per:-30}" --argjson page "${page:-1}" \
  '{workflow_runs: ([.workflow_runs[] | select($s == "" or .status == $s)] | .[($page - 1) * $per : $page * $per])}' \
  "$FAKE_API/$wf.json" > "$out"
cat "$FAKE_API/$wf.code" 2>/dev/null || printf 200
EOF
chmod +x "$work/bin/curl"
sha=0123456789abcdef0123456789abcdef01234567
night=$(date -u -d '2026-11-13T02:10:00Z' +%s) day=$(date -u -d '2026-11-13T14:40:00Z' +%s)
runs() { printf '{"workflow_runs":[%s]}' "$1"; }
done_run='{"id":1,"status":"completed","event":"push","head_branch":"main"}'
pass=0 fail=0
case_() {   # <label> <want rc> <want cancel yes|no> <event> <now> [RELEASE_CANDIDATE]
  local label=$1 want_rc=$2 want_cancel=$3 rc=0 cancelled=no
  rm -f "$work/api/calls"
  PATH="$work/bin:$PATH" FAKE_API=$work/api GH_TOKEN=test-token GITHUB_REPOSITORY=owner/repo GITHUB_RUN_ID=99 \
    GITHUB_EVENT_NAME=$4 GITHUB_SHA=$sha RACE_FULL_NOW=$5 RELEASE_CANDIDATE=${6:-} RACE_FULL_CANCEL_WAIT=0 \
    RACE_FULL_YIELD_SCOPE=${SCOPE:-} RACE_FULL_YIELD=${YIELD:-} \
    GITHUB_API_URL=https://api.test bash "$script" > "$work/out" 2>&1 || rc=$?
  grep -q '^cancel ' "$work/api/calls" 2>/dev/null && cancelled=yes
  if [[ $rc == "$want_rc" && $cancelled == "$want_cancel" ]]; then pass=$((pass + 1)); echo "ok - $label"
  else fail=$((fail + 1)); echo "not ok - $label: rc=$rc (want $want_rc), cancel=$cancelled (want $want_cancel): $(tr '\n' ' ' < "$work/out")"; fi
}
line_() {   # <label> <text the last case printed>
  if grep -qF -- "$2" "$work/out"; then pass=$((pass + 1)); echo "ok - $1"
  else fail=$((fail + 1)); echo "not ok - $1: no '$2' in: $(tr '\n' ' ' < "$work/out")"; fi
}
first_() {   # <label> <the first line the last case printed>
  if [[ $(head -n 1 "$work/out") == "$2"* ]]; then pass=$((pass + 1)); echo "ok - $1"
  else fail=$((fail + 1)); echo "not ok - $1: first line is '$(head -n 1 "$work/out")', want '$2'"; fi
}
called() {   # <label> <text the last case's API calls include>
  if grep -qF -- "$2" "$work/api/calls" 2>/dev/null; then pass=$((pass + 1)); echo "ok - $1"
  else fail=$((fail + 1)); echo "not ok - $1: no '$2' in: $(tr '\n' ' ' < "$work/api/calls" 2>/dev/null)"; fi
}
reset() { rm -f "$work/api"/*; runs "$done_run" > "$work/api/merge-gate-check.yml.json"; runs "$done_run" > "$work/api/main-suite.yml.json"; }
reset
case_ 'nightly at 02:10 UTC, no battery: races' 0 no schedule "$night"
line_ 'says it races' 'no battery running or waiting'
case_ 'nightly at 14:40 UTC: yields (outside the quiet window), cancel accepted but not yet effective: fails' 1 yes schedule "$day"
line_ 'names the window' 'outside the quiet window'
runs '{"id":7,"status":"in_progress","event":"push","head_branch":"main"}' > "$work/api/merge-gate-check.yml.json"
case_ 'nightly with merge-gate-check in progress: yields' 1 yes schedule "$night"
line_ 'names the battery run' 'merge-gate-check.yml run 7 (in_progress)'
reset
runs '{"id":8,"status":"pending","event":"push","head_branch":"main"}' > "$work/api/merge-gate-check.yml.json"
case_ 'merge-gate-check pending behind race-full in the queue: yields' 1 yes schedule "$night"
reset
runs '{"id":9,"status":"queued","event":"pull_request","head_branch":"task/4969-train-integration-1113a"}' > "$work/api/main-suite.yml.json"
case_ 'integration pull request battery queued: yields' 1 yes schedule "$night"
reset
runs '{"id":10,"status":"in_progress","event":"pull_request","head_branch":"task/5556-race-full-concurrency"}' > "$work/api/main-suite.yml.json"
case_ 'an ordinary pull request main-suite run: races' 0 no schedule "$night"
reset
# 130 ordinary pull request runs in progress, then an integration battery: it is on the second page of in_progress runs.
many='[range(130)] | map({id: (1000 + .), status: "in_progress", event: "pull_request", head_branch: "task/5556-race-full-concurrency"})'
jq -n "{workflow_runs: ($many + [{id: 9999, status: \"in_progress\", event: \"pull_request\", head_branch: \"task/4969-train-integration-1113a\"}])}" > "$work/api/main-suite.yml.json"
case_ 'integration battery beyond the first page of runs: yields' 1 yes schedule "$night"
line_ 'names the battery on page 2' 'main-suite.yml run 9999 (in_progress)'
called 'asked only for unfinished runs, and read page 2' 'get main-suite.yml status=in_progress page=2'
jq -n "{workflow_runs: ($many)}" > "$work/api/main-suite.yml.json"
case_ '130 ordinary pull request runs and no battery: races' 0 no schedule "$night"
reset
printf 500 > "$work/api/merge-gate-check.yml.code"
case_ 'cannot read merge-gate-check (HTTP 500): yields, closed' 1 yes schedule "$night"
reset
printf 404 > "$work/api/merge-gate-check.yml.code"; printf 404 > "$work/api/main-suite.yml.code"; rm -f "$work/api"/*.json
case_ 'neither workflow in this repository (public tree): races' 0 no schedule "$night"
reset
printf 403 > "$work/api/cancel.code"; runs '{"id":7,"status":"in_progress","event":"push","head_branch":"main"}' > "$work/api/merge-gate-check.yml.json"
case_ 'yield whose cancel is refused (HTTP 403): fails, never green' 1 yes schedule "$night"
reset
case_ 'owner dispatch naming the dispatched commit, no battery: races' 0 no workflow_dispatch "$day" "$sha"
case_ 'dispatch naming another commit: refused, nothing cancelled' 1 no workflow_dispatch "$day" ffffffffffffffffffffffffffffffffffffffff
runs '{"id":7,"status":"in_progress","event":"push","head_branch":"main"}' > "$work/api/merge-gate-check.yml.json"
case_ 'release-candidate dispatch while a battery runs: yields' 1 yes workflow_dispatch "$day" "$sha"
# THE SAME CHECK AT EACH RACE JOB'S START (scope job): for a battery only. The window and the dispatched
# commit were read once, by setup; a nightly that started inside the window keeps starting race jobs after 05:00 UTC.
reset
SCOPE=job case_ 'race job of a nightly at 14:40 UTC, no battery: races (the window is setup'"'"'s)' 0 no schedule "$day"
SCOPE=job case_ 'race job of a dispatch, no battery: races (the commit is setup'"'"'s)' 0 no workflow_dispatch "$day" ""
runs '{"id":7,"status":"in_progress","event":"push","head_branch":"main"}' > "$work/api/merge-gate-check.yml.json"
SCOPE=job case_ 'race job while a battery that started after setup runs: yields' 1 yes schedule "$day"
line_ 'names the battery run' 'merge-gate-check.yml run 7 (in_progress)'
reset
runs '{"id":9,"status":"queued","event":"pull_request","head_branch":"task/4969-train-integration-1113a"}' > "$work/api/main-suite.yml.json"
SCOPE=job case_ 'race job while a batch battery waits: yields' 1 yes workflow_dispatch "$day" ""
reset
SCOPE=step case_ 'an unknown scope: refused, nothing cancelled' 1 no schedule "$night"
# THE OWNER'S DISPATCH WITH yield=false (input `yield`, default true): race-full runs on purpose beside the batches,
# which never stop at night. Only a dispatch may skip the yield; the nightly schedule keeps yielding.
reset
runs '{"id":7,"status":"in_progress","event":"push","head_branch":"main"}' > "$work/api/merge-gate-check.yml.json"
YIELD=false case_ 'dispatch with yield=false while a battery runs: races, nothing cancelled' 0 no workflow_dispatch "$day" "$sha"
first_ 'says so in its first line' 'race-full: not yielding: dispatched with yield=false'
YIELD=false SCOPE=job case_ 'race job of a yield=false dispatch while a battery runs: races' 0 no workflow_dispatch "$day" ""
first_ 'the race job says so in its first line' 'race-full: not yielding: dispatched with yield=false'
YIELD=false case_ 'yield=false on the nightly schedule: still yields to the battery' 1 yes schedule "$night"
YIELD=true case_ 'dispatch with yield=true while a battery runs: yields' 1 yes workflow_dispatch "$day" "$sha"
YIELD=false case_ 'yield=false dispatch naming another commit: still refused, nothing cancelled' 1 no workflow_dispatch "$day" ffffffffffffffffffffffffffffffffffffffff
YIELD=no case_ 'a yield value other than true or false: refused, nothing cancelled' 1 no workflow_dispatch "$day" "$sha"
echo "test-race-full-yield: $pass ok, $fail failed"
((fail == 0))
