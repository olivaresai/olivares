#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""check-taskfile-count.py [Taskfile] [ceiling-file] [keep-file]

The Taskfile's task count only falls, and a `X:selftest` task that has a parent task `X` is folded into it.

  * ci/taskfile-ceiling.txt holds ONE number: the most tasks the Taskfile may have. The author of a change that removes tasks
    lowers it to the new count; a change that adds one must raise it in the open, so the review sees the number move.
    Its `#` lines are its history: a raise names each task above the old ceiling, the commit that added it and the approval.
    (the CI audit asks for fewer than 250 tasks: the ceiling is the ratchet toward it.)
  * a task that CALLS a task that does not exist (`- task: X`, `deps: [X, ...]`) is a finding: go-task resolves a call only when the
    caller runs, so `task --list-all` and the shape check do not see it (a fold of selftests left ten of them). A name built with a
    `{{ }}` template cannot be judged and is skipped.
  * a task named `<X>:selftest` whose parent `<X>` exists is a finding, unless ci/taskfile-selftest-keep.txt names it with a
    reason (`task<TAB>reason`): a selftest that a workflow step, a script or a test calls by that name cannot be folded
    without editing the caller, and the keep list says so. A keep entry whose task is gone is stale and is a finding too.

  * every task, and every scripts/check-* and scripts/test-* file, has a caller, or is named with its reason in
    ci/manual-tasks.txt (`name<TAB>reason`: a task a person runs, or a script a Go test, the release or a person runs). A
    caller is a workflow, a composite action, a git hook or a line of ci/kept-checks.txt, and what they reach: a task they
    call (`task X`, `--task X`, `- task: X`, `deps:`, or the name passed to a dispatcher), a scripts/ path they name, and
    so on through each reached task's commands and each reached script's lines outside comments (a mention counts, the
    safe side: a «no caller» is never a guess). scripts/export-public.sh lists paths and calls none. A list line for a name
    that does not exist, or that something now reaches, is stale and a finding. With explicit file arguments this part runs
    only when --root DIR (and --manual FILE, default DIR/ci/manual-tasks.txt) is given.

