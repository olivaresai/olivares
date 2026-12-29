#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Stored rows and API reads must survive upgrades, including disabled modules."""
import base64
import contextlib
import copy
import hashlib
from http.server import BaseHTTPRequestHandler, HTTPServer
import io
import itertools
import json
import os
import re
import shutil
import subprocess
from pathlib import Path
import tarfile
import tempfile
import threading
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch
import urllib.error
import urllib.request
import uuid

import upgrade
from upgrade import KeyEcho, Upgrade, planted_in, row_diff, snapshot_rows

SEAT_ROUTE = re.compile(r'/v1/m/sessions/provider-accounts/([^/]+)/(adopt|claim)')


def seat_answer(path: str, owner: str = 'owner') -> tuple | None:
    """What the account routes answer the administrator who names and claims the seat they added."""
    match = SEAT_ROUTE.fullmatch(path)
    if match is None:
        return None
    account = {'account_ref': match[1], 'name': 'claude', 'auth_source': 'provider_account_home'}
    if match[2] == 'claim':
        account['owner_id'] = owner
    return 200, account


class ModuleReads(unittest.TestCase):
    paths = ('/v1/m/recording/sessions', '/v1/m/redteam/targets',
             '/v1/m/redteam/runs', '/v1/m/redteam/catalog')

    def run_upgrade(self, database: str = 'sqlite', published: dict | None = None,
                    candidate: dict | None = None, calls: list | None = None,
                    core_versions: tuple = (30, 30), rollback_log: str | None = None,
                    credential_leftovers: list | None = None, kept: dict | None = None) -> tuple:
        calls = [] if calls is None else calls
        disabled = (404, {'error': {'code': 'module_not_enabled'}})
        responses = {'published': published or {path: disabled for path in self.paths},
                     'candidate': candidate or {path: disabled for path in self.paths}}
        phase = 'published'
        reads = []

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self) -> None:
                reads.append((phase, self.path))
                status, body = responses.get(phase, {}).get(self.path, (200, []))
                self.respond(status, body)

            def do_POST(self) -> None:
                self.rfile.read(int(self.headers.get('Content-Length', 0)))
                # The published Community binary refuses Business authoring (0.1: permission groups).
                if self.path == '/v1/m/governance/rbac/permission-groups':
                    self.respond(501, {'error': 'Editing custom policies, roles and grants requires Business.'})
                    return
                seat = seat_answer(self.path)
                if seat is not None:
                    self.respond(*seat)
                    return
                self.respond(200 if 'work-items' in self.path else 201, {'id': 'workspace'})

            def respond(self, status: int, body: object) -> None:
                self.send_response(status)
                self.end_headers()
                self.wfile.write(json.dumps(body).encode())

            def log_message(self, *args: object) -> None:
                pass

        with tempfile.TemporaryDirectory() as directory, HTTPServer(('127.0.0.1', 0), Handler) as server:
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database=database,
                                                  published=Path(__file__), candidate=Path(__file__)))
                fixture.origin = 'http://127.0.0.1:' + str(server.server_port)
                fixture.database = 'userspace_test'
                credential_paths = []
                if credential_leftovers is not None:
                    for home in ('fixture', 'second-server', 'third-server'):
                        for name in ('db-password', 'data/secrets.key'):
                            path = fixture.out / home / name
                            path.parent.mkdir(parents=True, exist_ok=True)
                            path.write_text(os.urandom(24).hex())
                            credential_paths.append(path)

                if kept is not None:
                    # Each server's own host record, as the engine writes it in its data directory, with one of the
                    # run's secrets in it: what the run keeps of it is scrubbed.
                    for home in ('fixture', 'second-server', 'third-server'):
                        record = fixture.out / home / 'data' / upgrade.PROCESS_VIEW_CHECK
                        record.parent.mkdir(parents=True, exist_ok=True)
                        record.write_text(json.dumps({'available': False, 'deployment': 'host',
                                                      'refusal': 'unshare: operation not permitted ' + fixture.password}))

                def start(binary: Path, label: str, seed: bool = False) -> None:
                    nonlocal phase
                    phase = 'candidate' if label == 'candidate' else 'published'
                    calls.append(('start', label))
                    if label == 'rollback' and rollback_log is not None:
                        (fixture.out / 'rollback.log').write_text(rollback_log)
                        raise RuntimeError('rollback: engine exited 1')

                def command(binary: Path, argv: list) -> dict:
                    calls.append(('command', tuple(argv[:3])))
                    return {'exit': 0, 'json': []}

                ceremony = Mock(returncode=0, pid=12345)
                ceremony.communicate.return_value = ('{"aal":3}', '')
                base_rows = snapshot_rows([('preferences', ['id'], [{'id': 1, 'value': 'keep'}])])
                taken_rows = []
                backup_count = 0

                def take_rows():
                    snap = copy.deepcopy(base_rows)
                    calls.append(('rows', len(taken_rows), snap))
                    taken_rows.append(snap)
                    return snap

                def take_backup(binary: Path) -> None:
                    nonlocal backup_count
                    calls.append(('backup', backup_count))
                    backup_count += 1

                def record_restore_published(*args: object) -> None:
                    calls.append(('restore_published', args))

                # One ExitStack: Python 3.12 refuses more than 20 statically nested blocks in one with.
                with contextlib.ExitStack() as stack:
                    # The stored secrets, the record and the restore have tests of their own (StoredSecrets).
                    for name in ('store_secrets', 'open_upgraded', 'audit_verify', 'restore', 'sign_in',
                                 'session', 'stop', 'provision'):
                        stack.enter_context(patch.object(fixture, name))
                    stack.enter_context(patch.object(fixture, 'backup', side_effect=take_backup))
                    stack.enter_context(patch.object(fixture, 'restore_published', side_effect=record_restore_published))
                    stack.enter_context(patch.object(fixture, 'core_version', side_effect=core_versions))
                    starts = stack.enter_context(patch.object(fixture, 'start', side_effect=start))
                    stack.enter_context(patch.object(fixture, 'login', return_value={'user_id': 'owner'}))
                    stack.enter_context(patch.object(fixture, 'command', side_effect=command))
                    snapshots = stack.enter_context(patch.object(fixture, 'rows', side_effect=take_rows))
                    stack.enter_context(patch('upgrade.subprocess.Popen', return_value=ceremony))
                    stack.enter_context(patch('upgrade.os.killpg'))
                    stack.enter_context(contextlib.redirect_stdout(io.StringIO()))
                    rc = fixture.run()
                if credential_leftovers is not None:
                    credential_leftovers.extend(str(path.relative_to(fixture.out))
                                               for path in credential_paths if path.exists())
                if kept is not None:
                    kept['password'] = fixture.password
                    kept.update({str(path.relative_to(fixture.out)): path.read_text()
                                 for path in sorted(fixture.out.rglob('*')) if path.is_file()})
                result = json.loads((fixture.out / 'result.json').read_text())
                return rc, result, reads, [call.args[1] for call in starts.call_args_list], snapshots.call_count
            finally:
                server.shutdown()
                thread.join(timeout=5)

    def test_disabled_modules_are_compared_and_upgrade_reaches_rollback(self) -> None:
        for database in ('sqlite', 'postgres'):
            with self.subTest(database=database):
                rc, result, reads, starts, snapshots = self.run_upgrade(database)
                self.assertEqual(result['failures'], [])
                self.assertEqual(rc, 0)
                self.assertTrue(result['complete'])
                self.assertIn('candidate', starts)
                self.assertIn('rollback', starts)
                # Before and after the upgrade, after the stored secrets were opened, and after the rollback.
                self.assertEqual(snapshots, 4)
                self.assertEqual(result['preserved_rows'], 1)
                for path in self.paths:
                    self.assertIn(('published', path), reads)
                    self.assertIn(('candidate', path), reads)

    def test_published_snapshot_is_taken_before_backup_and_passed_to_restore_published(self) -> None:
        # Published `dr backup` appends its dr.backup.created audit event after snapshotting the store.
        # `before` must be read before that backup so restore_published compares against rows that
        # can exist in the bundle, and restore_published must receive that exact pre-backup snapshot.
        for database in ('sqlite', 'postgres'):
            with self.subTest(database=database):
                calls = []
                rc, result, _, _, _ = self.run_upgrade(database, calls=calls)
                self.assertEqual((rc, result['failures']), (0, []))
                row_events = [(i, entry[1], entry[2]) for i, entry in enumerate(calls) if entry[0] == 'rows']
                backup_events = [(i, entry[1]) for i, entry in enumerate(calls) if entry[0] == 'backup']
                restore_pub = [entry[1] for entry in calls if entry[0] == 'restore_published']
                self.assertGreaterEqual(len(row_events), 3)
                self.assertGreaterEqual(len(backup_events), 2)
                # Pre-upgrade snapshot (rows #0) precedes published backup (backup #0).
                self.assertLess(row_events[0][0], backup_events[0][0])
                # Pre-candidate-backup snapshot (rows #2) precedes candidate backup (backup #1).
                self.assertLess(row_events[2][0], backup_events[1][0])
                # restore_published received the exact pre-backup published snapshot object.
                self.assertEqual(len(restore_pub), 1)
                self.assertEqual(len(restore_pub[0]), 1)
                self.assertIs(restore_pub[0][0], row_events[0][2])

    def test_postgres_installs_the_inventory_before_the_app_owner_restart(self) -> None:
        # Without --admin-dsn an enforced store opens only through the closed directory
        # inventory a DBA installs once the tables exist (docs/DIRECTORY-USER-AUTHORITY.md).
        install = ('command', ('db', 'init', '--install-directory-inventory'))
        calls = []
        rc, result, _, _, _ = self.run_upgrade('postgres', calls=calls)
        self.assertEqual((rc, result['failures']), (0, []))
        self.assertIn(install, calls)
        self.assertLess(calls.index(install), calls.index(('start', 'published-app-owner')))
        calls = []
        self.run_upgrade('sqlite', calls=calls)
        self.assertNotIn(install, calls)

    def test_enabled_modules_remain_required_to_return_200(self) -> None:
        enabled = {path: (200, []) for path in self.paths}
        rc, result, _, _, _ = self.run_upgrade(published=enabled, candidate=enabled)
        self.assertEqual((rc, result['complete'], result['failures']), (0, True, []))

    def test_a_published_binary_that_serves_a_newer_core_schema_fails(self) -> None:
        # The stand-in rollback starts and reads. That is allowed only while the candidate recorded no core migration
        # the published binary lacks; past that, the forward-version marker must make it refuse.
        rc, result, _, _, _ = self.run_upgrade(core_versions=(30, 32))
        self.assertEqual(rc, 1)
        self.assertEqual(result['failures'], ['rollback: the published binary served a store at core schema v32, '
                                              'newer than its own v30, instead of refusing it'])
        self.assertEqual(result['core_schema'], {'published': 30, 'candidate': 32})
        rc, result, _, _, _ = self.run_upgrade(core_versions=(32, 32))
        self.assertEqual((rc, result['failures'], result['rollback']), (0, [], 'published binary starts and reads'))

    def test_a_refused_rollback_must_say_the_schema_is_newer(self) -> None:
        refusal = ('sqlstore: the database records a core schema version newer than this binary supports: '
                   'database=32 binary=30')
        rc, result, _, _, _ = self.run_upgrade(core_versions=(30, 32), rollback_log=refusal)
        self.assertEqual((rc, result['failures'], result['rollback']), (0, [], 'clean schema-ahead refusal'))
        # Any other failure to start is a red, and the run still goes on to the restore.
        rc, result, _, _, _ = self.run_upgrade(core_versions=(30, 32), rollback_log='open store: permission denied')
        self.assertEqual((rc, result['failures']), (1, ['published rollback failed without a measured schema-ahead refusal']))
        self.assertTrue(result['complete'])

    def test_the_published_binary_boots_again_before_the_comparison(self) -> None:
        # A published binary writes at its own boot (0.1 names unnamed provider profiles,
        # boot_legacy_profiles.go). The snapshot is taken after that boot, on both stores,
        # so the candidate is not blamed for what the published binary does on restart.
        for database, restart in (('sqlite', 'published-restart'), ('postgres', 'published-app-owner')):
            with self.subTest(database=database):
                rc, _, _, starts, _ = self.run_upgrade(database)
                self.assertEqual(rc, 0)
                self.assertEqual(starts[:3], ['published', restart, 'candidate'])

    def test_module_status_changes_fail_in_both_directions(self) -> None:
        # Keep the body identical so only the status comparison can catch this.
        body = {'error': {'code': 'module_not_enabled'}}
        for path in self.paths:
            for old, new in ((404, 200), (200, 404)):
                with self.subTest(path=path, old=old, new=new):
                    published = {path: (old, body)}
                    candidate = {path: (new, body)}
                    rc, result, _, _, _ = self.run_upgrade(published=published, candidate=candidate)
                    self.assertEqual(rc, 1)
                    self.assertIn(f'{path}: HTTP status changed from {old} to {new}', result['failures'])

    def test_redteam_edition_refusal_preserves_upgrade_and_rollback(self) -> None:
        enabled = {path: (200, []) for path in self.paths}
        candidate = dict(enabled)
        for path in self.paths[1:]:
            candidate[path] = (501, {'error': 'Red team is a Business feature: https://olivares.ai/pricing'})
        rc, result, _, starts, snapshots = self.run_upgrade(published=enabled, candidate=candidate)
        self.assertEqual((rc, result['complete'], result['failures']), (0, True, []))
        self.assertIn('rollback', starts)
        self.assertEqual(snapshots, 4)
        self.assertEqual(result['preserved_rows'], 1)

    def test_recording_edition_refusal_preserves_upgrade_and_rollback(self) -> None:
        enabled = {path: (200, []) for path in self.paths}
        legacy_501 = (501, {'error': {'code': 'business_required', 'message': 'Privileged-session recording requires Olivares AI Business.'}})
        unified_403 = (403, {'error': {'code': 'edition_required', 'edition': 'business', 'message': 'Privileged-session recording requires Olivares AI Business.'}})
        for published_recording, refusal in (
            (enabled[self.paths[0]], unified_403),
            (enabled[self.paths[0]], legacy_501),
            (legacy_501, unified_403),
        ):
            rc, result, _, starts, snapshots = self.run_upgrade(
                published={**enabled, self.paths[0]: published_recording},
                candidate={**enabled, self.paths[0]: refusal},
            )
            self.assertEqual((rc, result['complete'], result['failures']), (0, True, []))
            self.assertIn('rollback', starts)
            self.assertEqual(snapshots, 4)
        # Only the approved refusal is accepted: any other 501 or 403 on the route still aborts.
        for other in (
            (501, {'error': {'code': 'module_error', 'message': 'no summarizer configured'}}),
            (403, {'error': {'code': 'forbidden', 'message': 'permission denied'}}),
        ):
            rc, result, _, _, _ = self.run_upgrade(published=enabled, candidate={**enabled, self.paths[0]: other})
            self.assertEqual(rc, 1)
            self.assertFalse(result['complete'])

    def test_edition_refusal_does_not_hide_unrelated_or_disabled_module_changes(self) -> None:
        refusal = (501, {'error': 'Red team is a Business feature'})
        for path in self.paths:
            with self.subTest(path=path):
                rc, result, _, _, _ = self.run_upgrade(candidate={path: refusal})
                self.assertEqual(rc, 1)
                self.assertTrue(result['failures'])
        rc, result, _, _, _ = self.run_upgrade(candidate={self.paths[1]: (501, {'error': 'unavailable'})})
        self.assertEqual(rc, 1)
        self.assertFalse(result['complete'])

    def test_disabled_business_modules_transitioning_from_404_to_403_edition_required_pass(self) -> None:
        # Disabled Business modules (recording, redteam) returned 404 module_not_enabled in 1.0.0
        # and now return 403 edition_required so Community/Engineer admins are not told to enable them.
        disabled = (404, {'error': {'code': 'module_not_enabled', 'module': 'recording'}})
        edition_403 = (403, {'error': {'code': 'edition_required', 'edition': 'business',
                                       'message': 'Requires Olivares AI Business.'}})
        published = {path: disabled for path in self.paths}
        candidate = {path: edition_403 for path in self.paths}
        rc, result, _, starts, snapshots = self.run_upgrade(published=published, candidate=candidate)
        self.assertEqual((rc, result['complete'], result['failures']), (0, True, []))
        self.assertIn('rollback', starts)
        self.assertEqual(snapshots, 4)
        # Non-edition_required 403 on redteam or recording still aborts.
        forbidden = (403, {'error': {'code': 'forbidden', 'message': 'denied'}})
        for path in (self.paths[0], self.paths[1]):
            with self.subTest(path=path):
                rc, result, _, _, _ = self.run_upgrade(published=published, candidate={**candidate, path: forbidden})
                self.assertEqual(rc, 1)
                self.assertFalse(result['complete'])

    def test_redteam_served_or_legacy_refusal_turning_into_edition_required_fails(self) -> None:
        # Only 404 module_not_enabled -> 403 edition_required was decided for red team. A route the published release
        # served (200), or refused in the 0.9 shape (501), must not turn into a refusal without failing the upgrade proof.
        enabled = {path: (200, []) for path in self.paths}
        edition_403 = (403, {'error': {'code': 'edition_required', 'edition': 'business',
                                       'message': 'Requires Olivares AI Business.'}})
        legacy_501 = (501, {'error': 'Red team is a Business feature: https://olivares.ai/pricing'})
        for old_status, old in ((200, []), legacy_501):
            for path in self.paths[1:]:
                with self.subTest(old_status=old_status, path=path):
                    rc, result, _, _, _ = self.run_upgrade(published={**enabled, path: (old_status, old)},
                                                           candidate={**enabled, path: edition_403})
                    self.assertEqual(rc, 1)
                    self.assertIn(f'{path}: HTTP status changed from {old_status} to 403', result['failures'])

    def test_other_errors_still_abort(self) -> None:
        errors = [(401, {'error': {'code': 'unauthorized'}}),
                  (403, {'error': {'code': 'forbidden'}}),
                  (404, {'error': {'code': 'not_found'}}),
                  (500, {'error': {'code': 'module_not_enabled'}}),
                  (404, None), (404, []), (404, {}), (404, {'error': None}),
                  (404, {'error': 'module_not_enabled'})]
        for phase in ('published', 'candidate'):
            for status, body in errors:
                with self.subTest(phase=phase, status=status, body=body):
                    rc, result, _, starts, _ = self.run_upgrade(**{phase: {self.paths[0]: (status, body)}})
                    self.assertEqual(rc, 1)
                    self.assertFalse(result['complete'])
                    self.assertEqual(result['failures'], [f'GET {self.paths[0]}: HTTP {status}'])
                    if phase == 'candidate':
                        self.assertIn('candidate', starts)

    def test_disabled_error_on_core_route_still_aborts(self) -> None:
        rc, result, _, _, _ = self.run_upgrade(published={
            '/v1/users': (404, {'error': {'code': 'module_not_enabled'}})})
        self.assertEqual(rc, 1)
        self.assertEqual(result['failures'], ['GET /v1/users: HTTP 404'])


