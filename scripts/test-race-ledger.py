#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The nightly budget and candidate dispatch select from the same missing keys."""
import base64
import concurrent.futures
import json
import os
import runpy
import shutil
import subprocess
import sys
import tempfile

import yaml
import unittest
from datetime import datetime, timezone
from pathlib import Path
from urllib.error import HTTPError, URLError


ledger = runpy.run_path(str(Path(__file__).with_name("race-ledger.py")))
select = ledger["select"]
read_records = ledger["read_records"]
HEADER = "\t".join(ledger["COLUMNS"]) + "\n"


def record(name, key, job, day, minutes):
    return f"{name}\t{key}\t{'a' * 40}\t1\t1\t{job}\t2026-01-{day:02}T00:00:00Z\t{minutes}\n"


class Selection(unittest.TestCase):
    def setUp(self):
        self.key = "0" * 64
        self.plan = {n: {"key": self.key, "minutes": 15} for n in ("new", "old", "recent", "done")}
        self.records = read_records(HEADER + record("done", self.key, 5, 1, 15)
                                    + record("recent", "1" * 64, 7, 3, 12)
                                    + record("old", "1" * 64, 6, 2, 10))

    def test_nightly_runs_unmeasured_first_then_oldest_at_its_measured_cost(self):
        self.assertEqual(select(self.plan, self.records, 25, 0), ["new", "old"])

    def test_candidate_runs_every_missing_key(self):
        self.assertEqual(set(select(self.plan, self.records, None, 0)), {"new", "old", "recent"})

    def test_a_green_for_another_group_with_the_same_key_does_not_count(self):
        self.assertIn("new", select(self.plan, self.records, None, 0))

    def test_unmeasured_ties_rotate(self):
        selected = [select(self.plan, [], 15, day)[0] for day in range(4)]
        self.assertEqual(set(selected), set(self.plan))

    def test_conflicting_job_identity_is_rejected(self):
        data = HEADER + record("a", self.key, 2, 1, 15) + record("b", self.key, 2, 1, 15)
        with self.assertRaises(ValueError):
            read_records(data)

    def test_empty_or_truncated_ledger_is_rejected(self):
        for data in ("", HEADER + "old\tbad\n"):
            with self.subTest(data=data), self.assertRaises(ValueError):
                read_records(data)


class InputKey(unittest.TestCase):
    """The key itself (race-input-v2) is exercised in test-race-key.py; here, that the plan keeps its matrix."""

    def test_build_parallelism_is_not_an_input(self):
        # -p sets how many packages go builds at once and changes no output; the runners' thread share puts different
        # values in GOFLAGS (setup on one runner, a leg on another), which made every leg's key differ from setup's.
        key = runpy.run_path(str(Path(__file__).with_name("race-key.py")))["plan"]
        spec = {"groups": [{"name": "sessions"}], "root_shards": [{"name": "root-a"}], "cloud_task_group": "tools",
                "root_package": "example/cmd", "step_ceiling_minutes": 80}
        inputs = {"sessions": "1" * 64, "example/cmd": "2" * 64}
        base = key(inputs, spec, {"GOVERSION": "go1.26", "GOFLAGS": "-modcacherw"})
        for flags in ("-modcacherw -p=2", "-p=4 -modcacherw", "-modcacherw -p 4", "-p=1 -modcacherw -p=8"):
            self.assertEqual(key(inputs, spec, {"GOVERSION": "go1.26", "GOFLAGS": flags}), base, flags)
        other = key(inputs, spec, {"GOVERSION": "go1.26", "GOFLAGS": "-modcacherw -p=2 -race"})
        self.assertTrue(all(base[n]["key"] != other[n]["key"] for n in base))

    def test_plan_matches_the_runner_matrix_including_unsharded_groups(self):
        root = Path(__file__).resolve().parent.parent
        spec = json.loads((root / "scripts/race-groups.json").read_text())
        # An explicitly empty shard list is the same as an absent one to race-groups.sh.
        spec["groups"].append({"name": "unsharded", "shards": []})
        spec["groups"].append({"name": "no-shard-field"})
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "race.json"
            path.write_text(json.dumps(spec))
            env = dict(os.environ, OLIVARES_RACE_GROUPS=str(path))
            runner = root / "scripts/race-groups.sh"
            groups = json.loads(subprocess.check_output(["bash", runner, "groups"], env=env))
            roots = json.loads(subprocess.check_output(["bash", runner, "root-shards"], env=env))
        inputs = {group["name"]: "a" * 64 for group in spec["groups"]}
        inputs[spec["root_package"]] = "b" * 64
        keys = runpy.run_path(str(root / "scripts/race-key.py"))["plan"](inputs, spec, {})
        self.assertEqual({name for name, entry in keys.items() if not entry["root"]}, set(groups))
        self.assertEqual({name for name, entry in keys.items() if entry["root"]}, set(roots))


