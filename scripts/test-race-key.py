#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""race-input-v2: a group's key moves with the Go and runtime inputs it reaches, and with nothing else."""
import ast
import io
import itertools
import json
import os
import platform
import re
import runpy
import shutil
import subprocess
import sys
import tempfile
import tokenize
import unittest
from unittest import mock
import zipfile
from pathlib import Path, PurePath


HERE = Path(__file__).resolve().parent
key = runpy.run_path(str(HERE / "race-key.py"))
ROOT = HERE.parent
M = "github.com/olivaresai/olivares/"
GO = {"GOVERSION": "go1.26.11", "GOFLAGS": "-modcacherw", "CGO_ENABLED": "1"}


def package(path, directory, module, *, tests=False, deps=()):
    """The records `go list -deps -test -json` prints for one package (and its test binary when it has tests).
    `deps`: everything the test binary compiles, transitively, as `go list` lists it in the binary's Deps."""
    mod = {"Dir": str(ROOT / module), "GoMod": str(ROOT / module / "go.mod")}
    rows = [{"ImportPath": path, "Dir": str(ROOT / directory), "Module": mod,
             **({"TestGoFiles": ["x_test.go"]} if tests else {})}]
    if tests:
        rows.append({"ImportPath": f"{path} [{path}.test]", "Dir": str(ROOT / directory), "Module": mod,
                     "ForTest": path, "TestGoFiles": ["x_test.go"]})
        rows.append({"ImportPath": path + ".test", "Dir": str(ROOT / directory),
                     "Deps": sorted({"fmt", "testing", f"{path} [{path}.test]", *deps})})
    return rows


def external(path, module, version, replace=None):
    """The record `go list` prints for a package outside the repository, as the build resolved its module."""
    mod = {"Path": module, "Version": version, "Dir": f"/home/runner/go/pkg/mod/{module}@{version}"}
    if replace:
        mod["Replace"] = replace
    return {"ImportPath": path, "Dir": mod["Dir"] + path[len(module):], "Module": mod}


STANDARD = [{"ImportPath": "fmt", "Standard": True, "Dir": "/usr/lib/go/src/fmt"},
            {"ImportPath": "testing", "Standard": True, "Dir": "/usr/lib/go/src/testing"}]
# core asks for golang.org/x/time v0.15.0 and builds with v0.16.0, the version a module no race group reaches
# (modules/, below) asks for: the workspace selects the highest version any workspace go.mod requires.
XTIME = "golang.org/x/time/rate"
EXTERNAL = [external("example.com/dep", "example.com/dep", "v1.0.0"),
            external(XTIME, "golang.org/x/time", "v0.16.0")]
PACKAGES = (STANDARD + EXTERNAL
            + package(M + "core/lib", "core/lib", "core")
            + package(M + "core/internal/webui", "core/internal/webui", "core")
            + package(M + "alpha", "alpha", "alpha", tests=True, deps=[M + "core/lib", XTIME, "example.com/dep"])
            + package(M + "alpha/sub", "alpha/sub", "alpha", tests=True)
            + package(M + "beta", "beta", "beta", tests=True)
            + package(M + "gui", "gui", "gui", tests=True, deps=[M + "core/internal/webui"])
            + package(M + "cmd/olivares", "cmd/olivares", "cmd/olivares", tests=True,
                      deps=[M + "core/lib", XTIME, M + "core/internal/webui"]))
SPEC = {
    "groups": [
        {"name": "alpha", "patterns": [M + "alpha/..."], "shards": [{"name": "a"}, {"name": "b"}]},
        {"name": "alpha-sub", "patterns": [M + "alpha/sub"]},
        {"name": "beta", "patterns": [M + "beta/..."], "runtime_inputs": ["deploy/apparmor"]},
        {"name": "gui", "patterns": [M + "gui/..."]},
    ],
    "excluded": [{"pattern": M + "cmd/olivares"}],
    "root_package": M + "cmd/olivares",
    "root_shards": [{"name": "root-a"}, {"name": "root-b"}],
    "root_runtime_inputs": ["packaging/service", "deploy/seccomp"],
    "root_seconds": ".github/ci/race-root-seconds.tsv",
    "cloud_task_group": "beta",
    "step_ceiling_minutes": 80,
}
FILES = [*key["HARNESS"], *key["WORKSPACE"], *key["CONSOLE_TOOLCHAIN"], "Taskfile.yml",
         "web/scripts/console-modules.ts", "web/patches/dep@1.0.0.patch", "web/e2e/journey.spec.ts",
         "web/src/app.test.tsx",
         "README.md", "CHANGELOG.md", "INSTALL.md", "docs/guide.md", "docs-site/src/content/docs/index.md",
         ".github/workflows/pr-ci.yml", "scripts/check-something.sh", "scripts/release/publish.sh",
         "scripts/artifact-secrets-exemptions.json", ".github/ci/race-root-seconds.tsv",
         "core/go.mod", "core/go.sum", "modules/go.mod", "modules/go.sum", "core/lib/lib.go", "core/internal/webui/embed.go",
         "core/internal/webui/dist/PLACEHOLDER", "alpha/go.mod", "alpha/alpha.go", "alpha/alpha_test.go",
         "alpha/testdata/case.json", "alpha/sub/sub.go", "alpha/sub/sub_test.go", "beta/go.mod", "beta/beta.go",
         "beta/beta_test.go", "gui/go.mod", "gui/gui.go", "gui/gui_test.go", "cmd/olivares/go.mod",
         "cmd/olivares/go.sum", "cmd/olivares/main.go", "cmd/olivares/main_test.go",
         "packaging/service/systemd.service", "deploy/seccomp/olivares-sessions.json",
         "deploy/apparmor/olivares-sessions.conf", "web/src/app.tsx"]
TREE = {path: "100644 " + format(number, "040x") for number, path in enumerate(FILES, 1)}
CONSOLE = "c" * 64 + " 812"
TASKS = "t" * 64


def keys(tree=TREE, console=CONSOLE, spec=SPEC, packages=PACKAGES, toolchain=GO, tasks=TASKS):
    return key["plan"](key["group_inputs"](spec, packages, tree, console=console, tasks=tasks), spec, toolchain)


def edit(*paths):
    return {p: (entry[:-1] + ("0" if entry[-1] != "0" else "1") if p in paths else entry)
            for p, entry in TREE.items()}


def changed(after, before=None):
    before = before or keys()
    return {name for name in before if before[name]["key"] != after[name]["key"]}


ALL = {"alpha#a", "alpha#b", "alpha-sub", "beta", "gui", "root-a", "root-b"}


