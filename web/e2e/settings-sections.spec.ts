// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// SETTINGS HOLDS PERSONAL SECTIONS ONLY (0.5 one navigation), against a live `--seed-demo`
// engine. Tools and Files are places of the sidebar; Settings' old addresses
// for them land on those pages. Navigation checks use the live responses; the area
// capture matrix also injects unavailable and empty responses explicitly. Like
// console-keyboard-routes.spec.ts it needs the seeded estate (a demo login) and skips
// visibly without it; scripts/web-e2e-demo.sh runs it.
import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from './demo-estate'
import { writeFileSync } from 'node:fs'
import { signInFixture } from './fixture-sign-in'

const demoTenant = process.env.DEMO_TENANT ?? ''
const credentials = {
  email: 'demo@olivares.local',
  password: 'olivares-demo-estate',
}

const sectionList = (page: Page) =>
  page.getByRole('navigation', { name: 'Settings sections' })
const section = (page: Page) => new URL(page.url()).searchParams.get('section')

test.describe('Settings sections', () => {
  test.beforeEach(() => {
    test.skip(
      !demoTenant,
      'DEMO_TENANT not set — run this through scripts/web-e2e-demo.sh',
    )
  })

  test('lists no AI tools or Workspaces row, and their old addresses land on those pages', async ({
    page,
  }) => {
    await signInFixture(page, credentials, 20_000)
    await page.goto('/settings')
    const rows = sectionList(page)
    await expect(rows).toBeVisible()
    // The list is buttons, but for the Vault: a page of its own, listed under You where it
    // opens (settings-section-navigation.tsx). No other row is a link to another route.
    const links = rows.getByRole('link')
    await expect(links).toHaveCount(1)
    await expect(links).toHaveAttribute('href', '/vault')
    for (const name of ['AI tools', 'Workspaces', 'Updates'])
      await expect(rows.getByRole('button', { name })).toHaveCount(0)

    // The setup wizard's "Add an API key" address keeps its form request across the move.
    await page.goto(
      '/settings?section=aiTools&add=anthropic&returnTo=%2Fonboarding',
    )
    await expect(page).toHaveURL(
      /\/providers\?(?=.*add=anthropic)(?=.*returnTo=%2Fonboarding)/,
    )
    await page.goto('/settings?section=workspaces')
    await expect(page).toHaveURL(/\/workspace$/)
    // A replace: Back leaves for the page before, never the retired address.
    await page.goBack()
    expect(section(page)).not.toBe('workspaces')
  })

  test('the command palette opens AI tools as its own page', async ({
    page,
  }) => {
    await signInFixture(page, credentials, 20_000)
    await page.goto('/settings')
    await expect(sectionList(page)).toBeVisible()
    // The palette's own field, once it holds focus: Settings draws selects of its own, and a
    // key pressed before the shell listens opens nothing.
    const field = page.getByRole('dialog').getByRole('combobox')
    await expect(async () => {
      if (!(await field.isVisible()))
        await page.keyboard.press('ControlOrMeta+k')
      await expect(field).toBeFocused({ timeout: 2_000 })
    }).toPass({ timeout: 15_000 })
    await field.fill('AI tools')
    await expect(
      page.locator('[role=option][data-value^="settings:aiTools "]'),
    ).toHaveCount(0)
    await page.locator('[role=option][data-value^="view:agent-tools "]').click()
    await expect(page).toHaveURL(/\/agent-tools$/)
  })

  test('Edition and Modules are two sections of this installation', async ({
    page,
  }) => {
    await signInFixture(page, credentials, 20_000)
    await page.goto('/settings')
    const rows = sectionList(page)
    await rows.getByRole('button', { name: 'Edition', exact: true }).click()
    expect(section(page)).toBe('edition')
    await expect(
      page.getByRole('heading', { level: 1, name: 'Edition', exact: true }),
    ).toBeVisible()
    await expect(page.locator('[data-slot="modules-settings"]')).toHaveCount(0)

    await rows.getByRole('button', { name: 'Modules', exact: true }).click()
    expect(section(page)).toBe('modules')
    await expect(
      page.getByRole('heading', { level: 1, name: 'Modules', exact: true }),
    ).toBeVisible()
    const modules = page.locator('[data-slot="modules-settings"]')
    await expect(modules.getByRole('switch').first()).toBeVisible()
    await expect(modules.getByRole('button', { name: /^Apply/ })).toBeVisible()
  })

  const views = [
    { name: '1280', width: 1280, height: 900 },
    { name: '390', width: 390, height: 844 },
  ] as const
  for (const view of views) {
    for (const colorScheme of ['light', 'dark'] as const) {
      test(`captures and axe at ${view.name} px, ${colorScheme}`, async ({
        page,
      }, testInfo) => {
        await page.setViewportSize({ width: view.width, height: view.height })
        await page.emulateMedia({ colorScheme })
        await signInFixture(page, credentials, 20_000)
        const found: Record<string, string[]> = {}
        // The nodes behind each violation, kept in the evidence so a failure names its element.
        const nodes: Record<string, string[]> = {}
        // The hosted section, and each room at its own route (which stays published).
        for (const [name, path] of [
          ['settings-setup', '/settings?section=setup'],
          ['page-providers', '/providers'],
          ['page-workspace', '/workspace'],
          ['page-onboarding', '/onboarding'],
        ] as const) {
          await page.goto(path)
          // The room has painted once its title is in the top bar (the page's one h1 since
          // the A2 shell, outside #main-content).
          await expect(
            page.getByRole('heading', { level: 1 }).first(),
          ).toBeVisible({ timeout: 20_000 })
          // Let the room's first reads settle before the capture.
          await page.waitForTimeout(1_500)
          await page.screenshot({
            path: testInfo.outputPath(
              `${name}-${view.name}-${colorScheme}.png`,
            ),
            fullPage: true,
          })
          const result = await new AxeBuilder({ page })
            .include('#main-content')
            .withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa'])
            .analyze()
          found[name] = result.violations.map((v) => v.id).sort()
          nodes[name] = result.violations.flatMap((v) =>
            v.nodes.map((n) => `${v.id}: ${n.target.join(' ')}`),
          )
        }
        writeFileSync(
          testInfo.outputPath(`axe-${view.name}-${colorScheme}.json`),
          JSON.stringify({ found, nodes }, null, 2),
        )
        // The hosted section and every route are axe clean, at both widths and in both schemes.
        for (const name of Object.keys(found)) {
          expect(nodes[name], `axe violations on ${name}`).toEqual([])
        }
      })
    }
  }
})

