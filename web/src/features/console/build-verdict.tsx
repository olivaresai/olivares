// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SIGNED-BUILD LINE OF THE EDITION PAGE: the engine's own verdict on the installed signed
// evidence of the program that runs this server (the `engine` row of GET
// /v1/attestation/components, the read the supply chain page makes, under the same permission
// and the same query key). The console verifies nothing itself: it says the engine's status and,
// for a verified build, which key signed it, else why it is not verified. Where the verdict was
// not read (no permission, the read refused or unwired, an answer without the engine's row) the
// line says only that releases are signed, which claims nothing of this build.
import { useQuery } from '@tanstack/react-query'
import { BadgeCheck, ShieldAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { attestationApi, attestationKeys } from '@/features/attestation/api'
import type { EvidenceComponent } from '@/features/attestation/types'
import { useAuth } from '@/lib/auth/context'
import '@/features/attestation/i18n'

const VERIFIED = new Set(['verified_rehearsal', 'verified_production'])

export function BuildVerdict() {
  const { t } = useTranslation(['console', 'attestation'])
  const { activeTenant, can } = useAuth()
  const canRead = can('observability:attestation:read')
  const query = useQuery({
    queryKey: attestationKeys.components(activeTenant),
    queryFn: ({ signal }) => attestationApi.components(signal),
    enabled: canRead && !!activeTenant,
  })
  if (canRead && query.isPending) return null
  const engine: EvidenceComponent | undefined = Array.isArray(
    query.data?.components,
  )
    ? query.data.components.find((c) => c.kind === 'engine')
    : undefined
  if (!engine)
    return <p className="text-caption">{t('console:license.signedRelease')}</p>
  const verified = VERIFIED.has(engine.status)
  const Icon = verified ? BadgeCheck : ShieldAlert
  // Evidence that does not match is the alarm; evidence not read or not verifiable (a build
  // from source, an installation without its release identity) is worth noticing, no more.
  const tone = verified
    ? 'text-success'
    : engine.status === 'mismatch'
      ? 'text-danger'
      : 'text-warning'
  // The status is a word beside its icon, never a color alone; a verified build names the key
  // that signed it (the channel of the release it is), any other answer says why.
  const detail = verified
    ? t(
        engine.status === 'verified_rehearsal'
          ? 'attestation:supply.channel.rehearsal'
          : 'attestation:supply.channel.production',
      )
    : t(`attestation:supply.reason.${engine.reason}`)
  return (
    <p
      className="flex flex-wrap items-center justify-end gap-1 text-caption"
      data-testid="build-verdict"
      data-status={engine.status}
    >
      <Icon aria-hidden="true" className={`size-3.5 ${tone}`} />
      <span className="text-text">
        {t(`attestation:supply.status.${engine.status}`)}
      </span>
      <span aria-hidden="true">·</span>
      <span>{detail}</span>
    </p>
  )
}
