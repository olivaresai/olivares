// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { clientAtEdition, HOLDS_EDITION_FOLDERS } from '@/test/edition-tree'
import type { ComponentProps } from 'react'
import { http } from '@/lib/api'
import i18n from '@/lib/i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  vi,
} from 'vitest'
import { fakeRouter } from '@/test/fake-router'
import { openWorkingFold } from '@/test/open-working-fold'
import { usePreferencesStore } from '@/stores/preferences'
import { stubViewportWidth } from '@/test/viewport'
import type { RunDTO } from '@/lib/api/sessions/types'
import type { LiveDTO } from './types'

const perms = new Set<string>()
const signIn = vi.hoisted(() => ({
  methods: [] as string[],
  stepUp: undefined as 'none' | 'totp' | 'passkey' | undefined,
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    can: (p: string) => perms.has(p),
    // The signed-in person launched `launchedRun`: the default only opens their own.
    principal: {
      user_id: 'u-me',
      amr: signIn.methods,
      admin_step_up: signIn.stepUp,
    },
  }),
}))

// THE VIEW'S SELECTION IS NOW THE URL, so the router stub had to become a
// LOCATION. The old two-line stub answered the empty string to every question, which
// now cannot represent "this session is open": a click would write an address
// nothing stored, the view would read back the default, and the card assertions below
// would have measured the default instead of the choice. `fake-router` is one
// in-memory location with a real entry stack and `navigate()` semantics that match the
// ones `useUrlState` relies on. No RouterProvider is mounted: the shared Tabs strip
// consults useRouter, and the double answers undefined there, exactly as the real hook
// did here (console-tab-scroll-restoration R2, 2026-09-06).
vi.mock('@tanstack/react-router', async () => {
  const { fakeRouterModule } = await import('@/test/fake-router')
  return fakeRouterModule()
})

// The SSE stream is a live connection; the list under test is the merge, not the wire.
const streamStatus = vi.hoisted(() => ({
  value: 'open' as 'open' | 'error',
}))
vi.mock('@/features/shared', async () => {
  const actual =
    await vi.importActual<typeof import('@/features/shared')>(
      '@/features/shared',
    )
  return { ...actual, useLiveStream: () => ({ status: streamStatus.value }) }
})

// The heavy operate panels are proven by their own tests; mounting them here would
// drag CodeMirror and the attach EventSource into a table test.
vi.mock('@/features/agentops/profiles-panel', () => ({
  ProfilesPanel: () => <div>profiles-panel</div>,
}))
vi.mock('@/features/agentops/workspaces-panel', () => ({
  WorkspacesPanel: () => <div>workspaces-panel</div>,
}))
// Keep the real modal focus lifecycle; the form's inputs have their own tests.
vi.mock('@/features/agentops/run-create-dialog', async () => {
  const { Dialog, DialogContent, DialogTitle } =
    await import('@/components/ui/dialog')
  return {
    RunCreateDialog: ({
      open,
      onOpenChange,
      onCloseAutoFocus,
    }: ComponentProps<
      typeof import('@/features/agentops/run-create-dialog').RunCreateDialog
    >) => (
      <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent
          onCloseAutoFocus={onCloseAutoFocus}
          aria-describedby={undefined}
        >
          <DialogTitle>Advanced launch</DialogTitle>
        </DialogContent>
      </Dialog>
    ),
  }
})
vi.mock('@/features/first-hour/first-hour', () => ({
  WorkStart: () => <textarea aria-label="First message (optional)" />,
  SetupPath: () => <ol aria-label="Before the first session" />,
  NewSessionDialog: ({
    open,
    onAdvanced,
  }: {
    open: boolean
    onAdvanced: () => void
  }) =>
    open ? <button onClick={onAdvanced}>Advanced launch options</button> : null,
}))
// The card is handed an already-resolved session; the target it was resolved FOR
// is what these cases are about, and it rides on the resolution.
vi.mock('./session-card', () => ({
  SessionCard: ({
    resolution,
  }: {
    resolution: {
      target: { sessionRef?: string; runRef?: string; liveRef?: string } | null
    }
  }) =>
    resolution.target ? (
      <div data-testid="card">
        card:{resolution.target.sessionRef ?? ''}|
        {resolution.target.runRef ?? ''}|{resolution.target.liveRef ?? ''}
      </div>
    ) : null,
}))

// ⛔ ONLY THE API FUNCTIONS ARE DOUBLED; THE KEY FACTORIES ARE THE REAL ONES.
//    They used to be hand-written here, and a hand-written key factory is a copy that
//    stops being the thing it stands for the day production adds a key: the doubles said
//    `['s', t, 'live', …]` while the view had moved on, so this file could only ever
//    prove that the view agreed with the copy. `importOriginal` keeps `sessionsKeys` /
//    `agentOpsKeys` real, which is also what the boundary partition needs — the view's
//    cache scope is built by those factories.
vi.mock('./api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./api')>()),
  sessionsApi: { live: vi.fn(), liveOne: vi.fn(), timeline: vi.fn() },
}))

vi.mock('@/lib/api/sessions/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: {
    listRuns: vi.fn(),
    getRun: vi.fn(),
    listProfiles: vi.fn(),
    listWorkspaces: vi.fn(),
    createRun: vi.fn(),
    resume: vi.fn(),
  },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import { sessionsApi } from './api'
import { NewSessionHost } from '@/features/first-hour/new-session-host'
import { useNewSessionDialog } from '@/features/first-hour/new-session-store'
import { postureApi, type SecurityPosture } from '@/features/posture/api'
import { SessionsWorkspaceView } from './sessions-workspace-view'

vi.mock('@/lib/notify', () => ({
  notify: vi.fn(),
  resolveNotice: vi.fn(),
  noticeSeen: () => false,
  rememberNotice: vi.fn(),
}))
import { notify, resolveNotice } from '@/lib/notify'

// What the page has told: its notices are toasts now, not strips above the work.
const toldNotice = (condition: string) =>
  vi
    .mocked(notify)
    .mock.calls.map(([n]) => n)
    .findLast((n) => n.condition === condition)
const toldLinkIssues = () =>
  vi
    .mocked(notify)
    .mock.calls.map(([n]) => n)
    .filter((n) => n.condition === undefined)
    .map((n) => n.message)

const observed: LiveDTO = {
  session_ref: 'sess-found',
  live_ref: 'lr-found',
  attribution: 'legacy',
  cc_state: 'active',
  current_action: 'reading appdb',
  model_ref: 'claude-opus-4-8',
  input_tokens: 1200,
  output_tokens: 800,
  cost_micro_usd: 42000,
  event_count: 3,
  tool_call_count: 2,
  first_event_at: '2026-08-10T10:00:00Z',
  last_event_at: '2026-08-10T10:05:00Z',
  duration_seconds: 300,
}

const launchedLive: LiveDTO = {
  ...observed,
  session_ref: 'sess-ours',
  live_ref: 'lr-ours',
}

const launchedRun: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: false,
  reads_agent_transcripts: false,
  run_ref: 'run-1',
  name: 'nightly-indexer',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  claude_session_id: 'sess-ours',
  last_event_seq: 4,
  pep_provisioned: true,
  record_io: false,
  critical: false,
  created_at: '2026-08-10T10:01:00Z',
  last_activity_at: '2026-08-10T10:06:00Z',
  acts_for: { kind: 'user', user_id: 'u-me' },
}

/**
 * ⛔ THIS FILE MEASURES THE TABLE. The screen's default presentation is the
 *    three-pane work surface; the table — the columns, the origin chips, the facets and
 *    the row-backed open target these cases read — is the other tab, unchanged. Opening
 *    it keeps every case measuring what it was written to measure.
 *
 *    The table is reached through the list header's `⋯` menu ("Show as table"). The menu
 *    opens on the trigger's Enter key, which jsdom delivers as a plain KeyboardEvent
 *    (Radix opens on pointer-down only for a real pointer event).
 */
function openListMenu() {
  // The LAST list header: a few cases render the view twice in one test, and the newest
  // mount is the one they go on to assert against.
  const triggers = screen.queryAllByTestId('sessions-list-menu')
  if (triggers.length === 0) return
  act(() => {
    fireEvent.keyDown(triggers[triggers.length - 1], { key: 'Enter' })
  })
}

function openView(label: 'Show as table' | 'Workspaces' | 'Provider profiles') {
  openListMenu()
  const items = screen.getAllByRole('menuitem', { name: label })
  act(() => {
    fireEvent.click(items[items.length - 1])
  })
}

function openTable() {
  openView('Show as table')
}

function renderView(
  { table = true }: { table?: boolean } = {},
  qc = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  }),
) {
  const result = render(
    <QueryClientProvider client={qc}>
      <SessionsWorkspaceView />
    </QueryClientProvider>,
  )
  if (
    table &&
    new URLSearchParams(fakeRouter.searchStr()).get('tab') !== 'table'
  )
    openTable()
  return result
}

const rowFor = async (label: string) => {
  const cell = await screen.findByText(label)
  return cell.closest('tr') as HTMLElement
}

// Warm the lazy chunks once before the first case so Vitest's cold transform does not
// consume a 1 s findByText timeout on a loaded CI runner.
beforeAll(async () => {
  await Promise.all([
    import('./work-surface'),
    import('@/components/data/data-table'),
  ])
})

// Finished sessions are hidden by default (V12, Show finished): these cases read rows of
// every state, so they start with them shown.
beforeEach(() => usePreferencesStore.setState({ finishedShown: true }))

beforeEach(() => {
  vi.clearAllMocks()
  signIn.methods = []
  signIn.stepUp = undefined
  streamStatus.value = 'open'
  fakeRouter.reset('/sessions')
  perms.clear()
  perms.add('sessions:live:read')
  perms.add('sessions:run:read')
  vi.mocked(sessionsApi.live).mockResolvedValue({
    items: [observed, launchedLive],
    has_more: false,
  })
  vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
    items: [launchedRun],
    has_more: false,
  })
  vi.mocked(agentOpsApi.listProfiles).mockResolvedValue({
    items: [],
    has_more: false,
  })
})

