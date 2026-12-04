#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""The fixed sleeps of the browser suites only fall.

    check-playwright-sleeps.py [ROOT]     (ROOT defaults to the repository this script is in)

A fixed sleep waits for time, not for the page: it is slow when the page is ready and wrong when the page
is not. Each one is replaced by a wait on state (a web-first assertion, `expect.poll`, a response or a
locator) as its spec is touched. This counts, per file under `web/e2e*`, the lines that name the fixed-sleep
call, the way the issue measures it (`grep -rn <call> web/e2e* | wc -l`), and holds each file to the floor
committed in `scripts/playwright-sleeps.txt` (`<count> <path under web/>`; a file not listed has a floor of 0):

  * more lines than the floor: a sleep was added;
  * fewer than the floor: the floor is stale, lower it so it cannot rise again;
  * floors that add up to BOUND (49, the count the issue was written against) or more are no progress.

A listed file that is not in the tree is skipped: the Community export withholds some specs and keeps the list.

Exit 0 when every file is at its floor, 1 naming each difference, 2 when no `web/e2e*` directory or no
readable floor was found (that is «could not look», never a pass).
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

CALL = b"waitForTimeout"
BOUND = 49
FLOOR = "scripts/playwright-sleeps.txt"
ROW = re.compile(r"^(?P<count>[1-9][0-9]*) (?P<path>e2e[\w.-]*/\S+)$")


def counts(root: Path) -> dict[str, int] | None:
    """Per file under web/e2e*, the lines naming the call (files with none are left out); None with no directory."""
    directories = sorted(path for path in (root / "web").glob("e2e*") if path.is_dir())
    if not directories:
        return None
    found: dict[str, int] = {}
    for directory in directories:
        for path in sorted(directory.rglob("*")):
            if path.is_file():
                lines = sum(CALL in line for line in path.read_bytes().splitlines())
                if lines:
                    found[path.relative_to(root / "web").as_posix()] = lines
    return found


def floors(root: Path) -> dict[str, int] | None:
    """The committed floors; None when a line is neither a comment nor `<count> <path>` or a path is listed twice."""
    found: dict[str, int] = {}
    for line in (root / FLOOR).read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        row = ROW.match(line)
        if not row or row["path"] in found:
            return None
        found[row["path"]] = int(row["count"])
    return found


def main(argv: list[str]) -> int:
    root = Path(argv[1]) if len(argv) > 1 else Path(__file__).resolve().parent.parent
    try:
        have = counts(root)
        want = floors(root)
    except (OSError, UnicodeDecodeError) as err:
        print("check-playwright-sleeps: %s cannot be read (%s): could not look" % (FLOOR, type(err).__name__),
              file=sys.stderr)
        return 2
    if have is None:
        print("check-playwright-sleeps: found no web/e2e* under %s: could not look" % root, file=sys.stderr)
        return 2
    if want is None:
        print("check-playwright-sleeps: %s has a line that is not `<count> <path>`, or a path twice: could not "
              "look" % FLOOR, file=sys.stderr)
        return 2
    failed = 0
    if sum(want.values()) >= BOUND:
        failed += 1
        print("check-playwright-sleeps: the floors in %s add up to %d; they must stay below %d"
              % (FLOOR, sum(want.values()), BOUND), file=sys.stderr)
    for path in sorted(set(have) | set(want)):
        now, floor = have.get(path, 0), want.get(path, 0)
        if now > floor:
            failed += 1
            print("check-playwright-sleeps: web/%s names the fixed sleep on %d lines, the floor is %d: wait on "
                  "state instead of adding a sleep" % (path, now, floor), file=sys.stderr)
        elif now < floor and (root / "web" / path).is_file():
            failed += 1
            print("check-playwright-sleeps: web/%s names the fixed sleep on %d lines, the floor is %d: lower "
                  "it in %s so it only falls" % (path, now, floor, FLOOR), file=sys.stderr)
    if failed:
        return 1
    print("check-playwright-sleeps: %d line(s) name the fixed sleep in %d file(s), each at its floor"
          % (sum(have.values()), len(have)))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
