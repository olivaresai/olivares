// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The Settings list in the one navigation column: the current section is told apart by its
// weight as well as its light fill, and the settings search stays reachable on the rail.
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ComponentProps } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { renderIntel } from '@/test/intel'

vi.mock('@tanstack/react-router', () => ({
  useRouterState: ({
    select,
  }: {
    select: (s: { location: { pathname: string } }) => unknown
  }) => select({ location: { pathname: '/settings' } }),
  Link: ({ children, to, ...props }: ComponentProps<'a'> & { to?: string }) => (
    <a href={to} {...props}>
      {children}
    </a>
  ),
}))
const state = vi.hoisted(() => ({
  superadmin: true,
  section: 'keyboard',
  setupDone: false,
  setupAsked: [] as boolean[],
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ isSuperadmin: state.superadmin }),
}))
vi.mock('@/features/navigation/authorization', () => ({
  useViewAccess: () => ({ navigable: () => true }),
}))
vi.mock('@/lib/hooks/use-url-state', () => ({
  useUrlState: () => [{ section: state.section }, () => {}],
}))
// The checklist's own progress has its tests (features/first-hour/setup-progress.test.ts).
vi.mock('@/features/first-hour/setup-progress', () => ({
  useSetupDone: (enabled: boolean) => {
    state.setupAsked.push(enabled)
    return enabled && state.setupDone
  },
}))

beforeEach(() => {
  state.superadmin = true
  state.section = 'keyboard'
  state.setupDone = false
  state.setupAsked = []
})

/** The groups as drawn: each heading with the rows under it. */
function drawnGroups() {
  return screen.getAllByRole('heading', { level: 2 }).map((heading) => [
    heading.textContent,
    // In the order drawn: buttons for sections, a link for the Vault page.
    [...heading.parentElement!.querySelectorAll('button, a')].map(
      (row) => row.textContent,
    ),
  ])
}

import { NAV_ROW } from './nav-row'
import { SettingsSectionNavigation } from './settings-section-navigation'

describe('the Settings list', () => {
  it('marks the current section as the navigation marks a place', () => {
    renderIntel(<SettingsSectionNavigation />)
    const current = screen.getByRole('button', { current: 'page' })
    expect(current).toHaveTextContent('Keyboard')
    expect(current).toHaveClass(...NAV_ROW.split(' '))
  })

  it('keeps the settings search one press away when the column is folded', async () => {
    const user = userEvent.setup()
    const onSearch = vi.fn()
    renderIntel(<SettingsSectionNavigation folded onSearch={onSearch} />)
    expect(screen.queryByRole('searchbox')).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Search settings' }))
    expect(onSearch).toHaveBeenCalledOnce()
  })

  it('groups the sections as the concept does: yours, this installation, system administration', () => {
    renderIntel(<SettingsSectionNavigation />)
    expect(drawnGroups()).toEqual([
      [
        'You',
        [
          'General',
          'My accounts',
          'New sessions',
          'Notifications',
          'Keyboard',
          'Dictation',
          'Vault',
          'Permissions',
          'Archive',
        ],
      ],
      [
        'This installation',
        ['Edition', 'Setup', 'Modules', 'Sign-in', 'About'],
      ],
      [
        'System administration',
        // Report signing is Reporting's (Business), withheld from the Community
        // export with its folder; the console's appearance is the licensed overlay's.
        [
          'Server address',
          'Session memory',
          'Tracing',
          ...(HOLDS_EDITION_FOLDERS ? ['Report signing'] : []),
          ...(EDITION_SLOTS.consoleAppearance ? ['Console appearance'] : []),
        ],
      ],
    ])
  })

  it('draws no heading for a group with nothing offered to the person', () => {
    state.superadmin = false
    renderIntel(<SettingsSectionNavigation />)
    expect(
      screen.queryByRole('heading', { name: 'System administration' }),
    ).toBeNull()
    expect(screen.queryByRole('button', { name: 'Tracing' })).toBeNull()
  })

  it('takes Setup out of the list once setup is done', () => {
    state.setupDone = true
    renderIntel(<SettingsSectionNavigation />)
    expect(screen.queryByRole('button', { name: 'Setup' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Edition' })).toBeVisible()
  })

  it('keeps Setup listed while setup is not done', () => {
    renderIntel(<SettingsSectionNavigation />)
    expect(screen.getByRole('button', { name: 'Setup' })).toBeVisible()
  })

  it('keeps Setup listed, and asks nothing, while it is the open section', () => {
    state.setupDone = true
    state.section = 'setup'
    renderIntel(<SettingsSectionNavigation />)
    expect(screen.getByRole('button', { name: 'Setup' })).toHaveAttribute(
      'aria-current',
      'page',
    )
    expect(state.setupAsked.every((asked) => asked === false)).toBe(true)
  })
})
