#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-step-env-closure.sh — refuse a workflow step that CONSUMES a shell variable its own `env:`
# never DEFINES.
#
# ⛔ WHY IT EXISTS: two defects of mine on the same day, both in the release workflow, and no test
# in the repository would have caught either.
#
#   1. `actionlint` rejected `PREFLIGHT_RELEASE_REPO: ${{ needs.preflight.outputs... }}` in a job
#      that does not declare `needs:`. I removed the DEFINITION and left the CONSUMER. With `set -euo pipefail`
#      the guard `[ -n "${PREFLIGHT_RELEASE_REPO:-}" ]` fired on EVERY run: phase 2 of the
#      release died before downloading the evidence, before cosign and before signing.
#   2. Twenty minutes later I moved a verification block to a step that did not derive the anchor
#      that block consumes. Same defect, same session.
#
# WHY `actionlint` IS NOT ENOUGH, which already runs in `lint:actions`: actionlint validates the `${{ }}`
# EXPRESSIONS and catches a nonexistent name when it comes from a CONTEXT (`needs.x`, `inputs.y`). It does not
# look at the body of `run:` as shell, so a shell `${VAR}` consumed in a step whose
# `env:` does not declare it is invisible to it. That is exactly the shape of the two defects.
#
# ⛔ THE HEURISTIC IS NARROW ON PURPOSE, and I got there the long way. My first
# version accused EVERY `${VAR}` without its own `env:`: 41 findings, of which ONE was real. Carrying over what is exported to
# `$GITHUB_ENV` brought it down to 33, and those were still false —`read -r LOPORT
# HIPORT < …` assigns in the same block, and my regex only saw `VAR=` at the start of a line—.
# Telling them apart for real requires PARSING SHELL, which is exactly why `actionlint` does not
# attempt it. A gate that accuses forty innocents for one culprit does not get used: it gets disabled.
#
# The signal that IS precise, and the one that caught my two defects: the variable exists as an
# `env:` key in ANOTHER step of the same file and not in its own. That is not «an undeclared variable»
# —which can be legitimate shell— but the signature of someone having MOVED or REMOVED the definition and left
# the consumer. It is the exact shape of the two failures, and it accuses no one else.
#
# WHAT IT DOES NOT DO, so that its green is not over-cited: it does not see a variable that was never declared
# in any step (that is shell and it does not judge it), it does not resolve job-level or workflow-level `env:`, and it does not
# understand `source`. It is a net over ONE class, not a proof of closure.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DIR="${OLIVARES_WORKFLOWS_DIR:-${ROOT}/.github/workflows}"

[ -d "$DIR" ] || { echo "check-step-env-closure: COULD NOT CHECK: missing $DIR" >&2; exit 2; }

python3 - "$DIR" <<'PY'
import os, re, sys

d = sys.argv[1]
files = sorted(f for f in os.listdir(d) if f.endswith((".yml", ".yaml")))
if not files:
    print("check-step-env-closure: COULD NOT CHECK: %s has no workflows" % d, file=sys.stderr)
    raise SystemExit(2)

