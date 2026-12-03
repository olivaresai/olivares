// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A LONG THREAD STAYS LIGHT: with hundreds of turns in the conversation, the whole document holds
// fewer than 3,000 elements and a keystroke in the composer costs the page's main thread less than one
// frame (16.7 ms at 60 Hz) of CPU time: its handlers, React, style and layout. CPU time, not wall
// time: it does not grow with the time a busy host keeps the browser waiting. Measured against a live
// seeded engine whose session restores the tool's own 600-turn transcript. Run through
// scripts/e2e-session-conversation.sh with
// E2E_MESSAGES_FIXTURE=1 E2E_SPECS=e2e/session-long-thread-budget.spec.ts.
//
// The measure is proved not to be vacuous on every run: the second test plants a thread that breaks
// both bounds (3,000 more elements and a keystroke that holds the main thread 30 ms) and requires the
// measure to see both. E2E_LONG_THREAD_PLANTED=1 plants the same break before the first test measures,
// which must then fail: the red a broken console gives.
import { expect, test, type Page } from '@playwright/test'
import { signInFixture } from './fixture-sign-in'
import { FRAME_MS, typingCost } from './main-thread-cpu'

const demoTenant = process.env.DEMO_TENANT ?? ''
const runRef = process.env.E2E_CAPTURE_RUN_REF ?? ''

/** The row's budgets. */
const MAX_ELEMENTS = 3000
const KEY_DELAY_MS = 40
const TYPED = 'a long thread keeps every keystroke within one frame'
/** Turns the row measures after; the fixture seeds 600. */
const TURNS = 300
const planted = process.env.E2E_LONG_THREAD_PLANTED === '1'

/** A thread that breaks both bounds: more elements than the budget, and a keystroke that takes 30 ms. */
async function plantBreak(page: Page) {
  await page.evaluate((count) => {
    const box = document.createElement('div')
    box.hidden = true
    for (let i = 0; i < count; i++)
      box.appendChild(document.createElement('span'))
    document.body.appendChild(box)
    document.addEventListener(
      'keydown',
      () => {
        const until = performance.now() + 30
        while (performance.now() < until) {
          // hold the main thread, as a slow handler would
        }
      },
      true,
    )
  }, MAX_ELEMENTS)
}

async function openLongThread(page: Page) {
  await page.context().addInitScript(() => {
    window.localStorage.setItem('olivares.theme', 'light')
    window.localStorage.setItem('olivares.lang', 'en')
  })
  await signInFixture(
    page,
    { email: 'demo@olivares.local', password: 'olivares-demo-estate' },
    20_000,
  )
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.goto(`/sessions?session=run:${runRef}&pane=narrative`)
  // The newest turn of the restored transcript is on screen: the whole thread is loaded.
  await expect(
    page
      .getByTestId('session-conversation')
      .getByText('answer 600', { exact: true }),
  ).toBeVisible({ timeout: 60_000 })
  const turn = page.getByTestId('launcher-input')
  await expect(turn).toBeEnabled({ timeout: 15_000 })
  return turn
}

/**
 * The two numbers of the row: the elements of the whole document, and the main-thread CPU time a
 * keystroke in the composer costs (its handlers, React, style and layout), averaged over the typed
 * text after the same time of idle has been taken off (the console's own polling).
 */
async function measure(page: Page) {
  const elements = await page.evaluate(
    () => document.getElementsByTagName('*').length,
  )
  const cost = await typingCost(
    page,
    page.getByTestId('launcher-input'),
    TYPED,
    KEY_DELAY_MS,
  )
  return { elements, ...cost }
}

test('a thread of hundreds of turns keeps the DOM small and typing within a frame', async ({
  page,
}, info) => {
  test.skip(
    !demoTenant || !runRef,
    'run through scripts/e2e-session-conversation.sh with E2E_MESSAGES_FIXTURE=1',
  )
  test.setTimeout(240_000)
  await openLongThread(page)
  if (planted) await plantBreak(page)
  const { elements, perKey, typingMs, idleMs } = await measure(page)
  info.annotations.push({
    type: 'measure',
    description: `${elements} elements in the document; ${perKey.toFixed(1)} ms of CPU per keystroke (typing ${typingMs} ms, idle ${idleMs} ms, ${TYPED.length} keystrokes)`,
  })
  expect(
    elements,
    `elements in the document after ${TURNS}+ turns`,
  ).toBeLessThan(MAX_ELEMENTS)
  expect(
    typingMs,
    'main-thread CPU time measured while typing, ms',
  ).toBeGreaterThan(0)
  expect(
    perKey,
    'main-thread CPU time of a keystroke in the composer, ms',
  ).toBeLessThan(FRAME_MS)
  await expect(page.getByText('This view crashed')).toHaveCount(0)
})

test('the measure sees a thread that breaks the bound', async ({ page }) => {
  test.skip(
    !demoTenant || !runRef,
    'run through scripts/e2e-session-conversation.sh with E2E_MESSAGES_FIXTURE=1',
  )
  test.setTimeout(240_000)
  await openLongThread(page)
  await plantBreak(page)
  const { elements, perKey } = await measure(page)
  expect(elements, 'the planted elements are counted').toBeGreaterThanOrEqual(
    MAX_ELEMENTS,
  )
  expect(
    perKey,
    'the planted slow keystroke is counted, ms',
  ).toBeGreaterThanOrEqual(FRAME_MS)
})
