// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The shell area of wave A: the screens its rows are judged on, against the seeded estate. Each is taken as the
// console draws it on the binary under review; a wait names the state the picture must show, never a
// state a later pull request brings.
import { expect } from '@playwright/test'
import { isPhone, openPage, settled, type Screen } from '../review-kit'

export const SCREENS_4936: Screen[] = [
  {
    id: 'A4936-01',
    sizes: 'WXMN',
    tag: '@wave-a-4936',
    engines: ['estate'],
    slug: 'overview',
    run: async (c) => {
      // The page's one h1, whatever it names: the place or, before S1, the greeting.
      await openPage(c, '/now', /./)
      await settled(c)
      await c.shot()
    },
  },
  {
    id: 'A4936-02',
    sizes: 'WXMN',
    tag: '@wave-a-4936',
    engines: ['estate'],
    slug: 'sessions-foot',
    run: async (c) => {
      await c.go('estate', '/sessions')
      // The strip is drawn once per layout; the visible one is the screen's.
      await c.page
        .getByTestId('sessions-strip')
        .filter({ visible: true })
        .first()
        .waitFor({ timeout: 30_000 })
      await settled(c)
      await c.shot('list')
      await c.page
        .locator('[data-slot="destination-sections"]')
        .filter({ visible: true })
        .first()
        .getByRole('button', { name: 'More' })
        .click()
      await c.page.getByRole('menu').first().waitFor({ timeout: 30_000 })
      // The bar settled before the menu opened; an open menu hides the rest of the page from roles.
      await c.shot('more')
    },
  },
  {
    id: 'A4936-03',
    sizes: 'WXMN',
    tag: '@wave-a-4936',
    engines: ['estate'],
    slug: 'status-bar',
    run: async (c) => {
      // The estate's sessions work: Stop all is in the bar only while one does.
      await c.go('estate', '/sessions')
      await c.page
        .getByRole('button', { name: 'Stop all' })
        .waitFor({ timeout: 30_000 })
      await settled(c)
      await c.shot(undefined, c.page.locator('[data-slot="status-bar"]'))
    },
  },
  {
    id: 'A4936-04',
    sizes: 'WXMN',
    tag: '@wave-a-4936',
    engines: ['estate'],
    slug: 'rail',
    run: async (c) => {
      await openPage(c, '/now', /./)
      // A phone has no rail: its sidebar is the drawer, and the picture is the page Ctrl+B leaves.
      await settled(c)
      if (isPhone(c.size)) return c.shot()
      // The fold is the person's stored preference, kept by the engine between visits: start from the
      // open column and give it back open, so no later screen inherits the rail.
      const nav = c.page.locator('[data-slot="sidebar"]')
      const fold = async (folded: boolean) => {
        await c.page.keyboard.press('ControlOrMeta+b')
        if (folded) await expect(nav).toHaveAttribute('data-folded', 'true')
        else await expect(nav).not.toHaveAttribute('data-folded', 'true')
      }
      if ((await nav.getAttribute('data-folded')) === 'true') await fold(false)
      await fold(true)
      await settled(c)
      await c.shot()
      await fold(false)
    },
  },
  {
    id: 'A4936-05',
    sizes: 'WXMN',
    tag: '@wave-a-4936',
    engines: ['estate'],
    slug: 'settings',
    run: async (c) => {
      await openPage(c, '/settings', /./)
      await settled(c)
      await c.shot()
    },
  },
]
