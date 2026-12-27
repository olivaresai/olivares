#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The release train's decisions (scripts/release-train.py), against a fake GitHub that answers by path.

- Stage: which finished run starts which stage. Only a successful tag-push run of release.yml whose tag names the
  commit it built starts the qualification; only a successful phase 2 of a now-published release starts the
  packages; only a successful publish-packages run of a published release starts the verification. Everything else
  is `none`, and a person's dispatch needs its exact confirmation.
- Publication: phase 2 is requested once per version, never while another release's run is in flight, never for
  a version that is not newer than the latest published one.
- DraftAssets: the draft's assets by exact asset id, sizes and checksums held.
- PackagesEnvironment: packages-publish without its reviewer is accepted only with release tags alone and an active
  tag ruleset this token cannot bypass (the ruleset first, then the reviewer goes).
- Guards and Qualified: `latest`, `unpublished`, `qualified` and `newer`, the steps the publishing jobs run before
  they write: channels and «latest» surfaces never move down, move only after the train installed the draft on every
  supported system after its last build, and a published release is never rebuilt or replaced.
- Command: exit codes (0 answer, 1 refusal, 2 could not look) and the output the workflow reads.
"""
import contextlib
import copy
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import re
import tempfile
import unittest
import urllib.parse

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("release_train", HERE / "release-train.py")
T = importlib.util.module_from_spec(spec)
spec.loader.exec_module(T)

REPO = "olivaresai/olivares"
C, D, E = "c" * 40, "d" * 40, "e" * 40
TAGOBJ = "f" * 40


class Fake:
    """GitHub by path: a value, or a callable returning one; an unknown path could not be read."""

    def __init__(self, answers):
        self.answers = dict(answers)
        self.asked = []

    def __call__(self, path, binary=False):
        self.asked.append(path)
        if path not in self.answers:
            raise T.Blind(f"no answer for {path}")
        value = self.answers[path]
        return value() if callable(value) else value


def on_main(commit=C, status="ahead"):
    return {f"repos/{REPO}/compare/{commit}...main": {"status": status} if status else {"message": "Not Found"}}


def tag(version, commit=C, annotated=True, main="ahead"):
    if not annotated:
        return {f"repos/{REPO}/git/ref/tags/{version}": {"ref": f"refs/tags/{version}", "object": {"type": "commit", "sha": commit}},
                **on_main(commit, main)}
    return {f"repos/{REPO}/git/ref/tags/{version}": {"ref": f"refs/tags/{version}", "object": {"type": "tag", "sha": TAGOBJ}},
            f"repos/{REPO}/git/tags/{TAGOBJ}": {"object": {"type": "commit", "sha": commit}}, **on_main(commit, main)}


def run(run_id, path=".github/workflows/release.yml", event="push", branch="1.0.1", sha=C, status="completed",
        conclusion="success", repository=REPO):
    return {f"repos/{REPO}/actions/runs/{run_id}": {"path": path, "event": event, "head_branch": branch, "head_sha": sha,
                                                    "status": status, "conclusion": conclusion,
                                                    "repository": {"full_name": repository}}}


def published(version, draft=False, prerelease=False):
    return {f"repos/{REPO}/releases/tags/{version}": {"tag_name": version, "draft": draft, "prerelease": prerelease,
                                                       "published_at": None if draft else "2026-12-06T10:00:00Z"}}


def runs_page(workflow, items):
    return {f"repos/{REPO}/actions/workflows/{workflow}/runs?per_page=100&page=1": {"total_count": len(items), "workflow_runs": items}}


def installer_runs_path(version="1.0.1", sha=C, repo=REPO, actor="github-actions[bot]", page=1):
    q = f"&head_sha={sha}&branch={version}&event=workflow_dispatch"
    if actor:
        q += f"&actor={urllib.parse.quote(actor, safe='')}"
    return f"repos/{repo}/actions/workflows/installer-matrix.yml/runs?per_page=100&page={page}{q}"


def installer_runs_page(items, version="1.0.1", sha=C, repo=REPO, actor="github-actions[bot]", total=None):
    return {
        installer_runs_path(version=version, sha=sha, repo=repo, actor=actor): {
            "total_count": len(items) if total is None else total,
            "workflow_runs": list(items),
        }
    }


def releases_page(items):
    return {f"repos/{REPO}/releases?per_page=100&page=1": items}


class Base(unittest.TestCase):
    def use(self, *parts):
        answers = {}
        for part in parts:
            answers.update(part)
        self.fake = Fake(answers)
        self._saved, T.api = T.api, self.fake
        self.addCleanup(lambda: setattr(T, "api", self._saved))


class Stage(Base):
    def test_a_green_tag_push_of_release_starts_the_qualification(self):
        for annotated in (True, False):
            with self.subTest(annotated=annotated):
                self.use(run(7), tag("1.0.1", annotated=annotated))
                self.assertEqual(T.decide_run(REPO, "7"), ("qualify", "1.0.1", C))

    def test_a_red_or_unfinished_run_starts_nothing(self):
        for status, conclusion in (("completed", "failure"), ("completed", "cancelled"), ("in_progress", None),
                                   ("completed", "skipped")):
            with self.subTest(status=status, conclusion=conclusion):
                self.use(run(7, status=status, conclusion=conclusion), tag("1.0.1"))
                with self.assertRaises(T.Refused):
                    T.decide_run(REPO, "7")

    def test_a_run_on_a_branch_or_another_tag_shape_starts_nothing(self):
        for branch in ("main", "v1.0.1", "1.0.1-rc.1", "0.10.0", "25.0.0"):
            with self.subTest(branch=branch):
                self.use(run(7, branch=branch))
                with self.assertRaises(T.Refused):
                    T.decide_run(REPO, "7")

    def test_a_tag_moved_off_the_built_commit_starts_nothing(self):
        self.use(run(7, sha=C), tag("1.0.1", commit=D))
        with self.assertRaisesRegex(T.Refused, "names"):
            T.decide_run(REPO, "7")

    def test_a_commit_that_is_not_on_main_starts_nothing(self):
        # The train used to hold the release commit to the tag only, not to main.
        for status in ("behind", "diverged"):
            with self.subTest(status=status):
                self.use(run(7), tag("1.0.1", main=status))
                with self.assertRaisesRegex(T.Refused, "not on main"):
                    T.decide_run(REPO, "7")
                with self.assertRaisesRegex(T.Refused, "not on main"):
                    T.decide_dispatch(REPO, "qualify", "1.0.1", "train qualify 1.0.1")
        self.use(run(7), tag("1.0.1", main="identical"))
        self.assertEqual(T.decide_run(REPO, "7"), ("qualify", "1.0.1", C))
        self.use(run(7), tag("1.0.1", main=None))
        with self.assertRaises(T.Blind):
            T.decide_run(REPO, "7")

    def test_another_repositorys_run_starts_nothing(self):
        self.use(run(7, repository="someone/fork"), tag("1.0.1"))
        with self.assertRaises(T.Refused):
            T.decide_run(REPO, "7")

    def test_a_green_phase_2_of_a_published_release_starts_the_packages(self):
        self.use(run(8, event="workflow_dispatch"), tag("1.0.1"), published("1.0.1"))
        self.assertEqual(T.decide_run(REPO, "8"), ("packages", "1.0.1", C))

    def test_a_phase_2_that_left_a_draft_starts_nothing(self):
        for draft, pre in ((True, False), (False, True)):
            with self.subTest(draft=draft, prerelease=pre):
                self.use(run(8, event="workflow_dispatch"), tag("1.0.1"), published("1.0.1", draft=draft, prerelease=pre))
                with self.assertRaises(T.Refused):
                    T.decide_run(REPO, "8")

    def test_green_packages_of_a_published_release_start_the_verification(self):
        self.use(run(9, path=".github/workflows/publish-packages.yml", event="workflow_dispatch"), tag("1.0.1"),
                 published("1.0.1"))
        self.assertEqual(T.decide_run(REPO, "9"), ("verify", "1.0.1", C))

    def test_other_workflows_and_events_start_nothing(self):
        for path, event in ((".github/workflows/installer-matrix.yml", "push"),
                            (".github/workflows/publish-packages.yml", "push"),
                            (".github/workflows/release.yml", "schedule"),
                            (".github/workflows/release.yml", "workflow_run")):
            with self.subTest(path=path, event=event):
                self.use(run(10, path=path, event=event), tag("1.0.1"), published("1.0.1"))
                with self.assertRaises(T.Refused):
                    T.decide_run(REPO, "10")

    def test_a_run_id_that_is_not_one(self):
        self.use()
        for bad in ("", "0", "7; rm", "-1"):
            with self.assertRaises(T.Refused):
                T.decide_run(REPO, bad)

    def test_unreadable_github_is_not_an_answer(self):
        self.use(run(7))
        with self.assertRaises(T.Blind):
            T.decide_run(REPO, "7")

    def test_a_dispatch_needs_its_exact_confirmation(self):
        self.use(tag("1.0.1"), published("1.0.1"), releases_page([rel("1.0.1")]))
        self.assertEqual(T.decide_dispatch(REPO, "qualify", "1.0.1", "train qualify 1.0.1"), ("qualify", "1.0.1", C))
        self.assertEqual(T.decide_dispatch(REPO, "packages", "1.0.1", "train packages 1.0.1"), ("packages", "1.0.1", C))
        for stage, version, confirm in (("qualify", "1.0.1", "train qualify 1.0.2"), ("qualify", "1.0.1", ""),
                                        ("publish", "1.0.1", "train publish 1.0.1"), ("verify", "v1.0.1", "train verify v1.0.1")):
            with self.subTest(stage=stage, confirm=confirm):
                with self.assertRaises(T.Refused):
                    T.decide_dispatch(REPO, stage, version, confirm)

    def test_qualify_dispatch_allows_latest_or_newer_and_refuses_older(self):
        self.use(tag("1.0.1"), releases_page([rel("1.0.1"), rel("1.0.0")]))
        self.assertEqual(T.decide_dispatch(REPO, "qualify", "1.0.1", "train qualify 1.0.1"), ("qualify", "1.0.1", C))
        self.use(tag("1.0.2"), releases_page([rel("1.0.1"), rel("1.0.0")]))
        self.assertEqual(T.decide_dispatch(REPO, "qualify", "1.0.2", "train qualify 1.0.2"), ("qualify", "1.0.2", C))
        self.use(tag("1.0.0"), releases_page([rel("1.0.1"), rel("1.0.0")]))
        with self.assertRaisesRegex(T.Refused, "older"):
            T.decide_dispatch(REPO, "qualify", "1.0.0", "train qualify 1.0.0")

    def test_packages_or_verify_by_dispatch_need_a_published_release(self):
        self.use(tag("1.0.1"), published("1.0.1", draft=True))
        for stage in ("packages", "verify"):
            with self.assertRaises(T.Refused):
                T.decide_dispatch(REPO, stage, "1.0.1", f"train {stage} 1.0.1")

    def test_verify_by_dispatch_needs_the_verified_channels(self):
        """The verification stage, which deploys the documentation, never starts by hand before
        publish-packages verified the version's channels on the tag's commit."""
        for name, items in (("none", []), ("failed", [rel_run(6, "1.0.1", "workflow_dispatch", conclusion="failure")]),
                            ("running", [rel_run(6, "1.0.1", "workflow_dispatch", "in_progress", None)]),
                            ("another version", [rel_run(6, "1.0.0", "workflow_dispatch")]),
                            ("another commit", [rel_run(6, "1.0.1", "workflow_dispatch", sha=D)])):
            with self.subTest(name):
                self.use(tag("1.0.1"), published("1.0.1"), runs_page("publish-packages.yml", items))
                with self.assertRaises(T.Refused):
                    T.decide_dispatch(REPO, "verify", "1.0.1", "train verify 1.0.1")
        self.use(tag("1.0.1"), published("1.0.1"), runs_page("publish-packages.yml", [rel_run(6, "1.0.1", "workflow_dispatch")]))
        self.assertEqual(T.decide_dispatch(REPO, "verify", "1.0.1", "train verify 1.0.1"), ("verify", "1.0.1", C))


def rel_run(run_id, branch, event, status="completed", conclusion="success", sha=C, **extra):
    return {"id": run_id, "head_branch": branch, "event": event, "status": status, "conclusion": conclusion, "head_sha": sha,
            **extra}


def rel(tag_name, draft=False, prerelease=False, **extra):
    return {"tag_name": tag_name, "draft": draft, "prerelease": prerelease, **extra}


class Publication(Base):
    def test_requested_when_nothing_is_in_flight(self):
        self.use(releases_page([rel("1.0.0"), rel("0.9.0")]),
                 runs_page("release.yml", [rel_run(1, "1.0.1", "push"), rel_run(2, "1.0.0", "workflow_dispatch")]))
        self.assertEqual(T.publication(REPO, "1.0.1", C), ("yes", None))

    def test_a_first_release_has_no_latest(self):
        self.use(releases_page([]), runs_page("release.yml", [rel_run(1, "1.0.0", "push")]))
        self.assertEqual(T.publication(REPO, "1.0.0", C), ("yes", None))

    def test_never_twice_for_one_version(self):
        for status, conclusion in (("waiting", None), ("in_progress", None), ("completed", "success")):
            with self.subTest(status=status):
                self.use(releases_page([rel("1.0.0")]),
                         runs_page("release.yml", [rel_run(3, "1.0.1", "workflow_dispatch", status, conclusion)]))
                self.assertEqual(T.publication(REPO, "1.0.1", C), ("already", 3))

    def test_a_failed_phase_2_may_be_requested_again(self):
        self.use(releases_page([rel("1.0.0")]),
                 runs_page("release.yml", [rel_run(3, "1.0.1", "workflow_dispatch", "completed", "failure")]))
        self.assertEqual(T.publication(REPO, "1.0.1", C), ("yes", None))

    def test_never_while_another_release_is_in_flight(self):
        for status in ("queued", "in_progress", "waiting", "pending", "requested"):
            with self.subTest(status=status):
                self.use(releases_page([rel("1.0.0")]),
                         runs_page("release.yml", [rel_run(4, "1.0.2", "push", status, None)]))
                with self.assertRaisesRegex(T.Refused, "interleave"):
                    T.publication(REPO, "1.0.1", C)

    def test_never_for_a_version_that_is_not_newer(self):
        for latest in ("1.0.2", "1.1.0", "2.0.0"):
            with self.subTest(latest=latest):
                self.use(releases_page([rel(latest), rel("1.0.0")]), runs_page("release.yml", []))
                with self.assertRaisesRegex(T.Refused, "not newer"):
                    T.publication(REPO, "1.0.1", C)

    def test_latest_published_release_answers_published_and_requests_nothing(self):
        # Repair by the route: `train qualify <latest>` finishes without requesting phase 2 again.
        self.use(tag("1.0.1"), releases_page([rel("1.0.1"), rel("1.0.0")]), runs_page("release.yml", []))
        self.assertEqual(T.publication(REPO, "1.0.1", C), ("published", None))
        # A moved tag on the latest published release is still refused.
        self.use(tag("1.0.1", commit=D), releases_page([rel("1.0.1"), rel("1.0.0")]), runs_page("release.yml", []))
        with self.assertRaisesRegex(T.Refused, "no longer names"):
            T.publication(REPO, "1.0.1", C)
        # A published prerelease is refused (never published or repaired by the train).
        self.use(tag("1.0.1"), releases_page([rel("1.0.1", prerelease=True), rel("1.0.0")]), runs_page("release.yml", []))
        with self.assertRaisesRegex(T.Refused, "prerelease"):
            T.publication(REPO, "1.0.1", C)
        # And phase 2's own `newer` guard still refuses re-publishing the latest published release.
        self.use(releases_page([rel("1.0.1"), rel("1.0.0")]))
        with self.assertRaisesRegex(T.Refused, "not newer"):
            T.newer(REPO, "1.0.1")

    def test_drafts_and_prereleases_are_not_the_latest(self):
        self.use(releases_page([rel("1.0.2", draft=True), rel("1.0.3", prerelease=True), rel("1.0.0")]),
                 runs_page("release.yml", []))
        self.assertEqual(T.publication(REPO, "1.0.1", C), ("yes", None))

    def test_a_phase_2_of_another_commit_is_refused(self):
        self.use(releases_page([]), runs_page("release.yml", [rel_run(5, "1.0.1", "workflow_dispatch", "waiting", None, sha=D)]))
        with self.assertRaises(T.Refused):
            T.publication(REPO, "1.0.1", C)

    def test_a_listing_that_changes_while_read_could_not_look(self):
        pages = iter([{"total_count": 150, "workflow_runs": [rel_run(i, "1.0.0", "push") for i in range(100)]},
                      {"total_count": 151, "workflow_runs": []}])
        self.use(releases_page([]), {f"repos/{REPO}/actions/workflows/release.yml/runs?per_page=100&page=1": lambda: next(pages),
                                     f"repos/{REPO}/actions/workflows/release.yml/runs?per_page=100&page=2": lambda: next(pages)})
        with self.assertRaises(T.Blind):
            T.publication(REPO, "1.0.1", C)


LATEST = releases_page([rel("1.0.1"), rel("1.0.0")])


class Packages(Base):
    def test_once_per_published_version(self):
        self.use(published("1.0.1"), LATEST, runs_page("publish-packages.yml", []))
        self.assertEqual(T.packages(REPO, "1.0.1"), ("yes", None))
        self.use(published("1.0.1"), LATEST, runs_page("publish-packages.yml", [rel_run(6, "1.0.1", "workflow_dispatch", "waiting", None)]))
        self.assertEqual(T.packages(REPO, "1.0.1"), ("already", 6))
        self.use(published("1.0.1"), LATEST, runs_page("publish-packages.yml", [rel_run(6, "1.0.1", "workflow_dispatch", "completed", "failure")]))
        self.assertEqual(T.packages(REPO, "1.0.1"), ("yes", None))

    def test_never_below_the_latest_published_release(self):
        # With 1.0.1 published, «train packages 1.0.0» found no run of 1.0.0 on its tag and moved the
        # channels' signed roots back to 1.0.0.
        for newer in ("1.0.1", "1.1.0", "2.0.0"):
            with self.subTest(newer=newer):
                self.use(published("1.0.0"), releases_page([rel(newer), rel("1.0.0")]), runs_page("publish-packages.yml", []))
                with self.assertRaisesRegex(T.Refused, "never move down"):
                    T.packages(REPO, "1.0.0")

    def test_never_for_an_unpublished_release(self):
        self.use(published("1.0.1", draft=True), runs_page("publish-packages.yml", []))
        with self.assertRaises(T.Refused):
            T.packages(REPO, "1.0.1")


class Guards(Base):
    """`latest` and `unpublished`, the first step of every job that writes a channel, a «latest» surface or phase 1."""

    def test_only_the_latest_published_release_moves_the_channels(self):
        self.use(releases_page([rel("1.0.2", draft=True), rel("1.0.3", prerelease=True), rel("1.0.1"), rel("1.0.0")]))
        T.latest(REPO, "1.0.1")
        for version in ("1.0.0", "1.0.2", "0.9.0x"):
            with self.subTest(version=version):
                with self.assertRaises(T.Refused):
                    T.latest(REPO, version)
        self.use(releases_page([]))
        with self.assertRaisesRegex(T.Refused, "none"):
            T.latest(REPO, "1.0.0")

    def test_phase_1_builds_only_a_draft_or_an_absent_release(self):
        for answer in ([], [rel("1.0.1", draft=True)], [rel("1.0.0"), rel("1.0.2")]):
            with self.subTest(answer=answer):
                self.use(releases_page(answer))
                T.unpublished(REPO, "1.0.1")
        # A re-run of phase 1 on a published tag rebuilt and replaced its images and assets.
        for answer in ([rel("1.0.1")], [rel("1.0.1", prerelease=True)], [rel("1.0.1", draft=True), rel("1.0.1")]):
            with self.subTest(published=answer):
                self.use(releases_page(answer))
                with self.assertRaisesRegex(T.Refused, "never rebuilt or replaced"):
                    T.unpublished(REPO, "1.0.1")

    def test_every_page_is_read(self):
        first = [rel(f"1.0.{n}", draft=True) for n in range(100)]
        self.use({f"repos/{REPO}/releases?per_page=100&page=1": first,
                  f"repos/{REPO}/releases?per_page=100&page=2": [rel("1.0.1"), rel("1.1.0")]})
        with self.assertRaises(T.Refused):
            T.unpublished(REPO, "1.0.1")
        with self.assertRaises(T.Refused):
            T.latest(REPO, "1.0.1")

    def test_a_release_that_does_not_read_could_not_look(self):
        for answer in ({"message": "Not Found"}, [{"tag_name": "1.0.1"}], [rel("1.0.1", draft=None)],
                       [rel(None)], ["1.0.1"]):
            with self.subTest(answer=answer):
                self.use(releases_page(answer))
                with self.assertRaises(T.Blind):
                    T.unpublished(REPO, "1.0.1")
                with self.assertRaises(T.Blind):
                    T.latest(REPO, "1.0.1")


BUILT = "2026-12-06T09:00:00Z"
QUALIFIED = "2026-12-06T09:05:00Z"


def built(run_id=3, updated=BUILT, **kw):
    return rel_run(run_id, "1.0.1", "push", updated_at=updated, **kw)


def train_run(run_id, created=QUALIFIED, status="completed", conclusion="success"):
    return {"id": run_id, "head_branch": "main", "event": "workflow_run", "status": status, "conclusion": conclusion,
            "created_at": created}


def drafts(run_id, *names):
    return {f"repos/{REPO}/actions/runs/{run_id}/artifacts?per_page=100&name=release-train-draft-1.0.1":
            {"total_count": len(names), "artifacts": [{"name": name} for name in names]}}


def matrix_run_item(run_id=50, version="1.0.1", event="workflow_dispatch", sha=C, status="completed",
                    conclusion="success", created="2026-12-06T10:05:00Z", repo=REPO, display_title=None,
                    actor="github-actions[bot]"):
    item = {
        "id": run_id,
        "head_branch": version,
        "head_sha": sha,
        "event": event,
        "status": status,
        "conclusion": conclusion,
        "created_at": created,
        "html_url": f"https://github.com/{repo}/actions/runs/{run_id}",
        "repository": {"full_name": repo},
        "actor": {"login": actor} if actor is not None else None,
    }
    item["display_title"] = f"installer-matrix ({version})" if display_title is None else display_title
    return item


def matrix_jobs_page(run_id=50, overrides=None, include_macos=True, repo=REPO):
    overrides = overrides or {}
    names = [f"linux-installer ({fam})" for fam in T.LINUX_INSTALLER_FAMILIES]
    if include_macos:
        names.append("macos-installer")
    jobs = [{"name": n, "status": "completed", "conclusion": overrides.get(n, "success")} for n in names]
    return {f"repos/{repo}/actions/runs/{run_id}/jobs?per_page=100&page=1": {"total_count": len(jobs), "jobs": jobs}}


class Qualified(Base):
    """One rule, two proofs: a «latest» surface moves only after this version's installer was proven on every
    supported system after its last build — either by the train's qualification of its draft (or post-publication
    repair run), or by phase 2's published-bytes installer-matrix run — and phase 2 publishes only above the latest
    published release (`newer`)."""

    def answer(self, builds, trains, *extra, matrix=(), commit="", rel_info=None, tag_info=None):
        self.use(
            tag_info if tag_info is not None else tag("1.0.1"),
            rel_info if rel_info is not None else published("1.0.1"),
            runs_page("release.yml", builds),
            runs_page("release-train.yml", trains),
            installer_runs_page(matrix),
            *extra,
        )
        return T.qualified(REPO, "1.0.1", commit)

    def test_a_qualification_after_the_last_build(self):
        self.assertEqual(self.answer([built()], [train_run(9)], drafts(9, "release-train-draft-1.0.1")),
                         ("release-train", 9, ""))
        self.assertEqual(
            self.answer([built()], [train_run(8), train_run(9)], drafts(8), drafts(9, "release-train-draft-1.0.1"),
                        commit=C),
            ("release-train", 9, ""),
        )

    def test_published_bytes_proof_qualifies_when_train_is_off(self):
        self.assertEqual(
            self.answer([built()], [], matrix_jobs_page(50), matrix=[matrix_run_item(50)], commit=C),
            ("installer-matrix", 50, f"https://github.com/{REPO}/actions/runs/50"),
        )

    def test_no_qualification_is_no(self):
        for name, trains, extra in (
                ("none", [], {}),
                ("failed", [train_run(9, conclusion="failure")], drafts(9, "release-train-draft-1.0.1")),
                ("cancelled", [train_run(9, conclusion="cancelled")], drafts(9, "release-train-draft-1.0.1")),
                ("running", [train_run(9, status="in_progress", conclusion=None)], drafts(9, "release-train-draft-1.0.1")),
                ("started before the last build ended", [train_run(9, "2026-12-06T08:59:59Z")],
                 drafts(9, "release-train-draft-1.0.1")),
                ("another stage of the train", [train_run(9)], drafts(9)),
                ("another version's draft", [train_run(9)], drafts(9, "release-train-draft-1.0.0"))):
            with self.subTest(name):
                with self.assertRaisesRegex(T.Refused, "not proven on every supported system"):
                    self.answer([built()], trains, extra)

    def test_published_bytes_proof_refuses_wrong_version_commit_time_or_legs(self):
        cases = (
            ("another version title", [built()], [matrix_run_item(50, display_title="installer-matrix (1.0.0)")], matrix_jobs_page(50), C, None),
            ("another branch", [built()], [matrix_run_item(50, version="1.0.0")], matrix_jobs_page(50), C, None),
            ("another commit in matrix", [built()], [matrix_run_item(50, sha=D)], matrix_jobs_page(50), C, None),
            ("wrong requested commit", [built()], [matrix_run_item(50)], matrix_jobs_page(50), D, None),
            ("build on another commit", [built(sha=D)], [matrix_run_item(50)], matrix_jobs_page(50), C, None),
            ("before publication", [built()], [matrix_run_item(50, created="2026-12-06T09:59:59Z")], matrix_jobs_page(50), C, None),
            ("older than last build even if after publication", [built(updated="2026-12-06T10:10:00Z")],
             [matrix_run_item(50, created="2026-12-06T10:05:00Z")], matrix_jobs_page(50), C, None),
            ("draft release only", [built()], [matrix_run_item(50)], matrix_jobs_page(50), C, published("1.0.1", draft=True)),
            ("missing macOS in public repo", [built()], [matrix_run_item(50)], matrix_jobs_page(50, include_macos=False), C, None),
            ("missing alpine leg", [built()], [matrix_run_item(50)], matrix_jobs_page(50, overrides={"linux-installer (alpine)": "skipped"}), C, None),
            ("failed matrix run", [built()], [matrix_run_item(50, conclusion="failure")], matrix_jobs_page(50, overrides={"linux-installer (debian)": "failure"}), C, None),
            ("in-progress matrix run", [built()], [matrix_run_item(50, status="in_progress", conclusion=None)], matrix_jobs_page(50), C, None),
        )
        for name, builds, matrix, jobs, commit, rel_info in cases:
            with self.subTest(name):
                with self.assertRaises(T.Refused):
                    self.answer(builds, [], jobs, matrix=matrix, commit=commit, rel_info=rel_info)

    def test_a_rebuild_after_the_qualification_needs_a_new_one(self):
        # A re-run of phase 1 keeps its id and replaces the draft; the qualification of the old draft is not this one.
        for builds in ([built(updated="2026-12-06T10:00:00Z")],
                       [built(3, updated="2026-12-06T10:00:00Z"), built(4)],
                       [built(3), built(4, updated="2026-12-06T10:00:00Z")]):
            with self.subTest(builds=builds):
                with self.assertRaises(T.Refused):
                    self.answer(builds, [train_run(9)], drafts(9, "release-train-draft-1.0.1"))
        # Same for a published-bytes proof created before the latest build finished.
        with self.assertRaises(T.Refused):
            self.answer([built(updated="2026-12-06T11:00:00Z")], [], matrix_jobs_page(50),
                        matrix=[matrix_run_item(50, created="2026-12-06T10:05:00Z")])

    def test_only_a_successful_tag_push_run_is_a_build(self):
        for builds in ([], [built(conclusion="failure")], [built(status="in_progress", conclusion=None)],
                       [rel_run(3, "1.0.1", "workflow_dispatch", updated_at=BUILT)], [rel_run(3, "1.0.0", "push", updated_at=BUILT)]):
            with self.subTest(builds=builds):
                with self.assertRaisesRegex(T.Refused, "no tag-push run of release.yml built 1.0.1"):
                    self.answer(builds, [train_run(9)], drafts(9, "release-train-draft-1.0.1"))

    def test_what_cannot_be_read_could_not_look(self):
        unreadable = {f"repos/{REPO}/actions/runs/9/artifacts?per_page=100&name=release-train-draft-1.0.1": {"message": "x"}}
        for name, builds, trains, extra in (
                ("a build without its end", [built(updated=None)], [], {}),
                ("a build without an id", [rel_run(None, "1.0.1", "push", updated_at=BUILT)], [], {}),
                ("a build without a commit", [built(sha=None)], [], {}),
                ("a train run without a time", [built()], [train_run(9, "yesterday")], {}),
                ("a train run without an id", [built()], [train_run(True)], {}),
                ("its artifacts unanswered", [built()], [train_run(9)], {}),
                ("its artifacts not a listing", [built()], [train_run(9)], unreadable)):
            with self.subTest(name):
                with self.assertRaises(T.Blind):
                    self.answer(builds, trains, extra)
        # An unreadable published-bytes proof (runs, jobs, or release unanswered) stays Blind, never Refused.
        for name, answers in (
            ("tag unreadable", {**runs_page("release.yml", [built()]), **runs_page("release-train.yml", [])}),
            ("installer-matrix runs unanswered", {**tag("1.0.1"), **published("1.0.1"),
                                                  **runs_page("release.yml", [built()]),
                                                  **runs_page("release-train.yml", [])}),
            ("installer-matrix jobs unanswered", {**tag("1.0.1"), **published("1.0.1"),
                                                  **runs_page("release.yml", [built()]),
                                                  **runs_page("release-train.yml", []),
                                                  **installer_runs_page([matrix_run_item(50)])}),
            ("published release unanswered", {**tag("1.0.1"),
                                              **runs_page("release.yml", [built()]),
                                              **runs_page("release-train.yml", []),
                                              **installer_runs_page([matrix_run_item(50)])}),
        ):
            with self.subTest(name):
                self.use(answers)
                with self.assertRaises(T.Blind):
                    T.qualified(REPO, "1.0.1")

    def test_phase_2_publishes_only_above_the_latest_published_release(self):
        self.use(releases_page([rel("1.0.2", draft=True), rel("1.0.3", prerelease=True), rel("1.0.0")]))
        T.newer(REPO, "1.0.1")
        for version in ("1.0.0", "0.10.0"):
            with self.subTest(version=version):
                with self.assertRaises(T.Refused):
                    T.newer(REPO, version)
        self.use(releases_page([rel("1.0.1")]))
        with self.assertRaisesRegex(T.Refused, "not newer"):
            T.newer(REPO, "1.0.1")
        self.use(releases_page([]))
        T.newer(REPO, "1.0.0")
        self.use(releases_page({"message": "Not Found"}))
        with self.assertRaises(T.Blind):
            T.newer(REPO, "1.0.1")


VERIFIED = "2026-12-06T12:00:00Z"


def pkg(run_id=6, sha=C, updated=VERIFIED, **kw):
    return rel_run(run_id, "1.0.1", "workflow_dispatch", sha=sha, updated_at=updated, **kw)


def deploy(run_id, created, status="completed", conclusion="success", branch="main"):
    return rel_run(run_id, branch, "workflow_dispatch", status, conclusion, created_at=created)


class Docs(Base):
    """The documentation moves only after publish-packages verified the version's channels, and once."""

    def answer(self, packages, deploys, release=None):
        self.use(release or published("1.0.1"), runs_page("publish-packages.yml", packages),
                 runs_page("docs-site-deploy.yml", deploys))
        return T.docs(REPO, "1.0.1", C)

    def test_after_the_channels_are_verified(self):
        self.assertEqual(self.answer([pkg()], []), ("yes", None))

    def test_never_before(self):
        for name, packages in (("no run", []), ("running", [pkg(status="in_progress", conclusion=None)]),
                               ("waiting", [pkg(status="waiting", conclusion=None)]),
                               ("failed", [pkg(conclusion="failure")]), ("cancelled", [pkg(conclusion="cancelled")]),
                               ("skipped", [pkg(conclusion="skipped")]), ("timed out", [pkg(conclusion="timed_out")]),
                               ("another commit", [pkg(sha=D)]),
                               ("another version", [rel_run(6, "1.0.0", "workflow_dispatch", updated_at=VERIFIED)]),
                               ("a later run of another commit", [pkg(6), pkg(7, sha=D)])):
            with self.subTest(name):
                with self.assertRaises(T.Refused):
                    self.answer(packages, [])
        with self.assertRaises(T.Refused):
            self.answer([pkg()], [], release=published("1.0.1", draft=True))

    def test_once(self):
        for status, conclusion in (("in_progress", None), ("queued", None), ("completed", "success")):
            with self.subTest(status=status):
                self.assertEqual(self.answer([pkg()], [deploy(8, "2026-12-06T12:05:00Z", status, conclusion)]),
                                 ("already", 8))
        self.assertEqual(self.answer([pkg()], [deploy(8, "2026-12-06T13:00:00+01:00")]), ("already", 8))

    def test_a_deploy_before_the_verification_or_a_failed_one_is_not_it(self):
        for item in (deploy(8, "2026-12-06T11:59:59Z"), deploy(8, "2026-12-06T12:05:00Z", conclusion="failure"),
                     deploy(8, "2026-12-06T12:05:00Z", branch="preview")):
            with self.subTest(item=item):
                self.assertEqual(self.answer([pkg()], [item]), ("yes", None))

    def test_the_latest_verified_run_decides(self):
        packages = [pkg(6, updated="2026-12-06T11:00:00Z"), pkg(9, updated="2026-12-06T13:00:00Z")]
        self.assertEqual(self.answer(packages, [deploy(8, "2026-12-06T12:00:00Z")]), ("yes", None))

    def test_what_cannot_be_read_could_not_look(self):
        for packages, deploys in (([pkg(updated=None)], []), ([pkg()], [deploy(8, "yesterday")]),
                                  ([pkg()], [deploy(8, "2026-12-06T12:05:00")])):
            with self.subTest(deploys=deploys):
                with self.assertRaises(T.Blind):
                    self.answer(packages, deploys)
        self.use(published("1.0.1"), runs_page("publish-packages.yml", [pkg()]))
        with self.assertRaises(T.Blind):
            T.docs(REPO, "1.0.1", C)


