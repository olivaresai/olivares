// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Journey 6 member start composer: non-technical members (without sessions:git:write)
// see no Git worktree pill or radio choice, never have document attachment blocked by a
// stored defaultWorktree preference, and never send worktree: true on launch.
// Developers and administrators (with sessions:git:write) keep the worktree controls.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const auth = vi.hoisted(() => ({ gitWrite: true, profileWrite: true }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (permission: string) =>
      permission === 'sessions:git:write'
        ? auth.gitWrite
        : permission === 'sessions:profile:write'
          ? auth.profileWrite
          : true,
    isSuperadmin: auth.gitWrite,
    activeTenant: 'tnt-a',
  }),
}))
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  useRouterState: () => '',
  useRouter: () => undefined,
}))
const launch = vi.hoisted(() => ({ launchSession: vi.fn() }))
vi.mock('@/features/agentops/session-launch', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  launchSession: launch.launchSession,
}))
vi.mock('./api', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  signInApi: {
    status: (driver: string) =>
      Promise.resolve({ driver, installed: true, signed_in: true }),
  },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import { readinessOf } from '@/features/first-hour/readiness.fixture'
import { providersApi } from '@/features/providers/api'
import {
  CLIENT_SETTING_DEFAULTS,
  useClientSettings,
} from '@/features/settings/preferences'
import { useTenantStore } from '@/stores/tenant'
import { StartSessionForm } from './first-hour'

function renderStart(composer: boolean) {
  vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
    items: [
      {
        run_ref: 'run_1',
        state: 'stopped',
        workspace_ref: 'ws_1',
        workspace_path: '/srv/work/accounting',
      },
    ],
    has_more: false,
  } as Awaited<ReturnType<typeof agentOpsApi.listRuns>>)
  vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue({
    items: [
      {
        workspace_ref: 'ws_1',
        name: 'Accounting',
        root_path: '/srv/work/accounting',
        mount_mode: 'rw',
        state: 'active',
      },
    ],
    has_more: false,
  } as Awaited<ReturnType<typeof agentOpsApi.listWorkspaces>>)
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <StartSessionForm composer={composer} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.restoreAllMocks()
  auth.gitWrite = true
  auth.profileWrite = true
  launch.launchSession.mockReset()
  launch.launchSession.mockResolvedValue({ run_ref: 'run_new' })
  useTenantStore.setState({ activeTenant: 'tnt-a' })
  useClientSettings.setState(CLIENT_SETTING_DEFAULTS)
  vi.spyOn(providersApi, 'list').mockResolvedValue({
    items: [],
    has_more: false,
  } as Awaited<ReturnType<typeof providersApi.list>>)
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
    readinessOf({ claude: 'own_login' }),
  )
})

describe('StartSessionForm worktree visibility and document attachment', () => {
  it('hides WorktreePill on the composer for members and keeps document attachment enabled even if defaultWorktree is true', async () => {
    auth.gitWrite = false
    useClientSettings.setState({
      ...CLIENT_SETTING_DEFAULTS,
      defaultWorktree: true,
    })
    const user = userEvent.setup()
    renderStart(true)

    const start = await screen.findByRole('button', {
      name: /^Start( session)?$/,
    })
    expect(screen.queryByRole('button', { name: /Working copy:/ })).toBeNull()
    expect(screen.queryByRole('radio', { name: 'New worktree' })).toBeNull()

    // Document attachment remains available because hidden worktree state is ignored for members.
    const attach = screen.getByRole('button', { name: 'Attach document' })
    expect(attach).toBeEnabled()

    await user.click(start)
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).not.toHaveProperty(
      'worktree',
    )
  })

  it('hides WorktreeChoice on the classic form for members', async () => {
    auth.gitWrite = false
    useClientSettings.setState({
      ...CLIENT_SETTING_DEFAULTS,
      defaultWorktree: true,
    })
    renderStart(false)

    await screen.findByRole('button', { name: 'Start' })
    expect(screen.queryByRole('radio', { name: 'New worktree' })).toBeNull()
    expect(screen.queryByRole('radio', { name: 'Current checkout' })).toBeNull()
    expect(
      screen.getByRole('button', { name: 'Attach document' }),
    ).toBeEnabled()
  })

  it('keeps WorktreePill visible for developers and administrators with sessions:git:write', async () => {
    auth.gitWrite = true
    renderStart(true)

    expect(
      await screen.findByRole('button', {
        name: /Working copy: Current checkout/,
      }),
    ).toBeVisible()
  })
})

// A person who may not set an account up (a member, anyone placed in a department) cannot ask
// the engine to set one up for the tool: the form's Start asks the launch to reuse the profile
// the engine already has for them, the one an administrator prepared and assigned.
describe('StartSessionForm for a person who may not set an account up', () => {
  it('asks the launch to reuse the profile the engine already has for them', async () => {
    auth.profileWrite = false
    const user = userEvent.setup()
    renderStart(true)
    await user.click(
      await screen.findByRole('button', { name: /^Start( session)?$/ }),
    )
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      reusesProfile: true,
    })
  })

  it('lets a person who may set an account up ask the engine for one, as before', async () => {
    const user = userEvent.setup()
    renderStart(true)
    await user.click(
      await screen.findByRole('button', { name: /^Start( session)?$/ }),
    )
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).not.toHaveProperty(
      'reusesProfile',
    )
  })
})
