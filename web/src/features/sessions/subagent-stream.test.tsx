// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The stream of one agent, event by event as the engine sends it
// (modules/sessions/session_activity_stream.go): `meta`, a `line` for each record with its
// place and where the next one starts, `context`, and `end`.
import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { useSubagentStream } from './subagent-stream'

const sse = (event: string, data: unknown) =>
  `event: ${event}\ndata: ${JSON.stringify(data)}\n\n`
const meta = (supported = true) =>
  sse('meta', {
    run_ref: 'r1',
    agent_id: 'a1',
    transcript_supported: supported,
  })
const line = (index: number, words: string, next = index + 1) =>
  sse('line', { index, next, line: words })
const end = (over: Record<string, unknown> = {}) =>
  sse('end', { type: 'end', next: 0, state: 'completed', ...over })

/** What the engine was asked, and the streams it holds open, by agent. */
let asked: { url: URL; init: RequestInit }[] = []
let open: Record<string, ReadableStreamDefaultController<Uint8Array>> = {}
const bytes = new TextEncoder()

/** Every stream stays open until the test writes or closes it. */
function engine(answer?: (url: URL, nth: number) => Response | undefined) {
  vi.stubGlobal(
    'fetch',
    vi.fn((input: string, init: RequestInit) => {
      const url = new URL(input, 'http://console')
      asked.push({ url, init })
      const given = answer?.(url, asked.length)
      if (given) return Promise.resolve(given)
      const agent = url.pathname.split('/').at(-2)!
      return Promise.resolve(
        new Response(
          new ReadableStream<Uint8Array>({
            start: (controller) => {
              open[agent] = controller
            },
          }),
        ),
      )
    }),
  )
}
const write = (agent: string, ...events: string[]) =>
  act(async () => {
    open[agent]!.enqueue(bytes.encode(events.join('')))
    await Promise.resolve()
  })

function follow(agentId = 'a1', running = true) {
  const got: string[] = []
  const onEnd = vi.fn()
  const view = renderHook(
    (props: { running: boolean }) =>
      useSubagentStream({
        runRef: 'r1',
        agentId,
        running: props.running,
        onFrames: (frames) => got.push(...frames.map((f) => f.line)),
        onEnd,
      }),
    { initialProps: { running } },
  )
  return { got, onEnd, ...view }
}

beforeEach(() => {
  asked = []
  open = {}
  useSessionStore.setState({
    csrfToken: 'csrf-test',
    sessionId: 's1',
    expiresAt: '2099-01-01T00:00:00Z',
  })
  useTenantStore.setState({ activeTenant: 't1' })
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  useSessionStore.setState({
    csrfToken: null,
    sessionId: null,
    expiresAt: null,
  })
})