class BatteryAdmission(unittest.TestCase):
    def setUp(self):
        evidence = runpy.run_path(str(Path(__file__).with_name("race-evidence.py")))
        self._admit = evidence["admit"]
        self.sources = (("battery-fixture.yml", "branch=main", ""),)
        self.repo = "org/project"
        self.sha = "a" * 40
        self.statuses = ["in_progress"]
        self.train_jobs = []
        self.calls = []

    def admit(self, *args, **kwargs):
        kwargs.setdefault("sources", self.sources)
        return self._admit(*args, **kwargs)

    def fetch(self, path):
        self.calls.append(path)
        if "/actions/workflows/battery-fixture.yml/runs?branch=main&status=" in path:
            runs = [{"id": 6, "run_attempt": 1, "head_branch": "main",
                     "path": ".github/workflows/battery-fixture.yml"}] if (
                         "status=in_progress" in path and self.statuses is not None) else []
            return {"total_count": len(runs), "workflow_runs": runs}
        if path == "repos/org/project/actions/runs/6/attempts/1/jobs?per_page=25&page=1":
            jobs = [{"id": i+1, "name": f"battery-{i}", "status": v} for i, v in enumerate(self.statuses)]
            return {"total_count": len(jobs), "jobs": jobs}
        self.fail(f"unexpected API access {path}")

    def test_waiting_battery_defers_new_groups_until_a_later_admission(self):
        # Running battery work has its slot. A queued sibling is waiting for one.
        self.assertTrue(self.admit(self.repo, "schedule", self.sha, "", self.fetch))
        self.statuses.append("queued")
        self.assertFalse(self.admit(self.repo, "schedule", self.sha, "", self.fetch))
        self.statuses[-1] = "in_progress"
        self.assertTrue(self.admit(self.repo, "schedule", self.sha, "", self.fetch))
        self.assertFalse(any("cancel" in path for path in self.calls))

    def test_a_starved_schedule_races_once_the_ledger_is_a_day_old(self):
        # Trains and pull-request batteries queue for runners nearly all day, so a schedule that
        # yields to every queued battery raced nothing for days and still reported success. It
        # still yields while the ledger holds a green row from the last day, and no longer after.
        now = datetime(2026, 11, 24, 4, 50, tzinfo=timezone.utc)
        self.statuses.append("queued")
        fresh = datetime(2026, 11, 23, 22, 0, tzinfo=timezone.utc)
        stale = datetime(2026, 11, 21, 22, 28, tzinfo=timezone.utc)
        self.assertFalse(self.admit(self.repo, "schedule", self.sha, "", self.fetch, now=now, last_raced=fresh))
        self.assertTrue(self.admit(self.repo, "schedule", self.sha, "", self.fetch, now=now, last_raced=stale))
        self.assertTrue(self.admit(self.repo, "schedule", self.sha, "", self.fetch, now=now, last_raced=None),
                        "an empty ledger has nothing recent to wait behind")

    def test_queued_run_with_no_reported_jobs_defers_new_work(self):
        def fetch(path):
            if "status=queued" in path:
                return self.fetch(path.replace("status=queued", "status=in_progress"))
            if "/jobs?" in path:
                return {"total_count": 0, "jobs": []}
            return self.fetch(path)
        self.assertFalse(self.admit(self.repo, "schedule", self.sha, "", fetch))

    def test_a_run_github_never_started_does_not_defer_forever(self):
        now = datetime(2026, 11, 18, 12, tzinfo=timezone.utc)
        def fetch(created):
            def answer(path):
                if "battery-fixture.yml" in path and "status=queued" in path:
                    runs = [{"id": 900001, "run_attempt": 1, "head_branch": "main",
                             "event": "push", "path": ".github/workflows/battery-fixture.yml", "created_at": created}]
                    return {"total_count": 1, "workflow_runs": runs}
                if "/runs/900001/attempts/1/jobs?" in path:
                    return {"total_count": 0, "jobs": []}
                if "/runs?" in path:
                    return {"total_count": 0, "workflow_runs": []}
                return self.fetch(path)
            return answer
        self.assertTrue(self.admit(self.repo, "schedule", self.sha, "", fetch("2026-11-11T20:41:23Z"), now=now))
        # A run queued an hour ago with no job yet is still waiting for one: it defers.
        self.assertFalse(self.admit(self.repo, "schedule", self.sha, "", fetch("2026-11-18T11:00:00Z"), now=now))

    def test_a_fresh_rerun_of_an_old_run_still_defers(self):
        # A re-run keeps the first attempt's created_at; the age that counts is the current attempt's.
        now = datetime(2026, 11, 18, 12, tzinfo=timezone.utc)
        def fetch(attempt, started):
            def answer(path):
                if "battery-fixture.yml" in path and "status=queued" in path:
                    run = {"id": 900002, "run_attempt": attempt, "head_branch": "main", "event": "push",
                           "path": ".github/workflows/battery-fixture.yml", "created_at": "2026-11-17T20:00:00Z"}
                    if started is not None:
                        run["run_started_at"] = started
                    return {"total_count": 1, "workflow_runs": [run]}
                if f"/runs/900002/attempts/{attempt}/jobs?" in path:
                    return {"total_count": 0, "jobs": []}
                if "/runs?" in path:
                    return {"total_count": 0, "workflow_runs": []}
                return self.fetch(path)
            return answer
        # Attempt 2 started ten minutes ago: waiting for a runner, not stuck, so new race work defers.
        self.assertFalse(self.admit(self.repo, "schedule", self.sha, "", fetch(2, "2026-11-18T11:50:00Z"), now=now))
        # Attempt 2 with no run_started_at: its age cannot be told, so it is not called stuck (defers).
        self.assertFalse(self.admit(self.repo, "schedule", self.sha, "", fetch(2, None), now=now))
        # Attempt 2 queued for seven hours with no job: stuck, does not defer.
        self.assertTrue(self.admit(self.repo, "schedule", self.sha, "", fetch(2, "2026-11-18T05:00:00Z"), now=now))

    def test_missing_workflow_is_expected_only_in_a_marked_export(self):
        def missing(path):
            raise HTTPError(path, 404, "Not Found", None, None)
        with tempfile.TemporaryDirectory() as tmp:
            checkout = Path(tmp)
            with self.assertRaises(HTTPError):
                self.admit(self.repo, "schedule", self.sha, "", missing, checkout=checkout)
            (checkout / ".olivares-public-export").touch()
            self.assertTrue(self.admit(self.repo, "schedule", self.sha, "", missing, checkout=checkout))
            workflow = checkout / ".github/workflows/battery-fixture.yml"
            workflow.parent.mkdir(parents=True)
            workflow.touch()
            with self.assertRaises(HTTPError):
                self.admit(self.repo, "schedule", self.sha, "", missing, checkout=checkout)

    def test_exact_owner_dispatch_overrides_admission_and_api_errors_cannot_admit(self):
        def unavailable(path):
            raise RuntimeError("cannot measure main battery")
        self.assertTrue(self.admit(self.repo, "workflow_dispatch", self.sha, self.sha, unavailable))
        with self.assertRaises(ValueError):
            self.admit(self.repo, "workflow_dispatch", self.sha, "b" * 40, unavailable)
        with self.assertRaises(RuntimeError):
            self.admit(self.repo, "schedule", self.sha, "", unavailable)


