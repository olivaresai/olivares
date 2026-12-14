// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE STORED CONTROLS NOTICE: on every page, an administrator reads each control stored under
// Olivares AI Business that this build cannot enforce and therefore refuses (the login posture,
// a managed SCIM target, tool pins, policies assigned to a department, required recording,
// decoy credentials): what it refuses, and the two ways out: install the edition, or lift it.
// The lift lists what is stored, asks for confirmation and is recorded. Nothing is drawn for
// anyone who is not an administrator, nor where the build enforces the control.
import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ShieldAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Notice } from '@/components/ui/notice'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import {
  isStoredControl,
  restrictionsApi,
  STORED_CONTROLS,
  type RestrictionView,
} from './api'
import './i18n'

type StoredControlKey = (typeof STORED_CONTROLS)[number]
type LiftVars = { tenant: string | null; control: StoredControlKey }

/** StoredControlsNotice — mounted by the app shell above every page. */
export function StoredControlsNotice() {
  const { t } = useTranslation('restrictions')
  const { activeTenant, can } = useAuth()
  const admin = can('tenant:admin') || can('system:admin')
  const [open, setOpen] = useState<StoredControlKey | null>(null)
  const key = ['restrictions', activeTenant, 'list'] as const
  const query = useQuery({
    queryKey: key,
    queryFn: ({ signal }) => restrictionsApi.list({ signal }),
    enabled: admin && !!activeTenant,
    retry: false,
  })
  const lift = usePrivilegedMutation<LiftVars, RestrictionView>({
    stepUpAction: 'policies',
    mutationFn: ({ tenant, control }, authority) =>
      restrictionsApi.liftControl(control, { tenant, ...authority }),
    mutationKey: key,
    successMessage: t('controls.liftedToast'),
    invalidateKeys: (_data, { tenant }) => [['restrictions', tenant]],
    onDone: () => setOpen(null),
  })
  // A failed read draws nothing: this notice is advice to an administrator, never a gate.
  if (!admin || !query.data) return null
  const inForce = query.data.restrictions.filter(
    (v) => isStoredControl(v.restriction) && v.in_force && !v.edition_in_force,
  )
  if (inForce.length === 0) return null
  const current = inForce.find((v) => v.restriction === open)
  return (
    <div
      className="flex shrink-0 flex-col gap-2 border-b border-warning/30 px-4 py-2"
      data-slot="stored-controls-notice"
    >
      {inForce.map((v) => (
        <Notice
          key={v.restriction}
          tone="warn"
          icon={<ShieldAlert aria-hidden className="size-4" />}
          action={
            <Button
              size="sm"
              variant="outline"
              onClick={() => setOpen(v.restriction as StoredControlKey)}
            >
              {t('controls.liftAction')}
            </Button>
          }
        >
          <p>{t(`controls.${v.restriction}.inForce`)}</p>
          <p>{t('controls.waysOut')}</p>
        </Notice>
      ))}
      <ConfirmDialog
        open={!!current}
        onOpenChange={(next) => {
          if (!next) setOpen(null)
        }}
        tone="danger"
        title={current ? t(`controls.${current.restriction}.title`) : ''}
        description={current ? t(`controls.${current.restriction}.lift`) : ''}
        confirmLabel={t('controls.confirm')}
        pending={lift.isPending}
        onConfirm={() => {
          if (current)
            lift.mutate({
              tenant: activeTenant,
              control: current.restriction as StoredControlKey,
            })
        }}
      >
        <div className="space-y-2 text-body">
          <p className="font-medium">{t('controls.storedTitle')}</p>
          <ul className="max-h-60 space-y-1 overflow-y-auto">
            {(current?.stored ?? []).map((item) => (
              <li key={`${item.kind}:${item.ref}:${item.name ?? ''}`}>
                <span className="font-medium">
                  {t(`storedKind.${item.kind}`, { defaultValue: item.kind })}
                </span>
                {': '}
                <span className="font-mono break-all">{item.ref}</span>
                {item.name ? ` (${item.name})` : ''}
              </li>
            ))}
          </ul>
          <p className="text-text-2">
            {/* The login posture's lift clears what is stored; every other lift keeps it. */}
            {current?.restriction === 'login-posture'
              ? t('controls.loginPostureOneWay')
              : t('controls.oneWay')}
          </p>
        </div>
      </ConfirmDialog>
    </div>
  )
}
