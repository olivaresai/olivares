// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { Waypoints } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Notice } from '@/components/ui/notice'
import { useAuth } from '@/lib/auth/context'
import { consoleApi, consoleKeys, type LicenseStatusDTO } from './api'

/** The settings that name a NATS configuration (GET /v1/console/config/effective). */
const NATS_SETTINGS = ['OLIVARES_DURABLE_BUS_CONFIG', 'OLIVARES_BUS_CONFIG']

/**
 * NATS is configured and this process delivers its events inside itself: its bus snapshot has
 * no `bridge`, which a server on NATS always reports, connected or not. The license is named as
 * the cause only when its own status says so; between turning NATS on and the restart the same
 * two facts hold with a good license, and then the restart is all there is to do. The engine's
 * own sentence about a renewal is LicenseRenewalNotice's, above. A read that fails says nothing
 * here: Operations › Health shows both reads with their errors.
 */
export function LicenseEventsNotice({
  license,
}: {
  license: Pick<LicenseStatusDTO, 'status'>
}) {
  const { t } = useTranslation('console')
  const { can } = useAuth()
  const config = useQuery({
    queryKey: consoleKeys.effectiveConfig(),
    queryFn: () => consoleApi.effectiveConfig(),
    enabled: can('system:admin'),
    retry: false,
  })
  const configured =
    config.data?.entries.some((entry) => NATS_SETTINGS.includes(entry.key)) ===
    true
  const bus = useQuery({
    queryKey: consoleKeys.busSnapshot(),
    queryFn: () => consoleApi.busSnapshot(),
    enabled: configured,
    retry: false,
  })
  if (!configured || !bus.data || bus.data.bridge) return null
  const cause =
    license.status === 'expired' || license.status === 'none'
      ? license.status
      : 'restart'
  return (
    <Notice
      tone="warn"
      icon={<Waypoints />}
      role="status"
      data-slot="license-events"
      data-cause={cause}
    >
      <p className="font-medium">{t('license.events.title')}</p>
      <p>{t(`license.events.${cause}`)}</p>
    </Notice>
  )
}
