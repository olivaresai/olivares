#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-ci-inner-timeouts.sh — an INNER timer that cannot fire before the step limit
# creates a fail-closed branch that is UNREACHABLE BY CONSTRUCTION.
#
# MEASURED FAILURE: on 2026-08-30, candidate 3's `secrets` job (run 33299071121)
# failed because GitHub killed the `gitleaks` step at its **60 min** `timeout-minutes`,
# BEFORE the inner timer — `timeout --signal=TERM --kill-after=60s 80m` — could return
# 124/137 and let the script report «2 · COULD NOT CHECK: the scan exceeds the time limit».
# The script has an honest failure branch that **nobody can reach**: 60 < 80 + 1.
#
# `lint:ci-timeout-arithmetic` compares the JOB limit with the SUM of its steps. It does not
# look INSIDE a `run:`, so this class is invisible to it: two gates answer different questions.
#
# TWO FORMS; the second is more common in this tree:
#   · `timeout [flags] <dur> …` — the coreutils timer (with its `--kill-after`)
#   · `-timeout <dur>` / `--timeout=<dur>` — another command's INTERNAL timer (`go test`, `kubectl`)
#   · `-test.timeout <dur>` — the SAME timer when invoking a compiled test BINARY instead of
#     `go test`. Added on 2026-09-12: separating compilation and execution in `test:race-hot:hot`
#     makes the step execute the binary, whose timer is spelled `-test.timeout`. This script
#     stopped seeing it: 17 timers before the change, 16 after. With the step limit lowered to
#     the inner timer's 15m, it answered «clean», exit 0. The dot in `test.` did not match
#     `--?timeout`, leaving the very execution path this invariant protects unguarded.
# Both forms promise a diagnostic — a panic with its stack or «context deadline exceeded» —
# that only appears if the process has time to produce it.
#
# The EFFECTIVE LIMIT is the step's limit, else the job's, else 360 (GitHub's default).
# Required: limit ≥ inner timer + kill-after + margin (`OLIVARES_INNER_MARGEN`, default 1 min).
#
# DECLARED LIMITS, MEASURED FOR EACH FORM on 2026-08-30 with one fixture per form:
# a gate that promises more than it measures is worse than having none.
#   SEES `-timeout=45m` (with `=`) · SEES `GOFLAGS=-timeout=45m go test …`
#   SEES `timeout 7200 …` (no unit means SECONDS: 7200 s = 120 min)
#   SEES flags with a separate value (`timeout --signal TERM 10m`)
#   SEES a timer INSIDE a task invoked by the step (`task test:race-hot:modules`):
#        follows `task <name>` into the Taskfile and through its `deps:` and `cmds: - task:`,
#        in ONE cycle-safe pass. The finding NAMES the task that contains the timer.
#
# UNTIL 2026-08-30 THIS BLOCK CLAIMED THE OPPOSITE: it said a timer inside a task was
# invisible and required another gate. Both statements were true when written and FALSE
# once task traversal existed. A header that promises LESS than the code does is as
# misleading as one that promises more: a reader would think the existing gate still
# needed to be written.
#
# The original blind-spot measurement explains why traversal was added: **11 of 738** tasks
# have inner timers, and **71 of 282** `run:` steps delegate to `task`. Traversal raises the
# number of evaluated timers from **9 to 19**. The motivating case: candidate 3's `race-modules`
# died with `panic: test timed out after 2h30m0s`, its 150m timer under a 210 limit.
# That relationship was CORRECT, but nobody was measuring it.
#
# STILL OUT OF SCOPE: scripts invoked by tasks. If a task invokes `bash scripts/x.sh`
# and the timer lives inside that script, this gate cannot see it. That additional level
# is an explicit limitation.
#
# rc 0 clean · 1 findings · 2 COULD NOT CHECK (missing python3/PyYAML, missing directory, or
# fewer readable workflows than the minimum: with zero, «all fit» would be vacuously true).
set -uo pipefail
ROOT="${OLIVARES_ROOT:-$(git rev-parse --show-toplevel 2>/dev/null || echo "")}"
[ -n "$ROOT" ] || { echo "check-ci-inner-timeouts: ⛔ COULD NOT CHECK: outside a repository." >&2; exit 2; }
cd "$ROOT" || { echo "check-ci-inner-timeouts: ⛔ COULD NOT CHECK: cannot enter $ROOT." >&2; exit 2; }
WFDIR="${OLIVARES_INNER_WFDIR:-.github/workflows}"
[ -d "$WFDIR" ] || { echo "check-ci-inner-timeouts: ⛔ COULD NOT CHECK: missing $WFDIR." >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "check-ci-inner-timeouts: ⛔ COULD NOT CHECK: python3 is not installed." >&2; exit 2; }
[ "$#" -eq 0 ] || { echo "check-ci-inner-timeouts: ⛔ arguments are not supported; use OLIVARES_INNER_WFDIR." >&2; exit 2; }

