// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE NAVIGATION AND THE OVERVIEW HEADER IN A REAL BROWSER (, the one left navigation of
// 0.5, its 0.7 places), on the seeded demo engine scripts/web-e2e-demo.sh boots. What jsdom
// cannot measure is measured here: the Overview header keeps its height while the page loads,
// the search hint names this platform's key, the left navigation shows Sessions, Files and Tools
// then Settings with the administrative places one level under it, cuts no label and folds
// from the keyboard, the narrow drawer holds the same
// places, and a retired area directory keeps its query and hash.
//
// With CAPTURE_DIR set it also photographs the navigation at 1440 px and its drawer at 390 px
// (light), and Sessions at 1280 and 1920 px (dark), for the review.
//
// ⛔ THE DEMO GUARD: without DEMO_TENANT this would grade the login page; it skips instead.
import { expect, test, type Page } from './demo-estate'
import { existsSync, mkdirSync, readdirSync } from 'node:fs'
import { resolve } from 'node:path'

const demoTenant = process.env.DEMO_TENANT ?? ''
const captureDir = process.env.CAPTURE_DIR
  ? resolve(process.env.CAPTURE_DIR)
  : ''
const EMAIL = 'demo@olivares.local'
const PASSWORD = 'olivares-demo-estate'

/** Pin the language, the theme and the demo organization before the first document. */
async function prefer(page: Page, theme: 'light' | 'dark') {
  await page.addInitScript(
    ([t, tenant]) => {
      window.localStorage.setItem('olivares.theme', t)
      window.localStorage.setItem('olivares.lang', 'en')
      window.localStorage.setItem(
        'olivares.tenant',
        JSON.stringify({ state: { activeTenant: tenant }, version: 0 }),
      )
    },
    [theme, demoTenant],
  )
}

async function signIn(page: Page) {
  await page.goto('/login')
  await expect(page.locator('input[type=password]')).toHaveCount(1)
  await page.locator('input[type=email]').first().fill(EMAIL)
  await page.locator('input[type=password]').first().fill(PASSWORD)
  await page.locator('button[type=submit]').first().click()
  await page.waitForURL((url) => !url.pathname.startsWith('/login'), {
    timeout: 30_000,
  })
}

async function shoot(page: Page, name: string) {
  if (!captureDir) return
  mkdirSync(captureDir, { recursive: true })
  await page.mouse.move(0, 0)
  await page.screenshot({ path: `${captureDir}/${name}.png` })
}

type Box = {
  name: string
  left: number
  right: number
  top: number
  bottom: number
}

/** The controls a bar paints, each as its box on screen (the part of a scrolled row outside the
 *  window left out). It runs in the page. */
function barControls(bar: Element): Box[] {
  const controls = bar.querySelectorAll<HTMLElement>(
    'a, button, input, select, [role="button"], h1',
  )
  const boxes: Box[] = []
  for (const el of controls) {
    const r = el.getBoundingClientRect()
    if (getComputedStyle(el).visibility === 'hidden') continue
    // A visually hidden heading is a 1 px box: it covers nothing.
    if (r.width <= 1 || r.height <= 1) continue
    if (r.right <= 0 || r.left >= window.innerWidth) continue
    boxes.push({
      name:
        el.getAttribute('aria-label') || el.textContent?.trim() || el.tagName,
      left: Math.max(0, r.left),
      right: Math.min(window.innerWidth, r.right),
      top: r.top,
      bottom: r.bottom,
    })
  }
  return boxes
}

