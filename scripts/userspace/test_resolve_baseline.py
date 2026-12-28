#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Development protects the current release; release cuts cannot qualify themselves."""
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch
from types import SimpleNamespace
from urllib.error import HTTPError

from resolve_baseline import API, get, older_tags, resolve


class BaselineSelection(unittest.TestCase):
    def test_development_uses_current_published_release_from_git_tags(self) -> None:
        releases = {tag: {'tag_name': tag, 'published_at': 'date', 'draft': False, 'prerelease': False}
                    for tag in ('1.10.0', '1.10.1', '1.10.2')}
        for local_tags in ('1.10.0\n1.10.1\n1.10.2\n', '1.10.0\n'):
            with self.subTest(local_tags=local_tags), \
                    patch('resolve_baseline.subprocess.run', return_value=SimpleNamespace(
                        returncode=0, stdout=local_tags)), \
                    patch('resolve_baseline.get', side_effect=lambda path: releases[path.rsplit('/', 1)[1]]):
                self.assertEqual(resolve('1.10.1')['tag_name'], '1.10.1')

    def test_development_uses_current_published_release_from_api_fallback(self) -> None:
        releases = [{'tag_name': tag, 'published_at': 'date', 'draft': False, 'prerelease': False}
                    for tag in ('1.10.2', '1.10.1', '1.10.0')]
        with patch('resolve_baseline.subprocess.run', return_value=SimpleNamespace(returncode=1)), \
                patch('resolve_baseline.get', return_value=releases):
            self.assertEqual(resolve('1.10.1')['tag_name'], '1.10.1')

    def test_current_release_must_be_published_on_both_paths(self) -> None:
        previous = {'tag_name': '1.10.0', 'published_at': 'date', 'draft': False, 'prerelease': False}
        current = dict(previous, tag_name='1.10.1')
        for invalid in ({'draft': True}, {'prerelease': True}, {'published_at': None}):
            releases = {'1.10.0': previous, '1.10.1': dict(current, **invalid)}
            for use_tags in (True, False):
                with self.subTest(invalid=invalid, use_tags=use_tags), \
                        patch('resolve_baseline.subprocess.run', return_value=SimpleNamespace(
                            returncode=0 if use_tags else 1, stdout='1.10.0\n1.10.1\n')), \
                        patch('resolve_baseline.get', side_effect=lambda path: (
                            releases[path.rsplit('/', 1)[1]] if '/tags/' in path else
                            list(releases.values()))):
                    self.assertEqual(resolve('1.10.1')['tag_name'], '1.10.0')

    def test_publication_check_errors_do_not_select_an_older_release(self) -> None:
        previous = {'tag_name': '1.10.0', 'published_at': 'date', 'draft': False, 'prerelease': False}

        def publication(path: str) -> dict | list[dict]:
            if path.endswith('/1.10.1'):
                raise HTTPError('url', 403, 'forbidden', {}, None)
            return previous if '/tags/' in path else [previous]

        with patch('resolve_baseline.subprocess.run', return_value=SimpleNamespace(
                returncode=0, stdout='1.10.0\n1.10.1\n')), \
                patch('resolve_baseline.get', side_effect=publication):
            with self.assertRaises(HTTPError):
                resolve('1.10.1')

    def test_release_tag_never_compares_with_itself(self):
        self.assertEqual(older_tags(['1.10.0', '1.10.1', '1.10.2'], '1.10.2'),
                         ['1.10.1', '1.10.0'])

    def test_newer_and_prerelease_tags_are_excluded(self):
        self.assertEqual(older_tags(['1.10.3', '1.10.2-rc1', '1.9.0'], '1.10.2'),
                         ['1.9.0'])

    def test_versions_sort_numerically(self):
        self.assertEqual(older_tags(['1.9.9', '1.10.0', '1.10.1'], '1.10.2'),
                         ['1.10.1', '1.10.0', '1.9.9'])

    def test_first_release_cut_reads_no_tags_or_publications(self) -> None:
        with patch('resolve_baseline.subprocess.run', return_value=SimpleNamespace(
                returncode=0, stdout='fixture-marker\n')) as git, patch('resolve_baseline.get') as api:
            self.assertIsNone(resolve('1.0.0', release_cut=True))
            git.assert_not_called()
            api.assert_not_called()
        self.assertEqual(older_tags(['invalid.extra.component', 'fixture-marker', '1.0', '1.0.0'], '1.1.0'), ['1.0.0'])

    def test_first_stable_development_protects_first_only_once_published(self) -> None:
        first = {'tag_name': '1.0.0', 'published_at': 'date', 'draft': False, 'prerelease': False}
        absent = HTTPError('url', 404, 'not published', {}, None)
        for response, expected in ((absent, None), (first, '1.0.0')):
            with self.subTest(expected=expected), \
                    patch('resolve_baseline.subprocess.run', return_value=SimpleNamespace(
                        returncode=0, stdout='fixture-marker\n')) as git, \
                    patch('resolve_baseline.get', side_effect=[response]) as api:
                result = resolve('1.0.0')
                self.assertEqual(result and result['tag_name'], expected)
                git.assert_not_called()
                api.assert_called_once_with('releases/tags/1.0.0')

    def test_first_release_lookup_does_not_enumerate_tags_or_release_history(self) -> None:
        first = {'tag_name': '1.0.0', 'published_at': 'date', 'draft': False, 'prerelease': False}
        with patch('resolve_baseline.subprocess.run', side_effect=AssertionError('no tag enumeration')), \
                patch('resolve_baseline.get', return_value=first) as api:
            self.assertEqual(resolve('1.0.0')['tag_name'], '1.0.0')
            api.assert_called_once_with('releases/tags/1.0.0')

    def test_later_candidate_refuses_missing_predecessor_at_cut_and_in_development(self) -> None:
        def unpublished(path: str) -> list:
            if '/tags/' in path:
                raise HTTPError('url', 404, 'not published', {}, None)
            return []
        for release_cut in (True, False):
            with self.subTest(release_cut=release_cut), \
                    patch('resolve_baseline.subprocess.run', return_value=SimpleNamespace(
                        returncode=0, stdout='1.0.0\n1.1.0\n')), \
                    patch('resolve_baseline.get', side_effect=unpublished):
                with self.assertRaisesRegex(ValueError, '^no prior release$'):
                    resolve('1.1.0', release_cut=release_cut)

    def test_first_release_has_no_baseline(self):
        self.assertEqual(older_tags(['1.10.0'], '1.10.0'), [])

    def test_unpublished_tag_does_not_replace_the_published_baseline(self):
        published = {'tag_name': '1.10.0', 'published_at': 'date', 'draft': False, 'prerelease': False}
        with patch('resolve_baseline.subprocess.run', return_value=SimpleNamespace(returncode=0, stdout='1.10.0\n1.10.1\n1.10.2\n')), \
                patch('resolve_baseline.get', side_effect=[HTTPError('url', 404, 'not published', {}, None), published]) as api:
            result = resolve('1.10.2', release_cut=True)
        self.assertEqual(result['tag_name'], '1.10.0')
        self.assertEqual([call.args[0] for call in api.call_args_list], ['releases/tags/1.10.1', 'releases/tags/1.10.0'])

    def test_api_fallback_excludes_candidate_and_newer_releases(self):
        releases = [{'tag_name': tag, 'published_at': 'date', 'draft': False, 'prerelease': False}
                    for tag in ('1.10.3', '1.10.2', '1.10.1')]
        with patch('resolve_baseline.subprocess.run', return_value=SimpleNamespace(returncode=1)), \
                patch('resolve_baseline.get', return_value=releases):
            result = resolve('1.10.2', release_cut=True)
        self.assertEqual(result['tag_name'], '1.10.1')
        self.assertEqual(result['selection'], 'public release API fallback')


