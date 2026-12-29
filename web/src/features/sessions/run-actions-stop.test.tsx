// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// STOP ASKS FIRST IN EVERY FORM: the session sheet's icon and the session card's
// labelled button read the same setting (the thread's menu: thread-header.test.tsx). The card's Stop used to stop at once, so "Full
// controls" stopped a session the header would have asked about.
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
  useQuery,
} from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const auth = vi.hoisted(() => ({ tenant: 't1' as string | null }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: auth.tenant, can: () => true }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: { stop: vi.fn(), resume: vi.fn() },
}))
vi.mock('@/features/agentops/turn-interrupt', () => ({
  useTurnInterrupt: () => ({
    offered: false,
    allowed: false,
    pending: false,
    fenceUnavailable: false,
    interrupt: vi.fn(),
  }),
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

import { TooltipProvider } from '@/components/ui/tooltip'
import { agentOpsApi } from '@/lib/api/sessions/api'
import type { RunDTO } from '@/lib/api/sessions/types'
import { useClientSettings } from '@/features/settings/preferences'
import type { Capability } from './provenance'
import { governanceKeys } from '@/features/governance/api'
import { RunActions } from './run-actions'

const caps: Capability[] = [{ id: 'stop', available: true }]
const running = {
  run_ref: 'run_1',
  state: 'running',
  transport: 'stream-json',
} as unknown as RunDTO

function actions(compact: boolean, offered = caps) {
  return (
    <TooltipProvider>
      <RunActions
        run={running}
        caps={offered}
        compact={compact}
        onClose={vi.fn()}
      />
    </TooltipProvider>
  )
}

function show(compact: boolean) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return {
    ...render(
      <QueryClientProvider client={qc}>{actions(compact)}</QueryClientProvider>,
    ),
    qc,
  }
}

function PendingQueue() {
  const query = useQuery({
    queryKey: governanceKeys.approvals('t1', { status: 'pending' }),
    queryFn: async () => ({ items: [] }),
    staleTime: Infinity,
  })
  return (
    <output aria-label="Pending approvals">{query.data?.items.length}</output>
  )
}

beforeEach(() => {
  auth.tenant = 't1'
  vi.clearAllMocks()
  vi.mocked(agentOpsApi.stop).mockResolvedValue({} as never)
  useClientSettings.setState({ confirmStop: true })
})

describe.each([
  ['the session sheet (icon)', true],
  ['the session card (labelled button)', false],
])('Stop in %s', (_form, compact) => {
  it('asks first, and stops only on the confirmation', async () => {
    const user = userEvent.setup()
    show(compact)
    await user.click(
      screen.getByRole('button', {
        name: 'End session',
      }),
    )
    expect(agentOpsApi.stop).not.toHaveBeenCalled()
    const dialog = within(await screen.findByRole('dialog'))
    await user.click(dialog.getByRole('button', { name: 'End the session' }))
    await waitFor(() =>
      expect(agentOpsApi.stop).toHaveBeenCalledWith('run_1', undefined, {
        tenant: 't1',
      }),
    )
  })

  it('refreshes pending approvals as soon as Stop succeeds', async () => {
    const user = userEvent.setup()
    useClientSettings.setState({ confirmStop: false })
    const { qc } = show(compact)
    const key = governanceKeys.approvals('t1', { status: 'pending' })
    qc.setQueryData(key, { items: [{ id: 'pending' }] })
    render(
      <QueryClientProvider client={qc}>
        <PendingQueue />
      </QueryClientProvider>,
    )
    expect(screen.getByLabelText('Pending approvals')).toHaveTextContent('1')
    await user.click(
      screen.getByRole('button', {
        name: 'End session',
      }),
    )
    await waitFor(() =>
      expect(screen.getByLabelText('Pending approvals')).toHaveTextContent('0'),
    )
  })

  it('stops at once when the person turned the question off', async () => {
    const user = userEvent.setup()
    useClientSettings.setState({ confirmStop: false })
    show(compact)
    await user.click(
      screen.getByRole('button', {
        name: 'End session',
      }),
    )
    await waitFor(() =>
      expect(agentOpsApi.stop).toHaveBeenCalledWith('run_1', undefined, {
        tenant: 't1',
      }),
    )
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('drops a question whose session stopped meanwhile, so it does not come back', async () => {
    const user = userEvent.setup()
    const { rerender } = show(compact)
    await user.click(
      screen.getByRole('button', {
        name: 'End session',
      }),
    )
    expect(await screen.findByRole('dialog')).toBeInTheDocument()
    const qc = new QueryClient()
    // The session ended elsewhere: Stop is no longer offered.
    rerender(
      <QueryClientProvider client={qc}>
        {actions(compact, [])}
      </QueryClientProvider>,
    )
    // It runs again: Stop is offered again, and nobody asked.
    rerender(
      <QueryClientProvider client={qc}>{actions(compact)}</QueryClientProvider>,
    )
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(agentOpsApi.stop).not.toHaveBeenCalled()
  })
})

// A STOP PAUSED OFFLINE ENDS THE SESSION IN THE TENANT IT WAS CONFIRMED IN. react-query
// starts a paused mutation only when the network is back, with the newest render's
// closure: the tenant travels in the mutation's variables, so a switch in between
// does not send the stop to the tenant switched to.
it('keeps the tenant a paused Stop was confirmed in across a tenant switch', async () => {
  const user = userEvent.setup()
  const { rerender, qc } = show(false)
  onlineManager.setOnline(false)
  try {
    await user.click(screen.getByRole('button', { name: 'End session' }))
    const dialog = within(await screen.findByRole('dialog'))
    await user.click(dialog.getByRole('button', { name: 'End the session' }))
    expect(agentOpsApi.stop).not.toHaveBeenCalled()

    auth.tenant = 't2'
    rerender(
      <QueryClientProvider client={qc}>{actions(false)}</QueryClientProvider>,
    )
    act(() => onlineManager.setOnline(true))

    await waitFor(() =>
      expect(agentOpsApi.stop).toHaveBeenCalledWith('run_1', undefined, {
        tenant: 't1',
      }),
    )
    expect(agentOpsApi.stop).toHaveBeenCalledTimes(1)
  } finally {
    onlineManager.setOnline(true)
  }
})

// THE SETTING NAMES THE BUTTON IT GUARDS, in that button's words, in every language: its
// hint said Stop while Stop came to mean the turn and End session the session.
describe('the setting that asks before ending a session', () => {
  const sessions = import.meta.glob<{ card: { actions: { end: string } } }>(
    './i18n/*.json',
    { eager: true, import: 'default' },
  )
  const settings = import.meta.glob<{ general: { confirmStopHint: string } }>(
    '@/lib/i18n/locales/*/settings.json',
    { eager: true, import: 'default' },
  )
  const buttons = Object.entries(sessions).map(
    ([path, bundle]): [string, string] => [
      /(\w+)\.json$/.exec(path)![1],
      bundle.card.actions.end,
    ],
  )

  it.each(buttons)('names the End session button, in %s', (lng, end) => {
    const [, bundle] = Object.entries(settings).find(([path]) =>
      path.endsWith(`/${lng}/settings.json`),
    )!
    expect(bundle.general.confirmStopHint).toContain(end)
  })
})