python3 - "$WFDIR" "${OLIVARES_INNER_MIN:-3}" "${OLIVARES_INNER_MARGEN:-1}" <<'PY'
import glob, os, re, sys
try:
    import yaml
except Exception as e:
    print(f"check-ci-inner-timeouts: ⛔ COULD NOT CHECK: PyYAML is not installed ({e})", file=sys.stderr); sys.exit(2)

wfdir, minimum_n, margen = sys.argv[1], int(sys.argv[2]), float(sys.argv[3])
U = {'s': 1/60, 'm': 1, 'h': 60, 'd': 1440}

def dur(tok):
    # REMOVE QUOTES. After substitution, `timeout "$INNER_TIMEOUT" …` becomes `timeout "10m"`.
    # Without this, the quoted token does not match a duration, the timer becomes invisible,
    # and the step appears clean without being measured.
    tok = tok.strip('"\'')
    m = re.fullmatch(r'(\d+)([smhd]?)', tok)
    if not m: return None
    return float(m.group(1)) * U[m.group(2) or 's']

def resolve_env(d, j, s):
    """Effective step env: workflow < job < step. STATIC values only."""
    e = {}
    for cap in (d.get('env') or {}, j.get('env') or {}, s.get('env') or {}):
        for k, v in cap.items():
            if isinstance(v, (str, int, float)): e[str(k)] = str(v)
    return e

def substitute(run, env):
    """Replace $VAR and ${VAR} with their STATIC values. Return (text, unresolved)."""
    pend = set()
    def rep(m):
        task_ref = m.group(1) or m.group(2)
        if task_ref in env: return env[task_ref]
        pend.add(task_ref); return m.group(0)
    txt = re.sub(r'\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)', rep, run)
    return txt, pend

def timers(run):
    """Return [(description, minutes, kill_after_min)] for each inner timer in the block."""
    out = []
    # Form 1 · timeout(1): SKIP flags; the duration is the first token that is not a flag.
    # Otherwise `--kill-after=60s 80m` is read as «60 s», mistaking kill-after for the timer.
    # SOME FLAGS CONSUME THE NEXT TOKEN. `timeout --signal TERM 10m` (with a SEPARATE value,
    # not `--signal=TERM`) broke the previous version: `TERM` is not a duration, so the loop
    # stopped there and the timer became INVISIBLE, reporting CLEAN for a step that would not fit.
    TAKES_VALUE = {'-s', '--signal', '-k', '--kill-after'}
    for m in re.finditer(r'(?<![\w./-])timeout\b([^\n]*)', run):
        toks, D, K, skip_next = m.group(1).split(), None, 0.0, False
        for i, t in enumerate(toks):
            if skip_next:
                skip_next = False
                if toks[i-1] in ('-k', '--kill-after'): K = dur(t) or 0.0
                continue
            if t.startswith('-'):
                k = re.search(r'--kill-after=(\d+[smhd]?)|(?:^|,)-k=(\d+[smhd]?)', t)
                if k: K = dur(k.group(1) or k.group(2)) or 0.0
                if t in TAKES_VALUE: skip_next = True
                continue
            # A duration starting with `$` or `${{` is the unreadable TIMER, not an arbitrary token.
            # Return it as D=None so the caller reports «could not check».
            # `$VAR` (shell) and `{{.VAR}}` (go-task template) are BOTH unreadable duration forms.
            # Checking only the first silently admitted Taskfile timers.
            if t.strip('"\'').startswith('$') or t.strip('"\'').startswith('{{'):
                out.append((f"timeout … {t}", None, K)); D = None; break
            D = dur(t)
            if D is None: continue   # a non-duration token does not end the search
            break
        if D is not None: out.append((f"timeout {toks[0] if toks else ''} …".strip(), D, K))
    # Form 2 · another command's INTERNAL timer
    for m in re.finditer(r'(?<![\w-])(--?(?:test\.)?timeout[= ])(\S+)', run):
        val = m.group(2)
        if val.startswith('$') or val.startswith('{{'):
            out.append((m.group(0).strip(), None, 0.0)); continue
        D = dur(val)
        if D is not None: out.append((m.group(0).strip(), D, 0.0))
    return out

