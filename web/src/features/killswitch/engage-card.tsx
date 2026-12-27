// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The emergency stop (POST /killswitch). Engage is deliberately CHEAP server-side
// (admin-tier + reason; no approval gate, no AAL bar — see modules/governance/killswitch.go
// header), so the console offers ONE verb, "Stop all agents", behind one danger-toned
// confirmation; stopping a single agent is the button beside it. The reason is optional: the
// engine requires one for the audit record, so an empty reason sends NO_REASON. A 409 means
// the scope is already stopped — the existing stop is surfaced (state refetch + the
// engine's message naming it), never swallowed.
import { OctagonAlert } from 'lucide-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Combobox, type ComboboxOption } from '@/components/ui/combobox'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Segmented } from '@/components/ui/segmented'
import { Textarea } from '@/components/ui/textarea'
import { toast } from '@/components/ui/toaster'
import { ApiError } from '@/lib/api/errors'
import { useFailedActionReporter } from '@/lib/hooks/use-privileged-mutation'
import { useAuth } from '@/lib/auth/context'
import { usePendingCommandAction } from '@/features/navigation/command-actions'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { governanceKeys } from '@/features/governance/api'
import { useKeptForm, type KeptText } from '@/lib/kept-text'
import { killswitchApi, killswitchKeys } from './api'
import './i18n'
import type { EngageKillSwitchRequest, KillSwitchScopeKind } from './types'

/** What the stop records when the operator gave no reason. One English sentence, like the
 * engine's own default re-enable reason (killswitch.go), not the operator's UI language:
 * the audit record, the post-review and the evidence pack are searched across operators. */
export const NO_REASON = 'No reason given (stopped from the console).'

/** The engage mutation both verbs share: refresh the stops and the session list on
 * success, relay an existing stop on 409, and report anything else. A failure closes the
 * confirmation and keeps what the operator typed; only a stop that landed clears it. */
function useEngage(close: () => void, clear: () => void) {
  const { t } = useTranslation(['killswitch', 'common', 'errors'])
  const report = useFailedActionReporter('guardian')
  const { activeTenant } = useAuth()
  const queryClient = useQueryClient()

  // The stop's own state is awaited; the session list and the approvals refresh in the
  // background, so a slow read never holds the confirmation open after the stop landed.
  // The approvals: the stop cancels the pending requests of the sessions it ends, and Now
  // and Rules read them under this key; they drop them now, not at their next poll.
  const invalidate = (tenant: string | null) => {
    void queryClient.invalidateQueries({
      queryKey: agentOpsKeys.runs(tenant),
    })
    void queryClient.invalidateQueries({
      queryKey: governanceKeys.approvals(tenant),
    })
    return queryClient.invalidateQueries({
      queryKey: killswitchKeys.all(tenant),
    })
  }

  // The tenant travels with the variables, captured at the click: a stop paused
  // offline, or retried after a step-up, still lands in the tenant it was asked in,
  // and refreshes that tenant's stops, sessions and approvals.
  const engage = useMutation({
    mutationFn: ({
      input,
      tenant,
    }: {
      input: EngageKillSwitchRequest
      tenant: string | null
    }) => killswitchApi.engage(input, { tenant }),
    onSuccess: async (dto, { tenant }) => {
      await invalidate(tenant)
      // What the stop canceled, as the engine counted it.
      toast.success(t('engage.done'), {
        description: `${t('engage.doneBody', { id: dto.id })} ${t('banner.revoked', { count: dto.revoked_approvals })}`,
      })
      close()
      clear()
    },
    onError: async (err, vars) => {
      close()
      if (err instanceof ApiError && err.status === 409) {
        // The scope is already stopped: refetch the live posture so the existing
        // stop shows in the banner/table, and relay the engine's message (it
        // names the stop id and the dual-control path out).
        await invalidate(vars.tenant)
        toast.warning(t('engage.alreadyStopped'), { description: err.message })
        return
      }
      report(err, () => engage.mutate(vars))
    },
  })

  /** Engages a stop in the tenant active at the click. */
  const stop = (input: EngageKillSwitchRequest) =>
    engage.mutate({ input, tenant: activeTenant })

  /** The engine requires a reason for the audit record; none typed says so. */
  const reasonOrDefault = (reason: string) => reason.trim() || NO_REASON

  return { engage, stop, reasonOrDefault }
}

/** The optional reason, the same field in both confirmations. */
function ReasonField({
  kept,
  value,
  onChange,
}: {
  kept: KeptText
  value: string
  onChange: (v: string) => void
}) {
  const { t } = useTranslation('killswitch')
  return (
    <Field
      label={t('engage.reason')}
      htmlFor="ks-reason"
      description={t('engage.reasonHint')}
    >
      <Textarea
        kept={kept}
        id="ks-reason"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        rows={2}
      />
    </Field>
  )
}

