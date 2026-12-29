// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE NARRATIVE AS A CONVERSATION. Attach frames are mapped before they are
// painted: the default view is operator, assistant, tool, system, result. The
// raw line is one click away (inspect), never the row itself.
//
// AN AGENT'S CONVERSATION IS THE SAME ONE, from another stream (`agent`): the same rows, the
// same way of following the end. What belongs to the session alone (its message box, what was
// sent and queued, its task list, the sessions it delegated to, a fork) is not there; the
// request the session waits on is, since it may be this agent's.
import {
  Fragment,
  memo,
  type ClipboardEvent,
  type ReactNode,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react'
import {
  ArrowDown,
  CalendarClock,
  ChevronDown,
  GitFork,
  GitPullRequest,
  Pencil,
  Quote,
} from 'lucide-react'
import { useQueryClient, type QueryClient } from '@tanstack/react-query'
import { useVirtualizer } from '@tanstack/react-virtual'
import { useTranslation } from 'react-i18next'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import { MessageImages } from '@/features/agentops/attachment-ui'
import { readAttachPage, useRunAttach } from '@/features/agentops/attach'
import { readsNativeRecord } from '@/features/agentops/provider-contract'
import { useModelName } from '@/features/agentops/model-choices'
import { useTurnInterrupt } from '@/features/agentops/turn-interrupt'
import { EditFromHere } from './edit-from-here'
import { selectionMarkdown } from './selection-markdown'
import type { FromCheckpoint } from '@/features/agentops/run-create-dialog'
import type {
  ActivityAgentDTO,
  AttachFrame,
  RunDTO,
  RunQueueDTO,
} from '@/lib/api/sessions/types'
import { useOfflineGuard } from '@/components/ui/offline-actions'
import { CopyButton } from '@/components/ui/copy-button'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useNewSessionDialog } from '@/features/first-hour/new-session-store'
import { endsTurn, forkContext } from './session-context'
import { toast } from '@/components/ui/toaster'
import { useAuth } from '@/lib/auth/context'
import { formatDateTime, formatTimeOfDay } from '@/lib/format'
import { sessionDraftKey } from '@/lib/session-drafts'
import { isTypingTarget } from '@/lib/keybindings/model'
import { useOpensAtEdition } from '@/features/console/commercial-edition'
import { EDITION_SLOTS } from '@/features/edition-slots'
import '@/features/shared/i18n'
import { cn } from '@/lib/utils'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import {
  conversationCwd,
  conversationModel,
  foldConversationLine,
  frameFold,
  isQuiet,
  mapConversationFrames,
  type ConversationItem,
} from './conversation-frames'
import { ConversationApproval } from './conversation-approval'
import { ConversationOpenScope, openScope } from './conversation-open'
import {
  ConversationCard,
  ConversationTaskList,
  useThreadSend,
} from './conversation-cards'
import { systemFailed, systemText } from './conversation-text'
import {
  isRunning,
  KeyboardInspect,
  openOnWords,
  threadParts,
  type Part,
  TurnMeta,
  TurnRow,
  TurnTasks,
  WorkingLine,
  WorkRow,
} from './conversation-work'
import { MarkdownText } from './markdown-text'
import { samePlain } from './same-plain'
import { useSwitchLines, withSwitchLines } from './session-switches'
import {
  createConversationHrefResolver,
  FILE_LINK_PREFIX,
  parseMarkdown,
  parseSessionLinkHref,
  plainText,
  splitBareSessionRefs,
} from './markdown'
import { FileLinkChip } from './path-chip'
import { SessionLinkChip } from './session-link-chip'
import {
  delegatedAnchorMs,
  DelegatedChildCard,
  useDelegatedChildren,
  WaitingOnSubagentsBar,
} from './delegated-inline'
import {
  parseTriggerMessage,
  type ParsedTriggerMessage,
} from './trigger-message'
import { MessageBar, MessageRail } from './message-navigator'
import { useMessageNavigator } from './use-message-navigator'
import { hostBoundaryBlocked, isAsleepRun, isLiveRun } from './provenance'
import {
  sentTurnAt,
  settleTurns,
  useRunSentTurns,
  useSentTurns,
  wordsShown,
  type SentTurn,
} from './sent-turns'
import { useConversationTasks } from './use-conversation-tasks'
import { AgentSilence } from './agent-silence'
import { ReadsAgentContext } from './open-agent'
import { useSubagentStream } from './subagent-stream'
import { SelectionCite } from './selection-cite'
import {
  addDraftCitation,
  buildAssistantCitation,
  citationFromRange,
  citedPlainText,
  type AssistantCitation,
} from './citations'
import { CitedMessageText } from './citation-chips'
import './i18n'

/** Past this many frames read here, the oldest SETTLE_FRAMES join the folded base the stored conversation
 * starts: a frame then folds again only the frames after them, and no turn ever leaves the view. */
const MAX_FRAMES = 5000
const SETTLE_FRAMES = 2500
/** How long a block a person opened or closed takes to settle (the fold's own motion). */
const HOLD_MS = 400
/** A session opens on its last this many frames and reads earlier ones this many at a time: the engine
 * buffers up to 4096 frames or 8 MiB, and replaying all of them at every open is what a page avoids. */
const PAGE_FRAMES = 500
/** The side pane's Activity is read again at most this often while the tool writes. */
const ACTIVITY_REFRESH_MS = 1_500
/** Past this many rows a conversation keeps in the page only the rows near what is on screen, with a spacer for
 * the rest above and below: a long session's thousands of rows stay out of the document. Below it
 * every row is in the page, so the browser's own find reaches all of them. A row holds 10 to 40 elements, so
 * the whole of 80 rows stays well under the 3000 elements a long thread may hold (measured at 40 turns: 3357
 * with the limit at 500). */
const VIRTUAL_FROM = 80
const ROW_ESTIMATE_PX = 64
const TAIL_ROWS = 40

export function SessionConversation(
  props: Parameters<typeof ConversationBody>[0],
) {
  const tenant = useTenantStore((s) => s.activeTenant)
  const generation = useSessionStore((s) => s.credentialGeneration)
  return (
    <ConversationBody
      key={`${props.run.run_ref}\n${props.agent?.agent_id ?? ''}\n${tenant ?? ''}\n${generation}`}
      {...props}
    />
  )
}

type ThreadEntry = Part | { kind: 'delegated'; child: RunDTO }

function partTimestampMs(part: Part): number {
  const raw =
    part.kind === 'work' ? part.items[part.items.length - 1]?.at : part.item.at
  const ms = raw ? Date.parse(raw) : NaN
  return Number.isFinite(ms) ? ms : NaN
}

/** Interleaves delegated child session cards chronologically into conversation parts. */
function mergeDelegatedEntries(
  parts: readonly Part[],
  delegatedRuns: readonly RunDTO[],
): ThreadEntry[] {
  if (delegatedRuns.length === 0) return parts as ThreadEntry[]
  const anchored = delegatedRuns
    .map((child) => ({
      child,
      at: delegatedAnchorMs(child),
    }))
    .sort((a, b) => a.at - b.at)
  const out: ThreadEntry[] = []
  let nextChild = 0
  for (const part of parts) {
    const ms = partTimestampMs(part)
    if (Number.isFinite(ms)) {
      while (nextChild < anchored.length && anchored[nextChild]!.at <= ms) {
        out.push({ kind: 'delegated', child: anchored[nextChild]!.child })
        nextChild++
      }
    }
    out.push(part)
  }
  while (nextChild < anchored.length) {
    out.push({ kind: 'delegated', child: anchored[nextChild]!.child })
    nextChild++
  }
  return out
}

const queueRevisions = new WeakMap<QueryClient, number>()

function sameKey(a: readonly unknown[], b: readonly unknown[]): boolean {
  return a.length === b.length && a.every((v, i) => v === b[i])
}

/** Reads the cached queued message count for `runRef` without issuing a duplicate polling query. */
function useCachedQueueCount(
  queryClient: QueryClient,
  tenant: string | null,
  runRef: string,
): number {
  const targetKey = useMemo(
    () => agentOpsKeys.runQueue(tenant, runRef),
    [tenant, runRef],
  )
  const subscribe = useCallback(
    (onStoreChange: () => void) =>
      queryClient.getQueryCache().subscribe((event) => {
        if (!sameKey(event.query.queryKey, targetKey)) return
        queueRevisions.set(
          queryClient,
          (queueRevisions.get(queryClient) ?? 0) + 1,
        )
        onStoreChange()
      }),
    [queryClient, targetKey],
  )
  const getSnapshot = useCallback(
    () => queueRevisions.get(queryClient) ?? 0,
    [queryClient],
  )
  const revision = useSyncExternalStore(subscribe, getSnapshot, () => 0)
  if (revision < 0) return 0
  const data = queryClient.getQueryData<RunQueueDTO>(targetKey)
  return data?.items.length ?? 0
}

/** The session's own message box, as the work surface draws it for this conversation:
 * the field a quote, the first message and a notice's Continue give the keyboard to. */
function messageBox(
  composerId: string | undefined,
  draftKey: string | null,
): HTMLTextAreaElement | null {
  const field = composerId ? document.getElementById(composerId) : null
  if (!(field instanceof HTMLTextAreaElement)) return null
  return field.dataset.sessionDraftKey === draftKey ? field : null
}

