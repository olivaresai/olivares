// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Reach on the real binary (issue): the MCP servers the access map shows for
// the seeded sessions are solid under their tool, and a new network destination a
// person asks for is drawn waiting (dashed) until another person approves it. Only a
// session's own credential may name a session in a request, so a person's request
// names none and Reach draws it without a tool line. Runs on the seeded demo estate
// (scripts/web-e2e-demo.sh e2e/reach-waiting.spec.ts -g 'Reach real use').
import { expect, test, type Page } from '@playwright/test'
import {
  browserSessionHeaders,
  journeyShellLink,
  type BrowserSession,
} from './browser-session'

const demoTenant = process.env.DEMO_TENANT ?? ''
const EMAIL = 'demo@olivares.local'
const PASSWORD = 'olivares-demo-estate'
// Not one of the seed's requests (registry.terraform.io is), so the count of waiting
// lines moves by this request alone.
const HOST = 'releases.hashicorp.com'
// The MCP servers close Claude Code's sentence (folders come first: the estate's live
// conversation fixture reaches its own folder).
const SOLID_MCP =
  /Claude Code reaches (?:[^.]*, )?filesystem \(MCP server\), github \(MCP server\)\./
// Separation of duty: the person who asks cannot approve, so a second one does.
const APPROVER_EMAIL = 'reach-approver@olivares.local'
const APPROVER_PASSWORD = 'reach-approver-passphrase'

async function signIn(
  page: Page,
  email = EMAIL,
  password = PASSWORD,
): Promise<BrowserSession> {
  await page.goto('/login')
  await page.locator('input[type=email]').first().fill(email)
  await page.locator('input[type=password]').first().fill(password)
  const login = page.waitForResponse(
    (r) =>
      r.url().endsWith('/v1/auth/login') && r.request().method() === 'POST',
  )
  await page.locator('button[type=submit]').first().click()
  const response = await login
  expect(response.status(), 'demo sign-in').toBe(200)
  await page.waitForURL((url) => !url.pathname.startsWith('/login'))
  return (await response.json()) as BrowserSession
}

test.describe('Reach real use', () => {
  test.skip(!demoTenant, 'needs the seeded demo estate (DEMO_TENANT)')

  test('session MCP reach is solid and a new network request is dashed until it is approved', async ({
    page,
    browser,
  }) => {
    const session = await signIn(page)
    const headers = browserSessionHeaders(session, demoTenant)

    await page.goto('/reach?view=graph')
    const graph = page.getByRole('img', { name: /Reach graph/ })
    await expect(graph).toHaveAccessibleName(SOLID_MCP)
    await expect(page.locator(`[data-dest="${HOST}"]`)).toHaveCount(0)
    const solid = await page.locator('path.edge:not(.is-wait)').count()
    const waiting = await page.locator('path.edge.is-wait').count()

    const created = await page.request.post('/v1/m/governance/approvals', {
      headers,
      data: {
        action: 'network.connect',
        subject_kind: 'network_destination',
        subject_ref: HOST,
        reason: 'The provider upgrade downloads the Terraform release.',
      },
    })
    expect(created.status(), await created.text()).toBe(201)
    const approval = (await created.json()) as {
      id: string
      status: string
      session_ref?: string
    }
    expect(approval.status).toBe('pending')
    expect(approval.session_ref ?? '').toBe('')

    await page.goto('/reach?view=graph')
    await expect(graph).toHaveAccessibleName(SOLID_MCP)
    await expect(page.locator(`[data-dest="${HOST}"]`)).toHaveClass(/is-wait/)
    for (const mcp of ['github', 'filesystem'])
      await expect(page.locator(`[data-dest="${mcp}"]`)).not.toHaveClass(
        /is-wait/,
      )
    // The request is drawn waiting, with no tool line: no session asked for it.
    await expect(page.locator('path.edge:not(.is-wait)')).toHaveCount(solid)
    await expect(page.locator('path.edge.is-wait')).toHaveCount(waiting + 1)
    await page.screenshot({
      path: 'test-results/reach-waiting.png',
      fullPage: true,
    })

    // Leave Reach inside the app, so coming back reads through its query cache.
    await journeyShellLink(page).click()
    await page.waitForURL((url) => !url.pathname.startsWith('/reach'))

    const approverInitialPassword = `${APPROVER_PASSWORD}-initial`
    const approver = await page.request.post('/v1/users', {
      headers,
      data: {
        email: APPROVER_EMAIL,
        display_name: 'Reach approver',
        password: approverInitialPassword,
        superadmin: true,
      },
    })
    expect(approver.status(), await approver.text()).toBe(201)
    // A password an administrator typed must be changed on first sign-in;
    // until then the engine answers every other route 403 password_change_required.
    const approverFirst = await page.request.post('/v1/auth/login', {
      data: { email: APPROVER_EMAIL, password: approverInitialPassword },
    })
    expect(approverFirst.status(), await approverFirst.text()).toBe(200)
    const approverChanged = await page.request.post('/v1/account/password', {
      headers: {
        Authorization: `Bearer ${((await approverFirst.json()) as { token: string }).token}`,
      },
      data: {
        current_password: approverInitialPassword,
        new_password: APPROVER_PASSWORD,
      },
    })
    expect([200, 204], await approverChanged.text()).toContain(
      approverChanged.status(),
    )
    const other = await browser.newContext()
    const otherPage = await other.newPage()
    const otherSession = await signIn(
      otherPage,
      APPROVER_EMAIL,
      APPROVER_PASSWORD,
    )
    const decided = await otherPage.request.post(
      `/v1/m/governance/approvals/${encodeURIComponent(approval.id)}/decisions`,
      {
        headers: browserSessionHeaders(otherSession, demoTenant),
        data: { decision: 'approve', note: 'Registry allowed.' },
      },
    )
    expect(decided.status(), await decided.text()).toBeLessThan(300)
    expect(((await decided.json()) as { status: string }).status).toBe(
      'approved',
    )
    await other.close()

    // Leave Settings mode (the sidebar renders its own section list on /settings)
    // so the main navigation places, including Audit, are visible again.
    await journeyShellLink(page).click()
    await page.waitForURL((url) => !url.pathname.startsWith('/settings'))
    const nav = page.getByRole('navigation', {
      name: 'Main navigation',
      exact: true,
    })
    // Reach is a page of Audit, listed under its More menu.
    await nav.getByRole('link', { name: 'Audit', exact: true }).click()
    await page.waitForURL((url) => url.pathname === '/audit')
    await page
      .getByRole('navigation', { name: 'Audit', exact: true })
      .getByRole('button', { name: 'More', exact: true })
      .click()
    await page.getByRole('menuitem', { name: 'Reach', exact: true }).click()
    await page.waitForURL((url) => url.pathname === '/reach')
    // Reach opens on its table; the graph is its toggle.
    await page.getByRole('button', { name: 'Graph', exact: true }).click()
    await expect(page.getByText(/destinations/).first()).toBeVisible()
    await expect(page.locator(`[data-dest="${HOST}"]`)).toHaveCount(0)
    await expect(
      page.getByRole('img', { name: /Reach graph/ }),
    ).toHaveAccessibleName(SOLID_MCP)
    await expect(page.locator('path.edge.is-wait')).toHaveCount(waiting)
    await page.screenshot({
      path: 'test-results/reach-approved.png',
      fullPage: true,
    })
  })
})
