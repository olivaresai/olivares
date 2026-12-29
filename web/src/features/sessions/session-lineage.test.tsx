// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE AGENTS TAB DRAWS THE SESSION'S LINEAGE: the session as its root, each agent its tool
// spawned under the agent that spawned it, each with its tool's mark, its type, its model by
// name, its state and its figures; choosing one shows what it was asked, did and answered.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import axe from 'axe-core'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: 't1', can: () => true }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: { activityAgent: vi.fn() },
}))

import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type { ActivityAgentDTO, RunDTO } from '@/lib/api/sessions/types'
import i18n from '@/lib/i18n'
import { mergeSessions } from './provenance'
import { roleWords, SessionLineage, type LineageRead } from './session-lineage'
import type { LiveDTO } from './types'
import './i18n'

const LIVE: LiveDTO = {
  session_ref: 'sess-a',
  live_ref: 'lr-a',
  attribution: 'managed',
  cc_state: 'active',
  input_tokens: 0,
  output_tokens: 0,
  cost_micro_usd: 0,
  event_count: 0,
  tool_call_count: 0,
  first_event_at: '2026-11-30T09:00:00Z',
  last_event_at: '2026-11-30T09:00:15Z',
  duration_seconds: 15,
  run_ref: 'run-1',
  provider_profile_ref: 'ppf_team',
}

const RUN = {
  run_ref: 'run-1',
  live_ref: 'lr-a',
  name: 'Refactor cart totals',
  state: 'running',
  process_state: 'running',
  provider_driver: 'claude',
  model_ref: 'claude-sonnet-5-5',
  effort: 'medium',
  cost_micro_usd: 1_420_000,
  reads_conversation: true,
  reads_agent_transcripts: true,
  transport: 'stream-json',
  peers: [],
  provider_profile_ref: 'ppf_team',
} as unknown as RunDTO

const AGENTS: ActivityAgentDTO[] = [
  {
    tool_use_id: 'toolu_explore',
    agent_id: 'aExplore',
    type: 'Explore',
    description: 'Find where the order service rounds',
    state: 'completed',
    duration_ms: 151,
    tool_uses: 2,
    tokens: 3200,
    model: 'claude-haiku-5-5',
    summary: 'It rounds in internal/orders/total.go line 58.',
  },
  {
    tool_use_id: 'toolu_plan',
    agent_id: 'aPlan',
    type: 'general-purpose',
    description: 'Plan the change',
    state: 'running',
    started_at: '2026-11-30T09:00:05Z',
    tool_uses: 1,
    model: 'claude-sonnet-5-5',
  },
  {
    tool_use_id: 'toolu_review',
    agent_id: 'aReview',
    parent_id: 'aPlan',
    type: 'code-reviewer',
    description: 'Review the plan',
    state: 'failed',
    tool_uses: 4,
    model: 'claude-haiku-5-5',
  },
]

function Lineage({
  agents = AGENTS,
  read = 'read',
  run = RUN,
  initial,
  onSelect,
  runs,
  onOpenSession,
}: {
  agents?: ActivityAgentDTO[]
  read?: LineageRead
  run?: RunDTO
  initial?: string
  onSelect?: (id: string | undefined) => void
  runs?: readonly RunDTO[]
  onOpenSession?: (address: string, run?: RunDTO) => void
}) {
  const [selected, setSelected] = useState(initial)
  return (
    <SessionLineage
      session={mergeSessions([LIVE], [run])[0]!}
      run={run}
      agents={agents}
      read={read}
      folder="storefront-web"
      selected={selected}
      onSelect={(id) => {
        onSelect?.(id)
        setSelected(id)
      }}
      runs={runs}
      onOpenSession={onOpenSession}
    />
  )
}

function show(
  props: Parameters<typeof Lineage>[0] = {},
  seed?: (qc: QueryClient) => void,
) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  seed?.(qc)
  return {
    qc,
    ...render(
      <QueryClientProvider client={qc}>
        <Lineage {...props} />
      </QueryClientProvider>,
    ),
  }
}

const node = (id: string) =>
  screen
    .getAllByTestId('lineage-node')
    .find((n) => n.getAttribute('data-agent') === id)!

