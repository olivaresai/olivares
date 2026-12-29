#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Exercise the actual orchestration with fake external tools, never a daemon."""
import fcntl
import hashlib
from http.server import ThreadingHTTPServer
import importlib.util
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import threading
import unittest
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
# One call takes seconds; the limit only ends one that hangs, also on a machine that is busy with other jobs.
CALL_LIMIT = 180
# The locked harness: the script's pinned browser image must carry this version.
HARNESS = re.search(r"^  '@playwright/test@([0-9.]+)':", (ROOT / 'web/pnpm-lock.yaml').read_text(), re.M)[1]
TOOL = r'''#!/usr/bin/env python3
import hashlib, json, os, pathlib, sys
args = sys.argv[1:]
name = pathlib.Path(sys.argv[0]).name
case = os.environ.get('CASE', '')
binary = b'canonical release binary'
with pathlib.Path(os.environ['RUNNER_TEMP'], 'calls.jsonl').open('a') as calls:
    calls.write(json.dumps([name, *args]) + '\n')
if name == 'goreleaser':
    assert args[:1] == ['build'] and '--snapshot' in args and '--single-target' in args
    assert args[args.index('--id') + 1] == 'olivares'
    config = pathlib.Path(args[args.index('--config') + 1]).read_text()
    # goreleaser rejects a second top-level key: exactly one snapshot section, and the
    # canonical config differs from it in that section's version_template line alone.
    original = pathlib.Path('.goreleaser.yaml').read_text().splitlines()
    lines = config.splitlines()
    assert lines.count('snapshot:') == 1 and len(lines) == len(original)
    changed = [i for i, (a, b) in enumerate(zip(original, lines)) if a != b]
    assert changed == [lines.index('snapshot:') + 1]
    assert lines[changed[0]] == "  version_template: '{{ .Env.FIRST_HOUR_VERSION }}'"
    pathlib.Path(args[args.index('--output') + 1]).write_bytes(binary)
    # The real before hook (license-gate.py --notice) writes the release notice.
    pathlib.Path('.license-notices').mkdir()
    pathlib.Path('.license-notices/NOTICE-community').write_text('generated notice')
elif name == 'pnpm':
    pathlib.Path(os.environ['RUNNER_TEMP'], 'browser-ran').touch()
    pathlib.Path(os.environ['RUNNER_TEMP'], 'base-url').write_text(os.environ['PLAYWRIGHT_BASE_URL'])
    if case == 'browser': sys.exit(7)
elif name == 'docker':
    if args[0] == 'info':
        print('[' + os.environ['FAKE_APPARMOR'] + 'name=seccomp,profile=builtin]')
    elif args[0] == 'create':
        assert args[args.index('--name') + 1] == 'first-hour-123-1-browser'
        assert args[args.index('--network') + 1] == 'container:container'
        assert '--privileged' not in args and '--ipc=host' not in args
    elif args[0] == 'start':
        assert args == ['start', '--attach', 'first-hour-123-1-browser']
        creates = [json.loads(line) for line in pathlib.Path(os.environ['RUNNER_TEMP'], 'calls.jsonl').read_text().splitlines()
                   if json.loads(line)[:2] == ['docker', 'create']]
        envs = dict(arg.split('=', 1) for i, arg in enumerate(creates[0]) if i and creates[0][i-1] == '--env')
        pathlib.Path(os.environ['RUNNER_TEMP'], 'browser-ran').touch()
        pathlib.Path(os.environ['RUNNER_TEMP'], 'base-url').write_text(envs['PLAYWRIGHT_BASE_URL'])
        assert envs['PLAYWRIGHT_SETUP_TOKEN_FILE'] == '/run/first-hour/setup-token'
        assert envs['FIRST_HOUR_SECRETS_FILE'] == '/run/first-hour/browser-secrets.json'
        assert envs['FIRST_HOUR_ADMIN_FILE'] == '/run/first-hour/administrator.json'
        # The accessibility pass runs after the journey, with the administrator it created.
        assert creates[0][-3:] == ['first-hour.spec.ts', 'release-a11y.spec.ts', '--workers=1']
        assert envs['FIRST_HOUR_ARTIFACTS'] == '/artifacts'
        if case == 'browser': sys.exit(7)
        if case == 'browser-interrupted':
            import signal
            os.kill(os.getppid(), signal.SIGTERM)
            sys.exit(143)
    elif args[0] == 'rm' and case == 'browser-rm':
        sys.exit('browser cleanup failed')
    elif args[0] == 'build':
        if pathlib.Path(args[-1]).name == 'decoy':
            assert pathlib.Path(args[-1], 'Dockerfile').read_text().startswith('FROM scratch\n')
        else:
            assert pathlib.Path(args[-1], 'olivares').read_bytes() == binary
            assert pathlib.Path(args[-1], '.license-notices/NOTICE-community').read_text() == 'generated notice'
    elif args[0] == 'pull':
        if case == 'pull':
            sys.exit('pull failed')
        if case == 'pull-retry':
            pulls = [json.loads(line) for line in pathlib.Path(os.environ['RUNNER_TEMP'], 'calls.jsonl').read_text().splitlines()
                     if json.loads(line)[:2] == ['docker', 'pull'] and json.loads(line)[-1] == args[-1]]
            if len(pulls) == 1:
                sys.exit('transient registry error')
    elif args[0] == 'tag':
        pass
    elif args[:2] == ['image', 'rm'] and case == 'rm-busy':
        sys.exit('image is in use')
    elif args[:2] == ['image', 'rm'] and case == 'latest-in-use' and any(a.endswith(':latest') for a in args):
        # Another workload's container runs the official :latest on the shared daemon.
        sys.exit('Error response from daemon: conflict: unable to delete olivaresai/olivares:latest (must be forced)')
    elif args[:4] == ['run', '--rm', '--entrypoint', 'cat'] and args[5:] == ['/usr/share/olivares/olivares-sessions.conf']:
        print('profile olivares-sessions (the candidate image\'s)')
    elif args[0] == 'compose':
        if 'up' in args:
            pathlib.Path(os.environ['RUNNER_TEMP'], 'apparmor-selected').write_text(
                os.environ.get('OLIVARES_APPARMOR_PROFILE', '<unset>'))
        if 'ps' in args: print('container')
        if 'config' in args:
            print(json.dumps(dict(services=dict(olivares=dict(ports=[dict(
                mode='ingress', host_ip='0.0.0.0' if case == 'config-public' else '127.0.0.1',
                target=8443, protocol='tcp')])))))
        if 'config' not in args and 'port' in args: print('0.0.0.0:49153' if case == 'port-public' else '127.0.0.1:49153')
        if 'logs' in args:
            if case == 'logs' and '--timestamps' in args: sys.exit('log collection failed')
            # The final collection succeeds and holds nothing: no 500 in it proves nothing.
            if case == 'engine-log-empty' and '--timestamps' in args: sys.exit(0)
            # The final collection succeeds and the sanitized artifact cannot be written or read.
            if case == 'engine-log-missing' and '--timestamps' in args:
                pathlib.Path(os.environ['RUNNER_TEMP'], 'first-hour-artifacts-candidate', 'engine.log').mkdir(parents=True)
            if case != 'setup-banner': print('FIRST-BOOT SETUP')
            print('setup token: olst_TESTONLY')
            print('========================')
            print('api_' + 'key="test-only-key-material" Authorization: ' + 'Bearer test-only-bearer')
            if pathlib.Path(os.environ['RUNNER_TEMP'], 'browser-ran').exists():
                print('late engine warning: provider request stalled')
                # A read the console abandoned is answered 408 and is not a fault.
                print('level=INFO msg="api request" method=GET path=/v1/m/sessions/runs/r1/attach status=408 dur_ms=3')
                if case == 'engine-500':
                    print('level=INFO msg="api request" method=GET path=/v1/m/sessions/runs/r1/queue status=500 dur_ms=3')
    elif args[0] == 'port':
        print('8443/tcp -> ' + ('0.0.0.0' if case == 'bind-all' else '127.0.0.1') + ':49153')
    elif args[0] == 'inspect':
        print('sha256:stale' if case == 'image' else 'sha256:candidate')
    elif args[:2] == ['image', 'inspect'] and args[-1].startswith('mcr.microsoft.com/playwright:'):
        # Always absent before pull so docker_pull_retry is exercised on every run.
        sys.exit('no such image')
    elif args[:2] == ['image', 'inspect'] and 'RepoDigests' in ' '.join(args):
        if case == 'prebuilt-digest-mismatch':
            print('ghcr.io/olivaresai/olivares@sha256:' + 'f' * 64)
        else:
            print(args[-1])
    elif args[:2] == ['image', 'inspect'] and '@sha256:' in args[-1]:
        print('sha256:prebuilt-other' if case == 'prebuilt-id-mismatch' else 'sha256:candidate')
    elif args[:2] == ['image', 'inspect'] and args[-1].endswith(':latest'):
        history = [json.loads(line) for line in pathlib.Path(os.environ['RUNNER_TEMP'], 'calls.jsonl').read_text().splitlines()]
        decoy_built = any(c[:3] == ['docker', 'build', '-t'] and c[3] == args[-1] for c in history)
        if decoy_built:
            print('sha256:decoy')
        elif case == 'latest-in-use':
            print('sha256:official')
        elif case == 'foreign-tags':
            print('sha256:foreign')
        else:
            sys.exit('no such image')
    elif args[:2] == ['image', 'inspect']:
        # Before the build or tag the candidate tag is absent, unless another workload owns it.
        history = [json.loads(line) for line in pathlib.Path(os.environ['RUNNER_TEMP'], 'calls.jsonl').read_text().splitlines()]
        ready = any((c[:3] == ['docker', 'build', '-t'] and c[3] == args[-1])
                    or (c[:2] == ['docker', 'tag'] and c[3] == args[-1])
                    for c in history)
        if not ready and case != 'foreign-tags': sys.exit('no such image')
        print('sha256:candidate' if ready else 'sha256:foreign')
    elif args[0] == 'cp':
        assert args[1] == 'container:/usr/local/bin/olivares'
        if case == 'copy':
            sys.exit('engine copy failed')
        pathlib.Path(args[2]).write_bytes(b'wrong' if case == 'hash' else binary)
    elif args[0] == 'exec':
        if args[2] != '/usr/local/bin/olivares':
            print('OCI runtime exec failed: executable file not found in $PATH', file=sys.stderr)
            sys.exit(127)
        if args[3:6] == ['agent', 'tool', 'detect']:
            assert args[6] == '--driver' and args[8:] == ['--output', 'json']
            if case == 'detect':
                sys.exit('tool detection failed')
            print(json.dumps([{'path': '/usr/bin/codex'}] if args[7] == 'codex' else []))
        elif 'version' in args:
            import base64
            fp = lambda key: 'release/' + hashlib.sha256(base64.b64decode(os.environ[key])).hexdigest()[:8]
            print(json.dumps(dict(version='0.0.0' if case == 'version' else os.environ['EXPECTED_VERSION'],
                commit='bad' if case == 'commit' else '1111111',
                license_key='dev/' + '0' * 8 if case == 'key' else fp('OLIVARES_LICENSE_PUBKEY'),
                ota_key=fp('OLIVARES_OTA_PUBKEY'))))
        else:
            raise AssertionError(args)
elif name == 'apparmor_parser':
    pass
elif name == 'git':
    if 'rev-parse' in args: print('1' * 40)
    if 'status' in args and case == 'dirty': print(' M scripts/release-first-hour.sh')
else:
    if name == 'sudo':
        # A runner whose sudo asks for a password, as on our own pool: sudo answers 1
        # with or without -n, before it runs anything.
        if case in ('sudo-password', 'apparmor-sudo'):
            sys.exit('sudo: a password is required')
        if args[:1] == ['-n']:
            os.execvp(args[1], args[1:])
        command = args.index('env')
        os.execvp(args[command], args[command:])
    raise AssertionError(name)
'''


