// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE WORK BETWEEN TWO REPLIES. The conversation folds the calls between two
// other rows into one quiet line that says what they did, where they happened: above the
// reply they led to. Open, it is one line per call, an edit with its diff, a subagent under
// its Agent row. While the turn works, its newest work is open by itself: what runs now, with
// its clock, over the steps before it. A finished turn says how long it worked on its last
// work; when it ended and what it took are in the foot of its reply (TurnMeta).
// session-conversation.tsx paints the rest of the thread.
import {
  Bot,
  Brain,
  Check,
  ChevronRight,
  FilePen,
  FileText,
  GitBranch,
  GitFork,
  Globe,
  ListChecks,
  Plug,
  Search,
  SquareTerminal,
  Wrench,
  type LucideIcon,
} from 'lucide-react'
import {
  memo,
  useContext,
  useId,
  useState,
  type MouseEvent,
  type ReactNode,
} from 'react'
import type { TFunction } from 'i18next'
import { Trans, useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { PathText } from '@/components/ui/path-text'
import { StatusDot } from '@/components/ui/status-chip'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  formatDateTime,
  formatTurnCost,
  formatDuration,
  formatInt,
  formatTimeOfDay,
} from '@/lib/format'
import { cn } from '@/lib/utils'
import { modelName } from '@/features/agentops/model-name'
import { AgentLine } from './agent-line'
import { useOpenAgent } from './open-agent'
import type { ConversationItem } from './conversation-frames'
import {
  CallDetails,
  RawRow,
  ThinkingClock,
  ThoughtRow,
  useDetailsOpen,
} from './conversation-call'
import {
  ConversationOpenScope,
  setRowsOpen,
  useRowOpen,
} from './conversation-open'
import { DiffCounts, DiffLines } from './diff-lines'
import { LiveOutput } from './live-output'
import { MarkdownText } from './markdown-text'
import { samePlain } from './same-plain'
import { parseMarkdown, plainText } from './markdown'
import { ToolTarget } from './tool-target'
import { useClock } from '@/features/shared/clock'
import './i18n'

export { TurnTasks } from './conversation-call'

/** Each Agent call's own calls and replies, by its call id, and every item's place in
 * the thread: a call holds only what came after it, so no row can hold itself. */
interface Nested {
  byCall: ReadonlyMap<string, ConversationItem[]>
  place: ReadonlyMap<ConversationItem, number>
}

/** `turn` is the result the turn ended with: a reply's foot tells when and what it took, and
 * the turn's last work how long it worked. */
export type Part =
  | { kind: 'item'; item: ConversationItem; turn?: ConversationItem }
  | { kind: 'card'; item: ConversationItem }
  | {
      kind: 'work'
      items: ConversationItem[]
      nested: Nested
      turn?: ConversationItem
    }
  /** The end of a turn no reply tells: one that failed, was stopped or cut short, or that
   * answered nothing. `timed` is whether its work already says how long it took. */
  | { kind: 'turn'; item: ConversationItem; timed: boolean }

/**
 * The items as the thread paints them, in the order they happened. The calls between two
 * other rows (a reply, the person's turn, a notice) are one work row; a subagent's calls and
 * replies belong to the Agent call that started it, wherever they arrive. The end of a turn
 * moves nothing: its reply and its last work tell it, or a row of its own says how it ended.
 * Every call is in the document, one click away. The session-start frame is
 * no row: its model and folder are in the header, and it comes again before each later turn.
 */
export function threadParts(
  items: readonly ConversationItem[],
  authoritativeTodos = false,
): Part[] {
  const calls = new Map<string, ConversationItem>()
  const byCall = new Map<string, ConversationItem[]>()
  const place = new Map<ConversationItem, number>()
  const nested: Nested = { byCall, place }
  const parts: Part[] = []
  let turnStart = 0
  // A todo call sends the whole list each time: only the newest list is a card, the older
  // calls stay in the work rows.
  const lastTodos = items
    .map((i) => i.toolCard?.kind === 'todos' && !i.parentToolId)
    .lastIndexOf(true)
  for (const [index, item] of items.entries()) {
    place.set(item, index)
    if (item.kind === 'system' && item.systemKind === 'init') continue
    const parent = item.parentToolId
    if (item.kind === 'tool' && item.toolId) calls.set(item.toolId, item)
    if (parent && parent !== item.toolId && calls.has(parent)) {
      const own = byCall.get(parent)
      if (own) own.push(item)
      else byCall.set(parent, [item])
      continue
    }
    const last = parts[parts.length - 1]
    if (item.systemKind === 'taskEnded') {
      // Background work that ended after its own turn is work of the turn it started: its
      // call again, with all it did.
      const call = calls.get(item.toolId ?? '')
      if (!call) continue
      const ended = { ...call, id: item.id, taskEnded: true }
      place.set(ended, place.get(call) ?? index)
      if (last?.kind === 'work') last.items.push(ended)
      else parts.push({ kind: 'work', items: [ended], nested })
      continue
    }
    if (item.kind === 'result') {
      const turn = parts.slice(turnStart)
      const work = turn.findLast((part) => part.kind === 'work')
      if (work) work.turn = item
      const end = turn.findLast(
        (part) => part.kind !== 'item' || part.item.kind !== 'system',
      )
      const answered =
        !item.interrupted && !item.resultFailed && !item.stopReason
      if (answered && end?.kind === 'item' && end.item.kind === 'assistant')
        end.turn = item
      else parts.push({ kind: 'turn', item, timed: !!work })
      turnStart = parts.length
    } else if (!inWork(item)) {
      parts.push({ kind: 'item', item })
      if (item.kind === 'operator') turnStart = parts.length
    } else if (
      item.kind === 'tool' &&
      item.toolCard &&
      (item.toolCard.kind !== 'todos' ||
        (!authoritativeTodos && index === lastTodos))
    )
      parts.push({ kind: 'card', item })
    else if (last?.kind === 'work') last.items.push(item)
    else parts.push({ kind: 'work', items: [item], nested })
  }
  return parts
}

/** What joins the work between two replies: a call, a thought and a record
 * this console does not read, each a quiet row of it. */
function inWork(item: ConversationItem): boolean {
  return (
    item.kind === 'tool' || item.kind === 'thought' || item.kind === 'unknown'
  )
}

type Category = 'command' | 'edit' | 'agent' | 'read' | 'search' | 'other'

/** What a call does to the folder, by its tool: the words and the glyph of its row. */
function categoryOf(item: ConversationItem): Category {
  if (item.toolCommand) return 'command'
  if (
    item.toolKind === 'command' ||
    item.toolKind === 'edit' ||
    item.toolKind === 'agent' ||
    item.toolKind === 'read' ||
    item.toolKind === 'search'
  )
    return item.toolKind
  switch ((item.toolName ?? '').toLowerCase()) {
    case 'bash':
    case 'command':
    case 'shell':
      return 'command'
    case 'edit':
    case 'write':
    case 'multiedit':
    case 'notebookedit':
      return 'edit'
    case 'agent':
    case 'task':
    case 'start_subagent':
    case 'invoke_subagent':
      return 'agent'
    case 'read':
      return 'read'
    case 'grep':
    case 'glob':
    case 'ls':
    case 'search':
      return 'search'
    default:
      return 'other'
  }
}

