// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE CONSOLE-WIDE STANDARD, in a real browser, against a live `--seed-demo` engine.
// Nothing here is intercepted.
//
// ⛔ IT CARRIES THE DEMO GUARD the other live specs carry, for their measured reason:
//    `web-e2e.sh`
//    puts every spec that does not fill `#token` on ONE shared engine that nothing sets
//    up, so a spec signing in as `demo@olivares.local` finds no password box, signs
//    nobody in, and then grades the LOGIN PAGE while reporting every route green. The
//    `DEMO_TENANT` guard turns that silent pass into a visible skip, and
//    `scripts/web-e2e-demo.sh` is where this spec actually runs.
//
// ⛔ WHAT IT ASSERTS THAT A UNIT TEST CANNOT, and each was a measured hole:
//    · that the left navigation CUTS NO LABEL — `scrollWidth > clientWidth` is the
//      browser's own answer, and jsdom has no layout at all. Measured on the old rail
//      before the fix: 65 cut labels across the console languages;
//    · that the type ladder SURVIVES to the painted element. `cn` used to delete it,
//      and no source-level census could see that;
//    · the keyboard of each screen family — list, form, dialog — including focus RETURN,
//      which the DOM only has in a browser.
import { readFileSync } from 'node:fs'
import { expect, test, type Page } from './demo-estate'
import { browserSessionHeaders, type BrowserSession } from './browser-session'

const demoTenant = process.env.DEMO_TENANT ?? ''
const EMAIL = 'demo@olivares.local'
const PASSWORD = 'olivares-demo-estate'

// The type ladder is read from the stylesheet the console is built from, as
// `src/styles/tokens.test.ts` reads it (Playwright runs with cwd = web/), so a step's size
// is stated once and this spec follows it instead of carrying a second copy that goes stale.
const tokensCss = readFileSync('src/styles/tokens.css', 'utf8')

/** The size a ladder step (`caption`, `title`, …) paints at, in px. */
function ladderPx(step: string): string {
  const declared = tokensCss.match(
    new RegExp(`--text-${step}:\\s*([\\d.]+)rem;`),
  )
  if (!declared)
    throw new Error(`no --text-${step} step in src/styles/tokens.css`)
  return `${Number(declared[1]) * 16}px`
}

/** The eleven the console ships; `lint:i18n` proves the resources exist for each. */
const LANGUAGES = [
  'en',
  'es',
  'de',
  'fr',
  'it',
  'ja',
  'ko',
  'ru',
  'zh',
  'uk',
  'pt',
] as const

async function signIn(page: Page): Promise<BrowserSession> {
  await page.goto('/login')
  await expect(
    page.locator('input[type=password]'),
    'the login form must be present — without it nothing below measures a screen',
  ).toHaveCount(1)
  await page.locator('input[type=email]').first().fill(EMAIL)
  await page.locator('input[type=password]').first().fill(PASSWORD)
  const login = page.waitForResponse(
    (response) =>
      response.url().endsWith('/v1/auth/login') &&
      response.request().method() === 'POST',
  )
  await page.locator('button[type=submit]').first().click()
  const session = (await (await login).json()) as BrowserSession
  await page.waitForURL((url) => !url.pathname.startsWith('/login'), {
    timeout: 20_000,
  })
  return session
}

/**
 * `/catalog` with one entry in its list, so there is a list to add to. The demo estate seeds
 * none, and an EMPTY list keeps its verb in its own empty state and takes it out of the page
 * header (main e601803a8, dfff8c3ad: one filled control per first screen), so the header's
 * slot is only measurable on a list that has a row. Each test makes its own slug: the
 * registry keys an entry by (kind, slug, version).
 *
 * The catalog is Olivares AI Business's: a build that does not serve it refuses
 * the write with 403 edition_required, and this answers null with the edition it named.
 */
