#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The English console catalogs name no edition without «AI».

Reads every string of web/src/**/i18n/en.json and web/src/lib/i18n/locales/en/*.json. A string that says
«Olivares Business», «Olivares Engineer», «Olivares Community» or «Olivares Enterprise» fails with file, key
path and the form to write. The engine's own strings are held by core/api/edition_names_test.go.

Run:  python3 -I scripts/test-console-edition-names.py
"""

import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
WEB = ROOT / "web" / "src"
WRONG = re.compile(r"Olivares (Business|Engineer|Community|Enterprise)\b")


def catalogs():
    found = sorted(WEB.glob("**/i18n/en.json")) + sorted((WEB / "lib" / "i18n" / "locales" / "en").glob("*.json"))
    return [p for p in dict.fromkeys(found)]


def strings(node, path=""):
    if isinstance(node, str):
        yield path, node
    elif isinstance(node, dict):
        for k, v in node.items():
            yield from strings(v, f"{path}.{k}" if path else k)
    elif isinstance(node, list):
        for i, v in enumerate(node):
            yield from strings(v, f"{path}[{i}]")


def problems(files):
    out = []
    for f in files:
        for key, text in strings(json.loads(f.read_text(encoding="utf-8"))):
            m = WRONG.search(text)
            if m:
                out.append(f"{f.relative_to(ROOT)}: {key}: «{m.group(0)}»: write «{m.group(0).replace('Olivares ', 'Olivares AI ', 1)}»")
    return out


def main():
    # The check must be able to fail: a planted string is found.
    planted = list(strings({"a": {"b": ["Requires Olivares Business."]}}))
    assert planted == [("a.b[0]", "Requires Olivares Business.")] and WRONG.search(planted[0][1]), "the matcher is broken"
    assert not WRONG.search("Requires Olivares AI Business."), "the matcher refuses the right form"
    files = catalogs()
    if len(files) < 50:
        print(f"test-console-edition-names: could not look: only {len(files)} English catalogs under {WEB}", file=sys.stderr)
        return 2
    found = problems(files)
    if found:
        print(f"test-console-edition-names: {len(found)} string(s) name an edition without «AI»:", file=sys.stderr)
        for line in found:
            print("  " + line, file=sys.stderr)
        return 1
    print(f"test-console-edition-names: CLEAN, {len(files)} English catalogs read.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
