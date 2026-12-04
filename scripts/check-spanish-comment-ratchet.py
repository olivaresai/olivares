#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The console's Spanish comments only fall.

AGENTS.md: «Write source, comments, commits and documentation in US English». scripts/check-source-language.py
refuses new non-English text in the lines a pull request adds; it holds no count of the comment lines already in
the tree. This holds that count, per file, in scripts/spanish-comments-baseline.json.

WHAT COUNTS. A line of a .ts or .tsx file under web/src whose first characters are `//` or `*` (a line comment, or
the body of a block comment) and that holds two Spanish stopwords (que, los, las, del, una, para, cuando,
porque, pero). It is a measure, not a proof of language, and it stays a plain grep on purpose so that anyone can
reproduce the number:

    grep -rhP "^\\s*(//|\\*).*\\b(que|los|las|del|una|para|cuando|porque|pero)\\b.*\\b(que|los|las|del|una|para|cuando|porque|pero)\\b" \\
        --include='*.ts' --include='*.tsx' web/src | wc -l

THE TWO HALVES.
  - The tree against the baseline: no file holds more of those lines than its row (a file without a row holds
    none). A file under its row passes and the run says the baseline can fall: `--write` records the tree.
    It is one-sided on purpose: a change that translates comments never fails because it did not also
    touch the baseline, so it cannot hold up a pull request that only does good.
  - With `--base REV`, the baseline against its copy at REV: no row rose and no file was added, whatever the
    new baseline says. A count checked only against itself can be raised in the diff that adds the line: the
    new baseline would authorize itself. A file git sees as renamed since REV keeps its count under the new
    name (git diff --find-renames); a copied or split file is new.

    scripts/check-spanish-comment-ratchet.py [--root DIR] [--base REV] [--write]

Exit 0: nothing rose (lower counts are the ratchet working); 1: a file holds more than its row, or a row rose or
was added; 2: could not look (no baseline, not JSON, REV is not a revision). «Could not look» is never a pass.
`--write` records the tree's counts as the baseline and refuses, with exit 1, to raise or add a row.
"""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys

BASELINE = "scripts/spanish-comments-baseline.json"
WORDS = "que|los|las|del|una|para|cuando|porque|pero"
SPANISH = re.compile(rf"^\s*(?://|\*).*\b(?:{WORDS})\b.*\b(?:{WORDS})\b")
SUFFIXES = (".ts", ".tsx")
TAG = "spanish-comment-ratchet"


def could_not_look(why):
    print(f"{TAG}: COULD NOT LOOK: {why}", file=sys.stderr)
    sys.exit(2)


def git(root, *args, check=True):
    env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
    done = subprocess.run(["git", "-c", "core.quotepath=off", *args], cwd=root, env=env, capture_output=True)
    if check and done.returncode != 0:
        could_not_look(f"git {args[0]} failed: {done.stderr.decode(errors='replace').strip()}")
    return done


def load(text, what):
    try:
        data = json.loads(text)
        if not isinstance(data, dict) or any(
                not isinstance(k, str) or type(v) is not int or v < 1 for k, v in data.items()):
            raise ValueError("not an object of file -> positive whole count")
        return data
    except ValueError as error:
        could_not_look(f"{what} is unreadable: {error}")


def count_tree(root):
    """File -> number of comment lines the detector flags, for the console's TypeScript files."""
    listed = git(root, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", "web/src").stdout
    counts = {}
    for raw in listed.split(b"\0"):
        path = raw.decode()
        if not path.endswith(SUFFIXES):
            continue
        try:
            text = (root / path).read_text(encoding="utf-8", errors="replace")
        except OSError:
            continue  # listed but deleted in the working tree
        n = sum(1 for line in text.splitlines() if SPANISH.match(line))
        if n:
            counts[path] = n
    return counts


def raised_rows(now, held):
    return sorted((f, held(f), n) for f, n in now.items() if n > held(f))


def report_raised(raised, rows_are_new_note):
    for f, before, after in raised:
        print(f"  {f}: {before} -> {after}" + ("  (a file the baseline did not hold)" if rows_are_new_note and before == 0 else ""))


def renames_since(root, rev):
    out = git(root, "diff", "--find-renames", "--name-status", "-z", rev, "--", "web", check=False).stdout
    fields = out.decode(errors="replace").split("\0")
    moved, i = {}, 0
    while i < len(fields):
        status = fields[i]
        if status.startswith(("R", "C")) and i + 2 < len(fields):
            if status.startswith("R"):
                moved[fields[i + 2]] = fields[i + 1]
            i += 3
        else:
            i += 2
    return moved


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("--root", default=str(Path(__file__).resolve().parent.parent))
    ap.add_argument("--base", metavar="REV")
    ap.add_argument("--write", action="store_true")
    args = ap.parse_args()
    root = Path(args.root)

    try:
        text = (root / BASELINE).read_text(encoding="utf-8")
    except OSError:
        could_not_look(f"cannot read {BASELINE}")
    baseline = load(text, "the baseline")
    tree = count_tree(root)
    total = sum(tree.values())

    over = raised_rows(tree, lambda f: baseline.get(f, 0))
    print(f"{TAG}: {total} comment line(s) in {len(tree)} file(s); baseline holds {sum(baseline.values())} in {len(baseline)}")
    if over:
        print(f"{TAG}: {len(over)} file(s) hold more Spanish comment lines than the baseline; it can only fall:")
        report_raised(over, True)
        print(f"{TAG}: write the comment in US English (AGENTS.md) instead of raising a number.")
        sys.exit(1)

    if args.write:
        (root / BASELINE).write_text(json.dumps(dict(sorted(tree.items())), indent=2) + "\n", encoding="utf-8")
        print(f"{TAG}: wrote {len(tree)} file(s), {total} line(s), to {BASELINE}")
        return

    room = sum(baseline.values()) - total
    if room > 0:
        print(f"{TAG}: the baseline can fall by {room}: run scripts/check-spanish-comment-ratchet.py --write")

    if args.base:
        if git(root, "rev-parse", "--verify", "--quiet", f"{args.base}^{{commit}}", check=False).returncode != 0:
            could_not_look(f"{args.base} is not a revision here")
        shown = git(root, "show", f"{args.base}:{BASELINE}", check=False)
        if shown.returncode != 0:
            print(f"{TAG}: the baseline is absent from {args.base}; initial landing, {len(baseline)} file(s), nothing to compare")
            return
        base = load(shown.stdout.decode(), f"the baseline at {args.base}")
        moved = renames_since(root, args.base)

        def held(f):
            if f in base:
                return base[f]
            old = moved.get(f)
            if old in base and old not in baseline:
                return base[old]
            return 0

        for f in sorted(baseline):
            old = moved.get(f)
            if f not in base and old in base and old not in baseline:
                print(f"{TAG}: {old} moved to {f}; its row is held to {base[old]}")
        rose = raised_rows(baseline, held)
        print(f"{TAG}: baseline {sum(baseline.values())} line(s) in {len(baseline)} file(s); at {args.base} {sum(base.values())} in {len(base)}")
        if rose:
            print(f"{TAG}: the baseline rose in {len(rose)} file(s); it can only fall:")
            report_raised(rose, True)
            sys.exit(1)
        fell = sum(base.values()) - sum(baseline.values())
        print(f"{TAG}: no file rose" + (f"; the baseline fell by {fell}" if fell > 0 else ""))
        return

    print(f"{TAG}: no file holds more than its row")


if __name__ == "__main__":
    main()
