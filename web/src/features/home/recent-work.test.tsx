// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE FRONT DOOR tells what happened, and never more than it was told.
import type { ReactNode } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { DEFAULT_AUTH, fireEvent, renderIntel, screen } from '@/test/intel'
import { expectNoRawI18nKeys } from '@/test/i18n-keys'
import { AccountMarksContext } from '@/features/agent-tools/account-marks'
import type { RunDTO } from '@/lib/api/sessions/types'
import type { LiveDTO } from '@/features/sessions/types'
import { RecentWork } from './recent-work'
import { RECENT_WORK_ROWS, sessionNameLadder, workLine } from './work-line'
import { mergeSessions } from '@/features/sessions/provenance'

import './i18n'
import '@/features/sessions/i18n'
import '@/features/agentops/i18n'

/** RecentWork takes the merged sessions (runs and live rows); these fixtures are live rows only. */
const asSessions = (rows: Parameters<typeof mergeSessions>[0]) =>
  mergeSessions(rows, [])

// The anchor mock FORWARDS every prop, unlike the older copies of it in this
// directory. Those drop `data-testid`, so a test that asks for a link by test id
// finds nothing and the failure looks like a missing element rather than a missing
// mock — measured here, twice, before this comment existed.
vi.mock('@/lib/auth/context', () => ({ useAuth: () => DEFAULT_AUTH }))
vi.mock('@tanstack/react-router', () => ({
  useRouterState: () => '',
  // The row links carry a SEARCH param, so the double has to build the same href
  // the router would. Rendering `to` alone would have made every row look like a link
  // to the room, which is exactly the state this file exists to keep out — the
  // assertion would have passed on the defect.
  Link: ({
    children,
    to,
    search,
    ...rest
  }: {
    children: ReactNode
    to: string
    search?: Record<string, string>
  } & Record<string, unknown>) => {
    const query = new URLSearchParams(search ?? {}).toString()
    return (
      <a href={query ? `${to}?${query}` : to} {...rest}>
        {children}
      </a>
    )
  },
}))

/** A row shaped like the ones `serve --seed-demo` actually returns (measured). */
function row(over: Partial<LiveDTO> = {}): LiveDTO {
  return {
    session_ref: 'sess-coder-7a3f',
    live_ref: '01a0b0b2-e581-71b8-a163-5f73c7ed6aaa',
    attribution: 'legacy',
    cc_state: 'idle',
    input_tokens: 1200,
    output_tokens: 800,
    cost_micro_usd: 42_000,
    event_count: 3,
    tool_call_count: 2,
    first_event_at: '2026-09-17T18:47:59Z',
    last_event_at: '2026-09-17T18:48:14Z',
    duration_seconds: 15,
    ...over,
  }
}

describe('workLine — the sentence degrades, it never invents', () => {
  it('prefers the summary', () => {
    expect(
      workLine(row({ summary: 'Filed PR #7723', goal: 'ship it' })),
    ).toEqual({ text: 'Filed PR #7723', from: 'summary' })
  })

  it('falls back to the goal', () => {
    expect(workLine(row({ goal: 'ship the release' })).from).toBe('goal')
  })

  it('then to the action and the resource the connector reported', () => {
    expect(
      workLine(
        row({
          current_action: 'create_issue',
          current_resource: 'github/create_issue',
        }),
      ),
    ).toEqual({ text: 'create_issue · github/create_issue', from: 'action' })
  })

  it('falls back to untitled rather than painting the session id as the name', () => {
    // This is the case the DEMO ESTATE produces: measured 2026-09-17 against
    // `serve --seed-demo`, not one seeded row carries a summary or a goal.
    expect(workLine(row())).toEqual({
      text: '',
      from: 'untitled',
      id: 'sess-coder-7a3f',
    })
  })

  it('treats whitespace as absent', () => {
    expect(workLine(row({ summary: '   ', goal: '  ' })).from).toBe('untitled')
  })
})

/**
 * THE ONE LADDER, RUNG BY RUNG. It is measured here, beside `workLine`, because it is
 * `workLine` plus one rung — the name the operator typed — and the whole reason it
 * exists is that four surfaces used to answer "what is this session called" with four
 * different walks of it.
 */
