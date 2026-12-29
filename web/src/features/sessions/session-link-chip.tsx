// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// INLINE CLICKABLE SESSION LINK CHIP + RICH HOVER PREVIEW.
// Renders internal session links (`/sessions?session=...`, `session://`, `t3-thread://`,
// `osn_...`) inside Markdown replies as interactive chips with tool/status marks,
// in-app SPA navigation, and a rich hover/focus preview card populated strictly from
// TanStack Query's existing session/run caches (zero extra network requests).
import { useRouter, type AnyRouter } from '@tanstack/react-router'
import { ArrowUpRight, GitBranch } from 'lucide-react'
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'
import { Popover, PopoverAnchor, PopoverContent } from '@/components/ui/popover'
import { PathText } from '@/components/ui/path-text'
import { Tag } from '@/components/ui/tag'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { modelName } from '@/features/agentops/model-name'
import { toolName } from '@/lib/api/sessions/engine-tools'
import type { RunDTO } from '@/lib/api/sessions/types'
import { formatDuration } from '@/lib/format'
import { refTail } from '@/features/shared/entity-names'
import { parseSessionLinkHref } from './markdown'
import { isAsleepRun, mergeSessions, runLabel } from './provenance'
import { PANE_PARAM, SESSION_PARAM } from './session-address'
import { sessionDisplayState } from './session-display-state'
import {
  runAddress,
  runIdentitySet,
  sessionHref,
  useLoadedRuns,
} from './session-lineage'
import {
  SessionStatusChip,
  SessionStatusMark,
  useStatusWord,
} from './session-status'
import { SessionToolMark } from './session-tool-mark'
import './i18n'
import '@/features/agentops/i18n'

export type OpenSessionHandler = (address: string, run?: RunDTO) => void

export const OpenSessionContext = createContext<OpenSessionHandler | null>(null)

/** Computes a session's duration in milliseconds when start and end timestamps are available. */
export function runDurationMs(run: RunDTO): number | null {
  const startRaw = run.started_at ?? run.created_at
  const start = startRaw ? Date.parse(startRaw) : NaN
  if (!Number.isFinite(start)) return null
  const endRaw =
    run.stopped_at ?? run.last_turn?.ended_at ?? run.last_activity_at
  const end = endRaw ? Date.parse(endRaw) : NaN
  if (Number.isFinite(end) && end >= start) return end - start
  return null
}

/** Extracts a concise preview snippet from a cached run without leaking internal wire text. */
export function runPreviewSnippet(run: RunDTO): string | null {
  const extra = run as RunDTO & { summary?: unknown }
  if (typeof extra.summary === 'string' && extra.summary.trim()) {
    return extra.summary.trim()
  }
  // Why a session sleeps is the engine's own mark, and its state already says it sleeps.
  if (run.reason?.trim() && !isAsleepRun(run)) return run.reason.trim()
  if (
    run.title?.trim() &&
    run.name?.trim() &&
    run.title.trim() !== run.name.trim()
  ) {
    return run.title.trim()
  }
  return null
}

/** Resolves a parsed session link against the cached runs list. */
function findCachedRun(
  loadedRuns: readonly RunDTO[],
  address: string,
  rawRef: string,
): RunDTO | undefined {
  for (const candidate of loadedRuns) {
    if (runAddress(candidate) === address) return candidate
    const ids = runIdentitySet(candidate)
    if (ids.has(rawRef) || ids.has(address)) return candidate
    if (
      candidate.live_ref &&
      (candidate.live_ref === rawRef ||
        `live:${candidate.live_ref}` === address)
    ) {
      return candidate
    }
  }
  return undefined
}

