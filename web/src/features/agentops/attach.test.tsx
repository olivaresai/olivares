// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { useRunAttach } from './attach'
import {
  isAttachIOUnavailable,
  type AttachFrame,
  type AttachLag,
  type AttachNotice,
} from '@/lib/api/sessions/types'

/** One-shot ReadableStream of UTF-8 bytes from string chunks. */
function streamFrom(...chunks: string[]): ReadableStream<Uint8Array> {
  const enc = new TextEncoder()
  return new ReadableStream({
    start(controller) {
      for (const c of chunks) controller.enqueue(enc.encode(c))
      controller.close()
    },
  })
}

const sse = (event: string, data: unknown) =>
  `event: ${event}\ndata: ${JSON.stringify(data)}\n\n`

beforeEach(() => {
  useSessionStore.setState({
    csrfToken: 'olvs_test',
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

describe('useRunAttach', () => {
  // Round 4, R3: the engine waits for a busy tool home to read the stored conversation and
  // says so (history_wait); the view is told it waits, then that the wait is over when the
  // history comes, with nothing to reload.
  it('says the engine waits for a busy tool home before the history, and that the wait ended', async () => {
    const waits: unknown[] = []
    const onHistory = vi.fn()
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        body: streamFrom(
          sse('history_wait', { retry_after: 10, try: 1 }),
          sse('history_wait', { retry_after: 10, try: 2 }),
          sse('history', { line: 'record-1' }),
          sse('end', { type: 'end' }),
        ),
      } as Response),
    )
    const { result } = renderHook(() =>
      useRunAttach({
        runRef: 'run-x',
        onFrame: vi.fn(),
        onHistory,
        onHistoryWait: (w) => waits.push(w),
      }),
    )
    await waitFor(() => expect(result.current.ended).toBe(true))
    expect(waits).toEqual([
      { retryAfter: 10, try: 1 },
      { retryAfter: 10, try: 2 },
      null,
    ])
    expect(onHistory).toHaveBeenCalledExactlyOnceWith(['record-1'])
  })

  it('clears historyWaiting when the stream drops or unmounts before another event', async () => {
    const enc = new TextEncoder()
    const waits: unknown[] = []
    const controllers: ReadableStreamDefaultController<Uint8Array>[] = []
    const fetchMock = vi.fn().mockImplementation(() => {
      const body = new ReadableStream<Uint8Array>({
        start(controller) {
          controllers.push(controller)
        },
      })
      return Promise.resolve({ ok: true, body } as Response)
    })
    vi.stubGlobal('fetch', fetchMock)
    const { unmount } = renderHook(() =>
      useRunAttach({
        runRef: 'run-x',
        onFrame: vi.fn(),
        onHistory: vi.fn(),
        onHistoryWait: (w) => waits.push(w),
      }),
    )
    await waitFor(() => expect(controllers).toHaveLength(1))
    controllers[0].enqueue(
      enc.encode(sse('history_wait', { retry_after: 10, try: 1 })),
    )
    await waitFor(() => expect(waits).toEqual([{ retryAfter: 10, try: 1 }]))
    controllers[0].error(new Error('connection reset'))
    await waitFor(() =>
      expect(waits).toEqual([{ retryAfter: 10, try: 1 }, null]),
    )
    await waitFor(() => expect(controllers).toHaveLength(2), {
      timeout: 4000,
    })
    controllers[1].enqueue(
      enc.encode(sse('history_wait', { retry_after: 10, try: 1 })),
    )
    await waitFor(() =>
      expect(waits).toEqual([
        { retryAfter: 10, try: 1 },
        null,
        { retryAfter: 10, try: 1 },
      ]),
    )
    unmount()
    expect(waits).toEqual([
      { retryAfter: 10, try: 1 },
      null,
      { retryAfter: 10, try: 1 },
      null,
    ])
  })

  it('delivers a stored conversation of many records once, whole, before the first frame', async () => {
    const onHistory = vi.fn()
    const frames: AttachFrame[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        body: streamFrom(
          sse('history', { line: 'record-1' }),
          sse('history', { line: 'record-2' }),
          sse('history', { line: 'record-3' }),
          sse('output', { seq: 7, stream: 'stdout', line: 'live' }),
          sse('end', { type: 'end' }),
        ),
      } as Response),
    )
    const { result } = renderHook(() =>
      useRunAttach({
        runRef: 'run-x',
        onHistory,
        onFrame: (frame) => {
          // The history is in the view before the frame that follows it.
          expect(onHistory).toHaveBeenCalledTimes(1)
          frames.push(frame)
        },
      }),
    )
    await waitFor(() => expect(result.current.ended).toBe(true))
    expect(onHistory).toHaveBeenCalledExactlyOnceWith([
      'record-1',
      'record-2',
      'record-3',
    ])
    expect(frames.map((frame) => frame.seq)).toEqual([7])
  })

  it('reads a history cut short by a dropped stream again whole, never as a part', async () => {
    const onHistory = vi.fn()
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce({
        ok: true,
        body: new ReadableStream<Uint8Array>({
          start(controller) {
            controller.enqueue(
              new TextEncoder().encode(sse('history', { line: 'record-1' })),
            )
            controller.error(new Error('connection reset'))
          },
        }),
      } as Response)
      .mockResolvedValueOnce({
        ok: true,
        body: streamFrom(
          sse('history', { line: 'record-1' }),
          sse('history', { line: 'record-2' }),
          sse('end', { type: 'end' }),
        ),
      } as Response)
    vi.stubGlobal('fetch', fetchMock)
    const { result } = renderHook(() =>
      useRunAttach({ runRef: 'run-x', onHistory, onFrame: () => {} }),
    )
    await waitFor(() => expect(result.current.ended).toBe(true), {
      timeout: 4000,
    })
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(onHistory).toHaveBeenCalledExactlyOnceWith(['record-1', 'record-2'])
  })

  it('delivers stored history without advancing the output cursor or ending unavailable I/O', async () => {
    const onHistory = vi.fn()
    const frames: AttachFrame[] = []
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      body: streamFrom(
        sse('history', { line: 'native-history' }),
        sse('history', { line: 42 }),
        sse('output', { seq: 0, stream: 'stdout', line: 'first' }),
        sse('notice', { io_unavailable: 'not_live_on_node' }),
      ),
    } as Response)
    vi.stubGlobal('fetch', fetchMock)
    const { result } = renderHook(() =>
      useRunAttach({
        runRef: 'run-x',
        onHistory,
        onFrame: (frame) => frames.push(frame),
      }),
    )
    await waitFor(() =>
      expect(result.current.ioUnavailable).toBe('not_live_on_node'),
    )
    expect(onHistory).toHaveBeenCalledExactlyOnceWith(['native-history'])
    expect(
      new URL(fetchMock.mock.calls[0][0], 'http://localhost').searchParams.get(
        'history',
      ),
    ).toBe('1')
    expect(frames.map((frame) => frame.seq)).toEqual([0])
    expect(result.current.ended).toBe(false)
  })
  it('delivers output frames in order, dedupes seq replays, resyncs past a lag, and ends', async () => {
    const body = streamFrom(
      sse('output', { seq: 0, stream: 'stdout', line: 'a' }),
      sse('output', { seq: 1, stream: 'stdout', line: 'b' }),
      sse('lag', { type: 'lag', dropped: 3, next_seq: 5 }),
      sse('output', { seq: 5, stream: 'stdout', line: 'c' }),
      // A duplicate of seq 5 (a replay boundary) MUST be dropped, not re-delivered.
      sse('output', { seq: 5, stream: 'stdout', line: 'c-dup' }),
      sse('end', { type: 'end' }),
    )
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, body } as Response)
    vi.stubGlobal('fetch', fetchMock)

    const frames: AttachFrame[] = []
    const lags: AttachLag[] = []
    const { result } = renderHook(() =>
      useRunAttach({
        runRef: 'run-x',
        onFrame: (f) => frames.push(f),
        onLag: (l) => lags.push(l),
      }),
    )

    await waitFor(() => expect(result.current.ended).toBe(true))

    // The first connect requests from the start of the ring.
    expect(fetchMock).toHaveBeenCalledWith(
      expect.stringContaining('/v1/m/sessions/runs/run-x/attach?from=0'),
      expect.objectContaining({ method: 'GET' }),
    )
    expect(
      new URL(fetchMock.mock.calls[0][0], 'http://localhost').searchParams.has(
        'history',
      ),
    ).toBe(false)
    // Exactly the three distinct frames, in order — the seq-5 duplicate was deduped.
    expect(frames.map((f) => f.line)).toEqual(['a', 'b', 'c'])
    // The lag sentinel surfaced honestly.
    expect(lags).toEqual([{ type: 'lag', dropped: 3, next_seq: 5 }])
  })

  it('stays closed without a token (deny-closed: no anonymous attach)', async () => {
    useSessionStore.setState({
      csrfToken: null,
      sessionId: null,
      expiresAt: null,
    })
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    const { result } = renderHook(() =>
      useRunAttach({ runRef: 'run-x', onFrame: () => {} }),
    )
    expect(result.current.status).toBe('closed')
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('stops on typed I/O-absence without ending or retrying', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const body = streamFrom(
      sse('notice', {
        type: 'notice',
        state: 'running',
        detail: 'session is not live on this node; no bridged I/O stream',
        io_unavailable: 'not_live_on_node',
      }),
    )
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, body } as Response)
    vi.stubGlobal('fetch', fetchMock)

    const notices: AttachNotice[] = []
    const ends: number[] = []
    const { result } = renderHook(() =>
      useRunAttach({
        runRef: 'run-x',
        onFrame: () => {},
        onNotice: (n) => notices.push(n),
        onEnd: () => ends.push(1),
      }),
    )

    await waitFor(() =>
      expect(result.current.ioUnavailable).toBe('not_live_on_node'),
    )
    expect(result.current.ended).toBe(false)
    expect(ends).toEqual([])
    expect(notices).toHaveLength(1)
    const calls = fetchMock.mock.calls.length
    expect(calls).toBe(1)
    await vi.advanceTimersByTimeAsync(30_000)
    expect(fetchMock).toHaveBeenCalledTimes(calls)
  })

  it('stops on remote-control classification without ending', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const body = streamFrom(
      sse('notice', {
        type: 'notice',
        state: 'running',
        detail:
          'remote-control: I/O is relayed to Anthropic cloud, not bridged',
        io_unavailable: 'remote_control',
      }),
    )
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, body } as Response)
    vi.stubGlobal('fetch', fetchMock)
    const ends: number[] = []
    const { result } = renderHook(() =>
      useRunAttach({
        runRef: 'run-x',
        onFrame: () => {},
        onEnd: () => ends.push(1),
      }),
    )
    await waitFor(() =>
      expect(result.current.ioUnavailable).toBe('remote_control'),
    )
    expect(result.current.ended).toBe(false)
    expect(ends).toEqual([])
    await vi.advanceTimersByTimeAsync(30_000)
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('does not treat a legacy notice without classification as terminal', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let n = 0
    const fetchMock = vi.fn().mockImplementation(() => {
      n += 1
      if (n === 1) {
        return Promise.resolve({
          ok: true,
          body: streamFrom(
            sse('notice', {
              type: 'notice',
              state: 'running',
              detail: 'session is not live on this node; no bridged I/O stream',
            }),
          ),
        } as Response)
      }
      return new Promise(() => {})
    })
    vi.stubGlobal('fetch', fetchMock)
    const ends: number[] = []
    const { result } = renderHook(() =>
      useRunAttach({
        runRef: 'run-x',
        onFrame: () => {},
        onEnd: () => ends.push(1),
      }),
    )
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    await vi.advanceTimersByTimeAsync(1_000)
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    expect(result.current.ended).toBe(false)
    expect(result.current.ioUnavailable).toBeNull()
    expect(ends).toEqual([])
  })

  it('reconnects with the cursor after a transport close without a sentinel', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let n = 0
    const fetchMock = vi.fn().mockImplementation(() => {
      n += 1
      if (n === 1) {
        return Promise.resolve({
          ok: true,
          body: streamFrom(
            sse('output', { seq: 1, stream: 'stdout', line: 'a' }),
          ),
        } as Response)
      }
      return new Promise(() => {})
    })
    vi.stubGlobal('fetch', fetchMock)
    const frames: AttachFrame[] = []
    renderHook(() =>
      useRunAttach({
        runRef: 'run-x',
        onFrame: (f) => frames.push(f),
      }),
    )
    await waitFor(() => expect(frames.map((f) => f.line)).toEqual(['a']))
    await vi.advanceTimersByTimeAsync(1_000)
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    expect(String(fetchMock.mock.calls[0][0])).toContain('from=0')
    expect(String(fetchMock.mock.calls[1][0])).toContain('from=2')
  })

  it('keeps the replay cursor across a same-identity sessionKey restart', async () => {
    const urls: string[] = []
    const fetchMock = vi.fn().mockImplementation((url: string) => {
      urls.push(String(url))
      const from = Number(
        new URL(String(url), 'http://fixture').searchParams.get('from'),
      )
      const frames = [1, 2].filter((seq) => seq >= from)
      const body = new ReadableStream<Uint8Array>({
        start(controller) {
          const encoder = new TextEncoder()
          for (const seq of frames) {
            controller.enqueue(
              encoder.encode(
                sse('output', { seq, stream: 'stdout', line: `line-${seq}` }),
              ),
            )
          }
        },
      })
      return Promise.resolve({ ok: true, body } as Response)
    })
    vi.stubGlobal('fetch', fetchMock)
    const seen: string[] = []
    const { rerender } = renderHook(
      ({ sessionKey }: { sessionKey: string }) =>
        useRunAttach({
          runRef: 'run-x',
          sessionKey,
          onFrame: (f) => seen.push(f.line),
        }),
      { initialProps: { sessionKey: 'running' } },
    )
    await waitFor(() => expect(seen).toEqual(['line-1', 'line-2']))
    rerender({ sessionKey: 'idle' })
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    expect(urls[0]).toContain('from=0')
    expect(urls[1]).toContain('from=3')
    expect(seen).toEqual(['line-1', 'line-2'])
  })

  /** A stream that stays open: the test sends on it as the engine would. */
  const openStreams = () => {
    const bodies: ReadableStreamDefaultController<Uint8Array>[] = []
    const aborted: boolean[] = []
    const fetchMock = vi.fn((_url: string, init?: RequestInit) => {
      const n = aborted.push(false) - 1
      init?.signal?.addEventListener('abort', () => {
        aborted[n] = true
      })
      return Promise.resolve({
        ok: true,
        body: new ReadableStream<Uint8Array>({
          start: (controller) => void bodies.push(controller),
        }),
      } as Response)
    })
    vi.stubGlobal('fetch', fetchMock)
    const send = (...events: string[]) =>
      act(async () =>
        bodies.at(-1)!.enqueue(new TextEncoder().encode(events.join(''))),
      )
    return { fetchMock, aborted, send, close: () => bodies.at(-1)!.close() }
  }
  const out = (seq: number) =>
    sse('output', { seq, stream: 'stdout', line: `line-${seq}` })

  // Every turn aborted the stream and opened another: «Connecting…», and the frames in bursts.
  it('keeps one stream open, and what it previews, while the run goes between its states', async () => {
    const { fetchMock, aborted, send } = openStreams()
    const seen: string[] = []
    const deltas: (AttachFrame | null)[] = []
    const statuses: string[] = []
    const onFrame = (f: AttachFrame) => seen.push(f.line)
    const onDelta = (f: AttachFrame | null) => deltas.push(f)
    const { rerender } = renderHook(
      ({ state }: { state: string }) => {
        const result = useRunAttach({
          runRef: 'run-x',
          sessionKey: 'stream-json:t0',
          state,
          onFrame,
          onDelta,
        })
        statuses.push(result.status)
        return result
      },
      { initialProps: { state: 'pending' } },
    )
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(statuses.at(-1)).toBe('open'))
    await send(out(1), sse('delta', { stream: 'stdout', line: 'partial' }))
    const opened = statuses.length
    const previewed = deltas.length
    for (const state of [
      'running',
      'waiting_approval',
      'running',
      'idle',
      'running',
    ])
      rerender({ state })
    await send(out(2))
    expect(seen).toEqual(['line-1', 'line-2'])
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(aborted).toEqual([false])
    expect(new Set(statuses.slice(opened))).toEqual(new Set(['open']))
    // The preview went only with the frame that ended it.
    expect(deltas.slice(previewed)).toEqual([null])
  })

  it('coalesces rapid delta frames to one animation frame and keeps only the latest preview', async () => {
    const rafQueue: FrameRequestCallback[] = []
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => {
      rafQueue.push(cb)
      return rafQueue.length
    })
    vi.stubGlobal('cancelAnimationFrame', (id: number) => {
      rafQueue[id - 1] = () => {}
    })
    const { fetchMock, send } = openStreams()
    const delivered: Array<string | null> = []
    renderHook(() =>
      useRunAttach({
        runRef: 'run-x',
        onFrame: () => {},
        onDelta: (f) => delivered.push(f ? f.line : null),
      }),
    )
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    delivered.length = 0
    // Send 10 deltas in a single frame: leading frame delivers immediately, remaining 9
    // coalesce into one pending preview flushed on the next animation frame.
    const burst = Array.from({ length: 10 }, (_, i) =>
      sse('delta', { stream: 'stdout', line: `chunk-${i + 1}` }),
    )
    await send(...burst)
    expect(delivered).toEqual(['chunk-1'])
    act(() => {
      rafQueue.shift()?.(16)
    })
    expect(delivered).toEqual(['chunk-1', 'chunk-10'])
    // An output frame cancels any queued delta so no stale preview arrives after it.
    await send(sse('delta', { stream: 'stdout', line: 'stale-preview' }))
    await send(out(1))
    act(() => {
      while (rafQueue.length) rafQueue.shift()?.(32)
    })
    expect(delivered.at(-1)).toBeNull()
    expect(delivered).not.toContain('stale-preview')
  })

  it('opens again when the process ended and another runs, once', async () => {
    const { fetchMock, send, close } = openStreams()
    const { result, rerender } = renderHook(
      ({ state, started }: { state: string; started: string }) =>
        useRunAttach({
          runRef: 'run-x',
          sessionKey: started,
          state,
          onFrame: () => {},
        }),
      { initialProps: { state: 'idle', started: 't0' } },
    )
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    await send(sse('end', { type: 'end' }))
    close()
    await waitFor(() => expect(result.current.ended).toBe(true))
    rerender({ state: 'stopped', started: 't0' })
    await act(async () => {})
    // It ended: nothing more to read.
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(result.current.ended).toBe(true)
    rerender({ state: 'running', started: 't1' })
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    await act(async () => {})
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('opens again at a change of state when nothing was bridged here before', async () => {
    const { fetchMock, send, close } = openStreams()
    const { result, rerender } = renderHook(
      ({ state }: { state: string }) =>
        useRunAttach({
          runRef: 'run-x',
          sessionKey: 'k',
          state,
          onFrame: () => {},
        }),
      { initialProps: { state: 'pending' } },
    )
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    await send(
      sse('notice', { type: 'notice', io_unavailable: 'not_live_on_node' }),
    )
    close()
    await waitFor(() =>
      expect(result.current.ioUnavailable).toBe('not_live_on_node'),
    )
    rerender({ state: 'running' })
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(result.current.ioUnavailable).toBeNull())
  })

  it('gives the frames that arrive together in one call, in order, before any other event', async () => {
    const calls: string[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        body: streamFrom(
          Array.from({ length: 500 }, (_, i) => out(i + 1)).join(''),
          out(501) + out(502) + sse('page', { earlier: true }),
          out(503) + sse('delta', { stream: 'stdout', line: 'p' }),
          sse('end', { type: 'end' }),
        ),
      } as Response),
    )
    let given = 0
    const { result } = renderHook(() =>
      useRunAttach({
        runRef: 'run-x',
        onFrame: () => calls.push('single'),
        onFrames: (frames) => {
          given += frames.length
          calls.push(`${frames[0]!.seq}-${frames.at(-1)!.seq}`)
        },
        onPage: () => calls.push('page'),
        onDelta: (f) => void (f && calls.push('delta')),
      }),
    )
    await waitFor(() => expect(result.current.ended).toBe(true))
    expect(given).toBe(503)
    expect(calls).not.toContain('single')
    expect(calls[0]).toBe('1-500')
    expect(calls.length).toBeLessThanOrEqual(6)
    expect(calls.indexOf('page')).toBeGreaterThan(
      calls.findIndex((c) => c.endsWith('-502')),
    )
    expect(calls.indexOf('delta')).toBeGreaterThan(
      calls.findIndex((c) => c.endsWith('-503')),
    )
  })

  it('reads again a burst that was never given when the attempt was replaced', async () => {
    const { fetchMock, send } = openStreams()
    const given: number[] = []
    const { rerender } = renderHook(
      ({ key }: { key: string }) =>
        useRunAttach({
          runRef: 'run-x',
          sessionKey: key,
          onFrame: () => {},
          onFrames: (frames) => given.push(...frames.map((f) => f.seq)),
        }),
      { initialProps: { key: 'a' } },
    )
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    await send(out(1))
    // Within a frame of the screen after a delivery, the next ones wait for one another.
    await send(out(2))
    rerender({ key: 'b' })
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    const from = Number(
      new URL(String(fetchMock.mock.calls[1]![0]), 'http://f').searchParams.get(
        'from',
      ),
    )
    expect(from).toBe(given.length + 1)
  })

  it('keeps the replay cursor across explicit retry after a typed notice', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const urls: string[] = []
    let n = 0
    const fetchMock = vi.fn().mockImplementation((url: string) => {
      urls.push(String(url))
      n += 1
      if (n === 1) {
        return Promise.resolve({
          ok: true,
          body: streamFrom(
            sse('output', { seq: 1, stream: 'stdout', line: 'a' }),
          ),
        } as Response)
      }
      if (n === 2) {
        return Promise.resolve({
          ok: true,
          body: streamFrom(
            sse('notice', {
              type: 'notice',
              io_unavailable: 'not_live_on_node',
            }),
          ),
        } as Response)
      }
      return new Promise(() => {})
    })
    vi.stubGlobal('fetch', fetchMock)
    const { result } = renderHook(() =>
      useRunAttach({ runRef: 'run-x', onFrame: () => {} }),
    )
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    await vi.advanceTimersByTimeAsync(1_000)
    await waitFor(() =>
      expect(result.current.ioUnavailable).toBe('not_live_on_node'),
    )
    act(() => {
      result.current.retry()
    })
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(3))
    expect(urls[0]).toContain('from=0')
    expect(urls[1]).toContain('from=2')
    expect(urls[2]).toContain('from=2')
  })

  it('does not treat an unknown io_unavailable classification as terminal', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const fetchMock = vi
      .fn()
      .mockImplementationOnce(() =>
        Promise.resolve({
          ok: true,
          body: streamFrom(
            sse('notice', {
              type: 'notice',
              io_unavailable: 'future-classification',
            }),
          ),
        } as Response),
      )
      .mockImplementation(() => new Promise(() => {}))
    vi.stubGlobal('fetch', fetchMock)
    const { result } = renderHook(() =>
      useRunAttach({ runRef: 'run-x', onFrame: () => {} }),
    )
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    await vi.advanceTimersByTimeAsync(1_000)
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    expect(result.current.ended).toBe(false)
    expect(result.current.ioUnavailable).toBeNull()
  })

  it('does not inherit cursor, transcript, or late callbacks across identity', async () => {
    const enc = new TextEncoder()
    const controllers: ReadableStreamDefaultController<Uint8Array>[] = []
    const fetchMock = vi.fn().mockImplementation(() => {
      const body = new ReadableStream<Uint8Array>({
        start(controller) {
          controllers.push(controller)
        },
      })
      return Promise.resolve({ ok: true, body } as Response)
    })
    vi.stubGlobal('fetch', fetchMock)

    const framesA: string[] = []
    const framesB: string[] = []
    const { rerender } = renderHook(
      ({
        runRef,
        onFrame,
      }: {
        runRef: string
        onFrame: (f: AttachFrame) => void
      }) => useRunAttach({ runRef, onFrame }),
      {
        initialProps: {
          runRef: 'run-a',
          onFrame: (f: AttachFrame) => framesA.push(f.line),
        },
      },
    )

    await waitFor(() => expect(controllers.length).toBe(1))
    controllers[0].enqueue(
      enc.encode(sse('output', { seq: 4, stream: 'stdout', line: 'from-a' })),
    )
    await waitFor(() => expect(framesA).toEqual(['from-a']))

    rerender({
      runRef: 'run-b',
      onFrame: (f: AttachFrame) => framesB.push(f.line),
    })
    await waitFor(() => expect(fetchMock.mock.calls.length).toBeGreaterThan(1))
    const lastUrl = String(fetchMock.mock.calls.at(-1)?.[0])
    expect(lastUrl).toContain('/runs/run-b/attach')
    expect(lastUrl).toContain('from=0')

    try {
      controllers[0].enqueue(
        enc.encode(sse('output', { seq: 5, stream: 'stdout', line: 'late-a' })),
      )
    } catch {
      /* aborted streams may reject a late enqueue */
    }
    await waitFor(() => expect(controllers.length).toBeGreaterThan(1))
    controllers[controllers.length - 1].enqueue(
      enc.encode(sse('output', { seq: 1, stream: 'stdout', line: 'from-b' })),
    )
    await waitFor(() => expect(framesB).toEqual(['from-b']))
    expect(framesA).toEqual(['from-a'])
    expect(framesB).not.toContain('from-a')
    expect(framesB).not.toContain('late-a')
  })

  it.each(['tenant', 'credential'] as const)(
    'drops late history, output, lag, notice and end after %s identity cleanup',
    async (identity) => {
      const controllers: ReadableStreamDefaultController<Uint8Array>[] = []
      const fetchMock = vi.fn().mockImplementation(() => {
        const body = new ReadableStream<Uint8Array>({
          start(controller) {
            controllers.push(controller)
          },
        })
        return Promise.resolve({ ok: true, body } as Response)
      })
      vi.stubGlobal('fetch', fetchMock)
      const deliveries: unknown[] = []
      const { result } = renderHook(() =>
        useRunAttach({
          runRef: 'run-x',
          onHistory: (line) => deliveries.push(line),
          onFrame: (f) => deliveries.push(f),
          onLag: (l) => deliveries.push(l),
          onNotice: (n) => deliveries.push(n),
          onEnd: () => deliveries.push('end'),
        }),
      )
      await waitFor(() => expect(controllers).toHaveLength(1))
      act(() => {
        if (identity === 'tenant') {
          useTenantStore.setState({ activeTenant: 't2' })
        } else {
          useSessionStore.getState().setSession({
            csrfToken: 'olvs_other',
            sessionId: 's1',
            expiresAt: '2099-01-01T00:00:00Z',
          })
        }
      })
      await waitFor(() => expect(controllers).toHaveLength(2))
      const encoder = new TextEncoder()
      try {
        controllers[0].enqueue(
          encoder.encode(
            sse('history', { line: 'late-history' }) +
              sse('output', { seq: 1, stream: 'stdout', line: 'late' }) +
              sse('lag', { type: 'lag', dropped: 5, next_seq: 9 }) +
              sse('notice', {
                type: 'notice',
                io_unavailable: 'not_live_on_node',
              }) +
              sse('end', { type: 'end' }),
          ),
        )
      } catch {
        /* aborted */
      }
      expect(deliveries).toEqual([])
      expect(result.current.ended).toBe(false)
      expect(result.current.ioUnavailable).toBeNull()
    },
  )
})

describe('isAttachIOUnavailable', () => {
  it('accepts only the two stable classifications', () => {
    expect(isAttachIOUnavailable('not_live_on_node')).toBe(true)
    expect(isAttachIOUnavailable('remote_control')).toBe(true)
    expect(
      isAttachIOUnavailable(
        'session is not live on this node; no bridged I/O stream',
      ),
    ).toBe(false)
    expect(isAttachIOUnavailable(undefined)).toBe(false)
    expect(isAttachIOUnavailable('other')).toBe(false)
  })
})
