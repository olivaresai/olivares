// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A form over one stored thing that more than one person edits: whose text stays, when the
// newer version is said, and that a save never replaces a version nobody was told of.
import { act, renderHook } from '@testing-library/react'
import { useState } from 'react'
import { expect, it, vi } from 'vitest'
import { useHeldVersion } from './use-held-version'

interface Stored {
  version: number
  text: string
}

function open(first: Stored) {
  const server = { now: first }
  const reread = vi.fn()
  const view = renderHook(
    ({ latest, owner }: { latest: Stored; owner?: string }) => {
      const [text, setText] = useState(latest.text)
      const held = useHeldVersion({
        latest,
        versionOf: (stored) => String(stored.version),
        draft: text,
        draftOf: (stored) => stored.text,
        fill: (stored) => setText(stored.text),
        stored: async () => String(server.now.version),
        reread,
        owner,
      })
      return { text, setText, held }
    },
    { initialProps: { latest: first } as { latest: Stored; owner?: string } },
  )
  return {
    server,
    reread,
    form: () => view.result.current,
    type: (text: string) => act(() => view.result.current.setText(text)),
    /** The page reads what is stored now. */
    read: (owner?: string) => view.rerender({ latest: server.now, owner }),
  }
}

it('follows the stored version while the person changed nothing', () => {
  const page = open({ version: 1, text: 'one' })
  page.server.now = { version: 2, text: 'two' }
  page.read()
  expect(page.form().text).toBe('two')
  expect(page.form().held.newer).toBe(false)
})

it('keeps changed text, says a newer version exists, and loads it when asked', () => {
  const page = open({ version: 1, text: 'one' })
  page.type('mine')
  page.server.now = { version: 2, text: 'two' }
  page.read()
  expect(page.form().text).toBe('mine')
  expect(page.form().held.newer).toBe(true)
  act(() => page.form().held.load())
  expect(page.form().text).toBe('two')
  expect(page.form().held.newer).toBe(false)
})

it('refuses a save over a version the person was not told of, and takes it once they were', async () => {
  const page = open({ version: 1, text: 'one' })
  page.type('mine')
  const pressed = page.form().held.now
  page.server.now = { version: 2, text: 'two' }
  const refusal: unknown = await page
    .form()
    .held.check(pressed, null)
    .catch((error: unknown) => error)
  expect(page.form().held.refused(refusal)).toBe(true)
  expect(page.reread).toHaveBeenCalledOnce()
  expect(page.form().held.refused(new Error('other'))).toBe(false)
  page.read()
  await expect(
    page.form().held.check(page.form().held.now, null),
  ).resolves.toBeUndefined()
})

it('takes the person’s own save as the server wrote it, and says nothing', () => {
  const page = open({ version: 1, text: 'one' })
  page.type('mine ')
  const pressed = page.form().held.now
  page.server.now = { version: 2, text: 'mine' }
  page.read()
  act(() => page.form().held.saved(pressed, '2'))
  expect(page.form().text).toBe('mine')
  expect(page.form().held.newer).toBe(false)
  expect(page.form().held.changed).toBe(false)
})

it('keeps what was typed while the person’s own save was sent, and says nothing', () => {
  const page = open({ version: 1, text: 'one' })
  page.type('mine')
  const pressed = page.form().held.now
  page.type('mine, and more')
  page.server.now = { version: 2, text: 'mine' }
  page.read()
  act(() => page.form().held.saved(pressed, '2'))
  expect(page.form().text).toBe('mine, and more')
  expect(page.form().held.newer).toBe(false)
  expect(page.form().held.changed).toBe(true)
})

it('shows the stored text again when a save left it as it was', () => {
  const page = open({ version: 1, text: 'one' })
  page.type('mine')
  const pressed = page.form().held.now
  act(() => page.form().held.saved(pressed, '1'))
  expect(page.form().text).toBe('one')
})

it("opens another organization's value as stored, and takes no save of the first for its own", async () => {
  const page = open({ version: 1, text: 'one' })
  page.read('first')
  page.type('typed for the first')
  const pressed = page.form().held.now
  page.server.now = { version: 7, text: 'of the second' }
  page.read('second')
  expect(page.form().text).toBe('of the second')
  expect(page.form().held.newer).toBe(false)

  // The save of the first ends now. A version of the second with the same number is still news.
  act(() => page.form().held.saved(pressed, '8'))
  const mine = page.form().held.now
  page.server.now = { version: 8, text: 'somebody of the second' }
  await expect(page.form().held.check(mine, 'second')).rejects.toThrow()
})
