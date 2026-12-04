// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A pin or unpin paused offline and resumed after a tenant switch must still go
// out under the tenant it was asked in. The client pins the active tenant when
// the request STARTS, so the tenant has to travel with the mutation's
// variables. The lists it re-reads are that tenant's too: the toggle changes A's
// pins, so A's cache is the one to drop. So is the Undo it offers: its safety
// read, its restore and its refresh all stay in A.
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query'
import { act, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { LiveDTO } from './types'
import type { RunDTO } from '@/lib/api/sessions/types'
import { toast } from '@/components/ui/toaster'
import { mergeSessions } from './provenance'
import { addressOf } from './session-address'
import { useSessionPins } from './use-session-pins'
import { sessionsKeys } from './api'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import './i18n'

const liveApi = vi.hoisted(() => ({
  pinLive: vi.fn(),
  unpinLive: vi.fn(),
  liveOne: vi.fn(),
}))
vi.mock('./api', async (original) => ({
  ...(await original<typeof import('./api')>()),
  sessionsApi: liveApi,
}))
const runApi = vi.hoisted(() => ({
  pin: vi.fn(),
  unpin: vi.fn(),
  getRun: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', async (original) => ({
  ...(await original<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: runApi,
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))
let activeTenant: string | null = 't-1'
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant,
    principal: { kind: 'user', user_id: 'u-1' },
  }),
}))

function observedRow(over: Partial<LiveDTO> = {}): LiveDTO {
  return {
    session_ref: 'obs-1',
    cc_state: 'active',
    input_tokens: 0,
    output_tokens: 0,
    cost_micro_usd: 0,
    event_count: 0,
    tool_call_count: 0,
    first_event_at: '2026-10-14T10:00:00Z',
    last_event_at: '2026-10-14T10:00:00Z',
    duration_seconds: 0,
    live_ref: 'lr-obs-1',
    attribution: 'observed',
    ...over,
  }
}

let client: QueryClient
const wrapper = ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={client}>{children}</QueryClientProvider>
)

beforeEach(() => {
  vi.clearAllMocks()
  activeTenant = 't-1'
  onlineManager.setOnline(true)
  client = new QueryClient({ defaultOptions: { mutations: { retry: false } } })
  liveApi.pinLive.mockResolvedValue({ live_ref: 'lr-obs-1', pinned: true })
  liveApi.unpinLive.mockResolvedValue({ live_ref: 'lr-obs-1', pinned: false })
  runApi.pin.mockResolvedValue({ run_ref: 'run-1', pinned: true })
  runApi.unpin.mockResolvedValue({ run_ref: 'run-1', pinned: false })
  runApi.getRun.mockResolvedValue(pinnedRun({ pinned: false }))
})

function pinnedRun(over: Partial<RunDTO> = {}): RunDTO {
  return {
    process_state: 'running',
    peers: [],
    reads_conversation: false,
    reads_agent_transcripts: false,
    run_ref: 'run-1',
    name: 'nightly',
    transport: 'stream-json',
    permission_mode: 'default',
    isolation: 'native',
    state: 'running',
    last_event_seq: 0,
    pep_provisioned: true,
    record_io: false,
    critical: false,
    claude_session_id: 'sid-x',
    pinned: true,
    pinned_at: '2026-10-14T10:00:01Z',
    ...over,
  }
}

/** The toggle re-read A's lists, and none of B's (client.invalidateQueries is spied). */
async function expectRereadOnlyIn(asked: string, switchedTo: string) {
  const invalidate = client.invalidateQueries
  await waitFor(() => {
    expect(invalidate).toHaveBeenCalledWith({
      queryKey: agentOpsKeys.all(asked),
    })
    expect(invalidate).toHaveBeenCalledWith({
      queryKey: sessionsKeys.all(asked),
    })
  })
  expect(invalidate).not.toHaveBeenCalledWith({
    queryKey: agentOpsKeys.all(switchedTo),
  })
  expect(invalidate).not.toHaveBeenCalledWith({
    queryKey: sessionsKeys.all(switchedTo),
  })
}

describe('a paused pin toggle', () => {
  it('unpins in the tenant that started it after a tenant switch', async () => {
    const sessions = mergeSessions(
      [observedRow({ pinned: true, pinned_at: '2026-10-14T10:00:01Z' })],
      [],
    )
    vi.spyOn(client, 'invalidateQueries')
    const { result, rerender } = renderHook(
      () => useSessionPins(sessions, false),
      { wrapper },
    )

    onlineManager.setOnline(false)
    act(() => result.current.toggle('live:lr-obs-1'))
    expect(liveApi.unpinLive).not.toHaveBeenCalled()

    activeTenant = 't-2'
    rerender()
    act(() => onlineManager.setOnline(true))

    await waitFor(() =>
      expect(liveApi.unpinLive).toHaveBeenCalledWith('lr-obs-1', {
        tenant: 't-1',
      }),
    )
    await expectRereadOnlyIn('t-1', 't-2')
  })

  it('pins in the tenant that started it after a tenant switch', async () => {
    const sessions = mergeSessions([observedRow()], [])
    vi.spyOn(client, 'invalidateQueries')
    const { result, rerender } = renderHook(
      () => useSessionPins(sessions, false),
      { wrapper },
    )

    onlineManager.setOnline(false)
    act(() => result.current.toggle('live:lr-obs-1'))
    expect(liveApi.pinLive).not.toHaveBeenCalled()

    activeTenant = 't-2'
    rerender()
    act(() => onlineManager.setOnline(true))

    await waitFor(() =>
      expect(liveApi.pinLive).toHaveBeenCalledWith('lr-obs-1', {
        tenant: 't-1',
      }),
    )
    await expectRereadOnlyIn('t-1', 't-2')
  })

  it('undoes a resumed unpin in its own tenant, safety read too', async () => {
    const sessions = mergeSessions([], [pinnedRun()])
    vi.spyOn(client, 'invalidateQueries')
    const { result, rerender } = renderHook(
      () => useSessionPins(sessions, false),
      { wrapper },
    )

    onlineManager.setOnline(false)
    act(() => result.current.toggle(addressOf(sessions[0])))
    expect(runApi.unpin).not.toHaveBeenCalled()

    activeTenant = 't-2'
    rerender()
    act(() => onlineManager.setOnline(true))

    await waitFor(() =>
      expect(runApi.unpin).toHaveBeenCalledWith('run-1', { tenant: 't-1' }),
    )
    await waitFor(() => expect(toast.success).toHaveBeenCalled())
    // The notice's own Undo button, as the person clicks it.
    const offered = vi.mocked(toast.success).mock.calls.at(-1)?.[1]
    const notice = offered as unknown as { action: { onClick: () => void } }
    act(() => notice.action.onClick())

    await waitFor(() =>
      expect(runApi.pin).toHaveBeenCalledWith('run-1', { tenant: 't-1' }),
    )
    expect(runApi.getRun).toHaveBeenCalledWith('run-1', { tenant: 't-1' })
    expect(runApi.getRun).not.toHaveBeenCalledWith('run-1', { tenant: 't-2' })
    await waitFor(() =>
      expect(vi.mocked(client.invalidateQueries).mock.calls.length).toBe(4),
    )
    await expectRereadOnlyIn('t-1', 't-2')
  })
})
