// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, test } from '@playwright/test'

const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
const email = 'admin@example.com'
const password = 'correct-horse-battery-staple-42'

// Setup consumes a one-time token: scripts/web-e2e.sh gives this spec its own engine.
test('the people list renders within five seconds on a fresh installation', async ({
  page,
}) => {
  test.skip(!setupToken, 'Run via scripts/web-e2e.sh with a fresh engine')
  await page.goto('/setup')
  await page.locator('#token').fill(setupToken)
  await page.locator('#setup-email').fill(email)
  await page.locator('#setup-password').fill(password)
  await page.getByRole('button', { name: /create administrator/i }).click()
  await page.waitForURL('**/sessions')
  await expect(
    page
      .getByRole('navigation', { name: 'Main navigation', exact: true })
      .getByRole('link', { name: 'Settings', exact: true }),
  ).toBeVisible()

  // A fresh installation lists every page the person may open: Settings offers the setup
  // wizard beside it, People offers Administration, and the address opens the people list
  // (People, 0.7) directly.
  await page.goto('/settings')
  const row = page.locator('[data-slot="destination-sections"]')
  // Settings draws its own sections in the sidebar; the setup wizard is one of them.
  await expect(
    page
      .getByRole('navigation', { name: 'Settings sections', exact: true })
      .getByRole('button', { name: 'Setup', exact: true }),
  ).toBeVisible()
  // Settings replaces the places with its sections: back to them, then People.
  const sidebar = page.locator('[data-slot="sidebar"]')
  await page
    .getByRole('navigation', { name: 'Main navigation', exact: true })
    .getByRole('link', { name: 'Settings', exact: true })
    .click()
  await sidebar.getByRole('link', { name: 'People', exact: true }).click()
  await expect(
    row.getByRole('link', { name: 'Administration', exact: true }),
  ).toBeVisible()

  const started = performance.now()
  await page.goto('/identity')
  await expect(
    page.getByRole('heading', { level: 1, name: 'People', exact: true }),
  ).toBeVisible({ timeout: 5_000 })
  // People is one page: the members are its content, not a tab panel.
  await expect(page.locator('#main-content')).toContainText(email, {
    timeout: 5_000,
  })
  await expect(
    page.locator('#main-content').getByRole('status', { name: /loading/i }),
  ).toHaveCount(0)
  const elapsed = performance.now() - started
  expect(elapsed, 'direct navigation').toBeLessThan(5_000)
  test.info().annotations.push({
    type: 'direct',
    description: `${Math.round(elapsed)} ms`,
  })
})
