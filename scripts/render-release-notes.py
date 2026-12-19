#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Render one dated CHANGELOG section for release bodies and web consumers."""
import argparse
from datetime import date
import html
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
GITHUB_RELEASE_COMPACT_MAX_ENTRIES = 6
GITHUB_RELEASE_COMPACT_MAX_BYTES = 3 * 1024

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


def _section_title(h3: str) -> str:
    """Return the plain title text from a `### <Title>` heading."""
    return h3.removeprefix('### ').strip()


def _format_summary_label(title: str, shown: int, total: int) -> str:
    """Build plain-text `<summary>` content without links or em-dashes."""
    if total == 0:
        return title
    if shown == total:
        noun = 'change' if total == 1 else 'changes'
        return f'{title} ({total} {noun})'
    return f'{title} ({shown} of {total} changes shown; full list in CHANGELOG.md)'


def _format_table_count(shown: int, total: int) -> str:
    """Build a compact cell value for the Release at a Glance summary table."""
    if total == 0:
        return 'Notes'
    if shown == total:
        return str(total)
    return f'{shown} of {total} shown'


def _render_glance_table(subsections: list[tuple[str, list[str], list[str]]],
                         selected: list[list[str]]) -> str:
    """Render the Release at a Glance Markdown table for present `###` sections."""
    lines = [
        '### Release at a Glance',
        '',
        '| Section | Changes |',
        '| --- | --- |',
    ]
    total_all = 0
    shown_all = 0
    for idx, (h3, _sub_intro, entries) in enumerate(subsections):
        title = _section_title(h3).replace('|', '\\|')
        shown = len(selected[idx])
        total = len(entries)
        total_all += total
        shown_all += shown
        lines.append(f'| {title} | {_format_table_count(shown, total)} |')
    if len(subsections) > 1 and total_all > 0:
        lines.append(f'| **Total** | **{_format_table_count(shown_all, total_all)}** |')
    return '\n'.join(lines)


def _render_verification_footer(tag: str) -> str:
    """Render a collapsible Verification and Support footer with absolute links."""
    base = REPOSITORY_BLOB + tag + '/'
    return '\n'.join([
        '<details>',
        '<summary><strong>Verification and Support</strong></summary>',
        '',
        f'- **Full changelog:** [CHANGELOG.md]({base}CHANGELOG.md)',
        f'- **Installation and upgrades:** [INSTALL.md]({base}INSTALL.md)',
        f'- **Security advisories and verification:** [SECURITY.md]({base}SECURITY.md)',
        '- **Documentation:** [docs.olivares.ai](https://docs.olivares.ai/)',
        '',
        '</details>',
    ])


