// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SAME ROWS FROM EVERY OFFICIAL TOOL. Each fixture is one turn in
// its tool's own wire: Claude Code's stream-json (the shapes of the recorded 2.1.309 fixture
// beside it, and of the 2.1.325 transcripts measured on 2026-11-16), Codex's app-server
// notifications (cmd/olivares/sessionview.go, cmd/olivares/cmd_session_codex_test.go,
// modules/sessions/driver_codex_activity.go) and the Agent Client Protocol that Gemini CLI,
// Cursor CLI, Grok Build and OpenCode speak (cmd/olivares/cmd_session_acp_test.go,
// modules/sessions/acp_*.go). Each folds into the same fields the conversation's rows open.
import { describe, expect, it } from 'vitest'
import claudeTurn from './fixtures/claude-2.1.325-conversation-opens.jsonl?raw'
import codexTurn from './fixtures/codex-app-server-opens.jsonl?raw'
import geminiTurn from './fixtures/acp-gemini-cli-0.62.0-opens.jsonl?raw'
import cursorTurn from './fixtures/acp-cursor-2026.10.22-opens.jsonl?raw'
import grokTurn from './fixtures/acp-grok-1.0.13-opens.jsonl?raw'
import openCodeTurn from './fixtures/acp-opencode-1.18.30-opens.jsonl?raw'
import {
  claudeToolKind,
  mapConversationFrames,
  type ConversationItem,
} from './conversation-frames'

const lines = (raw: string) => raw.split('\n').filter((l) => l.trim())

/** The turn's frames, a second apart, as the engine reads them. */
function fold(raw: string): ConversationItem[] {
  const all = lines(raw)
  const start = Date.parse('2026-11-16T14:00:00Z')
  return mapConversationFrames(
    all,
    all.map((_, i) => new Date(start + i * 1000).toISOString()),
    all.map((_, i) => i + 1),
  )
}

const tool = (items: ConversationItem[], id: string) => {
  const found = items.find((i) => i.kind === 'tool' && i.toolId === id)
  if (!found) throw new Error(`no call ${id}`)
  return found
}

describe('Claude Code: everything the agent did opens', () => {
  const items = fold(claudeTurn)

  it('shows each thought in order with the calls, and says what the tool gave of it', () => {
    const thoughts = items.filter((i) => i.kind === 'thought')
    expect(thoughts.map((t) => t.thinkingState)).toEqual([
      'summary',
      'redacted',
    ])
    expect(thoughts[0]!.thinkingText).toBe(
      'Three steps: read, build, check. I will keep a task list.',
    )
    expect(thoughts[1]!.thinkingText).toBeUndefined()
    // A thought comes before the call it led to, and lasted until what came next.
    const order = items.map((i) => i.id)
    expect(order.indexOf(thoughts[1]!.id)).toBeLessThan(
      order.indexOf(tool(items, 'toolu_todo1').id),
    )
    expect(thoughts[0]!.durationMs).toBe(1000)
    // Its id is the message's, the same when the stored transcript is read again.
    expect(thoughts.map((t) => t.id)).toEqual([
      'thought-msg_1-0',
      'thought-msg_1-1',
    ])
  })

  it('opens a call to its whole input and result, a failure to its exit code', () => {
    const failed = tool(items, 'toolu_fail')
    expect(failed.toolInput).toEqual({
      command: 'go test ./cart',
      description: 'Run the cart tests',
    })
    expect(failed.toolResultText).toBe(
      'Exit code 2\n--- FAIL: TestTotal (0.00s)\nFAIL\tshop/cart\t0.01s',
    )
    expect(failed.toolExitCode).toBe(2)
    expect(failed.toolFailed).toBe(true)
    expect(failed.at).toBeDefined()
    expect(failed.toolEndAt).toBeDefined()
    expect(tool(items, 'toolu_mcp').toolResultText).toBe('Created issue #42')
  })

  it('names each kind of call in a person’s terms, an MCP tool with its server', () => {
    expect(
      Object.fromEntries(
        items
          .filter((i) => i.kind === 'tool')
          .map((i) => [i.toolName, i.toolKind]),
      ),
    ).toEqual({
      TodoWrite: 'tasks',
      mcp__github__create_issue: 'mcp',
      Skill: 'skill',
      WebFetch: 'web',
      Bash: 'command',
      ScheduleWakeup: 'wait',
    })
    const mcp = tool(items, 'toolu_mcp')
    expect([mcp.toolServer, mcp.toolServerTool]).toEqual([
      'github',
      'create_issue',
    ])
    expect(claudeToolKind('Grep')).toBe('search')
    expect(claudeToolKind('Read')).toBe('read')
    expect(claudeToolKind('Edit')).toBe('edit')
    expect(claudeToolKind('Agent')).toBe('agent')
    expect(claudeToolKind('SomethingNew')).toBe('other')
  })

  it('shows the task list where it changed: three planned, then two done', () => {
    const first = tool(items, 'toolu_todo1').taskChange!
    expect(first.added).toEqual(['Read the spec', 'Build', 'Check'])
    expect(first.started).toEqual(['Read the spec'])
    expect(first.done).toEqual([])
    const second = tool(items, 'toolu_todo2').taskChange!
    expect(second.added).toEqual([])
    expect(second.done).toEqual(['Read the spec', 'Build'])
    expect(second.started).toEqual(['Check'])
    expect(second.list.map((t) => t.status)).toEqual([
      'completed',
      'completed',
      'in_progress',
    ])
  })

  it('keeps background work on its call, updated in place when it ends, and a wake-up with its time', () => {
    const bg = tool(items, 'toolu_bg')
    expect(bg.toolBackground).toBe(true)
    expect(bg.toolStatus).toBe('completed')
    expect(bg.toolResultText).toBe('Build finished: 12 files')
    // It ended when its notification came, not when the receipt did.
    expect(Date.parse(bg.toolEndAt!)).toBeGreaterThan(
      Date.parse(tool(items, 'toolu_wake').at!),
    )
    const wake = tool(items, 'toolu_wake')
    expect(wake.waitKind).toBe('wakeup')
    expect(Date.parse(wake.waitUntil!) - Date.parse(wake.at!)).toBe(240_000)
  })
})

