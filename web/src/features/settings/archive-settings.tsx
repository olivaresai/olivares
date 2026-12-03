// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState } from 'react'
import {
  useInfiniteQuery,
  useMutation,
  useQueryClient,
} from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ArchiveRestore, Trash2 } from 'lucide-react'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { toast } from '@/components/ui/toaster'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { Button } from '@/components/ui/button'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type { RunDTO } from '@/lib/api/sessions/types'
import { DeleteRunDialog } from '@/features/sessions/run-actions'
import { isDeletableRun } from '@/features/sessions/provenance'
import { sessionsKeys } from '@/features/sessions/api'
import { useAuth } from '@/lib/auth/context'
import { ApiError } from '@/lib/api/errors'
import { formatDateTime } from '@/lib/format'
// The delete dialog's and the restore notice's strings.
import '@/features/sessions/i18n'

/** One page of the archive; Show more reads the next. */
export const ARCHIVE_PAGE = 100
const ARCHIVED = {
  archived: 'true',
  pagination: 'cursor',
  limit: ARCHIVE_PAGE,
} as const

/**
 * Settings › Archive: every archived session of this organization, read a page at a time
 * in the engine's stable order (Show more reads the next), each loaded set shown with its
 * newest archive first, with Restore (back to the Sessions list) and Delete (released, then removed,
 * through the same dialog the session's own menu opens). The engine filters the
 * archive in the store, so an old archived session is listed however many newer
 * sessions there are. Every write carries the organization that asked for it.
 */
export function ArchiveSettings() {
  const { t } = useTranslation(['settings', 'sessions'])
  const { activeTenant, can } = useAuth()
  const qc = useQueryClient()
  const [deleting, setDeleting] = useState<RunDTO | null>(null)
  const canRead = can('sessions:run:read')
  const archived = useInfiniteQuery({
    queryKey: agentOpsKeys.runs(activeTenant, ARCHIVED),
    queryFn: ({ pageParam, signal }) =>
      agentOpsApi.listRuns(
        pageParam ? { ...ARCHIVED, cursor: pageParam } : ARCHIVED,
        { tenant: activeTenant, signal },
      ),
    initialPageParam: '',
    getNextPageParam: (last) =>
      last.has_more && last.cursor ? last.cursor : undefined,
    enabled: canRead,
  })
  const restore = useMutation({
    mutationFn: ({ run, tenant }: { run: RunDTO; tenant: string | null }) =>
      agentOpsApi.unarchive(run.run_ref, { tenant }),
    onSuccess: (_, { tenant }) => {
      toast.success(t('sessions:rowActions.unarchived'))
      void qc.invalidateQueries({ queryKey: agentOpsKeys.all(tenant) })
      void qc.invalidateQueries({ queryKey: sessionsKeys.all(tenant) })
    },
    onError: (err: unknown) =>
      toast.error(
        err instanceof ApiError ? err.message : t('sessions:card.actionFailed'),
      ),
  })

  if (!canRead)
    return <p className="text-body text-text-2">{t('archive.noRead')}</p>
  if (archived.isError)
    return (
      <QueryErrorState
        error={archived.error}
        retry={() => void archived.refetch()}
      />
    )
  if (archived.isPending)
    return <p className="text-body text-text-2">{t('archive.loading')}</p>

  const runs = archived.data.pages
    .flatMap((page) => page.items)
    .sort((a, b) => (b.archived_at ?? '').localeCompare(a.archived_at ?? ''))
  if (runs.length === 0)
    return <p className="text-body text-text-2">{t('archive.empty')}</p>

  const canRestore = can('sessions:run:write')
  const canDelete = can('sessions:run:admin')
  return (
    <>
      <BoxedList aria-label={t('nav.archive')}>
        {runs.map((run) => {
          const name = run.name || run.title || run.run_ref
          return (
            <BoxedListRow
              key={run.run_ref}
              className="grid grid-cols-1 gap-2 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center"
            >
              <div className="min-w-0">
                <p className="truncate text-body font-medium text-text">
                  {name}
                </p>
                <p className="text-caption text-text-2">
                  {t('archive.archivedAt', {
                    when: formatDateTime(run.archived_at),
                  })}
                </p>
              </div>
              <div className="flex flex-wrap gap-2 justify-self-start sm:justify-self-end">
                {canRestore ? (
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    aria-label={t('archive.restoreNamed', { name })}
                    disabled={restore.isPending}
                    onClick={() =>
                      restore.mutate({ run, tenant: activeTenant })
                    }
                  >
                    <ArchiveRestore aria-hidden />
                    {t('archive.restore')}
                  </Button>
                ) : null}
                {canDelete ? (
                  <Button
                    type="button"
                    variant="danger"
                    size="sm"
                    aria-label={t('archive.deleteNamed', { name })}
                    disabled={!isDeletableRun(run)}
                    title={
                      isDeletableRun(run)
                        ? undefined
                        : t('sessions:rowActions.stopFirst')
                    }
                    onClick={() => setDeleting(run)}
                  >
                    <Trash2 aria-hidden />
                    {t('archive.delete')}
                  </Button>
                ) : null}
              </div>
            </BoxedListRow>
          )
        })}
      </BoxedList>
      {archived.hasNextPage ? (
        <Button
          type="button"
          variant="secondary"
          size="sm"
          className="self-start"
          disabled={archived.isFetchingNextPage}
          onClick={() => void archived.fetchNextPage()}
        >
          {t('archive.more')}
        </Button>
      ) : null}
      {deleting ? (
        <DeleteRunDialog
          key={deleting.run_ref}
          run={deleting}
          open
          onOpenChange={(open) => !open && setDeleting(null)}
        />
      ) : null}
    </>
  )
}
