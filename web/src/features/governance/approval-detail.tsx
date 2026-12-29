// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryErrorState } from '@/components/layout/query-error-state'
import { AppLink } from '@/components/ui/app-link'
import { useQuery } from '@tanstack/react-query'
import { Check, Loader2 } from 'lucide-react'
import { useCallback, useEffect, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useOfflineGuard } from '@/components/ui/offline-actions'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { ForbiddenState } from '@/components/ui/error-state'
import { CommandKeys } from '@/components/layout/command-keys'
import { StepUpRequiredState } from '@/components/layout/step-up-state'
import { withInlineCommands } from '@/components/ui/inline-commands'
import { KvList, KvRow } from '@/components/ui/kv'
import { useDeclareDecision } from '@/components/ui/page-actions'
import { Skeleton } from '@/components/ui/skeleton'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { formatDateTime } from '@/lib/format'
import { currentLanguage } from '@/lib/i18n'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import {
  ariaKeys,
  isTypingTarget,
  modalIsOpen,
  navLeader,
  resolveBinding,
} from '@/lib/keybindings/model'
import { useCommandKeys } from '@/lib/keybindings/effective'
import { KEYBINDINGS } from '@/lib/keybindings/table'
import { RelTimeLabel } from '@/features/shared'
import { useOpensAtEdition } from '@/features/console/commercial-edition'
import { useObjectActionsStore } from '@/stores/object-actions'
import { governanceApi, governanceKeys } from './api'
import {
  ApprovalDetails,
  ApprovalPreview,
  requestWords,
  approvalCommandUnknown,
} from './approval-preview'
import { RequestState } from './approval-queue'
import { DenyDialog, useDecision, useMayDecide } from './decision-dialog'
import { DurationSelect } from './duration-select'
import { APPROVAL_READ } from './use-pending-approvals'
import './i18n'
import { canDecideOnRequest } from './types'
import type { ApprovalDTO, DecisionDTO } from './types'

/** A tool-call approval (claude.tool, provider.tool, mcp.tool …): its reason
 * names the command or path under review. */
function isToolCall(subjectKind?: string): boolean {
  return subjectKind?.endsWith('.tool') ?? false
}

/** The approval the engine opens to re-enable a stopped estate (dual control). */
const REENABLE_ACTION = 'security.killswitch.reenable'

/** The region the queue's keys belong to: the queue and the open requests in it. */
export const APPROVAL_QUEUE_REGION = 'data-approval-queue'

/** A bare key is the queue's only where the person is reading the queue: on the page
 * itself or inside the queue. Never in a field, a modal, or a control that answers letters
 * itself (a select's or a menu's typeahead), never as the second half of a `g` sequence,
 * and never from the row of another request than `card`, the one the key would decide. */
function queueOwnsKey(e: KeyboardEvent, card: Element | null): boolean {
  if (e.defaultPrevented || e.repeat || e.isComposing) return false
  if (navLeader.armed()) return false
  const target = e.target
  if (isTypingTarget(target) || modalIsOpen()) return false
  if (target === document.body) return true
  if (!(target instanceof Element)) return false
  const item = target.closest('[role="listitem"]')
  return (
    !!target.closest(`[${APPROVAL_QUEUE_REGION}]`) &&
    !target.closest('[role="combobox"],[role="listbox"],[role="menu"]') &&
    (!item || item.contains(card))
  )
}

/** Whether all of `el` is on screen. A browser that cannot say is not held to it. */
function useWholeInView(el: Element | null): boolean {
  const [inView, setInView] = useState(
    () => typeof IntersectionObserver !== 'function',
  )
  useEffect(() => {
    if (!el || typeof IntersectionObserver !== 'function') return
    const observer = new IntersectionObserver(
      ([entry]) => setInView(!!entry && entry.intersectionRatio >= 1),
      { threshold: [0, 1] },
    )
    observer.observe(el)
    return () => observer.disconnect()
  }, [el])
  return inView
}

