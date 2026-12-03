// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, test } from '@playwright/test'
import { openSessionsPlace } from './browser-session'
import { openStartComposer } from './session-launch-form'

// Drives the REAL Claude Code OPERATE portal against a live olivares binary
// serving the embedded bundle: first-boot setup → login → navigate to the portal →
// the governed empty states, the create form, and the workspaces tab.
//
// The full create→attach→stop LIFECYCLE needs a real `claude` binary + a wired
// Runner/CredentialSource (deny-closed without them — there is no `claude` in CI), so
// that path is proven by the modules/sessions fakeRunner tests (runtime_test.go,
// runtime_governance_test.go). This e2e proves the operator-facing portal is wired,
// navigable and honest with no SSH. scripts/web-e2e.sh boots the engine and exports
// the one-time setup token; without it the test is skipped.
const setupToken = process.env.PLAYWRIGHT_SETUP_TOKEN ?? ''
const PASSWORD = 'correct-horse-battery-staple-42'

test('Claude Code portal: setup → login → navigate → create form → workspaces', async ({
  page,
}) => {
  test.skip(
    !setupToken,
    'PLAYWRIGHT_SETUP_TOKEN not set — run via scripts/web-e2e.sh',
  )
  test.setTimeout(90_000)
  page.setDefaultTimeout(10_000)

  // First boot → setup, which signs the superadmin in (it sees every nav group).
  await page.goto('/setup')
  await page.locator('#token').fill(setupToken)
  await page.locator('#setup-email').fill('admin@example.com')
  await page.locator('#setup-password').fill(PASSWORD)
  await page.getByRole('button', { name: /create administrator/i }).click()

  // Setup signs the new administrator in and opens the setup wizard (pages/setup.tsx).
  await page.waitForURL('**/sessions')

  await expect(await openSessionsPlace(page)).toBeVisible()
  // The first run is the empty list as a state ( V14): its name, one sentence and
  // one New session pill. The composer is not drawn until the pill is pressed.
  const main = page.getByRole('main')
  await expect(
    main.getByRole('heading', { name: 'No sessions yet', exact: true }),
  ).toBeVisible()
  await expect(
    main.getByText(
      'A session runs Claude Code, Codex or another tool in one of your folders. Start with a message.',
    ),
  ).toBeVisible()
  await expect(main.locator('[data-slot="brand-mark"]')).toBeVisible()
  await expect(
    main.getByRole('button', { name: 'New session', exact: true }),
  ).toHaveCount(1)
  await expect(page.getByTestId('work-start')).toHaveCount(0)
  // Source facets belong to the Table view, reached through the list's own menu.
  // An empty estate needs no fabricated session to reach or use that view.
  await expect(page.getByLabel('All sources')).toHaveCount(0)
  await page.getByTestId('sessions-list-menu').click()
  await page
    .getByRole('menuitem', { name: 'Show as table', exact: true })
    .click()
  const source = page.getByRole('combobox', { name: 'All sources' })
  await expect(source).toBeVisible()
  for (const name of ['Launched', 'Discovered', 'All sources']) {
    await source.click()
    await page.getByRole('option', { name, exact: true }).click()
    await expect(source).toContainText(name)
    await expect(page.getByText('No sessions yet')).toBeVisible()
  }
  await page
    .getByRole('button', { name: 'Back to sessions', exact: true })
    .click()

  // The create form is the visual equivalent of the CLI launch: New session focuses the
  // composer, and its folder pill's More options opens it.
  await openStartComposer(page, page.getByRole('main'))
  await page.getByRole('button', { name: /^Folder: / }).click()
  await page
    .getByRole('menuitem', { name: 'More options', exact: true })
    .click()
  const dialog = page.getByRole('dialog')
  await expect(
    dialog.getByRole('heading', { name: 'New session', exact: true }),
  ).toBeVisible()
  await dialog
    .getByRole('button', { name: 'Advanced options', exact: true })
    .click()
  // The privileged-mode warning must be honest BEFORE launch, so this actually
  // PICKS bypassPermissions and asserts the warning — the previous version only
  // clicked at the control and asserted nothing, and it clicked at a role that does
  // not exist: the trigger is a <button> that sets role="combobox" explicitly, so
  // the explicit role wins and getByRole('button') can never match it. Measured in
  // Chromium: <BUTTON role="combobox" aria-label="Permission mode">.
  await page
    .getByRole('combobox', { name: /Permission mode/i })
    .first()
    .click()
  await page.getByRole('option', { name: 'bypassPermissions' }).click()
  await expect(page.getByText(/privileged launch/i).first()).toBeVisible()

  // Close the SELECT, then the DIALOG. Two Escapes, not one: the first only
  // dismisses whatever popup is on top, and a dialog left open swallows every click
  // that follows — which is how this reads as "the Workspaces tab is missing".
  await page.keyboard.press('Escape')
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()

  // The workspaces tab is the governed file plane.
  await page.getByTestId('sessions-list-menu').click()
  await page.getByRole('menuitem', { name: 'Workspaces' }).click()
  await expect(page.getByText('No workspaces registered')).toBeVisible()

  await page.screenshot({ path: 'playwright-report/agentops.png' })
})
