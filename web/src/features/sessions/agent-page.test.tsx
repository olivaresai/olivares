// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// An agent's page, from the session down to the third level and back, over the engine's own
// answers: the activity read for the agents, and each agent's stream for its conversation.
import userEvent from '@testing-library/user-event'
import axe from 'axe-core'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type {
  ActivityAgentDTO,
  RunActivityDTO,
  RunDTO,
} from '@/lib/api/sessions/types'
import i18n from '@/lib/i18n'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import {
  act,
  cleanup,
  renderIntel,
  screen,
  testUserPrincipal,
  waitFor,
  within,
} from '@/test/intel'
import { AgentPage, useOpenedAgent } from './agent-page'
import { OpenAgentContext } from './open-agent'
import { SessionActivity } from './session-activity'
import './i18n'

const RUN = {
  run_ref: 'run_tree',
  state: 'running',
  transport: 'stream-json',
  provider_driver: 'claude',
  reads_conversation: true,
  reads_agent_transcripts: true,
} as unknown as RunDTO

const AGENTS: ActivityAgentDTO[] = [
  {
    tool_use_id: 'toolu_A',
    agent_id: 'aA',
    description: 'Plan the work',
    state: 'running',
  },
  {
    tool_use_id: 'toolu_B',
    agent_id: 'aB',
    parent_id: 'aA',
    description: 'Read the code',
    state: 'running',
  },
  {
    tool_use_id: 'toolu_C',
    agent_id: 'aC',
    parent_id: 'aB',
    description: 'Count the files',
    state: 'running',
  },
]

const sse = (event: string, data: unknown) =>
  `event: ${event}\ndata: ${JSON.stringify(data)}\n\n`
const record = (index: number, type: 'user' | 'assistant', content: unknown) =>
  sse('line', {
    index,
    next: index + 1,
    line: JSON.stringify({
      type,
      uuid: `${type}-${index}`,
      timestamp: `2026-12-01T10:00:0${index}.000Z`,
      // Claude Code names each message; two with no name would read as one.
      message: {
        ...(type === 'assistant' ? { id: `msg_${index}` } : {}),
        role: type,
        content,
      },
    }),
  })
const says = (index: number, words: string) =>
  record(index, 'assistant', [{ type: 'text', text: words }])

let agents = AGENTS
let activity: Partial<RunActivityDTO> = {}
let streams: Record<string, ReadableStreamDefaultController<Uint8Array>> = {}
let signals: Record<string, AbortSignal> = {}
let refuse: number | undefined
const bytes = new TextEncoder()

const write = (agent: string, ...events: string[]) =>
  act(async () => {
    streams[agent]!.enqueue(bytes.encode(events.join('')))
    await Promise.resolve()
  })

/** Where the work surface mounts the page: over the list of agents, by one address. */
function Surface({ run, start }: { run: RunDTO; start?: string }) {
  const [open, setOpen] = useState(start)
  const opened = useOpenedAgent(run, open)
  return (
    <OpenAgentContext.Provider value={setOpen}>
      {opened?.agent ? (
        <AgentPage
          key={opened.agent.tool_use_id}
          run={run}
          agents={opened.agents}
          agent={opened.agent}
          onOpen={setOpen}
        />
      ) : (
        <SessionActivity run={run} onOpenAgent={setOpen} />
      )}
    </OpenAgentContext.Provider>
  )
}

function show(start?: string, over: Partial<RunDTO> = {}) {
  return renderIntel(<Surface run={{ ...RUN, ...over }} start={start} />, {
    auth: { activeTenant: 't1', principal: testUserPrincipal('alice', 1) },
  })
}

const heading = (name: RegExp) => screen.findByRole('heading', { name })

beforeEach(async () => {
  await i18n.changeLanguage('en')
  agents = AGENTS
  activity = {}
  streams = {}
  signals = {}
  refuse = undefined
  useSessionStore.setState({
    csrfToken: 'csrf-test',
    sessionId: 's1',
    expiresAt: '2099-01-01T00:00:00Z',
  })
  useTenantStore.setState({ activeTenant: 't1' })
  vi.stubGlobal(
    'fetch',
    vi.fn((input: string | URL | Request, init?: RequestInit) => {
      const url = new URL(
        input instanceof Request ? input.url : String(input),
        'http://console',
      )
      const json = (body: unknown, status = 200) =>
        Promise.resolve(
          new Response(JSON.stringify(body), {
            status,
            headers: { 'Content-Type': 'application/json' },
          }),
        )
      const stream = /\/activity\/agents\/([^/]+)\/stream$/.exec(url.pathname)
      if (stream) {
        const id = decodeURIComponent(stream[1]!)
        signals[id] = init!.signal!
        if (refuse) return json({ error: { code: 'x', message: 'x' } }, refuse)
        return Promise.resolve(
          new Response(
            new ReadableStream<Uint8Array>({
              start: (controller) => {
                streams[id] = controller
              },
            }),
          ),
        )
      }
      if (url.pathname.endsWith('/activity'))
        return json({
          driver: 'claude',
          transcript: 'read',
          context_tokens: 0,
          compactions: [],
          agents,
          tasks: [],
          files: [],
          todos: [],
          skills: [],
          mcp_servers: [],
          ...activity,
        })
      return json({ error: { code: 'not_found', message: 'not found' } }, 404)
    }),
  )
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  useSessionStore.setState({
    csrfToken: null,
    sessionId: null,
    expiresAt: null,
  })
})

