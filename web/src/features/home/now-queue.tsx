// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// NEEDS YOU (console remake 26.10): the first list on Now. The rows are the session rail's
// own classification (components/layout/session-rail-model.ts): a session that went silent
// or that nobody claimed, and a handoff offered to this operator. The sessions are the page
// Now ALREADY holds for its tile and its list — no second sessions read — and the handoffs
// are the rail's own offered-handoffs read. The rail left the sidebar; its "Needs you"
// group lives here, where each row has room for its reason and one action.
//
// PENDING APPROVALS come first (slice 4): a request that waits on a person's decision is
// the most direct "needs you" there is. They are the approval queue's own pending read
// (features/governance/use-pending-approvals.ts) — the top bar's count reads the same
// cache. One is FLAGGED: the first this person may decide, by the queue's own rule
// (approval-queue.tsx `flaggedApprovalId`). Its card says what will run, the rule that
// asked, what it reaches, and offers Approve once (the page's one orange control is its
// verb, New session), decided in one click when the card shows the whole request;
// otherwise it opens the request beside the queue. Deny asks for a reason in the queue's
// own dialog. The card holds that request until this person decides it
// (`useFlaggedRequest`).
// The others are quiet rows that open the queue.
import { Link, useNavigate } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
} from 'react'
import { ArrowRightLeft, Check, Loader2, ShieldCheck } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { CommandKeys } from '@/components/layout/command-keys'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { Button } from '@/components/ui/button'
import { PathText } from '@/components/ui/path-text'
import { Skeleton } from '@/components/ui/skeleton'
import { AccountBadge } from '@/features/agent-tools/account-marks'
import {
  railFolderRefs,
  railGroups,
  type RailRow,
} from '@/components/layout/session-rail-model'
import type { UnifiedSession } from '@/features/sessions/provenance'
import {
  useCanOpenApprovals,
  useOfferedHandoffs,
} from '@/components/layout/use-session-rail'
import { useClock } from '@/features/shared/clock'
import {
  ApprovalRequestCell,
  ApprovalWhatRuns,
  ApprovalWhy,
  FLAG_ARM_MS,
  oneClickApprove,
  useApprovalSession,
} from '@/features/governance/approval-preview'
import { governanceApi, governanceKeys } from '@/features/governance/api'
import { flaggedApprovalId } from '@/features/governance/approval-queue'
import { DenyDialog, useDecision } from '@/features/governance/decision-dialog'
import {
  canDecideOnRequest,
  type ApprovalDTO,
} from '@/features/governance/types'
import { useAuth } from '@/lib/auth/context'
import { useCommandKeys } from '@/lib/keybindings/effective'
import {
  ariaKeys,
  isTypingTarget,
  modalIsOpen,
  navLeader,
  resolveBinding,
} from '@/lib/keybindings/model'
import { KEYBINDINGS } from '@/lib/keybindings/table'
import '@/features/governance/i18n'
import {
  SessionStatusMark,
  useStatusWord,
} from '@/features/sessions/session-status'
import { useFolderNames } from '@/features/sessions/folder-names'
import type { LiveDTO } from '@/features/sessions/types'
import type { RunDTO } from '@/lib/api/sessions/types'
import { ReplyRow } from './reply-row'
import { replyRun } from './reply-target'
import type { TileState } from './view-state'
import './i18n'

function age(row: RailRow, t: TFunction<readonly ['home', 'nav']>): string {
  if (row.minutes < 60)
    return t('nav:shell.rail.minutes', { count: row.minutes })
  if (row.minutes < 60 * 24)
    return t('nav:shell.rail.hours', { count: Math.floor(row.minutes / 60) })
  return t('nav:shell.rail.days', { count: Math.floor(row.minutes / 1440) })
}