class CompatibilityBaseline(unittest.TestCase):
    PG16 = {
        'pg_dump': '() { echo "pg_dump (PostgreSQL) 16.4"; }',
        'pg_restore': '() { echo "pg_restore (PostgreSQL) 16.4"; }',
        'psql': '() { echo "psql (PostgreSQL) 16.4"; }',
    }

    def test_first_stable_release_captures_initial_contracts(self) -> None:
        self.run_first_release(self.PG16, fetches_client=False)

    def test_pg_dump_18_takes_the_pinned_16_client(self) -> None:
        # Ubuntu 26.04 runners ship PostgreSQL 18 client tools; only major 16 may back up and restore.
        self.run_first_release(
            {**self.PG16, 'pg_dump': '() { echo "pg_dump (PostgreSQL) 18.1 (Ubuntu 18.1-1ubuntu1)"; }'},
            fetches_client=True,
        )

    def test_pg_dump_17_takes_the_pinned_16_client(self) -> None:
        # GitHub-hosted Ubuntu runners may ship pg_dump 17, whose dumps carry SET transaction_timeout = 0:
        # PostgreSQL 16 refuses it, so only a major-16 client may back up and restore.
        self.run_first_release(
            {**self.PG16, 'pg_dump': '() { echo "pg_dump (PostgreSQL) 17.2 (Ubuntu 17.2-1.pgdg24.04+1)"; }'},
            fetches_client=True,
        )

    def test_pg_dump_15_takes_the_pinned_16_client(self) -> None:
        self.run_first_release(
            {**self.PG16, 'pg_dump': '() { echo "pg_dump (PostgreSQL) 15.8"; }'},
            fetches_client=True,
        )

    def test_missing_pg_dump_takes_the_pinned_16_client(self) -> None:
        self.run_first_release({**self.PG16, 'pg_dump': '() { return 127; }'}, fetches_client=True)

    def test_pinned_16_client_keeps_its_debs_in_the_runner_tool_cache_in_actions(self) -> None:
        # In Actions (RUNNER_TOOL_CACHE set) the verified debs stay in the runner's persistent cache between jobs;
        # elsewhere no cache is passed, as every other case here measures.
        self.run_first_release({**self.PG16, 'pg_dump': '() { return 127; }'}, fetches_client=True,
                               tool_cache='/opt/runner-tool-cache')

    def test_missing_or_mismatched_psql_or_pg_restore_takes_the_pinned_16_client(self) -> None:
        for tool, stub in (
            ('psql', '() { return 127; }'),
            ('psql', '() { echo "psql (PostgreSQL) 18.1"; }'),
            ('pg_restore', '() { return 127; }'),
            ('pg_restore', '() { echo "pg_restore (PostgreSQL) 18.1"; }'),
        ):
            with self.subTest(tool=tool, stub=stub):
                self.run_first_release({**self.PG16, tool: stub}, fetches_client=True)

    def run_first_release(self, pg_tools: dict[str, str], fetches_client: bool,
                          tool_cache: str | None = None) -> None:
        source = Path(__file__).resolve().parent
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            scripts = root / 'scripts/userspace'
            scripts.mkdir(parents=True)
            shutil.copy(source / 'resolve_baseline.py', scripts)
            # compat.sh's real selection and first-release block, stopping before asset downloads;
            # the tools that block runs are stubs that record they ran.
            prefix = (source / 'compat.sh').read_text().split('assets=', 1)[0]
            (scripts / 'compat.sh').write_text(prefix)
            (scripts / 'test_stub.py').write_text('import unittest\n\n\nclass Stub(unittest.TestCase):\n'
                                                   '    def test_runs(self):\n        pass\n')
            (scripts / 'capture.py').write_text("import sys\nopen(sys.argv[sys.argv.index('--output') + 1], 'w')"
                                                ".write('{}')\n")
            (scripts / 'upgrade.py').write_text(
                "import json, pathlib, sys\n"
                "out = pathlib.Path(sys.argv[sys.argv.index('--output') + 1])\n"
                "out.mkdir(parents=True, exist_ok=True)\n"
                "(out / 'argv.json').write_text(json.dumps(sys.argv[1:]))\n"
                "import os\n"
                "(out / 'pg-bindir').write_text(os.environ.get('USERSPACE_PG_BINDIR', ''))\n"
            )
            (root / 'scripts/check-migrations.sh').write_text('exit 0\n')
            # The pinned PG 16 client fetcher, recording that it ran; its bindir links each tool to
            # an executable outside the temporary directory, which may be noexec.
            pinned = root / 'pinned-16'
            pinned.mkdir()
            true_bin = shutil.which('true') or '/bin/true'
            for tool in ('pg_dump', 'pg_restore', 'psql'):
                (pinned / tool).symlink_to(true_bin)
            (scripts / 'ensure-pg16-client.sh').write_text(
                f'printf "%s\\n" "$@" > {root}/fetched\n'
                f'printf "%s\\n" {pinned}\n')
            (root / 'RELEASE-VERSION').write_text('1.0.0\n')
            out = root / 'out'
            out.mkdir()
            # 1.0.0 is not published: the tag lookup answers 404 and the release list is empty.
            (root / 'sitecustomize.py').write_text('''
import io, json, urllib.error, urllib.request
def urlopen(request, timeout):
    if '/releases?' in request.full_url:
        return io.BytesIO(b'[]')
    raise urllib.error.HTTPError(request.full_url, 404, 'not published', {}, None)
urllib.request.urlopen = urlopen
''')
            for args in (['init', '-q'], ['-c', 'user.name=Test', '-c', 'user.email=test@example.invalid',
                                          '-c', 'commit.gpgsign=false', 'commit', '--allow-empty', '-qm', 'tree']):
                subprocess.run(['git', *args], cwd=root, check=True, capture_output=True, timeout=10)
            result = subprocess.run(['bash', str(scripts / 'compat.sh'), '/bin/true'],
                                    cwd=root, capture_output=True, text=True, timeout=60,
                                    env={**{k: v for k, v in os.environ.items() if k != 'RUNNER_TOOL_CACHE'},
                                         **({'RUNNER_TOOL_CACHE': tool_cache} if tool_cache else {}),
                                         'USERSPACE_OUT': str(out), 'PYTHONPATH': str(root),
                                         'GITHUB_REF': 'refs/heads/main',
                                         # `go vet` and PostgreSQL client probes are stubbed as exported bash
                                         # functions, so the test runs where the temporary directory is noexec too.
                                         'BASH_FUNC_go%%': '() { return 0; }',
                                         'BASH_FUNC_pg_dump%%': pg_tools['pg_dump'],
                                         'BASH_FUNC_pg_restore%%': pg_tools['pg_restore'],
                                         'BASH_FUNC_psql%%': pg_tools['psql']})
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual((root / 'fetched').exists(), fetches_client)
            if fetches_client:
                cache_args = ['--cache-dir', f'{tool_cache}/olivares/pinned'] if tool_cache else []
                self.assertEqual((root / 'fetched').read_text().splitlines(),
                                 ['--dest', f'{out}/pg-client', *cache_args])
            self.assertEqual((out / 'postgres/pg-bindir').read_text(), str(pinned) if fetches_client else '')
            self.assertIn('no prior release', result.stderr.splitlines())
            self.assertIsNone(json.loads((out / 'baseline.json').read_text()))
            self.assertIsNone(json.loads((out / 'findings.json').read_text())['baseline'])
            self.assertTrue((out / 'candidate.json').exists())
            self.assertIn('Initial stable contracts captured', result.stdout)
            self.assertNotIn('published baseline', result.stdout)
            for engine in ('sqlite', 'postgres'):
                argv = json.loads((out / engine / 'argv.json').read_text())
                self.assertIn('--first-release', argv)
                self.assertIn(engine, argv)
                self.assertNotIn('--published', argv)

    def test_checkout_distinguishes_release_cut_from_development(self) -> None:
        source = Path(__file__).resolve().parent
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            scripts = root / 'scripts/userspace'
            scripts.mkdir(parents=True)
            shutil.copy(source / 'resolve_baseline.py', scripts)
            # Execute compat.sh's actual selection block, stopping before asset downloads.
            prefix = (source / 'compat.sh').read_text().split('assets=', 1)[0]
            (scripts / 'compat.sh').write_text(prefix)
            (root / 'RELEASE-VERSION').write_text('1.10.1\n')
            out = root / 'out'
            out.mkdir()
            # Only the public API transport is replaced; Git and both selectors are real.
            (root / 'sitecustomize.py').write_text('''
import io, json, urllib.request
def urlopen(request, timeout):
    def release(tag):
        return dict(tag_name=tag, published_at='date', draft=False, prerelease=False)
    if '/releases?' in request.full_url:
        data = [release('1.10.1'), release('1.10.0')]
    else:
        tag = request.full_url.rsplit('/', 1)[1]
        assert tag in ('1.10.0', '1.10.1')
        data = release(tag)
    return io.BytesIO(json.dumps(data).encode())
urllib.request.urlopen = urlopen
''')
            def git(*args: str) -> None:
                subprocess.run(['git', *args], cwd=root, check=True, capture_output=True, timeout=10)
            git('init', '-q')
            git('add', 'RELEASE-VERSION')
            git('-c', 'user.name=Test', '-c', 'user.email=test@example.invalid',
                '-c', 'commit.gpgsign=false', 'commit', '-qm', 'published')
            git('tag', '1.10.0')
            git('-c', 'user.name=Test', '-c', 'user.email=test@example.invalid',
                '-c', 'commit.gpgsign=false', 'commit', '--allow-empty', '-qm', 'current release')
            git('tag', '1.10.1')
            for state, expected, ref in [('cut', '1.10.0', 'refs/heads/main'),
                                         ('development', '1.10.1', 'refs/heads/main'),
                                         ('partial-tags', '1.10.1', 'refs/heads/main'),
                                         ('no-tags', '1.10.1', 'refs/heads/main'),
                                         ('tag-ref', '1.10.0', 'refs/tags/1.10.1')]:
                if state == 'development':
                    git('-c', 'user.name=Test', '-c', 'user.email=test@example.invalid',
                        '-c', 'commit.gpgsign=false', 'commit', '--allow-empty', '-qm', 'development')
                if state == 'partial-tags':
                    git('tag', '-d', '1.10.1')
                if state == 'no-tags':
                    git('tag', '-d', '1.10.0')
                result = subprocess.run(['bash', str(scripts / 'compat.sh'), '/bin/true'],
                                        cwd=root, capture_output=True, text=True, timeout=10,
                                        env=dict(os.environ, USERSPACE_OUT=str(out),
                                                 PYTHONPATH=str(root), GITHUB_REF=ref))
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(json.loads((out / 'baseline.json').read_text())['tag_name'], expected)
                self.assertIn('published baseline: ' + expected, result.stdout)


