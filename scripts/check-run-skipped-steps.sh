#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-run-skipped-steps.sh <run-id> — v2.
#
# ⛔ WHAT QUESTION IT ASKS, and why it is not the one we already ask. Before naming a candidate we read «14 of
# 14 jobs green, by steps». That answers HOW MANY steps failed. It does not answer **how many did
# not get to run**, and in GitHub Actions a step that fails leaves the following ones as `skipped`:
# they gave no verdict, and a `skipped` reads the same as «it was not needed».
#
# Measured on 2026-08-30, THREE times in the same night and in three different places:
#   · `control-plane` of 33284926144: step 17 (SPDX) failed and 32 were skipped, **including the one that
#     INSTALLS** the dependencies of step 50 — which did run, because it carried a guard, and sang
#     `openapi-typescript: not found`. A whole day read as «snapshot drift» over a
#     snapshot that had not drifted.
#   · `web` of 33284926144: step 12 (format ratchet) failed and 13, 14 and 15 were skipped. On
#     curing 12, 14 (`vitest`) ran FOR THE FIRST TIME and uncovered a test that had been a day
#     red — inside the batch that had already been named a candidate.
#   · And the cure for that class, applied halfway: the consumer was given a guard so that it would speak
#     despite somebody else's red, without giving one to its provider.
#
# The three covered steps were NOT broken: they were UNMEASURED. This probe counts them.
#
# ═══ WHAT CHANGES IN v2, and who found it ═══
# v1 (claim `150392175`) was rejected by the reviewer on 2026-08-30T10:52Z with three blockers, and
# all three were true. They are closed like this:
#
# A-01 · v1 ONLY LOOKED AT `failures AND skips`, and so it did not answer the question it says it
#   answers. Two symmetric holes: a skip that costs coverage WITHOUT a failure in front came out
#   **0**, and an innocent `Post Run` next to a failure came out **1**. v2 **classifies all the
#   skips** against the shared predicate `scripts/lib/skips-estructurales.txt`, and the finding
#   depends on SUBSTANTIVE skips remaining — with a failure or without one. The failure is still reported
#   because it helps reading, but it is no longer the condition.
#
# A-02 · THE «RUN IN FLIGHT» GUARD OF v1 LOOKED AT THE JOBS AND NEVER AT THE RUN, so it did not close
#   the case that motivated it. It is MY own finding of 14→15 and I left it uncovered: if all the
#   VISIBLE jobs are closed but the 15th has not been born yet, `/jobs` is indistinguishable from a
#   finished run. v2 reads the run object (`status`/`conclusion`) and only looks if the RUN is
#   `completed` with a conclusion. Without that object there is no verdict: it answers 2.
#
# A-03 · v1 CONVERTED A MISSING OR null `steps` INTO `[]` and did not read the job's conclusion, so
#   a valid but incomplete JSON came out CLEAN — a zero over what had not been looked at, which is the
#   exact defect this file hunts. v2 demands SHAPE before judging: `steps` present
#   and a list, conclusion of each job non-null, and `total_count` equal to the jobs received (if the API
#   paginated, jobs are missing and no conclusion can be drawn).
#
# ⛔ HOW IT IS DECIDED THAT A SKIP IS STRUCTURAL, and what that costs. The API **does not publish the `if:`
# of each step** —measured on 2026-08-30: the fields of a step are exactly ['completed_at',
# 'conclusion','name','number','started_at','status']—, so the separation is by name, in two
# forms and only two:
#   · the declared list `scripts/lib/skips-estructurales.txt`, by EXACT equality, shared with
#     `check-run-table.sh` of so that there are not two lists that drift;
#   · the PAIRING of the steps that the runner fabricates: `Post Run X` is exempted ONLY if `Run X`
#     exists in the SAME job. The idea is and replaces the prefix rule that I had brought.
#     Measured by both separately over 33291332689: 3 `Post Run` skips, 3 paired, 0
#     orphans, 0 substantive ones absolved by accident. It covers the same, survives the bump of
#     `setup-go` without touching the list, and **does not absolve an orphan `Post Run`**, which is what a
#     prefix would have done.
# A substantive skip that would also have been skipped by its own `if:` is counted all the same. ⇒ the number
# is a CEILING of what is unmeasured. It serves to decide «this job has not given a complete verdict», which is
# the question, and not to assert «exactly N are missing».
#
# ⛔ AND ABOUT `gh`: it is NOT installed on the self-hosted runners
# (`.github/actions/pr-failure-report/action.yml:60`, measured: «`gh: command not
# found` on build-host»). So this script serves the source repository and whoever names the candidate,
# and if a job ever wants it, it will have to feed it by file instead of taking the
# binary for granted. Without `gh` it answers 2, never 0.
#
# Usage:
#   check-run-skipped-steps.sh <run-id>
#   OLIVARES_RUN_JOBS_JSON=<jobs.json> OLIVARES_RUN_JSON=<run.json> check-run-skipped-steps.sh
#     (no network; used by the battery. BOTH ARE NEEDED: without the run object there is no way to know
#      whether the run had finished, and that is A-02.)
#
# Output: 0 the run measured everything it should · 1 finding · 2 COULD NOT LOOK.

