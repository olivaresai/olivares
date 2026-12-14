#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Write or check scripts/artifact-secrets-binary.toml from the default rules of the gitleaks on PATH.

A compiler packs the string literals of a program end to end, with no separator between them, and
check-artifact-secrets.py scans a compiled program as its runs of printable bytes. A token whose literal sits
between two other literals therefore has a word character on each side, so a rule whose match begins or ends on
an anchor (\\b, \\B, ^, $, \\A, \\z, or a group that offers one as an alternative, such as the default
terminator (?:[\\x60'"\\s;]|\\\\[nr]|$)) does not match it. The binary configuration overrides every such default
rule, by its ID, with the same regular expression without the anchors at the edges of its match; everything
else of the default rule (description, keywords, entropy, secret group, allowlists) stays as gitleaks ships it.
Three rules keep their anchors (ANCHORED): without them each matches what every compiled program carries.
An anchor inside a match, between two characters the rule itself consumes, is kept: packing does not reach it.

The default rules are read from the scanner itself (gitleaks embeds its default configuration as text), so the
file follows the pinned scanner: `--check` fails when the file is not what this script writes for it.
"""
import argparse
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tomllib

TARGET = Path(__file__).with_name('artifact-secrets-binary.toml')
DISABLED = ('generic-api-key', 'sourcegraph-access-token')
# Prefixed token rules carried alongside disabled or anchored default rules. Each is written here with its upstream
# anchors and goes through the same unanchoring transformation as every default rule:
#   - sourcegraph-access-token-prefixed: covers sgp_ tokens while the broad bare-40-hex default rule is disabled;
#   - vault-service-token-prefixed, square-access-token-prefixed, alibaba-access-key-id-prefixed: cover the modern
#     distinct-prefix forms (hvs., sq0atp-, LTAI5t) even when packed between two compiled string literals, while the
#     three default rules stay in ANCHORED for their short/legacy forms (s.<24>, EAAA..., generic LTAI<20>).
OWN_RULES = (
    {'id': 'sourcegraph-access-token-prefixed',
     'description': 'A Sourcegraph access token with its sgp_ prefix, in a compiled program.',
     'regex': r'\b(sgp_(?:[a-fA-F0-9]{16}|local)_[a-fA-F0-9]{40}|sgp_[a-fA-F0-9]{40})\b',
     'keywords': ['sgp_']},
    {'id': 'vault-service-token-prefixed',
     'description': 'A HashiCorp Vault service token with its hvs. prefix, in a compiled program.',
     'regex': r'\b(hvs\.[\w-]{90,120})(?:[\x60\'"\s;]|\\[nr]|$)',
     'entropy': 3.5,
     'keywords': ['hvs.']},
    {'id': 'square-access-token-prefixed',
     'description': 'A Square access token with its sq0atp- prefix, in a compiled program.',
     'regex': r'\b(sq0atp-[\w-]{22,60})(?:[\x60\'"\s;]|\\[nr]|$)',
     'entropy': 2.0,
     'keywords': ['sq0atp-']},
    {'id': 'alibaba-access-key-id-prefixed',
     'description': 'An Alibaba Cloud AccessKey ID with its LTAI5t prefix, in a compiled program.',
     'regex': r'\b(LTAI5t(?i)[a-z0-9]{18})(?:[\x60\'"\s;]|\\[nr]|$)',
     'entropy': 2.0,
     'keywords': ['ltai5t']},
)
# Three default rules keep their anchors for their short/legacy forms: without them each matches a shape every compiled
# program carries, so the gate would block every release. Measured on Olivares AI Community's release binaries (linux
# and darwin, amd64 and arm64) on 2026-12-07, with every other rule's anchors removed: vault-service-token's legacy
# form (s. and 24 letters or digits) 150-151 times in Go type names (*tls.new..., *dns.Sync...), alibaba-access-key-id
# twice in a go.sum hash of the build information (h1:...LTAI...), square-access-token's EAAA form twice in base64
# data; no other rule matched, and a program of the standard library alone matched only vault-service-token. Their
# modern prefixed forms (hvs., sq0atp-, LTAI5t) run unanchored in OWN_RULES above.
ANCHORED = ('alibaba-access-key-id', 'square-access-token', 'vault-service-token')
RULE_HEADER = b'[[rules]]\nid = "'
ANCHORS = ('\\b', '\\B', '\\A', '\\z', '^', '$')
QUANTIFIER = re.compile(r'(?:[*+?]|\{[0-9]+(?:,[0-9]*)?\})\??')


def scanner_path():
    scanner = shutil.which('gitleaks')
    if not scanner:
        raise ValueError('gitleaks is unavailable')
    return Path(scanner)


def scanner_version(scanner):
    result = subprocess.run([str(scanner), 'version'], capture_output=True, text=True, timeout=60)
    version = result.stdout.strip().removeprefix('v')
    if result.returncode or not re.fullmatch(r'[0-9]+\.[0-9]+\.[0-9]+', version):
        raise ValueError('gitleaks did not report its version')
    return version


def default_config(scanner):
    """The default configuration embedded in the scanner, as (global allowlist, {id: rule}). A rule is
    {'regex', 'path', 'secretGroup', 'entropy', 'keywords', 'allow'}: path says the rule is bound to a file name, and
    allow holds the regular expressions of its own allowlists, which gitleaks applies to the secret."""
    data = Path(scanner).read_bytes()
    starts = data.count(RULE_HEADER)
    first, last = data.find(RULE_HEADER), data.rfind(RULE_HEADER)
    begin = data.rfind(b'\n[allowlist]\n', 0, first)
    end = last
    while end < len(data) and (0x20 <= data[end] < 0x7f or data[end] in b'\n\t'):
        end += 1
    # The text is embedded verbatim; what follows its last rule is the next literal of the program, so the lines that
    # do not read as TOML are dropped from the end, and the count of rule headers says whether every rule was read.
    lines = data[begin:end].decode().split('\n') if 0 <= begin < first else []
    config = None
    for count in range(len(lines), 0, -1):
        try:
            config = tomllib.loads('\n'.join(lines[:count]))
            break
        except tomllib.TOMLDecodeError:
            continue
    rules = {}
    for rule in (config or {}).get('rules', []):
        allow = []
        for allowlist in rule.get('allowlists', []):
            if allowlist.get('regexTarget', 'secret') == 'secret' and not allowlist.get('paths'):
                allow.extend(allowlist.get('regexes', []))
        rules[rule['id']] = {'regex': rule.get('regex'), 'path': 'path' in rule,
                             'secretGroup': rule.get('secretGroup', 0), 'entropy': float(rule.get('entropy', 0)),
                             'keywords': rule.get('keywords', []), 'allow': allow}
    # Every rule header the scanner holds must parse, once: a partial read is not the default configuration.
    if (starts < 100 or len(rules) != starts or any(rule not in rules for rule in DISABLED + ANCHORED)
            or not isinstance(config.get('allowlist'), dict)):
        raise ValueError(f'the scanner holds {starts} rule headers and {len(rules)} parsed; could not read its defaults')
    return config['allowlist'], rules


def default_rules(scanner):
    """The default rules embedded in the scanner, as {id: rule} (see default_config)."""
    return default_config(scanner)[1]


class Item:
    def __init__(self, kind, start, end, quantifier='', alternatives=None, capturing=False, open_end=0):
        self.kind, self.start, self.end, self.quantifier = kind, start, end, quantifier
        self.alternatives, self.capturing, self.open_end = alternatives, capturing, open_end
        self.removed = False


def class_end(regex, index):
    index += 1
    if regex.startswith('^', index):
        index += 1
    if regex.startswith(']', index):
        index += 1
    while index < len(regex):
        if regex[index] == '\\':
            index += 2
        elif regex.startswith('[:', index):
            index = regex.index(':]', index) + 2
        elif regex[index] == ']':
            return index + 1
        else:
            index += 1
    raise ValueError('unterminated character class')


def parse(regex):
    """A regular expression in Go (RE2) syntax as alternatives of item sequences; only the spans are kept."""
    position = 0

    def alternatives(nested):
        nonlocal position
        result = [[]]
        while position < len(regex):
            char = regex[position]
            start = position
            if char == ')':
                if not nested:
                    raise ValueError('unbalanced )')
                return result
            if char == '|':
                position += 1
                result.append([])
                continue
            item = None
            if char == '\\':
                escape = regex[position:position + 2]
                if escape == '\\Q':
                    raise ValueError('\\Q quoting is not supported')
                if escape[1:] in ('x', 'p', 'P') and regex.startswith('{', position + 2):
                    position = regex.index('}', position) + 1
                elif escape[1:] == 'x':
                    position += 4
                elif escape[1:] in ('p', 'P'):
                    position += 3
                else:
                    position += 2
                item = Item('anchor' if escape in ANCHORS else 'atom', start, position)
            elif char == '[':
                position = class_end(regex, position)
                item = Item('atom', start, position)
            elif char in '^$':
                position += 1
                item = Item('anchor', start, position)
            elif char == '(':
                flags = re.match(r'\(\?[a-zA-Z-]*\)', regex[position:])
                if flags:
                    position += flags.end()
                    item = Item('flags', start, position)
                else:
                    opener = re.match(r'\((\?(?:[a-zA-Z-]*:|P?<[A-Za-z_][A-Za-z0-9_]*>))?', regex[position:])
                    position += opener.end()
                    open_end = position
                    inner = alternatives(True)
                    if not regex.startswith(')', position):
                        raise ValueError('unbalanced (')
                    position += 1
                    capturing = opener.group(1) is None or '<' in opener.group(1)
                    item = Item('group', start, position, alternatives=inner, capturing=capturing, open_end=open_end)
            else:
                position += 1
                item = Item('atom', start, position)
            quantifier = QUANTIFIER.match(regex, position)
            if quantifier:
                if item.kind in ('anchor', 'flags'):
                    raise ValueError('a quantified anchor or flag group is not supported')
                item.quantifier = quantifier.group()
                position = quantifier.end()
                item.end = position
            result[-1].append(item)
        if nested:
            raise ValueError('unbalanced (')
        return result

    return alternatives(False)


def nullable(item):
    if item.removed or item.kind in ('anchor', 'flags'):
        return True
    quantifier = item.quantifier.rstrip('?') if len(item.quantifier) > 1 else item.quantifier
    if quantifier in ('*', '?') or re.fullmatch(r'\{0(?:,[0-9]*)?\}', quantifier):
        return True
    if item.kind == 'group':
        return any(all(nullable(inner) for inner in sequence) for sequence in item.alternatives)
    return False


def anchor_alternative(item):
    """A group that offers an anchor as one of its alternatives: (?:X|$) is the edge, or X."""
    return item.kind == 'group' and any(
        len(sequence) == 1 and sequence[0].kind == 'anchor' for sequence in item.alternatives)


def strip_edge(sequences, leading):
    for sequence in sequences:
        for item in (sequence if leading else reversed(sequence)):
            if item.kind == 'flags':
                continue
            if item.kind == 'anchor' or anchor_alternative(item):
                if item.capturing:
                    raise ValueError('a capturing group offers an anchor: its removal would renumber the groups')
                item.removed = True
                continue
            if item.kind == 'group':
                strip_edge(item.alternatives, leading)
            if not nullable(item):
                break


def render_regex(regex, sequences):
    def text(sequence):
        out = []
        for item in sequence:
            if item.removed:
                continue
            if item.kind == 'group':
                out.append(regex[item.start:item.open_end] + '|'.join(text(inner) for inner in item.alternatives)
                           + ')' + item.quantifier)
            else:
                out.append(regex[item.start:item.end])
        return ''.join(out)
    return '|'.join(text(sequence) for sequence in sequences)


def unanchored(regex):
    """The regular expression without the anchors at the edges of its match."""
    sequences = parse(regex)
    if render_regex(regex, sequences) != regex:
        raise ValueError('the parser does not reproduce the regular expression')
    strip_edge(sequences, True)
    strip_edge(sequences, False)
    # An alternative left with nothing to consume would match everywhere: that is no longer the rule.
    if any(all(nullable(item) for item in sequence) for sequence in sequences):
        raise ValueError('removing the edge anchors leaves an alternative that matches the empty string')
    return render_regex(regex, sequences)


def toml_string(value):
    if "'''" in value or '\n' in value:
        raise ValueError('a value does not fit a TOML literal string')
    return "'''" + value + "'''"


def render(defaults, version, anchored=False, keep=ANCHORED):
    """The binary configuration; `anchored` writes it as it was before this transformation, and `keep=()` takes the
    anchors of every rule, ANCHORED too (a test's controls)."""
    lines = [
        '# SPDX-FileCopyrightText: 2026 Olivares AI',
        '# SPDX-License-Identifier: AGPL-3.0-only',
        '# Written by scripts/artifact-secrets-binary-rules.py from the default rules of gitleaks ' + version
        + ' (MIT); do not edit.',
        '# The rules for the printable runs of a compiled program (ELF, Mach-O, PE) that check-artifact-secrets.py',
        '# unpacks from a release artifact. Text and data members keep every default rule (artifact-secrets.toml).',
        '#',
        '# Every gitleaks default rule stays on, except the two that read a compiler\'s string pool as a credential:',
        '#   generic-api-key           a keyword such as "key" or "token" near any high-entropy run: two adjacent',
        '#                             literals of the standard library or a dependency match, and the match moves with',
        '#                             every Go or dependency release;',
        '#   sourcegraph-access-token  any bare 40-hex value (every Go program carries its commit as vcs.revision) once',
        '#                             the word sourcegraph is anywhere in the same file (github.com/sourcegraph/conc).',
        '# The prefixed Sourcegraph token and the distinct-prefix forms of the three anchored rules (hvs., sq0atp-,',
        '# LTAI5t) keep unanchored rules of their own below. A compiler packs string literals end to end',
        '# with no separator, so a token between two other literals has a word character on each side: every rule',
        '# whose match begins or ends on an anchor (\\b, \\B, ^, $, \\A, \\z, or a group offering one, such as the default',
        '# terminator) is overridden below by its ID without the anchors at the edges of its match, and keeps the rest',
        '# of the default rule. Three keep their anchors for their short/legacy forms, because without them each matches',
        '# what every compiled program carries (measured on the release binaries: Go type names, a go.sum hash, base64):',
        '#   ' + ', '.join(ANCHORED) + '.',
        '# No allowlist: what this file does not disable blocks, and a reviewed exception is an exact secret hash in',
        '# artifact-secrets-exemptions.json.',
        '[extend]',
        'useDefault = true',
        'disabledRules = [' + ', '.join(f'"{rule}"' for rule in DISABLED) + ']',
    ]
    for rule in OWN_RULES:
        lines += ['', '[[rules]]', f'id = "{rule["id"]}"', f'description = "{rule["description"]}"',
                  'regex = ' + toml_string(rule['regex'] if anchored else unanchored(rule['regex']))]
        if 'entropy' in rule:
            lines.append(f'entropy = {rule["entropy"]}')
        lines.append('keywords = [' + ', '.join(f'"{keyword}"' for keyword in rule['keywords']) + ']')
    overrides = overridden(defaults)
    if not keep:
        overrides.update({rule: unanchored(defaults[rule]['regex']) for rule in ANCHORED})
        overrides = dict(sorted(overrides.items()))
    if not anchored:
        lines += ['', f'# {len(overrides)} default rules without the anchors at the edges of their match.']
        for rule, regex in overrides.items():
            lines += ['', '[[rules]]', f'id = "{rule}"', 'regex = ' + toml_string(regex)]
    text = '\n'.join(lines) + '\n'
    parsed = tomllib.loads(text)
    expected = [unanchored(rule['regex']) if not anchored else rule['regex'] for rule in OWN_RULES]
    expected += list(overrides.values()) if not anchored else []
    if [rule['regex'] for rule in parsed['rules']] != expected:
        raise ValueError('the written configuration does not read back')
    return text


def overridden(defaults):
    """{id: regex without edge anchors} for every enabled default rule that has an anchor at an edge, but ANCHORED."""
    result = {}
    for rule in sorted(defaults):
        regex = defaults[rule]['regex']
        if rule in ANCHORED and unanchored(regex) == regex:
            raise ValueError(f'{rule} keeps anchors it does not have')
        if rule in DISABLED or rule in ANCHORED or regex is None:
            continue
        changed = unanchored(regex)
        if changed != regex:
            result[rule] = changed
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument('--check', action='store_true', help='exit 1 when the file is not what this script writes')
    mode.add_argument('--write', action='store_true', help='write the file')
    arguments = parser.parse_args()
    try:
        scanner = scanner_path()
        text = render(default_rules(scanner), scanner_version(scanner))
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        print(f'artifact-secrets-binary-rules: COULD NOT LOOK — {error}', file=sys.stderr)
        return 2
    if arguments.write:
        TARGET.write_text(text)
        return 0
    if TARGET.read_text() != text:
        print('artifact-secrets-binary-rules: scripts/artifact-secrets-binary.toml is not what the gitleaks on PATH '
              'gives; run scripts/artifact-secrets-binary-rules.py --write', file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())
