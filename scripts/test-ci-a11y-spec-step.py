#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The a11y job of mainline-ci.yml runs web/e2e-visual/a11y.spec.ts.

The spec asserts zero critical axe violations over every route in e2e-visual/routes.ts, with all
/v1 calls mocked, in a real browser. For a long time no workflow, Taskfile target or script ran
it: it passed or failed for nobody. The `a11y` job already installs the web dependencies and the
chromium driver for `at:gate`; the spec is one more step there, under its own step ceiling (a
job-level timeout is reported as `cancelled`, which reads as a flake).

This reads the workflow as text (no PyYAML needed, like the other workflow checks) and holds:
  - a step `id: a11y-spec` exists once in the `a11y` job;
  - it runs `playwright test` with the visual config on e2e-visual/a11y.spec.ts, through
    `pnpm --dir web exec`, so the project's pinned Playwright runs;
  - it comes after the dependency install and the browser install;
  - it carries its own `timeout-minutes`;
  - the spec and the config it names exist, and the config's testDir holds the spec.

  python3 -I scripts/test-ci-a11y-spec-step.py
"""
from pathlib import Path
import re
import sys
import unittest

ROOT = Path(__file__).resolve().parents[1]
WORKFLOW = ROOT / '.github/workflows/mainline-ci.yml'
SPEC = 'e2e-visual/a11y.spec.ts'
CONFIG = 'playwright.visual.config.ts'


def job(text, name):
    """The lines of one job of a workflow, from its key to the next job."""
    lines = text.split('\n')
    start = lines.index(f'  {name}:')
    end = len(lines)
    for i in range(start + 1, len(lines)):
        if re.match(r'^  [A-Za-z0-9_-]+:\s*$', lines[i]):
            end = i
            break
    return lines[start:end]


def steps(job_lines):
    """The steps of a job as lists of lines, each from its `      - ` line."""
    out = []
    for line in job_lines:
        if line.startswith('      - '):
            out.append([line])
        elif out:
            out[-1].append(line)
    return out


def step_with_id(job_lines, step_id):
    found = [
        (i, s) for i, s in enumerate(steps(job_lines))
        if f'        id: {step_id}' in s
    ]
    return found


def run_of(step):
    """The command text of a step's `run:`, block or one line."""
    for i, line in enumerate(step):
        m = re.match(r'^        run:\s*(.*)$', line)
        if not m:
            continue
        if m.group(1) not in ('|', '>', '|-', '>-'):
            return m.group(1)
        body = []
        for later in step[i + 1:]:
            if later.strip() and not later.startswith('          '):
                break
            body.append(later.strip())
        return '\n'.join(body)
    return ''


class A11ySpecStep(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.text = WORKFLOW.read_text(encoding='utf-8')
        cls.job = job(cls.text, 'a11y')

    def test_one_step_runs_the_spec_with_the_visual_config(self):
        found = step_with_id(self.job, 'a11y-spec')
        self.assertEqual(len(found), 1, 'one step with id a11y-spec in the a11y job')
        run = run_of(found[0][1])
        self.assertIn('pnpm --dir web exec playwright test', run)
        self.assertIn(f'-c {CONFIG}', run)
        self.assertIn(SPEC, run)

    def test_it_runs_after_the_installs_and_has_its_own_ceiling(self):
        deps = step_with_id(self.job, 'a11y-deps')
        browser = step_with_id(self.job, 'a11y-browser')
        spec = step_with_id(self.job, 'a11y-spec')
        self.assertTrue(deps and browser and spec)
        self.assertLess(deps[0][0], spec[0][0])
        self.assertLess(browser[0][0], spec[0][0])
        ceiling = [
            line for line in spec[0][1]
            if re.match(r'^        timeout-minutes:\s*\d+\s*$', line)
        ]
        self.assertEqual(len(ceiling), 1, 'a step ceiling of its own')

    def test_the_spec_and_the_config_exist_and_belong_together(self):
        self.assertTrue((ROOT / 'web' / SPEC).is_file())
        config = (ROOT / 'web' / CONFIG).read_text(encoding='utf-8')
        self.assertRegex(config, r"testDir:\s*'\./e2e-visual'")
        self.assertTrue(SPEC.startswith('e2e-visual/'))

    def test_a_job_without_the_step_is_refused(self):
        """The control: the reader finds nothing when the step is gone."""
        mutated = '\n'.join(
            line for line in self.job if 'id: a11y-spec' not in line
        ).split('\n')
        self.assertEqual(step_with_id(mutated, 'a11y-spec'), [])
        self.assertEqual(len(step_with_id(self.job, 'a11y-gate')), 1)


if __name__ == '__main__':
    sys.exit(unittest.main(verbosity=2))
