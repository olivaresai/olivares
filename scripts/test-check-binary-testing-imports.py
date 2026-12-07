#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Tests of scripts/check-binary-testing-imports.py against a fake `go` that prints a chosen graph."""

import json
import os
import subprocess
import sys
import tempfile
import textwrap
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
CHECK = os.path.join(HERE, "check-binary-testing-imports.py")

OURS = {"Path": "github.com/olivaresai/olivares/core", "Main": True}
PLUGIN = {"Path": "github.com/hashicorp/go-plugin", "Version": "v1.6.3"}


def pkg(path, module, imports, err=None, standard=False):
    p = {"ImportPath": path, "Imports": imports}
    if standard:
        p["Standard"] = True
    else:
        p["Module"] = module
    if err:
        p["Error"] = {"Err": err}
    return p


BASE = [
    pkg("testing", None, ["fmt"], standard=True),
    pkg("github.com/olivaresai/olivares/core/auth", OURS, ["sync"]),
    pkg("github.com/olivaresai/olivares/cmd/olivares", {"Path": "github.com/olivaresai/olivares/cmd/olivares", "Main": True},
        ["github.com/olivaresai/olivares/core/auth"]),
]


class Check(unittest.TestCase):
    def run_check(self, graph, allow="", go_rc=0, graph_for=None):
        with tempfile.TemporaryDirectory() as d:
            bindir = os.path.join(d, "bin")
            os.mkdir(bindir)
            graphs = os.path.join(d, "graphs")
            os.mkdir(graphs)
            # One graph for every target, or per "GOOS/GOARCH tags" when graph_for picks one.
            with open(os.path.join(graphs, "default"), "w") as f:
                f.write("\n".join(json.dumps(p, indent=1) for p in graph))
            for key, g in (graph_for or {}).items():
                with open(os.path.join(graphs, key.replace("/", "_").replace(" ", "_")), "w") as f:
                    f.write("\n".join(json.dumps(p) for p in g))
            calls = os.path.join(d, "calls")
            open(calls, "w").close()  # an allowlist refused before any go call leaves it empty
            with open(os.path.join(bindir, "go"), "w") as f:
                f.write(textwrap.dedent(f"""\
                    #!/bin/sh
                    tags=""
                    for a in "$@"; do case "$a" in -tags=*) tags="${{a#-tags=}}";; esac; done
                    echo "$GOOS/$GOARCH $tags CGO=$CGO_ENABLED $*" >> {calls}
                    key="{graphs}/${{GOOS}}_${{GOARCH}}_${{tags}}"
                    [ -f "$key" ] || key="{graphs}/default"
                    cat "$key"
                    exit {go_rc}
                    """))
            os.chmod(os.path.join(bindir, "go"), 0o755)
            os.makedirs(os.path.join(d, "root", ".github", "ci"))
            with open(os.path.join(d, "root", ".github", "ci", "binary-testing-allow.tsv"), "w") as f:
                f.write(allow)
            env = dict(os.environ, PATH=bindir + os.pathsep + os.environ["PATH"])
            r = subprocess.run([sys.executable, CHECK, "--root", os.path.join(d, "root")], env=env,
                               capture_output=True, text=True)
            with open(calls) as f:
                r.calls = f.read().splitlines()
            return r

    def test_clean_graph_passes_and_reads_every_release_target(self):
        r = self.run_check(BASE)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertEqual(len(r.calls), 8)
        for target in ("linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"):
            for tags in ("release", ""):
                self.assertTrue(any(c.startswith(f"{target} {tags} CGO=0 list -e -deps -tags={tags} ") for c in r.calls),
                                (target, tags, r.calls))

    def test_first_party_package_importing_testing_fails(self):
        graph = BASE + [pkg("github.com/olivaresai/olivares/modules/sessions", OURS, ["testing", "time"])]
        r = self.run_check(graph)
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn("FAIL github.com/olivaresai/olivares/modules/sessions imports testing", r.stdout)

    def test_first_party_seam_on_one_target_only_fails(self):
        darwin = BASE + [pkg("github.com/olivaresai/olivares/core/runtime", OURS, ["testing"])]
        r = self.run_check(BASE, graph_for={"darwin/arm64 release": darwin})
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn("core/runtime imports testing and is built into olivares (darwin/arm64 tags=release)", r.stdout)

    def test_dependency_needs_a_row(self):
        graph = BASE + [pkg("github.com/hashicorp/go-plugin", PLUGIN, ["testing"])]
        r = self.run_check(graph)
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn("go-plugin@v1.6.3 (a dependency) imports testing", r.stdout)
        r = self.run_check(graph, allow="github.com/hashicorp/go-plugin\tv1.6.3\tits test helpers\n")
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("allowed (its test helpers)", r.stdout)

    def test_row_with_other_version_stale_or_no_reason_fails(self):
        graph = BASE + [pkg("github.com/hashicorp/go-plugin", PLUGIN, ["testing"])]
        r = self.run_check(graph, allow="github.com/hashicorp/go-plugin\tv1.6.2\tits test helpers\n")
        self.assertEqual(r.returncode, 1)
        self.assertIn("listed at v1.6.2, the graph has v1.6.3", r.stdout)
        r = self.run_check(graph, allow="github.com/hashicorp/go-plugin\tv1.6.3\t \n")
        self.assertEqual(r.returncode, 1)
        self.assertIn("has no reason", r.stdout)
        r = self.run_check(BASE, allow="github.com/hashicorp/go-plugin\tv1.6.3\tits test helpers\n")
        self.assertEqual(r.returncode, 1)
        self.assertIn("no longer imports testing", r.stdout)

    def test_could_not_look(self):
        r = self.run_check(BASE, go_rc=1)
        self.assertEqual(r.returncode, 2)
        self.assertIn("COULD NOT LOOK", r.stderr)
        broken = BASE + [pkg("github.com/olivaresai/olivares/core/x", OURS, [], err="no Go files")]
        self.assertEqual(self.run_check(broken).returncode, 2)
        self.assertEqual(self.run_check([BASE[0]]).returncode, 2)  # nothing of ours: the graph was not read
        r = self.run_check(BASE, allow="only two\tfields\n")
        self.assertEqual(r.returncode, 2)
        self.assertEqual(r.calls, [])  # refused before the graph is read

    def test_release_embed_pattern_of_the_connector_binaries_is_read(self):
        embed = pkg("github.com/olivaresai/olivares/cmd/olivares/firstparty", OURS, ["embed", "testing"],
                    err="pattern bins/claude-source: no matching files found")
        r = self.run_check(BASE, graph_for={f"{t} release": BASE + [embed] for t in
                                            ("linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64")})
        # The embed error is tolerated on the release tag, and the package's imports are still judged.
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn("cmd/olivares/firstparty imports testing", r.stdout)
        # Without the release tag the same error is not the expected one: could not look.
        self.assertEqual(self.run_check(BASE + [embed]).returncode, 2)


if __name__ == "__main__":
    unittest.main()
