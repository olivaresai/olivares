#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.

"""The measured seconds of the root package's race tests, and the root shards they fill.

race-full splits the root package of cmd/olivares across `root_shards` (scripts/race-groups.json): a test the
measurement holds is packed by its seconds, any other by a hash of its name (scripts/lib/test_name_shard.py).

    race-root-seconds.py measure [--source TEXT]... FILE...  > .github/ci/race-root-seconds.tsv
    race-root-seconds.py shards MINUTES

`measure` reads `go test -json` output (race-full's race-root-*.jsonl artifacts; other lines are skipped) and prints
each top-level test's seconds; a later FILE wins for a test both hold. A test that never ended in any FILE (the run was
cut) gets the time from its start, or its resumption after t.Parallel paused it, to the file's last event: a lower bound.
A test paused and never resumed did not run and is left out, so it goes by its name. `--source` lines name where the files came
from, as comments in the header.

`shards` rewrites `root_shards` with the fewest shards whose packed seconds stay within MINUTES each; a single test longer
than that gets a shard of its own. Each shard's `minutes_est` is its packed time.
Exit 0 written, 1 a refusal, 2 could not look.
"""

import argparse
import importlib.util
import json
import math
import string
import sys
from datetime import datetime
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SPEC = ROOT / "scripts/race-groups.json"
_helper = importlib.util.spec_from_file_location("test_name_shard", ROOT / "scripts/lib/test_name_shard.py")
sharder = importlib.util.module_from_spec(_helper)
_helper.loader.exec_module(sharder)


def when(stamp):
    return datetime.fromisoformat(stamp.replace("Z", "+00:00"))


def measure_file(path, package):
    """Two maps of top-level test -> seconds from one go test -json stream: the tests that ended, and the lower bound
    of those cut while running (from their start, or from their resumption after t.Parallel paused them, to the file's
    last event). A test paused and never resumed did not run: it is in neither."""
    ended, running, last = {}, {}, None
    with open(path, encoding="utf-8", errors="replace") as handle:
        for line in handle:
            if not line.startswith("{"):
                continue
            try:
                event = json.loads(line)
            except ValueError:
                continue
            if event.get("Package") != package:
                continue
            if event.get("Time"):
                last = when(event["Time"])
            test = event.get("Test", "")
            if not test or "/" in test:
                continue
            action = event["Action"]
            if action in ("run", "cont") and event.get("Time"):
                running[test] = when(event["Time"])
            elif action == "pause":
                running.pop(test, None)
            elif action in ("pass", "fail", "skip"):
                ended[test] = float(event.get("Elapsed", 0.0))
                running.pop(test, None)
    cut = {test: (last - start).total_seconds() for test, start in running.items() if last is not None}
    return ended, cut


def shard_names(count):
    """root-a … root-z, root-aa … root-az, root-ba …: the names race-full has always used."""
    names = []
    for index in range(count):
        letters, n = "", index + 1
        while n:
            n, rest = divmod(n - 1, 26)
            letters = string.ascii_lowercase[rest] + letters
        names.append("root-" + letters)
    return names


def fits(where, load, limit):
    """Every shard is within the limit, or holds a single test longer than it."""
    alone = {}
    for shard in where.values():
        alone[shard] = alone.get(shard, 0) + 1
    return all(seconds <= limit or alone.get(shard) == 1 for shard, seconds in load.items())


def main():
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    sub = parser.add_subparsers(dest="command", required=True)
    m = sub.add_parser("measure")
    m.add_argument("--source", action="append", default=[])
    m.add_argument("files", nargs="+")
    s = sub.add_parser("shards")
    s.add_argument("minutes", type=float)
    args = parser.parse_args()
    spec = json.loads(SPEC.read_text(encoding="utf-8"))

    if args.command == "measure":
        seconds, bounds = {}, {}
        for path in args.files:
            try:
                ended, cut = measure_file(path, spec["root_package"])
            except OSError as exc:
                print(f"race-root-seconds: COULD NOT LOOK — {exc}", file=sys.stderr)
                return 2
            seconds.update(ended)
            for test, bound in cut.items():
                bounds[test] = max(bound, bounds.get(test, 0.0))
        for test, bound in bounds.items():
            seconds.setdefault(test, bound)
        if not seconds:
            print("race-root-seconds: COULD NOT LOOK — no top-level test of %s in the files" % spec["root_package"],
                  file=sys.stderr)
            return 2
        print("# Seconds of each top-level race test of %s, from `go test -json` (scripts/race-root-seconds.py)."
              % spec["root_package"])
        print("# race-groups.sh packs these tests into root_shards by these seconds; a test not here goes by its name.")
        for source in args.source:
            print("# source: " + source)
        for test in sorted(seconds):
            print(f"{test}\t{seconds[test]:.1f}")
        return 0

    limit = args.minutes * 60
    try:
        seconds = sharder.read_seconds(ROOT / spec["root_seconds"])
    except (OSError, ValueError) as exc:
        print(f"race-root-seconds: COULD NOT LOOK — {exc}", file=sys.stderr)
        return 2
    total = sum(max(v, sharder.FLOOR_SECONDS) for v in seconds.values())
    count = max(1, math.ceil(total / limit))
    while True:
        names = shard_names(count)
        where, load = sharder.pack(names, seconds)
        if fits(where, load, limit):
            break
        count += 1
    spec["root_shards"] = [{"name": n, "minutes_est": round(load[n] / 60, 1)} for n in names]
    SPEC.write_text(json.dumps(spec, indent=2) + "\n", encoding="utf-8")
    print("race-root-seconds: %d root shard(s) within %.0f min each; the fullest holds %.1f min"
          % (count, args.minutes, max(load.values()) / 60))
    return 0


if __name__ == "__main__":
    sys.exit(main())
