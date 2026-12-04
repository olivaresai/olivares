// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ApiError } from '@/lib/api/errors'
import { PageActionsProvider } from '@/components/ui/page-actions'
import { useStepUpStore } from '@/stores/step-up'
import {
  agentStopFixture,
  calmStateFixture,
  estateStopFixture,
  estateStoppedStateFixture,
  evidencePackFixture,
  reenabledUnreviewedFixture,
  reenablePendingFixture,
  reviewedStopFixture,
} from './fixtures'

// --- mocks -------------------------------------------------------------------

const toast = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast, Toaster: () => null }))

const authState = vi.hoisted(() => ({
  activeTenant: 't1' as string | null,
  can: (_p: string): boolean => true,
  principal: null as {
    actor: string
    kind: string
    admin_step_up?: 'none' | 'totp' | 'passkey'
  } | null,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))

// The panels a licensed build adds to this page: none in Community, one where a test says so.
const panels = vi.hoisted(() => ({
  killswitchPanels: [] as { id: string; Component: () => ReactNode }[],
}))
vi.mock('@/features/extensions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/extensions')>()
  return {
    ...actual,
    PANEL_EXTENSIONS: {
      ...actual.PANEL_EXTENSIONS,
      get killswitchPanels() {
        return panels.killswitchPanels
      },
    },
  }
})

// The reenable dialog links to the approvals view; render the router Link as a
// plain anchor so no RouterProvider is needed (home.test.tsx pattern).
vi.mock('@tanstack/react-router', () => ({
  //useUrlState follows the location, so the mock has to answer it.
  useRouterState: () => '',
  Link: ({
    children,
    to,
    className,
  }: {
    children: ReactNode
    to: string
    className?: string
  }) => (
    <a href={to} className={className}>
      {children}
    </a>
  ),
}))

const api = vi.hoisted(() => ({
  list: vi.fn(),
  state: vi.fn(),
  get: vi.fn(),
  engage: vi.fn(),
  reenable: vi.fn(),
  review: vi.fn(),
  evidence: vi.fn(),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, killswitchApi: api }
})

// The organization's member roster (Identity & access): three active admin accounts by
// default, so the two-admin line stays out of the cases that do not test it.
const members = vi.hoisted(() => ({ listMembers: vi.fn() }))
vi.mock('@/features/console/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/console/api')>()
  return { ...actual, consoleApi: { ...actual.consoleApi, ...members } }
})
const admin = (id: string, role = 'admin') => ({
  user_id: id,
  email: `${id}@acme.io`,
  status: 'active',
  sso_only: false,
  role,
})

// The live session list reads the operated runs (agentops), mocked at the same seam.
const runsApi = vi.hoisted(() => ({ listRuns: vi.fn() }))
vi.mock('@/lib/api/sessions/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/sessions/api')>()
  return { ...actual, agentOpsApi: { ...actual.agentOpsApi, ...runsApi } }
})

import type { RunDTO } from '@/lib/api/sessions/types'
import { NO_REASON } from './engage-card'
import en from './i18n/en.json'
import { estateSince, pollMs, watchedRuns } from './live-runs'
import KillswitchView from './killswitch-view'
import { ReenableDialog } from './reenable-dialog'
import { switchSessionTenant } from '@/test/tenant-switch'

