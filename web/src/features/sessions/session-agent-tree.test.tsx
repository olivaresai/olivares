// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The agents of a session as the tool's tree (an agent's page is agent-page.test.tsx). The answer
// below is the engine's for the session of modules/sessions/session_activity_tree_test.go:
// the session spawned "Plan the work", which spawned "Read the code", which spawned "Count
// the files", plus one finished agent of the session's own.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import axe from 'axe-core'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: 't1', can: () => true }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: { activity: vi.fn() },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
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

function show(over: Partial<RunDTO> = {}) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const opened: string[] = []
  const view = render(
    <QueryClientProvider client={qc}>
      <SessionActivity
        run={{ ...run, ...over } as RunDTO}
        onOpenAgent={(toolUseId) => opened.push(toolUseId)}
      />
    </QueryClientProvider>,
  )
  return { opened, ...view }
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
})

afterEach(() => {
  vi.useRealTimers()
  cleanup()
})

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

  it('row 6: the tree is walked by keyboard alone, with no axe violation', async () => {
    const user = userEvent.setup()
    const { container, opened } = show()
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

    // Enter opens the agent, and so does Space; its page takes it from there.
    await user.keyboard('{End}{Enter}{Home} ')
    expect(opened).toEqual(['toolu_C', 'toolu_done'])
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
