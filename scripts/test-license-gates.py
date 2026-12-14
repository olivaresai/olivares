#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Behavior tests for contributor and distribution license gates."""
import importlib.util
import pathlib
import re
import subprocess
import sys
import tempfile
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]


class CLATests(unittest.TestCase):
    def check(self, author: str, association: str, records: str) -> subprocess.CompletedProcess[str]:
        with tempfile.TemporaryDirectory() as tmp:
            record = pathlib.Path(tmp) / 'signatures'
            record.write_text(records)
            return subprocess.run(
                [sys.executable, str(ROOT / 'scripts/check-cla.py'), author, association, str(record)],
                capture_output=True, text=True,
            )

    def test_maintainer_pull_request_passes_from_github_association(self) -> None:
        for association in ('OWNER', 'MEMBER', 'COLLABORATOR'):
            self.assertEqual(self.check('maintainer', association, '').returncode, 0)

    def test_unknown_outside_author_is_rejected_with_signing_steps(self) -> None:
        # A name in a comment header grants nothing: only GitHub's association or a signer record does.
        for association in ('CONTRIBUTOR', 'FIRST_TIME_CONTRIBUTOR', 'FIRST_TIMER', 'NONE'):
            result = self.check('outside', association, '# Maintainers: outside\n')
            self.assertEqual(result.returncode, 1)
            self.assertIn('CONTRIBUTING.md#dco-sign-off-and-cla', result.stderr)

    def test_recorded_signer_passes_case_insensitively(self) -> None:
        self.assertEqual(self.check('SIGNER', 'CONTRIBUTOR', 'signer 2026-10-05 HA-CLA-I-1.0\n').returncode, 0)

    def test_malformed_record_does_not_grant_access(self) -> None:
        for record in ('outside\n', 'outside 2026-02-30 HA-CLA-I-1.0\n',
                       'outside 2026-10-05 unknown\n'):
            self.assertNotEqual(self.check('outside', 'NONE', record).returncode, 0)

    def test_signature_record_names_no_maintainer(self) -> None:
        # The export leak gate refuses a maintainer handle in a published file.
        self.assertNotIn('# Maintainers:', (ROOT / '.github/CLA-SIGNATURES').read_text())

    def test_only_public_non_bot_pull_requests_run_the_check(self) -> None:
        # Dependabot cannot sign, and the record format cannot hold a [bot] login.
        self.assertEqual(self.check('dependabot[bot]', 'NONE', '').returncode, 1)
        workflow = (ROOT / '.github/workflows/cla.yml').read_text()
        self.assertRegex(
            workflow,
            r"\n  cla:\n(?:    #.*\n)*    if: github\.repository == 'olivaresai/olivares'"
            r" && github\.event\.pull_request\.user\.type != 'Bot'\n",
        )
        self.assertIn('github.event.pull_request.author_association', workflow)

    def test_privileged_workflows_check_out_no_event_ref(self) -> None:
        # Scorecard Dangerous-Workflow flags any checkout ref taken from the event payload
        # in a privileged workflow; the trigger's default checkout is the trusted base.
        # Lexical guard: a ref passed through env or a step output is not seen.
        privileged = []
        for path in sorted((ROOT / '.github/workflows').glob('*.y*ml')):
            workflow = path.read_text()
            # Any `on:` form (block, inline list, quoted key) lies before `jobs:`.
            if re.search(r'\b(pull_request_target|workflow_run)\b', workflow.split('\njobs:', 1)[0]):
                privileged.append(path.name)
                self.assertNotRegex(
                    workflow,
                    r'(?im)^\s+(ref|repository):.*(github\.event\.(pull_request|workflow_run)\b'
                    r'|github\.head_ref\b|refs/pull/)',
                    msg=path.name,
                )
        self.assertIn('cla.yml', privileged)