describe('sessionNameLadder — one ladder for every surface', () => {
  it('the operator\u2019s own name outranks every fact the engine sent', () => {
    expect(
      sessionNameLadder('deploy-api', row({ summary: 'Filed PR #7723' }), 'U'),
    ).toEqual({ text: 'deploy-api', from: 'run' })
  })

  it('the title the engine cut sits under the name and over the live sentence', () => {
    expect(
      sessionNameLadder(null, row({ summary: 'S' }), 'U', 'Fix the login bug'),
    ).toEqual({ text: 'Fix the login bug', from: 'title' })
    expect(
      sessionNameLadder('deploy-api', null, 'U', 'Fix the login bug'),
    ).toEqual({ text: 'deploy-api', from: 'run' })
    // A blank title is no title.
    expect(sessionNameLadder(null, row({ goal: 'G' }), 'U', '  ').from).toBe(
      'goal',
    )
  })

  it('then the front door\u2019s own rungs, in its own order', () => {
    expect(
      sessionNameLadder(null, row({ summary: 'S', goal: 'G' }), 'U'),
    ).toEqual({
      text: 'S',
      from: 'summary',
    })
    expect(sessionNameLadder(null, row({ goal: 'G' }), 'U')).toEqual({
      text: 'G',
      from: 'goal',
    })
    expect(
      sessionNameLadder(null, row({ current_action: 'create_issue' }), 'U'),
    ).toEqual({ text: 'create_issue', from: 'action' })
  })

  it('then the caller\u2019s word — and never the reference', () => {
    const answer = sessionNameLadder(null, row(), 'Untitled session')
    expect(answer).toEqual({ text: 'Untitled session', from: 'untitled' })
    // The rule this whole ladder exists to keep: the id is not the row name.
    expect(answer.text).not.toContain('sess-')
  })

  it('with no live half at all there is nothing to say, and it says so', () => {
    // A launched run whose telemetry has not arrived is a real state.
    expect(sessionNameLadder(null, null, 'U')).toEqual({
      text: 'U',
      from: 'untitled',
    })
    expect(sessionNameLadder('  ', row({ goal: 'G' }), 'U').from).toBe('goal')
  })
})

describe('RecentWork — the state a row says', () => {
  const run = (over: Partial<RunDTO>): RunDTO => ({
    process_state: 'idle',
    peers: [],
    reads_conversation: false,
    reads_agent_transcripts: false,
    run_ref: 'r-idle',
    transport: 'stream-json',
    permission_mode: 'default',
    isolation: 'native',
    state: 'idle',
    last_event_seq: 0,
    pep_provisioned: true,
    record_io: false,
    critical: false,
    ...over,
  })

  it('says the working run of a session that holds an idle one too', () => {
    const [session] = mergeSessions([], [run({})])
    const both = {
      ...session,
      runs: [run({}), run({ run_ref: 'r-working', state: 'running' })],
    }
    renderIntel(<RecentWork sessions={[both]} state="ready" />)
    const row = screen.getByTestId('home-recent-row')
    expect(row).toHaveTextContent('Working')
    expect(row).not.toHaveTextContent('Idle')
  })

  // One run for the whole row: its folder is the folder of the run its state says.
  it('tells the folder of the run its state says, not the primary one', () => {
    const idle = run({ name: 'nightly', workspace_path: '/home/ada/old-docs' })
    const [session] = mergeSessions([], [idle])
    const working = run({
      run_ref: 'r-working',
      state: 'running',
      workspace_path: '/home/ada/shop',
    })
    renderIntel(
      <RecentWork
        sessions={[{ ...session, runs: [idle, working] }]}
        state="ready"
      />,
    )
    const row = screen.getByTestId('home-recent-row')
    expect(row).toHaveTextContent('Working')
    expect(row).toHaveTextContent('shop')
    expect(row).not.toHaveTextContent('old-docs')
  })

  // A limit holds a run at rest only until the reset it names: here an hour ahead.
  it('says Paused, not Failed, for a run a provider limit holds until its reset', () => {
    const limit = {
      kind: 'usage',
      resets_at: new Date(Date.now() + 60 * 60_000).toISOString(),
    } as const
    const sessions = mergeSessions([], [run({ limit })])
    renderIntel(<RecentWork sessions={sessions} state="ready" />)
    const row = screen.getByTestId('home-recent-row')
    expect(row).toHaveTextContent('Paused')
    expect(row).not.toHaveTextContent('Failed')
  })
})

