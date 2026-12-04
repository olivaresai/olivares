#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""The document half of compat.sh: what it fetches, what it refuses, and that it never passes blind."""
import contextlib
import copy
import hashlib
import io
import json
from pathlib import Path
import tempfile
import unittest
import urllib.error

import capture
import openapi_light

COMMIT = 'a' * 40
TAG = '0.9'
DOCUMENT = {'openapi': '3.1.0', 'paths': {'/v1/items': {'get': {'responses': {'200': {'content': {
    'application/json': {'schema': {'type': 'object', 'properties': {
        'id': {'type': 'string'}, 'name': {'type': 'string'}}}}}}}}}}}


def release(commit=COMMIT.encode(), digest=None, assets=('release-commit.txt', 'checksums.txt')):
    digest = digest or hashlib.sha256(commit).hexdigest()
    pages = {'https://assets/release-commit.txt': commit,
             'https://assets/checksums.txt': (digest + '  release-commit.txt\n' + 'f' * 64 + '  archive.tgz\n').encode()}
    return ({'tag_name': TAG, 'assets': [{'name': name, 'browser_download_url': 'https://assets/' + name}
                                          for name in assets]}, pages)


def published_pages(document):
    pages = {}
    for name in openapi_light.DOCUMENTS:
        pages[openapi_light.RAW + COMMIT + '/' + name] = json.dumps(document).encode()
    for name in capture.JSON_OPERATION_FILES:
        pages[openapi_light.RAW + COMMIT + '/' + name] = b'not a client\n'
    return pages


class Tree:
    def __init__(self, document, classifications=()):
        self.directory = tempfile.TemporaryDirectory()
        self.root = Path(self.directory.name)
        (self.root / 'RELEASE-VERSION').write_text('# Published tags remain unchanged.\n1.0\n')
        for name in openapi_light.DOCUMENTS:
            (self.root / name).parent.mkdir(parents=True, exist_ok=True)
            (self.root / name).write_text(json.dumps(document))
        (self.root / 'scripts/userspace').mkdir(parents=True)
        (self.root / 'scripts/userspace/classifications.json').write_text(json.dumps(list(classifications)))

    def close(self):
        self.directory.cleanup()


class OpenapiLight(unittest.TestCase):
    def look(self, candidate, published=None, rel=None, pages=None, classifications=(), baseline=None):
        tree = Tree(candidate, classifications)
        self.addCleanup(tree.close)
        rel, release_pages = rel or release()
        pages = dict(release_pages) if pages is None else pages
        if published is not None:
            pages.update(published_pages(published))

        def get(url):
            if url not in pages:
                raise openapi_light.CouldNotLook('could not fetch ' + url)
            return pages[url]
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            try:
                code = openapi_light.run(tree.root, get, baseline or (lambda version: rel))
            except openapi_light.CouldNotLook:
                code = 2
        return code, out.getvalue()

    def test_an_unchanged_contract_passes(self):
        code, out = self.look(DOCUMENT, DOCUMENT)
        self.assertEqual(code, 0, out)
        self.assertIn('published commit ' + COMMIT, out)

    def test_a_removed_response_field_is_refused_and_classification_admits_it(self):
        candidate = copy.deepcopy(DOCUMENT)
        schema = candidate['paths']['/v1/items']['get']['responses']['200']['content']['application/json']['schema']
        del schema['properties']['name']
        code, out = self.look(candidate, DOCUMENT)
        self.assertEqual(code, 1, out)
        self.assertIn('openapi: GET /v1/items response 200.name: field removed', out)
        rows = [{'finding': key + ': GET /v1/items response 200.name: field removed',
                 'path': [key, 'paths', '/v1/items', 'get', 'responses', '200'],
                 'published': copy.deepcopy(DOCUMENT['paths']['/v1/items']['get']['responses']['200']),
                 'candidate': copy.deepcopy(candidate['paths']['/v1/items']['get']['responses']['200']),
                 'reason': 'Never read.', 'evidence': 'No caller.'} for key in ('openapi', 'openapi_beta')]
        code, out = self.look(candidate, DOCUMENT, classifications=rows)
        self.assertEqual(code, 0, out)

    def test_could_not_look_is_never_a_pass(self):
        good_release, good_pages = release()
        cases = {
            'a document fails to fetch': dict(published=None, pages=dict(good_pages)),
            'no release-commit asset': dict(published=DOCUMENT, rel=release(assets=('checksums.txt',))),
            'no checksums asset': dict(published=DOCUMENT, rel=release(assets=('release-commit.txt',))),
            'digest differs': dict(published=DOCUMENT, rel=release(digest='0' * 64)),
            'not a commit': dict(published=DOCUMENT, rel=release(commit=b'main\n')),
        }
        for name, arguments in cases.items():
            with self.subTest(name):
                code, out = self.look(DOCUMENT, **arguments)
                self.assertEqual(code, 2, out)

    def test_a_baseline_that_cannot_be_resolved_is_could_not_look(self):
        for error in (urllib.error.URLError('offline'), ValueError('no eligible published baseline'), OSError('x')):
            with self.subTest(error=type(error).__name__):
                def baseline(version, error=error):
                    raise error
                code, out = self.look(DOCUMENT, DOCUMENT, baseline=baseline)
                self.assertEqual(code, 2, out)

    def test_an_unreadable_candidate_is_could_not_look(self):
        tree = Tree(DOCUMENT)
        self.addCleanup(tree.close)
        (tree.root / openapi_light.DOCUMENTS[0]).write_text('{')
        rel, pages = release()
        pages.update(published_pages(DOCUMENT))
        with self.assertRaises(openapi_light.CouldNotLook), contextlib.redirect_stdout(io.StringIO()):
            openapi_light.run(tree.root, pages.__getitem__, lambda version: rel)

    def test_the_first_release_has_no_baseline_to_protect(self):
        code, out = self.look(DOCUMENT, DOCUMENT, baseline=lambda version: None)
        self.assertEqual(code, 0, out)

    def test_the_client_files_are_the_ones_the_capture_reads(self):
        self.assertEqual(len(capture.JSON_OPERATION_FILES), 8)
        self.assertTrue(all(name.startswith('clients/') for name in capture.JSON_OPERATION_FILES))


if __name__ == '__main__':
    unittest.main()
