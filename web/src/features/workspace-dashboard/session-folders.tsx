// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useEffect, useId, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { XScroll } from '@/components/data/scroll-edges'
import { StaticTable } from '@/components/data/static-table'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Button } from '@/components/ui/button'
import { PathText } from '@/components/ui/path-text'
import { StateBlock } from '@/components/ui/state-block'
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
} from '@/components/ui/sheet'
import { WorkspaceWiki } from '@/features/agentops/workspace-wiki'
import type { WorkspaceDTO } from '@/lib/api/sessions/types'
import { listaRecortada } from '@/features/_intel'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { fold } from '@/features/navigation/model'
import {
  folderLabels,
  mayOpen,
  useDistinctLabel,
} from '@/features/shared/folder-access'
import { useAuth } from '@/lib/auth/context'
import { useModuleOn } from '@/stores/modules'
import { FolderConnect } from './folder-connect'
import { folderName } from './folder-name'
import './i18n'

/** Enough to see what sessions use; Files lists them all. */
const FOLDERS = 20

/**
 * The folders sessions work in, beside the organization workspace the page is about: a
 * workspace groups agents and people, a folder is a directory on this server. Shown only
 * where the sessions module runs and the principal may read its folders; the link to
 * manage them (Files) only to an administrator of folders.
 */
export function SessionFolders({ tenant }: { tenant: string | null }) {
  const { can } = useAuth()
  const boundary = useAuthBoundary()
  const sessionsOn = useModuleOn('sessions')
  if (!tenant || !sessionsOn || !can('sessions:workspace:read')) return null
  return (
    <SessionFoldersList
      key={boundary.epoch}
      tenant={tenant}
      epoch={boundary.epoch}
    />
  )
}

/** The last row of a capped preview: it opens the full list. It shows only while the engine
 *  says there are more rows, and it never counts the rows already loaded. */
export function ShowMore({
  query,
  to,
  search,
}: {
  query: { data?: unknown; error?: unknown }
  to: string
  search?: Record<string, string>
}) {
  const { t } = useTranslation('workspaceDashboard')
  if (!listaRecortada(query)) return null
  return (
    <Button variant="ghost" size="sm" asChild className="self-start">
      <Link to={to as never} search={search as never}>
        {t('showMore')}
      </Link>
    </Button>
  )
}