/** A call runs in the foreground: the tool says so, or it has neither an answer, a
 * failure nor an outcome yet. A call in the background is not waited on. */
export function isRunning(item: ConversationItem): boolean {
  if (item.kind !== 'tool' || item.toolFailed) return false
  if (item.toolStatus !== undefined) return item.toolStatus === 'running'
  return !item.toolBackground && item.toolResultSummary === undefined
}

/** The call answered, or the task it started completed: done, and only then counted. */
function isAnswered(item: ConversationItem): boolean {
  if (item.kind !== 'tool' || item.toolFailed) return false
  if (item.toolStatus !== undefined) return item.toolStatus === 'completed'
  return !item.toolBackground && item.toolResultSummary !== undefined
}

/** How long a call has run: the tool's own clock, or the time since it was called. */
function elapsedSeconds(item: ConversationItem, now: number): number {
  const since = item.at ? (now - Date.parse(item.at)) / 1000 : 0
  return Math.max(
    item.toolElapsedSeconds ?? 0,
    Number.isFinite(since) ? since : 0,
  )
}

const RANK: Category[] = ['command', 'edit', 'agent', 'read', 'search', 'other']

/**
 * What the calls did, in words (T3's activity rule): at most two kinds, commands and edits
 * before agents, reads and searches. A failed call is never counted as done; it is named on
 * its own. Files are counted by their path, and where one is missing the words say "files"
 * rather than guess a number.
 */
function workWords(
  t: TFunction,
  items: readonly ConversationItem[],
): { done: string; failed: string | null } {
  // A call counts once it answered; one that failed is named; one stopped or never
  // answered is neither done nor failed, and stays one click away.
  const thoughts = items.filter((item) => item.kind === 'thought')
  const others = items.filter((item) => item.kind === 'unknown').length
  const ended = items.filter((item) => item.taskEnded)
  const endedAgents = ended.filter((item) => categoryOf(item) === 'agent')
  items = items.filter((item) => item.kind === 'tool' && !item.taskEnded)
  const done = items.filter(isAnswered)
  const failed = items.filter((item) => item.toolFailed).length
  const stopped = items.filter((item) => item.toolStatus === 'stopped').length
  const background = items.filter(
    (item) =>
      item.toolBackground && item.toolStatus === undefined && !item.toolFailed,
  ).length
  const files = (list: ConversationItem[]) =>
    list.some((item) => !item.toolArgsSummary)
      ? undefined
      : new Set(list.map((item) => item.toolArgsSummary)).size
  const named = RANK.flatMap((category) => {
    const list = done.filter((item) => categoryOf(item) === category)
    if (list.length === 0) return []
    const count = files(list)
    switch (category) {
      case 'command':
        return [t('conversation.work.ran', { count: list.length })]
      case 'edit':
        return [
          count === undefined
            ? t('conversation.work.editedSome')
            : t('conversation.work.edited', { count }),
        ]
      case 'agent':
        return [t('conversation.work.agents', { count: list.length })]
      case 'read':
        return [
          count === undefined
            ? t('conversation.work.readSome')
            : t('conversation.work.read', { count }),
        ]
      case 'search':
        return [t('conversation.work.searched', { count: list.length })]
      default:
        return [t('conversation.work.used', { count: list.length })]
    }
  }).slice(0, 2)
  const still = [
    background > 0
      ? t('conversation.work.background', { count: background })
      : '',
    stopped > 0 ? t('conversation.work.stopped', { count: stopped }) : '',
    endedAgents.length > 0
      ? t('conversation.work.agentsEnded', { count: endedAgents.length })
      : '',
    ended.length > endedAgents.length
      ? t('conversation.work.tasksEnded', {
          count: ended.length - endedAgents.length,
        })
      : '',
  ].filter(Boolean)
  // Calls that neither answered, failed, stopped nor run in the background (a session that
  // ended under them) are told in the broader words: no row is left without any.
  const words = [
    ...named,
    ...still,
    others > 0 ? t('conversation.work.others', { count: others }) : '',
  ].filter(Boolean)
  if (words.length === 0 && failed === 0) {
    const thought = thoughts.reduce((ms, i) => ms + (i.durationMs ?? 0), 0)
    words.push(
      items.length > 0 || thoughts.length === 0
        ? t('conversation.work.used', { count: items.length })
        : thought >= 1000
          ? t('conversation.thought.for', { duration: formatDuration(thought) })
          : t('conversation.work.thought'),
    )
  }
  return {
    done: words.join(t('conversation.work.join')),
    failed:
      failed > 0 ? t('conversation.work.failed', { count: failed }) : null,
  }
}

const capitalized = (words: string) =>
  words.charAt(0).toLocaleUpperCase() + words.slice(1)

/** Text shown as it is, in a Trans slot: React escapes a child, so nothing in it is markup. */
function PlainText({ text }: { text: string }) {
  return <>{text}</>
}

/** The live line of the calls that run: what they do, and for how long. A file the last
 * call reads or edits is named through PathText, whole. */
function liveWords(
  t: TFunction,
  running: readonly ConversationItem[],
  now: number,
): ReactNode {
  const lastCall = running[running.length - 1]!
  const category = categoryOf(lastCall)
  const target = lastCall.toolArgsSummary ?? ''
  const seconds = Math.floor(
    Math.max(...running.map((item) => elapsedSeconds(item, now))),
  )
  const duration = seconds >= 1 ? ` · ${formatDuration(seconds * 1000)}` : ''
  // Every category whose call names a path (read, edit, search) names it through PathText;
  // the words before it ("TODO · " of a Grep) stay text. Agent, command and other name none.
  const path = lastCall.toolPath
  if (
    path &&
    target.endsWith(path) &&
    (category === 'read' || category === 'edit' || category === 'search')
  )
    return (
      <span className="flex min-w-0 items-center whitespace-pre">
        <Trans
          t={t}
          i18nKey={`conversation.running.${category}Path`}
          components={{
            // The agent's own text (a Grep's pattern) is a child, never markup: Trans
            // parses only the catalog sentence.
            lead: (
              <PlainText text={target.slice(0, target.length - path.length)} />
            ),
            path: (
              <PathText value={path} copy={false} tone="muted" size="small" />
            ),
          }}
        />
        {duration}
      </span>
    )
  const commands = running.filter((item) => categoryOf(item) === 'command')
  const command = (lastCall.toolCommand ?? target).split('\n', 1)[0]?.trim()
  const what =
    category === 'command'
      ? commands.length === 1 && command
        ? t('conversation.running.tool', { tool: command })
        : t('conversation.running.command', { count: commands.length })
      : category === 'agent'
        ? t('conversation.running.agent', {
            name: target || lastCall.toolName,
          })
        : category === 'other' || !target
          ? t('conversation.running.tool', {
              tool: lastCall.toolName ?? t('conversation.tool'),
            })
          : t(`conversation.running.${category}`, { target })
  return `${what}${duration}`
}

