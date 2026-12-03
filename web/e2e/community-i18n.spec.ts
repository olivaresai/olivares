// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, test, type Locator } from '@playwright/test'
import { mkdirSync } from 'node:fs'
import { resolve } from 'node:path'
import { randomBytes } from 'node:crypto'
import { setConsoleLanguage } from './console-preferences'
import { rawKeyProbe } from './raw-i18n'

// Keep credential values out of Playwright's fill-action error logs.
async function fillSecret(locator: Locator, value: string) {
  await locator.evaluate((element, secret) => {
    const set = Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      'value',
    )?.set
    if (!set) throw new Error('Native input setter is unavailable')
    set.call(element, secret)
    element.dispatchEvent(new Event('input', { bubbles: true }))
  }, value)
}

// A fresh Community binary, with the browser set to English deliberately. The
// chosen application language must win. Do not retain bootstrap credentials.
test.use({ locale: 'en-US', screenshot: 'off', trace: 'off', video: 'off' })
test('Community places follow German and Japanese at desktop and mobile widths', async ({
  page,
}) => {
  test.setTimeout(240_000)
  const token = process.env.PLAYWRIGHT_SETUP_TOKEN
  if (!token)
    throw new Error('Run against a fresh Community binary with a setup token')
  await page.goto('/setup')
  await fillSecret(page.locator('#token'), token)
  await page.locator('#setup-email').fill('i18n@example.com')
  await fillSecret(
    page.locator('#setup-password'),
    randomBytes(24).toString('hex'),
  )
  await page.getByRole('button', { name: /create administrator/i }).click()
  await expect(page).toHaveURL(/\/sessions$/, { timeout: 30_000 })
  const out = resolve(process.env.I18N_CAPTURE_DIR ?? 'playwright-report/i18n')
  mkdirSync(out, { recursive: true })
  for (const language of ['de', 'ja']) {
    await setConsoleLanguage(page, language)
    await page.evaluate(
      (lang) => localStorage.setItem('olivares.lang', lang),
      language,
    )
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 900 })
      for (const [name, route] of Object.entries({
        home: '/now',
        sessions: '/sessions',
        providers: '/providers',
        settings: '/settings',
        audit: '/audit',
        backups: '/backups',
      })) {
        await page.goto(route)
        await expect(page.locator('html')).toHaveAttribute('lang', language)
        await expect(page.locator('main')).toBeVisible({ timeout: 30_000 })
        await expect(
          page.locator('main').getByRole('heading').first(),
        ).toBeVisible({ timeout: 30_000 })
        expect(await page.evaluate(rawKeyProbe)).toEqual([])
        await expect(page).not.toHaveURL(/\/(login|setup)/)
        await page.screenshot({
          path: resolve(out, `${language}-${name}-${width}.png`),
          fullPage: true,
        })
      }
    }
  }
})
