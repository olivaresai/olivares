// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A COLD LOAD PAINTS FAST: the first paint under a second on a cold load, and the
// first contentful paint under 300 ms, on the desktop and at 390 px (the row's measure: a binary
// built from main, idle host, cold load, desktop and 390 px, first contentful paint and the
// transferred bytes of the first page). «Cold» is a fresh browser context each time: no HTTP cache,
// no service worker, nothing the console wrote; only the signed-in session is carried, so the page
// measured is the console and not the sign-in form. The best of three cold loads is held, so one
// slow frame on a shared runner does not fail the run. The figures are the browser's own
// (PerformanceObserver paint entries and the navigation timing), never a stopwatch around them.
//
// AN IDLE HOST, NOT A BUSY RUNNER. The figure is the browser's, and the browser paints with the CPU
// it gets, so the cold loads start when the CPU is not oversubscribed (quiet-cpu.ts): every load
// stays cold, the budgets stay as they are, and every verdict names the CPU share it had before
// and after the loads.
//
// It carries the demo guard the other live specs carry: without a seeded engine the sign-in finds nothing.
// CI runs it: pr-ci and console-first-use start scripts/web-e2e-demo.sh with E2E_DEMO_SPECS naming it.
import {
  expect,
  test,
  type Browser,
  type BrowserContext,
} from '@playwright/test'
import { signInFixture } from './fixture-sign-in'
import { cpuShare, QUIET_WAIT_MS, untilQuiet } from './quiet-cpu'

const demoTenant = process.env.DEMO_TENANT ?? ''

/** The row's budgets. */
const FIRST_CONTENTFUL_PAINT_MS = 300
const FIRST_PAINT_MS = 1000

type Paint = { fcp: number; fp: number; bytes: number }
type SignedIn = Awaited<ReturnType<BrowserContext['storageState']>>

const VIEWPORTS = [
  { name: 'desktop', width: 1440, height: 900 },
  { name: '390 px', width: 390, height: 844 },
] as const

async function coldLoad(
  browser: Browser,
  storageState: SignedIn,
  baseURL: string,
  viewport: { width: number; height: number },
): Promise<Paint> {
  const context = await browser.newContext({ storageState, baseURL, viewport })
  try {
    const page = await context.newPage()
    await page.goto('/sessions', { waitUntil: 'load' })
    // Paint entries are buffered: read once the page has painted its shell.
    await expect(page.getByRole('main')).toBeVisible({ timeout: 20_000 })
    return await page.evaluate(() => {
      const paint = (name: string) =>
        performance.getEntriesByName(name, 'paint')[0]?.startTime ?? Number.NaN
      // The transferred bytes of the first page: the document and every resource it loaded.
      const nav = performance.getEntriesByType('navigation')[0] as
        PerformanceNavigationTiming | undefined
      const resources = performance.getEntriesByType(
        'resource',
      ) as PerformanceResourceTiming[]
      const bytes =
        (nav?.transferSize ?? 0) +
        resources.reduce((sum, r) => sum + (r.transferSize || 0), 0)
      return {
        fcp: paint('first-contentful-paint'),
        fp: paint('first-paint'),
        bytes,
      }
    })
  } finally {
    await context.close()
  }
}

for (const viewport of VIEWPORTS) {
  test(`a cold load paints within the budget of row 1 (${viewport.name})`, async ({
    page,
    browser,
    baseURL,
  }) => {
    test.skip(
      !demoTenant,
      'needs the demo-seeded engine (scripts/web-e2e-demo.sh sets DEMO_TENANT)',
    )
    test.setTimeout(120_000 + QUIET_WAIT_MS)
    await page.context().addInitScript(() => {
      localStorage.setItem('olivares.theme', 'light')
      localStorage.setItem('olivares.lang', 'en')
    })
    await signInFixture(
      page,
      { email: 'demo@olivares.local', password: 'olivares-demo-estate' },
      20_000,
    )
    const state = await page.context().storageState()
    const before = await untilQuiet()
    const runs: Paint[] = []
    for (let i = 0; i < 3; i++)
      runs.push(await coldLoad(browser, state, baseURL ?? '', viewport))
    const after = cpuShare()
    const said =
      runs
        .map(
          (r) =>
            `fp ${Math.round(r.fp)} / fcp ${Math.round(r.fcp)} ms, ${Math.round(r.bytes / 1024)} KiB`,
        )
        .join('; ') +
      ` (before: ${before}; after: CPU share ${after.toFixed(2)})`
    // The numbers the row asks for, in the report whether the budget holds or not.
    test.info().annotations.push({ type: 'first paint', description: said })
    console.log(`first paint (${viewport.name}): ${said}`)
    for (const r of runs) {
      expect(Number.isFinite(r.fcp), `a paint entry each run: ${said}`).toBe(
        true,
      )
    }
    expect(
      Math.min(...runs.map((r) => r.fp)),
      `first paint on a cold load, ms, three runs: ${said}`,
    ).toBeLessThan(FIRST_PAINT_MS)
    expect(
      Math.min(...runs.map((r) => r.fcp)),
      `first contentful paint on a cold load, ms, three runs: ${said}`,
    ).toBeLessThan(FIRST_CONTENTFUL_PAINT_MS)
  })
}
