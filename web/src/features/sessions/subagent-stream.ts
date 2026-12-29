// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useCallback, useEffect, useRef, useState } from 'react'
import {
  streamRefused,
  subscribeStream,
  type StreamStatus,
} from '@/features/shared'
import type { AttachFrame } from '@/lib/api/sessions/types'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'

/**
 * useSubagentStream follows the conversation of one agent a session's tool spawned, as the
 * tool writes it, and gives its lines as the frames the session's own conversation is folded
 * from (`conversation-frames.ts`).
 *
 * EVERY LINE ONCE, IN ORDER. The engine numbers each record of the agent's transcript and
 * says where the next one starts. The cursor is that number: a stream that was cut goes on
 * with `?after=<cursor>`, and a line below it is one already given. The cursor belongs to
 * the agent, the tenant and the credential; the caller keeps what it was given for as long
 * (the conversation is keyed by the same three).
 *
 * It ends when the agent does. An agent that runs again (its tool may send it another
 * message) is followed from where it stopped. The stream closes with the view that reads it.
 *
 * Fetch and not the browser's own EventSource, as every stream here: that one sends neither
 * the tenant nor the CSRF header (`features/shared/sse.ts`).
 */
export function useSubagentStream({
  runRef,
  agentId,
  running,
  onFrames,
  onEnd,
}: {
  runRef: string
  /** The agent to follow; none opens nothing. */
  agentId: string | undefined
  /** Whether the agent runs: one that runs again after its stream ended opens another. */
  running: boolean
  /** Takes the lines that arrive together in one call. */
  onFrames: (frames: AttachFrame[]) => void
  /** The agent, or its session, came to its end. */
  onEnd?: () => void
}): {
  status: StreamStatus
  ended: boolean
  /** Why there is no conversation: the tool keeps none for its agents, there is none here
   * for this person to read, or the engine refused to show it. */
  absent: 'unsupported' | 'missing' | 'refused' | null
  retry: () => void
} {
  const token = useSessionStore((s) => s.csrfToken)
  const credential = useSessionStore((s) => s.credentialGeneration)
  const tenant = useTenantStore((s) => s.activeTenant)
  const [status, setStatus] = useState<StreamStatus>('closed')
  const [ended, setEnded] = useState(false)
  const [absent, setAbsent] = useState<
    'unsupported' | 'missing' | 'refused' | null
  >(null)
  const [attempt, setAttempt] = useState(0)
  const retry = useCallback(() => setAttempt((n) => n + 1), [])
  const [wasRunning, setWasRunning] = useState(running)
  if (wasRunning !== running) {
    setWasRunning(running)
    if (running && ended) setAttempt((n) => n + 1)
  }
  const callbacks = useRef({ onFrames, onEnd })
  useEffect(() => {
    callbacks.current = { onFrames, onEnd }
  }, [onFrames, onEnd])

  const cursor = useRef({ of: '', next: 0 })
  const active = !!agentId && !!token
  useEffect(() => {
    if (!active || !agentId) return
    const of = [runRef, agentId, tenant ?? '', credential].join('\n')
    if (cursor.current.of !== of) cursor.current = { of, next: 0 }
    const at = cursor.current
    const controller = new AbortController()
    let cancelled = false
    let over = false
    // The lines of one read of the network are one update of the page.
    let burst: AttachFrame[] = []
    const flush = () => {
      if (cancelled || burst.length === 0) return
      const frames = burst
      burst = []
      callbacks.current.onFrames(frames)
    }
    const onMessage = (msg: { event: string; data: string }) => {
      if (cancelled) return
      let data: {
        transcript_supported?: unknown
        index?: unknown
        next?: unknown
        line?: unknown
        reason?: unknown
      }
      try {
        data = JSON.parse(msg.data)
      } catch {
        return // a malformed event must never crash the console
      }
      if (msg.event === 'meta') {
        if (data.transcript_supported === false) setAbsent('unsupported')
      } else if (msg.event === 'line') {
        if (typeof data.index !== 'number' || typeof data.line !== 'string')
          return
        if (data.index < at.next) return
        at.next = typeof data.next === 'number' ? data.next : data.index + 1
        if (
          burst.push({ seq: data.index, stream: 'stdout', line: data.line }) ===
          1
        )
          queueMicrotask(flush)
      } else if (msg.event === 'end') {
        flush()
        over = true
        if (data.reason === 'transcript_unavailable') setAbsent('missing')
        callbacks.current.onEnd?.()
      }
    }
    const follow = async () => {
      setEnded(false)
      setAbsent(null)
      let failures = 0
      while (!cancelled && !over) {
        setStatus('connecting')
        try {
          await subscribeStream({
            path: `/v1/m/sessions/runs/${encodeURIComponent(runRef)}/activity/agents/${encodeURIComponent(agentId)}/stream`,
            token,
            tenant,
            signal: controller.signal,
            query: { after: at.next ? String(at.next) : undefined },
            onOpen: () => {
              failures = 0
              if (!cancelled) setStatus('open')
            },
            onMessage,
          })
        } catch (err) {
          if (cancelled) return
          if (streamRefused(err)) {
            // 404 is «not here», for a session of somebody else as for an agent that never
            // wrote: neither is a fault to report.
            setAbsent(
              (err as { status?: number }).status === 404
                ? 'missing'
                : 'refused',
            )
            setStatus('closed')
            return
          }
          setStatus('error')
        }
        if (cancelled || over) break
        const delay = Math.min(1000 * 2 ** failures, 15_000)
        failures += 1
        await new Promise((resolve) => setTimeout(resolve, delay))
      }
      if (cancelled) return
      setStatus('closed')
      setEnded(true)
    }
    void follow()
    return () => {
      cancelled = true
      controller.abort()
      // Read and never given: the next stream of this agent reads them again.
      if (burst[0]) at.next = burst[0].seq
    }
  }, [active, runRef, agentId, token, tenant, credential, attempt])

  return { status: active ? status : 'closed', ended, absent, retry }
}