/** How many of its finished steps a turn that works shows by itself. */
const LIVE_STEPS = 6

/**
 * THE WORK BETWEEN TWO REPLIES IS ONE QUIET LINE above the reply it led to: «Worked for 43s ·
 * Ran 3 commands, edited 2 files», closed. Open, it is one line per call, an edit with its
 * diff, a subagent under its Agent row. No frame and no fill: it is what the agent did, not a
 * card beside what it said. While the turn works on it (`active`) the line is what runs now,
 * «Running make test · 1m 30s», with Esc to interrupt where the turn can be, over the steps
 * before it and the reasoning as it arrives; a click on it opens all of it, or puts it away.
 */
function WorkRowView({
  items,
  nested,
  turn,
  runRef,
  driver,
  selectedId,
  onInspect,
  live,
  active = false,
  running,
  canInterrupt,
}: {
  items: ConversationItem[]
  nested: Nested
  /** The turn it ended with, where it is that turn's last work. */
  turn?: ConversationItem
  runRef: string
  /** The session's tool (RunDTO.provider_driver): a row names it where it gave less. */
  driver?: string
  selectedId?: string | null
  onInspect?: (item: ConversationItem) => void
  live: boolean
  /** The newest work of a turn that still works. */
  active?: boolean
  running: readonly ConversationItem[]
  canInterrupt: boolean
}) {
  const { t } = useTranslation('sessions')
  const words = workWords(t, items)
  // What the work did, after how long its turn took.
  const label = [
    turn?.durationMs === undefined
      ? null
      : t('conversation.workedFor', {
          duration: formatDuration(turn.durationMs),
        }),
    words.done ? capitalized(words.done) : null,
  ]
    .filter(Boolean)
    .join(' · ')
  const id = `work-${items[0]?.id ?? ''}`
  const [chosen, setChosen] = useRowOpen(id)
  const [putAway, setPutAway] = useState(false)
  const thinking = active
    ? items.findLast((item) => item.kind === 'thought' && item.thinkingLive)
    : undefined
  // What runs is the line itself; a subagent is also a row, with what it does.
  const steps = active
    ? items.filter(
        (item) =>
          item !== thinking &&
          (categoryOf(item) === 'agent' || !running.includes(item)),
      )
    : []
  // What the call at work has written so far, where its tool sends it before it ends.
  const output = active
    ? running.findLast((item) => item.toolResultText?.trim())?.toolResultText
    : undefined
  const following =
    active &&
    !chosen &&
    !putAway &&
    (steps.length > 0 || !!thinking || !!output)
  const open = chosen || following
  const toggle = () => {
    setPutAway(open)
    setChosen(!open)
  }
  const shown = following ? steps.slice(-LIVE_STEPS) : items
  const earlier = following ? steps.length - shown.length : 0
  return (
    <li>
      <details
        data-testid="conversation-work"
        data-active={active || undefined}
        className="group/work work-fold"
        open={open}
        onToggle={(e) => {
          // The browser opened it itself (find in page).
          if (e.currentTarget.open !== open) toggle()
        }}
      >
        <summary
          tabIndex={0}
          onClick={(e) => {
            e.preventDefault()
            toggle()
          }}
          onKeyDown={(e) => {
            if (e.key !== 'Enter' || e.target !== e.currentTarget) return
            e.preventDefault()
            toggle()
          }}
          className={cn(
            'flex min-h-7 max-w-full cursor-pointer list-none items-center gap-1.5 rounded-ctl py-0.5 pe-1',
            'text-caption text-text-3 outline-none transition-colors hover:text-text-2 motion-reduce:transition-none max-[760px]:min-h-11',
            running.length === 0 && !thinking && 'w-fit',
            'focus-ring',
            '[&::-webkit-details-marker]:hidden',
          )}
        >
          {running.length > 0 ? (
            <LiveLine running={running} canInterrupt={canInterrupt} />
          ) : thinking ? (
            <span
              data-slot="work-thinking"
              className="flex min-w-0 flex-1 items-center gap-2 text-text-2"
            >
              <StatusDot tone="ok" ring />
              <Brain aria-hidden className="size-3.5 shrink-0 text-text-3" />
              <span
                key={thinking.id}
                className="live-status-shimmer inline-block min-w-0 truncate"
              >
                {t('conversation.thought.thinking')}
                <ThinkingClock since={thinking.at} />
              </span>
              {canInterrupt ? (
                <span className="ms-auto shrink-0 text-text-3">
                  {t('conversation.escToInterrupt')}
                </span>
              ) : null}
            </span>
          ) : (
            <>
              <WorkGlyphs items={items} />
              <span className="min-w-0 truncate tabular-nums">
                {label}
                {words.failed ? (
                  <>
                    {label ? ' · ' : ''}
                    <span className="text-danger">{words.failed}</span>
                  </>
                ) : null}
              </span>
            </>
          )}
          <ChevronRight
            aria-hidden
            className="size-3.5 shrink-0 transition-transform group-open/work:rotate-90 motion-reduce:transition-none"
          />
        </summary>
        {/* Beside a hairline, not in a box. */}
        <div className="ms-1.5 mt-0.5 mb-1 border-s border-line ps-2">
          {chosen ? (
            <ExpandAll items={items} nested={nested} also={[id]} />
          ) : null}
          {earlier > 0 ? (
            <Button variant="ghost" size="sm" onClick={() => setChosen(true)}>
              {t('conversation.work.earlier', { count: earlier })}
            </Button>
          ) : null}
          <ol className="flex flex-col">
            {shown.map((item) => (
              <CallRow
                key={item.id}
                item={item}
                nested={nested}
                runRef={runRef}
                driver={driver}
                selectedId={selectedId}
                onInspect={onInspect}
                live={live}
              />
            ))}
          </ol>
          {following && thinking?.thinkingText ? (
            <LiveThought text={thinking.thinkingText} />
          ) : null}
          {following && output ? <LiveOutput text={output} /> : null}
        </div>
      </details>
    </li>
  )
}

/** The reasoning as it arrives: its last lines, the newest at the foot. */
function LiveThought({ text }: { text: string }) {
  return (
    <div
      data-testid="thought-live"
      // Reversed, the box keeps its end in sight as the text grows, without a script.
      className="flex max-h-18 flex-col-reverse overflow-hidden px-2 py-1 text-caption whitespace-pre-wrap text-text-3 [overflow-wrap:anywhere]"
    >
      <p>{text.trimEnd().slice(-600)}</p>
    </div>
  )
}

/** Every row under these items that opens: each item, and a subagent's own, at any depth. */
function rowIds(items: readonly ConversationItem[], nested: Nested): string[] {
  const ids = new Set<string>()
  const walk = (list: readonly ConversationItem[]) => {
    for (const item of list) {
      if (ids.has(item.id)) continue
      ids.add(item.id)
      const own = item.toolId ? nested.byCall.get(item.toolId) : undefined
      if (own) walk(own)
    }
  }
  walk(items)
  return [...ids]
}

