// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A palette action the principal cannot run stays on screen. It is not a secret
// and it is not a button: aria-disabled, with the permission and who can grant it.
import { QueryClient } from '@tanstack/react-query'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'
import { isRegistered, serverInfoWithLicense } from '@/test/edition-tree'
import { queryKeys } from '@/lib/api/query'

const navigateMock = vi.fn()
vi.mock('@tanstack/react-router', () => ({
  useRouterState: () => '',
  useNavigate: () => navigateMock,
}))

const authState = vi.hoisted(() => ({
  activeTenant: 'tnt-1' as string | null,
  can: (_permission: string): boolean => true,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))

import { CommandMenu } from './command-menu'
import { useCommandStore } from '@/stores/command'
import { useTenantStore } from '@/stores/tenant'
import { useWorkspaceSearchStore } from '@/stores/workspace-search'

const READS = [
  'eventing:subscription:read',
  'notify:route:read',
  'orchestration:graph:read',
]
const WRITES = [
  'eventing:subscription:write',
  'notify:route:write',
  'orchestration:schedule:write',
  'membership:write',
]

/** The denied verb: New alert route where this tree holds the alerting folder
 * (Engineer); the Community console withholds that folder, and denies Invite people
 * (People) instead, whose page read (user:read) buys no write. */
const VERB = isRegistered('alerting')
  ? {
      label: 'New alert route',
      name: /New alert route/,
      permission: 'notify:route:write',
    }
  : {
      label: 'Invite people',
      name: /Invite people/,
      permission: 'membership:write',
    }

function holding(permissions: string[]) {
  const held = new Set(permissions)
  authState.can = (permission: string) =>
    held.has(permission) ||
    (!READS.includes(permission) && !WRITES.includes(permission))
}

function client() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData(queryKeys.serverInfo, serverInfoWithLicense('engineer'))
  qc.setQueryData(queryKeys.whoami, {
    kind: 'user',
    user_id: 'u-1',
    actor: 'u-1',
    display_name: 'Ada',
    superadmin: false,
    grants: [],
  })
  return qc
}

afterEach(() => {
  navigateMock.mockReset()
  authState.activeTenant = 'tnt-1'
  authState.can = () => true
  useTenantStore.setState({ activeTenant: 'tnt-1' })
  useCommandStore.setState({ pendingAction: null, opener: null, open: false })
  useWorkspaceSearchStore.setState({ open: false, mode: 'name', opener: null })
})

describe('a denied palette action', () => {
  it('stays visible, aria-disabled, with the reason and who can help', async () => {
    const user = userEvent.setup()
    holding(READS)
    useCommandStore.getState().setOpen(true)
    renderIntel(<CommandMenu />, { queryClient: client() })
    await user.type(screen.getByRole('combobox'), VERB.label)

    const option = screen.getByRole('option', { name: VERB.name })
    expect(option).toHaveAttribute('aria-disabled', 'true')
    expect(option).toHaveTextContent('Needs write access for this.')
    expect(option).not.toHaveTextContent(VERB.permission)
    expect(option).toHaveTextContent(/administrator/i)
    await user.click(option)
    expect(useCommandStore.getState().pendingAction).toBeNull()
    expect(navigateMock).not.toHaveBeenCalled()
  })

  it('disables content search without folder content read while keeping Go to file enabled', async () => {
    const user = userEvent.setup()
    authState.can = (permission: string) =>
      permission !== 'sessions:workspace-content:read'
    useCommandStore.getState().setOpen(true)
    renderIntel(<CommandMenu />, { queryClient: client() })
    const combobox = screen.getByRole('combobox')

    await user.type(combobox, 'Search in files')
    const searchOption = screen.getByRole('option', {
      name: /Search in files/,
    })
    expect(searchOption).toHaveAttribute('aria-disabled', 'true')
    expect(searchOption).toHaveTextContent(/administrator/i)
    await user.click(searchOption)
    expect(useWorkspaceSearchStore.getState().open).toBe(false)

    await user.clear(combobox)
    await user.type(combobox, 'Go to file')
    const goToOption = screen.getByRole('option', { name: /Go to file/ })
    expect(goToOption).not.toHaveAttribute('aria-disabled', 'true')
  })
})
