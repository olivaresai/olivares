// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { randomUUID } from 'node:crypto'
import { expect, test } from '@playwright/test'

const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
test.use({ screenshot: 'off', trace: 'off' })

test('fresh Community About identifies the person, offers the principal ID with a copy, and serves its notices', async ({
  page,
}) => {
  test.skip(!setupToken, 'Requires a fresh engine and its setup token')
  const email = 'about@example.com'
  const password = `${randomUUID()}-Aa1!`
  await page.goto('/setup')
  await page.locator('#token').fill(setupToken)
  await page.locator('#setup-email').fill(email)
  await page.locator('#setup-password').fill(password)
  await page.getByRole('button', { name: /create administrator/i }).click()
  await page.waitForURL('**/sessions')
  await page.goto('/settings')
  await page.getByRole('button', { name: 'About', exact: true }).click()
  await expect(
    page.getByText('Community edition — no license needed'),
  ).toBeVisible()
  await expect(page.getByText('Licensed to', { exact: true })).toHaveCount(0)
  const you = page.getByRole('region', { name: 'You' })
  await expect(you.getByText(email, { exact: true })).toBeVisible()
  await expect(you.getByText(/^user:[a-z0-9-]+$/)).toBeVisible()
  await expect(
    you.getByRole('button', { name: 'Copy Principal ID' }),
  ).toBeVisible()

  // Every notice the page links is a file this binary serves, not the console's own page.
  const notices = page
    .getByRole('region', { name: 'Third-party software' })
    .getByRole('link')
  await expect(notices).toHaveCount(5)
  for (const href of await notices.evaluateAll((links) =>
    links.map((link) => link.getAttribute('href') ?? ''),
  )) {
    const answer = await page.request.get(href)
    expect(answer.status(), href).toBe(200)
    expect(answer.headers()['content-type'], href).not.toContain('text/html')
  }
})
