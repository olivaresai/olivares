#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md
#
# check-ci-history-depth.sh — a gate that needs HISTORY cannot run in a SHALLOW clone.
#
# ⛔ WHY IT EXISTS, and it is a measurement of 2026-08-27, not a precaution. The `control-plane` job, one
#    of the FOUR REQUIRED contexts of `main`'s protection, went red in the step
#    `add-on sets still derive from today's canon`. It was neither the gate nor the code:
#
#        check-alc-ver-programs-prep: COULD NOT LOOK — derived baseline is not exactly one commit identity
#        task: Failed to run task "lint:addon-sets": exit status 2
#
#    That script derives its base with `git log --follow --diff-filter=A --format=%P` and demands ONE SHA of
#    40 hex. `actions/checkout` clones SHALLOW by default, so that history does not exist, the
#    string comes out empty and the gate gives the THIRD ANSWER: could not look. Proved
#    by cloning the repository both ways:
#
#        --depth 1  ->  ''                                          -> exit 2
#        full       ->  '9c02e0094c3d21fcde626a2f8d3608d92f4afcda'  -> green
#
# ⛔ AND WHAT MADE IT INTERMITTENT, which is why a GATE is needed and not only the fix:
#    `actions/checkout` does NOT delete the clone between jobs on a self-hosted runner. Sometimes the history
#    was still there from an earlier run and the gate passed. **The verdict depended on the RESIDUE of the
#    box**, and a failure that depends on residue cannot be reproduced, cannot be diagnosed and comes back.
#
#    Fixing today's checkout does not stop someone tomorrow from adding another script with a historical derivation
#    to a shallow job. That is what this gate watches.
#
# What it does, exactly: for each script in scripts/ that derives from deep history, it looks for which
# task invokes it, which job of .github/workflows/ runs that task, and demands that that
# job's `checkout` bring `fetch-depth: 0`.
#
# Exits: 0 = clean · 1 = a broken pair · 2 = COULD NOT LOOK.
set -uo pipefail

ROOT="${OLIVARES_ROOT:-$(git rev-parse --show-toplevel 2>/dev/null || echo "")}"
[ -n "$ROOT" ] || { echo "check-ci-history-depth: ⛔ COULD NOT CHECK: outside a repository." >&2; exit 2; }
cd "$ROOT" || { echo "check-ci-history-depth: ⛔ COULD NOT CHECK: cannot enter $ROOT." >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "check-ci-history-depth: ⛔ COULD NOT CHECK: python3 is not installed." >&2; exit 2; }

TASKFILE="${OLIVARES_CIHD_TASKFILE:-Taskfile.yml}"
WFDIR="${OLIVARES_CIHD_WFDIR:-.github/workflows}"
SCRIPTSDIR="${OLIVARES_CIHD_SCRIPTS:-scripts}"
# The kept list (scripts/kept-checks.sh runs each line in the job that calls it). A fixture that names its own Taskfile
# names its own list too, or has none.
if [ -n "${OLIVARES_CIHD_TASKFILE:-}" ]; then KEPT="${OLIVARES_CIHD_KEPT:-}"; else KEPT="${OLIVARES_CIHD_KEPT:-ci/kept-checks.txt}"; fi
[ -z "$KEPT" ] || [ -r "$KEPT" ] || { echo "check-ci-history-depth: ⛔ COULD NOT CHECK: cannot read $KEPT." >&2; exit 2; }
[ -r "$TASKFILE" ] || { echo "check-ci-history-depth: ⛔ COULD NOT CHECK: cannot read $TASKFILE." >&2; exit 2; }
[ -d "$WFDIR" ]    || { echo "check-ci-history-depth: ⛔ COULD NOT CHECK: missing $WFDIR." >&2; exit 2; }
[ -d "$SCRIPTSDIR" ] || { echo "check-ci-history-depth: ⛔ COULD NOT CHECK: missing $SCRIPTSDIR." >&2; exit 2; }

python3 - "$TASKFILE" "$WFDIR" "$SCRIPTSDIR" "$KEPT" <<'PY'
import os, re, sys, glob
taskfile, wfdir, scriptsdir, keptfile = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4]

def cannot(msg):
    print(f"check-ci-history-depth: ⛔ COULD NOT CHECK: {msg}", file=sys.stderr); sys.exit(2)

try:
    import yaml
except Exception:
    cannot("cannot import yaml to read the workflows")

