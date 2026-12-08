#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""While the repository variable RELEASE_TRAIN is not 'true', the present release route behaves as before the train.

If the train is not proven by a green rehearsal when a release is ready, that release ships by the present route, so
nothing the train added may change it while the switch is off. What the train added beside the route, and why each
part is inert, read from the files themselves:

* release-train.yml: its job `train` runs only when RELEASE_TRAIN is 'true' (a conjunct of its condition, with no
  top-level `||` around it), and every other job needs it, directly or through jobs that do, with no status
  function (always(), failure(), cancelled(), success()) that could run a job past a skipped need.
* installer-matrix.yml: a workflow_call input `draft_release`, which only the train passes. On every other event it
  is null, and every expression that reads it has one of the shapes rewritten below, each equal to the present
  expression for null (GitHub's loose equality coerces null and '' to 0, so `inputs.draft_release != ''` is false;
  `null && x` is null; `x || null` is x when x is set, and an unset value renders as ''). Its second input, `macos`
  (a private repository's train asks for the macOS leg), is null there too, and each expression that reads it is
  rewritten the same way (`!null` is true). After the rewrites no expression reads either input, and the two new
  environment values are empty and guarded in the shell.
* release.yml is not callable and reads neither the switch nor the draft input. Its «latest» surfaces (the latest*
  image tags on both registries and the Homebrew tap) move only in phase 2, after the publication, and only for the
  latest published release whose draft the train installed on every supported system (the rule of
  the present route): with the switch off, phase 2 publishes the release and mirrors its versioned image, and
  those surfaces refuse. Phase 1 refuses, first, a tag whose release is published, and phase 2 publishes only above
  the latest published release: published assets are never replaced, and nothing moves down.
* publish-packages.yml answers yes to the present environment shape (one required reviewer, main only) first; the
  train's shape is read only when that answer is no. Its authorize reads the same published-release predicate as
  preflight, and preflight still admits main. Its publish job refuses, as its first step after the checkout, a
  release that is not the latest published one: the channels never move down, by the train or by a person, and a
  re-run of that job alone (which does not run preflight again) checks it too.
* the installer matrix's release URL is install.sh's own default, github.com.

The self-tests at the end turn each rule red on a workflow that breaks it.
"""
import copy
import re
import unittest
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parent.parent
WORKFLOWS = ROOT / '.github/workflows'
SWITCH = "vars.RELEASE_TRAIN == 'true'"
STATUS_FUNCTION = re.compile(r'\b(?:always|failure|cancelled|success)\s*\(')
DRAFT_ONLY = "inputs.draft_release != ''"
# Each rewrite is an identity when inputs.draft_release is null (see the module docstring).
REWRITES = (
    (re.compile(r"\$\{\{ inputs\.draft_release && format\('[\w{}/.-]+', (?:inputs\.draft_release|runner\.temp)\) \|\| '' \}\}"), ''),
    (re.compile(r"\$\{\{ inputs\.draft_release && github\.repository != 'olivaresai/olivares' && github\.repository \|\| '' \}\}"), ''),
    # D2: only a private repository's draft is key-signed; with draft_release null the flag is empty.
    (re.compile(r"\$\{\{ inputs\.draft_release && github\.repository != 'olivaresai/olivares' && github\.event\.repository\.private && 'true' \|\| '' \}\}"), ''),
    (re.compile(r"inputs\.draft_release && format\('refs/tags/\{0\}', inputs\.draft_release\) \|\| "), ''),
    (re.compile(r" \|\| inputs\.draft_release \}\}"), ' }}'),
    (re.compile(r"\(github\.event_name == 'workflow_dispatch' \|\| inputs\.draft_release != ''\)"), "github.event_name == 'workflow_dispatch'"),
    # inputs.macos: `!null` is true and `x || null` is x, so each is the present expression when it is null.
    (re.compile(r" && !inputs\.macos\b"), ''),
    (re.compile(r"inputs\.macos && vars\.CI_RUNNER_MACOS \|\| "), ''),
    (re.compile(r"\(!github\.event\.repository\.private \|\| inputs\.macos\)"), '!github.event.repository.private'),
)
EMPTY_WHEN_OFF = ('MATRIX_RELEASE_ASSETS', 'MATRIX_RELEASE_REPOSITORY', 'MATRIX_RELEASE_KEY_SIGNED')
AUTHORIZE_PREDICATE = '.tag_name == $tag and .draft == false and (.published_at | type == "string")'
LATEST_GUARD = 'python3 -I scripts/release-train.py latest --repository "$GITHUB_REPOSITORY" --version "$RELEASE_TAG"'
PUBLISH_VERSION = '${{ needs.preflight.outputs.version }}'
RELEASE_TAG_OUT = '${{ needs.preflight.outputs.release_tag }}'
RELEASE_REPO_OUT = '${{ needs.preflight.outputs.release_github_repo }}'
SURFACE_GUARDS = ('python3 -I scripts/release-train.py latest --repository "$RELEASE_REPO" --version "$RELEASE_TAG"',
                  'python3 -I scripts/release-train.py qualified --repository "$RELEASE_REPO" --version "$RELEASE_TAG"')
UNPUBLISHED_GUARD = 'python3 -I scripts/release-train.py unpublished --repository "$RELEASE_REPO" --version "$RELEASE_TAG"'
NEWER_GUARD = 'python3 -I scripts/release-train.py newer --repository "$GITHUB_REPOSITORY" --version "$RELEASE_TAG"'
# What moves a «latest» surface: an alias to latest*, a copy to a mirror, a push to the Homebrew tap.
SURFACE_WRITES = ('scripts/alias-image-digest.sh', 'scripts/cosign-verified.sh copy', '/contents/Casks/')
SURFACE_JOBS = ('promote-latest', 'mirror-dockerhub', 'mirror-preprod', 'publish-homebrew')
PUBLISHED = {"github.event_name == 'workflow_dispatch'", '!cancelled()', "needs.preflight.result == 'success'",
             "needs.publish-ota-manifest.result == 'success'"}


def load(name):
    return yaml.safe_load((WORKFLOWS / name).read_text())


def triggers(doc):
    on = doc.get(True, doc.get('on'))
    return set(on) if isinstance(on, dict) else {on} if isinstance(on, str) else set(on or ())


def conjuncts(cond):
    """The top-level `&&` terms of a condition, or None when a top-level `||` lets one side alone decide."""
    cond = cond.strip()
    if cond.startswith('${{') and cond.endswith('}}'):
        cond = cond[3:-2].strip()
    terms, depth, start, i = [], 0, 0, 0
    while i < len(cond):
        ch = cond[i]
        if ch in "'":
            i = cond.index("'", i + 1)
        elif ch == '(':
            depth += 1
        elif ch == ')':
            depth -= 1
        elif depth == 0 and cond.startswith('||', i):
            return None
        elif depth == 0 and cond.startswith('&&', i):
            terms.append(cond[start:i].strip())
            start = i + 2
            i += 1
        i += 1
    terms.append(cond[start:].strip())
    return terms


def needs_of(job):
    needs = job.get('needs', [])
    return [needs] if isinstance(needs, str) else list(needs)


def train_problems(doc):
    jobs, out = doc.get('jobs') or {}, []
    gate = conjuncts(str((jobs.get('train') or {}).get('if', '')))
    if not gate or SWITCH not in gate:
        out.append(f'job train does not require {SWITCH} as a conjunct of its condition')
    for name, job in jobs.items():
        if STATUS_FUNCTION.search(str(job.get('if', ''))):
            out.append(f'job {name}: a status function in its condition can run it past a skipped train')
        if name == 'train':
            continue
        seen, todo = set(), needs_of(job)
        while todo:
            need = todo.pop()
            if need not in seen:
                seen.add(need)
                todo += needs_of(jobs.get(need) or {})
        if 'train' not in seen:
            out.append(f'job {name} does not need train')
    return out


def project_off(doc):
    """installer-matrix.yml as it runs with inputs.draft_release null: draft-only steps dropped, rewrites applied."""
    doc = copy.deepcopy(doc)
    on = doc.get(True, doc.get('on'))
    if isinstance(on, dict):
        on.pop('workflow_call', None)

    def walk(node):
        if isinstance(node, dict):
            if node.get('if') == '${{ !inputs.draft_release }}':
                del node['if']
            return {k: walk(v) for k, v in node.items()}
        if isinstance(node, list):
            return [walk(v) for v in node if not (isinstance(v, dict) and v.get('if') == DRAFT_ONLY)]
        if isinstance(node, str):
            for pattern, replacement in REWRITES:
                node = pattern.sub(replacement, node)
        return node

    return walk(doc)


def matrix_problems(doc):
    out, off = [], project_off(doc)

    def strings(node, path):
        if isinstance(node, dict):
            for k, v in node.items():
                yield from strings(v, f'{path}.{k}')
        elif isinstance(node, list):
            for i, v in enumerate(node):
                yield from strings(v, f'{path}[{i}]')
        elif isinstance(node, str):
            yield path, node

    out += [f'{path} still reads a train input with the train off: {text[:120]!r}'
            for path, text in strings(off, '') if 'draft_release' in text or 'inputs.macos' in text]
    for name, job in (off.get('jobs') or {}).items():
        for step in job.get('steps') or []:
            env = step.get('env') or {}
            for key in EMPTY_WHEN_OFF:
                if key not in env:
                    continue
                if env[key] != '':
                    out.append(f'job {name}: {key} is {env[key]!r} with the train off, not empty')
                uses = [line.strip() for line in str(step.get('run', '')).splitlines() if f'${key}' in line]
                if not uses or any(not line.startswith(f'if [[ -n "${key}" ]]; then') for line in uses):
                    out.append(f'job {name}: {key} is read outside an `if [[ -n "${key}" ]]` guard')
    return out


def release_problems(doc, text):
    out = []
    if 'workflow_call' in triggers(doc):
        out.append('release.yml is callable: its documented identity release.yml@refs/tags/<version> would change hands')
    out += [f'release.yml reads {word}' for word in ('RELEASE_TRAIN', 'draft_release') if word in text]
    return out


def packages_problems(doc):
    out, jobs = [], doc.get('jobs') or {}
    steps = {s.get('name'): str(s.get('run', '')) for j in jobs.values() for s in j.get('steps') or []}
    shape = steps.get('require the reviewed environment shape before reading signing inputs', '')
    present = shape.find('if jq -e --argjson reviewer_id "$EXPECTED_REVIEWER_ID"')
    marks = [shape.find(m) for m in ('select(.type == "User" and .reviewer.id == $reviewer_id)',
                                     'select(.name == "main" and .type == "branch")', 'then', 'else',
                                     'scripts/release-train.py packages-environment', '\nfi')]
    if present < 0 or any(m < present for m in marks) or marks != sorted(marks):
        out.append('publish-packages: the present environment shape is not the first answer, with the train shape only in its else')
    authorize = steps.get('the release of this tag is published in this repository (not a draft)', '')
    if AUTHORIZE_PREDICATE not in authorize:
        out.append('publish-packages: authorize does not read exactly the published-release predicate preflight reads')
    publish = [s or {} for s in (jobs.get('publish') or {}).get('steps') or []]
    checkout = next((i for i, s in enumerate(publish) if str(s.get('uses', '')).startswith('actions/checkout@')), None)
    first = publish[checkout + 1] if checkout is not None and checkout + 1 < len(publish) else {}
    if LATEST_GUARD not in str(first.get('run', '')) or (first.get('env') or {}).get('RELEASE_TAG') != PUBLISH_VERSION:
        out.append('publish-packages: the publish job does not refuse, first, a release that is not the latest published one')
    bind = steps.get('bind public repo, main, release and deterministic publication time', '')
    if '"$GITHUB_REF" == refs/heads/main' not in bind or '.isDraft == false and (.publishedAt | type == "string")' not in bind:
        out.append('publish-packages: preflight no longer admits main or no longer requires the published release')
    return out


def steps_of(job):
    return [s if isinstance(s, dict) else {} for s in (job or {}).get('steps') or []]


def run_of(step):
    return str(step.get('run', ''))


def first_after_checkout(steps):
    at = next((i for i, s in enumerate(steps) if str(s.get('uses', '')).startswith('actions/checkout@')), None)
    return steps[at + 1] if at is not None and at + 1 < len(steps) else {}


def runs_with(step, commands, env):
    return all(c in run_of(step) for c in commands) and all((step.get('env') or {}).get(k) == v for k, v in env.items())


def surfaces_problems(doc):
    """The «latest» surfaces move only in phase 2, after the publication, for the latest published release
    the train qualified; each job checks that itself (a re-run of one job runs none of its needs)."""
    out, jobs = [], doc.get('jobs') or {}
    validated = {'RELEASE_TAG': RELEASE_TAG_OUT, 'RELEASE_REPO': RELEASE_REPO_OUT}
    for name, job in jobs.items():
        if name not in SURFACE_JOBS and any(w in run_of(s) for s in steps_of(job) for w in SURFACE_WRITES):
            out.append(f'release.yml: job {name} moves a «latest» surface outside the phase-2 jobs')
    for name in ('promote-latest', 'publish-homebrew'):
        job = jobs.get(name) or {}
        cond = str(job.get('if', ''))
        if not {'preflight', 'publish-ota-manifest'} <= set(needs_of(job)) or STATUS_FUNCTION.search(cond) \
                or "github.event_name == 'workflow_dispatch'" not in (conjuncts(cond) or []):
            out.append(f'release.yml: {name} does not run only in phase 2, after a successful publication')
        if not runs_with(first_after_checkout(steps_of(job)), SURFACE_GUARDS, validated):
            out.append(f'release.yml: {name} does not check first that the release is the latest published one, qualified')
    for name in ('mirror-dockerhub', 'mirror-preprod'):
        job = jobs.get(name) or {}
        cond, steps = str(job.get('if', '')), steps_of(job)
        if not {'preflight', 'publish-ota-manifest', 'promote-latest'} <= set(needs_of(job)) \
                or not PUBLISHED <= set(conjuncts(cond) or []) or re.search(r'\b(?:always|failure)\s*\(', cond):
            out.append(f'release.yml: {name} does not run only in phase 2, after a successful publication')
        tags = next((i for i, s in enumerate(steps) if s.get('id') == 'tags'), None)
        run = run_of(steps[tags]) if tags is not None else ''
        branch, add = run.find('if [ "${PROMOTED}" = success ]; then'), run.find('tags="${tags} latest"')
        if tags is None or (steps[tags].get('env') or {}).get('PROMOTED') != '${{ needs.promote-latest.result }}' \
                or not runs_with(steps[tags], SURFACE_GUARDS, validated) or branch < 0 \
                or any(not branch < run.find(c) < add for c in SURFACE_GUARDS):
            out.append(f'release.yml: {name} mirrors latest without checking the latest published release and its qualification')
        copies = [i for i, s in enumerate(steps) if 'scripts/cosign-verified.sh copy' in run_of(s)]
        if len(copies) != 1 or tags is None or copies[0] < tags \
                or (steps[copies[0]].get('env') or {}).get('MIRROR_TAGS') != '${{ steps.tags.outputs.tags }}' \
                or 'for tag in "${tags[@]}"; do' not in run_of(steps[copies[0]]):
            out.append(f'release.yml: {name} copies a tag the tags step did not choose')
    build = next((s for s in steps_of(jobs.get('goreleaser')) if str(s.get('uses', '')).startswith('goreleaser/goreleaser-action@')), {})
    if (build.get('env') or {}).get('PUBLISH_HOMEBREW') != 'false' or (build.get('env') or {}).get('HOMEBREW_TAP_GITHUB_TOKEN') != '':
        out.append('release.yml: phase 1 can push the Homebrew cask (its goreleaser step must hold PUBLISH_HOMEBREW "false" and no tap token)')
    policy = steps_of(jobs.get('release-environment-policy'))
    if not any(NEWER_GUARD in run_of(s) and s.get('if') == "github.event_name == 'workflow_dispatch'" for s in policy) \
            or 'release-environment-policy' not in needs_of(jobs.get('publish-ota-manifest') or {}):
        out.append('release.yml: phase 2 can publish, and mark latest, a release below the latest published one')
    return out


def phase_one_problems(doc):
    """A re-run of phase 1 on a published tag rebuilt and replaced its images and assets. Every phase-1
    job that writes to the release or the registry refuses a published release first, by itself."""
    out, jobs = [], doc.get('jobs') or {}
    build = jobs.get('goreleaser') or {}
    steps = steps_of(build)
    at = next((i for i, s in enumerate(steps) if UNPUBLISHED_GUARD in run_of(s)), None)
    early = at is not None and all(str(s.get('uses', '')).startswith('actions/checkout@')
                                   or str(s.get('name', '')).startswith('phase 1 guard') for s in steps[:at])
    if not early or (steps[at].get('env') or {}).get('RELEASE_REPO') != RELEASE_REPO_OUT \
            or (build.get('env') or {}).get('RELEASE_TAG') != RELEASE_TAG_OUT:
        out.append('release.yml: goreleaser does not refuse a published release before it builds anything')
    if ((jobs.get('provenance-binaries') or {}).get('with') or {}).get('upload-assets') is not False:
        out.append('release.yml: the SLSA generator uploads to the release itself, where no check of ours runs')
    upload = jobs.get('provenance-binaries-upload') or {}
    usteps = steps_of(upload)
    if 'provenance-binaries' not in needs_of(upload) or "github.event_name == 'push'" not in (conjuncts(str(upload.get('if', ''))) or []) \
            or not runs_with(first_after_checkout(usteps), (UNPUBLISHED_GUARD,), {'RELEASE_TAG': RELEASE_TAG_OUT, 'RELEASE_REPO': RELEASE_REPO_OUT}):
        out.append('release.yml: the provenance upload does not refuse a published release first')
    commands = ['\n'.join(line for line in run_of(s).splitlines() if not line.lstrip().startswith('#')) for s in usteps]
    uploads = [c for c in commands if 'gh release upload' in c]
    if len(uploads) != 1 or '--clobber' in uploads[0]:
        out.append('release.yml: the provenance upload may replace an asset of the release')
    if 'provenance-binaries-upload' not in needs_of(jobs.get('verify-assets') or {}):
        out.append('release.yml: verify-assets does not wait for the provenance upload')
    return out


def rerun_problems(train, matrix):
    """The train's "Re-run all jobs" uploads the draft again under the same name, so
    the upload overwrites it; a draft qualification installs the draft's own binary, so no installer leg sets up Go
    for it."""
    out = []
    uploads = [s for s in steps_of((train.get('jobs') or {}).get('draft'))
               if str(s.get('uses', '')).startswith('actions/upload-artifact@')]
    given = (uploads[0].get('with') or {}) if len(uploads) == 1 else {}
    if len(uploads) != 1 or given.get('overwrite') is not True or 'run_attempt' in str(given.get('name', '')):
        out.append('release-train: a re-run of the qualification does not overwrite the one draft artifact')
    for name in ('linux-installer', 'macos-installer'):
        for s in steps_of((matrix.get('jobs') or {}).get(name)):
            if str(s.get('uses', '')).startswith('actions/setup-go@') and s.get('if') != '${{ !inputs.draft_release }}':
                out.append(f'installer-matrix: {name} sets up Go for a draft qualification')
    return out


def ceiling_problems(doc, rel):
    """Every job of the workflow
    declares a ceiling at least the sum of its steps' ceilings, and every step of a job that has steps declares one."""
    out = []
    for name, job in (doc.get('jobs') or {}).items():
        if 'uses' in job:
            continue
        limits = [s.get('timeout-minutes') for s in steps_of(job)]
        ceiling = job.get('timeout-minutes')
        if not isinstance(ceiling, int) or any(not isinstance(m, int) for m in limits) or sum(limits) > ceiling:
            out.append(f'{rel}: job {name}: ceiling {ceiling!r} for steps {limits!r}')
    return out


class TheTree(unittest.TestCase):
    def test_every_train_job_waits_for_the_switch(self):
        self.assertEqual(train_problems(load('release-train.yml')), [])

    def test_the_draft_input_is_inert_on_every_other_event(self):
        self.assertEqual(matrix_problems(load('installer-matrix.yml')), [])

    def test_release_yml_is_untouched_by_the_train(self):
        self.assertEqual(release_problems(load('release.yml'), (WORKFLOWS / 'release.yml').read_text()), [])

    def test_the_latest_surfaces_move_after_the_matrix_the_approval_and_the_publication(self):
        self.assertEqual(surfaces_problems(load('release.yml')), [])

    def test_phase_1_never_rebuilds_or_replaces_a_published_release(self):
        self.assertEqual(phase_one_problems(load('release.yml')), [])

    def test_packages_keep_the_present_shape_first(self):
        self.assertEqual(packages_problems(load('publish-packages.yml')), [])

    def test_reruns_of_the_qualification_hold(self):
        self.assertEqual(rerun_problems(load('release-train.yml'), load('installer-matrix.yml')), [])

    def test_the_train_s_ceilings_hold_its_steps(self):
        self.assertEqual(ceiling_problems(load('release-train.yml'), 'release-train.yml'), [])

    def test_the_installer_matrix_defaults_to_github(self):
        lib = (ROOT / 'scripts/installer-matrix-lib.sh').read_text()
        self.assertIn('release_base="${OLIVARES_GITHUB_URL:-https://github.com}/olivaresai/olivares/releases/download/', lib)
        self.assertIn('GITHUB="${OLIVARES_GITHUB_URL:-https://github.com}"', (ROOT / 'scripts/install.sh').read_text())


class TheRulesTurnRed(unittest.TestCase):
    def test_conjuncts(self):
        self.assertEqual(conjuncts("${{ a == 'x' && (b || c) }}"), ["a == 'x'", '(b || c)'])
        self.assertEqual(conjuncts("a && 'x || y' == b"), ['a', "'x || y' == b"])
        self.assertIsNone(conjuncts('a && b || c'))

    def test_a_train_that_runs_without_the_switch(self):
        doc = load('release-train.yml')
        for mutate in (
            lambda d: d['jobs']['train'].__setitem__('if', f"{SWITCH} || github.repository == 'olivaresai/olivares'"),
            lambda d: d['jobs']['train'].__setitem__('if', "github.repository == 'olivaresai/olivares'"),
            lambda d: d['jobs']['packages'].__setitem__('needs', []),
            lambda d: d['jobs']['publication'].__setitem__('if', "always() && needs.train.outputs.stage == 'qualify'"),
            lambda d: d['jobs'].__setitem__('extra', {'runs-on': 'ubuntu-latest', 'steps': []}),
        ):
            d = copy.deepcopy(doc)
            mutate(d)
            self.assertTrue(train_problems(d))

    def test_a_draft_input_that_changes_another_event(self):
        doc = load('installer-matrix.yml')
        job = doc['jobs']['linux-installer']
        run = next(s for s in job['steps'] if 'MATRIX_RELEASE_ASSETS' in (s.get('env') or {}))
        for mutate in (
            lambda d: d['jobs']['linux-installer'].__setitem__('timeout-minutes', '${{ inputs.draft_release && 90 || 60 }}'),
            lambda d: next(s for s in d['jobs']['linux-installer']['steps'] if s.get('env', {}).get('MATRIX_RELEASE_ASSETS'))
            ['env'].__setitem__('MATRIX_RELEASE_ASSETS', "${{ inputs.draft_release || format('{0}/draft', runner.temp) }}"),
            lambda d: next(s for s in d['jobs']['linux-installer']['steps'] if s.get('env', {}).get('MATRIX_RELEASE_ASSETS'))
            .__setitem__('run', run['run'] + 'echo "$MATRIX_RELEASE_REPOSITORY"\n'),
            lambda d: d['jobs']['linux-installer']['steps'].append({'if': "inputs.draft_release == ''", 'run': 'true'}),
            lambda d: d['jobs']['linux-installer'].__setitem__('runs-on', "${{ inputs.macos && 'macos-14' || 'ubuntu-latest' }}"),
            lambda d: d['jobs']['macos-installer'].__setitem__('if', d['jobs']['macos-installer']['if'].replace(
                '(!github.event.repository.private || inputs.macos)', '(github.event.repository.private || inputs.macos)')),
        ):
            d = copy.deepcopy(doc)
            mutate(d)
            self.assertTrue(matrix_problems(d))

    def test_a_callable_release(self):
        doc = load('release.yml')
        d = copy.deepcopy(doc)
        d[True]['workflow_call'] = {}
        self.assertTrue(release_problems(d, ''))
        self.assertTrue(release_problems(doc, 'if: vars.RELEASE_TRAIN'))

    def test_packages_that_read_the_train_shape_first(self):
        doc = load('publish-packages.yml')
        step = next(s for j in doc['jobs'].values() for s in j.get('steps') or []
                    if s.get('name') == 'require the reviewed environment shape before reading signing inputs')
        for mutate in (
            lambda s: s.__setitem__('run', 'python3 -I scripts/release-train.py packages-environment\n' + s['run']),
            lambda s: s.__setitem__('run', s['run'].replace('.reviewer.id == $reviewer_id', '.reviewer.id > 0')),
        ):
            d = copy.deepcopy(doc)
            mutate(next(s for j in d['jobs'].values() for s in j.get('steps') or [] if s.get('name') == step['name']))
            self.assertTrue(packages_problems(d))
        d = copy.deepcopy(doc)
        for s in (s for j in d['jobs'].values() for s in j.get('steps') or []):
            if 'run' in s:
                s['run'] = s['run'].replace(' and .draft == false', '').replace('"$GITHUB_REF" == refs/heads/main || ', '')
        self.assertTrue(packages_problems(d))

    def test_latest_surfaces_that_move_before_the_matrix_and_the_approval(self):
        # promote-latest, both mirrors and the Homebrew tap used to move in phase 1.
        doc = load('release.yml')

        def step(d, job, pick):
            return next(s for s in d['jobs'][job]['steps'] if pick(s))

        def guard(d, job):
            return first_after_checkout(d['jobs'][job]['steps'])

        def drop_newer(d):
            policy = d['jobs']['release-environment-policy']
            policy['steps'] = [s for s in policy['steps'] if 'release-train.py newer' not in str(s.get('run', ''))]

        for name, mutate in (
            ('aliases after the build', lambda d: d['jobs']['promote-latest'].__setitem__('needs', ['preflight', 'goreleaser'])),
            ('aliases on the tag push', lambda d: d['jobs']['promote-latest'].__setitem__('if', "github.event_name == 'push'")),
            ('tap past a failed publication', lambda d: d['jobs']['publish-homebrew'].__setitem__(
                'if', "always() && github.event_name == 'workflow_dispatch'")),
            ('aliases without their guard', lambda d: d['jobs']['promote-latest']['steps'].remove(guard(d, 'promote-latest'))),
            ('tap guard that checks nothing', lambda d: guard(d, 'publish-homebrew').__setitem__('run', 'true')),
            ('guard of an unvalidated tag', lambda d: guard(d, 'promote-latest')['env'].__setitem__('RELEASE_TAG', '${{ inputs.release_tag }}')),
            ('mirror past a failed publication', lambda d: d['jobs']['mirror-dockerhub'].__setitem__(
                'if', d['jobs']['mirror-dockerhub']['if'].replace('!cancelled()', 'always()'))),
            ('mirror after the build', lambda d: d['jobs']['mirror-preprod'].__setitem__('needs', ['preflight', 'goreleaser', 'promote-latest'])),
            ('latest mirrored unchecked', lambda d: step(d, 'mirror-dockerhub', lambda s: s.get('id') == 'tags').__setitem__(
                'run', 'echo "tags=1.0.1 latest" >> "$GITHUB_OUTPUT"')),
            ('latest copied by name', lambda d: step(d, 'mirror-preprod', lambda s: 'cosign-verified.sh copy' in str(s.get('run', ''))).__setitem__(
                'run', 'for tag in "${RELEASE_VERSION}" latest; do bash scripts/cosign-verified.sh copy --force "${SRC}:${tag}" "${DST}:${tag}"; done')),
            ('cask pushed by phase 1', lambda d: step(d, 'goreleaser', lambda s: str(s.get('uses', '')).startswith('goreleaser/goreleaser-action@'))
             ['env'].__setitem__('PUBLISH_HOMEBREW', '${{ needs.preflight.outputs.publish_homebrew }}')),
            ('an alias in phase 1', lambda d: d['jobs']['goreleaser']['steps'].append({'name': 'x', 'run': 'bash scripts/alias-image-digest.sh'})),
            ('GitHub latest moved down', drop_newer),
        ):
            with self.subTest(name):
                d = copy.deepcopy(doc)
                mutate(d)
                self.assertTrue(surfaces_problems(d))

    def test_phase_1_that_rebuilds_or_replaces_a_published_release(self):
        # Re-running phase 1 on a published tag rebuilt and replaced its images and assets.
        doc = load('release.yml')

        def without_guard(d, job):
            d['jobs'][job]['steps'] = [s for s in d['jobs'][job]['steps'] if UNPUBLISHED_GUARD not in str(s.get('run', ''))]

        def guard_after_setup(d):
            steps = d['jobs']['goreleaser']['steps']
            g = next(s for s in steps if UNPUBLISHED_GUARD in str(s.get('run', '')))
            steps.remove(g)
            steps.insert(next(i for i, s in enumerate(steps) if 'setup-go' in str(s.get('uses', ''))) + 1, g)

        def clobber(d):
            s = next(s for s in d['jobs']['provenance-binaries-upload']['steps'] if 'gh release upload' in str(s.get('run', '')))
            s['run'] = s['run'].replace('gh release upload "$RELEASE_TAG" "$file"', 'gh release upload --clobber "$RELEASE_TAG" "$file"')

        for name, mutate in (
            ('goreleaser unguarded', lambda d: without_guard(d, 'goreleaser')),
            ('goreleaser guarded after setup', guard_after_setup),
            ('the generator uploads', lambda d: d['jobs']['provenance-binaries']['with'].__setitem__('upload-assets', True)),
            ('provenance upload unguarded', lambda d: without_guard(d, 'provenance-binaries-upload')),
            ('provenance upload replaces', clobber),
            ('provenance upload in phase 2', lambda d: d['jobs']['provenance-binaries-upload'].__setitem__(
                'if', "${{ !github.event.repository.private && needs.preflight.outputs.run_slsa == 'true' }}")),
            ('assets verified before the upload', lambda d: d['jobs']['verify-assets']['needs'].remove('provenance-binaries-upload')),
        ):
            with self.subTest(name):
                d = copy.deepcopy(doc)
                mutate(d)
                self.assertTrue(phase_one_problems(d))

    def test_reruns_that_break_the_qualification(self):
        train, matrix = load('release-train.yml'), load('installer-matrix.yml')

        def upload(d):
            return next(s for s in d['jobs']['draft']['steps'] if str(s.get('uses', '')).startswith('actions/upload-artifact@'))

        def setup_go(d, job):
            return next(s for s in d['jobs'][job]['steps'] if str(s.get('uses', '')).startswith('actions/setup-go@'))

        for name, mutate_train, mutate_matrix in (
            ('no overwrite', lambda d: upload(d)['with'].pop('overwrite'), None),
            ('a name per attempt', lambda d: upload(d)['with'].__setitem__(
                'name', 'release-train-draft-${{ needs.train.outputs.version }}-${{ github.run_attempt }}'), None),
            ('Go for a draft, Linux', None, lambda d: setup_go(d, 'linux-installer').pop('if')),
            ('Go for a draft, macOS', None, lambda d: setup_go(d, 'macos-installer').__setitem__('if', 'true')),
        ):
            with self.subTest(name):
                t, m = copy.deepcopy(train), copy.deepcopy(matrix)
                (mutate_train or (lambda d: None))(t)
                (mutate_matrix or (lambda d: None))(m)
                self.assertTrue(rerun_problems(t, m))
        for job, mutate in (('draft', lambda j: j.__setitem__('timeout-minutes', 27)),
                            ('verify', lambda j: j['steps'][0].pop('timeout-minutes')),
                            ('train', lambda j: j.pop('timeout-minutes'))):
            with self.subTest(ceiling=job):
                d = copy.deepcopy(train)
                mutate(d['jobs'][job])
                self.assertTrue(ceiling_problems(d, 'release-train.yml'))

    def test_packages_that_can_move_the_channels_down(self):
        # publish-packages could be dispatched, or its publish job re-run, for an older published tag.
        doc = load('publish-packages.yml')
        steps = doc['jobs']['publish']['steps']
        at = next(i for i, s in enumerate(steps) if str(s.get('uses', '')).startswith('actions/checkout@')) + 1
        for mutate in (
            lambda d: d['jobs']['publish']['steps'].pop(at),
            lambda d: d['jobs']['publish']['steps'].insert(at, {'name': 'x', 'run': 'true'}),
            lambda d: d['jobs']['publish']['steps'][at]['env'].__setitem__('RELEASE_TAG', '${{ inputs.release_tag }}x'),
            lambda d: d['jobs']['publish']['steps'][at].__setitem__('run', 'true'),
        ):
            d = copy.deepcopy(doc)
            mutate(d)
            self.assertTrue(packages_problems(d))


if __name__ == '__main__':
    unittest.main()