describe('Codex: the same rows', () => {
  const items = fold(codexTurn)

  it('shows its reasoning summary as a thought, grown from its deltas and then whole', () => {
    const thoughts = items.filter((i) => i.kind === 'thought')
    expect(thoughts).toHaveLength(1)
    expect(thoughts[0]!.thinkingState).toBe('summary')
    expect(thoughts[0]!.thinkingText).toBe(
      'Plan: run the tests, then fix the total.',
    )
    expect(thoughts[0]!.thinkingLive).toBeUndefined()
    // While its deltas stream, it grows.
    const streaming = fold(lines(codexTurn).slice(0, 3).join('\n'))
    const live = streaming.find((i) => i.kind === 'thought')!
    expect(live.thinkingLive).toBe(true)
    expect(live.thinkingText).toBe('Plan: run the tests, then fix the total.')
  })

  it('opens each call whole, named in the same terms', () => {
    const calls = items.filter(
      (i) => i.kind === 'tool' && i.toolKind !== 'tasks',
    )
    expect(calls.map((c) => c.toolKind)).toEqual([
      'command',
      'edit',
      'mcp',
      'web',
    ])
    const [command, edit, mcp, web] = calls
    expect(command!.toolInput).toEqual({
      command: 'go test ./cart',
      cwd: '/home/dev/shop',
    })
    expect(command!.toolResultText).toBe('--- FAIL: TestTotal\nFAIL\tshop/cart')
    expect(command!.toolExitCode).toBe(1)
    expect(command!.toolFailed).toBe(true)
    expect(edit!.toolPath).toBe('/home/dev/shop/cart/total.go')
    expect(edit!.toolResultText).toContain('+return a + b')
    expect([mcp!.toolServer, mcp!.toolServerTool]).toEqual([
      'github',
      'create_issue',
    ])
    expect(mcp!.toolResultText).toBe('Created issue #43')
    expect(web!.toolInput).toEqual({ query: 'go test table driven' })
  })

  it('shows its plan as the task list where it changed', () => {
    const plans = items.filter((i) => i.toolKind === 'tasks')
    expect(plans.map((p) => p.taskChange)).toEqual([
      {
        added: ['Run the tests', 'Fix the total'],
        started: ['Run the tests'],
        done: [],
        list: [
          { content: 'Run the tests', status: 'in_progress', activeForm: '' },
          { content: 'Fix the total', status: 'pending', activeForm: '' },
        ],
      },
      {
        added: [],
        started: [],
        done: ['Run the tests', 'Fix the total'],
        list: [
          { content: 'Run the tests', status: 'completed', activeForm: '' },
          { content: 'Fix the total', status: 'completed', activeForm: '' },
        ],
      },
    ])
  })
})

