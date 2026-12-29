// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, test, type Page } from '@playwright/test'
import { fixtureFor } from './fixtures'

// Keyboard focus shows a ring (WCAG 2.2 SC 2.4.7), the one ring: 2 px of the
// focus tone, 2 px off the element (CONCEPT.md, Accessibility). The Button and the Switch hide
// the browser's outline (`outline-none`) and take it back with the `focus-ring` utility; every
// other element draws the global `:focus-visible` rule. No container cuts the ring off.
// VISUAL_PORT=5217 pnpm exec playwright test -c playwright.visual.config.ts focus-ring.spec.ts

// A button that hides the browser's outline and draws its own.
const OWN_OUTLINE = 'button.outline-none.focus-ring'

// The real shell, signed in, with synthetic HTTP only.
async function prepare(page: Page, baseURL: string | undefined) {
  await page.route('**/*', (route) => {
    const url = new URL(route.request().url())
    if (url.origin !== baseURL) return route.abort()
    if (!url.pathname.startsWith('/v1/')) return route.continue()
    if (url.pathname.endsWith('/stream')) {
      return route.fulfill({
        contentType: 'text/event-stream',
        body: ': connected\n\n',
      })
    }
    return route.fulfill({
      json: fixtureFor(url.pathname) ?? { items: [], has_more: false },
    })
  })
  await page.addInitScript(() => {
    localStorage.setItem('olivares.lang', 'en')
    localStorage.setItem(
      'olivares.tenant',
      JSON.stringify({ state: { activeTenant: 't-demo' }, version: 0 }),
    )
  })
}

// Press Tab (keyboard focus is what `:focus-visible` matches) until the focused
// element matches `selector`, and return it.
async function tabUntil(page: Page, selector: string) {
  for (let tabs = 0; tabs < 80; tabs++) {
    await page.keyboard.press('Tab')
    const hit = await page.evaluate(
      (s) => document.activeElement?.matches(s) ?? false,
      selector,
    )
    if (hit) return page.locator(':focus')
  }
  throw new Error(`Tab never reached ${selector}`)
}

test.beforeEach(async ({ page, baseURL }) => {
  await prepare(page, baseURL)
})

test('Tab from the top reaches a button and paints its 2 px outline', async ({
  page,
}) => {
  await page.goto('/settings')
  await expect(page.getByRole('switch').first()).toBeVisible()
  const button = await tabUntil(page, OWN_OUTLINE)
  await expect(button).not.toHaveCSS('outline-style', 'none')
  await expect(button).toHaveCSS('outline-width', '2px')
})

test('a Settings switch paints its 2 px outline under keyboard focus', async ({
  page,
}) => {
  await page.goto('/settings?section=newSessions')
  await expect(page.getByRole('switch').first()).toBeVisible()
  const toggle = await tabUntil(page, '[data-slot="switch"]')
  await expect(toggle).not.toHaveCSS('outline-style', 'none')
  await expect(toggle).toHaveCSS('outline-width', '2px')
})

test('the dialog close button paints the same ring under keyboard focus', async ({
  page,
}) => {
  await page.goto('/sessions?newSession=1')
  await expect(page.getByRole('dialog')).toBeVisible()
  const close = await tabUntil(page, '[role="dialog"] > button:last-child')
  await expect(close).toHaveAccessibleName('Close')
  await expect(close).toHaveCSS('outline-width', '2px')
  await expect(close).toHaveCSS('outline-offset', '2px')
})