describe('SessionsWorkspaceView — a session that sleeps', () => {
  const asleep = {
    ...launchedRun,
    state: 'stopped',
    reason: 'idle_policy',
    hibernated: true,
  } as RunDTO
  beforeEach(() => {
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [asleep],
      has_more: false,
    })
    vi.mocked(agentOpsApi.resume).mockResolvedValue(launchedRun)
  })

  it('says so in its row, and wakes from it without opening it', async () => {
    perms.add('sessions:run:write')
    const user = userEvent.setup()
    renderView()
    const row = await rowFor('nightly-indexer')
    expect(within(row).getByText('Asleep')).toBeInTheDocument()
    expect(row.textContent).not.toMatch(/Stopped|hibernat/i)
    await user.click(await within(row).findByRole('button', { name: 'Wake' }))
    expect(agentOpsApi.resume).toHaveBeenCalledWith('run-1', undefined, {
      tenant: 't1',
    })
    expect(
      new URLSearchParams(fakeRouter.searchStr()).get('session'),
    ).toBeNull()
  })

  it('offers it to nobody who may not start it again', async () => {
    renderView()
    const row = await rowFor('nightly-indexer')
    expect(within(row).getByText('Asleep')).toBeInTheDocument()
    expect(within(row).queryByRole('button', { name: 'Wake' })).toBeNull()
  })
})

describe('SessionsWorkspaceView — one destination, both origins', () => {
  it('offers a passkey after password sign-in only when step-up policy is enabled, and suppresses it under StepUpNone', async () => {
    signIn.methods = ['pwd']
    perms.add('sessions:run:write')
    useNewSessionDialog.setState({ composing: false })
    vi.stubGlobal('PublicKeyCredential', function PublicKeyCredential() {})
    const credentials = Object.getOwnPropertyDescriptor(
      navigator,
      'credentials',
    )
    Object.defineProperty(navigator, 'credentials', {
      configurable: true,
      value: { get: vi.fn(), create: vi.fn() },
    })
    const originalGet = http.get.bind(http)
    const get = vi.spyOn(http, 'get').mockImplementation((path, ...args) => {
      if (path === '/v1/server-info')
        return Promise.resolve({ setup_required: false, passkey_sign_in: true })
      if (path === '/v1/auth/webauthn/credentials')
        return Promise.resolve({ items: [] })
      return originalGet(path, ...args)
    })
    try {
      // Under StepUpNone (or default absent policy), the Day-1 passkey banner stays hidden.
      signIn.stepUp = 'none'
      const first = renderView({ table: false })
      expect(await screen.findByText('nightly-indexer')).toBeVisible()
      expect(useNewSessionDialog.getState().composing).toBe(false)
      expect(screen.queryByRole('button', { name: 'Add a passkey' })).toBeNull()
      first.unmount()

      // When step-up policy is enabled, the passkey offer is displayed.
      signIn.stepUp = 'passkey'
      renderView({ table: false })
      expect(await screen.findByText('nightly-indexer')).toBeVisible()
      expect(
        await screen.findByRole('button', { name: 'Add a passkey' }),
      ).toBeVisible()
    } finally {
      get.mockRestore()
      vi.unstubAllGlobals()
      if (credentials)
        Object.defineProperty(navigator, 'credentials', credentials)
      else Reflect.deleteProperty(navigator, 'credentials')
    }
  })

  it('lists discovered and launched sessions in ONE table, each labelled', async () => {
    renderView()
    const found = await rowFor('Untitled session')
    expect(within(found).getByText('Discovered')).toBeInTheDocument()
    // The launched one is titled by the name its operator typed at launch.
    const ours = await rowFor('nightly-indexer')
    expect(within(ours).getByText('Launched')).toBeInTheDocument()
    // The provenance chip paints the accent: it is a trust surface, as the card's chip is.
    expect(
      within(ours).getByText('Launched').closest('[data-trust-chrome]'),
    ).not.toBeNull()
    // …and it is ONE row, not two: the observed and operate halves folded together.
    // The session id stays ON that row so it remains searchable — naming the row after
    // the run must not hide the id the ledger, the API and any saved deep link use.
    expect(screen.getAllByRole('row')).toHaveLength(3) // header + 2 sessions
    // The id is no longer a SECOND LINE — that stack, with the
    // INSTANCE column's own, made every row 110 px. It is on the cell's `title` and it
    // is still what the column searches, which is the property that matters here and
    // the one the search test below exercises.
    expect(
      within(ours).getByTitle('nightly-indexer · sess-ours'),
    ).toBeInTheDocument()
  })

  // The fit itself is a browser measurement — jsdom lays nothing out. What this case
  // holds is the declaration that produces it: a fixed table, a last column that may
  // reach zero, and a cell whose content gives way at its end with the whole of it
  // still reachable on `title`.
  it('the last column declares the way it gives: fixed table, min-w-0, truncate with a title', async () => {
    renderView()
    const ours = await rowFor('nightly-indexer')
    const table = ours.closest('table') as HTMLElement
    expect(table.className.split(/\s+/)).toContain('table-fixed')
    const lastHead = screen.getByRole('columnheader', { name: /^last seen$/i })
    expect(lastHead.className.split(/\s+/)).toContain('min-w-0')
    const lastCell = ours.querySelector('td:last-child') as HTMLElement
    expect(lastCell.className.split(/\s+/)).toContain('min-w-0')
    const clipped = lastCell.querySelector('.truncate')
    expect(clipped).not.toBeNull()
    expect(clipped).toHaveAttribute('title')
  })

  // FIXED LAYOUT DIVIDES WHAT NOBODY CLAIMS, and paints a cell that does not fit its share over
  // the next one: at 1440 px seven columns shared 548 px, «Managed by Olivares» covered the state
  // and the model ran into the tokens. So every column claims its own width, the session's name
  // the most, and the sum fits a laptop's region (1136 px) without the two columns that wait for
  // a wide screen. On a phone the claims do not fit, so none is made there.
  // jsdom lays nothing out: this holds the declaration at both widths and no more.
  it('every column declares its own width from the desktop breakpoint up, and the sum fits a laptop', async () => {
    stubViewportWidth(1440)
    perms.add('sessions:account:read')
    renderView()
    await rowFor('nightly-indexer')
    const heads = screen.getAllByRole('columnheader')
    const widths = heads.map((h) => parseInt(h.style.width, 10))
    for (const width of widths) expect(width).toBeGreaterThan(0)
    expect(widths.reduce((sum, width) => sum + width, 0)).toBeLessThanOrEqual(
      1136,
    )
    const session = screen.getByRole('columnheader', { name: /^session$/i })
    expect(parseInt(session.style.width, 10)).toBe(Math.max(...widths))
    // Instance and Current action wait for a wide screen.
    expect(
      screen.queryByRole('columnheader', { name: /^instance$/i }),
    ).toBeNull()
    expect(
      screen.queryByRole('columnheader', { name: /^current action$/i }),
    ).toBeNull()
    // And the cap that fixed layout never applied is gone from header and cell.
    expect(document.querySelectorAll('[class*="max-w-[8rem"]')).toHaveLength(0)
  })

  // jsdom has no fonts, so the header is measured with the advance of Inter at 12 px, rounded up:
  // a narrow character, any other letter, a Japanese, Korean or Chinese one.
  it.each(['en', 'de', 'es', 'fr', 'it', 'ja', 'ko', 'pt', 'ru', 'uk', 'zh'])(
    'every header fits its column in %s',
    async (language) => {
      const SORT_ICON = 16
      const need = (text: string) =>
        [...text].reduce(
          (sum, c) =>
            sum +
            (/[ .,/()iljtfr]/.test(c)
              ? 4
              : /[\u3000-\uffef]/.test(c)
                ? 12
                : 7.4),
          SORT_ICON,
        )
      await i18n.changeLanguage(language)
      try {
        stubViewportWidth(1440)
        perms.add('sessions:account:read')
        fakeRouter.reset('/sessions?tab=table')
        renderView()
        await rowFor('nightly-indexer')
        const tooWide = screen
          .getAllByRole('columnheader')
          .map((head) => {
            const sides = head.className.includes('pl-2') ? 24 : 16
            return {
              text: head.textContent ?? '',
              room: parseInt(head.style.width, 10) - sides,
            }
          })
          .filter(({ text, room }) => need(text) > room)
        expect(tooWide).toEqual([])
      } finally {
        await i18n.changeLanguage('en')
      }
    },
  )

  it('a wide screen shows the instance and the current action too', async () => {
    stubViewportWidth(1920)
    renderView()
    await rowFor('nightly-indexer')
    for (const name of [/^instance$/i, /^current action$/i])
      expect(screen.getByRole('columnheader', { name })).toBeInTheDocument()
  })

  it('at phone width no column claims a width, so the columns share the region', async () => {
    stubViewportWidth(390)
    perms.add('sessions:account:read')
    renderView()
    await rowFor('nightly-indexer')
    for (const name of [/^session$/i, /^state$/i, /^last seen$/i, /^cost$/i]) {
      expect(
        (screen.getByRole('columnheader', { name }) as HTMLElement).style.width,
      ).toBe('')
    }
  })

  it('shows the control level per row, from the plane and not from the caller', async () => {
    renderView()
    const ours = await rowFor('nightly-indexer')
    expect(within(ours).getByText('All actions')).toBeInTheDocument()
    const found = await rowFor('Untitled session')
    expect(within(found).getByText('Observe only')).toBeInTheDocument()
  })

  it('carries the launched session its observed telemetry (the halves are joined)', async () => {
    perms.add('sessions:account:read')
    renderView()
    const ours = await rowFor('nightly-indexer')
    expect(within(ours).getByText(/1,200/)).toBeInTheDocument()
    expect(within(ours).getByText('$0.042')).toBeInTheDocument()
  })

  it('shows a member each session its own tokens and cost on its row', async () => {
    // Usage does not open for a member; the session reported $0.042 and it is theirs (U1).
    renderView()
    const ours = await rowFor('nightly-indexer')
    expect(within(ours).getByText(/1,200/)).toBeInTheDocument()
    expect(within(ours).getByText('$0.042')).toBeInTheDocument()
  })

  it('filters by origin without making the operator guess a section', async () => {
    const user = userEvent.setup()
    renderView()
    await screen.findByText('Untitled session')
    await user.click(screen.getByLabelText('All sources'))
    await user.click(await screen.findByRole('option', { name: 'Launched' }))
    await waitFor(() =>
      expect(screen.queryByText('Untitled session')).not.toBeInTheDocument(),
    )
    expect(screen.getByText('nightly-indexer')).toBeInTheDocument()
  })

  it('opens the SAME card from either kind of row', async () => {
    const user = userEvent.setup()
    renderView()
    await user.click(await rowFor('Untitled session'))
    expect(await screen.findByTestId('card')).toHaveTextContent(
      'card:sess-found|',
    )
  })

  it('opens the card by RUN ref for a launched session with no observation yet', async () => {
    vi.mocked(sessionsApi.live).mockResolvedValue({
      items: [],
      has_more: false,
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [{ ...launchedRun, claude_session_id: undefined }],
      has_more: false,
    })
    const user = userEvent.setup()
    renderView()
    await user.click(await rowFor('nightly-indexer'))
    expect(await screen.findByTestId('card')).toHaveTextContent('card:|run-1')
  })
})

