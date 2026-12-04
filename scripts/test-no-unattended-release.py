#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# the Business distribution; the twin test is the Business distribution's scripts/test-no-unattended-release.py.
"""No workflow tags, releases, pushes elsewhere or publishes unless a person dispatched it.

The same rule and test as the licensed build's repository holds, for this repository.

On 2026-11-16 a green enterprise-ci push to release/paired-* started community-followup.yml by itself
(workflow_run), and that run created and pushed a release tag and dispatched release.yml with no person
authorizing it. The rule this test holds, for every workflow of `.github/workflows` and of its twin
`deployment-overlay/.github/workflows`:

* a job that ACTS (creates or pushes a tag, pushes with git, creates, edits, uploads or deletes a release,
  dispatches a workflow, pushes an image or a chart, signs for publication, deploys, or runs one of the
  release or publication scripts named in ACTS) sits in a workflow whose only trigger is workflow_dispatch:
  no push (branch or tag), schedule, workflow_run, pull_request, release or repository_dispatch can reach it;
* that workflow declares a required string input `confirm`;
* it has a job `authorize` that fails unless the run is a workflow_dispatch and `inputs.confirm` equals the
  phrase it computes (EXPECT), and every acting job needs `authorize`, directly or through jobs that need it,
  with no `always()`, `failure()` or `!cancelled()` on that path (those would run past a refused authorize).

The self-tests at the end prove each rule turns red on a workflow that breaks it.
"""
import re
import subprocess
import sys
import unittest
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parent.parent
DIRS = (ROOT / '.github/workflows',)

ACTS = re.compile(
    r'\bgit\s+(?:-C\s+\S+\s+)?push\b'
    r'|\bgit\s+(?:-C\s+\S+\s+)?tag\s+(?:-[asfm]\b|(?!-d\b|-l\b|--list\b|--contains\b|--points-at\b)[^\s-])'
    r'|\bgh\s+release\s+(?:create|upload|edit|delete)\b'
    r'|\bgh\s+workflow\s+run\b'
    r'|\bgh\s+api\b[^\n]*(?:/dispatches|/releases|/git/refs|/git/tags)'
    r'|\bdocker\s+push\b|\bdocker\s+buildx\s+build\b[^\n]*--push\b'
    r'|\b(?:helm|oras)\s+push\b|\bcrane\s+(?:push|copy|tag)\b'
    r'|\bcosign\s+sign\b'
    r'|\bwrangler\s+(?:deploy|publish|pages\s+deploy|r2\s+object\s+put)\b'
    r'|\b(?:aws\s+s3\s+(?:cp|sync|mv)|rclone\s+(?:copy|sync|move))\b'
    r'|scripts/tag-enterprise-release\.sh|scripts/paired-release\.py\s+(?:follow|record)\b'
    r'|scripts/publish[\w.-]*\.(?:sh|py)\b|\bpublish-target\.sh\b'
    r'|softprops/action-gh-release|ncipollo/release-action',
    re.I)


def runs_past_a_refusal(cond):
    """True when a job condition lets the job run although a job it needs failed or was skipped: always(),
    a positive failure(), or !cancelled() not also requiring !failure()."""
    c = cond.replace(' ', '')
    # The authorize success settles it only as a conjunct: OR-ed with anything, the other side alone can run the job.
    if "needs.authorize.result=='success'" in c and '||' not in c:
        return False
    if 'always()' in c or re.search(r'(?<!!)failure\(\)', c):
        return True
    return 'cancelled()' in c and '!failure()' not in c


def triggers(doc):
    on = doc.get(True, doc.get('on'))
    if isinstance(on, str):
        return {on: None}
    if isinstance(on, list):
        return {t: None for t in on}
    return dict(on or {})


def needs_of(job):
    n = job.get('needs') or []
    return [n] if isinstance(n, str) else list(n)


def acting_steps(job):
    found = []
    for step in job.get('steps') or []:
        for key in ('run', 'uses'):
            text = step.get(key) or ''
            for line in str(text).splitlines():
                if key == 'run' and line.lstrip().startswith('#'):
                    continue
                m = ACTS.search(line)
                if m:
                    found.append(f"{step.get('name') or step.get('uses') or '(unnamed)'}: {m.group(0)}")
    return found


