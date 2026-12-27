// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The quick New session form launches the way the dialog does: the authority it was
// started under travels to every dispatch, so a first message whose authority retires
// while it is retried is not sent under the next sign-in, organization or credential.
import {
  QueryClient,
  QueryClientProvider,
  useQuery,
} from '@tanstack/react-query'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: () => true,
    isSuperadmin: true,
    activeTenant: 'tnt-a',
  }),
}))
const navigate = vi.hoisted(() => vi.fn())
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => navigate,
  useRouterState: () => '',
  useRouter: () => undefined,
}))
vi.mock('./api', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  signInApi: {
    status: (driver: string) =>
      Promise.resolve({ driver, installed: true, signed_in: true }),
  },
}))
const accessExtension = vi.hoisted(() => ({
  props: null as null | {
    sourceType: string
    sourceRef: string
    workspaceRef: string
  },
}))
vi.mock('@/features/extensions', async (orig) => ({
  ...(await orig<typeof import('@/features/extensions')>()),
  LAUNCH_IDENTITY_EXTENSION: undefined,
  RUN_ON_EXTENSION: undefined,
  PANEL_EXTENSIONS: {
    get accessRequestAction() {
      return (props: {
        sourceType: string
        sourceRef: string
        workspaceRef: string
      }) => {
        accessExtension.props = props
        return <button>Request access</button>
      }
    },
  },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import { ApiError } from '@/lib/api/errors'
import {
  readinessOf,
  chooseTool,
} from '@/features/first-hour/readiness.fixture'
import type { RunDTO } from '@/lib/api/sessions/types'
import { providersApi } from '@/features/providers/api'
import { useSentTurns } from '@/features/sessions/sent-turns'
import { http } from '@/lib/api'
import { __resetRefreshState, configureApiClient } from '@/lib/api/client'
import { queryKeys } from '@/lib/api/query'
import { useNewSessionDialog } from '@/features/first-hour/new-session-store'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { StartSessionForm } from './first-hour'

const reply = (status: number) =>
  new Response(
    JSON.stringify(
      status === 202
        ? { accepted: true }
        : { error: { code: 'conflict', message: 'Child starting' } },
    ),
    { status, headers: { 'Content-Type': 'application/json' } },
  )
const inputs = (fetch: ReturnType<typeof vi.fn>) =>
  fetch.mock.calls.filter(([url]) => String(url).includes('/input'))

let qc: QueryClient

function startWithRetry() {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(reply(409))
    .mockImplementation(async () => reply(202))
  vi.stubGlobal('fetch', fetch)
  qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData(queryKeys.whoami, { user_id: 'operator-a' })
  render(
    <QueryClientProvider client={qc}>
      <StartSessionForm />
    </QueryClientProvider>,
  )
  return fetch
}

async function submit(prompt = 'original prompt') {
  const user = userEvent.setup()
  if (prompt)
    await user.type(
      await screen.findByRole('textbox', { name: 'First message (optional)' }),
      prompt,
    )
  await user.click(await screen.findByRole('combobox', { name: 'Folder' }))
  await user.click(
    await screen.findByRole('option', {
      name: 'A new folder for this session',
    }),
  )
  await user.click(await screen.findByRole('button', { name: 'Start' }))
}

/** Signs out, rotates the credential, switches organization or person. */
function retire(change: string) {
  if (change === 'credential')
    useSessionStore.setState({ credentialGeneration: 2 })
  if (change === 'tenant') useTenantStore.setState({ activeTenant: 'tnt-b' })
  if (change === 'principal')
    qc.setQueryData(queryKeys.whoami, { user_id: 'operator-b' })
}

beforeEach(() => {
  vi.restoreAllMocks()
  accessExtension.props = null
  navigate.mockReset()
  useTenantStore.setState({ activeTenant: 'tnt-a' })
  useSessionStore.setState({ credentialGeneration: 1 })
  useSentTurns.setState({ byRun: {} })
  configureApiClient({
    getToken: () => null,
    getTenant: () => useTenantStore.getState().activeTenant,
    getExpiresAt: undefined,
    refreshSession: undefined,
    onUnauthorized: () => {},
  })
  vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
    items: [],
    has_more: false,
  } as Awaited<ReturnType<typeof agentOpsApi.listRuns>>)
  vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue({
    items: [],
    has_more: false,
  } as Awaited<ReturnType<typeof agentOpsApi.listWorkspaces>>)
  vi.spyOn(providersApi, 'list').mockResolvedValue({
    items: [],
    has_more: false,
  } as Awaited<ReturnType<typeof providersApi.list>>)
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
    readinessOf({ claude: 'own_login' }),
  )
  vi.spyOn(agentOpsApi, 'resolveProfile').mockResolvedValue({
    profile: { profile_ref: 'prof_1' },
  } as Awaited<ReturnType<typeof agentOpsApi.resolveProfile>>)
  vi.spyOn(agentOpsApi, 'createRun').mockResolvedValue({
    run_ref: 'run_new',
    provider_driver: 'claude',
    // A pending run holds its first message until it runs: this launch has started.
    state: 'running',
  } as RunDTO)
  // The quick form names its default permission by its reference and reads no session
  // template; a template read would get this list.
  vi.spyOn(http, 'get').mockResolvedValue({
    items: [{ id: 'tpl-ec', name: 'Edits and commands', builtin: true }],
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
  configureApiClient({
    getToken: () => null,
    getTenant: () => null,
    getExpiresAt: undefined,
    refreshSession: undefined,
  })
  __resetRefreshState()
})

describe('the quick New session launch authority', () => {
  it('explains disabled composer Start while its folder is loading', async () => {
    vi.spyOn(agentOpsApi, 'listRuns').mockImplementation(
      () => new Promise(() => {}),
    )
    qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <StartSessionForm composer />
      </QueryClientProvider>,
    )
    const button = await screen.findByRole('button', { name: 'Start session' })
    expect(button).toBeDisabled()
    expect(button).toHaveAccessibleDescription(
      "Reading the last session's folder…",
    )
    qc.clear()
  })

  // The engine's sentence of Olivares AI Business (ErrProfileNotAssigned), the only edition
  // that has access requests.
  it('offers access request on a refused quick launch', async () => {
    startWithRetry()
    vi.spyOn(agentOpsApi, 'createRun').mockRejectedValue(
      new ApiError(
        403,
        'module_error',
        'this provider profile or tool is not assigned to you; request access from a department admin or owner',
      ),
    )
    await submit()
    expect(
      await screen.findByRole('button', { name: 'Request access' }),
    ).toBeInTheDocument()
    expect(accessExtension.props).toEqual({
      sourceType: 'tool',
      sourceRef: 'claude',
      workspaceRef: '',
    })
    const user = userEvent.setup()
    await chooseTool(user, 'Codex')
    expect(accessExtension.props).toEqual({
      sourceType: 'tool',
      sourceRef: 'claude',
      workspaceRef: '',
    })
  })

  it('offers no access request where the engine sends the person to an administrator', async () => {
    startWithRetry()
    vi.spyOn(agentOpsApi, 'createRun').mockRejectedValue(
      new ApiError(
        403,
        'module_error',
        'this provider profile or tool is not assigned to you; ask an administrator for access',
      ),
    )
    await submit()
    expect(
      await screen.findByText(/ask an administrator for access/),
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Request access' })).toBeNull()
  })

  it.each(['credential', 'tenant', 'principal'])(
    'stops first-message retries after the %s changes',
    async (change) => {
      const fetch = startWithRetry()
      await submit()
      await waitFor(() => expect(inputs(fetch)).toHaveLength(1))
      const init = inputs(fetch)[0][1] as RequestInit
      expect(new Headers(init.headers).get('X-Olivares-Tenant')).toBe('tnt-a')
      retire(change)
      // Longer than two retry intervals (750 ms each).
      await new Promise((r) => setTimeout(r, 1_800))
      expect(inputs(fetch)).toHaveLength(1)
      expect(useSentTurns.getState().byRun).toEqual({})
      expect(navigate).not.toHaveBeenCalled()
    },
  )

  // A privileged run must not be created under the next sign-in or organization.
  it('creates no run when its authority retires while the profile is resolved', async () => {
    startWithRetry()
    let resolved!: () => void
    vi.spyOn(agentOpsApi, 'resolveProfile').mockImplementation(
      () =>
        new Promise((r) => {
          resolved = () =>
            r({ profile: { profile_ref: 'prof_1' } } as Awaited<
              ReturnType<typeof agentOpsApi.resolveProfile>
            >)
        }),
    )
    await submit()
    await waitFor(() => expect(agentOpsApi.resolveProfile).toHaveBeenCalled())
    retire('credential')
    resolved()
    await new Promise((r) => setTimeout(r, 100))
    expect(agentOpsApi.createRun).not.toHaveBeenCalled()
    expect(navigate).not.toHaveBeenCalled()
  })

  it('does not open a session whose authority retired while it launched', async () => {
    const fetch = startWithRetry()
    vi.spyOn(agentOpsApi, 'createRun').mockImplementation(async () => {
      retire('tenant')
      return { run_ref: 'run_new', provider_driver: 'claude' } as RunDTO
    })
    await submit('')
    await waitFor(() => expect(agentOpsApi.createRun).toHaveBeenCalledTimes(1))
    await new Promise((r) => setTimeout(r, 100))
    expect(inputs(fetch)).toHaveLength(0)
    expect(navigate).not.toHaveBeenCalled()
  })

  it('sends the first message and opens the session while its authority holds', async () => {
    const fetch = startWithRetry()
    await submit()
    await waitFor(() =>
      expect(agentOpsApi.createRun).toHaveBeenCalledWith(
        expect.objectContaining({ template_id: 'edits-and-commands' }),
        expect.objectContaining({ tenant: 'tnt-a' }),
      ),
    )
    await waitFor(() => expect(navigate).toHaveBeenCalledTimes(1), {
      timeout: 3_000,
    })
    expect(inputs(fetch)).toHaveLength(2)
    expect(useSentTurns.getState().byRun.run_new).toMatchObject([
      { text: 'original prompt' },
    ])
  })
})

// The first session appears in the list the moment the engine creates it, which can be
// before the launch has sent its first message and opened it (the live stream announces the
// run while the create answer is still on its way). The empty state's composer goes with the
// empty list, and a composer that goes takes its launch with it (the owner retires on
// unmount, so the message is aborted and the session is not opened). The work surface keeps
// the composer in front until its own launch settles.
describe('the start form holds the work surface while its launch runs', () => {
  const composing = () => useNewSessionDialog.getState().composing
  const surfaceRuns = ['surface-runs']
  // The work surface's rule (sessions-workspace-view: `emptyActionVisible || starting`, held
  // by the "New session puts the start composer in the work region" test there): the form
  // is in front while the list is empty or composing is on; the list shows otherwise.
  function Surface({ guide = false }: { guide?: boolean }) {
    const front = useNewSessionDialog((s) => s.composing)
    const { data: runs } = useQuery({
      queryKey: surfaceRuns,
      queryFn: () => [] as string[],
      initialData: [] as string[],
      staleTime: Infinity,
    })
    return runs.length === 0 || front ? (
      <StartSessionForm
        onStarted={
          guide
            ? undefined
            : () => useNewSessionDialog.getState().stopComposing()
        }
      />
    ) : (
      <p>The list of sessions</p>
    )
  }
  const mount = (guide = false) => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async () => reply(202)),
    )
    qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    qc.setQueryData(queryKeys.whoami, { user_id: 'operator-a' })
    render(
      <QueryClientProvider client={qc}>
        <Surface guide={guide} />
      </QueryClientProvider>,
    )
  }
  beforeEach(() => useNewSessionDialog.setState({ composing: false }))

  it('keeps composing from Start until the session is opened', async () => {
    let created!: () => void
    vi.spyOn(agentOpsApi, 'createRun').mockImplementation(
      () =>
        new Promise((r) => {
          created = () =>
            r({ run_ref: 'run_new', provider_driver: 'claude' } as RunDTO)
        }),
    )
    mount()
    await submit('')
    await waitFor(() => expect(agentOpsApi.createRun).toHaveBeenCalled())
    expect(composing()).toBe(true)
    created()
    await waitFor(() => expect(navigate).toHaveBeenCalledTimes(1))
    expect(composing()).toBe(false)
  })

  it('survives the list update that the new session causes, and sends its first message', async () => {
    const fetch = vi.fn().mockImplementation(async () => reply(202))
    let formWhenItAnswered: boolean | undefined
    vi.spyOn(agentOpsApi, 'createRun').mockImplementation(async () => {
      // The engine lists the session before the launch has gone on: the list is no longer
      // empty, and React renders that before the create answer reaches the launch.
      qc.setQueryData(surfaceRuns, ['run_new'])
      await new Promise((r) => setTimeout(r, 100))
      // Its Start button reads "Starting" now: the first message's field is the probe.
      formWhenItAnswered = !!screen.queryByRole('textbox', {
        name: 'First message (optional)',
      })
      return { run_ref: 'run_new', provider_driver: 'claude' } as RunDTO
    })
    mount()
    vi.stubGlobal('fetch', fetch)
    await submit('first message')
    await waitFor(() => expect(navigate).toHaveBeenCalledTimes(1), {
      timeout: 3_000,
    })
    expect(formWhenItAnswered, 'the form is still in front').toBe(true)
    expect(inputs(fetch)).toHaveLength(1)
    expect(useSentTurns.getState().byRun.run_new).toMatchObject([
      { text: 'first message' },
    ])
    // Once the session is open the list takes the surface.
    expect(await screen.findByText('The list of sessions')).toBeInTheDocument()
    expect(composing()).toBe(false)
  })

  // The person opens the new session's row while its launch is still going: the address
  // names the session, the work surface ends composing and the form goes. The launch they
  // pressed Start for outlives its form: it sends its first message, and since they chose
  // where to be, it does not move them.
  it('outlives its form when the new session is opened before it is done', async () => {
    const fetch = vi.fn().mockImplementation(async () => reply(202))
    let formWhenItAnswered: boolean | undefined
    vi.spyOn(agentOpsApi, 'createRun').mockImplementation(async () => {
      qc.setQueryData(surfaceRuns, ['run_new'])
      act(() => useNewSessionDialog.getState().stopComposing())
      await waitFor(() =>
        expect(screen.getByText('The list of sessions')).toBeInTheDocument(),
      )
      formWhenItAnswered = !!screen.queryByRole('textbox', {
        name: 'First message (optional)',
      })
      return { run_ref: 'run_new', provider_driver: 'claude' } as RunDTO
    })
    mount()
    vi.stubGlobal('fetch', fetch)
    await submit('first message')
    await waitFor(() => expect(inputs(fetch)).toHaveLength(1), {
      timeout: 3_000,
    })
    expect(formWhenItAnswered, 'the form is gone').toBe(false)
    expect(useSentTurns.getState().byRun.run_new).toMatchObject([
      { text: 'first message' },
    ])
    expect(navigate).not.toHaveBeenCalled()
    expect(composing()).toBe(false)
  })

  // The person leaves a launch in flight, then opens New session again: when the first launch
  // answers (or is refused), it leaves the new composer where it is.
  it.each(['answers', 'is refused'] as const)(
    'leaves a composer opened since alone when a launch whose form went %s',
    async (ending) => {
      let settle!: () => void
      vi.spyOn(agentOpsApi, 'createRun').mockImplementation(
        () =>
          new Promise((resolve, reject) => {
            settle = () =>
              ending === 'answers'
                ? resolve({
                    run_ref: 'run_new',
                    provider_driver: 'claude',
                  } as RunDTO)
                : reject(new ApiError(500, 'internal', 'not now'))
          }),
      )
      mount()
      await submit('first message')
      await waitFor(() => expect(agentOpsApi.createRun).toHaveBeenCalled())
      // The person opens the new session from the list: the form goes.
      qc.setQueryData(surfaceRuns, ['run_new'])
      act(() => useNewSessionDialog.getState().stopComposing())
      expect(
        await screen.findByText('The list of sessions'),
      ).toBeInTheDocument()
      // They open New session again: a new composer is in front.
      act(() => useNewSessionDialog.getState().compose())
      expect(
        await screen.findByRole('textbox', {
          name: 'First message (optional)',
        }),
      ).toBeInTheDocument()
      // The first launch settles now.
      act(() => settle())
      await waitFor(() => expect(qc.isMutating()).toBe(0))
      expect(composing()).toBe(true)
      expect(
        screen.getByRole('textbox', { name: 'First message (optional)' }),
      ).toBeInTheDocument()
      expect(navigate).not.toHaveBeenCalled()
    },
  )

  it('goes back to what it was when the launch is refused, in the setup guide too', async () => {
    vi.spyOn(agentOpsApi, 'createRun').mockRejectedValue(
      new ApiError(500, 'internal', 'not now'),
    )
    for (const guide of [false, true]) {
      cleanup()
      useNewSessionDialog.setState({ composing: false })
      mount(guide)
      await submit('')
      await waitFor(() =>
        expect(agentOpsApi.createRun).toHaveBeenCalledTimes(guide ? 2 : 1),
      )
      await waitFor(() => expect(composing()).toBe(false))
      expect(navigate).not.toHaveBeenCalled()
    }
  })

  it('gives composing back when the launch retires after the engine answered', async () => {
    vi.spyOn(agentOpsApi, 'createRun').mockImplementation(async () => {
      // Not the organization: changing it resets composing by itself.
      retire('principal')
      return { run_ref: 'run_new', provider_driver: 'claude' } as RunDTO
    })
    mount()
    await submit('')
    await waitFor(() => expect(agentOpsApi.createRun).toHaveBeenCalled())
    await waitFor(() => expect(composing()).toBe(false))
    expect(navigate).not.toHaveBeenCalled()
  })
})
