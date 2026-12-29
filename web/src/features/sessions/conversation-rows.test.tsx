// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// What each conversation row shows closed and what it opens to.
// The items are built by hand with the fields the frames fill.
import { QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient } from '@/test/intel'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { setEngineTools } from '@/lib/api/sessions/engine-tools'
import type { ActivityCallDTO } from '@/lib/api/sessions/types'
import { OpenAgentContext } from './open-agent'
import type { ConversationItem } from './conversation-frames'
import {
  ConversationOpenScope,
  forgetOpenRowsForTests,
  isRowOpen,
} from './conversation-open'
import { threadParts, TurnRow, TurnTasks, WorkRow } from './conversation-work'
import './i18n'

const SCOPE = 'demo\nrun_1'
const AT = '2026-11-16T14:20:00Z'

setEngineTools([
  {
    key: 'claude',
    name: 'Claude Code',
    name_stem: 'claude',
    vendor: 'anthropic',
    monogram: 'CC',
    color: '#D97757',
    session: true,
    bindings: [],
    assigned_skill_kinds: ['skill', 'agent', 'command', 'rule'],
  },
])

function call(
  id: string,
  fields: Partial<ConversationItem> = {},
): ConversationItem {
  return {
    kind: 'tool',
    id,
    toolId: `toolu_${id}`,
    summary: id,
    toolName: 'Bash',
    toolResultSummary: 'ok',
    at: AT,
    raw: [`{"id":"${id}"}`],
    ...fields,
  }
}

function thought(
  id: string,
  fields: Partial<ConversationItem> = {},
): ConversationItem {
  return {
    kind: 'thought',
    id,
    summary: '',
    thinkingState: 'full',
    thinkingText: 'I will **read** the file first.',
    durationMs: 12_000,
    at: AT,
    raw: [`{"thinking":"${id}"}`],
    ...fields,
  }
}

function Providers({ children }: { children: ReactNode }) {
  const qc = createTestQueryClient()
  return (
    <QueryClientProvider client={qc}>
      <ConversationOpenScope.Provider value={SCOPE}>
        <ol>{children}</ol>
      </ConversationOpenScope.Provider>
    </QueryClientProvider>
  )
}

/** The work row of the items, closed, as the thread paints it. */
function work(
  items: ConversationItem[],
  opts: { live?: boolean; running?: ConversationItem[] } = {},
) {
  const parts = threadParts(items)
  const part = parts.find((p) => p.kind === 'work')
  if (part?.kind !== 'work') throw new Error('no work row')
  const element = (
    <WorkRow
      items={part.items}
      nested={part.nested}
      runRef="run_1"
      driver="claude"
      live={opts.live ?? false}
      running={opts.running ?? []}
      canInterrupt={false}
    />
  )
  return {
    ...render(element, { wrapper: Providers }),
    element,
  }
}

async function openWork(user: ReturnType<typeof userEvent.setup>) {
  const fold = screen.getByTestId('conversation-work')
  await user.click(fold.querySelector('summary')!)
  return fold
}

/** The <details> of one row, by its item id. */
function row(id: string): HTMLDetailsElement {
  return document.querySelector(
    `details[data-item-id="${id}"]`,
  ) as HTMLDetailsElement
}

async function open(user: ReturnType<typeof userEvent.setup>, id: string) {
  await user.click(row(id).querySelector('summary')!)
  return row(id)
}

beforeEach(() => {
  window.sessionStorage.clear()
  forgetOpenRowsForTests()
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('row 1: a thought', () => {
  it('is a quiet row in order with the calls, closed, saying how long the model thought', async () => {
    const user = userEvent.setup()
    work([
      thought('th1'),
      call('c1', { toolKind: 'command', toolCommand: 'make test' }),
      thought('th2', { durationMs: 3_000 }),
    ])
    const fold = await openWork(user)
    const rows = Array.from(
      fold.querySelectorAll<HTMLElement>('details[data-item-id]'),
    ).map((el) => el.dataset.itemId)
    expect(rows).toEqual(['th1', 'c1', 'th2'])
    expect(row('th1').open).toBe(false)
    expect(row('th1').querySelector('summary')).toHaveTextContent(
      'Thought for 12s',
    )
    expect(row('th2').querySelector('summary')).toHaveTextContent(
      'Thought for 3s',
    )
  })

  it('opens to the whole text as markdown, selectable', async () => {
    const user = userEvent.setup()
    work([thought('th1')])
    await openWork(user)
    const opened = await open(user, 'th1')
    const text = within(opened).getByTestId('thought-text')
    expect(text).toHaveTextContent('I will read the file first.')
    expect(text.querySelector('strong')).toHaveTextContent('read')
    expect(text.className).not.toContain('select-none')
  })

  it('says «Thinking…» with its clock while it arrives, and grows', async () => {
    const user = userEvent.setup()
    vi.useFakeTimers({ shouldAdvanceTime: true, now: Date.parse(AT) + 7_000 })
    try {
      const live = thought('th1', {
        thinkingLive: true,
        durationMs: undefined,
        thinkingText: 'First',
      })
      const { rerender } = render(
        <WorkRow
          items={[live]}
          nested={{ byCall: new Map(), place: new Map() }}
          runRef="run_1"
          driver="claude"
          live
          running={[]}
          canInterrupt={false}
        />,
        { wrapper: Providers },
      )
      await openWork(user)
      expect(row('th1').querySelector('summary')).toHaveTextContent(
        /Thinking… · 7s/,
      )
      await open(user, 'th1')
      expect(screen.getByTestId('thought-text')).toHaveTextContent(/^First$/)
      rerender(
        <WorkRow
          items={[{ ...live, thinkingText: 'First, then more.' }]}
          nested={{ byCall: new Map(), place: new Map() }}
          runRef="run_1"
          driver="claude"
          live
          running={[]}
          canInterrupt={false}
        />,
      )
      expect(screen.getByTestId('thought-text')).toHaveTextContent(
        'First, then more.',
      )
    } finally {
      vi.useRealTimers()
    }
  })

  it('previews collapsed reasoning on one line and copies the full reasoning when opened', async () => {
    const user = userEvent.setup()
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })
    work([
      thought('th1', {
        thinkingText: 'Line one **bold**\nLine two details',
      }),
    ])
    await openWork(user)
    const closed = row('th1')
    expect(closed.querySelector('summary')).toHaveTextContent(
      /Line one bold Line two details/,
    )
    const opened = await open(user, 'th1')
    expect(within(opened).getByTestId('thought-text')).toBeVisible()
    expect(opened.querySelector('time')).toHaveAttribute('dateTime', AT)
    await user.click(
      within(opened).getByRole('button', { name: 'Copy reasoning' }),
    )
    expect(writeText).toHaveBeenCalledWith(
      'Line one **bold**\nLine two details',
    )
  })
})

