// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { CircleCheck, ShieldAlert } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { currentLanguage } from '@/lib/i18n'
import { noticeMark, rememberNotice } from '@/lib/notify'
import type { LicenseStatusDTO } from './api'

type RenewalFacts = Pick<
  LicenseStatusDTO,
  'renewal' | 'renewal_warning' | 'instance_lease_until'
>

/**
 * The renewal of the instance lease of a license activated on this server: `failing` from the
 * first failed renewal while the lease runs, `refused` when the license service answered and said
 * no, `not_renewed` once the lease ended (paid routes then answer license_not_renewed). The
 * sentence is the engine's own (the same words `olivares license status` prints), shown as it
 * came; this component only localizes the words around it. Nothing renders without a state.
 */
export function LicenseRenewalNotice({ license }: { license: RenewalFacts }) {
  const { t } = useTranslation('console')
  const state = license.renewal
  if (!state) return null
  const end = license.instance_lease_until
    ? new Date(license.instance_lease_until)
    : null
  const when =
    end && !Number.isNaN(end.getTime())
      ? end.toLocaleString(currentLanguage(), {
          dateStyle: 'medium',
          timeStyle: 'short',
        })
      : null
  return (
    <div
      role="status"
      className="flex items-start gap-2 rounded-tile border border-warning/40 bg-warning/5 px-4 py-3 text-body text-warning"
      data-slot="license-renewal"
      data-state={state}
    >
      <ShieldAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
      <div className="min-w-0 flex-1">
        <p className="font-medium">
          {t(`license.renewal.states.${state}`, { defaultValue: state })}
        </p>
        {license.renewal_warning && <p>{license.renewal_warning}</p>}
        {when && (
          <p className="text-caption">
            {t(
              state === 'not_renewed'
                ? 'license.renewal.leaseEnded'
                : 'license.renewal.leaseEnds',
              { date: when },
            )}
          </p>
        )}
      </div>
    </div>
  )
}

type RenewedFacts = Pick<LicenseStatusDTO, 'renewed_by' | 'paid_through'>

/** The person's memory of the paid term they last saw on this page (lib/notify). */
const TERM_SEEN = 'license-term'

/**
 * «Renewed: paid through <date>», once: on a server that renews its license itself
 * (`renewed_by: service`), when the paid term moved past the one this person last saw here. The
 * first term a person sees is not a renewal, so it is only remembered; a later term is said once
 * and remembered, in the person's server-kept preferences, so it is not said again in another
 * browser either. A renewal by file says nothing here: its next term is a file to install
 * (`renewal_note`).
 */
export function LicenseRenewedNotice({ license }: { license: RenewedFacts }) {
  const { t } = useTranslation('console')
  const paid =
    license.renewed_by === 'service' ? license.paid_through : undefined
  const end = paid ? new Date(paid) : null
  const valid = end !== null && !Number.isNaN(end.getTime())
  const [renewed] = useState(() => {
    if (!valid || !paid) return false
    const seen = noticeMark(TERM_SEEN)
    const before = seen ? new Date(seen) : null
    return (
      end !== null &&
      before !== null &&
      !Number.isNaN(before.getTime()) &&
      end.getTime() > before.getTime()
    )
  })
  useEffect(() => {
    if (valid && paid) rememberNotice(TERM_SEEN, paid)
  }, [valid, paid])
  if (!renewed || !end) return null
  const when = end.toLocaleDateString(currentLanguage(), {
    dateStyle: 'medium',
  })
  return (
    <p
      role="status"
      className="flex items-start gap-2 rounded-tile border border-success/40 bg-success/5 px-4 py-3 text-body text-success"
      data-slot="license-renewed"
    >
      <CircleCheck className="mt-0.5 size-4 shrink-0" aria-hidden />
      {t('license.renewal.renewedThrough', { date: when })}
    </p>
  )
}
