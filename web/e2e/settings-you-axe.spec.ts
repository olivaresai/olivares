// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SECTIONS A PERSON KEEPS FOR THEMSELVES PASS AXE, on a fresh engine: Keyboard (also while
// a row records), Permissions with its flags open, Notifications and About. No serious or
// critical finding.
import AxeBuilder from '@axe-core/playwright'
import { randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'

const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
test.use({ screenshot: 'off', trace: 'off' })

async function serious(page: Page) {
  const result = await new AxeBuilder({ page })
    .include('#main-content')
    .withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa'])
    .analyze()
  return result.violations
    .filter((v) => v.impact === 'serious' || v.impact === 'critical')
    .flatMap((v) => v.nodes.map((n) => `${v.id}: ${n.target.join(' ')}`))
}

test('Keyboard, Permissions, Notifications and About have no serious axe finding', async ({
  page,
}) => {
  test.skip(!setupToken, 'Requires a fresh engine and its setup token')
  await page.goto('/setup')
  await page.locator('#token').fill(setupToken)
  await page.locator('#setup-email').fill('axe@example.com')
  await page.locator('#setup-password').fill(`${randomUUID()}-Aa1!`)
  await page.getByRole('button', { name: /create administrator/i }).click()
  await page.waitForURL('**/sessions')

  const found: Record<string, string[]> = {}
  await page.goto('/settings?section=keyboard')
  await page.getByRole('heading', { name: 'Keyboard', level: 1 }).waitFor()
  found.keyboard = await serious(page)
  await page
    .getByRole('button', {
      name: 'Change the keys of Show these shortcuts',
    })
    .click()
  found.recording = await serious(page)
  await page.keyboard.press('Escape')

  await page.goto('/settings?section=permissions')
  await page
    .getByText('What each permission hands each tool', { exact: true })
    .click()
  await page.getByTestId('permission-row-supervised').waitFor()
  found.permissions = await serious(page)

  await page.goto('/settings?section=notifications')
  await page.getByRole('heading', { name: 'Notifications', level: 1 }).waitFor()
  found.notifications = await serious(page)

  await page.goto('/settings?section=about')
  await page.getByRole('region', { name: 'Third-party software' }).waitFor()
  found.about = await serious(page)

  expect(found).toStrictEqual({
    keyboard: [],
    recording: [],
    permissions: [],
    notifications: [],
    about: [],
  })
})