class DraftAssets(Base):
    NAMES = ["olivares_1.0.1_linux_amd64.tar.gz", "olivares_1.0.1_darwin_arm64.tar.gz"]

    def draft(self, tamper=None, size_off=0, draft=True, prerelease=False, published_at="2026-12-08T19:02:51Z", extra=()):
        blobs = {name: f"bytes of {name}".encode() for name in self.NAMES}
        sums = "".join(f"{hashlib.sha256(b).hexdigest()}  {n}\n" for n, b in blobs.items())
        if tamper:
            blobs[tamper] = b"changed after signing"
        blobs.update({"checksums.txt": sums.encode(), "checksums.txt.sig": b"sig", "checksums.txt.pem": b"pem"})
        assets, answers = [], {}
        for i, (name, data) in enumerate(blobs.items(), start=100):
            assets.append({"id": i, "name": name, "size": len(data) + (size_off if name == self.NAMES[0] else 0)})
            answers[f"repos/{REPO}/releases/assets/{i}"] = data
        entry = rel("1.0.1", draft=draft, prerelease=prerelease, assets=assets)
        if not draft and published_at is not None:
            entry["published_at"] = published_at
        answers.update(releases_page([entry, *extra]))
        answers.update(tag("1.0.1"))
        return answers

    def fetch(self, answers):
        self.use(answers)
        with tempfile.TemporaryDirectory() as tmp:
            got = T.draft_assets(REPO, "1.0.1", C, tmp, self.NAMES)
            self.assertEqual(sorted(p.name for p in Path(tmp).iterdir()), got)
            return got

    def test_the_draft_assets_by_id_with_their_checksums(self):
        self.assertEqual(len(self.fetch(self.draft())), 5)

    def test_an_archive_changed_after_signing_is_refused(self):
        with self.assertRaisesRegex(T.Refused, "sha256"):
            self.fetch(self.draft(tamper=self.NAMES[1]))

    def test_a_short_download_could_not_look(self):
        with self.assertRaises(T.Blind):
            self.fetch(self.draft(size_off=7))

    def test_latest_published_release_assets_may_be_qualified_for_repair(self):
        # Repair by the route: the latest published release's own signed assets pass by exact ID and checksum.
        self.assertEqual(len(self.fetch(self.draft(draft=False, extra=[rel("1.0.0")]))), 5)
        with self.assertRaisesRegex(T.Refused, "sha256"):
            self.fetch(self.draft(draft=False, tamper=self.NAMES[0]))
        with self.assertRaises(T.Blind):
            self.fetch(self.draft(draft=False, size_off=5))
        with self.assertRaisesRegex(T.Refused, "published_at"):
            self.fetch(self.draft(draft=False, published_at=None))

    def test_non_latest_published_release_older_draft_and_prerelease_are_refused(self):
        with self.assertRaisesRegex(T.Refused, "not the latest published release"):
            self.fetch(self.draft(draft=False, extra=[rel("1.0.2")]))
        with self.assertRaisesRegex(T.Refused, "not newer"):
            self.fetch(self.draft(draft=True, extra=[rel("1.0.2")]))
        with self.assertRaisesRegex(T.Refused, "prerelease"):
            self.fetch(self.draft(draft=False, prerelease=True))

    def test_two_releases_with_one_tag_are_refused(self):
        with self.assertRaisesRegex(T.Refused, "2 releases"):
            self.fetch(self.draft(extra=[rel("1.0.1", draft=True, assets=[])]))

    def test_a_missing_asset_is_refused(self):
        answers = self.draft()
        page = answers[f"repos/{REPO}/releases?per_page=100&page=1"]
        page[0]["assets"] = [a for a in page[0]["assets"] if a["name"] != "checksums.txt.sig"]
        with self.assertRaisesRegex(T.Refused, "checksums.txt.sig"):
            self.fetch(answers)

    def test_a_tag_moved_since_the_build_is_refused(self):
        answers = self.draft()
        answers.update(tag("1.0.1", commit=D))
        with self.assertRaises(T.Refused):
            self.fetch(answers)