def problems(doc, name):
    """Every way this workflow breaks the rule; empty when it holds or when nothing in it acts."""
    jobs = doc.get('jobs') or {}
    acting = {j: acting_steps(v) for j, v in jobs.items()}
    acting = {j: a for j, a in acting.items() if a}
    if not acting:
        return []
    out = []
    trig = triggers(doc)
    other = sorted(t for t in trig if t != 'workflow_dispatch')
    if other:
        out.append(f'{name}: acting jobs {sorted(acting)} are reachable from {other}; only workflow_dispatch may start them')
    if 'workflow_dispatch' not in trig:
        out.append(f'{name}: acting jobs {sorted(acting)} have no workflow_dispatch trigger')
    inputs = ((trig.get('workflow_dispatch') or {}) or {}).get('inputs') or {}
    confirm = inputs.get('confirm') or {}
    if not confirm or confirm.get('type', 'string') != 'string' or \
            not (confirm.get('required') is True or confirm.get('default', None) == ''):
        out.append(f'{name}: workflow_dispatch has no string input `confirm` (required, or empty by default for a run '
                   'whose EXPECT is empty because it publishes nothing)')
    auth = jobs.get('authorize')
    if not auth:
        out.append(f'{name}: no `authorize` job')
    else:
        text = '\n'.join(str(s.get('run') or '') for s in auth.get('steps') or [])
        env = {k: str(v) for s in auth.get('steps') or [] for k, v in (s.get('env') or {}).items()}
        if env.get('CONFIRM', '').replace(' ', '') != '${{inputs.confirm}}' or 'EXPECT' not in env \
                or env.get('EVENT', '').replace(' ', '') != '${{github.event_name}}':
            out.append(f'{name}: `authorize` does not read EVENT, CONFIRM=inputs.confirm and EXPECT')
        if '"$EVENT" = workflow_dispatch' not in text or '"$CONFIRM" = "$EXPECT"' not in text:
            out.append(f'{name}: `authorize` does not refuse a run that is not a confirmed workflow_dispatch')
        if auth.get('if') or auth.get('continue-on-error'):
            out.append(f'{name}: `authorize` has a condition or continue-on-error, so it can be skipped or ignored')
        inherited = ((doc.get('defaults') or {}).get('run') or {}).get('working-directory')
        own = ((auth.get('defaults') or {}).get('run') or {}).get('working-directory')
        if inherited and own is None and \
                any(s.get('run') and s.get('working-directory') is None for s in auth.get('steps') or []):
            out.append(f'{name}: `authorize` checks out nothing but inherits the working directory {inherited!r} from '
                       "the workflow's defaults, so its shell cannot start and every dispatch fails before the check")
    for j in sorted(acting):
        seen, stack, reached = set(), [j], False
        while stack:
            cur = stack.pop()
            if cur in seen:
                continue
            seen.add(cur)
            if cur == 'authorize':
                reached = True
                continue
            cond = str((jobs.get(cur) or {}).get('if') or '')
            if "needs.authorize.result" in cond.replace(' ', '') and 'authorize' not in needs_of(jobs.get(cur) or {}):
                out.append(f'{name}: job `{cur}` reads needs.authorize.result but does not need `authorize`')
            if runs_past_a_refusal(cond):
                out.append(f'{name}: job `{cur}` on the path of acting job `{j}` runs past a refused authorize ({cond!r})')
            stack.extend(needs_of(jobs.get(cur) or {}))
        if not reached:
            out.append(f'{name}: acting job `{j}` ({acting[j][0]}) does not need `authorize`')
    return out


# Two workflows act and keep a non-dispatch trigger, each for a stated reason that the test re-checks so the
# exception cannot widen without this file changing:
# * release.yml is the PUBLIC repository's release (olivaresai/olivares): there a release tag is the publication
#   act, and only Root creates it. In this repository every acting job of it runs only when
#   `github.repository == 'olivaresai/olivares'` or the variable OLIVARES_RELEASE_PROFILE is `preprod`. That
#   variable is unset in the Community source and must stay unset; the tag ruleset «release-tags» refuses tag creation here.
# * regenerate.yml pushes the regenerated files to the head branch of a pull request of THIS repository, when the
#   label `regen` is added: no tag, no release, no other repository.
PUBLIC_ONLY = "github.repository == 'olivaresai/olivares'"
# export-closure: absent-by-design .github/workflows/regenerate.yml — a name in the exception set, and read below only where the tree carries it; the export withholds it
# export-closure: absent-by-design .github/workflows/release-candidate.yml — read below only where the tree carries it; the export withholds it
EXCEPTIONS = {'.github/workflows/release.yml', '.github/workflows/regenerate.yml'}



