// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The accessibility harness waits for content in a separate, testable module.
// `at-run.ts` calls `main()` when loaded, so importing it from a spec would start the entire
// run.
//
// Why this exists: `at-run.ts` waited a fixed 1500 ms after `goto` with `domcontentloaded`.
// A view that had not rendered yet produced a missing or empty `main`, feeding the blocking
// `noMain` and `noH1` checks. The gate was failing because of timing. the orchestrator verified
// that two runs of the same tree moved the failure from `/finops` to `/attestation`.
// A verdict that changes subjects without a source change does not measure the subject.

import type { Page } from '@playwright/test'

// Wait ceiling. Generous on purpose: its job is NOT to speed up the run but to separate "the
// view was slow" from "the view has no heading". If it were short we would be deciding by clock again.
export const AT_CONTENT_MS = 15_000

/**
 * Can this route be judged?
 *
 * Waits for a heading to appear inside `main`. If the ceiling expires nothing is declared by
 * clock: two things that look alike and are not the same are told apart.
 *
 *   · `main` EXISTS and has content, but no heading ⇒ **measurable**. It is a REAL finding
 *     (`no-h1`) and is measured as usual. Without this branch, waiting for the heading would mask
 *     exactly the defect the harness exists to find: we would trade a false red for a
 *     false green, which is worse.
 *   · `main` ABSENT or EMPTY ⇒ **not measurable**. The view never rendered: COULD NOT LOOK.
 *     Neither red nor green — outside the blocking lists and NAMED in the report, with the same
 *     rule this harness already applies to `crashed`: thirteen unmeasured routes are not thirteen clean ones.
 */
export async function waitForContent(
  page: Page,
  timeoutMs: number = AT_CONTENT_MS,
): Promise<boolean> {
  try {
    await page.waitForSelector('main :is(h1, [role="heading"])', {
      state: 'attached',
      timeout: timeoutMs,
    })
    return true
  } catch {
    const state = await page
      .evaluate(() => {
        const m = document.querySelector('main')
        return {
          hasMain: !!m,
          children: m ? m.querySelectorAll('*').length : 0,
        }
      })
      .catch(() => ({ hasMain: false, children: 0 }))
    return state.hasMain && state.children > 0
  }
}

// Wait ceiling for ANIMATIONS. Short on purpose: with `reducedMotion: 'reduce'` set on the
// context there is almost never anything to wait for, so this is the safety belt for whatever is NOT guarded
// by `prefers-reduced-motion`, not the main mechanism.
export const AT_ANIMATIONS_MS = 3_000

/**
 * Is the page STILL, or am I photographing it mid-motion?
 *
 * ⛔ WHY IT EXISTS, and it is a measured case, not a precaution. On 2026-08-29 the REQUIRED
 * `a11y` context gave OPPOSITE verdicts on trees with no renderable difference: `33263227272` failed with
 * `axe /dashboards:color-contrast` and `33268462913` came out clean. The artifact named the culprit —
 * the `danger` badge (`components/ui/badge.tsx`), `#ef867f` on `#44393c`, **4.42** against 4.5.
 *
 * That `#ef867f` is NOT the token: it is the token **composited at 97.4 %**. axe measured the element
 * mid-fade. `.animate-enter` (index.css) goes from `opacity: 0` to `1` in **240 ms** and the Executive
 * view staggers six sections up to **200 ms**, while `waitForContent` returns as soon as there is a
 * heading inside `main` — that is, with the sections still entering. **Where the sample landed was
 * decided by the machine's LOAD.**
 *
 * And why that pair and not another: at rest it measured **4.56**, AA by 0.06, so it only passed with
 * the animation at **99.1 %**. Any slightly early sample came out red. The defect was not in the
 * gate: it was a grazed threshold and an unpinned instant.
 *
 * ⚠ ENDLESS animations (a spinner) never settle and are NOT waited for: hanging on them
 * would trade an intermittent red for a fixed `cancelled`, which reads as a flake and is worse.
 *
 * Returns `false` if the ceiling expires. It is not a verdict: it is the warning that the next
 * measurement may describe a frame and not the surface — the same «could not look» rule this
 * module already applies to content.
 */
export async function waitForAnimations(
  page: Page,
  timeoutMs: number = AT_ANIMATIONS_MS,
): Promise<boolean> {
  try {
    await page.waitForFunction(
      () =>
        document
          .getAnimations()
          // Scroll/view timelines stay running at a fixed scroll position. Only a
          // time-based animation can change the painted frame while we wait.
          .filter((a) => a.timeline instanceof DocumentTimeline)
          .filter((a) => a.effect?.getComputedTiming().iterations !== Infinity)
          .every((a) => a.playState === 'finished' || a.playState === 'idle'),
      undefined,
      { timeout: timeoutMs, polling: 50 },
    )
    return true
  } catch {
    return false
  }
}
