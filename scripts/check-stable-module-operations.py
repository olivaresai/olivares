# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Fail while a module operation that the core journeys use is not in the stable OpenAPI contract.

The module operations under the path prefixes below are STABLE: web/openapi/openapi.json
holds each of them and web/openapi/openapi.beta.json holds none. The prefix list is pinned here on
purpose, apart from the Go table that drives the generator (core/api/stable_module_operations.go): a
pin that is copied from the code it checks cannot disagree with it.

A prefix matches a path that equals it or continues it at a segment boundary, so
/v1/m/sessions/providers does not match /v1/m/sessions/provider-accounts.

The two snapshots are the Community documents (`olivares openapi` prints the Community projection), so
«in openapi.json» here means «stable and published in Community». An operation under a pinned prefix
that is placed above Community (the shared provider create, POST /v1/m/sessions/provider-accounts,
Engineer) is stable too and is in neither file. It is in the whole documents (web/openapi/whole), which
hold every operation the licensed build registers: where they are present, every pinned operation in them
is stable as well, none is beta only, and they hold every operation of the Community stable document. A
pinned prefix none of whose operations Community publishes (/v1/m/sessions/usage, Engineer) exists when
the whole documents hold it. The Community export does not carry the whole documents; there (the tree
with the generated .olivares-public-export marker) such a prefix exists when the placement table
(core/api/edition_routes.go, placedRoutes) places it, or a row above it, in an edition above Community.
Anywhere else a missing whole document is a broken tree, not an export. The Go test
TestPinnedOperationsAreStableInEveryEditionAndPublishedWhereCommunityOffersThem (cmd/olivares) holds
that every pinned operation the binary registers is stable and is in openapi.json exactly when
Community offers it.

