// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, test, type Page, type Response } from '@playwright/test'
import { mkdirSync } from 'node:fs'
import { sessionToken } from './live-session'

// Run last through the docs-captures harness: a successful restore stops the
// live store until restart. Every response comes from the disposable engine.
const demoTenant = process.env.DEMO_TENANT ?? ''
const DEMO_EMAIL = 'demo@olivares.local'
const DEMO_PASSWORD = 'olivares-demo-estate'
const BACKUP_PASSPHRASE = 'disposable-restore-passphrase'

test.use({ trace: 'off' })
test.describe.configure({ mode: 'serial', timeout: 240_000, retries: 0 })

interface Backup {
  id: string
  filename: string
  notes: string
}

function authHeaders(token: string): Record<string, string> {
  return {
    Authorization: `Bearer ${token}`,
    'X-Olivares-Tenant': demoTenant,
  }
}

async function loginDemo(
  page: Page,
  email = DEMO_EMAIL,
  password = DEMO_PASSWORD,
): Promise<string> {
  const loginRead = page.waitForResponse((response) => {
    const url = new URL(response.url())
    return (
      response.request().method() === 'POST' &&
      url.pathname === '/v1/auth/login'
    )
  })
  await page.goto('/login')
  await page.locator('#email').fill(email)
  await page.locator('#password').fill(password)
  await page.getByRole('button', { name: /^sign in$/i }).click()
  const response = await loginRead
  expect(response.status(), 'the disposable demo login must be real').toBe(200)
  // WHAT A FRESH SIGN-IN PAINTS. The console lands on the root, which belongs to no
  // navigation area, and the sidebar hides a closed area's panel — so the entries on
  // screen are the areas and the overview above them, not a leaf like Inventory. The
  // name is exact because neighbouring entries contain it.
  await expect(
    page
      .getByRole('navigation', { name: 'Main navigation', exact: true })
      .getByRole('link', { name: 'Settings', exact: true }),
  ).toBeVisible({
    timeout: 20_000,
  })
  return sessionToken(page)
}

function observe(
  page: Page,
  method: string,
  path: string,
  status?: number,
): Promise<Response> {
  return page.waitForResponse(
    (response) => {
      const url = new URL(response.url())
      return (
        response.request().method() === method &&
        url.pathname === path &&
        (status === undefined || response.status() === status)
      )
    },
    { timeout: 30_000 },
  )
}

async function getJSON<T>(page: Page, token: string, path: string): Promise<T> {
  const response = await page.request.get(path, { headers: authHeaders(token) })
  expect(response.ok(), `GET ${path}`).toBe(true)
  return (await response.json()) as T
}

test.beforeEach(async ({ page }) => {
  test.skip(
    !demoTenant,
    'DEMO_TENANT not set — launch a disposable seeded engine',
  )
  await page.addInitScript(
    ([tenant]) => {
      localStorage.setItem(
        'olivares.tenant',
        JSON.stringify({ state: { activeTenant: tenant }, version: 0 }),
      )
      localStorage.setItem('olivares.lang', 'en')
      localStorage.setItem('olivares.theme', 'light')
      localStorage.removeItem('olivares:api-playground')
    },
    [demoTenant],
  )
})

