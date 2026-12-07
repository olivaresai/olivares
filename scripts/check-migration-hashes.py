# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Compare migration content and rendered-SQL hashes against Git, never a rewritable working-tree checksum list."""
import hashlib
import io
import json
import os
from pathlib import Path
import re
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]

# A migration no database ever applied may leave the tree once, by exact path and baseline content.
# commercial/license-worker/migrations/0063_instance_lease.sql was this repository's draft of the
# Business instance lease. The production and sandbox D1 ledgers (d1_migrations, read 2026-10-12)
# never applied it; production applied its own 0063 and its instance leases are 0074.
NEVER_APPLIED = {
    'commercial/license-worker/migrations/0063_instance_lease.sql':
        '1d654343b1f36fff13791daa7ade458f927e119dd50cfbf61fff7a843ae02522',
}

# Rendered SQL, callback contracts and SQL files do not move under Go source refactors, so no
# AST-reachability pair tables are maintained here.
REVIEWED_BINDINGS: dict[str, tuple[tuple[str, str], ...]] = {}
REVIEWED_MIGRATIONS: dict[str, tuple[tuple[str, str], ...]] = {}
REVIEWED_BASE: dict[str, tuple[str, str]] = {}


# Descriptor and descriptor-registration keys whose digest moved while no migration statement changed, as exact
# reviewed pairs (several per key, unlike REVIEWED_BASE's one transition per key).
REVIEWED_DESCRIPTORS = {}


def git(*args):
    return subprocess.check_output(['git', *args], cwd=ROOT, stderr=subprocess.PIPE)


def relevant(name):
    parts = Path(name).parts
    return ('testdata' not in parts and 'vendor' not in parts and
            ((name.endswith('.sql') and 'migrations' in parts) or
             (name.endswith('.go') and not name.endswith('_test.go'))))


def sql_hashes(files):
    hashes = {}
    versions = {}
    for name, body in files.items():
        if not name.endswith('.sql'):
            continue
        path = Path(name)
        match = re.match(r'(\d+)_', path.name)
        if not match:
            raise ValueError('migration has no version: ' + name)
        key = (str(path.parent), int(match[1]), 'down' if name.endswith('.down.sql') else 'up')
        if key in versions:
            raise ValueError(f'duplicate migration version: {versions[key]} and {name}')
        versions[key] = name
        hashes[name] = hashlib.sha256(body).hexdigest()
    return hashes


def baseline_files(sha):
    # Read Git blobs directly: git archive honors export-ignore/export-subst,
    # which must never remove or rewrite the comparison's source of truth.
    entries = {}
    for entry in git('ls-tree', '-rz', '--full-tree', sha).split(b'\0'):
        if not entry:
            continue
        header, name = entry.split(b'\t', 1)
        name = name.decode()
        if not relevant(name):
            continue
        mode, kind, oid = header.split()
        if kind != b'blob' or mode == b'120000':
            raise ValueError('baseline migration source is not a regular file: ' + name)
        entries[name] = oid
    if not entries:
        return {}
    ids = sorted(set(entries.values()))
    result = subprocess.run(['git', 'cat-file', '--batch'], cwd=ROOT,
                            input=b'\n'.join(ids) + b'\n', capture_output=True, check=True)
    stream = io.BytesIO(result.stdout)
    blobs = {}
    for oid in ids:
        got, kind, size = stream.readline().split()
        if got != oid or kind != b'blob':
            raise ValueError('could not read baseline blob')
        blobs[oid] = stream.read(int(size))
        if len(blobs[oid]) != int(size) or stream.read(1) != b'\n':
            raise ValueError('truncated baseline blob')
    return {name: blobs[oid] for name, oid in entries.items()}


def has_rendered_plan_tool():
    return (ROOT / 'cmd/olivares/go.mod').is_file() and (ROOT / 'cmd/olivares/tools/migplan/main.go').is_file()


def read_git_json_blob(sha, rel_path, *, required):
    exists = subprocess.run(['git', 'cat-file', '-e', f'{sha}:{rel_path}'],
                            cwd=ROOT, capture_output=True)
    if exists.returncode != 0:
        if required:
            raise ValueError(f'baseline {sha[:12]} is missing required migration snapshot {rel_path}')
        return {}
    raw = git('show', f'{sha}:{rel_path}')
    data = json.loads(raw.decode())
    if not isinstance(data, dict) or (required and not data):
        raise ValueError(f'baseline {sha[:12]} snapshot {rel_path} is empty or invalid')
    return data