/** Shared rich hover/focus preview body for both SessionLinkChip (V3) and DelegatedChildCard (V4). */
export function SessionPreviewBody({
  run,
  fallbackTitle,
  fallbackRef,
}: {
  run?: RunDTO
  fallbackTitle: string
  fallbackRef: string
}) {
  const { t } = useTranslation(['sessions', 'agentops'])
  const statusWord = useStatusWord()

  if (!run) {
    return (
      <div data-testid="session-preview-card" className="flex flex-col gap-1.5">
        <div className="flex items-center justify-between gap-2">
          <span className="min-w-0 truncate text-caption font-medium text-text">
            {fallbackTitle}
          </span>
          <ArrowUpRight
            className="size-3.5 shrink-0 text-text-3"
            aria-hidden="true"
          />
        </div>
        <span className="truncate font-mono text-metadata text-text-3">
          {fallbackRef}
        </span>
        <span className="text-caption text-text-2">
          {t('sessionLink.openSession')}
        </span>
      </div>
    )
  }

  const merged = mergeSessions([], [run])[0]!
  const display = sessionDisplayState(merged)
  const statusLabel = statusWord(display.status, display.runState)
  const title = runLabel(run)
  const driver = run.provider_driver || null
  const overrideModel =
    typeof run.model_override === 'string' ? run.model_override : undefined
  const rawModel = run.usage_model_ref || run.model_ref || overrideModel || null
  const modelText = rawModel ? modelName(rawModel) : null
  const toolLabel = driver ? toolName(driver) : null
  const account = run.runs_as?.account?.trim() || null
  const duration = runDurationMs(run)
  const snippet = runPreviewSnippet(run)
  const branch = run.worktree_branch?.trim() || null

  return (
    <div data-testid="session-preview-card" className="flex flex-col gap-2">
      <div className="flex items-start gap-2">
        <SessionToolMark driver={driver} size="base" />
        <div className="min-w-0 flex-1">
          <p className="truncate text-caption font-semibold text-text">
            {title}
          </p>
          {modelText || toolLabel ? (
            <p className="truncate text-metadata text-text-2">
              {[toolLabel, modelText].filter(Boolean).join(' · ')}
            </p>
          ) : null}
        </div>
        <ArrowUpRight
          className="size-3.5 shrink-0 text-text-3"
          aria-hidden="true"
        />
      </div>

      <div className="flex flex-wrap items-center gap-1.5">
        <SessionStatusChip status={display.status}>
          {statusLabel}
        </SessionStatusChip>
        {account ? <Tag>{account}</Tag> : null}
        {duration !== null ? (
          <span className="text-metadata tabular-nums text-text-3">
            {formatDuration(duration)}
          </span>
        ) : null}
      </div>

      {branch ? (
        <div className="flex min-w-0 items-center gap-1 text-metadata text-text-3">
          <GitBranch className="size-3 shrink-0" aria-hidden="true" />
          <PathText value={branch} copy={false} tone="inherit" size="small" />
        </div>
      ) : null}

      {snippet ? (
        <p className="line-clamp-3 text-caption text-text-2">{snippet}</p>
      ) : null}

      <p className="text-caption text-text-3">{t('sessionLink.openSession')}</p>
    </div>
  )
}

/** Manages smooth hover/focus preview popover timing without stealing pointer focus. */
export function useHoverPreview(openDelay = 200, closeDelay = 160) {
  const [open, setOpen] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)

  const clear = useCallback(() => {
    if (timer.current) {
      clearTimeout(timer.current)
      timer.current = null
    }
  }, [])

  useEffect(() => clear, [clear])

  const onEnter = useCallback(() => {
    clear()
    timer.current = setTimeout(() => setOpen(true), openDelay)
  }, [clear, openDelay])

  const onLeave = useCallback(() => {
    clear()
    timer.current = setTimeout(() => setOpen(false), closeDelay)
  }, [clear, closeDelay])

  const closeNow = useCallback(() => {
    clear()
    setOpen(false)
  }, [clear])

  return { open, setOpen, onEnter, onLeave, closeNow }
}

/** Navigates to another session in-app via TanStack Router (or injected test handler). */
export function useNavigateToSession(explicit?: OpenSessionHandler) {
  const fromContext = useContext(OpenSessionContext)
  const router = useRouter({ warn: false }) as AnyRouter | undefined
  return useCallback(
    (address: string, run?: RunDTO) => {
      const handler = explicit ?? fromContext
      if (handler) {
        handler(address, run)
        return
      }
      if (router) {
        void router.navigate({
          to: '/sessions' as never,
          search: {
            [SESSION_PARAM]: address,
            [PANE_PARAM]: 'narrative',
          } as never,
        })
      }
    },
    [explicit, fromContext, router],
  )
}

