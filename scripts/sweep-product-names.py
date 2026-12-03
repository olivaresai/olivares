#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Fix what scripts/check-product-names.sh finds, in the prose of the files it reads.

  sweep-product-names.py [--write] [--names-only] [FILE...]
      no FILE: every file the check reads and the allowlist does not hold
      --names-only: (a) and (b) only, for the translated pages (their punctuation is their own)

Without --write it prints the unified diff and changes nothing. It reads the same masks as the check: fenced code,
generated blocks, blockquotes, SPDX lines, inline code, link targets, URLs, tags, quotations, allowlisted lines.

  (a) «Olivares» not followed by «AI» becomes «Olivares AI» ("Olivares'" becomes "Olivares AI's").
  (b) «Olivares.AI» in prose becomes «Olivares AI».
  (c) an em dash becomes the mark that reads right, by the shape of the sentence:
        a table cell that is only a dash      -> "-"
        a label before a description          -> colon ("**Name** — what it is" -> "**Name**: what it is")
        an aside between two dashes           -> parentheses when it holds a comma, otherwise commas
        a new sentence after the dash         -> period
        a conjunction, relative or participle -> comma ("— and", "— which", "— not", "— including")
        anything else                         -> colon
      A dash with nothing before it on the line, or with a quotation or code on both sides, is left and reported.

