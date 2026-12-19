# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# pg-majors evaluator (§2.6 of the PostgreSQL CI matrix specification): the
# anti-empty-green net for .github/workflows/pg-majors.yml. Reads, from CWD:
#   .github/ci/pg-majors-packages.txt      the package list (source of truth for scope)
#   .github/ci/pg-majors-expectations.json PASS floor per package, all > 0
#   .github/ci/pg-majors-cross-tests.txt   cross-major tests run by pg-major-matrix
#   pg-majors-receipts.txt                 PG_MAJOR_DSN_VERIFIED|major=N|shard=S|... lines
#   pg-majors-receipts-matrix.txt          PG_MAJOR_DSN_VERIFIED|major=N|... lines ×4
#   pg-majors-exits.txt                    "<major>-s<shard> <exit>" and "matrix <exit>"
#   gotest-{15,16,17,18}-s{1,2}.json       `go test -json` stream per per-major shard;
#                                          each must carry a PG_MAJOR_ASSERTED receipt
#   pg-majors-sqlstore-list-{15..18}-s{1,2}.txt  enumerated top-level tests per shard
#   pg-majors-selected-{15..18}-s{1,2}.txt       selected top-level tests per shard
#   gotest-matrix.json                     `go test -json` stream from pg-major-matrix;
#                                          must pass every cross-major test and carry
#                                          GUARD_SHAPE_CERTIFIED + PG_MAJOR_ASSERTED ×4
# Exits 1 (with ::error:: lines) unless: per-major receipts cover every (major, shard),
# matrix receipts cover {15,16,17,18}, every pass exited 0, every package meets its floor
# on every major, shard test selection is an exact disjoint conservation with cross-tests,
# every cross-major test passed in gotest-matrix.json, every stream carries its expected
# receipts, and ZERO skips or failures appear in matrix packages.
# Tested by scripts/test-pg-majors-evaluate.sh (mutation battery); the workflow
# runs that battery in the same job before trusting this file.
import argparse
import collections
import hashlib
import json
import os
import re
import sys

MAJORS = ("15", "16", "17", "18")
SHARDS = ("1", "2")
SQLSTORE_PKG = "core/internal/store/sqlstore"
SHARD_DOMAIN = "pg-majors/sqlstore"
RUN_EXPR_LIMIT = 100000
TEST_NAME_RE = re.compile(r"^Test[A-Za-z0-9_]+$")


def read_non_comment_lines(path: str) -> list[str]:
    with open(path, encoding="utf-8") as fh:
        return [
            line.strip()
            for line in fh
            if line.strip() and not line.lstrip().startswith("#")
        ]


def read_cross_tests(path: str = ".github/ci/pg-majors-cross-tests.txt") -> tuple[list[str], list[str]]:
    errors: list[str] = []
    try:
        raw = read_non_comment_lines(path)
    except FileNotFoundError:
        return [], [f"{path} missing — cross-major test inventory is required"]
    if not raw:
        return [], [f"{path} is empty — cross-major test inventory must not be empty"]
    seen: set[str] = set()
    names: list[str] = []
    for name in raw:
        if not TEST_NAME_RE.fullmatch(name):
            errors.append(f"{path}: invalid top-level test name {name!r}")
            continue
        if name in seen:
            errors.append(f"{path}: duplicate cross-major test {name!r}")
            continue
        seen.add(name)
        names.append(name)
    return sorted(names), errors


def read_test_list(path: str) -> list[str]:
    seen: set[str] = set()
    names: list[str] = []
    with open(path, encoding="utf-8") as fh:
        for raw in fh:
            line = raw.strip()
            if not line or line.startswith(("ok ", "ok\t", "? ", "?\t", "#")):
                continue
            if TEST_NAME_RE.fullmatch(line) and line not in seen:
                seen.add(line)
                names.append(line)
    return sorted(names)


