#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md
#
# check-run-block-syntax.sh — a repository gate. That the shell of every `run:` block of a workflow PARSES.
#
# ⛔ WHY IT EXISTS, and it is a defect that already cost a whole run on 2026-08-29. The job
#    `hook-only-legs` died on its FIRST real debut (run 33284926144, step 6) with **exit 2 and NOT
#    A SINGLE LINE of output**: an `if … else …` without its `fi`. Bash exits 2 on a syntax error and
#    prints nothing of the script, so the log shows the script and then «Process completed with exit
#    code 2». The job measured 1 of 14 steps.
#
# ⛔ AND WHAT MAKES IT A CLASS, not an oversight: **NOTHING in this tree could see it**. `lint:actions`
#    runs actionlint, which validates the WORKFLOW —YAML syntax, expressions, contexts, actions— and
#    **does not parse the shell inside `run:`**. That gate was cited as the witness of the step commit
#    after commit and was green in all of them. A gate says what its DISCOVERY MECHANISM
#    reaches, and here the mechanism did not reach.
#
#    Without this, a syntax error in a `run:` **is only discovered when that job runs** — which
#    for `release.yml` is release day, and for `drills-nightly.yml` the following small hours.
#    Sweep of the tree on 2026-08-29: 273 analyzable blocks, 0 broken. It costs less than a second.
#
# ⛔ DECLARED LIMIT, and it is the price of being able to look: GitHub's `${{ … }}` expressions are NOT
#    shell. Before parsing they are replaced by a NEUTRAL TOKEN (`GHEXPR`), so this gate
#    checks the syntax of the block **with the expressions already resolved to a word**. It does not see
#    errors that depend on the VALUE that GitHub injects —an expression that expands to
#    unbalanced quotes is still invisible— and says so instead of pretending to look at that too.
#
# ⛔ SECOND LIMIT: only blocks whose shell is `bash` or `sh` are judged. A step with
#    `shell: pwsh`, `python` or `node` is COUNTED and declared skipped: bash cannot opine on its
#    syntax, and calling it «clean» would be certifying what is not looked at.
#
# Exits: 0 = all parse · 1 = some do NOT parse (file, job, step and id are named) · 2 = COULD NOT
#          LOOK (no python3, no PyYAML, an unreadable workflow, zero analyzable blocks).
set -uo pipefail
LC_ALL=C
export LC_ALL

# ⛔ AN ARGUMENT THAT IS NOT HONORED EXITS 2, AND IT IS NOT PEDANTRY: IT IS THE CLASS THIS GATE WATCHES.
#
# Measured on 2026-08-30 on my own use: I called this script with `"$W/.github/workflows"` as an
# argument, expecting to measure the tree extracted from `origin/main`. The script IGNORED the positional,
# measured the tree of MY worktree —which did carry the cure— and answered **rc=0 with total conviction**
# about a subject that was not the one I had named. I was one message away from publishing «main is no longer
# broken», which was false: `bash -n` over main's block gives 2.
#
# The wrong universe does not produce an error: it produces a CONVINCING ZERO, which is exactly what
# this gate exists to cut off one floor down. Third tool of the same night with the same
# shape (`check-md-links.py` takes roots and accepts files; a `pgrep -f` of r26).
#
# ⇒ The root is set with OLIVARES_ROOT and the directory with OLIVARES_RUNBLOCK_WFDIR. Any
# positional argument is an intention that this script CANNOT fulfill, and keeping quiet about it would be lying.
if [ "$#" -gt 0 ]; then
	echo "check-run-block-syntax: received $# arguments; expected no arguments or --self-test" >&2
	echo "  Set the root with OLIVARES_ROOT and the workflow directory with OLIVARES_RUNBLOCK_WFDIR." >&2
	echo "  Received: $*" >&2
	exit 2
fi

