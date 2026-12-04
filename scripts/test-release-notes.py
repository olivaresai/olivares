#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Release notes must come from the exact dated CHANGELOG section."""
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class ReleaseNotes(unittest.TestCase):
    def test_release_workflows_use_curated_notes(self) -> None:
        for name in ('release.yml',):
            path = ROOT / '.github/workflows' / name
            source = path.read_text()
            with self.subTest(workflow=name):
                args = next(line.strip().removeprefix('args: ') for line in source.splitlines()
                            if line.strip().startswith('args: release '))
                self.assertTrue('--release-notes' in args, 'GoReleaser does not receive curated notes')
                step = re.search(r'      - name: render release notes from CHANGELOG\n'
                                 r'        run: \|\n((?:          .+\n)+)', source)
                self.assertIsNotNone(step, 'No CHANGELOG extractor is wired')
                self.assertLess(step.start(), source.index('      - name: goreleaser release ('))
                command = '\n'.join(line[10:] for line in step[1].splitlines())
                with tempfile.TemporaryDirectory(dir=os.environ.get('TMPDIR')) as tmp:
                    work = Path(tmp) / 'checkout'
                    (work / 'scripts').mkdir(parents=True)
                    (work / 'scripts/render-release-notes.py').write_bytes(
                        (ROOT / 'scripts/render-release-notes.py').read_bytes())
                    (work / 'RELEASE-VERSION').write_text('# Published release\n1.10.1\n')
                    (work / 'CHANGELOG.md').write_text(
                        '## [Unreleased]\n\nNot shipped.\n\n'
                        '## [1.10.1] - 2026-10-04\n\n### Before you upgrade\n\nBack up.\n\n'
                        '### Known limits\n\nA limit.\n\n## [1.10.0] - 2026-10-01\n\nOld.\n')
                    self.assertIn('--publication-date', command, 'the step does not check the heading date')
                    # Nothing sets a date variable on the runner: the step compares with the day it runs.
                    self.assertEqual(source.count('RELEASE_DATE'), 0, 'a date variable nothing sets')
                    clock = Path(tmp) / 'clock'
                    clock.mkdir()
                    (clock / 'date').write_text('#!/bin/sh\n[ "$*" = "-u +%F" ] && echo "$TEST_TODAY" && exit 0\n'
                                                'exec /bin/date "$@"\n')
                    (clock / 'date').chmod(0o755)
                    path_with_clock = str(clock) + os.pathsep + os.environ['PATH']
                    result = subprocess.run(['bash', '-e', '-o', 'pipefail', '-c', command],
                                            cwd=work, capture_output=True, text=True,
                                            env=dict(os.environ, RUNNER_TEMP=tmp, RELEASE_TAG='1.10.1',
                                                     PATH=path_with_clock, TEST_TODAY='2026-10-04'))
                    self.assertEqual(result.returncode, 0, result.stderr)
                    parsed = shlex.split(args.replace('${{ runner.temp }}', tmp))
                    notes = Path(parsed[parsed.index('--release-notes') + 1]).read_text()
                    self.assertTrue(notes.startswith('## [1.10.1] - 2026-10-04\n'))
                    self.assertIn('### Before you upgrade', notes)
                    self.assertIn('### Known limits', notes)
                    self.assertNotIn('## [Unreleased]', notes)
                    self.assertNotIn('## [1.10.0]', notes)
                    # A tag made late on the heading's day starts this run after midnight: it publishes.
                    after_midnight = subprocess.run(['bash', '-e', '-o', 'pipefail', '-c', command],
                                                    cwd=work, capture_output=True, text=True,
                                                    env=dict(os.environ, RUNNER_TEMP=tmp, RELEASE_TAG='1.10.1',
                                                             PATH=path_with_clock, TEST_TODAY='2026-10-05'))
                    self.assertEqual(after_midnight.returncode, 0, after_midnight.stderr)
                    # A release run two or more days after the cut date still publishes without a UTC cliff.
                    later_days = subprocess.run(['bash', '-e', '-o', 'pipefail', '-c', command],
                                                cwd=work, capture_output=True, text=True,
                                                env=dict(os.environ, RUNNER_TEMP=tmp, RELEASE_TAG='1.10.1',
                                                         PATH=path_with_clock, TEST_TODAY='2026-10-06'))
                    self.assertEqual(later_days.returncode, 0, later_days.stderr)
                    # Last, because the failed redirect truncates the notes file: a future-dated heading
                    # after the publication date is refused.
                    future = subprocess.run(['bash', '-e', '-o', 'pipefail', '-c', command],
                                            cwd=work, capture_output=True, text=True,
                                            env=dict(os.environ, RUNNER_TEMP=tmp, RELEASE_TAG='1.10.1',
                                                     PATH=path_with_clock, TEST_TODAY='2026-10-03'))
                    self.assertNotEqual(future.returncode, 0)
                    self.assertIn('publication date', future.stderr)
                    if name == 'release.yml':
                        missing = subprocess.run(['bash', '-e', '-o', 'pipefail', '-c', command],
                                                 cwd=work, capture_output=True, text=True,
                                                 env=dict(os.environ, RUNNER_TEMP=tmp, RELEASE_TAG='24.10.0',
                                                          PATH=path_with_clock, TEST_TODAY='2026-10-04'))
                        self.assertNotEqual(missing.returncode, 0)

    def test_pr_lint_refuses_a_release_version_without_its_dated_section_first(self) -> None:
        # Both workflow callers execute this task. Its first command must reject
        # an undated release before the remaining common checks can run.
        source = (ROOT / 'Taskfile.yml').read_text()
        command = source.split('  lint:public:\n', 1)[1].split('    cmds:\n', 1)[1].splitlines()[0]
        command = command.removeprefix('      - ')
        self.assertTrue(command.startswith('python3 scripts/render-release-notes.py '))
        with tempfile.TemporaryDirectory(dir=os.environ.get('TMPDIR')) as tmp:
            work = Path(tmp) / 'checkout'
            (work / 'scripts').mkdir(parents=True)
            (work / 'scripts/render-release-notes.py').write_bytes(
                (ROOT / 'scripts/render-release-notes.py').read_bytes())
            published = '## [Unreleased]\n\nNot shipped.\n\n## [0.1] - 2026-10-10\n\nPublished.\n'
            cut = '## [Unreleased]\n\n## [0.2] - 2026-10-13\n\nCut.\n\n## [0.1] - 2026-10-10\n\nPublished.\n'
            next_cut = '## [Unreleased]\n\n## [0.3] - 2026-10-20\n\nCut.\n\n' + cut.split('\n\n', 1)[1]
            # The step must follow RELEASE-VERSION: 0.3 over the 0.2 cut is as red as 0.2 over 0.1.
            for version, changelog, ok in (('0.2', published, False), ('0.2', cut, True),
                                           ('0.3', cut, False), ('0.3', next_cut, True)):
                (work / 'RELEASE-VERSION').write_text('# Next release\n' + version + '\n')
                (work / 'CHANGELOG.md').write_text(changelog)
                result = subprocess.run(['bash', '-e', '-o', 'pipefail', '-c', command], cwd=work,
                                        capture_output=True, text=True)
                with self.subTest(version=version, cut=ok):
                    self.assertEqual(result.returncode == 0, ok, result.stderr)
                    if not ok:
                        self.assertIn('release notes:', result.stderr)

    def test_the_checked_in_release_version_has_its_dated_section(self) -> None:
        tag = next(line for line in (ROOT / 'RELEASE-VERSION').read_text().splitlines()
                   if line and not line.startswith('#'))
        result = subprocess.run([sys.executable, str(ROOT / 'scripts/render-release-notes.py'), tag],
                                capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(result.stdout.startswith('## [' + tag + '] - '))

    def render(self, source: str, tag: str = '1.10.1', *args: str) -> subprocess.CompletedProcess[str]:
        with tempfile.TemporaryDirectory(dir=os.environ.get('TMPDIR')) as tmp:
            changelog = Path(tmp) / 'CHANGELOG.md'
            changelog.write_text(source)
            return subprocess.run(
                [sys.executable, str(ROOT / 'scripts/render-release-notes.py'), tag,
                 '--changelog', str(changelog), *args], capture_output=True, text=True,
            )

    def test_markdown_and_web_json_preserve_the_same_section(self) -> None:
        section = ('## [1.10.1] - 2026-10-04\n\n### Known limits\n\n'
                   '- Keep **all** limits and [links](https://example.com).\n'
                   '  This continuation is not another change.\n\n'
                   '```markdown\n## [1.9.0] - 2026-09-01\n```\n')
        source = ('# Changelog\n\n## [Unreleased]\n\nNot shipped.\n\n' + section
                  + '\n## [1.10.0] - 2026-10-01\n\nOlder release.\n')
        markdown = self.render(source)
        self.assertEqual(markdown.returncode, 0, markdown.stderr)
        self.assertEqual(markdown.stdout, section)
        web = self.render(source, '1.10.1', '--format', 'json')
        self.assertEqual(web.returncode, 0, web.stderr)
        self.assertEqual(json.loads(web.stdout), {
            'version': '1.10.1', 'date': '2026-10-04', 'body': section,
        })

    def test_refuses_patch_and_v_tags_even_with_a_matching_section(self) -> None:
        for tag in ('1.0', '26.10.2', 'v1.0.0'):
            source = '## [' + tag + '] - 2026-10-07\n\nPublished changes.\n'
            self.assertNotEqual(self.render(source, tag).returncode, 0)

    def test_refuses_missing_duplicate_undated_invalid_or_empty_release(self) -> None:
        cases = [
            ('## [Unreleased]\n\nNot shipped.\n', '1.10.1'),
            ('## [Unreleased]\n\nNot shipped.\n', 'Unreleased'),
            ('## [1.10.1] - 2026-10-04\n\nA\n' * 2, '1.10.1'),
            ('## [1.10.1]\n\nA\n', '1.10.1'),
            ('## [1.10.1] - 2026-02-30\n\nA\n', '1.10.1'),
            ('## [1.10.1] - 2026-10-04\n\n', '1.10.1'),
            ('## [v1.10.1] - 2026-10-04\n\nA\n', '1.10.1'),
        ]
        for source, tag in cases:
            with self.subTest(source=source, tag=tag):
                result = self.render(source, tag)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(result.stdout, '')
                self.assertIn('release notes:', result.stderr)

    def test_a_dated_heading_must_not_follow_the_publication_date(self) -> None:
        # A section cut on or before the publication date publishes across midnight UTC without a 48-hour cliff.
        source = '## [1.10.1] - 2026-10-04\n\n### Changed\n\n- A change.\n'
        for given in ('2026-10-04', '2026-10-05', '2026-10-06', '2026-11-04'):
            with self.subTest(given=given):
                accepted = self.render(source, '1.10.1', '--publication-date', given)
                self.assertEqual(accepted.returncode, 0, accepted.stderr)
                self.assertTrue(accepted.stdout.startswith('## [1.10.1] - 2026-10-04\n'))
        # Across a month and a year end too.
        for heading, given in (('2026-10-31', '2026-11-01'), ('2026-12-31', '2027-01-01'), ('2028-02-28', '2028-02-29')):
            with self.subTest(heading=heading, given=given):
                turned = self.render(source.replace('2026-10-04', heading), '1.10.1', '--publication-date', given)
                self.assertEqual(turned.returncode, 0, turned.stderr)
        # Dated after the publication date: refused.
        for given in ('2026-10-03', '2025-10-05'):
            with self.subTest(given=given):
                other = self.render(source, '1.10.1', '--publication-date', given)
                self.assertEqual(other.returncode, 1, other.stderr)
                self.assertEqual(other.stdout, '')
                self.assertIn('release notes:', other.stderr)
                self.assertIn('publication date ' + given, other.stderr)
                self.assertIn('2026-10-04', other.stderr)
                self.assertIn('after the publication date', other.stderr)
        for bad in ('2026-10-4', '10/04/2026', '2026-02-30'):
            with self.subTest(bad=bad):
                refused = self.render(source, '1.10.1', '--publication-date', bad)
                self.assertEqual(refused.returncode, 1, refused.stderr)
                self.assertEqual(refused.stdout, '')
                self.assertIn('publication date', refused.stderr)
        # Without the option the date is not compared: the lint step runs before any tag exists.
        self.assertEqual(self.render(source).returncode, 0)

    def test_the_1_0_body_names_no_earlier_release(self) -> None:
        # The 1.0 notes name no earlier release and speak to no reader who ran one.
        changelog = os.environ.get('OLIVARES_PUBLIC_CHANGELOG', str(ROOT / 'CHANGELOG.md'))
        result = subprocess.run([sys.executable, str(ROOT / 'scripts/render-release-notes.py'), '1.0.0',
                                 '--changelog', changelog], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        body = result.stdout
        heading, rest = body.split('\n', 1)
        self.assertRegex(heading, r'^## \[1\.0\.0\] - \d{4}-\d{2}-\d{2}$')
        before_first_section, _, _ = rest.partition('\n### ')
        # What comes before the first section is the introduction: prose, no list item.
        self.assertNotRegex(before_first_section, r'(?m)^\s*[-*] ', 'a change sits above the first section')
        # An earlier release by its number (an address such as 127.0.0.1 is not one), or a sentence
        # written for a reader who ran one.
        self.assertNotRegex(body, r'(?<![\d.])0\.[1-9](?![\d.])|\b2[56]\.\d+\.\d+\b')
        for phrase in ('before 1.0', 'since this release', 'as before', 'no longer', 'upgraded from'):
            self.assertNotIn(phrase, body.lower())



# AI attribution never reaches a published surface (charter B7): the release body is the dated CHANGELOG
# section, and the public sync commit's message is built from change titles by export-release.py.
ATTRIBUTION = (
    'Co-Authored-By: Example Model <model@example.invalid>',
    'co-authored-by: someone <someone@example.invalid>',
    '\U0001F916 Generated with [Claude Code](https://claude.com/claude-code)',
    'Generated with Claude Code',
    'This entry was generated by an AI assistant.',
)
PLAIN = (
    'fix(release): keep the loopback bind next to the Compose call',
    'The SBOM is generated with syft from the image archive.',
)


class AttributionIsNeverReleased(unittest.TestCase):
    def section(self, line: str) -> str:
        return ('## [Unreleased]\n\nNot shipped.\n\n## [1.10.1] - 2026-11-16\n\n### Fixed\n\n'
                f'- A fixed thing.\n- {line}\n\n## [1.10.0] - 2026-10-01\n\nOld.\n')

    def test_the_release_notes_refuse_an_attribution_line(self) -> None:
        render = __import__('runpy').run_path(str(ROOT / 'scripts/render-release-notes.py'))['release_notes']
        for line in ATTRIBUTION:
            with self.subTest(line=line), self.assertRaisesRegex(ValueError, 'attribution'):
                render(self.section(line), '1.10.1')
        for line in PLAIN:
            with self.subTest(line=line):
                self.assertIn(line, render(self.section(line), '1.10.1')['body'])

    def test_surface_bounds_keep_complete_entries_and_fences_intact(self) -> None:
        render = __import__('runpy').run_path(str(ROOT / 'scripts/render-release-notes.py'))['release_notes']
        entries = '\n'.join(
            f'- Entry {i:04d} covering governed configuration and validation details across multiple deployments.\n'
            + ('  ```sh\n  olivares status --json\n  ```\n' if i % 40 == 0 else '')
            for i in range(1800)
        )
        big = (
            '## [Unreleased]\n\n'
            '## [1.0.0] - 2026-12-01\n\n'
            'Olivares AI Community 1.0 overview.\n\n'
            '### Editions\n\n- Three editions.\n\n'
            f'### Added\n\n{entries}\n'
            '### Scope and limits\n\n- Self-hosted open core limits.\n\n'
            '## [0.9] - 2026-11-08\n\n- Older entry.\n'
        )
        full = render(big, '1.0.0', surface='full')['body']
        self.assertGreater(len(full.encode('utf-8')), 120 * 1024)
        for surface, ceiling in (('github-pr', 60 * 1024), ('github-release', 115 * 1024)):
            with self.subTest(surface=surface):
                bounded = render(big, '1.0.0', surface=surface)['body']
                self.assertLessEqual(len(bounded.encode('utf-8')), ceiling)
                self.assertTrue(bounded.startswith('## [1.0.0] - 2026-12-01\n'))
                self.assertIn('### Editions', bounded)
                self.assertIn('### Added', bounded)
                self.assertIn('### Scope and limits', bounded)
                self.assertEqual(bounded.count('```') % 2, 0)
                self.assertIn('CHANGELOG.md', bounded)


class ReleaseBodyLinks(unittest.TestCase):
    """A GitHub release body resolves a relative link against the release page: it must name the tagged file."""
    SECTION = ('## [Unreleased]\n\n## [1.10.1] - 2026-11-16\n\n'
               'Read [Editions](docs/editions.md) and [install](./INSTALL.md#prerequisite-git).\n\n'
               '### Fixed\n\n- See [the site](https://docs.olivares.ai/), [above](#fixed), '
               '[mail](mailto:security@olivares.ai) and [root](/LICENSE).\n'
               '- A fence keeps its text:\n\n  ```md\n  [Editions](docs/editions.md)\n  ```\n\n'
               '[ref]: SECURITY.md\n\n## [1.10.0] - 2026-10-01\n\nOld.\n')

    def render(self, surface: str) -> str:
        render = __import__('runpy').run_path(str(ROOT / 'scripts/render-release-notes.py'))['release_notes']
        return render(self.SECTION, '1.10.1', surface=surface)['body']

    def test_the_release_body_names_files_at_the_tag(self) -> None:
        body = self.render('github-release')
        blob = 'https://github.com/olivaresai/olivares/blob/1.10.1/'
        self.assertIn(f'[Editions]({blob}docs/editions.md)', body)
        self.assertIn(f'[install]({blob}INSTALL.md#prerequisite-git)', body)
        self.assertIn(f'[ref]: {blob}SECURITY.md', body)
        for kept in ('(https://docs.olivares.ai/)', '(#fixed)', '(mailto:security@olivares.ai)', '(/LICENSE)',
                     '  [Editions](docs/editions.md)\n  ```'):
            self.assertIn(kept, body)

    def test_the_other_surfaces_keep_the_section_text(self) -> None:
        for surface in ('full', 'github-pr'):
            with self.subTest(surface=surface):
                body = self.render(surface)
                self.assertNotIn('/blob/', body)
                self.assertIn('[Editions](docs/editions.md) and [install](./INSTALL.md#prerequisite-git)', body)

    def test_the_1_0_release_body_has_no_relative_link(self) -> None:
        changelog = os.environ.get('OLIVARES_PUBLIC_CHANGELOG', str(ROOT / 'CHANGELOG.md'))
        result = subprocess.run([sys.executable, str(ROOT / 'scripts/render-release-notes.py'), '1.0.0',
                                 '--changelog', changelog, '--surface', 'github-release'],
                                capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertLessEqual(len(result.stdout.encode('utf-8')), 115 * 1024)
        targets = re.findall(r'\]\(([^)\s]+)\)', result.stdout)
        self.assertTrue(targets)
        relative = [t for t in targets if not re.match(r'[A-Za-z][A-Za-z0-9+.-]*:|[#/]', t)]
        self.assertEqual(relative, [])


if __name__ == '__main__':
    unittest.main(verbosity=2)