function ConversationBody({
  run,
  selectedId,
  onInspect,
  onFolder,
  onUnknownFrames,
  onModel,
  composerId,
  onFirstMessage,
  lead,
  agent,
}: {
  run: RunDTO
  selectedId?: string | null
  onInspect?: (item: ConversationItem) => void
  /** The folder the tool's own first frame names, for the Context pane to say. */
  onFolder?: (cwd: string | null) => void
  /** The raw frames this console does not read, for Details › Technical details. */
  onUnknownFrames?: (frames: readonly string[]) => void
  /** The model the session's own turns run on now, for the header to say. */
  onModel?: (model: string | null) => void
  /** The work surface's own field; a preview without a composer only offers copying. */
  composerId?: string
  /** Told whether the session waits for its first message: the composer then asks for it. */
  onFirstMessage?: (runRef: string, asks: boolean) => void
  /** False where another conversation on the page has the one orange button and the key. */
  lead?: boolean
  /** One agent of the session's tool, whose own conversation this is. */
  agent?: ActivityAgentDTO
}) {
  const own = !agent
  const { t } = useTranslation('sessions')
  const modelName = useModelName(run.provider_profile_ref)
  const { t: tShared } = useTranslation('shared')
  // The frames read here: the settled ones, folded once into the base, and the newest, folded on every frame.
  const [read, setRead] = useState<{
    settled: AttachFrame[]
    frames: AttachFrame[]
  }>({ settled: [], frames: [] })
  const { settled, frames } = read
  // The block being written, and when it began: each delta holds the whole of it so far.
  const [delta, setDelta] = useState<{
    line: string
    since?: string
  } | null>(null)
  // The stored conversation before the frames read here: every earlier turn, from the tool's own record.
  const [history, setHistory] = useState<string[]>([])
  // The engine waits for the tool's home to read the stored conversation (attach.ts).
  const [historyWaiting, setHistoryWaiting] = useState(false)
  const onHistory = useCallback((lines: string[]) => {
    setHistoryWaiting(false)
    setHistory(lines)
  }, [])
  const onHistoryWait = useCallback(
    (wait: { retryAfter: number; try: number } | null) =>
      setHistoryWaiting(wait !== null),
    [],
  )
  const [dropped, setDropped] = useState(0)
  // Whether the engine buffers frames before the first one here, and a page being read or failed.
  const [earlier, setEarlier] = useState(false)
  const [paging, setPaging] = useState<'reading' | 'failed' | null>(null)
  const generation = useSessionStore((s) => s.credentialGeneration)
  const tenant = useTenantStore((s) => s.activeTenant)
  const { activeTenant, principal, can } = useAuth()
  const draftKey = sessionDraftKey(activeTenant, principal, run.run_ref)
  const canQuote = own && can('sessions:run:write')
  // One function while the composer, the draft and the identity stay: the rows are memoized, and a new function on
  // every frame would paint them all again. Adds a compact inline citation chip to the composer.
  const cite = useMemo(
    () =>
      composerId && draftKey && canQuote
        ? (citation: AssistantCitation) => {
            if (
              useSessionStore.getState().credentialGeneration !== generation ||
              useTenantStore.getState().activeTenant !== tenant
            )
              return
            addDraftCitation(draftKey, citation)
            // React paints the new citation chip before the caret moves. A different signed-in owner
            // or conversation must never receive this deferred focus.
            requestAnimationFrame(() => {
              const field = messageBox(composerId, draftKey)
              if (!field) return
              field.focus()
              field.setSelectionRange(field.value.length, field.value.length)
            })
          }
        : undefined,
    [composerId, draftKey, canQuote, generation, tenant],
  )
  const ownerKey = `${run.run_ref}\n${tenant ?? ''}\n${generation}`
  // The rows a person opened in this session, kept for the reload.
  const openRows = openScope(
    tenant,
    agent ? `${run.run_ref}/${agent.tool_use_id}` : run.run_ref,
  )
  const scrollRef = useRef<HTMLDivElement | null>(null)
  const [autoscroll, setAutoscroll] = useState(true)
  const [unreadAnchor, setUnreadAnchor] = useState<{
    key: string | null
    count: number
  } | null>(null)
  const entriesMetaRef = useRef<{ lastKey: string | null; count: number }>({
    lastKey: null,
    count: 0,
  })

  // Whatever the tool writes may change what it is doing: the Activity tab reads it again,
  // once per burst of frames, and only while that tab is open (an inactive query is only
  // marked stale).
  const queryClient = useQueryClient()
  const activityTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const runRef = run.run_ref
  useEffect(
    () => () => {
      if (activityTimer.current) clearTimeout(activityTimer.current)
      activityTimer.current = null
    },
    [runRef],
  )
  // Frames that arrive together are one update of the page, however many they are.
  const onFrames = useCallback(
    (arrived: AttachFrame[]) => {
      setRead(({ settled, frames }) => {
        const all = [...frames, ...arrived]
        const over = Math.ceil((all.length - MAX_FRAMES) / SETTLE_FRAMES)
        if (over <= 0) return { settled, frames: all }
        const cut = over * SETTLE_FRAMES
        return {
          settled: [...settled, ...all.slice(0, cut)],
          frames: all.slice(cut),
        }
      })
      if (activityTimer.current) return
      activityTimer.current = setTimeout(() => {
        activityTimer.current = null
        void queryClient.invalidateQueries({
          queryKey: agentOpsKeys.runActivity(tenant, runRef),
        })
      }, ACTIVITY_REFRESH_MS)
    },
    [queryClient, tenant, runRef],
  )
  const onFrame = useCallback((f: AttachFrame) => onFrames([f]), [onFrames])
  const onDelta = useCallback(
    (f: AttachFrame | null) =>
      setDelta((was) =>
        f ? { line: f.line, since: was ? was.since : f.at } : null,
      ),
    [],
  )
  const onLag = useCallback((lag: { dropped: number }) => {
    setDropped((d) => d + lag.dropped)
  }, [])

  const isRemote = run.transport === 'remote-control'
  const attached = useRunAttach({
    runRef: run.run_ref,
    enabled: own && !isRemote,
    // The process, never the turn: idle and running come and go on one stream (attach.ts).
    sessionKey: [run.transport, run.started_at].join(':'),
    state: run.state,
    onFrame,
    onFrames,
    onDelta,
    onHistory,
    onHistoryWait,
    onLag,
    tail: PAGE_FRAMES,
    onPage: setEarlier,
  })
  const followed = useSubagentStream({
    runRef: run.run_ref,
    agentId: agent?.agent_id,
    running: agent?.state === 'running',
    onFrames,
    // The agent's last word changes what the session says of it: read it now.
    onEnd: useCallback(
      () =>
        void queryClient.invalidateQueries({
          queryKey: agentOpsKeys.runActivity(tenant, runRef),
        }),
      [queryClient, tenant, runRef],
    ),
  })
  const { status, ended } = own ? attached : followed

  // Protocol bookkeeping (handshakes, replies, lifecycle notifications) is no row: it read
  // "Protocol frames: N" between every turn and told nothing. Every frame stays one command
  // away under "In a terminal" (`session follow -o json`); a protocol error is still shown.
  // A long session's history is thousands of records: it is folded once, and each frame on top of it, once. What is
  // being written is folded on top of that at every delta, and nothing under it again.
  // ponytail: a fold copies the item list per line (quadratic); fine to some ten thousand records, fold in
  // place when sessions longer than that open slowly.
  const stored = useMemo(() => mapConversationFrames(history), [history])
  const restored = useMemo(
    () =>
      mapConversationFrames(
        settled.map((f) => f.line),
        settled.map((f) => f.at),
        settled.map((f) => f.seq),
        stored,
      ),
    [settled, stored],
  )
  const [foldFrames] = useState(frameFold)
  const folded = useMemo(
    () => foldFrames(restored, frames),
    [foldFrames, restored, frames],
  )
  // What the thread says without the block being written: what only a whole frame changes
  // (the messages sent, the folder, the model, the raw frames) reads this one.
  const told = useMemo(() => folded.filter(hasRow), [folded])
  const items = useMemo(
    () =>
      delta
        ? foldConversationLine(folded, delta.line, delta.since).filter(hasRow)
        : told,
    [folded, told, delta],
  )
  const contextItems = useRef(items)
  useLayoutEffect(() => {
    contextItems.current = items
  }, [items])
  // FORK FROM HERE, and EDIT FROM HERE, which forks at a sent message. The new session's
  // first input is the turns through `end` (none before the first message), then the
  // edited words (`next`) as they are; it throws where the conversation cannot carry them.
  // `from` is the turn whose files the new session starts with, when the person chose them.
  const forkMessage = useCallback(
    (end: string | undefined, next?: string) => {
      if (earlier || dropped) throw new Error('incomplete context')
      const context = end
        ? forkContext(run.run_ref, contextItems.current, end)
        : undefined
      return [context, next].filter(Boolean).join('\n\n')
    },
    [run.run_ref, earlier, dropped],
  )
  const fork = useCallback(
    (end: string | undefined, next?: string, from?: FromCheckpoint) => {
      if (
        useSessionStore.getState().credentialGeneration !== generation ||
        useTenantStore.getState().activeTenant !== tenant
      )
        return
      try {
        useNewSessionDialog.getState().openAdvanced({
          message: forkMessage(end, next),
          workspaceRef: run.workspace_ref,
          profileRef: run.provider_profile_ref,
          driver: run.provider_driver,
          model: run.model_ref,
          effort: run.effort,
          runOn: run.run_on,
          fromCheckpoint: from,
        })
      } catch {
        toast.error(t('context.readFailed'))
      }
    },
    [run, generation, tenant, forkMessage, t],
  )
  // EDIT FROM HERE on a message the person sent: the dialog below, then the fork at it.
  const [editing, setEditing] = useState<{
    id: string
    text: string
    inputId?: string
    end?: string
  } | null>(null)
  const forks = canQuote && can('sessions:output:read')
  const edit = useMemo(
    () =>
      forks
        ? (sent: ConversationItem) => {
            const before = contextItems.current
            const at = before.findIndex((i) => i.id === sent.id)
            // The fork ends at the turn before the message; the first has none.
            const end = before.slice(0, at).findLast(endsTurn)?.id
            // Said before the person edits: a fork that cannot be made loses nothing.
            try {
              forkMessage(end)
            } catch {
              toast.error(t('context.readFailed'))
              return
            }
            setEditing({
              id: sent.id,
              text: sent.text ?? '',
              inputId: sent.input_id,
              end,
            })
          }
        : undefined,
    [forks, forkMessage, t],
  )
  // The first message the console sent, until the tool shows it itself.
  const runSent = useRunSentTurns(run.run_ref)
  const sent = own ? runSent : undefined
  const { pending, echoed } = useMemo(
    () => (sent ? settleTurns(told, sent) : { pending: [], echoed: [] }),
    [told, sent],
  )
  const frameCwd = useMemo(() => conversationCwd(told), [told])
  useEffect(() => {
    onFolder?.(frameCwd ?? null)
    return () => onFolder?.(null)
  }, [frameCwd, onFolder])
  // A frame this console does not read is no row: its raw text goes to Details › Technical
  // details, told once per change and not once per frame.
  const unknownKey = useMemo(
    () =>
      JSON.stringify(
        told
          .filter((item) => item.kind === 'unknown')
          .map((item) => item.raw.join('\n')),
      ),
    [told],
  )
  const unknownFrames = useMemo(
    () => JSON.parse(unknownKey) as string[],
    [unknownKey],
  )
  useEffect(() => {
    onUnknownFrames?.(unknownFrames)
    return () => onUnknownFrames?.([])
  }, [unknownFrames, onUnknownFrames])
  const frameModel = useMemo(() => conversationModel(told), [told])
  useEffect(() => {
    onModel?.(frameModel ?? null)
    return () => onModel?.(null)
  }, [frameModel, onModel])

  // Where the console last put or saw the view: a scroll event that finds it there was not
  // the person's (onScroll).
  const topRef = useRef(0)
  const prevPendingCount = useRef(pending.length)
  // A brand-new message sent by the user always snaps back to the bottom of the thread
  // synchronously on frame 0 so optimistic sends are immediately visible.
  useLayoutEffect(() => {
    const grew = pending.length > prevPendingCount.current
    prevPendingCount.current = pending.length
    if (!autoscroll && !grew) return
    if (grew) {
      setAutoscroll(true)
      setUnreadAnchor(null)
    }
    const el = scrollRef.current
    if (!el) return
    el.scrollTop = el.scrollHeight
    topRef.current = el.scrollTop
  }, [items, pending, autoscroll])
  // Leaves the end: what comes from now on is counted, not scrolled to.
  const stopFollowing = useCallback(() => {
    setAutoscroll(false)
    setUnreadAnchor(
      (prev) =>
        prev ?? {
          key: entriesMetaRef.current.lastKey,
          count: entriesMetaRef.current.count,
        },
    )
  }, [])
  // A BLOCK THE PERSON OPENS OR CLOSES HOLDS ITS PLACE for as long as it takes to: following
  // the end through it carried the line they pressed out of the view.
  const heldRef = useRef(Number.NEGATIVE_INFINITY)
  const holdOpened = useCallback((e: { target: EventTarget }) => {
    if (
      e.target instanceof Element &&
      e.target.closest('summary, button[aria-expanded]')
    )
      heldRef.current = performance.now() + HOLD_MS
  }, [])
  // WHAT GROWS AFTER A FRAME is followed too: the request card that loads after the
  // transcript. So is a view that gets shorter, when the terminal opens under it or the
  // message box takes another line: its end went below the edge and nothing brought it back.
  // Only while the person follows the end.
  const columnRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const el = scrollRef.current
    const column = columnRef.current
    if (!autoscroll || !el || !column || typeof ResizeObserver !== 'function')
      return
    const follow = new ResizeObserver(() => {
      // The person opened or closed a block: it stays under the pointer, and the view stops
      // following an end the block pushed away.
      if (performance.now() < heldRef.current) {
        topRef.current = el.scrollTop
        if (el.scrollHeight - el.scrollTop - el.clientHeight >= 24)
          stopFollowing()
        return
      }
      el.scrollTop = el.scrollHeight
      topRef.current = el.scrollTop
    })
    follow.observe(column)
    follow.observe(el)
    return () => follow.disconnect()
  }, [autoscroll, stopFollowing])

  // AN EARLIER PAGE goes above the rows already read, and the row the person was on stays where it was.
  const pageRef = useRef<AbortController | null>(null)
  const anchorRef = useRef<number | null>(null)
  useEffect(() => () => pageRef.current?.abort(), [ownerKey])
  useLayoutEffect(() => {
    const el = scrollRef.current
    if (anchorRef.current === null || !el) return
    el.scrollTop = el.scrollHeight - anchorRef.current
    anchorRef.current = null
  }, [read])
  const firstSeq = (settled[0] ?? frames[0])?.seq
  const showEarlier = async () => {
    if (firstSeq === undefined) return
    pageRef.current?.abort()
    const controller = new AbortController()
    pageRef.current = controller
    setPaging('reading')
    setAutoscroll(false)
    try {
      const page = await readAttachPage({
        runRef,
        token: useSessionStore.getState().csrfToken,
        tenant: useTenantStore.getState().activeTenant,
        from: Math.max(1, firstSeq - PAGE_FRAMES),
        before: firstSeq,
        signal: controller.signal,
      })
      if (controller.signal.aborted) return
      const el = scrollRef.current
      anchorRef.current = el ? el.scrollHeight - el.scrollTop : null
      // Above every frame read here: a page is settled at once.
      setRead(({ settled, frames }) => ({
        settled: [
          ...page.frames.filter(
            (f) => f.seq < ((settled[0] ?? frames[0])?.seq ?? Infinity),
          ),
          ...settled,
        ],
        frames,
      }))
      setEarlier(page.earlier)
      setPaging(null)
    } catch {
      if (!controller.signal.aborted) setPaging('failed')
    } finally {
      if (pageRef.current === controller) pageRef.current = null
    }
  }

  // Back to the end, and following it again (T3's "Scroll to end").
  const jumpToLatest = useCallback(() => {
    const el = scrollRef.current
    if (el) el.scrollTop = el.scrollHeight
    setAutoscroll(true)
    setUnreadAnchor(null)
  }, [])
  // Debounce showing the "Jump to latest" pill by 150ms so transient layout growth
  // (e.g. expanding a work fold or switching threads) never flashes it.
  const [showJumpPill, setShowJumpPill] = useState(false)
  useEffect(() => {
    if (autoscroll) {
      setShowJumpPill(false)
      return
    }
    const timer = setTimeout(() => setShowJumpPill(true), 150)
    return () => clearTimeout(timer)
  }, [autoscroll])

  const onScroll = useCallback(() => {
    const el = scrollRef.current
    if (!el) return
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 24
    // The event of the console's own scroll to the end comes a frame later; a row measured
    // in that frame puts the end below the view without moving it. Only a view that moved
    // leaves the end, and the follow then catches the row up.
    const moved = el.scrollTop !== topRef.current
    topRef.current = el.scrollTop
    if (atBottom) {
      setAutoscroll(true)
      setUnreadAnchor(null)
    } else if (moved) stopFollowing()
  }, [stopFollowing])

  // The message index is read again when the person has sent another message, not on
  // every burst of output: each read is a scan of the tool's transcript.
  const sentCount = useMemo(
    () => told.filter((item) => item.kind === 'operator').length,
    [told],
  )
  // A note the tool has shown is forgotten: its own row tells it from now on.
  useEffect(() => {
    if (echoed.length) useSentTurns.getState().drop(runRef, echoed)
  }, [echoed, runRef])
  // A message sent from now on is echoed by a frame after the newest one shown here
  //. Nothing is said before a frame arrives: after a remount, the newest frame
  // the session showed before is still the right place.
  const newestSeq = frames.length ? frames[frames.length - 1]!.seq : undefined
  const said = useMemo(() => wordsShown(told), [told])
  useEffect(() => {
    if (own && newestSeq !== undefined)
      useSentTurns.getState().see(runRef, newestSeq, said)
  }, [own, runRef, newestSeq, said])
  const sentSeen = useRef({ runRef, sentCount })
  useEffect(() => {
    const seen = sentSeen.current
    sentSeen.current = { runRef, sentCount }
    if (seen.runRef !== runRef || seen.sentCount === sentCount) return
    void queryClient.invalidateQueries({
      queryKey: agentOpsKeys.runMessages(tenant, runRef),
    })
  }, [runRef, sentCount, tenant, queryClient])

  // The person's messages as a rail and a panel. A jump leaves the newest output
  // behind: following it again is the person scrolling back down.
  // The navigator reaches a row that is not in the page by asking for it first.
  const revealRef = useRef<(itemId: string) => Promise<void>>(async () => {})
  const messages = useMessageNavigator({
    runRef,
    // A legacy run names no driver: the engine answers for it, as it always did.
    enabled: own && (!run.provider_driver || readsNativeRecord(run)),
    items,
    scrollRef,
    onJump: stopFollowing,
    reveal: useCallback((itemId: string) => revealRef.current(itemId), []),
  })

  // THE THREAD AS IT READS: the calls between two replies fold into one row, a
  // subagent's calls into its Agent row, and the calls of the last row, while they run,
  // are one live line with their clock.
  const tasks = useConversationTasks(run, tenant)
  const authoritativeTodos =
    own && !tasks.isError && tasks.data?.transcript === 'read'
  // A record this console does not read is a quiet row of the work it came with, never
  // dropped. A call the session waits on the person's approval for says so
  // where it is: the last call that has not answered.
  const awaitsApproval =
    own && (run.state === 'waiting_approval' || !!run.pending_approval_ref)
  const switches = useSwitchLines(run, own)
  const parts = useMemo(() => {
    const shown = awaitsApproval ? withApprovalWait(items) : items
    return threadParts(withSwitchLines(shown, switches), authoritativeTodos)
  }, [items, authoritativeTodos, awaitsApproval, switches])
  const children = useDelegatedChildren(run)
  const delegated = own ? children : NO_DELEGATED
  const entries = useMemo(
    () => mergeDelegatedEntries(parts, delegated.all),
    [parts, delegated.all],
  )
  useLayoutEffect(() => {
    entriesMetaRef.current = {
      lastKey: entries.length ? entryKey(entries[entries.length - 1]!) : null,
      count: entries.length,
    }
  }, [entries])
  const queued = useCachedQueueCount(queryClient, activeTenant, run.run_ref)
  const queuedCount = own ? queued : 0
  const unreadCount = useMemo(() => {
    if (autoscroll || unreadAnchor === null) return 0
    if (unreadAnchor.key !== null) {
      const idx = entries.findLastIndex(
        (entry) => entryKey(entry) === unreadAnchor.key,
      )
      if (idx >= 0) return Math.max(0, entries.length - 1 - idx)
    }
    return Math.max(0, entries.length - unreadAnchor.count)
  }, [autoscroll, unreadAnchor, entries])
  const conversationResolveHref = useMemo(
    () => createConversationHrefResolver(run.workspace_path),
    [run.workspace_path],
  )
  const renderConversationLink = useCallback(
    (href: string, children: ReactNode, rawLabel?: string): ReactNode => {
      if (parseSessionLinkHref(href)) {
        return (
          <SessionLinkChip href={href} label={children} rawLabel={rawLabel} />
        )
      }
      if (href.startsWith(FILE_LINK_PREFIX)) {
        return <FileLinkChip href={href} labelText={rawLabel} />
      }
      return null
    },
    [],
  )
  const renderConversationText = useCallback((text: string): ReactNode => {
    if (!text.includes('osn_')) return text
    const segments = splitBareSessionRefs(text)
    if (segments.length === 1 && segments[0]!.kind === 'text') return text
    return segments.map((seg, i) =>
      seg.kind === 'text' ? (
        <Fragment key={i}>{seg.value}</Fragment>
      ) : (
        <SessionLinkChip key={i} href={seg.ref} />
      ),
    )
  }, [])
  const atWork = (agent ? agent.state : run.state) === 'running'
  const live = (agent ? atWork : isLiveRun(run)) && !ended
  const last = parts[parts.length - 1]
  const lastReplyId = parts.findLast(
    (part): part is Extract<Part, { kind: 'item' }> =>
      part.kind === 'item' && part.item.kind === 'assistant',
  )?.item.id
  const streamingReplyId =
    delta !== null &&
    last?.kind === 'item' &&
    last.item.kind === 'assistant' &&
    !last.turn &&
    last.item !== told[told.length - 1]
      ? last.item.id
      : undefined
  // Map each finished assistant message to its enclosing turn-ending item so Fork sits
  // crisply beside Copy and Reply at the foot of assistant replies. Computed in O(N) from
  // `told` (never `items`), so streaming delta frames never re-scan the thread.
  const assistantForkEnds = useMemo(() => {
    const map = new Map<string, string>()
    let endId: string | undefined
    for (let i = told.length - 1; i >= 0; i--) {
      const it = told[i]!
      if (it.kind === 'operator') {
        endId = undefined
      } else {
        if (it.kind === 'assistant' && endId !== undefined)
          map.set(it.id, endId)
        if (endsTurn(it)) endId = it.id
      }
    }
    return map
  }, [told])
  // A card or a notice is answered from the thread while the session takes a message,
  // the person may write to it, and nothing they sent comes after it.
  const answerable = (item: ConversationItem) =>
    own &&
    (run.state === 'running' || run.state === 'idle') &&
    !ended &&
    can('sessions:run:write') &&
    pending.length === 0 &&
    !run.pending_approval_ref &&
    !items
      .slice(items.indexOf(item) + 1)
      .some((later) => later.kind === 'operator')
  const runningNow =
    live && last?.kind === 'work' ? last.items.filter(isRunning) : []
  // NO TURN YET, on a session that takes one: the thread asks for the first message, and
  // the session's own message box takes the keyboard once, unless the person has it
  // somewhere (a row of the list they move through keeps it).
  const firstMessage =
    own &&
    items.length === 0 &&
    pending.length === 0 &&
    !hostBoundaryBlocked(run) &&
    status === 'open' &&
    run.state === 'idle'
  const askedFirst = useRef<string | null>(null)
  useEffect(() => {
    if (!firstMessage || askedFirst.current === run.run_ref) return
    const field = messageBox(composerId, draftKey)
    if (!field) return
    askedFirst.current = run.run_ref
    const held = document.activeElement
    if (!held || held === document.body) field.focus()
  }, [firstMessage, composerId, run.run_ref, draftKey])
  // The words that ask for it are the composer's placeholder, not a line in the thread.
  useEffect(() => {
    if (!onFirstMessage) return
    onFirstMessage(run.run_ref, firstMessage)
    return () => onFirstMessage(run.run_ref, false)
  }, [onFirstMessage, run.run_ref, firstMessage])
  // A notice's line went: its act is gone, and the keyboard goes to the message box.
  const toMessageBox = useCallback(
    () => messageBox(composerId, draftKey)?.focus(),
    [composerId, draftKey],
  )
  const turn = useTurnInterrupt(run)
  // The pane this conversation is in, with its composer; the session sheet is a dialog,
  // whose Escape closes it, so there is none there and Escape interrupts nothing.
  const [pane, setPane] = useState<Element | null>(null)
  const rootRef = useCallback((node: HTMLDivElement | null) => {
    setPane(node?.closest('section[data-focused]') ?? null)
  }, [])
  // A TURN WITH NO CALL RUNNING (the model thinking or writing) still works: from the message
  // that started it until its result. "running" alone is not enough: a run stays running
  // for a while after its last turn ended.
  const lastAsked = items.findLastIndex((item) => item.kind === 'operator')
  const lastResult = items.findLastIndex((item) => item.kind === 'result')
  // A sent message the tool never shows still ends at the result after it: any result for
  // a launch's first message, one from a later frame for a message sent from the bar.
  const resultSeq = items[lastResult]?.seq
  const asking = pending.some(
    (t) =>
      lastResult < 0 ||
      (t.after !== undefined &&
        (resultSeq === undefined || resultSeq <= t.after)),
  )
  const working =
    live &&
    atWork &&
    runningNow.length === 0 &&
    (asking || lastAsked > lastResult)
  const workingSince = asking ? undefined : items[lastAsked]?.at
  // THE NEWEST WORK OF A TURN THAT WORKS shows its steps by itself (WorkRow): from the sent
  // message to the result, while a call runs or the reasoning arrives. A reply that begins
  // after it folds it.
  const workActive =
    live &&
    atWork &&
    last?.kind === 'work' &&
    (working ||
      runningNow.length > 0 ||
      last.items.some((item) => item.thinkingLive))
  // When the active WorkRow is already showing a live Thinking... status row,
  // suppress the duplicate WorkingLine underneath so there is one live status row.
  const thinkingNow =
    workActive &&
    last?.kind === 'work' &&
    last.items.some((item) => item.kind === 'thought' && item.thinkingLive)
  const canInterrupt =
    own &&
    pane !== null &&
    (runningNow.length > 0 || working) &&
    turn.allowed &&
    !turn.pending
  // THE ROWS IN THE PAGE. Past VIRTUAL_FROM, only the rows near the screen render; a spacer stands for
  // the others, sized from the rows already measured, so the scroll height, following the end and the scrollbar
  // stay what the whole thread would give.
  const listRef = useRef<HTMLOListElement>(null)
  const virtual = entries.length > VIRTUAL_FROM
  const [listTop, setListTop] = useState(0)
  const virtualizer = useVirtualizer({
    count: virtual ? entries.length : 0,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_ESTIMATE_PX,
    getItemKey: (index) => entryKey(entries[index]!),
    overscan: 20,
    gap: 4,
    scrollMargin: listTop,
    initialRect: { width: 0, height: 640 },
    // A row is never 0 px tall in a browser; a document without layout (a test) measures every one at 0, and
    // the estimate keeps the window to what a screen holds there too.
    measureElement: (el) =>
      Math.round(el.getBoundingClientRect().height) || ROW_ESTIMATE_PX,
  })
  const windowRows = virtualizer.getVirtualItems()
  // Until the scroller has a size (its first measure; a document without layout never has one), the window is the
  // end of the thread: what following the end shows.
  const tail = virtual && windowRows.length === 0
  // The default virtual range is contiguous. Keep its indices stable when a measurement
  // changes positions but not the rows: measuring again on that render feeds back into React.
  const firstShown = !virtual
    ? 0
    : tail
      ? Math.max(0, entries.length - TAIL_ROWS)
      : (windowRows[0]?.index ?? 0)
  const shownCount = !virtual
    ? entries.length
    : tail
      ? Math.min(entries.length, TAIL_ROWS)
      : windowRows.length
  const shown = useMemo(
    () => Array.from({ length: shownCount }, (_, index) => firstShown + index),
    [firstShown, shownCount],
  )
  const lastRow = windowRows[windowRows.length - 1]
  const padTop = windowRows[0]
    ? Math.max(0, windowRows[0].start - listTop - 4)
    : 0
  const padBottom = lastRow
    ? Math.max(0, virtualizer.getTotalSize() - (lastRow.end - listTop) - 4)
    : 0
  // Each rendered row is measured (and watched, for a block that opens): its root is the list item, after the top
  // spacer, in the order of `shown`.
  useLayoutEffect(() => {
    const list = listRef.current
    const scroller = scrollRef.current
    if (!virtual || !list || !scroller) return
    const top =
      list.getBoundingClientRect().top -
      scroller.getBoundingClientRect().top +
      scroller.scrollTop
    if (Math.abs(top - listTop) > 1) setListTop(top)
  }, [virtual, listTop, entries, earlier, paging, status, windowRows])
  useLayoutEffect(() => {
    const list = listRef.current
    if (!virtual || !list) return
    // A measure can update the window: never re-enter React's layout commit.
    const frame = requestAnimationFrame(() => {
      let k = 0
      for (const el of Array.from(list.children)) {
        if (!(el instanceof HTMLElement) || el.dataset.spacer !== undefined)
          continue
        const index = shown[k++]
        if (index === undefined) break
        el.dataset.index = String(index)
        virtualizer.measureElement(el)
      }
    })
    return () => cancelAnimationFrame(frame)
  }, [virtual, shown, virtualizer, entries])
  useLayoutEffect(() => {
    revealRef.current = async (itemId: string) => {
      if (!virtual) return
      const index = entries.findIndex((entry) =>
        entry.kind === 'delegated'
          ? entry.child.run_ref === itemId
          : entry.kind === 'work'
            ? entry.items.some((item) => item.id === itemId)
            : entry.item.id === itemId ||
              (entry.kind === 'item' && entry.turn?.id === itemId),
      )
      if (index < 0) return
      virtualizer.scrollToIndex(index, { align: 'center' })
      await new Promise<void>((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      )
    }
  })
  const interruptRef = useRef(turn.interrupt)
  useEffect(() => {
    interruptRef.current = turn.interrupt
  })
  // Offline the interrupt would be held and sent on reconnect, as the gated Stop button's.
  const offlineGuard = useOfflineGuard()
  // ESCAPE TWICE INTERRUPTS THE TURN while it works, from a field of this pane (its composer),
  // where the pane's own Escape does nothing; anywhere else Escape keeps closing the side
  // pane. A dialog, a menu or the composer's own menu takes its Escape first. Twice, so a
  // stray Escape cannot cut a long turn short.
  useEffect(() => {
    if (!canInterrupt || !pane) return
    let armedAt = Number.NEGATIVE_INFINITY
    const onKey = (e: KeyboardEvent) => {
      if (!interrupts(e) || !isTypingTarget(e.target)) return
      if (!(e.target instanceof Node) || !pane.contains(e.target)) return
      if (document.querySelector(OPEN_LAYER)) return
      if (e.timeStamp - armedAt > ESCAPE_TWICE_MS) {
        armedAt = e.timeStamp
        return
      }
      armedAt = Number.NEGATIVE_INFINITY
      e.preventDefault()
      if (offlineGuard) return offlineGuard.refuse()
      interruptRef.current()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [canInterrupt, pane, offlineGuard])

  return (
    <ConversationOpenScope.Provider value={openRows}>
      <ReadsAgentContext.Provider value={agent?.agent_id}>
        <div
          ref={rootRef}
          // A container: the Messages toggle reads the conversation's width (message-navigator.tsx).
          className="group/conv @container/conv relative flex min-h-0 flex-1 flex-col gap-2"
          data-testid={own ? 'session-conversation' : 'agent-conversation'}
        >
          <SelectionCite root={scrollRef} onCiteStructured={cite} />
          {dropped > 0 ? (
            <p className="text-caption text-warning">
              {t('conversation.lag', { count: dropped })}
            </p>
          ) : null}
          <p
            role="status"
            className="sr-only"
            data-testid="conversation-completion"
          >
            {lastResult >= 0 && lastResult > lastAsked && !asking ? (
              <span key={resultSeq ?? items[lastResult]?.id}>
                {t('conversation.answered')}
              </span>
            ) : null}
          </p>
          <MessageBar nav={messages} />
          <div className="relative flex min-h-0 flex-1 flex-col">
            <div
              ref={scrollRef}
              onScroll={onScroll}
              tabIndex={0}
              role="log"
              // Scrolling remounts old rows; only turn completion is announced outside the log.
              aria-live="off"
              aria-label={t('conversation.log')}
              // A virtual list keeps the view in place itself when a row above it changes size;
              // the browser's scroll anchoring doing it too moved the view back and forth every
              // frame at some positions. While the end is followed the console holds it: the anchoring
              // moved a view that the terminal was making shorter, and the move was taken for the
              // person leaving the end. A short list that is being read keeps the browser's.
              className={cn(
                'relative min-h-0 flex-1 overflow-auto focus-ring',
                (virtual || autoscroll) && '[overflow-anchor:none]',
              )}
            >
              {/* ONE CENTERED COLUMN, 780 px, the composer's: the transcript is read, not scanned, and a line
            longer than that is a line nobody follows. */}
              {/* The rail of marks sits in the column's left padding: the column keeps its width. */}
              <div
                ref={columnRef}
                // Every press in the column, its own and the keyboard's alike (both are clicks,
                // and a summary's Enter is a key): nothing is acted on here.
                onClickCapture={holdOpened}
                onKeyDownCapture={holdOpened}
                data-slot="conversation-column"
                className="mx-auto w-full max-w-[780px] px-4 py-4"
              >
                {/* A LINK THAT DROPPED OR IS COMING UP SAYS SO, ONCE, QUIETLY, while the turns
              already read stay on the page. Without it a stale transcript reads as a
              finished one. */}
                {earlier ? (
                  <div className="mb-2 flex flex-col items-center gap-1">
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={paging === 'reading'}
                      onClick={() => void showEarlier()}
                    >
                      {t('conversation.earlier')}
                    </Button>
                    {paging === 'failed' ? (
                      <p role="status" className="text-caption text-warning">
                        {t('conversation.earlierFailed')}
                      </p>
                    ) : null}
                  </div>
                ) : null}
                {status === 'error' || status === 'connecting' ? (
                  <p
                    role="status"
                    data-testid="conversation-link"
                    className="mb-2 text-center text-overline font-normal text-text-3"
                  >
                    {tShared(`live.${status}`)}
                  </p>
                ) : null}
                {historyWaiting ? (
                  <p
                    role="status"
                    data-testid="history-waiting"
                    className="mb-2 text-center text-overline font-normal text-text-3"
                  >
                    {t('conversation.historyWaiting')}
                  </p>
                ) : null}
                {agent && items.length === 0 ? (
                  // On its way the line above says so; nothing is said of a conversation the
                  // engine is about to send.
                  followed.absent ||
                  ended ||
                  (status === 'open' && agent.awaiting_transcript) ? (
                    <AgentSilence
                      run={run}
                      why={followed.absent ?? (ended ? 'empty' : 'waiting')}
                      onRetry={followed.retry}
                    />
                  ) : null
                ) : items.length === 0 &&
                  pending.length === 0 &&
                  delegated.all.length === 0 &&
                  // A run that failed says why above; that it has no messages says nothing more.
                  run.state !== 'failed' &&
                  status !== 'error' &&
                  status !== 'connecting' &&
                  // The composer draws its field, and with it the words, only for a person who may write.
                  !(firstMessage && composerId && canQuote) ? (
                  <p className="py-2 text-caption text-muted-foreground">
                    {status === 'open'
                      ? t(
                          !firstMessage
                            ? 'conversation.waiting'
                            : canQuote
                              ? 'conversation.writeFirst'
                              : 'conversation.empty',
                        )
                      : t('conversation.empty')}
                  </p>
                ) : (
                  <ol ref={listRef} className="flex flex-col gap-1">
                    {padTop > 0 ? (
                      <li
                        aria-hidden
                        data-spacer=""
                        style={{ height: padTop }}
                      />
                    ) : null}
                    {shown.map((index) => {
                      const entry = entries[index]!
                      if (entry.kind === 'delegated') {
                        return (
                          <DelegatedChildCard
                            key={`delegated-${entry.child.run_ref}`}
                            child={entry.child}
                          />
                        )
                      }
                      return entry.kind === 'card' ? (
                        <ConversationCard
                          key={entry.item.id}
                          card={entry.item.toolCard!}
                          run={run}
                          answerable={answerable(entry.item)}
                        />
                      ) : entry.kind === 'turn' ? (
                        <TurnRow
                          key={entry.item.id}
                          item={entry.item}
                          timed={entry.timed}
                          onInspect={onInspect}
                          onFork={
                            canQuote && can('sessions:output:read')
                              ? fork
                              : undefined
                          }
                          modelName={modelName}
                          tellsCost
                        />
                      ) : entry.kind === 'work' ? (
                        <WorkRow
                          key={`work-${entry.items[0]!.id}`}
                          items={entry.items}
                          nested={entry.nested}
                          turn={entry.turn}
                          runRef={run.run_ref}
                          driver={run.provider_driver}
                          selectedId={selectedId}
                          onInspect={onInspect}
                          live={live}
                          active={entry === last && workActive}
                          running={entry === last ? runningNow : NONE_RUNNING}
                          canInterrupt={canInterrupt}
                        />
                      ) : (
                        <ConversationRow
                          modelName={modelName}
                          key={entry.item.id}
                          item={entry.item}
                          turn={entry.turn}
                          runRef={run.run_ref}
                          continueRun={
                            entry.item.continueWith && answerable(entry.item)
                              ? run
                              : undefined
                          }
                          onContinued={toMessageBox}
                          selected={selectedId === entry.item.id}
                          onInspect={onInspect}
                          onFork={
                            canQuote && can('sessions:output:read')
                              ? fork
                              : undefined
                          }
                          forkEnd={
                            entry.item.kind === 'assistant'
                              ? assistantForkEnds.get(entry.item.id)
                              : undefined
                          }
                          onQuote={cite}
                          onEdit={edit}
                          lastReply={entry.item.id === lastReplyId}
                          streaming={entry.item.id === streamingReplyId}
                          serverNetwork={run.reaches?.network === 'server'}
                          resolveHref={conversationResolveHref}
                          renderLink={renderConversationLink}
                          renderText={renderConversationText}
                        />
                      )
                    })}
                    {padBottom > 0 ? (
                      <li
                        aria-hidden
                        data-spacer=""
                        style={{ height: padBottom }}
                      />
                    ) : null}
                    {pending.map((turn, i) => (
                      <SentTurnRow
                        key={`sent-${i}`}
                        turn={turn}
                        ended={
                          !isLiveRun(run) &&
                          run.state !== 'waiting_approval' &&
                          !isAsleepRun(run)
                        }
                      />
                    ))}
                  </ol>
                )}
                {working && !thinkingNow ? (
                  <WorkingLine
                    since={workingSince}
                    canInterrupt={canInterrupt}
                  />
                ) : null}
                <WaitingOnSubagentsBar childrenRuns={delegated.active} />
                {/* While the turn runs, its current task list is one click away. */}
                {working || runningNow.length > 0 ? (
                  <TurnTasks items={items.slice(lastAsked + 1)} />
                ) : null}
                {own ? (
                  <ConversationTaskList
                    key={ownerKey}
                    run={run}
                    query={tasks}
                  />
                ) : null}
                {/* The request the session waits on, after what led to it, answered here. */}
                <ConversationApproval run={run} lead={lead} />
              </div>
            </div>
            {showJumpPill ? (
              <button
                type="button"
                onClick={jumpToLatest}
                data-testid="jump-to-latest"
                className="absolute bottom-3 left-1/2 inline-flex -translate-x-1/2 items-center gap-1.5 rounded-full border border-line bg-surface px-3 py-1 text-caption text-text-2 shadow-sm outline-none hover:text-text focus-ring"
              >
                <ArrowDown aria-hidden className="size-3.5 shrink-0" />
                <span>{t('conversation.jumpToLatest')}</span>
                {queuedCount > 0 ? (
                  <>
                    <span aria-hidden className="text-text-3">
                      ·
                    </span>
                    <span
                      data-testid="scroll-pill-queued"
                      className="font-medium text-info tabular-nums"
                    >
                      {t('conversation.queuedCount', { count: queuedCount })}
                    </span>
                  </>
                ) : null}
                {unreadCount > 0 ? (
                  <>
                    <span aria-hidden className="text-text-3">
                      ·
                    </span>
                    <span
                      data-testid="scroll-pill-new"
                      className="font-medium text-text tabular-nums"
                    >
                      {t('conversation.newMessages', { count: unreadCount })}
                    </span>
                  </>
                ) : null}
              </button>
            ) : null}
            <MessageRail nav={messages} />
          </div>
          {ended && own ? (
            <p className="text-center text-overline font-normal text-text-3">
              {t('conversation.ended')}
            </p>
          ) : null}
          {editing ? (
            <EditFromHere
              key={editing.id}
              run={run}
              text={editing.text}
              inputId={editing.inputId}
              onContinue={(edited, from) => fork(editing.end, edited, from)}
              onClose={() => setEditing(null)}
            />
          ) : null}
        </div>
      </ReadsAgentContext.Provider>
    </ConversationOpenScope.Provider>
  )
}

/** One value for every work row with no call running: the rows are memoized. */
const NONE_RUNNING: readonly ConversationItem[] = []
/** An agent delegates to no session: the ones its session delegated to are the session's. */
const NO_DELEGATED: ReturnType<typeof useDelegatedChildren> = {
  all: [],
  active: [],
  settled: [],
}

/** Protocol bookkeeping and the tool's own are no row of the thread. */
const hasRow = (item: ConversationItem) =>
  item.systemKind !== 'protocol' && !isQuiet(item)

/** The call a session waits on the person's approval for: the last call that has not
 * answered, marked so its row says it waits. */
function withApprovalWait(items: ConversationItem[]): ConversationItem[] {
  const at = items.findLastIndex((item) => isRunning(item))
  if (at < 0) return items
  return items.map((item, i) =>
    i === at ? { ...item, waitKind: 'approval' as const } : item,
  )
}

/** A dialog or a menu that is open takes the Escape key. */
const OPEN_LAYER =
  '[role="dialog"][data-state="open"], [role="alertdialog"][data-state="open"], [role="menu"][data-state="open"]'

/** How soon a second Escape must follow the first to interrupt the turn. */
const ESCAPE_TWICE_MS = 1000

/** An Escape of its own: not one a control took, not one that ends an input method's
 * composition, not a held key repeating. */
function interrupts(e: KeyboardEvent): boolean {
  return (
    e.key === 'Escape' && !e.defaultPrevented && !e.isComposing && !e.repeat
  )
}

function ConversationRowView({
  modelName,
  item,
  turn,
  runRef,
  continueRun,
  onContinued,
  selected,
  onInspect,
  onQuote,
  onFork,
  forkEnd,
  onEdit,
  lastReply = false,
  streaming = false,
  serverNetwork = false,
  resolveHref,
  renderLink,
  renderText,
}: {
  modelName: (id: string) => string
  item: ConversationItem
  /** The turn this reply ended, told in its foot. */
  turn?: ConversationItem
  runRef: string
  /** The session's launch has this server's network, which its start line says. */
  serverNetwork?: boolean
  /** Present where the notice's line may be sent now: the session it goes to. */
  continueRun?: RunDTO
  /** Once the notice's line went, where the keyboard goes. */
  onContinued?: () => void
  selected: boolean
  onInspect?: (item: ConversationItem) => void
  onQuote?: (citation: AssistantCitation) => void
  onFork?: (end: string) => void
  /** Enclosing turn-ending item id for an assistant message, enabling Fork at its foot. */
  forkEnd?: string
  /** Present where the person may edit what they sent and continue. */
  onEdit?: (item: ConversationItem) => void
  /** The reply the thread ends on keeps its actions shown; earlier ones reveal them. */
  lastReply?: boolean
  /** True while this assistant reply is actively streaming delta frames. */
  streaming?: boolean
  resolveHref?: (raw: string) => string | null
  renderLink?: (
    href: string,
    children: ReactNode,
    rawLabel?: string,
  ) => ReactNode
  renderText?: (text: string) => ReactNode
}) {
  const { t } = useTranslation('sessions')
  const contentRef = useRef<HTMLDivElement>(null)
  const replyText = () => plainText(parseMarkdown(item.text ?? ''))
  const quoteReply = () => {
    const selection = window.getSelection()
    const box = contentRef.current
    if (
      selection &&
      !selection.isCollapsed &&
      selection.rangeCount > 0 &&
      box?.contains(selection.anchorNode) &&
      box.contains(selection.focusNode)
    ) {
      const selected = selection.toString()
      if (selected.trim()) {
        onQuote?.(citationFromRange(box, selection.getRangeAt(0), selected))
        return
      }
    }
    const full = replyText()
    if (!full.trim()) return
    onQuote?.(buildAssistantCitation(item.id, full, full, 0))
  }
  // A selection of the reply goes to the clipboard as the Markdown it was.
  const copyAsMarkdown = (event: ClipboardEvent<HTMLDivElement>) => {
    const selection = window.getSelection()
    const box = contentRef.current
    if (
      !selection ||
      selection.isCollapsed ||
      selection.rangeCount === 0 ||
      !box?.contains(selection.anchorNode) ||
      !box.contains(selection.focusNode)
    )
      return
    const markdown = selectionMarkdown(selection.getRangeAt(0).cloneContents())
    if (!markdown) return
    event.clipboardData.setData('text/plain', markdown)
    event.preventDefault()
  }
  const inspect = () => onInspect?.(item)
  const openFromWords = openOnWords(inspect)

  if (item.kind === 'system') {
    const systemTooltip =
      item.systemKind === 'model'
        ? `${item.fromModel ?? ''} → ${item.model ?? ''}`
        : item.systemKind === 'init'
          ? item.model
          : undefined
    const labelSpan = (
      <span
        className={cn(
          'min-w-0',
          item.systemKind === 'notice' ||
            item.systemKind === 'model' ||
            item.systemKind === 'rate_limit'
            ? 'whitespace-normal'
            : 'truncate',
        )}
      >
        {systemText(t, item, undefined, modelName, serverNetwork)}
      </span>
    )
    return (
      <li>
        {onFork && item.systemKind === 'rate_limit' ? (
          <Button variant="ghost" size="sm" onClick={() => onFork(item.id)}>
            <GitFork className="size-3.5" aria-hidden />
            {t('context.fork')}
          </Button>
        ) : null}
        {/* eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions -- the words stay selectable, so they are not a button; the Inspect button is the keyboard path */}
        <div
          data-testid="conversation-item"
          data-item-id={item.id}
          data-kind="system"
          onClick={openFromWords}
          className={cn(
            'flex min-h-7 w-full items-center gap-2 rounded-ctl px-2 py-0.5 text-left',
            'text-caption',
            // The engine's notice reads as the terminal's warning does (`session follow`).
            systemFailed(item)
              ? 'text-danger'
              : item.systemKind === 'notice' ||
                  item.systemKind === 'model' ||
                  item.systemKind === 'rate_limit'
                ? 'text-warning'
                : 'text-muted-foreground',
            'hover:bg-hover',
            selected && cn(INSPECTED, 'text-text'),
          )}
        >
          {/* A notice is the reason itself: it wraps instead of being cut on a phone. */}
          {systemTooltip ? (
            <Tooltip>
              <TooltipTrigger asChild>{labelSpan}</TooltipTrigger>
              <TooltipContent>{systemTooltip}</TooltipContent>
            </Tooltip>
          ) : (
            labelSpan
          )}
        </div>
        {continueRun && item.continueWith ? (
          <NoticeContinue
            run={continueRun}
            text={item.continueWith}
            onSent={onContinued}
          />
        ) : null}
        <KeyboardInspect onInspect={onInspect ? inspect : undefined} />
      </li>
    )
  }

  // THE PERSON'S TURN IS A QUIET BLOCK AND THE ASSISTANT'S IS PLAIN TEXT. No right-aligned
  // bubble and no "YOU" / "ASSISTANT" label above it: who spoke is what the block is, and
  // the assistant is the page itself. Automated schedule / PR-watch triggers fold into a
  // collapsible pill so they stand apart from human prompts.
  if (item.kind === 'operator') {
    const trigger = parseTriggerMessage(item.text || item.summary)
    if (trigger) {
      return (
        <TriggerMessageRow
          item={item}
          parsed={trigger}
          runRef={runRef}
          selected={selected}
          onInspect={onInspect}
          onEdit={onEdit}
        />
      )
    }
    return (
      <li className={cn('group/msg my-2', selected && INSPECTED)}>
        <div
          data-testid="conversation-item"
          data-item-id={item.id}
          data-kind="operator"
          className="ml-auto w-fit max-w-[80%] rounded-card bg-tile px-3.5 py-2.5 text-left text-body-l text-text [overflow-wrap:anywhere]"
        >
          <UserMessage text={item.text || item.summary} />
        </div>
        <KeyboardInspect onInspect={onInspect ? inspect : undefined} />
        {/* The images the person attached, from the engine's copy: they come back with
            the message after a reload. */}
        {item.attachments?.length ? (
          <MessageImages runRef={runRef} attachments={item.attachments} />
        ) : null}
        {item.text ? (
          <MessageActions
            align="end"
            reveal
            text={() => citedPlainText(item.text ?? '')}
            onEdit={onEdit ? () => onEdit(item) : undefined}
          />
        ) : null}
      </li>
    )
  }

  // THE ASSISTANT'S WORDS ARE MARKDOWN: lists, code and bold are shown as such. A reply is
  // there to be read and selected: a click on its words does nothing, and Inspect is in its
  // foot. The one it shows is marked by a line beside it, never by a fill over the words.
  return (
    <li className="group/msg py-1">
      <div
        data-testid="conversation-item"
        data-item-id={item.id}
        data-kind={item.kind}
        data-streaming={streaming || undefined}
        ref={contentRef}
        onCopy={copyAsMarkdown}
        className={cn(
          'w-full text-left text-body-l text-text [overflow-wrap:anywhere]',
          item.kind === 'assistant' && 'assistant-prose',
          selected && INSPECTED,
        )}
      >
        <MarkdownText
          text={item.text || item.summary}
          resolveHref={resolveHref}
          renderLink={renderLink}
          renderText={renderText}
        />
        <KeyboardInspect onInspect={onInspect ? inspect : undefined} />
      </div>
      {item.text ? (
        <MessageActions
          align="start"
          pending={streaming}
          reveal={!lastReply}
          text={replyText}
          onFork={
            onFork && forkEnd && item.kind === 'assistant'
              ? () => onFork(forkEnd)
              : undefined
          }
          onQuote={
            onQuote && item.kind === 'assistant' ? quoteReply : undefined
          }
          readAloud={
            item.kind === 'assistant' ? () => item.text ?? '' : undefined
          }
        >
          {turn ? (
            <TurnMeta
              item={turn}
              modelName={modelName}
              tellsCost
              onInspect={onInspect}
            />
          ) : null}
        </MessageActions>
      ) : null}
    </li>
  )
}

/** The line the inspector shows, marked by a bar beside it that moves nothing. Neutral: the
 * console's orange is the primary action's. */
const INSPECTED =
  'relative before:absolute before:inset-y-0 before:-start-3 before:w-0.5 before:rounded-full before:bg-text-2'

/** Collapsible pill for an automated schedule or PR-watch turn trigger. */
function TriggerMessageRow({
  item,
  parsed,
  runRef,
  selected,
  onInspect,
  onEdit,
}: {
  item: ConversationItem
  parsed: ParsedTriggerMessage
  runRef: string
  selected: boolean
  onInspect?: (item: ConversationItem) => void
  onEdit?: (item: ConversationItem) => void
}) {
  const { t } = useTranslation('sessions')
  const [expanded, setExpanded] = useState(false)
  const bodyId = useId()
  const inspect = () => onInspect?.(item)
  const Icon = parsed.kind === 'pr_watch' ? GitPullRequest : CalendarClock
  const kindLabel =
    parsed.kind === 'pr_watch'
      ? t('conversation.trigger.prWatch')
      : t('conversation.trigger.automation')
  const atMs = item.at ? Date.parse(item.at) : NaN
  const hasAt = Number.isFinite(atMs)
  const pill = (
    <button
      type="button"
      data-testid="trigger-pill"
      data-trigger-kind={parsed.kind}
      aria-expanded={expanded}
      aria-controls={bodyId}
      onClick={() => setExpanded((value) => !value)}
      className={cn(
        'flex w-full items-center gap-2 rounded-panel border border-line bg-surface-2 px-3 py-1.5 text-left text-caption text-text-2 outline-none transition-colors hover:bg-hover hover:text-text focus-ring',
        selected && 'ring-1 ring-line-strong',
      )}
    >
      <Icon aria-hidden className="size-3.5 shrink-0 text-info" />
      <span className="shrink-0 font-medium text-text">{kindLabel}</span>
      {parsed.title ? (
        <>
          <span aria-hidden className="text-text-3">
            ·
          </span>
          <span className="min-w-0 flex-1 truncate text-text-2">
            {parsed.title}
          </span>
        </>
      ) : (
        <span className="min-w-0 flex-1" />
      )}
      {hasAt ? (
        <time
          dateTime={item.at}
          className="shrink-0 text-metadata tabular-nums text-text-3"
        >
          {formatTimeOfDay(atMs)}
        </time>
      ) : null}
      <ChevronDown
        aria-hidden
        className={cn(
          'size-3.5 shrink-0 text-text-3 transition-transform',
          expanded && 'rotate-180',
        )}
      />
    </button>
  )
  return (
    <li className="group/msg my-2">
      <div
        data-testid="conversation-item"
        data-item-id={item.id}
        data-kind="operator"
        className="w-full"
      >
        {hasAt && item.at ? (
          <Tooltip>
            <TooltipTrigger asChild>{pill}</TooltipTrigger>
            <TooltipContent>{formatDateTime(item.at)}</TooltipContent>
          </Tooltip>
        ) : (
          pill
        )}
        {expanded ? (
          <div
            id={bodyId}
            data-testid="trigger-body"
            className="mt-1 rounded-card bg-tile px-3.5 py-2.5 text-left text-body-l text-text"
          >
            <UserMessage text={parsed.body || item.text || item.summary} />
          </div>
        ) : null}
      </div>
      <KeyboardInspect onInspect={onInspect ? inspect : undefined} />
      {item.attachments?.length ? (
        <MessageImages runRef={runRef} attachments={item.attachments} />
      ) : null}
      {item.text ? (
        <MessageActions
          align="end"
          reveal
          text={() => citedPlainText(item.text ?? '')}
          onEdit={onEdit ? () => onEdit(item) : undefined}
        />
      ) : null}
    </li>
  )
}

/**
 * A NOTICE'S NEXT STEP, ONE ACT: Continue sends the line the engine put on the notice (a
 * destination it approved: "try again") as the person's next message, through the send
 * every conversation surface uses. The line is said beside the act and sent as text,
 * exactly as it came, once: the act waits while it goes and is gone once it went.
 */
function NoticeContinue({
  run,
  text,
  onSent,
}: {
  run: RunDTO
  text: string
  /** Gives the keyboard on once the act it was on is gone. */
  onSent?: () => void
}) {
  const { t } = useTranslation('sessions')
  const id = useId()
  // The act pressed, until its send settles: a second press before the first one has
  // disabled it sends nothing.
  const pressed = useRef<HTMLElement | null>(null)
  // The act goes once sent: the keyboard it held goes on, not to the page.
  const sent = () => {
    const held = document.activeElement
    if (!held || held === document.body || held === pressed.current) onSent?.()
  }
  // Refused as the composer's message is: the reason in a toast, and the act again.
  const { send, sendsInQueue, tenant } = useThreadSend(
    run,
    t('nav:launcher.turnFailed'),
    sent,
  )
  if (send.isSuccess) return null
  return (
    <div className="flex flex-wrap items-center gap-x-2 gap-y-1 px-2 pb-1">
      <Button
        variant="secondary"
        size="sm"
        aria-describedby={id}
        disabled={send.isPending || sendsInQueue > 0}
        onClick={(event) => {
          if (pressed.current) return
          pressed.current = event.currentTarget
          send.mutate(
            { text, from: tenant },
            {
              onError: () => {
                pressed.current = null
              },
            },
          )
        }}
      >
        {t('conversation.continue')}
      </Button>
      <span id={id} className="min-w-0 break-words text-caption text-text-2">
        {text}
      </span>
    </div>
  )
}

/** Delay before showing the "Sent. Waiting..." footer on an optimistic send so fast turns stay quiet. */
const SENT_PENDING_DELAY_MS = 1500

/** The person's message as the console sent it: there is no frame to inspect. A message
 * the engine refused says so, with the engine's reason, in the danger color; one the
 * engine took says so until the tool shows it (delayed briefly for optimistic sends so
 * fast turns never flicker). A first message a launch waited with is in the session's
 * queue, above the message box. */
function SentTurnRow({ turn, ended }: { turn: SentTurn; ended: boolean }) {
  const { t } = useTranslation('sessions')
  const sentAt = sentTurnAt(turn)
  const delayPending =
    !ended && turn.refused === undefined && sentAt !== undefined
  const [shownSentAt, setShownSentAt] = useState<number | null>(null)
  useEffect(() => {
    if (!delayPending || sentAt === undefined) return
    const remaining = Math.max(0, SENT_PENDING_DELAY_MS - (Date.now() - sentAt))
    const timer = setTimeout(() => setShownSentAt(sentAt), remaining)
    return () => clearTimeout(timer)
  }, [delayPending, sentAt])
  const delayedShow =
    !delayPending || sentAt === undefined || shownSentAt === sentAt
  return (
    <li
      className="group/msg my-2 flex flex-col gap-1"
      data-testid="conversation-sent"
    >
      <p className="ml-auto w-fit max-w-[80%] rounded-card bg-tile px-3.5 py-2.5 text-left text-body-l text-text [overflow-wrap:anywhere]">
        <UserMessage text={turn.text} />
      </p>
      {turn.refused !== undefined ? (
        <p className="px-1 text-right text-caption text-danger">
          {t('conversation.notSent', { reason: turn.refused })}
        </p>
      ) : delayedShow ? (
        <p className="px-1 text-right text-caption text-muted-foreground">
          {t(ended ? 'conversation.sentNotTaken' : 'conversation.sentPending')}
        </p>
      ) : null}
      <MessageActions
        align="end"
        reveal
        text={() => citedPlainText(turn.text)}
      />
    </li>
  )
}

/** The same eight-line preview for a sent turn and its stored echo. */
function UserMessage({ text }: { text: string }) {
  const { t } = useTranslation('sessions')
  const id = useId()
  const ref = useRef<HTMLSpanElement>(null)
  const [expanded, setExpanded] = useState(false)
  const [long, setLong] = useState(false)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const measure = () => {
      const line = Number.parseFloat(getComputedStyle(el).lineHeight)
      setLong(el.scrollHeight > line * 8 + 1)
    }
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(el)
    return () => observer.disconnect()
  }, [text])
  return (
    <>
      <span
        ref={ref}
        id={id}
        data-slot="user-message-text"
        className={cn(
          'block whitespace-pre-wrap break-words',
          !expanded && 'line-clamp-8',
          long && !expanded && 'user-message-clamped',
        )}
      >
        <CitedMessageText text={text} />
      </span>
      {long ? (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          aria-expanded={expanded}
          aria-controls={id}
          onClick={() => setExpanded((value) => !value)}
        >
          {t(expanded ? 'conversation.showLess' : 'conversation.showAll')}
        </Button>
      ) : null}
    </>
  )
}

