// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The secrets place, on a real engine (journey 9; refusals E-R4, E-R6 and B-R1, the portal
// part). The administrator enters a secret that agents use once, replaces it in one place and
// removes it, all in the browser. Its value is typed once and is then in no screen, no API
// answer the browser received, no storage and no address. In Olivares AI Community the grant of
// a secret is one calm line naming Olivares AI Engineer, while the store and what the
// administrator attaches at launch keep working. Luis, who administers nothing, finds no new
// place: no secret is in any list he can read, and the place's direct addresses answer the calm
// page that says what he lacks. The licensed grant to a person, and the reach screen, are
// checked against the engine's answers by the visual suite (e2e-visual/connections-secrets.spec.ts).
import { randomBytes } from 'node:crypto'
import {
  expect,
  test,
  type Browser,
  type Page,
  type Response,
} from '@playwright/test'
import { sessionToken } from './live-session'

const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
const password = 'correct-horse-battery-staple-42'
const luisPassword = 'luis-own-passphrase-1729'
// Values that must never come back once typed: random, so a match means a leak.
const FIRST = `fct-${randomBytes(12).toString('hex')}`
const SECOND = `fct-${randomBytes(12).toString('hex')}`

// Values are typed in this spec: no trace, video or screenshot may keep them.
test.use({ screenshot: 'off', trace: 'off', video: 'off' })

/** Every JSON or text answer of the engine the page received, kept to search for a value. */
function recordAnswers(page: Page): string[] {
  const bodies: string[] = []
  page.on('response', (response: Response) => {
    if (!new URL(response.url()).pathname.startsWith('/v1/')) return
    void response
      .text()
      .then((text) => bodies.push(text))
      .catch(() => undefined)
  })
  return bodies
}

/** The value is nowhere a browser keeps or shows things. */
async function valueIsNowhere(page: Page, value: string) {
  const found = await page.evaluate((value) => {
    const inStore = (s: Storage) =>
      Array.from({ length: s.length }, (_, i) => s.key(i) ?? '').some(
        (k) => k.includes(value) || (s.getItem(k) ?? '').includes(value),
      )
    return {
      storage: inStore(localStorage) || inStore(sessionStorage),
      address: decodeURIComponent(window.location.href).includes(value),
      page: document.documentElement.outerHTML.includes(value),
      inputs: Array.from(document.querySelectorAll('input, textarea')).some(
        (el) => (el as HTMLInputElement).value.includes(value),
      ),
    }
  }, value)
  expect(found).toEqual({
    storage: false,
    address: false,
    page: false,
    inputs: false,
  })
}

async function signedIn(
  browser: Browser,
  baseURL: string | undefined,
  email: string,
  pass: string,
): Promise<Page> {
  const page = await browser.newPage({ baseURL })
  await page.addInitScript(() => localStorage.setItem('olivares.lang', 'en'))
  await page.goto('/login')
  await page.locator('#email').fill(email)
  await page.locator('#password').fill(pass)
  await page.getByRole('button', { name: /^sign in$/i }).click()
  await page.waitForURL((url) => !url.pathname.startsWith('/login'))
  return page
}

