// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The edition line's two ways on are words of its sentence. On a 390 px phone they wrapped as
// padded boxes of a button's height, leaving «, or see» and «.» apart from their links. Measured
// in a real browser, because jsdom has no layout: on Administration > Connections below
// Olivares AI Business, with the license expired (so the expired banner shows above it), at
// 390 and 1280 px in light and dark, each link paints on one line, inline, with no padding and
// no taller than the text around it; the words after each link start on the link's own line;
// nothing scrolls sideways; the banner names no control; and axe finds nothing at WCAG 2.2 AA.
import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { fixtureFor, serverInfo } from './fixtures'

async function expiredBelowBusiness(page: Page, origin: string, theme: string) {
  await page.route('**/*', async (route) => {
    const url = new URL(route.request().url())
    if (url.origin !== origin) return route.abort()
    if (!url.pathname.startsWith('/v1/')) return route.continue()
    if (url.pathname.endsWith('/stream'))
      return route.fulfill({
        contentType: 'text/event-stream',
        body: ': connected\n\n',
      })
    const body = url.pathname.endsWith('/server-info')
      ? {
          ...serverInfo,
          licensed_edition: 'community',
          license: {
            status: 'expired',
            licensee: 'Demo Org',
            expires_at: '2026-10-01T00:00:00Z',
          },
        }
      : (fixtureFor(url.pathname) ?? { items: [], has_more: false })
    await route.fulfill({ json: body })
  })
  await page.addInitScript((theme) => {
    localStorage.setItem('olivares.theme', theme)
    localStorage.setItem('olivares.lang', 'en')
    localStorage.setItem(
      'olivares.session',
      JSON.stringify({
        state: {
          token: 'olvs_demo',
          sessionId: 's1',
          expiresAt: '2030-01-01T00:00:00Z',
        },
        version: 0,
      }),
    )
    localStorage.setItem(
      'olivares.tenant',
      JSON.stringify({ state: { activeTenant: 't-demo' }, version: 0 }),
    )
  }, theme)
}

for (const theme of ['light', 'dark']) {
  for (const width of [390, 1280]) {
    test(`the edition line's links wrap as words at ${width} px, ${theme}`, async ({
      page,
      baseURL,
    }) => {
      await page.setViewportSize({ width, height: 900 })
      await expiredBelowBusiness(page, baseURL!, theme)
      await page.goto('/connections')
      const note = page.locator('[data-slot="edition-note"]')
      await expect(note).toContainText('Olivares AI Business')
      const banner = page.locator('[data-slot="license-expiry-notice"]')
      await expect(banner).toContainText(
        'The inference proxy stops too, with its guardrails and data rules.',
      )
      await expect(banner).not.toContainText(/control/i)

      for (const name of ['Settings > Edition', 'olivares.ai/pricing']) {
        const link = note.getByRole('link', { name })
        await expect(link).toBeVisible()
        const geometry = await link.evaluate((a) => {
          const style = getComputedStyle(a)
          const rects = [...a.getClientRects()]
          // The first character after the link: «,» after Settings > Edition, «.» after pricing.
          let next = a.nextSibling
          while (next && !(next.textContent ?? '').trim())
            next = next.nextSibling
          let after: DOMRect | null = null
          if (next && next.nodeType === Node.TEXT_NODE) {
            const text = next.textContent ?? ''
            const start = text.search(/\S/)
            const range = document.createRange()
            range.setStart(next, start)
            range.setEnd(next, start + 1)
            after = range.getClientRects()[0] ?? null
          }
          const line = parseFloat(getComputedStyle(a.parentElement!).lineHeight)
          const last = rects[rects.length - 1]
          return {
            display: style.display,
            padding: [style.paddingLeft, style.paddingRight],
            lines: rects.length,
            height: last.height,
            line,
            sameLine: after
              ? Math.abs(after.top - last.top) < last.height / 2
              : true,
            right: Math.max(...rects.map((r) => r.right)),
          }
        })
        expect(geometry.display, name).toBe('inline')
        expect(geometry.padding, name).toEqual(['0px', '0px'])
        expect(geometry.lines, name).toBe(1)
        expect(geometry.height, name).toBeLessThanOrEqual(geometry.line + 1)
        expect(geometry.sameLine, name).toBe(true)
        expect(geometry.right, name).toBeLessThanOrEqual(width)
      }

      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth - window.innerWidth,
      )
      expect(overflow).toBeLessThanOrEqual(0)

      const axe = await new AxeBuilder({ page })
        .include('[data-slot="edition-note"]')
        .include('[data-slot="license-expiry-notice"]')
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
        .analyze()
      expect(axe.violations).toEqual([])

      await page.screenshot({
        path: test.info().outputPath(`edition-note-${width}-${theme}.png`),
        fullPage: false,
      })
    })
  }
}
