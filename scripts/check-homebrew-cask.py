#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""check-homebrew-cask.py --version V --checksums FILE CASK — the cask names release V and exactly its four platform
archives, each with the digest the release's checksums.txt lists.

release.yml's publish-homebrew job runs it on the cask phase 1 generated, before it pushes that cask to the tap: a
cask of another build, version or archive set never reaches the tap. The shape is GoReleaser's, the one the channel
parity check reads in the published tap: one `version "V"` row, and for darwin and linux, amd64 and arm64,
`sha256 "<digest>"` followed by `url "…/olivares_#{version}_<os>_<arch>.tar.gz"`; any other url or sha256 row is a
finding.

Exit 0 bound, 1 a finding, 2 could not look.
"""
import argparse
import re
import sys

ARCHIVES = ("darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64")
RELEASE = re.compile(r"[0-9]+\.[0-9]+\.[0-9]+")
VERSION_ROW = re.compile(r'^\s*version "([^"]*)"\s*$', re.MULTILINE)
ARCHIVE_ROW = re.compile(r'^\s*sha256 "([0-9a-f]{64})"\s*\n\s*url "[^"\n]*/'
                         r'(olivares_#\{version\}_(?:darwin|linux)_(?:amd64|arm64)\.tar\.gz)"', re.MULTILINE)
ANY_ROW = re.compile(r'^\s*(?:url|sha256)\b', re.MULTILINE)
SUM = re.compile(r"([0-9a-f]{64})  ([A-Za-z0-9][A-Za-z0-9._+-]*)")


def checksums(text):
    values = {}
    for number, line in enumerate(text.splitlines(), 1):
        match = SUM.fullmatch(line)
        if not match:
            raise ValueError(f"checksums.txt:{number} is malformed")
        digest, name = match.groups()
        if name in values:
            raise ValueError(f"checksums.txt lists {name} twice")
        values[name] = digest
    if not values:
        raise ValueError("checksums.txt is empty")
    return values


def findings(cask, version, sums):
    versions = VERSION_ROW.findall(cask)
    if versions != [version]:
        yield f"the cask's version rows are {versions!r}, not [{version!r}]"
        return
    rows = ARCHIVE_ROW.findall(cask)
    if len(ANY_ROW.findall(cask)) != 2 * len(rows):
        yield "the cask has a url or sha256 row that is not one of the release's archives"
    named = {}
    for digest, templated in rows:
        name = templated.replace("#{version}", version)
        if name in named:
            yield f"the cask names {name} twice"
        named[name] = digest
    wanted = {f"olivares_{version}_{arch}.tar.gz" for arch in ARCHIVES}
    if set(named) != wanted:
        yield f"the cask's archives differ from the release's: {sorted(set(named) ^ wanted)}"
    for name in sorted(set(named) & wanted):
        if sums.get(name) != named[name]:
            yield f"{name}: the cask's sha256 {named[name]} is not the digest checksums.txt lists ({sums.get(name)})"


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("--version", required=True)
    parser.add_argument("--checksums", required=True)
    parser.add_argument("cask")
    args = parser.parse_args(argv)
    if not RELEASE.fullmatch(args.version):
        print(f"check-homebrew-cask: {args.version!r} is not a release version (bare MAJOR.MINOR.PATCH)")
        return 1
    try:
        with open(args.checksums, encoding="utf-8") as handle:
            sums_text = handle.read()
        with open(args.cask, encoding="utf-8") as handle:
            cask = handle.read()
    except (OSError, UnicodeError) as exc:
        print(f"check-homebrew-cask: COULD NOT LOOK — {exc}")
        return 2
    try:
        sums = checksums(sums_text)
    except ValueError as exc:
        print(f"check-homebrew-cask: {exc}")
        return 1
    found = list(findings(cask, args.version, sums))
    for finding in found:
        print(f"check-homebrew-cask: {finding}")
    if not found:
        print(f"check-homebrew-cask: the cask names {args.version} and its {len(ARCHIVES)} archives with the "
              "digests of the release's checksums.txt")
    return 1 if found else 0


if __name__ == "__main__":
    sys.exit(main())
