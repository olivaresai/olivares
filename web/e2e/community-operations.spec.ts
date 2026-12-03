// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, test } from '@playwright/test'
import { mkdirSync, writeFileSync } from 'node:fs'

// Run through scripts/docs-captures.sh against its disposable Community engine.
// The status section belongs to the edition split and is not asserted here.
const tenant = process.env.DEMO_TENANT ?? ''
const output = 'playwright-report/operations'

for (const width of [1440, 390]) {
  for (const theme of ['light', 'dark']) {
    test(`@community-operations ${width} ${theme}`, async ({ page }) => {
      test.setTimeout(180_000)
      test.skip(!tenant, 'Requires the disposable docs-captures engine')
      await page.setViewportSize({ width, height: width === 390 ? 844 : 900 })
      await page.addInitScript(
        ({ tenant, theme }) => {
          localStorage.setItem('olivares.lang', 'en')
          localStorage.setItem('olivares.theme', theme)
          localStorage.setItem(
            'olivares.tenant',
            JSON.stringify({ state: { activeTenant: tenant }, version: 0 }),
          )
        },
        { tenant, theme },
      )
      await page.goto('/login')
      await page.locator('#email').fill('demo@olivares.local')
      await page.locator('#password').fill('olivares-demo-estate')
      await page.getByRole('button', { name: /^sign in$/i }).click()
      await page.waitForURL((url) => !url.pathname.startsWith('/login'))
      mkdirSync(output, { recursive: true })
      const shot = async (name: string) => {
        const timing = await page.evaluate(() => {
          const navigation = performance.getEntriesByType('navigation')[0] as
            PerformanceNavigationTiming | undefined
          return {
            route: location.pathname,
            firstContentfulPaintMs: performance.getEntriesByName(
              'first-contentful-paint',
            )[0]?.startTime,
            domContentLoadedMs: navigation?.domContentLoadedEventEnd,
          }
        })
        writeFileSync(
          `${output}/${name}-${width}-${theme}.json`,
          JSON.stringify(timing, null, 2),
        )
        await page.screenshot({
          path: `${output}/${name}-${width}-${theme}.png`,
          fullPage: true,
        })
        expect(
          await page.evaluate(() => document.documentElement.scrollWidth),
        ).toBeLessThanOrEqual(width)
      }

      await page.goto('/operations')
      await expect(
        page.getByRole('heading', { name: 'Host', exact: true }),
      ).toBeVisible()
      await expect(
        page.getByText('Filesystems', { exact: true }).first(),
      ).toBeVisible()
      await shot('operations')
      for (const section of [
        'Host',
        'Memory',
        'Filesystems',
        'Live sessions',
        'Usage',
      ]) {
        await page
          .getByRole('heading', { name: section, exact: true })
          .evaluate((element) => element.scrollIntoView({ block: 'start' }))
        await shot(`operations-${section.toLowerCase().replaceAll(' ', '-')}`)
      }
      const disks = page.getByRole('figure', { name: 'Filesystems' })
      await disks.scrollIntoViewIfNeeded()
      await disks.getByRole('button', { name: 'Show as table' }).click()
      await expect(
        disks.getByRole('grid', { name: 'Filesystems' }),
      ).toBeVisible()
      await shot('operations-disks-table')
      await page.goto('/backups')
      const create = page.getByRole('button', {
        name: 'Create Backup',
        exact: true,
      })
      if (width === 390) {
        await page.getByTestId('page-actions-toggle').click()
      }
      await expect(create).toBeVisible()
      await shot('backups')
      const search = page.getByPlaceholder('Search backups...')
      await search.fill('no-matching-backup-for-community-check')
      await shot('backups-empty-search')
      await search.clear()
      await create.focus()
      await page.keyboard.press('Enter')
      await expect(page.getByRole('dialog')).toBeVisible()
      await shot('backup-create')
      await page.keyboard.press('Escape')
      await expect(page.getByRole('dialog')).toBeHidden()
      await expect(create).toBeFocused()
      await page.getByRole('button', { name: 'Restore', exact: true }).click()
      await expect(page.getByRole('dialog')).toBeVisible()
      await shot('backup-restore')
      await page.keyboard.press('Escape')
      await page.getByRole('tab', { name: 'Schedule', exact: true }).click()
      await expect(page.getByLabel('Enable automated backups')).toBeVisible()
      await shot('backup-schedule')
      await page
        .getByRole('button', { name: 'Save Schedule' })
        .scrollIntoViewIfNeeded()
      await shot('backup-schedule-controls')
      await page.goto('/updates')
      const check = page.getByRole('button', { name: 'Check again' })
      if (!(await check.isVisible())) {
        await page.getByTestId('page-actions-toggle').click()
      }
      await expect(check).toBeEnabled({ timeout: 60_000 })
      const checked = page.waitForResponse(
        (response) =>
          new URL(response.url()).pathname === '/v1/console/updates' &&
          response.request().method() === 'GET',
      )
      await check.click()
      expect((await checked).status()).toBe(200)
      await expect(check).toBeEnabled({ timeout: 60_000 })
      await shot('updates')
      await page.goto('/logs')
      await expect(
        page.getByRole('textbox', { name: 'Search in log messages' }),
      ).toBeVisible()
      await shot('logs')
      if (width === 390) {
        await page.getByTestId('page-actions-toggle').click()
      }
      await page.getByRole('button', { name: 'Pause auto-scroll' }).click()
      await page.getByRole('button', { name: 'Resume auto-scroll' }).click()
      await page.getByRole('button', { name: 'Clear log entries' }).click()
      if (width === 390) {
        await page.getByTestId('page-actions-toggle').click()
      }
      const logSearch = page.getByRole('textbox', {
        name: 'Search in log messages',
      })
      await logSearch.fill('no-matching-log-for-community-check')
      await expect(page.getByText('No log entries to display.')).toBeVisible()
      await shot('logs-empty-search')
      await logSearch.clear()
      await page.goto('/attestation')
      await expect(
        page.getByRole('heading', { name: 'Running binary (measured)' }),
      ).toBeVisible({ timeout: 30_000 })
      await shot('attestation')
      await page.getByRole('tab', { name: 'Provenance', exact: true }).click()
      await page
        .getByRole('heading', { name: 'SLSA build provenance', exact: true })
        .scrollIntoViewIfNeeded()
      await shot('attestation-provenance')
      await page
        .getByRole('heading', { name: 'OpenVEX statements', exact: true })
        .scrollIntoViewIfNeeded()
      await shot('attestation-advisories')
      // Deliberate transport loss exercises recoverable errors without inventing API data.
      for (const [name, path, endpoint] of [
        ['operations-error', '/operations', '**/v1/system/host'],
        ['backups-error', '/backups', '**/v1/console/dr/backups'],
        [
          'schedule-error',
          '/backups?tab=schedule',
          '**/v1/console/dr/schedule',
        ],
        ['updates-error', '/updates', '**/v1/console/updates'],
      ]) {
        await page.route(endpoint, (route) => route.abort('failed'))
        await page.goto(path)
        await expect(
          page.getByText(/failed|could not|unable/i).first(),
        ).toBeVisible({ timeout: 30_000 })
        await shot(name)
        await page.unroute(endpoint)
        const recovered = page.waitForResponse(
          (response) =>
            new URL(response.url()).pathname === endpoint.slice(2) &&
            response.request().method() === 'GET',
        )
        await page
          .getByRole('button', {
            name: name === 'updates-error' ? 'Check again' : 'Retry',
            exact: true,
          })
          .first()
          .click()
        expect((await recovered).status()).toBe(200)
      }
    })
  }
}
