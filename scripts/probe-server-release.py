#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Fail-closed probe for the public olivares-server release of a given version.

Classifies whether olivaresai/olivares-server has a published release for
VERSION carrying SHA256SUMS-server and the two x86_64 appliance RPMs:

  present        Published non-draft release with all five required assets
                 (exit 0, server_rpms=true). The caller downloads the assets
                 and verifies SHA256SUMS-server with cosign against
                 olivares-server's appliance-image.yml@refs/tags/<version>.
  absent         The repository is reachable (HTTP 200) and no release for
                 VERSION exists yet (exit 0, server_rpms=false).
  draft          A draft release for VERSION exists, not yet published
                 (exit 0, server_rpms=false).
  refused        A published release for VERSION exists, but its metadata or
                 asset inventory is incomplete or inconsistent (exit 1).
  could-not-look Network error, 401/403/429/5xx, unreachable repository, or
                 malformed JSON (exit 2). Never treated as absent.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import sys
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

_SCRIPT_DIR = str(Path(__file__).resolve().parent)
if _SCRIPT_DIR not in sys.path:
    sys.path.insert(0, _SCRIPT_DIR)

from package_repository_lib import (
    APPLIANCE_BASE_PACKAGE,
    APPLIANCE_POLICY_PACKAGE,
    inventory_asset_name,
)


VERSION_RE = re.compile(r"^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$")
REPO_RE = re.compile(r"^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$")
DEFAULT_REPO = "olivaresai/olivares-server"
DEFAULT_API_BASE = "https://api.github.com"
MAX_RELEASE_PAGES = 50


class RefusedError(Exception):
    """Published release exists but violates the expected contract (exit 1)."""


class CouldNotLookError(Exception):
    """API or transport could not be read reliably (exit 2)."""


