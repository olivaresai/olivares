// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// Exercise the public invitation flow against the fresh Community engine.
import { expect, test, type Page } from '@playwright/test'

const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
const password = 'correct-horse-battery-staple-42'

// Passwords and single-use links must never appear in automatic artifacts.
test.use({ screenshot: 'off', trace: 'off', video: 'off' })

async function capture(page: Page, name: string) {
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 900 })
    for (const theme of ['light', 'dark']) {
      await page
        .locator('html')
        .evaluate(
          (html, dark) => html.classList.toggle('dark', dark),
          theme === 'dark',
        )
      await page.screenshot({
        path: `playwright-report/people/${name}-${width}-${theme}.png`,
        fullPage: true,
        mask: [
          page.locator('input[type="password"]'),
          page.getByLabel('Invitation link', { exact: true }),
        ],
      })
    }
  }
  await page.setViewportSize({ width: 1440, height: 900 })
}

test('invitation link: create, accept, sign in, change role, and remove', async ({
  page,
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
    await admin.locator('#setup-email').fill('invite-admin@example.com')
    await admin.locator('#setup-password').fill(password)
    await admin.getByRole('button', { name: /create administrator/i }).click()
    await expect(admin).toHaveURL(/\/sessions$/)
    await admin.goto('/identity')
    await expect(
      admin.getByRole('heading', { name: 'Active members', exact: true }),
    ).toBeVisible()
    await expect(
      admin.getByRole('button', {
        name: 'Row actions for invite-admin@example.com',
      }),
    ).toHaveCount(0)
    await capture(admin, 'empty-invitations')
    await admin.getByRole('button', { name: 'Invite', exact: true }).click()
    await capture(admin, 'invite-form')
    await admin.locator('#ob-email').fill('invited-editor@example.com')
    await admin
      .getByRole('button', { name: 'Create invitation', exact: true })
      .click()
    const linkField = admin.getByLabel('Invitation link', { exact: true })
    await expect(linkField).toBeVisible()
    const link = await linkField.inputValue()
    await capture(admin, 'invitation-created')
    await admin.getByRole('button', { name: 'Done', exact: true }).click()
    await capture(admin, 'pending-invitation')

    await page.goto('/accept-invite')
    await expect(page.getByRole('alert')).toContainText(/incomplete/i)
    await capture(page, 'incomplete-link')
    await page.goto('/login')
    await page.goto('/accept-invite#token=olvi_bogus_token')
    await page.locator('#invite-password').fill(password)
    await page.locator('#invite-confirm').fill(password)
    await page.getByRole('button', { name: /activate account/i }).click()
    await expect(page.getByRole('alert')).toContainText(/not valid/i)
    await capture(page, 'invalid-link')

    await page.goto('/login')
    await page.evaluate((url) => {
      window.location.href = url
    }, link)
    await expect(page.locator('#invite-password')).toBeVisible()
    await expect(page).not.toHaveURL(/token=/)
    await capture(page, 'accept-invitation')
    await page.locator('#invite-password').fill(password)
    await page.locator('#invite-confirm').fill(password)
    const accepted = page.waitForResponse(
      (r) =>
        r.url().endsWith('/v1/invites/accept') &&
        r.request().method() === 'POST',
    )
    await page.getByRole('button', { name: /activate account/i }).click()
    expect((await accepted).status()).toBe(200)
    await capture(page, 'account-activated')

    // A fresh context proves the password works independently of acceptance's cookie.
    const signedIn = await browser.newPage({ baseURL, ignoreHTTPSErrors })
    try {
      await signedIn.goto('/login')
      await signedIn.locator('#email').fill('invited-editor@example.com')
      await signedIn.locator('#password').fill(password)
      await signedIn.getByRole('button', { name: /^sign in$/i }).click()
      await expect(signedIn).toHaveURL(/\/sessions$/)
      await capture(signedIn, 'editor-signed-in')
      await signedIn.getByRole('button', { name: /, Account$/ }).click()
      await signedIn
        .getByRole('menuitem', { name: 'Change password', exact: true })
        .click()
      await capture(signedIn, 'own-password')
      await signedIn
        .getByLabel('Current password', { exact: true })
        .fill(password)
      await signedIn
        .getByLabel('New password', { exact: true })
        .fill(`${password}-new`)
      await signedIn
        .getByLabel('Confirm new password', { exact: true })
        .fill(`${password}-new`)
      await signedIn
        .getByRole('dialog')
        .getByRole('button', { name: 'Change password', exact: true })
        .click()
      await expect(signedIn.getByRole('dialog')).toHaveCount(0)
      // The organizations this sign-in holds; a sign-in that ended holds none.
      const grants = async () => {
        const r = await signedIn.request.get('/v1/auth/whoami')
        return r.status() === 401 ? [] : ((await r.json()).grants as unknown[])
      }
      expect(await grants()).toHaveLength(1)

      await admin.reload()
      const role = admin.getByRole('combobox', {
        name: 'Role of invited-editor@example.com',
      })
      await expect(role).toBeVisible()
      await admin.setViewportSize({ width: 390, height: 844 })
      const peopleScroll = admin.getByRole('region', { name: 'Active members' })
      await peopleScroll.focus()
      await expect(peopleScroll).toBeFocused()
      await peopleScroll.press('ArrowRight')
      await expect
        .poll(() => peopleScroll.evaluate((el) => el.scrollLeft))
        .toBeGreaterThan(0)
      await capture(admin, 'people')
      const search = admin.getByRole('searchbox')
      await search.fill('nobody-matches-this-address')
      await capture(admin, 'no-matching-people')
      await search.clear()
      await role.click()
      await admin.getByRole('option', { name: 'Viewer', exact: true }).click()
      await capture(admin, 'change-role')
      await admin
        .getByRole('button', { name: 'Change role', exact: true })
        .click()
      await expect(role).toHaveText('Viewer')
      await expect(role).toBeFocused()
      await admin
        .getByRole('button', {
          name: 'Row actions for invited-editor@example.com',
        })
        .click()
      await capture(admin, 'person-actions')
      await admin
        .getByRole('menuitem', {
          name: 'Remove invited-editor@example.com from the organization',
        })
        .click()
      await capture(admin, 'remove-person')
      await admin
        .getByRole('dialog')
        .getByRole('button', { name: 'Remove', exact: true })
        .click()
      await expect(role).toHaveCount(0)
      await capture(admin, 'person-removed')
      // The removed person's open console no longer holds the organization.
      await expect.poll(grants).toHaveLength(0)
      await signedIn.reload()
      await capture(signedIn, 'removed-person-view')
    } finally {
      await signedIn.close()
    }
  } finally {
    await admin.close()
  }
})