class StartupWait(unittest.TestCase):
    # The published binary's fresh-PostgreSQL bootstrap answered only after more than 120 s on a loaded
    # runner (73 s and 23 s store steps, then a restart before serving); an engine start gets 300 s.
    def start(self, answers_after: float | None, log: str = '', status: int | None = None) -> tuple[float, str | None]:
        """Start a fake engine that answers after `answers_after` seconds of fake time (never if None).

        Before that it refuses the connection, or answers `status` when one is given; `log` is what
        the engine has written to its log by the first poll.
        """
        clock = [0.0]

        def call(method, path, body=None, expected=None, credential=True, decode=True):
            if answers_after is None or clock[0] < answers_after:
                if status is not None:
                    return status, b''
                raise urllib.error.URLError('not listening yet')
            return 200, {}

        def sleep(seconds):
            if log and clock[0] == 0.0:
                (fixture.out / 'published.raw').write_text(log)
            clock[0] += seconds

        # The running process is this interpreter, so the executable digest check reads a real /proc entry.
        binary = Path(os.path.realpath('/proc/self/exe'))
        process = Mock(pid=os.getpid())
        process.poll.return_value = None
        error = None
        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='postgres',
                                              published=binary, candidate=binary))
            with patch('upgrade.subprocess.Popen', return_value=process), patch.object(fixture, 'call', call), \
                    patch('upgrade.time.monotonic', lambda: clock[0]), patch('upgrade.time.sleep', sleep):
                try:
                    fixture.start(binary, 'published')
                except RuntimeError as failure:
                    error = str(failure)
                finally:
                    fixture.process = None  # never signal the test's own process group
            if error is None:
                self.assertEqual(fixture.result['running_sha256']['published'],
                                 hashlib.sha256(binary.read_bytes()).hexdigest())
        return clock[0], error

    def test_a_start_that_answers_after_200_s_succeeds(self) -> None:
        elapsed, error = self.start(200.0)
        self.assertIsNone(error)
        self.assertGreaterEqual(elapsed, 200.0)

    def test_a_start_that_never_answers_fails_at_300_s(self) -> None:
        elapsed, error = self.start(None)
        self.assertTrue(error.startswith('published: startup timeout'), error)
        self.assertGreaterEqual(elapsed, 300.0)
        self.assertLess(elapsed, 300.5)

    # A bare "startup timeout" could not tell an engine that never listened from one that answered
    # an error, nor say where a silent boot stopped: the published binary's PostgreSQL start timed out
    # on a loaded runner with nothing else to read. The failure names the probe, its budget, the last
    # thing the probe got and the engine log's last line.
    def test_a_start_that_never_listens_names_what_it_waited_on(self) -> None:
        _, error = self.start(None, log='level=INFO msg="store: open"\nlevel=INFO msg="store: core migrations"\n')
        self.assertTrue(error.startswith('published: startup timeout'), error)
        for want in ('GET /v1/server-info', '300 s', 'not listening yet', 'store: core migrations'):
            self.assertIn(want, error)

    def test_a_start_that_answers_an_error_names_the_status(self) -> None:
        _, error = self.start(None, status=503)
        self.assertTrue(error.startswith('published: startup timeout'), error)
        self.assertIn('HTTP 503', error)
        self.assertIn('engine log ends: nothing', error)

    def test_the_readiness_probe_presents_no_session(self) -> None:
        # Every route authenticates a presented bearer and records that session's use, so a probe that
        # carried the previous stage's session changed its stored last_used_at on the next binary.
        seen = []

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self) -> None:
                seen.append((self.path, self.headers.get('Authorization')))
                self.send_response(200)
                self.end_headers()
                self.wfile.write(b'{}')

            def log_message(self, *args: object) -> None:
                pass

        binary = Path(os.path.realpath('/proc/self/exe'))
        process = Mock(pid=os.getpid())
        process.poll.return_value = None
        with tempfile.TemporaryDirectory() as directory, HTTPServer(('127.0.0.1', 0), Handler) as server:
            threading.Thread(target=server.serve_forever, daemon=True).start()
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                              published=binary, candidate=binary))
            fixture.origin = 'http://127.0.0.1:' + str(server.server_port)
            fixture.token = 'previous-stage-session'
            try:
                with patch('upgrade.subprocess.Popen', return_value=process):
                    fixture.start(binary, 'candidate')
            finally:
                fixture.process = None  # never signal the test's own process group
                server.shutdown()
        self.assertEqual(seen, [('/v1/server-info', None)])


