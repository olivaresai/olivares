#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""The nightly dependency census against gates and an issue tracker held in memory."""
import contextlib
import importlib.util
import io
from pathlib import Path
import unittest

SPEC = importlib.util.spec_from_file_location("census", Path(__file__).with_name("dependency-census.py"))
census = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(census)

GO, NPM = census.GATES
HIGH = "npm-vuln-gate: BLOCKING — high advisory GHSA-aaaa-bbbb-cccc is not allowlisted (web)\n"
CRITICAL = "npm-vuln-gate: BLOCKING — critical advisory GHSA-dddd-eeee-ffff is not allowlisted (web)\n"
CALLED = "vuln:gate: BLOCKING — called vulnerability GO-2026-1234 is not allowlisted: a summary\n"


class Census(unittest.TestCase):
    def setUp(self):
        self.issues = [{"number": 1, "title": "patch-velocity: remediation needed (2026-12-01)", "body": "", "state": "open"}]

    def call(self, method, path, payload=None):
        if method == "GET":
            return [i for i in self.issues if i["state"] == "open"]
        if method == "POST":
            self.issues.append({"number": len(self.issues) + 1, "state": "open", **payload})
            self.issues[-1]["html_url"] = f"issue/{len(self.issues)}"
            return self.issues[-1]
        issue = self.issues[int(path.rsplit("/", 1)[1]) - 1]
        issue.update(payload)
        return issue

    def night(self, today, go=(0, ""), npm=(0, ""), call=None):
        with contextlib.redirect_stdout(io.StringIO()) as out:
            code = census.main({GO: go, NPM: npm}.get, call or self.call, today)
        self.said = out.getvalue()
        return code

    def test_one_issue_keeps_the_first_date_of_each_advisory_and_closes_by_itself(self):
        self.assertEqual(self.night("2026-12-01", npm=(1, HIGH)), 0)
        self.assertEqual(self.night("2026-12-05", go=(1, CALLED), npm=(1, HIGH + CRITICAL)), 0)
        self.assertEqual(len(self.issues), 2, "a second night updates the same issue")
        body = self.issues[1]["body"]
        self.assertRegex(body, r"(?m)^- GHSA-aaaa-bbbb-cccc .*first seen 2026-12-01, fix by 2026-12-15")
        self.assertRegex(body, r"(?m)^- GHSA-dddd-eeee-ffff .*first seen 2026-12-05, fix by 2026-12-12")
        self.assertRegex(body, r"(?m)^- GO-2026-1234 .*first seen 2026-12-05, fix by 2026-12-19")
        self.assertEqual(self.night("2026-12-06"), 0)
        self.assertEqual([i["state"] for i in self.issues], ["open", "closed"], "only its own issue")

    def test_a_clean_night_opens_nothing(self):
        self.assertEqual(self.night("2026-12-01"), 0)
        self.assertEqual(len(self.issues), 1)

    def test_a_gate_that_could_not_look_is_a_red_night_and_hides_nothing(self):
        self.night("2026-12-01", npm=(1, HIGH))
        for answer in ((2, "certifies nothing"), (1, "a crash with no finding"), (-9, "")):
            with self.subTest(answer=answer):
                self.assertEqual(self.night("2026-12-02", go=(1, CALLED), npm=answer), 2)
                self.assertEqual(self.issues[1]["state"], "open")
                self.assertIn("GHSA-aaaa-bbbb-cccc is not allowlisted (web) (first seen 2026-12-01", self.issues[1]["body"])
                self.assertIn("GO-2026-1234 is not allowlisted: a summary (first seen 2026-12-02", self.issues[1]["body"])
                self.assertIn("could not look", self.said)

    def test_an_issue_that_cannot_be_written_is_a_red_night(self):
        def refuse(*_):
            raise OSError("HTTP Error 403")
        self.assertEqual(self.night("2026-12-01", npm=(1, HIGH), call=refuse), 2)


if __name__ == "__main__":
    unittest.main()