class KeySignedDraftAssets(Base):
    """A preprod draft is signed with a test key: it has no certificate, and the train also fetches its linux amd64
    native packages, which the installer matrix installs there in place of install.sh's keyless check."""
    NAMES = ["olivares_1.0.1_linux_amd64.tar.gz"]
    PACKAGES = ["olivares_1.0.1_linux_amd64.deb", "olivares_1.0.1_linux_amd64.rpm", "olivares_1.0.1_linux_amd64.apk",
                "olivares-documents_1.0.1_linux_amd64.deb", "olivares-documents_1.0.1_linux_amd64.rpm",
                "olivares-selinux_1.0.1_linux_noarch.rpm"]
    OTHERS = ["olivares_1.0.1_linux_arm64.deb", "olivares_1.0.1_linux_arm64.rpm", "olivares_1.0.1_linux_arm64.apk"]

    def draft(self, pem=False, drop=None, tamper=None):
        blobs = {name: f"bytes of {name}".encode() for name in self.NAMES + self.PACKAGES + self.OTHERS if name != drop}
        sums = "".join(f"{hashlib.sha256(b).hexdigest()}  {n}\n" for n, b in blobs.items())
        if tamper:
            blobs[tamper] = b"changed after signing"
        blobs.update({"checksums.txt": sums.encode(), "checksums.txt.sig": b"sig"})
        if pem:
            blobs["checksums.txt.pem"] = b"pem"
        assets, answers = [], {}
        for i, (name, data) in enumerate(blobs.items(), start=100):
            assets.append({"id": i, "name": name, "size": len(data)})
            answers[f"repos/{REPO}/releases/assets/{i}"] = data
        answers.update(releases_page([rel("1.0.1", draft=True, assets=assets)]))
        answers.update(tag("1.0.1"))
        return answers

    def fetch(self, answers, signing="key", packages=True):
        self.use(answers)
        with tempfile.TemporaryDirectory() as tmp:
            got = T.draft_assets(REPO, "1.0.1", C, tmp, self.NAMES, signing, packages)
            self.assertEqual(sorted(p.name for p in Path(tmp).iterdir()), got)
            return got

    def test_a_key_signed_draft_needs_no_certificate_and_brings_its_amd64_packages(self):
        got = self.fetch(self.draft())
        self.assertEqual(got, sorted(["checksums.txt", "checksums.txt.sig", *self.NAMES, *self.PACKAGES]))

    def test_keyless_still_requires_the_certificate(self):
        with self.assertRaisesRegex(T.Refused, "checksums.txt.pem"):
            self.fetch(self.draft(), signing="keyless", packages=False)
        self.assertIn("checksums.txt.pem", self.fetch(self.draft(pem=True), signing="keyless", packages=False))

    def test_a_missing_package_is_refused(self):
        for drop in self.PACKAGES:
            with self.subTest(drop=drop), self.assertRaisesRegex(T.Refused, "does not list " + re.escape(drop)):
                self.fetch(self.draft(drop=drop))

    def test_a_package_changed_after_signing_is_refused(self):
        with self.assertRaisesRegex(T.Refused, "sha256"):
            self.fetch(self.draft(tamper="olivares_1.0.1_linux_amd64.apk"))

    def test_an_unknown_signing_mode_is_refused(self):
        with self.assertRaisesRegex(T.Refused, "only keyless and key"):
            self.fetch(self.draft(), signing="none")


