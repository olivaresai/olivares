// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  Check,
  CircleAlert,
  Copy,
  History,
  Inbox,
  Lock,
  RefreshCw,
  X,
} from 'lucide-react'
import type { HTMLAttributes, ReactNode } from 'react'
import { useEffect, useState } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { Button } from './button'
import { CodeLine } from './code-line'
import { DisabledReason, type DisabledReasonProps } from './disabled-reason'
import {
  STATE_ACTIONS,
  STATE_ICON,
  STATE_PAGE,
  STATE_PANEL,
  STATE_SENTENCE,
  STATE_TITLE,
  StateTile,
  type StateSize,
} from './state-primitives'
import type { EmptyStateProps } from './empty-state'
import { CopyStatus } from './copy-button'
import { copyText, useBriefFlag, useCopy } from './use-copy'
import { Notice } from './notice'
import { Skeleton } from './skeleton'
import { RunningRing } from './status-glyph'

/**
 * StateBlock — the eight states every list and every action shows, one component for all
 * areas, each with the content the design's state set fixes for it:
 *
 * | state             | shows                                                               |
 * |-------------------|---------------------------------------------------------------------|
 * | `loading`         | what is loading and skeleton rows; `aria-busy`; never a count        |
 * | `empty`           | complete with zero rows: title, one sentence, the next action, the   |
 * |                   | CLI line                                                             |
 * | `filtered`        | the filters, how many rows they hide, Clear filters                  |
 * | `error`           | the list could not be read (not "empty"): request, time, request id, |
 * |                   | Try again, Open diagnostics                                          |
 * | `stale`           | the last good time, the failed refresh time, Retry; the rows stay at |
 * |                   | full contrast behind a dashed warning edge                           |
 * | `disabled`        | the control, unable to act, with its visible reason (DisabledReason) |
 * | `no-access`       | refused, calm, and nothing about the object                          |
 * | `unknown-outcome` | the same request is being checked; the retry stays disabled with its |
 * |                   | reason until the engine confirms nothing started                     |
 *
 * The props are a union on `state`, so each state asks for exactly its content. A live
 * region announces a state once; timers (the elapsed check time) sit outside it.
 */
type Base = Omit<HTMLAttributes<HTMLDivElement>, 'title' | 'children'>

export type StateBlockProps = Base &
  (
    | {
        state: 'loading'
        label?: string
        rows?: number
        /** A route's chunk wait (ViewLoading): nothing is drawn or announced until the delay,
         * then the rows at once, so a chunk that arrives sooner leaves no trace. */
        defer?: boolean
      }
    | ({ state: 'empty'; command?: string } & EmptyStateProps)
    | {
        state: 'filtered'
        title: ReactNode
        /** The active filters, as the operator set them. */
        filters: ReactNode
        /** How many rows the filters hide. */
        hiddenCount: number
        onClear: () => void
        /** `panel` inside a side panel, a sheet, a card or a table body. */
        size?: StateSize
      }
    | ({ state: 'error' } & StateErrorProps)
    | {
        state: 'stale'
        lastGood: string
        failedAt: string
        onRetry: () => void
        /** The rows last read. They stay at full contrast. */
        children: ReactNode
      }
    | {
        state: 'disabled'
        reason: string
        action?: ReactNode
        mode?: DisabledReasonProps['mode']
        children: DisabledReasonProps['children']
      }
    | {
        state: 'no-access'
        size?: StateSize
        icon?: ReactNode
        /** Names the kind of object at most ("You cannot open this workspace"), never the object. */
        title?: ReactNode
        description?: ReactNode
        action?: ReactNode
      }
    | {
        state: 'unknown-outcome'
        title?: ReactNode
        description?: ReactNode
        /** The operation id being checked; the retry reuses it. */
        requestId: string
        /** How long the check has run: "8 s". */
        elapsed: string
        /** True only once the engine confirms that nothing started. */
        confirmedNothingStarted: boolean
        retryLabel?: string
        onRetry: () => void
      }
  )

const STACKED = 'flex flex-col gap-2.5 p-4'
const SKELETON_WIDTHS = ['w-55', 'w-45', 'w-65', 'w-35']

function Title({ size, children }: { size?: StateSize; children: ReactNode }) {
  return (
    <p className={cn(STATE_TITLE, size === 'panel' && STATE_PANEL.title)}>
      {children}
    </p>
  )
}

function Sentence({ children }: { children: ReactNode }) {
  return <p className={STATE_SENTENCE}>{children}</p>
}

/** A fast load never flashes a skeleton: its rows show after this long. */
const SKELETON_DELAY_MS = 300

