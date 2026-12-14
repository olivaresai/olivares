#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""The speed table's rules: over a budget fails and says by how much, unmeasured is never a pass, runs pool."""
import io
import json
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest import mock

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import report  # noqa: E402

BUDGETS = json.loads((HERE / "budgets.json").read_text(encoding="utf-8"))
DECLARED = {"cpu_model": "13th Gen Intel(R) Core(TM) i9-13900", "threads": 32, "mem_gib": 62.6}
OTHER = {"cpu_model": "AMD Ryzen 9 5950X 16-Core Processor", "threads": 32, "mem_gib": 62.7}


def inside():
    """One sample per measure, each half its tightest limit."""
    limits = {}
    for row in BUDGETS["rows"]:
        for c in row["checks"]:
            limits[c["measure"]] = min(limits.get(c["measure"], c["max"]), c["max"])
    return {k: [v / 2] for k, v in limits.items()}


def run(measures, missing=None, host=DECLARED):
    return ({"measures": measures, "missing": missing or {}}, host)


def row(rows, name):
    return next(r for r in rows if r["row"] == name)


class Budgets(unittest.TestCase):
    def test_the_sixteen_rows_and_their_source(self):
        self.assertEqual([r["row"] for r in BUDGETS["rows"]],
                         ["1a", "1b", "1c", "2a", "2b", "3a", "3b", "4", "5", "6a", "6b", "6c", "7a", "7b", "8a", "8b"])
        self.assertIn("The sixteen speed budgets", BUDGETS["source"])
        for r in BUDGETS["rows"]:
            self.assertTrue(r["method"].endswith("."), r["row"])
            self.assertTrue(r["checks"], r["row"])
            for c in r["checks"]:
                self.assertIn(c["stat"], ("median", "max"))
                self.assertGreater(c["max"], 0)

    def test_every_budgeted_measure_is_one_the_driver_records(self):
        driver = (HERE / "speed.mjs").read_text(encoding="utf-8")
        recorded = set(re.findall(r"record\('([a-z0-9_]+)'", driver))
        wanted = {c["measure"] for r in BUDGETS["rows"] for c in r["checks"]}
        self.assertEqual(wanted - recorded, set())


class Workflow(unittest.TestCase):
    """The workflow is on demand and nightly only, is no gate, and names no host of ours."""

    def test_triggers_runner_and_names(self):
        # The workflow and the file that names it are withheld from the Community export.
        # export-closure: absent-by-design .github/ci/workflow-names-private.json — development-only workflow names; the export withholds it and the read below is guarded by file existence
        names = HERE.parent.parent / ".github" / "ci" / "workflow-names-private.json"
        if not names.is_file():
            self.skipTest("the speed workflow is not in this tree")
        workflow = HERE.parent.parent / ".github" / "workflows" / json.loads(names.read_text(encoding="utf-8"))["speed_rows"]
        text = workflow.read_text(encoding="utf-8")
        on = text.split("\non:\n", 1)[1].split("\npermissions:", 1)[0]
        self.assertEqual(re.findall(r"^  ([a-z_]+):", on, re.M), ["schedule", "workflow_dispatch"])
        # The pool of the declared machine, named by a variable so the workflow names no host; CI_RUNNER only where
        # none is declared. A runner that is not the declared machine stops before the release build.
        self.assertIn("runs-on: ${{ vars.CI_RUNNER_SPEED || vars.CI_RUNNER }}", text)
        self.assertNotRegex(text, r"ci-runner|self-hosted|pull_request")
        self.assertNotIn("require-green-run", text)
        check = text.find("python3 scripts/speed/report.py --check-host")
        self.assertNotEqual(check, -1, "no step refuses a runner that is not the declared machine")
        self.assertLess(check, text.find("goreleaser build"), "the machine is checked before the release build")