describe('row 2: what a tool does not give of the reasoning', () => {
  it.each([
    [
      'summary',
      'A short summary.',
      "Claude Code shows a summary of the model's reasoning, not its whole text.",
    ],
    [
      'redacted',
      undefined,
      'The provider redacted this reasoning; only its mark reached the session.',
    ],
    ['omitted', undefined, 'Claude Code sent no text of this reasoning.'],
  ] as const)(
    'a %s thought says so in one sentence, and shows its text when there is one',
    async (state, text, sentence) => {
      const user = userEvent.setup()
      work([thought('th1', { thinkingState: state, thinkingText: text })])
      await openWork(user)
      const opened = await open(user, 'th1')
      expect(within(opened).getByTestId('thought-note')).toHaveTextContent(
        sentence,
      )
      if (text)
        expect(within(opened).getByTestId('thought-text')).toHaveTextContent(
          text,
        )
      else expect(within(opened).queryByTestId('thought-text')).toBeNull()
    },
  )
})

describe('row 3: an opened call', () => {
  it("shows an MCP tool's arguments by name, Raw one click away, and what came back", async () => {
    const user = userEvent.setup()
    work([
      call('m1', {
        toolName: 'mcp__t3__search',
        toolKind: 'mcp',
        toolServer: 't3',
        toolServerTool: 'search',
        toolInput: { query: 'fable', limit: 5 },
        toolResultText: '{"label": "Claude Fable 5.1"}',
      }),
    ])
    await openWork(user)
    const opened = await open(user, 'm1')
    const sent = within(opened).getByTestId('call-input')
    const terms = Array.from(sent.querySelectorAll('dt')).map(
      (el) => el.textContent,
    )
    expect(terms).toEqual(['query', 'limit'])
    expect(sent.querySelector('dd')).toHaveTextContent('fable')
    const raw = within(opened).getByRole('button', { name: 'Raw' })
    expect(raw).toHaveAttribute('aria-pressed', 'false')
    await user.click(raw)
    expect(raw).toHaveAttribute('aria-pressed', 'true')
    expect(within(opened).getByTestId('call-raw').textContent).toBe(
      JSON.stringify({ query: 'fable', limit: 5 }, null, 2),
    )
    const result = within(opened).getByTestId('call-result')
    expect(result).toHaveTextContent('Claude Fable 5.1')
    expect(result.className).toContain('font-mono')
    expect(result.className).toContain('overflow-auto')
  })

  it('cuts a long result at 40 lines with «Show all» and its count', async () => {
    const user = userEvent.setup()
    const lines = Array.from({ length: 1234 }, (_, i) => `line ${i + 1}`)
    work([
      call('c1', {
        toolKind: 'command',
        toolCommand: 'seq 1234',
        toolResultText: lines.join('\n'),
      }),
    ])
    await openWork(user)
    const opened = await open(user, 'c1')
    const result = within(opened).getByTestId('call-result')
    expect(result.textContent!.split('\n')).toHaveLength(40)
    await user.click(
      within(opened).getByRole('button', { name: 'Show all · 1,234 lines' }),
    )
    expect(within(opened).getByTestId('call-result').textContent).toBe(
      lines.join('\n'),
    )
  })

  it('shows a result as the tool sent it: a tag in it, its whitespace and its scripts kept', async () => {
    const user = userEvent.setup()
    const text =
      'one\n<system-reminder>a</system-reminder>\n<system-reminder>b</system-reminder>\n' +
      'open <system-reminder> never closed\n' +
      'שלום עולם <system-reminder>中文宽字符</system-reminder> مرحبا\n' +
      'out with trailing spaces   \n\n\n'
    work([
      call('c1', {
        toolKind: 'command',
        toolCommand: 'cat notes',
        toolResultText: text,
      }),
    ])
    await openWork(user)
    const opened = await open(user, 'c1')
    const result = within(opened).getByTestId('call-result')
    expect(result.textContent).toBe(text)
    expect(result.className).toContain('whitespace-pre')
  })

  it('marks a failed call as an error with its exit code, its duration and when it ran', async () => {
    const user = userEvent.setup()
    work([
      call('c1', {
        toolKind: 'command',
        toolCommand: 'make test',
        toolFailed: true,
        toolExitCode: 2,
        toolResultText: 'FAIL calc_test.go',
        toolEndAt: '2026-11-16T14:20:01.500Z',
      }),
    ])
    await openWork(user)
    const opened = await open(user, 'c1')
    expect(within(opened).getByText('Exit code 2')).toHaveClass('text-danger')
    expect(within(opened).getByTestId('call-result')).toHaveClass('text-bad')
    const facts = within(opened).getByTestId('call-facts')
    expect(facts).toHaveTextContent('1.5s')
    const time = facts.querySelector('time')!
    expect(time).toHaveAttribute('dateTime', AT)
    expect(time.getAttribute('title')).toMatch(/2026/)
  })

  it('reads a result the frame does not hold from the engine, and «Show all» reads the following pages', async () => {
    const user = userEvent.setup()
    const page = (
      text: string,
      offset: number,
      next?: number,
    ): ActivityCallDTO => ({
      tool_use_id: 'toolu_c1',
      name: 'Bash',
      input: { command: 'cat big' },
      state: 'completed',
      result: { text, offset, total: 30, ...(next ? { next } : {}) },
    })
    const read = vi
      .spyOn(agentOpsApi, 'activityCall')
      .mockImplementation(async (_run, _call, params = {}) =>
        params.offset === 15
          ? page('second half\n', 15)
          : page('first half\n', 0, 15),
      )
    work([call('c1', { toolKind: 'command', toolCommand: 'cat big' })])
    await openWork(user)
    const opened = await open(user, 'c1')
    expect(
      await within(opened).findByText(/first half/, {
        selector: '[data-testid="call-result"]',
      }),
    ).toBeInTheDocument()
    expect(read).toHaveBeenCalledWith(
      'run_1',
      'toolu_c1',
      expect.objectContaining({ offset: 0 }),
      expect.anything(),
    )
    await user.click(within(opened).getByRole('button', { name: /^Show all/ }))
    expect(
      await within(opened).findByText(/first half\s+second half/, {
        selector: '[data-testid="call-result"]',
      }),
    ).toBeInTheDocument()
    expect(read).toHaveBeenCalledWith(
      'run_1',
      'toolu_c1',
      expect.objectContaining({ offset: 15 }),
      expect.anything(),
    )
  })

  it('copies exactly the input and the result shown', async () => {
    const user = userEvent.setup()
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })
    work([
      call('c1', {
        toolKind: 'command',
        toolCommand: 'echo [REDACTED]',
        toolInput: { command: 'echo [REDACTED]' },
        toolResultText: 'token=[REDACTED]',
      }),
    ])
    await openWork(user)
    const opened = await open(user, 'c1')
    await user.click(
      within(opened).getByRole('button', { name: 'Copy what was sent' }),
    )
    expect(writeText).toHaveBeenLastCalledWith('echo [REDACTED]')
    await user.click(
      within(opened).getByRole('button', { name: 'Copy the result' }),
    )
    expect(writeText).toHaveBeenLastCalledWith('token=[REDACTED]')
  })
})