# ── THE TIMER ONE LEVEL DEEPER ────────────────────────────────────────────────────────────────
# The declared blind spot: `task test:race-hot:modules` carries its timer inside the Taskfile,
# not the `run:` block. There is a measured case: candidate 3's `race-modules` died with
# `panic: test timed out after 2h30m0s`, its 150m timer firing under a 210 limit. The relationship
# was CORRECT and **nobody was measuring it**. Lowering the limit or raising `-timeout`
# would break it without this gate noticing.
TASKS = {}
try:
    # The Taskfile is injectable to keep the suite HERMETIC. Otherwise its fixtures would read
    # the REAL Taskfile of 741 tasks, making results depend on unrelated edits.
    _tf = yaml.safe_load(open(os.environ.get('OLIVARES_INNER_TASKFILE', 'Taskfile.yml'), encoding='utf-8'))
    TASKS = (_tf.get('tasks') or {}) if isinstance(_tf, dict) else {}
except FileNotFoundError:
    TASKS = {}
except Exception as e:
    print(f"check-ci-inner-timeouts: ⛔ COULD NOT CHECK: Taskfile.yml cannot be parsed ({e})", file=sys.stderr)
    sys.exit(2)

def task_body(task_name, visited=None):
    """Text of the `cmds` for a task_name AND its `deps:`/`cmds: - task:` dependencies.

    ONE cycle-safe pass: `visited` stops recursion, so `a -> b -> a` cannot hang the gate.
    Return (text, missing): missing entries are task_name values absent from the Taskfile.
    Their absence means «could not check», not «no timer»."""
    if visited is None: visited = set()
    if task_name in visited: return "", []
    visited.add(task_name)
    t = TASKS.get(task_name)
    if t is None: return "", [task_name]
    if not isinstance(t, dict): return str(t), []
    chunks, missing_inputs = [], []
    for dep in (t.get('deps') or []):
        n2 = dep.get('task') if isinstance(dep, dict) else dep
        if n2:
            tx, f2 = task_body(str(n2), visited); chunks.append(tx); missing_inputs += f2
    for c in (t.get('cmds') or []):
        if isinstance(c, dict):
            n2 = c.get('task')
            if n2:
                tx, f2 = task_body(str(n2), visited); chunks.append(tx); missing_inputs += f2
        else:
            chunks.append(str(c))
    return "\n".join(chunks), missing_inputs

readable, findings, examined, with_run, unresolved = 0, [], 0, 0, []
for f in sorted(glob.glob(os.path.join(wfdir, '*.yml')) + glob.glob(os.path.join(wfdir, '*.yaml'))):
    try:
        d = yaml.safe_load(open(f, encoding='utf-8'))
    except Exception as e:
        print(f"check-ci-inner-timeouts: ⛔ COULD NOT CHECK: {f} cannot be parsed ({e})", file=sys.stderr); sys.exit(2)
    readable += 1
    for jn, j in (d.get('jobs') or {}).items():
        if not isinstance(j, dict): continue
        for s in (j.get('steps') or []):
            if 'run' not in s: continue
            with_run += 1
            # RESOLVE STATIC `env`; UNRESOLVED VALUES RETURN rc 2, NEVER CLEAN.
            # Previously `timeout "$INNER_TIMEOUT" …` with `env.INNER_TIMEOUT: 10m`, and
            # `GOFLAGS: -timeout=45m` with `go test ./...`, reported «0 timers … clean».
            # An unreadable timer is not one that fits: it means «could not check».
            env = resolve_env(d, j, s)
            text, _ = substitute(str(s['run']), env)
            # Timers hidden in `env` itself (GOFLAGS and similar variables) count too.
            for k, v in env.items():
                if re.search(r'--?(?:test\.)?timeout[= ]\S', v): text += "\n" + v
            # ONLY MARK A VARIABLE UNRESOLVED WHEN IT OCCUPIES THE DURATION POSITION.
            # The first version flagged any step with shell variables — `$RUNNER_TEMP`, `$rc` — even
            # when its timer was literal: three false «could not check» results for readable timers.
            # An excessive «could not check» spends the same credibility as CLEAN without measurement.
            #
            # ── Now follow what the step DELEGATES to `task <name>`. ─────────────────────────────────────
            delegated, missing_inputs, seen_tasks = "", [], []
            # `task` MUST OCCUPY THE COMMAND POSITION. `(?<![\w./-])task\s+(\w+)` matches comment
            # PROSE — «task no longer in PATH», «task that fails», an example `lint:X` — and initially
            # produced **24 false «could not check» results**: the gate could not read 24 steps because
            # it could not find tasks named `no` and `that`. Require the start of a line or a command
            # separator, and discard comment lines.
            for _ln in text.split("\n"):
                if _ln.lstrip().startswith('#'): continue
                for mt in re.finditer(r'(?:^|[;&|]|&&|\|\||\$\()\s*task\s+([A-Za-z][\w:.-]*)', _ln):
                    task_ref = mt.group(1)
                    tx, f2 = task_body(task_ref)
                    if tx: delegated += "\n" + tx; seen_tasks.append(task_ref)
                    missing_inputs += f2
            if missing_inputs:
                unresolved.append((os.path.basename(f), jn, str(s.get('id') or s.get('name','·'))[:34],
                                    "task(s) missing from the Taskfile: " + ", ".join(sorted(set(missing_inputs))[:3])))
                continue
            bad_task = [(d_, task_ref) for task_ref in seen_tasks
                    for d_, D_, K_ in timers(task_body(task_ref)[0]) if D_ is None]
            if bad_task:
                unresolved.append((os.path.basename(f), jn, str(s.get('id') or s.get('name','·'))[:34],
                                    "unreadable timeout in `task %s`: %s" % (bad_task[0][1], bad_task[0][0])))
                continue

            bad_timer = [d_ for d_, D_, K_ in timers(text) if D_ is None]
            if bad_timer:
                unresolved.append((os.path.basename(f), jn, str(s.get('id') or s.get('name','·'))[:34],
                                    "unreadable duration: " + " · ".join(bad_timer[:2])))
                continue
            # Evaluate the delegated timer with the SAME inequality; its description NAMES the task.
            for desc, D, K in timers(text) + [(f"{d_} (inside `task {task_ref}`)", D_, K_)
                                                for task_ref in seen_tasks
                                                for d_, D_, K_ in timers(task_body(task_ref)[0]) if D_ is not None]:
                examined += 1
                techo = s.get('timeout-minutes') or j.get('timeout-minutes') or 360
                exige = D + K + margen
                if float(techo) < exige:
                    findings.append((os.path.basename(f), jn, str(s.get('id') or s.get('name', '·'))[:34],
                                      techo, desc, D, K, exige))

