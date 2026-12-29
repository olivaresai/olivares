// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Operations: the host, its filesystems, the live sessions and the components, on one page.
// Each section reads only what the principal may read, every chart has a table and a
// sentence, and a read that cannot answer says so instead of drawing nothing. This is the
// Community page: no edition slot is filled, so it has no usage section (Models', filled by
// features/models/edition-slots.ts and held by features/models/operations-usage.test.tsx).
import type { ComponentProps, ComponentType, ReactNode } from 'react'
import { waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { FALLBACK } from '@/components/charts/chart-theme'
import { ApiError } from '@/lib/api/errors'
import { renderIntel, screen, userEvent, within } from '@/test/intel'
import '@/features/_intel'
import './i18n'

const GiB = 1024 ** 3

const state = vi.hoisted(() => ({
  perms: new Set<string>(),
  recent: {
    sessionsQ: { isError: false },
    liveAnswer: { has_more: false } as { has_more: boolean } | undefined,
    recentSessions: [] as unknown[] | undefined,
  },
}))

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    can: (permission: string) => state.perms.has(permission),
  }),
}))
vi.mock('@/features/home/use-recent-sessions', () => ({
  useRecentSessions: () => state.recent,
}))
// recharts sizes its surface from a ResizeObserver that jsdom never fires, so a chart
// draws nothing; give each chart a fixed size so the host charts mount and their fills can be read.
vi.mock('recharts', async (importOriginal) => {
  const actual = await importOriginal<typeof import('recharts')>()
  const sized = (Chart: ComponentType<Record<string, unknown>>) =>
    function SizedChart(props: Record<string, unknown>) {
      return <Chart width={800} height={300} {...props} />
    }
  return {
    ...actual,
    ResponsiveContainer: ({ children }: { children?: ReactNode }) => (
      <div style={{ width: 800, height: 300 }}>{children}</div>
    ),
    AreaChart: sized(
      actual.AreaChart as ComponentType<Record<string, unknown>>,
    ),
    LineChart: sized(
      actual.LineChart as ComponentType<Record<string, unknown>>,
    ),
    BarChart: sized(actual.BarChart as ComponentType<Record<string, unknown>>),
    Bar: (props: ComponentProps<typeof actual.Bar>) => (
      <actual.Bar {...props} isAnimationActive={false} />
    ),
  }
})

const hostMock = vi.fn()
const statusMock = vi.fn()
// The Community console fills no slot, in every tree this file runs in.
const slots = vi.hoisted(() => ({}) as { OperationsEvents?: ComponentType })
vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: slots }))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return {
    ...actual,
    operationsApi: {
      host: (...a: unknown[]) => hostMock(...a),
      publicStatus: (...a: unknown[]) => statusMock(...a),
    },
  }
})

// The backups the Backups page lists and the schedule it reads: the last-backup figure's two reads.
const listBackupsMock = vi.fn()
const scheduleMock = vi.fn()
vi.mock('@/features/backups/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/backups/api')>()
  return {
    ...actual,
    drApi: {
      ...actual.drApi,
      listBackups: (...a: unknown[]) => listBackupsMock(...a),
      getSchedule: (...a: unknown[]) => scheduleMock(...a),
    },
  }
})

// The engine's cached update status (health summary) and the check that asks the channel.
const healthSummaryMock = vi.fn()
const updateCheckMock = vi.fn()
vi.mock('@/features/console/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/console/api')>()
  return {
    ...actual,
    consoleApi: {
      ...actual.consoleApi,
      healthSummary: (...a: unknown[]) => healthSummaryMock(...a),
      updateCheck: (...a: unknown[]) => updateCheckMock(...a),
    },
  }
})

const { OperationsView } = await import('./operations-view')

const sample = (at: string, cpu: number, memoryGiB: number) => ({
  at,
  cpu_percent: cpu,
  load_1: 0.4,
  memory_used_bytes: memoryGiB * GiB,
  swap_used_bytes: 0,
})

