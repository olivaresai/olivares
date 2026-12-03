// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Waits on the state of the page, never on the clock. A fixed sleep before a
// screenshot or a measurement is slow when the page is ready and wrong when it is
// not (scripts/check-playwright-sleeps.py holds the count of them down).
import type { Page } from '@playwright/test'

/**
 * Resolves when the page has stopped moving: its fonts are loaded, every CSS
 * animation and transition that ends has ended (one that loops never settles and
 * is left alone), and the graph viewport, whose fit and pan are scripted rather
 * than CSS, has held the same transform for three frames. A page that never
 * settles fails at the test's own timeout, which is the failure to report.
 *
 * Only an animation on the document's timeline moves with the clock. One driven by a
 * scroll position (the console page's rule under the top bar, `animation-timeline:
 * scroll()`) holds still while nothing scrolls and never finishes, so waiting on it
 * would hang every page that has one; at-espera.ts holds the same rule.
 */
export async function settled(page: Page): Promise<void> {
  await page.evaluate(async () => {
    await document.fonts.ready
    await Promise.all(
      document
        .getAnimations()
        .filter((a) => a.timeline instanceof DocumentTimeline)
        .filter((a) => a.effect?.getComputedTiming().iterations !== Infinity)
        .map((a) => a.finished.catch(() => undefined)),
    )
    const frame = () =>
      new Promise<void>((resolve) => requestAnimationFrame(() => resolve()))
    const viewport = document.querySelector('.react-flow__viewport')
    let last = ''
    let still = 0
    while (still < 3) {
      await frame()
      const now = viewport ? getComputedStyle(viewport).transform : ''
      still = now === last ? still + 1 : 0
      last = now
    }
  })
}

/** Resolves on the page's next animation frame: the pace of a scripted gesture. */
export function nextFrame(page: Page): Promise<void> {
  return page.evaluate(
    () =>
      new Promise<void>((resolve) => requestAnimationFrame(() => resolve())),
  )
}
