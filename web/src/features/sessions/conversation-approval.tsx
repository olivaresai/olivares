// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE REQUEST A SESSION WAITS ON, IN ITS CONVERSATION (the regression design). The person reads
// what will run, why, the rule that asked, what it reaches and who asks, and answers it
// where they read it: Approve once, or Deny. The reply field below stays usable, so a
// typed message can tell the agent to do something else instead.
//
// Every fact is the approval queue's own (features/governance/approval-preview.tsx) and
// every decision goes through the queue's own mutation: this is another place to decide,
// not another way to.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Check,
  ChevronRight,
  ExternalLink,
  Eye,
  EyeOff,
  KeyRound,
  Loader2,
  ShieldCheck,
} from 'lucide-react'
import { useCallback, useEffect, useId, useRef, useState } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useOfflineGuard } from '@/components/ui/offline-actions'
import { PathText } from '@/components/ui/path-text'
import { KvList, KvRow } from '@/components/ui/kv'
import { ApiError } from '@/lib/api/errors'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import { toolName } from '@/lib/api/sessions/engine-tools'
import type { RunDTO } from '@/lib/api/sessions/types'
import { governanceApi, governanceKeys } from '@/features/governance/api'
import {
  approvalReaches,
  approvalWhy,
  ApprovalWhatRuns,
  useAskedBy,
  useRuleName,
} from '@/features/governance/approval-preview'
import {
  DenyDialog,
  useDecision,
  useMayDecide,
} from '@/features/governance/decision-dialog'
import { APPROVAL_READ } from '@/features/governance/use-pending-approvals'
import type { ApprovalDTO } from '@/features/governance/types'
import { useAuth } from '@/lib/auth/context'
import {
  ariaKeys,
  isTypingTarget,
  modalIsOpen,
  resolveBinding,
} from '@/lib/keybindings/model'
import { useCommandKeys } from '@/lib/keybindings/effective'
import { KEYBINDINGS } from '@/lib/keybindings/table'
import { CommandKeys } from '@/components/layout/command-keys'
import { runAwaitedApproval, runHasOwnPendingApproval } from './provenance'
import '@/features/governance/i18n'
import './i18n'

/** An open menu has the keys too (its letters are typeahead). */
const OPEN_MENU = '[role="menu"][data-state="open"]'
/** Of two conversations side by side, the column that does not take the keys. */
const OTHER_COLUMN = '[data-focused="false"]'

/** The request this run waits on, when the person may read it; nothing otherwise. */
export function ConversationApproval({ run }: { run: RunDTO }) {
  const { can, principal } = useAuth()
  const id = runAwaitedApproval(run)
  const canRead =
    can(APPROVAL_READ) ||
    (can('sessions:run:read') && runHasOwnPendingApproval(run, principal))
  if (!id || !canRead) return null
  return <ApprovalCard key={id} id={id} run={run} />
}

function ApprovalCard({ id, run }: { id: string; run: RunDTO }) {
  const { t } = useTranslation('sessions')
  const { activeTenant } = useAuth()
  const query = useQuery({
    queryKey: governanceKeys.approval(activeTenant, id),
    queryFn: () => governanceApi.getApproval(id),
    // As the queue's open request: a decision made elsewhere shows without a reload.
    // Stop polling when the backend refuses or hides the request (e.g. an explicit
    // forbid closing the member door).
    refetchInterval: (q) =>
      q.state.error instanceof ApiError &&
      (q.state.error.isForbiddenOrEdition || q.state.error.status === 404)
        ? false
        : 12_000,
  })
  const titleId = useId()
  const approval = query.data
  const isSecretRequest = Boolean(approval?.review?.secret_prompt)
  return (
    <section
      data-trust-chrome=""
      aria-labelledby={titleId}
      data-testid="conversation-approval"
      className="my-3 flex min-w-0 flex-col gap-2.5 rounded-card border border-line-strong bg-surface p-3 text-foreground"
    >
      <h3
        id={titleId}
        className="flex items-center gap-2 text-body font-medium text-text"
      >
        {isSecretRequest ? (
          <KeyRound aria-hidden className="size-4 shrink-0 text-warning" />
        ) : (
          <ShieldCheck aria-hidden className="size-4 shrink-0 text-warning" />
        )}
        {isSecretRequest ? t('approval.secret.title') : t('approval.title')}
      </h3>
      {approval ? (
        <ApprovalBody approval={approval} run={run} />
      ) : query.isError ? (
        <p role="status" className="text-body text-danger">
          {t('approval.unreadable')}
        </p>
      ) : null}
    </section>
  )
}