describe('row 4: each call closed is one line in plain words', () => {
  it.each([
    [
      { toolName: 'Bash', toolKind: 'command', toolCommand: 'make test' },
      /^Ran make test/,
    ],
    [
      {
        toolName: 'WebFetch',
        toolKind: 'web',
        toolInput: { url: 'https://example.com' },
        toolArgsSummary: 'https://example.com',
      },
      /^Fetched https:\/\/example\.com/,
    ],
    [
      {
        toolName: 'WebSearch',
        toolKind: 'web',
        toolInput: { query: 'olivares' },
        toolArgsSummary: 'olivares',
      },
      /^Searched the web for olivares/,
    ],
    [
      {
        toolName: 'mcp__t3__search',
        toolKind: 'mcp',
        toolServer: 't3',
        toolServerTool: 'search',
      },
      /^search · t3/,
    ],
    [
      {
        toolName: 'Skill',
        toolKind: 'skill',
        toolInput: { skill: 'pdf' },
      },
      /^Used the pdf skill/,
    ],
    [
      {
        toolName: 'TodoWrite',
        toolKind: 'tasks',
        taskChange: {
          added: [],
          started: [],
          done: ['b'],
          list: [
            { content: 'a', status: 'completed', activeForm: '' },
            { content: 'b', status: 'completed', activeForm: '' },
            { content: 'c', status: 'pending', activeForm: '' },
          ],
        },
      },
      /^Updated the task list.*2 of 3 done/,
    ],
    [{ toolName: 'ToolSearch', toolKind: 'other' }, /^Tool search/],
  ] as const)(
    '%o reads %s, its wire name only on hover',
    async (fields, words) => {
      const user = userEvent.setup()
      work([call('x1', fields as Partial<ConversationItem>)])
      await openWork(user)
      const summary = row('x1').querySelector('summary')!
      expect(summary.textContent).toMatch(words)
      expect(
        summary.querySelector(`[title="${fields.toolName}"]`),
      ).not.toBeNull()
      if (fields.toolName.includes('__'))
        expect(summary.textContent).not.toContain(fields.toolName)
    },
  )

  it('names a subagent by its description and type', async () => {
    const user = userEvent.setup()
    work([
      call('a1', {
        toolName: 'Agent',
        toolKind: 'agent',
        toolInput: {
          description: 'Count entries',
          subagent_type: 'Explore',
          prompt: 'x',
        },
        toolArgsSummary: 'Count entries',
      }),
    ])
    await openWork(user)
    const agent = screen.getByTestId('conversation-agent')
    expect(agent.querySelector('summary')).toHaveTextContent(
      /Count entries.*Explore/,
    )
  })

  it('keeps an unknown record as a quiet row that opens to its raw content', async () => {
    const user = userEvent.setup()
    work([
      {
        kind: 'unknown',
        id: 'u1',
        summary: 'mystery frame',
        raw: ['{"type":"mystery_frame"}'],
      },
    ])
    const fold = await openWork(user)
    expect(fold.querySelector('summary')).toHaveTextContent('1 other record')
    const opened = await open(user, 'u1')
    expect(opened.querySelector('summary')).toHaveTextContent('mystery frame')
    expect(within(opened).getByTestId('call-raw').textContent).toBe(
      '{"type":"mystery_frame"}',
    )
  })
})

