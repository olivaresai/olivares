// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// TOTP second factor — the account's own factor . Enrolment shows the QR
// and the base32 secret exactly once, activation proves possession with the
// app's code, and the recovery codes are revealed once with an explicit "I
// saved them" gate: after that nobody can read them again, by design. TOTP is
// an additional factor, never a replacement — passkeys/PIV remain the AAL3
// paths, and removing this factor demands one.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionCard } from '@/features/_intel'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { KvList, KvRow } from '@/components/ui/kv'
import { useAuth } from '@/lib/auth/context'
import { formatDateTime } from '@/lib/format'
import { identityKeys, totpApi } from './api'
import { TOTPSetup, totpErrorMessage } from './totp-setup'

export function TOTPTab() {
  return (
    <div className="flex flex-col gap-6">
      <TOTPStatusSection />
      <TOTPPolicySection />
    </div>
  )
}

function TOTPStatusSection() {
  const { t } = useTranslation(['identity', 'common'])
  const qc = useQueryClient()
  const { activeTenant } = useAuth()
  const status = useQuery({
    queryKey: identityKeys.totp(activeTenant),
    queryFn: () => totpApi.status(),
  })

  const [error, setError] = useState<string | null>(null)
  const [confirmRemove, setConfirmRemove] = useState(false)

  const removeMutation = useMutation({
    mutationFn: () => totpApi.remove(),
    onSuccess: () => {
      setConfirmRemove(false)
      setError(null)
      void qc.invalidateQueries({ queryKey: identityKeys.totp(activeTenant) })
    },
    onError: (err) => setError(totpErrorMessage(err, t)),
  })

  const enrolled = status.data?.enrolled ?? false

  return (
    <SectionCard
      title={t('identity:totp.title')}
      description={t('identity:totp.description')}
    >
      {status.isLoading ? (
        <p className="text-body text-muted-foreground">
          {t('common:states.loading')}
        </p>
      ) : status.isError ? (
        <p className="text-body text-danger" role="alert">
          {t('identity:totp.loadFailed')}
        </p>
      ) : (
        <>
          <KvList>
            <KvRow label={t('identity:totp.state')}>
              <Badge variant={enrolled ? 'success' : 'neutral'}>
                {enrolled
                  ? t('identity:totp.enrolled')
                  : t('identity:totp.notEnrolled')}
              </Badge>
            </KvRow>
            {enrolled && status.data ? (
              <>
                <KvRow label={t('identity:totp.algorithm')}>
                  {status.data.algorithm} · {status.data.digits} ·{' '}
                  {t('identity:totp.everySeconds', {
                    period: status.data.period ?? 30,
                  })}
                </KvRow>
                <KvRow label={t('identity:totp.activatedAt')}>
                  {formatDateTime(status.data.activated_at)}
                </KvRow>
                <KvRow label={t('identity:totp.recoveryRemaining')}>
                  {t('identity:totp.recoveryCount', {
                    count: status.data.recovery_codes_remaining,
                  })}
                </KvRow>
              </>
            ) : null}
          </KvList>

          <TOTPSetup
            startLabel={
              enrolled ? t('identity:totp.replace') : t('identity:totp.enrol')
            }
            doneLabel={t('identity:totp.savedCodes')}
            onActivated={() =>
              void qc.invalidateQueries({
                queryKey: identityKeys.totp(activeTenant),
              })
            }
            beside={
              enrolled ? (
                confirmRemove ? (
                  <Button
                    variant="destructive"
                    onClick={() => removeMutation.mutate()}
                    disabled={removeMutation.isPending}
                  >
                    {t('identity:totp.confirmRemove')}
                  </Button>
                ) : (
                  <Button
                    variant="outline"
                    onClick={() => setConfirmRemove(true)}
                  >
                    {t('identity:totp.remove')}
                  </Button>
                )
              ) : null
            }
          />

          {error ? (
            <p className="mt-3 text-body text-danger" role="alert">
              {error}
            </p>
          ) : null}
        </>
      )}
    </SectionCard>
  )
}

function TOTPPolicySection() {
  const { t } = useTranslation(['identity', 'common'])
  const { can } = useAuth()
  const qc = useQueryClient()
  const { activeTenant } = useAuth()
  const allowed = can('system:admin')

  const policy = useQuery({
    queryKey: identityKeys.totpPolicy(activeTenant),
    queryFn: () => totpApi.policy(),
    enabled: allowed,
  })

  const [confirmOn, setConfirmOn] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const setMutation = useMutation({
    mutationFn: (on: boolean) => totpApi.setPolicy(on),
    onSuccess: () => {
      setConfirmOn(false)
      setError(null)
      void qc.invalidateQueries({
        queryKey: identityKeys.totpPolicy(activeTenant),
      })
    },
    onError: (err) => setError(totpErrorMessage(err, t)),
  })

  if (!allowed) return null
  const on = policy.data?.require_for_admins ?? false

  return (
    <SectionCard
      title={t('identity:totp.policyTitle')}
      description={t('identity:totp.policyDescription')}
    >
      {policy.isLoading ? (
        <p className="text-body text-muted-foreground">
          {t('common:states.loading')}
        </p>
      ) : policy.isError ? (
        <p className="text-body text-danger" role="alert">
          {t('identity:totp.loadFailed')}
        </p>
      ) : (
        <>
          <KvList>
            <KvRow label={t('identity:totp.policyState')}>
              <Badge variant={on ? 'success' : 'neutral'}>
                {on
                  ? t('identity:totp.policyOn')
                  : t('identity:totp.policyOff')}
              </Badge>
            </KvRow>
          </KvList>
          <div className="mt-3 flex flex-wrap gap-2">
            {on ? (
              <Button
                variant="outline"
                onClick={() => setMutation.mutate(false)}
                disabled={setMutation.isPending}
              >
                {t('identity:totp.policyDisable')}
              </Button>
            ) : confirmOn ? (
              <Button
                variant="primary"
                onClick={() => setMutation.mutate(true)}
                disabled={setMutation.isPending}
              >
                {t('identity:totp.policyConfirmOn')}
              </Button>
            ) : (
              <Button
                variant="primary"
                onClick={() => setConfirmOn(true)}
                disabled={setMutation.isPending}
              >
                {t('identity:totp.policyEnable')}
              </Button>
            )}
          </div>
          <p className="mt-2 text-caption text-muted-foreground">
            {t('identity:totp.policyAal3Note')}
          </p>
          {error ? (
            <p className="mt-2 text-body text-danger" role="alert">
              {error}
            </p>
          ) : null}
        </>
      )}
    </SectionCard>
  )
}