describe.each([
  ['Gemini CLI', geminiTurn],
  ['Cursor CLI', cursorTurn],
  ['Grok Build', grokTurn],
  ['OpenCode', openCodeTurn],
])('%s, over ACP: the same rows', (_tool, turn) => {
  const items = fold(turn)

  it('joins its thought chunks into one whole thought, ended when the next update comes', () => {
    const thoughts = items.filter((i) => i.kind === 'thought')
    expect(thoughts).toHaveLength(1)
    expect(thoughts[0]!.thinkingState).toBe('full')
    expect(thoughts[0]!.thinkingText?.length).toBeGreaterThan(10)
    expect(thoughts[0]!.thinkingLive).toBeUndefined()
  })

  it('opens each call to its input and its whole output, a failure with its exit code', () => {
    const read = tool(items, 'call_read')
    expect(read.toolKind).toBe('read')
    expect(read.toolInput).toEqual({ path: '/home/dev/shop/cart/total.go' })
    expect(read.toolResultText).toContain('func Total(a, b int) int')
    const run = tool(items, 'call_run')
    expect(run.toolKind).toBe('command')
    expect(run.toolInput).toEqual({ command: 'go test ./cart' })
    expect(run.toolResultText).toBe('--- FAIL: TestTotal')
    expect(run.toolExitCode).toBe(1)
    expect(run.toolFailed).toBe(true)
  })

  it('shows its plan as the task list where it changed', () => {
    const plans = items.filter((i) => i.toolKind === 'tasks')
    expect(plans.map((p) => p.taskChange?.done)).toEqual([
      [],
      ['Read the cart', 'Run the tests'],
    ])
    expect(plans[0]!.taskChange?.started).toEqual(['Read the cart'])
  })
})

describe('what a tool does not give is said, never an empty box', () => {
  it('reads a Claude thinking block with no words as given only by its mark', () => {
    const [item] = mapConversationFrames([
      '{"type":"assistant","message":{"id":"m9","model":"claude-opus-5-5","content":[{"type":"thinking","thinking":"","signature":"sig"}]}}',
    ])
    expect(item).toMatchObject({ kind: 'thought', thinkingState: 'omitted' })
    expect(item!.thinkingText).toBeUndefined()
  })

  it('reads a Codex reasoning item with neither summary nor text the same way', () => {
    const [item] = mapConversationFrames([
      '{"method":"item/completed","params":{"turnId":"t","item":{"type":"reasoning","id":"r1","summary":[]}}}',
    ])
    expect(item).toMatchObject({ kind: 'thought', thinkingState: 'omitted' })
  })

  it('grows a Claude thought from the engine’s snapshot while the model thinks', () => {
    const items = mapConversationFrames([
      '{"type":"assistant","message":{"id":"m1","model":"claude-opus-5-5","content":[{"type":"text","text":"Looking."}]}}',
      '{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"First the"}}}',
      '{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"First the file, then"}}}',
    ])
    const live = items.filter((i) => i.kind === 'thought')
    expect(live).toHaveLength(1)
    expect(live[0]).toMatchObject({
      thinkingLive: true,
      thinkingText: 'First the file, then',
    })
  })

  it('settles a live Claude thought when the final assistant block, text delta, or result arrives', () => {
    const settled = mapConversationFrames([
      JSON.stringify({
        type: 'stream_event',
        timestamp: '2026-11-16T10:00:00.000Z',
        event: {
          type: 'content_block_delta',
          index: 0,
          delta: { type: 'thinking_delta', thinking: 'Checking tests' },
        },
      }),
      JSON.stringify({
        type: 'stream_event',
        timestamp: '2026-11-16T10:00:02.000Z',
        event: {
          type: 'content_block_delta',
          index: 0,
          delta: {
            type: 'thinking_delta',
            thinking: 'Checking tests and imports',
          },
        },
      }),
      JSON.stringify({
        type: 'assistant',
        timestamp: '2026-11-16T10:00:03.000Z',
        message: {
          id: 'm_think',
          model: 'claude-opus-5-5',
          content: [
            {
              type: 'thinking',
              thinking: 'Checking tests and imports',
              signature: 'sig',
            },
          ],
        },
      }),
    ])
    const thoughts = settled.filter((i) => i.kind === 'thought')
    expect(thoughts).toHaveLength(1)
    expect(thoughts[0]).toMatchObject({
      id: 'thought-m_think-0',
      thinkingText: 'Checking tests and imports',
      at: '2026-11-16T10:00:00.000Z',
      durationMs: 3000,
    })
    expect(thoughts[0]!.thinkingLive).toBeUndefined()

    const textFollowed = mapConversationFrames([
      '{"type":"stream_event","timestamp":"2026-11-16T10:01:00.000Z","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Planning"}}}',
      '{"type":"stream_event","timestamp":"2026-11-16T10:01:02.000Z","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Done."}}}',
    ])
    expect(textFollowed[0]).toMatchObject({
      kind: 'thought',
      durationMs: 2000,
    })
    expect(textFollowed[0]!.thinkingLive).toBeUndefined()

    const resultFollowed = mapConversationFrames([
      '{"type":"stream_event","timestamp":"2026-11-16T10:02:00.000Z","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Interleaved"}}}',
      '{"type":"result","timestamp":"2026-11-16T10:02:04.000Z","subtype":"success"}',
    ])
    const endedThought = resultFollowed.find((i) => i.kind === 'thought')!
    expect(endedThought.thinkingLive).toBeUndefined()
    expect(endedThought.durationMs).toBe(4000)
  })
})

