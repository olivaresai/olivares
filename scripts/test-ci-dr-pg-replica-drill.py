#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Offline contract tests for scripts/ci-dr-pg-replica-drill.sh."""

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "scripts/ci-dr-pg-replica-drill.sh"
TESTS = (
    "TestDRRefusesAnAdminReaderOnAPhysicalReplica",
    "TestDRRefusesAnAdminReaderOnAnUnrelatedCluster",
    "TestDRRefusesADDLPoolOnAStandby",
)


class ReplicaDrillContractTests(unittest.TestCase):
    def test_script_exists_and_is_executable(self):
        self.assertTrue(SCRIPT.is_file(), f"missing {SCRIPT}")
        self.assertTrue(os.access(SCRIPT, os.X_OK), f"{SCRIPT} must be executable")

    def test_missing_pg16_binaries_refuses_with_exit_2(self):
        with tempfile.TemporaryDirectory() as tmp:
            env = {
                "PATH": os.environ["PATH"],
                "OLIVARES_TEST_PITR_BINDIRS": f"16={tmp}/nonexistent",
                "OLIVARES_PG16_FALLBACK_BINDIR": f"{tmp}/also-nonexistent",
            }
            got = subprocess.run(
                ["bash", str(SCRIPT)],
                cwd=ROOT,
                env=env,
                capture_output=True,
                text=True,
                timeout=30,
            )
            self.assertEqual(got.returncode, 2, got.stdout + got.stderr)
            self.assertIn("COULD NOT RUN", got.stderr)

    def test_verify_report_requires_all_three_pass_and_zero_skips(self):
        with tempfile.TemporaryDirectory() as tmp:
            report = Path(tmp) / "events.jsonl"
            all_pass = [
                json.dumps({"Action": "pass", "Package": "github.com/olivaresai/olivares/cmd/olivares", "Test": name})
                for name in TESTS
            ]
            report.write_text("\n".join(all_pass) + "\n", encoding="utf-8")
            ok = subprocess.run(
                ["bash", str(SCRIPT), "--verify-report", str(report)],
                cwd=ROOT,
                capture_output=True,
                text=True,
                timeout=30,
            )
            self.assertEqual(ok.returncode, 0, ok.stdout + ok.stderr)

            # A skipped test must fail verification, never count as a pass.
            with_skip = list(all_pass[:-1]) + [
                json.dumps({"Action": "skip", "Package": "github.com/olivaresai/olivares/cmd/olivares", "Test": TESTS[-1]})
            ]
            report.write_text("\n".join(with_skip) + "\n", encoding="utf-8")
            bad_skip = subprocess.run(
                ["bash", str(SCRIPT), "--verify-report", str(report)],
                cwd=ROOT,
                capture_output=True,
                text=True,
                timeout=30,
            )
            self.assertEqual(bad_skip.returncode, 1, bad_skip.stdout + bad_skip.stderr)
            self.assertIn(TESTS[-1], bad_skip.stderr)

            # A missing test must also fail verification.
            report.write_text("\n".join(all_pass[:-1]) + "\n", encoding="utf-8")
            bad_missing = subprocess.run(
                ["bash", str(SCRIPT), "--verify-report", str(report)],
                cwd=ROOT,
                capture_output=True,
                text=True,
                timeout=30,
            )
            self.assertEqual(bad_missing.returncode, 1, bad_missing.stdout + bad_missing.stderr)
            self.assertIn(TESTS[-1], bad_missing.stderr)


if __name__ == "__main__":
    unittest.main()
