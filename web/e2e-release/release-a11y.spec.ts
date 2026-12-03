// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The automated accessibility pass (axe-core) on the release candidate: the Community
// console's own pages, served by the installed release binary, with the administrator the
// first-hour journey created (first-hour.spec.ts runs before this file and hands its
// sign-in over through FIRST_HOUR_ADMIN_FILE). Each page must have ZERO critical
// violations; serious ones are logged for follow-up, as e2e-visual/a11y.spec.ts does. A
// page that cannot be reached is a failure, never a skip.
import { readFileSync } from 'node:fs'
import AxeBuilder from '@axe-core/playwright'
import { expect, type Page, test } from '@playwright/test'

const BUSY =
  '.animate-spin:visible, .animate-pulse:visible, [aria-busy=true]:visible'

/** A page is measured once it painted its main region and stopped loading. */
async function ready(page: Page) {
  await expect(page.getByRole('main')).toBeVisible()
  await expect(page.locator(BUSY)).toHaveCount(0)
}

async function visit(page: Page, path: string) {
  await page.goto(path)
  await ready(page)
}

async function settings(page: Page, label: string) {
  await visit(page, '/settings')
  await page
    .getByRole('navigation', { name: 'Settings sections', exact: true })
    .getByRole('button', { name: label, exact: true })
    .click()
  await ready(page)
}

/** The open session's side pane with Changes in front. Below 1440 px the pane starts
 * closed, so Details opens it; the tab must be the one shown, not the one the pane falls
 * back to. */
async function sessionChanges(page: Page, session: string) {
  const url = new URL(session)
  url.searchParams.set('panel', 'changes')
  await visit(page, url.pathname + url.search)
  // Beside the work it is a toggle (aria-pressed); narrower it opens a sheet (aria-expanded).
  const details = page.getByTestId('context-toggle')
  const shown =
    (await details.getAttribute('aria-pressed')) ??
    (await details.getAttribute('aria-expanded'))
  if (shown === 'false') await details.click()
  await expect(
    page
      .getByRole('radiogroup', { name: 'Panels', exact: true })
      .getByRole('radio', { name: 'Changes', exact: true }),
  ).toHaveAttribute('aria-checked', 'true')
  await ready(page)
}

test('release container: the Community console pages have no critical axe violation', async ({
  page,
}) => {
  test.setTimeout(10 * 60_000)
  const adminFile = process.env.FIRST_HOUR_ADMIN_FILE
  expect(
    adminFile,
    'the first-hour administrator file is mandatory; never skip the pass',
  ).toBeTruthy()
  const admin = JSON.parse(readFileSync(adminFile!, 'utf8')) as {
    email: string
    password: string
  }

  await page.goto('/login')
  await page.locator('#email').fill(admin.email)
  await page.locator('#password').fill(admin.password)
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  await page.waitForURL((url) => url.pathname !== '/login')

  // A session the first-hour journey launched, the one a person opens from the list.
  let session = ''
  const pages: [string, () => Promise<void>][] = [
    ['sessions-list', () => visit(page, '/sessions')],
    [
      'session-open',
      async () => {
        await visit(page, '/sessions')
        // The journey's sessions answered their turn before this pass, so they are Done,
        // and the list hides a finished session until its foot's Show finished is
        // checked: a person opening one checks it first.
        await page
          .getByTestId('rail-footer')
          .getByRole('checkbox', { name: 'Show finished', exact: true })
          .check()
        await page
          .getByTestId('rail-row-name')
          .filter({ hasText: /: run this command/ })
          .first()
          .click()
        await page.waitForURL(/[?&]session=/)
        session = page.url()
        await ready(page)
      },
    ],
    [
      'new-session',
      // The open dialog hides the page behind it, its main region included, from the
      // accessibility tree: the dialog is what is measured.
      async () => {
        await page.goto('/sessions?newSession=1')
        const dialog = page.getByRole('dialog', {
          name: 'New session',
          exact: true,
        })
        await expect(dialog).toBeVisible()
        await expect(dialog.locator(BUSY)).toHaveCount(0)
      },
    ],
    ['files', () => visit(page, '/workspace')],
    // The journey's sessions start without a folder, so their pane has no Files tab;
    // the Files page above is measured instead.
    ['session-changes', () => sessionChanges(page, session)],
    ['settings-general', () => settings(page, 'General')],
    ['settings-keyboard', () => settings(page, 'Keyboard')],
    ['settings-modules', () => settings(page, 'Modules')],
    ['settings-edition', () => settings(page, 'Edition')],
    ['ledger', () => visit(page, '/audit')],
    [
      'rules-approvals',
      async () => {
        await visit(page, '/')
        await page
          .getByRole('navigation', { name: 'Main navigation', exact: true })
          .getByRole('link', { name: /^Rules\b/ })
          .click()
        await ready(page)
      },
    ],
    ['rules-permissions', () => visit(page, '/permissions')],
    ['security-killswitch', () => visit(page, '/killswitch')],
    ['people', () => visit(page, '/identity')],
    ['operations', () => visit(page, '/operations')],
    ['backups', () => visit(page, '/backups')],
  ]

  const summary: string[] = []
  for (const [name, open] of pages) {
    await test.step(name, async () => {
      try {
        if (name.startsWith('session-') && name !== 'session-open' && !session)
          throw new Error('no session was opened from the Sessions list')
        await open()
      } catch (error) {
        const reason = error instanceof Error ? error.message : String(error)
        summary.push(`A11Y ${name}: UNREACHABLE`)
        console.log(`A11Y ${name}: UNREACHABLE: ${reason.split('\n')[0]}`)
        expect.soft(reason, `${name} must be reachable`).toBe('')
        return
      }
      // WCAG 2.2 AA, including 2.1, as e2e-visual/a11y.spec.ts runs it.
      const results = await new AxeBuilder({ page })
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
        .analyze()
      const byImpact = (impact: string) =>
        results.violations.filter((v) => v.impact === impact)
      const critical = byImpact('critical')
      const serious = byImpact('serious')
      const line = `A11Y ${name}: ${new URL(page.url()).pathname} critical=${critical.length} serious=${serious.length}`
      summary.push(line)
      console.log(line)
      for (const v of [...critical, ...serious]) {
        console.log(`[axe ${name}] ${v.impact}: ${v.id} — ${v.help}`)
        for (const n of v.nodes)
          console.log(`    ${n.target.join(' ')} :: ${n.html.slice(0, 140)}`)
      }
      expect
        .soft(
          critical.map((v) => v.id),
          `critical a11y violations on ${name}`,
        )
        .toEqual([])
    })
  }
  console.log(['A11Y summary:', ...summary].join('\n'))
})