function wrap(ui: ReactNode) {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

beforeEach(() => {
  switchSessionTenant('t1', authState)
  authState.can = () => true
  authState.principal = null
  for (const fn of Object.values(api)) fn.mockReset()
  toast.success.mockReset()
  toast.error.mockReset()
  toast.warning.mockReset()
  // Default resolutions so background queries never reject.
  api.state.mockResolvedValue(calmStateFixture)
  api.list.mockResolvedValue({ items: [], has_more: false })
  panels.killswitchPanels = []
  members.listMembers.mockResolvedValue({
    items: [admin('a', 'owner'), admin('b'), admin('c')],
    has_more: false,
  })
  runsApi.listRuns.mockReset()
  runsByState([])
})
afterEach(() => vi.clearAllMocks())

/** The runs read, answered as the engine's store filter does: by `state`. */
function runsByState(items: RunDTO[], hasMore = false) {
  runsApi.listRuns.mockImplementation(async (p?: { state?: string }) => ({
    items: items.filter((r) => r.state === p?.state),
    has_more: hasMore,
  }))
}

/** The one verb: open its confirmation, type a reason when given, confirm. */
async function stopAll(reason?: string) {
  await userEvent.click(
    await screen.findByRole('button', { name: /^stop all agents$/i }),
  )
  const dialog = await screen.findByRole('dialog')
  if (reason !== undefined)
    await userEvent.type(within(dialog).getByLabelText(/^reason/i), reason)
  await userEvent.click(
    within(dialog).getByRole('button', { name: /^stop all agents$/i }),
  )
}

describe('KillswitchView — engage (the one-click emergency stop)', () => {
  it('the RE-ENABLE ceremony is reachable, and not only written', async () => {
    // ⛔ NO TEXTUAL GUARD PROVES REACHABILITY. The `sol max` cross-check mutated this screen's branch
    // to `err.isStepUpRequired && false` —code that compiles and that the class
    // guard reads as correct because the token is still in front— and the 22 cells stayed
    // green: nobody exercised this path. Only executing it proves it.
    useStepUpStore.setState({ request: null })
    api.reenable.mockRejectedValue(
      new ApiError(403, 'step_up_required', 'assurance level too low'),
    )
    wrap(
      <ReenableDialog stop={estateStopFixture} open onOpenChange={() => {}} />,
    )

    await userEvent.click(
      await screen.findByRole('button', { name: /request re-enable/i }),
    )

    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    expect(toast.warning).not.toHaveBeenCalled()
    // And it resumes: the re-enable is retried with the ceremony, not lost.
    const { retry } = useStepUpStore.getState().request ?? {}
    expect(retry).toBeTypeOf('function')
    api.reenable.mockResolvedValue({ status: 'pending' })
    retry?.()
    await waitFor(() => expect(api.reenable).toHaveBeenCalledTimes(2))
  })

  it('a step_up_required on the STOP opens the ceremony and does not accuse the operator', async () => {
    // ⛔ The most serious write in the console: stopping the fleet. It branched on `isForbidden`,
    // which is ONLY the 403 status (lib/api/errors.ts:59), and a `step_up_required` satisfies it
    // too — so in an emergency the operator read «you are not authorized» (false: they
    // have the permission) instead of the one-touch ceremony that lifts the refusal.
    useStepUpStore.setState({ request: null })
    api.engage.mockRejectedValue(
      new ApiError(403, 'step_up_required', 'assurance level too low'),
    )
    wrap(<KillswitchView />)

    await stopAll('Prompt-injection cascade')

    // POSITIVE anchor: the ceremony was requested.
    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    // And the accusation does NOT accompany it.
    expect(toast.warning).not.toHaveBeenCalled()

    // ⛔ AND THE CEREMONY RESUMES THE STOP, which is what the copy PROMISES («the action
    // resumes»). My earlier cell only checked that `request` was not null: the `sol max`
    // cross-check measured that none of the four operations was resent after elevating —the
    // host runs `retry?.()` and the retry was empty—, so the operator did the whole
    // ceremony and the fleet still did not stop. Here the retry is EXERCISED.
    const { retry } = useStepUpStore.getState().request ?? {}
    expect(retry).toBeTypeOf('function')
    api.engage.mockResolvedValue(estateStopFixture)
    retry?.()
    await waitFor(() => expect(api.engage).toHaveBeenCalledTimes(2))
    // With the SAME variables: the typed reason is not lost along the way.
    expect(api.engage.mock.calls[1]).toEqual(api.engage.mock.calls[0])
  })

  it('and a 403 WITHOUT a ceremony code keeps the ROLE refusal', async () => {
    // Negative control: without a code, the refusal is a role one, it is true, and it stays. Without this
    // cell, sending BOTH 403s to the ceremony would also pass — the symmetric defect.
    useStepUpStore.setState({ request: null })
    api.engage.mockRejectedValue(new ApiError(403, 'forbidden', 'no'))
    wrap(<KillswitchView />)

    await stopAll('Prompt-injection cascade')

    await waitFor(() => expect(toast.warning).toHaveBeenCalledTimes(1))
    expect(useStepUpStore.getState().request).toBeNull()
  })

  it('ONE "Stop all agents" verb: no form before it, a danger confirm, and an optional reason', async () => {
    api.engage.mockResolvedValue(estateStopFixture)
    wrap(<KillswitchView />)

    // The verb is offered at once: no scope, agent or reason field stands before it.
    const verb = await screen.findByRole('button', {
      name: /^stop all agents$/i,
    })
    expect(verb).toBeEnabled()
    expect(screen.queryByLabelText(/^reason/i)).toBeNull()
    expect(screen.queryByLabelText(/^agent/i)).toBeNull()
    expect(screen.queryByRole('combobox', { name: /^scope$/i })).toBeNull()

    await userEvent.click(verb)
    // The deliberate confirm step (no single-click estate stop).
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/stop all agents\?/i)).toBeInTheDocument()
    await userEvent.click(
      within(dialog).getByRole('button', { name: /^stop all agents$/i }),
    )

    await waitFor(() => expect(api.engage).toHaveBeenCalledTimes(1))
    // Estate-wide: scope_ref MUST be absent (the engine 400s a non-empty one), and the
    // engine's mandatory reason gets the sentence that says none was given.
    expect(api.engage.mock.calls[0][0]).toEqual({
      scope_kind: 'estate',
      reason: NO_REASON,
    })
    await waitFor(() => expect(toast.success).toHaveBeenCalled())
  })

  it('both stops sit in the state block; the page header carries no verb', async () => {
    // With the provider the console mounts (AppLayout), so a section's PagePrimaryAction
    // would land in the header as it does on screen.
    wrap(
      <PageActionsProvider>
        <KillswitchView />
      </PageActionsProvider>,
    )
    const state = await screen.findByRole('region', {
      name: en.banner.noneTitle,
    })
    expect(
      within(state).getByRole('button', { name: /^stop all agents$/i }),
    ).toBeInTheDocument()
    expect(
      within(state).getByRole('button', { name: /^stop one agent/i }),
    ).toBeInTheDocument()
    const header = document.querySelector<HTMLElement>(
      '[data-slot="page-header"]',
    )!
    expect(within(header).queryByRole('button')).toBeNull()
  })

  it('a reason typed in the confirmation is the one sent', async () => {
    api.engage.mockResolvedValue(estateStopFixture)
    wrap(<KillswitchView />)

    await stopAll('  Prompt-injection cascade  ')

    await waitFor(() => expect(api.engage).toHaveBeenCalledTimes(1))
    expect(api.engage.mock.calls[0][0]).toEqual({
      scope_kind: 'estate',
      reason: 'Prompt-injection cascade',
    })
  })

  it('is not offered again while every agent is already stopped', async () => {
    api.state.mockResolvedValue(estateStoppedStateFixture)
    wrap(<KillswitchView />)

    expect(await screen.findByText('ALL AGENTS STOPPED')).toBeInTheDocument()
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: /^stop all agents$/i }),
      ).toBeDisabled(),
    )
  })

  it('a single-agent stop is a button beside Stop all and sends its ref as scope_ref', async () => {
    api.engage.mockResolvedValue(agentStopFixture)
    wrap(<KillswitchView />)

    await userEvent.click(
      await screen.findByRole('button', { name: /^stop one agent/i }),
    )
    const dialog = await screen.findByRole('dialog')
    const confirm = within(dialog).getByRole('button', {
      name: /^stop this agent$/i,
    })
    expect(confirm).toBeDisabled() // the ref is still missing
    await userEvent.type(
      within(dialog).getByLabelText(/^agent/i),
      'support-triage',
    )
    expect(confirm).toBeEnabled()
    await userEvent.type(
      within(dialog).getByLabelText(/^reason/i),
      'rogue agent',
    )
    await userEvent.click(confirm)

    await waitFor(() => expect(api.engage).toHaveBeenCalledTimes(1))
    expect(api.engage.mock.calls[0][0]).toEqual({
      scope_kind: 'agent',
      scope_ref: 'support-triage',
      reason: 'rogue agent',
    })
  })

  it('picks the agent from the running ones: no id is typed', async () => {
    runsByState([
      {
        run_ref: 'run-1',
        name: 'billing-reconciler',
        state: 'running',
        agent_ref: 'support-triage',
        created_at: '2026-06-11T08:49:00Z',
        started_at: '2026-06-11T08:50:00Z',
      } as RunDTO,
    ])
    api.engage.mockResolvedValue(agentStopFixture)
    wrap(<KillswitchView />)

    await userEvent.click(
      await screen.findByRole('button', { name: /^stop one agent/i }),
    )
    const dialog = await screen.findByRole('dialog')
    await userEvent.click(
      await within(dialog).findByRole('button', { name: /running agent/i }),
    )
    await userEvent.click(
      await screen.findByRole('option', { name: /support-triage/ }),
    )
    const confirm = within(dialog).getByRole('button', {
      name: /^stop this agent$/i,
    })
    expect(confirm).toBeEnabled()
    await userEvent.click(confirm)

    await waitFor(() => expect(api.engage).toHaveBeenCalledTimes(1))
    expect(api.engage.mock.calls[0][0]).toEqual({
      scope_kind: 'agent',
      scope_ref: 'support-triage',
      reason: NO_REASON,
    })
  })

  it('a typed reference no running agent has says it stops nothing now', async () => {
    wrap(<KillswitchView />)
    await userEvent.click(
      await screen.findByRole('button', { name: /^stop one agent/i }),
    )
    const dialog = await screen.findByRole('dialog')
    await userEvent.type(within(dialog).getByLabelText(/^agent/i), 'typo')
    expect(
      await within(dialog).findByText(en.engage.agentNotRunning),
    ).toBeInTheDocument()
  })

  it('a failed stop keeps what the operator typed', async () => {
    api.engage.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    wrap(<KillswitchView />)

    const openAgentStop = async () => {
      await userEvent.click(
        await screen.findByRole('button', { name: /^stop one agent/i }),
      )
      return screen.findByRole('dialog')
    }
    let dialog = await openAgentStop()
    await userEvent.type(
      within(dialog).getByLabelText(/^agent/i),
      'support-triage',
    )
    await userEvent.type(
      within(dialog).getByLabelText(/^reason/i),
      'rogue agent',
    )
    await userEvent.click(
      within(dialog).getByRole('button', { name: /^stop this agent$/i }),
    )
    await waitFor(() => expect(api.engage).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())

    dialog = await openAgentStop()
    expect(within(dialog).getByLabelText(/^agent/i)).toHaveValue(
      'support-triage',
    )
    expect(within(dialog).getByLabelText(/^reason/i)).toHaveValue('rogue agent')
  })

  it('a 409 surfaces the EXISTING stop instead of swallowing it', async () => {
    api.engage.mockRejectedValue(
      new ApiError(
        409,
        'conflict',
        'an active stop for this scope already exists (ks-estate-1); re-enable it under dual-control first',
      ),
    )
    wrap(<KillswitchView />)

    await stopAll('second stop')

    await waitFor(() => expect(toast.warning).toHaveBeenCalled())
    // The engine's message NAMES the existing stop — relayed, not replaced.
    expect(toast.warning.mock.calls[0][1]?.description).toMatch(/ks-estate-1/)
    expect(toast.error).not.toHaveBeenCalled()
  })
})

