#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-run-table.sh <run-id> — the TABLE of a run: per job, verdict, duration, most
# expensive step, and the skipped steps that DO cost coverage.
#
# It is the implementation of the `--tabla` mode that asked for `check-run-skipped-steps.sh`.
#
# ⛔ IT LIVES APART BECAUSE ITS HOST DOES NOT EXIST. Measured twice —07:5xZ and 10:1xZ—:
# `scripts/check-run-skipped-steps.sh` is NOT in `origin/main` NOR in any of the published
# claims of (`git ls-tree` over each one: zero both times). Grafting a mode into a
# file that I cannot read would be writing against an imagined contract. This is the SAME logic,
# with its battery, ready to be pasted inside when the host appears — and meanwhile it works
# on its own, which is better than waiting: its first run already found two real skips.
#
# WHAT IT PRINTS, per job: verdict · duration · most expensive step; and for jobs with SKIPPED steps,
# which ones. All derived from the API (`steps[].started_at/completed_at`), never from the job's duration.
#
# ⛔ rc 2 WHILE THE RUN IS IN FLIGHT, and it is not prudence: Measured **14 jobs at 06:12Z and 15
# on closing**. A table taken in flight shows one job fewer and reads the same as a complete one.
# A `skipped` in the middle of a run is not a final `skipped` either: it may not have started yet.
#
# 0 complete table and no job with skips · 1 there are jobs with skipped steps · 2 COULD NOT LOOK.
set -u -o pipefail
RUN="${1:-}"
# ⛔ THE REPOSITORY IS NOT PINNED IN THE CODE, AND IT IS RESOLVED LATE. The default value was the slug
# of the private repository written by hand, and this script TRAVELS in the export: the public tree named
# that repository as its default destination. `lint:export` catches it in the class «founder bare name /
# private org-or-domain» and was right. The slug is NOT repeated in this comment, because an
# explanation that quotes the leak leaks it again.
#
# ⛔ AND IT IS RESOLVED WHEN USED, NOT AT STARTUP, and a test dictated that: resolving it at the top called
# `gh repo view` on every invocation and broke the `hermetic` case of the battery —a script that is not going to
# touch the network must not ask anyone who it is—. Order from least to most assumption: the
# explicit variable, `GITHUB_REPOSITORY` (exists in every Actions run) and the directory's remote. If
# none answers it is NOT guessed: 2 «could not look», the third answer as always.
REPO=""
repo_slug() {
	[ -n "$(repo_slug)" ] && { printf '%s' "$(repo_slug)"; return 0; }
	REPO="${OLIVARES_REPO:-${GITHUB_REPOSITORY:-}}"
	[ -n "$(repo_slug)" ] || REPO=$(gh repo view --json nameWithOwner -q .nameWithOwner 2>/dev/null) || REPO=""
	[ -n "$(repo_slug)" ] || { echo "check-run-table: 2 COULD NOT CHECK: cannot determine the repository (set OLIVARES_REPO)" >&2; exit 2; }
	printf '%s' "$(repo_slug)"
}
[ -n "$RUN" ] || { echo "usage: $0 <run-id>" >&2; exit 2; }
command -v jq >/dev/null 2>&1 || { echo "check-run-table: ⛔ COULD NOT CHECK: jq is not installed" >&2; exit 2; }

if [ -n "${OLIVARES_TABLA_JSON:-}" ]; then
  [ -r "$OLIVARES_TABLA_JSON" ] || { echo "check-run-table: ⛔ COULD NOT CHECK: unreadable fixture" >&2; exit 2; }
  J=$(cat "$OLIVARES_TABLA_JSON")
else
  command -v gh >/dev/null 2>&1 || { echo "check-run-table: ⛔ COULD NOT CHECK: gh is not installed" >&2; exit 2; }
  J=$(gh api "repos/$(repo_slug)/actions/runs/${RUN}/jobs" --paginate 2>/dev/null) \
    || { echo "check-run-table: ⛔ COULD NOT CHECK: the API did not return jobs for ${RUN}" >&2; exit 2; }
fi
printf '%s' "$J" | jq -e . >/dev/null 2>&1 || { echo "check-run-table: ⛔ COULD NOT CHECK: unreadable JSON" >&2; exit 2; }

