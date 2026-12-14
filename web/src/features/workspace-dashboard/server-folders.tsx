// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { SELinuxFolderRefusalAlert } from '@/components/layout/selinux-folder-refusal'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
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
import { selinuxFolderRefusal } from '@/lib/api/errors'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { DEFAULT_DLP_MODE, type WorkspaceDTO } from '@/lib/api/sessions/types'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { folderName } from './folder-name'
import './i18n'

/**
 * The folders of the server, managed where people find them (journey 4): an administrator
 * of folders registers a folder of the server for its people, renames it and removes its
 * registration, from Files. The engine judges the path (the server's own data, a folder
 * of another person, a link that leads there) and its refusal is shown in its own words.
 */

/** Every read of the registered folders under this sign-in: Files, its search, New session. */
function folderKeys(tenant: string, epoch: number, ref?: string) {
  return [
    [...agentOpsKeys.boundaryScope(tenant, epoch), 'workspaces'],
    agentOpsKeys.workspaces(tenant),
    ...(ref ? [agentOpsKeys.workspace(tenant, ref)] : []),
  ]
}

export function AddServerFolderDialog({
  tenant,
  epoch,
  open,
  onOpenChange,
  onAdded,
}: {
  tenant: string
  epoch: number
  open: boolean
  onOpenChange: (open: boolean) => void
  onAdded: (folder: WorkspaceDTO) => void
}) {
  const { t } = useTranslation('workspaceDashboard')
  const [name, setName] = useState('')
  const [path, setPath] = useState('')
  const [access, setAccess] = useState<'rw' | 'ro'>('rw')
  const [selinuxError, setSelinuxError] = useState<unknown>(null)
  const add = usePrivilegedMutation<string, WorkspaceDTO>({
    stepUpAction: 'folders',
    mutationFn: (scope, authority) =>
      agentOpsApi.createWorkspace(
        {
          name: name.trim(),
          root_path: path.trim(),
          mount_mode: access,
          container_target: '',
          allow_subpaths: [],
          max_read_bytes: 0,
          dlp_mode: DEFAULT_DLP_MODE,
        },
        { tenant: scope, ...authority },
      ),
    invalidateKeys: (_, scope) => folderKeys(scope, epoch),
    successMessage: (folder) =>
      t('serverFolders.added', { name: folderName(folder) }),
    onError: (err) => {
      if (selinuxFolderRefusal(err)) {
        setSelinuxError(err)
        return true
      }
      return false
    },
    onDone: (folder) => {
      setName('')
      setPath('')
      setAccess('rw')
      setSelinuxError(null)
      onOpenChange(false)
      onAdded(folder)
    },
  })
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (add.isPending) return
        if (!o) setSelinuxError(null)
        onOpenChange(o)
      }}
    >
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t('serverFolders.addTitle')}</DialogTitle>
          <DialogDescription>
            {t('serverFolders.addDescription')}
          </DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault()
            if (!add.isPending && path.trim()) {
              setSelinuxError(null)
              add.mutate(tenant)
            }
          }}
        >
          <Field
            label={t('serverFolders.path')}
            description={t('serverFolders.pathHint')}
          >
            <Input
              value={path}
              onChange={(e) => {
                setPath(e.target.value)
                if (selinuxError) setSelinuxError(null)
              }}
              placeholder={t('serverFolders.pathPlaceholder')}
              mono
              required
            />
          </Field>
          <Field
            label={t('serverFolders.name')}
            description={t('serverFolders.nameHint')}
          >
            <Input
              value={name}
              onChange={(e) => setName(e.target.value)}
              maxLength={200}
            />
          </Field>
          <Field label={t('serverFolders.access')}>
            <Select
              value={access}
              onValueChange={(v) => setAccess(v as 'rw' | 'ro')}
            >
              <SelectTrigger aria-label={t('serverFolders.access')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="rw">
                  {t('serverFolders.accessWork')}
                </SelectItem>
                <SelectItem value="ro">
                  {t('serverFolders.accessRead')}
                </SelectItem>
              </SelectContent>
            </Select>
          </Field>
          {selinuxError ? (
            <SELinuxFolderRefusalAlert error={selinuxError} />
          ) : null}
          <DialogFooter>
            <Button
              type="button"
              variant="secondary"
              onClick={() => {
                setSelinuxError(null)
                onOpenChange(false)
              }}
              disabled={add.isPending}
              offlineOk
            >
              {t('serverFolders.cancel')}
            </Button>
            <Button
              type="submit"
              variant="primary"
              disabled={add.isPending || !path.trim()}
            >
              {add.isPending && <Spinner size="sm" />}
              {t('serverFolders.add')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

export function RenameServerFolderDialog({
  tenant,
  epoch,
  folder,
  onClose,
}: {
  tenant: string
  epoch: number
  folder: WorkspaceDTO | null
  onClose: () => void
}) {
  return (
    <Dialog open={folder !== null} onOpenChange={(o) => !o && onClose()}>
      {folder && (
        <RenameForm
          key={folder.workspace_ref}
          tenant={tenant}
          epoch={epoch}
          folder={folder}
          onClose={onClose}
        />
      )}
    </Dialog>
  )
}

function RenameForm({
  tenant,
  epoch,
  folder,
  onClose,
}: {
  tenant: string
  epoch: number
  folder: WorkspaceDTO
  onClose: () => void
}) {
  const { t } = useTranslation('workspaceDashboard')
  const [name, setName] = useState(folderName(folder))
  const rename = usePrivilegedMutation<string, WorkspaceDTO>({
    stepUpAction: 'folders',
    mutationFn: (scope, authority) =>
      agentOpsApi.renameWorkspace(folder.workspace_ref, name.trim(), {
        tenant: scope,
        ...authority,
      }),
    invalidateKeys: (_, scope) =>
      folderKeys(scope, epoch, folder.workspace_ref),
    successMessage: (renamed) =>
      t('serverFolders.renamed', { name: folderName(renamed) }),
    onDone: onClose,
  })
  return (
    <DialogContent className="max-w-lg">
      <DialogHeader>
        <DialogTitle>{t('serverFolders.renameTitle')}</DialogTitle>
        <DialogDescription>
          <PathText value={folder.root_path} copy={false} wrap />
        </DialogDescription>
      </DialogHeader>
      <form
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault()
          if (!rename.isPending && name.trim()) rename.mutate(tenant)
        }}
      >
        <Field label={t('serverFolders.name')}>
          <Input
            value={name}
            onChange={(e) => setName(e.target.value)}
            maxLength={200}
            required
          />
        </Field>
        <DialogFooter>
          <Button
            type="button"
            variant="secondary"
            onClick={onClose}
            disabled={rename.isPending}
            offlineOk
          >
            {t('serverFolders.cancel')}
          </Button>
          <Button
            type="submit"
            variant="primary"
            disabled={rename.isPending || !name.trim()}
          >
            {rename.isPending && <Spinner size="sm" />}
            {t('serverFolders.rename')}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  )
}

