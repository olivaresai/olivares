#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Tests of scripts/check-playwright-wired.py: a config nothing runs is red, and this tree passes."""

from __future__ import annotations

import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CHECK = ROOT / "scripts" / "check-playwright-wired.py"


def run(root: Path) -> subprocess.CompletedProcess:
    return subprocess.run([sys.executable, "-I", str(CHECK), str(root)], capture_output=True, text=True, timeout=60)


class Wired(unittest.TestCase):
    def tree(self, configs: list[str], **files: str) -> Path:
        """A tree with these configs and these files (a `__` in a key stands for `/`)."""
        directory = Path(self.enterContext(tempfile.TemporaryDirectory()))
        (directory / "web").mkdir()
        for name in configs:
            (directory / "web" / name).write_text("export default {}\n")
        for key, body in files.items():
            path = directory / key.replace("__", "/")
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(body)
        return directory

    def test_a_workflow_that_names_the_config_passes(self) -> None:
        done = run(self.tree(["playwright.visual.config.ts"], **{
            ".github__workflows__nightly.yml": "run: pnpm exec playwright test -c playwright.visual.config.ts\n"}))
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertIn("1 config(s)", done.stdout)

    def test_a_taskfile_target_that_names_the_config_passes(self) -> None:
        done = run(self.tree(["playwright.visual.config.ts"], **{
            "Taskfile.yml": "tasks:\n  e2e:\n    cmds:\n      - pnpm exec playwright test -c playwright.visual.config.ts\n"}))
        self.assertEqual(done.returncode, 0, done.stderr)

    def test_a_script_that_names_the_config_passes(self) -> None:
        done = run(self.tree(["playwright.release.config.ts"], **{
            "scripts__first-hour.sh": "node cli.js test --config playwright.release.config.ts\n"}))
        self.assertEqual(done.returncode, 0, done.stderr)

    def test_the_default_config_is_run_by_a_plain_playwright_test(self) -> None:
        done = run(self.tree(["playwright.config.ts"], **{
            "scripts__web-e2e.sh": "  pnpm exec playwright test \"$spec\" || rc=1\n"}))
        self.assertEqual(done.returncode, 0, done.stderr)

    def test_a_run_that_names_another_config_does_not_run_the_default(self) -> None:
        done = run(self.tree(["playwright.config.ts", "playwright.visual.config.ts"], **{
            "Taskfile.yml": "cmds:\n  - pnpm exec playwright test -c playwright.visual.config.ts\n"
                            "  - pnpm exec playwright test --config=playwright.visual.config.ts\n"}))
        self.assertEqual(done.returncode, 1)
        self.assertIn("web/playwright.config.ts is named by no", done.stderr)

    def test_an_unnamed_config_is_red_and_named(self) -> None:
        done = run(self.tree(["playwright.visual.config.ts", "playwright.unwired.config.ts"], **{
            "Taskfile.yml": "cmds:\n  - pnpm exec playwright test -c playwright.visual.config.ts\n"}))
        self.assertEqual(done.returncode, 1)
        self.assertIn("web/playwright.unwired.config.ts is named by no", done.stderr)
        self.assertNotIn("playwright.visual", done.stderr)

    def test_a_comment_is_not_a_run(self) -> None:
        done = run(self.tree(["playwright.visual.config.ts"], **{
            ".github__workflows__nightly.yml": "# run playwright.visual.config.ts some day\njobs: {}\n",
            "scripts__x.sh": "  # playwright.visual.config.ts\n"}))
        self.assertEqual(done.returncode, 1)
        self.assertIn("web/playwright.visual.config.ts", done.stderr)

    def test_a_spec_or_a_document_is_not_a_run(self) -> None:
        done = run(self.tree(["playwright.visual.config.ts"], **{
            "web__e2e-visual__a.spec.ts": "// run with playwright.visual.config.ts\n",
            "docs__design.md": "playwright.visual.config.ts\n",
            "Taskfile.yml": "tasks: {}\n"}))
        self.assertEqual(done.returncode, 1)

    def test_no_config_cannot_look(self) -> None:
        done = run(self.tree([], **{"Taskfile.yml": "tasks: {}\n"}))
        self.assertEqual(done.returncode, 2)
        self.assertIn("could not look", done.stderr)

    def test_nothing_to_look_in_cannot_look(self) -> None:
        done = run(self.tree(["playwright.visual.config.ts"]))
        self.assertEqual(done.returncode, 2)
        self.assertIn("could not look", done.stderr)

    def test_an_unreadable_taskfile_cannot_look(self) -> None:
        root = self.tree(["playwright.visual.config.ts"])
        (root / "Taskfile.yml").mkdir()  # a directory where the Taskfile belongs
        done = run(root)
        self.assertEqual(done.returncode, 2, done.stderr)
        self.assertNotIn("Traceback", done.stderr)

    def test_this_tree_passes(self) -> None:
        done = run(ROOT)
        self.assertEqual(done.returncode, 0, done.stderr)


if __name__ == "__main__":
    unittest.main()
