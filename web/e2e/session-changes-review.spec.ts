// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Review real folder changes through the embedded Community console. The repository
// harness supplies the engine and a fixture session; no model inference is exercised.
// Run: E2E_SPECS=e2e/session-changes-review.spec.ts scripts/e2e-session-conversation.sh
import { execFileSync } from 'node:child_process'
import { unlinkSync, utimesSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test } from '@playwright/test'
import { signInFixture } from './fixture-sign-in'

const demoTenant = process.env.DEMO_TENANT ?? ''
const fixtureOn = process.env.CONVERSATION_FIXTURE === '1'
const folder = process.env.E2E_SESSION_FOLDER ?? ''
const runRef = process.env.E2E_CAPTURE_RUN_REF ?? ''

const git = (...args: string[]) =>
  execFileSync(
    'git',
    [
      '-c',
      'user.name=Fixture',
      '-c',
      'user.email=fixture@example.invalid',
      '-c',
      'commit.gpgsign=false',
      ...args,
    ],
    { cwd: folder, env: { ...process.env, GIT_CONFIG_GLOBAL: '/dev/null' } },
  )

test('Changes review is usable at desktop and phone sizes', async ({
  page,
}, testInfo) => {
  test.setTimeout(240_000)
  test.skip(
    !demoTenant || !fixtureOn || !folder || !runRef,
    'run through scripts/e2e-session-conversation.sh',
  )
  git('init', '-q', '-b', 'main')
  writeFileSync(join(folder, 'README.md'), '# Title\nbefore\n')
  git('add', 'README.md')
  git('commit', '-q', '-m', 'first')
  writeFileSync(join(folder, 'README.md'), '# Title\nafter\n')
  writeFileSync(join(folder, 'image.bin'), Buffer.from([0, 1, 2, 3]))
  writeFileSync(join(folder, 'large.txt'), 'Large file line\n'.repeat(20000))
  await signInFixture(
    page,
    { email: 'demo@olivares.local', password: 'olivares-demo-estate' },
    20_000,
  )
  for (const width of [1440, 390]) {
    for (const theme of ['light', 'dark']) {
      await page.setViewportSize({ width, height: width === 390 ? 844 : 900 })
      await page.evaluate((theme) => {
        localStorage.setItem('olivares.theme', theme)
        localStorage.setItem('olivares.lang', 'en')
      }, theme)
      await page.goto(
        `/sessions?session=run:${runRef}&pane=context&panel=changes`,
      )
      const list = page.getByTestId('changes-list')
      const row = list.getByRole('button', { name: /README\.md/ })
      const maximize = list.getByRole('button', { name: 'Maximize' })
      await expect(row).toBeVisible({ timeout: 30_000 })
      await page.screenshot({
        path: testInfo.outputPath(`list-${width}-${theme}.png`),
      })
      await expect.soft(row).toContainText('+1')
      await expect.soft(row).toContainText('−1')
      // The file unfolds under its row, and opens large from there.
      await row.click()
      await expect(row).toHaveAttribute('aria-expanded', 'true')
      await expect(list.getByTestId('changes-file')).toContainText('after')
      await page.screenshot({
        path: testInfo.outputPath(`in-place-${width}-${theme}.png`),
      })
      const dialog = page.getByRole('dialog').filter({
        has: page.getByRole('heading', { name: 'README.md', exact: true }),
      })
      await expect(dialog).not.toBeVisible()
      await maximize.click()
      await expect(dialog).toBeVisible()
      await expect(dialog.locator('[data-slot="code-diff"]')).toContainText(
        'after',
      )
      await page.screenshot({
        path: testInfo.outputPath(`diff-${width}-${theme}.png`),
      })
      await dialog.getByRole('radio', { name: 'Unified', exact: true }).click()
      await expect(dialog.locator('.cm-mergeView')).toHaveCount(0)
      await dialog.getByRole('radio', { name: 'Split', exact: true }).click()
      await expect(dialog.locator('.cm-mergeView')).toHaveCount(1)
      await dialog.getByRole('checkbox', { name: 'Reviewed' }).check()
      await page.keyboard.press('Escape')
      await expect(dialog).not.toBeVisible()
      await expect(row).toBeFocused()
      await expect(row).toHaveAttribute('aria-expanded', 'true')
      await expect(
        list.getByRole('checkbox', { name: 'Reviewed' }),
      ).toBeChecked()
      for (const [name, message] of [
        ['image.bin', 'Binary file'],
        ['large.txt', 'Showing the first 256 KB.'],
      ]) {
        await list
          .getByRole('button', { name: new RegExp(name.replace('.', '\\.')) })
          .click()
        await expect(row).toHaveAttribute('aria-expanded', 'false')
        await expect(list).toContainText(message)
        await maximize.click()
        const fileDialog = page
          .getByRole('dialog')
          .filter({ has: page.getByRole('heading', { name, exact: true }) })
        await expect(fileDialog).toContainText(message)
        await page.screenshot({
          path: testInfo.outputPath(`${name}-${width}-${theme}.png`),
        })
        await page.keyboard.press('Escape')
      }
      // A file removed after the list was read produces a real file-read error.
      unlinkSync(join(folder, 'README.md'))
      await row.click()
      await maximize.click()
      await expect(dialog).toContainText('The changes could not be read.', {
        timeout: 15_000,
      })
      await page.screenshot({
        path: testInfo.outputPath(`error-${width}-${theme}.png`),
      })
      await page.keyboard.press('Escape')
      writeFileSync(join(folder, 'README.md'), '# Title\nafter\n')
    }
  }
  for (const name of ['README.md', 'image.bin', 'large.txt'])
    utimesSync(join(folder, name), new Date(0), new Date(0))
  for (const width of [1440, 390]) {
    for (const theme of ['light', 'dark']) {
      await page.setViewportSize({ width, height: width === 390 ? 844 : 900 })
      await page.evaluate(
        (theme) => localStorage.setItem('olivares.theme', theme),
        theme,
      )
      await page.reload()
      await expect(page.getByTestId('session-changes')).toContainText(
        'No file has changed yet.',
      )
      await page.screenshot({
        path: testInfo.outputPath(`empty-${width}-${theme}.png`),
      })
    }
  }
})
