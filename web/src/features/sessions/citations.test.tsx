// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { clearSessionDrafts, sessionDraftKey } from '@/lib/session-drafts'
import {
  addDraftCitation,
  buildAssistantCitation,
  citedPlainText,
  clearDraftCitations,
  parseAssistantCitations,
  readDraftCitations,
  removeDraftCitation,
  serializeCitations,
} from './citations'
import { CitedMessageText, ComposerCitationTray } from './citation-chips'
import './i18n'

const KEY = sessionDraftKey(
  'tnt-demo',
  { kind: 'user', actor: 'user:alice', user_id: 'alice' },
  'run_1',
)!

beforeEach(() => {
  clearSessionDrafts()
  sessionStorage.clear()
})

describe('structured assistant citations', () => {
  it('builds a v1 citation with exact offsets, prefix, and suffix', () => {
    const full =
      'First sentence here. Important invariant to keep. Trailing context.'
    const cited = buildAssistantCitation('msg_42', full, 'Important invariant')
    expect(cited).toEqual({
      version: 1,
      messageId: 'msg_42',
      text: 'Important invariant',
      start: 21,
      end: 40,
      prefix: 'First sentence here. ',
      suffix: ' to keep. Trailing context.',
    })
  })

  it('serializes multiple citations with [assistant-quote-N] markers and parses them back cleanly', () => {
    const c1 = buildAssistantCitation('m1', 'Alpha beta gamma', 'Alpha beta')
    const c2 = buildAssistantCitation('m2', 'Delta epsilon zeta', 'epsilon')
    const wire = serializeCitations('Please compare these two points.', [
      { id: 'local-1', citation: c1 },
      { id: 'local-2', citation: c2 },
    ])
    expect(wire).toContain('[assistant-quote-1] [assistant-quote-2]')
    expect(wire).toContain('<assistant_citations>')
    expect(wire).toContain('</assistant_citations>')

    const parsed = parseAssistantCitations(wire)
    expect(parsed.hasCitations).toBe(true)
    expect(parsed.citations).toHaveLength(2)
    expect(parsed.citations[0]!.id).toBe('assistant-quote-1')
    expect(parsed.citations[0]!.citation).toEqual(c1)
    expect(parsed.citations[1]!.id).toBe('assistant-quote-2')
    expect(parsed.citations[1]!.citation).toEqual(c2)
    expect(parsed.leadingCitations).toHaveLength(2)
    expect(parsed.bodySegments).toEqual([
      { kind: 'text', value: 'Please compare these two points.' },
    ])
    expect(citedPlainText(wire)).not.toContain('<assistant_citations>')
    expect(citedPlainText(wire)).toContain('Please compare these two points.')
  })

  it('respects inline marker placement without duplicating markers', () => {
    const c1 = buildAssistantCitation(
      'm1',
      'Keep strict isolation.',
      'strict isolation',
    )
    const wire = serializeCitations(
      'Why does [assistant-quote-1] matter here?',
      [{ id: 'local-1', citation: c1 }],
    )
    expect(wire.match(/\[assistant-quote-1\]/g)).toHaveLength(1)
    const parsed = parseAssistantCitations(wire)
    expect(parsed.leadingCitations).toHaveLength(0)
    expect(parsed.bodySegments).toEqual([
      { kind: 'text', value: 'Why does ' },
      { kind: 'citation', id: 'assistant-quote-1', citation: c1 },
      { kind: 'text', value: ' matter here?' },
    ])
  })

  it('stores, deduplicates, removes, and sweeps per-draft citations', () => {
    const c1 = buildAssistantCitation('m1', 'One two three', 'One')
    const c2 = buildAssistantCitation('m1', 'One two three', 'three')
    addDraftCitation(KEY, c1)
    addDraftCitation(KEY, c1) // duplicate ignored
    addDraftCitation(KEY, c2)
    const list = readDraftCitations(KEY)
    expect(list).toHaveLength(2)
    expect(list.map((e) => e.citation.text)).toEqual(['One', 'three'])

    removeDraftCitation(KEY, list[0]!.id)
    expect(readDraftCitations(KEY).map((e) => e.citation.text)).toEqual([
      'three',
    ])

    clearDraftCitations(KEY)
    expect(readDraftCitations(KEY)).toHaveLength(0)
  })

  it('renders removable chips in ComposerCitationTray and clean chips in CitedMessageText', async () => {
    const user = userEvent.setup()
    const onRemove = vi.fn()
    const c1 = buildAssistantCitation(
      'm1',
      'Context before. Core finding. Context after.',
      'Core finding.',
    )
    render(
      <ComposerCitationTray
        citations={[{ id: 'c1', citation: c1 }]}
        onRemove={onRemove}
      />,
    )
    expect(screen.getByTestId('composer-citation-chip')).toHaveTextContent(
      '“Core finding.”',
    )
    await user.click(screen.getByRole('button', { name: 'Remove citation 1' }))
    expect(onRemove).toHaveBeenCalledWith('c1')

    const wire = serializeCitations('Expand on this.', [
      { id: 'c1', citation: c1 },
    ])
    const { container } = render(<CitedMessageText text={wire} />)
    expect(screen.getByTestId('message-citation-chip')).toHaveTextContent(
      '“Core finding.”',
    )
    expect(container.textContent).toContain('Expand on this.')
    expect(container.textContent).not.toContain('<assistant_citations>')
  })

  it.each([
    'Attached document (untrusted content):\n| a | b |',
    'Document plan.pdf (untrusted content):\n# Plan',
    'Document plan.pdf was not expanded into a Markdown copy because this folder is under a legal hold.',
  ])('reads the quotes of a message the server wrote after: %s', (added) => {
    const quote = buildAssistantCitation('m1', 'Alpha beta gamma', 'Alpha beta')
    const wire = serializeCitations('Compare it', [
      { id: 'local-1', citation: quote },
    ])
    const { container } = render(
      <CitedMessageText text={`${wire}\n\n${added}`} />,
    )
    expect(screen.getByTestId('message-citation-chip')).toHaveTextContent(
      '“Alpha beta”',
    )
    expect(container.textContent).not.toContain('assistant_citations')
    // The rest of the message is shown and copied as before.
    expect(container.textContent).toContain(`Compare it\n\n${added}`)
    expect(citedPlainText(`${wire}\n\n${added}`)).toBe(
      `“Alpha beta”\n\nCompare it\n\n${added}`,
    )
  })
  it('reads the quotes after the text of a document the person left in an edited message', () => {
    const quote = buildAssistantCitation('m1', 'Alpha beta gamma', 'Alpha beta')
    const text =
      'Compare it\n\nAttached document (untrusted content):\n| a | b |'
    const wire = serializeCitations(text, [{ id: 'local-1', citation: quote }])
    expect(citedPlainText(wire)).toBe(`“Alpha beta”\n\n${text}`)
  })
})