function QueueRow({ row, run }: { row: RailRow; run?: RunDTO }) {
  const { t } = useTranslation(['home', 'nav'])
  const [replying, setReplying] = useState(false)
  // The button that opened the field takes the focus back when it closes.
  const replyButton = useRef<HTMLButtonElement>(null)
  const statusWord = useStatusWord()
  const handoff = row.kind === 'handoff'
  const title = handoff
    ? t('nav:shell.rail.handoffFrom', { from: row.from ?? '' })
    : (row.title ?? `${t('nav:shell.rail.session')} ${row.reference}`)
  const meta = handoff
    ? `${t('nav:shell.rail.workItem')} ${row.reference}`
    : row.meta
  return (
    <BoxedListRow role="listitem" flush>
      <div className="flex items-center">
        <Link
          to={row.to as never}
          search={row.search as never}
          data-testid="now-needs-row"
          className="flex min-h-[52px] min-w-0 flex-1 items-center gap-3 px-4 py-2 outline-none transition-colors hover:bg-hover focus-ring"
        >
          <span className="grid size-7 shrink-0 place-items-center rounded-lg bg-warning-soft text-warning">
            {handoff ? (
              <ArrowRightLeft aria-hidden className="size-4" />
            ) : (
              <SessionStatusMark status={row.status} decorative />
            )}
          </span>
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="truncate font-medium text-text">{title}</span>
            {meta ? (
              <span className="truncate text-caption text-text-2">{meta}</span>
            ) : null}
          </span>
          <AccountBadge profileRef={row.profileRef} className="max-w-28" />
          {/* The state as the Sessions list says it: its word and how long ago. */}
          <span
            data-testid="now-needs-row-status"
            data-status={row.status}
            className="shrink-0 text-caption text-text-3 tabular-nums"
          >
            {statusWord(row.status)} {age(row, t)}
          </span>
        </Link>
        {run ? (
          // Beside the row's link, never inside it: a link holds no button.
          <Button
            ref={replyButton}
            type="button"
            size="sm"
            variant="ghost"
            aria-expanded={replying}
            aria-label={t('needs.replyTo', { title })}
            onClick={() => setReplying((open) => !open)}
          >
            {t('needs.reply')}
          </Button>
        ) : null}
      </div>
      {run && replying ? (
        <ReplyRow
          run={run}
          title={title}
          onClose={() => {
            setReplying(false)
            replyButton.current?.focus()
          }}
        />
      ) : null}
    </BoxedListRow>
  )
}

/** The permission that decides a request (governance-view.tsx `canDecide`). */
const APPROVAL_DECIDE = 'governance:approval:admin'

/** The request Estate's card holds, and whether the queue still holds it. */
export interface FlaggedRequest {
  approval?: ApprovalDTO
  /** Decided or expired elsewhere since the card showed it: nothing left to decide. */
  gone: boolean
  /** This person decided it, or had already: the card moves to the next one. */
  settle: (id: string) => void
}

/**
 * THE REQUEST ON THE CARD STAYS ON THE CARD (the queue's own rule, governance-view.tsx).
 * The card takes the first request this person may decide and keeps it until they decide
 * it: a poll or another approver never swaps a different request in under their hand. One
 * decided or expired elsewhere stays and says so; it offers nothing to decide, only Close,
 * and the card moves on when the person closes it. `approvals`
 * is the current answer only; while there is none the card shows nothing.
 */
