// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT A CONVERSATION ROW OPENS TO. Closed, every row is one quiet line
// (conversation-work.tsx). Opened: a thought is the model's reasoning, whole, and says what
// the tool did not give of it; a call is what it was sent, by name and raw, and what came
// back, cut with «Show all» when long and read whole from the engine where the frame holds
// only a preview; a change of the task list is the list with what changed; a record this
// console does not read is its raw lines. Everything opened is what the engine sent, already
// redacted; «Copy» copies exactly that.
import { useInfiniteQuery } from '@tanstack/react-query'
import {
  Brain,
  Check,
  ChevronRight,
  Circle,
  CircleDot,
  FileQuestion,
} from 'lucide-react'
import {
  useContext,
  useMemo,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
  type SyntheticEvent,
} from 'react'
import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'
import { PathText } from '@/components/ui/path-text'
import { Button } from '@/components/ui/button'
import { CopyButton } from '@/components/ui/copy-button'
import { Well } from '@/components/ui/well'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { toolName } from '@/lib/api/sessions/engine-tools'
import { useEngineToolsComing } from '@/lib/api/sessions/engine-tools-coming'
import { useClock } from '@/features/shared/clock'
import {
  formatDateTime,
  formatDuration,
  formatInt,
  formatTimeOfDay,
} from '@/lib/format'
import { cn } from '@/lib/utils'
import { useTenantStore } from '@/stores/tenant'
import {
  wholeDiff,
  type ConversationItem,
  type ToolTodo,
} from './conversation-frames'
import { useRowOpen } from './conversation-open'
import { DiffCounts, DiffLines } from './diff-lines'
import { parseMarkdown, plainText } from './markdown'
import { MarkdownText } from './markdown-text'
import { ReadsAgentContext } from './open-agent'
import './i18n'

/** A long result is cut at this many lines until the person asks for all of it. */
export const RESULT_LINES = 40

const SUMMARY_ROW = cn(
  'flex min-h-8 cursor-pointer list-none items-center gap-2 rounded-ctl px-2 py-1',
  'text-caption outline-none hover:bg-hover',
  'focus-ring',
  '[&::-webkit-details-marker]:hidden',
)

/**
 * A ROW THAT OPENS, KEPT OPEN BY ID: the summary's click and its keyboard
 * press set the open state of the conversation's store, which a reload reads again; a
 * browser that opens the row itself (find in page) is followed.
 */
export function useDetailsOpen(id: string) {
  const [open, setOpen] = useRowOpen(id)
  return {
    open,
    detailsProps: {
      open,
      onToggle: (e: SyntheticEvent<HTMLDetailsElement>) => {
        if (e.currentTarget.open !== open) setOpen(e.currentTarget.open)
      },
    },
    summaryProps: {
      tabIndex: 0,
      onClick: (e: MouseEvent<HTMLElement>) => {
        e.preventDefault()
        setOpen(!open)
      },
      // Enter opens it here, so the browser's own toggle (and its click) does not run too.
      onKeyDown: (e: KeyboardEvent<HTMLElement>) => {
        if (e.key !== 'Enter' || e.target !== e.currentTarget) return
        e.preventDefault()
        setOpen(!open)
      },
    },
  }
}

/** The tool's name for a sentence: Claude Code, Codex… or, unknown, «the tool». */
function toolWords(t: TFunction, driver: string | undefined): string {
  return driver ? toolName(driver) : t('conversation.thought.theTool')
}

/** What a thought says when the tool did not give its whole text. */
const THOUGHT_NOTES = {
  summary: 'conversation.thought.summary',
  redacted: 'conversation.thought.redacted',
  omitted: 'conversation.thought.omitted',
} as const

/** What a change did to a task. */
const TASK_MARKS = {
  done: 'conversation.call.done',
  started: 'conversation.call.started',
  added: 'conversation.call.added',
} as const

