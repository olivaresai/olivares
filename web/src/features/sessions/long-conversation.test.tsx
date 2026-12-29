// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient } from '@/test/intel'
import type { RunDTO } from '@/lib/api/sessions/types'
import { SessionConversation } from './session-conversation'
import { openOnWords } from './conversation-work'
import {
  forgetOpenRowsForTests,
  openScope,
  setRowsOpen,
} from './conversation-open'
import { useTenantStore } from '@/stores/tenant'
import './i18n'

// Every conversation row reads its click handler from openOnWords while it renders, so the
// calls count the rows painted.
vi.mock('./conversation-work', async (actual) => {
  const real = await actual<typeof import('./conversation-work')>()
  return { ...real, openOnWords: vi.fn(real.openOnWords) }
})

type Frame = { seq: number; stream: string; line: string }

const onFrameRef = vi.hoisted(() => ({
  current: null as ((f: Frame) => void) | null,
  tail: undefined as number | undefined,
  onPage: undefined as ((earlier: boolean) => void) | undefined,
}))
const readAttachPage = vi.hoisted(() => vi.fn())

vi.mock('@/features/agentops/attach', () => ({
  useRunAttach: (opts: {
    onFrame: (f: Frame) => void
    tail?: number
    onPage?: (earlier: boolean) => void
  }) => {
    onFrameRef.current = opts.onFrame
    onFrameRef.tail = opts.tail
    onFrameRef.onPage = opts.onPage
    return {
      status: 'open',
      ended: false,
      ioUnavailable: null,
      retry: () => {},
    }
  },
  readAttachPage,
}))

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: () => true,
    activeTenant: 'demo',
    principal: { kind: 'user', actor: 'alice', user_id: 'alice' },
  }),
}))

const run = {
  run_ref: 'run_long',
  name: 'session',
  authz_workspace_id: 'default-workspace',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: true,
  critical: false,
} as RunDTO

function frame(i: number): string {
  return i % 2 === 0
    ? JSON.stringify({
        type: 'user',
        message: {
          role: 'user',
          content: [{ type: 'text', text: `question ${i}` }],
        },
      })
    : JSON.stringify({
        type: 'assistant',
        message: {
          id: `msg_${i}`,
          role: 'assistant',
          content: [{ type: 'text', text: `answer ${i}` }],
        },
      })
}

function push(i: number) {
  onFrameRef.current?.({ seq: i + 1, stream: 'stdout', line: frame(i) })
}

afterEach(() => cleanup())

