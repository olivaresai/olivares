// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// OVERVIEW (`/now`): the page a person opens first. Its first line greets them and says the day
// in one sentence (day-sentence.tsx); under it, one grid of twelve columns with one kind of box
// (home-box.tsx).
//
// Seven columns are the work, in this order: what needs the person, decided here; what is at
// work now; what finished today, with its pull request; the recent sessions; and the signed
// record. Five are what stands around it: what other folders add (the month, in Usage), the day
// against its budget, the person's own accounts and their limits, what protects this server, and
// the organization's figures. The license is last while there is nothing to do about it, and
// first when it is missing, not valid or about to expire. A person who was given folders meets
// them right after the greeting. A side with nothing to say leaves its room to the other.
//
// The last-hour lanes are Usage › Timeline; the composer on Sessions starts a session.
// Every figure is a read this page makes for its own regions: the runs Olivares operates
// and the live sessions it observes (one page each) and the pending requests. A read the
// role may not make is not made, and a source with no answer leaves its part out.
import { lazy, Suspense, useMemo, useState } from 'react'
import { LayoutDashboard } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { EmptyState } from '@/components/ui/empty-state'
import { IntelPage } from '@/features/_intel'
import { NewSessionButton } from '@/features/first-hour/new-session-button'
import { currentAnswer } from '@/features/shared/current-answer'
import { usePendingApprovals } from '@/features/governance/use-pending-approvals'
import { useViewAccess } from '@/features/navigation/authorization'
import { viewById } from '@/features/navigation/model'
import {
  decodeSessionAddress,
  SESSION_PARAM,
} from '@/features/sessions/session-address'
import { inSection } from '@/features/sessions/session-groups'
import { useUsagePath } from '@/features/sessions/session-meter'
import '@/features/sessions/i18n'
import { useUrlStateNotice } from '@/features/shared'
import { EDITION_SLOTS, type DailyBudgetFigure } from '@/features/edition-slots'
import { useAuth } from '@/lib/auth/context'
import { useValidatedUrlState } from '@/lib/hooks/use-url-state'
import { useModuleEnabled } from '@/stores/modules'
import { dayCost, failedToday, finishedToday } from './now-sessions'
import { AdminFigures } from './admin-figures'
import { NowQueue, useFlaggedRequest, useNeedsYouRows } from './now-queue'
import { AccountLimits } from './account-limits'
import { DayBudget } from './day-budget'
import { DaySentence } from './day-sentence'
import { LicenseBox, useLicenseAttention } from './license-box'
import { OVERVIEW_BOXES } from './overview-figures'
import { Protection } from './protection'
import { RecentWork } from './recent-work'
import { RunningTiles } from './running-tiles'
import { SignedRecord } from './signed-record'
import { useBlocksToday } from './use-blocks-today'
import { useSessionPulls } from './use-session-pulls'
import { tileState } from './view-state'
import { useRecentSessions } from './use-recent-sessions'
import { YourAccounts } from './your-accounts'
import { YourFolders } from './your-folders'
import './i18n'

// The sheet carries the whole conversation renderer: loaded on the first open, not with
// every visit to Overview.
const SessionSheet = lazy(() =>
  import('@/features/sessions/session-sheet').then((m) => ({
    default: m.SessionSheet,
  })),
)

// The cost against the daily budget is FinOps's (Business): the edition fills the slot, and
// a console without it has no figure.
const useDailyBudget: () => DailyBudgetFigure | null =
  EDITION_SLOTS.dailyBudget?.useFigure ?? (() => null)