/**
 * acceptance (09b, one-admin install): starting again needs two OTHER admin accounts to
 * approve and one to review, for one agent as for all. With fewer than three active admin
 * accounts a stop's confirmation says so before the stop; a roster that cannot be read
 * says it too.
 */
function useFewAdmins(open: boolean): boolean {
  const { activeTenant } = useAuth()
  const roster = useQuery({
    queryKey: consoleKeys.members(activeTenant),
    queryFn: () => consoleApi.listMembers(),
    enabled: open,
    retry: false,
  })
  const activeAdmins = (roster.data?.items ?? []).filter(
    (m) => m.status === 'active' && (m.role === 'admin' || m.role === 'owner'),
  ).length
  return !roster.isSuccess || activeAdmins < 3
}

/** What starting again needs, said in a stop's confirmation on a small installation. */
function RestartNeedsAdmins() {
  const { t } = useTranslation('killswitch')
  return (
    <p className="text-body text-warning" data-slot="restart-needs-admins">
      {t('engage.restartNeedsAdmins')}
    </p>
  )
}

/**
 * The Stop all confirmation, opened by the kill switch's own button and by the status
 * bar's. `running`, when the opener knows it, says how many sessions stop.
 */
export function StopAllConfirm({
  open,
  onOpenChange,
  running,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  running?: number
}) {
  const { t } = useTranslation(['killswitch', 'common'])
  const kept = useKeptForm('stop:estate')
  const [reason, setReason] = useState('')
  const { engage, stop, reasonOrDefault } = useEngage(
    () => onOpenChange(false),
    () => {
      kept.forget()
      setReason('')
    },
  )
  const fewAdmins = useFewAdmins(open)

  return (
    <ConfirmDialog
      open={open}
      onOpenChange={(o) => !engage.isPending && onOpenChange(o)}
      title={t('engage.confirmTitleEstate')}
      description={
        // With the two-admin line below, the body drops its own restart sentence: one
        // clear sentence about starting again, not two (Root, 047 review).
        fewAdmins
          ? t('engage.confirmBodyEstateNoRestart')
          : t('engage.confirmBodyEstate')
      }
      tone="danger"
      confirmLabel={t('engage.stopAll')}
      pending={engage.isPending}
      onConfirm={() =>
        stop({
          scope_kind: 'estate',
          reason: reasonOrDefault(reason),
        })
      }
    >
      {running ? (
        <p className="text-body font-semibold" data-slot="stops-running">
          {t('engage.stopsRunning', { count: running })}
        </p>
      ) : null}
      {fewAdmins ? <RestartNeedsAdmins /> : null}
      <ReasonField
        kept={kept.field('reason')}
        value={reason}
        onChange={setReason}
      />
    </ConfirmDialog>
  )
}

/** THE verb of the kill-switch screen: stop every agent, after one confirmation. */
export function StopAllAction({ estateStopped }: { estateStopped: boolean }) {
  const { t } = useTranslation(['killswitch', 'common'])
  const [open, setOpen] = useState(false)
  // ⌘K "Stop all agents" (registry `killswitch.engage`, governance:killswitch:admin):
  // open the confirmation. Nothing is engaged here — the stop still needs its confirm.
  usePendingCommandAction('killswitch', 'engage', () => setOpen(true))

  return (
    <>
      <Button
        variant="destructive"
        disabled={estateStopped}
        title={estateStopped ? t('banner.estateTitle') : undefined}
        onClick={() => setOpen(true)}
      >
        <OctagonAlert aria-hidden />
        {t('engage.stopAll')}
      </Button>
      <StopAllConfirm open={open} onOpenChange={setOpen} />
    </>
  )
}

/**
 * The single-agent stop, beside Stop all. The agent is picked from the running ones, or
 * comes from a session's Stop; typing its reference is the fallback for an agent that
 * is not running. The view holds `open` and `agentRef`, so a session row can open it
 * pre-filled and a failed stop keeps what was chosen.
 */
