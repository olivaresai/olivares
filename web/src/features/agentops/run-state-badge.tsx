// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useTranslation } from 'react-i18next'
import { StatusShape } from '@/components/ui/status-chip'
import { cn } from '@/lib/utils'
import { runStateWord, type RunWordFacts } from './run-state-word'
import type { RunEventDTO } from '@/lib/api/sessions/types'
import './i18n'

/**
 * RunStateBadge — the operated-session lifecycle chip. Unlike the observe overlay's
 * cc_state (a cooperative-stream projection), this is the runtime's OWNED state machine
 * (it owns the process): pending → running ⇄ idle → stopped/failed → cleaned. A status
 * is a dot and a word, and a run that works has the shared ring of live work in place of the
 * dot; one that sleeps has the moon; `failed` is danger; terminal states are muted.
 */
const WARNING = {
  box: 'border-warning-line bg-warning-soft text-warning',
  dot: 'bg-warning',
}

const STYLE: Record<string, { box: string; dot: string }> = {
  pending: WARNING,
  queued: WARNING,
  running: {
    box: 'border-success-line bg-success-soft text-success',
    dot: 'bg-success',
  },
  idle: {
    box: 'border-border bg-muted text-muted-foreground',
    dot: 'bg-graphite-400',
  },
  stopped: {
    box: 'border-border bg-muted text-muted-foreground',
    dot: 'bg-graphite-400',
  },
  done: {
    box: 'border-border bg-muted text-muted-foreground',
    dot: 'bg-success',
  },
  failed: {
    box: 'border-danger-line bg-danger-soft text-danger',
    dot: 'bg-danger',
  },
  asleep: {
    box: 'border-border bg-muted text-muted-foreground',
    dot: 'bg-graphite-400',
  },
  cleaned: {
    box: 'border-border bg-transparent text-muted-foreground',
    dot: 'bg-graphite-400',
  },
  ended: {
    box: 'border-border bg-muted text-muted-foreground',
    dot: 'bg-graphite-400',
  },
}

export function RunStateBadge({
  run,
  ledger,
  className,
}: {
  run: Omit<RunWordFacts, 'run_ref'>
  /** The run's ledger, where the caller read it (`useRunLedger`): it tells Done from Stopped. */
  ledger?: readonly RunEventDTO[]
  className?: string
}) {
  const { t } = useTranslation('agentops')
  const key = runStateWord(run, ledger)
  const style = STYLE[key] ?? STYLE.idle
  // A queued start says where it stands among its person's own waiting starts and what it
  // waits for: in the title for a pointer, and as text a screen reader reads and a keyboard
  // reaches (the badge takes focus and shows the sentence while focused).
  const queue = key === 'queued' ? run.start_queue : undefined
  const queueText = queue
    ? t(`start_queue.${queue.waiting_for}`, { position: queue.position })
    : undefined
  return (
    <span
      title={queueText}
      tabIndex={queueText ? 0 : undefined}
      className={cn(
        'group inline-flex items-center gap-1.5 rounded-sm border px-1.5 py-0.5 text-caption font-medium whitespace-nowrap',
        queueText && 'focus-visible:whitespace-normal',
        style.box,
        className,
      )}
    >
      {key === 'running' ? (
        <StatusShape status="working" />
      ) : key === 'asleep' ? (
        <StatusShape status="asleep" />
      ) : (
        <span className={cn('size-1.5 rounded-full', style.dot)} aria-hidden />
      )}
      {t(`state.${key}`, { defaultValue: key })}
      {queueText ? (
        <span className="sr-only group-focus-visible:not-sr-only">
          {queueText}
        </span>
      ) : null}
    </span>
  )
}