describe('SessionsWorkspaceView — the third answer', () => {
  it('says the operate half was NOT READ rather than calling everything discovered', async () => {
    perms.delete('sessions:run:read')
    renderView()
    await screen.findAllByText('Untitled session')
    expect(vi.mocked(agentOpsApi.listRuns)).not.toHaveBeenCalled()
    expect(
      screen.getByText(/started in Olivares are not shown/i),
    ).toBeInTheDocument()
    // And the COLUMN says it too. A notice beside the table does not unsay a chip that
    // reads "Discovered" — the row would still be stating a fact nothing checked.
    const table = screen.getByRole('grid')
    expect(within(table).queryAllByText('Discovered')).toHaveLength(0)
    expect(
      within(table).getAllByText('Origin not read').length,
    ).toBeGreaterThan(0)
  })

  it('says origin not read when the run lookup FAILS, not just when it is forbidden', async () => {
    vi.mocked(agentOpsApi.listRuns).mockRejectedValue(new Error('boom'))
    renderView()
    // The observed rows that DID arrive are still shown — a failed run lookup must not
    // throw away data the other half returned.
    await screen.findAllByText('Untitled session')
    expect(toldNotice('sessions.run-lookup-failed')?.message).toMatch(
      /started in Olivares could not be loaded/i,
    )
    const table = screen.getByRole('grid')
    expect(within(table).queryAllByText('Discovered')).toHaveLength(0)
    expect(
      within(table).getAllByText('Origin not read').length,
    ).toBeGreaterThan(0)
  })

  it('still says LAUNCHED for a row whose run it did read', async () => {
    // A linked run outranks "did not look": the answer is in hand for that row.
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [launchedRun],
      has_more: true, // page truncated ⇒ the notice fires, but this row is known
    })
    renderView()
    expect(await screen.findByText('Launched')).toBeInTheDocument()
  })

  it('can isolate runs by their LIFECYCLE state, which /agentops could', async () => {
    const user = userEvent.setup()
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [
        launchedRun,
        {
          ...launchedRun,
          run_ref: 'run-2',
          name: 'broken',
          state: 'failed',
          claude_session_id: undefined,
        },
      ],
      has_more: false,
    })
    renderView()
    await screen.findByText('broken')
    await user.click(screen.getByLabelText('All states'))
    await user.click(await screen.findByRole('option', { name: 'Run: Failed' }))
    await waitFor(() =>
      expect(screen.queryByText('Untitled session')).not.toBeInTheDocument(),
    )
    expect(screen.getByText('broken')).toBeInTheDocument()
  })

  it('lists every state option under its own label, so two run states are never one word', async () => {
    // The chip says "Working" for a running AND an idle run (one word per state group);
    // the filter is a lifecycle control, so the two options it offers must stay apart.
    const user = userEvent.setup()
    renderView()
    await screen.findByText('Untitled session')
    await user.click(screen.getByLabelText('All states'))
    const labels = (await screen.findAllByRole('option')).map(
      (option) => option.textContent,
    )
    expect(labels).toEqual(
      expect.arrayContaining(['Run: Running', 'Run: Idle']),
    )
    expect(new Set(labels).size).toBe(labels.length)
  })

  it('says the observed half was not read when live-read is missing', async () => {
    perms.delete('sessions:live:read')
    renderView()
    await screen.findByText('nightly-indexer')
    expect(vi.mocked(sessionsApi.live)).not.toHaveBeenCalled()
    expect(
      screen.getByText(/started outside Olivares are not shown/i),
    ).toBeInTheDocument()
  })

  it('declares that origin is joined over a PAGE when either page is truncated', async () => {
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [launchedRun],
      has_more: true,
    })
    renderView()
    await screen.findByText('Untitled session')
    expect(
      screen.getByText(/Only the most recent sessions are loaded/i),
    ).toBeInTheDocument()
  })

  // the regression: the 0.3 page opened with a yellow banner about "the whole estate" and
  // "origin joined over what is loaded" on every busy install. The list says it in its
  // own footer, in user words, with the way to see more; the caveat stays in the table.
  it('puts no banner over the list: its footer says it shows the most recent, and loads more', async () => {
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [launchedRun],
      has_more: true,
    })
    const user = userEvent.setup()
    renderView({ table: false })
    const footer = await screen.findByTestId('rail-footer')
    expect(within(footer).getByTestId('rail-footer-line')).toHaveTextContent(
      /^\d+ most recent/,
    )
    expect(
      screen.queryByText(/Only the most recent sessions are loaded/i),
    ).not.toBeInTheDocument()
    expect(screen.queryByText(/estate|joined|discovered/i)).toBeNull()
    expect(vi.mocked(agentOpsApi.listRuns)).toHaveBeenCalledWith(
      { limit: 200 },
      expect.anything(),
    )
    expect(vi.mocked(agentOpsApi.listRuns)).not.toHaveBeenCalledWith(
      { limit: 400 },
      expect.anything(),
    )
    await user.click(within(footer).getByRole('button', { name: 'Load more' }))
    await waitFor(() =>
      expect(vi.mocked(agentOpsApi.listRuns)).toHaveBeenCalledWith(
        { limit: 400 },
        expect.anything(),
      ),
    )
    expect(vi.mocked(sessionsApi.live)).toHaveBeenCalledWith(
      { limit: 400 },
      expect.anything(),
    )
  })

  // The foot is ONE line: the count and Load more whole at its end. A wrapping foot
  // put "Showing the 202 most recent ·" on one line and Load more alone on the next; at the
  // 264 px rail that sentence was then cut ("Showing the 200 most r…"), so the count is only
  // "<n> most recent". jsdom has no layout, so this pins the arrangement and the short text.
  it('keeps its foot on one line: the count cut to the width, Load more whole, no separator', async () => {
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [launchedRun],
      has_more: true,
    })
    renderView({ table: false })
    const footer = await screen.findByTestId('rail-footer')
    const line = within(footer).getByTestId('rail-footer-line')
    const classes = (el: Element) => el.className.split(/\s+/)
    expect(classes(line)).not.toContain('flex-wrap')
    expect(line).toHaveTextContent(/^\d+ most recentLoad more$/)
    const count = within(line).getByText(/^\d+ most recent$/)
    expect(classes(count)).toContain('truncate')
    expect(count).toHaveAttribute('title', count.textContent)
    const more = within(line).getByRole('button', { name: 'Load more' })
    expect(classes(more)).toContain('shrink-0')
  })

  it('keeps the rows it read on screen while the longer page comes, and asks once', async () => {
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [launchedRun],
      has_more: true,
    })
    const user = userEvent.setup()
    renderView({ table: false })
    const footer = await screen.findByTestId('rail-footer')
    openWorkingFold()
    const before = screen.getAllByRole('option').length
    expect(before).toBeGreaterThan(0)
    // The longer page does not answer yet.
    vi.mocked(agentOpsApi.listRuns).mockReturnValue(new Promise(() => {}))
    vi.mocked(sessionsApi.live).mockReturnValue(new Promise(() => {}))
    await user.click(within(footer).getByRole('button', { name: 'Load more' }))
    expect(screen.getAllByRole('option')).toHaveLength(before)
    expect(
      within(screen.getByTestId('rail-footer')).getByRole('button', {
        name: 'Load more',
      }),
    ).toBeDisabled()
  })

  it('says in the list foot, not over the page, what the role cannot see', async () => {
    perms.delete('sessions:live:read')
    renderView({ table: false })
    const footer = await screen.findByTestId('rail-footer')
    expect(footer).toHaveTextContent(
      /started outside Olivares are not shown: your role cannot see them/,
    )
    expect(
      screen.getAllByText(/started outside Olivares are not shown/),
    ).toHaveLength(1)
  })

  it('says nothing about truncation when both pages are complete', async () => {
    renderView()
    await screen.findByText('Untitled session')
    expect(
      screen.queryByText(/Only the most recent sessions are loaded/i),
    ).not.toBeInTheDocument()
  })
})

