// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The supply chain of /attestation renders the engine's read of every component
// (GET /v1/attestation/components) and its figures keep to their cells in every language. The
// vulnerabilities figure is the count of verified findings, on one line; its five severities are
// the caption and wrap inside the cell. A sentence of five severities in the 26px figure grew
// to several lines and was clipped by the strip in German, Russian and Portuguese. Measured in a
// real browser, because jsdom has no layout: every text line of the cell is asked for its client
// rects, and a rect outside the cell is clipped text. The table and figures it now draws are
// held to the WCAG 2.2 AA rules the console's axe pass runs, serious violations included.
import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { attestationComponents, fixtureFor } from './fixtures'

const LOCALES = ['de', 'en', 'pt', 'ru'] as const
const WIDTHS = [390, 1280] as const

// The figure the engine's answer gives: every severity of every verified component.
const FINDINGS = attestationComponents.components.reduce((acc, c) => {
  const s = c.observations?.severity
  return s ? acc + s.critical + s.high + s.medium + s.low + s.unknown : acc
}, 0)

async function mockApi(page: Page, lang: string) {
  await page.route('**/v1/**', async (route) => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/stream'))
      return route.fulfill({
        contentType: 'text/event-stream',
        body: ': connected\n\n',
      })
    const value = path.endsWith('/auth/browser-session')
      ? {
          csrf_token: 'fixture-csrf',
          session_id: 'fixture-session',
          expires_at: '2030-01-01T00:00:00Z',
        }
      : (fixtureFor(path) ?? { items: [], has_more: false })
    await route.fulfill({
      contentType: 'application/json',
      body: JSON.stringify(value),
    })
  })
  await page.addInitScript((lng) => {
    localStorage.setItem(
      'olivares.tenant',
      JSON.stringify({ state: { activeTenant: 't-demo' }, version: 0 }),
    )
    localStorage.setItem('olivares.lang', lng)
  }, lang)
}

for (const lang of LOCALES) {
  for (const width of WIDTHS) {
    test(`the supply chain figures keep to their cells in ${lang} at ${width}`, async ({
      browser,
    }) => {
      const context = await browser.newContext({
        viewport: { width, height: 900 },
      })
      const page = await context.newPage()
      const errors: string[] = []
      page.on('pageerror', (error) => errors.push(error.message))
      try {
        await mockApi(page, lang)
        await page.goto('/attestation')
        // A detection that fell back to English would measure English and pass.
        await expect(page.locator('html')).toHaveAttribute('lang', lang)
        const summary = page.locator('[data-slot="supply-summary"]')
        await summary.waitFor()
        await page.evaluate(() => document.fonts.ready)
        // Every component the engine listed is a row of the table.
        await expect(summary.locator('tbody tr')).toHaveCount(
          attestationComponents.components.length,
        )
        // The fourth figure is the vulnerabilities one.
        const cell = summary.locator('[data-slot="figure"]').nth(3)
        const measured = await cell.evaluate((el) => {
          const box = el.getBoundingClientRect()
          const value = el.children[1] as HTMLElement
          const lineTops = (node: Node) => {
            const range = document.createRange()
            range.selectNodeContents(node)
            return new Set(
              [...range.getClientRects()].map((r) => Math.round(r.top)),
            ).size
          }
          const outside: string[] = []
          const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT)
          for (let n = walker.nextNode(); n; n = walker.nextNode()) {
            const range = document.createRange()
            range.selectNodeContents(n)
            for (const r of range.getClientRects())
              if (r.left < box.left - 0.5 || r.right > box.right + 0.5)
                outside.push(n.textContent ?? '')
          }
          return {
            value: value.textContent,
            valueLines: lineTops(value),
            outside,
          }
        })
        expect(measured.value).toBe(String(FINDINGS))
        expect(measured.valueLines, 'the figure is one line').toBe(1)
        expect(measured.outside, 'text painted outside its cell').toEqual([])
        await expect(
          cell.locator('[data-slot="supply-severity"]'),
        ).toBeVisible()
        const axe = await new AxeBuilder({ page })
          .include('[data-slot="supply-summary"]')
          .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
          .analyze()
        expect(
          axe.violations
            .filter((v) => v.impact === 'critical' || v.impact === 'serious')
            .map(
              (v) =>
                `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`,
            ),
          'critical or serious axe violations in the supply chain',
        ).toEqual([])
        expect(errors).toEqual([])
      } finally {
        await context.close()
      }
    })
  }
}
