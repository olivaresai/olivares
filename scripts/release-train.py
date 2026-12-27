#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The release train's decisions, for .github/workflows/release-train.yml.

The train moves one release from stage to stage. Every stage is a run of a workflow that already exists, run as
itself: release.yml builds and signs the draft on the tag push (phase 1) and publishes it on a dispatch whose
publishing job waits for the protected `ota-release-ceremony` approval (phase 2); publish-packages.yml publishes
the package channels. release.yml's phase 2 binds what it publishes to a COMPLETED, successful tag-push run of
release.yml itself (scripts/release-finalize-stable.sh), so the train never builds or publishes inside its own
run: it waits for each run to finish and starts the next one.

`stage` reads the run that just finished (by its id, from GitHub, never from the event payload) and answers:

  qualify   a successful tag-push run of release.yml whose tag points at the commit it built: install the
            draft's signed assets on every supported system, then request phase 2
  packages  a successful phase-2 run of release.yml, for a release that is now published at that commit
  verify    a successful publish-packages run for a published release, which means its clean apt, rpm and APK
            clients verified the promoted channels: deploy the documentation
  none      anything else, with the reason on stderr (the train stops; the failed run says why)

A person's dispatch names the stage (`qualify`, `packages` or `verify`), the version and the confirmation
«train <stage> <version>»; the same checks then run on the tag and the release, and `verify` also needs that
successful publish-packages run.