set -uo pipefail

HERE="$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)" || exit 2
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
# ⛔ THE FOUR REFERENCES INSIDE ARE `$REPO`, NOT `$(repo_slug)`, AND THE DIFFERENCE BROUGHT THE BOX DOWN
# FOUR TIMES. When removing the hand-written slug (5ad5548751) `$REPO` was replaced by
# `$(repo_slug)` throughout the file, including the lines INSIDE the function itself: each one
# called itself in a `$( )`, that is, one fork per turn with no base case. Measured live:
# 1 837 bash blocked in `anon_pipe_read`, ~14 MB each, growing ~10/s. And it did not stop by itself,
# for two reasons worth knowing separately: the `exit 2` down here lives in a subshell and
# only kills the subshell; and a `timeout` over the script kills the direct child, not the grandchildren.
# Memoization is what the function wanted to do, and `$REPO` is the only thing that does it.
repo_slug() {
	[ -n "$REPO" ] && { printf '%s' "$REPO"; return 0; }
	REPO="${OLIVARES_RUN_REPO:-${GITHUB_REPOSITORY:-}}"
	[ -n "$REPO" ] || REPO=$(gh repo view --json nameWithOwner -q .nameWithOwner 2>/dev/null) || REPO=""
	[ -n "$REPO" ] || { echo "check-run-skipped-steps: 2 COULD NOT CHECK: cannot determine the repository (set OLIVARES_RUN_REPO)" >&2; exit 2; }
	printf '%s' "$REPO"
}
JSON="${OLIVARES_RUN_JOBS_JSON:-}"
RUNJSON="${OLIVARES_RUN_JSON:-}"
RULES="${OLIVARES_SKIPS_ESTRUCTURALES:-$HERE/lib/skips-estructurales.txt}"
RUN="${1:-}"

cannot() {
	printf 'check-run-skipped-steps: COULD NOT CHECK: %s\n' "$1" >&2
	exit 2
}

[ -r "$RULES" ] || cannot "cannot read the structural-skip predicate in $RULES"

if [ -z "$JSON" ] || [ -z "$RUNJSON" ]; then
	[ -z "$JSON" ] && [ -z "$RUNJSON" ] ||
		cannot "set OLIVARES_RUN_JOBS_JSON and OLIVARES_RUN_JSON together, or neither"
	[ -n "$RUN" ] || cannot "missing <run-id> (neither OLIVARES_RUN_JOBS_JSON nor OLIVARES_RUN_JSON is set)"
	case "$RUN" in *[!0-9]* | '') cannot "run-id '$RUN' is not a number" ;; esac
	command -v gh >/dev/null 2>&1 || cannot "gh is not in PATH; supply both JSON inputs as files"
	tmpj="$(mktemp "${TMPDIR:-/tmp}/runjobs.XXXXXX")" || cannot "mktemp failed"
	tmpr="$(mktemp "${TMPDIR:-/tmp}/run.XXXXXX")" || cannot "mktemp failed"
	trap 'rm -f "$tmpj" "$tmpr"' EXIT
	gh api "repos/$(repo_slug)/actions/runs/$RUN/jobs?per_page=100" >"$tmpj" 2>/dev/null ||
		cannot "the API did not return jobs for run $RUN in $(repo_slug)"
	# A-02: the RUN object, which is the only one that knows whether all its jobs were born.
	gh api "repos/$(repo_slug)/actions/runs/$RUN" >"$tmpr" 2>/dev/null ||
		cannot "the API did not return run $RUN in $(repo_slug)"
	JSON="$tmpj"
	RUNJSON="$tmpr"
fi
[ -r "$JSON" ] || cannot "cannot read $JSON"
[ -r "$RUNJSON" ] || cannot "cannot read $RUNJSON"

command -v python3 >/dev/null 2>&1 || cannot "python3 is not installed; cannot read the JSON"

python3 - "$JSON" "$RUNJSON" "$RULES" <<'PY'
import json, sys

PATH_JOBS, PATH_RUN, RUTA_REGLAS = sys.argv[1], sys.argv[2], sys.argv[3]


