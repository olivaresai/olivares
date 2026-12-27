// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Pages that hold a person's own words fit a phone: a long request title in Approvals, the
// chain's sentence in Audit, a vault with items in it, and the event names of Settings >
// Notifications in every language. The walk of every route (e2e/console-every-route-phone)
// sees them without such words, so it did not see them grow.
import { expect, test, type Page } from '@playwright/test'
import type { ApprovalDTO } from '../src/features/governance/types'
import { fixtureFor } from './fixtures'

const TITLE =
  'The staging invoice schema needs the ledger reference column; the migration runs after the backup check.'
const approval: ApprovalDTO = {
  id: 'a-long',
  action: 'claude.tool.use',
  subject_kind: 'claude.tool',
  subject_ref: 'scope-run',
  requested_by: 'session:osn_scope',
  session_ref: 'osn_scope',
  status: 'pending',
  required_approvals: 1,
  approve_count: 0,
  reject_count: 0,
  review: { tool: 'Bash', text: TITLE },
  reason: TITLE,
  escalated: false,
}
const verified = {
  ok: true,
  chain: { ok: true, checked: 4182, break_at: 0, reason: '' },
  checkpoints: {
    ok: true,
    status: 'ok',
    count: 41,
    latest_attested_seq: 4180,
    latest_attested_at: '2026-12-21T23:55:00Z',
    first_bad_seq: 0,
    reason: '',
  },
}
const stamp = '2026-11-20T10:00:00Z'
const vault = {
  sealer_available: true,
  secrets: [
    {
      name: 'vault/u-demo/github',
      hint: 'login+totp',
      description: 'Work account',
      created_at: stamp,
      updated_at: stamp,
    },
  ],
}

async function open(page: Page, path: string, width: number, lang = 'en') {
  await page.setViewportSize({ width, height: 844 })
  await page.addInitScript((lang) => {
    localStorage.setItem('olivares.lang', lang)
    localStorage.setItem('olivares.theme', 'light')
    localStorage.setItem(
      'olivares.tenant',
      JSON.stringify({ state: { activeTenant: 't-demo' }, version: 0 }),
    )
  }, lang)
  await page.route('**/v1/**', async (route) => {
    const p = new URL(route.request().url()).pathname
    if (p.endsWith('/stream'))
      return route.fulfill({
        contentType: 'text/event-stream',
        body: ': connected\n\n',
      })
    const answers: Record<string, unknown> = {
      '/v1/m/governance/approvals': { items: [approval], has_more: false },
      '/v1/m/governance/approvals/a-long': approval,
      '/v1/audit/verify': verified,
      '/v1/console/secrets': vault,
    }
    await route.fulfill({
      json: answers[p] ?? fixtureFor(p) ?? { items: [], has_more: false },
    })
  })
  await page.goto(path)
}

async function fits(page: Page) {
  await expect
    .poll(
      () =>
        page.evaluate(
          () => document.documentElement.scrollWidth - window.innerWidth,
        ),
      { message: 'the page must not scroll sideways' },
    )
    .toBeLessThanOrEqual(0)
}

for (const width of [390, 768]) {
  test(`Approvals with a long title fits ${width} px`, async ({ page }) => {
    await open(page, '/permissions?tab=approvals', width)
    const row = page.locator('[data-approval-row]')
    await expect(row).toBeVisible()
    await fits(page)
    const box = await row.boundingBox()
    expect((box?.x ?? 0) + (box?.width ?? 0)).toBeLessThanOrEqual(width)
  })
}

test('Audit with a verified chain fits 390 px', async ({ page }) => {
  await open(page, '/audit', 390)
  const notice = page.locator('[data-slot="chain-notice"]')
  await expect(notice).toContainText('attested through entry 4180')
  await fits(page)
  const box = await notice.locator('[data-slot="status-chip"]').boundingBox()
  expect((box?.x ?? 0) + (box?.width ?? 0)).toBeLessThanOrEqual(390)
})

test('Vault with an item fits 390 px', async ({ page }) => {
  await open(page, '/vault', 390)
  await expect(page.getByText('github', { exact: true })).toBeVisible()
  await fits(page)
})

for (const lang of [
  'en',
  'de',
  'es',
  'fr',
  'it',
  'ja',
  'ko',
  'pt',
  'ru',
  'uk',
  'zh',
]) {
  test(`the event names of Notifications keep their words whole at 390 px, ${lang}`, async ({
    page,
  }) => {
    await open(page, '/settings?section=notifications', 390, lang)
    const table = page
      .locator('table')
      .filter({ has: page.getByRole('switch') })
    await expect(table.getByRole('switch')).toHaveCount(9)
    await page.evaluate(() => document.fonts.ready)
    await fits(page)
    const seen = await table.evaluate((el) => {
      const broken: string[] = []
      // Chinese and Japanese break between any two characters: there is no word to keep.
      const cjk = /[\u3040-\u30ff\u4e00-\u9fff]/
      for (const th of Array.from(el.querySelectorAll('th'))) {
        const walk = document.createTreeWalker(th, NodeFilter.SHOW_TEXT)
        for (let node = walk.nextNode(); node; node = walk.nextNode()) {
          for (const word of (node.textContent ?? '').matchAll(/\S+/g)) {
            if (cjk.test(word[0])) continue
            const range = document.createRange()
            range.setStart(node, word.index)
            range.setEnd(node, word.index + word[0].length)
            const lines = new Set(
              Array.from(range.getClientRects()).map((r) => Math.round(r.top)),
            )
            if (lines.size > 1) broken.push(word[0])
          }
        }
      }
      const frame = (el.parentElement as HTMLElement).getBoundingClientRect()
      return { broken, past: el.getBoundingClientRect().right - frame.right }
    })
    expect(seen.broken).toEqual([])
    expect(seen.past).toBeLessThanOrEqual(0.5)
  })
}
