#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Unit tests for the olivares-documents package builder and wheel license collector."""

from __future__ import annotations

import contextlib
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock
import urllib.error

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts"))

import collect_python_wheel_licenses as collector  # noqa: E402

_spec = importlib.util.spec_from_file_location("build_documents_package", ROOT / "scripts/build-documents-package.py")
builder = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(builder)


class TestAppArmorPackageScripts(unittest.TestCase):
    """The .deb's postinst and postrm on a host of directories: they place, renew, load and take away the
    converter's profile, and no state of the host's AppArmor makes them fail."""

    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.shipped = self.root / "usr/share/olivares/apparmor/olivares-documents"
        self.profile = self.root / "etc/apparmor.d/olivares-documents"
        self.policy = self.root / "sys/kernel/security/apparmor"
        for made in (self.shipped.parent, self.profile.parent, self.policy, self.root / "bin"):
            made.mkdir(parents=True)
        self.shipped.write_text("the profile of this release\n", encoding="utf-8")
        (self.policy / "profiles").write_text("", encoding="utf-8")
        self.parser(0)

    def parser(self, code: int) -> None:
        stub = self.root / "bin/apparmor_parser"
        stub.write_text(f'#!/bin/sh\necho "$*" >>"{self.root}/parser"\nexit {code}\n', encoding="utf-8")
        stub.chmod(0o755)

    def run_script(self, name: str, *args: str) -> str:
        text = (ROOT / "packaging/documents" / name).read_text(encoding="utf-8")
        for path in ("/usr/share/olivares/apparmor", "/etc/apparmor.d", "/sys/kernel/security/apparmor", "/var/cache/apparmor"):
            text = text.replace(f"={path}", f"={self.root}{path}")
        script = self.root / name
        script.write_text(text, encoding="utf-8")
        got = subprocess.run(
            ["sh", str(script), *args], env={"PATH": f"{self.root}/bin:/usr/bin:/bin"}, capture_output=True, text=True
        )
        self.assertEqual(got.returncode, 0, got.stderr)
        return got.stderr

    def calls(self) -> str:
        log = self.root / "parser"
        return log.read_text(encoding="utf-8") if log.is_file() else ""

    def removed(self) -> str:
        asked = self.policy / ".remove"
        return asked.read_text(encoding="utf-8") if asked.is_file() else ""

    def test_configure_places_renews_and_loads_the_profile(self) -> None:
        self.assertEqual(self.run_script("deb-postinstall.sh", "configure", ""), "")
        self.assertEqual(self.profile.read_bytes(), self.shipped.read_bytes())
        self.assertEqual(self.profile.stat().st_mode & 0o777, 0o644)
        self.assertEqual(self.calls(), f"-r -W -T {self.profile}\n")
        self.shipped.write_text("the profile of the next release\n", encoding="utf-8")
        self.run_script("deb-postinstall.sh", "configure", "1.0.7")
        self.assertEqual(self.profile.read_bytes(), self.shipped.read_bytes())

    def test_a_refused_profile_is_taken_away_and_said(self) -> None:
        self.parser(1)
        said = self.run_script("deb-postinstall.sh", "configure", "1.0.7")
        self.assertIn("AppArmor refused the profile", said)
        self.assertIn("olivares doctor", said)
        self.assertFalse(self.profile.exists())
        self.assertEqual(self.removed(), "olivares-documents")

    def test_no_parser_no_apparmor_and_a_foreign_file_change_nothing(self) -> None:
        (self.root / "bin/apparmor_parser").unlink()
        if shutil.which("apparmor_parser", path="/usr/bin:/bin") is None:
            self.assertIn("apparmor_parser is not installed", self.run_script("deb-postinstall.sh", "configure", ""))
            self.assertFalse(self.profile.exists())
        self.parser(0)
        elsewhere = self.root / "mine"
        elsewhere.write_text("an administrator's\n", encoding="utf-8")
        self.profile.symlink_to(elsewhere)
        self.assertIn("is not a regular file", self.run_script("deb-postinstall.sh", "configure", ""))
        self.run_script("deb-postremove.sh", "purge")
        self.assertTrue(self.profile.is_symlink())
        self.assertEqual(elsewhere.read_text(encoding="utf-8"), "an administrator's\n")
        self.profile.unlink()
        shutil.rmtree(self.policy)
        self.assertEqual(self.run_script("deb-postinstall.sh", "configure", ""), "")
        self.assertFalse(self.profile.exists())
        self.assertEqual(self.calls(), "")

    def test_removal_unloads_and_deletes_and_an_upgrade_keeps(self) -> None:
        for args, gone in (
            (("upgrade", "1.0.7"), False),
            (("upgrade", "1.1.0"), False),
            (("failed-upgrade", "1.0.6"), False),
            (("abort-install",), False),
            (("upgrade", "1.0.6"), True),
            (("remove",), True),
            (("purge",), True),
        ):
            with self.subTest(args=args):
                if args[0] == "upgrade" and shutil.which("dpkg") is None:
                    self.skipTest("dpkg compares the versions")
                (self.policy / ".remove").unlink(missing_ok=True)
                (self.policy / "profiles").write_text("olivares-documents (enforce)\n", encoding="utf-8")
                self.profile.write_text("placed\n", encoding="utf-8")
                compiled = self.root / "var/cache/apparmor/0123.0/olivares-documents"
                settings = [self.profile.parent / d / "olivares-documents" for d in ("local", "disable", "force-complain")]
                for made in (compiled, *settings):
                    made.parent.mkdir(parents=True, exist_ok=True)
                    made.write_text("", encoding="utf-8")
                self.assertEqual(self.run_script("deb-postremove.sh", *args), "")
                self.assertEqual(self.profile.exists(), not gone)
                self.assertEqual(compiled.exists(), not gone)
                self.assertEqual(self.removed(), "olivares-documents" if gone else "")
                # What an administrator set stays until a purge.
                self.assertEqual([s.exists() for s in settings], [args[0] != "purge"] * 3)


