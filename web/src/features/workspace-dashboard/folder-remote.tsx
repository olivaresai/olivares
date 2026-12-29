// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Button } from '@/components/ui/button'
import { DisabledReason } from '@/components/ui/disabled-reason'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { PathText } from '@/components/ui/path-text'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import { StateBlock } from '@/components/ui/state-block'
import { gitpublishKeys } from '@/features/gitpublish/api'
import { isRefusal } from '@/lib/api/query'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type {
  FolderRemoteDTO,
  FolderRemoteKind,
  WorkspaceDTO,
} from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { folderName } from './folder-name'
import './i18n'

const KINDS: FolderRemoteKind[] = [
  'github',
  'gitlab',
  'gitea',
  'forgejo',
  'git',
]

/** The kind the engine answered, when it is one this console names (the answer's
 * field is a plain string). */
function knownKind(kind: string | undefined): FolderRemoteKind | undefined {
  return KINDS.find((k) => k === kind)
}

/**
 * A registered folder's own remote: where its sessions' Changes publish, and
 * the credential the engine publishes with. Whoever reads the folder reads where it
 * publishes; its registrar (the person of their own folder, an administrator of folders
 * for a shared one) sets it; an administrator of folders also removes it. The credential
 * is sealed in the server: typed once, never shown again, never given to a session.
 */
export function FolderRemoteDialog({
  tenant,
  folder,
  onClose,
}: {
  tenant: string
  folder: WorkspaceDTO | null
  onClose: () => void
}) {
  return (
    <Dialog open={folder !== null} onOpenChange={(o) => !o && onClose()}>
      {folder && (
        <FolderRemoteContent
          key={folder.workspace_ref}
          tenant={tenant}
          folder={folder}
          onClose={onClose}
        />
      )}
    </Dialog>
  )
}

/** Query key for a registered folder's remote under the given tenant scope. */
function folderRemoteKey(tenant: string, ref: string) {
  return [...agentOpsKeys.workspace(tenant, ref), 'remote'] as const
}

function FolderRemoteContent({
  tenant,
  folder,
  onClose,
}: {
  tenant: string
  folder: WorkspaceDTO
  onClose: () => void
}) {
  const { t } = useTranslation('workspaceDashboard')
  const { can } = useAuth()
  const remote = useQuery({
    queryKey: folderRemoteKey(tenant, folder.workspace_ref),
    queryFn: ({ signal }) =>
      agentOpsApi.getWorkspaceRemote(folder.workspace_ref, { tenant, signal }),
  })
  const [editing, setEditing] = useState(false)
  const current = remote.data
  const mayRemove =
    !!current?.remote && (current.can_set || can('sessions:workspace:admin'))
  const remove = usePrivilegedMutation<string, FolderRemoteDTO>({
    stepUpAction: 'publishing',
    mutationFn: (scope, authority) =>
      agentOpsApi.deleteWorkspaceRemote(folder.workspace_ref, {
        tenant: scope,
        ...authority,
      }),
    invalidateKeys: (_, scope) => [
      folderRemoteKey(scope, folder.workspace_ref),
      gitpublishKeys.targets(scope),
    ],
    successMessage: t('folderRemote.removed'),
  })

  return (
    <DialogContent className="max-w-lg">
      <DialogHeader>
        <DialogTitle>
          {t('folderRemote.title', { name: folderName(folder) })}
        </DialogTitle>
        <DialogDescription>{t('folderRemote.description')}</DialogDescription>
      </DialogHeader>
      {remote.isPending ? (
        <StateBlock state="loading" label={t('folderRemote.loading')} />
      ) : remote.isError && (!remote.data || isRefusal(remote.error)) ? (
        <QueryErrorState
          error={remote.error}
          description={t('folderRemote.loadFailed')}
          retry={() => void remote.refetch()}
        />
      ) : editing || (!current?.remote && current?.can_set) ? (
        <FolderRemoteForm
          tenant={tenant}
          folder={folder}
          current={current}
          onDone={() => setEditing(false)}
          onCancel={current?.remote ? () => setEditing(false) : onClose}
        />
      ) : (
        <>
          {current?.remote ? (
            <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-body">
              <dt className="text-text-2">{t('folderRemote.remote')}</dt>
              <dd className="min-w-0">
                <PathText value={current.remote} copy={false} wrap />
              </dd>
              <dt className="text-text-2">{t('folderRemote.kind')}</dt>
              <dd>
                {t(`folderRemote.kinds.${knownKind(current.kind) ?? 'git'}`)}
              </dd>
              <dt className="text-text-2">{t('folderRemote.base')}</dt>
              <dd className="font-mono">{current.base}</dd>
              <dt className="sr-only">{t('folderRemote.pullRequests')}</dt>
              <dd className="col-span-2 text-text-2">
                {current.pull_requests
                  ? t('folderRemote.opensPullRequests')
                  : t('folderRemote.pushOnly')}
              </dd>
            </dl>
          ) : (
            <p className="text-body text-text-2">{t('folderRemote.none')}</p>
          )}
          {!current?.can_set && (
            <p className="text-caption text-text-2">
              {t('folderRemote.registrarSets')}
            </p>
          )}
          <DialogFooter>
            {mayRemove && (
              <Button
                type="button"
                variant="destructive"
                disabled={remove.isPending}
                onClick={() => remove.mutate(tenant)}
              >
                {remove.isPending && <Spinner size="sm" />}
                {t('folderRemote.remove')}
              </Button>
            )}
            {current?.can_set && (
              <Button
                type="button"
                variant="secondary"
                onClick={() => setEditing(true)}
              >
                {t('folderRemote.change')}
              </Button>
            )}
            <Button type="button" variant="primary" onClick={onClose} offlineOk>
              {t('folderRemote.close')}
            </Button>
          </DialogFooter>
        </>
      )}
    </DialogContent>
  )
}

