#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Read and append independently identifiable successful race jobs on the ledger branch."""

import argparse
import base64
import csv
from datetime import datetime, timezone
import io
import json
import math
from functools import cache
from urllib.request import Request, urlopen
from urllib.error import HTTPError, URLError
import os
from pathlib import Path
import re
import runpy
import subprocess
import sys


HERE = Path(__file__).resolve().parent
ledger = runpy.run_path(str(HERE / "race-ledger.py"))
REF = "refs/heads/race-ledger"
HELPER = """!f() { if test "$1" = get; then printf 'username=x-access-token\\npassword=%s\\n' "$GH_TOKEN"; fi; }; f"""
GIT = ["git", "-c", "credential.helper=", "-c", "credential.helper=" + HELPER]
EMPTY = "\t".join(ledger["COLUMNS"]) + "\n"
DEFAULT_PER_MATRIX_PARALLEL = 3
HOSTED_PARALLEL = 256


def parse_race_runners(raw):
    """Parse RACE_MAX_PARALLEL: empty returns None (fallback 3 per matrix); invalid values fail closed."""
    if raw is None or not str(raw).strip():
        return None
    text = str(raw).strip()
    if not re.fullmatch(r"[0-9]+", text) or int(text) < 1:
        raise ValueError(f"RACE_MAX_PARALLEL must be a positive integer, got {raw!r}")
    return int(text)


def parallel_split(ci_runner, race_runners_raw, n_ws, n_root):
    """Split RACE_MAX_PARALLEL across race-workspace and race-root without exceeding real runners.

    GitHub-hosted runs (empty ci_runner) stay unbounded at 256 per matrix. Self-hosted runs
    default to 3 per matrix when RACE_MAX_PARALLEL is unset; when set to a positive integer,
    the count is divided proportionally across active matrices so total concurrency never exceeds
    the configured real runners (for any pool of two or more runners; GitHub Actions requires
    max-parallel >= 1 per active matrix).
    """
    if not (ci_runner and str(ci_runner).strip()):
        return HOSTED_PARALLEL, HOSTED_PARALLEL
    total = parse_race_runners(race_runners_raw)
    if total is None:
        return DEFAULT_PER_MATRIX_PARALLEL, DEFAULT_PER_MATRIX_PARALLEL
    if n_ws <= 0 and n_root <= 0:
        return 1, 1
    if n_ws <= 0:
        return 1, min(total, n_root)
    if n_root <= 0:
        return min(total, n_ws), 1
    if total == 1:
        return 1, 1
    if n_ws + n_root <= total:
        return n_ws, n_root
    ws = round(total * n_ws / (n_ws + n_root))
    ws = max(1, min(ws, n_ws, total - 1))
    root = total - ws
    if root > n_root:
        root = n_root
        ws = min(n_ws, total - root)
    return ws, root


def fetch_json(path):
    request = Request(os.environ["GITHUB_API_URL"] + "/" + path,
                      headers={"Authorization": "Bearer " + os.environ["GH_TOKEN"],
                               "Accept": "application/vnd.github+json"})
    with urlopen(request, timeout=60) as response:
        return json.load(response)


class UnstableListing(ValueError):
    """A paged listing that moved between its pages (a run changed status as it was read): it
    is incomplete, and only reading it again from its first page can tell what it holds."""


# Job pages include step inventories, so their size stays bounded; a runs page is small, and fewer
# pages leave a busy queue fewer chances to move the listing between them.
JOBS_PAGE = 25
RUNS_PAGE = 100


def inventory(endpoint, field, fetch, page_size=JOBS_PAGE):
    # Bound the page size and reject an incomplete view.
    separator = "&" if "?" in endpoint else "?"
    rows, page, expected = [], 1, None
    while True:
        result = fetch(f"{endpoint}{separator}per_page={page_size}&page={page}")
        total, items = result["total_count"], result[field]
        if type(total) is not int or total < 0 or not isinstance(items, list) or len(items) > page_size:
            raise ValueError(f"malformed {field} listing")
        if expected is None:
            expected = total
        rows.extend(items)
        if total != expected or len(rows) > total or (len(rows) < total and len(items) != page_size):
            raise UnstableListing(f"incomplete {field} listing")
        if len(rows) == total:
            if len({item["id"] for item in rows}) != total:
                raise UnstableListing(f"duplicate ID in {field}")
            return rows
        page += 1