class TestDocumentsPackage(unittest.TestCase):
    def test_check_inputs_succeeds(self) -> None:
        pins = builder.check_inputs(ROOT)
        self.assertTrue(pins["python_version"].startswith("3.12."))
        self.assertEqual(set(pins["archives"]), {"amd64", "arm64"})
        self.assertEqual(set(pins["uv_bin_sha256"]), {"amd64", "arm64"})
        names = {c["name"] for c in pins["runtime_components"]}
        self.assertTrue(
            {"cpython", "openssl", "libffi", "expat", "libedit", "mpdecimal", "zlib", "bzip2", "xz", "sqlite"} <= names
        )

    def test_package_config_normalizes_modes_and_ships_runtime_licenses_and_sbom(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "markitdown/bin").mkdir(parents=True)
            (root / "markitdown/bin").chmod(0o777)
            exe = root / "markitdown/bin/python3.12"
            exe.write_text("#!/bin/sh\n", encoding="utf-8")
            exe.chmod(0o775)
            (root / "markitdown/bin/python3").symlink_to("python3.12")
            data_file = root / "markitdown/lib.py"
            data_file.write_text("x = 1\n", encoding="utf-8")
            data_file.chmod(0o666)
            (root / "licenses").mkdir()
            (root / "licenses/MANIFEST.tsv").write_text("package\tversion\tspdx_license\tlicense_files\n", encoding="utf-8")
            sbom = root / "olivares-documents.spdx.json"
            sbom.write_text("{}\n", encoding="utf-8")
            cfg = builder.package_config(
                ROOT,
                "amd64",
                "1.0.6",
                "",
                "2026-12-20T00:00:00Z",
                root / "markitdown",
                root / "licenses",
                ROOT / "NOTICE",
                sbom,
            )
            self.assertEqual(cfg["name"], "olivares-documents")
            # apparmor brings the parser and the policy files the profile includes, before the postinst loads it.
            self.assertEqual(cfg["overrides"]["deb"]["depends"], ["apparmor", "libstdc++6"])
            self.assertEqual(
                cfg["overrides"]["deb"]["scripts"],
                {
                    "postinstall": "packaging/documents/deb-postinstall.sh",
                    "postremove": "packaging/documents/deb-postremove.sh",
                },
            )
            # nFPM defaults it to the host name, which would publish the name of the machine that built the package.
            self.assertEqual(cfg["rpm"], {"buildhost": "olivares-documents-builder"})
            self.assertEqual(cfg["overrides"]["rpm"]["depends"], ["/bin/sh", "(libstdc++ or libstdc++6)"])
            self.assertEqual(
                cfg["overrides"]["rpm"]["scripts"]["postinstall"],
                "packaging/documents/postinstall.sh",
            )
            # B3: nothing in the package is group-writable (0020) or other-writable (0002).
            for entry in cfg["contents"]:
                mode = (entry.get("file_info") or {}).get("mode")
                if mode is not None:
                    self.assertEqual(mode & 0o022, 0, f"writable mode {oct(mode)} on {entry['dst']}")
            by_dst = {entry["dst"]: entry for entry in cfg["contents"]}
            self.assertEqual(by_dst["/usr/lib/olivares/markitdown/bin"]["file_info"]["mode"], 0o755)
            self.assertEqual(by_dst["/usr/lib/olivares/markitdown/bin/python3.12"]["file_info"]["mode"], 0o755)
            self.assertEqual(by_dst["/usr/lib/olivares/markitdown/lib.py"]["file_info"]["mode"], 0o644)
            self.assertEqual(by_dst["/usr/lib/olivares/markitdown/bin/python3"]["type"], "symlink")
            self.assertIn("/usr/share/doc/olivares-documents/third-party/python-runtime/openssl-LICENSE.txt", by_dst)
            self.assertIn("/usr/share/doc/olivares-documents/third-party/python-runtime/mpdecimal-COPYRIGHT.txt", by_dst)
            self.assertIn("/usr/share/doc/olivares-documents/olivares-documents.spdx.json", by_dst)
            self.assertIn("/usr/share/olivares/documents/requirements.txt", by_dst)
            profile = by_dst["/usr/share/olivares/apparmor/olivares-documents"]
            self.assertEqual((profile["packager"], profile["file_info"]["mode"]), ("deb", 0o644))
            self.assertTrue(profile["src"].endswith("packaging/apparmor/olivares-documents.conf"))

    def test_prune_site_packages_removes_lock_bin_tests_and_pycache(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site = Path(tmp)
            (site / "bin").mkdir()
            (site / "bin/magika").write_bytes(b"ELF")
            (site / ".lock").write_text("", encoding="utf-8")
            (site / "pandas/tests").mkdir(parents=True)
            (site / "pandas/tests/test_x.py").write_text("pass\n", encoding="utf-8")
            (site / "numpy/_core/tests").mkdir(parents=True)
            (site / "numpy/_core/tests/test_y.py").write_text("pass\n", encoding="utf-8")
            (site / "numpy/testing").mkdir(parents=True)
            (site / "numpy/testing/__init__.py").write_text("pass\n", encoding="utf-8")
            (site / "certifi/tests").mkdir(parents=True)
            (site / "certifi/tests/test_c.py").write_text("pass\n", encoding="utf-8")
            (site / "pkg/__pycache__").mkdir(parents=True)
            (site / "pkg/__pycache__/x.cpython-312.pyc").write_bytes(b"pyc")
            builder.prune_site_packages(site)
            self.assertFalse((site / "bin").exists())
            self.assertFalse((site / ".lock").exists())
            self.assertFalse((site / "pandas/tests").exists())
            self.assertFalse((site / "numpy/_core/tests").exists())
            self.assertFalse((site / "certifi/tests").exists())
            self.assertFalse((site / "pkg/__pycache__").exists())
            self.assertTrue((site / "numpy/testing/__init__.py").is_file())

    def test_development_files_and_model_tools_are_left_out(self) -> None:
        gone = (
            "onnxruntime/tools/symbolic_shape_infer.py", "onnxruntime/transformers/x.py", "onnxruntime/datasets/m.onnx",
            "onnxruntime/capi/libonnxruntime.so.1.31.1", "numpy/f2py/crackfortran.py", "pkg/_rust/hpke.pyi", "pkg/a/b.h",
            "pkg/c.pxd", "pkg/lib/d.a", "pkg-1.0.dist-info/RECORD",
        )
        kept = (
            "onnxruntime/capi/onnxruntime_pybind11_state.cpython-312-x86_64-linux-gnu.so", "onnxruntime/__init__.py",
            "pkg/__init__.py", "pkg-1.0.dist-info/METADATA",
        )
        with tempfile.TemporaryDirectory() as tmp:
            site = Path(tmp)
            for rel in gone + kept:
                (site / rel).parent.mkdir(parents=True, exist_ok=True)
                (site / rel).write_text("x\n", encoding="utf-8")
            builder.prune_site_packages(site)
            self.assertEqual([rel for rel in gone if (site / rel).exists()], [])
            self.assertEqual([rel for rel in kept if not (site / rel).is_file()], [])

    def test_an_unused_distribution_is_left_out_whole(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site = Path(tmp)
            files = ("google/protobuf/a.py", "google/_upb/b.so", "protobuf-7.dist-info/METADATA", "protobuf-7.dist-info/RECORD")
            for rel in (*files, "other/x.py"):
                (site / rel).parent.mkdir(parents=True, exist_ok=True)
                (site / rel).write_text("".join(f"{name},,\n" for name in (*files, "../../../other/x.py")), encoding="utf-8")
            builder.drop_unused_distributions(site)
            self.assertEqual(sorted(p.name for p in site.iterdir()), ["other"])
            self.assertTrue((site / "other/x.py").is_file())
            with self.assertRaisesRegex(ValueError, "protobuf"):
                builder.drop_unused_distributions(site)

    def test_a_listed_source_ships_without_bytecode(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tree = Path(tmp)
            (tree / "__pycache__").mkdir()
            for name in ("listed", "listed_too", "plain"):
                (tree / f"{name}.py").write_text(f"{name} = 1\n", encoding="utf-8")
                (tree / f"__pycache__/{name}.cpython-312.pyc").write_bytes(b"pyc")
            builder.drop_compiled_copies(tree, {builder.digest_file(tree / "listed.py"): "listed.py"})
            self.assertEqual(sorted(p.name for p in (tree / "__pycache__").iterdir()),
                             ["listed_too.cpython-312.pyc", "plain.cpython-312.pyc"])

    def test_the_public_file_list_names_the_pinned_archives(self) -> None:
        """Every row's origin is an archive the package pins by the same SHA-256."""
        pins = builder.check_inputs(ROOT)
        lock = (ROOT / "modules/documents/requirements.txt").read_text(encoding="utf-8")
        path = ROOT / "packaging/documents/public-files.json"
        for row in json.loads(path.read_text(encoding="utf-8")):
            sha = row["origin"].rsplit(" ", 1)[1]
            self.assertTrue(sha == pins["archives"][row["arch"]]["sha256"] or f"--hash=sha256:{sha}" in lock, row["origin"])
        for arch in builder.ARCHES:
            self.assertTrue(builder.read_documents_public_files(path, arch))

    def test_wheel_license_allowlist_and_no_metadata_only(self) -> None:
        spdx_licenses = frozenset({"mit", "apache-2.0", "bsd-2-clause", "bsd-3-clause", "mpl-2.0", "gpl-3.0-only", "lgpl-2.1-only"})
        spdx_exceptions = frozenset({"llvm-exception", "gcc-exception-3.1"})
        self.assertTrue(collector.metadata_allowed(["MIT"], [], [], spdx_licenses, spdx_exceptions))
        self.assertTrue(collector.metadata_allowed(["MPL-2.0 OR LGPL-2.1-only"], [], [], spdx_licenses, spdx_exceptions))
        self.assertFalse(collector.metadata_allowed(["GPL-3.0-only"], [], [], spdx_licenses, spdx_exceptions))
        self.assertFalse(collector.metadata_allowed([], ["Proprietary"], [], spdx_licenses, spdx_exceptions))
        self.assertFalse(collector.metadata_allowed([], ["Custom Non-Free License"], [], spdx_licenses, spdx_exceptions))
        self.assertFalse(
            collector.metadata_allowed(
                [],
                [],
                ["License :: OSI Approved :: GNU General Public License v3 (GPLv3)"],
                spdx_licenses,
                spdx_exceptions,
            )
        )
        # Missing license text must be refused unless a reviewed text is supplied for pkg-ver.
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            site = root / "site"
            dist = site / "demo-1.0.0.dist-info"
            dist.mkdir(parents=True)
            (dist / "METADATA").write_text("Metadata-Version: 2.1\nName: demo\nVersion: 1.0.0\nLicense-Expression: MIT\n", encoding="utf-8")
            (dist / "RECORD").write_text("demo-1.0.0.dist-info/METADATA,,\n", encoding="utf-8")
            supplied = root / "supplied"
            supplied.mkdir()
            with mock.patch.object(collector, "_load_spdx_tables", return_value=(spdx_licenses, spdx_exceptions)):
                with self.assertRaises(SystemExit) as cm:
                    collector.collect_wheel_licenses(site, root / "out1", ROOT / "modules/documents/MarkItDown-LICENSE.txt", supplied)
                self.assertIn("missing license text for demo==1.0.0", str(cm.exception))
                # Supplying reviewed text for demo-1.0.0 succeeds and writes no __pycache__.
                (supplied / "demo-1.0.0").mkdir()
                (supplied / "demo-1.0.0/LICENSE.txt").write_text("MIT License\n", encoding="utf-8")
                inv = collector.collect_wheel_licenses(site, root / "out2", ROOT / "modules/documents/MarkItDown-LICENSE.txt", supplied)
                self.assertEqual(len(inv), 1)
                self.assertEqual(inv[0]["spdx_license"], "MIT")
                self.assertEqual(inv[0]["license_files"], ["LICENSE.txt"])
                self.assertFalse((root / "out2/MANIFEST.tsv").read_text(encoding="utf-8").count("(METADATA only)"))

    def test_a_dead_download_front_is_answered_by_the_release_api(self) -> None:
        base = "https://github.com/astral-sh/python-build-standalone/releases/download/20261215/"
        asset = "https://api.github.com/repos/astral-sh/python-build-standalone/releases/assets/7"
        listing = {"assets": [{"name": "cpython-3.12.16+x.tar.gz.sha256", "url": "wrong"},
                              {"name": "cpython-3.12.16+x.tar.gz", "url": asset}]}
        asked = []

        def answer(request, timeout):
            url = request if isinstance(request, str) else request.full_url
            asked.append((url, {} if isinstance(request, str) else dict(request.header_items())))
            if url.startswith(base):
                raise urllib.error.HTTPError(url, 504, "Gateway Timeout", {}, None)
            return io.BytesIO(b"bytes" if url == asset else json.dumps(listing).encode())

        with mock.patch.object(builder.urllib.request, "urlopen", answer), \
                mock.patch.dict(os.environ, {"GH_TOKEN": "not-a-token"}), contextlib.redirect_stderr(io.StringIO()):
            with builder.open_release_asset(base + "cpython-3.12.16%2Bx.tar.gz") as resp:
                self.assertEqual(resp.read(), b"bytes")
            self.assertEqual(asked[-1][0], asset)
            self.assertEqual(asked[-1][1].get("Accept"), "application/octet-stream")
            self.assertNotIn("Authorization", asked[-1][1])
            with self.assertRaisesRegex(ValueError, "has 0 assets named other.tar.gz"):
                builder.open_release_asset(base + "other.tar.gz")

    def test_ensure_uv_re_verifies_cached_digest_and_ignores_env_override(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            cache = Path(tmp)
            arch = builder.host_arch()
            good_bytes = b"#!/bin/sh\necho uv\n"
            good_sha = hashlib.sha256(good_bytes).hexdigest()
            pins = {"amd64": good_sha, "arm64": good_sha}
            cached = cache / f"uv-{arch}-{good_sha[:16]}"
            cached.write_bytes(good_bytes)
            cached.chmod(0o755)
            # Even with OLIVARES_UV_BIN set, the pinned cached binary is returned.
            with mock.patch.dict(os.environ, {"OLIVARES_UV_BIN": "/bin/false"}):
                got = builder.ensure_uv("ghcr.io/astral-sh/uv:0.13.5@sha256:" + "a" * 64, pins, cache)
            self.assertEqual(got, cached)
            # Tampering with the cached binary causes re-verification failure (never reused).
            cached.write_bytes(b"tampered")
            with mock.patch.dict(os.environ, {"OLIVARES_CONTAINER_ENGINE": ""}, clear=False):
                with mock.patch.object(shutil, "which", return_value=None):
                    with self.assertRaises(RuntimeError):
                        builder.ensure_uv("ghcr.io/astral-sh/uv:0.13.5@sha256:" + "a" * 64, pins, cache)
            self.assertFalse(cached.exists())

    def test_generate_documents_sbom_contains_runtime_and_wheels(self) -> None:
        pins = builder.check_inputs(ROOT)
        sbom = builder.generate_documents_sbom(
            pins,
            [{"name": "markitdown", "version": "0.1.5", "spdx_license": "MIT", "license_files": ["LICENSE"]}],
            "1.0.6",
            "amd64",
            "2026-12-20T00:00:00Z",
        )
        self.assertEqual(sbom["spdxVersion"], "SPDX-2.3")
        names = {p["name"] for p in sbom["packages"]}
        self.assertTrue({"olivares-documents", "cpython", "openssl", "libffi", "mpdecimal", "sqlite", "markitdown"} <= names)

    def test_two_builds_produce_identical_bytes(self) -> None:
        if os.environ.get("OLIVARES_TEST_DOCUMENTS_REPRO") != "1":
            self.skipTest("set OLIVARES_TEST_DOCUMENTS_REPRO=1 to run full two-build byte comparison")
        with tempfile.TemporaryDirectory() as tmp:
            d1 = Path(tmp) / "b1"
            d2 = Path(tmp) / "b2"
            epoch = 1797000000
            out1 = builder.build(ROOT, d1, "1.0.6", epoch, arches=("amd64",), formats=("deb", "rpm"))
            out2 = builder.build(ROOT, d2, "1.0.6", epoch, arches=("amd64",), formats=("deb", "rpm"))
            for p1, p2 in zip(sorted(out1), sorted(out2)):
                h1 = builder.digest_file(p1)
                h2 = builder.digest_file(p2)
                self.assertEqual(h1, h2, f"non-reproducible {p1.name}: {h1} != {h2}")
                if p1.suffix == ".deb":
                    listing = subprocess.check_output(["dpkg-deb", "-c", str(p1)], text=True)
                    for line in listing.splitlines():
                        perms = line.split()[0]
                        if not perms.startswith("l"):
                            self.assertNotEqual(perms[5], "w", f"group-writable entry: {line}")
                            self.assertNotEqual(perms[8], "w", f"world-writable entry: {line}")
                    self.assertNotIn("/site-packages/.lock", listing)
                    self.assertNotIn("/site-packages/bin/", listing)


if __name__ == "__main__":
    unittest.main()
