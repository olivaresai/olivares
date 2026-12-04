// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useLicensedCapability } from './commercial-edition'
import { PanelSlot } from '@/components/ui/trust-chrome'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { useQuery } from '@tanstack/react-query'
import { Archive, Pencil, Plus } from 'lucide-react'
import { Suspense, useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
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
import { Spinner } from '@/components/ui/spinner'
import { toast } from '@/components/ui/toaster'
import {
  EDITION_SLOTS,
  type WorkspaceTemplateChoice,
} from '@/features/edition-slots'
import { PANEL_EXTENSIONS } from '@/features/extensions'
import {
  AAL,
  RequireAssurance,
  RequireAssuranceDialog,
} from '@/features/identity/assurance'
import { useOfferedPanels } from '@/features/panels'
import { ListTruncationBadge } from '@/features/_intel'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { slugify } from '@/lib/utils'
import { useModuleEnabled } from '@/stores/modules'
import { consoleApi, consoleKeys, type WorkspaceDTO } from './api'
import { FormError } from './roles-shared'
import { XScroll } from '@/components/data/scroll-edges'
import { StaticTable } from '@/components/data/static-table'

const EMPTY_WORKSPACES: WorkspaceDTO[] = []

export function ScopesTab() {
  const { t } = useTranslation(['console', 'common'])
  const { activeTenant, activeRole, isSuperadmin, can } = useAuth()
  const isOwner = isSuperadmin || activeRole === 'owner'

  const [wsCreateOpen, setWsCreateOpen] = useState(false)
  const [renameWorkspace, setRenameWorkspace] = useState<WorkspaceDTO | null>(
    null,
  )
  const [archive, setArchive] = useState<WorkspaceDTO | null>(null)
  // The organization tree (departments) is Business: its card comes from the
  // build's extensions.
  const extensionCards = useOfferedPanels(PANEL_EXTENSIONS.scopesCards)

  const workspaces = useQuery({
    queryKey: consoleKeys.workspaces(activeTenant),
    queryFn: () => consoleApi.listWorkspaces(),
    enabled: can('tenant:read'),
  })
  // Each write in this file carries the tenant of the click in its variables:
  // TanStack hands a pending mutation the newest options (mutationFn included)
  // on every render, so a tenant read from this render would change under a
  // paused write.
  const archiveMutation = usePrivilegedMutation<
    { id: string; tenant: string | null },
    WorkspaceDTO
  >({
    stepUpAction: 'manageAccess',
    mutationFn: ({ id, tenant }) =>
      consoleApi.updateWorkspace(id, { status: 'inactive' }, { tenant }),
    invalidateKeys: () => [consoleKeys.workspaces(activeTenant)],
    successMessage: t('console:workspaces.archived'),
    onDone: () => setArchive(null),
  })
  const wsItems =
    (can('tenant:read') && workspaces.data?.items) || EMPTY_WORKSPACES
  const StoredAgentGroups = EDITION_SLOTS.storedAgentGroups?.Section

  return (
    <div className="flex flex-col gap-8 pt-4">
      <section className="flex flex-col gap-3">
        <div className="flex items-start justify-between gap-3">
          <div>
            <h2 className="text-heading text-foreground">
              {t('console:workspaces.title')}
            </h2>
            <p className="max-w-2xl text-body text-muted-foreground">
              {t('console:workspaces.caption')}
            </p>
          </div>
          {isOwner && (
            <Button onClick={() => setWsCreateOpen(true)}>
              <Plus />
              {t('console:workspaces.create')}
            </Button>
          )}
        </div>
        <ListTruncationBadge
          query={workspaces}
          label={t('intel:notices.listTruncated', {
            n: workspaces.data?.items?.length ?? 0,
          })}
          hint={t('intel:notices.listTruncatedHint')}
          className="px-0 pt-0 pb-3"
          filas={workspaces.data?.items?.length ?? 0}
        />
        {workspaces.isLoading ? (
          <div className="flex justify-center py-8">
            <Spinner />
          </div>
        ) : workspaces.isError ? (
          <QueryErrorState
            error={workspaces.error}
            retry={() => void workspaces.refetch()}
          />
        ) : wsItems.length === 0 ? (
          <EmptyState
            action={
              isOwner ? (
                <Button onClick={() => setWsCreateOpen(true)}>
                  <Plus />
                  {t('console:workspaces.create')}
                </Button>
              ) : undefined
            }
            description={t('console:workspaces.noneHint')}
            title={t('console:workspaces.none')}
          />
        ) : (
          <XScroll
            className="rounded-lg border border-border"
            accessibleLabel={t('console:workspaces.title')}
          >
            <StaticTable>
              <thead>
                <tr>
                  <th>{t('console:workspaces.name')}</th>
                  <th>{t('console:workspaces.slug')}</th>
                  <th>{t('console:workspaces.status')}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {wsItems.map((ws) => (
                  <tr key={ws.id}>
                    <td className="font-medium text-foreground">
                      {ws.name}
                      {ws.is_default && (
                        <Badge variant="neutral" className="ml-2">
                          {t('console:workspaces.isDefault')}
                        </Badge>
                      )}
                    </td>
                    <td className="font-mono text-caption text-muted-foreground">
                      {ws.slug}
                    </td>
                    <td>
                      <Badge
                        variant={ws.status === 'active' ? 'success' : 'neutral'}
                      >
                        {ws.status}
                      </Badge>
                    </td>
                    <td className="text-right">
                      {isOwner && (
                        <div className="flex flex-wrap justify-end gap-1">
                          <Button
                            variant="ghost"
                            size="sm"
                            onClick={() => setRenameWorkspace(ws)}
                          >
                            <Pencil />
                            {t('console:workspaces.rename')}
                          </Button>
                          {!ws.is_default && ws.status === 'active' && (
                            <Button
                              variant="ghost"
                              size="sm"
                              onClick={() => setArchive(ws)}
                            >
                              <Archive />
                              {t('console:workspaces.archive')}
                            </Button>
                          )}
                        </div>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </StaticTable>
          </XScroll>
        )}
      </section>

      {extensionCards.map((p) => (
        <PanelSlot key={p.id}>
          <p.Component />
        </PanelSlot>
      ))}

      {StoredAgentGroups && (
        <Suspense fallback={null}>
          <StoredAgentGroups workspaces={wsItems} />
        </Suspense>
      )}

      <Dialog open={wsCreateOpen} onOpenChange={setWsCreateOpen}>
        <DialogContent className="max-w-lg">
          {wsCreateOpen && (
            <RequireAssurance minAal={AAL.HARDWARE} action="manageAccess">
              <WorkspaceForm onClose={() => setWsCreateOpen(false)} />
            </RequireAssurance>
          )}
        </DialogContent>
      </Dialog>

      <Dialog
        open={renameWorkspace !== null}
        onOpenChange={(open) => !open && setRenameWorkspace(null)}
      >
        <DialogContent className="max-w-lg">
          {renameWorkspace ? (
            <RequireAssurance minAal={AAL.HARDWARE} action="manageAccess">
              <WorkspaceRenameForm
                workspace={renameWorkspace}
                onClose={() => setRenameWorkspace(null)}
              />
            </RequireAssurance>
          ) : null}
        </DialogContent>
      </Dialog>

      {archive ? (
        <RequireAssuranceDialog
          minAal={AAL.HARDWARE}
          action="manageAccess"
          onOpenChange={(o) => !o && setArchive(null)}
          title={t('console:workspaces.archiveTitle')}
        >
          <ConfirmDialog
            open
            onOpenChange={(o) => !o && setArchive(null)}
            title={t('console:workspaces.archiveTitle')}
            description={t('console:workspaces.archiveBody')}
            confirmLabel={t('console:workspaces.archive')}
            tone="danger"
            pending={archiveMutation.isPending}
            onConfirm={() =>
              archiveMutation.mutate({ id: archive.id, tenant: activeTenant })
            }
          />
        </RequireAssuranceDialog>
      ) : null}
    </div>
  )
}

function WorkspaceRenameForm({
  workspace,
  onClose,
}: {
  workspace: WorkspaceDTO
  onClose: () => void
}) {
  const { t } = useTranslation(['console', 'common'])
  const { activeTenant } = useAuth()
  const [name, setName] = useState(workspace.name)
  const mutation = usePrivilegedMutation<
    { tenant: string | null },
    WorkspaceDTO
  >({
    stepUpAction: 'manageAccess',
    mutationFn: ({ tenant }) =>
      consoleApi.updateWorkspace(
        workspace.id,
        { name: name.trim() },
        { tenant },
      ),
    invalidateKeys: () => [consoleKeys.workspaces(activeTenant)],
    successMessage: t('console:workspaces.renamed'),
    onDone: onClose,
  })
  const nextName = name.trim()
  const valid = nextName !== '' && nextName !== workspace.name
  return (
    <>
      <DialogHeader>
        <DialogTitle>{t('console:workspaces.renameTitle')}</DialogTitle>
        <DialogDescription>
          {t('console:workspaces.renameBody')}
        </DialogDescription>
      </DialogHeader>
      <div className="flex flex-col gap-4">
        <Field
          label={t('console:workspaces.name')}
          htmlFor="ws-rename-name"
          required
        >
          <Input
            id="ws-rename-name"
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
        </Field>
        <FormError error={mutation.error} />
      </div>
      <DialogFooter>
        <Button
          variant="secondary"
          onClick={onClose}
          disabled={mutation.isPending}
          offlineOk
        >
          {t('common:actions.cancel')}
        </Button>
        <Button
          variant="primary"
          onClick={() => mutation.mutate({ tenant: activeTenant })}
          disabled={!valid || mutation.isPending}
        >
          {mutation.isPending && <Spinner size="sm" aria-hidden />}
          {t('console:workspaces.saveName')}
        </Button>
      </DialogFooter>
    </>
  )
}

function WorkspaceForm({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation(['console', 'common'])
  const { activeTenant, can } = useAuth()
  // A department's template is a source binding of the sourcescope module (EDITIONS P6,
  // Engineer): its permission is asked only where that module runs.
  const on = useModuleEnabled()
  const may = (permission: string) => can(permission) && on(permission)
  const [name, setName] = useState('')
  const [slug, setSlug] = useState('')
  const [slugEdited, setSlugEdited] = useState(false)
  const effectiveSlug = slugEdited ? slug : slugify(name)
  // A department starts from a session template: the one a launch of it runs under when it
  // names none, or must run under when the template is mandatory.
  const { canAuthor } = useLicensedCapability('engineer')
  const template =
    canAuthor && may('sourcescope:binding:write')
      ? EDITION_SLOTS.workspaceTemplate
      : undefined
  const currentTemplate = useRef(template)
  useLayoutEffect(() => {
    currentTemplate.current = template
  }, [template])
  const [choice, setChoice] = useState<WorkspaceTemplateChoice>({
    templateId: '',
    mandatory: false,
  })
  // The workspace this dialog made, and why its template is not assigned yet (null: it is, or none
  // was asked for). Both outlive a step-up that retries the mutation.
  const createdRef = useRef<WorkspaceDTO | null>(null)
  const unassignedRef = useRef<string | null>(null)
  const notAssigned = (reason: string) =>
    toast.error(t('console:workspaces.templateNotAssigned', { reason }))
  const mutation = usePrivilegedMutation<
    { tenant: string | null },
    WorkspaceDTO
  >({
    stepUpAction: 'manageAccess',
    mutationFn: async ({ tenant }) => {
      // A step-up on the binding retries this whole function: the workspace made by the
      // first attempt is kept, whatever is typed since, so the retry only assigns the template.
      const created =
        createdRef.current ??
        (createdRef.current = await consoleApi.createWorkspace(
          { name: name.trim(), slug: effectiveSlug.trim() },
          { tenant },
        ))
      const assignment = currentTemplate.current
      if (
        assignment &&
        choice.templateId !== '' &&
        may('sourcescope:binding:write')
      ) {
        try {
          await assignment.assign(created, choice, { tenant })
          unassignedRef.current = null
        } catch (e) {
          const reason = e instanceof Error ? e.message : String(e)
          if (e instanceof ApiError && e.isStepUpRequired) {
            unassignedRef.current = reason
            throw e
          }
          // The workspace exists: say so, and why its template is missing.
          notAssigned(reason)
        }
      }
      return created
    },
    invalidateKeys: () => [consoleKeys.workspaces(activeTenant)],
    successMessage: t('console:workspaces.created'),
    onDone: onClose,
  })
  const valid =
    name.trim() !== '' && /^[a-z0-9][a-z0-9-]*$/.test(effectiveSlug.trim())
  return (
    <>
      <DialogHeader>
        <DialogTitle>{t('console:workspaces.create')}</DialogTitle>
        <DialogDescription>{t('console:workspaces.caption')}</DialogDescription>
      </DialogHeader>
      <div className="flex flex-col gap-4">
        <Field label={t('console:workspaces.name')} htmlFor="ws-name" required>
          <Input
            id="ws-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field
          label={t('console:workspaces.slug')}
          htmlFor="ws-slug"
          description={t('console:workspaces.slugHint')}
          required
        >
          <Input
            id="ws-slug"
            value={effectiveSlug}
            onChange={(e) => {
              setSlug(e.target.value)
              setSlugEdited(true)
            }}
            mono
          />
        </Field>
        {template ? (
          <Suspense fallback={<Spinner />}>
            <template.Picker value={choice} onChange={setChoice} />
          </Suspense>
        ) : null}
      </div>
      <DialogFooter>
        <Button
          variant="secondary"
          onClick={() => {
            // Closing after a refused step-up leaves the workspace made without its template.
            if (createdRef.current && unassignedRef.current !== null)
              notAssigned(unassignedRef.current)
            onClose()
          }}
          disabled={mutation.isPending}
          offlineOk
        >
          {t('common:actions.cancel')}
        </Button>
        <Button
          variant="primary"
          onClick={() => mutation.mutate({ tenant: activeTenant })}
          disabled={!valid || mutation.isPending}
        >
          {mutation.isPending && <Spinner size="sm" aria-hidden />}
          {t('console:workspaces.create')}
        </Button>
      </DialogFooter>
    </>
  )
}