class GoInputs(unittest.TestCase):
    def test_every_group_and_root_shard_has_its_own_stable_key(self):
        first = keys()
        self.assertEqual(set(first), ALL)
        self.assertEqual(first, keys())
        self.assertEqual(len({row["key"] for row in first.values()}), len(ALL))
        self.assertTrue(first["root-a"]["root"] and not first["alpha#a"]["root"])
        self.assertTrue(first["beta"]["cloud"] and not first["alpha#a"]["cloud"])

    def test_documentation_json_and_ci_script_edits_change_no_key(self):
        for path in ("README.md", "CHANGELOG.md", "INSTALL.md", "docs/guide.md",
                     "docs-site/src/content/docs/index.md", ".github/workflows/pr-ci.yml",
                     "scripts/check-something.sh", "scripts/release/publish.sh",
                     "scripts/artifact-secrets-exemptions.json"):
            with self.subTest(path=path):
                self.assertEqual(changed(keys(edit(path))), set())
        # An added or removed file outside every input is no input either.
        self.assertEqual(changed(keys(dict(TREE, **{"docs/new.md": "100644 " + "e" * 40}))), set())
        self.assertEqual(changed(keys({p: e for p, e in TREE.items() if p != "CHANGELOG.md"})), set())

    def test_go_source_edit_changes_every_dependent_shard_and_no_other(self):
        self.assertEqual(changed(keys(edit("core/lib/lib.go"))), {"alpha#a", "alpha#b", "root-a", "root-b"})
        self.assertEqual(changed(keys(edit("beta/beta_test.go"))), {"beta"})
        self.assertEqual(changed(keys(edit("alpha/sub/sub.go"))), {"alpha-sub"})
        # A file added to a reached package is an input as well.
        self.assertEqual(changed(keys(dict(TREE, **{"core/lib/new.go": "100644 " + "e" * 40}))),
                         {"alpha#a", "alpha#b", "root-a", "root-b"})

    def test_testdata_belongs_to_the_package_that_owns_its_directory(self):
        self.assertEqual(changed(keys(edit("alpha/testdata/case.json"))), {"alpha#a", "alpha#b"})
        # A fixture module under testdata is no module of the workspace: it stays alpha's input.
        fixture = dict(TREE, **{"alpha/testdata/plugin/go.mod": "100644 " + "1" * 40,
                                "alpha/testdata/plugin/main.go": "100644 " + "2" * 40})
        moved = dict(fixture, **{"alpha/testdata/plugin/main.go": "100644 " + "3" * 40})
        self.assertEqual(changed(keys(moved), keys(fixture)), {"alpha#a", "alpha#b"})

    def test_embedded_console_edit_changes_every_group_that_embeds_it_and_no_other(self):
        embeds = {"gui", "root-a", "root-b"}
        self.assertEqual(changed(keys(console="d" * 64 + " 812")), embeds)
        self.assertEqual(changed(keys(edit("core/internal/webui/embed.go"))), embeds)
        with self.assertRaisesRegex(ValueError, "embeds the console"):
            keys(console=None)

    def test_what_the_console_build_reads_changes_every_group_that_embeds_it(self):
        """vite.config.ts imports web/scripts/console-modules.ts, pnpm applies web/patches, and
        capture-web-generation.py builds with `task build:web`; none of them is a source the digest hashes, and each
        changes the bundle the race jobs embed."""
        embeds = {"gui", "root-a", "root-b"}
        for path in ("web/scripts/console-modules.ts", "web/patches/dep@1.0.0.patch",
                     "scripts/capture-web-generation.py", "scripts/check-web-bundle-freshness.sh",
                     "scripts/build-web.sh", "scripts/web-bundle-source-digest.sh"):
            with self.subTest(path=path):
                self.assertEqual(changed(keys(edit(path))), embeds)
        self.assertEqual(changed(keys(tasks="u" * 64)), embeds)
        # The root files the console build reads when they exist (pnpm, task, Tailwind), pinned: no trace sees them,
        # as no command names them.
        self.assertEqual(set(key["CONSOLE_OPTIONAL"]), {".npmrc", ".taskrc.yml", "package.json", "pnpm-lock.yaml",
                                                        "pnpm-workspace.yaml", ".gitignore"})
        for name in key["CONSOLE_OPTIONAL"]:
            with self.subTest(optional=name):
                self.assertEqual(changed(keys(dict(TREE, **{name: "100644 " + "e" * 40}))), embeds)
        # A Taskfile edit elsewhere is no input: the digest of build:web and the top-level settings is.
        self.assertEqual(changed(keys(edit("Taskfile.yml"))), set())
        with self.assertRaisesRegex(ValueError, "build:web is unknown"):
            keys(tasks=None)
        with self.assertRaisesRegex(ValueError, "console build input web is not committed"):
            keys({p: e for p, e in TREE.items() if not p.startswith("web/")})

    def test_every_file_under_web_changes_every_group_that_embeds_the_console(self):
        """Tailwind scans the whole of web/ for class names (web/src/index.css excludes one directory by name), so a
        class written only in a test or an end-to-end spec still changes the stylesheet the bundle embeds."""
        embeds = {"gui", "root-a", "root-b"}
        for path in ("web/e2e/journey.spec.ts", "web/src/app.test.tsx", "web/src/app.tsx"):
            with self.subTest(path=path):
                self.assertEqual(changed(keys(edit(path))), embeds)
        self.assertEqual(changed(keys(dict(TREE, **{"web/design/notes.md": "100644 " + "e" * 40}))), embeds)
        self.assertEqual(changed(keys(dict(TREE, **{".gitignore": "100644 " + "e" * 40}))), embeds)

    def test_the_taskfile_counts_by_build_web_and_its_top_level_settings(self):
        tasks = key["taskfile_tasks"]
        base = ('version: "3"\n\ntasks:\n  lint:\n    cmds:\n      - true\n\n'
                '  build:web:\n    desc: Build.\n    cmds:\n      - bash scripts/build-web.sh\n\n'
                '  other:\n    cmds:\n      - bash scripts/other.sh\n')
        before = tasks(base, ("build:web",))
        self.assertEqual(tasks(base.replace("other.sh", "else.sh"), ("build:web",)), before)
        self.assertEqual(tasks(base.replace("- true", "- false"), ("build:web",)), before)
        for moved in (base.replace("scripts/build-web.sh", "scripts/build-web.sh --fast"),
                      base.replace('version: "3"\n', 'version: "3"\nenv:\n  NODE_OPTIONS: --x\n'),
                      base + "vars:\n  MODE: fast\n"):
            with self.subTest(moved=moved):
                self.assertNotEqual(tasks(moved, ("build:web",)), before)
        for broken, cause in ((base.replace("build:web:", "build:webx:"), "defines no task build:web"),
                              (base.replace("    desc: Build.", "    deps: [lint]"), "runs other tasks"),
                              (base.replace("bash scripts/build-web.sh", "task: lint"), "runs other tasks"),
                              (base.replace("bash scripts/build-web.sh", "bash scripts/build-web.sh && task lint"),
                               "runs other tasks"),
                              (base.replace("bash scripts/build-web.sh", "cd web && task -d . lint"),
                               "runs other tasks"),
                              (base.replace("tasks:", "jobs:"), "no top-level tasks")):
            with self.subTest(cause=cause), self.assertRaisesRegex(ValueError, cause):
                tasks(broken, ("build:web",))
        # The repository's own build:web as the race jobs run it.
        tasks((ROOT / "Taskfile.yml").read_text(), key["CONSOLE_TASKS"])

    def test_module_files_change_the_groups_that_reach_the_module(self):
        # A reached module's go.mod also carries its go and godebug lines, which the compiler reads.
        core = {"alpha#a", "alpha#b", "gui", "root-a", "root-b"}
        self.assertEqual(changed(keys(edit("core/go.mod"))), core)
        self.assertEqual(changed(keys(edit("core/go.sum"))), core)
        self.assertEqual(changed(keys(edit("go.work.sum"))), ALL)
        self.assertEqual(changed(keys(edit("go.work"))), ALL)
        # A go.mod no group reaches, whose edit selects no other version, changes no key.
        self.assertEqual(changed(keys(edit("modules/go.mod", "modules/go.sum"))), set())

    def test_x_time_bump_in_a_module_no_group_reaches_changes_every_group_that_builds_x_time(self):
        """modules/go.mod raises golang.org/x/time from v0.16.0 to v0.17.0. Only modules/go.mod and modules/go.sum
        change, and no group reaches the modules module, but every workspace
        module now builds x/time v0.17.0, so every group whose tests compile it races new code."""
        bumped = [external(XTIME, "golang.org/x/time", "v0.17.0") if r["ImportPath"] == XTIME else r
                  for r in PACKAGES]
        builds_x_time = {"alpha#a", "alpha#b", "root-a", "root-b"}
        self.assertEqual(changed(keys(edit("modules/go.mod", "modules/go.sum"), packages=bumped)), builds_x_time)
        # The same bump through a replace in any workspace go.mod, to another version or another module path.
        for replace in ({"Path": "golang.org/x/time", "Version": "v0.18.0"},
                        {"Path": "example.com/fork/time", "Version": "v0.16.0"}):
            with self.subTest(replace=replace):
                replaced = [external(XTIME, "golang.org/x/time", "v0.16.0", replace) if r["ImportPath"] == XTIME
                            else r for r in PACKAGES]
                self.assertEqual(changed(keys(edit("modules/go.mod"), packages=replaced)), builds_x_time)
        # The same version with other contents (a checksum Go reports) is another input as well.
        summed = [dict(r, Module=dict(r["Module"], Sum="h1:" + "A" * 43 + "=")) if r["ImportPath"] == XTIME else r
                  for r in PACKAGES]
        self.assertEqual(changed(keys(packages=summed)), builds_x_time)

    def test_a_package_built_from_outside_the_repository_without_a_version_fails_the_plan(self):
        local = [external(XTIME, "golang.org/x/time", "v0.16.0", {"Path": "/home/someone/time"})
                 if r["ImportPath"] == XTIME else r for r in PACKAGES]
        with self.assertRaisesRegex(ValueError, "golang.org/x/time/rate builds from outside the repository"):
            keys(packages=local)

    def test_declared_runtime_inputs_change_only_the_groups_that_declare_them(self):
        self.assertEqual(changed(keys(edit("deploy/seccomp/olivares-sessions.json"))), {"root-a", "root-b"})
        self.assertEqual(changed(keys(edit("packaging/service/systemd.service"))), {"root-a", "root-b"})
        self.assertEqual(changed(keys(edit("deploy/apparmor/olivares-sessions.conf"))), {"beta"})
        self.assertEqual(changed(keys(edit(".github/ci/race-root-seconds.tsv"))), {"root-a", "root-b"})
        gone = {p: e for p, e in TREE.items() if not p.startswith("deploy/seccomp/")}
        with self.assertRaisesRegex(ValueError, "deploy/seccomp"):
            keys(gone)

    def test_an_input_named_with_its_reader_counts_exactly_where_the_reader_is(self):
        spec = dict(SPEC, groups=[dict(g, runtime_inputs=[{"path": "scripts/fixture.py", "with": "beta/fixture_test.go"}])
                                  if g["name"] == "beta" else g for g in SPEC["groups"]])
        tree = dict(TREE, **{"scripts/fixture.py": "100644 " + "1" * 40, "beta/fixture_test.go": "100644 " + "2" * 40})
        before = keys(tree, spec=spec)
        self.assertEqual(changed(keys(dict(tree, **{"scripts/fixture.py": "100644 " + "3" * 40}), spec=spec), before),
                         {"beta"})
        # The reader in the tree and its input gone fails the plan; both gone (a tree that withholds both) plans.
        with self.assertRaisesRegex(ValueError, "scripts/fixture.py of beta"):
            keys({p: e for p, e in tree.items() if p != "scripts/fixture.py"}, spec=spec)
        keys({p: e for p, e in tree.items() if p not in ("scripts/fixture.py", "beta/fixture_test.go")}, spec=spec)

    def test_harness_and_toolchain_change_every_key(self):
        for path in key["HARNESS"]:
            with self.subTest(path=path):
                self.assertEqual(changed(keys(edit(path))), ALL)
        # Every race job provisions its PostgreSQL roles with this file.
        self.assertIn("deploy/postgres/01-app-role.sql", key["HARNESS"])
        self.assertEqual(changed(keys(toolchain=dict(GO, GOVERSION="go1.26.12"))), ALL)
        # GOFIPS140 changes the compiled crypto module, GODEBUG and GORACE how the standard library and the race
        # runtime behave.
        for name, value in (("GOFIPS140", "v1.0.0"), ("GODEBUG", "http2client=0"), ("GORACE", "halt_on_error=1")):
            with self.subTest(name=name):
                self.assertIn(name, key["GO_ENV"] + key["RUN_ENV"])
                self.assertEqual(changed(keys(toolchain=dict(GO, **{name: value}))), ALL)
        self.assertEqual(changed(keys(toolchain=dict(GO, GOFLAGS="-modcacherw -tags=other"))), ALL)
        # The environment is no file the trace could find, so each name is pinned here: the target (GOOS, GOARCH,
        # GOAMD64, GOARM64), cgo and its compilers and flags, the build's flags and experiments, the toolchain, the
        # cryptographic module, the standard library's settings and the race runtime's options. Dropping one lets
        # a row raced under another value vouch for this one.
        self.assertEqual(set(key["GO_ENV"]), {
            "GOVERSION", "GOOS", "GOARCH", "GOAMD64", "GOARM64", "CGO_ENABLED", "GOFLAGS", "GOEXPERIMENT",
            "CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS", "CC", "CXX", "GOFIPS140", "GODEBUG"})
        self.assertEqual(set(key["RUN_ENV"]), {"GORACE"})
        self.assertEqual(changed(keys(toolchain=dict(GO, GOFLAGS="-modcacherw -p=8"))), set())
        with self.assertRaisesRegex(ValueError, "race-full.yml"):
            keys({p: e for p, e in TREE.items() if p != ".github/workflows/race-full.yml"})

    def test_a_tested_package_without_its_test_binary_fails_the_plan(self):
        broken = [r for r in PACKAGES if r["ImportPath"] != M + "beta.test"]
        with self.assertRaisesRegex(ValueError, "beta"):
            keys(packages=broken)

    def test_the_cloud_control_plane_counts_only_for_the_cloud_group(self):
        spec = dict(SPEC, cloud_module_dir="cloud/control-plane", cloud_runtime_inputs=["scripts/private-leg.sh"])
        cp = "example.com/cloud/"
        cloud = (package(cp + "store", "cloud/control-plane/store", "cloud/control-plane", tests=True,
                         deps=[M + "core/lib"])
                 + package(M + "core/lib", "core/lib", "core"))
        tree = dict(TREE, **{"cloud/control-plane/go.mod": "100644 " + "1" * 40,
                             "cloud/control-plane/store/store.go": "100644 " + "2" * 40,
                             "scripts/private-leg.sh": "100644 " + "3" * 40})

        def plan(t):
            inputs = key["group_inputs"](spec, PACKAGES, t, console=CONSOLE, cloud_packages=cloud, tasks=TASKS)
            return key["plan"](inputs, spec, GO)

        before = plan(tree)
        moved = dict(tree, **{"cloud/control-plane/store/store.go": "100644 " + "4" * 40})
        self.assertEqual(changed(plan(moved), before), {"beta"})
        self.assertEqual(changed(plan(dict(tree, **{"scripts/private-leg.sh": "100644 " + "5" * 40})), before),
                         {"beta"})
        # core/lib is still owned by its own groups: the cloud's import of it moves no other ownership.
        self.assertEqual(changed(plan(dict(tree, **{"core/lib/lib.go": "100644 " + "6" * 40})), before),
                         {"alpha#a", "alpha#b", "beta", "root-a", "root-b"})

    def test_the_cloud_control_plane_resolves_its_module_versions_outside_the_workspace(self):
        spec = dict(SPEC, cloud_module_dir="cloud/control-plane")
        cp = "example.com/cloud/"
        tree = dict(TREE, **{"cloud/control-plane/go.mod": "100644 " + "1" * 40,
                             "cloud/control-plane/store/store.go": "100644 " + "2" * 40})

        def plan(workspace_version, cloud_version):
            workspace = [external(XTIME, "golang.org/x/time", workspace_version) if r["ImportPath"] == XTIME else r
                         for r in PACKAGES]
            cloud = (package(cp + "store", "cloud/control-plane/store", "cloud/control-plane", tests=True,
                             deps=[XTIME]) + [external(XTIME, "golang.org/x/time", cloud_version)])
            return key["plan"](key["group_inputs"](spec, workspace, tree, console=CONSOLE, cloud_packages=cloud,
                                                   tasks=TASKS), spec, GO)

        before = plan("v0.16.0", "v0.10.0")
        self.assertEqual(changed(plan("v0.16.0", "v0.11.0"), before), {"beta"})
        self.assertEqual(changed(plan("v0.17.0", "v0.10.0"), before), {"alpha#a", "alpha#b", "root-a", "root-b"})

    def test_a_symbolic_link_counts_by_its_target(self):
        """A test that opens a committed link reads its target: the target's edit moves the groups that own the link
        (alpha's testdata here, linking into a directory no group owns), through a chain of links too."""
        tree = dict(TREE, **{"alpha/testdata/link.json": "120000 " + "1" * 40,
                             "alpha/testdata/chain.json": "120000 " + "2" * 40,
                             "alpha/testdata/dir": "120000 " + "3" * 40,
                             "shared/captures/one.json": "100644 " + "4" * 40,
                             "shared/captures/two.json": "100644 " + "5" * 40})
        links = {"alpha/testdata/link.json": "../../shared/captures/one.json",
                 "alpha/testdata/chain.json": "link.json", "alpha/testdata/dir": "../../shared/captures"}
        before = keys(key["with_link_targets"](tree, links))
        for target in ("shared/captures/one.json", "shared/captures/two.json"):
            with self.subTest(target=target):
                moved = key["with_link_targets"](dict(tree, **{target: "100644 " + "6" * 40}), links)
                self.assertEqual(changed(keys(moved), before), {"alpha#a", "alpha#b"})
        # A target outside the tree, absent or in a loop adds nothing: the link reads nothing committed there.
        for text in ("/etc/passwd", "../../../outside", "absent.json", "loop.json"):
            with self.subTest(text=text):
                odd = {"alpha/testdata/loop.json": "loop.json" if text == "loop.json" else text}
                both = dict(tree, **{"alpha/testdata/loop.json": "120000 " + "7" * 40})
                self.assertEqual(key["with_link_targets"](both, odd)["alpha/testdata/loop.json"], "120000 " + "7" * 40)

    def test_a_link_inside_a_linked_directory_counts_by_its_target(self):
        """w/testdata/fixtures links to fixtures/, whose one.json links to captures/one.json: an edit of the capture
        moves the entry of the outer link, as a test that opens w/testdata/fixtures/one.json reads it."""
        tree = {"captures/one.json": "100644 " + "1" * 40, "fixtures/one.json": "120000 " + "2" * 40,
                "w/testdata/fixtures": "120000 " + "3" * 40}
        links = {"fixtures/one.json": "../captures/one.json", "w/testdata/fixtures": "../../fixtures"}
        before = key["with_link_targets"](tree, links)
        after = key["with_link_targets"](dict(tree, **{"captures/one.json": "100644 " + "4" * 40}), links)
        self.assertNotEqual(before["w/testdata/fixtures"], after["w/testdata/fixtures"])
        self.assertNotEqual(before["fixtures/one.json"], after["fixtures/one.json"])
        # A cycle of directory links ends after eight rounds, the same way every time.
        cycle = {"a/b": "120000 " + "5" * 40, "b/a": "120000 " + "6" * 40}
        loops = {"a/b": "../b", "b/a": "../a"}
        self.assertEqual(key["with_link_targets"](cycle, loops), key["with_link_targets"](cycle, loops))

    def test_plan_refuses_a_group_without_inputs(self):
        inputs = key["group_inputs"](SPEC, PACKAGES, TREE, console=CONSOLE, tasks=TASKS)
        del inputs["gui"]
        with self.assertRaisesRegex(ValueError, "gui"):
            key["plan"](inputs, SPEC, GO)

    def test_a_path_the_key_declares_and_the_tree_lacks_could_not_look(self):
        """A key computed without a path it declares would bind nothing there: the plan stops, naming the path. Only
        the exported snapshot plans without the root seconds, as race-groups.sh does there."""
        seconds = SPEC["root_seconds"]
        for gone in (seconds, key["HARNESS"][0], "deploy/seccomp", "web"):
            with self.subTest(gone=gone):
                tree = {p: e for p, e in TREE.items() if p != gone and not p.startswith(gone + "/")}
                with self.assertRaisesRegex(key["CouldNotLook"], re.escape(gone)):
                    keys(tree)
        tree = {p: e for p, e in TREE.items() if p != seconds}
        exported = key["plan"](key["group_inputs"](SPEC, PACKAGES, tree, console=CONSOLE, tasks=TASKS,
                                                   seconds_optional=True), SPEC, GO)
        self.assertEqual(set(exported), ALL)