test('an administrator enters, replaces and removes a secret that agents use; nobody else reaches it', async ({
  page,
  browser,
  baseURL,
}) => {
  test.setTimeout(240_000)
  expect(
    Boolean(setupToken),
    'Run through scripts/web-e2e.sh on a fresh engine',
  ).toBe(true)
  const answers = recordAnswers(page)
  await page.addInitScript(() => localStorage.setItem('olivares.lang', 'en'))
  await page.goto('/setup')
  await page.locator('#token').fill(setupToken)
  await page.locator('#setup-email').fill('marta-secrets@example.com')
  await page.locator('#setup-password').fill(password)
  await page.getByRole('button', { name: /create administrator/i }).click()
  await expect(page).toHaveURL(/\/sessions$/)

  const token = await sessionToken(page)
  const whoami = await (
    await page.request.get('/v1/auth/whoami', {
      headers: { Authorization: `Bearer ${token}` },
    })
  ).json()
  const tenant = whoami.grants[0].tenant as string
  const info = await (await page.request.get('/v1/server-info')).json()
  const licensed = ['engineer', 'business', 'enterprise'].includes(
    info.licensed_edition,
  )

  // 1. Entered once, in the browser, as a secret that agents use.
  await page.goto('/console?tab=secrets')
  const place = page.getByRole('region', { name: 'Secrets that agents use' })
  await expect(place).toContainText(
    'Stored once, encrypted. A granted secret is injected only at its destination address, and nobody reads a value back, administrators included.',
  )
  await place.getByRole('button', { name: 'New secret' }).click()
  const create = page.getByRole('dialog', { name: 'New secret' })
  await create.getByRole('textbox', { name: /^Name/ }).fill('facturas-token')
  const value = create.getByLabel(/^Value/)
  await expect(value).toHaveAttribute('type', 'password')
  await value.fill(FIRST)
  await create.getByRole('button', { name: 'Save secret' }).click()
  await expect(create).toBeHidden()
  const row = place.getByRole('row', { name: /facturas-token/ })
  await expect(row).toBeVisible()
  await valueIsNowhere(page, FIRST)
  // There is no reveal for a secret that agents use, for the administrator either (E-R4).
  await expect(place.getByRole('button', { name: /reveal|show/i })).toHaveCount(
    0,
  )
  const revealed = await page.request.post('/v1/console/secrets/reveal', {
    headers: {
      Authorization: `Bearer ${token}`,
      'X-Olivares-Tenant': tenant,
    },
    params: { scope: 'tenant' },
    data: { name: 'env/facturas-token' },
  })
  expect(revealed.ok()).toBe(false)
  expect(await revealed.text()).not.toContain(FIRST)

  // 2. Granting: in Community one calm line names Olivares AI Engineer (E-R6), never an error.
  if (!licensed) {
    await expect(place).toContainText(
      'Granting a secret that agents use is part of Olivares AI Engineer',
    )
    await expect(page.getByRole('alert')).toHaveCount(0)
  }

  // 3. Replaced in one place: the stored value is never offered back.
  await row.getByRole('button', { name: 'Rotate' }).click()
  const rotate = page.getByRole('dialog', { name: 'Rotate secret' })
  await expect(rotate.getByLabel(/^Value/)).toHaveValue('')
  await rotate.getByLabel(/^Value/).fill(SECOND)
  await rotate.getByRole('button', { name: 'Rotate' }).click()
  await expect(rotate).toBeHidden()
  await valueIsNowhere(page, FIRST)
  await valueIsNowhere(page, SECOND)

  // 4. Luis, who administers nothing, reaches none of it.
  const role = (info.roles as string[]).includes('member') ? 'member' : 'viewer'
  const created = await page.request.post('/v1/users', {
    headers: {
      Authorization: `Bearer ${token}`,
      'X-Olivares-Tenant': tenant,
    },
    data: {
      email: 'luis-secrets@example.com',
      password: `${luisPassword}-initial`,
      tenant,
      role,
    },
  })
  expect(created.ok(), await created.text()).toBe(true)
  // An initial password is changed at the first sign-in, as a person does.
  const first = await page.request.post('/v1/auth/login', {
    data: {
      email: 'luis-secrets@example.com',
      password: `${luisPassword}-initial`,
    },
  })
  expect(first.status()).toBe(200)
  const changed = await page.request.post('/v1/account/password', {
    headers: { Authorization: `Bearer ${(await first.json()).token}` },
    data: {
      current_password: `${luisPassword}-initial`,
      new_password: luisPassword,
    },
  })
  expect([200, 204]).toContain(changed.status())

  const luis = await signedIn(
    browser,
    baseURL,
    'luis-secrets@example.com',
    luisPassword,
  )
  const luisAnswers = recordAnswers(luis)
  try {
    const nav = luis.getByRole('navigation', { name: 'Main navigation' })
    await expect(nav).toBeVisible()
    await expect(nav.getByRole('link', { name: 'Administration' })).toHaveCount(
      0,
    )
    for (const address of ['/console?tab=secrets', '/connections']) {
      await luis.goto(address)
      if (role === 'viewer') {
        await expect(
          luis.getByText('Administration is not in your role'),
        ).toBeVisible()
      } else {
        // A Business member may hold a department's own administration, so the page opens on
        // what is theirs (the department switcher) instead of a refusal: the organization's
        // secrets are neither offered as a tab nor drawn.
        await expect(
          luis.getByRole('heading', { level: 1 }).first(),
        ).toBeVisible()
        await expect(
          luis.getByRole('main').getByText('Loading…', { exact: true }),
        ).toHaveCount(0)
        await expect(luis.getByRole('tab', { name: 'Secrets' })).toHaveCount(0)
        await expect(
          luis.getByRole('region', { name: 'Secrets that agents use' }),
        ).toHaveCount(0)
      }
      await expect(luis.getByText('facturas-token')).toHaveCount(0)
    }
    const luisToken = await sessionToken(luis)
    const asLuis = {
      Authorization: `Bearer ${luisToken}`,
      'X-Olivares-Tenant': tenant,
    }
    // From the API with his own token the secret is in no list he can read.
    const tenantList = await luis.request.get('/v1/console/secrets', {
      headers: asLuis,
      params: { scope: 'tenant' },
    })
    if (tenantList.ok())
      expect(await tenantList.text()).not.toContain('env/facturas-token')
    else expect([403, 404]).toContain(tenantList.status())
    const storeList = await luis.request.get('/v1/console/secrets', {
      headers: asLuis,
    })
    expect([403, 404]).toContain(storeList.status())
    await valueIsNowhere(luis, SECOND)
    for (const body of luisAnswers) {
      expect(body).not.toContain(FIRST)
      expect(body).not.toContain(SECOND)
    }
  } finally {
    await luis.close()
  }

  // 5. Removed: the row leaves the place.
  await page.goto('/console?tab=secrets')
  await place
    .getByRole('row', { name: /facturas-token/ })
    .getByRole('button', { name: 'Delete' })
    .click()
  const confirm = page.getByRole('dialog', { name: 'Delete secret' })
  await confirm.getByRole('button', { name: 'Delete' }).click()
  await expect(place.getByRole('row', { name: /facturas-token/ })).toHaveCount(
    0,
  )

  // No answer the administrator's browser received ever carried a value.
  for (const body of answers) {
    expect(body).not.toContain(FIRST)
    expect(body).not.toContain(SECOND)
  }
})
