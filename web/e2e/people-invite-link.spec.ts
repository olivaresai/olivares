// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Step 4 of the member-role work (J2): People on a server with no invitation mailer. Invite shows the link on
// the screen; a second browser opens it, sets a password and signs in; the role select names
// the editor role Developer and, where the server gives it (server-info `roles`), offers
// Member; the change survives a reload; Remove ends the person's access.
// The component checks CI runs for the same rows: features/console/people-tab.test.tsx
// («the roles this server gives, by their names», «a role changes from its row», «Remove,
// where the engine accepts it») and core/api server_info_roles_test.go.
import { expect, test } from '@playwright/test'

const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
const password = 'correct-horse-battery-staple-42'
const invitee = 'ana-link@example.com'

// Passwords and single-use links must never appear in automatic artifacts.
test.use({ screenshot: 'off', trace: 'off', video: 'off' })

test('People: the invitation link on the screen, the Developer role, and Remove', async ({
  browser,
  baseURL,
  ignoreHTTPSErrors,
}) => {
  test.setTimeout(180_000)
  expect(
    Boolean(setupToken),
    'Run through scripts/web-e2e.sh on a fresh engine',
  ).toBe(true)
  const admin = await browser.newPage({ baseURL, ignoreHTTPSErrors })
  try {
    await admin.goto('/setup')
    await admin.locator('#token').fill(setupToken)
    await admin.locator('#setup-email').fill('people-admin@example.com')
    await admin.locator('#setup-password').fill(password)
    await admin.getByRole('button', { name: /create administrator/i }).click()
    await expect(admin).toHaveURL(/\/sessions$/)

    // The engine has no mailer: the invitation's link comes back to this screen.
    const info = await (await admin.request.get('/v1/server-info')).json()
    expect(info.invite_delivery_unavailable).toBe(true)
    const givesMember = (info.roles as string[]).includes('member')

    await admin.goto('/identity')
    await admin.getByRole('button', { name: 'Invite', exact: true }).click()
    await admin.locator('#ob-email').fill(invitee)
    await admin
      .getByRole('button', { name: 'Create invitation', exact: true })
      .click()
    const linkField = admin.getByLabel('Invitation link', { exact: true })
    await expect(linkField).toBeVisible()
    const link = await linkField.inputValue()
    expect(link).toContain('/accept-invite')
    await admin.getByRole('button', { name: 'Done', exact: true }).click()

    // A second browser opens the link, sets a password and signs in.
    const person = await browser.newContext({ baseURL, ignoreHTTPSErrors })
    try {
      const page = await person.newPage()
      await page.goto(link)
      await expect(page.getByText(/You will join as Developer/)).toBeVisible()
      await page.locator('#invite-password').fill(password)
      await page.locator('#invite-confirm').fill(password)
      // The activation answers before the page moves on: leaving at once aborted the request,
      // and the sign-in below then found no password.
      const accepted = page.waitForResponse(
        (r) =>
          r.url().endsWith('/v1/invites/accept') &&
          r.request().method() === 'POST',
      )
      await page.getByRole('button', { name: /activate account/i }).click()
      expect((await accepted).status()).toBe(200)
      // Activation signs the person in where they accepted, so that browser has no sign-in
      // form; a browser of its own proves the password works by itself.
      const fresh = await browser.newContext({ baseURL, ignoreHTTPSErrors })
      const signedIn = await fresh.newPage()
      await signedIn.goto('/login')
      await signedIn.locator('#email').fill(invitee)
      await signedIn.locator('#password').fill(password)
      await signedIn.getByRole('button', { name: /^sign in$/i }).click()
      await expect(signedIn).not.toHaveURL(/\/login/)

      // The role, by its name, changed and kept across a reload.
      await admin.reload()
      const role = admin.getByRole('combobox', { name: `Role of ${invitee}` })
      await expect(role).toHaveText('Developer')
      const change = async (to: string) => {
        await role.click()
        await admin.getByRole('option', { name: to, exact: true }).click()
        await admin
          .getByRole('button', { name: 'Change role', exact: true })
          .click()
        await expect(role).toHaveText(to)
      }
      await role.click()
      const offered = await admin.getByRole('option').allTextContents()
      await admin.keyboard.press('Escape')
      expect(offered.includes('Member')).toBe(givesMember)
      expect(offered).not.toContain('Editor')
      await change(givesMember ? 'Member' : 'Viewer')
      await change('Developer')
      await admin.reload()
      await expect(
        admin.getByRole('combobox', { name: `Role of ${invitee}` }),
      ).toHaveText('Developer')

      // Remove ends their access.
      await admin
        .getByRole('button', { name: `Row actions for ${invitee}` })
        .click()
      await admin
        .getByRole('menuitem', {
          name: `Remove ${invitee} from the organization`,
        })
        .click()
      await admin
        .getByRole('dialog')
        .getByRole('button', { name: 'Remove', exact: true })
        .click()
      await expect(
        admin.getByRole('combobox', { name: `Role of ${invitee}` }),
      ).toHaveCount(0)
      await expect
        .poll(async () => {
          const r = await signedIn.request.get('/v1/auth/whoami')
          return r.status() === 401 ? 0 : (await r.json()).grants.length
        })
        .toBe(0)
      await fresh.close()
    } finally {
      await person.close()
    }
  } finally {
    await admin.close()
  }
})