function FolderRemoteForm({
  tenant,
  folder,
  current,
  onDone,
  onCancel,
}: {
  tenant: string
  folder: WorkspaceDTO
  current?: FolderRemoteDTO
  onDone: () => void
  onCancel: () => void
}) {
  const { t } = useTranslation('workspaceDashboard')
  const [remote, setRemote] = useState(current?.remote ?? '')
  const [kind, setKind] = useState<FolderRemoteKind>(
    knownKind(current?.kind) ?? 'gitea',
  )
  const [base, setBase] = useState(current?.base ?? 'main')
  const [credential, setCredential] = useState('')
  const save = usePrivilegedMutation<string, FolderRemoteDTO>({
    stepUpAction: 'publishing',
    mutationFn: (scope, authority) =>
      agentOpsApi.setWorkspaceRemote(
        folder.workspace_ref,
        { remote: remote.trim(), kind, base: base.trim(), credential },
        { tenant: scope, ...authority },
      ),
    invalidateKeys: (_, scope) => [
      folderRemoteKey(scope, folder.workspace_ref),
      gitpublishKeys.targets(scope),
    ],
    successMessage: t('folderRemote.saved'),
    onDone: () => {
      setCredential('')
      onDone()
    },
  })
  return (
    <form
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault()
        if (!save.isPending && remote.trim() && credential) save.mutate(tenant)
      }}
    >
      <Field
        label={t('folderRemote.remote')}
        description={t('folderRemote.remoteHint')}
      >
        <Input
          value={remote}
          onChange={(e) => setRemote(e.target.value)}
          placeholder={t('folderRemote.remotePlaceholder')}
          mono
          required
        />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label={t('folderRemote.kind')}>
          <Select
            value={kind}
            onValueChange={(v) => setKind(v as FolderRemoteKind)}
          >
            <SelectTrigger aria-label={t('folderRemote.kind')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {KINDS.map((k) => (
                <SelectItem key={k} value={k}>
                  {t(`folderRemote.kinds.${k}`)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
        <Field label={t('folderRemote.base')}>
          <Input value={base} onChange={(e) => setBase(e.target.value)} mono />
        </Field>
      </div>
      <Field
        label={t('folderRemote.credential')}
        description={
          kind === 'git'
            ? `${t('folderRemote.credentialHint')} ${t('folderRemote.credentialHintGit')}`
            : t('folderRemote.credentialHint')
        }
      >
        <Input
          type="password"
          autoComplete="off"
          value={credential}
          onChange={(e) => setCredential(e.target.value)}
          required
        />
      </Field>
      <DialogFooter>
        <Button
          type="button"
          variant="secondary"
          onClick={onCancel}
          disabled={save.isPending}
          offlineOk
        >
          {t('folderRemote.cancel')}
        </Button>
        <DisabledReason
          mode="native"
          layout="inline"
          disabled={!remote.trim() || !credential}
          reason={
            !remote.trim() && !credential
              ? t('folderRemote.missingBoth')
              : !remote.trim()
                ? t('folderRemote.missingRemote')
                : t('folderRemote.missingCredential')
          }
        >
          <Button
            type="submit"
            variant="primary"
            disabled={save.isPending || !remote.trim() || !credential}
          >
            {save.isPending && <Spinner size="sm" />}
            {t('folderRemote.save')}
          </Button>
        </DisabledReason>
      </DialogFooter>
    </form>
  )
}
