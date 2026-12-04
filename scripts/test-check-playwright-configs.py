#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Tests of scripts/check-playwright-configs.py: each way a config can retry is red, and this tree passes."""

from __future__ import annotations

import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CHECK = ROOT / "scripts" / "check-playwright-configs.py"


def run(root: Path) -> subprocess.CompletedProcess:
    return subprocess.run([sys.executable, "-I", str(CHECK), str(root)], capture_output=True, text=True, timeout=60)


class Configs(unittest.TestCase):
    def tree(self, **configs: str) -> Path:
        directory = Path(self.enterContext(tempfile.TemporaryDirectory()))
        (directory / "web").mkdir()
        for name, body in configs.items():
            (directory / "web" / (name + ".config.ts")).write_text(body)
        return directory

    def test_retries_zero_passes(self) -> None:
        done = run(self.tree(playwright="export default defineConfig({\n  workers: 1,\n  retries: 0,\n})\n"))
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertIn("1 config(s)", done.stdout)

    def test_a_retry_in_ci_is_red_and_named(self) -> None:
        done = run(self.tree(**{
            "playwright": "export default defineConfig({\n  retries: process.env.CI ? 1 : 0,\n})\n",
            "playwright.release": "export default defineConfig({\n  retries: 0,\n})\n",
        }))
        self.assertEqual(done.returncode, 1)
        self.assertIn("web/playwright.config.ts:2 sets `retries: process.env.CI ? 1 : 0`", done.stderr)
        self.assertNotIn("playwright.release", done.stderr)

    def test_a_project_override_is_red(self) -> None:
        # As the formatter writes a project: one key per line (the check reads `retries:` lines).
        done = run(self.tree(playwright=(
            "export default defineConfig({\n  retries: 0,\n  projects: [\n    {\n      name: 'chromium',\n"
            "      retries: 2,\n    },\n  ],\n})\n")))
        self.assertEqual(done.returncode, 1)
        self.assertIn("sets `retries: 2`", done.stderr)

    def test_no_retries_key_is_red(self) -> None:
        done = run(self.tree(playwright="export default defineConfig({\n  workers: 1,\n})\n"))
        self.assertEqual(done.returncode, 1)
        self.assertIn("sets no `retries:`", done.stderr)

    def test_two_zero_keys_are_red(self) -> None:
        done = run(self.tree(playwright="export default defineConfig({\n  retries: 0,\n  retries: 0,\n})\n"))
        self.assertEqual(done.returncode, 1)
        self.assertIn("2 times", done.stderr)

    def test_an_unreadable_config_cannot_look(self) -> None:
        root = self.tree(playwright="export default defineConfig({\n  retries: 0,\n})\n")
        (root / "web" / "playwright.release.config.ts").mkdir()  # a directory where a config file belongs
        done = run(root)
        self.assertEqual(done.returncode, 2, done.stderr)
        self.assertIn("web/playwright.release.config.ts", done.stderr)
        self.assertIn("could not look", done.stderr)
        self.assertNotIn("Traceback", done.stderr)

    def test_no_config_cannot_look(self) -> None:
        done = run(self.tree())
        self.assertEqual(done.returncode, 2)
        self.assertIn("could not look", done.stderr)

    def test_this_tree_passes(self) -> None:
        done = run(ROOT)
        self.assertEqual(done.returncode, 0, done.stderr)


if __name__ == "__main__":
    unittest.main()
