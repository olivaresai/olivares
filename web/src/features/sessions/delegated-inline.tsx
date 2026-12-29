// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// INLINE DELEGATED CHILD CARDS + LIVE "WAITING ON N SUBAGENTS" BAR.
// Projects cross-session delegated child runs (`parent_run_ref` / `delegated_from`,
// shared with SessionLineage via the existing TanStack Query runs cache) directly
// into the main conversation stream:
//   1. Chronological inline child cards, in the shape an agent of the session's own tool has
//      (AgentLine: mark, name, model, what it does now, state and time, cost), with rich
//      hover summary preview and in-app SPA navigation to the child session.
//   2. Live `Waiting on N subagents` bar alongside `WorkingLine` whenever >= 1 delegated
//      child sessions are actively running, with quick `Details` (Agents lineage tab)
//      and `Stop` actions.
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ChevronRight, Square } from 'lucide-react'
import { useMemo, type MouseEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Popover, PopoverAnchor, PopoverContent } from '@/components/ui/popover'
import { StatusDot } from '@/components/ui/status-chip'
import { toast } from '@/components/ui/toaster'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { currentControlFence } from '@/features/agentops/work-fence'
import { useClock } from '@/features/shared/clock'
import { ApiError } from '@/lib/api/errors'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type { RunDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { formatDuration, formatTimeOfDay } from '@/lib/format'
import { modelName } from '@/features/agentops/model-name'
import { AgentLine } from './agent-line'
import { useOpenAgent } from './open-agent'
import { mergeSessions, runLabel } from './provenance'
import { runNow } from './run-now'
import { sessionDisplayState } from './session-display-state'
import {
  delegatedParentOf,
  runAddress,
  runIdentitySet,
  sessionHref,
  sortDelegatedRuns,
  useLoadedRuns,
} from './session-lineage'
import {
  SessionPreviewBody,
  useHoverPreview,
  useNavigateToSession,
  type OpenSessionHandler,
} from './session-link-chip'
import { SessionStatusChip, useStatusWord } from './session-status'
import { SessionToolMark } from './session-tool-mark'
import './i18n'

/** True when a delegated child run is actively working or waiting to start. */
export function isDelegatedChildActive(run: RunDTO): boolean {
  const merged = mergeSessions([], [run])[0]
  const display = merged ? sessionDisplayState(merged) : null
  return (
    display?.status === 'working' ||
    run.state === 'running' ||
    run.state === 'starting' ||
    run.state === 'pending'
  )
}

/** Chronological timestamp used to anchor an inline delegated child card in the thread. */
export function delegatedAnchorMs(run: RunDTO): number {
  const raw =
    run.stopped_at ??
    run.last_turn?.ended_at ??
    run.created_at ??
    run.started_at
  const ms = raw ? Date.parse(raw) : NaN
  return Number.isFinite(ms) ? ms : Number.MAX_SAFE_INTEGER
}

/** Reads direct delegated children of `run` from the existing TanStack Query runs cache. */
export function useDelegatedChildren(
  run: RunDTO,
  explicitRuns?: readonly RunDTO[],
): {
  all: RunDTO[]
  active: RunDTO[]
  settled: RunDTO[]
} {
  const loadedRuns = useLoadedRuns(explicitRuns)
  return useMemo(() => {
    const parentIds = runIdentitySet(run)
    const matched: RunDTO[] = []
    for (const candidate of loadedRuns) {
      if (candidate.run_ref === run.run_ref) continue
      const p = delegatedParentOf(candidate)
      if (p && parentIds.has(p)) matched.push(candidate)
    }
    const all = sortDelegatedRuns(matched)
    const active: RunDTO[] = []
    const settled: RunDTO[] = []
    for (const child of all) {
      if (isDelegatedChildActive(child)) active.push(child)
      else settled.push(child)
    }
    return { all, active, settled }
  }, [run, loadedRuns])
}

/** THE WORD IS THE STATE'S, as its shape is, with how long the child has worked or when it ended.
 * One that waits for a person says so, also while its process runs. */
function useChildStateText(
  child: RunDTO,
  display: ReturnType<typeof sessionDisplayState>,
): string {
  const { t, i18n } = useTranslation('sessions')
  const statusWord = useStatusWord()
  const now = useClock(display.status === 'working')
  if (display.status === 'working' && display.runState !== 'pending') {
    const elapsed = now - Date.parse(child.started_at ?? child.created_at ?? '')
    return elapsed >= 1000
      ? t('conversation.delegated.workingElapsed', {
          duration: formatDuration(elapsed),
        })
      : t('conversation.delegated.working')
  }
  const ended = Date.parse(
    child.stopped_at ??
      child.last_turn?.ended_at ??
      child.last_activity_at ??
      '',
  )
  const time = Number.isFinite(ended)
    ? formatTimeOfDay(ended, i18n.language)
    : null
  if (display.status === 'done')
    return time
      ? t('conversation.delegated.finishedAt', { time })
      : t('conversation.delegated.finished')
  if (display.status === 'failed')
    return time
      ? t('conversation.delegated.failedAt', { time })
      : t('conversation.delegated.failed')
  return statusWord(display.status, display.runState)
}

/** Inline clickable card for one delegated child session anchored in the conversation stream. */
export function DelegatedChildCard({
  child,
  onOpenSession,
}: {
  child: RunDTO
  onOpenSession?: OpenSessionHandler
}) {
  const openSession = useNavigateToSession(onOpenSession)
  const hover = useHoverPreview()
  const merged = useMemo(() => mergeSessions([], [child])[0]!, [child])
  const display = sessionDisplayState(merged)
  const stateText = useChildStateText(child, display)
  const address = runAddress(child)
  const href = sessionHref(address)
  const title = runLabel(child)
  const driver = child.provider_driver || null
  const model = child.usage_model_ref || child.model_ref

  const handleClick = (event: MouseEvent<HTMLAnchorElement>) => {
    event.stopPropagation()
    if (
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey ||
      event.altKey ||
      event.button !== 0
    ) {
      return
    }
    event.preventDefault()
    hover.closeNow()
    openSession(address, child)
  }

  return (
    <li className="my-1">
      <Popover open={hover.open} onOpenChange={hover.setOpen} modal={false}>
        <PopoverAnchor asChild>
          <a
            href={href}
            data-testid="delegated-child-card"
            data-delegated-run={child.run_ref}
            data-state={display.status}
            onClick={handleClick}
            onMouseEnter={hover.onEnter}
            onMouseLeave={hover.onLeave}
            onFocus={hover.onEnter}
            onBlur={hover.onLeave}
            className="flex min-h-9 w-full items-center gap-2.5 rounded-tile border border-line bg-surface px-2.5 py-1 text-left text-caption text-text no-underline transition-colors hover:border-line-strong hover:bg-hover focus-ring"
          >
            <AgentLine
              mark={<SessionToolMark driver={driver} size="base" />}
              name={title}
              model={model ? modelName(model) : null}
              now={runNow(child)}
              state={
                <SessionStatusChip
                  status={display.status}
                  className="shrink-0 tabular-nums"
                >
                  {stateText}
                </SessionStatusChip>
              }
              costMicroUsd={child.cost_micro_usd}
            />
            <ChevronRight
              aria-hidden="true"
              className="size-3.5 shrink-0 text-text-3"
            />
          </a>
        </PopoverAnchor>
        <PopoverContent
          side="top"
          align="start"
          onOpenAutoFocus={(e) => e.preventDefault()}
          onCloseAutoFocus={(e) => e.preventDefault()}
          onMouseEnter={hover.onEnter}
          onMouseLeave={hover.onLeave}
          className="w-80 max-w-[calc(100vw-2rem)]"
        >
          <SessionPreviewBody
            run={child}
            fallbackTitle={title}
            fallbackRef={child.run_ref}
          />
        </PopoverContent>
      </Popover>
    </li>
  )
}

/** Live status bar shown beside WorkingLine whenever >= 1 delegated child sessions run. */
export function WaitingOnSubagentsBar({
  childrenRuns,
  onDetails,
}: {
  childrenRuns: readonly RunDTO[]
  onDetails?: () => void
}) {
  const { t } = useTranslation('sessions')
  const { activeTenant, can } = useAuth()
  const queryClient = useQueryClient()
  const openAgent = useOpenAgent()
  const now = useClock(childrenRuns.length > 0)

  const stopAll = useMutation({
    // Capture tenant at press time so an offline retry lands in the original tenant.
    mutationFn: async ({
      targets,
      tenant,
    }: {
      targets: readonly RunDTO[]
      tenant: string | null
    }) => {
      await Promise.all(
        targets.map(async (child) => {
          const fence = await currentControlFence(child, { tenant })
          await agentOpsApi.stop(child.run_ref, fence, {
            tenant,
          })
        }),
      )
    },
    onSuccess: (_, { tenant }) => {
      void queryClient.invalidateQueries({
        queryKey: agentOpsKeys.runs(tenant),
      })
      void queryClient.invalidateQueries({
        queryKey: agentOpsKeys.all(tenant),
      })
    },
    onError: (err) => {
      toast.error(
        err instanceof ApiError
          ? err.message
          : t('conversation.delegated.stopFailed'),
      )
    },
  })

  if (childrenRuns.length === 0) return null

  // One says what it does, where it says it; several say who they are.
  const only = childrenRuns.length === 1 ? childrenRuns[0]! : undefined
  const names = [
    childrenRuns.map((c) => runLabel(c)).join(', '),
    only ? runNow(only) : null,
  ]
    .filter(Boolean)
    .join(' · ')
  const earliestStart = Math.min(
    ...childrenRuns
      .map((c) => Date.parse(c.started_at ?? c.created_at ?? ''))
      .filter((ms) => Number.isFinite(ms)),
  )
  const elapsed = Number.isFinite(earliestStart)
    ? Math.max(0, now - earliestStart)
    : NaN
  const canStop = can('sessions:run:write')
  const showDetails = onDetails ?? (openAgent ? () => openAgent('') : undefined)

  return (
    <div
      role="status"
      data-testid="waiting-on-subagents"
      aria-live="off"
      className="mt-1 flex min-h-9 flex-wrap items-center gap-2 rounded-tile border border-line bg-surface px-2.5 py-1.5 text-caption text-text-2"
    >
      <AgentLine
        mark={<StatusDot tone="ok" ring />}
        name={t('conversation.delegated.waiting', {
          count: childrenRuns.length,
        })}
        now={names}
        state={
          Number.isFinite(elapsed) && elapsed >= 1000 ? (
            <span className="shrink-0 text-metadata tabular-nums text-text-2">
              {formatDuration(elapsed)}
            </span>
          ) : null
        }
      />
      <div className="ms-auto flex shrink-0 items-center gap-1">
        {showDetails ? (
          <Tooltip delayDuration={150}>
            <TooltipTrigger asChild>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={showDetails}
                offlineOk
              >
                {t('conversation.delegated.details')}
              </Button>
            </TooltipTrigger>
            <TooltipContent side="top">
              {t('conversation.delegated.detailsHint')}
            </TooltipContent>
          </Tooltip>
        ) : null}
        {canStop ? (
          <Tooltip delayDuration={150}>
            <TooltipTrigger asChild>
              <Button
                type="button"
                variant="danger"
                size="sm"
                disabled={stopAll.isPending}
                onClick={() =>
                  stopAll.mutate({
                    targets: childrenRuns,
                    tenant: activeTenant,
                  })
                }
              >
                <Square className="size-3 fill-current" aria-hidden="true" />
                {t('conversation.delegated.stop')}
              </Button>
            </TooltipTrigger>
            <TooltipContent side="top">
              {t('conversation.delegated.stopHint')}
            </TooltipContent>
          </Tooltip>
        ) : null}
      </div>
    </div>
  )
}
