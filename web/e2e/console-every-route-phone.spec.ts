// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// EVERY ROUTE AT 390 PX, in a real browser, against a live `--seed-demo` engine. Nothing is intercepted.
// Area «Performance, mobile width and accessibility», rows 4 and 5: no sideways scroll on any route at phone width,
// WCAG 2.2 AA through axe, and a keyboard-only pass (Tab alone) on each.
//
// The routes are the authenticated shell's own inventory (e2e-visual/routes.ts, pinned to the mounted
// router by src/features/registry.a11y-coverage.test.ts), never a hand-written slice. A route this
// console does not hold in its edition answers with the line that names its edition: that page is
// measured too, because a bookmark opens it.
//
// It carries the demo guard the other live specs carry: without a seeded engine a sign-in finds
// nothing and the walk would grade the login page, so it skips visibly. scripts/web-e2e-demo.sh runs it.
import AxeBuilder from '@axe-core/playwright'
import { expect, test } from './demo-estate'
import { AUTH_ROUTES } from '../e2e-visual/routes'
import { signInFixture } from './fixture-sign-in'

test.use({ trace: 'off', viewport: { width: 390, height: 844 } })

const demoTenant = process.env.DEMO_TENANT ?? ''

/** Tab stops walked per route: the shell's own links come first, then the page's. */
const TAB_STOPS = 30

test('every route fits 390 px, passes axe and is reachable by keyboard alone', async ({
  page,
}) => {
  test.skip(
    !demoTenant,
    'needs the demo-seeded engine (scripts/web-e2e-demo.sh sets DEMO_TENANT)',
  )
  test.setTimeout(900_000)
  await page.context().addInitScript(() => {
    localStorage.setItem('olivares.theme', 'light')
    localStorage.setItem('olivares.lang', 'en')
  })
  await signInFixture(
    page,
    { email: 'demo@olivares.local', password: 'olivares-demo-estate' },
    20_000,
  )
  for (const route of AUTH_ROUTES) {
    await page.goto(route)
    const main = page.locator('#main-content')
    await expect(main, `${route}: the page opens`).toBeVisible()
    await expect(main.locator('[aria-busy="true"]')).toHaveCount(0)
    await page.evaluate(() => document.fonts.ready)
    expect
      .soft(new URL(page.url()).pathname, `${route}: signed out`)
      .not.toBe('/login')

    // No sideways scroll: the page is never wider than the window. The elements past the edge are named.
    const wide = await page.evaluate(() => {
      if (document.documentElement.scrollWidth <= innerWidth) return []
      return Array.from(document.body.querySelectorAll('*'))
        .filter((el) => el.getBoundingClientRect().right > innerWidth + 1)
        .slice(0, 3)
        .map((el) => `${el.tagName.toLowerCase()}.${el.className}`.slice(0, 80))
    })
    expect
      .soft(wide, `${route}: wider than 390 px (first elements past the edge)`)
      .toEqual([])

    // Measure the toasts at rest: one that just appeared fades in over 400 ms (sonner), and
    // axe reads its words at whatever opacity the fade has reached. Only the toaster's own
    // animations are waited for, and only those that end: a page may animate for longer (a
    // chart, a pulse), and a spinner never ends.
    await page.waitForFunction(
      () =>
        document.getAnimations().every((animation) => {
          const target = (animation.effect as KeyframeEffect | null)?.target
          return (
            animation.playState !== 'running' ||
            animation.effect?.getComputedTiming().iterations === Infinity ||
            !(target instanceof Element) ||
            !target.closest('[data-sonner-toaster]')
          )
        }),
      undefined,
      { timeout: 10_000 },
    )
    const axe = await new AxeBuilder({ page })
      .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
      .analyze()
    expect
      .soft(
        axe.violations
          .filter((v) => ['serious', 'critical'].includes(v.impact ?? ''))
          // The rule and the first elements it found, so a red names what to fix.
          .map(
            (v) =>
              `${v.id}: ${v.nodes
                .slice(0, 3)
                .map((n) => {
                  // Why it failed, in axe's words: a contrast names both colors.
                  const why = (n.failureSummary ?? '').replace(/\s+/g, ' ')
                  return `${n.target.join(' ')} (${why.slice(0, 160)})`
                })
                .join(' | ')}`,
          ),
        `${route}: axe serious or critical`,
      )
      .toEqual([])

    // Keyboard only: Tab moves focus off the page body, to more than one control, and never onto a
    // control with no box (focus a person cannot see).
    await page.evaluate(() => (document.activeElement as HTMLElement)?.blur())
    const stops = new Set<string>()
    const unseen: string[] = []
    for (let i = 0; i < TAB_STOPS; i++) {
      await page.keyboard.press('Tab')
      const stop = await page.evaluate(() => {
        const el = document.activeElement
        if (!el || el === document.body) return null
        const r = el.getBoundingClientRect()
        return {
          id: `${el.tagName.toLowerCase()}#${el.id}.${el.getAttribute('aria-label') ?? el.textContent?.trim().slice(0, 30) ?? ''}`,
          seen: r.width > 0 && r.height > 0,
        }
      })
      if (!stop) continue
      stops.add(stop.id)
      if (!stop.seen) unseen.push(stop.id)
    }
    expect
      .soft(stops.size, `${route}: Tab reaches at least three controls`)
      .toBeGreaterThanOrEqual(3)
    expect.soft(unseen, `${route}: focus on a control with no box`).toEqual([])
  }
})
