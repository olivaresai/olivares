// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// What this server's host refuses a session, said before a person meets it in a session that
// does not start: on the pages a new installation opens with, and where a second person is added.
// The reason and the setting that allows it are the engine's own words, those of its refusal.
import { useQuery } from '@tanstack/react-query'
import { TriangleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Notice } from '@/components/ui/notice'
import { useAuth } from '@/lib/auth/context'
import { postureApi, postureKeys, readPosture } from './api'
import './i18n'

/** What the engine can confine a session in, for a page that is not about it: asked only for who
 * may read the posture, no more than every few minutes because the read verifies the whole
 * ledger, and null while it is not known. */
function useConfinement() {
  const { activeTenant, can } = useAuth()
  const posture = useQuery({
    queryKey: postureKeys.posture(activeTenant),
    queryFn: ({ signal }) => postureApi.get({ tenant: activeTenant, signal }),
    enabled: !!activeTenant && can('audit:read'),
    staleTime: 5 * 60_000,
    refetchOnWindowFocus: false,
  })
  return readPosture(posture.data).confinement
}

function HostRefusal({
  title,
  body,
  remedy,
}: {
  title: string
  body: string
  remedy?: string
}) {
  const { t } = useTranslation('posture')
  return (
    <Notice tone="warn" icon={<TriangleAlert />}>
      <div className="flex min-w-0 flex-col gap-1 [overflow-wrap:anywhere]">
        <p className="font-medium text-text">{title}</p>
        <p>{body}</p>
        {remedy ? <p>{t('hostRefusal.remedy', { remedy })}</p> : null}
      </div>
    </Notice>
  )
}

/** No session starts on this server as it runs now. */
export function NoSessionStarts() {
  const { t } = useTranslation('posture')
  const confinement = useConfinement()
  if (confinement?.launches_refused)
    return (
      <HostRefusal
        title={t('hostRefusal.noSessionTitle')}
        body={t('confinement.refused', { reason: confinement.folder.reason })}
      />
    )
  if (confinement?.mounts?.state !== 'unanswered') return null
  return (
    <HostRefusal
      title={t('hostRefusal.noSessionTitle')}
      body={t('hostRefusal.noSession', { reason: confinement.mounts.reason })}
      remedy={confinement.mounts.remedy}
    />
  )
}

/** With two or more people, no session starts on this server as it runs now. */
export function SecondPersonStopsSessions() {
  const { t } = useTranslation('posture')
  const view = useConfinement()?.process_view
  if (view?.state !== 'refused') return null
  return (
    <HostRefusal
      title={t('hostRefusal.secondPersonTitle')}
      body={t('hostRefusal.secondPerson', { reason: view.reason })}
      remedy={view.remedy}
    />
  )
}
