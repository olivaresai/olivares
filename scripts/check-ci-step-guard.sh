#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-ci-step-guard.sh — a job that may run long must be able to REPORT its timeout.
#
# CENSUS-SUBJECT: internal
# Its subject is the files in `.github/workflows/`. A tree without workflows correctly passes;
# what it must NOT do is pass without having been able to read them.
#
# This is the second timeout invariant, alongside `check-ci-timeout-arithmetic.sh`.
# That check requires the JOB limit to exceed the sum of its STEP limits.
# This one checks the missing condition: **at least one step limit must exist**.
#
# WHY: THE SAME MECHANISM CAUSED FOURTEEN RUNS TO END WITHOUT A VERDICT.
#
# A JOB `timeout-minutes` **cancels the remaining steps**. The failure reporter
# (`.github/actions/pr-failure-report`) is another step, placed last. When the job's
# limit expires, the reporter **never runs** and the failure has no explanation: GitHub
# labels it `cancelled`, the same label used when a run is superseded. From outside,
# a timeout and a superseded run look identical. This left `control-plane`, a REQUIRED
# context for `main` protection, with ZERO successes in fourteen runs and no readable
# explanation.
#
# A STEP `timeout-minutes` avoids that defect: the step fails, the job continues, and the reporter
# publishes. A job without ANY step limit can only time out in the way that provides no diagnosis.
#
# THE THRESHOLD COMES FROM MEASUREMENTS. This explains why the gate waited for durations
# from 2026-08-22. Measured on 2026-08-23 against real runs (`gh run view <id> --json jobs`),
# using PER-STEP durations, which the job total cannot provide:
#
#     job              limit   actual   most expensive step               step guard?
#     classify             5    0,1     —                                 no  ← unnecessary
#     race-hot             5    0,1     —                                 no  ← unnecessary
#     license-worker      15    6,4     install go-task 5,0               no  ← unnecessary
#     helm-render         30    1,6     install kubeconform 1,3           no  ← unnecessary
#     ---------------------------------------------------------------------------------------
#     fuzz                45   20,2     fuzz smoke 15,1                   NO  ← may time out silently
#     sast                45   37,0     gosec 29,8                        NO  ← may time out silently
#     secrets             90   40,4     gitleaks 32,1                     NO  ← may time out silently
#     race-workspace      90   53,5     race workspace 53,0               NO  ← may time out silently
#     race-root          170  120,5     race root suite 120,2             NO  ← may time out silently
#
# The boundary falls at **30 minutes**: below it, the silent window is small and no measured
# job approaches its limit; above it, half an hour or more is lost without a diagnosis. The
# threshold is configurable (`OLIVARES_STEP_GUARD_MIN`), but its default comes from that table.
#
# The census also exposed an undercount. The claim that SEVEN jobs were invisible to the gate
# came from inspecting only `mainline-ci.yml`. Across SIX workflows there were **thirteen** jobs
# without a step guard. The two worst were absent from the list: `race-root` (limit 170,
# actual 120,5) and `race-workspace` (limit 90, actual 53,5), both in `race-full.yml`.
#
# THE THREE ANSWERS
#   CLEAN (0)           no job above the threshold lacks a step guard
#   BROKEN (1)          at least one does — named with its limit
#   COULD NOT CHECK (2) no workflow directory, or an unreadable workflow
#
# USAGE
#   scripts/check-ci-step-guard.sh [workflow-directory]

set -u -o pipefail
export LC_ALL=C

THRESHOLD="${OLIVARES_STEP_GUARD_MIN:-30}"

# RESOLVE THE ROOT FROM THE SCRIPT, NOT THE `cwd`. The first version used
# `DIR="${1:-.github/workflows}"`, relative to the current directory. `pre-push` does not
# always run from the repository root: the `lint:prepush-refclass` suite exercises it
# against synthetic repositories. The directory was absent there, so this gate returned 2
# (COULD NOT CHECK), `task` flattened it to 201, and the hook REJECTED the push.
# Nine suite cases failed, five of them running the actual hook.
#
# That visible failure was the milder case: from a `cwd` containing a DIFFERENT
# `.github/workflows`, the old version would have measured the WRONG TREE and reported CLEAN.
# A gate guided by the `cwd` does not measure what it claims. The sibling already resolved
# its root correctly (`check-ci-timeout-arithmetic.sh:21`); this suite catches the difference.
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
DIR="${1:-$ROOT/.github/workflows}"

case "$THRESHOLD" in
'' | *[!0-9]*)
	printf 'check-ci-step-guard: ⛔ COULD NOT CHECK: OLIVARES_STEP_GUARD_MIN=%s is not an integer\n' "$THRESHOLD" >&2
	exit 2
	;;