const HOST = {
  collected_at: '2026-11-03T10:00:00Z',
  load: { one: 0.42, five: 0.5, fifteen: 0.4 },
  cpu_percent: 12,
  memory: {
    total_bytes: 16 * GiB,
    used_bytes: 6 * GiB,
    available_bytes: 10 * GiB,
  },
  swap: { total_bytes: 0, used_bytes: 0 },
  filesystems: [
    {
      mount: '/',
      device: '/dev/sda1',
      type: 'ext4',
      total_bytes: 100 * GiB,
      used_bytes: 80 * GiB,
    },
  ],
  session_folders: {
    root: '/var/lib/olivares/sessions',
    measured_at: '2026-11-03T10:00:00Z',
    total_bytes: 3 * GiB,
    folders: [
      { name: 'run_alpha', bytes: 2 * GiB },
      { name: 'run_beta', bytes: 1 * GiB },
    ],
    truncated: false,
  },
  history: [
    sample('2026-11-03T09:58:00Z', 10, 5),
    sample('2026-11-03T09:59:00Z', 30, 6),
    sample('2026-11-03T10:00:00Z', 12, 6),
  ],
}

// A merged session as the Sessions page builds it: its run says the tool and whom it acts for.
const session = (
  key: string,
  driver: string,
  runState: string,
  actsFor: { kind: string; user_id?: string; name?: string },
) => ({
  key,
  runs: [
    {
      run_ref: key,
      state: runState,
      provider_driver: driver,
      acts_for: actsFor,
    },
  ],
  provenance: 'launched',
  control: 'full',
  lastActivityMs: 0,
})

const ANA = { kind: 'user', user_id: 'u1', name: 'Ana' }

// What `GET /status` answers: each component the engine reports and its state.
const statusOf = (states: Record<string, string>) => ({
  status: 'operational',
  components: Object.entries(states).map(([name, status]) => ({
    name,
    status,
  })),
  timestamp: '2026-11-03T10:00:00Z',
})

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date('2026-11-03T10:00:00Z'))
  state.perms = new Set()
  state.recent = {
    sessionsQ: { isError: false },
    liveAnswer: { has_more: false },
    recentSessions: [],
  }
  hostMock.mockReset().mockResolvedValue(HOST)
  statusMock
    .mockReset()
    .mockResolvedValue(statusOf({ api: 'operational', store: 'operational' }))
  listBackupsMock.mockReset().mockResolvedValue({ items: [] })
  scheduleMock.mockReset().mockResolvedValue({})
  healthSummaryMock.mockReset().mockResolvedValue({})
  updateCheckMock.mockReset()
})

afterEach(() => vi.useRealTimers())