# How many times admission reads a listing that moved between its pages before it defers.
LISTING_TRIES = 3


def stable_inventory(endpoint, field, fetch, page_size=JOBS_PAGE):
    """The listing as one complete, unmoved reading, from its first page each time; UnstableListing
    when LISTING_TRIES readings all moved. A partial reading is never returned."""
    for attempt in range(1, LISTING_TRIES + 1):
        try:
            return inventory(endpoint, field, fetch, page_size)
        except UnstableListing:
            if attempt == LISTING_TRIES:
                raise


def jobs_for(endpoint, fetch=fetch_json):
    return inventory(f"{endpoint}/jobs", "jobs", fetch)


# A run GitHub left queued this long without a single job is stuck, not waiting: the 58 pull-request runs of
# 2026-11-11 (one of them a development train integration) never got a job, and the API can neither cancel nor
# delete them. Counted as a battery, one of them deferred every scheduled race group for good.
STUCK_SECONDS = 6 * 3600


def queued_seconds(run, now):
    """How long the CURRENT attempt has been queued, or None when that cannot be told.

    A re-run keeps the first attempt's created_at, so a fresh attempt N of an old run would look stuck by it;
    run_started_at is the current attempt's start. Without it, only a first attempt can fall back to created_at.
    """
    started = run.get("run_started_at") or (run.get("created_at") if run.get("run_attempt", 1) == 1 else None)
    if not started:
        return None
    return (now - datetime.fromisoformat(started.replace("Z", "+00:00"))).total_seconds()


def stuck(run, jobs, now):
    age = queued_seconds(run, now)
    return not jobs and age is not None and age > STUCK_SECONDS


# A schedule yields to a battery that waits for a runner, but not without end: trains and
# pull-request batteries queue nearly all day, and a schedule that always yielded raced nothing for
# days while reporting success. Once the ledger's newest green row is older than this, it races.
DEFER_LIMIT_SECONDS = 24 * 3600
_NOT_READ = object()


def private_battery_sources(checkout):
    """Battery workflows read from the withheld CI config when present; empty in the public export."""
    # export-closure: absent-by-design .github/ci/ci-evidence-private.json — development-only CI battery config; the export withholds it and the read below is guarded by file existence
    cfg = Path(checkout) / ".github" / "ci" / "ci-evidence-private.json"
    if not cfg.is_file():
        return ()
    data = json.loads(cfg.read_text(encoding="utf-8"))
    return tuple(tuple(row) for row in data.get("race_battery_sources", []))


def admit(repo, event, sha, candidate, fetch=fetch_json, *, checkout=HERE.parent, now=None,
          last_raced=_NOT_READ, sources=None):
    """A read-only admission decision, made before new work starts. `last_raced` is the finish of
    the ledger's newest green row (None for an empty ledger); left out, a schedule always yields."""
    now = now or datetime.now(timezone.utc)
    if event == "workflow_dispatch":
        if candidate != sha or not re.fullmatch(r"[0-9a-f]{40}", sha):
            raise ValueError("dispatch must name the exact candidate commit")
        return True
    if event != "schedule":
        raise ValueError("unexpected race admission event")
    if sources is None:
        sources = private_battery_sources(checkout)
    try:
        admitted = battery_admits(repo, sources, fetch, checkout, now)
    except UnstableListing as exc:
        # A busy queue moved the listing under every reading: what waits for a runner cannot be
        # told, so new race work waits for the next admission, as it does for a queued battery.
        print(f"Deferring new race work: the battery listing kept moving between its pages "
              f"({LISTING_TRIES} readings; {exc})", file=sys.stderr)
        admitted = False
    if admitted or last_raced is _NOT_READ:
        return admitted
    if last_raced is None or (now - last_raced).total_seconds() > DEFER_LIMIT_SECONDS:
        print("Racing although battery work waits for a runner: the race ledger's newest green row is "
              f"{'absent' if last_raced is None else last_raced.isoformat()}, over "
              f"{DEFER_LIMIT_SECONDS // 3600} h ago", file=sys.stderr)
        return True
    return False


