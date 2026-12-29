// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { PanelSlot } from '@/components/ui/trust-chrome'
import { useQuery } from '@tanstack/react-query'
import { ListChecks, Plus, RefreshCw, ShieldCheck } from 'lucide-react'
import { useNavigate } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { useTabParam } from '@/lib/hooks/use-tab-param'
import { useUrlState } from '@/lib/hooks/use-url-state'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { CountBadge } from '@/components/ui/count-badge'
import { EmptyState } from '@/components/ui/empty-state'
import { ForbiddenState } from '@/components/ui/error-state'
import { Input } from '@/components/ui/input'
import { PageHeader } from '@/components/ui/page-header'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Segmented } from '@/components/ui/segmented'
import { Skeleton } from '@/components/ui/skeleton'
import {
  TabLabel,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from '@/components/ui/tabs'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { RecordingNoticeSlot } from '@/features/recording-notice-slot'
import { EVER, governanceApi, governanceKeys } from './api'
import { APPROVAL_QUEUE_REGION, ApprovalDetailPanel } from './approval-detail'
import {
  ApprovalQueue,
  flaggedApprovalId,
  flaggedFirst,
  WHOLE_REQUESTS,
} from './approval-queue'
import { DecidedToday } from './decided-today'
import { PANEL_EXTENSIONS } from '@/features/extensions'
import { EditionNote } from '@/components/ui/edition-note'
import { useOfferedPanels } from '@/features/panels'
import { NewRequestDialog } from './new-request-dialog'
import { PoliciesView } from './policies-view'
import { RulesThatAsk } from './rules-that-ask'
import './i18n'
import { APPROVAL_STATUSES } from './types'
import { useDecides, useMemberApprovals } from './use-pending-approvals'
import type { ApprovalDTO, SweepReport } from './types'
import { PageSecondaryActions } from '@/components/ui/page-actions'

type TabKey = string

const TAB_KEYS: readonly TabKey[] = ['approvals', 'policies']

/** Sections that left this page for one of their own (Rules keeps one job per page): an
 *  old `?tab=` link to one lands on the page that holds it now. Shared vaults are under
 *  the personal vault, outside Community only. */
const MOVED: Readonly<Record<string, string>> = {
  identities: '/identities',
  'agent-risk': '/agent-risk',
  vaults: '/vault',
}

// The HITL approval queue polls on a 12s interval — there is NO SSE; all freshness is
// poll-based, and status is computed at read (so an expired item surfaces before a
// sweep persists it). See spec liveData.
const APPROVALS_POLL_MS = 12_000

/**
 * GovernanceView (registry id 'permissions') is the control-plane governance surface:
 * the human-in-the-loop APPROVAL QUEUE (default, richest), RBAC/ABAC policy, and the
 * identities / agent↔NHI bindings behind every action. The web is a thin client — it
 * renders the engine's DTOs and dispatches privileged, audited, confirmed operations;
 * it never reimplements authorization (the backend is the authority, every action is
 * mirrored by can() purely to hide/disable, and self-audited server-side).
 */
export default function GovernanceView() {
  const { t } = useTranslation(['governance', 'common'])
  const { can, isSuperadmin } = useAuth()
  // A person of role `member` has the queue alone here: no policies, no other panel.
  const member = useMemberApprovals()
  const canReadApprovals = can('governance:approval:read') || member
  const panels = useOfferedPanels(PANEL_EXTENSIONS.governanceTabs ?? [])
  //the AgentCore Cedar export is NOT a tab here. It has its own route
  // (registry.tsx, id `agentcoreExport`) because governance:agentcore-export:admin
  // is independently grantable (governance.go:397), and behind this identity-gated
  // view an operator holding only that delegated permission could not reach it —
  // the same reasoning that gave routine policies their own route.

  // `?tab=` names the section (the sidebar's Approvals entry and Now link to
  // `?tab=approvals`). Approvals is first only where this principal may read it, so
  // anything else falls back to the first section on offer.
  const [tab, setTab] = useTabParam([
    ...(canReadApprovals ? ['approvals'] : []),
    ...(member
      ? []
      : [
          ...TAB_KEYS.filter((k) => k !== 'approvals'),
          ...panels.map((p) => p.id),
        ]),
  ])
  const [{ tab: asked }] = useUrlState(['tab'])
  const navigate = useNavigate()
  const movedTo = asked ? MOVED[asked] : undefined
  useEffect(() => {
    if (movedTo) void navigate({ to: movedTo, replace: true })
  }, [movedTo, navigate])

  return (
    <div className="flex flex-col gap-5 pb-10">
      {/* The page says where the person is: the queue is Rules' Approvals. */}
      <PageHeader
        title={tab === 'approvals' ? t('tabs.approvals') : t('title')}
        // One sentence says what the page holds: on Approvals the queue's own, which is
        // the page there (the Rules sentence above it said the same thing twice).
        description={
          tab === 'approvals' ? t('approvals.caption') : t('subtitle')
        }
        icon={ShieldCheck}
      />

      <RecordingNoticeSlot namespace="governance" />
      {can('governance:breakglass:read') &&
        !panels.some((panel) => panel.id === 'break-glass') && (
          <EditionNote
            refusal={{ edition: 'business', message: '' }}
            capabilityLabel={t('tabs.breakGlass')}
            canAddLicense={isSuperadmin}
            whole
          />
        )}

      {/* The queue is a page of its own, not a tab: no tab list, no tab panel.
          The tab is 'approvals' only where the person may read the queue. */}
      {tab === 'approvals' ? (
        <ApprovalsTab />
      ) : panels.length === 0 ? (
        // The page's one job is its policies; a tab strip appears only when an edition
        // adds panels of its own here.
        <PoliciesView />
      ) : (
        <Tabs value={tab} onValueChange={setTab}>
          <TabsList max={7}>
            <TabsTrigger value="policies">{t('tabs.policies')}</TabsTrigger>
            {panels.map((p) => (
              <TabsTrigger key={p.id} value={p.id}>
                <TabLabel term={p.term}>{p.label()}</TabLabel>
              </TabsTrigger>
            ))}
          </TabsList>

          <TabsContent value="policies">
            <PoliciesView />
          </TabsContent>

          {panels.map((p) => (
            <TabsContent key={p.id} value={p.id}>
              <PanelSlot>
                <p.Component />
              </PanelSlot>
            </TabsContent>
          ))}
        </Tabs>
      )}
    </div>
  )
}

/** The text a search matches in a request: what runs, why, and who asks. */
function searchText(a: ApprovalDTO): string {
  return [
    a.review?.tool,
    a.review?.text,
    a.reason,
    a.action,
    a.subject_ref,
    a.requested_by,
    a.launched_by,
  ]
    .filter(Boolean)
    .join(' ')
    .toLowerCase()
}

/** The request shown above the list is where the person looks next, wherever they asked for
 * it from. */
function bringIntoView(el: HTMLElement | null) {
  el?.scrollIntoView?.({ block: 'nearest' })
}

/** A list's name and how many it holds, with a `+` when the engine holds more than the page
 * it gave. No count until it is read. */
function CountedLabel({
  label,
  list,
  attention,
}: {
  label: string
  list: Awaited<ReturnType<typeof governanceApi.listApprovals>> | undefined
  attention?: boolean
}) {
  return (
    <span className="inline-flex items-center gap-1.5">
      {label}{' '}
      {list ? (
        <CountBadge
          count={list.has_more ? `${list.items.length}+` : list.items.length}
          attention={attention}
        />
      ) : null}
    </span>
  )
}

function ApprovalsTab() {
  const { t } = useTranslation(['governance', 'common'])
  const { activeTenant, can } = useAuth()
  const decides = useDecides()
  const member = useMemberApprovals()
  const canRead = can('governance:approval:read') || member
  const canDecide = can('governance:approval:admin')
  const canWrite = can('governance:approval:write')
  const [statusFilter, setStatusFilter] = useState<string>('pending')
  const [search, setSearch] = useState('')
  // ?approval=<id> opens that request: the notification bell and Estate's Needs you link
  // a waiting request here, one click from there to the decision.
  // `?approval=` is the request on screen, so a link, a reload and Back all show it. The
  // default (first row) is not written: a pristine queue keeps a clean address.
  const [{ approval: linked }, patchUrl] = useUrlState(['approval'])
  const [pinned, setPinned] = useState<string | null>(null)
  // The address leads: when it names another request (or none, after Back), the pin follows.
  const [seenLinked, setSeenLinked] = useState(linked)
  if (linked !== seenLinked) {
    setSeenLinked(linked)
    setPinned(linked ?? null)
  }
  const picked = linked ?? pinned
  const [kept, setKept] = useState<{
    approval: ApprovalDTO
    at: number
  } | null>(null)
  const [confirmSweep, setConfirmSweep] = useState(false)
  const [newOpen, setNewOpen] = useState(false)

  const waitingParams = { status: 'pending' }
  const waiting = useQuery({
    queryKey: governanceKeys.approvals(activeTenant, waitingParams),
    queryFn: () => governanceApi.listApprovals(waitingParams),
    enabled: canRead,
    // Poll the live queue (no SSE) while its page is open.
    refetchInterval: APPROVALS_POLL_MS,
  })
  // What was decided, newest first, each with who decided it. Read once for its count and
  // again after a decision made here; the day's part is polled beside the list.
  const decided = useQuery({
    queryKey: governanceKeys.decidedSince(activeTenant, EVER),
    queryFn: () => governanceApi.listDecidedApprovals(EVER),
    enabled: canRead,
    staleTime: 60_000,
  })
  const view = statusFilter === 'pending' ? 'waiting' : 'decided'
  const oneStatus = view === 'decided' && statusFilter !== '__all__'
  const chosenParams = { status: statusFilter }
  const chosen = useQuery({
    queryKey: governanceKeys.approvals(activeTenant, chosenParams),
    queryFn: () => governanceApi.listApprovals(chosenParams),
    enabled: canRead && oneStatus,
    refetchInterval: APPROVALS_POLL_MS,
  })
  const approvals = view === 'waiting' ? waiting : oneStatus ? chosen : decided

  const sweep = usePrivilegedMutation<{ tenant: string | null }, SweepReport>({
    stepUpAction: 'policies',
    mutationFn: ({ tenant }) => governanceApi.sweepApprovals({ tenant }),
    invalidateKeys: () => [governanceKeys.approvals(activeTenant)],
    // Surface the sweepReport counts in the success toast (it is a single report,
    // not a list); flag if more pending requests remain unscanned (re-run).
    successMessage: (r) =>
      `${t('sweep.done')} — ${t('sweep.result', {
        scanned: r.scanned,
        escalated: r.escalated,
        expired: r.expired,
      })}${r.more ? ` ${t('sweep.more')}` : ''}`,
    onDone: () => setConfirmSweep(false),
  })

  const query = search.trim().toLowerCase()
  const items = (approvals.data?.items ?? []).filter(
    (a) => !query || searchText(a).includes(query),
  )
  // The engine answers who may decide each request (`may_decide`), and the flag reads it
  // by the rule the open request's buttons use (useMayDecide): it never points at a
  // request the engine refuses this person, nor passes one it offers them.
  const flaggedId = flaggedApprovalId(items, decides)
  // THE REQUEST ON SCREEN STAYS ON SCREEN. The first one shown is the flagged one (or the
  // first row), and from then on the panel shows what the person picked: a decision, a
  // poll or another approver never swaps a different request in under their hand, where
  // a click or `A` would decide what they have not read. A request the list no longer
  // holds (decided, expired, or linked from elsewhere) is read by its id.
  const defaultId = flaggedId ?? items[0]?.id
  if (picked === null && defaultId) setPinned(defaultId)
  const shownId = picked ?? defaultId
  const ordered = flaggedFirst(items, flaggedId)
  const at = ordered.findIndex((a) => a.id === shownId)
  const listed = at < 0 ? undefined : ordered[at]
  // Where it was in the list, and as what: decided, it stays in its place until the person
  // moves on. One this list never held (a link) is shown above it.
  if (listed && (listed !== kept?.approval || at !== kept.at))
    setKept({ approval: listed, at })
  const was = !listed && kept?.approval.id === shownId ? kept : undefined
  const requests = was
    ? ordered.toSpliced(Math.min(was.at, ordered.length), 0, was.approval)
    : ordered
  const elsewhere = !listed && !was ? shownId : undefined

  // A request asked for by address (the bell, a link) may be far down the list: it is
  // brought into view once. One picked here is where the person already is.
  const region = useRef<HTMLDivElement>(null)
  const broughtIn = useRef<string>(undefined)
  const inList = !!listed
  useEffect(() => {
    if (!linked || !inList || broughtIn.current === linked) return
    broughtIn.current = linked
    region.current
      ?.querySelector('[data-approval-row][aria-current="true"]')
      ?.scrollIntoView?.({ block: 'nearest' })
  }, [linked, inList])

  if (!canRead) return <ForbiddenState />

  function select(id: string, place = true) {
    setPinned(id)
    broughtIn.current = id
    // A place, not a filter: Back returns to the request read before this one. The
    // keyboard moving from one open request to the next writes no step of its own.
    patchUrl({ approval: id }, { history: place ? 'push' : 'replace' })
  }
  /** Another list, by its status or by a search, starts from its own first request. */
  function startOver() {
    setPinned(null)
    setKept(null)
    if (linked) patchUrl({ approval: undefined })
  }
  function filterBy(status: string) {
    setStatusFilter(status)
    startOver()
  }

  const emptyNode = query ? (
    <EmptyState
      quiet
      title={t('approvals.noMatch')}
      description={t('approvals.noMatchHint')}
    />
  ) : view === 'waiting' ? (
    // ⛔ AN EMPTY QUEUE IS NOT A TASK. Nothing is owed here and nothing is
    // wrong: the reader is told so in one line, with no icon panel and no
    // manufactured button. `quiet` makes the second one impossible.
    <EmptyState
      quiet
      title={t('approvals.emptyPending')}
      description={t('approvals.emptyPendingHint')}
    />
  ) : (
    <EmptyState
      icon={<ListChecks />}
      title={t('approvals.empty')}
      description={t('approvals.emptyHint')}
    />
  )

  const newRequest = (
    <Button variant="secondary" size="sm" onClick={() => setNewOpen(true)}>
      <Plus />
      {t('approvals.newRequest')}
    </Button>
  )

  return (
    <div className="flex flex-col gap-3">
      {/* NO HEADER PRIMARY ( V3): the verbs of this place are Approve (A) and Deny (D)
          on the selected request. New request is a secondary control whether or not a
          request waits for this person. */}
      {(canDecide || canWrite) && (
        <PageSecondaryActions>
          {canWrite ? newRequest : null}
          {canDecide && (
            <Button
              variant="secondary"
              size="sm"
              onClick={() => setConfirmSweep(true)}
            >
              <RefreshCw />
              {t('approvals.runSweep')}
            </Button>
          )}
        </PageSecondaryActions>
      )}

      <div className="flex flex-wrap items-center gap-2">
        <Segmented
          aria-label={t('approvals.view')}
          value={view}
          onValueChange={(next) =>
            filterBy(next === 'waiting' ? 'pending' : '__all__')
          }
          options={[
            {
              value: 'waiting',
              label: (
                <CountedLabel
                  label={t('approvals.waiting')}
                  list={waiting.data}
                  attention
                />
              ),
            },
            {
              value: 'decided',
              label: (
                <CountedLabel
                  label={t('approvals.decided')}
                  list={decided.data}
                />
              ),
            },
          ]}
        />
        <Input
          type="search"
          className="w-64"
          value={search}
          onChange={(e) => {
            setSearch(e.target.value)
            startOver()
          }}
          placeholder={t('approvals.search')}
          aria-label={t('approvals.search')}
        />
        <Select value={statusFilter} onValueChange={filterBy}>
          <SelectTrigger
            className="w-40"
            aria-label={t('approvals.filterStatus')}
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="__all__">{t('approvals.statusAll')}</SelectItem>
            {APPROVAL_STATUSES.map((s) => (
              <SelectItem key={s} value={s}>
                {t(`status.${s}`, { defaultValue: s })}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      {/* The list, and beside it on a wide screen what was decided today and the rules that
          ask. Narrower, they follow it. */}
      <div className="grid min-w-0 gap-4 xl:grid-cols-[minmax(0,1fr)_22rem] xl:items-start">
        <div
          ref={region}
          className="flex min-w-0 flex-col gap-3"
          {...{ [APPROVAL_QUEUE_REGION]: '' }}
        >
          {approvals.isLoading ? (
            Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} className="h-20 w-full" />
            ))
          ) : approvals.error ? (
            <QueryErrorState
              error={approvals.error}
              retry={() => approvals.refetch()}
            />
          ) : (
            <>
              {elsewhere ? (
                <Card key={elsewhere} ref={bringIntoView}>
                  <ApprovalDetailPanel approvalId={elsewhere} />
                </Card>
              ) : null}
              {requests.length > 0 ? (
                <ApprovalQueue
                  items={requests}
                  flaggedId={flaggedId}
                  selectedId={shownId}
                  whole={
                    view === 'waiting' && requests.length <= WHOLE_REQUESTS
                  }
                  label={
                    view === 'decided' ? t('approvals.decided') : undefined
                  }
                  onSelect={select}
                >
                  {(a, lead) => (
                    <ApprovalDetailPanel
                      approvalId={a.id}
                      approval={a}
                      lead={lead}
                    />
                  )}
                </ApprovalQueue>
              ) : null}
              {items.length === 0 ? emptyNode : null}
              {approvals.data?.has_more ? (
                <p className="text-caption text-text-2">
                  {t(
                    view === 'waiting'
                      ? 'approvals.moreWaiting'
                      : 'approvals.moreDecided',
                    { shown: approvals.data.items.length },
                  )}
                </p>
              ) : null}
            </>
          )}
        </div>
        <div className="flex min-w-0 flex-col gap-4">
          <DecidedToday
            pollMs={APPROVALS_POLL_MS}
            selectedId={shownId}
            onSelect={select}
          />
          <RulesThatAsk />
        </div>
      </div>

      {confirmSweep && (
        <ConfirmDialog
          open={confirmSweep}
          onOpenChange={setConfirmSweep}
          title={t('sweep.title')}
          description={t('sweep.body')}
          confirmLabel={t('sweep.confirm')}
          pending={sweep.isPending}
          onConfirm={() => sweep.mutate({ tenant: activeTenant })}
        />
      )}

      <NewRequestDialog open={newOpen} onOpenChange={setNewOpen} />
    </div>
  )
}