export function SessionLinkChip({
  href,
  label,
  rawLabel,
  runs,
  onOpenSession,
}: {
  href: string
  label?: ReactNode
  rawLabel?: string
  /** Optional explicit runs list for standalone testing. */
  runs?: readonly RunDTO[]
  onOpenSession?: OpenSessionHandler
}) {
  const { t } = useTranslation('sessions')
  const statusWord = useStatusWord()
  const parsed = useMemo(() => parseSessionLinkHref(href), [href])
  const loadedRuns = useLoadedRuns(runs)
  const openSession = useNavigateToSession(onOpenSession)
  const hover = useHoverPreview()
  const [tipOpen, setTipOpen] = useState(false)

  if (!parsed) return null

  const targetRun = findCachedRun(loadedRuns, parsed.address, parsed.rawRef)
  const canonicalAddress = targetRun ? runAddress(targetRun) : parsed.address
  const canonicalHref = sessionHref(canonicalAddress)
  const merged = targetRun ? mergeSessions([], [targetRun])[0] : undefined
  const display = merged ? sessionDisplayState(merged) : null
  const driver = targetRun?.provider_driver || null

  const fallbackTitle = targetRun
    ? runLabel(targetRun)
    : refTail(parsed.rawRef) || parsed.rawRef
  const cleanedLabel = rawLabel?.trim()
  const useCustomLabel =
    Boolean(cleanedLabel) &&
    cleanedLabel !== href &&
    cleanedLabel !== parsed.address &&
    cleanedLabel !== parsed.rawRef
  const shownLabel = useCustomLabel ? label : fallbackTitle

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
    openSession(canonicalAddress, targetRun)
  }

  return (
    <Popover open={hover.open} onOpenChange={hover.setOpen} modal={false}>
      <Tooltip
        open={tipOpen && !hover.open}
        onOpenChange={setTipOpen}
        delayDuration={150}
      >
        <PopoverAnchor asChild>
          <TooltipTrigger asChild>
            <a
              href={canonicalHref}
              data-testid="session-link-chip"
              data-slot="session-link-chip"
              data-session-address={canonicalAddress}
              onClick={handleClick}
              onMouseEnter={hover.onEnter}
              onMouseLeave={hover.onLeave}
              onFocus={hover.onEnter}
              onBlur={hover.onLeave}
              // The words it shows come first: a voice asks for a link by them.
              aria-label={[
                useCustomLabel && cleanedLabel !== fallbackTitle
                  ? cleanedLabel
                  : null,
                t('sessionLink.chipAria', { title: fallbackTitle }),
                display ? statusWord(display.status, display.runState) : null,
              ]
                .filter(Boolean)
                .join(', ')}
              className="inline-flex max-w-full items-center gap-1.5 rounded-ctl border border-line bg-surface px-1.5 py-px align-baseline text-caption font-medium text-text no-underline transition-colors hover:border-line-strong hover:bg-hover focus-ring"
            >
              <SessionToolMark driver={driver} />
              {/* `self-baseline`: the chip stands on the line of its words, not of its mark. */}
              <span className="max-w-56 self-baseline truncate leading-5">
                {shownLabel}
              </span>
              {/* No word fits here: the shape shows the state, and the link's name says it. */}
              {display ? (
                <SessionStatusMark status={display.status} decorative />
              ) : null}
            </a>
          </TooltipTrigger>
        </PopoverAnchor>
        <TooltipContent side="top">
          {t('sessionLink.openSession')}
        </TooltipContent>
      </Tooltip>
      <PopoverContent
        data-testid="session-preview-popover"
        side="top"
        align="start"
        onOpenAutoFocus={(e) => e.preventDefault()}
        onCloseAutoFocus={(e) => e.preventDefault()}
        onMouseEnter={hover.onEnter}
        onMouseLeave={hover.onLeave}
        className="w-80 max-w-[calc(100vw-2rem)]"
      >
        <SessionPreviewBody
          run={targetRun}
          fallbackTitle={fallbackTitle}
          fallbackRef={parsed.rawRef}
        />
      </PopoverContent>
    </Popover>
  )
}