`publication`, `packages`, `docs` and `draft-assets` are the steps of those stages that read before the workflow
acts: whether phase 2 may be requested now (never while another release's run is in flight, never twice for one
version, never for a version older than the latest published one), whether the packages of a version still need
publishing (only for the latest published release: the channels never move down), whether the documentation may be
deployed (only once the version's packages are verified, and once), and the draft's assets, fetched by exact asset
id and checked against its checksums. A key-signed draft (`--signing key`: the preprod act of a private repository)
carries no certificate, and with `--packages` the train also fetches its linux amd64 native packages, which the
installer matrix installs there in place of install.sh's keyless check.

`latest`, `qualified`, `newer` and `unpublished` are the guards the publishing workflows run before a job writes:
`latest` before anything moves a channel or a «latest» surface (publish-packages.yml, and release.yml's phase-2
image aliases, mirrors and Homebrew tap), which only the latest published release may do; `qualified` before a
«latest» surface moves, which it does only once the version's installer was proven on every supported system after
its last build on the tag's commit — either by the train's qualification run or by phase 2's post-publication
installer-matrix run on the published bytes; `newer` before phase 2 publishes, which it does only for a version above
the latest published one, so GitHub's latest release never moves down; `unpublished` before phase 1 builds or uploads
anything, which it may do only while the release of its tag is a draft or absent: a published release's assets and
images are never rebuilt or replaced.

Exit 0 with an answer, 1 on a refusal, 2 when GitHub could not be read (could not look is not an answer).
"""
from __future__ import annotations

import argparse
import datetime
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys
import time
import urllib.parse

TAG = re.compile(r"([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)")
SHA = re.compile(r"[0-9a-f]{40}")
RELEASE_WORKFLOW = ".github/workflows/release.yml"
TRAIN_WORKFLOW = "release-train.yml"
PACKAGES_WORKFLOW = ".github/workflows/publish-packages.yml"
INSTALLER_MATRIX_WORKFLOW = "installer-matrix.yml"
PHASE2_ACTOR = "github-actions[bot]"
PUBLIC_REPOSITORY = "olivaresai/olivares"
LINUX_INSTALLER_FAMILIES = ("debian", "ubuntu", "fedora", "opensuse-leap", "alpine")
LINUX_INSTALLER_JOB_RE = re.compile(r"^linux-installer \(([a-z0-9-]+)(?:\)|, [^\s)].*)$")
DISPATCHED_STAGES = ("qualify", "packages", "verify")
ACTIVE = ("queued", "in_progress", "waiting", "requested", "pending", "action_required")
PAGE = 100
_sleep = time.sleep
_monotonic = time.monotonic


class Blind(Exception):
    """GitHub could not be read, or answered something that is not what was asked."""


class Refused(Exception):
    """The answer is no, for the stated reason."""


def api(path, binary=False):
    """One answer of GitHub's REST API through gh: decoded JSON, or the raw bytes of an asset."""
    args = ["gh", "api", path] if not binary else ["gh", "api", "-H", "Accept: application/octet-stream", path]
    try:
        result = subprocess.run(args, stdin=subprocess.DEVNULL, capture_output=True, timeout=600)
    except (OSError, subprocess.TimeoutExpired) as exc:
        raise Blind(f"gh api {path.split('?')[0]} did not answer: {exc}") from None
    if result.returncode:
        raise Blind(f"gh api {path.split('?')[0]} failed (exit {result.returncode})")
    if binary:
        return result.stdout
    try:
        return json.loads(result.stdout)
    except ValueError:
        raise Blind(f"gh api {path.split('?')[0]} did not return JSON") from None


def version_key(tag):
    m = TAG.fullmatch(tag or "")
    if not m:
        raise Refused(f"{tag!r} is not a release version (bare MAJOR.MINOR.PATCH)")
    return tuple(int(x) for x in m.groups())


def field(obj, key, kind, where):
    value = obj.get(key) if isinstance(obj, dict) else None
    if not isinstance(value, kind) or isinstance(value, bool) and kind is not bool:
        raise Blind(f"{where}: no valid {key}")
    return value


def tag_commit(repository, tag):
    """The commit a tag names, through an annotated tag object when there is one."""
    ref = api(f"repos/{repository}/git/ref/tags/{tag}")
    obj = ref.get("object") if isinstance(ref, dict) else None
    if not isinstance(ref, dict) or ref.get("ref") != f"refs/tags/{tag}" or not isinstance(obj, dict):
        raise Blind(f"the tag {tag} did not read back as refs/tags/{tag}")
    kind, sha = obj.get("type"), obj.get("sha")
    if kind == "tag":
        tagged = api(f"repos/{repository}/git/tags/{sha}")
        obj = tagged.get("object") if isinstance(tagged, dict) else None
        if not isinstance(obj, dict):
            raise Blind(f"the tag object of {tag} did not read back")
        kind, sha = obj.get("type"), obj.get("sha")
    if kind != "commit" or not isinstance(sha, str) or not SHA.fullmatch(sha):
        raise Refused(f"the tag {tag} does not name a commit")
    return sha


def on_main(repository, commit):
    """The commit is on main: main is that commit or descends from it (release_tag.py tags main's head only; this
    holds the train to the same even if a tag reached another commit)."""
    answer = api(f"repos/{repository}/compare/{commit}...main")
    status = answer.get("status") if isinstance(answer, dict) else None
    if status not in ("ahead", "identical", "behind", "diverged"):
        raise Blind(f"the comparison of {commit} with main did not read")
    if status not in ("ahead", "identical"):
        raise Refused(f"{commit} is not on main (main is {status} of it): a release is cut from main only")


def run_of(repository, run_id):
    if not re.fullmatch(r"[1-9][0-9]*", str(run_id or "")):
        raise Refused(f"{run_id!r} is not a run id")
    run = api(f"repos/{repository}/actions/runs/{run_id}")
    where = f"run {run_id}"
    repo = (run.get("repository") or {}).get("full_name") if isinstance(run, dict) else None
    if repo != repository:
        raise Refused(f"{where} belongs to {repo!r}, not {repository}")
    return {k: field(run, k, str, where) for k in ("path", "event", "status", "head_branch", "head_sha")} | {
        "conclusion": run.get("conclusion") if isinstance(run.get("conclusion"), str) else ""}


def published_release(repository, tag):
    """The published, non-draft release of a tag, or a refusal."""
    rel = api(f"repos/{repository}/releases/tags/{tag}")
    if not isinstance(rel, dict) or rel.get("tag_name") != tag:
        raise Blind(f"the release {tag} did not read back")
    if rel.get("draft") is not False or rel.get("prerelease") is not False \
            or not isinstance(rel.get("published_at"), str):
        raise Refused(f"the release {tag} is not published (draft={rel.get('draft')}, prerelease={rel.get('prerelease')})")
    return rel


def decide_run(repository, run_id):
    run = run_of(repository, run_id)
    where = f"run {run_id} ({run['path']}, {run['event']})"
    if run["status"] != "completed" or run["conclusion"] != "success":
        raise Refused(f"{where} is {run['status']}/{run['conclusion'] or '-'}: the train stops here; it goes on when the "
                      "failed jobs of that run are re-run green, or when a person dispatches this workflow")
    tag = run["head_branch"]
    version_key(tag)
    commit = tag_commit(repository, tag)
    if commit != run["head_sha"]:
        raise Refused(f"{where} built {run['head_sha']}, but the tag {tag} names {commit}")
    on_main(repository, commit)
    if run["path"] == RELEASE_WORKFLOW and run["event"] == "push":
        return "qualify", tag, commit
    if run["path"] == RELEASE_WORKFLOW and run["event"] == "workflow_dispatch":
        published_release(repository, tag)
        return "packages", tag, commit
    if run["path"] == PACKAGES_WORKFLOW and run["event"] == "workflow_dispatch":
        published_release(repository, tag)
        return "verify", tag, commit
    raise Refused(f"{where} is not a stage of the train")


def decide_dispatch(repository, stage, version, confirm):
    if stage not in DISPATCHED_STAGES:
        raise Refused(f"{stage!r} is not a stage a person dispatches ({', '.join(DISPATCHED_STAGES)})")
    version_key(version)
    if confirm != f"train {stage} {version}":
        raise Refused(f"the confirmation must read exactly «train {stage} {version}»")
    commit = tag_commit(repository, version)
    on_main(repository, commit)
    if stage == "qualify":
        best = latest_published(repository)
        if best is not None and version_key(version) < version_key(best):
            raise Refused(f"the latest published release is {best}; {version} is older and cannot be qualified")
    else:
        published_release(repository, version)
    if stage == "verify":
        verified_packages(repository, version, commit)
    return stage, version, commit


def runs(repository, workflow, query=""):
    """Every run of a workflow file (paged, the total pinned by the first page)."""
    items, page, total = [], 1, None
    while True:
        answer = api(f"repos/{repository}/actions/workflows/{workflow}/runs?per_page={PAGE}&page={page}{query}")
        count, batch = (answer.get("total_count"), answer.get("workflow_runs")) if isinstance(answer, dict) else (None, None)
        if not isinstance(count, int) or isinstance(count, bool) or not isinstance(batch, list) or len(batch) > PAGE:
            raise Blind(f"the runs of {workflow}: page {page} has no valid total_count or workflow_runs")
        total = count if total is None else total
        if count != total:
            raise Blind(f"the runs of {workflow} changed while they were read")
        items += batch
        if len(items) >= total or not batch:
            break
        page += 1
    if len(items) < total:
        raise Blind(f"the runs of {workflow} ended short of their total")
    return items


def run_jobs(repository, run_id):
    """Every job of a workflow run (paged, the total pinned by the first page)."""
    items, page, total = [], 1, None
    while True:
        answer = api(f"repos/{repository}/actions/runs/{run_id}/jobs?per_page={PAGE}&page={page}")
        count, batch = (answer.get("total_count"), answer.get("jobs")) if isinstance(answer, dict) else (None, None)
        if not isinstance(count, int) or isinstance(count, bool) or not isinstance(batch, list) or len(batch) > PAGE:
            raise Blind(f"the jobs of run {run_id}: page {page} has no valid total_count or jobs")
        total = count if total is None else total
        if count != total:
            raise Blind(f"the jobs of run {run_id} changed while they were read")
        items += batch
        if len(items) >= total or not batch:
            break
        page += 1
    if len(items) < total:
        raise Blind(f"the jobs of run {run_id} ended short of their total")
    return items


def linux_installer_family(job_name):
    """Exact Linux family from a matrix job name, or None.

    Matches both the explicit workflow name `linux-installer (<family>)` and GitHub's composed
    matrix name `linux-installer (<family>, <image>...)` (which GitHub truncates at 100 chars).
    """
    if not isinstance(job_name, str):
        return None
    m = LINUX_INSTALLER_JOB_RE.fullmatch(job_name)
    return m.group(1) if m else None


def verify_installer_jobs(repository, run_id, run_url, version, conclusion, jobs, require_macos=None):
    """Verify the completed jobs of an installer-matrix run against the family completeness contract."""
    if require_macos is None:
        require_macos = repository == PUBLIC_REPOSITORY
    bad_jobs = [
        f"{j.get('name', '?')}: {j.get('conclusion') or j.get('status') or 'unknown'}"
        for j in jobs
        if isinstance(j, dict) and j.get("conclusion") not in ("success", "skipped")
    ]
    if conclusion != "success":
        detail = f"; non-success jobs: {', '.join(bad_jobs)}" if bad_jobs else ""
        raise Refused(
            f"post-publication {INSTALLER_MATRIX_WORKFLOW} run {run_id} ({run_url}) "
            f"for {version} concluded {conclusion or 'none'} (not success){detail}"
        )
    if bad_jobs:
        raise Refused(
            f"post-publication {INSTALLER_MATRIX_WORKFLOW} run {run_id} ({run_url}) "
            f"for {version} has non-success jobs: {', '.join(bad_jobs)}"
        )
    passed_families = set()
    passed_names = set()
    for job in jobs:
        if not isinstance(job, dict) or job.get("conclusion") != "success":
            continue
        name = job.get("name")
        if isinstance(name, str):
            passed_names.add(name)
        fam = linux_installer_family(name)
        if fam is not None:
            passed_families.add(fam)
    missing_linux = [f"linux-installer ({fam})" for fam in LINUX_INSTALLER_FAMILIES
                     if fam not in passed_families]
    if missing_linux:
        raise Refused(
            f"post-publication {INSTALLER_MATRIX_WORKFLOW} run {run_id} ({run_url}) "
            f"for {version} did not pass required Linux legs: {', '.join(missing_linux)}"
        )
    if require_macos and "macos-installer" not in passed_names:
        raise Refused(
            f"post-publication {INSTALLER_MATRIX_WORKFLOW} run {run_id} ({run_url}) "
            f"for {version} did not pass macos-installer"
        )


def expected_installer_title(version):
    """The workflow run-name / API display_title emitted by installer-matrix.yml for a published version."""
    return f"installer-matrix ({version})"


def _run_actor(item):
    actor = item.get("actor") if isinstance(item, dict) else None
    login = actor.get("login") if isinstance(actor, dict) else None
    return login if isinstance(login, str) and login else None


def _installer_runs_query(version, tag_sha, actor=PHASE2_ACTOR):
    """Narrow installer-matrix.yml run listings to one page for this exact release."""
    q = f"&head_sha={tag_sha}&branch={version}&event=workflow_dispatch"
    if actor:
        q += f"&actor={urllib.parse.quote(actor, safe='')}"
    return q


def _call_with_wait(fn, wait, deadline, poll):
    """Retry transient Blind errors inside `deadline` when `wait` is true; raise Blind on exhaustion."""
    while True:
        try:
            return fn()
        except Blind:
            if not wait or _monotonic() >= deadline:
                raise
            remaining = deadline - _monotonic()
            if remaining > 0:
                _sleep(min(poll, remaining))


def _list_installer_candidates(repository, version, tag_sha, floor, want_title, after_run_id=0, actor=PHASE2_ACTOR):
    """Return `(candidates, ignored, max_id)` for post-publication installer-matrix runs of this release.

    A run belongs to this release only when repository, event (`workflow_dispatch`), tag (`head_branch`),
    commit (`head_sha`), requester (`actor.login`), `display_title` (`installer-matrix (<version>)`), and
    `created_at >= floor` all match. Candidates are ordered newest-id first.
    """
    query = _installer_runs_query(version, tag_sha, actor)
    candidates, ignored, max_id = [], [], 0
    for item in runs(repository, INSTALLER_MATRIX_WORKFLOW, query):
        if not isinstance(item, dict):
            raise Blind(f"a run of {INSTALLER_MATRIX_WORKFLOW} is not a JSON object")
        rid = item.get("id")
        if not isinstance(rid, int) or isinstance(rid, bool):
            raise Blind(f"a run of {INSTALLER_MATRIX_WORKFLOW} has no id")
        if rid > max_id:
            max_id = rid
        repo_name = (item.get("repository") or {}).get("full_name") if isinstance(item.get("repository"), dict) else None
        if repo_name != repository:
            continue
        if item.get("event") != "workflow_dispatch":
            continue
        if item.get("head_branch") != version or item.get("head_sha") != tag_sha:
            continue
        if actor and _run_actor(item) != actor:
            continue
        if rid <= after_run_id:
            continue
        if instant(item.get("created_at"), f"run {rid}") < floor:
            continue
        if item.get("display_title") == want_title:
            candidates.append(item)
        else:
            ignored.append(item)
    candidates.sort(key=lambda r: r["id"], reverse=True)
    return candidates, ignored, max_id


def _pick_active_candidate(candidates, exclude_ids=()):
    """Prefer an in-progress run (immune to pending replacement) over a queued/pending run."""
    active = [r for r in candidates if r.get("status") != "completed" and r["id"] not in exclude_ids]
    if not active:
        return None
    running = [r for r in active if r.get("status") == "in_progress"]
    return running[0] if running else active[0]


def published_installer_plan(repository, version, commit="", wait=False, timeout=180, poll=15, actor=PHASE2_ACTOR):
    """Decide whether qualify-published-installer should adopt an existing run or dispatch a new one.

    Returns `(action, run_id, after_id)`:
      - `("passed", run_id, 0)`: a post-publication run of this exact release already passed every leg.
      - `("adopt", run_id, 0)`: a post-publication run of this exact release is already active; wait for it.
      - `("dispatch", None, max_id)`: no passed or active run exists; dispatch a new run and wait after `max_id`.
    """
    version_key(version)
    tag_sha = tag_commit(repository, version)
    if commit:
        if not SHA.fullmatch(commit):
            raise Refused(f"{commit!r} is not a 40-hex commit SHA")
        if commit != tag_sha:
            raise Refused(f"the tag {version} names {tag_sha}, not {commit}")
    rel = published_release(repository, version)
    published_at = instant(rel.get("published_at"), f"release {version}")
    want_title = expected_installer_title(version)
    deadline = _monotonic() + max(0, timeout)

    def url_of(obj, rid):
        u = obj.get("html_url") if isinstance(obj, dict) else None
        return u if isinstance(u, str) and u else f"https://github.com/{repository}/actions/runs/{rid}"

    candidates, _ignored, max_id = _call_with_wait(
        lambda: _list_installer_candidates(repository, version, tag_sha, published_at, want_title, 0, actor),
        wait, deadline, poll,
    )
    for cand in candidates:
        if cand.get("status") == "completed" and cand.get("conclusion") == "success":
            cid = cand["id"]
            jobs = _call_with_wait(lambda cid=cid: run_jobs(repository, cid), wait, deadline, poll)
            try:
                verify_installer_jobs(repository, cid, url_of(cand, cid), version, "success", jobs)
            except Refused:
                continue
            return "passed", cid, 0
    active = _pick_active_candidate(candidates)
    if active is not None:
        return "adopt", active["id"], 0
    return "dispatch", None, max_id


def published_installer(repository, version, commit="", after_run_id=0, wait=False,
                        timeout=5700, poll=15, appear_timeout=180, min_created=None, actor=PHASE2_ACTOR):
    """Fail-closed verdict for the post-publication installer-matrix run of `version`.

    Lists only `workflow_dispatch` runs of `installer-matrix.yml` filtered by `head_sha`, `branch`,
    and `actor` (one page, bounded). Accepts a run only when repository, event, tag, commit, actor,
    `display_title` (`installer-matrix (<version>)`), and `created_at >= max(published_at, min_created)`
    all match. In wait mode, retries transient Blind errors inside the wait bound, recovers if a
    queued run is cancelled by pending replacement while another run of this release is active or
    green, and still raises Blind (`COULD NOT LOOK`) if the bound ends without a complete reading.
    """
    version_key(version)
    if not isinstance(after_run_id, int) or isinstance(after_run_id, bool) or after_run_id < 0:
        raise Refused(f"after-run-id must be a non-negative integer, got {after_run_id!r}")
    tag_sha = tag_commit(repository, version)
    if commit:
        if not SHA.fullmatch(commit):
            raise Refused(f"{commit!r} is not a 40-hex commit SHA")
        if commit != tag_sha:
            raise Refused(f"the tag {version} names {tag_sha}, not {commit}")
    rel = published_release(repository, version)
    published_at = instant(rel.get("published_at"), f"release {version}")
    floor = max(published_at, min_created) if min_created is not None else published_at
    want_title = expected_installer_title(version)

    def url_of(obj, rid):
        u = obj.get("html_url") if isinstance(obj, dict) else None
        return u if isinstance(u, str) and u else f"https://github.com/{repository}/actions/runs/{rid}"

    def find_passing(cands, limit_deadline):
        first_refusal = None
        for cand in cands:
            if cand.get("status") == "completed" and cand.get("conclusion") == "success":
                cid = cand["id"]
                curl = url_of(cand, cid)
                jobs = _call_with_wait(lambda cid=cid: run_jobs(repository, cid), wait, limit_deadline, poll)
                try:
                    verify_installer_jobs(repository, cid, curl, version, "success", jobs)
                except Refused as exc:
                    if first_refusal is None:
                        first_refusal = exc
                    continue
                return (cid, curl), None
        return None, first_refusal

    deadline = _monotonic() + max(0, timeout)
    appear_deadline = min(deadline, _monotonic() + max(0, appear_timeout))
    candidates, ignored, last_blind = [], [], None
    while True:
        try:
            candidates, ignored, _ = _list_installer_candidates(
                repository, version, tag_sha, floor, want_title, after_run_id, actor,
            )
            last_blind = None
        except Blind as exc:
            if not wait:
                raise
            last_blind = exc
            if _monotonic() >= appear_deadline:
                raise
            remaining = appear_deadline - _monotonic()
            if remaining > 0:
                _sleep(min(poll, remaining))
            continue
        if candidates:
            break
        if not wait or _monotonic() >= appear_deadline:
            if last_blind is not None:
                raise last_blind
            extra = ""
            if ignored:
                notes = [
                    f"run {r['id']} ({url_of(r, r['id'])}, display_title={r.get('display_title')!r}, "
                    f"{r.get('status') or 'unknown'}/{r.get('conclusion') or '-'})"
                    for r in sorted(ignored, key=lambda x: x["id"], reverse=True)
                ]
                extra = f"; ignored unbound/other-version run(s) on tag: {', '.join(notes)}"
            raise Refused(
                f"no post-publication {INSTALLER_MATRIX_WORKFLOW} run bound to version {version} "
                f"(display_title {want_title!r}) found for {version} "
                f"(commit {tag_sha}) after publication at {rel['published_at']}{extra}"
            )
        remaining = appear_deadline - _monotonic()
        if remaining > 0:
            _sleep(min(poll, remaining))

    passed, first_incomplete = find_passing(candidates, deadline)
    if passed is not None:
        return passed

    cur = _pick_active_candidate(candidates)
    if cur is None:
        newest = candidates[0]
        if first_incomplete is not None and newest.get("conclusion") == "success":
            raise first_incomplete
        run_id = newest["id"]
        run_url = url_of(newest, run_id)
        conclusion = newest.get("conclusion") if isinstance(newest.get("conclusion"), str) else ""
        jobs = _call_with_wait(lambda: run_jobs(repository, run_id), wait, deadline, poll)
        verify_installer_jobs(repository, run_id, run_url, version, conclusion, jobs)
        return run_id, run_url

    if not wait:
        run_id = cur["id"]
        run_url = url_of(cur, run_id)
        status = cur.get("status") if isinstance(cur.get("status"), str) and cur.get("status") else "unknown"
        raise Refused(
            f"post-publication {INSTALLER_MATRIX_WORKFLOW} run {run_id} ({run_url}) "
            f"for {version} is {status} (not completed)"
        )

    seen_cancelled = set()
    run_id = cur["id"]
    run_url = url_of(cur, run_id)
    last_blind = None
    while True:
        while cur.get("status") != "completed":
            status = cur.get("status") if isinstance(cur.get("status"), str) and cur.get("status") else "unknown"
            if _monotonic() >= deadline:
                if last_blind is not None:
                    raise last_blind
                raise Refused(
                    f"post-publication {INSTALLER_MATRIX_WORKFLOW} run {run_id} ({run_url}) "
                    f"for {version} timed out after {timeout}s while {status}"
                )
            remaining = deadline - _monotonic()
            if remaining > 0:
                _sleep(min(poll, remaining))
            try:
                refreshed = api(f"repos/{repository}/actions/runs/{run_id}")
                if not isinstance(refreshed, dict):
                    raise Blind(f"run {run_id} did not read back as a JSON object")
                field(refreshed, "status", str, f"run {run_id}")
                last_blind = None
            except Blind as exc:
                last_blind = exc
                if _monotonic() >= deadline:
                    raise
                continue
            repo_name = (refreshed.get("repository") or {}).get("full_name") if isinstance(refreshed.get("repository"), dict) else None
            if repo_name != repository:
                raise Refused(f"run {run_id} belongs to {repo_name!r}, not {repository}")
            run_url = url_of(refreshed, run_id)
            if refreshed.get("event") != "workflow_dispatch":
                raise Refused(
                    f"post-publication {INSTALLER_MATRIX_WORKFLOW} run {run_id} ({run_url}) "
                    f"has event {refreshed.get('event')!r}, not 'workflow_dispatch'"
                )
            if refreshed.get("head_branch") != version or refreshed.get("head_sha") != tag_sha:
                raise Refused(
                    f"post-publication {INSTALLER_MATRIX_WORKFLOW} run {run_id} ({run_url}) "
                    f"targets {refreshed.get('head_branch')!r}@{refreshed.get('head_sha')!r}, not {version}@{tag_sha}"
                )
            if actor and _run_actor(refreshed) != actor:
                raise Refused(
                    f"post-publication {INSTALLER_MATRIX_WORKFLOW} run {run_id} ({run_url}) "
                    f"was requested by {_run_actor(refreshed)!r}, not {actor!r}"
                )
            if refreshed.get("display_title") != want_title:
                raise Refused(
                    f"post-publication {INSTALLER_MATRIX_WORKFLOW} run {run_id} ({run_url}) "
                    f"reports display_title {refreshed.get('display_title')!r}, not {want_title!r}"
                )
            cur = refreshed

        conclusion = cur.get("conclusion") if isinstance(cur.get("conclusion"), str) else ""
        if conclusion == "cancelled" and _monotonic() < deadline:
            seen_cancelled.add(run_id)
            fresh_cands, _, _ = _call_with_wait(
                lambda: _list_installer_candidates(
                    repository, version, tag_sha, floor, want_title, after_run_id, actor,
                ),
                wait, deadline, poll,
            )
            passed, _ = find_passing(fresh_cands, deadline)
            if passed is not None:
                return passed
            replacement = _pick_active_candidate(fresh_cands, exclude_ids=seen_cancelled)
            if replacement is not None:
                cur = replacement
                run_id = cur["id"]
                run_url = url_of(cur, run_id)
                last_blind = None
                continue

        jobs = _call_with_wait(lambda: run_jobs(repository, run_id), wait, deadline, poll)
        verify_installer_jobs(repository, run_id, run_url, version, conclusion, jobs)
        return run_id, run_url


def releases(repository):
    """Every release of the repository, every page, as (tag, draft, prerelease). A release that does not read as such
    could not be read: a guard that skipped it could miss the release it exists to see."""
    found, page = [], 1
    while True:
        batch = api(f"repos/{repository}/releases?per_page={PAGE}&page={page}")
        if not isinstance(batch, list):
            raise Blind("the release list is not a JSON array")
        for r in batch:
            if not isinstance(r, dict) or not isinstance(r.get("tag_name"), str) \
                    or not isinstance(r.get("draft"), bool) or not isinstance(r.get("prerelease"), bool):
                raise Blind("a release in the list did not read")
            found.append((r["tag_name"], r["draft"], r["prerelease"]))
        if len(batch) < PAGE:
            return found
        page += 1


def latest_published(repository):
    """The highest version among the published releases (drafts and prereleases left out), or None."""
    best = None
    for tag, draft, prerelease in releases(repository):
        if not draft and not prerelease and TAG.fullmatch(tag):
            best = max(best or tag, tag, key=version_key)
    return best


def latest(repository, version):
    """Only the latest published release moves a channel or a «latest» surface: they never move down."""
    version_key(version)
    best = latest_published(repository)
    if best != version:
        raise Refused(f"the latest published release is {best or 'none'}, not {version}: the channels and the «latest» "
                      "surfaces carry only the latest published release and never move down")


def newer(repository, version):
    """Phase 2 publishes only a version above the latest published release: GitHub's latest release never moves down."""
    key = version_key(version)
    best = latest_published(repository)
    if best is not None and version_key(best) >= key:
        raise Refused(f"the latest published release is {best}; {version} is not newer: a release is published only "
                      "above it, and the «latest» surfaces never move down")


def _train_qualified(repository, version, since):
    """Return the id of a successful release-train run created at or after `since` that carries
    `release-train-draft-<version>`, or None when no such run exists. Raises Blind if unreadable."""
    artifact = f"release-train-draft-{version}"
    for run in runs(repository, TRAIN_WORKFLOW):
        if not isinstance(run, dict):
            raise Blind(f"a run of {TRAIN_WORKFLOW} is not a JSON object")
        if run.get("status") != "completed" or run.get("conclusion") != "success":
            continue
        if not isinstance(run.get("id"), int) or isinstance(run.get("id"), bool):
            raise Blind("a release-train run has no id")
        # The run's creation, not its last attempt: a re-run of only its failed jobs installs the assets its first
        # attempt fetched, which must already be the last build.
        if instant(run.get("created_at"), f"run {run['id']}") < since:
            continue
        listing = api(f"repos/{repository}/actions/runs/{run['id']}/artifacts?per_page={PAGE}&name={artifact}")
        found = listing.get("artifacts") if isinstance(listing, dict) else None
        if not isinstance(found, list):
            raise Blind(f"the artifacts of run {run['id']} did not read")
        if any(isinstance(a, dict) and a.get("name") == artifact for a in found):
            return run["id"]
    return None


def qualified(repository, version, commit=""):
    """One rule, two proofs: this version's installer was proven on every supported system after its last
    successful phase-1 build on the tag's commit — either by a successful release-train run carrying
    `release-train-draft-<version>` (Proof 1), or by phase 2's post-publication `installer-matrix.yml`
    verdict on the published bytes (Proof 2).

    Answers `(proof_kind, run_id, detail)`. Refuses when neither proof holds; raises Blind if any record
    could not be read.
    """
    version_key(version)
    tag_sha = tag_commit(repository, version)
    if commit:
        if not SHA.fullmatch(commit):
            raise Refused(f"{commit!r} is not a 40-hex commit SHA")
        if commit != tag_sha:
            raise Refused(f"the tag {version} names {tag_sha}, not {commit}")
    release_runs = runs(repository, "release.yml")
    if any(not isinstance(r, dict) for r in release_runs):
        raise Blind("a release run is not a JSON object")
    builds = [r for r in release_runs if r.get("head_branch") == version
              and r.get("event") == "push" and r.get("status") == "completed" and r.get("conclusion") == "success"]
    if any(not isinstance(r.get("id"), int) or isinstance(r.get("id"), bool) for r in builds):
        raise Blind("a release run has no id")
    if not builds:
        raise Refused(f"no tag-push run of release.yml built {version} with success")
    # A re-run of phase 1 keeps its run id and replaces the draft: the last of them to end is the last build.
    last_build = max(builds, key=lambda r: (instant(r.get("updated_at"), f"run {r['id']}"), r["id"]))
    since = instant(last_build.get("updated_at"), f"run {last_build['id']}")
    build = last_build["id"]
    build_sha = last_build.get("head_sha")
    if not isinstance(build_sha, str) or not SHA.fullmatch(build_sha):
        raise Blind(f"run {build} has no valid head_sha")
    if build_sha != tag_sha:
        raise Refused(f"the last phase-1 build of {version} (run {build}) built {build_sha}, not the tag's commit {tag_sha}")
    train_id = _train_qualified(repository, version, since)
    if train_id is not None:
        return ("release-train", train_id, "")
    try:
        matrix_id, matrix_url = published_installer(repository, version, commit=tag_sha, min_created=since)
    except Refused as pub_exc:
        raise Refused(
            f"{version} was not proven on every supported system after its last build (run {build}): "
            f"no release-train run qualified it with success since, and {pub_exc}; "
            "the «latest» surfaces move only after either proof passes"
        ) from None
    return ("installer-matrix", matrix_id, matrix_url)


def unpublished(repository, version):
    """Phase 1 builds and uploads only while the release of its tag is a draft or absent."""
    version_key(version)
    if any(tag == version and not draft for tag, draft, _prerelease in releases(repository)):
        raise Refused(f"the release {version} is published: its assets and images are never rebuilt or replaced")


def publication(repository, version, commit):
    """yes: request phase 2 for this version now; already: a phase 2 of it runs or succeeded;
    published: it is already the latest published release (request nothing). Refuses otherwise."""
    key = version_key(version)
    all_releases = releases(repository)
    best = None
    published_match = False
    for tag, draft, prerelease in all_releases:
        if tag == version and not draft and prerelease:
            raise Refused(f"the release {version} is a published prerelease: the train does not publish or repair prereleases")
        if not draft and not prerelease and TAG.fullmatch(tag):
            best = max(best or tag, tag, key=version_key)
            if tag == version:
                published_match = True
    if best is not None and version_key(best) > key:
        raise Refused(f"the latest published release is {best}; {version} is not newer: a release is published only "
                      "above it, and the «latest» surfaces never move down")
    if best == version and published_match:
        if tag_commit(repository, version) != commit:
            raise Refused(f"the tag {version} no longer names {commit}")
        return "published", None
    already = None
    for run in runs(repository, "release.yml"):
        status, branch, event = run.get("status"), run.get("head_branch"), run.get("event")
        if status in ACTIVE and branch != version:
            raise Refused(f"another release is in flight: run {run.get('id')} ({event}, {branch}, {status}); the train "
                          f"does not interleave releases; dispatch «train qualify {version}» when it has ended")
        if branch == version and event == "workflow_dispatch" and (status in ACTIVE or run.get("conclusion") == "success"):
            if run.get("head_sha") != commit:
                raise Refused(f"run {run.get('id')} publishes {version} from {run.get('head_sha')}, not {commit}")
            already = run.get("id")
    return ("already", already) if already else ("yes", None)


def packages(repository, version):
    """yes: the packages of this published version still need publishing; already: a run of it runs or succeeded.
    Only the latest published release is published to the channels: they never move down."""
    version_key(version)
    published_release(repository, version)
    latest(repository, version)
    for run in runs(repository, "publish-packages.yml"):
        if run.get("head_branch") == version and (run.get("status") in ACTIVE or run.get("conclusion") == "success"):
            return "already", run.get("id")
    return "yes", None


def instant(value, where):
    try:
        moment = datetime.datetime.fromisoformat(value.replace("Z", "+00:00")) if isinstance(value, str) else None
    except ValueError:
        moment = None
    if moment is None or moment.tzinfo is None:
        raise Blind(f"{where} has no readable time ({value!r})")
    return moment


def verified_packages(repository, version, commit):
    """The latest publish-packages run of this version that completed with success on the tag's commit: its clean
    apt, rpm and APK clients verified the promoted channels. Refuses when there is none."""
    done = [r for r in runs(repository, "publish-packages.yml")
            if isinstance(r, dict) and r.get("head_branch") == version and r.get("event") == "workflow_dispatch"
            and r.get("status") == "completed" and r.get("conclusion") == "success"]
    if any(not isinstance(r.get("id"), int) or isinstance(r.get("id"), bool) for r in done):
        raise Blind("a publish-packages run has no id")
    if not done:
        raise Refused(f"the packages of {version} are not verified: no publish-packages run of it completed with success")
    latest = max(done, key=lambda r: r["id"])
    if latest.get("head_sha") != commit:
        raise Refused(f"run {latest['id']} published the packages of {version} from {latest.get('head_sha')}, not {commit}")
    return latest


def docs(repository, version, commit):
    """yes: deploy the documentation now, the version's channels being verified; already: a deploy of main started
    after they were verified runs or succeeded. Refuses before the channels are verified."""
    version_key(version)
    published_release(repository, version)
    verified = verified_packages(repository, version, commit)
    since = instant(verified.get("updated_at"), f"run {verified['id']}")
    for run in runs(repository, "docs-site-deploy.yml"):
        if not isinstance(run, dict) or run.get("head_branch") != "main" \
                or not (run.get("status") in ACTIVE or run.get("conclusion") == "success"):
            continue
        if instant(run.get("created_at"), f"run {run.get('id')}") >= since:
            return "already", run.get("id")
    return "yes", None


def linux_amd64_packages(version):
    """The native packages of linux amd64 a release carries, under their published names, the offline document
    converter packages recommended by deb/rpm installs, and the SELinux policy package the rpm requires on a host
    with the targeted policy."""
    return [*(f"olivares_{version}_linux_amd64.{ext}" for ext in ("deb", "rpm", "apk")),
            *(f"olivares-documents_{version}_linux_amd64.{ext}" for ext in ("deb", "rpm")),
            f"olivares-selinux_{version}_linux_noarch.rpm"]


def draft_assets(repository, version, commit, dest, names, signing="keyless", packages=False):
    """Fetch the named assets of a newer draft or the latest published release of `version` by exact asset id;
    check sizes and checksums.

    A keyless release carries checksums.txt.pem beside its signature; a key-signed one (signing="key") has none. With
    packages, the linux amd64 native packages checksums.txt lists are fetched and checked too."""
    version_key(version)
    if signing not in ("keyless", "key"):
        raise Refused(f"signing is {signing!r}; only keyless and key exist")
    if tag_commit(repository, version) != commit:
        raise Refused(f"the tag {version} no longer names {commit}")
    all_releases, page = [], 1
    while True:
        batch = api(f"repos/{repository}/releases?per_page={PAGE}&page={page}")
        if not isinstance(batch, list):
            raise Blind("the release list is not a JSON array")
        for r in batch:
            if not isinstance(r, dict) or not isinstance(r.get("tag_name"), str) \
                    or not isinstance(r.get("draft"), bool) or not isinstance(r.get("prerelease"), bool):
                raise Blind("a release in the list did not read")
            all_releases.append(r)
        if len(batch) < PAGE:
            break
        page += 1
    best = None
    for r in all_releases:
        if not r["draft"] and not r["prerelease"] and TAG.fullmatch(r["tag_name"]):
            best = max(best or r["tag_name"], r["tag_name"], key=version_key)
    matches = [r for r in all_releases if r["tag_name"] == version]
    if len(matches) != 1:
        raise Refused(f"{len(matches)} releases carry the tag {version}; the train qualifies exactly one draft or the latest published release")
    rel = matches[0]
    if rel["prerelease"]:
        raise Refused(f"the release {version} is a prerelease: the train qualifies only a newer draft or the latest published release")
    if rel["draft"]:
        if best is not None and version_key(version) <= version_key(best):
            raise Refused(f"the latest published release is {best}; the draft {version} is not newer and cannot be qualified")
    else:
        if not isinstance(rel.get("published_at"), str):
            raise Refused(f"the release {version} has no valid published_at timestamp")
        if best != version:
            raise Refused(f"the release {version} is not the latest published release ({best or 'none'}): only a newer draft or the latest published release may be qualified")
    assets = {a.get("name"): a for a in rel.get("assets") or [] if isinstance(a, dict)}
    dest = Path(dest)
    dest.mkdir(mode=0o700, parents=True, exist_ok=True)

    def fetch(name):
        asset = assets.get(name)
        if not asset or not isinstance(asset.get("id"), int) or not isinstance(asset.get("size"), int):
            raise Refused(f"the draft {version} has no asset {name}")
        data = api(f"repos/{repository}/releases/assets/{asset['id']}", binary=True)
        if len(data) != asset["size"]:
            raise Blind(f"{name}: {len(data)} bytes downloaded, the release declares {asset['size']}")
        (dest / name).write_bytes(data)

    sidecars = ["checksums.txt", "checksums.txt.sig"] + (["checksums.txt.pem"] if signing == "keyless" else [])
    for name in [*sidecars, *names]:
        fetch(name)
    sums = {}
    for line in (dest / "checksums.txt").read_text(encoding="utf-8").splitlines():
        parts = line.split()
        if len(parts) == 2 and re.fullmatch(r"[0-9a-f]{64}", parts[0]):
            sums[parts[1].lstrip("*")] = parts[0]
    extra = linux_amd64_packages(version) if packages else []
    for name in extra:
        if name not in sums:
            raise Refused(f"checksums.txt of {version} does not list {name}")
        fetch(name)
    for name in [*names, *extra]:
        have = hashlib.sha256((dest / name).read_bytes()).hexdigest()
        if sums.get(name) != have:
            raise Refused(f"{name}: sha256 {have} is not the digest checksums.txt lists ({sums.get(name)})")
    return sorted([*sidecars, *names, *extra])


RELEASE_TAG_PATTERN = "[0-9]*.[0-9]*.[0-9]*"


def tag_ruleset_holds(repository):
    """The active tag rulesets of this repository that cover every release tag refuse this token, together, their
    creation, update and deletion (GitHub shows bypass actors only to those who can edit a ruleset; what this token can
    read is that it cannot bypass). A bypass applies to every rule of its ruleset, so the release App is the bypass
    actor of a ruleset that holds creation only, and update and deletion sit in one that nobody bypasses; then the App
    is the only creator of release tags and nobody moves or deletes one. Answers the names of those rulesets."""
    listing = api(f"repos/{repository}/rulesets?targets=tag&includes_parents=true&per_page={PAGE}")
    if not isinstance(listing, list):
        raise Blind("the tag rulesets are not a JSON array")
    held, names = set(), []
    for item in listing:
        if not isinstance(item, dict) or not isinstance(item.get("id"), int):
            raise Blind("a tag ruleset has no id")
        rs = api(f"repos/{repository}/rulesets/{item['id']}")
        if not isinstance(rs, dict):
            raise Blind(f"the ruleset {item['id']} did not read back")
        ref_names = ((rs.get("conditions") or {}).get("ref_name") or {})
        include, exclude = ref_names.get("include") or [], ref_names.get("exclude") or []
        rules = {r.get("type") for r in rs.get("rules") or [] if isinstance(r, dict)} & {"creation", "update", "deletion"}
        if rs.get("target") == "tag" and rs.get("enforcement") == "active" and rules \
                and ("~ALL" in include or f"refs/tags/{RELEASE_TAG_PATTERN}" in include) and not exclude \
                and rs.get("current_user_can_bypass") == "never":
            held |= rules
            names.append(rs.get("name") or str(item["id"]))
    return ", ".join(names) if held == {"creation", "update", "deletion"} else None


def packages_environment(repository, environment, policies):
    """The release train's shape of packages-publish: no required reviewer, release tags only, while the tag ruleset
    holds. Any other shape that is not the reviewed one is a refusal."""
    if not isinstance(environment, dict) or not isinstance(policies, dict):
        raise Blind("the environment or its deployment policies are not JSON objects")
    dbp = environment.get("deployment_branch_policy") or {}
    rules = [r for r in environment.get("protection_rules") or [] if isinstance(r, dict)]
    if environment.get("name") != "packages-publish" or dbp.get("protected_branches") is not False \
            or dbp.get("custom_branch_policies") is not True:
        raise Refused("packages-publish is neither the reviewed shape nor the train's: it must select custom deployment policies")
    if any(r.get("type") == "required_reviewers" for r in rules):
        raise Refused("packages-publish has required reviewers but not exactly the reviewed one, on main")
    only = policies.get("branch_policies")
    if policies.get("total_count") != 1 or not isinstance(only, list) or len(only) != 1 \
            or only[0].get("name") != RELEASE_TAG_PATTERN or only[0].get("type") != "tag":
        raise Refused(f"packages-publish without a reviewer must admit exactly the release tags {RELEASE_TAG_PATTERN}, nothing else")
    held = tag_ruleset_holds(repository)
    if not held:
        raise Refused("packages-publish has no reviewer, but no active tag ruleset refuses this token the creation, update "
                      "and deletion of release tags: restore the reviewer, or create the ruleset first")
    return held


GUARDS = {
    "latest": (latest, "is the latest published release"),
    "newer": (newer, "is above the latest published release: phase 2 may publish it"),
    "unpublished": (unpublished, "is not published: phase 1 may build it"),
}


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    sub = p.add_subparsers(dest="cmd", required=True)
    s = sub.add_parser("stage")
    s.add_argument("--repository", required=True)
    s.add_argument("--event", required=True)
    s.add_argument("--run-id", default="")
    s.add_argument("--stage", default="")
    s.add_argument("--version", default="")
    s.add_argument("--confirm", default="")
    pub = sub.add_parser("publication")
    pub.add_argument("--repository", required=True)
    pub.add_argument("--version", required=True)
    pub.add_argument("--commit", required=True)
    pk = sub.add_parser("packages")
    pk.add_argument("--repository", required=True)
    pk.add_argument("--version", required=True)
    dc = sub.add_parser("docs")
    dc.add_argument("--repository", required=True)
    dc.add_argument("--version", required=True)
    dc.add_argument("--commit", required=True)
    d = sub.add_parser("draft-assets")
    d.add_argument("--repository", required=True)
    d.add_argument("--version", required=True)
    d.add_argument("--commit", required=True)
    d.add_argument("--dir", required=True)
    d.add_argument("--signing", choices=("keyless", "key"), default="keyless")
    d.add_argument("--packages", action="store_true")
    d.add_argument("names", nargs="+")
    for guard in ("latest", "qualified", "newer", "unpublished"):
        g = sub.add_parser(guard)
        g.add_argument("--repository", required=True)
        g.add_argument("--version", required=True)
        if guard == "qualified":
            g.add_argument("--commit", default="")
    e = sub.add_parser("packages-environment")
    e.add_argument("--repository", required=True)
    e.add_argument("--environment-json", required=True)
    e.add_argument("--policies-json", required=True)
    pi = sub.add_parser("published-installer")
    pi.add_argument("--repository", required=True)
    pi.add_argument("--version", required=True)
    pi.add_argument("--commit", default="")
    pi.add_argument("--after-run-id", type=int, default=0)
    pi.add_argument("--wait", action="store_true")
    pi.add_argument("--timeout", type=int, default=5700)
    pi.add_argument("--poll", type=int, default=15)
    pi.add_argument("--appear-timeout", type=int, default=180)
    pp = sub.add_parser("published-installer-plan")
    pp.add_argument("--repository", required=True)
    pp.add_argument("--version", required=True)
    pp.add_argument("--commit", default="")
    pp.add_argument("--wait", action="store_true")
    pp.add_argument("--timeout", type=int, default=180)
    pp.add_argument("--poll", type=int, default=15)
    a = p.parse_args(argv)
    try:
        if a.cmd == "stage":
            if a.event == "workflow_run":
                stage, version, commit = decide_run(a.repository, a.run_id)
            elif a.event == "workflow_dispatch":
                stage, version, commit = decide_dispatch(a.repository, a.stage, a.version, a.confirm)
            else:
                raise Refused(f"the event {a.event!r} starts no stage")
            print(f"stage={stage}\nversion={version}\ncommit={commit}")
            print(f"release-train: {stage} {version} at {commit}", file=sys.stderr)
        elif a.cmd == "publication":
            answer, run = publication(a.repository, a.version, a.commit)
            print(f"request={answer}")
            note = "already published; nothing requested" if answer == "published" else (f"already run {run}" if run else "request it now")
            print(f"release-train: phase 2 of {a.version}: {note}", file=sys.stderr)
        elif a.cmd == "packages":
            answer, run = packages(a.repository, a.version)
            print(f"request={answer}")
            print(f"release-train: packages of {a.version}: " + (f"already run {run}" if run else "publish them now"),
                  file=sys.stderr)
        elif a.cmd == "qualified":
            kind, run_id, detail = qualified(a.repository, a.version, a.commit)
            print(f"qualified={a.version}")
            proof = f"{kind} run {run_id}" + (f" ({detail})" if detail else "")
            print(f"release-train: {a.version} was installed on every supported system after its last build ({proof})",
                  file=sys.stderr)
        elif a.cmd in GUARDS:
            check, said = GUARDS[a.cmd]
            answer = check(a.repository, a.version)
            print(f"{a.cmd}={a.version}")
            print(f"release-train: {a.version} " + said.format(run=answer), file=sys.stderr)
        elif a.cmd == "docs":
            answer, run = docs(a.repository, a.version, a.commit)
            print(f"request={answer}")
            print(f"release-train: documentation after the packages of {a.version}: "
                  + (f"already run {run}" if run else "deploy it now"), file=sys.stderr)
        elif a.cmd == "packages-environment":
            try:
                environment, policies = json.loads(a.environment_json), json.loads(a.policies_json)
            except ValueError:
                raise Blind("the environment or its deployment policies are not JSON") from None
            held = packages_environment(a.repository, environment, policies)
            print(f"packages-publish: no reviewer, release tags only; tag ruleset «{held}» refuses this token release tags")
        elif a.cmd == "published-installer-plan":
            action, run_id, after_id = published_installer_plan(
                a.repository, a.version, a.commit, a.wait, a.timeout, a.poll,
            )
            lines = [f"action={action}"]
            if run_id is not None:
                lines.append(f"run_id={run_id}")
            lines.append(f"after_id={after_id}")
            print("\n".join(lines))
            note = f"already passed (run {run_id})" if action == "passed" else (
                f"adopting active run {run_id}" if action == "adopt" else f"dispatch new run after {after_id}"
            )
            print(f"release-train: post-publication {INSTALLER_MATRIX_WORKFLOW} plan for {a.version}: {note}",
                  file=sys.stderr)
        elif a.cmd == "published-installer":
            run_id, run_url = published_installer(
                a.repository, a.version, a.commit, a.after_run_id,
                a.wait, a.timeout, a.poll, a.appear_timeout,
            )
            print(f"published_installer={a.version}\nrun_id={run_id}\nrun_url={run_url}")
            print(f"release-train: post-publication {INSTALLER_MATRIX_WORKFLOW} run {run_id} ({run_url}) passed for {a.version}",
                  file=sys.stderr)
        else:
            for name in draft_assets(a.repository, a.version, a.commit, a.dir, a.names, a.signing, a.packages):
                print(name)
    except Refused as exc:
        if a.cmd == "stage":
            print("stage=none")
        print(f"release-train: {exc}", file=sys.stderr)
        return 0 if a.cmd == "stage" and a.event == "workflow_run" else 1
    except Blind as exc:
        print(f"release-train: COULD NOT LOOK — {exc}", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
