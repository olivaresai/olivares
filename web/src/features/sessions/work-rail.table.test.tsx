// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useEffect } from 'react'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import axe from 'axe-core'
import { beforeEach, describe, expect, it } from 'vitest'
import { usePreferencesStore } from '@/stores/preferences'
import type { RunDTO } from '@/lib/api/sessions/types'
import { mergeSessions, type UnifiedSession } from './provenance'
import type { LiveDTO } from './types'
import { WorkRail } from './work-rail'
import './i18n'
import '@/features/agentops/i18n'

// The Sessions page on a wide screen has the Cockpit's row under one header: the tool's mark
// with the name, and under it the tool and model; what the session is doing now; its folder;
// what it cost; the state word; and when it last did something with how long it ran.
// Beside a thread, or on a narrow screen, the list keeps its two-line rows.

const MINUTE = 60_000

function live(over: Partial<LiveDTO>): LiveDTO {
  return {
    session_ref: 'sess-1',
    live_ref: 'lr-1',
    attribution: 'observed',
    cc_state: 'idle',
    input_tokens: 0,
    output_tokens: 0,
    cost_micro_usd: 0,
    event_count: 0,
    tool_call_count: 0,
    first_event_at: new Date(Date.now() - 30 * MINUTE).toISOString(),
    last_event_at: new Date(Date.now() - 2 * MINUTE).toISOString(),
    duration_seconds: 42,
    ...over,
  }
}

function row(over: Partial<LiveDTO>, runs: RunDTO[] = []): UnifiedSession {
  return mergeSessions([live(over)], runs)[0]
}

const working = row({
  session_ref: 'sess-a',
  live_ref: 'lr-a',
  cc_state: 'active',
  provider: 'claude',
  model_ref: 'claude-sonnet-5-5',
  goal: 'Refactor cart totals in checkout',
  current_action: 'Edit',
  current_resource: 'src/cart/totals.ts',
  project: 'platform-api',
  cost_micro_usd: 1_420_000,
  duration_seconds: 160,
  last_event_at: new Date().toISOString(),
})
const paused = row({
  session_ref: 'sess-b',
  live_ref: 'lr-b',
  cc_state: 'idle',
  provider: 'codex',
  goal: 'Nightly dependency audit',
  project: 'operations-runbooks',
  duration_seconds: 1_320,
  last_event_at: new Date(Date.now() - 5 * MINUTE).toISOString(),
})

function renderTable(sessions: UnifiedSession[] = [working, paused]) {
  return render(
    <WorkRail
      layout="table"
      sessions={sessions}
      selected={null}
      onOpen={() => {}}
      pinned={new Set()}
      onTogglePin={null}
    />,
  )
}

function rowOf(name: RegExp) {
  return screen
    .getAllByRole('option')
    .find((o) => name.test(o.textContent ?? ''))!
}

beforeEach(() =>
  usePreferencesStore.setState({ finishedShown: true, workingFolded: false }),
)

