#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Unit tests for public Community nightly version computation, skip-when-unchanged, and 14-nightly retention."""

from __future__ import annotations

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import nightly_release as nr


class NightlyVersionComputationTests(unittest.TestCase):
    def test_next_patch_from_release_version(self):
        version, tag = nr.compute_nightly_version("# comment\n\n1.0.0\n", [], "20261207")
        self.assertEqual(version, "1.0.1-nightly.20261207.1")
        self.assertEqual(tag, "v1.0.1-nightly.20261207.1")

        version2, tag2 = nr.compute_nightly_version("1.0.1\n", [], "20261207")
        self.assertEqual(version2, "1.0.2-nightly.20261207.1")
        self.assertEqual(tag2, "v1.0.2-nightly.20261207.1")

    def test_increments_sequence_number_numerically_for_same_day(self):
        existing = [
            "1.0.0",
            "v1.0.1-nightly.20261206.4",
            "v1.0.1-nightly.20261207.1",
            "v1.0.1-nightly.20261207.2",
            "v1.0.1-nightly.20261207.9",
            "v1.0.1-nightly.20261207.10",
        ]
        version, tag = nr.compute_nightly_version("1.0.0\n", existing, "20261207")
        self.assertEqual(version, "1.0.1-nightly.20261207.11")
        self.assertEqual(tag, "v1.0.1-nightly.20261207.11")

    def test_resets_sequence_number_on_new_utc_day(self):
        existing = [
            "v1.0.1-nightly.20261207.1",
            "v1.0.1-nightly.20261207.2",
        ]
        version, tag = nr.compute_nightly_version("1.0.0\n", existing, "20261208")
        self.assertEqual(version, "1.0.1-nightly.20261208.1")
        self.assertEqual(tag, "v1.0.1-nightly.20261208.1")

    def test_rejects_invalid_release_version_and_dates(self):
        for bad in ("", "v1.0.0\n", "1.0\n", "1.0.0\n1.0.1\n", "1.0.0-rc.1\n"):
            with self.subTest(release_version=bad):
                with self.assertRaises(ValueError):
                    nr.compute_nightly_version(bad, [], "20261207")
        for bad_date in ("2026127", "20261301", "20260230", "2026-12-07"):
            with self.subTest(utc_date=bad_date):
                with self.assertRaises(ValueError):
                    nr.compute_nightly_version("1.0.0\n", [], bad_date)


