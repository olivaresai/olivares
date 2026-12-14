#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Compute public Community nightly prerelease versions, skip-if-unchanged checks, and 14-nightly retention pruning."""

from __future__ import annotations

import argparse
from datetime import datetime, timezone
import json
from pathlib import Path
import re
import subprocess
import sys
from typing import Any

# Bare MAJOR.MINOR.PATCH in RELEASE-VERSION (major 1..24, no leading zeroes).
RELEASE_VERSION_RE = re.compile(r"^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$")

# Tag prefix convention: nightly tags carry a leading "v" (v<next_patch>-nightly.<YYYYMMDD>.<N>)
# matching core/release.NightlyTagPrefix and keeping them disjoint from release.yml's bare
# MAJOR.MINOR.PATCH stable tag filter. The rolling OTA feed tag ("nightly") is always protected.
NIGHTLY_TAG_PREFIX = "v"
NIGHTLY_FEED_TAG = "nightly"

# Strict retention guard regex: ONLY v<M>.<m>.<p>-nightly.<YYYYMMDD>.<N> tags can ever be matched
# or pruned. Stable releases (e.g. 1.0.0, v1.0.0, 1.0.1), RC tags, and the rolling "nightly" feed
# tag can never match this pattern.
NIGHTLY_TAG_GUARD_RE = re.compile(r"^v[0-9]+\.[0-9]+\.[0-9]+-nightly\.[0-9]{8}\.[0-9]+$")
NIGHTLY_TAG_PARSE_RE = re.compile(r"^v([0-9]+)\.([0-9]+)\.([0-9]+)-nightly\.([0-9]{8})\.([0-9]+)$")

DEFAULT_KEEP_NIGHTLIES = 14


def parse_release_version(raw: str) -> tuple[int, int, int]:
    """Parse RELEASE-VERSION content into (major, minor, patch)."""
    lines = [
        line.strip()
        for line in raw.splitlines()
        if line.strip() and not line.lstrip().startswith("#")
    ]
    if len(lines) != 1:
        raise ValueError(f"RELEASE-VERSION must contain exactly one version line, found {len(lines)}")
    match = RELEASE_VERSION_RE.fullmatch(lines[0])
    if not match:
        raise ValueError(f"RELEASE-VERSION value {lines[0]!r} must be MAJOR.MINOR.PATCH")
    return int(match.group(1)), int(match.group(2)), int(match.group(3))


def read_release_version(repo_root: Path) -> tuple[int, int, int]:
    """Read and parse RELEASE-VERSION from the repository root."""
    path = repo_root / "RELEASE-VERSION"
    return parse_release_version(path.read_text(encoding="utf-8"))


def next_patch_version(base: tuple[int, int, int]) -> str:
    """Compute next patch core MAJOR.MINOR.(PATCH+1) from RELEASE-VERSION."""
    major, minor, patch = base
    return f"{major}.{minor}.{patch + 1}"


def is_nightly_tag(tag: str) -> bool:
    """Return True iff tag strictly matches the nightly prerelease tag pattern."""
    return isinstance(tag, str) and NIGHTLY_TAG_GUARD_RE.fullmatch(tag) is not None


def parse_nightly_tag(tag: str) -> tuple[int, int, int, int, int] | None:
    """Parse a nightly tag into a comparable tuple (major, minor, patch, yyyymmdd, seq), or None."""
    if not is_nightly_tag(tag):
        return None
    match = NIGHTLY_TAG_PARSE_RE.fullmatch(tag)
    if not match:
        return None
    return (
        int(match.group(1)),
        int(match.group(2)),
        int(match.group(3)),
        int(match.group(4)),
        int(match.group(5)),
    )


def validate_utc_date(utc_date: str) -> str:
    """Validate YYYYMMDD as a real calendar date."""
    if not re.fullmatch(r"[0-9]{8}", utc_date):
        raise ValueError(f"utc_date {utc_date!r} must be YYYYMMDD")
    parsed = datetime.strptime(utc_date, "%Y%m%d")
    if parsed.strftime("%Y%m%d") != utc_date:
        raise ValueError(f"utc_date {utc_date!r} is not a valid calendar date")
    return utc_date


