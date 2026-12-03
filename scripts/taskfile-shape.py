# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Prints the Taskfile tasks whose SHAPE is broken.

Measured on 2026-08-20 on `main`: FOURTEEN tasks had lost their keys.
The YAML still parsed -- which is why nobody saw it -- but SEVEN had as their
value a STRING with the prose and the command glued together, and `task` executes a
string task as a shell command; and NINE kept only `desc:`, so
running them did nothing and exited 0. Nine dead gates that read as green.

Output: one line `CLASS<TAB>task` per finding. With no findings, it prints nothing.

⛔ WHY THERE IS A PATH WITHOUT PyYAML, AND IT IS NOT A CONVENIENCE (2026-08-20, same day).
With `import yaml` as the only route, this file printed `NOPUEDO` as soon as the
library was missing, `check-taskfile-graph.sh` turned that -- correctly -- into
exit 2, and the hook, which fails closed with a reason, **blocked EVERY push from that
container**. Measured on pure `origin/main`, with no local change:

    check-taskfile-graph: COULD NOT LOOK at the shape: NOPUEDO  No module named 'yaml'
    task: Failed to run task "lint:taskfile-graph": exit status 2

And in this container **there is no `pip` in any form** (`pip`, `pip3`,
`python3 -m pip`), so it was not a dependency that a contributor's working copy could resolve.

None of the three pieces misbehaved: the helper warns, the gate refuses and the
hook fails closed. What was missing was for the helper to be able to LOOK without the
library. And it can: this repository's `Taskfile.yml` is a flat map with two
spaces of indentation, and the two classes this script reports are decided with the
indentation and the `key:` shape, without resolving real YAML.

LIMITS OF THE FALLBACK PATH, declared because they cannot be checked here:
  * It is a CONSERVATIVE READING, not a YAML parser. If it finds something it does
    not know how to read -- indentation other than two spaces, a flow-style `tasks:`, an
    anchor or a merge key -- **it does not guess: it prints NOPUEDO** and the gate goes back to
    refusing, which is today's state and never a false green.
  * I have NOT been able to check it against PyYAML in this container, because PyYAML is
    exactly what is missing. It is used ONLY when the library is absent, that is,
    where today there is no answer at all; with PyYAML present the behavior is
    byte for byte what it was before.