TRAIN_ENV = {"name": "packages-publish", "deployment_branch_policy": {"protected_branches": False, "custom_branch_policies": True},
             "protection_rules": [{"type": "branch_policy"}]}
TRAIN_POLICIES = {"total_count": 1, "branch_policies": [{"name": "[0-9]*.[0-9]*.[0-9]*", "type": "tag"}]}


def ruleset(rid=11, **over):
    base = {"id": rid, "name": "release tags", "target": "tag", "enforcement": "active",
            "conditions": {"ref_name": {"include": ["refs/tags/[0-9]*.[0-9]*.[0-9]*"], "exclude": []}},
            "rules": [{"type": "creation"}, {"type": "update"}, {"type": "deletion"}], "current_user_can_bypass": "never"}
    base.update(over)
    return base


def rulesets(*items):
    answers = {f"repos/{REPO}/rulesets?targets=tag&includes_parents=true&per_page=100": [{"id": r["id"]} for r in items]}
    answers.update({f"repos/{REPO}/rulesets/{r['id']}": r for r in items})
    return answers


class PackagesEnvironment(Base):
    def test_the_train_shape_with_its_ruleset(self):
        self.use(rulesets(ruleset()))
        self.assertEqual(T.packages_environment(REPO, TRAIN_ENV, TRAIN_POLICIES), "release tags")
        self.use(rulesets(ruleset(conditions={"ref_name": {"include": ["~ALL"], "exclude": []}})))
        self.assertEqual(T.packages_environment(REPO, TRAIN_ENV, TRAIN_POLICIES), "release tags")

    def test_creation_by_the_app_and_no_update_or_deletion_for_anyone_in_two_rulesets(self):
        create = ruleset(11, name="release tags: created by the release App", rules=[{"type": "creation"}])
        keep = ruleset(12, name="release tags: never moved or deleted", rules=[{"type": "update"}, {"type": "deletion"}])
        self.use(rulesets(create, keep))
        self.assertEqual(T.packages_environment(REPO, TRAIN_ENV, TRAIN_POLICIES),
                         "release tags: created by the release App, release tags: never moved or deleted")
        for half in (create, keep):
            with self.subTest(half=half["name"]):
                self.use(rulesets(half))
                with self.assertRaises(T.Refused):
                    T.packages_environment(REPO, TRAIN_ENV, TRAIN_POLICIES)
        self.use(rulesets(create, ruleset(12, rules=[{"type": "update"}, {"type": "deletion"}], current_user_can_bypass="always")))
        with self.assertRaises(T.Refused):
            T.packages_environment(REPO, TRAIN_ENV, TRAIN_POLICIES)

    def test_the_reviewer_cannot_go_before_the_ruleset(self):
        self.use(rulesets())
        with self.assertRaisesRegex(T.Refused, "ruleset first"):
            T.packages_environment(REPO, TRAIN_ENV, TRAIN_POLICIES)

    def test_a_ruleset_that_does_not_hold_is_none(self):
        for over in ({"enforcement": "evaluate"}, {"enforcement": "disabled"}, {"current_user_can_bypass": "always"},
                     {"rules": [{"type": "creation"}, {"type": "deletion"}]},
                     {"conditions": {"ref_name": {"include": ["refs/tags/v*"], "exclude": []}}},
                     {"conditions": {"ref_name": {"include": ["~ALL"], "exclude": ["refs/tags/1.*"]}}},
                     {"target": "branch"}):
            with self.subTest(over=over):
                self.use(rulesets(ruleset(**over)))
                with self.assertRaises(T.Refused):
                    T.packages_environment(REPO, TRAIN_ENV, TRAIN_POLICIES)

    def test_any_other_shape_is_refused(self):
        self.use(rulesets(ruleset()))
        cases = [
            (dict(TRAIN_ENV, protection_rules=[{"type": "required_reviewers", "reviewers": []}]), TRAIN_POLICIES),
            (TRAIN_ENV, {"total_count": 1, "branch_policies": [{"name": "main", "type": "branch"}]}),
            (TRAIN_ENV, {"total_count": 2, "branch_policies": [TRAIN_POLICIES["branch_policies"][0], {"name": "main", "type": "branch"}]}),
            (dict(TRAIN_ENV, deployment_branch_policy=None), TRAIN_POLICIES),
            (dict(TRAIN_ENV, deployment_branch_policy={"protected_branches": True, "custom_branch_policies": False}), TRAIN_POLICIES),
            (dict(TRAIN_ENV, name="other"), TRAIN_POLICIES),
        ]
        for env, policies in cases:
            with self.subTest(env=env, policies=policies):
                with self.assertRaises(T.Refused):
                    T.packages_environment(REPO, env, policies)

    def test_unreadable_rulesets_could_not_look(self):
        self.use({})
        with self.assertRaises(T.Blind):
            T.packages_environment(REPO, TRAIN_ENV, TRAIN_POLICIES)