Reads the flat two-space `tasks:` map by indentation, with no PyYAML (the same stance as taskfile-shape.py: it must be able to
LOOK on a box without the library). Exit 0 clean, 1 finding, 2 could not look (a missing or malformed input, no task at all).
"""
import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
args = sys.argv[1:]
reach_root = manual_file = None
for flag in ("--root", "--manual"):
    if flag in args:
        i = args.index(flag)
        if i + 1 >= len(args):
            print("check-taskfile-count: COULD NOT LOOK: %s needs a value" % flag, file=sys.stderr)
            raise SystemExit(2)
        if flag == "--root":
            reach_root = args[i + 1]
        else:
            manual_file = args[i + 1]
        del args[i:i + 2]
if not args and reach_root is None:
    reach_root = ROOT
taskfile = args[0] if len(args) > 0 else os.path.join(ROOT, "Taskfile.yml")
ceiling_file = args[1] if len(args) > 1 else os.path.join(ROOT, "ci", "taskfile-ceiling.txt")
keep_file = args[2] if len(args) > 2 else os.path.join(ROOT, "ci", "taskfile-selftest-keep.txt")
if reach_root is not None and manual_file is None:
    manual_file = os.path.join(reach_root, "ci", "manual-tasks.txt")


def cannot(msg):
    print("check-taskfile-count: COULD NOT LOOK: " + msg, file=sys.stderr)
    raise SystemExit(2)


try:
    text = open(taskfile, encoding="utf-8").read()
except OSError as exc:
    cannot("cannot read the Taskfile %s (%s)" % (taskfile, exc.strerror))
in_tasks = False
names = []
calls = []  # (caller, callee)
bodies = {}  # task -> the lines of its body
for line in text.split("\n"):
    if in_tasks and names and not re.match(r"^  ([A-Za-z0-9:_.-]+):\s*$", line):
        bodies.setdefault(names[-1], []).append(line)
    if line.startswith("tasks:"):
        in_tasks = True
        continue
    if in_tasks:
        m = re.match(r"^  ([A-Za-z0-9:_.-]+):\s*$", line)
        if m:
            names.append(m.group(1))
            continue
        if not names:
            continue
        m = re.match(r"^\s+(?:- )?task:\s*[\"']?([^\s\"'#]+)", line)
        if m:
            calls.append((names[-1], m.group(1)))
        m = re.match(r"^\s+deps:\s*\[([^\]]*)\]", line)
        if m:
            calls += [(names[-1], d.strip().strip("\"'")) for d in m.group(1).split(",") if d.strip()]
if not names:
    cannot("no task found under `tasks:` in %s (a count of zero must not read as a clean pass)" % taskfile)
try:
    # `#` lines carry the ceiling's history (each raise names its tasks, their commits and the approval); exactly one
    # other line remains, and it is the number.
    numbers = [l.strip() for l in open(ceiling_file, encoding="utf-8").read().split("\n")
               if l.strip() and not l.lstrip().startswith("#")]
    if len(numbers) != 1:
        raise ValueError("not one number")
    ceiling = int(numbers[0])
except (OSError, ValueError):
    cannot("the ceiling file %s is missing or does not hold one number" % ceiling_file)
keep = {}
try:
    for line in open(keep_file, encoding="utf-8").read().split("\n"):
        if not line.strip() or line.startswith("#"):
            continue
        name, _, reason = line.partition("\t")
        if not reason.strip():
            cannot("the keep list names %s without a reason (task<TAB>reason)" % name)
        keep[name] = reason.strip()
except OSError:
    cannot("the keep list %s is missing" % keep_file)

findings = []
if len(names) > ceiling:
    findings.append("the Taskfile has %d tasks, ceiling %d: lower the count or raise %s in the open" % (len(names), ceiling, os.path.basename(ceiling_file)))
have = set(names)
for n in names:
    if n.endswith(":selftest") and n[: -len(":selftest")] in have and n not in keep:
        findings.append("%s has a parent task: fold it into %s as one more cmds line, or name it in %s with the reason" % (n, n[: -len(":selftest")], os.path.basename(keep_file)))
for caller, callee in calls:
    if "{{" not in callee and callee not in have:
        findings.append("%s calls %s, which does not exist: the call fails when %s runs" % (caller, callee, caller))
for n in sorted(keep):
    if n not in have:
        findings.append("stale keep entry %s: no such task any more, remove its line from %s" % (n, os.path.basename(keep_file)))


def executed(lines):
    """The lines of a task body that run: cmds, deps, preconditions and status, comments dropped."""
    out, on = [], False
    for line in lines:
        st = line.strip()
        if re.match(r"^    [a-z_]+:", line):
            on = st.startswith(("cmds:", "deps:", "preconditions:", "status:"))
            if st.startswith("deps:"):
                out.append(line)
            continue
        if on and st and not st.startswith("#"):
            out.append(line)
    return "\n".join(out)


def reachability(root, manual_path):
    """Findings for every task and check/test script no caller reaches and the manual list does not name."""
    # export-closure: absent-by-design scripts/export-public.sh — named, never executed: the pass reads every script it reaches and skips the export's path list
    def read(rel, code=True):
        try:
            with open(os.path.join(root, rel), encoding="utf-8", errors="replace") as fh:
                body = fh.read()
        except OSError:
            return None
        if not code:
            return body
        return "\n".join(l for l in body.split("\n") if not l.lstrip().startswith(("#", "//")) or l.startswith("#!"))

    scripts = set()
    for d, dirs, files in os.walk(os.path.join(root, "scripts")):
        # Python's bytecode cache is written by whatever imported a script (a CI step that ran one before this check
        # does): it is not a script, and its `check-x.cpython-312.pyc` must not read as one nothing reaches.
        dirs[:] = [x for x in dirs if x != "__pycache__"]
        for f in files:
            if not f.endswith((".pyc", ".pyo")):
                scripts.add(os.path.relpath(os.path.join(d, f), root).replace(os.sep, "/"))
    have = set(names)
    exec_text = {n: executed(bodies.get(n, [])) for n in names}
    roots = []
    for d in (".github/workflows", ".githooks"):
        try:
            entries = sorted(os.listdir(os.path.join(root, d)))
        except OSError:
            cannot("cannot list %s under %s" % (d, root))
        roots += ["%s/%s" % (d, f) for f in entries if os.path.isfile(os.path.join(root, d, f))]
    try:
        actions = sorted(os.listdir(os.path.join(root, ".github/actions")))
    except OSError:
        actions = []
    roots += [".github/actions/%s/action.yml" % a for a in actions if os.path.isfile(os.path.join(root, ".github/actions", a, "action.yml"))]
    kept = read("ci/kept-checks.txt", code=False)
    if kept is None:
        cannot("cannot read ci/kept-checks.txt under %s" % root)
    text = []
    for r in roots:
        body = read(r)
        if body is None:
            cannot("cannot read %s" % r)
        text.append(body)
    for line in kept.split("\n"):
        if line.strip() and not line.startswith("#"):
            name, _, cmd = line.partition("\t")
            text.append(cmd if cmd else "task " + name)
    word = re.compile(r"[A-Za-z0-9:_.-]+")
    path = re.compile(r"scripts/[A-Za-z0-9_./-]+")
    sibling = re.compile(r"(?:\$\{?[A-Za-z_]+\}?|\)|\.|\")/([A-Za-z0-9_.-]+\.(?:sh|py|mjs|js))")
    seen_t, seen_s = set(), set()

    def walk(stack):
        while stack:
            walk_one(stack)

    def walk_one(stack):
        chunk = stack.pop()
        found_t = set()
        for m in re.finditer(r"(?:^|[\s;&|(\"'`=-])task\s+((?:-[A-Za-z]+\s+)*(?:[A-Za-z0-9:_.-]+[ \t]*)+)", chunk, re.M):
            found_t.update(w for w in m.group(1).split() if w in have)
        for m in re.finditer(r"task:\s*['\"]?([A-Za-z0-9:_.-]+)", chunk):
            found_t.add(m.group(1))
        for m in re.finditer(r"deps:\s*\[([^\]]*)\]", chunk):
            found_t.update(w.strip().strip("'\"") for w in m.group(1).split(","))
        found_s = set()
        for m in path.finditer(chunk):
            p = m.group(0).rstrip(".,:;)'\"")
            if p in scripts:
                found_s.add(p)
            elif p.rstrip("/").count("/") >= 1 and p.rstrip("/") != "scripts":
                prefix = p.rstrip("/") + "/"
                found_s.update(s for s in scripts if s.startswith(prefix))
        for n in found_t & have - seen_t:
            seen_t.add(n)
            # a dispatcher is handed task names as words (edition-split-gate.sh, hub-only-gate.sh)
            stack.append(exec_text[n] + "\n" + " ".join("task " + w for w in word.findall(exec_text[n]) if w in have))
        for s in found_s - seen_s:
            seen_s.add(s)
            if s == "scripts/export-public.sh":
                continue
            body = read(s)
            if body is None:
                continue
            extra = ["%s/%s" % (os.path.dirname(s), m.group(1)) for m in sibling.finditer(body)]
            stack.append(body + "\n" + "\n".join(extra))
    walk(["\n".join(text)])
    auto_t, auto_s = set(seen_t), set(seen_s)
    manual = {}
    try:
        with open(manual_path, encoding="utf-8") as fh:
            for line in fh.read().split("\n"):
                if not line.strip() or line.startswith("#"):
                    continue
                name, _, reason = line.partition("\t")
                if not reason.strip():
                    cannot("the manual list names %s without a reason (name<TAB>reason)" % name)
                if name in manual:
                    cannot("the manual list names %s twice" % name)
                manual[name] = reason.strip()
    except OSError:
        cannot("the manual list %s is missing" % manual_path)
    # What a listed task runs, a person runs with it: its commands and scripts count as reached.
    walk(["task " + n for n in manual if n in have] + [n for n in manual if n in scripts])
    base = os.path.basename(manual_path)
    out = []
    checks = sorted(s for s in scripts if os.path.basename(s).startswith(("check-", "test-")))
    for n in names:
        if n not in seen_t and n not in manual:
            out.append("%s: no workflow, hook or kept line runs this task: wire it (a line of ci/kept-checks.txt), delete it, "
                       "or name it in %s with the reason a person runs it" % (n, base))
    for s in checks:
        if s not in seen_s and s not in manual:
            out.append("%s: nothing that runs reaches this script: wire it, delete it with its callers' lines, or name it in %s "
                       "with the reason" % (s, base))
    for n in sorted(manual):
        if n not in have and n not in scripts:
            out.append("stale line %s in %s: no such task or script any more" % (n, base))
        elif n in auto_t or n in auto_s:
            out.append("stale line %s in %s: a workflow, hook or kept line reaches it now; remove its line" % (n, base))
    return out, len(manual)


manual_count = None
if reach_root is not None:
    more, manual_count = reachability(reach_root, manual_file)
    findings += more
for f in findings:
    print("check-taskfile-count: " + f, file=sys.stderr)
if findings:
    raise SystemExit(1)
print("check-taskfile-count: %d tasks (ceiling %d), %d selftest tasks kept beside a parent%s" % (
    len(names), ceiling, len(keep), "" if manual_count is None else ", every task and check script reached or among the %d of ci/manual-tasks.txt" % manual_count))