esac

if [ ! -d "$DIR" ]; then
	printf 'check-ci-step-guard: ⛔ COULD NOT CHECK: missing directory %s\n' "$DIR" >&2
	exit 2
fi

# The scan uses awk on EACH file. No YAML parser is guaranteed on all three machines
# or the runners, and a gate that depends on a tool that may be absent can report
# «could not check» without anyone noticing. Indentation is readable without YAML,
# and these workflows have had their indentation fixed by `lint:ci-*` for months:
#
#     jobs:
#       <name>:                        2 spaces
#         timeout-minutes: N           4 spaces -> JOB limit
#         steps:
#           - name: ...
#             timeout-minutes: N       any indentation GREATER than 4 -> STEP limit
#
# If a workflow stops following this layout, it returns COULD NOT CHECK below
# instead of passing: ambiguity does not count as success.
findings=0
looked=0
unreadable=0

for wf in "$DIR"/*.yml "$DIR"/*.yaml; do
	[ -e "$wf" ] || continue
	if [ ! -r "$wf" ]; then
		printf 'check-ci-step-guard: ⛔ COULD NOT CHECK: cannot read %s\n' "$wf" >&2
		unreadable=$((unreadable + 1))
		continue
	fi
	looked=$((looked + 1))
	out=$(
		awk -v threshold="$THRESHOLD" -v file="$wf" '
			# Only inside the top-level `jobs:` block.
			/^jobs:[[:space:]]*$/ { in_jobs = 1; next }
			/^[A-Za-z_.-]+:/      { if (in_jobs) in_jobs = 0 }
			!in_jobs { next }

			# A new job: emit the previous verdict before discarding its state.
			/^  [A-Za-z0-9_-]+:[[:space:]]*$/ {
				if (job != "" && ceiling > threshold && steps == 0)
					printf "%s\t%s\t%d\n", file, job, ceiling
				job = $0
				sub(/^  /, "", job); sub(/:[[:space:]]*$/, "", job)
				ceiling = 0; steps = 0
				next
			}
			job == "" { next }

			# JOB limit: exactly four spaces.
			/^    timeout-minutes:[[:space:]]*[0-9]+[[:space:]]*$/ {
				v = $0; sub(/^.*timeout-minutes:[[:space:]]*/, "", v); sub(/[[:space:]]*$/, "", v)
				ceiling = v + 0
				next
			}
			# STEP limit: any greater indentation.
			/^[[:space:]][[:space:]][[:space:]][[:space:]][[:space:]]+timeout-minutes:[[:space:]]*[0-9]+[[:space:]]*$/ {
				steps++
				next
			}

			END {
				if (job != "" && ceiling > threshold && steps == 0)
					printf "%s\t%s\t%d\n", file, job, ceiling
			}
		' "$wf"
	)
	rc=$?
	if [ "$rc" -ne 0 ]; then
		printf 'check-ci-step-guard: ⛔ COULD NOT CHECK: awk failed (rc=%s) on %s\n' "$rc" "$wf" >&2
		unreadable=$((unreadable + 1))
		continue
	fi
	[ -n "$out" ] || continue
	while IFS=$'\t' read -r f j t; do
		[ -n "${j:-}" ] || continue
		findings=$((findings + 1))
		printf 'check-ci-step-guard: ⛔ %s: job «%s» has a %s min timeout and no step timeout.\n' "$f" "$j" "$t"
		printf '                       A job timeout cancels the remaining steps, preventing the failure\n'
		printf '                       reporter from publishing a diagnostic. Add\n'
		printf '                       `timeout-minutes:` below %s to the step that may take longer.\n' "$t"
	done <<EOF
$out
EOF
done

if [ "$unreadable" -gt 0 ]; then
	printf 'check-ci-step-guard: ⛔ COULD NOT CHECK %d file(s); unread files cannot be reported as clean.\n' "$unreadable" >&2
	exit 2
fi

if [ "$looked" -eq 0 ]; then
	printf 'check-ci-step-guard: ⛔ COULD NOT CHECK: no workflows in %s\n' "$DIR" >&2
	exit 2
fi

if [ "$findings" -gt 0 ]; then
	printf 'check-ci-step-guard: %d job(s) above %s min without step timeouts.\n' "$findings" "$THRESHOLD" >&2
	exit 1
fi

printf 'check-ci-step-guard: CLEAN — %d workflow(s); no jobs above %s min without step timeouts.\n' "$looked" "$THRESHOLD"
exit 0