def assign_shard_tests(tests: list[str], total_shards: int) -> dict[str, list[str]]:
    shards = [str(i) for i in range(1, total_shards + 1)]
    assigned: dict[str, list[str]] = {s: [] for s in shards}
    for test in sorted(tests):
        digest = hashlib.sha256(
            SHARD_DOMAIN.encode("utf-8") + b"\0" + test.encode("utf-8")
        ).digest()
        shard = shards[int.from_bytes(digest[:8], "big") % len(shards)]
        assigned[shard].append(test)
    return assigned


def exact_run_expr(tests: list[str]) -> str:
    if not tests:
        return ""
    return "^(" + "|".join(re.escape(name) for name in sorted(tests)) + ")$"


def parse_stream(
    path: str, floors: dict[str, int]
) -> tuple[
    collections.Counter[str],
    collections.Counter[str],
    list[str],
    list[str],
    int,
    set[str],
    list[tuple[str, str]],
    set[str],
    dict[str, set[str]],
]:
    passc: collections.Counter[str] = collections.Counter()
    skipc: collections.Counter[str] = collections.Counter()
    skips: list[str] = []
    failures: list[str] = []
    torn = 0
    terminal: set[str] = set()
    asserted: list[tuple[str, str]] = []
    certified_majors: set[str] = set()
    passed_top_tests: dict[str, set[str]] = collections.defaultdict(set)

    with open(path, encoding="utf-8") as stream:
        for line in stream:
            try:
                ev = json.loads(line)
            except ValueError:
                torn += 1
                continue
            pkg = (ev.get("Package") or "?").replace(
                "github.com/olivaresai/olivares/", ""
            )
            if ev.get("Action") == "output":
                out = ev.get("Output") or ""
                proof = re.search(
                    r"PG_MAJOR_ASSERTED\|expected=(\d+)\|connected=(\d+)",
                    out,
                )
                if proof:
                    asserted.append(proof.groups())
                cert = re.search(
                    r"GUARD_SHAPE_CERTIFIED\|major=(\d+)\|",
                    out,
                )
                if cert:
                    certified_majors.add(cert.group(1))
            if not ev.get("Test") and ev.get("Action") in ("pass", "fail", "skip"):
                terminal.add(pkg)
            if ev.get("Test") and ev.get("Action") == "pass":
                passc[pkg] += 1
                top = ev["Test"].split("/", 1)[0]
                passed_top_tests[pkg].add(top)
            if ev.get("Test") and ev.get("Action") == "skip":
                skipc[pkg] += 1
                skips.append(f"{pkg}#{ev.get('Test')}")
            if ev.get("Action") == "fail" and pkg in floors:
                failures.append(f"{pkg}#{ev.get('Test', '(package)')}")

    return (
        passc,
        skipc,
        skips,
        failures,
        torn,
        terminal,
        asserted,
        certified_majors,
        passed_top_tests,
    )


