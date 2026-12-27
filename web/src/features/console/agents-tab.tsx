// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryErrorState } from '@/components/layout/query-error-state'
import { useQuery } from '@tanstack/react-query'
import {
  Bot,
  MoreHorizontal,
  PauseCircle,
  Pencil,
  Plus,
  ShieldOff,
  Trash2,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { PagePrimaryAction } from '@/components/ui/page-actions'
import { ForbiddenState } from '@/components/ui/error-state'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import { Textarea } from '@/components/ui/textarea'
import {
  AAL,
  RequireAssurance,
  RequireAssuranceDialog,
} from '@/features/identity/assurance'
import { ListTruncationBadge } from '@/features/_intel'
import type { AgentDTO } from '@/lib/api/types'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { HIDDEN_ON_PHONE } from '@/lib/hooks/use-is-phone'
import {
  consoleApi,
  consoleKeys,
  type AgentInput,
  type AgentStatus,
  type WorkspaceDTO,
} from './api'
import { NamedRef } from '@/features/shared'
import { FormError } from './roles-shared'
import { FillingTable, TableRegion } from '@/components/data/filling-table'
import { useKeptForm } from '@/lib/kept-text'
import {
  useConsoleDraft,
  useDiscardConsoleDraft,
  useConsoleDraftDispatch,
} from './console-drafts'
import {
  AGENT_CREATION,
  useConsoleOperation,
  useConsolePreflight,
} from './console-authority'

/** ⛔ THE 200 WAS A HAND-WRITTEN NUMBER below the engine's real ceiling: it neither asked for what it gives nor
 *  said anything when it fell short. `maxLimit` is 1000 (`sqlstore/generic.go:29`). */
const AGENT_LIST_PARAMS = { limit: 1000 }
const WORKSPACE_NONE = '__none__'
const AGENT_STATUSES: AgentStatus[] = ['active', 'inactive', 'archived']

/** Identities are the organization's: who is confined to a department binds no agent to one,
 *  also when their role holds the permission. The server refuses it the same way. */
function mayBindAgents(
  can: (permission: string) => boolean,
  confinedWorkspace: string | null,
): boolean {
  return can('governance:identity:admin') && !confinedWorkspace
}

export function AgentsTab() {
  const { t } = useTranslation(['console', 'common'])
  const { activeTenant, can, confinedWorkspace } = useAuth()
  const canRead = can('agent:read')
  const creation = useConsoleOperation(AGENT_CREATION, 'agent:write')
  const canWrite = can('agent:write') && creation.current
  const canCreate = creation.current
  const agentParams = creation.workspace
    ? { ...AGENT_LIST_PARAMS, workspace_id: creation.workspace }
    : AGENT_LIST_PARAMS
  const canReadWorkspaces = can('tenant:read')
  const [createOpen, setCreateOpen] = useConsoleDraft(
    'agent:create:open',
    false,
  )
  const discardDraft = useDiscardConsoleDraft()
  const closeCreate = () => {
    setCreateOpen(false)
    discardDraft('agent:create:')
  }
  const [editing, setEditing] = useState<AgentDTO | null>(null)
  const [deactivateTarget, setDeactivateTarget] = useState<AgentDTO | null>(
    null,
  )
  const [deleteTarget, setDeleteTarget] = useState<AgentDTO | null>(null)

  const agents = useQuery({
    queryKey: consoleKeys.agents(activeTenant, agentParams),
    queryFn: () => consoleApi.listAgents(agentParams, { tenant: activeTenant }),
    enabled: canRead,
  })
  const workspaceParams = { limit: 1000 }
  const workspaces = useQuery({
    queryKey: consoleKeys.workspaces(activeTenant, workspaceParams),
    queryFn: () => consoleApi.listWorkspaces(workspaceParams),
    enabled: canRead && canReadWorkspaces,
  })

  // Each write in this file carries the tenant of the click in its variables:
  // TanStack hands a pending mutation the newest options (mutationFn included)
  // on every render, so a tenant read from this render would change under a
  // paused write.
  const deactivateMutation = usePrivilegedMutation<
    { agent: AgentDTO; tenant: string | null },
    AgentDTO
  >({
    stepUpAction: 'agents',
    mutationFn: ({ agent, tenant }) =>
      consoleApi.updateAgent(
        agent.id,
        {
          name: agent.name,
          kind: agent.kind,
          external_id: agent.external_id,
          workspace_id: agent.workspace_id,
          labels: agent.labels,
          metadata: agent.metadata,
          status: 'inactive',
        },
        { tenant },
      ),
    invalidateKeys: (_data, { agent }) => [
      consoleKeys.agents(activeTenant),
      consoleKeys.agent(activeTenant, agent.id),
    ],
    successMessage: t('console:agents.deactivated'),
    onDone: () => setDeactivateTarget(null),
  })
  const deleteMutation = usePrivilegedMutation<
    { agent: AgentDTO; tenant: string | null },
    void
  >({
    stepUpAction: 'agents',
    mutationFn: ({ agent, tenant }) =>
      consoleApi.deleteAgent(agent.id, { tenant }),
    invalidateKeys: (_data, { agent }) => [
      consoleKeys.agents(activeTenant),
      consoleKeys.agent(activeTenant, agent.id),
    ],
    successMessage: t('console:agents.deleted'),
    onDone: () => setDeleteTarget(null),
  })

  const workspaceMap = useMemo(
    () => new Map((workspaces.data?.items ?? []).map((ws) => [ws.id, ws])),
    [workspaces.data?.items],
  )
  const rows = agents.data?.items ?? []

  if (!canRead) {
    return (
      <ForbiddenState
        icon={<ShieldOff />}
        title={t('console:agents.readOnlyNotice')}
      />
    )
  }

  return (
    <div className="flex flex-col gap-2">
      {canCreate ? (
        <PagePrimaryAction>
          <Button size="sm" onClick={() => setCreateOpen(true)}>
            <Plus />
            {t('console:agents.create')}
          </Button>
        </PagePrimaryAction>
      ) : null}
      <section className="flex flex-col gap-2">
        {/* ⛔ THE NOTICE IS ABOUT WORKSPACES, NOT AGENTS, and that is why it lives outside the table's
            conditional. This query asks for the store's ceiling but its `has_more` was not read: a
            workspace beyond the page does not disappear from the screen — it comes out as a RAW ID in the
            column, because `workspaceMap` cannot resolve its name, and it is **not selectable** on
            create or edit, because the selector is fed from this same list. That is: the
            truncation does not hide a row, it prevents an OPERATION. */}
        {workspaces.data?.has_more === true && !workspaces.error ? (
          <div>
            <Badge
              variant="warning"
              title={t('console:agents.workspacesTruncatedHint')}
            >
              {t('console:agents.workspacesTruncated', {
                n: workspaces.data?.items?.length ?? 0,
              })}
            </Badge>
          </div>
        ) : null}
        {/* ⛔ A SINGLE NOTICE PER LIST, AND WITH THE SPECIFIC TEXT. There were TWO here: this one and an
            inherited `<Badge>` above, which said the same thing in different words — so
            no `findByText` gave them away and the screen showed the truncation twice. The
 cross-check (F-01) counted it and I reproduced it: `getAllByText(/there are more/i)`
            gave 2.
            The cure is NOT to keep the generic one: `ListTruncationBadge` takes the label, so
            the usual text is kept («Loaded N agents…») and the common component is gained,
            which is the one the ratchet knows how to audit. The WORKSPACES notice above is not
            touched: it is not duplicated and says something different and more serious — there the truncation does not
            hide a row, it prevents an OPERATION. */}
        <ListTruncationBadge
          query={agents}
          label={t('console:agents.truncated', { n: rows.length })}
          hint={t('console:agents.truncatedHint')}
          className="px-0 py-0"
          filas={rows.length}
        />
        {agents.isLoading ? (
          <div className="flex justify-center py-8">
            <Spinner />
          </div>
        ) : agents.isError ? (
          <QueryErrorState
            error={agents.error}
            subject={t('console:agents.title')}
            retry={() => void agents.refetch()}
          />
        ) : rows.length === 0 ? (
          /* ⛔ ZERO ROWS TAKES THE SAME REGION THE TABLE WOULD HAVE, and it used to take
             none — the one count where a dead half is CERTAIN was the one count that
             went round `FillingTable`, leaving a centred panel 220 px tall at the top of
             the frame — measured in Chromium at 1440×900, against the 772 px region the
             same screen gives its rows — and the rest empty and unbordered. `TableRegion`
             is that same piece, so the height is stated once for both row counts. */
          <TableRegion fill>
            <EmptyState
              className="flex-1"
              icon={<Bot />}
              title={t('console:agents.none')}
              description={t('console:agents.noneHint')}
            />
          </TableRegion>
        ) : (
          <AgentsTable
            agents={rows}
            workspaces={workspaceMap}
            canWrite={canWrite}
            canUnbind={mayBindAgents(can, confinedWorkspace)}
            onCreate={() => setCreateOpen(true)}
            onEdit={setEditing}
            onDeactivate={setDeactivateTarget}
            onDelete={setDeleteTarget}
          />
        )}
      </section>

      <Dialog
        open={createOpen && canCreate}
        onOpenChange={(open) => (open ? setCreateOpen(true) : closeCreate())}
      >
        <DialogContent className="max-h-[88vh] max-w-2xl overflow-y-auto">
          {createOpen && canCreate ? (
            <RequireAssurance minAal={AAL.HARDWARE} action="agents">
              <AgentForm
                workspaces={workspaces.data?.items ?? []}
                department={creation.workspace}
                onClose={closeCreate}
              />
            </RequireAssurance>
          ) : null}
        </DialogContent>
      </Dialog>

      <Dialog
        open={editing !== null}
        onOpenChange={(open) => !open && setEditing(null)}
      >
        <DialogContent className="max-h-[88vh] max-w-2xl overflow-y-auto">
          {editing ? (
            <RequireAssurance minAal={AAL.HARDWARE} action="agents">
              <AgentForm
                agent={editing}
                workspaces={workspaces.data?.items ?? []}
                onClose={() => setEditing(null)}
              />
            </RequireAssurance>
          ) : null}
        </DialogContent>
      </Dialog>

      {deactivateTarget ? (
        <RequireAssuranceDialog
          minAal={AAL.HARDWARE}
          action="agents"
          onOpenChange={(open) => !open && setDeactivateTarget(null)}
          title={t('console:agents.deactivateTitle')}
        >
          <ConfirmDialog
            open
            onOpenChange={(open) => !open && setDeactivateTarget(null)}
            title={t('console:agents.deactivateTitle')}
            description={t('console:agents.deactivateBody', {
              name: deactivateTarget.name,
            })}
            confirmLabel={t('console:agents.deactivate')}
            pending={deactivateMutation.isPending}
            onConfirm={() =>
              deactivateMutation.mutate({
                agent: deactivateTarget,
                tenant: activeTenant,
              })
            }
          />
        </RequireAssuranceDialog>
      ) : null}

      {deleteTarget ? (
        <RequireAssuranceDialog
          minAal={AAL.HARDWARE}
          action="agents"
          onOpenChange={(open) => !open && setDeleteTarget(null)}
          title={t('console:agents.deleteTitle')}
        >
          <ConfirmDialog
            open
            onOpenChange={(open) => !open && setDeleteTarget(null)}
            title={t('console:agents.deleteTitle')}
            description={t('console:agents.deleteBody', {
              name: deleteTarget.name,
            })}
            confirmLabel={t('console:agents.delete')}
            tone="danger"
            pending={deleteMutation.isPending}
            onConfirm={() =>
              deleteMutation.mutate({
                agent: deleteTarget,
                tenant: activeTenant,
              })
            }
          />
        </RequireAssuranceDialog>
      ) : null}
    </div>
  )
}

function AgentsTable({
  agents,
  workspaces,
  canWrite,
  canUnbind,
  onCreate,
  onEdit,
  onDeactivate,
  onDelete,
}: {
  agents: AgentDTO[]
  workspaces: Map<string, WorkspaceDTO>
  canWrite: boolean
  /** May delete an agent that has an identity: the server refuses it to anybody else. */
  canUnbind: boolean
  onCreate: () => void
  onEdit: (agent: AgentDTO) => void
  onDeactivate: (agent: AgentDTO) => void
  onDelete: (agent: AgentDTO) => void
}) {
  const { t } = useTranslation('console')
  return (
    <FillingTable
      fill
      oneLine
      colSpan={6}
      nextAction={
        canWrite ? (
          /* The same control as the profiles table's, for the same reason: this line
             opens the header's own dialog in place, so it is a button. The `#deploy-agent`
             fragment it used to carry named no element in the document. */
          <button
            type="button"
            data-testid="agents-next-action"
            className="text-foreground underline underline-offset-4 focus-ring"
            onClick={onCreate}
          >
            {t('agents.nextAction')}
          </button>
        ) : undefined
      }
    >
      <thead>
        <tr>
          <th>{t('agents.name')}</th>
          <th className={HIDDEN_ON_PHONE}>{t('agents.kind')}</th>
          <th>{t('agents.status')}</th>
          <th className={HIDDEN_ON_PHONE}>{t('agents.externalId')}</th>
          <th className={HIDDEN_ON_PHONE}>{t('agents.workspace')}</th>
          <th />
        </tr>
      </thead>
      <tbody>
        {agents.map((agent) => (
          <tr key={agent.id}>
            <td title={agent.id}>
              <NamedRef
                className="font-medium text-foreground"
                name={agent.name}
                reference={agent.id}
                fallback={agent.name}
              />
            </td>
            <td
              className={`font-mono text-caption text-muted-foreground ${HIDDEN_ON_PHONE}`}
            >
              {agent.kind}
            </td>
            <td>
              <Badge
                variant={agent.status === 'active' ? 'success' : 'neutral'}
              >
                {t(`agents.statuses.${agent.status}`, agent.status)}
              </Badge>
            </td>
            <td
              className={`font-mono text-caption text-muted-foreground ${HIDDEN_ON_PHONE}`}
            >
              {agent.external_id || t('agents.notSet')}
            </td>
            <td className={HIDDEN_ON_PHONE}>
              {workspaceLabel(t, workspaces, agent.workspace_id)}
            </td>
            <td className="text-right">
              {canWrite ? (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-label={t('agents.rowMenu', { name: agent.name })}
                    >
                      <MoreHorizontal />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuItem onSelect={() => onEdit(agent)}>
                      <Pencil />
                      {t('agents.edit')}
                    </DropdownMenuItem>
                    {agent.status !== 'inactive' ? (
                      <DropdownMenuItem onSelect={() => onDeactivate(agent)}>
                        <PauseCircle />
                        {t('agents.deactivate')}
                      </DropdownMenuItem>
                    ) : null}
                    {canUnbind || !agent.identity_id ? (
                      <DropdownMenuItem
                        variant="destructive"
                        onSelect={() => onDelete(agent)}
                      >
                        <Trash2 />
                        {t('agents.delete')}
                      </DropdownMenuItem>
                    ) : null}
                  </DropdownMenuContent>
                </DropdownMenu>
              ) : null}
            </td>
          </tr>
        ))}
      </tbody>
    </FillingTable>
  )
}

function AgentForm({
  agent,
  workspaces,
  department,
  onClose,
}: {
  agent?: AgentDTO
  workspaces: WorkspaceDTO[]
  department?: string | null
  onClose: () => void
}) {
  const { t } = useTranslation(['console', 'common'])
  const kept = useKeptForm(`agent:${agent?.id ?? 'new'}`)
  const { activeTenant, can, confinedWorkspace } = useAuth()
  const isEdit = !!agent
  // An administrator places an agent in a department, as a person: editing an existing
  // agent keeps its department unless the caller may place people (membership:write) in the
  // whole organization. Who is confined to a department moves no agent out of it.
  const mayPlace = !isEdit || (can('membership:write') && !confinedWorkspace)
  // And binds it to an identity, as in Governance: the server refuses the change to anybody
  // else, and that of the external ID by which the identity of a bound agent is found.
  const mayBind = mayBindAgents(can, confinedWorkspace)
  const mayRename = mayBind || !agent?.identity_id
  const preflight = useConsolePreflight(AGENT_CREATION, department)
  const draftDispatch = useConsoleDraftDispatch('agent:create:')
  const [name, setName] = useConsoleDraft(
    isEdit ? null : 'agent:create:name',
    agent?.name ?? '',
  )
  const [kind, setKind] = useConsoleDraft(
    isEdit ? null : 'agent:create:kind',
    agent?.kind ?? '',
  )
  const [externalId, setExternalId] = useConsoleDraft(
    isEdit ? null : 'agent:create:externalId',
    agent?.external_id ?? '',
  )
  const [identityId, setIdentityId] = useConsoleDraft(
    isEdit ? null : 'agent:create:identityId',
    agent?.identity_id ?? '',
  )
  const [workspaceId, setWorkspaceId] = useState(
    agent?.workspace_id ?? department ?? WORKSPACE_NONE,
  )
  const [status, setStatus] = useConsoleDraft<AgentStatus>(
    isEdit ? null : 'agent:create:status',
    (agent?.status as AgentStatus | undefined) ?? 'active',
  )
  const [labels, setLabels] = useConsoleDraft(
    isEdit ? null : 'agent:create:labels',
    formatRecord(agent?.labels),
  )
  const [metadata, setMetadata] = useConsoleDraft(
    isEdit ? null : 'agent:create:metadata',
    formatRecord(agent?.metadata),
  )
  const [jsonError, setJsonError] = useConsoleDraft<string | null>(
    isEdit ? null : 'agent:create:jsonError',
    null,
  )

  // The tenant of the click travels in the variables (see AgentsTab).
  const mutation = usePrivilegedMutation<{ tenant: string | null }, AgentDTO>({
    stepUpAction: 'agents',
    mutationFn: async ({ tenant }, authority) => {
      const parsedLabels = parseRecord(labels)
      const parsedMetadata = parseRecord(metadata)
      const input: AgentInput = {
        name: name.trim(),
        kind: kind.trim(),
        // An update that leaves out the identity of an agent keeps it, and the external ID
        // of one that has an identity: a change is sent, also to an empty value.
        external_id:
          externalId === (agent?.external_id ?? '')
            ? agent?.external_id
            : externalId.trim(),
        identity_id:
          identityId === (agent?.identity_id ?? '')
            ? undefined
            : identityId.trim(),
        workspace_id:
          workspaceId === WORKSPACE_NONE
            ? undefined
            : emptyToUndefined(workspaceId),
        status,
        labels: parsedLabels,
        metadata: parsedMetadata,
      }
      return isEdit && agent
        ? consoleApi.updateAgent(agent.id, input, { tenant })
        : department
          ? consoleApi.createAgent(input, {
              ...draftDispatch(await preflight(authority)),
              tenant,
            })
          : consoleApi.createAgent(input, { tenant })
    },
    invalidateKeys: (data) => [
      consoleKeys.agents(activeTenant),
      consoleKeys.agent(activeTenant, data.id),
    ],
    successMessage: (data) =>
      isEdit
        ? t('console:agents.updated', { name: data.name })
        : t('console:agents.created', { name: data.name }),
    onDone: () => {
      kept.forget()
      onClose()
    },
  })

  const valid = name.trim() !== '' && kind.trim() !== ''
  const submit = () => {
    try {
      parseRecord(labels)
      parseRecord(metadata)
      setJsonError(null)
    } catch {
      setJsonError(t('console:agents.jsonObjectError'))
      return
    }
    mutation.mutate({ tenant: activeTenant })
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {isEdit
            ? t('console:agents.editTitle')
            : t('console:agents.createTitle')}
        </DialogTitle>
        <DialogDescription>{t('console:agents.formCaption')}</DialogDescription>
      </DialogHeader>

      <div className="flex flex-col gap-4">
        {isEdit && agent ? (
          <Field label={t('console:agents.id')} htmlFor="agent-id">
            <Input id="agent-id" value={agent.id} readOnly mono />
          </Field>
        ) : null}
        <div className="grid gap-3 md:grid-cols-2">
          <Field label={t('console:agents.name')} htmlFor="agent-name" required>
            <Input
              id="agent-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
            />
          </Field>
          <Field label={t('console:agents.kind')} htmlFor="agent-kind" required>
            <Input
              id="agent-kind"
              value={kind}
              onChange={(event) => setKind(event.target.value)}
              mono
            />
          </Field>
        </div>
        <div className="grid gap-3 md:grid-cols-2">
          <Field label={t('console:agents.status')} htmlFor="agent-status">
            <Select
              value={status}
              onValueChange={(value) => setStatus(value as AgentStatus)}
            >
              <SelectTrigger
                id="agent-status"
                aria-label={t('console:agents.status')}
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {AGENT_STATUSES.map((value) => (
                  <SelectItem key={value} value={value}>
                    {t(`console:agents.statuses.${value}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <Field
            label={t('console:agents.workspace')}
            htmlFor="agent-workspace"
            description={
              mayPlace ? undefined : t('console:agents.workspaceAdministrator')
            }
          >
            <Select
              value={workspaceId}
              onValueChange={setWorkspaceId}
              disabled={!!department || !mayPlace}
            >
              <SelectTrigger
                id="agent-workspace"
                aria-label={t('console:agents.workspace')}
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={WORKSPACE_NONE}>
                  {t('console:agents.workspaceNone')}
                </SelectItem>
                {workspaces.map((workspace) => (
                  <SelectItem key={workspace.id} value={workspace.id}>
                    {workspace.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        </div>
        <div className="grid gap-3 md:grid-cols-2">
          <Field
            label={t('console:agents.externalId')}
            htmlFor="agent-external-id"
            description={
              mayRename ? undefined : t('console:agents.identityAdministrator')
            }
          >
            <Input
              id="agent-external-id"
              value={externalId}
              onChange={(event) => setExternalId(event.target.value)}
              disabled={!mayRename}
              mono
            />
          </Field>
          <Field
            label={t('console:agents.identityId')}
            htmlFor="agent-identity-id"
            description={
              mayBind ? undefined : t('console:agents.identityAdministrator')
            }
          >
            <Input
              id="agent-identity-id"
              value={identityId}
              onChange={(event) => setIdentityId(event.target.value)}
              disabled={!mayBind}
              mono
            />
          </Field>
        </div>
        <Field
          label={t('console:agents.labels')}
          htmlFor="agent-labels"
          description={t('console:agents.jsonHint')}
          error={jsonError ?? undefined}
          fix={t('common:fix.json')}
        >
          <Textarea
            kept={kept.field('labels')}
            id="agent-labels"
            value={labels}
            onChange={(event) => setLabels(event.target.value)}
            rows={4}
            mono
          />
        </Field>
        <Field
          label={t('console:agents.metadata')}
          htmlFor="agent-metadata"
          description={t('console:agents.jsonHint')}
        >
          <Textarea
            kept={kept.field('metadata')}
            id="agent-metadata"
            value={metadata}
            onChange={(event) => setMetadata(event.target.value)}
            rows={4}
            mono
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
          onClick={submit}
          disabled={!valid || mutation.isPending}
        >
          {mutation.isPending ? <Spinner size="sm" aria-hidden /> : null}
          {isEdit ? t('console:agents.save') : t('console:agents.create')}
        </Button>
      </DialogFooter>
    </>
  )
}

function workspaceLabel(
  t: (key: string, options?: Record<string, unknown>) => string,
  workspaces: Map<string, WorkspaceDTO>,
  workspaceId?: string,
) {
  if (!workspaceId) return t('agents.workspaceNone')
  const workspace = workspaces.get(workspaceId)
  if (!workspace) {
    return (
      <NamedRef
        className="text-muted-foreground"
        name={t('agents.workspaceUnknown')}
        reference={workspaceId}
        fallback={t('agents.workspaceUnknown')}
        title={workspaceId}
      />
    )
  }
  return (
    <NamedRef
      className="text-foreground"
      name={workspace.name}
      reference={workspace.slug}
      fallback={workspace.name}
      title={workspace.slug}
    />
  )
}

function emptyToUndefined(value: string): string | undefined {
  const trimmed = value.trim()
  return trimmed === '' ? undefined : trimmed
}

function formatRecord(value?: Record<string, unknown>): string {
  if (!value || Object.keys(value).length === 0) return ''
  return JSON.stringify(value, null, 2)
}

function parseRecord(value: string): Record<string, unknown> | undefined {
  const trimmed = value.trim()
  if (trimmed === '') return undefined
  const parsed = JSON.parse(trimmed) as unknown
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new Error('expected object')
  }
  return parsed as Record<string, unknown>
}