describe('Operations: the components', () => {
  it('reads the components on the core health:read, never on an Engineer module read', async () => {
    state.perms = new Set(['health:status:read'])
    renderIntel(<OperationsView />)

    expect(
      await screen.findByText(/Server administrators can see/),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('heading', { name: 'Components' }),
    ).not.toBeInTheDocument()
    expect(statusMock).not.toHaveBeenCalled()
  })

  it('says everything is working when every component works', async () => {
    state.perms = new Set(['health:read'])
    renderIntel(<OperationsView />)

    expect(await screen.findByText('Everything is working.')).toHaveAttribute(
      'role',
      'status',
    )
  })

  it('says what is configured works, names what is not configured, and lists each state word', async () => {
    state.perms = new Set(['health:read'])
    statusMock.mockResolvedValue(
      statusOf({
        api: 'operational',
        store: 'operational',
        knowledge: 'not_configured',
      }),
    )
    renderIntel(<OperationsView />)

    expect(
      await screen.findByText(
        'Everything that is configured is working. Not configured: Knowledge retrieval.',
      ),
    ).toHaveAttribute('role', 'status')
    const list = screen.getByRole('list', { name: 'Components' })
    const rows = within(list).getAllByRole('listitem')
    expect(rows).toHaveLength(3)
    expect(rows[1]).toHaveTextContent(/Database.*Operational/)
    expect(rows[2]).toHaveTextContent(/Knowledge retrieval.*Not configured/)
  })

  it('names each component that is not working, and leaves out an optional one not set up', async () => {
    state.perms = new Set(['health:read'])
    statusMock.mockResolvedValue(
      statusOf({
        api: 'operational',
        store: 'outage',
        connectors: 'degraded',
        knowledge: 'not_configured',
      }),
    )
    renderIntel(<OperationsView />)

    expect(
      await screen.findByText('Needs attention: Database, Connectors.'),
    ).toHaveAttribute('role', 'status')
    expect(screen.queryByText('Everything is working.')).toBeNull()
    const list = screen.getByRole('list', { name: 'Components' })
    expect(within(list).getByText('Outage')).toBeInTheDocument()
    expect(within(list).getByText('Degraded')).toBeInTheDocument()
  })

  it('says what is wrong with the data directory that several servers share', async () => {
    state.perms = new Set(['health:read'])
    for (const [status, sentence] of [
      ['not_configured', /do not share one data directory/],
      ['degraded', /Another server still uses the data directory/],
      ['outage', /This server cannot lock the data directory/],
    ] as const) {
      statusMock.mockResolvedValue(
        statusOf({ api: 'operational', data_directory: status }),
      )
      const { unmount } = renderIntel(<OperationsView />)
      const row = (await screen.findByText(sentence)).closest(
        '[role="listitem"]',
      )
      expect(row).toHaveTextContent(/Shared data directory/)
      expect(
        within(row as HTMLElement).getByRole('link', {
          name: 'How to share it',
        }),
      ).toHaveAttribute('href', expect.stringContaining('#the-data-directory'))
      unmount()
    }
  })

  it('tells storage that does not answer from a data directory another server still uses', async () => {
    state.perms = new Set(['health:read'])
    // The engine gives both the same state; only its reason differs.
    const inUse = /Another server still uses the data directory/
    const silent = /The storage that holds the data directory does not answer/
    for (const [reason, says, not] of [
      [
        'the storage of the data directory does not answer; no session starts here until it does',
        silent,
        inUse,
      ],
      [
        'another server still uses the data directory; no session starts here until it gives it back',
        inUse,
        silent,
      ],
    ] as const) {
      statusMock.mockResolvedValue({
        ...statusOf({ api: 'operational' }),
        components: [{ name: 'data_directory', status: 'degraded', reason }],
      })
      const { unmount } = renderIntel(<OperationsView />)
      expect(await screen.findByText(says)).toBeVisible()
      expect(screen.queryByText(not)).toBeNull()
      unmount()
    }
  })

  it('names a component in a state this build cannot name, rather than calling it fine', async () => {
    state.perms = new Set(['health:read'])
    statusMock.mockResolvedValue(
      statusOf({ api: 'operational', store: 'weird' }),
    )
    renderIntel(<OperationsView />)

    expect(
      await screen.findByText('Needs attention: Database.'),
    ).toHaveAttribute('role', 'status')
    expect(screen.queryByText(/is working/)).toBeNull()
  })

  it('shows the failure with Retry when the status cannot be read, never that all is well', async () => {
    state.perms = new Set(['health:read'])
    statusMock.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    renderIntel(<OperationsView />)

    expect(
      await screen.findByRole('button', { name: /retry/i }),
    ).toBeInTheDocument()
    expect(screen.queryByText('Everything is working.')).toBeNull()
    expect(screen.queryByRole('list', { name: 'Components' })).toBeNull()
  })

  it('does not read the components without the health read', async () => {
    state.perms = new Set(['sessions:live:read'])
    renderIntel(<OperationsView />)
    await screen.findByText(/No live sessions/i)
    expect(statusMock).not.toHaveBeenCalled()
    expect(screen.queryByRole('heading', { name: 'Components' })).toBeNull()
  })
})

