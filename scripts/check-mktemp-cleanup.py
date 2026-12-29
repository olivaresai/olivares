#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Refuse a shell script that keeps what mktemp gives it.

Measured 2026-11-18 on the three build hosts: 1,025 / 944 / 1,931 directories of the build user in /tmp, older than six
hours, 38 / 71 / 117 GiB, left by scripts whose mktemp result nothing removed (56 variables in 44 scripts on main).
A script that assigns `NAME=$(mktemp ...)` (any options, `local`, quoted or not) must remove NAME on every exit: an `rm`
or `rmdir` naming "$NAME" or "${NAME}" in a trap on EXIT (or 0), in a function such a trap calls (directly or through
another function). A removal elsewhere runs only on the path that reaches it: `set -e`, a failed step or an `exit` before
it leaves the file ("removed only on some paths"); so does a RETURN trap, which does not run when the shell exits inside the
function. A file made inside a directory the trap removes (`mktemp "$DIR/x.XXXXXX"`, `mktemp -p "$DIR"`) goes with it. A
variable that is meant to outlive the script carries the line comment `# mktemp-keep: NAME <reason>`.
A trap that removes NAME must not remove what the caller exported as NAME. An EXIT trap runs at the script's top level once
the function that armed it has returned, so NAME is judged there: assigned (cleared with `NAME=`, or given its mktemp
result) in the trap's own scope before the trap, not in another function; or local to a function that owns the trap's whole
life (it disarms the trap or ends in exit before any return, its body is a subshell, or the trap is RETURN only); or
expanded when the trap is armed, after its assignment.
A library that hands its caller the removal says so in a checkable form, and the gate checks every caller (a keep comment
naming the caller's trap could otherwise lie: 7 callers of scripts/lib/overlay-measurement.sh ran its close inline):
  # mktemp-keep: NAME <reason>: every caller arms FUNC in an EXIT trap before it calls OPENER
      every script that calls OPENER has, set before each call, an EXIT trap whose command reaches FUNC (directly or through
      its functions), and no EXIT trap it sets after its first call drops FUNC;
  # mktemp-keep: NAME <reason>: every caller removes what OPENER prints in an EXIT trap
      every `X=$(OPENER ...)` is judged as if it were X=$(mktemp ...): X is removed on every exit;
  # mktemp-keep: NAME <reason>: it lives under VAR, which the EXIT trap of FILE removes
      FILE (repository path) removes VAR on every exit.
A keep comment that leaves the removal to the caller's trap in any other words is a finding.

  check-mktemp-cleanup.py [FILE...]     default: every tracked *.sh file
Exit 0: every mktemp variable is removed on every exit, by a trap that leaves the caller's NAME alone; 1: findings (file, line, variable); 2: could not look.
"""
import re
import subprocess
import sys
from pathlib import Path

ASSIGN = re.compile(r'(?:^|[\s;&|(])(?:local\s+|declare\s+(?:-\w+\s+)?|readonly\s+)?([A-Za-z_][A-Za-z0-9_]*)=("?)\$\(\s*mktemp\b([^)]*)')


# A double-quoted command may hold a $(...) with quotes of its own: it runs to the last quote before the signal list.
TRAP = re.compile(r'\btrap\s+(?:--\s+)?(?:\'([^\']*)\'|"([^\n]*)"|([A-Za-z_][\w:-]*))((?:[ \t]+[A-Z0-9]+)+)')
FUNC = re.compile(r'^(\s*)(?:function\s+)?([A-Za-z_][\w:-]*)\s*\(\)\s*([({]?)')
DISARM = re.compile(r'\btrap\s+(?:--\s+)?(?:-|\'\'|"")\s')
KEEP = re.compile(r'#\s*mktemp-keep:\s*([A-Za-z_][A-Za-z0-9_]*)\s+(.*)$')
CONTRACT = re.compile(r'every caller arms ([A-Za-z_][\w:-]*) in an EXIT trap before it calls ([A-Za-z_][\w:-]*)')
PRINTS = re.compile(r'every caller removes what ([A-Za-z_][\w:-]*) prints in an EXIT trap')
UNDER = re.compile(r'it lives under \$?\{?([A-Za-z_][A-Za-z0-9_]*)\}?, which the EXIT trap of (\S+) removes')
CALLER_TRAP = re.compile(r"caller'?s? (?:EXIT )?trap|from its trap|whose EXIT trap|EXIT trap of (?:the |its )?(?:sourced|caller)", re.I)


def code_of(text):
    """The script without its comment lines, line numbers kept."""
    return '\n'.join('' if line.lstrip().startswith('#') else line for line in text.splitlines())


def on_every_exit(code):
    """The code that runs on every exit: the commands of traps on EXIT or 0 and the functions they reach."""
    bodies, seen, todo = {f[0]: f[3] for f in functions(code.split('\n'))}, set(), []
    for match in TRAP.finditer(code):
        if set(match.group(4).split()) & {'EXIT', '0'}:
            todo.append(match.group(1) or match.group(2) or match.group(3) or '')
    reached = []
    while todo:
        command = todo.pop()
        reached.append(command)
        for word in re.findall(r'[A-Za-z_][\w:-]*', command):
            if word in bodies and word not in seen:
                seen.add(word)
                todo.append(bodies[word])
    return '\n'.join(reached)


def functions(lines):
    """Each function: (name, first line, last line, body, subshell), lines 0-based. The body ends at the first later line
    that closes it at the function's own indentation (`}` or `)`), or, for a one-line function, where its braces balance."""
    out = []
    for i, line in enumerate(lines):
        match = FUNC.match(line)
        if not match:
            continue
        indent, opener = match.group(1), match.group(3) or (lines[i + 1].strip()[:1] if i + 1 < len(lines) else '')
        closer = re.compile(r'^' + re.escape(indent) + r'[})](?:\s|$|[;|&<>#])')
        rest = line[match.end():]
        if opener == '{' and rest.count('{') + 1 - rest.count('}') <= 0 and match.group(3):
            j = i
        else:
            j = next((k for k in range(i + 1, len(lines)) if closer.match(lines[k])), None)
            if j is None:   # unindented style: where the braces balance, ${...} expansions aside
                depth, j = 0, i
                for j in range(i, len(lines)):
                    plain = re.sub(r'\$\{[^{}]*\}', '', lines[j])
                    depth += plain.count('{') - plain.count('}')
                    if depth <= 0 and '{' in ''.join(lines[i:j + 1]):
                        break
        out.append((match.group(2), i, j, '\n'.join(lines[i:j + 1]), opener == '('))
    return out


def owner(funcs, index):
    """The innermost function whose body holds line INDEX (0-based), or None at the script's top level."""
    around = [f for f in funcs if f[1] <= index <= f[2]]
    return min(around, key=lambda f: f[2] - f[1]) if around else None


def assigns(name):
    return re.compile(r'(?:^|[\s;&|(])(?:(?:local|declare|typeset|readonly|export)(?:\s+-\w+)*\s+(?:\w+(?:=\S*)?\s+)*)?'
                      + re.escape(name) + r'=')


def declares_local(name):
    return re.compile(r'(?:^|[\s;&|(])(?:local|declare|typeset)(?:\s+-(?![a-z]*g)\w+)*\s+(?:\w+(?:=\S*)?\s+)*'
                      + re.escape(name) + r'(?![A-Za-z0-9_])')


def trap_finding(lines, name):
    """The first trap that removes NAME, directly or through the functions it calls, and is not safe where it runs, as
    (line number, reason); None when every such trap is safe. An EXIT (or signal) trap armed in a function runs at the
    script's top level once that function has returned, where NAME is the caller's (measured: bash 5). Safe is either
    - NAME given its value (NAME=, or its mktemp result) before the trap, in the trap's own scope and outside any other
      function, and not local there: the top level then sees that value; or
    - NAME local to the function that arms the trap, with that function owning the trap's whole life: it disarms the
      trap (`trap - ...`) or ends in exit with no return before; or its body is a subshell `( ... )`; or the trap is
      RETURN only (it runs as that function returns, with its locals); or
    - the trap in double quotes expands NAME when it is armed, after NAME has its value in that scope."""
    funcs = functions(lines)
    bodies = {f[0]: f[3] for f in funcs}
    assign, local = assigns(name), declares_local(name)
    ref = re.compile(r'(?<!\\)\$\{?' + re.escape(name) + r'(?![A-Za-z0-9_])')
    for index, line in enumerate(lines):
        for match in TRAP.finditer(line):
            command, seen, todo, reached = match.group(1) or match.group(2) or match.group(3) or '', set(), [], []
            todo.append(command)
            while todo:
                text = todo.pop()
                reached.append(text)
                for word in re.findall(r'[A-Za-z_][\w:-]*', text):
                    if word in bodies and word not in seen:
                        seen.add(word)
                        todo.append(bodies[word])
            if not removes('\n'.join(reached), name):
                continue
            signals = match.group(4).split()
            scope = owner(funcs, index)
            mine = [k for k in range(scope[1] if scope else 0, scope[2] + 1 if scope else len(lines)) if owner(funcs, k) is scope]
            before = [lines[k] for k in mine if k < index] + [line[:match.start()]]
            is_local = bool(scope) and any(local.search(lines[k]) for k in mine)
            given = any(assign.search(b) for b in before)
            if match.group(2) is not None and ref.search(match.group(2)):
                if given:
                    continue   # expanded when armed: the trap holds the value, whatever scope it runs in
            elif is_local:
                after = [lines[k] for k in mine if k > index]
                disarm = next((n for n, b in enumerate(after) if DISARM.search(b)), None)
                last = next((b.strip() for b in reversed(after) if b.strip() not in ('', '}', ')')), '')
                window = after[:disarm] if disarm is not None else after
                owned = (scope[4] or set(signals) <= {'RETURN'}
                         or ((disarm is not None or re.match(r'exit\b', last)) and not any(re.search(r'\breturn\b', b) for b in window)))
                if not owned:
                    return index + 1, (f'the trap removes {name}, local to {scope[0]}(), which returns with the trap still armed: '
                                       f'at exit it removes what the caller has as {name} (remove it with the trap disarmed '
                                       f'before {scope[0]}() returns, or keep the path in a variable that is not local)')
                if any(local.search(b) or assign.search(b) for b in before):
                    continue
            elif given:
                continue
            where = f'in {scope[0]}()' if scope else 'at the top level'
            return index + 1, (f'the trap removes {name} before the script assigns it {where}: an exit before the assignment '
                               f'removes what the caller exported as {name} (clear it with {name}= {where}, before the trap)')
    return None


def word(name):
    return re.compile(r'(?<![\w:-])' + re.escape(name) + r'(?![\w:-])')


def contracts(path, text):
    """The keep comments of PATH that hand the removal to the caller: (path, line, NAME, FUNC, OPENER), and findings for those
    that name the caller's trap in words the gate cannot check."""
    out, bad = [], []
    for number, line in enumerate(text.splitlines(), 1):
        match = KEEP.search(line)
        if not match:
            continue
        name, reason = match.group(1), match.group(2)
        contract, prints, under = CONTRACT.search(reason), PRINTS.search(reason), UNDER.search(reason)
        if contract:
            out.append((str(path), number, name, contract.group(1), contract.group(2)))
        elif prints:
            out.append((str(path), number, name, None, prints.group(1)))
        elif under:
            target = Path(under.group(2))
            try:
                exits = on_every_exit(code_of(target.read_text(encoding='utf-8')))
            except (OSError, UnicodeError):
                exits = None
            if exits is None or not removes(exits, under.group(1)):
                bad.append(f'{path}:{number}: the keep comment of {name} says it lives under {under.group(1)}, which the EXIT '
                           f'trap of {under.group(2)} removes; that file\'s EXIT trap does not remove {under.group(1)}'
                           + (' (the file cannot be read)' if exits is None else ''))
        elif CALLER_TRAP.search(reason) and not re.search(r'sets no EXIT trap', reason, re.I):
            bad.append(f'{path}:{number}: the keep comment of {name} leaves its removal to the caller\'s trap in words the gate '
                       f'cannot check: write «every caller arms FUNC in an EXIT trap before it calls OPENER», «every caller removes what '
                       f'OPENER prints in an EXIT trap» or «it lives under VAR, which the EXIT trap of FILE removes»')
    return out, bad


def caller_findings(path, text, agreed):
    """Each call of an OPENER whose library keeps NAME for its caller must find FUNC in the EXIT trap set before it."""
    code = code_of(text)
    lines = code.split('\n')
    bodies = {f[0]: f[3] for f in functions(lines)}
    traps = []
    for match in TRAP.finditer(code):
        if set(match.group(4).split()) & {'EXIT', '0'}:
            todo, seen, reached = [match.group(1) or match.group(2) or match.group(3) or ''], set(), []
            while todo:
                command = todo.pop()
                reached.append(command)
                for w in re.findall(r'[A-Za-z_][\w:-]*', command):
                    if w in bodies and w not in seen:
                        seen.add(w)
                        todo.append(bodies[w])
            traps.append((code.count('\n', 0, match.start()), '\n'.join(reached)))
    out = []
    exits = None
    for lib, at, name, func, opener in agreed:
        if func is None:   # every caller removes what OPENER prints: X=$(OPENER ...) is judged like X=$(mktemp ...)
            for number, line in enumerate(lines, 1):
                for m in re.finditer(r'(?:^|[\s;&|(])(?:local\s+)?([A-Za-z_][A-Za-z0-9_]*)="?\$\(\s*' + re.escape(opener)
                                     + r'(?![\w:-])', line):
                    if exits is None:
                        exits = on_every_exit(code)
                    if not removes(exits, m.group(1)):
                        out.append(f'{path}:{number}: {m.group(1)}=$({opener} ...) is not removed on every exit ({lib}:{at} '
                                   f'hands it to its caller: every caller removes what {opener} prints in an EXIT trap)')
            continue
        if Path(lib).resolve() == Path(path).resolve():
            continue
        # A call is OPENER in command position (a line's start, or after ; & | ( { ! then do if while until): the name
        # inside an argument (a sed pattern, a message) is not one.
        call = re.compile(r'(?:^|[;&|({!]|\b(?:then|do|else|if|while|until))\s*' + re.escape(opener) + r'(?![\w:-])')
        calls = [i for i, l in enumerate(lines) if call.search(l) and not FUNC.match(l)]
        if not calls:
            continue
        for i in calls:
            before = [t for t in traps if t[0] <= i]
            if not before or not word(func).search(before[-1][1]):
                out.append(f'{path}:{i + 1}: calls {opener} with no EXIT trap set before it that runs {func} ({lib}:{at} keeps '
                           f'{name} for its caller: every caller arms {func} in an EXIT trap before it calls {opener})')
        for t in traps:
            if t[0] > calls[0] and not word(func).search(t[1]):
                out.append(f'{path}:{t[0] + 1}: this EXIT trap replaces, after the call of {opener} on line {calls[0] + 1}, '
                           f'a trap that ran {func}: it must run {func} too ({lib}:{at})')
    return out


def removes(code, name):
    # A double-quoted trap escapes the quote (\"$NAME\") or quotes the value once ('$NAME', $(printf '%q' "$NAME")).
    code = re.sub(r"\$\(printf\s+'%q'\s+(\"?\$\{?[A-Za-z_][A-Za-z0-9_]*\}?\"?)\)", r'\1', code)
    ref = r"""\\?["']?\$\{?""" + re.escape(name) + r'(?![A-Za-z0-9_])'
    return bool(re.search(r'\b(?:rm|rmdir)\s+(?:-\S+\s+)*(?:[^\n;|&]*\s)?' + ref, code))


def findings(path, text):
    kept = set(re.findall(r'#\s*mktemp-keep:\s*([A-Za-z_][A-Za-z0-9_]*)\s+\S', text))
    code = code_of(text)
    exits = on_every_exit(code)
    out, seen = [], set()
    for number, line in enumerate(text.splitlines(), 1):
        stripped = line.lstrip()
        if stripped.startswith('#'):
            continue
        for match in ASSIGN.finditer(line):
            name = match.group(1)
            if name in seen or name in kept:
                continue
            seen.add(name)
            inside = any(removes(exits, d) for d in re.findall(r'\$\{?([A-Za-z_][A-Za-z0-9_]*)', match.group(3)))
            if removes(exits, name) or inside:
                early = trap_finding(code.split('\n'), name)
                if early:
                    out.append(f'{path}:{early[0]}: {early[1]}')
                continue
            state = 'is removed only on some paths' if removes(code, name) else 'is never removed'
            out.append(f'{path}:{number}: {name}=$(mktemp ...) {state} '
                       f'(add rm -rf -- "${name}" to an EXIT trap, or # mktemp-keep: {name} <reason>)')
    return out


def main(argv):
    if argv:
        files = [Path(a) for a in argv]
    else:
        listed = subprocess.run(['git', 'ls-files', '-z', '--', '*.sh'], capture_output=True)
        if listed.returncode:
            print('check-mktemp-cleanup: COULD NOT LOOK: git ls-files failed', file=sys.stderr)
            return 2
        files = [Path(p) for p in listed.stdout.decode().split('\0') if p and not p.startswith('ee/')]
    found, texts, agreed = [], {}, []
    for path in files:
        try:
            texts[path] = path.read_text(encoding='utf-8')
        except (OSError, UnicodeError) as exc:
            print(f'check-mktemp-cleanup: COULD NOT LOOK at {path}: {exc}', file=sys.stderr)
            return 2
        found += findings(path, texts[path])
        terms, bad = contracts(path, texts[path])
        agreed += terms
        found += bad
    if agreed:
        for path, text in texts.items():
            found += caller_findings(path, text, agreed)
    for line in found:
        print(line)
    print(f"check-mktemp-cleanup: {len(files)} script(s), {len(found)} finding(s): mktemp variables not removed on every exit, or traps that reach the caller's variable")
    return int(bool(found))


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