for (const width of [1440, 390]) {
  for (const colorScheme of ['light', 'dark'] as const) {
    test(`Settings area captures ${width} ${colorScheme}`, async ({
      page,
    }, testInfo) => {
      test.skip(!demoTenant, 'Run through scripts/web-e2e-demo.sh')
      test.setTimeout(180_000)
      await page.setViewportSize({ width, height: width === 390 ? 844 : 900 })
      await page.emulateMedia({ colorScheme })
      await page.addInitScript(
        ({ tenant, theme }) => {
          localStorage.setItem(
            'olivares.tenant',
            JSON.stringify({ state: { activeTenant: tenant }, version: 0 }),
          )
          localStorage.setItem('olivares.lang', 'en')
          localStorage.setItem('olivares.theme', theme)
        },
        { tenant: demoTenant, theme: colorScheme },
      )
      await signInFixture(page, credentials, 20_000)
      const firstPaint: Record<string, number | null> = {}
      for (const section of [
        'general',
        'newSessions',
        'notifications',
        'keyboard',
        'permissions',
        'signIn',
        'serverAddress',
        'edition',
        'modules',
        'sessionIdle',
        'tracing',
        'signing',
        'about',
      ]) {
        await page.goto(`/settings?section=${section}`)
        await expect(
          page.getByRole('heading', { level: 1 }).first(),
        ).toBeVisible()
        await expect(
          page.locator('#main-content').getByText('Loading…', { exact: true }),
        ).toHaveCount(0)
        await page.evaluate(() => document.fonts.ready.then(() => undefined))
        await page.screenshot({
          path: testInfo.outputPath(`${section}-${width}-${colorScheme}.png`),
          fullPage: true,
        })
        firstPaint[section] = await page.evaluate(
          () =>
            performance.getEntriesByName('first-contentful-paint')[0]
              ?.startTime ?? null,
        )
        expect
          .soft(
            await page.evaluate(
              () => document.documentElement.scrollWidth <= innerWidth,
            ),
            `${section} fits the viewport`,
          )
          .toBe(true)
        if (section === 'general') {
          const inset = await page
            .getByRole('radiogroup', { name: 'Theme', exact: true })
            .evaluate((group) => {
              const box = group.closest('[data-slot="boxed-list"]')!
              return (
                group.getBoundingClientRect().left -
                box.getBoundingClientRect().left
              )
            })
          expect
            .soft(
              inset,
              'Theme cards have the same inset as other settings rows',
            )
            .toBeGreaterThanOrEqual(16)
        }
      }
      writeFileSync(
        testInfo.outputPath(`first-paint-${width}-${colorScheme}.json`),
        JSON.stringify(firstPaint, null, 2),
      )
      for (const [name, path] of [
        ['vault', '/vault'],
        ['api-keys', '/settings?section=signIn#api-keys'],
      ] as const) {
        await page.goto(path)
        await expect(
          page.getByRole('heading', { level: 1 }).first(),
        ).toBeVisible()
        await expect(
          page.locator('#main-content').getByText('Loading…', { exact: true }),
        ).toHaveCount(0)
        await page.screenshot({
          path: testInfo.outputPath(`${name}-${width}-${colorScheme}.png`),
          fullPage: true,
        })
      }
      await page.goto('/vault')
      const noteName = `settings-check-${width}-${colorScheme}`
      await page.getByRole('button', { name: 'Add item', exact: true }).click()
      const dialog = page.getByRole('dialog')
      // By its accessible name: a required field's label also paints a `*`, hidden from
      // assistive technology, that the label's raw text still holds.
      await dialog
        .getByRole('textbox', { name: 'Name', exact: true })
        .fill(noteName)
      await dialog.getByRole('radio', { name: 'Note', exact: true }).click()
      await dialog
        .getByRole('textbox', { name: 'Note', exact: true })
        .fill('A public test note.')
      await page.screenshot({
        path: testInfo.outputPath(`vault-add-${width}-${colorScheme}.png`),
        fullPage: true,
      })
      await dialog.getByRole('button', { name: 'Save', exact: true }).click()
      await expect(dialog).toHaveCount(0)
      await page
        .getByRole('button', { name: `Open ${noteName}`, exact: true })
        .click()
      await expect(
        dialog.getByRole('button', { name: 'Reveal', exact: true }),
      ).toBeVisible()
      await page.screenshot({
        path: testInfo.outputPath(`vault-locked-${width}-${colorScheme}.png`),
        fullPage: true,
      })
      await dialog.getByRole('button', { name: 'Reveal', exact: true }).click()
      await dialog.getByRole('button', { name: 'Edit', exact: true }).click()
      await dialog
        .getByRole('textbox', { name: 'Note', exact: true })
        .fill('An updated public test note.')
      await dialog.getByRole('button', { name: 'Save', exact: true }).click()
      await expect(dialog).toHaveCount(0)
      await page
        .getByRole('button', { name: `Actions for ${noteName}`, exact: true })
        .click()
      await page.getByRole('menuitem', { name: 'Delete', exact: true }).click()
      await page
        .getByRole('dialog')
        .getByRole('button', { name: 'Delete', exact: true })
        .click()
      await expect(
        page.getByRole('button', { name: `Open ${noteName}`, exact: true }),
      ).toHaveCount(0)
      // Fault injection exercises the real binary's error UI without stopping its server.
      for (const [name, path, endpoint] of [
        ['license', '/settings?section=edition', '**/v1/console/license'],
        ['vault', '/vault', '**/v1/console/secrets?*'],
        ['api-keys', '/settings?section=signIn#api-keys', '**/v1/tokens?*'],
      ] as const) {
        await page.route(endpoint, (route) =>
          route.fulfill({
            status: 503,
            contentType: 'application/json',
            body: JSON.stringify({
              error: {
                code: 'unavailable',
                message: 'The service is unavailable.',
              },
            }),
          }),
        )
        await page.goto(path)
        // The console first, then its answer to the failure: on a loaded host the Business
        // console's boot alone has taken more than the 15 s the retry is given.
        await expect(page.locator('#main-content')).toBeVisible({
          timeout: 30_000,
        })
        await expect(
          page.getByRole('button', { name: /retry|try again/i }).first(),
        ).toBeVisible({ timeout: 15_000 })
        await page.screenshot({
          path: testInfo.outputPath(
            `${name}-injected-error-${width}-${colorScheme}.png`,
          ),
          fullPage: true,
        })
        await page.unroute(endpoint)
      }
      for (const [name, path, endpoint, body, title] of [
        [
          'vault',
          '/vault',
          '**/v1/console/secrets?*',
          { secrets: [], sealer_available: true },
          'Your vault is empty',
        ],
        [
          'api-keys',
          '/settings?section=signIn#api-keys',
          '**/v1/tokens?*',
          { items: [], has_more: false },
          'No API keys',
        ],
      ] as const) {
        await page.route(endpoint, (route) => route.fulfill({ json: body }))
        await page.goto(path)
        // The console first, as for the injected failures above, then its empty state.
        await expect(page.locator('#main-content')).toBeVisible({
          timeout: 30_000,
        })
        await expect(page.getByText(title, { exact: true })).toBeVisible({
          timeout: 15_000,
        })
        await page.screenshot({
          path: testInfo.outputPath(
            `${name}-injected-empty-${width}-${colorScheme}.png`,
          ),
          fullPage: true,
        })
        await page.unroute(endpoint)
      }
    })
  }
}