describe('WorkRail as the Sessions table', () => {
  it('heads its columns Session, Doing now, Folder, Cost, State and Activity', () => {
    renderTable()
    const header = screen.getByTestId('rail-table-header')
    expect(
      within(header)
        .getAllByTestId('rail-column')
        .map((h) => h.textContent),
    ).toEqual(['Session', 'Doing now', 'Folder', 'Cost', 'State', 'Activity'])
  })

  it('says what the session is doing now and its folder, each in its own column', () => {
    renderTable()
    const r = rowOf(/Refactor cart totals/)
    expect(within(r).getByTestId('rail-row-now')).toHaveTextContent(
      'Edit · src/cart/totals.ts',
    )
    expect(within(r).getByTestId('rail-cell-folder')).toHaveTextContent(
      'platform-api',
    )
    expect(within(r).queryByTestId('rail-row-place')).toBeNull()
  })

  it('says the state, how long the session ran, what it cost and when it last did something, each in its cell', () => {
    renderTable()
    const w = rowOf(/Refactor cart totals/)
    expect(within(w).getByTestId('rail-cell-state')).toHaveTextContent(
      /Working/,
    )
    expect(within(w).getByTestId('rail-cell-duration')).toHaveTextContent(
      '2m 40s',
    )
    expect(within(w).getByTestId('rail-cell-cost')).toHaveTextContent('$1.42')
    expect(within(w).getByTestId('rail-cell-activity')).toHaveTextContent('now')

    const p = rowOf(/Nightly dependency audit/)
    expect(within(p).getByTestId('rail-cell-duration')).toHaveTextContent('22m')
    // No cost reported: the cell is empty, never a printed $0.
    expect(within(p).getByTestId('rail-cell-cost')).toHaveTextContent('')
    expect(within(p).getByTestId('rail-cell-activity')).toHaveTextContent(
      '5m ago',
    )
  })

  it('names the tool on every row', () => {
    renderTable()
    expect(
      within(rowOf(/Refactor cart totals/)).getByTestId('rail-cell-tool'),
    ).not.toBeEmptyDOMElement()
    expect(
      within(rowOf(/Nightly dependency audit/)).getByTestId('rail-cell-tool'),
    ).not.toBeEmptyDOMElement()
  })

  it('draws the tool’s mark once, and under the name says the tool and then the model', () => {
    renderTable()
    for (const row of [/Refactor cart totals/, /Nightly dependency audit/]) {
      const cell = within(rowOf(row)).getByTestId('rail-cell-tool')
      expect(within(rowOf(row)).getAllByTestId('tool-mark')).toHaveLength(1)
      const tool = within(cell).getByTestId('session-identity-tool')
      // The tool's own name, never the model's nor its driver key.
      expect(tool.textContent).toMatch(/^(Claude Code|Codex|OpenCode)$/)
      const model = within(cell).queryByTestId('session-identity-model')
      if (model) expect(model.textContent).not.toBe(tool.textContent)
    }
    const cart = within(rowOf(/Refactor cart totals/)).getByTestId(
      'rail-cell-tool',
    )
    expect(within(cart).getByTestId('session-identity-tool')).toHaveTextContent(
      'Claude Code',
    )
    expect(
      within(cart).getByTestId('session-identity-model'),
    ).toHaveTextContent('Claude Sonnet 5.5')
  })

  it('keeps the two-line rows and no header beside a thread', () => {
    render(
      <WorkRail
        sessions={[working, paused]}
        selected={null}
        onOpen={() => {}}
        pinned={new Set()}
        onTogglePin={null}
      />,
    )
    expect(screen.queryByTestId('rail-table-header')).toBeNull()
    expect(screen.queryByTestId('rail-cell-duration')).toBeNull()
  })

  // A person's own folder lives in a directory named by their account's id; its name is
  // «My files». A row never paints that id where the folder has a name.
  const ACCOUNT = '0b6f6c1e-9d2a-4f3b-8c7d-5e4a3b2c1d0f'
  function launched(over: Partial<RunDTO>): UnifiedSession {
    return mergeSessions(
      [],
      [
        {
          process_state: 'stopped',
          peers: [],
          reads_conversation: true,
          reads_agent_transcripts: true,
          run_ref: 'run:7c1d',
          transport: 'stream-json',
          permission_mode: 'default',
          isolation: 'native',
          state: 'stopped',
          last_event_seq: 0,
          pep_provisioned: true,
          record_io: false,
          critical: false,
          last_activity_at: new Date(Date.now() - 2 * MINUTE).toISOString(),
          provider_driver: 'claude',
          workspace_ref: 'ws-personal',
          workspace_path: `/var/lib/olivares/personal/tenant-1/${ACCOUNT}`,
          ...over,
        },
      ],
    )[0]
  }
  const names = new Map([['ws-personal', 'My files']])

  it('calls a session in a person’s own folder by the folder’s name, never by its directory’s id', () => {
    render(
      <WorkRail
        layout="table"
        sessions={[launched({})]}
        workspaceNames={names}
        selected={null}
        onOpen={() => {}}
        pinned={new Set()}
        onTogglePin={null}
      />,
    )
    const [r] = screen.getAllByRole('option')
    expect(within(r).getByTestId('rail-row-name')).toHaveTextContent(
      'Claude Code · My files',
    )
    expect(within(r).getByTestId('rail-cell-folder')).toHaveTextContent(
      'My files',
    )
    expect(r.textContent).not.toContain(ACCOUNT)
  })

  it('calls a titled session by its title, with its folder by name in the Folder column', () => {
    render(
      <WorkRail
        layout="table"
        sessions={[launched({ title: 'Claude Code: run this command' })]}
        workspaceNames={names}
        selected={null}
        onOpen={() => {}}
        pinned={new Set()}
        onTogglePin={null}
      />,
    )
    const [r] = screen.getAllByRole('option')
    expect(within(r).getByTestId('rail-row-name')).toHaveTextContent(
      'Claude Code: run this command',
    )
    expect(within(r).getByTestId('rail-cell-folder')).toHaveTextContent(
      'My files',
    )
    expect(r.textContent).not.toContain(ACCOUNT)
  })

  // What the agent wrote of its own work, sent by the engine beside the run's fields. The row's
  // reads of the session's record have their own test (row-facts.test.tsx).
  const reporting = (over: object) =>
    launched({
      state: 'running',
      process_state: 'running',
      reads_conversation: false,
      acts_for: { kind: 'user', user_id: 'u-me' },
      ...over,
    } as Partial<RunDTO>)
  const drawReporting = (session: UnifiedSession, viewerId: string) =>
    render(
      <WorkRail
        layout="table"
        sessions={[session]}
        viewerId={viewerId}
        selected={null}
        onOpen={() => {}}
        pinned={new Set()}
        onTogglePin={null}
      />,
    )

  const said = { status_line: 'Writing the migration', phase: 'editing' }

  it('says the line the agent wrote, else its phase', () => {
    const own = drawReporting(reporting(said), 'u-me')
    expect(screen.getByTestId('rail-row-now')).toHaveTextContent(
      'Writing the migration',
    )
    own.unmount()
    drawReporting(reporting({ phase: 'editing' }), 'u-me')
    expect(screen.getByTestId('rail-row-now')).toHaveTextContent('editing')
  })

  it('says nothing of what another person’s session is doing, whatever was sent', () => {
    drawReporting(reporting(said), 'u-other')
    expect(screen.queryByTestId('rail-row-now')).toBeNull()
    expect(document.body.innerHTML).not.toContain('Writing the migration')
  })

  // REQUESTS: each under the row that asks, outside the listbox, one of them leading.
  const waiting = (ref: string, minutesAgo: number) =>
    launched({
      run_ref: ref,
      name: ref,
      state: 'running',
      process_state: 'running',
      pending_approval_ref: `apr-${ref}`,
      last_activity_at: new Date(
        Date.now() - minutesAgo * MINUTE,
      ).toISOString(),
    })
  function Request({
    name,
    lead,
    answers,
    onAnswers,
  }: {
    name: string
    lead: boolean
    answers: boolean
    onAnswers: (answers: boolean) => void
  }) {
    useEffect(() => onAnswers(answers), [onAnswers, answers])
    return (
      <div data-testid="request" data-lead={lead}>
        <button type="button">Approve {name}</button>
      </div>
    )
  }
  const drawRequests = (closed: string[] = []) =>
    render(
      <WorkRail
        layout="table"
        sessions={[
          waiting('newer', 2),
          paused,
          waiting('oldest', 9),
          waiting('older', 5),
        ]}
        selected={null}
        onOpen={() => {}}
        pinned={new Set()}
        onTogglePin={null}
        renderRequest={(s, { name, lead, onAnswers }) =>
          s.runs.length > 0 ? (
            <Request
              name={name}
              lead={lead}
              answers={!closed.includes(name)}
              onAnswers={onAnswers}
            />
          ) : null
        }
      />,
    )
  const requests = () =>
    screen
      .getAllByTestId('request')
      .map((r) => [r.textContent, r.getAttribute('data-lead')])

  it('puts each request under its row, the oldest first and leading', () => {
    drawRequests()
    expect(requests()).toEqual([
      ['Approve oldest', 'true'],
      ['Approve older', 'false'],
      ['Approve newer', 'false'],
    ])
    const [first] = screen.getAllByTestId('request')
    expect(
      rowOf(/oldest/).compareDocumentPosition(first!) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
    expect(
      first!.compareDocumentPosition(rowOf(/older/)) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
  })

  it('gives the lead to the oldest request that can be answered from the list', () => {
    drawRequests(['oldest'])
    expect(requests()).toEqual([
      ['Approve oldest', 'false'],
      ['Approve older', 'true'],
      ['Approve newer', 'false'],
    ])
  })

  it('keeps every request’s buttons out of the listboxes, and the arrows walk past them', async () => {
    const { container } = drawRequests()
    for (const list of screen.getAllByRole('listbox'))
      expect(within(list).queryByRole('button')).toBeNull()
    const result = await axe.run(container, {
      rules: { 'color-contrast': { enabled: false } },
    })
    expect(result.violations.map((v) => v.id)).toEqual([])

    const user = userEvent.setup()
    rowOf(/oldest/).focus()
    await user.keyboard('{ArrowDown}')
    expect(document.activeElement).toBe(rowOf(/older/))
  })

  it('has no axe violations as a table', async () => {
    const { container } = renderTable()
    const result = await axe.run(container, {
      rules: { 'color-contrast': { enabled: false } },
    })
    expect(result.violations.map((v) => v.id)).toEqual([])
  })
})