describe('row 5: the task list where it changes', () => {
  const list = [
    { content: 'Plan', status: 'completed', activeForm: 'Planning' },
    { content: 'Build', status: 'in_progress', activeForm: 'Building' },
    { content: 'Ship', status: 'pending', activeForm: 'Shipping' },
  ]

  it('shows the list with what changed marked', async () => {
    const user = userEvent.setup()
    work([
      call('t1', {
        toolName: 'TodoWrite',
        toolKind: 'tasks',
        taskChange: {
          added: ['Ship'],
          started: ['Build'],
          done: ['Plan'],
          list,
        },
      }),
    ])
    await openWork(user)
    const opened = await open(user, 't1')
    const items = within(opened).getAllByRole('listitem')
    expect(items.map((el) => el.textContent)).toEqual([
      'PlanDone',
      'BuildingStarted',
      'ShipAdded',
    ])
  })

  it('keeps the current list one click away while the turn runs: «Tasks 1/3»', async () => {
    const user = userEvent.setup()
    render(
      <TurnTasks
        items={[
          call('t1', {
            toolName: 'TodoWrite',
            toolKind: 'tasks',
            taskChange: { added: [], started: [], done: [], list },
          }),
        ]}
      />,
      { wrapper: Providers },
    )
    const peek = screen.getByRole('button', { name: 'Tasks 1/3' })
    expect(peek).toHaveAttribute('aria-expanded', 'false')
    await user.click(peek)
    expect(peek).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByText('Building')).toBeVisible()
  })
})

