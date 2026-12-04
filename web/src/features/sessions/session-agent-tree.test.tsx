// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
//: the agents of a session as the tool's tree, and each agent's own view. The answer
// below is the engine's for the session of modules/sessions/session_activity_tree_test.go:
// the session spawned "Plan the work", which spawned "Read the code", which spawned "Count
// the files", plus one finished agent of the session's own.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import axe from 'axe-core'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: 't1', can: () => true }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: { activity: vi.fn(), activityAgent: vi.fn() },
}))

import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type {
  ActivityAgentDTO,
  RunActivityDTO,
  RunDTO,
} from '@/lib/api/sessions/types'
import i18n from '@/lib/i18n'
import { SessionActivity } from './session-activity'
import './i18n'

const run = {
  run_ref: 'run_tree',
  state: 'running',
  provider_driver: 'claude',
  reads_agent_transcripts: true,
} as unknown as RunDTO

const context = (
  model: string,
  tokens: number,
  extra: Partial<NonNullable<ActivityAgentDTO['context']>> = {},
) => ({
  model,
  context_tokens: tokens,
  context_window: 200000,
  context_percent: (tokens / 200000) * 100,
  compactions: [],
  skills: [],
  mcp_servers: [],
  updated_at: '2026-11-16T10:02:30.000Z',
  ...extra,
})

const AGENTS: ActivityAgentDTO[] = [
  {
    tool_use_id: 'toolu_done',
    agent_id: 'aDone',
    description: 'Check the docs',
    type: 'Explore',
    state: 'completed',
    summary: 'the docs are current',
    context: context('claude-sonnet-5-5', 7000),
  },
  {
    tool_use_id: 'toolu_A',
    agent_id: 'aA',
    description: 'Plan the work',
    state: 'running',
    context: context('claude-sonnet-5-5', 40000, { skills: ['tdd-workflow'] }),
  },
  {
    tool_use_id: 'toolu_B',
    agent_id: 'aB',
    parent_id: 'aA',
    description: 'Read the code',
    state: 'running',
    context: context('claude-haiku-5-5', 20000),
  },
  {
    tool_use_id: 'toolu_C',
    agent_id: 'aC',
    parent_id: 'aB',
    description: 'Count the files',
    state: 'running',
    context: context('claude-haiku-5-5', 3000),
  },
]

const activity = (agents = AGENTS): RunActivityDTO => ({
  driver: 'claude',
  transcript: 'read',
  model: 'claude-opus-5-5',
  context_tokens: 90010,
  context_window: 200000,
  context_percent: 45.005,
  compactions: [],
  agents,
  tasks: [],
  files: [],
  todos: [],
  skills: [],
  mcp_servers: [],
})

function show(over: Partial<RunDTO> = {}, openAgent?: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const shown = { ...run, ...over } as RunDTO
  const view = render(
    <QueryClientProvider client={qc}>
      {openAgent ? (
        <SessionActivity
          run={shown}
          openAgent={openAgent}
          onOpenAgent={() => {}}
        />
      ) : (
        <SessionActivity run={shown} />
      )}
    </QueryClientProvider>,
  )
  return { qc, ...view }
}

/** A row of the tree by the words its name starts with: a row is named by every word it
 * shows (its name, then its type, time, result and figures), so a test finds it by the first. */
const named = (start: string) => {
  const escaped = start.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  return new RegExp(`^${escaped}(?: |$)`)
}

async function noAxeViolations(container: HTMLElement) {
  // jsdom has no layout: color contrast is judged in the browser spec, not here.
  const results = await axe.run(container, {
    rules: { 'color-contrast': { enabled: false } },
  })
  expect(results.violations.map((v) => v.id)).toEqual([])
}

beforeEach(async () => {
  await i18n.changeLanguage('en')
  vi.clearAllMocks()
  vi.mocked(agentOpsApi.activity).mockResolvedValue(activity())
  vi.mocked(agentOpsApi.activityAgent).mockImplementation(async (_r, id) => ({
    agent_id: id,
    turns: [
      { role: 'user', text: `asked ${id}` },
      { role: 'assistant', text: `answered ${id}` },
    ],
  }))
})

