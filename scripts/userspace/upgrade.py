#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Create published data, upgrade it, read it through API/CLI, open its stored secrets, test rollback, and restore
its backup on a clean second server."""
import argparse
import base64
import copy
import gzip
from functools import wraps
import hashlib
import hmac
from http.server import BaseHTTPRequestHandler, HTTPServer
import importlib.util
import io
import json
import os
from pathlib import Path
import re
import shutil
import signal
import socket
import sqlite3
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid

spec = importlib.util.spec_from_file_location('userspace_check', Path(__file__).with_name('check-userspace.py'))
check = importlib.util.module_from_spec(spec)
spec.loader.exec_module(check)
# The agent CLI double of the documented upgrade check (a `claude` that speaks stream-json and answers each turn).
spec = importlib.util.spec_from_file_location('upgrade_journey', Path(__file__).resolve().parent.parent / 'upgrade-journey.py')
journey = importlib.util.module_from_spec(spec)
spec.loader.exec_module(journey)

# Approved edition move; all stored rows remain covered by row_diff.
REDTEAM_EDITION_ROUTES = frozenset(('/v1/m/redteam/targets', '/v1/m/redteam/runs', '/v1/m/redteam/catalog'))
# Privileged-session recording is a Business capability: a Community candidate answers 403 edition_required (0.9 answered 501 business_required).
RECORDING_EDITION_ROUTES = frozenset(('/v1/m/recording/sessions',))
# Work items are an Engineer capability: a Community build refuses writes and reads with 403 edition_required.
WORK_ITEMS_EDITION_ROUTES = frozenset(('/v1/m/sessions/work-items',))
# Session templates are an Engineer capability: a Community build refuses writes and reads with 403 edition_required.
SESSION_TEMPLATES_EDITION_ROUTES = frozenset(('/v1/m/sessions/templates',))


def is_edition_required(status: int, data: object) -> bool:
    error = data.get('error') if isinstance(data, dict) else None
    return status == 403 and isinstance(error, dict) and error.get('code') == 'edition_required'
# The boot naming of provider profiles that predate account names (AdoptUnnamedProfiles):
# it fills these three empty columns of an unnamed profile and never rewrites a set one.
PROFILE_NAMING = ('account_name', 'home_mode', 'isolation_level')
# How long an engine has to answer /v1/server-info after it starts. The published binary's fresh-PostgreSQL bootstrap
# took more than 120 s on a loaded runner (73 s and 23 s store steps, then a restart before serving); a published binary
# cannot be made faster.
READY_SECONDS = 300
# How long the browser ceremony against the published binary may take (15-18 s when it passes on a healthy runner).
PASSKEY_SECONDS = 90
# How long one backup or restore command may take: a bound on a wedged command, not a measured duration (each is
# measured and written in result.json's dr section).
DR_SECONDS = 600
# The file a registered folder holds; the backup carries it and the restored server serves it.
FOLDER_TEXT = 'Upgrade folder: keep this file.\n'
# The seeded demo administrator whose password proves first-passkey registration.
DEMO_EMAIL = 'demo@olivares.local'
DEMO_PASSWORD = 'olivares-demo-estate'
# The audit verify statuses of an intact chain: "unattested" is a chain no signed checkpoint covers yet
# (the fixture runs with --checkpoint-interval 0); "corrupt" or a missing report is a failure.
INTACT_LEDGER = ('ok', 'unattested', 'epoch_ok')


class KeyEcho:
    """A loopback provider endpoint: it answers a model list and keeps one fact, how many requests carried the key.

    The fixture opens the sealed provider key this way without ever reading it back: the engine unseals the key only to
    send it to its provider (POST /v1/m/sessions/providers/{ref}/test)."""

    def __init__(self, key: str):
        self.key = key.encode()
        self.carried = 0
        echo = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self) -> None:
                presented = self.headers.get('x-api-key') or self.headers.get('Authorization', '').removeprefix('Bearer ')
                if hmac.compare_digest(presented.encode(), echo.key):
                    echo.carried += 1
                body = json.dumps({'data': [{'type': 'model', 'id': 'claude-upgrade-fixture',
                                             'display_name': 'Upgrade fixture', 'created_at': '2026-01-01T00:00:00Z'}],
                                   'has_more': False, 'first_id': 'claude-upgrade-fixture',
                                   'last_id': 'claude-upgrade-fixture'}).encode()
                self.send_response(200)
                self.send_header('Content-Type', 'application/json')
                self.send_header('Content-Length', str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args: object) -> None:
                pass

        self.server = HTTPServer(('127.0.0.1', 0), Handler)
        self.url = 'http://127.0.0.1:' + str(self.server.server_port)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()

    def close(self) -> None:
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)


def spellings(value: str) -> dict:
    """The forms of a value the search looks for: as it is,
    URL-encoded, JSON-escaped, and standard and URL-safe base64 at each of the three alignments it can have inside a
    longer base64 text (the characters that also depend on the neighbouring bytes are left out)."""
    raw = value.encode()
    forms = {'plain': raw, 'url-encoded': urllib.parse.quote(value, safe='').encode(),
             'json-escaped': json.dumps(value)[1:-1].encode()}
    for shift, skip in ((0, 0), (1, 2), (2, 3)):
        end = (shift + len(raw)) * 8 // 6
        forms['base64+' + str(shift)] = base64.b64encode(b'\0' * shift + raw)[skip:end]
        forms['base64url+' + str(shift)] = base64.urlsafe_b64encode(b'\0' * shift + raw)[skip:end]
    return forms


def planted_in(path: Path, planted: dict) -> list:
    """The names (never the values) of the planted values a file holds in any spelling, read through gzip and tar as
    a backup bundle is written (core/dr/bundle.go)."""
    data = path.read_bytes()
    texts = [data]
    if data[:2] == b'\x1f\x8b':
        texts.append(gzip.decompress(data))
    for text in list(texts):
        try:
            with tarfile.open(fileobj=io.BytesIO(text)) as archive:
                texts += [archive.extractfile(member).read() for member in archive.getmembers() if member.isfile()]
        except tarfile.TarError:
            pass
    return sorted({name for name, value in planted.items()
                   for form in spellings(value).values() if any(form in text for text in texts)})


def refusal(body) -> str:
    """The sentence an error answer carries, whole: the scrubbed failure names why, not only the status, and a
    refusal cut short hides what was refused."""
    error = body.get('error') if isinstance(body, dict) else None
    if isinstance(error, dict):
        error = error.get('message') or error.get('code')
    return str(error or '')


# The engine looks up a session's provider before it starts, with the resolver of the host that runs this check. A lookup
# that fails there for a moment is not what this check measures, so that refusal alone is asked again.
LOOKUP_REFUSAL = 'session provider DNS resolution failed for '
LOOKUP_TRIES, LOOKUP_PAUSE = 4, 20


def last_line(text: str) -> str:
    """The last non-empty line of a command's output, whole: the sentence a refusal ends with."""
    lines = [line.strip() for line in text.splitlines() if line.strip()]
    return lines[-1] if lines else ''


class NotMeasured(RuntimeError):
    """A check that cannot run because an earlier one did not give it what it needs (the session of the initial
    server): recorded once under not_measured, never as a failure of its own; the earlier one is the failure."""


class CouldNotLook(RuntimeError):
    """The host refused the published server what a session needs, and the engine's own check of this host says
    so: the session across the upgrade cannot be measured here. Recorded under could_not_look; the run still fails."""


# The engine's own record of whether a confined child gets a private view of processes on this host, in its data
# directory (ProcessViewCheckFile of the sessions module): written when it starts and at every refusal.
PROCESS_VIEW_CHECK = 'process-view.json'

# The directories whose data directory a server of the run used: the initial estate (and its offline copy) and the
# clean servers the backups are restored on. Each is removed at the end; its host record is kept first.
SERVER_HOMES = ('fixture', 'fixture-offline', 'second-server', 'third-server')


def passkey_stage(path):
    """' at <stage>' for the stage passkey.cjs last entered; nothing unless the file holds one of its fixed-name shapes."""
    try:
        name = path.read_text()
    except OSError:
        return ''
    return ' at ' + name if re.fullmatch(r'(?=[a-z-]{1,24}$)[a-z]+(-[a-z]+)*', name) else ''


def digest(value):
    if isinstance(value, bytes):
        value = {'bytes': value.hex()}
    return hashlib.sha256(json.dumps(value, sort_keys=True, default=str).encode()).hexdigest()


CANONICAL_UUID = re.compile(r'[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}')
NIL_UUID = '00000000-0000-0000-0000-000000000000'


def is_recorded_data_directory(value):
    """Whether a data_directory setting matches the first-boot leader record."""
    if not isinstance(value, dict):
        return False
    keys = set(value.keys())
    if not ({'id'} <= keys <= {'id', 'server'}):
        return False
    directory_id = value['id']
    if type(directory_id) is not str or directory_id == NIL_UUID or CANONICAL_UUID.fullmatch(directory_id) is None:
        return False
    if 'server' in value and (type(value['server']) is not str or not value['server'].strip()):
        return False
    return True