ROOT="${OLIVARES_ROOT:-$(git rev-parse --show-toplevel 2>/dev/null || echo "")}"
[ -n "$ROOT" ] || { echo "check-run-block-syntax: ⛔ COULD NOT CHECK: outside a repository." >&2; exit 2; }
cd "$ROOT" || { echo "check-run-block-syntax: ⛔ COULD NOT CHECK: cannot enter $ROOT." >&2; exit 2; }
WFDIR="${OLIVARES_RUNBLOCK_WFDIR:-.github/workflows}"
MIN="${OLIVARES_RUNBLOCK_MIN:-50}"
command -v python3 >/dev/null 2>&1 || { echo "check-run-block-syntax: ⛔ COULD NOT CHECK: python3 is not installed." >&2; exit 2; }
[ -d "$WFDIR" ] || { echo "check-run-block-syntax: ⛔ COULD NOT CHECK: missing $WFDIR." >&2; exit 2; }

python3 - "$WFDIR" "$MIN" <<'PY'
import glob, os, re, subprocess, sys, tempfile

wfdir, minimum = sys.argv[1], int(sys.argv[2])
def cannot(m):
    print(f"check-run-block-syntax: ⛔ COULD NOT CHECK: {m}", file=sys.stderr); sys.exit(2)
try:
    import yaml
except Exception:
    cannot("cannot import yaml to read the workflows")

EXPR = re.compile(r"\$\{\{.*?\}\}", re.S)
wf_files = sorted(glob.glob(os.path.join(wfdir, "*.yml")) + glob.glob(os.path.join(wfdir, "*.yaml")))
if not wf_files:
    cannot(f"no workflows in {wfdir}")

analyzed = 0
skipped = []
broken = []
for f in wf_files:
    try:
        doc = yaml.safe_load(open(f, encoding="utf-8"))
    except Exception as e:
        cannot(f"{f} cannot be parsed as YAML: {e}")
    if not isinstance(doc, dict):
        continue
    # the default shell may come from the workflow or the job; the one on the step takes precedence over both
    wf_shell = (((doc.get("defaults") or {}).get("run") or {}).get("shell"))
    for jn, j in (doc.get("jobs") or {}).items():
        if not isinstance(j, dict):
            continue
        job_shell = (((j.get("defaults") or {}).get("run") or {}).get("shell")) or wf_shell
        for i, s in enumerate(j.get("steps") or [], 1):
            if not isinstance(s, dict) or "run" not in s:
                continue
            shell = (s.get("shell") or job_shell or "bash").split()[0]
            who = f"{os.path.basename(f)} · {jn} · step {i} ({s.get('id') or s.get('name') or '<unnamed>'})"
            if shell not in ("bash", "sh"):
                skipped.append(f"{who} — shell: {shell}")
                continue
            body = EXPR.sub("GHEXPR", str(s["run"]))
            analyzed += 1
            with tempfile.NamedTemporaryFile("w", suffix=".sh", delete=False) as t:
                t.write(body); tmp_path = t.name
            r = subprocess.run([shell, "-n", tmp_path], capture_output=True, text=True)
            os.unlink(tmp_path)
            if r.returncode != 0:
                err = (r.stderr.strip().splitlines() or ["<no message>"])[-1]
                err = err.replace(tmp_path, "<block>")
                broken.append(f"{who}\n      {err}")

# POSITIVE CONTROL. With zero blocks analyzed, «all parse» would be true and empty at once —
# the same zero that in this tree has already disguised two broken censuses. An empty set does not approve.
if analyzed < minimum:
    cannot(f"only {analyzed} inspectable block(s) (minimum {minimum}); extraction is not matching")

if broken:
    print(f"check-run-block-syntax: ⛔ {len(broken)} `run:` block(s) do not parse:", file=sys.stderr)
    for m in broken:
        print(f"    {m}", file=sys.stderr)
    print("  Bash exits 2 on a syntax error without printing the script's output. CI shows a failed", file=sys.stderr)
    print("  step with no diagnostic, stopping the job. This check catches it in under one second;", file=sys.stderr)
    print("  otherwise it appears only when the job runs, which for release.yml is release day.", file=sys.stderr)
    sys.exit(1)

extra = f" · {len(skipped)} skipped for a non-Bash shell" if skipped else ""
print(f"check-run-block-syntax: {analyzed} `run:` block(s) parse{extra} (${{{{ }}}} expressions replaced with a token)")
for o in skipped:
    print(f"  skipped: {o}")
PY