/** A thought's clock while it arrives: only this line ticks. */
export function ThinkingClock({ since }: { since?: string }) {
  const now = useClock()
  const ms = since ? now - Date.parse(since) : Number.NaN
  return Number.isFinite(ms) && ms >= 1000 ? (
    <span className="tabular-nums"> · {formatDuration(ms)}</span>
  ) : null
}

/** Single-line plain excerpt shown beside the header when a thought is collapsed. */
function thoughtPreview(text?: string): string {
  if (!text) return ''
  return plainText(parseMarkdown(text)).replace(/\s+/g, ' ').trim()
}

/** Formats JSON objects and arrays for readable inspection while leaving plain text untouched. */
export function formatPrettyJson(text: string): string | null {
  const trimmed = text.trim()
  if (
    trimmed.length === 0 ||
    trimmed.length > 200_000 ||
    (trimmed[0] !== '{' && trimmed[0] !== '[')
  )
    return null
  try {
    const parsed: unknown = JSON.parse(trimmed)
    if (parsed === null || typeof parsed !== 'object') return null
    const pretty = JSON.stringify(parsed, null, 2)
    return pretty && pretty !== text ? pretty : null
  } catch {
    return null
  }
}

/**
 * A THOUGHT IS A QUIET ROW: «Thought for 12s», «Thinking…» with its clock
 * while it arrives, plus a one-line preview when collapsed. Opened, the reasoning whole,
 * as markdown the person can select, with its timestamp and copy action.
 */
export function ThoughtRow({
  item,
  driver,
}: {
  item: ConversationItem
  driver?: string
}) {
  const { t, i18n } = useTranslation('sessions')
  // A thread draws a row again only when its item changes: the tool's name comes with this.
  useEngineToolsComing()
  const { open, detailsProps, summaryProps } = useDetailsOpen(item.id)
  const state = item.thinkingState ?? 'full'
  const note =
    state === 'full'
      ? null
      : t(THOUGHT_NOTES[state], { tool: toolWords(t, driver) })
  const preview = !open ? thoughtPreview(item.thinkingText) : ''
  const at = item.at ? Date.parse(item.at) : Number.NaN
  return (
    <li>
      <details
        data-testid="conversation-thought"
        data-item-id={item.id}
        className="group/thought rounded-ctl"
        {...detailsProps}
      >
        <summary
          className={cn(SUMMARY_ROW, 'text-text-3 hover:text-text-2')}
          {...summaryProps}
        >
          <Brain aria-hidden className="size-3.5 shrink-0" />
          <span className={cn(preview ? 'shrink-0' : 'min-w-0 truncate')}>
            {item.thinkingLive ? (
              <>
                {t('conversation.thought.thinking')}
                <ThinkingClock since={item.at} />
              </>
            ) : item.durationMs !== undefined && item.durationMs >= 1000 ? (
              t('conversation.thought.for', {
                duration: formatDuration(item.durationMs),
              })
            ) : (
              t('conversation.thought.plain')
            )}
          </span>
          {preview ? (
            <span className="min-w-0 flex-1 truncate text-text-3">
              {preview}
            </span>
          ) : null}
          <ChevronRight
            aria-hidden
            className="ms-auto size-3.5 shrink-0 transition-transform group-open/thought:rotate-90 motion-reduce:transition-none"
          />
        </summary>
        {open ? (
          <div className="space-y-1 px-8 pb-2 text-caption">
            {Number.isFinite(at) || item.thinkingText ? (
              <div className="flex items-center gap-2 text-text-3">
                {Number.isFinite(at) && item.at ? (
                  <time
                    className="tabular-nums"
                    dateTime={item.at}
                    title={formatDateTime(item.at, i18n.language)}
                  >
                    {formatTimeOfDay(at, i18n.language)}
                  </time>
                ) : null}
                {item.thinkingText ? (
                  <CopyButton
                    text={() => item.thinkingText ?? ''}
                    label={t('conversation.thought.copy')}
                    copiedLabel={t('common:ui.copy.copied')}
                    failedLabel={t('common:ui.copy.failed')}
                  />
                ) : null}
              </div>
            ) : null}
            {note ? (
              <p data-testid="thought-note" className="text-text-3">
                {note}
              </p>
            ) : null}
            {item.thinkingText ? (
              <div
                data-testid="thought-text"
                className="text-text-2 [overflow-wrap:anywhere]"
              >
                <MarkdownText text={item.thinkingText} />
              </div>
            ) : null}
          </div>
        ) : null}
      </details>
    </li>
  )
}