function SessionFoldersList({
  tenant,
  epoch,
}: {
  tenant: string
  epoch: number
}) {
  const { t } = useTranslation('workspaceDashboard')
  const headingId = useId()
  const [wiki, setWiki] = useState<WorkspaceDTO | null>(null)
  const { can } = useAuth()
  // Files lists every folder and is where an administrator of folders manages them.
  const manageable = can('sessions:workspace:admin')
  const params = { state: 'active', limit: FOLDERS } as const
  const query = useQuery({
    queryKey: [
      ...agentOpsKeys.boundaryScope(tenant, epoch),
      'workspaces',
      params,
    ],
    queryFn: ({ signal }) =>
      agentOpsApi.listWorkspaces(params, { tenant, signal }),
    staleTime: 30_000,
  })
  // The page opens a folder's wiki: an administrator's listing also holds every other
  // person's «My files», to manage in Settings › Folders, whose files are not theirs.
  const listing = query.data?.items ?? []
  const all = listing.filter(mayOpen)
  // Two folders of one name are told apart by the path the next column shows; the Wiki
  // button, read alone by a screen reader, names the folder with what tells it apart.
  const distinct = useDistinctLabel()
  const labels = folderLabels(all, distinct, folderName)
  const label = (w: WorkspaceDTO) =>
    labels.get(w.workspace_ref) ?? folderName(w)
  // Find a folder by its name or path. Focused on entry, so opening Files and typing is the
  // whole search: one click to arrive, one to open the folder's wiki.
  const [find, setFind] = useState('')
  const filterRef = useRef<HTMLInputElement>(null)
  useEffect(() => filterRef.current?.focus(), [])
  const needle = fold(find.trim())
  const rows = needle
    ? all.filter(
        (w) =>
          fold(folderName(w)).includes(needle) ||
          fold(w.root_path).includes(needle),
      )
    : all

  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-2">
      <div className="flex min-h-8 items-center justify-between gap-2">
        <h2
          id={headingId}
          className="text-overline text-muted-foreground uppercase"
        >
          {t('sessionFolders.title')}
        </h2>
        {manageable && (
          <Button variant="ghost" size="sm" asChild>
            <Link to={'/workspace' as never}>{t('sessionFolders.manage')}</Link>
          </Button>
        )}
      </div>
      <p className="text-body text-text-2">{t('sessionFolders.intro')}</p>
      <input
        ref={filterRef}
        type="search"
        value={find}
        onChange={(e) => setFind(e.target.value)}
        aria-label={t('sessionFolders.filter')}
        placeholder={t('sessionFolders.filter')}
        className="h-9 w-full max-w-sm rounded-ctl border border-ctl-border bg-background px-3 text-body outline-none placeholder:text-muted-foreground focus-ring"
      />
      {query.isError ? (
        <QueryErrorState
          size="panel"
          error={query.error}
          retry={() => void query.refetch()}
          title={t('sessionFolders.unavailable')}
        />
      ) : !query.data ? (
        <StateBlock
          state="loading"
          rows={3}
          label={t('sessionFolders.loading')}
        />
      ) : all.length === 0 ? (
        // A first page of other people's «My files» alone: the folders go on in Files.
        listaRecortada(query) ? null : (
          <p role="status" className="text-body text-text-2">
            {t('sessionFolders.empty')}
          </p>
        )
      ) : rows.length === 0 ? (
        <p role="status" className="text-body text-text-2">
          {t('sessionFolders.noMatch', { query: find.trim() })}
        </p>
      ) : (
        <XScroll
          contentKey={rows.length}
          accessibleLabel={t('sessionFolders.title')}
        >
          <StaticTable oneLine>
            <thead>
              <tr>
                <th>{t('name')}</th>
                <th>{t('sessionFolders.folder')}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((w) => (
                <tr key={w.workspace_ref}>
                  <td className="font-medium">{folderName(w)}</td>
                  {/* w-full max-w-0: the column takes the width that is left (max-w-0 alone
                      gives it none), so a long folder is cut in its middle at any viewport
                      instead of widening the table. */}
                  <td className="w-full max-w-0">
                    <div className="flex items-center justify-between gap-3">
                      {/* No copy action here: its 24 px (32 px under a finger) is the room the
                          path needs at 390 px, and the Name column already says which folder
                          it is. The whole path is the hover, and a selection copies it. */}
                      <PathText value={w.root_path} copy={false} />
                      <Button
                        variant="ghost"
                        size="sm"
                        aria-label={t('sessionFolders.wiki', {
                          folder: label(w),
                        })}
                        onClick={() => setWiki(w)}
                      >
                        {t('agentops:wiki.title')}
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </StaticTable>
        </XScroll>
      )}
      {listing.length > 0 && <ShowMore query={query} to="/workspace" />}
      <FolderDetailsSheet
        tenant={tenant}
        folder={wiki}
        onClose={() => setWiki(null)}
      />
    </section>
  )
}

/** A folder's wiki and its SFTP and SCP access, in a sheet over the page. */
export function FolderDetailsSheet({
  tenant,
  folder: wiki,
  onClose,
}: {
  tenant: string
  folder: WorkspaceDTO | null
  onClose: () => void
}) {
  return (
    <Sheet open={wiki !== null} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="flex w-full flex-col gap-4 overflow-y-auto sm:max-w-3xl">
        {wiki && (
          <>
            <SheetHeader>
              <SheetTitle>{folderName(wiki)}</SheetTitle>
              <SheetDescription>
                <PathText value={wiki.root_path} copy={false} wrap />
              </SheetDescription>
            </SheetHeader>
            <WorkspaceWiki workspace={wiki} />
            <FolderConnect tenant={tenant} folderRef={wiki.workspace_ref} />
          </>
        )}
      </SheetContent>
    </Sheet>
  )
}
