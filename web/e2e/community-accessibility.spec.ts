// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import AxeBuilder from '@axe-core/playwright'
import { expect, test } from '@playwright/test'
import { openWorkingFold } from './open-working-fold'

test.use({ trace: 'off' })

// Live Community surfaces: no request interception or paid-feature fixtures.
const places = [
  '/now',
  '/sessions',
  '/agent-tools',
  '/providers',
  '/provider-profiles',
  '/workspace',
  '/permissions',
  '/audit',
  '/logs',
  '/settings',
  '/settings?section=keyboard',
  '/settings?section=workspaces',
]

for (const theme of ['light', 'dark'] as const) {
  for (const width of [1440, 390]) {
    test(`Community accessibility ${theme} ${width}`, async ({
      page,
    }, info) => {
      test.setTimeout(240_000)
      expect(
        process.env.DEMO_TENANT,
        'run with scripts/web-e2e-demo.sh',
      ).toBeTruthy()
      await page.setViewportSize({ width: 1440, height: 844 })
      await page.addInitScript((theme) => {
        localStorage.setItem('olivares.theme', theme)
        localStorage.setItem('olivares.lang', 'en')
      }, theme)
      await page.goto('/login')
      await page.locator('input[type=email]').fill('demo@olivares.local')
      await page.locator('input[type=password]').fill('olivares-demo-estate')
      await page.locator('button[type=submit]').click()
      await page.waitForURL((url) => !url.pathname.startsWith('/login'))
      // Read the server-authorized navigation at desktop width before checking the phone.
      const navigation = page.getByRole('navigation', {
        name: 'Main navigation',
        exact: true,
      })
      await expect(navigation).toBeVisible()
      const offered = await navigation
        .locator('a[href]')
        .evaluateAll((links) =>
          links
            .map((link) => link.getAttribute('href')!)
            .filter((href) => href.startsWith('/')),
        )
      await page.goto('/sessions')
      await openWorkingFold(page)
      const row = page.getByTestId('rail-row').first()
      await expect(row).toBeVisible()
      const address = await row.getAttribute('data-address')
      expect(address, 'the seeded session has an address').toBeTruthy()
      const session = `/sessions?session=${encodeURIComponent(address!)}`
      const communityPlaces = [
        ...new Set([
          ...places,
          ...offered,
          `${session}&pane=narrative`,
          `${session}&pane=context&evidence=activity`,
          `${session}&pane=context&panel=files`,
        ]),
      ]
      await page.setViewportSize({ width, height: 844 })
      for (const [index, place] of communityPlaces.entries()) {
        await page.goto(place)
        const main = page.locator('#main-content')
        await expect(main).toBeVisible()
        await expect(main.locator('[aria-busy="true"]')).toHaveCount(0)
        await expect(
          main.getByRole('status', { name: 'Loading…' }),
        ).toHaveCount(0)
        await page.evaluate(() => document.fonts.ready)
        expect.soft(new URL(page.url()).pathname, place).not.toBe('/login')
        await page.screenshot({
          path: info.outputPath(`${index}-${theme}-${width}.png`),
          fullPage: true,
        })
        const axe = await new AxeBuilder({ page })
          .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
          .analyze()
        await info.attach(`${index}-axe`, {
          body: JSON.stringify(
            { place, theme, width, violations: axe.violations },
            null,
            2,
          ),
          contentType: 'application/json',
        })
        expect
          .soft(
            axe.violations.filter((v) =>
              ['serious', 'critical'].includes(v.impact ?? ''),
            ),
            place,
          )
          .toEqual([])
        expect
          .soft(
            await page.evaluate(
              () => document.documentElement.scrollWidth <= innerWidth,
            ),
            `${place}: horizontal overflow`,
          )
          .toBe(true)
        const smallText = await main.evaluate((root) => {
          const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
          const failures: string[] = []
          while (walker.nextNode()) {
            const text = walker.currentNode
            const parent = text.parentElement
            if (
              !text.textContent?.trim() ||
              !parent ||
              parent.closest('[aria-hidden="true"]')
            )
              continue
            const rect = parent.getBoundingClientRect()
            if (!rect.width || !rect.height) continue
            if (parseFloat(getComputedStyle(parent).fontSize) < 12)
              failures.push(text.textContent.trim().slice(0, 80))
          }
          return failures
        })
        expect.soft(smallText, `${place}: text below 12 px`).toEqual([])
        if (width < 1100) {
          const toggle = page
            .locator(
              '[data-slot="topbar"] button[aria-pressed][title^="Show "]',
            )
            .first()
          if (await toggle.isVisible()) {
            // Reach the trigger through the real tab order before activating it.
            for (let tab = 0; tab < 120; tab++) {
              await page.keyboard.press('Tab')
              if (await toggle.evaluate((el) => el === document.activeElement))
                break
            }
            await expect(toggle).toBeFocused()
            await page.keyboard.press('Enter')
            const panel = page.locator('[data-slot="side-panel"]')
            await expect(panel).toBeVisible()
            await page.screenshot({
              path: info.outputPath(`${index}-panel-${theme}-${width}.png`),
            })
            const overlayAxe = await new AxeBuilder({ page })
              .withTags([
                'wcag2a',
                'wcag2aa',
                'wcag21a',
                'wcag21aa',
                'wcag22aa',
              ])
              .analyze()
            await info.attach(`${index}-panel-axe`, {
              body: JSON.stringify(
                {
                  place,
                  theme,
                  width,
                  overlay: true,
                  violations: overlayAxe.violations,
                },
                null,
                2,
              ),
              contentType: 'application/json',
            })
            expect
              .soft(
                overlayAxe.violations.filter((v) =>
                  ['serious', 'critical'].includes(v.impact ?? ''),
                ),
                `${place}: overlay axe`,
              )
              .toEqual([])
            for (let tab = 0; tab < 8; tab++) {
              expect
                .soft(
                  await panel.evaluate((el) =>
                    el.contains(document.activeElement),
                  ),
                  `${place}: panel contains focus`,
                )
                .toBe(true)
              await page.keyboard.press(tab % 2 ? 'Shift+Tab' : 'Tab')
            }
            await page.keyboard.press('Escape')
            await expect.soft(toggle).toBeFocused()
          }
        }
        // Check the actual browser tab order and painted bounds, not DOM tabindex alone.
        for (let tab = 0; tab < 25; tab++) {
          await page.keyboard.press('Tab')
          const focus = await page.evaluate(() => {
            const el = document.activeElement as HTMLElement
            const r = el.getBoundingClientRect()
            return {
              tag: el.tagName,
              width: r.width,
              height: r.height,
              left: r.left,
              right: r.right,
            }
          })
          if (focus.tag === 'BODY') continue
          expect
            .soft(focus.width, `${place}: focus has width`)
            .toBeGreaterThan(0)
          expect
            .soft(focus.height, `${place}: focus has height`)
            .toBeGreaterThan(0)
          expect
            .soft(focus.left, `${place}: focus left`)
            .toBeGreaterThanOrEqual(0)
          expect
            .soft(focus.right, `${place}: focus right`)
            .toBeLessThanOrEqual(width + 1)
        }
      }
    })
  }
}
