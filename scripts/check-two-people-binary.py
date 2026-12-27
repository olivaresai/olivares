#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Provided without warranty or liability: see DISCLAIMER.md at the repository root.
"""Two people on the BUILT Community binary.

Starts the binary the way check-community-binary.py does (quickstart on 127.0.0.1, the
setup organization), with a fake vendor CLI in the place of Claude Code
(OLIVARES_SESSION_RUNTIME_CLAUDE_BIN): it signs in with the code "good-code" and stores its
login in the home it is given, and answers no message. Two people, Ana and Luis (developers),
then meet the refusals of journeys 5, 6 and 7:

  J5  Ana makes her own Claude Code account and signs it in through the vendor's own login
      on her account's routes. Luis neither reads it (the unknown account's 404), nor sees
      it listed, nor signs it in or out, nor starts a session on it (403); a session he
      starts naming no account is told to sign in first (409 sign_in_required), never run
      on the organization's login or on Ana's.
  J6  A session Ana starts on her account is hers: Luis reads neither the session, its
      conversation nor its live stream (404). A server that cannot confine the session apart
      from another person's does not start it (502), and the reads are then not reached.
  J7  From Luis's terminal in the shared folder, Ana's account home cannot be read: the
      operating system refuses the read, or the terminal does not start where the server
      cannot confine it.

  check-two-people-binary.py --binary BIN
Exit 0: every refusal holds; 1: a refusal did not hold; 2: could not look.
"""
import argparse
import importlib.util
import json
import os
from pathlib import Path
import re
import secrets
import ssl
import sys
import tempfile
import time
import urllib.error
import urllib.request

HERE = Path(__file__).resolve().parent
FAKE_CLAUDE = r'''#!/bin/sh
sources=all
if [ "$1" = "--setting-sources" ]; then sources="$2"; shift 2; fi
case "$1 $2" in
"--version "|"-v ") echo "2.1.0 (Claude Code)"; exit 0;;
"auth login")
  echo "Opening browser to sign in..."
  echo "If the browser didn't open, visit: https://claude.com/cai/oauth/authorize?code=true&state=two-people"
  printf "Paste code here if prompted > "
  read code
  if [ "$code" = "good-code" ]; then mkdir -p "$CLAUDE_CONFIG_DIR"; echo '{"fake":"login"}' > "$CLAUDE_CONFIG_DIR/.credentials.json"; echo "Login successful"; exit 0; fi
  echo "Invalid code"; exit 1;;
"auth status")
  if [ -f "$CLAUDE_CONFIG_DIR/.credentials.json" ]; then echo '{"loggedIn":true,"authMethod":"claude.ai","email":"ana@two-people.invalid"}'; exit 0; fi
  echo '{"loggedIn":false,"authMethod":"none"}'; exit 1;;
esac
case " $* " in *' --no-session-persistence '*) exit 2;; esac # the engine's read of the models
# A session: it starts once its first line, the registration of the engine's hooks, is answered.
while IFS= read -r line; do
  case "$line" in *'"subtype":"initialize"'*)
    id=${line#*'"request_id":"'}
    printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"commands":[]}}}\n' "${id%%'"'*}";;
  esac
done
'''


