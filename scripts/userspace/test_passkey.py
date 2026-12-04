#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Passkey failures and timeouts identify their stage without retaining browser error payloads."""
import contextlib
from http.server import BaseHTTPRequestHandler, HTTPServer
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import threading
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

import upgrade
from upgrade import Upgrade

SCRIPT = Path(__file__).with_name('passkey.cjs').resolve()
# Playwright replaced by a stand-in that fails (FAIL_STAGE) or hangs (HANG_STAGE) at one named stage.
HARNESS = r'''
const Module = require('node:module');
const load = Module._load;
const trip = async stage => {
  if (stage === process.env.FAIL_STAGE) throw new Error('private-browser-error');
  if (stage === process.env.HANG_STAGE) await new Promise(() => setInterval(() => {}, 1000));
};
Module._load = function(name, ...args) {
  if (name !== '@playwright/test') return load.call(this, name, ...args);
  return { chromium: { launch: async () => {
    await trip('launch');
    return {
      newPage: async () => {
        await trip('new-page');
        let report;
        return {
          exposeFunction: async (_, fn) => { report = fn; },
          goto: async () => { await trip('login'); },
          context: () => ({ newCDPSession: async () => ({ send: async () => { await trip('cdp'); } }) }),
          evaluate: async () => {
            await report('private-token');
            for (const stage of ['register-options', 'confirm-password', 'credential-create', 'authenticate-options', 'assertion']) {
              await report(stage);
              await trip(stage);
            }
            return { aal: 3 };
          },
        };
      },
      close: async () => { await trip('browser-close'); },
    };
  } } };
};
require(process.argv[1]);
'''


def fixture_in(directory):
    return Upgrade(SimpleNamespace(output=Path(directory) / 'upgrade', database='sqlite',
                                   published=Path(__file__), candidate=Path(__file__)))


def failures_of(fixture):
    with contextlib.redirect_stdout(io.StringIO()):
        assert fixture.run() == 1
    result = json.loads((fixture.out / 'result.json').read_text())
    assert not result['complete']
    return result['failures']


