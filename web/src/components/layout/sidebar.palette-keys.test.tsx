// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE PALETTE'S TRIGGER FOLLOWS THE KEY ( V4). The sidebar's «Search or go to…»
// shows the keys that open the palette now: a person who moved them in Settings ›
// Keyboard reads their own, not the table's Ctrl K.
import { act, screen, within } from '@testing-library/react'
import type { ComponentProps } from 'react'
import { beforeEach, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'
import { setKeyOverride } from '@/lib/keybindings/effective'
import { useClientSettings } from '@/features/settings/preferences'

vi.mock('@tanstack/react-router', () => ({
  useRouterState: ({
    select,
  }: {
    select: (s: {
      location: { pathname: string; search: Record<string, unknown> }
    }) => unknown
  }) => select({ location: { pathname: '/now', search: {} } }),
  Link: ({ children, to, ...props }: ComponentProps<'a'> & { to?: string }) => (
    <a href={to} {...props}>
      {children}
    </a>
  ),
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: () => true,
    grants: [],
    isSuperadmin: false,
    activeTenant: null,
    principal: null,
  }),
}))
vi.mock('./user-menu', () => ({ UserMenu: () => null }))
vi.mock('./scope-switcher', () => ({ ScopeSwitcher: () => null }))
vi.mock('./new-session', () => ({ useNewSession: () => () => {} }))
vi.mock('./use-session-rail', () => ({
  useSessionRail: () => ({
    sessionCounts: { needsYou: 0, live: 0, running: 0, open: 0 },
    groups: [],
  }),
}))
vi.mock('@/features/governance/use-pending-approvals', async (actual) => ({
  ...(await actual<object>()),
  usePendingApprovals: () => ({ query: { data: undefined } }),
}))

import { Sidebar } from './sidebar'

beforeEach(() => useClientSettings.setState({ keyOverrides: {} }))

it('shows the keys that open the palette as the person has them', () => {
  renderIntel(<Sidebar />)
  const search = within(
    screen.getByRole('navigation', { name: 'Main navigation' }),
  ).getByRole('button', { name: 'Search or go to…, Search and commands' })
  const hint = () => search.querySelector('kbd')?.getAttribute('data-keys')
  expect(hint()).toBe('Ctrl+K')
  act(() => void setKeyOverride('palette.open|', 'Alt+p'))
  expect(hint()).toBe('Alt+P')
})

it('names the keys that fold the navigation beside the fold button, as the person has them', () => {
  renderIntel(<Sidebar />)
  const fold = () =>
    within(
      screen.getByRole('navigation', { name: 'Main navigation' }),
    ).getByRole('button', { name: /^Collapse navigation|^Expand navigation/ })
  expect(fold().getAttribute('title')).toMatch(/\(Ctrl\+B\)$/)
  act(() => void setKeyOverride('shell.sidebar|', 'Alt+n'))
  expect(fold().getAttribute('title')).toMatch(/\(Alt\+N\)$/)
})
