#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Fail when a locale copy of a docs-site page is withheld from an edition its English page is published in.

check-docs-parity.mjs sees that a locale file exists. check-translation-drift.sh sees that it is
older than its English page. Neither reads ci/edition-paths.tsv, so a locale copy could be
present, fresh and still withheld from the Community export, and the readers of that
language got no page. The English page and every copy of it must have the same edition
placement: a copy placed higher than the English page is a finding. A copy is the locale page
of the same published route, paired as check-docs-parity.mjs pairs them (a frontmatter slug,
the slugged path without its extension, a terminal /index dropped; a draft is no page).

Exit 0: every copy is placed with its English page; 1: finding; 2: cannot check.
"""
import argparse
import csv
import fnmatch
from pathlib import Path
import re
import sys
import unicodedata

DOCS = 'docs-site/src/content/docs'
LOCALES = ('de', 'es', 'fr', 'ja', 'ru', 'zh')
ARCHIVES = ('2026-06',)
RANK = {'community': 0, 'engineer': 1, 'business': 2}
PAGE_EXT = ('.md', '.mdx', '.markdown', '.mdown', '.mkdn', '.mkd', '.mdwn')  # check-docs-parity.mjs


def matches(path, pattern):
    return path.startswith(pattern) if pattern.endswith('/') else fnmatch.fnmatchcase(path, pattern)


def placement(path, patterns):
    """The highest edition of any row that matches the path; Community when none does."""
    return max((RANK[e] for p, e in patterns if matches(path, p)), default=0)


def github_slug(text):
    """check-docs-parity.mjs's githubSlug: keep letters, numbers, marks, '-', '_' and spaces; a space is '-'."""
    kept = ''.join(c for c in text.strip().lower()
                   if c in ' _-' or unicodedata.category(c)[0] in 'LNM')
    return kept.replace(' ', '-')


def route(path, rel):
    """The route Astro publishes for the page at path (rel to its content root), or None for a
    draft, as check-docs-parity.mjs's routeId reads it: a frontmatter slug wins; otherwise each
    segment is slugged without the extension and a terminal /index is dropped."""
    text = path.read_text(encoding='utf-8')
    front = {}
    if re.match(r'---\r?\n', text):
        end = text.find('\n---', 3)
        for line in (text[4:end].split('\n') if end != -1 else []):
            m = re.match(r'(slug|draft)\s*:\s*(.*?)\s*$', line)
            if m:
                front[m.group(1)] = re.sub(r"^['\"]|['\"]$", '', m.group(2))
    if front.get('draft', '').lower() == 'true':
        return None
    if 'slug' in front:
        return front['slug'].lstrip('/')
    parts = rel.rsplit('.', 1)[0].split('/')
    return re.sub(r'/index$', '', '/'.join(github_slug(p) for p in parts))


def pages(base, skip):
    """{route: path under the repository} of the published pages under base, skipping the
    top-level directories in skip (the locales and archives below the English root)."""
    out = {}
    for p in sorted(base.rglob('*')):
        rel = p.relative_to(base)
        if (not p.is_file() or p.suffix not in PAGE_EXT or p.name.startswith('_')
                or rel.parts[0] in skip):
            continue
        r = route(p, rel.as_posix())
        if r is not None:
            out.setdefault(r, p)
    return out


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root', type=Path, default=Path(__file__).resolve().parent.parent)
    root = parser.parse_args().root
    try:
        lines = [l for l in (root / 'ci/edition-paths.tsv').read_text(encoding='utf-8').splitlines()
                 if l and not l.startswith('#')]
        rows = list(csv.reader(lines, delimiter='\t'))
        if not rows or rows.pop(0) != ['pattern', 'edition', 'rows', 'note']:
            raise ValueError('manifest header must be pattern, edition, rows, note')
        patterns = []
        for row in rows:
            if len(row) != 4 or row[1] not in RANK and row[1] != 'enterprise':
                raise ValueError('malformed manifest row: ' + repr(row))
            patterns.append((row[0], row[1] if row[1] in RANK else 'business'))
        docs = root / DOCS
        english = pages(docs, LOCALES + ARCHIVES) if docs.is_dir() else {}
        translated = {l: pages(docs / l, ARCHIVES) for l in LOCALES if (docs / l).is_dir()}
    except (OSError, ValueError, UnicodeDecodeError) as error:
        print('check-docs-locale-placement: COULD NOT CHECK: ' + str(error), file=sys.stderr)
        return 2
    if not english:
        print('check-docs-locale-placement: COULD NOT CHECK: no English page under ' + DOCS, file=sys.stderr)
        return 2
    names = {v: k for k, v in RANK.items()}
    found = []
    copies = 0
    # A copy is the locale page of the same published route, whatever its file is called
    # (another extension, an index page, a slug): the pairing check-docs-parity.mjs makes.
    for key, path in sorted(english.items()):
        page = path.relative_to(root).as_posix()
        base = placement(page, patterns)
        for locale in LOCALES:
            found_copy = translated.get(locale, {}).get(key)
            if found_copy is None:
                continue
            copy = found_copy.relative_to(root).as_posix()
            copies += 1
            level = placement(copy, patterns)
            if level > base:
                found.append('%s is placed in %s, its English page %s in %s' % (copy, names[level], page, names[base]))
    for line in found:
        print('check-docs-locale-placement: withheld locale copy: ' + line, file=sys.stderr)
    print('check-docs-locale-placement: %d English page(s), %d locale cop(ies), %d withheld' % (len(english), copies, len(found)))
    return 1 if found else 0


if __name__ == '__main__':
    sys.exit(main())
