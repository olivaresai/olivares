#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The sessions API of the console is imported from its public entry, web/src/lib/api/sessions/.

The sessions types, the typed client (`agentOpsApi`, `agentOpsKeys`), the authority boundary hook, the engine tool
list and the two readers of the launch-readiness and host-tools answers used to live inside web/src/features/agentops/,
so every other feature, every component and the shell imported a feature to reach the engine's sessions plane. They
now live in web/src/lib/api/sessions/, below the features, and the old paths are one-line re-exports kept for one
release (the Business overlay and any code written against them).

This holds three things, in git and without a console build:

  1. No file of web/ names an old path: not an import, an export-from, a dynamic import(), a `typeof import()`, nor
     a vi.mock/vi.doMock/vi.importActual specifier, absolute (`@/features/agentops/api`) or relative (`./api` from a
     file of agentops, `../src/features/agentops/types` from an e2e file). A test that mocks the old path while the
     code under test imports the new one mocks nothing, so the specifier must be the same everywhere.
  2. An old path that still exists only re-exports its new module (comments and blank lines aside): one
     `export * from '@/lib/api/sessions/<name>'` line, or `export { … }` and `export type { … }` statements from that
     module only (api.ts names what it hands on: the DTO census refuses a star re-export of the API client). The
     code does not live in two places.
  3. Every module of the entry exists, and none of them imports a feature folder (the entry stays below the features).

    scripts/check-sessions-api-entry.py [--root DIR]

Exit 0: clean; 1: a reference, a shim that holds code, a missing module or an import up; 2: could not look.
"""

import argparse
import os
from pathlib import Path
import re
import subprocess
import sys

MOVED = ("types", "api", "auth-boundary", "engine-tools", "launch-readiness", "host-tools")
OLD = "web/src/features/agentops"
NEW = "web/src/lib/api/sessions"
SUFFIXES = (".ts", ".tsx", ".mts", ".js", ".mjs", ".jsx")
TAG = "sessions-api-entry"
SPEC = re.compile(
    r"""(?:\bfrom\s*|\bimport\s*\(\s*|\bimport\s+|vi\.(?:mock|doMock|unmock|doUnmock|importActual|importMock)\s*"""
    r"""(?:<[^>]*>)?\s*\(\s*|\brequire\s*\(\s*)(?P<q>['"])(?P<spec>[^'"\n]+)(?P=q)""")
IMPORTS_FEATURE = re.compile(
    r"""(?:\bfrom\s*|\bimport\s*\(\s*)['"](?:@/features(?:/|['"])|(?:\.{1,2}/)+(?:[A-Za-z0-9_.-]+/)*features/)""")
COMMENT_LINE = re.compile(r"^\s*(?://|/\*|\*)")
SHIM_STAR = re.compile(r"export \* from '@/lib/api/sessions/(?P<name>[a-z-]+)'")
SHIM_NAMED = re.compile(r"export (?:type )?\{[\w\s,]*\} from '@/lib/api/sessions/(?P<name>[a-z-]+)'")


def could_not_look(why):
    print(f"{TAG}: COULD NOT LOOK: {why}", file=sys.stderr)
    sys.exit(2)


def tracked(root):
    env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
    done = subprocess.run(["git", "-c", "core.quotepath=off", "ls-files", "-z", "--cached", "--others",
                           "--exclude-standard", "--", "web"], cwd=root, env=env, capture_output=True)
    if done.returncode != 0:
        could_not_look("git ls-files failed: " + done.stderr.decode(errors="replace").strip())
    return [p for p in done.stdout.decode().split("\0") if p.endswith(SUFFIXES)]


def resolve(root, source, spec):
    """The repository-relative path a specifier of `source` names, without a suffix; None for a package."""
    if spec.startswith("@/"):
        return os.path.normpath("web/src/" + spec[2:])
    if spec.startswith("."):
        return os.path.normpath(os.path.join(os.path.dirname(source), spec))
    return None


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("--root", default=str(Path(__file__).resolve().parent.parent))
    root = Path(ap.parse_args().root)
    if not (root / "web").is_dir():
        could_not_look("web/ is not here")
    files = tracked(root)
    old = {f"{OLD}/{name}" for name in MOVED}
    problems = []
    references = []
    for path in files:
        try:
            text = (root / path).read_text(encoding="utf-8", errors="replace")
        except OSError:
            continue  # listed but deleted in the working tree
        for m in SPEC.finditer(text):
            target = resolve(root, path, m["spec"])
            if target is None:
                continue
            target = re.sub(r"\.(?:ts|tsx|mts|js|mjs|jsx)$", "", target)
            if target in old:
                references.append(f"  {path}:{text.count(chr(10), 0, m.start()) + 1}: {m['spec']}")
        if path.startswith(NEW + "/"):
            for number, line in enumerate(text.splitlines(), 1):
                if not COMMENT_LINE.match(line) and IMPORTS_FEATURE.search(line):
                    problems.append(f"  {path}:{number}: {path} imports a feature; the entry stays below the features")
    if references:
        problems.insert(0, f"{len(references)} reference(s) to an old path of the sessions API; import "
                           f"@/lib/api/sessions/<name> instead (the specifier of a mock too):\n"
                           + "\n".join(references))
    for name in MOVED:
        if not (root / NEW / f"{name}.ts").is_file():
            problems.append(f"  {NEW}/{name}.ts is missing")
        shim = root / OLD / f"{name}.ts"
        if shim.is_file():
            code = " ".join(l.strip() for l in shim.read_text(encoding="utf-8", errors="replace").splitlines()
                            if l.strip() and not COMMENT_LINE.match(l))
            code = re.sub(r"\s+", " ", re.sub(r"\{\s*", "{ ", re.sub(r"\s*\}", " }", code))).strip()
            parts = [p.strip() for p in re.split(r"(?<=')\s*;?\s*(?=export\b)|;\s*$", code) if p.strip()]
            ok = bool(parts) and (
                (len(parts) == 1 and (m := SHIM_STAR.fullmatch(parts[0])) and m["name"] == name)
                or all((m := SHIM_NAMED.fullmatch(p)) and m["name"] == name for p in parts))
            if not ok:
                problems.append(f"  {OLD}/{name}.ts is not a re-export of {NEW}/{name}.ts alone")
    if problems:
        print(f"{TAG}: the sessions API is not behind its entry:")
        print("\n".join(problems))
        sys.exit(1)
    print(f"{TAG}: no file names the old paths; {len(MOVED)} modules in {NEW}, none imports a feature")


if __name__ == "__main__":
    main()