describe('a long conversation', () => {
  it('paints only the new row when one more frame arrives', () => {
    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <SessionConversation run={run} composerId="composer" />
      </QueryClientProvider>,
    )
    act(() => {
      for (let i = 0; i < 400; i++) push(i)
    })
    expect(screen.getByText('answer 399')).toBeInTheDocument()
    vi.mocked(openOnWords).mockClear()
    act(() => push(400))
    expect(screen.getByText('question 400')).toBeInTheDocument()
    expect(screen.getByText('answer 399')).toBeInTheDocument()
    // The new row, never the 400 already on the page.
    expect(vi.mocked(openOnWords).mock.calls.length).toBeLessThanOrEqual(2)
  })

  it('announces completion outside the virtualized history, once per turn', () => {
    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <SessionConversation run={run} composerId="composer" />
      </QueryClientProvider>,
    )
    const status = screen.getByTestId('conversation-completion')
    expect(status).toHaveAttribute('role', 'status')
    expect(screen.getByRole('log')).not.toContainElement(status)
    expect(status).toBeEmptyDOMElement()
    act(() => {
      push(0)
      push(1)
    })
    expect(status).toBeEmptyDOMElement()
    act(() =>
      onFrameRef.current?.({
        seq: 3,
        stream: 'stdout',
        line: JSON.stringify({
          type: 'result',
          subtype: 'success',
          result: 'Done',
        }),
      }),
    )
    expect(status).toHaveTextContent('Answered')
    const announcement = status.firstChild
    fireEvent.scroll(screen.getByRole('log'))
    expect(screen.getByTestId('conversation-completion')).toBe(status)
    expect(status.firstChild).toBe(announcement)
    // A fast turn can arrive in one render, without an intermediate empty status.
    act(() => {
      push(4)
      push(5)
      onFrameRef.current?.({
        seq: 7,
        stream: 'stdout',
        line: JSON.stringify({
          type: 'result',
          subtype: 'success',
          result: 'Done',
        }),
      })
    })
    expect(status).toHaveTextContent('Answered')
    expect(status.firstChild).not.toBe(announcement)
    act(() => push(8))
    expect(status).toBeEmptyDOMElement()
  })

  it('keeps the page to a bounded number of rows with 2000 frames', async () => {
    const view = render(
      <QueryClientProvider client={createTestQueryClient()}>
        <SessionConversation run={run} composerId="composer" />
      </QueryClientProvider>,
    )
    act(() => {
      for (let i = 0; i < 2000; i++) push(i)
    })
    const rows = view.container.querySelectorAll(
      '[data-testid="session-conversation"] li',
    )
    expect(screen.getByRole('log')).toHaveAttribute('aria-live', 'off')
    expect(rows.length).toBeGreaterThan(0)
    expect(rows.length).toBeLessThanOrEqual(120)
    // A short list that is being read keeps the browser's scroll anchoring; the virtual list
    // keeps the view in place itself, and both doing it moved the view every frame.
    const log = screen.getByRole('log')
    Object.defineProperty(log, 'scrollHeight', {
      value: 90_000,
      configurable: true,
    })
    log.scrollTop = 100
    fireEvent.scroll(log)
    await screen.findByRole('button', { name: 'Jump to latest' })
    expect(log).toHaveClass('[overflow-anchor:none]')
  })

  // a conversation of 2,000 rows (a thought, a call with its 60-line result and
  // a reply per turn) with more than a hundred rows the person opened stays within the page's
  // budget: only the rows near the screen are in the page, opened ones with their content.
  it('stays within its budget with 2000 rows and a hundred of them open', () => {
    window.sessionStorage.clear()
    forgetOpenRowsForTests()
    const lines: string[] = []
    for (let n = 0; n < 500; n++) {
      lines.push(
        JSON.stringify({
          type: 'assistant',
          message: {
            id: `m${n}`,
            model: 'claude-opus-5-5',
            content: [
              { type: 'thinking', thinking: `step ${n}`, signature: 's' },
            ],
          },
        }),
        JSON.stringify({
          type: 'assistant',
          message: {
            id: `m${n}`,
            content: [
              {
                type: 'tool_use',
                id: `toolu_${n}`,
                name: 'Bash',
                input: { command: `echo ${n}` },
              },
            ],
          },
        }),
        JSON.stringify({
          type: 'user',
          message: {
            role: 'user',
            content: [
              {
                tool_use_id: `toolu_${n}`,
                type: 'tool_result',
                content: `line ${n}\n`.repeat(60),
              },
            ],
          },
        }),
        JSON.stringify({
          type: 'assistant',
          message: {
            id: `m${n}`,
            content: [{ type: 'text', text: `answer ${n}` }],
          },
        }),
      )
    }
    const opened = [
      ...Array.from({ length: 90 }, (_, n) => `tool-toolu_${n}`),
      ...Array.from({ length: 10 }, (_, k) => 490 + k).flatMap((n) => [
        `work-thought-m${n}-0`,
        `thought-m${n}-0`,
        `tool-toolu_${n}`,
      ]),
    ]
    setRowsOpen(
      openScope(useTenantStore.getState().activeTenant, run.run_ref),
      opened,
      true,
    )
    const view = render(
      <QueryClientProvider client={createTestQueryClient()}>
        <SessionConversation run={run} composerId="composer" />
      </QueryClientProvider>,
    )
    const started = performance.now()
    act(() => {
      lines.forEach((line, i) =>
        onFrameRef.current?.({ seq: i + 1, stream: 'stdout', line }),
      )
    })
    const took = performance.now() - started
    expect(screen.getByText('answer 499')).toBeInTheDocument()
    // The rows the person opened near the screen are open, with their thought and result.
    expect(
      view.container.querySelectorAll('[data-testid="call-result"]').length,
    ).toBeGreaterThan(0)
    expect(
      view.container.querySelectorAll('[data-testid="thought-text"]').length,
    ).toBeGreaterThan(0)
    expect(view.container.querySelectorAll('*').length).toBeLessThan(4000)
    expect(took).toBeLessThan(30_000)
  })

  // THE PAGE'S BUDGET: after 300 turns the page holds under 3000 elements. The
  // elements of every row that is in the page count, so a thread that stays whole in the page is
  // as heavy as its rows: 240 turns (480 rows, under the old limit of 500) hold more than 3000.
  it('holds under 3000 elements after 300 turns', () => {
    const view = render(
      <QueryClientProvider client={createTestQueryClient()}>
        <SessionConversation run={run} composerId="composer" />
      </QueryClientProvider>,
    )
    act(() => {
      for (let i = 0; i < 600; i++) push(i)
    })
    expect(screen.getByText('answer 599')).toBeInTheDocument()
    expect(view.container.querySelectorAll('*').length).toBeLessThan(3000)
  })

  it('holds under 3000 elements with 240 turns, a thread the page used to keep whole', () => {
    const view = render(
      <QueryClientProvider client={createTestQueryClient()}>
        <SessionConversation run={run} composerId="composer" />
      </QueryClientProvider>,
    )
    act(() => {
      for (let i = 0; i < 480; i++) push(i)
    })
    expect(screen.getByText('answer 479')).toBeInTheDocument()
    expect(view.container.querySelectorAll('*').length).toBeLessThan(3000)
  })

  // Typing stays inside one frame because a keystroke elsewhere in the page paints no row of the thread.
  it('paints no row when the page around the thread renders again', () => {
    const client = createTestQueryClient()
    const view = render(
      <QueryClientProvider client={client}>
        <SessionConversation run={run} composerId="composer" />
      </QueryClientProvider>,
    )
    act(() => {
      for (let i = 0; i < 600; i++) push(i)
    })
    vi.mocked(openOnWords).mockClear()
    view.rerender(
      <QueryClientProvider client={client}>
        <SessionConversation run={run} composerId="composer" />
      </QueryClientProvider>,
    )
    expect(vi.mocked(openOnWords).mock.calls.length).toBe(0)
  })

  it('does not remeasure unchanged virtual rows when selection changes', async () => {
    const client = createTestQueryClient()
    const view = render(
      <QueryClientProvider client={client}>
        <SessionConversation run={run} selectedId="before" />
      </QueryClientProvider>,
    )
    act(() => {
      for (let i = 0; i < 2000; i++) push(i)
    })
    const rect = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect')
    try {
      await waitFor(() =>
        expect(
          rect.mock.contexts.some((node) => node instanceof HTMLLIElement),
        ).toBe(true),
      )
      rect.mockClear()
      view.rerender(
        <QueryClientProvider client={client}>
          <SessionConversation run={run} selectedId="after" />
        </QueryClientProvider>,
      )
      await act(async () => {
        await new Promise<void>((resolve) =>
          requestAnimationFrame(() => resolve()),
        )
      })
      expect(
        rect.mock.contexts.filter((node) => node instanceof HTMLLIElement),
      ).toHaveLength(0)
    } finally {
      rect.mockRestore()
    }
  })

  it('keeps the first turn of a view that stays open past MAX_FRAMES frames', () => {
    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <SessionConversation run={run} composerId="composer" />
      </QueryClientProvider>,
    )
    // The first turn, then more frames than the view folds again on every frame (5000): the tool's
    // thinking-token reports, which are no row, keep the thread short enough to be on the page whole.
    act(() => {
      push(0)
      push(1)
      for (let i = 0; i < 5500; i++)
        onFrameRef.current?.({
          seq: 3 + i,
          stream: 'stdout',
          line: JSON.stringify({ type: 'system', subtype: 'thinking_tokens' }),
        })
      onFrameRef.current?.({ seq: 6000, stream: 'stdout', line: frame(2) })
    })
    expect(screen.getByText('question 0')).toBeInTheDocument()
    expect(screen.getByText('answer 1')).toBeInTheDocument()
    expect(screen.getByText('question 2')).toBeInTheDocument()
  })

  it('opens on the last frames and reads earlier ones a page at a time', async () => {
    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <SessionConversation run={run} composerId="composer" />
      </QueryClientProvider>,
    )
    // The attach opens on a tail; the engine says earlier frames are buffered.
    expect(onFrameRef.tail).toBeGreaterThan(0)
    act(() => {
      for (let i = 990; i < 1000; i++) push(i)
      onFrameRef.onPage?.(true)
    })
    expect(screen.queryByText('question 980')).toBeNull()
    readAttachPage.mockResolvedValueOnce({
      frames: Array.from({ length: 10 }, (_, k) => ({
        seq: 981 + k,
        stream: 'stdout',
        line: frame(980 + k),
      })),
      earlier: true,
    })
    fireEvent.click(screen.getByRole('button', { name: 'Show earlier output' }))
    expect(await screen.findByText('question 980')).toBeInTheDocument()
    expect(screen.getByText('answer 999')).toBeInTheDocument()
    expect(readAttachPage).toHaveBeenLastCalledWith(
      expect.objectContaining({ runRef: 'run_long', before: 991 }),
    )
    const from = readAttachPage.mock.lastCall![0].from as number
    expect(from).toBeGreaterThanOrEqual(1)
    expect(from).toBeLessThan(991)

    // The first frames: nothing is left before them, and the button goes.
    readAttachPage.mockResolvedValueOnce({ frames: [], earlier: false })
    fireEvent.click(screen.getByRole('button', { name: 'Show earlier output' }))
    await waitFor(() =>
      expect(
        screen.queryByRole('button', { name: 'Show earlier output' }),
      ).toBeNull(),
    )
    expect(readAttachPage).toHaveBeenLastCalledWith(
      expect.objectContaining({ before: 981 }),
    )
  })
})