/** Loading: the words for a screen reader at once, so a slow read is heard as one; the box at
 * its final height from the start, its rows hidden until the delay, so nothing shifts when the
 * rows or the data arrive. A deferred block (a route's code-split chunk, which replaces the
 * whole view when it lands) holds even the words and the box until the delay: before it there
 * is only an empty `aria-busy` element, the shell's own rule for its splash. */
function LoadingBlock({
  state,
  label,
  rows = 4,
  defer = false,
  className,
  ...rest
}: Extract<StateBlockProps, { state: 'loading' }>) {
  const { t } = useTranslation('common')
  const [shown, setShown] = useState(false)
  useEffect(() => {
    const timer = setTimeout(() => setShown(true), SKELETON_DELAY_MS)
    return () => clearTimeout(timer)
  }, [])
  if (defer && !shown) {
    return (
      <div
        aria-busy="true"
        data-slot="state-block-deferred"
        data-state={state}
        className={className}
        {...rest}
      />
    )
  }
  const words = label ?? t('ui.state.loading')
  return (
    <div
      role="status"
      // The status is named, as the spinner it replaces was: a region without a name is
      // a bare «status» to a screen reader and to a query by role.
      aria-label={words}
      aria-busy="true"
      data-slot="state-block"
      data-state={state}
      className={cn(STACKED, className)}
      {...rest}
    >
      {/* The rows say it; the words are for a screen reader. */}
      <p className="sr-only">{words}</p>
      <div
        data-slot="state-block-rows"
        className={cn(
          'overflow-hidden rounded-card bg-surface shadow-card',
          !shown && 'invisible',
        )}
      >
        {Array.from({ length: rows }, (_, i) => (
          <div
            key={i}
            data-slot="state-block-skeleton"
            aria-hidden="true"
            className="flex h-11 items-center gap-3.5 border-t border-line px-4 first:border-t-0"
          >
            <Skeleton className="size-6 shrink-0 rounded-[7px]" />
            <Skeleton
              className={cn(
                'h-2.5 max-w-[60%] rounded-full',
                SKELETON_WIDTHS[i % SKELETON_WIDTHS.length],
              )}
            />
            <Skeleton className="ms-auto h-2.5 w-16 shrink-0 rounded-full" />
          </div>
        ))}
      </div>
    </div>
  )
}

export function StateBlock(props: StateBlockProps) {
  const { t } = useTranslation(['common', 'errors'])
  const slot = { 'data-slot': 'state-block', 'data-state': props.state }

  switch (props.state) {
    case 'loading':
      return <LoadingBlock {...props} />

    case 'empty':
      return <EmptyBlock {...props} />

    case 'filtered': {
      const {
        state: _s,
        title,
        filters,
        hiddenCount,
        onClear,
        size,
        className,
        ...rest
      } = props
      return (
        <div
          {...slot}
          className={cn(
            STATE_PAGE,
            size === 'panel' && STATE_PANEL.page,
            className,
          )}
          {...rest}
        >
          <Title size={size}>{title}</Title>
          <Sentence>
            <span className="block">{filters}</span>
            <span className="block">
              {t('ui.state.filtered.hidden', { count: hiddenCount })}
            </span>
          </Sentence>
          <div className={STATE_ACTIONS}>
            <Button onClick={onClear} offlineOk>
              <X aria-hidden="true" />
              {t('ui.state.filtered.clear')}
            </Button>
          </div>
        </div>
      )
    }

    case 'error':
      return <ErrorBlock {...props} />

    case 'stale': {
      const {
        state: _s,
        lastGood,
        failedAt,
        onRetry,
        children,
        className,
        ...rest
      } = props
      return (
        <div {...slot} className={cn(STACKED, 'gap-3', className)} {...rest}>
          <Notice tone="warn" icon={<History />} role="status">
            <Trans
              t={t}
              i18nKey="ui.state.stale.message"
              values={{ lastGood, failedAt }}
              components={[<strong key="0" className="font-semibold" />]}
            />{' '}
            <Button
              variant="link"
              onClick={onRetry}
              className="h-auto text-caption"
              offlineOk
            >
              {t('ui.state.stale.retry')}
            </Button>
          </Notice>
          <div
            data-slot="state-block-stale-rows"
            className="border-s-2 border-dashed border-warn ps-2.5"
          >
            {children}
          </div>
        </div>
      )
    }

    case 'disabled': {
      const {
        state: _s,
        reason,
        action,
        mode,
        children,
        className,
        ...rest
      } = props
      return (
        <div {...slot} className={cn(STACKED, className)} {...rest}>
          <DisabledReason disabled reason={reason} action={action} mode={mode}>
            {children}
          </DisabledReason>
        </div>
      )
    }

    case 'no-access': {
      const {
        state: _s,
        size,
        icon,
        title,
        description,
        action,
        className,
        ...rest
      } = props
      return (
        <div
          role="status"
          {...slot}
          className={cn(
            STATE_PAGE,
            size === 'panel' && STATE_PANEL.page,
            className,
          )}
          {...rest}
        >
          <span
            data-slot="state-icon"
            aria-hidden="true"
            className={cn(
              STATE_ICON,
              'text-text-3',
              size === 'panel' && STATE_PANEL.icon,
            )}
          >
            {icon ?? <Lock />}
          </span>
          <Title size={size}>{title ?? t('errors:forbidden.title')}</Title>
          <Sentence>
            {description ?? t('errors:forbidden.description')}
          </Sentence>
          {action ? <div className={STATE_ACTIONS}>{action}</div> : null}
        </div>
      )
    }

    case 'unknown-outcome': {
      const {
        state: _s,
        title,
        description,
        requestId,
        elapsed,
        confirmedNothingStarted,
        retryLabel,
        onRetry,
        className,
        ...rest
      } = props
      return (
        <div {...slot} className={cn(STACKED, className)} {...rest}>
          <Notice icon={<RunningRing />} role="status">
            <strong className="font-semibold">
              {title ?? t('ui.state.unknown.title')}
            </strong>{' '}
            {description ?? t('ui.state.unknown.description')}
          </Notice>
          <p className="m-0 font-mono text-mono-s text-text-3">
            {t('ui.state.unknown.checking', { id: requestId, elapsed })}
          </p>
          <DisabledReason
            disabled={!confirmedNothingStarted}
            reason={t('ui.state.unknown.retryReason')}
          >
            <Button size="sm" onClick={onRetry}>
              {retryLabel ?? t('ui.state.unknown.retry')}
            </Button>
          </DisabledReason>
        </div>
      )
    }
  }
}