describe('KillswitchView — what a stop does, said before any stop', () => {
  it('the calm state is a block with its title and one sentence', async () => {
    wrap(<KillswitchView />)
    const state = await screen.findByRole('region', {
      name: en.banner.noneTitle,
    })
    expect(within(state).getByText(en.banner.noneBody)).toBeInTheDocument()
  })

  it('a state that cannot be read says so and keeps both stops offered', async () => {
    api.state.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    wrap(<KillswitchView />)
    const state = await screen.findByRole('region', { name: en.title })
    expect(
      await within(state).findByRole('button', { name: 'Retry' }),
    ).toBeInTheDocument()
    expect(
      within(state).getByRole('button', { name: /^stop all agents$/i }),
    ).toBeEnabled()
    expect(
      within(state).getByRole('button', { name: /^stop one agent/i }),
    ).toBeEnabled()
  })

  it('a refetch that fails after a good read shows Retry and never the stale calm state', async () => {
    api.engage.mockResolvedValue(estateStopFixture)
    wrap(<KillswitchView />)
    const state = await screen.findByRole('region', {
      name: en.banner.noneTitle,
    })
    api.state.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    await stopAll() // the stop lands, and the state read after it fails

    expect(
      await within(state).findByRole('button', { name: 'Retry' }),
    ).toBeInTheDocument()
    expect(screen.queryByText(en.banner.noneTitle)).toBeNull()
    expect(screen.queryByText(en.banner.noneBody)).toBeNull()
    expect(
      within(state).getByRole('button', { name: /^stop all agents$/i }),
    ).toBeEnabled()
  })

  it('a refetch that fails after every agent was stopped offers Stop all again and claims no stop', async () => {
    api.state.mockResolvedValue(estateStoppedStateFixture)
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={qc}>
        <KillswitchView />
      </QueryClientProvider>,
    )
    expect(await screen.findByText(en.banner.estateTitle)).toBeInTheDocument()
    // Two other administrators may have started the agents again meanwhile: a
    // read that fails cannot keep Stop all closed on the last good answer.
    api.state.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    await act(() => qc.refetchQueries())

    const state = await screen.findByRole('region', { name: en.title })
    expect(
      await within(state).findByRole('button', { name: 'Retry' }),
    ).toBeInTheDocument()
    const stopAllButton = within(state).getByRole('button', {
      name: /^stop all agents$/i,
    })
    expect(stopAllButton).toBeEnabled()
    expect(stopAllButton).not.toHaveAttribute('title')
    expect(screen.queryByText(en.banner.estateTitle)).toBeNull()
  })

  it('lists what stopping every agent does, for whoever reads the page', async () => {
    authState.can = (p) => p !== 'governance:killswitch:admin'
    wrap(<KillswitchView />)
    const list = await screen.findByRole('list', { name: en.effects.title })
    expect(within(list).getAllByRole('listitem')).toHaveLength(4)
    for (const item of [
      en.effects.sessions,
      en.effects.actions,
      en.effects.approvals,
      en.effects.ledger,
    ])
      expect(within(list).getByText(item)).toBeInTheDocument()
  })
})