/** A record this console does not read: never dropped, a quiet row that opens
 * to its raw lines. */
export function RawRow({ item }: { item: ConversationItem }) {
  const { open, detailsProps, summaryProps } = useDetailsOpen(item.id)
  return (
    <li>
      <details
        data-testid="conversation-unknown"
        data-item-id={item.id}
        className="rounded-ctl"
        {...detailsProps}
      >
        <summary
          className={cn(SUMMARY_ROW, 'text-text-3 hover:text-text-2')}
          {...summaryProps}
        >
          <FileQuestion aria-hidden className="size-3.5 shrink-0" />
          <span className="min-w-0 truncate">{item.summary}</span>
        </summary>
        {open ? (
          <Well
            data-testid="call-raw"
            label={item.summary}
            className="mx-8 mb-2 max-h-96"
          >
            {item.raw.join('\n')}
          </Well>
        ) : null}
      </details>
    </li>
  )
}

/** The words of a task the list holds: what it is doing while it runs. */
function taskWords(task: ToolTodo): string {
  return task.status === 'in_progress' && task.activeForm
    ? task.activeForm
    : task.content
}

function TaskStateIcon({ status }: { status: ToolTodo['status'] }) {
  if (status === 'completed')
    return (
      <Check aria-hidden className="mt-0.5 size-3.5 shrink-0 text-success" />
    )
  if (status === 'in_progress')
    return (
      <CircleDot aria-hidden className="mt-0.5 size-3.5 shrink-0 text-ok" />
    )
  return <Circle aria-hidden className="mt-0.5 size-3.5 shrink-0 text-text-3" />
}

/** THE TASK LIST AT A CHANGE: each task, with what this change did to it. */
export function TaskChangeList({ item }: { item: ConversationItem }) {
  const { t } = useTranslation('sessions')
  const change = item.taskChange
  if (!change) return null
  const mark = (task: ToolTodo): keyof typeof TASK_MARKS | null =>
    change.done.includes(task.content)
      ? 'done'
      : change.started.includes(task.content)
        ? 'started'
        : change.added.includes(task.content)
          ? 'added'
          : null
  return (
    <ol data-testid="task-change" className="flex flex-col gap-0.5">
      {change.list.map((task, i) => {
        const what = mark(task)
        return (
          <li
            key={i}
            className={cn(
              'flex items-start gap-2',
              task.status === 'completed' ? 'text-text-3' : 'text-text-2',
            )}
          >
            <TaskStateIcon status={task.status} />
            <span
              className={cn(
                'min-w-0 [overflow-wrap:anywhere]',
                task.status === 'completed' && 'line-through',
              )}
            >
              {taskWords(task)}
            </span>
            {what ? (
              <span className="shrink-0 text-overline uppercase text-text-3">
                {t(TASK_MARKS[what])}
              </span>
            ) : null}
          </li>
        )
      })}
    </ol>
  )
}

/** The task list as it stands now, from the newest change among items. */
function currentTasks(items: readonly ConversationItem[]): ToolTodo[] | null {
  for (let i = items.length - 1; i >= 0; i--) {
    const change = items[i]!.taskChange
    if (change && !items[i]!.parentToolId) return change.list
  }
  return null
}

