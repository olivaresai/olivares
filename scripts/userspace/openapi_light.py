#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""The document half of compat.sh: do this tree's OpenAPI documents keep the published release's contract?

compat.sh captures both binaries and needs Go, a browser and PostgreSQL, so it runs only in main's battery.
This reads text: the candidate's web/openapi/openapi.json and openapi.beta.json (held equal to
`olivares openapi` by openapi:check) and scripts/userspace/classifications.json from the tree, and the
same two documents plus the eight generated client files that name the generic JSON operations from the
published release, fetched BY ITS RELEASE COMMIT. The commit is read from the release's release-commit.txt,
whose digest must be the one the release's checksums.txt lists. Then check-userspace.py --openapi-only
compares them with the same api_diff and classifications as the battery.

Exit 0: no unclassified finding; 1: a finding; 2: could not look (no baseline, a fetch failed, a digest
or a document is wrong). "Could not look" is never a pass.

Not checked here: the cosign signature of checksums.txt, which compat.sh verifies before it trusts the
same release-commit.txt. The signed battery stays the authority; this step is its cheap early warning.

  python3 scripts/userspace/openapi_light.py [--root DIR]   # DIR: the tree to check (default: the current directory)
"""
import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import urllib.error
import urllib.request

import capture
import resolve_baseline

RAW = 'https://raw.githubusercontent.com/olivaresai/olivares/'
DOCUMENTS = ('web/openapi/openapi.json', 'web/openapi/openapi.beta.json')
SCHEMA = 'olivares.userspace.openapi/1'
CHECK = Path(__file__).with_name('check-userspace.py')


class CouldNotLook(Exception):
    pass


def fetch(url):
    last = None
    for _ in range(3):
        try:
            with urllib.request.urlopen(url, timeout=90) as response:
                return response.read()
        except (OSError, urllib.error.URLError) as error:
            last = error
    raise CouldNotLook('could not fetch ' + url + ': ' + str(last))


def release_commit(release, get):
    """The published release's commit, bound to its checksums.txt by digest."""
    assets = {asset.get('name'): asset.get('browser_download_url') for asset in release.get('assets', [])}
    for name in ('release-commit.txt', 'checksums.txt'):
        if not assets.get(name):
            raise CouldNotLook('release ' + str(release.get('tag_name')) + ' has no asset ' + name)
    commit, checksums = get(assets['release-commit.txt']), get(assets['checksums.txt'])
    listed = [line.split() for line in checksums.decode().splitlines() if line.split()[1:2] == ['release-commit.txt']]
    if len(listed) != 1:
        raise CouldNotLook('release-commit.txt is listed ' + str(len(listed)) + ' times in checksums.txt')
    if hashlib.sha256(commit).hexdigest() != listed[0][0].lower():
        raise CouldNotLook('release-commit.txt does not match its entry in checksums.txt')
    sha = commit.decode().strip()
    if not re.fullmatch(r'[0-9a-f]{40}', sha):
        raise CouldNotLook('release-commit.txt does not hold a commit sha')
    return sha


def published_snapshot(release, get):
    sha = release_commit(release, get)
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        for name in DOCUMENTS + capture.JSON_OPERATION_FILES:
            target = root / name
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(get(RAW + sha + '/' + name))
        try:
            snapshot = {'schema': SCHEMA, 'published_commit': sha,
                        'openapi': json.loads((root / DOCUMENTS[0]).read_text()),
                        'openapi_beta': json.loads((root / DOCUMENTS[1]).read_text()),
                        'open_json_operations': capture.generic_json_operations(root)}
        except ValueError as error:
            raise CouldNotLook('a published document is not JSON: ' + str(error))
    return snapshot


def candidate_snapshot(root):
    try:
        return {'schema': SCHEMA,
                'openapi': json.loads((root / DOCUMENTS[0]).read_text()),
                'openapi_beta': json.loads((root / DOCUMENTS[1]).read_text()),
                'classifications': json.loads((root / 'scripts/userspace/classifications.json').read_text())}
    except (OSError, ValueError) as error:
        raise CouldNotLook('cannot read the candidate documents: ' + str(error))


def run(root, get=fetch, baseline=resolve_baseline.resolve):
    version = next((line.split()[0] for line in (root / 'RELEASE-VERSION').read_text().splitlines()
                    if line.strip() and not line.startswith('#')), None)
    if not version:
        raise CouldNotLook('RELEASE-VERSION names no version')
    try:
        release = baseline(version)
    except (OSError, ValueError, urllib.error.URLError) as error:
        raise CouldNotLook('baseline unavailable: ' + str(error))
    if release is None:
        print('openapi_light: first release; no published baseline to protect')
        return 0
    print('openapi_light: candidate ' + version + '; published baseline ' + release['tag_name'])
    published, candidate = published_snapshot(release, get), candidate_snapshot(root)
    print('openapi_light: published commit ' + published['published_commit'])
    with tempfile.TemporaryDirectory() as directory:
        old, new = Path(directory) / 'published.json', Path(directory) / 'candidate.json'
        old.write_text(json.dumps(published))
        new.write_text(json.dumps(candidate))
        result = subprocess.run([sys.executable, str(CHECK), '--openapi-only', str(old), str(new)],
                                stdout=subprocess.PIPE, text=True)
        sys.stdout.write(result.stdout)
        return result.returncode


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--root', type=Path, default=Path('.'))
    args = parser.parse_args()
    try:
        return run(args.root.resolve())
    except CouldNotLook as error:
        print('openapi_light: COULD NOT LOOK: ' + str(error), file=sys.stderr)
        return 2
    except Exception as error:  # a traceback must never read as exit 1, a finding
        print('openapi_light: COULD NOT LOOK: ' + type(error).__name__ + ': ' + str(error), file=sys.stderr)
        return 2


if __name__ == '__main__':
    sys.exit(main())