class ShiftingBatteryListing(unittest.TestCase):
    """The queued-runs listing is a live view: on a busy queue a run changes status between two
    page fetches, GitHub's total_count moves, and the nightly admission used to fail the whole
    race-full run (a measured run, «incomplete workflow_runs listing»). Admission restarts the
    listing, a bounded number of times, and defers when it never holds still; it never decides
    on a partial listing."""

    def setUp(self):
        evidence = runpy.run_path(str(Path(__file__).with_name("race-evidence.py")))
        self._admit = evidence["admit"]
        self.sources = (("battery-fixture.yml", "branch=main", ""),)
        # A script without the bound reads as 3, so main's behaviour, not a missing name, is what fails.
        self.tries = evidence.get("LISTING_TRIES", 3)
        self.repo, self.sha = "org/project", "a" * 40
        # One more than a page at the largest size a listing asks for, so it always spans two pages.
        self.runs = [{"id": 1000 + i, "run_attempt": 1, "head_branch": "main",
                      "path": ".github/workflows/battery-fixture.yml"} for i in range(101)]
        self.page1_fetches = 0
        self.paths = []

    def admit(self, *args, **kwargs):
        kwargs.setdefault("sources", self.sources)
        return self._admit(*args, **kwargs)

    @staticmethod
    def page_of(path):
        query = dict(part.split("=", 1) for part in path.split("?", 1)[1].split("&"))
        return int(query["per_page"]), int(query["page"])

    def fetch(self, shifts, job_status="in_progress"):
        """Serve the in-progress main batteries in the pages the listing asks for; the first
        `shifts` listings move between their pages (a run left the status, the total drops)."""
        def answer(path):
            self.paths.append(path)
            if "battery-fixture.yml/runs?branch=main&status=in_progress" in path:
                size, page = self.page_of(path)
                if page == 1:
                    self.page1_fetches += 1
                total = len(self.runs) - (1 if page > 1 and self.page1_fetches <= shifts else 0)
                return {"total_count": total, "workflow_runs": self.runs[(page - 1) * size:page * size]}
            if "/runs?" in path:
                return {"total_count": 0, "workflow_runs": []}
            if "/attempts/1/jobs?" in path:
                return {"total_count": 1, "jobs": [{"id": 1, "name": "battery", "status": job_status}]}
            raise AssertionError(f"unexpected API access {path}")
        return answer

    def test_a_listing_that_moves_once_is_read_again_and_decides(self):
        self.assertTrue(self.admit(self.repo, "schedule", self.sha, "", self.fetch(shifts=1)))
        self.assertEqual(self.page1_fetches, 2, "the moved listing is read again from its first page")
        self.page1_fetches = 0
        self.assertFalse(self.admit(self.repo, "schedule", self.sha, "", self.fetch(shifts=1, job_status="queued")),
                         "the second, stable reading still decides: a queued battery job defers new race work")

    def test_a_listing_that_never_holds_still_defers_instead_of_failing_the_run(self):
        self.assertFalse(self.admit(self.repo, "schedule", self.sha, "", self.fetch(shifts=99)))
        self.assertEqual(self.page1_fetches, self.tries, "bounded: it reads the listing LISTING_TRIES times")

    def test_a_partial_listing_is_never_taken_for_a_complete_one(self):
        # A last page short of its total on every reading: never «nothing queued», always a deferral.
        def partial(path):
            if "battery-fixture.yml/runs?branch=main&status=queued" in path:
                size, page = self.page_of(path)
                return {"total_count": len(self.runs), "workflow_runs": self.runs[:size] if page == 1 else []}
            return self.fetch(shifts=0)(path)
        self.assertFalse(self.admit(self.repo, "schedule", self.sha, "", partial))

    def test_the_runs_listing_reads_a_hundred_per_page_and_the_jobs_twenty_five(self):
        # Fewer pages, fewer chances for the listing to move under the reading. Job pages carry
        # step inventories, so their size stays bounded.
        self.assertTrue(self.admit(self.repo, "schedule", self.sha, "", self.fetch(shifts=0)))
        runs = [self.page_of(p)[0] for p in self.paths if "/runs?" in p]
        jobs = [self.page_of(p)[0] for p in self.paths if "/jobs?" in p]
        self.assertTrue(runs and jobs)
        self.assertEqual(set(runs), {100})
        self.assertEqual(set(jobs), {25})
        self.assertEqual(self.page1_fetches, 1, "101 runs at 100 a page: one listing of two pages")

    def test_malformed_data_is_still_an_error(self):
        def malformed(path):
            if "/runs?" in path:
                return {"total_count": "26", "workflow_runs": []}
            raise AssertionError(path)
        with self.assertRaises(ValueError):
            self.admit(self.repo, "schedule", self.sha, "", malformed)