# ⛔ THE RUN IS ASKED OF THE RUN, NOT OF ITS JOBS. Looking only at `/jobs` confuses «all the jobs that exist
# NOW have finished» with «the run has CLOSED», and they are different things: GitHub materializes the jobs
# in batches. Measured it — **14 jobs at 06:12Z and 15 on closing** — and a table taken in that
# window shows one job fewer and **reads the same as a complete one**. My «in flight» guard
# had inside it the hole that guard exists to plug. the reviewer caught it (A-01).
if [ -n "${OLIVARES_TABLA_JSON:-}" ]; then
  EST=$(printf '%s' "$J" | jq -r '.run.status // empty')
  [ -n "$EST" ] || { echo "check-run-table: ⛔ COULD NOT CHECK: fixture has no \`run.status\`." >&2
                     echo "  Without the run status, finished jobs cannot prove the run is complete." >&2; exit 2; }
else
  EST=$(gh api "repos/$(repo_slug)/actions/runs/${RUN}" --jq '.status' 2>/dev/null)     || { echo "check-run-table: ⛔ COULD NOT CHECK: the API did not return run ${RUN}." >&2; exit 2; }
fi
if [ "$EST" != "completed" ]; then
  echo "check-run-table: ⛔ COULD NOT CHECK: run ${RUN} is '${EST}', not 'completed'." >&2
  echo "  GitHub creates jobs in batches: all existing jobs may be finished while others" >&2
  echo "  have not been created. Rerun this check after the run finishes." >&2
  exit 2
fi

TOTAL_JOBS=$(printf '%s' "$J" | jq '.jobs|length')
[ "${TOTAL_JOBS:-0}" -gt 0 ] || { echo "check-run-table: ⛔ COULD NOT CHECK: no jobs in ${RUN}" >&2; exit 2; }
VUELO=$(printf '%s' "$J" | jq '[.jobs[]|select(.status!="completed")]|length')
if [ "${VUELO:-0}" -gt 0 ]; then
  echo "check-run-table: ⛔ COULD NOT CHECK: ${VUELO} of ${TOTAL_JOBS} job(s) are still running." >&2
  echo "  A table captured during a run can look complete while omitting jobs." >&2
  echo "  One run had 14 jobs at 06:12Z and 15 when finished. Rerun this check after completion." >&2
  exit 2
fi

# Use one source for the table and verdict. Independent jq expressions previously
# disagreed when the structural-skip filter was mutated: a displayed skip still
# returned 0. Write the table to a file and count the verdict from that same file.
# Check jq's rc: a valid job without steps previously failed to build a table but
# still returned CLEAN rc 0. Load the shared predicate file; absence returns 2,
# matching rather than treating all skips as substantive (9 of 11 jobs).
# Distinguish three steps states: missing and null broke jq with its own
# diagnostic; [] falsely printed CLEAN with null duration and a dash for the most
# expensive step. Report each explicitly. Keep `or` inside select: `select(A) or (B)`
# is a selection followed by disjunction, not select(A or B), and fails before the
# probe with jq's diagnostic.
NO_STEPS=$(printf '%s' "$J" | jq -r '[.jobs[]|select((has("steps")|not) or (.steps==null))|.name]|join(", ")' 2>/dev/null)
if [ -n "${NO_STEPS:-}" ]; then
  echo "check-run-table: ⛔ COULD NOT CHECK: job(s) with missing or null \`steps\` list: ${NO_STEPS}." >&2
  echo "  The JSON is incomplete; this does not prove the jobs have no steps." >&2; exit 2
fi
EMPTY_STEPS=$(printf '%s' "$J" | jq -r '[.jobs[]|select((.steps|type=="array") and (.steps|length==0))|.name]|join(", ")' 2>/dev/null)
if [ -n "${EMPTY_STEPS:-}" ]; then
  echo "check-run-table: ⛔ COULD NOT CHECK: job(s) with no steps: ${EMPTY_STEPS}." >&2
  echo "  An empty list leaves nothing to inspect; it does not prove the job needs no work." >&2; exit 2
fi

RULES="${OLIVARES_SKIPS_FILE:-scripts/lib/skips-estructurales.txt}"
[ -r "$RULES" ] || { echo "check-run-table: ⛔ COULD NOT CHECK: cannot read shared predicate $RULES." >&2
                      echo "  The predicate's maintainer publishes it. Without it, every skip would be" >&2
                      echo "  treated as substantive, making the table noisy." >&2; exit 2; }
