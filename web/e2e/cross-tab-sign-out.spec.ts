// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Sign-out across tabs, against a live engine. Two tabs of one browser share the session cookie. The first
// person works in both tabs. In tab 2 they sign out and a second person signs in, from a tab
// that holds no session. Tab 1 is not touched, and it must land on the second person's console
// and show nothing of the first: on the page it was on, after a back-navigation, after a
// reload, and on any page it then opens. Then the second person signs out in tab 1 and the
// first signs in there, again from a tab with no session: tab 2 lands on the first person's
// console and shows nothing of the second.
//
// Each check waits for the console to be painted, then looks at three things: the shell (the
// account button), the view (the other person's name is nowhere on the page) and an answer
// (the last whoami answer the page received names the person now signed in).
//
// The first person's mark is the account button every signed-in page paints, named by what
// it shows in the open sidebar: the first two letters of its holder's display name, the name
// and the role ("FE, Fern Pike, <role>, Account" for Fern Pike, initialsOf and the aria-label in
// src/components/layout/user-menu.tsx). A name in a list is not used: the
// second person administers the same organization and may rightly see the first in one.
//
// It fills the setup form's #token, so scripts/web-e2e.sh gives it a virgin engine of its own.
import { expect, test, type Browser, type Page } from '@playwright/test'
import { browserSessionHeaders, type BrowserSession } from './browser-session'
import { consoleTenant } from './console-preferences'
import { signInFixture } from './fixture-sign-in'

const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''

const ADMIN = {
  email: 'cross-tab-admin@example.com',
  password: 'fixture-password-cross-tab-admin-42',
}
const FIRST = {
  email: 'fern.pike@example.com',
  name: 'Fern Pike',
  initials: 'FE',
  given: 'fixture-password-first-given-42',
  password: 'fixture-password-first-own-42',
}
const SECOND = {
  email: 'sam.quill@example.com',
  name: 'Sam Quill',
  initials: 'SA',
  given: 'fixture-password-second-given-42',
  password: 'fixture-password-second-own-42',
}
/** The pages the first person opens in tab 1, and that tab 1 opens again afterwards. */
const PAGES = ['/sessions', '/settings']

const accountButton = (page: Page, person: Person) =>
  page.getByRole('button', {
    name: new RegExp(`^${person.initials}, ${person.name}, (.+, )?Account$`),
  })

type Person = typeof FIRST

/** Whom each whoami answer a page received named, in order (null: a refusal). */
const whoamiAnswers = new Map<Page, (string | null)[]>()
function recordWhoami(page: Page) {
  const named: (string | null)[] = []
  whoamiAnswers.set(page, named)
  page.on('response', (response) => {
    if (!new URL(response.url()).pathname.endsWith('/v1/auth/whoami')) return
    if (!response.ok()) {
      named.push(null)
      return
    }
    void response
      .json()
      .then((body: { display_name?: string }) =>
        named.push(body.display_name ?? null),
      )
      .catch(() => named.push(null))
  })
}

/** `page` shows `now`'s console, painted, and nothing of `gone`: not its account button, not
 * its name anywhere on the page, and the last whoami answer the page received names `now`.
 * The screenshot is taken last, so a red run shows what the tab showed when it failed. */
async function showsOnly(page: Page, now: Person, gone: Person, where: string) {
  try {
    // Painted first: a page that has not painted shows no account button at all.
    await expect(
      accountButton(page, now),
      `${where}: ${now.name}'s console`,
    ).toBeVisible({ timeout: 15_000 })
    await expect(
      accountButton(page, gone),
      `${where}: ${gone.name}'s account button`,
    ).toHaveCount(0)
    await expect(
      page.getByText(gone.name),
      `${where}: ${gone.name}'s name in the view`,
    ).toHaveCount(0)
    await expect
      .poll(() => whoamiAnswers.get(page)?.at(-1), {
        message: `${where}: whom the last whoami answer named`,
      })
      .toBe(now.name)
  } finally {
    await page.screenshot({
      path: test.info().outputPath(`${where}.png`),
      fullPage: true,
    })
  }
}

