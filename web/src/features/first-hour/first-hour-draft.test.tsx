// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The sentence a person is writing to start a session is a draft like a session's: a reload, a
// look at another page or a closed form does not lose it, and a session that takes it does.
import { cleanup, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderWithProviders, testUserPrincipal } from '@/test/intel'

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
vi.mock('./api', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  signInApi: {
    status: (driver: string) =>
      Promise.resolve({ driver, installed: true, signed_in: true }),
  },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import { clearSessionDrafts } from '@/lib/session-drafts'
import { providersApi } from '@/features/providers/api'
import {
  CLIENT_SETTING_DEFAULTS,
  useClientSettings,
} from '@/features/settings/preferences'
import { useTenantStore } from '@/stores/tenant'
import { StartSessionForm } from './first-hour'
import { readinessOf } from './readiness.fixture'

function show(
  props: Parameters<typeof StartSessionForm>[0] = {},
  user = 'olivia',
) {
  renderWithProviders(<StartSessionForm composer {...props} />, {
    auth: { activeTenant: 'tnt-a', principal: testUserPrincipal(user, 1) },
  })
}
const sentence = () =>
  screen.findByRole('textbox', { name: 'First message (optional)' })

beforeEach(() => {
  vi.restoreAllMocks()
  navigate.mockReset()
  clearSessionDrafts()
  launch.launchSession.mockReset()
  launch.launchSession.mockResolvedValue({ run_ref: 'run_new' })
  useTenantStore.setState({ activeTenant: 'tnt-a' })
  useClientSettings.setState(CLIENT_SETTING_DEFAULTS)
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
  vi.spyOn(providersApi, 'list').mockResolvedValue({
    items: [],
    has_more: false,
  } as Awaited<ReturnType<typeof providersApi.list>>)
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
    readinessOf({ claude: 'own_login' }),
  )
})

describe('the sentence that starts a session', () => {
  it('is still there when the form comes back', async () => {
    show()
    await userEvent.setup().type(await sentence(), 'close the month')
    cleanup()
    show()
    expect(await sentence()).toHaveValue('close the month')
  })

  it("is not shown to another person, nor in another organization's", async () => {
    show()
    await userEvent.setup().type(await sentence(), 'close the month')
    cleanup()
    show({}, 'ben')
    expect(await sentence()).toHaveValue('')
    cleanup()
    useTenantStore.setState({ activeTenant: 'tnt-b' })
    show()
    expect(await sentence()).toHaveValue('')
  })

  it('is gone once a session took it', async () => {
    const user = userEvent.setup()
    show()
    await user.type(await sentence(), 'close the month')
    const start = screen.getByRole('button', { name: 'Start session' })
    await waitFor(() => expect(start).toBeEnabled())
    await user.click(start)
    await waitFor(() => expect(navigate).toHaveBeenCalled())
    expect(launch.launchSession.mock.calls[0][0]).toMatchObject({
      message: 'close the month',
    })
    cleanup()
    show()
    expect(await sentence()).toHaveValue('')
  })

  it('stays when the start is refused', async () => {
    launch.launchSession.mockRejectedValue(new Error('no room'))
    const user = userEvent.setup()
    show()
    await user.type(await sentence(), 'close the month')
    const start = screen.getByRole('button', { name: 'Start session' })
    await waitFor(() => expect(start).toBeEnabled())
    await user.click(start)
    await screen.findByRole('alert')
    cleanup()
    show()
    expect(await sentence()).toHaveValue('close the month')
  })

  it('goes with the advanced launch, and stays while this form does', async () => {
    const user = userEvent.setup()
    const onAdvanced = vi.fn()
    show({ onAdvanced })
    await user.type(await sentence(), 'close the month')
    await user.click(await screen.findByRole('button', { name: /^Folder: / }))
    await user.click(
      await screen.findByRole('menuitem', { name: 'More options' }),
    )
    expect(onAdvanced.mock.calls[0][0]).toMatchObject({
      message: 'close the month',
    })
    // Closing the advanced launch finds it here still.
    expect(await sentence()).toHaveValue('close the month')
    cleanup()
    show()
    expect(await sentence()).toHaveValue('')
  })

  it('leaves what the person was writing alone when a link brings its own words', async () => {
    show()
    await userEvent.setup().type(await sentence(), 'close the month')
    cleanup()
    show({ initialDraft: { prompt: 'from the link' } })
    expect(await sentence()).toHaveValue('from the link')
    await userEvent.setup().type(await sentence(), ' and more')
    cleanup()
    show()
    expect(await sentence()).toHaveValue('close the month')
  })
})
