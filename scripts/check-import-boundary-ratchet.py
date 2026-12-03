#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The console's layering: components/, lib/ and stores/ do not import from features/, and the list of files that
still do only falls.

The console's foundations sit below its features: a feature imports lib/, components/ and stores/, never the other
way round. Files of the three lower folders that import a feature folder invert that, and every area that is built
on one of them drags the feature along. web/eslint.config.js registers `no-restricted-imports` for the three folders
with the files of web/eslint-rules/import-boundary-baseline.json switched off, so a NEW file importing up fails
`pnpm run lint`. This script holds the other half, in git and without a console build:

  - The tree against the baseline: every file of the three folders (tests excluded) that imports a feature folder
    is a row of the baseline. This is the lint rule's own scope plus what the rule may not see (a dynamic import(),
    a relative path); without it a baseline that misses a file is found only by the linter.
    A row whose file no longer imports up passes and the run says the baseline can fall: `--write` records the
    tree. It is one-sided on purpose: a change that removes an import never fails for leaving the baseline high.
  - With `--base REV`, the baseline against its copy at REV: no row was added, whatever the new file says. A list
    checked only against itself can grow in the diff that adds the import: the new baseline would authorize
    itself. A file git sees as renamed since REV keeps its row under the new name; a copied or split file is new.

What counts as an import up: a line, not a comment, of a .ts or .tsx file that is not a test, under web/src/components,
web/src/lib or web/src/stores, with `from '<path>'` or `import('<path>')` where the path is `@/features`, starts
with `@/features/`, or is a relative path that goes through a folder named `features`.

    scripts/check-import-boundary-ratchet.py [--root DIR] [--base REV] [--write]

Exit 0: no row was added (a dropped row is the ratchet working); 1: a file imports up and is not a row, or a row was
added; 2: could not look (no baseline, not a list of unique strings, REV is not a revision). «Could not look» is never
a pass. `--write` records the tree's files as the baseline and refuses, with exit 1, to add a row.
"""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys

BASELINE = "web/eslint-rules/import-boundary-baseline.json"
FOLDERS = ("web/src/components", "web/src/lib", "web/src/stores")
IMPORT_UP = re.compile(
    r"""(?:\bfrom\s*|\bimport\s*\(\s*|^\s*import\s+)['"](?:@/features(?:/|['"])|(?:\.{1,2}/)+(?:[A-Za-z0-9_.-]+/)*features/)""")
COMMENT_LINE = re.compile(r"^\s*(?://|/\*|\*)")
TEST_FILE = re.compile(r"\.(?:test|spec)\.")
TAG = "import-boundary-ratchet"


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
        if (not isinstance(data, list) or any(not isinstance(v, str) or not v for v in data)
                or len(set(data)) != len(data)):
            raise ValueError("not a list of unique file names")
        return set(data)
    except ValueError as error:
        could_not_look(f"{what} is unreadable: {error}")


def imports_up(text):
    return any(IMPORT_UP.search(line) for line in text.splitlines() if not COMMENT_LINE.match(line))


def tree_rows(root):
    """The files (relative to web/) of the three folders that import a feature folder."""
    listed = git(root, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", *FOLDERS).stdout
    rows = set()
    for raw in listed.split(b"\0"):
        path = raw.decode()
        if not path.endswith((".ts", ".tsx")) or TEST_FILE.search(path):
            continue
        try:
            text = (root / path).read_text(encoding="utf-8", errors="replace")
        except OSError:
            continue  # listed but deleted in the working tree
        if imports_up(text):
            rows.add(path.removeprefix("web/"))
    return rows


def renames_since(root, rev):
    out = git(root, "diff", "--find-renames", "--name-status", "-z", rev, "--", "web", check=False).stdout
    fields = out.decode(errors="replace").split("\0")
    moved, i = {}, 0
    while i < len(fields):
        status = fields[i]
        if status.startswith(("R", "C")) and i + 2 < len(fields):
            if status.startswith("R"):
                moved[fields[i + 2].removeprefix("web/")] = fields[i + 1].removeprefix("web/")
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
    tree = tree_rows(root)

    print(f"{TAG}: {len(tree)} file(s) import a feature folder from components, lib or stores; "
          f"baseline holds {len(baseline)}")
    extra = sorted(tree - baseline)
    if extra:
        print(f"{TAG}: {len(extra)} file(s) import a feature folder and are not in the baseline; it can only fall:")
        for f in extra:
            print(f"  web/{f}: not in the baseline")
        print(f"{TAG}: move the shared code into lib/, or move the code up into the feature that "
              "owns it, instead of adding a row.")
        sys.exit(1)

    if args.write:
        (root / BASELINE).write_text(json.dumps(sorted(tree), indent=2) + "\n", encoding="utf-8")
        print(f"{TAG}: wrote {len(tree)} file(s) to {BASELINE}")
        return

    room = len(baseline - tree)
    if room:
        print(f"{TAG}: the baseline can fall by {room}: run scripts/check-import-boundary-ratchet.py --write")

    if args.base:
        if git(root, "rev-parse", "--verify", "--quiet", f"{args.base}^{{commit}}", check=False).returncode != 0:
            could_not_look(f"{args.base} is not a revision here")
        shown = git(root, "show", f"{args.base}:{BASELINE}", check=False)
        if shown.returncode != 0:
            print(f"{TAG}: the baseline is absent from {args.base}; initial landing, {len(baseline)} file(s), "
                  "nothing to compare")
            return
        base = load(shown.stdout.decode(), f"the baseline at {args.base}")
        moved = renames_since(root, args.base)
        added = []
        for f in sorted(baseline - base):
            old = moved.get(f)
            if old in base and old not in baseline:
                print(f"{TAG}: {old} moved to {f}; its row moved with it")
            else:
                added.append(f)
        print(f"{TAG}: baseline {len(baseline)} file(s); at {args.base} {len(base)}")
        if added:
            print(f"{TAG}: the baseline gained {len(added)} row(s); it can only fall:")
            for f in added:
                print(f"  web/{f}: a file the baseline did not hold")
            sys.exit(1)
        fell = len(base) - len(baseline)
        print(f"{TAG}: no row was added" + (f"; the baseline fell by {fell}" if fell > 0 else ""))
        return

    print(f"{TAG}: every importing file is a row")


if __name__ == "__main__":
    main()