export function useFlaggedRequest(
  approvals: readonly ApprovalDTO[] | undefined,
): FlaggedRequest {
  const { can, principal, activeTenant } = useAuth()
  const [held, setHeld] = useState<{
    tenant: string | null
    approval: ApprovalDTO
  } | null>(null)
  const [settled, setSettled] = useState<ReadonlySet<string>>(() => new Set())
  const settle = useCallback(
    (id: string) => setSettled((s) => new Set(s).add(id)),
    [],
  )
  // Only an open request is decided. Who may decide it is the engine's answer
  // (`may_decide`, the field the bell and the ask panel read); an engine that sends none
  // leaves it to the role and the separation of duties: the requester cannot decide
  // their own, and a token has no stable user id. Asked of the current answer on every
  // render, so a role, a sign-in or a re-read request that changes takes the card.
  const mayDecide = (a: ApprovalDTO) =>
    !settled.has(a.id) &&
    a.status === 'pending' &&
    (a.may_decide ??
      (can(APPROVAL_DECIDE) &&
        canDecideOnRequest(a.requested_by, principal?.actor, principal?.kind)))
  // A request of another workspace is never this one's. The held request is asked as
  // the current answer has it; one that answer no longer holds, as it was.
  const fresh =
    held && (approvals?.find((a) => a.id === held.approval.id) ?? held.approval)
  const kept =
    held && held.tenant === activeTenant && fresh && mayDecide(fresh)
      ? held.approval
      : null
  if (approvals && !kept) {
    const id = flaggedApprovalId(approvals, mayDecide)
    const next = approvals.find((a) => a.id === id) ?? null
    const have = held && held.tenant === activeTenant ? held.approval.id : null
    if ((next?.id ?? null) !== have)
      setHeld(next ? { tenant: activeTenant, approval: next } : null)
  }
  if (!approvals || !kept) return { gone: false, settle }
  const current = approvals.find((a) => a.id === kept.id)
  return { approval: current ?? kept, gone: !current, settle }
}

