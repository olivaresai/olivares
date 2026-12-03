# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.

"""Deterministic test-name assignment for the existing CI shard readers."""

import hashlib
import os
import re
from collections.abc import Sequence


def assign(domain: str, shards: Sequence[str], tests: Sequence[str]) -> dict[str, list[str]]:
    """Assign every test exactly once, without moving it when another test is added."""
    if not domain:
        raise ValueError("the assignment domain is empty")
    if not shards or any(not shard for shard in shards):
        raise ValueError("at least one named shard is required")
    if len(set(shards)) != len(shards):
        raise ValueError("shard names must be unique")
    if len(set(tests)) != len(tests):
        raise ValueError("the test inventory contains a duplicate row")
    if any(not test for test in tests):
        raise ValueError("the test inventory contains an empty name")

    assigned = {shard: [] for shard in shards}
    for test in tests:
        digest = hashlib.sha256(domain.encode("utf-8") + b"\0" + test.encode("utf-8")).digest()
        shard = shards[int.from_bytes(digest[:8], "big") % len(shards)]
        assigned[shard].append(test)
    return {shard: sorted(names) for shard, names in assigned.items()}


# A measured test costs at least this much: setup and teardown are never free, and without a floor
# the hundreds of tests measured near 0 s would all land on whichever shard is least loaded last.
FLOOR_SECONDS = 1.0


def pack(shards: Sequence[str], seconds: dict[str, float]) -> tuple[dict[str, str], dict[str, float]]:
    """Place every measured name, longest first, on the shard with the least time so far.

    A tie goes to the first such shard in the declared order. Returns where each name went and
    each shard's measured seconds.
    """
    if not shards or any(not shard for shard in shards):
        raise ValueError("at least one named shard is required")
    if len(set(shards)) != len(shards):
        raise ValueError("shard names must be unique")
    load = dict.fromkeys(shards, 0.0)
    where = {}
    for name, secs in sorted(seconds.items(), key=lambda item: (-max(item[1], FLOOR_SECONDS), item[0])):
        shard = min(shards, key=load.__getitem__)
        load[shard] += max(secs, FLOOR_SECONDS)
        where[name] = shard
    return where, load


def assign_by_seconds(domain: str, shards: Sequence[str], tests: Sequence[str],
                      seconds: dict[str, float]) -> dict[str, list[str]]:
    """Assign every test exactly once: a measured test by its seconds, any other by assign().

    The pack runs over every name the measurement holds, whether or not it is still a test, so
    adding or removing a test moves no other one until the measurement is regenerated.
    """
    if len(set(tests)) != len(tests):
        raise ValueError("the test inventory contains a duplicate row")
    where, _ = pack(shards, seconds)
    assigned = assign(domain, shards, [test for test in tests if test not in where])
    for test in tests:
        if test in where:
            assigned[where[test]].append(test)
    return {shard: sorted(names) for shard, names in assigned.items()}


def read_seconds(path, absent_ok: bool = False) -> dict[str, float]:
    """Read a measurement: one `TestName<TAB>seconds` per line; `#` starts a comment line.

    With absent_ok, a missing file is an empty measurement: every test then goes by its name.
    """
    seconds = {}
    if absent_ok and not os.path.exists(path):
        return seconds
    with open(path, encoding="utf-8") as handle:
        for number, raw in enumerate(handle, 1):
            line = raw.rstrip("\n")
            if not line or line.startswith("#"):
                continue
            fields = line.split("\t")
            if len(fields) != 2 or not re.fullmatch(r"Test\w*", fields[0]):
                raise ValueError(f"{path}:{number}: expected `TestName<TAB>seconds`, got {line!r}")
            try:
                value = float(fields[1])
            except ValueError:
                raise ValueError(f"{path}:{number}: {fields[1]!r} is not a number of seconds") from None
            if not 0 <= value < float("inf"):
                raise ValueError(f"{path}:{number}: {fields[1]!r} is not a number of seconds")
            if fields[0] in seconds:
                raise ValueError(f"{path}:{number}: {fields[0]} is measured twice")
            seconds[fields[0]] = value
    return seconds


def expression(tests: Sequence[str]) -> str:
    """Select exactly these top-level names, including every subtest they own."""
    if not tests:
        return ""
    return "^(" + "|".join(re.escape(test) for test in sorted(tests)) + ")$"


# The module path the race groups' patterns start with; the rest of a pattern is its directory in the tree.
MODULE_PREFIX = "github.com/olivaresai/olivares/"


def published_export(tree) -> bool:
    """True in the curator's exported snapshot: its marker, without the curator itself (the development tree)."""
    return (os.path.isfile(os.path.join(tree, ".olivares-public-export"))
            and not os.path.isfile(os.path.join(tree, "scripts", "export-public.sh")))


def withheld_groups(spec: dict, tree) -> set[str]:
    """The race groups the Community export withholds whole, by name.

    Only in the exported snapshot, and only a group whose every pattern is declared in its own
    absent_when_unpublished and whose directory is not in the tree: then the group has no package to
    race there, so the matrix leaves it out instead of starting a job that races nothing. A group with
    one published pattern, or a declared pattern whose directory is present, is raced as declared, and
    the development tree withholds nothing."""
    if not published_export(tree):
        return set()
    withheld = set()
    for group in spec["groups"]:
        absent = set(group.get("absent_when_unpublished", []))
        patterns = group.get("patterns", [])
        if patterns and all(
                pattern in absent and pattern.startswith(MODULE_PREFIX)
                and not os.path.exists(os.path.join(tree, pattern[len(MODULE_PREFIX):].removesuffix("/...")))
                for pattern in patterns):
            withheld.add(group["name"])
    return withheld