class StoredData(unittest.TestCase):
    def deployment_snapshot(self, doc, table='deployment_settings'):
        value = json.dumps(doc) if isinstance(doc, dict) else doc
        return snapshot_rows([(table, ['id'], [{'id': 'settings', 'doc': value}])])

    def module_documents(self, version=None, selected=None):
        before = {'version': 'olivares.deployment.settings.v1',
                  'modules': {'selected': ['identity', 'knowledge'] if selected is None else selected,
                              'updated_at': 'old'},
                  'tracing': {'enabled': False}, 'previews_hidden': True}
        if version is not None:
            before['modules']['version'] = version
        after = copy.deepcopy(before)
        after['modules'].update(version='olivares.module.profile.v2',
                                selected=sorted(set(before['modules']['selected']) | {'liveingest'}),
                                updated_at='new')
        return before, after

    def profile_snapshot(self, account_name=None, home_mode=None, isolation_level=None, display_name='Upgrade profile'):
        return snapshot_rows([('sessions_provider_profile', ['id'], [{
            'id': 'ppf', 'driver': 'claude', 'display_name': display_name, 'account_name': account_name,
            'home_mode': home_mode, 'isolation_level': isolation_level}])])

    def test_boot_naming_fills_only_an_unnamed_profile(self):
        # 0.1 names unnamed profiles at boot but, on SQLite, its pass ran before the node's
        # environment was bound and named nothing; 0.2's first boot names them.
        unnamed = self.profile_snapshot()
        for name in ('claude', 'claude-b'):
            self.assertEqual(row_diff(unnamed, self.profile_snapshot(name, 'adopted', 'shared')), [])
        named = self.profile_snapshot('claude', 'adopted', 'shared')
        for after in (self.profile_snapshot('claude-b', 'adopted', 'shared'),
                      self.profile_snapshot('claude', 'managed', 'shared'),
                      self.profile_snapshot('claude', 'adopted', 'dedicated')):
            self.assertTrue(row_diff(named, after))
        for after in (self.profile_snapshot('claude', 'managed', 'shared'),
                      self.profile_snapshot('Claude', 'adopted', 'shared'),
                      self.profile_snapshot('claude', 'adopted', None),
                      self.profile_snapshot('claude', 'adopted', 'shared', display_name='Renamed')):
            self.assertTrue(row_diff(unnamed, after))
        self.assertTrue(row_diff(named, unnamed))

    def test_module_profile_v1_upgrade_preserves_settings(self):
        for version in (None, '', 'olivares.module.profile.v1'):
            for selected in ([], ['identity', 'knowledge'], ['identity', 'liveingest']):
                with self.subTest(version=version, selected=selected):
                    before, after = self.module_documents(version, selected)
                    self.assertEqual(row_diff(self.deployment_snapshot(before),
                                              self.deployment_snapshot(after)), [])

    def test_module_profile_upgrade_rejects_lost_or_unexpected_values(self):
        before, migrated = self.module_documents()
        variants = []
        for selected in (['identity', 'liveingest'], ['identity', 'knowledge'],
                         ['identity', 'knowledge', 'liveingest', 'voice']):
            after = copy.deepcopy(migrated)
            after['modules']['selected'] = selected
            variants.append(after)
        for key in ('tracing', 'previews_hidden'):
            after = copy.deepcopy(migrated)
            del after[key]
            variants.append(after)
        after = copy.deepcopy(migrated)
        after['tracing']['enabled'] = True
        variants.append(after)
        after = copy.deepcopy(migrated)
        after['modules']['custom_value'] = 'unexpected'
        variants.append(after)
        for after in variants:
            with self.subTest(after=after):
                failures = row_diff(self.deployment_snapshot(before), self.deployment_snapshot(after))
                self.assertEqual(len(failures), 1)
                self.assertIn('deployment_settings.doc: stored value changed', failures[0])

    def test_module_profile_exception_is_only_v1_to_v2(self):
        for version in ('olivares.module.profile.v2', 'olivares.module.profile.v3'):
            before, after = self.module_documents(version)
            self.assertTrue(row_diff(self.deployment_snapshot(before), self.deployment_snapshot(after)))
        before, after = self.module_documents()
        after['modules']['version'] = 'olivares.module.profile.v3'
        self.assertTrue(row_diff(self.deployment_snapshot(before), self.deployment_snapshot(after)))
        before, after = self.module_documents()
        self.assertTrue(row_diff(self.deployment_snapshot(after), self.deployment_snapshot(before)))
        self.assertTrue(row_diff(self.deployment_snapshot(before, table='preferences'),
                                 self.deployment_snapshot(after, table='preferences')))

    def test_invalid_module_documents_still_fail_closed(self):
        before, after = self.module_documents()
        invalid = ['invalid JSON', '[]', 'null', '{}']
        for modules in (None, {'selected': 'identity'}, {'selected': [{}]}):
            invalid.append({'version': 'olivares.deployment.settings.v1', 'modules': modules})
        for doc in invalid:
            with self.subTest(doc=doc):
                self.assertTrue(row_diff(self.deployment_snapshot(doc), self.deployment_snapshot(after)))
                self.assertTrue(row_diff(self.deployment_snapshot(before), self.deployment_snapshot(doc)))

    def test_module_profile_upgrade_does_not_hide_row_loss(self):
        before, after = self.module_documents()
        snapshot = self.deployment_snapshot(after)
        self.assertTrue(row_diff(self.deployment_snapshot(before), {'deployment_settings': {}}))
        self.assertTrue(row_diff(self.deployment_snapshot(before), {}))
        next(iter(snapshot['deployment_settings'].values()))['count'] = 0
        self.assertTrue(row_diff(self.deployment_snapshot(before), snapshot))

    def v2_deployment_document(self, **extra):
        doc = {
            'version': 'olivares.deployment.settings.v1',
            'modules': {
                'version': 'olivares.module.profile.v2',
                'selected': ['identity', 'knowledge', 'liveingest'],
                'updated_at': '2026-12-20T00:00:00Z',
            },
            'tracing': {'enabled': False},
            'previews_hidden': True,
        }
        doc.update(extra)
        return doc

    def test_first_boot_data_directory_recording_on_v2_deployment_settings_passes(self):
        directory_id = '01950000-0000-7000-8000-000000000001'
        for record in ({'id': directory_id}, {'id': directory_id, 'server': 'pg-primary-1'}):
            with self.subTest(record=record):
                before = self.v2_deployment_document()
                after = self.v2_deployment_document(data_directory=record)
                self.assertEqual(row_diff(self.deployment_snapshot(before),
                                          self.deployment_snapshot(after)), [])
                # Go json.Marshal writes struct field order when updating deployment_settings.doc.
                reordered = {
                    'tracing': {'enabled': False},
                    'version': 'olivares.deployment.settings.v1',
                    'modules': copy.deepcopy(before['modules']),
                    'previews_hidden': True,
                    'data_directory': record,
                }
                self.assertEqual(row_diff(self.deployment_snapshot(json.dumps(before, sort_keys=False)),
                                          self.deployment_snapshot(json.dumps(reordered, sort_keys=False))), [])
                # A deployment_settings document without a modules block also permits first-boot recording.
                minimal_before = {'version': 'olivares.deployment.settings.v1', 'tracing': {'enabled': False}}
                minimal_after = {**minimal_before, 'data_directory': record}
                self.assertEqual(row_diff(self.deployment_snapshot(minimal_before),
                                          self.deployment_snapshot(minimal_after)), [])

    def test_combined_module_profile_v1_to_v2_and_first_boot_data_directory_passes(self):
        directory_id = '01950000-0000-7000-8000-000000000001'
        for version in (None, '', 'olivares.module.profile.v1'):
            for selected in ([], ['identity', 'knowledge'], ['identity', 'liveingest']):
                for record in ({'id': directory_id}, {'id': directory_id, 'server': 'pg-primary-1'}):
                    with self.subTest(version=version, selected=selected, record=record):
                        before, after = self.module_documents(version, selected)
                        after['data_directory'] = record
                        self.assertEqual(row_diff(self.deployment_snapshot(before),
                                                  self.deployment_snapshot(after)), [])
        # An existing data_directory kept unchanged across a v1-to-v2 migration also passes.
        before, after = self.module_documents('olivares.module.profile.v1', ['identity', 'knowledge'])
        existing = {'id': directory_id, 'server': 'pg-primary-1'}
        before['data_directory'] = copy.deepcopy(existing)
        after['data_directory'] = copy.deepcopy(existing)
        self.assertEqual(row_diff(self.deployment_snapshot(before), self.deployment_snapshot(after)), [])

    def test_data_directory_overwriting_removing_or_sibling_mutation_fails_closed(self):
        id_one = '01950000-0000-7000-8000-000000000001'
        id_two = '01950000-0000-7000-8000-000000000002'
        rec_one = {'id': id_one, 'server': 'pg-primary-1'}
        rec_two = {'id': id_two, 'server': 'pg-primary-1'}
        rec_other_server = {'id': id_one, 'server': 'pg-primary-2'}
        rec_id_only = {'id': id_one}

        # Overwriting or removing an existing data_directory on v2 deployment_settings.
        v2_cases = [
            (self.v2_deployment_document(data_directory=rec_one),
             self.v2_deployment_document(data_directory=rec_two)),
            (self.v2_deployment_document(data_directory=rec_one),
             self.v2_deployment_document(data_directory=rec_other_server)),
            (self.v2_deployment_document(data_directory=rec_one),
             self.v2_deployment_document(data_directory=rec_id_only)),
            (self.v2_deployment_document(data_directory=rec_id_only),
             self.v2_deployment_document(data_directory=rec_one)),
            (self.v2_deployment_document(data_directory=rec_one),
             self.v2_deployment_document()),
        ]
        # Mutating or dropping sibling settings alongside first-boot data_directory recording on v2.
        unseeded_v2 = self.v2_deployment_document()
        for key in ('tracing', 'previews_hidden', 'modules'):
            dropped = self.v2_deployment_document(data_directory=rec_one)
            del dropped[key]
            v2_cases.append((unseeded_v2, dropped))
        mutated_tracing = self.v2_deployment_document(data_directory=rec_one)
        mutated_tracing['tracing']['enabled'] = True
        v2_cases.append((unseeded_v2, mutated_tracing))
        mutated_previews = self.v2_deployment_document(data_directory=rec_one, previews_hidden=False)
        v2_cases.append((unseeded_v2, mutated_previews))
        mutated_modules = self.v2_deployment_document(data_directory=rec_one)
        mutated_modules['modules']['selected'] = ['identity', 'liveingest']
        v2_cases.append((unseeded_v2, mutated_modules))
        mutated_modules_ts = self.v2_deployment_document(data_directory=rec_one)
        mutated_modules_ts['modules']['updated_at'] = '2026-12-25T00:00:00Z'
        v2_cases.append((unseeded_v2, mutated_modules_ts))
        extra_sibling = self.v2_deployment_document(data_directory=rec_one, unexpected='value')
        v2_cases.append((unseeded_v2, extra_sibling))

        for before_doc, after_doc in v2_cases:
            with self.subTest(mode='v2', before=before_doc, after=after_doc):
                failures = row_diff(self.deployment_snapshot(before_doc), self.deployment_snapshot(after_doc))
                self.assertEqual(len(failures), 1)
                self.assertIn('deployment_settings.doc: stored value changed', failures[0])

        # Overwriting, removing, or mutating sibling settings during a v1-to-v2 module migration.
        v1_before, v2_after = self.module_documents()
        v1_seeded = copy.deepcopy(v1_before)
        v1_seeded['data_directory'] = copy.deepcopy(rec_one)
        v2_overwritten = copy.deepcopy(v2_after)
        v2_overwritten['data_directory'] = copy.deepcopy(rec_two)
        v2_server_changed = copy.deepcopy(v2_after)
        v2_server_changed['data_directory'] = copy.deepcopy(rec_other_server)
        v2_removed = copy.deepcopy(v2_after)
        v2_sibling_dropped = copy.deepcopy(v2_after)
        v2_sibling_dropped['data_directory'] = copy.deepcopy(rec_one)
        del v2_sibling_dropped['tracing']
        v2_sibling_mutated = copy.deepcopy(v2_after)
        v2_sibling_mutated['data_directory'] = copy.deepcopy(rec_one)
        v2_sibling_mutated['previews_hidden'] = False
        v2_wrong_modules = copy.deepcopy(v2_after)
        v2_wrong_modules['data_directory'] = copy.deepcopy(rec_one)
        v2_wrong_modules['modules']['selected'] = ['identity', 'liveingest']

        for before_doc, after_doc in (
            (v1_seeded, v2_overwritten),
            (v1_seeded, v2_server_changed),
            (v1_seeded, v2_removed),
            (v1_before, v2_sibling_dropped),
            (v1_before, v2_sibling_mutated),
            (v1_before, v2_wrong_modules),
        ):
            with self.subTest(mode='v1_to_v2', before=before_doc, after=after_doc):
                failures = row_diff(self.deployment_snapshot(before_doc), self.deployment_snapshot(after_doc))
                self.assertEqual(len(failures), 1)
                self.assertIn('deployment_settings.doc: stored value changed', failures[0])

    def test_malformed_data_directory_or_wrong_table_fails_closed(self):
        valid_id = '01950000-a0b1-7c2d-8e3f-000000000001'
        malformed = [
            None,
            valid_id,
            [],
            123,
            {},
            {'server': 'pg-primary-1'},
            {'id': upgrade.NIL_UUID},
            {'id': upgrade.NIL_UUID, 'server': 'pg-primary-1'},
            {'id': valid_id.upper()},
            {'id': 'not-a-uuid'},
            {'id': ''},
            {'id': valid_id + '\n'},
            {'id': ' ' + valid_id},
            {'id': 123},
            {'id': None},
            {'id': valid_id, 'server': ''},
            {'id': valid_id, 'server': '   '},
            {'id': valid_id, 'server': None},
            {'id': valid_id, 'server': 123},
            {'id': valid_id, 'server': True},
            {'id': valid_id, 'extra': 'unexpected'},
            {'id': valid_id, 'server': 'pg-primary-1', 'extra': 'unexpected'},
        ]
        v2_before = self.v2_deployment_document()
        v1_before, v2_migrated = self.module_documents()
        for bad in malformed:
            with self.subTest(bad=bad):
                v2_after = self.v2_deployment_document(data_directory=bad)
                failures = row_diff(self.deployment_snapshot(v2_before), self.deployment_snapshot(v2_after))
                self.assertEqual(len(failures), 1)
                self.assertIn('deployment_settings.doc: stored value changed', failures[0])

                combined_after = copy.deepcopy(v2_migrated)
                combined_after['data_directory'] = bad
                failures = row_diff(self.deployment_snapshot(v1_before), self.deployment_snapshot(combined_after))
                self.assertEqual(len(failures), 1)
                self.assertIn('deployment_settings.doc: stored value changed', failures[0])

        # Wrong table (preferences) or unrecognized settings version never inherits the allowance.
        valid_record = {'id': valid_id, 'server': 'pg-primary-1'}
        self.assertTrue(row_diff(
            self.deployment_snapshot(v2_before, table='preferences'),
            self.deployment_snapshot(self.v2_deployment_document(data_directory=valid_record), table='preferences'),
        ))
        for bad_version in ('', 'olivares.deployment.settings.v2'):
            unrecognized_before = {**v2_before, 'version': bad_version}
            unrecognized_after = {**unrecognized_before, 'data_directory': valid_record}
            self.assertTrue(row_diff(self.deployment_snapshot(unrecognized_before),
                                     self.deployment_snapshot(unrecognized_after)))
        # Changing another column on deployment_settings alongside first-boot recording still fails.
        before_rows = snapshot_rows([('deployment_settings', ['id'], [
            {'id': 'settings', 'tenant_id': 't1', 'doc': json.dumps(v2_before)},
        ])])
        after_rows = snapshot_rows([('deployment_settings', ['id'], [
            {'id': 'settings', 'tenant_id': 't2', 'doc': json.dumps(self.v2_deployment_document(data_directory=valid_record))},
        ])])
        failures = row_diff(before_rows, after_rows)
        self.assertEqual(len(failures), 1)
        self.assertIn('deployment_settings.tenant_id: stored value changed', failures[0])

    def test_first_boot_community_modules_offered_at_recording_passes(self):
        directory_id = '01950000-0000-7000-8000-000000000001'
        record = {'id': directory_id, 'server': 'pg-primary-1'}
        # SQLite upgrade: v2 deployment_settings gains modules_offered_at='community'.
        before = self.v2_deployment_document()
        after = self.v2_deployment_document(modules_offered_at='community')
        self.assertEqual(row_diff(self.deployment_snapshot(before),
                                  self.deployment_snapshot(after)), [])
        # Reordered JSON keys (Go json.Marshal struct field order) also pass.
        reordered = {
            'tracing': {'enabled': False},
            'modules_offered_at': 'community',
            'version': 'olivares.deployment.settings.v1',
            'modules': copy.deepcopy(before['modules']),
            'previews_hidden': True,
        }
        self.assertEqual(row_diff(self.deployment_snapshot(json.dumps(before, sort_keys=False)),
                                  self.deployment_snapshot(json.dumps(reordered, sort_keys=False))), [])
        # PostgreSQL upgrade: combined first-boot data_directory + modules_offered_at='community'.
        combined = self.v2_deployment_document(data_directory=record, modules_offered_at='community')
        self.assertEqual(row_diff(self.deployment_snapshot(before),
                                  self.deployment_snapshot(combined)), [])
        # Already-recorded data_directory preserved while modules_offered_at='community' is added.
        self.assertEqual(row_diff(
            self.deployment_snapshot(self.v2_deployment_document(data_directory=record)),
            self.deployment_snapshot(combined),
        ), [])
        # Already-recorded modules_offered_at preserved while data_directory is added.
        self.assertEqual(row_diff(
            self.deployment_snapshot(after),
            self.deployment_snapshot(combined),
        ), [])
        # Combined v1 -> v2 module migration + modules_offered_at='community' (with and without data_directory).
        v1_before, v2_after = self.module_documents('olivares.module.profile.v1', ['identity', 'knowledge'])
        v2_offer = copy.deepcopy(v2_after)
        v2_offer['modules_offered_at'] = 'community'
        self.assertEqual(row_diff(self.deployment_snapshot(v1_before),
                                  self.deployment_snapshot(v2_offer)), [])
        v2_both = copy.deepcopy(v2_offer)
        v2_both['data_directory'] = record
        self.assertEqual(row_diff(self.deployment_snapshot(v1_before),
                                  self.deployment_snapshot(v2_both)), [])
        # Existing modules_offered_at kept unchanged across v1 -> v2 migration passes.
        v1_offered = copy.deepcopy(v1_before)
        v1_offered['modules_offered_at'] = 'community'
        self.assertEqual(row_diff(self.deployment_snapshot(v1_offered),
                                  self.deployment_snapshot(v2_offer)), [])

    def test_modules_offered_at_overwriting_non_community_or_sibling_mutation_fails_closed(self):
        directory_id = '01950000-0000-7000-8000-000000000001'
        record = {'id': directory_id, 'server': 'pg-primary-1'}
        unseeded = self.v2_deployment_document()
        # Non-community values or malformed types must fail closed.
        for bad in ('', 'business', 'engineer', 'enterprise', 'COMMUNITY', None, True, 123, []):
            with self.subTest(bad=bad):
                failures = row_diff(
                    self.deployment_snapshot(unseeded),
                    self.deployment_snapshot(self.v2_deployment_document(modules_offered_at=bad)),
                )
                self.assertEqual(len(failures), 1)
                self.assertIn('deployment_settings.doc: stored value changed', failures[0])
        # Overwriting or removing an existing modules_offered_at must fail closed.
        for before_doc, after_doc in (
            (self.v2_deployment_document(modules_offered_at='community'),
             self.v2_deployment_document(modules_offered_at='business')),
            (self.v2_deployment_document(modules_offered_at='business'),
             self.v2_deployment_document(modules_offered_at='community')),
            (self.v2_deployment_document(modules_offered_at='community'),
             self.v2_deployment_document()),
            # Without a modules block, offerEditionModules is a no-op and must not write modules_offered_at.
            ({'version': 'olivares.deployment.settings.v1', 'tracing': {'enabled': False}},
             {'version': 'olivares.deployment.settings.v1', 'tracing': {'enabled': False},
              'modules_offered_at': 'community'}),
        ):
            with self.subTest(before=before_doc, after=after_doc):
                failures = row_diff(self.deployment_snapshot(before_doc), self.deployment_snapshot(after_doc))
                self.assertEqual(len(failures), 1)
                self.assertIn('deployment_settings.doc: stored value changed', failures[0])
        # Mutating sibling fields or modules.updated_at alongside modules_offered_at must fail closed.
        mutated_ts = self.v2_deployment_document(modules_offered_at='community')
        mutated_ts['modules']['updated_at'] = '2026-12-27T00:00:00Z'
        mutated_sel = self.v2_deployment_document(modules_offered_at='community')
        mutated_sel['modules']['selected'] = ['identity', 'liveingest']
        mutated_trace = self.v2_deployment_document(data_directory=record, modules_offered_at='community')
        mutated_trace['tracing']['enabled'] = True
        for after_doc in (mutated_ts, mutated_sel, mutated_trace):
            with self.subTest(after=after_doc):
                failures = row_diff(self.deployment_snapshot(unseeded), self.deployment_snapshot(after_doc))
                self.assertEqual(len(failures), 1)
                self.assertIn('deployment_settings.doc: stored value changed', failures[0])
        # Wrong table never inherits the allowance.
        self.assertTrue(row_diff(
            self.deployment_snapshot(unseeded, table='preferences'),
            self.deployment_snapshot(self.v2_deployment_document(modules_offered_at='community'), table='preferences'),
        ))

    def test_composite_key_rows_are_not_overwritten(self):
        rows = [{'tenant': 'a', 'key': 'theme', 'value': 'dark'},
                {'tenant': 'b', 'key': 'theme', 'value': 'light'}]
        before = snapshot_rows([('preferences', ['tenant', 'key'], rows)])
        after = snapshot_rows([('preferences', ['tenant', 'key'], rows[:1])])
        self.assertEqual(len(row_diff(before, after)), 1)

    def test_no_primary_key_duplicates_are_preserved(self):
        row = {'message': 'keep this record'}
        before = snapshot_rows([('records', [], [row, row])])
        after = snapshot_rows([('records', [], [row])])
        self.assertEqual(len(row_diff(before, after)), 1)

    def test_user_setting_change_fails(self):
        before = snapshot_rows([('preferences', ['id'], [{'id': 1, 'value': 'dark'}])])
        after = snapshot_rows([('preferences', ['id'], [{'id': 1, 'value': 'light'}])])
        self.assertTrue(row_diff(before, after))

    def test_timestamp_maintenance_keeps_custom_value(self):
        before = snapshot_rows([('preferences', ['id'], [{'id': 1, 'value': 'dark', 'updated_at': 'old', 'version': 1}])])
        after = snapshot_rows([('preferences', ['id'], [{'id': 1, 'value': 'dark', 'updated_at': 'new', 'version': 2}])])
        self.assertEqual(row_diff(before, after), [])

    def test_observed_use_bookkeeping_is_not_stored_data(self):
        # Authenticated reads after the upgrade stamp these columns on a timing-dependent write.
        def diff(table, before, after):
            keys = ['id']
            return row_diff(snapshot_rows([(table, keys, [before])]), snapshot_rows([(table, keys, [after])]))

        session = {'id': 1, 'name': 'laptop', 'last_used_at': None, 'client_kind': None}
        used = dict(session, last_used_at='2026-11-01T10:00:00Z', client_kind='browser')
        self.assertEqual(diff('auth_sessions', session, used), [])
        self.assertTrue(diff('auth_sessions', session, dict(used, name='renamed')))
        token = {'id': 1, 'name': 'ci', 'revoked': False, 'last_used_at': None}
        self.assertEqual(diff('api_tokens', token, dict(token, last_used_at='2026-11-01T10:00:00Z')), [])
        self.assertTrue(diff('api_tokens', token, dict(token, revoked=True)))

    def test_empty_published_table_is_not_silently_removed(self):
        self.assertEqual(row_diff(snapshot_rows([('records', [], [])]), {}), ['records: table removed'])

    def test_audit_append_updates_head_but_cannot_rewrite_ledger(self):
        before = snapshot_rows([('audit_heads', ['tenant'], [{'tenant': 'a', 'seq': 1, 'hash': 'old'}]),
                                ('audit_events', ['seq'], [{'seq': 1, 'hash': 'keep'}])])
        after = snapshot_rows([('audit_heads', ['tenant'], [{'tenant': 'a', 'seq': 2, 'hash': 'new'}]),
                               ('audit_events', ['seq'], [{'seq': 1, 'hash': 'changed'}, {'seq': 2, 'hash': 'new'}])])
        self.assertEqual(len(row_diff(before, after)), 1)
        self.assertIn('audit_events.hash', row_diff(before, after)[0])

    def test_connection_tenant_context_is_not_a_persisted_record(self):
        self.assertEqual(snapshot_rows([('_scope_tenant', [], [{'tenant_id': 'last connection'}])]), {})

    def org_snapshot(self, settings, tenant_id=upgrade.SYSTEM_TENANT_ID, slug='system', name='System', table='orgs'):
        return snapshot_rows([(table, ['id'], [{
            'id': tenant_id, 'tenant_id': tenant_id, 'slug': slug, 'name': name, 'settings': settings,
        }])])

    def default_dr_schedule(self, retain_days=30, **overrides):
        sched = {
            'enabled': True,
            'cron': '0 2 * * *',
            'verify_cron': '0 3 * * 0',
            'rpo_hours': 24,
            'retain_days': retain_days,
            'require_dual_control_restore': False,
        }
        sched.update(overrides)
        return json.dumps(sched)

    def test_system_org_first_boot_dr_schedule_seeding_passes(self):
        for retain_days in (0, 30):
            for extra in ({}, {'since': '2026-12-14T06:25:00Z'}):
                seeded = self.default_dr_schedule(retain_days=retain_days, **extra)
                cases = [
                    (None, json.dumps({'dr.schedule': seeded})),
                    ('{}', json.dumps({'dr.schedule': seeded})),
                    ({}, {'dr.schedule': seeded}),
                    (json.dumps({'set.issuer': 'https://idp.example'}),
                     json.dumps({'set.issuer': 'https://idp.example', 'dr.schedule': seeded})),
                    ({'set.issuer': 'https://idp.example'},
                     {'set.issuer': 'https://idp.example', 'dr.schedule': seeded}),
                ]
                for before_settings, after_settings in cases:
                    with self.subTest(retain_days=retain_days, extra=extra, before=before_settings, after=after_settings):
                        self.assertEqual(row_diff(self.org_snapshot(before_settings),
                                                  self.org_snapshot(after_settings)), [])

    def test_non_system_org_gaining_dr_schedule_fails(self):
        seeded = json.dumps({'dr.schedule': self.default_dr_schedule()})
        customer_id = '01900000-0000-7000-8000-000000000001'
        for tenant_id, slug in ((customer_id, 'acme'), (customer_id, 'system'), (upgrade.SYSTEM_TENANT_ID, 'acme')):
            with self.subTest(tenant_id=tenant_id, slug=slug):
                failures = row_diff(self.org_snapshot(None, tenant_id=tenant_id, slug=slug),
                                    self.org_snapshot(seeded, tenant_id=tenant_id, slug=slug))
                self.assertEqual(len(failures), 1)
                self.assertIn('orgs.settings: stored value changed', failures[0])

    def test_system_org_modifying_existing_schedule_or_sibling_settings_fails(self):
        default_30 = self.default_dr_schedule(retain_days=30)
        default_0 = self.default_dr_schedule(retain_days=0)
        custom = self.default_dr_schedule(enabled=False)
        cases = [
            # Modifying an existing dr.schedule (even to the default).
            (json.dumps({'dr.schedule': custom}), json.dumps({'dr.schedule': default_30})),
            (json.dumps({'dr.schedule': default_30}), json.dumps({'dr.schedule': default_0})),
            # Removing dr.schedule.
            (json.dumps({'dr.schedule': default_30}), None),
            (json.dumps({'dr.schedule': default_30}), '{}'),
            # Mutating or dropping a sibling setting alongside seeding.
            (json.dumps({'set.issuer': 'https://old.example'}),
             json.dumps({'set.issuer': 'https://new.example', 'dr.schedule': default_30})),
            (json.dumps({'set.issuer': 'https://old.example'}),
             json.dumps({'dr.schedule': default_30})),
            # Adding an extra sibling key alongside seeding.
            (None, json.dumps({'extra': 'value', 'dr.schedule': default_30})),
            # Changing NULL to {} without seeding dr.schedule.
            (None, '{}'),
        ]
        for before_settings, after_settings in cases:
            with self.subTest(before=before_settings, after=after_settings):
                failures = row_diff(self.org_snapshot(before_settings), self.org_snapshot(after_settings))
                self.assertEqual(len(failures), 1)
                self.assertIn('orgs.settings: stored value changed', failures[0])
        # Changing another column on the system org still fails.
        failures = row_diff(self.org_snapshot(None, name='System'),
                            self.org_snapshot(json.dumps({'dr.schedule': default_30}), name='Renamed'))
        self.assertEqual(len(failures), 1)
        self.assertIn('orgs.name: stored value changed', failures[0])
        # Unrelated tables never inherit the orgs.settings allowance.
        self.assertTrue(row_diff(self.org_snapshot(None, table='preferences'),
                                 self.org_snapshot(json.dumps({'dr.schedule': default_30}), table='preferences')))

    def test_system_org_gaining_non_default_dr_schedule_fails(self):
        before = self.org_snapshot(None)
        missing_key = json.loads(self.default_dr_schedule())
        del missing_key['rpo_hours']
        bad_schedules = [
            self.default_dr_schedule(enabled=False),
            self.default_dr_schedule(cron='0 4 * * *'),
            self.default_dr_schedule(verify_cron='0 5 * * 0'),
            self.default_dr_schedule(rpo_hours=12),
            self.default_dr_schedule(retain_days=7),
            self.default_dr_schedule(retain_days=False),
            self.default_dr_schedule(require_dual_control_restore=True),
            self.default_dr_schedule(last_run='2026-12-08T02:00:00Z'),
            self.default_dr_schedule(since=''),
            self.default_dr_schedule(since='not-a-timestamp'),
            self.default_dr_schedule(since=123),
            json.dumps(missing_key),
            'not-json',
            '[]',
            json.loads(self.default_dr_schedule()),  # raw dict instead of JSON string
        ]
        for bad in bad_schedules:
            with self.subTest(bad=bad):
                after = self.org_snapshot(json.dumps({'dr.schedule': bad}))
                failures = row_diff(before, after)
                self.assertEqual(len(failures), 1)
                self.assertIn('orgs.settings: stored value changed', failures[0])