class LicenseTests(unittest.TestCase):
    def setUp(self) -> None:
        spec = importlib.util.spec_from_file_location('license_gate', ROOT / 'scripts/license-gate.py')
        self.gate = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.gate)

    def test_only_approved_licenses_pass(self) -> None:
        for name in ('MIT', 'BSD-2-Clause', 'BSD-3-Clause', 'ISC', 'Apache-2.0', 'MPL-2.0', 'UPL-1.0'):
            self.gate.check_license('example.test/dep', name)
        for name in ('GPL-3.0', 'AGPL-3.0', 'LGPL-2.1', 'SSPL-1.0', 'BSL-1.1',
                     'Elastic-2.0', 'Unknown', '', 'MIT,GPL-3.0'):
            with self.assertRaises(ValueError, msg=name):
                self.gate.check_license('example.test/dep', name)

    def test_an_identified_license_holds_for_its_version_and_its_exact_file_only(self) -> None:
        import hashlib
        with tempfile.TemporaryDirectory() as tmp:
            text = pathlib.Path(tmp) / 'LICENSE'
            text.write_text('Licensed under the Apache License, Version 2.0\n')
            digest = hashlib.sha256(text.read_bytes()).hexdigest()
            module = {'Path': 'example.test/short-notice', 'Version': 'v1.0.0', 'Dir': tmp}
            self.gate.IDENTIFIED[('example.test/short-notice', 'v1.0.0')] = ('Apache-2.0', digest)
            try:
                self.assertEqual(self.gate.identified_license(module), ('Apache-2.0', text))
                # Another version, another module, or a changed or missing file: checked as usual.
                self.assertIsNone(self.gate.identified_license({**module, 'Version': 'v1.0.1'}))
                self.assertIsNone(self.gate.identified_license({**module, 'Path': 'example.test/other'}))
                self.assertIsNone(self.gate.identified_license({**module, 'Dir': ''}))
                text.write_text('Licensed under the GNU General Public License\n')
                self.assertIsNone(self.gate.identified_license(module))
                text.unlink()
                self.assertIsNone(self.gate.identified_license(module))
            finally:
                del self.gate.IDENTIFIED[('example.test/short-notice', 'v1.0.0')]

    def test_notice_includes_license_and_apache_notice(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / 'LICENSE').write_text('Apache license text\n')
            (root / 'NOTICE').write_text('Upstream attribution must survive\n')
            (root / 'sub').mkdir()
            (root / 'sub/NOTICE').write_text('Package-specific attribution\n')
            (root / 'LICENSE-3RD-PARTY.md').write_text('Third-party translated notices\n')
            (root / 'testdata').mkdir()
            (root / 'testdata/NOTICE').write_text('Uncompiled test fixture notice\n')
            text = self.gate.dependency_notice('example.test/dep', 'v1.0.0', root / 'LICENSE', root)
            self.assertIn('Apache license text', text)
            self.assertIn('Upstream attribution must survive', text)
            self.assertIn('example.test/dep v1.0.0', text)
            self.assertIn('Package-specific attribution', text)
            self.assertIn('Third-party translated notices', text)
            self.assertNotIn('Uncompiled test fixture notice', text)
            (root / 'sub/NOTICE').unlink()
            (root / 'sub/NOTICE').symlink_to('/etc/hosts')
            with self.assertRaises(ValueError):
                self.gate.dependency_notice('example.test/dep', 'v1.0.0', root / 'LICENSE', root)

    def test_mpl_replacement_or_vendor_is_rejected(self) -> None:
        for module in ({'Path': 'example.test/dep', 'Replace': {'Dir': '/tmp/patch'}},
                       {'Path': 'example.test/dep', 'Main': True},
                       {'Path': 'example.test/dep', 'Dir': '/src/vendor/example.test/dep'}):
            with self.assertRaises(ValueError):
                self.gate.check_mpl(module)

    def test_empty_report_fails_closed(self) -> None:
        with self.assertRaises(ValueError):
            self.gate.parse_report('')


if __name__ == '__main__':
    unittest.main()
