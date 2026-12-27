#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""CI owns behavior batteries; release owns artifact facts and its own blocking gates, and waits on no other workflow."""
from pathlib import Path
import re
import shlex
import sys

import yaml

ROOT = Path(__file__).resolve().parents[1]
PRODUCTION = "github.repository == 'olivaresai/olivares'"


def steps(workflow):
    return [step for job in workflow['jobs'].values() for step in job.get('steps', [])]


def commands(body):
    # Inspect command positions, not comments or echo strings naming a battery.
    lexer = shlex.shlex(body.replace('\\\n', ' '), posix=True, punctuation_chars=';&|\n')
    lexer.whitespace = ' \t\r'
    lexer.whitespace_split = True
    command = []
    for token in lexer:
        if all(char in ';|&\n' for char in token):
            if command:
                yield from unwrap(command)
            command = []
        else:
            command.append(token)
    if command:
        yield from unwrap(command)


def unwrap(command):
    while command and (command[0] in ('env', 'command', 'exec', '!', 'if', 'then', 'do', '{')
                       or re.match(r'^[A-Za-z_][A-Za-z0-9_]*=', command[0])):
        command = command[1:]
    if command and command[0] == 'timeout':
        command = command[1:]
        while command and (command[0].startswith('-') or re.fullmatch(r'[0-9.]+[smhd]?', command[0])):
            command = command[1:]
    if command and command[0] in ('bash', 'sh') and '-c' in command:
        index = command.index('-c')
        if index + 1 < len(command):
            yield from commands(command[index + 1])
    elif command:
        yield command


def check(release, ci):
    ci_tasks = {target for workflow in ci for step in steps(workflow)
                for command in commands(step.get('run', '')) if command[0] == 'task'
                for target in command[1:] if not target.startswith('-')}
    errors = []
    for step in steps(release):
        for command in commands(step.get('run', '')):
            if command[:2] == ['go', 'test']:
                errors.append('release must not run go test')
            if command[0] == 'task' and ci_tasks.intersection(command[1:]):
                errors.append('release duplicates a CI task: ' + ' '.join(command))
            args = [arg for arg in command[1:] if not arg.startswith('-')]
            script = args[0] if command[0] in ('bash', 'sh', 'python3') and args else command[0]
            if script.removeprefix('./').startswith('scripts/test-'):
                errors.append('offline release battery belongs in CI: ' + script)
    # The tag waits on no other workflow's evidence (maintainer decision, 2026-12-08): the public pull request's required checks
    # passed on the tagged head, and this workflow's own gates decide. Those gates stay required and blocking.
    for step in steps(release):
        for command in commands(step.get('run', '')):
            script = next((arg for arg in command[1:] if not arg.startswith('-')), '') \
                if command[0] in ('bash', 'sh', 'python3') else command[0]
            if script.removeprefix('./') in ('scripts/require-green-run.sh', 'scripts/race-evidence.py',
                                             'scripts/check-first-hour-evidence.sh'):
                errors.append('the release waits on another workflow\'s evidence: ' + ' '.join(command))
    build = release['jobs']['goreleaser']
    needs = build.get('needs', [])
    for job in ('preflight', 'release-environment-policy', 'vulnerability-gate'):
        if job not in needs:
            errors.append(f'goreleaser does not need {job}')
    if build.get('continue-on-error', False):
        errors.append('goreleaser is advisory')
    vulnerability = release['jobs'].get('vulnerability-gate', {})
    for command in ('bash scripts/govulncheck-gate.sh', 'bash scripts/npm-vuln-gate.sh --release'):
        gate = [s for s in vulnerability.get('steps', []) if s.get('run', '').strip() == command]
        if (len(gate) != 1 or gate[0].get('continue-on-error', False) or 'if' in gate[0]
                or vulnerability.get('continue-on-error', False)):
            errors.append(f'missing or advisory vulnerability gate ({command})')
    policy = release['jobs'].get('release-environment-policy', {})
    tag_policy = [s for s in policy.get('steps', []) if 'scripts/check-release-environment-tag-policy.sh' in s.get('run', '')]
    # Each check runs in the production repository (its only condition) and its exit status stops the job.
    if 'if' in policy or policy.get('continue-on-error', False) or not tag_policy or any(
            s.get('if', PRODUCTION) != PRODUCTION or s.get('continue-on-error', False)
            or s.get('run', '').strip() != 'bash scripts/check-release-environment-tag-policy.sh' for s in tag_policy):
        errors.append('missing or advisory release environment tag policy')
    first_hour = release['jobs'].get('first-hour', {})
    fh_needs = first_hour.get('needs', [])
    fh_steps = [s for s in first_hour.get('steps', []) if s.get('run', '').strip() == 'bash scripts/release-first-hour.sh']
    want_ref = '${{ needs.goreleaser.outputs.image }}@${{ needs.goreleaser.outputs.digest }}'
    if (not first_hour or first_hour.get('continue-on-error', False)
            or not {'preflight', 'goreleaser'} <= set(fh_needs)
            or len(fh_steps) != 1 or fh_steps[0].get('continue-on-error', False) or 'if' in fh_steps[0]
            or (fh_steps[0].get('env') or {}).get('FIRST_HOUR_PREBUILT_IMAGE') != want_ref):
        errors.append('missing or advisory Phase-1 first-hour job on the built image')
    return errors


def main():
    try:
        files = ['release.yml', 'pr-ci.yml']
        workflows = [yaml.safe_load((ROOT / '.github/workflows' / name).read_text()) for name in files]
        errors = check(workflows[0], workflows[1:])
    except (OSError, ValueError, TypeError, KeyError, AttributeError, yaml.YAMLError) as error:
        print('release gate: COULD NOT CHECK: ' + str(error), file=sys.stderr)
        return 2
    for error in errors:
        print('release gate: FAIL: ' + error, file=sys.stderr)
    if not errors:
        print('release gate: PASS — CI owns batteries; release gates block and wait on no other workflow')
    return int(bool(errors))


if __name__ == '__main__':
    sys.exit(main())