# Every runtime input race-groups.json declares: (owner, path, reader) -> what reads it while a race job runs. The owner
# is a group, "root" for the root shards, or "cloud" for an input the cloud group takes with the cloud control plane;
# the reader is the entry's `with`. DeclaredRuntimeInputs holds the file to this table both ways, so dropping an entry
# from race-groups.json, or adding one without its reason here, turns it red.
DECLARED = {
    ("core-api", "deploy/reverse-proxy", None): "core/api's trust logic receives the example proxy's headers",
    ("modules-mid", "web/src/features/capabilities/testdata/toolpin-console-wire.json",
     "modules/capabilities/toolpins_console_contract_test.go"): "the tool pin requests replayed against capabilities",
    ("core-rest", "scripts/release/installed-evidence", "core/release/installed_evidence_contract_fixture_test.go"):
        "the installed-evidence fixture's output, parsed by core/release",
    ("sdk-and-tools", "packaging/service", None): "the service definitions the local installer's unit parser applies",
    ("sdk-and-tools", "packaging/openrc", None): "the same, for OpenRC",
    ("sdk-and-tools", "web/openapi/openapi.json", None): "clients/generator loads it and generates the clients from it",
    ("sdk-and-tools", "web/openapi/openapi.beta.json", None): "the same, for the beta document",
    ("sdk-and-tools", "web/openapi/whole", "clients/generator/whole_sdk_licensed_test.go"):
        "the licensed generator tests load the whole documents and generate the licensed clients from them",
    ("modules-rest-a", "docs/edu-research/presets/nih-controlled-access.dlp.json",
     "modules/knowledge/nih_controlled_access_preset_test.go"): "the NIH DLP preset, loaded by modules/knowledge",
    ("modules-sessions", "deploy/seccomp", None): "the confinement profiles modules-sessions applies",
    ("modules-sessions", "deploy/apparmor", None): "the same, for AppArmor",
    ("modules-sessions", "packaging/service", None): "the service units modules-sessions applies",
    ("modules-sessions", "packaging/systemd", None): "the same, under packaging/systemd",
    ("cloud", "Taskfile.yml", None): "`task test:cloud` runs its entry in the cloud group",
    ("cloud", "scripts/private-leg.sh", None): "the wrapper `task test:cloud` runs",
    ("cloud", "commercial/license-worker", None): "the portal pairing test runs the Worker's proxy module",
    ("root", "packaging/service", None): "the service units the root shards apply",
    ("root", "deploy/seccomp", None): "the confinement profiles the root shards apply",
    ("root", "deploy/apparmor", None): "the same, for AppArmor",
    ("root", "packaging/systemd", None): "the same, under packaging/systemd",
    ("root", "web/src/features/console/testdata/effective-rights.json", None):
        "the effective-rights body served to the CLI",
    ("root", "scripts/render-release-installer.sh", None):
        "the upgrade test renders the installer with it and runs it to build the estate the CLI uninstalls",
    ("root", "scripts/install.sh", None): "the installer the render embeds",
    ("root", "scripts/install-service.sh", None): "the service adapter the upgrade test packs into its archive",
    ("root", "commercial/license-worker", "commercial/license-worker/test/bridge/release-v1-worker-bridge.ts"):
        "the upgrade bridge test runs the Worker under node against the race-built product",
}


