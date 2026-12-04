#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Every Playwright config of the console is run by something.

    check-playwright-wired.py [ROOT]     (ROOT defaults to the repository this script is in)

A spec in a config that no workflow, Taskfile target or script names is never run, so it looks like
coverage and proves nothing. Each `web/playwright*.config.ts` must be named on a line that is not a
comment, in a workflow (`.github/workflows/*.yml`), in `Taskfile.yml`, in a shell or Node script of
`scripts/`, or in `web/package.json`. A mention in a spec or a document does not count. The default
config, `playwright.config.ts`, is run by a `playwright test` that names no `--config` and no `-c`.

Exit 0 when every config is named, 1 naming each one that is not, 2 when no config was found or a place
to look cannot be read (that is «could not look», never a pass).
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

DEFAULT = "playwright.config.ts"
PLAIN_RUN = re.compile(r"\bplaywright test\b")
OTHER_CONFIG = re.compile(r"(--config\b|\s-c\s)")

PLACES = (".github/workflows/*.yml", ".github/workflows/*.yaml", "Taskfile.yml", "scripts/*.sh",
          "scripts/*.mjs", "web/package.json")


def callers(root: Path) -> dict[Path, list[str]]:
    """Each readable file of PLACES with its lines that are not comments (`#` as the first character)."""
    found: dict[Path, list[str]] = {}
    for pattern in PLACES:
        for path in sorted(root.glob(pattern)):
            if not path.is_file():
                continue
            text = path.read_text(encoding="utf-8")
            found[path.relative_to(root)] = [line for line in text.splitlines() if not line.lstrip().startswith("#")]
    return found


def names(config: str, line: str) -> bool:
    """Whether this line runs the config: it names it, or (the default config) it runs plain `playwright test`."""
    if config in line:
        return True
    return config == DEFAULT and bool(PLAIN_RUN.search(line)) and not OTHER_CONFIG.search(line)


def main(argv: list[str]) -> int:
    root = Path(argv[1]) if len(argv) > 1 else Path(__file__).resolve().parent.parent
    configs = sorted((root / "web").glob("playwright*.config.ts"))
    if not configs:
        print("check-playwright-wired: found no web/playwright*.config.ts under %s: could not look" % root,
              file=sys.stderr)
        return 2
    try:
        places = callers(root)
    except (OSError, UnicodeDecodeError) as err:
        print("check-playwright-wired: a workflow, Taskfile or script cannot be read (%s): could not look"
              % type(err).__name__, file=sys.stderr)
        return 2
    if not places:
        print("check-playwright-wired: found no workflow, Taskfile or script under %s: could not look" % root,
              file=sys.stderr)
        return 2
    failed = 0
    for config in configs:
        named = [str(path) for path, lines in places.items() if any(names(config.name, line) for line in lines)]
        if not named:
            failed += 1
            print("check-playwright-wired: web/%s is named by no workflow, Taskfile target or script: "
                  "wire it, or delete it with its specs" % config.name, file=sys.stderr)
    if failed:
        return 1
    print("check-playwright-wired: %d config(s), each run by a workflow, Taskfile target or script" % len(configs))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