"""
import re
import sys

TASKFILE = sys.argv[1]


def via_yaml():
    """The usual path. Returns the list of findings, or None if it cannot."""
    try:
        import yaml
    except Exception:
        return None
    try:
        doc = yaml.safe_load(open(TASKFILE, encoding="utf-8")) or {}
    except Exception as exc:
        print("PARSE\t%s" % str(exc).replace("\n", " ")[:120])
        raise SystemExit(0)
    out = []
    for name, body in (doc.get("tasks") or {}).items():
        if not isinstance(body, dict):
            out.append(("CADENA", name))
        elif not any(k in body for k in ("cmds", "cmd", "deps")):
            out.append(("SINCMD", name))
    return out


TASK_KEY = re.compile(r"^  ([A-Za-z][\w:.\-]*):\s*$")
# ⛔ GAP CLOSED ON 2026-08-20 when reviewing the unblocking. `TASK_KEY` only sees the key
# ALONE on its line, so a string task written ON ONE LINE — `  name: prose …` —
# was not recognized even as a task and the flat reading let it through SILENTLY. And that is
# precisely the DANGEROUS shape: it is the one `task` sends to the shell. Verified by planting
# `lint:probe-string: this is prose - bash …`: with PyYAML it came out CADENA and without PyYAML nothing
# came out. With this second expression, both paths agree.
TASK_KEY_INLINE = re.compile(r"^  ([A-Za-z][\w:.\-]*):[ \t]+\S")
CHILD_KEY = re.compile(r"^    ([A-Za-z][\w.\-]*):")
EXECUTABLE_KEYS = ("cmds", "cmd", "deps")


def via_indentation():
    """Conservative reading without PyYAML. Returns findings, or None if it does not trust itself."""
    try:
        lines = open(TASKFILE, encoding="utf-8").read().split("\n")
    except Exception as exc:
        print("PARSE\t%s" % str(exc).replace("\n", " ")[:120])
        raise SystemExit(0)

    # Shapes that this reading does NOT know how to decide. Faced with any, it refuses entirely:
    # half an answer about the shape of a Taskfile is worse than none.
    if re.search(r"^tasks:\s*\{", "\n".join(lines), re.M):
        return None
    for l in lines:
        if re.match(r"^\t", l) or re.match(r"^  [A-Za-z][\w:.\-]*:\s*[&*]", l):
            return None

    inside = False
    findings = []
    task_name = None
    executable = False
    had_children = False
    for l in lines:
        if re.match(r"^tasks:\s*$", l):
            inside = True
            continue
        if inside and re.match(r"^[A-Za-z]", l):  # another top-level key
            break
        if not inside:
            continue
        m_inline = TASK_KEY_INLINE.match(l)
        if m_inline:
            # Task with a value on the SAME line: its value is not a map by
            # construction, so it is CADENA without needing to look at children.
            if task_name is not None:
                if not had_children:
                    findings.append(("CADENA", task_name))
                elif not executable:
                    findings.append(("SINCMD", task_name))
            findings.append(("CADENA", m_inline.group(1)))
            task_name = None
            executable = False
            had_children = False
            continue
        m = TASK_KEY.match(l)
        if m:
            if task_name is not None:
                if not had_children:
                    findings.append(("CADENA", task_name))
                elif not executable:
                    findings.append(("SINCMD", task_name))
            task_name = m.group(1)
            executable = False
            had_children = False
            continue
        if task_name is None:
            continue
        h = CHILD_KEY.match(l)
        if h:
            had_children = True
            if h.group(1) in EXECUTABLE_KEYS:
                executable = True
    if task_name is not None:
        if not had_children:
            findings.append(("CADENA", task_name))
        elif not executable:
            findings.append(("SINCMD", task_name))
    return findings


# ⛔ GAP CLOSED ON 2026-08-21. This script counted the shape of the TASKS and did not see a
#    key DUPLICATED INSIDE a task. The mechanical merge of Taskfile.yml produces them: when integrating
# in batch 46, `lint:c13-06-canon-proposals:selftest` ended up with TWO `desc:`, each
#    saying something different and useful.
#
#    What is serious is WHEN it gets caught: PyYAML with permissive loading does not complain, my count of
#    task keys does not either, and only `task --list` detects it — which is among the last things run. A whole
#    batch can be built on top. With this, it comes out in the same pass as the rest of the shape.
def duplicate_keys_in_task(lines):
    findings = []
    task_name, seen = None, {}
    for n, l in enumerate(lines, 1):
        m = TASK_KEY.match(l)
        if m:
            task_name, seen = m.group(1), {}
            continue
        if task_name is None:
            continue
        if l.strip() and not l.startswith("    "):
            task_name = None
            continue
        m2 = re.match(r"^    ([A-Za-z][\w-]*):", l)
        if not m2:
            continue
        k = m2.group(1)
        if k in seen:
            findings.append(("DUPCLAVE", "%s :: %s (lines %d and %d)" % (task_name, k, seen[k], n)))
        else:
            seen[k] = n
    return findings


res = via_yaml()
if res is None:
    res = via_indentation()
if res is None:
    print("NOPUEDO\tPyYAML is unavailable and the fallback reader does not support this file structure")
    raise SystemExit(0)

def duplicate_tasks(lines):
    """TASK keys defined twice in the same map.

    ⛔ WHY IT IS NEEDED, with the measurement (2026-08-21). Python's `yaml.safe_load` ACCEPTS them
       —the last one wins— and so does `task --list-all`, so two instruments said CLEAN about
       a Taskfile with `lint:eco-11-reserve-funded` defined at line 2762 and again at 3305.
       The only thing that saw it was a STRICT Go parser (`checkpgwiring`), and by a path that
       has nothing to do with it: it refused the whole file and left `lint:pg-env` with 67 failures, which
       read as a Postgres problem. A duplicate task_name is not cosmetic: the mechanical merge
       of two branches produces it and the second definition WINS silently.
    """
    findings, seen = [], {}
    for n, l in enumerate(lines, 1):
        m = TASK_KEY.match(l)
        if not m:
            continue
        k = m.group(1)
        if k in seen:
            findings.append(("DUPTAREA", "%s (lines %d and %d)" % (k, seen[k], n)))
        else:
            seen[k] = n
    return findings


def github_expressions(lines):
    """A GitHub `${{ ... }}` expression anywhere in a task's text.

    go-task parses the description and every command as a template, so a quoted expression such as
    `${{ !github.event.repository.private && ... }}` makes `task <name>` fail with «template: :1:
    unexpected "!" in command» before anything runs, while the script the task wraps is clean.
    Write the expression without its braces (or escape it for go-task) in a Taskfile.
    Known limit: a line that starts with `#` is skipped as a YAML comment, so one inside a multi-line block
    scalar (shell that go-task does template) is not seen; the Taskfile has none.
    """
    findings, task_name = [], None
    for n, l in enumerate(lines, 1):
        m = TASK_KEY.match(l)
        if m:
            task_name = m.group(1)
        if l.lstrip().startswith("#"):
            continue   # a YAML comment is never parsed as a template
        # `${{"{{"}}` is go-task's own way to write a literal `{{`: not a finding.
        if re.search(r'\$\{\{(?!"\{\{"\}\})', l):
            findings.append(("EXPRESION", "%s (line %d)" % (task_name or "-", n)))
    return findings


res = list(res) + github_expressions(
    open(TASKFILE, encoding="utf-8").read().split("\n")
) + duplicate_tasks(
    open(TASKFILE, encoding="utf-8").read().split("\n")
) + duplicate_keys_in_task(
    open(TASKFILE, encoding="utf-8").read().split("\n")
)

for klass, name in res:
    print("%s\t%s" % (klass, name))