function EmptyBlock({
  icon,
  title,
  description,
  action,
  secondaryAction,
  quiet,
  size,
  heading,
  className,
  state: _state,
  command,
  ...props
}: Extract<StateBlockProps, { state: 'empty' }>) {
  // A state that names the region it fills is that region's heading; elsewhere a paragraph.
  const EmptyTitle = heading ? (`h${heading}` as const) : 'p'
  if (quiet) {
    return (
      <div
        data-slot="state-block"
        data-state="empty"
        data-quiet="true"
        className={cn(
          // ONE LINE, left where the rows would have started, at the weight of a
          // caption: the reader's eye passes over it instead of stopping at a panel.
          'flex items-baseline gap-2 px-3 py-4 text-body',
          className,
        )}
        {...props}
      >
        <span className="text-text">{title}</span>
        <span className="min-w-0 text-caption text-text-2">{description}</span>
      </div>
    )
  }
  return (
    <div
      data-slot="state-block"
      data-state="empty"
      // Plain content, no live role: a region that is already filled when it mounts is not
      // announced by many screen readers, and the spinner this replaces (StateBlock's loading)
      // is the live region while the list loads (4.1.3). The genuine-error sibling ErrorState
      // uses role="alert".
      className={cn(
        STATE_PAGE,
        size === 'panel' && STATE_PANEL.page,
        className,
      )}
      {...props}
    >
      <StateTile icon={icon ?? <Inbox />} size={size} />
      <EmptyTitle
        className={cn(STATE_TITLE, size === 'panel' && STATE_PANEL.title)}
      >
        {title}
      </EmptyTitle>
      <p className={STATE_SENTENCE}>{description}</p>
      {command ? <CodeLine inline command={command} /> : null}
      {action || secondaryAction ? (
        // The state page's one action is a pill (the button has no pill size yet).
        <div className={cn(STATE_ACTIONS, '*:rounded-full')}>
          {action}
          {secondaryAction}
        </div>
      ) : null}
    </div>
  )
}

export interface StateErrorProps extends Omit<
  HTMLAttributes<HTMLDivElement>,
  'title'
> {
  /** Override the default lucide CircleAlert. Rendered in the failure color. */
  request?: string
  time?: string
  onOpenDiagnostics?: () => void
  icon?: ReactNode
  title?: ReactNode
  description?: ReactNode
  /** Use a page-heading title for a full-view failure, not a panel error. */
  heading?: boolean
  /** `panel` inside a side panel, a sheet, a card or a table body. */
  size?: StateSize
  /** When provided, renders a "Retry" button wired to this callback. */
  onRetry?: () => void
  /** When provided, renders a "Go to Overview" button that calls this callback. */
  goToNow?: () => void
  /** A short correlation id the operator can copy for support. Never the raw error. */
  errorId?: string
  /** Correlates the failed read with the engine log. */
  requestId?: string
  /** The cause as text (`errorDetail`). Copied by «Copy detail», never printed unless the
   * clipboard refuses it; no act without it. */
  detail?: string
}

