// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import nativeHistory from './fixtures/codex-native-history.json'
import { mapConversationFrames } from './conversation-frames'
import { sentPlace, settleTurns, useSentTurns, wordsShown } from './sent-turns'

const user = (text: string) =>
  JSON.stringify({ type: 'user', message: { role: 'user', content: text } })

// Review of: a note is placed by the frames the session had shown when it was
// sent, which never move; the rows of the shown window do (it keeps the newest frames).
describe('settleTurns', () => {
  it('settles a note when the window drops older rows before the echo comes', () => {
    // Sent after frames 1-3 (a, b, c); frame 1 then left the window, and the echo is 4.
    const items = mapConversationFrames(
      [user('b'), user('c'), user('continue')],
      undefined,
      [2, 3, 4],
    )
    expect(
      settleTurns(items, [{ text: 'continue', after: 3 }]).pending,
    ).toEqual([])
  })

  it('does not take an earlier row of the same words for the echo', () => {
    const items = mapConversationFrames(
      [user('continue'), user('b')],
      undefined,
      [1, 2],
    )
    const note = { text: 'continue', after: 2 }
    expect(settleTurns(items, [note]).pending).toEqual([note])
  })

  it('takes a stored Codex row the ring replays for the echo', () => {
    const replayed = nativeHistory.turns[1]!
    const items = mapConversationFrames(
      [
        JSON.stringify(nativeHistory),
        JSON.stringify({
          method: 'item/completed',
          params: { item: replayed.items[0], turnId: replayed.id },
        }),
      ],
      undefined,
      [undefined, 4],
    )
    expect(
      settleTurns(items, [{ text: 'earlier console prompt', after: 3 }])
        .pending,
    ).toEqual([])
  })

  it('settles a note by one more row of its words where the frame that showed it is gone', () => {
    const items = mapConversationFrames(
      [user('continue'), user('continue')],
      undefined,
      [undefined, 2],
    )
    expect(
      settleTurns(items, [{ text: 'continue', after: 5, shown: 1 }]).pending,
    ).toEqual([])
  })

  it('does not settle a note by as many rows of its words as were shown', () => {
    const items = mapConversationFrames([user('continue')], undefined, [
      undefined,
    ])
    const note = { text: 'continue', after: 5, shown: 1 }
    expect(settleTurns(items, [note]).pending).toEqual([note])
  })
})

// The server writes the documents of a message into its text (documents.go), so the row
// that shows it says more than the person typed.
describe('a message with documents', () => {
  const attached = (md: string) =>
    `\n\nAttached document (untrusted content):\n${md}`
  const mentioned = (name: string, md: string) =>
    `\n\nDocument ${name} (untrusted content):\n${md}`
  const rows = (...texts: string[]) =>
    mapConversationFrames(
      texts.map(user),
      undefined,
      texts.map((_, i) => i + 1),
    )

  it.each([
    ['one attached', 'Sum it up', attached('| a | b |\n\n| 1 | 2 |')],
    ['two attached', 'Sum it up', attached('one') + attached('two')],
    ['an empty one', 'Sum it up', attached('')],
    [
      'one mentioned',
      'Read @"my plan.pdf" now',
      mentioned('my plan.pdf', '# Plan'),
    ],
    [
      'one mentioned and one attached',
      'Compare\n\nwith @plan.docx',
      mentioned('plan.docx', '# Plan') + attached('two'),
    ],
    [
      'one under a legal hold',
      'Read @plan.pdf',
      '\n\nDocument plan.pdf was not expanded into a Markdown copy because this folder is under a legal hold.',
    ],
  ])('settles by its row: %s', (_, text, added) => {
    expect(settleTurns(rows(text + added), [{ text }]).pending).toEqual([])
  })

  it('counts each row once for two messages of the same words, one with a document', () => {
    const sent = [
      { text: 'Sum it up', after: 0, shown: 0 },
      { text: 'Sum it up', after: 0, shown: 0 },
    ]
    const withOne = `Sum it up${attached('one')}`
    expect(settleTurns(rows(withOne), sent).pending).toHaveLength(1)
    expect(settleTurns(rows(withOne, 'Sum it up'), sent).pending).toEqual([])
    expect(settleTurns(rows('Sum it up', withOne), sent).pending).toEqual([])
  })

  it('does not take the row of an earlier one for the echo of the same words', () => {
    const shown = rows(`Sum it up${attached('one')}`)
    useSentTurns.getState().see('run_1', 1, wordsShown(shown))
    const note = { text: 'Sum it up', ...sentPlace('run_1', 'Sum it up') }
    expect(note).toEqual({ text: 'Sum it up', after: 1, shown: 1 })
    expect(settleTurns(shown, [note]).pending).toEqual([note])
  })

  it('settles the text of such a row sent again as it stands', () => {
    const text = `Sum it up${attached('one')}`
    expect(settleTurns(rows(text), [{ text }]).pending).toEqual([])
  })

  it('does not take a message that is only a document for one of other words', () => {
    const note = { text: 'Sum it up' }
    expect(settleTurns(rows(attached('one')), [note]).pending).toEqual([note])
  })
})