describe('Operations: the figures', () => {
  it('labels a truncated live-session count as a minimum', async () => {
    state.perms = new Set(['sessions:live:read'])
    state.recent = {
      sessionsQ: { isError: false },
      liveAnswer: { has_more: true },
      recentSessions: [session('s1', 'claude-code', 'running', ANA)],
    }
    renderIntel(<OperationsView />)
    const strip = document.querySelector('[data-slot="figures"]')
    expect(strip).not.toBeNull()
    expect(
      within(strip as HTMLElement).getByText(/counts are a minimum/),
    ).toBeVisible()
  })

  it('removes cached host figures after the host permission is lost', async () => {
    state.perms = new Set(['system:admin'])
    const view = renderIntel(<OperationsView />)
    await screen.findByText('Load · 1 min')
    await screen.findByText('Last backup')
    state.perms = new Set()
    view.rerender(<OperationsView />)
    expect(screen.queryByText('Load · 1 min')).not.toBeInTheDocument()
    expect(screen.queryByText('Disk free')).not.toBeInTheDocument()
    expect(screen.queryByText('Last backup')).not.toBeInTheDocument()
  })

  it('opens Backups from the last backup, in words with the exact time under it', async () => {
    state.perms = new Set(['system:admin'])
    listBackupsMock.mockResolvedValue({
      items: [
        { id: 'a', created_at: '2026-11-02T08:00:00Z' },
        { id: 'b', created_at: '2026-11-03T08:00:00Z' },
      ],
    })
    scheduleMock.mockResolvedValue({ last_backup: '2026-11-01T08:00:00Z' })
    renderIntel(<OperationsView />)
    const link = await screen.findByRole('link', { name: /Last backup/ })
    expect(link).toHaveAttribute('href', '/backups')
    // The newest of the list and the schedule, two hours before the clock.
    expect(within(link).getByText('2 hours ago')).toBeVisible()
    expect(within(link).getByText(/Nov \d+, 2026/)).toBeVisible()
  })

  it('says no backup has run, and that the last one is older than the goal', async () => {
    state.perms = new Set(['system:admin'])
    const first = renderIntel(<OperationsView />)
    const none = await screen.findByRole('link', { name: /Last backup/ })
    expect(within(none).getByText('None yet')).toBeVisible()
    expect(
      within(none).getByText('No backup has run on this server'),
    ).toBeVisible()
    first.unmount()

    listBackupsMock.mockResolvedValue({
      items: [{ id: 'a', created_at: '2026-10-01T08:00:00Z' }],
    })
    scheduleMock.mockResolvedValue({ rpo_exceeded: true })
    renderIntel(<OperationsView />)
    const old = await screen.findByRole('link', { name: /Last backup/ })
    expect(within(old).getByText('Older than your backup goal')).toBeVisible()
  })

  it('draws no backup figure when the backups cannot be read, and none without the system read', async () => {
    state.perms = new Set(['system:admin'])
    scheduleMock.mockRejectedValue(new ApiError(500, 'internal', 'down'))
    const { unmount } = renderIntel(<OperationsView />)
    await screen.findByText('Load · 1 min')
    await vi.waitFor(() => expect(scheduleMock).toHaveBeenCalled())
    expect(screen.queryByText('Last backup')).toBeNull()
    unmount()

    listBackupsMock.mockClear()
    scheduleMock.mockClear()
    state.perms = new Set(['health:read'])
    renderIntel(<OperationsView />)
    await screen.findByText('Everything is working.')
    expect(listBackupsMock).not.toHaveBeenCalled()
    expect(scheduleMock).not.toHaveBeenCalled()
  })

  it('draws no figure the server did not report', async () => {
    // A person who reads only the components: no figure at all, and none invented.
    state.perms = new Set(['health:read'])
    const { unmount } = renderIntel(<OperationsView />)
    await screen.findByText('Everything is working.')
    expect(document.querySelector('[data-slot="figures"]')).toBeNull()
    expect(
      screen.queryByText(/Availability|Requests per minute|Job queue/),
    ).toBeNull()
    unmount()

    // A system administrator who reads the host and the live sessions: what they report.
    state.perms = new Set(['health:read', 'system:admin', 'sessions:live:read'])
    state.recent = {
      sessionsQ: { isError: false },
      liveAnswer: { has_more: false },
      recentSessions: [session('s1', 'claude-code', 'running', ANA)],
    }
    const second = renderIntel(<OperationsView />)
    const strip = await waitFor(() => {
      const found = document.querySelector('[data-slot="figures"]')
      expect(found).not.toBeNull()
      return found as HTMLElement
    })
    await within(strip).findByText('Load · 1 min')
    expect(within(strip).getByText('Live sessions')).toBeVisible()
    expect(within(strip).getByText('0.42')).toBeVisible()
    expect(within(strip).getByText('Memory used')).toBeVisible()
    expect(within(strip).getByText('6 GiB')).toBeVisible()
    // The data folder lives on /, which has 20 GiB of its 100 GiB free.
    expect(within(strip).getByText('Disk free')).toBeVisible()
    expect(within(strip).getByText('20 GiB')).toBeVisible()
    expect(
      within(strip).queryByText(/Availability|Requests|Job queue/),
    ).toBeNull()
    second.unmount()

    // A host the engine cannot read (501): its three figures are not drawn.
    hostMock.mockRejectedValue(new ApiError(501, 'not_implemented', 'no host'))
    renderIntel(<OperationsView />)
    await screen.findByText(/Host metrics are not available/)
    const only = document.querySelector('[data-slot="figures"]') as HTMLElement
    expect(within(only).getByText('Live sessions')).toBeVisible()
    expect(within(only).queryByText('Load · 1 min')).toBeNull()
    expect(within(only).queryByText('Memory used')).toBeNull()
    expect(within(only).queryByText('Disk free')).toBeNull()
  })
})