/**
 * «EXPAND ALL» AND «COLLAPSE ALL»: every row of the turn at once, its
 * subagents' included; collapsing also closes the turn's own line (`also`).
 */
function ExpandAll({
  items,
  nested,
  also = [],
}: {
  items: readonly ConversationItem[]
  nested: Nested
  also?: string[]
}) {
  const { t } = useTranslation('sessions')
  const scope = useContext(ConversationOpenScope)
  const ids = rowIds(items, nested)
  if (!scope || ids.length < 4) return null
  return (
    <div className="flex justify-end gap-1 px-1">
      <Button
        variant="ghost"
        size="sm"
        onClick={() => setRowsOpen(scope, ids, true)}
      >
        {t('conversation.call.expandAll')}
      </Button>
      <Button
        variant="ghost"
        size="sm"
        onClick={() => setRowsOpen(scope, [...ids, ...also], false)}
      >
        {t('conversation.call.collapseAll')}
      </Button>
    </div>
  )
}

/** How an ACP turn stopped, in words; an outcome this console does not know is shown as
 * the agent sent it. */
function stopText(t: TFunction, reason: string): string {
  switch (reason) {
    case 'cancelled':
      return t('conversation.stop.cancelled')
    case 'refusal':
      return t('conversation.stop.refusal')
    case 'max_tokens':
      return t('conversation.stop.maxTokens')
    case 'max_turn_requests':
      return t('conversation.stop.maxTurnRequests')
    default:
      return reason
  }
}

/**
 * WHEN A TURN ENDED AND WHAT IT TOOK, a quiet word in the foot of its reply beside Copy: the
 * time, and opened beside it how long the turn took, its model, its tokens, its cost and
 * Inspect. `words` come before the time on a turn no reply tells (TurnRow).
 */
export function TurnMeta({
  item,
  words,
  timed = false,
  modelName,
  tellsCost,
  onInspect,
}: {
  item: ConversationItem
  words?: ReactNode
  /** Its duration is told already, beside `words`. */
  timed?: boolean
  modelName: (id: string) => string
  tellsCost: boolean
  onInspect?: (item: ConversationItem) => void
}) {
  const { t, i18n } = useTranslation('sessions')
  // What a person opened stays open after a reload.
  const [open, setOpen] = useRowOpen(item.id)
  const id = useId()
  const at = item.at ? Date.parse(item.at) : Number.NaN
  const said = words ?? (Number.isNaN(at) ? t('conversation.answered') : null)
  const facts = [
    !timed && item.durationMs !== undefined
      ? formatDuration(item.durationMs)
      : null,
    item.model ? modelName(item.model) : null,
    item.inputTokens !== undefined || item.outputTokens !== undefined
      ? t('conversation.tokens', {
          input: formatInt(item.inputTokens ?? 0),
          output: formatInt(item.outputTokens ?? 0),
        })
      : null,
    tellsCost && item.costUsd !== undefined
      ? formatTurnCost(item.costUsd)
      : null,
  ].filter(Boolean)
  return (
    <div
      data-testid="conversation-item"
      data-item-id={item.id}
      data-kind="result"
      data-slot="turn-meta"
      className="flex min-w-0 flex-wrap items-center gap-x-2 text-caption text-text-3 tabular-nums"
    >
      <button
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen(!open)}
        className={cn(
          'inline-flex min-h-7 min-w-0 items-center rounded-ctl px-1 text-left outline-none hover:text-text-2 focus-ring max-[760px]:min-h-11',
          item.resultFailed && 'font-medium text-danger hover:text-danger',
        )}
      >
        <span className="truncate">
          {said}
          {said && !Number.isNaN(at) ? ' · ' : null}
          {Number.isNaN(at) ? null : (
            <Tooltip delayDuration={150}>
              <TooltipTrigger asChild>
                <time dateTime={item.at} data-slot="turn-timestamp">
                  {formatTimeOfDay(at, i18n.language)}
                </time>
              </TooltipTrigger>
              <TooltipContent side="top">
                {formatDateTime(item.at, i18n.language)}
              </TooltipContent>
            </Tooltip>
          )}
        </span>
      </button>
      <span
        id={id}
        hidden={!open}
        className={cn(open && 'flex min-w-0 flex-wrap items-center gap-x-3')}
      >
        {facts.length > 0 ? <span>{facts.join(' · ')}</span> : null}
        <InspectButton
          onClick={onInspect ? () => onInspect(item) : undefined}
        />
      </span>
    </div>
  )
}

/**
 * THE END OF A TURN NO REPLY TELLS is a line in words: the turn failed, the person interrupted
 * it, it was cut at a limit, or it ended without an answer. A failed result's text, which is
 * the failure, is under it.
 */
function TurnRowView({
  item,
  timed,
  onInspect,
  onFork,
  modelName,
  tellsCost,
}: {
  item: ConversationItem
  timed: boolean
  onInspect?: (item: ConversationItem) => void
  onFork?: (end: string) => void
  modelName: (id: string) => string
  tellsCost: boolean
}) {
  const { t } = useTranslation('sessions')
  const state = item.interrupted
    ? item.interruptedBy === 'agent'
      ? t('conversation.interruptedByAgent')
      : item.interruptedBy === 'system'
        ? t('conversation.interruptedBySystem')
        : t('conversation.interrupted')
    : item.resultFailed
      ? t('conversation.toolFailed')
      : item.stopReason
        ? stopText(t, item.stopReason)
        : null
  // How a turn that did not simply finish took is part of how it ended.
  const took =
    state && !timed && item.durationMs !== undefined
      ? formatDuration(item.durationMs)
      : null
  return (
    <li className="group/turn">
      <div className="flex items-center gap-2">
        <TurnMeta
          item={item}
          words={
            <span>
              {[state ?? t('conversation.answered'), took]
                .filter(Boolean)
                .join(' · ')}
            </span>
          }
          timed={timed || !!took}
          modelName={modelName}
          tellsCost={tellsCost}
          onInspect={onInspect}
        />
        {/* THE ONE BRANCH ACTION of a turn with no reply to hold it: an icon, shown on hover
            or focus. */}
        {onFork ? (
          <Tooltip delayDuration={150}>
            <TooltipTrigger asChild>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t('context.fork')}
                className="opacity-0 transition-opacity group-focus-within/turn:opacity-100 group-hover/turn:opacity-100 pointer-coarse:opacity-100"
                onClick={() => onFork(item.id)}
              >
                <GitFork aria-hidden />
              </Button>
            </TooltipTrigger>
            <TooltipContent side="top">{t('context.fork')}</TooltipContent>
          </Tooltip>
        ) : null}
      </div>
      {item.resultFailed && item.text ? (
        <p
          data-slot="result-failure"
          className="whitespace-pre-wrap break-words px-1 pb-1 text-caption text-danger"
        >
          {item.text}
        </p>
      ) : null}
    </li>
  )
}

/** The live line of the calls that run, with their clock: only this line ticks, the rest
 * of the thread does not paint again every second. The clock ticks inside the log, which a
 * screen reader reads out on every change, so the line itself is not announced. */
