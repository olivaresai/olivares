#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Exercise the real gate with bounded scanner streams, without Go builds/network."""
import copy
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent.parent
OSV = json.loads((ROOT / "scripts/testdata/govulncheck-cilium-osv.json").read_text())
MODULE = "github.com/cilium/cilium"
PACKAGES = [MODULE + "/api/v1/" + name for name in ("flow", "observer", "relay")]
# The reviewed false-positive scope, as it stood in .govulncheck-allow.yaml until it expired
# (2026-10-10,). A fixture, so the scope rules stay tested after the live entry is gone.
ALLOW = """allow:
  - id: GO-2026-6596
    kind: false-positive
    scan: ./connectors
    module: github.com/cilium/cilium
    version: v1.20.2
    packages: github.com/cilium/cilium/api/v1/flow,github.com/cilium/cilium/api/v1/observer,github.com/cilium/cilium/api/v1/relay
    # SHA-256 of the govulncheck OSV object's sorted, compact JSON, not HTTP bytes.
    osv-sha256: eafdceb9be67f66c3590e101074d5e6aa67382f6ca435dbbbd841fb7c95b1d5b
    reason: Generated Hubble APIs do not reconcile Gateway routes; the unreviewed OSV custom-range fallback marks every package, including unaffected v1.20.2. https://github.com/cilium/cilium/security/advisories/GHSA-w7c2-w76w-5hmj
    added: 2026-10-03
    expires: 2026-10-10
"""