describe('useSubagentStream', () => {
  it('asks for the agent’s stream as the organization, and gives its lines in order', async () => {
    engine()
    const { got, result } = follow('a/1')
    await waitFor(() => expect(result.current.status).toBe('open'))
    expect(asked[0]!.url.pathname).toBe(
      '/v1/m/sessions/runs/r1/activity/agents/a%2F1/stream',
    )
    // From the first record: nothing to go on from.
    expect(asked[0]!.url.search).toBe('')
    const headers = new Headers(asked[0]!.init.headers)
    expect(headers.get('X-Olivares-Tenant')).toBe('t1')
    expect(headers.get('X-CSRF-Token')).toBe('csrf-test')
    await write('a%2F1', meta(), line(0, 'one'), line(1, 'two'))
    await waitFor(() => expect(got).toEqual(['one', 'two']))
  })

  it('goes on after a cut from the last line it read, without losing or repeating one', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    engine()
    const { got, result } = follow()
    await waitFor(() => expect(result.current.status).toBe('open'))
    // Record 2 has no line of its own (the engine skips what is not shown), so the cursor is
    // the engine's `next` and not a count of what was given.
    await write('a1', meta(), line(0, 'one'), line(1, 'two', 3))
    await waitFor(() => expect(got).toHaveLength(2))
    await act(async () => open.a1!.error(new Error('the network went')))
    await waitFor(() => expect(result.current.status).toBe('error'))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1100)
    })
    await waitFor(() => expect(asked).toHaveLength(2))
    expect(asked[1]!.url.searchParams.get('after')).toBe('3')
    // A line below the cursor is one already given, whatever the server sends again.
    await write('a1', meta(), line(1, 'two', 3), line(3, 'three'))
    await waitFor(() => expect(got).toEqual(['one', 'two', 'three']))
  })

  it('ends with the agent, says so once and asks no more; one that runs again goes on from there', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    engine()
    const { got, onEnd, result, rerender } = follow()
    await waitFor(() => expect(result.current.status).toBe('open'))
    await write('a1', meta(), line(0, 'one'), end({ next: 1 }))
    await act(async () => open.a1!.close())
    await waitFor(() => expect(result.current.ended).toBe(true))
    expect(got).toEqual(['one'])
    expect(onEnd).toHaveBeenCalledTimes(1)
    expect(result.current.absent).toBeNull()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(20_000)
    })
    expect(asked).toHaveLength(1)

    // Its state is read after its stream ended; then its tool sends it another message.
    rerender({ running: false })
    rerender({ running: true })
    await waitFor(() => expect(asked).toHaveLength(2))
    expect(asked[1]!.url.searchParams.get('after')).toBe('1')
    await write('a1', meta(), line(1, 'two'))
    await waitFor(() => expect(got).toEqual(['one', 'two']))
  })

  it('closes its stream with the view that reads it', async () => {
    engine()
    const { result, unmount } = follow()
    await waitFor(() => expect(result.current.status).toBe('open'))
    const signal = asked[0]!.init.signal!
    expect(signal.aborted).toBe(false)
    unmount()
    expect(signal.aborted).toBe(true)
  })

  it('follows six agents at once, each with its own lines', async () => {
    engine()
    const ids = ['a1', 'a2', 'a3', 'a4', 'a5', 'a6']
    const all = ids.map((id) => follow(id))
    await waitFor(() => expect(Object.keys(open).sort()).toEqual(ids))
    for (const n of [0, 1])
      for (const id of [...ids].reverse())
        await write(id, line(n, `${id} line ${n}`))
    for (const [i, id] of ids.entries())
      await waitFor(() =>
        expect(all[i]!.got).toEqual([`${id} line 0`, `${id} line 1`]),
      )
  })

  it('says the tool keeps no conversation for its agents when the engine does', async () => {
    engine()
    const { result } = follow()
    await waitFor(() => expect(result.current.status).toBe('open'))
    await write('a1', meta(false), end({ reason: 'transcript_unsupported' }))
    await act(async () => open.a1!.close())
    await waitFor(() => expect(result.current.ended).toBe(true))
    expect(result.current.absent).toBe('unsupported')
  })

  it.each([
    [404, 'missing'],
    [409, 'refused'],
  ] as const)(
    'reads a %i as an answer, not a cut: it is not asked again by itself',
    async (status, absent) => {
      vi.useFakeTimers({ shouldAdvanceTime: true })
      engine((_url, nth) =>
        nth === 1
          ? new Response(JSON.stringify({ error: { code: 'x' } }), { status })
          : undefined,
      )
      const { result } = follow()
      await waitFor(() => expect(result.current.absent).toBe(absent))
      expect(result.current.status).toBe('closed')
      await act(async () => {
        await vi.advanceTimersByTimeAsync(20_000)
      })
      expect(asked).toHaveLength(1)
      // The person may ask again.
      act(() => result.current.retry())
      await waitFor(() => expect(result.current.status).toBe('open'))
      expect(result.current.absent).toBeNull()
    },
  )

  it('a transcript that never came to be is missing, not a failure', async () => {
    engine()
    const { result } = follow()
    await waitFor(() => expect(result.current.status).toBe('open'))
    await write('a1', meta(), end({ reason: 'transcript_unavailable' }))
    await act(async () => open.a1!.close())
    await waitFor(() => expect(result.current.absent).toBe('missing'))
  })
})