function LiveLine({
  running,
  canInterrupt,
}: {
  running: readonly ConversationItem[]
  canInterrupt: boolean
}) {
  const { t } = useTranslation('sessions')
  const now = useClock()
  return (
    <span
      data-testid="conversation-live"
      aria-live="off"
      className="flex min-w-0 flex-1 items-center gap-2 text-text-2"
    >
      <StatusDot tone="ok" ring />
      <span
        key={running[running.length - 1]?.id}
        className="live-status-shimmer min-w-0 truncate tabular-nums"
      >
        {liveWords(t, running, now)}
      </span>
      {canInterrupt ? (
        <span className="ms-auto shrink-0 text-text-3">
          {t('conversation.escToInterrupt')}
        </span>
      ) : null}
    </span>
  )
}

/** The line of a turn that works with no call running: the model thinking or writing.
 * `since` is the sent message's time, absent while the tool has not shown it yet. */
export function WorkingLine({
  since,
  canInterrupt,
}: {
  since?: string
  canInterrupt: boolean
}) {
  const { t } = useTranslation('sessions')
  const now = useClock()
  const elapsed = since ? now - Date.parse(since) : Number.NaN
  return (
    <p
      data-testid="conversation-working"
      aria-live="off"
      // On the line of the work above it.
      className="flex min-h-8 items-center gap-2 py-1 text-caption text-text-2"
    >
      <StatusDot tone="ok" ring />
      <span className="live-status-shimmer min-w-0 truncate tabular-nums">
        {t('conversation.working')}
        {elapsed >= 1000 ? ` · ${formatDuration(elapsed)}` : ''}
      </span>
      {canInterrupt ? (
        <span className="ms-auto shrink-0 text-text-3">
          {t('conversation.escToInterrupt')}
        </span>
      ) : null}
    </p>
  )
}

/** One row of a work row: a thought, a record this console does not read, an Agent call
 * with its subagent's work, or a tool call. */
function CallRow({
  item,
  nested,
  ...rest
}: {
  item: ConversationItem
  nested: Nested
  runRef: string
  driver?: string
  selectedId?: string | null
  onInspect?: (item: ConversationItem) => void
  live: boolean
}) {
  if (item.kind === 'thought')
    return <ThoughtRow item={item} driver={rest.driver} />
  if (item.kind === 'unknown') return <RawRow item={item} />
  const at = nested.place.get(item) ?? -1
  const own = (
    item.toolId ? nested.byCall.get(item.toolId) : undefined
  )?.filter((child) => (nested.place.get(child) ?? -1) > at)
  if (categoryOf(item) === 'agent' || own?.length)
    return <AgentRow item={item} own={own ?? []} nested={nested} {...rest} />
  return (
    <ToolRow
      item={item}
      selected={rest.selectedId === item.id}
      onInspect={rest.onInspect}
      live={rest.live}
      runRef={rest.runRef}
      driver={rest.driver}
    />
  )
}

/** A subagent's name: what it was asked to do and its type. */
function agentWords(item: ConversationItem): string {
  const input = asInput(item)
  const description =
    (typeof input.description === 'string' && input.description) ||
    (typeof input.Role === 'string' && input.Role) ||
    (typeof input.Prompt === 'string' && input.Prompt) ||
    item.toolArgsSummary ||
    item.toolName ||
    ''
  const type =
    (typeof input.subagent_type === 'string' && input.subagent_type) ||
    (typeof input.TypeName === 'string' && input.TypeName) ||
    ''
  return type ? `${description} · ${type}` : description
}

/** What an agent did last, in the words of its own row: the call it makes or made, or the
 * first line of what it wrote. */
function lastStep(
  t: TFunction,
  own: readonly ConversationItem[],
): string | undefined {
  const last = own.findLast(
    (child) =>
      child.kind === 'tool' ||
      child.kind === 'thought' ||
      (child.kind === 'assistant' && !!child.text),
  )
  if (!last) return undefined
  if (last.kind === 'thought')
    return t(
      last.thinkingLive
        ? 'conversation.thought.thinking'
        : 'conversation.thought.plain',
    )
  if (last.kind === 'assistant') return firstLine(last.text!)
  const { verb, target } = callWords(t, last, isRunning(last))
  return target ? `${verb} ${target}` : verb
}

function firstLine(markdown: string): string | undefined {
  return plainText(parseMarkdown(markdown))
    .split('\n')
    .find((line) => line.trim())
}

/**
 * A SUBAGENT IS ONE LINE UNDER ITS AGENT CALL (AgentLine): what it was asked and its type, its
 * model, what it does now or its one-line result, and how long it has worked. Where the page
 * holds the agents' own pages the line opens the agent's, and the arrow beside it unfolds its
 * thoughts, calls and words here; where it does not (the session's sheet), the line unfolds.
 */
