// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import {
  useHeldEdition,
  useOpensAtEdition,
} from '@/features/console/commercial-edition'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import './i18n'

/** Continuing a session after its usage limit resets is Olivares AI Engineer
 * (EDITIONS U3): below it the engine answers a resume scheduled for the reset, and
 * the automatic setting turned on, with the usage row's refusal (core/api placedRoutes, key
 * usage). The console asks the edition held here as it asks of the usage view (minEdition). */
const RESUME_AT_RESET = { minEdition: 'engineer' } as const

/** Whether the edition held here continues a session after its usage limit resets. */
export function useResumeAtResetHeld(): boolean {
  return useOpensAtEdition()(RESUME_AT_RESET)
}

/** The automatic setting. Below Engineer it is shown only while it is on, so a setting
 * stored on can be turned off, and once off it leaves. */
export function LimitResumePreference({
  compact = false,
  className,
}: {
  compact?: boolean
  /** The row around the setting where its page draws one; drawn only with the setting. */
  className?: string
}) {
  const { t } = useTranslation('sessions')
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  const qc = useQueryClient()
  const key = [
    ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
    'limit-resume-settings',
  ]
  const { answered } = useHeldEdition()
  const allowed = answered && !!activeTenant && can('sessions:run:write')
  const held = useResumeAtResetHeld()
  const query = useQuery({
    queryKey: key,
    queryFn: ({ signal }) => agentOpsApi.limitResumeSettings({ signal }),
    enabled: allowed,
    retry: false,
  })
  // The tenant the box was ticked in travels with the choice (the privileged
  // hook also refuses a resume across tenants).
  const save = usePrivilegedMutation<
    { automatic: boolean; tenant: string | null },
    { automatic: boolean }
  >({
    stepUpAction: 'sessions',
    mutationFn: ({ automatic, tenant }, authority) =>
      agentOpsApi.setLimitResumeSettings(automatic, { tenant, ...authority }),
    mutationKey: key,
    successMessage: t('limit.settingsSaved'),
    onDone: (data) => qc.setQueryData(key, data),
  })
  if (!allowed) return null
  if (query.isError)
    return (
      <QueryErrorState error={query.error} retry={() => void query.refetch()} />
    )
  if (!query.data) return null
  if (!held && !query.data.automatic) return null
  const setting = (
    <label
      className={`flex min-h-7 items-center gap-2 ${compact ? 'text-caption' : 'text-body'}`}
    >
      <input
        type="checkbox"
        checked={query.data.automatic}
        disabled={save.isPending}
        onChange={(event) =>
          save.mutate({ automatic: event.target.checked, tenant: activeTenant })
        }
      />
      {t('limit.automatic')}
    </label>
  )
  return className ? <div className={className}>{setting}</div> : setting
}