afterEach(() => {
  vi.useRealTimers()
  cleanup()
})

//
describe('the agents of a session as a tree', () => {
  it('row 1: draws the tool’s tree to any depth, each agent with its state', async () => {
    show()
    const tree = await screen.findByRole('tree', { name: 'Agents' })
    const items = within(tree).getAllByRole('treeitem')
    expect(
      items.map((i) => [i.textContent, i.getAttribute('aria-level')]),
    ).toEqual([
      [expect.stringContaining('Check the docs'), '1'],
      [expect.stringContaining('Plan the work'), '1'],
      [expect.stringContaining('Read the code'), '2'],
      [expect.stringContaining('Count the files'), '3'],
    ])
    expect(
      within(items[0]!).getByRole('img', { name: 'Completed' }),
    ).toBeInTheDocument()
    expect(
      within(items[3]!).getByRole('img', { name: 'Running' }),
    ).toBeInTheDocument()
    // A branch says it holds agents; a leaf does not.
    expect(items[1]).toHaveAttribute('aria-expanded', 'true')
    expect(items[3]).not.toHaveAttribute('aria-expanded')
  })

  it('marks each subagent with its glyph and says its model by name, not by its id', async () => {
    show()
    const tree = await screen.findByRole('tree', { name: 'Agents' })
    const items = within(tree).getAllByRole('treeitem')
    for (const item of items)
      expect(item.querySelector('[data-slot="agent-glyph"]')).not.toBeNull()
    const read = items[2]!
    expect(read).toHaveTextContent('Claude Haiku 5.5')
    expect(read.textContent).not.toContain('haiku-5-5')
  })

  it('row 2: opens any agent from its parent, and goes back, at every depth', async () => {
    const user = userEvent.setup()
    show()
    await user.click(
      await screen.findByRole('treeitem', { name: named('Count the files') }),
    )
    let view = await screen.findByTestId('agent-view')
    const where = within(view).getByRole('navigation', {
      name: 'Where this agent is',
    })
    expect(where).toHaveTextContent(
      'Session›Plan the work›Read the code›Count the files'.replaceAll('›', ''),
    )
    // Its parent is one click away…
    await user.click(
      within(view).getByRole('button', { name: 'Back to Read the code' }),
    )
    view = await screen.findByTestId('agent-view')
    expect(
      within(view).getByRole('heading', { name: /Read the code/ }),
    ).toBeInTheDocument()
    // …and so are its children.
    const children = within(view).getByRole('tree', {
      name: 'Agents Read the code spawned',
    })
    await user.click(
      within(children).getByRole('treeitem', {
        name: named('Count the files'),
      }),
    )
    view = await screen.findByTestId('agent-view')
    expect(
      within(view).getByRole('heading', { name: /Count the files/ }),
    ).toBeInTheDocument()
    // Any agent of its line is one click away too, and the session.
    await user.click(
      within(view).getByRole('button', { name: 'Plan the work' }),
    )
    view = await screen.findByTestId('agent-view')
    expect(
      within(view).getByRole('heading', { name: /Plan the work/ }),
    ).toBeInTheDocument()
    await user.click(
      within(view).getByRole('button', { name: 'Back to the session' }),
    )
    expect(await screen.findByTestId('activity-agents')).toBeInTheDocument()
    expect(screen.queryByTestId('agent-view')).toBeNull()
  })

  it('row 3: an open agent’s conversation follows it while it runs, without a reload', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let wrote = false
    vi.mocked(agentOpsApi.activity).mockImplementation(async () =>
      activity(
        AGENTS.map((a) =>
          a.tool_use_id === 'toolu_C' && wrote
            ? {
                ...a,
                context: context('claude-haiku-5-5', 3500, {
                  updated_at: '2026-11-16T10:03:00.000Z',
                }),
              }
            : a,
        ),
      ),
    )
    vi.mocked(agentOpsApi.activityAgent).mockImplementation(async (_r, id) => ({
      agent_id: id,
      turns: [
        { role: 'user', text: 'Count the files' },
        { role: 'assistant', text: wrote ? 'found 12 files' : 'counting' },
      ],
    }))
    const { qc } = show({}, 'toolu_C')
    const conversation = await screen.findByTestId('agent-conversation')
    expect(await within(conversation).findByText('counting')).toBeVisible()
    expect(agentOpsApi.activityAgent).toHaveBeenCalledTimes(1)

    // The agent writes. With nothing else happening, the open view reads the activity
    // again on its own, sees the agent's transcript move and reads its conversation.
    wrote = true
    await act(async () => {
      await vi.advanceTimersByTimeAsync(4100)
    })
    expect(
      await within(screen.getByTestId('agent-conversation')).findByText(
        'found 12 files',
      ),
    ).toBeVisible()
    expect(screen.getByTestId('agent-view')).toBeInTheDocument()
    const reads = vi.mocked(agentOpsApi.activityAgent).mock.calls.length

    // A refresh the session's stream asks for, with nothing new, reads nothing again.
    await act(async () => {
      await qc.invalidateQueries({
        queryKey: agentOpsKeys.runActivity('t1', 'run_tree'),
      })
    })
    await waitFor(() =>
      expect(vi.mocked(agentOpsApi.activity).mock.calls.length).toBeGreaterThan(
        2,
      ),
    )
    expect(agentOpsApi.activityAgent).toHaveBeenCalledTimes(reads)
  })

  it('row 4: each agent shows its own context, not the session’s', async () => {
    const user = userEvent.setup()
    show()
    await user.click(
      await screen.findByRole('treeitem', { name: named('Read the code') }),
    )
    let figures = await screen.findByTestId('agent-context')
    expect(within(figures).getByText('Claude Haiku 5.5')).toBeInTheDocument()
    expect(
      within(figures).getByText('20,000 tokens · 10.0% of 200,000'),
    ).toBeInTheDocument()
    expect(within(figures).getByText('Not compacted')).toBeInTheDocument()
    expect(screen.queryByText(/90,010/)).toBeNull()

    await user.click(
      screen.getByRole('button', { name: 'Back to Plan the work' }),
    )
    figures = await screen.findByTestId('agent-context')
    expect(within(figures).getByText('Claude Sonnet 5.5')).toBeInTheDocument()
    expect(
      within(figures).getByText('40,000 tokens · 20.0% of 200,000'),
    ).toBeInTheDocument()
    expect(within(figures).getByText('tdd-workflow')).toBeInTheDocument()

    // In the tree, each row carries its own share of its window.
    await user.click(
      screen.getByRole('button', { name: 'Back to the session' }),
    )
    const rows = await screen.findAllByTestId('activity-agent')
    expect(rows.map((r) => r.textContent)).toEqual([
      expect.stringContaining('3.5%'),
      expect.stringContaining('20%'),
      expect.stringContaining('10%'),
      expect.stringContaining('1.5%'),
    ])
    // The session's own context stays the session's.
    expect(
      within(screen.getByTestId('activity-context')).getByText(
        '90,010 tokens · 45.0% of 200,000',
      ),
    ).toBeInTheDocument()
  })

  it('row 1: an agent stopped with the agent that spawned it says so, and one launched but not yet written opens to what is known', async () => {
    const user = userEvent.setup()
    vi.mocked(agentOpsApi.activity).mockResolvedValue(
      activity([
        {
          ...AGENTS[1]!,
          state: 'stopped',
          ended_at: '2026-11-16T10:04:05.000Z',
        },
        {
          ...AGENTS[2]!,
          state: 'stopped',
          ended_at: '2026-11-16T10:04:05.000Z',
          stopped_with: 'aA',
        },
        {
          tool_use_id: 'toolu_D',
          agent_id: 'aD',
          description: 'Watch the build',
          type: 'general-purpose',
          state: 'running',
          background: true,
          awaiting_transcript: true,
        },
      ]),
    )
    show()
    await user.click(
      await screen.findByRole('treeitem', { name: /Read the code/ }),
    )
    let view = await screen.findByTestId('agent-view')
    expect(within(view).getByText('Stopped')).toBeInTheDocument()
    expect(within(view).getByTestId('agent-stopped-with')).toHaveTextContent(
      'Stopped with Plan the work, the agent that spawned it.',
    )
    await user.click(
      within(view).getByRole('button', { name: 'Back to Plan the work' }),
    )
    await user.click(
      within(await screen.findByTestId('agent-view')).getByRole('button', {
        name: 'Back to the session',
      }),
    )
    vi.mocked(agentOpsApi.activityAgent).mockClear()
    await user.click(
      await screen.findByRole('treeitem', { name: /Watch the build/ }),
    )
    view = await screen.findByTestId('agent-view')
    expect(
      within(view).getByTestId('agent-awaiting-transcript'),
    ).toHaveTextContent(
      'The tool started this agent and has not written its conversation yet; it appears here once it does.',
    )
    expect(within(view).queryByTestId('agent-stopped-with')).toBeNull()
    // No read of a transcript that does not exist yet, so no error.
    expect(agentOpsApi.activityAgent).not.toHaveBeenCalled()
    expect(within(view).queryByRole('alert')).toBeNull()
  })

  it('row 5: where the tool keeps no transcript per agent, one sentence says so', async () => {
    const user = userEvent.setup()
    vi.mocked(agentOpsApi.activity).mockResolvedValue({
      ...activity([
        {
          tool_use_id: 'call_spawn',
          agent_id: '019a4c2e-7d10-7c43-9a5f-agent-child',
          description: 'Summarize the logs',
          type: 'worker',
          state: 'completed',
          background: true,
          summary: 'The logs show two restarts.',
        },
      ]),
      driver: 'codex',
    })
    const { container } = show({
      provider_driver: 'codex',
      reads_agent_transcripts: false,
    } as Partial<RunDTO>)
    await user.click(
      await screen.findByRole('treeitem', {
        name: named('Summarize the logs'),
      }),
    )
    const view = await screen.findByTestId('agent-view')
    expect(within(view).getByTestId('agent-result')).toHaveTextContent(
      'The logs show two restarts.',
    )
    expect(within(view).getByTestId('agent-no-transcript')).toHaveTextContent(
      'Codex keeps no conversation for each agent it spawns, so this agent shows its state and its result only.',
    )
    expect(within(view).getByText('Completed')).toBeInTheDocument()
    // No empty pane and no error.
    expect(within(view).queryByTestId('agent-conversation')).toBeNull()
    expect(within(view).queryByRole('alert')).toBeNull()
    expect(agentOpsApi.activityAgent).not.toHaveBeenCalled()
    await noAxeViolations(container)
  })

  it('row 6: the tree and an agent’s view work by keyboard alone, with no axe violation', async () => {
    const user = userEvent.setup()
    const { container } = show()
    await screen.findByRole('tree', { name: 'Agents' })
    await noAxeViolations(container)

    // One Tab stop for the whole tree; the arrows walk it.
    const item = (name: string) =>
      screen.getByRole('treeitem', { name: named(name) })
    item('Check the docs').focus()
    await user.keyboard('{ArrowDown}')
    expect(item('Plan the work')).toHaveFocus()
    await user.keyboard('{ArrowRight}')
    expect(item('Read the code')).toHaveFocus()
    await user.keyboard('{ArrowRight}')
    expect(item('Count the files')).toHaveFocus()
    await user.keyboard('{ArrowLeft}')
    expect(item('Read the code')).toHaveFocus()
    // Left on an open branch folds it; Right opens it again.
    await user.keyboard('{ArrowLeft}')
    expect(item('Read the code')).toHaveAttribute('aria-expanded', 'false')
    expect(
      screen.queryByRole('treeitem', { name: named('Count the files') }),
    ).toBeNull()
    await user.keyboard('{ArrowRight}{ArrowDown}')
    expect(item('Count the files')).toHaveFocus()
    await user.keyboard('{End}')
    expect(item('Count the files')).toHaveFocus()
    await user.keyboard('{Home}')
    expect(item('Check the docs')).toHaveFocus()
    expect(
      screen
        .getAllByRole('treeitem')
        .filter((i) => i.getAttribute('tabindex') === '0'),
    ).toHaveLength(1)

    // Enter opens the agent; the person lands on it.
    await user.keyboard('{End}{Enter}')
    const view = await screen.findByTestId('agent-view')
    expect(
      within(view).getByRole('heading', { name: /Count the files/ }),
    ).toHaveFocus()
    await within(view).findByText('answered aC')
    await noAxeViolations(container)
    // Shift+Tab walks back up the agent's line: Enter opens its parent, Space the one above.
    await user.tab({ shift: true })
    expect(
      within(view).getByRole('button', { name: 'Read the code' }),
    ).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(screen.getByRole('heading', { name: /Read the code/ })).toHaveFocus()
    await user.tab({ shift: true })
    expect(screen.getByRole('button', { name: 'Plan the work' })).toHaveFocus()
    await user.keyboard(' ')
    expect(screen.getByRole('heading', { name: /Plan the work/ })).toHaveFocus()
    // And Back, before the path, returns to the session.
    await user.tab({ shift: true })
    await user.tab({ shift: true })
    expect(
      screen.getByRole('button', { name: 'Back to the session' }),
    ).toHaveFocus()
    await user.keyboard('{Enter}')
    // Back in the list, the agent a person came from has the focus.
    await waitFor(() => expect(item('Plan the work')).toHaveFocus())
  })

  it('names a row by every word it shows, its name first (WCAG 2.5.3)', async () => {
    show()
    const row = await screen.findByRole('treeitem', {
      name: named('Check the docs'),
    })
    // The type and the one-line result are painted in the row, so its name holds them, in
    // the order a person reads them.
    expect(row).toHaveAccessibleName(
      /^Check the docs Explore .*the docs are current/,
    )
    // Its state, which the glyph draws, is said last: after the words the row shows.
    expect(row).toHaveAccessibleName(/ Completed$/)
    expect(row).not.toHaveAttribute('aria-describedby')
    // Every row's text, as axe reads it (its text nodes in order), is its name word for word,
    // and then the word of its state glyph: the parts are separated by spaces in the DOM, not
    // only by the row's gaps.
    for (const item of screen.getAllByRole('treeitem')) {
      const glyph = item.querySelector('[data-slot="status-glyph"]')
      expect(item).toHaveAccessibleName(
        `${(item.textContent ?? '').replace(/\s+/g, ' ').trim()} ${glyph?.getAttribute('aria-label')}`,
      )
    }
  })

  it('row 6: a long name and a deep tree stay inside a narrow pane', async () => {
    const deep: ActivityAgentDTO[] = Array.from({ length: 7 }, (_, i) => ({
      tool_use_id: `toolu_${i}`,
      agent_id: `a${i}`,
      parent_id: i ? `a${i - 1}` : undefined,
      description: `${'A very long agent description '.repeat(4)}${i}`,
      state: 'running',
    }))
    vi.mocked(agentOpsApi.activity).mockResolvedValue(activity(deep))
    show()
    const items = await screen.findAllByRole('treeitem')
    expect(items.map((i) => i.getAttribute('aria-level'))).toEqual([
      '1',
      '2',
      '3',
      '4',
      '5',
      '6',
      '7',
    ])
    // Indentation stops growing past four levels (the level is still said), and every
    // name is cut on its line rather than widening the pane.
    expect(items[6]!.style.paddingLeft).toBe(items[4]!.style.paddingLeft)
    for (const i of items) {
      expect(i).toHaveClass('min-w-0')
      expect(within(i).getByText(/A very long agent description/)).toHaveClass(
        'truncate',
      )
    }
  })
})