def latest_nightly_tag(existing_tags: list[str]) -> str | None:
    """Return the highest nightly tag ordered by semantic version, date, and sequence number."""
    candidates: list[tuple[tuple[int, int, int, int, int], str]] = []
    for tag in existing_tags:
        key = parse_nightly_tag(tag)
        if key is not None:
            candidates.append((key, tag))
    if not candidates:
        return None
    candidates.sort(key=lambda item: item[0])
    return candidates[-1][1]


def compute_nightly_version(
    release_version_text: str,
    existing_tags: list[str],
    utc_date: str,
) -> tuple[str, str]:
    """Compute (<next_patch>-nightly.<YYYYMMDD>.<N>, v<next_patch>-nightly.<YYYYMMDD>.<N>)."""
    validate_utc_date(utc_date)
    base = parse_release_version(release_version_text)
    next_patch = next_patch_version(base)
    prefix = f"{NIGHTLY_TAG_PREFIX}{next_patch}-nightly.{utc_date}."
    max_seq = 0
    for tag in existing_tags:
        if not tag.startswith(prefix) or not is_nightly_tag(tag):
            continue
        parsed = parse_nightly_tag(tag)
        if parsed is not None and parsed[4] > max_seq:
            max_seq = parsed[4]
    seq = max_seq + 1
    version = f"{next_patch}-nightly.{utc_date}.{seq}"
    tag = f"{NIGHTLY_TAG_PREFIX}{version}"
    if not is_nightly_tag(tag):
        raise ValueError(f"computed tag {tag!r} failed nightly tag validation")
    return version, tag


def _run_git(repo_root: Path, *args: str, env_extra: dict[str, str] | None = None) -> str:
    env = None
    if env_extra:
        import os

        env = dict(os.environ)
        env.update(env_extra)
    proc = subprocess.run(
        ["git", "-C", str(repo_root), *args],
        capture_output=True,
        text=True,
        check=False,
        env=env,
    )
    if proc.returncode != 0:
        raise RuntimeError(f"git {' '.join(args)} failed (exit {proc.returncode}): {proc.stderr.strip()}")
    return proc.stdout.strip()


def plan_nightly(
    repo_root: Path,
    utc_date: str | None = None,
    force: bool = False,
) -> dict[str, Any]:
    """Inspect HEAD and existing v*-nightly.* tags and decide whether to publish a nightly."""
    if utc_date is None:
        utc_date = datetime.now(timezone.utc).strftime("%Y%m%d")
    else:
        validate_utc_date(utc_date)

    release_version_text = (repo_root / "RELEASE-VERSION").read_text(encoding="utf-8")
    head_sha = _run_git(repo_root, "rev-parse", "HEAD")
    short_commit = _run_git(repo_root, "rev-parse", "--short=12", "HEAD")
    commit_date = _run_git(
        repo_root,
        "show",
        "-s",
        "--format=%cd",
        "--date=format-local:%Y-%m-%dT%H:%M:%SZ",
        "HEAD",
        env_extra={"TZ": "UTC0"},
    )
    raw_tags = _run_git(repo_root, "tag", "-l", "v*-nightly.*")
    existing_tags = [line.strip() for line in raw_tags.splitlines() if line.strip()]
    latest = latest_nightly_tag(existing_tags)

    new_commits: int | None = None
    if latest is not None:
        count_raw = _run_git(repo_root, "rev-list", "--count", f"{latest}..HEAD")
        new_commits = int(count_raw)
        if new_commits == 0 and not force:
            return {
                "should_release": False,
                "reason": f"no new commits since last nightly ({latest})",
                "latest_tag": latest,
                "new_commits": 0,
                "version": "",
                "tag": "",
                "commit": head_sha,
                "short_commit": short_commit,
                "commit_date": commit_date,
            }

    version, tag = compute_nightly_version(release_version_text, existing_tags, utc_date)
    reason = (
        f"forced nightly build for {tag}"
        if force and new_commits == 0
        else (
            f"{new_commits} new commit(s) since {latest}"
            if latest is not None
            else f"first nightly release ({tag})"
        )
    )
    return {
        "should_release": True,
        "reason": reason,
        "latest_tag": latest or "",
        "new_commits": -1 if new_commits is None else new_commits,
        "version": version,
        "tag": tag,
        "commit": head_sha,
        "short_commit": short_commit,
        "commit_date": commit_date,
    }