class PasskeyFailures(unittest.TestCase):
    def test_browser_errors_report_only_the_stage(self):
        for stage in ('launch', 'new-page', 'login', 'cdp', 'confirm-password', 'register-options', 'assertion', ''):
            with self.subTest(stage=stage), tempfile.TemporaryDirectory() as directory:
                stage_file = Path(directory) / 'stage'
                result = subprocess.run(['node', '-e', HARNESS, str(SCRIPT)],
                                        env=dict(os.environ, FAIL_STAGE=stage),
                                        input=json.dumps({'origin': 'http://localhost', 'token': 'private-token',
                                                          'stageFile': str(stage_file)}),
                                        capture_output=True, text=True, timeout=10)
                self.assertEqual(result.returncode, 1 if stage else 0)
                self.assertEqual(result.stderr, '')
                self.assertEqual(result.stdout, '' if stage else '{"aal":3}\n')
                self.assertEqual(stage_file.read_text(), stage or 'browser-close')

    def test_a_hung_ceremony_names_the_stage_it_stopped_at(self):
        popen = subprocess.Popen
        for stage in ('cdp', 'credential-create'):
            with self.subTest(stage=stage), tempfile.TemporaryDirectory() as directory:
                fixture = fixture_in(directory)

                def harnessed(argv, **options):
                    return popen(['node', '-e', HARNESS, argv[1]], **dict(options, env=dict(os.environ, HANG_STAGE=stage)))
                with patch.object(fixture, 'start'), patch.object(fixture, 'login'), \
                        patch('upgrade.subprocess.Popen', harnessed), patch.object(upgrade, 'PASSKEY_SECONDS', 3):
                    self.assertEqual(failures_of(fixture), ['published passkey ceremony timed out at ' + stage])

    def test_upgrade_retains_only_allowlisted_failure_stages(self):
        for stage, expected in [
            ('launch', ' at launch'),
            ('credential-create', ' at credential-create'),
            ('olst_secret', ''),
            ('private token\n', ''),
            ('x' * 200, ''),
            ('', ''),
        ]:
            with self.subTest(stage=stage), tempfile.TemporaryDirectory() as directory:
                fixture = fixture_in(directory)
                ceremony = Mock(returncode=1, pid=12345)

                def communicate(*args, **kwargs):
                    (fixture.home / 'passkey.stage').write_text(stage)
                    return '', ''
                ceremony.communicate.side_effect = communicate
                with patch.object(fixture, 'start'), patch.object(fixture, 'login'), \
                        patch('upgrade.subprocess.Popen', return_value=ceremony), patch('upgrade.os.killpg'):
                    self.assertEqual(failures_of(fixture), ['published passkey ceremony failed' + expected])

    def test_first_passkey_confirms_password_after_403(self):
        eval_harness = r'''
const Module = require('node:module');
const load = Module._load;
const origin = process.env.TEST_ORIGIN;
globalThis.window = {};
Object.defineProperty(globalThis, 'navigator', {
  configurable: true,
  value: {
    credentials: {
      create: async () => ({
        id: 'cred-1',
        rawId: new Uint8Array([1, 2]).buffer,
        type: 'public-key',
        getClientExtensionResults: () => ({}),
        response: {
          clientDataJSON: new Uint8Array([3]).buffer,
          attestationObject: new Uint8Array([4]).buffer,
        },
      }),
      get: async () => ({
        id: 'cred-1',
        rawId: new Uint8Array([1, 2]).buffer,
        type: 'public-key',
        getClientExtensionResults: () => ({}),
        response: {
          clientDataJSON: new Uint8Array([5]).buffer,
          authenticatorData: new Uint8Array([6]).buffer,
          signature: new Uint8Array([7]).buffer,
          userHandle: new Uint8Array([8]).buffer,
        },
      }),
    },
  },
});
const realFetch = globalThis.fetch;
globalThis.fetch = (url, opts) => realFetch(url.startsWith('/') ? origin + url : url, opts);
Module._load = function(name, ...args) {
  if (name !== '@playwright/test') return load.call(this, name, ...args);
  return { chromium: { launch: async () => ({
    newPage: async () => ({
      exposeFunction: async (name, fn) => { globalThis.window[name] = fn; },
      goto: async () => {},
      context: () => ({ newCDPSession: async () => ({ send: async () => ({ authenticatorId: 'auth-1' }) }) }),
      evaluate: async (fn, arg) => fn(arg),
    }),
    close: async () => {},
  }) } };
};
require(process.argv[1]);
'''
        for scenario in ('confirm_ok', 'confirm_bad_password', 'no_password'):
            with self.subTest(scenario=scenario), tempfile.TemporaryDirectory() as directory:
                seen = []
                confirmed = [False]

                class Handler(BaseHTTPRequestHandler):
                    def do_POST(self) -> None:
                        length = int(self.headers.get('Content-Length', 0))
                        body = json.loads(self.rfile.read(length) or b'{}')
                        seen.append((self.path, self.headers.get('X-Olivares-Tenant'), body))
                        if self.path == '/v1/auth/webauthn/register/options':
                            if not confirmed[0]:
                                self.respond(403, {'error': {'code': 'password_confirmation_required'}})
                            else:
                                self.respond(200, {'publicKey': {'challenge': 'AQID', 'user': {'id': 'AQID'}}})
                        elif self.path == '/v1/auth/confirm-password':
                            if scenario == 'confirm_bad_password':
                                self.respond(400, {'error': {'code': 'invalid_password'}})
                            else:
                                confirmed[0] = True
                                self.respond(200, {'ok': True})
                        elif self.path == '/v1/auth/webauthn/register':
                            self.respond(200, {'ok': True})
                        elif self.path == '/v1/auth/webauthn/authenticate/options':
                            self.respond(200, {'publicKey': {'challenge': 'BAUG'}})
                        elif self.path == '/v1/auth/webauthn/authenticate':
                            self.respond(200, {'ok': True, 'aal': 3})
                        else:
                            self.respond(404, {})

                    def respond(self, status: int, body: object) -> None:
                        raw = json.dumps(body).encode()
                        self.send_response(status)
                        self.send_header('Content-Type', 'application/json')
                        self.send_header('Content-Length', str(len(raw)))
                        self.end_headers()
                        self.wfile.write(raw)

                    def log_message(self, *args: object) -> None:
                        pass

                with HTTPServer(('127.0.0.1', 0), Handler) as server:
                    thread = threading.Thread(target=server.serve_forever, daemon=True)
                    thread.start()
                    try:
                        stage_file = Path(directory) / 'stage'
                        payload = {'origin': f'http://127.0.0.1:{server.server_port}', 'token': 'tok-1',
                                   'tenant': 't-1', 'stageFile': str(stage_file)}
                        if scenario != 'no_password':
                            payload['password'] = 'demo-pass'
                        result = subprocess.run(['node', '-e', eval_harness, str(SCRIPT)],
                                                env=dict(os.environ, TEST_ORIGIN=f'http://127.0.0.1:{server.server_port}'),
                                                input=json.dumps(payload),
                                                capture_output=True, text=True, timeout=10)
                    finally:
                        server.shutdown()
                        thread.join(timeout=5)
                if scenario == 'confirm_ok':
                    self.assertEqual(result.returncode, 0, f'stage={stage_file.read_text()} stdout={result.stdout!r}')
                    self.assertEqual(json.loads(result.stdout), {'aal': 3})
                    self.assertEqual(stage_file.read_text(), 'browser-close')
                    self.assertEqual([p for p, _, _ in seen], [
                        '/v1/auth/webauthn/register/options',
                        '/v1/auth/confirm-password',
                        '/v1/auth/webauthn/register/options',
                        '/v1/auth/webauthn/register',
                        '/v1/auth/webauthn/authenticate/options',
                        '/v1/auth/webauthn/authenticate',
                    ])
                    self.assertEqual(seen[1], ('/v1/auth/confirm-password', None, {'password': 'demo-pass'}))
                elif scenario == 'confirm_bad_password':
                    self.assertEqual(result.returncode, 1)
                    self.assertEqual(stage_file.read_text(), 'confirm-password')
                else:
                    self.assertEqual(result.returncode, 1)
                    self.assertEqual(stage_file.read_text(), 'register-options')


if __name__ == '__main__':
    unittest.main()
