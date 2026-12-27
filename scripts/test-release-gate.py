#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""The release runs release facts; CI owns batteries; its own gates block and it waits on no other workflow."""
import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

import yaml

ROOT = Path(__file__).resolve().parents[1]
BATTERIES = ('test-artifact-secrets.py', 'test-native-package-publication.py', 'test-release-environment-tag-policy.sh')


class ReleaseGate(unittest.TestCase):
    def setUp(self):
        self.release = yaml.safe_load((ROOT / '.github/workflows/release.yml').read_text())
        self.ci = yaml.safe_load((ROOT / '.github/workflows/pr-ci.yml').read_text())

    def test_batteries_move_to_ci(self):
        release = '\n'.join(step.get('run', '') for job in self.release['jobs'].values() for step in job.get('steps', []))
        ci = '\n'.join(step.get('run', '') for job in self.ci['jobs'].values() for step in job.get('steps', []))
        self.assertNotIn('task openapi:check', release)
        self.assertIn('task openapi:check', ci)
        self.assertIn('--task lint:public --task lint:public:selftest', ci)
        tasks = yaml.safe_load((ROOT / 'Taskfile.yml').read_text())['tasks']
        common = tasks['lint:public']['cmds'] + tasks['lint:public:selftest']['cmds']
        ci += '\n' + '\n'.join(c for c in common if isinstance(c, str))
        for battery in BATTERIES:
            self.assertNotIn(battery, release)
            self.assertIn(battery, ci)
        self.assertIn('scripts/check-release-environment-tag-policy.sh', release)
        self.assertIn('scripts/ensure-nfpm.sh', release)

    def test_the_tag_waits_on_no_other_workflow_and_checkout_is_full(self):
        # Maintainer decision, 2026-12-08: no race-evidence ledger and no first-hour run are prerequisites of the tag.
        release = '\n'.join(step.get('run', '') for job in self.release['jobs'].values() for step in job.get('steps', []))
        self.assertNotIn('scripts/require-green-run.sh', release)
        self.assertNotIn('scripts/race-evidence.py', release)
        self.assertNotIn('actions', self.release['jobs']['goreleaser']['permissions'])
        # The real gates stay: tag policy, vulnerability gate, preflight, and full history for goreleaser.
        self.assertTrue({'preflight', 'release-environment-policy', 'vulnerability-gate'}
                        <= set(self.release['jobs']['goreleaser']['needs']))
        self.assertIn('bash scripts/govulncheck-gate.sh', release)
        self.assertIn('bash scripts/npm-vuln-gate.sh --release', release)
        self.assertIn('scripts/check-release-environment-tag-policy.sh', release)
        steps = self.release['jobs']['goreleaser']['steps']
        self.assertEqual(steps[0]['with']['fetch-depth'], 0)
        self.assertTrue(any('git rev-parse --is-shallow-repository' in step.get('run', '') for step in steps))

    def test_guard_detects_reintroduced_batteries_waits_and_removed_gates(self):
        path = ROOT / 'scripts/check-release-gate.py'
        self.assertTrue(path.exists(), 'workflow lint must enforce the release-gate rule')
        spec = importlib.util.spec_from_file_location('release_gate', path)
        guard = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(guard)
        ci = [self.ci]
        self.assertEqual(guard.check(self.release, ci), [])
        for command in ('task openapi:check', 'go test ./core/api', 'python3 scripts/test-artifact-secrets.py',
                        'env X=1 task openapi:check', 'timeout 60 go test ./core/api',
                        './scripts/test-release-environment-tag-policy.sh', 'bash -c "task openapi:check"',
                        'bash scripts/require-green-run.sh release-first-hour.yml "$GITHUB_SHA" --tree-equal-ok',
                        'python3 -I scripts/race-evidence.py verify --repository r --candidate c --ledger-revision v',
                        'bash -c "bash scripts/require-green-run.sh race-full.yml $GITHUB_SHA"'):
            with self.subTest(command=command):
                changed = yaml.safe_load(yaml.safe_dump(self.release))
                changed['jobs']['goreleaser']['steps'].append({'run': command})
                self.assertTrue(guard.check(changed, ci))
        for job in ('preflight', 'release-environment-policy', 'vulnerability-gate'):
            with self.subTest(needs=job):
                changed = yaml.safe_load(yaml.safe_dump(self.release))
                changed['jobs']['goreleaser']['needs'].remove(job)
                self.assertTrue(guard.check(changed, ci))
        gate_steps = self.release['jobs']['vulnerability-gate']['steps']
        for command in ('bash scripts/govulncheck-gate.sh', 'bash scripts/npm-vuln-gate.sh --release'):
            index = next(i for i, step in enumerate(gate_steps) if step.get('run', '').strip() == command)
            gate = gate_steps[index]
            for modified in (dict(gate, run=command + ' || true'), dict(gate, run=command.split(' --')[0] + ' --since HEAD^'),
                             dict(gate, **{'continue-on-error': True}), dict(gate, **{'if': False}), None):
                with self.subTest(command=command, vulnerability=modified):
                    changed = yaml.safe_load(yaml.safe_dump(self.release))
                    steps = changed['jobs']['vulnerability-gate']['steps']
                    if modified is None:
                        del steps[index]
                    else:
                        steps[index] = modified
                    self.assertTrue(guard.check(changed, ci))
        changed = yaml.safe_load(yaml.safe_dump(self.release))
        changed['jobs']['release-environment-policy']['steps'] = [
            s for s in changed['jobs']['release-environment-policy']['steps']
            if 'check-release-environment-tag-policy.sh' not in s.get('run', '')]
        self.assertTrue(guard.check(changed, ci))
        for change in ({'run': 'bash scripts/check-release-environment-tag-policy.sh || true'},
                       {'run': 'set +e; bash scripts/check-release-environment-tag-policy.sh'},
                       {'continue-on-error': True}, {'if': False}, {'if': "github.repository == 'someone/fork'"}):
            with self.subTest(tag_policy=change):
                changed = yaml.safe_load(yaml.safe_dump(self.release))
                steps = changed['jobs']['release-environment-policy']['steps']
                index = next(i for i, s in enumerate(steps) if 'check-release-environment-tag-policy.sh' in s.get('run', ''))
                steps[index] = dict(steps[index], **change)
                self.assertTrue(guard.check(changed, ci))
        for label, mutate in (
            ('missing job', lambda d: d['jobs'].pop('first-hour')),
            ('advisory job', lambda d: d['jobs']['first-hour'].__setitem__('continue-on-error', True)),
            ('missing goreleaser need', lambda d: d['jobs']['first-hour']['needs'].remove('goreleaser')),
            ('unpinned image ref', lambda d: next(
                s for s in d['jobs']['first-hour']['steps'] if 'release-first-hour.sh' in s.get('run', '')
            )['env'].__setitem__('FIRST_HOUR_PREBUILT_IMAGE', '')),
            ('advisory step', lambda d: next(
                s for s in d['jobs']['first-hour']['steps'] if 'release-first-hour.sh' in s.get('run', '')
            ).__setitem__('continue-on-error', True)),
        ):
            with self.subTest(first_hour=label):
                changed = yaml.safe_load(yaml.safe_dump(self.release))
                mutate(changed)
                self.assertTrue(guard.check(changed, ci))
        for command in ('# task openapi:check', 'echo "task openapi:check"', 'echo scripts/require-green-run.sh'):
            changed = yaml.safe_load(yaml.safe_dump(self.release))
            changed['jobs']['goreleaser']['steps'].append({'run': command})
            self.assertEqual(guard.check(changed, ci), [])

    def test_metadata_guard_runs_against_real_full_and_shallow_git(self):
        step = next(s for s in self.release['jobs']['goreleaser']['steps']
                    if 'full release history' in s.get('name', ''))
        with tempfile.TemporaryDirectory(dir=os.environ.get('TMPDIR')) as tmp:
            env = dict(os.environ, GIT_CONFIG_GLOBAL='/dev/null', GIT_CONFIG_NOSYSTEM='1')
            subprocess.run(['git', 'init', '-q', tmp], env=env, check=True)
            subprocess.run(['git', '-C', tmp, '-c', 'user.name=Test', '-c', 'user.email=test@example.invalid',
                            'commit', '-qm', 'base', '--allow-empty'], env=env, check=True)
            self.assertEqual(subprocess.run(['bash', '-c', step['run']], cwd=tmp, env=env).returncode, 0)
            head = subprocess.check_output(['git', '-C', tmp, 'rev-parse', 'HEAD'], env=env, text=True)
            (Path(tmp) / '.git/shallow').write_text(head)
            self.assertNotEqual(subprocess.run(['bash', '-c', step['run']], cwd=tmp, env=env).returncode, 0)


if __name__ == '__main__':
    unittest.main()