# 1 · scripts that derive from deep history
#
# ⛔ WIDENED ON 2026-08-29, AND NOT OUT OF PRECAUTION: A MUTANT OF MINE SURVIVED THIS
#    PATTERN. When adding the `hook-only-legs` job to mainline-ci I removed its `fetch-depth: 0` to watch
#    this gate turn red, and it came out CLEAN. `check-overlay-pin-no-regress.sh:115` derives with
#    `git("rev-list", "--count", f"{pin58}..{ovl_pin}", cwd=hub_dir)`: a two-dot RANGE
#    between two objects that a shallow clone does not have. At `--depth 1` that count fails and the
#    script gives the third answer (exit 2), which is exactly the failure of 08-27 with
#    another command.
#
#    The old pattern only knew `git log` with `--follow` or `--diff-filter=A`, which are the two
#    forms of the case that motivated it. A gate says what its DISCOVERY MECHANISM reaches,
#    not what its name promises: this one discovered by ONE form and certified over all of them.
#
#    THE ASYMMETRY THAT MAKES THIS WIDENING CHEAP, declared because it decides whether a false
#    positive matters: this gate can only ask for MORE history, never less. A false positive
#    (classifying as «deep» a derivation that is not) costs a job bringing the whole
#    history in its checkout: seconds of network. A false NEGATIVE costs a whole job
#    dead with exit 2 and a diagnosis that points at the gate instead of the clone. ⇒ when in doubt, the
#    pattern is widened, and that is why the right way to be wrong here is toward excess.
#    What CANNOT be done is widening it without measuring: that turns a precaution into other people's reds,
#    and that is why the measurement below goes BEFORE the change and not after.
#
# ⛔ WHAT THIS DETECTOR DOES **NOT** SEE, declared after the `sol max` cross-check of 2026-08-29 (H-01),
#    because the gate's name promises a larger class than its mechanism. A gate says what its
#    DISCOVERY MECHANISM reaches, and the one here is a REGEX over the body of each `.sh`
#    plus a search of the basename in the Taskfile plus a textual `task X` invocation in the
#    workflow. From that come the two lists below. Neither is closed by this change.
#
#    FALSE POSITIVES (classifies too much; the cost is one extra full checkout):
#      · comments, heredocs and fixtures count as execution: this very script and its battery
#        are among the 13 because of the EXAMPLES in their comments;
#      · the PROVENANCE of the repository is lost: check-hub-web-fidelity.sh counts in a sibling
#        clone and check-submodule-pin-distance.sh in `$HUB`, and the checkout depth of
#        THIS repository does not fix that of those;
#      · it is enough for the basename to appear in the `desc:` of a task that runs SOMETHING ELSE;
#      · `..` counts even in prose, if it falls after `log` or `rev-list` on the same line.
#
#    FALSE NEGATIVES (the expensive ones: a job dies with exit 2 and the diagnosis points here):
#      · it only walks `*.sh`: Python, Go, JS, composite actions and inline workflow commands
#        are left out;
#      · it only knows `--follow`, `--diff-filter=A` and `..`: `merge-base`, `cat-file`, `show`,
#        `diff BASE...HEAD`, `blame`, `describe`, `rev-parse HEAD~N` and `rev-list --all` are not seen
#        (a real example that combines four of them: scripts/check-baseline-shrink.sh:38-66);
#      · the regex does not cross line breaks, so a split command escapes;
#      · the cross with the workflow only recognizes a DIRECT `task X`: no `deps:`, no `cmds: - task:`,
#        no `task -x X`, and no bare `bash scripts/foo.sh`;
#      · any checkout with `fetch-depth: 0` in the job satisfies the gate, even if it is of ANOTHER
#        repository, lives in another `path` or happens AFTER the command that needs the history.
#
#    And the BATTERY covers `log --follow/--diff-filter=A`, `rev-list A..B`, no depth,
#    depth 1, depth 0 and read failures. It does NOT cover any of the classes
#    above. ⇒ «it is already fixed» is true for the `rev-list A..B` mutant and **NOT** for the
#    class that the gate's name suggests. It is said here instead of left implicit, because a
#    gate that certifies more than it looks at is the exact failure form that this file exists
#    to correct.
#
#    MEASURED BEFORE CHANGING IT, because widening a probe can manufacture other people's reds:
#      old pattern ....  4 scripts ·  5 tasks ·  1 CI job · CLEAN
#      new pattern .... 13 scripts · 16 tasks ·  2 CI jobs · CLEAN
#    The nine that come in (check-overlay-pin-no-regress, check-c02-70-no-land-snapshot,
#    check-c02-hold-key-until-producer, check-c03-76-no-land-snapshot, check-hub-web-fidelity,
#    check-submodule-pin-distance, hub-hygiene, rebase-web-branch, report-orphan-branches) do NOT
#    produce a single finding today: the tree was already fine, what was missing was the guard.
DEEP = re.compile(r"git\b[^\n]*\b(log|rev-list)\b[^\n]*(--follow|--diff-filter=A|\.\.)")
deep_scripts = set()
for path in sorted(glob.glob(os.path.join(scriptsdir, "**", "*.sh"), recursive=True)):
    try:
        body = open(path, encoding="utf-8", errors="replace").read()
    except OSError as e:
        cannot(f"cannot read {path}: {e}")
    if DEEP.search(body):
        deep_scripts.add(os.path.basename(path))