describe('KillswitchView — without the stop permission', () => {
  it('says why there is no stop button instead of promising one click', async () => {
    authState.can = (p) => p !== 'governance:killswitch:admin'
    wrap(<KillswitchView />)
    expect(
      await screen.findByText(/Stopping needs the admin role\./),
    ).toBeInTheDocument()
    expect(screen.queryByText(/Stopping takes one click/)).toBeNull()
    expect(screen.queryByRole('button', { name: en.engage.stopAll })).toBeNull()
  })

  it('keeps the promise for whoever can stop', async () => {
    wrap(<KillswitchView />)
    expect(
      await screen.findByText(/Stopping takes one click/),
    ).toBeInTheDocument()
    expect(screen.queryByText(/Stopping needs the admin role/)).toBeNull()
  })
})

describe('KillswitchView — the live session list', () => {
  const run = (over: Partial<RunDTO>): RunDTO =>
    ({
      run_ref: 'run-1',
      name: 'billing-reconciler',
      transport: 'stream-json',
      permission_mode: 'default',
      isolation: 'none',
      state: 'running',
      last_event_seq: 0,
      pep_provisioned: true,
      record_io: false,
      created_at: '2026-06-11T08:49:00Z',
      started_at: '2026-06-11T08:50:00Z',
      ...over,
    }) as RunDTO
  const yesterday = run({
    run_ref: 'old',
    name: 'yesterday',
    state: 'stopped',
    created_at: '2026-06-10T07:00:00Z',
    stopped_at: '2026-06-10T08:00:00Z',
  })

  it('flips a running session to Stopped once every agent is stopped', async () => {
    runsByState([run({}), yesterday])
    api.engage.mockResolvedValue(estateStopFixture)
    wrap(<KillswitchView />)

    const list = await screen.findByTestId('killswitch-runs')
    expect(
      await within(list).findByText('billing-reconciler'),
    ).toBeInTheDocument()
    expect(within(list).getByText(/working/i)).toBeInTheDocument()
    // An ended session with no stop in force is not what this list watches, and the
    // ended runs are not even asked for.
    expect(within(list).queryByText('yesterday')).toBeNull()
    expect(runsApi.listRuns.mock.calls.map((c) => c[0].state).sort()).toEqual([
      'idle',
      'pending',
      'running',
    ])

    // The stop lands: the engine reports the estate stopped and the run ended after it.
    api.state.mockResolvedValue(estateStoppedStateFixture)
    runsByState([
      run({ state: 'stopped', stopped_at: '2026-06-11T09:00:07Z' }),
      yesterday,
    ])
    await stopAll()

    await waitFor(() =>
      expect(within(list).getByText(/^stopped$/i)).toBeInTheDocument(),
    )
    expect(within(list).getByText('billing-reconciler')).toBeInTheDocument()
    expect(within(list).queryByText(/working/i)).toBeNull()
    // Ended before the stop began: not one of the runs it stopped.
    expect(within(list).queryByText('yesterday')).toBeNull()
    expect(within(list).getByRole('status')).toHaveTextContent(
      '0 running, 1 ended.',
    )
  })

  it("keeps the rows on screen while the stop's first read is still out", async () => {
    runsByState([run({})])
    api.engage.mockResolvedValue(estateStopFixture)
    wrap(<KillswitchView />)
    const list = await screen.findByTestId('killswitch-runs')
    expect(
      await within(list).findByText('billing-reconciler'),
    ).toBeInTheDocument()

    api.state.mockResolvedValue(estateStoppedStateFixture)
    let release = () => {}
    const gate = new Promise<void>((r) => {
      release = r
    })
    runsApi.listRuns.mockImplementation(async (p?: { state?: string }) => {
      await gate
      return {
        items:
          p?.state === 'stopped'
            ? [run({ state: 'stopped', stopped_at: '2026-06-11T09:00:07Z' })]
            : [],
        has_more: false,
      }
    })
    await stopAll()

    // The estate stop is known (the caption changed), its reads are still out, and
    // the row the operator was watching has not vanished.
    expect(
      await within(list).findByText(en.runs.captionStopped),
    ).toBeInTheDocument()
    expect(within(list).getByText('billing-reconciler')).toBeInTheDocument()
    release()
    await waitFor(() =>
      expect(within(list).getByText(/^stopped$/i)).toBeInTheDocument(),
    )
  })

  it("Stop on a session opens the agent stop pre-filled with that session's agent", async () => {
    runsByState([
      run({ agent_ref: 'support-triage' }),
      run({
        run_ref: 'run-2',
        name: 'a-person',
        created_at: '2026-06-11T08:00:00Z',
      }),
    ])
    api.engage.mockResolvedValue(agentStopFixture)
    wrap(<KillswitchView />)
    const list = await screen.findByTestId('killswitch-runs')
    await within(list).findByText('a-person')
    // A session no agent runs (a person's) has no agent to stop.
    expect(within(list).queryByRole('button', { name: /a-person/i })).toBeNull()

    await userEvent.click(
      await within(list).findByRole('button', {
        name: /^stop the agent of billing-reconciler/i,
      }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByLabelText(/^agent/i)).toHaveValue(
      'support-triage',
    )
    await userEvent.click(
      within(dialog).getByRole('button', { name: /^stop this agent$/i }),
    )
    await waitFor(() => expect(api.engage).toHaveBeenCalledTimes(1))
    expect(api.engage.mock.calls[0][0]).toEqual({
      scope_kind: 'agent',
      scope_ref: 'support-triage',
      reason: NO_REASON,
    })
  })

  it('offers no per-session Stop without the stop permission', async () => {
    authState.can = (p) => p !== 'governance:killswitch:admin'
    runsByState([run({ agent_ref: 'support-triage' })])
    wrap(<KillswitchView />)
    const list = await screen.findByTestId('killswitch-runs')
    await within(list).findByText('billing-reconciler')
    expect(within(list).queryByRole('button')).toBeNull()
  })

  it('lists an idle session too: it is alive and the stop ends it', async () => {
    runsByState([run({ state: 'idle', name: 'waiting-for-input' })])
    wrap(<KillswitchView />)
    const list = await screen.findByTestId('killswitch-runs')
    expect(
      await within(list).findByText('waiting-for-input'),
    ).toBeInTheDocument()
    expect(within(list).getByText(/^idle$/i)).toBeInTheDocument()
  })

  it('says when no session is running', async () => {
    wrap(<KillswitchView />)
    expect(await screen.findByText(en.runs.empty)).toBeInTheDocument()
  })

  it('a failed read says so and never claims nothing is running', async () => {
    runsApi.listRuns.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    wrap(<KillswitchView />)
    const list = await screen.findByTestId('killswitch-runs')
    expect(await within(list).findByRole('alert')).toHaveTextContent(
      en.runs.error,
    )
    expect(within(list).queryByText(en.runs.empty)).toBeNull()
  })

  it('a failed poll keeps the rows it already had', async () => {
    runsByState([run({})])
    api.engage.mockResolvedValue(estateStopFixture)
    wrap(<KillswitchView />)
    const list = await screen.findByTestId('killswitch-runs')
    expect(
      await within(list).findByText('billing-reconciler'),
    ).toBeInTheDocument()

    runsApi.listRuns.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    await stopAll() // the engage refreshes the list, and that read fails

    expect(await within(list).findByRole('alert')).toBeInTheDocument()
    expect(within(list).getByText('billing-reconciler')).toBeInTheDocument()
  })

  it('a stop state that cannot be read marks no session Stopped', async () => {
    api.state.mockResolvedValue(estateStoppedStateFixture)
    runsByState([run({ state: 'stopped', stopped_at: '2026-06-11T09:00:07Z' })])
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={qc}>
        <KillswitchView />
      </QueryClientProvider>,
    )
    const list = await screen.findByTestId('killswitch-runs')
    expect(await within(list).findByText(/^stopped$/i)).toBeInTheDocument()

    // Which sessions the stop ended is read from the stop state: once that read
    // fails, no row may keep a Stopped mark from the last good answer.
    api.state.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    await act(() => qc.refetchQueries())

    const state = await screen.findByRole('region', { name: en.title })
    expect(
      await within(state).findByRole('button', { name: 'Retry' }),
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(within(list).queryByText(/^stopped$/i)).toBeNull(),
    )
    expect(within(list).getByText(en.runs.caption)).toBeInTheDocument()
  })

  it('a truncated read says so and never claims nothing is running', async () => {
    runsByState([], true)
    wrap(<KillswitchView />)
    const list = await screen.findByTestId('killswitch-runs')
    expect(
      await within(list).findByText(en.runs.truncated.replace('{{n}}', '1000')),
    ).toBeInTheDocument()
    expect(within(list).queryByText(en.runs.empty)).toBeNull()
  })

  it('is not rendered for a reader without sessions:run:read', async () => {
    authState.can = (p) => p !== 'sessions:run:read'
    wrap(<KillswitchView />)
    await screen.findByRole('heading', { name: en.stops.title })
    expect(screen.queryByTestId('killswitch-runs')).toBeNull()
    expect(runsApi.listRuns).not.toHaveBeenCalled()
  })

  it('watches the estate stop only, merges the reads, and polls fast only while it ends runs', () => {
    expect(estateSince([agentStopFixture])).toBeNull()
    const since = estateSince([agentStopFixture, estateStopFixture])
    expect(since).toBe(Date.parse('2026-06-11T09:00:00Z'))

    const live = run({})
    const ended = run({ state: 'stopped', stopped_at: '2026-06-11T09:00:07Z' })
    // The reads race the stop: the same run seen live and ended is shown ended, once.
    expect(watchedRuns([live, ended], since)).toEqual([ended])
    expect(watchedRuns([ended, live], since)).toEqual([ended])
    expect(watchedRuns([ended, yesterday], since)).toEqual([ended])
    expect(watchedRuns([ended], null)).toEqual([])

    expect(pollMs(since, [live])).toBe(2_000)
    expect(pollMs(since, [ended])).toBe(12_000)
    expect(pollMs(null, [live])).toBe(12_000)
  })
})