/** A decision moves the session too: its run record and runs list are read again now,
 * so the composer and the session list leave the waiting state without a reload. */
function useRefreshRuns() {
  const queryClient = useQueryClient()
  const { activeTenant } = useAuth()
  return useCallback(() => {
    void queryClient.invalidateQueries({
      queryKey: agentOpsKeys.all(activeTenant),
    })
  }, [queryClient, activeTenant])
}

function ApprovalBody({
  approval,
  run,
}: {
  approval: ApprovalDTO
  run: RunDTO
}) {
  const { t } = useTranslation('sessions')
  const { t: tg } = useTranslation('governance')
  const rule = useRuleName(approval)
  const reach = approvalReaches(approval, run.reaches, tg)
  const why = approvalWhy(approval)
  const tool = run.provider_driver ? toolName(run.provider_driver) : null
  const asker = useAskedBy(approval)
  const pending = approval.status === 'pending'
  const { mayDecide, decidedByMe } = useMayDecide(approval)
  const refreshRuns = useRefreshRuns()
  const approve = useDecision(approval.id, 'approve', refreshRuns)
  const [denyOpen, setDenyOpen] = useState(false)
  const card = useRef<HTMLDivElement>(null)
  // The key that approves, as the person has it: announced always, drawn on the button
  // while the card has focus, the one place it then acts. Reserve its space so
  // focusing a button cannot move Deny away between pointer down and pointer up.
  const approveKeys = ariaKeys(useCommandKeys('surface.approve'))
  // One decision per action: a second key or click before the first one's render is dropped.
  const inFlight = useRef(false)
  const offline = useOfflineGuard()
  const deciding = approve.isPending
  const approvingSession = deciding && approve.variables?.scope === 'session'
  useEffect(() => {
    if (!deciding) inFlight.current = false
  }, [deciding])
  const { mutate } = approve
  const approveRequest = useCallback(
    (scope?: 'session', optionId?: string) => {
      // The button, the key and the palette approve through here: refused while the
      // engine cannot be reached, never queued for the reconnect.
      if (offline) return offline.refuse()
      if (inFlight.current) return
      inFlight.current = true
      mutate({
        decision: 'approve',
        ...(scope ? { scope } : {}),
        ...(optionId ? { option_id: optionId } : {}),
      })
    },
    [mutate, offline],
  )

  const secretPrompt = approval.review?.secret_prompt
  const [secretValue, setSecretValue] = useState('')
  const [secretRevealed, setSecretRevealed] = useState(false)
  const secretInputId = useId()
  useEffect(() => () => setSecretValue(''), [])

  const submitSecret = useCallback(() => {
    if (!secretPrompt) return
    const val = secretValue
    if (!val.trim() || /[\r\n]/.test(val)) return
    if (offline) return offline.refuse()
    if (inFlight.current) return
    inFlight.current = true
    setSecretValue('')
    setSecretRevealed(false)
    mutate({ decision: 'approve', secret_value: val })
  }, [secretPrompt, secretValue, offline, mutate])

  // ALT+A, ONLY WHILE THE WHOLE REQUEST IS IN VIEW: a person approves what they can read,
  // never a card half scrolled away, never past an open dialog or menu, and never in the
  // column beside the one they work in. Secret requests never auto-approve on shortcut.
  const [inView, setInView] = useState(false)
  useEffect(() => {
    const el = card.current
    if (!el || typeof IntersectionObserver !== 'function') return
    const observer = new IntersectionObserver(
      ([entry]) => setInView(!!entry && entry.intersectionRatio >= 1),
      { threshold: [0, 1] },
    )
    observer.observe(el)
    return () => observer.disconnect()
  }, [])
  const hasOptions = Boolean(approval?.review?.options?.length)
  useEffect(() => {
    if (!mayDecide || !inView || hasOptions || secretPrompt) return
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.isComposing || e.repeat) return
      if (
        resolveBinding(KEYBINDINGS, e, { workSurface: true }) !==
        'surface.approve'
      )
        return
      if (modalIsOpen() || document.querySelector(OPEN_MENU)) return
      if (card.current?.closest(OTHER_COLUMN)) return
      // In a field, Option+A types a letter on a Mac: that letter is the person's.
      if (isTypingTarget(e.target) && e.key.toLowerCase() !== 'a') return
      e.preventDefault()
      approveRequest()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [mayDecide, inView, hasOptions, secretPrompt, approveRequest])

  const safePromptUrl =
    secretPrompt?.url && /^https:\/\//i.test(secretPrompt.url)
      ? secretPrompt.url
      : null

  return (
    <div ref={card} className="group/approval flex min-w-0 flex-col gap-3">
      {secretPrompt ? (
        <div
          data-testid="secret-request-card"
          className="flex min-w-0 flex-col gap-2.5"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <label
              htmlFor={secretInputId}
              className="text-body font-medium text-text"
            >
              {secretPrompt.label}
            </label>
            {safePromptUrl ? (
              <a
                href={safePromptUrl}
                target="_blank"
                rel="noopener noreferrer"
                data-testid="secret-request-url"
                className="inline-flex items-center gap-1 rounded-md border border-line bg-surface px-2.5 py-1 text-caption font-medium text-text transition-colors hover:bg-hover focus-ring"
              >
                {t('approval.secret.openLink')}
                <ExternalLink aria-hidden className="size-3.5" />
              </a>
            ) : null}
          </div>
          {why ? (
            <p className="text-caption break-words text-text-2">{why}</p>
          ) : null}
          {pending && mayDecide ? (
            <form
              className="flex flex-col gap-2"
              onSubmit={(e) => {
                e.preventDefault()
                submitSecret()
              }}
            >
              <div className="flex items-center gap-1.5">
                <Input
                  id={secretInputId}
                  data-testid="secret-request-input"
                  type={secretRevealed ? 'text' : 'password'}
                  autoComplete="off"
                  autoCorrect="off"
                  autoCapitalize="off"
                  spellCheck={false}
                  value={secretValue}
                  disabled={deciding}
                  placeholder={
                    secretPrompt.placeholder || t('approval.secret.placeholder')
                  }
                  onChange={(e) =>
                    setSecretValue(e.target.value.replace(/[\r\n]/g, ''))
                  }
                  className="min-w-0 flex-1 bg-raised"
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={
                    secretRevealed
                      ? t('approval.secret.hide')
                      : t('approval.secret.show')
                  }
                  title={
                    secretRevealed
                      ? t('approval.secret.hide')
                      : t('approval.secret.show')
                  }
                  onClick={() => setSecretRevealed((v) => !v)}
                  offlineOk
                >
                  {secretRevealed ? (
                    <EyeOff aria-hidden className="size-4" />
                  ) : (
                    <Eye aria-hidden className="size-4" />
                  )}
                </Button>
              </div>
              <p className="text-caption text-text-2">
                {secretPrompt.delivery === 'file'
                  ? t('approval.secret.fileHint')
                  : t('approval.secret.vaultHint')}
              </p>
              <div className="flex flex-wrap items-center gap-2 pt-0.5">
                <Button
                  type="submit"
                  variant="primary"
                  disabled={deciding || !secretValue.trim()}
                  data-testid="secret-request-submit"
                >
                  {deciding ? (
                    <Loader2 aria-hidden className="animate-spin" />
                  ) : (
                    <KeyRound aria-hidden className="size-4" />
                  )}
                  {deciding
                    ? t('approval.secret.submitting')
                    : t('approval.secret.submit')}
                </Button>
                <Button
                  type="button"
                  variant="danger"
                  disabled={deciding}
                  onClick={() => setDenyOpen(true)}
                >
                  {t('approval.secret.decline')}
                </Button>
                <DenyDialog
                  open={denyOpen}
                  onOpenChange={setDenyOpen}
                  approval={approval}
                  onDecided={refreshRuns}
                />
              </div>
            </form>
          ) : pending ? (
            <p className="text-caption text-text-2">
              {decidedByMe ? tg('detail.decidedByYou') : t('approval.notYours')}
            </p>
          ) : (
            <p
              role="status"
              data-status={approval.status}
              className={
                approval.status === 'approved'
                  ? 'text-body font-medium text-success'
                  : 'text-body font-medium text-danger'
              }
            >
              {approval.status === 'approved'
                ? t('approval.secret.provided')
                : approval.status === 'rejected'
                  ? t('approval.denied')
                  : approval.closed_by_restart
                    ? tg('detail.closedByRestart')
                    : t('approval.ended')}
            </p>
          )}
        </div>
      ) : (
        <>
          <ApprovalWhatRuns approval={approval} />
          {pending ? (
            mayDecide ? (
              <div className="flex flex-wrap items-center gap-2">
                {approval.review?.options?.length ? (
                  approval.review.options.map((opt, index) => (
                    <Button
                      key={opt.id}
                      variant={index === 0 ? 'primary' : 'secondary'}
                      size="sm"
                      disabled={deciding}
                      onClick={() => approveRequest(undefined, opt.id)}
                    >
                      {deciding && approve.variables?.option_id === opt.id ? (
                        <Loader2 aria-hidden className="animate-spin" />
                      ) : (
                        <Check aria-hidden />
                      )}
                      {opt.label}
                    </Button>
                  ))
                ) : (
                  <>
                    <Button
                      variant="primary"
                      size="sm"
                      disabled={deciding}
                      aria-keyshortcuts={approveKeys}
                      onClick={() => approveRequest()}
                    >
                      {deciding && !approvingSession ? (
                        <Loader2 aria-hidden className="animate-spin" />
                      ) : (
                        <Check aria-hidden />
                      )}
                      {deciding && !approvingSession
                        ? tg('approvals.approving')
                        : tg('approvals.approveOnce')}
                      <CommandKeys
                        command="surface.approve"
                        className="invisible pointer-fine:group-focus-within/approval:visible"
                      />
                    </Button>
                    {approval.session_scope_allowed && (
                      <Button
                        variant="ghost"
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
                          ? tg('approvals.approving')
                          : tg('approvals.approveForSession')}
                      </Button>
                    )}
                  </>
                )}
                <Button
                  variant="danger"
                  size="sm"
                  onClick={() => setDenyOpen(true)}
                >
                  {tg('approvals.deny')}
                </Button>
                <DenyDialog
                  open={denyOpen}
                  onOpenChange={setDenyOpen}
                  approval={approval}
                  onDecided={refreshRuns}
                />
              </div>
            ) : (
              <p className="text-caption text-text-2">
                {decidedByMe
                  ? tg('detail.decidedByYou')
                  : t('approval.notYours')}
              </p>
            )
          ) : (
            // THE DECISION AS IT WAS MADE: a denial reads as a denial, never as a success.
            <p
              role="status"
              data-status={approval.status}
              className={
                approval.status === 'approved'
                  ? 'text-body font-medium text-success'
                  : 'text-body font-medium text-danger'
              }
            >
              {approval.status === 'approved'
                ? t('approval.approved')
                : approval.status === 'rejected'
                  ? t('approval.denied')
                  : approval.closed_by_restart
                    ? tg('detail.closedByRestart')
                    : t('approval.ended')}
            </p>
          )}
          {pending && approval.subject_kind !== 'claude.tool' ? (
            <p className="text-caption text-text-2">
              {t('approval.feedbackUnsupported')}
            </p>
          ) : null}
          {/* THE FACTS ARE ONE CLICK AWAY, not in the way: why, the rule, what it reaches and
              who asks, under the decision, so opening them moves no button. */}
          <details
            data-testid="approval-details"
            className="group/details text-caption text-text-2"
          >
            <summary className="inline-flex min-h-6 cursor-pointer list-none items-center gap-1 rounded-ctl outline-none hover:text-text focus-ring max-[760px]:min-h-11 [&::-webkit-details-marker]:hidden">
              {t('approval.details')}
              <ChevronRight
                aria-hidden
                className="size-3.5 shrink-0 transition-transform group-open/details:rotate-90 motion-reduce:transition-none"
              />
            </summary>
            <div className="mt-2 flex flex-col gap-2 text-body text-text">
              {/* One column of labels, as the request reads: Why, Rule, Reach, Requested by. */}
              <KvList className="[&_dt]:w-28 [&_dt]:shrink-0">
                {why ? (
                  <KvRow label={t('approval.why')} align="start">
                    <span className="break-words">{why}</span>
                  </KvRow>
                ) : null}
                {rule ? (
                  <KvRow label={t('approval.rule')} align="start">
                    <span className="break-words">{rule}</span>
                  </KvRow>
                ) : null}
                <KvRow label={t('approval.reach')} align="start">
                  {reach.length > 0 ? (
                    <ul className="flex min-w-0 flex-col">
                      {reach.map((r, index) => (
                        <li key={index} className="min-w-0 break-words">
                          {'path' in r ? (
                            <Trans
                              i18nKey={`preview.reachFolder.${r.access}`}
                              ns="governance"
                              components={{
                                path: (
                                  <PathText value={r.path} copy={false} wrap />
                                ),
                              }}
                            />
                          ) : (
                            r.text
                          )}
                        </li>
                      ))}
                    </ul>
                  ) : (
                    t('approval.reachUnknown')
                  )}
                </KvRow>
                <KvRow label={t('approval.requestedBy')} align="start">
                  <span className="break-words">
                    {[tool, asker].filter(Boolean).join(' · ')}
                  </span>
                </KvRow>
              </KvList>
              {pending &&
              mayDecide &&
              !approval.session_scope_allowed &&
              (approval.policy_ref ||
                approval.subject_kind === 'claude.tool') ? (
                <p className="text-caption text-text-2">
                  {tg('approvals.sessionPolicy')}
                </p>
              ) : null}
            </div>
          </details>
        </>
      )}
    </div>
  )
}

