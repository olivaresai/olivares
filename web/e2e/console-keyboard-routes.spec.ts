// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// KEYBOARD AND LABELLED CONTROLS on the named console routes, against a live `--seed-demo`
// engine. Nothing on this path is intercepted.
//
// ⛔ THIS SPEC NEEDS THE SEEDED ESTATE, AND IT SAYS SO INSTEAD OF PASSING WITHOUT IT.
// `scripts/web-e2e.sh` puts every spec that does not fill `#token` on ONE shared
// engine that nothing ever sets up, so a spec written against `demo@olivares.local`
// finds no password box there, signs nobody in, and then measures the LOGIN PAGE
// while reporting the ten routes green. That is the failure this repository names
// in `console-walk`: a run that reaches nothing is not clean, it is blind. The
// `DEMO_TENANT` guard turns that silent pass into a visible skip (the same guard
// the console-func lots carry), and `scripts/web-e2e-demo.sh` is where this spec
// actually runs, against `serve --insecure --seed-demo`.
import { expect, test, type Page } from './demo-estate'
import { rawKeyProbe } from './raw-i18n'
import { browserSessionHeaders, type BrowserSession } from './browser-session'

test.use({ trace: 'off' })

const demoTenant = process.env.DEMO_TENANT ?? ''
const EMAIL = 'demo@olivares.local'
const PASSWORD = 'olivares-demo-estate'

const ROUTES = [
  '/login',
  '/inventory',
  '/work',
  '/access-map',
  '/routine-policies',
  '/sessions',
  // The Community budget page. `/finops` is the Business analysis page: a Community bookmark of
  // it opens the Business notice (route-census.json business_paths), not this page.
  '/stored-budgets',
  '/audit',
  '/alerting',
  '/settings',
  '/settings?section=keyboard',
] as const

// Synthetic estate identifiers are data, not translations. Keep exemptions literal
// and route-specific so a new unresolved UI label still fails the browser gate.
const ROUTE_IDENTIFIERS: Record<string, readonly string[]> = {
  '/access-map': [
    'appdb.public.customers',
    'appdb.public.orders',
    'appdb.public.secrets',
    'appdb.public.logs',
    'appdb.public.billing',
    'appdb.public.reviews',
    'appdb.public.archive',
    'postgres.table',
    'agent.task',
    'mcp.server',
    'mcp.tool',
  ],
  // The Inventory grid lists the estate's resources by their own refs.
  '/inventory': [
    'appdb.public.customers',
    'appdb.public.orders',
    'appdb.public.secrets',
    'appdb.public.logs',
    'appdb.public.billing',
    'appdb.public.reviews',
    'appdb.public.archive',
  ],
  // Alerting offers the engine's own event types, listed from its API and shown as sent.
  '/alerting': ['finding.reported', 'approval.requested', 'approval.resolved'],
}

async function signIn(page: Page): Promise<BrowserSession> {
  await page.goto('/login')
  // Fail closed: no password box means this is not the seeded engine, and every
  // assertion after this point would grade the wrong page.
  await expect(
    page.locator('input[type=password]'),
    'the login form must be present — without it nothing below measures a route',
  ).toHaveCount(1)
  await page.locator('input[type=email]').first().fill(EMAIL)
  await page.locator('input[type=password]').first().fill(PASSWORD)
  const login = page.waitForResponse(
    (response) =>
      response.url().endsWith('/v1/auth/login') &&
      response.request().method() === 'POST',
  )
  await page.locator('button[type=submit]').first().click()
  const response = await login
  expect(
    response.status(),
    'demo sign-in must succeed before inspecting routes',
  ).toBe(200)
  const session = (await response.json()) as BrowserSession
  browserSessionHeaders(session, demoTenant)
  await page.waitForURL((url) => !url.pathname.startsWith('/login'), {
    timeout: 20_000,
  })
  return session
}

test('raw-key probe catches untranslated text and links', async ({ page }) => {
  await page.setContent(
    '<main><h1>keys.command.session.new</h1><a href="/settings">keys.command.sourceDiff.nextFile</a></main>',
  )
  expect(await page.evaluate(rawKeyProbe)).toEqual([
    'keys.command.session.new',
    'keys.command.sourceDiff.nextFile',
  ])
})

