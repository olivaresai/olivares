#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Count the English console translation keys that nothing refers to, and hold the count down.

A key that no source reads is translated, reviewed and shipped for nothing. This reads the
English bundles the way scripts/check-i18n-usage.mjs does (the foundation's web/src/lib/i18n/locales/en,
each feature's i18n/en.json with its registered namespace, and the `nav` files) and asks, for each
leaf key, whether the console source refers to it:

  - a string literal equal to the key, with or without its namespace ('a.b.c', 'ns:a.b.c');
  - a template literal whose fixed parts fit it (`items.${kind}.title` fits 'items.x.title'; a
    template with fewer than four fixed characters is too broad to count). A dynamic part may be
    empty (`urgency.${level}` fits the key 'urgency.'), and a template inside the ${} of another is
    read as a template of its own;
  - a literal of four characters or more that ends in a dot, an underscore or a colon, which a
    concatenation (`'runState.' + state`) completes: it fits every key it prefixes;
  - for a plural key (`k_one`, `k_other`, ...) the same on its base `k`;
  - a literal that names one of its parents with a dot ('group.sub' read as an object).

It is a heuristic, and it errs both ways. A string anywhere in the source, a comment included,
counts as a reference, so a key can read as live that nothing reads. A key read through a shape this
does not model (a name assembled in a helper from several variables, a key held in a table built
elsewhere) reads as dead while it is live: the report has been wrong that way for a template
nested in another template and for a template with an empty dynamic part, and was fixed for both.
So check a dead key against the source and the overlay before deleting it. Tests are not references.

The Business overlay lives in another repository, so a key it reads would look dead here. Pass its
source with `--overlay DIR` (repeatable; or OLIVARES_I18N_OVERLAY, a list of directories separated by
the platform path separator): its literals and templates count as references too.

  scripts/check-i18n-dead-keys.py                    check the count against the committed baseline
  scripts/check-i18n-dead-keys.py --list             also print every dead key, by namespace
  scripts/check-i18n-dead-keys.py --write-baseline   commit the current count (after deleting keys)

The baseline is scripts/i18n-dead-keys-baseline.json: {"dead": N}. It can only fall: a count above it
fails (exit 1); a count below it passes and says the baseline can be lowered. Exit 2 is «could not
look»: no keys or no source found, an unreadable bundle, a missing overlay directory. Never a pass.
"""
import bisect
import json
import os
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SRC = ROOT / 'web' / 'src'
FOUNDATION = SRC / 'lib' / 'i18n' / 'locales' / 'en'
FEATURES = SRC / 'features'
BASELINE = ROOT / 'scripts' / 'i18n-dead-keys-baseline.json'
PLURAL = ('_zero', '_one', '_two', '_few', '_many', '_other')
MIN_PATTERN_CHARS = 4

OPENING = re.compile(r"""['"`]""")
QUOTED = {
    "'": re.compile(r"""'((?:[^'\\\n]|\\.)*)'""", re.S),
    '"': re.compile(r'''"((?:[^"\\\n]|\\.)*)"''', re.S),
}
REGISTER = re.compile(r"""registerTranslations\(\s*(['"])([^'"]+)\1""")


class CouldNotLook(Exception):
    pass


def leaves(value, prefix=''):
    """The leaf key paths of a bundle: strings (and arrays) are leaves, objects are branches."""
    if isinstance(value, dict):
        for key, child in value.items():
            yield from leaves(child, f'{prefix}.{key}' if prefix else key)
    elif prefix:
        yield prefix


def load(path):
    try:
        return json.loads(path.read_text(encoding='utf-8'))
    except (OSError, ValueError) as error:
        raise CouldNotLook(f'cannot read {path.relative_to(ROOT)}: {error}')


def namespace_for(en_path):
    feature = en_path.parent.parent
    for candidate in (en_path.parent / 'index.ts', feature / 'i18n' / 'index.ts',
                      feature / 'index.ts'):
        if candidate.is_file():
            match = REGISTER.search(candidate.read_text(encoding='utf-8'))
            if match:
                return match.group(2)
    return feature.name


def english_keys():
    """{namespace: set of leaf paths} for every English bundle the console registers."""
    keys = {}
    if FOUNDATION.is_dir():
        for file in sorted(FOUNDATION.glob('*.json')):
            keys.setdefault(file.stem, set()).update(leaves(load(file)))
    if FEATURES.is_dir():
        for en in sorted(FEATURES.rglob('en.json')):
            if en.parent.name != 'i18n':
                index = en.parent / 'index.ts'
                if not index.is_file():
                    continue
                source = index.read_text(encoding='utf-8')
                if not re.search(r"import\s+en\s+from\s+(['\"])\./en\.json\1", source):
                    continue
            keys.setdefault(namespace_for(en), set()).update(leaves(load(en)))
        for nav in sorted(FEATURES.glob('*/i18n/en/nav.json')):
            keys.setdefault('nav', set()).update(leaves(load(nav)))
    return keys


def sources(directories):
    for directory in directories:
        for dirpath, _dirs, files in os.walk(directory):
            for name in sorted(files):
                if not name.endswith(('.ts', '.tsx')) or name.endswith('.d.ts'):
                    continue
                if re.search(r'\.test\.tsx?$', name):
                    continue
                yield Path(dirpath) / name


def template(text, i):
    """Read the template literal whose opening backtick is text[i]: (parts, expressions, end).

    The parts are the fixed text between the ${...} expressions, the expressions are their source
    (a `${t('a.b')}` holds a string a reference is read from, and may hold a template of its own),
    and end is the index after the closing backtick. None when the template is not closed."""
    parts, expressions, buffer = [], [], []
    i += 1
    while i < len(text):
        char = text[i]
        if char == '\\':
            buffer.append(text[i + 1:i + 2])
            i += 2
        elif char == '`':
            parts.append(''.join(buffer))
            return parts, expressions, i + 1
        elif text.startswith('${', i):
            parts.append(''.join(buffer))
            buffer = []
            end = expression_end(text, i + 2)
            if end is None:
                return None
            expressions.append(text[i + 2:end])
            i = end + 1
        else:
            buffer.append(char)
            i += 1
    return None


def expression_end(text, i):
    """The index of the `}` that closes the ${ expression whose body begins at text[i]: braces,
    strings and templates inside the expression are skipped, so a nested template is whole."""
    depth = 1
    while i < len(text):
        char = text[i]
        if char == '{':
            depth += 1
        elif char == '}':
            depth -= 1
            if depth == 0:
                return i
        elif char == '`':
            nested = template(text, i)
            if nested is None:
                return None
            i = nested[2]
            continue
        elif char in QUOTED:
            match = QUOTED[char].match(text, i)
            if match:
                i = match.end()
                continue
        i += 1
    return None


def collect(text, literals, patterns):
    """Add the string literals and template shapes of one piece of source text."""
    i = 0
    while True:
        found = OPENING.search(text, i)
        if not found:
            return
        i, quote = found.start(), found.group()
        if quote == '`':
            read = template(text, i)
            if read is None:
                i += 1
                continue
            parts, expressions, i = read
            if len(parts) == 1:
                literals.add(parts[0])
            elif sum(len(part) for part in parts) >= MIN_PATTERN_CHARS:
                patterns.add(tuple(parts))
            for expression in expressions:
                collect(expression, literals, patterns)
            continue
        match = QUOTED[quote].match(text, i)
        if not match:
            i += 1
            continue
        body = match.group(1)
        literals.add(body)
        # 'runState.' + state: the literal stops where the dynamic part begins.
        if len(body) >= MIN_PATTERN_CHARS and body.endswith(('.', '_', ':')):
            patterns.add((body, ''))
        i = match.end()


def references(directories):
    """(literals, patterns): every string a source holds, and the shapes its templates take."""
    literals, patterns, files = set(), set(), 0
    for file in sources(directories):
        files += 1
        collect(file.read_text(encoding='utf-8', errors='replace'), literals, patterns)
    if files == 0:
        raise CouldNotLook('no .ts or .tsx source found to read references from')
    return literals, patterns


def fits(parts, text):
    """Whether text is what the template with these fixed parts could produce."""
    head, tail = parts[0], parts[-1]
    if not text.startswith(head) or not text.endswith(tail):
        return False
    # A dynamic part may be empty: the default urgency is '', so `urgency.${level}` reads 'urgency.'.
    if len(text) < len(head) + len(tail):
        return False
    position = len(head)
    end = len(text) - len(tail)
    for middle in parts[1:-1]:
        found = text.find(middle, position, end)
        if found < 0:
            return False
        position = found + len(middle)
    return position <= end


def dead_keys(keys, literals, patterns):
    """{namespace: sorted dead leaf paths}."""
    by_head = sorted(p for p in patterns if p[0])
    heads = [p[0] for p in by_head]
    tail_only = [p for p in patterns if not p[0]]

    def pattern_hit(text):
        # Patterns whose head is a prefix of text sit at or before text in sorted order.
        end = bisect.bisect_right(heads, text)
        for pattern in by_head[:end]:
            if text.startswith(pattern[0]) and fits(pattern, text):
                return True
        return any(fits(pattern, text) for pattern in tail_only)

    def read(namespace, path):
        for form in (path, f'{namespace}:{path}'):
            if form in literals or pattern_hit(form):
                return True
        return False

    dead = {}
    for namespace, paths in keys.items():
        for path in sorted(paths):
            base = next((path[:-len(s)] for s in PLURAL if path.endswith(s)), path)
            if read(namespace, path) or read(namespace, base):
                continue
            parents = path.split('.')[:-1]
            if any(read(namespace, '.'.join(parents[:n])) for n in range(2, len(parents) + 1)):
                continue
            dead.setdefault(namespace, []).append(path)
    return dead


def overlay_dirs(args):
    found = [Path(a) for a in args]
    env = os.environ.get('OLIVARES_I18N_OVERLAY', '')
    found += [Path(p) for p in env.split(os.pathsep) if p]
    for directory in found:
        if not directory.is_dir():
            raise CouldNotLook(f'the overlay directory {directory} does not exist')
    return found


def main(argv):
    show = '--list' in argv
    write = '--write-baseline' in argv
    overlay_args = [argv[i + 1] for i, a in enumerate(argv[:-1]) if a == '--overlay']
    try:
        keys = english_keys()
        total = sum(len(v) for v in keys.values())
        if total == 0:
            raise CouldNotLook('no English translation keys found: the scan no longer '
                               'recognizes the layout of web/src')
        literals, patterns = references([SRC, *overlay_dirs(overlay_args)])
        dead = dead_keys(keys, literals, patterns)
    except CouldNotLook as error:
        print(f'⛔ i18n dead keys: COULD NOT LOOK: {error}', file=sys.stderr)
        return 2
    count = sum(len(v) for v in dead.values())
    summary = (f'{count} dead of {total} English key(s) in {len(keys)} namespace(s) '
               f'({100 * count / total:.1f}%)')
    if show:
        for namespace in sorted(dead, key=lambda n: (-len(dead[n]), n)):
            print(f'{namespace}: {len(dead[namespace])}')
            for path in dead[namespace]:
                print(f'  {namespace}:{path}')
    if write:
        BASELINE.parent.mkdir(parents=True, exist_ok=True)
        BASELINE.write_text(json.dumps({'dead': count}, indent=2) + '\n', encoding='utf-8')
        print(f'i18n dead keys: baseline written: {summary}')
        return 0
    try:
        committed = json.loads(BASELINE.read_text(encoding='utf-8'))['dead']
        if type(committed) is not int or committed < 0:
            raise ValueError('dead must be a whole number')
    except (OSError, ValueError, KeyError) as error:
        print(f'⛔ i18n dead keys: COULD NOT LOOK: the baseline is unreadable: {error}',
              file=sys.stderr)
        return 2
    if count > committed:
        print(f'✗ i18n dead keys FAILED: {summary}; the baseline is {committed}. A key you added '
              f'is read by nothing: use it, or delete it from every locale. Run with --list.',
              file=sys.stderr)
        return 1
    note = (f'; the baseline can fall to {count} (--write-baseline)' if count < committed else '')
    print(f'✓ i18n dead keys OK: {summary}; baseline {committed}{note}')
    return 0


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