# CLOSE THE FAIL-OPEN: a tree whose workflows are ALL `uses:` has nothing to evaluate.
# Reporting «0 timers fit» for it would mean passing without measurement.
# UNRESOLVED VALUES RETURN 2 FIRST: CLEAN after failing to read a timer would make the
# same false claim. Name the step so it can be fixed without guesswork.
if unresolved:
    print(f"check-ci-inner-timeouts: ⛔ COULD NOT CHECK {len(unresolved)} step(s) with unresolved timeouts:", file=sys.stderr)
    for f_, jn_, sid_, why in unresolved:
        print(f"    {f_} · {jn_} · {sid_} — {why}", file=sys.stderr)
    print("  Specify the duration as a literal, or set the variable to a static value in `env:`.", file=sys.stderr)
    sys.exit(2)

if with_run == 0:
    print(f"check-ci-inner-timeouts: ⛔ COULD NOT CHECK: {readable} readable workflow(s), but no steps with `run:`.", file=sys.stderr)
    sys.exit(2)

if readable < minimum_n:
    print(f"check-ci-inner-timeouts: ⛔ COULD NOT CHECK: {readable} readable workflow(s), minimum {minimum_n}.", file=sys.stderr)
    sys.exit(2)

if findings:
    # REPORT THE NUMBER EXAMINED ON FAILURE TOO. Previously it appeared only in the clean result:
    # with findings, the reader knew WHICH timers failed but not HOW MANY were evaluated.
    # Without a denominator, «3 fail» could mean the gate checked three timers or thirty.
    print(f"check-ci-inner-timeouts: ⛔ {len(findings)} of {examined} inner timeout(s) cannot fire:")
    for f, jn, sid, techo, desc, D, K, exige in findings:
        print(f"    {f} · {jn} · {sid}")
        print(f"      step timeout {techo} min · inner timeout «{desc}» = {D:g} min"
              + (f" + kill-after {K:g} min" if K else "") + f" · requires ≥ {exige:g}")
    print("  The fail-closed branch is unreachable: GitHub kills the step before the inner timeout")
    print("  can report its diagnostic. Raise the step limit or lower the inner timeout; document")
    print("  which limit governs if you change both values.")
    sys.exit(1)
print(f"check-ci-inner-timeouts: CLEAN — {examined} inner timeout(s) fit within their step limits"
      f" ({with_run} step(s) with `run:` in {readable} workflow(s))")
PY
