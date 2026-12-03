#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Render one dated CHANGELOG section for release bodies and web consumers."""
import argparse
from datetime import date, timedelta
import json
from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parents[1]


# AI attribution never reaches a published surface (charter B7); the same rule is the «ai-attribution» metadata row of
# scripts/export-scrub/testdata/private-reference-rules.json, which export-release.py applies to the sync message.
ATTRIBUTION = re.compile(r'\bco-authored-by\s*:|\bgenerated (?:with|by)\s+\[?(?:claude|codex|copilot|chatgpt|gpt-?\d'
                         r'|gemini|cursor|an? (?:ai|llm)\b)|\U0001F916', re.I)


SURFACE_LIMITS = {
    'github-pr': 60 * 1024,
    'github-release': 115 * 1024,
}

# A GitHub release body resolves a relative link against the release page, not the repository, so
# `[Editions](docs/editions.md)` there is a 404. On that surface such a link names the file at the tag.
# The github-pr body stays the section's own text: export-release.py compares a small section byte for byte.
REPOSITORY_BLOB = 'https://github.com/olivaresai/olivares/blob/'
_INLINE_LINK = re.compile(r'(\]\()([^)\s]+)(\))')
_REFERENCE_LINK = re.compile(r'^( {0,3}\[[^\]]+\]:[ \t]+)(\S+)', re.M)
_NOT_RELATIVE = re.compile(r'[A-Za-z][A-Za-z0-9+.-]*:|[#/<]')


def _absolute_repository_links(body: str, tag: str) -> str:
    """Point every repository-relative Markdown link outside code fences at the file in the tagged tree."""
    def absolute(target: str) -> str:
        if _NOT_RELATIVE.match(target):
            return target
        return REPOSITORY_BLOB + tag + '/' + target.removeprefix('./')

    out: list[str] = []
    fence: str | None = None
    for line in body.splitlines(keepends=True):
        marker = re.match(r'^ {0,3}(`{3,}|~{3,})', line)
        if marker:
            run = marker[1]
            if fence is None:
                fence = run
            elif run[0] == fence[0] and len(run) >= len(fence) and not line[marker.end():].strip():
                fence = None
        elif fence is None:
            line = _INLINE_LINK.sub(lambda m: m[1] + absolute(m[2]) + m[3], line)
            line = _REFERENCE_LINK.sub(lambda m: m[1] + absolute(m[2]), line)
        out.append(line)
    return ''.join(out)


def _parse_subsection_entries(body_lines: list[str]) -> tuple[list[str], list[str]]:
    """Split a subsection body into leading non-list prose paragraphs and whole top-level bullets."""
    intro: list[str] = []
    entries: list[str] = []
    current_entry: list[str] = []
    fence: str | None = None

    for line in body_lines:
        marker = re.match(r'^ {0,3}(`{3,}|~{3,})', line)
        if marker:
            run = marker[1]
            if fence is None:
                fence = run
            elif run[0] == fence[0] and len(run) >= len(fence) and not line[marker.end():].strip():
                fence = None
        if fence is None and line.startswith('- '):
            if current_entry:
                entries.append(''.join(current_entry).strip('\n'))
                current_entry = []
            current_entry.append(line)
        elif current_entry:
            current_entry.append(line)
        else:
            intro.append(line)
    if current_entry:
        entries.append(''.join(current_entry).strip('\n'))
    return [line.rstrip('\n') for line in intro if line.strip() or not entries], entries


def _split_top_sections(body: str) -> tuple[str, list[str], list[tuple[str, list[str], list[str]]]]:
    """Parse `## [...]` heading, opening intro lines, and ordered `### Subsection` blocks."""
    lines = body.splitlines(keepends=True)
    header = lines[0].rstrip('\n')
    opening: list[str] = []
    subsections: list[tuple[str, list[str]]] = []
    current_h3: str | None = None
    buf: list[str] = []
    fence: str | None = None
    for line in lines[1:]:
        marker = re.match(r'^ {0,3}(`{3,}|~{3,})', line)
        if marker:
            run = marker[1]
            if fence is None:
                fence = run
            elif run[0] == fence[0] and len(run) >= len(fence) and not line[marker.end():].strip():
                fence = None
        if fence is None and line.startswith('### '):
            if current_h3 is not None:
                subsections.append((current_h3, buf))
            else:
                opening = buf
            current_h3 = line.rstrip('\n')
            buf = []
        else:
            buf.append(line)
    if current_h3 is not None:
        subsections.append((current_h3, buf))
    else:
        opening = buf
    parsed = [(h3, *_parse_subsection_entries(sub_lines)) for h3, sub_lines in subsections]
    return header, opening, parsed


