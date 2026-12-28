// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// DataTable listing all backup snapshots with per-row actions: download, inspect
// (manifest detail sheet E4d), and delete. The web adds no logic — sizes,
// counts, and timestamps come from the engine verbatim (ARCHITECTURE.md SS8).
import { Download, Eye, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { StatusChip } from '@/components/ui/status-chip'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { DataTable, type TableColumn } from '@/components/data/data-table'
import {
  useFailedActionReporter,
  usePrivilegedMutation,
} from '@/lib/hooks/use-privileged-mutation'
import { formatBytes, formatDateTime, formatDuration } from '@/lib/format'
import { toast } from '@/components/ui/toaster'
import { apiFetchRaw } from '@/lib/api/client'
import { downloadBlob } from '@/lib/api/download'
import { ApiError } from '@/lib/api/errors'
import { drApi, drKeys } from './api'
import { BackupInspectSheet } from './backup-inspect-sheet'
import type { BackupListItem, DRSchedule } from './types'

export interface BackupListProps {
  data: BackupListItem[]
  isLoading: boolean
  error?: unknown
  onRetry: () => void
  /** The schedule's last restore test: which copy it checked, how and when. */
  checked?: Pick<
    DRSchedule,
    | 'last_verify_bundle'
    | 'last_verify_status'
    | 'last_verify_failure_reason'
    | 'last_verify'
  >
}

export function BackupList({
  data,
  isLoading,
  error,
  onRetry,
  checked,
}: BackupListProps) {
  const { t } = useTranslation('backups')
  const [deleteTarget, setDeleteTarget] = useState<BackupListItem | null>(null)
  const [inspectId, setInspectId] = useState<string | null>(null)

  // With the dual-control gate armed the engine holds a delete (202) until a second
  // administrator account deletes the same backup, so the answer decides the words.
  const deleteMutation = usePrivilegedMutation({
    stepUpAction: 'backups',
    mutationFn: (id: string) => drApi.deleteBackup(id),
    invalidateKeys: [drKeys.backups()],
    successMessage: (res) =>
      res?.awaiting_approval ? t('list.deleteHeld') : t('list.deleted'),
    onDone: () => setDeleteTarget(null),
  })

  const columns = useMemo<TableColumn<BackupListItem, unknown>[]>(
    () => [
      {
        accessorKey: 'created_at',
        header: t('list.columns.date'),
        cell: ({ row }) => (
          <span className="text-body">
            {formatDateTime(row.original.created_at)}
          </span>
        ),
      },
      {
        id: 'filename',
        accessorFn: (backup) =>
          `${backup.filename} ${backup.engine} ${backup.tenant_count}`,
        header: t('list.columns.filename'),
        cell: ({ row }) => (
          <div className="flex min-w-0 flex-col gap-1">
            <span
              className="block max-w-[260px] truncate font-mono text-caption"
              title={row.original.filename}
            >
              {row.original.filename}
            </span>
            <span className="text-caption text-text-3">
              {row.original.engine} · {t('list.columns.tenants')}:{' '}
              {row.original.tenant_count}
            </span>
            {row.original.delete_requested_by && (
              <StatusChip tone="need">
                {t('list.deleteRequestedBy', {
                  actor: row.original.delete_requested_by,
                })}
              </StatusChip>
            )}
          </div>
        ),
      },
      {
        accessorKey: 'size_bytes',
        header: t('list.columns.size'),
        cell: ({ row }) => (
          <span className="tabular-nums text-body">
            {formatBytes(row.original.size_bytes)}
          </span>
        ),
      },
      {
        accessorKey: 'duration_ms',
        header: t('list.columns.duration'),
        cell: ({ row }) => (
          <span className="tabular-nums text-body">
            {row.original.duration_ms
              ? formatDuration(row.original.duration_ms)
              : '—'}
          </span>
        ),
      },
      {
        id: 'verification',
        header: t('list.columns.verification'),
        // The schedule names the one copy its last restore test checked; no
        // other copy carries a receipt, and a successful backup attests none.
        cell: ({ row }) => (
          <CheckedCell
            checked={
              checked?.last_verify_bundle === row.original.filename
                ? checked
                : undefined
            }
          />
        ),
      },
      {
        accessorKey: 'notes',
        header: t('list.columns.notes'),
        cell: ({ row }) => (
          <span
            className="block max-w-[200px] truncate text-caption text-muted-foreground"
            title={row.original.notes || undefined}
          >
            {row.original.notes || '—'}
          </span>
        ),
      },
      {
        id: 'actions',
        header: '',
        cell: ({ row }) => (
          <RowActions
            backup={row.original}
            onInspect={() => setInspectId(row.original.id)}
            onDelete={() => setDeleteTarget(row.original)}
          />
        ),
      },
    ],
    [t, checked],
  )

  return (
    <>
      <DataTable
        columns={columns}
        data={data}
        isLoading={isLoading}
        error={error}
        onRetry={onRetry}
        getRowId={(r) => r.id}
        label={t('list.label')}
        searchable
        searchPlaceholder={t('list.searchPlaceholder')}
        empty={
          <EmptyState
            title={t('empty.backup.title')}
            description={t('empty.backup.description')}
          />
        }
      />

      {deleteTarget && (
        <ConfirmDialog
          open={!!deleteTarget}
          onOpenChange={(o) => !o && setDeleteTarget(null)}
          title={t('list.deleteTitle')}
          description={
            deleteTarget.delete_requested_by
              ? t('list.deleteCompleteDescription', {
                  filename: deleteTarget.filename,
                  actor: deleteTarget.delete_requested_by,
                })
              : t('list.deleteDescription', {
                  filename: deleteTarget.filename,
                })
          }
          tone="danger"
          confirmLabel={t('actions.delete')}
          pending={deleteMutation.isPending}
          onConfirm={() => deleteMutation.mutate(deleteTarget.id)}
        />
      )}

      <BackupInspectSheet
        backupId={inspectId}
        onClose={() => setInspectId(null)}
      />
    </>
  )
}

/** Per-row action buttons: download, inspect (manifest sheet), delete. */
function RowActions({
  backup,
  onInspect,
  onDelete,
}: {
  backup: BackupListItem
  onInspect: () => void
  onDelete: () => void
}) {
  const { t } = useTranslation('backups')
  const report = useFailedActionReporter('backups')
  const handleDownload = async () => {
    // The route needs the session, so the bytes come through the shared client and are
    // saved under the backup's own name; a failure is said, never dropped.
    try {
      const res = await apiFetchRaw(drApi.downloadUrl(backup.id), {
        headers: { Accept: '*/*' },
      })
      downloadBlob(await res.blob(), backup.filename)
    } catch (err) {
      // The engine asks for the administrative step-up before a whole server's backup
      // leaves it: offer the ceremony and download again after it.
      if (err instanceof ApiError && err.isStepUpRequired) {
        report(err, () => void handleDownload())
        return
      }
      toast.error(
        t('list.actions.downloadFailed', {
          status: err instanceof ApiError ? err.status : (err as Error).message,
        }),
      )
    }
  }

  return (
    <div className="flex items-center justify-end gap-1">
      <Button
        variant="ghost"
        size="icon"
        aria-label={t('list.actions.downloadAria', {
          filename: backup.filename,
        })}
        title={t('list.actions.download')}
        onClick={(e) => {
          e.stopPropagation()
          void handleDownload()
        }}
      >
        <Download className="size-4" />
      </Button>
      <Button
        variant="ghost"
        size="icon"
        aria-label={t('list.actions.inspectAria', {
          filename: backup.filename,
        })}
        title={t('list.actions.inspect')}
        onClick={(e) => {
          e.stopPropagation()
          onInspect()
        }}
      >
        <Eye className="size-4" />
      </Button>
      <Button
        variant="ghost"
        size="icon"
        aria-label={t('list.actions.deleteAria', {
          filename: backup.filename,
        })}
        title={t('actions.delete')}
        onClick={(e) => {
          e.stopPropagation()
          onDelete()
        }}
      >
        <Trash2 className="size-4" />
      </Button>
    </div>
  )
}

/** The verification cell of one copy: the restore test's answer on the copy it
 *  checked, «Not reported» on any other. */
function CheckedCell({ checked }: { checked?: BackupListProps['checked'] }) {
  const { t } = useTranslation('backups')
  switch (checked?.last_verify_status) {
    case 'completed':
      return (
        <StatusChip tone="ok">
          {t('list.checked', {
            time: checked.last_verify
              ? formatDateTime(checked.last_verify)
              : '',
          })}
        </StatusChip>
      )
    case 'failed':
      if (checked.last_verify_failure_reason === 'unknown_content') {
        return (
          <StatusChip tone="warn">
            {t('list.checkIncomplete', {
              time: checked.last_verify
                ? formatDateTime(checked.last_verify)
                : '',
            })}
          </StatusChip>
        )
      }
      // The server stopped during the test: it says nothing about the copy.
      if (checked.last_verify_failure_reason === 'interrupted') {
        return <StatusChip>{t('summary.notReported')}</StatusChip>
      }
      return <StatusChip tone="bad">{t('list.checkFailed')}</StatusChip>
    case 'running':
      return <StatusChip>{t('list.checking')}</StatusChip>
    default:
      return <StatusChip>{t('summary.notReported')}</StatusChip>
  }
}
