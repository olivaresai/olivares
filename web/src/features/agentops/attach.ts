// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useCallback, useEffect, useRef, useState } from 'react'
import {
  streamRefused,
  subscribeStream,
  type StreamStatus,
} from '@/features/shared'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { runAttachPath } from '@/lib/api/sessions/api'
import {
  isAttachIOUnavailable,
  type AttachFrame,
  type AttachIOUnavailable,
  type AttachLag,
  type AttachNotice,
} from '@/lib/api/sessions/types'

/**
 * useRunAttach — the LOSS-FREE, cursor-aware attach to one operated session's bridged
 * I/O (GET /runs/{ref}/attach, SSE). It is deliberately NOT useLiveStream: an operated
 * session's output is SEQUENTIAL, so a dropped frame corrupts the transcript. Instead:
 *
 *  - it tracks a per-run sequence CURSOR and reconnects with `?from=<cursor>`, so a
 *    network blip resumes WITHOUT loss from the last frame seen (the server replays the
 *    ring from the cursor + live frames);
 *  - it dedupes by seq (a replay may re-send the boundary frame) — every `output` is
 *    delivered to `onFrame` exactly once, in order;
 *  - it surfaces the server's `lag` sentinel HONESTLY (onLag): when the ring evicted
 *    frames below the cursor, N frames are gone — never a silent "all good";
 *  - it relays lifecycle `notice` frames (onNotice — e.g. a remote-control
 *    "I/O relayed to Anthropic cloud, not bridged" sentinel) and the terminal `end`.
 *
 * On a clean `end` it stops reconnecting (the process I/O ended); a transport error
 * reconnects with capped backoff. A typed `io_unavailable` notice stops THIS attempt
 * without backoff and without marking the process ended — I/O was never bridged here.
 * A legacy notice without that field is not terminal. Callbacks are held by ref so
 * updating them does not restart the stream; a cancelled attempt never delivers them.
 *
 * The replay cursor belongs to the run+tenant+credential identity, not to one HTTP
 * attempt: an explicit retry or a same-identity process/transport restart resumes
 * with `?from=` and keeps seq dedupe. Only a new identity starts at from=0.
 *
 * ONE STREAM FOR AS LONG AS THE PROCESS RUNS. A session goes between idle, running and
 * waiting_approval at every turn, and the stream that carries its frames says nothing of
 * it: `state` never closes an open stream. It only opens another where the last one is
 * over: nothing was bridged here when it was read, or the process ended and runs again.
 *
 * A BURST IS ONE DELIVERY. With `onFrames`, the frames of one read of the network are given
 * together, and those that follow within a frame of the screen wait for it: a replay paints
 * a few times, not once a frame. Every other event comes after the frames before it.
 *
 * A long session pages: with `tail` a fresh attach opens on the last
 * `tail` buffered frames, `onPage` hears whether earlier ones are buffered, and
 * readAttachPage reads them a page at a time.
 */
export interface UseRunAttachOptions {
  runRef: string | null
  enabled?: boolean
  /** Names the process the stream reads (its transport, when it started): a change
   * restarts the attempt. The run's state is not part of it. */
  sessionKey?: string
  /** The run's state: a change opens a new attempt only where the last one is over. */
  state?: string
  onFrame: (frame: AttachFrame) => void
  /** Takes the frames that arrive together in one call, instead of `onFrame`. */
  onFrames?: (frames: AttachFrame[]) => void
  /** Replaceable live text; never advances the replay cursor. */
  onDelta?: (frame: AttachFrame | null) => void
  /** Opts into the stored conversation on attach at cursor zero: one line a record, given
   * whole once its last line arrived. A later snapshot replaces the earlier one. */
  onHistory?: (lines: string[]) => void
  /** The engine waits for the tool's home to read the stored conversation (a session's start
   * keeps it busy) and reads again: the view says it waits. Null once the wait is over (the
   * next event of the stream, whatever it is). */
  onHistoryWait?: (wait: { retryAfter: number; try: number } | null) => void
  onLag?: (lag: AttachLag) => void
  onNotice?: (notice: AttachNotice) => void
  onEnd?: () => void
  /** Opens a fresh attach on the last `tail` buffered frames. */
  tail?: number
  /** Whether the buffer holds frames before the ones a tail open sent. */
  onPage?: (earlier: boolean) => void
}

