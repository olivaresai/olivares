// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A start as an agent obtains a token for the agent, and the engine can ask the person for
// the administrative step-up before it gives one (403 step_up_required). The dialog offers
// the ceremony and makes the same start once it is done.
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { renderWithProviders, testUserPrincipal } from '@/test/intel'

const launchRunAsAgent = vi.hoisted(() => vi.fn())
vi.mock('./launch-agent-api', () => ({ launchRunAsAgent }))
vi.mock('@/features/extensions', async (orig) => ({
  ...(await orig<typeof import('@/features/extensions')>()),
  LAUNCH_IDENTITY_EXTENSION: {
    useIdentities: () => ({
      agents: [{ identity_ref: 'agent-1' }],
      allowed: true,
      query: {},
    }),
    Component: ({ onChange }: LaunchIdentityProps) => (
      <button type="button" onClick={() => onChange('agent-1')}>
        Choose the agent
      </button>
    ),
  },
  PANEL_EXTENSIONS: {},
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: {
    createRun: vi.fn(),
    listWorkspaces: vi.fn(),
    listProfiles: vi.fn(),
    profileLaunchReadiness: vi.fn(),
    profileModels: vi.fn(),
  },
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))
const navigate = vi.hoisted(() => vi.fn())
vi.mock('@tanstack/react-router', async (orig) => ({
  ...(await orig<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigate,
  Link: (await import('@/test/fake-router')).fakeRouterModule().Link,
}))

import { ApiError } from '@/lib/api/errors'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { useSessionStore } from '@/stores/session'
import { useStepUpStore } from '@/stores/step-up'
import { useTenantStore } from '@/stores/tenant'
import type { LaunchIdentityProps } from './launch-identity'
import { fixtureReadiness } from './launch-readiness.fixture'
import { RunCreateDialog } from './run-create-dialog'

beforeEach(() => {
  vi.clearAllMocks()
  useStepUpStore.getState().clear()
  useSessionStore.setState({ credentialGeneration: 1 })
  useTenantStore.setState({ activeTenant: 't1' })
  vi.mocked(agentOpsApi.listWorkspaces).mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.mocked(agentOpsApi.listProfiles).mockResolvedValue({
    items: [
      {
        profile_ref: 'ppf_a',
        driver: 'claude',
        environment_ref: 'xenv_1',
        display_name: 'Home A',
        state: 'active',
        local_environment: true,
        operable: true,
      },
    ],
    has_more: false,
  })
  vi.mocked(agentOpsApi.profileLaunchReadiness).mockImplementation(
    async (ref: string) => fixtureReadiness({ profile_ref: ref }),
  )
})

afterEach(() => useStepUpStore.getState().clear())

it('offers the step-up a start as an agent asks for, and makes the same start after it', async () => {
  launchRunAsAgent
    .mockRejectedValueOnce(
      new ApiError(403, 'step_up_required', 'Complete the step-up first.'),
    )
    .mockResolvedValueOnce({ run_ref: 'run_1', provider_driver: 'claude' })
  const user = userEvent.setup()
  renderWithProviders(<RunCreateDialog open onOpenChange={vi.fn()} />, {
    auth: {
      activeTenant: 't1',
      can: () => true,
      principal: testUserPrincipal('u1', 1),
    },
  })
  await user.click(screen.getByRole('button', { name: 'Advanced options' }))
  await user.click(screen.getByRole('button', { name: 'Choose the agent' }))
  const start = () => screen.getByRole('button', { name: 'Start' })
  await waitFor(() => expect(start()).toBeEnabled())
  await user.click(start())

  await waitFor(() =>
    expect(useStepUpStore.getState().request?.action).toBe('sessions'),
  )
  expect(launchRunAsAgent).toHaveBeenCalledOnce()
  expect(navigate).not.toHaveBeenCalled()

  await act(async () => {
    useStepUpStore.getState().request?.retry?.()
  })
  await waitFor(() =>
    expect(navigate).toHaveBeenCalledWith({
      to: '/sessions',
      search: { session: 'run:run_1', pane: 'narrative' },
    }),
  )
  const [first, second] = launchRunAsAgent.mock.calls
  expect(first!.slice(1, 3)).toEqual(['agent-1', 't1'])
  expect(second!.slice(0, 3)).toEqual(first!.slice(0, 3))
  expect(agentOpsApi.createRun).not.toHaveBeenCalled()
})