async function openCatalogWithARow(page: Page): Promise<string | null> {
  const session = await signIn(page)
  const stamp = Date.now()
  const slug = `wide-standard-${stamp}`
  // The list names an entry by its name and version, so the name carries this test's own mark.
  const name = `Wide standard ${stamp}`
  const created = await page.request.post('/v1/m/catalog/entries', {
    headers: browserSessionHeaders(session, demoTenant),
    data: { kind: 'skill', name, slug, version: '1.0.0' },
  })
  if (created.status() === 403) {
    const { error } = (await created.json()) as {
      error?: { code?: string; edition?: string }
    }
    expect(error?.code, 'a refused catalog names its edition').toBe(
      'edition_required',
    )
    return error?.edition ?? null
  }
  expect(created.status(), 'the catalog entry the list tests stand on').toBe(
    201,
  )
  await page.goto('/catalog')
  await page.waitForLoadState('networkidle', { timeout: 5_000 }).catch(() => {})
  // The header's verb also shows while the list is still loading, so measure only once the
  // row is on screen: that is the list the claim is about. The name marks this test's own
  // row: the demo engine is shared by the whole run, so earlier tests' rows are listed too.
  await expect(page.getByRole('row', { name: new RegExp(name) })).toBeVisible()
  return null
}

/**
 * Backups, a list every edition holds (install, backup and update are every server's),
 * with the demo estate's seed backup as its row and Create Backup as its verb.
 */
async function openBackupsWithARow(page: Page) {
  await page.goto('/backups')
  const grid = page.getByRole('grid', { name: 'Backups', exact: true })
  await expect(grid).toBeVisible()
  await expect(grid.locator('tbody tr').first()).toBeVisible()
}

/** Set the two persisted preferences BEFORE the first document of this origin. */
async function prefer(page: Page, theme: 'dark' | 'light', lang: string) {
  await page.context().addInitScript(
    ([t, l]) => {
      try {
        window.localStorage.setItem('olivares.theme', t)
        window.localStorage.setItem('olivares.lang', l)
      } catch {
        /* private mode: the run then measures the defaults, and says so */
      }
    },
    [theme, lang],
  )
}

/** The one left navigation (sidebar.tsx). */
const NAV = '[data-slot="sidebar"]'

/** Every element in the left navigation whose text the browser is CUTTING. */
async function cutLabels(page: Page) {
  return page.evaluate((nav) => {
    const directory = document.querySelector(nav)
    if (!directory) return ['no navigation']
    const out: string[] = []
    for (const el of directory.querySelectorAll('*')) {
      if (el.children.length > 0) continue
      const text = el.textContent?.trim()
      if (!text) continue
      // Text for a screen reader only (`sr-only`) is a 1px clipped box ON PURPOSE and
      // paints nothing, so it cuts no visible label whatever its scroll width says. Only
      // that class is skipped: a visible label squeezed to nothing is the worst cut.
      if (el.closest('.sr-only')) continue
      // A session's name in the rail is the person's data, not the console's words: a long
      // one is cut at the rail's edge ON PURPOSE and is whole on hover (its `title`) and to a
      // screen reader (the link's name). The seeded "storefront-web: Refactor the cart totals
      // in the checkout page" needs the person, so it is always there. A place that names who
      // it is for keeps that on a second line of the same title (sidebar.tsx).
      const title = el.getAttribute('title')
      if (title === text || title?.startsWith(`${text}\n`)) continue
      if (el.scrollWidth > el.clientWidth + 1)
        out.push(`${text.slice(0, 40)} (+${el.scrollWidth - el.clientWidth}px)`)
    }
    return out
  }, NAV)
}

