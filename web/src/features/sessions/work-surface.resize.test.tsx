// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { usePreferencesStore } from '@/stores/preferences'
import { renderIntel } from '@/test/intel'
import { usePaneWidthsStore } from '@/stores/pane-widths'
import { stubViewportWidth } from '@/test/viewport'
import { mergeSessions } from './provenance'
import type { RunDTO } from '@/lib/api/sessions/types'
import type { LiveDTO } from './types'
import type { SessionResolution } from './use-session-resolution'
import { WorkSurface } from './work-surface'
import './i18n'
import '@/features/agentops/i18n'

const auth = vi.hoisted(() => ({
  activeTenant: 'tnt-demo' as string | null,
  can: (_: string): boolean => true,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))

const api = vi.hoisted(() => ({ timelineById: vi.fn(), timeline: vi.fn() }))
vi.mock('./api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./api')>()),
  sessionsApi: api,
}))

function live(over: Partial<LiveDTO> = {}): LiveDTO {
  return {
    session_ref: 'sess-a',
    live_ref: 'lr-a',
    attribution: 'managed',
    cc_state: 'active',
    input_tokens: 0,
    output_tokens: 0,
    cost_micro_usd: 0,
    event_count: 0,
    tool_call_count: 0,
    first_event_at: '2026-09-18T09:00:00Z',
    last_event_at: '2026-09-18T09:00:10Z',
    duration_seconds: 10,
    ...over,
  }
}
const RUN: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: true,
  reads_agent_transcripts: true,
  run_ref: 'run-a',
  name: 'nightly',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: true,
  critical: false,
  provider_driver: 'claude',
  provider_profile_ref: 'ppf_team',
  live_ref: 'lr-a',
}
const RUN_B: RunDTO = {
  ...RUN,
  run_ref: 'run-b',
  name: 'review',
  live_ref: 'lr-b',
}
const sessions = mergeSessions(
  [live(), live({ session_ref: 'sess-b', live_ref: 'lr-b' })],
  [RUN, RUN_B],
)
const sessionA = sessions.find((s) => s.live?.live_ref === 'lr-a')!
const sessionB = sessions.find((s) => s.live?.live_ref === 'lr-b')!
const resolution: SessionResolution = {
  target: { liveRef: 'lr-a' },
  session: sessionA,
  live: live(),
  runs: [RUN],
  related: [],
  streamStatus: 'open',
  operateUnknown: false,
  observeUnknown: false,
  loading: false,
  grants: { liveRead: true, runRead: true, runWrite: true, runAdmin: false },
}
const besideResolution: SessionResolution = {
  ...resolution,
  target: { liveRef: 'lr-b' },
  session: sessionB,
  live: live({ session_ref: 'sess-b', live_ref: 'lr-b' }),
  runs: [RUN_B],
}

// jsdom has no layout: every pane is 360 px wide.
let paneWidth = 360
// Finished sessions are hidden by default (V12, Show finished): these cases read rows of
// every state, so they start with them shown.
beforeEach(() => usePreferencesStore.setState({ finishedShown: true }))

beforeEach(() => {
  vi.clearAllMocks()
  window.localStorage.clear()
  paneWidth = 360
  api.timelineById.mockResolvedValue({ items: [], has_more: false, cursor: '' })
  usePaneWidthsStore.setState({
    owner: null,
    loaded: false,
    widths: {},
    touched: new Set(),
    persist: null,
  })
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(
    () => ({ width: paneWidth }) as DOMRect,
  )
})
const realMatchMedia = window.matchMedia
afterEach(() => {
  vi.restoreAllMocks()
  Object.defineProperty(window, 'matchMedia', {
    value: realMatchMedia,
    configurable: true,
    writable: true,
  })
})

function renderSurface(over: Partial<Parameters<typeof WorkSurface>[0]> = {}) {
  return renderIntel(
    <WorkSurface
      sessions={sessions}
      loading={false}
      address={{ address: sessionA.key, pane: 'rail', evidence: 'checks' }}
      resolution={resolution}
      pinned={new Set()}
      onTogglePin={vi.fn()}
      onOpen={vi.fn()}
      onPane={vi.fn()}
      onEvidence={vi.fn()}
      onOpenDetail={vi.fn()}
      {...over}
    />,
  )
}
const split = {
  address: {
    address: sessionA.key,
    beside: sessionB.key,
    pane: 'narrative' as const,
    evidence: 'checks' as const,
  },
  besideResolution,
}
const surfaceGrid = () =>
  document.querySelector('[data-context]') as HTMLElement
const threadsGrid = () =>
  document.getElementById('work-pane-narrative')!.parentElement as HTMLElement
const stored = () => usePaneWidthsStore.getState().widths

