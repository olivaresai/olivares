#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Check artifact consumers before allowing evidence uploads to be non-blocking."""

import fnmatch
from pathlib import Path
import re
import sys

import yaml

# These outputs are delivered to operators, rather than another job in this run.
DELIVERABLES = {
    ('appliance-image.yml', 'appliance-image-artifacts-${{ github.run_id }}-${{ github.run_attempt }}'),
    ('security-feed.yml', 'security-feed'),
    # The producer receipt that candidate-upgrade.sh and the install gate authenticate in a LATER run.
    ('release-candidate.yml', 'community-inventory-${{ needs.build.outputs.tag }}'),
    # The battery's record: which commit every shard checked and how each ended, read after the run without trusting its
    # title; a battery without it has no proof, so its upload blocks.
    ('merge-gate-check.yml', 'battery-record-${{ github.run_attempt }}'),
    # The verified rows of a race run, which race-ledger.yml reads in a LATER run a person dispatches to append them
    # to the race ledger: without the upload nothing can reach the ledger, so it blocks.
    ('race-full.yml', 'race-rows-${{ github.run_id }}-${{ github.run_attempt }}'),
    # The scrubber built from one commit, which the operator downloads by that commit for a later sync of it.
    ('export-scrubber.yml', 'export-scrubber-${{ github.sha }}'),
}
# Downloaded in the same job by the planted-failure leg only, to prove the uploaded copy holds none of the
# secrets file's values; that leg fails by itself when the upload is missing, so the upload stays evidence.
READ_BACK_BY_THE_PLANTED_FAILURE = {
    ('console-first-use.yml', 'console-first-use-${{ github.run_id }}-${{ matrix.run }}'),
}
# Restored by later jobs through needs.<job>.outputs.attempt, which is this run's attempt, so the
# consumer's download name never matches the upload name text: the restore is a gate input.
RESTORED_BY_NEEDS = {
    ('merge-gate-check.yml', 'community-tree-${{ github.run_id }}-${{ github.run_attempt }}'),
    ('merge-gate-check.yml', 'community-test-binaries-${{ github.run_id }}-${{ github.run_attempt }}'),
    ('pr-check.yml', 'dev-test-binaries-${{ github.run_id }}-${{ github.run_attempt }}'),
    ('pr-check.yml', 'community-test-binaries-${{ github.run_id }}-${{ github.run_attempt }}'),
}
# Restored by a reusable workflow this run calls: the release train's draft assets, which every leg of
# installer-matrix.yml (called by release-train.yml's qualify job) installs; without them nothing is qualified.
RESTORED_BY_A_CALLED_WORKFLOW = {
    ('release-train.yml', 'release-train-draft-${{ needs.train.outputs.version }}'),
}
PRESERVE = './.github/actions/ci-evidence'
# What restores an artifact in a later job: the pinned action itself, or the composite that calls it once per runner host
# with the same name and path inputs.
DOWNLOADERS = ('actions/download-artifact@', './.github/actions/download-artifact-cached')
VEHICLE = 'python3 ci-evidence-vehicle/.github/actions/ci-evidence/preserve.py'


def required_upload(workflow: dict, filename: str, name: str) -> bool:
    if (filename, name) in READ_BACK_BY_THE_PLANTED_FAILURE:
        return False
    if (filename, name) in DELIVERABLES or (filename, name) in RESTORED_BY_NEEDS \
            or (filename, name) in RESTORED_BY_A_CALLED_WORKFLOW:
        return True
    for job in workflow['jobs'].values():
        for step in job.get('steps', []):
            if not step.get('uses', '').startswith(DOWNLOADERS):
                continue
            inputs = step.get('with', {})
            target = inputs.get('name')
            if target:
                match = re.fullmatch(r'\$\{\{\s*needs\.([\w-]+)\.outputs\.([\w-]+)\s*\}\}', target)
                if match:
                    producer = workflow['jobs'][match[1]]
                    if 'outputs' not in producer and 'uses' in producer:
                        # The output of a reusable workflow this run calls (release.yml's SLSA generator names its
                        # provenance artifact): that workflow's upload, never one of this file's.
                        continue
                    target = producer['outputs'][match[2]]
                if target == name:
                    return True
                if target and '${{' in target and fnmatch.fnmatchcase(name, re.sub(r'\$\{\{.*?\}\}', '*', target)):
                    # gate-${{ matrix.route }} restores gate-deb, gate-rpm and gate-container
                    return True
            elif fnmatch.fnmatchcase(name, inputs.get('pattern', '*')):
                return True
    return False


def helper_available(steps: list[dict], action: str) -> bool:
    path = 'ci-evidence-vehicle' if action == VEHICLE else ''
    for step in steps:
        if not step.get('uses', '').startswith('actions/checkout@'):
            continue
        inputs = step.get('with', {})
        if inputs.get('path', '').rstrip('/') != path:
            continue
        if inputs.get('ref') not in (None, '${{ github.sha }}', '${{ github.workflow_sha }}',
                                     '${{ github.event.pull_request.head.sha }}',
                                     '${{ github.event.pull_request.head.sha || github.sha }}'):
            continue
        sparse = inputs.get('sparse-checkout')
        if sparse and '.github/actions/ci-evidence' not in sparse.splitlines():
            continue
        return True
    return False


def check(workflow: dict, filename: str) -> list[str]:
    errors = []
    for job, config in workflow['jobs'].items():
        steps = config.get('steps', [])
        for index, step in enumerate(steps):
            if not step.get('uses', '').startswith('actions/upload-artifact@'):
                continue
            label = f"{filename}:{job}:{step['with']['name']}"
            if required_upload(workflow, filename, step['with']['name']):
                if step.get('continue-on-error') is True:
                    errors.append(f'{label}: required payload upload must remain blocking')
                continue
            if step.get('continue-on-error') is not True:
                errors.append(f'{label}: evidence upload needs continue-on-error: true')
            if 'always()' not in step.get('if', ''):
                errors.append(f'{label}: evidence upload needs if: always()')
            previous = steps[index - 1] if index else {}
            transport = previous.get('uses', previous.get('run', ''))
            copied = (previous.get('with') if transport == PRESERVE else
                      {key: previous.get('env', {}).get(env)
                       for key, env in (('name', 'EVIDENCE_NAME'), ('path', 'EVIDENCE_PATHS'))})
            conditions = (step.get('if'), f"{step.get('if')} && runner.environment == 'self-hosted'")
            if (transport not in (PRESERVE, VEHICLE) or
                    previous.get('continue-on-error') is not True or
                    previous.get('if') not in conditions or
                    copied != {k: step['with'][k] for k in ('name', 'path')}):
                errors.append(f'{label}: preserve the same evidence before upload, with the same condition')
            if not helper_available(steps[:index - 1], transport):
                errors.append(f'{label}: evidence helper must be checked out from the workflow revision')
    return errors


def main() -> int:
    directory = Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).resolve().parent.parent / '.github/workflows'
    paths = sorted([*directory.glob('*.yml'), *directory.glob('*.yaml')])
    if not paths:
        print(f'ci-evidence: cannot check: no workflows in {directory}', file=sys.stderr)
        return 2
    try:
        errors = [error for path in paths
                  for error in check(yaml.safe_load(path.read_text()), path.name)]
    except (OSError, yaml.YAMLError, KeyError, TypeError, AttributeError) as error:
        print(f'ci-evidence: cannot check: {error}', file=sys.stderr)
        return 2
    if errors:
        print('\n'.join(errors), file=sys.stderr)
        return 1
    print(f'ci-evidence: PASS ({len(paths)} workflows; evidence non-blocking, required payloads blocking)')
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