def battery_admits(repo, sources, fetch, checkout, now):
    """Whether no battery run waits for a runner, read from complete, unmoved listings."""
    for workflow, query, job_prefix in sources:
        endpoint = f"repos/{repo}/actions/workflows/{workflow}/runs"
        for status in ("queued", "in_progress", "waiting", "pending", "requested"):
            try:
                runs = stable_inventory(f"{endpoint}?{query}&status={status}", "workflow_runs", fetch, RUNS_PAGE)
            except HTTPError as exc:
                if (exc.code == 404 and (checkout / ".olivares-public-export").is_file()
                        and not (checkout / ".github/workflows" / workflow).exists()):
                    break
                raise
            for run in runs:
                if (run["path"] != ".github/workflows/" + workflow
                        or (job_prefix and run["event"] != "pull_request")
                        or (not job_prefix and run["head_branch"] != "main")):
                    raise ValueError("unexpected workflow in the battery listing")
                attempt = f"repos/{repo}/actions/runs/{run['id']}/attempts/{run['run_attempt']}"
                jobs = stable_inventory(f"{attempt}/jobs", "jobs", fetch)
                known_battery = not job_prefix or "-train-integration-" in run["head_branch"]
                if status == "queued" and stuck(run, jobs, now):
                    print(f"Not waiting for run {run['id']}: attempt {run.get('run_attempt', 1)} queued "
                          f"{int(queued_seconds(run, now))} s with no job, over {STUCK_SECONDS} s: "
                          "a run GitHub never started", file=sys.stderr)
                    continue
                if status == "queued" and not jobs and known_battery:
                    print(f"Deferring new race work: queued battery run {run['id']} "
                          "has not reported its jobs", file=sys.stderr)
                    return False
                for job in jobs:
                    if job["status"] == "queued" and job["name"].startswith(job_prefix):
                        print(f"Deferring new race work: battery run {run['id']}, job {job['id']} "
                              f"({job['name']}) is queued for a runner", file=sys.stderr)
                        return False
    return True


def admission_from_event(last_raced=_NOT_READ):
    return admit(os.environ["GITHUB_REPOSITORY"], os.environ["GITHUB_EVENT_NAME"],
                 os.environ["GITHUB_SHA"], os.environ.get("RELEASE_CANDIDATE", ""), last_raced=last_raced)


def succeeded(item):
    return item["status"] == "completed" and item.get("conclusion") == "success"


def git(*args, data=None):
    return subprocess.run([*GIT, *args], input=data, text=True,
                          stdout=subprocess.PIPE, check=True).stdout


def revision():
    found = subprocess.run([*GIT, "ls-remote", "--exit-code", "origin", REF],
                           text=True, stdout=subprocess.PIPE)
    if found.returncode == 2:
        return None
    found.check_returncode()
    sha, ref = found.stdout.split()
    if ref != REF or not re.fullmatch(r"[0-9a-f]{40}", sha):
        raise ValueError("invalid race ledger revision")
    return sha


def read(sha):
    if sha is None:
        return EMPTY
    if not re.fullmatch(r"[0-9a-f]{40}", sha):
        raise ValueError("ledger revision must be a full commit ID")
    git("fetch", "-q", "--no-tags", "origin", sha)
    data = git("show", sha + ":ledger.tsv")
    ledger["read_records"](data)
    return data


def successful_steps(raw):
    steps = raw.get("steps")
    if not isinstance(steps, list):
        raise ValueError("job has no step inventory")
    return [s["name"] for s in steps if s["status"] == "completed" and s.get("conclusion") == "success"]


def check_job(raw, run, name, key, *, root, cloud):
    expected = f"race-{'root' if root else 'workspace'} ({name})"
    if ((raw["name"], raw["run_id"], raw["run_attempt"], raw["head_sha"])
            != (expected, run["id"], run["run_attempt"], run["head_sha"])
            or not succeeded(raw)):
        raise ValueError(f"{name}: job identity or conclusion mismatch")
    steps = successful_steps(raw)
    required = ["race this root shard" if root else "race this group", "Race input " + key]
    if cloud:
        required.append("race the cloud control plane")
    if any(steps.count(step) != 1 for step in required):
        raise ValueError(f"{name}: missing or repeated successful race step")


def check_run(raw, repo):
    if (raw["repository"]["full_name"] != repo or raw["head_repository"]["full_name"] != repo
            or raw["path"] != ".github/workflows/race-full.yml" or raw["name"] != "race-full"
            or raw["event"] not in {"schedule", "workflow_dispatch"}):
        raise ValueError("job belongs to an untrusted race run")
    return raw