class NightlySkipWhenUnchangedTests(unittest.TestCase):
    def _git(self, repo: Path, *args: str) -> str:
        env = dict(
            os.environ,
            GIT_AUTHOR_NAME="Test User",
            GIT_AUTHOR_EMAIL="test@example.invalid",
            GIT_COMMITTER_NAME="Test User",
            GIT_COMMITTER_EMAIL="test@example.invalid",
        )
        proc = subprocess.run(
            ["git", "-C", str(repo), *args],
            capture_output=True,
            text=True,
            check=True,
            env=env,
        )
        return proc.stdout.strip()

    def test_skip_when_zero_commits_and_release_when_new_commit_lands(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            self._git(repo, "init", "-b", "main")
            (repo / "RELEASE-VERSION").write_text("1.0.0\n", encoding="utf-8")
            self._git(repo, "add", "RELEASE-VERSION")
            self._git(repo, "commit", "-m", "initial release version")

            # First run: no prior nightly tag -> should release .1
            first = nr.plan_nightly(repo, utc_date="20261207")
            self.assertTrue(first["should_release"])
            self.assertEqual(first["version"], "1.0.1-nightly.20261207.1")
            self.assertEqual(first["tag"], "v1.0.1-nightly.20261207.1")

            # Tag HEAD with the published nightly.
            self._git(repo, "tag", first["tag"])

            # Second run with 0 new commits -> skip cleanly!
            skipped = nr.plan_nightly(repo, utc_date="20261207")
            self.assertFalse(skipped["should_release"])
            self.assertEqual(skipped["new_commits"], 0)
            self.assertIn("no new commits since last nightly", skipped["reason"])
            self.assertEqual(skipped["latest_tag"], "v1.0.1-nightly.20261207.1")

            # Forced dispatch still computes .2 even with 0 new commits.
            forced = nr.plan_nightly(repo, utc_date="20261207", force=True)
            self.assertTrue(forced["should_release"])
            self.assertEqual(forced["version"], "1.0.1-nightly.20261207.2")

            # Land a new commit -> should release .2 automatically.
            (repo / "CHANGELOG.md").write_text("fix\n", encoding="utf-8")
            self._git(repo, "add", "CHANGELOG.md")
            self._git(repo, "commit", "-m", "land patch")

            after_commit = nr.plan_nightly(repo, utc_date="20261207")
            self.assertTrue(after_commit["should_release"])
            self.assertEqual(after_commit["new_commits"], 1)
            self.assertEqual(after_commit["version"], "1.0.1-nightly.20261207.2")
            self.assertEqual(after_commit["tag"], "v1.0.1-nightly.20261207.2")

            # Verify --github-output formatting via CLI entrypoint.
            out_file = repo / "github_output.txt"
            rc = nr.main(["plan", "--repo-root", str(repo), "--utc-date", "20261207", "--github-output", str(out_file)])
            self.assertEqual(rc, 0)
            written = dict(line.split("=", 1) for line in out_file.read_text(encoding="utf-8").splitlines())
            self.assertEqual(written["should_release"], "true")
            self.assertEqual(written["tag"], "v1.0.1-nightly.20261207.2")


class NightlyRetentionRegexGuardTests(unittest.TestCase):
    def test_strict_regex_accepts_only_nightly_tags(self):
        valid = [
            "v1.0.1-nightly.20261207.1",
            "v1.0.1-nightly.20261207.14",
            "v2.10.3-nightly.20270101.99",
        ]
        for tag in valid:
            with self.subTest(valid=tag):
                self.assertTrue(nr.is_nightly_tag(tag))

        # Stable releases, RC tags, malformed nightly tags, and injection strings must NEVER match.
        protected = [
            "1.0.0",
            "1.0.1",
            "v1.0.0",
            "v1.0.1",
            "0.10",
            "1.0.1-nightly.20261207.1",  # missing leading v
            "v1.0.1-rc.1",
            "v1.0.1-nightly.20261207",
            "v1.0.1-nightly.2026120.1",
            "v1.0.1-nightly.20261207.1-extra",
            "v1.0.1-nightly.20261207.1\n1.0.0",
            "prefix-v1.0.1-nightly.20261207.1",
            "latest",
            "nightly",
            "chart-v0.1.0",
        ]
        for tag in protected:
            with self.subTest(protected=tag):
                self.assertFalse(nr.is_nightly_tag(tag))

    def test_retention_keeps_14_newest_nightlies_and_never_touches_stable_or_draft(self):
        releases = [
            # Stable releases (must NEVER be deleted!)
            {"id": 1, "tag_name": "1.0.0", "prerelease": False, "draft": False, "published_at": "2026-12-05T00:00:00Z"},
            {"id": 2, "tag_name": "1.0.1", "prerelease": False, "draft": False, "published_at": "2026-12-10T00:00:00Z"},
            {"id": 3, "tag_name": "v1.0.0", "prerelease": False, "draft": False, "published_at": "2026-12-01T00:00:00Z"},
            # Non-prerelease or draft with nightly-like tag (must NEVER be deleted!)
            {"id": 4, "tag_name": "v1.0.1-nightly.20261101.1", "prerelease": False, "draft": False, "published_at": "2026-11-01T00:00:00Z"},
            {"id": 5, "tag_name": "v1.0.1-nightly.20261102.1", "prerelease": True, "draft": True, "published_at": "2026-11-02T00:00:00Z"},
            # Non-nightly prerelease (must NEVER be deleted!)
            {"id": 6, "tag_name": "1.0.1-rc.1", "prerelease": True, "draft": False, "published_at": "2026-11-03T00:00:00Z"},
        ]
        # Add 18 valid nightly prereleases across multiple days/sequences in shuffled order.
        expected_ordered = []
        for day in range(1, 10):
            for seq in (1, 2):
                tag = f"v1.0.1-nightly.202612{day:02d}.{seq}"
                expected_ordered.append(tag)
                releases.append({
                    "id": 100 + day * 10 + seq,
                    "tag_name": tag,
                    "prerelease": True,
                    "draft": False,
                    "published_at": f"2026-12-{day:02d}T{seq:02d}:00:00Z",
                })
        # Reverse order to verify semantic/date sorting rather than input order.
        releases.reverse()

        kept, to_delete = nr.select_releases_to_prune(releases, keep=14)
        self.assertEqual(len(kept), 14)
        self.assertEqual(len(to_delete), 4)

        expected_newest_first = list(reversed(expected_ordered))
        self.assertEqual([r["tag_name"] for r in kept], expected_newest_first[:14])
        self.assertEqual([r["tag_name"] for r in to_delete], expected_newest_first[14:])

        # Verify no stable, draft, or non-prerelease item appears anywhere in kept or to_delete.
        deleted_tags = {r["tag_name"] for r in to_delete}
        for safe_tag in ("1.0.0", "1.0.1", "v1.0.0", "1.0.1-rc.1", "v1.0.1-nightly.20261101.1", "v1.0.1-nightly.20261102.1"):
            self.assertNotIn(safe_tag, deleted_tags)

    def test_retention_keeps_all_when_at_or_under_14(self):
        releases = [
            {"id": i, "tag_name": f"v1.0.1-nightly.202612{i:02d}.1", "prerelease": True, "draft": False}
            for i in range(1, 15)
        ]
        kept, to_delete = nr.select_releases_to_prune(releases, keep=14)
        self.assertEqual(len(kept), 14)
        self.assertEqual(to_delete, [])

    def test_orphan_tag_pruning_never_deletes_stable_or_kept_tags(self):
        all_tags = ["1.0.0", "1.0.1", "v1.0.0", "1.0.1-rc.1"] + [
            f"v1.0.1-nightly.202612{i:02d}.1" for i in range(1, 18)
        ]
        kept = {f"v1.0.1-nightly.202612{i:02d}.1" for i in range(4, 18)}
        pruned = nr.select_orphan_nightly_tags_to_prune(all_tags, kept, keep=14)
        self.assertEqual(
            pruned,
            [
                "v1.0.1-nightly.20261203.1",
                "v1.0.1-nightly.20261202.1",
                "v1.0.1-nightly.20261201.1",
            ],
        )

    def test_cli_select_prune_json_output(self):
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp) / "releases.json"
            releases = [
                {"id": 1, "tag_name": "1.0.0", "prerelease": False, "draft": False},
            ] + [
                {"id": 10 + i, "tag_name": f"v1.0.1-nightly.202612{i:02d}.1", "prerelease": True, "draft": False}
                for i in range(1, 17)
            ]
            p.write_text(json.dumps(releases), encoding="utf-8")
            proc = subprocess.run(
                [sys.executable, "-I", str(Path(__file__).resolve().parent / "nightly_release.py"),
                 "select-prune", "--releases-file", str(p), "--keep", "14"],
                capture_output=True,
                text=True,
                check=True,
            )
            data = json.loads(proc.stdout)
            self.assertEqual(len(data["kept_tags"]), 14)
            self.assertEqual(
                [r["tag_name"] for r in data["delete_releases"]],
                ["v1.0.1-nightly.20261202.1", "v1.0.1-nightly.20261201.1"],
            )

    def test_cli_select_prune_protects_draft_non_prerelease_and_rolling_nightly_tags(self):
        with tempfile.TemporaryDirectory() as tmp:
            rel_path = Path(tmp) / "releases.json"
            tags_path = Path(tmp) / "tags.txt"
            releases = [
                {"id": 1, "tag_name": "1.0.0", "prerelease": False, "draft": False},
                {"id": 2, "tag_name": "nightly", "prerelease": True, "draft": False},
                {"id": 3, "tag_name": "v1.0.1-nightly.20261201.2", "prerelease": False, "draft": False},
                {"id": 4, "tag_name": "v1.0.1-nightly.20261201.3", "prerelease": True, "draft": True},
            ] + [
                {"id": 10 + i, "tag_name": f"v1.0.1-nightly.202612{i:02d}.1", "prerelease": True, "draft": False}
                for i in range(1, 17)
            ]
            all_tags = [
                "1.0.0",
                "nightly",
                "v1.0.1-nightly.20261201.2",  # non-prerelease release tag -> must be protected
                "v1.0.1-nightly.20261201.3",  # draft release tag -> must be protected
                "v1.0.1-nightly.20261115.1",  # true orphan tag (no release) -> pruned
            ] + [f"v1.0.1-nightly.202612{i:02d}.1" for i in range(1, 17)]
            rel_path.write_text(json.dumps(releases), encoding="utf-8")
            tags_path.write_text("\n".join(all_tags) + "\n", encoding="utf-8")
            proc = subprocess.run(
                [
                    sys.executable,
                    "-I",
                    str(Path(__file__).resolve().parent / "nightly_release.py"),
                    "select-prune",
                    "--releases-file",
                    str(rel_path),
                    "--tags-file",
                    str(tags_path),
                    "--keep",
                    "14",
                ],
                capture_output=True,
                text=True,
                check=True,
            )
            data = json.loads(proc.stdout)
            self.assertEqual(
                [r["tag_name"] for r in data["delete_releases"]],
                ["v1.0.1-nightly.20261202.1", "v1.0.1-nightly.20261201.1"],
            )
            self.assertEqual(data["delete_orphan_tags"], ["v1.0.1-nightly.20261115.1"])
            for protected in ("nightly", "1.0.0", "v1.0.1-nightly.20261201.2", "v1.0.1-nightly.20261201.3"):
                self.assertNotIn(protected, data["delete_orphan_tags"])
                self.assertNotIn(protected, [r["tag_name"] for r in data["delete_releases"]])


