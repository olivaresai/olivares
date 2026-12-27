// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Communications and the protocol bindings work in one workspace. With a single one they said
// «Choose one in the workspace switcher», a control that is not on the screen below two.
import { screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'

const auth = vi.hoisted(() => ({
  confinedWorkspace: null as string | null,
  mayList: true,
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 'demo',
    can: () => auth.mayList,
    confinedWorkspace: auth.confinedWorkspace,
  }),
}))

const api = vi.hoisted(() => ({ listWorkspaces: vi.fn() }))
vi.mock('@/features/console/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/console/api')>()
  return { ...actual, consoleApi: { ...actual.consoleApi, ...api } }
})

import { useWorkspaceStore } from '@/stores/workspace'
import { WorkspaceRequiredState } from './workspace-required'
import './i18n'

const state = () =>
  screen
    .getByText('Select a workspace')
    .closest('[data-slot="empty-state"]') as HTMLElement

beforeEach(() => {
  vi.clearAllMocks()
  useWorkspaceStore.getState().clear()
  auth.confinedWorkspace = null
  auth.mayList = true
})

describe('WorkspaceRequiredState', () => {
  it('takes the only workspace without asking', async () => {
    api.listWorkspaces.mockResolvedValue({
      items: [
        { id: 'ws-1', name: 'Demo Estate', slug: 'demo', status: 'active' },
        { id: 'ws-0', name: 'Old', slug: 'old', status: 'archived' },
      ],
      has_more: false,
    })
    renderIntel(
      <WorkspaceRequiredState
        title="Select a workspace"
        description="Which?"
      />,
    )
    await waitFor(() =>
      expect(useWorkspaceStore.getState().activeWorkspace).toBe('ws-1'),
    )
    expect(useWorkspaceStore.getState().activeWorkspaceName).toBe('Demo Estate')
    expect(screen.queryByText('Select a workspace')).toBeNull()
  })

  it('takes the workspace a member belongs to, and asks for no list', async () => {
    auth.confinedWorkspace = 'ws-9'
    auth.mayList = false
    renderIntel(
      <WorkspaceRequiredState
        title="Select a workspace"
        description="Which?"
      />,
    )
    await waitFor(() =>
      expect(useWorkspaceStore.getState().activeWorkspace).toBe('ws-9'),
    )
    expect(api.listWorkspaces).not.toHaveBeenCalled()
  })

  it('offers a picker when the tenant holds several', async () => {
    api.listWorkspaces.mockResolvedValue({
      items: [
        { id: 'ws-1', name: 'Demo Estate', slug: 'demo', status: 'active' },
        { id: 'ws-2', name: 'Platform', slug: 'platform', status: 'active' },
      ],
      has_more: false,
    })
    renderIntel(
      <WorkspaceRequiredState
        title="Select a workspace"
        description="Communications require an explicit workspace."
      />,
    )
    expect(
      await screen.findByRole('combobox', { name: 'Choose a workspace' }),
    ).toBeInTheDocument()
    expect(useWorkspaceStore.getState().activeWorkspace).toBeNull()
  })

  it('draws no control at all when there is nothing to choose', async () => {
    // A dead button is worse than none: the sentence still stands on its own.
    api.listWorkspaces.mockResolvedValue({ items: [], has_more: false })
    renderIntel(
      <WorkspaceRequiredState
        title="Select a workspace"
        description="Communications require an explicit workspace."
      />,
    )
    await screen.findByText('Select a workspace')
    expect(within(state()).queryByRole('button')).toBeNull()
    expect(within(state()).queryByRole('combobox')).toBeNull()
  })
})
