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
  rewritten the same way (`!null` is true). Its third input, `draft_commit` (the release's own commit, which the
  draft legs check out), is null there as well: the checkout's `ref` renders empty, which is the default checkout,
  and the step that proves the commit is a draft-only step. After the rewrites no expression reads any of the
  inputs, the two new environment values are empty and guarded in the shell, and no checkout names a ref.
* release.yml is not callable and reads neither the switch nor the draft input. Its «latest» surfaces (the latest*
  image tags on both registries and the Homebrew tap) move only in phase 2, after the publication and after the
  published-bytes proof (`qualify-published-installer`), and only for the latest published release whose installer was
  proven on every supported system — either by the train's qualification of its draft (or post-publication repair run),
  or by phase 2's own post-publication `installer-matrix.yml` verdict on the published bytes. With neither proof, the
  surface job refuses and writes the reason and next act to its step summary; an unreadable proof stays `COULD NOT LOOK`
  (exit 2). Phase 1 refuses, first, a tag whose release is published, and phase 2 publishes only above the latest
  published release: published assets are never replaced, and nothing moves down.
* publish-packages.yml answers yes to the present environment shape (one required reviewer, main only) first; the
  train's shape is read only when that answer is no. Its authorize reads the same published-release predicate as
  preflight, and preflight still admits main. Its publish job refuses, as its first step after the checkout, a
  release that is not the latest published one: the channels never move down, by the train or by a person, and a
  re-run of that job alone (which does not run preflight again) checks it too.
* the installer matrix's release URL is install.sh's own default, github.com.

