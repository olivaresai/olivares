// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A start that gives the session a secret can ask the person for the administrative step-up
// (403 step_up_required), as storing the secret does. New session offers the ceremony, keeps
// what the person chose, and makes the same start once it is done.
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { clientAtEdition } from '@/test/edition-tree'
import { renderWithProviders, testUserPrincipal } from '@/test/intel'

const navigate = vi.hoisted(() => vi.fn())
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => navigate,
  useRouterState: () => '',
}))
const launchSession = vi.hoisted(() => vi.fn())
vi.mock('@/features/agentops/session-launch', async (orig) => ({
  ...(await orig<typeof import('@/features/agentops/session-launch')>()),
  launchSession,
}))
const consoleApi = vi.hoisted(() => ({
  listSecrets: vi.fn(),
  listWorkspaces: vi.fn(),
}))
vi.mock('@/features/console/api', async (orig) => ({
  ...(await orig<typeof import('@/features/console/api')>()),
  consoleApi,
}))
vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: {} }))

import { ApiError } from '@/lib/api/errors'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { useStepUpStore } from '@/stores/step-up'
import { useTenantStore } from '@/stores/tenant'
import { StartSessionForm } from './first-hour'
import { readinessOf } from './readiness.fixture'

const empty = { items: [], has_more: false }

beforeEach(() => {
  vi.restoreAllMocks()
  navigate.mockReset()
  useStepUpStore.getState().clear()
  useTenantStore.setState({ activeTenant: 'tnt-a' })
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
    readinessOf({ claude: 'own_login' }),
  )
  vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue({
    items: [
      {
        workspace_ref: 'ws_fixture',
        mount_mode: 'rw',
        max_read_bytes: 1048576,
        dlp_mode: 'off',
        root_path: '/srv/work/project',
        state: 'active',
      },
    ],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(empty)
  vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue(empty)
  consoleApi.listSecrets.mockReset()
  consoleApi.listSecrets.mockResolvedValue({
    sealer_available: true,
    secrets: [{ name: 'env/github', hint: 'ab12' }],
  })
  consoleApi.listWorkspaces.mockReset()
  consoleApi.listWorkspaces.mockResolvedValue({
    items: [{ id: 'ws-default', is_default: true }],
    has_more: false,
  })
  launchSession.mockReset()
  launchSession.mockRejectedValueOnce(
    new ApiError(403, 'step_up_required', 'Complete the step-up first.'),
  )
})

afterEach(() => useStepUpStore.getState().clear())

/** New session, started with env/github given to it: the engine asks for the step-up. */
async function startWithASecret() {
  const user = userEvent.setup()
  renderWithProviders(<StartSessionForm />, {
    auth: {
      activeTenant: 'tnt-a',
      can: () => true,
      principal: testUserPrincipal('u1', 1),
    },
    queryClient: clientAtEdition('business'),
  })
  await screen.findByRole('button', { name: 'Start' })
  await user.click(screen.getByRole('button', { name: /more options/i }))
  await user.click(await screen.findByRole('checkbox', { name: /env\/github/ }))
  await user.click(screen.getByRole('button', { name: 'Start' }))
  await waitFor(() =>
    expect(useStepUpStore.getState().request?.action).toBe('sessions'),
  )
}

describe('New session with a secret, asked for the step-up', () => {
  it('offers the ceremony, and makes the same start once it is done', async () => {
    launchSession.mockResolvedValueOnce({ run_ref: 'run_1' })
    await startWithASecret()
    expect(launchSession).toHaveBeenCalledOnce()
    expect(navigate).not.toHaveBeenCalled()
    // The ceremony asks; the form does not say the start failed.
    expect(screen.queryByText(/Complete the step-up first/)).toBeNull()

    await act(async () => {
      useStepUpStore.getState().request?.retry?.()
    })
    await waitFor(() =>
      expect(navigate).toHaveBeenCalledWith({
        to: '/sessions',
        search: { session: 'run:run_1', pane: 'narrative' },
      }),
    )
    expect(launchSession).toHaveBeenCalledTimes(2)
    const [first, second] = launchSession.mock.calls
    expect(first![0].quick.secretEnv).toEqual([
      { env: 'GITHUB', secret: 'env/github' },
    ])
    expect(second![0]).toEqual(first![0])
    expect(second![1].tenant).toBe('tnt-a')
  })

  it('starts nothing when the person leaves the ceremony, and keeps their choice', async () => {
    await startWithASecret()
    act(() => useStepUpStore.getState().clear())
    expect(launchSession).toHaveBeenCalledOnce()
    expect(navigate).not.toHaveBeenCalled()
    expect(screen.getByRole('checkbox', { name: /env\/github/ })).toBeChecked()
    expect(screen.getByRole('button', { name: 'Start' })).toBeEnabled()
  })

  it('makes no start in another organization', async () => {
    await startWithASecret()
    act(() => useTenantStore.setState({ activeTenant: 'tnt-b' }))
    expect(useStepUpStore.getState().request).toBeNull()
    expect(launchSession).toHaveBeenCalledOnce()
  })
})
