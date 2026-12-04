#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The battery of scripts/check-import-boundary-ratchet.py, on fixture repositories.

Each case builds a throwaway git repository at the real layout, runs a COPY of the script there and reads its
exit status and output. The script reads no override: the fixtures need none. «Up» is an import from a feature folder by a
file of components/, lib/ or stores/, which the layering forbids.
"""

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().with_name("check-import-boundary-ratchet.py")
BASELINE = "web/eslint-rules/import-boundary-baseline.json"
UP = "import { thing } from '@/features/agentops/api'\n"
CLEAN = "import { thing } from '@/lib/api/client'\n"




class ImportBoundaryRatchetTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(dir=os.environ.get("TMPDIR"))
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
        self.env.update(GIT_CONFIG_GLOBAL="/dev/null", GIT_CONFIG_SYSTEM="/dev/null", GIT_CONFIG_NOSYSTEM="1",
                        GIT_TEMPLATE_DIR="", GIT_AUTHOR_NAME="Boundary test", GIT_AUTHOR_EMAIL="test@example.invalid",
                        GIT_COMMITTER_NAME="Boundary test", GIT_COMMITTER_EMAIL="test@example.invalid")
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
        return subprocess.run([sys.executable, "-I", str(self.root / "scripts/check-import-boundary-ratchet.py"),
                               *args], cwd=self.root, env=self.env, text=True, capture_output=True, timeout=30)

    def check(self, want, pattern, *args):
        got = self.run_script(*args)
        out = got.stdout + got.stderr
        self.assertEqual(got.returncode, want, out)
        self.assertRegex(out, "(?s)" + pattern)
        return got

    # What counts as an import up: a file of components/, lib/ or stores/ that is not a test.

    def test_every_form_of_import_up_is_found_in_the_three_folders(self):
        forms = {
            "src/components/a.tsx": UP,
            "src/lib/b.ts": "export type { Rail } from '@/features/sessions/display'\n",
            "src/stores/c.ts": "const load = () => import('@/features/settings/modules')\n",
            "src/components/d.tsx": "import { x } from '../../features/agentops/api'\n",
            "src/lib/e.ts": "import {\n  one,\n  two,\n} from '@/features/shared/thing'\n",
            "src/lib/f.ts": "import { y } from '@/features'\n",
            "src/components/g.tsx": "import '@/features/shared/i18n'\n",
        }
        for path, text in forms.items():
            self.put("web/" + path, text)
        self.baseline([])
        self.commit_base()
        got = self.check(1, "7 file")
        for path in forms:
            self.assertIn("web/" + path, got.stdout)

    def test_clean_imports_comments_tests_and_other_folders_are_not_counted(self):
        self.put("web/src/components/a.tsx", CLEAN + "// moved from '@/features/agentops/api' to the lib\n")
        self.put("web/src/components/a.test.tsx", UP)
        self.put("web/src/lib/b.spec.ts", UP)
        self.put("web/src/features/c.ts", UP)
        self.put("web/src/app/d.tsx", UP)
        self.put("web/src/lib/e.ts", "import { z } from '@/lib/features-flags'\nimport { w } from '@/features-x/y'\n")
        self.put("web/src/lib/f.ts", "import { v } from '@/lib/features/flags'\n")
        self.put("web/src/components/g.json", UP)
        self.baseline([])
        self.commit_base()
        self.check(0, "0 file")

    def test_an_untracked_file_is_read_too(self):
        self.baseline([])
        self.commit_base()
        self.put("web/src/components/new.tsx", UP)
        self.check(1, "web/src/components/new\\.tsx")

    # The tree against the baseline.

    def test_a_file_in_the_baseline_passes(self):
        self.put("web/src/components/a.tsx", UP)
        self.baseline(["src/components/a.tsx"])
        self.commit_base()
        self.check(0, "1 file.*baseline holds 1")

    def test_a_file_the_baseline_does_not_hold_fails(self):
        self.put("web/src/components/a.tsx", UP)
        self.put("web/src/components/b.tsx", UP)
        self.baseline(["src/components/a.tsx"])
        self.commit_base()
        self.check(1, "web/src/components/b\\.tsx.*not in the baseline")

    def test_a_row_that_no_longer_imports_up_passes_and_says_to_drop_it(self):
        self.put("web/src/components/a.tsx", CLEAN)
        self.baseline(["src/components/a.tsx", "src/lib/gone.ts"])
        self.commit_base()
        self.check(0, "baseline can fall by 2.*--write")

    def test_a_missing_baseline_is_could_not_look(self):
        self.put("web/src/components/a.tsx", CLEAN)
        self.commit_base()
        self.check(2, "COULD NOT LOOK: cannot read")

    def test_a_baseline_that_is_not_a_list_of_unique_strings_is_could_not_look(self):
        for text in ("not json", '{"src/a.ts": 1}', "[1]", '["a", "a"]'):
            with self.subTest(text=text):
                self.put(BASELINE, text + "\n")
                self.check(2, "COULD NOT LOOK: the baseline is unreadable")

    def test_write_records_the_violators_sorted_and_the_check_then_passes(self):
        self.put("web/src/lib/b.ts", UP)
        self.put("web/src/components/a.tsx", UP)
        self.baseline(["src/components/a.tsx", "src/lib/b.ts", "src/lib/gone.ts"])
        self.commit_base()
        self.check(0, "wrote 2 file", "--write")
        self.assertEqual(json.loads((self.root / BASELINE).read_text()),
                         ["src/components/a.tsx", "src/lib/b.ts"])
        self.check(0, "2 file")

    def test_write_refuses_to_add_a_row(self):
        self.put("web/src/components/a.tsx", UP)
        self.baseline([])
        self.commit_base()
        self.check(1, "web/src/components/a\\.tsx", "--write")
        self.assertEqual(json.loads((self.root / BASELINE).read_text()), [])

    # The baseline against the base: a row cannot be added in the diff that adds the import.

    def test_the_base_comparison_passes_when_no_row_was_added(self):
        self.put("web/src/components/a.tsx", UP)
        self.baseline(["src/components/a.tsx"])
        base = self.commit_base()
        self.check(0, "no row was added", "--base", base)

    def test_a_dropped_row_passes_and_is_said(self):
        self.put("web/src/components/a.tsx", CLEAN)
        self.baseline(["src/components/a.tsx", "src/lib/b.ts"])
        base = self.commit_base()
        self.baseline(["src/lib/b.ts"])
        self.check(0, "baseline fell by 1", "--base", base)

    def test_a_row_added_with_its_import_in_the_same_diff_fails(self):
        self.put("web/src/components/a.tsx", UP)
        self.baseline(["src/components/a.tsx"])
        base = self.commit_base()
        self.put("web/src/lib/new.ts", UP)
        self.baseline(["src/components/a.tsx", "src/lib/new.ts"])
        self.check(1, "src/lib/new\\.ts.*did not hold", "--base", base)

    def test_a_renamed_file_keeps_its_row_under_the_new_name(self):
        body = "".join(f"const line{i} = {i}\n" for i in range(40))
        self.put("web/src/components/old.tsx", UP + body)
        self.baseline(["src/components/old.tsx"])
        base = self.commit_base()
        self.git("mv", "web/src/components/old.tsx", "web/src/components/new.tsx")
        self.baseline(["src/components/new.tsx"])
        self.check(0, "old\\.tsx moved to src/components/new\\.tsx.*no row was added", "--base", base)

    def test_a_baseline_absent_at_the_base_is_an_initial_landing(self):
        self.put("web/src/components/a.tsx", UP)
        self.put("README.md", "base\n")
        base = self.commit_base()
        self.baseline(["src/components/a.tsx"])
        self.check(0, "initial landing", "--base", base)

    def test_a_base_that_is_not_a_revision_is_could_not_look(self):
        self.put("web/src/components/a.tsx", CLEAN)
        self.baseline([])
        self.commit_base()
        self.check(2, "COULD NOT LOOK: .* is not a revision", "--base", "no-such-ref")


if __name__ == "__main__":
    unittest.main()