class PublishedInstaller(Base):
    """Post-publication installer-matrix verdict: fail closed on red, cancelled, absent, or incomplete runs."""

    PUBLISHED_AT = "2026-12-06T10:00:00Z"
    AFTER = "2026-12-06T10:05:00Z"
    BEFORE = "2026-12-06T09:59:59Z"

    def setUp(self):
        self.clock = [0.0]
        self.slept = []
        self._saved_sleep, T._sleep = T._sleep, self._fake_sleep
        self._saved_mono, T._monotonic = T._monotonic, lambda: self.clock[0]
        self.addCleanup(lambda: setattr(T, "_sleep", self._saved_sleep))
        self.addCleanup(lambda: setattr(T, "_monotonic", self._saved_mono))

    def _fake_sleep(self, seconds):
        self.slept.append(seconds)
        self.clock[0] += seconds

    _UNSET = object()

    def matrix_run(self, run_id=50, version="1.0.1", event="workflow_dispatch", sha=C,
                   status="completed", conclusion="success", created=AFTER, repo=REPO,
                   display_title=_UNSET, actor="github-actions[bot]"):
        title = T.expected_installer_title(version) if display_title is self._UNSET else display_title
        item = {
            "id": run_id,
            "head_branch": version,
            "head_sha": sha,
            "event": event,
            "status": status,
            "conclusion": conclusion,
            "created_at": created,
            "html_url": f"https://github.com/{repo}/actions/runs/{run_id}",
            "repository": {"full_name": repo},
            "actor": {"login": actor} if actor is not None else None,
        }
        if title is not None:
            item["display_title"] = title
        return item

    def all_jobs(self, run_id=50, overrides=None, include_macos=True, repo=REPO):
        overrides = overrides or {}
        names = [f"linux-installer ({fam})" for fam in T.LINUX_INSTALLER_FAMILIES]
        if include_macos:
            names.append("macos-installer")
        jobs = [{"name": n, "status": "completed", "conclusion": overrides.get(n, "success")} for n in names]
        return {f"repos/{repo}/actions/runs/{run_id}/jobs?per_page=100&page=1":
                {"total_count": len(jobs), "jobs": jobs}}

    def test_passing_post_publication_run_succeeds(self):
        self.use(tag("1.0.1"), published("1.0.1"),
                 installer_runs_page([self.matrix_run(50)]),
                 self.all_jobs(50))
        rid, url = T.published_installer(REPO, "1.0.1", C)
        self.assertEqual(rid, 50)
        self.assertEqual(url, f"https://github.com/{REPO}/actions/runs/50")

    def test_private_repo_without_macos_leg_succeeds_when_all_five_linux_legs_pass(self):
        priv = "example/rehearsal"
        self.use(
            {f"repos/{priv}/git/ref/tags/1.0.1": {"ref": "refs/tags/1.0.1", "object": {"type": "commit", "sha": C}},
             f"repos/{priv}/releases/tags/1.0.1": {"tag_name": "1.0.1", "draft": False, "prerelease": False,
                                                   "published_at": self.PUBLISHED_AT}},
            installer_runs_page([self.matrix_run(50, repo=priv)], version="1.0.1", sha=C, repo=priv),
            self.all_jobs(50, include_macos=False, repo=priv),
        )
        rid, _ = T.published_installer(priv, "1.0.1", C)
        self.assertEqual(rid, 50)

    def test_red_cancelled_or_timed_out_run_fails_closed_naming_run_and_jobs(self):
        for conclusion, overrides in (
            ("failure", {"linux-installer (debian)": "failure"}),
            ("cancelled", {"linux-installer (debian)": "failure", "macos-installer": "cancelled"}),
            ("timed_out", {"linux-installer (alpine)": "timed_out"}),
            ("skipped", {}),
        ):
            with self.subTest(conclusion=conclusion):
                self.use(tag("1.0.1"), published("1.0.1"),
                         installer_runs_page([self.matrix_run(50, conclusion=conclusion)]),
                         self.all_jobs(50, overrides=overrides))
                with self.assertRaises(T.Refused) as ctx:
                    T.published_installer(REPO, "1.0.1", C)
                msg = str(ctx.exception)
                self.assertIn("50", msg)
                self.assertIn(f"https://github.com/{REPO}/actions/runs/50", msg)
                self.assertIn(conclusion, msg)
                for job_name in overrides:
                    self.assertIn(job_name, msg)

    def test_absent_pre_publication_or_wrong_commit_run_fails_closed(self):
        cases = (
            ("none", []),
            ("before publication", [self.matrix_run(49, created=self.BEFORE)]),
            ("wrong commit", [self.matrix_run(50, sha=D)]),
            ("wrong branch", [self.matrix_run(50, version="1.0.0")]),
            ("pull_request event", [self.matrix_run(50, event="pull_request")]),
            ("wrong actor", [self.matrix_run(50, actor="someone")]),
            ("missing actor", [self.matrix_run(50, actor=None)]),
            ("wrong repository", [self.matrix_run(50, repo="someone/other")]),
            ("at or below after_run_id", [self.matrix_run(50)]),
        )
        for name, items in cases:
            with self.subTest(name):
                self.use(tag("1.0.1"), published("1.0.1"), installer_runs_page(items))
                with self.assertRaisesRegex(T.Refused, "no post-publication installer-matrix.yml run"):
                    T.published_installer(REPO, "1.0.1", C, after_run_id=50 if name == "at or below after_run_id" else 0)

    def test_public_run_missing_macos_or_linux_leg_fails_closed_even_if_run_conclusion_is_success(self):
        for name, jobs in (
            ("macos skipped", self.all_jobs(50, overrides={"macos-installer": "skipped"})),
            ("macos absent", self.all_jobs(50, include_macos=False)),
            ("alpine skipped", self.all_jobs(50, overrides={"linux-installer (alpine)": "skipped"})),
            ("empty jobs", {f"repos/{REPO}/actions/runs/50/jobs?per_page=100&page=1": {"total_count": 0, "jobs": []}}),
        ):
            with self.subTest(name):
                self.use(tag("1.0.1"), published("1.0.1"),
                         installer_runs_page([self.matrix_run(50)]),
                         jobs)
                with self.assertRaises(T.Refused):
                    T.published_installer(REPO, "1.0.1", C)

    def test_in_progress_without_wait_fails_closed(self):
        self.use(tag("1.0.1"), published("1.0.1"),
                 installer_runs_page([self.matrix_run(50, status="in_progress", conclusion=None)]))
        with self.assertRaisesRegex(T.Refused, "in_progress"):
            T.published_installer(REPO, "1.0.1", C, wait=False)

    def test_wait_mode_polls_until_run_appears_and_completes_green(self):
        listings = iter([
            {"total_count": 1, "workflow_runs": [self.matrix_run(40)]},
            {"total_count": 2, "workflow_runs": [self.matrix_run(55, status="queued", conclusion=None), self.matrix_run(40)]},
        ])
        polls = iter([
            self.matrix_run(55, status="in_progress", conclusion=None),
            self.matrix_run(55, status="completed", conclusion="success"),
        ])
        self.use(
            tag("1.0.1"),
            published("1.0.1"),
            {installer_runs_path(): lambda: next(listings),
             f"repos/{REPO}/actions/runs/55": lambda: next(polls)},
            self.all_jobs(55),
        )
        rid, url = T.published_installer(REPO, "1.0.1", C, after_run_id=40, wait=True, timeout=120, poll=10, appear_timeout=60)
        self.assertEqual((rid, url), (55, f"https://github.com/{REPO}/actions/runs/55"))
        self.assertEqual(self.slept, [10, 10, 10])

    def test_wait_mode_times_out_when_run_never_appears_or_never_finishes(self):
        self.use(tag("1.0.1"), published("1.0.1"), installer_runs_page([]))
        with self.assertRaisesRegex(T.Refused, "no post-publication installer-matrix.yml run"):
            T.published_installer(REPO, "1.0.1", C, wait=True, timeout=60, poll=10, appear_timeout=20)
        self.clock[0] = 0.0
        self.use(
            tag("1.0.1"),
            published("1.0.1"),
            installer_runs_page([self.matrix_run(55, status="in_progress", conclusion=None)]),
            {f"repos/{REPO}/actions/runs/55": self.matrix_run(55, status="in_progress", conclusion=None)},
        )
        with self.assertRaisesRegex(T.Refused, "timed out"):
            T.published_installer(REPO, "1.0.1", C, wait=True, timeout=20, poll=10, appear_timeout=10)

    def test_narrowed_api_query_and_blind_retry_inside_wait_bound(self):
        # Addendum item 1: listing uses head_sha + branch + event + actor (one page, never the unfiltered 295+ listing)
        # and retries transient Blind (e.g. changing count or API blip) inside the wait bound instead of failing at once.
        p1 = installer_runs_path(page=1)
        p2 = installer_runs_path(page=2)
        p1_answers = iter([
            {"total_count": 101, "workflow_runs": [self.matrix_run(i) for i in range(100)]},
            {"total_count": 1, "workflow_runs": [self.matrix_run(55, status="in_progress", conclusion=None)]},
        ])
        run_answers = iter([
            None,  # triggers Blind on first refresh
            self.matrix_run(55, status="completed", conclusion="success"),
        ])
        jobs_answers = iter([
            {"total_count": 101, "jobs": [{"name": "x", "status": "completed", "conclusion": "success"}] * 100},
            self.all_jobs(55)[f"repos/{REPO}/actions/runs/55/jobs?per_page=100&page=1"],
        ])

        def refresh_55():
            v = next(run_answers)
            if v is None:
                raise T.Blind("transient 502")
            return v

        self.use(
            tag("1.0.1"),
            published("1.0.1"),
            {
                p1: lambda: next(p1_answers),
                p2: {"total_count": 102, "workflow_runs": []},  # changes count on first poll -> Blind, then retried
                f"repos/{REPO}/actions/runs/55": refresh_55,
                f"repos/{REPO}/actions/runs/55/jobs?per_page=100&page=1": lambda: next(jobs_answers),
                f"repos/{REPO}/actions/runs/55/jobs?per_page=100&page=2": {"total_count": 102, "jobs": []},
            },
        )
        rid, url = T.published_installer(REPO, "1.0.1", C, wait=True, timeout=120, poll=10, appear_timeout=60)
        self.assertEqual((rid, url), (55, f"https://github.com/{REPO}/actions/runs/55"))
        # Only the narrowed query was called; the unfiltered listing was never requested.
        self.assertIn(p1, self.fake.asked)
        self.assertNotIn(f"repos/{REPO}/actions/workflows/installer-matrix.yml/runs?per_page=100&page=1", self.fake.asked)
        # When every listing until the appear bound ends Blind, COULD NOT LOOK (Blind) stays its own answer.
        self.clock[0] = 0.0
        self.use(
            tag("1.0.1"),
            published("1.0.1"),
            {
                p1: {"total_count": 101, "workflow_runs": [self.matrix_run(i) for i in range(100)]},
                p2: {"total_count": 102, "workflow_runs": []},
            },
        )
        with self.assertRaisesRegex(T.Blind, "changed while they were read"):
            T.published_installer(REPO, "1.0.1", C, wait=True, timeout=60, poll=10, appear_timeout=20)
        # When every run refresh until the wait bound ends Blind, COULD NOT LOOK (Blind) stays its own answer.
        self.clock[0] = 0.0
        self.use(
            tag("1.0.1"),
            published("1.0.1"),
            installer_runs_page([self.matrix_run(55, status="in_progress", conclusion=None)]),
        )
        with self.assertRaises(T.Blind):
            T.published_installer(REPO, "1.0.1", C, wait=True, timeout=20, poll=10, appear_timeout=10)

    def test_plan_adopts_passed_or_active_run_and_refuses_other_releases(self):
        # Addendum item 2: a re-run adopts a passed or active phase-2 run of this release without re-dispatching.
        self.use(tag("1.0.1"), published("1.0.1"), installer_runs_page([]))
        self.assertEqual(T.published_installer_plan(REPO, "1.0.1", C), ("dispatch", None, 0))
        # Prior failed/cancelled run -> dispatch fresh run after its id.
        self.use(tag("1.0.1"), published("1.0.1"),
                 installer_runs_page([self.matrix_run(50, conclusion="failure")]))
        self.assertEqual(T.published_installer_plan(REPO, "1.0.1", C), ("dispatch", None, 50))
        # Active run (queued or in_progress) -> adopt without dispatching a second run behind it.
        for status in ("queued", "in_progress"):
            with self.subTest(active=status):
                self.use(tag("1.0.1"), published("1.0.1"),
                         installer_runs_page([self.matrix_run(50, status=status, conclusion=None)]))
                self.assertEqual(T.published_installer_plan(REPO, "1.0.1", C), ("adopt", 50, 0))
        # Already passed green run (all legs verified) -> passed, adopt without dispatching.
        self.use(tag("1.0.1"), published("1.0.1"),
                 installer_runs_page([self.matrix_run(50)]), self.all_jobs(50))
        self.assertEqual(T.published_installer_plan(REPO, "1.0.1", C), ("passed", 50, 0))
        # A completed/success run missing macos-installer is NOT adopted; dispatches a fresh run.
        self.use(tag("1.0.1"), published("1.0.1"),
                 installer_runs_page([self.matrix_run(50)]), self.all_jobs(50, include_macos=False))
        self.assertEqual(T.published_installer_plan(REPO, "1.0.1", C), ("dispatch", None, 50))
        # Runs from another actor, commit, tag, version title, event, repo, or pre-publication are NEVER adopted.
        for label, bad in (
            ("other actor", self.matrix_run(50, actor="someone")),
            ("other commit", self.matrix_run(50, sha=D)),
            ("other branch", self.matrix_run(50, version="1.0.0")),
            ("other version title", self.matrix_run(50, display_title="installer-matrix (1.0.0)")),
            ("pull_request event", self.matrix_run(50, event="pull_request")),
            ("other repo", self.matrix_run(50, repo="someone/other")),
            ("before publication", self.matrix_run(50, created=self.BEFORE)),
        ):
            with self.subTest(reject_adopt=label):
                self.use(tag("1.0.1"), published("1.0.1"), installer_runs_page([bad]), self.all_jobs(50))
                action, rid, after = T.published_installer_plan(REPO, "1.0.1", C)
                self.assertEqual((action, rid), ("dispatch", None))
                self.assertEqual(after, 50)
        # Transient Blind during plan with wait=True retries and succeeds; persistent Blind raises Blind.
        p1, p2 = installer_runs_path(page=1), installer_runs_path(page=2)
        p1_iter = iter([
            {"total_count": 101, "workflow_runs": [self.matrix_run(i) for i in range(100)]},
            {"total_count": 1, "workflow_runs": [self.matrix_run(50, status="in_progress", conclusion=None)]},
        ])
        self.clock[0] = 0.0
        self.use(tag("1.0.1"), published("1.0.1"),
                 {p1: lambda: next(p1_iter), p2: {"total_count": 102, "workflow_runs": []}})
        self.assertEqual(T.published_installer_plan(REPO, "1.0.1", C, wait=True, timeout=60, poll=10), ("adopt", 50, 0))
        self.clock[0] = 0.0
        self.use(tag("1.0.1"), published("1.0.1"),
                 {p1: {"total_count": 101, "workflow_runs": [self.matrix_run(i) for i in range(100)]},
                  p2: {"total_count": 102, "workflow_runs": []}})
        with self.assertRaises(T.Blind):
            T.published_installer_plan(REPO, "1.0.1", C, wait=True, timeout=20, poll=10)

    def test_pending_replacement_recovers_and_green_run_is_never_shadowed(self):
        # Addendum item 4:
        # (a) If a watched queued run (51) is cancelled because a newer pending run (52) replaced it,
        #     wait mode re-locks onto 52 inside the same bound and succeeds when 52 passes.
        listings = iter([
            {"total_count": 1, "workflow_runs": [self.matrix_run(51, status="queued", conclusion=None)]},
            {"total_count": 2, "workflow_runs": [
                self.matrix_run(52, status="in_progress", conclusion=None),
                self.matrix_run(51, status="completed", conclusion="cancelled"),
            ]},
        ])
        self.use(
            tag("1.0.1"),
            published("1.0.1"),
            {
                installer_runs_path(): lambda: next(listings),
                f"repos/{REPO}/actions/runs/51": self.matrix_run(51, status="completed", conclusion="cancelled"),
                f"repos/{REPO}/actions/runs/52": self.matrix_run(52, status="completed", conclusion="success"),
            },
            self.all_jobs(52),
        )
        rid, url = T.published_installer(REPO, "1.0.1", C, after_run_id=50, wait=True, timeout=120, poll=10, appear_timeout=60)
        self.assertEqual((rid, url), (52, f"https://github.com/{REPO}/actions/runs/52"))
        # (b) When both an in_progress run (50) and a queued run (51) exist, wait mode prefers in_progress (50)
        #     so pending replacement of 51 cannot interrupt the wait.
        self.clock[0] = 0.0
        self.use(
            tag("1.0.1"),
            published("1.0.1"),
            installer_runs_page([
                self.matrix_run(51, status="queued", conclusion=None),
                self.matrix_run(50, status="in_progress", conclusion=None),
            ]),
            {f"repos/{REPO}/actions/runs/50": self.matrix_run(50, status="completed", conclusion="success")},
            self.all_jobs(50),
        )
        rid, _ = T.published_installer(REPO, "1.0.1", C, wait=True, timeout=120, poll=10)
        self.assertEqual(rid, 50)
        # (c) A newer queued or cancelled run cannot shadow an already-green run of the same published release.
        for newer in (
            self.matrix_run(51, status="queued", conclusion=None),
            self.matrix_run(51, status="completed", conclusion="cancelled"),
        ):
            with self.subTest(newer=newer["status"] + "/" + str(newer["conclusion"])):
                self.use(
                    tag("1.0.1"),
                    published("1.0.1"),
                    runs_page("release.yml", [built()]),
                    runs_page("release-train.yml", []),
                    installer_runs_page([newer, self.matrix_run(50)]),
                    self.all_jobs(50),
                )
                rid, _ = T.published_installer(REPO, "1.0.1", C)
                self.assertEqual(rid, 50)
                self.assertEqual(T.qualified(REPO, "1.0.1", C), ("installer-matrix", 50, f"https://github.com/{REPO}/actions/runs/50"))
        # (d) A cancelled run with no green or active replacement still refuses fail-closed.
        self.clock[0] = 0.0
        self.use(
            tag("1.0.1"),
            published("1.0.1"),
            installer_runs_page([self.matrix_run(51, status="completed", conclusion="cancelled")]),
            self.all_jobs(51, overrides={"macos-installer": "cancelled"}),
        )
        with self.assertRaisesRegex(T.Refused, "cancelled"):
            T.published_installer(REPO, "1.0.1", C, wait=True, timeout=60, poll=10)

    def test_draft_release_or_mismatched_commit_or_blind_api(self):
        self.use(tag("1.0.1"), published("1.0.1", draft=True))
        with self.assertRaises(T.Refused):
            T.published_installer(REPO, "1.0.1", C)
        self.use(tag("1.0.1", commit=D), published("1.0.1"))
        with self.assertRaises(T.Refused):
            T.published_installer(REPO, "1.0.1", C)
        self.use(tag("1.0.1"), published("1.0.1"))
        with self.assertRaises(T.Blind):
            T.published_installer(REPO, "1.0.1", C)

    def test_min_created_refuses_run_older_than_last_build(self):
        self.use(tag("1.0.1"), published("1.0.1"),
                 installer_runs_page([self.matrix_run(50, created=self.AFTER)]),
                 self.all_jobs(50))
        with self.assertRaisesRegex(T.Refused, "no post-publication installer-matrix.yml run"):
            T.published_installer(REPO, "1.0.1", C, min_created=T.instant("2026-12-06T10:10:00Z", "build"))

    def test_command_exits_0_1_2(self):
        out, err = io.StringIO(), io.StringIO()
        self.use(tag("1.0.1"), published("1.0.1"),
                 installer_runs_page([self.matrix_run(50)]),
                 self.all_jobs(50))
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            rc = T.main(["published-installer", "--repository", REPO, "--version", "1.0.1", "--commit", C])
        self.assertEqual(rc, 0)
        self.assertEqual(out.getvalue(), f"published_installer=1.0.1\nrun_id=50\nrun_url=https://github.com/{REPO}/actions/runs/50\n")
        self.use(tag("1.0.1"), published("1.0.1"), installer_runs_page([]))
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            rc = T.main(["published-installer", "--repository", REPO, "--version", "1.0.1"])
        self.assertEqual(rc, 1)
        self.assertIn("no post-publication installer-matrix.yml run", err.getvalue())
        self.use()
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            rc = T.main(["published-installer", "--repository", REPO, "--version", "1.0.1"])
        self.assertEqual(rc, 2)
        self.assertIn("COULD NOT LOOK", err.getvalue())
        # published-installer-plan CLI answers for the shell: dispatch, adopt, passed, refusal (1), blind (2).
        self.use(tag("1.0.1"), published("1.0.1"), installer_runs_page([self.matrix_run(50)]), self.all_jobs(50))
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            rc = T.main(["published-installer-plan", "--repository", REPO, "--version", "1.0.1", "--commit", C])
        self.assertEqual((rc, out.getvalue()), (0, "action=passed\nrun_id=50\nafter_id=0\n"))
        self.use(tag("1.0.1"), published("1.0.1"),
                 installer_runs_page([self.matrix_run(50, status="in_progress", conclusion=None)]))
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            rc = T.main(["published-installer-plan", "--repository", REPO, "--version", "1.0.1", "--commit", C])
        self.assertEqual((rc, out.getvalue()), (0, "action=adopt\nrun_id=50\nafter_id=0\n"))
        self.use(tag("1.0.1"), published("1.0.1"), installer_runs_page([self.matrix_run(50, conclusion="failure")]))
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            rc = T.main(["published-installer-plan", "--repository", REPO, "--version", "1.0.1", "--commit", C])
        self.assertEqual((rc, out.getvalue()), (0, "action=dispatch\nafter_id=50\n"))
        self.use()
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            rc = T.main(["published-installer-plan", "--repository", REPO, "--version", "1.0.1"])
        self.assertEqual(rc, 2)
        self.assertIn("COULD NOT LOOK", err.getvalue())

    def test_real_github_green_run_jobs_fixture(self):
        # Recorded from an olivaresai/olivares green Linux matrix run (synthetic IDs): all five Linux matrix
        # jobs are truncated by GitHub to 100 chars ("linux-installer (<family>, <image>...").
        fixture = json.loads((HERE / "testdata/installer-matrix-jobs-green-linux.json").read_text(encoding="utf-8"))
        linux_names = [j["name"] for j in fixture["jobs"] if j["name"].startswith("linux-installer (")]
        self.assertEqual(len(linux_names), 5)
        self.assertTrue(all(len(n) == 100 and n.endswith("...") for n in linux_names))
        # Verbatim fixture passes all 5 Linux legs (macos-installer was skipped on that PR run).
        T.verify_installer_jobs(REPO, 501, f"https://github.com/{REPO}/actions/runs/501",
                                "1.0.1", "success", fixture["jobs"], require_macos=False)
        # In olivaresai/olivares with macos-installer skipped (verbatim), refusal is strictly for macOS, not Linux.
        self.use(tag("1.0.1"), published("1.0.1"),
                 installer_runs_page([self.matrix_run(501)]),
                 {f"repos/{REPO}/actions/runs/501/jobs?per_page=100&page=1": fixture})
        with self.assertRaisesRegex(T.Refused, "did not pass macos-installer"):
            T.published_installer(REPO, "1.0.1", C)
        # With macos-installer green and GitHub's exact 100-char truncated Linux job names verbatim: green.
        with_macos = copy.deepcopy(fixture)
        for job in with_macos["jobs"]:
            if job["name"] == "macos-installer":
                job["conclusion"] = "success"
        self.use(tag("1.0.1"), published("1.0.1"),
                 installer_runs_page([self.matrix_run(501)]),
                 {f"repos/{REPO}/actions/runs/501/jobs?per_page=100&page=1": with_macos})
        rid, _ = T.published_installer(REPO, "1.0.1", C)
        self.assertEqual(rid, 501)
        # Planted completeness defects on the real fixture: dropping any family or renaming a prefix refuses.
        for fam in T.LINUX_INSTALLER_FAMILIES:
            with self.subTest(drop_family=fam):
                dropped = copy.deepcopy(with_macos)
                dropped["jobs"] = [j for j in dropped["jobs"] if T.linux_installer_family(j["name"]) != fam]
                dropped["total_count"] = len(dropped["jobs"])
                self.use(tag("1.0.1"), published("1.0.1"),
                         installer_runs_page([self.matrix_run(501)]),
                         {f"repos/{REPO}/actions/runs/501/jobs?per_page=100&page=1": dropped})
                with self.assertRaisesRegex(T.Refused, rf"linux-installer \({re.escape(fam)}\)"):
                    T.published_installer(REPO, "1.0.1", C)
        renamed = copy.deepcopy(with_macos)
        for job in renamed["jobs"]:
            if T.linux_installer_family(job["name"]) == "debian":
                job["name"] = job["name"].replace("(debian,", "(debian-extra,", 1)
        self.use(tag("1.0.1"), published("1.0.1"),
                 installer_runs_page([self.matrix_run(501)]),
                 {f"repos/{REPO}/actions/runs/501/jobs?per_page=100&page=1": renamed})
        with self.assertRaisesRegex(T.Refused, r"linux-installer \(debian\)"):
            T.published_installer(REPO, "1.0.1", C)

    def test_real_github_red_run_jobs_fixture_refuses(self):
        # Recorded from an olivaresai/olivares 1.0.0 failed/cancelled run (synthetic IDs; 5 Linux failures + macOS cancelled).
        fixture = json.loads((HERE / "testdata/installer-matrix-jobs-failed-cancelled.json").read_text(encoding="utf-8"))
        self.use(tag("1.0.0"), published("1.0.0"),
                 installer_runs_page([self.matrix_run(502, version="1.0.0", conclusion="cancelled")], version="1.0.0"),
                 {f"repos/{REPO}/actions/runs/502/jobs?per_page=100&page=1": fixture})
        with self.assertRaises(T.Refused) as ctx:
            T.published_installer(REPO, "1.0.0", C)
        msg = str(ctx.exception)
        self.assertIn("502", msg)
        self.assertIn("cancelled", msg)
        self.assertIn("macos-installer: cancelled", msg)
        for fam in T.LINUX_INSTALLER_FAMILIES:
            self.assertIn(f"linux-installer ({fam},", msg)

    @staticmethod
    def _job_block(text, job_name):
        m = re.search(rf"^  {re.escape(job_name)}:\n(.*?)(?=^  [a-zA-Z0-9_-]+:\n|\Z)", text, re.M | re.S)
        assert m, f"job {job_name!r} not found"
        return m.group(1)

    def test_installer_matrix_workflow_job_names_tie_to_reader(self):
        text = (HERE.parent / ".github/workflows/installer-matrix.yml").read_text(encoding="utf-8")
        linux_block = self._job_block(text, "linux-installer")
        macos_block = self._job_block(text, "macos-installer")
        m_linux = re.search(r"^    name: (.+)$", linux_block, re.M)
        m_macos = re.search(r"^    name: (.+)$", macos_block, re.M)
        self.assertIsNotNone(m_linux)
        self.assertIsNotNone(m_macos)
        linux_name = m_linux.group(1).strip()
        self.assertEqual(linux_name, "linux-installer (${{ matrix.family }})")
        self.assertEqual(m_macos.group(1).strip(), "macos-installer")
        families = tuple(re.findall(r"^\s+- family: ([a-z0-9-]+)\s*$", linux_block, re.M))
        self.assertEqual(families, T.LINUX_INSTALLER_FAMILIES)
        for fam in families:
            rendered = linux_name.replace("${{ matrix.family }}", fam)
            self.assertEqual(T.linux_installer_family(rendered), fam)
        for bad in ("linux-installer (debian-extra)", "linux-installer (debian, )", "other (debian)", "linux-installer ()"):
            self.assertNotIn(T.linux_installer_family(bad), T.LINUX_INSTALLER_FAMILIES)

    def test_run_on_tag_testing_another_version_or_missing_title_is_refused(self):
        for label, title in (
            ("other version W on tag X", "installer-matrix (1.0.0)"),
            ("empty release_version", "installer-matrix ()"),
            ("unbound legacy title", "installer-matrix"),
            ("private unsigned candidate", "installer-matrix (1.0.1 candidate)"),
            ("missing display_title", None),
        ):
            with self.subTest(label):
                self.use(tag("1.0.1"), published("1.0.1"),
                         installer_runs_page([self.matrix_run(50, display_title=title)]),
                         self.all_jobs(50))
                with self.assertRaises(T.Refused) as ctx:
                    T.published_installer(REPO, "1.0.1", C)
                msg = str(ctx.exception)
                self.assertIn("no post-publication installer-matrix.yml run bound to version 1.0.1", msg)
                self.assertIn("run 50", msg)

    def test_wrong_version_dispatch_cannot_shadow_the_real_version_run(self):
        # Run 50 tested 1.0.1; a later dispatch 51 on tag 1.0.1 tested 1.0.0. The reader must pick 50, not 51.
        self.use(tag("1.0.1"), published("1.0.1"),
                 installer_runs_page([
                     self.matrix_run(51, version="1.0.1", display_title="installer-matrix (1.0.0)"),
                     self.matrix_run(50, version="1.0.1", display_title="installer-matrix (1.0.1)"),
                 ]),
                 self.all_jobs(50))
        rid, _ = T.published_installer(REPO, "1.0.1", C)
        self.assertEqual(rid, 50)

    def test_real_github_red_run_unbound_title_refuses(self):
        # Synthetic run 502 mirrors a legacy run predating run-name (display_title="installer-matrix") that concluded cancelled.
        self.use(tag("1.0.0"), published("1.0.0"),
                 installer_runs_page([
                     self.matrix_run(502, version="1.0.0", conclusion="cancelled",
                                     display_title="installer-matrix"),
                 ], version="1.0.0"))
        with self.assertRaises(T.Refused) as ctx:
            T.published_installer(REPO, "1.0.0", C)
        msg = str(ctx.exception)
        self.assertIn("502", msg)
        self.assertIn("installer-matrix", msg)
        self.assertIn("completed/cancelled", msg)

    def test_installer_matrix_workflow_binds_run_name_and_protects_release_concurrency(self):
        text = (HERE.parent / ".github/workflows/installer-matrix.yml").read_text(encoding="utf-8")
        m_run_name = re.search(r"^run-name: (.+)$", text, re.M)
        self.assertIsNotNone(m_run_name)
        self.assertEqual(
            m_run_name.group(1).strip(),
            "installer-matrix (${{ github.event.release.tag_name || inputs.release_version || inputs.draft_release }}"
            "${{ github.event.repository.private && inputs.candidate && ' candidate' || '' }})",
        )
        m_conc = re.search(r"^concurrency:\n((?:  .*\n)+)", text, re.M)
        self.assertIsNotNone(m_conc)
        conc = m_conc.group(1)
        self.assertIn("inputs.release_version", conc)
        self.assertIn("  cancel-in-progress: ${{ github.event_name == 'pull_request' }}", conc)
        for job_name in ("linux-installer", "macos-installer"):
            block = self._job_block(text, job_name)
            self.assertIn('"$MATRIX_RELEASE_VERSION" != "$GITHUB_REF_NAME"', block)

    def test_checkouts_name_only_the_release_commit_and_no_job_writes_a_go_cache_outside_a_pull_request(self):
        matrix = (HERE.parent / ".github/workflows/installer-matrix.yml").read_text(encoding="utf-8")
        for job_name in ("linux-installer", "macos-installer"):
            block = self._job_block(matrix, job_name)
            steps = re.findall(r"(      - (?:uses|name): .*?)(?=\n      - |\Z)", block, re.S)
            checkouts = [i for i, step in enumerate(steps) if step.startswith("      - uses: actions/checkout@")]
            self.assertEqual(len(checkouts), 1, job_name)
            checkout = steps[checkouts[0]]
            # The checkout names no ref: it is the workflow's own commit (a pull request's merge ref, a dispatch's or a
            # release's commit). A draft qualification fetches the tags with it and moves to the release's own commit
            # only in the next step, once that commit is the commit of this repository's tag of the release: a ref the
            # leg was handed never runs as given. Never a tag name and never a pull request's head.
            self.assertEqual(re.findall(r"^          ref: (.+)$", checkout, re.M), [], job_name)
            self.assertIn("          fetch-tags: ${{ inputs.draft_release != '' }}\n", checkout, job_name)
            # The step directly after the checkout proves the commit before any checked-out script runs.
            guard = steps[checkouts[0] + 1]
            self.assertIn("      - name: the draft legs run the release's own commit\n", guard, job_name)
            self.assertIn("        if: inputs.draft_release != ''\n", guard, job_name)
            self.assertIn("          DRAFT_COMMIT: ${{ inputs.draft_commit }}\n", guard, job_name)
            self.assertIn("          DRAFT_RELEASE: ${{ inputs.draft_release }}\n", guard, job_name)
            self.assertIn('if [[ ! "$DRAFT_COMMIT" =~ ^[0-9a-f]{40}$ ]]; then', guard, job_name)
            self.assertIn('tagged="$(git rev-parse -q --verify "refs/tags/${DRAFT_RELEASE}^{commit}" || true)"', guard, job_name)
            self.assertIn('if [[ "$tagged" != "$DRAFT_COMMIT" ]]; then', guard, job_name)
            self.assertLess(guard.index('if [[ "$tagged" != "$DRAFT_COMMIT" ]]; then'),
                            guard.index('git checkout --quiet --detach "$DRAFT_COMMIT"'), job_name)
            self.assertIn('head="$(git rev-parse HEAD)"', guard, job_name)
            self.assertIn('if [[ "$head" != "$DRAFT_COMMIT" ]]; then', guard, job_name)
            self.assertEqual(guard.count("exit 1"), 4, job_name)
            for setup_go in re.findall(r"(      - uses: actions/setup-go@.*?)(?=\n      - |\Z)", block, re.S):
                m_if = re.search(r"^        if: (.+)$", setup_go, re.M)
                m_cache = re.search(r"^          cache: (.+)$", setup_go, re.M)
                cond = m_if.group(1).strip() if m_if else ""
                cache = m_cache.group(1).strip() if m_cache else ""
                self.assertTrue(
                    cond == "github.event_name == 'pull_request'"
                    or "github.event_name == 'pull_request'" in cache,
                    f"{job_name}: setup-go may write cache outside pull_request (if={cond!r}, cache={cache!r})",
                )
        release = (HERE.parent / ".github/workflows/release.yml").read_text(encoding="utf-8")
        for job_name in ("promote-latest", "mirror-dockerhub", "mirror-preprod", "publish-homebrew", "qualify-published-installer"):
            block = self._job_block(release, job_name)
            checkouts = re.findall(r"(      - uses: actions/checkout@.*?)(?=\n      - |\Z)", block, re.S)
            self.assertEqual(len(checkouts), 1, job_name)
            self.assertIsNone(re.search(r"^          ref:", checkouts[0], re.M), job_name)


