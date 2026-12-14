// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { FolderTree, HardDrive } from 'lucide-react'
import { useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { DataTable, type TableColumn } from '@/components/data/data-table'
import { QueryErrorState } from '@/components/layout/query-error-state'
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
import { EmptyState } from '@/components/ui/empty-state'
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
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Spinner } from '@/components/ui/spinner'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { useTabParam } from '@/lib/hooks/use-tab-param'
import { useUrlState } from '@/lib/hooks/use-url-state'
import { cn } from '@/lib/utils'
import { selinuxFolderRefusal } from '@/lib/api/errors'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import {
  mayChoosePermission,
  PERMISSION_CHOICES,
  PERMISSION_NAME,
} from './session-launch'
import { PersonalFoldersSwitch } from './personal-folders-switch'
import { StoredRestrictionNotice } from '@/features/restrictions/stored-restriction-notice'
import { WorkspaceBrowser } from './workspace-browser'
import { SessionTerminal } from '@/features/sessions/session-terminal'
import { WorkspaceWiki } from './workspace-wiki'
import {
  DEFAULT_DLP_MODE,
  type CreateWorkspaceRequest,
  type WorkspaceDTO,
} from '@/lib/api/sessions/types'
import { BringFolders } from '@/features/first-hour/bring-folders'
import '@/features/first-hour/i18n'
import './i18n'
import { WORKSPACE_METADATA } from '@/features/extensions'
import { mayOpen, useDistinctLabel } from '@/features/shared/folder-access'
import { TERMINAL_PERMISSION } from '@/features/sessions/terminal-drawer'

const PAGE = 100
const DEFAULT_MAX_READ = 5 * 1024 * 1024

