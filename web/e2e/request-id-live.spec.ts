// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Display `X-Request-ID` against a real engine.
//
// This checks what the unit test cannot: `client.ts` reads the header from a real HTTP response
// (the mock injects it already parsed), `AsyncSection` mounts `ErrorState` on the real route,
// and `errors:requestId` resolves in the served bundle. Arose from this exact failure:
// the data existed but never reached the screen.
import { journeyShellLink } from './browser-session'
import { test, expect } from '@playwright/test'
import type { Page } from '@playwright/test'

const EMAIL = process.env.DEMO_EMAIL ?? 'demo@olivares.local'
const PASSWORD = process.env.DEMO_PASSWORD ?? 'olivares-demo-estate'
const RID = 'rid-e2e-0123456789'

async function signIn(page: Page, baseURL: string | undefined) {
  if (!baseURL)
    throw new Error('The live journey requires a Playwright base URL')
  await page.goto('/login')
  await expect(page).toHaveURL((url) => url.origin === new URL(baseURL).origin)
  await page.locator('#email').fill(EMAIL)
  await page.locator('#password').fill(PASSWORD)
  await page.getByRole('button', { name: /^sign in$/i }).click()
  await expect(journeyShellLink(page)).toBeVisible({ timeout: 20_000 })
}

test('a 500 WITH X-Request-ID shows the id on screen', async ({
  page,
  baseURL,
}) => {
  await signIn(page, baseURL)
  let served = false
  await page.route('**/v1/m/catalog/entries**', async (route) => {
    served = true
    await route.fulfill({
      status: 500,
      headers: { 'content-type': 'application/json', 'x-request-id': RID },
      body: JSON.stringify({ error: 'boom' }),
    })
  })
  await page.goto('/catalog', { waitUntil: 'networkidle' })
  expect(new URL(page.url()).origin).toBe(new URL(baseURL!).origin)
  expect(served, 'the console never requested /catalog/entries').toBe(true)
  await expect(page.getByText(RID, { exact: false }).first()).toBeVisible({
    timeout: 15000,
  })
})

test('NEGATIVE CONTROL: a 500 WITHOUT the header invents no id', async ({
  page,
  baseURL,
}) => {
  await signIn(page, baseURL)
  let served = false
  await page.route('**/v1/m/catalog/entries**', async (route) => {
    served = true
    await route.fulfill({
      status: 500,
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ error: 'boom' }),
    })
  })
  await page.goto('/catalog', { waitUntil: 'networkidle' })
  expect(new URL(page.url()).origin).toBe(new URL(baseURL!).origin)
  expect(served, 'the console never requested /catalog/entries').toBe(true)
  // The error MUST be painted: otherwise this control would pass vacuously.
  await expect(page.getByText(/error|failed/i).first()).toBeVisible({
    timeout: 15000,
  })
  await expect(page.getByText(/rid-e2e/)).toHaveCount(0)
})