class StoredSecrets(unittest.TestCase):
    """What the published release stored opens after the upgrade and the restore, and a backup holds no planted value."""

    def bundle(self, directory: str, payload: bytes) -> Path:
        path = Path(directory) / 'estate.drbundle'
        with tarfile.open(path, 'w:gz') as archive:
            for name, data in (('manifest.json', b'{"version": 2}'), ('store/snapshot.enc', payload)):
                info = tarfile.TarInfo(name)
                info.size = len(data)
                archive.addfile(info, io.BytesIO(data))
        return path

    def test_the_search_finds_each_spelling_inside_a_bundle_and_nothing_else(self) -> None:
        value = os.urandom(24).hex()
        planted = {'vault-password': value, 'session-secret': os.urandom(24).hex()}
        spelled = {'plain': value.encode(), 'json': json.dumps({'password': value}).encode()}
        for shift in range(3):
            # A value inside a longer base64 text, at each of its three alignments.
            spelled['base64+' + str(shift)] = base64.b64encode(b'p' * shift + value.encode() + b'tail')
            spelled['base64url+' + str(shift)] = base64.urlsafe_b64encode(b'p' * shift + value.encode() + b'tail')
        with tempfile.TemporaryDirectory() as directory:
            for name, payload in spelled.items():
                with self.subTest(spelling=name):
                    self.assertEqual(set(planted_in(self.bundle(directory, b'sealed ' + payload), planted)),
                                     {'vault-password'})
            self.assertEqual(planted_in(self.bundle(directory, os.urandom(4096)), planted), [])

    def open_with(self, reveal_matches: bool, carries: bool, session_matches: bool = True,
                  repeats: int = 1) -> tuple:
        """open_secrets against a stand-in engine: it reveals the planted vault password (or another one) and, on a
        provider test, sends the planted key (or another one) to the provider endpoint, as the engine does."""
        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                              published=Path(__file__), candidate=Path(__file__)))
            fixture.echo = KeyEcho(fixture.opened_key)
            fixture.vault_name, fixture.opened_ref, fixture.folder_ref = 'vault/u1/upgrade-login', 'pr_1', 'ws_1'
            fixture.profile_ref = 'profile-1'
            account = fixture.home / 'account/config'
            account.mkdir(parents=True)
            (account / 'upgrade-account').write_text('upgrade-account-ready')
            frames = []
            held_names = set()
            revealed = fixture.vault_password if reveal_matches else 'another-password'
            sent = fixture.opened_key if carries else 'another-key'

            class Handler(BaseHTTPRequestHandler):
                def do_POST(self) -> None:
                    body = json.loads(self.rfile.read(int(self.headers.get('Content-Length', 0))) or '{}')
                    if self.path == '/v1/m/sessions/runs':
                        name = body.get('name')
                        if name and name in held_names:
                            self.respond({'error': {'message': 'Another session already holds that name'}}, 409)
                            return
                        held_names.add(name)
                        self.respond({'run_ref': 'secret-run'})
                        return
                    if self.path.endswith('/input'):
                        env = dict(fixture.env, CLAUDE_CONFIG_DIR=str(account),
                                   UPGRADE_SESSION_SECRET=fixture.session_secret if session_matches else '')
                        child = subprocess.run([str(fixture.out / 'agent-cli/claude')], env=env,
                                               input=body['line'] + '\n', text=True, capture_output=True)
                        frames.extend(child.stdout.splitlines())
                        self.respond({})
                        return
                    if self.path.endswith('/stop'):
                        self.respond({})
                        return
                    if self.path.startswith('/v1/console/secrets/reveal'):
                        self.respond({'name': fixture.vault_name,
                                      'value': json.dumps({'type': 'login', 'password': revealed})})
                        return
                    urllib.request.urlopen(urllib.request.Request(fixture.echo.url + '/v1/models',
                                                                  headers={'x-api-key': sent}), timeout=5).read()
                    self.respond({'provider_ref': 'pr_1'})

                def do_GET(self) -> None:
                    if '/attach?' in self.path:
                        self.send_response(200)
                        self.end_headers()
                        for line in frames:
                            self.wfile.write(('data:' + json.dumps({'line': line}) + '\n\n').encode())
                        return
                    if self.path.startswith('/v1/console/secrets'):
                        self.respond({'secrets': [{'name': fixture.vault_name},
                                                  {'name': 'env/UPGRADE_SESSION_SECRET'}]})
                        return
                    self.respond({'path': 'keep.md', 'encoding': 'base64',
                                  'content': base64.b64encode(upgrade.FOLDER_TEXT.encode()).decode()})

                def respond(self, body: object, status: int = 200) -> None:
                    self.send_response(status)
                    self.end_headers()
                    self.wfile.write(json.dumps(body).encode())

                def log_message(self, *args: object) -> None:
                    pass

            with HTTPServer(('127.0.0.1', 0), Handler) as server:
                threading.Thread(target=server.serve_forever, daemon=True).start()
                fixture.origin = 'http://127.0.0.1:' + str(server.server_port)
                error = None
                try:
                    for _ in range(repeats):
                        fixture.open_secrets('candidate')
                except RuntimeError as failure:
                    error = str(failure)
                finally:
                    server.shutdown()
                    fixture.echo.close()
            return error, fixture.result['opened']['candidate']

    def test_a_listed_session_secret_that_cannot_open_fails(self) -> None:
        error, opened = self.open_with(reveal_matches=True, carries=True, session_matches=False)
        self.assertIsNotNone(error, 'listing the secret name did not prove its value opened in a session')

    def test_every_stored_secret_opens(self) -> None:
        error, opened = self.open_with(reveal_matches=True, carries=True)
        self.assertIsNone(error)
        self.assertEqual(len(opened), 6)
        self.assertTrue(opened['session secret is stored'])
        self.assertTrue(all(opened.values()), opened)

    def test_a_session_secret_is_left_out_only_when_the_edition_refuses_to_store_it(self) -> None:
        refused = {'edition_required': False, 'forbidden': None}
        for code, planted in refused.items():
            with self.subTest(code=code), tempfile.TemporaryDirectory() as directory:
                fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                                  published=Path(__file__), candidate=Path(__file__)))
                fixture.folders = Path(directory)
                fixture.echo = SimpleNamespace(url='https://127.0.0.1:1')

                def call(method, path, body=None, *args, **kwargs):
                    if method == 'PUT' and body['name'].startswith('env/'):
                        return 403, {'error': {'code': code, 'message': 'no'}}
                    return 200, {'provider_ref': 'pr_1', 'workspace_ref': 'ws_1'}

                with patch.object(fixture, 'call', side_effect=call), patch.object(fixture, 'open_secrets') as opened:
                    if planted is None:
                        with self.assertRaisesRegex(RuntimeError, 'PUT env/ secret: HTTP 403'):
                            fixture.store_secrets({'user_id': 'owner'}, {'id': 'ws'})
                        opened.assert_not_called()
                    else:
                        fixture.store_secrets({'user_id': 'owner'}, {'id': 'ws'})
                        opened.assert_called_once()
                        self.assertFalse(fixture.session_secret_planted)

    def test_session_secret_opens_again_after_an_earlier_probe(self) -> None:
        error, opened = self.open_with(reveal_matches=True, carries=True, repeats=2)
        self.assertIsNone(error, 'an earlier stopped probe must not prevent another value check')
        self.assertTrue(opened['session secret opens in a session'])

    def test_a_vault_item_that_reveals_another_value_and_a_key_that_never_arrives_fail(self) -> None:
        error, opened = self.open_with(reveal_matches=False, carries=False)
        self.assertEqual(error, 'vault item reveals its value, provider key reaches its provider: no')
        self.assertFalse(opened['vault item reveals its value'])
        self.assertTrue(opened['folder serves its file'])