/** «Tasks 2/3»: while a turn runs, the current list one click away. */
export function TurnTasks({ items }: { items: readonly ConversationItem[] }) {
  const { t } = useTranslation('sessions')
  const [open, setOpen] = useState(false)
  const list = currentTasks(items)
  if (!list || list.length === 0) return null
  const done = list.filter((task) => task.status === 'completed').length
  return (
    <div data-testid="turn-tasks" className="text-caption">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="inline-flex min-h-8 items-center gap-1 rounded-ctl px-2 text-text-2 outline-none hover:bg-hover focus-ring"
      >
        {t('conversation.call.tasksPeek', { done, total: list.length })}
        <ChevronRight
          aria-hidden
          className={cn(
            'size-3.5 transition-transform motion-reduce:transition-none',
            open && 'rotate-90',
          )}
        />
      </button>
      {open ? (
        <ol className="ms-4 flex flex-col gap-0.5 border-s border-line ps-2 pb-1">
          {list.map((task, i) => (
            <li
              key={i}
              className={cn(
                'flex items-start gap-2',
                task.status === 'completed'
                  ? 'text-text-3 line-through'
                  : 'text-text-2',
              )}
            >
              <TaskStateIcon status={task.status} />
              <span className="min-w-0 [overflow-wrap:anywhere]">
                {taskWords(task)}
              </span>
            </li>
          ))}
        </ol>
      ) : null}
    </div>
  )
}

/** One argument's value as the person reads it: words as they are, anything else as JSON. */
function argValue(value: unknown): string {
  if (typeof value === 'string') return value
  try {
    return JSON.stringify(value, null, 2) ?? String(value)
  } catch {
    return String(value)
  }
}

/** The kinds whose input is their content: the opened row shows it, not a result to read. */
const CONTENT_KINDS = new Set(['tasks', 'question', 'plan'])

/** Whether an opened call reads its result from the engine: a Claude Code call that
 * answered, where the frame holds no result or only a preview of one. */
function readsResult(item: ConversationItem, driver: string | undefined) {
  if (driver !== 'claude' || !item.toolId) return false
  if (CONTENT_KINDS.has(item.toolKind ?? '')) return false
  if (item.toolResultPartial) return true
  const ended =
    item.toolFailed ||
    item.toolStatus === 'completed' ||
    (!item.toolBackground && item.toolResultSummary !== undefined)
  return item.toolResultText === undefined && !!ended
}

/** The result of a call, read a page at a time from the engine (GET …/activity/calls). */
function useCallResult(
  runRef: string,
  item: ConversationItem,
  agent: string | undefined,
  enabled: boolean,
) {
  const tenant = useTenantStore((s) => s.activeTenant)
  return useInfiniteQuery({
    queryKey: [
      'agentops',
      tenant,
      'run',
      runRef,
      'call',
      item.toolId ?? '',
      agent ?? '',
    ],
    queryFn: ({ pageParam, signal }) =>
      agentOpsApi.activityCall(
        runRef,
        item.toolId!,
        { offset: pageParam, ...(agent ? { agent } : {}) },
        { signal },
      ),
    initialPageParam: 0,
    getNextPageParam: (last) => last.result.next,
    enabled,
    staleTime: Infinity,
  })
}

/**
 * AN OPENED CALL: what it was sent, readable (the command, an edit's file and its lines, or
 * each argument by name) with «Raw» one click away; what came back, in a block that scrolls inside itself, cut
 * at RESULT_LINES lines with «Show all» and its count, an error marked with its exit code;
 * how long it took and when it ran.
 */
