# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Read step fields, owning jobs and task commands using the standard library.

WHY IT EXISTS, and it is not a style preference. The two batteries that use it run as a step of
`mainline-ci`, and that job runs on a SELF-HOSTED runner (`hetzner`, srv17), not on a
GitHub image. Measured on 2026-08-30 over the whole tree: of all the `run:` blocks of all the workflows,
ONLY ONE uses python (`pg-majors-evaluate.py`) and it imports only stdlib. That is: NOTHING in
this repository demonstrates that PyYAML is reachable on that runner. A new gate whose first
instruction was `import yaml` would be an unmeasured environment dependency — exactly the class
that the claim carried by this file is curating one floor above, and the one that on 2026-08-27 killed
two pushes of 75 minutes with an `import yaml` on line 1346 of 1400.

WHAT IT IS NOT: a YAML parser. It reads the concrete, stable shape of these two files (two spaces
of indentation, steps at six, step keys at eight) and **refuses** as soon as what it sees does not fit: the
answer to doubt is 2, «could not look», never an empty string that the caller reads as
absence.

Exits: 0 prints what was asked · 2 could not look (unreadable file or unexpected shape)
         3 missing or ambiguous; equal values in distinct jobs are accepted.
"""
import json
import re
import sys

_FIELD = re.compile(r"[A-Za-z_][A-Za-z0-9_-]*:(?:\s|$)")


def _lineas(path):
    try:
        with open(path, encoding="utf-8") as fh:
            return fh.read().splitlines()
    except OSError as exc:
        sys.stderr.write(f"{exc}\n")
        raise SystemExit(2)


def _region(lines, header, indent):
    """The lines under `header` up to the next key at the SAME indentation."""
    start = None
    for i, ln in enumerate(lines):
        if ln == header:
            if start is not None:
                raise SystemExit(2)  # the same header twice: I do not know which one
            start = i + 1
    if start is None:
        raise SystemExit(3)
    prefix = " " * indent
    for j in range(start, len(lines)):
        ln = lines[j]
        if not ln.strip() or ln.lstrip().startswith("#"):
            continue
        gap = len(ln) - len(ln.lstrip(" "))
        if gap <= indent and not ln.startswith(prefix + " "):
            return lines[start:j]
    return lines[start:]


def _bloques(region, marker, mappings=False):
    """Split a list region into its elements, each one starting with `marker`.

    The first line is NORMALIZED: in YAML the first key of an element travels on the dash's own
    line (`      - name: X`), not at the indentation of the others. The `- ` is replaced by
    two spaces, which occupy the same columns, and from there ALL the keys of the block
    are at the same indentation. Without this, `name:` and an initial `cmd: |` become invisible — and
    they were: the first version of this file failed exactly those two cases against PyYAML.
    """
    out, current = [], None
    for ln in region:
        if not ln.strip() or ln.lstrip().startswith("#"):
            if current is not None:
                current.append(ln)
            continue
        if ln.startswith(marker):
            if mappings and _FIELD.match(ln[len(marker):]) is None:
                raise SystemExit(2)  # Quoted keys and flow steps are outside this reader's layout.
            if current is not None:
                out.append(current)
            current = [marker[:-2] + "  " + ln[len(marker):]]
        elif current is not None and len(ln) - len(ln.lstrip(" ")) >= len(marker):
            current.append(ln)
        else:
            raise SystemExit(2)
    if current is not None:
        out.append(current)
    if mappings:
        for block in out:
            for ln in block:
                if not ln.strip() or ln.lstrip().startswith("#"):
                    continue
                if len(ln) - len(ln.lstrip(" ")) == len(marker):
                    if _FIELD.match(ln[len(marker):]) is None:
                        raise SystemExit(2)
    return out


def _scalar(text: str) -> str:
    """Decode single-line YAML quotes; double quotes support JSON escapes only."""
    if text.startswith("'"):
        match = re.fullmatch(r"'((?:[^']|'')*)'(?:\s+#.*)?", text)
        if match is None:
            raise SystemExit(2)
        return match[1].replace("''", "'")
    if text.startswith('"'):
        try:
            value, end = json.JSONDecoder().raw_decode(text)
        except json.JSONDecodeError:
            raise SystemExit(2) from None
        if re.fullmatch(r"(?:\s+#.*)?", text[end:]) is None:
            raise SystemExit(2)
        return value
    return text


def _valor(block, key, indent):
    """The value of `key` in a block. Inline scalar, or literal block after `|`."""
    prefix = " " * indent + key + ":"
    if sum(ln.startswith(prefix) for ln in block) > 1:
        raise SystemExit(2)
    for i, ln in enumerate(block):
        if not ln.startswith(prefix):
            continue
        rest = ln[len(prefix):].strip()
        if re.fullmatch(r"[|>][+-]?(?:\s+#.*)?", rest) is None:
            if rest.startswith(("|", ">")):
                raise SystemExit(2)  # Do not mistake an unsupported block header for its body.
            if key in ("run", "cmd"):
                if not rest or rest.startswith(("&", "*", "!", "{", "[")):
                    raise SystemExit(2)
                for nxt in block[i + 1:]:
                    if not nxt.strip() or nxt.lstrip().startswith("#"):
                        continue
                    if len(nxt) - len(nxt.lstrip(" ")) <= indent:
                        break
                    raise SystemExit(2)  # Multiline inline commands require a supported block header.
            return _scalar(rest)
        body = []
        gap = None
        for nxt in block[i + 1:]:
            if not nxt.strip():
                body.append("")
                continue
            h = len(nxt) - len(nxt.lstrip(" "))
            if h <= indent:
                break
            if gap is None:
                gap = h
            if h < gap:
                break
            body.append(nxt[gap:])
        while body and not body[-1]:
            body.pop()
        return "\n".join(body) + "\n"
    return None


def _pasos(path, job):
    lines = _lineas(path)
    reg = _region(lines, f"  {job}:", 2)
    sub = _region(reg, "    steps:", 4)
    return _bloques(sub, "      - ", mappings=True)


def _jobs(lines):
    """Read every job in the supported layout; do not skip unknown headers."""
    region = _region(lines, "jobs:", 0)
    jobs = []
    for line in region:
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        indent = len(line) - len(line.lstrip(" "))
        if indent < 6 and line.lstrip(" ").startswith("\t"):
            raise SystemExit(2)
        if indent == 2:
            match = re.fullmatch(r"  ([A-Za-z_][A-Za-z0-9_-]*):", line)
            if match is None or match[1] in jobs:
                raise SystemExit(2)
            jobs.append(match[1])
        elif indent < 2:
            raise SystemExit(2)
    if not jobs:
        raise SystemExit(2)
    return jobs


def _pasos_de(lines, job):
    """Only a reusable-workflow job may omit its local steps."""
    region = _region(lines, f"  {job}:", 2)
    try:
        steps = _region(region, "    steps:", 4)
    except SystemExit as error:
        if error.code != 3:
            raise
        if any(line.startswith("    steps:") for line in region):
            raise SystemExit(2)
        if _valor(region, "uses", 4) is not None:
            return []
        raise SystemExit(2)
    blocks = _bloques(steps, "      - ", mappings=True)
    if not blocks:
        raise SystemExit(2)
    ids = set()
    for block in blocks:
        ident = _valor(block, "id", 8)
        if ident is not None:
            if ident in ids:
                raise SystemExit(2)
            ids.add(ident)
    return blocks


def _busca(path, predicate):
    lines = _lineas(path)
    found = []
    for job in _jobs(lines):
        for block in _pasos_de(lines, job):
            if predicate(block):
                found.append((job, block))
    return found


def _un_valor(found, field):
    if not found:
        raise SystemExit(3)
    if len({job for job, _ in found}) != len(found):
        raise SystemExit(3)
    values = {(_valor(block, field, 8) or "") for _, block in found}
    if len(values) != 1:
        raise SystemExit(3)
    return values.pop()


def main(argv):
    if len(argv) < 2:
        sys.stderr.write("usage: ci-yaml-peek.py <command> ...\n")
        return 2
    command = argv[1]

    if command == "step-field-anyjob":  # <workflow> <id> <field>
        path, ident, field = argv[2:5]
        found = _busca(path, lambda block: _valor(block, "id", 8) == ident)
        sys.stdout.write(_un_valor(found, field))
        return 0

    if command == "step-field-for-consumer":  # <workflow> <provider> <consumer> <field>
        path, provider, consumer, field = argv[2:6]
        found = _busca(path, lambda block: _valor(block, "id", 8) in (provider, consumer))
        owners = {job for job, block in found if _valor(block, "id", 8) == consumer}
        selected = [(job, block) for job, block in found
                    if job in owners and _valor(block, "id", 8) == provider]
        if not owners or {job for job, _ in selected} != owners:
            return 3
        sys.stdout.write(_un_valor(selected, field))
        return 0

    if command == "step-if-byname-anyjob":  # <workflow> <name fragment>
        path, fragment = argv[2:4]
        found = _busca(path, lambda block: fragment in (_valor(block, "name", 8) or ""))
        sys.stdout.write(_un_valor(found, "if"))
        return 0

    if command == "step-jobs":  # <workflow> <id>
        path, ident = argv[2:4]
        found = _busca(path, lambda block: _valor(block, "id", 8) == ident)
        if not found:
            return 3
        sys.stdout.write("".join(job + "\n" for job, _ in found))
        return 0

    if command == "step-field":          # <workflow> <job> <id> <field>
        path, job, ident, field = argv[2:6]
        matches = [b for b in _pasos(path, job) if _valor(b, "id", 8) == ident]
        if len(matches) != 1:
            return 3
        v = _valor(matches[0], field, 8)
        sys.stdout.write("" if v is None else v)
        return 0

    if command == "step-if-byname":      # <workflow> <job> <name-fragment>
        path, job, fragment = argv[2:5]
        matches = [b for b in _pasos(path, job) if fragment in (_valor(b, "name", 8) or "")]
        if len(matches) != 1:
            return 3
        v = _valor(matches[0], "if", 8)
        sys.stdout.write("" if v is None else v)
        return 0

    if command == "task-cmd":            # <taskfile> <task> <cmd-fragment>
        path, task, fragment = argv[2:5]
        lines = _lineas(path)
        reg = _region(lines, f"  {task}:", 2)
        sub = _region(reg, "    cmds:", 4)
        matches = []
        for b in _bloques(sub, "      - "):
            v = _valor(b, "cmd", 8)
            if v and fragment in v:
                matches.append(v)
        if len(matches) != 1:
            return 3
        sys.stdout.write(matches[0])
        return 0

    sys.stderr.write(f"unknown command: {command}\n")
    return 2


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
