// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A RELOAD RETURNS FAST (area «Performance, mobile width and accessibility», row 3). Measured on the 0.9
// release: 914 ms from reload to a composer that takes typing. The budget comes from OUR time, so a
// console that became twice as slow as it is now fails; the figure of the product it was compared with,
// 2.6 times ours, would let that pass.
// The best of three reloads is held, so one slow frame on a shared host does not fail the run, and
// the session is opened and reloaded when the CPU is not oversubscribed (quiet-cpu.ts): on a runner
// whose CPUs are taken the same reloads measured the runner, not the console. The verdict names the
// share it had.
//
// It carries the demo guard the other live specs carry: without a seeded engine the sign-in finds nothing.
// CI runs it: pr-web and console-first-use start scripts/web-e2e-demo.sh with E2E_DEMO_SPECS naming it.
import { expect, test } from './demo-estate'
import { signInFixture } from './fixture-sign-in'
import { cpuShare, QUIET_WAIT_MS, untilQuiet } from './quiet-cpu'

const demoTenant = process.env.DEMO_TENANT ?? ''

/** Our measured time from reload to a composer that takes typing, on the 0.9 release. */
const OUR_MEASURED_MS = 914
/** Room for a shared runner. Past 1.5 times our own time a reload has become visibly slower. */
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
  // The open and the reloads run after the wait for an idle CPU, in the same quiet window.
  const before = await untilQuiet()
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
  for (let i = 0; i < 3; i++) {
    const start = Date.now()
    await page.reload()
    await expect(composer).toBeEnabled({ timeout: 20_000 })
    took.push(Date.now() - start)
  }
  const said = `${took.join(', ')} (before: ${before}; after: CPU share ${cpuShare().toFixed(2)})`
  test.info().annotations.push({ type: 'reload', description: said })
  console.log(`reload to a usable composer, ms: ${said}`)
  expect(
    Math.min(...took),
    `reload to a usable composer, ms, three runs: ${said}`,
  ).toBeLessThan(RELOAD_BUDGET_MS)
})
