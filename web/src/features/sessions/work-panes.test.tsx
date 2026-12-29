// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE TWO PANES THAT READ A SESSION: the narrative and the context.
//
// What these cases are for is the distinction the product's own rule makes (§5): nothing here, a read that failed, and a permission boundary are three different
// screens. A pane is the cheapest place to collapse them into one, so each is driven.
import { cleanup, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'
import type { RunActivityDTO, RunDTO } from '@/lib/api/sessions/types'
import { gitpublishApi } from '@/features/gitpublish/api'
import { http } from '@/lib/api/client'
import { mergeSessions } from './provenance'
import { agentPanel, decodeSessionAddress } from './session-address'
import type { LiveDTO, TimelineDTO } from './types'
import { SessionContextPane } from './session-context-pane'
import { SessionNarrative } from './session-narrative'
import type { SessionResolution } from './use-session-resolution'
import './i18n'
import '@/features/agentops/i18n'

const auth = vi.hoisted(() => ({
  activeTenant: 'tnt-demo' as string | null,
  can: (_: string): boolean => true,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))

const api = vi.hoisted(() => ({
  timelineById: vi.fn(),
  timeline: vi.fn(),
}))
vi.mock('./api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./api')>()),
  sessionsApi: api,
}))

const ops = vi.hoisted(() => ({
  listWorkspaces: vi.fn(),
  getWorkspace: vi.fn(),
  getProfile: vi.fn(),
  activity: vi.fn(),
  activityAgent: vi.fn(),
  changes: vi.fn(),
  gitStatus: vi.fn(),
  resume: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', async (importOriginal) => {
  const real = await importOriginal<typeof import('@/lib/api/sessions/api')>()
  return {
    ...real,
    agentOpsApi: { ...(real.agentOpsApi as object), ...ops },
  }
})

function live(over: Partial<LiveDTO> = {}): LiveDTO {
  return {
    session_ref: 'sess-a',
    live_ref: 'lr-a',
    attribution: 'managed',
    cc_state: 'active',
    input_tokens: 10,
    output_tokens: 20,
    cost_micro_usd: 42_000,
    event_count: 3,
    tool_call_count: 2,
    first_event_at: '2026-09-18T09:00:00Z',
    last_event_at: '2026-09-18T09:00:15Z',
    duration_seconds: 15,
    provider: 'claude',
    provider_profile_ref: 'ppf_team',
    // MANAGED, so the run the plane launched joins this exact row — which is the
    // shape the join actually produces for a launched session.
    run_ref: 'run-1',
    environment_ref: 'env-prod',
    posture: 'enforced',
    engine: 'claude',
    ...over,
  }
}

/** What the engine reads of each tool's own record, as a run publishes it: Claude's conversation
 * and its subagents' transcripts, Codex's conversation, nothing of the others'. */
function readsOf(
  driver: string | undefined,
): Pick<RunDTO, 'reads_conversation' | 'reads_agent_transcripts'> {
  return {
    reads_conversation: driver === 'claude' || driver === 'codex',
    reads_agent_transcripts: driver === 'claude',
  }
}

function run(over: Partial<RunDTO> = {}): RunDTO {
  return {
    process_state: 'running',
    peers: [],
    ...readsOf(over.provider_driver),
    run_ref: 'run-1',
    name: 'nightly-indexer',
    transport: 'stream-json',
    permission_mode: 'default',
    isolation: 'native',
    state: 'running',
    last_event_seq: 3,
    pep_provisioned: true,
    record_io: true,
    critical: false,
    workspace_ref: 'ws-main',
    provider_profile_ref: 'ppf_team',
    live_ref: 'lr-a',
    ...over,
  }
}

/** A resolution shaped exactly like the hook's, with nothing invented. */
function resolution(over: Partial<SessionResolution> = {}): SessionResolution {
  const l = over.live === undefined ? live() : over.live
  const runs = over.runs ?? []
  const merged = mergeSessions(l ? [l] : [], runs)
  return {
    target: { liveRef: 'lr-a' },
    session: merged[0] ?? {
      key: 'live:lr-a',
      liveRef: 'lr-a',
      runs: [],
      provenance: 'discovered',
      control: 'observe',
      lastActivityMs: 0,
    },
    live: l ?? undefined,
    runs,
    related: [],
    streamStatus: 'open',
    operateUnknown: false,
    observeUnknown: false,
    loading: false,
    grants: { liveRead: true, runRead: true, runWrite: true, runAdmin: false },
    ...over,
  }
}

function page(items: TimelineDTO[], hasMore = false) {
  return { items, has_more: hasMore, cursor: '' }
}

beforeEach(() => {
  vi.clearAllMocks()
  auth.can = () => true
  api.timelineById.mockResolvedValue(page([]))
  api.timeline.mockResolvedValue(page([]))
  ops.listWorkspaces.mockResolvedValue({ items: [], has_more: false })
  ops.getWorkspace.mockRejectedValue(new Error('folder lookup failed'))
  ops.getProfile.mockRejectedValue(new Error('not found'))
  ops.changes.mockResolvedValue({ folder: 'main', files: [], truncated: false })
})

function renderNarrative(over: Partial<SessionResolution> = {}, props = {}) {
  const onTogglePin = vi.fn()
  const onOpenDetail = vi.fn()
  const onExpandEvidence = vi.fn()
  renderIntel(
    <SessionNarrative
      resolution={resolution(over)}
      pinned={false}
      onTogglePin={onTogglePin}
      onOpenDetail={onOpenDetail}
      evidence="checks"
      onExpandEvidence={onExpandEvidence}
      {...props}
    />,
  )
  return { onTogglePin, onOpenDetail, onExpandEvidence }
}

describe('SessionNarrative — work told as work', () => {
  it('does not show a cached failure reason after run-read permission is lost', () => {
    renderNarrative({
      runs: [
        run({ state: 'failed', reason: 'Sensitive cached failure reason' }),
      ],
      grants: {
        liveRead: true,
        runRead: false,
        runWrite: false,
        runAdmin: false,
      },
    })
    expect(
      screen.queryByText('Sensitive cached failure reason'),
    ).not.toBeInTheDocument()
  })
  it('puts a failed launch reason in the session view without a retry dead end', async () => {
    const reason =
      'the session was not started because its network boundary could not be set up: the host or container must allow unprivileged user and network namespaces and Landlock: operation not permitted'
    renderNarrative({ runs: [run({ state: 'failed', reason })] })
    expect(await screen.findByText(reason)).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Start again' }),
    ).not.toBeInTheDocument()
  })
  it('tells the sentence and the figures the engine sent', async () => {
    // Ended: the duration figure is the engine's final one, never extrapolated
    // (an active session's ticking figure has its own tests).
    renderNarrative({
      live: live({ summary: 'Filed PR #77', cc_state: 'ended' }),
    })
    expect(await screen.findByText('Filed PR #77')).toBeInTheDocument()
    const facts = screen.getByTestId('narrative-facts')
    expect(facts).toHaveTextContent('worked for 15s')
    expect(facts).toHaveTextContent('2 tool calls')
    expect(facts).toHaveTextContent('3 events')
  })

  it('shows no objective line, and never the reference as one, when the engine reported none', async () => {
    // The bottom rung of the ladder is not a description of the work, so it is not
    // printed as one; and a sentence saying "no objective" was empty noise (Root, 09).
    renderNarrative({ live: live({ session_ref: 'sess-a' }) })
    await screen.findByTestId('session-narrative')
    expect(screen.queryByText(/reported no objective/i)).toBeNull()
    expect(screen.queryByText('sess-a', { selector: 'p' })).toBeNull()
  })

  it('does not say that when the engine DID report one', async () => {
    renderNarrative({ live: live({ goal: 'ship the release' }) })
    await screen.findByText('ship the release')
    expect(screen.queryByText(/reported no objective/i)).toBeNull()
  })

  it('separates "no telemetry yet" from "the read failed"', async () => {
    renderNarrative({ live: undefined, observeUnknown: false })
    expect(await screen.findByText(/No session activity/i)).toBeInTheDocument()

    renderNarrative({ live: undefined, observeUnknown: true })
    expect(await screen.findByText(/could not be read/i)).toBeInTheDocument()
  })

  it('shows a permission boundary calmly, and it is not an error', async () => {
    renderNarrative({
      grants: {
        liveRead: false,
        runRead: false,
        runWrite: false,
        runAdmin: false,
      },
    })
    const forbidden = await screen.findByText(/Sessions not authorized/i)
    expect(forbidden).toBeInTheDocument()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  // New session belongs to the page header (sessions listed) or to the one empty state
  // (none): a third copy here was one of the four the 26.10.1 review counted.
  it('says to choose a session when none is open, without a New session of its own', async () => {
    renderNarrative({ target: null })
    expect(await screen.findByText('Select a session')).toBeInTheDocument()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('tells the person when an engine restart cut the turn and awaits resume approval', async () => {
    renderNarrative({
      runs: [
        run({
          state: 'stopped',
          reason: 'the engine stopped; resume the session to continue',
          resume_approval_ref: 'apr_resume',
          last_turn: {
            ordinal: 1,
            command_id: null,
            state: 'cut',
            source: 'opencode',
            started_at: '2026-11-21T10:00:00Z',
          },
        }),
      ],
    })
    const status = await screen.findByText(
      /This session was interrupted by a restart and needs approval before it can resume\./i,
    )
    expect(status).toHaveTextContent(/interrupted/i)
    expect(status).toHaveTextContent(/approval/i)
  })

  it('tells the person when an engine restart cut the turn and can be resumed', async () => {
    renderNarrative({
      runs: [
        run({
          state: 'stopped',
          reason: 'the engine stopped; resume the session to continue',
          last_turn: {
            ordinal: 1,
            command_id: null,
            state: 'cut',
            source: 'opencode',
            started_at: '2026-11-21T10:00:00Z',
          },
        }),
      ],
    })
    const status = await screen.findByText(
      /This session was interrupted by a restart\. Resume to continue the turn\./i,
    )
    expect(status).toHaveTextContent(/interrupted/i)
    expect(status).toHaveTextContent(/resume/i)
  })

  it('tells the person when the server could not continue the session after a restart', async () => {
    renderNarrative({
      runs: [
        run({
          state: 'failed',
          reason:
            'exit 1; the server restarted and could not continue this session by itself',
        }),
      ],
    })
    expect(
      await screen.findByText(
        /The server restarted and could not continue this session by itself\. Check its last step, then resume it\./,
      ),
    ).toBeVisible()
  })

  const CUT =
    'a tool call was waiting for human approval: the request was cut and closed, not approved'
  const turn = (source: string) => ({
    ordinal: 2,
    command_id: null,
    state: 'open' as const,
    source,
    started_at: '2026-12-21T10:00:00Z',
  })

  it('tells the person that a restart closed the approval the session waited on', async () => {
    renderNarrative({
      runs: [
        run({
          state: 'stopped',
          reason: `the engine stopped; resume the session to continue; ${CUT}`,
        }),
      ],
    })
    expect(
      await screen.findByText(/A restart closed the approval request/),
    ).toHaveTextContent(/did not run/)
    expect(screen.getByText(/interrupted by a restart/)).toBeInTheDocument()
  })

  it('still says it after the resume, until the next turn of the person', async () => {
    const reason = `resumed automatically after the engine stopped; ${CUT}`
    renderNarrative({
      runs: [
        run({ state: 'running', reason, last_turn: turn('continuation') }),
      ],
    })
    expect(
      await screen.findByText(/A restart closed the approval request/),
    ).toBeInTheDocument()
    cleanup()
    renderNarrative({
      runs: [run({ state: 'running', reason, last_turn: turn('user') })],
    })
    expect(await screen.findByTestId('narrative-menu')).toBeInTheDocument()
    expect(
      screen.queryByText(/A restart closed the approval request/),
    ).toBeNull()
  })
})

describe('SessionNarrative — a session that sleeps, and one a restart cut', () => {
  const cut = (over: Partial<RunDTO> = {}) =>
    ({
      ...run({
        state: 'stopped',
        reason: 'the engine stopped; resume the session to continue',
        ...over,
      }),
      restart_cut_approval: true,
    }) as RunDTO

  it('says it sleeps in plain words, with Wake beside it', async () => {
    const user = userEvent.setup()
    ops.resume.mockResolvedValue({})
    renderNarrative({
      runs: [
        {
          ...run({ state: 'stopped', reason: 'hibernated_on_boot' }),
          hibernated: true,
        } as RunDTO,
      ],
    })
    expect(
      await screen.findByText(
        'This session is asleep to free memory. The conversation is kept.',
      ),
    ).toBeInTheDocument()
    expect(document.body.textContent).not.toMatch(/hibernat/i)
    await user.click(screen.getByRole('button', { name: 'Wake' }))
    expect(ops.resume).toHaveBeenCalledWith('run-1', undefined, {
      tenant: 'tnt-demo',
    })
  })

  it('says a wake that waits for an approval waits, and offers no second one', async () => {
    renderNarrative({
      runs: [
        {
          ...run({ state: 'stopped', resume_approval_ref: 'apr_wake' }),
          hibernated: true,
        } as RunDTO,
      ],
    })
    expect(
      await screen.findByText(/needs an approval to wake/),
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Wake' })).toBeNull()
  })

  it.each([
    ['stopped', cut()],
    ['running again', cut({ state: 'running', reason: 'resumed' })],
  ])(
    'goes on and asks again with one button for a session %s after a restart closed its request',
    async (_what, session) => {
      const user = userEvent.setup()
      const post = vi.spyOn(http, 'post').mockResolvedValue({})
      renderNarrative({ runs: [session] })
      expect(
        await screen.findByText(/A restart closed the approval request/),
      ).toBeInTheDocument()
      // One step for one stop: nothing beside it says Resume.
      expect(screen.queryByRole('button', { name: 'Resume' })).toBeNull()
      await user.click(
        screen.getByRole('button', { name: 'Continue and ask again' }),
      )
      expect(post).toHaveBeenCalledWith(
        '/v1/m/sessions/runs/run-1/resume',
        { continue_cut_approval: true },
        { tenant: 'tnt-demo' },
      )
      post.mockRestore()
    },
  )

  it('offers it to nobody who may not go on with the session', async () => {
    renderNarrative({
      runs: [cut()],
      grants: {
        liveRead: true,
        runRead: true,
        runWrite: false,
        runAdmin: false,
      },
    })
    expect(
      await screen.findByText(/A restart closed the approval request/),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Continue and ask again' }),
    ).toBeNull()
  })
})

describe('SessionNarrative — a session another one started', () => {
  it('says the way back to the session that asked for it, over its conversation', async () => {
    const asked = run({
      run_ref: 'run-asked',
      parent_run_ref: 'run-parent',
      provider_driver: 'codex',
    } as Partial<RunDTO>)
    renderNarrative({ runs: [asked] })
    const path = await screen.findByTestId('conversation-path')
    // The list does not hold the parent here, so the end of its reference names it.
    expect(within(path).getByRole('link', { name: /parent$/ })).toHaveAttribute(
      'href',
      '/sessions?session=run%3Arun-parent',
    )
    expect(path.querySelector('[aria-current="page"]')).toHaveTextContent(/\S/)
    expect(within(path).queryByTestId('agent-back')).toBeNull()
  })

  it('draws no path over a session a person started', async () => {
    renderNarrative()
    await screen.findByTestId('narrative-menu')
    expect(screen.queryByTestId('conversation-path')).toBeNull()
  })
})

describe('SessionNarrative — the menu path for the pin', () => {
  it('names the action before it happens, with the key that does the same thing', async () => {
    const user = userEvent.setup()
    const { onTogglePin } = renderNarrative()
    await user.click(await screen.findByTestId('narrative-menu'))
    const item = await screen.findByRole('menuitem', { name: /Pin/ })
    expect(item).toHaveTextContent(/Pin\s*P$/)
    await user.click(item)
    expect(onTogglePin).toHaveBeenCalledWith('live:lr-a')
  })

  it('offers no Pin when this principal has nowhere to store a preference', async () => {
    const user = userEvent.setup()
    renderNarrative({}, { onTogglePin: null })
    await user.click(await screen.findByTestId('narrative-menu'))
    await screen.findByRole('menuitem', { name: 'Session details' })
    expect(screen.queryByRole('menuitem', { name: /Pin/ })).toBeNull()
  })

  it('keeps the full controls one explicit click away, never on selection', async () => {
    const user = userEvent.setup()
    const { onOpenDetail } = renderNarrative()
    await user.click(await screen.findByTestId('narrative-menu'))
    await user.click(await screen.findByTestId('narrative-open-detail'))
    expect(onOpenDetail).toHaveBeenCalledTimes(1)
  })
})

describe('SessionEvidence — inside the narrative', () => {
  it('counts checks, turns and resources from ONE bounded read', async () => {
    api.timelineById.mockResolvedValue(
      page([
        { at: '2026-09-18T09:00:01Z', kind: 'finding', title: 'secret found' },
        {
          at: '2026-09-18T09:00:02Z',
          kind: 'tool',
          tool_ref: 'Read',
          resource_ref: 'repo/a',
        },
        {
          at: '2026-09-18T09:00:03Z',
          kind: 'mcp',
          tool_ref: 'gh/create',
          resource_ref: 'repo/a',
        },
      ]),
    )
    renderNarrative()
    const checks = await screen.findByTestId('evidence-toggle-checks')
    expect(checks).toHaveTextContent('1')
    expect(screen.getByTestId('evidence-toggle-activity')).toHaveTextContent(
      '2',
    )
    expect(screen.getByTestId('evidence-toggle-resources')).toHaveTextContent(
      '1',
    )
    expect(api.timelineById).toHaveBeenCalledTimes(1)
  })

  const FULL_PAGE = page([
    { at: '2026-09-18T09:00:01Z', kind: 'finding', title: 'one' },
    {
      at: '2026-09-18T09:00:02Z',
      kind: 'tool',
      tool_ref: 'Read',
      resource_ref: 'README.md',
    },
  ])

  it('names its blocks ONE level under the session name, so no heading level is skipped', async () => {
    // Blocks render only with content (Root, 09), so the fixture fills all three.
    api.timelineById.mockResolvedValue(FULL_PAGE)
    renderNarrative()
    await screen.findByTestId('evidence-toggle-checks')
    const levels = Array.from(
      screen
        .getByTestId('session-narrative')
        .querySelectorAll('h1,h2,h3,h4,h5,h6'),
    ).map((h) => Number(h.tagName.slice(1)))
    expect(levels.length).toBeGreaterThan(1)
    levels.forEach((level, i) => {
      if (i > 0) expect(level - levels[i - 1]).toBeLessThanOrEqual(1)
    })
  })

  it('tells a full page as a FLOOR, not as a total', async () => {
    api.timelineById.mockResolvedValue(
      page(
        [{ at: '2026-09-18T09:00:01Z', kind: 'finding', title: 'one' }],
        true,
      ),
    )
    renderNarrative()
    expect(
      await screen.findByTestId('evidence-toggle-checks'),
    ).toHaveTextContent(/at least 1/)
  })

  it('opens exactly the block the URL names, and the others stay closed', async () => {
    api.timelineById.mockResolvedValue(FULL_PAGE)
    renderNarrative({}, { evidence: 'activity' })
    const activity = await screen.findByTestId('evidence-toggle-activity')
    expect(activity).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByTestId('evidence-toggle-checks')).toHaveAttribute(
      'aria-expanded',
      'false',
    )
    // `aria-controls` must always name an element that IS in the document, open or not.
    for (const id of ['checks', 'activity', 'resources'])
      expect(document.getElementById(`evidence-${id}`)).not.toBeNull()
  })

  it('reports the expansion so the caller can put it in the URL', async () => {
    const user = userEvent.setup()
    api.timelineById.mockResolvedValue(FULL_PAGE)
    const { onExpandEvidence } = renderNarrative()
    await user.click(await screen.findByTestId('evidence-toggle-resources'))
    expect(onExpandEvidence).toHaveBeenCalledWith('resources')
  })

  it('a failed read is not an empty session', async () => {
    api.timelineById.mockRejectedValue(new Error('boom'))
    renderNarrative()
    expect(
      await screen.findByText(/timeline read did not answer/i),
    ).toBeInTheDocument()
  })

  it('a permission boundary over the evidence is calm, and asks for nothing else', async () => {
    auth.can = (p: string) => p !== 'sessions:live:read'
    renderNarrative()
    expect(
      await screen.findByText(/Evidence not authorized/i),
    ).toBeInTheDocument()
    expect(api.timelineById).not.toHaveBeenCalled()
  })
})

describe('SessionContextPane — the scope this session ran under', () => {
  it('puts names on the scope line and identifiers in the identifiers block', async () => {
    ops.getWorkspace.mockResolvedValue({
      workspace_ref: 'ws-main',
      name: 'main',
      root_path: '/work',
      mount_mode: 'ro',
      max_read_bytes: 0,
      dlp_mode: 'off',
      state: 'active',
    })
    ops.getProfile.mockResolvedValue({
      profile_ref: 'ppf_team',
      driver: 'claude',
      environment_ref: 'env-prod',
      display_name: 'Team Claude',
      state: 'active',
      local_environment: true,
      operable: true,
    })
    renderIntel(
      <SessionContextPane resolution={resolution({ runs: [run()] })} />,
    )
    const pane = await screen.findByTestId('session-context')
    const scope = within(pane).getByTestId('context-scope')
    const identifiers = within(pane).getByTestId('context-identifiers')

    await waitFor(() =>
      expect(within(scope).getByText('main')).toBeInTheDocument(),
    )
    expect(within(scope).getByText('tnt-demo')).toBeInTheDocument()
    expect(within(scope).getByText('This node')).toBeInTheDocument()
    expect(within(scope).queryByText('ws-main')).toBeNull()
    expect(within(scope).queryByText('env-prod')).toBeNull()
    expect(within(scope).queryByText('No workspace')).toBeNull()

    expect(within(identifiers).getByText('tnt-demo')).toBeInTheDocument()
    expect(within(identifiers).getByText('ws-main')).toBeInTheDocument()
    expect(within(identifiers).getByText('env-prod')).toBeInTheDocument()
    expect(within(identifiers).queryByText('main')).toBeNull()
    expect(within(identifiers).queryByText('This node')).toBeNull()

    await waitFor(() =>
      expect(within(scope).getByText('Team Claude')).toBeInTheDocument(),
    )
    expect(within(scope).queryByText('ppf_team')).toBeNull()
    // ⛔ THE BLOCK PAINTS THE DISTINGUISHING TAIL AND CARRIES THE WHOLE VALUE. These
    //    references are uuid v7 in a real estate, whose first group is the minting
    //    timestamp and therefore IDENTICAL on every row of one session's inspector —
    //    so the tail is what tells them apart. The whole value is on `title`, in the
    //    accessible name, and on the clipboard: the chip still copies it entire.
    expect(within(identifiers).getByText('team')).toBeInTheDocument()
    expect(
      within(identifiers).getByTitle('ppf_team').textContent,
    ).not.toContain('ppf_')
    // TWICE, and both are true: the driver the profile fixes, and the engine the
    // connector declared. They are different facts that happen to agree here, and the
    // pane prints each from its own field rather than one from the other.
    expect(within(pane).getAllByText('claude')).toHaveLength(2)
  })

  it('names a profile that is an account by its account name on the scope block', async () => {
    ops.getProfile.mockResolvedValue({
      profile_ref: 'ppf_team',
      driver: 'claude',
      environment_ref: 'env-prod',
      account_name: 'claude-b',
      state: 'active',
      local_environment: true,
      operable: true,
    })
    renderIntel(
      <SessionContextPane resolution={resolution({ runs: [run()] })} />,
    )
    const pane = await screen.findByTestId('session-context')
    const scope = within(pane).getByTestId('context-scope')
    await waitFor(() =>
      expect(within(scope).getByText('claude-b')).toBeInTheDocument(),
    )
  })

  // ⛔ NO `ppf_…` IN THE BLOCK WHOSE CAPTION SAYS THESE ARE NOT REFERENCES. The scope
  //    block answers "what did this session run under" in names; the identifiers block
  //    below it is the one meant for copying. The profile row was the last leaf still
  //    painting a raw reference in the first block, one row under the organization the
  //    same review had already named. The assertion is a SHAPE, not the fixture's own
  //    value: a row that started printing some other `ppf_…` would be caught too.
  it.each([
    ['the profile plane cannot be read at all', 'denied'],
    ['the read of the profile plane failed', 'failed'],
    ['the profile has no display name', 'unnamed'],
  ])(
    'shows no raw provider-profile id on the scope block when %s',
    async (_case, mode) => {
      if (mode === 'denied')
        auth.can = (p: string) => p !== 'sessions:profile:read'
      if (mode === 'failed') ops.getProfile.mockRejectedValue(new Error('boom'))
      if (mode === 'unnamed')
        ops.getProfile.mockResolvedValue({
          profile_ref: 'ppf_team',
          driver: 'claude',
          environment_ref: 'env-prod',
          display_name: '   ',
          state: 'active',
          local_environment: true,
          operable: true,
        })
      renderIntel(
        <SessionContextPane resolution={resolution({ runs: [run()] })} />,
      )
      const pane = await screen.findByTestId('session-context')
      const scope = within(pane).getByTestId('context-scope')
      const identifiers = within(pane).getByTestId('context-identifiers')
      await waitFor(() =>
        expect(within(scope).queryAllByText(/^ppf_/)).toHaveLength(0),
      )
      // And the reference is not LOST: it is where an operator copies one from, whole,
      // under its label and on the chip's own `title`.
      expect(within(identifiers).getByTitle('ppf_team')).toBeInTheDocument()
      expect(within(identifiers).getByText('team')).toBeInTheDocument()
    },
  )

  it('keeps an unresolved folder reference without claiming the session has no workspace', async () => {
    renderIntel(
      <SessionContextPane resolution={resolution({ runs: [run()] })} />,
    )
    const pane = await screen.findByTestId('session-context')
    const scope = within(pane).getByTestId('context-scope')
    const identifiers = within(pane).getByTestId('context-identifiers')
    expect(
      within(scope).getByText('Workspace').parentElement,
    ).toHaveTextContent('Not declared')
    expect(within(scope).getByText('Folder').parentElement).toHaveTextContent(
      'ws-main',
    )
    expect(within(scope).queryByText('No workspace')).toBeNull()
    expect(within(scope).getByText('This node')).toBeInTheDocument()
    expect(within(scope).getByTitle('ws-main')).toBeInTheDocument()
    expect(within(identifiers).getByText('ws-main')).toBeInTheDocument()
    expect(within(identifiers).getByText('env-prod')).toBeInTheDocument()
  })

  it('says NOT DECLARED and NONE rather than filling a gap from the topbar', async () => {
    // The pane must report what the session ran under, not what is selected now,
    // tucking undeclared rows inside collapsed opt-in disclosures so Details stays clean.
    renderIntel(
      <SessionContextPane
        resolution={resolution({
          live: live({
            provider: undefined,
            environment_ref: undefined,
            provider_profile_ref: undefined,
          }),
        })}
        inspected={{
          id: 'r1',
          kind: 'result',
          summary: 'Done',
          raw: ['{"type":"result","subtype":"success","duration_ms":1500}'],
        }}
      />,
    )
    const pane = await screen.findByTestId('session-context')
    expect(within(pane).getAllByText('Not declared').length).toBeGreaterThan(0)
    expect(within(pane).getAllByText('None').length).toBeGreaterThan(0)
    expect(within(pane).queryByText('ws-main')).toBeNull()
    const disclosures = within(pane).getAllByTestId('context-undeclared')
    expect(disclosures.length).toBeGreaterThan(0)
    for (const d of disclosures) expect(d).not.toHaveAttribute('open')
    // Selected wire JSON is pretty-printed across lines rather than dumped minified.
    const wire = within(pane).getByTestId('context-wire')
    expect(wire.textContent).toContain('\n  "type": "result"')
  })

  it('copies a whole reference, and never a truncated one', async () => {
    // ORDER MATTERS, and it cost a failing run to find: `userEvent.setup()` installs
    // its OWN `navigator.clipboard` stub, so a double defined before it is replaced
    // and the assertion then measures user-event's clipboard instead of the chip's.
    const user = userEvent.setup()
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })
    renderIntel(
      <SessionContextPane
        resolution={resolution({ runs: [run()] })}
        unknownFrames={['{"type":"a"}', '{"type":"b"}', '{"type":"c"}']}
      />,
    )
    // References and the frames the conversation does not read sit in one closed disclosure.
    const technical = screen.getByTestId('context-details')
    expect(technical).not.toHaveAttribute('open')
    await user.click(
      screen.getByText('Technical details', { selector: 'summary' }),
    )
    expect(
      within(technical).getByRole('heading', { name: 'Unknown frames: 3' }),
    ).toBeVisible()
    const identifiers = screen.getByTestId('context-identifiers')
    await user.click(
      within(identifiers).getByRole('button', { name: 'Copy ws-main' }),
    )
    expect(writeText).toHaveBeenCalledWith('ws-main')
  })

  it('reports what the plane recorded, and does not infer it', async () => {
    renderIntel(
      <SessionContextPane
        resolution={resolution({
          runs: [run({ pep_provisioned: false, record_io: false })],
        })}
      />,
    )
    const pane = await screen.findByTestId('session-context')
    expect(
      within(pane).getByText('Tool calls are not checked here.'),
    ).toBeInTheDocument()
    // The run's own fact, exactly: rows the run did not report also read "Not recorded".
    expect(
      within(pane).getByText('Input and output are not recorded.'),
    ).toBeInTheDocument()
  })

  it('says nothing is selected rather than rendering an empty scope', async () => {
    renderIntel(
      <SessionContextPane resolution={resolution({ target: null })} />,
    )
    expect(await screen.findByText('No session selected')).toBeInTheDocument()
  })

  // Another person's session URL answers 404: the details beside the thread say so too,
  // never the state of a session nobody may read («State Idle» beside «Session not found»).
  it('says the session was not found, and no state, when its read answered 404', async () => {
    renderIntel(
      <SessionContextPane
        resolution={resolution({
          target: { runRef: 'run-other-user' },
          session: {
            key: 'run:run-other-user',
            runs: [],
            provenance: 'discovered',
            control: 'observe',
            lastActivityMs: 0,
          },
          live: undefined,
          runs: [],
          notFound: true,
        })}
      />,
    )
    expect(await screen.findByText('Session not found')).toBeVisible()
    expect(screen.queryByText('Idle')).toBeNull()
    expect(screen.queryByText(/^State$/)).toBeNull()
  })
})

/**
 * NAMES, NEVER RAW IDENTIFIERS — the bar's line, walked over the rendered panes the
 * same way the browser instrument walks them: every LEAF element with a box, matched
 * against the id shapes (a uuid, a typed `ppf_`/`osn_`/`xenv_` reference, a `sess-`
 * reference). Measured on the seeded estate at 1440×900, the two session screens
 * painted FIFTEEN: six rail rows, the narrative's clause, and eight chips.
 */
const ID_SHAPE =
  /\b([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}|(ppf|osn|xenv|sess|run|wsp)_[0-9a-z]{6,}|sess-[a-z0-9-]{6,})/i

function paintedIds(root: HTMLElement): string[] {
  const out: string[] = []
  for (const el of root.querySelectorAll('*')) {
    if (el.children.length > 0) continue
    const text = (el.textContent ?? '').trim()
    if (ID_SHAPE.test(text)) out.push(text)
  }
  return out
}

// What the engine folded from a real Claude Code 2.1.316 session (claude -p, Haiku) that
// spawned two background subagents, ran a background shell command and wrote a file.
const realActivity: RunActivityDTO = {
  driver: 'claude',
  transcript: 'read',
  model: 'claude-haiku-5-5',
  context_tokens: 21_000,
  compactions: [],
  agents: [
    {
      tool_use_id: 'toolu_01RDg5E3vFjbDi6W1msyNogY',
      agent_id: 'a6fefde1a513064b5',
      type: 'general-purpose',
      description: 'Write alpha to a.txt',
      state: 'completed',
      background: true,
      started_at: '2026-11-01T15:01:04.323Z',
      ended_at: '2026-11-01T15:01:09.979Z',
      model: 'claude-haiku-5-5',
      summary: 'Agent "Write alpha to a.txt" finished',
    },
    {
      tool_use_id: 'toolu_01JZpXJf9zTAJfcn6KepRbGH',
      agent_id: 'adcb61667065d3496',
      type: 'general-purpose',
      description: 'Write beta to b.txt',
      state: 'running',
      background: true,
      started_at: '2026-11-01T15:01:04.939Z',
      model: 'claude-haiku-5-5',
    },
  ],
  tasks: [
    {
      tool_use_id: 'toolu_01D9AjyvC2zjPPMUXiCquZxP',
      task_id: 'bn0yia2lg',
      kind: 'shell',
      description: 'Run sleep 20 then echo done in background',
      command: 'sleep 20; echo done',
      state: 'running',
      started_at: '2026-11-01T15:01:09.686Z',
    },
  ],
  files: [
    {
      path: '/work/c.txt',
      added: 1,
      removed: 0,
      created: true,
      edits: 1,
      last_at: '2026-11-01T15:01:10.234Z',
    },
  ],
  todos: [],
  skills: [],
  mcp_servers: [],
}

describe('SessionContextPane — the session and its agents come first', () => {
  it('opens a Claude Code session on its lineage, with its background work one tab away', async () => {
    const user = userEvent.setup()
    ops.activity.mockResolvedValue(realActivity)
    renderIntel(
      <SessionContextPane
        resolution={resolution({ runs: [run({ provider_driver: 'claude' })] })}
      />,
    )
    // The Agents tab is on the strip, in front, with the session and its two agents
    // counted and a live mark while one of them works.
    const tab = await screen.findByRole('radio', {
      name: 'Agents 3, 1 working',
    })
    await waitFor(() => expect(tab).toBeChecked())
    expect(within(tab).getByTestId('agents-tab-badge')).toBeInTheDocument()
    const lineage = await screen.findByTestId('session-lineage')
    expect(
      await within(lineage).findByText('Write alpha to a.txt'),
    ).toBeInTheDocument()
    expect(within(lineage).getByText('Write beta to b.txt')).toBeInTheDocument()
    expect(ops.activity).toHaveBeenCalledWith('run-1', expect.anything())
    await user.click(screen.getByRole('radio', { name: 'Activity' }))
    expect(
      within(await screen.findByTestId('activity-tasks')).getByText(
        'Run sleep 20 then echo done in background',
      ),
    ).toBeInTheDocument()
  })

  it('opens on what the session changed, its tabs in the order a person reviews the work', async () => {
    const user = userEvent.setup()
    ops.activity.mockResolvedValue(realActivity)
    ops.changes.mockResolvedValue({
      folder: 'main',
      files: [
        { path: 'a.txt', size: 6, modified_at: '2026-11-01T15:01:09Z' },
        { path: 'b.txt', size: 5, modified_at: '2026-11-01T15:01:10Z' },
      ],
      truncated: false,
    })
    renderIntel(
      <SessionContextPane
        resolution={resolution({ runs: [run({ provider_driver: 'claude' })] })}
      />,
    )
    const changes = await screen.findByRole('radio', { name: 'Changes 2' })
    const agents = await screen.findByRole('radio', {
      name: 'Agents 3, 1 working',
    })
    await waitFor(() => expect(changes).toBeChecked())
    expect(
      within(screen.getByRole('radiogroup', { name: 'Panels' }))
        .getAllByRole('radio')
        .map((r) => r.textContent),
    ).toEqual([
      'Agents 3, 1 working',
      'Changes 2',
      'Files',
      'Preview',
      'Activity',
      'Details',
    ])
    // And the arrow keys follow that order.
    changes.focus()
    await user.keyboard('{ArrowLeft}')
    expect(agents).toBeChecked()
    await user.keyboard('{ArrowRight}')
    expect(changes).toBeChecked()
    expect(await screen.findByText('a.txt')).toBeInTheDocument()
    expect(screen.getByText('b.txt')).toBeInTheDocument()
  })

  // An agent a person opens is chosen in the Agents tab: its card opens under the
  // lineage, and no tab of its own crowds the strip.
  it('chooses an agent in the lineage and shows its card, and Back to the session closes it', async () => {
    const user = userEvent.setup()
    ops.activity.mockResolvedValue(realActivity)
    ops.activityAgent.mockResolvedValue({
      agent_id: 'adcb61667065d3496',
      turns: [{ role: 'user', text: 'Write beta to b.txt, then stop.' }],
    })
    renderIntel(
      <SessionContextPane
        resolution={resolution({ runs: [run({ provider_driver: 'claude' })] })}
      />,
    )
    const lineage = await screen.findByTestId('session-lineage')
    expect(await screen.findByTestId('lineage-summary')).toHaveTextContent(
      '3 agents · 1 working',
    )
    await user.click(
      await within(lineage).findByRole('treeitem', {
        name: /^Write beta to b\.txt(?: |$)/,
      }),
    )
    const card = await screen.findByTestId('lineage-card')
    expect(
      within(card).getByRole('heading', { name: 'Write beta to b.txt' }),
    ).toBeInTheDocument()
    expect(
      await within(within(card).getByTestId('lineage-task')).findByText(
        'Write beta to b.txt, then stop.',
      ),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('radio', { name: 'Agents 3, 1 working' }),
    ).toBeChecked()
    expect(
      screen.queryByRole('radio', { name: 'Write beta to b.txt' }),
    ).toBeNull()
    await user.click(
      within(card).getByRole('button', { name: 'Back to the session' }),
    )
    expect(screen.queryByTestId('lineage-card')).toBeNull()
    expect(screen.getByTestId('lineage-root')).toHaveAttribute(
      'aria-selected',
      'true',
    )
  })

  // On the Sessions page the tab is the address's (`?panel=`): the pane asks for it with
  // onPanel and reads it back through the address decoder, as a reload or a link does.
  it('keeps the agent chosen in the address, and a link to it opens it chosen', async () => {
    const user = userEvent.setup()
    ops.activity.mockResolvedValue(realActivity)
    ops.activityAgent.mockResolvedValue({
      agent_id: 'adcb61667065d3496',
      turns: [],
    })
    const asked: string[] = []
    function OnTheAddress({ initial }: { initial?: string }) {
      const [panel, setPanel] = useState(
        decodeSessionAddress({ session: 'run:run-1', panel: initial }).value
          .panel,
      )
      return (
        <SessionContextPane
          resolution={resolution({
            runs: [run({ provider_driver: 'claude' })],
          })}
          panel={panel}
          onPanel={(next) => {
            asked.push(next)
            const { value, issues } = decodeSessionAddress({
              session: 'run:run-1',
              panel: next,
            })
            expect(issues).toEqual([])
            setPanel(value.panel)
          }}
        />
      )
    }
    const first = renderIntel(<OnTheAddress initial="agents" />)
    const lineage = await screen.findByTestId('session-lineage')
    await user.click(
      await within(lineage).findByRole('treeitem', {
        name: /^Write beta to b\.txt/,
      }),
    )
    expect(
      within(await screen.findByTestId('lineage-card')).getByRole('heading', {
        name: 'Write beta to b.txt',
      }),
    ).toBeInTheDocument()
    expect(asked).toEqual([agentPanel('toolu_01JZpXJf9zTAJfcn6KepRbGH')])
    first.unmount()

    // The same address, opened cold (a reload, a shared link, the cockpit).
    renderIntel(<OnTheAddress initial={asked[0]} />)
    expect(
      await screen.findByRole('radio', { name: 'Agents 3, 1 working' }),
    ).toBeChecked()
    expect(
      within(await screen.findByTestId('lineage-card')).getByRole('heading', {
        name: 'Write beta to b.txt',
      }),
    ).toBeInTheDocument()
    expect(
      await screen.findByRole('treeitem', { name: /^Write beta to b\.txt/ }),
    ).toHaveAttribute('aria-selected', 'true')
  })

  // The thread shows an agent's page while the pane shows another tab: the Agents tab comes
  // back to that agent, and Back to the session leaves its page.
  it('comes back to the agent whose page is open from another tab', async () => {
    const user = userEvent.setup()
    ops.activity.mockResolvedValue(realActivity)
    ops.activityAgent.mockResolvedValue({
      agent_id: 'adcb61667065d3496',
      turns: [],
    })
    const beta = 'toolu_01JZpXJf9zTAJfcn6KepRbGH'
    const onPanel = vi.fn()
    const onAgent = vi.fn()
    const pane = (panel: string) => (
      <SessionContextPane
        resolution={resolution({ runs: [run({ provider_driver: 'claude' })] })}
        panel={panel}
        onPanel={onPanel}
        agent={beta}
        onAgent={onAgent}
      />
    )
    const view = renderIntel(pane('activity'))
    await user.click(
      await screen.findByRole('radio', { name: 'Agents 3, 1 working' }),
    )
    expect(onPanel).toHaveBeenLastCalledWith(agentPanel(beta))
    view.rerender(pane(agentPanel(beta)))
    await user.click(
      within(await screen.findByTestId('lineage-card')).getByRole('button', {
        name: 'Back to the session',
      }),
    )
    expect(onAgent).toHaveBeenLastCalledWith(undefined)
    expect(onPanel).toHaveBeenCalledTimes(1)
  })

  it('keeps the tab a person chose, Context included', async () => {
    ops.activity.mockResolvedValue(realActivity)
    renderIntel(
      <SessionContextPane
        resolution={resolution({ runs: [run({ provider_driver: 'claude' })] })}
        panel="context"
        onPanel={vi.fn()}
      />,
    )
    expect(await screen.findByTestId('context-scope')).toBeInTheDocument()
    expect(screen.queryByTestId('session-lineage')).toBeNull()
  })

  it('opens on Context when the tool keeps no record the engine reads, its Agents one click away', async () => {
    renderIntel(
      <SessionContextPane
        resolution={resolution({
          runs: [run({ provider_driver: 'opencode' })],
        })}
      />,
    )
    expect(await screen.findByTestId('context-scope')).toBeInTheDocument()
    expect(screen.getByRole('radio', { name: 'Agents' })).not.toBeChecked()
    expect(ops.activity).not.toHaveBeenCalled()
  })
})

describe('the session panes paint names, never raw identifiers', () => {
  it('heads the narrative with the tail of the reference, not the reference', async () => {
    renderIntel(
      <SessionNarrative
        resolution={resolution({
          live: live({ session_ref: 'sess-coder-7a3f', summary: undefined }),
          runs: [],
        })}
        pinned={false}
        onTogglePin={vi.fn()}
        onOpenDetail={vi.fn()}
        evidence="checks"
        onExpandEvidence={vi.fn()}
      />,
    )
    const pane = await screen.findByTestId('session-narrative')
    expect(paintedIds(pane)).toEqual([])
    const heading = within(pane).getByRole('heading', { level: 2 })
    expect(heading).toHaveTextContent('coder-7a3f')
    expect(heading.getAttribute('title')).toContain('sess-coder-7a3f')
  })

  it('offers to publish the session’s commit when its workspace has a target', async () => {
    vi.spyOn(gitpublishApi, 'targets').mockResolvedValue({
      items: [
        {
          id: 'tg-1',
          workspace_id: 'ws-authz',
          push_prefix: 'olivares/',
          merge_bases: ['main'],
          version: 1,
        },
      ],
    })
    renderIntel(
      <SessionContextPane
        panel="changes"
        resolution={resolution({
          runs: [run({ authz_workspace_id: 'ws-authz' })],
        })}
      />,
    )
    const publish = await screen.findByTestId('session-publish')
    expect(
      within(publish).getByRole('button', { name: 'Publish' }),
    ).toBeInTheDocument()
  })

  it('keeps only Ship below the diff once the Git panel pushes the folder’s HEAD', async () => {
    vi.spyOn(gitpublishApi, 'targets').mockResolvedValue({
      items: [
        {
          id: 'tg-1',
          workspace_id: 'ws-authz',
          push_prefix: 'olivares/',
          merge_bases: ['main'],
          version: 1,
        },
      ],
    })
    vi.spyOn(gitpublishApi, 'intents').mockResolvedValue({ items: [] })
    ops.gitStatus.mockResolvedValue({
      branch: 'main',
      branches: ['main'],
      files: [],
      truncated: false,
      writable: true,
      head: { commit: 'a'.repeat(40), tree: 'b'.repeat(40) },
    })
    renderIntel(
      <SessionContextPane
        panel="changes"
        resolution={resolution({
          runs: [
            run({
              authz_workspace_id: 'ws-authz',
              workspace_path: '/repo',
              state: 'stopped',
            }),
          ],
        })}
      />,
    )
    // The Git panel pushes beside Commit; the block under the diff keeps the one-act Ship.
    expect(
      await screen.findByRole('button', { name: 'Push' }),
    ).toBeInTheDocument()
    const publish = await screen.findByTestId('session-publish')
    expect(
      within(publish).getByRole('button', { name: 'Ship' }),
    ).toBeInTheDocument()
    expect(
      within(publish).queryByRole('button', { name: 'Publish' }),
    ).not.toBeInTheDocument()
  })

  it('keeps Publish below the diff while the folder’s HEAD has another shape', async () => {
    vi.spyOn(gitpublishApi, 'targets').mockResolvedValue({
      items: [
        {
          id: 'tg-1',
          workspace_id: 'ws-authz',
          push_prefix: 'olivares/',
          merge_bases: ['main'],
          version: 1,
        },
      ],
    })
    ops.gitStatus.mockResolvedValue({
      branch: 'main',
      branches: ['main'],
      files: [],
      truncated: false,
      writable: true,
      head: { commit: 'HEAD', tree: 'b'.repeat(40) },
    })
    renderIntel(
      <SessionContextPane
        panel="changes"
        resolution={resolution({
          runs: [
            run({
              authz_workspace_id: 'ws-authz',
              workspace_path: '/repo',
              state: 'stopped',
            }),
          ],
        })}
      />,
    )
    expect(
      await screen.findByRole('combobox', { name: 'Branch' }),
    ).toHaveTextContent('main')
    const publish = await screen.findByTestId('session-publish')
    expect(
      within(publish).getByRole('button', { name: 'Publish' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Push' })).toBeNull()
  })

  it('leaves no full reference painted in the identifiers block', async () => {
    renderIntel(
      <SessionContextPane resolution={resolution({ runs: [run()] })} />,
    )
    const pane = await screen.findByTestId('session-context')
    await waitFor(() =>
      expect(
        within(pane).getByTestId('context-identifiers'),
      ).toBeInTheDocument(),
    )
    expect(paintedIds(pane)).toEqual([])
    // And every one of them is still reachable, whole, from the chip that copies it.
    for (const reference of ['ppf_team', 'ws-main', 'env-prod', 'tnt-demo']) {
      expect(
        within(pane).getAllByTitle(reference).length,
        reference,
      ).toBeGreaterThan(0)
    }
  })
})

describe('phone recovery before a narrative is ready', () => {
  it.each(['loading', 'absent', 'denied'] as const)(
    'keeps Back in the %s state',
    async (state) => {
      const r = resolution({ runs: [] })
      if (state === 'loading') r.loading = true
      if (state === 'absent') r.target = null
      if (state === 'denied')
        r.grants = {
          liveRead: false,
          runRead: false,
          runWrite: false,
          runAdmin: false,
        }
      const back = vi.fn()
      renderIntel(
        <SessionNarrative
          resolution={r}
          pinned={false}
          onTogglePin={null}
          onOpenDetail={() => {}}
          evidence="checks"
          onExpandEvidence={() => {}}
          back={<button onClick={back}>Back to sessions</button>}
        />,
      )
      await userEvent
        .setup()
        .click(screen.getByRole('button', { name: 'Back to sessions' }))
      expect(back).toHaveBeenCalledOnce()
    },
  )

  it('renders a Not Found state instead of an empty Idle shell when resolution.notFound is true', () => {
    const r = resolution({
      target: { runRef: 'run-other-user' },
      session: {
        key: 'run:run-other-user',
        runs: [],
        provenance: 'discovered',
        control: 'observe',
        lastActivityMs: 0,
      },
      live: undefined,
      runs: [],
      notFound: true,
    })
    renderIntel(
      <SessionNarrative
        resolution={r}
        pinned={false}
        onTogglePin={null}
        onOpenDetail={() => {}}
        evidence="checks"
        onExpandEvidence={() => {}}
      />,
    )
    expect(screen.getByText('Session not found')).toBeVisible()
    expect(
      screen.getByText(
        'This session does not exist or you do not have access to it.',
      ),
    ).toBeVisible()
    expect(screen.queryByTestId('session-narrative')).toBeNull()
    expect(screen.queryByText(/No session activity yet/i)).toBeNull()
  })
})