EXEMPT=$(sed -n 's/^exacto:"\(.*\)"$/\1/p' "$RULES" | jq -R . | jq -s .) || {
  echo "check-run-table: ⛔ COULD NOT CHECK: could not read rules from $RULES." >&2; exit 2; }
N_RULES=$(printf '%s' "$EXEMPT" | jq 'length')
[ "${N_RULES:-0}" -gt 0 ] || { echo "check-run-table: ⛔ COULD NOT CHECK: $RULES declares no rules using \`exacto:\`." >&2; exit 2; }

TABLE_FILE=$(mktemp "${TMPDIR:-/tmp}/table.XXXXXX") || exit 2
trap 'rm -f "$TABLE_FILE"' EXIT
printf '%s' "$J" | jq -r --argjson exempt "$EXEMPT" '
  def dur(s): if s.started_at and s.completed_at
              then ((s.completed_at|fromdateiso8601) - (s.started_at|fromdateiso8601)) else 0 end;
  .jobs[] |
  . as $j |
  ([.steps[] | {n: .name, d: dur(.), c: .conclusion}]) as $st |
  ($st | map(select(.c=="skipped") | .n)) as $all_skipped |
  # Warnings that fire everywhere hide lost coverage: run 33291332689 marked 9 of 11
  # jobs, usually because `report failure` under if: failure() and action Post Run
  # steps were structurally skipped on success. Separate these from substantive skips.
  # Declared heuristic: the API omits the if: condition for each step, so classification uses names.
  # Renaming the reporter can cause a false positive, the safe direction of error.
  # Use the shared data file from alone: the v2 embedded list omitted the exempt
  # `NOT APPLICABLE notice…` and drifted from that file, as both readers found.
  # The Post Run X ↔ Run X pairing stays in code because it is Actions-generated
  # structure, not an enumerated list; names change together across setup-go bumps.
  # Measured: all three Post Run skips paired, zero orphans.
  ([$st[].n] | map(select(startswith("Run ")))) as $runs |
  ($all_skipped | map(select(
      . as $n
      | ($exempt | index($n) != null)
        or (($n | startswith("Post Run ")) and (($runs | index($n | sub("^Post ";""))) != null))
      | not))) as $skip |
  ($all_skipped | length) as $nskiptot |
  ($st | max_by(.d)) as $slowest |
  ([$st[].d] | add) as $total_dur |
  "\(.name)\t\(.conclusion // "-")\t\($total_dur)\t\($slowest.n // "-")\t\($slowest.d // 0)\t\($skip|length)\t\($nskiptot)\t\($skip|join(" · "))"
# ⛔ THE TEXT FIELD GOES LAST, and it is not aesthetics: the TAB is «IFS whitespace», so
# bash COLLAPSES sequences of tabs into a single delimiter. With the skip list empty
# —the normal case— the field disappeared and the counter on the right was read in its place: the
# structural count always came out 0 and its line was never printed. The symptom seemed to belong to the
# subject and was in the format.
' > "$TABLE_FILE" || { echo "check-run-table: ⛔ COULD NOT CHECK: jq expression failed on jobs for ${RUN}." >&2; exit 2; }
[ -s "$TABLE_FILE" ] || { echo "check-run-table: ⛔ COULD NOT CHECK: table is empty despite ${TOTAL_JOBS} job(s)." >&2; exit 2; }
WITH_SKIPS=0
while IFS=$'\t' read -r job_name verdict total_dur slowest cd nskip ntot skips; do
  printf '  %-18s %-9s %5ss   slowest: %-46s %4ss\n' "$job_name" "$verdict" "$total_dur" "${slowest:0:46}" "$cd"
  [ "${nskip:-0}" -gt 0 ] && WITH_SKIPS=$((WITH_SKIPS+1))
  [ "${nskip:-0}" -gt 0 ] && printf '  %-18s   ⚠ %s NONSTRUCTURAL skipped step(s): %s\n' "" "$nskip" "$skips"
  structural_n=$(( ${ntot:-0} - ${nskip:-0} ))
  [ "$structural_n" -gt 0 ] && printf '  %-18s     (%s structural skipped step(s): reporter/Post Run)\n' "" "$structural_n"
done < "$TABLE_FILE"
echo "  ── ${TOTAL_JOBS} job(s); ${WITH_SKIPS} with nonstructural skips"
[ "${WITH_SKIPS:-0}" -eq 0 ]