def _project_bounded_notes(full_body: str, tag: str, surface: str) -> str:
    """Project a large curated section onto a GitHub-bounded surface without cutting mid-entry or fence."""
    limit = SURFACE_LIMITS.get(surface)
    if limit is None or len(full_body.encode('utf-8')) <= limit:
        return full_body

    header, opening, subsections = _split_top_sections(full_body)
    total_kib = (len(full_body.encode('utf-8')) + 1023) // 1024
    footer = (
        f'> Summary view for `{surface}` ({total_kib} KiB total across '
        f'{len(subsections)} section(s)): see `CHANGELOG.md` under `## [{tag}]` for the complete curated record.\n'
    )
    opening_text = ''.join(opening).strip()

    # Keep the heading, optional opening paragraph, and every subsection heading with a round-robin slice
    # of complete bullets so every thematic area remains visible within GitHub's body cap.
    selected: list[list[str]] = [[] for _ in subsections]

    def render_candidate() -> str:
        parts: list[str] = [header]
        if opening_text:
            parts.append(opening_text)
        for idx, (h3, sub_intro, entries) in enumerate(subsections):
            sub_parts: list[str] = [h3]
            intro_block = '\n'.join(sub_intro).strip()
            if intro_block:
                sub_parts.append(intro_block)
            if selected[idx]:
                sub_parts.append('\n'.join(selected[idx]))
            omitted = len(entries) - len(selected[idx])
            if omitted > 0:
                noun = 'entry' if omitted == 1 else 'entries'
                sub_parts.append(f'- *... {omitted} more {noun} in `CHANGELOG.md` under `{h3}`.*')
            parts.append('\n\n'.join(sub_parts))
        parts.append(footer.rstrip('\n'))
        return '\n\n'.join(parts).rstrip('\n') + '\n'

    # Greedily add complete entries in balanced passes across subsections while fitting inside limit.
    if len(render_candidate().encode('utf-8')) <= limit:
        max_len = max((len(entries) for _, _, entries in subsections), default=0)
        for depth in range(max_len):
            added_any = False
            for idx, (_, _, entries) in enumerate(subsections):
                if depth >= len(entries):
                    continue
                selected[idx].append(entries[depth])
                if len(render_candidate().encode('utf-8')) <= limit:
                    added_any = True
                else:
                    selected[idx].pop()
            if not added_any:
                break
        candidate = render_candidate()
        if len(candidate.encode('utf-8')) <= limit:
            return candidate

    # Fallback if even empty headings + intros exceed limit: retain leading subsections until budget fills.
    kept_blocks: list[str] = [header]
    if opening_text:
        kept_blocks.append(opening_text)
    omitted_sections = 0
    for idx, (h3, sub_intro, entries) in enumerate(subsections):
        block = h3
        intro_block = '\n'.join(sub_intro).strip()
        if intro_block:
            block += '\n\n' + intro_block
        if entries:
            block += f'\n\n- *{len(entries)} entry/entries in `CHANGELOG.md`.*'
        trial = '\n\n'.join(kept_blocks + [block, footer.rstrip('\n')]).rstrip('\n') + '\n'
        if len(trial.encode('utf-8')) <= limit:
            kept_blocks.append(block)
        else:
            omitted_sections += len(subsections) - idx
            break
    if omitted_sections:
        kept_blocks.append(f'- *... {omitted_sections} more section(s) in `CHANGELOG.md`.*')
    kept_blocks.append(footer.rstrip('\n'))
    out = '\n\n'.join(kept_blocks).rstrip('\n') + '\n'
    if len(out.encode('utf-8')) > limit:
        return (header + '\n\n' + footer).rstrip('\n') + '\n'
    return out


