#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""End-to-end state battery for Server release probing and multi-run package publication.

Covers all eight channel states offline using recorded public GitHub API responses
(scripts/testdata/server-release-probe/) and the repository's real signing,
rendering, verification, and R2 test-double scripts:
  1. Server release present and good
  2. Server release absent
  3. Server release draft
  4. Server release present with bad signature (and incomplete published release)
  5. Server release present under another signing identity
  6. Could not look (network failure, 5xx, 403/401/429, unreadable repo, bad JSON)
  7. Second run after Server release (reuses Run-1 signed RPMs; adds only missing Server RPMs)
  8. Second run repeated (Run 3 -> no-op; zero R2 writes) + downgrade refusal
The indexes of each release also keep the one before it, across the runs of one release and the next.
"""

from __future__ import annotations

import copy
import gzip
import hashlib
import http.server
import json
import os
import re
import shutil
import socket
import subprocess
import sys
import tarfile
import tempfile
import threading
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parent.parent
SCRIPTS = ROOT / "scripts"
FIXTURES = SCRIPTS / "testdata" / "server-release-probe"
PROBE = SCRIPTS / "probe-server-release.py"
INSPECT = SCRIPTS / "inspect-package-channel.py"


def load_recorded(name: str) -> dict[str, object]:
    return json.loads((FIXTURES / name).read_text(encoding="utf-8"))


class LoopbackAPIServer:
    """Thread-backed loopback HTTP server serving recorded GitHub API JSON responses."""

    def __init__(self, routes: dict[str, tuple]) -> None:
        self.routes = routes
        self.requests: list[str] = []

        parent = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self) -> None:  # noqa: N802
                parent.requests.append(self.path)
                entry = parent.routes.get(self.path)
                if entry is None:
                    entry = parent.routes.get(self.path.split("?", 1)[0])
                if entry is None:
                    self.send_response(404)
                    self.send_header("Content-Type", "application/json")
                    self.end_headers()
                    self.wfile.write(b'{"message":"Not Found","status":"404"}')
                    return
                if len(entry) == 3:
                    status, payload, extra_headers = entry
                else:
                    status, payload = entry
                    extra_headers = {}
                if isinstance(payload, (dict, list)):
                    raw = json.dumps(payload).encode("utf-8")
                    ctype = "application/json"
                elif isinstance(payload, str):
                    raw = payload.encode("utf-8")
                    ctype = "text/plain"
                else:
                    raw = payload
                    ctype = "application/octet-stream"
                self.send_response(status)
                self.send_header("Content-Type", ctype)
                self.send_header("Content-Length", str(len(raw)))
                for hk, hv in extra_headers.items():
                    self.send_header(hk, hv)
                self.end_headers()
                self.wfile.write(raw)

            def log_message(self, format: str, *args: object) -> None:  # noqa: A002
                return

        self._server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.base_url = f"http://127.0.0.1:{self._server.server_port}"
        self._thread = threading.Thread(target=self._server.serve_forever, daemon=True)

    def __enter__(self) -> "LoopbackAPIServer":
        self._thread.start()
        return self

    def __exit__(self, *exc: object) -> None:
        self._server.shutdown()
        self._server.server_close()


class LoopbackDirectoryServer:
    """Loopback HTTP server serving a live R2 bucket directory + folder page objects (with optional fault/redirect)."""

    def __init__(
        self,
        directory: Path,
        *,
        pages: dict[str, bytes] | None = None,
        fault_status: int | None = None,
        fault_headers: dict[str, str] | None = None,
        redirects: dict[str, tuple[int, str]] | None = None,
    ) -> None:
        self.directory = directory
        self.pages = dict(pages or {})
        self.fault_status = fault_status
        self.fault_headers = dict(fault_headers or {})
        self.redirects = dict(redirects or {})
        parent = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self) -> None:  # noqa: N802
                if parent.fault_status is not None:
                    self.send_response(parent.fault_status)
                    for hk, hv in parent.fault_headers.items():
                        self.send_header(hk, hv)
                    self.end_headers()
                    self.wfile.write(b"injected error")
                    return
                rel = self.path.split("?", 1)[0].lstrip("/")
                if rel in parent.redirects:
                    code, loc = parent.redirects[rel]
                    self.send_response(code)
                    self.send_header("Location", loc)
                    self.end_headers()
                    self.wfile.write(b"redirect")
                    return
                if rel in parent.pages:
                    data = parent.pages[rel]
                    self.send_response(200)
                    self.send_header("Content-Type", "text/html; charset=utf-8")
                    self.send_header("Content-Length", str(len(data)))
                    self.end_headers()
                    self.wfile.write(data)
                    return
                target = (parent.directory / rel).resolve()
                root = parent.directory.resolve()
                if root != target and root not in target.parents:
                    self.send_response(403)
                    self.end_headers()
                    return
                if not target.is_file():
                    self.send_response(404)
                    self.end_headers()
                    return
                data = target.read_bytes()
                self.send_response(200)
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)

            def log_message(self, format: str, *args: object) -> None:  # noqa: A002
                return

        self._server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.base_url = f"http://127.0.0.1:{self._server.server_port}"
        self._thread = threading.Thread(target=self._server.serve_forever, daemon=True)

    def __enter__(self) -> "LoopbackDirectoryServer":
        self._thread.start()
        return self

    def __exit__(self, *exc: object) -> None:
        self._server.shutdown()
        self._server.server_close()


def make_present_release_from_recorded(version: str) -> dict[str, object]:
    """Start from the recorded real 1.0.0 GitHub release payload and attach the required 1.0.1+ assets."""
    recorded = copy.deepcopy(load_recorded("release_tag_1_0_0_200.json")["body"])
    assert isinstance(recorded, dict)
    recorded["tag_name"] = version
    recorded["html_url"] = f"https://github.com/olivaresai/olivares-server/releases/tag/{version}"
    recorded["draft"] = False
    recorded["prerelease"] = False
    assets = list(recorded.get("assets") or [])
    existing_names = {a.get("name") for a in assets if isinstance(a, dict)}
    for needed in (
        "SHA256SUMS-server",
        "SHA256SUMS-server.sig",
        "SHA256SUMS-server.pem",
        f"olivares-appliance-base_{version}_linux_amd64.rpm",
        f"olivares-appliance-selinux_{version}_linux_noarch.rpm",
    ):
        if needed not in existing_names:
            assets.append({"name": needed})
    recorded["assets"] = assets
    return recorded


def run_probe(version: str, api_base: str, extra: list[str] | None = None) -> subprocess.CompletedProcess[str]:
    cmd = [
        sys.executable,
        "-I",
        str(PROBE),
        "--version",
        version,
        "--api-base",
        api_base,
        "--allow-local-http",
        *(extra or []),
    ]
    return subprocess.run(cmd, capture_output=True, text=True, check=False, timeout=30)


class ProbeServerReleaseTests(unittest.TestCase):
    def setUp(self) -> None:
        self.repo_200 = load_recorded("repo_200.json")
        self.repo_404 = load_recorded("repo_404.json")
        self.tag_100_200 = load_recorded("release_tag_1_0_0_200.json")
        self.tag_404 = load_recorded("release_tag_404.json")
        self.list_200 = load_recorded("releases_list_200.json")

    def test_state_1_present_and_good(self) -> None:
        payload = make_present_release_from_recorded("1.0.1")
        with tempfile.TemporaryDirectory() as tmp:
            gh_out = Path(tmp) / "github_output"
            summary = Path(tmp) / "summary.md"
            routes = {"/repos/olivaresai/olivares-server/releases/tags/1.0.1": (200, payload)}
            with LoopbackAPIServer(routes) as srv:
                res = run_probe(
                    "1.0.1",
                    srv.base_url,
                    ["--github-output", str(gh_out), "--step-summary", str(summary)],
                )
            self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
            self.assertIn("PRESENT", res.stdout)
            out_text = gh_out.read_text(encoding="utf-8")
            self.assertIn("server_state=present\n", out_text)
            self.assertIn("server_rpms=true\n", out_text)
            self.assertIn("**included**", summary.read_text(encoding="utf-8"))

    def test_state_2_absent(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            gh_out = Path(tmp) / "github_output"
            summary = Path(tmp) / "summary.md"
            routes = {
                "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (404, self.tag_404["body"]),
                "/repos/olivaresai/olivares-server": (200, self.repo_200["body"]),
                "/repos/olivaresai/olivares-server/releases": (200, self.list_200["body"]),
            }
            with LoopbackAPIServer(routes) as srv:
                res = run_probe(
                    "1.0.1",
                    srv.base_url,
                    ["--github-output", str(gh_out), "--step-summary", str(summary)],
                )
            self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
            self.assertIn("ABSENT", res.stdout)
            self.assertIn("Server appliance RPMs are not in yet", res.stdout)
            out_text = gh_out.read_text(encoding="utf-8")
            self.assertIn("server_state=absent\n", out_text)
            self.assertIn("server_rpms=false\n", out_text)
            self.assertIn("**not in yet**", summary.read_text(encoding="utf-8"))

    def test_state_3_draft_direct_and_via_list(self) -> None:
        # (a) Direct tag endpoint returns 200 with draft=True (and non-null published_at, matching GitHub).
        draft_payload = make_present_release_from_recorded("1.0.1")
        draft_payload["draft"] = True
        with LoopbackAPIServer({"/repos/olivaresai/olivares-server/releases/tags/1.0.1": (200, draft_payload)}) as srv:
            res = run_probe("1.0.1", srv.base_url)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertIn("DRAFT", res.stdout)
        self.assertIn("not in yet", res.stdout)

        # (b) Real GitHub behavior: /releases/tags/<tag> returns 404 while /releases list exposes draft=True.
        list_with_draft = [draft_payload, *copy.deepcopy(self.list_200["body"])]
        routes = {
            "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (404, self.tag_404["body"]),
            "/repos/olivaresai/olivares-server": (200, self.repo_200["body"]),
            "/repos/olivaresai/olivares-server/releases": (200, list_with_draft),
        }
        with tempfile.TemporaryDirectory() as tmp:
            gh_out = Path(tmp) / "github_output"
            with LoopbackAPIServer(routes) as srv:
                res = run_probe("1.0.1", srv.base_url, ["--github-output", str(gh_out)])
            self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
            self.assertIn("DRAFT", res.stdout)
            out_text = gh_out.read_text(encoding="utf-8")
            self.assertIn("server_state=draft\n", out_text)
            self.assertIn("server_rpms=false\n", out_text)

    def test_state_4_published_release_missing_required_assets_is_refused(self) -> None:
        # Recorded real 1.0.0 release lacks the two appliance RPMs: a published release missing required
        # assets MUST refuse (exit 1), never read as absent.
        routes = {"/repos/olivaresai/olivares-server/releases/tags/1.0.0": (200, self.tag_100_200["body"])}
        with LoopbackAPIServer(routes) as srv:
            res = run_probe("1.0.0", srv.base_url)
        self.assertEqual(res.returncode, 1, res.stdout + res.stderr)
        self.assertIn("REFUSED", res.stderr)
        self.assertIn("missing required asset", res.stderr)

    def test_state_4_and_5_cosign_bad_signature_and_wrong_identity_refuse(self) -> None:
        # Exercise the workflow's exact scripts/cosign-verified.sh wrapper with a hermetic
        # cosign test double whose SHA-256 is registered in a temp copy of assert-cosign-binary.sh.
        with tempfile.TemporaryDirectory() as tmp:
            t = Path(tmp)
            fake_bin = t / "bin"
            fake_scripts = t / "repo" / "scripts"
            fake_bin.mkdir()
            fake_scripts.mkdir(parents=True)
            shutil.copyfile(SCRIPTS / "cosign-verified.sh", fake_scripts / "cosign-verified.sh")
            shutil.copyfile(SCRIPTS / "assert-cosign-binary.sh", fake_scripts / "assert-cosign-binary.sh")
            fake_cosign = fake_bin / "cosign"
            fake_cosign.write_text(
                "#!/usr/bin/env python3\n"
                "import sys\n"
                "args = sys.argv[1:]\n"
                "if args == ['version']:\n"
                "    print('GitVersion:    v2.6.4')\n"
                "    raise SystemExit(0)\n"
                "def arg(flag): return args[args.index(flag) + 1]\n"
                "cert = open(arg('--certificate')).read().strip()\n"
                "sig = open(arg('--signature')).read().strip()\n"
                "want_id = arg('--certificate-identity')\n"
                "want_iss = arg('--certificate-oidc-issuer')\n"
                "if cert != f'{want_id}|{want_iss}':\n"
                "    sys.stderr.write(f'certificate identity mismatch: {cert}\\n')\n"
                "    raise SystemExit(1)\n"
                "if sig != 'VALID-SIG':\n"
                "    sys.stderr.write('invalid signature\\n')\n"
                "    raise SystemExit(1)\n"
                "print('Verified OK')\n",
                encoding="utf-8",
            )
            fake_cosign.chmod(0o755)
            stub_sha = hashlib.sha256(fake_cosign.read_bytes()).hexdigest()
            assert_script = fake_scripts / "assert-cosign-binary.sh"
            patched = re.sub(
                r"(read -r -d '' APPROVED_DIGESTS <<'DIGESTS' \|\| true\n).*?(DIGESTS\n)",
                lambda m: m.group(1) + f"{stub_sha}  cosign-linux-amd64\n" + m.group(2),
                assert_script.read_text(encoding="utf-8"),
                flags=re.S,
            )
            assert_script.write_text(patched, encoding="utf-8")

            blob = t / "SHA256SUMS-server"
            blob.write_text("0" * 64 + "  olivares-appliance-base_1.0.1_linux_amd64.rpm\n", encoding="utf-8")
            good_id = "https://github.com/olivaresai/olivares-server/.github/workflows/appliance-image.yml@refs/tags/1.0.1"
            good_iss = "https://token.actions.githubusercontent.com"
            cert = t / "SHA256SUMS-server.pem"
            sig = t / "SHA256SUMS-server.sig"
            cosign_env = dict(os.environ, OLIVARES_COSIGN_BIN=str(fake_cosign))

            def verify() -> subprocess.CompletedProcess[str]:
                return subprocess.run(
                    [
                        "bash",
                        str(fake_scripts / "cosign-verified.sh"),
                        "verify-blob",
                        "--certificate",
                        str(cert),
                        "--signature",
                        str(sig),
                        "--certificate-identity",
                        good_id,
                        "--certificate-oidc-issuer",
                        good_iss,
                        str(blob),
                    ],
                    env=cosign_env,
                    capture_output=True,
                    text=True,
                    check=False,
                )

            # Positive control: good signature + exact Server workflow identity through real cosign-verified.sh.
            cert.write_text(f"{good_id}|{good_iss}\n", encoding="utf-8")
            sig.write_text("VALID-SIG\n", encoding="utf-8")
            pos = verify()
            self.assertEqual(pos.returncode, 0, pos.stdout + pos.stderr)

            # State 4: bad signature refuses.
            sig.write_text("CORRUPT-SIG\n", encoding="utf-8")
            bad_sig = verify()
            self.assertEqual(bad_sig.returncode, 1)
            self.assertIn("invalid signature", bad_sig.stderr)

            # State 5: wrong workflow identity (different workflow, different repo, or different tag) refuses.
            sig.write_text("VALID-SIG\n", encoding="utf-8")
            for wrong_id in (
                "https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.1",
                "https://github.com/olivaresai/olivares-server/.github/workflows/other.yml@refs/tags/1.0.1",
                "https://github.com/olivaresai/olivares-server/.github/workflows/appliance-image.yml@refs/tags/1.0.0",
                "https://github.com/olivaresai/olivares-server/.github/workflows/appliance-image.yml@refs/heads/main",
            ):
                with self.subTest(wrong_id=wrong_id):
                    cert.write_text(f"{wrong_id}|{good_iss}\n", encoding="utf-8")
                    res = verify()
                    self.assertEqual(res.returncode, 1)
                    self.assertIn("identity mismatch", res.stderr)

            # Mutated cosign bytes are refused by cosign-verified.sh re-authentication.
            cert.write_text(f"{good_id}|{good_iss}\n", encoding="utf-8")
            fake_cosign.write_text("#!/bin/sh\necho SUBSTITUTED\n", encoding="utf-8")
            fake_cosign.chmod(0o755)
            tampered_bin = verify()
            self.assertEqual(tampered_bin.returncode, 1)
            self.assertNotIn("SUBSTITUTED", tampered_bin.stdout)

    def test_state_6_could_not_look_never_reads_as_absent(self) -> None:
        # HTTP 401, 403, 429, 500, 502, 503 on tag endpoint: mount /repos/{repo} -> 200 and
        # /releases -> 200 alongside the error and assert a single request (ensures 403/5xx never falls through).
        for code in (401, 403, 429, 500, 502, 503):
            with self.subTest(http_status=code):
                routes = {
                    "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (code, {"message": "error"}),
                    "/repos/olivaresai/olivares-server": (200, self.repo_200["body"]),
                    "/repos/olivaresai/olivares-server/releases": (200, self.list_200["body"]),
                }
                with LoopbackAPIServer(routes) as srv:
                    res = run_probe("1.0.1", srv.base_url)
                self.assertEqual(res.returncode, 2, f"HTTP {code}: {res.stdout}{res.stderr}")
                self.assertIn("COULD NOT LOOK", res.stderr)
                self.assertEqual(len(srv.requests), 1, f"HTTP {code} must stop after 1 request, saw {srv.requests}")

        # Tag 404 + repository itself 404 (recorded repo_404.json) -> could not look (exit 2).
        routes_repo_404 = {
            "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (404, self.tag_404["body"]),
            "/repos/olivaresai/olivares-server": (404, self.repo_404["body"]),
        }
        with LoopbackAPIServer(routes_repo_404) as srv:
            res = run_probe("1.0.1", srv.base_url)
        self.assertEqual(res.returncode, 2, res.stdout + res.stderr)
        self.assertIn("COULD NOT LOOK", res.stderr)

        # Tag 404 + repository 200 + releases list 503 -> could not look (exit 2).
        routes_list_503 = {
            "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (404, self.tag_404["body"]),
            "/repos/olivaresai/olivares-server": (200, self.repo_200["body"]),
            "/repos/olivaresai/olivares-server/releases": (503, {"message": "unavailable"}),
        }
        with LoopbackAPIServer(routes_list_503) as srv:
            res = run_probe("1.0.1", srv.base_url)
        self.assertEqual(res.returncode, 2, res.stdout + res.stderr)

        # HTTP 200 with malformed JSON -> could not look (exit 2).
        routes_bad_json = {"/repos/olivaresai/olivares-server/releases/tags/1.0.1": (200, "not-json{")}
        with LoopbackAPIServer(routes_bad_json) as srv:
            res = run_probe("1.0.1", srv.base_url)
        self.assertEqual(res.returncode, 2, res.stdout + res.stderr)

        # Network connection refused -> could not look (exit 2).
        sock = socket.socket()
        sock.bind(("127.0.0.1", 0))
        unused_port = sock.getsockname()[1]
        sock.close()
        res = run_probe("1.0.1", f"http://127.0.0.1:{unused_port}")
        self.assertEqual(res.returncode, 2, res.stdout + res.stderr)
        self.assertIn("COULD NOT LOOK", res.stderr)

    def test_redirects_never_followed(self) -> None:
        present = make_present_release_from_recorded("1.0.1")
        draft = copy.deepcopy(present)
        draft["draft"] = True
        for code in (301, 302, 303, 307, 308):
            for label, target_body in (("present", present), ("draft", draft)):
                with self.subTest(code=code, target=label):
                    routes = {
                        "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (code, b"", {"Location": "/redirected"}),
                        "/redirected": (200, target_body),
                    }
                    with LoopbackAPIServer(routes) as srv:
                        res = run_probe("1.0.1", srv.base_url)
                    self.assertEqual(res.returncode, 2, res.stdout + res.stderr)
                    self.assertIn("COULD NOT LOOK", res.stderr)
                    self.assertEqual(len(srv.requests), 1, srv.requests)

        # Redirect on /repos/{repo} or /releases after a 404 is also COULD NOT LOOK (exit 2).
        routes_repo_302 = {
            "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (404, self.tag_404["body"]),
            "/repos/olivaresai/olivares-server": (302, b"", {"Location": "/other-repo"}),
            "/other-repo": (200, self.repo_200["body"]),
        }
        with LoopbackAPIServer(routes_repo_302) as srv:
            res = run_probe("1.0.1", srv.base_url)
        self.assertEqual(res.returncode, 2, res.stdout + res.stderr)
        self.assertEqual(len(srv.requests), 2, srv.requests)

        routes_list_302 = {
            "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (404, self.tag_404["body"]),
            "/repos/olivaresai/olivares-server": (200, self.repo_200["body"]),
            "/repos/olivaresai/olivares-server/releases": (302, b"", {"Location": "/other-list"}),
            "/other-list": (200, self.list_200["body"]),
        }
        with LoopbackAPIServer(routes_list_302) as srv:
            res = run_probe("1.0.1", srv.base_url)
        self.assertEqual(res.returncode, 2, res.stdout + res.stderr)
        self.assertEqual(len(srv.requests), 3, srv.requests)

    def test_200_wrong_repo_wrong_tag_or_empty_is_could_not_look(self) -> None:
        other_present = make_present_release_from_recorded("1.0.1")
        other_present["url"] = "https://api.github.com/repos/otherorg/otherrepo/releases/42"
        other_present["html_url"] = "https://github.com/otherorg/otherrepo/releases/tag/1.0.1"
        other_draft = copy.deepcopy(other_present)
        other_draft["draft"] = True

        wrong_url_only = make_present_release_from_recorded("1.0.1")
        wrong_url_only["url"] = "https://api.github.com/repos/otherorg/otherrepo/releases/42"

        wrong_html_only = make_present_release_from_recorded("1.0.1")
        wrong_html_only["html_url"] = "https://github.com/olivaresai/olivares-server/releases/tag/1.0.0"

        wrong_tag = make_present_release_from_recorded("1.0.0")

        missing_urls = make_present_release_from_recorded("1.0.1")
        missing_urls.pop("url")
        missing_urls.pop("html_url")

        non_bool_draft = make_present_release_from_recorded("1.0.1")
        non_bool_draft["draft"] = "false"

        cases = [
            ("other_repo_present", other_present),
            ("other_repo_draft", other_draft),
            ("wrong_api_url", wrong_url_only),
            ("wrong_published_html_url_tag", wrong_html_only),
            ("wrong_tag_name", wrong_tag),
            ("missing_urls", missing_urls),
            ("non_bool_draft", non_bool_draft),
            ("empty_body", b""),
            ("whitespace_body", b"   \n"),
            ("html_body", b"<html><body>ok</body></html>"),
            ("json_list_body", []),
        ]
        for label, payload in cases:
            with self.subTest(case=label):
                routes = {"/repos/olivaresai/olivares-server/releases/tags/1.0.1": (200, payload)}
                with LoopbackAPIServer(routes) as srv:
                    res = run_probe("1.0.1", srv.base_url)
                self.assertEqual(res.returncode, 2, f"{label}: {res.stdout}{res.stderr}")
                self.assertIn("COULD NOT LOOK", res.stderr)
                if label in ("empty_body", "whitespace_body"):
                    self.assertIn("empty HTTP 200", res.stderr, f"{label}: {res.stderr}")

        # Repository probe returning wrong full_name or wrong url/html_url after 404 -> exit 2.
        for field, bad_val in (
            ("full_name", "otherorg/otherrepo"),
            ("url", "https://api.github.com/repos/otherorg/otherrepo"),
            ("html_url", "https://github.com/otherorg/otherrepo"),
        ):
            with self.subTest(bad_repo_field=field):
                bad_repo = copy.deepcopy(self.repo_200["body"])
                bad_repo[field] = bad_val
                routes = {
                    "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (404, self.tag_404["body"]),
                    "/repos/olivaresai/olivares-server": (200, bad_repo),
                }
                with LoopbackAPIServer(routes) as srv:
                    res = run_probe("1.0.1", srv.base_url)
                self.assertEqual(res.returncode, 2, res.stdout + res.stderr)

        # Race: 404 on /releases/tags/1.0.1 followed by non-draft 1.0.1 in /releases -> exit 2.
        race_list = [make_present_release_from_recorded("1.0.1"), *copy.deepcopy(self.list_200["body"])]
        routes_race = {
            "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (404, self.tag_404["body"]),
            "/repos/olivaresai/olivares-server": (200, self.repo_200["body"]),
            "/repos/olivaresai/olivares-server/releases": (200, race_list),
        }
        with LoopbackAPIServer(routes_race) as srv:
            res = run_probe("1.0.1", srv.base_url)
        self.assertEqual(res.returncode, 2, res.stdout + res.stderr)

    def test_probe_refusals_prerelease_published_at_and_missing_assets(self) -> None:
        pre = make_present_release_from_recorded("1.0.1")
        pre["prerelease"] = True
        with LoopbackAPIServer({"/repos/olivaresai/olivares-server/releases/tags/1.0.1": (200, pre)}) as srv:
            res = run_probe("1.0.1", srv.base_url)
        self.assertEqual(res.returncode, 1, res.stdout + res.stderr)
        self.assertIn("prerelease", res.stderr)

        no_pub = make_present_release_from_recorded("1.0.1")
        no_pub["published_at"] = None
        with LoopbackAPIServer({"/repos/olivaresai/olivares-server/releases/tags/1.0.1": (200, no_pub)}) as srv:
            res = run_probe("1.0.1", srv.base_url)
        self.assertEqual(res.returncode, 1, res.stdout + res.stderr)
        self.assertIn("published_at", res.stderr)

        for omit in (
            "SHA256SUMS-server",
            "SHA256SUMS-server.sig",
            "SHA256SUMS-server.pem",
            "olivares-appliance-base_1.0.1_linux_amd64.rpm",
            "olivares-appliance-selinux_1.0.1_linux_noarch.rpm",
        ):
            with self.subTest(missing_asset=omit):
                partial = make_present_release_from_recorded("1.0.1")
                partial["assets"] = [a for a in partial["assets"] if a["name"] != omit]
                with LoopbackAPIServer({"/repos/olivaresai/olivares-server/releases/tags/1.0.1": (200, partial)}) as srv:
                    res = run_probe("1.0.1", srv.base_url)
                self.assertEqual(res.returncode, 1, res.stdout + res.stderr)
                self.assertIn(omit, res.stderr)

    def test_releases_pagination(self) -> None:
        def make_old(i: int) -> dict[str, object]:
            return {
                "url": f"https://api.github.com/repos/olivaresai/olivares-server/releases/{1000 + i}",
                "html_url": f"https://github.com/olivaresai/olivares-server/releases/tag/0.0.{i}",
                "tag_name": f"0.0.{i}",
                "draft": False,
                "prerelease": False,
                "published_at": "2026-01-01T00:00:00Z",
                "assets": [],
            }

        draft_p2 = make_present_release_from_recorded("1.0.1")
        draft_p2["draft"] = True
        draft_p2["html_url"] = "https://github.com/olivaresai/olivares-server/releases/tag/untagged-0123456789abcdef"

        # (a) Full 100-item page 1 followed by draft on page 2 -> DRAFT.
        routes_full = {
            "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (404, self.tag_404["body"]),
            "/repos/olivaresai/olivares-server": (200, self.repo_200["body"]),
            "/repos/olivaresai/olivares-server/releases?per_page=100&page=1": (200, [make_old(i) for i in range(100)]),
            "/repos/olivaresai/olivares-server/releases?per_page=100&page=2": (200, [draft_p2]),
        }
        with LoopbackAPIServer(routes_full) as srv:
            res = run_probe("1.0.1", srv.base_url)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertIn("DRAFT", res.stdout)

        # (b) Short page 1 with Link: rel="next" header followed by draft on page 2 -> DRAFT.
        routes_link = {
            "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (404, self.tag_404["body"]),
            "/repos/olivaresai/olivares-server": (200, self.repo_200["body"]),
            "/repos/olivaresai/olivares-server/releases?per_page=100&page=1": (
                200,
                [make_old(1)],
                {"Link": '<https://api.github.com/repos/olivaresai/olivares-server/releases?per_page=100&page=2>; rel="next"'},
            ),
            "/repos/olivaresai/olivares-server/releases?per_page=100&page=2": (200, [draft_p2]),
        }
        with LoopbackAPIServer(routes_link) as srv:
            res = run_probe("1.0.1", srv.base_url)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertIn("DRAFT", res.stdout)

        # (c) Full 100-item page 1 followed by empty page 2 -> ABSENT.
        routes_empty_p2 = {
            "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (404, self.tag_404["body"]),
            "/repos/olivaresai/olivares-server": (200, self.repo_200["body"]),
            "/repos/olivaresai/olivares-server/releases?per_page=100&page=1": (200, [make_old(i) for i in range(100)]),
            "/repos/olivaresai/olivares-server/releases?per_page=100&page=2": (200, []),
        }
        with LoopbackAPIServer(routes_empty_p2) as srv:
            res = run_probe("1.0.1", srv.base_url)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertIn("ABSENT", res.stdout)

        # (d) Error 503 on page 2 -> COULD NOT LOOK (exit 2).
        routes_err_p2 = {
            "/repos/olivaresai/olivares-server/releases/tags/1.0.1": (404, self.tag_404["body"]),
            "/repos/olivaresai/olivares-server": (200, self.repo_200["body"]),
            "/repos/olivaresai/olivares-server/releases?per_page=100&page=1": (200, [make_old(i) for i in range(100)]),
            "/repos/olivaresai/olivares-server/releases?per_page=100&page=2": (503, {"message": "unavailable"}),
        }
        with LoopbackAPIServer(routes_err_p2) as srv:
            res = run_probe("1.0.1", srv.base_url)
        self.assertEqual(res.returncode, 2, res.stdout + res.stderr)


class MultiRunChannelIdempotencyTests(unittest.TestCase):
    """States 7 and 8: Run 1 (Community-only) -> Run 2 (add Server RPMs) -> Run 3 (no-op)."""

    # A release with olivares-documents; a test for an older one sets its own and builds its assets again.
    version = "1.0.6"

    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory(prefix="pkg-ch-state-", dir="/tmp")
        self.work = Path(self._tmp.name)
        self.key_dir = self.work / "keys"
        env = dict(os.environ, OLIVARES_PACKAGE_REPO_TEST_ONLY="1", TMPDIR=str(self.work))
        subprocess.run(
            ["bash", str(SCRIPTS / "generate-package-repository-test-key.sh"), str(self.key_dir)],
            env=env,
            check=True,
            capture_output=True,
        )
        # Prepare materialized key-view expected by assemble-package-repository-publish-tree.py.
        # Use the canonical production APK key filename (still environment=="test") so the promoted
        # tree matches production's exact .inventory.sha256 file set with no extra key slot.
        self.key_view = self.work / "key-view"
        self.key_view.mkdir(mode=0o755)
        descriptor_path = self.key_dir / "descriptor.json"
        descriptor = json.loads(descriptor_path.read_text(encoding="utf-8"))
        descriptor["apk_public_key_name"] = "olivares-packages-apk.rsa.pub"
        descriptor_path.write_text(json.dumps(descriptor, indent=2, sort_keys=True) + "\n", encoding="utf-8")
        self.apk_key_name = descriptor["apk_public_key_name"]
        shutil.copyfile(self.key_dir / "openpgp-public.asc", self.key_view / "olivares-packages.asc")
        subprocess.run(
            [
                "gpg", "--homedir", str(self.key_dir / "gnupg"), "--batch", "--dearmor",
                "--output", str(self.key_view / "olivares-packages.gpg"),
                str(self.key_view / "olivares-packages.asc"),
            ],
            check=True,
            capture_output=True,
        )
        shutil.copyfile(self.key_dir / "apk-public.pem", self.key_view / self.apk_key_name)
        for p in self.key_view.iterdir():
            p.chmod(0o644)
        self.live_pages: dict[str, bytes] = {}

        # Synthetic test-only install script pinning this test key's three digests
        # (passed via --test-install-pins-script with OLIVARES_PACKAGE_REPO_TEST_ONLY=1).
        key_asc_bytes = (self.key_view / "olivares-packages.asc").read_bytes()
        key_asc_text = key_asc_bytes.decode("utf-8")
        sources_block = "".join(f" {line}\n" if line else " .\n" for line in key_asc_text.strip().splitlines())
        sources_bytes = (
            "Types: deb\nURIs: https://packages.olivares.ai/stable/apt\n"
            f"Suites: stable\nComponents: main\nSigned-By:\n{sources_block}"
        ).encode("utf-8")
        apk_pub_bytes = (self.key_view / self.apk_key_name).read_bytes()
        self.test_install_script = self.work / "test-install-pins.sh"
        self.test_install_script.write_text(
            "#!/bin/sh\n"
            f"repo_asc_digest() {{ printf '%s' {hashlib.sha256(key_asc_bytes).hexdigest()}; }}\n"
            f"apt_sources_digest() {{ printf '%s' {hashlib.sha256(sources_bytes).hexdigest()}; }}\n"
            f"apk_pub_digest() {{ printf '%s' {hashlib.sha256(apk_pub_bytes).hexdigest()}; }}\n",
            encoding="utf-8",
        )
        self.test_install_script.chmod(0o644)

        self._build_assets("52.el10")

        # Fake wrangler R2 double (same protocol as test-package-publish.sh).
        self.store = self.work / "r2-store"
        self.store.mkdir()
        self.wrangler_log = self.work / "wrangler.log"
        self.wrangler_log.write_text("", encoding="utf-8")
        pkg_json = (ROOT / "docs-site/package.json").read_text(encoding="utf-8")
        m = re.search(r'"wrangler":\s*"([0-9]+\.[0-9]+\.[0-9]+)"', pkg_json)
        assert m is not None
        self.wrangler_ver = m.group(1)
        self.fake_wrangler = self.work / "fake-wrangler"
        self.fake_wrangler.write_text(
            "#!/usr/bin/env bash\n"
            "set -euo pipefail\n"
            'if [[ "${1:-}" == --version ]]; then printf "%s\\n" "$FAKE_WRANGLER_VERSION"; exit 0; fi\n'
            'verb="${3:-}"; ref="${4:-}"; shift 4\n'
            'file=""\n'
            'while [[ "$#" -gt 0 ]]; do case "$1" in --file) file="${2:-}"; shift 2 ;; *) shift ;; esac; done\n'
            'target="$FAKE_STORE/$ref"\n'
            'mkdir -p "$(dirname "$target")"\n'
            'case "$verb" in\n'
            'put) printf "put\\t%s\\n" "$ref" >>"$FAKE_LOG"; cp "$file" "$target" ;;\n'
            'get)\n'
            '  if [[ ! -f "$target" ]]; then\n'
            '    printf "\\033[31m✘ \\033[41;31m[\\033[41;97mERROR\\033[41;31m]\\033[0m \\033[1mThe specified key does not exist.\\033[0m\\n" >&2\n'
            '    exit 1\n'
            '  fi\n'
            '  cp "$target" "$file" ;;\n'
            'delete) rm -f -- "$target" ;;\n'
            '*) exit 9 ;;\n'
            'esac\n',
            encoding="utf-8",
        )
        self.fake_wrangler.chmod(0o755)
        self.bucket_dir = self.store / "olivares-packages"
        self.bucket_dir.mkdir(parents=True)

    def tearDown(self) -> None:
        self._tmp.cleanup()

    # Another number is another build of the same policy packages, as each release makes one.
    policy_build = 0
    policy_variant = "stable"

    def _build_assets(self, policy_release: str) -> None:
        """The release assets of self.version with olivares-selinux 1.0.0-POLICY_RELEASE, by inventory: a directory with every asset
        and, split as publish-packages.yml has them, the Community release's (comm_dist) and the appliance packages'
        (srv_dists: the Server release's, or the one policy package the publication builds itself)."""
        self.assets, self.srv_dists = {}, {}
        for inventory, extra in (
            ("release", []),
            ("community-paired", ["--without-appliance-base", "--appliance-policy-build", "community"]),
        ):
            assets = self.assets[inventory] = self.work / f"assets-{self.version}-{inventory}-{policy_release}"
            subprocess.run(
                [
                    sys.executable, str(SCRIPTS / "package_repository_test_fixtures.py"),
                    "--out", str(assets), "--variant", "stable",
                    "--version", self.version, "--policy-version", "1.0.0", "--policy-release", policy_release,
                    "--policy-build", str(self.policy_build), "--policy-variant", self.policy_variant, *extra,
                ],
                check=True,
                capture_output=True,
            )
            comm_dist = self.work / f"comm-dist-{self.version}-{inventory}-{policy_release}"
            srv_dist = self.srv_dists[inventory] = self.work / f"srv-dist-{self.version}-{inventory}-{policy_release}"
            comm_dist.mkdir()
            srv_dist.mkdir()
            comm_rows, srv_rows = [], []
            for line in (assets / "checksums.txt").read_text(encoding="utf-8").splitlines():
                name = line.split("  ", 1)[1]
                dist, rows = (srv_dist, srv_rows) if name.startswith("olivares-appliance-") else (comm_dist, comm_rows)
                shutil.copyfile(assets / name, dist / name)
                rows.append(line)
            (comm_dist / "checksums.txt").write_text("\n".join(comm_rows) + "\n", encoding="utf-8")
            (srv_dist / "SHA256SUMS-server").write_text("\n".join(srv_rows) + "\n", encoding="utf-8")
            if inventory == "release":
                self.comm_dist = self.assets["community-release"] = comm_dist
            else:  # one Community release, whichever appliance packages stand beside it
                self.assertEqual((comm_dist / "checksums.txt").read_bytes(), (self.comm_dist / "checksums.txt").read_bytes())
        self.full_assets, self.srv_dist = self.assets["release"], self.srv_dists["release"]

    def _srv_args(self, inventory: str) -> list[str]:
        dist = self.srv_dists.get(inventory)
        return ["--server-checksums", str(dist / "SHA256SUMS-server"), "--server-artifact-dir", str(dist)] if dist else []

    def _sign_env(self, stamp: str) -> dict[str, str]:
        return dict(
            os.environ,
            TMPDIR=str(self.work),
            OLIVARES_PACKAGE_REPO_TEST_ONLY="1",
            OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE=str(self.key_dir / "descriptor.json"),
            OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE=str(self.key_dir / "openpgp-secret.asc"),
            OLIVARES_PACKAGE_REPO_APK_PRIVATE_KEY_FILE=str(self.key_dir / "apk-private.pem"),
            STUB_RPMSIGN_STAMP=stamp,
        )

    def _publish_env(self) -> dict[str, str]:
        return dict(
            os.environ,
            TMPDIR=str(self.work),
            FAKE_WRANGLER_VERSION=self.wrangler_ver,
            FAKE_STORE=str(self.store),
            FAKE_LOG=str(self.wrangler_log),
            CLOUDFLARE_API_TOKEN="test-only",
            CLOUDFLARE_ACCOUNT_ID="0123456789abcdef0123456789abcdef",
            OLIVARES_PACKAGE_PUBLISH_APPROVED="1",
            OLIVARES_PACKAGE_REPO_TEST_ONLY="1",
            OLIVARES_WRANGLER_BIN=str(self.fake_wrangler),
        )

    def _run_checked(self, cmd: list[str], *, env: dict[str, str] | None = None) -> subprocess.CompletedProcess[str]:
        res = subprocess.run(cmd, env=env, capture_output=True, text=True, check=False)
        self.assertEqual(
            res.returncode,
            0,
            f"command failed (rc={res.returncode}): {cmd}\nstdout:\n{res.stdout}\nstderr:\n{res.stderr}",
        )
        return res

    def _render_folder_pages(self, publish_tree: Path, pages_out: Path) -> dict[str, bytes]:
        self._run_checked(
            [
                sys.executable, "-I", str(SCRIPTS / "package-repository-index.py"),
                "render", "--tree", str(publish_tree),
                "--readme", str(ROOT / "docs/INSTALL-OTHER-WAYS.md"),
                "--out", str(pages_out),
            ]
        )
        rendered: dict[str, bytes] = {}
        for row in (pages_out / "keys.tsv").read_text(encoding="utf-8").splitlines():
            key, fname, _ = row.split("\t")
            rendered[key] = (pages_out / fname).read_bytes()
        return rendered

    def _render_and_promote(
        self,
        *,
        run_tag: str,
        inventory: str,
        stamp: str,
        epoch: int,
        existing_rpm_dir: Path | None = None,
        previous_dir: Path | None = None,
        publish_pages: bool = True,
    ) -> Path:
        run_dir = self.work / run_tag
        run_dir.mkdir()
        rpm_tree = run_dir / "rpm-s3"
        src_assets = self.assets[inventory]
        fixture_cmd = [
            "bash", str(SCRIPTS / "test-rpm-repository.sh"), "--fixture-publish-tree",
            "--inventory", inventory,
            "--assets", str(src_assets),
            "--version", self.version,
            "--key-dir", str(self.key_dir),
            "--out", str(rpm_tree),
        ]
        if existing_rpm_dir is not None:
            fixture_cmd += ["--existing-rpm-dir", str(existing_rpm_dir)]
        previous_args = ["--previous-dir", str(previous_dir)] if previous_dir is not None else []
        fixture_cmd += previous_args
        self._run_checked(fixture_cmd, env=self._sign_env(stamp))

        srv_args = self._srv_args(inventory)
        for ch in ("stable", "security"):
            ch_out = run_dir / f"repo-{ch}"
            self._run_checked(
                [
                    sys.executable, str(SCRIPTS / "render-package-repositories.py"),
                    "--checksums", str(self.comm_dist / "checksums.txt"),
                    "--artifact-dir", str(self.comm_dist),
                    *srv_args,
                    "--version", self.version, "--channel", ch,
                    "--inventory", inventory,
                    "--source-date-epoch", str(epoch),
                    "--valid-until-epoch", str(epoch + 31536000),
                    "--out", str(ch_out), "--rpm-tree", str(rpm_tree), *previous_args,
                ],
                env=self._sign_env(stamp),
            )
            self._run_checked(
                [
                    sys.executable, str(SCRIPTS / "verify-package-repositories.py"),
                    "--repo-root", str(ch_out),
                    "--checksums", str(self.comm_dist / "checksums.txt"),
                    "--artifact-dir", str(self.comm_dist),
                    *srv_args,
                    "--version", self.version, "--channel", ch,
                    "--inventory", inventory,
                    "--openpgp-key", str(self.key_view / "olivares-packages.asc"),
                    "--apk-key", str(self.key_view / self.apk_key_name),
                    "--rpm-s3", *previous_args,
                ],
                env=dict(os.environ, TMPDIR=str(self.work)),
            )
        publish_tree = run_dir / "publish-tree"
        self._run_checked(
            [
                sys.executable, str(SCRIPTS / "assemble-package-repository-publish-tree.py"),
                "--inventory", inventory,
                "--stable", str(run_dir / "repo-stable"),
                "--security", str(run_dir / "repo-security"),
                "--key-dir", str(self.key_view),
                "--out", str(publish_tree),
            ],
        )
        staging_id = f"run-{epoch}-attempt-1"
        self._run_checked(
            [
                "bash", str(SCRIPTS / "publish-package-repositories.sh"),
                "--mode", "stage", "--apply",
                "--bucket", "olivares-packages",
                "--tree", str(publish_tree),
                "--staging-id", staging_id,
                "--test-install-pins-script", str(self.test_install_script),
            ],
            env=self._publish_env(),
        )
        evidence = run_dir / "evidence"
        evidence.mkdir()
        for fam in ("apt", "rpm", "apk"):
            (evidence / f"{fam}.ok").write_text(staging_id + "\n", encoding="utf-8")
        self._run_checked(
            [
                "bash", str(SCRIPTS / "publish-package-repositories.sh"),
                "--mode", "promote", "--apply",
                "--bucket", "olivares-packages",
                "--tree", str(publish_tree),
                "--staging-id", staging_id,
                "--evidence-dir", str(evidence),
                "--test-install-pins-script", str(self.test_install_script),
            ],
            env=self._publish_env(),
        )
        if publish_pages:
            self.live_pages = self._render_folder_pages(publish_tree, run_dir / "pages")
        return publish_tree

    def _run_inspect(
        self,
        origin: str,
        *,
        inventory: str,
        existing_out: Path,
        previous_out: Path | None = None,
        keep_previous: str | None = None,
        use_descriptor: bool = False,
        include_readme: bool = True,
    ) -> tuple[subprocess.CompletedProcess[str], dict[str, object] | None]:
        json_out = self.work / f"inspect-{inventory}-{existing_out.name}.json"
        if json_out.exists():
            json_out.unlink()
        srv_args = self._srv_args(inventory)
        if use_descriptor:
            key_args = [
                "--openpgp-key", str(self.key_dir / "openpgp-public.asc"),
                "--key-descriptor", str(self.key_dir / "descriptor.json"),
            ]
        else:
            key_args = [
                "--openpgp-key", str(self.key_view / "olivares-packages.asc"),
                "--apk-key", str(self.key_view / self.apk_key_name),
                "--key-dir", str(self.key_view),
            ]
        readme_args = ["--readme", str(ROOT / "docs/INSTALL-OTHER-WAYS.md")] if include_readme else []
        res = subprocess.run(
            [
                sys.executable, "-I", str(INSPECT),
                "--origin", origin, "--allow-local-http",
                "--version", self.version, "--inventory", inventory,
                "--checksums", str(self.comm_dist / "checksums.txt"),
                "--artifact-dir", str(self.comm_dist),
                *srv_args,
                *key_args,
                *readme_args,
                "--existing-rpm-out", str(existing_out),
                *(["--previous-out", str(previous_out)] if previous_out is not None else []),
                *(["--keep-previous", keep_previous] if keep_previous is not None else []),
                "--json-out", str(json_out),
            ],
            env=dict(os.environ, TMPDIR=str(self.work)),
            capture_output=True,
            text=True,
            check=False,
        )
        parsed = json.loads(json_out.read_text(encoding="utf-8")) if json_out.is_file() else None
        return res, parsed

    def _sign_detached(self, path: Path) -> None:
        """Sign PATH with the test repository key into PATH.asc, the way repomd.xml is signed."""
        self._run_checked(
            [
                "gpg", "--homedir", str(self.key_dir / "gnupg"), "--batch", "--yes",
                "--pinentry-mode", "loopback", "--passphrase", "",
                "--armor", "--detach-sign", "--output", f"{path}.asc", str(path),
            ]
        )

    def _drop_apt_by_hash(self, tree: Path) -> None:
        """Make TREE what a release published before the by-hash indexes: no such file, and a signed Release that names none."""
        inventory = {
            rel: digest
            for digest, rel in (
                line.split("  ", 1) for line in (tree / ".inventory.sha256").read_text(encoding="utf-8").splitlines()
            )
            if "/by-hash/" not in rel
        }
        for channel in ("stable", "security"):
            root = tree / f"{channel}/apt/dists/{channel}"
            by_hash = list(root.glob("main/*/by-hash"))
            self.assertEqual(len(by_hash), 2)
            for directory in by_hash:
                shutil.rmtree(directory)
            release = root / "Release"
            text = release.read_text(encoding="utf-8")
            self.assertIn("\nAcquire-By-Hash: yes\n", text)
            release.write_text(text.replace("Acquire-By-Hash: yes\n", ""), encoding="utf-8")
            for mode, name in (("--detach-sign", "Release.gpg"), ("--clearsign", "InRelease")):
                self._run_checked(
                    [
                        "gpg", "--homedir", str(self.key_dir / "gnupg"), "--batch", "--yes",
                        "--pinentry-mode", "loopback", "--passphrase", "", "--digest-algo", "SHA256",
                        "--armor", mode, "--output", str(root / name), str(release),
                    ]
                )
            for name in ("Release", "Release.gpg", "InRelease"):
                inventory[f"{channel}/apt/dists/{channel}/{name}"] = hashlib.sha256((root / name).read_bytes()).hexdigest()
        (tree / ".inventory.sha256").write_text(
            "".join(f"{digest}  {rel}\n" for rel, digest in sorted(inventory.items())), encoding="utf-8"
        )

    def _swap_rpm_repodata(
        self, bucket: Path, pages: dict[str, bytes], arch_prefix: str, repodata_src: Path
    ) -> None:
        """Serve the signed repodata of REPODATA_SRC at ARCH_PREFIX of BUCKET.

        Every unsigned file that names the repodata is made to agree with it: delivery.json,
        checksums.txt, .inventory.sha256 and the two folder pages. What the signed primary
        metadata says is then the only thing that can differ from the release.
        """

        def sha(path: Path) -> str:
            return hashlib.sha256(path.read_bytes()).hexdigest()

        def served(directory: Path) -> dict[str, str]:
            # What a repodata directory serves, name -> sha256: repomd.xml, its signature and the
            # files repomd.xml names (a bucket also keeps the files of earlier runs).
            text = (directory / "repomd.xml").read_text(encoding="utf-8")
            names = ["repomd.xml", "repomd.xml.asc", *re.findall(r'<location href="repodata/([^"]+)"/>', text)]
            return {name: sha(directory / name) for name in names}

        def by_kind(names: dict[str, str]) -> dict[str, str]:
            # "<sha256>-primary.xml.gz" -> "primary.xml.gz"; repomd.xml and repomd.xml.asc as they are.
            return {
                (name.split("-", 1)[1] if re.fullmatch(r"[0-9a-f]{64}-.+", name) else name): name
                for name in names
            }

        def rewrite_table(path: Path, drop: list[str], add: dict[str, str]) -> None:
            rows: dict[str, str] = {}
            for line in path.read_text(encoding="utf-8").splitlines():
                digest, rel = line.split("  ", 1)
                rows[rel] = digest
            for rel in drop:
                del rows[rel]
            rows.update(add)
            path.write_text("".join(f"{digest}  {rel}\n" for rel, digest in sorted(rows.items())), encoding="utf-8")

        arch_dir = bucket / arch_prefix
        repodata = arch_dir / "repodata"
        old = served(repodata)
        for name in old:
            (repodata / name).unlink()
        new = served(repodata_src)
        for name in new:
            shutil.copyfile(repodata_src / name, repodata / name)
        old_kinds, new_kinds = by_kind(old), by_kind(new)
        self.assertEqual(set(new_kinds), set(old_kinds))

        delivery_path = arch_dir / "delivery.json"
        checksums_path = arch_dir / "checksums.txt"
        old_delivery, old_checksums = sha(delivery_path), sha(checksums_path)
        delivery = json.loads(delivery_path.read_text(encoding="utf-8"))
        delivery["repomd_sha256"] = new["repomd.xml"]
        delivery["repomd_asc_sha256"] = new["repomd.xml.asc"]
        delivery_path.write_text(json.dumps(delivery, indent=2) + "\n", encoding="utf-8")
        rewrite_table(
            checksums_path,
            [f"repodata/{name}" for name in old],
            {**{f"repodata/{name}": digest for name, digest in new.items()}, "delivery.json": sha(delivery_path)},
        )
        rewrite_table(
            bucket / ".inventory.sha256",
            [f"{arch_prefix}/repodata/{name}" for name in old],
            {
                **{f"{arch_prefix}/repodata/{name}": digest for name, digest in new.items()},
                f"{arch_prefix}/delivery.json": sha(delivery_path),
                f"{arch_prefix}/checksums.txt": sha(checksums_path),
            },
        )

        page = pages[f"{arch_prefix}/repodata/"]
        for kind, old_name in old_kinds.items():
            new_name = new_kinds[kind]
            for was, now in ((old_name, new_name), (old[old_name], new[new_name])):
                page = page.replace(was.encode("ascii"), now.encode("ascii"))
        pages[f"{arch_prefix}/repodata/"] = page
        pages[f"{arch_prefix}/"] = (
            pages[f"{arch_prefix}/"]
            .replace(old_delivery.encode("ascii"), sha(delivery_path).encode("ascii"))
            .replace(old_checksums.encode("ascii"), sha(checksums_path).encode("ascii"))
        )

    def _snapshot_canonical_hashes(self) -> dict[str, str]:
        snap: dict[str, str] = {}
        for p in sorted(self.bucket_dir.rglob("*")):
            if not p.is_file():
                continue
            rel = p.relative_to(self.bucket_dir).as_posix()
            if rel.startswith("staging/"):
                continue
            snap[rel] = hashlib.sha256(p.read_bytes()).hexdigest()
        return snap

    def test_run1_community_run2_adds_server_run3_noop_and_guards(self) -> None:
        # --- Run 1 (empty bucket, Server absent -> community-release; also verify --key-descriptor mode) ---
        existing_r1 = self.work / "existing-r1"
        with LoopbackDirectoryServer(self.bucket_dir, pages=self.live_pages) as live:
            res1, info1 = self._run_inspect(
                live.base_url, inventory="community-release", existing_out=existing_r1, use_descriptor=True
            )
        self.assertEqual(res1.returncode, 0, res1.stdout + res1.stderr)
        assert info1 is not None
        self.assertEqual(info1["action"], "publish")
        self.assertEqual(info1["existing_rpm_count"], 0)

        self._render_and_promote(run_tag="run1", inventory="community-release", stamp="run1-sig-0001", epoch=1790000100)
        snap_after_r1 = self._snapshot_canonical_hashes()
        self.assertIn("stable/rpm/x86_64/olivares_1.0.6_linux_amd64.rpm", snap_after_r1)
        self.assertIn("stable/rpm/x86_64/olivares-selinux_1.0.6_linux_noarch.rpm", snap_after_r1)
        self.assertNotIn("stable/rpm/x86_64/olivares-appliance-base_1.0.6_linux_amd64.rpm", snap_after_r1)
        self.assertNotIn("stable/rpm/x86_64/olivares-appliance-selinux_1.0.6_linux_noarch.rpm", snap_after_r1)

        # Repeat Run 1 while Server is still absent -> exact no-op (in both --apk-key and --key-descriptor modes).
        for use_desc in (False, True):
            existing_r1b = self.work / f"existing-r1b-{int(use_desc)}"
            with LoopbackDirectoryServer(self.bucket_dir, pages=self.live_pages) as live:
                res1b, info1b = self._run_inspect(
                    live.base_url, inventory="community-release", existing_out=existing_r1b, use_descriptor=use_desc
                )
            self.assertEqual(res1b.returncode, 0, res1b.stdout + res1b.stderr)
            assert info1b is not None
            self.assertEqual(info1b["action"], "noop", f"use_descriptor={use_desc}: {info1b}")

        # --- State 7: Run 2 after Server release arrives (different rpmsign stamp!) ---
        log_lines_before_r2 = len(self.wrangler_log.read_text(encoding="utf-8").splitlines())
        existing_r2 = self.work / "existing-r2"
        with LoopbackDirectoryServer(self.bucket_dir, pages=self.live_pages) as live:
            res2, info2 = self._run_inspect(
                live.base_url, inventory="release", existing_out=existing_r2, use_descriptor=True
            )
        self.assertEqual(res2.returncode, 0, res2.stdout + res2.stderr)
        assert info2 is not None
        self.assertEqual(info2["action"], "publish")
        self.assertEqual(info2["existing_rpm_count"], 5)
        self.assertEqual(
            sorted(info2["reused_rpms"]),
            [
                "olivares-documents_1.0.6_linux_amd64.rpm",
                "olivares-documents_1.0.6_linux_arm64.rpm",
                "olivares-selinux_1.0.6_linux_noarch.rpm",
                "olivares_1.0.6_linux_amd64.rpm",
                "olivares_1.0.6_linux_arm64.rpm",
            ],
        )

        self._render_and_promote(
            run_tag="run2",
            inventory="release",
            stamp="run2-sig-0002",
            epoch=1790000200,
            existing_rpm_dir=existing_r2,
        )
        snap_after_r2 = self._snapshot_canonical_hashes()

        # Every already-published immutable package (.deb, .apk, Run-1 .rpm) keeps exact Run-1 bytes
        # and received ZERO canonical puts on Run 2.
        r2_puts = self.wrangler_log.read_text(encoding="utf-8").splitlines()[log_lines_before_r2:]
        canonical_r2_puts = {
            line.split("\t", 1)[1].removeprefix("olivares-packages/")
            for line in r2_puts
            if line.startswith("put\t") and "/staging/" not in line
        }
        immutable_r1_packages = [
            rel
            for rel in snap_after_r1
            if rel.endswith((".deb", ".rpm", ".apk"))
        ]
        self.assertTrue(immutable_r1_packages)
        for rel in immutable_r1_packages:
            self.assertEqual(snap_after_r2[rel], snap_after_r1[rel], f"Run 2 altered published {rel}")
            self.assertNotIn(rel, canonical_r2_puts, f"Run 2 re-uploaded immutable {rel}")

        # Both Server appliance RPMs were added to stable and security x86_64.
        for ch in ("stable", "security"):
            for srv_rpm in (
                f"{ch}/rpm/x86_64/olivares-appliance-base_1.0.6_linux_amd64.rpm",
                f"{ch}/rpm/x86_64/olivares-appliance-selinux_1.0.6_linux_noarch.rpm",
            ):
                self.assertIn(srv_rpm, snap_after_r2)
                self.assertIn(srv_rpm, canonical_r2_puts)

        # --- State 8: Run 3 (second run repeated) -> no-op, zero writes (both key modes) ---
        log_before_r3 = self.wrangler_log.read_text(encoding="utf-8")
        for use_desc in (False, True):
            existing_r3 = self.work / f"existing-r3-{int(use_desc)}"
            with LoopbackDirectoryServer(self.bucket_dir, pages=self.live_pages) as live:
                res3, info3 = self._run_inspect(
                    live.base_url, inventory="release", existing_out=existing_r3, use_descriptor=use_desc
                )
            self.assertEqual(res3.returncode, 0, res3.stdout + res3.stderr)
            assert info3 is not None
            self.assertEqual(info3["action"], "noop", f"use_descriptor={use_desc}: {info3}")
        self.assertEqual(self._snapshot_canonical_hashes(), snap_after_r2)
        self.assertEqual(self.wrangler_log.read_text(encoding="utf-8"), log_before_r3)

        # Downgrade refusal: once full release is live, requesting community-release refuses (exit 1).
        existing_down = self.work / "existing-down"
        with LoopbackDirectoryServer(self.bucket_dir, pages=self.live_pages) as live:
            res_down, _ = self._run_inspect(live.base_url, inventory="community-release", existing_out=existing_down)
        self.assertEqual(res_down.returncode, 1, res_down.stdout + res_down.stderr)
        self.assertIn("refusing to downgrade", res_down.stderr)

        # Live channel HTTP 403/500/502 fail closed (exit 2: COULD NOT LOOK).
        for code in (403, 500, 502):
            with self.subTest(live_fault=code):
                existing_err = self.work / f"existing-err-{code}"
                with LoopbackDirectoryServer(
                    self.bucket_dir, pages=self.live_pages, fault_status=code
                ) as live:
                    res_err, _ = self._run_inspect(live.base_url, inventory="release", existing_out=existing_err)
                self.assertEqual(res_err.returncode, 2, res_err.stdout + res_err.stderr)
                self.assertIn("COULD NOT LOOK", res_err.stderr)

        # Live channel HTTP 3xx redirects pointing to a REAL HTTP 200 valid target MUST fail closed
        # (exit 2, never followed into a 200 noop!).
        redirect_target = self.bucket_dir / "redirect-manifest-copy.json"
        shutil.copyfile(self.bucket_dir / "stable/repository-manifest.json", redirect_target)
        try:
            for code in (301, 302, 307, 308):
                with self.subTest(live_redirect=code):
                    existing_red = self.work / f"existing-red-{code}"
                    with LoopbackDirectoryServer(
                        self.bucket_dir,
                        pages=self.live_pages,
                        redirects={"stable/repository-manifest.json": (code, "/redirect-manifest-copy.json")},
                    ) as live:
                        res_red, _ = self._run_inspect(live.base_url, inventory="release", existing_out=existing_red)
                    self.assertEqual(res_red.returncode, 2, res_red.stdout + res_red.stderr)
                    self.assertIn(f"refusing HTTP {code} redirect", res_red.stderr)
        finally:
            if redirect_target.exists():
                redirect_target.unlink()

    def test_paired_run1_then_the_server_adds_its_base_and_nothing_published_changes(self) -> None:
        """A release whose olivares-selinux moved past the Server baseline, while no Server release of it exists."""
        self._paired_then_the_server(["olivares-documents_1.0.6_linux_amd64.rpm", "olivares-documents_1.0.6_linux_arm64.rpm"])

    def test_paired_release_from_before_the_documents_package(self) -> None:
        """1.0.5 was published before olivares-documents: this tree still publishes it, without them."""
        self.version = "1.0.5"
        self._paired_then_the_server([])

    def _paired_then_the_server(self, documents: list[str]) -> None:
        version = self.version
        self._build_assets("62.el10")
        built = f"olivares-appliance-selinux_{version}_community_noarch.rpm"
        servers = (f"olivares-appliance-base_{version}_linux_amd64.rpm", f"olivares-appliance-selinux_{version}_linux_noarch.rpm")

        def inspect(inventory: str, name: str) -> tuple[subprocess.CompletedProcess[str], dict[str, object] | None]:
            with LoopbackDirectoryServer(self.bucket_dir, pages=self.live_pages) as live:
                return self._run_inspect(live.base_url, inventory=inventory, existing_out=self.work / name, use_descriptor=True)

        res, info = inspect("community-paired", "paired-r1")
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertEqual((info["action"], info["existing_rpm_count"]), ("publish", 0))
        self._render_and_promote(run_tag="paired1", inventory="community-paired", stamp="paired-sig-0001", epoch=1790000600)
        first = self._snapshot_canonical_hashes()
        self.assertEqual({Path(rel).name for rel in first if "olivares-documents" in rel and rel.endswith(".rpm")}, set(documents))
        for channel in ("stable", "security"):
            self.assertIn(f"{channel}/rpm/x86_64/{built}", first)
            self.assertNotIn(f"{channel}/rpm/aarch64/{built}", first)
            for name in servers:
                self.assertNotIn(f"{channel}/rpm/x86_64/{name}", first)
        # The same run again changes nothing, and the channel never goes back to serving olivares-selinux alone.
        res, info = inspect("community-paired", "paired-r1b")
        self.assertEqual((res.returncode, info and info["action"]), (0, "noop"), res.stdout + res.stderr)
        res, _ = inspect("community-release", "paired-down")
        self.assertEqual(res.returncode, 1, res.stdout + res.stderr)

        # The Server release arrives: both of its packages join, and every published file keeps its bytes. Its policy
        # package is another build of the one served, so the served file takes the Server release's file name.
        res, info = inspect("release", "paired-r2")
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertEqual(info["action"], "publish")
        self.assertEqual(sorted(info["reused_rpms"]), [
            servers[1],
            *documents,
            f"olivares-selinux_{version}_linux_noarch.rpm",
            f"olivares_{version}_linux_amd64.rpm", f"olivares_{version}_linux_arm64.rpm",
        ])
        self._render_and_promote(run_tag="paired2", inventory="release", stamp="paired-sig-0002", epoch=1790000700,
                                 existing_rpm_dir=self.work / "paired-r2")
        second = self._snapshot_canonical_hashes()
        for rel in (rel for rel in first if rel.endswith((".deb", ".rpm", ".apk"))):
            self.assertEqual(second.get(rel), first[rel], f"the Server's run altered published {rel}")
        for name in servers:
            self.assertIn(f"stable/rpm/x86_64/{name}", second)
        self.assertEqual(second[f"stable/rpm/x86_64/{servers[1]}"], first[f"stable/rpm/x86_64/{built}"])
        res, info = inspect("release", "paired-r3")
        self.assertEqual((res.returncode, info and info["action"]), (0, "noop"), res.stdout + res.stderr)
        res, _ = inspect("community-paired", "paired-down2")
        self.assertEqual(res.returncode, 1, res.stdout + res.stderr)
        self.assertIn("refusing to downgrade to community-paired", res.stderr)

    def _indexed(self, bucket: Path) -> dict[str, set[str]]:
        """The package files each native index of BUCKET names, by index, read from the indexes themselves."""
        found: dict[str, set[str]] = {}
        for channel in ("stable", "security"):
            for arch in ("amd64", "arm64"):
                text = (bucket / f"{channel}/apt/dists/{channel}/main/binary-{arch}/Packages").read_text(encoding="utf-8")
                found[f"{channel} apt {arch}"] = {Path(name).name for name in re.findall(r"(?m)^Filename: (.+)$", text)}
            for arch in ("x86_64", "aarch64"):
                with tarfile.open(bucket / f"{channel}/apk/{arch}/APKINDEX.tar.gz", mode="r:gz", ignore_zeros=True) as archive:
                    member = next(item for item in archive if item.name == "APKINDEX")
                    text = archive.extractfile(member).read().decode("utf-8")
                found[f"{channel} apk {arch}"] = {
                    f"{name}-{version}.apk" for name, version in re.findall(r"(?ms)^P:([^\n]+)$.*?^V:([^\n]+)$", text)
                }
                repodata = bucket / f"{channel}/rpm/{arch}/repodata"
                primary = re.search(r'href="repodata/([0-9a-f]{64}-primary\.xml\.gz)"', (repodata / "repomd.xml").read_text(encoding="utf-8"))
                text = gzip.decompress((repodata / primary.group(1)).read_bytes()).decode("utf-8")
                found[f"{channel} rpm {arch}"] = set(re.findall(r'<location href="([^"]+)"', text))
        return found

    @staticmethod
    def _product_files(version: str) -> dict[str, set[str]]:
        """What each index names of the release VERSION beside its SELinux policies and the Server's packages."""
        documents = version != "1.0.5"
        rows: dict[str, set[str]] = {}
        for channel in ("stable", "security"):
            for arch, machine in (("amd64", "x86_64"), ("arm64", "aarch64")):
                for fmt, tree in (("deb", f"apt {arch}"), ("rpm", f"rpm {machine}")):
                    rows[f"{channel} {tree}"] = {
                        f"{name}_{version}_linux_{arch}.{fmt}"
                        for name in ("olivares", *(("olivares-documents",) if documents else ()))
                    }
                rows[f"{channel} apk {machine}"] = {f"olivares-{version}-r0.apk"}
        return rows

    def test_the_indexes_keep_the_release_before_this_one(self) -> None:
        """A host goes back by version only while its index still names the release before the newest one."""
        runs = 0

        def inspect(
            inventory: str = "community-paired", bucket: Path | None = None, keep: str | None = None
        ) -> tuple[subprocess.CompletedProcess[str], dict[str, object], Path]:
            nonlocal runs
            runs += 1
            out = self.work / f"previous-{runs}"
            with LoopbackDirectoryServer(bucket or self.bucket_dir, pages=self.live_pages) as live:
                res, info = self._run_inspect(
                    live.base_url, inventory=inventory, existing_out=self.work / f"existing-{runs}",
                    previous_out=out, keep_previous=keep, use_descriptor=True,
                )
            return res, info or {}, out

        def publish(
            version: str, policy: str, expected_previous: str, inventory: str = "community-paired", keep: str | None = None
        ) -> None:
            """Inspect, render, verify and promote VERSION, then the same run again, not told KEEP: nothing left to do."""
            if (version, policy) != (self.version, self.policy):
                self.version, self.policy = version, policy
                self._build_assets(policy)
            before = self._snapshot_canonical_hashes()
            log = len(self.wrangler_log.read_text(encoding="utf-8").splitlines())
            res, info, previous = inspect(inventory, keep=keep)
            self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
            self.assertEqual((info["action"], info["previous_version"]), ("publish", expected_previous))
            self.assertEqual(previous.exists(), bool(expected_previous))
            existing = self.work / f"existing-{runs}"
            self._render_and_promote(
                run_tag=f"keep-{runs}", inventory=inventory, stamp=f"keep-sig-{runs}", epoch=1_790_001_000 + 100 * runs,
                existing_rpm_dir=existing if info["existing_rpm_count"] else None,
                previous_dir=previous if expected_previous else None,
            )
            after = self._snapshot_canonical_hashes()
            for rel in (rel for rel in before if rel.endswith((".deb", ".rpm", ".apk"))):
                self.assertEqual(after.get(rel), before[rel], f"publishing {version} altered {rel}")
            puts = [line for line in self.wrangler_log.read_text(encoding="utf-8").splitlines()[log:] if "/staging/" not in line]
            kept_name = re.compile(rf"olivares(-documents)?[_-]{re.escape(expected_previous or 'none')}[_-]")
            self.assertFalse([line for line in puts if kept_name.search(line)], "a kept package was uploaded again")

            product, kept = self._product_files(version), self._product_files(expected_previous) if expected_previous else {}
            for index, files in self._indexed(self.bucket_dir).items():
                others = files - product[index] - kept.get(index, set())
                self.assertLessEqual(product[index] | kept.get(index, set()), files, index)
                self.assertTrue(all(f"_{version}_" in name for name in others), f"{index} names {sorted(others)}")
            for channel in ("stable", "security"):
                manifest = json.loads((self.bucket_dir / channel / "repository-manifest.json").read_text(encoding="utf-8"))
                self.assertEqual(manifest.get("previous", {}).get("version", ""), expected_previous)
                self.assertTrue(all(row["asset"].split("_")[1] == version for row in manifest["packages"]))

            res, info, _ = inspect(inventory)
            self.assertEqual(
                (res.returncode, info.get("action"), info.get("previous_version")), (0, "noop", expected_previous),
                res.stdout + res.stderr,
            )

        # A channel published before the indexes kept a release: 1.0.5 is alone, and stays so when its run repeats.
        self.policy = "52.el10"
        publish("1.0.5", "62.el10", "")
        publish("1.0.6", "63.el10", "1.0.5")
        # The Server's run of the same release keeps the same one, and the next release keeps only the one before it.
        publish("1.0.6", "63.el10", "1.0.5", "release", keep="true")
        after_106 = self.work / "after-1.0.6"
        shutil.copytree(self.bucket_dir, after_106)
        publish("1.0.7", "63.el10", "1.0.6")
        after_107 = self.work / "after-1.0.7"
        shutil.copytree(self.bucket_dir, after_107)

        def case(name: str, base: Path, change) -> tuple[subprocess.CompletedProcess[str], dict[str, object], Path]:
            bucket = self.work / f"case-{name}"
            shutil.copytree(base, bucket)
            change(bucket)
            return inspect(bucket=bucket)

        deb = "apt/pool/main/o/olivares/olivares_1.0.6_linux_amd64.deb"
        rpm = "rpm/x86_64/olivares_1.0.6_linux_amd64.rpm"

        def alter(rel: str):
            def change(bucket: Path) -> None:
                path = bucket / rel
                raw = bytearray(path.read_bytes())
                raw[-1] ^= 1
                path.write_bytes(bytes(raw))
            return change

        # Another file at the path of a kept package is refused, before and after the release that keeps it.
        for name, base in (("next-release", after_106), ("same-release", after_107)):
            for rel in (f"stable/{deb}", f"stable/{rpm}"):
                with self.subTest(altered=rel, run=name):
                    res, _, _ = case(f"altered-{name}-{Path(rel).suffix[1:]}", base, alter(rel))
                    self.assertEqual(res.returncode, 1, res.stdout + res.stderr)
                    self.assertIn(f"live {rel} is not the file its signed manifest records", res.stderr)
        res, _, _ = case("altered-security", after_107, alter(f"security/{rpm}"))
        self.assertEqual(res.returncode, 1, res.stdout + res.stderr)
        self.assertIn(f"live security/{rpm} is not the file the signed manifests record for 1.0.6", res.stderr)

        # One channel lost it: the other channel's file serves both again. Both lost it: 1.0.7 is not held.
        res, info, previous = case("lost-in-one", after_107, lambda bucket: (bucket / "stable" / deb).unlink())
        self.assertEqual((res.returncode, info.get("action"), info.get("previous_version")), (0, "publish", "1.0.6"), res.stderr)
        self.assertTrue((previous / Path(deb).name).is_file())

        def lose_both(bucket: Path) -> None:
            for channel in ("stable", "security"):
                (bucket / channel / deb).unlink()

        res, info, previous = case("lost-in-both", after_107, lose_both)
        self.assertEqual((res.returncode, info.get("action"), info.get("previous_version")), (0, "publish", ""), res.stderr)
        self.assertFalse(previous.exists())
        self.assertIn("no longer serves olivares_1.0.6_linux_amd64.deb of 1.0.6", res.stderr)

        # A promotion that stopped between the two channels leaves one manifest behind: the same release is kept.
        def half(bucket: Path) -> None:
            for name in ("repository-manifest.json", "repository-manifest.json.asc"):
                shutil.copyfile(after_106 / "security" / name, bucket / "security" / name)

        res, info, _ = case("half-promoted", after_107, half)
        self.assertEqual((res.returncode, info.get("action"), info.get("previous_version")), (0, "publish", "1.0.6"), res.stderr)

        # The dispatch leaves the release before this one out of the indexes. No later run of 1.0.7 brings it back: not the
        # Server's, not a repeated one, and not the one that finishes a promotion that stopped between the two channels.
        def serve(saved: Path) -> None:
            shutil.rmtree(self.bucket_dir)
            shutil.copytree(saved, self.bucket_dir)

        serve(after_106)
        publish("1.0.7", "63.el10", "", keep="false")
        res, info, _ = case("half-promoted-alone", self.bucket_dir, half)
        self.assertEqual((res.returncode, info.get("action"), info.get("previous_version")), (0, "publish", ""), res.stderr)
        publish("1.0.7", "63.el10", "", "release")
        # It also leaves the indexes of a release that kept it; its files stay at their paths.
        serve(after_107)
        publish("1.0.7", "63.el10", "", keep="false")
        self.assertTrue((self.bucket_dir / "stable" / deb).is_file())
        serve(after_107)
        res, _, previous = inspect(keep="no")
        self.assertEqual((res.returncode, previous.exists()), (2, False), res.stdout + res.stderr)

        # A manifest that keeps something else than the packages a host goes back to is refused although it is signed.
        def keep_a_policy(bucket: Path) -> None:
            path = bucket / "stable/repository-manifest.json"
            manifest = json.loads(path.read_text(encoding="utf-8"))
            policy = next(row for row in manifest["packages"] if row["asset"].startswith("olivares-selinux_"))
            manifest["previous"]["packages"].append(
                {**policy, "asset": policy["asset"].replace("1.0.7", "1.0.6"), "repo_path": policy["repo_path"].replace("1.0.7", "1.0.6")}
            )
            path.write_text(json.dumps(manifest), encoding="utf-8")
            self._sign_detached(path)

        res, _, _ = case("signed-policy-kept", after_107, keep_a_policy)
        self.assertEqual(res.returncode, 1, res.stdout + res.stderr)
        self.assertIn("the previous release 1.0.6 has an unexpected or repeated package: olivares-selinux_1.0.6", res.stderr)

        # A channel never moves back.
        self.version = "1.0.6"
        self.comm_dist = self.work / "comm-dist-1.0.6-release-63.el10"
        self.srv_dists["release"] = self.work / "srv-dist-1.0.6-release-63.el10"
        for keep in ("true", "false"):
            with self.subTest(moves_back=keep):
                res, _, _ = inspect("release", keep=keep)
                self.assertEqual(res.returncode, 1, res.stdout + res.stderr)
                self.assertIn("already publishes 1.0.7; a channel never moves back to 1.0.6", res.stderr)

    def _served_policies(self) -> dict[str, set[str]]:
        """name-version-release of each policy package the live manifests name -> the digests they serve it with."""
        if str(SCRIPTS) not in sys.path:
            sys.path.insert(0, str(SCRIPTS))
        from package_repository_lib import parse_rpm
        served: dict[str, set[str]] = {}
        for channel in ("stable", "security"):
            manifest = json.loads((self.bucket_dir / channel / "repository-manifest.json").read_text(encoding="utf-8"))
            for row in manifest["packages"]:
                if not re.match(r"olivares-(appliance-)?selinux_", row["asset"]):
                    continue
                path = self.bucket_dir / row["repo_path"]
                self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(), row["sha256"], row["repo_path"])
                package = parse_rpm(path, {"format": "rpm", "asset_arch": "noarch", "source_name": path.name,
                                           "source_path": path, "size": path.stat().st_size, "sha256": row["sha256"]})
                served.setdefault(f"{package.name}-{package.version}-{package.release}", set()).add(row["sha256"])
        return served

    def test_only_another_build_of_the_same_policy_counts_as_that_policy(self) -> None:
        if str(SCRIPTS) not in sys.path:
            sys.path.insert(0, str(SCRIPTS))
        from package_repository_lib import is_policy_built_again
        from package_repository_test_fixtures import make_rpm

        def rpm(name: str = "olivares-selinux", variant: str = "stable", release: str = "63.el10", build: int = 0,
                conflicts: list[str] | None = None) -> bytes:
            return make_rpm("noarch", variant, "1.0.0", name, release=release, build=build, conflicts=conflicts)

        served = rpm()
        for name in ("olivares-selinux", "olivares-appliance-selinux"):
            self.assertNotEqual(rpm(name), rpm(name, build=1))
            self.assertTrue(is_policy_built_again(rpm(name), rpm(name, build=1)), name)
        changed_payload = served[:-1] + bytes([served[-1] ^ 1])
        for label, other in (
            ("other content", rpm(variant="security", build=1)),
            ("another number", rpm(release="64.el10", build=1)),
            ("another dependency", rpm(conflicts=["other-policy"], build=1)),
            ("another package", rpm("olivares-appliance-selinux", build=1)),
            ("a payload its header does not name", changed_payload),
            ("another lead", served[:80] + b"\0\2" + served[82:]),
        ):
            with self.subTest(label):
                self.assertFalse(is_policy_built_again(served, other))
                self.assertFalse(is_policy_built_again(other, served))
        # Every other package is one build for good.
        self.assertFalse(is_policy_built_again(rpm("olivares"), rpm("olivares", build=1)))

    def test_an_unchanged_policy_keeps_the_file_the_channel_serves(self) -> None:
        """One name, version and release of a policy package is one file, whichever release built it again."""
        runs = 0

        def inspect(inventory: str) -> tuple[subprocess.CompletedProcess[str], dict[str, object], Path]:
            nonlocal runs
            runs += 1
            existing = self.work / f"existing-{runs}"
            with LoopbackDirectoryServer(self.bucket_dir, pages=self.live_pages) as live:
                res, info = self._run_inspect(
                    live.base_url, inventory=inventory, existing_out=existing,
                    previous_out=self.work / f"previous-{runs}", use_descriptor=True,
                )
            return res, info or {}, existing

        def publish(version: str, policy: str, build: int, inventory: str = "community-paired") -> dict[str, set[str]]:
            if version != self.version or build != self.policy_build:
                self.version, self.policy_build = version, build
                self._build_assets(policy)
            before = self._snapshot_canonical_hashes()
            res, info, existing = inspect(inventory)
            self.assertEqual((res.returncode, info.get("action")), (0, "publish"), res.stdout + res.stderr)
            previous = self.work / f"previous-{runs}"
            self._render_and_promote(
                run_tag=f"policy-{runs}", inventory=inventory, stamp=f"policy-sig-{runs}", epoch=1_790_001_000 + 100 * runs,
                existing_rpm_dir=existing if info["existing_rpm_count"] else None,
                previous_dir=previous if previous.exists() else None,
            )
            after = self._snapshot_canonical_hashes()
            for rel in (rel for rel in before if rel.endswith((".deb", ".rpm", ".apk"))):
                self.assertEqual(after.get(rel), before[rel], f"publishing {version} altered {rel}")
            res, info, _ = inspect(inventory)
            self.assertEqual((res.returncode, info.get("action")), (0, "noop"), res.stdout + res.stderr)
            served = self._served_policies()
            for nevra, digests in served.items():
                self.assertEqual(len(digests), 1, f"{version} serves {nevra} as {len(digests)} files")
            return served

        six = publish("1.0.6", "63.el10", 1)
        self.assertEqual(sorted(six), ["olivares-appliance-selinux-1.0.0-63.el10", "olivares-selinux-1.0.0-63.el10"])
        # Built again by the next release, and again by that release's Server: the same files stay.
        self.assertEqual(publish("1.0.7", "63.el10", 2), six)
        self.assertEqual(publish("1.0.7", "63.el10", 2, "release"), six)
        self.assertEqual(publish("1.0.8", "63.el10", 3), six)
        # A served file that is gone cannot be compared: the run goes on with its own build and says so.
        for channel in ("stable", "security"):
            for path in (self.bucket_dir / channel / "rpm").rglob("olivares-selinux_1.0.8_linux_noarch.rpm"):
                path.rename(path.with_suffix(".gone"))
        self.version, self.policy_build = "1.0.9", 9
        self._build_assets("63.el10")
        res, info, existing = inspect("community-paired")
        self.assertEqual((res.returncode, info.get("existing_rpm_count")), (0, 1), res.stdout + res.stderr)
        self.assertEqual([path.name for path in existing.iterdir()], ["olivares-appliance-selinux_1.0.9_community_noarch.rpm"])
        self.assertIn("olivares-selinux_1.0.8_linux_noarch.rpm answers 404, so nothing shows whether olivares-selinux 1.0.0-63.el10 changed", res.stderr)
        for path in self.bucket_dir.rglob("*.gone"):
            path.rename(path.with_suffix(".rpm"))
        # A new number is a new file.
        nine = publish("1.0.9", "64.el10", 4)
        self.assertEqual(sorted(nine), ["olivares-appliance-selinux-1.0.0-64.el10", "olivares-selinux-1.0.0-64.el10"])

        # Another content under the number the channel serves is refused before anything is signed.
        self.version, self.policy_build, self.policy_variant = "1.0.10", 5, "security"
        self._build_assets("64.el10")
        res, info, existing = inspect("community-paired")
        self.assertEqual((res.returncode, info), (1, {}), res.stdout + res.stderr)
        self.assertRegex(res.stderr, r"olivares-(appliance-)?selinux 1\.0\.0-64\.el10 changed and kept its number")
        self.assertFalse(existing.exists())

    def test_install_pins_enforced_both_inventories_and_test_guard(self) -> None:
        # Assemble a valid test-key community-release tree first.
        publish_tree = self._render_and_promote(
            run_tag="pins-comm", inventory="community-release", stamp="pins-sig-0001", epoch=1790000300
        )

        # (1) Production publisher without --test-install-pins-script MUST refuse the test-key tree.
        prod_env = dict(self._publish_env())
        prod_env.pop("OLIVARES_PACKAGE_REPO_TEST_ONLY", None)
        no_flag = subprocess.run(
            [
                "bash", str(SCRIPTS / "publish-package-repositories.sh"),
                "--mode", "stage",
                "--bucket", "olivares-packages",
                "--tree", str(publish_tree),
                "--staging-id", "run-301-attempt-1",
            ],
            env=prod_env,
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(no_flag.returncode, 1, no_flag.stdout + no_flag.stderr)
        self.assertIn("differs from the digests pinned in scripts/install.sh", no_flag.stderr)

        # (2) --test-install-pins-script WITHOUT OLIVARES_PACKAGE_REPO_TEST_ONLY=1 MUST refuse.
        no_latch = subprocess.run(
            [
                "bash", str(SCRIPTS / "publish-package-repositories.sh"),
                "--mode", "stage",
                "--bucket", "olivares-packages",
                "--tree", str(publish_tree),
                "--staging-id", "run-302-attempt-1",
                "--test-install-pins-script", str(self.test_install_script),
            ],
            env=prod_env,
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(no_latch.returncode, 1, no_latch.stdout + no_latch.stderr)
        self.assertIn("OLIVARES_PACKAGE_REPO_TEST_ONLY=1", no_latch.stderr)

        # (3) Production-labeled assembly MUST enforce all three pins (repo_asc, apt_sources, apk_pub)
        # in BOTH community-release and release inventories.
        tracked_asc = ROOT / "packaging" / "windows" / "olivares-package-repository.asc"
        for inv in ("community-release", "release"):
            with self.subTest(prod_assembly_inventory=inv):
                run_dir = self.work / f"pins-prod-{inv}"
                run_dir.mkdir()
                rpm_tree = run_dir / "rpm-s3"
                src_assets = self.comm_dist if inv == "community-release" else self.full_assets
                self._run_checked(
                    [
                        "bash", str(SCRIPTS / "test-rpm-repository.sh"), "--fixture-publish-tree",
                        "--inventory", inv, "--assets", str(src_assets),
                        "--version", "1.0.6", "--key-dir", str(self.key_dir), "--out", str(rpm_tree),
                    ],
                    env=self._sign_env("pins-prod-sig"),
                )
                srv_args = (
                    ["--server-checksums", str(self.srv_dist / "SHA256SUMS-server"), "--server-artifact-dir", str(self.srv_dist)]
                    if inv == "release"
                    else []
                )
                for ch in ("stable", "security"):
                    ch_out = run_dir / f"repo-{ch}"
                    self._run_checked(
                        [
                            sys.executable, str(SCRIPTS / "render-package-repositories.py"),
                            "--checksums", str(self.comm_dist / "checksums.txt"),
                            "--artifact-dir", str(self.comm_dist),
                            *srv_args,
                            "--version", "1.0.6", "--channel", ch, "--inventory", inv,
                            "--source-date-epoch", "1790000310", "--valid-until-epoch", "1821536310",
                            "--out", str(ch_out), "--rpm-tree", str(rpm_tree),
                        ],
                        env=self._sign_env("pins-prod-sig"),
                    )
                    # Relabel rendered manifests to production and place the real tracked OpenPGP key so
                    # repo_asc + apt_sources match scripts/install.sh while apk_pub still differs!
                    m_path = ch_out / ch / "repository-manifest.json"
                    doc = json.loads(m_path.read_text(encoding="utf-8"))
                    doc["keys"]["environment"] = "production"
                    doc["keys"]["apk_public_key_name"] = "olivares-packages-apk.rsa.pub"
                    m_path.write_text(json.dumps(doc, indent=2) + "\n", encoding="utf-8")
                    shutil.copyfile(tracked_asc, ch_out / "keys" / "olivares-package-repository.asc")
                    shutil.copyfile(self.key_view / self.apk_key_name, ch_out / "keys" / "olivares-packages-apk.rsa.pub")
                prod_kv = run_dir / "key-view"
                prod_kv.mkdir(mode=0o755)
                shutil.copyfile(tracked_asc, prod_kv / "olivares-packages.asc")
                shutil.copyfile(self.key_view / "olivares-packages.gpg", prod_kv / "olivares-packages.gpg")
                shutil.copyfile(self.key_view / self.apk_key_name, prod_kv / "olivares-packages-apk.rsa.pub")
                for p in prod_kv.iterdir():
                    p.chmod(0o644)
                asm_out = run_dir / "assembled"
                res_apk = subprocess.run(
                    [
                        sys.executable, str(SCRIPTS / "assemble-package-repository-publish-tree.py"),
                        "--inventory", inv,
                        "--stable", str(run_dir / "repo-stable"),
                        "--security", str(run_dir / "repo-security"),
                        "--key-dir", str(prod_kv),
                        "--out", str(asm_out),
                    ],
                    capture_output=True,
                    text=True,
                    check=False,
                )
                self.assertEqual(res_apk.returncode, 1, res_apk.stdout + res_apk.stderr)
                self.assertIn("apk_pub_digest", res_apk.stderr)

                # Also verify --check-pins refuses wrong apk_pub on a production-manifest tree AND
                # refuses --test-install-script on a production-manifest tree even with TEST_ONLY=1.
                prod_tree = run_dir / "prod-tree"
                shutil.copytree(publish_tree, prod_tree)
                shutil.copyfile(tracked_asc, prod_tree / "olivares-packages.asc")
                shutil.copyfile(tracked_asc, prod_tree / "keys" / "olivares-package-repository.asc")
                (prod_tree / "olivares.sources").unlink()
                (prod_tree / "olivares.repo").unlink()
                self._run_checked(
                    [sys.executable, str(SCRIPTS / "assemble-package-repository-publish-tree.py"), "--write-user-files", str(prod_tree)]
                )
                for ch in ("stable", "security"):
                    mp = prod_tree / ch / "repository-manifest.json"
                    d = json.loads(mp.read_text(encoding="utf-8"))
                    d["keys"]["environment"] = "production"
                    mp.write_text(json.dumps(d, indent=2) + "\n", encoding="utf-8")
                res_chk_apk = subprocess.run(
                    [sys.executable, str(SCRIPTS / "assemble-package-repository-publish-tree.py"), "--check-pins", str(prod_tree)],
                    capture_output=True,
                    text=True,
                    check=False,
                )
                self.assertEqual(res_chk_apk.returncode, 1, res_chk_apk.stdout + res_chk_apk.stderr)
                self.assertIn("apk_pub_digest", res_chk_apk.stderr)

                res_bypass = subprocess.run(
                    [
                        sys.executable, str(SCRIPTS / "assemble-package-repository-publish-tree.py"),
                        "--check-pins", str(prod_tree),
                        "--test-install-script", str(self.test_install_script),
                    ],
                    env=dict(os.environ, OLIVARES_PACKAGE_REPO_TEST_ONLY="1"),
                    capture_output=True,
                    text=True,
                    check=False,
                )
                self.assertEqual(res_bypass.returncode, 1, res_bypass.stdout + res_bypass.stderr)
                self.assertIn("keys.environment == 'test'", res_bypass.stderr)

    def _build_signed_security_roots(self, version: str) -> Path:
        """Render a validly-signed security channel of VERSION with the same key for stale-root tests."""
        out = self.work / f"stale-{version}"
        out.mkdir()
        assets = out / "assets"
        self._run_checked(
            [
                sys.executable, str(SCRIPTS / "package_repository_test_fixtures.py"),
                "--out", str(assets), "--variant", "security",
                "--version", version, "--policy-version", "1.0.0", "--policy-release", "52.el10",
            ]
        )
        comm_100 = out / "comm"
        srv_100 = out / "srv"
        comm_100.mkdir()
        srv_100.mkdir()
        c_rows, s_rows = [], []
        for line in (assets / "checksums.txt").read_text(encoding="utf-8").splitlines():
            _, name = line.split("  ", 1)
            if name.startswith("olivares-appliance-"):
                shutil.copyfile(assets / name, srv_100 / name)
                s_rows.append(line)
            else:
                shutil.copyfile(assets / name, comm_100 / name)
                c_rows.append(line)
        (comm_100 / "checksums.txt").write_text("\n".join(c_rows) + "\n", encoding="utf-8")
        (srv_100 / "SHA256SUMS-server").write_text("\n".join(s_rows) + "\n", encoding="utf-8")
        rpm_100 = out / "rpm-s3"
        self._run_checked(
            [
                "bash", str(SCRIPTS / "test-rpm-repository.sh"), "--fixture-publish-tree",
                "--inventory", "release", "--assets", str(assets),
                "--version", version, "--key-dir", str(self.key_dir), "--out", str(rpm_100),
            ],
            env=self._sign_env("stale-100-sig"),
        )
        repo_sec = out / "repo-security"
        self._run_checked(
            [
                sys.executable, str(SCRIPTS / "render-package-repositories.py"),
                "--checksums", str(comm_100 / "checksums.txt"),
                "--artifact-dir", str(comm_100),
                "--server-checksums", str(srv_100 / "SHA256SUMS-server"),
                "--server-artifact-dir", str(srv_100),
                "--version", version, "--channel", "security", "--inventory", "release",
                "--source-date-epoch", "1789999000", "--valid-until-epoch", "1821535000",
                "--out", str(repo_sec), "--rpm-tree", str(rpm_100),
            ],
            env=self._sign_env("stale-100-sig"),
        )
        return repo_sec

    def test_broken_stale_half_promoted_never_noop(self) -> None:
        self._render_and_promote(run_tag="noop-full", inventory="release", stamp="noop-full-sig", epoch=1790000400)
        base_bucket = self.work / "noop-base-bucket"
        shutil.copytree(self.bucket_dir, base_bucket)
        base_pages = dict(self.live_pages)

        # Positive baseline: untouched promoted tree + pages is exact noop.
        with LoopbackDirectoryServer(base_bucket, pages=base_pages) as live:
            res_ok, info_ok = self._run_inspect(
                live.base_url, inventory="release", existing_out=self.work / "noop-ex-ok", use_descriptor=True
            )
        self.assertEqual(res_ok.returncode, 0, res_ok.stdout + res_ok.stderr)
        assert info_ok is not None
        self.assertEqual(info_ok["action"], "noop")

        # A channel whose Release does not send apt to the by-hash indexes, as published before they existed, is whole.
        plain_bucket = self.work / "noop-case-without-by-hash"
        shutil.copytree(base_bucket, plain_bucket)
        self._drop_apt_by_hash(plain_bucket)
        plain_pages = self._render_folder_pages(plain_bucket, self.work / "noop-pages-without-by-hash")
        with LoopbackDirectoryServer(plain_bucket, pages=plain_pages) as live:
            res_plain, info_plain = self._run_inspect(
                live.base_url, inventory="release", existing_out=self.work / "noop-ex-plain", use_descriptor=True
            )
        self.assertEqual(res_plain.returncode, 0, res_plain.stdout + res_plain.stderr)
        assert info_plain is not None
        self.assertEqual(info_plain["action"], "noop", f"without by-hash: {info_plain}")

        stale_100_sec = self._build_signed_security_roots("1.0.0")

        def mutate_and_expect_publish(name: str, mutate_fn) -> None:
            case_bucket = self.work / f"noop-case-{name}"
            shutil.copytree(base_bucket, case_bucket)
            case_pages = dict(base_pages)
            mutate_fn(case_bucket, case_pages)
            with LoopbackDirectoryServer(case_bucket, pages=case_pages) as live:
                res, info = self._run_inspect(
                    live.base_url, inventory="release", existing_out=self.work / f"noop-ex-{name}", use_descriptor=True
                )
            self.assertEqual(res.returncode, 0, f"{name}: rc={res.returncode}\n{res.stdout}\n{res.stderr}")
            assert info is not None
            self.assertEqual(info["action"], "publish", f"{name} wrongly returned {info['action']}: {info}")

        # (1)-(9) Missing indexes, checksums, delivery.json, .inventory.sha256, and folder pages.
        def rm_glob(pattern: str):
            def _mut(b: Path, _p: dict[str, bytes]) -> None:
                hits = list(b.glob(pattern))
                self.assertTrue(hits, f"no files matched {pattern}")
                for h in hits:
                    h.unlink()
            return _mut

        mutate_and_expect_publish("missing-security-apt-packages", rm_glob("security/apt/dists/security/main/binary-amd64/Packages*"))
        mutate_and_expect_publish("missing-stable-arm64-apt-packages", rm_glob("stable/apt/dists/stable/main/binary-arm64/Packages*"))
        mutate_and_expect_publish(
            "missing-stable-apt-by-hash", rm_glob("stable/apt/dists/stable/main/binary-amd64/by-hash/SHA256/*")
        )
        mutate_and_expect_publish("missing-security-rpm-primary", rm_glob("security/rpm/x86_64/repodata/*-primary.xml.gz"))
        mutate_and_expect_publish("missing-security-rpm-filelists", rm_glob("security/rpm/aarch64/repodata/*-filelists.xml.gz"))
        mutate_and_expect_publish("missing-security-rpm-other", rm_glob("security/rpm/aarch64/repodata/*-other.xml.gz"))
        mutate_and_expect_publish("missing-rpm-checksums", rm_glob("stable/rpm/x86_64/checksums.txt"))
        mutate_and_expect_publish("missing-rpm-delivery", rm_glob("security/rpm/x86_64/delivery.json"))
        mutate_and_expect_publish("missing-inventory-sha256", rm_glob(".inventory.sha256"))
        mutate_and_expect_publish("missing-root-index-page", lambda _b, p: p.pop("index.html"))
        mutate_and_expect_publish("missing-subfolder-page", lambda _b, p: p.pop("stable/rpm/x86_64/"))
        mutate_and_expect_publish(
            "stale-subfolder-page",
            lambda _b, p: p.__setitem__("stable/rpm/x86_64/", b"<!doctype html><html><body>stale 1.0.0</body></html>"),
        )
        mutate_and_expect_publish(
            "stale-olivares-repo",
            lambda b, _p: (b / "olivares.repo").write_text("[olivares]\nstale=1\n", encoding="utf-8"),
        )

        # (10)-(11) Validly-signed stale 1.0.0 security APT Release and APK APKINDEX.tar.gz -> publish (never noop).
        def sub_stale_apt(b: Path, _p: dict[str, bytes]) -> None:
            for fname in ("Release", "Release.gpg", "InRelease"):
                shutil.copyfile(
                    stale_100_sec / "security/apt/dists/security" / fname,
                    b / "security/apt/dists/security" / fname,
                )
        mutate_and_expect_publish("stale-100-security-apt", sub_stale_apt)

        def sub_stale_apk(b: Path, p: dict[str, bytes]) -> None:
            apk_rel = "security/apk/x86_64/APKINDEX.tar.gz"
            old_sha = hashlib.sha256((b / apk_rel).read_bytes()).hexdigest()
            shutil.copyfile(stale_100_sec / apk_rel, b / apk_rel)
            new_sha = hashlib.sha256((b / apk_rel).read_bytes()).hexdigest()
            # Keep .inventory.sha256 and the folder page consistent with the stale 1.0.0 APKINDEX
            # so APKINDEX V: version parsing independently catches the stale index.
            inv_path = b / ".inventory.sha256"
            inv_path.write_text(
                inv_path.read_text(encoding="utf-8").replace(f"{old_sha}  {apk_rel}", f"{new_sha}  {apk_rel}"),
                encoding="utf-8",
            )
            page_key = "security/apk/x86_64/"
            p[page_key] = p[page_key].replace(old_sha.encode("ascii"), new_sha.encode("ascii"))
        mutate_and_expect_publish("stale-100-security-apk", sub_stale_apk)

        # (12)-(14) Validly signed RPM repodata, with delivery.json, checksums.txt, .inventory.sha256
        # and the folder pages all agreeing with it, so only what the signed primary metadata says
        # is left to decide. Control first: the repodata of the other channel says the same release
        # and the same files, and the swap alone still reads as nothing to do.
        control_bucket = self.work / "noop-case-same-release-rpm-repodata"
        shutil.copytree(base_bucket, control_bucket)
        control_pages = dict(base_pages)
        self._swap_rpm_repodata(
            control_bucket, control_pages, "security/rpm/x86_64", base_bucket / "stable/rpm/x86_64/repodata"
        )
        with LoopbackDirectoryServer(control_bucket, pages=control_pages) as live:
            res_ctl, info_ctl = self._run_inspect(
                live.base_url, inventory="release", existing_out=self.work / "noop-ex-ctl", use_descriptor=True
            )
        self.assertEqual(res_ctl.returncode, 0, res_ctl.stdout + res_ctl.stderr)
        assert info_ctl is not None
        self.assertEqual(info_ctl["action"], "noop", f"swap control: {info_ctl}")

        # Repodata of release 1.0.0 (from before olivares-documents) -> publish.
        mutate_and_expect_publish(
            "stale-100-security-rpm",
            lambda b, p: self._swap_rpm_repodata(
                b, p, "security/rpm/x86_64", stale_100_sec / "security/rpm/x86_64/repodata"
            ),
        )

        # Repodata of another release with the same packages -> publish.
        same_shape_sec = self._build_signed_security_roots("1.0.7")
        mutate_and_expect_publish(
            "same-shape-security-rpm",
            lambda b, p: self._swap_rpm_repodata(
                b, p, "security/rpm/x86_64", same_shape_sec / "security/rpm/x86_64/repodata"
            ),
        )

        # Repodata of this release in the Community-only shape (three packages where five are
        # served) -> publish.
        comm_shape_tree = self.work / "comm-shape-rpm-tree"
        self._run_checked(
            [
                "bash", str(SCRIPTS / "test-rpm-repository.sh"), "--fixture-publish-tree",
                "--inventory", "community-release", "--assets", str(self.comm_dist),
                "--version", "1.0.6", "--key-dir", str(self.key_dir), "--out", str(comm_shape_tree),
            ],
            env=self._sign_env("comm-shape-sig"),
        )
        mutate_and_expect_publish(
            "community-shape-security-rpm",
            lambda b, p: self._swap_rpm_repodata(
                b, p, "security/rpm/x86_64", comm_shape_tree / "security/rpm/x86_64/repodata"
            ),
        )

        # (15) Half-promoted: RPMs for 1.0.6 uploaded, manifests still pointing to 1.0.0 (whose files this bucket never
        # held, so there is no earlier release to keep) -> publish reusing RPMs.
        def half_promoted(b: Path, _p: dict[str, bytes]) -> None:
            for ch in ("stable", "security"):
                # Replace manifest with validly signed 1.0.0 security manifest on security (and remove stable).
                if ch == "security":
                    shutil.copyfile(stale_100_sec / "security/repository-manifest.json", b / "security/repository-manifest.json")
                    shutil.copyfile(stale_100_sec / "security/repository-manifest.json.asc", b / "security/repository-manifest.json.asc")
                else:
                    (b / "stable/repository-manifest.json").unlink()
                    (b / "stable/repository-manifest.json.asc").unlink()
        case_hp = self.work / "noop-case-half-promoted"
        shutil.copytree(base_bucket, case_hp)
        half_promoted(case_hp, {})
        with LoopbackDirectoryServer(case_hp, pages=base_pages) as live:
            res_hp, info_hp = self._run_inspect(
                live.base_url, inventory="release", existing_out=self.work / "noop-ex-hp", use_descriptor=True
            )
        self.assertEqual(res_hp.returncode, 0, res_hp.stdout + res_hp.stderr)
        assert info_hp is not None
        self.assertEqual(info_hp["action"], "publish")
        self.assertEqual(info_hp["existing_rpm_count"], 7)
        self.assertEqual(info_hp["previous_version"], "")
        self.assertIn("no longer serves olivares_1.0.0_linux_arm64.apk of 1.0.0", res_hp.stderr)

    def test_tampered_channel_and_rpm_signatures_refuse(self) -> None:
        # Prepare a Run-1 (community-release) bucket and a Run-2 (full release) bucket to prove
        # live RPM tampering & signature defects refuse on BOTH Run 2 (reused_rpms) AND Run 3 (noop).
        self._render_and_promote(run_tag="tamper-r1", inventory="community-release", stamp="tamper-r1-sig", epoch=1790000500)
        r1_bucket = self.work / "tamper-r1-bucket"
        shutil.copytree(self.bucket_dir, r1_bucket)
        r1_pages = dict(self.live_pages)

        r1_existing = self.work / "tamper-r1-existing"
        with LoopbackDirectoryServer(r1_bucket, pages=r1_pages) as live:
            res_prep, _ = self._run_inspect(
                live.base_url, inventory="release", existing_out=r1_existing, use_descriptor=True
            )
        self.assertEqual(res_prep.returncode, 0, res_prep.stdout + res_prep.stderr)

        self._render_and_promote(
            run_tag="tamper-r2", inventory="release", stamp="tamper-r2-sig", epoch=1790000600,
            existing_rpm_dir=r1_existing,
        )
        r2_bucket = self.work / "tamper-r2-bucket"
        shutil.copytree(self.bucket_dir, r2_bucket)
        r2_pages = dict(self.live_pages)

        # Generate a foreign OpenPGP key for foreign-signed RPM tests.
        foreign_key = self.work / "foreign-key"
        self._run_checked(
            ["bash", str(SCRIPTS / "generate-package-repository-test-key.sh"), str(foreign_key)],
            env=dict(os.environ, OLIVARES_PACKAGE_REPO_TEST_ONLY="1", TMPDIR=str(self.work)),
        )
        foreign_rpm_tree = self.work / "foreign-rpm-tree"
        self._run_checked(
            [
                "bash", str(SCRIPTS / "test-rpm-repository.sh"), "--fixture-publish-tree",
                "--inventory", "community-release", "--assets", str(self.comm_dist),
                "--version", "1.0.6", "--key-dir", str(foreign_key), "--out", str(foreign_rpm_tree),
            ],
            env=dict(
                os.environ,
                TMPDIR=str(self.work),
                OLIVARES_PACKAGE_REPO_TEST_ONLY="1",
                OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE=str(foreign_key / "descriptor.json"),
                OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE=str(foreign_key / "openpgp-secret.asc"),
                STUB_RPMSIGN_STAMP="foreign-sig",
            ),
        )
        foreign_amd64 = (foreign_rpm_tree / "stable/rpm/x86_64/olivares_1.0.6_linux_amd64.rpm").read_bytes()

        def expect_refuse(
            name: str,
            src_bucket: Path,
            src_pages: dict[str, bytes],
            inventory: str,
            mutate_fn,
            needle: str,
            *,
            use_descriptor: bool = True,
        ) -> None:
            case_dir = self.work / f"tamper-refuse-{name}"
            shutil.copytree(src_bucket, case_dir)
            mutate_fn(case_dir)
            with LoopbackDirectoryServer(case_dir, pages=src_pages) as live:
                res, _ = self._run_inspect(
                    live.base_url,
                    inventory=inventory,
                    existing_out=self.work / f"tamper-ex-{name}",
                    use_descriptor=use_descriptor,
                )
            self.assertEqual(res.returncode, 1, f"{name}: expected rc=1, got rc={res.returncode}\n{res.stdout}\n{res.stderr}")
            self.assertIn(needle, res.stderr, f"{name}: stderr={res.stderr}")

        def flip_byte(path: Path, index: int) -> None:
            raw = bytearray(path.read_bytes())
            raw[index] ^= 0x01
            path.write_bytes(bytes(raw))

        # Test RPM tamper controls on BOTH Run 2 (reused_rpms -> inventory='release' on r1_bucket)
        # AND Run 3 (noop -> inventory='release' on r2_bucket).
        for phase, src_b, src_p in (("run2-reuse", r1_bucket, r1_pages), ("run3-noop", r2_bucket, r2_pages)):
            # 1-byte flip in live RPM payload in BOTH channels -> rc=1.
            def mut_rpm_payload(b: Path) -> None:
                for ch in ("stable", "security"):
                    flip_byte(b / f"{ch}/rpm/x86_64/olivares_1.0.6_linux_amd64.rpm", -1)
            expect_refuse(f"{phase}-rpm-payload", src_b, src_p, "release", mut_rpm_payload, "payload differs")

            # stable vs security 1-byte diff (re-sign one channel with different stamp) -> rc=1.
            alt_rpm_tree = self.work / f"alt-rpm-{phase}"
            self._run_checked(
                [
                    "bash", str(SCRIPTS / "test-rpm-repository.sh"), "--fixture-publish-tree",
                    "--inventory", "community-release", "--assets", str(self.comm_dist),
                    "--version", "1.0.6", "--key-dir", str(self.key_dir), "--out", str(alt_rpm_tree),
                ],
                env=self._sign_env(f"alt-sig-{phase}"),
            )
            alt_amd64 = (alt_rpm_tree / "stable/rpm/x86_64/olivares_1.0.6_linux_amd64.rpm").read_bytes()
            expect_refuse(
                f"{phase}-stable-vs-security-rpm",
                src_b,
                src_p,
                "release",
                lambda b, data=alt_amd64: (b / "security/rpm/x86_64/olivares_1.0.6_linux_amd64.rpm").write_bytes(data),
                "differs across published channels",
            )

            # 1-byte flip in live RPM lead reserved bytes in BOTH channels -> rc=1.
            def mut_rpm_lead(b: Path) -> None:
                for ch in ("stable", "security"):
                    flip_byte(b / f"{ch}/rpm/x86_64/olivares_1.0.6_linux_amd64.rpm", 85)
            expect_refuse(f"{phase}-rpm-lead-reserved", src_b, src_p, "release", mut_rpm_lead, "lead reserved")

            # 1-byte flip in the rest of the live RPM lead in BOTH channels -> rc=1. No signature or
            # digest of an RPM covers its lead: the architecture number (8), the name (10) and the
            # OS number (76) are held to the release asset's lead, the signature type (78) to 5.
            for lead_offset, lead_needle in (
                (8, "lead differs"),
                (10, "lead differs"),
                (76, "lead differs"),
                (78, "lead signature type"),
            ):
                def mut_rpm_lead_at(b: Path, offset: int = lead_offset) -> None:
                    for ch in ("stable", "security"):
                        flip_byte(b / f"{ch}/rpm/x86_64/olivares_1.0.6_linux_amd64.rpm", offset)
                expect_refuse(
                    f"{phase}-rpm-lead-{lead_offset}", src_b, src_p, "release", mut_rpm_lead_at, lead_needle
                )

            # The same package signed again by the repository key, in BOTH channels -> rc=1. Lead,
            # payload and signature all hold; it is not the file the signed manifest records.
            def mut_rpm_signed_again(b: Path, data: bytes = alt_amd64) -> None:
                for ch in ("stable", "security"):
                    (b / f"{ch}/rpm/x86_64/olivares_1.0.6_linux_amd64.rpm").write_bytes(data)
            expect_refuse(
                f"{phase}-rpm-signed-again", src_b, src_p, "release", mut_rpm_signed_again,
                "is not the file recorded by the signed",
            )

            # 1-byte flip inside live RPM OpenPGP signature packet (tag 268) in BOTH channels -> rc=1.
            def mut_rpm_sig(b: Path) -> None:
                for ch in ("stable", "security"):
                    # Offset 96 + 16 (sig hdr) + 32 (2 index entries) + 20 (inside RSA signature packet).
                    flip_byte(b / f"{ch}/rpm/x86_64/olivares_1.0.6_linux_amd64.rpm", 96 + 16 + 32 + 20)
            expect_refuse(f"{phase}-rpm-sig-flip", src_b, src_p, "release", mut_rpm_sig, "signature failed")

            # Live RPM signed by a foreign OpenPGP key in BOTH channels -> rc=1.
            def mut_rpm_foreign(b: Path) -> None:
                for ch in ("stable", "security"):
                    (b / f"{ch}/rpm/x86_64/olivares_1.0.6_linux_amd64.rpm").write_bytes(foreign_amd64)
            expect_refuse(f"{phase}-rpm-foreign-key", src_b, src_p, "release", mut_rpm_foreign, "signature failed")

            # Unsigned live RPM (raw release asset with empty signature header) in BOTH channels -> rc=1.
            unsigned_amd64 = (self.comm_dist / "olivares_1.0.6_linux_amd64.rpm").read_bytes()
            def mut_rpm_unsigned(b: Path, data=unsigned_amd64) -> None:
                for ch in ("stable", "security"):
                    (b / f"{ch}/rpm/x86_64/olivares_1.0.6_linux_amd64.rpm").write_bytes(data)
            expect_refuse(f"{phase}-rpm-unsigned", src_b, src_p, "release", mut_rpm_unsigned, "no OpenPGP signature")

        # RPMs uploaded and no manifest yet (a promotion that stopped half way): no signed record
        # names the live RPM, and one changed lead byte in BOTH channels still refuses.
        for lead_offset in (8, 10, 76):
            def mut_rpm_lead_no_manifest(b: Path, offset: int = lead_offset) -> None:
                for ch in ("stable", "security"):
                    (b / f"{ch}/repository-manifest.json").unlink()
                    (b / f"{ch}/repository-manifest.json.asc").unlink()
                    flip_byte(b / f"{ch}/rpm/x86_64/olivares_1.0.6_linux_amd64.rpm", offset)
            expect_refuse(
                f"no-manifest-rpm-lead-{lead_offset}", r2_bucket, r2_pages, "release",
                mut_rpm_lead_no_manifest, "lead differs",
            )

        # Tampered live immutable .deb and .apk -> rc=1.
        expect_refuse(
            "tampered-deb", r2_bucket, r2_pages, "release",
            lambda b: flip_byte(b / "stable/apt/pool/main/o/olivares/olivares_1.0.6_linux_amd64.deb", -1),
            "live immutable package",
        )
        expect_refuse(
            "tampered-apk", r2_bucket, r2_pages, "release",
            lambda b: flip_byte(b / "security/apk/x86_64/olivares-1.0.6-r0.apk", -1),
            "live immutable package",
        )

        # Tampered live immutable keys (in --key-descriptor mode AND --apk-key mode) -> rc=1.
        expect_refuse(
            "tampered-openpgp-asc", r2_bucket, r2_pages, "release",
            lambda b: (b / "olivares-packages.asc").write_bytes(b"tampered\n"),
            "live immutable OpenPGP key",
        )
        expect_refuse(
            "tampered-apk-key-descriptor", r2_bucket, r2_pages, "release",
            lambda b: (b / f"keys/{self.apk_key_name}").write_bytes(b"tampered\n"),
            "live immutable APK key",
            use_descriptor=True,
        )
        expect_refuse(
            "tampered-apk-key-explicit", r2_bucket, r2_pages, "release",
            lambda b: (b / f"keys/{self.apk_key_name}").write_bytes(b"tampered\n"),
            "live immutable APK key",
            use_descriptor=False,
        )

        # Tampered metadata signatures and mismatched index bytes -> rc=1.
        expect_refuse(
            "tampered-manifest-sig", r2_bucket, r2_pages, "release",
            lambda b: (b / "stable/repository-manifest.json").write_bytes((b / "stable/repository-manifest.json").read_bytes() + b" "),
            "signature does not verify",
        )
        expect_refuse(
            "tampered-apt-release-gpg", r2_bucket, r2_pages, "release",
            lambda b: (b / "stable/apt/dists/stable/Release.gpg").write_bytes(b"bad sig\n"),
            "Release.gpg signature failed",
        )
        expect_refuse(
            "tampered-apt-inrelease", r2_bucket, r2_pages, "release",
            lambda b: (b / "security/apt/dists/security/InRelease").write_bytes(
                (b / "security/apt/dists/security/InRelease").read_bytes().replace(b"Suite: security", b"Suite: tampered")
            ),
            "InRelease signature or cleartext failed",
        )
        expect_refuse(
            "tampered-apt-packages", r2_bucket, r2_pages, "release",
            lambda b: (b / "stable/apt/dists/stable/main/binary-amd64/Packages").write_bytes(b"tampered\n"),
            "disagrees with signed",
        )
        def mut_apt_by_hash(b: Path) -> None:
            for index in (b / "security/apt/dists/security/main/binary-arm64/by-hash/SHA256").iterdir():
                index.write_bytes(b"tampered\n")

        expect_refuse(
            "tampered-apt-by-hash", r2_bucket, r2_pages, "release", mut_apt_by_hash,
            "disagrees with signed",
        )
        expect_refuse(
            "tampered-apkindex-sig", r2_bucket, r2_pages, "release",
            lambda b: flip_byte(b / "security/apk/aarch64/APKINDEX.tar.gz", -1),
            "APKINDEX.tar.gz signature or archive framing failed",
        )
        # Validly-signed APKINDEX.tar.gz at version 1.0.6 with wrong C: control hash -> rc=1.
        def mut_apkindex_bad_checksum(b: Path) -> None:
            import gzip, io, tarfile
            if str(SCRIPTS) not in sys.path:
                sys.path.insert(0, str(SCRIPTS))
            from package_repository_lib import gzip_members
            idx_path = b / "security/apk/x86_64/APKINDEX.tar.gz"
            members = gzip_members(idx_path.read_bytes())
            with tarfile.open(fileobj=io.BytesIO(members[1][1]), mode="r:") as arc:
                info = arc.getmember("APKINDEX")
                payload = arc.extractfile(info).read()
            payload = re.sub(rb"(?m)^C:.*$", b"C:Q1AAAAAAAAAAAAAAAAAAAAAAAAAAA=", payload)
            info.size = len(payload)
            out_tar = io.BytesIO()
            with tarfile.open(fileobj=out_tar, mode="w:") as arc:
                arc.addfile(info, io.BytesIO(payload))
            data_gz = gzip.compress(out_tar.getvalue(), mtime=1)
            sig_bytes = subprocess.run(
                ["openssl", "dgst", "-sha256", "-sign", str(self.key_dir / "apk-private.pem")],
                input=data_gz, capture_output=True, check=True,
            ).stdout
            with tarfile.open(fileobj=io.BytesIO(members[0][1]), mode="r:") as arc:
                sig_info = arc.getmembers()[0]
            sig_info.size = len(sig_bytes)
            sig_tar = io.BytesIO()
            with tarfile.open(fileobj=sig_tar, mode="w:") as arc:
                arc.addfile(sig_info, io.BytesIO(sig_bytes))
            idx_path.write_bytes(gzip.compress(sig_tar.getvalue(), mtime=1) + data_gz)
        expect_refuse(
            "tampered-apkindex-checksum-valid-sig", r2_bucket, r2_pages, "release",
            mut_apkindex_bad_checksum,
            "APKINDEX.tar.gz entry does not bind",
        )
        expect_refuse(
            "tampered-repomd-sig", r2_bucket, r2_pages, "release",
            lambda b: (b / "security/rpm/x86_64/repodata/repomd.xml.asc").write_bytes(b"bad sig\n"),
            "repomd.xml.asc signature failed",
        )
        def mut_primary_bytes(b: Path) -> None:
            import xml.etree.ElementTree as ET
            repomd = ET.parse(b / "stable/rpm/x86_64/repodata/repomd.xml").getroot()
            loc = repomd.find(
                "{http://linux.duke.edu/metadata/repo}data[@type='primary']/"
                "{http://linux.duke.edu/metadata/repo}location"
            )
            self.assertIsNotNone(loc)
            href = loc.attrib["href"]
            flip_byte(b / "stable/rpm/x86_64" / href, -1)
        expect_refuse(
            "tampered-primary-xml", r2_bucket, r2_pages, "release",
            mut_primary_bytes,
            "checksum disagrees with signed",
        )

        # Primary metadata that names this release and its packages but not their exact files,
        # signed again with the repository key: the signature of repomd.xml and its checksums of
        # the primary file hold, so only the binding of each package to its live RPM can refuse.
        def resigned_primary(was: bytes, now: bytes):
            def _mut(b: Path) -> None:
                def sha(data: bytes) -> str:
                    return hashlib.sha256(data).hexdigest()

                repodata = b / "security/rpm/x86_64/repodata"
                repomd_path = repodata / "repomd.xml"
                text = repomd_path.read_text(encoding="utf-8")
                start = text.index('<data type="primary">')
                end = text.index("</data>", start)
                entry = text[start:end]
                (href,) = re.findall(r'<location href="repodata/([^"]+)"/>', entry)
                old_gz = (repodata / href).read_bytes()
                old_xml = gzip.decompress(old_gz)
                self.assertEqual(old_xml.count(was), 1, old_xml)
                new_xml = old_xml.replace(was, now)
                new_gz = gzip.compress(new_xml, mtime=0)
                (repodata / f"{sha(new_gz)}-primary.xml.gz").write_bytes(new_gz)
                for old_value, new_value in (
                    (sha(old_gz), sha(new_gz)),
                    (sha(old_xml), sha(new_xml)),
                    (f"<size>{len(old_gz)}</size>", f"<size>{len(new_gz)}</size>"),
                    (f"<open-size>{len(old_xml)}</open-size>", f"<open-size>{len(new_xml)}</open-size>"),
                ):
                    self.assertIn(old_value, entry)
                    entry = entry.replace(old_value, new_value)
                repomd_path.write_text(text[:start] + entry + text[end:], encoding="utf-8")
                self._sign_detached(repomd_path)
            return _mut

        live_amd64_sha = hashlib.sha256(
            (r2_bucket / "security/rpm/x86_64/olivares_1.0.6_linux_amd64.rpm").read_bytes()
        ).hexdigest()
        expect_refuse(
            "resigned-primary-other-digest", r2_bucket, r2_pages, "release",
            resigned_primary(live_amd64_sha.encode("ascii"), b"0" * 64),
            "primary metadata does not bind olivares_1.0.6_linux_amd64.rpm",
        )
        expect_refuse(
            "resigned-primary-other-release", r2_bucket, r2_pages, "release",
            resigned_primary(
                b'<name>olivares-selinux</name><arch>noarch</arch><version epoch="0" ver="1.0.0" rel="52.el10"/>',
                b'<name>olivares-selinux</name><arch>noarch</arch><version epoch="0" ver="1.0.0" rel="53.el10"/>',
            ),
            "primary metadata does not bind olivares-selinux_1.0.6_linux_noarch.rpm",
        )


class EvrCeilingAndShapeContractTests(unittest.TestCase):
    """Pin SERVER_BASELINE_POLICY_EVR boundaries and single-source published channel shapes."""

    def test_evr_ceiling_boundaries_and_two_line_refusal_message(self) -> None:
        if str(SCRIPTS) not in sys.path:
            sys.path.insert(0, str(SCRIPTS))
        from package_repository_lib import (
            APPLIANCE_BASE_PACKAGE,
            APPLIANCE_POLICY_PACKAGE,
            POLICY_PACKAGE,
            SERVER_BASELINE_POLICY_EVR,
            ContractError,
            Package,
            infer_published_inventory,
            published_record_counts,
            validate_shared_rpm_packages,
        )

        # olivares-documents came with 1.0.6: an older release, read, verified or published today, has none.
        for versions, counts in (
            (("1.0.0", "1.0.5"), {"community-release": 8, "community-paired": 9, "release": 10}),
            (("1.0.6", "1.0.10", "1.1.0", "2.0.0"), {"community-release": 12, "community-paired": 13, "release": 14}),
        ):
            for version in versions:
                with self.subTest(version=version):
                    self.assertEqual(published_record_counts(version), counts)
                    for inventory, count in counts.items():
                        self.assertEqual(infer_published_inventory(count, version), inventory)
                    for bad_count in {0, *range(7, 16)} - set(counts.values()):
                        with self.assertRaises(ContractError):
                            infer_published_inventory(bad_count, version)
        for malformed in ("", "1.0", "v1.0.6", "1.0.6-rc.1", "01.0.6", "None"):
            with self.subTest(version=malformed), self.assertRaises(ContractError):
                infer_published_inventory(12, malformed)

        def make_pkg(name: str, arch: str, ver: str, rel: str, epoch: int = 0) -> Package:
            return Package(
                source_name=f"{name}_1.0.1_linux_{arch}.rpm",
                source_path=Path("/dev/null"),
                format="rpm",
                asset_arch="amd64" if arch == "x86_64" else arch,
                name=name,
                version=ver,
                release=rel,
                epoch=epoch,
                arch=arch,
                sha256="0" * 64,
                size=1,
            )

        oli = make_pkg("olivares", "x86_64", "1.0.1", "1")

        # At or below 0:1.0.0-52.el10 -> allowed in community-release.
        for epoch, ver, rel in ((0, "1.0.0", "51.el10"), (0, "1.0.0", "52.el10")):
            validate_shared_rpm_packages(
                [oli, make_pkg(POLICY_PACKAGE, "noarch", ver, rel, epoch)],
                require_server_pair=False,
                max_unpaired_policy_evr=SERVER_BASELINE_POLICY_EVR,
            )

        # Above 0:1.0.0-52.el10 (ceiling+1, numeric > lexicographic, version bump, epoch bump) -> refused with 2-line message.
        for epoch, ver, rel in (
            (0, "1.0.0", "53.el10"),
            (0, "1.0.0", "100.el10"),
            (0, "1.0.1", "1.el10"),
            (1, "0.9.0", "1.el10"),
        ):
            with self.subTest(evr=(epoch, ver, rel)):
                with self.assertRaises(ContractError) as ctx:
                    validate_shared_rpm_packages(
                        [oli, make_pkg(POLICY_PACKAGE, "noarch", ver, rel, epoch)],
                        require_server_pair=False,
                        max_unpaired_policy_evr=SERVER_BASELINE_POLICY_EVR,
                    )
                msg = str(ctx.exception)
                self.assertEqual(len(msg.splitlines()), 2, msg)
                self.assertIn("best=True", msg)
                self.assertIn("Wait for the matching olivares-server release", msg)
                self.assertIn("SERVER_BASELINE_POLICY_EVR", msg)

        # Half Server pair (olivares-appliance-base without olivares-appliance-selinux) -> refused.
        with self.assertRaises(ContractError):
            validate_shared_rpm_packages(
                [
                    oli,
                    make_pkg(POLICY_PACKAGE, "noarch", "1.0.0", "52.el10"),
                    make_pkg(APPLIANCE_BASE_PACKAGE, "x86_64", "1.0.1", "1"),
                ],
                require_server_pair=False,
                max_unpaired_policy_evr=SERVER_BASELINE_POLICY_EVR,
            )

        # The paired shape is both policies at one EVR, past the ceiling too, and nothing else of the Server's.
        policy = make_pkg(POLICY_PACKAGE, "noarch", "1.0.0", "62.el10")
        appliance = make_pkg(APPLIANCE_POLICY_PACKAGE, "noarch", "1.0.0", "62.el10")
        base = make_pkg(APPLIANCE_BASE_PACKAGE, "x86_64", "1.0.1", "1")
        validate_shared_rpm_packages([oli, policy, appliance], require_policy_pair_only=True)
        for name, packages in (
            ("one policy alone", [oli, policy]),
            ("the appliance policy alone", [oli, appliance]),
            ("two EVRs", [oli, policy, make_pkg(APPLIANCE_POLICY_PACKAGE, "noarch", "1.0.0", "61.el10")]),
            ("a base", [oli, policy, appliance, base]),
        ):
            with self.subTest(paired=name), self.assertRaises(ContractError):
                validate_shared_rpm_packages(packages, require_policy_pair_only=True)
        # Nor does another shape accept it.
        for flags in ({"require_server_pair": True}, {"max_unpaired_policy_evr": SERVER_BASELINE_POLICY_EVR}):
            with self.subTest(**{k: str(v) for k, v in flags.items()}), self.assertRaises(ContractError):
                validate_shared_rpm_packages([oli, policy, appliance], **flags)


if __name__ == "__main__":
    unittest.main(verbosity=2)
