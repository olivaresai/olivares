// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// dev step 3 (J6): a member starts new work in their folder with a 1 MB document
// attached, the session writes informe.xlsx, the member downloads it from the session's
// files and the bytes are the ones written; nowhere is there a terminal.
//
// It runs on the engine of scripts/e2e-session-conversation.sh (the conversation fixture is the
// tool; its `.fixture-results` hook writes informe.xlsx), on a build that gives the member
// role, with a member already given the folder: E2E_MEMBER_EMAIL / E2E_MEMBER_PASSWORD and
// E2E_SESSION_FOLDER (that script provisions them when E2E_MEMBER_FIXTURE=1). Without them it is
// skipped and says why. The component checks CI runs
// for the same rows: features/sessions/work-surface.test.tsx («draws no terminal for a
// member»), session-results.test.tsx and components/layout/work-composer-attach.test.tsx.
import { readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test } from '@playwright/test'

const folder = process.env.E2E_SESSION_FOLDER
const email = process.env.E2E_MEMBER_EMAIL
const password = process.env.E2E_MEMBER_PASSWORD

// The signed-in member's password must never appear in automatic artifacts.
test.use({ screenshot: 'off', trace: 'off', video: 'off' })

test('a member works in their folder: a document in, a result file out, and no terminal', async ({
  page,
}) => {
  test.setTimeout(180_000)
  test.skip(
    !folder || !email || !password,
    'Requires scripts/e2e-session-conversation.sh on a build that gives the member role, ' +
      'and E2E_MEMBER_EMAIL / E2E_MEMBER_PASSWORD for a member given E2E_SESSION_FOLDER',
  )
  // What the session will write: the downloaded file must be exactly these bytes.
  const marker = join(folder!, '.fixture-results')
  const written = Buffer.from(`PK\u0003\u0004 informe ${Date.now()}`)
  writeFileSync(marker, written)
  try {
    await page.addInitScript(() => localStorage.setItem('olivares.lang', 'en'))
    await page.goto('/login')
    await page.locator('#email').fill(email!)
    await page.locator('#password').fill(password!)
    await page.getByRole('button', { name: /^sign in$/i }).click()
    await page.waitForURL((url) => !url.pathname.startsWith('/login'))
    const info = await (await page.request.get('/v1/server-info')).json()
    expect(info.roles as string[]).toContain('member')

    // The member's places: their folder's row opens New session on it (home/your-folders.tsx).
    await page.goto('/now')
    const folders = page.getByRole('region', { name: 'Your folders' })
    const startIn = folders.getByRole('button', {
      name: 'Start in Conversation fixture',
      exact: true,
    })
    await expect(startIn).toBeVisible()
    await startIn.click()

    const start = page.getByRole('dialog', { name: 'New session' })
    await expect(start.getByRole('combobox', { name: 'Folder' })).toContainText(
      'Conversation fixture',
    )
    await start
      .getByRole('textbox', { name: 'First message (optional)' })
      .fill('Write informe.xlsx from the attached contract')
    await start.getByTestId('attach-documents-input').setInputFiles({
      name: 'contract.txt',
      mimeType: 'text/plain',
      buffer: Buffer.alloc(1024 * 1024, 'a'),
    })
    await expect(start.getByText('contract.txt', { exact: true })).toBeVisible()
    await start
      .getByRole('button', { name: 'Start session', exact: true })
      .click()

    // The session's files: informe.xlsx, downloaded byte for byte.
    await expect(page.getByText('informe.xlsx is ready.')).toBeVisible({
      timeout: 60_000,
    })
    const download = page.getByRole('button', {
      name: 'Download informe.xlsx',
    })
    await expect(download).toBeVisible({ timeout: 30_000 })
    const [saved] = await Promise.all([
      page.waitForEvent('download'),
      download.click(),
    ])
    expect(readFileSync(await saved.path())).toEqual(written)

    // No terminal: no drawer, the key does not open one, and the engine refuses one.
    await expect(page.getByTestId('terminal-drawer')).toHaveCount(0)
    await page.keyboard.press('Control+j')
    await expect(page.getByTestId('terminal-drawer')).toHaveCount(0)
    await page.goto('/workspaces')
    await expect(page.getByRole('tab', { name: 'Terminal' })).toHaveCount(0)
  } finally {
    rmSync(marker, { force: true })
    rmSync(join(folder!, 'informe.xlsx'), { force: true })
  }
})
