#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""A name group runs from a test binary built once, and falls back to `go test` where there is none.

Runs scripts/pr-suite-shards.sh's own `run_group` and `build_test_binaries` functions (extracted, not copied) with a fake
`go` and a fake test binary, and holds the command lines: the working directory, the flags, the pipe through test2json, the
exit status, and every case that must still run `go test`.
"""
import os
import re
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = (ROOT / "scripts/pr-suite-shards.sh").read_text()
PKG = "github.com/olivaresai/olivares/cmd/olivares"


def function(name):
    found = re.search(rf"(?ms)^{name}\(\) \{{.*?^\}}\n", SCRIPT)
    if not found:
        raise AssertionError(f"scripts/pr-suite-shards.sh defines no {name}()")
    return found[0]


class Harness(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="shard-bin-")
        self.addCleanup(self.temp.cleanup)
        self.dir = Path(self.temp.name)
        (self.dir / "bin").mkdir()
        (self.dir / "repo/cmd/olivares").mkdir(parents=True)
        (self.dir / "bins").mkdir()
        self.log = self.dir / "log"
        go = self.dir / "bin/go"
        go.write_text(
            '#!/bin/sh\n'
            'echo "go $*" >> "$FAKE_LOG"\n'
            'if [ "$1" = tool ] && [ "$2" = test2json ]; then cat; exit "${FAKE_T2J_RC:-0}"; fi\n'
            'if [ "$1" = test ] && [ "$2" = -c ]; then [ -z "$FAKE_BUILD_FAIL" ] || exit 1; while [ "$1" != -o ]; do shift; done; printf x > "$2"; chmod +x "$2"; exit 0; fi\n'
            'if [ "$1" = list ]; then echo "$FAKE_REPO/cmd/olivares"; exit 0; fi\n'
            'exit 0\n')
        go.chmod(0o755)
        self.binary = self.dir / "bins/cmd_olivares.test"
        self.binary.write_text('#!/bin/sh\necho "bin cwd=$(pwd) $*" >> "$FAKE_LOG"\necho "=== RUN   TestX"\nexit "${FAKE_BIN_RC:-0}"\n')
        self.binary.chmod(0o755)
        (self.dir / "bins/MANIFEST").write_text(f"{PKG}\tcmd_olivares.test\tcmd/olivares\n")
        wrapper = self.dir / "repo/scripts"
        wrapper.mkdir()
        (wrapper / "with-pg-env.sh").write_text('#!/bin/sh\necho "pg-env $*" >> "$FAKE_LOG"\nexec "$@"\n')

    def run_function(self, body, **env):
        code = ('set -uo pipefail\nROOT="$FAKE_REPO"\nTAG_ARGS=(-tags olivares_testabi)\ncannot() { printf "COULD NOT LOOK: %s\\n" "$*" >&2; exit 2; }\n'
                'say() { :; }\npartitioned_packages() { printf "%s\\n" "$FAKE_PARTITIONED"; }\n'
                + function("run_group") + function("build_test_binaries") + body)
        base = {"PATH": f"{self.dir / 'bin'}:{os.environ['PATH']}", "FAKE_LOG": str(self.log), "FAKE_REPO": str(self.dir / "repo"),
                "FAKE_PARTITIONED": PKG, "FAKE_BUILD_FAIL": "", "OLIVARES_SHARD_TEST_BINARIES": ""}
        base.update(env)
        result = subprocess.run(["bash", "-c", code], env=base, capture_output=True, text=True, cwd=self.dir / "repo")
        return result, (self.log.read_text().splitlines() if self.log.exists() else [])


class RunGroup(Harness):
    def test_without_binaries_it_runs_go_test_as_it_always_did(self):
        result, calls = self.run_function(f'JSON_ARGS=(-json)\nrun_group {PKG} "^(TestA|TestB)$" 90m\n')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual([c for c in calls if c.startswith("go ")], [f"go test -count=1 -json -tags olivares_testabi -timeout 90m -run ^(TestA|TestB)$ {PKG}"])

    def test_from_a_built_binary_it_runs_it_in_the_package_directory_through_test2json(self):
        result, calls = self.run_function(f'JSON_ARGS=(-json)\nrun_group {PKG} "^(TestA|TestB)$" 90m\n',
                                          OLIVARES_SHARD_TEST_BINARIES=str(self.dir / "bins"))
        self.assertEqual(result.returncode, 0, result.stderr)
        run = next(c for c in calls if c.startswith("bin "))
        self.assertIn(f"cwd={self.dir / 'repo/cmd/olivares'}", run)
        for flag in ("-test.count=1", "-test.timeout=90m", "-test.run=^(TestA|TestB)$", "-test.v=test2json", "-test.paniconexit0"):
            self.assertIn(flag, run)
        self.assertIn(f"go tool test2json -p {PKG}", calls)
        self.assertFalse([c for c in calls if c.startswith("go test")], "no go test: nothing is compiled")
        self.assertTrue(any(c.startswith("pg-env ") for c in calls), "the test PostgreSQL environment is still set up")
        self.assertIn("=== RUN   TestX", result.stdout, "the binary's output reaches test2json and then stdout")

    def test_the_binarys_exit_status_is_the_groups_status(self):
        result, _ = self.run_function(f'JSON_ARGS=(-json)\nrun_group {PKG} "^(TestA)$" 90m\necho "rc=$?"\n',
                                      OLIVARES_SHARD_TEST_BINARIES=str(self.dir / "bins"), FAKE_BIN_RC="3")
        self.assertIn("rc=3", result.stdout)

    def test_a_converter_that_fails_after_a_passing_binary_fails_the_group(self):
        # The binary passed, but test2json died after reading its output: the JSON stream the skip reader gets is missing or
        # cut, and the results of earlier groups would hide that. The group fails with the converter's status.
        result, calls = self.run_function(f'JSON_ARGS=(-json)\nrun_group {PKG} "^(TestA)$" 90m\necho "rc=$?"\n',
                                          OLIVARES_SHARD_TEST_BINARIES=str(self.dir / "bins"), FAKE_T2J_RC="4")
        self.assertIn(f"go tool test2json -p {PKG}", calls)
        self.assertIn("rc=4", result.stdout)

    def test_a_failing_binary_keeps_its_own_status_when_the_converter_also_fails(self):
        result, _ = self.run_function(f'JSON_ARGS=(-json)\nrun_group {PKG} "^(TestA)$" 90m\necho "rc=$?"\n',
                                      OLIVARES_SHARD_TEST_BINARIES=str(self.dir / "bins"), FAKE_BIN_RC="3", FAKE_T2J_RC="4")
        self.assertIn("rc=3", result.stdout)

    def test_without_json_a_package_not_in_the_manifest_or_no_directory_it_falls_back_to_go_test(self):
        for json_args, pkg in (("()", PKG), ("(-json)", "github.com/olivaresai/olivares/modules/sessions")):
            with self.subTest(json=json_args, pkg=pkg):
                self.log.unlink(missing_ok=True)
                result, calls = self.run_function(f'JSON_ARGS={json_args}\nrun_group {pkg} "^(TestA)$" 90m\n',
                                                  OLIVARES_SHARD_TEST_BINARIES=str(self.dir / "bins"))
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(len([c for c in calls if c.startswith("go test")]), 1, calls)
                self.assertFalse([c for c in calls if c.startswith("bin ")])

    def test_a_manifest_that_names_a_missing_binary_refuses_the_shard(self):
        self.binary.unlink()
        result, calls = self.run_function(f'JSON_ARGS=(-json)\nrun_group {PKG} "^(TestA)$" 90m\n',
                                          OLIVARES_SHARD_TEST_BINARIES=str(self.dir / "bins"))
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn("COULD NOT LOOK", result.stderr)
        self.assertFalse([c for c in calls if c.startswith("go test")], "a missing binary is not a reason to quietly rebuild")


class BuildTestBinaries(Harness):
    def test_it_builds_each_partitioned_package_once_and_records_where_to_run_it(self):
        out = self.dir / "built"
        result, calls = self.run_function(f'build_test_binaries "{out}"\n')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual([c for c in calls if c.startswith("go test")], [f"go test -c -tags olivares_testabi -o {out}/github.com_olivaresai_olivares_cmd_olivares.test {PKG}"])
        manifest = (out / "MANIFEST").read_text().splitlines()
        self.assertEqual(manifest, [f"{PKG}\tgithub.com_olivaresai_olivares_cmd_olivares.test\tcmd/olivares"])

    def test_a_failed_build_refuses_instead_of_leaving_a_manifest_that_lies(self):
        out = self.dir / "built"
        result, _ = self.run_function(f'build_test_binaries "{out}"\n', FAKE_BUILD_FAIL="1")
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertFalse((out / "MANIFEST").exists() and (out / "MANIFEST").read_text().strip(), "no row for a package that did not build")

    def test_the_script_has_the_subcommand_and_the_group_loop_calls_run_group(self):
        self.assertRegex(SCRIPT, r"(?m)^  build-tests\)")
        loop = SCRIPT[SCRIPT.index("for entry in \"${SHARD_GROUP_LIST[@]}\""):]
        self.assertIn('run_group "$GPKG" "$RE" "$CLOCK"', loop)
        self.assertNotIn('go test -count=1 "${JSON_ARGS[@]}" -timeout "${CLOCK}" -run "$RE" "$GPKG"', loop)

    def test_it_can_scope_build_to_selected_partitioned_packages_and_refuses_unknown(self):
        other = "github.com/olivaresai/olivares/modules/sessions"
        out = self.dir / "scoped"
        result, calls = self.run_function(
            f'build_test_binaries "{out}" "{PKG}"\n',
            FAKE_PARTITIONED=f"{PKG}\n{other}",
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(
            [c for c in calls if c.startswith("go test")],
            [f"go test -c -tags olivares_testabi -o {out}/github.com_olivaresai_olivares_cmd_olivares.test {PKG}"],
        )
        out_bad = self.dir / "bad"
        bad, _ = self.run_function(
            f'build_test_binaries "{out_bad}" "github.com/olivaresai/olivares/cmd/not-partitioned"\n',
            FAKE_PARTITIONED=f"{PKG}\n{other}",
        )
        self.assertEqual(bad.returncode, 2, bad.stdout + bad.stderr)
        self.assertIn("COULD NOT LOOK", bad.stderr)


def public_export():
    """True only in a stamped Community export (scripts/hub-leg.sh --classify), never in a development tree."""
    result = subprocess.run(["bash", str(ROOT / "scripts/hub-leg.sh"), "--classify", "--root", str(ROOT)],
                            capture_output=True, text=True, check=False)
    return result.returncode == 0 and result.stdout.strip() == "public"


# export-closure: absent-by-design .github/workflows/merge-gate-check.yml — read by this class only where the tree carries it; the export withholds the battery workflow
# export-closure: absent-by-design scripts/merge-gate-community-tree.sh — read as text by this class only where the tree carries it, never run; the export withholds it
@unittest.skipIf(not (ROOT / ".github/workflows/merge-gate-check.yml").is_file() and public_export(),
                 "the Community export withholds the development repository's battery workflow")
class BatteryPrebuiltBinaries(unittest.TestCase):
    def test_merge_gate_check_builds_packs_and_restores_partitioned_test_binaries(self):
        workflow = (ROOT / ".github/workflows/merge-gate-check.yml").read_text()
        self.assertIn("scripts/pr-suite-shards.sh build-tests", workflow)
        self.assertIn("scripts/merge-gate-community-tree.sh pack-tests", workflow)
        self.assertIn("scripts/merge-gate-community-tree.sh restore-tests", workflow)
        self.assertIn("community-test-binaries-${{ github.run_id }}-${{ github.run_attempt }}", workflow)
        self.assertIn("community-test-binaries-${{ github.run_id }}-${{ needs.community-partition.outputs.attempt }}", workflow)
        self.assertLess(
            workflow.index("embed the verified console output"),
            workflow.index("scripts/pr-suite-shards.sh build-tests"),
        )
        self.assertLess(
            workflow.index("scripts/merge-gate-community-tree.sh restore-tests"),
            workflow.index("task test:functional:shard"),
        )
        tree_script = (ROOT / "scripts/merge-gate-community-tree.sh").read_text()
        self.assertIn("pack-tests)", tree_script)
        self.assertIn("restore-tests)", tree_script)
        self.assertIn("OLIVARES_SHARD_TEST_BINARIES=", tree_script)
        evidence = (ROOT / "scripts/check-ci-evidence.py").read_text()
        self.assertIn("community-test-binaries-${{ github.run_id }}-${{ github.run_attempt }}", evidence)

    # export-closure: absent-by-design .github/workflows/pr-check.yml — read by this test only where the tree carries it; the export withholds the pull-request workflow
    # export-closure: absent-by-design scripts/ci-go-reached.py — a command line this test expects in the pull-request workflow, never read or run here; the export withholds it
    @unittest.skipIf(not (ROOT / ".github/workflows/pr-check.yml").is_file() and public_export(),
                     "the Community export withholds the development repository's pull-request workflow")
    def test_pr_check_builds_packs_and_restores_partitioned_test_binaries_in_both_trees(self):
        workflow = (ROOT / ".github/workflows/pr-check.yml").read_text()
        for expected in (
            "dev-test-binaries:",
            "scripts/ci-go-reached.py --base HEAD^1 --prebuilt-packages",
            "scripts/merge-gate-community-tree.sh pack-dev-tests",
            "scripts/merge-gate-community-tree.sh restore-dev-tests",
            "dev-test-binaries-${{ github.run_id }}-${{ github.run_attempt }}",
            "dev-test-binaries-${{ github.run_id }}-${{ needs.dev-test-binaries.outputs.attempt }}",
            "scripts/merge-gate-community-tree.sh pack-tests",
            "scripts/merge-gate-community-tree.sh restore-tests",
            "community-test-binaries-${{ github.run_id }}-${{ github.run_attempt }}",
            "community-test-binaries-${{ github.run_id }}-${{ needs.community-export.outputs.attempt }}",
        ):
            self.assertIn(expected, workflow)
        evidence = (ROOT / "scripts/check-ci-evidence.py").read_text()
        self.assertIn("('pr-check.yml', 'dev-test-binaries-${{ github.run_id }}-${{ github.run_attempt }}')", evidence)
        self.assertIn("('pr-check.yml', 'community-test-binaries-${{ github.run_id }}-${{ github.run_attempt }}')", evidence)


# export-closure: absent-by-design scripts/ci-go-changed-leg.sh — read as text by this class only where the tree carries it, its run_changed_group() run in a fixture repository, the script never run; the export withholds it
@unittest.skipIf(not (ROOT / "scripts/ci-go-changed-leg.sh").is_file() and public_export(),
                 "the Community export withholds the development repository's changed-test leg")
class ChangedLegGroupPrebuiltBinaries(Harness):
    def run_changed_group(self, body, **env):
        leg_script = (ROOT / "scripts/ci-go-changed-leg.sh").read_text()
        found = re.search(r"(?ms)^run_changed_group\(\) \{.*?^\}\n", leg_script)
        self.assertIsNotNone(found, "scripts/ci-go-changed-leg.sh must define run_changed_group()")
        code = (
            'set -uo pipefail\nOLIVARES_LEG_TREE_ROOT="$FAKE_REPO"\ntags=(-tags olivares_testabi)\n'
            + found[0]
            + body
        )
        base = {
            "PATH": f"{self.dir / 'bin'}:{os.environ['PATH']}",
            "FAKE_LOG": str(self.log),
            "FAKE_REPO": str(self.dir / "repo"),
            "OLIVARES_SHARD_TEST_BINARIES": "",
        }
        base.update(env)
        result = subprocess.run(["bash", "-c", code], env=base, capture_output=True, text=True, cwd=self.dir / "repo")
        return result, (self.log.read_text().splitlines() if self.log.exists() else [])

    def test_changed_leg_runs_prebuilt_binary_through_test2json_and_refuses_missing_binary(self):
        result, calls = self.run_changed_group(
            f'run_changed_group {PKG} "^(TestA|TestB)$"\n',
            OLIVARES_SHARD_TEST_BINARIES=str(self.dir / "bins"),
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        run = next(c for c in calls if c.startswith("bin "))
        self.assertIn(f"cwd={self.dir / 'repo/cmd/olivares'}", run)
        for flag in ("-test.count=1", "-test.timeout=25m", "-test.run=^(TestA|TestB)$", "-test.v=test2json", "-test.paniconexit0"):
            self.assertIn(flag, run)
        self.assertIn(f"go tool test2json -p {PKG}", calls)
        self.assertFalse([c for c in calls if c.startswith("go test")])

        self.log.unlink(missing_ok=True)
        self.binary.unlink()
        bad, bad_calls = self.run_changed_group(
            f'run_changed_group {PKG} "^(TestA)$"\n',
            OLIVARES_SHARD_TEST_BINARIES=str(self.dir / "bins"),
        )
        self.assertEqual(bad.returncode, 2, bad.stderr)
        self.assertFalse([c for c in bad_calls if c.startswith("go test")])


if __name__ == "__main__":
    unittest.main()