def rows_for_run(repo, sha, run_id, attempt, plan, fetch=fetch_json):
    endpoint = f"repos/{repo}/actions/runs/{run_id}/attempts/{attempt}"
    run = check_run(fetch(endpoint), repo)
    if (run["id"], run["run_attempt"], run["head_sha"]) != (run_id, attempt, sha):
        raise ValueError("run does not match the requested source commit and attempt")
    jobs = jobs_for(endpoint, fetch)
    seen = set()
    rows = []
    for raw in jobs:
        match = re.fullmatch(r"race-(workspace|root) \(([^)]+)\)", raw["name"])
        if not match or not succeeded(raw):
            continue
        name = match[2]
        if name in seen or name not in plan:
            raise ValueError("duplicate or unexpected successful race job")
        seen.add(name)
        entry = plan[name]
        steps = successful_steps(raw)
        if "Defer this group for the main battery" in steps:
            if any(step.startswith("Race input ") or step.startswith("race this ") for step in steps):
                raise ValueError(f"{name}: both deferred and raced")
            continue
        check_job(raw, run, name, entry["key"], root=entry["root"], cloud=entry["cloud"])
        finished = datetime.fromisoformat(raw["completed_at"])
        minutes = max(1, math.ceil((finished - datetime.fromisoformat(raw["started_at"])).total_seconds() / 60))
        rows.append([name, entry["key"], sha, run["id"], attempt, raw["id"], finished.isoformat(), minutes])
    return rows


def encode_rows(rows):
    stream = io.StringIO()
    csv.writer(stream, delimiter="\t", lineterminator="\n").writerows(rows)
    data = stream.getvalue()
    ledger["read_records"](EMPTY + data)
    return base64.b64encode(data.encode()).decode("ascii")