export function StopAgentAction({
  open,
  onOpenChange,
  agentRef,
  onAgentRefChange,
  agents,
  agentsKnown,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  agentRef: string
  onAgentRefChange: (ref: string) => void
  /** The agents of the running sessions (`runningAgents`). */
  agents: ComboboxOption[]
  /** Every running session was read, so a ref missing from `agents` runs nowhere. */
  agentsKnown: boolean
}) {
  const { t } = useTranslation(['killswitch', 'common'])
  const kept = useKeptForm('stop:agent')
  const [reason, setReason] = useState('')
  const { engage, stop, reasonOrDefault } = useEngage(
    () => onOpenChange(false),
    () => {
      kept.forget()
      onAgentRefChange('')
      setReason('')
    },
  )
  const fewAdmins = useFewAdmins(open)
  const ref = agentRef.trim()
  const picked = agents.some((a) => a.value === ref) ? ref : null
  const notRunning = agentsKnown && ref !== '' && picked === null

  return (
    <>
      <Button onClick={() => onOpenChange(true)}>{t('engage.stopOne')}</Button>
      <ConfirmDialog
        open={open}
        onOpenChange={(o) => !engage.isPending && onOpenChange(o)}
        title={t('engage.confirmTitleAgent')}
        description={
          fewAdmins
            ? t('engage.confirmBodyAgentNoRestart')
            : t('engage.confirmBodyAgent')
        }
        tone="danger"
        confirmLabel={t('engage.stopAgent')}
        // The engine 400s an agent stop without its ref.
        confirmDisabled={ref === ''}
        pending={engage.isPending}
        onConfirm={() =>
          stop({
            scope_kind: 'agent',
            scope_ref: ref,
            reason: reasonOrDefault(reason),
          })
        }
      >
        {fewAdmins ? <RestartNeedsAdmins /> : null}
        {/* "No agent is running" is said only when every running session was read;
            without the read (no sessions:run:read, a failure) the typed ref stays. */}
        {agents.length > 0 || agentsKnown ? (
          <Field label={t('engage.agentPick')} htmlFor="ks-agent-pick">
            <Combobox
              id="ks-agent-pick"
              aria-label={t('engage.agentPick')}
              options={agents}
              value={picked}
              onChange={(v) => onAgentRefChange(v ?? '')}
              placeholder={
                agents.length > 0
                  ? t('engage.agentPickPlaceholder')
                  : t('engage.agentPickNone')
              }
              searchPlaceholder={t('engage.agentPickSearch')}
              emptyText={t('engage.agentPickNone')}
              disabled={agents.length === 0}
            />
          </Field>
        ) : null}
        <Field
          label={t('engage.agentRef')}
          htmlFor="ks-agent-ref"
          description={t('engage.agentRefHint')}
          required
        >
          <Input
            id="ks-agent-ref"
            value={agentRef}
            onChange={(e) => onAgentRefChange(e.target.value)}
            mono
          />
        </Field>
        {notRunning ? (
          <p className="text-body text-warning" data-slot="agent-not-running">
            {t('engage.agentNotRunning')}
          </p>
        ) : null}
        <ReasonField
          kept={kept.field('reason')}
          value={reason}
          onChange={setReason}
        />
      </ConfirmDialog>
    </>
  )
}

/** The kinds of a scoped stop of sessions (A9 row 9.2). */
export const SESSION_SCOPES = ['person', 'group', 'provider', 'node'] as const
type SessionScope = (typeof SESSION_SCOPES)[number] & KillSwitchScopeKind

/**
 * The scoped stop, beside Stop one agent: every session of one person, of the members of
 * one group, of one provider or on one node stops at once and none of them can start,
 * until two other administrators re-enable it.
 */
export function StopScopedAction() {
  const { t } = useTranslation(['killswitch', 'common'])
  const kept = useKeptForm('stop:scope')
  const [open, setOpen] = useState(false)
  const [kind, setKind] = useState<SessionScope>('person')
  const [ref, setRef] = useState('')
  const [reason, setReason] = useState('')
  const { engage, stop, reasonOrDefault } = useEngage(
    () => setOpen(false),
    () => {
      kept.forget()
      setRef('')
      setReason('')
    },
  )
  const fewAdmins = useFewAdmins(open)
  const target = ref.trim()

  return (
    <>
      <Button onClick={() => setOpen(true)}>{t('engage.stopScoped')}</Button>
      <ConfirmDialog
        open={open}
        onOpenChange={(o) => !engage.isPending && setOpen(o)}
        title={t('engage.confirmTitleScoped')}
        description={
          fewAdmins
            ? t('engage.confirmBodyScopedNoRestart')
            : t('engage.confirmBodyScoped')
        }
        tone="danger"
        confirmLabel={t('engage.stopScopedConfirm')}
        // The engine 400s a scoped stop without its reference.
        confirmDisabled={target === ''}
        pending={engage.isPending}
        onConfirm={() =>
          stop({
            scope_kind: kind,
            scope_ref: target,
            reason: reasonOrDefault(reason),
          })
        }
      >
        {fewAdmins ? <RestartNeedsAdmins /> : null}
        <Field label={t('engage.scopeKind')}>
          <Segmented
            aria-label={t('engage.scopeKind')}
            options={SESSION_SCOPES.map((value) => ({
              value,
              label: t(`scope.${value}`),
            }))}
            value={kind}
            onValueChange={setKind}
          />
        </Field>
        <Field
          label={t('engage.scopeRef')}
          htmlFor="ks-scope-ref"
          description={t(`engage.scopeRefHint.${kind}`)}
          required
        >
          <Input
            id="ks-scope-ref"
            value={ref}
            onChange={(e) => setRef(e.target.value)}
            mono
          />
        </Field>
        <ReasonField
          kept={kept.field('reason')}
          value={reason}
          onChange={setReason}
        />
      </ConfirmDialog>
    </>
  )
}