def release_notes(source: str, tag: str, publication_date: str | None = None,
                  surface: str = 'full') -> dict[str, str]:
    """Keep the curated Markdown intact; never fall back to commit history.

    Given a publication date, the section's heading must carry that date or the day before it
    (UTC): a tag made late on the heading's day and the release run it starts after midnight still
    publish, and a section cut on any earlier day is re-dated before the tag. A heading dated after
    the publication date is refused.
    """
    if surface != 'full' and surface not in SURFACE_LIMITS:
        raise ValueError(f'unknown release notes surface {surface!r}')
    published = None
    if publication_date is not None:
        try:
            if not re.fullmatch(r'\d{4}-\d{2}-\d{2}', publication_date):
                raise ValueError
            published = date.fromisoformat(publication_date)
        except ValueError:
            raise ValueError(f'publication date {publication_date!r} is not a YYYY-MM-DD date') from None
    if not re.fullmatch(r'(?:0\.[1-9][0-9]*|(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))', tag):
        raise ValueError(f'expected a release tag, got {tag!r}')
    lines = source.splitlines(keepends=True)
    headings = []
    fence = None
    for index, line in enumerate(lines):
        marker = re.match(r'^ {0,3}(`{3,}|~{3,})', line)
        if marker:
            run = marker[1]
            if fence is None:
                fence = run
            elif run[0] == fence[0] and len(run) >= len(fence) and not line[marker.end():].strip():
                fence = None
        elif fence is None and line.startswith('## '):
            headings.append(index)
    matches = []
    for position, start in enumerate(headings):
        heading = re.fullmatch(r'## \[([^\]]+)\] - (\d{4}-\d{2}-\d{2})\s*', lines[start])
        if heading and heading[1] == tag:
            dated = date.fromisoformat(heading[2])
            if published is not None and dated not in (published, published - timedelta(days=1)):
                raise ValueError(f'the [{tag}] heading is dated {heading[2]} but the publication date {publication_date} '
                                 f'accepts a heading dated {publication_date} or {published - timedelta(days=1)} '
                                 f'(the tag day or the day before, UTC): change the heading to ## [{tag}] - {publication_date}')
            end = headings[position + 1] if position + 1 < len(headings) else len(lines)
            if not ''.join(lines[start + 1:end]).strip():
                raise ValueError(f'empty CHANGELOG section for {tag}')
            full_body = ''.join(lines[start:end]).rstrip('\n') + '\n'
            if surface == 'github-release':
                full_body = _absolute_repository_links(full_body, tag)
            matches.append({'version': tag, 'date': heading[2],
                            'body': _project_bounded_notes(full_body, tag, surface)})
    if len(matches) != 1:
        raise ValueError(f'expected one dated CHANGELOG section for {tag}; found {len(matches)}')
    for number, line in enumerate(matches[0]['body'].splitlines(), 1):
        if ATTRIBUTION.search(line):
            raise ValueError(f'AI attribution in the CHANGELOG section for {tag}, line {number} of the section')
    return matches[0]


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('tag', help='exact MAJOR.MINOR.PATCH (or historical 0.x) release tag')
    parser.add_argument('--changelog', type=Path, default=ROOT / 'CHANGELOG.md')
    parser.add_argument('--publication-date', metavar='YYYY-MM-DD',
                        help='fail unless the section heading carries this date (the tag date at a release)')
    parser.add_argument('--surface', choices=('full', 'github-pr', 'github-release'), default='full',
                        help='target publication surface; full keeps complete CHANGELOG text, while GitHub surfaces stay bounded')
    parser.add_argument('--format', choices=('markdown', 'json'), default='markdown',
                        help='JSON carries version, date and the same Markdown body for web consumers')
    args = parser.parse_args()
    try:
        notes = release_notes(args.changelog.read_text(encoding='utf-8'), args.tag, args.publication_date, args.surface)
    except (OSError, UnicodeError, ValueError) as error:
        print(f'release notes: {error}', file=sys.stderr)
        return 1
    print(json.dumps(notes, ensure_ascii=False) if args.format == 'json' else notes['body'],
          end='\n' if args.format == 'json' else '')
    return 0


if __name__ == '__main__':
    sys.exit(main())
