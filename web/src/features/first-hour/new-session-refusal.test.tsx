// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A member placed in a department opens New session. The dialog draws its form from the
// engine's readiness, asks only what the person's permissions name, and a read the engine
// refuses is asked once: the dialog's form waited on the profile list, then read it again,
// and a refused list was sent again each time the form mounted (about 16 times a second, and
// the dialog never left «Loading…»). The console's own query client is used, as the app uses it.
import { QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/features/agentops/launch-identity', () => ({
  LaunchPreflight: () => <p>Launch policy fixture</p>,
}))

const auth = vi.hoisted(() => ({ perms: new Set<string>() }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (p: string) => auth.perms.has(p),
    isSuperadmin: false,
    activeTenant: 'tnt-a',
    confinedWorkspace: 'ws-finance',
    principal: { user_id: 'u-olivia', aal: 1 },
  }),
}))
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  useRouterState: () => '',
  useRouter: () => undefined,
}))

import { ApiError } from '@/lib/api/errors'
import { createQueryClient } from '@/lib/api/query'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { useTenantStore } from '@/stores/tenant'
import { NewSessionDialog } from './first-hour'
import { readinessOf } from './readiness.fixture'

/** A member's permissions, the department's tools included. */
const MEMBER = [
  'sessions:workspace:read',
  'sessions:run:read',
  'sessions:run:write',
  'sessions:output:read',
  'sessions:live:read',
  'sessions:profile:read',
]

const empty = { items: [], has_more: false }

beforeEach(() => {
  vi.restoreAllMocks()
  useTenantStore.setState({ activeTenant: 'tnt-a' })
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
    readinessOf({
      claude: {
        provider: {
          provider_ref: 'prv_finance',
          kind: 'anthropic',
          display_name: 'Finance Models',
        },
      },
    }),
  )
  vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue(empty)
  vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue(empty)
  vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue(empty)
})

/** Long enough for a loop to show itself. */
const settle = () => new Promise((resolve) => setTimeout(resolve, 500))

function open() {
  render(
    <QueryClientProvider client={createQueryClient()}>
      <NewSessionDialog open onOpenChange={vi.fn()} />
    </QueryClientProvider>,
  )
}

describe('New session for a member placed in a department', () => {
  it('draws the form from readiness and asks for no account of her own', async () => {
    auth.perms = new Set(MEMBER)
    const own = vi.spyOn(agentOpsApi, 'listOwnAccounts')
    const organization = vi.spyOn(agentOpsApi, 'listAccounts')
    open()
    await screen.findByRole('button', { name: 'Start session' })
    await act(settle)
    expect(own).not.toHaveBeenCalled()
    expect(organization).not.toHaveBeenCalled()
  })

  it('asks a refused read once, and still draws the form', async () => {
    // An engine that still names the own account in her set, and refuses its list.
    auth.perms = new Set([...MEMBER, 'sessions:own-account:write'])
    const own = vi
      .spyOn(agentOpsApi, 'listOwnAccounts')
      .mockRejectedValue(
        new ApiError(
          403,
          'workspace_confined_account_writer',
          'workspace confined account writer',
        ),
      )
    open()
    await screen.findByRole('button', { name: 'Start session' })
    await act(settle)
    expect(own).toHaveBeenCalledTimes(1)
    expect(screen.getByRole('button', { name: 'Start session' })).toBeVisible()
  })
})