def public_export():
    """True only in a stamped Community export (scripts/hub-leg.sh --classify), never in a development tree."""
    result = subprocess.run(['bash', str(ROOT / 'scripts/hub-leg.sh'), '--classify', '--root', str(ROOT)],
                            capture_output=True, text=True, check=False)
    return result.returncode == 0 and result.stdout.strip() == 'public'


def exception_holds(doc, rel):
    jobs = doc.get('jobs') or {}
    acting = {j for j, v in jobs.items() if acting_steps(v)}
    bad = []
    if rel.endswith('regenerate.yml'):
        for j in sorted(acting):
            for line in '\n'.join(str(st.get('run') or '') for st in jobs[j].get('steps') or []).splitlines():
                if ACTS.search(line) and not line.strip().startswith('git push origin "HEAD:refs/heads/$HEAD_REF"'):
                    bad.append(f'{rel}: job `{j}` acts beyond pushing the pull request branch: {line.strip()}')
        return bad
    for j in sorted(acting):
        seen, stack, guarded = set(), [j], False
        while stack:
            cur = stack.pop()
            if cur in seen:
                continue
            seen.add(cur)
            if PUBLIC_ONLY in str((jobs.get(cur) or {}).get('if') or ''):
                guarded = True
                break
            stack.extend(needs_of(jobs.get(cur) or {}))
        if not guarded:
            bad.append(f'{rel}: acting job `{j}` can run in this repository: neither it nor a job it needs requires {PUBLIC_ONLY}')
    return bad


def workflow_files():
    files = []
    for d in DIRS:
        if d.is_dir():
            files += sorted(p for p in d.iterdir() if p.suffix in ('.yml', '.yaml'))
    return files


class TheTree(unittest.TestCase):
    def test_no_workflow_acts_without_a_person(self):
        files = workflow_files()
        self.assertTrue(files, 'no workflow found: this test reads nothing')
        found = []
        for p in files:
            rel = str(p.relative_to(ROOT))
            doc = yaml.safe_load(p.read_text())
            found += exception_holds(doc, rel) if rel in EXCEPTIONS else problems(doc, rel)
        self.assertEqual(found, [], '\n'.join(found))

    def test_the_known_acting_workflows_are_seen(self):
        # A pattern that stops matching would turn the rule green by seeing nothing. These act today.
        for rel in ('.github/workflows/release-candidate.yml', '.github/workflows/publish-packages.yml',
                    '.github/workflows/docs-site-deploy.yml', '.github/workflows/release.yml',
                    '.github/workflows/regenerate.yml'):
            if not (ROOT / rel).exists() and public_export():
                continue  # the Community export withholds the development repository's release workflows
            doc = yaml.safe_load((ROOT / rel).read_text())
            self.assertTrue(any(acting_steps(j) for j in doc['jobs'].values()), f'{rel}: no acting step seen')

    def test_a_release_candidate_starts_only_from_a_dispatch(self):
        if not (ROOT / '.github/workflows/release-candidate.yml').exists() and public_export():
            self.skipTest('the Community export withholds the development repository\'s release workflows')
        doc = yaml.safe_load((ROOT / '.github/workflows/release-candidate.yml').read_text())
        self.assertEqual(sorted(triggers(doc)), ['workflow_dispatch'])

    def test_the_public_release_exception_is_checked(self):
        doc = yaml.safe_load((ROOT / '.github/workflows/release.yml').read_text())
        self.assertEqual(exception_holds(doc, '.github/workflows/release.yml'), [])
        doc['jobs']['goreleaser']['if'] = "github.event_name == 'push'"
        self.assertTrue(exception_holds(doc, '.github/workflows/release.yml'))


GOOD = """
on:
  workflow_dispatch:
    inputs:
      confirm: {required: true, type: string}
jobs:
  authorize:
    runs-on: x
    steps:
      - env: {EVENT: '${{ github.event_name }}', CONFIRM: '${{ inputs.confirm }}', EXPECT: "${{ format('release {0}', github.ref_name) }}"}
        run: |
          [ "$EVENT" = workflow_dispatch ] || exit 1
          [ "$CONFIRM" = "$EXPECT" ] || exit 1
  build:
    needs: authorize
    runs-on: x
    steps: [{run: make}]
  publish:
    needs: build
    runs-on: x
    steps: [{run: gh release create "$TAG"}]
"""