def deployment_settings_snapshot(value):
    """Hash deployment_settings.doc across reviewed one-way first-boot transitions.

    A Community upgrade may apply any subset of three bounded boot writes:
    1. module profile v1 -> v2 (adding liveingest and updating modules.updated_at);
    2. first-boot data_directory leader recording (when absent before);
    3. first-boot modules_offered_at = 'community' recording (when absent before and
       a modules block is present; offerEditionModules in cmd/olivares/license_modules.go).
    """
    if not isinstance(value, str):
        return {}
    try:
        doc = json.loads(value)
    except json.JSONDecodeError:
        return {}  # Unrecognized documents keep the ordinary whole-value check.
    if not isinstance(doc, dict) or doc.get('version') != 'olivares.deployment.settings.v1':
        return {}
    has_dir = 'data_directory' in doc
    valid_dir = has_dir and is_recorded_data_directory(doc['data_directory'])
    has_offer = 'modules_offered_at' in doc
    modules = doc.get('modules')
    has_modules = isinstance(modules, dict)
    valid_community_offer = (
        has_modules
        and type(doc.get('modules_offered_at')) is str
        and doc['modules_offered_at'] == 'community'
    )

    def variants(base_doc):
        out = {'none': digest(base_doc)}
        if valid_dir:
            out['dir'] = digest({k: v for k, v in base_doc.items() if k != 'data_directory'})
        if valid_community_offer:
            out['offer'] = digest({k: v for k, v in base_doc.items() if k != 'modules_offered_at'})
        if valid_dir and valid_community_offer:
            out['dir+offer'] = digest(
                {k: v for k, v in base_doc.items() if k not in ('data_directory', 'modules_offered_at')}
            )
        return out

    result = {
        'has_dir': has_dir,
        'has_offer': has_offer,
        'has_modules': has_modules,
        'exact': variants(doc),
    }
    if has_modules:
        selected = modules.get('selected')
        if isinstance(selected, list) and all(isinstance(name, str) for name in selected):
            # reconcileModules changes modules.updated_at only during v1 -> v2 migration
            # (or when modules are added); Community offerEditionModules adds none.
            v2_after = copy.deepcopy(doc)
            v2_after['modules'].pop('updated_at', None)
            result['v2_after'] = variants(v2_after)
            if modules.get('version', '') in ('', 'olivares.module.profile.v1'):
                v2_expected = copy.deepcopy(v2_after)
                v2_expected['modules']['version'] = 'olivares.module.profile.v2'
                v2_expected['modules']['selected'] = sorted(set(selected) | {'liveingest'})
                result['v2_expected'] = digest(v2_expected)
    return result


def deployment_settings_boot_migrated(before, after):
    """Whether after is a reviewed first-boot transition of before on deployment_settings.doc."""
    if not before or not after:
        return False
    if (before['has_dir'] and not after['has_dir']) or (before['has_offer'] and not after['has_offer']):
        return False
    added_dir = (not before['has_dir']) and after['has_dir']
    added_offer = (not before['has_offer']) and after['has_offer']
    if added_offer and not before['has_modules']:
        return False
    key = (
        'dir+offer' if added_dir and added_offer else
        'dir' if added_dir else
        'offer' if added_offer else
        'none'
    )
    if key != 'none' and before['exact']['none'] == after['exact'].get(key):
        return True
    expected_v2 = before.get('v2_expected')
    if expected_v2 is not None and expected_v2 == after.get('v2_after', {}).get(key):
        return True
    return False


SYSTEM_TENANT_ID = 'ffffffff-ffff-ffff-ffff-ffffffffffff'
DEFAULT_DR_SCHEDULE_KEYS = frozenset((
    'enabled', 'cron', 'verify_cron', 'rpo_hours', 'retain_days', 'require_dual_control_restore',
))


def is_default_dr_schedule(raw_schedule):
    """Whether a dr.schedule setting value matches the exact first-boot default."""
    if not isinstance(raw_schedule, str):
        return False
    try:
        sched = json.loads(raw_schedule)
    except json.JSONDecodeError:
        return False
    if not isinstance(sched, dict):
        return False
    keys = set(sched.keys())
    if not (DEFAULT_DR_SCHEDULE_KEYS <= keys <= (DEFAULT_DR_SCHEDULE_KEYS | {'since'})):
        return False
    if 'since' in sched and (type(sched['since']) is not str
                             or re.fullmatch(r'\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z', sched['since']) is None):
        return False
    return (
        sched['enabled'] is True
        and type(sched['cron']) is str and sched['cron'] == '0 2 * * *'
        and type(sched['verify_cron']) is str and sched['verify_cron'] == '0 3 * * 0'
        and type(sched['rpo_hours']) is int and sched['rpo_hours'] == 24
        and type(sched['retain_days']) is int and sched['retain_days'] in (0, 30)
        and sched['require_dual_control_restore'] is False
    )


def system_org_dr_schedule_snapshot(row):
    """Hash the system org's settings before and after reviewed first-boot dr.schedule seeding."""
    if row.get('tenant_id') != SYSTEM_TENANT_ID or row.get('slug') != 'system':
        return {}
    raw = row.get('settings')
    if raw is None:
        settings = {}
    elif isinstance(raw, dict):
        settings = dict(raw)
    elif isinstance(raw, str):
        try:
            parsed = json.loads(raw)
        except json.JSONDecodeError:
            return {}
        if not isinstance(parsed, dict):
            return {}
        settings = parsed
    else:
        return {}
    if 'dr.schedule' not in settings:
        return {'unseeded_base': digest(settings)}
    if not is_default_dr_schedule(settings['dr.schedule']):
        return {}
    stripped = {k: v for k, v in settings.items() if k != 'dr.schedule'}
    return {'seeded_default_base': digest(stripped)}


OBSERVED_USE = {'auth_sessions': {'last_used_at', 'client_kind'}, 'api_tokens': {'last_used_at'}}


def snapshot_rows(tables):
    result = {}
    for table, keys, rows in tables:
        # SQLite's RLS connection context is not persisted customer state.
        if table == '_scope_tenant':
            continue
        entries = {}
        for row in rows:
            # These timestamps/counters are engine-maintained, not user settings.
            ignored = {'updated_at', 'version'} - set(keys)
            if table == 'leader_epoch':
                ignored |= {'epoch', 'holder', 'acquired_at'}
            # Auth/read requests append audit events; the ledger rows remain checked.
            if table == 'audit_heads':
                ignored |= {'seq', 'hash'}
            # Authenticated reads stamp observed use on a timing-dependent, best-effort write.
            ignored |= OBSERVED_USE.get(table, set())
            values = {k: digest(v) for k, v in row.items() if k not in ignored}
            identity = digest([row[k] for k in keys]) if keys else digest(values)
            entry = entries.setdefault(identity, {'count': 0, 'values': values})
            if table == 'deployment_settings' and 'doc' in row:
                entry['deployment_settings'] = deployment_settings_snapshot(row['doc'])
            if table == 'orgs' and 'settings' in row:
                entry['system_dr_schedule'] = system_org_dr_schedule_snapshot(row)
            if table == 'sessions_provider_profile':
                entry['naming'] = [row.get(name) for name in PROFILE_NAMING]
            entry['count'] += 1
        result[table] = entries
    return result


def boot_named(before, after):
    """An unnamed profile that boot named: empty before, a generated adopted shared account after."""
    return (before == [None, None, None] and isinstance(after, list) and after[1:] == ['adopted', 'shared']
            and isinstance(after[0], str) and re.fullmatch(r'[a-z][a-z0-9-]{0,31}', after[0]) is not None)


def row_diff(before, after):
    failures = []
    for table, rows in before.items():
        if table not in after:
            failures.append(table + ': table removed')
            continue
        for key, row in rows.items():
            other = after[table].get(key)
            if other is None or other['count'] < row['count']:
                failures.append(table + ': stored row removed ' + key)
                continue
            for field, value in row['values'].items():
                if other['values'].get(field) != value:
                    if (table == 'deployment_settings' and field == 'doc'
                            and deployment_settings_boot_migrated(
                                row.get('deployment_settings', {}),
                                other.get('deployment_settings', {}),
                            )):
                        continue
                    if (table == 'sessions_provider_profile' and field in PROFILE_NAMING
                            and boot_named(row.get('naming'), other.get('naming'))):
                        continue
                    unseeded = row.get('system_dr_schedule', {}).get('unseeded_base')
                    if (table == 'orgs' and field == 'settings' and unseeded is not None
                            and unseeded == other.get('system_dr_schedule', {}).get('seeded_default_base')):
                        continue
                    failures.append(table + '.' + field + ': stored value changed ' + key)
    return failures


def bundle_carries_identity(bundle: Path) -> bool:
    """Whether a DR bundle's non-secret manifest.json carries execution-environment-id."""
    with tarfile.open(bundle, 'r:*') as archive:
        member = None
        for entry in archive.getmembers():
            if entry.isfile() and entry.name in ('manifest.json', './manifest.json'):
                member = entry
                break
        if member is None:
            raise RuntimeError('published backup bundle has no manifest.json')
        raw = archive.extractfile(member)
        if raw is None:
            raise RuntimeError('published backup bundle manifest.json could not be read')
        manifest = json.loads(raw.read().decode('utf-8'))
    if not isinstance(manifest, dict):
        raise RuntimeError('published backup bundle manifest.json is not a JSON object')
    keys = manifest.get('keys') or []
    return any(isinstance(item, dict) and item.get('name') == 'execution-environment-id' for item in keys)