class JobInventory(unittest.TestCase):
    def test_paged_job_inventory_must_be_complete_and_unique(self):
        jobs_for = runpy.run_path(str(Path(__file__).with_name("race-evidence.py")))["jobs_for"]
        jobs = [{"id": i} for i in range(28)]
        first = {"total_count": len(jobs), "jobs": jobs[:25]}
        second = {"total_count": len(jobs), "jobs": jobs[25:]}

        def pages(last):
            return {"run/jobs?per_page=25&page=1": first, "run/jobs?per_page=25&page=2": last}.__getitem__

        self.assertEqual(jobs_for("run", pages(second)), jobs)
        for last in (dict(second, total_count=27), dict(second, jobs=[]),
                     dict(second, jobs=[jobs[0], *jobs[26:]])):
            with self.subTest(page=last), self.assertRaises(ValueError):
                jobs_for("run", pages(last))


class RepositoryEvidence(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.scratch = Path(temp.name)
        self.tree = self.scratch / "candidate"
        self.tree.mkdir()
        self.scripts = self.tree / "scripts"
        self.scripts.mkdir()
        source = Path(__file__).resolve().parent
        # race-key.py keys each group by what `go list` reaches in a real (two-module) workspace.
        runpy.run_path(str(source / "test-race-key.py"))["make_workspace"](self.tree)
        self.git("init", "-q")
        self.git("add", "-A")
        self.git("commit", "-qm", "candidate")
        self.repo = self.scratch / "origin.git"
        self.git("init", "-q", "--bare", str(self.repo))
        self.git("remote", "add", "origin", self.repo.as_uri())
        # The only writer of the ledger: race-ledger.yml, which a person dispatches and confirms.
        workflow = yaml.safe_load((source.parent / ".github/workflows/race-ledger.yml").read_text())
        self.writer = next(step["run"] for step in workflow["jobs"]["append-ledger"]["steps"]
                           if step.get("name") == "Append verified rows to the race ledger")

    def git(self, *args):
        return subprocess.check_output(["git", "-c", "user.name=Fixture", "-c", "user.email=test@localhost",
                                        *args], cwd=self.tree, text=True).strip()

    def run_script(self, name, *args, check=True):
        return subprocess.run([sys.executable, "-I", self.scripts / name, *args], cwd=self.tree,
                              env=dict(os.environ, GOTOOLCHAIN="local", GOFLAGS=""),
                              capture_output=True, text=True, check=check)

    def write_rows(self, rows, check=True):
        env = dict(os.environ, GITHUB_SERVER_URL=self.scratch.as_uri(), GITHUB_REPOSITORY="origin",
                   RACE_ROWS=base64.b64encode(rows.encode()).decode("ascii"))
        return subprocess.run(["bash", "-c", self.writer], cwd=self.scratch, env=env,
                              capture_output=True, text=True, check=check)

    def test_the_exported_snapshot_has_no_key_for_a_group_it_withholds_whole(self):
        pattern = "github.com/olivaresai/olivares/modules/paid/..."
        spec = json.loads((self.scripts / "race-groups.json").read_text())
        spec["groups"].append({"name": "paid", "patterns": [pattern], "absent_when_unpublished": [pattern]})
        (self.scripts / "race-groups.json").write_text(json.dumps(spec))
        self.git("add", "scripts")
        self.git("commit", "-qm", "a paid group")
        self.assertEqual(set(json.loads(self.run_script("race-key.py").stdout)), {"workspace", "paid", "root-a"})
        (self.tree / ".olivares-public-export").touch()
        self.git("add", ".olivares-public-export")
        self.git("commit", "-qm", "the exported snapshot, without modules/paid")
        self.assertEqual(set(json.loads(self.run_script("race-key.py").stdout)), {"workspace", "root-a"})
        (self.tree / "modules/paid").mkdir(parents=True)
        (self.tree / "modules/paid/README").write_text("shipped after all")
        self.git("add", "modules")
        self.git("commit", "-qm", "the export ships modules/paid")
        self.assertEqual(set(json.loads(self.run_script("race-key.py").stdout)), {"workspace", "paid", "root-a"})

    def test_prose_outside_every_input_changes_no_key_and_go_source_changes_its_group(self):
        before = json.loads(self.run_script("race-key.py").stdout)
        self.assertEqual(set(before), {"workspace", "root-a"})
        self.git("commit", "--allow-empty", "-qm", "same inputs")
        self.assertEqual(before, json.loads(self.run_script("race-key.py").stdout))
        (self.tree / "README").write_text("not a race input")
        refused = self.run_script("race-key.py", check=False)
        self.assertNotEqual(refused.returncode, 0)
        self.assertIn("?? README", refused.stderr)
        self.git("add", "README")
        self.git("commit", "-qm", "change a file outside every package")
        self.assertEqual(before, json.loads(self.run_script("race-key.py").stdout))
        (self.tree / "w/w_test.go").write_text('package w\n\nimport "testing"\n\nfunc TestW2(t *testing.T) {}\n')
        self.git("add", "w")
        self.git("commit", "-qm", "change the workspace group's tests")
        after = json.loads(self.run_script("race-key.py").stdout)
        self.assertNotEqual(before["workspace"]["key"], after["workspace"]["key"])
        self.assertEqual(before["root-a"]["key"], after["root-a"]["key"])

    def test_empty_ledger_and_partial_candidate_name_the_uncovered_groups(self):
        candidate = self.git("rev-parse", "HEAD")
        absent = self.run_script("race-evidence.py", "revision", check=False)
        self.assertNotEqual(absent.returncode, 0)
        self.assertIn("root-a", absent.stderr)
        self.assertIn("workspace", absent.stderr)
        self.write_rows(record("root-a", "0" * 64, 1, 1, 3))
        revision = self.run_script("race-evidence.py", "revision").stdout.strip()
        failed = self.run_script("race-evidence.py", "verify", "--candidate", candidate,
                                 "--repository", "example/project", "--ledger-revision", revision, check=False)
        self.assertNotEqual(failed.returncode, 0)
        self.assertIn("workspace: no green record at this input key", failed.stderr)
        self.assertIn("root-a: no green record at this input key", failed.stderr)

    def test_concurrent_first_records_and_retries_preserve_both_jobs(self):
        first = record("workspace", "1" * 64, 1, 1, 2)
        second = record("root-a", "2" * 64, 2, 2, 5)
        with concurrent.futures.ThreadPoolExecutor(max_workers=2) as workers:
            list(workers.map(self.write_rows, (first, second)))
        head = self.run_script("race-evidence.py", "revision").stdout.strip()
        self.write_rows(first)
        self.assertEqual(self.run_script("race-evidence.py", "revision").stdout.strip(), head)
        rows = self.git("--git-dir", str(self.repo), "show", head + ":ledger.tsv")
        self.assertEqual({r.job_id for r in read_records(rows)}, {1, 2})
        collision = self.write_rows(record("root-a", "3" * 64, 1, 1, 3), check=False)
        self.assertNotEqual(collision.returncode, 0)
        self.assertEqual(self.run_script("race-evidence.py", "revision").stdout.strip(), head)


class LedgerReader(unittest.TestCase):
    """race-ledger.yml reads only the rows a finished race-full run of this repository kept, and only that run's."""

    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.scratch = Path(temp.name)
        workflow = yaml.safe_load((Path(__file__).resolve().parent.parent / ".github/workflows/race-ledger.yml").read_text())
        self.reader = next(step["run"] for step in workflow["jobs"]["append-ledger"]["steps"] if step.get("id") == "rows")
        bin_dir = self.scratch / "bin"
        bin_dir.mkdir()
        # A stand-in for gh: `api` answers the run, `run download -D DIR` leaves the kept rows in DIR.
        (bin_dir / "gh").write_text(
            "#!/bin/sh\n"
            "if [ \"$1\" = api ]; then cat \"$FAKE_RUN\"; exit 0; fi\n"
            "while [ $# -gt 0 ]; do [ \"$1\" = -D ] && cp \"$FAKE_ROWS\" \"$2/rows.tsv\"; shift; done\n")
        (bin_dir / "gh").chmod(0o755)
        self.path = f"{bin_dir}:{os.environ['PATH']}"

    def read(self, rows, run=None, run_id="41", attempt="2"):
        run = run or {"repository": {"full_name": "o/r"}, "head_repository": {"full_name": "o/r"},
                      "path": ".github/workflows/race-full.yml", "status": "completed"}
        (self.scratch / "run.json").write_text(json.dumps(run))
        (self.scratch / "rows.tsv").write_text(rows)
        output = self.scratch / "output"
        output.write_text("")
        env = dict(os.environ, PATH=self.path, GITHUB_REPOSITORY="o/r", GITHUB_OUTPUT=str(output),
                   RUN_ID=run_id, RUN_ATTEMPT=attempt, FAKE_RUN=str(self.scratch / "run.json"),
                   FAKE_ROWS=str(self.scratch / "rows.tsv"))
        done = subprocess.run(["bash", "-c", self.reader], cwd=self.scratch, env=env, capture_output=True, text=True)
        return done.returncode, output.read_text()

    def test_the_rows_of_the_named_run_are_handed_to_the_writer(self):
        rows = "a\t" + "0" * 64 + "\t" + "c" * 40 + "\t41\t2\t7\t2026-11-01T00:00:00+00:00\t3\n"
        rc, output = self.read(rows)
        self.assertEqual(rc, 0)
        self.assertEqual(output, "rows=" + base64.b64encode(rows.encode()).decode() + "\n")

    def test_a_row_of_another_run_or_attempt_is_refused(self):
        for run_id, attempt in (("41", "1"), ("42", "2")):
            with self.subTest(run_id=run_id, attempt=attempt):
                rows = "a\t" + "0" * 64 + "\t" + "c" * 40 + "\t41\t2\t7\t2026-11-01T00:00:00+00:00\t3\n"
                self.assertEqual(self.read(rows, run_id=run_id, attempt=attempt), (1, ""))

    def test_a_run_that_is_not_a_finished_race_full_run_of_this_repository_is_refused(self):
        rows = "a\t" + "0" * 64 + "\t" + "c" * 40 + "\t41\t2\t7\t2026-11-01T00:00:00+00:00\t3\n"
        base = {"repository": {"full_name": "o/r"}, "head_repository": {"full_name": "o/r"},
                "path": ".github/workflows/race-full.yml", "status": "completed"}
        for field, value in (("path", ".github/workflows/other.yml"), ("status", "in_progress"),
                             ("head_repository", {"full_name": "fork/r"})):
            with self.subTest(field=field):
                self.assertEqual(self.read(rows, run=dict(base, **{field: value})), (1, ""))

    def test_no_rows_and_bad_identifiers_are_refused(self):
        self.assertEqual(self.read(""), (1, ""))
        self.assertEqual(self.read("x", run_id="41;true"), (1, ""))


class Provenance(unittest.TestCase):
    def setUp(self):
        self.repo = "example/project"
        self.sha = "a" * 40
        self.tree = "b" * 40
        self.key = "0" * 64
        self.record = read_records(HEADER + record("root-a", self.key, 7, 1, 10))
        self.verify = runpy.run_path(str(Path(__file__).with_name("race-evidence.py")))["validate_records"]
        self.plan = {"root-a": {"key": self.key, "root": True, "cloud": False}}
        timestamp = "2026-01-01T00:00:00Z"
        self.run = {"id": 1, "run_attempt": 1, "head_sha": self.sha, "name": "race-full",
                    "display_title": "candidate", "path": ".github/workflows/race-full.yml",
                    "event": "workflow_dispatch", "head_repository": {"full_name": self.repo},
                    "repository": {"full_name": self.repo}, "run_started_at": timestamp,
                    "status": "completed", "conclusion": "cancelled"}
        self.job = {"id": 7, "run_id": 1, "run_attempt": 1, "head_sha": self.sha,
                    "name": "race-root (root-a)", "status": "completed", "conclusion": "success",
                    "steps": [dict(name=n, status="completed", conclusion="success")
                              for n in ["race this root shard", "Race input " + self.key]]}

        # The candidate is a later commit: the recorded one is its ancestor unless a test says otherwise.
        self.candidate = "c" * 40
        self.compare = {"status": "ahead", "merge_base_commit": {"sha": self.sha}}

    def fetch(self, path):
        return {f"repos/{self.repo}/actions/runs/1/attempts/1": self.run,
                f"repos/{self.repo}/actions/jobs/7": self.job,
                f"repos/{self.repo}/compare/{self.sha}...{self.candidate}": self.compare,
                f"repos/{self.repo}/git/commits/{self.sha}": {"sha": self.sha, "tree": {"sha": self.tree}}}[path]

    def check(self, *, tree=None, fetch=None, candidate=None):
        return self.verify(self.repo, self.plan, self.record, candidate or self.candidate, tree or self.tree,
                           fetch or self.fetch)

    def test_deferred_groups_get_no_receipt_and_completed_groups_keep_theirs(self):
        evidence = runpy.run_path(str(Path(__file__).with_name("race-evidence.py")))
        plan = {name: dict(self.plan["root-a"]) for name in ("root-a", "root-b", "root-c")}
        finished = dict(self.job, started_at="2026-01-01T00:00:00Z", completed_at="2026-01-01T00:01:00Z")
        deferred = dict(self.job, id=8, name="race-root (root-b)", steps=[
            dict(name="Defer this group for the main battery", status="completed", conclusion="success"),
            dict(name="race this root shard", status="completed", conclusion="skipped")])
        running = dict(self.job, id=9, name="race-root (root-c)", status="in_progress", conclusion=None)
        def fetch(path):
            if "/jobs?" in path:
                return {"total_count": 3, "jobs": [finished, deferred, running]}
            return self.fetch(path)
        rows = evidence["rows_for_run"](self.repo, self.sha, 1, 1, plan, fetch)
        self.assertEqual([row[0] for row in rows], ["root-a"])
        records = read_records(HEADER + base64.b64decode(evidence["encode_rows"](rows)).decode())
        valid, missing = self.verify(self.repo, plan, records, self.candidate, self.tree, self.fetch)
        self.assertEqual(valid, records)
        self.assertEqual(set(missing), {"root-b", "root-c"})
        self.assertEqual(running["status"], "in_progress")

    def test_individual_green_survives_a_cancelled_run(self):
        self.assertEqual(self.check(), (self.record, {}))

    def test_a_green_row_of_the_candidates_history_covers_it_at_the_same_key(self):
        # race-input-v2: a later commit that changed no input of the group (a README, a release script) keeps the key,
        # and the green job of its ancestor still covers it, whatever the two trees differ in.
        self.assertEqual(self.check(tree="3" * 40), (self.record, {}))
        self.compare = {"status": "identical", "merge_base_commit": {"sha": self.sha}}
        self.assertEqual(self.check(tree="3" * 40), (self.record, {}))
        # The candidate itself needs no comparison.
        self.assertEqual(self.check(tree="3" * 40, candidate=self.sha, fetch=lambda path: (
            self.fetch(path) if "/compare/" not in path and "/git/commits/" not in path else 1 / 0)), (self.record, {}))

    def test_a_squash_of_the_recorded_commit_is_covered_by_its_tree(self):
        self.compare = {"status": "diverged", "merge_base_commit": {"sha": "d" * 40}}
        self.assertEqual(self.check(), (self.record, {}))

    def test_a_branch_outside_the_candidates_history_and_tree_cannot_vouch_for_it(self):
        # The key is printed by the run itself: a dispatch on a branch that rewrote race-full.yml or race-key.py could
        # print the candidate's key without racing its inputs, so only reviewed history (or the same tree) counts.
        for status, base in (("diverged", "d" * 40), ("behind", self.candidate), ("ahead", "d" * 40)):
            with self.subTest(status=status):
                self.compare = {"status": status, "merge_base_commit": {"sha": base}}
                valid, errors = self.check(tree="3" * 40)
                self.assertEqual(valid, [])
                self.assertIn("neither in the candidate's history nor its tree", errors["root-a"])

    def test_unreadable_run_or_comparison_names_the_missing_group(self):
        def unavailable(path):
            raise ValueError("API unavailable")

        def no_compare(path):
            if "/compare/" in path:
                raise URLError("comparison unavailable")
            return self.fetch(path)
        for valid, errors in (self.check(fetch=unavailable), self.check(fetch=no_compare)):
            self.assertEqual(valid, [])
            self.assertIn("root-a", errors)

    def test_wrong_source_workflow_job_or_attempt_cannot_supply_evidence(self):
        for obj, field, wrong in ((self.run, "path", "other.yml"), (self.run, "id", 2),
                                  (self.run, "repository", {"full_name": "other/project"}),
                                  (self.job, "run_attempt", 2), (self.job, "head_sha", "2" * 40),
                                  (self.job, "name", "race-root (root-b)"), (self.job, "id", 8),
                                  (self.job, "conclusion", "skipped")):
            previous = obj[field]
            with self.subTest(field=field):
                obj[field] = wrong
                self.assertIn("root-a", self.check()[1])
            obj[field] = previous

    def test_successful_job_must_have_run_the_test_and_attested_the_key(self):
        for step in self.job["steps"]:
            with self.subTest(step=step["name"]):
                step["conclusion"] = "skipped"
                self.assertIn("root-a", self.check()[1])
            step["conclusion"] = "success"


class ParallelSplit(unittest.TestCase):
    def setUp(self):
        self.evidence = runpy.run_path(str(Path(__file__).with_name("race-evidence.py")))
        self.split = self.evidence["parallel_split"]

    def test_hosted_runs_keep_unbounded_parallelism(self):
        self.assertEqual(self.split("", "9", 54, 84), (256, 256))
        self.assertEqual(self.split("", "", 54, 84), (256, 256))

    def test_unset_variable_keeps_default_three_per_matrix_and_invalid_values_fail_closed(self):
        self.assertEqual(self.split("race", "", 54, 84), (3, 3))
        self.assertEqual(self.split("race", None, 54, 84), (3, 3))
        for bad in ("0", "-3", "nine", "9.5"):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                self.split("race", bad, 54, 84)

    def test_split_uses_all_configured_runners_without_exceeding_them(self):
        self.assertEqual(self.split("race", "9", 54, 84), (4, 5))
        self.assertEqual(self.split("race", "9", 54, 0), (9, 1))
        self.assertEqual(self.split("race", "9", 0, 84), (1, 9))
        self.assertEqual(self.split("race", "9", 3, 4), (3, 4))
        self.assertEqual(self.split("race", "9", 54, 2), (8, 1))
        self.assertEqual(self.split("race", "9", 2, 54), (1, 8))
        self.assertEqual(self.split("race", "9", 0, 0), (1, 1))

    def test_total_never_exceeds_configured_runners_for_any_multi_runner_pool(self):
        for total in range(2, 25):
            for n_ws, n_root in ((54, 84), (1, 84), (54, 1), (10, 10), (3, 2), (1, 1)):
                ws, root = self.split("race", str(total), n_ws, n_root)
                self.assertTrue(1 <= ws <= n_ws and 1 <= root <= n_root)
                self.assertLessEqual(ws + root, total)


if __name__ == "__main__":
    unittest.main()