class TheRuleTurnsRed(unittest.TestCase):
    def check(self, text):
        return problems(yaml.safe_load(text), 'fixture')

    def test_a_compliant_workflow_passes(self):
        self.assertEqual(self.check(GOOD), [])

    # the Business distribution run 44027962325: an authorize job that checks out nothing but inherits the workflow's
    # default working directory cannot start its shell, so every dispatch fails before the check.
    def test_authorize_in_a_missing_default_directory_is_refused(self):
        self.assertTrue(self.check('defaults:\n  run:\n    working-directory: .build/tree\n' + GOOD))

    def test_authorize_with_its_own_working_directory_passes(self):
        text = 'defaults:\n  run:\n    working-directory: .build/tree\n' + GOOD.replace(
            '  authorize:\n    runs-on: x\n', '  authorize:\n    runs-on: x\n    defaults: {run: {working-directory: /}}\n', 1)
        self.assertEqual(self.check(text), [])

    def test_a_push_trigger_is_refused(self):
        self.assertTrue(self.check(GOOD.replace('on:\n', 'on:\n  push:\n    tags: ["[0-9]*"]\n', 1)))

    def test_a_schedule_is_refused(self):
        self.assertTrue(self.check(GOOD.replace('on:\n', "on:\n  schedule: [{cron: '0 1 * * *'}]\n", 1)))

    def test_a_workflow_run_listener_is_refused(self):
        self.assertTrue(self.check(GOOD.replace(
            'on:\n', 'on:\n  workflow_run: {workflows: [ci], types: [completed]}\n', 1)))

    def test_an_acting_job_that_skips_authorize_is_refused(self):
        self.assertTrue(self.check(GOOD.replace('  publish:\n    needs: build\n', '  publish:\n', 1)))

    def test_not_failure_and_not_cancelled_on_the_path_is_allowed(self):
        self.assertEqual(self.check(GOOD.replace('  build:\n    needs: authorize\n',
                                                 '  build:\n    needs: authorize\n    if: ${{ !failure() && !cancelled() }}\n', 1)), [])

    def test_not_cancelled_alone_on_the_path_is_refused(self):
        self.assertTrue(self.check(GOOD.replace('  build:\n    needs: authorize\n',
                                                '  build:\n    needs: authorize\n    if: ${{ !cancelled() }}\n', 1)))

    def test_always_with_authorize_success_is_allowed(self):
        fixed = GOOD.replace('  build:\n    needs: authorize\n',
                             "  build:\n    needs: authorize\n    if: ${{ always() && needs.authorize.result == 'success' }}\n", 1)
        self.assertEqual(self.check(fixed), [])

    def test_always_or_authorize_success_is_refused(self):
        # Either side lets the job run: `always() || …` runs it past a refused authorize (dev's review).
        for cond in ("always() || needs.authorize.result == 'success'",
                     "needs.authorize.result == 'success' || always()",
                     "needs.authorize.result == 'success' || failure()"):
            with self.subTest(cond=cond):
                self.assertTrue(self.check(GOOD.replace('  build:\n    needs: authorize\n',
                                                        f"  build:\n    needs: authorize\n    if: ${{{{ {cond} }}}}\n", 1)))

    def test_always_on_the_path_is_refused(self):
        self.assertTrue(self.check(GOOD.replace('  build:\n    needs: authorize\n',
                                                '  build:\n    needs: authorize\n    if: always()\n', 1)))

    def test_no_confirm_input_is_refused(self):
        self.assertTrue(self.check(GOOD.replace('      confirm: {required: true, type: string}\n',
                                                '      other: {required: false, type: string}\n', 1)))

    def test_an_authorize_that_checks_nothing_is_refused(self):
        self.assertTrue(self.check(GOOD.replace('[ "$CONFIRM" = "$EXPECT" ] || exit 1', 'true', 1)))

    def test_each_kind_of_act_is_seen(self):
        for act in ('git push origin refs/tags/1.0.0', 'git -C . tag -a 1.0.0 HEAD -m x', 'gh release upload 1.0.0 f',
                    'gh workflow run release.yml', 'gh api -X POST repos/o/r/dispatches', 'docker push img',
                    'cosign sign img', 'bash scripts/tag-enterprise-release.sh --tag 1.0.0',
                    'python3 scripts/paired-release.py follow', 'bash scripts/publish-business-release.sh'):
            self.assertTrue(acting_steps({'steps': [{'run': act}]}), act)
        for quiet in ('git tag -l', 'git tag --points-at HEAD', 'gh release view 1.0.0', 'git fetch origin', 'git log'):
            self.assertFalse(acting_steps({'steps': [{'run': quiet}]}), quiet)


if __name__ == '__main__':
    sys.exit(0 if unittest.main(exit=False, verbosity=1).result.wasSuccessful() else 1)