def without_source(method):
    """Run a restore while the original machine's tree cannot supply files."""
    @wraps(method)
    def restored(self, *args, **kwargs):
        source = self.out / 'fixture'
        offline = self.out / 'fixture-offline'
        source_folders = self.out / (self.home.name + '-folders')
        source.rename(offline)
        try:
            return method(self, *args, **kwargs)
        finally:
            try:
                self.stop()
            finally:
                try:
                    if source_folders.exists():
                        if self.folders.exists():
                            shutil.rmtree(self.folders)
                        source_folders.rename(self.folders)
                finally:
                    # Restoring registered folders can recreate this path. Those
                    # new target files are disposable; the original is offline.
                    if source.exists():
                        shutil.rmtree(source)
                    offline.rename(source)
    return restored


class Upgrade:
    def __init__(self, args):
        self.args = args
        self.out = args.output.resolve()
        self.out.mkdir(mode=0o700, parents=True, exist_ok=False)
        self.home = self.out / 'fixture'
        self.home.mkdir(mode=0o700)
        self.env = {k: v for k, v in os.environ.items() if k in
                    ('PATH', 'TMPDIR', 'LD_LIBRARY_PATH', 'NODE_PATH', 'PLAYWRIGHT_BROWSERS_PATH',
                     'PLAYWRIGHT_CHROMIUM_EXECUTABLE', 'ARCHIFY_CHROME_NO_SANDBOX', 'CHROME', 'RUNNER_TRACKING_ID')}
        self.env.update(HOME=str(self.home), XDG_CONFIG_HOME=str(self.home / '.config'), GOMAXPROCS='4')
        with socket.socket() as server:
            server.bind(('127.0.0.1', 0))
            self.origin = 'http://localhost:' + str(server.getsockname()[1])
        self.token = self.tenant = ''
        self.password = os.urandom(24).hex()
        self.provider_key = os.urandom(32).hex()
        # The stored secrets of a server: a vault item a person reads, a secret handed to sessions and a provider
        # key the engine holds. Each opens after the upgrade and after the restore.
        self.vault_password = os.urandom(24).hex()
        self.session_secret = os.urandom(24).hex()
        self.session_secret_planted = True
        self.opened_key = 'sk-ant-' + os.urandom(24).hex()
        self.dr_passphrase = os.urandom(24).hex()
        self.secrets = [self.password, self.provider_key, self.vault_password, self.session_secret,
                        self.opened_key, self.dr_passphrase]
        # Private to the fixture and removed at the end: the passkey, the backup and its passphrase.
        self.keys = self.out / 'keys'
        self.keys.mkdir(mode=0o700)
        self.echo = self.bundle = self.vault_name = self.opened_ref = self.folder_ref = None
        self.profile_ref = self.run_ref = self.published_bundle = None
        self.profile_homes = None
        self.paths, self.backup_reads = [], None
        self.folders = self.out / 'folders'
        # The engine finds the `claude` double first on its PATH, as the documented check runs it.
        stub = self.out / 'agent-cli'
        stub.mkdir(mode=0o700)
        account_guard = ('[ -r "$CLAUDE_CONFIG_DIR/upgrade-account" ] && '
                         '[ "$(cat "$CLAUDE_CONFIG_DIR/upgrade-account")" = upgrade-account-ready ] || exit 1\n')
        # Only a digest is embedded in the double; the value must arrive from the
        # restored store through the session's secret_env binding.
        digest = hashlib.sha256(self.session_secret.encode()).hexdigest()
        secret_guard = ('case "$line" in *verify-stored-session-secret*) '
                        "actual=$(printf '%s' \"$UPGRADE_SESSION_SECRET\" | sha256sum); "
                        '[ "${actual%% *}" = ' + digest + ' ] || exit 1;; esac\n')
        auth = 'if [ \"$1\" = auth ] && [ \"$2\" = status ]; then\n'
        agent = journey.CLAUDE_STUB.replace(auth, auth + account_guard)
        turn = 'while IFS= read -r line; do\n'
        agent = agent.replace(turn, turn + account_guard + secret_guard)
        (stub / 'claude').write_text(agent)
        (stub / 'claude').chmod(0o755)
        self.env['PATH'] = str(stub) + os.pathsep + self.env.get('PATH', '')
        self.process = None
        self.first_release = bool(getattr(args, 'first_release', False))
        self.result = {'database': args.database, 'steps': [], 'complete': False, 'failures': [],
                       'not_measured': [], 'could_not_look': [],
                       'published_sha256': None if args.published is None else hashlib.sha256(args.published.read_bytes()).hexdigest(),
                       'candidate_sha256': hashlib.sha256(args.candidate.read_bytes()).hexdigest()}

    def scrub(self, text):
        for secret in self.secrets:
            if secret:
                text = text.replace(secret, '<redacted>')
        return re.sub(r'olst_[A-Za-z0-9]+', '<redacted>', text)

    def call(self, method, path, body=None, expected=None, credential=True, decode=True):
        headers = {'Content-Type': 'application/json'}
        if self.token and credential:
            headers['Authorization'] = 'Bearer ' + self.token
        if self.tenant:
            headers['X-Olivares-Tenant'] = self.tenant
        if method == 'POST' and 'work-items' in path:
            headers['Idempotency-Key'] = str(uuid.uuid4())
        request = urllib.request.Request(self.origin + path, method=method, headers=headers,
                                         data=None if body is None else json.dumps(body).encode())
        try:
            with urllib.request.urlopen(request, timeout=30) as response:
                status, data = response.status, response.read()
        except urllib.error.HTTPError as error:
            status, data = error.code, error.read()
        self.result['steps'].append({'method': method, 'path': path, 'status': status})
        if expected is not None and status != expected:
            raise RuntimeError(method + ' ' + path + ': HTTP ' + str(status))
        if not decode:
            return status, data
        return status, json.loads(data) if data else None

    def read(self, path: str) -> tuple[int, object]:
        status, data = self.call('GET', path)
        error = data.get('error') if isinstance(data, dict) else None
        edition_refusal = (
            (status == 501 and (
                (path in REDTEAM_EDITION_ROUTES and isinstance(error, str) and 'Business' in error) or
                (path in RECORDING_EDITION_ROUTES and isinstance(error, dict) and error.get('code') == 'business_required'))) or
            (path in REDTEAM_EDITION_ROUTES | RECORDING_EDITION_ROUTES | WORK_ITEMS_EDITION_ROUTES | SESSION_TEMPLATES_EDITION_ROUTES
             and is_edition_required(status, data)))
        if status != 200 and not edition_refusal and not (
                status == 404 and path.startswith('/v1/m/') and
                isinstance(error, dict) and error.get('code') == 'module_not_enabled'):
            raise RuntimeError('GET ' + path + ': HTTP ' + str(status))
        return status, data

    def start(self, binary, label, seed=False):
        self.label = label
        raw = self.out / (label + '.raw')
        argv = [str(binary), 'serve', '--data-dir', str(self.home / 'data'),
                '--engine', self.args.database, '--listen', '127.0.0.1:' + self.origin.rsplit(':', 1)[1],
                '--grpc-listen', '127.0.0.1:0', '--insecure', '--checkpoint-interval', '0']
        if self.args.database == 'postgres':
            argv += ['--dsn', 'env:USERSPACE_APP_DSN', '--owner-dsn', 'env:USERSPACE_OWNER_DSN']
            if seed:
                argv += ['--admin-dsn', 'env:USERSPACE_ADMIN_DSN']
        if seed:
            argv += ['--seed-demo']
        with raw.open('wb') as log:
            self.process = subprocess.Popen(argv, env=self.env, stdout=log, stderr=log, start_new_session=True)
        (self.out / 'process.json').write_text(json.dumps({'pid': self.process.pid, 'pgid': self.process.pid}))
        started = time.monotonic()
        deadline = started + READY_SECONDS
        probe = 'no probe ran'
        while time.monotonic() < deadline:
            if self.process.poll() is not None:
                raise RuntimeError(label + ': engine exited ' + str(self.process.returncode))
            try:
                # Readiness uses no session: a bearer authenticates on every route and records its
                # use, which would change the previous stage's stored last_used_at. Only the status
                # counts, so an error page that is not JSON is reported, not raised.
                status = self.call('GET', '/v1/server-info', credential=False, decode=False)[0]
                probe = 'HTTP ' + str(status)
                if status == 200:
                    actual = hashlib.sha256(Path('/proc/' + str(self.process.pid) + '/exe').read_bytes()).hexdigest()
                    if actual != hashlib.sha256(binary.read_bytes()).hexdigest():
                        raise RuntimeError('running executable digest differs')
                    self.result.setdefault('running_sha256', {})[label] = actual
                    # The candidate's first start on the published data is the upgrade: its migrations run here.
                    self.result.setdefault('ready_seconds', {})[label] = round(time.monotonic() - started, 1)
                    return
            except (OSError, urllib.error.URLError) as failure:
                probe = str(getattr(failure, 'reason', failure))
            time.sleep(.2)
        # Not started is not broken compatibility: say what the start waited on and where it stopped.
        log = last_line(self.scrub(raw.read_text(errors='replace'))) if raw.exists() else ''
        raise RuntimeError(label + ': startup timeout: GET /v1/server-info did not answer 200 within '
                           + str(READY_SECONDS) + ' s (last probe: ' + probe + '; engine log ends: '
                           + (log or 'nothing') + ')')

    def stop(self):
        if self.process is not None:
            if self.process.poll() is None:
                os.killpg(self.process.pid, signal.SIGTERM)
                try:
                    self.process.wait(timeout=20)
                except subprocess.TimeoutExpired:
                    os.killpg(self.process.pid, signal.SIGKILL)
                    self.process.wait(timeout=10)
            self.process = None
            raw = self.out / (self.label + '.raw')
            (self.out / (self.label + '.log')).write_text(self.scrub(raw.read_text(errors='replace')))
            raw.unlink()
            (self.out / 'process.json').unlink(missing_ok=True)

    def login(self):
        self.token = ''
        self.token = self.call('POST', '/v1/auth/login',
                              {'email': DEMO_EMAIL, 'password': DEMO_PASSWORD}, 200)[1]['token']
        self.secrets.append(self.token)
        who = self.call('GET', '/v1/auth/whoami', expected=200)[1]
        self.tenant = who['grants'][0]['tenant']
        return who

    def command(self, binary, argv):
        run = subprocess.run([str(binary), *argv], env=dict(self.env, OLIVARES_TOKEN=self.token),
                             cwd=self.home, capture_output=True, text=True, timeout=120)
        if run.returncode:
            raise RuntimeError('CLI ' + argv[0] + ': exit ' + str(run.returncode))
        return {'exit': run.returncode, 'json': json.loads(run.stdout)}

    def pg_query(self, sql):
        url = urllib.parse.urlsplit(os.environ['USERSPACE_POSTGRES_DSN'])
        env = dict(self.env, PGHOST=url.hostname, PGPORT=str(url.port or 5432),
                   PGUSER=urllib.parse.unquote(url.username or ''),
                   PGPASSWORD=urllib.parse.unquote(url.password or ''), PGDATABASE=self.database)
        bindir = os.environ.get('USERSPACE_PG_BINDIR')
        psql = str(Path(bindir) / 'psql') if bindir else 'psql'
        run = subprocess.run([psql, '-XAt', '-v', 'ON_ERROR_STOP=1', '-c', sql],
                             env=env, capture_output=True, text=True, timeout=60)
        if run.returncode:
            detail = last_line(self.scrub(run.stderr))
            raise RuntimeError('fixture PostgreSQL snapshot failed' + (': ' + detail if detail else ''))
        return run.stdout.splitlines()

    def provision(self, binary=None):
        url = urllib.parse.urlsplit(os.environ['USERSPACE_POSTGRES_DSN'])
        if url.hostname not in ('localhost', '127.0.0.1', '::1'):
            raise ValueError('upgrade fixture requires a disposable loopback PostgreSQL service')
        self.secrets.append(urllib.parse.unquote(url.password or ''))
        suffix = uuid.uuid4().hex[:12]
        self.database = 'userspace_' + suffix
        roles = [self.database + '_' + role for role in ('app', 'owner', 'admin')]
        self.env['USERSPACE_MAINTENANCE_DSN'] = os.environ['USERSPACE_POSTGRES_DSN']
        for role, key in zip(roles, ('APP', 'OWNER', 'ADMIN')):
            host = '[' + url.hostname + ']' if ':' in url.hostname else url.hostname
            self.env['USERSPACE_' + key + '_DSN'] = urllib.parse.urlunsplit(
                (url.scheme, role + ':' + self.password + '@' + host + ':' + str(url.port or 5432),
                 '/' + self.database, url.query, ''))
        with tempfile.NamedTemporaryFile(mode='w', dir=self.keys, prefix='db-password-') as credential:
            credential.write(self.password)
            credential.flush()
            self.command(binary or self.args.published or self.args.candidate, ['db', 'init', '--superuser-dsn', 'env:USERSPACE_MAINTENANCE_DSN',
                         '--database', self.database, '--app-role', roles[0], '--app-password-file', credential.name,
                         '--owner-role', roles[1], '--owner-password-file', credential.name,
                         '--admin-role', roles[2], '--admin-password-file', credential.name, '-o', 'json'])

    def install_inventory(self, binary=None):
        # Without --admin-dsn the engine reads the tenant inventory only through the closed
        # routine a DBA installs once the tables exist (docs/DIRECTORY-USER-AUTHORITY.md).
        self.command(binary or self.args.published or self.args.candidate, ['db', 'init', '--install-directory-inventory',
                     '--superuser-dsn', 'env:USERSPACE_MAINTENANCE_DSN', '--database', self.database,
                     '--app-role', self.database + '_app', '--owner-role', self.database + '_owner', '-o', 'json'])

    def rows(self):
        tables = []
        if self.args.database == 'sqlite':
            with sqlite3.connect('file:' + str(self.home / 'data/olivares.db') + '?mode=ro', uri=True) as db:
                db.row_factory = sqlite3.Row
                for (name,) in db.execute("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'").fetchall():
                    quoted = '"' + name.replace('"', '""') + '"'
                    info = db.execute('PRAGMA table_info(' + quoted + ')').fetchall()
                    keys = [row['name'] for row in sorted(info, key=lambda r: r['pk']) if row['pk']]
                    tables.append((name, keys, [dict(row) for row in db.execute('SELECT * FROM ' + quoted)]))
        else:
            for name in self.pg_query("SELECT tablename FROM pg_tables WHERE schemaname='public' ORDER BY tablename"):
                quoted = '"' + name.replace('"', '""') + '"'
                keys = self.pg_query("SELECT a.attname FROM pg_index i JOIN pg_attribute a ON a.attrelid=i.indrelid "
                                     "AND a.attnum=ANY(i.indkey) WHERE i.indrelid=('public.' || "
                                     "quote_ident('" + name.replace("'", "''") + "'))::regclass AND i.indisprimary "
                                     "ORDER BY array_position(i.indkey,a.attnum)")
                rows = [json.loads(line) for line in self.pg_query('SELECT row_to_json(r) FROM (SELECT * FROM public.' + quoted + ') r')]
                tables.append((name, keys, rows))
        if not tables:
            raise RuntimeError('store snapshot found no tables')
        snapshot = snapshot_rows(tables)
        if sum(entry['count'] for rows in snapshot.values() for entry in rows.values()) == 0:
            raise RuntimeError('store snapshot found no stored rows')
        return snapshot

    def step_up(self, label):
        """The passkey ceremony in a headless browser. The first run registers the person's passkey and keeps it;
        a later run (the upgraded engine, the restored one) only steps up with that same passkey."""
        # Never retain browser stderr, even after token scrubbing: the stage file names where it stopped.
        stage_file = self.home / 'passkey.stage'
        ceremony = subprocess.Popen(['node', str(Path(__file__).with_name('passkey.cjs'))],
                                    env=self.env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                    stderr=subprocess.DEVNULL, text=True, start_new_session=True)
        try:
            try:
                output, _ = ceremony.communicate(json.dumps({'origin': self.origin, 'token': self.token,
                                                             'tenant': self.tenant, 'password': DEMO_PASSWORD,
                                                             'stageFile': str(stage_file),
                                                             'credentialFile': str(self.keys / 'passkey.json')}),
                                                 timeout=PASSKEY_SECONDS)
            except subprocess.TimeoutExpired:
                raise RuntimeError(label + ' passkey ceremony timed out' + passkey_stage(stage_file)) from None
            if ceremony.returncode or json.loads(output)['aal'] != 3:
                raise RuntimeError(label + ' passkey ceremony failed' + passkey_stage(stage_file))
        finally:
            try:
                os.killpg(ceremony.pid, signal.SIGTERM)
            except ProcessLookupError:
                pass
            try:
                ceremony.wait(timeout=10)
            except subprocess.TimeoutExpired:
                os.killpg(ceremony.pid, signal.SIGKILL)
                ceremony.wait(timeout=10)

    def probe(self, name, check, *args):
        """Run one named check of the stored secrets or the restore; a failure is recorded under its name and the
        run goes on, so one measurement does not hide the others."""
        try:
            check(*args)
        except CouldNotLook as error:
            self.result['could_not_look'].append(name + ': ' + self.scrub(str(error)))
        except NotMeasured as error:
            self.result['not_measured'].append(name + ': ' + self.scrub(str(error)))
        except (OSError, ValueError, KeyError, TypeError, RuntimeError, subprocess.SubprocessError) as error:
            self.result['failures'].append(name + ': ' + self.scrub(str(error)))

    def process_view(self, label):
        """The engine's own check of this host, as it recorded it in its data directory, or None when it wrote none."""
        try:
            check = json.loads((self.home / 'data' / PROCESS_VIEW_CHECK).read_text())
        except (OSError, ValueError):
            check = None
        if not isinstance(check, dict):
            check = None
        self.result.setdefault('process_view', {})[label] = check
        return check

    def keep_host_records(self):
        """Each server's own check of this host (process-view.json: whether a session gets a private view of
        processes, the kernel's refusal and its remedy; no credential), kept scrubbed as process-view.<server>.json
        beside the results before the servers' directories are removed, so a refused session can be read after the
        job (the workflow keeps the results of a red run)."""
        # Never in the way of the removal that follows: a record that cannot be read or kept is not kept.
        for name in SERVER_HOMES:
            try:
                text = (self.out / name / 'data' / PROCESS_VIEW_CHECK).read_text(errors='replace')
                (self.out / ('process-view.' + name + '.json')).write_text(self.scrub(text))
            except OSError:
                continue

    def passed(self):
        """Green only when every check ran and none failed: a check not measured or a host that could not look is not
        a pass."""
        return (self.result['complete'] and not self.result['failures'] and not self.result['not_measured']
                and not self.result['could_not_look'])

    def open_upgraded(self):
        """The upgraded server in use, once its stored rows were compared: the second person signs in, the first steps
        up with the passkey made on 0.9, and every stored secret opens."""
        self.start(self.args.candidate, 'candidate-open')
        self.login()
        self.probe('the viewer signs in after the upgrade', self.sign_in, 'candidate')
        self.probe('the session after the upgrade', self.session, 'candidate')
        self.step_up('candidate')
        self.open_secrets('candidate')
        # What the backup is taken of: the restored server must read the same.
        self.backup_reads = {path: self.read(path) for path in self.paths}

    def cli(self, binary, argv):
        """One CLI command whatever its exit status: the status and its scrubbed output."""
        run = subprocess.run([str(binary), *argv], env=self.env, cwd=self.home, stdin=subprocess.DEVNULL,
                             capture_output=True, text=True, timeout=DR_SECONDS)
        return run.returncode, self.scrub(run.stdout + run.stderr)

    def store_args(self, admin=False):
        if self.args.database == 'sqlite':
            return ['--data-dir', str(self.home / 'data'), '--engine', 'sqlite']
        argv = ['--data-dir', str(self.home / 'data'), '--engine', 'postgres',
                '--dsn', 'env:USERSPACE_APP_DSN', '--owner-dsn', 'env:USERSPACE_OWNER_DSN']
        return argv + (['--admin-dsn', 'env:USERSPACE_ADMIN_DSN'] if admin else [])

    def pg_tool(self, flag, name):
        """--pg-dump/--pg-restore from USERSPACE_PG_BINDIR (a client at least as new as the server), else PATH's."""
        bindir = os.environ.get('USERSPACE_PG_BINDIR')
        return [flag, str(Path(bindir) / name)] if bindir and self.args.database == 'postgres' else []

    def audit_verify(self, binary, label):
        """The signed record verifies. 0.9 Community answers audit verify with the edition refusal: recorded only."""
        rc, out = self.cli(binary, ['audit', 'verify', *self.store_args(), '--tenant', self.tenant])
        start = out.find('{')
        try:
            status = json.loads(out[start:out.rfind('}') + 1]).get('status') if start >= 0 else None
        except json.JSONDecodeError:
            status = None
        self.result.setdefault('audit_verify', {})[label] = {'exit': rc, 'status': status}
        if label != 'published' and (rc or status not in INTACT_LEDGER):
            raise RuntimeError('exit ' + str(rc) + ', status ' + str(status) + ': ' + last_line(out))

    def sign_in(self, label):
        """The second person, whose password an administrator typed on 0.9, still signs in."""
        status, body = self.call('POST', '/v1/auth/login', {'email': 'upgrade-viewer@example.invalid',
                                 'password': self.password}, credential=False)
        token = body.get('token') if status == 200 and isinstance(body, dict) else None
        if token:
            self.secrets.append(token)
        self.result.setdefault('signed_in', {})[label] = status
        if not token:
            raise RuntimeError('the viewer\'s sign-in answered HTTP ' + str(status))

    def frames(self, ref, seconds=3):
        """The session's output lines from its live attach stream, read until the stream's timeout."""
        request = urllib.request.Request(self.origin + '/v1/m/sessions/runs/' + ref + '/attach?from=0',
                                         headers={'Authorization': 'Bearer ' + self.token, 'X-Olivares-Tenant': self.tenant})
        lines = []
        try:
            with urllib.request.urlopen(request, timeout=seconds) as stream:
                for raw in stream:
                    line = raw.decode(errors='replace').strip()
                    if line.startswith('data:'):
                        try:
                            lines.append(json.loads(line[5:]).get('line', ''))
                        except (ValueError, AttributeError):
                            pass
        except urllib.error.HTTPError as error:
            raise RuntimeError('attach: HTTP ' + str(error.code)) from None
        except (TimeoutError, urllib.error.URLError, OSError):
            pass  # the stream is read until its timeout; what arrived is what counts
        return lines

    def turn(self, ref, text):
        """One prompt; the answer is the double's reply in the session's output."""
        before = sum(journey.REPLY in line for line in self.frames(ref))
        status, body = self.call('POST', '/v1/m/sessions/runs/' + ref + '/input',
                                 {'line': json.dumps({'type': 'user', 'message': {'role': 'user', 'content': text}})})
        if status not in (200, 202, 204):
            raise RuntimeError('input: HTTP ' + str(status) + ': ' + refusal(body))
        for _ in range(20):
            if sum(journey.REPLY in line for line in self.frames(ref)) > before:
                return
            time.sleep(.5)
        raise RuntimeError('no answer to a turn')

    def own_seat(self, ref, who, binary, label):
        """The tool's own login is a subscription seat: on a server of more than one person it runs only for the
        person who owns it, so the administrator who adds it names it as an account and claims it as their own.
        Since 1.0.4 naming a login nobody owns yet is an Engineer capability (shared providers). A Community server
        names it at its next start, so there the server restarts before the claim."""
        path = '/v1/m/sessions/provider-accounts/' + str(ref) + '/adopt'
        status, body = self.call('POST', path, {})
        if is_edition_required(status, body):
            self.stop()
            if self.args.database == 'postgres':
                self.install_inventory(binary)
            self.start(binary, label + '-named')
            self.login()
            self.step_up(label + '-named')
        elif status != 200:
            raise RuntimeError('POST ' + path + ': HTTP ' + str(status))
        status, account = self.call('POST', '/v1/m/sessions/provider-accounts/' + str(ref) + '/claim', {})
        if status != 200 or not isinstance(account, dict) or account.get('owner_id') != who['user_id']:
            raise RuntimeError('the administrator could not claim the subscription seat: HTTP ' + str(status) + ': ' +
                               refusal(account))

    def start_session(self, path, body):
        """POST the start or the resume of a session; asked again while the only refusal is the provider's lookup."""
        for tries_left in reversed(range(LOOKUP_TRIES)):
            status, answer = self.call('POST', path, body)
            if not tries_left or status != 502 or LOOKUP_REFUSAL not in refusal(answer):
                return status, answer
            print(path + ': ' + self.scrub(refusal(answer)) + '; asked again in ' + str(LOOKUP_PAUSE) + ' s',
                  file=sys.stderr, flush=True)
            time.sleep(LOOKUP_PAUSE)

    def session(self, label):
        """A session in the registered folder answers a turn; afterwards it is still listed by its name, the
        stored events of that turn are still there, and it resumes and answers again."""
        seed_label = 'candidate' if self.first_release else 'published'
        if label == seed_label:
            if self.profile_ref is None or self.folder_ref is None:
                raise RuntimeError('no Claude Code account or folder to run a session in')
            status, run = self.start_session('/v1/m/sessions/runs', {'provider_profile_ref': self.profile_ref,
                                    'workspace_ref': self.folder_ref, 'transport': 'stream-json',
                                    'permission_mode': 'default', 'name': 'upgrade-session'})
            if status not in (200, 201) or not isinstance(run, dict):
                reason = 'POST /v1/m/sessions/runs: HTTP ' + str(status) + ': ' + refusal(run)
                check = self.process_view(label)
                # The published binary is the one users run: when its own check says this host refuses the view of
                # processes a session of a server of several people needs, the host is what was measured. Only when
                # this refusal is that check's: the engine says the record's refusal in its 502, and a record written
                # earlier does not explain a refusal of another cause.
                said = check.get('refusal') if check is not None else None
                if (label == 'published' and status == 502 and check is not None and check.get('available') is False
                        and isinstance(said, str) and said and said in reason):
                    raise CouldNotLook(reason)
                raise RuntimeError(reason)
            self.run_ref = run['run_ref']
        elif self.run_ref is None:
            raise NotMeasured('the initial server started no session to carry across')
        else:
            status, listed = self.call('GET', '/v1/m/sessions/runs')
            names = {item.get('run_ref'): item.get('name') for item in (listed or {}).get('items', [])}
            if names.get(self.run_ref) != 'upgrade-session':
                raise RuntimeError('the session is not listed by its name')
            if len(self.run_events()) < self.result['session_events'][seed_label]:
                raise RuntimeError('the session\'s record of its earlier turn is gone')
            status, body = self.start_session('/v1/m/sessions/runs/' + self.run_ref + '/resume', {})
            if status not in (200, 201, 202):
                raise RuntimeError('resume: HTTP ' + str(status) + ': ' + refusal(body))
        self.turn(self.run_ref, 'answer on the ' + label + ' server')
        self.call('POST', '/v1/m/sessions/runs/' + self.run_ref + '/stop', {})
        events = len(self.run_events())
        if label == seed_label and events < 1:
            raise RuntimeError('the initial session recorded no durable events')
        self.result.setdefault('session', {})[label] = 'answered a turn'
        self.result.setdefault('session_events', {})[label] = events

    def run_events(self):
        """The run's stored events (its durable record, kept after it stopped), in sequence order."""
        status, events = self.call('GET', '/v1/m/sessions/runs/' + self.run_ref + '/events')
        if status != 200 or not isinstance(events, dict):
            raise RuntimeError('GET the session\'s events: HTTP ' + str(status))
        return events.get('items') or []

    def store_secrets(self, who, workspace, label='published'):
        """Plant one of each stored secret, a folder with a file, then open each on the initial server: the check proves
        itself."""
        self.vault_name = 'vault/' + who['user_id'] + '/upgrade-login'
        item = json.dumps({'type': 'login', 'username': 'upgrade', 'password': self.vault_password})
        for name, value in ((self.vault_name, item), ('env/UPGRADE_SESSION_SECRET', self.session_secret)):
            status, answer = self.call('PUT', '/v1/console/secrets?scope=tenant', {'name': name, 'value': value,
                                       'description': 'Kept across the upgrade'})
            if name.startswith('env/') and is_edition_required(status, answer):
                # Secrets for sessions are an Engineer capability: a Community server of 1.0.4 or later stores none.
                self.session_secret_planted = False
            elif status not in (200, 201):
                raise RuntimeError('PUT ' + name.split('/')[0] + '/ secret: HTTP ' + str(status))
        self.opened_ref = self.call('POST', '/v1/m/sessions/providers', {'kind': 'anthropic',
                                    'display_name': 'Upgrade opened key', 'base_url': self.echo.url,
                                    'api_key': self.opened_key}, 201)[1]['provider_ref']
        root = self.folders / 'upgrade'
        root.mkdir(parents=True, exist_ok=True)
        (root / 'keep.md').write_text(FOLDER_TEXT)
        # The upgrade folder also holds the administrator's adopted account home
        # (`upgrade/account`); 1.0.2+ refuses registering an unowned shared folder
        # over a person's owned provider profile home (persons_homes.go).
        status, folder = self.call('POST', '/v1/m/sessions/workspaces', {'name': 'Upgrade folder',
                                   'root_path': str(root), 'workspace_id': workspace['id'],
                                   'owner': who['user_id']})
        if status not in (200, 201):
            raise RuntimeError('POST /v1/m/sessions/workspaces: HTTP ' + str(status) + ': ' + refusal(folder))
        self.folder_ref = folder['workspace_ref']
        self.open_secrets(label)

    def open_secrets(self, label):
        """Each stored secret opens: the person reads their vault item back, the engine sends the sealed provider key
        to its provider, a session reads its secret, and the registered folder serves its file."""
        if self.vault_name is None or self.opened_ref is None or self.folder_ref is None:
            raise RuntimeError('nothing was planted on the published server')
        opened = {}
        status, body = self.call('POST', '/v1/console/secrets/reveal?scope=tenant', {'name': self.vault_name})
        value = json.loads(body.get('value', '{}')) if status == 200 and isinstance(body, dict) else {}
        opened['vault item reveals its value'] = hmac.compare_digest(str(value.get('password', '')),
                                                                     self.vault_password)
        carried = self.echo.carried
        status, _ = self.call('POST', '/v1/m/sessions/providers/' + self.opened_ref + '/test')
        opened['provider key reaches its provider'] = status == 200 and self.echo.carried > carried
        status, listed = self.call('GET', '/v1/console/secrets?scope=tenant')
        names = {entry.get('name') for entry in (listed or {}).get('secrets', [])} if status == 200 else set()
        if self.session_secret_planted:
            opened['session secret is stored'] = 'env/UPGRADE_SESSION_SECRET' in names
            try:
                session_secret = self.session_secret_opens()
            except (RuntimeError, OSError):
                session_secret = False
            if session_secret is None:
                opened['session secret attach refused by edition'] = True
            else:
                opened['session secret opens in a session'] = session_secret
        else:
            opened['session secret refused by edition when it was planted'] = True
        opened['vault item is listed'] = self.vault_name in names
        status, read = self.call('GET', '/v1/m/sessions/workspaces/' + self.folder_ref + '/files/raw?path=keep.md')
        content = read.get('content', '') if status == 200 and isinstance(read, dict) else ''
        if isinstance(read, dict) and read.get('encoding') == 'base64':
            content = base64.b64decode(content).decode(errors='replace')
        opened['folder serves its file'] = content == FOLDER_TEXT
        self.result.setdefault('opened', {})[label] = opened
        lost = [name for name, ok in opened.items() if not ok]
        if lost:
            raise RuntimeError(', '.join(lost) + ': no')

    def session_secret_opens(self):
        status, run = self.start_session('/v1/m/sessions/runs', {
            'provider_profile_ref': self.profile_ref, 'workspace_ref': self.folder_ref,
            'transport': 'stream-json', 'permission_mode': 'default',
            'secret_env': [{'env': 'UPGRADE_SESSION_SECRET', 'secret': 'env/UPGRADE_SESSION_SECRET'}]})
        if is_edition_required(status, run):
            return None
        if status not in (200, 201) or not isinstance(run, dict) or not run.get('run_ref'):
            return False
        ref = run['run_ref']
        try:
            self.turn(ref, 'verify-stored-session-secret')
            return True
        finally:
            self.call('POST', '/v1/m/sessions/runs/' + ref + '/stop', {})

    def core_version(self):
        """The newest core migration the store records (schema_migrations_core): what a forward-version check reads."""
        if self.args.database == 'sqlite':
            with sqlite3.connect('file:' + str(self.home / 'data/olivares.db') + '?mode=ro', uri=True) as db:
                versions = [row[0] for row in db.execute('SELECT version FROM schema_migrations_core')]
        else:
            versions = self.pg_query('SELECT version FROM public.schema_migrations_core')
        return max(int(version) for version in versions)

    def backup(self, binary):
        """The documented backup (olivares dr backup): by the published release before the upgrade, and by the
        candidate of the upgraded server, which is also searched for planted values."""
        passphrase = self.keys / 'dr-passphrase'
        passphrase.write_text(self.dr_passphrase)
        passphrase.chmod(0o600)
        published = self.args.published is not None and binary == self.args.published
        bundle = self.keys / ('published.drbundle' if published else 'estate.drbundle')
        started = time.monotonic()
        rc, out = self.cli(binary, ['dr', 'backup', *self.store_args(admin=True), '--out', str(bundle),
                           '--passphrase-file', str(passphrase), *self.pg_tool('--pg-dump', 'pg_dump')])
        record = self.result.setdefault('older_bundle' if published else 'dr', {})
        record.update(backup_exit=rc, backup_seconds=round(time.monotonic() - started, 1),
                      backup_says=[line[:300] for line in out.splitlines() if line.strip()][-12:])
        if rc:
            raise RuntimeError('dr backup exit ' + str(rc) + ': ' + last_line(out))
        if published:
            self.published_bundle = bundle
            if 'copy the registered folders separately' in out:
                # Capture the supplemental backup now, while the source is available.
                # The later restore must not read the original machine's folders.
                shutil.copytree(self.folders, self.keys / 'published-folders')
            return
        self.bundle = bundle
        self.search_backup(bundle)

    def search_backup(self, bundle):
        """No stored secret is in the backup file in plain text: the search first finds a value planted on purpose,
        so that finding none in the bundle means none."""
        planted = {'person-password': self.password, 'vault-password': self.vault_password,
                   'session-secret': self.session_secret, 'provider-key': self.provider_key,
                   'opened-provider-key': self.opened_key, 'backup-passphrase': self.dr_passphrase}
        control = self.keys / 'control'
        control.write_bytes(gzip.compress(b'planted on purpose: ' + base64.b64encode(b'x' + self.vault_password.encode())))
        found = {'control': planted_in(control, planted), 'bundle': planted_in(bundle, planted)}
        control.unlink()
        self.result['dr']['planted_values_found'] = found
        if found['control'] != ['vault-password']:
            raise RuntimeError('the search did not find the value planted on purpose: zero would prove nothing')
        if found['bundle']:
            raise RuntimeError('the backup file holds planted values: ' + ', '.join(sorted(set(found['bundle']))))

    def target_state(self):
        """What the second server holds: its tables, or the files of its data directory and of its folders. A
        refused restore must leave it as it was."""
        if self.args.database == 'postgres':
            return self.pg_query("SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY tablename")
        return sorted(str(path) for root in (self.home / 'data', self.folders) if root.exists()
                      for path in root.rglob('*'))

    def clean_server(self, name, bundle):
        """Move to a clean server: the previous one is gone, and its folder with it (the restore must bring the file
        back), a new home and data directory, a new PostgreSQL database. Returns the restore's command line."""
        if self.folders.exists():
            self.folders.rename(self.out / (self.home.name + '-folders'))
        self.home = self.out / (name + '-server')
        self.home.mkdir(mode=0o700)
        self.env = dict(self.env, HOME=str(self.home), XDG_CONFIG_HOME=str(self.home / '.config'))
        argv = ['dr', 'restore', '--in', str(bundle), *self.store_args(admin=True),
                *self.pg_tool('--pg-restore', 'pg_restore')]
        if self.args.database == 'postgres':
            self.provision(self.args.candidate)
            # The DBA connection a restore of the directory inventory needs addresses the target database itself.
            url = urllib.parse.urlsplit(os.environ['USERSPACE_POSTGRES_DSN'])
            self.env['USERSPACE_TARGET_SUPERUSER_DSN'] = urllib.parse.urlunsplit(
                (url.scheme, url.netloc, '/' + self.database, url.query, ''))
            argv += ['--superuser-dsn', 'env:USERSPACE_TARGET_SUPERUSER_DSN']
        return argv

    @without_source
    def restore_published(self, before):
        """A backup the published release took before the upgrade, restored by the candidate on a third clean server.
        A 1.0+ bundle carries the execution-environment identity so the restored accounts and sessions work directly;
        a pre-1.0 (0.9) bundle carries none, so the restore must say so and a re-added account claims a fresh seat."""
        if self.published_bundle is None:
            raise RuntimeError('the published release took no backup')
        argv = self.clean_server('third', self.published_bundle)
        older = self.result['older_bundle']
        # 0.9's PostgreSQL backup does not read the folder registry and says so («copy the registered folders
        # separately»): restore the supplemental copy taken with that backup, and record the manual step.
        if any('copy the registered folders separately' in line for line in older.get('backup_says', [])):
            shutil.copytree(self.keys / 'published-folders', self.folders)
            older['folders_copied_by_hand'] = True
        rc, out = self.cli(self.args.candidate, argv + ['--passphrase-file', str(self.keys / 'dr-passphrase')])
        if rc:
            older.update(restore_exit=rc, restore_says=[line[:300] for line in out.splitlines() if line.strip()][-12:],
                         says_what_happens=False)
            raise RuntimeError('dr restore exit ' + str(rc) + ': ' + last_line(out))
        expected = bundle_carries_identity(self.published_bundle)
        carries_identity = 'carries the identity of the server that took the backup' in out
        no_identity = 'carries no execution-environment identity' in out
        says_expected = (carries_identity == expected) and (no_identity == (not expected))
        older.update(restore_exit=rc, restore_says=[line[:300] for line in out.splitlines() if line.strip()][-12:],
                     says_what_happens=says_expected,
                     expected_identity=expected,
                     carried_identity=carries_identity)
        if not says_expected:
            self.result['failures'].append(
                'the restore of a published backup did not match the bundle identity '
                f'(expected_identity={expected}, carries_identity={carries_identity}, no_identity={no_identity})')
        self.result['failures'] += ['older-restored ' + failure for failure in row_diff(before, self.rows())]
        self.start(self.args.candidate, 'older-restored')
        who = self.login()
        self.probe('the viewer signs in on the server restored from published', self.sign_in, 'older-restored')
        self.step_up('older-restored')
        if self.run_ref is None:
            # Nothing to resume: the initial server's session is its own failure, not one more here; the rest of the
            # restored server is still measured.
            older['resume'] = {'measured': False, 'why': 'the initial server started no session to carry across'}
            self.result['not_measured'].append('resume after published restore: the initial server started no '
                                               'session to carry across')
        else:
            status, body = self.start_session('/v1/m/sessions/runs/' + str(self.run_ref) + '/resume', {})
            older['resume'] = {'status': status, 'refusal': refusal(body)}
        if expected:
            if self.run_ref is not None:
                if status not in (200, 201, 202):
                    raise RuntimeError('resume after published restore: HTTP ' + str(status) + ': ' + refusal(body))
                self.turn(self.run_ref, 'answer after published restore')
                self.call('POST', '/v1/m/sessions/runs/' + str(self.run_ref) + '/stop', {})
            status, run = self.start_session('/v1/m/sessions/runs', {'provider_profile_ref': self.profile_ref,
                                    'workspace_ref': self.folder_ref, 'transport': 'stream-json',
                                    'permission_mode': 'default', 'name': 'with-the-restored-account'})
            older['start_with_restored_account'] = {'status': status, 'refusal': refusal(run)}
            if status not in (200, 201) or not isinstance(run, dict) or not run.get('run_ref'):
                raise RuntimeError('a session with the restored account: HTTP ' + str(status) + ': ' + refusal(run))
            self.turn(run['run_ref'], 'answer with the restored account')
            self.call('POST', '/v1/m/sessions/runs/' + run['run_ref'] + '/stop', {})
            older['new_session'] = 'answered a turn'
        else:
            status, body = self.call('POST', '/v1/m/sessions/runs', {'provider_profile_ref': self.profile_ref,
                                     'workspace_ref': self.folder_ref, 'transport': 'stream-json',
                                     'permission_mode': 'default', 'name': 'with-the-restored-account'})
            older['start_with_restored_account'] = {'status': status, 'refusal': refusal(body)}
            status, profile = self.call('POST', '/v1/m/sessions/provider-profiles', {'driver': 'claude', **self.profile_homes,
                                        'display_name': 'Upgrade profile, added again', 'auth_source': 'provider_account_home'})
            older['added_again'] = {'status': status, 'refusal': refusal(profile)}
            ref = (profile.get('ref') or profile.get('profile_ref')) if isinstance(profile, dict) else None
            if status != 201 or not ref:
                raise RuntimeError('the account could not be added again: HTTP ' + str(status) + ': ' + refusal(profile))
            self.own_seat(ref, who, self.args.candidate, 'older-restored')
            status, run = self.start_session('/v1/m/sessions/runs', {'provider_profile_ref': ref, 'workspace_ref': self.folder_ref,
                                    'transport': 'stream-json', 'permission_mode': 'default', 'name': 'after-older-restore'})
            if status not in (200, 201) or not isinstance(run, dict):
                raise RuntimeError('a session with the account added again: HTTP ' + str(status) + ': ' + refusal(run))
            self.turn(run['run_ref'], 'answer with the account added again')
            self.call('POST', '/v1/m/sessions/runs/' + run['run_ref'] + '/stop', {})
            older['new_session'] = 'answered a turn'
            self.profile_ref = ref
        self.probe('the stored secrets on the server restored from published', self.open_secrets, 'older-restored')
        self.stop()
        self.audit_verify(self.args.candidate, 'older-restored')

    @without_source
    def restore(self, opened, reads):
        """The backup restored on a second, clean server. Without the server's key (the backup
        passphrase) it cannot be read and nothing is written; with it, every row, person, secret, folder and the
        signed record are there."""
        if self.bundle is None:
            raise RuntimeError('there is no backup to restore')
        argv = self.clean_server('second', self.bundle)
        wrong = self.keys / 'wrong-passphrase'
        wrong.write_text(os.urandom(24).hex())
        wrong.chmod(0o600)
        refusals = {}
        clean = self.target_state()
        for name, extra in (('no passphrase', []), ('a wrong passphrase', ['--passphrase-file', str(wrong)])):
            rc, out = self.cli(self.args.candidate, argv + extra)
            refusals[name] = {'exit': rc, 'sentence': last_line(out), 'wrote': self.target_state() != clean}
            if rc == 0 or refusals[name]['wrote'] or not re.search(r'passphrase|key|kek', out, re.I):
                self.result['failures'].append('restore with ' + name + ' must refuse, name the key and write '
                                               'nothing: ' + json.dumps(refusals[name]))
        self.result['dr']['refusals'] = refusals
        started = time.monotonic()
        rc, out = self.cli(self.args.candidate, argv + ['--passphrase-file', str(self.keys / 'dr-passphrase')])
        self.result['dr'].update(restore_exit=rc, restore_seconds=round(time.monotonic() - started, 1),
                                 restore_says=[line[:300] for line in out.splitlines() if line.strip()][-12:])
        if rc:
            raise RuntimeError('dr restore exit ' + str(rc) + ': ' + last_line(out))
        self.result['failures'] += ['restored ' + failure for failure in row_diff(opened, self.rows())]
        self.start(self.args.candidate, 'restored')
        self.login()
        for path, (old_status, old) in reads.items():
            status, new = self.read(path)
            if status != old_status:
                self.result['failures'].append(f'restored {path}: HTTP status changed from {old_status} to {status}')
            self.result['failures'] += check.json_diff(old, new, 'restored ' + path)
        self.probe('the viewer signs in on the restored server', self.sign_in, 'restored')
        self.probe('the session on the restored server', self.session, 'restored')
        self.step_up('restored')
        self.open_secrets('restored')
        self.stop()
        self.audit_verify(self.args.candidate, 'restored')

    def seed_workspace(self):
        """A workspace that holds settings of its own. Departments are a Business capability since 1.0.4: a Community
        server refuses to create one with 403 edition_required, so there the settings go on the default workspace, which
        every edition has and lets its owner change."""
        settings = {'custom_value': 'keep-this-setting', 'credential_ref': 'store:upgrade-test'}
        status, body = self.call('POST', '/v1/workspaces', {'name': 'Upgrade workspace', 'slug': 'upgrade',
                                 'settings': settings})
        if status == 201:
            return body
        if not is_edition_required(status, body):
            raise RuntimeError('POST /v1/workspaces: HTTP ' + str(status))
        listed = self.call('GET', '/v1/workspaces', expected=200)[1]
        default = [entry for entry in listed.get('items') or [] if entry.get('slug') == 'default']
        if len(default) != 1:
            raise RuntimeError('GET /v1/workspaces: ' + str(len(default)) + ' default workspaces')
        kept = {**(default[0].get('settings') or {}), **settings}
        return self.call('PATCH', '/v1/workspaces/' + default[0]['id'], {'settings': kept}, 200)[1]

    def seed_estate(self, binary, label):
        """Seed one complete estate on binary (users, workspace, account home, profile the administrator owns,
        template, policy, provider key, work item, stored secrets and a session that answered a turn)."""
        self.start(binary, label, seed=True)
        who = self.login()
        self.step_up(label)
        self.call('POST', '/v1/users', {'email': 'upgrade-viewer@example.invalid', 'password': self.password,
                  'display_name': 'Upgrade viewer', 'tenant': self.tenant, 'role': 'viewer'}, 201)
        self.probe('the viewer signs in on the ' + label + ' server', self.sign_in, label)
        workspace = self.seed_workspace()
        # An adopted account home outside the data directory travels in a registered
        # backup folder, at the same absolute path on the replacement machine.
        account = self.folders / 'upgrade/account'
        for path in ('config', 'user'):
            (account / path).mkdir(parents=True)
        state = account / 'config/upgrade-account'
        state.write_text('upgrade-account-ready')
        state.chmod(0o600)
        self.profile_homes = {'config_home': str(account / 'config'), 'user_home': str(account / 'user')}
        profile = self.call('POST', '/v1/m/sessions/provider-profiles', {'driver': 'claude', **self.profile_homes,
                            'display_name': 'Upgrade profile', 'auth_source': 'provider_account_home'}, 201)[1]
        self.profile_ref = (profile or {}).get('ref') or (profile or {}).get('profile_ref') or (profile or {}).get('id')
        self.own_seat(self.profile_ref, who, binary, label)
        status, body = self.call('POST', '/v1/m/sessions/templates', {'name': 'Upgrade template', 'description': 'Keep this template',
                  'body': {'settings': {'effort': 'high', 'custom_instructions': 'Keep this value'},
                           'policies': {'allowed_tools': [], 'record_io': False}}})
        if status != 201 and not is_edition_required(status, body):
            raise RuntimeError('POST /v1/m/sessions/templates: HTTP ' + str(status))
        self.call('POST', '/v1/m/governance/policies', {'name': 'Upgrade policy', 'kind': 'abac',
                  'enabled': False, 'spec': {'rules': [{'deny': True, 'permission': 'sessions:run:write'}]}}, 201)
        self.call('POST', '/v1/m/sessions/providers', {'kind': 'anthropic', 'display_name': 'Upgrade fixture key',
                  'base_url': 'https://127.0.0.1:1', 'api_key': self.provider_key}, 201)
        status, body = self.call('POST', '/v1/m/sessions/work-items?mode=apply', {'command': 'item.create',
                  'workspace_id': workspace['id'], 'work_kind': 'task', 'title': 'Keep this work',
                  'brief_md': 'Upgrade data', 'priority': 'p1', 'owner_kind': 'user', 'owner_ref': who['user_id'],
                  'provenance_kind': 'human', 'provenance_ref': 'fixture:upgrade', 'context_refs': [],
                  'acceptance': [{'criterion_key': 'retain', 'ordinal': 0, 'statement': 'Retain data', 'required': True}]})
        if status != 200 and not is_edition_required(status, body):
            raise RuntimeError('POST /v1/m/sessions/work-items?mode=apply: HTTP ' + str(status))
        self.probe('stored secrets on the ' + label + ' server', self.store_secrets, who, workspace, label)
        self.probe('a session that answered a turn on the ' + label + ' server', self.session, label)
        if self.args.database == 'sqlite':
            # The binary writes at boot too (unnamed provider profiles); boot it again, as the
            # PostgreSQL app-owner restart does, so the snapshot is its settled state.
            self.stop()
            self.start(binary, label + '-restart')
        if self.args.database == 'postgres':
            self.stop()
            self.install_inventory(binary)
            self.start(binary, label + '-app-owner')
        self.paths = ['/v1/users', '/v1/workspaces', '/v1/m/governance/rbac/permission-groups',
                 '/v1/m/sessions/provider-profiles', '/v1/m/sessions/templates', '/v1/m/governance/policies',
                 '/v1/m/sessions/work-items', '/v1/m/sessions/providers', '/v1/console/secrets',
                 '/v1/m/recording/sessions', '/v1/m/redteam/targets', '/v1/m/redteam/runs', '/v1/m/redteam/catalog',
                 '/v1/members', '/v1/agent-groups', '/v1/m/sessions/workspaces']

    def run_first_release(self):
        """First stable release (no predecessor): seed the candidate, take its backup, verify wrong/missing
        passphrase refusal, and restore onto a clean second server."""
        if self.args.database == 'postgres':
            self.provision(self.args.candidate)
        self.echo = KeyEcho(self.opened_key)
        self.seed_estate(self.args.candidate, 'candidate')
        self.backup_reads = {path: self.read(path) for path in self.paths}
        self.stop()
        self.probe('audit verify on the candidate', self.audit_verify, self.args.candidate, 'candidate')
        opened = self.rows()
        self.result['core_schema'] = {'candidate': self.core_version()}
        self.probe('backup of the candidate server', self.backup, self.args.candidate)
        self.probe('restore on a clean second server', self.restore, opened, self.backup_reads)
        self.stop()
        self.result['preserved_rows'] = sum(entry['count'] for rows in opened.values() for entry in rows.values())
        self.result['complete'] = True

    def run(self):
        try:
            if self.first_release:
                self.run_first_release()
            else:
                if self.args.database == 'postgres':
                    self.provision()
                self.echo = KeyEcho(self.opened_key)
                self.seed_estate(self.args.published, 'published')
                before_reads = {path: self.read(path) for path in self.paths}
                argv = ['users', 'ls', '--server', self.origin, '--tenant', self.tenant, '--limit', '0', '-o', 'json']
                old_cli = self.command(self.args.published, argv)
                self.stop()
                self.probe('audit verify on published', self.audit_verify, self.args.published, 'published')
                before = self.rows()
                self.probe('a backup taken by published', self.backup, self.args.published)
                published_version = self.core_version()
                self.start(self.args.candidate, 'candidate')
                self.login()
                candidate_reads = {}
                for path, (old_status, old) in before_reads.items():
                    status, new = self.read(path)
                    candidate_reads[path] = (status, new)
                    old_error = old.get('error') if isinstance(old, dict) else None
                    old_module_disabled = (
                        old_status == 404 and isinstance(old_error, dict)
                        and old_error.get('code') == 'module_not_enabled'
                    )
                    if (
                        (path in REDTEAM_EDITION_ROUTES | RECORDING_EDITION_ROUTES and old_status in (200, 501) and status == 501)
                        or (path in RECORDING_EDITION_ROUTES and old_status in (200, 403, 501) and is_edition_required(status, new))
                        # The one decided move for a module the binary does not carry: 404 module_not_enabled -> 403 edition_required.
                        or (path in REDTEAM_EDITION_ROUTES | RECORDING_EDITION_ROUTES
                            and old_module_disabled and is_edition_required(status, new))
                    ):
                        continue
                    if status != old_status:
                        self.result['failures'].append(f'{path}: HTTP status changed from {old_status} to {status}')
                    self.result['failures'] += check.json_diff(old, new, path)
                self.result['failures'] += check.json_diff(old_cli, self.command(self.args.candidate, argv), 'users ls')
                self.stop()
                after = self.rows()
                self.result['failures'] += row_diff(before, after)
                candidate_version = self.core_version()
                self.result['core_schema'] = {'published': published_version, 'candidate': candidate_version}
                self.probe('stored secrets after the upgrade', self.open_upgraded)
                self.stop()
                self.probe('audit verify after the upgrade', self.audit_verify, self.args.candidate, 'candidate')
                opened = self.rows()
                self.probe('backup of the upgraded server', self.backup, self.args.candidate)
                # An older binary may start on state its own schema describes, or refuse ahead-of-version state cleanly;
                # a store the candidate moved to a newer core schema must be refused (the forward-version marker).
                try:
                    self.start(self.args.published, 'rollback')
                    self.login()
                    self.command(self.args.published, argv)
                    self.result['rollback'] = 'published binary starts and reads'
                    if candidate_version > published_version:
                        self.result['failures'].append(
                            f'rollback: the published binary served a store at core schema v{candidate_version}, newer '
                            f'than its own v{published_version}, instead of refusing it')
                except RuntimeError:
                    self.stop()
                    log = (self.out / 'rollback.log').read_text()
                    if re.search(r'(schema version.*(newer|ahead)|newer.*schema|migration.*(ahead|newer))', log, re.I):
                        self.result['rollback'] = 'clean schema-ahead refusal'
                    else:
                        # Recorded, and the restore below still runs: one red must not hide the next measurement.
                        self.result['failures'].append('published rollback failed without a measured schema-ahead refusal')
                finally:
                    self.stop()
                self.result['failures'] += row_diff(opened, self.rows())
                self.probe('restore on a clean second server', self.restore, opened, self.backup_reads or candidate_reads)
                self.stop()
                self.probe('a published backup restored on this release', self.restore_published, before)
                self.stop()
                self.result['preserved_rows'] = sum(entry['count'] for rows in before.values() for entry in rows.values())
                self.result['complete'] = True
        except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as error:
            self.result['failures'].append(self.scrub(str(error)))
        finally:
            try:
                self.stop()
                if self.echo is not None:
                    self.echo.close()
            finally:
                self.keep_host_records()
                # Retain only diagnostics, never the temporary servers' credentials,
                # their custody keys, or the backup's passphrase and key material.
                for name in ('keys', 'fixture', 'fixture-offline', 'second-server', 'third-server',
                             'folders', 'fixture-folders', 'second-server-folders', 'third-server-folders', 'agent-cli'):
                    path = self.out / name
                    if path.exists():
                        shutil.rmtree(path)
                (self.out / 'result.json').write_text(self.scrub(json.dumps(self.result, indent=2)) + '\n')
        print(json.dumps({'database': self.args.database, 'complete': self.result['complete'],
                          'failures': self.result['failures'], 'not_measured': self.result['not_measured'],
                          'could_not_look': self.result['could_not_look'],
                          'preserved_rows': self.result.get('preserved_rows')}))
        return 0 if self.passed() else 1


def interrupted(signum, frame):
    raise SystemExit(128 + signum)


if __name__ == '__main__':
    signal.signal(signal.SIGTERM, interrupted)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--published', type=Path)
    parser.add_argument('--candidate', type=Path, required=True)
    parser.add_argument('--first-release', action='store_true',
                        help='seed, back up and restore the candidate alone (for the first stable release)')
    parser.add_argument('--database', choices=('sqlite', 'postgres'), required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    if not args.first_release and args.published is None:
        parser.error('--published is required unless --first-release is set')
    args.candidate = args.candidate.resolve()
    if args.published is not None:
        args.published = args.published.resolve()

    raise SystemExit(Upgrade(args).run())
