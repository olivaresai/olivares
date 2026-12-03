#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Write and verify the footage manifest: one JSON line per raw file.

    manifest.py add [--dry-run] --manifest M FILE   append FILE's line (or print it, with --dry-run)
    manifest.py verify --manifest M                 hash every shipped file again

`add` reads two sidecars beside FILE, written by the recorder and by the redaction check:
FILE.take.json (journey, step, surface, edition, theme, recorder, rc, started_at, ended_at,
resolution, unit, fps and anything else the recorder measured) and FILE.redaction.json. A file
with no redaction report, or whose bytes changed after the check, gets no line: it never ran the
check that lets it leave the lab. A file the check failed gets a line with "shipped": false, so
the manifest also says what was quarantined and why (rule names and places, never a value).

Exit status: 0 written or verified, 1 refused or a mismatch, 2 bad usage.
"""
import argparse
import fcntl
import hashlib
import json
import os
import re
import sys

SCHEMA = "olivares-footage/1"
SURFACES = {"console", "cli", "server"}
EDITIONS = {"community", "engineer", "business"}
JOURNEY = re.compile(r"^J[1-9]$")
STEP = re.compile(r"^[A-Za-z0-9][A-Za-z0-9.-]{0,15}$")
SHA40 = re.compile(r"^[0-9a-f]{40}$")
STAMP = re.compile(r"^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z$")
SIZE = re.compile(r"^\d+x\d+$")
RESULTS = {"pass", "fail", "could-not-look"}


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for block in iter(lambda: f.read(1 << 20), b""):
            h.update(block)
    return h.hexdigest()


def problems(take, report, digest):
    """Everything wrong with a take and its report, as sentences; empty when the line may be written."""
    bad = []
    if not JOURNEY.match(str(take.get("journey", ""))):
        bad.append("journey must be J1 to J9")
    if not STEP.match(str(take.get("step", ""))):
        bad.append("step must be a short step id such as 3 or B-R1")
    if take.get("surface") not in SURFACES:
        bad.append("surface must be one of %s" % ", ".join(sorted(SURFACES)))
    if take.get("edition") not in EDITIONS:
        bad.append("edition must be one of %s" % ", ".join(sorted(EDITIONS)))
    rc = take.get("rc") or {}
    for repo in ("dev", "enterprise"):
        if not SHA40.match(str(rc.get(repo, ""))):
            bad.append("rc.%s must be the 40-character commit of the release candidate" % repo)
    for key in ("started_at", "ended_at"):
        if not STAMP.match(str(take.get(key, ""))):
            bad.append("%s must be a UTC timestamp such as 2026-11-20T10:00:00Z" % key)
    if not bad and take["ended_at"] < take["started_at"]:
        bad.append("ended_at is before started_at")
    if not SIZE.match(str(take.get("resolution", ""))) or take.get("unit") not in ("px", "cells"):
        bad.append("resolution must be WxH with unit px or cells")
    if not take.get("recorder"):
        bad.append("recorder is missing")
    if report.get("result") not in RESULTS:
        bad.append("the redaction report has no result")
    elif report.get("sha256") != digest:
        bad.append("the file changed after its redaction check; check it again")
    return bad


def line_for(path, take, report, digest):
    shipped = report["result"] == "pass"
    return {
        "schema": SCHEMA,
        "file": os.path.basename(path),
        "dir": os.path.basename(os.path.dirname(os.path.abspath(path))),
        "sha256": digest,
        "bytes": os.path.getsize(path),
        "journey": take["journey"],
        "step": str(take["step"]),
        "surface": take["surface"],
        "edition": take["edition"],
        "theme": take.get("theme"),
        "rc": {"dev": take["rc"]["dev"], "enterprise": take["rc"]["enterprise"]},
        "recorder": take["recorder"],
        "started_at": take["started_at"],
        "ended_at": take["ended_at"],
        "resolution": take["resolution"],
        "unit": take["unit"],
        "fps": take.get("fps"),
        "measured": take.get("measured", {}),
        "redaction": {k: report.get(k) for k in ("result", "checker", "deny_lists", "values", "ocr", "findings")},
        "shipped": shipped,
    }


def read_json(path):
    with open(path, encoding="utf-8") as f:
        return json.load(f)


def add(args):
    path = args.file
    try:
        take = read_json(path + ".take.json")
    except (OSError, ValueError) as err:
        print("manifest: no readable take sidecar for %s (%s)" % (path, type(err).__name__), file=sys.stderr)
        return 1
    try:
        report = read_json(path + ".redaction.json")
    except (OSError, ValueError):
        print("manifest: %s has no redaction report; run redaction-check.py first" % path, file=sys.stderr)
        return 1
    digest = sha256(path)
    bad = problems(take, report, digest)
    if bad:
        for sentence in bad:
            print("manifest: %s: %s" % (path, sentence), file=sys.stderr)
        return 1
    text = json.dumps(line_for(path, take, report, digest), sort_keys=True, ensure_ascii=False)
    if args.dry_run:
        print(text)
        return 0
    with open(args.manifest, "a", encoding="utf-8") as f:
        fcntl.flock(f, fcntl.LOCK_EX)
        f.write(text + "\n")
    print("manifest: %s %s %s" % ("shipped" if report["result"] == "pass" else "QUARANTINED", path, digest))
    return 0


def verify(args):
    root = os.path.dirname(os.path.abspath(args.manifest))
    bad = n = 0
    with open(args.manifest, encoding="utf-8") as f:
        for number, raw in enumerate(f, 1):
            entry = json.loads(raw)
            if entry.get("schema") != SCHEMA:
                print("manifest: line %d has schema %r" % (number, entry.get("schema")), file=sys.stderr)
                bad += 1
                continue
            if not entry["shipped"]:
                continue
            n += 1
            path = os.path.join(root, "raw", entry["journey"], entry["file"])
            try:
                ok = sha256(path) == entry["sha256"]
            except OSError:
                ok = False
            if not ok:
                print("manifest: line %d: %s is missing or changed" % (number, path), file=sys.stderr)
                bad += 1
    print("manifest: %d shipped file(s) checked, %d problem(s)" % (n, bad))
    return 1 if bad else 0


def main(argv):
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    sub = ap.add_subparsers(dest="cmd", required=True)
    a = sub.add_parser("add")
    a.add_argument("--manifest", required=True)
    a.add_argument("--dry-run", action="store_true")
    a.add_argument("file")
    v = sub.add_parser("verify")
    v.add_argument("--manifest", required=True)
    args = ap.parse_args(argv)
    return add(args) if args.cmd == "add" else verify(args)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
