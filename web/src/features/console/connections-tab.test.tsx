// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The Community shell of Administration > Connections: without the Business slot, or below an
// Olivares AI Business license, the tab names Olivares AI Business in one calm line and makes no
// request; anyone other than a system administrator reads that the setting is for the whole
// installation.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderWithProviders, screen } from '@/test/intel'
import './i18n'

const { serverInfo } = vi.hoisted(() => ({
  serverInfo: {
    info: { isSuccess: true, data: { edition: 'community' } } as {
      isSuccess: boolean
      isError?: boolean
      error?: unknown
      data?: Record<string, unknown>
      refetch?: () => void
    },
  },
}))

vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: {} }))
vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => serverInfo.info,
}))

import { ConnectionsTab } from './connections-tab'

beforeEach(() => {
  serverInfo.info = { isSuccess: true, data: { edition: 'community' } }
})

describe('ConnectionsTab without the Business slot', () => {
  it('names Olivares AI Business in one calm line, with no alert and no form', async () => {
    renderWithProviders(<ConnectionsTab />, {
      auth: { isSuperadmin: true, activeTenant: 't1' },
    })
    expect(
      await screen.findByRole('heading', { name: 'Connections' }),
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        /Registering connections and granting them is part of Olivares AI Business/,
      ),
    ).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'New connection' }),
    ).not.toBeInTheDocument()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
  })

  it('asks anyone other than a system administrator to ask one', async () => {
    renderWithProviders(<ConnectionsTab />, {
      auth: { isSuperadmin: false, activeTenant: 't1' },
    })
    expect(
      await screen.findByText(
        /Ask a system administrator to view or change it/,
      ),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'New connection' }),
    ).not.toBeInTheDocument()
  })
})
