// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// SETTINGS › KEYBOARD CHANGES A KEY FOR REAL, on a fresh engine: the person's own key
// is kept by the server's preference row, so it survives a reload, and the old key
// stops answering.
import { randomUUID } from 'node:crypto'
import { expect, test } from '@playwright/test'

const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
test.use({ screenshot: 'off', trace: 'off' })

test('rebinds New session to m, keeps it after a reload, and n no longer answers', async ({
  page,
}) => {
  test.skip(!setupToken, 'Requires a fresh engine and its setup token')
  await page.goto('/setup')
  await page.locator('#token').fill(setupToken)
  await page.locator('#setup-email').fill('keys@example.com')
  await page.locator('#setup-password').fill(`${randomUUID()}-Aa1!`)
  await page.getByRole('button', { name: /create administrator/i }).click()
  await page.waitForURL('**/sessions')

  await page.goto('/settings?section=keyboard')
  const change = page.getByRole('button', {
    name: 'Change the keys of New session',
  })
  await change.click()
  await expect(page.getByText('New session: press the new keys.')).toBeVisible()
  await page.keyboard.press('m')
  await expect(page.getByText('New session: M.')).toBeVisible()
  await expect(change).toBeFocused()

  await page.reload()
  const row = page
    .getByRole('listitem')
    .filter({ has: page.getByText('New session', { exact: true }) })
  await expect(row.locator('kbd')).toHaveText(['m'])
  // Nothing holds the focus after a reload: the keys reach the page.
  await expect(page.locator('body')).toBeFocused()

  await page.keyboard.press('n')
  await expect(page).toHaveURL(/\/settings\?section=keyboard$/)
  await page.keyboard.press('m')
  await expect(page).toHaveURL(/\/sessions$/)
})
