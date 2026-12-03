#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-ci-sibling-legs.sh — an independent leg cannot hang on the verdict of its neighbor.
#
# CENSUS-SUBJECT: internal
#   Its subject is the files of `.github/workflows/`. A tree without workflows passes, and that is correct;
#   what it can NOT do is pass without having been able to read them.
#
# IT IS THE THIRD INVARIANT OF THE CEILINGS, sibling of `check-ci-timeout-arithmetic.sh` («the JOB ceiling
# above the sum of those of its STEPS») and of `check-ci-step-guard.sh` («that there be some»).
# Those look at the CEILINGS. This one looks at the DEPENDENCY: that a leg is not skipped because of what happened
# to another that is not its subject.
#
# ⛔ WHY, AND IT IS MEASURED ON TWO RUNS OF THE SAME DAY, NOT DEDUCED.
#
# `race-rest` runs FIVE independent legs. The first has a subject of its own; the other four
# —cmd/olivares subpackages, the hot manifest, the cloud control plane and the commerce
# domain— carried no `if:`, so **a red in the first skipped ALL of them**. Measured on
# 2026-08-24 in `32741025007` and `32753234715`: step 10 red in both, and steps 11-14 `skipped`
# in both.
#
# Among those four is **`race (commerce domain)`, which is the ONLY place where `commerce-core`
# runs under `-race`**. ⇒ every time the first leg turns red, commerce loses its only race
# coverage. And it goes unnoticed: the job is already red above, so nobody reads further down. It is the
# exact shape of «a module covered only by a gate that nobody runs declares itself covered», with
# the aggravating factor that here the gate EXISTS and is skipped in silence.
#
# ⛔ THE SCOPE IS DELIBERATELY NARROW, and this is a decision, not an oversight.
#
# The general invariant —«no independent verification step should be skipped because another
# failed»— is TRUE and would flag dozens of `control-plane` steps (we saw it the same day: step
# 46 fails and steps 47 and 49, which are codegen drift, come out `skipped`). But adopting it is a
# POLICY change: it lengthens jobs, changes what a red means and belongs to whoever decides, not to a
# gate that lands on the sly. So this check covers only what was measured and not disputed: the
# `race*` jobs, whose legs are independent by construction.
#
# Census of 2026-08-24 over the nineteen workflows, to show that it does not over-flag:
#
#     file               job              legs    guarded
#     mainline-ci.yml    race-modules       1       —          (only one: nothing to hang)
#     mainline-ci.yml    race-rest          5       4 of 4     ← the subject of this gate
#     mainline-ci.yml    race-hot           0       —          (aggregates verdicts, runs nothing)
#     race-full.yml      race-workspace     1       —
#     race-full.yml      race-root          1       —
#
# A «leg» is a step with `run:` AND `timeout-minutes:`. The guard is required **from the second
# onward**: the first has no leg in front of it to hang from.
#
# THE GUARD THAT IS REQUIRED is `!cancelled()`, not `always()`: a cancelled run has to stay
# cancelled. What this gate does NOT check is the rest of the condition (that the toolchain
# exists), because that varies per job and the file itself already documents it at :1903.
#
# THE THREE ANSWERS
#   CLEAN (0)              no sibling leg without a guard
#   BROKEN (1)             at least one — it is NAMED, with its job and its file
#   COULD_NOT_LOOK (2)     there is no workflows directory, or one cannot be read
#
# USAGE
#   scripts/check-ci-sibling-legs.sh [workflows-directory]

set -u -o pipefail
export LC_ALL=C

# The root is resolved from the SCRIPT, not from the `cwd`. The sibling `check-ci-step-guard.sh`
# documents what it costs not to: the `lint:prepush-refclass` battery exercises the hook against
# synthetic repos, so a relative path measures the wrong tree or measures nothing.
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
DIR="${1:-$ROOT/.github/workflows}"

if [ ! -d "$DIR" ]; then
	printf 'check-ci-sibling-legs: ⛔ COULD NOT CHECK: missing directory %s\n' "$DIR" >&2
	exit 2
fi

findings=0
looked=0
unreadable=0

for wf in "$DIR"/*.yml "$DIR"/*.yaml; do
	[ -e "$wf" ] || continue
	if [ ! -r "$wf" ]; then
		printf 'check-ci-sibling-legs: ⛔ COULD NOT CHECK: cannot read %s\n' "$wf" >&2
		unreadable=$((unreadable + 1))
		continue
	fi
	looked=$((looked + 1))

	out=$(awk -v file="${wf##*/}" '
		function close_step() {
			if (step_open && has_run && has_ceiling) {
				legs++
				if (legs > 1 && !has_guard)
					printf "%s\t%s\t%s\n", file, job, name
			}
			step_open = 0; has_run = 0; has_ceiling = 0; has_guard = 0; name = ""
		}
		# new job: two-space indentation
		/^  [A-Za-z0-9_-]+:[[:space:]]*$/ {
			close_step()
			job = $0; sub(/^  /, "", job); sub(/:[[:space:]]*$/, "", job)
			legs = 0
			in_race = (job ~ /^race/)
			next
		}
		# any top-level key closes the current job
		/^[A-Za-z]/ { close_step(); in_race = 0; next }
		in_race == 0 { next }
		/^      - name:/ {
			close_step()
			step_open = 1
			name = $0; sub(/^      - name:[[:space:]]*/, "", name)
			next
		}
		step_open == 0 { next }
		/^        run:/          { has_run = 1 }
		/^        timeout-minutes:/ { has_ceiling = 1 }
		/^        if:/           { if (index($0, "!cancelled()") > 0) has_guard = 1 }
		END { close_step() }
	' "$wf")

	if [ -n "$out" ]; then
		while IFS=$'\t' read -r f j n; do
			[ -n "$f" ] || continue
			findings=$((findings + 1))
			printf 'check-ci-sibling-legs: ⛔ %s · job %s · «%s» is a sibling step without `!cancelled()`:\n' "$f" "$j" "$n"
			printf '    A failure in an earlier step silently skips this one, leaving only the earlier job failure.\n'
		done <<-EOF
			$out
		EOF
	fi
done

if [ "$unreadable" -gt 0 ]; then
	printf 'check-ci-sibling-legs: ⛔ COULD NOT CHECK: %s unreadable file(s) out of %s\n' "$unreadable" "$((looked + unreadable))" >&2
	exit 2
fi

if [ "$findings" -gt 0 ]; then
	printf 'check-ci-sibling-legs: %s sibling step(s) without guards in %s workflow(s).\n' "$findings" "$looked" >&2
	exit 1
fi

printf 'check-ci-sibling-legs: CLEAN — %s workflow(s) checked, no sibling steps without guards.\n' "$looked"
exit 0
