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
import hashlib
import importlib.util
import io
from pathlib import Path
import re
import tempfile
import unittest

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
        self.use(tag("1.0.1"), published("1.0.1"))
        self.assertEqual(T.decide_dispatch(REPO, "qualify", "1.0.1", "train qualify 1.0.1"), ("qualify", "1.0.1", C))
        self.assertEqual(T.decide_dispatch(REPO, "packages", "1.0.1", "train packages 1.0.1"), ("packages", "1.0.1", C))
        for stage, version, confirm in (("qualify", "1.0.1", "train qualify 1.0.2"), ("qualify", "1.0.1", ""),
                                        ("publish", "1.0.1", "train publish 1.0.1"), ("verify", "v1.0.1", "train verify v1.0.1")):
            with self.subTest(stage=stage, confirm=confirm):
                with self.assertRaises(T.Refused):
                    T.decide_dispatch(REPO, stage, version, confirm)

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
        for latest in ("1.0.1", "1.0.2", "1.1.0", "2.0.0"):
            with self.subTest(latest=latest):
                self.use(releases_page([rel(latest), rel("1.0.0")]), runs_page("release.yml", []))
                with self.assertRaisesRegex(T.Refused, "not newer"):
                    T.publication(REPO, "1.0.1", C)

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


class Qualified(Base):
    """The «latest» surfaces used to move in phase 1, before the draft was installed anywhere and before the
    approval. Now they move only once the train installed this draft on every supported system after its last
    build (`qualified`), and phase 2 publishes only above the latest published release (`newer`)."""

    def answer(self, builds, trains, *extra):
        self.use(runs_page("release.yml", builds), runs_page("release-train.yml", trains), *extra)
        return T.qualified(REPO, "1.0.1")

    def test_a_qualification_after_the_last_build(self):
        self.assertEqual(self.answer([built()], [train_run(9)], drafts(9, "release-train-draft-1.0.1")), 9)
        self.assertEqual(self.answer([built()], [train_run(8), train_run(9)], drafts(8), drafts(9, "release-train-draft-1.0.1")), 9)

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
                with self.assertRaisesRegex(T.Refused, "not installed on every supported system"):
                    self.answer([built()], trains, extra)

    def test_a_rebuild_after_the_qualification_needs_a_new_one(self):
        # A re-run of phase 1 keeps its id and replaces the draft; the qualification of the old draft is not this one.
        for builds in ([built(updated="2026-12-06T10:00:00Z")],
                       [built(3, updated="2026-12-06T10:00:00Z"), built(4)],
                       [built(3), built(4, updated="2026-12-06T10:00:00Z")]):
            with self.subTest(builds=builds):
                with self.assertRaises(T.Refused):
                    self.answer(builds, [train_run(9)], drafts(9, "release-train-draft-1.0.1"))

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
                ("a train run without a time", [built()], [train_run(9, "yesterday")], {}),
                ("a train run without an id", [built()], [train_run(True)], {}),
                ("its artifacts unanswered", [built()], [train_run(9)], {}),
                ("its artifacts not a listing", [built()], [train_run(9)], unreadable)):
            with self.subTest(name):
                with self.assertRaises(T.Blind):
                    self.answer(builds, trains, extra)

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

    def draft(self, tamper=None, size_off=0, draft=True, extra=()):
        blobs = {name: f"bytes of {name}".encode() for name in self.NAMES}
        sums = "".join(f"{hashlib.sha256(b).hexdigest()}  {n}\n" for n, b in blobs.items())
        if tamper:
            blobs[tamper] = b"changed after signing"
        blobs.update({"checksums.txt": sums.encode(), "checksums.txt.sig": b"sig", "checksums.txt.pem": b"pem"})
        assets, answers = [], {}
        for i, (name, data) in enumerate(blobs.items(), start=100):
            assets.append({"id": i, "name": name, "size": len(data) + (size_off if name == self.NAMES[0] else 0)})
            answers[f"repos/{REPO}/releases/assets/{i}"] = data
        answers.update(releases_page([rel("1.0.1", draft=draft, assets=assets), *extra]))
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

    def test_a_published_release_is_not_a_draft_to_qualify(self):
        with self.assertRaisesRegex(T.Refused, "not a draft"):
            self.fetch(self.draft(draft=False))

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
        self.use(runs_page("release.yml", [built()]), runs_page("release-train.yml", [train_run(9)]),
                 drafts(9, "release-train-draft-1.0.1"))
        rc, out, err = self.main("qualified", "--repository", REPO, "--version", "1.0.1")
        self.assertEqual((rc, out), (0, "qualified=1.0.1\n"))
        self.assertIn("release-train run 9", err)
        self.use(runs_page("release.yml", [built()]), runs_page("release-train.yml", []))
        self.assertEqual(self.main("qualified", "--repository", REPO, "--version", "1.0.1")[:2], (1, ""))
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