if not deep_scripts:
    cannot("no scripts derive values from history; the pattern changed and an empty scan would give a false pass")

# 2 · tasks that invoke each one
try:
    tf = open(taskfile, encoding="utf-8", errors="replace").read().split("\n")
except OSError as e:
    cannot(f"cannot read {taskfile}: {e}")
task_re = re.compile(r"^  ([A-Za-z0-9:_.-]+):\s*$")
tasks_needing = {}
cur = None
for line in tf:
    m = task_re.match(line)
    if m:
        cur = m.group(1)
    elif cur:
        for s in deep_scripts:
            if s in line:
                tasks_needing.setdefault(cur, set()).add(s)
# A line of the kept list is run by the job that runs scripts/kept-checks.sh: a name is that task, a name and a tab are
# a check whose command is the rest of the line, and a command that calls a history script needs history too.
kept_runs = []
if keptfile:
    try:
        kept_lines = open(keptfile, encoding="utf-8", errors="replace").read().split("\n")
    except OSError as e:
        cannot(f"cannot read {keptfile}: {e}")
    for line in kept_lines:
        if not line.strip() or line.startswith("#"):
            continue
        name, _, cmd = line.partition("\t")
        kept_runs.append("task " + name)
        for s in deep_scripts:
            if s in cmd:
                tasks_needing.setdefault(name, set()).add(s)
if not tasks_needing:
    cannot("no tasks invoke these scripts; the Taskfile structure changed")

# 3 · jobs that run those tasks, and their fetch-depth
findings = []
checked = 0
for wf in sorted(glob.glob(os.path.join(wfdir, "*.yml")) + glob.glob(os.path.join(wfdir, "*.yaml"))):
    try:
        doc = yaml.safe_load(open(wf, encoding="utf-8", errors="replace"))
    except Exception as e:
        cannot(f"{wf} cannot be parsed as YAML: {e}")
    if not isinstance(doc, dict):
        continue
    for jobname, job in (doc.get("jobs") or {}).items():
        if not isinstance(job, dict):
            continue
        steps = job.get("steps") or []
        if not isinstance(steps, list):
            continue
        runs = " \n".join(str(s.get("run", "")) for s in steps if isinstance(s, dict))
        if "scripts/kept-checks.sh" in runs:
            runs += " \n" + "\n".join(kept_runs)
        needed = {t: v for t, v in tasks_needing.items()
                  if re.search(r"(?<![A-Za-z0-9:_.-])task\s+" + re.escape(t) + r"(?![A-Za-z0-9:_.-])", runs)}
        if not needed:
            continue
        checked += 1
        depths = [s.get("with", {}).get("fetch-depth")
                  for s in steps
                  if isinstance(s, dict) and "checkout" in str(s.get("uses", ""))]
        if not depths:
            findings.append((wf, jobname, sorted(needed), "no hace checkout"))
        elif not any(str(d) == "0" for d in depths):
            findings.append((wf, jobname, sorted(needed), f"fetch-depth={depths}"))

if checked == 0:
    cannot("no CI job runs these tasks; the cross-check measured nothing and cannot report a clean result")

if findings:
    for wf, job, tasks, why in findings:
        print(f"check-ci-history-depth: ⛔ {wf} job '{job}' runs {', '.join(tasks)}, which derives values from "
              f"deep history, and its checkout {why}.")
        print( "             In a shallow clone, that derivation is empty and the check returns")
        print( "             exit 2 (could not check), failing the entire job. Add")
        print( "             `fetch-depth: 0` to that job's checkout.")
    sys.exit(1)

print(f"check-ci-history-depth: CLEAN — {len(deep_scripts)} script(s) deriving values from history, "
      f"{len(tasks_needing)} task(s), {checked} CI job(s) running them, all with fetch-depth: 0.")
PY