// Status splits the components from the recent events where the edition that holds
// the health events fills that slot; without it the components stand alone.
describe('Operations: components and recent events', () => {
  it('shows the recent events beside the components when the slot is filled', async () => {
    state.perms = new Set(['health:read', 'health:status:read'])
    slots.OperationsEvents = () => (
      <section aria-label="Recent events">two events</section>
    )
    try {
      renderIntel(<OperationsView />)
      await screen.findByText('Everything is working.')
      const events = screen.getByRole('region', { name: 'Recent events' })
      expect(events.closest('[data-slot="status-split"]')).not.toBeNull()
    } finally {
      delete slots.OperationsEvents
    }
  })

  it('shows the components alone where no edition fills the slot', async () => {
    state.perms = new Set(['health:read', 'health:status:read'])
    renderIntel(<OperationsView />)
    await screen.findByText('Everything is working.')
    expect(screen.queryByRole('region', { name: 'Recent events' })).toBeNull()
  })

  // Status opens on the core health:read; the events are the health module's read
  // (health:status:read), so a person who holds only the first never asks for them.
  it('shows the components alone to a person who may not read the health events', async () => {
    state.perms = new Set(['health:read'])
    slots.OperationsEvents = () => (
      <section aria-label="Recent events">two events</section>
    )
    try {
      renderIntel(<OperationsView />)
      await screen.findByText('Everything is working.')
      expect(screen.queryByRole('region', { name: 'Recent events' })).toBeNull()
    } finally {
      delete slots.OperationsEvents
    }
  })
})

// The update figure reads the engine's last update check, which the engine keeps; opening
// this page asks the release channel nothing.
describe('Operations: the update figure', () => {
  const update = (over: Record<string, unknown>) => ({
    update: {
      enabled: true,
      available: false,
      up_to_date: true,
      channel: 'stable',
      current_version: '1.0.0',
      checked_at: '2026-11-03T09:00:00Z',
      ...over,
    },
  })
  const figures = () =>
    waitFor(() => {
      const found = document.querySelector('[data-slot="figures"]')
      expect(found).not.toBeNull()
      return found as HTMLElement
    })

  it('names the newer release from the cached check, and asks the channel nothing', async () => {
    state.perms = new Set(['health:status:read', 'system:admin'])
    healthSummaryMock.mockResolvedValue(
      update({ available: true, up_to_date: false, latest_version: '1.0.1' }),
    )
    renderIntel(<OperationsView />)
    const strip = await figures()
    expect(await within(strip).findByText('1.0.1 available')).toBeVisible()
    expect(within(strip).getByText('Update')).toBeVisible()
    expect(updateCheckMock).not.toHaveBeenCalled()
  })

  it('says the server is up to date, with when it was checked', async () => {
    state.perms = new Set(['health:status:read', 'system:admin'])
    healthSummaryMock.mockResolvedValue(update({}))
    renderIntel(<OperationsView />)
    const strip = await figures()
    expect(await within(strip).findByText('Up to date')).toBeVisible()
    expect(updateCheckMock).not.toHaveBeenCalled()
  })

  it('draws no update figure where the engine checks no channel, or for a person who is not a system administrator', async () => {
    state.perms = new Set(['health:read', 'system:admin'])
    const first = renderIntel(<OperationsView />)
    const strip = await figures()
    await within(strip).findByText('Load · 1 min')
    expect(within(strip).queryByText('Update')).toBeNull()
    first.unmount()
    // Unmounting keeps the calls the administrator's render made (the installation and
    // update figures both read the health summary): forget them, so the assertion below
    // is about the second person only.
    healthSummaryMock.mockClear()

    state.perms = new Set(['health:read'])
    healthSummaryMock.mockResolvedValue(update({}))
    renderIntel(<OperationsView />)
    await screen.findByText('Everything is working.')
    expect(healthSummaryMock).not.toHaveBeenCalled()
    expect(screen.queryByText('Up to date')).toBeNull()
  })
})

