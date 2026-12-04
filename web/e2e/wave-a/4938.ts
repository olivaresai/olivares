// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect } from '@playwright/test'
import { openStart, openSession, settled, type Screen } from '../review-kit'

export const SCREENS_4938: Screen[] = [
  {
    id: 'A4938-01',
    sizes: 'WXMN',
    tag: '@wave-a-4938',
    engines: ['estate'],
    slug: 'start-composer',
    run: async (c) => {
      const start = await openStart(c)
      await settled(c)
      await c.shot('empty')
      await start
        .getByRole('textbox')
        .first()
        .fill('Fix the flaky checkout test')
      await c.shot('draft')
      await c.page.getByRole('button', { name: /^Tool and account: / }).click()
      await c.page.getByRole('menu').first().waitFor()
      await c.shot('accounts')
    },
  },
  {
    id: 'A4938-02',
    sizes: 'WXMN',
    tag: '@wave-a-4938',
    engines: ['estate'],
    slug: 'start-options',
    run: async (c) => {
      await openStart(c)
      await settled(c)
      await c.page.getByRole('button', { name: /^Folder: / }).click()
      await c.page.getByRole('menuitem', { name: 'More options' }).click()
      await c.page
        .getByRole('dialog', { name: /^New (.+ )?session$/ })
        .waitFor()
      await c.shot()
    },
  },
  {
    id: 'A4938-03',
    sizes: 'WXMN',
    tag: '@wave-a-4938',
    engines: ['estate'],
    slug: 'thread-composer',
    run: async (c) => {
      await openSession(c, 'Refactor cart totals in checkout')
      await settled(c)
      await c.shot('empty')
      await c.page.getByRole('textbox', { name: 'Session turn' }).fill('/')
      await c.shot('commands')
    },
  },
  {
    id: 'A4938-04',
    sizes: 'WXMN',
    tag: '@wave-a-4938',
    engines: ['estate'],
    slug: 'model-catalog-error',
    run: async (c) => {
      // A controlled catalog outage tests the real composer's error state.
      await c.page.route('**/provider-profiles/*/models', (route) =>
        route.fulfill({
          status: 503,
          contentType: 'application/json',
          body: JSON.stringify({
            error: { code: 'unavailable', message: 'Catalog fixture outage' },
          }),
        }),
      )
      await openSession(c, 'Refactor cart totals in checkout')
      await settled(c)
      await c.page.getByTestId('composer-tool-model').click()
      await expect(
        c.page.getByText(
          'The tool did not answer, so there is no list. Type a model, or keep the default.',
        ),
      ).toBeVisible()
      await c.shot()
    },
  },
]