export function RemoveServerFolderDialog({
  tenant,
  epoch,
  folder,
  onClose,
  onRemoved,
}: {
  tenant: string
  epoch: number
  folder: WorkspaceDTO | null
  onClose: () => void
  onRemoved: () => void
}) {
  const { t } = useTranslation('workspaceDashboard')
  const remove = usePrivilegedMutation<
    { target: WorkspaceDTO; scope: string },
    { deleted: boolean }
  >({
    stepUpAction: 'folders',
    mutationFn: ({ target, scope }, authority) =>
      agentOpsApi.deleteWorkspace(target.workspace_ref, {
        tenant: scope,
        ...authority,
      }),
    invalidateKeys: (_, { target, scope }) =>
      folderKeys(scope, epoch, target.workspace_ref),
    successMessage: (_, { target }) =>
      t('serverFolders.removed', { name: folderName(target) }),
    onDone: () => {
      onClose()
      onRemoved()
    },
  })
  return (
    <ConfirmDialog
      open={folder !== null}
      onOpenChange={(o) => !o && onClose()}
      tone="danger"
      title={t('serverFolders.removeTitle', {
        name: folder ? folderName(folder) : '',
      })}
      description={t('serverFolders.removeDescription')}
      confirmLabel={t('serverFolders.remove')}
      pending={remove.isPending}
      onConfirm={() =>
        folder && remove.mutate({ target: folder, scope: tenant })
      }
    />
  )
}
