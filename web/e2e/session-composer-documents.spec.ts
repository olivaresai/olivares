// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { mkdirSync, readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import AxeBuilder from '@axe-core/playwright'
import { expect, test } from '@playwright/test'
import { sessionToken } from './live-session'

// Uses the real engine and conversion path, with the conversation fixture as the tool.
const folder = process.env.E2E_SESSION_FOLDER
const captures = process.env.E2E_COMPOSER_CAPTURES

test.use({ trace: 'off' })

for (const width of [1440, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`quick composer keeps documents and converts them before starting (${width}, ${theme})`, async ({
      page,
    }) => {
      test.setTimeout(120_000)
      test.skip(!folder, 'Requires scripts/e2e-session-conversation.sh')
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
      // The fixture runs without a vendor login. Only sign-in discovery is a
      // stand-in; folder reads, document conversion, and launch use the engine.
      const profiles = await page.request.get(
        '/v1/m/sessions/provider-profiles',
        {
          headers: {
            Authorization: `Bearer ${await sessionToken(page)}`,
            'X-Olivares-Tenant': process.env.DEMO_TENANT!,
          },
        },
      )
      expect(profiles.ok()).toBe(true)
      const profile = (await profiles.json()).items.find(
        (p: { display_name: string }) => p.display_name === 'Fixture Claude',
      )
      expect(profile).toBeTruthy()
      await page.route('**/provider-profiles/readiness', (route) =>
        route.fulfill({
          json: {
            tools: [{ driver: 'claude', ready: true, reason: 'own_login' }],
          },
        }),
      )
      await page.route(/\/provider-profiles\/resolve(?:\?.*)?$/, (route) =>
        route.fulfill({ json: { reason: 'own_login', profile } }),
      )
      await page.goto('/sessions')
      const start = page.getByTestId('work-start')
      if (!(await start.isVisible())) {
        await page
          .getByRole('button', { name: 'New session', exact: true })
          .filter({ visible: true })
          .first()
          .click()
      }
      await start.getByRole('button', { name: /^Folder: / }).click()
      await page
        .getByRole('menuitemradio', {
          name: 'Conversation fixture',
          exact: true,
        })
        .click()
      const prompt = start.getByRole('textbox', {
        name: 'First message (optional)',
      })
      await prompt.fill('Summarize the attached notes')
      const filename = `composer-notes-${width}-${theme}.html`
      await start.getByTestId('attach-documents-input').setInputFiles({
        name: filename,
        mimeType: 'text/html',
        buffer: Buffer.from('<h1>Notes</h1><p>Payment is due on Friday.</p>'),
      })
      await expect(start.getByText(filename, { exact: true })).toBeVisible()
      const violations = await new AxeBuilder({ page })
        .include('[data-testid="work-start"]')
        .withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa'])
        .analyze()
      expect(violations.violations).toEqual([])
      if (captures) {
        mkdirSync(captures, { recursive: true })
        await page.screenshot({
          path: join(captures, `documents-${width}-${theme}.png`),
        })
      }
      // A failed write preserves the person's work; the next attempt is real.
      await page.route(
        (url) =>
          url.pathname.endsWith('/files/raw') &&
          url.searchParams.get('path') === filename,
        (route) =>
          route.fulfill({
            status: 503,
            json: {
              error: {
                code: 'unavailable',
                message: 'Upload temporarily unavailable',
              },
            },
          }),
        { times: 1 },
      )
      await start
        .getByRole('button', { name: 'Start session', exact: true })
        .click()
      await expect(start.getByRole('alert')).toContainText(
        'Upload temporarily unavailable',
      )
      await expect(prompt).toHaveValue('Summarize the attached notes')
      await expect(start.getByText(filename, { exact: true })).toBeVisible()
      if (captures)
        await page.screenshot({
          path: join(captures, `documents-error-${width}-${theme}.png`),
        })
      const uploaded = page.waitForResponse((response) => {
        const url = new URL(response.url())
        return (
          response.request().method() === 'PUT' &&
          url.pathname.endsWith('/files/raw') &&
          url.searchParams.get('path') === filename &&
          url.searchParams.get('documents') === 'markdown'
        )
      })
      await start
        .getByRole('button', { name: 'Start session', exact: true })
        .click()
      expect((await uploaded).ok()).toBe(true)
      await expect(page.getByTestId('work-composer')).toHaveAttribute(
        'data-attached',
        'true',
      )
      const markdown = readdirSync(folder!).find(
        (name) => name.startsWith(`${filename}.`) && name.endsWith('.md'),
      )
      expect(markdown).toBeTruthy()
      expect(readFileSync(join(folder!, markdown!), 'utf8')).toContain(
        'Payment is due on Friday.',
      )
      await expect(page.getByTestId('composer-dictate')).toHaveCount(0)
      await expect(page.getByTestId('composer-stop')).toHaveCount(0)
      const turn = page.getByRole('textbox', { name: 'Session turn' })
      await turn.fill('Check the notes once more')
      await turn.press('Enter')
      await expect(turn).toHaveValue('')
      await expect(turn).toBeFocused()
      await turn.press('ArrowUp')
      await expect(turn).toHaveValue('Check the notes once more')
      await turn.press('ArrowDown')
      await expect(turn).toHaveValue('')
    })
  }
}