/** WorkspacesPanel — register host roots, browse their governed file trees, deregister. */
export function WorkspacesPanel() {
  const { t } = useTranslation('agentops')
  const { activeTenant, can } = useAuth()
  const canAdmin = can('sessions:workspace:admin')
  // A shell in the folder: the terminal's own permission, which a member does not hold.
  const canTerminal = can(TERMINAL_PERMISSION)
  // The open workspace's tab is part of its place in the address (`?workspaceTab=`).
  const [workspaceTab, setWorkspaceTab] = useTabParam(
    canTerminal ? ['files', 'wiki', 'terminal'] : ['files', 'wiki'],
    { key: 'workspaceTab' },
  )

  const [createOpen, setCreateOpen] = useState(false)
  const [bringOpen, setBringOpen] = useState(false)
  const [confirmDel, setConfirmDel] = useState<WorkspaceDTO | null>(null)
  const [location, patchLocation] = useUrlState(
    ['workspace', 'path', 'file', 'workspaceTab'],
    {
      history: 'push',
    },
  )

  const query = useInfiniteQuery({
    queryKey: agentOpsKeys.workspaces(activeTenant, {
      limit: PAGE,
      pagination: 'cursor',
    }),
    queryFn: ({ pageParam }) =>
      agentOpsApi.listWorkspaces({
        limit: PAGE,
        pagination: 'cursor',
        cursor: pageParam,
      }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => (last.has_more ? last.cursor : undefined),
  })
  const rows = useMemo(
    () => query.data?.pages.flatMap((p) => p.items) ?? [],
    [query.data],
  )
  const listedBrowse = rows.find(
    (workspace) =>
      workspace.workspace_ref === location.workspace && mayOpen(workspace),
  )
  const browseQuery = useQuery({
    queryKey: agentOpsKeys.workspace(activeTenant, location.workspace ?? ''),
    queryFn: () =>
      agentOpsApi.getWorkspace(location.workspace!, { tenant: activeTenant! }),
    enabled: !!activeTenant && !!location.workspace && !listedBrowse,
  })
  const browse = listedBrowse ?? browseQuery.data ?? null

  // Deleting is NOT gated by AAL3 today (handlers_scoping.go does not call `requireAAL3` in
  // `handleDeleteWorkspace`), so this does NOT fix a reachable failure: it moves to the common
  // policy for consistency with the creation next to it and so that a ROLE 403 is counted as a
  // permission boundary —a calm warning— instead of as a red error.
  // The tenant travels in the variables, captured at the click (react-query
  // gives a paused mutation the newest render's closure); the hook also refuses
  // a resume across tenants.
  const del = usePrivilegedMutation<
    { workspace: WorkspaceDTO; tenant: string | null },
    { deleted: boolean }
  >({
    stepUpAction: 'folders',
    mutationFn: ({ workspace, tenant }, authority) =>
      agentOpsApi.deleteWorkspace(workspace.workspace_ref, {
        tenant,
        ...authority,
      }),
    invalidateKeys: () => [agentOpsKeys.workspaces(activeTenant)],
    successMessage: t('workspaces.deleted'),
    onDone: () => setConfirmDel(null),
  })

  // Beside the administrator's own, the «My files» listed here are those of people who left,
  // to manage and deregister (an active person's is theirs alone): each is named after the
  // person who owns it, so no two look alike.
  const distinct = useDistinctLabel()
  const columns = useMemo<TableColumn<WorkspaceDTO>[]>(() => {
    const named = (w: WorkspaceDTO) =>
      w.owner_name && w.personal_kind !== 'own'
        ? distinct(w.name || w.workspace_ref, w.owner_name)
        : w.name || w.workspace_ref
    const base: TableColumn<WorkspaceDTO>[] = [
      {
        id: 'name',
        header: t('workspaces.cols.name'),
        accessorFn: named,
        cell: ({ row }) => (
          <>
            <span className="font-medium text-foreground">
              {named(row.original)}
              {WORKSPACE_METADATA?.(row.original)}
            </span>
            {/* Listed to manage: deregister it; its files stay its owner's. */}
            {row.original.owner_left ? (
              <span className="block text-caption text-text-2">
                {t('workspaces.ownerLeft')}
              </span>
            ) : null}
          </>
        ),
      },
      {
        accessorKey: 'root_path',
        header: t('workspaces.cols.rootPath'),
        meta: { className: 'min-w-0 w-40 max-w-40 md:w-full md:max-w-0' },
        cell: ({ getValue }) => (
          <PathText value={getValue<string>()} tone="muted" size="small" />
        ),
      },
      {
        accessorKey: 'mount_mode',
        header: t('workspaces.cols.mount'),
        cell: ({ getValue }) => {
          const m = getValue<string>()
          return (
            <Pill tone={m === 'rw' ? 'strong' : 'muted'}>
              {t(`workspaces.mount.${m}`, { defaultValue: m })}
            </Pill>
          )
        },
      },
      {
        accessorKey: 'dlp_mode',
        header: t('workspaces.cols.dlp'),
        cell: ({ getValue }) => {
          const d = getValue<string>()
          return (
            <Pill
              tone={d === 'deny' ? 'danger' : d === 'off' ? 'muted' : 'warn'}
            >
              {t(`workspaces.dlp.${d}`, { defaultValue: d })}
            </Pill>
          )
        },
      },
      {
        accessorKey: 'state',
        header: t('workspaces.cols.state'),
        cell: ({ getValue }) => {
          const s = getValue<string>()
          return (
            <Pill tone={s === 'active' ? 'success' : 'muted'}>
              {t(`workspaces.wsState.${s}`, { defaultValue: s })}
            </Pill>
          )
        },
      },
      {
        id: 'actions',
        header: '',
        enableSorting: false,
        cell: ({ row }) => (
          <div className="flex items-center justify-end gap-1">
            {/* Another person's own folder is administered here, never opened: its
                files are theirs alone. */}
            {mayOpen(row.original) && (
              <Button
                variant="ghost"
                size="sm"
                onClick={() =>
                  patchLocation({
                    workspace: row.original.workspace_ref,
                    path: undefined,
                    file: undefined,
                    workspaceTab: undefined,
                  })
                }
              >
                <FolderTree className="size-3.5" />
                {t('workspaces.open')}
              </Button>
            )}
            {canAdmin && (
              <Button
                variant="destructive"
                size="sm"
                onClick={() => setConfirmDel(row.original)}
              >
                {t('workspaces.deleteConfirm')}
              </Button>
            )}
          </div>
        ),
      },
    ]
    return base
  }, [t, canAdmin, patchLocation, distinct])

  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center justify-between">
        <p className="text-body text-muted-foreground">
          {t('workspaces.subtitle')}
        </p>
        {canAdmin && (
          <div className="flex items-center gap-2">
            <Button
              variant="ghost"
              size="sm"
              onClick={() => setBringOpen(true)}
            >
              {t('firstHour:bring.title')}
            </Button>
            <Button
              variant="primary"
              size="sm"
              onClick={() => setCreateOpen(true)}
            >
              <HardDrive className="size-3.5" />
              {t('workspaces.register')}
            </Button>
          </div>
        )}
      </div>
      {canAdmin && <PersonalFoldersSwitch />}
      {canAdmin && <StoredRestrictionNotice kind="folders" />}

      <DataTable
        columns={columns}
        data={rows}
        isLoading={query.isLoading}
        error={query.error}
        onRetry={() => void query.refetch()}
        getRowId={(w) => w.workspace_ref}
        searchable
        searchPlaceholder={t('search')}
        stickyHeader
        hasMore={!!query.hasNextPage}
        onLoadMore={() => void query.fetchNextPage()}
        isFetchingMore={query.isFetchingNextPage}
        label={t('workspaces.title')}
        empty={
          <EmptyState
            icon={<HardDrive />}
            title={t('workspaces.empty.title')}
            description={t('workspaces.empty.description')}
          />
        }
      />

      {canAdmin && (
        <WorkspaceCreateDialog open={createOpen} onOpenChange={setCreateOpen} />
      )}
      {canAdmin && (
        <Dialog open={bringOpen} onOpenChange={setBringOpen}>
          <DialogContent className="max-w-3xl">
            <DialogHeader>
              <DialogTitle>{t('firstHour:bring.title')}</DialogTitle>
              <DialogDescription>{t('firstHour:bring.body')}</DialogDescription>
            </DialogHeader>
            <BringFolders onSkip={() => setBringOpen(false)} />
          </DialogContent>
        </Dialog>
      )}

      <ConfirmDialog
        open={confirmDel !== null}
        onOpenChange={(o) => !o && setConfirmDel(null)}
        tone="danger"
        title={t('workspaces.deleteTitle')}
        description={t('workspaces.deleteBody')}
        confirmLabel={t('workspaces.deleteConfirm')}
        pending={del.isPending}
        onConfirm={() =>
          confirmDel &&
          del.mutate({ workspace: confirmDel, tenant: activeTenant })
        }
      />

      <Sheet
        open={browse !== null}
        onOpenChange={(open) => {
          if (!open)
            patchLocation({
              workspace: undefined,
              path: undefined,
              file: undefined,
              workspaceTab: undefined,
            })
        }}
      >
        <SheetContent className="flex w-full flex-col gap-3 overflow-y-auto sm:max-w-5xl">
          {browse && (
            <>
              <SheetHeader>
                <SheetTitle className="flex items-center gap-2">
                  <FolderTree className="size-4 text-text-2" />
                  <span className="truncate">
                    {browse.name || browse.workspace_ref}
                  </span>
                </SheetTitle>
                <SheetDescription>
                  <PathText value={browse.root_path} copy={false} wrap />
                </SheetDescription>
              </SheetHeader>
              <ReadOnlyFolders workspace={browse} canAdmin={canAdmin} />
              <DefaultPermission workspace={browse} canAdmin={canAdmin} />
              <Tabs value={workspaceTab} onValueChange={setWorkspaceTab}>
                <TabsList aria-label={browse.name || browse.workspace_ref}>
                  <TabsTrigger value="files">{t('browser.title')}</TabsTrigger>
                  <TabsTrigger value="wiki">{t('wiki.title')}</TabsTrigger>
                  {canTerminal && (
                    <TabsTrigger value="terminal">
                      {t('sessions:terminal.title')}
                    </TabsTrigger>
                  )}
                </TabsList>
                <TabsContent value="files">
                  <WorkspaceBrowser workspace={browse} />
                </TabsContent>
                <TabsContent value="wiki">
                  <WorkspaceWiki workspace={browse} />
                </TabsContent>
                {canTerminal && (
                  <TabsContent value="terminal">
                    <SessionTerminal
                      workspaceRef={browse.workspace_ref}
                      root={browse.root_path}
                    />
                  </TabsContent>
                )}
              </Tabs>
            </>
          )}
        </SheetContent>
      </Sheet>
    </div>
  )
}

