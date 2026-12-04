#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The battery of scripts/check-spanish-comment-ratchet.py, on fixture repositories.

Each case builds a throwaway git repository at the real layout, runs a COPY of the script there and reads its
exit status and output. The script reads no override: the fixtures need none.
"""

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().with_name("check-spanish-comment-ratchet.py")
BASELINE = "scripts/spanish-comments-baseline.json"
SPANISH = "// Cada uno pero los usuarios que no ven nada\n"
ENGLISH = "// This is for the users who see nothing\n"


class SpanishCommentRatchetTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(dir=os.environ.get("TMPDIR"))
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
        self.env.update(GIT_CONFIG_GLOBAL="/dev/null", GIT_CONFIG_SYSTEM="/dev/null", GIT_CONFIG_NOSYSTEM="1",
                        GIT_TEMPLATE_DIR="", GIT_AUTHOR_NAME="Ratchet test", GIT_AUTHOR_EMAIL="test@example.invalid",
                        GIT_COMMITTER_NAME="Ratchet test", GIT_COMMITTER_EMAIL="test@example.invalid")
        self.git("init", "-q")
        (self.root / "scripts").mkdir()
        if SCRIPT.exists():
            shutil.copy2(SCRIPT, self.root / "scripts")

    def git(self, *args):
        return subprocess.check_output(["git", "-c", "core.hooksPath=/dev/null", *args], cwd=self.root,
                                       env=self.env, text=True, timeout=20).strip()

    def put(self, path, text):
        target = self.root / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(text)

    def baseline(self, rows):
        self.put(BASELINE, json.dumps(rows) + "\n")

    def commit_base(self):
        self.git("add", "-A")
        self.git("commit", "-qm", "base")
        return self.git("rev-parse", "HEAD")

    def run_script(self, *args):
        return subprocess.run([sys.executable, "-I", str(self.root / "scripts/check-spanish-comment-ratchet.py"),
                               *args], cwd=self.root, env=self.env, text=True, capture_output=True, timeout=30)

    def check(self, want, pattern, *args):
        got = self.run_script(*args)
        out = got.stdout + got.stderr
        self.assertEqual(got.returncode, want, out)
        self.assertRegex(out, pattern)
        return got

    # What counts: the plain grep the script documents, one comment line at a time.

    def test_a_spanish_comment_line_is_counted_per_file(self):
        self.put("web/src/a.ts", SPANISH + "const x = 1\n" + SPANISH)
        self.baseline({})
        self.commit_base()
        self.check(1, r"web/src/a\.ts: 0 -> 2")

    def test_english_code_and_strings_are_not_counted(self):
        self.put("web/src/a.ts", ENGLISH + "const t = 'para los que no ven'\n/* para los que\n * This is English\n */\n")
        self.baseline({})
        self.commit_base()
        self.check(0, r"0 comment line")

    def test_a_block_comment_continuation_and_tsx_are_counted(self):
        self.put("web/src/b.tsx", "/**\n * Cuando el usuario pulsa, para los demas\n */\n")
        self.baseline({"web/src/b.tsx": 1})
        self.commit_base()
        self.check(0, r"1 comment line")

    def test_one_stopword_alone_is_not_spanish(self):
        self.put("web/src/a.ts", "// the word para alone\n")
        self.baseline({})
        self.commit_base()
        self.check(0, r"0 comment line")

    def test_only_typescript_under_web_src_is_read(self):
        self.put("web/src/a.json", SPANISH)
        self.put("web/e2e/a.ts", SPANISH)
        self.put("docs/a.ts", SPANISH)
        self.put("web/src/a.mts", SPANISH)
        self.baseline({})
        self.commit_base()
        self.check(0, r"0 comment line")

    def test_an_untracked_file_is_read_too(self):
        self.baseline({})
        self.commit_base()
        self.put("web/src/new.ts", SPANISH)
        self.check(1, r"web/src/new\.ts: 0 -> 1")

    # The tree against the baseline.

    def test_a_tree_at_its_baseline_passes(self):
        self.put("web/src/a.ts", SPANISH)
        self.baseline({"web/src/a.ts": 1})
        self.commit_base()
        self.check(0, r"1 comment line.*baseline holds 1")

    def test_a_tree_under_its_baseline_passes_and_says_to_lower_it(self):
        self.put("web/src/a.ts", ENGLISH)
        self.baseline({"web/src/a.ts": 3})
        self.commit_base()
        self.check(0, r"baseline can fall by 3.*--write")

    def test_a_file_over_its_baseline_fails(self):
        self.put("web/src/a.ts", SPANISH + SPANISH)
        self.baseline({"web/src/a.ts": 1})
        self.commit_base()
        self.check(1, r"web/src/a\.ts: 1 -> 2")

    def test_a_raise_cannot_hide_behind_a_fall_elsewhere(self):
        self.put("web/src/a.ts", ENGLISH)
        self.put("web/src/b.ts", SPANISH)
        self.baseline({"web/src/a.ts": 5})
        self.commit_base()
        self.check(1, r"web/src/b\.ts: 0 -> 1")

    def test_a_missing_baseline_is_could_not_look(self):
        self.put("web/src/a.ts", ENGLISH)
        self.commit_base()
        self.check(2, r"COULD NOT LOOK: cannot read")

    def test_a_baseline_that_is_not_json_or_has_a_bad_count_is_could_not_look(self):
        for text in ("not json", '{"web/src/a.ts": 0}', '{"web/src/a.ts": 1.5}', "[1]"):
            with self.subTest(text=text):
                self.put(BASELINE, text + "\n")
                self.check(2, r"COULD NOT LOOK: the baseline is unreadable")

    def test_write_records_the_tree_and_then_the_check_passes(self):
        self.put("web/src/a.ts", SPANISH + SPANISH)
        self.put("web/src/b.ts", ENGLISH)
        self.baseline({"web/src/a.ts": 5, "web/src/gone.ts": 9})
        self.commit_base()
        self.check(0, r"wrote 1 file", "--write")
        self.assertEqual(json.loads((self.root / BASELINE).read_text()), {"web/src/a.ts": 2})
        self.check(0, r"2 comment line")

    def test_write_refuses_to_raise_a_count(self):
        self.put("web/src/a.ts", SPANISH + SPANISH)
        self.baseline({"web/src/a.ts": 1})
        self.commit_base()
        self.check(1, r"web/src/a\.ts: 1 -> 2", "--write")
        self.assertEqual(json.loads((self.root / BASELINE).read_text()), {"web/src/a.ts": 1})

    # The baseline against the base: a number cannot rise in the diff that adds the site.

    def test_the_base_comparison_passes_when_nothing_rose(self):
        self.put("web/src/a.ts", SPANISH + SPANISH)
        self.baseline({"web/src/a.ts": 2})
        base = self.commit_base()
        self.check(0, r"no file rose", "--base", base)

    def test_a_lower_count_and_a_deleted_row_pass_and_are_said(self):
        self.put("web/src/a.ts", SPANISH)
        self.baseline({"web/src/a.ts": 2, "web/src/b.ts": 1})
        base = self.commit_base()
        self.baseline({"web/src/a.ts": 1})
        self.check(0, r"baseline fell by 2", "--base", base)

    def test_a_baseline_raised_in_the_same_diff_fails_even_when_the_tree_agrees(self):
        self.put("web/src/a.ts", SPANISH)
        self.baseline({"web/src/a.ts": 1})
        base = self.commit_base()
        self.put("web/src/a.ts", SPANISH + SPANISH)
        self.baseline({"web/src/a.ts": 2})
        self.check(1, r"web/src/a\.ts: 1 -> 2", "--base", base)

    def test_a_file_the_base_did_not_hold_fails(self):
        self.put("web/src/a.ts", SPANISH)
        self.baseline({"web/src/a.ts": 1})
        base = self.commit_base()
        self.put("web/src/c.ts", SPANISH)
        self.baseline({"web/src/a.ts": 1, "web/src/c.ts": 1})
        self.check(1, r"web/src/c\.ts: 0 -> 1.*did not hold", "--base", base)

    def test_a_renamed_file_keeps_its_count_under_the_new_name(self):
        body = "".join(f"const line{i} = {i}\n" for i in range(40))
        self.put("web/src/old.ts", SPANISH + body)
        self.baseline({"web/src/old.ts": 1})
        base = self.commit_base()
        self.git("mv", "web/src/old.ts", "web/src/new.ts")
        self.baseline({"web/src/new.ts": 1})
        self.check(0, r"(?s)old\.ts moved to web/src/new\.ts.*no file rose", "--base", base)

    def test_a_renamed_file_cannot_gain_lines_through_the_rename(self):
        body = "".join(f"const line{i} = {i}\n" for i in range(40))
        self.put("web/src/old.ts", SPANISH + body)
        self.baseline({"web/src/old.ts": 1})
        base = self.commit_base()
        self.git("mv", "web/src/old.ts", "web/src/new.ts")
        self.put("web/src/new.ts", SPANISH + SPANISH + body)
        self.baseline({"web/src/new.ts": 2})
        self.check(1, r"web/src/new\.ts: 1 -> 2", "--base", base)

    def test_a_baseline_absent_at_the_base_is_an_initial_landing(self):
        self.put("web/src/a.ts", SPANISH)
        self.put("README.md", "base\n")
        base = self.commit_base()
        self.baseline({"web/src/a.ts": 1})
        self.check(0, r"initial landing", "--base", base)

    def test_a_base_that_is_not_a_revision_is_could_not_look(self):
        self.put("web/src/a.ts", ENGLISH)
        self.baseline({})
        self.commit_base()
        self.check(2, r"COULD NOT LOOK: .* is not a revision", "--base", "no-such-ref")


if __name__ == "__main__":
    unittest.main()
