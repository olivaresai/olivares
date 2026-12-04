// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT THE TOOL IS DOING, beside its conversation: its own task list, the agents it
// spawned, the work it left running in the background, the files its edits changed and what
// its context holds. The engine reads each item from the transcript the tool keeps
// (modules/sessions/session_activity.go), so a reload or another browser shows the same; the
// conversation's live stream asks for a fresh read whenever the tool writes
// (session-conversation.tsx). One calm panel: sections fold, nothing shows the wire.
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import {
  AlarmClock,
  Check,
  ChevronRight,
  Circle,
  CircleDot,
  Eye,
  FilePen,
  FilePlus,
  Terminal,
  Workflow,
} from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type {
  ActivityState,
  ActivityTaskDTO,
  RunActivityDTO,
  RunDTO,
} from '@/lib/api/sessions/types'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { formatInt, formatTimeOfDay } from '@/lib/format'
import { cn } from '@/lib/utils'
import { ContextFacts, StateGlyph, elapsed, summaryOf } from './activity-parts'
import { AgentTree, AgentView } from './session-agent-tree'
import '@/features/agentops/i18n'
import './i18n'

export { StateGlyph, summaryOf } from './activity-parts'

const TASK_ICON: Record<string, typeof Terminal> = {
  shell: Terminal,
  monitor: Eye,
  workflow: Workflow,
  wakeup: AlarmClock,
}

function Section({
  title,
  count,
  children,
  testId,
}: {
  title: string
  count?: string
  children: ReactNode
  testId: string
}) {
  return (
    <details open data-testid={testId} className="group">
      <summary className="flex cursor-pointer list-none items-center gap-1.5 py-1 text-caption font-medium text-foreground">
        <ChevronRight
          aria-hidden
          className="size-3.5 text-muted-foreground transition-transform group-open:rotate-90 motion-reduce:transition-none"
        />
        <span>{title}</span>
        {count ? (
          <span className="tabular-nums text-muted-foreground">{count}</span>
        ) : null}
      </summary>
      <div className="mt-1 flex flex-col gap-0.5 pl-5">{children}</div>
    </details>
  )
}

/** A file inside the session's folder is named by its place in it. */
function displayPath(path: string, folder?: string | null): string {
  if (folder) {
    const root = folder.endsWith('/') ? folder : `${folder}/`
    if (path.startsWith(root)) return path.slice(root.length)
  }
  return path
}

/**
 * A changed file as a person scans a list of them: its name first and whole as far as
 * the row allows, then its folder, dimmed and cut from the left so the part nearest the
 * file stays. The whole path is the row's hover.
 */
function FileName({ path }: { path: string }) {
  const cut = path.lastIndexOf('/')
  const name = path.slice(cut + 1)
  const folder = cut > 0 ? path.slice(0, cut) : ''
  return (
    <span className="flex min-w-0 flex-1 items-baseline gap-1.5 font-mono">
      <span className="min-w-0 shrink truncate text-foreground">{name}</span>
      {folder ? (
        // rtl puts the ellipsis on the left; bdi keeps the path itself left to right.
        <span
          dir="rtl"
          className="min-w-0 flex-1 truncate text-left text-mono-s text-muted-foreground"
        >
          <bdi dir="ltr">{folder}</bdi>
        </span>
      ) : null}
    </span>
  )
}

function countLabel(t: TFunction, total: number, running: number): string {
  return running
    ? t('activity.countRunning', { total, running })
    : formatInt(total)
}

/** How often an open agent's view reads the activity again while that agent runs, beside
 * the refresh the session's own stream asks for (session-conversation.tsx): a subagent
 * writes its own transcript, and the view follows it without a reload. */
const OPEN_AGENT_REFRESH_MS = 4000

