#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Every Playwright config of the console reports a failure on its first attempt.

    check-playwright-configs.py [ROOT]     (ROOT defaults to the repository this script is in)

Each `web/playwright*.config.ts` must say `retries: 0`, exactly once, and set no other `retries:`
(a project override included). A retry turns a first-attempt red into a green that nobody
reads: the main config said `retries: process.env.CI ? 1 : 0`, so `scripts/web-e2e.sh` and
`docs-captures.sh`, which pass no `--retries`, hid every flake they met in CI.

Exit 0 when every config passes, 1 naming each config (and line) that does not, 2 when no config was
found or one cannot be read (that is «could not look», never a pass).
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

RETRIES = re.compile(r"^\s*retries\s*:\s*(?P<value>[^,\n]*?)\s*,?\s*$", re.MULTILINE)


def problems(text: str) -> list[tuple[int, str]]:
    """What is wrong with one config's retries, as (line, sentence); empty when it is `retries: 0` once.
    Line 0 names the file as a whole (a key that is missing has no line)."""
    found = [(text.count("\n", 0, m.start("value")) + 1, m.group("value")) for m in RETRIES.finditer(text)]
    if not found:
        return [(0, "sets no `retries:` (say `retries: 0`, so the next edit cannot add one quietly)")]
    out = [(line, "sets `retries: %s`, want `retries: 0`" % value) for line, value in found if value != "0"]
    if not out and len(found) > 1:
        out.append((found[1][0], "sets `retries:` %d times, want once" % len(found)))
    return out


def main(argv: list[str]) -> int:
    root = Path(argv[1]) if len(argv) > 1 else Path(__file__).resolve().parent.parent
    configs = sorted((root / "web").glob("playwright*.config.ts"))
    if not configs:
        print("check-playwright-configs: found no web/playwright*.config.ts under %s: could not look" % root,
              file=sys.stderr)
        return 2
    failed = 0
    for config in configs:
        name = config.relative_to(root)
        try:
            text = config.read_text(encoding="utf-8")
        except (OSError, UnicodeDecodeError) as err:
            print("check-playwright-configs: %s cannot be read (%s): could not look" % (name, type(err).__name__),
                  file=sys.stderr)
            return 2
        for line, problem in problems(text):
            failed += 1
            where = "%s:%d" % (name, line) if line else str(name)
            print("check-playwright-configs: %s %s" % (where, problem), file=sys.stderr)
    if failed:
        return 1
    print("check-playwright-configs: %d config(s), each with `retries: 0`" % len(configs))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
