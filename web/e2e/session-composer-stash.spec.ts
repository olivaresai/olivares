// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test } from '@playwright/test'
import { sessionToken } from './live-session'

const run = process.env.E2E_CAPTURE_RUN_REF
const captures = process.env.E2E_COMPOSER_CAPTURES
// The same valid one-pixel PNG used by the engine's attachment tests.
const png = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==',
  'base64',
)

test.use({ trace: 'off' })
for (const width of [1440, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`a draft set aside keeps its image across reload (${width}, ${theme})`, async ({
      page,
    }) => {
      test.skip(!run, 'Requires scripts/e2e-session-conversation.sh')
      await page.setViewportSize({ width, height: width === 390 ? 844 : 900 })
      await page.addInitScript((value) => {
        localStorage.setItem('olivares.lang', 'en')
        localStorage.setItem('olivares.theme', value)
      }, theme)
      await page.goto('/login')
      await page.locator('input[type=email]').fill('demo@olivares.local')
      await page.locator('input[type=password]').fill('olivares-demo-estate')
      await page.locator('button[type=submit]').click()
      await page.waitForURL((url) => !url.pathname.startsWith('/login'))
      await page.goto(`/sessions?session=run:${run}&pane=narrative`)
      const field = page.getByRole('textbox', { name: 'Session turn' })
      await expect(field).toBeEnabled()
      let sends = 0
      let deletions = 0
      page.on('request', (request) => {
        const path = new URL(request.url()).pathname
        if (request.method() === 'POST' && path.endsWith('/input')) sends++
        if (request.method() === 'DELETE' && path.includes('/attachments/'))
          deletions++
      })
      const upload = page.waitForResponse(
        (response) =>
          response.request().method() === 'POST' &&
          new URL(response.url()).pathname.endsWith(`/runs/${run}/attachments`),
      )
      await page.getByTestId('attach-input').setInputFiles({
        name: 'draft.png',
        mimeType: 'image/png',
        buffer: png,
      })
      const uploaded = await upload
      expect(uploaded.status()).toBe(201)
      const { id } = await uploaded.json()
      await expect(page.getByRole('img', { name: 'draft.png' })).toBeVisible()
      await field.fill('Save these notes for later')
      await field.press('Control+s')
      await expect(field).toHaveValue('')
      await expect(page.getByTestId('attachment-tray')).toHaveCount(0)
      await page.reload()
      await expect(field).toBeEnabled()
      await field.press('Control+s')
      await expect(field).toHaveValue('Save these notes for later')
      const image = page.getByRole('img', { name: 'draft.png' })
      await expect(image).toBeVisible()
      await expect(image).toHaveJSProperty('naturalWidth', 1)
      const stored = await page.request.get(
        `/v1/m/sessions/runs/${run}/attachments/${id}`,
        {
          headers: {
            Authorization: `Bearer ${await sessionToken(page)}`,
            'X-Olivares-Tenant': process.env.DEMO_TENANT!,
          },
        },
      )
      expect(stored.status()).toBe(200)
      expect(await stored.body()).toEqual(png)
      expect(sends).toBe(0)
      expect(deletions).toBe(0)
      if (captures) {
        mkdirSync(captures, { recursive: true })
        await page.screenshot({
          path: join(captures, `restored-draft-${width}-${theme}.png`),
        })
      }
    })
  }
}
