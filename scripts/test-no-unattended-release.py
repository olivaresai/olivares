#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# The licensed distribution holds the twin of this test, for its own workflows and its own release scripts.
"""No workflow tags, releases, pushes elsewhere or publishes unless a person dispatched it.

The same rule and test as the licensed build's repository holds, for this repository.

On 2026-11-16 a workflow started by another workflow's success (workflow_run) created and pushed a release
tag and dispatched release.yml with no person authorizing it. The rule this test holds, for every workflow of
`.github/workflows` (the licensed distribution's twin holds it for its own):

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
import copy
import json
import re
import subprocess
import sys
import unittest
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parent.parent
DIRS = (ROOT / '.github/workflows',)

ACTS = re.compile(
    r'\bgit\s+(?:-[Cc]\s+\S+\s+)*push\b'
    r'|\bgit\s+(?:-[Cc]\s+\S+\s+)*tag\s+(?:-[asfm]\b|(?!-d\b|-l\b|--list\b|--contains\b|--points-at\b)[^\s-])'
    r'|\bgh\s+release\s+(?:create|upload|edit|delete)\b'
    r'|\bgh\s+workflow\s+run\b'
    r'|\bgh\s+api\b[^\n]*(?:/dispatches|/releases|/git/refs|/git/tags)'
    r'|\bdocker\s+push\b|\bdocker\s+buildx\s+build\b[^\n]*--push\b'
    r'|\b(?:helm|oras)\s+push\b|\bcrane\s+(?:push|copy|tag)\b'
    r'|\bcosign\s+sign\b'
    r'|\bwrangler\s+(?:deploy|publish|pages\s+deploy|r2\s+object\s+put)\b'
    r'|\b(?:aws\s+s3\s+(?:cp|sync|mv)|rclone\s+(?:copy|sync|move))\b'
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


# Workflows that act and keep a non-dispatch trigger are explicitly bounded so exceptions cannot widen:
# * release.yml is the PUBLIC repository's release (olivaresai/olivares): there a release tag is the publication
#   act, and only a maintainer creates it. In this repository every acting job of it runs only when
#   `github.repository == 'olivaresai/olivares'` or the variable OLIVARES_RELEASE_PROFILE is `preprod`.
# * nightly.yml publishes PUBLIC Community nightly prereleases (olivaresai/olivares) on schedule/dispatch only when
#   `github.repository == 'olivaresai/olivares' && (github.event_name == 'schedule' || github.event.repository.private == false) && vars.NIGHTLY_ENABLED == 'true'`.
#   It may use ONLY the domain-separated `nightly-ota` environment (never `ota-release-ceremony` or `release-train`),
#   runs both `check-release-pubkey.sh` and `license-gate.py`, never marks a release as Latest, and prunes only tags
#   matching the strict nightly prerelease regex.
# * Any development-only branch-push exception is loaded from the withheld CI config when present and
#   asserted by the private release-workflow tests.
# * Any development-only self-dispatch exception is loaded the same way: the one act this rule sees in it is a job
#   that holds only `actions: write` and runs only `gh workflow run <its own file> --repo "$GITHUB_REPOSITORY"
#   --ref main` with `-f name="$VAR"` inputs. Its other acts are held by the private test that the config names it for.
# * release-train.yml: the release's authorization is the release tag, which the tag ruleset lets only the
#   release owner's confirmed route create, and the approval of release.yml's protected `ota-release-ceremony`
#   job. The train starts the next stage when the previous run succeeded; train_exception_holds re-checks its shape
#   from the YAML (below), and scripts/test-release-train.py proves which finished run starts which stage.
PUBLIC_ONLY = "github.repository == 'olivaresai/olivares'"
TRAIN = '.github/workflows/release-train.yml'
TRAIN_GATE = ("vars.RELEASE_TRAIN == 'true' && (github.repository == 'olivaresai/olivares' || "
              "(github.event.repository.private && vars.OLIVARES_RELEASE_PROFILE == 'preprod'))")
# What each stage may dispatch, and nothing else: phase 2 of release.yml only after the draft qualified; the packages
# only after a successful phase 2 published the release; the documentation only after the packages' clean clients
# verified the promoted channels.
TRAIN_DISPATCHES = {'qualify': {'release.yml'}, 'packages': {'publish-packages.yml'},
                    'verify': {'docs-site-deploy.yml'}}
PINNED = re.compile(r'^(?:\./[\w./-]+|[\w.-]+/[\w./-]+@[0-9a-f]{40})$')
NIGHTLY_PRIVACY_CLAUSE = "(github.event_name == 'schedule' || github.event.repository.private == false)"
NIGHTLY_REQUIRED_GUARDS = (
    PUBLIC_ONLY,
    NIGHTLY_PRIVACY_CLAUSE,
    "vars.NIGHTLY_ENABLED == 'true'",
)
NIGHTLY_ALLOWED_ENV = 'nightly-ota'
NIGHTLY_FORBIDDEN_ACTS = re.compile(
    r'\bcosign\s+sign\b|\bdocker\s+push\b|\bwrangler\s+(?:deploy|publish|pages\s+deploy|r2\s+object\s+put)\b'
    r'|\b(?:helm|oras)\s+push\b|\bcrane\s+(?:push|copy|tag)\b'
    r'|\b(?:aws\s+s3\s+(?:cp|sync|mv)|rclone\s+(?:copy|sync|move))\b'
    r'|ota-release-ceremony|release-train|packages-publish|release-finalize-stable|scripts/publish[\w.-]*\.(?:sh|py)\b'
    r'|OLIVARES_OTA_PRIV|OLIVARES_LICENSE_PRIV'
    r'|--latest(?:=|\s+)true\b|make_latest[\'"\s:=]+true\b',
    re.I,
)
NIGHTLY_TAG_GUARD_FRAGMENT = r'^v[0-9]+\.[0-9]+\.[0-9]+-nightly\.[0-9]{8}\.[0-9]+$'
# export-closure: absent-by-design .github/ci/ci-evidence-private.json — development-only CI config; the export withholds it and the read below is guarded by file existence
_PRIVATE_CFG = ROOT / '.github' / 'ci' / 'ci-evidence-private.json'
PUSH_BRANCH_EXCEPTIONS: set[str] = set()
if _PRIVATE_CFG.is_file():
    PUSH_BRANCH_EXCEPTIONS = set(json.loads(_PRIVATE_CFG.read_text(encoding='utf-8')).get(
        'unattended_release_push_branch_exceptions', []))
SELF_DISPATCH_EXCEPTIONS: set[str] = set()
if _PRIVATE_CFG.is_file():
    SELF_DISPATCH_EXCEPTIONS = set(json.loads(_PRIVATE_CFG.read_text(encoding='utf-8')).get(
        'unattended_release_self_dispatch_exceptions', []))
EXCEPTIONS = {
    '.github/workflows/release.yml',
    '.github/workflows/nightly.yml',
    TRAIN,
} | PUSH_BRANCH_EXCEPTIONS | SELF_DISPATCH_EXCEPTIONS


def self_dispatch_holds(doc, rel):
    """A self-dispatch exception: every act this rule sees is its own dispatch on main, from a job that may do
    nothing else."""
    jobs = doc.get('jobs') or {}
    own = re.escape(rel.rsplit('/', 1)[-1])
    line_ok = re.compile(rf'gh workflow run {own} --repo "\$GITHUB_REPOSITORY" --ref main(?: -f [a-z_]+="\$[A-Z_]+")*')
    bad = []
    for j, job in sorted(jobs.items()):
        if not acting_steps(job):
            continue
        if job.get('permissions') != {'actions': 'write'} or job.get('environment') or job.get('secrets'):
            bad.append(f'{rel}: job `{j}` dispatches with more than `actions: write` or with an environment')
        for st in job.get('steps') or []:
            if st.get('uses'):
                bad.append(f'{rel}: job `{j}` dispatches and also uses {st["uses"]}')
            for line in str(st.get('run') or '').splitlines():
                if ACTS.search(line) and not line_ok.fullmatch(line.strip()):
                    bad.append(f'{rel}: job `{j}` acts beyond dispatching its own workflow on main: {line.strip()}')
    return bad


def train_exception_holds(doc, rel, release=None):
    """release-train.yml acts only behind its gate, only by dispatching the next stage's existing workflow, and asks
    for phase 2 only after the draft qualified; release.yml's publishing job is the one behind ota-release-ceremony."""
    bad = []
    jobs = doc.get('jobs') or {}
    trig = triggers(doc)
    if sorted(trig) != ['workflow_dispatch', 'workflow_run']:
        bad.append(f'{rel}: triggers are {sorted(trig)}, not exactly workflow_run and workflow_dispatch')
    run = trig.get('workflow_run') or {}
    if sorted(run.get('workflows') or []) != ['publish-packages', 'release'] or run.get('types') != ['completed']:
        bad.append(f'{rel}: workflow_run must follow exactly the completed runs of release and publish-packages')
    confirm = (((trig.get('workflow_dispatch') or {}) or {}).get('inputs') or {}).get('confirm') or {}
    if confirm.get('required') is not True or confirm.get('type', 'string') != 'string':
        bad.append(f'{rel}: workflow_dispatch has no required string input `confirm`')
    if doc.get('permissions') != {}:
        bad.append(f'{rel}: the workflow must grant nothing by default (permissions: {{}})')
    conc = doc.get('concurrency') or {}
    if conc.get('group') != 'release-train' or conc.get('cancel-in-progress') is not False:
        bad.append(f'{rel}: one train at a time, never cancelled (concurrency release-train, cancel-in-progress: false)')
    gate = jobs.get('train') or {}
    if ' '.join(str(gate.get('if') or '').split()) != TRAIN_GATE:
        bad.append(f'{rel}: the `train` job is not gated exactly by {TRAIN_GATE!r}')
    if gate.get('needs') or acting_steps(gate):
        bad.append(f'{rel}: the `train` job must need nothing and act on nothing')
    stage_env = {k: str(v).replace(' ', '') for st in gate.get('steps') or [] for k, v in (st.get('env') or {}).items()}
    stage_run = '\n'.join(str(st.get('run') or '') for st in gate.get('steps') or [])
    if 'scripts/release-train.py stage' not in stage_run or stage_env.get('RUN_ID') != '${{github.event.workflow_run.id}}' \
            or stage_env.get('CONFIRM') != '${{inputs.confirm}}' or stage_env.get('EVENT') != '${{github.event_name}}':
        bad.append(f'{rel}: `train` does not decide the stage with release-train.py from the finished run id or the confirmation')
    for name, job in jobs.items():
        if 'environment' in job:
            bad.append(f'{rel}: job `{name}` names an environment; no job of the public train holds a protected secret')
        if 'secrets.' in json.dumps(job):
            bad.append(f'{rel}: job `{name}` reads a secret; the train acts with its job token only')
        if name != 'train' and job.get('permissions') is None:
            bad.append(f'{rel}: job `{name}` does not declare its permissions')
        for st in job.get('steps') or []:
            if st.get('uses') and not PINNED.match(st['uses']):
                bad.append(f'{rel}: job `{name}` uses {st["uses"]}, not pinned by a full commit id')
        if job.get('uses') and not PINNED.match(job['uses']):
            bad.append(f'{rel}: job `{name}` calls {job["uses"]}, not a local or pinned workflow')
        if name == 'train':
            continue
        seen, stack = set(), [name]
        while stack:
            cur = stack.pop()
            if cur in seen:
                continue
            seen.add(cur)
            if runs_past_a_refusal(str((jobs.get(cur) or {}).get('if') or '')):
                bad.append(f'{rel}: job `{cur}` on the path of `{name}` runs past a skipped or refused stage')
            stack.extend(needs_of(jobs.get(cur) or {}))
        if 'train' not in seen:
            bad.append(f'{rel}: job `{name}` does not need `train`')
        m = re.fullmatch(r"needs\.train\.outputs\.stage == '(\w+)'", ' '.join(str(job.get('if') or '').split()))
        stage = m.group(1) if m else None
        if stage not in TRAIN_DISPATCHES:
            bad.append(f'{rel}: job `{name}` does not run for exactly one stage of the train')
            continue
        acts = acting_steps(job)
        text = '\n'.join(str(st.get('run') or '') for st in job.get('steps') or [])
        targets = set(re.findall(r'actions/workflows/([\w.-]+\.yml)/dispatches', text))
        if acts and (not targets or targets - TRAIN_DISPATCHES[stage]):
            bad.append(f'{rel}: job `{name}` ({stage}) dispatches {sorted(targets) or acts}, beyond {sorted(TRAIN_DISPATCHES[stage])}')
        if any(not re.search(r'actions/workflows/[\w.-]+\.yml/dispatches', a) for a in acts):
            bad.append(f'{rel}: job `{name}` acts beyond dispatching the next stage: {acts}')
        if 'release.yml' in targets and 'qualify' not in seen:
            bad.append(f'{rel}: job `{name}` requests phase 2 without needing the qualification of the draft')
    if release is not None:
        ota = (release.get('jobs') or {}).get('publish-ota-manifest') or {}
        env = ota.get('environment') or {}
        if "'ota-release-ceremony'" not in str(env.get('name') if isinstance(env, dict) else env) \
                or not str(ota.get('if') or '').startswith("github.event_name == 'workflow_dispatch'"):
            bad.append(f'{rel}: release.yml\'s publishing job is no longer the dispatch-only one behind ota-release-ceremony')
    return bad