export function SessionActivity({
  run,
  onOpenChanges,
  openAgent: controlled,
  onOpenAgent,
}: {
  run: RunDTO
  /** Opens the session's Changes, where a file's text and its diff are read. */
  onOpenChanges?: () => void
  /** The agent whose own view is open (its tool_use_id), when the pane holds it. */
  openAgent?: string
  onOpenAgent?: (toolUseId: string | undefined) => void
}) {
  const { t } = useTranslation(['sessions', 'common'])
  const { activeTenant } = useAuth()
  const [own, setOwn] = useState<string | undefined>()
  // The agent a person came back from takes the focus in the list it returns to.
  const [cameFrom, setCameFrom] = useState<string | undefined>()
  const openAgent = onOpenAgent ? controlled : own
  const open = (toolUseId: string | undefined, from?: string) => {
    setCameFrom(toolUseId ? undefined : from)
    if (onOpenAgent) onOpenAgent(toolUseId)
    else setOwn(toolUseId)
  }
  const query = useQuery({
    // The run's state is in the key: a session that stops ends what ran under it.
    queryKey: [
      ...agentOpsKeys.runActivity(activeTenant, run.run_ref),
      run.state,
    ],
    queryFn: ({ signal }) => agentOpsApi.activity(run.run_ref, { signal }),
    placeholderData: keepPreviousData,
    refetchInterval: (q) =>
      openAgent &&
      q.state.data?.agents.find((a) => a.tool_use_id === openAgent)?.state ===
        'running'
        ? OPEN_AGENT_REFRESH_MS
        : false,
  })
  const agent = openAgent
    ? query.data?.agents.find((a) => a.tool_use_id === openAgent)
    : undefined

  if (query.isPending)
    return (
      <div
        aria-busy="true"
        data-testid="activity-loading"
        className="flex flex-col gap-2"
      >
        <Skeleton className="h-5 w-2/3" />
        <Skeleton className="h-5 w-full" />
        <Skeleton className="h-5 w-1/2" />
      </div>
    )
  if (query.isError)
    return (
      <div
        role="alert"
        data-testid="activity-failed"
        className="flex items-start gap-2 text-caption text-warning"
      >
        {/* The engine says why it does not show a session's activity (another tool, a
            session that held secrets); anything else is a failed read. */}
        <span className="min-w-0 flex-1">
          {query.error instanceof ApiError && query.error.status < 500
            ? query.error.message
            : t('activity.failed')}
        </span>
        <Button
          variant="secondary"
          size="sm"
          onClick={() => void query.refetch()}
          offlineOk
        >
          {t('common:actions.retry')}
        </Button>
      </div>
    )
  return (
    // A state change asks again; until the answer comes, what is shown is the last one.
    <div aria-busy={query.isPlaceholderData || undefined}>
      {agent ? (
        <AgentView
          key={agent.tool_use_id}
          run={run}
          agents={query.data.agents}
          agent={agent}
          onOpen={open}
        />
      ) : (
        <ActivityBody
          run={run}
          activity={query.data}
          onOpenChanges={onOpenChanges}
          onOpenAgent={open}
          focusAgent={cameFrom}
        />
      )}
    </div>
  )
}

function ActivityBody({
  run,
  activity: a,
  onOpenChanges,
  onOpenAgent,
  focusAgent,
}: {
  run: RunDTO
  activity: RunActivityDTO
  onOpenChanges?: () => void
  onOpenAgent: (toolUseId: string) => void
  focusAgent?: string
}) {
  const { t } = useTranslation('sessions')
  const quiet =
    !a.todos.length && !a.agents.length && !a.tasks.length && !a.files.length
  const done = a.todos.filter((todo) => todo.status === 'completed').length
  const running = (items: { state: ActivityState }[]) =>
    items.filter((i) => i.state === 'running').length

  return (
    <div data-testid="session-activity" className="flex flex-col gap-3">
      {a.transcript === 'missing' ? (
        <p
          role="status"
          data-testid="activity-missing"
          className="text-caption text-warning"
        >
          {t('activity.missing')}
        </p>
      ) : quiet ? (
        <p
          data-testid="activity-empty"
          className="text-caption text-muted-foreground"
        >
          {t('activity.empty')}
        </p>
      ) : null}

      {a.todos.length ? (
        <Section
          testId="activity-todos"
          title={t('activity.todos')}
          count={t('activity.todosCount', { done, total: a.todos.length })}
        >
          <ul className="flex flex-col gap-0.5">
            {a.todos.map((todo, i) => (
              <li
                key={`${i}:${todo.content}`}
                className={cn(
                  'flex items-start gap-1.5 text-caption',
                  todo.status === 'completed'
                    ? 'text-muted-foreground'
                    : 'text-foreground',
                )}
              >
                {todo.status === 'completed' ? (
                  <Check aria-hidden className="mt-0.5 size-3.5 shrink-0" />
                ) : todo.status === 'in_progress' ? (
                  <CircleDot aria-hidden className="mt-0.5 size-3.5 shrink-0" />
                ) : (
                  <Circle aria-hidden className="mt-0.5 size-3.5 shrink-0" />
                )}
                <span className="sr-only">
                  {t(`activity.todo.${todo.status}`, {
                    defaultValue: todo.status,
                  })}
                </span>
                <span className="min-w-0">
                  {todo.status === 'in_progress' && todo.active_form
                    ? todo.active_form
                    : todo.content}
                </span>
              </li>
            ))}
          </ul>
        </Section>
      ) : null}

      {a.agents.length ? (
        <Section
          testId="activity-agents"
          title={t('activity.agents')}
          count={countLabel(t, a.agents.length, running(a.agents))}
        >
          <AgentTree
            agents={a.agents}
            onOpen={onOpenAgent}
            label={t('activity.agents')}
            itemTestId="activity-agent"
            focusKey={focusAgent}
          />
        </Section>
      ) : null}

      {a.tasks.length ? (
        <Section
          testId="activity-tasks"
          title={t('activity.tasks')}
          count={countLabel(t, a.tasks.length, running(a.tasks))}
        >
          {a.tasks.map((task) => (
            <TaskRow key={task.tool_use_id} task={task} />
          ))}
        </Section>
      ) : null}

      {a.files.length ? (
        <Section
          testId="activity-files"
          title={t('activity.files')}
          count={formatInt(a.files.length)}
        >
          {a.files.map((file) => (
            <button
              key={file.path}
              type="button"
              data-testid="activity-file"
              onClick={onOpenChanges}
              disabled={!onOpenChanges}
              title={file.path}
              className="flex min-w-0 items-center gap-1.5 rounded-sm py-0.5 text-left text-caption hover:bg-muted disabled:hover:bg-transparent focus-ring"
            >
              {file.created ? (
                <FilePlus
                  aria-hidden
                  className="size-3.5 shrink-0 text-muted-foreground"
                />
              ) : (
                <FilePen
                  aria-hidden
                  className="size-3.5 shrink-0 text-muted-foreground"
                />
              )}
              <FileName path={displayPath(file.path, run.workspace_path)} />
              {/* A new file had no lines to remove: it reads "new +N", the lines it now
                  holds (its later edits included); a changed one "+N −M". */}
              {file.created ? (
                <span className="shrink-0 text-muted-foreground">
                  {t('activity.fileNew')}
                </span>
              ) : null}
              <span className="sr-only">
                {t('activity.lines', {
                  added: file.created
                    ? Math.max(file.added - file.removed, 0)
                    : file.added,
                  removed: file.created ? 0 : file.removed,
                })}
              </span>
              <span aria-hidden className="shrink-0 tabular-nums text-success">
                +
                {file.created
                  ? Math.max(file.added - file.removed, 0)
                  : file.added}
              </span>
              {file.created ? null : (
                <span aria-hidden className="shrink-0 tabular-nums text-danger">
                  −{file.removed}
                </span>
              )}
            </button>
          ))}
        </Section>
      ) : null}

      <Section testId="activity-context" title={t('activity.context')}>
        <ContextFacts run={run} context={a} declared />
        {a.unreadable ? (
          <p className="mt-1 text-caption text-warning">
            {t('activity.unreadable', {
              count: a.unreadable,
              n: formatInt(a.unreadable),
            })}
          </p>
        ) : null}
      </Section>
    </div>
  )
}