// The installation's own figures come from the engine's health summary: availability
// over the measured window, requests per minute, and the queue of waiting events.
describe('Operations: the installation figures', () => {
  it('draws availability, requests per minute and the job queue the engine reports', async () => {
    state.perms = new Set(['health:status:read', 'system:admin'])
    healthSummaryMock.mockResolvedValue({
      installation: {
        availability: 0.995,
        requests_per_minute: 12.4,
        window_minutes: 1440,
        queued_events: 3,
      },
    })
    renderIntel(<OperationsView />)
    const strip = await waitFor(() => {
      const found = document.querySelector('[data-slot="figures"]')
      expect(found).not.toBeNull()
      return found as HTMLElement
    })
    expect(await within(strip).findByText('Availability')).toBeVisible()
    expect(within(strip).getByText('99.5%')).toBeVisible()
    expect(within(strip).getByText('Requests per minute')).toBeVisible()
    expect(within(strip).getByText('12.4')).toBeVisible()
    expect(within(strip).getByText('Job queue')).toBeVisible()
    expect(within(strip).getByText('3')).toBeVisible()
  })

  it('draws no availability while the engine has answered no request in its window', async () => {
    state.perms = new Set(['health:status:read', 'system:admin'])
    healthSummaryMock.mockResolvedValue({
      installation: { requests_per_minute: 0, window_minutes: 2 },
    })
    renderIntel(<OperationsView />)
    const strip = await waitFor(() => {
      const found = document.querySelector('[data-slot="figures"]')
      expect(found).not.toBeNull()
      return found as HTMLElement
    })
    expect(await within(strip).findByText('Requests per minute')).toBeVisible()
    expect(within(strip).queryByText('Availability')).toBeNull()
    expect(within(strip).queryByText('Job queue')).toBeNull()
  })
})

// A damaged database answers every read, so only the check of its file says it.
describe('Operations: the database figure', () => {
  const strip = () =>
    waitFor(() => {
      const found = document.querySelector('[data-slot="figures"]')
      expect(found).not.toBeNull()
      return found as HTMLElement
    })

  it('says the database is damaged, with when it was checked', async () => {
    state.perms = new Set(['health:status:read', 'system:admin'])
    healthSummaryMock.mockResolvedValue({
      database: {
        state: 'damaged',
        checked_at: new Date(Date.now() - 3_600_000).toISOString(),
        damage: 'database disk image is malformed',
      },
    })
    renderIntel(<OperationsView />)
    const word = await within(await strip()).findByText('Damaged')
    expect(word).toHaveClass('text-danger')
    const cell = word.closest('[data-slot="figure"]') as HTMLElement
    expect(within(cell).getByText('Database')).toBeVisible()
    expect(within(cell).getByText(/^Checked /)).toBeVisible()
  })

  it('claims no health for a file nobody read yet, and draws nothing where the engine keeps no file', async () => {
    state.perms = new Set(['health:status:read', 'system:admin'])
    healthSummaryMock.mockResolvedValue({ database: { state: 'unchecked' } })
    const first = renderIntel(<OperationsView />)
    expect(
      await within(await strip()).findByText('Not checked yet'),
    ).toBeVisible()
    first.unmount()

    healthSummaryMock.mockResolvedValue({
      installation: { requests_per_minute: 0, window_minutes: 2 },
    })
    renderIntel(<OperationsView />)
    const figures = await strip()
    await within(figures).findByText('Requests per minute')
    expect(within(figures).queryByText('Database')).toBeNull()
  })
})