function ErrorBlock({
  state: _state,
  request,
  time,
  onOpenDiagnostics,
  icon,
  title,
  description,
  heading = false,
  size,
  onRetry: retry,
  goToNow,
  errorId,
  requestId,
  detail,
  className,
  ...props
}: Extract<StateBlockProps, { state: 'error' }>) {
  const { t } = useTranslation(['errors', 'common'])
  const [copied, markCopied] = useBriefFlag(2_000)
  const detailCopy = useCopy()

  const copyErrorId = async () => {
    // If the clipboard API is unavailable, the operator can still select the id.
    if (!errorId || !(await copyText(errorId))) return
    markCopied()
  }

  const Title = heading ? 'h1' : 'p'
  const panel = size === 'panel'
  // The cause, as one muted line: the status, the code and the engine's words. The request
  // id the detail ends with has its own line.
  const causeLine = detail?.split('\n')[0] ?? ''
  return (
    <div
      role="alert"
      data-slot="state-block"
      data-state="error"
      className={cn(STATE_PAGE, panel && STATE_PANEL.page, className)}
      {...props}
    >
      <StateTile tone="bad" size={size} icon={icon ?? <CircleAlert />} />
      <Title className={cn(STATE_TITLE, panel && STATE_PANEL.title)}>
        {title ?? t('errors:serverError.title')}
      </Title>
      <p className={STATE_SENTENCE}>
        {description ?? t('errors:serverError.description')}
      </p>
      {retry || goToNow || onOpenDiagnostics ? (
        <div className={STATE_ACTIONS}>
          {retry ? (
            <Button variant="secondary" onClick={retry} offlineOk>
              <RefreshCw aria-hidden="true" />
              {t('common:actions.retry')}
            </Button>
          ) : null}
          {onOpenDiagnostics ? (
            <Button variant="ghost" onClick={onOpenDiagnostics} offlineOk>
              {t('common:ui.state.error.diagnostics')}
            </Button>
          ) : null}
          {goToNow ? (
            <Button variant="ghost" onClick={goToNow} offlineOk>
              {t('errors:boundary.goToNow')}
            </Button>
          ) : null}
        </div>
      ) : null}
      {request || time ? (
        <p
          data-slot="state-block-request"
          className="mt-2 max-w-[42ch] font-mono text-mono-s [overflow-wrap:anywhere] text-text-3"
        >
          {request}
          {time ? <span className="block">{time}</span> : null}
        </p>
      ) : null}
      {requestId || errorId || detail ? (
        <div
          data-slot="state-cause"
          className="mt-2 flex flex-col items-center gap-1 text-caption text-text-3"
        >
          {detail ? (
            <p
              data-slot="state-cause-line"
              className="m-0 max-w-[42ch] [overflow-wrap:anywhere] text-text-3"
            >
              {causeLine}
            </p>
          ) : null}
          {detail ? (
            <p className="m-0">
              <Button
                variant="link"
                className="h-auto text-caption"
                onClick={() => void detailCopy.copy(detail)}
                offlineOk
              >
                {t('common:ui.copy.detail')}
              </Button>{' '}
              <CopyStatus
                state={detailCopy.state}
                copied={t('common:ui.copy.copied')}
                failed={t('common:ui.copy.failed')}
                showFailure
              />
            </p>
          ) : null}
          {detail && detailCopy.state === 'failed' && detail !== causeLine ? (
            <p className="m-0 max-w-[42ch] font-mono text-mono-s [overflow-wrap:anywhere] whitespace-pre-line text-text-2 select-all">
              {detail}
            </p>
          ) : null}
          {requestId ? (
            <p className="m-0">
              {t('errors:requestId')}:{' '}
              <span className="font-mono text-mono-s text-text-2 select-all">
                {requestId}
              </span>
            </p>
          ) : null}
          {errorId ? (
            <div className="flex items-center gap-2">
              <span>
                {t('errors:boundary.errorId')}:{' '}
                <span className="font-mono text-mono-s text-text-2 select-all">
                  {errorId}
                </span>
              </span>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t('errors:boundary.copyErrorId')}
                onClick={() => void copyErrorId()}
                offlineOk
              >
                {copied ? (
                  <Check aria-hidden="true" />
                ) : (
                  <Copy aria-hidden="true" />
                )}
              </Button>
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}