/** The original decisions are the allowance list; revocation keeps their audit history.
 * Reading the decision trail (GET /approvals/{id}/decisions) requires org-wide
 * governance:approval:read and is not exposed on the member door. */
export function SessionAllowances({
  sessionRef,
  active,
}: {
  sessionRef?: string
  active: boolean
}) {
  const { activeTenant, can } = useAuth()
  const { t } = useTranslation('governance')
  const client = useQueryClient()
  const query = useQuery({
    queryKey: [
      ...governanceKeys.approvals(activeTenant),
      'session-allowances',
      sessionRef,
    ],
    enabled: active && !!sessionRef && can(APPROVAL_READ),
    refetchInterval: 12_000,
    queryFn: async () => {
      const allowances: ApprovalDTO[] = []
      let cursor: string | undefined
      do {
        const page = await governanceApi.listApprovals({
          status: 'approved',
          cursor,
        })
        for (const approval of page.items) {
          if (
            approval.session_ref !== sessionRef ||
            !approval.session_scope_allowed
          )
            continue
          const decisions = await governanceApi.listDecisions(approval.id)
          if (
            decisions.items.length &&
            decisions.items.every(
              (d) => d.decision === 'approve' && d.scope === 'session',
            )
          )
            allowances.push(approval)
        }
        cursor = page.has_more ? page.cursor : undefined
      } while (cursor)
      return allowances
    },
  })
  const revoke = useMutation({
    mutationFn: (v: { id: string; tenant: string | null }) =>
      governanceApi.cancelApproval(v.id, { tenant: v.tenant }),
    onSuccess: () =>
      client.invalidateQueries({ queryKey: governanceKeys.all(activeTenant) }),
  })
  if (!active || !sessionRef || !can(APPROVAL_READ)) return null
  if (query.isError) return <p role="alert">{t('approvals.allowancesError')}</p>
  if (!query.data?.length) return null
  return (
    <section
      aria-label={t('approvals.allowances')}
      className="my-3 flex flex-col gap-2"
    >
      <h3 className="text-caption font-medium">{t('approvals.allowances')}</h3>
      {query.data.map((approval) => (
        <div key={approval.id} className="flex min-w-0 items-start gap-2">
          <div className="min-w-0 flex-1">
            <ApprovalWhatRuns approval={approval} />
          </div>
          {can('governance:approval:admin') && (
            <Button
              variant="ghost"
              size="sm"
              disabled={revoke.isPending}
              onClick={() =>
                revoke.mutate({ id: approval.id, tenant: activeTenant })
              }
            >
              {t('approvals.revokeAllowance')}
            </Button>
          )}
        </div>
      ))}
      {revoke.isError && <p role="alert">{t('approvals.allowancesError')}</p>}
    </section>
  )
}
