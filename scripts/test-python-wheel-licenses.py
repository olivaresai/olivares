#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Unit tests for the MarkItDown Python wheel license checker embedded in the container recipes."""
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import types
import unittest

ROOT = Path(__file__).resolve().parents[1]
DOCKERFILES = (
    ROOT / 'packaging/container/Dockerfile.release',
    ROOT / 'Dockerfile',
)
REQUIREMENTS = ROOT / 'modules/documents/requirements.txt'
VENV_PYTHON = '/usr/lib/olivares/markitdown/bin/python3'
EXPECTED_RUN_PREFIX = (
    'RUN export UV_NO_CACHE=1 && uv venv --python /usr/bin/python3 /usr/lib/olivares/markitdown \\\n'
    '    && uv pip install --no-cache --only-binary=:all: '
    f'--python {VENV_PYTHON} --require-hashes \\\n'
    '       -r /usr/share/olivares/documents/requirements.txt \\\n'
    f'    && {VENV_PYTHON} -c "$(printf \'%s\\n\' \\\n'
)

# Minimal SPDX subset used only when the host Python running lint:public lacks packaging>=24.2;
# inside the container build (and in the MarkItDown venv) the pinned packaging.licenses._spdx is used directly.
FALLBACK_SPDX_LICENSES = {
    '0bsd': {'id': '0BSD', 'deprecated': False},
    'agpl-3.0': {'id': 'AGPL-3.0', 'deprecated': True},
    'agpl-3.0-only': {'id': 'AGPL-3.0-only', 'deprecated': False},
    'agpl-3.0-or-later': {'id': 'AGPL-3.0-or-later', 'deprecated': False},
    'apache-2.0': {'id': 'Apache-2.0', 'deprecated': False},
    'bsd-2-clause': {'id': 'BSD-2-Clause', 'deprecated': False},
    'bsd-3-clause': {'id': 'BSD-3-Clause', 'deprecated': False},
    'cc0-1.0': {'id': 'CC0-1.0', 'deprecated': False},
    'gpl-2.0': {'id': 'GPL-2.0', 'deprecated': True},
    'gpl-2.0-only': {'id': 'GPL-2.0-only', 'deprecated': False},
    'gpl-2.0-or-later': {'id': 'GPL-2.0-or-later', 'deprecated': False},
    'gpl-3.0': {'id': 'GPL-3.0', 'deprecated': True},
    'gpl-3.0-only': {'id': 'GPL-3.0-only', 'deprecated': False},
    'gpl-3.0-or-later': {'id': 'GPL-3.0-or-later', 'deprecated': False},
    'lgpl-2.1': {'id': 'LGPL-2.1', 'deprecated': True},
    'lgpl-2.1-only': {'id': 'LGPL-2.1-only', 'deprecated': False},
    'lgpl-2.1-or-later': {'id': 'LGPL-2.1-or-later', 'deprecated': False},
    'lgpl-3.0': {'id': 'LGPL-3.0', 'deprecated': True},
    'lgpl-3.0-only': {'id': 'LGPL-3.0-only', 'deprecated': False},
    'lgpl-3.0-or-later': {'id': 'LGPL-3.0-or-later', 'deprecated': False},
    'mit': {'id': 'MIT', 'deprecated': False},
    'mit-0': {'id': 'MIT-0', 'deprecated': False},
    'mit-cmu': {'id': 'MIT-CMU', 'deprecated': False},
    'mpl-2.0': {'id': 'MPL-2.0', 'deprecated': False},
    'psf-2.0': {'id': 'PSF-2.0', 'deprecated': False},
    'sspl-1.0': {'id': 'SSPL-1.0', 'deprecated': False},
    'zlib': {'id': 'Zlib', 'deprecated': False},
}
FALLBACK_SPDX_EXCEPTIONS = {
    'classpath-exception-2.0': {'id': 'Classpath-exception-2.0', 'deprecated': False},
    'gcc-exception-3.1': {'id': 'GCC-exception-3.1', 'deprecated': False},
    'gpl-3.0-linking-exception': {'id': 'GPL-3.0-linking-exception', 'deprecated': False},
    'llvm-exception': {'id': 'LLVM-exception', 'deprecated': False},
}


