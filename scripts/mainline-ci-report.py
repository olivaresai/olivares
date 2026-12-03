#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only

"""Reconcile completed mainline jobs with their GitHub tracking issues."""

import json
from itertools import count
import os
from pathlib import Path
import re
import urllib.error
import urllib.request


BOT = "github-actions[bot]"
FAILED = {"failure", "timed_out", "startup_failure", "action_required"}
MARKER = re.compile(r"<!-- mainline-ci run (\d+) attempt (\d+) -->")
LEGACY = re.compile(r"run (\d+) attempt (\d+)")


def pages(request, path, field=None):
    for page in count(1):
        result = request("GET", f"{path}&per_page=100&page={page}")
        items = result[field] if field else result
        yield from items
        if len(items) < 100:
            return


# Each reported workflow and the events that start its main runs. mainline-ci reports only from
# the public repository; battery and full-history secrets scans report wherever they run.
LEGACY_WORKFLOWS = {"mainline-ci", "merge-gate-check", "secrets-weekly"}
REPORTED = {"mainline-ci": {"push"}, "merge-gate-check": {"schedule", "push"}, "secrets-weekly": {"schedule"}}

REPORTED.update({"pr-check": {"push"}})
REPORTED.update({name: {"schedule"} for name in (
    "main-suite", "race-full", "release-first-hour", "export-check", "drills-nightly",
    "console-browser", "speed-rows", "e2e-claude", "pg-majors",
)})

# This script ships to the public Community repository. Everything added after the three legacy workflows reports only
# from a private repository (the development one; the event's repository.private): anywhere else, the public
# repository and every fork of it among them, it ends before any API call. No repository is named here: the published
# tree must not name the private development repository.
# New tracking issues one run may open; a job past the cap is filed by the next red run, never dropped for good.
MAX_NEW_ISSUES_PER_RUN = 10


def reportable(run, repo, private=False):
    name = run.get("name", "mainline-ci")
    # A run-name extends the workflow's name ("merge-gate-check main batteries"): match the prefix.
    if name.startswith("merge-gate-check"):
        name = "merge-gate-check"
    return (name in REPORTED and run.get("event") in REPORTED[name]
            and (name != "mainline-ci" or repo == "olivaresai/olivares")
            and (name in LEGACY_WORKFLOWS or private is True))


def community_record_cascaded(groups):
    compile_jobs = [job for key, jobs in groups.items()
                    if key == "compile" or key.startswith("compile / ") for job in jobs]
    partition_jobs = groups.get("community-partition", [])
    if not compile_jobs or not all(job.get("conclusion") == "success" for job in compile_jobs):
        return True
    if not partition_jobs or not all(job.get("conclusion") == "success" for job in partition_jobs):
        return True
    return any(job.get("conclusion") in {"cancelled", "timed_out", "startup_failure", None}
               for job in groups.get("community-functional", []))