function AgentRow({
  item,
  own,
  nested,
  runRef,
  driver,
  selectedId,
  onInspect,
  live,
}: {
  item: ConversationItem
  own: ConversationItem[]
  nested: Nested
  runRef: string
  driver?: string
  selectedId?: string | null
  onInspect?: (item: ConversationItem) => void
  live: boolean
}) {
  const { t } = useTranslation('sessions')
  const { open, detailsProps, summaryProps } = useDetailsOpen(item.id)
  const [, setOpen] = useRowOpen(item.id)
  const id = useId()
  const openAgent = useOpenAgent()
  const page =
    openAgent && item.toolId ? () => openAgent(item.toolId!) : undefined
  const replies = own.filter(
    (child) => child.kind === 'assistant' && child.text,
  )
  const ownTools = own.filter((child) => child.kind === 'tool').length
  const lastWords = replies[replies.length - 1]?.text
  const result =
    (lastWords ? firstLine(lastWords) : undefined) ??
    (item.toolBackground ? undefined : item.toolResultSummary)
  const working =
    live &&
    !item.toolFailed &&
    item.toolStatus !== 'stopped' &&
    !isAnswered(item)
  // The model its own replies came from, else the one it was asked to run on.
  const asked = asInput(item).model
  const model =
    own.findLast((child) => child.model)?.model ??
    (typeof asked === 'string' ? asked : undefined)
  const took =
    item.at && item.toolEndAt && !item.toolBackground
      ? Date.parse(item.toolEndAt) - Date.parse(item.at)
      : Number.NaN
  const name = agentWords(item) || t('conversation.tool')
  const line = (
    <AgentLine
      mark={<Bot aria-hidden className="size-3.5 shrink-0 text-text-3" />}
      name={name}
      nameHint={item.toolName}
      model={model ? modelName(model) : null}
      now={working ? (lastStep(t, own) ?? result) : result}
      facts={
        ownTools > 0 ? (
          <span className="shrink-0 tabular-nums text-text-2">
            {t('conversation.startedTools', { count: ownTools })}
          </span>
        ) : null
      }
      state={
        item.toolFailed ? (
          <span className="shrink-0 tabular-nums text-danger">
            {item.toolExitCode !== undefined
              ? `${t('conversation.call.exitCode', { code: item.toolExitCode })} · ${t('conversation.toolFailed')}`
              : t('conversation.toolFailed')}
          </span>
        ) : working ? (
          <span className="inline-flex shrink-0 items-center gap-1.5 text-text-2">
            <StatusDot tone="ok" ring />
            <span>
              {t('conversation.agentWorking')}
              <Since from={item.at} />
            </span>
          </span>
        ) : isAnswered(item) ? (
          <span className="inline-flex shrink-0 items-center gap-1.5 tabular-nums text-text-2">
            {took >= 1000 ? formatDuration(took) : null}
            <Check aria-hidden className="size-3.5 shrink-0 text-text-3" />
          </span>
        ) : null
      }
    />
  )
  const inside = (
    <ol id={id} className="ms-4 flex flex-col border-s border-line ps-2">
      {onInspect ? (
        <li className="px-2 py-1">
          <InspectButton onClick={() => onInspect(item)} />
        </li>
      ) : null}
      {own.map((child) =>
        child.kind === 'tool' ||
        child.kind === 'thought' ||
        child.kind === 'unknown' ? (
          <CallRow
            key={child.id}
            item={child}
            nested={nested}
            runRef={runRef}
            driver={driver}
            selectedId={selectedId}
            onInspect={onInspect}
            live={live}
          />
        ) : child.text ? (
          // eslint-disable-next-line jsx-a11y/click-events-have-key-events -- the words stay selectable, so they are not a button; the Inspect button is the keyboard path
          <li
            key={child.id}
            data-slot="agent-words"
            data-item-id={child.id}
            onClick={
              onInspect ? openOnWords(() => onInspect(child)) : undefined
            }
            className="px-2 py-1 text-caption text-text-2 [overflow-wrap:anywhere]"
          >
            <MarkdownText text={child.text} />
            <KeyboardInspect
              onInspect={onInspect ? () => onInspect(child) : undefined}
            />
          </li>
        ) : null,
      )}
      {item.toolFailed && item.toolResultSummary ? (
        <li className="px-2 py-1 text-caption text-danger [overflow-wrap:anywhere]">
          {item.toolResultSummary}
        </li>
      ) : null}
      {open ? (
        <li>
          <CallDetails item={item} runRef={runRef} driver={driver} />
        </li>
      ) : null}
    </ol>
  )
  const row =
    'flex min-h-8 items-center gap-2 rounded-ctl px-2 py-1 text-left text-caption text-text outline-none hover:bg-hover focus-ring'
  if (page)
    return (
      <li>
        <div
          data-testid="conversation-agent"
          data-item-id={item.id}
          className={cn('rounded-ctl', selectedId === item.id && 'bg-active')}
        >
          <div className="flex items-center gap-1">
            <button
              type="button"
              data-slot="agent-open"
              title={t('conversation.openAgent')}
              onClick={page}
              className={cn(row, 'min-w-0 flex-1')}
            >
              {line}
            </button>
            <Button
              variant="ghost"
              size="icon-sm"
              aria-expanded={open}
              aria-controls={open ? id : undefined}
              aria-label={t('conversation.agentSteps', { name })}
              onClick={() => setOpen(!open)}
            >
              <ChevronRight
                aria-hidden
                className={cn(
                  'transition-transform motion-reduce:transition-none',
                  open && 'rotate-90',
                )}
              />
            </Button>
          </div>
          {open ? inside : null}
        </div>
      </li>
    )
  return (
    <li>
      <details
        data-testid="conversation-agent"
        data-item-id={item.id}
        className={cn(
          'group/agent rounded-ctl',
          selectedId === item.id && 'bg-active',
        )}
        {...detailsProps}
      >
        <summary
          {...summaryProps}
          className={cn(
            row,
            'cursor-pointer list-none [&::-webkit-details-marker]:hidden',
          )}
        >
          {line}
        </summary>
        {inside}
      </details>
    </li>
  )
}

/** What a row of the work is, for its glyph: the category of a call, told finer where its
 * tool says more (a Git command, a web read, an MCP server's tool, the task list), and a
 * thought. */
type Glyph =
  | 'thought'
  | 'command'
  | 'git'
  | 'edit'
  | 'read'
  | 'search'
  | 'web'
  | 'mcp'
  | 'agent'
  | 'tasks'
  | 'other'

const GLYPH_ORDER: readonly Glyph[] = [
  'thought',
  'command',
  'git',
  'edit',
  'read',
  'search',
  'web',
  'mcp',
  'agent',
  'tasks',
  'other',
]

/** One monochrome Lucide glyph per kind of work, the same in the strip and on each row. */
const GLYPH_ICON: Record<Glyph, LucideIcon> = {
  thought: Brain,
  command: SquareTerminal,
  git: GitBranch,
  edit: FilePen,
  read: FileText,
  search: Search,
  web: Globe,
  mcp: Plug,
  agent: Bot,
  tasks: ListChecks,
  other: Wrench,
}

const WEB_TOOLS = new Set(['webfetch', 'websearch', 'web_fetch', 'web_search'])
const TASK_TOOLS = new Set(['todowrite', 'todo_write', 'update_plan'])

function glyphOf(item: ConversationItem): Glyph {
  if (item.kind === 'thought') return 'thought'
  const name = (item.toolName ?? '').toLowerCase()
  if (item.toolServer || name.startsWith('mcp__')) return 'mcp'
  if (TASK_TOOLS.has(name)) return 'tasks'
  if (WEB_TOOLS.has(name)) return 'web'
  const category = categoryOf(item)
  if (category === 'command')
    return /^\s*(git|gh)\s/.test(item.toolCommand ?? '') ? 'git' : 'command'
  return category
}

/** The glyph of a call: what it does to the folder, not which tool does it. */
function ToolGlyph({ item }: { item: ConversationItem }) {
  const Icon = GLYPH_ICON[glyphOf(item)]
  return (
    <Icon
      aria-hidden
      data-glyph={glyphOf(item)}
      className="size-3.5 shrink-0 text-text-3"
    />
  )
}

/**
 * THE WORK AT A GLANCE, before its words: one glyph per kind of work the rows hold (a
 * thought, shell commands, Git, edits, reads, searches, the web, MCP tools, subagents, the
 * task list), with how many where more than one, and the lines an edit added and removed.
 * The words beside it say the same to a reader, so the strip is decoration.
 */