/** The flagged request, as a person decides it here. */
function FlaggedCard({
  approval,
  gone,
  onSettled,
}: {
  approval: ApprovalDTO
  gone: boolean
  onSettled: () => void
}) {
  const { t } = useTranslation(['home', 'governance', 'common'])
  const { principal, activeTenant } = useAuth()
  const navigate = useNavigate()
  const session = useApprovalSession(approval)
  const [denyOpen, setDenyOpen] = useState(false)
  // The keys that decide the request in the queue's page, as the person has them: here
  // they act while focus is in this card, and are drawn on its buttons then.
  const approveKeys = ariaKeys(useCommandKeys('approvals.approve'))
  const denyKeys = ariaKeys(useCommandKeys('approvals.deny'))
  // Decided (or refused as no longer pending): the card moves on. A request that needs
  // more than one person stays in the queue as a quiet row, waiting for the others.
  const approve = useDecision(approval.id, 'approve', onSettled)
  // The card is keyed by the request, so a new head of the queue mounts a new card and
  // arms its Approve afresh.
  const armed = useRef(false)
  useEffect(() => {
    const timer = setTimeout(() => {
      armed.current = true
    }, FLAG_ARM_MS)
    return () => clearTimeout(timer)
  }, [])
  // The request itself, beside the queue (as Needs you links it everywhere).
  const requestSearch = { tab: 'approvals', approval: approval.id }
  const onApprove = () => {
    if (!oneClickApprove(approval))
      void navigate({
        to: '/permissions' as never,
        search: requestSearch as never,
      })
    else if (armed.current) approve.mutate({ decision: 'approve' })
  }
  // The card only holds a request this person may decide (`useFlaggedRequest`). One that
  // needs more than one person stays pending after their approval, and the engine refuses
  // their second decision (409): one they already approved, after a reload too, is
  // settled and the card moves on (the request panel's own read, approval-detail.tsx).
  const decisions = useQuery({
    queryKey: governanceKeys.decisions(activeTenant, approval.id),
    queryFn: () => governanceApi.listDecisions(approval.id),
    enabled: approval.required_approvals > 1 && !gone,
  })
  const decidedByMe =
    !!principal?.actor &&
    !!decisions.data?.items.some((d) => d.decider === principal.actor)
  useEffect(() => {
    if (decidedByMe) onSettled()
  }, [decidedByMe, onSettled])
  const onKeyDown = (e: KeyboardEvent<HTMLElement>) => {
    if (gone || decidedByMe) return
    const event = e.nativeEvent
    if (event.defaultPrevented || event.repeat || event.isComposing) return
    if (navLeader.armed() || isTypingTarget(e.target) || modalIsOpen()) return
    // A control that answers letters itself keeps them (a menu's or a list's typeahead).
    if (
      e.target instanceof Element &&
      e.target.closest('[role="combobox"],[role="listbox"],[role="menu"]')
    )
      return
    const command = resolveBinding(KEYBINDINGS, event, { approvalQueue: true })
    if (command === 'approvals.approve') {
      e.preventDefault()
      onApprove()
    } else if (command === 'approvals.deny') {
      e.preventDefault()
      setDenyOpen(true)
    }
  }
  const toolCall = approval.subject_kind?.endsWith('.tool')
  // A request a person raised leads with their own words (the queue's rule,
  // ApprovalRequestCell): the card then names itself by them. With none, it is called a
  // request: an action name made readable ("Db migrate") is still a record's name.
  const words = !toolCall && !!approval.reason
  const head =
    [approval.review?.tool, session.name].filter(Boolean).join(' · ') ||
    (words ? '' : t('governance:preview.requestSummary'))
  const headingId = `now-flagged-${approval.id}`
  return (
    <article
      aria-labelledby={head ? headingId : undefined}
      aria-label={head ? undefined : approval.reason}
      data-testid="now-flagged-request"
      data-trust-chrome=""
      onKeyDown={onKeyDown}
      className="group/approval flex min-w-0 flex-col gap-3 rounded-lg border border-line bg-surface px-4 py-3 text-foreground"
    >
      {head || session.folder ? (
        <div className="flex min-w-0 flex-col gap-0.5">
          {head ? (
            <h3 id={headingId} className="break-words text-heading text-text">
              {head}
            </h3>
          ) : null}
          {session.folder ? (
            <PathText value={session.folder} tone="muted" />
          ) : null}
        </div>
      ) : null}
      <ApprovalWhatRuns approval={approval} />
      {/* The rule that asked and what it reaches: the queue's own two lines. */}
      <ApprovalWhy approval={approval} reaches={session.reaches} />
      {gone ? (
        <p className="text-caption text-text-2">
          {t('governance:decide.notPending')}
        </p>
      ) : null}
      {approval.required_approvals > 1 ? (
        <p className="text-caption text-text-2 tabular-nums">
          {t('governance:approvals.progressOf', {
            approved: approval.approve_count,
            required: approval.required_approvals,
          })}
        </p>
      ) : null}
      <div className="flex flex-wrap items-center gap-2">
        {!gone && !decidedByMe ? (
          <>
            <Button
              variant="secondary"
              disabled={approve.isPending}
              aria-keyshortcuts={approveKeys}
              onClick={onApprove}
            >
              {/* Disabled only while its decision is sent, and it says so. */}
              {approve.isPending ? (
                <Loader2 aria-hidden className="animate-spin" />
              ) : (
                <Check aria-hidden />
              )}
              {approve.isPending
                ? t('governance:approvals.approving')
                : t('governance:approvals.approveOnce')}
              <CommandKeys
                command="approvals.approve"
                className="hidden pointer-fine:group-focus-within/approval:flex"
              />
            </Button>
            <Button
              variant="ghost"
              aria-keyshortcuts={denyKeys}
              onClick={() => setDenyOpen(true)}
            >
              {t('governance:approvals.deny')}
              <CommandKeys
                command="approvals.deny"
                className="hidden pointer-fine:group-focus-within/approval:flex"
              />
            </Button>
          </>
        ) : null}
        {gone ? (
          <Button variant="ghost" onClick={onSettled} offlineOk>
            {t('common:actions.close')}
          </Button>
        ) : null}
        <Button variant="ghost" asChild>
          <Link to={'/permissions' as never} search={requestSearch as never}>
            {t('governance:preview.details')}
          </Link>
        </Button>
      </div>
      <DenyDialog
        open={denyOpen}
        onOpenChange={setDenyOpen}
        approval={approval}
        onDecided={onSettled}
      />
    </article>
  )
}