def extract_collector_source_from_text(text: str, label: str = '<dockerfile>') -> str:
    printf_blocks = re.findall(r'python3\s+-c\s+"\$\(printf', text)
    if len(printf_blocks) != 1:
        raise AssertionError(f'{label}: expected exactly 1 python3 -c "$(printf block, found {len(printf_blocks)}')
    lines = text.splitlines()
    run_idx = next(
        (i for i, line in enumerate(lines) if line.startswith(('RUN uv venv ', 'RUN export UV_NO_CACHE=1 && uv venv '))),
        None,
    )
    if run_idx is None:
        raise AssertionError(f'{label}: MarkItDown RUN instruction not found')
    end_idx = run_idx
    while end_idx < len(lines) and lines[end_idx].endswith('\\'):
        end_idx += 1
    if end_idx >= len(lines):
        raise AssertionError(f'{label}: unterminated MarkItDown RUN instruction')
    instruction = '\n'.join(lines[run_idx : end_idx + 1])
    if not instruction.startswith(EXPECTED_RUN_PREFIX):
        raise AssertionError(f'{label}: MarkItDown RUN shell framing before wheel check changed')
    if lines[end_idx] != '       )"':
        raise AssertionError(f'{label}: MarkItDown RUN instruction must end cleanly at `       )"`, got {lines[end_idx]!r}')
    snippet = instruction[instruction.index(f'{VENV_PYTHON} -c "$(printf') :]
    probe = snippet.replace(
        f'{VENV_PYTHON} -c ',
        'python3 -c "import sys; sys.stdout.write(sys.argv[1])" ',
        1,
    )
    return subprocess.check_output(['/bin/sh', '-c', probe], text=True)


def extract_collector_source(dockerfile: Path) -> str:
    return extract_collector_source_from_text(dockerfile.read_text(encoding='utf-8'), str(dockerfile))


def load_collector(source: str) -> dict:
    ns = {'__name__': 'wheel_licenses_under_test'}
    try:
        import packaging.licenses._spdx  # noqa: F401
        has_spdx = True
    except Exception:
        has_spdx = False
    if has_spdx:
        exec(compile(source, '<dockerfile-wheel-licenses>', 'exec'), ns)
        return ns
    saved = {k: sys.modules.get(k) for k in ('packaging', 'packaging.licenses', 'packaging.licenses._spdx')}
    pkg = types.ModuleType('packaging')
    lic = types.ModuleType('packaging.licenses')
    spdx = types.ModuleType('packaging.licenses._spdx')
    spdx.LICENSES = dict(FALLBACK_SPDX_LICENSES)
    spdx.EXCEPTIONS = dict(FALLBACK_SPDX_EXCEPTIONS)
    lic._spdx = spdx
    pkg.licenses = lic
    sys.modules['packaging'] = pkg
    sys.modules['packaging.licenses'] = lic
    sys.modules['packaging.licenses._spdx'] = spdx
    try:
        exec(compile(source, '<dockerfile-wheel-licenses>', 'exec'), ns)
    finally:
        for key, prev in saved.items():
            if prev is None:
                sys.modules.pop(key, None)
            else:
                sys.modules[key] = prev
    return ns


class PythonWheelLicenseTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        sources = [extract_collector_source(path) for path in DOCKERFILES]
        if sources[0] != sources[1]:
            raise AssertionError('Dockerfile and Dockerfile.release wheel license blocks differ')
        cls.mod = load_collector(sources[0])

    def test_dockerfiles_share_identical_wheel_collector(self) -> None:
        self.assertEqual(
            extract_collector_source(DOCKERFILES[0]),
            extract_collector_source(DOCKERFILES[1]),
        )

    def test_shell_framing_refuses_bypass_mutants(self) -> None:
        base = DOCKERFILES[0].read_text(encoding='utf-8')
        mutants = {
            'trailing || true': base.replace('\n       )"\n', '\n       )" || true\n', 1),
            'multiline || true': base.replace('\n       )"\n', '\n       )" \\\n    || true\n', 1),
            'semicolon before python': base.replace(f'    && {VENV_PYTHON} -c ', f'    ; {VENV_PYTHON} -c ', 1),
            'semicolon before uv pip install': base.replace('    && uv pip install ', '    ; uv pip install ', 1),
            # uv venv writes its cache to /root/.cache, a build leftover the release gate refuses to ship.
            'uv venv with its cache': base.replace('RUN export UV_NO_CACHE=1 && uv venv ', 'RUN uv venv ', 1),
            'cache turned off after uv venv': base.replace('RUN export UV_NO_CACHE=1 && uv venv ', 'RUN uv venv ', 1)
            .replace('    && uv pip install ', '    && export UV_NO_CACHE=1 && uv pip install ', 1),
            'earlier decoy python printf block': 'RUN python3 -c "$(printf \'%s\\n\' \'pass\')"\n' + base,
        }
        for name, mutated in mutants.items():
            with self.subTest(mutant=name):
                self.assertNotEqual(mutated, base, f'mutant {name!r} did not change Dockerfile text')
                with self.assertRaises(AssertionError):
                    extract_collector_source_from_text(mutated, name)

    def test_requirements_pins_packaging_with_spdx_tables(self) -> None:
        text = REQUIREMENTS.read_text(encoding='utf-8')
        match = re.search(r'^packaging==(\d+)\.(\d+)', text, re.MULTILINE)
        self.assertIsNotNone(match, 'modules/documents/requirements.txt must pin packaging>=24.2 for SPDX tables')
        version = (int(match.group(1)), int(match.group(2)))
        self.assertGreaterEqual(version, (24, 2))
        self.assertIn('from packaging.licenses import _spdx', extract_collector_source(DOCKERFILES[0]))

    def test_refuses_standard_copyleft_trove_classifiers_and_spdx_expressions(self) -> None:
        refused_classifiers = [
            'License :: OSI Approved :: GNU General Public License v3 (GPLv3)',
            'License :: OSI Approved :: GNU General Public License v2 or later (GPLv2+)',
            'License :: OSI Approved :: GNU Lesser General Public License v3 (LGPLv3)',
            'License :: OSI Approved :: GNU Affero General Public License v3',
            'License :: OSI Approved :: GNU Affero General Public License v3 or later (AGPLv3+)',
            'License :: OSI Approved :: GNU Library or Lesser General Public License (LGPL)',
            'License :: OSI Approved :: GNU General Public License (GPL)',
            'License :: OSI Approved :: Server Side Public License (SSPL)',
        ]
        for classifier in refused_classifiers:
            with self.subTest(classifier=classifier):
                self.assertFalse(self.mod['metadata_allowed']([], [], [classifier]))

        refused_expressions = [
            'GPL-2.0-only',
            'GPL-3.0-or-later',
            'LGPL-2.1-only',
            'LGPL-3.0-or-later',
            'AGPL-3.0-only',
            'SSPL-1.0',
            'GPL-3.0-only OR LGPL-2.1-only',
            'MIT AND GPL-2.0-only',
            '(MIT OR GPL-3.0-only) AND LGPL-2.1-only',
            'GPL-3.0-or-later WITH Classpath-exception-2.0',
            '(MIT OR',
            'GPL-2.0 or later',
            'GPL-3.0-only OR NONE',
            'GPL-3.0-only OR NOASSERTION',
            'GPL-3.0-only OR UNKNOWN',
            'MIT WITH GPL-3.0-only',
            'MIT WITH GPL-3.0-linking-exception',
            'MIT WITH AdditionRef-GPL',
            'MIT WITH not-an-exception',
            'MIT WITH Classpath-exception-2.0+',
            'LicenseRef-GPL',
            'DocumentRef-ext:LicenseRef-GPL',
            'GPL-3.0-only OR LicenseRef-',
            'GPL-3.0-only OR LicenseRef-foo+',
            'GPL-3.0-only OR not-a-license',
            'NONE',
            'NOASSERTION',
            'UNKNOWN',
        ]
        for expr in refused_expressions:
            with self.subTest(expr=expr):
                self.assertFalse(self.mod['metadata_allowed']([expr], [], []))

        refused_legacy = [
            'GNU General Public License v3 (GPLv3)',
            'GNU General Public License v2 or later (GPLv2+)',
            'GNU Lesser General Public License v3 (LGPLv3)',
            'GNU Affero General Public License v3',
            'GPLv3\nFull text follows',
            'MIT AND GPL-3.0-only',
            'GPL-2.0 or later',
            'LGPL-2.1 or newer',
            'AGPL-3.0 or above',
            'GPL-3.0 OR any',
            'GPL-3.0-only OR NONE',
            'GPL-3.0-only OR NOASSERTION',
            'GPL-3.0-only OR UNKNOWN',
            'MIT WITH GPL-3.0-only',
        ]
        for lic in refused_legacy:
            with self.subTest(legacy_license=lic):
                self.assertFalse(self.mod['metadata_allowed']([], [lic], []))

        # Non-SPDX legacy OR strings must never skip copyleft classifiers.
        self.assertFalse(
            self.mod['metadata_allowed'](
                [],
                ['GPL-2.0 or later'],
                ['License :: OSI Approved :: GNU General Public License v2 or later (GPLv2+)'],
            )
        )
        self.assertFalse(
            self.mod['metadata_allowed'](
                [],
                ['MIT OR not-a-license'],
                ['License :: OSI Approved :: GNU General Public License v3 (GPLv3)'],
            )
        )

    def test_allows_permissive_mpl_and_or_expressions_with_an_allowed_branch(self) -> None:
        allowed_expressions = [
            'MIT',
            'MIT-0',
            'MIT-CMU',
            'BSD-2-Clause',
            'BSD-3-Clause',
            'Apache-2.0',
            'MPL-2.0',
            'PSF-2.0',
            'Apache-2.0 OR BSD-3-Clause',
            'BSD-3-Clause AND 0BSD AND MIT AND Zlib AND CC0-1.0',
            'MPL-2.0 OR LGPL-2.1',
            'MPL-2.0 OR LGPL-2.1-only',
            'LGPL-2.1-only OR MIT',
            '(Apache-2.0 OR GPL-3.0-only) AND BSD-3-Clause',
            '(MIT OR GPL-3.0-only) AND (Apache-2.0 OR LGPL-3.0-only)',
            'Apache-2.0 WITH LLVM-exception',
            'MIT WITH AdditionRef-custom-1',
            'LicenseRef-Proprietary',
            'DocumentRef-ext-1:LicenseRef-Proprietary',
            'GPL-3.0-only OR LicenseRef-Proprietary',
            'GPL-3.0-only OR DocumentRef-ext-1:LicenseRef-Proprietary',
            'MIT+',
        ]
        for expr in allowed_expressions:
            with self.subTest(expr=expr):
                self.assertTrue(self.mod['metadata_allowed']([expr], [], []))

        # PEP 639 License-Expression with an allowed OR branch wins over unordered classifiers.
        self.assertTrue(
            self.mod['metadata_allowed'](
                ['MPL-2.0 OR LGPL-2.1-only'],
                [],
                [
                    'License :: OSI Approved :: Mozilla Public License 2.0 (MPL 2.0)',
                    'License :: OSI Approved :: GNU Lesser General Public License v2 (LGPLv2)',
                ],
            )
        )

        # Legacy License field with an explicit SPDX OR choice also allows an allowed branch.
        self.assertTrue(
            self.mod['metadata_allowed'](
                [],
                ['MPL-2.0 OR LGPL-2.1'],
                ['License :: OSI Approved :: GNU Lesser General Public License v2 (LGPLv2)'],
            )
        )

        allowed_legacy = [
            'MIT License',
            'MIT License (Expat)',
            '3-Clause BSD License',
            'Apache 2.0',
            'PSFL',
            'BSD-3-Clause, Apache-2.0, dependency licenses',
        ]
        for lic in allowed_legacy:
            with self.subTest(legacy_license=lic):
                self.assertTrue(self.mod['metadata_allowed']([], [lic], []))

        allowed_classifiers = [
            'License :: OSI Approved :: MIT License',
            'License :: OSI Approved :: BSD License',
            'License :: OSI Approved :: Apache Software License',
            'License :: OSI Approved :: Mozilla Public License 2.0 (MPL 2.0)',
            'License :: OSI Approved :: Python Software Foundation License',
        ]
        for classifier in allowed_classifiers:
            with self.subTest(classifier=classifier):
                self.assertTrue(self.mod['metadata_allowed']([], [], [classifier]))

    def test_collect_wheel_licenses_accepts_allowed_or_and_refuses_copyleft_wheel(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            site = root / 'site-packages'
            out = root / 'out'
            md_lic = root / 'MarkItDown-LICENSE.txt'
            md_lic.write_text('MIT\n', encoding='utf-8')

            dist = site / 'dualpkg-1.0.0.dist-info'
            (dist / 'licenses').mkdir(parents=True)
            (dist / 'METADATA').write_text(
                'Metadata-Version: 2.4\nName: dualpkg\nVersion: 1.0.0\n'
                'License-Expression: MPL-2.0 OR LGPL-2.1-only\n',
                encoding='utf-8',
            )
            (dist / 'licenses/LICENSE').write_text('MPL-2.0 text\n', encoding='utf-8')
            (dist / 'RECORD').write_text(
                'dualpkg-1.0.0.dist-info/licenses/LICENSE,,\n',
                encoding='utf-8',
            )
            self.mod['collect_wheel_licenses'](site, out, md_lic)
            self.assertTrue((out / 'dualpkg-1.0.0/licenses/LICENSE').is_file())
            self.assertIn('dualpkg\t1.0.0\tMPL-2.0 OR LGPL-2.1-only', (out / 'MANIFEST.tsv').read_text(encoding='utf-8'))

            bad = site / 'badpkg-2.0.0.dist-info'
            bad.mkdir(parents=True)
            (bad / 'METADATA').write_text(
                'Metadata-Version: 2.1\nName: badpkg\nVersion: 2.0.0\n'
                'Classifier: License :: OSI Approved :: GNU General Public License v3 (GPLv3)\n',
                encoding='utf-8',
            )
            with self.assertRaises(SystemExit) as ctx:
                self.mod['collect_wheel_licenses'](site, root / 'out2', md_lic)
            self.assertIn('disallowed wheel license for badpkg==2.0.0', str(ctx.exception))

    def test_refuses_unknown_or_missing_license_metadata(self) -> None:
        for exprs, raw_lics, clss in (
            ([], [], []),
            ([], [''], []),
            ([], ['   '], []),
            ([], ['UNKNOWN'], []),
            ([], ['NONE'], []),
            ([], ['NOASSERTION'], []),
            ([], ['UNKNOWN'], ['License :: OSI Approved :: GNU General Public License v3 (GPLv3)']),
        ):
            with self.subTest(exprs=exprs, raw_lics=raw_lics, clss=clss):
                self.assertFalse(self.mod['metadata_allowed'](exprs, raw_lics, clss))

        # Legacy License: UNKNOWN still allows a wheel whose Trove classifier declares an allowed license.
        self.assertTrue(
            self.mod['metadata_allowed'](
                [],
                ['UNKNOWN'],
                ['License :: OSI Approved :: MIT License'],
            )
        )

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            site = root / 'site-packages'
            md_lic = root / 'MarkItDown-LICENSE.txt'
            md_lic.write_text('MIT\n', encoding='utf-8')
            unk = site / 'nolicense-1.0.0.dist-info'
            unk.mkdir(parents=True)
            (unk / 'METADATA').write_text(
                'Metadata-Version: 2.1\nName: nolicense\nVersion: 1.0.0\n',
                encoding='utf-8',
            )
            with self.assertRaises(SystemExit) as ctx:
                self.mod['collect_wheel_licenses'](site, root / 'out', md_lic)
            self.assertIn('disallowed wheel license for nolicense==1.0.0: UNKNOWN', str(ctx.exception))


if __name__ == '__main__':
    unittest.main()