describe('KillswitchView — live state + stop rows', () => {
  it('renders the estate-stopped banner and the stop row (who/when/scope/reason/AAL/revoked)', async () => {
    api.state.mockResolvedValue(estateStoppedStateFixture)
    api.list.mockResolvedValue({
      items: [estateStopFixture],
      has_more: false,
    })
    wrap(<KillswitchView />)

    expect(await screen.findByText('ALL AGENTS STOPPED')).toBeInTheDocument()
    expect(
      screen.getByText(/3 pending approval requests canceled/i),
    ).toBeInTheDocument()
    // The row: engager handle, reason, source, recorded AAL, lifecycle chip.
    expect(screen.getAllByText('user:u-1').length).toBeGreaterThan(0)
    expect(
      screen.getAllByText(/prompt-injection cascade across the fleet/i).length,
    ).toBeGreaterThan(0)
    expect(screen.getByText('Operator')).toBeInTheDocument()
    expect(screen.getByText('AAL3')).toBeInTheDocument()
    expect(screen.getByText('Active')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /re-enable/i }),
    ).toBeInTheDocument()
  })

  it('names the person who stopped, from the roster, instead of their user id', async () => {
    api.state.mockResolvedValue(estateStoppedStateFixture)
    api.list.mockResolvedValue({ items: [estateStopFixture], has_more: false })
    members.listMembers.mockResolvedValue({
      items: [
        { ...admin('u-1', 'owner'), display_name: 'Ada Lovelace' },
        admin('b'),
        admin('c'),
      ],
      has_more: false,
    })
    wrap(<KillswitchView />)

    // Text queries, not role queries: the stop history is a navigable DataTable, whose
    // <table> carries role="grid", and a role query over this page takes seconds.
    // The name is part of the "Engaged by" line, beside when and why.
    expect(
      (await screen.findAllByText(/Engaged by Ada Lovelace/)).length,
    ).toBeGreaterThan(0)
    // The history row names the same person.
    const named = await screen.findAllByText('Ada Lovelace')
    expect(named.some((el) => el.closest('table') !== null)).toBe(true)
    // The user id is shown nowhere.
    expect(screen.queryAllByText('user:u-1')).toHaveLength(0)
  })

  it('a guardian-engaged agent stop names its source and rule', async () => {
    api.state.mockResolvedValue({
      estate_stopped: false,
      active: [agentStopFixture],
    })
    api.list.mockResolvedValue({ items: [agentStopFixture], has_more: false })
    wrap(<KillswitchView />)

    expect(await screen.findByText('1 agent stop active')).toBeInTheDocument()
    expect(screen.getByText('Guardian')).toBeInTheDocument()
    expect(screen.getByText('gr-1')).toBeInTheDocument()
    // Guardian engages record no operator session — no AAL chip is fabricated.
    expect(screen.queryByText(/^AAL/)).toBeNull()
  })
})

