#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Tests of scripts/check-playwright-sleeps.py: the fixed sleeps of the browser suites only fall."""

from __future__ import annotations

import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CHECK = ROOT / "scripts" / "check-playwright-sleeps.py"
CALL = b"waitForTimeout"
SLEEP = "  await page.waitForTimeout(500)\n"


def run(root: Path) -> subprocess.CompletedProcess:
    return subprocess.run([sys.executable, "-I", str(CHECK), str(root)], capture_output=True, text=True, timeout=60)


class Sleeps(unittest.TestCase):
    def tree(self, floor: str | None, **specs: str) -> Path:
        """A tree whose floor file says `floor` and whose web/ files are `specs` (`__` stands for `/`)."""
        directory = Path(self.enterContext(tempfile.TemporaryDirectory()))
        (directory / "scripts").mkdir()
        if floor is not None:
            (directory / "scripts" / "playwright-sleeps.txt").write_text(floor)
        for key, body in specs.items():
            path = directory / "web" / key.replace("__", "/")
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(body)
        return directory

    def test_each_file_at_its_floor_passes(self) -> None:
        tree = self.tree("# a comment\n\n1 e2e/a.spec.ts\n1 e2e-visual/b.spec.ts\n")
        for name in ("e2e/a.spec.ts", "e2e-visual/b.spec.ts"):
            (tree / "web" / name).parent.mkdir(parents=True, exist_ok=True)
            (tree / "web" / name).write_text("x\n" + SLEEP)
        done = run(tree)
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertIn("2 line(s) name the fixed sleep in 2 file(s)", done.stdout)

    def test_a_sleep_added_to_a_file_is_red_and_named(self) -> None:
        tree = self.tree("1 e2e/a.spec.ts\n")
        (tree / "web" / "e2e").mkdir(parents=True)
        (tree / "web" / "e2e" / "a.spec.ts").write_text(SLEEP + SLEEP)
        done = run(tree)
        self.assertEqual(done.returncode, 1)
        self.assertIn("web/e2e/a.spec.ts names the fixed sleep on 2 lines, the floor is 1", done.stderr)

    def test_a_sleep_in_a_file_that_is_not_listed_is_red(self) -> None:
        tree = self.tree("1 e2e/a.spec.ts\n")
        (tree / "web" / "e2e").mkdir(parents=True)
        (tree / "web" / "e2e" / "a.spec.ts").write_text(SLEEP)
        (tree / "web" / "e2e" / "new.spec.ts").write_text(SLEEP)
        done = run(tree)
        self.assertEqual(done.returncode, 1)
        self.assertIn("web/e2e/new.spec.ts names the fixed sleep on 1 lines, the floor is 0", done.stderr)
        self.assertNotIn("a.spec.ts", done.stderr)

    def test_a_sleep_removed_asks_for_a_lower_floor(self) -> None:
        tree = self.tree("3 e2e/a.spec.ts\n")
        (tree / "web" / "e2e").mkdir(parents=True)
        (tree / "web" / "e2e" / "a.spec.ts").write_text(SLEEP)
        done = run(tree)
        self.assertEqual(done.returncode, 1)
        self.assertIn("web/e2e/a.spec.ts names the fixed sleep on 1 lines, the floor is 3: lower it in", done.stderr)

    def test_a_listed_file_the_export_withholds_is_skipped(self) -> None:
        tree = self.tree("2 e2e/withheld.spec.ts\n")
        (tree / "web" / "e2e").mkdir(parents=True)
        (tree / "web" / "e2e" / "a.spec.ts").write_text("x\n")
        done = run(tree)
        self.assertEqual(done.returncode, 0, done.stderr)

    def test_a_line_that_names_the_call_counts_as_the_issue_counts_it(self) -> None:
        tree = self.tree("1 e2e/a.spec.ts\n")
        (tree / "web" / "e2e").mkdir(parents=True)
        (tree / "web" / "e2e" / "a.spec.ts").write_text("// never waitForTimeout here\n")
        self.assertEqual(run(tree).returncode, 0)

    def test_a_directory_that_is_not_a_browser_suite_is_not_counted(self) -> None:
        tree = self.tree("", src__b_ts=SLEEP, e2e__a_ts="x\n")
        self.assertEqual(run(tree).returncode, 0)

    def test_floors_that_add_up_to_the_bound_are_red(self) -> None:
        tree = self.tree("30 e2e/a.spec.ts\n19 e2e/b.spec.ts\n")
        (tree / "web" / "e2e").mkdir(parents=True)
        done = run(tree)
        self.assertEqual(done.returncode, 1)
        self.assertIn("add up to 49; they must stay below 49", done.stderr)

    def test_no_floor_cannot_look(self) -> None:
        done = run(self.tree(None, e2e__a_ts=SLEEP))
        self.assertEqual(done.returncode, 2)
        self.assertIn("could not look", done.stderr)

    def test_a_floor_line_that_is_not_a_row_cannot_look(self) -> None:
        for body in ("many\n", "0 e2e/a.ts\n", "1 e2e/a.ts\n1 e2e/a.ts\n", "1 src/a.ts\n"):
            with self.subTest(body=body):
                done = run(self.tree(body, e2e__a_ts=SLEEP))
                self.assertEqual(done.returncode, 2)
                self.assertIn("could not look", done.stderr)
                self.assertNotIn("Traceback", done.stderr)

    def test_no_browser_suite_cannot_look(self) -> None:
        done = run(self.tree("", src__b_ts=SLEEP))
        self.assertEqual(done.returncode, 2)
        self.assertIn("could not look", done.stderr)

    def test_this_tree_is_below_the_bound_and_at_its_floors(self) -> None:
        lines = sum(CALL in line
                    for directory in sorted((ROOT / "web").glob("e2e*")) if directory.is_dir()
                    for path in sorted(directory.rglob("*")) if path.is_file()
                    for line in path.read_bytes().splitlines())
        self.assertLess(lines, 49, "the issue asks for fewer than 49 lines")
        done = run(ROOT)
        self.assertEqual(done.returncode, 0, done.stderr)


if __name__ == "__main__":
    unittest.main()