export interface UseRunAttachResult {
  status: StreamStatus
  /** True once the server signalled the I/O stream ended (process exited + drained). */
  ended: boolean
  /** Typed I/O-absence for this attempt; null unless a known classification arrived. */
  ioUnavailable: AttachIOUnavailable | null
  /** Start a new attempt on the same identity, keeping the replay cursor. */
  retry: () => void
}

/** The states a run's process is up in: after its stream ended, only these open another. */
const UP_STATES = new Set(['pending', 'running', 'idle', 'waiting_approval'])

/** Frames that follow a delivery this closely wait for one another: a frame at 60 Hz. */
const BURST_MS = 16

export function useRunAttach({
  runRef,
  enabled = true,
  sessionKey,
  state,
  onFrame,
  onFrames,
  onDelta,
  onHistory,
  onHistoryWait,
  onLag,
  onNotice,
  onEnd,
  tail,
  onPage,
}: UseRunAttachOptions): UseRunAttachResult {
  const token = useSessionStore((s) => s.csrfToken)
  const credentialGeneration = useSessionStore((s) => s.credentialGeneration)
  const tenant = useTenantStore((s) => s.activeTenant)
  const [status, setStatus] = useState<StreamStatus>('closed')
  const [ended, setEnded] = useState(false)
  const [ioUnavailable, setIoUnavailable] =
    useState<AttachIOUnavailable | null>(null)
  const [generation, setGeneration] = useState(0)
  const retry = useCallback(() => {
    setGeneration((g) => g + 1)
  }, [])

  // Stable callback refs so the stream effect doesn't restart on every render.
  const cbRef = useRef({
    onFrame,
    onFrames,
    onDelta,
    onHistory,
    onHistoryWait,
    onLag,
    onNotice,
    onEnd,
    onPage,
  })
  useEffect(() => {
    cbRef.current = {
      onFrame,
      onFrames,
      onDelta,
      onHistory,
      onHistoryWait,
      onLag,
      onNotice,
      onEnd,
      onPage,
    }
  }, [
    onFrame,
    onFrames,
    onDelta,
    onHistory,
    onHistoryWait,
    onLag,
    onNotice,
    onEnd,
    onPage,
  ])

  // Cursor owner is compared privately; the bearer is never placed in React
  // state, a key, or a log. credentialGeneration is the non-secret counter.
  const ownerKey = `${runRef ?? ''}\n${tenant ?? ''}\n${credentialGeneration}`
  const [owner, setOwner] = useState(ownerKey)
  const cursorRef = useRef(0)
  if (owner !== ownerKey) {
    setOwner(ownerKey)
    if (ended) setEnded(false)
    if (ioUnavailable !== null) setIoUnavailable(null)
    if (status !== 'closed') setStatus('closed')
  }
  // The state alone never touches an open stream. A change of process comes with its own
  // sessionKey, and both restart it once: they are one commit.
  const [seenState, setSeenState] = useState(state)
  if (seenState !== state) {
    setSeenState(state)
    if (ioUnavailable !== null || (ended && UP_STATES.has(state ?? '')))
      setGeneration((g) => g + 1)
  }
  // Reset the replay cursor after the identity commit, before the stream
  // effect (declaration order). Retry/sessionKey must NOT reset it.
  useEffect(() => {
    cursorRef.current = 0
  }, [ownerKey])

  const active = enabled && !!runRef && !!token
  const requestHistory = !!onHistory

  useEffect(() => {
    if (!active || !runRef) return
    const controller = new AbortController()
    let cancelled = false
    let attempt = 0
    let endReceived = false
    cbRef.current.onDelta?.(null)
    let unavailable: AttachIOUnavailable | null = null
    // The stored conversation comes as one history event per record, before every other
    // event of the attempt: the view folds it once, not once per record.
    let history: string[] | null = null
    // The engine said it waits for the tool's home before the history (history_wait).
    let historyWaiting = false
    const clearHistoryWaiting = () => {
      if (!historyWaiting) return
      historyWaiting = false
      cbRef.current.onHistoryWait?.(null)
    }
    const flushHistory = () => {
      const lines = history
      history = null
      if (lines && !cancelled) cbRef.current.onHistory?.(lines)
    }

    // Coalesce replaceable `delta` preview frames to at most one delivery per
    // animation frame (60 Hz): the first delta delivers immediately for 0 ms latency,
    // any burst within the same frame keeps only the latest preview, and an output
    // frame, end sentinel, or unmount cancels pending ticks cleanly.
    let pendingDelta: AttachFrame | null = null
    let deltaRaf: number | null = null
    const cancelDelta = () => {
      if (deltaRaf !== null && typeof cancelAnimationFrame === 'function')
        cancelAnimationFrame(deltaRaf)
      deltaRaf = null
      pendingDelta = null
    }
    const flushDelta = () => {
      deltaRaf = null
      if (cancelled) {
        pendingDelta = null
        return
      }
      const next = pendingDelta
      pendingDelta = null
      if (!next) return
      cbRef.current.onDelta?.(next)
      deltaRaf = requestAnimationFrame(flushDelta)
    }
    const giveDelta = (f: AttachFrame) => {
      if (typeof requestAnimationFrame !== 'function') {
        cbRef.current.onDelta?.(f)
        return
      }
      if (deltaRaf === null) {
        cbRef.current.onDelta?.(f)
        deltaRaf = requestAnimationFrame(flushDelta)
        return
      }
      pendingDelta = f
    }

    // The frames read and not given yet, for a caller that takes them together.
    let burst: AttachFrame[] = []
    let burstTimer: ReturnType<typeof setTimeout> | null = null
    let givenAt = Number.NEGATIVE_INFINITY
    const flushBurst = () => {
      if (burstTimer) clearTimeout(burstTimer)
      burstTimer = null
      if (burst.length === 0 || cancelled) return
      const frames = burst
      burst = []
      givenAt = performance.now()
      cancelDelta()
      cbRef.current.onDelta?.(null)
      cbRef.current.onFrames?.(frames)
    }
    const give = (f: AttachFrame) => {
      if (!cbRef.current.onFrames) {
        cancelDelta()
        cbRef.current.onDelta?.(null)
        cbRef.current.onFrame(f)
        return
      }
      burst.push(f)
      if (burst.length > 1) return
      // The rest of this read of the network comes before the microtask.
      if (performance.now() - givenAt >= BURST_MS) queueMicrotask(flushBurst)
      else burstTimer = setTimeout(flushBurst, BURST_MS)
    }

    const handle = (msg: { event: string; data: string }) => {
      if (cancelled) return
      const cb = cbRef.current
      if (msg.event !== 'history_wait') clearHistoryWaiting()
      if (msg.event !== 'history') flushHistory()
      if (msg.event !== 'output') flushBurst()
      switch (msg.event) {
        case 'history': {
          history ??= []
          try {
            const record = JSON.parse(msg.data) as { line?: unknown }
            if (typeof record.line === 'string') history.push(record.line)
          } catch {
            /* ignore malformed history without advancing the output cursor */
          }
          break
        }
        case 'history_wait': {
          try {
            const w = JSON.parse(msg.data) as {
              retry_after?: unknown
              try?: unknown
            }
            historyWaiting = true
            cb.onHistoryWait?.({
              retryAfter: typeof w.retry_after === 'number' ? w.retry_after : 0,
              try: typeof w.try === 'number' ? w.try : 0,
            })
          } catch {
            /* a malformed wait says nothing */
          }
          break
        }
        case 'delta': {
          try {
            const f = JSON.parse(msg.data) as AttachFrame
            if (f.stream === 'stdout' && typeof f.line === 'string')
              giveDelta(f)
          } catch {
            /* A lost preview is repaired by the final output frame. */
          }
          break
        }
        case 'output': {
          let f: AttachFrame
          try {
            f = JSON.parse(msg.data) as AttachFrame
          } catch {
            return // a malformed frame must never crash the console
          }
          if (typeof f.seq !== 'number' || f.seq < cursorRef.current) return
          cursorRef.current = f.seq + 1
          give(f)
          break
        }
        case 'page': {
          try {
            const page = JSON.parse(msg.data) as { earlier?: unknown }
            cb.onPage?.(page.earlier === true)
          } catch {
            /* ignore a malformed page */
          }
          break
        }
        case 'lag': {
          try {
            const lag = JSON.parse(msg.data) as AttachLag
            // Resume past the gap: the server told us where the stream continues.
            if (typeof lag.next_seq === 'number')
              cursorRef.current = lag.next_seq
            if (cancelled) return
            cb.onLag?.(lag)
          } catch {
            /* ignore a malformed sentinel */
          }
          break
        }
        case 'notice': {
          try {
            const notice = JSON.parse(msg.data) as AttachNotice
            if (isAttachIOUnavailable(notice.io_unavailable)) {
              unavailable = notice.io_unavailable
            }
            if (cancelled) return
            cb.onNotice?.(notice)
          } catch {
            /* ignore */
          }
          break
        }
        case 'end': {
          cancelDelta()
          cb.onDelta?.(null)
          endReceived = true
          if (cancelled) return
          cb.onEnd?.()
          break
        }
      }
    }

    const run = async () => {
      setEnded(false) // reset on (re)subscribe — inside the async runner, not the effect body
      setIoUnavailable(null)
      while (!cancelled && !endReceived && unavailable === null) {
        setStatus('connecting')
        // A history cut short by a dropped stream is read again whole on the reconnect.
        history = null
        try {
          await subscribeStream({
            path: runAttachPath(runRef),
            token,
            tenant,
            signal: controller.signal,
            query: {
              from: String(cursorRef.current),
              history: requestHistory ? '1' : undefined,
              tail: tail && cursorRef.current === 0 ? String(tail) : undefined,
            },
            onOpen: () => {
              attempt = 0
              setStatus('open')
            },
            onMessage: handle,
          })
          flushHistory()
          flushBurst()
          clearHistoryWaiting()
          // Server closed the stream. If it ended cleanly or I/O is absent, stop;
          // otherwise reconnect with the cursor.
          if (cancelled || endReceived || unavailable !== null) break
          setStatus('connecting')
        } catch (err) {
          clearHistoryWaiting()
          if (cancelled || (err as Error).name === 'AbortError') return
          flushBurst()
          setStatus('error')
          if (streamRefused(err)) return
        }
        if (cancelled || endReceived || unavailable !== null) break
        const delay = Math.min(1000 * 2 ** attempt, 15_000)
        attempt += 1
        await new Promise((r) => setTimeout(r, delay))
      }
      if (!cancelled) {
        setStatus('closed')
        if (endReceived) setEnded(true)
        if (unavailable !== null) setIoUnavailable(unavailable)
      }
    }
    void run()

    return () => {
      cancelled = true
      controller.abort()
      cancelDelta()
      clearHistoryWaiting()
      if (burstTimer) clearTimeout(burstTimer)
      // Read and never given: the next attempt of this run reads them again.
      if (burst[0]) cursorRef.current = burst[0].seq
    }
  }, [
    active,
    runRef,
    token,
    tenant,
    sessionKey,
    generation,
    requestHistory,
    tail,
  ])

  return {
    status: active ? status : 'closed',
    ended,
    ioUnavailable: active ? ioUnavailable : null,
    retry,
  }
}