def main() -> int:
    parser = argparse.ArgumentParser(
        description="Evaluate the declared PostgreSQL qualification scope."
    )
    parser.add_argument(
        "--skip-pattern",
        choices=MAJORS,
        help="Print the native Go -skip selector before running tests.",
    )
    parser.add_argument(
        "--cross-run-pattern",
        action="store_true",
        help="Print the anchored Go -run selector for cross-major tests.",
    )
    parser.add_argument(
        "--shard-run-pattern",
        nargs=2,
        metavar=("SHARD", "TOTAL"),
        help="Print the anchored Go -run selector for one non-cross shard.",
    )
    parser.add_argument(
        "--test-list",
        help="Path to the output of `go test -list '^Test'` for --shard-run-pattern.",
    )
    parser.add_argument(
        "--write-selected",
        help="Write the selected test names for --shard-run-pattern to this file.",
    )
    args = parser.parse_args()

    if args.cross_run_pattern:
        cross_tests, cross_errors = read_cross_tests()
        if cross_errors:
            for err in cross_errors:
                print(f"::error::{err}", file=sys.stderr)
            return 1
        expr = exact_run_expr(cross_tests)
        if len(expr) >= RUN_EXPR_LIMIT:
            print(
                f"::error::cross-major -run expression length {len(expr)} exceeds {RUN_EXPR_LIMIT}",
                file=sys.stderr,
            )
            return 1
        print(expr)
        return 0

    if args.shard_run_pattern:
        if not args.test_list:
            parser.error("--shard-run-pattern requires --test-list")
        shard_s, total_s = args.shard_run_pattern
        try:
            shard_i = int(shard_s)
            total_i = int(total_s)
        except ValueError:
            parser.error("--shard-run-pattern requires positive integers")
        if total_i < 1 or shard_i < 1 or shard_i > total_i:
            parser.error(f"invalid shard {shard_s}/{total_s}")
        cross_tests, cross_errors = read_cross_tests()
        if cross_errors:
            for err in cross_errors:
                print(f"::error::{err}", file=sys.stderr)
            return 1
        all_tests = read_test_list(args.test_list)
        if not all_tests:
            print(f"::error::{args.test_list} lists zero top-level Test functions", file=sys.stderr)
            return 1
        missing_cross = sorted(set(cross_tests) - set(all_tests))
        if missing_cross:
            print(
                f"::error::cross-major test(s) missing from {args.test_list}: {missing_cross}",
                file=sys.stderr,
            )
            return 1
        non_cross = sorted(set(all_tests) - set(cross_tests))
        assigned = assign_shard_tests(non_cross, total_i)
        selected = assigned[str(shard_i)]
        if not selected:
            print(
                f"::error::shard {shard_i}/{total_i} received zero tests from {args.test_list}",
                file=sys.stderr,
            )
            return 1
        expr = exact_run_expr(selected)
        if len(expr) >= RUN_EXPR_LIMIT:
            print(
                f"::error::shard {shard_i}/{total_i} -run expression length {len(expr)} exceeds {RUN_EXPR_LIMIT}",
                file=sys.stderr,
            )
            return 1
        if args.write_selected:
            with open(args.write_selected, "w", encoding="utf-8") as fh:
                fh.write("\n".join(selected) + "\n")
        print(expr)
        return 0

    with open(".github/ci/pg-majors-expectations.json", encoding="utf-8") as fh:
        contract = json.load(fh)
    exclusions = contract.get("exclusions", [])
    for exclusion in exclusions:
        if (
            not re.fullmatch(r"Test[A-Za-z0-9_]+(?:/[A-Za-z0-9_ -]+)*", exclusion["test"])
            or not exclusion["reason"]
            or not exclusion["majors"]
            or any(str(m) not in MAJORS for m in exclusion["majors"])
        ):
            parser.error("exclusions must name exact tests, supported majors and a reason")
    if args.skip_pattern:
        patterns = [
            "/".join("^" + re.escape(part) + "$" for part in exclusion["test"].split("/"))
            for exclusion in exclusions
            if int(args.skip_pattern) in exclusion["majors"]
        ]
        print("|".join(patterns) or "^$")
        return 0

    floors = contract["floors"]
    exits: dict[str, str] = {}
    with open("pg-majors-exits.txt", encoding="utf-8") as fh:
        for line in fh.read().splitlines():
            if not line.strip():
                continue
            parts = line.split()
            if len(parts) == 2:
                exits[parts[0]] = parts[1]

    with open("pg-majors-receipts.txt", encoding="utf-8") as fh:
        receipts = [
            line
            for line in fh.read().splitlines()
            if line.startswith("PG_MAJOR_DSN_VERIFIED|")
        ]

    errors: list[str] = []
    summary: list[str] = []

    cross_tests, cross_errors = read_cross_tests()
    errors.extend(cross_errors)
    cross_set = set(cross_tests)

    listed_ordered = read_non_comment_lines(".github/ci/pg-majors-packages.txt")
    listed = set(listed_ordered)
    if listed != set(floors):
        errors.append(
            "packages.txt vs expectations floors mismatch: only-listed=%s only-floored=%s"
            % (sorted(listed - set(floors)), sorted(set(floors) - listed))
        )
    for pkg, floor in floors.items():
        if floor <= 0:
            errors.append(f"floor for {pkg} is {floor}; every floor must be > 0")

    sharded_pkg = (
        SQLSTORE_PKG
        if SQLSTORE_PKG in listed
        else (listed_ordered[0] if listed_ordered else SQLSTORE_PKG)
    )

    # Verify per-(major, shard) DSN receipts.
    receipt_pairs: list[tuple[str, str]] = []
    for line in receipts:
        fields = dict(part.split("=", 1) for part in line.split("|")[1:] if "=" in part)
        if "major" in fields and "shard" in fields:
            receipt_pairs.append((fields["major"], fields["shard"]))
    expected_pairs = sorted((m, s) for m in MAJORS for s in SHARDS)
    if sorted(receipt_pairs) != expected_pairs:
        errors.append(
            f"receipts do not cover exactly every (major, shard) pair {expected_pairs}: {sorted(receipt_pairs)}"
        )

    # Verify pg-major-matrix receipts (all four majors verified once).
    try:
        with open("pg-majors-receipts-matrix.txt", encoding="utf-8") as fh:
            matrix_receipts = [
                line
                for line in fh.read().splitlines()
                if line.startswith("PG_MAJOR_DSN_VERIFIED|")
            ]
    except FileNotFoundError:
        matrix_receipts = []
        errors.append("pg-major-matrix: pg-majors-receipts-matrix.txt missing")
    else:
        matrix_majors_seen = sorted(
            dict(part.split("=", 1) for part in line.split("|")[1:] if "=" in part).get("major", "")
            for line in matrix_receipts
        )
        if matrix_majors_seen != list(MAJORS):
            errors.append(
                f"pg-major-matrix receipts do not cover exactly {{15,16,17,18}}: {matrix_majors_seen}"
            )

    for m in MAJORS:
        passc: collections.Counter[str] = collections.Counter()
        skipc: collections.Counter[str] = collections.Counter()
        skips: list[str] = []
        failures: list[str] = []
        terminal: set[str] = set()
        shard_passed_sharded_tests: dict[str, set[str]] = {}
        shard_lists: dict[str, set[str]] = {}
        shard_selected: dict[str, set[str]] = {}

        for s in SHARDS:
            key = f"{m}-s{s}"
            if exits.get(key) != "0":
                errors.append(f"pass pg{m} shard {s}: go test exit {exits.get(key, 'MISSING')}")
            stream_path = f"gotest-{m}-s{s}.json"
            try:
                (
                    s_passc,
                    s_skipc,
                    s_skips,
                    s_failures,
                    torn,
                    s_terminal,
                    asserted,
                    _,
                    s_passed_top,
                ) = parse_stream(stream_path, floors)
            except FileNotFoundError:
                errors.append(f"pass pg{m} shard {s}: {stream_path} missing — the shard never ran")
                continue

            if torn:
                errors.append(
                    f"pass pg{m} shard {s}: {torn} unparsable line(s) in {stream_path} — the stream is torn"
                )
            if not asserted:
                errors.append(
                    f"pass pg{m} shard {s}: no PG_MAJOR_ASSERTED receipt in {stream_path} — the shard never proved which server it measured"
                )
            for want, got in sorted(set(asserted)):
                if want != m or got != want:
                    errors.append(
                        f"pass pg{m} shard {s}: PG_MAJOR_ASSERTED expected={want} connected={got} in {stream_path} — the stream does not prove pg{m}"
                    )
            if sharded_pkg not in s_terminal:
                errors.append(
                    f"pass pg{m} shard {s}: no terminal package event for {sharded_pkg} — the stream is truncated"
                )
            passc.update(s_passc)
            skipc.update(s_skipc)
            skips.extend(s_skips)
            failures.extend(s_failures)
            terminal.update(s_terminal)
            shard_passed_sharded_tests[s] = s_passed_top.get(sharded_pkg, set())

            list_path = f"pg-majors-sqlstore-list-{m}-s{s}.txt"
            sel_path = f"pg-majors-selected-{m}-s{s}.txt"
            try:
                shard_lists[s] = set(read_test_list(list_path))
            except FileNotFoundError:
                errors.append(f"pass pg{m} shard {s}: {list_path} missing")
            try:
                shard_selected[s] = set(read_test_list(sel_path))
            except FileNotFoundError:
                errors.append(f"pass pg{m} shard {s}: {sel_path} missing")

        # Disjointness on executed sharded tests across shards and cross-major tests.
        if set(shard_passed_sharded_tests) == set(SHARDS):
            exec_overlap = sorted(
                shard_passed_sharded_tests["1"] & shard_passed_sharded_tests["2"]
            )
            if exec_overlap:
                errors.append(
                    f"pass pg{m}: duplicate test(s) executed across shards: {exec_overlap[:5]}"
                )
            leaked_cross = sorted(
                (shard_passed_sharded_tests["1"] | shard_passed_sharded_tests["2"]) & cross_set
            )
            if leaked_cross:
                errors.append(
                    f"pass pg{m}: cross-major test(s) executed in per-major shard: {leaked_cross[:5]}"
                )

        # Exact conservation check: (shard1 ∪ shard2 ∪ cross_tests) == go test -list.
        if set(shard_lists) == set(SHARDS) and set(shard_selected) == set(SHARDS):
            if shard_lists["1"] != shard_lists["2"]:
                errors.append(
                    f"pass pg{m}: shard test lists disagree (delta={len(shard_lists['1'] ^ shard_lists['2'])})"
                )
            sel_overlap = sorted(shard_selected["1"] & shard_selected["2"])
            if sel_overlap:
                errors.append(
                    f"pass pg{m}: duplicate test(s) selected across shards: {sel_overlap[:5]}"
                )
            sel_cross_overlap = sorted(
                (shard_selected["1"] | shard_selected["2"]) & cross_set
            )
            if sel_cross_overlap:
                errors.append(
                    f"pass pg{m}: cross-major test(s) selected in per-major shard: {sel_cross_overlap[:5]}"
                )
            union = shard_selected["1"] | shard_selected["2"] | cross_set
            dropped = sorted(shard_lists["1"] - union)
            extra = sorted(union - shard_lists["1"])
            if dropped:
                errors.append(
                    f"pass pg{m}: conservation failed — dropped test(s) missing from shards+cross: {dropped[:5]}"
                )
            if extra:
                errors.append(
                    f"pass pg{m}: conservation failed — unexpected test(s) not in go test -list: {extra[:5]}"
                )

        # Completeness check: every selected sharded test (minus top-level exclusions
        # for this major) must actually pass in its assigned shard.
        top_exclusions = {
            e["test"] for e in exclusions if int(m) in e["majors"] and "/" not in e["test"]
        }
        for s in SHARDS:
            if s in shard_selected and s in shard_passed_sharded_tests:
                required = shard_selected[s] - top_exclusions
                missing_exec = sorted(required - shard_passed_sharded_tests[s])
                if missing_exec:
                    errors.append(
                        f"pass pg{m} shard {s}: selected test(s) did not pass: {missing_exec[:5]}"
                    )

        unfinished = sorted(set(floors) - terminal)
        if unfinished:
            errors.append(
                f"pass pg{m}: no terminal package event for {unfinished[:3]} — the stream is truncated"
            )
        for pkg, floor in floors.items():
            got = passc.get(pkg, 0)
            if got < floor:
                errors.append(f"pass pg{m}: {pkg} passed {got} < floor {floor}")
            summary.append(
                f"pg{m} {pkg}: {got} pass (floor {floor}), {skipc.get(pkg, 0)} skip"
            )
        matrix_skips = [s for s in skips if any(s.startswith(p + "#") for p in floors)]
        if matrix_skips:
            errors.append(
                f"pass pg{m}: {len(matrix_skips)} SKIP in matrix packages: {matrix_skips[:5]}"
            )
        if failures:
            errors.append(f"pass pg{m}: {len(failures)} FAIL in matrix packages: {failures[:5]}")
        for exclusion in exclusions:
            if int(m) in exclusion["majors"]:
                summary.append(
                    f"pg{m} outside qualification scope: {exclusion['test']} — {exclusion['reason']}"
                )

    # Evaluate pg-major-matrix cross-major job.
    if exits.get("matrix") != "0":
        errors.append(f"pg-major-matrix: go test exit {exits.get('matrix', 'MISSING')}")
    try:
        (
            m_passc,
            m_skipc,
            m_skips,
            m_failures,
            m_torn,
            m_terminal,
            m_asserted,
            m_certified,
            m_passed_top,
        ) = parse_stream("gotest-matrix.json", floors)
    except FileNotFoundError:
        errors.append("pg-major-matrix: gotest-matrix.json missing — cross-major job never ran")
    else:
        if m_torn:
            errors.append(
                f"pg-major-matrix: {m_torn} unparsable line(s) in gotest-matrix.json — the stream is torn"
            )
        if sharded_pkg not in m_terminal:
            errors.append(
                f"pg-major-matrix: no terminal package event for {sharded_pkg} — the stream is truncated"
            )
        m_matrix_skips = [s for s in m_skips if any(s.startswith(p + "#") for p in floors)]
        if m_matrix_skips:
            errors.append(
                f"pg-major-matrix: {len(m_matrix_skips)} SKIP in cross-major tests: {m_matrix_skips[:5]}"
            )
        if m_failures:
            errors.append(
                f"pg-major-matrix: {len(m_failures)} FAIL in cross-major tests: {m_failures[:5]}"
            )
        passed_cross = m_passed_top.get(sharded_pkg, set())
        missing_cross_pass = sorted(cross_set - passed_cross)
        if missing_cross_pass:
            errors.append(
                f"pg-major-matrix: cross-major test(s) did not pass in gotest-matrix.json: {missing_cross_pass[:5]}"
            )
        if sorted(m_certified) != list(MAJORS):
            errors.append(
                f"pg-major-matrix: GUARD_SHAPE_CERTIFIED receipts do not cover {{15,16,17,18}}: {sorted(m_certified)}"
            )
        asserted_majors: set[str] = set()
        for want, got in sorted(set(m_asserted)):
            if got != want or want not in MAJORS:
                errors.append(
                    f"pg-major-matrix: PG_MAJOR_ASSERTED expected={want} connected={got} in gotest-matrix.json"
                )
            else:
                asserted_majors.add(want)
        if sorted(asserted_majors) != list(MAJORS):
            errors.append(
                f"pg-major-matrix: PG_MAJOR_ASSERTED receipts do not cover {{15,16,17,18}}: {sorted(asserted_majors)}"
            )
        summary.append(
            f"pg-major-matrix {sharded_pkg}: {m_passc.get(sharded_pkg, 0)} pass ({len(cross_set)} cross tests), {m_skipc.get(sharded_pkg, 0)} skip"
        )

    out_path = os.environ.get("GITHUB_STEP_SUMMARY")
    out = open(out_path, "a", encoding="utf-8") if out_path else sys.stdout
    try:
        print("## pg-majors", file=out)
        for line in summary:
            print("- " + line, file=out)
        for e in errors:
            print("- ❌ " + e, file=out)
    finally:
        if out_path:
            out.close()

    if errors:
        print("\n".join("::error::" + e for e in errors))
        return 1
    print(
        f"all four majors measured: {len(MAJORS) * len(floors)} package-passes + pg-major-matrix ({len(cross_set)} cross tests), floors held, conservation verified, zero failures or skips in the declared scope"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