class NightlyKeyAndLdflagsScriptTests(unittest.TestCase):
    def test_check_release_pubkey_nightly_domain_separation(self):
        script = str(Path(__file__).resolve().parent / "check-release-pubkey.sh")
        # Three distinct 32-byte base64-std test public keys.
        lic = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
        ota = "AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI="
        nightly = "AwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwM="

        def run(env_extra: dict[str, str], *args: str) -> subprocess.CompletedProcess[str]:
            env = {k: v for k, v in os.environ.items() if not k.startswith("OLIVARES_")}
            env.update(env_extra)
            return subprocess.run(["sh", script, *args], env=env, capture_output=True, text=True, check=False)

        # Without --require-nightly, unset nightly key stays backward compatible.
        self.assertEqual(run({"OLIVARES_LICENSE_PUBKEY": lic, "OLIVARES_OTA_PUBKEY": ota}).returncode, 0)
        # With --require-nightly, unset or empty nightly key fails closed.
        self.assertEqual(
            run({"OLIVARES_LICENSE_PUBKEY": lic, "OLIVARES_OTA_PUBKEY": ota}, "--require-nightly").returncode,
            1,
        )
        # Three distinct valid keys pass both with and without --require-nightly.
        ok_env = {
            "OLIVARES_LICENSE_PUBKEY": lic,
            "OLIVARES_OTA_PUBKEY": ota,
            "OLIVARES_NIGHTLY_OTA_PUBKEY": nightly,
        }
        self.assertEqual(run(ok_env).returncode, 0)
        self.assertEqual(run(ok_env, "--require-nightly").returncode, 0)
        # Nightly key equal to stable OTA key or license key is refused.
        for bad_nightly in (ota, lic, "not-valid-base64!"):
            res = run(
                {
                    "OLIVARES_LICENSE_PUBKEY": lic,
                    "OLIVARES_OTA_PUBKEY": ota,
                    "OLIVARES_NIGHTLY_OTA_PUBKEY": bad_nightly,
                },
                "--require-nightly",
            )
            self.assertEqual(res.returncode, 1, f"expected refusal for nightly={bad_nightly!r}")

    def test_build_ldflags_check_version_admits_next_patch_nightly(self):
        repo_root = Path(__file__).resolve().parent.parent
        canon = nr.next_patch_version(nr.read_release_version(repo_root))
        script = str(repo_root / "scripts/build-ldflags.sh")
        for ver, want in (
            (f"{canon}-nightly.20261207.1", 0),
            (f"{canon}-nightly.20261207.12", 0),
            (f"{canon}-nightly.20261207.0", 2),
            (f"{canon}-nightly.20261207.01", 2),
            ("9.9.9-nightly.20261207.1", 2),
        ):
            with self.subTest(ver=ver):
                rc = subprocess.run(["sh", script, "--check-version", ver], capture_output=True, text=True).returncode
                self.assertEqual(rc, want)


if __name__ == "__main__":
    unittest.main()