def cannot_check(msg):
    sys.stderr.write(f"check-run-skipped-steps: COULD NOT CHECK: {msg}\n")
    raise SystemExit(2)


def load_json(path, what):
    try:
        with open(path, encoding="utf-8") as fh:
            return json.load(fh)
    except Exception as exc:                                # broken JSON, empty file, whatever
        cannot_check(f"{what} is unreadable ({exc})")


# Shared predicate with. An unreadable rules file returns 2, not “no rules”:
# otherwise every skip becomes substantive noise, inviting callers to ignore the check.
exact_names = set()
try:
    with open(RUTA_REGLAS, encoding="utf-8") as fh:
        for n, raw_line in enumerate(fh, 1):
            linea = raw_line.rstrip("\n")
            if not linea.strip() or linea.lstrip().startswith("#"):
                continue
            if linea.startswith("prefijo:"):
                # It is rejected WITH ITS REASON, so that whoever reintroduces it knows what they are arguing against.
                cannot_check(
                    f"{RUTA_REGLAS}:{n}: prefix rules were deliberately removed; runner-generated "
                    f"steps are exempted by pairing ('Post Run X' only "
                    f"when 'Run X' exists in the same job). This avoids exempting unrelated "
                    f"steps with similar names. Use 'exacto:' or fix the pairing.")
            if not linea.startswith("exacto:"):
                cannot_check(f"{RUTA_REGLAS}:{n}: line is not an 'exacto:' rule: {linea!r}")
            val = linea[len("exacto:"):]
            if len(val) < 2 or val[0] != '"' or val[-1] != '"':
                cannot_check(
                    f"{RUTA_REGLAS}:{n}: 'exacto:' value must be quoted "
                    f"(leading and trailing spaces matter), got: {val!r}")
            val = val[1:-1]
            if not val:
                cannot_check(f"{RUTA_REGLAS}:{n}: empty rule")
            exact_names.add(val)
except OSError as exc:
    cannot_check(f"cannot read the predicate ({exc})")

if not exact_names:
    cannot_check(f"{RUTA_REGLAS} declares no rules")


def classify(nombre, nombres_del_job):
    """Returns the RULE that discards this skip, or None if it costs coverage.

    Two forms, and only two:
      · the declared list, by EXACT equality;
      · the PAIRING of the steps that the runner fabricates. An idea confirmed by two independent measurements, made
        separately over 33291332689: 3 `Post Run` skips, 3 paired, 0 orphans, and 0
        substantive ones absolved by accident. It does not look at the sha, it looks at the pair — so a bump of
        `setup-go` touches nothing, and an ORPHAN `Post Run` is not exempted, which is just what a
        prefix rule WOULD have absolved.
    """
    if nombre in exact_names:
        return f'exacto:"{nombre}"'
    # ⛔ `Post Run X` ↔ `Run X`, AND NOTHING WIDER. v2 paired `Post <whatever>` with
    # `<whatever>`, and the reviewer blocked it with reason: a repo step called `Post foo`
    # next to another called `foo` was exempted and produced a false CLEAN. My orphan
    # fixture did not see it because it tested the ABSENCE of the pair, not its SHAPE. What the runner
    # fabricates is literally called `Post Run <action>@<sha>` and its sibling `Run <action>@<sha>`
    # —measured over 33291332689: 3 of 3 paired this way— so demanding the prefix `Post Run `
    # and the sibling `Run …` loses not one of the real ones and closes the gap.
    if nombre.startswith("Post Run ") and nombre[len("Post "):] in nombres_del_job:
        return "paired with its 'Run' step (runner-generated)"
    return None


# ══ A-02 ══ The RUN object. v1 looked at the jobs and never at the run, and so it did not close the case
# that motivated it: if all the VISIBLE jobs are closed but one has yet to be born, `/jobs` is
# indistinguishable from a finished run. MEASURED over 33291332689: 14 jobs when queried and 15 on
# closing — `race-hot` is born from the two `-race`. The set of jobs is NOT stable while the run
# is open, so asking the jobs whether the run finished is asking the wrong witness.
run = load_json(PATH_RUN, "the run object")
if not isinstance(run, dict):
    cannot_check("run input is not an object")
if "status" not in run:
    cannot_check("run object has no 'status'")
if run.get("status") != "completed":
    cannot_check(
        f"run {run.get('id', '?')} has not finished (status={run.get('status')!r}); "
        f"its jobs may not have been created yet")
if run.get("conclusion") is None:
    cannot_check(f"run {run.get('id', '?')} is 'completed' but has no conclusion")

data = load_json(PATH_JOBS, "the jobs JSON")
if not isinstance(data, dict) or "jobs" not in data or not isinstance(data["jobs"], list):
    cannot_check("JSON has no 'jobs' list")