beforeEach(async () => {
  await i18n.changeLanguage('en')
  vi.clearAllMocks()
  vi.mocked(agentOpsApi.activityAgent).mockImplementation(async (_r, id) => ({
    agent_id: id,
    turns: [
      { role: 'user', text: `Find where the order service rounds (${id})` },
      { role: 'tool', text: 'Grep round internal/orders' },
      { role: 'tool', text: 'Read internal/orders/total.go' },
      { role: 'assistant', text: `answered ${id}` },
    ],
  }))
})

afterEach(() => cleanup())

describe('the session lineage', () => {
  it('draws the session as the root and every agent under the agent that spawned it', () => {
    show()
    const items = screen.getAllByRole('treeitem')
    expect(items.map((i) => i.getAttribute('aria-level'))).toEqual([
      '1',
      '2',
      '2',
      '3',
    ])
    // The session: its tool's mark whole in a card's tile, Main, its tool, model and effort, and
    // its state once, by its shape and its word.
    const root = screen.getByTestId('lineage-root')
    const mark = root.querySelector('[data-slot="session-tool-mark"]')
    expect(mark).toHaveAttribute('data-driver', 'claude')
    expect(within(root).getByTestId('tool-mark')).toHaveClass('size-9.5')
    expect(root.querySelectorAll('[data-shape]')).toHaveLength(1)
    expect(within(root).getByTestId('rail-row-state')).toHaveTextContent(
      /^Working/,
    )
    expect(within(root).getByText('Main')).toBeInTheDocument()
    expect(screen.getByTestId('lineage-root-model')).toHaveTextContent(
      'Claude Code · Claude Sonnet 5.5 · Medium',
    )
    expect(screen.getByTestId('lineage-root-facts')).toHaveTextContent(
      /storefront-web/,
    )
    // The reviewer hangs under the planner, the planner and the explorer under the session.
    const groups = screen.getAllByTestId('lineage-children')
    expect(groups).toHaveLength(2)
    expect(within(groups[1]!).getByText('Review the plan')).toBeInTheDocument()
    expect(screen.getByTestId('lineage-summary')).toHaveTextContent(
      '4 agents · 1 working',
    )
  })

  it('marks each agent with its tool and state, its type, its model by name and its figures', () => {
    show()
    const explore = node('toolu_explore')
    expect(within(explore).getByTestId('tool-mark')).toHaveClass(
      'size-7',
      'bg-tile',
    )
    const states = explore.querySelectorAll('[data-shape]')
    expect(states).toHaveLength(1)
    expect(states[0]).toHaveAttribute('data-shape', 'check')
    expect(within(explore).getByTestId('lineage-facts')).toContainElement(
      states[0] as unknown as HTMLElement,
    )
    expect(within(explore).getByTestId('lineage-role')).toHaveTextContent(
      'Explore',
    )
    expect(within(explore).getByTestId('lineage-model')).toHaveTextContent(
      'Claude Haiku 5.5',
    )
    const facts = within(explore).getByTestId('lineage-facts')
    expect(facts).toHaveTextContent('Done')
    expect(facts).toHaveTextContent('2 tool calls')
    expect(facts).toHaveTextContent('151ms')
    expect(facts).toHaveTextContent('3,200 tok')
    // A row is named by its words, its name first, its state among its facts.
    expect(explore).toHaveAccessibleName(
      /^Find where the order service rounds Explore Claude Haiku 5\.5 Done, 2 tool calls, 151ms, 3,200 tok$/,
    )
    expect(
      within(node('toolu_plan')).getByTestId('lineage-role'),
    ).toHaveTextContent('General purpose')
    expect(
      within(node('toolu_plan')).getByTestId('lineage-facts'),
    ).toHaveTextContent('Working')
    expect(
      within(node('toolu_review')).getByTestId('lineage-facts'),
    ).toHaveTextContent('Failed')
  })

  // One card said «Tool calls: 0» three lines over «Tool calls · 2».
  it.each([
    [undefined, '2'],
    [0, '2'],
    [1, '2'],
    [7, '7'],
  ])(
    'says one count of tool calls on the whole card where the engine counts %s',
    async (tool_uses, count) => {
      const user = userEvent.setup()
      show({ agents: [{ ...AGENTS[0]!, tool_uses }] })
      await user.click(node('toolu_explore'))
      const card = screen.getByTestId('lineage-card')
      const tools = await within(card).findByTestId('lineage-tools')
      expect(tools).toHaveTextContent(`Tool calls · ${count}`)
      const fact = within(card)
        .getAllByText('Tool calls', { exact: true })
        .map((el) => el.parentElement?.querySelector('dd'))
        .find(Boolean)
      expect(fact).toHaveTextContent(new RegExp(`^${count}$`))
    },
  )

  it('chooses an agent and shows what it was asked, the tools it called and what it answered', async () => {
    const user = userEvent.setup()
    const chosen: (string | undefined)[] = []
    show({ onSelect: (id) => chosen.push(id) })
    expect(screen.getByTestId('lineage-root')).toHaveAttribute(
      'aria-selected',
      'true',
    )
    expect(screen.queryByTestId('lineage-card')).toBeNull()
    await user.click(node('toolu_explore'))
    expect(chosen).toEqual(['toolu_explore'])
    expect(node('toolu_explore')).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByTestId('lineage-root')).toHaveAttribute(
      'aria-selected',
      'false',
    )
    const card = screen.getByTestId('lineage-card')
    expect(
      within(card).getByRole('heading', {
        name: 'Find where the order service rounds',
      }),
    ).toBeInTheDocument()
    expect(
      await within(within(card).getByTestId('lineage-task')).findByText(
        'Find where the order service rounds (aExplore)',
      ),
    ).toBeInTheDocument()
    expect(within(card).getByTestId('lineage-tools')).toHaveTextContent(
      'Read internal/orders/total.go',
    )
    expect(within(card).getByTestId('lineage-outcome')).toHaveTextContent(
      'It rounds in internal/orders/total.go line 58.',
    )
    expect(agentOpsApi.activityAgent).toHaveBeenCalledWith(
      'run-1',
      'aExplore',
      expect.anything(),
    )
    // Its parent is one click away, and Back to the session closes the card.
    await user.click(within(card).getByRole('button', { name: 'Session' }))
    expect(chosen.at(-1)).toBeUndefined()
    expect(screen.queryByTestId('lineage-card')).toBeNull()
  })

  it('formats raw JSON tool-call lines with callWords instead of printing wire JSON', async () => {
    const user = userEvent.setup()
    vi.mocked(agentOpsApi.activityAgent).mockResolvedValueOnce({
      agent_id: 'aExplore',
      turns: [
        { role: 'user', text: 'Run commands' },
        { role: 'tool', text: 'Bash {"command":"ls -altrh"}' },
        { role: 'tool', text: 'Bash {"command":"pwd"}' },
        { role: 'assistant', text: 'done' },
      ],
    })
    show()
    await user.click(node('toolu_explore'))
    const card = screen.getByTestId('lineage-card')
    const tools = await within(card).findByTestId('lineage-tools')
    expect(tools).toHaveTextContent('Ran ls -altrh')
    expect(tools).toHaveTextContent('Ran pwd')
    expect(tools.textContent).not.toContain('{"command"')
  })

  it('opens on the agent an address or the thread chose, and goes to its parent', async () => {
    const user = userEvent.setup()
    show({ initial: 'toolu_review' })
    expect(node('toolu_review')).toHaveAttribute('aria-selected', 'true')
    const card = screen.getByTestId('lineage-card')
    expect(within(card).getByText('Code reviewer')).toBeInTheDocument()
    await user.click(
      within(card).getByRole('button', { name: 'Plan the change' }),
    )
    expect(node('toolu_plan')).toHaveAttribute('aria-selected', 'true')
    await user.click(
      within(screen.getByTestId('lineage-card')).getByRole('button', {
        name: 'Back to the session',
      }),
    )
    expect(screen.getByTestId('lineage-root')).toHaveAttribute(
      'aria-selected',
      'true',
    )
  })

  it('is never empty: a session that spawned nothing yet shows itself and says so', () => {
    show({ agents: [] })
    expect(screen.getAllByRole('treeitem')).toHaveLength(1)
    expect(screen.getByTestId('lineage-root')).toHaveTextContent(
      'Refactor cart totals',
    )
    expect(screen.getByTestId('lineage-none')).toHaveTextContent(
      'No subagents yet.',
    )
    expect(screen.queryByTestId('lineage-summary')).toBeNull()
    expect(screen.queryByTestId('lineage-children')).toBeNull()
  })

  it("says so where the engine does not read the tool's agents", () => {
    const codex = { ...RUN, provider_driver: 'codex' } as RunDTO
    show({ agents: [], read: 'unread', run: codex })
    expect(screen.getByTestId('lineage-unread')).toHaveTextContent(
      'Olivares AI does not read the agents Codex spawns, so only the session is shown.',
    )
    expect(screen.queryByTestId('lineage-none')).toBeNull()
  })

  it('walks and folds by keyboard alone, with no axe violation', async () => {
    const user = userEvent.setup()
    const { container } = show()
    const root = screen.getByTestId('lineage-root')
    expect(root).toHaveAttribute('tabindex', '0')
    root.focus()
    await user.keyboard('{ArrowDown}')
    expect(node('toolu_explore')).toHaveFocus()
    await user.keyboard('{ArrowDown}{ArrowLeft}')
    expect(node('toolu_plan')).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByText('Review the plan')).toBeNull()
    await user.keyboard('{ArrowRight}{ArrowRight}')
    expect(node('toolu_review')).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(node('toolu_review')).toHaveAttribute('aria-selected', 'true')
    const results = await axe.run(container, {
      rules: { 'color-contrast': { enabled: false } },
    })
    expect(results.violations.map((v) => v.id)).toEqual([])
  })
})

