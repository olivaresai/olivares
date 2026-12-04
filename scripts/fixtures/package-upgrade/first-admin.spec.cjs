// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// The browser of scripts/release-first-hour-package.sh, on a second machine of the server's network.
// install: the first administrator through /setup with the token the journal showed, then one person
// added by that administrator, then that person signs in. upgrade: both sign in again after the upgrade.
// No seeded session, storage or request interception.
const { randomBytes } = require('node:crypto')
const { readFileSync, writeFileSync } = require('node:fs')
const { test, expect, request } = require('@playwright/test')

const base = process.env.FIRST_HOUR_URL
const dir = process.env.FIRST_HOUR_DIR
const phase = process.env.FIRST_HOUR_PHASE
const people = `${dir}/people.json`
// The leaf is signed by the engine's own authority, which this fresh machine does not trust yet.
test.use({ baseURL: base, ignoreHTTPSErrors: true, video: 'off', trace: 'off', screenshot: 'off' })
test.setTimeout(180_000)

// The console's first steps between a sign-in and the shell, walked as a person on a fresh LAN machine
// does (journey 1): «Make the address safe» (the server's certificate and fingerprints, Continue),
// «Add the first person» (Skip: this spec adds the person through the API), and «Choose your own
// password» for a person whose password an administrator gave (a new one, kept for the upgrade leg).
async function reachShell(page, who) {
  const nav = page.getByRole('navigation', { name: 'Main navigation', exact: true })
  const step = page.getByRole('heading', { level: 1 })
  for (let i = 0; i < 6; i++) {
    await expect(nav.or(step).first()).toBeVisible({ timeout: 30_000 })
    if (await nav.isVisible()) break
    if (who && (await page.getByRole('heading', { name: 'Choose your own password', exact: true }).isVisible())) {
      const chosen = randomBytes(24).toString('hex')
      // The form's three password fields, in order: current, new, and the new one again.
      const fields = page.getByRole('main').locator('input[type="password"]')
      await expect(fields).toHaveCount(3, { timeout: 10_000 })
      await fields.nth(0).fill(who.password)
      await fields.nth(1).fill(chosen)
      await fields.nth(2).fill(chosen)
      await page.getByRole('button', { name: 'Save and continue', exact: true }).click()
      who.password = chosen
      // The change is in flight («Changing…», the fields disabled) until the step leaves.
      await expect(page.getByRole('heading', { name: 'Choose your own password', exact: true })).toBeHidden({ timeout: 30_000 })
      continue
    }
    // Continue where a step offers it; else the step's own «Skip — …» (never «Skip to content»).
    // A step's action navigates away; the next pass checks for the shell again.
    const proceed = page.getByRole('button', { name: 'Continue', exact: true })
    const skip = page.getByRole('main').getByRole('link', { name: /^Skip\s*—/ })
      .or(page.getByRole('main').getByRole('button', { name: /^Skip\s*—/ }))
    await proceed.or(skip).first().click({ timeout: 10_000 }).catch(() => undefined)
  }
  await expect(nav).toBeVisible({ timeout: 30_000 })
}

async function signIn(browser, who) {
  const context = await browser.newContext()
  const page = await context.newPage()
  await page.goto('/login')
  await page.locator('#email').fill(who.email)
  await page.locator('#password').fill(who.password)
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  await expect(page).not.toHaveURL(/\/login/, { timeout: 30_000 })
  await reachShell(page, who)
  await context.close()
}

test('install: first administrator in the browser, then a person who signs in', async ({ page, browser }) => {
  test.skip(phase !== 'install', 'the install phase only')
  const admin = { email: 'it-admin@example.invalid', password: randomBytes(24).toString('hex') }
  const person = { email: 'first-person@example.invalid', password: randomBytes(24).toString('hex') }
  writeFileSync(people, JSON.stringify({ admin, person }), { mode: 0o600 })
  const token = readFileSync(`${dir}/setup-token`, 'utf8').trim()

  await page.goto('/setup')
  await page.locator('#token').fill(token)
  await page.locator('#setup-email').fill(admin.email)
  await page.locator('#setup-password').fill(admin.password)
  const saved = page.locator('#backup-key-saved')
  // Shown only where the server asks for its backup key to be saved first.
  if ((await saved.count()) && (await saved.isEnabled())) await saved.check()
  const setup = page.waitForResponse((r) => r.url().endsWith('/v1/setup') && r.request().method() === 'POST')
  await page.getByRole('button', { name: /create administrator/i }).click()
  const answer = await setup
  expect(answer.status(), 'POST /v1/setup').toBeLessThan(300)
  const tenant = (await answer.json()).organization.tenant_id
  await reachShell(page)

  // With no mail server an invitation is not delivered here; the administrator gives the person a password.
  const api = await request.newContext({ baseURL: base, ignoreHTTPSErrors: true })
  const login = await api.post('/v1/auth/login', { data: admin })
  expect(login.status(), 'POST /v1/auth/login').toBe(200)
  const onboard = await api.post('/v1/onboard', {
    headers: { Authorization: `Bearer ${(await login.json()).token}`, 'X-Olivares-Tenant': tenant },
    data: { email: person.email, password: person.password, role: 'viewer', mode: 'password' },
  })
  expect(onboard.status(), `POST /v1/onboard: ${onboard.status()}`).toBeLessThan(300)
  await api.dispose()

  await signIn(browser, person)
  writeFileSync(people, JSON.stringify({ admin, person }), { mode: 0o600 })
})

test('upgrade: the administrator and the person still sign in', async ({ browser }) => {
  test.skip(phase !== 'upgrade', 'the upgrade phase only')
  const { admin, person } = JSON.parse(readFileSync(people, 'utf8'))
  await signIn(browser, admin)
  await signIn(browser, person)
})