def declared_inputs(spec):
    """{(owner, path, reader)} as race-groups.json declares them."""
    def rows(owner, entries):
        return {(owner, e, None) if isinstance(e, str) else (owner, e["path"], e.get("with")) for e in entries}
    out = rows("root", spec.get("root_runtime_inputs", [])) | rows("cloud", spec.get("cloud_runtime_inputs", []))
    for group in spec["groups"]:
        out |= rows(group["name"], group.get("runtime_inputs", []))
    return out


def load_declared(root=ROOT):
    declared = dict(DECLARED)
    private_path = root / key["PRIVATE_SPEC"]
    if private_path.is_file():
        extra = json.loads(private_path.read_text())
        for item in extra.get("cloud_runtime_inputs", []):
            entry = ("cloud", item, None) if isinstance(item, str) else ("cloud", item["path"], item.get("with"))
            declared.setdefault(entry, "development-only cloud runtime input")
    return declared


class DeclaredRuntimeInputs(unittest.TestCase):
    """The repository's own race-groups.json on its committed tree."""

    def test_race_groups_json_declares_exactly_the_runtime_inputs_this_file_explains(self):
        spec = key["load_spec"](ROOT)
        self.assertEqual(declared_inputs(spec), set(load_declared(ROOT)))

    def test_every_declared_runtime_input_moves_exactly_the_groups_that_declare_it(self):
        """An edit of one file under each declared input moves the shards of every owner that declares a path over
        that file, the groups that embed the console when the file is under web/ (the key binds web/ whole for them),
        and no other."""
        spec = key["load_spec"](ROOT)
        tree = key["committed_tree"]()
        cloud_dir = spec["cloud_module_dir"]
        # The cloud control plane's packages exist exactly where its module does (the export withholds it).
        cloud = (package("example.com/cloud/store", cloud_dir + "/store", cloud_dir, tests=True)
                 if f"{cloud_dir}/go.mod" in tree else [])

        def plan(t):
            inputs = key["group_inputs"](spec, PACKAGES, t, console=CONSOLE, cloud_packages=cloud, tasks=TASKS,
                                         seconds_optional=(ROOT / key["EXPORT_MARKER"]).is_file())
            return key["plan"](inputs, spec, GO)

        def moved(path):
            return changed(plan(dict(tree, **{path: tree[path][:-1] + ("0" if tree[path][-1] != "0" else "1")})),
                           before)

        before = plan(tree)
        names = {}
        for name, row in before.items():
            owner = "root" if row["root"] else name.split("#")[0]
            names.setdefault(owner, set()).add(name)
        names["cloud"] = names[spec["cloud_task_group"]]
        active = [(owner, path) for owner, path, reader in load_declared(ROOT)
                  if (reader is None or reader in tree) and (owner != "cloud" or cloud)]
        console = moved(next(p for p in sorted(tree) if p.startswith("web/")
                             and not any(p == q or p.startswith(q + "/") for _, q in active)))
        for owner, path in active:
            sample = path if path in tree else min(p for p in tree if p.startswith(path + "/"))
            with self.subTest(owner=owner, path=sample):
                expected = set().union(*(names[o] for o, q in active if sample == q or sample.startswith(q + "/")))
                if sample.startswith("web/"):
                    expected |= console
                self.assertEqual(moved(sample), expected)

    def test_the_license_worker_counts_for_the_root_shards_and_the_cloud_group_and_no_other(self):
        """The root's upgrade bridge test runs the license Worker under node (from its bridge script) and the cloud's
        portal pairing test runs its proxy module, each against the race-built product: an edit anywhere in the
        Worker moves every root shard and the cloud group, and no other group."""
        worker = "commercial/license-worker"
        # Only the Community export may lack the Worker: in the development tree a moved or removed Worker fails here,
        # so its declaration in race-groups.json follows it.
        if (ROOT / ".olivares-public-export").is_file():
            self.skipTest("the Community export withholds the license Worker and the tests that run it")
        tree = key["committed_tree"]()
        spec = key["load_spec"](ROOT)
        cloud_dir = spec["cloud_module_dir"]
        cloud = package("example.com/cloud/store", cloud_dir + "/store", cloud_dir, tests=True)

        def plan(t):
            inputs = key["group_inputs"](spec, PACKAGES, t, console=CONSOLE, cloud_packages=cloud, tasks=TASKS)
            return key["plan"](inputs, spec, GO)

        before = plan(tree)
        expected = {name for name, row in before.items() if row["root"]} | {spec["cloud_task_group"]}
        self.assertEqual(len(expected), len(spec["root_shards"]) + 1)
        for name in ("src/cloud/proxy.ts", "src/index.ts", "test/bridge/release-v1-worker-bridge.ts",
                     "wrangler.jsonc"):
            path = f"{worker}/{name}"
            with self.subTest(path=path):
                self.assertIn(path, tree)
                moved = dict(tree, **{path: tree[path][:-1] + ("0" if tree[path][-1] != "0" else "1")})
                self.assertEqual(changed(plan(moved), before), expected)


WORKFLOW = ".github/workflows/race-full.yml"
# A path-like word of running code: a repository path from the root, or from the running file's directory (a script
# that runs `"$(dirname "$0")/cpu-quota.sh"` or sources `lib/git-env.sh`). Which words are paths, the tree says.
TOKEN = re.compile(r"(?<![\w.@$-])(?:\.{1,2}/)*(?!-)[\w.@-]*[\w@-](?:/[\w.@-]*[\w@-])*")
# A shell parameter's default, alternative or assigned value (`${SPEC:-scripts/race-groups.json}`, `${X-web}`,
# `${X:=dir}`) is a word of its own: the operator is cut off before the words are read.
SHELL_PARAMETER = re.compile(r"\$\{#?\w+:?[-=+?]")
# A word without a slash names a directory only where shell code takes a path: an argument of a command that walks or
# opens what it names (`find deploy`, `cd web`, `tar -C deploy`, `test -d web`), the value of an option that takes a
# directory (`--dir web`, `-C deploy`) or a shell parameter's default (`${SOURCE:-web}`). Elsewhere such a word (web,
# core, docs) is prose, a flag or a pattern, which the tree alone cannot tell from a path.
PATH_COMMAND = re.compile(r"(?:^|[;&|({`]|\$\(|\b(?:then|do|else|exec|xargs|command|sudo)\b)\s*"
                          r"(?:find|cd|pushd|ls|du|tar|rsync|cp|mv|stat|realpath|readlink|test|\[\[?)\s([^;&|\n)`]*)",
                          re.M)
DIRECTORY_OPTION = re.compile(r"(?<![\w-])(?:--dir|--directory|--prefix|--cwd|--chdir|-C)(?:=|\s+)['\"]?([\w.@-]+)")
PARAMETER_DEFAULT = re.compile(r"\$\{#?\w+:?[-=]['\"]?([\w.@-]+)['\"]?\}")
# A path a script builds from variables it assigns literal words (`d=scripts; f=race.sh; cat "$d/$f"`): each line that
# refers to such variables is read again with every combination of their words in place (64 at most).
ASSIGNMENT = re.compile(r"(?:^|[\s;&|(])(?:(?:local|readonly|export|declare(?:\s+-\w+)?)\s+)?([A-Za-z_]\w*)="
                        r"(['\"]?)([\w./@-]+)\2(?=$|[\s;&|)])", re.M)
