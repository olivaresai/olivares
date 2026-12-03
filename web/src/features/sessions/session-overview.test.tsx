// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE FACTS THE THREAD'S HEADER NO LONGER SAYS: the working folder in plain words, who
// manages the session, its mode and what it did. A session with no conversation of its own
// paints this block as the thread's body.
import { act, cleanup, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'
import { COST_VIEW } from '@/features/registry'
import type { RunDTO } from '@/lib/api/sessions/types'
import { mergeSessions } from './provenance'
import { SessionOverview } from './session-overview'
import type { LiveDTO } from './types'
import type { SessionResolution } from './use-session-resolution'
import './i18n'
import '@/features/agentops/i18n'

const auth = vi.hoisted(() => ({
  activeTenant: 'tnt-demo' as string | null,
  can: (_: string): boolean => true,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))
vi.mock('./api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./api')>()),
  sessionsApi: {
    timelineById: vi
      .fn()
      .mockResolvedValue({ items: [], has_more: false, cursor: '' }),
    timeline: vi
      .fn()
      .mockResolvedValue({ items: [], has_more: false, cursor: '' }),
  },
}))

const live: LiveDTO = {
  session_ref: 'sess-a',
  live_ref: 'lr-a',
  attribution: 'managed',
  cc_state: 'active',
  input_tokens: 0,
  output_tokens: 0,
  cost_micro_usd: 0,
  event_count: 1,
  tool_call_count: 1,
  first_event_at: '2026-10-01T18:23:40Z',
  last_event_at: '2026-10-01T18:24:00Z',
  duration_seconds: 8,
  run_ref: 'run-1',
  provider_profile_ref: 'ppf_team',
}

function run(over: Partial<RunDTO> = {}): RunDTO {
  return {
    process_state: 'running',
    peers: [],
    reads_conversation: false,
    reads_agent_transcripts: false,
    run_ref: 'run-1',
    transport: 'stream-json',
    permission_mode: 'default',
    isolation: 'native',
    state: 'running',
    last_event_seq: 0,
    pep_provisioned: true,
    record_io: true,
    critical: false,
    live_ref: 'lr-a',
    provider_profile_ref: 'ppf_team',
    ...over,
  }
}

function renderOverview(
  r: RunDTO,
  frameCwd?: string | null,
  liveOver: Partial<LiveDTO> = {},
) {
  const liveRow = { ...live, ...liveOver }
  const resolution: SessionResolution = {
    target: { liveRef: 'lr-a' },
    session: mergeSessions([liveRow], [r])[0]!,
    live: liveRow,
    runs: [r],
    related: [],
    streamStatus: 'open',
    operateUnknown: false,
    observeUnknown: false,
    loading: false,
    grants: { liveRead: true, runRead: true, runWrite: true, runAdmin: false },
  }
  renderIntel(
    <SessionOverview
      resolution={resolution}
      evidence="checks"
      onExpandEvidence={() => {}}
      frameCwd={frameCwd}
    />,
  )
}

beforeEach(() => {
  auth.can = () => true
})

describe('SessionOverview — the working folder', () => {
  it('names the session temporary folder, with the path on the hover', () => {
    renderOverview(run({ workspace_path: '/sessions/run_1' }))
    const line = screen.getByTestId('conversation-folder')
    expect(line).toHaveTextContent(
      'Working folder: temporary folder for this session',
    )
    expect(line).toHaveAttribute('title', '/sessions/run_1')
  })

  it('keeps an explicitly selected folder visible, whole', () => {
    renderOverview(
      run({ workspace_ref: 'folder-1', workspace_path: '/projects/example' }),
    )
    expect(screen.getByTestId('conversation-folder')).toHaveTextContent(
      'Working folder: /projects/example',
    )
    expect(
      screen.getByRole('button', { name: 'Copy /projects/example' }),
    ).toBeInTheDocument()
    expect(screen.queryByText(/temporary folder/)).toBeNull()
  })

  it('keeps translation markup in a path inert', () => {
    const value = '</path><path value="/tmp/spoof">'
    renderOverview(run({ workspace_ref: 'folder-1', workspace_path: value }))
    const code = document.querySelector('[data-slot="path-text"] code')!
    expect(code).toHaveAttribute('title', value)
    expect(code).not.toHaveAttribute('title', '/tmp/spoof')
  })

  it('falls back to the folder the tool named in its first frame', () => {
    renderOverview(run(), '/engine/dir')
    expect(screen.getByTestId('conversation-folder')).toHaveTextContent(
      'Working folder: /engine/dir',
    )
    expect(screen.queryByTestId('conversation-cwd-warning')).toBeNull()
  })

  it('says nothing when no folder is known', () => {
    renderOverview(run())
    expect(screen.queryByTestId('conversation-folder')).toBeNull()
  })

  it('ticks the elapsed figure of an active session once a second, past its last event', () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-10-18T12:00:00Z'))
    try {
      renderOverview(run(), null, {
        duration_seconds: 300,
        last_event_at: new Date(Date.now() - 61_000).toISOString(),
      })
      // 300 engine seconds + the 61 that passed since the last event.
      expect(screen.getByTestId('narrative-facts').textContent).toMatch(
        /^worked for 6m 1s/,
      )
      act(() => {
        vi.advanceTimersByTime(1000)
      })
      expect(screen.getByTestId('narrative-facts').textContent).toMatch(
        /^worked for 6m 2s/,
      )
      act(() => {
        vi.advanceTimersByTime(1000)
      })
      expect(screen.getByTestId('narrative-facts').textContent).toMatch(
        /^worked for 6m 3s/,
      )
    } finally {
      vi.useRealTimers()
    }
  })

  it('never extrapolates an ended session past the engine figure', () => {
    renderOverview(run(), null, {
      cc_state: 'ended',
      duration_seconds: 300,
      last_event_at: new Date(Date.now() - 61_000).toISOString(),
    })
    expect(screen.getByTestId('narrative-facts').textContent).toMatch(
      /^worked for 5m\b/,
    )
  })
})