def exception_holds(doc, rel):
    if rel == TRAIN:
        return train_exception_holds(doc, rel, yaml.safe_load((ROOT / '.github/workflows/release.yml').read_text()))
    jobs = doc.get('jobs') or {}
    acting = {j for j, v in jobs.items() if acting_steps(v)}
    bad = []
    if rel in SELF_DISPATCH_EXCEPTIONS:
        return self_dispatch_holds(doc, rel)
    if rel in PUSH_BRANCH_EXCEPTIONS:
        for j in sorted(acting):
            for line in '\n'.join(str(st.get('run') or '') for st in jobs[j].get('steps') or []).splitlines():
                if ACTS.search(line) and not line.strip().startswith('git push origin "HEAD:refs/heads/$HEAD_REF"'):
                    bad.append(f'{rel}: job `{j}` acts beyond pushing the pull request branch: {line.strip()}')
        return bad
    if rel.endswith('nightly.yml'):
        has_pubkey_check = False
        has_license_gate = False
        for j, job in sorted(jobs.items()):
            env_val = job.get('environment')
            env_name = env_val.get('name') if isinstance(env_val, dict) else env_val
            if env_name and env_name != NIGHTLY_ALLOWED_ENV:
                bad.append(f'{rel}: job `{j}` declares forbidden environment {env_name!r}; nightly may only use {NIGHTLY_ALLOWED_ENV!r}')
            cond = str(job.get('if') or '')
            for guard in NIGHTLY_REQUIRED_GUARDS:
                if guard not in cond:
                    bad.append(f'{rel}: job `{j}` is missing required public nightly guard {guard!r}')
            if '||' in cond.replace(NIGHTLY_PRIVACY_CLAUSE, ''):
                bad.append(f'{rel}: job `{j}` condition uses `||` outside the schedule privacy guard, which can bypass required public nightly guards')
            job_signs = False
            for st in job.get('steps') or []:
                run = str(st.get('run') or '')
                step_env = st.get('env') or {}
                if 'scripts/check-release-pubkey.sh' in run:
                    has_pubkey_check = True
                if 'scripts/license-gate.py' in run:
                    has_license_gate = True
                if 'sign-manifest' in run or any('NIGHTLY_OTA_PRIV' in str(k) or 'NIGHTLY_OTA_PRIV' in str(v) for k, v in step_env.items()):
                    job_signs = True
                for env_k, env_v in step_env.items():
                    if NIGHTLY_FORBIDDEN_ACTS.search(f'{env_k}={env_v}'):
                        bad.append(f'{rel}: job `{j}` step {st.get("name")!r} references forbidden production signing env {env_k!r}')
                if NIGHTLY_FORBIDDEN_ACTS.search(run):
                    bad.append(f'{rel}: job `{j}` step {st.get("name")!r} performs a production signing/publishing act forbidden in nightly')
                if 'gh release create' in run:
                    for block in re.split(r'(?=\bgh\s+release\s+create\b)', run):
                        if not re.match(r'\bgh\s+release\s+create\b', block):
                            continue
                        if '--prerelease' not in block or '--latest=false' not in block:
                            bad.append(f'{rel}: job `{j}` gh release create must pass both --prerelease and --latest=false')
                for upload_line in re.findall(r'gh\s+release\s+upload\s+([^\n]+)', run):
                    tokens = upload_line.strip().split()
                    if not tokens or tokens[0] != 'nightly':
                        bad.append(f'{rel}: job `{j}` gh release upload may only target the rolling `nightly` tag: {upload_line.strip()}')
                if 'gh release delete' in run or '/git/refs/tags/' in run:
                    if NIGHTLY_TAG_GUARD_FRAGMENT not in run:
                        bad.append(f'{rel}: job `{j}` tag/release cleanup must enforce strict nightly tag regex {NIGHTLY_TAG_GUARD_FRAGMENT}')
            if job_signs and env_name != NIGHTLY_ALLOWED_ENV:
                bad.append(f'{rel}: job `{j}` signs nightly manifests without declaring environment: {NIGHTLY_ALLOWED_ENV}')
        if not has_pubkey_check:
            bad.append(f'{rel}: nightly build must run scripts/check-release-pubkey.sh (fail-closed key anchor check)')
        if not has_license_gate:
            bad.append(f'{rel}: nightly build must run scripts/license-gate.py to enforce license policy and generate third-party NOTICE')
        if not acting:
            bad.append(f'{rel}: expected at least one acting nightly publish/prune job')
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
        for rel in ('.github/workflows/publish-packages.yml',
                    '.github/workflows/docs-site-deploy.yml', '.github/workflows/release.yml',
                    '.github/workflows/nightly.yml', TRAIN):
            doc = yaml.safe_load((ROOT / rel).read_text())
            self.assertTrue(any(acting_steps(j) for j in doc['jobs'].values()), f'{rel}: no acting step seen')

    def test_the_public_release_exception_is_checked(self):
        doc = yaml.safe_load((ROOT / '.github/workflows/release.yml').read_text())
        self.assertEqual(exception_holds(doc, '.github/workflows/release.yml'), [])
        doc['jobs']['goreleaser']['if'] = "github.event_name == 'push'"
        self.assertTrue(exception_holds(doc, '.github/workflows/release.yml'))

    def test_the_public_nightly_exception_is_checked(self):
        raw = (ROOT / '.github/workflows/nightly.yml').read_text()
        doc = yaml.safe_load(raw)
        self.assertEqual(exception_holds(doc, '.github/workflows/nightly.yml'), [])

        # Removing any required guard fails closed.
        for guard in NIGHTLY_REQUIRED_GUARDS:
            mutated = yaml.safe_load(raw)
            mutated['jobs']['publish']['if'] = mutated['jobs']['publish']['if'].replace(guard, 'true')
            self.assertTrue(exception_holds(mutated, '.github/workflows/nightly.yml'), f'missing guard {guard}')

        # Adding a forbidden production environment fails closed.
        for bad_env in ('ota-release-ceremony', 'release-train', 'packages-publish'):
            mutated = yaml.safe_load(raw)
            mutated['jobs']['publish']['environment'] = bad_env
            self.assertTrue(exception_holds(mutated, '.github/workflows/nightly.yml'), f'allowed {bad_env}')

        # Dropping environment: nightly-ota from the signing job fails closed.
        mutated = yaml.safe_load(raw)
        mutated['jobs']['publish'].pop('environment', None)
        self.assertTrue(exception_holds(mutated, '.github/workflows/nightly.yml'))

        # Omitting check-release-pubkey.sh or license-gate.py fails closed.
        for req in ('scripts/check-release-pubkey.sh', 'scripts/license-gate.py'):
            mutated = yaml.safe_load(raw.replace(req, 'true'))
            self.assertTrue(exception_holds(mutated, '.github/workflows/nightly.yml'), f'omitted {req}')

        # Marking nightly as latest or omitting --prerelease fails closed.
        for needle, repl in (('--prerelease', ''), ('--latest=false', '--latest=true')):
            mutated = yaml.safe_load(raw.replace(needle, repl))
            self.assertTrue(exception_holds(mutated, '.github/workflows/nightly.yml'), f'mutated {needle}')

        # Signing with cosign or referencing stable OTA private key in nightly fails closed.
        mutated = yaml.safe_load(raw)
        mutated['jobs']['publish']['steps'].append({'name': 'bad', 'run': 'cosign sign-blob checksums.txt'})
        self.assertTrue(exception_holds(mutated, '.github/workflows/nightly.yml'))
        mutated = yaml.safe_load(raw)
        mutated['jobs']['publish']['steps'][0]['env'] = {'OLIVARES_OTA_PRIVKEY': '${{ secrets.OLIVARES_OTA_PRIVKEY }}'}
        self.assertTrue(exception_holds(mutated, '.github/workflows/nightly.yml'))


