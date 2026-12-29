// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { preferenceStorage } from '@/lib/preference-storage'
import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
  useSearch,
} from '@tanstack/react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'
import { stubViewportWidth } from '@/test/viewport'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { mergeSessions } from './provenance'
import { decodeShow } from './session-address'
import type { RunDTO } from '@/lib/api/sessions/types'
import type { LiveDTO } from './types'
import type { SessionResolution } from './use-session-resolution'
import { useTerminalDrawer } from './terminal-drawer'
import { resetTerminalGroups } from './terminal-store'
import { useObjectActionsStore } from '@/stores/object-actions'
import { WorkSurface } from './work-surface'
import { KEYBINDINGS } from '@/lib/keybindings/table'
import { usePreferencesStore } from '@/stores/preferences'
import i18n from '@/lib/i18n'
import './i18n'
import '@/features/agentops/i18n'

const auth = vi.hoisted(() => ({
  activeTenant: 'tnt-demo' as string | null,
  principal: { kind: 'user', user_id: 'u-lena' } as {
    kind: string
    user_id: string
  } | null,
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
    attribution: 'observed',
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

const sessions = mergeSessions(
  [live(), live({ session_ref: 'sess-b', live_ref: 'lr-b' })],
  [],
)

const resolution: SessionResolution = {
  target: { liveRef: 'lr-a' },
  session: sessions[0],
  live: live(),
  runs: [],
  related: [],
  streamStatus: 'open',
  operateUnknown: false,
  observeUnknown: false,
  loading: false,
  grants: { liveRead: true, runRead: true, runWrite: true, runAdmin: false },
}

// Finished sessions are hidden by default (V12, Show finished): these cases read rows of
// every state, so they start with them shown.
beforeEach(() => usePreferencesStore.setState({ finishedShown: true }))

beforeEach(() => {
  vi.clearAllMocks()
  preferenceStorage.clear()
  api.timelineById.mockResolvedValue({ items: [], has_more: false, cursor: '' })
})

function renderSurface(over: Partial<Parameters<typeof WorkSurface>[0]> = {}) {
  const onPane = vi.fn()
  const onOpen = vi.fn()
  const rendered = renderIntel(
    <WorkSurface
      sessions={sessions}
      loading={false}
      address={{ address: 'live:lr-a', pane: 'narrative', evidence: 'checks' }}
      resolution={resolution}
      pinned={new Set()}
      onTogglePin={vi.fn()}
      onOpen={onOpen}
      onPane={onPane}
      onEvidence={vi.fn()}
      onOpenDetail={vi.fn()}
      {...over}
    />,
  )
  return { onPane, onOpen, unmount: rendered.unmount }
}

function renderList(over: Partial<Parameters<typeof WorkSurface>[0]> = {}) {
  return renderSurface({
    address: { address: 'live:lr-a', pane: 'rail', evidence: 'checks' },
    ...over,
  })
}

/** The surface rendered once, then again with other props, as a navigation does. */
function renderIntelSurface(first: Partial<Parameters<typeof WorkSurface>[0]>) {
  const base: Parameters<typeof WorkSurface>[0] = {
    sessions,
    loading: false,
    address: { address: 'live:lr-a', pane: 'narrative', evidence: 'checks' },
    resolution,
    pinned: new Set(),
    onTogglePin: vi.fn(),
    onOpen: vi.fn(),
    onPane: vi.fn(),
    onEvidence: vi.fn(),
    onOpenDetail: vi.fn(),
  }
  const rendered = renderIntel(<WorkSurface {...base} {...first} />)
  return {
    rerender: (next: Partial<Parameters<typeof WorkSurface>[0]>) =>
      rendered.rerender(<WorkSurface {...base} {...next} />),
  }
}

const realMatchMedia = window.matchMedia
afterEach(() => {
  Object.defineProperty(window, 'matchMedia', {
    value: realMatchMedia,
    configurable: true,
    writable: true,
  })
})

const pane = (id: string) => document.getElementById(`work-pane-${id}`)

// Two managed conversations, each with its own run, so each column mounts a real composer.
const managedA = live({ attribution: 'managed' })
const managedB = live({
  session_ref: 'sess-b',
  live_ref: 'lr-b',
  attribution: 'managed',
})
const RUN_B: RunDTO = {
  ...RUN,
  run_ref: 'run-b',
  name: 'review',
  live_ref: 'lr-b',
}
const paired = mergeSessions([managedA, managedB], [RUN, RUN_B])
const pairedA = paired.find((s) => s.live?.live_ref === 'lr-a')!
const pairedB = paired.find((s) => s.live?.live_ref === 'lr-b')!

function renderSplit(over: Partial<Parameters<typeof WorkSurface>[0]> = {}) {
  return renderSurface({
    sessions: paired,
    address: {
      address: pairedA.key,
      beside: pairedB.key,
      pane: 'narrative',
      evidence: 'checks',
    },
    resolution: {
      ...resolution,
      session: pairedA,
      live: managedA,
      runs: [RUN],
    },
    besideResolution: {
      ...resolution,
      target: { liveRef: 'lr-b' },
      session: pairedB,
      live: managedB,
      runs: [RUN_B],
    },
    ...over,
  })
}
const composerOf = (column: string) =>
  within(screen.getByRole('region', { name: column })).getByTestId(
    'launcher-input',
  ) as HTMLTextAreaElement

describe('WorkSurface', () => {
  it.each(['{Enter}', ' '])(
    'activates a focused Open beside button with %s without opening a primary session',
    async (key) => {
      const onOpenBeside = vi.fn()
      const { onOpen } = renderList({ onOpenBeside })
      screen.getAllByLabelText('Open beside')[0].focus()
      await userEvent.keyboard(key)
      expect(onOpenBeside).toHaveBeenCalledWith(sessions[1])
      expect(onOpen).not.toHaveBeenCalled()
    },
  )

  it('keeps the focused narrative in the URL so narrowing does not hide it', () => {
    const onPane = vi.fn()
    renderSurface({
      address: {
        address: 'live:lr-a',
        beside: 'live:lr-b',
        pane: 'narrative',
        evidence: 'checks',
      },
      besideResolution: {
        ...resolution,
        target: { liveRef: 'lr-b' },
        session: sessions[1],
        live: live({ live_ref: 'lr-b' }),
      },
      onPane,
    })
    screen.getByRole('region', { name: 'Session beside' }).focus()
    expect(onPane).toHaveBeenCalledWith('beside')
  })

  it('names both narratives and moves keyboard focus without sending a turn', async () => {
    const onPane = vi.fn()
    const onCloseBeside = vi.fn()
    renderSurface({
      address: {
        address: 'live:lr-a',
        beside: 'live:lr-b',
        pane: 'narrative',
        evidence: 'checks',
      },
      besideResolution: {
        ...resolution,
        target: { liveRef: 'lr-b' },
        session: sessions[1],
        live: live({ live_ref: 'lr-b' }),
      },
      onCloseBeside,
      onPane,
    })
    const primary = screen.getByRole('region', { name: 'Current session' })
    const beside = screen.getByRole('region', { name: 'Session beside' })
    primary.focus()
    fireEvent.keyDown(primary, {
      key: 'ArrowRight',
      altKey: true,
      shiftKey: true,
    })
    expect(beside).toHaveFocus()
    expect(onPane).toHaveBeenCalledWith('beside')
    fireEvent.keyDown(beside, { key: 'w', altKey: true, shiftKey: true })
    expect(onCloseBeside).toHaveBeenCalledOnce()
  })

  it('keeps the pointer Open beside button out of the listbox tree and the tab order', async () => {
    const onOpenBeside = vi.fn()
    renderList({ onOpenBeside })
    // Only the OTHER row offers it; the selected row is already the primary session.
    const buttons = screen.getAllByLabelText('Open beside')
    expect(buttons).toHaveLength(1)
    // A listbox owns options, so the pointer convenience is not part of its accessible
    // tree and adds no tab stop; the keyboard routes are the command and the palette.
    expect(screen.queryByRole('button', { name: 'Open beside' })).toBeNull()
    expect(buttons[0]).toHaveAttribute('aria-hidden', 'true')
    expect(buttons[0]).toHaveAttribute('tabindex', '-1')
    for (const option of screen.getAllByRole('option'))
      expect(option.querySelector('button')).toBeNull()
    await userEvent.click(buttons[0])
    expect(onOpenBeside).toHaveBeenCalledWith(sessions[1])
  })

  it('opens the focused rail row beside with the declared command, and nothing else', () => {
    const onOpenBeside = vi.fn()
    renderList({ onOpenBeside })
    const [selected, other] = screen.getAllByRole('option')
    other.focus()
    fireEvent.keyDown(other, { key: 'o', altKey: true, shiftKey: true })
    expect(onOpenBeside).toHaveBeenCalledTimes(1)
    expect(onOpenBeside).toHaveBeenCalledWith(sessions[1])
    // The command names a row. With focus on the open session's own row, or outside the
    // rail, it opens nothing: it never picks a session the person did not point at.
    onOpenBeside.mockClear()
    selected.focus()
    fireEvent.keyDown(selected, { key: 'o', altKey: true, shiftKey: true })
    ;(document.activeElement as HTMLElement).blur()
    fireEvent.keyDown(document.body, { key: 'o', altKey: true, shiftKey: true })
    expect(onOpenBeside).not.toHaveBeenCalled()
  })

  it('hops focus and closes from inside a composer without typing into either draft', async () => {
    const user = userEvent.setup()
    const onPane = vi.fn()
    const onCloseBeside = vi.fn()
    renderSplit({ onPane, onCloseBeside })
    const primary = composerOf('Current session')
    const beside = composerOf('Session beside')
    await user.click(primary)
    await user.keyboard('first draft')
    await user.keyboard('{Alt>}{Shift>}{ArrowRight}{/Shift}{/Alt}')
    expect(onPane).toHaveBeenCalledWith('beside')
    expect(beside).toHaveFocus()
    await user.keyboard('second draft')
    expect(primary.value).toBe('first draft')
    expect(beside.value).toBe('second draft')
    await user.keyboard('{Alt>}{Shift>}W{/Shift}{/Alt}')
    expect(onCloseBeside).toHaveBeenCalledOnce()
    expect(beside.value).toBe('second draft')
  })

  it('gives each column its own composer, and only the focused one receives keys', async () => {
    const user = userEvent.setup()
    renderSplit()
    const primary = composerOf('Current session')
    const beside = composerOf('Session beside')
    expect(primary.id).not.toBe(beside.id)
    await user.click(beside)
    await user.keyboard('to the second')
    expect(beside.value).toBe('to the second')
    expect(primary.value).toBe('')
    await user.click(primary)
    await user.keyboard('to the first')
    expect(primary.value).toBe('to the first')
    expect(beside.value).toBe('to the second')
  })

  it('draws no focus ring and no tab target around a single narrative', () => {
    renderSurface({
      address: { address: 'live:lr-a', pane: 'narrative', evidence: 'checks' },
    })
    const narrative = pane('narrative')!
    expect(narrative).not.toHaveAttribute('tabindex')
    expect(narrative.className).not.toContain('focus-within:ring')
  })

  it('names the switch between two columns as a group', () => {
    renderSplit()
    const bar = screen.getByRole('group', { name: 'Switch session' })
    expect(
      within(bar).getByRole('button', { name: 'Current session' }),
    ).toHaveAttribute('aria-pressed', 'true')
    expect(
      within(bar).getByRole('button', { name: 'Session beside' }),
    ).toHaveAttribute('aria-pressed', 'false')
  })

  it('does not offer a composer for a host isolation refusal', () => {
    const failed = {
      ...RUN,
      state: 'failed' as const,
      reason:
        'the session was not started because its network boundary could not be set up: the host or container must allow unprivileged user and network namespaces and Landlock: operation not permitted',
    }
    renderSurface({
      resolution: {
        ...resolution,
        runs: [failed],
        session: mergeSessions([], [failed])[0],
      },
    })
    expect(screen.queryByTestId('work-composer')).not.toBeInTheDocument()
  })
  it('keeps the composer for a retryable failure', () => {
    const failed = {
      ...RUN,
      state: 'failed' as const,
      reason: 'provider temporarily unavailable',
    }
    renderSurface({
      resolution: {
        ...resolution,
        runs: [failed],
        session: mergeSessions([], [failed])[0],
      },
    })
    expect(screen.getByTestId('work-composer')).toBeInTheDocument()
  })
  it('mounts the thread and Details without a second work list', async () => {
    stubViewportWidth(1440)
    renderSurface()
    await screen.findByTestId('session-narrative')
    expect(pane('rail')).toBeNull()
    for (const id of ['narrative', 'context']) expect(pane(id)).not.toBeNull()
  })

  it('keeps the conversation in front while Details sits beside it from 1120 px', async () => {
    stubViewportWidth(1440)
    renderSurface({
      address: { address: 'live:lr-a', pane: 'context', evidence: 'checks' },
    })
    await screen.findByTestId('session-context')
    expect(pane('context')?.className.split(/\s+/)).not.toContain('hidden')
    expect(pane('context')?.closest('[role="dialog"]')).toBeNull()
    expect(pane('narrative')?.className.split(/\s+/)).not.toContain('hidden')
  })

  it('opens Details as a sheet below 1120 px, over the list and the conversation it leaves in place', async () => {
    const user = userEvent.setup()
    stubViewportWidth(1024)
    const { onPane } = renderSurface({
      address: { address: 'live:lr-a', pane: 'context', evidence: 'checks' },
    })
    const sheet = await screen.findByRole('dialog', { name: 'Session details' })
    expect(within(sheet).getByTestId('session-context')).toBeInTheDocument()
    // One Details at a time: the grid holds no second copy of it.
    expect(document.querySelectorAll('#work-pane-context')).toHaveLength(1)
    expect(sheet).toHaveAttribute('id', 'work-pane-context')
    expect(pane('rail')).toBeNull()
    expect(pane('narrative')?.className.split(/\s+/)).not.toContain('hidden')
    await user.click(within(sheet).getByRole('button', { name: 'Close' }))
    expect(onPane).toHaveBeenCalledWith('narrative')
  })

  it('opens Details as a sheet with two threads below 2201 px too', async () => {
    stubViewportWidth(1920)
    renderSplit({
      address: {
        address: pairedA.key,
        beside: pairedB.key,
        pane: 'context',
        evidence: 'checks',
      },
    })
    expect(
      await screen.findByRole('dialog', { name: 'Session details' }),
    ).toBeInTheDocument()
  })

  it('uses the thread destination without a second list', async () => {
    renderSurface({
      address: { address: 'live:lr-a', pane: 'narrative', evidence: 'checks' },
    })
    await screen.findByTestId('session-narrative')
    // The thread is in front: the list shows beside it from 761 px up and is hidden below.
    expect(pane('rail')).toBeNull()
    expect(pane('narrative')?.className.split(/\s+/)).not.toContain('hidden')
  })

  it('gives the conversation the list column width, keeping Details at its chosen size', async () => {
    stubViewportWidth(1440)
    renderSurface()
    await screen.findByTestId('session-narrative')
    const grid = document.querySelector('[data-context]') as HTMLElement
    const cls = grid.className
    expect(cls).toContain('[--list-w:292px]')
    expect(cls).toContain('max-[1350px]:[--list-w:264px]')
    expect(cls).toContain('[--ctx-w:304px]')
    expect(cls).toContain('max-[1350px]:[--ctx-w:280px]')
    expect(cls.split(/\s+/).filter((c) => c.includes('grid-cols-'))).toEqual([
      'grid-cols-[minmax(0,1fr)_min(var(--ctx-w),35%)]',
    ])
    for (const id of ['narrative', 'context'])
      expect(pane(id)?.className).not.toMatch(
        /rounded-lg|border-border|bg-surface/,
      )
    expect(pane('rail')).toBeNull()
  })

  it('puts the page header above the rows, as the first thing on the surface', async () => {
    renderList({ listHeader: <div data-testid="head">Sessions head</div> })
    const rail = await screen.findByTestId('work-rail')
    const head = screen.getByTestId('head')
    expect(screen.getByTestId('work-surface').firstElementChild).toBe(head)
    expect(
      head.compareDocumentPosition(rail) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
  })

  it('reports the chosen pane instead of holding it, so the URL can own it', async () => {
    const user = userEvent.setup()
    const { onPane } = renderSurface({
      address: { address: 'live:lr-a', pane: 'narrative', evidence: 'checks' },
    })
    await user.click(screen.getByTestId('context-toggle'))
    expect(onPane).toHaveBeenCalledWith('context')
  })

  it('gives a narrow screen the conversation first, Back to the real list and Details as a sheet', async () => {
    stubViewportWidth(390)
    renderSurface({
      address: { address: 'live:lr-a', pane: 'narrative', evidence: 'checks' },
    })
    // The thread's header carries the way back to the list and the Details button that
    // opens the sheet; nothing else navigates.
    expect(
      await screen.findByRole('link', { name: 'Back to Sessions' }),
    ).toBeInTheDocument()
    const details = screen.getByTestId('context-toggle')
    expect(details).toHaveAttribute('aria-haspopup', 'dialog')
    expect(details).toHaveAttribute('aria-expanded', 'false')
    expect(details).toHaveAccessibleName('Session details')
    expect(details.className.split(/\s+/)).not.toContain('hidden')
    expect(pane('context')).toBeNull()
    expect(pane('narrative')?.className.split(/\s+/)).not.toContain('hidden')
  })

  // On a desktop the console's bar already says the place's name, so the way back beside it
  // is its arrow; on a phone, whose bar the session does not take, it says the word itself.
  it.each([
    ['a desktop', 1440, ''],
    ['a phone', 390, 'Sessions'],
  ])('names the way back to the list on %s', async (_, width, words) => {
    stubViewportWidth(width)
    const { onPane } = renderSurface({ show: 'attention' })
    const back = await screen.findByRole('link', { name: 'Back to Sessions' })
    // The arrow is not read out.
    expect(back.textContent).toBe(words)
    expect(back.querySelector('svg')).toHaveAttribute('aria-hidden', 'true')
    // The list's own address: the session in front and the strip's section stay, the
    // list is in front. No class hides it at any width.
    const to = new URL(back.getAttribute('href') ?? '', 'http://console.test')
    expect(to.pathname).toBe('/sessions')
    expect(Object.fromEntries(to.searchParams)).toEqual({
      session: 'live:lr-a',
      show: 'attention',
      pane: 'rail',
    })
    expect(back.className).not.toMatch(/hidden/)
    // It is the thread's only way back: a link, not a second control beside a button.
    expect(screen.queryByRole('button', { name: /back to/i })).toBeNull()
    back.focus()
    expect(back).toHaveFocus()
    expect(onPane).not.toHaveBeenCalled()
  })

  it('gives the page its one session as the header, and each of two sessions its own', () => {
    const headers = () => [
      ...document.querySelectorAll('[data-slot="thread-header"]'),
    ]
    stubViewportWidth(1440)
    renderSurface()
    // A run of the console's bar, not a second header under it.
    expect(headers().map((h) => h.tagName)).toEqual(['SPAN'])
    cleanup()
    renderSplit()
    expect(headers().map((h) => h.tagName)).toEqual(['HEADER', 'HEADER'])
    cleanup()
    stubViewportWidth(390)
    renderSurface()
    expect(headers().map((h) => h.tagName)).toEqual(['HEADER'])
  })

  it('gives focus back to Details when its sheet closes', async () => {
    const user = userEvent.setup()
    stubViewportWidth(390)
    const props = {
      address: {
        address: 'live:lr-a',
        pane: 'narrative' as const,
        evidence: 'checks' as const,
      },
    }
    const { rerender } = renderIntelSurface(props)
    const details = await screen.findByTestId('context-toggle')
    details.focus()
    rerender({ address: { ...props.address, pane: 'context' } })
    const sheet = await screen.findByRole('dialog', { name: 'Session details' })
    await user.keyboard('{Escape}')
    rerender(props)
    await waitFor(() => expect(sheet).not.toBeInTheDocument())
    expect(screen.getByTestId('context-toggle')).toHaveFocus()
  })

  it('shows Details beside the work by default on a desktop, and closes and opens it again', async () => {
    const user = userEvent.setup()
    stubViewportWidth(1440)
    renderSurface({
      address: { address: 'live:lr-a', pane: 'narrative', evidence: 'checks' },
    })
    const grid = () => document.querySelector('[data-context]') as HTMLElement
    expect(grid().dataset.context).toBe('open')
    expect(await screen.findByTestId('session-context')).toBeInTheDocument()
    const toggle = screen.getByTestId('context-toggle')
    expect(toggle).toHaveAttribute('aria-pressed', 'true')
    expect(toggle).toHaveAttribute('aria-controls', 'work-pane-context')
    await user.click(screen.getByTestId('context-close'))
    expect(grid().dataset.context).toBe('closed')
    expect(pane('context')).toBeNull()
    expect(toggle).toHaveAttribute('aria-pressed', 'false')
    // Closed, the pane is not in the document: the toggle names no id.
    expect(toggle).not.toHaveAttribute('aria-controls')
    await user.click(toggle)
    expect(grid().dataset.context).toBe('open')
    expect(toggle).toHaveAttribute('aria-controls', 'work-pane-context')
    await user.keyboard('{Escape}')
    expect(grid().dataset.context).toBe('closed')
  })

  describe('the side pane remembers its state in this browser', () => {
    const grid = () => document.querySelector('[data-context]') as HTMLElement

    it('is closed by default on a laptop, so the conversation keeps the main column, and open from 1440 px', () => {
      for (const [width, state] of [
        [1120, 'closed'],
        [1280, 'closed'],
        [1439, 'closed'],
        [1440, 'open'],
        [1920, 'open'],
        [2560, 'open'],
      ] as const) {
        stubViewportWidth(width)
        const surface = renderSurface()
        expect(grid().dataset.context, `${width} px`).toBe(state)
        surface.unmount()
      }
    })

    // C04 of: a session that changed files opens its panel on Changes, and the tab
    // says how many files; on a phone the same panel is a sheet, and it opens there too.
    it('opens the Details sheet on a phone on Changes, with the file count', async () => {
      const changes = vi.spyOn(agentOpsApi, 'changes').mockResolvedValue({
        folder: 'main',
        files: [
          { path: 'a.txt', size: 6, modified_at: '2026-11-01T15:01:09Z' },
          { path: 'b.txt', size: 5, modified_at: '2026-11-01T15:01:10Z' },
        ],
        truncated: false,
      })
      try {
        stubViewportWidth(390)
        const managed = live({ attribution: 'managed' })
        const folderRun = { ...RUN, workspace_ref: 'ws-main' }
        renderSurface({
          address: {
            address: 'live:lr-a',
            pane: 'context',
            evidence: 'checks',
          },
          resolution: {
            ...resolution,
            session: mergeSessions([managed], [folderRun])[0],
            live: managed,
            runs: [folderRun],
          },
        })
        const sheet = await screen.findByRole('dialog', {
          name: 'Session details',
        })
        const tab = await within(sheet).findByRole('radio', {
          name: 'Changes 2',
        })
        expect(tab).toBeChecked()
        expect(await within(sheet).findByText('a.txt')).toBeInTheDocument()
        expect(within(sheet).getByText('b.txt')).toBeInTheDocument()
      } finally {
        changes.mockRestore()
      }
    })

    it('opens on a laptop on Changes when the session changed files', async () => {
      const changes = vi.spyOn(agentOpsApi, 'changes').mockResolvedValue({
        folder: 'main',
        files: [
          { path: 'a.txt', size: 6, modified_at: '2026-11-01T15:01:09Z' },
          { path: 'b.txt', size: 5, modified_at: '2026-11-01T15:01:10Z' },
        ],
        truncated: false,
      })
      try {
        stubViewportWidth(1280)
        const managed = live({ attribution: 'managed' })
        // Changes is offered only to a session with a folder (workspace_ref).
        const folderRun = { ...RUN, workspace_ref: 'ws-main' }
        renderSurface({
          resolution: {
            ...resolution,
            session: mergeSessions([managed], [folderRun])[0],
            live: managed,
            runs: [folderRun],
          },
        })
        await waitFor(() => expect(grid().dataset.context).toBe('open'))
        expect(
          await screen.findByRole('radio', { name: 'Changes 2' }),
        ).toBeChecked()
        expect(await screen.findByText('a.txt')).toBeInTheDocument()
        expect(screen.getByText('b.txt')).toBeInTheDocument()
      } finally {
        changes.mockRestore()
      }
    })

    it('keeps what this person chose, closed or open, whatever the width', async () => {
      const user = userEvent.setup()
      stubViewportWidth(1920)
      const first = renderSurface()
      expect(grid().dataset.context).toBe('open')
      await user.click(screen.getByTestId('context-toggle'))
      expect(grid().dataset.context).toBe('closed')
      first.unmount()
      stubViewportWidth(1280)
      renderSurface()
      expect(grid().dataset.context).toBe('closed')
      await user.click(screen.getByTestId('context-toggle'))
      expect(grid().dataset.context).toBe('open')
    })

    it('toggles Details on Ctrl+Alt+B and the next page load reads the saved choice', () => {
      stubViewportWidth(1920)
      // The first page load saves into the person's row...
      const row: Record<string, string> = {}
      preferenceStorage.attach((patch) => {
        for (const [key, value] of Object.entries(patch)) {
          if (value === null) delete row[key]
          else row[key] = value
        }
      }, {})
      const first = renderSurface()
      expect(grid().dataset.context).toBe('open')
      fireEvent.keyDown(window, { key: 'b', ctrlKey: true, altKey: true })
      expect(grid().dataset.context).toBe('closed')
      first.unmount()
      expect(
        Object.entries(row)
          .filter(([key]) => key.startsWith('olivares.sessions.sidePane'))
          .map(([, value]) => value),
      ).toEqual(['closed'])
      // ...and the next one has no memory of it: the storage starts again from the saved row.
      preferenceStorage.attach(null, {})
      preferenceStorage.attach(null, { ...row })
      renderSurface()
      expect(grid().dataset.context).toBe('closed')
      fireEvent.keyDown(window, { key: 'b', ctrlKey: true, altKey: true })
      expect(grid().dataset.context).toBe('open')
      preferenceStorage.attach(null, {})
    })

    it('keeps the choice per person: another person starts open', async () => {
      const user = userEvent.setup()
      stubViewportWidth(1920)
      const first = renderSurface()
      // Lena closes it.
      await user.click(screen.getByTestId('context-toggle'))
      expect(grid().dataset.context).toBe('closed')
      first.unmount()
      auth.principal = { kind: 'user', user_id: 'u-sam' }
      try {
        renderSurface()
        expect(grid().dataset.context).toBe('open')
      } finally {
        auth.principal = { kind: 'user', user_id: 'u-lena' }
      }
    })

    it("lets a person's own choice win over the one the browser saved for everyone", () => {
      stubViewportWidth(1440)
      preferenceStorage.setItem('olivares.sessions.sidePane', 'open')
      preferenceStorage.setItem(
        `olivares.sessions.sidePane:${JSON.stringify([window.location.origin, 'user', 'u-lena', 'tnt-demo'])}`,
        'closed',
      )
      renderSurface()
      expect(grid().dataset.context).toBe('closed')
    })

    it('neither reads nor writes a choice for a principal that is not a person', async () => {
      const user = userEvent.setup()
      stubViewportWidth(1440)
      preferenceStorage.setItem('olivares.sessions.sidePane', 'closed')
      auth.principal = null
      try {
        renderSurface()
        expect(grid().dataset.context).toBe('open')
        await user.click(screen.getByTestId('context-toggle'))
        expect(grid().dataset.context).toBe('closed')
        expect(preferenceStorage.length).toBe(1)
      } finally {
        auth.principal = { kind: 'user', user_id: 'u-lena' }
      }
    })

    it('keeps the choice this browser saved before it was kept per person', () => {
      stubViewportWidth(1440)
      preferenceStorage.setItem('olivares.sessions.sidePane', 'closed')
      renderSurface()
      expect(grid().dataset.context).toBe('closed')
    })

    it('sits beside the conversation from 1120 px, and is a sheet below it', () => {
      // A person who opened it: the default below 1440 px is closed.
      preferenceStorage.setItem('olivares.sessions.sidePane', 'open')
      stubViewportWidth(1120)
      const wide = renderSurface()
      // 264 px list + 576 px conversation + 280 px Details at 1120 px.
      expect(grid().className).toContain(
        'grid-cols-[minmax(0,1fr)_min(var(--ctx-w),35%)]',
      )
      expect(pane('context')).not.toBeNull()
      wide.unmount()
      stubViewportWidth(1119)
      renderSurface()
      expect(grid().className).not.toContain('_min(var(--ctx-w),35%)]')
      expect(pane('context')).toBeNull()
    })
  })

  it('opens Details when the address names it, beside the work or as a sheet', async () => {
    stubViewportWidth(1440)
    preferenceStorage.setItem('olivares.sessions.sidePane', 'closed')
    const wide = renderSurface({
      address: { address: 'live:lr-a', pane: 'context', evidence: 'checks' },
    })
    expect(
      (document.querySelector('[data-context]') as HTMLElement).dataset.context,
    ).toBe('open')
    wide.unmount()
    stubViewportWidth(390)
    renderSurface({
      address: { address: 'live:lr-a', pane: 'context', evidence: 'checks' },
    })
    expect(
      await screen.findByRole('dialog', { name: 'Session details' }),
    ).toBeInTheDocument()
  })

  it('passes the open session to the rail as the selected row', async () => {
    renderList()
    const rail = await screen.findByTestId('work-rail')
    const selected = rail.querySelector('[aria-selected="true"]')
    expect(selected).toHaveAttribute('data-address', 'live:lr-a')
  })

  it('attaches the composer to the open session as RUNNING', async () => {
    const managed = live({ attribution: 'managed' })
    const merged = mergeSessions([managed], [RUN])
    renderSurface({
      resolution: {
        ...resolution,
        session: merged[0],
        live: managed,
        runs: [RUN],
      },
    })
    const box = await screen.findByTestId('work-composer')
    expect(box).toHaveAttribute('data-attached', 'true')
    // The field is addressed to the open session, by the name the header paints.
    expect(screen.getByTestId('launcher-input')).toHaveAttribute(
      'placeholder',
      'Message nightly… @ files · / commands',
    )
    expect(screen.queryByTestId('composer-session-state')).toBeNull()
  })

  it('offers every raw frame of the open session in a terminal', async () => {
    const user = userEvent.setup()
    const managed = live({ attribution: 'managed' })
    const merged = mergeSessions([managed], [RUN])
    renderSurface({
      resolution: {
        ...resolution,
        session: merged[0],
        live: managed,
        runs: [RUN],
      },
    })
    await user.click(await screen.findByTestId('narrative-menu'))
    await user.click(
      await screen.findByRole('menuitem', { name: 'In a terminal' }),
    )
    expect(await screen.findByTestId('narrative-cli')).toHaveTextContent(
      'olivares session follow run-a -o json',
    )
  })

  // 26.10.1 review, measured again before this fix: an empty estate painted one
  // empty state per pane ("No sessions yet", "Select a session") with a New session in
  // each, under the header's own. Nothing to list is one fact: one empty state, one action.
  it('a new session uses the work region without empty list and Details columns', () => {
    renderSurface({
      sessions: [],
      address: { address: '', pane: 'rail', evidence: 'checks' },
      resolution: { ...resolution, target: null, live: undefined },
      emptyAction: <textarea aria-label="First message" />,
    })
    expect(screen.getByRole('textbox', { name: 'First message' })).toBeVisible()
    expect(pane('rail')).toBeNull()
    expect(pane('context')).toBeNull()
  })

  it('an empty estate for a person who cannot start one is one empty state, not one per pane', async () => {
    renderSurface({
      sessions: [],
      address: { address: '', pane: 'rail', evidence: 'checks' },
      resolution: { ...resolution, target: null, live: undefined },
      listHeader: <div data-testid="head">Sessions head</div>,
    })
    expect(await screen.findByText('No sessions yet')).toBeInTheDocument()
    // The list header stays: the name and the menu of the other views are still there.
    expect(screen.getByTestId('head')).toBeInTheDocument()
    expect(screen.queryByText('Select a session')).toBeNull()
    expect(screen.queryByText('No session selected')).toBeNull()
    expect(pane('narrative')).toBeNull()
    expect(pane('context')).toBeNull()
    expect(screen.queryByRole('button', { name: 'New session' })).toBeNull()
  })

  it('with sessions listed and none open, the work pane offers no second New session', async () => {
    renderSurface({
      address: { address: '', pane: 'rail', evidence: 'checks' },
      resolution: { ...resolution, target: null, live: undefined },
      emptyAction: <button type="button">New session</button>,
    })
    expect(screen.getByTestId('work-rail')).toBeInTheDocument()
    expect(pane('narrative')).toBeNull()
    expect(screen.queryByRole('button', { name: 'New session' })).toBeNull()
    expect(screen.queryByTestId('work-composer')).toBeNull()
  })

  // The pin is the engine's, kept against a run: the card's menu reads it from the
  // list's set or from the session's own runs, and hands its own session to the toggle.
  it('the menu says Unpin for a pinned session, and Unpin acts on the open session', async () => {
    const user = userEvent.setup()
    const managed = mergeSessions(
      [live({ attribution: 'managed', run_ref: 'run-a' })],
      [RUN],
    )[0]
    expect(managed.key).toBe('live:lr-a')
    const onTogglePin = vi.fn()
    renderSurface({
      address: { address: 'live:lr-a', pane: 'narrative', evidence: 'checks' },
      resolution: { ...resolution, session: managed },
      pinned: new Set([managed.key]),
      onTogglePin,
    })
    await user.click(await screen.findByTestId('narrative-menu'))
    await user.click(await screen.findByRole('menuitem', { name: /unpin/i }))
    expect(onTogglePin).toHaveBeenCalledWith('live:lr-a', managed)
  })

  it('a session the list does not hold still says Unpin when its own run is pinned', async () => {
    // A cold deep link past the loaded page: the set is empty, the engine's answer is on the run.
    const user = userEvent.setup()
    const deepLinked = mergeSessions([], [{ ...RUN, pinned: true }])[0]
    renderSurface({
      address: {
        address: deepLinked.key,
        pane: 'narrative',
        evidence: 'checks',
      },
      resolution: { ...resolution, session: deepLinked },
      pinned: new Set(),
    })
    await user.click(await screen.findByTestId('narrative-menu'))
    expect(
      await screen.findByRole('menuitem', { name: /unpin/i }),
    ).toBeInTheDocument()
  })

  it('offers Pin for an observed session with no run: the engine pins its live row', async () => {
    const user = userEvent.setup()
    renderSurface({
      address: { address: 'live:lr-a', pane: 'narrative', evidence: 'checks' },
    })
    await user.click(await screen.findByTestId('narrative-menu'))
    expect(
      await screen.findByRole('menuitem', { name: /^pin/i }),
    ).toBeInTheDocument()
  })

  it('offers Pin for a launched session that is not pinned', async () => {
    const user = userEvent.setup()
    const launched = mergeSessions([], [RUN])[0]
    renderSurface({
      address: { address: launched.key, pane: 'narrative', evidence: 'checks' },
      resolution: { ...resolution, session: launched },
    })
    await user.click(await screen.findByTestId('narrative-menu'))
    expect(
      await screen.findByRole('menuitem', { name: /^pin/i }),
    ).toBeInTheDocument()
  })

  it('pins the beside session from the beside column, not the primary', async () => {
    // Each column hands its own session to the toggle; the beside column's menu must
    // not act on the primary session. Both runs never started (no host isolation), so
    // no composer mounts in either column and the menus stand alone.
    const user = userEvent.setup()
    const onTogglePin = vi.fn()
    const refused = (run: RunDTO): RunDTO => ({
      ...run,
      state: 'failed',
      reason:
        'the session was not started because its network boundary could not be set up: the host or container must allow unprivileged user and network namespaces and Landlock: operation not permitted',
    })
    const split = mergeSessions(
      [managedA, managedB],
      [refused(RUN), refused(RUN_B)],
    )
    const refusedA = split.find((s) => s.live?.live_ref === 'lr-a')!
    const refusedB = split.find((s) => s.live?.live_ref === 'lr-b')!
    renderSplit({
      sessions: split,
      onTogglePin,
      resolution: {
        ...resolution,
        session: refusedA,
        live: managedA,
        runs: [refused(RUN)],
      },
      besideResolution: {
        ...resolution,
        target: { liveRef: 'lr-b' },
        session: refusedB,
        live: managedB,
        runs: [refused(RUN_B)],
      },
    })
    const beside = screen.getByRole('region', { name: 'Session beside' })
    await user.click(await within(beside).findByTestId('narrative-menu'))
    // The opened menu is the portaled one this column's button opened; the payload
    // assertion below is what ties it to the beside session.
    await user.click(await screen.findByRole('menuitem', { name: /^pin/i }))
    expect(onTogglePin).toHaveBeenCalledWith('live:lr-b', refusedB)
  })
})

describe('WorkSurface — the filter field', () => {
  const many = mergeSessions(
    [
      {
        ...live({ session_ref: 'sess-a', live_ref: 'lr-a' }),
        summary: 'fix the parser',
      },
      {
        ...live({ session_ref: 'sess-b', live_ref: 'lr-b' }),
        summary: 'write the docs',
      },
      {
        ...live({ session_ref: 'sess-c', live_ref: 'lr-c' }),
        summary: 'tune the cache',
      },
      {
        ...live({ session_ref: 'sess-d', live_ref: 'lr-d' }),
        summary: 'review billing',
      },
      {
        ...live({ session_ref: 'sess-e', live_ref: 'lr-e' }),
        summary: 'update deps',
      },
      {
        ...live({ session_ref: 'sess-f', live_ref: 'lr-f' }),
        summary: 'plan the release',
      },
      {
        ...live({ session_ref: 'sess-g', live_ref: 'lr-g' }),
        summary: 'rotate the keys',
      },
    ],
    [],
  )

  it('is there for a list of any length', async () => {
    const user = userEvent.setup()
    renderList({ sessions: many.slice(0, 3) })
    await user.type(await screen.findByTestId('rail-filter'), 'docs')
    const rows = within(screen.getByTestId('work-rail')).getAllByTestId(
      'rail-row',
    )
    expect(rows).toHaveLength(1)
    expect(rows[0]).toHaveTextContent('write the docs')
  })

  it('narrows the rows by what they show, with no request', async () => {
    const user = userEvent.setup()
    renderList({ sessions: many })
    await user.type(await screen.findByTestId('rail-filter'), 'parser')
    const rows = within(screen.getByTestId('work-rail')).getAllByTestId(
      'rail-row',
    )
    expect(rows).toHaveLength(1)
    expect(rows[0]).toHaveTextContent('fix the parser')
  })

  it('says nothing matches, once, instead of an empty list', async () => {
    const user = userEvent.setup()
    renderList({ sessions: many })
    await user.type(await screen.findByTestId('rail-filter'), 'zzzz')
    expect(await screen.findByTestId('rail-no-match')).toHaveTextContent(
      'No session matches.',
    )
    expect(screen.queryByTestId('work-rail')).toBeNull()
    expect(screen.queryByText('No sessions yet')).toBeNull()
  })

  it('clears a search that matches nothing, and gives the field the keyboard', async () => {
    const user = userEvent.setup()
    renderList({ sessions: many })
    const field = await screen.findByTestId('rail-filter')
    await user.type(field, 'zzzz')
    await user.click(
      await screen.findByRole('button', { name: 'Clear filters' }),
    )
    expect(field).toHaveValue('')
    expect(field).toHaveFocus()
    const rows = within(screen.getByTestId('work-rail')).getAllByTestId(
      'rail-row',
    )
    expect(rows).toHaveLength(many.length)
  })

  // The strip's section is in the address (`?show=`), and it narrows the list too.
  it('lets Clear filters drop the section the strip chose, from the address', async () => {
    // One session at rest, outside the strip's Working section.
    const [atRest] = mergeSessions(
      [
        {
          ...live({
            session_ref: 'sess-h',
            live_ref: 'lr-h',
            cc_state: 'idle',
          }),
          summary: 'archive the logs',
        },
      ],
      [],
    )
    const sessions = [...many, atRest]
    const root = createRootRoute({
      // The view decodes `?show=` and hands it down; so does this page.
      component: function Page() {
        const search = useSearch({ strict: false }) as Record<string, string>
        return (
          <WorkSurface
            sessions={sessions}
            loading={false}
            show={decodeShow(search).value}
            address={{ address: 'live:lr-a', pane: 'rail', evidence: 'checks' }}
            resolution={resolution}
            pinned={new Set()}
            onTogglePin={vi.fn()}
            onOpen={vi.fn()}
            onPane={vi.fn()}
            onEvidence={vi.fn()}
            onOpenDetail={vi.fn()}
          />
        )
      },
    })
    const router = createRouter({
      routeTree: root,
      history: createMemoryHistory({ initialEntries: ['/?show=active'] }),
    })
    renderIntel(<RouterProvider router={router} />)
    const user = userEvent.setup()
    const field = await screen.findByTestId('rail-filter')
    const rows = () =>
      within(screen.getByTestId('work-rail')).getAllByTestId('rail-row')
    expect(rows()).toHaveLength(many.length)
    await user.type(field, 'zzzz')
    expect(await screen.findByTestId('rail-no-match')).toHaveTextContent(
      'Working',
    )
    await user.click(
      await screen.findByRole('button', { name: 'Clear filters' }),
    )
    await waitFor(() =>
      expect(router.state.location.search).not.toHaveProperty('show'),
    )
    await waitFor(() => expect(rows()).toHaveLength(sessions.length))
    expect(field).toHaveValue('')
    expect(field).toHaveFocus()
  })
})

describe('WorkSurface — the State, Tool and Person chips', () => {
  const by = (user: string) =>
    ({ kind: 'user', user_id: `u-${user}`, name: user }) as const
  const chipRun = (over: Partial<RunDTO>): RunDTO => ({
    ...RUN,
    live_ref: undefined,
    provider_profile_ref: undefined,
    ...over,
  })
  const mixed = mergeSessions(
    [],
    [
      chipRun({
        run_ref: 'r1',
        name: 'fix parser',
        provider_driver: 'claude',
        acts_for: by('Ana'),
      }),
      chipRun({
        run_ref: 'r2',
        name: 'write docs',
        provider_driver: 'codex',
        state: 'failed',
        acts_for: by('Marc'),
      }),
      chipRun({
        run_ref: 'r3',
        name: 'tune cache',
        provider_driver: 'claude',
        acts_for: by('Marc'),
      }),
    ],
  )
  const rowNames = () =>
    within(screen.getByTestId('work-rail'))
      .getAllByTestId('rail-row-name')
      .map((row) => row.textContent)
  const choose = async (
    user: ReturnType<typeof userEvent.setup>,
    chip: string,
    option: string,
  ) => {
    await user.click(await screen.findByRole('combobox', { name: chip }))
    await user.click(await screen.findByRole('option', { name: option }))
  }
  // «+ Filter» adds a chip for one facet, and the chip opens on its choices.
  const add = async (
    user: ReturnType<typeof userEvent.setup>,
    facet: string,
    option: string,
  ) => {
    await user.click(await screen.findByRole('button', { name: 'Add filter' }))
    await user.click(await screen.findByRole('menuitem', { name: facet }))
    await user.click(await screen.findByRole('option', { name: option }))
  }

  it('narrows the list by State, by Tool and by Person, beside the filter field', async () => {
    const user = userEvent.setup()
    renderList({ sessions: mixed })
    expect(rowNames()).toHaveLength(3)
    // No chip until one is added: the toolbar is the field and «+ Filter».
    expect(screen.queryByRole('combobox', { name: /^Filter by / })).toBeNull()
    await add(user, 'State', 'Failed')
    expect(rowNames()).toEqual(['write docs'])
    await choose(user, 'Filter by state', 'All states')
    // Choosing all takes the chip away again.
    expect(
      screen.queryByRole('combobox', { name: 'Filter by state' }),
    ).toBeNull()
    await add(user, 'Tool', 'Claude Code')
    expect(rowNames()).toEqual(['fix parser', 'tune cache'])
    await add(user, 'Person', 'Marc')
    expect(rowNames()).toEqual(['tune cache'])
    // State left the toolbar when All was chosen, so «+ Filter» offers it again, and only it.
    await user.click(screen.getByRole('button', { name: 'Add filter' }))
    expect(
      await screen.findByRole('menuitem', { name: 'State' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: 'Tool' })).toBeNull()
    expect(screen.queryByRole('menuitem', { name: 'Person' })).toBeNull()
  })

  it('works with the filter field, and Clear filters empties the chips too', async () => {
    const user = userEvent.setup()
    renderList({ sessions: mixed })
    await add(user, 'Person', 'Marc')
    await user.type(await screen.findByTestId('rail-filter'), 'docs')
    expect(rowNames()).toEqual(['write docs'])
    await user.type(screen.getByTestId('rail-filter'), 'zzz')
    await user.click(
      await screen.findByRole('button', { name: 'Clear filters' }),
    )
    expect(rowNames()).toHaveLength(3)
    // The chips go with the choices; «+ Filter» offers them again.
    expect(screen.queryByRole('combobox', { name: /^Filter by / })).toBeNull()
    expect(
      screen.getByRole('button', { name: 'Add filter' }),
    ).toBeInTheDocument()
  })

  it('offers a facet only where it has a choice: one tool and one person leave only State in «+ Filter»', async () => {
    renderList({
      sessions: mergeSessions(
        [],
        [
          chipRun({ run_ref: 'r1', name: 'one' }),
          chipRun({ run_ref: 'r2', name: 'two', state: 'failed' }),
        ],
      ),
    })
    await userEvent.click(
      await screen.findByRole('button', { name: 'Add filter' }),
    )
    expect(
      await screen.findByRole('menuitem', { name: 'State' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: 'Tool' })).toBeNull()
    expect(screen.queryByRole('menuitem', { name: 'Person' })).toBeNull()
  })
})

describe('WorkSurface — the folder filter', () => {
  const inFolders = mergeSessions(
    [
      {
        ...live({ session_ref: 'sess-a', live_ref: 'lr-a', project: 'shop' }),
        summary: 'fix the parser',
      },
      {
        ...live({ session_ref: 'sess-b', live_ref: 'lr-b', project: 'docs' }),
        summary: 'write the docs',
      },
      {
        ...live({ session_ref: 'sess-c', live_ref: 'lr-c', project: 'shop' }),
        summary: 'tune the cache',
      },
    ],
    [],
  )
  const rowNames = () =>
    within(screen.getByTestId('work-rail'))
      .getAllByTestId('rail-row-name')
      .map((row) => row.textContent)
  const folderFilter = () =>
    screen.findByRole('combobox', { name: 'Filter by folder' })

  beforeEach(() => usePreferencesStore.setState({ sessionsFolder: null }))
  afterEach(() => usePreferencesStore.setState({ sessionsFolder: null }))

  it('narrows the list to one folder, and the choice is stored', async () => {
    const user = userEvent.setup()
    renderList({ sessions: inFolders })
    await user.click(await folderFilter())
    await user.click(await screen.findByRole('option', { name: 'docs' }))
    expect(rowNames()).toEqual(['write the docs'])
    expect(usePreferencesStore.getState().sessionsFolder).toBe('docs')
  })

  it('reads a stored folder on arrival, as after a reload', async () => {
    usePreferencesStore.setState({ sessionsFolder: 'shop' })
    renderList({ sessions: inFolders })
    expect(await folderFilter()).toHaveTextContent('shop')
    expect(rowNames()).toEqual(['fix the parser', 'tune the cache'])
  })

  it('shows the whole list when the stored folder has no session left', async () => {
    usePreferencesStore.setState({ sessionsFolder: 'gone' })
    renderList({ sessions: inFolders })
    expect(await folderFilter()).toHaveTextContent('All folders')
    expect(rowNames()).toHaveLength(3)
  })

  it('lets Clear filters drop the folder too, when nothing in it matches', async () => {
    usePreferencesStore.setState({ sessionsFolder: 'docs' })
    const user = userEvent.setup()
    renderList({ sessions: inFolders })
    await user.type(await screen.findByTestId('rail-filter'), 'parser')
    await user.click(
      await screen.findByRole('button', { name: 'Clear filters' }),
    )
    expect(rowNames()).toHaveLength(3)
    expect(usePreferencesStore.getState().sessionsFolder).toBeNull()
  })

  it('is not offered when every session is in one folder', async () => {
    renderList({
      sessions: inFolders.filter((s) => s.live?.project === 'shop'),
    })
    await screen.findByTestId('work-rail')
    expect(
      screen.queryByRole('combobox', { name: 'Filter by folder' }),
    ).toBeNull()
  })
})

describe('WorkSurface — the next and previous session keys', () => {
  const three = mergeSessions(
    [
      {
        ...live({ session_ref: 'sess-a', live_ref: 'lr-a' }),
        summary: 'first',
      },
      {
        ...live({ session_ref: 'sess-b', live_ref: 'lr-b' }),
        summary: 'second',
      },
      {
        ...live({ session_ref: 'sess-c', live_ref: 'lr-c' }),
        summary: 'third',
      },
    ],
    [],
  )
  const press = (key: 'ArrowDown' | 'ArrowUp') =>
    fireEvent.keyDown(window, { key, altKey: true, shiftKey: true })
  const summaries = (fn: ReturnType<typeof vi.fn>) =>
    fn.mock.calls.map(
      ([session]) => (session as (typeof three)[number]).live?.summary,
    )
  const onSecond = (sessions: typeof three) => {
    const second = sessions.find((s) => s.live?.summary === 'second')!
    return {
      sessions,
      address: {
        address: `live:${second.live!.live_ref}`,
        pane: 'narrative' as const,
        evidence: 'checks' as const,
      },
      resolution: { ...resolution, session: second },
    }
  }

  it('open the sessions next to the open one, in the order of the list', () => {
    const { onOpen } = renderSurface(onSecond(three))
    press('ArrowDown')
    press('ArrowUp')
    expect(summaries(onOpen)).toEqual(['third', 'first'])
  })

  it('stop at the ends of the list', () => {
    const first = three.find((s) => s.live?.summary === 'first')!
    const { onOpen } = renderSurface({
      sessions: three,
      address: {
        address: `live:${first.live!.live_ref}`,
        pane: 'narrative',
        evidence: 'checks',
      },
      resolution: { ...resolution, session: first },
    })
    press('ArrowUp')
    expect(onOpen).not.toHaveBeenCalled()
  })

  // On a Mac, Option+Shift+Up and Down extend a selection to the paragraph's edge: a
  // field keeps the keys, and an open dialog owns the keyboard.
  it('do nothing in the composer, and leave it the key', () => {
    const { onOpen } = renderSurface(onSecond(three))
    const field = document.createElement('textarea')
    document.body.append(field)
    field.focus()
    const kept = fireEvent.keyDown(field, {
      key: 'ArrowDown',
      altKey: true,
      shiftKey: true,
    })
    field.remove()
    expect(kept).toBe(true)
    expect(onOpen).not.toHaveBeenCalled()
  })

  // The list in front with a session open, as a wide screen keeps it.
  const listOn = (summary: string) => {
    const open = three.find((s) => s.live?.summary === summary)!
    return {
      sessions: three,
      address: {
        address: `live:${open.live!.live_ref}`,
        pane: 'rail' as const,
        evidence: 'checks' as const,
      },
      resolution: { ...resolution, session: open },
    }
  }

  it('do nothing in the filter field, and leave it the key', async () => {
    const { onOpen } = renderSurface(listOn('second'))
    const field = await screen.findByTestId('rail-filter')
    field.focus()
    const kept = fireEvent.keyDown(field, {
      key: 'ArrowUp',
      altKey: true,
      shiftKey: true,
    })
    expect(kept).toBe(true)
    expect(onOpen).not.toHaveBeenCalled()
  })

  it('do nothing while a dialog is open', () => {
    const { onOpen } = renderSurface(onSecond(three))
    const dialog = document.createElement('div')
    dialog.setAttribute('role', 'dialog')
    dialog.setAttribute('data-state', 'open')
    document.body.append(dialog)
    const kept = press('ArrowDown')
    dialog.remove()
    expect(kept).toBe(true)
    expect(onOpen).not.toHaveBeenCalled()
  })

  it('move from a row of the list, and the selection and focus follow', () => {
    const onOpen = vi.fn()
    const { rerender } = renderIntelSurface({ ...listOn('second'), onOpen })
    const row = (name: RegExp) => screen.getByRole('option', { name })
    row(/second/).focus()
    fireEvent.keyDown(row(/second/), {
      key: 'ArrowDown',
      altKey: true,
      shiftKey: true,
    })
    expect(summaries(onOpen)).toEqual(['third'])
    // The page opens it: the address names it, and a wide screen keeps the list.
    rerender({ ...listOn('third'), onOpen })
    expect(row(/third/)).toHaveAttribute('aria-selected', 'true')
    expect(row(/second/)).toHaveAttribute('aria-selected', 'false')
    expect(row(/third/)).toHaveFocus()
  })
})

describe('WorkSurface — Escape and the side pane', () => {
  const grid = () => document.querySelector('[data-context]') as HTMLElement
  // Escape closes the pane where it sits beside the work; a sheet closes as a dialog.
  beforeEach(() => stubViewportWidth(1440))

  it('closes the pane, and does not make that a choice to remember', async () => {
    const user = userEvent.setup()
    renderSurface({
      address: { address: 'live:lr-a', pane: 'context', evidence: 'checks' },
    })
    expect(grid().dataset.context).toBe('open')
    // The focus was in the pane: it goes to the button that opens it again.
    screen.getByTestId('context-close').focus()
    await user.keyboard('{Escape}')
    expect(grid().dataset.context).toBe('closed')
    expect(screen.getByTestId('context-toggle')).toHaveFocus()
    const kept = Array.from({ length: preferenceStorage.length }, (_, i) =>
      preferenceStorage.key(i),
    ).filter((k) => k?.startsWith('olivares.sessions.sidePane'))
    expect(kept).toEqual([])
  })

  it('leaves the pane open when an open menu has the key', async () => {
    const user = userEvent.setup()
    renderSurface({
      address: { address: 'live:lr-a', pane: 'context', evidence: 'checks' },
    })
    const menu = document.createElement('div')
    menu.setAttribute('role', 'menu')
    menu.setAttribute('data-state', 'open')
    document.body.append(menu)
    await user.keyboard('{Escape}')
    expect(grid().dataset.context).toBe('open')
    menu.remove()
  })

  it('leaves the pane open when something already handled the key', async () => {
    renderSurface({
      address: { address: 'live:lr-a', pane: 'context', evidence: 'checks' },
    })
    const handled = (e: KeyboardEvent) => e.preventDefault()
    window.addEventListener('keydown', handled, { capture: true })
    fireEvent.keyDown(document.body, { key: 'Escape' })
    window.removeEventListener('keydown', handled, { capture: true })
    expect(grid().dataset.context).toBe('open')
  })
})

describe('WorkSurface — the row menu and the Archived section', () => {
  const ARCHIVED: RunDTO = {
    ...RUN,
    run_ref: 'run-z',
    name: 'old spike',
    live_ref: undefined,
    state: 'stopped',
    archived_at: '2026-10-21T12:00:00Z',
  }
  const estate = mergeSessions([], [RUN, ARCHIVED])

  it('gives every row its actions menu on a right-click', async () => {
    renderList({ sessions: estate })
    const row = screen
      .getAllByTestId('rail-row')
      .find((el) => el.textContent?.includes('nightly'))!
    expect(fireEvent.contextMenu(row)).toBe(false)
    const menu = await screen.findByRole('menu')
    expect(
      within(menu).getByRole('menuitem', { name: 'Rename…' }),
    ).toBeInTheDocument()
  })

  it('folds an archived session out of the list, under an Archived toggle that unfolds it', async () => {
    // The same fold as Snoozed: the rows stay where they were, and the archived
    // ones join the end of the list while the section is open.
    const user = userEvent.setup()
    renderList({ sessions: estate })
    const names = () =>
      screen.getAllByTestId('rail-row-name').map((el) => el.textContent)
    expect(names()).toEqual(['nightly'])
    const toggle = screen.getByRole('button', { name: 'Archived 1' })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await user.click(toggle)
    expect(names()).toEqual(['nightly', 'old spike'])
    expect(
      screen.getByRole('group', { name: 'Archived 1' }),
    ).toBeInTheDocument()
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    await user.click(toggle)
    expect(names()).toEqual(['nightly'])
  })

  it('draws only the Archived toggle, and never "no sessions", when every session is archived', () => {
    renderList({ sessions: mergeSessions([], [ARCHIVED]) })
    expect(screen.queryByRole('listbox')).toBeNull()
    expect(screen.queryByText('No sessions yet')).toBeNull()
    expect(screen.getByRole('button', { name: 'Archived 1' })).toBeVisible()
  })

  it('gives focus back to the row once a dialog opened from its menu closes', async () => {
    const user = userEvent.setup()
    renderList({ sessions: estate })
    const row = screen
      .getAllByTestId('rail-row')
      .find((el) => el.textContent?.includes('nightly'))!
    fireEvent.contextMenu(row)
    await user.click(
      within(await screen.findByRole('menu')).getByRole('menuitem', {
        name: 'Rename…',
      }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByRole('textbox', { name: 'Name' })).toHaveFocus()
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(row).toHaveFocus())
  })

  it('draws no Archived toggle while nothing is archived', () => {
    renderList({ sessions: mergeSessions([], [RUN]) })
    expect(screen.queryByRole('button', { name: /^Archived/ })).toBeNull()
  })
})

// «A new folder for this session»: no registered folder, a folder of the session's own. Its
// terminal is the session's, and the same key opens it.
describe('WorkSurface — an agent’s page', () => {
  const managed = live({ attribution: 'managed' })
  const session = mergeSessions([managed], [RUN])[0]!
  const open = { ...resolution, session, live: managed, runs: [RUN] }
  const at = (over: { panel?: string; agent?: string } = {}) => ({
    address: session.key,
    pane: 'narrative' as const,
    evidence: 'checks' as const,
    ...over,
  })
  beforeEach(() => {
    stubViewportWidth(1440)
    vi.spyOn(agentOpsApi, 'activity').mockResolvedValue({
      driver: 'claude',
      transcript: 'read',
      context_tokens: 0,
      compactions: [],
      agents: [
        {
          tool_use_id: 'toolu_a',
          agent_id: 'aA',
          type: 'general-purpose',
          description: 'Read the code',
          state: 'running',
        },
      ],
      tasks: [],
      files: [],
      todos: [],
      skills: [],
      mcp_servers: [],
    })
  })
  afterEach(() => vi.restoreAllMocks())

  it('takes the conversation’s place, and puts the message box away with its draft', async () => {
    const user = userEvent.setup()
    const onAgent = vi.fn()
    const surface = renderIntelSurface({
      address: at(),
      resolution: open,
      onAgent,
    })
    const field = await screen.findByTestId('launcher-input')
    await user.type(field, 'half a sentence')

    surface.rerender({
      address: at({ panel: 'agent:toolu_a' }),
      resolution: open,
      onAgent,
    })
    const page = await screen.findByTestId('agent-view')
    expect(
      within(page).getByRole('heading', { name: /Read the code$/ }),
    ).toBeInTheDocument()
    expect(screen.queryByTestId('session-conversation')).toBeNull()
    expect(
      screen.getByTestId('launcher-input').closest('[hidden]'),
    ).toBeTruthy()
    await user.click(within(page).getByRole('button', { name: 'Session' }))
    expect(onAgent).toHaveBeenLastCalledWith(undefined)

    surface.rerender({ address: at(), resolution: open, onAgent })
    await waitFor(() => expect(screen.queryByTestId('agent-view')).toBeNull())
    const back = screen.getByTestId('launcher-input')
    expect(back.closest('[hidden]')).toBeNull()
    expect(back).toHaveValue('half a sentence')
  })

  it('stays open while another tab of the side pane is in front', async () => {
    renderIntelSurface({
      address: at({ panel: 'changes', agent: 'toolu_a' }),
      resolution: open,
      onAgent: vi.fn(),
    })
    expect(await screen.findByTestId('agent-view')).toBeInTheDocument()
  })

  it('shows the conversation when the address names no agent of this session', async () => {
    renderIntelSurface({
      address: at({ panel: 'agent:toolu_other' }),
      resolution: open,
      onAgent: vi.fn(),
    })
    expect(
      await screen.findByTestId('session-conversation'),
    ).toBeInTheDocument()
    expect(screen.queryByTestId('agent-view')).toBeNull()
  })
})

it('opens the terminal of a session that works in a folder of its own', async () => {
  stubViewportWidth(1440)
  const run = {
    ...RUN,
    workspace_ref: undefined,
    workspace_path: `/var/lib/olivares/session-workspaces/${RUN.run_ref}`,
  }
  const managed = live({ attribution: 'managed' })
  const session = mergeSessions([managed], [run])[0]
  renderList({
    address: { address: session.key, pane: 'narrative', evidence: 'checks' },
    resolution: { ...resolution, session, live: managed, runs: [run] },
  })
  const field = await screen.findByTestId('launcher-input')
  field.focus()
  fireEvent.keyDown(field, { key: 'j', ctrlKey: true })
  expect(useTerminalDrawer.getState().open[run.run_ref] ?? false).toBe(true)
  // The drawer is kept per session: leave this one shut for the next case.
  useTerminalDrawer.getState().setOpen(run.run_ref, false)
})

it('opens session panels and composer pickers with the documented shortcuts', async () => {
  stubViewportWidth(1440)
  const user = userEvent.setup()
  const run = {
    ...RUN,
    workspace_ref: 'ws-main',
    model_ref: 'claude-sonnet-4-6',
    effort: 'high',
  }
  const managed = live({ attribution: 'managed' })
  const session = mergeSessions([managed], [run])[0]
  const onPanel = vi.fn()
  renderList({
    address: { address: session.key, pane: 'narrative', evidence: 'checks' },
    resolution: { ...resolution, session, live: managed, runs: [run] },
    onPanel,
  })
  const field = await screen.findByTestId('launcher-input')
  field.focus()
  for (const [key, shiftKey, panel] of [
    ['d', false, 'changes'],
    ['j', true, 'preview'],
  ] as const) {
    fireEvent.keyDown(field, { key, ctrlKey: true, shiftKey })
    expect(onPanel).toHaveBeenLastCalledWith(panel)
  }
  // The terminal is the drawer under the conversation, not a tab: the same key opens
  // and shuts it, and the side pane is left alone.
  const drawer = () => useTerminalDrawer.getState().open[run.run_ref] ?? false
  onPanel.mockClear()
  fireEvent.keyDown(field, { key: 'j', ctrlKey: true })
  expect(drawer()).toBe(true)
  fireEvent.keyDown(field, { key: 'j', ctrlKey: true })
  expect(drawer()).toBe(false)
  expect(onPanel).not.toHaveBeenCalled()
  const terminal = document.createElement('div')
  terminal.className = 'xterm'
  const terminalInput = document.createElement('textarea')
  terminal.append(terminalInput)
  document.body.append(terminal)
  try {
    terminalInput.focus()
    onPanel.mockClear()
    const eof = new KeyboardEvent('keydown', {
      key: 'd',
      ctrlKey: true,
      bubbles: true,
      cancelable: true,
    })
    terminalInput.dispatchEvent(eof)
    expect(onPanel).not.toHaveBeenCalled()
    expect(eof.defaultPrevented).toBe(false)
    fireEvent.keyDown(terminalInput, { key: 'j', ctrlKey: true })
    expect(drawer()).toBe(true)
    expect(onPanel).not.toHaveBeenCalled()
  } finally {
    terminal.remove()
  }
  for (const [key, picker] of [
    ['m', 'model'],
    ['e', 'effort'],
    ['a', 'access'],
  ] as const) {
    field.focus()
    fireEvent.keyDown(field, {
      key: key.toUpperCase(),
      ctrlKey: true,
      shiftKey: true,
    })
    expect(await screen.findByRole('dialog')).toBeVisible()
    if (picker === 'access')
      expect(screen.getByTestId('composer-access-panel')).toBeVisible()
    else
      expect(screen.getByTestId('composer-tool-model')).toHaveAttribute(
        'data-state',
        'open',
      )
    await user.keyboard('{Escape}')
  }
  for (const command of [
    'surface.terminal',
    'surface.changes',
    'surface.preview',
    'surface.model',
    'surface.effort',
    'surface.access',
  ]) {
    expect(KEYBINDINGS.find((rule) => rule.command === command)).toBeDefined()
    expect(i18n.t(`keys.command.${command}`)).not.toBe(
      `keys.command.${command}`,
    )
  }
})

it('leaves Details beside the conversation when the terminal is maximized', async () => {
  // The drawer lies under the whole surface: hiding Details would give it no width.
  stubViewportWidth(1600)
  const managed = live({ attribution: 'managed' })
  useTerminalDrawer.setState({
    open: { [RUN.run_ref]: true },
    maximized: { [RUN.run_ref]: true },
  })
  try {
    renderSurface({
      resolution: {
        ...resolution,
        session: mergeSessions([managed], [RUN])[0],
        live: managed,
        runs: [RUN],
      },
    })
    await screen.findByTestId('session-narrative')
    const surface = document.querySelector('[data-context]') as HTMLElement
    expect(surface.dataset.context).toBe('open')
    expect(screen.getByTestId('session-context')).toBeInTheDocument()
  } finally {
    useTerminalDrawer.setState({ open: {}, maximized: {} })
  }
})

describe('the terminal drawer', () => {
  // A session with a folder this person may use a terminal in, at 1600 px,
  // where Details is open beside the conversation.
  async function renderWithFolder(width = 1600, height?: number) {
    stubViewportWidth(width, height)
    const folderRun = { ...RUN, workspace_ref: 'ws-main' }
    const managed = live({ attribution: 'managed' })
    renderSurface({
      resolution: {
        ...resolution,
        session: mergeSessions([managed], [folderRun])[0],
        live: managed,
        runs: [folderRun],
      },
    })
    return screen.findByTestId('terminal-drawer')
  }
  const spies: { mockRestore: () => void }[] = []
  beforeEach(() => {
    spies.push(
      vi.spyOn(agentOpsApi, 'getWorkspace').mockResolvedValue({
        workspace_ref: 'ws-main',
        root_path: '/work/main',
        mount_mode: 'rw',
        max_read_bytes: 0,
        dlp_mode: 'off',
        state: 'active',
      }),
      vi.spyOn(agentOpsApi, 'listTerminals').mockResolvedValue({ items: [] }),
    )
  })
  afterEach(() => {
    spies.splice(0).forEach((s) => s.mockRestore())
    resetTerminalGroups()
  })

  it('opens and shuts from the header, as from its key', async () => {
    const user = userEvent.setup()
    spies.push(
      vi
        .spyOn(agentOpsApi, 'startTerminal')
        .mockReturnValue(new Promise(() => {})),
    )
    const drawer = await renderWithFolder()
    const toggle = screen.getByTestId('thread-terminal')
    expect(toggle).toHaveAccessibleName('Terminal drawer')
    expect(toggle).toHaveAttribute('aria-pressed', 'false')
    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-pressed', 'true')
    expect(
      within(drawer).getByRole('button', { name: 'Maximize terminal' }),
    ).toBeInTheDocument()
    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-pressed', 'false')
  })

  it('lies under the whole surface, Details included, so it keeps the width', async () => {
    const drawer = await renderWithFolder()
    const surface = document.querySelector('[data-context]') as HTMLElement
    expect(surface.dataset.context).toBe('open')
    expect(surface).not.toContainElement(drawer)
  })

  it('gives the keyboard back to its toggle when the key that opened it shuts it', async () => {
    spies.push(
      vi
        .spyOn(agentOpsApi, 'startTerminal')
        .mockReturnValue(new Promise(() => {})),
    )
    const drawer = await renderWithFolder()
    fireEvent.keyDown(document.body, { key: 'j', ctrlKey: true })
    const inside = await within(drawer).findByRole('button', {
      name: 'Maximize terminal',
    })
    inside.focus()
    fireEvent.keyDown(inside, { key: 'j', ctrlKey: true })
    await waitFor(() =>
      expect(
        within(drawer).queryByRole('button', { name: 'Maximize terminal' }),
      ).toBeNull(),
    )
    // The focus was in the drawer: it lands on the drawer's own toggle, not on the page.
    expect(
      within(drawer).getByRole('button', { name: /^Terminal/ }),
    ).toHaveFocus()
  })

  // J7.2 (area 4932): at 1600 px with Details open the shell has at least 120 columns. The drawer lies under
  // the whole surface, Details included, so it keeps the sheet's width: 1600 - 248 (navigation) - 8 = 1344 px,
  // less 36 px of padding and 14 px of scrollbar, is 1294 px: 161 columns of an 8 px cell. The browser
  // measure (tput cols, and a printed address that opens on click) is console-first-use.spec.ts.
  it('lies under the whole surface, Details included, so it keeps its columns', async () => {
    const drawer = await renderWithFolder()
    const grid = document.querySelector('[data-context]')!
    expect(grid).not.toBeNull()
    expect(grid.contains(drawer)).toBe(false)
    expect(grid.parentElement!.contains(drawer)).toBe(true)
    expect(
      grid.compareDocumentPosition(drawer) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
  })

  // A phone, and a phone on its side, have no room for the conversation and the terminal
  // together: the message box used to be drawn over the session's header, and the
  // terminal's bar over the "Messages" button.
  it.each([
    [390, 664],
    [360, 740],
    [412, 915],
    [844, 390],
  ])(
    'covers the session at %i x %i until it is shut',
    async (width, height) => {
      spies.push(
        vi
          .spyOn(agentOpsApi, 'startTerminal')
          .mockReturnValue(new Promise(() => {})),
      )
      const drawer = await renderWithFolder(width, height)
      const conversation = document.querySelector(
        '[data-context]',
      ) as HTMLElement
      expect(drawer).not.toHaveAttribute('data-covers')
      fireEvent.keyDown(document.body, { key: 'j', ctrlKey: true })
      await waitFor(() => expect(drawer).toHaveAttribute('data-covers'))
      expect(drawer.className).toMatch(/\babsolute inset-0\b/)
      // What is under it leaves the screen and the keyboard's reach, by the drawer's own mark.
      expect(conversation.className).toContain(
        'group-has-[[data-covers]]/surface:invisible',
      )
      expect(conversation.closest('.group\\/surface')).toContainElement(drawer)
      // It has the whole session already: no button offers to take more.
      expect(
        within(drawer).queryByRole('button', { name: 'Maximize terminal' }),
      ).toBeNull()
      // Its toggle, not the «Terminal actions» menu a phone also shows.
      fireEvent.click(
        within(drawer).getByRole('button', { name: /^Terminal(?! actions)/ }),
      )
      await waitFor(() => expect(drawer).not.toHaveAttribute('data-covers'))
      expect(drawer.className).not.toMatch(/\babsolute\b/)
    },
  )

  it('keeps the conversation beside it where both fit', async () => {
    spies.push(
      vi
        .spyOn(agentOpsApi, 'startTerminal')
        .mockReturnValue(new Promise(() => {})),
    )
    const drawer = await renderWithFolder(1280, 720)
    fireEvent.keyDown(document.body, { key: 'j', ctrlKey: true })
    await within(drawer).findByRole('button', { name: 'Maximize terminal' })
    expect(drawer).not.toHaveAttribute('data-covers')
  })

  it('is a well under the page, its bar a pane above the screen', async () => {
    const drawer = await renderWithFolder()
    expect(drawer).toHaveClass('bg-well')
    expect(drawer.className).not.toContain('bg-frame')
    const toggle = within(drawer).getByRole('button', { name: /^Terminal/ })
    expect(toggle.parentElement?.className).toMatch(/bg-\[var\(--pane/)
  })

  // dev step 3 (J6): a member works in their folder through sessions and files, with no
  // terminal. The member role holds the folder's write and not sessions:terminal:write, the
  // permission the engine's terminal routes ask (modules/sessions terminal_api.go): no drawer,
  // no key opens one, and no terminal is asked for. A developer, who holds it, has the drawer.
  const MEMBER = new Set([
    'sessions:workspace:read',
    'sessions:workspace:write',
    'sessions:run:read',
    'sessions:run:write',
    'sessions:stop:write',
    'sessions:output:read',
    'sessions:live:read',
    'sessions:profile:read',
  ])

  it('draws no terminal for a member, and no key opens one', async () => {
    const was = auth.can
    auth.can = (p: string) => MEMBER.has(p)
    try {
      stubViewportWidth(1600)
      const folderRun = { ...RUN, workspace_ref: 'ws-main' }
      const managed = live({ attribution: 'managed' })
      renderSurface({
        resolution: {
          ...resolution,
          session: mergeSessions([managed], [folderRun])[0],
          live: managed,
          runs: [folderRun],
        },
      })
      await waitFor(() => expect(agentOpsApi.getWorkspace).toHaveBeenCalled())
      expect(screen.queryByTestId('terminal-drawer')).toBeNull()
      expect(screen.queryByTestId('thread-terminal')).toBeNull()
      fireEvent.keyDown(document.body, { key: 'j', ctrlKey: true })
      expect(useTerminalDrawer.getState().open[folderRun.run_ref]).toBeFalsy()
      expect(screen.queryByTestId('terminal-drawer')).toBeNull()
      expect(agentOpsApi.listTerminals).not.toHaveBeenCalled()
    } finally {
      auth.can = was
    }
  })

  it('draws the terminal for a developer, who holds sessions:terminal:write', async () => {
    const was = auth.can
    auth.can = (p: string) => MEMBER.has(p) || p === 'sessions:terminal:write'
    try {
      expect(await renderWithFolder()).toBeInTheDocument()
    } finally {
      auth.can = was
    }
  })
})

describe('session palette actions', () => {
  it('offers no selected-session actions on the new-session screen', () => {
    renderSurface({ starting: true })
    expect(useObjectActionsStore.getState().current).toBeNull()
  })
})

// V12: with Show finished off, the session the person has open keeps its rail row
// when it finishes, and the next/previous-session keys start from that row.
describe('WorkSurface — the open finished session with Show finished off', () => {
  it('walks to the previous session from the open finished one', () => {
    usePreferencesStore.setState({ finishedShown: false })
    const mixed = mergeSessions(
      [
        live({ cc_state: 'ended' }),
        live({ session_ref: 'sess-b', live_ref: 'lr-b' }),
      ],
      [],
    )
    const { onOpen } = renderSurface({
      sessions: mixed,
      resolution: {
        ...resolution,
        session: mixed.find((s) => s.liveRef === 'lr-a')!,
      },
    })
    fireEvent.keyDown(document.body, {
      key: 'ArrowUp',
      altKey: true,
      shiftKey: true,
    })
    expect(onOpen).toHaveBeenCalledTimes(1)
    expect(onOpen).toHaveBeenCalledWith(mixed.find((s) => s.liveRef === 'lr-b'))
  })
})
