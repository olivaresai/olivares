// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THROUGH THE PALETTE. While the engine cannot be reached the line says the actions
// are off, so a verb that writes is off on every path that reaches it, not only in the row's
// menu: the palette lists Archive off with the reason, choosing it sends nothing, and nothing
// is queued to be sent when the engine is back. The real work surface registers the session's
// verbs and the real palette lists them, as in the product; what only reads stays on.
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'
import {
  OfflineActionsContext,
  type OfflineActions,
} from '@/components/ui/offline-actions'
import type { RunDTO } from '@/lib/api/sessions/types'
import { mergeSessions } from '@/features/sessions/provenance'
import { addressOf } from '@/features/sessions/session-address'
import type { SessionResolution } from '@/features/sessions/use-session-resolution'
import { WorkSurface } from '@/features/sessions/work-surface'
import { useClientSettings } from '@/features/settings/preferences'
import { useCommandStore } from '@/stores/command'
import { useObjectActionsStore } from '@/stores/object-actions'
import { CommandMenu } from './command-menu'
import '@/features/sessions/i18n'
import '@/features/agentops/i18n'

// The signed-in person, through the real auth context.
const AUTH = {
  activeRole: 'owner',
  principal: { kind: 'user', user_id: 'u-lena' } as never,
  activeTenant: 'tnt-demo',
  isSuperadmin: false,
}
vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<typeof import('@tanstack/react-router')>()),
  useRouterState: () => ({
    pathname: '/sessions',
    search: { session: 'run:run-a' },
  }),
  useNavigate: () => vi.fn(),
}))
vi.mock('./use-session-rail', () => ({
  useSessionRail: () => ({ groups: [] }),
}))
const ops = vi.hoisted(() => ({ archive: vi.fn(), unarchive: vi.fn() }))
vi.mock('@/lib/api/sessions/api', async (importOriginal) => {
  const real = await importOriginal<typeof import('@/lib/api/sessions/api')>()
  return {
    ...real,
    agentOpsApi: { ...(real.agentOpsApi as object), ...ops },
  }
})
const timeline = vi.hoisted(() => ({
  timelineById: vi.fn(),
  timeline: vi.fn(),
}))
vi.mock('@/features/sessions/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/sessions/api')>()),
  sessionsApi: timeline,
}))

const RUN: RunDTO = {
  process_state: 'stopped',
  peers: [],
  reads_conversation: true,
  reads_agent_transcripts: true,
  run_ref: 'run-a',
  name: 'Quarterly report',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'stopped',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: true,
  critical: false,
  provider_driver: 'claude',
}
const session = mergeSessions([], [RUN])[0]
const resolution: SessionResolution = {
  target: { runRef: 'run-a' },
  session,
  live: undefined,
  runs: [RUN],
  related: [],
  streamStatus: 'open',
  operateUnknown: false,
  observeUnknown: false,
  loading: false,
  grants: { liveRead: true, runRead: true, runWrite: true, runAdmin: false },
}

const OFF: OfflineActions = {
  reason: 'Off while the engine cannot be reached.',
  lineId: 'engine-line',
}

beforeEach(() => {
  vi.clearAllMocks()
  timeline.timelineById.mockResolvedValue({
    items: [],
    has_more: false,
    cursor: '',
  })
  ops.archive.mockResolvedValue({ ...RUN, archived_at: '2026-11-16T12:00:00Z' })
  useObjectActionsStore.setState({ current: null })
  useClientSettings.setState({ keyOverrides: {} })
})
afterEach(() => {
  act(() => useCommandStore.getState().setOpen(false))
  onlineManager.setOnline(true)
})

/** The thread of a writable session and the palette, under the shell's offline state. */
const thread = (offline: OfflineActions) => (
  <OfflineActionsContext.Provider value={offline}>
    <WorkSurface
      sessions={[session]}
      loading={false}
      address={{
        address: addressOf(session),
        pane: 'narrative',
        evidence: 'checks',
      }}
      resolution={resolution}
      pinned={new Set()}
      onTogglePin={vi.fn()}
      onOpen={vi.fn()}
      onPane={vi.fn()}
      onEvidence={vi.fn()}
      onOpenDetail={vi.fn()}
    />
    <CommandMenu />
  </OfflineActionsContext.Provider>
)

/** The engine is gone and so is the network (TanStack pauses writes then, to send them on
 * reconnect). The returned `reconnect` brings both back. */
function renderOfflineThread() {
  onlineManager.setOnline(false)
  const { rerender } = renderIntel(thread(OFF), { auth: AUTH })
  act(() => useCommandStore.getState().setOpen(true))
  return {
    reconnect: async () => {
      act(() => {
        onlineManager.setOnline(true)
        rerender(thread(null))
      })
      // Long enough for a write paused offline to be sent by TanStack's resume.
      await new Promise((resolve) => setTimeout(resolve, 50))
    },
  }
}

it('lists Archive off with the reason, and choosing it sends nothing, also after the reconnect', async () => {
  const user = userEvent.setup()
  const { reconnect } = renderOfflineThread()
  const archive = await screen.findByTestId('palette-object-archive')
  expect(archive).toHaveAttribute('aria-disabled', 'true')
  expect(archive).toHaveTextContent(OFF!.reason)

  await user.click(archive)
  await reconnect()
  expect(ops.archive).not.toHaveBeenCalled()
  expect(ops.unarchive).not.toHaveBeenCalled()
})

// The verb itself refuses: whatever draws it (the menu, the palette, a later caller), its
// `run` sends nothing while the engine cannot be reached and queues nothing for the reconnect.
it('refuses the registered Archive verb at its invocation, and does not replay it on reconnect', async () => {
  const { reconnect } = renderOfflineThread()
  await screen.findByTestId('palette-object-archive')
  const verb = useObjectActionsStore
    .getState()
    .current!.actions.find((action) => action.id === 'archive')!
  act(() => verb.run())
  await reconnect()
  expect(ops.archive).not.toHaveBeenCalled()

  // Back online, the same verb archives once: the refusal held nothing back.
  act(() => verb.run())
  await waitFor(() => expect(ops.archive).toHaveBeenCalledTimes(1))
  expect(ops.archive).toHaveBeenCalledWith('run-a', { tenant: 'tnt-demo' })
})

it('keeps on what only reads or copies', async () => {
  renderOfflineThread()
  await screen.findByTestId('palette-object-archive')
  for (const id of ['copyLink', 'copyId', 'copyTranscript', 'exportMarkdown'])
    expect(screen.getByTestId(`palette-object-${id}`)).not.toHaveAttribute(
      'aria-disabled',
      'true',
    )
  for (const id of ['rename', 'pin'])
    expect(screen.getByTestId(`palette-object-${id}`)).toHaveAttribute(
      'aria-disabled',
      'true',
    )
})
