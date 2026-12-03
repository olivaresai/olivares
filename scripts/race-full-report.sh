#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
#
# race-full-report.sh <repo> <run_id> — the table that fills in the record and that decides whether the
# race-full groups get rebalanced.
#
# ⛔ THE FOUR RULES OF THE VERDICT, written here because they are the reason this script
# exists and is not a hand-run `gh api | jq`:
#
#   1. IT IS READ BY STEPS, NEVER BY THE JOB'S `conclusion`. A `success` job can carry `skipped`
#      steps, and an early red leaves everything behind it SKIPPED — which is not «failure»,
#      it is «not measured». The skipped ones are counted and named.
#   2. `cancelled` IS DEATH BY TIMEOUT, not absence of a measurement. It is what happened to race-root
#      in a hosted run of 2026-08-31: the step came out `cancelled` at 85 min and the job `failure`.
#      Reading it as «inconclusive» turns an exhausted ceiling into a mystery.
#   3. THE DURATION IS THE STEP'S, not the job's. The job includes checkout, setup-go, Postgres
#      and provisioning; charging those to the group inflates its cost and would lead to splitting the
#      wrong group.
#   4. THE CEILINGS COME FROM `scripts/race-groups.json`, they are not typed here. A ceiling written
#      twice drifts, and this report exists to decide with numbers.
#
# A duration without its ceiling says nothing, so every row carries duration, ceiling, margin and
# the % of the ceiling consumed.
#
# Test seams (the battery uses them; they are not defined in production):
#   OLIVARES_RACE_REPORT_JOBS=<file>   the JSON of /actions/runs/<id>/jobs, without the API
#   OLIVARES_RACE_REPORT_JSONL=<file>  the race-root.jsonl, without downloading the artifact
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"
SPEC="${OLIVARES_RACE_GROUPS:-scripts/race-groups.json}"
fail()   { printf 'race-full-report: FAIL — %s\n' "$*" >&2; exit 1; }
cannot() { printf 'race-full-report: COULD NOT LOOK — %s\n' "$*" >&2; exit 2; }

REPO="${1:-}"; RUN="${2:-}"
JOBS_SRC="${OLIVARES_RACE_REPORT_JOBS:-}"
if [ -z "${JOBS_SRC}" ]; then
  [ -n "${REPO}" ] && [ -n "${RUN}" ] || cannot "usage: $0 <owner/repo> <run_id>"
  command -v gh >/dev/null 2>&1 || cannot "gh is unavailable and OLIVARES_RACE_REPORT_JOBS was not supplied"
  JOBS_SRC="$(mktemp "${TMPDIR:-/tmp}/racereport.XXXXXX")"
  d=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
  trap 'rm -f "${JOBS_SRC}"; rm -rf -- "${d:-}"' EXIT
  gh api "repos/${REPO}/actions/runs/${RUN}/jobs?per_page=100" > "${JOBS_SRC}" \
    || cannot "the API did not return jobs for ${REPO} run ${RUN}"
fi
[ -s "${JOBS_SRC}" ] || cannot "the jobs JSON is empty: ${JOBS_SRC}"
[ -f "${SPEC}" ] || cannot "cannot find ${SPEC} (the source of timeout limits)"

# The race-root .jsonl: if it is not given by seam, the artifact is tried. Its NOT being there is not
# an error — the step may have died before uploading it.
JSONL="${OLIVARES_RACE_REPORT_JSONL:-}"
if [ -z "${JSONL}" ] && [ -n "${REPO}" ] && [ -n "${RUN}" ] && command -v gh >/dev/null 2>&1; then
  d="$(mktemp -d "${TMPDIR:-/tmp}/racertim.XXXXXX")"
  if gh run download "${RUN}" --repo "${REPO}" --name race-root-timings --dir "$d" >/dev/null 2>&1; then
    JSONL="$(find "$d" -name '*.jsonl' -print -quit 2>/dev/null || true)"
  fi
fi

python3 - "${JOBS_SRC}" "${SPEC}" "${JSONL}" <<'PY'
import json, sys, datetime, re

jobs = json.load(open(sys.argv[1], encoding="utf-8")).get("jobs", [])
spec = json.load(open(sys.argv[2], encoding="utf-8"))
jsonl = sys.argv[3] if len(sys.argv) > 3 else ""

if not jobs:
    print("race-full-report: COULD NOT LOOK — the run contains no jobs", file=sys.stderr)
    sys.exit(2)

def when(s):
    if not s:
        return None
    return datetime.datetime.strptime(s, "%Y-%m-%dT%H:%M:%SZ")

def mins(a, b):
    a, b = when(a), when(b)
    if a is None or b is None:
        return None
    return (b - a).total_seconds() / 60.0