/** The speaker control on an assistant reply is Read aloud's (Voice, Engineer): its
 * folder fills this slot (features/edition-slots.ts), and a console without it draws none. */
const ReadAloud = EDITION_SLOTS.ReadAloud

/** Copy the words as read; a writable reply can also be quoted into its composer, and an
 * assistant reply read aloud where Voice is held. A message without words has none of these. The transcript is text, not a column of
 * controls: a `reveal` row shows on hover or focus of its message, and always on touch. */
function MessageActions({
  align,
  text,
  onFork,
  onQuote,
  onEdit,
  readAloud,
  reveal = false,
  pending = false,
  children,
}: {
  align: 'start' | 'end'
  /** The reply still streams: the row holds its place, unseen and out of reach, so
   * nothing below it moves when the reply ends. */
  pending?: boolean
  text: () => string
  onFork?: () => void
  onQuote?: () => void
  onEdit?: () => void
  /** An assistant reply's markdown, for its speaker control where Voice is held. */
  readAloud?: () => string
  reveal?: boolean
  /** What ends the row: the turn the reply ended. */
  children?: ReactNode
}) {
  const { t } = useTranslation('common')
  const { t: ts } = useTranslation('sessions')
  const canReadAloud = useOpensAtEdition()({ minEdition: 'engineer' })
  return (
    <div
      inert={pending}
      aria-hidden={pending || undefined}
      className={cn(
        'mt-0.5 flex flex-wrap items-center gap-1',
        align === 'end' ? 'justify-end' : 'justify-start',
        pending && 'invisible',
        reveal &&
          'opacity-0 transition-opacity group-focus-within/msg:opacity-100 group-hover/msg:opacity-100 has-aria-expanded:opacity-100 pointer-coarse:opacity-100',
      )}
    >
      <CopyButton
        text={text}
        label={t('ui.copy.message')}
        copiedLabel={t('ui.copy.copied')}
        failedLabel={t('ui.copy.failed')}
      />
      {onFork ? (
        <Tooltip>
          <TooltipTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              aria-label={ts('context.fork')}
              onClick={onFork}
            >
              <GitFork aria-hidden="true" />
            </Button>
          </TooltipTrigger>
          <TooltipContent>{ts('context.fork')}</TooltipContent>
        </Tooltip>
      ) : null}
      {onEdit ? (
        <Tooltip>
          <TooltipTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              aria-label={ts('conversation.edit.open')}
              onClick={onEdit}
            >
              <Pencil aria-hidden="true" />
            </Button>
          </TooltipTrigger>
          <TooltipContent>{ts('conversation.edit.open')}</TooltipContent>
        </Tooltip>
      ) : null}
      {onQuote ? (
        <Tooltip>
          <TooltipTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              aria-label={t('ui.quoteReply')}
              onMouseDown={(event) => event.preventDefault()}
              onClick={onQuote}
            >
              <Quote aria-hidden="true" />
            </Button>
          </TooltipTrigger>
          <TooltipContent>{t('ui.quoteReply')}</TooltipContent>
        </Tooltip>
      ) : null}
      {ReadAloud && readAloud && canReadAloud ? (
        <ReadAloud markdown={readAloud} />
      ) : null}
      {children}
    </div>
  )
}

