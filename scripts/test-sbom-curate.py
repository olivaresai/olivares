#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Unit tests for version-pinned SPDX SBOM license curations."""
import importlib.util
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location('sbom_curate', ROOT / 'scripts/sbom-curate.py')
CURATE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(CURATE)

LIBC_HASH_REF = 'LicenseRef-f597097efe3d97021f89170746bd3a0fb9a8b6fb26b82043ed68a4e0283bee6c'


def make_pkg(purl: str, concluded: str, comment: str = '') -> dict:
    pkg = {
        'name': purl,
        'licenseConcluded': concluded,
        'externalRefs': [{'referenceType': 'purl', 'referenceLocator': purl}],
    }
    if comment:
        pkg['comment'] = comment
    return pkg


class SBOMCurateTests(unittest.TestCase):
    def test_curates_all_pinned_modernc_libc_and_mcp_go_sdk_entries(self) -> None:
        doc = {
            'packages': [
                make_pkg(
                    'pkg:golang/modernc.org/libc@v1.80.1',
                    f'BSD-3-Clause AND GPL-2.0-only AND {LIBC_HASH_REF}',
                ),
                make_pkg(
                    'pkg:golang/modernc.org/libc@v1.80.1',
                    f'BSD-3-Clause AND {LIBC_HASH_REF}',
                    comment='Existing scanner note',
                ),
                make_pkg(
                    'pkg:golang/github.com/modelcontextprotocol/go-sdk@v1.8.0',
                    'Apache-2.0 AND CC-BY-4.0 AND MIT',
                ),
                make_pkg(
                    'pkg:golang/github.com/modelcontextprotocol/go-sdk@v1.9.0',
                    'Apache-2.0 AND CC-BY-4.0 AND MIT',
                ),
                make_pkg(
                    'pkg:golang/github.com/modelcontextprotocol/go-sdk@v1.9.0',
                    'NOASSERTION',
                ),
            ]
        }
        self.assertEqual(CURATE.curate_document(doc), 5)

        libc_gpl = doc['packages'][0]
        self.assertEqual(libc_gpl['licenseConcluded'], 'BSD-3-Clause AND MIT AND BSD-2-Clause')
        self.assertIn('testdata/nsz.repo.hu/libc-test/src/math/crlibm/COPYING', libc_gpl['comment'])
        self.assertIn('sys/types/types_linux_{amd64,arm64}.go', libc_gpl['comment'])
        self.assertIn('uuid/uuid/uuid_linux_{amd64,arm64}.go', libc_gpl['comment'])
        self.assertIn('LGPL-2.1-or-later', libc_gpl['comment'])
        self.assertIn('GCC Runtime Library Exception 3.1', libc_gpl['comment'])

        libc_no_gpl = doc['packages'][1]
        self.assertEqual(libc_no_gpl['licenseConcluded'], 'BSD-3-Clause AND MIT AND BSD-2-Clause')
        self.assertTrue(libc_no_gpl['comment'].startswith('Existing scanner note\n'))
        self.assertIn('uuid/uuid/uuid_linux_{amd64,arm64}.go', libc_no_gpl['comment'])

        for idx in (2, 3, 4):
            self.assertEqual(doc['packages'][idx]['licenseConcluded'], 'Apache-2.0 AND MIT')
            self.assertIn('CC-BY-4.0 applies only to documentation', doc['packages'][idx]['comment'])

    def test_does_not_curate_other_versions_unexpected_licenses_or_qualified_purls(self) -> None:
        cases = [
            ('pkg:golang/modernc.org/libc@v1.81.0', f'BSD-3-Clause AND GPL-2.0-only AND {LIBC_HASH_REF}'),
            ('pkg:golang/modernc.org/libc@v1.80.1', 'GPL-3.0-only'),
            ('pkg:golang/modernc.org/libc@v1.80.1', 'NOASSERTION'),
            ('pkg:golang/modernc.org/libc@v1.80.1?type=module', f'BSD-3-Clause AND GPL-2.0-only AND {LIBC_HASH_REF}'),
            ('pkg:golang/github.com/modelcontextprotocol/go-sdk@v1.8.0', 'NOASSERTION'),
            ('pkg:golang/github.com/modelcontextprotocol/go-sdk@v1.8.0', 'Apache-2.0 AND GPL-3.0-only'),
            ('pkg:golang/github.com/modelcontextprotocol/go-sdk@v1.9.0', 'Apache-2.0 AND GPL-3.0-only'),
            ('pkg:golang/github.com/modelcontextprotocol/go-sdk@v2.0.0', 'Apache-2.0 AND CC-BY-4.0 AND MIT'),
        ]
        doc = {'packages': [make_pkg(purl, expr) for purl, expr in cases]}
        self.assertEqual(CURATE.curate_document(doc), 0)
        for pkg, (_, expected_expr) in zip(doc['packages'], cases):
            self.assertEqual(pkg['licenseConcluded'], expected_expr)
            self.assertNotIn('comment', pkg)


if __name__ == '__main__':
    unittest.main()
