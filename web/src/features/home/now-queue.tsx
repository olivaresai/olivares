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
// cache. EVERY REQUEST THIS PERSON MAY DECIDE IS OPEN: it says what will run, the rule that
// asked, what it reaches, and carries both answers. Approve once decides in one click when
// the card shows the whole request; otherwise it opens the request beside the queue. Deny
// asks for a reason in the queue's own dialog. More than three requests fold under a count.
//
// ONE OF THEM LEADS, by the queue's own rule (approval-queue.tsx `flaggedApprovalId`): the
// first this person may decide. Its Approve is the page's one orange control, so New session
// turns quiet while it is there (`useDeclareDecision`), and it is the one Alt+A answers while
// the whole request is on screen. The card holds that request until this person decides it
// (`useFlaggedRequest`). A request that waits for somebody else is in the approval queue, not
// here; one this person answered and that waits for others too is a quiet row that opens it.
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
import { BoxedListRow } from '@/components/ui/boxed-list'
import { Button } from '@/components/ui/button'
import { useDeclareDecision } from '@/components/ui/page-actions'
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
  requestWords,
  useApprovalSession,
} from '@/features/governance/approval-preview'
import { governanceApi, governanceKeys } from '@/features/governance/api'
import { flaggedApprovalId } from '@/features/governance/approval-queue'
import { DenyDialog, useDecision } from '@/features/governance/decision-dialog'
import type { ApprovalDTO } from '@/features/governance/types'
import { useDecides } from '@/features/governance/use-pending-approvals'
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
import { HomeBox, HomeRows } from './home-box'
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
          data-needs-stop=""
          className="flex min-h-[52px] min-w-0 flex-1 items-center gap-3 px-4 py-2 outline-none transition-colors hover:bg-hover focus-ring"
        >
          <span className="grid size-7 shrink-0 place-items-center rounded-[8px] bg-warning-soft text-warning">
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

/** The request Estate's card holds, and whether the queue still holds it. */
export interface FlaggedRequest {
  approval?: ApprovalDTO
  /** Decided or expired elsewhere since the card showed it: nothing left to decide. */
  gone: boolean
  /** Whether this person may decide a request: those are the ones that carry the answers. */
  mayDecide: (approval: ApprovalDTO) => boolean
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
  const { activeTenant } = useAuth()
  const decides = useDecides()
  const [held, setHeld] = useState<{
    tenant: string | null
    approval: ApprovalDTO
  } | null>(null)
  const [settled, setSettled] = useState<ReadonlySet<string>>(() => new Set())
  const settle = useCallback(
    (id: string) => setSettled((s) => new Set(s).add(id)),
    [],
  )
  // Only an open request is decided. Asked of the current answer on every render, so a
  // role, a sign-in or a re-read request that changes takes the card.
  const mayDecide = (a: ApprovalDTO) =>
    !settled.has(a.id) && a.status === 'pending' && decides(a)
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
  if (!approvals || !kept) return { gone: false, mayDecide, settle }
  const current = approvals.find((a) => a.id === kept.id)
  return { approval: current ?? kept, gone: !current, mayDecide, settle }
}

/** An open menu has the keys (its letters are typeahead). */
const OPEN_MENU = '[role="menu"][data-state="open"]'

