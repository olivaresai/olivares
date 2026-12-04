#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Select uncovered race groups from the input keys and successful job records."""

import argparse
import csv
import io
import json
import math
import re
from dataclasses import dataclass
from datetime import datetime, timezone
from pathlib import Path


COLUMNS = ("group", "key", "commit", "run_id", "attempt", "job_id", "finished", "minutes")


@dataclass(frozen=True)
class Record:
    group: str
    key: str
    commit: str
    run_id: int
    attempt: int
    job_id: int
    finished: datetime
    minutes: int


def read_records(data):
    table = csv.DictReader(io.StringIO(data), delimiter="\t")
    if tuple(table.fieldnames or ()) != COLUMNS:
        raise ValueError("unexpected race ledger header")
    records = {}
    for row in table:
        if set(row) != set(COLUMNS) or any(not x for x in row.values()):
            raise ValueError(f"incomplete race ledger row {table.line_num}")
        if (not re.fullmatch(r"[a-z0-9][a-z0-9-]*(#[a-z0-9-]+)?", row["group"])
                or not re.fullmatch(r"[0-9a-f]{64}", row["key"])
                or not re.fullmatch(r"[0-9a-f]{40}", row["commit"])):
            raise ValueError(f"invalid group, key or commit at row {table.line_num}")
        numbers = [int(row[k]) for k in ("run_id", "attempt", "job_id", "minutes")]
        finished = datetime.fromisoformat(row["finished"])
        if min(numbers) <= 0 or finished.utcoffset() is None:
            raise ValueError(f"invalid job or timestamp at row {table.line_num}")
        record = Record(row["group"], row["key"], row["commit"], *numbers[:3], finished, numbers[3])
        previous = records.setdefault(record.job_id, record)
        if previous != record:
            raise ValueError(f"conflicting evidence for job {record.job_id}")
    return list(records.values())


def select(plan, records, budget, day):
    """A candidate takes every missing key. The nightly spends at most its budget."""
    covered = {(r.group, r.key) for r in records}
    latest = {}
    for record in sorted(records, key=lambda r: (r.finished, r.job_id)):
        latest[record.group] = record
    if not plan:
        raise ValueError("empty race plan")
    for group, entry in plan.items():
        if not re.fullmatch(r"[0-9a-f]{64}", entry["key"]) or not math.isfinite(entry["minutes"]) or entry["minutes"] <= 0:
            raise ValueError(f"invalid race plan for {group}")
    missing = sorted(name for name, entry in plan.items() if (name, entry["key"]) not in covered)
    if budget is None or not missing:
        return missing
    if budget <= 0:
        raise ValueError("empty nightly budget")
    # Rotate equal-age groups: a permanently failing group has no green row,
    # but cannot monopolize the first slot every night.
    offset = day % len(missing)
    missing = missing[offset:] + missing[:offset]
    never = datetime.min.replace(tzinfo=timezone.utc)
    missing.sort(key=lambda n: latest[n].finished if n in latest else never)
    selected = []
    for name in missing:
        cost = latest[name].minutes if name in latest else math.ceil(plan[name]["minutes"])
        if cost <= budget:
            selected.append(name)
            budget -= cost
    if not selected:
        raise ValueError("nightly budget cannot accommodate any missing group")
    return selected


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("plan", type=Path)
    parser.add_argument("ledger", type=Path)
    parser.add_argument("--budget", type=int)
    args = parser.parse_args()
    plan = json.loads(args.plan.read_text())
    records = read_records(args.ledger.read_text())
    print(json.dumps(select(plan, records, args.budget, datetime.now(timezone.utc).date().toordinal())))


if __name__ == "__main__":
    main()
