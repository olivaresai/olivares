// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// YOUR FOLDERS: the folders a person is given, each with what a session may
// do there, and one Start that opens New session on it. It reads the folders
// the New session form reads (one cache entry), so Start opens the form on a
// folder the form already holds.
import { useEffect, useId, useRef, useState } from 'react'
import { Folder } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Button, buttonVariants } from '@/components/ui/button'
import { EmptyState } from '@/components/ui/empty-state'
import { PathText } from '@/components/ui/path-text'
import { Skeleton } from '@/components/ui/skeleton'
import { Tag } from '@/components/ui/tag'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { EDITION_SLOTS } from '@/features/edition-slots'
import type { WorkspaceDTO } from '@/lib/api/sessions/types'
import { useNewSessionDialog } from '@/features/first-hour/new-session-store'
import {
  sessionWrites,
  useRegisteredFolders,
} from '@/features/first-hour/folders-query'
import {
  folderLabels,
  mayWorkIn,
  useDistinctLabel,
} from '@/features/shared/folder-access'
import { cn } from '@/lib/utils'
import './i18n'

/** How many folders, newest first, show before Show all: the person's sessions
 * stay in view on a server where every registered folder is shared. */
const FOLDER_ROWS = 8

/** The optional label on a folder in the member portal. */
const FolderThrough = EDITION_SLOTS.FolderThrough

function FolderRow({
  folder,
  label,
  focusOnReveal,
}: {
  folder: WorkspaceDTO
  /** The folder's name in this list, told apart from another of the same name. */
  label: string
  /** The first row Show all opened takes the focus Show all held. */
  focusOnReveal?: boolean
}) {
  const { t } = useTranslation('home')
  const nameId = useId()
  const levelId = useId()
  const throughId = useId()
  const startId = useId()
  const buttonRef = useRef<HTMLButtonElement>(null)
  const focusOnMount = useRef(focusOnReveal)
  useEffect(() => {
    if (focusOnMount.current) buttonRef.current?.focus()
  }, [])
  return (
    <li className="border-b border-border last:border-b-0">
      {/* THE WHOLE ROW IS THE TARGET, 44 px high at phone width: it opens
          New session on this folder. The level is a word, never a colour
          alone. It says what a session may do there by the rule the New
          session form uses: a read-only mount is read only, and every other
          mount writes. The button is named by every word it shows, in order,
          so a voice command that says any of them presses it (WCAG 2.5.3).
          The spaces keep its words apart for what reads them (a voice
          control, axe-core); the flex row draws none. */}
      <button
        type="button"
        ref={buttonRef}
        aria-labelledby={`${nameId} ${levelId} ${throughId} ${startId}`}
        onClick={(event) =>
          useNewSessionDialog.setState({
            open: true,
            advanced: null,
            draft: { workspace: folder.workspace_ref },
            opener: event.currentTarget,
          })
        }
        className="flex min-h-[var(--console-list-row-height)] w-full min-w-0 items-center gap-2 px-3 py-1.5 text-left outline-none transition-colors hover:bg-muted focus-visible:bg-muted max-sm:min-h-11 focus-ring"
      >
        <Folder aria-hidden className="size-4 shrink-0 text-muted-foreground" />
        {label !== folder.root_path ? (
          <span
            id={nameId}
            className="min-w-0 truncate text-body text-foreground"
          >
            {label}
          </span>
        ) : (
          <span id={nameId} className="flex min-w-0">
            <PathText value={folder.root_path} copy={false} />
          </span>
        )}{' '}
        <Tag id={levelId} className="shrink-0">
          {sessionWrites(folder.mount_mode)
            ? t('folders.canWork')
            : t('folders.readOnly')}
        </Tag>{' '}
        {FolderThrough ? (
          <FolderThrough folder={folder} id={throughId} />
        ) : null}{' '}
        <span
          id={startId}
          className={cn(
            buttonVariants({ variant: 'secondary', size: 'sm' }),
            'ml-auto shrink-0',
          )}
        >
          {t('folders.start')}
        </span>
      </button>
    </li>
  )
}

export function YourFolders() {
  const { t } = useTranslation('home')
  const headingId = useId()
  const { tenant, epoch } = useAuthBoundary()
  const folders = useRegisteredFolders(tenant, epoch)
  const [all, setAll] = useState(false)
  // Start opens New session on the folder: only those a session of theirs may start in.
  const rows = (folders.data?.items ?? []).filter(
    (w) => w.state === 'active' && w.root_path && mayWorkIn(w),
  )
  const distinct = useDistinctLabel()
  const labels = folderLabels(rows, distinct)
  const shown = all ? rows : rows.slice(0, FOLDER_ROWS)

  return (
    <section aria-labelledby={headingId}>
      <h2
        id={headingId}
        className="mb-1.5 text-heading font-semibold text-text"
      >
        {t('folders.title')}
      </h2>
      {folders.isError ? (
        // A failed read is not an empty list, and the two never look alike. A
        // refusal is not a failure either: it says who can grant it, no Retry.
        <QueryErrorState
          error={folders.error}
          title={t('folders.unavailableTitle')}
          description={t('folders.unavailableDescription')}
          retry={() => void folders.refetch()}
        />
      ) : folders.isPending ? (
        <div role="status" className="flex flex-col gap-3">
          <span className="sr-only">{t('folders.loading')}</span>
          {Array.from({ length: 2 }, (_, i) => (
            <Skeleton key={i} className="h-10 w-full" />
          ))}
        </div>
      ) : rows.length === 0 ? (
        // Nothing to start here: who gives a folder is the one next step.
        <EmptyState
          icon={<Folder />}
          title={t('folders.emptyTitle')}
          description={t('folders.emptyDescription')}
        />
      ) : (
        <>
          <ul>
            {shown.map((w, i) => (
              <FolderRow
                key={w.workspace_ref}
                folder={w}
                label={labels.get(w.workspace_ref) ?? w.root_path}
                focusOnReveal={all && i === FOLDER_ROWS}
              />
            ))}
          </ul>
          {shown.length < rows.length ? (
            <Button variant="ghost" size="sm" onClick={() => setAll(true)}>
              {t('folders.showAll', { total: rows.length })}
            </Button>
          ) : null}
        </>
      )}
    </section>
  )
}