/**
 * ApprovalDetailPanel is the whole request, open under its row: why, what will run, the
 * rule that asked and what it reaches, who asked and who approved, the decision, and, behind
 * Details, the references and the immutable, append-only trail (read-only, never an edit or
 * delete affordance).
 *
 * ONE REQUEST LEADS. Several may be open at once, each with its answers; only the one that
 * leads wears the page's orange button and holds `A` and `D`. Every other one is the same
 * request with a plain Approve, and moving into it makes it the one that leads.
 *
 * APPROVE ONCE IS ONE ACTION. The command, the rule and the reach are on screen above the
 * button, so a second confirmation would only repeat them; the engine records the one
 * decision in the ledger. Deny keeps its dialog for the note a refusal usually wants.
 * `A` and `D` do the same from the keyboard, outside a field and outside a modal, and `A`
 * only while the whole request is on screen: until then it brings it into view.
 *
 * The list's row is shown at once; the request that leads and its trail are then read and
 * polled every 12 s (no SSE), so a status change or a new decision shows without a refresh.
 * The others follow the list, which polls as often.
 */
export function ApprovalDetailPanel({
  approvalId,
  approval,
  lead = true,
}: {
  approvalId: string
  /** The queue's row for it, shown while the engine's read arrives; absent for a linked
   * request the queue does not list (decided, expired, or under another filter). */
  approval?: ApprovalDTO
  lead?: boolean
}) {
  const { t } = useTranslation(['governance', 'common'])
  const { activeTenant, can, principal } = useAuth()
  const canWrite = can('governance:approval:write')
  // The trail is not on the member door: a person of role `member` reads the request alone.
  const readsTrail = can(APPROVAL_READ)

  const [denyOpen, setDenyOpen] = useState(false)
  const [confirmCancel, setConfirmCancel] = useState(false)

  const query = useQuery({
    queryKey: governanceKeys.approval(activeTenant, approvalId),
    queryFn: () => governanceApi.getApproval(approvalId),
    placeholderData: approval,
    enabled: lead || !approval,
    refetchInterval: 12_000,
  })
  const detail = lead ? query.data : (approval ?? query.data)

  const decisions = useQuery({
    queryKey: governanceKeys.decisions(activeTenant, approvalId),
    queryFn: () => governanceApi.listDecisions(approvalId),
    enabled: readsTrail,
    refetchInterval: 12_000,
  })
  const { mayDecide, decidedByMe } = useMayDecide(detail)

  const approve = useDecision(approvalId, 'approve')
  // Business: the approver chooses how long the grant lasts ('0' is no limit; the engine
  // never lets it outlast the request's own window).
  const offersWindow = useOpensAtEdition()({ minEdition: 'business' })
  const [lastsFor, setLastsFor] = useState('0')
  const lastsId = useId()

  const cancel = usePrivilegedMutation<{ tenant: string | null }>({
    stepUpAction: 'approvals',
    mutationFn: ({ tenant }) =>
      governanceApi.cancelApproval(approvalId, { tenant }),
    invalidateKeys: () => [
      governanceKeys.approvals(activeTenant),
      governanceKeys.approval(activeTenant, approvalId),
    ],
    successMessage: t('cancel.done'),
    onDone: () => setConfirmCancel(false),
  })

  const isPending = detail?.status === 'pending'
  // Said wherever the request is scrolled to, so New session does not change color with a
  // scroll.
  useDeclareDecision(lead && isPending && mayDecide)
  const card = useRef<HTMLDivElement>(null)
  // The request and its answers, which are what the key needs on screen; the details are not.
  const [request, setRequest] = useState<HTMLDivElement | null>(null)
  const inView = useWholeInView(request)
  const { mutate: decide, isPending: deciding } = approve
  const approvingSession = deciding && approve.variables?.scope === 'session'
  // One decision per action: a second click or key that lands before the first one's
  // render is dropped here, not sent and refused.
  const inFlight = useRef(false)
  const offline = useOfflineGuard()
  useEffect(() => {
    if (!deciding) inFlight.current = false
  }, [deciding])
  const approveRequest = useCallback(
    (scope?: 'session') => {
      // The button, the key and the palette approve through here: refused while the
      // engine cannot be reached, never queued for the reconnect.
      if (offline) return offline.refuse()
      if (inFlight.current) return
      inFlight.current = true
      const seconds = offersWindow ? Number(lastsFor) : 0
      decide({
        decision: 'approve',
        ...(scope ? { scope } : {}),
        ...(seconds > 0 ? { expires_in_seconds: seconds } : {}),
      })
    },
    [decide, offline, offersWindow, lastsFor],
  )
  // The keys that decide, as the person has them: the buttons announce them.
  const approveKeys = ariaKeys(useCommandKeys('approvals.approve'))
  const denyKeys = ariaKeys(useCommandKeys('approvals.deny'))

  useEffect(() => {
    if (!lead || !mayDecide) return
    const onKey = (e: KeyboardEvent) => {
      if (!queueOwnsKey(e, card.current)) return
      const command = resolveBinding(KEYBINDINGS, e, { approvalQueue: true })
      if (command === 'approvals.approve') {
        e.preventDefault()
        // Nobody approves a request that is half off the screen: the key shows it first.
        if (inView) approveRequest()
        else request?.scrollIntoView?.({ block: 'nearest' })
      } else if (command === 'approvals.deny') {
        e.preventDefault()
        setDenyOpen(true)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [lead, mayDecide, inView, request, approveRequest])

  // ⌘K lists the open request's decisions first, with the keys that make them.
  // In words: what the request says, never its id.
  const objectLabel = detail
    ? (detail.review?.tool ??
      requestWords(detail) ??
      detail.subject_ref ??
      t('approvals.title'))
    : ''
  useEffect(() => {
    if (!lead || !mayDecide || !objectLabel) return
    useObjectActionsStore.getState().set({
      label: objectLabel,
      actions: [
        {
          id: 'approve',
          label: t('approvals.approveOnce'),
          command: 'approvals.approve',
          run: () => approveRequest(),
        },
        {
          id: 'deny',
          label: t('approvals.deny'),
          command: 'approvals.deny',
          run: () => setDenyOpen(true),
        },
      ],
    })
    return () => useObjectActionsStore.getState().set(null)
  }, [lead, mayDecide, objectLabel, approveRequest, t])

  return (
    // One element whether it leads or not, so what the person has open in it (a note, a
    // duration, the details) stays as the lead moves.
    <div
      ref={card}
      role={lead ? 'complementary' : 'group'}
      aria-label={t('preview.requestSummary')}
      className="flex min-w-0 flex-col gap-3 px-4 pt-3 pb-4 text-foreground"
      data-slot={lead ? 'approval-panel' : 'approval-open'}
      data-trust-chrome=""
    >
      {query.error instanceof ApiError && query.error.isStepUpRequired ? (
        // ⛔ ASSURANCE BEFORE ROLE, and here the engine really sends it:
        // `modules/governance/approvals.go:579` answers 403 with `code: step_up_required`.
        // `isForbidden` is ONLY the status (lib/api/errors.ts:59-61), so the approval's sheet
        // was replaced by "you are not authorized" exactly when what was needed was to
        // confirm the session.
        <StepUpRequiredState
          action="showPage"
          onElevated={() => void query.refetch()}
        />
      ) : query.error instanceof ApiError && query.error.isForbidden ? (
        <ForbiddenState />
      ) : !detail && query.isPending ? (
        <div className="flex flex-col gap-3">
          {Array.from({ length: 3 }).map((_, i) => (
            <Skeleton key={i} className="h-16 w-full" />
          ))}
        </div>
      ) : (query.error && lead) || !detail ? (
        <QueryErrorState error={query.error} retry={() => query.refetch()} />
      ) : (
        <>
          <div
            ref={setRequest}
            className="flex min-w-0 scroll-my-4 flex-col gap-3"
          >
            <RequestState approval={detail} open />

            {/* Why and what will run first, then the rule that asked and what it reaches. */}
            <ApprovalPreview approval={detail} />

            {detail.closed_by_restart ? (
              <p className="text-body text-text-2" role="status">
                {t('detail.closedByRestart')}
              </p>
            ) : null}

            {isPending && decidedByMe ? (
              <p className="text-body text-text-2" role="status">
                {t('detail.decidedByYou')}
              </p>
            ) : isPending &&
              !mayDecide &&
              detail.action !== REENABLE_ACTION &&
              detail.requested_by === principal?.actor ? (
              <p className="text-body text-text-2" role="status">
                {/* The engine names who else decides, below, when it can. */}
                {detail.deciders
                  ? t('detail.ownRequest')
                  : t('detail.cannotDecideOwn')}
              </p>
            ) : null}

            {isPending && !mayDecide ? (
              <Deciders people={detail.deciders} />
            ) : null}

            {/* acceptance: the requester of an estate re-enable cannot decide it, and the panel
              offered nothing else. It says what is needed and where to do it. */}
            {isPending &&
            detail.action === REENABLE_ACTION &&
            !canDecideOnRequest(
              detail.requested_by,
              principal?.actor,
              principal?.kind,
            ) ? (
              <div
                className="text-body text-text-2"
                data-slot="reenable-needs-admins"
              >
                {/* The command in the sentence reads as a command (the inline chip with Copy),
                  not as text between backticks (Root, 047 review). */}
                {withInlineCommands(t('detail.reenableNeedsAdmins'))}{' '}
                <AppLink
                  href="/identity"
                  className="text-foreground underline underline-offset-2"
                >
                  {t('detail.openPeople')}
                </AppLink>
              </div>
            ) : null}

            {isPending && mayDecide && offersWindow ? (
              <div className="flex items-center gap-2">
                <label htmlFor={lastsId} className="text-caption text-text-2">
                  {t('approvals.lastsFor')}
                </label>
                <DurationSelect
                  id={lastsId}
                  value={lastsFor}
                  onChange={setLastsFor}
                />
              </div>
            ) : null}
            {isPending && (mayDecide || canWrite) ? (
              <div className="flex flex-wrap items-center gap-2">
                {mayDecide && (
                  <Button
                    variant="destructive"
                    size="sm"
                    aria-keyshortcuts={lead ? denyKeys : undefined}
                    onClick={() => setDenyOpen(true)}
                  >
                    {t('approvals.deny')}
                    {/* The hint keeps its room where the key is another request's, so no
                        button moves between pointer down and pointer up. */}
                    <span className={lead ? 'contents' : 'invisible contents'}>
                      <CommandKeys command="approvals.deny" />
                    </span>
                  </Button>
                )}
                {mayDecide && detail.session_scope_allowed && (
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={deciding}
                    onClick={() => approveRequest('session')}
                  >
                    {approvingSession ? (
                      <Loader2 aria-hidden className="animate-spin" />
                    ) : (
                      <Check aria-hidden />
                    )}
                    {approvingSession
                      ? t('approvals.approving')
                      : t('approvals.approveForSession')}
                  </Button>
                )}
                {mayDecide && (
                  <Button
                    variant={lead ? 'primary' : 'secondary'}
                    size="sm"
                    disabled={deciding}
                    aria-keyshortcuts={lead ? approveKeys : undefined}
                    onClick={() => approveRequest()}
                  >
                    {/* Disabled only while its decision is sent, and it says so. */}
                    {deciding && !approvingSession ? (
                      <Loader2 aria-hidden className="animate-spin" />
                    ) : (
                      <Check />
                    )}
                    {deciding && !approvingSession
                      ? t('approvals.approving')
                      : t('approvals.approveOnce')}
                    <span className={lead ? 'contents' : 'invisible contents'}>
                      <CommandKeys command="approvals.approve" />
                    </span>
                  </Button>
                )}
                {canWrite && (
                  <Button
                    variant="ghost"
                    size="sm"
                    className="ml-auto"
                    onClick={() => setConfirmCancel(true)}
                  >
                    {t('approvals.cancel')}
                  </Button>
                )}
              </div>
            ) : null}
            {isPending &&
            mayDecide &&
            !detail.session_scope_allowed &&
            detail.policy_ref ? (
              <p className="text-caption text-text-2">
                {t('approvals.sessionPolicy')}
              </p>
            ) : null}
          </div>

          {/* A request already decided opens on its record: who decided what, and when. */}
          <ApprovalDetails approval={detail} open={!isPending}>
            <Overview detail={detail} />
            {readsTrail ? (
              <section className="flex flex-col gap-2">
                <h2 className="text-body font-medium text-foreground">
                  {t('detail.trail')}
                </h2>
                <p className="text-caption text-text-2">
                  {t('detail.trailCaption')}
                </p>
                <DecisionTrail
                  items={decisions.data?.items ?? []}
                  loading={decisions.isLoading}
                  error={decisions.error}
                  onRetry={() => decisions.refetch()}
                />
              </section>
            ) : null}
          </ApprovalDetails>
        </>
      )}

      {/* Deny (HIGH risk, danger + note). */}
      {detail && (
        <DenyDialog
          open={denyOpen}
          onOpenChange={setDenyOpen}
          approval={detail}
        />
      )}

      {/* Cancel / withdraw (medium risk, danger). */}
      {detail && (
        <ConfirmDialog
          open={confirmCancel}
          onOpenChange={setConfirmCancel}
          title={t('cancel.title')}
          description={t('cancel.body')}
          tone="danger"
          confirmLabel={t('cancel.confirm')}
          pending={cancel.isPending}
          onConfirm={() => cancel.mutate({ tenant: activeTenant })}
        />
      )}
    </div>
  )
}

/** Who may still decide a request this person may not, as the engine lists them. Absent
 * is unknown and says nothing; empty is nobody else. */
function Deciders({ people }: { people: ApprovalDTO['deciders'] }) {
  const { t } = useTranslation('governance')
  if (!people) return null
  if (people.length === 0)
    return <p className="text-body text-text-2">{t('detail.nobodyDecides')}</p>
  const list = new Intl.ListFormat(currentLanguage(), { type: 'conjunction' })
  const names = list.format(
    people.map((p) => p.display_name || t('detail.someoneWithRights')),
  )
  return (
    <p className="text-body text-text-2">{t('detail.whoDecides', { names })}</p>
  )
}

function Overview({ detail }: { detail: ApprovalDTO }) {
  const { t } = useTranslation('governance')
  return (
    <KvList>
      {detail.action && (
        <KvRow label={t('detail.action')} mono>
          {detail.action}
        </KvRow>
      )}
      {detail.subject_kind && (
        <KvRow label={t('detail.subjectKind')}>{detail.subject_kind}</KvRow>
      )}
      {detail.subject_ref && (
        <KvRow label={t('detail.subjectRef')} mono align="start">
          {detail.subject_ref}
        </KvRow>
      )}
      {detail.launched_by && (
        <KvRow label={t('detail.launchedBy')} mono>
          <span title={t('approvals.actorHint')}>{detail.launched_by}</span>
        </KvRow>
      )}
      {detail.requested_by && (
        <KvRow label={t('detail.requestedBy')} mono>
          <span title={t('approvals.actorHint')}>{detail.requested_by}</span>
        </KvRow>
      )}
      <KvRow label={t('detail.threshold')} mono>
        {detail.required_approvals}
      </KvRow>
      <KvRow label={t('detail.approveCount')} mono>
        {detail.approve_count}
      </KvRow>
      <KvRow label={t('detail.rejectCount')} mono>
        {detail.reject_count}
      </KvRow>
      {detail.policy_ref && (
        <KvRow label={t('detail.policyRef')} mono>
          {detail.policy_ref}
        </KvRow>
      )}
      {detail.expires_at && (
        <KvRow label={t('detail.expiresAt')}>
          <RelTimeLabel ts={detail.expires_at} />
        </KvRow>
      )}
      {detail.escalate_at && (
        <KvRow label={t('detail.escalateAt')}>
          <RelTimeLabel ts={detail.escalate_at} />
        </KvRow>
      )}
      {detail.decided_at && (
        <KvRow label={t('detail.decidedAt')}>
          <RelTimeLabel ts={detail.decided_at} />
        </KvRow>
      )}
      {detail.status === 'approved' && detail.grant_expires_at && (
        <KvRow label={t('detail.grantExpiresAt')}>
          {formatDateTime(detail.grant_expires_at)}
        </KvRow>
      )}
      {detail.reason && (
        <KvRow label={t('detail.reason')} align="start">
          {approvalCommandUnknown(detail) ? (
            // No command and no path in it (HU-R32): no command block, and it says so.
            <span className="flex flex-col gap-1">
              <span className="text-warning">
                {t('preview.commandUnknown')}
              </span>
              <span className="whitespace-pre-wrap break-all text-caption text-text-2">
                {detail.reason}
              </span>
            </span>
          ) : isToolCall(detail.subject_kind) ? (
            // A tool call's reason carries the command the reviewer approves:
            // shown whole, as code, wrapped at any character, scrolled when long.
            <pre
              data-slot="approval-command"
              className="max-h-80 overflow-y-auto whitespace-pre-wrap break-all rounded-md bg-muted px-2 py-1.5 font-mono text-caption text-foreground"
            >
              {detail.reason}
            </pre>
          ) : (
            detail.reason
          )}
        </KvRow>
      )}
    </KvList>
  )
}

function DecisionTrail({
  items,
  loading,
  error,
  onRetry,
}: {
  items: DecisionDTO[]
  loading: boolean
  error: unknown
  onRetry: () => void
}) {
  const { t } = useTranslation('governance')

  if (loading) {
    return (
      <div className="flex flex-col gap-2">
        {Array.from({ length: 2 }).map((_, i) => (
          <Skeleton key={i} className="h-14 w-full" />
        ))}
      </div>
    )
  }
  // Second decision in the file: the approval trail is gated separately from the sheet.
  if (error instanceof ApiError && error.isStepUpRequired)
    return <StepUpRequiredState action="showPage" onElevated={onRetry} />
  if (error instanceof ApiError && error.isForbidden) return <ForbiddenState />
  if (error) return <QueryErrorState error={error} retry={onRetry} />
  if (items.length === 0)
    return (
      <EmptyState
        size="panel"
        description={t('detail.trailEmptyHint')}
        title={t('detail.trailEmpty')}
      />
    )

  return (
    <ol className="flex flex-col divide-y divide-border">
      {items.map((d, i) => {
        const approved = d.decision === 'approve'
        return (
          <li
            key={`${d.decider}:${d.decided_at ?? i}`}
            className="py-2.5 first:pt-0 last:pb-0"
          >
            <div className="flex items-center justify-between gap-2">
              <Badge variant={approved ? 'success' : 'danger'}>
                {approved
                  ? d.scope === 'session'
                    ? t('detail.decisionApproveForSession')
                    : t('detail.decisionApprove')
                  : t('detail.decisionReject')}
              </Badge>
              {d.decided_at && (
                <span className="text-caption text-muted-foreground">
                  <RelTimeLabel ts={d.decided_at} />
                </span>
              )}
            </div>
            <p
              className="mt-1 font-mono text-caption text-muted-foreground"
              title={t('approvals.actorHint')}
            >
              {d.decider}
            </p>
            {d.note && (
              <p className="mt-2 text-body text-foreground">{d.note}</p>
            )}
          </li>
        )
      })}
    </ol>
  )
}