broken = 0
checked = 0
for name in files:
    L = open(os.path.join(d, name), encoding="utf-8").read().split("\n")

    # Remove YAML comments, preserving line numbers and scalar data.
    # A hash inside a run scalar can be shell data (for example, a heredoc).
    scalar_indent = None
    scalar_until = -1
    for i, line in enumerate(L):
        if i <= scalar_until or not line.strip():
            continue
        indent = len(line) - len(line.lstrip())
        if scalar_indent is not None and indent < scalar_indent:
            scalar_indent = None
        if scalar_indent is None and line.lstrip().startswith("#"):
            L[i] = ""
            continue
        if scalar_indent is None:
            value = re.match(r'''^\s*(?:[\w-]+|"[^"]+"|'[^']+')\s*:\s*(.*)$''', line)
            if not value:
                L[i] = re.split(r'[ \t]+#', line, maxsplit=1)[0]
                continue
            value_line, value_start, text = i, value.start(1), value.group(1)
            # Tags and anchors can continue before the scalar on later lines.
            while True:
                properties = re.match(r'(?:[&!]\S+(?:\s+|$))*', text)
                value_start += properties.end()
                text = text[properties.end():]
                if text and not text.startswith("#"):
                    break
                L[value_line] = L[value_line][:value_start]
                next_line = next((j for j in range(value_line + 1, len(L))
                                   if L[j].strip() and not L[j].lstrip().startswith("#")), len(L))
                if next_line == len(L):
                    break
                next_start = len(L[next_line]) - len(L[next_line].lstrip())
                if next_start <= indent:
                    break
                for comment_line in range(value_line + 1, next_line):
                    L[comment_line] = ""
                value_line, value_start = next_line, next_start
                text = L[value_line][value_start:]
            if text.startswith(("'", '"')):
                quoted = re.match(r'''(?:"(?:[^"\\]|\\.)*"|'(?:[^']|'')*')''',
                                  "\n".join(L[value_line:])[value_start:], re.S)
                if quoted:
                    scalar_until = value_line + quoted.group().count("\n")
                    end = len(quoted.group().split("\n")[-1])
                    if scalar_until == value_line:
                        end += value_start
                    if re.match(r'\s+#', L[scalar_until][end:]):
                        L[scalar_until] = L[scalar_until][:end]
                continue
            header = re.match(r'^[|>]([1-9+-]*)\s*(#.*)?$', text)
            if header:
                if header.group(2):
                    L[value_line] = L[value_line][:value_start + header.start(2)]
                scalar_until = value_line
                indicator = re.search(r'[1-9]', header.group(1))
                if indicator:
                    scalar_indent = indent + int(indicator.group())
                else:
                    first = next((L[j] for j in range(value_line + 1, len(L)) if L[j].strip()), "")
                    content_indent = len(first) - len(first.lstrip())
                    if content_indent > indent:
                        scalar_indent = content_indent
            else:
                # Shell quotes within a plain YAML scalar do not quote YAML hashes.
                L[value_line] = L[value_line][:value_start] + re.split(r'[ \t]+#', text, maxsplit=1)[0]

    # Every `env:` key that appears ANYWHERE in the file: workflow, job or step.
    # If a name is here, someone declared it at some point as an environment variable.
    declared = set(re.findall(r'^\s*([A-Z_][A-Z0-9_]{2,}):\s', "\n".join(L), re.M))

    # Workflow-level env: (column 0): legitimate for every step in the file. Losing it was my
    # second massive false positive — fifteen accused that were perfectly declared.
    workflow_wide = set()
    for i, l in enumerate(L):
        if re.match(r'^env:\s*$', l):
            j = i + 1
            while j < len(L) and (not L[j].strip() or L[j].startswith("  ")):
                mm = re.match(r'\s+([A-Z_][A-Z0-9_]*):', L[j])
                if mm:
                    workflow_wide.add(mm.group(1))
                j += 1

    jobs = [i for i, l in enumerate(L) if re.match(r'^  [a-z][a-z0-9_-]*:\s*$', l)]
    jobs.append(len(L))
    for ja, jb in zip(jobs, jobs[1:]):
        # what an earlier step of THIS job left in $GITHUB_ENV is still available afterwards
        exported = set()
        # job-level env:
        job_body = "\n".join(L[ja:jb])
        job_level = set()
        m = re.search(r'^    env:\s*$', job_body, re.M)
        if m:
            after = job_body[m.end():].split("\n")
            for l in after:
                if l.strip() and not l.startswith("      "):
                    break
                mm = re.match(r'\s*([A-Z_][A-Z0-9_]*):', l)
                if mm:
                    job_level.add(mm.group(1))

        steps = [i for i in range(ja, jb) if re.match(r'^\s*- name:', L[i])]
        steps.append(jb)
        for a, b in zip(steps, steps[1:]):
            body = "\n".join(L[a:b])
            checked += 1
            own = set(re.findall(r'^\s*([A-Z_][A-Z0-9_]*):\s', body, re.M))
            for var in sorted(set(re.findall(r'\$\{([A-Z_][A-Z0-9_]{2,})[:}]', body))):
                if var in own or var in job_level or var in workflow_wide or var in exported:
                    continue
                # THE SIGNAL: declared as env: elsewhere in the file, but not here.
                if var not in declared:
                    continue
                lineno = next((k for k in range(a, b) if "${" + var in L[k]), a) + 1
                step = next((L[k].strip()[8:60] for k in range(a, b) if L[k].lstrip().startswith("- name:")), "?")
                print("check-step-env-closure: %s:%d: '%s' is consumed here, but its env: is in another step — step: %s"
                      % (name, lineno, var, step), file=sys.stderr)
                broken += 1
            if "GITHUB_ENV" in body:
                for mm in re.finditer(r'([A-Z_][A-Z0-9_]*)=', body):
                    exported.add(mm.group(1))

if broken:
    print("check-step-env-closure: ⛔ %d consumer(s) defined in another step (%d checked)"
          % (broken, checked), file=sys.stderr)
    raise SystemExit(1)
print("check-step-env-closure: CLEAN — %d step(s) checked, no misplaced definitions" % checked)
PY