REFERENCE = re.compile(r"\$\{?([A-Za-z_]\w*)\}?")
TASK_CALL = re.compile(r"""\btask['"]?,?\s+['"]?([a-z][\w-]*(?::[\w-]+)+)""")
# What a step reached through these runs serves: the console bundle the embedding groups compile, or the cloud
# control plane the cloud group races. Everything else a race-full job runs serves every group.
SCOPES = {"scripts/capture-web-generation.py": "console", "task build:web": "console", "task test:cloud": "cloud"}
# Read by a race-full step without changing what any group compiles or runs. Each says why; nothing else may be.
NOT_INPUTS = {
    "scripts/race-evidence.py": "chooses which groups run and records their rows after they ran; the release reads "
                                "every row back from GitHub and requires the row's job to have passed its race step",
    ".github/actions/ci-evidence": "keeps a finished job's output on the runner, after its race step",
    ".github/workflows/pr-ci.yml": "capture-web-generation.py lists it in the inventory it refuses to capture when "
                                   "dirty; the console build does not read it",
    ".olivares-public-export": "capture-web-generation.py lists it in the same inventory, and race-groups.sh tests "
                               "whether it exists to tell the Community export from the development tree",
    "scripts/export-public.sh": "race-groups.sh tests only whether it exists (the Community export withholds it), to "
                                "tell the export from the development tree; what it says runs in no race job",
    ".github/workflows/race-ledger.yml": "race-full's record job names it in the message that tells a person how to "
                                         "append the verified rows, after every race step",
    "core/internal": "capture-web-generation.py refuses a symlink on the path to the console's output directory",
    ".github/ci/pr-suite-shards.txt": "pr-suite-shards.sh's default specification: race-groups.sh runs only "
                                      "its `tests <package>`, which requires the file to be readable and lists "
                                      "the package's tests from its own test files, never from this file",
    "PUBLIC-EXPORT.md": "private-leg.sh (the cloud group's task) tests only whether it exists, to tell the Community "
                        "export, which withholds the cloud control plane and so has nothing for the task to build or "
                        "test, from the development tree, which has no such file",
}
# A Go package directory a race-full job names. The key binds a package's files for exactly the groups whose tests
# reach it, which a job's text cannot tell: each one says which groups compile it, or why naming it reads nothing.
# Only the directory itself counts; a file a job reads inside it is a read like any other.
PACKAGES_NAMED = {
    "cmd/olivares": "race-groups.sh root-run tests it: it is every root shard's package, and their keys bind what its "
                    "test binary reaches; the engine build that also names it (ci-engine-binary.sh) runs only in the "
                    "battery shards and the go-changed leg, never from race-groups.sh",
    "core/internal/webui": "race-full extracts the console bundle into it; the groups that compile it are the console "
                           "groups, whose keys bind what builds the bundle",
    "modules/sessions": "ci-engine-binary.sh matches its caller's package patterns against this name and reads no "
                        "file in it; no race job runs it",
    "modules/sessions/egress": "the same pattern match in ci-engine-binary.sh",
}
# A path a running file names relative to another directory than the repository root or its own.
ELSEWHERE = {("scripts/private-leg.sh", "package.json"): "private-leg.sh looks for the package.json of the leg's own "
             "directory (cloud/control-plane for task test:cloud), which the cloud group hashes as its module"}
# race-key.py is itself in HARNESS, and the paths it names are the ones it hashes, not ones a race job runs.
NOT_SCANNED = {"scripts/race-key.py", *NOT_INPUTS}
# What runs: a running file that names one of these runs it, and its own reads are traced in turn.
RUNS = (".sh", ".py")
# The console build's modules: its configuration, its page and the console's own sources under web/src (tests and
# their helpers aside: Tailwind scans them as text, and the key binds all of web/ for that, but nothing builds them),
# and every module they import. What they import or open by relative path is read by the build: Vite bundles it and
# Tailwind follows the stylesheets' @import and @source.
WEB_ROOTS = ("web/vite.config.ts", "web/index.html")
WEB_MODULE = re.compile(r"\.(?:[cm]?[jt]sx?|css|html)$")
WEB_TEST = re.compile(r"(?:^|/)(?:e2e[\w-]*|tests?|__tests__|__mocks__)/|\.(?:test|spec)\.[cm]?[jt]sx?$")
WEB_SPECIFIER = re.compile(r"""(?:\bfrom\s*|\bimport\s*\(?\s*|\bimport\.meta\.glob\s*\(\s*\[?\s*|\brequire\s*\(\s*"""
                           r"""|\bnew\s+URL\s*\(\s*|@import\s+(?:url\()?\s*|@(?:source|plugin|config|reference)\s+"""
                           r"""(?:not\s+)?|\b(?:src|href)\s*=\s*)['"](\.{1,2}/[^'"?#]+)""")


def code_of(path, text):
    """The text of `path` that runs: shell and YAML without comments; Python's string literals without docstrings,
    and the local modules it imports, as the paths Python loads them from (the script's own directory first)."""
    if path.endswith(".py"):
        strings, previous = [], None
        for token in tokenize.generate_tokens(io.StringIO(text).readline):
            if token.type == tokenize.STRING and previous not in (None, tokenize.INDENT, tokenize.DEDENT,
                                                                  tokenize.NEWLINE):
                strings.append(token.string)
            if token.type not in (tokenize.COMMENT, tokenize.NL):
                previous = token.type
        for node in ast.walk(ast.parse(text)):
            names = ([a.name for a in node.names] if isinstance(node, ast.Import)
                     else [node.module] if isinstance(node, ast.ImportFrom) and node.module and not node.level
                     else [])
            for name in names:
                strings += [name.replace(".", "/") + ".py", name.replace(".", "/") + "/__init__.py"]
        return "\n".join(strings)
    return "\n".join(re.sub(r"(^|\s)#(?![{!]).*$", "", line) for line in text.splitlines())


def task_definition(taskfile, name):
    lines = taskfile.splitlines(keepends=True)
    head = f"  {name}:\n"
    if head not in lines:
        return None
    first = lines.index(head)
    stop = next((i for i in range(first + 1, len(lines))
                 if (lines[i].startswith("  ") and lines[i][2:3] not in (" ", "#", "\n"))
                 or lines[i][:1] not in ("", " ", "\n", "#")), len(lines))
    return "".join(lines[first:stop])


def expanded(text):
    """Each line of `text` that refers to variables `text` assigns literal words, once for every combination of those
    words in place of the references (64 at most per line)."""
    values = {}
    for m in ASSIGNMENT.finditer(text):
        values.setdefault(m.group(1), set()).add(m.group(3))
    lines = []
    for line in text.splitlines():
        names = [name for name in dict.fromkeys(m.group(1) for m in REFERENCE.finditer(line)) if name in values]
        for words in itertools.islice(itertools.product(*(sorted(values[name]) for name in names)), 64) if names else ():
            chosen = dict(zip(names, words))
            lines.append(REFERENCE.sub(lambda m: chosen.get(m.group(1), m.group(0)), line))
    return "\n".join(lines)


def named_paths(path, text, files, directories, packages=frozenset()):
    """The repository paths `path`'s code names: (word, path) for every word that is a committed file, or a committed
    directory written with a slash, from the repository root or from `path`'s directory; a committed directory
    written without one where shell code takes a path (PATH_COMMAND, DIRECTORY_OPTION, PARAMETER_DEFAULT); the same in
    every line that builds a path from variables the code assigns literal words (expanded); and every Go import path
    of this repository that is a package directory in `packages` (`go build github.com/olivaresai/olivares/cmd/x`
    reads cmd/x; a URL of the repository on GitHub is not a path)."""
    here = str(PurePath(path).parent)
    text = text + "\n" + expanded(text)

    def resolve(word, bare=False):
        for candidate in (os.path.normpath(word), os.path.normpath(f"{here}/{word}")):
            if candidate in files or (("/" in word or bare) and candidate in directories):
                return candidate
        return None

    for m in TOKEN.finditer(SHELL_PARAMETER.sub("${ ", text)):
        word = m.group(0)
        if word.startswith(M):
            if word[len(M):] in packages:
                yield word, word[len(M):]
            continue
        if (candidate := resolve(word)) is not None:
            yield word, candidate
    bare = [m.group(1) for m in DIRECTORY_OPTION.finditer(text)] + [m.group(1) for m in PARAMETER_DEFAULT.finditer(text)]
    for m in PATH_COMMAND.finditer(text):
        bare += [t.group(0) for t in TOKEN.finditer(m.group(1)) if not t.group(0).startswith("-")]
    for word in bare:
        if "/" not in word and not word.startswith(M) and (candidate := resolve(word, True)) is not None:
            yield word, candidate


def web_reads(root, files, directories):
    """What the console build's modules (WEB_ROOTS, the non-test sources under web/src and what they import) import or
    open by relative path. A glob reads the directory before its first wildcard."""
    queue = [f for f in files if f in WEB_ROOTS or (f.startswith("web/src/") and WEB_MODULE.search(f)
                                                     and not WEB_TEST.search(f))]
    seen, reads = set(queue), set()
    while queue:
        module = queue.pop()
        if (root / module).is_symlink() or not (root / module).is_file():
            continue
        for m in WEB_SPECIFIER.finditer((root / module).read_text(errors="replace")):
            specifier = m.group(1).split("*", 1)[0].rsplit("/", 1)[0] if "*" in m.group(1) else m.group(1)
            target = os.path.normpath(f"{PurePath(module).parent}/{specifier}")
            for candidate in (target, *(target + ext for ext in (".ts", ".tsx", ".mts", ".js", ".jsx", ".mjs"))):
                if candidate in files or candidate in directories:
                    reads.add(candidate)
                    if candidate in files and WEB_MODULE.search(candidate) and candidate not in seen:
                        seen.add(candidate)
                        queue.append(candidate)
                    break
    return reads