# The last public release commit published before rendered-SQL snapshots and Community edition
# withholding existed. Only an exported Community tree comparing against this exact baseline
# skips the absent rendered snapshots and the withheld modules' SQL files; every other baseline
# fails closed when either snapshot is absent.
PRE_SNAPSHOT_PUBLIC_BASE = '518cb3ac717c6a6c8d52bcaa47c7845bb0abba85'


def is_exported_community():
    return not (ROOT / '.github/ci/edition-paths.tsv').is_file()


def rendered_plan_hashes(sha):
    env = {k: v for k, v in os.environ.items() if not k.startswith('GIT_')}
    result = subprocess.run(
        ['go', 'run', './tools/migplan'],
        cwd=ROOT / 'cmd/olivares',
        text=True,
        capture_output=True,
        check=True,
        env=env,
    )
    live = json.loads(result.stdout)
    mig_namespaces = set(live.get('mig_namespaces') or ())
    exported_community = is_exported_community()
    pre_snapshot_base = exported_community and sha == PRE_SNAPSHOT_PUBLIC_BASE

    old_plans = {}
    new_plans = {}
    uncompared = 0
    for eng in ('sqlite', 'postgres'):
        eng_live = live.get(eng) or {}
        live_core = eng_live.get('core') or {}
        live_mods = eng_live.get('modules') or {}
        if not live_core:
            raise ValueError(f'migplan emitted no {eng} core migrations')
        for key, digest in live_core.items():
            new_plans[f'{key} ({eng})'] = digest
        for key, digest in live_mods.items():
            new_plans[f'{key} ({eng})'] = digest

        base_core = read_git_json_blob(
            sha,
            f'core/internal/store/sqlstore/testdata/migration-statements.{eng}.json',
            required=not pre_snapshot_base,
        )
        for key, digest in base_core.items():
            old_plans[f'{key} ({eng})'] = digest

        base_mods = read_git_json_blob(
            sha,
            f'cmd/olivares/testdata/module-migration-plans.{eng}.json',
            required=False,
        )
        for key, digest in base_mods.items():
            if exported_community and key.startswith('module/'):
                parts = key.split('/')
                if len(parts) >= 3 and parts[1] not in mig_namespaces:
                    continue
                # A file migration (module/<namespace>/<version>): the stored fingerprint is the unexported
                # tree's rendering, and the export rewrites comment text in SQL files, so an exported tree
                # renders the same statements under another fingerprint. Its immutability here is the file
                # itself, compared with the baseline commit blob by blob in main(). Schema-trigger transitions
                # and runners are rendered from Go and stay compared.
                if len(parts) == 3 and parts[2].isdigit():
                    uncompared += 1
                    continue
            old_plans[f'{key} ({eng})'] = digest

    return old_plans, new_plans, uncompared


