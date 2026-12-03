// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE AGENTS TAB: THE SESSION AND EVERY AGENT IT SPAWNED, AS ONE LINEAGE.
//
// The session's own agent is the root card: its tool's mark with the session's status, its
// name, its model and effort, its state, folder and cost. Under it, joined by elbow lines, each
// agent the tool spawned, nested under the agent that spawned it, to any depth: its tool's
// mark with its state, its type («Explore», «Plan»), its model by name, its state, its tool
// calls, its time and its tokens. The tree is the tool's own (the engine reads each agent's
// parent from the tool's records, modules/sessions/session_activity.go): this file draws it.
//
// A card is a tree item (WAI-ARIA tree: one tab stop, the arrows walk and fold it). Choosing
// one shows its card under the tree: what it was asked, the tools it called, what it answered,
// its context and its conversation. The session's own card is chosen when no agent is. A
// session that spawned nothing yet still shows its root card, so the tab is never empty.
import { QueryClientContext, type QueryClient } from '@tanstack/react-query'
import { useRouter, type AnyRouter } from '@tanstack/react-router'
import {
  ArrowUpRight,
  ChevronDown,
  ChevronRight,
  CornerDownRight,
  GitBranch,
  Network,
  X,
} from 'lucide-react'
import {
  Fragment,
  useCallback,
  useContext,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type KeyboardEvent,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { AppLink } from '@/components/ui/app-link'
import { Button } from '@/components/ui/button'
import { PathText } from '@/components/ui/path-text'
import { Skeleton } from '@/components/ui/skeleton'
import { StatusChip, type StatusTone } from '@/components/ui/status-chip'
import { Tag } from '@/components/ui/tag'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { toolName } from '@/lib/api/sessions/engine-tools'
import { useAuth } from '@/lib/auth/context'
import { modelName } from '@/features/agentops/model-name'
import { readsAgentTranscripts } from '@/features/agentops/provider-contract'
import { useClock } from '@/features/shared/clock'
import { refTail } from '@/features/shared/entity-names'
import type { ActivityAgentDTO, RunDTO } from '@/lib/api/sessions/types'
import {
  formatDuration,
  formatInt,
  formatMicroUsd,
  formatPercent,
  formatTokens,
} from '@/lib/format'
import { cn } from '@/lib/utils'
import { ContextFacts, elapsed, stateWord, summaryOf } from './activity-parts'
import { toolCallFromText } from './conversation-frames'
import { callWords } from './conversation-work'
import { addressOf, SESSION_PARAM } from './session-address'
import {
  AgentConversation,
  agentForest,
  agentName,
  agentPath,
  useAgentTranscript,
  type AgentForest,
} from './session-agent-tree'
import { identityOf } from './session-identity'
import { PaneNote } from './pane-note'
import {
  sessionDisplayState,
  type SessionStatus,
} from './session-display-state'
import { useStatusWord } from './session-status'
import { SessionToolMark } from './session-tool-mark'
import { StateWord } from './session-state-word'
import {
  mergeSessions,
  runLabel,
  sessionLabel,
  type UnifiedSession,
} from './provenance'
import '@/features/agentops/i18n'
import './i18n'

/**
 * How the session's agents were read: nothing to read them from (a session this person sees
 * no run of), not read for this tool, the tool's record missing, on the way, failed, read.
 */
export type LineageRead =
  'unknown' | 'unread' | 'missing' | 'loading' | 'failed' | 'read'

/** An agent's state as the session status glyph on its tool's mark. */
const AGENT_STATUS: Record<ActivityAgentDTO['state'], SessionStatus> = {
  running: 'working',
  completed: 'done',
  failed: 'failed',
  stopped: 'paused',
  scheduled: 'idle',
}

const AGENT_TONE: Record<ActivityAgentDTO['state'], StatusTone> = {
  running: 'ok',
  completed: 'neutral',
  failed: 'bad',
  stopped: 'neutral',
  scheduled: 'neutral',
}

const SESSION_STATUS_TONE: Record<SessionStatus, StatusTone> = {
  working: 'ok',
  'needs-you': 'need',
  done: 'neutral',
  failed: 'bad',
  paused: 'neutral',
  idle: 'neutral',
}

/** Optional delegation fields emitted on run DTOs when one session delegates another. */
export type DelegatedRunFields = {
  parent_run_ref?: string
  delegated_from?: string
  delegation_depth?: number
  sid?: string
}

type DelegationCopyKey = 'delegatedFrom' | 'delegated' | 'delegatedSessions'

/** Forward-compatible delegation labels: read from the sessions catalog when present,
 * with plain English fallbacks so this view works without coupling to catalog edits. */
function delegationText(
  t: TFunction,
  key: DelegationCopyKey,
  options: { defaultValue: string; [name: string]: unknown },
): string {
  return t(`lineage.${key}`, options)
}

export function delegatedParentOf(run: RunDTO | undefined): string | undefined {
  if (!run) return undefined
  const meta = run as RunDTO & DelegatedRunFields
  const parent = meta.parent_run_ref?.trim() || meta.delegated_from?.trim()
  return parent || undefined
}

export function runIdentitySet(
  run: RunDTO | undefined,
  extraSid?: string,
): Set<string> {
  const ids = new Set<string>()
  if (run) {
    const meta = run as RunDTO & DelegatedRunFields & { session_ref?: string }
    if (run.run_ref?.trim()) ids.add(run.run_ref.trim())
    if (run.canonical_sid?.trim()) ids.add(run.canonical_sid.trim())
    if (meta.sid?.trim()) ids.add(meta.sid.trim())
    if (typeof meta.session_ref === 'string' && meta.session_ref.trim()) {
      ids.add(meta.session_ref.trim())
    }
  }
  if (extraSid?.trim()) ids.add(extraSid.trim())
  return ids
}

export function runAddress(run: RunDTO): string {
  const merged = mergeSessions([], [run])[0]
  return merged ? addressOf(merged) : `run:${run.run_ref}`
}

export function sessionHref(address: string): string {
  return `/sessions?${SESSION_PARAM}=${encodeURIComponent(address)}`
}

function runTimestamp(run: RunDTO): number {
  const raw = run.created_at ?? run.started_at
  const ms = raw ? Date.parse(raw) : NaN
  return Number.isFinite(ms) ? ms : Number.MAX_SAFE_INTEGER
}

export function sortDelegatedRuns(runs: RunDTO[]): RunDTO[] {
  return runs
    .map((item, index) => ({ item, index, at: runTimestamp(item) }))
    .sort((a, b) => a.at - b.at || a.index - b.index)
    .map(({ item }) => item)
}

const cacheRevisions = new WeakMap<QueryClient, number>()

function cacheRevisionOf(queryClient: QueryClient): number {
  return cacheRevisions.get(queryClient) ?? 0
}

function isTrackedRunsKey(
  key: readonly unknown[],
  tenant: string | null,
  epoch: number,
): boolean {
  if (key[0] !== 'agentops' || key[1] !== tenant) return false
  if (key[2] === 'runs') return key.length === 3 || key.length === 4
  if (key[2] === 'run') return key.length === 4
  if (key[2] === 'b' && key[3] === epoch) {
    if (key[4] === 'runs') return key.length === 5 || key.length === 6
    if (key[4] === 'cockpit') return key.length === 5
  }
  return false
}

/** Reads the loaded runs already cached for the active tenant and authority boundary,
 * without issuing an extra network request. */
function collectCachedRuns(
  queryClient: QueryClient,
  tenant: string | null,
  epoch: number,
): RunDTO[] {
  const cache = queryClient.getQueryCache()
  const listQueries = [
    ...cache.findAll({ queryKey: agentOpsKeys.runsScoped(tenant, epoch) }),
    ...cache.findAll({ queryKey: agentOpsKeys.cockpitScoped(tenant, epoch) }),
    ...cache.findAll({ queryKey: agentOpsKeys.runs(tenant) }),
  ]
  const pointQueries = cache
    .findAll({ queryKey: ['agentops', tenant, 'run'] as const })
    .filter((q) => q.queryKey.length === 4)
  const ordered = [
    ...listQueries.map((q) => ({ q, single: false })),
    ...pointQueries.map((q) => ({ q, single: true })),
  ].sort((a, b) => b.q.state.dataUpdatedAt - a.q.state.dataUpdatedAt)

  const byRef = new Map<string, RunDTO>()
  const add = (candidate: unknown) => {
    if (
      candidate &&
      typeof candidate === 'object' &&
      typeof (candidate as { run_ref?: unknown }).run_ref === 'string' &&
      (candidate as { run_ref: string }).run_ref.trim()
    ) {
      const item = candidate as RunDTO
      if (!byRef.has(item.run_ref)) byRef.set(item.run_ref, item)
    }
  }
  for (const { q, single } of ordered) {
    if (q.state.status === 'error') continue
    const data = q.state.data
    if (!data || typeof data !== 'object') continue
    if (single) {
      add(data)
    } else {
      const items = (data as { items?: unknown }).items
      if (Array.isArray(items)) {
        for (const item of items) add(item)
      }
    }
  }
  return Array.from(byRef.values())
}

export function useLoadedRuns(
  explicitRuns?: readonly RunDTO[],
): readonly RunDTO[] {
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  const queryClient = useContext(QueryClientContext)
  const allowed = can('sessions:run:read')
  const subscribe = useCallback(
    (onStoreChange: () => void) => {
      if (explicitRuns || !allowed || !queryClient) return () => {}
      return queryClient.getQueryCache().subscribe((event) => {
        if (
          event.type !== 'removed' &&
          !(
            event.type === 'updated' &&
            (event.action.type === 'success' ||
              event.action.type === 'error' ||
              event.action.type === 'invalidate')
          )
        ) {
          return
        }
        if (
          !isTrackedRunsKey(event.query.queryKey, activeTenant, boundary.epoch)
        ) {
          return
        }
        cacheRevisions.set(queryClient, cacheRevisionOf(queryClient) + 1)
        onStoreChange()
      })
    },
    [explicitRuns, allowed, queryClient, activeTenant, boundary.epoch],
  )
  const getSnapshot = useCallback(
    () =>
      explicitRuns || !allowed || !queryClient
        ? 0
        : cacheRevisionOf(queryClient),
    [explicitRuns, allowed, queryClient],
  )
  const revision = useSyncExternalStore(subscribe, getSnapshot, () => 0)
  return useMemo(() => {
    if (explicitRuns) {
      const seen = new Map<string, RunDTO>()
      for (const item of explicitRuns) {
        if (item.run_ref?.trim() && !seen.has(item.run_ref))
          seen.set(item.run_ref, item)
      }
      return Array.from(seen.values())
    }
    if (!allowed || !queryClient || revision < 0) return []
    return collectCachedRuns(queryClient, activeTenant, boundary.epoch)
  }, [
    explicitRuns,
    allowed,
    queryClient,
    activeTenant,
    boundary.epoch,
    revision,
  ])
}

interface DelegatedParentLink {
  label: string
  title: string
  address?: string
  href?: string
}

interface DelegatedLineage {
  parent: DelegatedParentLink | null
  roots: RunDTO[]
  childrenOf: (parentRun: RunDTO) => RunDTO[]
  all: RunDTO[]
  keys: ReadonlySet<string>
}

function buildDelegatedLineage(
  session: UnifiedSession,
  run: RunDTO | undefined,
  loadedRuns: readonly RunDTO[],
): DelegatedLineage {
  const selfIds = runIdentitySet(run, session.live?.canonical_sid)
  for (const r of session.runs) {
    for (const id of runIdentitySet(r)) selfIds.add(id)
  }

  const byId = new Map<string, RunDTO>()
  for (const candidate of loadedRuns) {
    for (const id of runIdentitySet(candidate)) {
      if (!byId.has(id)) byId.set(id, candidate)
    }
  }

  const sourceRun =
    run && delegatedParentOf(run)
      ? run
      : session.runs.find((r) => delegatedParentOf(r))
  const parentRef = delegatedParentOf(sourceRun)
  let parent: DelegatedParentLink | null = null
  if (parentRef && !selfIds.has(parentRef)) {
    const parentRun = byId.get(parentRef)
    if (parentRun && parentRun.run_ref !== sourceRun?.run_ref) {
      const address = runAddress(parentRun)
      parent = {
        label: runLabel(parentRun),
        title:
          parentRun.name?.trim() ||
          parentRun.title?.trim() ||
          parentRun.run_ref,
        address,
        href: sessionHref(address),
      }
    } else {
      const meta = sourceRun as (RunDTO & DelegatedRunFields) | undefined
      const directRunRef =
        meta?.parent_run_ref?.trim() ||
        (!parentRef.startsWith('osn_') ? parentRef : undefined)
      const address = directRunRef ? `run:${directRunRef}` : undefined
      parent = {
        label: refTail(parentRef) || parentRef,
        title: parentRef,
        address,
        href: address ? sessionHref(address) : undefined,
      }
    }
  }

  const childrenForIds = (
    parentIds: ReadonlySet<string>,
    excludeRef?: string,
  ): RunDTO[] => {
    if (!parentIds.size) return []
    const matched: RunDTO[] = []
    for (const candidate of loadedRuns) {
      if (candidate.run_ref === excludeRef) continue
      if (selfIds.has(candidate.run_ref)) continue
      const p = delegatedParentOf(candidate)
      if (p && parentIds.has(p)) matched.push(candidate)
    }
    return sortDelegatedRuns(matched)
  }

  const roots = childrenForIds(selfIds, run?.run_ref)
  const childrenByRef = new Map<string, RunDTO[]>()
  const all: RunDTO[] = []
  const keys = new Set<string>()
  const visited = new Set<string>(selfIds)
  const queue = [...roots]
  while (queue.length > 0) {
    const current = queue.shift()!
    if (visited.has(current.run_ref)) continue
    visited.add(current.run_ref)
    all.push(current)
    keys.add(`delegated:${current.run_ref}`)
    const kids = childrenForIds(
      runIdentitySet(current),
      current.run_ref,
    ).filter((kid) => !visited.has(kid.run_ref))
    childrenByRef.set(current.run_ref, kids)
    for (const kid of kids) queue.push(kid)
  }

  return {
    parent,
    roots,
    childrenOf: (parentRun) => childrenByRef.get(parentRun.run_ref) ?? [],
    all,
    keys,
  }
}

/** The tool's name for an agent's type as words: «general-purpose» reads «General purpose». */
export function roleWords(type: string | undefined): string | null {
  const words = type?.trim().replace(/[-_]+/g, ' ').replace(/\s+/g, ' ')
  if (!words) return null
  return words.charAt(0).toUpperCase() + words.slice(1)
}

/** The model an agent ran on, by its name, and its effort: «Claude Haiku 5.5 · Low». */
function agentModel(t: TFunction, agent: ActivityAgentDTO): string | null {
  const model = agent.context?.model || agent.model
  const effort = agent.context?.effort
  return (
    [
      model ? modelName(model) : null,
      effort ? t(`agentops:effort.${effort}`, { defaultValue: effort }) : null,
    ]
      .filter(Boolean)
      .join(' · ') || null
  )
}

/** The word of an agent's state, in the words a session's state uses where they are the same. */
function useAgentStateWord(): (state: ActivityAgentDTO['state']) => string {
  const { t } = useTranslation('sessions')
  const statusWord = useStatusWord()
  return (state) =>
    state === 'running' || state === 'completed' || state === 'failed'
      ? statusWord(AGENT_STATUS[state])
      : stateWord(t, state)
}

/** How long an agent ran, and while it runs, how long it has been running. */
function useAgentTime(agent: ActivityAgentDTO): string | null {
  const running = agent.state === 'running' && !!agent.started_at
  const now = useClock(running, { everyMs: 1000 })
  if (!running) return elapsed(agent)
  const ms = now - Date.parse(agent.started_at!)
  return Number.isFinite(ms) && ms >= 0 ? formatDuration(ms) : null
}

/** The tree items on screen, in order: the walk of a roving tabindex (WAI-ARIA tree). */
function visibleItems(from: HTMLElement): HTMLElement[] {
  const tree = from.closest('[role="tree"]')
  return tree
    ? Array.from(tree.querySelectorAll<HTMLElement>('[role="treeitem"]'))
    : []
}

const levelOf = (item: HTMLElement) => Number(item.getAttribute('aria-level'))

/** The keys of a tree item: the arrows walk and fold the tree, Enter and Space choose. */
function treeKeys(
  event: KeyboardEvent<HTMLDivElement>,
  {
    level,
    branch,
    expanded,
    setExpanded,
    choose,
  }: {
    level: number
    branch: boolean
    expanded: boolean
    setExpanded: (open: boolean) => void
    choose: () => void
  },
) {
  if (event.target !== event.currentTarget) return
  const items = visibleItems(event.currentTarget)
  const at = items.indexOf(event.currentTarget)
  const go = (target: HTMLElement | undefined) => {
    if (!target) return
    event.preventDefault()
    target.focus()
  }
  switch (event.key) {
    case 'ArrowDown':
      go(items[at + 1])
      break
    case 'ArrowUp':
      go(items[at - 1])
      break
    case 'Home':
      go(items[0])
      break
    case 'End':
      go(items[items.length - 1])
      break
    case 'ArrowRight': {
      if (!branch) break
      event.preventDefault()
      const next = items[at + 1]
      if (!expanded) setExpanded(true)
      else if (next && levelOf(next) > level) go(next)
      break
    }
    case 'ArrowLeft':
      event.preventDefault()
      if (expanded && branch) setExpanded(false)
      else
        go(
          items
            .slice(0, at)
            .reverse()
            .find((item) => levelOf(item) < level),
        )
      break
    case 'Enter':
    case ' ':
      event.preventDefault()
      choose()
      break
  }
}

/** The fold of a card with children: a pointer's way to fold; the keyboard's is the arrows. */
function Fold({
  name,
  expanded,
  onToggle,
}: {
  name: string
  expanded: boolean
  onToggle: () => void
}) {
  const { t } = useTranslation('sessions')
  return (
    <button
      type="button"
      tabIndex={-1}
      aria-label={
        expanded
          ? t('agentView.collapse', { name })
          : t('agentView.expand', { name })
      }
      onClick={(event) => {
        event.stopPropagation()
        onToggle()
      }}
      className="-m-1 flex size-6 shrink-0 items-center justify-center rounded-sm text-text-3 hover:bg-hover hover:text-text"
    >
      {expanded ? (
        <ChevronDown aria-hidden className="size-3.5" />
      ) : (
        <ChevronRight aria-hidden className="size-3.5" />
      )}
    </button>
  )
}

/** The look of a card in the tree, chosen or not. */
const CARD = cn(
  'group/node relative flex min-w-0 cursor-pointer flex-col gap-1 rounded-card border bg-surface px-2.5 py-2 text-caption outline-none',
  'border-line shadow-[var(--shadow-card)] transition-[border-color,background-color] duration-150 ease-out motion-reduce:transition-none',
  'hover:border-line-strong focus-ring',
)

/** Chosen, a card is told apart as a selected tab is: the neutral fill and the strong line. */
const CHOSEN = 'border-line-strong bg-active shadow-none'

interface BranchItem {
  key: string
  node: ReactNode
}

/**
 * The children of one card, each hung on the line that comes down from it: an elbow to the
 * last, a tick to the others. Past four levels the lines stop stepping right, so a deep tree
 * stays inside a narrow pane; the level is still said (aria-level).
 */
function Children({
  items,
  level,
}: {
  items: readonly BranchItem[]
  level: number
}) {
  const deep = level > 4
  return (
    <div
      role="group"
      data-testid="lineage-children"
      // The line comes down from the middle of the parent's mark: the session's is larger.
      className={cn(
        'flex min-w-0 flex-col gap-1.5 pt-1.5',
        level === 2 ? 'ms-7' : deep ? 'ms-2' : 'ms-5',
      )}
    >
      {items.map((item) => (
        <div
          key={item.key}
          data-slot="lineage-branch"
          className={cn(
            'relative min-w-0',
            deep ? 'ps-3' : 'ps-4',
            // The line down from the parent, through this child to the next.
            "before:pointer-events-none before:absolute before:-top-1.5 before:-bottom-1.5 before:start-0 before:border-s before:border-line-strong before:content-['']",
            // The tick to this child's card, level with the middle of its mark.
            "after:pointer-events-none after:absolute after:top-[19px] after:start-0 after:border-t after:border-line-strong after:content-['']",
            deep ? 'after:w-3' : 'after:w-4',
            // The last child: the line ends in an elbow, rounded into the tick.
            'last:before:bottom-auto last:before:h-[25px] last:before:rounded-es-[0.5rem] last:before:border-b last:after:hidden',
            deep ? 'last:before:w-3' : 'last:before:w-4',
          )}
        >
          {item.node}
        </div>
      ))}
    </div>
  )
}

/** One agent's card in the tree, and the agents it spawned under it. */
function AgentNode({
  agent,
  forest,
  driver,
  level,
  setSize,
  position,
  selected,
  tabStop,
  onActive,
  onSelect,
  seen,
}: {
  agent: ActivityAgentDTO
  forest: AgentForest
  driver: string | null
  level: number
  setSize: number
  position: number
  selected: string | undefined
  tabStop: string
  onActive: (key: string) => void
  onSelect: (toolUseId: string | undefined) => void
  seen: ReadonlySet<string>
}) {
  const { t } = useTranslation('sessions')
  const word = useAgentStateWord()
  const time = useAgentTime(agent)
  const [expanded, setExpanded] = useState(true)
  const ids = useId()
  const path = new Set(seen).add(agent.tool_use_id)
  const kids = forest
    .children(agent)
    .filter((child) => !path.has(child.tool_use_id))
  const name = agentName(t, agent)
  const role = agent.description ? roleWords(agent.type) : null
  const model = agentModel(t, agent)
  const facts = [
    agent.tool_uses
      ? t('activity.toolUses', {
          count: agent.tool_uses,
          n: formatInt(agent.tool_uses),
        })
      : null,
    time,
    agent.tokens
      ? t('agentView.tok', { value: formatTokens(agent.tokens) })
      : null,
  ].filter((f): f is string => !!f)
  const chosen = selected === agent.tool_use_id
  const choose = () => onSelect(chosen ? undefined : agent.tool_use_id)
  return (
    <>
      <div
        role="treeitem"
        data-testid="lineage-node"
        data-agent={agent.tool_use_id}
        data-state={agent.state}
        aria-level={level}
        aria-setsize={setSize}
        aria-posinset={position}
        aria-expanded={kids.length ? expanded : undefined}
        aria-selected={chosen}
        // NAMED BY THE WORDS IT SHOWS, IN ORDER, ITS NAME FIRST (WCAG 2.5.3); the fold's own
        // name is not one of them.
        aria-labelledby={[
          `${ids}-name`,
          role ? `${ids}-role` : '',
          model ? `${ids}-model` : '',
          `${ids}-facts`,
        ]
          .filter(Boolean)
          .join(' ')}
        tabIndex={tabStop === agent.tool_use_id ? 0 : -1}
        onFocus={(event) => {
          if (event.target === event.currentTarget) onActive(agent.tool_use_id)
        }}
        onKeyDown={(event) =>
          treeKeys(event, {
            level,
            branch: kids.length > 0,
            expanded,
            setExpanded,
            choose,
          })
        }
        onClick={choose}
        className={cn(CARD, chosen && CHOSEN)}
      >
        <span className="flex min-w-0 items-center gap-2">
          <SessionToolMark driver={driver} status={AGENT_STATUS[agent.state]} />
          <span
            id={`${ids}-name`}
            title={name}
            className="min-w-0 flex-1 truncate font-medium text-text"
          >
            {name}
          </span>
          {kids.length ? (
            <Fold
              name={name}
              expanded={expanded}
              onToggle={() => {
                onActive(agent.tool_use_id)
                setExpanded(!expanded)
              }}
            />
          ) : null}
        </span>
        {/* Spaces between the parts: a flex card paints none, but the card's text, which its
            name must hold word for word, reads «name role model state», never «modelstate». */}{' '}
        {role || model ? (
          <span className="flex min-w-0 items-center gap-1.5">
            {role ? (
              <Tag id={`${ids}-role`} data-testid="lineage-role">
                {role}
              </Tag>
            ) : null}{' '}
            {model ? (
              <span
                id={`${ids}-model`}
                data-testid="lineage-model"
                title={agent.context?.model || agent.model}
                className="min-w-0 truncate text-text-2"
              >
                {model}
              </span>
            ) : null}
          </span>
        ) : null}{' '}
        <span
          id={`${ids}-facts`}
          data-testid="lineage-facts"
          className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-metadata tabular-nums text-text-3"
        >
          {/* Said as one list, «Done, 2 tool calls, 151ms»; drawn as a chip and figures, each
              hidden on its own and apart by a space, so what is drawn reads word for word. */}
          <span className="sr-only">
            {[word(agent.state), ...facts].join(', ')}
          </span>
          <StatusChip
            aria-hidden
            tone={AGENT_TONE[agent.state]}
            ring={agent.state === 'running'}
          >
            {word(agent.state)}
          </StatusChip>
          {facts.map((fact) => (
            <Fragment key={fact}>
              {' '}
              <span aria-hidden className="whitespace-nowrap">
                {fact}
              </span>
            </Fragment>
          ))}
        </span>
      </div>
      {kids.length && expanded ? (
        <Children
          level={level + 1}
          items={kids.map((kid, i) => ({
            key: kid.tool_use_id,
            node: (
              <AgentNode
                agent={kid}
                forest={forest}
                driver={driver}
                level={level + 1}
                setSize={kids.length}
                position={i + 1}
                selected={selected}
                tabStop={tabStop}
                onActive={onActive}
                onSelect={onSelect}
                seen={path}
              />
            ),
          }))}
        />
      ) : null}
    </>
  )
}

/** One cross-session delegated child run in the tree, and any runs it delegated under it. */
function DelegatedSessionNode({
  child,
  childrenOf,
  level,
  setSize,
  position,
  tabStop,
  onActive,
  onOpenSession,
  seen,
}: {
  child: RunDTO
  childrenOf: (parentRun: RunDTO) => RunDTO[]
  level: number
  setSize: number
  position: number
  tabStop: string
  onActive: (key: string) => void
  onOpenSession: (address: string, run: RunDTO) => void
  seen: ReadonlySet<string>
}) {
  const { t } = useTranslation(['sessions', 'agentops'])
  const statusWord = useStatusWord()
  const [expanded, setExpanded] = useState(true)
  const ids = useId()
  const nodeKey = `delegated:${child.run_ref}`
  const path = new Set(seen).add(child.run_ref)
  const kids = childrenOf(child).filter((kid) => !path.has(kid.run_ref))
  const childSession = useMemo(() => mergeSessions([], [child])[0]!, [child])
  const childAddress = addressOf(childSession)
  const childHref = sessionHref(childAddress)
  const display = sessionDisplayState(childSession)
  const driver = child.provider_driver || null
  const name = runLabel(child)
  const rawModel = child.usage_model_ref || child.model_ref || null
  const effort = child.effort || null
  const modelEffort =
    [
      rawModel ? modelName(rawModel) : null,
      effort ? t(`agentops:effort.${effort}`, { defaultValue: effort }) : null,
    ]
      .filter(Boolean)
      .join(' · ') || null
  const toolModel =
    [driver ? toolName(driver) : null, modelEffort]
      .filter(Boolean)
      .join(' · ') || null
  const branch = child.worktree_branch?.trim() || null
  const statusLabel =
    display.runState === 'pending'
      ? t('agentops:state.pending')
      : statusWord(display.status)
  const roleLabel = delegationText(t, 'delegated', {
    defaultValue: 'Delegated',
  })
  const open = () => onOpenSession(childAddress, child)
  return (
    <>
      <div
        role="treeitem"
        data-testid="lineage-node"
        data-delegated-run={child.run_ref}
        data-session-address={childAddress}
        data-session-href={childHref}
        data-state={display.status}
        aria-level={level}
        aria-setsize={setSize}
        aria-posinset={position}
        aria-expanded={kids.length ? expanded : undefined}
        aria-selected={false}
        aria-labelledby={[
          `${ids}-name`,
          `${ids}-role`,
          toolModel ? `${ids}-model` : '',
          `${ids}-facts`,
        ]
          .filter(Boolean)
          .join(' ')}
        tabIndex={tabStop === nodeKey ? 0 : -1}
        onFocus={(event) => {
          if (event.target === event.currentTarget) onActive(nodeKey)
        }}
        onKeyDown={(event) =>
          treeKeys(event, {
            level,
            branch: kids.length > 0,
            expanded,
            setExpanded,
            choose: open,
          })
        }
        onClick={open}
        className={CARD}
      >
        <span className="flex min-w-0 items-center gap-2">
          <SessionToolMark driver={driver} status={display.status} />
          <span
            id={`${ids}-name`}
            title={name}
            className="min-w-0 flex-1 truncate font-medium text-text"
          >
            {name}
          </span>
          <ArrowUpRight
            aria-hidden="true"
            className="size-3.5 shrink-0 text-text-3"
          />
          {kids.length ? (
            <Fold
              name={name}
              expanded={expanded}
              onToggle={() => {
                onActive(nodeKey)
                setExpanded(!expanded)
              }}
            />
          ) : null}
        </span>{' '}
        <span className="flex min-w-0 items-center gap-1.5">
          <Tag id={`${ids}-role`} data-testid="lineage-role" tone="info">
            {roleLabel}
          </Tag>{' '}
          {toolModel ? (
            <span
              id={`${ids}-model`}
              data-testid="lineage-model"
              title={rawModel ?? undefined}
              className="min-w-0 truncate text-text-2"
            >
              {toolModel}
            </span>
          ) : null}
        </span>{' '}
        <span
          id={`${ids}-facts`}
          data-testid="lineage-facts"
          className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-metadata tabular-nums text-text-3"
        >
          <span className="sr-only">
            {[statusLabel, branch].filter(Boolean).join(', ')}
          </span>
          <StatusChip
            aria-hidden="true"
            tone={SESSION_STATUS_TONE[display.status]}
            ring={display.status === 'working'}
          >
            {statusLabel}
          </StatusChip>
          {branch ? (
            <>
              {' '}
              <Tag
                aria-hidden="true"
                mono
                data-testid="lineage-branch"
                title={branch}
                className="min-w-0"
              >
                <GitBranch aria-hidden="true" />
                <PathText
                  value={branch}
                  copy={false}
                  tone="inherit"
                  size="small"
                />
              </Tag>
            </>
          ) : null}
        </span>
      </div>
      {kids.length && expanded ? (
        <Children
          level={level + 1}
          items={kids.map((kid, i) => ({
            key: `delegated:${kid.run_ref}`,
            node: (
              <DelegatedSessionNode
                child={kid}
                childrenOf={childrenOf}
                level={level + 1}
                setSize={kids.length}
                position={i + 1}
                tabStop={tabStop}
                onActive={onActive}
                onOpenSession={onOpenSession}
                seen={path}
              />
            ),
          }))}
        />
      ) : null}
    </>
  )
}

/** One fact of a card: its name over its value. */
function Fact({
  label,
  children,
  wide = false,
}: {
  label: string
  children: ReactNode
  wide?: boolean
}) {
  return (
    <div className={cn('flex min-w-0 flex-col gap-0.5', wide && 'col-span-2')}>
      {/* A space after the name and after the value, which the layout does not paint: the
          root's name holds its facts word for word, «State Working Subagents 3». */}
      <dt className="text-metadata text-text-3">{label}</dt>{' '}
      <dd className="min-w-0 text-caption text-text [overflow-wrap:anywhere]">
        {children}
      </dd>{' '}
    </div>
  )
}

export interface SessionLineageProps {
  session: UnifiedSession
  run: RunDTO | undefined
  /** The agents the session spawned, as the activity read gave them. */
  agents: readonly ActivityAgentDTO[]
  read: LineageRead
  onRetry?: () => void
  /** The folder the session works in, by its name. */
  folder?: string | null
  /** The agent chosen (its call's id); none chooses the session. */
  selected?: string
  onSelect: (toolUseId: string | undefined) => void
  /** Loaded runs for cross-session delegated lineage; defaults to the cached runs list. */
  runs?: readonly RunDTO[]
  /** Navigate to another session (defaults to TanStack Router navigation to /sessions). */
  onOpenSession?: (address: string, run?: RunDTO) => void
}

/** The Agents tab: the session's lineage, and the card of the agent chosen in it. */
export function SessionLineage({
  session,
  run,
  agents,
  read,
  onRetry,
  folder,
  selected,
  onSelect,
  runs,
  onOpenSession,
}: SessionLineageProps) {
  const { t } = useTranslation(['sessions', 'agentops', 'common'])
  const router = useRouter({ warn: false }) as AnyRouter | undefined
  const ids = useId()
  const forest = useMemo(() => agentForest(agents), [agents])
  const loadedRuns = useLoadedRuns(runs)
  const delegated = useMemo(
    () => buildDelegatedLineage(session, run, loadedRuns),
    [session, run, loadedRuns],
  )
  const openSession = useCallback(
    (address: string, targetRun?: RunDTO) => {
      if (onOpenSession) {
        onOpenSession(address, targetRun)
        return
      }
      if (router) {
        void router.navigate({
          to: '/sessions' as never,
          search: { [SESSION_PARAM]: address } as never,
        })
      }
    },
    [onOpenSession, router],
  )
  const { driver, model, effort } = identityOf(session, run)
  const chosen = selected ? forest.byKey(selected) : undefined
  const [active, setActive] = useState<string | null>(null)
  const tabStop =
    active === 'session' ||
    (active && (forest.byKey(active) || delegated.keys.has(active)))
      ? active
      : (chosen?.tool_use_id ?? 'session')
  const tree = useRef<HTMLDivElement | null>(null)
  // An agent chosen from elsewhere (the thread's Show in inspector, Activity, Details) is
  // brought into view in the tree; the focus stays where the person is.
  useEffect(() => {
    if (!selected) return
    tree.current
      ?.querySelector<HTMLElement>(
        `[role="treeitem"][data-agent="${CSS.escape(selected)}"]`,
      )
      ?.scrollIntoView?.({ block: 'nearest' })
  }, [selected])
  const [expanded, setExpanded] = useState(true)
  const name =
    sessionLabel(session) ||
    (driver ? toolName(driver) : t('agentView.session'))
  const modelEffort =
    [
      model ? modelName(model) : null,
      effort ? t(`agentops:effort.${effort}`, { defaultValue: effort }) : null,
    ]
      .filter(Boolean)
      .join(' · ') || null
  const delegatedStates = useMemo(
    () =>
      delegated.all.map((item) =>
        sessionDisplayState(mergeSessions([], [item])[0]!),
      ),
    [delegated.all],
  )
  const delegatedCount = delegated.all.length
  const totalChildren = agents.length + delegatedCount
  const working =
    agents.filter((a) => a.state === 'running').length +
    delegatedStates.filter((s) => s.status === 'working').length
  const settled =
    agents.filter((a) => a.state !== 'running' && a.state !== 'scheduled')
      .length +
    delegatedStates.filter(
      (s) =>
        s.status === 'done' || s.status === 'failed' || s.status === 'paused',
    ).length
  const tokens = agents.reduce((sum, a) => sum + (a.tokens ?? 0), 0)
  const roots = forest.roots
  const rootChildrenCount = roots.length + delegated.roots.length
  const rootChosen = !chosen
  const chooseRoot = () => onSelect(undefined)
  const rootBranchItems: BranchItem[] = [
    ...roots.map((kid, i) => ({
      key: kid.tool_use_id,
      node: (
        <AgentNode
          agent={kid}
          forest={forest}
          driver={driver}
          level={2}
          setSize={rootChildrenCount}
          position={i + 1}
          selected={chosen?.tool_use_id}
          tabStop={tabStop}
          onActive={setActive}
          onSelect={onSelect}
          seen={new Set()}
        />
      ),
    })),
    ...delegated.roots.map((kid, i) => ({
      key: `delegated:${kid.run_ref}`,
      node: (
        <DelegatedSessionNode
          child={kid}
          childrenOf={delegated.childrenOf}
          level={2}
          setSize={rootChildrenCount}
          position={roots.length + i + 1}
          tabStop={tabStop}
          onActive={setActive}
          onOpenSession={openSession}
          seen={new Set()}
        />
      ),
    })),
  ]

  return (
    <section
      data-testid="session-lineage"
      aria-labelledby={`${ids}-title`}
      className="flex min-w-0 flex-col gap-3"
    >
      <div className="flex min-w-0 items-baseline justify-between gap-2">
        <h3
          id={`${ids}-title`}
          className="text-overline font-medium text-text-3 uppercase"
        >
          {t('lineage.title')}
        </h3>
        {totalChildren ? (
          <p
            data-testid="lineage-summary"
            className="min-w-0 truncate text-metadata tabular-nums text-text-3"
          >
            {[
              t('lineage.agents', {
                count: totalChildren + 1,
                n: formatInt(totalChildren + 1),
              }),
              working
                ? t('lineage.working', {
                    count: working,
                    n: formatInt(working),
                  })
                : t('agentView.settled', {
                    count: settled,
                    n: formatInt(settled),
                  }),
              tokens
                ? t('agentView.total', { value: formatTokens(tokens) })
                : null,
            ]
              .filter(Boolean)
              .join(' · ')}
          </p>
        ) : null}
      </div>

      {delegated.parent ? (
        <div
          data-testid="lineage-delegated-from"
          className="flex min-w-0 items-center gap-1.5 rounded-card border border-line bg-surface px-2.5 py-1.5 text-caption text-text"
        >
          <CornerDownRight
            aria-hidden="true"
            className="size-3.5 shrink-0 text-text-3"
          />
          <span className="shrink-0 text-text-2">
            {delegationText(t, 'delegatedFrom', {
              defaultValue: 'Delegated from',
            })}
          </span>{' '}
          {delegated.parent.href ? (
            <AppLink
              href={delegated.parent.href}
              data-testid="lineage-parent-link"
              title={delegated.parent.title}
              onClick={
                onOpenSession && delegated.parent.address
                  ? (event) => {
                      event.preventDefault()
                      onOpenSession(delegated.parent!.address!)
                    }
                  : undefined
              }
              className="min-w-0 truncate font-medium underline-offset-2 hover:underline focus-ring"
            >
              {delegated.parent.label}
            </AppLink>
          ) : (
            <span
              title={delegated.parent.title}
              className="min-w-0 truncate font-medium text-text"
            >
              {delegated.parent.label}
            </span>
          )}
        </div>
      ) : null}

      <div
        ref={tree}
        role="tree"
        aria-label={t('lineage.tree')}
        className="flex min-w-0 flex-col"
      >
        {/* THE SESSION'S OWN AGENT, the root of the lineage. */}
        <div
          role="treeitem"
          data-testid="lineage-root"
          data-agent="session"
          aria-level={1}
          aria-setsize={1}
          aria-posinset={1}
          aria-expanded={rootChildrenCount ? expanded : undefined}
          aria-selected={rootChosen}
          aria-labelledby={[
            `${ids}-root-name`,
            `${ids}-root-role`,
            modelEffort || driver ? `${ids}-root-model` : '',
            `${ids}-root-facts`,
          ]
            .filter(Boolean)
            .join(' ')}
          tabIndex={tabStop === 'session' ? 0 : -1}
          onFocus={(event) => {
            if (event.target === event.currentTarget) setActive('session')
          }}
          onKeyDown={(event) =>
            treeKeys(event, {
              level: 1,
              branch: rootChildrenCount > 0,
              expanded,
              setExpanded,
              choose: chooseRoot,
            })
          }
          onClick={chooseRoot}
          className={cn(CARD, 'gap-2 px-3 py-2.5', rootChosen && CHOSEN)}
        >
          <span className="flex min-w-0 items-center gap-2.5">
            <SessionStatusOnMark session={session} driver={driver} />
            <span className="flex min-w-0 flex-1 flex-col">
              <span
                id={`${ids}-root-name`}
                title={name}
                className="min-w-0 truncate text-body font-medium text-text"
              >
                {name}
              </span>{' '}
              <span className="flex min-w-0 items-center gap-1.5 text-caption text-text-2">
                <Tag id={`${ids}-root-role`} tone="accent">
                  {t('lineage.main')}
                </Tag>{' '}
                {modelEffort || driver ? (
                  <span
                    id={`${ids}-root-model`}
                    data-testid="lineage-root-model"
                    className="min-w-0 truncate"
                    title={model ?? undefined}
                  >
                    {[driver ? toolName(driver) : null, modelEffort]
                      .filter(Boolean)
                      .join(' · ')}
                  </span>
                ) : null}
              </span>
            </span>
            {rootChildrenCount ? (
              <Fold
                name={name}
                expanded={expanded}
                onToggle={() => {
                  setActive('session')
                  setExpanded(!expanded)
                }}
              />
            ) : null}
          </span>{' '}
          <dl
            id={`${ids}-root-facts`}
            data-testid="lineage-root-facts"
            className="grid min-w-0 grid-cols-2 gap-x-3 gap-y-1.5 border-t border-line pt-2"
          >
            <Fact label={t('context.facts.state')}>
              <span className="inline-flex min-w-0 flex-wrap items-center gap-1.5">
                <StateWord session={session} />
              </span>
            </Fact>
            {run?.cost_micro_usd != null ? (
              <Fact label={t('context.facts.cost')}>
                <span className="tabular-nums">
                  {formatMicroUsd(run.cost_micro_usd)}
                </span>
              </Fact>
            ) : null}
            {folder ? (
              <Fact label={t('context.folder')}>
                <span className="block truncate" title={folder}>
                  {folder}
                </span>
              </Fact>
            ) : null}
            {agents.length ? (
              <Fact label={t('lineage.subagents')}>
                <span className="tabular-nums">{formatInt(agents.length)}</span>
              </Fact>
            ) : null}
            {delegatedCount ? (
              <Fact
                label={delegationText(t, 'delegatedSessions', {
                  defaultValue: 'Delegated',
                })}
              >
                <span className="tabular-nums">
                  {formatInt(delegatedCount)}
                </span>
              </Fact>
            ) : null}
          </dl>
        </div>
        {rootChildrenCount && expanded ? (
          <Children items={rootBranchItems} level={2} />
        ) : null}
      </div>

      {read === 'loading' ? (
        <div aria-busy="true" className="flex flex-col gap-2 ps-8">
          <Skeleton className="h-14 w-full" />
          <Skeleton className="h-14 w-5/6" />
        </div>
      ) : read === 'failed' ? (
        <div
          role="alert"
          className="flex items-center gap-2 text-caption text-warning"
        >
          <span className="min-w-0 flex-1">{t('activity.failed')}</span>
          {onRetry ? (
            <Button variant="secondary" size="sm" onClick={onRetry} offlineOk>
              {t('common:actions.retry')}
            </Button>
          ) : null}
        </div>
      ) : read === 'missing' ? (
        <PaneNote data-testid="lineage-missing" icon={<Network aria-hidden />}>
          {t('activity.missing')}
        </PaneNote>
      ) : read === 'unread' && !delegatedCount ? (
        <PaneNote data-testid="lineage-unread" icon={<Network aria-hidden />}>
          {t('lineage.unread', {
            tool: driver ? toolName(driver) : t('agentView.session'),
          })}
        </PaneNote>
      ) : read === 'read' && !totalChildren ? (
        <PaneNote data-testid="lineage-none" icon={<Network aria-hidden />}>
          {t('lineage.none')}
        </PaneNote>
      ) : null}

      {chosen && run ? (
        <AgentCard
          key={chosen.tool_use_id}
          run={run}
          agent={chosen}
          agents={agents}
          forest={forest}
          driver={driver}
          onSelect={onSelect}
        />
      ) : null}
    </section>
  )
}

/** The session's tool mark with the session's own status on its corner, as every list
 * reads that status. */
function SessionStatusOnMark({
  session,
  driver,
}: {
  session: UnifiedSession
  driver: string | null
}) {
  return (
    <SessionToolMark
      driver={driver}
      status={sessionDisplayState(session).status}
      size="lg"
    />
  )
}

/**
 * The card of one agent, under the tree: what it was asked, the tools it called and what it
 * answered, with its figures, its context and its conversation one fold away.
 */
function AgentCard({
  run,
  agent,
  agents,
  forest,
  driver,
  onSelect,
}: {
  run: RunDTO
  agent: ActivityAgentDTO
  agents: readonly ActivityAgentDTO[]
  forest: AgentForest
  driver: string | null
  onSelect: (toolUseId: string | undefined) => void
}) {
  const { t } = useTranslation('sessions')
  const ids = useId()
  const word = useAgentStateWord()
  const time = useAgentTime(agent)
  const transcripts = readsAgentTranscripts(run)
  const readable = transcripts && !!agent.agent_id && !agent.awaiting_transcript
  const transcript = useAgentTranscript(run, agent, readable)
  const turns = readable ? (transcript.data?.turns ?? []) : []
  const name = agentName(t, agent)
  const role = roleWords(agent.type)
  const model = agentModel(t, agent)
  const path = agentPath(forest, agent)
  const parent = path.length > 1 ? path[path.length - 2] : undefined
  const asked = turns.find((turn) => turn.role === 'user')?.text.trim()
  const tools = turns.filter((turn) => turn.role === 'tool')
  // One count for the whole card: the engine's, or the calls read here where they are more
  // (a running agent's newest, a page the engine has not counted).
  const toolCalls = Math.max(agent.tool_uses ?? 0, tools.length)
  const answered =
    summaryOf(agent, agent.description ?? '') ||
    [...turns]
      .reverse()
      .find((turn) => turn.role === 'assistant' || turn.role === 'result')
      ?.text.trim()
  const stoppedBy = agent.stopped_with
    ? agents.find((a) => a.agent_id === agent.stopped_with)
    : undefined
  const percent = agent.context?.context_percent
  return (
    <section
      data-testid="lineage-card"
      aria-labelledby={`${ids}-heading`}
      className="flex min-w-0 flex-col rounded-card border border-line bg-surface shadow-[var(--shadow-card)]"
    >
      <div className="flex min-w-0 items-start gap-2.5 border-b border-line px-3 py-2.5">
        <SessionToolMark
          driver={driver}
          status={AGENT_STATUS[agent.state]}
          size="base"
        />
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <h4
            id={`${ids}-heading`}
            className="min-w-0 text-body font-medium break-words text-text"
          >
            {name}
          </h4>
          <p className="flex min-w-0 flex-wrap items-center gap-1.5 text-caption text-text-2">
            {role ? <Tag>{role}</Tag> : null}
            {model ? <span className="min-w-0 truncate">{model}</span> : null}
          </p>
        </div>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={t('agentView.backToSession')}
          data-testid="lineage-card-close"
          onClick={() => onSelect(undefined)}
        >
          <X aria-hidden />
        </Button>
      </div>

      <dl className="grid min-w-0 grid-cols-2 gap-x-3 gap-y-2 px-3 py-2.5">
        <Fact label={t('context.facts.state')}>
          <StatusChip
            tone={AGENT_TONE[agent.state]}
            ring={agent.state === 'running'}
          >
            {word(agent.state)}
          </StatusChip>
        </Fact>
        {time ? (
          <Fact label={t('lineage.duration')}>
            <span className="tabular-nums">{time}</span>
          </Fact>
        ) : null}
        <Fact label={t('lineage.toolCalls')}>
          <span className="tabular-nums">{formatInt(toolCalls)}</span>
        </Fact>
        {agent.tokens ? (
          <Fact label={t('lineage.tokens')}>
            <span className="tabular-nums">
              {formatTokens(agent.tokens)}
              {percent != null
                ? ` · ${t('agentView.ofWindow', { percent: formatPercent(percent) })}`
                : ''}
            </span>
          </Fact>
        ) : null}
        <Fact label={t('lineage.spawnedBy')} wide>
          <button
            type="button"
            onClick={() => onSelect(parent?.tool_use_id)}
            className="max-w-full truncate rounded-sm text-start underline-offset-2 hover:underline focus-ring"
          >
            {parent ? agentName(t, parent) : t('agentView.session')}
          </button>
        </Fact>
      </dl>

      {agent.stopped_with ? (
        <p
          data-testid="agent-stopped-with"
          className="mx-3 mb-2 text-caption text-text-2"
        >
          {stoppedBy
            ? t('agentView.stoppedWith', { name: agentName(t, stoppedBy) })
            : t('agentView.stoppedWithParent')}
        </p>
      ) : null}

      <div className="flex min-w-0 flex-col gap-3 border-t border-line px-3 py-2.5">
        <CardPart title={t('lineage.task')} testId="lineage-task">
          {readable && transcript.isPending ? (
            <Skeleton className="h-4 w-3/4" />
          ) : (
            <Clamped text={asked || agent.description || ''} />
          )}
        </CardPart>
        {tools.length ? (
          <CardPart
            title={`${t('lineage.toolCalls')} · ${formatInt(toolCalls)}`}
            testId="lineage-tools"
          >
            <ul className="flex min-w-0 flex-col gap-0.5">
              {tools.slice(-5).map((tool, i) => {
                const parsed = toolCallFromText(tool.text, run.workspace_path)
                const formatted = parsed ? callWords(t, parsed, false) : null
                const firstLine = tool.text.split('\n', 1)[0]
                return (
                  <li
                    key={i}
                    title={
                      formatted
                        ? [formatted.verb, formatted.target]
                            .filter(Boolean)
                            .join(' ')
                        : tool.text
                    }
                    className="truncate text-caption text-text-2"
                  >
                    {formatted ? (
                      <>
                        <span className="font-medium text-text">
                          {formatted.verb}
                        </span>
                        {formatted.target ? (
                          <>
                            {' '}
                            <span className="font-mono text-mono-s text-text-2">
                              {formatted.target}
                            </span>
                          </>
                        ) : null}
                      </>
                    ) : (
                      <span className="font-mono text-mono-s">{firstLine}</span>
                    )}
                  </li>
                )
              })}
            </ul>
          </CardPart>
        ) : null}
        {answered ? (
          <CardPart title={t('lineage.outcome')} testId="lineage-outcome">
            <Clamped text={answered} />
          </CardPart>
        ) : null}
        {!transcripts ? (
          <p
            data-testid="agent-no-transcript"
            className="text-caption text-text-2"
          >
            {t('agentView.noTranscript', {
              tool: toolName(run.provider_driver ?? ''),
            })}
          </p>
        ) : agent.awaiting_transcript ? (
          <p
            data-testid="agent-awaiting-transcript"
            className="text-caption text-text-2"
          >
            {t('agentView.awaitingTranscript')}
          </p>
        ) : !agent.agent_id ? (
          <p data-testid="agent-not-named" className="text-caption text-text-2">
            {t('agentView.notNamed')}
          </p>
        ) : null}
      </div>

      {agent.context || readable ? (
        <div className="flex min-w-0 flex-col border-t border-line">
          {agent.context ? (
            <Disclosure title={t('activity.context')} testId="lineage-context">
              <ContextFacts run={run} context={agent.context} />
            </Disclosure>
          ) : null}
          {readable ? (
            <Disclosure
              title={t('agentView.conversation')}
              testId="lineage-conversation"
            >
              <AgentConversation run={run} agent={agent} />
            </Disclosure>
          ) : null}
        </div>
      ) : null}
    </section>
  )
}

/** A part of the agent's card: its name over its words. */
function CardPart({
  title,
  testId,
  children,
}: {
  title: string
  testId: string
  children: ReactNode
}) {
  return (
    <div data-testid={testId} className="flex min-w-0 flex-col gap-1">
      <h5 className="text-metadata font-medium text-text-3">{title}</h5>
      {children}
    </div>
  )
}

/** A fold of the agent's card, closed until it is asked for. */
function Disclosure({
  title,
  testId,
  children,
}: {
  title: string
  testId: string
  children: ReactNode
}) {
  return (
    <details
      data-testid={testId}
      className="group/fold border-t border-line first:border-t-0"
    >
      <summary className="flex cursor-pointer list-none items-center gap-1.5 px-3 py-2 text-caption font-medium text-text outline-none hover:bg-hover focus-ring [&::-webkit-details-marker]:hidden">
        <ChevronRight
          aria-hidden
          className="size-3.5 text-text-3 transition-transform group-open/fold:rotate-90 motion-reduce:transition-none"
        />
        {title}
      </summary>
      <div className="min-w-0 px-3 pb-2.5">{children}</div>
    </details>
  )
}

/** A text cut at six lines, whole on asking. */
function Clamped({ text }: { text: string }) {
  const { t } = useTranslation('sessions')
  const [whole, setWhole] = useState(false)
  const long = text.length > 320 || text.split('\n').length > 6
  if (!text) return null
  return (
    <div className="flex min-w-0 flex-col items-start gap-1">
      <p
        className={cn(
          'min-w-0 whitespace-pre-wrap text-caption text-text [overflow-wrap:anywhere]',
          long && !whole && 'line-clamp-6',
        )}
      >
        {text}
      </p>
      {long ? (
        <Button variant="link" size="sm" onClick={() => setWhole(!whole)}>
          {whole ? t('conversation.showLess') : t('conversation.showAll')}
        </Button>
      ) : null}
    </div>
  )
}
