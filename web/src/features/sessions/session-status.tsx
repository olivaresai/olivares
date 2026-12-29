// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE GLYPH AND THE WORD OF A SESSION'S STATUS, DEFINED ONCE. The classifier
// (`sessionDisplayState`) says which one a session is in; this file says how each is
// drawn and named, for the Sessions list, Now, the palette and the Business cockpit.
//
// ⛔ THE SHAPE DIFFERS PER STATUS AND THE WORD IS ALWAYS THERE, so colour never carries a
//    state alone. The shapes and their colours are the shared ones (`StatusShape`). Nothing
//    here ever animates.
import type { HTMLAttributes } from 'react'
import { useTranslation } from 'react-i18next'
import { StatusChip, StatusShape } from '@/components/ui/status-chip'
import type { RunState } from '@/lib/api/sessions/types'
import type { SessionStatus } from './session-display-state'
import './i18n'
import '@/features/agentops/i18n'

/** The word of each status: the catalogs' existing words, pinned equal in every language
 * by `lib/i18n/session-state-words.test.ts`. */
const WORD_KEY: Record<SessionStatus, string> = {
  working: 'agentops:state.running',
  'needs-you': 'sessions:list.group.attention',
  done: 'agentops:state.done',
  failed: 'agentops:state.failed',
  paused: 'agentops:state.paused',
  asleep: 'sessions:sleep.state',
  idle: 'agentops:state.idle',
}

/** The word of a status, in the person's language. A run that has not started says Pending. */
export function useStatusWord(): (
  status: SessionStatus,
  runState?: RunState,
) => string {
  const { t } = useTranslation(['sessions', 'agentops'])
  return (status, runState) =>
    t(runState === 'pending' ? 'agentops:state.pending' : WORD_KEY[status])
}

export function SessionStatusMark({
  status,
  decorative = false,
  className,
}: {
  status: SessionStatus
  /** Beside the word it draws: out of the accessibility tree, since the word names it. */
  decorative?: boolean
  className?: string
}) {
  const word = useStatusWord()(status)
  const name = decorative ? {} : { role: 'img', 'aria-label': word }
  return (
    <StatusShape
      status={status}
      data-status={status}
      className={className}
      {...name}
    />
  )
}

/** The status as its shape and its word on one line. */
export function SessionStatusChip({
  status,
  children,
  className,
  ...props
}: HTMLAttributes<HTMLSpanElement> & {
  status: SessionStatus
  /** The word, where the caller has a closer one than the status's own. */
  children?: string
}) {
  const word = useStatusWord()(status)
  return (
    <StatusChip status={status} className={className} {...props}>
      {children ?? word}
    </StatusChip>
  )
}