describe('KillswitchView — dual-control re-enable', () => {
  // The recovery body said every approver needs AAL3. The engine asks for this server's
  // extra check for administrative actions (off by default), and two accounts always.
  it('says what each approver must pass, as this server is configured', () => {
    const cases = [
      ['none', /usual sign-in/],
      // Single sign-on with MFA and a passkey satisfy it too (stepup_policy.go).
      [
        'totp',
        /authenticator code or with single sign-on that used MFA, or confirm with a passkey,/,
      ],
      ['passkey', /passkey \(AAL3\)/],
      [undefined, /extra check for administrative actions/],
    ] as const
    for (const [policy, words] of cases) {
      authState.principal = {
        actor: 'user:u-1',
        kind: 'user',
        admin_step_up: policy,
      }
      const view = wrap(
        <ReenableDialog
          stop={estateStopFixture}
          open
          onOpenChange={() => {}}
        />,
      )
      const dialog = screen.getByRole('dialog')
      expect(dialog).toHaveTextContent(words)
      expect(dialog).toHaveTextContent(/two different user accounts/)
      if (policy !== 'passkey') expect(dialog).not.toHaveTextContent(/AAL3/)
      view.unmount()
    }
  })

  it('202 pending: shows the approval id, the 2-human progress and the /permissions link', async () => {
    api.list.mockResolvedValue({ items: [estateStopFixture], has_more: false })
    api.state.mockResolvedValue(estateStoppedStateFixture)
    api.reenable.mockResolvedValue(reenablePendingFixture)
    wrap(<KillswitchView />)

    await userEvent.click(
      await screen.findByRole('button', { name: /re-enable/i }),
    )
    const dialog = await screen.findByRole('dialog')
    await userEvent.click(
      within(dialog).getByRole('button', { name: /request re-enable/i }),
    )

    await waitFor(() => expect(api.reenable).toHaveBeenCalledTimes(1))
    expect(api.reenable.mock.calls[0][0]).toBe('ks-estate-1')
    // The pending panel: approval identity, progress toward the two humans, and
    // the pointer to the approvals view where they decide.
    expect(
      await within(dialog).findByText(en.reenable.pendingTitle),
    ).toBeInTheDocument()
    expect(within(dialog).getByText('apr-77')).toBeInTheDocument()
    expect(within(dialog).getByText('1 of 2 approvals')).toBeInTheDocument()
    const link = within(dialog).getByRole('link', {
      name: /open the approvals queue/i,
    })
    expect(link).toHaveAttribute('href', '/permissions')
    // Re-POST to complete is offered.
    expect(
      within(dialog).getByRole('button', { name: /check status/i }),
    ).toBeInTheDocument()
  })

  it('200 once approved: completes with the "post-review due" cue and closes', async () => {
    api.list.mockResolvedValue({ items: [estateStopFixture], has_more: false })
    api.reenable.mockResolvedValue({
      ...estateStopFixture,
      status: 'reenabled',
      reenabled_by: 'user:u-2',
    })
    wrap(<KillswitchView />)

    await userEvent.click(
      await screen.findByRole('button', { name: /re-enable/i }),
    )
    const dialog = await screen.findByRole('dialog')
    await userEvent.click(
      within(dialog).getByRole('button', { name: /request re-enable/i }),
    )

    await waitFor(() => expect(toast.success).toHaveBeenCalled())
    expect(toast.success.mock.calls[0][0]).toBe(en.reenable.done)
    expect(toast.success.mock.calls[0][1]?.description).toMatch(
      /the review of this stop is now due/i,
    )
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('a 409 dual_control_required is relayed calmly with the engine message', async () => {
    api.list.mockResolvedValue({ items: [estateStopFixture], has_more: false })
    api.reenable.mockRejectedValue(
      new ApiError(
        409,
        'dual_control_required',
        'dual-control floor: re-enable requires approval by at least 2 distinct humans',
      ),
    )
    wrap(<KillswitchView />)

    await userEvent.click(
      await screen.findByRole('button', { name: /re-enable/i }),
    )
    const dialog = await screen.findByRole('dialog')
    await userEvent.click(
      within(dialog).getByRole('button', { name: /request re-enable/i }),
    )

    await waitFor(() => expect(toast.warning).toHaveBeenCalled())
    expect(toast.warning.mock.calls[0][0]).toBe(en.reenable.dualControl)
    expect(toast.warning.mock.calls[0][1]?.description).toMatch(
      /2 distinct humans/,
    )
    expect(toast.error).not.toHaveBeenCalled()
  })
})

describe('KillswitchView — forced post-review', () => {
  it('a re-enabled unreviewed stop shows "Post-review due" and the review dialog enforces the note', async () => {
    api.list.mockResolvedValue({
      items: [reenabledUnreviewedFixture],
      has_more: false,
    })
    api.review.mockResolvedValue({
      ...reenabledUnreviewedFixture,
      reviewed: true,
    })
    wrap(<KillswitchView />)

    expect(await screen.findByText('Post-review due')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: /^review$/i }))

    const dialog = await screen.findByRole('dialog')
    const submit = within(dialog).getByRole('button', {
      name: /record review/i,
    })
    // The note is mandatory — nothing to submit without it.
    expect(submit).toBeDisabled()
    await userEvent.type(
      within(dialog).getByLabelText(/^note/i),
      'Stop justified; prompt hardened.',
    )
    expect(submit).toBeEnabled()
    await userEvent.click(submit)

    await waitFor(() => expect(api.review).toHaveBeenCalledTimes(1))
    expect(api.review.mock.calls[0][0]).toBe('ks-reen-1')
    expect(api.review.mock.calls[0][1]).toEqual({
      note: 'Stop justified; prompt hardened.',
    })
    await waitFor(() => expect(toast.success).toHaveBeenCalled())
  })
})