class Harness(unittest.TestCase):
    """speed.sh and speed.mjs stay aligned with the locked Playwright image, ctl file names, and WorkStart."""

    def test_playwright_image_matches_locked_harness(self):
        root = HERE.parent.parent
        lock = (root / "web" / "pnpm-lock.yaml").read_text(encoding="utf-8")
        locked = set(re.findall(r"^\s*['\"]?playwright-core@([0-9]+\.[0-9]+\.[0-9]+)['\"]?:", lock, re.M))
        self.assertEqual(len(locked), 1, f"expected one playwright-core version in web/pnpm-lock.yaml, got {sorted(locked)}")
        (version,) = locked

        script = (HERE / "speed.sh").read_text(encoding="utf-8")
        match = re.search(
            r"^PWI=(mcr\.microsoft\.com/playwright:v([0-9]+\.[0-9]+\.[0-9]+)-noble@sha256:[0-9a-f]{64})$",
            script,
            re.M,
        )
        self.assertIsNotNone(match, "speed.sh must pin PWI by version and sha256 digest")
        image, image_version = match.group(1), match.group(2)
        self.assertEqual(image_version, version, "speed.sh PWI version differs from web/pnpm-lock.yaml")

        for rel in ("scripts/release-first-hour.sh", "scripts/release-first-hour-package.sh"):
            sibling = root / rel
            if not sibling.exists():
                continue
            sib_match = re.search(r"^browser_image=(\S+)$", sibling.read_text(encoding="utf-8"), re.M)
            self.assertIsNotNone(sib_match, f"{rel} must set browser_image")
            self.assertEqual(image, sib_match.group(1), f"speed.sh PWI differs from {rel} browser_image")

        with tempfile.TemporaryDirectory(suffix=".dotted") as tmp:
            tree = Path(tmp)
            (tree / "scripts" / "speed").mkdir(parents=True)
            (tree / "web").mkdir()
            shutil.copy2(HERE / "speed.sh", tree / "scripts" / "speed" / "speed.sh")
            # speed.sh isolates from the ambient git environment first (scripts/lib/git-env.sh).
            (tree / "scripts" / "lib").mkdir()
            shutil.copy2(HERE.parent / "lib" / "git-env.sh", tree / "scripts" / "lib" / "git-env.sh")

            (tree / "web" / "pnpm-lock.yaml").write_text("packages:\n  playwright-core@0.0.0: {}\n", encoding="utf-8")
            bad = subprocess.run(
                ["bash", str(tree / "scripts" / "speed" / "speed.sh"), "--image", "example:test"],
                capture_output=True,
                text=True,
                timeout=15,
            )
            self.assertEqual(bad.returncode, 2, bad.stderr)
            self.assertIn("no longer pins playwright-core", bad.stderr)

            (tree / "web" / "pnpm-lock.yaml").write_text(
                f"packages:\n  playwright-core@{version}: {{}}\n",
                encoding="utf-8",
            )
            missing_nm = subprocess.run(
                ["bash", str(tree / "scripts" / "speed" / "speed.sh"), "--image", "example:test"],
                capture_output=True,
                text=True,
                timeout=15,
            )
            self.assertEqual(missing_nm.returncode, 2, missing_nm.stderr)
            self.assertNotIn("no longer pins playwright-core", missing_nm.stderr)
            self.assertIn("pnpm --dir web install --frozen-lockfile", missing_nm.stderr)

            pkg_dir = tree / "web" / "node_modules" / "@playwright" / "test"
            pkg_dir.mkdir(parents=True)
            (pkg_dir / "package.json").write_text('{"version": "0.0.0"}\n', encoding="utf-8")
            stale_nm = subprocess.run(
                ["bash", str(tree / "scripts" / "speed" / "speed.sh"), "--image", "example:test"],
                capture_output=True,
                text=True,
                timeout=15,
            )
            self.assertEqual(stale_nm.returncode, 2, stale_nm.stderr)
            self.assertIn(f"is not {version}", stale_nm.stderr)

            (pkg_dir / "package.json").write_text(json.dumps({"version": version}) + "\n", encoding="utf-8")
            no_docker_bin = tree / "bin-no-docker"
            no_docker_bin.mkdir()
            for tool in ("bash", "dirname", "grep", "realpath", "mkdir", "python3"):
                src = shutil.which(tool)
                if src:
                    (no_docker_bin / tool).symlink_to(src)
            ready = subprocess.run(
                [str(no_docker_bin / "bash"), str(tree / "scripts" / "speed" / "speed.sh"), "--image", "example:test"],
                env={"PATH": str(no_docker_bin)},
                capture_output=True,
                text=True,
                timeout=15,
            )
            self.assertEqual(ready.returncode, 2, ready.stderr)
            self.assertIn("speed.sh: no docker", ready.stderr)

    def test_ctl_watcher_filters_basename_not_full_path(self):
        script = (HERE / "speed.sh").read_text(encoding="utf-8")
        self.assertNotIn("case $f in *.*)", script, "ctl loop must not filter full path $f when parent directory contains a dot")
        self.assertRegex(
            script,
            r"b=\$\(basename \"\$f\"\); case \$b in \*\.\*\) continue ;; esac",
            "ctl loop must filter basename $b for .done markers",
        )

    def test_setup_opens_new_session_before_installing_claude_code(self):
        driver = (HERE / "speed.mjs").read_text(encoding="utf-8")
        a0 = driver.split("const setup = await step('A0'", 1)[1].split("}, 300000)", 1)[0]
        self.assertIn("name: /^New session$/", a0, "A0 must open New session on /sessions so WorkStart mounts ToolCard")
        self.assertLess(
            a0.index("name: /^New session$/"),
            a0.index("name: /^Install$/"),
            "A0 must click New session before looking for the Install button",
        )
        self.assertIn("HARNESS Claude Code", a0, "A0 must fail explicitly if Claude Code does not finish installing")


