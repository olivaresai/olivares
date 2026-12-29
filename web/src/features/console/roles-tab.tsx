// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useLicensedCapability } from './commercial-edition'
import {
  EditionRefusalNote,
  QueryErrorState,
} from '@/components/layout/query-error-state'
import { skipToken, useQuery } from '@tanstack/react-query'
import {
  KeyRound,
  Layers,
  Pencil,
  Plus,
  ShieldCheck,
  Trash2,
} from 'lucide-react'
import { Suspense, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { Spinner } from '@/components/ui/spinner'
import { AAL, RequireAssurance } from '@/features/identity/assurance'
import {
  useProvisionedGroups,
  useStoredAgentGroups,
} from '@/features/shared/use-stored-agent-groups'
import { useAuth } from '@/lib/auth/context'
import { usePermissionWords } from '@/lib/auth/permission-words'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import {
  consoleApi,
  consoleKeys,
  type CustomRoleDTO,
  type DelegationAuthorityDTO,
  type PermGroupDTO,
  type RBACCatalogDTO,
  type ScopedGrantDTO,
} from './api'
import { AccessReviewSection } from './roles-access-review-section'
import { permissionKindName, scopeLabel } from './roles-shared'
import { XScroll } from '@/components/data/scroll-edges'
import { StaticTable } from '@/components/data/static-table'
import {
  EDITION_SLOTS,
  type FolderChoice,
  type FoldersFailed,
} from '@/features/edition-slots'
import { folderName } from '@/features/workspace-dashboard/folder-name'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { ListTooLongError, READ_ALL_PAGES, readAllPages } from './read-all'
import { PANEL_EXTENSIONS } from '@/features/extensions'
import { GRANT_CREATION, useConsoleOperation } from './console-authority'
import { useConsoleDraft, useDiscardConsoleDraft } from './console-drafts'
import '@/features/shared/i18n'

/**
 * RolesTab is the FASE X Roles & delegation panel — the console UI over the
 * scoped-administration engine (custom roles, permission-groups, scoped grants)
 * that enforces. An admin authors reusable roles, bundles permissions, and
 * delegates scoped administration; the panel SHOWS the delegation ceiling so the
 * operator stays within bounds, but the BACKEND remains the authority — every write is
 * re-checked against canDelegate and self-audited. Reached behind RBAC
 * (governance:rbac:read|admin = tenant admin) and, for authoring, an AAL3 step-up.
 */
/** Model groups and model access are the models module's (P7, Engineer): the build that carries
 * it fills this section of Roles (features/edition-slots.ts). */
const ModelGovernanceSection = EDITION_SLOTS.ModelGovernanceSection

export function RolesTab() {
  const { t } = useTranslation(['console', 'shared', 'common'])
  const { activeTenant, can } = useAuth()
  const delegation = useConsoleOperation(
    GRANT_CREATION,
    'governance:rbac:admin',
  )
  const canRead = can('governance:rbac:read') || delegation.current
  const tenantAdmin = useConsoleOperation('', 'tenant:admin').current
  const canAdmin = useConsoleOperation('', 'governance:rbac:admin').current
  const departmentOnly = !!delegation.workspace && !tenantAdmin
  const business = useLicensedCapability('business')
  const engineer = useLicensedCapability('engineer')
  // The helpdesk is the one role Engineer gives beside the built-in ones (P5); Business has it
  // among its ready-made roles.
  const Helpdesk =
    engineer.canAuthor && !business.canAuthor
      ? EDITION_SLOTS.HelpdeskSection
      : undefined
  const RolePresets = business.canAuthor
    ? PANEL_EXTENSIONS.authorizationForms?.RolePresets
    : undefined
  // Group roles are Business: the edition seam's.
  const GroupHierarchy = business.readsStored
    ? EDITION_SLOTS.GroupHierarchy
    : undefined
  const InheritanceFilters = business.readsStored
    ? EDITION_SLOTS.InheritanceFilters
    : undefined

  const catalog = useQuery({
    queryKey: consoleKeys.rbacCatalog(),
    queryFn: () => consoleApi.rbacCatalog(),
    enabled: canRead,
    staleTime: 5 * 60_000,
  })
  const authority = useQuery({
    queryKey: delegation.workspace
      ? [...consoleKeys.delegationAuthority(activeTenant), delegation.workspace]
      : consoleKeys.delegationAuthority(activeTenant),
    queryFn: () =>
      delegation.workspace
        ? consoleApi.delegationAuthority(delegation.workspace)
        : consoleApi.delegationAuthority(),
    enabled: canRead,
  })
  const readStored = business.readsStored && canRead
  const roles = useQuery({
    queryKey: consoleKeys.roles(activeTenant),
    queryFn: () => consoleApi.listRoles(),
    enabled: readStored && !departmentOnly,
  })
  const groups = useQuery({
    queryKey: consoleKeys.permGroups(activeTenant),
    queryFn: () => consoleApi.listPermGroups(),
    enabled: readStored && !departmentOnly,
  })
  const grants = useQuery({
    queryKey: delegation.workspace
      ? [...consoleKeys.grants(activeTenant), delegation.workspace]
      : consoleKeys.grants(activeTenant),
    // Every grant, through the list's cursor (read-all.ts).
    queryFn: async () => ({
      items: await readAllPages('grants', (cursor) =>
        consoleApi.listGrants(delegation.workspace, cursor),
      ),
      has_more: false,
    }),
    enabled: readStored,
  })
  const workspaces = useQuery({
    queryKey: consoleKeys.workspaces(activeTenant, { limit: 1000 }),
    queryFn: () => consoleApi.listWorkspaces({ limit: 1000 }),
    enabled: canRead && !departmentOnly && can('tenant:read'),
  })
  const selectedDepartment = useQuery({
    queryKey: consoleKeys.workspace(activeTenant, delegation.workspace ?? ''),
    queryFn: ({ signal }) =>
      consoleApi.getWorkspaceByID(delegation.workspace!, { signal }),
    enabled: canRead && departmentOnly,
  })
  const storedGroups = useStoredAgentGroups()
  const agentGroups = useQuery({
    queryKey: delegation.workspace
      ? [...consoleKeys.agentGroups(activeTenant), delegation.workspace]
      : consoleKeys.agentGroups(activeTenant),
    queryFn: !storedGroups
      ? skipToken
      : () =>
          storedGroups.list(
            delegation.workspace
              ? { workspace_id: delegation.workspace }
              : undefined,
          ),
    enabled: readStored && !departmentOnly,
  })

  // The names a grant is listed by: the person's, the group's and the folder's, never ids.
  const members = useQuery({
    queryKey: [...consoleKeys.members(activeTenant), 'all'] as const,
    queryFn: async () => ({
      items: await readAllPages('people', (cursor) =>
        consoleApi.listMembers(false, cursor),
      ),
      has_more: false,
    }),
    enabled: readStored && can('user:read'),
  })
  // The organization's groups come from the Business directory fill, as every group
  // reader of the console has them.
  const peopleGroups = useProvisionedGroups(
    readStored && !departmentOnly && can('membership:read'),
    'stored',
  )
  // Every folder, through the list's cursor: a grant on a folder past the first page is
  // listed by its name too.
  const folders = useQuery({
    queryKey: ['console', activeTenant, 'grant-folders'] as const,
    queryFn: ({ signal }) =>
      readAllPages('folders', (cursor) =>
        agentOpsApi.listWorkspaces(
          { pagination: 'cursor', limit: FOLDER_PAGE, cursor },
          { tenant: activeTenant, signal },
        ),
      ),
    enabled: readStored && can('sessions:workspace:read'),
  })

  if (!canRead) {
    return (
      <div className="pt-4">
        <EmptyState
          description={t('console:roles.readOnlyNoticeHint')}
          title={t('console:roles.readOnlyNotice')}
          icon={<ShieldCheck />}
        />
      </div>
    )
  }

  if (departmentOnly && selectedDepartment.isError)
    return (
      <QueryErrorState
        error={selectedDepartment.error}
        retry={() => void selectedDepartment.refetch()}
      />
    )
  if (departmentOnly && selectedDepartment.isPending)
    return (
      <div className="flex py-3">
        <Spinner />
      </div>
    )

  const cat = catalog.data
  const roleItems =
    !readStored || departmentOnly ? [] : (roles.data?.items ?? [])
  const groupItems =
    !readStored || departmentOnly ? [] : (groups.data?.items ?? [])
  const department = selectedDepartment.data
  const wsItems = departmentOnly
    ? department
      ? [department]
      : []
    : (workspaces.data?.items ?? [])
  const agItems =
    storedGroups && readStored && !departmentOnly
      ? (agentGroups.data?.items ?? [])
      : []
  const grantItems = readStored ? (grants.data?.items ?? []) : []
  const folderNames: FolderChoice[] = (folders.data ?? []).flatMap((f) =>
    f.resource_id ? [{ ref: f.resource_id, name: folderName(f) }] : [],
  )
  // A grant is offered on an active folder; every folder lends the list its name.
  const folderItems: FolderChoice[] = (folders.data ?? []).flatMap((f) =>
    f.resource_id && f.state === 'active'
      ? [{ ref: f.resource_id, name: folderName(f) }]
      : [],
  )
  const names: GrantNames = {
    person: new Map(
      (members.data?.items ?? []).map((m) => [
        m.user_id,
        m.display_name && m.display_name !== m.email
          ? `${m.display_name} · ${m.email}`
          : m.email,
      ]),
    ),
    group: new Map(
      peopleGroups.rows.map((g) => [g.id, g.display_name || g.id]),
    ),
    folder: new Map(folderNames.map((f) => [f.ref, f.name])),
    workspace: new Map(wsItems.map((w) => [w.slug, w.name])),
    // A department subject is named by the department's id.
    department: new Map(wsItems.map((w) => [w.id, w.name])),
    agentGroup: new Map(agItems.map((a) => [a.slug, a.name])),
  }

  return (
    <div className="flex flex-col gap-8 pt-4">
      {!PANEL_EXTENSIONS.authorizationForms && (
        <p className="text-body text-muted-foreground">
          {t('common:edition.editingRequiresBusiness')}
        </p>
      )}
      <DelegationAuthorityCard query={authority} />

      {[members.error, folders.error].some(
        (e) => e instanceof ListTooLongError,
      ) && (
        <p role="alert" className="text-body text-text-2">
          {t('console:roles.grants.namesTooLong', { pages: READ_ALL_PAGES })}
        </p>
      )}
      {/* A failed read of a name says so, with Retry: the list never shows ids as if that
          were all there is (the 1000-page bound has its own line above). */}
      {(
        [
          [members, 'console:roles.grants.namesOfPeople'],
          [peopleGroups, 'console:roles.grants.namesOfGroups'],
          [folders, 'console:roles.grants.theFolders'],
        ] as const
      ).map(([read, subject]) =>
        read.isError && !(read.error instanceof ListTooLongError) ? (
          <QueryErrorState
            key={subject}
            size="panel"
            error={read.error}
            retry={() => void read.refetch()}
            loadSubject={t(subject)}
          />
        ) : null,
      )}

      <GrantsSection
        catalog={cat}
        grants={grantItems}
        roles={roleItems}
        workspaces={wsItems}
        agentGroups={agItems}
        loading={grants.isLoading}
        isError={grants.isError}
        error={grants.error}
        refetch={() => void grants.refetch()}
        canAdmin={canAdmin}
        canCreate={delegation.current && (!departmentOnly || !!department)}
        department={departmentOnly ? department : undefined}
        names={names}
        folders={folderItems}
        foldersFailed={
          folders.isError
            ? { error: folders.error, retry: () => void folders.refetch() }
            : undefined
        }
      />

      {tenantAdmin && Helpdesk && <Helpdesk canAdmin={canAdmin} />}

      {tenantAdmin && business.readsStored && (
        <>
          {InheritanceFilters && (
            <InheritanceFilters
              catalog={cat}
              workspaces={wsItems}
              agentGroups={agItems}
              canAdmin={canAdmin && business.canAuthor}
            />
          )}

          <RolesSection
            catalog={cat}
            roles={roleItems}
            groups={groupItems}
            loading={roles.isLoading}
            isError={roles.isError}
            error={roles.error}
            refetch={() => void roles.refetch()}
            canAdmin={canAdmin}
          />

          {RolePresets && <RolePresets canAdmin={canAdmin} />}

          <GroupsSection
            catalog={cat}
            groups={groupItems}
            loading={groups.isLoading}
            isError={groups.isError}
            error={groups.error}
            refetch={() => void groups.refetch()}
            canAdmin={canAdmin}
          />

          {GroupHierarchy ? (
            <GroupHierarchy canAdmin={canAdmin && business.canAuthor} />
          ) : canAdmin ? (
            <EditionRefusalNote
              refusal={{
                edition: 'business',
                capability: 'groupRoles',
                message: t('console:granular.groupSubjects.title'),
              }}
            />
          ) : null}

          {ModelGovernanceSection ? (
            <Suspense fallback={<Spinner />}>
              <ModelGovernanceSection />
            </Suspense>
          ) : null}

          <AccessReviewSection />
        </>
      )}
      {tenantAdmin &&
        !business.readsStored &&
        can('authz:read') &&
        can('authz:admin') && (
          <section aria-label={t('console:granular.accessReview.export')}>
            <h2 className="text-heading text-foreground">
              {t('console:granular.accessReview.export')}
            </h2>
            <EditionRefusalNote
              refusal={{ edition: 'business', message: '' }}
              whole
            />
          </section>
        )}
    </div>
  )
}

// --- delegation authority (the ceiling, shown honestly) ----------------------

// The ceiling as a person reads it: how many permissions at each level, never the ids.
function countByWords(
  permissions: string[],
  words: (permission: string) => string,
): [string, number][] {
  const counts = new Map<string, number>()
  for (const p of permissions) {
    const w = words(p)
    counts.set(w, (counts.get(w) ?? 0) + 1)
  }
  return [...counts]
}

function DelegationAuthorityCard({
  query,
}: {
  query: { data?: DelegationAuthorityDTO; isLoading: boolean; isError: boolean }
}) {
  const { t } = useTranslation('console')
  const permissionWords = usePermissionWords()
  return (
    <section className="rounded-lg border border-border bg-muted/20 p-4">
      <div className="flex items-center gap-2">
        <ShieldCheck className="size-4 text-text-2" />
        <h2 className="text-heading text-foreground">
          {t('roles.authority.title')}
        </h2>
      </div>
      {query.isLoading ? (
        <div className="flex py-3">
          <Spinner size="sm" />
        </div>
      ) : query.isError ? (
        // A failed fetch must NOT read as "you have no authority" — say it couldn't load.
        <p className="mt-2 text-body text-muted-foreground">
          {t('roles.authority.loadError')}
        </p>
      ) : query.data?.superadmin ? (
        <p className="mt-2 text-body text-muted-foreground">
          {t('roles.authority.superadmin')}
        </p>
      ) : (query.data?.domains.length ?? 0) === 0 ? (
        <p className="mt-2 text-body text-warning">
          {t('roles.authority.none')}
        </p>
      ) : (
        <div className="mt-2 flex flex-col gap-3">
          <p className="text-body text-muted-foreground">
            {t('roles.authority.caption')}
          </p>
          <ul className="flex flex-col gap-3">
            {query.data?.domains.map((d, i) => (
              <li
                key={i}
                className="rounded-md border border-border bg-background p-3"
              >
                <div className="flex items-center gap-2">
                  <Badge variant="neutral">
                    {scopeLabel(t, d.scope_tree, d.scope_ref)}
                  </Badge>
                  {d.scope_class && (
                    <span className="text-caption text-muted-foreground">
                      {t('roles.authority.classLabel', {
                        class: d.scope_class,
                      })}
                    </span>
                  )}
                </div>
                <div className="mt-2 flex flex-wrap gap-1">
                  {countByWords(d.permissions, permissionWords).map(
                    ([words, count]) => (
                      <span
                        key={words}
                        className="rounded bg-muted px-1.5 py-0.5 text-caption text-muted-foreground"
                      >
                        {t('roles.authority.levelCount', {
                          level: words,
                          count,
                        })}
                      </span>
                    ),
                  )}
                </div>
                <details className="mt-2 text-caption text-muted-foreground">
                  <summary className="cursor-pointer">
                    {t('roles.authority.exactPermissions')}
                  </summary>
                  <div className="mt-1 flex flex-wrap gap-1">
                    {d.permissions.map((p) => {
                      const name = permissionKindName(
                        t,
                        p.slice(0, p.lastIndexOf(':')),
                      )
                      return (
                        <span
                          key={p}
                          className="rounded bg-muted px-1.5 py-0.5"
                        >
                          {name ? `${name} ` : null}
                          <code className="font-mono">{p}</code>
                        </span>
                      )
                    })}
                  </div>
                </details>
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  )
}

// --- scoped grants -----------------------------------------------------------

/** The names a grant is listed by, keyed by the ids the grant stores. */
interface GrantNames {
  person: ReadonlyMap<string, string>
  group: ReadonlyMap<string, string>
  folder: ReadonlyMap<string, string>
  workspace: ReadonlyMap<string, string>
  /** Departments by id: a department subject names its department by id. */
  department: ReadonlyMap<string, string>
  agentGroup: ReadonlyMap<string, string>
}

/** The name of a grant's scope, or its reference when the page could not read the name. */
function scopeName(names: GrantNames, g: ScopedGrantDTO): string | undefined {
  const ref = g.scope_ref
  if (!ref) return ref
  switch (g.scope_tree) {
    case 'folder':
      return names.folder.get(ref) ?? ref
    case 'workspace':
      return names.workspace.get(ref) ?? ref
    case 'agent_group':
      return names.agentGroup.get(ref) ?? ref
    default:
      return ref
  }
}

/** The folder list's page size. */
const FOLDER_PAGE = 100

function GrantsSection({
  catalog,
  grants,
  roles,
  workspaces,
  agentGroups,
  loading,
  isError,
  error,
  refetch,
  canAdmin,
  canCreate,
  department,
  names,
  folders,
  foldersFailed,
}: {
  catalog?: RBACCatalogDTO
  grants: ScopedGrantDTO[]
  roles: CustomRoleDTO[]
  workspaces: { slug: string; name: string }[]
  agentGroups: { slug: string; name: string }[]
  loading: boolean
  isError: boolean
  /** The read's error, for the one error mapping (QueryErrorState). */
  error?: unknown
  refetch: () => void
  canAdmin: boolean
  canCreate: boolean
  department?: { id: string; slug: string; name: string }
  names: GrantNames
  folders: FolderChoice[]
  foldersFailed?: FoldersFailed
}) {
  // The form offers the shapes the licence held authors: from Olivares AI
  // Business up the edition's whole grant form; under Engineer the folder granted to a
  // person, through the edition seam; below Engineer none.
  const business = useLicensedCapability('business').canAuthor
  const engineer = useLicensedCapability('engineer').canAuthor
  const WholeForm = business
    ? PANEL_EXTENSIONS.authorizationForms?.GrantForm
    : undefined
  const FolderForm =
    !business && engineer && !department
      ? EDITION_SLOTS.FolderGrantForm
      : undefined
  const GrantForm = WholeForm ?? FolderForm
  const { t } = useTranslation(['console', 'shared', 'common'])
  const { activeTenant } = useAuth()
  const [createOpen, setCreateOpen] = useConsoleDraft(
    'grant:create:open',
    false,
  )
  const discardDraft = useDiscardConsoleDraft()
  const closeCreate = () => {
    setCreateOpen(false)
    discardDraft('grant:create:')
  }
  const [revoke, setRevoke] = useState<ScopedGrantDTO | null>(null)

  // Each write in this file carries the tenant of the click in its variables:
  // TanStack hands a pending mutation the newest options (mutationFn included)
  // on every render, so a tenant read from this render would change under a
  // paused write.
  const revokeMutation = usePrivilegedMutation<
    { id: string; tenant: string | null },
    void
  >({
    stepUpAction: 'manageAccess',
    mutationFn: ({ id, tenant }) => consoleApi.revokeGrant(id, { tenant }),
    invalidateKeys: () => [
      consoleKeys.grants(activeTenant),
      consoleKeys.delegationAuthority(activeTenant),
    ],
    successMessage: t('console:roles.grants.revoked'),
    onDone: () => setRevoke(null),
  })

  return (
    <section className="flex flex-col gap-3">
      <div className="flex items-start justify-between gap-3">
        <div>
          <h2 className="text-heading text-foreground">
            {t('console:roles.grants.title')}
          </h2>
          <p className="max-w-2xl text-body text-muted-foreground">
            {t('console:roles.grants.caption')}
          </p>
        </div>
        {canCreate && GrantForm && (
          <Button onClick={() => setCreateOpen(true)}>
            <Plus />
            {t('console:roles.grants.create')}
          </Button>
        )}
      </div>
      {loading ? (
        <div className="flex justify-center py-8">
          <Spinner />
        </div>
      ) : isError ? (
        <QueryErrorState error={error} retry={refetch} />
      ) : grants.length === 0 ? (
        <EmptyState
          action={
            canCreate && GrantForm ? (
              <Button onClick={() => setCreateOpen(true)}>
                <Plus />
                {t('console:roles.grants.create')}
              </Button>
            ) : undefined
          }
          description={t('console:roles.grants.noneHint')}
          title={t('console:roles.grants.none')}
          icon={<ShieldCheck />}
        />
      ) : (
        <XScroll
          className="rounded-lg border border-border"
          accessibleLabel={t('console:roles.grants.title')}
        >
          <StaticTable>
            <thead>
              <tr>
                <th>{t('console:roles.grants.subject')}</th>
                <th>{t('console:roles.grants.role')}</th>
                <th>{t('console:roles.grants.scope')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {grants.map((g) => (
                <tr key={g.id} className="align-top">
                  <td>
                    <span className="flex flex-wrap items-center gap-1.5">
                      <span className="text-caption text-foreground">
                        {g.subject_kind === 'role'
                          ? `role:${g.subject_ref}`
                          : g.subject_kind === 'group'
                            ? (names.group.get(g.subject_ref) ??
                              `group:${g.subject_ref}`)
                            : g.subject_kind === 'department'
                              ? (names.department.get(g.subject_ref) ??
                                `department:${g.subject_ref}`)
                              : (names.person.get(g.subject_ref) ??
                                g.subject_ref)}
                      </span>
                      {(g.subject_kind === 'user' ||
                        g.subject_kind === 'department' ||
                        g.subject_kind === 'group' ||
                        g.subject_kind === 'role') && (
                        <Badge variant="neutral">
                          {t(`shared:subjectPicker.kind.${g.subject_kind}`)}
                        </Badge>
                      )}
                    </span>
                  </td>
                  <td>
                    <Badge variant="neutral">{g.role}</Badge>
                    {g.role_custom && (
                      <span className="ml-1 text-caption text-muted-foreground">
                        {t('console:roles.grantForm.groupCustom')}
                      </span>
                    )}
                  </td>
                  <td className="text-foreground">
                    {scopeLabel(t, g.scope_tree, scopeName(names, g))}
                    {g.scope_class && (
                      <span className="ml-1 text-caption text-muted-foreground">
                        {t('console:roles.authority.classLabel', {
                          class: g.scope_class,
                        })}
                      </span>
                    )}
                  </td>
                  <td className="text-right">
                    {canAdmin && (
                      <Button
                        variant="ghost"
                        size="sm"
                        onClick={() => setRevoke(g)}
                      >
                        <Trash2 />
                        {t('console:roles.grants.revoke')}
                      </Button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </StaticTable>
        </XScroll>
      )}

      <Dialog
        open={createOpen && canCreate}
        onOpenChange={(open) => (open ? setCreateOpen(true) : closeCreate())}
      >
        <DialogContent className="max-h-[85vh] max-w-lg overflow-y-auto">
          {createOpen && canCreate && GrantForm && (
            <RequireAssurance minAal={AAL.HARDWARE} action="manageAccess">
              {WholeForm ? (
                <WholeForm
                  catalog={catalog}
                  roles={roles}
                  workspaces={workspaces}
                  agentGroups={agentGroups}
                  department={department}
                  onClose={closeCreate}
                />
              ) : FolderForm ? (
                <FolderForm
                  folders={folders}
                  foldersFailed={foldersFailed}
                  onClose={closeCreate}
                />
              ) : null}
            </RequireAssurance>
          )}
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={revoke !== null}
        onOpenChange={(o) => !o && setRevoke(null)}
        title={t('console:roles.grants.revokeTitle')}
        description={t('console:roles.grants.revokeBody')}
        confirmLabel={t('console:roles.grants.revoke')}
        tone="danger"
        pending={revokeMutation.isPending}
        onConfirm={() =>
          revoke?.id &&
          revokeMutation.mutate({ id: revoke.id, tenant: activeTenant })
        }
      />
    </section>
  )
}

function RolesSection({
  catalog,
  roles,
  groups,
  loading,
  isError,
  error,
  refetch,
  canAdmin,
}: {
  catalog?: RBACCatalogDTO
  roles: CustomRoleDTO[]
  groups: PermGroupDTO[]
  loading: boolean
  isError: boolean
  /** The read's error, for the one error mapping (QueryErrorState). */
  error?: unknown
  refetch: () => void
  canAdmin: boolean
}) {
  const { canAuthor } = useLicensedCapability('business')
  const RoleForm = canAuthor
    ? PANEL_EXTENSIONS.authorizationForms?.RoleForm
    : undefined
  const { t } = useTranslation(['console', 'shared', 'common'])
  const { activeTenant } = useAuth()
  const [editing, setEditing] = useState<CustomRoleDTO | null>(null)
  const [createOpen, setCreateOpen] = useState(false)
  const [del, setDel] = useState<CustomRoleDTO | null>(null)

  const deleteMutation = usePrivilegedMutation<
    { name: string; tenant: string | null },
    void
  >({
    stepUpAction: 'manageAccess',
    mutationFn: ({ name, tenant }) => consoleApi.deleteRole(name, { tenant }),
    // A role definition feeds the actor's own ceiling (via admin-capable grants that
    // reference it), so refresh the delegation-authority card too.
    invalidateKeys: () => [
      consoleKeys.roles(activeTenant),
      consoleKeys.delegationAuthority(activeTenant),
    ],
    successMessage: t('console:roles.defs.deleted'),
    onDone: () => setDel(null),
  })

  return (
    <section className="flex flex-col gap-3">
      <div className="flex items-start justify-between gap-3">
        <div>
          <h2 className="text-heading text-foreground">
            {t('console:roles.defs.title')}
          </h2>
          <p className="max-w-2xl text-body text-muted-foreground">
            {t('console:roles.defs.caption')}
          </p>
        </div>
        {canAdmin && RoleForm && (
          <Button onClick={() => setCreateOpen(true)}>
            <Plus />
            {t('console:roles.defs.create')}
          </Button>
        )}
      </div>
      {loading ? (
        <div className="flex justify-center py-8">
          <Spinner />
        </div>
      ) : isError ? (
        <QueryErrorState error={error} retry={refetch} />
      ) : roles.length === 0 ? (
        <EmptyState
          action={
            canAdmin && RoleForm ? (
              <Button onClick={() => setCreateOpen(true)}>
                <Plus />
                {t('console:roles.defs.create')}
              </Button>
            ) : undefined
          }
          description={t('console:roles.defs.noneHint')}
          title={t('console:roles.defs.none')}
          icon={<KeyRound />}
        />
      ) : (
        <XScroll
          className="rounded-lg border border-border"
          accessibleLabel={t('console:roles.defs.title')}
        >
          <StaticTable>
            <thead>
              <tr>
                <th>{t('console:roles.defs.name')}</th>
                <th>{t('console:roles.defs.permissions')}</th>
                <th>{t('console:roles.defs.groups')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {roles.map((r) => (
                <tr key={r.name}>
                  <td>
                    <span className="font-mono text-caption text-foreground">
                      {r.name}
                    </span>
                    {r.display_name && (
                      <span className="ml-2 text-muted-foreground">
                        {r.display_name}
                      </span>
                    )}
                  </td>
                  <td>
                    <Badge variant="neutral">{r.permissions.length}</Badge>
                  </td>
                  <td className="text-muted-foreground">
                    {(r.groups ?? []).join(', ') || '—'}
                  </td>
                  <td className="text-right">
                    {canAdmin && (
                      <div className="flex justify-end gap-1">
                        {RoleForm && (
                          <Button
                            variant="ghost"
                            size="sm"
                            onClick={() => setEditing(r)}
                          >
                            <Pencil />
                            {t('console:roles.defs.edit')}
                          </Button>
                        )}
                        <Button
                          variant="ghost"
                          size="sm"
                          onClick={() => setDel(r)}
                        >
                          <Trash2 />
                          {t('console:roles.defs.delete')}
                        </Button>
                      </div>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </StaticTable>
        </XScroll>
      )}

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="max-h-[85vh] max-w-2xl overflow-y-auto">
          {createOpen && RoleForm && (
            <RequireAssurance minAal={AAL.HARDWARE} action="manageAccess">
              <RoleForm
                catalog={catalog}
                groups={groups}
                onClose={() => setCreateOpen(false)}
              />
            </RequireAssurance>
          )}
        </DialogContent>
      </Dialog>

      <Dialog
        open={editing !== null}
        onOpenChange={(o) => !o && setEditing(null)}
      >
        <DialogContent className="max-h-[85vh] max-w-2xl overflow-y-auto">
          {editing && RoleForm && (
            <RequireAssurance minAal={AAL.HARDWARE} action="manageAccess">
              <RoleForm
                catalog={catalog}
                groups={groups}
                existing={editing}
                onClose={() => setEditing(null)}
              />
            </RequireAssurance>
          )}
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={del !== null}
        onOpenChange={(o) => !o && setDel(null)}
        title={t('console:roles.defs.deleteTitle')}
        description={t('console:roles.defs.deleteBody')}
        confirmLabel={t('console:roles.defs.delete')}
        tone="danger"
        pending={deleteMutation.isPending}
        onConfirm={() =>
          del && deleteMutation.mutate({ name: del.name, tenant: activeTenant })
        }
      />
    </section>
  )
}

function GroupsSection({
  catalog,
  groups,
  loading,
  isError,
  error,
  refetch,
  canAdmin,
}: {
  catalog?: RBACCatalogDTO
  groups: PermGroupDTO[]
  loading: boolean
  isError: boolean
  /** The read's error, for the one error mapping (QueryErrorState). */
  error?: unknown
  refetch: () => void
  canAdmin: boolean
}) {
  const { canAuthor } = useLicensedCapability('business')
  const GroupForm = canAuthor
    ? PANEL_EXTENSIONS.authorizationForms?.GroupForm
    : undefined
  const { t } = useTranslation(['console', 'shared', 'common'])
  const { activeTenant } = useAuth()
  const [editing, setEditing] = useState<PermGroupDTO | null>(null)
  const [createOpen, setCreateOpen] = useState(false)
  const [del, setDel] = useState<PermGroupDTO | null>(null)

  const deleteMutation = usePrivilegedMutation<
    { name: string; tenant: string | null },
    void
  >({
    stepUpAction: 'manageAccess',
    mutationFn: ({ name, tenant }) =>
      consoleApi.deletePermGroup(name, { tenant }),
    invalidateKeys: () => [
      consoleKeys.permGroups(activeTenant),
      consoleKeys.delegationAuthority(activeTenant),
    ],
    successMessage: t('console:roles.groups.deleted'),
    onDone: () => setDel(null),
  })

  return (
    <section className="flex flex-col gap-3">
      <div className="flex items-start justify-between gap-3">
        <div>
          <h2 className="text-heading text-foreground">
            {t('console:roles.groups.title')}
          </h2>
          <p className="max-w-2xl text-body text-muted-foreground">
            {t('console:roles.groups.caption')}
          </p>
        </div>
        {canAdmin && GroupForm && (
          <Button onClick={() => setCreateOpen(true)}>
            <Plus />
            {t('console:roles.groups.create')}
          </Button>
        )}
      </div>
      {loading ? (
        <div className="flex justify-center py-8">
          <Spinner />
        </div>
      ) : isError ? (
        <QueryErrorState error={error} retry={refetch} />
      ) : groups.length === 0 ? (
        <EmptyState
          action={
            canAdmin && GroupForm ? (
              <Button onClick={() => setCreateOpen(true)}>
                <Plus />
                {t('console:roles.groups.create')}
              </Button>
            ) : undefined
          }
          description={t('console:roles.groups.noneHint')}
          title={t('console:roles.groups.none')}
          icon={<Layers />}
        />
      ) : (
        <XScroll
          className="rounded-lg border border-border"
          accessibleLabel={t('console:roles.groups.title')}
        >
          <StaticTable>
            <thead>
              <tr>
                <th>{t('console:roles.groups.name')}</th>
                <th>{t('console:roles.groups.permissions')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {groups.map((g) => (
                <tr key={g.name}>
                  <td>
                    <span className="font-mono text-caption text-foreground">
                      {g.name}
                    </span>
                    {g.display_name && (
                      <span className="ml-2 text-muted-foreground">
                        {g.display_name}
                      </span>
                    )}
                  </td>
                  <td>
                    <Badge variant="neutral">{g.permissions.length}</Badge>
                  </td>
                  <td className="text-right">
                    {canAdmin && (
                      <div className="flex justify-end gap-1">
                        {GroupForm && (
                          <Button
                            variant="ghost"
                            size="sm"
                            onClick={() => setEditing(g)}
                          >
                            <Pencil />
                            {t('console:roles.groups.edit')}
                          </Button>
                        )}
                        <Button
                          variant="ghost"
                          size="sm"
                          onClick={() => setDel(g)}
                        >
                          <Trash2 />
                          {t('console:roles.groups.delete')}
                        </Button>
                      </div>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </StaticTable>
        </XScroll>
      )}

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="max-h-[85vh] max-w-2xl overflow-y-auto">
          {createOpen && GroupForm && (
            <RequireAssurance minAal={AAL.HARDWARE} action="manageAccess">
              <GroupForm
                catalog={catalog}
                onClose={() => setCreateOpen(false)}
              />
            </RequireAssurance>
          )}
        </DialogContent>
      </Dialog>

      <Dialog
        open={editing !== null}
        onOpenChange={(o) => !o && setEditing(null)}
      >
        <DialogContent className="max-h-[85vh] max-w-2xl overflow-y-auto">
          {editing && GroupForm && (
            <RequireAssurance minAal={AAL.HARDWARE} action="manageAccess">
              <GroupForm
                catalog={catalog}
                existing={editing}
                onClose={() => setEditing(null)}
              />
            </RequireAssurance>
          )}
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={del !== null}
        onOpenChange={(o) => !o && setDel(null)}
        title={t('console:roles.groups.deleteTitle')}
        description={t('console:roles.groups.deleteBody')}
        confirmLabel={t('console:roles.groups.delete')}
        tone="danger"
        pending={deleteMutation.isPending}
        onConfirm={() =>
          del && deleteMutation.mutate({ name: del.name, tenant: activeTenant })
        }
      />
    </section>
  )
}