function TaskRow({ task }: { task: ActivityTaskDTO }) {
  const { t } = useTranslation('sessions')
  const workflow = task.workflow
  const Icon = TASK_ICON[task.kind] ?? Terminal
  const time = elapsed(task)
  const summary = summaryOf(task, task.description ?? '')
  // ONE LINE PER ITEM: its state, its name and its time. A command the tool also
  // described waits behind the line, as typed.
  const line = (
    <>
      <StateGlyph state={task.state} />
      <Icon
        role="img"
        aria-label={t(`activity.kind.${task.kind}`, {
          defaultValue: task.kind,
        })}
        className="size-3.5 shrink-0 text-muted-foreground"
      />
      <span className="min-w-0 flex-1 truncate text-foreground">
        {task.description || task.command || task.kind}
      </span>
      {task.state === 'scheduled' && task.due_at ? (
        <span className="text-muted-foreground">
          {t('activity.due', {
            time: formatTimeOfDay(new Date(task.due_at).getTime()),
          })}
        </span>
      ) : time ? (
        <span className="tabular-nums text-muted-foreground">{time}</span>
      ) : null}
    </>
  )
  return (
    <div className="flex flex-col gap-0.5 py-0.5" data-testid="activity-task">
      {task.command && task.description ? (
        <details>
          <summary className="flex min-w-0 cursor-pointer list-none items-center gap-1.5 rounded-sm text-caption hover:bg-muted [&::-webkit-details-marker]:hidden focus-ring">
            {line}
          </summary>
          <code className="block pl-9 font-mono text-caption break-all whitespace-pre-wrap text-muted-foreground">
            {task.command}
          </code>
        </details>
      ) : (
        <div className="flex min-w-0 items-center gap-1.5 text-caption">
          {line}
        </div>
      )}
      {summary ? (
        <p className="pl-9 text-caption text-muted-foreground">{summary}</p>
      ) : null}
      {workflow ? (
        <div className="pl-9 text-caption">
          {workflow.agents_total > 0 ? (
            <p aria-live="polite" className="text-muted-foreground">
              {t('activity.workflowProgress', {
                done: workflow.agents_done,
                total: workflow.agents_total,
              })}
            </p>
          ) : null}
          {workflow.phases.length ? (
            <ol
              aria-label={t('activity.workflowPhases')}
              className="mt-1 flex flex-col gap-1"
            >
              {workflow.phases.map((phase) => (
                <li key={phase.index}>
                  <div className="flex items-center gap-1.5">
                    {phase.state ? (
                      <StateGlyph state={phase.state} />
                    ) : (
                      <Circle
                        aria-hidden
                        className="size-3.5 shrink-0 text-muted-foreground"
                      />
                    )}
                    <span className="min-w-0 break-words text-foreground">
                      {phase.title}
                    </span>
                  </div>
                  {phase.agents_total > 0 ? (
                    <p className="pl-5 text-muted-foreground">
                      {t('activity.workflowProgress', {
                        done: phase.agents_done,
                        total: phase.agents_total,
                      })}
                    </p>
                  ) : null}
                  {phase.detail ? (
                    <p className="pl-5 text-muted-foreground">{phase.detail}</p>
                  ) : null}
                </li>
              ))}
            </ol>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}
