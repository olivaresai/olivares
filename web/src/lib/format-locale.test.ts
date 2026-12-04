// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import i18n from './i18n'
import { formatDateTime, formatTurnCost } from './format'

// A language switch fetches that language's dictionaries, which these formats do not use.
// Each answers one word of its own, so the file reads nothing from the tree
// (src/test/disk-reads.ts) and the language still holds a translation: i18next resolves a
// language that holds none to English, and the formats follow the resolved language. The
// edition folders' navigation labels cannot be that word: the Community export holds none.
const online = globalThis.fetch
beforeEach(() => {
  vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
    if (!/\/(i18n|locales)\//.test(String(input))) return online(input, init)
    return Promise.resolve(new Response('{"probe":"word"}'))
  })
})
afterEach(async () => {
  await i18n.changeLanguage('en')
  vi.restoreAllMocks()
})
it('updates dates and turn costs when the chosen language changes', async () => {
  const date = '2026-11-14T13:25:00Z'
  await i18n.changeLanguage('de')
  const germanDate = formatDateTime(date)
  expect(formatTurnCost(1.23)).toBe(
    new Intl.NumberFormat('de', { style: 'currency', currency: 'USD' }).format(
      1.23,
    ),
  )
  await i18n.changeLanguage('ja')
  expect(formatDateTime(date)).not.toBe(germanDate)
  expect(formatTurnCost(1.23)).toBe(
    new Intl.NumberFormat('ja', { style: 'currency', currency: 'USD' }).format(
      1.23,
    ),
  )
  expect(formatTurnCost(0.001)).toBe(
    '<' +
      new Intl.NumberFormat('ja', {
        style: 'currency',
        currency: 'USD',
      }).format(0.01),
  )
})