class RestoreIndependence(unittest.TestCase):
    def test_source_returns_when_the_target_recreates_its_old_path(self):
        for fails in (False, True):
            with self.subTest(fails=fails), tempfile.TemporaryDirectory() as directory:
                fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                                  published=Path(__file__), candidate=Path(__file__)))
                source = fixture.home
                (source / 'original').write_text('source state')

                @upgrade.without_source
                def restore(target):
                    self.assertFalse(source.exists())
                    source.mkdir()
                    (source / 'target-scratch').write_text('created by the restored server')
                    if fails:
                        raise RuntimeError('restore deliberately failed')

                with patch.object(fixture, 'stop'):
                    if fails:
                        with self.assertRaisesRegex(RuntimeError, 'restore deliberately failed'):
                            restore(fixture)
                    else:
                        restore(fixture)
                self.assertEqual((source / 'original').read_text(), 'source state')
                self.assertFalse((source / 'target-scratch').exists())
                self.assertFalse((fixture.out / 'fixture-offline').exists())

    def test_temporary_credentials_are_removed_on_both_exits(self):
        for fail in (False, True):
            with self.subTest(fail=fail):
                leftovers = []
                published = {'/v1/users': (500, {})} if fail else None
                rc, _, _, _, _ = ModuleReads().run_upgrade(published=published, credential_leftovers=leftovers)
                self.assertEqual(rc, int(fail))
                self.assertEqual(leftovers, [], 'temporary credentials survived the gate')

    def test_a_run_keeps_its_results_and_each_servers_host_record_scrubbed_and_nothing_else(self):
        """What the workflow keeps of a red run is this directory: the results, the engines' logs and each server's
        own check of the host, scrubbed. No credential, key, store or folder of the temporary servers is in it."""
        for fail in (False, True):
            with self.subTest(fail=fail):
                kept = {}
                published = {'/v1/users': (500, {})} if fail else None
                rc, _, _, _, _ = ModuleReads().run_upgrade(published=published, kept=kept)
                self.assertEqual(rc, int(fail))
                password = kept.pop('password')
                self.assertEqual(sorted(kept), ['process-view.fixture.json', 'process-view.second-server.json',
                                                'process-view.third-server.json', 'result.json'])
                for name in ('fixture', 'second-server', 'third-server'):
                    record = json.loads(kept['process-view.' + name + '.json'])
                    self.assertEqual(record, {'available': False, 'deployment': 'host',
                                              'refusal': 'unshare: operation not permitted <redacted>'})
                for name, text in kept.items():
                    self.assertNotIn(password, text, name + ' kept a secret of the run')

    def test_a_host_record_that_cannot_be_kept_never_stops_the_removal(self):
        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                              published=Path(__file__), candidate=Path(__file__)))
            record = fixture.home / 'data' / upgrade.PROCESS_VIEW_CHECK
            record.parent.mkdir(parents=True)
            record.mkdir()  # not a file: it cannot be read
            (fixture.out / 'process-view.second-server.json').mkdir()  # nor written over
            (fixture.out / 'second-server' / 'data').mkdir(parents=True)
            (fixture.out / 'second-server' / 'data' / upgrade.PROCESS_VIEW_CHECK).write_text('{}')
            fixture.keep_host_records()
            self.assertEqual(sorted(p.name for p in fixture.out.glob('process-view.*')),
                             ['process-view.second-server.json'])
            self.assertTrue((fixture.out / 'process-view.second-server.json').is_dir())

    def test_a_stopped_engines_log_is_kept_scrubbed(self):
        """The engine's own output is kept as <label>.log when it stops, with every secret of the run redacted: the
        workflow keeps that directory of a red run."""
        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                              published=Path(__file__), candidate=Path(__file__)))
            secret = 'run-secret-' + uuid.uuid4().hex
            fixture.secrets.append(secret)
            fixture.label = 'published'
            (fixture.out / 'published.raw').write_text('listening\nsigned in with ' + secret + ' and olst_Abc123\n')
            fixture.process = subprocess.Popen(['true'])
            fixture.process.wait()
            fixture.stop()
            log = (fixture.out / 'published.log').read_text()
            self.assertNotIn(secret, log)
            self.assertNotIn('olst_Abc123', log)
            self.assertEqual(log, 'listening\nsigned in with <redacted> and <redacted>\n')
            self.assertFalse((fixture.out / 'published.raw').exists())
            self.assertIsNone(fixture.process)

    def test_a_turn_requires_the_restored_account_state_on_each_store(self):
        for database in ('sqlite', 'postgres'):
            with self.subTest(database=database), tempfile.TemporaryDirectory() as directory:
                fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database=database,
                                                  published=Path(__file__), candidate=Path(__file__)))
                account = fixture.home / 'account/config'
                account.mkdir(parents=True)
                env = dict(fixture.env, CLAUDE_CONFIG_DIR=str(account))
                run = subprocess.run([str(fixture.out / 'agent-cli/claude')], input='turn\n',
                                     text=True, capture_output=True, env=env)
                self.assertNotIn(upgrade.journey.REPLY, run.stdout,
                                 'the session answered without restored account state')

    def test_restore_gate_fails_when_account_state_is_left_out(self):
        for database in ('sqlite', 'postgres'):
            for omit_account in (False, True):
                with self.subTest(database=database, omit_account=omit_account), tempfile.TemporaryDirectory() as directory:
                    fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database=database,
                                                      published=Path(__file__), candidate=Path(__file__)))
                    source = fixture.home
                    account = fixture.folders / 'upgrade/account/config'
                    account.mkdir(parents=True)
                    (account / 'upgrade-account').write_text('upgrade-account-ready')
                    fixture.bundle = fixture.keys / 'bundle'
                    fixture.run_ref, fixture.database = 'kept-run', 'disposable'
                    fixture.result['session_events'] = {'published': 1}
                    fixture.result['dr'] = {}
                    frames = []

                    def restore_command(binary, argv):
                        self.assertFalse(source.exists())
                        if str(fixture.keys / 'dr-passphrase') not in argv:
                            return 1, 'backup passphrase required'
                        # A restore that loses only the account files must fail the gate,
                        # even with its profile row, run and durable event still present.
                        shutil.copytree(fixture.out / 'fixture-folders', fixture.folders,
                                        ignore=shutil.ignore_patterns('account') if omit_account else None)
                        return 0, 'restored'

                    def call(method, path, body=None, **kwargs):
                        if path.endswith('/input'):
                            child = subprocess.run([str(fixture.out / 'agent-cli/claude')],
                                                   input=body['line'] + '\n', text=True, capture_output=True,
                                                   env=dict(fixture.env, CLAUDE_CONFIG_DIR=str(account)))
                            frames.extend(child.stdout.splitlines())
                        if path.endswith('/runs'):
                            return 200, {'items': [{'run_ref': 'kept-run', 'name': 'upgrade-session'}]}
                        if path.endswith('/events'):
                            return 200, {'items': [{'event': 'kept'}]}
                        return 200, {}

                    with contextlib.ExitStack() as stack:
                        for name in ('provision', 'start', 'login', 'sign_in', 'step_up', 'open_secrets', 'audit_verify'):
                            stack.enter_context(patch.object(fixture, name))
                        stack.enter_context(patch.object(fixture, 'target_state', return_value=[]))
                        stack.enter_context(patch.object(fixture, 'rows', return_value={}))
                        stack.enter_context(patch.object(fixture, 'cli', side_effect=restore_command))
                        stack.enter_context(patch.object(fixture, 'call', side_effect=call))
                        stack.enter_context(patch.object(fixture, 'frames', side_effect=lambda ref: list(frames)))
                        stack.enter_context(patch('upgrade.time.sleep'))
                        stack.enter_context(patch.dict(os.environ, USERSPACE_POSTGRES_DSN='postgres://localhost/disposable'))
                        fixture.restore({}, {})
                    self.assertTrue(source.is_dir())
                    self.assertEqual((account / 'upgrade-account').read_text(), 'upgrade-account-ready')
                    if omit_account:
                        self.assertEqual(fixture.result['failures'],
                                         ['the session on the restored server: no answer to a turn'])
                    else:
                        self.assertEqual(fixture.result['failures'], [])
                        self.assertEqual(fixture.result['session']['restored'], 'answered a turn')

    def test_older_postgres_restore_uses_the_supplemental_backup_without_source_folders(self):
        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='postgres',
                                              published=Path(__file__), candidate=Path(__file__)))
            fixture.database = 'disposable'
            account = fixture.folders / 'upgrade/account/config'
            account.mkdir(parents=True)
            (account / 'upgrade-account').write_text('upgrade-account-ready')
            with patch.object(fixture, 'cli', return_value=(0, 'copy the registered folders separately')):
                fixture.backup(fixture.args.published)
            fixture.folders.rename(Path(directory) / 'source-folders-offline')

            def restore_command(*args):
                self.assertEqual((account / 'upgrade-account').read_text(), 'upgrade-account-ready')
                raise RuntimeError('restore deliberately stopped after supplemental files')

            with patch.object(fixture, 'provision'), patch.object(fixture, 'cli', side_effect=restore_command), \
                    patch.dict(os.environ, USERSPACE_POSTGRES_DSN='postgres://localhost/disposable'):
                with self.assertRaisesRegex(RuntimeError, 'restore deliberately stopped after supplemental files'):
                    fixture.restore_published({})

    def test_restore_hides_the_source_and_returns_it_even_on_failure(self):
        for database in ('sqlite', 'postgres'):
            for leg in ('restore', 'restore_published'):
                with self.subTest(database=database, leg=leg), tempfile.TemporaryDirectory() as directory:
                    fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database=database,
                                                      published=Path(__file__), candidate=Path(__file__)))
                    source = fixture.home
                    fixture.folders.mkdir()
                    original = fixture.folders / 'source-file'
                    original.write_text('kept on the source')
                    fixture.bundle = fixture.published_bundle = fixture.keys / 'bundle'
                    fixture.result['older_bundle'] = {}
                    def restore_command(*args):
                        self.assertFalse(source.exists(), 'restore can still read the source machine')
                        raise RuntimeError('restore deliberately failed')
                    with patch.object(fixture, 'provision'), patch.object(fixture, 'target_state', return_value=[]), \
                            patch.object(fixture, 'cli', side_effect=restore_command), \
                            patch.dict(os.environ, USERSPACE_POSTGRES_DSN='postgres://localhost/disposable'):
                        fixture.database = 'disposable'
                        with self.assertRaisesRegex(RuntimeError, 'restore deliberately failed'):
                            if leg == 'restore':
                                fixture.restore({}, {})
                            else:
                                fixture.restore_published({})
                    self.assertTrue(source.is_dir(), 'failed restore did not return the source tree')
                    self.assertEqual(original.read_text(), 'kept on the source')

    def test_provision_removes_its_password_on_success_and_failure(self):
        for fails in (False, True):
            with self.subTest(fails=fails), tempfile.TemporaryDirectory() as directory:
                fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='postgres',
                                                  published=Path(__file__), candidate=Path(__file__)))
                with patch.dict(os.environ, USERSPACE_POSTGRES_DSN='postgres://localhost/disposable'), \
                        patch.object(fixture, 'command', side_effect=RuntimeError('init failed') if fails else None):
                    try:
                        fixture.provision()
                    except RuntimeError:
                        if not fails:
                            raise
                self.assertFalse((fixture.home / 'db-password').exists(), 'provision retained a password')
                self.assertEqual(list(fixture.keys.glob('db-password-*')), [])

    def test_pg_query_uses_staged_pg_bindir_and_scrubs_errors(self):
        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='postgres',
                                              published=Path(__file__), candidate=Path(__file__)))
            fixture.database = 'userspace_test'
            staged = Path(directory) / 'staged-pg16'
            seen = []

            def fake_run(argv, **kwargs):
                seen.append(argv)
                return SimpleNamespace(returncode=0, stdout='ok\n', stderr='')

            with patch.dict(os.environ, {'USERSPACE_POSTGRES_DSN': 'postgres://u:pw@127.0.0.1:5432/postgres',
                                         'USERSPACE_PG_BINDIR': str(staged)}), \
                    patch('upgrade.subprocess.run', side_effect=fake_run):
                self.assertEqual(fixture.pg_query('SELECT 1'), ['ok'])
            self.assertEqual(seen[0][0], str(staged / 'psql'))

            fixture.secrets.append('secret-token-value')
            fail_run = SimpleNamespace(returncode=2, stdout='', stderr='psql: error: secret-token-value rejected\n')
            with patch.dict(os.environ, {'USERSPACE_POSTGRES_DSN': 'postgres://u:pw@127.0.0.1:5432/postgres',
                                         'USERSPACE_PG_BINDIR': str(staged)}), \
                    patch('upgrade.subprocess.run', return_value=fail_run):
                with self.assertRaisesRegex(RuntimeError, r'fixture PostgreSQL snapshot failed: psql: error: <redacted> rejected'):
                    fixture.pg_query('SELECT 1')

    def test_first_release_seeds_backs_up_and_restores_candidate_without_published(self):
        for database in ('sqlite', 'postgres'):
            with self.subTest(database=database):
                posted = []
                posted_before_session = []

                class Handler(BaseHTTPRequestHandler):
                    def do_GET(self) -> None:
                        self.send_response(200)
                        self.end_headers()
                        self.wfile.write(b'[]')

                    def do_POST(self) -> None:
                        self.rfile.read(int(self.headers.get('Content-Length', 0)))
                        posted.append(self.path)
                        status, body = seat_answer(self.path) or (200 if 'work-items' in self.path else 201,
                                                                  {'id': 'workspace', 'ref': 'ppf_1'})
                        self.send_response(status)
                        self.end_headers()
                        self.wfile.write(json.dumps(body).encode())

                    def log_message(self, *args: object) -> None:
                        pass

                with tempfile.TemporaryDirectory() as directory, HTTPServer(('127.0.0.1', 0), Handler) as server:
                    thread = threading.Thread(target=server.serve_forever, daemon=True)
                    thread.start()
                    try:
                        fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database=database,
                                                          published=None, candidate=Path(__file__), first_release=True))
                        fixture.origin = 'http://127.0.0.1:' + str(server.server_port)
                        fixture.database = 'userspace_test'
                        ceremony = Mock(returncode=0, pid=12345)
                        ceremony.communicate.return_value = ('{"aal":3}', '')
                        rows = snapshot_rows([('preferences', ['id'], [{'id': 1, 'value': 'keep'}])])
                        with contextlib.ExitStack() as stack:
                            starts = stack.enter_context(patch.object(fixture, 'start'))
                            provisions = stack.enter_context(patch.object(fixture, 'provision'))
                            inventory = stack.enter_context(patch.object(fixture, 'install_inventory'))
                            backups = stack.enter_context(patch.object(fixture, 'backup'))
                            restores = stack.enter_context(patch.object(fixture, 'restore'))
                            audit = stack.enter_context(patch.object(fixture, 'audit_verify'))
                            secrets = stack.enter_context(patch.object(fixture, 'store_secrets'))
                            sessions = stack.enter_context(patch.object(
                                fixture, 'session', side_effect=lambda label: posted_before_session.extend(posted)))
                            sign_ins = stack.enter_context(patch.object(fixture, 'sign_in'))
                            stack.enter_context(patch.object(fixture, 'stop'))
                            stack.enter_context(patch.object(fixture, 'login', return_value={'user_id': 'owner'}))
                            stack.enter_context(patch.object(fixture, 'rows', return_value=rows))
                            stack.enter_context(patch.object(fixture, 'core_version', return_value=30))
                            stack.enter_context(patch('upgrade.subprocess.Popen', return_value=ceremony))
                            stack.enter_context(patch('upgrade.os.killpg'))
                            stack.enter_context(contextlib.redirect_stdout(io.StringIO()))
                            rc = fixture.run()
                        result = json.loads((fixture.out / 'result.json').read_text())
                        self.assertEqual(rc, 0, result)
                        self.assertTrue(result['complete'])
                        self.assertIsNone(result['published_sha256'])
                        self.assertEqual(result['core_schema'], {'candidate': 30})
                        self.assertEqual([c.args[1] for c in starts.call_args_list],
                                         ['candidate', 'candidate-restart' if database == 'sqlite' else 'candidate-app-owner'])
                        self.assertEqual(provisions.call_count, 1 if database == 'postgres' else 0)
                        self.assertEqual(inventory.call_count, 1 if database == 'postgres' else 0)
                        backups.assert_called_once_with(Path(__file__))
                        audit.assert_called_once_with(Path(__file__), 'candidate')
                        secrets.assert_called_once()
                        self.assertEqual(secrets.call_args.args[2], 'candidate')
                        sessions.assert_called_once_with('candidate')
                        # The second person exists before the session: it runs on the administrator's own seat.
                        seat = ['/v1/m/sessions/provider-accounts/ppf_1/adopt', '/v1/m/sessions/provider-accounts/ppf_1/claim']
                        self.assertEqual([path for path in posted_before_session if path in seat], seat)
                        self.assertLess(posted_before_session.index('/v1/users'), posted_before_session.index(seat[1]))
                        sign_ins.assert_called_once_with('candidate')
                        restores.assert_called_once()
                    finally:
                        server.shutdown()

    def test_first_release_tolerates_community_engineer_edition_refusals_only(self):
        edition_body = json.dumps({'error': {'code': 'edition_required', 'message': 'Engineer required'}}).encode()
        forbidden_body = json.dumps({'error': {'code': 'forbidden', 'message': 'denied'}}).encode()
        engineer_routes = (
            ('/v1/m/sessions/work-items', '/v1/m/sessions/work-items?mode=apply'),
            ('/v1/m/sessions/templates', '/v1/m/sessions/templates'),
        )
        for first_release in (True, False):
            for get_path, post_path in engineer_routes:
                for code_body, should_pass in ((edition_body, True), (forbidden_body, False)):
                    with self.subTest(first_release=first_release, route=get_path, should_pass=should_pass):
                        class Handler(BaseHTTPRequestHandler):
                            def do_GET(self) -> None:
                                if self.path == get_path:
                                    self.send_response(403)
                                    self.end_headers()
                                    self.wfile.write(code_body)
                                    return
                                self.send_response(200)
                                self.end_headers()
                                self.wfile.write(b'[]')

                            def do_POST(self) -> None:
                                self.rfile.read(int(self.headers.get('Content-Length', 0)))
                                if self.path == post_path:
                                    self.send_response(403)
                                    self.end_headers()
                                    self.wfile.write(code_body)
                                    return
                                status, body = seat_answer(self.path) or (
                                    200 if 'work-items' in self.path else 201,
                                    {'id': 'workspace', 'ref': 'ppf_1'},
                                )
                                self.send_response(status)
                                self.end_headers()
                                self.wfile.write(json.dumps(body).encode())

                            def log_message(self, *args: object) -> None:
                                pass

                        with tempfile.TemporaryDirectory() as directory, HTTPServer(('127.0.0.1', 0), Handler) as server:
                            thread = threading.Thread(target=server.serve_forever, daemon=True)
                            thread.start()
                            try:
                                fixture = Upgrade(SimpleNamespace(
                                    output=Path(directory) / 'upgrade', database='sqlite',
                                    published=None if first_release else Path(__file__),
                                    candidate=Path(__file__), first_release=first_release))
                                fixture.origin = 'http://127.0.0.1:' + str(server.server_port)
                                ceremony = Mock(returncode=0, pid=12345)
                                ceremony.communicate.return_value = ('{"aal":3}', '')
                                rows = snapshot_rows([('preferences', ['id'], [{'id': 1, 'value': 'keep'}])])
                                with contextlib.ExitStack() as stack:
                                    stack.enter_context(patch.object(fixture, 'start'))
                                    stack.enter_context(patch.object(fixture, 'stop'))
                                    stack.enter_context(patch.object(fixture, 'backup'))
                                    stack.enter_context(patch.object(fixture, 'restore'))
                                    stack.enter_context(patch.object(fixture, 'restore_published'))
                                    stack.enter_context(patch.object(fixture, 'audit_verify'))
                                    stack.enter_context(patch.object(fixture, 'store_secrets'))
                                    stack.enter_context(patch.object(fixture, 'open_upgraded'))
                                    stack.enter_context(patch.object(fixture, 'command', return_value=[]))
                                    stack.enter_context(patch.object(fixture, 'session'))
                                    stack.enter_context(patch.object(fixture, 'sign_in'))
                                    stack.enter_context(patch.object(fixture, 'login', return_value={'user_id': 'owner'}))
                                    stack.enter_context(patch.object(fixture, 'rows', return_value=rows))
                                    stack.enter_context(patch.object(fixture, 'core_version', return_value=30))
                                    stack.enter_context(patch('upgrade.subprocess.Popen', return_value=ceremony))
                                    stack.enter_context(patch('upgrade.os.killpg'))
                                    stack.enter_context(contextlib.redirect_stdout(io.StringIO()))
                                    rc = fixture.run()
                                result = json.loads((fixture.out / 'result.json').read_text())
                                if should_pass:
                                    self.assertEqual(rc, 0, result)
                                    self.assertTrue(result['complete'])
                                    if first_release:
                                        self.assertEqual(fixture.backup_reads[get_path][0], 403)
                                else:
                                    self.assertNotEqual(rc, 0)
                                    self.assertFalse(result['complete'])
                            finally:
                                server.shutdown()

    def test_first_release_still_rejects_edition_required_on_community_routes(self):
        edition_body = json.dumps({'error': {'code': 'edition_required', 'message': 'unexpected'}}).encode()
        for community_path in ('/v1/m/governance/policies', '/v1/users'):
            with self.subTest(path=community_path):
                class Handler(BaseHTTPRequestHandler):
                    def do_GET(self) -> None:
                        self.send_response(200)
                        self.end_headers()
                        self.wfile.write(b'[]')

                    def do_POST(self) -> None:
                        self.rfile.read(int(self.headers.get('Content-Length', 0)))
                        if self.path == community_path:
                            self.send_response(403)
                            self.end_headers()
                            self.wfile.write(edition_body)
                            return
                        status, body = seat_answer(self.path) or (
                            200 if 'work-items' in self.path else 201,
                            {'id': 'workspace', 'ref': 'ppf_1'},
                        )
                        self.send_response(status)
                        self.end_headers()
                        self.wfile.write(json.dumps(body).encode())

                    def log_message(self, *args: object) -> None:
                        pass

                with tempfile.TemporaryDirectory() as directory, HTTPServer(('127.0.0.1', 0), Handler) as server:
                    thread = threading.Thread(target=server.serve_forever, daemon=True)
                    thread.start()
                    try:
                        fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                                          published=None, candidate=Path(__file__), first_release=True))
                        fixture.origin = 'http://127.0.0.1:' + str(server.server_port)
                        ceremony = Mock(returncode=0, pid=12345)
                        ceremony.communicate.return_value = ('{"aal":3}', '')
                        rows = snapshot_rows([('preferences', ['id'], [{'id': 1, 'value': 'keep'}])])
                        with contextlib.ExitStack() as stack:
                            stack.enter_context(patch.object(fixture, 'start'))
                            stack.enter_context(patch.object(fixture, 'stop'))
                            stack.enter_context(patch.object(fixture, 'backup'))
                            stack.enter_context(patch.object(fixture, 'restore'))
                            stack.enter_context(patch.object(fixture, 'audit_verify'))
                            stack.enter_context(patch.object(fixture, 'store_secrets'))
                            stack.enter_context(patch.object(fixture, 'session'))
                            stack.enter_context(patch.object(fixture, 'sign_in'))
                            stack.enter_context(patch.object(fixture, 'login', return_value={'user_id': 'owner'}))
                            stack.enter_context(patch.object(fixture, 'rows', return_value=rows))
                            stack.enter_context(patch.object(fixture, 'core_version', return_value=30))
                            stack.enter_context(patch('upgrade.subprocess.Popen', return_value=ceremony))
                            stack.enter_context(patch('upgrade.os.killpg'))
                            stack.enter_context(contextlib.redirect_stdout(io.StringIO()))
                            rc = fixture.run()
                        result = json.loads((fixture.out / 'result.json').read_text())
                        self.assertNotEqual(rc, 0)
                        self.assertFalse(result['complete'])
                        self.assertEqual(result['failures'], [f'POST {community_path}: HTTP 403'])
                    finally:
                        server.shutdown()

    def test_the_seed_workspace_is_the_default_one_only_when_the_edition_refuses_departments(self):
        edition = (403, {'error': {'code': 'edition_required', 'message': 'Business required'}})
        forbidden = (403, {'error': {'code': 'forbidden', 'message': 'denied'}})
        default = {'id': 'ws_default', 'slug': 'default', 'settings': {'kept': 'before'}}
        settings = {'custom_value': 'keep-this-setting', 'credential_ref': 'store:upgrade-test'}

        def seed(created, items):
            calls = []

            def call(method, path, body=None, expected=None, **kwargs):
                calls.append((method, path, body))
                return {'POST': created, 'GET': (200, {'items': items}), 'PATCH': (200, {**default, **(body or {})})}[method]

            with tempfile.TemporaryDirectory() as directory:
                fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                                  published=Path(__file__), candidate=Path(__file__)))
                with patch.object(fixture, 'call', side_effect=call):
                    return fixture.seed_workspace(), calls

        workspace, calls = seed((201, {'id': 'ws_new'}), [])
        self.assertEqual((workspace['id'], [method for method, _, _ in calls]), ('ws_new', ['POST']))
        workspace, calls = seed(edition, [{'id': 'ws_other', 'slug': 'other'}, default])
        self.assertEqual(workspace['id'], 'ws_default')
        self.assertEqual(calls[-1], ('PATCH', '/v1/workspaces/ws_default', {'settings': {'kept': 'before', **settings}}))
        with self.assertRaisesRegex(RuntimeError, 'POST /v1/workspaces: HTTP 403'):
            seed(forbidden, [default])
        with self.assertRaisesRegex(RuntimeError, '0 default workspaces'):
            seed(edition, [])

    def test_first_release_session_secret_attach_tolerates_edition_required_only(self):
        edition_body = {'error': {'code': 'edition_required', 'message': 'Engineer required'}}
        forbidden_body = {'error': {'code': 'forbidden', 'message': 'denied'}}
        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                              published=None, candidate=Path(__file__), first_release=True))
            fixture.profile_ref = 'ppf_1'
            fixture.folder_ref = 'ws_1'
            with patch.object(fixture, 'call', return_value=(403, edition_body)):
                self.assertIsNone(fixture.session_secret_opens())
            with patch.object(fixture, 'call', return_value=(403, forbidden_body)):
                self.assertFalse(fixture.session_secret_opens())
            upgrade_fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade2', database='sqlite',
                                                      published=Path(__file__), candidate=Path(__file__)))
            upgrade_fixture.profile_ref = 'ppf_1'
            upgrade_fixture.folder_ref = 'ws_1'
            with patch.object(upgrade_fixture, 'call', return_value=(403, edition_body)):
                self.assertIsNone(upgrade_fixture.session_secret_opens())
            with patch.object(upgrade_fixture, 'call', return_value=(403, forbidden_body)):
                self.assertFalse(upgrade_fixture.session_secret_opens())