def _render_github_release(full_body: str, tag: str, release_date: str) -> str:
    """Render a GitHub Release body with executive summary, collapsible sections, and strict 115 KiB cap."""
    limit = SURFACE_LIMITS['github-release']
    header, opening, subsections = _split_top_sections(full_body)
    total_entries = sum(len(entries) for _, _, entries in subsections)
    collapsible = (
        total_entries > GITHUB_RELEASE_COMPACT_MAX_ENTRIES
        or len(full_body.encode('utf-8')) > GITHUB_RELEASE_COMPACT_MAX_BYTES
    )
    changelog_url = f'{REPOSITORY_BLOB}{tag}/CHANGELOG.md'
    meta_line = f'**Release date:** {release_date} | **Full changelog:** [CHANGELOG.md]({changelog_url})'
    opening_text = ''.join(opening).strip()
    footer = _render_verification_footer(tag)
    total_kib = (len(full_body.encode('utf-8')) + 1023) // 1024

    def render_section(h3: str, sub_intro: list[str], entries: list[str], chosen: list[str]) -> str:
        title = _section_title(h3)
        intro_block = '\n'.join(sub_intro).strip()
        shown = len(chosen)
        total = len(entries)
        inner_parts: list[str] = []
        if intro_block:
            inner_parts.append(intro_block)
        if chosen:
            inner_parts.append('\n'.join(chosen))
        if shown < total:
            inner_parts.append(
                f'*Showing {shown} of {total} changes in {title}. '
                f'See the complete list in [CHANGELOG.md]({changelog_url}).*'
            )
        if not collapsible:
            parts = [h3]
            parts.extend(inner_parts)
            return '\n\n'.join(parts)
        summary_text = html.escape(_format_summary_label(title, shown, total), quote=False)
        body_block = '\n\n'.join(inner_parts) if inner_parts else f'*See [CHANGELOG.md]({changelog_url}).*'
        return (
            f'<details>\n'
            f'<summary><strong>{summary_text}</strong></summary>\n\n'
            f'{body_block}\n\n'
            f'</details>'
        )

    def render_candidate(selected: list[list[str]]) -> str:
        any_truncated = any(
            len(selected[idx]) < len(entries)
            for idx, (_h3, _intro, entries) in enumerate(subsections)
        )
        parts: list[str] = [header, meta_line]
        if opening_text:
            parts.append(opening_text)
        if subsections:
            parts.append(_render_glance_table(subsections, selected))
        if any_truncated:
            parts.append(
                f'> Note: This release exceeds GitHub\'s release-body size limit ({total_kib} KiB total). '
                f'Every section is included below; see [CHANGELOG.md]({changelog_url}) for the complete record.'
            )
        for idx, (h3, sub_intro, entries) in enumerate(subsections):
            parts.append(render_section(h3, sub_intro, entries, selected[idx]))
        parts.append(footer)
        return '\n\n'.join(parts).rstrip('\n') + '\n'

    # Fast path: keep 100% of every entry when the full rendered release fits within 115 KiB.
    all_selected = [list(entries) for _, _, entries in subsections]
    complete = render_candidate(all_selected)
    if len(complete.encode('utf-8')) <= limit:
        return complete

    # Oversized release: keep every section and fill in balanced round-robin passes while preserving order.
    selected: list[list[str]] = [[] for _ in subsections]
    if len(render_candidate(selected).encode('utf-8')) <= limit:
        max_len = max((len(entries) for _, _, entries in subsections), default=0)
        exhausted = [False] * len(subsections)
        for depth in range(max_len):
            added_any = False
            for idx, (_h3, _intro, entries) in enumerate(subsections):
                if exhausted[idx] or depth >= len(entries):
                    continue
                selected[idx].append(entries[depth])
                if len(render_candidate(selected).encode('utf-8')) <= limit:
                    added_any = True
                else:
                    selected[idx].pop()
                    exhausted[idx] = True
            if not added_any:
                break
        candidate = render_candidate(selected)
        if len(candidate.encode('utf-8')) <= limit:
            return candidate

    # Extreme fallback if even empty sections + table exceed limit: retain leading subsections until budget fills.
    truncation_note = (
        f'> Note: This release exceeds GitHub\'s release-body size limit ({total_kib} KiB total). '
        f'See [CHANGELOG.md]({changelog_url}) for the complete record.'
    )
    kept_blocks: list[str] = [header, meta_line]
    if opening_text:
        trial_open = '\n\n'.join(kept_blocks + [opening_text, truncation_note, footer]).rstrip('\n') + '\n'
        if len(trial_open.encode('utf-8')) <= limit:
            kept_blocks.append(opening_text)
    kept_blocks.append(truncation_note)
    omitted_sections = 0
    for idx, (h3, sub_intro, entries) in enumerate(subsections):
        block = render_section(h3, sub_intro, entries, [])
        trial = '\n\n'.join(kept_blocks + [block, footer]).rstrip('\n') + '\n'
        if len(trial.encode('utf-8')) <= limit:
            kept_blocks.append(block)
        else:
            omitted_sections += len(subsections) - idx
            break
    if omitted_sections:
        noun = 'section' if omitted_sections == 1 else 'sections'
        omitted_note = f'*... {omitted_sections} more {noun} in [CHANGELOG.md]({changelog_url}).*'
        trial = '\n\n'.join(kept_blocks + [omitted_note, footer]).rstrip('\n') + '\n'
        if len(trial.encode('utf-8')) <= limit:
            kept_blocks.append(omitted_note)
    kept_blocks.append(footer)
    out = '\n\n'.join(kept_blocks).rstrip('\n') + '\n'
    if len(out.encode('utf-8')) > limit:
        return '\n\n'.join([header, meta_line, truncation_note, footer]).rstrip('\n') + '\n'
    return out


def release_notes(source: str, tag: str, publication_date: str | None = None,
                  surface: str = 'full') -> dict[str, str]:
    """Keep the curated Markdown intact; never fall back to commit history.

    Given a publication date, the section's heading must not be dated after it (UTC): a section
    cut on an earlier day still publishes when a release crosses midnight UTC, while a heading
    dated after the publication date is refused.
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
            if published is not None and dated > published:
                raise ValueError(f'the [{tag}] heading is dated {heading[2]}, after the publication date '
                                 f'{publication_date} (UTC): change the heading to ## [{tag}] - {publication_date}')
            end = headings[position + 1] if position + 1 < len(headings) else len(lines)
            if not ''.join(lines[start + 1:end]).strip():
                raise ValueError(f'empty CHANGELOG section for {tag}')
            full_body = ''.join(lines[start:end]).rstrip('\n') + '\n'
            if surface == 'github-release':
                full_body = _absolute_repository_links(full_body, tag)
                rendered_body = _render_github_release(full_body, tag, heading[2])
            else:
                rendered_body = _project_bounded_notes(full_body, tag, surface)
            matches.append({'version': tag, 'date': heading[2], 'body': rendered_body})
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