# Rule 4: the ceilings come from the spec.
CEIL_G, TO_G = spec["step_ceiling_minutes"], spec["go_timeout_minutes"]
# ⛔ TWO DIFFERENT CEILINGS FOR THE ROOT, and confusing them invents reds: TODAY's race-root
# is ONE job with ceiling 152/-timeout 130; the shifts of the -run split will have 60/45 EACH
# ONE. Today's run is measured against today's.
CEIL_R, TO_R = spec["root_single_step_ceiling_minutes"], spec["root_single_go_timeout_minutes"]
CEIL_RS, TO_RS = spec["root_step_ceiling_minutes"], spec["root_go_timeout_minutes"]

# ⛔ «race this root shard» WAS MISSING, and the fault was mine: I wrote the root shift matrix and
# did not add its step here, so the report read the SEVEN shifts as «COULD NOT
# LOOK: no measurement step» — an instrument blind to exactly the change that introduced it. It shows in
# run 33396907337: seven rows with no data and the groups with theirs.
MEASURING = ("race this root shard",
             "race this group",
             "race every workspace module except the cmd/olivares root package",
             "race the full cmd/olivares root suite")

def measuring_step(job):
    for s in job.get("steps", []):
        for m in MEASURING:
            if s.get("name", "").startswith(m):
                return s
    return None

# Rule 2: cancelled is death by timeout.
def verdict(step, dur, ceil):
    c = (step or {}).get("conclusion")
    if c == "success":
        return "passed", False
    if c == "cancelled":
        # ⛔ MEASURED NUANCE, and it corrects the rule as it reached me: «cancelled = death by
        # timeout» holds when the step reached its ceiling, but in a hosted run of 2026-08-31
        # race-root came out `cancelled` at 85.8 min of a ceiling of 152 — 56 %. Nothing
        # was exhausted there: something OUTSIDE cancelled it (the other job died 10 min earlier and the
        # run fell apart). Calling it «death by timeout» would send people to raise a ceiling
        # that was not the problem.
        #
        # What does NOT change, which is the heart of the rule: cancelled is NEVER green and NEVER
        # a measurement.
        if dur is not None and dur >= ceil - 1:
            return "TIMED OUT (canceled at its limit)", True
        return "CANCELED EXTERNALLY (not measured; %.0f%% of the limit)" % (
            100.0 * dur / ceil if dur is not None and ceil else 0), True
    if c == "failure":
        exhausted = dur is not None and dur >= ceil - 1
        return ("TIMED OUT (step limit)" if exhausted else "FAILED"), True
    if c in ("skipped", None):
        return "NOT MEASURED", True
    return "unknown: %s" % c, True

rows, bad, notmeasured, in_progress = [], 0, 0, 0
for j in sorted(jobs, key=lambda x: x.get("name", "")):
    name = j.get("name", "")
    m = re.match(r"^race-workspace \((.+)\)$", name)
    if m:
        label, ceil, to = m.group(1), CEIL_G, TO_G
    elif re.match(r"^race-root \((.+)\)$", name):
        label, ceil, to = name, CEIL_RS, TO_RS
    elif name == "race-workspace":
        # ⛔ ITS CEILING IS NOT IN TODAY'S SPEC: it was 75 in the single-step era. Comparing
        # against the matrix's would give an invented «margin», so it is not compared: the
        # verdict comes from the step and the ceiling is printed as unknown.
        label, ceil, to = "workspace (single step, before matrix)", None, None
    elif name == "race-root":
        label, ceil, to = "race-root", CEIL_R, TO_R
    else:
        continue
    # ⛔ A JOB THAT HAS NOT FINISHED IS NOT A JOB THAT DID NOT MEASURE. Whoever watches the act is going to
    # run this MID-RUN, and reading «NOT MEASURED» on a group that is still alive is
    # the reading that makes an act that was going fine stop. It says IN PROGRESS and does not count as
    # death — but neither as green: the run has no verdict yet.
    if j.get("status") != "completed":
        rows.append((label, None, ceil, to, "IN PROGRESS (%s)" % j.get("status"), 0))
        in_progress += 1
        continue
    st = measuring_step(j)
    if st is None:
        rows.append((label, None, ceil, to, "COULD NOT LOOK: no measurement step", 0))
        notmeasured += 1
        bad += 1
        continue
    # Rule 3: the duration is the STEP's.
    dur = mins(st.get("started_at"), st.get("completed_at"))
    v, is_bad = verdict(st, dur, ceil if ceil is not None else 10**9)
    # Rule 1: the skipped ones AFTER a death are counted; they are not «passed».
    #
    # ⛔ And «after a death» is the half that was missing, measured on the hosted
    # run: six of the seven groups carry `task test:cloud` SKIPPED because its `if:`
    # only matches in one — it is a deliberate conditional, not a casualty. Counting it put «+1 step
    # not measured» on green rows and dirtied exactly the table that is read to decide.
    skipped_count = 0
    if is_bad:
        seen_step = False
        for s in j.get("steps", []):
            if s is st:
                seen_step = True
                continue
            if seen_step and s.get("conclusion") == "skipped" and not s.get("name", "").startswith("Post "):
                skipped_count += 1
    rows.append((label, dur, ceil, to, v, skipped_count))
    if is_bad:
        bad += 1
    notmeasured += skipped_count