class SubscriptionSeat(unittest.TestCase):
    """A tool's own login is a subscription seat: once a second person exists, Community runs it only for its owner."""

    @staticmethod
    def answering(claim: tuple, posted: list):
        def call(method, path, body=None, expected=None, **kwargs):
            posted.append(path)
            if path.endswith('/claim'):
                status, answer = claim
            else:
                created = 201 if method == 'POST' and path.endswith(('/provider-profiles', '/templates', '/v1/workspaces')) else 200
                status, answer = seat_answer(path) or (expected or created, {'id': 'workspace', 'ref': 'ppf_1',
                                                                             'run_ref': 'run_1'})
            if expected is not None and status != expected:
                raise RuntimeError(method + ' ' + path + ': HTTP ' + str(status))
            return status, answer
        return call

    def test_a_login_the_edition_does_not_name_is_claimed_after_a_restart(self):
        edition = (403, {'error': {'code': 'edition_required', 'message': 'Engineer required'}})
        forbidden = (403, {'error': {'code': 'forbidden', 'message': 'denied'}})
        for adopt, database, expected in (
                ((200, {}), 'sqlite', ['adopt', 'claim']),
                (edition, 'sqlite', ['adopt', 'stop', 'start', 'login', 'step_up', 'claim']),
                (edition, 'postgres', ['adopt', 'stop', 'install_inventory', 'start', 'login', 'step_up', 'claim']),
                (forbidden, 'sqlite', None)):
            with self.subTest(adopt=adopt, database=database), tempfile.TemporaryDirectory() as directory:
                fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database=database,
                                                  published=Path(__file__), candidate=Path(__file__)))
                did = []

                def call(method, path, body=None, **kwargs):
                    did.append(path.rsplit('/', 1)[1])
                    return adopt if path.endswith('/adopt') else (200, {'owner_id': 'owner'})

                with contextlib.ExitStack() as stack:
                    stack.enter_context(patch.object(fixture, 'call', side_effect=call))
                    for name in ('stop', 'install_inventory', 'start', 'login', 'step_up'):
                        stack.enter_context(patch.object(fixture, name, side_effect=lambda *a, name=name: did.append(name)))
                    if expected is None:
                        with self.assertRaisesRegex(RuntimeError, 'adopt: HTTP 403'):
                            fixture.own_seat('ppf_1', {'user_id': 'owner'}, Path(__file__), 'published')
                    else:
                        fixture.own_seat('ppf_1', {'user_id': 'owner'}, Path(__file__), 'published')
                        self.assertEqual(did, expected)

    def test_the_seed_runs_its_session_on_the_administrators_own_seat(self):
        refused = (409, {'error': {'code': 'conflict', 'message': 'you already have an account of this tool'}})
        for claim, claimed in (((200, {'owner_id': 'owner'}), True), (refused, False),
                               ((200, {'account_ref': 'ppf_1'}), False), ((200, {'owner_id': 'someone-else'}), False)):
            with self.subTest(claim=claim), tempfile.TemporaryDirectory() as directory:
                fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                                  published=None, candidate=Path(__file__), first_release=True))
                posted, at_session = [], []
                with contextlib.ExitStack() as stack:
                    for name in ('start', 'stop', 'step_up', 'sign_in', 'store_secrets'):
                        stack.enter_context(patch.object(fixture, name))
                    stack.enter_context(patch.object(fixture, 'login', return_value={'user_id': 'owner'}))
                    stack.enter_context(patch.object(fixture, 'call', side_effect=self.answering(claim, posted)))
                    stack.enter_context(patch.object(fixture, 'session',
                                                     side_effect=lambda label: at_session.extend(posted)))
                    if claimed:
                        fixture.seed_estate(Path(__file__), 'candidate')
                    else:
                        with self.assertRaisesRegex(RuntimeError, 'could not claim the subscription seat'):
                            fixture.seed_estate(Path(__file__), 'candidate')
                if claimed:
                    self.assertIn('/v1/users', at_session)
                    self.assertLess(at_session.index('/v1/m/sessions/provider-accounts/ppf_1/adopt'),
                                    at_session.index('/v1/m/sessions/provider-accounts/ppf_1/claim'))
                else:
                    self.assertEqual(at_session, [], 'a session ran on a seat the administrator does not own')

    @staticmethod
    def write_bundle(path: Path, keys: list | None) -> Path:
        path.parent.mkdir(parents=True, exist_ok=True)
        with tarfile.open(path, 'w:gz') as archive:
            if keys is not None:
                payload = json.dumps({'keys': keys}).encode('utf-8')
                info = tarfile.TarInfo('manifest.json')
                info.size = len(payload)
                archive.addfile(info, io.BytesIO(payload))
        return path

    def test_the_account_added_again_after_a_published_restore_is_claimed_before_its_session(self):
        for claim, claimed in (((200, {'owner_id': 'owner'}), True), ((200, {}), False)):
            with self.subTest(claim=claim), tempfile.TemporaryDirectory() as directory:
                fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                                  published=Path(__file__), candidate=Path(__file__)))
                fixture.published_bundle = self.write_bundle(fixture.keys / 'published-bundle', [])
                fixture.profile_homes = {}
                fixture.result['older_bundle'] = {}
                posted = []
                with contextlib.ExitStack() as stack:
                    for name in ('start', 'stop', 'step_up', 'sign_in', 'open_secrets', 'turn', 'audit_verify'):
                        stack.enter_context(patch.object(fixture, name))
                    stack.enter_context(patch.object(fixture, 'rows', return_value={}))
                    stack.enter_context(patch.object(fixture, 'login', return_value={'user_id': 'owner'}))
                    stack.enter_context(patch.object(fixture, 'cli', return_value=(
                        0, 'the backup carries no execution-environment identity')))
                    stack.enter_context(patch.object(fixture, 'call', side_effect=self.answering(claim, posted)))
                    if claimed:
                        fixture.restore_published({})
                    else:
                        with self.assertRaisesRegex(RuntimeError, 'could not claim the subscription seat'):
                            fixture.restore_published({})
                runs = [i for i, path in enumerate(posted) if path == '/v1/m/sessions/runs']
                claims = [i for i, path in enumerate(posted) if path == '/v1/m/sessions/provider-accounts/ppf_1/claim']
                self.assertEqual(len(claims), 1)
                if claimed:
                    self.assertEqual(fixture.result['failures'], [])
                    self.assertEqual(fixture.result['older_bundle']['new_session'], 'answered a turn')
                    self.assertLess(claims[0], runs[-1], 'the account added again ran before it was claimed')
                else:
                    # Only the session with the restored account (recorded, not required) ran.
                    self.assertTrue(all(run < claims[0] for run in runs))

    def test_published_restore_carrying_identity_uses_restored_account_without_reclaiming(self):
        note = ('note: this server now carries the identity of the server that took the backup, so the '
                'provider accounts restored with it work here')
        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                              published=Path(__file__), candidate=Path(__file__)))
            fixture.published_bundle = self.write_bundle(
                fixture.keys / 'published-bundle',
                [{'name': 'execution-environment-id', 'file': 'keys/execution-environment-id.enc'}],
            )
            fixture.profile_homes, fixture.profile_ref, fixture.run_ref, fixture.folder_ref = {}, 'ppf_1', 'run_0', 'ws_1'
            fixture.result['older_bundle'] = {}
            posted, turns = [], []
            with contextlib.ExitStack() as stack:
                for name in ('start', 'stop', 'step_up', 'sign_in', 'open_secrets', 'audit_verify'):
                    stack.enter_context(patch.object(fixture, name))
                stack.enter_context(patch.object(fixture, 'rows', return_value={}))
                stack.enter_context(patch.object(fixture, 'login', return_value={'user_id': 'owner'}))
                stack.enter_context(patch.object(fixture, 'cli', return_value=(0, note)))
                stack.enter_context(patch.object(fixture, 'turn', side_effect=lambda ref, text: turns.append((ref, text))))
                stack.enter_context(patch.object(fixture, 'call', side_effect=self.answering((200, {'owner_id': 'owner'}), posted)))
                fixture.restore_published({})
            self.assertEqual(fixture.result['failures'], [])
            self.assertTrue(fixture.result['older_bundle']['says_what_happens'])
            self.assertTrue(fixture.result['older_bundle']['expected_identity'])
            self.assertTrue(fixture.result['older_bundle']['carried_identity'])
            self.assertEqual(fixture.result['older_bundle']['new_session'], 'answered a turn')
            self.assertIn('/v1/m/sessions/runs/run_0/resume', posted)
            self.assertIn('/v1/m/sessions/runs', posted)
            self.assertNotIn('/v1/m/sessions/provider-profiles', posted)
            self.assertFalse(any(path.endswith(('/adopt', '/claim')) for path in posted))
            self.assertEqual([ref for ref, _ in turns], ['run_0', 'run_1'])

    def test_published_restore_carrying_identity_fails_closed_when_session_cannot_run(self):
        note = 'note: this server now carries the identity of the server that took the backup'
        for fail_path, expected_err in (
            ('/v1/m/sessions/runs/run_0/resume', 'resume after published restore'),
            ('/v1/m/sessions/runs', 'a session with the restored account'),
        ):
            with self.subTest(fail_path=fail_path), tempfile.TemporaryDirectory() as directory:
                fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                                  published=Path(__file__), candidate=Path(__file__)))
                fixture.published_bundle = self.write_bundle(
                    fixture.keys / 'published-bundle',
                    [{'name': 'execution-environment-id'}],
                )
                fixture.profile_homes, fixture.profile_ref, fixture.run_ref, fixture.folder_ref = {}, 'ppf_1', 'run_0', 'ws_1'
                fixture.result['older_bundle'] = {}
                posted = []
                base_call = self.answering((200, {'owner_id': 'owner'}), posted)

                def call(method, path, body=None, expected=None, **kwargs):
                    if path == fail_path:
                        posted.append(path)
                        return 409, {'error': {'code': 'conflict', 'message': 'different execution environment'}}
                    return base_call(method, path, body=body, expected=expected, **kwargs)

                with contextlib.ExitStack() as stack:
                    for name in ('start', 'stop', 'step_up', 'sign_in', 'open_secrets', 'turn', 'audit_verify'):
                        stack.enter_context(patch.object(fixture, name))
                    stack.enter_context(patch.object(fixture, 'rows', return_value={}))
                    stack.enter_context(patch.object(fixture, 'login', return_value={'user_id': 'owner'}))
                    stack.enter_context(patch.object(fixture, 'cli', return_value=(0, note)))
                    stack.enter_context(patch.object(fixture, 'call', side_effect=call))
                    with self.assertRaisesRegex(RuntimeError, expected_err):
                        fixture.restore_published({})

    def test_published_restore_rejects_mismatched_or_unclear_identity_notes(self):
        carried = 'note: this server now carries the identity of the server that took the backup'
        missing = 'note: this backup carries no execution-environment identity'
        both = carried + '\n' + missing
        cases = (
            # 1.0+ bundle whose identity the candidate silently dropped (printed 0.9 note): must fail
            # AND stay on the 1.0+ path instead of falling back to re-adding the account.
            ([{'name': 'execution-environment-id'}], missing, True),
            ([{'name': 'execution-environment-id'}], 'restored ok', True),
            ([{'name': 'execution-environment-id'}], both, True),
            # 0.9 bundle (no identity key) where candidate falsely claims identity was carried or omits note.
            ([], carried, False),
            ([], 'restored ok', False),
            ([], both, False),
        )
        for keys, output, expected in cases:
            with self.subTest(expected=expected, output=output), tempfile.TemporaryDirectory() as directory:
                fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                                  published=Path(__file__), candidate=Path(__file__)))
                fixture.published_bundle = self.write_bundle(fixture.keys / 'published-bundle', keys)
                fixture.profile_homes, fixture.profile_ref, fixture.run_ref, fixture.folder_ref = {}, 'ppf_1', 'run_0', 'ws_1'
                fixture.result['older_bundle'] = {}
                posted = []
                with contextlib.ExitStack() as stack:
                    for name in ('start', 'stop', 'step_up', 'sign_in', 'open_secrets', 'turn', 'audit_verify'):
                        stack.enter_context(patch.object(fixture, name))
                    stack.enter_context(patch.object(fixture, 'rows', return_value={}))
                    stack.enter_context(patch.object(fixture, 'login', return_value={'user_id': 'owner'}))
                    stack.enter_context(patch.object(fixture, 'cli', return_value=(0, output)))
                    stack.enter_context(patch.object(fixture, 'call', side_effect=self.answering((200, {'owner_id': 'owner'}), posted)))
                    fixture.restore_published({})
                self.assertFalse(fixture.result['older_bundle']['says_what_happens'])
                self.assertEqual(fixture.result['older_bundle']['expected_identity'], expected)
                self.assertTrue(any('did not match the bundle identity' in f for f in fixture.result['failures']))
                if expected:
                    self.assertNotIn('/v1/m/sessions/provider-profiles', posted)

    def test_published_restore_fails_closed_when_bundle_lacks_manifest(self):
        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                              published=Path(__file__), candidate=Path(__file__)))
            fixture.published_bundle = self.write_bundle(fixture.keys / 'published-bundle', None)
            fixture.result['older_bundle'] = {}
            with patch.object(fixture, 'cli', return_value=(0, 'restored ok')):
                with self.assertRaisesRegex(RuntimeError, 'has no manifest.json'):
                    fixture.restore_published({})

    def test_restore_published_requires_pre_backup_snapshot_argument(self):
        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                              published=Path(__file__), candidate=Path(__file__)))
            with self.assertRaises(TypeError):
                fixture.restore_published()

    def test_published_restore_verifies_restored_rows_and_audit_ledger(self):
        note = 'note: this server now carries the identity of the server that took the backup'
        before = snapshot_rows([('workspaces', ['id'], [{'id': 'ws_1', 'name': 'Upgrade workspace'}])])
        empty = snapshot_rows([('workspaces', ['id'], [])])
        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                              published=Path(__file__), candidate=Path(__file__)))
            fixture.published_bundle = self.write_bundle(
                fixture.keys / 'published-bundle',
                [{'name': 'execution-environment-id'}],
            )
            fixture.profile_homes, fixture.profile_ref, fixture.run_ref, fixture.folder_ref = {}, 'ppf_1', 'run_0', 'ws_1'
            fixture.result['older_bundle'] = {}
            posted = []
            with contextlib.ExitStack() as stack:
                for name in ('start', 'stop', 'step_up', 'sign_in', 'open_secrets', 'turn'):
                    stack.enter_context(patch.object(fixture, name))
                audit = stack.enter_context(patch.object(fixture, 'audit_verify'))
                stack.enter_context(patch.object(fixture, 'rows', return_value=empty))
                stack.enter_context(patch.object(fixture, 'login', return_value={'user_id': 'owner'}))
                stack.enter_context(patch.object(fixture, 'cli', return_value=(0, note)))
                stack.enter_context(patch.object(fixture, 'call', side_effect=self.answering((200, {'owner_id': 'owner'}), posted)))
                fixture.restore_published(before)
            self.assertTrue(any(f.startswith('older-restored workspaces: stored row removed') for f in fixture.result['failures']),
                            fixture.result['failures'])
            audit.assert_called_once_with(fixture.args.candidate, 'older-restored')

    def test_rows_fails_closed_when_store_has_no_tables_or_no_rows(self):
        import sqlite3
        with tempfile.TemporaryDirectory() as directory:
            sqlite_fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'sqlite', database='sqlite',
                                                     published=Path(__file__), candidate=Path(__file__)))
            (sqlite_fixture.home / 'data').mkdir(parents=True)
            db_path = sqlite_fixture.home / 'data/olivares.db'
            sqlite3.connect(db_path).close()
            with self.assertRaisesRegex(RuntimeError, 'store snapshot found no tables'):
                sqlite_fixture.rows()
            with sqlite3.connect(db_path) as db:
                db.execute('CREATE TABLE workspaces (id TEXT PRIMARY KEY)')
            with self.assertRaisesRegex(RuntimeError, 'store snapshot found no stored rows'):
                sqlite_fixture.rows()

            pg_fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'pg', database='postgres',
                                                 published=Path(__file__), candidate=Path(__file__)))
            with patch.object(pg_fixture, 'pg_query', return_value=[]):
                with self.assertRaisesRegex(RuntimeError, 'store snapshot found no tables'):
                    pg_fixture.rows()
            with patch.object(pg_fixture, 'pg_query', side_effect=[['workspaces'], ['id'], []]):
                with self.assertRaisesRegex(RuntimeError, 'store snapshot found no stored rows'):
                    pg_fixture.rows()

    def test_initial_session_fails_when_no_durable_events_recorded(self):
        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                              published=Path(__file__), candidate=Path(__file__)))
            fixture.profile_ref, fixture.folder_ref = 'ppf_1', 'ws_1'
            with patch.object(fixture, 'call', return_value=(201, {'run_ref': 'run_1'})), \
                    patch.object(fixture, 'turn'), \
                    patch.object(fixture, 'run_events', return_value=[]):
                with self.assertRaisesRegex(RuntimeError, 'recorded no durable events'):
                    fixture.session('published')