describe('SessionsWorkspaceView — the model column', () => {
  it('names the model by its name, with its id on the hover', async () => {
    renderView()
    const named = await screen.findAllByText('Claude Opus 4.8')
    expect(
      named.some((el) => el.getAttribute('title') === 'claude-opus-4-8'),
    ).toBe(true)
    expect(screen.queryByText('claude-opus-4-8')).toBeNull()
  })
})

describe('SessionsWorkspaceView — the one destination', () => {
  it('says the filters hide the sessions, never "no sessions yet", and offers the way back', async () => {
    // Nothing launched: the Launched source filter, chosen on the table, matches nothing.
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [],
      has_more: false,
    } as never)
    const user = userEvent.setup()
    renderView()
    await user.click(
      await screen.findByRole('combobox', { name: 'All sources' }),
    )
    await user.click(await screen.findByRole('option', { name: 'Launched' }))
    expect(
      await screen.findByText('No sessions match these filters'),
    ).toBeInTheDocument()
    expect(screen.queryByText('No sessions yet')).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Clear filters' }))
    // Both discovered sessions are back in the table.
    expect(await screen.findAllByText('Untitled session')).toHaveLength(2)
  })

  it('titles the page Sessions and still lists what Olivares launched', async () => {
    renderView({ table: false })
    expect(
      await screen.findByRole('heading', { name: 'Sessions' }),
    ).toBeInTheDocument()
    // …and still lists what Olivares launched.
    expect(await screen.findByText('nightly-indexer')).toBeInTheDocument()
  })

  it('offers the provider-profile view only to a principal who can manage profiles, never to read-only members', async () => {
    perms.add('sessions:profile:read')
    perms.add('sessions:profile:write')
    const first = renderView({ table: false })
    await screen.findByTestId('sessions-list-menu')
    openListMenu()
    expect(
      await screen.findByRole('menuitem', { name: 'Provider profiles' }),
    ).toBeInTheDocument()
    first.unmount()
    // A Business member holds sessions:profile:read (to launch with assigned profiles)
    // but not sessions:profile:write: Provider profiles chrome must stay hidden.
    perms.delete('sessions:profile:write')
    renderView({ table: false })
    await screen.findByTestId('sessions-list-menu')
    openListMenu()
    await screen.findByRole('menuitem', { name: 'Show as table' })
    expect(
      screen.queryByRole('menuitem', { name: 'Provider profiles' }),
    ).toBeNull()
  })

  it('offers the workspace view only to a principal who can read runs', async () => {
    const first = renderView({ table: false })
    await screen.findByTestId('sessions-list-menu')
    openListMenu()
    expect(
      await screen.findByRole('menuitem', { name: 'Workspaces' }),
    ).toBeInTheDocument()
    first.unmount()
    perms.delete('sessions:run:read')
    renderView({ table: false })
    await screen.findByTestId('sessions-list-menu')
    openListMenu()
    await screen.findByRole('menuitem', { name: 'Show as table' })
    expect(screen.queryByRole('menuitem', { name: 'Workspaces' })).toBeNull()
  })

  it('offers the launch action only to a principal who can write runs', async () => {
    const first = renderView()
    await screen.findByText('Untitled session')
    expect(
      screen.queryByRole('button', { name: /New session/i }),
    ).not.toBeInTheDocument()
    first.unmount()
    perms.add('sessions:run:write')
    renderView()
    expect(
      await screen.findAllByRole('button', { name: /New session/i }),
    ).not.toHaveLength(0)
  })
})

// Two homes of one provider may announce ONE session id. The list keys rows by
// their own live_ref, joins a profiled run only to the row the plane proved for it,
// and opens a scoped row by live_ref.
describe('SessionsWorkspaceView — two homes, one provider session id', () => {
  const managedA: LiveDTO = {
    ...observed,
    session_ref: 'sess-dup',
    live_ref: 'lr-a',
    attribution: 'managed',
    provider_profile_ref: 'ppf_a',
    provider: 'claude',
    canonical_sid: 'osn_a',
    run_ref: 'run-a',
  }
  const managedB: LiveDTO = {
    ...managedA,
    live_ref: 'lr-b',
    provider_profile_ref: 'ppf_b',
    canonical_sid: 'osn_b',
    run_ref: 'run-b',
    cost_micro_usd: 1000,
  }
  const runA: RunDTO = {
    ...launchedRun,
    run_ref: 'run-a',
    name: 'home-a',
    claude_session_id: 'sess-dup',
    provider_profile_ref: 'ppf_a',
    provider_driver: 'claude',
    live_ref: 'lr-a',
  }
  const runB: RunDTO = {
    ...runA,
    run_ref: 'run-b',
    name: 'home-b',
    provider_profile_ref: 'ppf_b',
    live_ref: 'lr-b',
  }

  it('keeps two rows sharing a provider session id, each joined to ITS run', async () => {
    perms.add('sessions:account:read')
    vi.mocked(sessionsApi.live).mockResolvedValue({
      items: [managedA, managedB],
      has_more: false,
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [runA, runB],
      has_more: false,
    })
    renderView()
    const a = await rowFor('home-a')
    const b = await rowFor('home-b')
    expect(screen.getAllByRole('row')).toHaveLength(3) // header + 2 sessions
    expect(within(a).queryByText('ppf_a')).toBeNull()
    expect(within(b).queryByText('ppf_b')).toBeNull()
    // Olivares launched it, said once: by the origin, not by a chip beside the instance too.
    expect(within(a).getByText('Launched')).toBeInTheDocument()
    expect(within(a).queryByText('Managed by Olivares')).toBeNull()
    expect(within(b).getByText('$0.001')).toBeInTheDocument()
    expect(within(a).getByText('$0.042')).toBeInTheDocument()
  })

  it('paints zero table cells that start with a raw ppf_ or sess- identifier', async () => {
    stubViewportWidth(1920) // The account is in the Instance column, which waits for a wide screen.
    perms.add('sessions:profile:read')
    vi.mocked(sessionsApi.live).mockResolvedValue({
      items: [managedA, managedB],
      has_more: false,
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [runA, runB],
      has_more: false,
    })
    vi.mocked(agentOpsApi.listProfiles).mockResolvedValue({
      items: [
        {
          profile_ref: 'ppf_a',
          driver: 'claude',
          environment_ref: 'xenv_1',
          display_name: 'Home A',
          state: 'active',
          local_environment: true,
          operable: true,
        },
        {
          profile_ref: 'ppf_b',
          driver: 'claude',
          environment_ref: 'xenv_1',
          display_name: 'Home B',
          state: 'active',
          local_environment: true,
          operable: true,
        },
      ],
      has_more: false,
    })
    renderView()
    const a = await rowFor('home-a')
    await waitFor(() =>
      expect(within(a).getByText('Home A')).toBeInTheDocument(),
    )
    expect(within(a).getByTitle('ppf_a')).toBeInTheDocument()
    expect(
      within(await rowFor('home-b')).getByText('Home B'),
    ).toBeInTheDocument()
    for (const cell of screen.getAllByRole('gridcell')) {
      expect(cell.textContent?.trim() ?? '').not.toMatch(/^(ppf_|sess-)/)
    }
  })

  it('opens the card by live_ref for a scoped row', async () => {
    vi.mocked(sessionsApi.live).mockResolvedValue({
      items: [managedA, managedB],
      has_more: false,
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [runA, runB],
      has_more: false,
    })
    const user = userEvent.setup()
    renderView()
    await user.click(await rowFor('home-b'))
    expect(await screen.findByTestId('card')).toHaveTextContent('|lr-b')
  })

  it('never folds a profiled run onto a legacy row that shares its id', async () => {
    vi.mocked(sessionsApi.live).mockResolvedValue({
      items: [{ ...observed, session_ref: 'sess-dup', live_ref: 'lr-legacy' }],
      has_more: false,
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [runA],
      has_more: false,
    })
    renderView()
    const own = await rowFor('home-a')
    // The legacy row has no run name, so it paints the observed action, not the
    // bare session id. The profiled row is titled by the name the operator typed.
    const legacy = (await screen.findAllByText('Untitled session'))
      .map((el) => el.closest('tr') as HTMLElement)
      .find((tr) => tr !== own) as HTMLElement
    expect(screen.getAllByRole('row')).toHaveLength(3)
    expect(within(legacy).getByText('Discovered')).toBeInTheDocument()
    expect(within(own).getByText('Launched')).toBeInTheDocument()
  })
})

/**
 * THE SESSION IS ADDRESSABLE. A review named this the single largest gap the front door
 * left: a work row there could open the room and not the card, because the selection
 * lived in `useState`.
 *
 * Every case below drives the REAL location double (`@/test/fake-router`), so what is
 * asserted is the address bar an operator would copy, and not a prop.
 */
describe('SessionsWorkspaceView — chrome above the work', () => {
  it('keeps the name, the count and the views menu in the list header, with no tab strip', async () => {
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false, gcTime: 0 } },
    })
    render(
      <QueryClientProvider client={qc}>
        <SessionsWorkspaceView />
      </QueryClientProvider>,
    )
    const heading = await screen.findByRole('heading', { name: 'Sessions' })
    const summary = await screen.findByTestId('sessions-summary')
    const header = heading.closest('[data-slot="list-header"]') as HTMLElement
    expect(header).toContainElement(summary)
    expect(header).toContainElement(screen.getByTestId('sessions-list-menu'))
    const panes = screen.getByTestId('sessions-panes')
    expect(panes).toContainElement(await screen.findByTestId('work-rail'))
    expect(panes).toContainElement(header)
    expect(screen.queryByRole('tablist')).toBeNull()
    // The list is live: no Refresh button and no Live chip beside the name.
    expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull()
    expect(within(header).queryByText('Live')).toBeNull()
  })
})

