// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useClientSettings } from '@/features/settings/preferences'
import { toast } from '@/components/ui/toaster'
import type { RunDTO } from '@/lib/api/sessions/types'

const auth = vi.hoisted(() => ({ tenant: 't1' as string | null }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: auth.tenant, can: () => true }),
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock('./live-console', () => ({ LiveConsole: () => <div>live</div> }))
vi.mock('./governance-panel', () => ({ GovernancePanel: () => <div>gov</div> }))

const httpPost = vi.hoisted(() => vi.fn())
vi.mock('@/lib/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/client')>()
  return { ...actual, http: { ...actual.http, post: httpPost } }
})

const api = vi.hoisted(() => ({
  getRun: vi.fn(),
  cleanup: vi.fn(),
  deleteRun: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, agentOpsApi: { ...(real.agentOpsApi as object), ...api } }
})

import { RunDetailSheet } from './run-detail'

const unnamed: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: false,
  reads_agent_transcripts: false,
  run_ref: 'run-anon',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: false,
  critical: false,
}

function wrap(run: RunDTO, onClose: () => void = () => undefined) {
  api.getRun.mockResolvedValue(run)
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <RunDetailSheet runRef={run.run_ref} onClose={onClose} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  auth.tenant = 't1'
  vi.clearAllMocks()
  localStorage.clear()
  httpPost.mockResolvedValue({ run_ref: 'run-anon', state: 'stopped' })
  useClientSettings.setState({
    confirmStop: true,
    clock: '24',
    startPage: 'home',
  })
})

async function clickStop() {
  const user = userEvent.setup()
  const button = await screen.findByRole('button', { name: /^Stop$/ })
  await user.click(button)
  return user
}

it('withholds Start again for a host isolation refusal in the legacy run sheet', async () => {
  wrap({
    ...unnamed,
    state: 'failed',
    reason:
      'the session was not started because its network boundary could not be set up: the host or container must allow unprivileged user and network namespaces and Landlock: operation not permitted',
  })
  await screen.findByText('Failed')
  expect(
    screen.queryByRole('button', { name: 'Start again' }),
  ).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Clean up' })).toBeInTheDocument()
})

describe('Stop asks when confirm-before-stop is on', () => {
  it('sends no stop when the operator cancels', async () => {
    wrap(unnamed)
    const user = await clickStop()
    expect(
      await screen.findByRole('heading', { name: /end this session/i }),
    ).toBeInTheDocument()
    expect(httpPost).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(httpPost).not.toHaveBeenCalled()
  })

  it('sends exactly one stop when the operator confirms', async () => {
    wrap(unnamed)
    const user = await clickStop()
    await user.click(screen.getByRole('button', { name: 'End the session' }))
    const stops = httpPost.mock.calls.filter((call) =>
      String(call[0]).endsWith('/stop'),
    )
    expect(stops).toHaveLength(1)
    expect(String(stops[0]?.[0])).toContain('run-anon')
  })

  it('stops at once when confirm-before-stop is off', async () => {
    useClientSettings.setState({ confirmStop: false })
    wrap(unnamed)
    await clickStop()
    expect(
      screen.queryByRole('heading', { name: /end this session/i }),
    ).not.toBeInTheDocument()
    const stops = httpPost.mock.calls.filter((call) =>
      String(call[0]).endsWith('/stop'),
    )
    expect(stops).toHaveLength(1)
  })
})

// A STOP PAUSED OFFLINE ENDS THE SESSION IN THE TENANT IT WAS PRESSED IN: the tenant
// travels in the mutation's variables, not in the render closure react-query refreshes.
it('keeps the tenant a paused Stop was pressed in across a tenant switch', async () => {
  useClientSettings.setState({ confirmStop: false })
  api.getRun.mockResolvedValue(unnamed)
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const tree = () => (
    <QueryClientProvider client={qc}>
      <RunDetailSheet runRef={unnamed.run_ref} onClose={() => undefined} />
    </QueryClientProvider>
  )
  const view = render(tree())
  const button = await screen.findByRole('button', { name: /^Stop$/ })
  onlineManager.setOnline(false)
  try {
    await userEvent.setup().click(button)
    const stops = () =>
      httpPost.mock.calls.filter((call) => String(call[0]).endsWith('/stop'))
    expect(stops()).toHaveLength(0)

    auth.tenant = 't2'
    view.rerender(tree())
    act(() => onlineManager.setOnline(true))

    await waitFor(() => expect(stops()).toHaveLength(1))
    expect(stops()[0]?.[2]).toEqual({ tenant: 't1' })
  } finally {
    onlineManager.setOnline(true)
  }
})

