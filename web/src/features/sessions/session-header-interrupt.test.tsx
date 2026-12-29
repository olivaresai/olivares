// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// acceptance (refresh 05, real Claude Code 2.1.287): `olivares session interrupt` ended a
// running 60 s command at once and the session stayed open, but the console offered
// only Stop, which ends the session. The interrupt lived in the drawer's Live tab. Where a
// session has no composer to stop its turn from, its header's menu offers both, each named
// for what it does, from the same capability answer.
import { onlineManager } from '@tanstack/react-query'
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient, renderIntel } from '@/test/intel'
import type { RunDTO } from '@/lib/api/sessions/types'
import { mergeSessions } from './provenance'
import type { LiveDTO } from './types'
import { SessionNarrative } from './session-narrative'
import type { SessionResolution } from './use-session-resolution'
import './i18n'
import '@/features/agentops/i18n'

const auth = vi.hoisted(() => ({
  activeTenant: 'tnt-demo' as string | null,
  principal: { user_id: 'user-a' },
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

const ops = vi.hoisted(() => ({
  interrupt: vi.fn(),
  stop: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', async (importOriginal) => {
  const real = await importOriginal<typeof import('@/lib/api/sessions/api')>()
  return {
    ...real,
    agentOpsApi: { ...(real.agentOpsApi as object), ...ops },
  }
})
// The attach stream has its own tests; here it is simply open.
vi.mock('@/features/agentops/attach', () => ({
  useRunAttach: () => ({
    status: 'open',
    ended: false,
    ioUnavailable: null,
    retry: () => {},
  }),
}))

function live(): LiveDTO {
  return {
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
    duration_seconds: 20,
    provider: 'claude',
    provider_profile_ref: 'ppf_claude',
    run_ref: 'run-1',
    posture: 'enforced',
    engine: 'claude',
  }
}

function run(over: Partial<RunDTO> = {}): RunDTO {
  return {
    process_state: 'running',
    peers: [],
    reads_conversation: true,
    reads_agent_transcripts: true,
    run_ref: 'run-1',
    name: 'run: sleep 60',
    transport: 'stream-json',
    permission_mode: 'default',
    isolation: 'native',
    state: 'running',
    last_event_seq: 3,
    pep_provisioned: true,
    record_io: true,
    critical: false,
    provider_profile_ref: 'ppf_claude',
    provider_driver: 'claude',
    live_ref: 'lr-a',
    ...over,
  }
}

function renderHeader(r: RunDTO, runWrite = true) {
  const l = live()
  const session = mergeSessions([l], [r])[0]!
  const resolution: SessionResolution = {
    target: { liveRef: 'lr-a' },
    session,
    live: l,
    runs: [r],
    related: [],
    streamStatus: 'open',
    operateUnknown: false,
    observeUnknown: false,
    loading: false,
    grants: { liveRead: true, runRead: true, runWrite, runAdmin: false },
  }
  // A new element on each call: React skips a rerender of the identical
  // element, so the header would never read the tenant switched to.
  const tree = () => (
    <SessionNarrative
      resolution={resolution}
      pinned={false}
      onTogglePin={null}
      onOpenDetail={() => {}}
      evidence="checks"
      onExpandEvidence={() => {}}
    />
  )
  const qc = createTestQueryClient()
  const view = renderIntel(tree(), { queryClient: qc })
  return { qc, rerender: () => view.rerender(tree()) }
}

beforeEach(() => {
  vi.clearAllMocks()
  auth.activeTenant = 'tnt-demo'
  auth.can = () => true
  ops.interrupt.mockResolvedValue({ accepted: true })
})

/** Opens the header's menu, where the session's actions are. */
async function openMenu() {
  await userEvent.click(screen.getByTestId('narrative-menu'))
  await screen.findByRole('menu')
}
const item = (name: string) => screen.queryByRole('menuitem', { name })

describe('session header — Stop stops the turn and keeps the session', () => {
  it('Stop interrupts the running turn and never ends the session', async () => {
    renderHeader(run())
    await openMenu()
    await userEvent.click(item('Stop')!)
    await waitFor(() =>
      expect(ops.interrupt).toHaveBeenCalledWith('run-1', undefined, {
        tenant: 'tnt-demo',
      }),
    )
    expect(ops.stop).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  // An interrupt paused offline never reaches the tenant switched to: the click's
  // intent names the authority boundary it was made under, and the request names the
  // tenant it was pressed in. Across a switch the intent no longer holds, so nothing is
  // sent rather than the interrupt landing in the other organization.
  it('sends no paused interrupt into the tenant switched to', async () => {
    const { rerender, qc } = renderHeader(run())
    await openMenu()
    onlineManager.setOnline(false)
    try {
      await userEvent.click(item('Stop')!)
      expect(ops.interrupt).not.toHaveBeenCalled()
      // The click left the write paused, waiting for the network.
      expect(qc.getMutationCache().findAll({ status: 'pending' })).not.toEqual(
        [],
      )

      auth.activeTenant = 'tnt-other'
      rerender()
      act(() => onlineManager.setOnline(true))
      // The paused write has settled (refused at dispatch) or was dropped
      // with its boundary: a signal to wait on. A fixed sleep can end before
      // a loaded runner resumes the write, and then proves nothing.
      await waitFor(() =>
        expect(qc.getMutationCache().findAll({ status: 'pending' })).toEqual(
          [],
        ),
      )

      expect(ops.interrupt).not.toHaveBeenCalledWith(
        'run-1',
        undefined,
        expect.objectContaining({ tenant: 'tnt-other' }),
      )
      expect(ops.interrupt).not.toHaveBeenCalled()
    } finally {
      onlineManager.setOnline(true)
    }
  })

  it('ending the session is its own control, named for what it does', async () => {
    renderHeader(run())
    await openMenu()
    await userEvent.click(item('End session')!)
    expect(ops.interrupt).not.toHaveBeenCalled()
    expect(await screen.findByRole('dialog')).toBeInTheDocument()
  })

  it('presents the work fence of a work-bound run', async () => {
    renderHeader(run({ work_item_id: 'work-a', work_lease_fence: 7 }))
    await openMenu()
    await userEvent.click(item('Stop')!)
    await waitFor(() =>
      expect(ops.interrupt).toHaveBeenCalledWith('run-1', 7, {
        tenant: 'tnt-demo',
      }),
    )
  })

  it.each([
    ['an idle run', run({ state: 'idle' })],
    ['a relayed run', run({ transport: 'remote-control' })],
  ])('offers no Stop for %s: only End session', async (_, r) => {
    renderHeader(r)
    await openMenu()
    expect(item('Stop')).toBeNull()
    expect(item('End session')).toBeInTheDocument()
  })

  it('offers neither to a person who may not write to the run', async () => {
    auth.can = () => false
    renderHeader(run(), false)
    await openMenu()
    expect(item('Stop')).toBeNull()
    expect(item('End session')).toBeNull()
  })
})

// MC: a Grok Build or OpenCode run says the MCP servers in its own settings are not
// governed; the session view shows the engine's sentence as-is, and nothing otherwise.
describe('session header — the engine warning for ungoverned tool MCP servers', () => {
  const sentence =
    "MCP servers configured in this tool's own settings are not governed by Olivares."
  it('shows the sentence as-is when the run carries it', () => {
    renderHeader(
      run({ provider_driver: 'grok', mcp_governance_warning: sentence }),
    )
    expect(screen.getByText(sentence)).toHaveAttribute('role', 'note')
  })
  it('shows nothing when the run does not', () => {
    renderHeader(run())
    expect(screen.queryByText(/not governed by Olivares/)).toBeNull()
  })
})

// A secret granted to the person who started the session is not in it; the
// session view shows the engine's sentence as-is, and nothing otherwise.
describe('session header: the engine sentence for a granted secret that is not delivered', () => {
  const sentence =
    'Granted secrets (env/facturas) are not available in this kind of session, whose requests do not pass through this server: to use them, start a session on a provider your administrators added.'
  it('shows the sentence as-is when the run carries it', () => {
    renderHeader(run({ secret_grant_notice: sentence }))
    expect(screen.getByText(sentence)).toHaveAttribute('role', 'note')
  })
  it('shows nothing when the run does not', () => {
    renderHeader(run())
    expect(screen.queryByText(/granted to the person/)).toBeNull()
  })
})