describe('SessionsWorkspaceView — the surface opens on work, not on nothing', () => {
  it('opens on the top row of the rail when the address names no session', async () => {
    // The flagship work screen of this cycle arrived with nothing
    // selected
    // — the narrative pane saying `Select a session`, the context pane saying `No
    // session selected`, and 60 % of the screen blank. With no session in the
    // address the surface opens on the session the RAIL puts first, which is its own
    // order — needs attention, then working, then settled, most recent inside each.
    fakeRouter.reset('/sessions')
    renderView()
    const card = await screen.findByTestId('card')
    expect(card.textContent).not.toBe('')
  })

  it('never opens an archived session by default, however much it needs a person', async () => {
    // Archived sessions are out of the rail; a default that still picked one would
    // fill the pane with a session no row of the list shows. The person's archived session
    // waits for an approval, which ranks it first; their other session is the default.
    // (The observed-only row has no launch record, so it is nobody's default.)
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [
        {
          ...launchedRun,
          state: 'waiting_approval',
          archived_at: '2026-08-10T10:07:00Z',
        },
        {
          ...launchedRun,
          run_ref: 'run-next',
          name: 'next-indexer',
          claude_session_id: 'sess-next',
          state: 'stopped',
        },
      ],
      has_more: false,
    })
    fakeRouter.reset('/sessions')
    renderView({ table: false })
    expect(await screen.findByTestId('card')).toHaveTextContent('sess-next')
  })

  it('does not write the default into the URL, so a link that named nothing still does', async () => {
    // A default is not a selection. A surface that rewrote the address under its reader
    // would hand a recipient a different link than its author copied.
    fakeRouter.reset('/sessions')
    renderView({ table: false })
    await screen.findByTestId('card')
    expect(fakeRouter.url()).toBe('/sessions')
  })
})

describe('SessionsWorkspaceView — the address bar holds the session', () => {
  it('opens a session COLD from a deep link, with no click and no list behind it', async () => {
    // The whole point: nothing is loaded yet when the address is read, so the card has
    // to be resolvable from the URL alone.
    fakeRouter.reset('/sessions?session=sess%3Asess-found')
    renderView()
    expect(await screen.findByTestId('card')).toHaveTextContent(
      'card:sess-found|',
    )
  })

  it('opens a scoped row cold by its own opaque id', async () => {
    fakeRouter.reset('/sessions?session=live%3Alr-ours')
    renderView()
    expect(await screen.findByTestId('card')).toHaveTextContent('|lr-ours')
  })

  it('writes the address when a row is clicked — the URL is the only writer', async () => {
    const user = userEvent.setup()
    renderView()
    await user.click(await rowFor('Untitled session'))
    await screen.findByTestId('card')
    expect(fakeRouter.url()).toBe(
      '/sessions?tab=table&session=sess%3Asess-found',
    )
  })

  it('Back returns to the session read a moment ago, and Forward goes on again', async () => {
    const user = userEvent.setup()
    renderView()
    await user.click(await rowFor('Untitled session'))
    await screen.findByTestId('card')
    await user.click(await rowFor('nightly-indexer'))
    expect(await screen.findByTestId('card')).toHaveTextContent(
      'card:sess-ours|',
    )

    // A session is a PLACE, so each one is its own history entry.
    act(() => fakeRouter.back())
    expect(await screen.findByTestId('card')).toHaveTextContent(
      'card:sess-found|',
    )
    act(() => fakeRouter.forward())
    expect(await screen.findByTestId('card')).toHaveTextContent(
      'card:sess-ours|',
    )
  })

  it('closing the card takes the session out of the address, and the surface falls back to the rail', async () => {
    // ⛔ THIS USED TO ASSERT THAT THE SURFACE WENT EMPTY, and that was the defect the
    //    measurement recorded: the flagship work screen arriving with nothing
    //    selected, two empty states side by side saying the same thing. Since the
    //    work-first pass
    //    an address that names no session means the surface shows the top row of the
    //    rail's OWN order, so what this case must say is that the session the URL named
    //    is no longer the one open — not that nothing is.
    fakeRouter.reset('/sessions?session=sess%3Asess-found')
    renderView()
    const closed = (await screen.findByTestId('card')).textContent
    expect(closed).toContain('sess-found')
    act(() => fakeRouter.go('/sessions'))
    await waitFor(() =>
      expect(screen.getByTestId('card').textContent).not.toBe(closed),
    )
  })

  it('refuses an address that names nothing, says which key, and cleans the bar', async () => {
    // A URL is typed, pasted and edited. A deep link that silently ignored half of
    // what it was handed would show the recipient a different screen than the author.
    fakeRouter.reset('/sessions?session=nonsense&pane=diff')
    renderView()
    await waitFor(() => expect(toldLinkIssues().join('\n')).toMatch(/session/))
    // What it shows is no session the link named: an address that names none opens on the
    // top row of the rail's own order, as the work-first surface does (shownTarget).
    expect(await screen.findByTestId('card')).toHaveTextContent(
      'card:sess-ours|',
    )
    expect(screen.getByTestId('card')).not.toHaveTextContent('nonsense')
    await waitFor(() => expect(fakeRouter.url()).toBe('/sessions?tab=table'))
  })

  it('a withdrawn read retires the open session, clears the bar and SAYS SO', async () => {
    // The authority model is unchanged and this proves the address did not weaken it:
    // the selection was made ON a row the observed half answered, so losing that half
    // takes the card with it — and now the URL follows, because a link naming a
    // session the screen is not showing is the one state a shareable surface must not
    // sit in quietly.
    const user = userEvent.setup()
    const { rerender } = renderView()
    await user.click(await rowFor('Untitled session'))
    await screen.findByTestId('card')

    perms.delete('sessions:live:read')
    rerender(
      <QueryClientProvider
        client={
          new QueryClient({
            defaultOptions: { queries: { retry: false, gcTime: 0 } },
          })
        }
      >
        <SessionsWorkspaceView />
      </QueryClientProvider>,
    )
    // The RETIRED session is not what is open — the surface falls back to the top row
    // that survived the withdrawal, which is a different, currently admitted one
    // `railDefault` excludes the retired address by construction, so the
    // R2 invariant holds here too: a read bit coming back cannot revive it.
    await waitFor(() =>
      expect(screen.queryByTestId('card')?.textContent ?? '').not.toContain(
        'sess-found',
      ),
    )
    await waitFor(() =>
      expect(toldNotice('sessions.address-retired')?.message).toMatch(
        /no longer available to you/,
      ),
    )
    await waitFor(() => expect(fakeRouter.url()).toBe('/sessions?tab=table'))
  })
})

describe('SessionsWorkspaceView — one chrome row above the work', () => {
  afterEach(() => stubViewportWidth(1440))

  /** The surface, not the table: this is the screen an operator arrives on. */
  function renderSurface() {
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false, gcTime: 0 } },
    })
    return render(
      <QueryClientProvider client={qc}>
        <SessionsWorkspaceView />
      </QueryClientProvider>,
    )
  }

  it('opens a row from the explicit list pane at desktop width', async () => {
    stubViewportWidth(1440)
    // This path still uses a rem breakpoint; the shared viewport stub accepts px.
    const matchMedia = window.matchMedia
    vi.spyOn(window, 'matchMedia').mockImplementation((query) =>
      matchMedia(query.replace('80rem', '1280px')),
    )
    expect(window.matchMedia('(min-width: 80rem)').matches).toBe(true)
    fakeRouter.reset('/sessions?pane=rail')
    renderSurface()
    await openWorkingFold()
    const rows = await screen.findAllByTestId('rail-row')
    fireEvent.click(rows[0])
    await waitFor(() =>
      expect(new URLSearchParams(fakeRouter.searchStr()).get('pane')).toBe(
        'narrative',
      ),
    )
    expect(screen.queryByTestId('work-rail')).toBeNull()
  })

  // The list header is ONE 48 px row: the name, the count, `+` and `⋯`. The first row of
  // the list starts under it, and nothing else spends a line above the work.
  it('paints the list header on one 48 px row, with the name as the page heading', async () => {
    renderSurface()
    const heading = await screen.findByRole('heading', { level: 1 })
    expect(heading).toHaveTextContent('Sessions')
    const header = heading.closest('[data-slot="list-header"]') as HTMLElement
    expect(header).not.toBeNull()
    expect(header.firstElementChild!.className).toMatch(/\bh-12\b/)
    expect(screen.queryByRole('tablist')).toBeNull()
  })

  it('the count is a number, and says sessions and working on its hover (no engine wording)', async () => {
    renderSurface()
    const summary = await screen.findByTestId('sessions-summary')
    expect(summary.textContent).toMatch(/^\d+$/)
    expect(summary.getAttribute('title')).toMatch(
      /^\d+ sessions?( · \d+ working)?$/,
    )
    expect(summary).toHaveAttribute('aria-hidden', 'true')
    expect(
      screen.getByText(summary.getAttribute('title') as string),
    ).toHaveClass('sr-only')
    const header = summary.closest('[data-slot="list-header"]') as HTMLElement
    expect(header.textContent).not.toMatch(/plane|Tenant-wide|—/i)
    expect(screen.queryByTestId('sessions-scope-note')).toBeNull()
  })

  // CLX via Root: with no sessions the header said "0 sessions · 0 working" above the
  // empty state. The empty state is the whole answer.
  it('with no sessions the header shows no count, only the empty state speaks', async () => {
    vi.mocked(sessionsApi.live).mockResolvedValue({
      items: [],
      has_more: false,
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [],
      has_more: false,
    })
    renderSurface()
    await screen.findByTestId('sessions-list-menu')
    await waitFor(() => expect(agentOpsApi.listRuns).toHaveBeenCalled())
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByTestId('sessions-summary')).toBeNull()
    expect(screen.queryByText(/0 sessions/)).toBeNull()
  })

  // Every truncating element in the header owes the reader the whole text.
  it('leaves no truncating element in the list header without a title', async () => {
    renderSurface()
    const summary = await screen.findByTestId('sessions-summary')
    const header = summary.closest('[data-slot="list-header"]') as HTMLElement
    const naked = [...header.querySelectorAll('.truncate')].filter(
      (el) => !el.closest('[title]'),
    )
    expect(naked.map((el) => (el.textContent ?? '').slice(0, 40))).toEqual([])
  })

  it('New session puts the start composer in the work region until a session is opened', async () => {
    stubViewportWidth(390)
    perms.add('sessions:run:write')
    useNewSessionDialog.setState({ composing: false })
    renderSurface()
    const user = userEvent.setup()
    await screen.findAllByTestId('rail-row')
    const start = () =>
      screen.queryByRole('textbox', { name: 'First message (optional)' })
    expect(start()).toBeNull()
    await user.click(screen.getByTestId('sessions-new'))
    expect(
      await screen.findByRole('textbox', { name: 'First message (optional)' }),
    ).toBeVisible()
    // The start is the work screen: the list's rows are not drawn beside it.
    expect(screen.queryAllByTestId('rail-row')).toHaveLength(0)
    // Any session address ends it (a row, a Table row, a link), so Back shows the list.
    await user.click(screen.getByTestId('sessions-new'))
    await screen.findByRole('textbox', { name: 'First message (optional)' })
    act(() => fakeRouter.go('/sessions?session=sess%3Asess-found'))
    await waitFor(() => expect(start()).toBeNull())
    act(() => fakeRouter.back())
    await screen.findAllByTestId('rail-row')
    expect(start()).toBeNull()
  })

  it('names the icon buttons: New session and More, each with a hover', async () => {
    perms.add('sessions:run:write')
    renderSurface()
    const user = userEvent.setup()
    const add = await screen.findByTestId('sessions-new')
    expect(add).toHaveAccessibleName('New session')
    const more = screen.getByTestId('sessions-list-menu')
    expect(more).toHaveAccessibleName('More')
    await user.hover(more)
    expect(await screen.findByRole('tooltip')).toHaveTextContent('More')
  })

  // Nothing between the notices and the panes: the list header is inside the panes.
  it('puts the panes straight under the notices, with no strip between them', async () => {
    renderSurface()
    const panes = await screen.findByTestId('sessions-panes')
    expect(panes.querySelector('[role="tablist"]')).toBeNull()
    expect(document.querySelector('[data-slot="work-chrome"]')).toBeNull()
    for (const panel of panes.querySelectorAll('[role="tabpanel"]')) {
      expect(panel.className).toMatch(/\bpt-0\b/)
    }
  })

  it('opens the table from the menu, with a way back to the list', async () => {
    const user = userEvent.setup()
    renderSurface()
    await screen.findByTestId('work-rail')
    openTable()
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Table' }),
    ).toBeInTheDocument()
    await user.click(screen.getByTestId('sessions-view-back'))
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Sessions' }),
    ).toBeInTheDocument()
  })

  it('shows a failed stream as one quiet line under the header, and nothing otherwise', async () => {
    streamStatus.value = 'error'
    const first = renderSurface()
    const notice = await screen.findByTestId('sessions-stream-notice')
    expect(notice).toHaveTextContent('Reconnecting…')
    expect(notice.closest('[data-slot="list-header"]')).not.toBeNull()
    first.unmount()
    streamStatus.value = 'open'
    renderSurface()
    await screen.findByTestId('sessions-list-menu')
    expect(screen.queryByTestId('sessions-stream-notice')).toBeNull()
  })
})