print("group                          | dur    | limit | margin | %limit | verdict")
print("-------------------------------+--------+-------+--------+--------+------------------------------")
for label, dur, ceil, to, v, skipped_n in rows:
    if dur is None or ceil is None:
        d_ = "  —" if dur is None else "%5.1fm" % dur
        c_ = "  —" if ceil is None else "%5d" % ceil
        note = "" if ceil is not None else "  (the limit for that period is absent from the current specification)"
        print("%-30s | %-6s | %5s | %-6s | %-6s | %s%s" % (label[:30], d_, c_, "  —", "  —", v, note))
        continue
    marg = ceil - dur
    pct = 100.0 * dur / ceil
    extra = "" if skipped_n == 0 else "  (+%d SKIPPED step(s) = not measured)" % skipped_n
    print("%-30s | %5.1fm | %5d | %5.1fm | %5.1f%% | %s%s" % (label[:30], dur, ceil, marg, pct, v, extra))

print()
print("limits read from %s: groups step %dm / go %dm · root step %dm / go %dm"
      % (sys.argv[2], CEIL_G, TO_G, CEIL_R, TO_R))

# ── race-root: what the .jsonl says and no other source does ──────────────────
if jsonl:
    try:
        ev = [json.loads(l) for l in open(jsonl, encoding="utf-8") if l.strip()]
    except Exception as e:                                    # noqa: BLE001
        ev = []
        print("warning: could not read %s (%s)" % (jsonl, e))
    if ev:
        # ⛔ THE FIRST EVENT IS THE FIGURE THAT WAS MISSING FOR THE CLOCK ACCOUNT: Go's
        # `-timeout` starts AFTER compiling with -race, so the gap between
        # the start of the step and the first test that runs IS the compilation. Without this, the
        # ceiling's margin is chosen by eye.
        root_rows = [r for r in rows if r[0] == "race-root"]
        t0 = None
        for j in jobs:
            if j.get("name") == "race-root":
                st = measuring_step(j)
                t0 = when((st or {}).get("started_at"))
        # ⛔ And the timestamp is normalized carefully: `go test -json` emits
        # `2026-08-31T10:22:00.123456789Z`, but it also emits it WITHOUT a fraction. Splitting at
        # the dot and appending a bare «Z» produced `...00ZZ` in the second case and the parse
        # failed silently, leaving the compilation figure out of the report — which is
        # exactly the number this block exists for.
        raw = ev[0].get("Time", "")
        norm = re.sub(r"\.[0-9]+Z?$", "", raw).rstrip("Z")
        first = when(norm + "Z") if norm else None
        if t0 and first:
            print("race-root: first test event %.1f min after the step started "
                  "⇒ COMPILATION with -race ~%.1f min (the previously omitted term in "
                  "limit = -timeout + compilation + margin)" % ((first - t0).total_seconds() / 60.0,
                                                                (first - t0).total_seconds() / 60.0))
        slowest = sorted((e for e in ev if e.get("Action") in ("pass", "fail") and e.get("Test")
                         and e.get("Elapsed") is not None),
                        key=lambda e: -e["Elapsed"])[:10]
        if slowest:
            print("race-root: the 10 slowest tests (for partitioning with -run):")
            for e in slowest:
                print("    %8.1fs  %s" % (e["Elapsed"], e["Test"]))
    else:
        print("race-root: the .jsonl contains no readable events — nothing is inferred from it")
else:
    print("race-root: no .jsonl (artifact missing or step stopped before upload). "
          "Compilation time is NOT inferred from another source.")

print()
# A death is decisive even if live jobs remain: there is no need to wait to know that that
# run is no longer any use for the gate.
if bad:
    print("race-full-report: %d job(s) NOT passing; %d step(s) not measured%s. This run is NOT "
          "evidence for the release gate."
          % (bad, notmeasured, "; %d still IN PROGRESS" % in_progress if in_progress else ""), file=sys.stderr)
    sys.exit(1)
if in_progress:
    print("race-full-report: NO VERDICT YET — %d of %d job(s) remain IN PROGRESS. Completed "
          "jobs passed. This run is not yet passing: check again when it finishes."
          % (in_progress, len(rows)), file=sys.stderr)
    sys.exit(2)
print("race-full-report: CLEAN — %d job(s), all STEPS passing, 0 unmeasured steps." % len(rows))
PY