// acceptance (09b, one-admin install): starting the estate again needs two OTHER admin
// accounts to approve and one to review; the console said nothing before the stop, and a
// refused review left its dialog silent.
describe('KillswitchView — the two-admin rule, said before and after', () => {
  async function openEstateConfirm() {
    wrap(<KillswitchView />)
    await userEvent.click(
      await screen.findByRole('button', { name: /^stop all agents$/i }),
    )
    return screen.findByRole('dialog')
  }
  const LINE =
    'Starting again needs two other admin accounts to approve it and one of them to review it afterwards.'
  // The two bodies as the locale has them, so the case follows CLX's wording.
  const BODY_WITH_RESTART = en.engage.confirmBodyEstate
  const BODY_WITHOUT_RESTART = en.engage.confirmBodyEstateNoRestart

  it('with fewer than three active admin accounts, the stop confirmation says what starting again needs', async () => {
    members.listMembers.mockResolvedValue({
      items: [admin('a', 'owner'), admin('v', 'viewer')],
      has_more: false,
    })
    const dialog = await openEstateConfirm()
    expect(await within(dialog).findByText(LINE)).toBeInTheDocument()
    // One sentence about starting again: the body drops its own (Root, 047 review).
    expect(within(dialog).getByText(BODY_WITHOUT_RESTART)).toBeInTheDocument()
    expect(within(dialog).queryByText(BODY_WITH_RESTART)).toBeNull()
  })

  it('with three active admin accounts, the line is not there and the body keeps its sentence', async () => {
    const dialog = await openEstateConfirm()
    await waitFor(() => expect(members.listMembers).toHaveBeenCalled())
    await new Promise((r) => setTimeout(r, 30))
    expect(within(dialog).queryByText(LINE)).toBeNull()
    expect(within(dialog).getByText(BODY_WITH_RESTART)).toBeInTheDocument()
  })

  it('a roster that cannot be read shows the line anyway', async () => {
    members.listMembers.mockRejectedValue(
      new ApiError(403, 'forbidden', 'forbidden'),
    )
    const dialog = await openEstateConfirm()
    expect(await within(dialog).findByText(LINE)).toBeInTheDocument()
  })

  it('the agent stop says it too, in place of its own restart sentence', async () => {
    members.listMembers.mockResolvedValue({
      items: [admin('a', 'owner')],
      has_more: false,
    })
    wrap(<KillswitchView />)
    await userEvent.click(
      await screen.findByRole('button', { name: /^stop one agent/i }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(await within(dialog).findByText(LINE)).toBeInTheDocument()
    expect(
      within(dialog).getByText(en.engage.confirmBodyAgentNoRestart),
    ).toBeInTheDocument()
    expect(within(dialog).queryByText(en.engage.confirmBodyAgent)).toBeNull()
  })

  it('with three admin accounts the agent stop keeps its own sentence', async () => {
    wrap(<KillswitchView />)
    await userEvent.click(
      await screen.findByRole('button', { name: /^stop one agent/i }),
    )
    const dialog = await screen.findByRole('dialog')
    await waitFor(() => expect(members.listMembers).toHaveBeenCalled())
    await new Promise((r) => setTimeout(r, 30))
    expect(within(dialog).queryByText(LINE)).toBeNull()
    expect(
      within(dialog).getByText(en.engage.confirmBodyAgent),
    ).toBeInTheDocument()
  })

  it("a refused post-review shows the engine's sentence in the dialog", async () => {
    const sentence =
      'separation of duties: whoever engaged, requested or executed the re-enable cannot review it'
    api.list.mockResolvedValue({
      items: [reenabledUnreviewedFixture],
      has_more: false,
    })
    api.review.mockRejectedValue(new ApiError(403, 'forbidden', sentence))
    wrap(<KillswitchView />)
    await userEvent.click(
      await screen.findByRole('button', { name: /^review$/i }),
    )
    const dialog = await screen.findByRole('dialog')
    await userEvent.type(
      within(dialog).getByLabelText(/^note/i),
      'Looked at it.',
    )
    await userEvent.click(
      within(dialog).getByRole('button', { name: /record review/i }),
    )
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(sentence)
  })
})

describe('KillswitchView — evidence pack download', () => {
  /**
   * ⛔ A BOUNDED BUNDLE WAS DOWNLOADED WITH A CLEAN «done». The engine bounds the timeline and the
   * findings when there are many and declares it in the JSON itself
   * (`modules/governance/killswitch_evidence.go:117-118`), but whoever does not open the file's header walks away with the
   * timeline of an incident **believing it complete** — and completeness is
   * exactly what is demanded of evidence.
   *
   * THE MUTANT: the usual success toast. This cell kills it because it demands the notice.
   */
  it('un paquete ACOTADO se descarga con aviso, no con un «hecho» limpio', async () => {
    api.list.mockResolvedValue({
      items: [reviewedStopFixture],
      has_more: false,
    })
    api.evidence.mockResolvedValue({
      ...evidencePackFixture,
      integrity: {
        ...evidencePackFixture.integrity,
        timeline_truncated: true,
      },
    })
    URL.createObjectURL = vi.fn(() => 'blob:mock') as never
    URL.revokeObjectURL = vi.fn() as never
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

    wrap(<KillswitchView />)
    await userEvent.click(
      await screen.findByRole('button', { name: /download evidence pack/i }),
    )

    await waitFor(() => expect(toast.warning).toHaveBeenCalled())
    expect(toast.warning.mock.calls[0][0]).toMatch(/BOUNDED/i)
    expect(toast.success).not.toHaveBeenCalled()
  })

  /**
   * THE DIRECTION THAT MUST NOT FIRE: a COMPLETE bundle is still downloaded with the usual
   * success. Without this cell, warning on every bundle would turn the warning into noise and it
   * would stop being read precisely on the day the bundle does come cut.
   */
  it('un paquete completo no avisa de truncado', async () => {
    api.list.mockResolvedValue({
      items: [reviewedStopFixture],
      has_more: false,
    })
    api.evidence.mockResolvedValue(evidencePackFixture)
    URL.createObjectURL = vi.fn(() => 'blob:mock') as never
    URL.revokeObjectURL = vi.fn() as never
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

    wrap(<KillswitchView />)
    await userEvent.click(
      await screen.findByRole('button', { name: /download evidence pack/i }),
    )

    await waitFor(() => expect(toast.success).toHaveBeenCalled())
    expect(toast.warning).not.toHaveBeenCalled()
  })

  it('fetches the JSON pack and triggers a blob download named killswitch-<id>-evidence.json', async () => {
    api.list.mockResolvedValue({
      items: [reviewedStopFixture],
      has_more: false,
    })
    api.evidence.mockResolvedValue(evidencePackFixture)

    const createObjectURL = vi.fn(() => 'blob:mock')
    const revokeObjectURL = vi.fn()
    URL.createObjectURL = createObjectURL as never
    URL.revokeObjectURL = revokeObjectURL as never
    let downloadedAs = ''
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(function (this: HTMLAnchorElement) {
        downloadedAs = this.download
      })

    wrap(<KillswitchView />)
    await userEvent.click(
      await screen.findByRole('button', { name: /download evidence pack/i }),
    )

    await waitFor(() => expect(api.evidence).toHaveBeenCalledWith('ks-rev-1'))
    await waitFor(() => expect(click).toHaveBeenCalled())
    expect(downloadedAs).toBe('killswitch-ks-rev-1-evidence.json')
    expect(createObjectURL).toHaveBeenCalledTimes(1)
    await waitFor(() => expect(toast.success).toHaveBeenCalled())
    click.mockRestore()
  })
})

describe('KillswitchView — the guardian rules are Olivares AI Business', () => {
  it('names the edition that holds them to the person who would read them', async () => {
    wrap(<KillswitchView />)

    await screen.findByRole('region', { name: en.banner.noneTitle })
    const note = await screen.findByText(
      /automatic containment by guardian rules is part of olivares ai business/i,
    )
    expect(note.closest('[data-slot="edition-note"]')).not.toBeNull()
    expect(screen.queryByRole('button', { name: /new rule/i })).toBeNull()
  })

  it('says nothing of them to a person without the guardian read grant', async () => {
    authState.can = (p) => p !== 'governance:guardian:read'
    wrap(<KillswitchView />)

    await screen.findByRole('region', { name: en.banner.noneTitle })
    expect(
      screen.queryByText(/automatic containment by guardian rules/i),
    ).toBeNull()
  })

  it('shows the panel a licensed build adds, in place of the line', async () => {
    panels.killswitchPanels = [
      { id: 'guardian-rules', Component: () => <p>licensed guardian panel</p> },
    ]
    wrap(<KillswitchView />)

    expect(
      await screen.findByText('licensed guardian panel'),
    ).toBeInTheDocument()
    expect(
      screen.queryByText(/automatic containment by guardian rules/i),
    ).toBeNull()
  })
})

describe('KillswitchView — RBAC gating', () => {
  it('hides engage, re-enable and evidence without the admin grants', async () => {
    authState.can = (p) => !p.endsWith(':admin')
    api.list.mockResolvedValue({ items: [estateStopFixture], has_more: false })
    api.state.mockResolvedValue(estateStoppedStateFixture)
    wrap(<KillswitchView />)

    // The read view still shows the truth…
    expect(await screen.findByText('ALL AGENTS STOPPED')).toBeInTheDocument()
    // …but offers no privileged action the backend would 403.
    expect(
      screen.queryByRole('button', { name: /stop all agents/i }),
    ).toBeNull()
    expect(screen.queryByRole('button', { name: /stop one agent/i })).toBeNull()
    expect(screen.queryByRole('button', { name: /re-enable/i })).toBeNull()
    expect(
      screen.queryByRole('button', { name: /download evidence pack/i }),
    ).toBeNull()
  })
})