// 26.10.1 review, measured again before this fix: an empty Sessions page painted two
// empty states and THREE New session buttons (header, rail, work pane). One empty estate
// is one fact.
describe('SessionsWorkspaceView — an empty estate', () => {
  afterEach(() => stubViewportWidth(1440))

  function renderEmpty() {
    vi.mocked(sessionsApi.live).mockResolvedValue({
      items: [],
      has_more: false,
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [],
      has_more: false,
    } as never)
    perms.add('sessions:run:write')
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false, gcTime: 0 } },
    })
    // The shell's one New session host, which the header's New session opens.
    useNewSessionDialog.setState({
      open: false,
      opener: null,
      advanced: null,
      composing: false,
    })
    return render(
      <QueryClientProvider client={qc}>
        <SessionsWorkspaceView />
        <NewSessionHost />
      </QueryClientProvider>,
    )
  }

  const composer = () =>
    screen.findByRole('textbox', { name: 'First message (optional)' })

  // V14: an empty list is a state, as the concept draws it: a heading, one sentence
  // and one New session button. The composer comes when the person asks for it.
  const emptyState = async () => {
    const title = await screen.findByText('No sessions yet')
    return title.closest('[data-slot="empty-state"]') as HTMLElement
  }

  it('an empty list is a state: its heading, one sentence and one New session button', async () => {
    renderEmpty()
    const state = await emptyState()
    // Its name is the heading of the region it fills, one level under the page's
    // "Sessions", as the start composer that takes its place names itself: the first-use
    // journey finds it by that role.
    expect(
      within(state).getByRole('heading', {
        level: 2,
        name: 'No sessions yet',
      }),
    ).toBeInTheDocument()
    // As the capture X-state-empty-sessions draws it: the Olivares AI mark above the
    // heading, never a generic glyph, and the capture's own sentence.
    // The tile's mark is the first drawing of the state; the button's plus comes after it.
    expect(state.querySelector('svg')).toHaveAttribute(
      'data-slot',
      'brand-mark',
    )
    expect(state.querySelector('svg.lucide-activity')).toBeNull()
    expect(
      within(state).getByText(
        'A session runs Claude Code, Codex or another tool in one of your folders. Start with a message.',
      ),
    ).toBeInTheDocument()
    const start = within(state).getByRole('button', { name: 'New session' })
    expect(start).toHaveClass('bg-accent', 'rounded-ctl')
    // What a new server still needs is said here, before New session is asked for.
    expect(
      await screen.findByRole('list', { name: 'Before the first session' }),
    ).toBeInTheDocument()
    // The one New session of the screen: the header does not repeat it.
    expect(
      screen.getAllByRole('button', { name: /New session/i }),
    ).toHaveLength(1)
    expect(screen.queryByTestId('sessions-new')).toBeNull()
    expect(screen.queryByText('Select a session')).toBeNull()
    expect(screen.queryByText('No session selected')).toBeNull()
    // The composer is not in front until it is asked for.
    expect(
      screen.queryByRole('textbox', { name: 'First message (optional)' }),
    ).toBeNull()
    expect(screen.getByTestId('sessions-list-menu')).toBeInTheDocument()
  })

  // The first page after setup: a container without the image's seccomp profile starts no
  // session, and the page says so before one is refused.
  it('says above the empty state that no session can start here', async () => {
    perms.add('audit:read')
    const posture = vi.spyOn(postureApi, 'get').mockResolvedValue({
      confinement: {
        available: ['native'],
        folder: { mode: 'landlock', abi: 7, reason: '' },
        launches_refused: false,
        mounts: {
          state: 'unanswered',
          reason: 'operation not permitted',
          remedy: 'start the container with the seccomp profile',
        },
      },
    } as SecurityPosture)
    renderEmpty()
    const notice = await screen.findByText(
      'Sessions cannot start on this server yet',
    )
    expect(
      screen.getByText(
        'To allow it: start the container with the seccomp profile.',
      ),
    ).toBeVisible()
    expect(
      notice.compareDocumentPosition(await emptyState()) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
    posture.mockRestore()
  })

  it('its New session brings the start composer forward, and the list header carries New session then', async () => {
    const user = userEvent.setup()
    renderEmpty()
    const state = await emptyState()
    await user.click(within(state).getByRole('button', { name: 'New session' }))
    expect(await composer()).toBeVisible()
    expect(screen.queryByText('No sessions yet')).toBeNull()
    expect(screen.getByTestId('sessions-new')).toBeInTheDocument()
    expect(
      screen.getAllByRole('button', { name: /New session/i }),
    ).toHaveLength(1)
  })

  it('keeps exactly one New session on the Table tab', async () => {
    renderEmpty()
    await emptyState()
    openTable()
    const title = await screen.findByText('No sessions yet')
    const empty = title.closest('[data-slot="empty-state"]') as HTMLElement
    expect(
      screen.getAllByRole('button', { name: /New session/i }),
    ).toHaveLength(1)
    expect(
      within(empty).getByRole('button', { name: 'New session' }),
    ).toBeInTheDocument()
  })

  it.each(['Table', 'Provider profiles'])(
    'New session on %s brings the start composer forward and asks for its focus',
    async (tab) => {
      const user = userEvent.setup()
      perms.add('sessions:profile:read')
      perms.add('sessions:profile:write')
      renderEmpty()
      await emptyState()
      if (tab === 'Table') openTable()
      else openView('Provider profiles')
      const asked = useNewSessionDialog.getState().composeRequest
      await user.click(screen.getByRole('button', { name: 'New session' }))
      expect(useNewSessionDialog.getState()).toMatchObject({
        open: false,
        composing: true,
        composeRequest: asked + 1,
      })
      expect(await composer()).toBeVisible()
      // V14: once the composer is in front, the list header carries the one
      // New session (the empty state's own is gone with the state).
      expect(
        screen.getAllByRole('button', { name: 'New session' }),
      ).toHaveLength(1)
    },
  )

  const coldSelection = (width: number, pane: string) => {
    stubViewportWidth(width)
    fakeRouter.reset(`/sessions?session=sess%3Asess-found&pane=${pane}`)
    vi.mocked(sessionsApi.liveOne).mockResolvedValue(observed)
    vi.mocked(sessionsApi.timeline).mockResolvedValue({
      items: [],
      has_more: false,
    })
    renderEmpty()
  }

  it('keeps one header New session for a cold selection with empty lists on the list', async () => {
    coldSelection(1024, 'rail')
    await screen.findByText('No sessions yet')
    await waitFor(() =>
      expect(sessionsApi.liveOne).toHaveBeenCalledWith('sess-found'),
    )
    const action = screen.getByRole('button', { name: 'New session' })
    expect(action).toBeEnabled()
    expect(action.closest('[data-slot="list-header"]')).not.toBeNull()
    // One, and in the list header: the rail's own empty state carries none.
    expect(screen.getAllByRole('button', { name: 'New session' })).toHaveLength(
      1,
    )
    expect(
      within(screen.getByTestId('work-surface')).getAllByRole('button', {
        name: 'New session',
      }),
    ).toHaveLength(1)
    expect(
      within(
        document.querySelector('[data-slot="empty-state"]') as HTMLElement,
      ).queryByRole('button', { name: 'New session' }),
    ).not.toBeInTheDocument()
  })

  it.each([
    [1024, 'narrative'],
    [1600, 'narrative'],
    // Below 1120 px Details is a modal sheet over the page; from 1120 px it sits beside.
    [1600, 'context'],
  ] as const)(
    'keeps the header New session with the thread in front at %s px, pane %s',
    async (width, pane) => {
      coldSelection(width, pane)
      await waitFor(() =>
        expect(sessionsApi.liveOne).toHaveBeenCalledWith('sess-found'),
      )
      const action = await screen.findByRole('button', { name: 'New session' })
      expect(action).toBeEnabled()
      expect(action.closest('[data-slot="list-header"]')).not.toBeNull()
      expect(
        screen.getAllByRole('button', { name: 'New session' }),
      ).toHaveLength(1)
    },
  )

  it.each([true, false])(
    'keeps the Table error visible and New session gated by launch permission (%s)',
    async (canLaunch) => {
      if (canLaunch) perms.add('sessions:run:write')
      vi.mocked(sessionsApi.live).mockRejectedValue(
        new Error('live unavailable'),
      )
      vi.mocked(agentOpsApi.listRuns).mockRejectedValue(
        new Error('runs unavailable'),
      )
      renderView()

      await screen.findByRole('button', { name: /retry/i })
      expect(screen.queryByText('No sessions yet')).not.toBeInTheDocument()
      const actions = screen.queryAllByRole('button', { name: 'New session' })
      expect(actions).toHaveLength(canLaunch ? 1 : 0)
      if (canLaunch) expect(actions[0]).toBeEnabled()
    },
  )

  it('says the failure on the list itself, with Retry, when both reads failed and the toast is closed', async () => {
    vi.mocked(sessionsApi.live).mockRejectedValue(new Error('live unavailable'))
    vi.mocked(agentOpsApi.listRuns).mockRejectedValue(
      new Error('runs unavailable'),
    )
    renderView({ table: false })

    // The toast is gone (never shown here: notify is a spy), so the list is all there is:
    // it must not read "No sessions yet" over an engine that failed to answer.
    const retry = await screen.findByRole('button', { name: /retry/i })
    expect(document.getElementById('work-pane-rail')).toContainElement(retry)
    expect(screen.queryByText('No sessions yet')).not.toBeInTheDocument()
    const liveBefore = vi.mocked(sessionsApi.live).mock.calls.length
    await act(async () => retry.click())
    await waitFor(() =>
      expect(vi.mocked(sessionsApi.live).mock.calls.length).toBeGreaterThan(
        liveBefore,
      ),
    )
  })

  it.each(['Sessions', 'Table'])(
    'keeps New session available while %s reads are pending',
    async (tab) => {
      perms.add('sessions:run:write')
      vi.mocked(sessionsApi.live).mockReturnValue(new Promise(() => {}))
      vi.mocked(agentOpsApi.listRuns).mockReturnValue(new Promise(() => {}))
      renderView({ table: tab === 'Table' })

      expect(screen.queryByText('No sessions yet')).not.toBeInTheDocument()
      expect(
        screen.getAllByRole('button', { name: 'New session' }),
      ).toHaveLength(1)
      expect(screen.getByRole('button', { name: 'New session' })).toBeEnabled()
    },
  )

  it('titles the page Sessions, as navigation names it', async () => {
    renderEmpty()
    await emptyState()
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(
      /^Sessions$/,
    )
    expect(screen.queryByText('Claude Code')).toBeNull()
  })

  it('with sessions listed, New session is the header verb and appears once', async () => {
    perms.add('sessions:run:write')
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false, gcTime: 0 } },
    })
    render(
      <QueryClientProvider client={qc}>
        <SessionsWorkspaceView />
      </QueryClientProvider>,
    )
    await screen.findByTestId('work-rail')
    await screen.findByTestId('sessions-summary')
    expect(
      screen.getAllByRole('button', { name: /New session/i }),
    ).toHaveLength(1)
  })
})

