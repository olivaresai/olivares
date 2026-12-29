#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Offline battery of scripts/package-repository-index.py.

It renders the pages of a publish tree laid out as the 1.0.0 repository is (stable and security, apt, rpm and apk, the
keys and the two files a host adds the repository with) with this repository's own docs/INSTALL-OTHER-WAYS.md, and holds them to what a
person needs: the root page says what the repository is and carries its install commands byte for byte, every
folder has a page whose links reach its files and folders, and every page is well-formed HTML with a viewport, light and
dark, and no external asset. publish runs against a loopback stub of Cloudflare's R2 REST API, check against a stubbed
fetch. Nothing here reaches the network.

Exit 0 clean · 1 a finding.
"""
from __future__ import annotations

import contextlib
import hashlib
import http.server
import importlib.util
import io
import os
import re
import subprocess
import sys
import tempfile
import threading
import unittest
import urllib.parse
from html.parser import HTMLParser
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "scripts/package-repository-index.py"
spec = importlib.util.spec_from_file_location("package_repository_index", SCRIPT)
pri = importlib.util.module_from_spec(spec)
spec.loader.exec_module(pri)
README = (ROOT / "docs/INSTALL-OTHER-WAYS.md").read_text(encoding="utf-8")
ACCOUNT = "0" * 31 + "1"

TREE = [
    "olivares-packages.asc", "olivares-packages.gpg", "olivares-packages-apk.rsa.pub", "olivares.repo", "olivares.sources",
    "keys/olivares-package-repository.asc", "keys/olivares-packages-apk.rsa.pub",
]
for channel in ("stable", "security"):
    TREE += [
        f"{channel}/repository-manifest.json", f"{channel}/repository-manifest.json.asc",
        f"{channel}/apk/x86_64/APKINDEX.tar.gz", f"{channel}/apk/x86_64/olivares-1.0.0.apk",
        f"{channel}/apk/aarch64/APKINDEX.tar.gz", f"{channel}/apk/aarch64/olivares-1.0.0.apk",
        f"{channel}/apt/dists/{channel}/InRelease", f"{channel}/apt/dists/{channel}/Release",
        f"{channel}/apt/dists/{channel}/Release.gpg",
        f"{channel}/apt/dists/{channel}/main/binary-amd64/Packages", f"{channel}/apt/dists/{channel}/main/binary-amd64/Packages.gz",
        f"{channel}/apt/pool/main/o/olivares/olivares_1.0.0_linux_amd64.deb",
        f"{channel}/rpm/x86_64/olivares_1.0.0_linux_amd64.rpm", f"{channel}/rpm/x86_64/repodata/repomd.xml",
        f"{channel}/rpm/x86_64/repodata/repomd.xml.asc", f"{channel}/rpm/x86_64/checksums.txt",
    ]

VOID = {"meta", "br", "hr", "img", "input", "link", "wbr", "source"}


class Shape(HTMLParser):
    def __init__(self) -> None:
        super().__init__()
        self.stack: list[str] = []
        self.errors: list[str] = []
        self.tags: list[tuple[str, dict]] = []
        self.style = ""
        self.pre: list[str] = []
        self._style = self._pre = False

    def handle_starttag(self, tag, attrs):
        self.tags.append((tag, dict(attrs)))
        self._style |= tag == "style"
        if tag == "code" and self.stack[-1:] == ["pre"]:
            self._pre = True
            self.pre.append("")
        if tag not in VOID:
            self.stack.append(tag)

    def handle_endtag(self, tag):
        if tag == "style":
            self._style = False
        if tag == "code":
            self._pre = False
        if not self.stack or self.stack[-1] != tag:
            self.errors.append(f"</{tag}> closes {self.stack[-1:] or 'nothing'}")
        else:
            self.stack.pop()

    def handle_data(self, data):
        if self._style:
            self.style += data
        if self._pre:
            self.pre[-1] += data


def shape(text: str) -> Shape:
    parser = Shape()
    parser.feed(text)
    parser.close()
    return parser


def make_tree(root: Path) -> None:
    for rel in TREE:
        path = root / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(f"content of {rel}\n".encode())


class Render(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.tree = Path(self.tmp.name) / "tree"
        make_tree(self.tree)
        self.pages = pri.render(self.tree, README)

    def tearDown(self):
        self.tmp.cleanup()

    def test_one_page_per_folder_and_the_root(self):
        folders = {str(Path(rel).parent) for rel in TREE} - {"."}
        for folder in list(folders):
            while "/" in folder:
                folder = folder.rsplit("/", 1)[0]
                folders.add(folder)
        self.assertEqual(set(self.pages), {"index.html"} | {f + "/" for f in folders})

    def test_the_root_carries_the_readme_install_commands_byte_for_byte(self):
        text = self.pages["index.html"]
        blocks = re.findall(r"(?m)^[^\n*]*\*\*([^*\n]+)\*\*[^\n]*, from the signed package repository[^\n]*:\s*\n+```sh\n(.*?)\n```", README, re.S)
        self.assertGreaterEqual(len(blocks), 4)
        self.assertEqual(shape(text).pre, [body for _, body in blocks])
        for systems, _ in blocks:
            self.assertIn(f"<h2>{systems}</h2>", text)
        self.assertIn("<h2>openSUSE Leap 16.0</h2>", text)
        for command in (
            "sudo dnf install -y olivares",
            "sudo apt update && sudo apt install -y olivares",
            "sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository",
            "sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.repo -o /etc/zypp/repos.d/olivares.repo",
            "sudo zypper --non-interactive refresh olivares && sudo zypper --non-interactive install olivares",
            "apk update && apk add olivares",
        ):
            self.assertIn(command, "\n".join(shape(text).pre))
        self.assertIn(
            '<p class="mu">Published release package outside the qualified host list in '
            f'<a href="{pri.SUPPORTED_SYSTEMS}"><code>packaging/supported-systems.json</code></a>.</p>',
            text,
        )
        self.assertIn("Run as root (a new Alpine has no <code>sudo</code>).", text)
        # Qualifier comes from the README lead and is HTML-escaped.
        mutated = README.replace(
            "outside the qualified host list in `packaging/supported-systems.json`",
            "outside <script>alert(1)</script> `packaging/supported-systems.json`",
        )
        mutated_page = pri.render(self.tree, mutated)["index.html"]
        self.assertNotIn("<script>", mutated_page)
        self.assertIn("&lt;script&gt;alert(1)&lt;/script&gt;", mutated_page)
        self.assertIn("AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8", text)
        self.assertIn("Signed apt, dnf, zypper and apk repositories of Olivares AI Community", text)
        links = pri.page_links("index.html", text, pri.ORIGIN)
        for want in ("https://packages.olivares.ai/stable/", "https://packages.olivares.ai/security/",
                     "https://packages.olivares.ai/keys/", "https://packages.olivares.ai/olivares.repo",
                     "https://packages.olivares.ai/olivares-packages.asc", pri.INSTALL.split("#")[0],
                     pri.DOCS, pri.SUPPORTED_SYSTEMS):
            self.assertIn(want, links)

    def test_every_link_of_every_page_reaches_a_page_or_a_file(self):
        targets = {f"{pri.ORIGIN}/{rel}" for rel in TREE} | {f"{pri.ORIGIN}/{key}" for key in self.pages}
        for key, text in self.pages.items():
            for link in pri.page_links(key, text, pri.ORIGIN):
                if link.startswith(pri.ORIGIN):
                    self.assertIn(link, targets, (key, link))
                else:
                    self.assertIn(link, (pri.INSTALL.split("#")[0], pri.DOCS, pri.REPO, pri.SUPPORTED_SYSTEMS), (key, link))

    def test_a_folder_lists_its_files_with_size_and_digest_and_links_up(self):
        key = "stable/apt/pool/main/o/olivares/"
        text = self.pages[key]
        rel = "stable/apt/pool/main/o/olivares/olivares_1.0.0_linux_amd64.deb"
        self.assertIn(hashlib.sha256(f"content of {rel}\n".encode()).hexdigest(), text)
        links = pri.page_links(key, text, pri.ORIGIN)
        self.assertIn(f"{pri.ORIGIN}/{rel}", links)
        self.assertIn(f"{pri.ORIGIN}/index.html", links)
        self.assertIn(f"{pri.ORIGIN}/stable/apt/", links)
        self.assertIn(f"{pri.ORIGIN}/stable/", links)
        self.assertIn("Part of the apt repository of the stable channel.", text)
        stable = pri.page_links("stable/", self.pages["stable/"], pri.ORIGIN)
        self.assertEqual([l for l in stable if l.endswith(("/rpm/", "/apt/", "/apk/"))],
                         [f"{pri.ORIGIN}/stable/rpm/", f"{pri.ORIGIN}/stable/apt/", f"{pri.ORIGIN}/stable/apk/"])
        self.assertIn("The dnf and zypper repository for AlmaLinux, RHEL, Rocky Linux, Fedora and openSUSE Leap", self.pages["stable/rpm/"])
        self.assertIn("Security releases only.", self.pages["security/"])

    def test_correct_html_for_a_phone_light_and_dark_with_no_external_asset(self):
        for key, text in self.pages.items():
            parsed = shape(text)
            self.assertTrue(text.startswith("<!doctype html>\n<html lang=\"en\">"), key)
            self.assertEqual((parsed.errors, parsed.stack), ([], []), key)
            names = [tag for tag, _ in parsed.tags]
            self.assertEqual((names.count("title"), names.count("h1")), (1, 1), key)
            self.assertIn(("meta", {"name": "viewport", "content": "width=device-width,initial-scale=1"}), parsed.tags)
            self.assertIn("prefers-color-scheme:dark", parsed.style)
            self.assertIn("max-width:640px", parsed.style)
            for tag, attrs in parsed.tags:
                self.assertNotIn(tag, ("script", "link", "img", "iframe", "object"), key)
                self.assertFalse({"src", "srcset", "style"} & set(attrs), (key, tag, attrs))
            for absent in ("url(", "@import", "http"):
                self.assertNotIn(absent, parsed.style, key)

    def test_refusals(self):
        with self.assertRaises(pri.Refused):
            pri.install_blocks(README.replace("sudo dnf install -y olivares", "sudo yum install -y olivares"))
        with self.assertRaises(pri.Refused):
            pri.install_blocks(README.replace("sudo zypper --non-interactive install olivares", "sudo yast2 -i olivares"))
        with self.assertRaises(pri.Refused):
            pri.install_blocks(re.sub(r"(?m)^The OpenPGP repository key's fingerprint is .*$", "", README))
        (self.tree / "index.html").write_text("x")
        with self.assertRaises(pri.Refused):
            pri.render(self.tree, README)
        (self.tree / "index.html").unlink()
        (self.tree / "stable/link").symlink_to(self.tree / "olivares.repo")
        with self.assertRaises(pri.Refused):
            pri.render(self.tree, README)

    def test_the_cli_writes_pages_and_keys_and_the_root_goes_last(self):
        out = Path(self.tmp.name) / "out"
        run = subprocess.run([sys.executable, "-I", str(SCRIPT), "render", "--tree", str(self.tree), "--readme",
                              str(ROOT / "docs/INSTALL-OTHER-WAYS.md"), "--out", str(out)], capture_output=True, text=True)
        self.assertEqual(run.returncode, 0, run.stderr)
        rows = [row.split("\t") for row in (out / "keys.tsv").read_text().splitlines()]
        self.assertIn(["index.html", "index.html", "text/html; charset=utf-8"], rows)
        self.assertIn(["stable/apt/dists/stable/", "stable_apt_dists_stable.html", "text/html; charset=utf-8"], rows)
        order = pri.put_order(pri.read_pages(out))
        self.assertEqual(order[-1], "index.html")
        self.assertEqual(order[0].count("/"), max(k.count("/") for k in order))


class Check(unittest.TestCase):
    def run_check(self, statuses):
        with tempfile.TemporaryDirectory() as tmp:
            make_tree(Path(tmp) / "tree")
            pri.write_pages(pri.render(Path(tmp) / "tree", README), Path(tmp) / "out")
            asked = []

            def fetch(url):
                asked.append(url)
                return statuses.get(url, (200, "text/html" if url.endswith(("/", ".html")) else "application/octet-stream", ""))

            with mock.patch.object(pri, "fetch_status", side_effect=fetch), contextlib.redirect_stdout(io.StringIO()), \
                    contextlib.redirect_stderr(io.StringIO()) as err:
                return pri.cmd_check(mock.Mock(out=f"{tmp}/out", origin=pri.ORIGIN)), asked, err.getvalue()

    def test_clean(self):
        rc, asked, _ = self.run_check({})
        self.assertEqual(rc, 0)
        self.assertIn("https://packages.olivares.ai/index.html", asked)
        self.assertIn("https://packages.olivares.ai/stable/apt/pool/main/o/olivares/", asked)
        self.assertIn("https://packages.olivares.ai/stable/apt/pool/main/o/olivares/olivares_1.0.0_linux_amd64.deb", asked)
        self.assertEqual(len(asked), len(set(asked)))

    def test_a_404_is_broken_and_no_answer_could_not_look(self):
        rc, _, err = self.run_check({"https://packages.olivares.ai/keys/": (404, "text/html", "")})
        self.assertEqual(rc, 1)
        self.assertIn("BROKEN https://packages.olivares.ai/keys/", err)
        rc, _, _ = self.run_check({"https://packages.olivares.ai/stable/": (200, "application/octet-stream", "")})
        self.assertEqual(rc, 1)
        rc, _, err = self.run_check({"https://docs.olivares.ai/": (None, "", "timed out")})
        self.assertEqual(rc, 2)


class StubR2(http.server.BaseHTTPRequestHandler):
    objects: dict[str, tuple[bytes, str, str]] = {}
    puts: list[str] = []
    prefix = f"/client/v4/accounts/{ACCOUNT}/r2/buckets/olivares-packages/objects/"

    def log_message(self, *args):
        pass

    def key(self):
        if self.headers.get("Authorization") != "Bearer stub-secret" or not self.path.startswith(self.prefix):
            self.reply(403, b'{"success":false}')
            return None
        return urllib.parse.unquote(self.path[len(self.prefix):])

    def reply(self, status, body):
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        key = self.key()
        if key is not None:
            self.reply(200, self.objects[key][0]) if key in self.objects else self.reply(404, b'{"errors":[{"code":10007}]}')

    def do_PUT(self):
        if "/buckets/olivares-packages-sandbox/" in self.path:
            self.send_response(307)
            self.send_header("Location", "https://evil.example/steal")
            self.end_headers()
            return
        key = self.key()
        if key is not None:
            self.objects[key] = (self.rfile.read(int(self.headers["Content-Length"])), self.headers["Content-Type"],
                                 self.headers["Cache-Control"])
            self.puts.append(key)
            self.reply(200, b'{"success":true}')


class Publish(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), StubR2)
        threading.Thread(target=cls.server.serve_forever, daemon=True).start()
        cls.api = f"http://127.0.0.1:{cls.server.server_address[1]}/client/v4"
        cls.tmp = tempfile.TemporaryDirectory()
        make_tree(Path(cls.tmp.name) / "tree")
        pri.write_pages(pri.render(Path(cls.tmp.name) / "tree", README), Path(cls.tmp.name) / "out")

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.tmp.cleanup()

    def setUp(self):
        StubR2.objects, StubR2.puts = {}, []

    def publish(self, *args, env=None):
        environ = {k: v for k, v in os.environ.items() if k != "GITHUB_ACTIONS"}
        environ.update(CLOUDFLARE_API_TOKEN="stub-secret", CLOUDFLARE_ACCOUNT_ID=ACCOUNT, OLIVARES_CF_API_URL=self.api,
                       OLIVARES_R2_ALLOW_LOOPBACK_TEST_ENDPOINT="1", OLIVARES_PACKAGE_PUBLISH_APPROVED="1")
        environ.update(env or {})
        return subprocess.run([sys.executable, "-I", str(SCRIPT), "publish", "--out", f"{self.tmp.name}/out", *args],
                              capture_output=True, text=True, env=environ)

    def test_dry_run_writes_nothing(self):
        run = self.publish("--bucket", "olivares-packages")
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertIn("DRY-RUN", run.stdout)
        self.assertEqual(StubR2.puts, [])

    def test_apply_puts_every_page_deepest_first_root_last_and_reads_back(self):
        run = self.publish("--bucket", "olivares-packages", "--apply")
        self.assertEqual(run.returncode, 0, run.stderr)
        pages = pri.read_pages(Path(self.tmp.name) / "out")
        self.assertEqual(StubR2.puts, pri.put_order(pages))
        self.assertEqual(StubR2.puts[-1], "index.html")
        for key in StubR2.puts:
            self.assertEqual(StubR2.objects[key], (pages[key].encode(), "text/html; charset=utf-8", "public, max-age=300"))
        self.assertNotIn("stub-secret", run.stdout + run.stderr)

    def test_apply_needs_the_approval_and_a_package_bucket(self):
        run = self.publish("--bucket", "olivares-packages", "--apply", env={"OLIVARES_PACKAGE_PUBLISH_APPROVED": ""})
        self.assertEqual(run.returncode, 2)
        run = self.publish("--bucket", "olivares-downloads", "--apply")
        self.assertEqual(run.returncode, 1)
        self.assertEqual(StubR2.puts, [])

    def test_loopback_overrides_are_refused_in_github_actions(self):
        run = self.publish("--bucket", "olivares-packages", "--apply", env={"GITHUB_ACTIONS": "true"})
        self.assertEqual(run.returncode, 2)
        self.assertIn("not permitted inside GitHub Actions", run.stderr)
        run = self.publish("--bucket", "olivares-packages", "--apply",
                           env={"OLIVARES_R2_ALLOW_LOOPBACK_TEST_ENDPOINT": "", "OLIVARES_CF_API_URL": "https://evil.example"})
        self.assertEqual(run.returncode, 2)
        self.assertEqual(StubR2.puts, [])

    def test_malformed_token_is_refused_without_printing_it_and_redirects_are_refused(self):
        for bad in ("FAKETOK123\n", "FAKE\nTOK123", "FAKE TOK123"):
            run = self.publish("--bucket", "olivares-packages", "--apply", env={"CLOUDFLARE_API_TOKEN": bad})
            self.assertEqual(run.returncode, 2)
            self.assertNotIn("FAKE", run.stdout + run.stderr)
            self.assertNotIn("TOK123", run.stdout + run.stderr)
        run = self.publish("--bucket", "olivares-packages-sandbox", "--apply")
        self.assertEqual(run.returncode, 1)
        self.assertIn("redirect", run.stderr)
        self.assertEqual(StubR2.puts, [])


if __name__ == "__main__":
    unittest.main(verbosity=2)
