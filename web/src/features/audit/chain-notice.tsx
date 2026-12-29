// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE LEDGER'S STANDING NOTICE: «Chain verified · attested through entry N by the
// checkpoint of …», with «Check it now» beside it. It is the engine's verdict (GET
// /v1/audit/verify, which reads and records nothing), never a check made here. A check that
// is running or that failed says so in the verdict's place, so an old verdict is never read
// as the answer to a new check; a ledger with no entry has nothing to check and no notice.
//
// What it names is what a signed checkpoint attests: every entry up to latest_attested_seq,
// and the time that checkpoint was written. Every entry carries its own signature as well;
// a ledger with no checkpoint yet is «no signed checkpoint yet», the word `olivares audit
// verify` gives it (unattested), and never «no entry signed», which was false.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { StatusChip } from '@/components/ui/status-chip'
import { auditApi } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/query'
import { useAuth } from '@/lib/auth/context'
import { formatDateTime } from '@/lib/format'
import './i18n'

export function ChainNotice() {
  const { t } = useTranslation(['audit', 'common'])
  const { activeTenant } = useAuth()
  // The same entry the Verify chain dialog reads: one verification serves both.
  const verify = useQuery({
    queryKey: queryKeys.audit.verify(activeTenant),
    queryFn: () => auditApi.verify(),
    staleTime: 5 * 60_000,
    refetchOnWindowFocus: false,
  })
  const report = verify.data
  if (report?.chain.checked === 0) return null
  return (
    <div
      data-slot="chain-notice"
      className="flex flex-wrap items-center gap-x-3 gap-y-1"
    >
      <p role="status" className="min-w-0 text-caption text-text-2">
        {verify.isFetching ? (
          t('common:states.loading')
        ) : verify.isError ? (
          t('verify.failed')
        ) : report ? (
          <Verdict report={report} />
        ) : null}
      </p>
      <Button
        variant="secondary"
        size="sm"
        disabled={verify.isFetching}
        onClick={() => void verify.refetch()}
      >
        {t('verify.now')}
      </Button>
    </div>
  )
}

function Verdict({
  report,
}: {
  report: Awaited<ReturnType<typeof auditApi.verify>>
}) {
  const { t } = useTranslation('audit')
  if (!report.ok)
    return (
      <StatusChip tone="bad" className="whitespace-normal">
        {t('verify.invalid')}
      </StatusChip>
    )
  const cps = report.checkpoints
  return (
    // A sentence, not a state word: it takes a second line on a phone.
    <StatusChip tone="ok" className="whitespace-normal">
      {cps.status !== 'ok'
        ? t('notice.pending')
        : cps.latest_attested_at
          ? t('notice.signedAt', {
              seq: cps.latest_attested_seq,
              time: formatDateTime(cps.latest_attested_at),
            })
          : t('notice.attested', { seq: cps.latest_attested_seq })}
    </StatusChip>
  )
}
