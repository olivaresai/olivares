#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The battery of scripts/check-sessions-api-entry.py, on fixture repositories.

Each case builds a throwaway git repository at the real layout, runs a COPY of the script there and reads its
exit status and output. The sessions API lives in web/src/lib/api/sessions/; web/src/features/agentops/ keeps
one-line re-exports of it at the old paths for one release.
"""

import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().with_name("check-sessions-api-entry.py")
MOVED = ("types", "api", "auth-boundary", "engine-tools", "launch-readiness", "host-tools")
OLD = "web/src/features/agentops"
NEW = "web/src/lib/api/sessions"


class SessionsApiEntryTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(dir=os.environ.get("TMPDIR"))
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
        self.env.update(GIT_CONFIG_GLOBAL="/dev/null", GIT_CONFIG_SYSTEM="/dev/null", GIT_CONFIG_NOSYSTEM="1",
                        GIT_TEMPLATE_DIR="", GIT_AUTHOR_NAME="Entry test", GIT_AUTHOR_EMAIL="test@example.invalid",
                        GIT_COMMITTER_NAME="Entry test", GIT_COMMITTER_EMAIL="test@example.invalid")
        subprocess.check_call(["git", "init", "-q"], cwd=self.root, env=self.env)
        (self.root / "scripts").mkdir()
        if SCRIPT.exists():
            shutil.copy2(SCRIPT, self.root / "scripts")
        # The layout after the move: the modules below the features, a one-line shim at each old path.
        for name in MOVED:
            self.put(f"{NEW}/{name}.ts", "export const x = 1\n")
            self.put(f"{OLD}/{name}.ts", f"// moved\nexport * from '@/lib/api/sessions/{name}'\n")

    def put(self, path, text):
        target = self.root / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(text)

    def check(self, want, pattern):
        got = subprocess.run([sys.executable, "-I", str(self.root / "scripts/check-sessions-api-entry.py")],
                             cwd=self.root, env=self.env, text=True, capture_output=True, timeout=30)
        out = got.stdout + got.stderr
        self.assertEqual(got.returncode, want, out)
        self.assertRegex(out, "(?s)" + pattern)

    def test_the_layout_after_the_move_passes(self):
        self.put("web/src/features/home/a.tsx", "import { agentOpsApi } from '@/lib/api/sessions/api'\n")
        self.check(0, "no file names the old paths")

    def test_every_form_of_the_old_absolute_path_fails_wherever_the_file_is(self):
        forms = {
            "web/src/components/a.tsx": "import type { RunDTO } from '@/features/agentops/types'\n",
            "web/src/features/home/b.tsx": "import { agentOpsApi } from '@/features/agentops/api'\n",
            "web/src/features/home/c.test.tsx": "vi.mock('@/features/agentops/api', () => ({}))\n",
            "web/src/features/home/d.test.tsx": "const m = await vi.importActual('@/features/agentops/auth-boundary')\n",
            "web/src/features/home/e.tsx": "const load = () => import('@/features/agentops/engine-tools')\n",
            "web/src/features/home/f.test.tsx": "const t = await orig<typeof import('@/features/agentops/api')>()\n",
            "web/src/features/home/g.ts": "export { x } from '@/features/agentops/launch-readiness'\n",
            "web/src/stores/h.ts": "import { y } from \"@/features/agentops/host-tools\"\n",
        }
        for path, text in forms.items():
            self.put(path, text)
        self.check(1, "8 reference")
        got = subprocess.run([sys.executable, "-I", str(self.root / "scripts/check-sessions-api-entry.py")],
                             cwd=self.root, env=self.env, text=True, capture_output=True)
        for path in forms:
            self.assertIn(path, got.stdout)

    def test_a_relative_path_to_an_old_file_fails_from_inside_agentops_and_from_e2e(self):
        self.put(f"{OLD}/run-queue.ts", "import type { RunDTO } from './types'\n")
        self.put(f"{OLD}/deep/x.ts", "import { agentOpsKeys } from '../api'\n")
        self.put("web/e2e-visual/fixtures.ts", "import type { RunDTO } from '../src/features/agentops/types'\n")
        self.put("web/e2e-visual/at.ts", "import type { RunDTO } from '../src/features/agentops/types.ts'\n")
        self.check(1, "4 reference")

    def test_other_agentops_files_and_other_features_of_the_same_name_are_fine(self):
        self.put(f"{OLD}/run-queue.ts", "export const q = 1\n")
        self.put(f"{OLD}/i18n/index.ts", "export {}\n")
        self.put("web/src/features/home/a.tsx",
                 "import { useQueueActions } from '@/features/agentops/run-queue'\nimport '@/features/agentops/i18n'\n")
        self.put("web/src/features/sessions/api.ts", "export const sessionsApi = 1\n")
        self.put("web/src/features/sessions/types.ts", "export type T = 1\n")
        self.put("web/src/features/sessions/b.ts", "import { sessionsApi } from './api'\nimport type { T } from './types'\n")
        self.put("web/src/lib/c.ts", "import { z } from 'zod'\nimport { q } from '@/lib/api/client'\n")
        self.check(0, "no file names the old paths")

    def test_the_shims_themselves_may_name_the_new_path_only(self):
        self.put(f"{OLD}/types.ts", "export * from '@/lib/api/sessions/types'\n")
        self.check(0, "no file names the old paths")

    def test_a_shim_that_re_exports_by_name_passes(self):
        # The DTO census refuses a star re-export of the API client, so api.ts names what it hands on.
        self.put(f"{OLD}/api.ts", "// the old door\nexport {\n  agentOpsApi,\n  agentOpsKeys,\n} from '@/lib/api/sessions/api'\n"
                                  "export type {\n  RunListParams,\n} from '@/lib/api/sessions/api'\n")
        self.check(0, "no file names the old paths")

    def test_a_by_name_shim_of_another_module_or_with_code_fails(self):
        for body in ("export { agentOpsApi } from '@/lib/api/sessions/types'\n",
                     "export { agentOpsApi } from '@/lib/api/sessions/api'\nexport const extra = 1\n",
                     "export { agentOpsApi } from '@/features/other/api'\n"):
            with self.subTest(body=body):
                self.put(f"{OLD}/api.ts", body)
                self.check(1, f"{OLD}/api.ts.*not a re-export")

    def test_an_old_path_that_holds_code_again_fails(self):
        self.put(f"{OLD}/api.ts", "export * from '@/lib/api/sessions/api'\nexport const extra = 1\n")
        self.check(1, f"{OLD}/api.ts.*not a re-export")

    def test_an_old_path_that_is_gone_is_fine(self):
        (self.root / OLD / "host-tools.ts").unlink()
        self.check(0, "no file names the old paths")

    def test_a_module_missing_from_the_new_folder_fails(self):
        (self.root / NEW / "api.ts").unlink()
        self.check(1, f"{NEW}/api.ts.*is missing")

    def test_a_module_of_the_new_folder_that_imports_a_feature_fails(self):
        self.put(f"{NEW}/auth-boundary.ts", "import { sessionsKeys } from '@/features/sessions/api'\n")
        self.check(1, f"{NEW}/auth-boundary.ts.*imports a feature")

    def test_a_relative_import_of_a_feature_from_the_new_folder_fails(self):
        self.put(f"{NEW}/api.ts", "import { x } from '../../../features/sessions/api'\n")
        self.check(1, f"{NEW}/api.ts.*imports a feature")

    def test_an_untracked_file_is_read_too(self):
        subprocess.check_call(["git", "add", "-A"], cwd=self.root, env=self.env)
        self.put("web/src/features/home/new.tsx", "import { agentOpsApi } from '@/features/agentops/api'\n")
        self.check(1, "web/src/features/home/new.tsx")

    def test_a_tree_without_the_console_is_could_not_look(self):
        shutil.rmtree(self.root / "web")
        self.check(2, "COULD NOT LOOK")


if __name__ == "__main__":
    unittest.main()