test('@community-restore creates, schedules and restores an encrypted backup', async ({
  page,
}) => {
  const token = await loginDemo(page)
  const backupNote = `restore-check-${Date.now()}`
  const loaded = observe(page, 'GET', '/v1/console/dr/backups', 200)
  await page.goto('/backups')
  await loaded

  await page.getByRole('button', { name: 'Create Backup' }).click()
  let dialog = page.getByRole('dialog')
  await page.keyboard.press('Escape')
  await expect(dialog).not.toBeVisible()
  await page.getByRole('button', { name: 'Create Backup' }).click()
  dialog = page.getByRole('dialog')
  await dialog.getByLabel('Notes').fill(backupNote)
  await dialog.getByLabel('Passphrase').fill(BACKUP_PASSPHRASE)
  const triggered = observe(page, 'POST', '/v1/console/dr/backup', 202)
  await dialog.getByRole('button', { name: 'Start Backup' }).click()
  const jobId = ((await (await triggered).json()) as { job_id: string }).job_id
  await expect
    .poll(
      async () => {
        const jobs = await getJSON<{
          items: Array<{ id: string; status: string }>
        }>(page, token, '/v1/console/dr/jobs')
        return jobs.items.find((job) => job.id === jobId)?.status
      },
      { timeout: 60_000, message: 'the live backup job must finish' },
    )
    .toBe('completed')
  await dialog.getByRole('button', { name: 'Close' }).first().click()
  await page.reload()

  const backups = await getJSON<{ items: Backup[] }>(
    page,
    token,
    '/v1/console/dr/backups',
  )
  const created = backups.items.find((backup) =>
    backup.notes.startsWith(backupNote),
  )
  expect(created, 'created backup must be listed').toBeTruthy()
  await page.getByPlaceholder('Search backups...').fill(backupNote)
  const detail = observe(
    page,
    'GET',
    `/v1/console/dr/backups/${created!.id}`,
    200,
  )
  await page
    .getByRole('button', { name: `Inspect ${created!.filename}` })
    .click()
  await detail
  await expect(page.getByRole('dialog')).toContainText(created!.filename)
  await page.keyboard.press('Escape')

  const downloadResponse = observe(
    page,
    'GET',
    `/v1/console/dr/backups/${created!.id}/download`,
    200,
  )
  const downloadEvent = page.waitForEvent('download')
  await page
    .getByRole('button', { name: `Download ${created!.filename}` })
    .click()
  await downloadResponse
  const download = await downloadEvent
  expect(download.suggestedFilename()).toBe(created!.filename)

  await page.getByRole('tab', { name: 'Schedule' }).click()
  await expect(page.getByLabel('Enable automated backups')).toBeVisible()
  const enabled = await page.getByLabel('Enable automated backups').isChecked()
  if (!enabled) await page.getByLabel('Enable automated backups').click()
  await page.getByLabel('Cron Expression').fill('0 3 * * *')
  await page.getByLabel('Retention (days)').fill('31')
  await page.getByLabel('Require dual-control for restore').click()
  await page.getByLabel('Require dual-control for restore').click()
  const scheduleSaved = observe(page, 'PUT', '/v1/console/dr/schedule', 200)
  await page.getByRole('button', { name: 'Save Schedule' }).click()
  expect((await scheduleSaved).request().postDataJSON()).toMatchObject({
    enabled: true,
    cron: '0 3 * * *',
    retain_days: 31,
    require_dual_control_restore: false,
  })

  const bundle = await page.request.get(
    `/v1/console/dr/backups/${created!.id}/download`,
    { headers: authHeaders(token) },
  )
  expect(bundle.status()).toBe(200)
  const bundlePayload = {
    name: created!.filename,
    mimeType: 'application/octet-stream',
    buffer: await bundle.body(),
  }
  await page.getByRole('button', { name: 'Restore', exact: true }).click()
  dialog = page.getByRole('dialog')
  const chooseFile = page.waitForEvent('filechooser')
  await dialog.getByRole('button', { name: 'Choose File' }).click()
  await (await chooseFile).setFiles(bundlePayload)
  const uploaded = observe(page, 'POST', '/v1/console/dr/restore/upload', 200)
  await dialog.getByRole('button', { name: 'Upload' }).click()
  const uploadId = ((await (await uploaded).json()) as { upload_id: string })
    .upload_id
  await dialog.getByLabel('Passphrase').fill(BACKUP_PASSPHRASE)
  await dialog.getByRole('button', { name: 'Apply Restore' }).click()
  const confirm = page.getByRole('dialog').last()
  await confirm.getByRole('textbox').fill('RESTORE')
  const applied = observe(
    page,
    'POST',
    `/v1/console/dr/restore/${uploadId}/apply`,
    202,
  )
  await confirm.getByRole('button', { name: 'Restore Now' }).click()
  const restoreJob = ((await (await applied).json()) as { job_id: string })
    .job_id
  await expect
    .poll(
      async () => {
        const jobs = await getJSON<{
          items: Array<{ id: string; status: string; error?: string }>
        }>(page, token, '/v1/console/dr/jobs')
        return jobs.items.find((job) => job.id === restoreJob)?.status
      },
      { timeout: 90_000, message: 'the disposable restore must finish' },
    )
    .toMatch(/^(completed|failed)$/)
  const terminalRestore = (
    await getJSON<{
      items: Array<{ id: string; status: string; error?: string }>
    }>(page, token, '/v1/console/dr/jobs')
  ).items.find((job) => job.id === restoreJob)
  expect(
    terminalRestore,
    'the restore job must remain inspectable',
  ).toBeTruthy()
  expect(terminalRestore?.status, terminalRestore?.error).toBe('completed')
  await expect(dialog).toContainText(/restart/i)
  mkdirSync('playwright-report/operations', { recursive: true })
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 900 })
    for (const theme of ['light', 'dark']) {
      await page.locator('html').evaluate((el, dark) => {
        el.classList.toggle('dark', dark)
      }, theme === 'dark')
      await page.screenshot({
        path: `playwright-report/operations/restore-completed-${width}-${theme}.png`,
        fullPage: true,
      })
    }
  }
  await expect(
    dialog.getByRole('button', { name: 'Close' }).first(),
  ).toBeVisible()
})
