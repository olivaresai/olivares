// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The launch dialog used to open on ten fields and no prompt, kept the admitted-agent
// help under "Current human operator", and its disabled button said nothing. It now
// opens on the profile and a first message; every other choice keeps today's default
// under Advanced options; the help follows the choice; and a Start that cannot act
// says what is missing.
import { renderWithProviders, testUserPrincipal } from '@/test/intel'
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { http } from '@/lib/api'

// The Business inventory of admitted agents is the non-human identity lifecycle
// (/v1/m/governance/nhi), which the Community export withholds: the Community dialog reads
// none of it. The spy passes every read through and only remembers the paths.
const inventoryReads = vi.spyOn(http, 'get')
const readsInventory = () =>
  inventoryReads.mock.calls.some(([path]) =>
    String(path).startsWith('/v1/m/governance/nhi'),
  )

vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: {
    createRun: vi.fn(),
    getRun: vi.fn(),
    listWorkspaces: vi.fn(),
    listProfiles: vi.fn(),
    profileLaunchReadiness: vi.fn(),
    profileModels: vi.fn(),
    input: vi.fn(),
    inputText: vi.fn(),
    queueAdd: vi.fn(),
  },
}))
vi.mock('@/features/extensions', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/extensions')>()),
  LAUNCH_IDENTITY_EXTENSION: undefined,
  PANEL_EXTENSIONS: {},
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))
const navigate = vi.hoisted(() => vi.fn())
vi.mock('@tanstack/react-router', async (orig) => ({
  ...(await orig<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigate,
  Link: (await import('@/test/fake-router')).fakeRouterModule().Link,
}))

import { sentTurnsOf, useSentTurns } from '@/features/sessions/sent-turns'
import { ApiError } from '@/lib/api/errors'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { fixtureReadiness } from './launch-readiness.fixture'
import { RunCreateDialog } from './run-create-dialog'
import type { ProviderProfileDTO } from '@/lib/api/sessions/types'

const homeA: ProviderProfileDTO = {
  profile_ref: 'ppf_a',
  driver: 'claude',
  environment_ref: 'xenv_1',
  display_name: 'Home A',
  state: 'active',
  local_environment: true,
  operable: true,
}
const homeB: ProviderProfileDTO = {
  ...homeA,
  profile_ref: 'ppf_b',
  display_name: 'Home B',
}

const onOpenChange = vi.fn()

function authForView() {
  return {
    activeTenant: 't1',
    can: () => true,
    principal: testUserPrincipal('u1', 1),
  }
}

function wrap(initialTemplateId?: string) {
  return renderWithProviders(
    <RunCreateDialog
      open
      onOpenChange={onOpenChange}
      initialTemplateId={initialTemplateId}
    />,
    { auth: authForView() },
  )
}

const start = () => screen.getByRole('button', { name: 'Start' })
const posted = () =>
  vi.mocked(agentOpsApi.createRun).mock.calls[0][0] as unknown as Record<
    string,
    unknown
  >

beforeEach(() => {
  vi.clearAllMocks()
  useSessionStore.setState({ credentialGeneration: 1 })
  useTenantStore.setState({ activeTenant: 't1' })
  vi.mocked(agentOpsApi.listWorkspaces).mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.mocked(agentOpsApi.listProfiles).mockResolvedValue({
    items: [homeA],
    has_more: false,
  })
  vi.mocked(agentOpsApi.profileLaunchReadiness).mockImplementation(
    async (ref: string) => fixtureReadiness({ profile_ref: ref }),
  )
  vi.mocked(agentOpsApi.createRun).mockResolvedValue({
    run_ref: 'run_1',
    provider_driver: 'claude',
  } as never)
  vi.mocked(agentOpsApi.input).mockResolvedValue({ accepted: true } as never)
  inventoryReads.mockClear()
})

afterEach(() => vi.useRealTimers())

describe('RunCreateDialog — a first message and Start', () => {
  it('Community offers the current human operator without reading Business inventory', async () => {
    const user = userEvent.setup()
    wrap()
    await user.click(screen.getByRole('button', { name: 'Advanced options' }))
    expect(
      screen.getByRole('combobox', { name: 'Launch identity' }),
    ).toHaveValue('')
    expect(
      screen.getByRole('option', { name: 'Current human operator' }),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('option', { name: /admitted agent/i }),
    ).not.toBeInTheDocument()
    expect(readsInventory()).toBe(false)
  })

  it("opens on the only profile and starts with only a first message, on today's defaults", async () => {
    const user = userEvent.setup()
    wrap()
    await waitFor(() =>
      expect(
        screen.getByRole('combobox', { name: 'Account' }),
      ).toHaveTextContent('Home A'),
    )
    await user.type(
      screen.getByRole('textbox', { name: 'First message (optional)' }),
      'Fix the failing test',
    )
    await waitFor(() => expect(start()).toBeEnabled())
    await user.click(start())
    await waitFor(() => expect(agentOpsApi.createRun).toHaveBeenCalledOnce())
    // No model chosen, so none is sent, as from the quick form; the engine reads an
    // absent model as an empty one (modules/sessions/runtime_dto.go createRunRequest).
    expect(posted()).toEqual({
      name: '',
      transport: 'stream-json',
      permission_mode: 'default',
      effort: '',
      workspace_ref: '',
      isolation: 'native',
      env_allow: [],
      provider_profile_ref: 'ppf_a',
    })
    await waitFor(() =>
      expect(agentOpsApi.input).toHaveBeenCalledWith(
        'run_1',
        JSON.stringify({
          type: 'user',
          message: { role: 'user', content: 'Fix the failing test' },
        }),
        undefined,
        expect.objectContaining({
          tenant: 't1',
          signal: expect.any(AbortSignal),
          dispatchGuard: expect.any(Function),
        }),
      ),
    )
    await waitFor(() =>
      expect(navigate).toHaveBeenCalledWith({
        to: '/sessions',
        search: { session: 'run:run_1', pane: 'narrative' },
      }),
    )
    // An admitted agent is never looked up for a launch as the current operator.
    expect(readsInventory()).toBe(false)
    // The dialog stays mounted for the next launch: it starts clean.
    expect(
      screen.getByRole('textbox', { name: 'First message (optional)' }),
    ).toHaveValue('')
    expect(
      screen.getByRole('button', { name: 'Advanced options' }),
    ).toHaveAttribute('aria-expanded', 'false')
  })

  // #500: a launch that waits for an approval answered 202; the dialog sat on Starting…
  // for 15 s posting the message into the waiting run, which refused it every time. The
  // message now goes to the session's queue on the server, which sends it once it runs.
  it('opens a launch that waits for an approval at once, its first message queued on the server', async () => {
    useSentTurns.setState({ byRun: {} })
    const waiting = {
      run_ref: 'run_1',
      provider_driver: 'claude',
      state: 'waiting_approval',
    }
    vi.mocked(agentOpsApi.createRun).mockResolvedValue(waiting as never)
    vi.mocked(agentOpsApi.queueAdd).mockResolvedValue({
      id: 'q1',
      text: 'Fix the failing test',
    } as never)
    const user = userEvent.setup()
    wrap()
    await waitFor(() =>
      expect(
        screen.getByRole('combobox', { name: 'Account' }),
      ).toHaveTextContent('Home A'),
    )
    await user.type(
      screen.getByRole('textbox', { name: 'First message (optional)' }),
      'Fix the failing test',
    )
    await waitFor(() => expect(start()).toBeEnabled())
    await user.click(start())
    await waitFor(() =>
      expect(navigate).toHaveBeenCalledWith({
        to: '/sessions',
        search: { session: 'run:run_1', pane: 'narrative' },
      }),
    )
    expect(agentOpsApi.input).not.toHaveBeenCalled()
    expect(agentOpsApi.inputText).not.toHaveBeenCalled()
    expect(vi.mocked(agentOpsApi.queueAdd).mock.calls[0].slice(0, 2)).toEqual([
      'run_1',
      'Fix the failing test',
    ])
    expect(sentTurnsOf('run_1')).toBeUndefined()
  })

  it('sends no first message for a start the operator no longer owns', async () => {
    let finish: (run: unknown) => void = () => {}
    vi.mocked(agentOpsApi.createRun).mockReturnValue(
      new Promise((resolve) => {
        finish = resolve
      }) as never,
    )
    const user = userEvent.setup()
    wrap()
    await user.type(
      screen.getByRole('textbox', { name: 'First message (optional)' }),
      'Fix the failing test',
    )
    await waitFor(() => expect(start()).toBeEnabled())
    await user.click(start())
    await waitFor(() => expect(agentOpsApi.createRun).toHaveBeenCalledOnce())
    act(() => {
      useSessionStore.setState({ credentialGeneration: 99 })
    })
    finish({ run_ref: 'run_1', provider_driver: 'claude' })
    await new Promise((r) => setTimeout(r, 50))
    expect(agentOpsApi.input).not.toHaveBeenCalled()
    expect(navigate).not.toHaveBeenCalled()
  })

  it.each(['credential', 'tenant'])(
    'does not retry the first message after a %s change',
    async (change) => {
      let rejectInput: (error: Error) => void = () => {}
      vi.mocked(agentOpsApi.input).mockReturnValueOnce(
        new Promise((_resolve, reject) => {
          rejectInput = reject
        }),
      )
      const user = userEvent.setup()
      wrap()
      await user.type(
        screen.getByRole('textbox', { name: 'First message (optional)' }),
        'Original prompt',
      )
      await waitFor(() => expect(start()).toBeEnabled())
      await user.click(start())
      await waitFor(() => expect(agentOpsApi.input).toHaveBeenCalledOnce())
      vi.useFakeTimers()
      await act(async () => {
        rejectInput(new ApiError(409, 'conflict', 'Child starting'))
        await vi.advanceTimersByTimeAsync(0)
        if (change === 'credential')
          useSessionStore.setState({ credentialGeneration: 2 })
        else useTenantStore.setState({ activeTenant: 't2' })
        await vi.advanceTimersByTimeAsync(15000)
      })
      expect(agentOpsApi.input).toHaveBeenCalledOnce()
      expect(navigate).not.toHaveBeenCalled()
    },
  )

  it("brings an orchestration profile's agent choice forward, with Advanced options closed", async () => {
    vi.mocked(agentOpsApi.listProfiles).mockResolvedValue({
      items: [
        {
          ...homeA,
          session_work_grant: {
            role: 'orchestrator',
            workspace_id: '01a0ef7c-f25c-72f1-9cf8-3b5b2c8d6ab0',
            capabilities: ['work.read'],
            grant_id: 'grant',
          },
        },
      ],
      has_more: false,
    })
    wrap()
    expect(await screen.findByLabelText('Launch identity')).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Advanced options' }),
    ).toHaveAttribute('aria-expanded', 'false')
    await waitFor(() =>
      expect(start()).toHaveAccessibleDescription(
        'An orchestration profile requires an independently authenticated agent identity.',
      ),
    )
  })

  it('when the profiles cannot be read, Start says so and offers to try again', async () => {
    vi.mocked(agentOpsApi.listProfiles)
      .mockRejectedValueOnce(new ApiError(503, 'unavailable', 'down'))
      .mockResolvedValueOnce({ items: [homeA], has_more: false })
    const user = userEvent.setup()
    wrap()
    await waitFor(() =>
      expect(start()).toHaveAccessibleDescription(
        'Accounts could not be read. Retry',
      ),
    )
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(start()).toBeEnabled())
  })

  it('when the requirements cannot be read, Start says so and offers to read them again', async () => {
    vi.mocked(agentOpsApi.profileLaunchReadiness)
      .mockRejectedValueOnce(new ApiError(503, 'unavailable', 'down'))
      .mockResolvedValueOnce(fixtureReadiness())
    const user = userEvent.setup()
    wrap()
    await waitFor(() =>
      expect(start()).toHaveAccessibleDescription(
        "The account's requirements could not be read. Read requirements again",
      ),
    )
    await user.click(
      screen.getByRole('button', { name: 'Read requirements again' }),
    )
    await waitFor(() => expect(start()).toBeEnabled())
  })

  it('opens with the focus in the first message', async () => {
    wrap()
    await waitFor(() =>
      expect(
        screen.getByRole('textbox', { name: 'First message (optional)' }),
      ).toHaveFocus(),
    )
  })

  it('without a first message, starts and sends nothing more', async () => {
    const user = userEvent.setup()
    wrap()
    await waitFor(() => expect(start()).toBeEnabled())
    await user.click(start())
    await waitFor(() => expect(navigate).toHaveBeenCalledOnce())
    expect(posted().name).toBe('')
    expect(agentOpsApi.input).not.toHaveBeenCalled()
    expect(agentOpsApi.inputText).not.toHaveBeenCalled()
  })

  it("keeps every other choice under Advanced options, each on today's default", async () => {
    const user = userEvent.setup()
    wrap()
    await screen.findByRole('combobox', { name: 'Account' })
    for (const label of [
      'Launch identity',
      'Name',
      'Transport',
      'Permission mode',
      'Folder',
      'Template',
      'Forward host env (names)',
    ])
      expect(screen.queryByLabelText(label)).toBeNull()
    // The most common launch choice is in front: Model and Effort need no Advanced step.
    expect(screen.getByLabelText('Effort')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Model' })).toBeVisible()
    const toggle = screen.getByRole('button', { name: 'Advanced options' })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByLabelText('Launch identity')).toHaveValue('')
    expect(screen.getByLabelText('Name')).toHaveValue('')
    expect(screen.getByLabelText('Transport')).toHaveTextContent(
      'Governed by Olivares',
    )
    expect(screen.getByLabelText('Permission mode')).toHaveTextContent(
      'Supervised',
    )
    expect(screen.getByLabelText('Folder')).toHaveTextContent(
      'Default (My files)',
    )
    expect(screen.queryByLabelText('Template')).toBeNull()
    expect(
      await screen.findByText(
        /Session template management is part of Olivares AI Engineer/,
      ),
    ).toBeVisible()
    expect(screen.getByPlaceholderText('PATH, HOME, TERM')).toHaveValue('')
    // The requirements of the chosen profile are there too, not up front.
    expect(
      await screen.findByText('Local requirements checked'),
    ).toBeInTheDocument()
  })

  it('with several profiles chooses none, and the disabled Start says to choose one', async () => {
    vi.mocked(agentOpsApi.listProfiles).mockResolvedValue({
      items: [homeA, homeB],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap()
    await waitFor(() =>
      expect(start()).toHaveAccessibleDescription('Choose an account.'),
    )
    expect(start()).toBeDisabled()
    expect(agentOpsApi.profileLaunchReadiness).not.toHaveBeenCalled()
    await user.click(screen.getByLabelText('Account'))
    await user.click(await screen.findByRole('option', { name: /Home B/ }))
    await waitFor(() => expect(start()).toBeEnabled())
    await user.click(start())
    await waitFor(() => expect(agentOpsApi.createRun).toHaveBeenCalledOnce())
    expect(posted().provider_profile_ref).toBe('ppf_b')
  })

  it('with no profile, the disabled Start says so and offers Providers', async () => {
    vi.mocked(agentOpsApi.listProfiles).mockResolvedValue({
      items: [],
      has_more: false,
    })
    wrap()
    await waitFor(() =>
      expect(start()).toHaveAccessibleDescription(
        'No account yet. Add a provider first. Open Providers',
      ),
    )
    expect(start()).toBeDisabled()
    expect(
      screen.getByRole('link', { name: 'Open Providers' }),
    ).toHaveAttribute('href', '/providers')
  })

  // The dialog lives in the shell, so the router changing the page does not close it:
  // a plain click must, and a click that opens a new tab must leave it be.
  it('Open Providers closes the dialog on a plain click, not on a new-tab click', async () => {
    vi.mocked(agentOpsApi.listProfiles).mockResolvedValue({
      items: [],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap()
    const link = await screen.findByRole('link', { name: 'Open Providers' })
    await user.keyboard('{Control>}')
    await user.click(link)
    await user.keyboard('{/Control}')
    expect(onOpenChange).not.toHaveBeenCalled()
    await user.pointer({ keys: '[MouseMiddle]', target: link })
    expect(onOpenChange).not.toHaveBeenCalled()
    await user.click(link)
    expect(onOpenChange).toHaveBeenCalledExactlyOnceWith(false)
  })

  it('names what the chosen profile is missing when it cannot start', async () => {
    vi.mocked(agentOpsApi.profileLaunchReadiness).mockResolvedValue(
      fixtureReadiness({
        configuration_state: 'not_configured',
        checks: fixtureReadiness().checks.map((c) =>
          c.check === 'program'
            ? {
                check: 'program',
                state: 'not_configured',
                code: 'program_missing',
                remediation: 'configure_provider_program',
              }
            : c,
        ),
      }),
    )
    wrap()
    await waitFor(() =>
      expect(start()).toHaveAccessibleDescription(
        /^The resolved program is not present\..*Configure the official provider CLI on this runtime\.$/,
      ),
    )
    expect(start()).toBeDisabled()
    expect(agentOpsApi.createRun).not.toHaveBeenCalled()
  })
})