class _NoRedirectHandler(urllib.request.HTTPRedirectHandler):
    """Never follow HTTP 3xx redirects; raise HTTPError so every 3xx fails closed."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def required_server_assets(version: str) -> tuple[str, ...]:
    return (
        "SHA256SUMS-server",
        "SHA256SUMS-server.sig",
        "SHA256SUMS-server.pem",
        inventory_asset_name(version, "amd64", "rpm", APPLIANCE_BASE_PACKAGE),
        inventory_asset_name(version, "noarch", "rpm", APPLIANCE_POLICY_PACKAGE),
    )


def _validate_api_base(api_base: str, *, allow_local_http: bool) -> str:
    parsed = urllib.parse.urlparse(api_base)
    if parsed.scheme == "https" and parsed.netloc:
        return api_base.rstrip("/")
    if allow_local_http and parsed.scheme == "http" and parsed.hostname in ("127.0.0.1", "localhost", "::1"):
        return api_base.rstrip("/")
    raise CouldNotLookError(f"unsupported API base URL: {api_base!r}")


def http_get_json(url: str, *, token: str = "", timeout: int = 30) -> tuple[int, object, dict[str, str]]:
    headers = {
        "Accept": "application/vnd.github+json",
        "X-GitHub-Api-Version": "2022-11-28",
        "User-Agent": "olivares-package-publish-probe",
    }
    if token:
        headers["Authorization"] = f"Bearer {token}"
    request = urllib.request.Request(url, method="GET", headers=headers)
    opener = urllib.request.build_opener(_NoRedirectHandler())
    resp_headers: dict[str, str] = {}
    try:
        with opener.open(request, timeout=timeout) as response:
            status = int(response.status)
            resp_headers = {k.lower(): v for k, v in response.headers.items()}
            raw = response.read()
    except urllib.error.HTTPError as exc:
        status = int(exc.code)
        if exc.headers is not None:
            resp_headers = {k.lower(): v for k, v in exc.headers.items()}
        raw = exc.read() if exc.fp is not None else b""
    except (urllib.error.URLError, TimeoutError, OSError) as exc:
        raise CouldNotLookError(f"request failed for {url}: {exc}") from None

    if 300 <= status < 400:
        raise CouldNotLookError(f"refusing HTTP {status} redirect from {url}")
    if not raw or not raw.strip():
        if status == 200:
            raise CouldNotLookError(f"empty HTTP 200 response from {url}")
        return status, {}, resp_headers
    try:
        return status, json.loads(raw.decode("utf-8")), resp_headers
    except (UnicodeError, json.JSONDecodeError):
        if status == 200:
            raise CouldNotLookError(f"malformed JSON from {url} (HTTP {status})") from None
        return status, {"raw": raw[:200].decode("utf-8", "replace")}, resp_headers


def _has_next_page(link_header: str) -> bool:
    for part in link_header.split(","):
        if re.search(r';\s*rel="next"(?:\s*;|\s*$)', part.strip()):
            return True
    return False


def _verify_release_binds_repo(
    body: dict[str, object],
    repo: str,
    *,
    expected_tag: str | None = None,
) -> None:
    """Prove a release payload belongs to REPO (and EXPECTED_TAG when given), else fail closed."""
    api_url = body.get("url")
    html_url = body.get("html_url")
    if not isinstance(api_url, str) or not re.fullmatch(
        rf"https://api\.github\.com/repos/{re.escape(repo)}/releases/[0-9]+",
        api_url,
        flags=re.IGNORECASE,
    ):
        raise CouldNotLookError(
            f"release payload url {api_url!r} does not bind repository {repo!r}"
        )
    if not isinstance(html_url, str) or not re.fullmatch(
        rf"https://github\.com/{re.escape(repo)}/releases/tag/[^/?#]+",
        html_url,
        flags=re.IGNORECASE,
    ):
        raise CouldNotLookError(
            f"release payload html_url {html_url!r} does not bind repository {repo!r}"
        )
    if expected_tag is not None:
        tag_name = body.get("tag_name")
        if tag_name != expected_tag:
            raise CouldNotLookError(
                f"{repo} release payload tag_name is {tag_name!r}, expected {expected_tag!r}"
            )
        draft = body.get("draft")
        if draft is not True and draft is not False:
            raise CouldNotLookError(f"{repo} release {expected_tag} has non-boolean draft field: {draft!r}")
        if draft is False:
            expected_html_prefix = f"https://github.com/{repo.lower()}/releases/tag/"
            if not html_url.lower().startswith(expected_html_prefix) or html_url[len(expected_html_prefix):] != expected_tag:
                raise CouldNotLookError(
                    f"published release html_url {html_url!r} does not bind {repo} tag {expected_tag!r}"
                )


def _call_get(get, url: str) -> tuple[int, object, dict[str, str]]:
    res = get(url)
    if len(res) == 2:
        status, body = res
        return int(status), body, {}
    status, body, headers = res
    return int(status), body, {str(k).lower(): str(v) for k, v in (headers or {}).items()}


def probe_server_release(
    version: str,
    *,
    repo: str = DEFAULT_REPO,
    api_base: str = DEFAULT_API_BASE,
    token: str = "",
    allow_local_http: bool = False,
    fetcher=None,
) -> dict[str, object]:
    if not VERSION_RE.fullmatch(version):
        raise CouldNotLookError(f"version must be bare MAJOR.MINOR.PATCH, got {version!r}")
    if not REPO_RE.fullmatch(repo):
        raise CouldNotLookError(f"invalid repository name: {repo!r}")
    base = _validate_api_base(api_base, allow_local_http=allow_local_http)
    get = fetcher if fetcher is not None else (lambda url: http_get_json(url, token=token))

    tag_url = f"{base}/repos/{repo}/releases/tags/{urllib.parse.quote(version, safe='')}"
    status, body, _ = _call_get(get, tag_url)

    if status == 200:
        if not isinstance(body, dict):
            raise CouldNotLookError(f"unexpected non-object release payload from {tag_url}")
        _verify_release_binds_repo(body, repo, expected_tag=version)
        draft = body.get("draft")
        if draft is True:
            return {
                "state": "draft",
                "server_rpms": False,
                "repo": repo,
                "version": version,
                "reason": (
                    f"{repo} release {version} is a draft, not published; "
                    "Server appliance RPMs are not in yet"
                ),
            }
        if body.get("prerelease") is True:
            raise RefusedError(f"{repo} release {version} is marked prerelease")
        published_at = body.get("published_at")
        if not isinstance(published_at, str) or not published_at.strip():
            raise RefusedError(f"{repo} published release {version} has no published_at timestamp")
        assets_raw = body.get("assets")
        if not isinstance(assets_raw, list):
            raise CouldNotLookError(f"{repo} release {version} has non-list assets field")
        asset_names = {
            str(entry.get("name") or "")
            for entry in assets_raw
            if isinstance(entry, dict)
        }
        missing = [name for name in required_server_assets(version) if name not in asset_names]
        if missing:
            raise RefusedError(
                f"published {repo} release {version} is missing required asset(s): {', '.join(missing)}"
            )
        return {
            "state": "present",
            "server_rpms": True,
            "repo": repo,
            "version": version,
            "reason": (
                f"{repo} release {version} is published with SHA256SUMS-server "
                "and both x86_64 appliance RPMs"
            ),
        }

    if status == 404:
        # GitHub returns 404 for an absent tag, a draft release, and an unreadable repository alike.
        # Verify the repository itself answers 200 with exact identity before treating 404 as absent or draft.
        repo_url = f"{base}/repos/{repo}"
        repo_status, repo_body, _ = _call_get(get, repo_url)
        if repo_status != 200 or not isinstance(repo_body, dict):
            raise CouldNotLookError(
                f"could not verify repository {repo} after 404 on tag {version} (HTTP {repo_status})"
            )
        full_name = str(repo_body.get("full_name") or "")
        if full_name.lower() != repo.lower():
            raise CouldNotLookError(
                f"repository probe returned full_name={full_name!r}, expected {repo!r}"
            )
        repo_api_url = str(repo_body.get("url") or "")
        repo_html_url = str(repo_body.get("html_url") or "")
        if repo_api_url.lower() != f"https://api.github.com/repos/{repo.lower()}":
            raise CouldNotLookError(
                f"repository probe returned url={repo_api_url!r}, expected {repo!r}"
            )
        if repo_html_url.lower() != f"https://github.com/{repo.lower()}":
            raise CouldNotLookError(
                f"repository probe returned html_url={repo_html_url!r}, expected {repo!r}"
            )
        page = 1
        while True:
            list_url = f"{base}/repos/{repo}/releases?per_page=100&page={page}"
            list_status, list_body, list_headers = _call_get(get, list_url)
            if list_status != 200 or not isinstance(list_body, list):
                raise CouldNotLookError(
                    f"could not list releases of {repo} page {page} after 404 on tag {version} (HTTP {list_status})"
                )
            for item in list_body:
                if not isinstance(item, dict):
                    raise CouldNotLookError(f"unexpected non-object release row in {list_url}")
                _verify_release_binds_repo(item, repo)
                if item.get("tag_name") != version:
                    continue
                if item.get("draft") is True:
                    return {
                        "state": "draft",
                        "server_rpms": False,
                        "repo": repo,
                        "version": version,
                        "reason": (
                            f"{repo} release {version} is a draft, not published; "
                            "Server appliance RPMs are not in yet"
                        ),
                    }
                raise CouldNotLookError(
                    f"{repo} release {version} appeared non-draft in /releases after 404 on /releases/tags/{version}"
                )
            has_next = len(list_body) == 100 or _has_next_page(list_headers.get("link", ""))
            if not has_next:
                break
            if page >= MAX_RELEASE_PAGES:
                raise CouldNotLookError(f"exceeded {MAX_RELEASE_PAGES} pages listing releases for {repo}")
            page += 1
        return {
            "state": "absent",
            "server_rpms": False,
            "repo": repo,
            "version": version,
            "reason": (
                f"{repo} release {version} does not exist yet; "
                "Server appliance RPMs are not in yet"
            ),
        }

    raise CouldNotLookError(f"GitHub answered HTTP {status} for {tag_url}; refusing to treat as absent")


def write_github_output(path: Path, result: dict[str, object]) -> None:
    lines = [
        f"server_state={result['state']}",
        f"server_rpms={'true' if result['server_rpms'] else 'false'}",
        f"server_reason={result['reason']}",
    ]
    with path.open("a", encoding="utf-8") as handle:
        for line in lines:
            handle.write(line + "\n")


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--version", required=True, help="Bare MAJOR.MINOR.PATCH release version.")
    parser.add_argument("--repo", default=DEFAULT_REPO, help=f"Server repository (default: {DEFAULT_REPO}).")
    parser.add_argument("--api-base", default=DEFAULT_API_BASE, help=f"GitHub API base URL (default: {DEFAULT_API_BASE}).")
    parser.add_argument("--allow-local-http", action="store_true", help="Allow loopback http:// API base for offline tests.")
    parser.add_argument("--github-output", type=Path, default=None, help="Append outputs for GitHub Actions.")
    parser.add_argument("--json-out", type=Path, default=None, help="Write JSON probe verdict to this path.")
    parser.add_argument("--step-summary", type=Path, default=None, help="Append a human-readable summary line.")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    token = os.environ.get("GH_TOKEN", "")
    try:
        result = probe_server_release(
            args.version,
            repo=args.repo,
            api_base=args.api_base,
            token=token,
            allow_local_http=args.allow_local_http,
        )
    except RefusedError as exc:
        print(f"probe-server-release: REFUSED — {exc}", file=sys.stderr)
        return 1
    except CouldNotLookError as exc:
        print(f"probe-server-release: COULD NOT LOOK — {exc}", file=sys.stderr)
        return 2

    if args.github_output is not None:
        write_github_output(args.github_output, result)
    if args.json_out is not None:
        args.json_out.write_text(json.dumps(result, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    if args.step_summary is not None:
        with args.step_summary.open("a", encoding="utf-8") as handle:
            if result["server_rpms"]:
                handle.write(
                    f"- Server appliance RPMs (`{args.repo}` `{args.version}`): **included** "
                    "(published release found; cosign signature and digests verified next).\n"
                )
            else:
                handle.write(
                    f"- Server appliance RPMs (`{args.repo}` `{args.version}`): **not in yet** "
                    f"(`{result['state']}` — {result['reason']}). Publishing the Community packages with "
                    "`olivares-appliance-selinux` built for their `olivares-selinux`; run `publish-packages` for "
                    f"`{args.version}` again after the Server release is published to add `olivares-appliance-base`.\n"
                )
    print(f"probe-server-release: {str(result['state']).upper()} — {result['reason']}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
