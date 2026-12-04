#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Run the actual install-document RELEASE-VERSION readers on current and refused values.

RELEASE-VERSION holds only a bare MAJOR.MINOR release (its own header, and
check-release-version.sh refuses any other record), so both readers accept
1.0 and 1.1 and refuse the dated CalVer forms the published tags before 1.0 carry.
"""
import os
from pathlib import Path
import subprocess
import unittest

ROOT = Path(__file__).resolve().parent.parent
GUARD = "|| blind 'RELEASE-VERSION must be MAJOR.MINOR.PATCH'"


class InstallVersionTests(unittest.TestCase):
    def test_actual_version_readers(self):
        for name, variable in (("check-install-docs.sh", "version"),
                               ("test-install-docs.sh", "VERSION")):
            lines = [
                line for line in (ROOT / "scripts" / name).read_text().splitlines()
                if (line.startswith(f"printf '%s\\n' \"${variable}\" |") or f'<<<"${variable}"' in line)
                and line.endswith(GUARD)
            ]
            self.assertEqual(len(lines), 1, f"{name}: expected one RELEASE-VERSION reader line")
            code = 'blind() { echo "$*" >&2; exit 2; };\n' + lines[0]
            for version, expected in (("1.0.0", 0), ("1.0.1", 0), ("1.1.0", 0), ("1.10.0", 0), ("1.0", 2), ("26.10.1", 2),
                                      ("v26.9.0", 2), ("bad", 2), ("1x.0.0", 2), ("1.0.0.extra", 2),
                                      ("", 2)):
                with self.subTest(caller=name, version=version):
                    result = subprocess.run(["bash", "-c", code], text=True, capture_output=True,
                                            env=dict(os.environ, **{variable: version}))
                    self.assertEqual(result.returncode, expected, result.stderr)


if __name__ == "__main__":
    unittest.main()
