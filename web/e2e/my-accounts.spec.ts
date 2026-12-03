// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A member, not a system administrator, opens Settings > My accounts, makes their own
// account of a tool, signs it in through the tool's own login and sees it signed in; another
// member's page shows none of it, and the engine gives them none of it either.
//
// The engine decides everything: the account is made, listed, signed in and refused by the
// real engine, on its real sign-in routes. The vendor is the one stand-in, on the engine's
// side: scripts/web-e2e.sh starts this spec's engine with web/e2e/fixtures/vendor-login-standin.sh
// in Claude Code's place (the marker line below asks for it), because no vendor is reachable
// from the test host. Nothing the browser receives is fulfilled or rewritten.
// e2e-engine: vendor-login-standin
//
// The engine side is also CI's: modules/sessions provider_account_member_test.go (each
// refusal by its status, another organization's included) and
// cmd/olivares/internal/agenttoolsapi signin_owner_audit_test.go (every act audited). The
// member role is given by a Business build: elsewhere the spec is skipped, saying why.
import { expect, test, type Browser, type Page } from '@playwright/test'
import { journeyShellLink } from './browser-session'
import { sessionToken } from './live-session'

const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
const password = 'correct-horse-battery-staple-42'

test.use({ screenshot: 'off', trace: 'off', video: 'off' })

async function signedIn(
  browser: Browser,
  baseURL: string | undefined,
  email: string,
): Promise<Page> {
  const page = await browser.newPage({ baseURL })
  await page.addInitScript(() => localStorage.setItem('olivares.lang', 'en'))
  await page.goto('/login')
  await page.locator('#email').fill(email)
  await page.locator('#password').fill(password)
  await page.getByRole('button', { name: /^sign in$/i }).click()
  await page.waitForURL((url) => !url.pathname.startsWith('/login'))
  await expect(journeyShellLink(page)).toBeVisible({ timeout: 15_000 })
  return page
}

test('a member connects their own account, and nobody else sees it', async ({
  page,
  browser,
  baseURL,
}) => {
  test.setTimeout(180_000)
  expect(
    Boolean(setupToken),
    'Run through scripts/web-e2e.sh on a fresh engine',
  ).toBe(true)
  await page.goto('/setup')
  await page.locator('#token').fill(setupToken)
  await page.locator('#setup-email').fill('accounts-admin@example.com')
  await page.locator('#setup-password').fill(password)
  await page.getByRole('button', { name: /create administrator/i }).click()
  await expect(page).toHaveURL(/\/sessions$/)
  const info = await (await page.request.get('/v1/server-info')).json()
  test.skip(
    !(info.roles as string[] | undefined)?.includes('member'),
    'The member role is given by a Business build',
  )

  const token = await sessionToken(page)
  const whoami = await (
    await page.request.get('/v1/auth/whoami', {
      headers: { Authorization: `Bearer ${token}` },
    })
  ).json()
  const tenant = whoami.grants[0].tenant as string
  for (const email of [
    'avery-accounts@example.com',
    'logan-accounts@example.com',
  ]) {
    const r = await page.request.post('/v1/users', {
      data: { email, password, tenant, role: 'member' },
      headers: { Authorization: `Bearer ${token}` },
    })
    expect(r.status(), await r.text()).toBe(201)
  }

  // Avery makes her own account in Settings > My accounts.
  const avery = await signedIn(browser, baseURL, 'avery-accounts@example.com')
  let ref: string
  try {
    await avery.goto('/settings?section=accounts')
    await avery.getByRole('button', { name: 'Create my account' }).click()
    const list = avery.getByRole('list', { name: 'Your accounts' })
    await expect(list.getByRole('listitem')).toHaveCount(1)
    const averyToken = await sessionToken(avery)
    const mine = await (
      await avery.request.get('/v1/m/sessions/provider-accounts/mine', {
        headers: {
          Authorization: `Bearer ${averyToken}`,
          'X-Olivares-Tenant': tenant,
        },
      })
    ).json()
    expect(mine.items).toHaveLength(1)
    ref = mine.items[0].account_ref as string

    // Her own sign-in, through the tool's own login: the engine starts it and shows the
    // vendor's link, takes the code she pastes and reads what the tool then says.
    const row = list.getByRole('listitem')
    await expect(row.getByText('Not signed in')).toBeVisible()
    await row
      .getByRole('button', { name: /^(Sign in with Claude|Continue)$/ })
      .first()
      .click()
    await expect(
      row.getByRole('link', { name: 'Open the sign-in page' }),
    ).toBeVisible()
    await row.getByLabel('Code from the sign-in page').fill('standin-good-code')
    await row.getByRole('button', { name: 'Continue' }).last().click()
    await expect(
      row.getByText('Signed in as avery@vendor.invalid'),
    ).toBeVisible()
    const status = await avery.request.get(
      `/v1/m/sessions/provider-accounts/${ref}/sign-in`,
      {
        headers: {
          Authorization: `Bearer ${averyToken}`,
          'X-Olivares-Tenant': tenant,
        },
      },
    )
    expect(status.status()).toBe(200)
    expect((await status.json()).signed_in).toBe(true)
  } finally {
    await avery.close()
  }

  // Logan sees none of it, on the page or from the engine.
  const logan = await signedIn(browser, baseURL, 'logan-accounts@example.com')
  try {
    await logan.goto('/settings?section=accounts')
    await expect(
      logan.getByRole('button', { name: 'Create my account' }),
    ).toBeVisible()
    await expect(logan.getByText('avery@vendor.invalid')).toHaveCount(0)
    const loganToken = await sessionToken(logan)
    const headers = {
      Authorization: `Bearer ${loganToken}`,
      'X-Olivares-Tenant': tenant,
    }
    const own = await (
      await logan.request.get('/v1/m/sessions/provider-accounts/mine', {
        headers,
      })
    ).json()
    expect(own.items).toHaveLength(0)
    // A member holds no read of the organization's accounts (403). Avery's own account does
    // not exist for Logan's sign-in, read or started (404, as an unknown reference).
    const read = await logan.request.get(
      `/v1/m/sessions/provider-accounts/${ref}`,
      { headers },
    )
    expect(read.status()).toBe(403)
    const signInRead = await logan.request.get(
      `/v1/m/sessions/provider-accounts/${ref}/sign-in`,
      { headers },
    )
    expect(signInRead.status()).toBe(404)
    const signIn = await logan.request.post(
      `/v1/m/sessions/provider-accounts/${ref}/sign-in`,
      { headers, data: {} },
    )
    expect(signIn.status()).toBe(404)
  } finally {
    await logan.close()
  }
})
