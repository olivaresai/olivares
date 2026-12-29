// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { BoxedList } from '@/components/ui/boxed-list'
import { Button } from '@/components/ui/button'
import { DisabledReason } from '@/components/ui/disabled-reason'
import { Input } from '@/components/ui/input'
import { Spinner } from '@/components/ui/spinner'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { http, type RequestOptions } from '@/lib/api'
import type { components } from '@/lib/api/openapi.gen'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { SettingsRow } from './settings-row'

// THE INVITATIONS POLICY (Administration, area 4954 V5): how many days an onboarding invitation
// stays valid. Deployment-wide, system administration, the configured step-up on write; the
// engine refuses anything but 1 to 30.
type InvitationSettings = components['schemas']['InvitationSettings']
export const invitationPolicyApi = {
  get: () => http.get<InvitationSettings>('/v1/system/invitations'),
  save: (
    choice: InvitationSettings,
    authority: Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.put<InvitationSettings>('/v1/system/invitations', choice, authority),
}

const MIN_DAYS = 1
const MAX_DAYS = 30

export function InvitationPolicy() {
  const { t } = useTranslation('settings')
  const { activeTenant, principal } = useAuth()
  const key = [
    'settings',
    'invitations',
    activeTenant,
    principal?.actor,
  ] as const
  const qc = useQueryClient()
  const query = useQuery({
    queryKey: key,
    queryFn: () => invitationPolicyApi.get(),
    retry: false,
  })
  const [draft, setDraft] = useState<number | null>(null)
  const save = usePrivilegedMutation<InvitationSettings, InvitationSettings>({
    stepUpAction: 'settings',
    mutationFn: invitationPolicyApi.save,
    successMessage: t('invitations.saved'),
    onDone: (state) => {
      qc.setQueryData(key, state)
      setDraft(null)
    },
  })
  if (query.isPending) return <Spinner />
  if (query.isError)
    return (
      <QueryErrorState error={query.error} retry={() => void query.refetch()} />
    )
  const days = draft ?? query.data.ttl_days
  const valid = Number.isInteger(days) && days >= MIN_DAYS && days <= MAX_DAYS
  return (
    <form
      className="flex max-w-form flex-col gap-4"
      onSubmit={(event) => {
        event.preventDefault()
        if (valid) save.mutate({ ttl_days: days })
      }}
    >
      <section
        aria-labelledby="invitations-policy"
        className="flex flex-col gap-2"
      >
        <h2
          id="invitations-policy"
          className="text-body-l font-semibold text-text"
        >
          {t('invitations.group')}
        </h2>
        <BoxedList>
          <SettingsRow
            name={t('invitations.days')}
            description={t('invitations.hint')}
            descriptionId="invitations-days-hint"
            error={save.error}
            control={
              <Input
                aria-label={t('invitations.days')}
                className="w-28"
                type="number"
                min={MIN_DAYS}
                max={MAX_DAYS}
                step={1}
                required
                value={Number.isFinite(days) ? days : ''}
                aria-describedby="invitations-days-hint"
                aria-invalid={!valid}
                onChange={(event) => setDraft(event.target.valueAsNumber)}
              />
            }
          />
        </BoxedList>
      </section>
      <DisabledReason
        mode="native"
        disabled={!valid}
        reason={t('invitations.hint')}
      >
        <Button
          type="submit"
          className="self-start"
          disabled={save.isPending || !valid}
        >
          {t('tracing.apply')}
        </Button>
      </DisabledReason>
    </form>
  )
}