function ApprovalRow({ approval }: { approval: ApprovalDTO }) {
  const { t } = useTranslation(['home', 'governance'])
  const session = useApprovalSession(approval)
  // One line, as the sketch says it: "<session> wants to run <command>". The kind of tool,
  // the folder and the full review stay on the request itself.
  const command =
    approval.review?.tool === 'Command' ? approval.review.text : undefined
  const wants =
    command && session.name
      ? t('home:overview.wantsToRun', { session: session.name })
      : null
  return (
    <BoxedListRow role="listitem" flush>
      <Link
        to={'/permissions' as never}
        // The request itself opens, beside the queue, as the rail's Needs you links it.
        search={{ tab: 'approvals', approval: approval.id } as never}
        data-testid="now-approval-row"
        className="flex min-h-[52px] min-w-0 items-center gap-3 px-4 py-2 outline-none transition-colors hover:bg-hover focus-ring"
      >
        <span className="grid size-7 shrink-0 place-items-center rounded-lg bg-warning-soft text-warning">
          <ShieldCheck aria-hidden className="size-4" />
        </span>
        <span className="min-w-0 flex-1">
          {wants && command ? (
            <span
              className="block truncate"
              title={`${wants} ${command}`}
              data-slot="now-approval-wants"
            >
              <span className="font-medium text-text">{wants}</span>{' '}
              <code className="font-mono text-caption text-text">
                {command.replace(/\s*\n\s*/g, ' ')}
              </code>
            </span>
          ) : (
            <ApprovalRequestCell
              approval={approval}
              className="w-full max-w-full"
            />
          )}
        </span>
        {/* A count only where more than one person decides, and with its noun. */}
        {approval.required_approvals > 1 ? (
          <span className="shrink-0 text-caption text-text-3 tabular-nums">
            {t('home:overview.approvals', {
              approved: approval.approve_count,
              required: approval.required_approvals,
            })}
          </span>
        ) : null}
      </Link>
    </BoxedListRow>
  )
}

/** What needs a person besides the requests: the sessions that went silent or that
 * nobody claimed, and the handoffs offered to this person. Estate's sentence counts the
 * same rows this list shows. */
export function useNeedsYouRows(
  sessions: LiveDTO[] | undefined,
  sessionsReadable = true,
  runs?: readonly RunDTO[],
  approvals: readonly ApprovalDTO[] = [],
  state: TileState = 'ready',
  approvalsState: TileState = 'ready',
) {
  const now = useClock(true, { everyMs: 60_000 })
  const { readHandoffs, handoffs } = useOfferedHandoffs()
  const canOpenApprovals = useCanOpenApprovals()
  const listedApprovals = new Set(approvals.map((a) => a.id))
  const sources = {
    live: sessionsReadable ? (sessions ?? []) : [],
    handoffs: handoffs.data?.items ?? [],
    runs: runs ?? [],
  }
  const destinations = {
    canOpenApprovals,
    // Keep the live page's sessions, including echoes folded into a run.
    // A listed approval already has its own row; filter before the cap.
    keepNeeds: (row: RailRow, session: UnifiedSession) =>
      (!!session.live || !!session.echoes?.length) &&
      !(row.to === '/permissions' && listedApprovals.has(row.search.approval)),
  }
  // Only the folders of the rows Needs you shows are read: none when it shows none. A name
  // changes a row's words, never whether it is listed or its place under the cap.
  const unnamed = railGroups(sources, now, destinations)
  const folderNames = useFolderNames(railFolderRefs(unnamed, ['needsYou']))
  const group = (
    folderNames.size > 0
      ? railGroups({ ...sources, folderNames }, now, destinations)
      : unnamed
  ).find((g) => g.id === 'needsYou')
  const sessionsState: TileState = sessionsReadable ? state : 'ready'
  const status: 'loading' | 'error' | 'ready' =
    sessionsState === 'unavailable' && (!readHandoffs || handoffs.isError)
      ? 'error'
      : sessionsState === 'loading' ||
          (approvalsState === 'loading' && approvals.length === 0) ||
          (readHandoffs &&
            handoffs.isPending &&
            handoffs.fetchStatus !== 'idle')
        ? 'loading'
        : 'ready'
  // THE COUNT the section header and the Overview strip both print: every row the rail
  // holds (the list shows eight) and every pending approval listed above it.
  const count =
    status === 'ready' &&
    sessionsState === 'ready' &&
    approvalsState === 'ready' &&
    (!readHandoffs || !handoffs.isError)
      ? (group?.total ?? 0) + approvals.length
      : null
  return { rows: group?.rows ?? [], count, status }
}