Exit 0 when the contract holds, 1 when it does not (every offender is printed), 2 when the files cannot
be read. Reads only the committed snapshots and the placement table; needs no Go and no network. It
runs its own red and green cases first, on documents built in memory, and refuses to judge the tree
(exit 2) when one of them gives the wrong answer.
"""
import json
from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parents[1]
STABLE = ROOT / 'web' / 'openapi' / 'openapi.json'
BETA = ROOT / 'web' / 'openapi' / 'openapi.beta.json'

PREFIXES = (
    '/v1/m/sessions/runs',
    '/v1/m/sessions/workspaces',
    '/v1/m/sessions/provider-profiles',
    '/v1/m/sessions/provider-accounts',
    '/v1/m/sessions/providers',
    '/v1/m/sessions/provider-presets',
    '/v1/m/sessions/usage',
    '/v1/m/agenttools/installs',
    '/v1/m/agenttools/sign-in',
    '/v1/m/governance/approvals',
    '/v1/m/gitpublish',
)

METHODS = {'get', 'put', 'post', 'delete', 'options', 'head', 'patch', 'trace'}

# The whole documents: every operation the licensed build registers. Placed above Community, so the
# Community export withholds them; every other tree carries both.
WHOLE_STABLE = ROOT / 'web' / 'openapi' / 'whole' / 'openapi.json'
WHOLE_BETA = ROOT / 'web' / 'openapi' / 'whole' / 'openapi.beta.json'
# The placement table of the edition gate, which every tree carries.
PLACEMENT = ROOT / 'core' / 'api' / 'edition_routes.go'
PLACED_BLOCK = re.compile(r'^var placedRoutes = \[\]struct \{\n.*?^\}\n', re.M | re.S)
PLACED_ROW = re.compile(r'^\s*\{"(/[^"]*)",\s*"[A-Z ]+",\s*license\.Edition(\w+),', re.M)


def prefix_of(path):
    for prefix in PREFIXES:
        if path == prefix or path.startswith(prefix + '/'):
            return prefix
    return None


def operations(document):
    """Return {(METHOD, path): operation} for the paths under a pinned prefix."""
    found = {}
    for path, item in document.get('paths', {}).items():
        if prefix_of(path) is None:
            continue
        for method, operation in item.items():
            if method in METHODS:
                found[(method.upper(), path)] = operation
    return found


def load(path):
    try:
        return json.loads(path.read_text(encoding='utf-8'))
    except (OSError, ValueError) as err:
        print('check-stable-module-operations: CANNOT LOOK at %s: %s' % (path.relative_to(ROOT), err), file=sys.stderr)
        sys.exit(2)


def unpinned_stable_module_paths(document):
    """Return the module operations (/v1/m/...) in a stable document that sit under no pinned prefix."""
    found = []
    for path, item in document.get('paths', {}).items():
        if not path.startswith('/v1/m/') or prefix_of(path) is not None:
            continue
        for method in item:
            if method in METHODS:
                found.append((method.upper(), path))
    return sorted(found)


def placed_above_community(source):
    """Return the route prefixes the placement table places in an edition above Community."""
    block = PLACED_BLOCK.search(source)
    if block is None:
        return None
    return {path for path, edition in PLACED_ROW.findall(block.group()) if edition != 'Community'}


def covered(prefix, placed):
    """Whether a placed route prefix covers a pinned prefix (equal, or above it at a segment boundary)."""
    return any(prefix == row or prefix.startswith(row + '/') for row in placed)


def check(stable, beta, whole=None, placed=frozenset()):
    """Return (problems, count in stable, count in beta) for the parsed documents.

    whole is (whole stable, whole beta) where the tree carries the whole documents, None where it does
    not (the Community export); placed is the set placed_above_community returns.
    """
    in_stable = operations(stable)
    in_beta = operations(beta)
    problems = []
    for method, path in sorted(in_beta):
        problems.append('%s %s is beta only; it must be in web/openapi/openapi.json' % (method, path))
    for method, path in sorted(in_stable):
        stability = in_stable[(method, path)].get('x-stability')
        if stability != 'stable':
            problems.append('%s %s is in openapi.json with x-stability %r, want "stable"' % (method, path, stability))
    for method, path in unpinned_stable_module_paths(stable):
        problems.append('%s %s is a module operation in openapi.json under no pinned prefix; only the pinned ones are stable' % (method, path))
    seen = {prefix_of(path) for _, path in in_stable} | {prefix_of(path) for _, path in in_beta}
    if whole is not None:
        whole_stable, whole_beta = whole
        in_whole_stable = operations(whole_stable)
        in_whole_beta = operations(whole_beta)
        for method, path in sorted(in_whole_beta):
            problems.append('%s %s is beta only in the whole documents; it must be in the whole openapi.json' % (method, path))
        for method, path in sorted(in_whole_stable):
            stability = in_whole_stable[(method, path)].get('x-stability')
            if stability != 'stable':
                problems.append('%s %s is in the whole openapi.json with x-stability %r, want "stable"' % (method, path, stability))
        for method, path in sorted(set(in_stable) - set(in_whole_stable)):
            problems.append('%s %s is in openapi.json and not in the whole openapi.json, which holds every operation' % (method, path))
        for method, path in unpinned_stable_module_paths(whole_stable):
            problems.append('%s %s is a module operation in the whole openapi.json under no pinned prefix; only the pinned ones are stable' % (method, path))
        seen |= {prefix_of(path) for _, path in in_whole_stable} | {prefix_of(path) for _, path in in_whole_beta}
    for prefix in PREFIXES:
        if prefix in seen:
            continue
        if whole is None and covered(prefix, placed):
            continue
        problems.append('no operation under %s in any document, and no placement above Community; the pin names a route that does not exist' % prefix)
    return problems, len(in_stable), len(in_beta)


def doc(*operations_list):
    """Build a document from (METHOD, path, x-stability) triples, for the cases below."""
    paths = {}
    for method, path, stability in operations_list:
        paths.setdefault(path, {})[method.lower()] = {'x-stability': stability} if stability else {}
    return {'paths': paths}


def selftest():
    """Run the red and green cases on documents built in memory; return the names of the wrong ones."""
    pinned = [('GET', prefix, 'stable') for prefix in PREFIXES]
    usage = '/v1/m/sessions/usage'
    without_usage = [op for op in pinned if op[1] != usage]
    placement = 'var placedRoutes = []struct {\n\tprefix, methods, edition, capability, title string\n}{\n' \
        '\t{"%s", "GET HEAD", license.EditionEngineer, "usage", "Usage"},\n' \
        '\t{"/v1/open", "GET", license.EditionCommunity, "open", "Open"},\n}\n' % usage
    placed = placed_above_community(placement)
    empty = doc()
    cases = [
        # (name, want problems, stable, beta, whole, placed)
        ('every pin in Community', False, doc(*pinned), empty, None, frozenset()),
        ('a pin only in the whole documents', False, doc(*without_usage), empty,
         (doc(*pinned), empty), frozenset()),
        ('a pin placed above Community, no whole documents', False, doc(*without_usage), empty, None, placed),
        ('a pin in no document and placed nowhere', True, doc(*without_usage), empty, None, frozenset()),
        ('a pin placed above Community but absent from the whole documents', True, doc(*without_usage), empty,
         (doc(*without_usage), empty), placed),
        ('a pin placed only in Community', True, doc(*without_usage), empty, None,
         placed_above_community(placement.replace('EditionEngineer', 'EditionCommunity'))),
        ('a pinned operation beta only in the whole documents', True, doc(*without_usage), empty,
         (doc(*without_usage), doc(('GET', usage, 'beta'))), frozenset()),
        ('a pinned operation not stable in the whole documents', True, doc(*without_usage), empty,
         (doc(*without_usage, ('GET', usage, 'beta')), empty), frozenset()),
        ('a Community operation missing from the whole documents', True, doc(*pinned), empty,
         (doc(*without_usage), empty), frozenset()),
        ('a beta-only pinned operation in Community', True, doc(*pinned), doc(('POST', PREFIXES[0], 'beta')),
         None, frozenset()),
    ]
    wrong = []
    if placed != {usage}:
        wrong.append('the placement table parses to %r, want {%r}' % (sorted(placed or ()), usage))
    for name, want, stable, beta, whole, placed_set in cases:
        problems = check(stable, beta, whole, placed_set)[0]
        if bool(problems) != want:
            wrong.append('%s: %s' % (name, problems or 'no problem'))
    return wrong


def main():
    wrong = selftest()
    if wrong:
        for case in wrong:
            print('  self-test: ' + case, file=sys.stderr)
        print('check-stable-module-operations: CANNOT LOOK: %d self-test case(s) give the wrong answer' % len(wrong), file=sys.stderr)
        return 2
    # The export withholds the whole documents with what is placed above Community; only there is
    # their absence sanctioned, and only there does the placement table stand in for them.
    exported = (ROOT / '.olivares-public-export').is_file()
    whole = None
    placed = frozenset()
    if not exported or WHOLE_STABLE.exists() or WHOLE_BETA.exists():
        whole = (load(WHOLE_STABLE), load(WHOLE_BETA))
    else:
        try:
            placed = placed_above_community(PLACEMENT.read_text(encoding='utf-8'))
        except OSError as err:
            print('check-stable-module-operations: CANNOT LOOK at %s: %s' % (PLACEMENT.relative_to(ROOT), err), file=sys.stderr)
            return 2
        if not placed:
            print('check-stable-module-operations: CANNOT LOOK: no placedRoutes row above Community in %s' % PLACEMENT.relative_to(ROOT), file=sys.stderr)
            return 2
    problems, stable_count, beta_count = check(load(STABLE), load(BETA), whole, placed)
    for problem in problems:
        print('  ' + problem)
    print('stable module operations: %d in openapi.json, %d beta only, %s, %d problem(s)' % (
        stable_count, beta_count, 'whole documents read' if whole else 'no whole documents in this tree', len(problems)))
    return 1 if problems else 0


if __name__ == '__main__':
    sys.exit(main())