class Command(Base):
    def main(self, *argv):
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            rc = T.main(list(argv))
        return rc, out.getvalue(), err.getvalue()

    def test_a_stage_for_the_workflow_outputs(self):
        self.use(run(7), tag("1.0.1"))
        rc, out, _ = self.main("stage", "--repository", REPO, "--event", "workflow_run", "--run-id", "7")
        self.assertEqual((rc, out), (0, f"stage=qualify\nversion=1.0.1\ncommit={C}\n"))

    def test_a_finished_run_that_starts_nothing_is_a_green_none(self):
        self.use(run(7, conclusion="failure"), tag("1.0.1"))
        rc, out, err = self.main("stage", "--repository", REPO, "--event", "workflow_run", "--run-id", "7")
        self.assertEqual((rc, out), (0, "stage=none\n"))
        self.assertIn("train stops", err)

    def test_a_refused_dispatch_is_red(self):
        self.use(tag("1.0.1"))
        rc, out, _ = self.main("stage", "--repository", REPO, "--event", "workflow_dispatch", "--stage", "qualify",
                               "--version", "1.0.1", "--confirm", "yes")
        self.assertEqual((rc, out), (1, "stage=none\n"))

    def test_other_events_start_nothing(self):
        self.use()
        rc, out, _ = self.main("stage", "--repository", REPO, "--event", "push")
        self.assertEqual((rc, out), (1, "stage=none\n"))

    def test_could_not_look_is_exit_2(self):
        self.use()
        rc, out, err = self.main("stage", "--repository", REPO, "--event", "workflow_run", "--run-id", "7")
        self.assertEqual((rc, out), (2, ""))
        self.assertIn("COULD NOT LOOK", err)

    def test_publication_answers_for_the_shell(self):
        self.use(releases_page([]), runs_page("release.yml", []))
        rc, out, _ = self.main("publication", "--repository", REPO, "--version", "1.0.1", "--commit", C)
        self.assertEqual((rc, out), (0, "request=yes\n"))
        self.use(tag("1.0.1"), releases_page([rel("1.0.1")]), runs_page("release.yml", []))
        rc, out, err = self.main("publication", "--repository", REPO, "--version", "1.0.1", "--commit", C)
        self.assertEqual((rc, out), (0, "request=published\n"))
        self.assertIn("already published", err)
        self.use(releases_page([]), runs_page("release.yml", [rel_run(4, "1.0.2", "push", "in_progress", None)]))
        rc, out, _ = self.main("publication", "--repository", REPO, "--version", "1.0.1", "--commit", C)
        self.assertEqual((rc, out), (1, ""))

    def test_docs_answers_for_the_shell(self):
        self.use(published("1.0.1"), runs_page("publish-packages.yml", [pkg()]), runs_page("docs-site-deploy.yml", []))
        rc, out, _ = self.main("docs", "--repository", REPO, "--version", "1.0.1", "--commit", C)
        self.assertEqual((rc, out), (0, "request=yes\n"))
        self.use(published("1.0.1"), runs_page("publish-packages.yml", []), runs_page("docs-site-deploy.yml", []))
        rc, out, err = self.main("docs", "--repository", REPO, "--version", "1.0.1", "--commit", C)
        self.assertEqual((rc, out), (1, ""))
        self.assertIn("not verified", err)

    def test_the_guards_answer_for_the_shell(self):
        self.use(releases_page([rel("1.0.1"), rel("1.0.0")]))
        self.assertEqual(self.main("latest", "--repository", REPO, "--version", "1.0.1")[:2], (0, "latest=1.0.1\n"))
        self.assertEqual(self.main("latest", "--repository", REPO, "--version", "1.0.0")[:2], (1, ""))
        self.assertEqual(self.main("unpublished", "--repository", REPO, "--version", "1.0.2")[:2], (0, "unpublished=1.0.2\n"))
        self.assertEqual(self.main("unpublished", "--repository", REPO, "--version", "1.0.1")[:2], (1, ""))
        self.use(tag("1.0.1"), published("1.0.1"), runs_page("release.yml", [built()]),
                 runs_page("release-train.yml", [train_run(9)]), installer_runs_page([]),
                 drafts(9, "release-train-draft-1.0.1"))
        rc, out, err = self.main("qualified", "--repository", REPO, "--version", "1.0.1", "--commit", C)
        self.assertEqual((rc, out), (0, "qualified=1.0.1\n"))
        self.assertIn("release-train run 9", err)
        self.use(tag("1.0.1"), published("1.0.1"), runs_page("release.yml", [built()]),
                 runs_page("release-train.yml", []),
                 installer_runs_page([matrix_run_item(50)]),
                 matrix_jobs_page(50))
        rc, out, err = self.main("qualified", "--repository", REPO, "--version", "1.0.1", "--commit", C)
        self.assertEqual((rc, out), (0, "qualified=1.0.1\n"))
        self.assertIn("installer-matrix run 50", err)
        rc, out, _ = self.main("qualified", "--repository", REPO, "--version", "1.0.1", "--commit", D)
        self.assertEqual((rc, out), (1, ""))
        self.use(tag("1.0.1"), published("1.0.1"), runs_page("release.yml", [built()]),
                 runs_page("release-train.yml", []), installer_runs_page([]))
        self.assertEqual(self.main("qualified", "--repository", REPO, "--version", "1.0.1")[:2], (1, ""))
        self.use(tag("1.0.1"), published("1.0.1"), runs_page("release.yml", [built()]),
                 runs_page("release-train.yml", []))
        rc, out, err = self.main("qualified", "--repository", REPO, "--version", "1.0.1")
        self.assertEqual((rc, out), (2, ""))
        self.assertIn("COULD NOT LOOK", err)
        self.use(releases_page([rel("1.0.0")]))
        self.assertEqual(self.main("newer", "--repository", REPO, "--version", "1.0.1")[:2], (0, "newer=1.0.1\n"))
        self.assertEqual(self.main("newer", "--repository", REPO, "--version", "1.0.0")[:2], (1, ""))
        self.use()
        for guard in ("latest", "qualified", "newer", "unpublished"):
            with self.subTest(guard=guard):
                rc, out, err = self.main(guard, "--repository", REPO, "--version", "1.0.1")
                self.assertEqual((rc, out), (2, ""))
                self.assertIn("COULD NOT LOOK", err)

    def test_packages_environment_from_the_workflows_json(self):
        import json
        self.use(rulesets(ruleset()))
        rc, out, _ = self.main("packages-environment", "--repository", REPO, "--environment-json", json.dumps(TRAIN_ENV),
                               "--policies-json", json.dumps(TRAIN_POLICIES))
        self.assertEqual(rc, 0)
        self.assertIn("release tags", out)
        rc, _, _ = self.main("packages-environment", "--repository", REPO, "--environment-json", "{", "--policies-json", "{}")
        self.assertEqual(rc, 2)


if __name__ == "__main__":
    unittest.main()