class Table(unittest.TestCase):
    def test_all_inside_on_the_declared_machine_passes(self):
        rows, machine, verdict, rc = report.evaluate(BUDGETS, [run(inside())])
        self.assertEqual((verdict, rc, machine), ("PASS", 0, []))
        self.assertTrue(all(r["status"] == "PASS" for r in rows))

    def test_a_value_exactly_at_its_budget_passes(self):
        m = {k: [v * 2] for k, v in ((k, v[0]) for k, v in inside().items())}  # inside() is half the tightest limit
        _, _, verdict, rc = report.evaluate(BUDGETS, [run(m)])
        self.assertEqual((verdict, rc), ("PASS", 0))

    def test_a_measure_missing_from_every_run_names_its_row_and_fails_the_exit(self):
        m = inside()
        del m["sessions_control_ms"]
        rows, _, verdict, rc = report.evaluate(BUDGETS, [run(m)])
        self.assertEqual(row(rows, "2b")["status"], "NOT MEASURED")
        self.assertIn("no sample in any run", row(rows, "2b")["detail"])
        self.assertEqual([r["row"] for r in rows if r["status"] != "PASS"], ["2b"])
        self.assertNotEqual(rc, 0)

    def test_a_median_over_its_budget_fails_and_says_by_how_much(self):
        m = inside()
        m["next_turn_model_request_ms"] = [90, 2102, 2500]
        rows, _, verdict, rc = report.evaluate(BUDGETS, [run(m)])
        self.assertEqual((verdict, rc), ("FAIL", 1))
        r = row(rows, "3a")
        self.assertEqual(r["status"], "FAIL")
        self.assertIn("median over by 1902 ms (2102 > 200)", r["detail"])
        self.assertIn("max over by 2000 ms (2500 > 500)", r["detail"])
        self.assertNotIn("spread", r["detail"])

    def test_a_maximum_over_with_the_median_inside_is_named_spread(self):
        m = inside()
        m["approval_shown_ms"] = [400, 500, 600, 2500]
        rows, _, verdict, _ = report.evaluate(BUDGETS, [run(m)])
        self.assertEqual(verdict, "FAIL")
        self.assertIn("over on spread alone", row(rows, "4")["detail"])

    def test_an_unmeasured_row_is_never_a_pass(self):
        m = inside()
        del m["keystroke_echo_ms"]
        rows, _, verdict, rc = report.evaluate(BUDGETS, [run(m, {"keystroke_echo_ms": "step K: no terminal"})])
        self.assertEqual((verdict, rc), ("INCOMPLETE", 3))
        r = row(rows, "5")
        self.assertEqual(r["status"], "NOT MEASURED")
        self.assertIn("step K: no terminal", r["detail"])

    def test_a_row_with_one_of_two_measures_missing_is_not_measured(self):
        m = inside()
        del m["kill_healthy_ms"]
        rows, _, _, rc = report.evaluate(BUDGETS, [run(m)])
        self.assertEqual(row(rows, "6c")["status"], "NOT MEASURED")
        self.assertEqual(rc, 3)

    def test_fail_wins_over_not_measured(self):
        m = inside()
        del m["keystroke_echo_ms"]
        m["first_boot_ms"] = [31000]
        _, _, verdict, rc = report.evaluate(BUDGETS, [run(m)])
        self.assertEqual((verdict, rc), ("FAIL", 1))

    def test_runs_pool_their_samples(self):
        a, b = inside(), inside()
        a["twenty_running_ms"], b["twenty_running_ms"] = [10000], [22000]
        rows, _, verdict, _ = report.evaluate(BUDGETS, [run(a), run(b)])
        r = row(rows, "8a")
        self.assertIn("n=2", r["measured"])
        self.assertEqual(verdict, "FAIL")

    def test_another_machine_is_not_release_evidence(self):
        rows, machine, verdict, rc = report.evaluate(BUDGETS, [run(inside(), host=OTHER)])
        self.assertEqual((verdict, rc), ("INCOMPLETE", 3))
        self.assertTrue(any("i9-13900" in reason for reason in machine))

    def test_check_host_refuses_another_machine_and_names_why(self):
        for host, want in ((dict(DECLARED, load1=0.5, psi={}), 0), (dict(OTHER, load1=0.5, psi={}), 3)):
            buf = io.StringIO()
            with mock.patch.object(report, "read_host", return_value=host), redirect_stdout(buf):
                rc = report.main(["--check-host"])
            self.assertEqual(rc, want, buf.getvalue())
        self.assertIn("i9-13900", buf.getvalue())

    def test_the_host_names_its_pressure_and_the_table_prints_it(self):
        host = report.read_host()
        self.assertEqual(set(host), {"cpu_model", "threads", "mem_gib", "load1", "psi"})
        self.assertTrue(set(host["psi"]) <= {"cpu", "memory", "io"})
        h = dict(DECLARED, psi_start={"cpu": 1.5, "memory": 0.0, "io": 0.2},
                 psi_end={"cpu": 12.25, "memory": 0.5, "io": 3.0})
        rows, machine, verdict, _ = report.evaluate(BUDGETS, [run(inside(), host=h)])
        text = report.render(BUDGETS, [run(inside(), host=h)], rows, machine, verdict)
        self.assertIn("pressure (PSI some avg10) at the runs' starts and ends: cpu 1.5 to 12.2 %, "
                      "memory 0.0 to 0.5 %, io 0.2 to 3.0 %", text)

    def test_main_prints_one_table_and_returns_the_verdict(self):
        m = inside()
        m["engine_restart_ms"] = [6363]
        with tempfile.TemporaryDirectory() as d:
            (Path(d) / "measures.json").write_text(json.dumps({"measures": m, "missing": {}}))
            (Path(d) / "host.json").write_text(json.dumps(dict(DECLARED, version="0.10", binary_sha256="ab" * 32)))
            buf = io.StringIO()
            with redirect_stdout(buf):
                rc = report.main([d, "--json", str(Path(d) / "rows.json")])
            rows = json.loads((Path(d) / "rows.json").read_text())["rows"]
        text = buf.getvalue()
        self.assertEqual(rc, 1)
        self.assertEqual(text.count("| Row | Number | Budget | Measured | Result | By how much / why |"), 1)
        self.assertIn("| 1a | Engine restart to /healthz 200 |", text)
        self.assertIn("- 1a: SIGTERM the engine", text)
        self.assertTrue(text.rstrip().endswith("VERDICT FAIL"))
        self.assertEqual(len(rows), 16)


if __name__ == "__main__":
    unittest.main()
