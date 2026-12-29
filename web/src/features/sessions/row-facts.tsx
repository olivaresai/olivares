// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE TWO FIGURES A WORKING SESSION'S ROW TAKES FROM ITS OWN RECORD: the lines it added and
// removed, and how full its context is. The list of runs carries neither, so a row of the wide
// list asks for them, once for both, at a slow pace and only while its session works. A figure
// the tool did not report is left out.
import { useTranslation } from 'react-i18next'
import { readsNativeRecord } from '@/features/agentops/provider-contract'
import { launchedByAnother } from '@/features/agentops/run-state-word'
import type { RunDTO } from '@/lib/api/sessions/types'
import { formatInt, formatPercent } from '@/lib/format'
import { cn } from '@/lib/utils'
import { NEARLY_FULL, useRunActivity } from './context-ring'
import './i18n'

const ROW_READ_MS = 30_000

/** Whether this row reads its session's record: the person's own session, while it lives. */
export function rowReadsRecord(
  run: RunDTO | undefined,
  viewerId: string | undefined,
): run is RunDTO {
  return (
    !!run &&
    !!viewerId &&
    (run.state === 'running' || run.state === 'idle') &&
    readsNativeRecord(run) &&
    !launchedByAnother(run, viewerId)
  )
}

/** «+120 −8», once the session changed a file. */
export function RowLines({ run }: { run: RunDTO }) {
  const { t } = useTranslation('sessions')
  const { data } = useRunActivity(run, ROW_READ_MS)
  let added = 0
  let removed = 0
  for (const file of data?.files ?? []) {
    // A new file had no lines to remove: it counts the lines it now holds.
    added += file.created ? Math.max(file.added - file.removed, 0) : file.added
    removed += file.created ? 0 : file.removed
  }
  if (added === 0 && removed === 0) return null
  return (
    <span
      data-testid="rail-cell-lines"
      className="inline-flex shrink-0 gap-1 tabular-nums"
    >
      <span className="sr-only">{t('activity.lines', { added, removed })}</span>
      <span aria-hidden="true" className="text-ok">
        +{formatInt(added)}
      </span>
      <span aria-hidden="true" className="text-bad">
        −{formatInt(removed)}
      </span>
    </span>
  )
}

/** «62% of window», in the warning ink once the tool is about to compact or stop. */
export function RowContext({ run }: { run: RunDTO }) {
  const { t } = useTranslation('sessions')
  const { data } = useRunActivity(run, ROW_READ_MS)
  if (!data?.context_window || data.context_percent == null) return null
  const percent = Math.min(100, Math.max(0, data.context_percent))
  return (
    <span
      data-testid="rail-cell-context"
      className={cn('truncate', percent >= NEARLY_FULL && 'text-warn')}
    >
      {t('agentView.ofWindow', {
        percent: formatPercent(percent, { digits: 0 }),
      })}
    </span>
  )
}