/** A long session gets a frame at a time: only the row whose item changed paints again. */
const ConversationRow = memo(
  ConversationRowView,
  (a, b) =>
    a.runRef === b.runRef &&
    a.continueRun === b.continueRun &&
    a.onContinued === b.onContinued &&
    a.selected === b.selected &&
    a.onInspect === b.onInspect &&
    a.onQuote === b.onQuote &&
    a.onFork === b.onFork &&
    a.forkEnd === b.forkEnd &&
    a.onEdit === b.onEdit &&
    a.lastReply === b.lastReply &&
    a.streaming === b.streaming &&
    a.serverNetwork === b.serverNetwork &&
    a.resolveHref === b.resolveHref &&
    a.renderLink === b.renderLink &&
    a.renderText === b.renderText &&
    a.modelName === b.modelName &&
    samePlain(a.turn, b.turn) &&
    samePlain(a.item, b.item),
)

/** A thread part's key, as the list keys it. */
function partKey(part: Part): string {
  return part.kind === 'work' ? `work-${part.items[0]!.id}` : part.item.id
}

/** A conversation entry's key (thread part or interleaved delegated child card). */
function entryKey(entry: ThreadEntry): string {
  return entry.kind === 'delegated'
    ? `delegated-${entry.child.run_ref}`
    : partKey(entry)
}