export function CallDetails({
  item,
  runRef,
  driver,
  extra,
}: {
  item: ConversationItem
  runRef: string
  driver?: string
  extra?: ReactNode
}) {
  const { t, i18n } = useTranslation('sessions')
  const agent = useContext(ReadsAgentContext)
  const [raw, setRaw] = useState(false)
  const [resultRaw, setResultRaw] = useState(false)
  const [all, setAll] = useState(false)
  const [allLines, setAllLines] = useState(false)
  const reads = readsResult(item, driver)
  const read = useCallResult(runRef, item, agent, reads)
  const input = item.toolInput
  // An edit that went through is its lines: the texts it was sent are one click away, raw. A
  // failed one changed nothing, so it says what it was sent.
  const diff = useMemo(
    () => (item.toolFailed ? undefined : wholeDiff(item)),
    [item],
  )
  const changed = diff?.lines.length ? diff : undefined
  const fields =
    !changed &&
    input !== null &&
    typeof input === 'object' &&
    !Array.isArray(input) &&
    !item.toolCommand
      ? Object.entries(input as Record<string, unknown>)
      : []
  const sent =
    item.toolCommand ?? (input === undefined ? undefined : argValue(input))
  const pages = read.data?.pages ?? []
  const text = reads
    ? pages.length
      ? pages.map((p) => p.result.text).join('')
      : undefined
    : item.toolResultText
  const pretty = text ? formatPrettyJson(text) : null
  const displayText = pretty && !resultRaw ? pretty : text
  const exit = item.toolExitCode ?? pages[0]?.exit_code
  const failed = item.toolFailed || pages[0]?.state === 'failed'
  const lines = displayText?.replace(/\n$/, '').split('\n') ?? []
  const cut = !all && lines.length > RESULT_LINES
  // Codex answers an edit with its patch, which its lines above already are.
  const shown =
    changed && text?.trimStart().startsWith('@@')
      ? undefined
      : cut
        ? lines.slice(0, RESULT_LINES).join('\n')
        : displayText
  const diffCut = !allLines && !!changed && changed.lines.length > RESULT_LINES
  const end = item.toolEndAt ?? pages[0]?.ended_at
  const ms = item.at && end ? Date.parse(end) - Date.parse(item.at) : Number.NaN
  const at = item.at ? Date.parse(item.at) : Number.NaN
  return (
    <div className="space-y-2 px-8 pb-2 text-caption text-text-2">
      {extra}
      {item.toolKind === 'tasks' && item.taskChange ? (
        <TaskChangeList item={item} />
      ) : null}
      {sent !== undefined || fields.length > 0 || changed ? (
        <section data-testid="call-input" className="space-y-1">
          <div className="flex items-center gap-1">
            {changed ? (
              // The file and what changed in it, over its lines.
              <span className="flex min-w-0 items-center gap-2">
                {item.toolPath ? (
                  <PathText value={item.toolPath} copy={false} size="small" />
                ) : null}
                <DiffCounts diff={changed} />
              </span>
            ) : (
              <span className="text-overline uppercase text-text-3">
                {t('conversation.call.sent')}
              </span>
            )}
            {input !== undefined ? (
              <Button
                variant="ghost"
                size="sm"
                aria-pressed={raw}
                onClick={() => setRaw((v) => !v)}
              >
                {t('conversation.call.raw')}
              </Button>
            ) : null}
            {sent !== undefined ? (
              <CopyButton
                text={() => sent}
                label={t('conversation.call.copySent')}
                copiedLabel={t('common:ui.copy.copied')}
                failedLabel={t('common:ui.copy.failed')}
              />
            ) : null}
          </div>
          {raw && input !== undefined ? (
            <Well
              data-testid="call-raw"
              label={t('conversation.call.sent')}
              className="max-h-96"
            >
              {JSON.stringify(input, null, 2)}
            </Well>
          ) : changed ? (
            <>
              <DiffLines
                data-testid="call-diff"
                whole
                label={t('conversation.call.lines')}
                className="max-h-96"
                diff={
                  diffCut
                    ? {
                        ...changed,
                        lines: changed.lines.slice(0, RESULT_LINES),
                      }
                    : changed
                }
              />
              {diffCut ? (
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => setAllLines(true)}
                >
                  {t('conversation.call.showAll', {
                    count: changed.lines.length,
                    lines: formatInt(changed.lines.length),
                  })}
                </Button>
              ) : null}
            </>
          ) : item.toolCommand ? (
            <>
              <pre
                data-slot="tool-command"
                className="m-0 whitespace-pre-wrap font-mono text-caption text-foreground [overflow-wrap:anywhere]"
              >
                {item.toolCommand}
              </pre>
              {item.toolDescription ? <p>{item.toolDescription}</p> : null}
            </>
          ) : fields.length > 0 ? (
            <dl className="grid grid-cols-[minmax(0,max-content)_minmax(0,1fr)] gap-x-3 gap-y-0.5">
              {fields.map(([key, value]) => (
                <div key={key} className="contents">
                  <dt className="font-mono text-text-3">{key}</dt>
                  <dd className="min-w-0 whitespace-pre-wrap font-mono [overflow-wrap:anywhere]">
                    {/* The file the call names reads whole, its full path on hover, as on its row. */}
                    {typeof value === 'string' && value === item.toolPath ? (
                      <PathText value={value} copy={false} />
                    ) : (
                      argValue(value)
                    )}
                  </dd>
                </div>
              ))}
            </dl>
          ) : null}
        </section>
      ) : null}
      {shown !== undefined ? (
        <section className="space-y-1">
          <div className="flex items-center gap-2">
            <span className="text-overline uppercase text-text-3">
              {t('conversation.call.result')}
            </span>
            {exit !== undefined && (failed || exit !== 0) ? (
              <span className="text-danger">
                {t('conversation.call.exitCode', { code: exit })}
              </span>
            ) : null}
            {pretty !== null ? (
              <Button
                variant="ghost"
                size="sm"
                aria-pressed={resultRaw}
                aria-label={t('conversation.call.rawResult')}
                onClick={() => setResultRaw((v) => !v)}
              >
                {t('conversation.call.raw')}
              </Button>
            ) : null}
            {text ? (
              <CopyButton
                text={() => text}
                label={t('conversation.call.copyResult')}
                copiedLabel={t('common:ui.copy.copied')}
                failedLabel={t('common:ui.copy.failed')}
              />
            ) : null}
          </div>
          <Well
            data-testid="call-result"
            label={t('conversation.call.result')}
            tone={failed ? 'bad' : undefined}
            className="max-h-96"
          >
            {shown}
          </Well>
          {cut ? (
            <Button variant="ghost" size="sm" onClick={() => setAll(true)}>
              {t('conversation.call.showAll', {
                count: lines.length,
                lines: formatInt(lines.length),
              })}
            </Button>
          ) : reads && read.hasNextPage ? (
            <Button
              variant="ghost"
              size="sm"
              disabled={read.isFetchingNextPage}
              onClick={() => void read.fetchNextPage()}
            >
              {t('conversation.call.showRest', {
                bytes: formatInt(pages[0]?.result.total ?? 0),
              })}
            </Button>
          ) : all && lines.length > RESULT_LINES ? (
            <Button variant="ghost" size="sm" onClick={() => setAll(false)}>
              {t('conversation.showLess')}
            </Button>
          ) : null}
        </section>
      ) : reads && read.isError ? (
        <p className="text-text-3">{t('conversation.call.unreadable')}</p>
      ) : reads && read.isPending ? (
        <p className="text-text-3">{t('conversation.call.reading')}</p>
      ) : null}
      {Number.isFinite(at) ? (
        <p data-testid="call-facts" className="text-text-3 tabular-nums">
          {Number.isFinite(ms) && ms >= 0 ? `${formatDuration(ms)} · ` : ''}
          <time
            dateTime={item.at}
            title={formatDateTime(item.at, i18n.language)}
          >
            {formatTimeOfDay(at, i18n.language)}
          </time>
        </p>
      ) : null}
    </div>
  )
}