describe('Operations: the host', () => {
  it('charts CPU and memory with a sentence each, and the disks and folders as tables', async () => {
    state.perms = new Set(['system:admin'])
    const user = userEvent.setup()
    renderIntel(<OperationsView />)

    expect(
      await screen.findByRole('img', { name: /CPU.*peak 30%/ }),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('img', { name: /Memory.*6 GiB of 16 GiB/ }),
    ).toBeInTheDocument()

    const disks = screen.getByRole('figure', { name: 'Filesystems' })
    await user.click(within(disks).getByRole('button', { name: /table/i }))
    expect(
      within(disks).getByRole('row', { name: /\/dev\/sda1.*80%/ }),
    ).toBeInTheDocument()

    const folders = screen.getByRole('figure', { name: 'Session folders' })
    await user.click(within(folders).getByRole('button', { name: /table/i }))
    expect(
      within(folders).getByRole('row', { name: /run_alpha.*2 GiB/ }),
    ).toBeInTheDocument()
  })

  it('fills the CPU and memory areas with the neutral data color, not the brand orange', async () => {
    state.perms = new Set(['system:admin'])
    renderIntel(<OperationsView />)

    await screen.findByRole('img', { name: /CPU.*peak 30%/ })
    const cpuFill = document
      .querySelector('#grad-cpu_percent stop')
      ?.getAttribute('stop-color')
    expect(cpuFill).toBe(FALLBACK.slate)
    expect(cpuFill).not.toBe(FALLBACK.lead)
  })

  it('distinguishes memory and swap with separate non-orange data colors', async () => {
    state.perms = new Set(['system:admin'])
    renderIntel(<OperationsView />)

    const memory = await screen.findByRole('figure', { name: 'Memory' })
    const memoryColor = memory
      .querySelector('#grad-memory_used_bytes stop')
      ?.getAttribute('stop-color')
    const swapColor = memory
      .querySelector('#grad-swap_used_bytes stop')
      ?.getAttribute('stop-color')
    expect(memoryColor).toBe(FALLBACK.slate)
    expect(swapColor).toBe(FALLBACK.teal)
    expect(swapColor).not.toBe(memoryColor)
    expect(swapColor).not.toBe(FALLBACK.lead)
  })

  it('fills the filesystem bars with the neutral data color, not the brand orange', async () => {
    state.perms = new Set(['system:admin'])
    renderIntel(<OperationsView />)

    const disks = await screen.findByRole('figure', { name: 'Filesystems' })
    const barFills = await waitFor(() => {
      const fills = Array.from(
        disks.querySelectorAll('.recharts-bar-rectangle path'),
      ).map((bar) => bar.getAttribute('fill'))
      expect(fills.length).toBeGreaterThan(0)
      return fills
    })
    expect(barFills.every((fill) => fill === FALLBACK.slate)).toBe(true)
  })

  it('says a folder size is a minimum when the measurement stopped at its bound', async () => {
    state.perms = new Set(['system:admin'])
    hostMock.mockResolvedValue({
      ...HOST,
      session_folders: { ...HOST.session_folders, truncated: true },
    })
    renderIntel(<OperationsView />)
    expect(await screen.findByText(/sizes are a minimum/i)).toBeInTheDocument()
  })

  it('says the host cannot be read where the engine answers 501, and still shows the rest', async () => {
    state.perms = new Set(['system:admin', 'sessions:live:read'])
    hostMock.mockRejectedValue(new ApiError(501, 'not_implemented', 'no'))
    renderIntel(<OperationsView />)

    expect(
      await screen.findByText(/not available on this host/i),
    ).toBeInTheDocument()
    expect(await screen.findByText(/No live sessions/i)).toBeInTheDocument()
  })

  it('says in one sentence that the host has enough disk and memory', async () => {
    state.perms = new Set(['system:admin'])
    renderIntel(<OperationsView />)
    expect(
      await screen.findByText('The host has enough disk and memory.'),
    ).toHaveAttribute('role', 'status')
  })

  it('names the full disk that holds the data and the memory in use, never that all is well', async () => {
    state.perms = new Set(['system:admin'])
    hostMock.mockResolvedValue({
      ...HOST,
      memory: { ...HOST.memory, used_bytes: 15 * GiB },
      filesystems: [{ ...HOST.filesystems[0], used_bytes: 95 * GiB }],
    })
    renderIntel(<OperationsView />)
    const sentence = await screen.findByText(/The disk that holds your data/)
    expect(sentence).toHaveTextContent(
      'The disk that holds your data is 95% full. Memory is 94% in use.',
    )
    expect(
      screen.queryByText('The host has enough disk and memory.'),
    ).toBeNull()
  })

  it('does not call a disk that holds no data folder full', async () => {
    state.perms = new Set(['system:admin'])
    hostMock.mockResolvedValue({
      ...HOST,
      filesystems: [
        { ...HOST.filesystems[0], used_bytes: 80 * GiB },
        {
          mount: '/boot',
          device: '/dev/sda2',
          type: 'vfat',
          total_bytes: GiB,
          used_bytes: GiB,
        },
      ],
    })
    renderIntel(<OperationsView />)
    expect(
      await screen.findByText('The host has enough disk and memory.'),
    ).toBeVisible()
  })

  it('tells a person who may not read the host who can, instead of leaving it out silently', async () => {
    state.perms = new Set(['health:read'])
    const { unmount } = renderIntel(<OperationsView />)
    expect(
      await screen.findByText(/Server administrators can see this server/),
    ).toBeVisible()
    unmount()

    state.perms = new Set(['system:admin'])
    renderIntel(<OperationsView />)
    await screen.findByText('Load · 1 min')
    expect(screen.queryByText(/Server administrators can see/)).toBeNull()
  })

  it('does not ask for the host unless the person administers the system', async () => {
    state.perms = new Set(['sessions:live:read'])
    renderIntel(<OperationsView />)
    await screen.findByText(/No live sessions/i)
    expect(hostMock).not.toHaveBeenCalled()
    expect(screen.queryByRole('heading', { name: 'Host' })).toBeNull()
  })
})

