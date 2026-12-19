// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { DisabledReason } from '@/components/ui/disabled-reason'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { auditApi } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/query'
import { useAuth } from '@/lib/auth/context'
import { useVerifyChain } from './ledger'
import type { AuditFilters } from './types'

/** Community verifies its own chain; export remains a private distribution seam. */
export function EvidenceControls(_props: { filters: AuditFilters }) {
  const { t } = useTranslation('audit')
  const { activeTenant, isSuperadmin } = useAuth()
  const [open, setOpen] = useState(false)
  const verify = useVerifyChain()
  const pubkey = useQuery({
    queryKey: queryKeys.audit.pubkey(activeTenant),
    queryFn: () => auditApi.pubkey(),
    enabled: open,
  })
  const custody = useQuery({
    queryKey: consoleKeys.keyCustody(),
    queryFn: () => consoleApi.keyCustody(),
    enabled: open && isSuperadmin,
  })
  const key = custody.data?.keys.find((key) => key.purpose === 'audit')
  const mode = key?.custody_mode
  const knownMode =
    mode === 'minted' || mode === 'byok-file' || mode === 'byok-env'
  const report = verify.data
  const empty = report?.chain.ok && report.chain.checked === 0
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      {activeTenant ? (
        <DialogTrigger asChild>
          <Button
            variant="secondary"
            size="sm"
            onClick={() => void verify.refetch()}
          >
            {t('verify.action')}
          </Button>
        </DialogTrigger>
      ) : (
        <DisabledReason
          mode="native"
          layout="inline"
          disabled
          reason={t('verify.selectOrganization')}
        >
          <Button variant="secondary" size="sm" disabled>
            {t('verify.action')}
          </Button>
        </DisabledReason>
      )}
      <DialogContent className="flex min-w-0 flex-col">
        <DialogHeader>
          <DialogTitle>{t('verify.action')}</DialogTitle>
          <DialogDescription>{t('verify.localCheck')}</DialogDescription>
        </DialogHeader>
        {verify.isFetching ? (
          <p role="status">{t('common:states.loading')}</p>
        ) : verify.isError ? (
          <QueryErrorState
            error={verify.error}
            retry={() => void verify.refetch()}
          />
        ) : report ? (
          <div
            role={report.ok || empty ? 'status' : 'alert'}
            className="space-y-2 text-body"
          >
            <p
              className={
                report.ok
                  ? 'font-medium text-success'
                  : empty
                    ? 'font-medium'
                    : 'font-medium text-danger'
              }
            >
              {t(
                empty
                  ? 'empty.title'
                  : report.ok
                    ? 'verify.verified'
                    : 'verify.invalid',
              )}
            </p>
            <p>{t('verify.chain', { checked: report.chain.checked })}</p>
            {!report.chain.ok && (
              <p>{t('verify.chainBreak', { seq: report.chain.break_at })}</p>
            )}
            <p>
              {report.checkpoints.status === 'pending'
                ? t('verify.noCheckpoints')
                : t('verify.checkpoints', { count: report.checkpoints.count })}
            </p>
            {report.checkpoints.status === 'failed' && (
              <p>
                {t('verify.checkpointBreak', {
                  seq: report.checkpoints.first_bad_seq,
                })}
              </p>
            )}
            {report.checkpoints.latest_attested_seq > 0 && (
              <p>
                {t('verify.attested', {
                  seq: report.checkpoints.latest_attested_seq,
                })}
              </p>
            )}
          </div>
        ) : null}
        <section
          className="min-w-0 space-y-2 text-body"
          aria-label={t('pubkey.label')}
        >
          <h3 className="font-medium">{t('pubkey.label')}</h3>
          {pubkey.isError ? (
            <QueryErrorState
              error={pubkey.error}
              retry={() => void pubkey.refetch()}
            />
          ) : pubkey.data ? (
            <code className="block break-all text-caption">
              {pubkey.data.public_key}
            </code>
          ) : (
            <p role="status">{t('common:states.loading')}</p>
          )}
          {isSuperadmin &&
            (custody.isError ? (
              <QueryErrorState
                error={custody.error}
                retry={() => void custody.refetch()}
              />
            ) : custody.isLoading ? (
              <p role="status">{t('common:states.loading')}</p>
            ) : (
              <p>
                {t('custody.title')}:{' '}
                <span>
                  {t(knownMode ? `custody.${mode}` : 'custody.unknown')}
                </span>
              </p>
            ))}
          <p className="text-text-2">{t('custody.provision')}</p>
          <code className="block break-all text-caption">
            OLIVARES_AUDIT_SIGNING_KEY_FILE
          </code>
        </section>
        <div className="min-w-0 space-y-2 text-body">
          <p>{t('verify.cliHint')}</p>
          <code className="block break-all text-caption">
            olivares audit verify --tenant {activeTenant}
          </code>
        </div>
      </DialogContent>
    </Dialog>
  )
}

export function EntryVerification() {
  return null
}

/** Export and per-entry proofs are supplied by the private distribution. */
export const AUDIT_EVIDENCE_AVAILABLE = false
