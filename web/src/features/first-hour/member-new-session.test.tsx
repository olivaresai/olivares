// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A department member opening New session sees the tool the engine assigned to their
// department (not an unassigned default like Claude Code), sees the engine's honest status
// sentence when that tool is not installed yet, and starts directly on the assigned tool
// reusing the prepared profile once it is ready.
import { clientAtEdition } from '@/test/edition-tree'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const memberDenied = new Set([
  'sessions:account:read',
  'sessions:profile:write',
  'sessions:profile:admin',
  'sessions:provider:read',
  'sessions:run:admin',
  'sessions:workspace:admin',
  'sessions:git:write',
])

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (p: string) => !memberDenied.has(p),
    isSuperadmin: false,
    activeTenant: 'tnt-a',
    principal: { user_id: 'u-member', aal: 1 },
  }),
}))

const navigate = vi.hoisted(() => vi.fn())
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => navigate,
  useRouterState: () => '',
  useRouter: () => undefined,
}))

const launch = vi.hoisted(() => ({ launchSession: vi.fn() }))
vi.mock('@/features/agentops/session-launch', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  launchSession: launch.launchSession,
}))

const consoleApi = vi.hoisted(() => ({
  listSecrets: vi.fn(),
  listWorkspaces: vi.fn(),
}))
vi.mock('@/features/console/api', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  consoleApi,
}))
vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: {} }))

import { agentOpsApi } from '@/lib/api/sessions/api'
import { useTenantStore } from '@/stores/tenant'
import { StartSessionForm } from './first-hour'

function wrap(ui: ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={clientAtEdition('business', client)}>
      {ui}
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.restoreAllMocks()
  useTenantStore.setState({ activeTenant: 'tnt-a' })
  launch.launchSession.mockReset()
  launch.launchSession.mockResolvedValue({ run_ref: 'run_member_1' })
  vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue({
    items: [
      {
        workspace_ref: 'ws_fin',
        name: 'Finance files',
        mount_mode: 'rw',
        max_read_bytes: 1048576,
        dlp_mode: 'off',
        root_path: '/srv/work/finance',
        state: 'active',
      },
    ],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
    items: [],
    has_more: false,
  })
  consoleApi.listSecrets.mockResolvedValue({
    sealer_available: false,
    secrets: [],
  })
  consoleApi.listWorkspaces.mockResolvedValue({
    items: [{ id: 'ws-fin', name: 'Finance', slug: 'finance' }],
    has_more: false,
  })
})

describe('Member New session with department-assigned tool', () => {
  it('defaults to the assigned tool and shows its readiness message when not installed yet', async () => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue({
      tools: [
        {
          driver: 'opencode',
          ready: false,
          code: 'tool_not_installed',
          message: 'Install OpenCode first, under AI tools.',
        },
      ],
    })

    wrap(<StartSessionForm composer />)

    const note = await screen.findByText(
      /Install OpenCode first, under AI tools\./,
    )
    expect(note).toBeInTheDocument()
    expect(note).toHaveTextContent(/Ask an administrator to get it ready\./)
    expect(screen.queryByText(/Claude Code cannot start yet/)).toBeNull()
    expect(
      screen.getByRole('button', { name: /start session/i }),
    ).toBeDisabled()
  })

  it('offers the ready assigned tool and launches reusing the prepared profile', async () => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue({
      tools: [
        {
          driver: 'opencode',
          ready: true,
          reason: 'api_key',
          provider: {
            provider_ref: 'prv_fin',
            kind: 'openai_compatible',
            display_name: 'Finance Models',
            default_model: 'lab-chat',
            models: ['lab-chat'],
          },
          model_required: true,
        },
      ],
    })

    const user = userEvent.setup()
    wrap(<StartSessionForm composer />)

    const start = await screen.findByRole('button', { name: /start session/i })
    await waitFor(() => expect(start).toBeEnabled())
    await user.click(start)

    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      driver: 'opencode',
      reusesProfile: true,
    })
  })
})