describe('SessionOverview — the badges', () => {
  // the regression: "Managed by Olivares" sat on every session Olivares started, the normal
  // case, and explained nothing. A chip is shown only for a session that came another way.
  it('says the mode the tool reported, and no chip for a session Olivares started', () => {
    renderOverview(run({ tool_mode: 'plan', provider_driver: 'claude' }))
    expect(screen.queryByText('Managed by Olivares')).toBeNull()
    expect(screen.queryByText('Observed via source')).toBeNull()
    expect(screen.getByTestId('narrative-mode')).toHaveTextContent('Read only')
  })
})

describe('SessionOverview — a session that came another way', () => {
  it('keeps the chip that says where an observed session came from', () => {
    renderOverview(
      run({ tool_mode: 'plan', provider_driver: 'claude' }),
      null,
      {
        attribution: 'observed',
      },
    )
    expect(screen.getByText('Observed via source')).toBeInTheDocument()
  })
})

describe('SessionOverview — what the session has spent', () => {
  it('keeps the usage in the Context pane, where the header has no room for it', () => {
    renderOverview(run({ input_tokens: 12, output_tokens: 18 }))
    expect(screen.getByTestId('context-usage')).toHaveTextContent(
      '12 in / 18 out tokens',
    )
    expect(screen.queryByTestId('narrative-usage')).toBeNull()
  })

  it('paints no usage line when the tool reported nothing', () => {
    renderOverview(run())
    expect(screen.queryByTestId('context-usage')).toBeNull()
  })

  it('says what the session cost to a person who can open Usage', () => {
    renderOverview(
      run({ input_tokens: 12, output_tokens: 18, cost_micro_usd: 42000 }),
    )
    expect(screen.getByTestId('context-usage')).toHaveTextContent('$0.042')
    cleanup()
    // No meter: the facts line says it.
    renderOverview(run(), undefined, { cost_micro_usd: 42000 })
    expect(screen.getByTestId('narrative-facts')).toHaveTextContent('$0.042')
  })

  it('keeps the session cost where Usage does not open (U1)', () => {
    // The Usage page and the cost view are Engineer; what this session cost is said in it
    // in every edition, with no link to a page this person cannot open (in an edition
    // without the cost view there is no link either).
    auth.can = (permission) =>
      permission !== 'sessions:account:read' &&
      permission !== COST_VIEW?.permission
    renderOverview(
      run({ input_tokens: 12, output_tokens: 18, cost_micro_usd: 42000 }),
    )
    const meter = screen.getByTestId('context-usage')
    expect(meter).toHaveTextContent('12 in / 18 out tokens · $0.042')
    expect(meter.querySelector('a')).toBeNull()
    cleanup()
    renderOverview(run({ input_tokens: 12, output_tokens: 18 }))
    expect(screen.getByTestId('context-usage')).toHaveTextContent(
      'cost not reported',
    )
    cleanup()
    renderOverview(run(), undefined, { cost_micro_usd: 42000 })
    expect(screen.getByTestId('narrative-facts')).toHaveTextContent('$0.042')
  })
})