describe('a result Claude Code kept beside its transcript', () => {
  it('is marked a preview, so the opened call reads it whole from the engine', () => {
    const items = mapConversationFrames([
      '{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"toolu_big","name":"Bash","input":{"command":"make"}}]}}',
      '{"type":"user","message":{"role":"user","content":[{"tool_use_id":"toolu_big","type":"tool_result","content":"<persisted-output>\\nOutput too large (35.3KB). Full output saved to: /h/p/s/tool-results/b1.txt\\n\\nPreview (first 2KB):\\nline 1\\n...\\n</persisted-output>","is_error":false}]},"toolUseResult":{"stdout":"line 1","persistedOutputPath":"/h/p/s/tool-results/b1.txt","persistedOutputSize":36163}}',
    ])
    expect(tool(items, 'toolu_big').toolResultPartial).toBe(true)
  })
})

describe('a stored record', () => {
  it('takes its time from the transcript, so a reloaded call keeps when it ran and how long', () => {
    const items = mapConversationFrames([
      '{"type":"assistant","uuid":"a1","timestamp":"2026-11-16T10:00:01.000Z","message":{"id":"m1","content":[{"type":"thinking","thinking":"Run it.","signature":"s"}]}}',
      '{"type":"assistant","uuid":"a2","timestamp":"2026-11-16T10:00:03.000Z","message":{"id":"m1","content":[{"type":"tool_use","id":"toolu_x","name":"Bash","input":{"command":"ls"}}]}}',
      '{"type":"user","uuid":"r1","timestamp":"2026-11-16T10:00:04.250Z","message":{"role":"user","content":[{"tool_use_id":"toolu_x","type":"tool_result","content":"a\\nb"}]}}',
    ])
    expect(items[0]).toMatchObject({ kind: 'thought', durationMs: 2000 })
    expect(tool(items, 'toolu_x')).toMatchObject({
      at: '2026-11-16T10:00:03.000Z',
      toolEndAt: '2026-11-16T10:00:04.250Z',
      toolResultText: 'a\nb',
    })
  })
})

describe('a value the engine redacted stays redacted in everything that opens', () => {
  it('keeps the redactor’s mark in the input, the result and the thought', () => {
    const mark = '[secret deploy-key]'
    const items = mapConversationFrames([
      `{"type":"assistant","message":{"id":"m1","model":"claude-opus-5-5","content":[{"type":"thinking","thinking":"Use ${mark} for the call.","signature":"s"}]}}`,
      `{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"toolu_s","name":"Bash","input":{"command":"curl -H 'k: ${mark}' x"}}]}}`,
      `{"type":"user","message":{"role":"user","content":[{"tool_use_id":"toolu_s","type":"tool_result","content":"token=${mark}"}]}}`,
    ])
    expect(items[0]!.thinkingText).toBe(`Use ${mark} for the call.`)
    const call = tool(items, 'toolu_s')
    expect(call.toolInput).toEqual({ command: `curl -H 'k: ${mark}' x` })
    expect(call.toolResultText).toBe(`token=${mark}`)
  })
})