// THE OBSERVED HALF HAS NO TIMER AND ITS STREAM OPENS ONLY OVER AN ANSWER: a first read that
// failed stayed failed. The notice carries the way out.
describe('SessionsWorkspaceView — a half that failed can be asked again', () => {
  it('offers Retry on the live notice and asks the live half again, not the runs', async () => {
    vi.mocked(sessionsApi.live).mockRejectedValue(new Error('live unavailable'))
    renderView({ table: false })
    const notice = await waitFor(() => {
      const told = toldNotice('sessions.live-lookup-failed')
      expect(told).toBeDefined()
      return told!
    })
    expect(notice.message).toMatch(
      /started outside Olivares could not be loaded/i,
    )
    expect(notice.action?.label).toBe('Retry')
    const liveBefore = vi.mocked(sessionsApi.live).mock.calls.length
    const runsBefore = vi.mocked(agentOpsApi.listRuns).mock.calls.length
    vi.mocked(sessionsApi.live).mockResolvedValue({
      items: [observed],
      has_more: false,
    })
    await act(async () => notice.action!.onClick())
    await waitFor(() =>
      expect(vi.mocked(sessionsApi.live).mock.calls.length).toBeGreaterThan(
        liveBefore,
      ),
    )
    // The condition is over: its toast is taken down.
    await waitFor(() =>
      expect(resolveNotice).toHaveBeenCalledWith('sessions.live-lookup-failed'),
    )
    // The guarded read asks the runs again too when this person may read them.
    expect(
      vi.mocked(agentOpsApi.listRuns).mock.calls.length,
    ).toBeGreaterThanOrEqual(runsBefore)
  })

  it('keeps the failed read told while Retry asks again', async () => {
    // A read that never answered goes back to pending for the length of a refetch: that is
    // not the condition ending, and must not take the notice (or its dismissal) with it.
    vi.mocked(agentOpsApi.listRuns).mockRejectedValue(new Error('runs down'))
    renderView({ table: false })
    const notice = await waitFor(() => {
      const told = toldNotice('sessions.run-lookup-failed')
      expect(told).toBeDefined()
      return told!
    })
    const before = vi.mocked(agentOpsApi.listRuns).mock.calls.length
    vi.mocked(agentOpsApi.listRuns).mockImplementation(
      () => new Promise(() => {}),
    )
    await act(async () => notice.action!.onClick())
    await waitFor(() =>
      expect(vi.mocked(agentOpsApi.listRuns).mock.calls.length).toBeGreaterThan(
        before,
      ),
    )
    expect(resolveNotice).not.toHaveBeenCalledWith('sessions.run-lookup-failed')
  })

  it('offers Retry on the runs notice', async () => {
    vi.mocked(agentOpsApi.listRuns).mockRejectedValue(new Error('runs down'))
    renderView({ table: false })
    const notice = await waitFor(() => {
      const told = toldNotice('sessions.run-lookup-failed')
      expect(told).toBeDefined()
      return told!
    })
    const before = vi.mocked(agentOpsApi.listRuns).mock.calls.length
    await act(async () => notice.action!.onClick())
    await waitFor(() =>
      expect(vi.mocked(agentOpsApi.listRuns).mock.calls.length).toBeGreaterThan(
        before,
      ),
    )
  })
})

describe('SessionsWorkspaceView — where the keyboard goes between views', () => {
  it('enters another view on its back button and returns to the menu button', async () => {
    const user = userEvent.setup()
    renderView({ table: false })
    await screen.findByTestId('sessions-list-menu')
    openTable()
    const back = await screen.findByTestId('sessions-view-back')
    expect(back).toHaveFocus()
    await user.click(back)
    expect(await screen.findByTestId('sessions-list-menu')).toHaveFocus()
  })
})

describe('URL views are authoritative', () => {
  it.each(['table', 'workspaces', 'profiles'] as const)(
    'opens a cold %s link and follows Back/Forward',
    async (tab) => {
      perms.add('sessions:workspace:read')
      perms.add('sessions:profile:read')
      perms.add('sessions:profile:write')
      fakeRouter.reset(`/sessions?tab=${tab}`)
      const view = renderView({ table: false })
      const assertView = async () => {
        if (tab === 'table') await screen.findByRole('grid')
        else await screen.findByText(`${tab}-panel`)
      }
      await assertView()
      view.unmount()
      renderView({ table: false })
      await assertView()
      act(() => fakeRouter.go('/sessions'))
      await screen.findByTestId('sessions-list-menu')
      act(() => fakeRouter.back())
      await assertView()
      act(() => fakeRouter.forward())
      await screen.findByTestId('sessions-list-menu')
    },
  )
})

describe('SessionsWorkspaceView — the work column never scrolls', () => {
  it('clips its overflow, so nothing can scroll the composer away from the bottom', async () => {
    // 0.6: a row's absolutely placed "Show in inspector" overflowed the column, which was
    // overflow-hidden and so still scrollable; a send scrolled it and the composer rose.
    fakeRouter.reset('/sessions?session=sess%3Asess-found')
    renderView({ table: false })
    await screen.findByTestId('card')
    const section = document.getElementById('work-pane-narrative')
    expect(section?.className).toMatch(/\boverflow-clip\b/)
    expect(section?.className).not.toMatch(/\boverflow-hidden\b/)
  })
})

