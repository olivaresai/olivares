// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// BackupInspectSheet — the real Inspect action for a backup row (E4d; until
// then the Eye button was a no-op). Fetches GET /v1/console/dr/backups/{id} and
// renders the decoded manifest verbatim: engine, creation time, tenants and sealed
// key names. The web derives nothing (ARCHITECTURE.md SS8) — an operator reviews exactly
// what a restore of this bundle would bring back.
import { QueryErrorState } from '@/components/layout/query-error-state'
import { useQuery } from '@tanstack/react-query'
import { Archive } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { KvList, KvRow } from '@/components/ui/kv'
import { PathText } from '@/components/ui/path-text'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Spinner } from '@/components/ui/spinner'
import { formatBytes, formatDateTime } from '@/lib/format'
import { drApi, drKeys } from './api'
import { licenseActivateCommand, licenseFilesSaid } from './types'
import './i18n'

export function BackupInspectSheet({
  backupId,
  onClose,
}: {
  /** The backup to inspect, or null when the sheet is closed. */
  backupId: string | null
  onClose: () => void
}) {
  const { t } = useTranslation('backups')
  const open = backupId !== null

  const detailQ = useQuery({
    queryKey: drKeys.backup(backupId ?? ''),
    queryFn: () => drApi.getBackup(backupId as string),
    enabled: open,
  })
  const detail = detailQ.data

  return (
    <Sheet open={open} onOpenChange={(o) => !o && onClose()}>
      <SheetContent className="w-full sm:max-w-md">
        <SheetHeader>
          <SheetTitle className="flex items-center gap-2">
            <Archive className="size-4 text-text-2" aria-hidden />
            <span className="truncate">{t('inspect.title')}</span>
          </SheetTitle>
          <SheetDescription>{t('inspect.description')}</SheetDescription>
        </SheetHeader>

        {detailQ.isLoading ? (
          <div className="flex justify-center py-10">
            <Spinner />
          </div>
        ) : detailQ.isError ? (
          <QueryErrorState
            error={detailQ.error}
            title={t('inspect.loadFailed')}
            retry={() => void detailQ.refetch()}
          />
        ) : detail ? (
          <div className="flex flex-col gap-4 px-4 pb-4">
            <KvList>
              <KvRow label={t('inspect.filename')} mono>
                {detail.filename}
              </KvRow>
              <KvRow label={t('inspect.size')} mono>
                {formatBytes(detail.size_bytes)}
              </KvRow>
              <KvRow label={t('inspect.engine')}>
                <Badge variant="outline">{detail.manifest.engine}</Badge>
              </KvRow>
              <KvRow label={t('inspect.createdAt')}>
                {formatDateTime(detail.manifest.created_at)}
              </KvRow>
            </KvList>

            <div className="flex flex-col gap-1.5">
              <span className="text-caption font-medium uppercase tracking-wider text-muted-foreground">
                {t('inspect.tenants')}
              </span>
              {detail.manifest.tenants.length === 0 ? (
                <span className="text-body text-muted-foreground">
                  {t('inspect.empty')}
                </span>
              ) : (
                <div className="flex flex-wrap gap-1">
                  {detail.manifest.tenants.map((tenant) => (
                    <Badge
                      key={tenant.tenant}
                      variant="outline"
                      className="font-mono"
                    >
                      {tenant.tenant}
                    </Badge>
                  ))}
                </div>
              )}
            </div>

            <div className="flex flex-col gap-1.5">
              <span className="text-caption font-medium uppercase tracking-wider text-muted-foreground">
                {t('inspect.keys')}
              </span>
              {detail.manifest.keys.length === 0 ? (
                <span className="text-body text-muted-foreground">
                  {t('inspect.empty')}
                </span>
              ) : (
                <div className="flex flex-wrap gap-1">
                  {detail.manifest.keys.map((key) => (
                    <Badge
                      key={key.name}
                      variant="neutral"
                      className="font-mono"
                    >
                      {key.name}
                    </Badge>
                  ))}
                </div>
              )}
            </div>

            {detail.manifest.license?.files &&
            detail.manifest.license.files.length > 0 ? (
              <div
                className="flex flex-col gap-1.5"
                data-slot="backup-inspect-license"
              >
                <span className="text-caption font-medium uppercase tracking-wider text-muted-foreground">
                  {t('inspect.license')}
                </span>
                <p className="text-body text-muted-foreground">
                  {detail.manifest.license.files.some(
                    (f) => f.name === 'license.key',
                  )
                    ? t('inspect.licenseCarried', {
                        files: licenseFilesSaid(detail.manifest.license),
                        command: licenseActivateCommand(
                          detail.manifest.license,
                        ),
                      })
                    : t('inspect.licenseTrustOnly')}
                </p>
              </div>
            ) : null}

            {detail.manifest.not_included &&
            detail.manifest.not_included.length > 0 ? (
              <div className="flex flex-col gap-1.5">
                <span className="text-caption font-medium uppercase tracking-wider text-muted-foreground">
                  {t('inspect.notIncluded')}
                </span>
                <span className="text-body text-muted-foreground">
                  {t('inspect.notIncludedHint')}
                </span>
                <ul className="flex flex-col gap-2">
                  {detail.manifest.not_included.map((left) => (
                    <li key={left.path} className="flex flex-col gap-0.5">
                      <Badge
                        variant="outline"
                        className="h-auto max-w-full justify-start whitespace-normal break-all py-0.5 text-left font-mono"
                      >
                        <PathText value={left.path} wrap />
                      </Badge>
                      <p className="text-body text-muted-foreground">
                        {t('inspect.notIncludedReason', {
                          reason: left.reason,
                        })}
                      </p>
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}
          </div>
        ) : null}
      </SheetContent>
    </Sheet>
  )
}