describe('WorkSurface resizing', () => {
  it('keeps the stylesheet widths until a person stores one', async () => {
    renderSurface({
      address: { address: sessionA.key, pane: 'context', evidence: 'checks' },
    })
    await screen.findByTestId('session-context')
    expect(surfaceGrid().style.getPropertyValue('--list-w')).toBe('')
    expect(surfaceGrid().style.getPropertyValue('--ctx-w')).toBe('')
  })

  it('applies the stored widths of the list and the context pane', async () => {
    usePaneWidthsStore.setState({
      widths: { 'sessions-list': 420, 'sessions-context': 360 },
    })
    renderSurface({
      address: { address: sessionA.key, pane: 'context', evidence: 'checks' },
    })
    await screen.findByTestId('session-context')
    expect(surfaceGrid().style.getPropertyValue('--list-w')).toBe('420px')
    expect(surfaceGrid().style.getPropertyValue('--ctx-w')).toBe('360px')
  })

  it('applies the stored width of the second thread', async () => {
    usePaneWidthsStore.setState({ widths: { 'sessions-beside': 640 } })
    renderSurface(split)
    await screen.findByRole('region', { name: 'Session beside' })
    expect(threadsGrid().style.getPropertyValue('--beside-w')).toBe('640px')
  })

  it('never lets a stored width take more than 35% of the surface from the thread', async () => {
    stubViewportWidth(1440)
    renderSurface({
      address: { address: sessionA.key, pane: 'context', evidence: 'checks' },
    })
    await screen.findByTestId('session-context')
    const templates = () =>
      surfaceGrid()
        .className.split(/\s+/)
        .filter((c) => c.includes('grid-cols-'))
    // ONE column template at a time: a second, media-prefixed one outranks the first in the
    // stylesheet and wraps Details under the thread (measured at 1440 px). The list is the one
    // sidebar, not a column of this grid, so the grid holds the thread and Details only.
    expect(templates()).toEqual([
      'grid-cols-[minmax(0,1fr)_min(var(--ctx-w),35%)]',
    ])
  })

  it('keeps the thread full width at 1024 px while Details is a sheet', async () => {
    stubViewportWidth(1024)
    renderSurface({
      address: { address: sessionA.key, pane: 'narrative', evidence: 'checks' },
    })
    await screen.findByTestId('session-narrative')
    expect(
      surfaceGrid()
        .className.split(/\s+/)
        .filter((c) => c.includes('grid-cols-')),
    ).toEqual(['grid-cols-1'])
  })

  it('gives the one sidebar no width handle: the list is not a resizable column', async () => {
    renderSurface(split)
    await screen.findByRole('region', { name: 'Session beside' })
    expect(
      screen.queryByRole('separator', { name: 'Resize the session list' }),
    ).toBeNull()
    expect(stored()['sessions-list']).toBeUndefined()
  })

  it('widens the details pane with the arrow that moves its left edge outward', async () => {
    const user = userEvent.setup()
    stubViewportWidth(1440)
    renderSurface({
      address: { address: sessionA.key, pane: 'context', evidence: 'checks' },
    })
    const handle = await screen.findByRole('separator', {
      name: 'Resize the details pane',
    })
    handle.focus()
    await user.keyboard('{ArrowLeft}')
    expect(stored()['sessions-context']).toBe(376)
    expect(surfaceGrid().style.getPropertyValue('--ctx-w')).toBe('376px')
  })

  it('offers the details handle only while the pane is open beside the thread', async () => {
    stubViewportWidth(1440)
    renderSurface({
      address: { address: sessionA.key, pane: 'context', evidence: 'checks' },
    })
    expect(
      await screen.findByRole('separator', { name: 'Resize the details pane' }),
    ).toBeInTheDocument()
    await userEvent.click(screen.getByTestId('context-toggle'))
    expect(
      screen.queryByRole('separator', { name: 'Resize the details pane' }),
    ).toBeNull()
  })

  it('has no details handle below 1120 px, where Details is a sheet', async () => {
    stubViewportWidth(1119)
    renderSurface({
      address: { address: sessionA.key, pane: 'context', evidence: 'checks' },
    })
    await screen.findByTestId('session-narrative')
    expect(
      screen.queryByRole('separator', { name: 'Resize the details pane' }),
    ).toBeNull()
  })

  it('keeps the thread handle off a phone, where each pane is a screen of its own', async () => {
    renderSurface(split)
    const beside = await screen.findByRole('separator', {
      name: 'Resize the session beside',
    })
    expect(beside.className).toContain('max-[1279px]:hidden')
  })

  it('offers the divider between two threads only when two are open', async () => {
    renderSurface()
    await screen.findByTestId('work-rail')
    expect(
      screen.queryByRole('separator', { name: 'Resize the session beside' }),
    ).toBeNull()
  })

  it('resizes the second thread from the keyboard', async () => {
    const user = userEvent.setup()
    renderSurface(split)
    const handle = await screen.findByRole('separator', {
      name: 'Resize the session beside',
    })
    handle.focus()
    await user.keyboard('{ArrowLeft}')
    expect(stored()['sessions-beside']).toBe(376)
    expect(threadsGrid().style.getPropertyValue('--beside-w')).toBe('376px')
  })
})
