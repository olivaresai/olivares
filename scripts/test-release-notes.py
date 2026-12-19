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
                if surface == 'github-pr':
                    self.assertIn('### Editions', bounded)
                    self.assertIn('### Added', bounded)
                    self.assertIn('### Scope and limits', bounded)
                else:
                    self.assertIn('### Release at a Glance', bounded)
                    self.assertIn('<summary><strong>Editions (1 change)</strong></summary>', bounded)
                    self.assertRegex(
                        bounded,
                        r'<summary><strong>Added \(\d+ of 1800 changes shown; full list in CHANGELOG\.md\)</strong></summary>',
                    )
                    self.assertIn('<summary><strong>Scope and limits (1 change)</strong></summary>', bounded)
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


class GitHubReleasePresentation(unittest.TestCase):
    """GitHub Release bodies stay scannable, collapsible, accessible, and within 115 KiB."""

    def render_notes(self, source: str, tag: str, surface: str = 'github-release') -> dict[str, str]:
        render = __import__('runpy').run_path(str(ROOT / 'scripts/render-release-notes.py'))['release_notes']
        return render(source, tag, surface=surface)

    def assert_valid_summaries(self, body: str) -> list[str]:
        summaries = re.findall(r'<summary>(.*?)</summary>', body, flags=re.S)
        self.assertEqual(body.count('<details>'), body.count('</details>'))
        self.assertEqual(len(summaries), body.count('<details>'))
        for summary in summaries:
            self.assertNotIn('<a ', summary.lower())
            self.assertNotIn('](', summary)
            self.assertNotIn('\u2014', summary)
        return summaries

    def test_compact_patch_release_renders_table_visible_section_and_collapsible_footer(self) -> None:
        source = (
            '## [Unreleased]\n\n'
            '## [1.0.3] - 2026-12-15\n\n'
            'Synchronized patch release across all editions.\n\n'
            '### Fixed\n\n'
            '- **Policy fix:** resolves AVC denial.\n'
            '- **Git probe:** keeps temporary files inside the session.\n'
            '- **Console toast:** expands stacked notification target sizes.\n'
        )
        body = self.render_notes(source, '1.0.3', surface='github-release')['body']
        self.assertTrue(body.startswith('## [1.0.3] - 2026-12-15\n'))
        self.assertIn(
            '**Release date:** 2026-12-15 | **Full changelog:** '
            '[CHANGELOG.md](https://github.com/olivaresai/olivares/blob/1.0.3/CHANGELOG.md)',
            body,
        )
        self.assertIn('### Release at a Glance\n\n| Section | Changes |\n| --- | --- |\n| Fixed | 3 |', body)
        self.assertIn('### Fixed\n\n- **Policy fix:**', body)
        self.assertNotIn('\u2014', body)
        summaries = self.assert_valid_summaries(body)
        self.assertEqual(summaries, ['<strong>Verification and Support</strong>'])
        self.assertIn('<details>\n<summary><strong>Verification and Support</strong></summary>\n\n- ', body)

    def test_substantial_release_within_ceiling_preserves_all_entries_in_details(self) -> None:
        fixed_entries = '\n'.join(f'- **Fix {i}:** detailed fix description {i}.' for i in range(1, 8))
        source = (
            '## [Unreleased]\n\n'
            '## [1.1.0] - 2026-12-20\n\n'
            '### Added\n\n'
            '- **New capability:** adds a single feature.\n\n'
            f'### Fixed\n\n{fixed_entries}\n'
        )
        body = self.render_notes(source, '1.1.0', surface='github-release')['body']
        self.assertIn('| Added | 1 |', body)
        self.assertIn('| Fixed | 7 |', body)
        self.assertIn('| **Total** | **8** |', body)
        self.assertNotIn('exceeds GitHub', body)
        self.assertNotIn('\u2014', body)
        summaries = self.assert_valid_summaries(body)
        self.assertEqual(summaries, [
            '<strong>Added (1 change)</strong>',
            '<strong>Fixed (7 changes)</strong>',
            '<strong>Verification and Support</strong>',
        ])
        for i in range(1, 8):
            self.assertIn(f'- **Fix {i}:**', body)
        self.assertIn('<summary><strong>Fixed (7 changes)</strong></summary>\n\n- **Fix 1:**', body)

    def test_large_multi_section_release_wraps_sections_and_enforces_ceiling(self) -> None:
        added = '\n'.join(f'- **Feature {i}:** adds governed capability {i} with full policy controls.' for i in range(9))
        changed = '\n'.join(f'- **Change {i}:** updates workflow contract {i} across supported installs.' for i in range(16))
        fixed = '\n'.join(
            f'- **Fix {i:03d}:** resolves deployment edge case {i:03d} ' + ('and validates runtime state ' * 25) + '.'
            for i in range(200)
        )
        security = '\n'.join(f'- **Hardening {i}:** tightens boundary check {i} for confined sessions.' for i in range(24))
        source = (
            '## [Unreleased]\n\n'
            '## [1.0.2] - 2026-12-14\n\n'
            'Overview note for operators.\n\n'
            f'### Added\n\n{added}\n\n'
            f'### Changed\n\n{changed}\n\n'
            f'### Fixed\n\n{fixed}\n\n'
            f'### Security\n\n{security}\n'
        )
        body = self.render_notes(source, '1.0.2', surface='github-release')['body']
        self.assertLessEqual(len(body.encode('utf-8')), 115 * 1024)
        self.assertNotIn('\u2014', body)
        summaries = self.assert_valid_summaries(body)
        self.assertEqual(len(summaries), 5)
        self.assertEqual(summaries[0], '<strong>Added (9 changes)</strong>')
        self.assertEqual(summaries[1], '<strong>Changed (16 changes)</strong>')
        match = re.fullmatch(
            r'<strong>Fixed \((\d+) of 200 changes shown; full list in CHANGELOG\.md\)</strong>',
            summaries[2],
        )
        self.assertIsNotNone(match, summaries[2])
        shown_fixed = int(match[1])
        self.assertGreater(shown_fixed, 0)
        self.assertLess(shown_fixed, 200)
        self.assertEqual(summaries[3], '<strong>Security (24 changes)</strong>')
        self.assertEqual(summaries[4], '<strong>Verification and Support</strong>')
        self.assertIn(f'| Fixed | {shown_fixed} of 200 shown |', body)
        self.assertIn(f'| **Total** | **{9 + 16 + shown_fixed + 24} of 249 shown** |', body)
        self.assertIn('https://github.com/olivaresai/olivares/blob/1.0.2/CHANGELOG.md', body)

    def test_full_and_github_pr_surfaces_remain_backward_compatible(self) -> None:
        section = (
            '## [1.0.3] - 2026-12-15\n\n'
            'Synchronized patch release.\n\n'
            '### Fixed\n\n'
            '- **Item:** see [INSTALL.md](INSTALL.md).\n'
        )
        source = '## [Unreleased]\n\n' + section
        for surface in ('full', 'github-pr'):
            with self.subTest(surface=surface):
                body = self.render_notes(source, '1.0.3', surface=surface)['body']
                self.assertEqual(body, section)
                self.assertNotIn('<details>', body)
                self.assertNotIn('Release at a Glance', body)

    def test_real_changelog_1_0_3_and_1_0_2_github_release_smoke(self) -> None:
        changelog = (ROOT / 'CHANGELOG.md').read_text(encoding='utf-8')
        body_103 = self.render_notes(changelog, '1.0.3', surface='github-release')['body']
        self.assertTrue(body_103.startswith('## [1.0.3] - 2026-12-15\n'))
        self.assertLessEqual(len(body_103.encode('utf-8')), 115 * 1024)
        self.assertIn('| Fixed | 3 |', body_103)
        self.assertIn('### Fixed\n\n- ', body_103)
        self.assertNotIn('\u2014', body_103)
        self.assertEqual(self.assert_valid_summaries(body_103), ['<strong>Verification and Support</strong>'])

        body_102 = self.render_notes(changelog, '1.0.2', surface='github-release')['body']
        self.assertTrue(body_102.startswith('## [1.0.2] - 2026-12-14\n'))
        self.assertLessEqual(len(body_102.encode('utf-8')), 115 * 1024)
        self.assertEqual(body_102.count('```') % 2, 0)
        summaries_102 = self.assert_valid_summaries(body_102)
        self.assertEqual(len(summaries_102), 5)
        self.assertEqual(summaries_102[0], '<strong>Added (9 changes)</strong>')
        self.assertEqual(summaries_102[1], '<strong>Changed (16 changes)</strong>')
        self.assertRegex(
            summaries_102[2],
            r'^<strong>Fixed \(\d+ of 160 changes shown; full list in CHANGELOG\.md\)</strong>$',
        )
        self.assertEqual(summaries_102[3], '<strong>Security (24 changes)</strong>')
        self.assertEqual(summaries_102[4], '<strong>Verification and Support</strong>')
        for line in body_102.splitlines():
            if line.startswith(('## ', '**Release date:**', '### ', '| ', '> Note:', '<summary>', '*Showing ')):
                self.assertNotIn('\u2014', line)

    def test_web_release_notes_renderer_accepts_github_release_markdown(self) -> None:
        renderer_ts = os.environ.get('OLIVARES_WEB_RELEASE_NOTES_TS')
        if not renderer_ts or not Path(renderer_ts).is_file():
            self.skipTest('OLIVARES_WEB_RELEASE_NOTES_TS not set to an existing release-notes.ts file')
        changelog = (ROOT / 'CHANGELOG.md').read_text(encoding='utf-8')
        script = (
            "import fs from 'node:fs';\n"
            "import { pathToFileURL } from 'node:url';\n"
            "const { renderReleaseNotes } = await import(pathToFileURL(process.argv[1]).href);\n"
            "const md = fs.readFileSync(0, 'utf8');\n"
            "const tag = process.argv[2];\n"
            "const html = renderReleaseNotes(md, { repo: 'https://github.com/olivaresai/olivares', tag });\n"
            "const summaries = [...html.matchAll(/<summary>([\\s\\S]*?)<\\/summary>/gi)].map(m => m[1]);\n"
            "console.log(JSON.stringify({\n"
            "  detailsOpen: (html.match(/<details>/g) || []).length,\n"
            "  detailsClose: (html.match(/<\\/details>/g) || []).length,\n"
            "  summaries,\n"
            "  tableCount: (html.match(/<table>/g) || []).length,\n"
            "  ulCount: (html.match(/<ul>/g) || []).length,\n"
            "  linksInSummary: summaries.some(s => /<a\\b/i.test(s)),\n"
            "}));\n"
        )
        for tag, expected_details, min_ul in (('1.0.3', 1, 2), ('1.0.2', 5, 5)):
            with self.subTest(tag=tag):
                md = self.render_notes(changelog, tag, surface='github-release')['body']
                result = subprocess.run(
                    ['node', '--experimental-strip-types', '-e', script, renderer_ts, tag],
                    input=md, capture_output=True, text=True, check=False,
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                report = json.loads(result.stdout)
                self.assertEqual(report['detailsOpen'], expected_details)
                self.assertEqual(report['detailsClose'], expected_details)
                self.assertEqual(len(report['summaries']), expected_details)
                self.assertEqual(report['tableCount'], 1)
                self.assertGreaterEqual(report['ulCount'], min_ul)
                self.assertFalse(report['linksInSummary'])


class ServerFallbackReleaseNotes(unittest.TestCase):
    """Server appliance-image.yml fallback release notes match the collapsible executive standard."""

    WORKFLOW = ROOT / 'appliance/server-repo/.github/workflows/appliance-image.yml'

    def _extract_release_step(self) -> str:
        if not self.WORKFLOW.is_file():
            self.skipTest('appliance/server-repo/.github/workflows/appliance-image.yml not present in checkout')
        source = self.WORKFLOW.read_text(encoding='utf-8')
        match = re.search(
            r'      - name: create olivaresai/olivares-server release \(create-only; refuses already-published release\)\n'
            r'(?:        (?!run:).*\n)*'
            r'        run: \|\n'
            r'((?:(?:          .*)?\n)+)',
            source,
        )
        self.assertIsNotNone(match, 'Server release creation step not found in appliance-image.yml')
        return '\n'.join(line[10:] if line.startswith('          ') else '' for line in match[1].splitlines())

    def _run_release_step(
        self,
        mode: str,
        release_tag: str = '1.0.3',
        community_release: str = '1.0.3',
    ) -> tuple[subprocess.CompletedProcess[str], list[str], str]:
        command = self._extract_release_step()
        with tempfile.TemporaryDirectory(dir=os.environ.get('TMPDIR')) as tmp:
            tmp_path = Path(tmp)
            pub = tmp_path / 'pub'
            pub.mkdir()
            for fname in (
                'SHA256SUMS-server',
                'SHA256SUMS-server.sig',
                'SHA256SUMS-server.pem',
                f'olivares-appliance-base_{release_tag}_linux_amd64.rpm',
                f'olivares-appliance-selinux_{release_tag}_linux_noarch.rpm',
            ):
                (pub / fname).write_text('stub\n', encoding='utf-8')

            log_file = tmp_path / 'gh-calls.log'
            notes_capture = tmp_path / 'captured-notes.md'
            bin_dir = tmp_path / 'bin'
            bin_dir.mkdir()
            gh_stub = bin_dir / 'gh'
            gh_stub.write_text(
                '#!/usr/bin/env python3\n'
                'import json, os, pathlib, sys\n'
                'args = sys.argv[1:]\n'
                'with open(os.environ["GH_LOG"], "a", encoding="utf-8") as fh:\n'
                '    fh.write(json.dumps(args) + "\\n")\n'
                'mode = os.environ["GH_MODE"]\n'
                'if args[:2] == ["release", "view"]:\n'
                '    if mode == "fresh":\n'
                '        sys.exit(1)\n'
                '    print(json.dumps({"isDraft": mode == "draft", "tagName": args[2]}))\n'
                '    sys.exit(0)\n'
                'if args[:2] == ["release", "create"]:\n'
                '    if "--notes-file" in args:\n'
                '        nf = args[args.index("--notes-file") + 1]\n'
                '        pathlib.Path(os.environ["GH_NOTES"]).write_text(\n'
                '            pathlib.Path(nf).read_text(encoding="utf-8"), encoding="utf-8"\n'
                '        )\n'
                '    sys.exit(0)\n'
                'sys.exit(0)\n',
                encoding='utf-8',
            )
            gh_stub.chmod(0o755)
            env = dict(
                os.environ,
                PATH=str(bin_dir) + os.pathsep + os.environ['PATH'],
                RUNNER_TEMP=tmp,
                PUBLICATION_DIR=str(pub),
                RELEASE_TAG=release_tag,
                COMMUNITY_RELEASE=community_release,
                GH_TOKEN='stub-token',
                GH_MODE=mode,
                GH_LOG=str(log_file),
                GH_NOTES=str(notes_capture),
            )
            result = subprocess.run(
                ['bash', '-e', '-o', 'pipefail', '-c', command],
                capture_output=True,
                text=True,
                env=env,
            )
            calls = (
                [line for line in log_file.read_text(encoding='utf-8').splitlines() if line]
                if log_file.is_file()
                else []
            )
            notes = notes_capture.read_text(encoding='utf-8') if notes_capture.is_file() else ''
            return result, calls, notes

    def test_fresh_fallback_release_notes_executive_layout_and_contracts(self) -> None:
        tag = '1.0.3'
        result, calls, body = self._run_release_step('fresh', release_tag=tag, community_release=tag)
        self.assertEqual(result.returncode, 0, result.stderr)
        parsed_calls = [json.loads(c) for c in calls]
        create_call = next((c for c in parsed_calls if c[:2] == ['release', 'create']), None)
        self.assertIsNotNone(create_call, parsed_calls)
        self.assertIn('--verify-tag', create_call)
        self.assertIn('--notes-file', create_call)
        self.assertEqual(create_call[create_call.index('--title') + 1], f'Olivares AI Server {tag}')

        # Header, metadata line, and Release at a Glance table.
        self.assertTrue(body.startswith(f'# Olivares AI Server {tag}\n'))
        self.assertNotIn('${RELEASE_TAG}', body)
        self.assertNotIn('${COMMUNITY_RELEASE}', body)
        for label in ('Community release', 'Downloads', 'Installation guide', 'Documentation', 'Security policy'):
            self.assertIn(label, body)
        self.assertIn('## Release at a Glance\n\n| Field | Value |\n| --- | --- |', body)
        for row in ('| Edition |', '| Version |', '| Community Core |', '| Checksums & Signatures |'):
            self.assertIn(row, body)

        # Collapsible Verification and Support section and preserved workflow contracts.
        self.assertEqual(body.count('<details>'), 1)
        self.assertEqual(body.count('</details>'), 1)
        summaries = re.findall(r'<summary>(.*?)</summary>', body, flags=re.S)
        self.assertEqual(summaries, ['<strong>Verification and Support</strong>'])
        self.assertNotIn('<a ', summaries[0].lower())
        self.assertNotIn('](', summaries[0])
        self.assertNotIn('\u2014', body)
        self.assertEqual(body.count('```') % 2, 0)

        identity = f'https://github.com/olivaresai/olivares-server/.github/workflows/appliance-image.yml@refs/tags/{tag}'
        self.assertIn(identity, body)
        self.assertIn('SHA256SUMS-server', body)
        self.assertIn('cosign verify-blob', body)
        self.assertIn('sha256sum --check', body)
        self.assertIn(f'https://downloads.olivares.ai/server/{tag}/', body)
        self.assertIn('https://docs.olivares.ai/', body)
        self.assertIn(f'https://github.com/olivaresai/olivares-server/blob/{tag}/SECURITY.md', body)

        # Zero internal references or forbidden literals in the rendered body.
        with tempfile.TemporaryDirectory(dir=os.environ.get('TMPDIR')) as tmp:
            rendered = Path(tmp) / 'server-release-notes.md'
            rendered.write_text(body, encoding='utf-8')
            for checker in (
                ROOT / 'scripts/release/check-no-internal-references.py',
                ROOT / 'scripts/release/check-forbidden-literals.py',
            ):
                if checker.is_file():
                    with self.subTest(checker=checker.name):
                        chk = subprocess.run(
                            [sys.executable, str(checker), str(rendered)],
                            capture_output=True,
                            text=True,
                        )
                        self.assertEqual(chk.returncode, 0, chk.stdout + chk.stderr)

    def test_curated_draft_is_never_overwritten_and_published_release_is_refused(self) -> None:
        draft_res, draft_calls, draft_notes = self._run_release_step('draft')
        self.assertEqual(draft_res.returncode, 0, draft_res.stderr)
        parsed = [json.loads(c) for c in draft_calls]
        self.assertFalse(any(c[:2] == ['release', 'create'] for c in parsed), parsed)
        self.assertTrue(any(c[:2] == ['release', 'upload'] for c in parsed), parsed)
        self.assertTrue(any(c[:2] == ['release', 'edit'] and '--draft=false' in c for c in parsed), parsed)
        self.assertEqual(draft_notes, '')

        pub_res, pub_calls, _ = self._run_release_step('published')
        self.assertNotEqual(pub_res.returncode, 0)
        self.assertIn('refusing to overwrite already-published Server release', pub_res.stderr)
        parsed_pub = [json.loads(c) for c in pub_calls]
        self.assertEqual(len(parsed_pub), 1)
        self.assertEqual(parsed_pub[0][:2], ['release', 'view'])

    def test_web_release_notes_renderer_accepts_server_fallback_markdown(self) -> None:
        renderer_ts = os.environ.get('OLIVARES_WEB_RELEASE_NOTES_TS')
        if not renderer_ts or not Path(renderer_ts).is_file():
            self.skipTest('OLIVARES_WEB_RELEASE_NOTES_TS not set to an existing release-notes.ts file')
        tag = '1.0.3'
        result, _, md = self._run_release_step('fresh', release_tag=tag, community_release=tag)
        self.assertEqual(result.returncode, 0, result.stderr)
        script = (
            "import fs from 'node:fs';\n"
            "import { pathToFileURL } from 'node:url';\n"
            "const { renderReleaseNotes } = await import(pathToFileURL(process.argv[1]).href);\n"
            "const md = fs.readFileSync(0, 'utf8');\n"
            "const tag = process.argv[2];\n"
            "const html = renderReleaseNotes(md, { repo: 'https://github.com/olivaresai/olivares-server', tag });\n"
            "const summaries = [...html.matchAll(/<summary>([\\s\\S]*?)<\\/summary>/gi)].map(m => m[1]);\n"
            "console.log(JSON.stringify({\n"
            "  detailsOpen: (html.match(/<details>/g) || []).length,\n"
            "  detailsClose: (html.match(/<\\/details>/g) || []).length,\n"
            "  summaries,\n"
            "  tableCount: (html.match(/<table>/g) || []).length,\n"
            "  ulCount: (html.match(/<ul>/g) || []).length,\n"
            "  linksInSummary: summaries.some(s => /<a\\b/i.test(s)),\n"
            "  hasIdentity: html.includes(`https://github.com/olivaresai/olivares-server/.github/workflows/appliance-image.yml@refs/tags/${tag}`),\n"
            "  hasSums: html.includes('SHA256SUMS-server'),\n"
            "}));\n"
        )
        res = subprocess.run(
            ['node', '--experimental-strip-types', '-e', script, renderer_ts, tag],
            input=md,
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(res.returncode, 0, res.stderr)
        report = json.loads(res.stdout)
        self.assertEqual(report['detailsOpen'], 1)
        self.assertEqual(report['detailsClose'], 1)
        self.assertEqual(report['summaries'], ['<strong>Verification and Support</strong>'])
        self.assertEqual(report['tableCount'], 1)
        self.assertGreaterEqual(report['ulCount'], 1)
        self.assertFalse(report['linksInSummary'])
        self.assertTrue(report['hasIdentity'])
        self.assertTrue(report['hasSums'])


if __name__ == '__main__':
    unittest.main(verbosity=2)