test.describe('keyboard on the named routes', () => {
  test.beforeEach(() => {
    test.skip(
      !demoTenant,
      'DEMO_TENANT not set — run this through scripts/web-e2e-demo.sh',
    )
  })

  test('skip-to-content is the first tab stop on login, on inventory and on home', async ({
    page,
  }) => {
    await page.goto('/login')
    await page.locator('a[href="#main-content"]').waitFor()
    await page.keyboard.press('Tab')
    const skip = page.locator('a[href="#main-content"]')
    await expect(skip).toBeFocused()
    await page.keyboard.press('Enter')
    await expect(page.locator('#main-content')).toBeFocused()

    await signIn(page)
    for (const route of ['/inventory', '/']) {
      await page.goto(route)
      // The frame paints after the session is restored, and until then the page is a
      // splash with no skip link: a Tab pressed there moves nothing. Wait for the link,
      // as the sign-in half above does, and for the top bar's places to paint, so a Tab
      // sent before the frame settles cannot pass on the very defect this case catches.
      await page.locator('a[href="#main-content"]').waitFor()
      await page
        .getByRole('navigation', { name: 'Main navigation', exact: true })
        .waitFor()
      await page.keyboard.press('Tab')
      await expect(
        page.locator('a[href="#main-content"]'),
        `${route}: the skip link is the first tab stop`,
      ).toBeFocused()
      await page.keyboard.press('Enter')
      await expect(page.locator('#main-content')).toBeFocused()
    }
  })

  for (const lang of ['en', 'es']) {
    test(`Keyboard alternatives in ${lang}`, async ({ page }, testInfo) => {
      await page.addInitScript((language) => {
        localStorage.setItem('olivares.lang', language)
      }, lang)
      await signIn(page)
      await page.goto('/settings?section=keyboard')
      await expect(page.locator('html')).toHaveAttribute('lang', lang)
      // prettier-ignore
      const spanishLabel = 'Abrir la sesión' // language-data: Spanish keyboard command label
      const label = lang === 'en' ? 'Open the session' : spanishLabel
      // The label is matched whole: the six numbered recent-session rows contain it, so a
      // substring filter finds seven rows.
      const row = page
        .getByRole('listitem')
        .filter({ has: page.getByText(label, { exact: true }) })
      await expect(row).toHaveCount(1)
      await expect(row.locator('kbd')).toHaveText(['Enter', 'Space'])
      expect(await page.evaluate(rawKeyProbe)).toEqual([])
      await page.screenshot({
        path: testInfo.outputPath(`keyboard-${lang}.png`),
        fullPage: true,
      })
      await testInfo.attach(`keyboard-${lang}`, {
        path: testInfo.outputPath(`keyboard-${lang}.png`),
        contentType: 'image/png',
      })
    })
  }

  for (const route of ROUTES) {
    test(`labelled controls and resolved translations on ${route}`, async ({
      page,
    }) => {
      if (route !== '/login') await signIn(page)
      await page.goto(route)
      await page.waitForLoadState('domcontentloaded')
      await expect(page).toHaveURL(new URL(route, page.url()).href)
      // Every route has one page heading, and since the A2 shell it is the top bar's title,
      // outside #main-content (page-actions.tsx): the page has painted once it is there.
      await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1)
      await expect(page.getByRole('heading', { level: 1 })).not.toBeEmpty()
      if (route === '/settings?section=keyboard') {
        await expect(
          page.getByText('New session', { exact: true }).last(),
        ).toBeVisible()
      }
      const raw = await page.evaluate(rawKeyProbe)
      expect(
        raw.filter((text) => !ROUTE_IDENTIFIERS[route]?.includes(text)),
        `raw i18n keys on ${route}`,
      ).toEqual([])
      const unlabeled = await page.evaluate(() => {
        const root = document.getElementById('main-content')
        if (!root) return ['#main-content missing']
        const bad: string[] = []
        for (const el of root.querySelectorAll(
          'button, a[href], input, select, textarea',
        )) {
          const node = el as HTMLElement
          if (
            node.getAttribute('aria-hidden') === 'true' ||
            Boolean(node.closest('[aria-hidden="true"]'))
          ) {
            continue
          }
          const name = (
            node.getAttribute('aria-label') ||
            node.getAttribute('aria-labelledby') ||
            node.getAttribute('title') ||
            // A <label for> names any labelable control, a button (a checkbox drawn as one)
            // as much as an input.
            (node instanceof HTMLInputElement ||
            node instanceof HTMLButtonElement ||
            node instanceof HTMLSelectElement ||
            node instanceof HTMLTextAreaElement
              ? node.labels?.[0]?.textContent
              : '') ||
            node.textContent ||
            ''
          )
            .replace(/\s+/g, ' ')
            .trim()
          if (!name) {
            bad.push(
              `${node.tagName.toLowerCase()}${node.id ? '#' + node.id : ''}.${node.className.toString().slice(0, 40)}`,
            )
          }
        }
        return bad
      })
      expect(unlabeled, `unlabeled controls on ${route}`).toEqual([])
    })
  }
})