The self-tests at the end turn each rule red on a workflow that breaks it.
"""
import contextlib
import copy
import importlib.util
import io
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
    # The checkout ref: null renders as '', and an empty ref is the default checkout.
    (re.compile(r"^\$\{\{ inputs\.draft_commit \}\}$"), ''),
    # The draft legs' checkout fetches the tags: null != '' is false (both compare as 0), the default checkout.
    (re.compile(r"^\$\{\{ inputs\.draft_release != '' \}\}$"), 'false'),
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
RELEASE_COMMIT_IN = '${{ inputs.release_commit }}'
SURFACE_GUARDS = (
    'python3 -I scripts/release-train.py latest --repository "$RELEASE_REPO" --version "$RELEASE_TAG"',
    'python3 -I scripts/release-train.py qualified --repository "$RELEASE_REPO" --version "$RELEASE_TAG" --commit "$RELEASE_COMMIT"',
)
COMMIT_BINDING = ('[ "${GITHUB_REF}" = "refs/tags/${RELEASE_TAG}" ]', '[ "${GITHUB_SHA}" = "${RELEASE_COMMIT}" ]')
SUMMARY_AND_EXIT = ('$GITHUB_STEP_SUMMARY', 'exit "$rc"')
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


def checkout_of(doc, job):
    return next(s for s in doc['jobs'][job]['steps'] if str(s.get('uses', '')).startswith('actions/checkout@'))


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
            for path, text in strings(off, '')
            if 'draft_release' in text or 'draft_commit' in text or 'inputs.macos' in text]
    for name, job in (off.get('jobs') or {}).items():
        for step in job.get('steps') or []:
            if str(step.get('uses', '')).startswith('actions/checkout@') and (step.get('with') or {}).get('ref', '') != '':
                out.append(f"job {name}: the checkout names the ref {step['with']['ref']!r} with the train off")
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
    """The «latest» surfaces move only in phase 2, after the publication and after the installer proof, for the
    latest published release proven on every supported system (by the train or by phase 2's published-bytes
    installer-matrix run); each job checks that itself, writes refusal/COULD-NOT-LOOK reason + next act to its
    step summary, and preserves non-zero exit codes (a re-run of one job runs none of its needs)."""
    out, jobs = [], doc.get('jobs') or {}
    validated = {'RELEASE_TAG': RELEASE_TAG_OUT, 'RELEASE_REPO': RELEASE_REPO_OUT, 'RELEASE_COMMIT': RELEASE_COMMIT_IN}
    for name, job in jobs.items():
        if name not in SURFACE_JOBS and any(w in run_of(s) for s in steps_of(job) for w in SURFACE_WRITES):
            out.append(f'release.yml: job {name} moves a «latest» surface outside the phase-2 jobs')
    qpi = jobs.get('qualify-published-installer') or {}
    qpi_step = first_after_checkout(steps_of(qpi))
    qpi_run = run_of(qpi_step)
    if 'publish-ota-manifest' not in needs_of(qpi) or STATUS_FUNCTION.search(str(qpi.get('if', ''))) \
            or 'scripts/release-train.py published-installer-plan' not in qpi_run \
            or 'if [ "$action" = dispatch ]; then' not in qpi_run \
            or 'scripts/release-train.py published-installer' not in qpi_run or '--wait' not in qpi_run \
            or '[ "${GITHUB_REF}" = "refs/tags/${MATRIX_RELEASE_TAG}" ]' not in qpi_run \
            or '[ "${GITHUB_SHA}" = "${RELEASE_COMMIT}" ]' not in qpi_run \
            or not all(t in qpi_run for t in SUMMARY_AND_EXIT) or 'Next:' not in qpi_run:
        out.append('release.yml: qualify-published-installer does not adopt/wait fail-closed on the published-bytes proof after publication')
    for name in ('promote-latest', 'publish-homebrew'):
        job = jobs.get(name) or {}
        cond = str(job.get('if', ''))
        if not {'preflight', 'publish-ota-manifest', 'qualify-published-installer'} <= set(needs_of(job)) \
                or STATUS_FUNCTION.search(cond) \
                or "github.event_name == 'workflow_dispatch'" not in (conjuncts(cond) or []):
            out.append(f'release.yml: {name} does not run only in phase 2, after publication and the installer proof')
        guard_step = first_after_checkout(steps_of(job))
        guard_run = run_of(guard_step)
        if not runs_with(guard_step, (*SURFACE_GUARDS, *COMMIT_BINDING, *SUMMARY_AND_EXIT), validated) \
                or 'Next:' not in guard_run or '|| true' in guard_run:
            out.append(f'release.yml: {name} does not check first that the release is the latest published one, proven on this commit, preserving exit code and summary')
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
                or not runs_with(steps[tags], (*SURFACE_GUARDS, *COMMIT_BINDING, *SUMMARY_AND_EXIT), validated) \
                or 'Next:' not in run or '|| true' in run or branch < 0 \
                or any(not branch < run.find(c) < add for c in SURFACE_GUARDS):
            out.append(f'release.yml: {name} mirrors latest without checking the latest published release and its qualification on this commit')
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


def repair_problems(train):
    """`train qualify <version>` for the latest published release ends green without dispatching phase 2."""
    out = []
    pub = (train.get('jobs') or {}).get('publication') or {}
    step = first_after_checkout(steps_of(pub))
    run = run_of(step)
    if 'if [ "$answer" = request=yes ]; then' not in run \
            or 'elif [ "$answer" = request=published ]; then' not in run \
            or 'actions/workflows/release.yml/dispatches' not in run:
        out.append('release-train.yml: publication does not distinguish request=published from request=yes')
    else:
        yes_at = run.find('if [ "$answer" = request=yes ]; then')
        pub_at = run.find('elif [ "$answer" = request=published ]; then')
        dispatch_at = run.find('actions/workflows/release.yml/dispatches')
        if not (yes_at < dispatch_at < pub_at) or 'actions/workflows/release.yml/dispatches' in run[pub_at:]:
            out.append('release-train.yml: publication can dispatch phase 2 on request=published')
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
    setup_go_if = {
        'linux-installer': "github.event_name == 'pull_request' || (github.event_name == 'workflow_dispatch' && github.event.repository.private && inputs.candidate)",
        'macos-installer': "github.event_name == 'pull_request'",
    }
    for name in ('linux-installer', 'macos-installer'):
        for s in steps_of((matrix.get('jobs') or {}).get(name)):
            if str(s.get('uses', '')).startswith('actions/setup-go@') and s.get('if') != setup_go_if[name]:
                out.append(f'installer-matrix: {name} sets up Go for a draft or published qualification')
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

    def test_train_repair_never_dispatches_phase_2_for_published_release(self):
        self.assertEqual(repair_problems(load('release-train.yml')), [])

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
            lambda d: checkout_of(d, 'linux-installer')['with'].__setitem__('ref', "${{ inputs.draft_commit || github.event.pull_request.head.sha }}"),
            lambda d: checkout_of(d, 'macos-installer')['with'].__setitem__('ref', 'refs/heads/main'),
            lambda d: checkout_of(d, 'macos-installer')['with'].__setitem__('ref', "${{ inputs.draft_release && format('refs/tags/{0}', inputs.draft_release) || github.ref }}"),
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

        def drop_qualified(d, job):
            s = guard(d, job) if job in ('promote-latest', 'publish-homebrew') else step(d, job, lambda x: x.get('id') == 'tags')
            s['run'] = s['run'].replace(SURFACE_GUARDS[1], 'true')

        def drop_latest(d, job):
            s = guard(d, job) if job in ('promote-latest', 'publish-homebrew') else step(d, job, lambda x: x.get('id') == 'tags')
            s['run'] = s['run'].replace(SURFACE_GUARDS[0], 'true')

        def drop_commit_flag(d, job):
            s = guard(d, job) if job in ('promote-latest', 'publish-homebrew') else step(d, job, lambda x: x.get('id') == 'tags')
            s['run'] = s['run'].replace(' --commit "$RELEASE_COMMIT"', '')

        def swallow_blind(d, job):
            s = guard(d, job)
            s['run'] = s['run'].replace('exit "$rc"', 'exit 0')

        for name, mutate in (
            ('aliases after the build', lambda d: d['jobs']['promote-latest'].__setitem__('needs', ['preflight', 'goreleaser'])),
            ('aliases before the proof', lambda d: d['jobs']['promote-latest'].__setitem__('needs', ['preflight', 'publish-ota-manifest'])),
            ('tap before the proof', lambda d: d['jobs']['publish-homebrew'].__setitem__('needs', ['preflight', 'publish-ota-manifest'])),
            ('aliases past a failed proof', lambda d: d['jobs']['promote-latest'].__setitem__(
                'if', "github.event_name == 'workflow_dispatch' && !cancelled() && needs.publish-ota-manifest.result == 'success'")),
            ('proof before publication', lambda d: d['jobs']['qualify-published-installer'].__setitem__('needs', ['preflight'])),
            ('proof re-dispatches without adopting', lambda d: guard(d, 'qualify-published-installer').__setitem__(
                'run', guard(d, 'qualify-published-installer')['run'].replace('if [ "$action" = dispatch ]; then', 'if true; then'))),
            ('proof without waiting', lambda d: guard(d, 'qualify-published-installer').__setitem__(
                'run', guard(d, 'qualify-published-installer')['run'].replace('--wait', ''))),
            ('aliases on the tag push', lambda d: d['jobs']['promote-latest'].__setitem__('if', "github.event_name == 'push'")),
            ('tap past a failed publication', lambda d: d['jobs']['publish-homebrew'].__setitem__(
                'if', "always() && github.event_name == 'workflow_dispatch'")),
            ('aliases without their guard', lambda d: d['jobs']['promote-latest']['steps'].remove(guard(d, 'promote-latest'))),
            ('aliases with neither proof', lambda d: drop_qualified(d, 'promote-latest')),
            ('tap with neither proof', lambda d: drop_qualified(d, 'publish-homebrew')),
            ('mirror with neither proof', lambda d: drop_qualified(d, 'mirror-dockerhub')),
            ('aliases without latest check', lambda d: drop_latest(d, 'promote-latest')),
            ('tap guard that checks nothing', lambda d: guard(d, 'publish-homebrew').__setitem__('run', 'true')),
            ('guard of an unvalidated tag (another version)', lambda d: guard(d, 'promote-latest')['env'].__setitem__('RELEASE_TAG', '${{ inputs.release_tag }}')),
            ('aliases without commit binding', lambda d: drop_commit_flag(d, 'promote-latest')),
            ('tap without commit binding', lambda d: drop_commit_flag(d, 'publish-homebrew')),
            ('mirror without commit binding', lambda d: drop_commit_flag(d, 'mirror-preprod')),
            ('aliases without GITHUB_SHA binding', lambda d: guard(d, 'promote-latest').__setitem__(
                'run', guard(d, 'promote-latest')['run'].replace(COMMIT_BINDING[1], 'true'))),
            ('aliases swallowing unreadable proof (COULD NOT LOOK)', lambda d: swallow_blind(d, 'promote-latest')),
            ('tap without refusal summary', lambda d: guard(d, 'publish-homebrew').__setitem__(
                'run', guard(d, 'publish-homebrew')['run'].replace('$GITHUB_STEP_SUMMARY', '/dev/null'))),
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

    def test_repair_workflow_mutants_turn_red(self):
        doc = load('release-train.yml')
        for name, mutate in (
            ('missing request=published branch', lambda d: first_after_checkout(d['jobs']['publication']['steps']).__setitem__(
                'run', first_after_checkout(d['jobs']['publication']['steps'])['run'].replace('elif [ "$answer" = request=published ]; then', 'else'))),
            ('dispatch on request=published', lambda d: first_after_checkout(d['jobs']['publication']['steps']).__setitem__(
                'run', first_after_checkout(d['jobs']['publication']['steps'])['run'].replace(
                    'echo "${VERSION} is already', 'gh api -X POST "repos/${GITHUB_REPOSITORY}/actions/workflows/release.yml/dispatches"\n  echo "${VERSION} is already'))),
        ):
            with self.subTest(name):
                d = copy.deepcopy(doc)
                mutate(d)
                self.assertTrue(repair_problems(d))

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


class TheProofRuleTurnsRed(unittest.TestCase):
    """Behavior of the one rule / two proofs guard in scripts/release-train.py with fake GitHub answers."""

    REPO = 'olivaresai/olivares'
    C = 'c' * 40
    D = 'd' * 40

    @classmethod
    def setUpClass(cls):
        spec = importlib.util.spec_from_file_location('release_train_off_check', ROOT / 'scripts/release-train.py')
        cls.T = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.T)

    def run_guard(self, answers, *argv):
        saved = self.T.api

        def fake(path, binary=False):
            if path not in answers:
                raise self.T.Blind(f'no answer for {path}')
            return answers[path]

        self.T.api = fake
        out, err = io.StringIO(), io.StringIO()
        try:
            with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
                rc = self.T.main(list(argv))
        finally:
            self.T.api = saved
        return rc, out.getvalue(), err.getvalue()

    def matrix_runs_key(self, version='1.0.1', sha=None):
        sha = sha or self.C
        return (
            f'repos/{self.REPO}/actions/workflows/installer-matrix.yml/runs'
            f'?per_page=100&page=1&head_sha={sha}&branch={version}&event=workflow_dispatch&actor=github-actions%5Bbot%5D'
        )

    def base_answers(self, build_updated='2026-12-06T09:00:00Z', build_sha=None, trains=(), matrix=(), jobs=None,
                     tag_sha=None, published_at='2026-12-06T10:00:00Z', extra=None):
        tag_sha = tag_sha or self.C
        build_sha = build_sha or self.C
        ans = {
            f'repos/{self.REPO}/git/ref/tags/1.0.1': {'ref': 'refs/tags/1.0.1', 'object': {'type': 'commit', 'sha': tag_sha}},
            f'repos/{self.REPO}/releases/tags/1.0.1': {'tag_name': '1.0.1', 'draft': False, 'prerelease': False, 'published_at': published_at},
            f'repos/{self.REPO}/releases?per_page=100&page=1': [{'tag_name': '1.0.1', 'draft': False, 'prerelease': False}],
            f'repos/{self.REPO}/actions/workflows/release.yml/runs?per_page=100&page=1': {
                'total_count': 1,
                'workflow_runs': [{'id': 3, 'head_branch': '1.0.1', 'event': 'push', 'status': 'completed',
                                   'conclusion': 'success', 'head_sha': build_sha, 'updated_at': build_updated}],
            },
            f'repos/{self.REPO}/actions/workflows/release-train.yml/runs?per_page=100&page=1': {
                'total_count': len(trains), 'workflow_runs': list(trains),
            },
            self.matrix_runs_key(sha=tag_sha): {
                'total_count': len(matrix), 'workflow_runs': list(matrix),
            },
        }
        if jobs is not None:
            ans[f'repos/{self.REPO}/actions/runs/50/jobs?per_page=100&page=1'] = {'total_count': len(jobs), 'jobs': jobs}
        if extra:
            ans.update(extra)
        return ans

    def good_matrix(self, version='1.0.1', sha=None, created='2026-12-06T10:05:00Z', title=None,
                    actor='github-actions[bot]'):
        sha = sha or self.C
        return {
            'id': 50, 'head_branch': version, 'head_sha': sha, 'event': 'workflow_dispatch',
            'status': 'completed', 'conclusion': 'success', 'created_at': created,
            'display_title': f'installer-matrix ({version})' if title is None else title,
            'html_url': f'https://github.com/{self.REPO}/actions/runs/50',
            'repository': {'full_name': self.REPO},
            'actor': {'login': actor} if actor is not None else None,
        }

    def all_jobs(self):
        return [{'name': n, 'status': 'completed', 'conclusion': 'success'}
                for n in (*[f'linux-installer ({f})' for f in self.T.LINUX_INSTALLER_FAMILIES], 'macos-installer')]

    def test_either_proof_passes(self):
        # Proof 1: release-train draft qualification.
        ans = self.base_answers(
            trains=[{'id': 9, 'head_branch': 'main', 'event': 'workflow_run', 'status': 'completed',
                     'conclusion': 'success', 'created_at': '2026-12-06T09:05:00Z'}],
            extra={f'repos/{self.REPO}/actions/runs/9/artifacts?per_page=100&name=release-train-draft-1.0.1':
                   {'total_count': 1, 'artifacts': [{'name': 'release-train-draft-1.0.1'}]}},
        )
        rc, out, err = self.run_guard(ans, 'qualified', '--repository', self.REPO, '--version', '1.0.1', '--commit', self.C)
        self.assertEqual((rc, out), (0, 'qualified=1.0.1\n'), err)
        # Proof 2: published-bytes installer-matrix verdict when the train is off.
        ans = self.base_answers(matrix=[self.good_matrix()], jobs=self.all_jobs())
        rc, out, err = self.run_guard(ans, 'qualified', '--repository', self.REPO, '--version', '1.0.1', '--commit', self.C)
        self.assertEqual((rc, out), (0, 'qualified=1.0.1\n'), err)

    def test_neither_proof_not_latest_wrong_version_commit_old_build_and_unreadable_refuse_or_blind(self):
        # Neither proof -> rc 1.
        rc, _, _ = self.run_guard(self.base_answers(), 'qualified', '--repository', self.REPO, '--version', '1.0.1', '--commit', self.C)
        self.assertEqual(rc, 1)
        # Not the latest published release -> rc 1.
        ans = self.base_answers()
        ans[f'repos/{self.REPO}/releases?per_page=100&page=1'] = [
            {'tag_name': '1.0.2', 'draft': False, 'prerelease': False},
            {'tag_name': '1.0.1', 'draft': False, 'prerelease': False},
        ]
        rc, _, _ = self.run_guard(ans, 'latest', '--repository', self.REPO, '--version', '1.0.1')
        self.assertEqual(rc, 1)
        # Proof of another version -> rc 1 (both train artifact and published-bytes title).
        ans = self.base_answers(matrix=[self.good_matrix(title='installer-matrix (1.0.0)')], jobs=self.all_jobs())
        rc, _, _ = self.run_guard(ans, 'qualified', '--repository', self.REPO, '--version', '1.0.1', '--commit', self.C)
        self.assertEqual(rc, 1)
        ans_other_train = self.base_answers(
            trains=[{'id': 9, 'head_branch': 'main', 'event': 'workflow_run', 'status': 'completed',
                     'conclusion': 'success', 'created_at': '2026-12-06T09:05:00Z'}],
            extra={f'repos/{self.REPO}/actions/runs/9/artifacts?per_page=100&name=release-train-draft-1.0.1':
                   {'total_count': 0, 'artifacts': []}},
        )
        rc, _, _ = self.run_guard(ans_other_train, 'qualified', '--repository', self.REPO, '--version', '1.0.1', '--commit', self.C)
        self.assertEqual(rc, 1)
        # Proof before publication (or release still a draft, with no train proof) -> rc 1.
        ans_before_pub = self.base_answers(
            build_updated='2026-12-06T09:00:00Z',
            published_at='2026-12-06T10:00:00Z',
            matrix=[self.good_matrix(created='2026-12-06T09:30:00Z')],
            jobs=self.all_jobs(),
        )
        rc, _, _ = self.run_guard(ans_before_pub, 'qualified', '--repository', self.REPO, '--version', '1.0.1', '--commit', self.C)
        self.assertEqual(rc, 1)
        ans_draft = self.base_answers(matrix=[self.good_matrix()], jobs=self.all_jobs())
        ans_draft[f'repos/{self.REPO}/releases/tags/1.0.1'] = {'tag_name': '1.0.1', 'draft': True, 'prerelease': False, 'published_at': None}
        rc, _, _ = self.run_guard(ans_draft, 'qualified', '--repository', self.REPO, '--version', '1.0.1', '--commit', self.C)
        self.assertEqual(rc, 1)
        # Proof of another commit -> rc 1.
        for ans, commit in (
            (self.base_answers(matrix=[self.good_matrix(sha=self.D)], jobs=self.all_jobs()), self.C),
            (self.base_answers(build_sha=self.D, matrix=[self.good_matrix()], jobs=self.all_jobs()), self.C),
            (self.base_answers(matrix=[self.good_matrix()], jobs=self.all_jobs()), self.D),
        ):
            rc, _, _ = self.run_guard(ans, 'qualified', '--repository', self.REPO, '--version', '1.0.1', '--commit', commit)
            self.assertEqual(rc, 1)
        # Proof older than the last build -> rc 1 (both train proof and published-bytes proof).
        ans_old_train = self.base_answers(
            build_updated='2026-12-06T10:10:00Z',
            trains=[{'id': 9, 'head_branch': 'main', 'event': 'workflow_run', 'status': 'completed',
                     'conclusion': 'success', 'created_at': '2026-12-06T09:05:00Z'}],
            extra={f'repos/{self.REPO}/actions/runs/9/artifacts?per_page=100&name=release-train-draft-1.0.1':
                   {'total_count': 1, 'artifacts': [{'name': 'release-train-draft-1.0.1'}]}},
        )
        rc, _, _ = self.run_guard(ans_old_train, 'qualified', '--repository', self.REPO, '--version', '1.0.1', '--commit', self.C)
        self.assertEqual(rc, 1)
        ans_old_matrix = self.base_answers(
            build_updated='2026-12-06T10:10:00Z',
            matrix=[self.good_matrix(created='2026-12-06T10:05:00Z')],
            jobs=self.all_jobs(),
        )
        rc, _, _ = self.run_guard(ans_old_matrix, 'qualified', '--repository', self.REPO, '--version', '1.0.1', '--commit', self.C)
        self.assertEqual(rc, 1)
        # Proof from another actor -> rc 1.
        ans_actor = self.base_answers(matrix=[self.good_matrix(actor='someone')], jobs=self.all_jobs())
        rc, _, _ = self.run_guard(ans_actor, 'qualified', '--repository', self.REPO, '--version', '1.0.1', '--commit', self.C)
        self.assertEqual(rc, 1)
        # Proof that could not be read -> rc 2 (COULD NOT LOOK, never 0 or 1).
        for drop_key in (
            f'repos/{self.REPO}/actions/workflows/release-train.yml/runs?per_page=100&page=1',
            self.matrix_runs_key(),
            f'repos/{self.REPO}/actions/runs/50/jobs?per_page=100&page=1',
        ):
            with self.subTest(unreadable=drop_key):
                ans = self.base_answers(matrix=[self.good_matrix()], jobs=self.all_jobs())
                del ans[drop_key]
                rc, _, err = self.run_guard(ans, 'qualified', '--repository', self.REPO, '--version', '1.0.1', '--commit', self.C)
                self.assertEqual(rc, 2, err)
                self.assertIn('COULD NOT LOOK', err)
        ans_blind_art = self.base_answers(
            trains=[{'id': 9, 'head_branch': 'main', 'event': 'workflow_run', 'status': 'completed',
                     'conclusion': 'success', 'created_at': '2026-12-06T09:05:00Z'}],
        )
        rc, _, err = self.run_guard(ans_blind_art, 'qualified', '--repository', self.REPO, '--version', '1.0.1', '--commit', self.C)
        self.assertEqual(rc, 2, err)
        self.assertIn('COULD NOT LOOK', err)


if __name__ == '__main__':
    unittest.main()