/**
 * readAttachPage reads one page of a session's buffered output: the frames from
 * `from` up to `before`, and whether the buffer holds frames before them. It goes
 * through the attach route and its checks, and throws when the page did not end
 * (the stream dropped) or the request failed.
 */
export async function readAttachPage(opts: {
  runRef: string
  token: string | null
  tenant: string | null
  from: number
  before: number
  signal: AbortSignal
}): Promise<{ frames: AttachFrame[]; earlier: boolean }> {
  const frames: AttachFrame[] = []
  // Set by the page event; a closure assignment TypeScript would not see on a plain let.
  const end: { earlier: boolean | null } = { earlier: null }
  await subscribeStream({
    path: runAttachPath(opts.runRef),
    token: opts.token,
    tenant: opts.tenant,
    signal: opts.signal,
    query: { from: String(opts.from), before: String(opts.before) },
    onMessage: (msg) => {
      try {
        if (msg.event === 'output') {
          const f = JSON.parse(msg.data) as AttachFrame
          if (typeof f.seq === 'number' && f.seq < opts.before) frames.push(f)
        } else if (msg.event === 'page') {
          end.earlier =
            (JSON.parse(msg.data) as { earlier?: unknown }).earlier === true
        }
      } catch {
        /* a malformed frame must never crash the console */
      }
    },
  })
  if (end.earlier === null) throw new Error('the page did not end')
  return { frames, earlier: end.earlier }
}