describe('an agent’s page', () => {
  it('shows what the agent writes as the session’s own conversation, as it writes it', async () => {
    show('toolu_C')
    const talk = await screen.findByTestId('agent-conversation')
    await waitFor(() => expect(streams.aC).toBeDefined())
    await write(
      'aC',
      record(0, 'user', 'Count the files under src'),
      record(1, 'assistant', [
        {
          type: 'tool_use',
          id: 'toolu_ls',
          name: 'Bash',
          input: { command: 'ls src' },
        },
      ]),
      record(2, 'user', [
        { type: 'tool_result', tool_use_id: 'toolu_ls', content: 'a.go\nb.go' },
      ]),
      says(3, 'Counting **both** folders'),
    )
    // The same rows: what it was asked in the tile, its call as work, its words as Markdown.
    const asked = await within(talk).findByText('Count the files under src')
    expect(asked.closest('[data-kind="operator"]')).toHaveClass('bg-tile')
    expect(within(talk).getByText('both').tagName).toBe('STRONG')
    expect(talk).toHaveTextContent('ls src')
    // Another line, with nothing read again.
    await write('aC', says(4, 'Found 12 files'))
    expect(await within(talk).findByText('Found 12 files')).toBeInTheDocument()
    // Nobody writes to an agent: no message box, no fork, no quote.
    expect(screen.queryByRole('textbox')).toBeNull()
    expect(screen.queryByRole('button', { name: /fork/i })).toBeNull()
  })

  it('is walked down three levels and back, and each page left closes its stream', async () => {
    const user = userEvent.setup()
    show('toolu_A')
    const spawn = (index: number, id: string, description: string) =>
      record(index, 'assistant', [
        { type: 'tool_use', id, name: 'Agent', input: { description } },
      ])
    await waitFor(() => expect(streams.aA).toBeDefined())
    await write('aA', spawn(0, 'toolu_B', 'Read the code'))
    await user.click(
      await screen.findByRole('button', { name: /^Read the code/ }),
    )
    await heading(/Read the code/)
    expect(signals.aA!.aborted).toBe(true)
    await waitFor(() => expect(streams.aB).toBeDefined())
    await write('aB', spawn(0, 'toolu_C', 'Count the files'))
    await user.click(
      await screen.findByRole('button', { name: /^Count the files/ }),
    )
    await heading(/Count the files/)
    expect(signals.aB!.aborted).toBe(true)
    const way = screen.getByRole('navigation', { name: 'Where this agent is' })
    expect(
      within(way)
        .getAllByRole('listitem')
        .map((step) => step.textContent),
    ).toEqual(['Session', 'Plan the work', 'Read the code', 'Count the files'])
    expect(within(way).getAllByRole('listitem').at(-1)).toHaveAttribute(
      'aria-current',
      'page',
    )
    // One agent at a time by the arrow, or any step of the way at once.
    await user.click(
      screen.getByRole('button', { name: 'Back to Read the code' }),
    )
    await heading(/Read the code/)
    await user.click(screen.getByRole('button', { name: 'Session' }))
    expect(await screen.findByTestId('activity-agents')).toBeInTheDocument()
    expect(screen.queryByTestId('agent-view')).toBeNull()
  })

  it('takes the keyboard with the person, down and back', async () => {
    const user = userEvent.setup()
    show()
    const item = await screen.findByRole('treeitem', {
      name: /^Count the files/,
    })
    item.focus()
    await user.keyboard('{Enter}')
    expect(await heading(/Count the files/)).toHaveFocus()
    // Shift+Tab walks back up the way: Enter opens a step.
    await user.tab({ shift: true })
    expect(screen.getByRole('button', { name: 'Read the code' })).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(await heading(/Read the code/)).toHaveFocus()
    await user.tab({ shift: true })
    await user.keyboard(' ')
    expect(await heading(/Plan the work/)).toHaveFocus()
    // The arrow, before the way, returns to the session.
    await user.tab({ shift: true })
    await user.tab({ shift: true })
    expect(
      screen.getByRole('button', { name: 'Back to the session' }),
    ).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(await screen.findByTestId('activity-agents')).toBeInTheDocument()
  })

  it('says a launched agent has not written yet, and its conversation comes by itself', async () => {
    agents = [{ ...AGENTS[0]!, awaiting_transcript: true }]
    show('toolu_A')
    expect(
      await screen.findByTestId('agent-awaiting-transcript'),
    ).toHaveTextContent(
      'The tool started this agent and has not written its conversation yet; it appears here once it does.',
    )
    await write('aA', says(0, 'Reading the plan'))
    expect(await screen.findByText('Reading the plan')).toBeInTheDocument()
    expect(screen.queryByTestId('agent-awaiting-transcript')).toBeNull()
  })

  // Another person's agent, one that never wrote, one the engine no longer holds: all are 404.
  it('says a conversation that is not here is not here, never as an error', async () => {
    refuse = 404
    show('toolu_A')
    expect(await screen.findByTestId('agent-not-here')).toHaveTextContent(
      'There is no conversation of this agent to read here.',
    )
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull()
  })

  // Which sessions' agents show a conversation is the engine's answer
  // (reads_agent_transcripts), not a tool's name; an engine that does not say it keeps Claude
  // Code only.
  it.each([
    ['a tool it reads', { provider_driver: 'acme' }, true],
    [
      'a tool it does not read',
      { provider_driver: 'codex', reads_agent_transcripts: false },
      false,
    ],
    ['Claude Code it does not read', { reads_agent_transcripts: false }, false],
    [
      'Claude Code, on an older engine',
      { reads_agent_transcripts: undefined },
      true,
    ],
    [
      'another tool, on an older engine',
      { provider_driver: 'acme', reads_agent_transcripts: undefined },
      false,
    ],
  ] as const)(
    'follows the agent’s conversation where the engine says so: %s',
    async (_what, over, reads) => {
      show('toolu_A', over as Partial<RunDTO>)
      await screen.findByTestId('agent-view')
      if (reads) {
        await waitFor(() => expect(signals.aA).toBeDefined())
        expect(screen.queryByTestId('agent-no-transcript')).toBeNull()
      } else {
        expect(screen.getByTestId('agent-no-transcript')).toBeInTheDocument()
        expect(signals.aA).toBeUndefined()
      }
    },
  )

  it('where the tool keeps no conversation per agent, says why and shows what is known', async () => {
    const user = userEvent.setup()
    agents = [
      {
        tool_use_id: 'call_1',
        agent_id: '019a-child',
        description: 'Summarize the logs',
        state: 'completed',
        summary: 'The logs show **two** restarts.',
        duration_ms: 5059,
        tool_uses: 3,
      },
      {
        tool_use_id: 'call_2',
        agent_id: '019a-grandchild',
        parent_id: '019a-child',
        description: 'Read one log',
        state: 'completed',
      },
    ]
    const { container } = show('call_1', {
      provider_driver: 'codex',
      reads_agent_transcripts: false,
    })
    const page = await screen.findByTestId('agent-view')
    expect(within(page).getByTestId('agent-no-transcript')).toHaveTextContent(
      'Codex keeps no conversation for each agent it spawns, so this agent shows its state and its result only.',
    )
    expect(within(page).getByTestId('agent-result')).toHaveTextContent(
      'The logs show two restarts.',
    )
    expect(page).toHaveTextContent('3 tool calls')
    expect(within(page).queryByRole('alert')).toBeNull()
    const results = await axe.run(container, {
      rules: { 'color-contrast': { enabled: false } },
    })
    expect(results.violations.map((v) => v.id)).toEqual([])
    await user.click(
      within(
        within(page).getByRole('tree', {
          name: 'Agents Summarize the logs spawned',
        }),
      ).getByRole('treeitem', { name: /^Read one log/ }),
    )
    await heading(/Read one log/)
  })

  it('believes the stream where it says the tool keeps none', async () => {
    show('toolu_A')
    await waitFor(() => expect(streams.aA).toBeDefined())
    await write(
      'aA',
      sse('meta', { transcript_supported: false }),
      sse('end', { type: 'end', next: 0, reason: 'transcript_unsupported' }),
    )
    await act(async () => streams.aA!.close())
    expect(await screen.findByTestId('agent-no-transcript')).toBeInTheDocument()
  })

  it('has no axe violation with a conversation in it', async () => {
    const { container } = show('toolu_C')
    await waitFor(() => expect(streams.aC).toBeDefined())
    await write('aC', record(0, 'user', 'Count them'), says(1, 'Counting'))
    await screen.findByText('Counting')
    const results = await axe.run(container, {
      rules: { 'color-contrast': { enabled: false } },
    })
    expect(results.violations.map((v) => v.id)).toEqual([])
  })

  it('an id that names no agent of the session leaves the session as it is', async () => {
    show('toolu_nobody')
    expect(await screen.findByTestId('activity-agents')).toBeInTheDocument()
    expect(screen.queryByTestId('agent-view')).toBeNull()
  })
})
