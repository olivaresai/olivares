// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A SESSION'S STATE AS ONE SHAPE. A narrow thread header says the state with the shape of its
// status (`SessionStatusMark`) and carries the state's WORD as the shape's name, so colour never
// says it alone. The words are the existing state words (the run's own, else the observed one),
// so a state has one name wherever it is shown. Nothing here ever animates, so a page of running
// sessions is still.
import { useTranslation } from 'react-i18next'
import { runStateWord } from '@/features/agentops/run-state-word'
import { cn } from '@/lib/utils'
import { primaryRun, type UnifiedSession } from './provenance'
import { sessionDisplayState } from './session-display-state'
import { SessionStatusMark } from './session-status'
import './i18n'
import '@/features/agentops/i18n'

export function StateDot({
  session,
  className,
}: {
  session: UnifiedSession
  className?: string
}) {
  const { t } = useTranslation(['sessions', 'agentops'])
  const display = sessionDisplayState(session)
  const run = primaryRun(session.runs)
  const word = display.runState
    ? t(`agentops:state.${run ? runStateWord(run) : display.runState}`, {
        defaultValue: String(display.runState),
      })
    : display.observedState
      ? t(`sessions:state.${display.observedState}`, {
          defaultValue: String(display.observedState),
        })
      : ''
  return (
    <span
      role="img"
      aria-label={word}
      title={word}
      data-tone={display.tone}
      className={cn('inline-flex shrink-0 items-center', className)}
    >
      <SessionStatusMark status={display.status} decorative />
    </span>
  )
}