class Gate(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="govulncheck-gate-")
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        (self.root / "scripts").mkdir()
        (self.root / "connectors").mkdir()
        (self.root / "bin").mkdir()
        (self.root / "tmp").mkdir()
        shutil.copyfile(ROOT / "scripts/govulncheck-gate.sh", self.root / "scripts/govulncheck-gate.sh")
        (self.root / "scripts/lib").mkdir()
        shutil.copyfile(ROOT / "scripts/lib/git-env.sh", self.root / "scripts/lib/git-env.sh")
        self.allow = ALLOW
        (self.root / ".olivares-public-export").touch()
        self.scan = "./connectors"
        self.today = "2026-10-03"

    def executable(self, name, body):
        path = self.root / "bin" / name
        path.write_text("#!/bin/sh\n" + body + "\n")
        path.chmod(0o700)
        return path

    def finding(self, package=PACKAGES[0], **changes):
        frame = {"module": MODULE, "version": "v1.20.2", "package": package,
                 "function": "ProtoReflect"}
        frame.update(changes)
        return {"osv": "GO-2026-6596", "trace": [frame]}

    def grade(self, findings, *, osv=OSV, raw=None, tool_rc=0, args=()):
        (self.root / ".github" / "linters").mkdir(parents=True, exist_ok=True)
        (self.root / ".github" / "linters" / "govulncheck-allow.yaml").write_text(self.allow)
        self.executable("go", "printf '%s\\n' " + "'" + json.dumps({"Use": [{"DiskPath": self.scan}]}) + "'")
        self.executable("date", "printf '%s\\n' '" + self.today + "'")
        objects = [{"config": {"scanner_version": "v1.3.0"}}, {"progress": {}}]
        if osv is not None:
            objects.append({"osv": osv})
        objects += [{"finding": f} for f in findings]
        stream = self.root / "stream.json"
        stream.write_text(raw if raw is not None else "\n".join(map(json.dumps, objects)))
        scanner = self.executable("scanner", f"cat '{stream}'\nexit {tool_rc}")
        env = {"PATH": str(self.root / "bin") + os.pathsep + os.defpath,
               "TMPDIR": str(self.root / "tmp"), "GOVULNCHECK": str(scanner)}
        result = subprocess.run(["bash", str(self.root / "scripts/govulncheck-gate.sh"), *args],
                                env=env, capture_output=True, text=True, timeout=10)
        return result.returncode, result.stdout + result.stderr

    def assertGrade(self, expected, findings, **kwargs):
        rc, out = self.grade(findings, **kwargs)
        self.assertEqual(rc, expected, out)
        self.assertIn("vuln:gate:" if rc != 2 else "refus", out.lower())

    def test_known_generated_api_findings_pass(self):
        self.assertGrade(0, [self.finding(p) for p in PACKAGES])

    def test_gateway_ingestion_blocks(self):
        self.assertGrade(1, [self.finding(MODULE + "/operator/pkg/model/ingestion")])

    def test_one_gateway_call_among_known_calls_blocks(self):
        self.assertGrade(1, [self.finding(MODULE + "/operator/pkg/model/ingestion"), self.finding()])

    def test_gateway_frame_later_in_trace_blocks(self):
        f = self.finding()
        f["trace"].append(self.finding(MODULE + "/operator/pkg/model/ingestion")["trace"][0])
        self.assertGrade(1, [f])

    def test_different_module_blocks(self):
        self.assertGrade(1, [self.finding(module="example.com/cilium")])

    def test_changed_version_blocks(self):
        self.assertGrade(1, [self.finding(version="v1.20.3")])

    def test_new_api_package_blocks(self):
        self.assertGrade(1, [self.finding(MODULE + "/api/v1/new")])

    def test_different_scan_blocks(self):
        self.scan = "./other"
        (self.root / "other").mkdir()
        self.assertGrade(1, [self.finding()])

    def test_changed_advisory_record_blocks(self):
        osv = copy.deepcopy(OSV)
        osv["modified"] = "2026-10-04T00:00:00Z"
        self.assertGrade(1, [self.finding()], osv=osv)

    def test_missing_advisory_record_blocks(self):
        self.assertGrade(1, [self.finding()], osv=None)

    def test_incomplete_scope_refuses(self):
        self.allow = "\n".join(line for line in self.allow.splitlines() if "version:" not in line)
        self.assertGrade(2, [self.finding()])

    def test_unknown_exception_kind_refuses(self):
        self.allow = self.allow.replace("kind: false-positive", "kind: typo")
        self.assertGrade(2, [self.finding()])

    def test_expired_exception_blocks(self):
        self.today = "2026-10-11"
        self.assertGrade(1, [self.finding()])

    def test_openpgp_still_blocks(self):
        f = self.finding("golang.org/x/crypto/openpgp", module="golang.org/x/crypto")
        f["osv"] = "GO-2026-5932"
        self.assertGrade(1, [f])

    def test_failed_scanner_refuses(self):
        rc, out = self.grade([], tool_rc=1)
        self.assertEqual(rc, 2, out)
        self.assertIn("the gate certifies nothing", out)

    def test_truncated_stream_refuses(self):
        self.assertGrade(2, [], raw='{"config": {}}\n{"finding":')

    def test_existing_unscoped_dated_acceptance_keeps_working(self):
        self.allow = ("allow:\n  - id: GO-2026-1234\n    reason: no upstream fix yet; the call is in a test helper\n"
                      "    expires: 2026-10-10\n")
        f = self.finding()
        f["osv"] = "GO-2026-1234"
        self.assertGrade(0, [f])

    # THE ALLOWLIST'S SHAPE (owner, 2026-11-15): every entry has a reason and an expiry; an expired entry fails.
    def test_a_clean_tree_passes(self):
        self.allow = "allow: []\n"
        rc, out = self.grade([])
        self.assertEqual(rc, 0, out)
        self.assertIn("no called vulnerabilities", out)

    def test_a_finding_outside_the_list_fails(self):
        self.allow = "allow: []\n"
        f = self.finding()
        f["osv"] = "GO-2026-1234"
        rc, out = self.grade([f])
        self.assertEqual(rc, 1, out)
        self.assertIn("GO-2026-1234 is not allowlisted", out)

    def test_an_entry_without_a_reason_is_refused(self):
        self.allow = "allow:\n  - id: GO-2026-1234\n    expires: 2026-10-10\n"
        f = self.finding()
        f["osv"] = "GO-2026-1234"
        rc, out = self.grade([f])
        self.assertEqual(rc, 2, out)
        self.assertIn("GO-2026-1234 has no reason", out)
        self.allow = "allow:\n  - id: GO-2026-1234\n    reason: \"\"\n    expires: 2026-10-10\n"
        self.assertEqual(self.grade([f])[0], 2, "an empty reason is no reason")

    def test_an_entry_without_a_valid_expiry_is_refused(self):
        f = self.finding()
        f["osv"] = "GO-2026-1234"
        for expires in ("", "    expires: soon\n", "    expires: 2026-13-01\n"):
            with self.subTest(expires=expires):
                self.allow = "allow:\n  - id: GO-2026-1234\n    reason: no upstream fix yet\n" + expires
                rc, out = self.grade([f])
                self.assertEqual(rc, 2, out)
                self.assertIn("no valid expires date", out)

    def test_an_expired_entry_fails_even_when_no_finding_needs_it(self):
        self.allow = "allow:\n  - id: GO-2026-1234\n    reason: no upstream fix yet\n    expires: 2026-10-02\n"
        rc, out = self.grade([])
        self.assertEqual(rc, 1, out)
        self.assertIn("GO-2026-1234 EXPIRED 2026-10-02", out)
        self.today = "2026-10-02"
        self.assertEqual(self.grade([])[0], 0, "it expires at the end of its day, not before")

    # A PULL REQUEST ANSWERS FOR WHAT IT ADDS (owner, 2026-12-21): an advisory is published when somebody finds it, and one
    # about a dependency main already had must not refuse every open pull request.
    def commit(self, **files):
        for name, body in files.items():
            path = self.root / name.replace("__", "/").replace("_", ".")
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(body)
        git = ["git", "-c", "user.name=t", "-c", "user.email=t@t", "-c", "init.defaultBranch=main", "-C", str(self.root)]
        subprocess.run([*git, "init", "-q"], check=True)
        subprocess.run([*git, "add", "-A"], check=True)
        subprocess.run([*git, "commit", "-qm", "c", "--allow-empty"], check=True)

    def since(self, base, head, findings, **kwargs):
        self.allow = "allow: []\n"
        (self.root / ".github/linters").mkdir(parents=True, exist_ok=True)
        (self.root / ".github/linters/govulncheck-allow.yaml").write_text(self.allow)
        self.commit(go_work="go 1.27.5\n\ntoolchain go1.27.5\n\nuse (\n\t./connectors\n)\n", connectors__go_mod=base)
        self.commit(connectors__go_mod=head)
        return self.grade(findings, args=("--since", "HEAD^"), **kwargs)

    REQUIRES = "module m\n\ngo 1.27.0\n\nrequire (\n\tgithub.com/cilium/cilium v1.20.2 // indirect\n)\n"

    def test_since_a_change_without_a_dependency_scans_nothing(self):
        rc, out = self.since(self.REQUIRES, self.REQUIRES, [self.finding()], tool_rc=1)
        self.assertEqual(rc, 0, out)
        self.assertIn("this change adds no module", out)

    def test_since_a_vulnerability_of_the_base_is_a_warning(self):
        rc, out = self.since(self.REQUIRES, self.REQUIRES + "\nrequire example.com/other v1.0.0\n", [self.finding()])
        self.assertEqual(rc, 0, out)
        self.assertIn("::warning::vuln:gate: called vulnerability GO-2026-6596", out)

    def test_since_an_added_or_changed_module_blocks(self):
        for name, base in (("added", "module m\n\ngo 1.27.0\n"),
                           ("changed", self.REQUIRES.replace("v1.20.2", "v1.20.1")),
                           ("excluded", self.REQUIRES.replace("require (", "exclude ("))):
            with self.subTest(name):
                rc, out = self.since(base, self.REQUIRES, [self.finding()])
                self.assertEqual(rc, 1, out)
                self.assertIn("BLOCKING", out)

    def test_since_the_base_has_the_version_it_built_with(self):
        # What the build used is the highest version the workspace names, or what replaces it; the others are not in it.
        for name, base in (("another member names it", "cilium v1.20.3\nrequire github.com/cilium/cilium v1.20.2"),
                           ("a replace held the fix", "cilium v1.20.2\nreplace github.com/cilium/cilium => github.com/cilium/cilium v1.20.3"),
                           ("a local copy held the fix", "cilium v1.20.2\nreplace github.com/cilium/cilium => ./patched")):
            with self.subTest(name):
                rc, out = self.since(f"module m\n\nrequire github.com/cilium/{base}\n", self.REQUIRES, [self.finding()])
                self.assertEqual(rc, 1, out)
        fork = "module m\n\nrequire example.com/x v1.0.0\nreplace example.com/x v1.0.0 => github.com/cilium/cilium v1.20.2\n"
        rc, out = self.since(fork, fork + "require example.com/other v1.0.0\n", [self.finding()])
        self.assertEqual(rc, 0, out)

    def test_since_the_toolchain_is_a_dependency(self):
        other = self.REQUIRES + "\nrequire example.com/other v1.0.0\n"
        rc, out = self.since(self.REQUIRES, other, [self.finding("crypto/tls", module="stdlib", version="v1.27.5")])
        self.assertEqual(rc, 0, out)
        rc, out = self.since(self.REQUIRES, other, [self.finding("crypto/tls", module="stdlib", version="v1.27.6")])
        self.assertEqual(rc, 1, out)

    def test_since_a_base_that_is_not_here_refuses(self):
        self.commit()
        rc, out = self.grade([], args=("--since", "0" * 40))
        self.assertEqual(rc, 2, out)
        self.assertIn("certifies nothing", out)

    def test_an_unknown_mode_refuses(self):
        self.assertEqual(self.grade([], args=("--relase",))[0], 2)


if __name__ == "__main__":
    unittest.main()
