// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ON A SESSION, THE PALETTE OPENS ON THAT SESSION ( F1). The thread in front is the
// palette's object: ⌘K lists the session menu's own verbs first, under the session's
// title, each with the key the person has for it, and its first entry acts on that
// session. The real work surface and the real palette are rendered together, so the
// session can only reach the palette the way the product sends it.
import { act, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { DEFAULT_AUTH, renderIntel } from '@/test/intel'
import type { RunDTO } from '@/lib/api/sessions/types'
import { mergeSessions } from '@/features/sessions/provenance'
import { addressOf } from '@/features/sessions/session-address'
import type { SessionResolution } from '@/features/sessions/use-session-resolution'
import { WorkSurface } from '@/features/sessions/work-surface'
import { setKeyOverride } from '@/lib/keybindings/effective'
import { useClientSettings } from '@/features/settings/preferences'
import { useCommandStore } from '@/stores/command'
import { useObjectActionsStore } from '@/stores/object-actions'
import { CommandMenu } from './command-menu'
import '@/features/sessions/i18n'
import '@/features/agentops/i18n'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    ...DEFAULT_AUTH,
    principal: { kind: 'user', user_id: 'u-lena' },
    activeTenant: 'tnt-demo',
    isSuperadmin: false,
  }),
}))
const routing = vi.hoisted(() => ({
  navigate: vi.fn(),
  location: { pathname: '/sessions', search: { session: 'run:run-a' } },
}))
vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<typeof import('@tanstack/react-router')>()),
  useRouterState: () => routing.location,
  useNavigate: () => routing.navigate,
}))
vi.mock('./use-session-rail', () => ({
  useSessionRail: () => ({ groups: [] }),
}))
const ops = vi.hoisted(() => ({ rename: vi.fn() }))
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

beforeEach(() => {
  vi.clearAllMocks()
  timeline.timelineById.mockResolvedValue({
    items: [],
    has_more: false,
    cursor: '',
  })
  ops.rename.mockResolvedValue({ ...RUN, name: 'Board summary' })
  useObjectActionsStore.setState({ current: null })
  useClientSettings.setState({ keyOverrides: {} })
})
afterEach(() => {
  act(() => useCommandStore.getState().setOpen(false))
})

function renderThread() {
  const rendered = renderIntel(
    <>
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
    </>,
  )
  act(() => useCommandStore.getState().setOpen(true))
  return rendered
}

/** The palette's first group: its heading and its entries, in order. */
function firstGroup() {
  const list = screen.getByRole('listbox')
  const group = list.querySelector<HTMLElement>('[cmdk-group]')!
  const heading = group.querySelector('[cmdk-group-heading]')?.textContent
  const entries = within(group).getAllByRole('option')
  return { heading, entries }
}

it("lists the open session's actions first, with their keys", async () => {
  renderThread()
  await screen.findByText('For Quarterly report')
  const { heading, entries } = firstGroup()
  expect(heading).toBe('For Quarterly report')
  expect(entries.map((entry) => entry.textContent)).toEqual([
    'Rename…',
    'PinP',
    'Archive',
    'Copy link',
    'Copy session id',
    'Copy transcript',
    'Export as Markdown',
  ])
  // The key is the person's own: a pin key changed in Settings › Keyboard shows here.
  act(() => void setKeyOverride('rail.pin|railFocused', 'Alt+p'))
  act(() => useCommandStore.getState().setOpen(false))
  act(() => useCommandStore.getState().setOpen(true))
  const pin = (await screen.findAllByRole('option')).find((o) =>
    o.textContent?.startsWith('Pin'),
  )!
  expect(
    Array.from(pin.querySelectorAll('kbd'), (kbd) => kbd.textContent),
  ).toEqual(['Alt', 'P'])
})

it('acts on that session from its first entry', async () => {
  const user = userEvent.setup()
  renderThread()
  await screen.findByText('For Quarterly report')
  await user.keyboard('{Enter}')
  const dialog = await screen.findByRole('dialog', { name: 'Rename session' })
  const name = within(dialog).getByRole('textbox', { name: 'Name' })
  await user.clear(name)
  await user.type(name, 'Board summary{Enter}')
  expect(ops.rename).toHaveBeenCalledWith('run-a', 'Board summary', {
    tenant: 'tnt-demo',
  })
})

// The thread bar names the same keys: Pin in its `⋯` menu, and the Details toggle's
// tooltip, each as the person has them.
it("shows the person's keys in the thread bar's menu and the Details tooltip", async () => {
  const user = userEvent.setup()
  renderThread()
  act(() => useCommandStore.getState().setOpen(false))
  act(() => void setKeyOverride('rail.pin|railFocused', 'Alt+p'))
  await user.click(screen.getByTestId('narrative-menu'))
  const pin = await screen.findByRole('menuitem', { name: /^Pin/ })
  expect(
    Array.from(pin.querySelectorAll('kbd'), (kbd) => kbd.textContent),
  ).toEqual(['Alt', 'P'])
  await user.keyboard('{Escape}')
  act(() => screen.getByTestId('context-toggle').focus())
  expect((await screen.findByRole('tooltip')).textContent).toBe(
    'Session detailsCtrlAltB',
  )
})