def select_releases_to_prune(
    releases: list[dict[str, Any]],
    keep: int = DEFAULT_KEEP_NIGHTLIES,
) -> tuple[list[dict[str, Any]], list[dict[str, Any]]]:
    """Select older v*-nightly.* prereleases to delete, keeping the newest `keep` nightlies.

    Only non-draft prereleases whose tag_name strictly matches NIGHTLY_TAG_GUARD_RE are
    considered. Stable releases, drafts, and non-matching tags are never returned in delete.
    """
    if keep < 1:
        raise ValueError(f"keep must be >= 1, got {keep}")

    nightly_entries: list[tuple[tuple[tuple[int, int, int, int, int], str, int], dict[str, Any]]] = []
    for rel in releases:
        if not isinstance(rel, dict):
            continue
        if rel.get("prerelease") is not True or rel.get("draft") is not False:
            continue
        tag = rel.get("tag_name")
        if not isinstance(tag, str) or not is_nightly_tag(tag):
            continue
        key = parse_nightly_tag(tag)
        if key is None:
            continue
        timestamp = str(rel.get("published_at") or rel.get("created_at") or "")
        rel_id = int(rel.get("id") or 0)
        nightly_entries.append(((key, timestamp, rel_id), rel))

    # Sort newest-first so nightly_entries[:keep] are retained.
    nightly_entries.sort(key=lambda item: item[0], reverse=True)
    kept = [item[1] for item in nightly_entries[:keep]]
    to_delete = [item[1] for item in nightly_entries[keep:]]

    # Defense-in-depth fail-closed check before returning any deletion candidate.
    for rel in to_delete:
        tag = rel.get("tag_name", "")
        if rel.get("prerelease") is not True or rel.get("draft") is not False or not is_nightly_tag(tag):
            raise RuntimeError(f"refusing to select non-nightly release for deletion: {tag!r}")
    return kept, to_delete


def select_orphan_nightly_tags_to_prune(
    all_tags: list[str],
    kept_tags: set[str],
    keep: int = DEFAULT_KEEP_NIGHTLIES,
) -> list[str]:
    """Select orphaned v*-nightly.* tags outside the newest `keep` nightly tags and `kept_tags`."""
    if keep < 1:
        raise ValueError(f"keep must be >= 1, got {keep}")
    nightly_tags: list[tuple[tuple[int, int, int, int, int], str]] = []
    for tag in all_tags:
        if not is_nightly_tag(tag):
            continue
        key = parse_nightly_tag(tag)
        if key is not None:
            nightly_tags.append((key, tag))
    nightly_tags.sort(key=lambda item: item[0], reverse=True)
    protected = set(kept_tags) | {NIGHTLY_FEED_TAG} | {tag for _, tag in nightly_tags[:keep]}
    prune = [tag for _, tag in nightly_tags[keep:] if tag not in protected]
    for tag in prune:
        if tag == NIGHTLY_FEED_TAG or not is_nightly_tag(tag):
            raise RuntimeError(f"refusing to select non-nightly tag for deletion: {tag!r}")
    return prune


