// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Four answers a person reads in the console, each on a fresh engine as an owner sees it after
// setup, nothing intercepted:
//   · People counts a pending invitation as Invited, in its row and in the counts under the list;
//   · Git publication says a folder's Remote in Files makes a target, New target opens, and a
//     refused target names its field;
//   · adding a folder the server's account cannot write shows the engine's reason, not a
//     sentence about the owner's role;
//   · a session URL the engine answers 404 to shows «Session not found», in the thread and in
//     its details, not an empty Idle session.
// The component tests CI runs for the same rows: features/console/people-tab.test.tsx,
// features/gitpublish/gitpublish-view.test.tsx, lib/hooks/use-privileged-mutation.test.tsx and
// features/sessions/work-panes.test.tsx.
import { chmod, mkdir, mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

import { expect, test, type Page } from '@playwright/test'

import { journeyShellLink } from './browser-session'
import { consoleTenant } from './console-preferences'
import { sessionToken } from './live-session'

const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
const password = 'correct-horse-battery-staple-42'
const owner = 'folders-owner@example.com'
const pending = 'pending-invite@example.com'
const developer = 'second-developer@example.com'
const notAuthorized = "Not authorized — your role can't perform this action."

// Passwords and single-use links must never appear in automatic artifacts.
test.use({ screenshot: 'off', trace: 'off', video: 'off' })
// In order, on one worker (playwright.config.ts): the first test sets the engine up. Not serial
// mode, so a failing answer does not skip the ones after it.

async function signIn(page: Page, email: string) {
  await page.goto('/login')
  await page.locator('#email').fill(email)
  await page.locator('#password').fill(password)
  await page.getByRole('button', { name: /^sign in$/i }).click()
  await expect(page).not.toHaveURL(/\/login/)
  await expect(journeyShellLink(page)).toBeVisible({ timeout: 15_000 })
}

async function invite(page: Page, email: string): Promise<string> {
  await page.goto('/identity')
  await page.getByRole('button', { name: 'Invite', exact: true }).click()
  await page.locator('#ob-email').fill(email)
  await page
    .getByRole('button', { name: 'Create invitation', exact: true })
    .click()
  const linkField = page.getByLabel('Invitation link', { exact: true })
  await expect(linkField).toBeVisible()
  const link = await linkField.inputValue()
  await page.getByRole('button', { name: 'Done', exact: true }).click()
  return link
}

test('the owner sets up a fresh engine', async ({
  browser,
  baseURL,
  ignoreHTTPSErrors,
}) => {
  expect(
    Boolean(setupToken),
    'Run through scripts/web-e2e.sh on a fresh engine',
  ).toBe(true)
  const page = await browser.newPage({ baseURL, ignoreHTTPSErrors })
  try {
    await page.goto('/setup')
    await page.locator('#token').fill(setupToken)
    await page.locator('#setup-email').fill(owner)
    await page.locator('#setup-password').fill(password)
    await page.getByRole('button', { name: /create administrator/i }).click()
    await expect(page).toHaveURL(/\/sessions$/)
  } finally {
    await page.close()
  }
})

test('People: a pending invitation reads Invited in its row and in the counts', async ({
  browser,
  baseURL,
  ignoreHTTPSErrors,
}) => {
  const page = await browser.newPage({ baseURL, ignoreHTTPSErrors })
  try {
    await signIn(page, owner)
    await invite(page, pending)
    await page.reload()
    const row = page
      .getByRole('table', { name: 'Active members' })
      .getByRole('row')
      .filter({ hasText: pending })
    await expect(row).toContainText('Invited')
    await expect(row).not.toContainText('Single sign-on')
    // Counted as the rows read: the pending invitation is Invited, everyone else Active.
    const counts = page.getByText(/^Members: \d+ · Active: \d+ · Invited: 1$/)
    await expect(counts).toBeVisible()
    const [, members, active] =
      /^Members: (\d+) · Active: (\d+)/.exec(
        (await counts.textContent()) ?? '',
      ) ?? []
    expect(Number(active)).toBe(Number(members) - 1)
  } finally {
    await page.close()
  }
})

test('Git publication says where targets come from, New target opens, a refusal names its field', async ({
  browser,
  baseURL,
  ignoreHTTPSErrors,
}) => {
  const page = await browser.newPage({ baseURL, ignoreHTTPSErrors })
  try {
    await signIn(page, owner)
    await page.goto('/git-publication')
    await expect(
      page.getByText(/A folder's Remote makes its target/),
    ).toBeVisible()
    await expect(
      page.getByRole('link', { name: 'Open Files', exact: true }),
    ).toHaveAttribute('href', '/workspace')
    await expect(page.getByText(/No folder has a Remote yet/)).toBeVisible()
    await expect(
      page.getByText(/Select a workspace and create a target/),
    ).toHaveCount(0)
    const newTarget = page.getByRole('button', {
      name: 'New target',
      exact: true,
    })
    await expect(newTarget).toBeEnabled()
    await newTarget.click()
    const dialog = page.getByRole('dialog')
    await expect(
      dialog.getByRole('combobox', { name: 'Workspace' }),
    ).toBeVisible()
    await page.keyboard.press('Escape')

    const headers = {
      Authorization: `Bearer ${await sessionToken(page)}`,
      'X-Olivares-Tenant': await consoleTenant(page),
    }
    for (const [body, field] of [
      [{}, 'workspace_id'],
      [
        { workspace_id: '0193a1b2-0000-7000-8000-000000000316' },
        'credential_binding_id',
      ],
    ] as const) {
      const answer = await page.request.post('/v1/m/gitpublish/targets', {
        headers,
        data: body,
      })
      expect(answer.status()).toBe(400)
      const error = (await answer.json()).error
      expect(error.code).toBe('invalid_request')
      expect(error.message.startsWith(`${field} `)).toBe(true)
    }
  } finally {
    await page.close()
  }
})

test("Files: a folder the server's account cannot write shows the engine's reason", async ({
  browser,
  baseURL,
  ignoreHTTPSErrors,
}) => {
  // A folder this engine's account (the account running the browser here) cannot write.
  const parent = await mkdtemp(join(tmpdir(), 'olivares-e2e-folder-'))
  const folder = join(parent, 'x')
  await mkdir(folder)
  await chmod(folder, 0o555)
  const page = await browser.newPage({ baseURL, ignoreHTTPSErrors })
  try {
    await signIn(page, owner)
    await page.goto('/workspace')
    await page.getByRole('button', { name: 'Add folder', exact: true }).click()
    const dialog = page.getByRole('dialog', {
      name: 'Add a folder of this server',
    })
    await dialog.getByLabel('Folder on the server').fill(folder)
    const answered = page.waitForResponse(
      (r) =>
        r.url().endsWith('/v1/m/sessions/workspaces') &&
        r.request().method() === 'POST',
    )
    await dialog
      .getByRole('button', { name: 'Add folder', exact: true })
      .click()
    const answer = await answered
    expect(answer.status()).toBe(403)
    expect((await answer.json()).error.code).toBe('folder_not_writable')
    await expect(
      page.getByText(/is not writable by the engine user/),
    ).toBeVisible()
    await expect(page.getByText(notAuthorized)).toHaveCount(0)
  } finally {
    await page.close()
    await chmod(folder, 0o755)
    await rm(parent, { recursive: true, force: true })
  }
})

test('a session URL the engine answers 404 to shows Session not found', async ({
  browser,
  baseURL,
  ignoreHTTPSErrors,
}) => {
  const owners = await browser.newPage({ baseURL, ignoreHTTPSErrors })
  // Wide enough that Details opens beside the thread by default (1440 px and up).
  const person = await browser.newContext({
    baseURL,
    ignoreHTTPSErrors,
    viewport: { width: 1440, height: 900 },
  })
  try {
    await signIn(owners, owner)
    const link = await invite(owners, developer)
    const page = await person.newPage()
    await page.goto(link)
    await page.locator('#invite-password').fill(password)
    await page.locator('#invite-confirm').fill(password)
    const accepted = page.waitForResponse(
      (r) =>
        r.url().endsWith('/v1/invites/accept') &&
        r.request().method() === 'POST',
    )
    await page.getByRole('button', { name: /activate account/i }).click()
    expect((await accepted).status()).toBe(200)
    // Accepting signs the person in; sign in again from a clean context with the new password.
    await person.clearCookies()
    await signIn(page, developer)

    // A session this person may not read answers 404, as one that does not exist does
    // (`GET /v1/m/sessions/runs/<id>`); the page says so instead of drawing an empty session.
    const run = '0193a1b2-0000-7000-8000-000000000323'
    const read = page.waitForResponse(
      (r) =>
        r.url().includes(`/v1/m/sessions/runs/${run}`) &&
        r.request().method() === 'GET',
    )
    await page.goto(`/sessions?session=run:${run}&pane=narrative`)
    expect((await read).status()).toBe(404)
    // The thread and the details beside it both say it; neither draws a state.
    const notFound = page.getByText('Session not found', { exact: true })
    await expect(notFound).toHaveCount(2)
    await expect(notFound.first()).toBeVisible()
    await expect(notFound.last()).toBeVisible()
    await expect(page.getByText('No session activity yet.')).toHaveCount(0)
    await expect(page.getByText('Idle', { exact: true })).toHaveCount(0)
  } finally {
    await person.close()
    await owners.close()
  }
})