export function HomeView() {
  const { t } = useTranslation(['home', 'nav', 'sessions'])
  // THE SESSION OPEN OVER OVERVIEW: a place, so opening one is a history entry
  // and Back closes it; closing replaces it, so Back does not reopen it. The address is
  // untrusted: one that names no session is cleared and said, as on Sessions.
  const [sheet, setSheet, sheetIssues] = useValidatedUrlState(
    [SESSION_PARAM],
    decodeSessionAddress,
    { history: 'push' },
  )
  useUrlStateNotice(sheetIssues)
  const openSession = (address: string) =>
    setSheet({ [SESSION_PARAM]: address })
  // Mounted from the first open on, so it can slide out when it closes.
  const [sheetUsed, setSheetUsed] = useState(false)
  if (sheet.address && !sheetUsed) setSheetUsed(true)

  // --- the reads (only the permitted ones run) --------------------------------
  const {
    canSessions,
    canRuns,
    sessionsQ,
    runsQ,
    liveAnswer,
    runsAnswer,
    recentSessions,
    now,
    floor,
  } = useRecentSessions()
  // Pending requests for Needs you: the approval queue's own read (shared cache).
  const pendingApprovals = usePendingApprovals()
  const { navigable } = useViewAccess()
  const { can, principal } = useAuth()
  // The greeting names the person by their display name, never an address; an account
  // without one is greeted without a name.
  const name = principal?.display_name?.trim() ?? ''
  const hour = new Date(now).getHours()
  const part =
    hour >= 5 && hour < 12
      ? 'Morning'
      : hour >= 12 && hour < 18
        ? 'Afternoon'
        : 'Evening'
  const greeting = name
    ? t(`overview.greeting${part}`, { name })
    : t(`overview.greeting${part}Alone`)
  // THE FOLDERS OF A PERSON WHO IS GIVEN THEM. Whoever registers folders manages
  // them in Files and keeps this page as it is; a person who starts sessions in
  // folders given to them meets those folders first.
  const showFolders =
    can('sessions:run:write') &&
    can('sessions:workspace:read') &&
    !can('sessions:workspace:admin')
  // A person's own provider accounts, on an engine that makes them (the
  // permission exists only there): every person signs in their own, whoever else
  // they are, so whoever may also add accounts meets them too.
  const showAccounts = can('sessions:own-account:write')

  // Each session once: a working one is an At work row (the sentence's own count), every
  // other one, idle or waiting for a person included, a Recent row.
  const liveSessions = useMemo(
    () => (recentSessions ?? []).filter((s) => inSection(s, 'active')),
    [recentSessions],
  )
  const settledSessions = useMemo(
    () => recentSessions?.filter((s) => !inSection(s, 'active')),
    [recentSessions],
  )
  // What ended today is its own list; every other settled session stays in Recent.
  const finished = useMemo(
    () => finishedToday(settledSessions ?? [], now),
    [settledSessions, now],
  )
  const earlier = useMemo(
    () => settledSessions?.filter((s) => !finished.includes(s)),
    [settledSessions, finished],
  )
  const pulls = useSessionPulls(finished.length > 0)
  const readsSessions = canRuns || canSessions
  const recentState = tileState(canRuns ? runsQ : sessionsQ)
  // Recent steps aside only when it has answered and every session is live or finished
  // today; the lists above then carry the way to every session.
  const showRecent = !(
    recentState === 'ready' &&
    liveSessions.length + finished.length > 0 &&
    earlier?.length === 0
  )

  // The current answer only: a page whose refetch failed keeps its old rows on the query,
  // and a request that may have been decided since must not keep its Approve.
  const approvals = currentAnswer(
    pendingApprovals.permitted,
    pendingApprovals.query,
  )
  const flag = useFlaggedRequest(approvals?.items)
  // Needs you, read once: the sentence's count and the box's are this one count.
  const needs = useNeedsYouRows(
    liveAnswer?.items,
    canSessions,
    runsAnswer?.items,
    approvals?.items,
    tileState(sessionsQ),
    pendingApprovals.permitted ? tileState(pendingApprovals.query) : 'ready',
  )

  // THE DAY (day-sentence.tsx): without the run half what works, failed and cost is not known,
  // a page cut short leaves today's failures and cost out, and the cost is what today's sessions
  // reported.
  // ponytail: the working count is the recent run page's (30 runs), so past 30 sessions working
  // at once it is a floor; read the Sessions page's working set when a fleet reaches it.
  const exact = !!runsAnswer && !floor(0)
  const today = recentSessions && exact ? dayCost(recentSessions, now) : null
  // WHERE MONEY IS TOLD: only where the Usage place opens for the person, the one
  // question every Sessions surface asks. The sentence and every session row read it.
  const usagePath = useUsagePath()
  // Each fact opens the page it comes from, where the person may.
  const openable = (id: string) => {
    const view = viewById(id)
    return view && navigable(view) ? view.path : undefined
  }
  const dailyBudget = useDailyBudget()
  const blocks = useBlocksToday(now)
  const licenseFirst = useLicenseAttention()
  // The boxes other folders add: each for a person its page opens for, where its module runs.
  const on = useModuleEnabled()
  const boxes = OVERVIEW_BOXES.filter(
    (box) => can(box.permission) && on(box.permission) && openable(box.id),
  )

  if (!readsSessions && !pendingApprovals.permitted && !showFolders) {
    return (
      <IntelPage
        icon={LayoutDashboard}
        title={t('nav:places.now')}
        className="gap-0"
      >
        <EmptyState
          title={t('empty.title')}
          description={t('empty.description')}
        />
      </IntelPage>
    )
  }

  return (
    <IntelPage
      // The bar names the place, as on every page: the page's one h1 is «Overview», which
      // the shell paints in its bar. The content then greets the person and says in one
      // sentence what it holds; the header offers the page's one verb.
      title={t('nav:places.now')}
      primaryAction={
        can('sessions:run:write') ? <NewSessionButton /> : undefined
      }
      className="gap-0"
    >
      <div className="flex max-w-6xl flex-col gap-4">
        {/* A line of the page, not a heading: the page's h1 is the place, its sections h2. */}
        <div data-slot="home-greeting" className="mb-2 flex flex-col gap-1">
          <p className="font-display text-title text-text">{greeting}</p>
          <DaySentence
            waiting={
              canSessions || pendingApprovals.permitted ? needs.count : null
            }
            working={runsAnswer ? liveSessions.length : null}
            costMicroUsd={usagePath ? (today?.costMicroUsd ?? null) : null}
            failed={
              recentSessions && exact ? failedToday(recentSessions, now) : null
            }
            refused={blocks}
            links={{
              sessions: openable('sessions'),
              usage: usagePath ?? undefined,
              audit: openable('audit'),
            }}
          />
        </div>
        {showFolders ? <YourFolders /> : null}
        {licenseFirst ? <LicenseBox /> : null}
        <div className="grid gap-4 lg:grid-cols-12 lg:items-start">
          <div className="flex min-w-0 flex-col gap-4 lg:col-span-7 lg:has-[+aside:empty]:col-span-12">
            {canSessions || pendingApprovals.permitted ? (
              <NowQueue
                needs={needs}
                runs={runsAnswer?.items}
                flag={flag}
                approvalsState={
                  pendingApprovals.permitted
                    ? tileState(pendingApprovals.query)
                    : 'ready'
                }
              />
            ) : null}
            {readsSessions && liveSessions.length > 0 ? (
              <RunningTiles
                title={t('overview.atWork')}
                sessions={liveSessions}
                openAll={!showRecent && finished.length === 0}
                costs={!!usagePath}
                onOpen={openSession}
              />
            ) : null}
            {readsSessions && finished.length > 0 ? (
              <RecentWork
                finished
                title={t('overview.finishedToday')}
                sessions={finished}
                state="ready"
                openAll={!showRecent}
                pulls={pulls}
                onOpen={openSession}
              />
            ) : null}
            {readsSessions && showRecent ? (
              <RecentWork
                title={t('overview.recent')}
                sessions={earlier}
                state={recentState}
                onOpen={openSession}
                retry={() => void (canRuns ? runsQ : sessionsQ).refetch()}
              />
            ) : null}
            {boxes
              .filter((box) => box.side === 'main')
              .map(({ id, Figure }) => (
                <Figure key={id} />
              ))}
            <SignedRecord href={openable('audit')} />
          </div>
          {/* What stands around the work: beside it on a wide screen, under it on a narrow one. */}
          <aside className="flex min-w-0 flex-col gap-4 empty:hidden lg:col-span-5">
            {boxes
              .filter((box) => box.side !== 'main')
              .map(({ id, Figure }) => (
                <Figure key={id} />
              ))}
            {dailyBudget ? <DayBudget budget={dailyBudget} /> : null}
            {showAccounts ? <YourAccounts /> : null}
            <AccountLimits />
            <Protection
              href={openable('security') ?? openable('securityPosture')}
            />
            <AdminFigures />
            {licenseFirst ? null : <LicenseBox />}
          </aside>
        </div>
      </div>
      {sheetUsed ? (
        <Suspense fallback={null}>
          <SessionSheet
            address={sheet.address}
            onClose={() =>
              setSheet({ [SESSION_PARAM]: undefined }, { history: 'replace' })
            }
          />
        </Suspense>
      ) : null}
    </IntelPage>
  )
}