# Stands in for scripts/session-journey-smoke.sh: records its arguments and the bytes of the
# binary it was handed, and fails the way a session ended by a long output line does.
CHAT_LEG = r'''#!/usr/bin/env bash
python3 - "$0" "$@" <<'PY'
import json, os, pathlib, sys, tempfile
args = sys.argv[2:]
binary_dir = pathlib.Path(args[1]).resolve().parent
script = pathlib.Path(sys.argv[1]).resolve()
assert script == binary_dir / 'scripts/session-journey-smoke.sh', script
assert (binary_dir / 'scripts/install-service.sh').is_file()
assert binary_dir.stat().st_mode & 0o7777 == 0o755, 'executable directory must not be writable by nobody'
assert (binary_dir / 'scripts').stat().st_mode & 0o022 == 0, 'scripts must not be replaceable by nobody'
assert pathlib.Path(os.environ['TMPDIR']) == binary_dir / 'tmp'
assert (binary_dir / 'tmp').stat().st_mode & 0o7777 == 0o1777
with tempfile.TemporaryDirectory(dir=os.environ['TMPDIR']) as scratch:
    pathlib.Path(scratch, 'write-probe').write_text('writable scratch')
with pathlib.Path(os.environ['RUNNER_TEMP'], 'calls.jsonl').open('a') as calls:
    calls.write(json.dumps(['session-journey', *args, pathlib.Path(args[1]).read_bytes().decode()]) + '\n')
if os.environ.get('CASE') == 'chat':
    sys.exit('session-journey: FAIL at large output: the session ended before its answer')
PY
'''


