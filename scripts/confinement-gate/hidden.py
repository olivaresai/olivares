#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The refusals the policy hides that nothing accounts for.

usage: hidden.py TABLE RECORDS
  TABLE    denials.tsv beside this file, which appliance/selinux/generate.py writes from expected-denials.tsv (each
           dontaudit rule and the names its row gives) and denied.tsv (the accesses refused on purpose)
  RECORDS  the denial records confinement-denials.sh printed while the dontaudit rules were off

A dontaudit rule names no object: it hides every refusal of its source type, target type, class and permission. So a
record the rules hid is accounted for only when it is one of these:
  - a hidden row (a rule of expected-denials.tsv) names its source, target, class and permission, and its name (its path, or its
    command when it has neither) starts with one of the names the row gives (the module's own rule hides it, for the
    objects the row names and no other; a row that gives no name names every object);
  - no hidden row names that access, so the module does not hide it (the distribution's policy does), and a refused
    row (denied.tsv) refuses it on purpose;
  - it is one of the checks the kernel makes at every change of domain (noatsecure, rlimitinh, siginh), whose refusal
    is the safe outcome: the new program gets a clean environment and does not inherit signals or resource limits.
Only records of the product's own domains (source type olivares_*) are judged. Every other one of them is printed.
Exit 0 when none is left, 1 when one is, 2 when a table or the records cannot be read.
"""
import re
import sys

TRANSITION_CHECKS = {"noatsecure", "rlimitinh", "siginh"}


def table(path):
    """The rows of a tab-separated table as dicts by its header; lines starting with # are comments."""
    with open(path, encoding="utf-8") as f:
        lines = [line.rstrip("\n") for line in f if line.strip() and not line.startswith("#")]
    header = lines[0].split("\t")
    return [dict(zip(header, line.split("\t"))) for line in lines[1:]]


def fields(line):
    """(source, target, class, permissions, name) of one AVC record, or None for another record. The name is the
    record's name, its path or, for a record with neither (a signal), its command."""
    if not re.search(r"avc: +denied", line):
        return None
    perms = re.search(r"\{ ([^}]*) \}", line)
    found = {key: re.search(r"\b%s=(\S+)" % key, line) for key in ("scontext", "tcontext", "tclass", "name", "path", "comm")}
    types = [found[k].group(1).split(":")[2] if found[k] and found[k].group(1).count(":") >= 2 else "" for k in ("scontext", "tcontext")]
    name = next((found[k].group(1).strip('"') for k in ("name", "path", "comm") if found[k]), "")
    return types[0], types[1], found["tclass"].group(1) if found["tclass"] else "", perms.group(1).split() if perms else [], name


def unaccounted(rows, text):
    """The records of TEXT that nothing accounts for (see the module's documentation); ROWS are the table's."""
    hidden_by_module = {}
    for r in rows:
        if r["kind"] == "hidden":
            hidden_by_module.setdefault((r["source"], r["target"], r["class"], r["perm"]), []).extend(r["names"].split() or [""])
    refused = {(r["source"], r["target"], r["class"], r["perm"]) for r in rows if r["kind"] == "refused"}
    left = []
    for line in text.splitlines():
        record = fields(line)
        if record is None or not record[0].startswith("olivares_"):
            continue
        source, target, tclass, perms, name = record
        for perm in perms:
            access = (source, target, tclass, perm)
            if perm in TRANSITION_CHECKS:
                continue
            if access in hidden_by_module:
                if any(name.startswith(n) for n in hidden_by_module[access]):
                    continue
            elif access in refused:
                continue
            left.append(line.strip())
            break
    return left


def main(argv):
    if len(argv) != 3:
        print(__doc__.split("\n\n")[1], file=sys.stderr)
        return 2
    try:
        rows = table(argv[1])
        with open(argv[2], encoding="utf-8", errors="replace") as f:
            text = f.read()
    except (OSError, IndexError) as error:
        print(f"hidden.py: cannot read: {error}", file=sys.stderr)
        return 2
    left = unaccounted(rows, text)
    for line in left:
        print("hidden refusal no row accounts for: " + line)
    return 1 if left else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