def main():
    baseline = os.environ.get('OLIVARES_MIGRATION_BASE')
    if not baseline:
        # Local branches compare with their mainline ancestor. Minimal fixture
        # repositories have no remote and compare working files with HEAD.
        refs = git('for-each-ref', '--format=%(refname)', 'refs/remotes/origin/main')
        baseline = 'HEAD'
        if refs.strip():
            # merge-base exits 1, printing nothing, when the histories share no commit: a tree with
            # its own history (the merge gate's Community export) whose origin/main is the published
            # tag. That ref is then the baseline itself. A shallow clone also finds no merge base
            # for a different reason, so it refuses instead.
            found = subprocess.run(['git', 'merge-base', 'HEAD', 'origin/main'], cwd=ROOT,
                                   capture_output=True, text=True)
            if found.returncode not in (0, 1):
                raise ValueError(found.stderr.strip() or 'git merge-base failed')
            baseline = found.stdout.strip()
            if not baseline:
                if git('rev-parse', '--is-shallow-repository').strip() == b'true':
                    raise ValueError('shallow clone: no merge base with origin/main; fetch the full history')
                baseline = 'origin/main'
            elif baseline == git('rev-parse', 'HEAD').decode().strip():
                baseline = 'HEAD^'
    sha = git('rev-parse', '--verify', baseline + '^{commit}').decode().strip()
    # A release that starts a fresh-install line (0.1: no upgrade from 26.10.x) declares the epoch in
    # core/migrate/EPOCH.txt. A baseline without that file predates it, so history restarts once; every
    # baseline that carries the file is compared in full again.
    epoch = ROOT / 'core/migrate/EPOCH.txt'
    if epoch.is_file() and subprocess.run(['git', 'cat-file', '-e', f'{sha}:core/migrate/EPOCH.txt'],
                                          cwd=ROOT, capture_output=True).returncode != 0:
        print(f'✓ migration epoch {epoch.read_text().strip()}: baseline {sha[:12]} predates it; history restarts here')
        return 0
    before = baseline_files(sha)
    paths = git('ls-files', '-z', '--cached', '--others', '--exclude-standard').decode().split('\0')
    after = {}
    for name in sorted(set(paths)):
        if name and relevant(name):
            target = ROOT / name
            if not target.exists():
                continue  # A tracked deletion must be compared against the baseline.
            if target.is_symlink():
                raise ValueError('migration source is a symlink: ' + name)
            after[name] = target.read_bytes()
    old, new = sql_hashes(before), sql_hashes(after)
    if is_exported_community() and sha == PRE_SNAPSHOT_PUBLIC_BASE:
        old = {
            path: digest
            for path, digest in old.items()
            if not (
                path.startswith('modules/')
                and len(Path(path).parts) >= 2
                and not (ROOT / 'modules' / Path(path).parts[1]).is_dir()
            )
        }
    uncompared = 0
    if has_rendered_plan_tool():
        old_rendered, new_rendered, uncompared = rendered_plan_hashes(sha)
        old.update(old_rendered)
        new.update(new_rendered)
    else:
        sources = [{name: body.decode() for name, body in files.items() if name.endswith('.go')}
                   for files in (before, after)]
        result = subprocess.run(['go', 'run', str(ROOT / 'scripts/migrationhash/main.go')],
                                input=json.dumps(sources), text=True, capture_output=True, check=True,
                                env={**os.environ, 'GOWORK': 'off', 'GO111MODULE': 'off', 'GOTOOLCHAIN': 'local'})
        old_go, new_go = json.loads(result.stdout)
        old.update(old_go)
        new.update(new_go)
    if not old:
        raise ValueError('baseline contains no migrations')
    if any(not key.startswith('core/binding/') or key.endswith('.sql') for key in REVIEWED_BINDINGS):
        raise ValueError('REVIEWED_BINDINGS may hold binding keys only')
    if any(re.fullmatch(r'(?:core/\d+(?::\w+)?(?: \(\w+\))?|runner/.+|modules?/.+)', key) is None
           for key in REVIEWED_MIGRATIONS):
        raise ValueError('REVIEWED_MIGRATIONS may hold numeric core, runner or module migration keys only')
    if any(re.fullmatch(r'core/(?:descriptor/[^/]+|descriptor-registration/\d+)', key) is None for key in REVIEWED_DESCRIPTORS):
        raise ValueError('REVIEWED_DESCRIPTORS may hold descriptor and descriptor-registration keys only')
    base_key = re.compile(r'core/(?:binding/.+|\d+|descriptor-registration/\d+|descriptor/[^/]+|plan/[^/]+)$')
    if any(base_key.fullmatch(key) is None or key.endswith('.sql') for key in REVIEWED_BASE):
        raise ValueError('REVIEWED_BASE may hold reviewed core keys only')
    changed = [key for key, digest in old.items() if new.get(key) != digest
               and not (key not in new and NEVER_APPLIED.get(key) == digest)
               and (digest, new.get(key)) not in REVIEWED_BINDINGS.get(key, ())
               and (digest, new.get(key)) not in REVIEWED_MIGRATIONS.get(key, ())
               and (digest, new.get(key)) not in REVIEWED_DESCRIPTORS.get(key, ())
               and REVIEWED_BASE.get(key) != (digest, new.get(key))]
    for key in sorted(changed):
        print('migration immutable: ' + key + ' changed or disappeared; add a new version', file=sys.stderr)
    if changed:
        return 1
    print(f'✓ {len(old)} migration content hashes immutable against {sha[:12]}')
    if uncompared:
        print(f'  exported tree: {uncompared} stored file-migration fingerprints not compared '
              '(the export rewrites SQL comment text); their SQL files are compared blob by blob above')
    return 0


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        detail = error.stderr if isinstance(error, subprocess.CalledProcessError) else str(error)
        if isinstance(detail, bytes):
            detail = detail.decode(errors='replace')
        print('migration hashes: UNVERIFIED: ' + detail, file=sys.stderr)
        sys.exit(2)