def reconcile_run(run, repo, request, private=False):
    if (not reportable(run, repo, private)
            or run.get("status") != "completed" or run.get("head_branch") != "main"
            or (run.get("head_repository") or {}).get("full_name") != repo):
        return

    base = f"/repos/{repo}"
    run_id, attempt = int(run["id"]), int(run["run_attempt"])
    current = (run_id, attempt)
    marker = f"<!-- mainline-ci run {run_id} attempt {attempt} -->"
    latest_jobs = {}
    # A single-partition rerun must retain the other partitions' last verdicts.
    for job in pages(request, f"{base}/actions/runs/{run_id}/jobs?filter=all", "jobs"):
        job_attempt = job.get("run_attempt", 1)
        previous = latest_jobs.get(job["name"])
        if job_attempt <= attempt and (previous is None or job_attempt > previous.get("run_attempt", 1)):
            latest_jobs[job["name"]] = job
    groups = {}
    for job in latest_jobs.values():
        name = job["name"].split(" (", 1)[0]
        groups.setdefault(name, []).append(job)

    issues = list(pages(request, f"{base}/issues?state=all"))
    # A merge's battery runs part of the shards; only the whole scheduled battery proves a recovery.
    partial = run.get("event") == "push" and run.get("name", "").startswith("merge-gate-check")
    workflow = run.get("name", "mainline-ci")
    is_battery = workflow == "merge-gate-check" or workflow.startswith("merge-gate-check")
    opened = 0
    for name, jobs in groups.items():
        if is_battery and name == "community-record" and community_record_cascaded(groups):
            continue
        failed = [job for job in jobs if job["conclusion"] in FAILED]
        green = all(job["conclusion"] == "success" for job in jobs)
        if not failed and not green:
            continue
        prefix = "mainline-ci" if workflow in LEGACY_WORKFLOWS or workflow.startswith("merge-gate-check") else workflow
        title = f"{prefix}: job {name} failed on main"
        matches = [issue for issue in issues if "pull_request" not in issue
                   and issue["user"]["login"] == BOT
                   and (issue["title"] == title or issue["title"].startswith(title + " @ "))]
        issue = max(matches, key=lambda item: item["number"], default=None)
        path = f"{base}/issues/{issue['number']}" if issue else None
        history = {}
        for match in matches:
            history[match["number"]] = [match.get("body") or ""]
            history[match["number"]].extend(
                comment.get("body") or "" for comment in pages(
                    request, f"{base}/issues/{match['number']}/comments?")
                if comment["user"]["login"] == BOT)
        latest = max((tuple(map(int, match)) for bodies in history.values() for body in bodies
                      for match in (MARKER.findall(body) or LEGACY.findall(body))), default=(0, 0))
        if latest > current:
            continue
        # A delivered recovery comment may have succeeded before the close failed.
        delivered = issue and any(marker in body for body in history[issue["number"]])
        url = run["html_url"]
        body = f"{marker}\nRun [{run_id}, attempt {attempt}]({url}) · commit `{run['head_sha']}`.\n"
        duplicates = [match for match in matches if match is not issue]
        if duplicates:
            body += "\nPrevious reports: " + ", ".join(f"#{match['number']}" for match in duplicates) + ".\n"
        if failed:
            if not delivered:
                body += "\nFailed jobs:\n"
                for job in failed:
                    steps = ", ".join(step["name"] for step in job.get("steps", [])
                                      if step.get("conclusion") in FAILED) or job["conclusion"]
                    body += f"\n- [{job['name']}]({job.get('html_url', url)}): {steps}."
                if issue:
                    request("POST", path + "/comments", {"body": body})
                elif opened >= MAX_NEW_ISSUES_PER_RUN:
                    print(f"::warning::{title}: not filed, this run already opened {MAX_NEW_ISSUES_PER_RUN} issues; "
                          "the next red run files it")
                    continue
                else:
                    request("POST", base + "/issues", {"title": title, "body": body})
                    opened += 1
            if issue and issue["state"] == "closed":
                request("PATCH", path, {"state": "open"})
        elif issue and issue["state"] == "open" and not partial:
            if not delivered:
                request("POST", path + "/comments", {"body": body + "\nRecovered: every job partition passed."})
            request("PATCH", path, {"state": "closed", "state_reason": "completed"})
        for duplicate in duplicates:
            if duplicate["state"] != "open":
                continue
            duplicate_path = f"{base}/issues/{duplicate['number']}"
            if not any(marker in text for text in history[duplicate["number"]]):
                request("POST", duplicate_path + "/comments", {
                    "body": f"{marker}\nTracked in #{issue['number']}; prior reports are preserved here."})
            request("PATCH", duplicate_path, {"state": "closed",
                    "state_reason": "not_planned" if failed else "completed"})


def main():
    event = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text())
    token = os.environ["GH_TOKEN"]
    api = os.environ.get("GITHUB_API_URL", "https://api.github.com").rstrip("/")

    def request(method, path, data=None):
        payload = json.dumps(data).encode() if data is not None else None
        req = urllib.request.Request(api + path, data=payload, method=method, headers={
            "Authorization": f"Bearer {token}",
            "Accept": "application/vnd.github+json",
            "Content-Type": "application/json",
            "X-GitHub-Api-Version": "2022-11-28",
        })
        try:
            with urllib.request.urlopen(req, timeout=30) as response:
                return json.load(response)
        except urllib.error.HTTPError as error:
            raise RuntimeError(f"GitHub {method} {path}: HTTP {error.code}") from None

    private = (event.get("repository") or {}).get("private") is True
    reconcile_run(event["workflow_run"], os.environ["GITHUB_REPOSITORY"], request, private)


if __name__ == "__main__":
    main()