test.describe('the navigation and the Overview header @nav3121', () => {
  test.skip(!demoTenant, 'needs the seeded demo engine (DEMO_TENANT)')

  test('Overview keeps its header block still while the page loads', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 900 })
    await prefer(page, 'dark')
    await signIn(page)
    // Every frame of the first seconds: the header's height and the top of the block
    // under it. A line that arrives late changes one of them.
    await page.addInitScript(() => {
      const w = window as unknown as { __frames: number[][] }
      w.__frames = []
      const tick = () => {
        const header = document.querySelector('[data-slot="page-header"]')
        const next = header?.nextElementSibling
        if (header && next && w.__frames.length < 400)
          w.__frames.push([
            header.getBoundingClientRect().height,
            next.getBoundingClientRect().top,
          ])
        requestAnimationFrame(tick)
      }
      requestAnimationFrame(tick)
    })
    // Every engine answer arrives late, so the page is observed before the tools, the
    // runs and the ledger answer: what a slow link shows, and where a late line would move
    // the page.
    await page.route('**/v1/**', async (route) => {
      await new Promise((done) => setTimeout(done, 800))
      await route.continue()
    })
    await page.goto('/now')
    // Every answer is held 800 ms, and the shell reads several before it paints the page.
    await expect(
      page.getByRole('heading', { level: 1, name: 'Overview' }),
    ).toBeVisible({ timeout: 20_000 })
    // The shell keeps live reads open, so a quiet network is waited for, never required:
    // on a build with more of them it never comes, and the frames above are the measure.
    await page
      .waitForLoadState('networkidle', { timeout: 10_000 })
      .catch(() => {})
    await page.waitForTimeout(1500)
    const frames = await page.evaluate(
      () => (window as unknown as { __frames: number[][] }).__frames,
    )
    expect(frames.length).toBeGreaterThan(10)
    const heights = [...new Set(frames.map(([h]) => Math.round(h)))]
    const tops = [...new Set(frames.map(([, top]) => Math.round(top)))]
    expect(
      heights,
      'the Overview header changed height while loading',
    ).toHaveLength(1)
    expect(
      tops,
      'the content under the header moved while loading',
    ).toHaveLength(1)
    // The shell keeps reading while open, so a held answer is usually still in its 800 ms
    // delay here; bare unroute lets Playwright handle the route while the handler sleeps,
    // so the handler's later continue() throws. Wait for held handlers before removing.
    await page.unrouteAll({ behavior: 'wait' })
    // "Partial data" at most once on the page.
    expect(
      await page.getByText('Partial data', { exact: true }).count(),
    ).toBeLessThanOrEqual(1)
    await shoot(page, 'now-1280-dark')
    await page.setViewportSize({ width: 1920, height: 1080 })
    await shoot(page, 'now-1920-dark')
  })

  // S1 and the issue's first verification row: on Overview the bar names the place, never
  // the greeting, and with the navigation folded by Ctrl+B the first line of the page starts at or
  // below the bar's bottom, at 1440 and 390 px, light and dark. Ctrl+B flips the person's stored
  // fold at any width (on a phone the column is hidden, its fold kept).
  for (const theme of ['light', 'dark'] as const)
    test(`after Ctrl+B on Overview the bar names the place and the page starts under it, at 1440 and 390 px (${theme})`, async ({
      page,
    }) => {
      await prefer(page, theme)
      await signIn(page)
      // The bar paints the page's h1; its fallback place name is hidden while the h1 is there,
      // so the bar is read through the h1, never through the slot's whole text.
      const bar = page.locator('[data-slot="topbar-title"]')
      const title = bar.getByRole('heading', { level: 1 })
      const greeting = page.locator('[data-slot="home-greeting"]')
      const nav = page.locator('[data-slot="sidebar"]')
      // The fold is the person's stored preference: start from the open column, fold it, and
      // give it back open so no later case inherits the rail.
      const fold = async (folded: boolean) => {
        await page.keyboard.press('ControlOrMeta+b')
        if (folded) await expect(nav).toHaveAttribute('data-folded', 'true')
        else await expect(nav).not.toHaveAttribute('data-folded', 'true')
      }
      for (const [width, height] of [
        [1440, 900],
        [390, 844],
      ] as const) {
        await page.setViewportSize({ width, height })
        await page.goto('/now')
        await expect(title).toHaveText('Overview')
        await expect(bar).not.toContainText('Good ')
        await expect(greeting).toBeVisible()
        if ((await nav.getAttribute('data-folded')) === 'true')
          await fold(false)
        await fold(true)
        const top = (await page.locator('[data-slot="topbar"]').boundingBox())!
        const first = (await greeting.boundingBox())!
        expect(
          first.y,
          `${width} px, ${theme}: the first line of the page starts under the bar`,
        ).toBeGreaterThanOrEqual(top.y + top.height)
        await shoot(page, `S1-overview-folded-${width}-${theme}`)
        await fold(false)
      }
    })

  // row 3: Ctrl+B folds the sidebar, Ctrl+Alt+B has its own say over the right panel,
  // and both choices survive a reload. A choice is saved to the engine (the person's
  // ui-state), so each reload waits for that save, as a person closing the tab later would.
  test('Ctrl+B and Ctrl+Alt+B each keep their choice across a reload at 1440 px', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await prefer(page, 'light')
    await signIn(page)
    await page.goto('/now')
    const nav = page.locator('[data-slot="sidebar"]')
    // A write of the interface state after the key. For the fold, the write that holds the
    // choice, not any write: the console also writes its interface state for other reasons,
    // and a reload after one of those raced the debounced fold (Business run). Such a write
    // names the sidebar's form, or the stored preferences whole (each a JSON string).
    const saved = (folded?: boolean) =>
      page.waitForResponse((r) => {
        if (!r.url().includes('/ui-state') || r.request().method() === 'GET')
          return false
        if (folded === undefined) return true
        const body = (r.request().postDataJSON() ?? {}) as {
          preferences?: Record<string, string | null>
          sidebar?: 'full' | 'rail'
        }
        if (body.sidebar) return body.sidebar === (folded ? 'rail' : 'full')
        return Object.values(body.preferences ?? {}).some((stored) => {
          if (typeof stored !== 'string') return false
          try {
            const read = JSON.parse(stored) as {
              state?: { navCollapsed?: unknown }
            }
            return read.state?.navCollapsed === folded
          } catch {
            return false
          }
        })
      })
    await expect(nav).toBeVisible()
    const wasFolded = (await nav.getAttribute('data-folded')) === 'true'
    let save = saved(!wasFolded)
    await page.keyboard.press('ControlOrMeta+b')
    await save
    await page.reload()
    await expect(nav).toHaveAttribute('data-folded', String(!wasFolded))
    // The panel has its own key and leaves the sidebar where it is.
    const row = page.getByTestId('home-recent-row').first()
    await expect(row).toBeVisible()
    await page.goto((await row.getAttribute('href'))!)
    const details = page.locator('[data-context]').first()
    await expect(details).toBeVisible()
    const wasOpen = (await details.getAttribute('data-context')) === 'open'
    save = saved()
    await page.keyboard.press('ControlOrMeta+Alt+b')
    await expect(details).toHaveAttribute(
      'data-context',
      wasOpen ? 'closed' : 'open',
    )
    await save
    await expect(nav).toHaveAttribute('data-folded', String(!wasFolded))
    await page.reload()
    await expect(details).toHaveAttribute(
      'data-context',
      wasOpen ? 'closed' : 'open',
    )
    await expect(nav).toHaveAttribute('data-folded', String(!wasFolded))
    // Give both back, so no later case inherits them.
    save = saved()
    await page.keyboard.press('ControlOrMeta+Alt+b')
    await save
    save = saved(wasFolded)
    await page.keyboard.press('ControlOrMeta+b')
    await save
  })

  // The issue's second verification row: at 390 px no control of the bar covers another
  // (their boxes do not intersect) on Overview, on Sessions and on a session's thread.
  for (const theme of ['light', 'dark'] as const)
    test(`at 390 px no control of the bar covers another on Overview, Sessions and a thread (${theme})`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: 390, height: 844 })
      await prefer(page, theme)
      await signIn(page)
      await page.goto('/now')
      const row = page.getByTestId('home-recent-row').first()
      await expect(row).toBeVisible()
      const thread = await row.getAttribute('href')
      expect(thread, 'a session row addresses one session').toMatch(
        /\/sessions\?session=/,
      )
      const topbar = page.locator('[data-slot="topbar"]')
      for (const [name, address] of [
        ['overview', '/now'],
        ['sessions', '/sessions'],
        ['thread', thread!],
      ] as const) {
        await page.goto(address)
        await topbar.waitFor()
        // The page's controls move into the bar once it mounts, and Sessions streams live, so
        // the network never goes idle: give the bar its first answer, as the captures below do.
        await page.waitForTimeout(1500)
        const boxes = await topbar.evaluate(barControls)
        expect(
          boxes.length,
          `${name}: the bar paints its controls`,
        ).toBeGreaterThan(1)
        const overlaps: string[] = []
        for (const [i, a] of boxes.entries())
          for (const b of boxes.slice(i + 1))
            if (
              Math.min(a.right, b.right) - Math.max(a.left, b.left) > 0.5 &&
              Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 0.5
            )
              overlaps.push(`${a.name} / ${b.name}`)
        expect(
          overlaps,
          `${name}, ${theme}: controls of the bar that overlap`,
        ).toEqual([])
        await shoot(page, `row2-bar-390-${name}-${theme}`)
      }
    })

  test('the search hint names the key this platform has', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 900 })
    await prefer(page, 'dark')
    await signIn(page)
    const search = page.getByRole('button', { name: 'Search and commands' })
    const platform = await page.evaluate(() => navigator.platform)
    const hint = /mac/i.test(platform) ? '⌘K' : 'Ctrl+K'
    // The hint is drawn, not text, so the button's text stays inside its name (WCAG 2.5.3).
    await expect(search.locator('kbd')).toHaveAttribute('data-keys', hint)
    await expect(search).toHaveText('Search or go to…')
    await expect(search).toHaveAttribute('title', 'Search and commands')
  })

  test('the left navigation lists every place in order, Work and Oversight under their labels and Settings at the foot, and wraps no word', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await prefer(page, 'light')
    await signIn(page)
    await page.goto('/workspace')
    const nav = page.locator('[data-slot="sidebar"]')
    await expect(nav).toBeVisible()
    // Every place, in the order it is drawn: nothing is folded behind a More.
    const drawn = await nav
      .locator('a[data-place]')
      .evaluateAll((items) => items.map((e) => e.getAttribute('data-place')))
    // Reports lives in the licensed overlay; Usage lives in the edition folders withheld
    // from the exported Community tree and requires Engineer or Business (every view in
    // the place is gated above Community).
    const info = await page.request.get('/v1/server-info')
    const { edition } = (await info.json()) as { edition?: string }
    const featuresDir = new URL('../src/features/', import.meta.url)
    const holdsEditionFolders = readdirSync(featuresDir).some((dir) =>
      existsSync(new URL(`${dir}/edition-views.tsx`, featuresDir)),
    )
    const reports = drawn.includes('reports')
    const usage = drawn.includes('usage')
    if (edition === 'community') expect(reports).toBe(false)
    expect(usage).toBe(edition !== 'community' && holdsEditionFolders)
    expect(drawn).toEqual([
      'now',
      'sessions',
      'files',
      'tools',
      'rules',
      ...(usage ? ['usage'] : []),
      'activity',
      ...(reports ? ['reports'] : []),
      'people',
      'security',
      'operations',
      'settings',
    ])
    await expect(
      nav.getByRole('button', { name: 'More', exact: true }),
    ).toHaveCount(0)
    // One noun per place; the two groups under their labels.
    await expect(nav.locator('h2')).toHaveText(['Work', 'Oversight'])
    const places = await nav
      .locator('a[data-place] > span:first-of-type')
      .evaluateAll((spans) => spans.map((s) => s.textContent?.trim()))
    expect(places).toEqual([
      'Overview',
      'Sessions',
      'Files',
      'Tools',
      'Rules',
      ...(usage ? ['Usage'] : []),
      'Audit',
      ...(reports ? ['Reports'] : []),
      'People',
      'Security',
      'Operations',
      'Settings',
    ])
    // No second navigation: no places in the top bar (only the place's own pages), no All
    // areas, no phone bar at this width.
    await expect(
      page.locator('[data-slot="topbar"] a[data-place]'),
    ).toHaveCount(0)
    await expect(page.getByText('All areas', { exact: true })).toHaveCount(0)
    await expect(page.locator('[data-slot="phone-bar"]')).toHaveCount(0)
    // A label grows to a second line rather than being cut.
    const cut = await nav
      .locator('a[data-place] span:not(.sr-only)')
      .evaluateAll((spans) =>
        spans
          .filter((s) => s.scrollWidth > s.clientWidth + 1)
          .map((s) => s.textContent),
      )
    expect(cut).toEqual([])
    await shoot(page, 'navigation-desktop-light')
  })

  test('folds to its icons and opens again from the keyboard', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await prefer(page, 'light')
    await signIn(page)
    // With no fold chosen the column names its places, on this page as on Sessions.
    await page.goto('/workspace')
    const nav = page.locator('[data-slot="sidebar"]')
    await expect(
      page.getByRole('button', { name: 'Collapse navigation' }),
    ).toBeVisible()
    const wide = (await nav.boundingBox())!.width
    await page.getByRole('button', { name: 'Collapse navigation' }).focus()
    await page.keyboard.press('Enter')
    await expect(nav).toHaveAttribute('data-folded', 'true')
    expect((await nav.boundingBox())!.width).toBeLessThan(wide)
    await page.getByRole('button', { name: 'Expand navigation' }).focus()
    await page.keyboard.press('Space')
    await expect(nav).not.toHaveAttribute('data-folded', 'true')
  })

  test('on a phone, the menu button opens the same navigation as a drawer', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await prefer(page, 'light')
    await signIn(page)
    await page.goto('/sessions')
    await expect(
      page.locator('[data-slot="sidebar"] a[data-place="sessions"]'),
    ).toBeVisible()
    const desktop = await page
      .locator('[data-slot="sidebar"] a[data-place]')
      .evaluateAll((links) => links.map((a) => a.getAttribute('data-place')))
    await page.setViewportSize({ width: 390, height: 844 })
    await expect(page.locator('[data-slot="sidebar"]')).toBeHidden()
    // No menu button on a phone: the phone bar's More opens the navigation.
    await page
      .locator('[data-slot="phone-navigation"]')
      .getByRole('button', { name: 'More', exact: true })
      .click()
    const drawer = page.locator('[data-slot="navigation-drawer"]')
    await expect(drawer).toBeVisible()
    const narrow = await drawer
      .locator('a[data-place]')
      .evaluateAll((links) => links.map((a) => a.getAttribute('data-place')))
    expect(narrow).toEqual(desktop)
    await shoot(page, 'navigation-mobile-drawer-light')
    // Choosing a place closes the drawer.
    await drawer.getByRole('link', { name: 'Overview', exact: true }).click()
    await expect(drawer).toBeHidden()
    await expect(page).toHaveURL(/\/now$/)
  })

  test('a retired area directory lands on its place with its query and hash', async ({
    page,
  }) => {
    await prefer(page, 'light')
    await signIn(page)
    await page.goto('/areas/observation?from=2026-10-01#entry-7')
    await expect(page).toHaveURL(/\/audit\?from=2026-10-01#entry-7$/)
    await expect(
      page.locator('[data-slot="sidebar"] [aria-current="page"]'),
    ).toHaveAttribute('data-place', 'activity')
  })

  test('captures Sessions at both widths', async ({ page }) => {
    test.skip(!captureDir, 'captures only')
    await prefer(page, 'dark')
    await signIn(page)
    for (const [width, height] of [
      [1280, 900],
      [1920, 1080],
    ]) {
      await page.setViewportSize({ width, height })
      await page.goto('/sessions')
      // Sessions streams live, so the network never goes idle: wait for the bar, then
      // give the list its first answer.
      await page.locator('[data-slot="topbar"]').waitFor()
      await page.waitForTimeout(2500)
      await shoot(page, `sessions-${width}-dark`)
    }
  })
})
