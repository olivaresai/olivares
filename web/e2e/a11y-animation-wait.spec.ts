// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, test } from '@playwright/test'
import { waitForAnimations } from '../e2e-visual/at-espera'

test('a stationary scroll timeline is measurable', async ({ page }) => {
  await page.setContent(`<style>
    #scroller { height: 100px; overflow: auto; }
    #content { height: 1000px; animation: progress linear both; animation-timeline: scroll(nearest); }
    @keyframes progress { to { opacity: .5; } }
  </style><div id="scroller"><div id="content">Scroll content</div></div>`)
  await page.locator('#scroller').evaluate((el) => {
    el.scrollTop = 50
  })
  await page.waitForFunction(() =>
    document
      .getAnimations()
      .some(
        (a) =>
          !(a.timeline instanceof DocumentTimeline) &&
          a.playState === 'running',
      ),
  )
  expect(await waitForAnimations(page, 200)).toBe(true)
})

test('an unfinished time-based fade remains unmeasurable', async ({ page }) => {
  await page.setContent('<div id="fade">Fading content</div>')
  await page.locator('#fade').evaluate((el) =>
    el.animate([{ opacity: 0 }, { opacity: 1 }], {
      duration: 60_000,
      fill: 'both',
    }),
  )
  expect(await waitForAnimations(page, 200)).toBe(false)
  await page.evaluate(() => document.getAnimations().forEach((a) => a.finish()))
  expect(await waitForAnimations(page, 200)).toBe(true)
})

test('an endless spinner does not block the measurement', async ({ page }) => {
  await page.setContent('<div id="spinner">Loading</div>')
  await page
    .locator('#spinner')
    .evaluate((el) =>
      el.animate(
        [{ transform: 'rotate(0deg)' }, { transform: 'rotate(360deg)' }],
        { duration: 1000, iterations: Infinity },
      ),
    )
  expect(await waitForAnimations(page, 200)).toBe(true)
})
