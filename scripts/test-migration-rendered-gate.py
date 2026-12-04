#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Verify the migration append-only gate fingerprints rendered SQL and declared contracts, not Go AST."""

import importlib.util
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class RenderedMigrationGateTests(unittest.TestCase):
    temp_dir: tempfile.TemporaryDirectory[str]
    worktree: Path
    base_sha: str

    @classmethod
    def setUpClass(cls) -> None:
        cls.base_sha = subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=ROOT, text=True
        ).strip()
        cls.temp_dir = tempfile.TemporaryDirectory(prefix="mig-rendered-gate-")
        cls.worktree = Path(cls.temp_dir.name) / "tree"
        subprocess.run(
            ["git", "worktree", "add", "--detach", "-q", str(cls.worktree), cls.base_sha],
            cwd=ROOT,
            check=True,
        )
        # Overlay the current working tree's migration-gate files onto the detached worktree
        # so uncommitted or newly committed gate changes are what the suite exercises.
        tracked = subprocess.check_output(
            ["git", "diff", "--name-only", "HEAD"], cwd=ROOT, text=True
        ).splitlines()
        untracked = subprocess.check_output(
            ["git", "ls-files", "--others", "--exclude-standard"], cwd=ROOT, text=True
        ).splitlines()
        for rel in sorted(set(tracked + untracked)):
            if not rel or rel == "scripts/test-migration-rendered-gate.py":
                continue
            src = ROOT / rel
            dst = cls.worktree / rel
            if src.is_file():
                dst.parent.mkdir(parents=True, exist_ok=True)
                dst.write_bytes(src.read_bytes())
            elif dst.exists():
                dst.unlink()
        subprocess.run(["git", "add", "-A"], cwd=cls.worktree, check=True)
        diff_cached = subprocess.run(
            ["git", "diff", "--cached", "--quiet"], cwd=cls.worktree
        )
        if diff_cached.returncode != 0:
            subprocess.run(
                [
                    "git",
                    "-c",
                    "user.name=Test",
                    "-c",
                    "user.email=test@example.invalid",
                    "commit",
                    "-qm",
                    "gate baseline under test",
                ],
                cwd=cls.worktree,
                check=True,
            )
        cls.base_sha = subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=cls.worktree, text=True
        ).strip()

    @classmethod
    def tearDownClass(cls) -> None:
        try:
            subprocess.run(
                ["git", "worktree", "remove", "--force", str(cls.worktree)],
                cwd=ROOT,
                check=False,
                capture_output=True,
            )
            subprocess.run(["git", "worktree", "prune"], cwd=ROOT, check=False, capture_output=True)
        finally:
            cls.temp_dir.cleanup()

    def tearDown(self) -> None:
        subprocess.run(["git", "reset", "--hard", "-q", self.base_sha], cwd=self.worktree, check=True)
        subprocess.run(["git", "clean", "-fdq"], cwd=self.worktree, check=True)

    def run_gate(self) -> subprocess.CompletedProcess[str]:
        env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
        env["OLIVARES_MIGRATION_BASE"] = self.base_sha
        return subprocess.run(
            ["bash", "scripts/check-migrations.sh"],
            cwd=self.worktree,
            env=env,
            capture_output=True,
            text=True,
        )

    def test_reviewed_pair_tables_are_empty_and_no_0_9_baseline_exists(self) -> None:
        hashes_py = self.worktree / "scripts/check-migration-hashes.py"
        spec = importlib.util.spec_from_file_location("check_migration_hashes", hashes_py)
        assert spec is not None and spec.loader is not None
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        self.assertEqual(getattr(mod, "REVIEWED_BINDINGS", {}), {})
        self.assertEqual(getattr(mod, "REVIEWED_MIGRATIONS", {}), {})
        self.assertEqual(getattr(mod, "REVIEWED_BASE", {}), {})
        self.assertEqual(getattr(mod, "REVIEWED_DESCRIPTORS", {}), {})
        legacy_minor = "0" + ".9"
        for rel in ("scripts/check-migrations.sh", "scripts/check-migration-hashes.py"):
            text = (self.worktree / rel).read_text()
            self.assertIsNone(
                re.search(rf"\b{re.escape(legacy_minor)}\b", text),
                f"{rel} must not reference a legacy pre-1.0 baseline",
            )

    def test_pure_go_refactor_of_store_passes_without_reviewed_pairs(self) -> None:
        store_go = self.worktree / "core/internal/store/sqlstore/store.go"
        original = store_go.read_text()
        # Refactor both Close() and openPrepared() by routing a timeout constant through a
        # new helper function in store.go. Under AST reachability hashing this mutates both
        # openPrepared binding digests AND every migration graph that calls a .Close() method,
        # while leaving every rendered SQL statement, callback contract, runner and module
        # migration byte-for-byte identical.
        needle = "const migrationUnlockTimeout = 5 * time.Second"
        self.assertIn(needle, original)
        refactored = original.replace(
            needle,
            "func unlockBoundDuration() time.Duration { return 5 * time.Second }\n"
            "var migrationUnlockTimeout = unlockBoundDuration()",
            1,
        )
        self.assertIn("store.ResignOnCloseBound", refactored)
        refactored = refactored.replace(
            "store.ResignOnCloseBound",
            "resignCloseBound()",
            1,
        ) + "\nfunc resignCloseBound() time.Duration { return store.ResignOnCloseBound }\n"
        store_go.write_text(refactored)

        res = self.run_gate()
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)

    def test_one_char_change_in_applied_sql_file_fails_red(self) -> None:
        sql_files = sorted((self.worktree / "modules/sessions/migrations/sqlite").glob("0001_*.sql"))
        self.assertTrue(sql_files, "expected an applied sqlite migration in modules/sessions")
        target = sql_files[0]
        target.write_text(target.read_text() + "-- 1-char-drift\n")

        res = self.run_gate()
        self.assertEqual(res.returncode, 1, res.stdout + res.stderr)
        self.assertIn(target.name, res.stdout + res.stderr)
        self.assertIn("immutable", res.stdout + res.stderr)

    def test_one_char_change_in_applied_core_rendered_sql_fails_even_if_snapshot_rewritten(self) -> None:
        schema_go = self.worktree / "core/internal/store/sqlstore/schema.go"
        text = schema_go.read_text()
        old_stmt = "DROP INDEX IF EXISTS federation_configs_scope_uniq"
        self.assertIn(old_stmt, text)
        schema_go.write_text(text.replace(old_stmt, old_stmt + "_mutated", 1))

        res = self.run_gate()
        self.assertEqual(res.returncode, 1, res.stdout + res.stderr)
        self.assertIn("core/4", res.stdout + res.stderr)
        self.assertIn("immutable", res.stdout + res.stderr)

    def test_callback_contract_mutation_and_undeclared_callback_fail_red(self) -> None:
        # 1. Mutating an applied callback's SQL (v22 federation backfill) must turn check-migrations.sh red.
        schema_go = self.worktree / "core/internal/store/sqlstore/schema.go"
        original = schema_go.read_text()
        needle = "UPDATE federation_configs SET alias = 'dup-' || id WHERE alias IS NULL OR alias = ''"
        self.assertIn(needle, original)
        schema_go.write_text(
            original.replace(
                needle,
                "UPDATE federation_configs SET alias = 'dup2-' || id WHERE alias IS NULL OR alias = ''",
                1,
            )
        )
        res = self.run_gate()
        self.assertEqual(res.returncode, 1, res.stdout + res.stderr)
        self.assertIn("core/22", res.stdout + res.stderr)

        # 2. Adding a callback-bearing migration without declaring its contract must fail closed.
        anchor = "coreSecretUseTallyMigration(dia),"
        self.assertIn(anchor, original)
        schema_go.write_text(
            original.replace(
                anchor,
                anchor
                + "\n\t\tmigrate.Migration{Version: 999, Name: \"undeclared_callback\", "
                + "Exec: func(context.Context, *sql.Tx) error { return nil }},",
                1,
            )
        )
        res2 = self.run_gate()
        self.assertNotEqual(res2.returncode, 0, res2.stdout + res2.stderr)
        self.assertIn("999", res2.stdout + res2.stderr)


if __name__ == "__main__":
    unittest.main()
