// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fakeRouter } from '@/test/fake-router'
import { renderWithProviders } from '@/test/intel'

const stored = vi.hoisted(() => ({ tabs: [] as string[] }))
vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)
vi.mock('@/features/extensions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/extensions')>()
  const tab = (id: string) => ({
    id,
    permission: `${id}:admin`,
    minEdition: 'business' as const,
    label: () => id,
    Component: () => <p>{id} panel</p>,
  })
  return {
    ...actual,
    PANEL_EXTENSIONS: {
      ...actual.PANEL_EXTENSIONS,
      governanceTabs: [tab('terms'), tab('roles')],
      useStoredPanels: () => stored.tabs,
    },
  }
})
vi.mock('@/lib/hooks/use-server-info', async (original) => ({
  ...(await original<typeof import('@/lib/hooks/use-server-info')>()),
  useServerInfo: () => ({
    isSuccess: true,
    data: { edition: 'business', licensed_edition: 'engineer' },
  }),
}))

import GovernanceView from './governance-view'

beforeEach(() => {
  fakeRouter.reset('/permissions?tab=terms')
  vi.stubGlobal('fetch', async () =>
    Response.json({ items: [], has_more: false }),
  )
})
afterEach(() => {
  fakeRouter.reset()
  stored.tabs = []
  vi.unstubAllGlobals()
})

const show = (held: string) =>
  renderWithProviders(<GovernanceView />, {
    auth: {
      activeTenant: 'tenant-one',
      isSuperadmin: false,
      can: (permission) => permission === held,
    },
  })

describe('a governance tab below its edition', () => {
  it('is not offered when nothing stored there holds', () => {
    show('terms:admin')
    expect(screen.queryByRole('tab')).toBeNull()
  })

  it('is offered alone while what is stored there holds', () => {
    stored.tabs = ['terms']
    show('terms:admin')
    expect(screen.getByRole('tab', { name: 'terms' })).toHaveAttribute(
      'data-state',
      'active',
    )
    expect(screen.getByText('terms panel')).toBeVisible()
    expect(screen.queryByRole('tab', { name: 'roles' })).toBeNull()
  })

  it('still needs its permission', () => {
    stored.tabs = ['terms']
    show('roles:admin')
    expect(screen.queryByRole('tab')).toBeNull()
  })
})