describe('RecentWork', () => {
  it('tells duration, tool calls, events and cost from the fields the engine sent', () => {
    const { container } = renderIntel(
      <RecentWork sessions={asSessions([row()])} state="ready" />,
    )
    expect(screen.getByText(/worked for 15s/)).toBeInTheDocument()
    expect(screen.getByText(/2 tool calls/)).toBeInTheDocument()
    expect(screen.getByText(/3 events/)).toBeInTheDocument()
    // The session's own cost is on its row in every edition (U1), with no Usage page.
    expect(screen.getByText(/\$0\.042/)).toBeInTheDocument()
    expectNoRawI18nKeys(container)
  })

  it('wears the account the work ran under, as a dot and a short label', () => {
    renderIntel(
      <AccountMarksContext.Provider
        value={
          new Map([['ppf_research', { label: 'Research', accent: 'pink' }]])
        }
      >
        <RecentWork
          sessions={asSessions([row({ provider_profile_ref: 'ppf_research' })])}
          state="ready"
        />
      </AccountMarksContext.Provider>,
    )
    const badge = screen.getByTestId('account-badge')
    expect(badge).toHaveTextContent('Research')
    expect(badge.querySelector('[data-provider-accent="pink"]')).not.toBeNull()
  })

  it('leaves a figure out rather than printing a zero', () => {
    renderIntel(
      <RecentWork
        sessions={asSessions([
          row({ tool_call_count: 0, event_count: 0, cost_micro_usd: 0 }),
        ])}
        state="ready"
      />,
    )
    expect(screen.queryByText(/0 tool calls/)).toBeNull()
    expect(screen.queryByText(/0 events/)).toBeNull()
  })

  it('uses the singular form for one tool call', () => {
    // i18next falls back to `_other` when the category is missing, which is how
    // "1 open incidents" shipped once already (features/shared/i18n-plurals.test.ts).
    // Equal counts say the tool calls only, so each singular has its own row.
    const calls = renderIntel(
      <RecentWork
        sessions={asSessions([row({ tool_call_count: 1, event_count: 2 })])}
        state="ready"
      />,
    )
    expect(screen.getByText(/1 tool call\b/)).toBeInTheDocument()
    calls.unmount()
    renderIntel(
      <RecentWork
        sessions={asSessions([row({ tool_call_count: 0, event_count: 1 })])}
        state="ready"
      />,
    )
    expect(screen.getByText(/1 event\b/)).toBeInTheDocument()
  })

  it('shows at most the five most recent, and links to the room with the rest', () => {
    const many = Array.from({ length: 9 }, (_, i) =>
      row({ session_ref: `s-${i}`, live_ref: `ref-${i}` }),
    )
    renderIntel(<RecentWork sessions={asSessions(many)} state="ready" />)
    expect(
      screen.getByTestId('home-recent-rows').querySelectorAll('li'),
    ).toHaveLength(RECENT_WORK_ROWS)
    expect(screen.getByTestId('home-recent-all')).toHaveAttribute(
      'href',
      '/sessions',
    )
  })

  it('an empty list says what will appear and offers its one action: start a session', () => {
    renderIntel(<RecentWork sessions={asSessions([])} state="ready" />)
    expect(screen.getByText('No sessions yet')).toBeInTheDocument()
    // Overview has no start line of its own: the empty list carries the way to Sessions.
    expect(
      screen.getByRole('link', { name: 'Start a session' }),
    ).toHaveAttribute('href', '/sessions')
    expect(screen.queryByText(/connected engine/)).toBeNull()
    expectNoRawI18nKeys(document.body)
  })

  it('a failed read is an alert, not an empty estate', () => {
    // The distinction this asserts is the product's own rule: a source
    // that errored must never render as "there is nothing".
    renderIntel(<RecentWork sessions={undefined} state="unavailable" />)
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Couldn’t load recent work',
    )
    expect(screen.queryByText('No sessions yet')).toBeNull()
  })

  it('loading shows skeletons, not an empty estate', () => {
    renderIntel(<RecentWork sessions={undefined} state="loading" />)
    expect(screen.getByTestId('home-recent-loading')).toBeInTheDocument()
    expect(screen.queryByText('No sessions yet')).toBeNull()
  })
})