The result is a draft for a person to read: the sweep is run, the diff is read sentence by sentence, and what reads
badly is edited by hand. It never edits a file outside the check's scope.
"""

import difflib
import fnmatch
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
ALLOW = ROOT / "ci" / "product-names-allowlist.tsv"

FENCE = re.compile(r"^[ \t]*(```|~~~)")
PROTECT = [
    re.compile(r"`[^`]*`"),
    re.compile(r"\]\([^)]*\)"),
    re.compile(r"https?://[^ )>\]\"]+"),
    re.compile(r"<[^>]*>"),
    re.compile(r"«[^»]*»"),
    re.compile(r"“[^”]*”"),
    re.compile(r'"[^"]*"'),
]
CONTINUE = ("and", "or", "but", "so", "which", "who", "whose", "where", "when", "while", "because", "not", "no", "only",
            "including", "meaning", "then", "if", "unless", "until", "as", "since", "though", "although", "yet", "nor",
            "plus", "with", "without", "for", "to", "from", "by", "of", "in", "on", "at", "than", "that", "whether",
            "even", "also", "just", "both", "either", "neither", "except", "such", "like", "rather", "instead")


def globre(g):
    r = re.escape(g).replace(r"\*\*", "\001").replace(r"\*", "[^/]*").replace("\001", ".*")
    return re.compile("^" + r + "$")


def allowlist():
    out = []
    if ALLOW.exists():
        for ln in ALLOW.read_text(encoding="utf-8").splitlines():
            if not ln.strip() or ln.lstrip().startswith("#"):
                continue
            f = ln.split("\t")
            if len(f) >= 3 and f[0] and f[1]:
                out.append((globre(f[0]), re.compile(f[1])))
    return out


FM = ""          # "" outside front matter; "plain" on a plain `key: value` line, where a colon is not valid YAML; "other"


def protected(line):
    mask = [False] * len(line)
    for rx in PROTECT[:-1] if FM else PROTECT:       # in front matter a quoted title is still prose
        for m in rx.finditer(line):
            for i in range(m.start(), m.end()):
                mask[i] = True
    return mask


def free(mask, i, j):
    return not any(mask[i:j])


def pick(before, after, row, heading, marker_label):
    """The mark that replaces the dash: ', ' ': ' '. ' or '' (the dash is dropped)."""
    b = before.rstrip()
    if not b or b[-1] in ".,:;(!?":
        return "" if not b or b[-1] not in ".!?" else " "
    if re.match(r"^[,.;:)]", after.lstrip()):
        return ""
    first = re.match(r"[A-Za-z']+", after.lstrip())
    word = first.group(0).lower() if first else ""
    if word in CONTINUE:
        return ", "
    if FM == "plain":
        return ", "
    if marker_label or heading:
        return ": "
    plain = lambda t: re.sub(r"`[^`]*`", "", t)
    if ":" in plain(re.split(r"[.!?] ", before)[-1]) or ":" in plain(re.split(r"[.!?] ", after)[0]):
        return ", "                                  # a second colon in the sentence reads badly
    if after.lstrip()[:1].isupper() and not row and word not in ("i",) and len(b.split()) > 2:
        return ". "
    if word in CONTINUE:
        return ", "
    return ": "


def fix_dashes(line, mask, nxt):
    pos = [m.start() for m in re.finditer("—", line) if free(mask, m.start(), m.start() + 1)]
    if not pos:
        return line, False
    row = line.lstrip().startswith("|")
    if row:                                          # a cell that is only a dash
        line = re.sub(r"(?<=\|)(\s*)—(\s*)(?=\|)", lambda m: m.group(1) + "-" + m.group(2), line)
        mask = protected(line)
        pos = [m.start() for m in re.finditer("—", line) if free(mask, m.start(), m.start() + 1)]
        if not pos:
            return line, False
    head = re.match(r"^(\s*(?:[-*+]|\d+[.)])\s+)?(\#+\s+)?", line)
    heading = bool(head.group(2))
    lead = head.end()
    res = line
    # an aside between two dashes
    if len(pos) >= 2:
        a, z = pos[0], pos[1]
        inner = line[a + 1:z].strip()
        before = line[:a].rstrip()
        if before[lead:] and len(inner.split()) <= 14 and inner:
            if "," in inner or ";" in inner or ":" in inner:
                rep = f" ({inner})"
            else:
                rep = f", {inner},"
            tail = line[z + 1:]
            if re.match(r"\s*[,.;:)]", tail):
                rep = rep.rstrip(",")
            res = before + rep + (tail if tail.startswith((" ", ",", ".", ";", ":", ")")) else " " + tail)
            res = res.replace(",,", ",")
            return fix_dashes(res, protected(res), nxt)[0], True
    a = pos[0]
    before, after = line[:a], line[a + 1:]
    if not before[lead:].strip():
        return line, False                            # nothing before the dash on this line: by hand
    if not after.strip():                             # the dash ends the line: the next line decides
        mark = pick(before, nxt or "", row, heading, False)
        out = before.rstrip() + (mark.rstrip() if mark else "")
        return out, True
    label = bool(head.group(1)) or line.lstrip().startswith("**")
    label = label and len(before[lead:].split()) <= 6 and not re.search(r"[.!?]\s*$", before)
    mark = pick(before, after, row, heading, label)
    if mark == ". ":
        after = after.lstrip()
        out = before.rstrip() + ". " + after
    elif mark == "":
        out = before.rstrip() + " " + after.lstrip()
    elif mark == " ":                                 # the sentence had ended: the next one starts here
        a2 = after.lstrip()
        out = before.rstrip() + " " + a2[:1].upper() + a2[1:]
    else:
        out = before.rstrip() + mark + after.lstrip()
    if "—" in out:
        out2, _ = fix_dashes(out, protected(out), nxt)
        return out2, True
    return out, True


def sweep_text(path, text, allow, names_only=False):
    lines = text.split("\n")
    out, infence, ingen, left = [], False, False, []
    rules = [rx for g, rx in allow if g.match(path)]
    global FM
    closing, infm = False, False
    for n, ln in enumerate(lines):
        if n == 0:
            infm = ln == "---"
        elif infm and ln == "---":
            infm = False
            FM = ""
        FM = "" if not infm or n == 0 else ("plain" if re.match(r"^\s*[A-Za-z_]+: *[^\"'>|\s]", ln) else "other")
        if re.search(r"<!-- BEGIN GENERATED", ln):
            ingen = True
        if ingen or FENCE.match(ln):
            if FENCE.match(ln):
                infence = not infence
            if re.search(r"<!-- END GENERATED", ln):
                ingen = False
            out.append(ln)
            continue
        if infence or ln.lstrip().startswith(">") or "SPDX-" in ln or any(rx.search(ln) for rx in rules):
            out.append(ln)
            continue
        mask = protected(ln)
        new = ln
        # (a) and (b), possessive included
        def fix_names(s):
            m = protected(s)
            out_s, last = [], 0
            for mo in re.finditer(r"Olivares(\.AI|')?", s):
                i, j = mo.start(), mo.end()
                if not free(m, i, j):
                    continue
                if re.search(r"[A-Za-z0-9_/.-]$", s[:i]) or s[:i].endswith("Francisco ") or s[max(0, i - 5):i + 8] == "Fran Olivares":
                    continue
                if mo.group(1) is None and j < len(s) and (s[j].isalnum() or s[j] in "_/-"):
                    continue
                if mo.group(1) is None and s[j:j + 3] == " AI" and not s[j + 3:j + 4].isalpha():
                    continue
                if mo.group(1) == ".AI":
                    rep = "Olivares AI"
                elif mo.group(1) == "'":
                    rep = "Olivares AI'" if s[j:j + 1] == "s" else "Olivares AI's"
                else:
                    rep = "Olivares AI"
                out_s.append(s[last:i]); out_s.append(rep); last = j
            out_s.append(s[last:])
            return "".join(out_s)
        new = fix_names(new)
        if new != ln:
            mask = protected(new)
        nxt = lines[n + 1] if n + 1 < len(lines) else ""
        if names_only:
            out.append(new)
            continue
        fm = [m.start() for m in re.finditer("—", new) if free(mask, m.start(), m.start() + 1)]
        if closing and fm and new[:fm[0]].strip():    # the aside that opened on the last line closes here
            new = new[:fm[0]].rstrip() + (")" if closing == "(" else ",") + new[fm[0] + 1:]
            mask = protected(new)
            fm = [m.start() for m in re.finditer("—", new) if free(mask, m.start(), m.start() + 1)]
            closing = None
        elif closing:
            closing = None
        # an aside that opens here and closes on the next line (one dash on each)
        nm = protected(nxt)
        nf = [m.start() for m in re.finditer("—", nxt) if free(nm, m.start(), m.start() + 1)]
        if len(fm) == 1 and len(nf) == 1 and nf[0] > 0 and nxt[:nf[0]].strip() and not ln.lstrip().startswith("|") \
                and new[:fm[0]].strip() and not re.search(r"[.!?:;]\s*$", new) \
                and not re.match(r"^\s*([-*+]|\d+[.)]|#|\||>)", nxt):
            inner = new[fm[0] + 1:] + " " + nxt[:nf[0]]
            if len(inner.split()) <= 25 and not re.search(r"[.!?] [A-Z]", inner):
                paren = ("," in inner or ";" in inner) and inner.count("(") == inner.count(")")
                new = new[:fm[0]].rstrip() + (" (" if paren else ", ") + new[fm[0] + 1:].lstrip()
                closing = "(" if paren else ","
                mask = protected(new)
        new, changed = fix_dashes(new, mask, nxt)
        if "—" in new and any(free(protected(new), i, i + 1) for i in [m.start() for m in re.finditer("—", new)]):
            left.append(f"{path}:{n + 1}: {new[:140]}")
        out.append(new)
    return "\n".join(out), left


def default_files():
    files = subprocess.run(["bash", str(ROOT / "scripts" / "check-product-names.sh"), "--list-files"], cwd=ROOT,
                           capture_output=True, text=True, check=True).stdout.split()
    allow = allowlist()
    whole = [g for g, rx in allow if rx.pattern == "."]
    return [f for f in files if not any(g.match(f) for g in whole)]


def main(argv):
    write = "--write" in argv
    names_only = "--names-only" in argv                # (a) and (b) only: the translated pages, which keep their own punctuation
    files = [a for a in argv if not a.startswith("--")] or default_files()
    allow = allowlist()
    changed, left = 0, []
    for f in files:
        p = ROOT / f
        old = p.read_text(encoding="utf-8")
        new, l = sweep_text(f, old, allow, names_only)
        left += l
        if new == old:
            continue
        changed += 1
        if write:
            p.write_text(new, encoding="utf-8")
        else:
            sys.stdout.writelines(difflib.unified_diff(old.splitlines(True), new.splitlines(True), f"a/{f}", f"b/{f}", n=0))
    print(f"sweep-product-names: {changed} file(s) {'changed' if write else 'would change'}; {len(left)} dash(es) left for a person:", file=sys.stderr)
    for l in left:
        print("  " + l, file=sys.stderr)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