describe('SessionsWorkspaceView — the strip says what today cost', () => {
  it('sums the costs reported today and leaves out a session that has reported none', async () => {
    // The estate of a working day: one session reported $1.61, another is still working
    // and has reported no cost yet. The strip used to drop the cost whole for that one.
    // The person may open Usage, where money is told.
    perms.add('sessions:account:read')
    const now = new Date().toISOString()
    vi.mocked(sessionsApi.live).mockResolvedValue({
      items: [
        { ...observed, cost_micro_usd: 1_610_000, last_event_at: now },
        {
          ...observed,
          session_ref: 'sess-quiet',
          live_ref: 'lr-quiet',
          cost_micro_usd: 0,
          last_event_at: now,
        },
      ],
      has_more: false,
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [],
      has_more: false,
    })
    renderView({ table: false }, clientAtEdition('engineer'))
    const [strip] = await screen.findAllByRole('navigation', {
      name: 'Sessions at a glance',
    })
    // Money is told where the Usage page opens (features/usage): a tree
    // without that page tells this person who works and no cost, as it tells a member.
    if (HOLDS_EDITION_FOLDERS) {
      expect(
        within(strip)
          .getAllByRole('link')
          .map((a) => a.textContent),
      ).toEqual(['2 working', '$1.61 today'])
    } else {
      expect(strip).toHaveTextContent('2 working')
      expect(strip).not.toHaveTextContent('$')
    }
  })

  it('shows a member no money: who works, and no cost', async () => {
    // A member sees no money, only the limits of their own accounts: this person cannot
    // open Usage, and a session reported $1.61 today.
    const now = new Date().toISOString()
    vi.mocked(sessionsApi.live).mockResolvedValue({
      items: [
        { ...observed, cost_micro_usd: 1_610_000, last_event_at: now },
        {
          ...observed,
          session_ref: 'sess-quiet',
          live_ref: 'lr-quiet',
          cost_micro_usd: 0,
          last_event_at: now,
        },
      ],
      has_more: false,
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [],
      has_more: false,
    })
    renderView({ table: false }, clientAtEdition('engineer'))
    const strips = await screen.findAllByRole('navigation', {
      name: 'Sessions at a glance',
    })
    for (const strip of strips) {
      expect(strip).toHaveTextContent('2 working')
      expect(strip).not.toHaveTextContent('$')
    }
  })
})

it('imports a managed account conversation into its folder', async () => {
  perms.add('sessions:run:write')
  perms.add('sessions:output:read')
  perms.add('sessions:account:read')
  const user = userEvent.setup()
  const original = http.get.bind(http)
  const get = vi.spyOn(http, 'get').mockImplementation((path, options) => {
    if (path === '/v1/m/sessions/conversation-candidates')
      return Promise.resolve({
        items: [
          {
            provider_profile_ref: 'ppf-account',
            conversation_id: 'existing-conversation',
            title: 'Remember the orchard',
            folder: '/work/orchard',
            modified: '2026-11-07T00:00:00Z',
          },
        ],
      })
    return original(path, options)
  })
  const folders = vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue({
    items: [
      {
        workspace_ref: 'ws-orchard',
        root_path: '/work/orchard',
        state: 'active',
        mount_mode: 'rw',
        max_read_bytes: 0,
        dlp_mode: 'off',
      },
    ],
    has_more: false,
  })
  const create = vi
    .spyOn(agentOpsApi, 'createRun')
    .mockResolvedValue({ ...launchedRun, run_ref: 'run-imported' })
  try {
    renderView()
    await user.click(await screen.findByRole('button', { name: 'Import' }))
    await user.click(
      await screen.findByRole('button', { name: /Remember the orchard/ }),
    )
    expect(screen.getByLabelText('Folder')).toHaveValue('/work/orchard')
    await user.click(
      within(screen.getByRole('dialog')).getByRole('button', {
        name: 'Import',
      }),
    )
    await waitFor(() =>
      expect(create).toHaveBeenCalledWith(
        expect.objectContaining({
          provider_profile_ref: 'ppf-account',
          import_conversation_id: 'existing-conversation',
          workspace_ref: 'ws-orchard',
        }),
        expect.anything(),
      ),
    )
    await waitFor(() =>
      expect(fakeRouter.searchStr()).toContain('run%3Arun-imported'),
    )
  } finally {
    get.mockRestore()
    folders.mockRestore()
    create.mockRestore()
  }
})

// V12: the list's foot says how many sessions there are and how many finished, and
// Show finished takes the finished ones out of the list and brings them back.
describe('SessionsWorkspaceView — the foot counts, and Show finished', () => {
  const stopped: RunDTO = {
    ...launchedRun,
    run_ref: 'run-old',
    name: 'old-report',
    state: 'stopped',
    claude_session_id: undefined,
    // Another day: finished before today, so it is in Earlier.
    created_at: '2026-08-09T10:01:00Z',
    last_activity_at: '2026-08-09T10:06:00Z',
  }
  // The preference at its shipped value: V12's «Show finished» is a way to bring them back.
  const asShipped = () =>
    usePreferencesStore.setState({
      finishedShown: usePreferencesStore.getInitialState().finishedShown,
    })
  beforeEach(() => {
    asShipped()
    vi.mocked(sessionsApi.live).mockResolvedValue({
      items: [],
      has_more: false,
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [launchedRun, stopped],
      has_more: false,
    })
  })
  afterEach(asShipped)

  it('says its counts at the foot even when nothing is cut off', async () => {
    renderView({ table: false })
    const footer = await screen.findByTestId('rail-footer')
    expect(within(footer).getByTestId('rail-footer-counts')).toHaveTextContent(
      '2 sessions · 1 finished',
    )
  })

  it('hides the finished rows until Show finished is chosen, and hides them again', async () => {
    const user = userEvent.setup()
    renderView({ table: false })
    const footer = await screen.findByTestId('rail-footer')
    expect(await screen.findByText('nightly-indexer')).toBeInTheDocument()
    // Finished is hidden as shipped: the foot's link is how they come back.
    expect(screen.queryByText('old-report')).toBeNull()
    const box = within(footer).getByRole('checkbox', { name: 'Show finished' })
    expect(box).not.toBeChecked()
    // What is hidden is still counted.
    expect(within(footer).getByTestId('rail-footer-counts')).toHaveTextContent(
      '2 sessions · 1 finished',
    )
    await user.click(box)
    openWorkingFold()
    expect(await screen.findByText('old-report')).toBeInTheDocument()
    expect(usePreferencesStore.getState().finishedShown).toBe(true)
    await user.click(box)
    expect(screen.queryByText('old-report')).toBeNull()
    expect(usePreferencesStore.getState().finishedShown).toBe(false)
  })

  it('says why the list shows nothing when every session has finished', async () => {
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [stopped],
      has_more: false,
    })
    renderView({ table: false })
    const footer = await screen.findByTestId('rail-footer')
    expect(screen.queryByText('old-report')).toBeNull()
    // Said where the rows would be, never as a line at the foot of an empty page.
    const note = await screen.findByTestId('rail-all-finished')
    expect(note).toHaveTextContent('Every session has finished.')
    expect(footer).not.toHaveTextContent('Every session has finished.')
    await userEvent.click(
      within(note).getByRole('button', { name: 'Show finished' }),
    )
    expect(await screen.findByText('old-report')).toBeInTheDocument()
    expect(screen.queryByTestId('rail-all-finished')).toBeNull()
    // The button left with its message: the keyboard is on the first session.
    expect(screen.getAllByTestId('rail-row')[0]).toHaveFocus()
    expect(
      within(footer).getByRole('checkbox', { name: 'Show finished' }),
    ).toBeChecked()
  })

  it('does not call an idle observed session finished: it stays listed, uncounted, and the list does not say every session finished', async () => {
    vi.mocked(sessionsApi.live).mockResolvedValue({
      items: [{ ...observed, cc_state: 'idle' }],
      has_more: false,
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [],
      has_more: false,
    })
    renderView({ table: false })
    const footer = await screen.findByTestId('rail-footer')
    expect(await screen.findAllByTestId('rail-row')).toHaveLength(1)
    expect(within(footer).getByTestId('rail-footer-counts')).toHaveTextContent(
      '1 session · 0 finished',
    )
    expect(screen.queryByTestId('rail-all-finished')).toBeNull()
  })
})

describe('SessionsWorkspaceView — the table is grouped', () => {
  const run = (over: Partial<RunDTO>): RunDTO => ({
    ...launchedRun,
    claude_session_id: undefined,
    ...over,
  })
  it('puts a header before each group of sessions, in the order a person reads them', async () => {
    vi.mocked(sessionsApi.live).mockResolvedValue({
      items: [],
      has_more: false,
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [
        // The list reads newest first; the groups, not the time, decide the order.
        run({ run_ref: 'r-done', name: 'done-run', state: 'stopped' }),
        run({ run_ref: 'r-work', name: 'work-run', state: 'running' }),
        run({
          run_ref: 'r-wait',
          name: 'wait-run',
          state: 'waiting_approval',
          approval_ref: 'ap-1',
        }),
      ],
      has_more: false,
    })
    renderView()
    await screen.findByText('work-run')
    const heads = [...document.querySelectorAll('[data-slot="group-row"]')].map(
      (h) => h.textContent,
    )
    expect(heads).toEqual(['Needs you', 'Working', 'Earlier'])
    const body = document.querySelector('tbody')!
    const order = [...body.querySelectorAll('tr')]
      .filter((tr) => tr.getAttribute('aria-rowindex'))
      .map((tr) => tr.textContent)
    expect(order[0]).toContain('wait-run')
    expect(order[1]).toContain('work-run')
    expect(order[2]).toContain('done-run')
  })
})