def console_words() -> dict[str, str]:
    """The console's own English strings the browser specs click (run-actions.tsx and the Sessions
    list read these keys), so a rename in the console moves the pins below with it instead of
    leaving them on words no page shows."""
    sessions = json.loads((ROOT / 'web/src/features/sessions/i18n/en.json').read_text())
    settings = json.loads((ROOT / 'web/src/lib/i18n/locales/en/settings.json').read_text())
    return {
        'end': sessions['card']['actions']['end'],
        'resume': sessions['card']['actions']['resume'],
        'title': settings['stopConfirm']['title'],
        'confirm': settings['stopConfirm']['confirm'],
        'show_finished': sessions['list']['showFinished'],
    }


def flat_source(source: str) -> str:
    """A chained call and a one-line call are the same step: collapse whitespace, then drop the
    space a line break leaves before a chained `.`."""
    return re.sub(r' \.', '.', ' '.join(source.split()))


def role(kind: str, name: str) -> str:
    return f".getByRole('{kind}', {{ name: '{name}', exact: true }})"


def end_before_resume_gap(source: str, words: dict[str, str]) -> str | None:
    """Why a session journey does not stop its session through the confirmation dialog before
    it resumes it, or None when it does: the end button alone never ends (the fresh-install
    preference opens a dialog), and a resume that follows no confirmed stop proves nothing.
    Both are items of the session's menu, where the console's bar has them."""
    end, resume, title, confirm = words['end'], words['resume'], words['title'], words['confirm']
    flat = flat_source(source)
    start = flat.find(f"await page{role('menuitem', end)}.click(")
    if start < 0:
        return f'the journey never clicks {end!r}, so it never stops its session before {resume!r}'
    back = flat.find(role('menuitem', resume), start)
    if back < 0:
        return f'the journey never reaches {resume!r} after it clicks {end!r}'
    if f"await page{role('dialog', title)}{role('button', confirm)}.click()" not in flat[start:back]:
        return f'the {title!r} confirmation must be clicked between {end!r} and {resume!r}'
    return None


def finished_session_opened_gap(source: str, words: dict[str, str]) -> str | None:
    """Why the release accessibility pass cannot open a session the first-hour journey left
    from the Sessions list, or None when it can. Those sessions have answered their turn by
    then, so they are Done, and the list hides a finished session until its foot's Show
    finished box is checked: the pass checks it, as a person does, before it clicks a row."""
    flat = flat_source(source)
    start = flat.find("'session-open',")
    if start < 0:
        return "the pass has no 'session-open' page"
    row = flat.find(".getByTestId('rail-row-name')", start)
    if row < 0:
        return "the 'session-open' page opens no row of the Sessions list"
    box = f"await page.getByTestId('rail-footer'){role('checkbox', words['show_finished'])}.check()"
    if box not in flat[start:row]:
        return (f"the {words['show_finished']!r} box must be checked before 'session-open' clicks a row: "
                'the first-hour sessions are finished, and the list hides them until it is')
    return None


# What the release script reads from the tree, copied into each case's root: files at the root by name, and
# directories whole. A file under one of those directories comes with it and is never named again: copied by
# name before its directory exists, it fails every case.
FIXTURE_FILES = ['.goreleaser.yaml', 'LICENSE', 'NOTICE', 'LICENSING.md', 'DISCLAIMER.md']
FIXTURE_TREES = ['LICENSES', 'packaging/container', 'deploy/seccomp', 'deploy/apparmor', 'modules/documents']


def fixture_problems(files: list[str], trees: list[str]) -> list[str]:
    problems = [f'{name} is not in the tree' for name in files + trees if not (ROOT / name).exists()]
    problems += [f'{name} is under {tree}, which is copied whole'
                 for name in files for tree in trees if Path(name).is_relative_to(tree)]
    return problems