describe('roleWords', () => {
  it("reads a tool's agent type as words", () => {
    expect(roleWords('general-purpose')).toBe('General purpose')
    expect(roleWords('Explore')).toBe('Explore')
    expect(roleWords('code_reviewer')).toBe('Code reviewer')
    expect(roleWords('  ')).toBeNull()
    expect(roleWords(undefined)).toBeNull()
  })
})

describe('cross-session delegated lineage', () => {
  const delegatedRun = (
    ref: string,
    extra: Record<string, unknown> = {},
  ): RunDTO =>
    ({
      run_ref: ref,
      name: `Task ${ref}`,
      state: 'running',
      process_state: 'running',
      provider_driver: 'codex',
      model_ref: 'gpt-5.5',
      effort: 'high',
      reads_conversation: true,
      reads_agent_transcripts: false,
      transport: 'stream-json',
      peers: [],
      ...extra,
    }) as unknown as RunDTO

  it('renders cross-session delegated children alongside native subagents from cached runs', async () => {
    const user = userEvent.setup()
    const opened: string[] = []
    const rootRun = {
      ...RUN,
      canonical_sid: 'osn_root_1',
    } as unknown as RunDTO
    const childByRef = delegatedRun('run-child-codex', {
      name: 'Implement checkout API',
      parent_run_ref: 'run-1',
      provider_driver: 'codex',
      model_ref: 'gpt-5.5',
      effort: 'high',
      state: 'running',
      worktree_branch: 'feat/checkout-api',
      created_at: '2026-11-30T09:01:00Z',
    })
    const childBySid = delegatedRun('run-child-opencode', {
      name: 'Audit payment migrations',
      delegated_from: 'osn_root_1',
      provider_driver: 'opencode',
      model_ref: 'claude-sonnet-5-5',
      effort: undefined,
      state: 'stopped',
      created_at: '2026-11-30T09:02:00Z',
    })
    const grandchild = delegatedRun('run-grandchild', {
      name: 'Run smoke checks',
      parent_run_ref: 'run-child-codex',
      provider_driver: 'antigravity',
      model_ref: 'gemini-4-neon',
      effort: undefined,
      state: 'failed',
      created_at: '2026-11-30T09:03:00Z',
    })
    const unrelated = delegatedRun('run-other', {
      name: 'Unrelated session',
      parent_run_ref: 'run-someone-else',
    })

    const { container } = show(
      {
        run: rootRun,
        agents: [AGENTS[0]!],
        onOpenSession: (address) => opened.push(address),
      },
      (qc) => {
        qc.setQueryData(agentOpsKeys.runs('t1', { limit: 50 }), {
          items: [rootRun, childByRef, childBySid, grandchild, unrelated],
          has_more: false,
        })
      },
    )

    // Root + 1 native subagent + 2 direct delegated children + 1 delegated grandchild.
    const items = screen.getAllByRole('treeitem')
    expect(items.map((i) => i.getAttribute('aria-level'))).toEqual([
      '1',
      '2',
      '2',
      '3',
      '2',
    ])
    expect(screen.queryByText('Unrelated session')).toBeNull()
    expect(screen.getByTestId('lineage-summary')).toHaveTextContent(
      '5 agents · 1 working',
    )
    expect(screen.getByTestId('lineage-root-facts')).toHaveTextContent(
      /Delegated\s+3/,
    )

    const codexNode = screen
      .getAllByTestId('lineage-node')
      .find(
        (el) => el.getAttribute('data-delegated-run') === 'run-child-codex',
      )!
    expect(codexNode).toHaveAttribute(
      'data-session-href',
      '/sessions?session=run%3Arun-child-codex',
    )
    expect(
      codexNode.querySelector('[data-slot="session-tool-mark"]'),
    ).toHaveAttribute('data-driver', 'codex')
    expect(within(codexNode).getByTestId('lineage-role')).toHaveTextContent(
      'Delegated',
    )
    expect(within(codexNode).getByTestId('lineage-model')).toHaveTextContent(
      'Codex · GPT-5.5 · High',
    )
    expect(within(codexNode).getByTestId('lineage-branch')).toHaveTextContent(
      'feat/checkout-api',
    )
    expect(within(codexNode).getByTestId('lineage-facts')).toHaveTextContent(
      'Working',
    )
    expect(codexNode).toHaveAccessibleName(
      /^Implement checkout API Delegated Codex · GPT-5\.5 · High Working, feat\/checkout-api$/,
    )

    const grandchildNode = screen
      .getAllByTestId('lineage-node')
      .find((el) => el.getAttribute('data-delegated-run') === 'run-grandchild')!
    expect(
      grandchildNode.querySelector('[data-slot="session-tool-mark"]'),
    ).toHaveAttribute('data-driver', 'antigravity')
    expect(
      within(grandchildNode).getByTestId('lineage-facts'),
    ).toHaveTextContent('Failed')

    // 1-click navigation opens the delegated child session; keyboard Enter does too.
    await user.click(codexNode)
    expect(opened).toEqual(['run:run-child-codex'])

    grandchildNode.focus()
    await user.keyboard('{Enter}')
    expect(opened).toEqual(['run:run-child-codex', 'run:run-grandchild'])

    // Zero axe violations including WCAG 2.5.3 on mixed native + delegated lineage nodes.
    const results = await axe.run(container, {
      rules: { 'color-contrast': { enabled: false } },
    })
    expect(results.violations.map((v) => v.id)).toEqual([])
  })

  it('shows a Delegated from link at the top when the current session has parent_run_ref', async () => {
    const parentRun = delegatedRun('run-parent-9', {
      name: 'Release coordinator',
      provider_driver: 'claude',
    })
    const childRun = {
      ...RUN,
      parent_run_ref: 'run-parent-9',
      delegation_depth: 1,
    } as unknown as RunDTO

    const { container } = show({
      run: childRun,
      agents: [],
      runs: [parentRun, childRun],
    })

    const banner = screen.getByTestId('lineage-delegated-from')
    expect(banner).toHaveTextContent('Delegated from Release coordinator')
    const link = within(banner).getByRole('link', {
      name: 'Release coordinator',
    })
    expect(link).toHaveAttribute('href', '/sessions?session=run%3Arun-parent-9')

    const results = await axe.run(container, {
      rules: { 'color-contrast': { enabled: false } },
    })
    expect(results.violations.map((v) => v.id)).toEqual([])
  })

  it('falls back cleanly when the parent run is outside the loaded page', () => {
    const childRun = {
      ...RUN,
      parent_run_ref: 'run-019a0000-0000-7000-8000-abcdef123456',
    } as unknown as RunDTO

    show({ run: childRun, agents: [], runs: [childRun] })

    const banner = screen.getByTestId('lineage-delegated-from')
    expect(banner).toHaveTextContent('Delegated from …abcdef123456')
    const link = within(banner).getByTestId('lineage-parent-link')
    expect(link).toHaveAttribute(
      'href',
      '/sessions?session=run%3Arun-019a0000-0000-7000-8000-abcdef123456',
    )
  })
})