// What the focused element paints, and the first container that cuts the ring off: an
// ancestor that clips (overflow other than visible) while the element itself sits wholly
// inside it, so the 2 px offset plus the 2 px outline would fall outside its box.
async function ringAtFocus(page: Page) {
  return page.evaluate(() => {
    const el = document.activeElement as HTMLElement | null
    if (!el || el === document.body) return null
    const style = getComputedStyle(el)
    const name = (
      el.getAttribute('aria-label') ||
      el.textContent ||
      el.getAttribute('placeholder') ||
      ''
    )
      .trim()
      .slice(0, 40)
    const what = `${el.tagName.toLowerCase()}[${el.getAttribute('role') ?? ''}] «${name}»`
    const r = el.getBoundingClientRect()
    let cutBy = ''
    if (r.width > 0 && r.height > 0) {
      // How far the ring reaches outside the element: its offset plus its width (none for the
      // tab panel's inset ring, index.css).
      const reach = Math.max(
        0,
        parseFloat(style.outlineOffset) + parseFloat(style.outlineWidth),
      )
      for (
        let a = el.parentElement;
        a && a !== document.documentElement;
        a = a.parentElement
      ) {
        const cs = getComputedStyle(a)
        const clips = (v: string) => v !== 'visible'
        const box = a.getBoundingClientRect()
        const inside =
          r.left >= box.left &&
          r.right <= box.right &&
          r.top >= box.top &&
          r.bottom <= box.bottom
        if (!inside) continue
        const cutX =
          clips(cs.overflowX) &&
          (r.left - reach < box.left || r.right + reach > box.right)
        const cutY =
          clips(cs.overflowY) &&
          (r.top - reach < box.top || r.bottom + reach > box.bottom)
        if (cutX || cutY) {
          const side = [
            r.left - reach < box.left && cutX
              ? `left ${Math.round(r.left - box.left)}`
              : '',
            r.right + reach > box.right && cutX
              ? `right ${Math.round(box.right - r.right)}`
              : '',
            r.top - reach < box.top && cutY
              ? `top ${Math.round(r.top - box.top)}`
              : '',
            r.bottom + reach > box.bottom && cutY
              ? `bottom ${Math.round(box.bottom - r.bottom)}`
              : '',
          ].filter(Boolean)
          cutBy = `${a.tagName.toLowerCase()}[data-slot=${a.getAttribute('data-slot') ?? ''}].${String(a.className).split(' ').slice(0, 4).join('.')} (${cs.overflowX}/${cs.overflowY}; room ${side.join(', ')} px)`
          break
        }
      }
    }
    return {
      what,
      role: el.getAttribute('role') ?? '',
      width: style.outlineWidth,
      offset: style.outlineOffset,
      style: style.outlineStyle,
      cutBy,
    }
  })
}

for (const route of ['/', '/sessions', '/settings', '/governance']) {
  test(`every keyboard stop on ${route} draws the 2 px ring 2 px off, uncut`, async ({
    page,
  }) => {
    // A busy machine takes a minute to draw the page, and sixty stops after it take a while too.
    test.slow()
    await page.goto(route)
    // The page's heading and the end of its first reads say that the page is there. A quiet
    // network does not: on a busy machine it comes while the browser still runs the modules,
    // and Tab then reaches nothing.
    await expect(page.locator('h1').first()).toBeAttached({ timeout: 60_000 })
    await expect(page.locator('main [aria-busy="true"]')).toHaveCount(0)
    const wrong: string[] = []
    let stops = 0
    for (let tabs = 0; tabs < 60; tabs++) {
      await page.keyboard.press('Tab')
      const ring = await ringAtFocus(page)
      if (!ring) continue
      stops++
      // A tab panel that fills its frame draws the ring inside it (index.css).
      const offset = ring.role === 'tabpanel' ? '-2px' : '2px'
      if (
        ring.style === 'none' ||
        ring.width !== '2px' ||
        ring.offset !== offset
      ) {
        wrong.push(
          `${ring.what}: outline ${ring.style} ${ring.width}, offset ${ring.offset}`,
        )
      } else if (ring.cutBy) {
        wrong.push(`${ring.what}: the ring is cut off by ${ring.cutBy}`)
      }
    }
    expect(stops, 'Tab reached focusable elements').toBeGreaterThan(5)
    expect([...new Set(wrong)]).toEqual([])
  })
}
