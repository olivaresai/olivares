// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test } from '@playwright/test'
import { sessionToken } from './live-session'

for (const theme of ['light', 'dark'] as const) {
  for (const width of [1440, 390]) {
    test(`a refused provider leaves a Failed row (${theme}, ${width}px)`, async ({
      page,
    }) => {
      test.skip(
        !process.env.DEMO_TENANT || process.env.CONVERSATION_FIXTURE !== '1',
        'Requires the live conversation fixture runner',
      )
      test.setTimeout(120_000)
      await page.setViewportSize({ width, height: width === 390 ? 844 : 900 })
      await page.addInitScript((appearance) => {
        localStorage.setItem('olivares.theme', appearance)
        localStorage.setItem('olivares.lang', 'en')
      }, theme)
      await page.goto('/login')
      await page
        .locator('input[type=email]')
        .first()
        .fill('demo@olivares.local')
      await page.locator('input[type=password]').fill('olivares-demo-estate')
      await page.locator('button[type=submit]').click()
      await page.waitForURL((url) => !url.pathname.startsWith('/login'))
      const headers = {
        Authorization: `Bearer ${await sessionToken(page)}`,
        'X-Olivares-Tenant': process.env.DEMO_TENANT!,
      }
      const api = async (method: string, path: string, data?: unknown) => {
        const response = await page.request.fetch(`/v1/m/sessions/${path}`, {
          method,
          headers,
          data,
        })
        expect(response.ok(), `${method} ${path}: ${response.status()}`).toBe(
          true,
        )
        return response.json()
      }
      const profiles = await api('GET', 'provider-profiles')
      const profile = profiles.items.find(
        (item: { display_name?: string }) =>
          item.display_name === 'Fixture Claude',
      )
      const workspaces = await api('GET', 'workspaces')
      const workspace = workspaces.items.find(
        (item: { name?: string }) => item.name === 'Conversation fixture',
      )
      expect(profile && workspace).toBeTruthy()
      const name = `refused-session-${theme}-${width}`
      const run = await api('POST', 'runs', {
        name,
        model: 'fixture-auth-refused',
        transport: 'stream-json',
        permission_mode: 'default',
        isolation: 'native',
        provider_profile_ref: profile.profile_ref,
        workspace_ref: workspace.workspace_ref,
      })
      await page.goto(`/sessions?session=run:${run.run_ref}&pane=narrative`)
      const composer = page.getByTestId('launcher-input')
      await composer.fill('Read the project')
      await composer.press('Enter')
      await expect
        .poll(async () => (await api('GET', `runs/${run.run_ref}`)).state, {
          timeout: 30_000,
        })
        .toBe('failed')
      await page.goto('/sessions')
      await page.getByTestId('rail-filter').fill(name)
      const row = page.getByTestId('rail-row').filter({ hasText: name })
      await expect(row).toHaveCount(1)
      await expect(row.getByTestId('rail-row-state')).toContainText('Failed')
      await expect(row.locator('[data-status="failed"]')).toBeVisible()
      const captures = process.env.CAPTURE_DIR
      const capture = async (screen: string) => {
        expect(
          await page.evaluate(() => document.documentElement.scrollWidth),
        ).toBeLessThanOrEqual(width)
        if (captures) {
          mkdirSync(captures, { recursive: true })
          await page.screenshot({
            path: join(captures, `${screen}-${width}-${theme}.png`),
          })
        }
      }
      await capture('failed-session-list')
      await row.click()
      await expect(page.getByTestId('session-failure').first()).toBeVisible()
      await capture('failed-session-thread')
    })
  }
}
