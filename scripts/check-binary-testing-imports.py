#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""No package of ours in the olivares binary imports the standard library's testing package.

A test seam that lives in production code (a setter guarded by testing.Testing(), a battery that takes a *testing.T)
ships in every binary, and a guard is all that keeps it from running there. Seams belong in _test.go files, in a
package only tests import (such as cliruntime/cliruntimetest), or behind the test-only tag olivares_testabi, which no
release build may carry (scripts/goreleaser-build-wrapper.sh). This check reads the graph Go would build:

    go list -e -deps -json ./cmd/olivares

once for each release target (linux and darwin on amd64 and arm64, CGO off, as .goreleaser.yaml builds them) with
-tags release and without tags (a development build), and fails when:

  - a package of a workspace module (ours) imports testing;
  - a package of a dependency imports testing and is not a row of the allowlist, .github/ci/binary-testing-allow.tsv;
  - a row names a version other than the one the graph has, or a package that no longer imports testing, or has no
    reason: a row stays true or goes.

    scripts/check-binary-testing-imports.py [--root DIR] [--allow FILE]

Exit 0: none; 1: a package above; 2: could not look (go list failed, a package of the graph could not be loaded for
another reason than the release build's embedded connector binaries, no package of ours in the graph, an allowlist
row that is not three fields). «Could not look» is never a pass.
"""

import argparse
import json
import os
import subprocess
import sys

MAIN = "./cmd/olivares"
TARGETS = [("linux", "amd64"), ("linux", "arm64"), ("darwin", "amd64"), ("darwin", "arm64")]
TAGS = ["release", ""]
# A release build embeds the connector binaries scripts/goreleaser-build-wrapper.sh compiles first; a checkout has
# none, so the embedding package reports its pattern as empty. Its imports are still read.
EMBED_PENDING = "cmd/olivares/firstparty"


def could_not_look(msg):
    print(f"COULD NOT LOOK: {msg}", file=sys.stderr)
    sys.exit(2)


def read_allow(path):
    rows = {}
    try:
        with open(path, encoding="utf-8") as f:
            lines = f.read().splitlines()
    except OSError as e:
        could_not_look(f"cannot read {path}: {e}")
    for n, line in enumerate(lines, 1):
        if not line.strip() or line.startswith("#"):
            continue
        fields = line.split("\t")
        if len(fields) != 3:
            could_not_look(f"{path}:{n}: want three tab-separated fields (package, module version, reason)")
        pkg, version, reason = (x.strip() for x in fields)
        if pkg in rows:
            could_not_look(f"{path}:{n}: {pkg} is listed twice")
        rows[pkg] = (version, reason, n)
    return rows


def packages(root, goos, goarch, tags):
    env = dict(os.environ, GOOS=goos, GOARCH=goarch, CGO_ENABLED="0")
    cmd = ["go", "list", "-e", "-deps", "-tags=" + tags,
           "-json=ImportPath,Standard,Module,Imports,Error", MAIN]
    proc = subprocess.run(cmd, cwd=root, env=env, capture_output=True, text=True)
    if proc.returncode != 0:
        could_not_look(f"{' '.join(cmd)} ({goos}/{goarch}) exited {proc.returncode}: {proc.stderr.strip()}")
    dec, text, i, out = json.JSONDecoder(), proc.stdout, 0, []
    while True:
        while i < len(text) and text[i].isspace():
            i += 1
        if i == len(text):
            return out
        try:
            obj, i = dec.raw_decode(text, i)
        except json.JSONDecodeError as e:
            could_not_look(f"go list ({goos}/{goarch} tags={tags!r}) printed something that is not JSON: {e}")
        out.append(obj)


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--root", default=".")
    ap.add_argument("--allow", default=None)
    args = ap.parse_args()
    allow_path = args.allow or os.path.join(args.root, ".github", "ci", "binary-testing-allow.tsv")
    allow = read_allow(allow_path)

    ours = {}     # package -> targets where it imports testing
    theirs = {}   # package -> (module version, targets)
    for goos, goarch in TARGETS:
        for tags in TAGS:
            target = f"{goos}/{goarch} tags={tags or '(none)'}"
            first_party = 0
            for p in packages(args.root, goos, goarch, tags):
                if p.get("Standard"):
                    continue
                path, mod, err = p.get("ImportPath", ""), p.get("Module") or {}, p.get("Error")
                if err and not (tags == "release" and path.endswith(EMBED_PENDING)
                                and "no matching files found" in err.get("Err", "")):
                    could_not_look(f"{target}: {path}: {err.get('Err', err)}")
                if mod.get("Main"):
                    first_party += 1
                if "testing" not in (p.get("Imports") or []):
                    continue
                if mod.get("Main"):
                    ours.setdefault(path, []).append(target)
                else:
                    version = mod.get("Version", "")
                    if mod.get("Replace"):
                        version = mod["Replace"].get("Version") or mod["Replace"].get("Path", "")
                    theirs.setdefault(path, (version, []))[1].append(target)
            if first_party == 0:
                could_not_look(f"{target}: no package of a workspace module in the graph of {MAIN}")

    failures = 0
    for path in sorted(ours):
        print(f"FAIL {path} imports testing and is built into olivares ({', '.join(ours[path])}): move the seam to a"
              " _test.go file, a package only tests import, or behind the test-only tag olivares_testabi")
        failures += 1
    for path in sorted(theirs):
        version, targets = theirs[path]
        row = allow.get(path)
        if row is None:
            print(f"FAIL {path}@{version} (a dependency) imports testing and is built into olivares"
                  f" ({', '.join(targets)}): not in {allow_path}; drop the dependency or add a row with the reason")
            failures += 1
        elif row[0] != version:
            print(f"FAIL {allow_path}:{row[2]}: {path} is listed at {row[0]}, the graph has {version}:"
                  " read the new version and update the row")
            failures += 1
        elif not row[1]:
            print(f"FAIL {allow_path}:{row[2]}: {path} has no reason")
            failures += 1
        else:
            print(f"ok   {path}@{version} imports testing: allowed ({row[1]})")
    for path in sorted(set(allow) - set(theirs)):
        print(f"FAIL {allow_path}:{allow[path][2]}: {path} no longer imports testing in the olivares graph:"
              " remove the row")
        failures += 1
    if failures:
        print(f"{failures} finding(s): packages in the olivares binary import testing")
        return 1
    print(f"ok: no package of ours in the olivares binary imports testing ({len(TARGETS)} targets x {len(TAGS)} tag sets)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