describe('the row opens the SESSION, not the room', () => {
  it('addresses each row by the key the join gives it', () => {
    // The front door first shipped rows that could only open `/sessions`, which a review
    // named "the single largest remaining gap". The address is not composed here: it is
    // `liveRowKey`, the same function that keys the row inside the surface.
    renderIntel(
      <RecentWork
        sessions={asSessions([
          row({ attribution: 'observed', live_ref: 'lr-9' }),
          row({ session_ref: 'sess-legacy', attribution: 'legacy' }),
        ])}
        state="ready"
      />,
    )
    const links = screen.getAllByTestId('home-recent-row')
    expect(links[0]).toHaveAttribute('href', '/sessions?session=live%3Alr-9')
    expect(links[1]).toHaveAttribute(
      'href',
      '/sessions?session=sess%3Asess-legacy',
    )
  })

  it('gives the row ONE accessible name, and it is the sentence', () => {
    renderIntel(
      <RecentWork
        sessions={asSessions([row({ summary: 'Filed PR #7723' })])}
        state="ready"
      />,
    )
    expect(
      screen.getByRole('link', { name: /Filed PR #7723/ }),
    ).toHaveAttribute('data-testid', 'home-recent-row')
    // One link per row: a badge link plus a text link plus a time link would be three
    // tab stops that all go to the same place.
    expect(screen.getAllByRole('link')).toHaveLength(2) // the row + "open all"
  })
})

describe('RecentWork — names, not ids', () => {
  it('the sentence is painted whole, and the row carries it on title= too', () => {
    // The sentence wraps now (recent-work.wrap.test.tsx): nothing is cut, and the row
    // keeps the whole sentence, reference and facts on its own title.
    renderIntel(
      <RecentWork
        sessions={asSessions([row({ summary: 'Filed PR #7723' })])}
        state="ready"
      />,
    )
    const rowEl = screen.getByTestId('home-recent-row')
    expect(rowEl.querySelector('.truncate')).toBeNull()
    expect(rowEl).toHaveTextContent(/Filed PR #7723/)
    expect(rowEl.getAttribute('title')).toMatch(/Filed PR #7723/)
  })

  it('paints Untitled session, never sess-* as the row name', () => {
    renderIntel(<RecentWork sessions={asSessions([row()])} state="ready" />)
    const rowEl = screen.getByTestId('home-recent-row')
    expect(rowEl).toHaveTextContent('Untitled session')
    expect(rowEl.textContent ?? '').not.toMatch(/\bsess-/)
    expect(rowEl.getAttribute('title') ?? '').toMatch(/sess-coder-7a3f/)
  })
})

describe('RecentWork — the list starts the work', () => {
  it('on Now, where it follows "Needs you", it shows its title', () => {
    renderIntel(
      <RecentWork titled sessions={asSessions([row()])} state="ready" />,
    )
    const heading = screen.getByRole('heading', { name: 'Recent work' })
    expect(heading).not.toHaveClass('sr-only')
    // Still a section title, not a card: the first row stays the list's first child.
    const list = screen.getByTestId('home-recent-rows')
    expect(list.firstElementChild).toBe(
      screen.getByTestId('home-recent-row').closest('li'),
    )
  })

  it('does not put a Recent work card above the first row', () => {
    // Header 48 + title 24 + composer 64 = 136. A titled card (title, description,
    // "All sessions") above the first row was the rest of the 268 px measured there.
    // What this guarantees is the DOM under that measurement: the first row is the
    // list's first child, with no card heading between them.
    renderIntel(
      <RecentWork
        sessions={asSessions([row({ summary: 'Filed PR #7723' })])}
        state="ready"
      />,
    )
    const list = screen.getByTestId('home-recent-rows')
    const firstRow = screen.getByTestId('home-recent-row')
    expect(list.firstElementChild).toBe(firstRow.closest('li'))
    const heading = screen.getByRole('heading', { name: 'Recent work' })
    expect(heading).toHaveClass('sr-only')
    expect(screen.queryByText(/five most recent sessions/i)).toBeNull()
    expect(screen.getByTestId('home-recent-all')).toHaveAttribute(
      'href',
      '/sessions',
    )
  })
})

describe('a row named by its tool and folder says the folder once', () => {
  it('does not append the folder the name already carries', () => {
    const session = mergeSessions(
      [],
      [
        {
          process_state: 'running',
          peers: [],
          reads_conversation: true,
          reads_agent_transcripts: true,
          run_ref: 'run-1',
          transport: 'stream-json',
          permission_mode: 'default',
          isolation: 'native',
          state: 'running',
          last_event_seq: 0,
          pep_provisioned: true,
          record_io: false,
          critical: false,
          provider_driver: 'claude',
          workspace_path: '/srv/work/billing-api',
        },
      ],
    )
    renderIntel(<RecentWork sessions={session} state="ready" />)
    const rowEl = screen.getByTestId('home-recent-row')
    const text = rowEl.textContent ?? ''
    expect(text).toContain('Claude Code \u00b7 billing-api')
    expect(text.split('billing-api')).toHaveLength(2)
  })
})

//: on Estate a row opens its session in the sheet over the page; a click that
// asks for a new tab or window keeps the link's own way to the full page.
describe('RecentWork — opening a session in place', () => {
  it('opens the row’s session on a plain click, and leaves a modified one to the link', () => {
    const sessions = asSessions([row()])
    const onOpen = vi.fn()
    renderIntel(
      <RecentWork sessions={sessions} state="ready" onOpen={onOpen} />,
    )
    const link = screen.getByTestId('home-recent-row')
    expect(fireEvent.click(link, { shiftKey: true })).toBe(true)
    expect(onOpen).not.toHaveBeenCalled()
    expect(fireEvent.click(link)).toBe(false)
    expect(onOpen).toHaveBeenCalledWith(sessions[0]!.key)
  })
})