class TheTrainException(unittest.TestCase):
    """release-train.yml's exception is structural: each way it could widen turns it red."""

    def setUp(self):
        self.release = yaml.safe_load((ROOT / '.github/workflows/release.yml').read_text())
        self.doc = yaml.safe_load((ROOT / TRAIN).read_text())

    def red(self, mutate):
        doc = copy.deepcopy(self.doc)
        mutate(doc)
        return train_exception_holds(doc, TRAIN, self.release)

    def test_the_train_holds(self):
        self.assertEqual(train_exception_holds(self.doc, TRAIN, self.release), [])

    def test_off_without_the_variable(self):
        self.assertTrue(self.red(lambda d: d['jobs']['train'].update({'if': "github.repository == 'olivaresai/olivares'"})))

    def test_a_push_or_schedule_trigger(self):
        self.assertTrue(self.red(lambda d: d[True].update({'push': {'tags': ['*']}})))
        self.assertTrue(self.red(lambda d: d[True].update({'schedule': [{'cron': '0 1 * * *'}]})))

    def test_following_another_workflow(self):
        self.assertTrue(self.red(lambda d: d[True]['workflow_run'].update({'workflows': ['release', 'ci']})))

    def test_an_acting_job_outside_the_gate(self):
        self.assertTrue(self.red(lambda d: d['jobs']['packages'].pop('needs')))
        self.assertTrue(self.red(lambda d: d['jobs']['packages'].update({'if': "always() && needs.train.outputs.stage == 'packages'"})))

    def test_phase_2_without_the_qualification(self):
        self.assertTrue(self.red(lambda d: d['jobs']['publication'].update({'needs': ['train']})))

    def test_a_dispatch_beyond_its_stage(self):
        def widen(d):
            d['jobs']['verify']['steps'].append({'run': 'gh api -X POST "repos/r/actions/workflows/release.yml/dispatches" -f ref=1.0.0'})
        self.assertTrue(self.red(widen))

    def test_the_documentation_before_the_channels_are_verified(self):
        # The documentation is a «latest» surface: never dispatched beside publish-packages, only in verify.
        def early(d):
            d['jobs']['packages']['steps'].append(
                {'run': 'gh api -X POST "repos/r/actions/workflows/docs-site-deploy.yml/dispatches" -f ref=main'})
        self.assertTrue(self.red(early))
        verify = '\n'.join(str(s.get('run') or '') for s in self.doc['jobs']['verify']['steps'])
        self.assertIn('actions/workflows/docs-site-deploy.yml/dispatches', verify)
        self.assertIn('scripts/release-train.py docs', verify)

    def test_an_act_that_is_not_a_dispatch(self):
        self.assertTrue(self.red(lambda d: d['jobs']['packages']['steps'].append({'run': 'gh release upload 1.0.0 f'})))

    def test_a_protected_secret_or_environment(self):
        self.assertTrue(self.red(lambda d: d['jobs']['packages'].update({'environment': 'protected'})))
        self.assertTrue(self.red(lambda d: d['jobs']['packages']['steps'][1]['env'].update({'X': '${{ secrets.SIGNING_KEY }}'})))

    def test_an_unpinned_action(self):
        self.assertTrue(self.red(lambda d: d['jobs']['draft']['steps'][0].update({'uses': 'actions/checkout@v7'})))

    def test_cancellable_or_parallel_trains(self):
        self.assertTrue(self.red(lambda d: d.update({'concurrency': {'group': 'release-train', 'cancel-in-progress': True}})))

    def test_release_publishing_job_must_stay_behind_the_ceremony(self):
        release = copy.deepcopy(self.release)
        release['jobs']['publish-ota-manifest']['environment'] = {'name': 'other'}
        self.assertTrue(train_exception_holds(self.doc, TRAIN, release))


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

    # Measured in a private repository's run: an authorize job that checks out nothing but inherits the workflow's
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

    def test_a_self_dispatch_exception_allows_only_its_own_dispatch(self):
        rel = '.github/workflows/fixture.yml'
        run = 'sleep 1\ngh workflow run fixture.yml --repo "$GITHUB_REPOSITORY" --ref main -f chain="$NEXT"\n'
        good = {'on': {'push': None}, 'jobs': {
            'work': {'runs-on': 'x', 'steps': [{'run': 'make'}]},
            'clock': {'runs-on': 'x', 'permissions': {'actions': 'write'}, 'steps': [{'run': run}]}}}
        self.assertEqual(self_dispatch_holds(good, rel), [])
        for widen in (lambda d: d['jobs']['clock']['permissions'].update(contents='write'),
                      lambda d: d['jobs']['clock'].update(environment='release'),
                      lambda d: d['jobs']['clock']['steps'].insert(0, {'uses': 'actions/checkout@v4'}),
                      lambda d: d['jobs']['clock']['steps'][0].update(run=run.replace('fixture.yml', 'release.yml')),
                      lambda d: d['jobs']['clock']['steps'][0].update(run=run.replace('--ref main', '--ref "$REF"')),
                      lambda d: d['jobs']['clock']['steps'][0].update(run=run + 'gh release create 1.0.0\n'),
                      lambda d: d['jobs']['work']['steps'][0].update(run='git push origin HEAD:main')):
            mutated = copy.deepcopy(good)
            widen(mutated)
            self.assertTrue(self_dispatch_holds(mutated, rel), mutated)

    def test_each_kind_of_act_is_seen(self):
        for act in ('git push origin refs/tags/1.0.0', 'git -C . tag -a 1.0.0 HEAD -m x', 'gh release upload 1.0.0 f',
                    'git -c credential.helper= -c "credential.helper=$h" push https://x/r.git a:refs/heads/main',
                    'gh workflow run release.yml', 'gh api -X POST repos/o/r/dispatches', 'docker push img',
                    'cosign sign img', 'bash scripts/publish-native-release-packages.sh',
                    'bash scripts/publish-package-repositories.sh --mode promote --apply'):
            self.assertTrue(acting_steps({'steps': [{'run': act}]}), act)
        for quiet in ('git tag -l', 'git tag --points-at HEAD', 'gh release view 1.0.0', 'git fetch origin', 'git log'):
            self.assertFalse(acting_steps({'steps': [{'run': quiet}]}), quiet)


if __name__ == '__main__':
    sys.exit(0 if unittest.main(exit=False, verbosity=1).result.wasSuccessful() else 1)