describe('row 6: background work and waits', () => {
  it('a background command runs with its clock, then says how it ended, in the same row', async () => {
    const user = userEvent.setup()
    vi.useFakeTimers({ shouldAdvanceTime: true, now: Date.parse(AT) + 65_000 })
    try {
      const bg = call('b1', {
        toolKind: 'command',
        toolCommand: 'sleep 100',
        toolBackground: true,
        toolStatus: 'running',
        toolResultSummary: undefined,
      })
      const nested = { byCall: new Map(), place: new Map() }
      const props = {
        nested,
        runRef: 'run_1',
        driver: 'claude',
        live: true,
        running: [],
        canInterrupt: false,
      }
      const { rerender } = render(<WorkRow items={[bg]} {...props} />, {
        wrapper: Providers,
      })
      await openWork(user)
      expect(row('b1').querySelector('summary')).toHaveTextContent(
        /In the background · 1m 5s/,
      )
      rerender(
        <WorkRow
          items={[
            {
              ...bg,
              toolStatus: 'completed',
              toolResultText: 'slept',
              toolEndAt: '2026-11-16T14:21:40Z',
            },
          ]}
          {...props}
        />,
      )
      expect(row('b1').querySelector('summary')).toHaveTextContent(/Completed/)
      const opened = await open(user, 'b1')
      expect(within(opened).getByTestId('call-result')).toHaveTextContent(
        'slept',
      )
    } finally {
      vi.useRealTimers()
    }
  })

  it('a wake-up counts down to its time', async () => {
    const user = userEvent.setup()
    vi.useFakeTimers({ shouldAdvanceTime: true, now: Date.parse(AT) })
    try {
      work(
        [
          call('w1', {
            toolName: 'ScheduleWakeup',
            toolKind: 'wait',
            waitKind: 'wakeup',
            waitUntil: '2026-11-16T14:24:00Z',
            toolResultSummary: undefined,
          }),
        ],
        { live: true },
      )
      await openWork(user)
      expect(row('w1').querySelector('summary')).toHaveTextContent(
        /Wakes at .* · in 4m/,
      )
    } finally {
      vi.useRealTimers()
    }
  })

  it('an approval wait says how long it has waited and points to the request', async () => {
    const user = userEvent.setup()
    vi.useFakeTimers({ shouldAdvanceTime: true, now: Date.parse(AT) + 60_000 })
    try {
      work(
        [
          call('p1', {
            toolName: 'Bash',
            toolKind: 'command',
            waitKind: 'approval',
            toolResultSummary: undefined,
          }),
        ],
        { live: true },
      )
      await openWork(user)
      expect(row('p1').querySelector('summary')).toHaveTextContent(
        /Waiting for your approval · 1m/,
      )
      const opened = await open(user, 'p1')
      expect(
        within(opened).getByRole('button', { name: 'Go to the request' }),
      ).toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })

  it('a monitor says it watches, then how it ended', async () => {
    const user = userEvent.setup()
    work([
      call('mo1', {
        toolName: 'Monitor',
        toolKind: 'wait',
        waitKind: 'monitor',
        toolStatus: 'stopped',
      }),
    ])
    await openWork(user)
    expect(row('mo1').querySelector('summary')).toHaveTextContent(
      /Watched.*Stopped/,
    )
  })
})

describe('an edit that is opened', () => {
  const lines = (n: number, word: string) =>
    Array.from({ length: n }, (_, i) => `${word} ${i}`)
  const removed = lines(20, 'old')
  const added = lines(30, 'new')
  const edit = (fields: Partial<ConversationItem> = {}) =>
    call('e1', {
      toolName: 'Edit',
      toolKind: 'edit',
      toolPath: 'src/a.ts',
      toolArgsSummary: 'src/a.ts',
      toolInput: {
        file_path: 'src/a.ts',
        old_string: removed.join('\n'),
        new_string: added.join('\n'),
      },
      toolDiff: {
        added: 30,
        removed: 20,
        lines: removed.slice(0, 6).map((line) => `-${line}`),
      },
      raw: [
        JSON.stringify({
          type: 'user',
          tool_use_result: {
            structuredPatch: [
              {
                oldStart: 8,
                newStart: 8,
                lines: [
                  ...removed.map((line) => `-${line}`),
                  ...added.map((line) => `+${line}`),
                ],
              },
            ],
          },
        }),
      ],
      ...fields,
    })

  it('names its file with its counts over every line, numbered, and keeps what was sent one click away', async () => {
    const user = userEvent.setup()
    work([edit()])
    await openWork(user)
    expect(screen.getByTestId('conversation-diff').children).toHaveLength(6)
    const opened = await open(user, 'e1')
    // The excerpt gives its place to the whole of it.
    expect(screen.queryByTestId('conversation-diff')).toBeNull()
    const sent = within(opened).getByTestId('call-input')
    expect(sent).toHaveTextContent('a.ts')
    expect(sent).toHaveTextContent('+30')
    expect(sent).toHaveTextContent('−20')
    const diff = within(opened).getByTestId('call-diff')
    expect(diff.children).toHaveLength(40)
    await user.click(
      within(opened).getByRole('button', { name: 'Show all · 50 lines' }),
    )
    expect(diff.children).toHaveLength(50)
    const numbers = [...diff.querySelectorAll('[data-line]')].map((el) =>
      el.getAttribute('data-line'),
    )
    expect([numbers[0], numbers[19], numbers[20], numbers[49]]).toEqual([
      '8',
      '27',
      '8',
      '37',
    ])
    await user.click(within(opened).getByRole('button', { name: 'Raw' }))
    expect(within(opened).getByTestId('call-raw')).toHaveTextContent(
      'old_string',
    )
  })

  it('says what a failed one was sent, never its lines as if it had changed them', async () => {
    const user = userEvent.setup()
    work([edit({ toolFailed: true })])
    await openWork(user)
    const opened = await open(user, 'e1')
    expect(within(opened).queryByTestId('call-diff')).toBeNull()
    expect(within(opened).getByTestId('call-input')).toHaveTextContent(
      'old_string',
    )
  })
})

describe('the call at work', () => {
  const command = (fields: Partial<ConversationItem>) =>
    call('c9', {
      toolKind: 'command',
      toolCommand: 'make test',
      toolStatus: 'running',
      toolResultSummary: undefined,
      ...fields,
    })
  function active(item: ConversationItem) {
    const part = threadParts([item]).find((p) => p.kind === 'work')
    if (part?.kind !== 'work') throw new Error('no work row')
    return render(
      <WorkRow
        items={part.items}
        nested={part.nested}
        runRef="run_1"
        driver="opencode"
        live
        active
        running={[item]}
        canInterrupt={false}
      />,
      { wrapper: Providers },
    )
  }

  it('shows its last lines in a well, with a cursor that stands still', () => {
    active(
      command({
        toolResultText: Array.from({ length: 9 }, (_, i) => `ok ${i}`).join(
          '\n',
        ),
      }),
    )
    const well = screen.getByTestId('live-output')
    expect(well).toHaveAttribute('data-slot', 'well')
    expect(well.textContent).toBe('ok 3\nok 4\nok 5\nok 6\nok 7\nok 8')
    const cursor = well.querySelector('[data-slot="cursor"]')!
    expect(cursor).toHaveAttribute('aria-hidden')
    expect(cursor.className).not.toMatch(/animate|blink|pulse/)
    // The thread is a log: what arrives is not read out line by line.
    expect(well.closest('[aria-live="off"]')).not.toBeNull()
  })

  it('draws no empty well for a tool that sends nothing until it ends', () => {
    active(command({}))
    expect(screen.queryByTestId('live-output')).toBeNull()
  })
})

describe('row 7: a subagent opens to its own view', () => {
  const agentCall = () =>
    call('a1', {
      toolName: 'Agent',
      toolKind: 'agent',
      toolId: 'toolu_agent_1',
      toolInput: {
        description: 'Count entries',
        subagent_type: 'Explore',
        prompt: 'x',
      },
      toolArgsSummary: 'Count entries',
    })

  it("opens the agent's own tab from its Agent row where the page holds the panel", async () => {
    const user = userEvent.setup()
    const opened: string[] = []
    const parts = threadParts([agentCall()])
    const part = parts.find((p) => p.kind === 'work')
    if (part?.kind !== 'work') throw new Error('no work row')
    render(
      <OpenAgentContext.Provider value={(id) => opened.push(id)}>
        <WorkRow
          items={part.items}
          nested={part.nested}
          runRef="run_1"
          driver="claude"
          live={false}
          running={[]}
          canInterrupt={false}
        />
      </OpenAgentContext.Provider>,
      { wrapper: Providers },
    )
    await openWork(user)
    const agent = screen.getByTestId('conversation-agent')
    // The line itself opens it; the arrow beside it unfolds what it did here.
    await user.click(within(agent).getByTitle('Open agent'))
    expect(opened).toEqual(['toolu_agent_1'])
    const steps = within(agent).getByRole('button', {
      name: 'Steps of Count entries · Explore',
    })
    expect(steps).toHaveAttribute('aria-expanded', 'false')
    await user.click(steps)
    expect(steps).toHaveAttribute('aria-expanded', 'true')
    expect(opened).toHaveLength(1)
  })

  it('says its model, what it does now and for how long while it works', () => {
    vi.useFakeTimers({ now: Date.parse(AT) + 65_000 })
    try {
      const agent = { ...agentCall(), toolResultSummary: undefined }
      const step = call('s1', {
        toolKind: 'command',
        toolCommand: 'make test',
        toolArgsSummary: 'make test',
        parentToolId: 'toolu_agent_1',
        toolResultSummary: undefined,
        at: AT,
      })
      const said: ConversationItem = {
        kind: 'assistant',
        id: 'w1',
        summary: 'Looking',
        text: 'Looking at the tests.',
        model: 'claude-haiku-5-5',
        parentToolId: 'toolu_agent_1',
        raw: ['{}'],
      }
      work([{ ...agent, at: AT }, said, step], {
        live: true,
      })
      const row = screen.getByTestId('conversation-agent')
      expect(row).toHaveTextContent('Count entries · Explore')
      expect(row).toHaveTextContent('Claude Haiku 5.5')
      expect(row.querySelector('[data-slot="agent-now"]')).toHaveTextContent(
        /^Running make test$/,
      )
      expect(row).toHaveTextContent(/Working · 1m/)
    } finally {
      vi.useRealTimers()
    }
  })

  it('says what came of it and how long it took once it answered', () => {
    work([
      {
        ...agentCall(),
        at: AT,
        toolEndAt: new Date(Date.parse(AT) + 42_000).toISOString(),
        toolResultSummary: 'There are 4 entries.',
      },
    ])
    const row = screen.getByTestId('conversation-agent')
    expect(row.querySelector('[data-slot="agent-now"]')).toHaveTextContent(
      'There are 4 entries.',
    )
    expect(row).toHaveTextContent('42s')
    // No model reported, none drawn.
    expect(row).not.toHaveTextContent(/Claude/)
  })

  // The line opens the agent's page; Show in inspector shows the call itself under Details
  // and leaves the person in the conversation.
  it('shows a subagent’s call in the inspector without leaving the conversation', async () => {
    const user = userEvent.setup()
    const opened: string[] = []
    const inspected: string[] = []
    const parts = threadParts([agentCall()])
    const part = parts.find((p) => p.kind === 'work')
    if (part?.kind !== 'work') throw new Error('no work row')
    render(
      <OpenAgentContext.Provider value={(id) => opened.push(id)}>
        <WorkRow
          items={part.items}
          nested={part.nested}
          runRef="run_1"
          driver="claude"
          live={false}
          running={[]}
          canInterrupt={false}
          onInspect={(item) => inspected.push(item.id)}
        />
      </OpenAgentContext.Provider>,
      { wrapper: Providers },
    )
    await openWork(user)
    const agent = screen.getByTestId('conversation-agent')
    await user.click(within(agent).getByRole('button', { name: /^Steps of/ }))
    await user.click(
      within(agent).getByRole('button', { name: 'Show in inspector' }),
    )
    expect(inspected).toEqual(['a1'])
    expect(opened).toEqual([])
  })

  it('only unfolds in place where no panel is held', async () => {
    const user = userEvent.setup()
    work([agentCall()])
    await openWork(user)
    const agent = screen.getByTestId('conversation-agent')
    await user.click(agent.querySelector('summary')!)
    expect(within(agent).queryByTitle('Open agent')).toBeNull()
    expect(agent).toHaveAttribute('open')
  })
})

describe('row 8: a turn reads, and what a person opened stays open', () => {
  const result: ConversationItem = {
    kind: 'result',
    id: 'r1',
    summary: '',
    durationMs: 43_000,
    inputTokens: 1200,
    outputTokens: 300,
    at: AT,
    raw: ['{}'],
  }
  const calls = [
    thought('th1'),
    call('c1', { toolKind: 'command', toolCommand: 'make test' }),
    call('c2', { toolKind: 'command', toolCommand: 'make lint' }),
  ]

  function turn() {
    const parts = threadParts([...calls, result])
    expect(parts.map((p) => p.kind)).toEqual(['work', 'turn'])
    const [part, end] = parts
    if (part?.kind !== 'work' || end?.kind !== 'turn') throw new Error('turn')
    return render(
      <>
        <WorkRow
          items={part.items}
          nested={part.nested}
          turn={part.turn}
          runRef="run_1"
          driver="claude"
          live={false}
          running={[]}
          canInterrupt={false}
        />
        <TurnRow
          item={end.item}
          timed={end.timed}
          modelName={(id) => id}
          tellsCost={false}
        />
      </>,
      { wrapper: Providers },
    )
  }
  const fold = () =>
    screen.getByTestId('conversation-work') as HTMLDetailsElement

  it('says how long it worked and what it did on one quiet line, with no frame and no fill', () => {
    turn()
    const line = fold().querySelector('summary')!
    expect(line).toHaveTextContent(/^Worked for 43s · Ran 2 commands$/)
    expect(fold().open).toBe(false)
    for (const el of [line, fold(), fold().querySelector('summary + div')!])
      for (const heavy of ['border', 'bg-surface', 'bg-muted', 'rounded-card'])
        expect(el.className.split(/\s+/)).not.toContain(heavy)
  })

  it('tells the end of a turn no reply tells in words, its time once, and the rest one click away', async () => {
    const user = userEvent.setup()
    turn()
    const end = document.querySelector('[data-kind="result"]') as HTMLElement
    const button = end.querySelector(':scope > button')!
    // Never a lone time with a chevron on a row of its own.
    expect(button).toHaveTextContent(/^Answered ·/)
    expect(button.querySelector('svg')).toBeNull()
    expect(within(end).getByText('1,200 in · 300 out')).not.toBeVisible()
    await user.click(button)
    expect(within(end).getByText('1,200 in · 300 out')).toBeVisible()
  })

  it('hides «Expand all» / «Collapse all» for fewer than 4 steps and shows them for 4 or more', async () => {
    const user = userEvent.setup()
    turn()
    await user.click(fold().querySelector('summary')!)
    expect(screen.queryByRole('button', { name: 'Expand all' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Collapse all' })).toBeNull()
    cleanup()
    window.sessionStorage.clear()
    forgetOpenRowsForTests()
    work([
      thought('th1'),
      call('c1', { toolKind: 'command', toolCommand: 'go test ./...' }),
      call('c2', { toolKind: 'read', toolPath: 'cmd/main.go' }),
      call('c3', { toolKind: 'command', toolCommand: 'git status' }),
    ])
    await user.click(fold().querySelector('summary')!)
    await user.click(screen.getByRole('button', { name: 'Expand all' }))
    for (const id of ['th1', 'c1', 'c2', 'c3']) expect(row(id).open).toBe(true)
    await user.click(screen.getByRole('button', { name: 'Collapse all' }))
    for (const id of ['th1', 'c1', 'c2', 'c3']) expect(row(id).open).toBe(false)
    expect(isRowOpen(SCOPE, 'work-th1')).toBe(false)
  })

  it('opens again after a reload what the person opened', async () => {
    const user = userEvent.setup()
    turn()
    await user.click(fold().querySelector('summary')!)
    await open(user, 'c2')
    cleanup()
    forgetOpenRowsForTests()
    turn()
    expect(fold().open).toBe(true)
    expect(row('c2').open).toBe(true)
    expect(row('c1').open).toBe(false)
  })
})

// The work of a turn that still works is followed as it happens, and folds by itself.
describe('the work of a turn that works', () => {
  const steps = [
    thought('th1'),
    ...Array.from({ length: 8 }, (_, i) =>
      call(`c${i}`, { toolKind: 'command', toolCommand: `step ${i}` }),
    ),
  ]
  const live = (
    items: ConversationItem[],
    over: Partial<Parameters<typeof WorkRow>[0]> = {},
  ) => {
    const part = threadParts(items).find((p) => p.kind === 'work')
    if (part?.kind !== 'work') throw new Error('no work row')
    return (
      <WorkRow
        items={part.items}
        nested={part.nested}
        runRef="run_1"
        driver="claude"
        live
        active
        running={[]}
        canInterrupt={false}
        {...over}
      />
    )
  }
  const fold = () =>
    screen.getByTestId('conversation-work') as HTMLDetailsElement

  it('shows its newest steps by itself, the earlier ones one click away, and folds once it is over', async () => {
    const user = userEvent.setup()
    const view = render(live(steps), { wrapper: Providers })
    expect(fold().open).toBe(true)
    expect(fold().querySelectorAll('details')).toHaveLength(6)
    expect(row('c7')).toBeInTheDocument()
    expect(row('c0')).toBeNull()
    await user.click(screen.getByRole('button', { name: '3 earlier steps' }))
    expect(fold().querySelectorAll('details')).toHaveLength(9)
    // Put away by the person, it stays away while the turn goes on.
    await user.click(fold().querySelector('summary')!)
    expect(fold().open).toBe(false)
    view.rerender(live([...steps, call('c8', { toolCommand: 'step 8' })]))
    expect(fold().open).toBe(false)
    cleanup()
    const again = render(live(steps), { wrapper: Providers })
    expect(fold().open).toBe(true)
    again.rerender(live(steps, { active: false }))
    expect(fold().open).toBe(false)
  })

  it('shows the reasoning as it arrives, its newest words at the foot, without a click', () => {
    const thinking = thought('th2', {
      thinkingLive: true,
      durationMs: undefined,
      thinkingText: 'I check the folder first.',
    })
    const view = render(live([thinking]), { wrapper: Providers })
    expect(fold().querySelector('summary')).toHaveTextContent(/^Thinking…/)
    expect(screen.getByTestId('thought-live')).toHaveTextContent(
      'I check the folder first.',
    )
    expect(screen.getByTestId('thought-live')).toHaveClass('flex-col-reverse')
    const more = `${'reasoning '.repeat(200)}and the end`
    view.rerender(live([{ ...thinking, thinkingText: more }]))
    expect(screen.getByTestId('thought-live')).toHaveTextContent(/and the end$/)
  })

  it('names the one command that runs, over the steps before it', () => {
    const running = call('c9', {
      toolKind: 'command',
      toolCommand: 'ls -altrh',
      toolResultSummary: undefined,
      toolResultText: undefined,
      toolStatus: 'running',
      at: undefined,
    })
    render(live([steps[0]!, running], { running: [running] }), {
      wrapper: Providers,
    })
    expect(screen.getByTestId('conversation-live')).toHaveTextContent(
      /^Running ls -altrh$/,
    )
    // Said once: the line is the step that runs, the rows are those before it.
    expect(row('th1')).toBeInTheDocument()
    expect(row('c9')).toBeNull()
  })
})

describe('row 10: keyboard and width', () => {
  it('opens a call and a thought from the keyboard', async () => {
    const user = userEvent.setup()
    work([
      thought('th1'),
      call('c1', {
        toolKind: 'command',
        toolCommand: 'make',
        toolResultText: 'done',
      }),
    ])
    const fold = screen.getByTestId('conversation-work') as HTMLDetailsElement
    fold.querySelector('summary')!.focus()
    await user.keyboard('{Enter}')
    expect(fold.open).toBe(true)
    // The open fold's own controls come first in the tab order; the thought follows them.
    const thoughtRow = row('th1').querySelector('summary')
    for (let i = 0; i < 6 && document.activeElement !== thoughtRow; i++)
      await user.tab()
    expect(document.activeElement).toBe(thoughtRow)
    await user.keyboard('{Enter}')
    expect(row('th1').open).toBe(true)
  })

  it('wraps or scrolls long lines inside their block, never the page', async () => {
    const user = userEvent.setup()
    work([
      call('c1', {
        toolKind: 'command',
        toolCommand: 'x'.repeat(500),
        toolInput: { command: 'x'.repeat(500) },
        toolResultText: 'y'.repeat(2000),
      }),
    ])
    await openWork(user)
    const opened = await open(user, 'c1')
    const result = within(opened).getByTestId('call-result')
    expect(result.className).toContain('overflow-auto')
    expect(result.className).toContain('max-w-full')
    expect(
      opened.querySelector('[data-slot="tool-command"]')!.className,
    ).toContain('[overflow-wrap:anywhere]')
  })
})

describe('enhanced tool, JSON result, paged truncation, and subagent inspection', () => {
  it('shows live running status and failure exit code right on the tool row', async () => {
    const user = userEvent.setup()
    vi.useFakeTimers({ shouldAdvanceTime: true, now: Date.parse(AT) + 5_000 })
    try {
      work(
        [
          call('run1', {
            toolKind: 'command',
            toolCommand: 'cargo test',
            toolStatus: 'running',
            toolResultText: undefined,
            toolResultSummary: undefined,
          }),
          call('fail1', {
            toolKind: 'command',
            toolCommand: 'npm test',
            toolFailed: true,
            toolExitCode: 2,
          }),
        ],
        { live: true },
      )
      await openWork(user)
      const runSummary = row('run1').querySelector('summary')!
      expect(runSummary.querySelector('[data-shape="ring"]')).not.toBeNull()
      expect(runSummary).toHaveTextContent(/5s/)
      expect(row('fail1').querySelector('summary')).toHaveTextContent(
        /Exit code 2 · Failed/,
      )
    } finally {
      vi.useRealTimers()
    }
  })

  it('pretty-formats JSON tool results with a Raw toggle while keeping Copy exact', async () => {
    const user = userEvent.setup()
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })
    const rawJson = '{"ok":true,"items":[1,2]}'
    work([
      call('j1', {
        toolKind: 'mcp',
        toolName: 'mcp__srv__check',
        toolServer: 'srv',
        toolServerTool: 'check',
        toolInput: { id: 1 },
        toolResultText: rawJson,
      }),
    ])
    await openWork(user)
    const opened = await open(user, 'j1')
    expect(within(opened).getByTestId('call-result').textContent).toBe(
      JSON.stringify({ ok: true, items: [1, 2] }, null, 2),
    )
    const toggle = within(opened).getByRole('button', { name: 'Raw result' })
    expect(toggle).toHaveAttribute('aria-pressed', 'false')
    await user.click(toggle)
    expect(within(opened).getByTestId('call-result').textContent).toBe(rawJson)
    await user.click(
      within(opened).getByRole('button', { name: 'Copy the result' }),
    )
    expect(writeText).toHaveBeenCalledWith(rawJson)
  })

  it('offers «Show less» after expanding a long output and truncates paged reads past 40 lines', async () => {
    const user = userEvent.setup()
    const longLines = Array.from({ length: 50 }, (_, i) => `row ${i + 1}`)
    vi.spyOn(agentOpsApi, 'activityCall').mockResolvedValue({
      tool_use_id: 'toolu_p1',
      name: 'Bash',
      input: { command: 'seq 50' },
      state: 'completed',
      result: { text: longLines.join('\n'), offset: 0, total: 350 },
    })
    work([call('p1', { toolKind: 'command', toolCommand: 'seq 50' })])
    await openWork(user)
    const opened = await open(user, 'p1')
    await within(opened).findByRole('button', { name: 'Show all · 50 lines' })
    expect(
      within(opened).getByTestId('call-result').textContent!.split('\n'),
    ).toHaveLength(40)
    await user.click(
      within(opened).getByRole('button', { name: 'Show all · 50 lines' }),
    )
    expect(
      within(opened).getByTestId('call-result').textContent!.split('\n'),
    ).toHaveLength(50)
    await user.click(within(opened).getByRole('button', { name: 'Show less' }))
    expect(
      within(opened).getByTestId('call-result').textContent!.split('\n'),
    ).toHaveLength(40)
  })

  it('shows how many tools a subagent used on its line, and its own calls under it', async () => {
    const user = userEvent.setup()
    const agent = call('a1', {
      toolName: 'Agent',
      toolKind: 'agent',
      toolId: 'toolu_agent_1',
      toolInput: { description: 'Audit module', subagent_type: 'Explore' },
      toolArgsSummary: 'Audit module',
    })
    const c1 = call('sub1', {
      toolCommand: 'ls',
      parentToolId: 'toolu_agent_1',
    })
    const c2 = call('sub2', {
      toolCommand: 'pwd',
      parentToolId: 'toolu_agent_1',
    })
    const parts = threadParts([agent, c1, c2])
    const part = parts.find((p) => p.kind === 'work')
    if (part?.kind !== 'work') throw new Error('no work row')
    render(
      <OpenAgentContext.Provider value={vi.fn()}>
        <WorkRow
          items={part.items}
          nested={part.nested}
          runRef="run_1"
          driver="claude"
          live={false}
          running={[]}
          canInterrupt={false}
        />
      </OpenAgentContext.Provider>,
      { wrapper: Providers },
    )
    await openWork(user)
    const agentEl = screen.getByTestId('conversation-agent')
    expect(within(agentEl).getByTitle('Open agent')).toHaveTextContent(
      '2 tools',
    )
    expect(within(agentEl).queryAllByTestId('conversation-item')).toEqual([])
    await user.click(within(agentEl).getByRole('button', { name: /^Steps of/ }))
    expect(within(agentEl).getAllByTestId('conversation-item')).toHaveLength(2)
  })
})