/** The folders a session in this workspace may read and never change. The list is the
 * engine's own: read fresh, replaced whole on save, then read again. Nothing is listed or edited
 * before that read succeeds: a pending or failed read is not an empty list, and a save from it
 * would replace the saved list. The console does not canonicalize or probe a path; the engine
 * refuses one it cannot hold, in its own words. */
function ReadOnlyFolders({
  workspace,
  canAdmin,
}: {
  workspace: WorkspaceDTO
  canAdmin: boolean
}) {
  const { t } = useTranslation('agentops')
  const { activeTenant } = useAuth()
  const workspaceRef = workspace.workspace_ref
  const current = useQuery({
    queryKey: agentOpsKeys.workspace(activeTenant, workspaceRef),
    queryFn: () => agentOpsApi.getWorkspace(workspaceRef),
  })
  const [draft, setDraft] = useState<string[] | null>(null)
  const [path, setPath] = useState('')
  const [selinuxError, setSelinuxError] = useState<unknown>(null)
  const folders = draft ?? current.data?.read_only_folders ?? []
  // The tenant travels in the variables, captured at the click (react-query
  // gives a paused mutation the newest render's closure); the hook also refuses
  // a resume across tenants.
  const save = usePrivilegedMutation<
    { list: string[]; tenant: string | null },
    WorkspaceDTO
  >({
    stepUpAction: 'folders',
    mutationFn: ({ list, tenant }, authority) =>
      agentOpsApi.setWorkspaceReadOnlyFolders(workspaceRef, list, {
        tenant,
        ...authority,
      }),
    invalidateKeys: () => [
      agentOpsKeys.workspace(activeTenant, workspaceRef),
      agentOpsKeys.workspaces(activeTenant),
    ],
    successMessage: t('workspaces.readOnly.saved'),
    onError: (err) => {
      if (selinuxFolderRefusal(err)) {
        setSelinuxError(err)
        return true
      }
      return false
    },
    onDone: () => {
      setDraft(null)
      setSelinuxError(null)
    },
  })
  const add = () => {
    if (path && !folders.includes(path)) setDraft([...folders, path])
    setPath('')
    setSelinuxError(null)
  }
  return (
    <section className="flex flex-col gap-2 rounded-md border border-border p-3">
      <h3 className="text-body font-medium text-foreground">
        {t('workspaces.readOnly.title')}
      </h3>
      <p className="text-caption text-muted-foreground">
        {t('workspaces.readOnly.description')}
      </p>
      {current.isPending ? (
        <Spinner />
      ) : current.isError ? (
        <QueryErrorState
          error={current.error}
          retry={() => current.refetch()}
        />
      ) : folders.length === 0 ? (
        <p className="text-caption text-muted-foreground">
          {t('workspaces.readOnly.empty')}
        </p>
      ) : (
        <ul className="flex flex-col gap-1">
          {folders.map((folder) => (
            <li
              key={folder}
              className="flex items-center justify-between gap-2"
            >
              <PathText value={folder} />
              {canAdmin && (
                <Button
                  variant="ghost"
                  size="sm"
                  aria-label={t('workspaces.readOnly.removeLabel', { folder })}
                  onClick={() => setDraft(folders.filter((f) => f !== folder))}
                >
                  {t('workspaces.readOnly.remove')}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {canAdmin && current.isSuccess && (
        <>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              add()
            }}
            className="flex flex-wrap items-end gap-2"
          >
            <Field
              label={t('workspaces.readOnly.folder')}
              className="min-w-0 flex-1"
            >
              <Input
                value={path}
                onChange={(e) => setPath(e.target.value)}
                placeholder={t('workspaces.readOnly.folderPlaceholder')}
                mono
              />
            </Field>
            <Button
              type="submit"
              variant="secondary"
              size="sm"
              disabled={!path}
            >
              {t('workspaces.readOnly.add')}
            </Button>
          </form>
          {selinuxError ? (
            <SELinuxFolderRefusalAlert error={selinuxError} />
          ) : null}
          <div className="flex justify-end gap-2">
            {draft !== null && (
              <Button
                variant="ghost"
                size="sm"
                onClick={() => {
                  setDraft(null)
                  setSelinuxError(null)
                }}
              >
                {t('workspaces.readOnly.discard')}
              </Button>
            )}
            <Button
              variant="primary"
              size="sm"
              disabled={draft === null || save.isPending}
              onClick={() => {
                if (draft) {
                  setSelinuxError(null)
                  save.mutate({ list: draft, tenant: activeTenant })
                }
              }}
            >
              {t('workspaces.readOnly.save')}
            </Button>
          </div>
        </>
      )}
    </section>
  )
}

/** The permission a session started in this folder is offered first. It is the
 * engine's own: read fresh, saved on its own by name, then read again. Full is offered only to
 * someone who may run it, as the engine decides; nothing is chosen before that read succeeds. */
function DefaultPermission({
  workspace,
  canAdmin,
}: {
  workspace: WorkspaceDTO
  canAdmin: boolean
}) {
  const { t } = useTranslation(['agentops', 'firstHour'])
  const { activeTenant, can } = useAuth()
  const workspaceRef = workspace.workspace_ref
  const current = useQuery({
    queryKey: agentOpsKeys.workspace(activeTenant, workspaceRef),
    queryFn: () => agentOpsApi.getWorkspace(workspaceRef),
  })
  const [draft, setDraft] = useState<string | null>(null)
  const saved = current.data?.default_permission ?? ''
  const chosen = draft ?? saved
  const mayRunAdmin = can('sessions:run:admin')
  // The tenant travels in the variables, captured at the click (react-query
  // gives a paused mutation the newest render's closure); the hook also refuses
  // a resume across tenants.
  const save = usePrivilegedMutation<
    { name: string; tenant: string | null },
    WorkspaceDTO
  >({
    stepUpAction: 'folders',
    mutationFn: ({ name, tenant }, authority) =>
      agentOpsApi.setWorkspaceDefaultPermission(workspaceRef, name, {
        tenant,
        ...authority,
      }),
    invalidateKeys: () => [
      agentOpsKeys.workspace(activeTenant, workspaceRef),
      agentOpsKeys.workspaces(activeTenant),
    ],
    successMessage: t('agentops:workspaces.defaultPermission.saved'),
    onDone: () => setDraft(null),
  })
  const options = [
    {
      value: '',
      label: t('agentops:workspaces.defaultPermission.none'),
      full: false,
      restricted: false,
    },
    ...PERMISSION_CHOICES.filter(
      // A saved Full or Auto stays visible, unchoosable, to someone who may not run it.
      (c) =>
        mayChoosePermission(c, mayRunAdmin) || saved === PERMISSION_NAME[c],
    ).map((c) => ({
      value: PERMISSION_NAME[c],
      label: t(`firstHour:permission.${c}`),
      full: c === 'full',
      restricted: !mayChoosePermission(c, mayRunAdmin),
    })),
  ]
  return (
    <section className="flex flex-col gap-2 rounded-md border border-border p-3">
      <h3 className="text-body font-medium text-foreground">
        {t('agentops:workspaces.defaultPermission.title')}
      </h3>
      <p className="text-caption text-muted-foreground">
        {t('agentops:workspaces.defaultPermission.description')}
      </p>
      {/* A failed read is the read-only folders' above: the same request, so the sheet
          has one alert and one retry, and nothing is chosen from a failed read. */}
      {current.isPending ? (
        <Spinner />
      ) : current.isSuccess ? (
        <>
          <div
            role="radiogroup"
            aria-label={t('agentops:workspaces.defaultPermission.label')}
            className="flex flex-col gap-1.5"
          >
            {options.map((o) => (
              <label
                key={o.value}
                className="flex items-center gap-2 text-body text-foreground"
              >
                <input
                  type="radio"
                  name={`default-permission-${workspaceRef}`}
                  value={o.value}
                  checked={chosen === o.value}
                  disabled={!canAdmin || o.restricted}
                  onChange={() => setDraft(o.value)}
                />
                <span className={o.full ? 'text-warning' : undefined}>
                  {o.label}
                </span>
              </label>
            ))}
          </div>
          {canAdmin && (
            <div className="flex justify-end gap-2">
              {draft !== null && (
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => setDraft(null)}
                >
                  {t('agentops:workspaces.defaultPermission.discard')}
                </Button>
              )}
              <Button
                variant="primary"
                size="sm"
                disabled={draft === null || save.isPending}
                onClick={() =>
                  draft !== null &&
                  save.mutate({ name: draft, tenant: activeTenant })
                }
              >
                {t('agentops:workspaces.defaultPermission.save')}
              </Button>
            </div>
          )}
        </>
      ) : null}
    </section>
  )
}

function Pill({
  tone,
  children,
}: {
  tone: 'strong' | 'success' | 'warn' | 'danger' | 'muted'
  children: ReactNode
}) {
  const cls = {
    strong: 'border-line-strong bg-active text-text',
    success: 'border-success-line bg-success-soft text-success',
    warn: 'border-warning-line bg-warning-soft text-warning',
    danger: 'border-danger-line bg-danger-soft text-danger',
    muted: 'border-border bg-muted text-muted-foreground',
  }[tone]
  return (
    <span
      className={cn(
        'inline-flex items-center rounded-sm border px-1.5 py-0.5 text-metadata font-medium',
        cls,
      )}
    >
      {children}
    </span>
  )
}

function WorkspaceCreateDialog({
  open,
  onOpenChange,
}: {
  open: boolean
  onOpenChange: (o: boolean) => void
}) {
  const { t } = useTranslation('agentops')
  const { activeTenant } = useAuth()

  const [name, setName] = useState('')
  const [rootPath, setRootPath] = useState('')
  const [mountMode, setMountMode] = useState<'rw' | 'ro'>('rw')
  const [containerTarget, setContainerTarget] = useState('')
  const [allowSubpaths, setAllowSubpaths] = useState('')
  const [maxRead, setMaxRead] = useState(String(DEFAULT_MAX_READ))
  const [dlpMode, setDlpMode] = useState<'label' | 'deny' | 'off'>(
    DEFAULT_DLP_MODE,
  )
  const [selinuxError, setSelinuxError] = useState<unknown>(null)

  const reset = () => {
    setName('')
    setRootPath('')
    setMountMode('rw')
    setContainerTarget('')
    setAllowSubpaths('')
    setMaxRead(String(DEFAULT_MAX_READ))
    setDlpMode(DEFAULT_DLP_MODE)
    setSelinuxError(null)
  }

  // ⛔ HERE THERE WAS A FAILURE REACHABLE TODAY, traced end to end:
  //   workspaces-panel → agentOpsApi.createWorkspace → POST /workspaces →
  //   handleCreateWorkspace (core/api/handlers_scoping.go:143) → s.requireAAL3(...) (:151).
  // With the session below AAL3 the engine answers 403 with `code: step_up_required`, and this
  // `onError` rendered it as `toast.error(err.message)`: a RED error saying «assurance
  // level too low», with no ceremony and no way out. Neither this component nor its two ancestors
  // (agentops/index.tsx, an internal design note (not shipped)) wrap anything in
  // `RequireAssurance`, so there was no other net underneath.
  //
  // `usePrivilegedMutation` is the common policy: it opens the ceremony with the code, resumes the
  // call on elevation (with a budget of ONE retry) and leaves the ROLE 403 as a calm
  // warning instead of a red error.
  // The tenant travels in the variables, captured at the click (react-query
  // gives a paused mutation the newest render's closure); the hook also refuses
  // a resume across tenants.
  const create = usePrivilegedMutation<string | null, WorkspaceDTO>({
    stepUpAction: 'folders',
    mutationFn: (tenant, authority) => {
      const body: CreateWorkspaceRequest = {
        name: name.trim(),
        root_path: rootPath.trim(),
        mount_mode: mountMode,
        container_target: containerTarget.trim(),
        allow_subpaths: allowSubpaths
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean),
        max_read_bytes: Number(maxRead) || DEFAULT_MAX_READ,
        dlp_mode: dlpMode,
      }
      return agentOpsApi.createWorkspace(body, { tenant, ...authority })
    },
    invalidateKeys: () => [agentOpsKeys.workspaces(activeTenant)],
    successMessage: t('workspaces.create.success'),
    onError: (err) => {
      if (selinuxFolderRefusal(err)) {
        setSelinuxError(err)
        return true
      }
      return false
    },
    onDone: () => {
      reset()
      onOpenChange(false)
    },
  })

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (create.isPending) return
        if (!o) setSelinuxError(null)
        onOpenChange(o)
      }}
    >
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t('workspaces.create.title')}</DialogTitle>
          <DialogDescription>
            {t('workspaces.create.description')}
          </DialogDescription>
        </DialogHeader>
        <form
          onSubmit={(e) => {
            e.preventDefault()
            if (!create.isPending) {
              setSelinuxError(null)
              create.mutate(activeTenant)
            }
          }}
          className="flex flex-col gap-3"
        >
          <Field label={t('workspaces.create.name')}>
            <Input
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={t('workspaces.create.namePlaceholder')}
            />
          </Field>
          <Field
            label={t('workspaces.create.rootPath')}
            description={t('workspaces.create.rootPathHint')}
          >
            <Input
              value={rootPath}
              onChange={(e) => {
                setRootPath(e.target.value)
                if (selinuxError) setSelinuxError(null)
              }}
              placeholder={t('workspaces.create.rootPathPlaceholder')}
              mono
              required
            />
          </Field>
          <div className="grid grid-cols-2 gap-3">
            <Field label={t('workspaces.create.mountMode')}>
              <Select
                value={mountMode}
                onValueChange={(v) => setMountMode(v as 'rw' | 'ro')}
              >
                <SelectTrigger aria-label={t('workspaces.create.mountMode')}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="rw">{t('workspaces.mount.rw')}</SelectItem>
                  <SelectItem value="ro">{t('workspaces.mount.ro')}</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            <Field label={t('workspaces.create.dlpMode')}>
              <Select
                value={dlpMode}
                onValueChange={(v) => setDlpMode(v as 'label' | 'deny' | 'off')}
              >
                <SelectTrigger aria-label={t('workspaces.create.dlpMode')}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="label">
                    {t('workspaces.dlp.label')}
                  </SelectItem>
                  <SelectItem value="deny">
                    {t('workspaces.dlp.deny')}
                  </SelectItem>
                  <SelectItem value="off">{t('workspaces.dlp.off')}</SelectItem>
                </SelectContent>
              </Select>
            </Field>
          </div>
          <div className="grid grid-cols-2 gap-3">
            <Field label={t('workspaces.create.containerTarget')}>
              <Input
                value={containerTarget}
                onChange={(e) => setContainerTarget(e.target.value)}
                placeholder={t('workspaces.create.containerTargetPlaceholder')}
                mono
              />
            </Field>
            <Field label={t('workspaces.create.maxReadBytes')}>
              <Input
                type="number"
                value={maxRead}
                onChange={(e) => setMaxRead(e.target.value)}
                mono
              />
            </Field>
          </div>
          <Field
            label={t('workspaces.create.allowSubpaths')}
            description={t('workspaces.create.allowSubpathsHint')}
          >
            <Input
              value={allowSubpaths}
              onChange={(e) => setAllowSubpaths(e.target.value)}
              placeholder={t('workspaces.create.allowSubpathsPlaceholder')}
              mono
            />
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
              disabled={create.isPending}
              offlineOk
            >
              {t('browser.cancel')}
            </Button>
            <Button
              type="submit"
              variant="primary"
              disabled={create.isPending || !rootPath.trim()}
            >
              {create.isPending && <Spinner className="size-3.5" />}
              {create.isPending
                ? t('workspaces.create.submitting')
                : t('workspaces.create.submit')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