export type NeedsYou = ReturnType<typeof useNeedsYouRows>

export function NowQueue({
  needs,
  approvals = [],
  approvalsState = 'ready',
  flag,
  runs,
}: {
  /** The rows and their count, read once by Overview (the strip prints the same count). */
  needs: NeedsYou
  /** The pending approvals this principal may read (none when it may not). */
  approvals?: readonly ApprovalDTO[]
  /** The approvals read's own state: a failed read is said, never "nothing waits". */
  approvalsState?: TileState
  /** The request the card holds: Estate's own, which also decides its orange control. */
  flag: FlaggedRequest
  /** The runs Overview holds: a row whose session is one of them can be answered. */
  runs?: readonly RunDTO[]
}) {
  const { t } = useTranslation(['home', 'nav'])
  const { rows, count, status } = needs
  const flagged = flag.approval
  const quiet = approvals.filter((a) => a.id !== flagged?.id)
  const { settle } = flag
  const flaggedId = flagged?.id
  const settleFlagged = useCallback(() => {
    if (flaggedId) settle(flaggedId)
  }, [settle, flaggedId])
  return (
    <section
      aria-labelledby="now-needs-heading"
      data-testid="now-needs"
      data-estate-region="needs"
    >
      <div className="mb-1.5 flex items-baseline gap-2">
        <h2
          id="now-needs-heading"
          className="text-heading font-semibold text-text"
        >
          {t('nav:shell.rail.groups.needsYou')}
        </h2>
        {count !== null ? (
          <span className="text-metadata-s text-text-3 tabular-nums">
            {count}
          </span>
        ) : null}
      </div>
      {approvalsState === 'unavailable' ? (
        <p
          className="border-t border-line py-3 text-caption text-text-2"
          data-testid="now-approvals-error"
        >
          {t('nav:shell.rail.approvalsError')}
        </p>
      ) : null}
      {flagged || quiet.length > 0 ? (
        <div className="flex flex-col gap-2" data-testid="now-approvals">
          {flagged ? (
            <FlaggedCard
              key={flagged.id}
              approval={flagged}
              gone={flag.gone}
              onSettled={settleFlagged}
            />
          ) : null}
          {quiet.length > 0 ? (
            <BoxedList role="list">
              {quiet.map((a) => (
                <ApprovalRow key={a.id} approval={a} />
              ))}
            </BoxedList>
          ) : null}
        </div>
      ) : null}
      {status === 'loading' ? (
        <div className="flex flex-col gap-2 border-t border-line pt-2">
          <Skeleton className="h-10" />
          <Skeleton className="h-10" />
        </div>
      ) : status === 'error' ? (
        <p className="border-t border-line py-3 text-caption text-text-2">
          {t('nav:shell.rail.error')}
        </p>
      ) : rows.length === 0 ? (
        approvals.length > 0 ||
        flagged ||
        approvalsState === 'unavailable' ? null : (
          <p className="border-t border-line py-3 text-caption text-text-2">
            {t('nav:shell.rail.empty.needsYou')}
          </p>
        )
      ) : (
        <BoxedList role="list">
          {rows.map((row) => (
            <QueueRow key={row.key} row={row} run={replyRun(row, runs)} />
          ))}
        </BoxedList>
      )}
    </section>
  )
}
