// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// How full a session's context is, as a filled wedge beside send. The figures
// are the side pane's Activity: the same query, so an open pane asks once. A tool that
// reports no window draws nothing.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { readsNativeRecord } from '@/features/agentops/provider-contract'
import { launchedByAnother } from '@/features/agentops/run-state-word'
import type { RunDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { formatInt, formatPercent } from '@/lib/format'
import { cn } from '@/lib/utils'
import './i18n'

// A WEDGE, NEVER AN ARC: a short round-capped arc on a faint track is the shape of a
// loading spinner, so an ended session at 10% read as still loading. A stroke as wide as
// the circle's diameter, centred on half the radius, fills the sector from the centre.
const RADIUS = 4
const CIRCUMFERENCE = 2 * Math.PI * RADIUS
/** From here the ring warns: the tool compacts or stops soon. */
export const NEARLY_FULL = 80

/** What the session's own record says of it (the side pane's Activity): one query for
 * the ring, the pane and the composer's model, asked only where that record is read. A list
 * of sessions asks at a slower pace: each answer reads a whole record. */
export function useRunActivity(run: RunDTO, everyMs = 5000) {
  const { activeTenant, principal } = useAuth()
  return useQuery({
    queryKey: [
      ...agentOpsKeys.runActivity(activeTenant, run.run_ref),
      run.state,
    ],
    queryFn: ({ signal }) => agentOpsApi.activity(run.run_ref, { signal }),
    // Asked only where the Activity tab is shown: the engine refuses the read of any
    // other record, so that session draws no ring. Another person's record is theirs (the
    // engine answers 404, readsContent), and is not asked either.
    enabled:
      readsNativeRecord(run) && !launchedByAnother(run, principal?.user_id),
    // Never borrow usage from another session or organization.
    refetchInterval: (query) =>
      !query.state.error && (run.state === 'running' || run.state === 'idle')
        ? everyMs
        : false,
    ...(everyMs > 5000 ? { staleTime: everyMs } : {}),
  })
}

export function ContextRing({ run }: { run: RunDTO }) {
  const { t } = useTranslation('sessions')
  const { data, isError } = useRunActivity(run)
  if (isError || !data?.context_window || data.context_percent == null)
    return null
  const percent = Math.min(100, Math.max(0, data.context_percent))
  const label = t('activity.contextUsage', {
    tokens: formatInt(data.context_tokens),
    percent: formatPercent(data.context_percent, { digits: 1 }),
    window: formatInt(data.context_window),
  })
  return (
    <span
      role="img"
      aria-label={label}
      title={label}
      data-testid="composer-context"
      className={cn(
        'inline-flex h-8 shrink-0 items-center justify-center gap-1 text-caption tabular-nums',
        percent >= NEARLY_FULL ? 'text-warning' : 'text-muted-foreground',
      )}
    >
      <svg viewBox="0 0 18 18" className="size-[18px] -rotate-90" aria-hidden>
        <circle
          cx="9"
          cy="9"
          r={2 * RADIUS}
          fill="currentColor"
          fillOpacity={0.25}
        />
        <circle
          data-part="value"
          cx="9"
          cy="9"
          r={RADIUS}
          fill="none"
          stroke="currentColor"
          strokeWidth={2 * RADIUS}
          strokeDasharray={CIRCUMFERENCE}
          strokeDashoffset={CIRCUMFERENCE * (1 - percent / 100)}
        />
      </svg>
      <span aria-hidden>{formatPercent(percent, { digits: 0 })}</span>
    </span>
  )
}