class OneCauseOneFailure(unittest.TestCase):
    """A session refused on the initial server is one failure, said whole; what could not run because of it is said
    once as not measured, never as failures of its own; and a refusal the engine's own check puts on the host is
    "could not look". None of them is a pass."""

    VIEW = ('this server cannot give a confined child a private view of processes, which keeps it from reading or '
            'signaling the processes of another person\'s sessions; with more than one person on the server every '
            'confined child needs it (the engine\'s own check, deployment host, was refused: confine: this host does '
            'not give a child a private view of processes (unprivileged user and PID namespaces, and a /proc mounted '
            'in them): exit status 126: make the mount namespace private: permission denied); to allow it: allow the '
            'engine unprivileged user, mount, PID and IPC namespaces and the /proc, tmpfs and devpts mounts in them '
            '(on Ubuntu, the AppArmor profile the package installs); the session-confinement check of olivares doctor '
            'reports the engine\'s own check; it was not started')

    def fixture(self, directory):
        fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                          published=Path(__file__), candidate=Path(__file__)))
        fixture.profile_ref, fixture.folder_ref = 'ppf_1', 'ws_1'
        fixture.result['complete'] = True
        return fixture

    def refused(self, fixture, check=None):
        """The initial session refused with the 502 a host without the view gets, then every later session check."""
        if check is not None:
            (fixture.home / 'data').mkdir(parents=True, exist_ok=True)
            (fixture.home / 'data' / 'process-view.json').write_text(json.dumps(check))
        with patch.object(fixture, 'call', return_value=(502, {'error': {'message': self.VIEW}})):
            fixture.probe('a session that answered a turn on the published server', fixture.session, 'published')
        fixture.probe('the session after the upgrade', fixture.session, 'candidate')
        fixture.probe('the session on the restored server', fixture.session, 'restored')

    def test_a_refusal_is_said_whole(self):
        self.assertEqual(upgrade.refusal({'error': {'message': self.VIEW}}), self.VIEW)
        self.assertEqual(upgrade.last_line('starting\n' + self.VIEW + '\n'), self.VIEW)

    def test_a_failed_lookup_of_the_provider_is_asked_again_and_no_other_refusal_is(self):
        lookup = (502, {'error': {'message': 'the session was not started: ' + upgrade.LOOKUP_REFUSAL + 'api.example.test'}})
        view = (502, {'error': {'message': self.VIEW}})
        started = (201, {'run_ref': 'run_1'})
        for answers, want in (([lookup, lookup, started], started), ([lookup] * upgrade.LOOKUP_TRIES, lookup),
                              ([view], view), ([lookup, view], view), ([started], started)):
            with tempfile.TemporaryDirectory() as directory, patch.object(upgrade.time, 'sleep') as sleep:
                fixture = self.fixture(directory)
                with patch.object(fixture, 'call', side_effect=answers) as call:
                    self.assertEqual(fixture.start_session('/v1/m/sessions/runs', {}), want)
                self.assertEqual(call.call_count, len(answers))
                self.assertEqual(sleep.call_count, len(answers) - 1)

    def test_a_refused_initial_session_is_one_failure_and_its_consequences_are_not_measured(self):
        with tempfile.TemporaryDirectory() as directory:
            fixture = self.fixture(directory)
            self.refused(fixture)
            self.assertEqual(fixture.result['failures'], [
                'a session that answered a turn on the published server: POST /v1/m/sessions/runs: HTTP 502: ' + self.VIEW])
            self.assertEqual(fixture.result['not_measured'], [
                'the session after the upgrade: the initial server started no session to carry across',
                'the session on the restored server: the initial server started no session to carry across'])
            self.assertEqual(fixture.result['could_not_look'], [])
            self.assertFalse(fixture.passed())

    def test_the_engines_own_check_refused_on_this_host_is_could_not_look_and_not_a_pass(self):
        with tempfile.TemporaryDirectory() as directory:
            fixture = self.fixture(directory)
            self.refused(fixture, {'available': False, 'deployment': 'host', 'refusal': 'confine: this host does not '
                                   'give a child a private view of processes'})
            self.assertEqual(fixture.result['failures'], [])
            self.assertEqual(fixture.result['could_not_look'], [
                'a session that answered a turn on the published server: POST /v1/m/sessions/runs: HTTP 502: ' + self.VIEW])
            self.assertEqual(len(fixture.result['not_measured']), 2)
            self.assertFalse(fixture.result['process_view']['published']['available'])
            self.assertFalse(fixture.passed())

    def test_a_refusal_the_engines_check_does_not_put_on_the_host_stays_a_failure(self):
        # The record says the view is available: a 502 that says the record's refusal is still not this host's.
        for label, check in (('published', {'available': True, 'deployment': 'host'}),
                             ('published', {'available': True, 'deployment': 'host', 'refusal': 'confine: this host '
                                            'does not give a child a private view of processes'}),
                             ('published', None),
                             ('candidate', {'available': False, 'deployment': 'host', 'refusal': 'refused'})):
            with self.subTest(label=label, check=check), tempfile.TemporaryDirectory() as directory:
                fixture = self.fixture(directory)
                fixture.first_release = label == 'candidate'
                if check is not None:
                    (fixture.home / 'data').mkdir(parents=True)
                    (fixture.home / 'data' / 'process-view.json').write_text(json.dumps(check))
                with patch.object(fixture, 'call', return_value=(502, {'error': {'message': self.VIEW}})):
                    fixture.probe('the initial session', fixture.session, label)
                self.assertEqual(fixture.result['could_not_look'], [])
                self.assertEqual(len(fixture.result['failures']), 1)

    def test_a_refusal_the_record_does_not_explain_stays_a_failure(self):
        # The record says the view is unavailable, but this answer is not that refusal: another status, or a 502 that
        # does not say the record's refusal (a record written earlier, a refusal of another cause).
        record = {'available': False, 'deployment': 'host', 'refusal': 'confine: this host does not give a child a '
                  'private view of processes'}
        for status, message in ((500, self.VIEW), (503, self.VIEW), (502, 'the provider account is not reachable'),
                                (502, self.VIEW.replace('confine: this host does not', 'confine: the host did not'))):
            for check in (record, dict(record, refusal=''), {k: v for k, v in record.items() if k != 'refusal'}):
                if status == 502 and message == self.VIEW and check.get('refusal'):
                    continue
                with self.subTest(status=status, message=message[:40], check=check), \
                        tempfile.TemporaryDirectory() as directory:
                    fixture = self.fixture(directory)
                    (fixture.home / 'data').mkdir(parents=True)
                    (fixture.home / 'data' / 'process-view.json').write_text(json.dumps(check))
                    with patch.object(fixture, 'call', return_value=(status, {'error': {'message': message}})):
                        fixture.probe('the initial session', fixture.session, 'published')
                    self.assertEqual(fixture.result['could_not_look'], [])
                    self.assertEqual(len(fixture.result['failures']), 1)

    def test_a_published_restore_without_an_initial_session_measures_the_rest_and_resumes_nothing(self):
        note = 'note: this server now carries the identity of the server that took the backup'
        with tempfile.TemporaryDirectory() as directory:
            fixture = self.fixture(directory)
            fixture.published_bundle = SubscriptionSeat.write_bundle(
                fixture.keys / 'published-bundle', [{'name': 'execution-environment-id'}])
            fixture.profile_homes = {}
            fixture.result['older_bundle'] = {}
            posted, turns = [], []
            with contextlib.ExitStack() as stack:
                for name in ('start', 'stop', 'step_up', 'sign_in', 'open_secrets', 'audit_verify'):
                    stack.enter_context(patch.object(fixture, name))
                stack.enter_context(patch.object(fixture, 'rows', return_value={}))
                stack.enter_context(patch.object(fixture, 'login', return_value={'user_id': 'owner'}))
                stack.enter_context(patch.object(fixture, 'cli', return_value=(0, note)))
                stack.enter_context(patch.object(fixture, 'turn', side_effect=lambda ref, text: turns.append(ref)))
                stack.enter_context(patch.object(fixture, 'call', side_effect=SubscriptionSeat.answering(
                    (200, {'owner_id': 'owner'}), posted)))
                fixture.restore_published({})
            self.assertFalse(any(path.endswith('/resume') for path in posted))
            self.assertEqual(fixture.result['older_bundle']['resume'], {
                'measured': False, 'why': 'the initial server started no session to carry across'})
            self.assertEqual(fixture.result['not_measured'], [
                'resume after published restore: the initial server started no session to carry across'])
            self.assertEqual(fixture.result['older_bundle']['new_session'], 'answered a turn')
            self.assertEqual(turns, ['run_1'])
            self.assertEqual(fixture.result['failures'], [])
            self.assertFalse(fixture.passed())


