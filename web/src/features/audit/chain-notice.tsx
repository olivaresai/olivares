// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE LEDGER'S STANDING NOTICE: «Chain verified · attested through entry N by the
// checkpoint of …». It is the engine's verdict (GET /v1/audit/verify, which reads and
// records nothing), never a check made here. It says nothing while the read is pending,
// fails or finds no entry: the Verify chain dialog beside it shows those answers in full.
//
// What it names is what a signed checkpoint attests: every entry up to latest_attested_seq,
// and the time that checkpoint was written. Every entry carries its own signature as well;
// a ledger with no checkpoint yet is «no signed checkpoint yet», the word `olivares audit
// verify` gives it (unattested), and never «no entry signed», which was false.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { StatusChip } from '@/components/ui/status-chip'
import { auditApi } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/query'
import { useAuth } from '@/lib/auth/context'
import { formatDateTime } from '@/lib/format'
import './i18n'

export function ChainNotice() {
  const { t } = useTranslation('audit')
  const { activeTenant } = useAuth()
  // The same entry the Verify chain dialog reads: one verification serves both.
  const verify = useQuery({
    queryKey: queryKeys.audit.verify(activeTenant),
    queryFn: () => auditApi.verify(),
    staleTime: 5 * 60_000,
    refetchOnWindowFocus: false,
  })
  const report = verify.data
  if (!report || report.chain.checked === 0) return null
  if (!report.ok) {
    return (
      <p role="status" data-slot="chain-notice">
        <StatusChip tone="bad" className="whitespace-normal">
          {t('verify.invalid')}
        </StatusChip>
      </p>
    )
  }
  const cps = report.checkpoints
  const words =
    cps.status !== 'ok'
      ? t('notice.pending')
      : cps.latest_attested_at
        ? t('notice.signedAt', {
            seq: cps.latest_attested_seq,
            time: formatDateTime(cps.latest_attested_at),
          })
        : t('notice.attested', { seq: cps.latest_attested_seq })
  return (
    <p role="status" data-slot="chain-notice">
      {/* A sentence, not a state word: it takes a second line on a phone. */}
      <StatusChip tone="ok" className="whitespace-normal">
        {words}
      </StatusChip>
    </p>
  )
}
