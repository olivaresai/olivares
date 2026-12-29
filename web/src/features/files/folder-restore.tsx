// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Getting a folder's files back from a backup, from Files. The copy goes into a new subfolder
// beside what is there, so nothing a person has now is ever changed; what the copy left out is
// said, with the names the server gives.
import { useEffect, useId, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArchiveRestore, Link2Off } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Field, FieldError } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { KvList, KvRow } from '@/components/ui/kv'
import { Notice } from '@/components/ui/notice'
import { PathText } from '@/components/ui/path-text'
import { Spinner } from '@/components/ui/spinner'
import { StateBlock } from '@/components/ui/state-block'
import { folderName } from '@/features/workspace-dashboard/folder-name'
import { ApiError } from '@/lib/api/errors'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import type { WorkspaceDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { formatBytes, formatDateTime, formatInt } from '@/lib/format'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { folderBackupsApi, folderBackupsKey } from './folder-backups-api'
import './i18n'

/** The name the server gives a copy nobody named: the day it is made, in UTC. */
const defaultCopyName = () =>
  `restored-${new Date().toISOString().slice(0, 10).replaceAll('-', '')}`

/** What a refusal says, by its status, and the field it is about. `named` is whether the
 * person named the subfolder: the server's own names never collide, so without one a 409 is
 * another restore in progress. Only an answer of the engine says that nothing was written: a
 * request that got none, or a gateway's, may have ended on the server. Undefined is a refusal
 * no restore gives of its own, told in the words it came with. */
function refusalOf(err: unknown, named: boolean) {
  switch (err instanceof ApiError ? err.status : 0) {
    case 400:
      return { at: 'to', why: 'to' }
    case 404:
      return { at: 'form', why: 'gone' }
    case 409:
      return named ? { at: 'to', why: 'exists' } : { at: 'form', why: 'busy' }
    case 422:
      return { at: 'passphrase', why: 'passphrase' }
    case 500:
      return { at: 'form', why: 'copy' }
    case 501:
      return { at: 'form', why: 'none' }
    case 503:
      return { at: 'form', why: 'unrecorded' }
    case 507:
      return { at: 'form', why: 'room' }
    default:
      return err instanceof ApiError && err.status < 500
        ? undefined
        : { at: 'form', why: 'unknown' }
  }
}

/**
 * «Restore from backup» for the folder shown in Files, with its dialog. It draws nothing until
 * the server says this person may restore this folder (`can_restore`), so a server that keeps no
 * backups, a person who may only read the folder and a read-only folder show no button.
 */
export function FolderRestore({
  tenant,
  folder,
  onOpenCopy,
}: {
  tenant: string
  folder: WorkspaceDTO
  /** Opens the new subfolder, by its path inside the folder. */
  onOpenCopy?: (path: string) => void
}) {
  const { t } = useTranslation('folderBackups')
  const { can } = useAuth()
  const [open, setOpen] = useState(false)
  const folderRef = folder.workspace_ref
  const backups = useQuery({
    queryKey: folderBackupsKey(tenant, folderRef),
    queryFn: ({ signal }) =>
      folderBackupsApi.list(folderRef, { tenant, signal }),
    // The server reads the head of every backup it keeps to answer.
    staleTime: 60_000,
    refetchOnWindowFocus: false,
    retry: false,
    enabled: folder.mount_mode !== 'ro' && can('sessions:workspace:write'),
  })
  if (!backups.data?.can_restore) return null
  return (
    <>
      <Button
        variant="ghost"
        size="sm"
        onClick={() => {
          setOpen(true)
          void backups.refetch()
        }}
      >
        <ArchiveRestore className="size-3.5" aria-hidden />
        {t('open')}
      </Button>
      {open && (
        <RestoreDialog
          tenant={tenant}
          folder={folder}
          items={backups.data.items}
          reading={backups.isFetching}
          error={backups.error}
          onRetry={() => void backups.refetch()}
          onClose={() => setOpen(false)}
          onOpenCopy={onOpenCopy}
        />
      )}
    </>
  )
}

function RestoreDialog({
  tenant,
  folder,
  items,
  reading,
  error,
  onRetry,
  onClose,
  onOpenCopy,
}: {
  tenant: string
  folder: WorkspaceDTO
  items: Awaited<ReturnType<typeof folderBackupsApi.list>>['items']
  reading: boolean
  error: unknown
  onRetry: () => void
  onClose: () => void
  onOpenCopy?: (path: string) => void
}) {
  const { t } = useTranslation(['folderBackups', 'common'])
  const queryClient = useQueryClient()
  const id = useId()
  const [picked, setPicked] = useState('')
  const [to, setTo] = useState('')
  const [passphrase, setPassphrase] = useState('')
  const [refusal, setRefusal] = useState<ReturnType<typeof refusalOf>>()
  const [copyName] = useState(defaultCopyName)
  const folderRef = folder.workspace_ref
  // The newest one, unless another is chosen; one that is gone since is no choice.
  const chosen = items.find((b) => b.backup === picked) ?? items[0]
  const filesKey = (scope: string) =>
    agentOpsKeys.files(scope, folderRef, '').slice(0, -1)

  const restore = usePrivilegedMutation<
    { scope: string; backup: string; to: string; passphrase: string },
    Awaited<ReturnType<typeof folderBackupsApi.restore>>
  >({
    stepUpAction: 'folders',
    mutationFn: (asked, authority) =>
      folderBackupsApi.restore(
        folderRef,
        {
          backup: asked.backup,
          ...(asked.to && { to: asked.to }),
          ...(asked.passphrase && { passphrase: asked.passphrase }),
        },
        { tenant: asked.scope, ...authority },
      ),
    invalidateKeys: (_, { scope }) => [filesKey(scope)],
    successMessage: t('done.toast'),
    onDone: () => setPassphrase(''),
    onError: (err, asked) => {
      const next = refusalOf(err, asked.to !== '')
      if (!next) return false
      setRefusal(next)
      // The copy may be there without an answer: the folder is read again, so it shows.
      if (next.why === 'unknown')
        void queryClient.invalidateQueries({ queryKey: filesKey(asked.scope) })
      if (next.why === 'gone') onRetry()
      return true
    },
  })
  // A refusal in two lines, where it belongs: what happened, then what to do about it.
  const what = (at: string) =>
    refusal?.at === at ? t(`failed.${refusal.why}.what`) : undefined
  const fix = (at: string) =>
    refusal?.at === at ? t(`failed.${refusal.why}.fix`) : undefined

  return (
    // While the copy is made there is nothing to close: the answer comes to this dialog.
    <Dialog open onOpenChange={(o) => !o && !restore.isPending && onClose()}>
      <DialogContent hideClose={restore.isPending}>
        <DialogHeader>
          <DialogTitle>
            {restore.data
              ? t('done.title')
              : t('title', { name: folderName(folder) })}
          </DialogTitle>
          <DialogDescription>
            {restore.data ? t('done.description') : t('description')}
          </DialogDescription>
        </DialogHeader>
        {restore.data ? (
          <Restored
            copy={restore.data}
            onClose={onClose}
            onOpen={
              onOpenCopy &&
              ((path) => {
                onClose()
                onOpenCopy(path)
              })
            }
          />
        ) : error ? (
          <QueryErrorState
            error={error}
            description={t('loadFailed')}
            retry={onRetry}
          />
        ) : !chosen ? (
          reading ? (
            <StateBlock state="loading" label={t('loading')} rows={2} />
          ) : (
            <StateBlock
              state="empty"
              title={t('empty.title')}
              description={t('empty.description')}
            />
          )
        ) : (
          <form
            className="flex flex-col gap-4"
            aria-busy={restore.isPending}
            onSubmit={(e) => {
              e.preventDefault()
              if (restore.isPending) return
              setRefusal(undefined)
              restore.mutate({
                scope: tenant,
                backup: chosen.backup,
                to: to.trim(),
                passphrase,
              })
            }}
          >
            <div className="flex flex-col gap-2">
              <p id={`${id}-backups`} className="text-body font-medium">
                {t('backups')}
              </p>
              <div
                role="radiogroup"
                aria-labelledby={`${id}-backups`}
                className="max-h-64 overflow-y-auto"
              >
                <BoxedList>
                  {items.map((b) => (
                    <BoxedListRow key={b.backup} flush>
                      <label className="flex min-h-[var(--density-row-list)] w-full min-w-0 cursor-pointer items-center gap-3.5 px-4 py-[9px]">
                        <input
                          type="radio"
                          name={`${id}-backup`}
                          value={b.backup}
                          checked={b.backup === chosen.backup}
                          disabled={restore.isPending}
                          onChange={() => setPicked(b.backup)}
                        />
                        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                          <span className="font-medium">
                            {formatDateTime(b.created_at)}
                          </span>
                          <PathText
                            value={b.backup}
                            copy={false}
                            size="small"
                            tone="muted"
                          />
                        </span>
                        <span className="shrink-0 text-end text-caption text-text-2 tabular-nums">
                          {t('files', { n: formatInt(b.files) })}
                          <br />
                          {formatBytes(b.size_bytes)}
                        </span>
                      </label>
                    </BoxedListRow>
                  ))}
                </BoxedList>
              </div>
            </div>
            <Field
              label={t('to.label')}
              description={t('to.hint', { name: copyName })}
              error={what('to')}
              fix={fix('to')}
            >
              <Input
                value={to}
                onChange={(e) => setTo(e.target.value)}
                placeholder={copyName}
                disabled={restore.isPending}
                autoComplete="off"
                spellCheck={false}
                mono
              />
            </Field>
            <Field
              label={t('passphrase.label')}
              description={t('passphrase.hint')}
              error={what('passphrase')}
              fix={fix('passphrase')}
            >
              <Input
                type="password"
                value={passphrase}
                onChange={(e) => setPassphrase(e.target.value)}
                disabled={restore.isPending}
                autoComplete="off"
              />
            </Field>
            <FieldError fix={fix('form')}>{what('form')}</FieldError>
            {restore.isPending && (
              <div className="flex items-start gap-3 text-body text-text-2">
                {/* No value: how long it takes is not known until it has ended. */}
                <Spinner
                  role="progressbar"
                  aria-label={t('working.label')}
                  className="mt-0.5"
                />
                <p role="status">{t('working.text')}</p>
              </div>
            )}
            <DialogFooter>
              <Button
                type="button"
                variant="secondary"
                onClick={onClose}
                disabled={restore.isPending}
                offlineOk
              >
                {t('common:actions.cancel')}
              </Button>
              <Button
                type="submit"
                variant="primary"
                disabled={restore.isPending}
              >
                {t('submit')}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}

/** What came back and where, then what did not. */
function Restored({
  copy,
  onClose,
  onOpen,
}: {
  copy: Awaited<ReturnType<typeof folderBackupsApi.restore>>
  onClose: () => void
  onOpen?: (path: string) => void
}) {
  const { t } = useTranslation(['folderBackups', 'common'])
  // The form this replaces held the focus.
  const here = useRef<HTMLDivElement>(null)
  useEffect(() => here.current?.focus(), [])
  return (
    <>
      <div
        ref={here}
        tabIndex={-1}
        className="flex min-w-0 flex-col gap-4 outline-none"
      >
        <KvList>
          <KvRow label={t('done.path')}>
            <PathText value={copy.path} wrap />
          </KvRow>
          <KvRow label={t('done.files')}>{formatInt(copy.files)}</KvRow>
          <KvRow label={t('done.size')}>{formatBytes(copy.size_bytes)}</KvRow>
        </KvList>
        {copy.links_left_out > 0 && (
          <Notice tone="warn" icon={<Link2Off />}>
            <p>
              {t('done.links', { n: formatInt(copy.links_left_out) })}{' '}
              {t('done.linksWhy')}{' '}
              {copy.links.length === 0
                ? t('done.linksUnnamed')
                : copy.links.length < copy.links_left_out
                  ? t('done.linksNamed', { n: formatInt(copy.links.length) })
                  : null}
            </p>
            {copy.links.length > 0 && (
              <div
                role="region"
                aria-label={t('done.linksList')}
                tabIndex={0}
                className="mt-2 max-h-40 overflow-y-auto focus-ring"
              >
                <ul className="flex flex-col gap-1">
                  {copy.links.map((link) => (
                    <li key={link.path} className="flex flex-wrap gap-x-2">
                      <PathText
                        value={link.path}
                        copy={false}
                        size="small"
                        wrap
                      />
                      <span aria-hidden>→</span>
                      <PathText
                        value={link.target}
                        copy={false}
                        size="small"
                        tone="muted"
                        wrap
                      />
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </Notice>
        )}
        {copy.entries_left_out > 0 && (
          <p className="text-body text-text-2">
            {t('done.entries', { n: formatInt(copy.entries_left_out) })}
          </p>
        )}
      </div>
      <DialogFooter>
        <Button
          type="button"
          variant={onOpen ? 'secondary' : 'primary'}
          onClick={onClose}
          offlineOk
        >
          {t('common:actions.close')}
        </Button>
        {onOpen && (
          <Button
            type="button"
            variant="primary"
            onClick={() => onOpen(copy.path)}
          >
            {t('done.open')}
          </Button>
        )}
      </DialogFooter>
    </>
  )
}