class ExitDecision(unittest.TestCase):
    """The step's exit code is the battery's verdict on an upgrade of real servers: 0 only when the run is complete and
    nothing failed, nothing went unmeasured and nothing could not be looked at. «Could not look» and «not measured»
    are said as what they are and never count as passed (the truth table of the review of this battery, 1.0.2)."""

    def run_with(self, complete, failed, unmeasured, unlooked, raises=None):
        """run() over a stand-in for its work that records the given entries through probe(), as the checks do:
        returns the exit code, passed(), the line the step prints and the stored result.json."""
        def raising(error):
            def check():
                raise error
            return check

        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite', published=None,
                                              candidate=Path(__file__), first_release=True))

            def work():
                for i in range(failed):
                    fixture.probe(f'check {i}', raising(RuntimeError('broke')))
                for i in range(unmeasured):
                    fixture.probe(f'consequence {i}', raising(upgrade.NotMeasured('nothing to carry across')))
                for i in range(unlooked):
                    fixture.probe(f'session {i}', raising(upgrade.CouldNotLook('HTTP 502: this host refused the view')))
                if raises is not None:
                    raise raises
                if complete:
                    fixture.result['complete'] = True

            with patch.object(fixture, 'run_first_release', side_effect=work), \
                    contextlib.redirect_stdout(io.StringIO()) as out:
                code = fixture.run()
            said = json.loads(out.getvalue().strip().splitlines()[-1])
            stored = json.loads((fixture.out / 'result.json').read_text())
            return code, fixture.passed(), said, stored

    def test_the_exit_code_and_passed_follow_the_truth_table(self):
        for complete, failed, unmeasured, unlooked in itertools.product((True, False), (0, 1), (0, 1), (0, 1)):
            with self.subTest(complete=complete, failures=failed, not_measured=unmeasured, could_not_look=unlooked):
                code, passed, said, stored = self.run_with(complete, failed, unmeasured, unlooked)
                green = complete and not (failed or unmeasured or unlooked)
                self.assertEqual(code, 0 if green else 1)
                self.assertEqual(passed, green)
                # Each entry is said under its own name, in the step's line and in result.json: never as a pass and
                # never as another kind.
                for record in (said, stored):
                    self.assertEqual(record['complete'], complete)
                    self.assertEqual(len(record['failures']), failed)
                    self.assertEqual(len(record['not_measured']), unmeasured)
                    self.assertEqual(len(record['could_not_look']), unlooked)

    def test_a_host_that_could_not_look_alone_is_red(self):
        code, passed, said, _ = self.run_with(True, 0, 0, 1)
        self.assertEqual((code, passed), (1, False))
        self.assertEqual(said['could_not_look'], ['session 0: HTTP 502: this host refused the view'])
        self.assertEqual((said['failures'], said['not_measured']), ([], []))

    def test_only_not_measured_is_red(self):
        code, passed, said, _ = self.run_with(True, 0, 2, 0)
        self.assertEqual((code, passed), (1, False))
        self.assertEqual(said['not_measured'], ['consequence 0: nothing to carry across',
                                                'consequence 1: nothing to carry across'])

    def test_the_shape_of_the_red_of_2026_12_10_is_red(self):
        # One session the host could not look at, its three consequences not measured, no failure, the run complete.
        code, passed, said, _ = self.run_with(True, 0, 3, 1)
        self.assertEqual((code, passed), (1, False))
        self.assertEqual((len(said['could_not_look']), len(said['not_measured']), said['failures']), (1, 3, []))

    def test_a_run_that_stops_is_incomplete_and_red(self):
        code, passed, said, _ = self.run_with(True, 0, 0, 0, raises=RuntimeError('the engine did not start'))
        self.assertEqual((code, passed), (1, False))
        self.assertFalse(said['complete'])
        self.assertEqual(said['failures'], ['the engine did not start'])


class UpgradeFolderOwnership(unittest.TestCase):
    def test_store_secrets_registers_upgrade_folder_owned_by_admin(self):
        """1.0.2+ refuses registering an unowned shared folder over a person's owned
        provider profile home (upgrade/account), so store_secrets registers the folder
        with the administrator as owner."""
        with tempfile.TemporaryDirectory() as directory:
            fixture = Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                              published=Path(__file__), candidate=Path(__file__)))
            fixture.echo = SimpleNamespace(url='http://127.0.0.1:1')
            calls = []

            def fake_call(method, path, body=None, expected=None, **kwargs):
                calls.append((method, path, body))
                if path == '/v1/m/sessions/providers':
                    return 201, {'provider_ref': 'prov_1'}
                if path == '/v1/m/sessions/workspaces':
                    return 201, {'workspace_ref': 'ws_1'}
                return 200, {}

            with patch.object(fixture, 'call', side_effect=fake_call), \
                    patch.object(fixture, 'open_secrets'):
                fixture.store_secrets({'user_id': '01950000-0000-7000-8000-000000000001'},
                                      {'id': '01950000-0000-7000-8000-000000000002'}, 'published')

            ws_calls = [body for method, path, body in calls
                        if method == 'POST' and path == '/v1/m/sessions/workspaces']
            self.assertEqual(len(ws_calls), 1)
            self.assertEqual(ws_calls[0]['owner'], '01950000-0000-7000-8000-000000000001')
            self.assertEqual(ws_calls[0]['workspace_id'], '01950000-0000-7000-8000-000000000002')
            self.assertEqual(fixture.folder_ref, 'ws_1')



if __name__ == '__main__':
    unittest.main()
