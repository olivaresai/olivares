#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Apply exact version-pinned SPDX license curations for known Syft false positives.

Each entry is pinned to an exact package PURL and the exact Syft licenseConcluded
value verified against upstream source. Any version bump or unexpected license
expression is left untouched so downstream scanners and gates remain fail-closed.
"""
from __future__ import annotations

import json
from pathlib import Path
import sys

# Exact verified Syft false-positive curations:
#   (purl, exact_licenseConcluded) -> (curated_licenseConcluded, comment)
CURATIONS: dict[tuple[str, str], tuple[str, str]] = {
    (
        'pkg:golang/modernc.org/libc@v1.80.1',
        'BSD-3-Clause AND GPL-2.0-only AND LicenseRef-f597097efe3d97021f89170746bd3a0fb9a8b6fb26b82043ed68a4e0283bee6c',
    ): (
        'BSD-3-Clause AND MIT AND BSD-2-Clause',
        'Curated from upstream modernc.org/libc@v1.80.1: '
        'testdata/nsz.repo.hu/libc-test/src/math/crlibm/COPYING (GPL-2.0-only) is uncompiled '
        'test data excluded by Go builds. Module-level license files LICENSE (BSD-3-Clause) '
        'and LICENSE-3RD-PARTY.md (BSD-3-Clause, BSD-2-Clause, MIT) accompany the module. '
        'Compiled ccgo-generated files also carry system-header comments not listed in '
        'LICENSE-3RD-PARTY.md: sys/types/types_linux_{amd64,arm64}.go carry GNU C Library '
        '(LGPL-2.1-or-later) header comments, and uuid/uuid/uuid_linux_{amd64,arm64}.go '
        'carry GNU C Library (LGPL-2.1-or-later) and GCC (GPL-3.0-or-later with GCC '
        'Runtime Library Exception 3.1) header comments.',
    ),
    (
        'pkg:golang/modernc.org/libc@v1.80.1',
        'BSD-3-Clause AND LicenseRef-f597097efe3d97021f89170746bd3a0fb9a8b6fb26b82043ed68a4e0283bee6c',
    ): (
        'BSD-3-Clause AND MIT AND BSD-2-Clause',
        'Curated from upstream modernc.org/libc@v1.80.1: module-level license files '
        'LICENSE (BSD-3-Clause) and LICENSE-3RD-PARTY.md (BSD-3-Clause, BSD-2-Clause, MIT) '
        'accompany the module. Compiled ccgo-generated files also carry system-header '
        'comments not listed in LICENSE-3RD-PARTY.md: sys/types/types_linux_{amd64,arm64}.go '
        'carry GNU C Library (LGPL-2.1-or-later) header comments, and '
        'uuid/uuid/uuid_linux_{amd64,arm64}.go carry GNU C Library (LGPL-2.1-or-later) and '
        'GCC (GPL-3.0-or-later with GCC Runtime Library Exception 3.1) header comments.',
    ),
    (
        'pkg:golang/github.com/modelcontextprotocol/go-sdk@v1.8.0',
        'Apache-2.0 AND CC-BY-4.0 AND MIT',
    ): (
        'Apache-2.0 AND MIT',
        'Curated from upstream github.com/modelcontextprotocol/go-sdk@v1.8.0 LICENSE: '
        'all code and specification contributions are licensed under Apache-2.0 or MIT; '
        'CC-BY-4.0 applies only to documentation contributions not compiled into Go binaries.',
    ),
    (
        'pkg:golang/github.com/modelcontextprotocol/go-sdk@v1.9.0',
        'Apache-2.0 AND CC-BY-4.0 AND MIT',
    ): (
        'Apache-2.0 AND MIT',
        'Curated from upstream github.com/modelcontextprotocol/go-sdk@v1.9.0 LICENSE: '
        'all code and specification contributions are licensed under Apache-2.0 or MIT; '
        'CC-BY-4.0 applies only to documentation contributions not compiled into Go binaries.',
    ),
    (
        'pkg:golang/github.com/modelcontextprotocol/go-sdk@v1.9.0',
        'NOASSERTION',
    ): (
        'Apache-2.0 AND MIT',
        'Curated from upstream github.com/modelcontextprotocol/go-sdk@v1.9.0 LICENSE: '
        'all code and specification contributions are licensed under Apache-2.0 or MIT; '
        'CC-BY-4.0 applies only to documentation contributions not compiled into Go binaries.',
    ),
}


def package_purls(pkg: dict) -> list[str]:
    return [
        ref.get('referenceLocator', '')
        for ref in pkg.get('externalRefs') or []
        if ref.get('referenceType') == 'purl' and ref.get('referenceLocator')
    ]


def curate_document(doc: dict) -> int:
    changed = 0
    for pkg in doc.get('packages') or []:
        concluded = pkg.get('licenseConcluded', '')
        for purl in package_purls(pkg):
            replacement = CURATIONS.get((purl, concluded))
            if replacement is None:
                continue
            pkg['licenseConcluded'], note = replacement
            existing = pkg.get('comment', '').strip()
            pkg['comment'] = f'{existing}\n{note}' if existing else note
            changed += 1
            break
    return changed


def main(argv: list[str]) -> int:
    if len(argv) != 2:
        print(f'usage: {argv[0]} <spdx.json>', file=sys.stderr)
        return 2
    path = Path(argv[1])
    doc = json.loads(path.read_text(encoding='utf-8'))
    curate_document(doc)
    path.write_text(json.dumps(doc, indent=2) + '\n', encoding='utf-8')
    return 0


if __name__ == '__main__':
    sys.exit(main(sys.argv))
