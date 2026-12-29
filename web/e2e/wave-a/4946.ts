// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect } from '@playwright/test'
import type { Screen } from '../review-kit'

// Synthetic failure/empty responses exercise the rendered recovery states; the other
// captures use the seeded Community engine without replacing product responses.
export const SCREENS_4946: Screen[] = [
  {
    id: 'A4946-01',
    sizes: 'WXMN',
    tag: '@wave-a-4946',
    engines: ['estate'],
    slug: 'bell',
    run: async (c) => {
      await c.go('estate', '/sessions')
      const bell = () =>
        c.page.getByRole('button', { name: /^Recent activity/ })
      await bell().focus()
      await c.page.keyboard.press('Enter')
      const panel = () =>
        c.page.getByRole('dialog', { name: /^Recent activity/ })
      await expect(panel()).toBeVisible()
      await expect(panel()).toBeFocused()
      await c.shot('activity')
      await c.page.keyboard.press('Escape')
      await expect(bell()).toBeFocused()

      await c.page.route('**/v1/audit/recent*', (route) =>
        route.fulfill({ json: { items: [], head_seq: 0 } }),
      )
      await c.page.reload()
      await bell().click()
      await expect(panel().getByText('No recent activity.')).toBeVisible()
      await c.shot('empty')

      await c.page.unroute('**/v1/audit/recent*')
      await c.page.route('**/v1/audit/recent*', (route) =>
        route.fulfill({
          status: 503,
          json: { error: { code: 'unavailable', message: 'Unavailable' } },
        }),
      )
      await c.page.reload()
      await bell().click()
      await expect(panel().getByRole('alert')).toBeVisible({ timeout: 30_000 })
      await c.shot('error')
      await c.page.unroute('**/v1/audit/recent*')
      await panel().getByRole('button', { name: 'Retry' }).click()
      await expect(panel().getByRole('alert')).toHaveCount(0)
    },
  },
  {
    id: 'A4946-02',
    sizes: 'WXMN',
    tag: '@wave-a-4946',
    engines: ['estate'],
    slug: 'settings',
    run: async (c) => {
      await c.go('estate', '/settings?section=notifications')
      await expect(
        c.page.getByRole('heading', { name: 'Notifications', exact: true }),
      ).toBeVisible()
      const consoleChoice = c.page.getByRole('switch', {
        name: 'Finished — Console',
      })
      const browserChoice = c.page.getByRole('switch', {
        name: 'Finished — Browser',
      })
      await expect(consoleChoice).toBeChecked()
      await consoleChoice.focus()
      await c.page.keyboard.press(' ')
      await expect(consoleChoice).not.toBeChecked()
      await expect(browserChoice).toBeChecked()
      await c.shot('independent-channels')
      await c.page
        .getByRole('button', { name: 'Changed · reset: Finished' })
        .click()
      await expect(consoleChoice).toBeChecked()
      await c.shot()
      expect(
        await c.page.evaluate(
          () => document.documentElement.scrollWidth <= window.innerWidth,
        ),
      ).toBe(true)
    },
  },
  ...(['sessions', 'now'] as const).map((path, index): Screen => ({
    id: `A4946-0${index + 3}`,
    sizes: 'WXMN',
    tag: '@wave-a-4946',
    engines: ['estate'],
    slug: path,
    run: async (c) => {
      await c.go('estate', `/${path}`)
      await c.shot()
    },
  })),
]