function WorkGlyphs({ items }: { items: readonly ConversationItem[] }) {
  const counts = new Map<Glyph, number>()
  let added = 0
  let removed = 0
  let diffs = false
  for (const item of items) {
    if (item.kind !== 'tool' && item.kind !== 'thought') continue
    const glyph = glyphOf(item)
    counts.set(glyph, (counts.get(glyph) ?? 0) + 1)
    if (item.toolDiff) {
      diffs = true
      added += item.toolDiff.added
      removed += item.toolDiff.removed
    }
  }
  if (counts.size === 0) return null
  return (
    <span
      aria-hidden
      data-slot="work-glyphs"
      className="flex shrink-0 items-center gap-1.5"
    >
      {GLYPH_ORDER.filter((glyph) => counts.has(glyph)).map((glyph) => {
        const Icon = GLYPH_ICON[glyph]
        const count = counts.get(glyph)!
        return (
          <span
            key={glyph}
            data-glyph={glyph}
            className="inline-flex items-center gap-0.5 text-metadata tabular-nums"
          >
            <Icon className="size-3.5 shrink-0" />
            {/* The figures are drawn, not written: the words beside the strip say them, so
                the row's text (and a find in the page) reads them once. */}
            {count > 1 ? (
              <span
                data-count={formatInt(count)}
                className="after:content-[attr(data-count)]"
              />
            ) : null}
            {glyph === 'edit' && diffs ? (
              <>
                <span
                  data-added={`+${formatInt(added)}`}
                  className="text-success after:content-[attr(data-added)]"
                />
                <span
                  data-removed={`−${formatInt(removed)}`}
                  className="text-danger after:content-[attr(data-removed)]"
                />
              </>
            ) : null}
          </span>
        )
      })}
    </span>
  )
}

/** A call's input as a record of its arguments, or none. */
function asInput(item: ConversationItem): Record<string, unknown> {
  const input = item.toolInput
  return input !== null && typeof input === 'object' && !Array.isArray(input)
    ? (input as Record<string, unknown>)
    : {}
}

/** A tool's own name in a person's words: `ToolSearch` reads «Tool search». */
function humanName(name: string): string {
  const last = name.includes('__') ? name.split('__').pop()! : name
  const words = last
    .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
    .replace(/[_-]+/g, ' ')
    .trim()
    .toLowerCase()
  return capitalized(words)
}

/** What kind of call this is: the tool's own word for it, else read from its name. */
function kindOf(item: ConversationItem): string {
  return item.toolKind ?? categoryOf(item)
}

/**
 * A CALL CLOSED IS ONE LINE IN A PERSON'S WORDS: what it did and to what.
 * Never the wire name: that is on the hover.
 */
export function callWords(
  t: TFunction,
  item: ConversationItem,
  unfinished: boolean,
): { verb: string; target?: string } {
  const input = asInput(item)
  const str = (key: string) =>
    typeof input[key] === 'string' ? (input[key] as string) : undefined
  const target = item.toolArgsSummary || item.toolCommand
  switch (kindOf(item)) {
    case 'command':
    case 'read':
    case 'edit':
    case 'search': {
      const category =
        categoryOf(item) === 'other' ? kindOf(item) : categoryOf(item)
      return {
        verb: t(`conversation.verb.${category}${unfinished ? 'Running' : ''}`),
        target,
      }
    }
    case 'web':
      return str('url')
        ? { verb: t('conversation.call.fetched'), target: str('url') }
        : {
            verb: t('conversation.call.webSearch'),
            target: str('query') ?? target,
          }
    case 'mcp':
      return {
        verb: t('conversation.call.mcp', {
          tool: item.toolServerTool ?? humanName(item.toolName ?? ''),
          server: item.toolServer ?? '',
        }),
        target,
      }
    case 'skill':
      return {
        verb: t('conversation.call.skill', {
          name: str('skill') ?? target ?? '',
        }),
      }
    case 'tasks': {
      const list = item.taskChange?.list ?? []
      return {
        verb: t('conversation.call.tasks'),
        target: list.length
          ? t('conversation.call.tasksDone', {
              done: list.filter((task) => task.status === 'completed').length,
              total: list.length,
            })
          : undefined,
      }
    }
    case 'question':
      return { verb: t('conversation.call.question') }
    case 'plan':
      return { verb: t('conversation.call.plan') }
    case 'wait':
      return item.waitKind === 'monitor'
        ? {
            verb: t('conversation.call.watched'),
            target: str('description') ?? target,
          }
        : { verb: humanName(item.toolName ?? ''), target }
    default:
      return {
        verb: humanName(item.toolName ?? '') || t('conversation.tool'),
        target,
      }
  }
}

/** A clock that ticks inside one row only: the time since, or until, an instant. */
function Since({ from, bare = false }: { from?: string; bare?: boolean }) {
  const now = useClock()
  const ms = from ? now - Date.parse(from) : Number.NaN
  return Number.isFinite(ms) && ms >= 1000 ? (
    <span className="tabular-nums">
      {bare ? formatDuration(ms) : ` · ${formatDuration(ms)}`}
    </span>
  ) : null
}

/** A wake-up: when it wakes and how long until, counting down. */
function WakeLine({ until }: { until: string }) {
  const { t, i18n } = useTranslation('sessions')
  const now = useClock()
  const at = Date.parse(until)
  const time = formatTimeOfDay(at, i18n.language)
  return (
    <span className="min-w-0 flex-1 truncate tabular-nums">
      {now < at
        ? t('conversation.call.wakeAt', {
            time,
            left: formatDuration(at - now),
          })
        : t('conversation.call.wokeAt', { time })}
    </span>
  )
}

/** Takes the person to the request a call waits on (the approval card under the thread). */
function goToRequest() {
  document
    .querySelector('[data-testid="conversation-approval"]')
    ?.scrollIntoView({ block: 'center' })
}

/**
 * A TOOL CALL IS A 13 px ROW: the glyph, what it did in a person's words, the target in its
 * short form (the regression: never JSON), an edit's +N −M, and at the right how it stands:
 * failed, in the background with its clock and then how it ended, its clock while it runs, a
 * check once it answered. A wake-up counts down; a call waiting on the person's approval says
 * how long. Opened, the whole call (CallDetails). An edit's excerpt sits under it.
 */
