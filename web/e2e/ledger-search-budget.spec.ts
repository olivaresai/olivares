// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE LEDGER'S SEARCH TYPES WITHIN A FRAME: on a ledger of the seeded estate's entries and sixty
// renames of its session, a keystroke in its search costs the page's main thread less than one frame (16.7 ms at
// 60 Hz) of CPU time, over a 110-key query. A keystroke edits a draft that only the search reads; the list, the
// strip and the panel draw again when the query is applied, not on every key. Run through
// scripts/e2e-session-conversation.sh with E2E_SPECS=e2e/ledger-search-budget.spec.ts.
import { expect, test } from '@playwright/test'
import { signInFixture } from './fixture-sign-in'
import { FRAME_MS, typingCost } from './main-thread-cpu'

const demoTenant = process.env.DEMO_TENANT ?? ''
/** Entries the ledger must show for the measure to mean anything. */
const MIN_ROWS = 50
/** The seeded estate's ledger holds a handful of entries; each rename of its session records one
 * more (sessions.run.renamed) in the tenant the ledger reads. */
const RENAMES = 60
const DEMO = { email: 'demo@olivares.local', password: 'olivares-demo-estate' }
const QUERY =
  'the person who stopped the nightly dependency audit and the export of the checkout refactor last week'

test('a keystroke in the ledger search costs less than a frame of main-thread CPU', async ({
  page,
}, info) => {
  test.skip(!demoTenant, 'run through scripts/e2e-session-conversation.sh')
  test.setTimeout(240_000)
  expect(
    QUERY.length,
    'the query is the measured length',
  ).toBeGreaterThanOrEqual(100)
  await page.context().addInitScript(() => {
    window.localStorage.setItem('olivares.theme', 'light')
    window.localStorage.setItem('olivares.lang', 'en')
  })
  const login = await page.request.post('/v1/auth/login', { data: DEMO })
  expect(login.ok(), `sign-in: ${login.status()}`).toBe(true)
  const { token } = (await login.json()) as { token: string }
  const headers = {
    Authorization: `Bearer ${token}`,
    'X-Olivares-Tenant': demoTenant,
  }
  const runs = await page.request.get('/v1/m/sessions/runs?limit=1', {
    headers,
  })
  expect(runs.ok(), `list the sessions: ${runs.status()}`).toBe(true)
  const ref = ((await runs.json()) as { items: { run_ref: string }[] }).items[0]
    ?.run_ref
  expect(ref, 'the seeded estate has a session').toBeTruthy()
  for (let i = 1; i <= RENAMES; i++) {
    const res = await page.request.put(`/v1/m/sessions/runs/${ref}/name`, {
      headers,
      data: { name: `ledger-budget-${i}` },
    })
    expect(res.ok(), `rename ${i} of ${RENAMES}: ${res.status()}`).toBe(true)
  }
  await signInFixture(page, DEMO, 20_000)
  // Wide enough that the search sits in the bar, as on a desktop.
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.goto('/audit')
  const field = page.getByRole('textbox', { name: 'Ledger query' })
  await expect(field).toBeVisible({ timeout: 30_000 })
  // An entry is a list item when grouped by session (the default) and a row when listed by event.
  const rows = page.locator('[data-seq]')
  // The ledger reads its entries a hundred at a time and folds the engine's supporting records
  // (internalRecord) out of the list, so the renames can span more than one page. Older pages
  // load as a person loads them, with Load more, until the list holds enough entries.
  const more = page.getByRole('button', { name: 'Load more' })
  const loading = page.getByRole('button', { name: 'Loading…' })
  await expect(rows.first()).toBeVisible({ timeout: 30_000 })
  for (let loads = 0; loads < 5; loads++) {
    if ((await rows.count()) >= MIN_ROWS || !(await more.isVisible())) break
    await Promise.all([
      page.waitForResponse(
        (r) =>
          new URL(r.url()).pathname === '/v1/audit' &&
          r.request().method() === 'GET',
      ),
      more.click(),
    ])
    await expect(loading).toHaveCount(0, { timeout: 30_000 })
  }
  await expect
    .poll(() => rows.count(), {
      timeout: 60_000,
      message: 'ledger entries shown',
    })
    .toBeGreaterThanOrEqual(MIN_ROWS)
  const { perKey, typingMs, idleMs } = await typingCost(page, field, QUERY)
  info.annotations.push({
    type: 'measure',
    description: `${await rows.count()} entries; ${perKey.toFixed(1)} ms of main-thread CPU per keystroke (typing ${typingMs} ms, idle ${idleMs} ms, ${QUERY.length} keystrokes)`,
  })
  expect(
    typingMs,
    'main-thread CPU time measured while typing, ms',
  ).toBeGreaterThan(0)
  expect(
    perKey,
    'main-thread CPU time of a keystroke in the ledger search, ms',
  ).toBeLessThan(FRAME_MS)
  await expect(field).toHaveValue(QUERY)
})