class ReleaseFirstHourTest(unittest.TestCase):
    def test_the_fixture_names_each_path_once_and_every_one_is_in_the_tree(self) -> None:
        self.assertEqual(fixture_problems(FIXTURE_FILES, FIXTURE_TREES), [])
        # Red controls: a file named under a directory copied whole, and a path that is not in the tree.
        self.assertEqual(fixture_problems(['packaging/container/Dockerfile.release'], ['packaging/container']),
                         ['packaging/container/Dockerfile.release is under packaging/container, which is copied whole'])
        self.assertEqual(fixture_problems(['Dockerfile.release'], []), ['Dockerfile.release is not in the tree'])

    def prepare(self, tmp: str, case: str, candidate: str = '1.0.0', latest: str = '0.9',
                previous: str = '0.8', **overrides: str | None) -> tuple[Path, dict[str, str]]:
        # A private lock and no ambient overrides: a real run holding the host's lock must not
        # decide these cases.
        root = Path(tmp)
        (root / 'scripts').mkdir()
        (root / 'scripts/lib').mkdir()
        shutil.copy(ROOT / 'scripts/lib/git-env.sh', root / 'scripts/lib')
        shutil.copy(ROOT / 'scripts/release-first-hour.sh', root / 'scripts')
        shutil.copy(ROOT / 'scripts/assemble-runtime-context.sh', root / 'scripts')
        shutil.copy(ROOT / 'scripts/sanitize-first-hour.py', root / 'scripts')
        shutil.copy(ROOT / 'scripts/install-service.sh', root / 'scripts')
        # The chat leg is its own script, tested on a real engine elsewhere; here only what the
        # orchestration hands it: the verified candidate binary, and a failure that stops the run.
        journey = root / 'scripts/session-journey-smoke.sh'
        journey.write_text(CHAT_LEG)
        journey.chmod(0o755)
        shutil.copytree(ROOT / 'scripts/userspace', root / 'scripts/userspace')
        for name in FIXTURE_FILES:
            shutil.copy(ROOT / name, root / name)
        for name in FIXTURE_TREES:
            shutil.copytree(ROOT / name, root / name)
        package = root / 'web/node_modules/@playwright/test/package.json'
        package.parent.mkdir(parents=True)
        package.write_text(json.dumps({'version': '1.62.0' if case == 'browser-version' else HARNESS}))
        (root / 'RELEASE-VERSION').write_text(candidate + '\n')
        bindir = root / 'bin'
        bindir.mkdir()
        # Any release metadata lookup would reintroduce the obsolete predecessor dependency.
        (bindir / 'sitecustomize.py').write_text("import urllib.request\ndef urlopen(*args, **kwargs):\n    raise AssertionError('first-hour must not require a published predecessor')\nurllib.request.urlopen = urlopen\n")
        for name in ['docker', 'pnpm', 'goreleaser', 'git', 'sudo', 'apparmor_parser']:
            tool = bindir / name
            tool.write_text(TOOL)
            tool.chmod(0o755)
        env = dict(os.environ, PATH=f'{bindir}:{os.environ["PATH"]}',
                   GITHUB_ACTIONS='true', RUNNER_ENVIRONMENT='github-hosted',
                   RUNNER_TEMP=tmp, GITHUB_RUN_ID='123', GITHUB_RUN_ATTEMPT='1',
                   GITHUB_SHA='1' * 40, CASE=case, PYTHONPATH=str(bindir),
                   CANDIDATE=candidate, LATEST=latest, PREVIOUS=previous,
                   EXPECTED_VERSION=candidate,
                   FIRST_HOUR_PULL_DELAY='0',
                   OLIVARES_LICENSE_PUBKEY='AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=',
                   OLIVARES_OTA_PUBKEY='AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI=')
        env['FIRST_HOUR_LOCK'] = f'{tmp}/lock'
        # A Docker that uses no AppArmor, unless a case says otherwise; never the host's own AppArmor
        # files.
        env['FAKE_APPARMOR'] = ''
        env['FIRST_HOUR_APPARMOR_PROFILE'] = f'{tmp}/apparmor.d/olivares-sessions'
        (root / 'apparmor.d').mkdir()
        # The host leg's engine directory and the kernel's user namespace switch: a host that does not
        # restrict, unless a case says otherwise; never the host's own /opt or /proc.
        env['FIRST_HOUR_ENGINE_ROOT'] = f'{tmp}/opt'
        (root / 'opt').mkdir()
        env['FIRST_HOUR_USERNS_SWITCH'] = f'{tmp}/userns-switch'
        (root / 'userns-switch').write_text('0\n')
        for key, value in overrides.items():
            if value is None:
                env.pop(key)
            else:
                env[key] = value
        return root, env

    def run_case(self, case: str, expected: int, candidate: str = '1.0.0', latest: str = '0.9',
                 previous: str = '0.8', message: str = '', **overrides: str | None) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root, env = self.prepare(tmp, case, candidate, latest, previous, **overrides)
            result = subprocess.run(['bash', str(root / 'scripts/release-first-hour.sh')],
                                    env=env, capture_output=True, text=True, timeout=CALL_LIMIT)
            self.assertEqual(result.returncode, expected, result.stdout + result.stderr)
            self.assertIn(message, result.stderr)
            self.assertEqual((root / 'browser-ran').exists(), expected == 0 or case in ['browser', 'logs', 'rm-busy', 'browser-rm', 'browser-interrupted', 'engine-500', 'engine-log-empty', 'engine-log-missing'])
            self.assertEqual(list(root.glob('first-hour.*')), [])
            artifacts = root / 'first-hour-artifacts-candidate'
            if case not in ['logs', 'engine-log-missing'] and not case.startswith('releases-'):
                log = (artifacts / 'engine.log').read_text()
                self.assertNotIn('olst_TESTONLY', log)
                self.assertNotIn('test-only-key-material', log)
                self.assertNotIn('test-only-bearer', log)
                if (root / 'browser-ran').exists() and case != 'engine-log-empty':
                    self.assertIn('late engine warning: provider request stalled', log)
            if expected and case not in ['apparmor-sudo', 'copy', 'detect', 'browser', 'logs', 'setup-banner', 'pull', 'port-public', 'dirty', 'rm-busy', 'config-public', 'bind-all', 'browser-version', 'browser-rm', 'browser-interrupted', 'chat', 'engine-500', 'engine-log-empty', 'engine-log-missing', 'prebuilt-digest-mismatch'] and not case.startswith('releases-'):
                self.assertIn('O1 J1-release-container: FAIL', result.stdout)
                self.assertIn('O7 J7-release-container: FAIL', result.stdout)
            image = 'docker.io/olivaresai/olivares:'
            calls_file = root / 'calls.jsonl'
            calls = [json.loads(line) for line in calls_file.read_text().splitlines()] if calls_file.exists() else []
            # External Docker Hub :latest pulls are never performed.
            self.assertNotIn(['docker', 'pull', image + 'latest'], calls)
            # The chat leg runs once, on the verified candidate bytes, only when the identity held,
            # and before the browser; a failure of it stops the run there.
            chat = [i for i, call in enumerate(calls) if call[0] == 'session-journey']
            self.assertLessEqual(len(chat), 1)
            if (root / 'browser-ran').exists() or case == 'chat':
                self.assertEqual(len(chat), 1, 'the browser never runs without the chat leg before it')
            if 'release-container: FAIL' in result.stdout:
                self.assertEqual(chat, [], 'drifted bytes are not chatted with')
            if chat:
                *args, binary = calls[chat[0]][1:]
                self.assertEqual([args[0], *args[2:]], ['--binary', '--label', 'release-candidate', '--large-output'])
                self.assertRegex(args[1], r'/olivares-first-hour-nobody\.[^/]+/olivares$')
                for source in ['scripts/release-first-hour.sh', '.github/workflows/pr-ci.yml']:
                    text = (ROOT / source).read_text()
                    self.assertNotIn('chmod 0777 "$nobody_dir"', text)
                    self.assertIn('chmod 0755 "$nobody_dir"', text)
                    self.assertIn('chmod 1777 "$nobody_dir/tmp"', text)
                    self.assertIn('TMPDIR="$nobody_dir/tmp"', text)
                self.assertEqual(binary, 'canonical release binary')
                as_nobody = any(call[:6] == ['sudo', '-u', 'nobody', 'env', '-u', 'XDG_RUNTIME_DIR'] for call in calls)
                self.assertEqual(as_nobody, case != 'sudo-password')
                self.assertLess(next(i for i, call in enumerate(calls) if call[:2] == ['docker', 'cp']), chat[0])
                self.assertFalse(any(call[:2] == ['docker', 'create'] for call in calls[:chat[0]]))
            # Only the tags this run created are removed, after containers are gone and on any outcome.
            decoy_built = any(call[:3] == ['docker', 'build', '-t'] and call[3] == image + 'latest' for call in calls)
            candidate_owned = (any(call[:3] == ['docker', 'build', '-t'] and call[3] == image + candidate for call in calls)
                               or any(call[:2] == ['docker', 'tag'] and call[3] == image + candidate for call in calls))
            removals = [i for i, call in enumerate(calls) if call[:3] == ['docker', 'image', 'rm']]
            owned = [image + candidate] * candidate_owned + [image + 'latest'] * decoy_built
            self.assertEqual([sorted(calls[i][3:]) for i in removals], [sorted(owned)] if owned else [])
            # After the run's containers are gone, so a tag in use is a failure, not a forced removal.
            downs = [i for i, call in enumerate(calls) if call[:2] == ['docker', 'compose'] and 'down' in call]
            if removals:
                self.assertTrue(downs and max(downs) < removals[0])
            if (root / 'browser-ran').exists():
                browser_rm = calls.index(['docker', 'rm', '--force', 'first-hour-123-1-browser'])
                log_capture = next(i for i, call in enumerate(calls)
                                   if 'logs' in call and '--timestamps' in call)
                self.assertLess(browser_rm, log_capture, 'stop Chromium before reading its secrets')
                self.assertLess(browser_rm, min(downs), 'stop Chromium before the engine namespace')
            if not expected:
                # Every Compose call layers the run-private names and ports over the README file.
                layers = '-f deploy/compose/docker-compose.yml -f deploy/compose/docker-compose.first-hour.ci.yml'
                compose_calls = [call for call in calls if call[:2] == ['docker', 'compose']]
                self.assertTrue(compose_calls)
                for call in compose_calls:
                    self.assertIn(layers, ' '.join(call))
                # Host publication remains checked, while Chromium uses the engine's loopback.
                self.assertEqual((root / 'base-url').read_text(), 'https://127.0.0.1:8443')
                self.assertTrue(any(call[-3:] == ['port', 'olivares', '8443'] for call in compose_calls))
                if case == 'foreign-tags':
                    # The candidate tag another workload owned goes back to its image, after removal;
                    # a pre-existing distinct :latest is never touched at all.
                    back = calls.index(['docker', 'tag', 'sha256:foreign', image + candidate])
                    self.assertTrue(back > removals[0])
                    self.assertFalse(decoy_built)
                elif case != 'latest-in-use':
                    self.assertTrue(decoy_built, 'local decoy :latest must be built when absent')
                self.assertFalse((root / 'release-api-called').exists())
                artifacts = root / 'first-hour-artifacts-candidate'
                self.assertEqual((artifacts / 'engine-sha256.txt').read_text().split()[0],
                                 hashlib.sha256(b'canonical release binary').hexdigest())
                self.assertEqual((artifacts / 'tools-before-setup.txt').read_text(),
                                 'claude: absent\ncodex: present\nopencode: absent\n')

    def test_release_image_needs_no_probe_utilities(self) -> None:
        self.run_case('', 0)

    def apparmor_run(self, host_profile: str | None) -> tuple[subprocess.CompletedProcess[str], Path, list[list[str]]]:
        """A run on a host whose Docker uses AppArmor (deploy/compose/README.md: load the
        image's session profile and select it before up), with or without a profile of its own."""
        tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, tmp)
        root, env = self.prepare(tmp, '')
        env['FAKE_APPARMOR'] = 'name=apparmor '
        profile = Path(env['FIRST_HOUR_APPARMOR_PROFILE'])
        if host_profile is not None:
            profile.write_text(host_profile)
        result = subprocess.run(['bash', str(root / 'scripts/release-first-hour.sh')],
                                env=env, capture_output=True, text=True, timeout=CALL_LIMIT)
        calls = [json.loads(line) for line in (root / 'calls.jsonl').read_text().splitlines()]
        return result, profile, calls

    def test_a_host_whose_docker_uses_apparmor_runs_the_candidates_session_profile(self) -> None:
        result, profile, calls = self.apparmor_run(None)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        root = profile.parents[1]
        # Compose started the engine under the profile, loaded from the candidate image before up.
        self.assertEqual((root / 'apparmor-selected').read_text(), 'olivares-sessions')
        up = next(i for i, call in enumerate(calls) if call[:2] == ['docker', 'compose'] and 'up' in call)
        load = calls.index(['apparmor_parser', '-r', str(profile)])
        self.assertLess(load, up)
        self.assertIn(['docker', 'run', '--rm', '--entrypoint', 'cat', 'docker.io/olivaresai/olivares:1.0.0',
                       '/usr/share/olivares/olivares-sessions.conf'], calls[:load])
        # The host had none: after the containers are gone it is unloaded and removed.
        down = max(i for i, call in enumerate(calls) if call[:2] == ['docker', 'compose'] and 'down' in call)
        self.assertLess(down, calls.index(['apparmor_parser', '-R', str(profile)]))
        self.assertFalse(profile.exists())

    def test_the_hosts_own_session_profile_is_put_back(self) -> None:
        result, profile, calls = self.apparmor_run('profile olivares-sessions (the host\'s)\n')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual((profile.parents[1] / 'apparmor-selected').read_text(), 'olivares-sessions')
        self.assertEqual(profile.read_text(), 'profile olivares-sessions (the host\'s)\n')
        reloads = [i for i, call in enumerate(calls) if call == ['apparmor_parser', '-r', str(profile)]]
        down = max(i for i, call in enumerate(calls) if call[:2] == ['docker', 'compose'] and 'down' in call)
        self.assertEqual(len(reloads), 2)
        self.assertLess(down, reloads[1])
        self.assertNotIn(['apparmor_parser', '-R', str(profile)], calls)

    def run_without_sudo(self, host_profile: str | None) -> tuple[subprocess.CompletedProcess[str], Path, Path]:
        tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, tmp)
        root, env = self.prepare(tmp, 'apparmor-sudo')
        env['FAKE_APPARMOR'] = 'name=apparmor '
        profile = Path(env['FIRST_HOUR_APPARMOR_PROFILE'])
        if host_profile is not None:
            profile.write_text(host_profile)
        result = subprocess.run(['bash', str(root / 'scripts/release-first-hour.sh')],
                                env=env, capture_output=True, text=True, timeout=CALL_LIMIT)
        return result, root, profile

    def test_a_host_whose_docker_uses_apparmor_without_sudo_or_a_profile_stops_before_up(self) -> None:
        result, root, _ = self.run_without_sudo(None)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn('loading the session AppArmor profile as the Compose README does needs sudo', result.stderr)
        self.assertFalse((root / 'apparmor-selected').exists())

    def test_without_sudo_the_hosts_profile_is_selected_only_when_it_is_the_candidates(self) -> None:
        # The profile the host loaded at boot is the candidate's own: selected, nothing loaded.
        result, root, profile = self.run_without_sudo('profile olivares-sessions (the candidate image\'s)\n')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual((root / 'apparmor-selected').read_text(), 'olivares-sessions')
        calls = [json.loads(line) for line in (root / 'calls.jsonl').read_text().splitlines()]
        self.assertFalse([call for call in calls if call[0] == 'apparmor_parser'])
        self.assertEqual(profile.read_text(), 'profile olivares-sessions (the candidate image\'s)\n')
        # Another profile is never measured in its place.
        result, root, profile = self.run_without_sudo('profile olivares-sessions (an older one)\n')
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("is not the candidate's session AppArmor profile", result.stderr)
        self.assertFalse((root / 'apparmor-selected').exists())
        self.assertEqual(profile.read_text(), 'profile olivares-sessions (an older one)\n')

    def host_leg_run(self, restricted: bool) -> tuple[subprocess.CompletedProcess[str], Path, list[list[str]]]:
        tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, tmp)
        root, env = self.prepare(tmp, '')
        shutil.copy(ROOT / 'scripts/install.sh', root / 'scripts')
        (root / 'userns-switch').write_text('1\n' if restricted else '0\n')
        result = subprocess.run(['bash', str(root / 'scripts/release-first-hour.sh')],
                                env=env, capture_output=True, text=True, timeout=CALL_LIMIT)
        calls = [json.loads(line) for line in (root / 'calls.jsonl').read_text().splitlines()]
        return result, root, calls

    def test_with_sudo_the_host_legs_engine_runs_from_a_directory_root_made_and_leaves_with_the_run(self) -> None:
        result, root, calls = self.host_leg_run(restricted=False)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        made = calls.index(['sudo', '-n', 'mktemp', '-d', f'{root}/opt/olivares-first-hour-nobody.XXXXXX'])
        chat = next(i for i, call in enumerate(calls) if call[0] == 'session-journey')
        self.assertLess(made, chat)
        self.assertRegex(calls[chat][2], rf'^{re.escape(str(root))}/opt/olivares-first-hour-nobody\.[^/]+/olivares$')
        # A host that does not restrict user namespaces needs no profile: none is loaded.
        self.assertFalse([call for call in calls if call[:2] == ['sudo', 'apparmor_parser']])
        removed = next(i for i, call in enumerate(calls) if call[:4] == ['sudo', '-n', 'rm', '-rf'])
        self.assertLess(chat, removed)
        self.assertEqual(list((root / 'opt').iterdir()), [])

    def test_a_restricted_host_refuses_an_engine_path_root_does_not_own_and_never_skips_the_leg(self) -> None:
        # The sandbox's /opt is the test's own, so the installer offers no profile for it: the run
        # stops with the installer's reason before the session journey, and leaves nothing behind.
        result, root, calls = self.host_leg_run(restricted=True)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn('no AppArmor profile is offered for', result.stderr)
        self.assertFalse([call for call in calls if call[0] == 'session-journey'])
        self.assertFalse((root / 'browser-ran').exists())
        self.assertEqual(list((root / 'opt').iterdir()), [])

    def test_a_session_ended_by_a_long_output_line_stops_the_release_before_the_browser(self) -> None:
        self.run_case('chat', 1, message='ended before its answer')

    def test_runs_on_a_shared_self_hosted_daemon(self) -> None:
        self.run_case('', 0, RUNNER_ENVIRONMENT='self-hosted')

    def test_browser_shares_the_engine_network_namespace(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root, env = self.prepare(tmp, '')
            result = subprocess.run(['bash', str(root / 'scripts/release-first-hour.sh')],
                                    env=env, capture_output=True, text=True, timeout=CALL_LIMIT)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            calls = [json.loads(line) for line in (root / 'calls.jsonl').read_text().splitlines()]
            browsers = [call for call in calls if call[:2] == ['docker', 'create']]
            self.assertEqual(len(browsers), 1, 'Chromium must run outside the runner host network')
            browser = browsers[0]
            self.assertEqual(browser[browser.index('--network') + 1], 'container:container')
            self.assertIn('--read-only', browser)
            self.assertEqual(browser[browser.index('--cap-drop') + 1], 'ALL')
            self.assertEqual((root / 'base-url').read_text(), 'https://127.0.0.1:8443')
            self.assertFalse(any(call[0] == 'pnpm' for call in calls), 'no host browser fallback')
            self.assertIn('--workers=1', browser)
            self.assertEqual(len([call for call in calls if call[:2] == ['docker', 'start']]), 1)
            self.assertIn(['docker', 'rm', '--force', 'first-hour-123-1-browser'], calls)

    def test_browser_image_must_match_the_locked_harness(self) -> None:
        self.run_case('browser-version', 1, message='Playwright image version differs')

    def test_browser_cleanup_failure_fails_qualification(self) -> None:
        self.run_case('browser-rm', 1, message='browser cleanup failed')

    def test_interrupted_attach_stops_browser_before_sanitizing_logs(self) -> None:
        self.run_case('browser-interrupted', 143)

    def test_refuses_outside_github_actions(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root, env = self.prepare(tmp, '', GITHUB_ACTIONS=None)
            result = subprocess.run(['bash', str(root / 'scripts/release-first-hour.sh')],
                                    env=env, capture_output=True, text=True, timeout=CALL_LIMIT)
            self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
            self.assertFalse((root / 'calls.jsonl').exists())

    def test_second_run_does_not_race_for_the_daemon_tags(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root, env = self.prepare(tmp, '')
            fd = os.open(env['FIRST_HOUR_LOCK'], os.O_CREAT | os.O_RDWR)
            try:
                fcntl.flock(fd, fcntl.LOCK_EX)
                with subprocess.Popen(['bash', str(root / 'scripts/release-first-hour.sh')],
                                      env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                      text=True) as child:
                    try:
                        with self.assertRaises(subprocess.TimeoutExpired):
                            child.communicate(timeout=0.2)
                        self.assertFalse((root / 'calls.jsonl').exists())
                    finally:
                        fcntl.flock(fd, fcntl.LOCK_UN)
                    out, err = child.communicate(timeout=CALL_LIMIT)
                    self.assertEqual(child.returncode, 0, out + err)
                    self.assertTrue((root / 'browser-ran').exists())
            finally:
                os.close(fd)

    def test_read_only_lock_directory_serializes_without_write_permission(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root, env = self.prepare(tmp, '')
            lock_dir = Path(tmp) / 'lock.d'
            lock_dir.mkdir(mode=0o755)
            lock_dir.chmod(0o555)
            env['FIRST_HOUR_LOCK'] = str(lock_dir)
            fd = os.open(str(lock_dir), os.O_RDONLY)
            try:
                fcntl.flock(fd, fcntl.LOCK_EX)
                with subprocess.Popen(['bash', str(root / 'scripts/release-first-hour.sh')],
                                      env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                      text=True) as child:
                    try:
                        with self.assertRaises(subprocess.TimeoutExpired):
                            child.communicate(timeout=0.2)
                        self.assertFalse((root / 'calls.jsonl').exists())
                    finally:
                        fcntl.flock(fd, fcntl.LOCK_UN)
                    out, err = child.communicate(timeout=CALL_LIMIT)
                    self.assertEqual(child.returncode, 0, out + err)
                    self.assertTrue((root / 'browser-ran').exists())
            finally:
                os.close(fd)
                lock_dir.chmod(0o755)

    def test_console_must_be_on_loopback(self) -> None:
        self.run_case('port-public', 1, message='console is not published on loopback')
        self.run_case('bind-all', 1, message='beyond loopback')

    def test_failed_pull_retries_and_fails_closed(self) -> None:
        self.run_case('pull', 1, message='pull failed')

    def test_transient_pull_failure_recovers_on_retry(self) -> None:
        self.run_case('pull-retry', 0, message='retrying in')

    def test_prebuilt_image_mode_skips_source_build_and_verifies_digest(self) -> None:
        ref = 'ghcr.io/olivaresai/olivares@sha256:' + 'a' * 64
        with tempfile.TemporaryDirectory() as tmp:
            root, env = self.prepare(tmp, '', FIRST_HOUR_PREBUILT_IMAGE=ref)
            result = subprocess.run(['bash', str(root / 'scripts/release-first-hour.sh')],
                                    env=env, capture_output=True, text=True, timeout=CALL_LIMIT)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            calls = [json.loads(line) for line in (root / 'calls.jsonl').read_text().splitlines()]
            self.assertFalse(any(call[0] == 'goreleaser' for call in calls), 'prebuilt mode must not rebuild')
            self.assertIn(['docker', 'pull', '--platform', 'linux/amd64', ref], calls)
            self.assertIn(['docker', 'tag', ref, 'docker.io/olivaresai/olivares:1.0.0'], calls)
            self.assertTrue((root / 'browser-ran').exists())

    def test_prebuilt_image_mode_recovers_from_transient_pull_and_refuses_bad_refs(self) -> None:
        ref = 'ghcr.io/olivaresai/olivares@sha256:' + 'a' * 64
        self.run_case('pull-retry', 0, message='retrying in', FIRST_HOUR_PREBUILT_IMAGE=ref)
        self.run_case('pull', 1, message='pull failed', FIRST_HOUR_PREBUILT_IMAGE=ref)
        self.run_case('prebuilt-digest-mismatch', 1, message='do not match requested', FIRST_HOUR_PREBUILT_IMAGE=ref)
        self.run_case('prebuilt-id-mismatch', 1, FIRST_HOUR_PREBUILT_IMAGE=ref)
        with tempfile.TemporaryDirectory() as tmp:
            root, env = self.prepare(tmp, '', FIRST_HOUR_PREBUILT_IMAGE='ghcr.io/olivaresai/olivares:1.0.0')
            result = subprocess.run(['bash', str(root / 'scripts/release-first-hour.sh')],
                                    env=env, capture_output=True, text=True, timeout=CALL_LIMIT)
            self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
            self.assertIn('must be pinned by sha256 digest', result.stderr)

    def test_dirty_checkout_stops_before_touching_tags(self) -> None:
        self.run_case('dirty', 1)

    def test_foreign_tags_are_put_back(self) -> None:
        self.run_case('foreign-tags', 0)

    def test_unlayered_compose_config_stops_before_anything_starts(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root, env = self.prepare(tmp, 'config-public')
            result = subprocess.run(['bash', str(root / 'scripts/release-first-hour.sh')],
                                    env=env, capture_output=True, text=True, timeout=CALL_LIMIT)
            self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
            self.assertIn('not the run-private layer', result.stderr)
            calls = [json.loads(line) for line in (root / 'calls.jsonl').read_text().splitlines()]
            self.assertNotIn('pull', [call[1] for call in calls if call[0] == 'docker'])
            self.assertFalse((root / 'browser-ran').exists())

    def test_candidate_build_keeps_one_snapshot_key(self) -> None:
        # A canonical config whose snapshot section changed shape stops the gate before the build.
        for name, edit in [('no-template', lambda text: text.replace('  version_template:', '  name_template:', 1)),
                           ('second-section', lambda text: text + "\nsnapshot:\n  version_template: 'x'\n")]:
            with self.subTest(name), tempfile.TemporaryDirectory() as tmp:
                root, env = self.prepare(tmp, '')
                config = root / '.goreleaser.yaml'
                config.write_text(edit(config.read_text()))
                result = subprocess.run(['bash', str(root / 'scripts/release-first-hour.sh')],
                                        env=env, capture_output=True, text=True, timeout=CALL_LIMIT)
                self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                self.assertIn('exactly one snapshot version_template', result.stderr)
                calls = [json.loads(line) for line in (root / 'calls.jsonl').read_text().splitlines()]
                self.assertNotIn('goreleaser', [call[0] for call in calls])
                self.assertFalse((root / 'browser-ran').exists())

    def test_an_unchanged_latest_another_container_uses_is_left_alone(self) -> None:
        # On a shared daemon the official :latest may already be there, on the same image
        # the pull fetches, and run by another workload: this run changed nothing there,
        # so it removes nothing there (dev release-first-hour 43319926272: every stage
        # passed, then the removal of :latest was refused and the run went red).
        self.run_case('latest-in-use', 0)

    def test_tag_still_in_use_fails_the_run(self) -> None:
        self.run_case('rm-busy', 1, message='image is in use')

    def test_overlay_publishes_only_the_console_on_loopback(self) -> None:
        # Compose is not available to the battery; pin the layer's whole effective content.
        lines = [line.strip() for line in
                 (ROOT / 'deploy/compose/docker-compose.first-hour.ci.yml').read_text().splitlines()
                 if line.strip() and not line.lstrip().startswith('#')]
        self.assertEqual(lines, ['services:', 'olivares:', 'container_name: !reset null',
                                 'ports: !override', '- "127.0.0.1::8443"'])

    def test_versions_follow_release_line(self) -> None:
        for candidate, latest, previous in [('1.0.0', '0.9', '0.8'),
                                             ('1.10.0', '1.9.0', '1.8.0'),
                                             ('2.0.0', '1.299.0', '1.298.0')]:
            with self.subTest(candidate=candidate):
                self.run_case('', 0, candidate, latest, previous)

    def test_first_release_does_not_require_a_published_predecessor(self) -> None:
        for case in ['releases-error', 'releases-empty', 'releases-no-older']:
            with self.subTest(case=case):
                self.run_case(case, 0)

    def test_identity_drift_stops_before_browser(self) -> None:
        for case in ['image', 'hash', 'version', 'commit', 'key']:
            with self.subTest(case=case):
                self.run_case(case, 1)

    def test_probe_errors_stop_before_browser(self) -> None:
        for case in ['copy', 'detect']:
            with self.subTest(case=case):
                self.run_case(case, 1)

    def test_runner_whose_sudo_needs_a_password_runs_the_chat_leg_itself(self) -> None:
        # `command -v sudo` finds sudo on our own runners, which may not use it: the chat
        # leg must then run as the runner, on the same staged bytes, not stop the release.
        self.run_case('sudo-password', 0)

    def test_failed_journey_retains_whole_run_log(self) -> None:
        self.run_case('browser', 7)

    def test_session_journey_confirms_the_end_before_resume(self) -> None:
        # Stop before Resume: pin the shared tool journey's ordering, not a substitute
        # session flow, in both specs that walk it.
        words = console_words()
        for path in ['web/e2e-release/first-hour.spec.ts', 'web/e2e/onboarding-first-hour.spec.ts']:
            with self.subTest(path=path):
                self.assertIsNone(end_before_resume_gap((ROOT / path).read_text(), words))

    def test_the_end_before_resume_pin_refuses_a_journey_that_skips_the_stop(self) -> None:
        # The pin above is only worth its green if it goes red: each way of dropping the
        # confirmed stop from the real journey is named, never read as a pass or a crash.
        words = console_words()
        flat = flat_source((ROOT / 'web/e2e-release/first-hour.spec.ts').read_text())
        end = f"await page{role('menuitem', words['end'])}.click("
        confirm = f"await page{role('dialog', words['title'])}{role('button', words['confirm'])}.click()"
        resume = f"await page{role('menuitem', words['resume'])}.click("
        for needle in (end, confirm, resume):
            self.assertIn(needle, flat)
        first_end = flat.index(end)
        late = flat.replace(confirm, '', 1)
        at = late.index(resume, late.index(end))
        cases = {
            'no confirmation': flat.replace(confirm, ''),
            'no stop': flat.replace(end, ''),
            'no resume': flat[:first_end] + flat[first_end:].replace(role('menuitem', words['resume']), ''),
            'confirmation after the resume': f'{late[:at]}{resume}{confirm} {late[at + len(resume):]}',
        }
        for name, source in cases.items():
            with self.subTest(case=name):
                self.assertIsNotNone(end_before_resume_gap(source, words), name)

    def test_release_a11y_opens_a_finished_session_from_the_list(self) -> None:
        # release-a11y.spec.ts measures the session page a person reaches from the Sessions
        # list. The first-hour sessions it opens are Done by then, and the list hides a
        # finished session until Show finished is checked: without that step 'session-open'
        # waits 30 s for a row the list never draws and the release journey goes red.
        words = console_words()
        source = (ROOT / 'web/e2e-release/release-a11y.spec.ts').read_text()
        self.assertIsNone(finished_session_opened_gap(source, words))

    def test_the_finished_session_pin_refuses_a_pass_that_opens_no_finished_row(self) -> None:
        words = console_words()
        open_row = ("'session-open', async () => { await visit(page, '/sessions') "
                    "await page.getByTestId('rail-row-name').filter({ hasText: /x/ }).first().click()")
        box = f"await page.getByTestId('rail-footer'){role('checkbox', words['show_finished'])}.check()"
        shown = open_row.replace("await page.getByTestId('rail-row-name')",
                                 f"{box} await page.getByTestId('rail-row-name')")
        self.assertIsNone(finished_session_opened_gap(shown, words))
        for name, source in {
            'no Show finished': open_row,
            'Show finished after the click': f'{open_row} {box}',
            'no session-open page': shown.replace("'session-open',", "'session-page',"),
            'no row clicked': shown.replace("getByTestId('rail-row-name')", "getByTestId('rail-row')"),
        }.items():
            with self.subTest(case=name):
                self.assertIsNotNone(finished_session_opened_gap(source, words), name)

    def test_log_collection_error_fails_qualification(self) -> None:
        self.run_case('logs', 1)

    def test_an_engine_500_the_browser_never_saw_fails_qualification(self) -> None:
        #: the console abandoned attach and queue on navigation and the engine
        # logged 500 for them; no console error could report it.
        self.run_case('engine-500', 1,
                      message='FAIL: the engine answered 500 during the first hour:\n'
                              'method=GET path=/v1/m/sessions/runs/r1/queue status=500')

    def test_an_empty_final_engine_log_fails_qualification(self) -> None:
        # review: a final collection that succeeds with nothing in it holds no 500,
        # and that is no evidence that the walk had none.
        self.run_case('engine-log-empty', 1,
                      message='FAIL: the final engine log holds no request of the first-hour walk')

    def test_an_unreadable_final_engine_log_fails_qualification(self) -> None:
        # A log grep cannot read is not a clean log.
        self.run_case('engine-log-missing', 1,
                      message='FAIL: the sanitized engine log could not be read')

    def test_token_outside_readme_banner_does_not_qualify(self) -> None:
        self.run_case('setup-banner', 1)

    def test_cookie_log_redacts_every_cookie(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            source, output, secrets = [root / name for name in ['raw.log', 'engine.log', 'secrets.json']]
            source.write_text('Cookie: first=test-only-first; session=test-only-second\nlate warning\n')
            secrets.write_text('[]')
            subprocess.run(['python3', str(ROOT / 'scripts/sanitize-first-hour.py'),
                            str(source), str(output), str(secrets)], check=True)
            self.assertNotIn('test-only-', output.read_text())
            self.assertIn('late warning', output.read_text())

    def test_stand_in_answers_only_after_the_command_ran(self) -> None:
        # An approval the tool refused, timed out or failed must not answer the
        # sentinel the journey waits for: only the command's own output does.
        spec = importlib.util.spec_from_file_location('provider', ROOT / 'web/e2e-release/provider.py')
        provider = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(provider)
        server = ThreadingHTTPServer(('127.0.0.1', 0), provider.Provider)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)

        def post(path: str, body: dict) -> str:
            request = urllib.request.Request(f'http://127.0.0.1:{server.server_port}{path}',
                                             json.dumps(body).encode(), {'Content-Type': 'application/json'})
            with urllib.request.urlopen(request) as response:
                return response.read().decode()

        turns = {
            '/v1/messages': lambda out: {'messages': [{'role': 'user', 'content': [
                {'type': 'tool_result', 'tool_use_id': 'toolu_first_hour', 'is_error': True, 'content': out}]}]},
            '/v1/responses': lambda out: {'input': [
                {'type': 'function_call_output', 'call_id': 'call_first_hour', 'output': out}]},
            '/v1/chat/completions': lambda out: {'messages': [
                {'role': 'tool', 'tool_call_id': 'call_first_hour', 'content': out}]},
        }
        for path, turn in turns.items():
            with self.subTest(path):
                refused = post(path, turn('Permission to use Bash has been denied.'))
                self.assertNotIn('FIRST_HOUR_PROVIDER_STUB_OK', refused)
                self.assertIn('FIRST_HOUR_STUB_TOOL_NOT_RUN', refused)
                self.assertIn('Permission to use Bash has been denied.', refused)
                self.assertIn('FIRST_HOUR_PROVIDER_STUB_OK', post(path, turn('first-hour-42\n')))


if __name__ == '__main__':
    unittest.main()