/** An account an administrator made: its holder signs in once and chooses their own password. */
async function createPerson(
  browser: Browser,
  admin: Page,
  person: typeof FIRST,
) {
  const session = (await (
    await admin.request.get('/v1/auth/browser-session')
  ).json()) as BrowserSession
  const tenant = await consoleTenant(admin)
  const created = await admin.request.post('/v1/users', {
    headers: browserSessionHeaders(session, tenant),
    data: {
      email: person.email,
      display_name: person.name,
      password: person.given,
      tenant,
      role: 'admin',
    },
  })
  expect(created.status(), await created.text()).toBe(201)
  const context = await browser.newContext()
  try {
    const page = await context.newPage()
    await signInFixture(
      page,
      { email: person.email, password: person.given },
      15_000,
    )
    await page.waitForURL('**/choose-password')
    await page.getByLabel('Current password').fill(person.given)
    await page.getByLabel('New password', { exact: true }).fill(person.password)
    await page.getByLabel('Confirm new password').fill(person.password)
    await page.locator('button[type=submit]').click()
    await page.waitForURL((url) => !url.pathname.startsWith('/choose-password'))
  } finally {
    await context.close()
  }
}

test('a second person signing in in another tab leaves this tab nothing of the first', async ({
  browser,
}) => {
  test.skip(!setupToken, 'Needs its own fresh engine and setup token')
  test.setTimeout(180_000)

  const setup = await browser.newContext()
  try {
    const admin = await setup.newPage()
    await admin.goto('/setup')
    await admin.locator('#token').fill(setupToken)
    await admin.locator('#setup-email').fill(ADMIN.email)
    await admin.locator('#setup-password').fill(ADMIN.password)
    await admin.getByRole('button', { name: /create administrator/i }).click()
    await admin.waitForURL('**/sessions')
    await createPerson(browser, admin, FIRST)
    await createPerson(browser, admin, SECOND)
  } finally {
    await setup.close()
  }

  // One browser, two tabs.
  const context = await browser.newContext()
  try {
    await context.addInitScript(() =>
      localStorage.setItem('olivares.lang', 'en'),
    )
    const one = await context.newPage()
    recordWhoami(one)
    await signInFixture(
      one,
      { email: FIRST.email, password: FIRST.password },
      15_000,
    )
    for (const path of PAGES) {
      await one.goto(path)
      await expect(accountButton(one, FIRST)).toBeVisible()
    }
    // The first person's console, as tab 1 shows it before anything happens elsewhere.
    await one.screenshot({
      path: test.info().outputPath('tab1-before.png'),
      fullPage: true,
    })

    const two = await context.newPage()
    recordWhoami(two)
    await two.goto(PAGES[0]!)
    await expect(accountButton(two, FIRST)).toBeVisible()
    await accountButton(two, FIRST).click()
    await two.getByRole('menuitem', { name: /sign out/i }).click()
    await two.waitForURL((url) => url.pathname.startsWith('/login'))
    await signInFixture(
      two,
      { email: SECOND.email, password: SECOND.password },
      15_000,
    )
    await expect(accountButton(two, SECOND)).toBeVisible()

    // Tab 1 is not touched: no click, no reload.
    await showsOnly(one, SECOND, FIRST, 'tab1-untouched')

    await one.goBack()
    await showsOnly(one, SECOND, FIRST, 'tab1-after-back')

    await one.reload()
    await showsOnly(one, SECOND, FIRST, 'tab1-after-reload')

    for (const path of PAGES) {
      await one.goto(path)
      await showsOnly(one, SECOND, FIRST, `tab1-opening-${path.slice(1)}`)
    }

    // The second person signs out in tab 1, and the first signs in there, from a tab that
    // holds no session. Tab 2, not touched since, shows the first person's console.
    await accountButton(one, SECOND).click()
    await one.getByRole('menuitem', { name: /sign out/i }).click()
    await one.waitForURL((url) => url.pathname.startsWith('/login'))
    await signInFixture(
      one,
      { email: FIRST.email, password: FIRST.password },
      15_000,
    )
    await expect(accountButton(one, FIRST)).toBeVisible()
    await showsOnly(two, FIRST, SECOND, 'tab2-untouched')
  } finally {
    await context.close()
  }
})