def workflow_reads(root, files):
    """Every repository path race-full.yml's jobs run or read, and every task they run ("task NAME"), with the scope
    it serves.

    From race-full.yml it follows what runs: a local action (`uses: ./…`, its action.yml and the files it runs from
    its own directory), a task (`task NAME`, its Taskfile definition) and every repository script a running file
    names, from the root or from its own directory, or a Python file imports; each repository path a running file's
    code names is read. The console build's own reads are what its modules under web/ import or open by relative path
    (web_reads); the build reads the rest of web/ too (Tailwind scans it), which the key binds whole."""
    directories = {str(PurePath(f).parent) for f in files} | {
        "/".join(f.split("/")[:i]) for f in files for i in range(1, f.count("/") + 1)}
    packages = {str(PurePath(f).parent) for f in files if f.endswith(".go")}
    taskfile = (root / "Taskfile.yml").read_text()
    exported = (root / ".olivares-public-export").is_file()
    reads, queue, done = {}, [(WORKFLOW, "every")], set()
    while queue:
        path, scope = queue.pop()
        scope = SCOPES.get(path, scope)
        reads.setdefault(path, set()).add(scope)
        if (path, scope) in done or path in NOT_SCANNED:
            continue
        done.add((path, scope))
        if path.startswith("task "):
            text = task_definition(taskfile, path[5:])
            reads.setdefault("Taskfile.yml", set()).add(scope)
        elif path in directories:
            if path + "/action.yml" in files:
                queue.append((path + "/action.yml", scope))
            continue
        elif path.endswith((*RUNS, ".yml")):
            text = (root / path).read_text()
        else:
            continue
        text = code_of(path, text)
        for m in re.finditer(r"uses:\s*\./([\w./-]+)", text):
            queue.append((m.group(1).rstrip("/"), scope))
        for m in TASK_CALL.finditer(text):
            if task_definition(taskfile, m.group(1)) is not None:
                queue.append(("task " + m.group(1), scope))
            elif not exported:
                raise AssertionError(f"{path} runs task {m.group(1)}, which Taskfile.yml does not define")
            else:
                # The Community export withholds a task that races a withheld tree (test:cloud) with that tree.
                reads.setdefault("Taskfile.yml", set()).add(SCOPES.get("task " + m.group(1), scope))
        source = "Taskfile.yml" if path.startswith("task ") else path
        for word, named in named_paths(source, text, files, directories, packages):
            if (path, word) in ELSEWHERE or named == path:
                continue
            if named in files and named.endswith(RUNS):
                queue.append((named, scope))
            else:
                reads.setdefault(named, set()).add(scope)
    if "console" in {s for scopes in reads.values() for s in scopes}:
        for named in web_reads(root, files, directories):
            reads.setdefault(named, set()).add("console")
    # A task the trace ran stays among the reads ("task NAME"): which definitions of the Taskfile a scope runs is
    # what binds it (unbound_reads).
    return reads


def console_digest_sources(root, files, candidates):
    """The candidates whose edit moves web-bundle-source-digest.sh's digest, measured on a copy of its inputs (a
    directory by an edit of every file in it; which of them the digest selects is test-web-build.py's)."""
    with tempfile.TemporaryDirectory() as temp:
        copy = Path(temp)
        for f in files:
            if f.startswith("web/") or f in ("docs/editions.md", "scripts/web-bundle-source-digest.sh"):
                (copy / f).parent.mkdir(parents=True, exist_ok=True)
                if not (root / f).is_symlink() and (root / f).is_file():
                    shutil.copyfile(root / f, copy / f)

        def digest():
            return subprocess.check_output(["bash", "scripts/web-bundle-source-digest.sh"], cwd=copy, text=True,
                                           env=dict(os.environ, OLIVARES_CLONE=str(copy)))

        before, moved = digest(), set()
        for candidate in candidates:
            targets = [copy / f for f in sorted(files) if (f == candidate or f.startswith(candidate + "/"))
                       and (copy / f).is_file()]
            originals = [t.read_bytes() for t in targets]
            for target, original in zip(targets, originals):
                target.write_bytes(original + b"\n// moved\n")
            if targets and digest() != before:
                moved.add(candidate)
            for target, original in zip(targets, originals):
                target.write_bytes(original)
        return moved


def under(path, entries):
    return any(path == e or path.startswith(e + "/") for e in entries)


def unbound_reads(root, files, reads):
    """The reads (workflow_reads) that no key binds for every scope they serve, NOT_INPUTS aside: "path (scopes)"."""
    spec = key["load_spec"](root)
    every = set(key["HARNESS"]) | set(key["WORKSPACE"])
    # .get: the same check names what an older race-key.py leaves out, instead of stopping at a missing name.
    console = (set(key.get("CONSOLE_TOOLCHAIN", ())) | set(key.get("CONSOLE_OPTIONAL", ()))
               | set(key.get("CONSOLE_TREES", ())) | {key["CONSOLE_PACKAGE_DIR"]})
    # Tailwind scans the build's own directory whole, so a read in it is bound by CONSOLE_TREES or not at all; only a
    # read outside it can be bound by the source digest alone, and only those are measured against the digest (one
    # run of the digest script each).
    build = str(PurePath(WEB_ROOTS[0]).parent)
    console |= console_digest_sources(root, files, [p for p, s in reads.items() if "console" in s
                                                    and not p.startswith("task ") and not under(p, [build])
                                                    and not under(p, console)])
    # The Taskfile counts by the definitions the race jobs run: CONSOLE_TASKS for the console (the key's
    # taskfile_tasks, which refuses a definition that runs another task), the whole file (a cloud runtime input) for
    # the cloud group. A task the trace ran in a scope is bound the same way.
    tasks = set(key.get("CONSOLE_TASKS", ()))
    if tasks:
        console.add("Taskfile.yml")
    cloud = {spec["cloud_module_dir"], *spec.get("cloud_runtime_inputs", [])}

    def bound(path, entries):
        """A file under an entry; a directory as an entry, under one, or every file in it bound."""
        inside = [f for f in files if f.startswith(path + "/")]
        return under(path, entries) or (path not in files and bool(inside) and all(under(f, entries) for f in inside))

    # A file inside a Go package directory is not bound by that alone: the package's files count only for the groups
    # whose tests reach it, and a read serves every group (or every console group) whose job makes it.
    unbound = []
    for path, scopes in sorted(reads.items()):
        if path.startswith("task "):
            if not all(s == "cloud" or (s == "console" and path[5:] in tasks) for s in scopes):
                unbound.append(f"{path} ({', '.join(sorted(scopes))})")
            continue
        if path in NOT_INPUTS or bound(path, every):
            continue
        needed = {"every": every, "console": console, "cloud": cloud}
        if not all((s == "every" and path in PACKAGES_NAMED) or bound(path, needed[s]) for s in scopes):
            unbound.append(f"{path} ({', '.join(sorted(scopes))})")
    return unbound