test.describe('the console-wide standard', () => {
  test.skip(
    !demoTenant,
    'needs the demo-seeded engine (scripts/web-e2e-demo.sh sets DEMO_TENANT)',
  )
  test.use({ viewport: { width: 1600, height: 1000 } })

  for (const lang of LANGUAGES) {
    test(`the left navigation cuts no label in ${lang}`, async ({
      browser,
    }) => {
      // THE MEASURE THIS SPEC EXISTS FOR, and it is a BROWSER measure: the rail used to
      // cut 65 labels — en 5, es 12, ja 9, de 8, ru 16, fr 15, zh 0 — worst 102px of French
      // past the edge. A source census cannot see this: every string is whole in the locale
      // file and whole in the DOM, and only the BOX was too small.
      //
      // ⚠ ONE TEST PER LANGUAGE, not one loop. Seven sign-ins share one timeout, and when it
      //   runs out Playwright tears the context down mid-assertion — which reports as
      //   "target closed" and reads like a product failure. Measured while writing this.
      const context = await browser.newContext({
        viewport: { width: 1600, height: 1000 },
      })
      await context.addInitScript(
        ([l]) => {
          try {
            window.localStorage.setItem('olivares.lang', l)
          } catch {
            /* private mode: the run then measures the default, and says so */
          }
        },
        [lang],
      )
      const p = await context.newPage()
      await signIn(p)
      await p.goto('/')
      await p.locator(NAV).waitFor()
      await p.waitForTimeout(400)
      expect(
        await cutLabels(p),
        `${lang}: the navigation must cut no label`,
      ).toEqual([])
      await context.close()
    })
  }

  test('the type ladder survives to the painted element', async ({ page }) => {
    // A caption in the signed-in console must keep its ladder size through cn. A page's
    // description is one (page-header.tsx); the status bar's engine state, measured here
    // before the status bar, is its 12 px metadata by design (status-bar.tsx).
    await signIn(page)
    await page.goto('/backups')
    const identity = page.locator('#main-content p.text-caption').first()
    await expect(identity).toBeVisible()
    const size = await identity.evaluate((el) => getComputedStyle(el).fontSize)
    expect(size, 'the caption step reaches the element').toBe(
      ladderPx('caption'),
    )
    const cls = await identity.getAttribute('class')
    expect(cls, 'and the class is still on it').toContain('text-caption')
  })

  test('a list: the grid is one tab stop, and arrows move the active cell', async ({
    page,
  }) => {
    const session = await signIn(page)
    // Discovered resources where this build serves the inventory (Engineer's); Backups, which
    // every edition holds, where it does not.
    const inventory = await page.request.get(
      '/v1/m/inventory/entities?limit=1',
      {
        headers: browserSessionHeaders(session, demoTenant),
      },
    )
    if (inventory.status() === 200) {
      await page.goto('/inventory')
      await page
        .waitForLoadState('networkidle', { timeout: 5_000 })
        .catch(() => {})
    } else {
      expect(inventory.status(), await inventory.text()).toBe(403)
      await openBackupsWithARow(page)
    }
    const grid = page.locator('[role="grid"]').first()
    await expect(grid).toBeVisible()

    // ONE way into the data region. The sort controls in the header are reachable
    // separately, by design (DataTable's own header says so); what must not happen is a
    // tab stop per CELL.
    const cellStops = await grid.evaluate(
      (el) => el.querySelectorAll('td[tabindex="0"]').length,
    )
    expect(
      cellStops,
      'exactly one cell is in the tab order',
    ).toBeLessThanOrEqual(1)

    await page.evaluate(() => {
      const el = document.querySelector<HTMLElement>(
        '[role="grid"] td[tabindex="0"], [role="grid"][tabindex="0"]',
      )
      el?.focus()
    })
    // The column of the cell under focus. The grid moves focus to its active cell on the
    // next frame, so a read right after a key press can still see the table: it is awaited.
    const activeColumn = () =>
      page.evaluate(
        () =>
          document.activeElement
            ?.closest('td[aria-colindex]')
            ?.getAttribute('aria-colindex') ?? null,
      )
    // Entering the region from the table itself puts the active cell under focus.
    await page.keyboard.press('ArrowDown')
    await expect
      .poll(activeColumn, {
        message: 'the keyboard reaches a cell of the grid',
      })
      .not.toBeNull()
    const before = await activeColumn()
    await page.keyboard.press('ArrowRight')
    await expect
      .poll(activeColumn, { message: 'ArrowRight moves the active cell' })
      .not.toBe(before)
  })

  test('a dialog: focus is trapped while open and RETURNED on close', async ({
    page,
  }) => {
    await signIn(page)
    await page.goto('/')
    // The command palette is a dialog every principal reaches, from the sidebar's search
    // button, on every route.
    const opener = page.getByRole('button', { name: /search and commands/i })
    const openerText = await opener.textContent()
    await opener.click()
    const dialog = page.locator('[role="dialog"][data-state="open"]')
    await expect(dialog).toBeVisible()
    expect(
      await page.evaluate(
        () => !!document.activeElement?.closest('[role="dialog"]'),
      ),
      'focus is inside the dialog while it is open',
    ).toBe(true)
    await page.keyboard.press('Escape')
    await expect(dialog).toHaveCount(0)
    const returned = await page.evaluate(
      () => document.activeElement?.textContent?.trim() ?? '',
    )
    // Focus RETURNS to whatever opened it — never to <body>, which is where a keyboard
    // operator has to start again from the top of the document.
    expect(
      returned,
      'focus returns to the control that opened the dialog',
    ).toBe((openerText ?? '').trim())
  })

  test('a form: the label is above the control and names it', async ({
    page,
  }) => {
    await page.goto('/login')
    const email = page.locator('input[type=email]').first()
    await expect(email).toBeVisible()
    const named = await email.evaluate((el) => {
      const id = el.id
      const label = id ? document.querySelector(`label[for="${id}"]`) : null
      if (!label) return { ok: false, above: false }
      // "Labels above" is a LAYOUT claim, and this is the only place it can be checked.
      return {
        ok: !!label.textContent?.trim(),
        above:
          label.getBoundingClientRect().bottom <=
          el.getBoundingClientRect().top + 1,
      }
    })
    expect(named.ok, 'the field carries a label element that names it').toBe(
      true,
    )
    expect(named.above, 'the label sits above its control').toBe(true)
    // And the form submits from the keyboard without reaching for a mouse.
    await email.focus()
    await page.keyboard.type(EMAIL)
    await page.keyboard.press('Tab')
    await page.keyboard.type(PASSWORD)
    await page.keyboard.press('Enter')
    await page.waitForURL((url) => !url.pathname.startsWith('/login'), {
      timeout: 20_000,
    })
  })

  // ── r2 ──────────────────────────────────────────────────────────────────────
  // The four below are the r2 scope in a browser: the verb the operator came for, its
  // SCOPE on a tabbed screen, the one view that wrote its own heading, and the density
  // of the tables that are not grids. None of them is checkable in jsdom: three are
  // computed styles and the fourth is a portal landing in another subtree.

  test('a list: the verb is in the page header, not in the filter row', async ({
    page,
  }) => {
    // The catalog where this build serves it; where it does not, Backups, which every
    // edition holds, carries the same header.
    const refused = await openCatalogWithARow(page)
    if (refused) await openBackupsWithARow(page)
    const verb = page
      .getByRole('button', { name: refused ? /create backup/i : /new entry/i })
      .first()
    await expect(verb).toBeVisible()
    const where = await verb.evaluate((el) => {
      // The header's action row: a page's own verb renders there, and a tab's verb is
      // portaled into the primary-action host inside it (page-header.tsx).
      const host = el.closest('[data-slot="page-actions"]')
      const h1 = document.querySelector('h1')
      return {
        inSlot: !!host,
        afterTheHeading:
          !!h1 &&
          !!host &&
          !!(
            h1.compareDocumentPosition(host) & Node.DOCUMENT_POSITION_FOLLOWING
          ),
        // The filter row is the strip that holds the table's search box.
        inFilterRow: !!el.closest('[role="grid"]') || !!el.closest('table'),
      }
    })
    expect(where.inSlot, "the verb is in the page header's action row").toBe(
      true,
    )
    expect(where.afterTheHeading, 'and the slot follows the page heading').toBe(
      true,
    )
    expect(where.inFilterRow, 'and it is not inside the table').toBe(false)
  })

  test('a tabbed list: the verb belongs to the ACTIVE tab', async ({
    page,
  }) => {
    // The scope claim. `/catalog` under Entries offers *New entry*; under Policy that
    // verb does not exist, and a header that kept showing it would be lying about what
    // is on screen. This is why the slot exists instead of a page-level prop.
    const refused = await openCatalogWithARow(page)
    test.skip(
      refused !== null,
      `the catalog is Olivares AI ${refused}’s and no page of this build scopes its verb to a tab`,
    )
    // The header's slot holds the verb once: the list has a row, so its empty state, which
    // would offer the verb a second time, is not on screen.
    await expect(
      page
        .locator('[data-page-primary-action]')
        .getByRole('button', { name: /new entry/i }),
    ).toHaveCount(1)
    await expect(
      page.getByRole('button', { name: /new entry/i }),
      'and it is the only one on the screen',
    ).toHaveCount(1)
    const policy = page.getByRole('tab', { name: /policy/i }).first()
    await policy.click()
    await expect(policy).toHaveAttribute('data-state', 'active')
    await expect(
      page.getByRole('button', { name: /new entry/i }),
      'the verb leaves with the tab that owns it',
    ).toHaveCount(0)
  })

  test('/logs carries the same page heading as every other screen', async ({
    page,
  }) => {
    // It was the ONE view of 61 that wrote its own `<h1>`, at a smaller step than every
    // other screen's. Since the A2 shell (fe6522a436) every screen's title is the top bar's
    // one bold line, at the `body-l` step past a phone's width (page-actions.tsx).
    await signIn(page)
    // ⚠ `domcontentloaded`, NOT the default. `/logs` holds a server-sent-events stream
    //   open, so the `load` event never fires and a plain `goto` times out at 30 s with
    //   `toHaveCount` reporting `undefined` — which reads like a missing heading rather
    //   than a page that never finished navigating. Measured while writing this, and it
    //   is the same rule `console:walk` states for streaming screens.
    await page.goto('/logs', { waitUntil: 'domcontentloaded' })
    await expect(page.locator('h1')).toHaveCount(1, { timeout: 15_000 })
    await expect(page.locator('[data-slot="topbar-title"] h1')).toHaveCount(1)
    const size = await page
      .locator('h1')
      .first()
      .evaluate((el) => getComputedStyle(el).fontSize)
    expect(size, 'the page title step, like every management screen').toBe(
      ladderPx('body-l'),
    )
  })

  test('a table that is not a grid reads at the grid’s own density', async ({
    page,
  }) => {
    // 58 hand-rolled tables carried FIVE header densities and two header treatments
    // beside `DataTable`'s own. `StaticTable` keeps the grid's decisions, so the two
    // tables on one screen are the same table. Only a browser can say what was painted.
    test.slow()
    await signIn(page)
    // Administration opens on Access, which holds no table: its tabs that list (scopes,
    // connectors, bindings) are StaticTables, as the ledger's entries are. The first of them
    // that paints a header on this build is measured.
    let painted: string[] | null = null
    for (const path of [
      '/console?tab=scopes',
      '/console?tab=connectors',
      '/console?tab=bindings',
      '/audit',
    ]) {
      await page.goto(path)
      // The header itself is awaited: a quiet network does not say that the rows are drawn.
      painted = await page
        .waitForFunction(
          () => {
            const heads = [
              ...document.querySelectorAll('#main-content table thead th'),
            ].filter((el) => !el.closest('[role="grid"]'))
            if (heads.length === 0) return null
            const read = (el: Element) => {
              const s = getComputedStyle(el)
              return `${s.paddingLeft}|${s.paddingRight}|${s.textTransform}|${s.fontSize}`
            }
            return [...new Set(heads.map(read))]
          },
          undefined,
          { timeout: path === '/audit' ? 15_000 : 5_000 },
        )
        .then((found) => found.jsonValue())
        .catch(() => null)
      if (painted) break
    }
    expect(painted, 'the screen painted a table header at all').not.toBeNull()
    expect(
      painted,
      'every header cell on the screen reads at ONE density and one treatment',
    ).toHaveLength(1)
    // The grid's own header, read the same way, on a list every edition holds: since the A2
    // lists (d312c006b7) both are sentence case at the overline step, 16 px each side.
    await page.goto('/backups')
    await expect(
      page.getByRole('grid', { name: 'Backups', exact: true }),
    ).toBeVisible()
    const grid = await page.evaluate(() => {
      const read = (el: Element) => {
        const s = getComputedStyle(el)
        return `${s.paddingLeft}|${s.paddingRight}|${s.textTransform}|${s.fontSize}`
      }
      return [
        ...new Set(
          [
            ...document.querySelectorAll(
              '#main-content [role="grid"] thead th',
            ),
          ].map(read),
        ),
      ]
    })
    expect(grid, 'the grid reads at one density').toHaveLength(1)
    expect(painted?.[0], 'a static table reads at the grid’s own density').toBe(
      grid[0],
    )
  })

  test('both themes paint the same structure', async ({ browser }) => {
    for (const theme of ['dark', 'light'] as const) {
      const context = await browser.newContext({
        viewport: { width: 1600, height: 1000 },
        colorScheme: theme,
      })
      const p = await context.newPage()
      await prefer(p, theme, 'en')
      await signIn(p)
      await p.goto('/areas/observation')
      await p
        .waitForLoadState('networkidle', { timeout: 5_000 })
        .catch(() => {})
      await expect(
        p.locator('h1'),
        `${theme}: exactly one page heading`,
      ).toHaveCount(1)
      await expect(
        p.locator('[data-slot="topbar-title"] h1'),
        `${theme}: the page heading is the top bar's title`,
      ).toHaveCount(1)
      const heading = await p
        .locator('h1')
        .first()
        .evaluate((el) => getComputedStyle(el).fontSize)
      expect(heading, `${theme}: the heading is the page title step`).toBe(
        ladderPx('body-l'),
      )
      await context.close()
    }
  })
})