describe('Operations: live sessions', () => {
  it('counts the live sessions by tool and by person, and leaves out the ended ones', async () => {
    state.perms = new Set(['sessions:live:read'])
    state.recent.recentSessions = [
      session('a', 'claude', 'running', ANA),
      session('b', 'claude', 'idle', ANA),
      session('c', 'codex', 'running', { kind: 'automation' }),
      session('d', 'claude', 'stopped', {
        kind: 'user',
        user_id: 'u2',
        name: 'Bo',
      }),
    ]
    const user = userEvent.setup()
    renderIntel(<OperationsView />)

    expect(
      await screen.findByRole('img', { name: /3 live sessions by tool/ }),
    ).toBeInTheDocument()

    const byTool = screen.getByRole('figure', { name: 'Live sessions by tool' })
    await user.click(within(byTool).getByRole('button', { name: /table/i }))
    expect(
      within(byTool).getByRole('row', { name: /Claude Code.*2/ }),
    ).toBeInTheDocument()
    expect(
      within(byTool).getByRole('row', { name: /Codex.*1/ }),
    ).toBeInTheDocument()

    const byPerson = screen.getByRole('figure', {
      name: 'Live sessions by person',
    })
    await user.click(within(byPerson).getByRole('button', { name: /table/i }))
    expect(
      within(byPerson).getByRole('row', { name: /Ana.*2/ }),
    ).toBeInTheDocument()
    expect(
      within(byPerson).getByRole('row', { name: /Automation.*1/ }),
    ).toBeInTheDocument()
    expect(within(byPerson).queryByRole('row', { name: /Bo/ })).toBeNull()
  })

  it('says no session is live rather than drawing an empty chart', async () => {
    state.perms = new Set(['sessions:live:read'])
    renderIntel(<OperationsView />)
    expect(await screen.findByText(/No live sessions/i)).toBeInTheDocument()
  })

  it('says the count is a floor when the live page was cut', async () => {
    state.perms = new Set(['sessions:live:read'])
    state.recent.liveAnswer = { has_more: true }
    state.recent.recentSessions = [session('a', 'claude', 'running', ANA)]
    renderIntel(<OperationsView />)
    const live = screen.getByRole('region', { name: 'Live sessions' })
    expect(within(live).getByText(/more are open/i)).toBeInTheDocument()
  })
})

describe('Operations: the Community page', () => {
  it('has no usage section, whatever the person may read: Models holds it', async () => {
    state.perms = new Set([
      'health:read',
      'system:admin',
      'sessions:live:read',
      'sessions:run:read',
      'sessions:account:read',
    ])
    renderIntel(<OperationsView />)
    expect(
      await screen.findByText('Everything is working.'),
    ).toBeInTheDocument()
    expect(await screen.findByText(/No live sessions/i)).toBeInTheDocument()
    expect(await screen.findByRole('img', { name: /CPU/ })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Usage' })).toBeNull()
    expect(document.body).not.toHaveTextContent(/\$|cost|spend/i)
  })
})

describe('Operations: the range', () => {
  it('says the host keeps 24 hours when a longer range is chosen', async () => {
    state.perms = new Set(['system:admin'])
    const user = userEvent.setup()
    renderIntel(<OperationsView />)
    await screen.findByRole('img', { name: /CPU/ })
    expect(screen.queryByText(/keeps 24 hours/i)).toBeNull()

    await user.click(screen.getByRole('radio', { name: '7 days' }))
    expect(screen.getByText(/keeps 24 hours/i)).toBeInTheDocument()
  })
})
