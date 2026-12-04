// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// dev step 5 (J3): an administrator creates the department Contabilidad and adds Ana; the
// department lists one person, and what Ana reaches names Contabilidad. Departments are the
// Business Organization page (its groups of the operator's own); a Community engine answers
// the group writes with edition_required, so the spec runs on a Business build and is skipped
// elsewhere, saying why. The checks CI runs for the same rows: cmd/olivares
// reach_departments_noenterprise_test.go and features/console/reach-panel.test.tsx («the
// departments a person is in»); the Organization page's own overlay tests in the Business build.
import { expect, test } from '@playwright/test'

const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
const password = 'correct-horse-battery-staple-42'

test.use({ screenshot: 'off', trace: 'off', video: 'off' })

test('a department with Ana in it, and Ana reaching it', async ({
  page,
  browser,
  baseURL,
  ignoreHTTPSErrors,
}) => {
  test.setTimeout(180_000)
  expect(
    Boolean(setupToken),
    'Run through scripts/web-e2e.sh on a fresh engine',
  ).toBe(true)
  await page.goto('/setup')
  await page.locator('#token').fill(setupToken)
  await page.locator('#setup-email').fill('dept-admin@example.com')
  await page.locator('#setup-password').fill(password)
  await page.getByRole('button', { name: /create administrator/i }).click()
  await expect(page).toHaveURL(/\/sessions$/)
  const info = await (await page.request.get('/v1/server-info')).json()
  test.skip(
    info.edition !== 'business' && info.edition !== 'enterprise',
    'Departments are the Organization page of a Business build',
  )

  // Ana, a person of the organization.
  await page.goto('/identity')
  await page.getByRole('button', { name: 'Invite', exact: true }).click()
  await page.locator('#ob-email').fill('ana-dept@example.com')
  await page
    .getByRole('button', { name: 'Create invitation', exact: true })
    .click()
  const link = await page
    .getByLabel('Invitation link', { exact: true })
    .inputValue()
  await page.getByRole('button', { name: 'Done', exact: true }).click()
  const ana = await browser.newContext({ baseURL, ignoreHTTPSErrors })
  try {
    const accept = await ana.newPage()
    await accept.goto(link)
    await accept.locator('#invite-password').fill(password)
    await accept.locator('#invite-confirm').fill(password)
    await accept.getByRole('button', { name: /activate account/i }).click()
    await expect(accept.locator('#invite-password')).toHaveCount(0)
  } finally {
    await ana.close()
  }

  // Contabilidad, with Ana in it.
  await page.goto('/organization')
  await page.getByRole('button', { name: /new (group|department)/i }).click()
  await page.getByRole('textbox', { name: /name/i }).fill('Contabilidad')
  await page.getByRole('button', { name: /^create/i }).click()
  const row = page.getByRole('row', { name: /Contabilidad/ })
  await row.getByRole('button', { name: /add (a )?person/i }).click()
  await page.getByRole('option', { name: /ana-dept@example\.com/ }).click()
  await page.getByRole('button', { name: /^add$/i }).click()
  await expect(page.getByRole('row', { name: /Contabilidad/ })).toContainText(
    '1',
  )

  // What Ana reaches names Contabilidad.
  await page.goto('/identity')
  await page
    .getByRole('button', { name: 'Row actions for ana-dept@example.com' })
    .click()
  await page
    .getByRole('menuitem', { name: /What ana-dept@example\.com reaches/ })
    .click()
  const departments = page.getByRole('region', { name: 'Departments' })
  await expect(departments).toContainText('Contabilidad')
})