class WorkflowReads(unittest.TestCase):
    """An input of the build or the run that the key does not hash lets a race row vouch for code it never raced.
    Every repository path a race-full job runs or reads is traced from the workflow; each must be one the key binds
    for the groups it serves, or one NOT_INPUTS names with its reason.

    What the trace does not see: it reads the workflow, the tasks, the actions and the scripts they run, never the Go
    test sources the race jobs compile. A Go test that opens a repository file outside the packages its group reaches
    (`os.ReadFile("../../x")`, `filepath.Join("..", "..", "web", ...)`, a path joined to `filepath.Abs("../..")`) is
    bound only by its group's runtime_inputs in race-groups.json, which DeclaredRuntimeInputs holds entry by entry.
    Measured on the tree of this change (git grep over every *_test.go for `"../`, `filepath.Join("..",` and
    `Abs("..`): 484 lines in 256 test files; their literal paths resolve to 248 distinct paths, 155 of them committed
    and 154 of those outside the test's own package directory (web 26, cloud 20, modules 19, scripts 12, docs-site 12,
    connectors 9, core 9, commercial 8, clients 7, docs 7, appliance 5, packaging 5, 15 elsewhere). A path joined from a
    variable the test computes is not counted. In shell it does not see a path assembled from a command's output
    (`$(dirname "$0")/..` aside, which it reads as the running file's directory), nor one a Python script joins from
    separate literals."""

    def test_every_repository_path_race_full_runs_or_reads_is_a_key_input(self):
        files = set(subprocess.check_output(["git", "ls-files"], cwd=ROOT, text=True).splitlines())
        reads = workflow_reads(ROOT, files)
        self.assertEqual(unbound_reads(ROOT, files, reads), [],
                         "race-full reads these and no key binds them for the groups they serve")
        # unbound_reads counts the Taskfile for the console by this definition alone (the key's taskfile_tasks).
        self.assertEqual(sorted(key["CONSOLE_TASKS"]), ["build:web"])
        self.assertEqual({p for p, s in reads.items() if p.startswith("task ") and "console" in s}, {"task build:web"})
        # The trace itself: the console build's inputs, the PostgreSQL roles, a script one runs from its own directory,
        # a library one sources and a path a script takes as a shell parameter's default (race-groups.sh reads its
        # specification as `${OLIVARES_RACE_GROUPS:-scripts/race-groups.json}`) are among what it reaches.
        for path in ("web/scripts/console-modules.ts", "scripts/capture-web-generation.py",
                     "scripts/check-web-bundle-freshness.sh", "Taskfile.yml", "deploy/postgres/01-app-role.sql",
                     "scripts/race-groups.sh", "scripts/pg-test-env.sh", ".github/actions/olivares-tool-cache/install.sh",
                     "scripts/cpu-quota.sh", "scripts/lib/git-env.sh", "docs/editions.md", "scripts/race-groups.json",
                     ".github/ci/pr-suite-shards.txt", "core/internal/webui/dist"):
            with self.subTest(path=path):
                self.assertIn(path, reads)
        self.assertEqual(reads["web/scripts/console-modules.ts"], {"console"})
        # web-bundle-source-digest.sh takes the console's directory as a parameter's default, `${...:-web}`.
        self.assertIn("console", reads["web"])
        self.assertIn("every", reads["scripts/cpu-quota.sh"])
        self.assertIn("every", reads["scripts/race-groups.json"])
        self.assertIn("scripts/race-groups.json", key["HARNESS"])
        # A key that left the console's directory out names its reads at once, without measuring each against the
        # source digest.
        measured = []

        def digest_sources(root, files, candidates):
            measured.extend(candidates)
            return set()

        with mock.patch.dict(unbound_reads.__globals__, {"console_digest_sources": digest_sources}), \
                mock.patch.dict(key, {"CONSOLE_TREES": ()}):
            left_out = unbound_reads(ROOT, files, reads)
        self.assertIn("web/scripts/console-modules.ts (console)", left_out)
        self.assertEqual([p for p in measured if p.startswith("web/")], [])
        # Each named package is a Go package directory a race-full job still names.
        for path in PACKAGES_NAMED:
            with self.subTest(named=path):
                self.assertIn("every", reads.get(path, set()))
                self.assertTrue(any(f.startswith(path + "/") and f.endswith(".go") and f.count("/") == path.count("/") + 1
                                    for f in files))

    def test_an_unbound_read_fails_the_trace(self):
        """The trace on a copy of the tree that reads one more file in each way a race job reads one: the check
        names each of them."""
        files = set(subprocess.check_output(["git", "ls-files"], cwd=ROOT, text=True).splitlines())
        added = {"web/src/escape.ts": "import notes from '../../README.md?raw'\nexport default notes\n",
                 "scripts/capture_helper.py": "VALUE = 1\n", "scripts/release/planted-step.sh": "true\n",
                 "scripts/release/planted-spec.json": "{}\n", "scripts/release/planted-read.sh": "true\n"}
        files |= set(added)
        with tempfile.TemporaryDirectory() as temp:
            copy = Path(temp)
            for f in files:
                if f in added or (ROOT / f).is_symlink() or not (ROOT / f).is_file():
                    continue
                if (f.startswith("web/") or f.endswith((".sh", ".py", ".yml"))
                        or f in ("scripts/race-groups.json", key["PRIVATE_SPEC"], "docs/editions.md")):
                    (copy / f).parent.mkdir(parents=True, exist_ok=True)
                    shutil.copyfile(ROOT / f, copy / f)
            for f, text in added.items():
                (copy / f).parent.mkdir(parents=True, exist_ok=True)
                (copy / f).write_text(text)

            def append(path, text):
                (copy / path).write_text((copy / path).read_text() + text)

            # A step runs one more script; a running script runs one from its own directory, builds a package of
            # this repository by import path and takes a file as a shell parameter's default; the console capture
            # imports a module beside it; a console source imports a file outside web/; build:web runs one more
            # task. scripts/ holds a Go file (misspell-census.go), so the first two also prove that a file is not
            # bound for being below a directory with Go code in it.
            workflow = (copy / WORKFLOW).read_text().replace(
                "run: bash scripts/ci-session-boundary.sh", "run: bash scripts/ci-session-boundary.sh && "
                "bash scripts/release/planted-step.sh", 1)
            self.assertIn("scripts/release/planted-step.sh", workflow)
            (copy / WORKFLOW).write_text(workflow)
            append("scripts/with-pg-env.sh", '\nbash "$(dirname "${BASH_SOURCE[0]}")/check-boundary.sh"\n'
                                             f'go build -o "$TMPDIR/api" {M}core/api\n'
                                             'SPEC="${OLIVARES_PLANTED_SPEC:-scripts/release/planted-spec.json}"\n'
                                             # A directory walked by its bare name, one taken by an option, and a
                                             # script named through variables that hold literal words.
                                             "find deploy -maxdepth 2 -name '*.sql' -exec cat {} +\n"
                                             'tar -C packaging -cf "$TMPDIR/packaging.tar" .\n'
                                             '_d1=scripts; _d2=release; _f=planted-read.sh; cat "$_d1/$_d2/$_f"\n')
            # build:web runs one more task by the shell (the key's taskfile_tasks refuses such a definition).
            taskfile = (copy / "Taskfile.yml").read_text()
            self.assertIn("      - bash scripts/build-web.sh\n", taskfile)
            (copy / "Taskfile.yml").write_text(
                taskfile.replace("      - bash scripts/build-web.sh\n",
                                 "      - bash scripts/build-web.sh && task planted:task\n", 1)
                + "\n  planted:task:\n    cmds:\n      - true\n")
            append("scripts/capture-web-generation.py", "\nimport capture_helper\n")
            reads = workflow_reads(copy, files)
            unbound = unbound_reads(copy, files, reads)
        found = {}
        for entry in unbound:
            path, scopes = entry[:-1].rsplit(" (", 1)
            found[path] = set(scopes.split(", "))
        for path, scope in (("scripts/release/planted-step.sh", "every"), ("scripts/check-boundary.sh", "every"),
                            ("core/api", "every"), ("scripts/capture_helper.py", "console"), ("README.md", "console"),
                            ("scripts/release/planted-spec.json", "every"), ("task planted:task", "console"),
                            ("deploy", "every"), ("packaging", "every"), ("scripts/release/planted-read.sh", "every")):
            with self.subTest(read=path):
                self.assertIn(scope, found.get(path, set()), f"{path} ({scope}) is not named among {sorted(found)}")


def make_workspace(tree):
    """A committed two-module Go workspace with the race harness, on which race-key.py runs for real."""
    files = {
        "go.work": "go 1.22\n\nuse (\n\t./w\n\t./cmd\n)\n",
        "go.work.sum": "",
        "w/go.mod": f"module {M}w\n\ngo 1.22\n",
        "w/w.go": "package w\n\nfunc W() int { return 1 }\n",
        "w/w_test.go": 'package w\n\nimport "testing"\n\nfunc TestW(t *testing.T) { _ = W() }\n',
        "cmd/go.mod": f"module {M}cmd\n\ngo 1.22\n",
        "cmd/main.go": "package main\n\nfunc main() {}\n",
        "cmd/main_test.go": 'package main\n\nimport "testing"\n\nfunc TestMain1(t *testing.T) {}\n',
        "scripts/race-groups.json": json.dumps({
            "groups": [{"name": "workspace", "patterns": [M + "w/..."]}], "root_shards": [{"name": "root-a"}],
            "excluded": [{"pattern": M + "cmd"}], "root_package": M + "cmd", "cloud_task_group": "workspace",
            "step_ceiling_minutes": 80}),
    }
    for path in key["HARNESS"]:
        files.setdefault(path, "# harness\n")
    for path, text in files.items():
        (tree / path).parent.mkdir(parents=True, exist_ok=True)
        (tree / path).write_text(text)
    for name in ("race-key.py", "race-ledger.py", "race-evidence.py", "lib/test_name_shard.py"):
        shutil.copy(HERE / name, tree / "scripts" / name)


class CommittedWorkspace(unittest.TestCase):
    """A committed fixture workspace and race-key.py run on it."""

    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.tree = Path(temp.name)
        make_workspace(self.tree)
        self.git("init", "-q")
        self.commit("candidate")

    def git(self, *args):
        return subprocess.check_output(["git", "-c", "user.name=Fixture", "-c", "user.email=test@localhost",
                                        *args], cwd=self.tree, text=True).strip()

    def commit(self, message):
        self.git("add", "-A")
        self.git("commit", "-qm", message)

    def run_key(self, check=True):
        env = dict(os.environ, GOTOOLCHAIN="local", GOFLAGS="")
        return subprocess.run([sys.executable, "-I", self.tree / "scripts/race-key.py"], cwd=self.tree, env=env,
                              capture_output=True, text=True, check=check)

    def keys(self):
        return json.loads(self.run_key().stdout)