/** One request this person may decide, as they decide it here. */
function RequestCard({
  approval,
  gone = false,
  held = false,
  lead,
  place,
  settle,
}: {
  approval: ApprovalDTO
  /** The held request left the queue: it offers nothing to decide, only Close. */
  gone?: boolean
  /** The request the box holds until this person decides it. */
  held?: boolean
  /** The first request that can be approved: the page's one orange button, and Alt+A. */
  lead: boolean
  /** Its place in the box. A request that moves up arrives under the pointer. */
  place: number
  settle: FlaggedRequest['settle']
}) {
  const { t } = useTranslation(['home', 'governance', 'common'])
  const { can, principal, activeTenant } = useAuth()
  const { id } = approval
  const onSettled = useCallback(() => settle(id), [settle, id])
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
  // The card is keyed by the request, so a new one mounts a new card and arms its Approve
  // afresh; one that moves, because a request above it was decided, arms it again too: a
  // click meant for the request that was there never approves this one.
  const armed = useRef(false)
  useEffect(() => {
    armed.current = false
    const timer = setTimeout(() => {
      armed.current = true
    }, FLAG_ARM_MS)
    return () => clearTimeout(timer)
  }, [place])
  // Decided in one click only when the card shows the whole request and a plain yes answers
  // it: one that offers options, or asks for a secret, is answered on the request itself.
  const oneClick =
    oneClickApprove(approval) &&
    !approval.review?.options?.length &&
    !approval.review?.secret_prompt
  // The request itself, beside the queue (as Needs you links it everywhere).
  const requestSearch = { tab: 'approvals', approval: approval.id }
  const { mutate, isPending } = approve
  const approveNow = useCallback(() => {
    if (armed.current && !isPending) mutate({ decision: 'approve' })
  }, [mutate, isPending])
  const onApprove = () => {
    if (oneClick) approveNow()
    else
      void navigate({
        to: '/permissions' as never,
        search: requestSearch as never,
      })
  }
  // The card only holds a request this person may decide (`useFlaggedRequest`). One that
  // needs more than one person stays pending after their approval, and the engine refuses
  // their second decision (409): one they already approved, after a reload too, is
  // settled and the card moves on (the request panel's own read, approval-detail.tsx).
  const decisions = useQuery({
    queryKey: governanceKeys.decisions(activeTenant, approval.id),
    queryFn: () => governanceApi.listDecisions(approval.id),
    enabled:
      approval.required_approvals > 1 &&
      !gone &&
      can('governance:approval:read'),
  })
  const decidedByMe =
    !!principal?.actor &&
    !!decisions.data?.items.some((d) => d.decider === principal.actor)
  useEffect(() => {
    if (decidedByMe) onSettled()
  }, [decidedByMe, onSettled])
  const leads = lead && !gone && !decidedByMe
  useDeclareDecision(leads)
  // ALT+A ANSWERS THE LEADING REQUEST ONLY WHILE ALL OF IT IS ON SCREEN, as in the
  // conversation (conversation-approval.tsx): a person approves what they can read, never a
  // card half scrolled away, nor past an open dialog or menu.
  const card = useRef<HTMLElement>(null)
  const [inView, setInView] = useState(false)
  useEffect(() => {
    const el = card.current
    if (!leads || !el || typeof IntersectionObserver !== 'function') return
    const observer = new IntersectionObserver(
      ([entry]) => setInView(!!entry && entry.intersectionRatio >= 1),
      { threshold: [0, 1] },
    )
    observer.observe(el)
    return () => observer.disconnect()
  }, [leads])
  const pageKeys = ariaKeys(useCommandKeys('surface.approve'))
  const pageKey = leads && inView && oneClick
  useEffect(() => {
    if (!pageKey) return
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.defaultPrevented || e.isComposing || e.repeat) return
      if (
        resolveBinding(KEYBINDINGS, e, { workSurface: true }) !==
        'surface.approve'
      )
        return
      if (modalIsOpen() || document.querySelector(OPEN_MENU)) return
      // In a field, Option+A types a letter on a Mac: that letter is the person's.
      if (isTypingTarget(e.target) && e.key.toLowerCase() !== 'a') return
      e.preventDefault()
      approveNow()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [pageKey, approveNow])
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
  const words = toolCall ? undefined : requestWords(approval)
  const head =
    [approval.review?.tool, session.name].filter(Boolean).join(' · ') ||
    (words ? '' : t('governance:preview.requestSummary'))
  const headingId = `now-flagged-${approval.id}`
  return (
    <article
      ref={card}
      aria-labelledby={head ? headingId : undefined}
      aria-label={head ? undefined : words}
      data-testid={held ? 'now-flagged-request' : 'now-open-request'}
      data-needs-stop=""
      data-trust-chrome=""
      tabIndex={-1}
      onKeyDown={onKeyDown}
      className="group/approval flex min-w-0 flex-col gap-2.5 border-t border-line px-4 py-3 text-foreground outline-none first:border-t-0 focus-ring"
    >
      {head || session.folder ? (
        <div className="flex min-w-0 flex-col gap-0.5">
          {head ? (
            <h3
              id={headingId}
              className="text-body-l font-semibold break-words text-text"
            >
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
              variant={leads ? 'primary' : 'secondary'}
              disabled={isPending}
              aria-keyshortcuts={
                pageKey && pageKeys
                  ? [pageKeys, approveKeys].filter(Boolean).join(' ')
                  : approveKeys
              }
              onClick={onApprove}
            >
              {/* Disabled only while its decision is sent, and it says so. */}
              {isPending ? (
                <Loader2 aria-hidden className="animate-spin" />
              ) : (
                <Check aria-hidden />
              )}
              {isPending
                ? t('governance:approvals.approving')
                : t('governance:approvals.approveOnce')}
              {pageKey ? (
                <CommandKeys
                  command="surface.approve"
                  className="hidden pointer-fine:flex"
                />
              ) : (
                <CommandKeys
                  command="approvals.approve"
                  className="hidden pointer-fine:group-focus-within/approval:flex"
                />
              )}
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
        data-needs-stop=""
        className="flex min-h-[52px] min-w-0 items-center gap-3 px-4 py-2 outline-none transition-colors hover:bg-hover focus-ring"
      >
        <span className="grid size-7 shrink-0 place-items-center rounded-[8px] bg-warning-soft text-warning">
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

/** What needs this person: the requests they decide, the sessions that went silent or that
 * nobody claimed, and the handoffs offered to them. A request that waits for somebody else
 * stays in the approval queue: here it would ask for what the engine refuses. Estate's
 * sentence counts the same rows this list shows. */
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
  const decides = useDecides()
  const mine = approvals.filter(decides)
  // Every request read, also one of somebody else's: its session does not wait for this
  // person either.
  const listedApprovals = new Set(approvals.map((a) => a.id))
  const sources = {
    live: sessionsReadable ? (sessions ?? []) : [],
    handoffs: handoffs.data?.items ?? [],
    runs: runs ?? [],
  }
  const destinations = {
    canOpenApprovals,
    // Keep the live page's sessions, including echoes folded into a run.
    // A session's row for a request read above adds nothing; filter before the cap.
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
  // holds (the list shows eight) and every request listed above it.
  const count =
    status === 'ready' &&
    sessionsState === 'ready' &&
    approvalsState === 'ready' &&
    (!readHandoffs || !handoffs.isError)
      ? (group?.total ?? 0) + mine.length
      : null
  return { rows: group?.rows ?? [], approvals: mine, count, status }
}

export type NeedsYou = ReturnType<typeof useNeedsYouRows>

/** How many requests the box shows before it folds the others under a count. */
const OPEN_REQUESTS = 3

const STEP: Readonly<Record<string, number>> = {
  ArrowDown: 1,
  j: 1,
  J: 1,
  ArrowUp: -1,
  k: -1,
  K: -1,
}

/** `j`/`k` and the arrows walk what waits, as they walk the approval queue. From the box
 * itself (the shell focuses it for a `j` from the page) the first stop takes the focus. */
function moveStop(e: KeyboardEvent<HTMLDivElement>) {
  const step = STEP[e.key]
  if (!step || e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented) return
  if (navLeader.armed() || isTypingTarget(e.target) || modalIsOpen()) return
  const stops = Array.from(
    e.currentTarget.querySelectorAll<HTMLElement>('[data-needs-stop]'),
  )
  if (stops.length === 0) return
  e.preventDefault()
  const at = stops.findIndex((stop) => stop.contains(document.activeElement))
  stops[
    at < 0 ? 0 : Math.min(Math.max(at + step, 0), stops.length - 1)
  ]!.focus()
}

export function NowQueue({
  needs,
  approvalsState = 'ready',
  flag,
  runs,
}: {
  /** The rows and their count, read once by Overview (its sentence says the same count). */
  needs: NeedsYou
  /** The approvals read's own state: a failed read is said, never "nothing waits". */
  approvalsState?: TileState
  /** The request the box holds, and which others this person may decide. */
  flag: FlaggedRequest
  /** The runs Overview holds: a row whose session is one of them can be answered. */
  runs?: readonly RunDTO[]
}) {
  const { t } = useTranslation(['home', 'nav'])
  const { rows, approvals, count, status } = needs
  const { approval: held, gone, mayDecide, settle } = flag
  const [all, setAll] = useState(false)
  // The held request, then every other this person decides, then the ones they answered that
  // wait for somebody else too.
  const others = approvals.filter((a) => a.id !== held?.id)
  const requests = [
    ...(held ? [{ approval: held, open: true }] : []),
    ...others.filter(mayDecide).map((approval) => ({ approval, open: true })),
    ...others
      .filter((a) => !mayDecide(a))
      .map((approval) => ({ approval, open: false })),
  ]
  const shown = all ? requests : requests.slice(0, OPEN_REQUESTS)
  const folded = requests.length - shown.length
  const open = shown.filter((r) => r.open)
  const quiet = shown.filter((r) => !r.open)
  // The one that leads: the first that can be approved. A held request that left the queue
  // has nothing to approve, and it does not take the lead from the next one.
  const leadId = open.find((r) => !(gone && r.approval.id === held?.id))
    ?.approval.id
  const waits = requests.length > 0 || rows.length > 0
  return (
    <HomeBox
      headingId="now-needs-heading"
      title={t('nav:shell.rail.groups.needsYou')}
      count={
        count !== null ? (
          <span className="text-metadata-s text-text-3 tabular-nums">
            {count}
          </span>
        ) : null
      }
      tone={waits ? 'warn' : undefined}
      data-testid="now-needs"
      data-estate-region="needs"
    >
      <div
        role="group"
        aria-labelledby="now-needs-heading"
        data-list-keys=""
        tabIndex={-1}
        onKeyDown={moveStop}
        className="outline-none"
      >
        {approvalsState === 'unavailable' ? (
          <p
            className="border-t border-line px-4 py-3 text-caption text-text-2"
            data-testid="now-approvals-error"
          >
            {t('nav:shell.rail.approvalsError')}
          </p>
        ) : null}
        {requests.length > 0 ? (
          <div data-testid="now-approvals">
            {open.map(({ approval }, place) => (
              <RequestCard
                key={approval.id}
                approval={approval}
                held={approval.id === held?.id}
                gone={gone && approval.id === held?.id}
                lead={approval.id === leadId}
                place={place}
                settle={settle}
              />
            ))}
            {quiet.length > 0 ? (
              <HomeRows
                role="list"
                className={open.length > 0 ? 'border-t border-line' : undefined}
              >
                {quiet.map(({ approval }) => (
                  <ApprovalRow key={approval.id} approval={approval} />
                ))}
              </HomeRows>
            ) : null}
            {requests.length > OPEN_REQUESTS ? (
              <div className="border-t border-line px-2 py-1">
                <Button
                  variant="ghost"
                  size="sm"
                  aria-expanded={all}
                  onClick={() => setAll((shownAll) => !shownAll)}
                  offlineOk
                >
                  {all ? t('needs.fewer') : t('needs.more', { count: folded })}
                </Button>
              </div>
            ) : null}
          </div>
        ) : null}
        {status === 'loading' ? (
          <div className="flex flex-col gap-2 border-t border-line px-4 py-3">
            <Skeleton className="h-10" />
            <Skeleton className="h-10" />
          </div>
        ) : status === 'error' ? (
          <p className="border-t border-line px-4 py-3 text-caption text-text-2">
            {t('nav:shell.rail.error')}
          </p>
        ) : rows.length === 0 ? (
          waits || approvalsState === 'unavailable' ? null : (
            <p className="px-4 pb-4 text-body text-text-2">
              {t('nav:shell.rail.empty.needsYou')}
            </p>
          )
        ) : (
          <HomeRows
            role="list"
            className={requests.length > 0 ? 'border-t border-line' : undefined}
          >
            {rows.map((row) => (
              <QueueRow key={row.key} row={row} run={replyRun(row, runs)} />
            ))}
          </HomeRows>
        )}
      </div>
    </HomeBox>
  )
}