def validate_records(repo, plan, records, candidate, candidate_tree, fetch):
    """Authenticate the latest row at each group's current input key. Older keys still inform rotation costs.

    The key (race-key.py, race-input-v2) binds the inputs the group's race job reads, so a green job of an earlier
    commit with the same key covers the candidate whatever else the two commits differ in (documentation, other
    workflows, release scripts). The row must still name a successful race-full job of this repository, at its
    recorded commit, that attested this key; and that commit must be the candidate's own history or carry the
    candidate's tree (a squash merge of it). The key is attested by the run itself, so a run dispatched on a branch
    that rewrote race-full.yml or race-key.py could print any key: only reviewed history, which ran the reviewed
    harness, may vouch for the candidate."""
    latest = {}
    for record in sorted(records, key=lambda r: (r.finished, r.job_id)):
        if record.group in plan and record.key == plan[record.group]["key"]:
            latest[record.group] = record

    @cache
    def run_for(run_id, attempt):
        run = check_run(fetch(f"repos/{repo}/actions/runs/{run_id}/attempts/{attempt}"), repo)
        if (run["id"], run["run_attempt"]) != (run_id, attempt):
            raise ValueError("wrong run or attempt")
        return run

    @cache
    def tree_for(commit):
        source = fetch(f"repos/{repo}/git/commits/{commit}")
        if source["sha"] != commit:
            raise ValueError("wrong source commit")
        return source["tree"]["sha"]

    @cache
    def vouches(commit):
        if commit == candidate:
            return True
        compared = fetch(f"repos/{repo}/compare/{commit}...{candidate}")
        if compared["status"] in ("ahead", "identical") and compared["merge_base_commit"]["sha"] == commit:
            return True
        return tree_for(commit) == candidate_tree

    valid, errors = [], {}
    for name, entry in plan.items():
        record = latest.get(name)
        if record is None:
            errors[name] = "no green record at this input key"
            continue
        try:
            run = run_for(record.run_id, record.attempt)
            if run["head_sha"] != record.commit:
                raise ValueError("recorded commit differs from the run's")
            if not vouches(record.commit):
                raise ValueError("recorded commit is neither in the candidate's history nor its tree")
            job = fetch(f"repos/{repo}/actions/jobs/{record.job_id}")
            if job["id"] != record.job_id:
                raise ValueError("wrong job ID")
            check_job(job, run, name, record.key, root=entry["root"], cloud=entry["cloud"])
        except (ValueError, KeyError, TypeError, URLError, OSError, subprocess.SubprocessError) as exc:
            errors[name] = str(exc)
        else:
            valid.append(record)
    return valid, errors


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["admit", "select", "record", "verify", "revision"])
    parser.add_argument("--repository")
    parser.add_argument("--candidate")
    parser.add_argument("--ledger-revision")
    args = parser.parse_args()
    if args.action == "admit":
        allowed = admission_from_event()
        with open(os.environ["GITHUB_OUTPUT"], "a") as output:
            print("admitted=" + ("true" if allowed else "false"), file=output)
        return
    if args.action == "revision":
        try:
            pinned = revision()
            if not pinned:
                raise ValueError("race ledger does not exist")
        except (ValueError, subprocess.SubprocessError) as exc:
            names = runpy.run_path(str(HERE / "race-key.py"))["current"]()
            raise SystemExit(f"cannot verify {', '.join(names)}: {exc}") from exc
        print(pinned)
        return
    if args.action == "verify":
        if not args.repository or not args.candidate or not args.ledger_revision:
            parser.error("verify requires repository, candidate and pinned ledger revision")
        if git("rev-parse", "HEAD").strip() != args.candidate:
            raise SystemExit("candidate does not match the checked-out commit")
        plan = runpy.run_path(str(HERE / "race-key.py"))["current"]()
        try:
            records = ledger["read_records"](read(args.ledger_revision))
        except (ValueError, subprocess.SubprocessError) as exc:
            raise SystemExit(f"cannot verify {', '.join(plan)}: {exc}") from exc
        _, errors = validate_records(args.repository, plan, records, args.candidate,
                                     git("rev-parse", "HEAD^{tree}").strip(), fetch_json)
        if errors:
            for name, reason in errors.items():
                print(f"{name}: {reason}", file=sys.stderr)
            raise SystemExit(1)
        print(f"{len(plan)} successful race groups verified at {args.candidate} using {args.ledger_revision}")
        return
    plan = json.loads(os.environ["RACE_PLAN"])
    if args.action == "record":
        rows = rows_for_run(os.environ["GITHUB_REPOSITORY"], os.environ["GITHUB_SHA"],
                            int(os.environ["GITHUB_RUN_ID"]), int(os.environ["GITHUB_RUN_ATTEMPT"]), plan)
        with open(os.environ["GITHUB_OUTPUT"], "a") as output:
            print("rows=" + encode_rows(rows), file=output)
        return
    spec = json.loads((HERE / "race-groups.json").read_text())
    selected = []
    records = ledger["read_records"](read(revision()))
    admitted = admission_from_event(max((r.finished for r in records), default=None))
    if admitted:
        cap = None if os.environ["GITHUB_EVENT_NAME"] == "workflow_dispatch" else spec["rotation"]["runner_minutes"]
        valid, _ = validate_records(os.environ["GITHUB_REPOSITORY"], plan, records, os.environ["GITHUB_SHA"],
                                    git("rev-parse", "HEAD^{tree}").strip(), fetch_json)
        history = [r for r in records if r.group not in plan or r.key != plan[r.group]["key"]]
        selected = ledger["select"](plan, history + valid, cap, datetime.now(timezone.utc).date().toordinal())
    ws_groups = [n for n in selected if not plan[n]["root"]]
    root_shards = [n for n in selected if plan[n]["root"]]
    ws_parallel, root_parallel = parallel_split(
        os.environ.get("CI_RUNNER", ""),
        os.environ.get("RACE_MAX_PARALLEL", ""),
        len(ws_groups),
        len(root_shards),
    )
    if not selected and os.environ.get("GITHUB_STEP_SUMMARY"):
        # A run that races nothing says so where its reader looks, so its green is not read as a race.
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as summary:
            print("**No race group ran in this run**: " + (
                "every group's input key already has a green row in the race ledger." if admitted else
                "it yielded to battery work waiting for a runner (see the setup log); the race ledger is unchanged."),
                file=summary)
    with open(os.environ["GITHUB_OUTPUT"], "a") as output:
        for field, values in (("groups", ws_groups),
                              ("root_shards", root_shards)):
            print(field + "=" + json.dumps(values, separators=(",", ":")), file=output)
        print(f"workspace_parallel={ws_parallel}", file=output)
        print(f"root_parallel={root_parallel}", file=output)
        print("plan=" + json.dumps(plan, separators=(",", ":")), file=output)
        print("cloud_group=" + spec["cloud_task_group"], file=output)


if __name__ == "__main__":
    main()