class RealWorkspace(CommittedWorkspace):
    """race-key.py over a real Go workspace: what `go list` reaches, from a clean committed checkout only."""

    def test_readme_changes_no_key_and_go_changes_only_its_group(self):
        before = self.keys()
        self.assertEqual(set(before), {"workspace", "root-a"})
        self.git("commit", "--allow-empty", "-qm", "same inputs")
        self.assertEqual(before, self.keys())
        (self.tree / "README.md").write_text("prose\n")
        refused = self.run_key(check=False)
        self.assertNotEqual(refused.returncode, 0)
        self.assertIn("?? README.md", refused.stderr)
        self.commit("documentation")
        self.assertEqual(before, self.keys())
        (self.tree / "w/w.go").write_text("package w\n\nfunc W() int { return 2 }\n")
        self.commit("Go source")
        after = self.keys()
        self.assertNotEqual(before["workspace"]["key"], after["workspace"]["key"])
        self.assertEqual(before["root-a"]["key"], after["root-a"]["key"])

    def test_the_environment_that_changes_the_build_or_the_race_runtime_changes_every_key(self):
        """The build and race-runtime environment, through `go env` and the process environment as setup reads
        them: each name moves every key."""
        before = self.keys()
        names = [("GOFIPS140", "latest"), ("GODEBUG", "http2client=0"), ("GORACE", "halt_on_error=1"),
                 ("CGO_CFLAGS", "-O1"), ("CGO_CPPFLAGS", "-DPLANTED"), ("CGO_CXXFLAGS", "-O1"),
                 ("CGO_LDFLAGS", "-Wl,--as-needed"), ("CC", "cc"), ("CXX", "c++")]
        if platform.machine() in ("x86_64", "AMD64"):
            names.append(("GOAMD64", "v2"))
        for name, value in names:
            with self.subTest(name=name):
                env = dict(os.environ, GOTOOLCHAIN="local", GOFLAGS="", **{name: value})
                run = subprocess.run([sys.executable, "-I", self.tree / "scripts/race-key.py"], cwd=self.tree,
                                     env=env, capture_output=True, text=True, check=True)
                after = json.loads(run.stdout)
                self.assertTrue(all(before[g]["key"] != after[g]["key"] for g in before), name)

    def test_a_committed_link_counts_by_its_target(self):
        """committed_tree reads each link's text from Git: a link in w's testdata to a file no package owns moves w's
        group when that file changes, and no other."""
        (self.tree / "captures").mkdir()
        (self.tree / "captures/one.json").write_text("{}\n")
        (self.tree / "w/testdata").mkdir()
        os.symlink("../../captures/one.json", self.tree / "w/testdata/one.json")
        self.commit("a link into a directory no package owns")
        before = self.keys()
        (self.tree / "captures/one.json").write_text('{"changed": true}\n')
        self.commit("the link's target changes")
        after = self.keys()
        self.assertNotEqual(before["workspace"]["key"], after["workspace"]["key"])
        self.assertEqual(before["root-a"]["key"], after["root-a"]["key"])

    def test_a_package_go_cannot_load_fails_the_plan(self):
        (self.tree / "w/w.go").write_text('package w\n\nimport "example.com/absent"\n')
        self.commit("broken import")
        self.assertNotEqual(self.run_key(check=False).returncode, 0)

    def test_a_declared_path_the_tree_lacks_could_not_look(self):
        """race-key.py on a real checkout: root seconds declared and absent, or moved, end with «could not look»
        (exit 2) naming the path; the exported snapshot plans without them, as race-groups.sh does. A declared
        runtime input or cloud control plane the tree lacks ends the same way."""
        spec_path = self.tree / "scripts/race-groups.json"
        original = json.loads(spec_path.read_text())
        seconds = ".github/ci/race-root-seconds.tsv"

        def declare(**fields):
            spec_path.write_text(json.dumps(dict(original, **fields)))
            self.commit("the specification declares " + ", ".join(fields))

        def refused(path):
            run = self.run_key(check=False)
            self.assertEqual(run.returncode, 2, run.stderr)
            self.assertIn("COULD NOT LOOK", run.stderr)
            self.assertIn(path, run.stderr)

        declare(root_seconds=seconds)
        refused(seconds)
        (self.tree / seconds).parent.mkdir(parents=True)
        (self.tree / seconds).write_text("TestMain1\t1\n")
        self.commit("the root seconds")
        measured = self.keys()
        self.git("mv", seconds, ".github/ci/moved-seconds.tsv")
        self.commit("the seconds move, their declaration does not")
        refused(seconds)
        (self.tree / ".olivares-public-export").touch()
        self.commit("the exported snapshot")
        self.assertEqual(set(self.keys()), set(measured))
        self.git("rm", "-q", ".olivares-public-export")
        self.git("mv", ".github/ci/moved-seconds.tsv", seconds)
        self.commit("the development tree again")
        self.assertEqual(self.keys(), measured)
        for fields, named in (({"root_runtime_inputs": ["deploy/absent"]}, "deploy/absent"),
                              ({"cloud_module_dir": "cloud/absent"}, "cloud/absent")):
            with self.subTest(named=named):
                declare(root_seconds=seconds, **fields)
                refused(named)


class SpecPaths(unittest.TestCase):
    """Every path race-groups.json names is in the tree, so a file moved without its declaration turns the change red
    here rather than leaving a key that binds nothing at the old path."""

    def test_every_path_race_groups_json_names_is_in_the_tree(self):
        files = subprocess.check_output(["git", "ls-files"], cwd=ROOT, text=True).splitlines()
        present = set(files) | {"/".join(f.split("/")[:i]) for f in files for i in range(1, f.count("/") + 1)}
        spec = key["load_spec"](ROOT)
        # What the Community export may lack, and only there: what race-groups.sh and race-key.py let it lack.
        exported = (ROOT / key["EXPORT_MARKER"]).is_file()
        published = exported and not (ROOT / "scripts/export-public.sh").is_file()
        absent_ok = ({p for g in spec["groups"] for p in g.get("absent_when_unpublished", [])}
                     | {e["pattern"] for e in spec.get("excluded", []) if e.get("absent_when_unpublished")})
        cloud_gone = published and spec["cloud_module_dir"] not in present
        named, missing = set(), []

        def walk(value, where, reader=None):
            if isinstance(value, dict):
                for field, inner in value.items():
                    walk(inner, where + [field], value.get("with") if field == "path" else reader)
            elif isinstance(value, list):
                for inner in value:
                    walk(inner, where, reader)
            elif isinstance(value, str) and "/" in value and not re.search(r"\s", value) and where[-1] != "schema":
                first = value.split("/")[0]
                if not value.startswith(M) and "." in first and not first.startswith("."):
                    return  # another module's import path: race-groups.sh matches it against the packages Go lists
                path = value[len(M):].removesuffix("/...") if value.startswith(M) else value
                named.add(path)
                if path in present or (
                        (reader is not None and reader not in present and exported)
                        or (where[-1] == "with" and exported)
                        or (published and value in absent_ok)
                        or (cloud_gone and where[-1] in ("cloud_module_dir", "cloud_runtime_inputs"))
                        or (exported and where[-1] == "root_seconds")):
                    return
                missing.append(f"{'.'.join(map(str, where))}: {value}")

        walk(spec, [])
        self.assertEqual(missing, [], "race-groups.json names these and the tree has none of them")
        # The walk reads every kind of path the file holds.
        for path in (spec["root_seconds"], spec["cloud_module_dir"], "cmd/olivares", "deploy/reverse-proxy",
                     "clients/generator/whole_sdk_licensed_test.go", "scripts/install.sh", "web/openapi/whole"):
            with self.subTest(path=path):
                self.assertIn(path, named)


DEP = "example.com/dep"


def module_proxy(proxy, versions):
    """A GOPROXY directory serving `DEP` at each version, laid out as the module proxy protocol says."""
    base = proxy / DEP / "@v"
    base.mkdir(parents=True)
    (base / "list").write_text("".join(v + "\n" for v in versions))
    for version in versions:
        mod = f"module {DEP}\n\ngo 1.22\n"
        (base / f"{version}.mod").write_text(mod)
        (base / f"{version}.info").write_text(json.dumps({"Version": version, "Time": "2026-01-01T00:00:00Z"}))
        with zipfile.ZipFile(base / f"{version}.zip", "w") as archive:
            archive.writestr(f"{DEP}@{version}/go.mod", mod)
            archive.writestr(f"{DEP}@{version}/dep.go", f'package dep\n\nconst Version = "{version}"\n')


class WorkspaceVersionSelection(CommittedWorkspace):
    """With real Go: a requirement raised in one workspace module's go.mod changes what another module builds, and
    so the key of that module's group."""

    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        outside = Path(temp.name)
        module_proxy(outside / "proxy", ["v0.1.0", "v0.2.0"])
        self.env = dict(os.environ, GOTOOLCHAIN="local", GOFLAGS="-modcacherw", GOPROXY=(outside / "proxy").as_uri(),
                        GOSUMDB="off", GONOSUMDB="", GOPRIVATE="", GOMODCACHE=str(outside / "modcache"))
        self.env.pop("GOWORK", None)
        super().setUp()
        # w and cmd both import the dependency and ask for v0.1.0.
        for module, source in (("w", "w/w.go"), ("cmd", "cmd/main.go")):
            text = (self.tree / source).read_text().replace("\n\nfunc", f'\n\nimport _ "{DEP}"\n\nfunc', 1)
            (self.tree / source).write_text(text)
            self.go(module, "mod", "edit", f"-require={DEP}@v0.1.0")
            self.go(module, "mod", "tidy")
        self.commit("both modules require the dependency at v0.1.0")

    def go(self, module, *args):
        # Each module's own go.mod and go.sum, as a developer edits them (outside the workspace).
        subprocess.run(["go", *args], cwd=self.tree / module, env=dict(self.env, GOWORK="off"), check=True,
                       capture_output=True)

    def run_key(self, check=True):
        return subprocess.run([sys.executable, "-I", self.tree / "scripts/race-key.py"], cwd=self.tree,
                              env=self.env, capture_output=True, text=True, check=check)

    def test_a_requirement_raised_only_in_another_modules_go_mod_changes_the_group_that_builds_it(self):
        before = self.keys()
        self.go("cmd", "get", f"{DEP}@v0.2.0")
        self.commit("cmd asks for v0.2.0")
        # Only cmd's module files changed: w's go.mod still asks for v0.1.0.
        self.assertEqual(self.git("diff", "--name-only", "HEAD~1", "HEAD").split(), ["cmd/go.mod", "cmd/go.sum"])
        self.assertIn(f"{DEP} v0.1.0", (self.tree / "w/go.mod").read_text())
        # The workspace builds w with v0.2.0 ...
        listed = subprocess.check_output(["go", "list", "-m", DEP], cwd=self.tree, env=self.env, text=True)
        self.assertEqual(listed.split(), [DEP, "v0.2.0"])
        # ... so the key of w's group moves with it.
        after = self.keys()
        self.assertNotEqual(before["workspace"]["key"], after["workspace"]["key"])


if __name__ == "__main__":
    unittest.main()