def load_binary_check():
    spec = importlib.util.spec_from_file_location('check_community_binary', HERE / 'check-community-binary.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class Results:
    def __init__(self):
        self.failed = []

    def check(self, name, ok, detail=''):
        print(('PASS ' if ok else 'FAIL ') + name + ('' if ok else ': ' + detail))
        if not ok:
            self.failed.append(name)


def text(raw):
    return raw.decode(errors='replace')[:300]


def person(cb, engine, email, role):
    """Creates a person in the setup organization and signs them in with a password of their own."""
    typed = secrets.token_urlsafe(18) + 'Aa1!'
    status, raw = cb.call(engine.base, 'POST', '/v1/users', engine.token,
                          {'email': email, 'password': typed, 'tenant': engine.tenant, 'role': role})
    if status != 201:
        raise cb.Unreadable(f'creating {email} answered {status}: {text(raw)}')
    status, raw = cb.call(engine.base, 'POST', '/v1/auth/login', body={'email': email, 'password': typed})
    token = json.loads(raw or b'{}').get('token') if status == 200 else None
    if not token:
        raise cb.Unreadable(f'{email} could not sign in ({status})')
    own = secrets.token_urlsafe(18) + 'Bb2!'
    status, raw = cb.call(engine.base, 'POST', '/v1/account/password', token,
                          {'current_password': typed, 'new_password': own})
    if status in (200, 204):
        status, raw = cb.call(engine.base, 'POST', '/v1/auth/login', body={'email': email, 'password': own})
        token = json.loads(raw or b'{}').get('token') if status == 200 else None
        if not token:
            raise cb.Unreadable(f'{email} could not sign in with their own password ({status})')
    return token


def stream_status(engine, token, path):
    request = urllib.request.Request(engine.base + path, method='GET')
    request.add_header('Authorization', 'Bearer ' + token)
    request.add_header('X-Olivares-Tenant', engine.tenant)
    try:
        with urllib.request.urlopen(request, timeout=10, context=ssl._create_unverified_context()) as response:
            return response.status
    except urllib.error.HTTPError as error:
        return error.code
    except OSError:
        return 0


def observe(cb, binary, work):
    fake = work / 'bin' / 'claude'
    fake.parent.mkdir(parents=True)
    fake.write_text(FAKE_CLAUDE)
    fake.chmod(0o755)
    folder = work / 'shared-folder'
    folder.mkdir()
    env = dict(os.environ, XDG_DATA_HOME=str(work / 'share'), XDG_CONFIG_HOME=str(work / 'config'),
               HOME=str(work / 'home'), OLIVARES_SESSION_RUNTIME_CLAUDE_BIN=str(fake))
    Path(env['HOME']).mkdir()
    engine = cb.Engine(binary, work, env)
    r = Results()
    try:
        call = lambda method, route, token, body=None: cb.call(engine.base, method, route, token, body, engine.tenant)
        ana, luis = person(cb, engine, 'ana@two-people.invalid', 'editor'), person(cb, engine, 'luis@two-people.invalid', 'editor')
        accounts = '/v1/m/sessions/provider-accounts'

        # J5: Ana's own account, signed in through the vendor's own login on her account's routes.
        status, raw = call('POST', accounts + '/mine', ana, {'driver': 'claude'})
        if status != 201:
            raise cb.Unreadable(f"Ana's own account answered {status}: {text(raw)}")
        ref = json.loads(raw)['account_ref']
        status, raw = call('POST', f'{accounts}/{ref}/sign-in', ana, {})
        flow = json.loads(raw or b'{}')
        r.check('J5 Ana starts the vendor sign-in of her own account', status == 202 and 'claude.com' in flow.get('url', ''), f'{status} {text(raw)}')
        if flow.get('id'):
            status, raw = call('POST', f"{accounts}/{ref}/sign-in/{flow['id']}/code", ana, {'code': 'good-code'})
            r.check('J5 her pasted code signs her account in', status == 202 and json.loads(raw or b'{}').get('state') == 'signed_in', f'{status} {text(raw)}')

        unknown_status, unknown_raw = call('GET', f'{accounts}/ppf_{secrets.token_hex(16)}', luis)
        status, raw = call('GET', f'{accounts}/{ref}', luis)
        r.check("J5 Luis reads Ana's account as an unknown one (404)", status == 404 and raw == unknown_raw, f'{status} {text(raw)} vs {unknown_status}')
        status, raw = call('GET', accounts, luis)
        r.check("J5 Luis's account list does not hold Ana's", status == 200 and ref.encode() not in raw, f'{status}')
        for verb in ('sign-in', 'sign-out'):
            status, raw = call('POST', f'{accounts}/{ref}/{verb}', luis, {})
            r.check(f"J5 Luis's {verb} of Ana's account answers 404", status == 404, f'{status} {text(raw)}')
        launch = {'transport': 'stream-json', 'permission_mode': 'default', 'isolation': 'native'}
        status, raw = call('POST', '/v1/m/sessions/runs', luis, dict(launch, provider_profile_ref=ref))
        r.check("J5 Luis cannot start a session on Ana's account (403)", status == 403, f'{status} {text(raw)}')
        status, raw = call('POST', '/v1/m/sessions/provider-profiles/resolve', luis, {'driver': 'claude'})
        r.check('J5 a session Luis starts naming no account is told to sign in first', status == 409 and cb.error_code(raw) == 'sign_in_required', f'{status} {text(raw)}')

        # J6: a session Ana starts on her own account is hers alone.
        status, raw = call('POST', '/v1/m/sessions/workspaces', engine.token, {'name': 'shared', 'root_path': str(folder)})
        if status not in (200, 201):
            raise cb.Unreadable(f'registering the shared folder answered {status}: {text(raw)}')
        workspace = json.loads(raw).get('workspace_ref') or json.loads(raw).get('ref')
        status, raw = call('POST', '/v1/m/sessions/runs', ana, dict(launch, provider_profile_ref=ref, workspace_ref=workspace))
        run = json.loads(raw or b'{}').get('run_ref') if status in (200, 201, 202) else None
        if status == 502 and 'confine' in text(raw):
            # A server that cannot confine a child apart from another person's sessions starts none.
            r.check('J6 a session that cannot be confined does not start (502)', True)
            print('NOTE J6: this host cannot confine a session, so the reads of a running one were not reached')
        else:
            r.check("J6 Ana starts a session on her own account", bool(run), f'{status} {text(raw)}')
        if run:
            for what, path in (('the session', f'/v1/m/sessions/runs/{run}'), ('its conversation', f'/v1/m/sessions/runs/{run}/messages'),
                               ('its events', f'/v1/m/sessions/runs/{run}/events')):
                status, raw = call('GET', path, luis)
                r.check(f"J6 Luis reads {what} of Ana's session as absent (404)", status == 404, f'{status} {text(raw)}')
            status = stream_status(engine, luis, f'/v1/m/sessions/stream?run_ref={run}')
            r.check("J6 Luis's live stream of Ana's session is refused (404)", status == 404, str(status))

        # J7: from Luis's terminal, Ana's account home cannot be read.
        home = engine.data / 'accounts' / engine.tenant
        status, raw = call('POST', f'/v1/m/sessions/workspaces/{workspace}/terminals', luis, {'rows': 24, 'cols': 80})
        if status == 502:
            r.check('J7 a terminal that cannot be confined does not start (502)', True)
        elif status != 201:
            r.check("J7 Luis's terminal starts or is refused as unconfinable", False, f'{status} {text(raw)}')
        else:
            tid = json.loads(raw)['terminal']
            # The quotes keep the typed line, which the terminal echoes back, from reading as the answer.
            probe = f'cat {home}/*/{ref}/config/.credentials.json >/dev/null 2>&1; echo "B1""PROBE=$?"\r'
            call('POST', f'/v1/m/sessions/workspaces/{workspace}/terminals/{tid}/input', luis, {'data': probe})
            seen = b''
            request = urllib.request.Request(engine.base + f'/v1/m/sessions/workspaces/{workspace}/terminals/{tid}/stream')
            request.add_header('Authorization', 'Bearer ' + luis)
            request.add_header('X-Olivares-Tenant', engine.tenant)
            deadline = time.monotonic() + 20
            try:
                with urllib.request.urlopen(request, timeout=20, context=ssl._create_unverified_context()) as response:
                    while time.monotonic() < deadline and not re.search(rb'B1PROBE=[0-9]', decoded(seen)):
                        seen += response.readline()
            except OSError:
                pass
            answer = re.search(rb'B1PROBE=([0-9]+)', decoded(seen))
            r.check("J7 Luis's terminal cannot read Ana's account home", bool(answer) and answer.group(1) != b'0',
                    decoded(seen)[-200:].decode(errors='replace'))
    finally:
        engine.close()
    return r


def decoded(stream):
    """The terminal output an SSE stream carried: each out event's base64 data, decoded."""
    import base64
    out = b''
    for line in stream.split(b'\n'):
        if line.startswith(b'data: '):
            try:
                frame = json.loads(line[6:])
                out += base64.b64decode(frame.get('d', ''))
            except (ValueError, TypeError):
                pass
    return out


def main():
    parser = argparse.ArgumentParser(description=__doc__.split('\n')[0])
    parser.add_argument('--binary', required=True)
    args = parser.parse_args()
    cb = load_binary_check()
    try:
        with tempfile.TemporaryDirectory(prefix='two-people-') as tmp:
            results = observe(cb, Path(args.binary).resolve(), Path(tmp))
    except (cb.Unreadable, OSError, ValueError, KeyError, TypeError) as exc:
        print('COULD NOT LOOK: ' + cb.redact(str(exc)), file=sys.stderr)
        return 2
    if results.failed:
        print(f'{len(results.failed)} refusal(s) did not hold', file=sys.stderr)
        return 1
    print('every refusal of J5, J6 and J7 held on the binary')
    return 0


if __name__ == '__main__':
    sys.exit(main())