jobs = data["jobs"]
# A run without jobs is not a clean run: it is a run that does not exist, or whose jobs did not start. Saying
# 0 would be just the defect this script hunts — taking as measured what has not been looked at.
if not jobs:
    cannot_check("run has no jobs")

# ══ A-03 ══ SHAPE before judging. A valid JSON may be incomplete, and v1 took it as
# good: it converted a missing `steps` into `[]` and did not read the job's conclusion. A zero over what has not
# been looked at is worse than a 2.
total = data.get("total_count")
if not isinstance(total, int):
    cannot_check("JSON has no integer 'total_count'; cannot determine whether jobs are missing")
if total != len(jobs):
    cannot_check(
        f"the API declares {total} job(s), but only {len(jobs)} were received: pagination is incomplete "
        f"and cannot verify the missing jobs")

for j in jobs:
    nombre = str(j.get("name", "?"))
    if j.get("status") != "completed":
        cannot_check(f"job '{nombre}' has not finished (status={j.get('status')!r})")
    if j.get("conclusion") is None:
        cannot_check(f"job '{nombre}' is finished but has no conclusion")
    if "steps" not in j or not isinstance(j["steps"], list):
        cannot_check(f"job '{nombre}' has no 'steps' list; the JSON is incomplete")
    if not j["steps"]:
        cannot_check(f"job '{nombre}' has no steps")
    for p in j["steps"]:
        if not isinstance(p, dict) or "name" not in p or "conclusion" not in p:
            cannot_check(f"unreadable step in '{nombre}': {p!r}")
        if p.get("conclusion") is None:
            cannot_check(
                f"step {p.get('number', '?')} '{p.get('name', '?')}' in '{nombre}' has no "
                f"conclusion, although the job is marked finished")

# ══ A-01 ══ Classify ALL the skips, not only the ones that come after a failure.
incomplete, discarded_total = [], {}
for j in jobs:
    nombre = str(j.get("name", "?"))
    job_steps = j["steps"]
    fallos = [p for p in job_steps if p.get("conclusion") == "failure"]
    skipped_steps = [p for p in job_steps if p.get("conclusion") == "skipped"]
    sustantivos, discarded = [], []
    nombres_del_job = {str(q.get("name", "")) for q in job_steps}
    for p in skipped_steps:
        rule = classify(str(p.get("name", "")), nombres_del_job)
        (discarded if rule else sustantivos).append((p, rule))
        if rule:
            discarded_total[rule] = discarded_total.get(rule, 0) + 1
    first_failure = ""
    if fallos:
        # The FIRST failure, by step number: it is the one that causes the skips. The last one is usually the
        # consequence, and reading that one is how a night gets lost.
        p0 = min(fallos, key=lambda p: p.get("number", 0))
        first_failure = f"step {p0.get('number', '?')} {p0.get('name', '?')}"
    linea = (f"{nombre} · failure:{len(fallos)} · skipped:{len(skipped_steps)} "
             f"(substantive:{len(sustantivos)} · structural:{len(discarded)})")
    if first_failure:
        linea += f" · first failure: {first_failure}"
    print(linea)
    if sustantivos:
        incomplete.append((nombre, len(fallos), sustantivos, first_failure))

print()
if discarded_total:
    # The heuristic is AUDITED in the output. A predicate by name hidden in the code is the
    # one that drifts; one that says whom I discard and by what rule gets corrected on being read.
    print("Skips excluded by the declared predicate "
          "(scripts/lib/skips-estructurales.txt) — their presence is normal:")
    for rule, n in sorted(discarded_total.items(), key=lambda kv: -kv[1]):
        print(f"  {n} × {rule}")
    print()

if incomplete:
    print("FINDING — INCOMPLETE result: some steps were not measured and are not structural skips.")
    print("A `skipped` step is unmeasured; it does not prove the step was unnecessary.")
    for nombre, nf, sustantivos, first_failure in incomplete:
        detail = ", ".join(
            f"{p.get('number', '?')} {p.get('name', '?')}" for p, _ in sustantivos[:5])
        more_note = "" if len(sustantivos) <= 5 else f" (+{len(sustantivos) - 5} more)"
        tail = f" — after {nf} failure(s), {first_failure}" if nf else " — no preceding failure"
        print(f"  {nombre}: {len(sustantivos)} unmeasured{tail}")
        print(f"      {detail}{more_note}")
    print("Run the step following the failure before designating a candidate.")
    raise SystemExit(1)

print(f"CLEAN — {len(jobs)} job(s) in run {run.get('id', '?')} "
      f"({run.get('conclusion')}); no step remained unmeasured for a nonstructural reason.")
raise SystemExit(0)
PY