def _write_github_output(path: Path, data: dict[str, Any]) -> None:
    lines = []
    for key in ("should_release", "reason", "latest_tag", "new_commits", "version", "tag", "commit", "short_commit", "commit_date"):
        val = data[key]
        if isinstance(val, bool):
            text = "true" if val else "false"
        else:
            text = str(val)
        if "\n" in text or "\r" in text:
            raise ValueError(f"output {key!r} contains newline characters")
        lines.append(f"{key}={text}")
    with path.open("a", encoding="utf-8") as handle:
        handle.write("\n".join(lines) + "\n")


def _cmd_plan(args: argparse.Namespace) -> int:
    result = plan_nightly(Path(args.repo_root), utc_date=args.utc_date, force=args.force)
    if args.github_output:
        _write_github_output(Path(args.github_output), result)
    if args.json:
        print(json.dumps(result, sort_keys=True))
    else:
        print(result["reason"])
    return 0


def _cmd_select_prune(args: argparse.Namespace) -> int:
    if args.releases_file == "-":
        raw = sys.stdin.read()
    else:
        raw = Path(args.releases_file).read_text(encoding="utf-8")
    releases = json.loads(raw)
    if not isinstance(releases, list):
        raise ValueError("releases JSON must be a list")
    kept, to_delete = select_releases_to_prune(releases, keep=args.keep)
    kept_tags = [str(r["tag_name"]) for r in kept]
    delete_tags = [str(r["tag_name"]) for r in to_delete]
    # Protect every tag belonging to ANY existing release (including drafts, non-prereleases,
    # stable releases, and the rolling `nightly` feed release) except releases explicitly
    # selected for deletion as older nightly prereleases.
    all_release_tags = {
        str(r["tag_name"])
        for r in releases
        if isinstance(r, dict) and isinstance(r.get("tag_name"), str) and r["tag_name"]
    }
    protected_tags = (all_release_tags - set(delete_tags)) | set(kept_tags) | {NIGHTLY_FEED_TAG}
    orphan_tags: list[str] = []
    if args.tags_file:
        all_tags = [
            line.strip()
            for line in Path(args.tags_file).read_text(encoding="utf-8").splitlines()
            if line.strip()
        ]
        orphan_tags = select_orphan_nightly_tags_to_prune(all_tags, protected_tags, keep=args.keep)
        # Exclude tags already scheduled via release deletion so each is handled once.
        orphan_tags = [t for t in orphan_tags if t not in set(delete_tags)]

    payload = {
        "keep": args.keep,
        "kept_tags": kept_tags,
        "delete_releases": [
            {"id": r.get("id"), "tag_name": r["tag_name"]} for r in to_delete
        ],
        "delete_orphan_tags": orphan_tags,
    }
    print(json.dumps(payload, indent=2, sort_keys=True))
    return 0


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)

    plan_p = sub.add_parser("plan", help="Decide whether to publish a nightly and compute its version.")
    plan_p.add_argument("--repo-root", default=".", help="Repository root containing RELEASE-VERSION and .git.")
    plan_p.add_argument("--utc-date", default=None, help="Override UTC date (YYYYMMDD) for testing.")
    plan_p.add_argument("--force", action="store_true", help="Publish even when 0 new commits landed since last nightly.")
    plan_p.add_argument("--github-output", default="", help="Append GitHub Actions outputs to this file.")
    plan_p.add_argument("--json", action="store_true", help="Print plan result as JSON.")
    plan_p.set_defaults(func=_cmd_plan)

    prune_p = sub.add_parser("select-prune", help="Select older v*-nightly.* prereleases/tags beyond retention.")
    prune_p.add_argument("--releases-file", default="-", help="JSON file of GitHub releases or '-' for stdin.")
    prune_p.add_argument("--tags-file", default="", help="Optional newline-delimited list of git tags.")
    prune_p.add_argument("--keep", type=int, default=DEFAULT_KEEP_NIGHTLIES, help="Number of newest nightlies to keep.")
    prune_p.set_defaults(func=_cmd_select_prune)

    args = parser.parse_args(argv)
    return args.func(args)


if __name__ == "__main__":
    sys.exit(main())
