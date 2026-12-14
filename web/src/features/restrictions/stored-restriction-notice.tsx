// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE STORED RESTRICTION NOTICE: where folders or providers are listed, an administrator reads
// that a restriction the organization stored under an edition keeps holding without its
// license, and the two ways out: install the license, or lift it. The lift says beforehand
// what opens and to whom, asks for confirmation, and is recorded. Under the edition, and for
// anyone who is not an administrator, nothing is drawn.
import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ShieldAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Notice } from '@/components/ui/notice'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { restrictionsApi, type RestrictionView } from './api'
import './i18n'

type RestrictionKind = 'folders' | 'providers'

const restrictionKeys = {
  view: (tenant: string | null, kind: RestrictionKind) =>
    ['restrictions', tenant, kind] as const,
}

type LiftVars = { tenant: string | null }

/** StoredRestrictionNotice — mounted by the folders and providers panes for administrators. */
export function StoredRestrictionNotice({ kind }: { kind: RestrictionKind }) {
  const { t } = useTranslation('restrictions')
  const { activeTenant } = useAuth()
  const qc = useQueryClient()
  const [open, setOpen] = useState(false)
  const key = restrictionKeys.view(activeTenant, kind)
  const query = useQuery({
    queryKey: key,
    queryFn: ({ signal }) => restrictionsApi.get(kind, { signal }),
    retry: false,
  })
  const done = (data: RestrictionView) => {
    qc.setQueryData(key, data)
    setOpen(false)
  }
  // One mutation per restriction, each naming the step-up act it asks for. What the lift
  // opens is listed by the pane under the notice: its tenant's reads again.
  const liftFolders = usePrivilegedMutation<LiftVars, RestrictionView>({
    stepUpAction: 'folders',
    mutationFn: ({ tenant }, authority) =>
      restrictionsApi.lift('folders', { tenant, ...authority }),
    mutationKey: key,
    successMessage: t('lifted_toast'),
    invalidateKeys: (_data, { tenant }) => [['agentops', tenant]],
    onDone: done,
  })
  const liftProviders = usePrivilegedMutation<LiftVars, RestrictionView>({
    stepUpAction: 'providers',
    mutationFn: ({ tenant }, authority) =>
      restrictionsApi.lift('providers', { tenant, ...authority }),
    mutationKey: key,
    successMessage: t('lifted_toast'),
    invalidateKeys: (_data, { tenant }) => [['providers', tenant]],
    onDone: done,
  })
  const lift = kind === 'folders' ? liftFolders : liftProviders
  const view = query.data
  // A failed read draws nothing: the pane under it says its own state, and this notice is
  // advice to an administrator, never a gate.
  if (!view || view.edition_in_force) return null
  if (view.lifted)
    return (
      <Notice icon={<ShieldAlert aria-hidden className="size-4" />}>
        {t(`${kind}.lifted`)}
      </Notice>
    )
  if (!view.in_force) return null
  const opens = view.opens.filter((item) => item.people.length > 0)
  return (
    <>
      <Notice
        tone="warn"
        icon={<ShieldAlert aria-hidden className="size-4" />}
        action={
          <Button size="sm" variant="outline" onClick={() => setOpen(true)}>
            {t('liftAction')}
          </Button>
        }
      >
        <p>{t(`${kind}.inForce`)}</p>
        <p>{t('waysOut')}</p>
      </Notice>
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        tone="danger"
        title={t(`dialogTitle.${kind}`)}
        description={t(`dialogDescription.${kind}`)}
        confirmLabel={t('confirm')}
        pending={lift.isPending}
        onConfirm={() => lift.mutate({ tenant: activeTenant })}
      >
        <div className="space-y-2 text-body">
          <p className="font-medium">{t('opensTitle')}</p>
          {opens.length === 0 ? (
            <p>{t('opensNothing')}</p>
          ) : (
            <ul className="max-h-60 space-y-1 overflow-y-auto">
              {opens.map((item) => (
                <li key={`${item.kind}:${item.ref}`}>
                  <span className="font-medium">
                    {t(`kind.${item.kind}`)}: {item.name || item.ref}
                  </span>
                  {' — '}
                  {item.people
                    .map(
                      (person) =>
                        `${person.name || person.email || person.user_id} (${t(`access.${person.access}`)})`,
                    )
                    .join(', ')}
                </li>
              ))}
            </ul>
          )}
          <p className="text-text-2">{t('oneWay')}</p>
        </div>
      </ConfirmDialog>
    </>
  )
}
