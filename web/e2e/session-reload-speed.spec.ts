// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A RELOAD RETURNS FAST (area «Performance, mobile width and accessibility», row 3). Measured on the 0.9
// release: 914 ms from reload to a composer that takes typing. The budget comes from OUR time, so a
// console that became twice as slow as it is now fails; the figure of the product it was compared with,
// 2.6 times ours, would let that pass.
// The best of three reloads is held, so one slow frame does not fail the run. The budget is never
// stretched: the reloads are timed on CPUs the proof has to itself (quiet-cpu.ts), and a window in which
// other work took them fails with «could not measure» before any verdict on the console.
//
// It carries the demo guard the other live specs carry: without a seeded engine the sign-in finds nothing.
// CI runs it on the speed runner: console-first-use's console-proofs (and pr-web, on the public
// repository's own runner) start scripts/web-e2e-demo.sh with E2E_DEMO_SPECS naming it.
import { expect, test } from './demo-estate'
import { signInFixture } from './fixture-sign-in'
import {
  couldNotMeasure,
  QUIET_WAIT_MS,
  seenBetween,
  snapshot,
  told,
  untilAlone,
} from './quiet-cpu'

const demoTenant = process.env.DEMO_TENANT ?? ''

/** Our measured time from reload to a composer that takes typing, on the 0.9 release. */
const OUR_MEASURED_MS = 914
/** Room for a slower runner. Past 1.5 times our own time a reload has become visibly slower. */
const HEADROOM = 1.5
const RELOAD_BUDGET_MS = Math.round(OUR_MEASURED_MS * HEADROOM)

test('a reload returns to a composer that takes typing within our own budget', async ({
  page,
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
  // The open and the reloads run after the wait for CPUs of the proof's own.
  const before = await untilAlone()
  // Bare /sessions is the session list (DEFAULT_PANE = 'rail'); the composer belongs to an
  // open session. Open the signed-in person's own session marked in the list, then reload
  // that open session.
  await page.goto('/sessions')
  const own = page.getByRole('option', { selected: true }).first()
  await expect(own).toBeVisible({ timeout: 20_000 })
  await own.click()
  await expect(page).toHaveURL(/[?&]session=/)
  const composer = page.getByTestId('launcher-input')
  await expect(composer).toBeEnabled({ timeout: 20_000 })
  const took: number[] = []
  const window = snapshot()
  for (let i = 0; i < 3; i++) {
    const start = Date.now()
    await page.reload()
    await expect(composer).toBeEnabled({ timeout: 20_000 })
    took.push(Date.now() - start)
  }
  const seen = seenBetween(window, snapshot())
  const said = `${took.join(', ')} ms, budget ${RELOAD_BUDGET_MS} ms; while measuring: ${told(seen)}; before: ${before}`
  test.info().annotations.push({ type: 'reload', description: said })
  console.log(`reload to a usable composer: ${said}`)
  // Validity first: a window other work shared says nothing of the console, either way.
  expect(
    couldNotMeasure(seen),
    `reload to a usable composer: ${said}`,
  ).toBeNull()
  expect(
    Math.min(...took),
    `reload to a usable composer, ms, three runs: ${said}`,
  ).toBeLessThan(RELOAD_BUDGET_MS)
})
