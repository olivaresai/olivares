// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { Plus, Trash2 } from 'lucide-react'
import { Suspense, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { EditionTag } from '@/components/ui/edition-note'
import { ForbiddenState } from '@/components/ui/error-state'
import { EmptyState } from '@/components/ui/empty-state'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { StatusChip } from '@/components/ui/status-chip'
import { DataTable, type TableColumn } from '@/components/data/data-table'
import {
  editionCovers,
  useHeldEdition,
} from '@/features/console/commercial-edition'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { governanceApi, governanceKeys } from './api'
import { PolicyEditorDialog } from './policy-editor'
import { PolicyExportSection } from './policy-export-section'
import { RulesElsewhere } from './rules-that-ask'
import './i18n'
import type { AbacSpec, PolicyDTO } from './types'
import { PagePrimaryAction } from '@/components/ui/page-actions'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { useGivenRoles } from '@/features/console/roles-given'
import { RolesTab } from '@/features/console/roles-tab'
import '@/features/console/i18n'
import { ApiError } from '@/lib/api/errors'
import { QueryErrorState } from '@/components/layout/query-error-state'

/**
 * PoliciesView lists governance policies (ABAC deny + approval rules) and hosts the
 * typed editor and the danger delete. Read gates on governance:policy:read; create /
 * edit / delete on governance:policy:admin. An enabled policy is enforced from its save:
 * the engine's request authorizer always composes the governance evaluator
 * (cmd/olivares/boot.go, auth.NewAuthorizer(gov.RequestEvaluator(), ...)) and each write
 * invalidates the tenant's cached rule set after commit (modules/governance/policy.go).
 * Where custom policies are licensed, a new rule is written in their editor and this one
 * only edits the rules already stored.
 */
export function PoliciesView() {
  const { t } = useTranslation(['governance', 'common'])
  const { activeTenant, can } = useAuth()
  const canRead = can('governance:policy:read')
  const canAdmin = can('governance:policy:admin')

  const [editorOpen, setEditorOpen] = useState(false)
  const [editing, setEditing] = useState<PolicyDTO | null>(null)
  const [confirmDelete, setConfirmDelete] = useState<PolicyDTO | null>(null)
  const [search, setSearch] = useState('')
  const rulesHeadingId = useId()
  const customHeadingId = useId()
  const { answered, licensed } = useHeldEdition()
  const CustomPolicies =
    answered && editionCovers(licensed, 'business')
      ? EDITION_SLOTS.PermissionsCustomPolicies
      : undefined
  const ManagedFiles =
    answered &&
    editionCovers(licensed, 'engineer') &&
    can('governance:claude-policy:read')
      ? EDITION_SLOTS.PermissionsManagedFiles
      : undefined
  const customRef = useRef<HTMLHeadingElement>(null)

  const policies = useQuery({
    queryKey: governanceKeys.policies(activeTenant),
    queryFn: () => governanceApi.listPolicies(),
    enabled: canRead,
  })

  const remove = usePrivilegedMutation<{ id: string; tenant: string | null }>({
    stepUpAction: 'policies',
    mutationFn: ({ id, tenant }) => governanceApi.deletePolicy(id, { tenant }),
    invalidateKeys: () => [governanceKeys.policies(activeTenant)],
    successMessage: t('policyRemove.done'),
    onDone: () => setConfirmDelete(null),
  })

  if (!canRead) return <ForbiddenState />

  // This list edits the three built-in kinds. A kind a composition registers is
  // listed by the API but is managed where that composition says.
  const query = search.trim().toLowerCase()
  const rules = (policies.data?.items ?? []).filter(
    (p) =>
      (p.kind === 'abac' ||
        p.kind === 'approval' ||
        p.kind === 'grant_expiry') &&
      (!query || p.name.toLowerCase().includes(query)),
  )
  const edit = (p: PolicyDTO) => {
    setEditing(p)
    setEditorOpen(true)
  }

  return (
    <div className="flex flex-col gap-3">
      {canAdmin && (
        <PagePrimaryAction>
          <Button
            variant="primary"
            size="sm"
            onClick={() => {
              if (CustomPolicies && customRef.current) {
                customRef.current.scrollIntoView({ block: 'start' })
                customRef.current.focus()
                return
              }
              setEditing(null)
              setEditorOpen(true)
            }}
          >
            <Plus />
            {t('policies.newRule')}
          </Button>
        </PagePrimaryAction>
      )}
      {can('governance:rbac:read') && <RolesTable />}
      <PolicyExportSection noteOnly />

      <p className="text-caption text-muted-foreground">
        {t('policies.caption')}
      </p>

      <section aria-labelledby={rulesHeadingId} className="flex flex-col gap-2">
        <h2
          id={rulesHeadingId}
          className="text-body font-medium text-foreground"
        >
          {t('policies.rules')}
        </h2>
        {CustomPolicies ? (
          <p className="text-caption text-muted-foreground">
            {t('policies.foldNote')}
          </p>
        ) : null}
        <Input
          type="search"
          className="w-64"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder={t('policies.search')}
          aria-label={t('policies.search')}
        />
        {policies.isLoading ? (
          <Skeleton className="h-16 w-full" />
        ) : policies.error ? (
          <QueryErrorState
            error={policies.error}
            retry={() => policies.refetch()}
          />
        ) : rules.length === 0 ? (
          <EmptyState
            title={t('empty.policies.title')}
            description={t('empty.policies.description')}
          />
        ) : (
          <BoxedList role="list" aria-labelledby={rulesHeadingId}>
            {rules.map((p) => (
              <BoxedListRow key={p.id ?? p.name} role="listitem">
                {canAdmin ? (
                  <button
                    type="button"
                    onClick={() => edit(p)}
                    className="min-w-0 flex-1 rounded-md text-left outline-none focus-ring"
                  >
                    <RuleSummary policy={p} />
                  </button>
                ) : (
                  <div className="min-w-0 flex-1">
                    <RuleSummary policy={p} />
                  </div>
                )}
                {canAdmin && (
                  <Button
                    variant="destructive"
                    size="icon"
                    aria-label={t('policyRemove.confirm')}
                    onClick={() => setConfirmDelete(p)}
                  >
                    <Trash2 />
                  </Button>
                )}
              </BoxedListRow>
            ))}
          </BoxedList>
        )}
      </section>

      <RulesElsewhere />

      {ManagedFiles && (
        <Suspense fallback={<Skeleton className="h-32 w-full" />}>
          <ManagedFiles />
        </Suspense>
      )}
      {CustomPolicies ? (
        <section
          aria-labelledby={customHeadingId}
          className="flex flex-col gap-2"
        >
          <h2
            id={customHeadingId}
            ref={customRef}
            tabIndex={-1}
            className="text-body font-medium text-foreground outline-none"
          >
            {t('policies.customPolicies')}
          </h2>
          <Suspense fallback={<Skeleton className="h-32 w-full" />}>
            <CustomPolicies active authorableEngine />
          </Suspense>
        </section>
      ) : null}

      {/* Roles are written with scoped grants, custom roles and permission sets, beside
          model governance and access review (CONCEPT §4.16): People's Roles section, for an
          organization admin as there, at the anchor its old link (/identity?tab=roles, the
          registry's TAB_ALIASES) lands on. A delegated administrator keeps it under
          Administration. */}
      {can('tenant:admin') ? (
        <div id="delegation" className="scroll-mt-4">
          <RolesTab />
        </div>
      ) : null}

      <PolicyEditorDialog
        open={editorOpen}
        onOpenChange={setEditorOpen}
        policy={editing}
      />

      {confirmDelete && (
        <ConfirmDialog
          open={!!confirmDelete}
          onOpenChange={(o) => !o && setConfirmDelete(null)}
          title={t('policyRemove.title')}
          description={t('policyRemove.body')}
          tone="danger"
          confirmLabel={t('policyRemove.confirm')}
          pending={remove.isPending}
          onConfirm={() =>
            remove.mutate({ id: confirmDelete!.id!, tenant: activeTenant })
          }
        />
      )}
    </div>
  )
}

/** One rule's row: its name, then its kind, whether it applies and, for a deny
 * policy, how many conditions it holds. */
function RuleSummary({ policy }: { policy: PolicyDTO }) {
  const { t } = useTranslation('governance')
  const abacRules = (policy.spec as AbacSpec | undefined)?.rules ?? []
  return (
    <span className="flex min-w-0 flex-col gap-1">
      <span className="truncate font-medium text-foreground">
        {policy.name}
      </span>
      <span className="flex flex-wrap items-center gap-1.5 text-caption text-text-2">
        <Badge variant={policy.kind === 'abac' ? 'accent' : 'info'}>
          {policy.kind === 'abac'
            ? t('policies.kindAbac')
            : t('policies.kindApproval')}
        </Badge>
        <StatusChip tone={policy.enabled ? 'ok' : 'neutral'}>
          {policy.enabled ? t('policies.enabledYes') : t('policies.enabledNo')}
        </StatusChip>
        {policy.kind === 'abac' ? (
          <span className="font-mono tabular-nums">
            {t('policies.ruleCount', { count: abacRules.length })}
          </span>
        ) : null}
      </span>
    </span>
  )
}

interface RoleRow {
  id: string
  name: string
  does: string
  /** Members who hold it; absent where nobody counted them (a custom role). */
  people?: number
  builtIn: boolean
}

/**
 * RolesTable lists the engine's built-in roles (GET /rbac/catalog, in its order),
 * each with the line the product's documentation gives it, how many people hold
 * it, then the organization's own roles. The count needs the people read: a
 * person without it sees the rest. A failed people or custom-roles read keeps
 * the rows and says so below them; an edition without custom roles shows the
 * built-in ones, and the page's closed Business row («Custom policies, roles and
 * grants», businessRows) names what it adds.
 */
function RolesTable() {
  const { t } = useTranslation(['governance', 'auth'])
  const { activeTenant, can } = useAuth()
  const headingId = useId()
  const countPeople = can('user:read')
  const gives = useGivenRoles()
  const catalog = useQuery({
    queryKey: consoleKeys.rbacCatalog(),
    queryFn: () => consoleApi.rbacCatalog(),
    staleTime: 5 * 60_000,
  })
  const members = useQuery({
    queryKey: consoleKeys.members(activeTenant),
    queryFn: () => consoleApi.listMembers(),
    enabled: countPeople,
    staleTime: 60_000,
  })
  const custom = useQuery({
    queryKey: consoleKeys.roles(activeTenant),
    queryFn: () => consoleApi.listRoles(),
  })
  // An edition without custom roles refuses their read: the built-in ones stand.
  const customError =
    custom.error instanceof ApiError && custom.error.isEditionRefusal
      ? null
      : custom.error
  const sideError = members.error ?? customError
  // A partial page of people would undercount: no number then.
  const people = members.data?.has_more ? undefined : members.data?.items
  const rows: RoleRow[] = [
    ...(catalog.data?.builtin_roles ?? []).map((role) => ({
      id: role,
      // A role the console has no words for yet shows its name and no line. The
      // lines quote docs-site/src/content/docs/how-to/govern-and-approve.md (and
      // its de, es, fr, ja, ru and zh copies); never a list of permissions.
      name: t(`auth:roles.${role}`, { defaultValue: role }),
      does: t(`policies.roles.does.${role}`, { defaultValue: '' }),
      people: people?.filter((m) => m.role === role).length,
      builtIn: true,
    })),
    ...(custom.data?.items ?? []).map((role) => ({
      id: `custom:${role.name}`,
      name: role.display_name || role.name,
      does:
        role.description ||
        (role.base_role
          ? t('policies.roles.from', {
              role: t(`auth:roles.${role.base_role}`),
            })
          : ''),
      builtIn: false,
    })),
  ]
  const columns: TableColumn<RoleRow, unknown>[] = [
    {
      accessorKey: 'name',
      header: t('policies.roles.role'),
      cell: ({ row }) => (
        <span className="flex flex-wrap items-center gap-1.5 font-medium text-foreground">
          {row.original.name}
          {row.original.id === 'member' && !gives('member') && (
            <EditionTag edition="business" />
          )}
        </span>
      ),
    },
    { accessorKey: 'does', header: t('policies.roles.can') },
    ...(countPeople
      ? [
          {
            accessorKey: 'people',
            header: t('policies.roles.people'),
            cell: ({ row }) => row.original.people ?? '—',
          } as TableColumn<RoleRow, unknown>,
        ]
      : []),
    {
      accessorKey: 'builtIn',
      header: t('policies.roles.kind'),
      cell: ({ row }) => (
        <Badge variant={row.original.builtIn ? 'neutral' : 'info'}>
          {row.original.builtIn
            ? t('policies.roles.builtIn')
            : t('policies.roles.custom')}
        </Badge>
      ),
    },
  ]

  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-2">
      <h2 id={headingId} className="text-body font-medium text-foreground">
        {t('policies.roles.title')}
      </h2>
      <DataTable
        columns={columns}
        data={rows}
        isLoading={catalog.isLoading || members.isLoading || custom.isLoading}
        error={catalog.error}
        onRetry={() => catalog.refetch()}
        getRowId={(r) => r.id}
        label={t('policies.roles.title')}
        empty={
          <EmptyState
            title={t('policies.roles.title')}
            description={t('policies.roles.empty')}
          />
        }
      />
      {sideError && !catalog.error ? (
        <QueryErrorState
          error={sideError}
          retry={() => {
            void members.refetch()
            void custom.refetch()
          }}
        />
      ) : null}
    </section>
  )
}