// MC (Root 2026-10-02, F1's 09 defect): the run's work stamp is permanent, its lease is
// not. After the peer work item is submitted the lease is released, the engine applies
// ordinary control and refuses a stale fence: Stop goes without one. While the lease is
// active, Stop is the fenced control and carries the exact fence.
describe('Stop on a work-bound run follows the current lease', () => {
  const bound: RunDTO = {
    ...unnamed,
    work_item_id: 'work-a',
    work_lease_fence: 7,
    work_owner_epoch: 2,
    work_dispatch_key: 'dispatch-a',
  }
  const stopBody = () => {
    const stops = httpPost.mock.calls.filter((call) =>
      String(call[0]).endsWith('/stop'),
    )
    expect(stops).toHaveLength(1)
    expect(String(stops[0]?.[0])).toBe('/v1/m/sessions/runs/run-anon/stop')
    return stops[0]?.[1]
  }

  it('after submit, Stop carries no fence and succeeds', async () => {
    useClientSettings.setState({ confirmStop: false })
    wrap({ ...bound, work_lease_state: 'ended' })
    await clickStop()
    await waitFor(() => expect(stopBody()).toBeUndefined())
    expect(api.getRun).toHaveBeenCalledWith('run-anon', { tenant: 't1' })
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('during an active lease, Stop carries the exact fence', async () => {
    useClientSettings.setState({ confirmStop: false })
    wrap({ ...bound, work_lease_state: 'active' })
    await clickStop()
    await waitFor(() => expect(stopBody()).toEqual({ work_lease_fence: 7 }))
  })
})

describe('RunDetailSheet — what the run is called', () => {
  it('does not name a run by its raw reference', async () => {
    wrap(unnamed)
    expect(await screen.findByText('Untitled session')).toBeInTheDocument()
    expect(screen.getByText('run-anon')).toBeInTheDocument()
    expect(screen.getByText('Untitled session').className).not.toMatch(
      /font-mono/,
    )
  })

  it('paints the operator-given name when one exists', async () => {
    wrap({ ...unnamed, name: 'nightly-indexer' })
    expect(await screen.findByText('nightly-indexer')).toBeInTheDocument()
    expect(screen.queryByText('Untitled session')).toBeNull()
  })
})

// MC: a Grok Build or OpenCode run says its own MCP servers are not governed.
describe('RunDetailSheet — the engine warning for a tool whose own MCP servers are not governed', () => {
  const sentence =
    "MCP servers configured in this tool's own settings are not governed by Olivares."
  it('shows the sentence as-is when the run carries it', async () => {
    wrap({
      ...unnamed,
      provider_driver: 'grok',
      mcp_governance_warning: sentence,
    })
    expect(await screen.findByText(sentence)).toHaveAttribute('role', 'note')
  })
  it('shows nothing when the run does not', async () => {
    wrap({ ...unnamed, provider_driver: 'claude' })
    await screen.findAllByRole('button', { name: /^Stop$/ })
    expect(screen.queryByText(/not governed by Olivares/)).toBeNull()
  })
})

// A run whose launcher was granted a secret says it is not in the session.
describe('RunDetailSheet: the engine sentence for a granted secret that is not delivered', () => {
  const sentence =
    'Granted secrets (env/facturas) are not available in this kind of session, whose requests do not pass through this server: to use them, start a session on a provider your administrators added.'
  it('shows the sentence as-is when the run carries it', async () => {
    wrap({ ...unnamed, secret_grant_notice: sentence })
    expect(await screen.findByText(sentence)).toHaveAttribute('role', 'note')
  })
  it('shows nothing when the run does not', async () => {
    wrap({ ...unnamed })
    await screen.findAllByRole('button', { name: /^Stop$/ })
    expect(screen.queryByText(/granted to the person/)).toBeNull()
  })
})

describe('RunDetailSheet — Delete', () => {
  it('retries a failed delete without a second clean up', async () => {
    // A stopped run is cleaned up before it is deleted. When the clean up went through
    // and the delete did not, a retry must not clean up again: the engine refuses a
    // second clean up of a released run (state=cleaned), and Delete never reaches it.
    api.cleanup.mockResolvedValue({ run_ref: 'run-anon', state: 'cleaned' })
    api.deleteRun
      .mockRejectedValueOnce(new Error('lost answer'))
      .mockResolvedValueOnce(undefined)
    const onClose = vi.fn()
    wrap({ ...unnamed, state: 'stopped' }, onClose)
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Delete' }))
    const dialog = within(await screen.findByRole('dialog'))
    await user.click(dialog.getByRole('button', { name: 'Delete' }))
    // The failure is said, and the dialog stays open for the retry.
    await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(1))
    expect(api.cleanup).toHaveBeenCalledTimes(1)
    expect(api.cleanup.mock.invocationCallOrder[0]).toBeLessThan(
      api.deleteRun.mock.invocationCallOrder[0],
    )
    expect(onClose).not.toHaveBeenCalled()
    const confirm = dialog.getByRole('button', { name: 'Delete' })
    await waitFor(() => expect(confirm).toBeEnabled())
    await user.click(confirm)
    await waitFor(() => expect(api.deleteRun).toHaveBeenCalledTimes(2))
    expect(api.cleanup).toHaveBeenCalledTimes(1)
    // Deleted, the sheet closes: the run it showed is gone.
    await waitFor(() => expect(onClose).toHaveBeenCalled())
  })
})