function ToolRow({
  item,
  selected,
  onInspect,
  live,
  runRef,
  driver,
}: {
  item: ConversationItem
  selected: boolean
  onInspect?: (item: ConversationItem) => void
  live: boolean
  runRef: string
  driver?: string
}) {
  const { t } = useTranslation('sessions')
  const { open, detailsProps, summaryProps } = useDetailsOpen(item.id)
  const inspect = () => onInspect?.(item)
  // A failed edit changed nothing: its diff is not shown as if it had.
  const diff = item.toolFailed ? undefined : item.toolDiff
  const category = categoryOf(item)
  // The last line of a command's output is the one that says how it went ("12 passed").
  const commandResult =
    kindOf(item) === 'command' && !item.toolBackground
      ? item.toolResultSummary
          ?.split('\n')
          .findLast((line) => line.trim())
          ?.trim()
      : undefined
  const unfinished =
    live &&
    !isAnswered(item) &&
    !item.toolFailed &&
    item.toolStatus !== 'stopped'
  const waiting = item.waitKind === 'approval' && unfinished
  const words = callWords(t, item, unfinished)
  const background = item.toolBackground && !item.toolFailed
  return (
    <li>
      <details
        data-testid="conversation-item"
        data-item-id={item.id}
        data-kind="tool"
        className={cn('group rounded-ctl', selected && 'bg-active')}
        {...detailsProps}
      >
        <summary
          {...summaryProps}
          className={cn(
            'flex min-h-8 cursor-pointer list-none items-center gap-2 rounded-ctl px-2 py-1',
            'text-caption text-text outline-none hover:bg-hover',
            'focus-ring',
            '[&::-webkit-details-marker]:hidden',
          )}
        >
          <ToolGlyph item={item} />
          {waiting ? (
            <span className="min-w-0 flex-1 truncate" title={item.toolName}>
              {t('conversation.call.approval')}
              <Since from={item.at} />
            </span>
          ) : item.waitKind === 'wakeup' && item.waitUntil ? (
            <span className="flex min-w-0 flex-1" title={item.toolName}>
              <WakeLine until={item.waitUntil} />
            </span>
          ) : (
            <>
              {/* What it did, in the person's words; the tool's own name on the hover. */}
              <span className="shrink-0 font-bold" title={item.toolName}>
                {words.verb}
              </span>{' '}
              {words.target &&
              item.toolPath &&
              !item.toolCommand &&
              (category === 'read' ||
                category === 'edit' ||
                category === 'search') ? (
                // The path whole through PathText; no copy button inside a <summary>.
                <span className="flex min-w-0 flex-1 items-center whitespace-pre font-mono text-text-2">
                  <ToolTarget item={item} copy={false} />
                </span>
              ) : words.target ? (
                <span
                  className="min-w-0 flex-1 truncate font-mono text-text-2"
                  title={item.toolCommand ?? words.target}
                >
                  {words.target}
                </span>
              ) : (
                <span className="flex-1" />
              )}
            </>
          )}
          {diff ? <DiffCounts diff={diff} /> : null}
          {item.toolFailed ? (
            <span className="shrink-0 tabular-nums text-danger">
              {item.toolExitCode !== undefined
                ? `${t('conversation.call.exitCode', { code: item.toolExitCode })} · ${t('conversation.toolFailed')}`
                : t('conversation.toolFailed')}
            </span>
          ) : item.toolStatus === 'stopped' ? (
            <span className="shrink-0 text-text-2">
              {t('conversation.toolStopped')}
            </span>
          ) : background && item.toolStatus === 'completed' ? (
            <span className="shrink-0 text-text-2">
              {t('conversation.call.completed')}
            </span>
          ) : background ? (
            live ? (
              <span className="shrink-0 text-text-2">
                {t('conversation.background')}
                <Since from={item.at} />
              </span>
            ) : null
          ) : waiting || item.waitKind === 'wakeup' ? null : isAnswered(
              item,
            ) ? (
            commandResult ? (
              <span
                className="min-w-0 max-w-[40%] truncate text-text-2"
                title={commandResult}
              >
                {commandResult}
              </span>
            ) : (
              <Check aria-hidden className="size-3.5 shrink-0 text-text-3" />
            )
          ) : unfinished ? (
            <span className="inline-flex shrink-0 items-center gap-1.5 tabular-nums text-text-3">
              <StatusDot tone="ok" ring />
              {item.toolElapsedSeconds !== undefined ? (
                formatDuration(item.toolElapsedSeconds * 1000)
              ) : (
                <Since from={item.at} bare />
              )}
            </span>
          ) : item.toolElapsedSeconds !== undefined ? (
            <span className="shrink-0 tabular-nums text-text-2">
              {formatDuration(item.toolElapsedSeconds * 1000)}
            </span>
          ) : null}
        </summary>
        {open ? (
          <>
            <CallDetails
              item={item}
              runRef={runRef}
              driver={driver}
              extra={
                waiting ? (
                  <Button variant="outline" size="sm" onClick={goToRequest}>
                    {t('conversation.call.goToRequest')}
                  </Button>
                ) : undefined
              }
            />
            <div className="px-8 pb-2">
              <InspectButton onClick={inspect} />
            </div>
          </>
        ) : null}
      </details>
      {/* The row above names the file and its +N −M; opened, the call shows every line. */}
      {diff && diff.lines.length > 0 && !open ? (
        <DiffLines
          data-testid="conversation-diff"
          label={t('conversation.call.lines')}
          diff={diff}
          className="mx-2 mb-1 ms-8"
        />
      ) : null}
    </li>
  )
}

/**
 * A MESSAGE IS ITS WORDS, NOT A BUTTON: words inside a button cannot be selected.
 * A click on them opens the inspector, but not on a link or a button, not as the second
 * click of a double click, and not while the person is selecting text to copy it;
 * "Inspect" is the keyboard's way in, shown when it has focus.
 */
export function openOnWords(open: () => void) {
  return (e: MouseEvent<HTMLElement>) => {
    if ((e.target as Element).closest('a, button')) return
    if (e.detail > 1) return
    const selection = window.getSelection()
    if (
      selection &&
      !selection.isCollapsed &&
      e.currentTarget.contains(selection.anchorNode)
    )
      return
    open()
  }
}

/** Inspect for the keyboard, shown while it has focus: a pointer clicks the words. A row
 * whose text is read as only its words (a system line, a message) has it beside, not in. */
export function KeyboardInspect({ onInspect }: { onInspect?: () => void }) {
  if (!onInspect) return null
  return (
    <div className="sr-only focus-within:not-sr-only focus-within:mt-1">
      <InspectButton onClick={onInspect} />
    </div>
  )
}

export function InspectButton({ onClick }: { onClick?: () => void }) {
  const { t } = useTranslation('sessions')
  if (!onClick) return null
  return (
    <button
      type="button"
      onClick={onClick}
      className="text-caption text-text-2 underline underline-offset-[3px] hover:text-text focus-ring"
    >
      {t('conversation.inspect')}
    </button>
  )
}

/** What a work row paints: its calls and, under each Agent call, the subagent's calls and replies that came after it
 * (CallRow's own reading of `nested`), at every depth. */
function paints(items: readonly ConversationItem[], nested: Nested): unknown[] {
  return items.map((item) => {
    const at = nested.place.get(item) ?? -1
    const own = (
      item.toolId ? nested.byCall.get(item.toolId) : undefined
    )?.filter((child) => (nested.place.get(child) ?? -1) > at)
    return own?.length ? [item, paints(own, nested)] : item
  })
}

type TurnRowProps = Parameters<typeof TurnRowView>[0]

/** The end of a turn paints again only when its result changed. */
export const TurnRow = memo(
  TurnRowView,
  (a: TurnRowProps, b: TurnRowProps) =>
    a.timed === b.timed &&
    a.onInspect === b.onInspect &&
    a.onFork === b.onFork &&
    a.modelName === b.modelName &&
    a.tellsCost === b.tellsCost &&
    samePlain(a.item, b.item),
)

type WorkRowProps = Parameters<typeof WorkRowView>[0]

/** A long session gets a frame at a time: only the work row whose content changed paints again. */
export const WorkRow = memo(
  WorkRowView,
  (a: WorkRowProps, b: WorkRowProps) =>
    a.runRef === b.runRef &&
    a.driver === b.driver &&
    a.selectedId === b.selectedId &&
    a.onInspect === b.onInspect &&
    a.live === b.live &&
    a.active === b.active &&
    a.canInterrupt === b.canInterrupt &&
    a.turn?.durationMs === b.turn?.durationMs &&
    samePlain(a.running, b.running) &&
    samePlain(paints(a.items, a.nested), paints(b.items, b.nested)),
)