class BaselineAPIAuth(unittest.TestCase):
    def _capture_request(self, env: dict[str, str], path: str = 'releases/tags/1.0.3'):
        captured = {}

        def fake_urlopen(request, timeout):
            captured['request'] = request
            captured['timeout'] = timeout
            return io.BytesIO(json.dumps({'tag_name': '1.0.3'}).encode())

        with patch.dict(os.environ, env, clear=True), \
                patch('resolve_baseline.urllib.request.urlopen', side_effect=fake_urlopen):
            data = get(path)
        return data, captured['request'], captured['timeout']

    def test_get_omits_authorization_without_tokens(self) -> None:
        data, request, timeout = self._capture_request({})
        self.assertEqual(data, {'tag_name': '1.0.3'})
        self.assertEqual(request.full_url, API + 'releases/tags/1.0.3')
        self.assertEqual(timeout, 30)
        self.assertEqual(request.get_header('Accept'), 'application/vnd.github+json')
        self.assertEqual(request.get_header('X-github-api-version'), '2022-11-28')
        self.assertIsNone(request.get_header('Authorization'))

    def test_get_uses_github_token_and_strips_whitespace(self) -> None:
        _, request, _ = self._capture_request({'GITHUB_TOKEN': '  ghs_example_token \n'})
        self.assertEqual(request.get_header('Authorization'), 'Bearer ghs_example_token')

    def test_get_falls_back_to_gh_token_when_github_token_absent_or_empty(self) -> None:
        for env in ({'GH_TOKEN': 'gho_fallback'}, {'GITHUB_TOKEN': '', 'GH_TOKEN': '  gho_fallback  '}):
            with self.subTest(env=env):
                _, request, _ = self._capture_request(env)
                self.assertEqual(request.get_header('Authorization'), 'Bearer gho_fallback')

    def test_get_prefers_github_token_over_gh_token(self) -> None:
        _, request, _ = self._capture_request({
            'GITHUB_TOKEN': 'ghs_primary',
            'GH_TOKEN': 'gho_secondary',
        })
        self.assertEqual(request.get_header('Authorization'), 'Bearer ghs_primary')

    def test_get_omits_authorization_for_whitespace_only_token(self) -> None:
        for env in ({'GITHUB_TOKEN': '   \t\n'}, {'GH_TOKEN': '  '}):
            with self.subTest(env=env):
                _, request, _ = self._capture_request(env)
                self.assertIsNone(request.get_header('Authorization'))

    def test_pr_ci_passes_github_token_to_userspace_compat_step(self) -> None:
        workflow = (Path(__file__).resolve().parents[2] / '.github/workflows/pr-ci.yml').read_text()
        job = workflow.split('  userspace-compat:\n', 1)[1].split('\n  pr-static:\n', 1)[0]
        step = job.split('      - name: preserve published contracts and upgrade both stores\n', 1)[1]
        body = step.split('\n      - name:', 1)[0]
        self.assertIn('GITHUB_TOKEN: ${{ github.token }}', body)
        self.assertNotIn('secrets.', body)

    def test_compat_scopes_token_to_baseline_resolution_and_strips_it_from_servers(self) -> None:
        source = Path(__file__).resolve().parent
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            scripts = root / 'scripts/userspace'
            scripts.mkdir(parents=True)
            shutil.copy(source / 'resolve_baseline.py', scripts)
            prefix = (source / 'compat.sh').read_text().split('assets=', 1)[0]
            (scripts / 'compat.sh').write_text(prefix)
            (scripts / 'test_stub.py').write_text(
                'import unittest\n\n\nclass Stub(unittest.TestCase):\n'
                '    def test_runs(self):\n        pass\n'
            )
            (scripts / 'capture.py').write_text(
                "import json, os, pathlib, sys\n"
                "target = pathlib.Path(sys.argv[sys.argv.index('--output') + 1])\n"
                "target.write_text('{}')\n"
                "(target.parent / 'capture-env.json').write_text(json.dumps({\n"
                "    'GITHUB_TOKEN': os.environ.get('GITHUB_TOKEN'),\n"
                "    'GH_TOKEN': os.environ.get('GH_TOKEN'),\n"
                "    'baseline_github_token': os.environ.get('baseline_github_token'),\n"
                "}))\n"
            )
            (scripts / 'upgrade.py').write_text(
                "import json, os, pathlib, sys\n"
                "out = pathlib.Path(sys.argv[sys.argv.index('--output') + 1])\n"
                "out.mkdir(parents=True, exist_ok=True)\n"
                "(out / 'upgrade-env.json').write_text(json.dumps({\n"
                "    'GITHUB_TOKEN': os.environ.get('GITHUB_TOKEN'),\n"
                "    'GH_TOKEN': os.environ.get('GH_TOKEN'),\n"
                "    'baseline_github_token': os.environ.get('baseline_github_token'),\n"
                "}))\n"
            )
            (root / 'scripts/check-migrations.sh').write_text('exit 0\n')
            (root / 'RELEASE-VERSION').write_text('1.0.0\n')
            out = root / 'out'
            out.mkdir()
            (root / 'sitecustomize.py').write_text(
                f'''
import io, json, pathlib, urllib.error, urllib.request
def urlopen(request, timeout):
    pathlib.Path({str(out / "api-auth.txt")!r}).write_text(request.get_header('Authorization') or '')
    raise urllib.error.HTTPError(request.full_url, 404, 'not published', {{}}, None)
urllib.request.urlopen = urlopen
'''
            )
            for args in (
                ['init', '-q'],
                ['-c', 'user.name=Test', '-c', 'user.email=test@example.invalid',
                 '-c', 'commit.gpgsign=false', 'commit', '--allow-empty', '-qm', 'tree'],
            ):
                subprocess.run(['git', *args], cwd=root, check=True, capture_output=True, timeout=10)
            result = subprocess.run(
                ['bash', str(scripts / 'compat.sh'), '/bin/true'],
                cwd=root, capture_output=True, text=True, timeout=60,
                env={
                    **os.environ,
                    'GITHUB_TOKEN': 'ghs_scoped_for_baseline_only',
                    'GH_TOKEN': 'gho_secondary_must_not_leak',
                    'USERSPACE_OUT': str(out),
                    'PYTHONPATH': str(root),
                    'GITHUB_REF': 'refs/heads/main',
                    'BASH_FUNC_go%%': '() { return 0; }',
                    'BASH_FUNC_pg_dump%%': '() { echo "pg_dump (PostgreSQL) 16.4"; }',
                    'BASH_FUNC_pg_restore%%': '() { echo "pg_restore (PostgreSQL) 16.4"; }',
                    'BASH_FUNC_psql%%': '() { echo "psql (PostgreSQL) 16.4"; }',
                },
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual((out / 'api-auth.txt').read_text(), 'Bearer ghs_scoped_for_baseline_only')
            want_clean = {'GITHUB_TOKEN': None, 'GH_TOKEN': None, 'baseline_github_token': None}
            self.assertEqual(json.loads((out / 'capture-env.json').read_text()), want_clean)
            for engine in ('sqlite', 'postgres'):
                self.assertEqual(json.loads((out / engine / 'upgrade-env.json').read_text()), want_clean)
