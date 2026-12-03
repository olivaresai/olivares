// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// OVERVIEW (`/now`): what needs a person across the installation, what runs and
// what ended, in two columns. The main one, in this order:
//
//  1. the strip: need you, running, failed today, cost today (the Sessions strip, with the
//     same rules: a part with nothing to say, or not known, is left out);
//  2. Needs you: the flagged request decided here in one click, then the others as rows;
//  3. for an administrator of the licensed build, the organization: its license, its people,
//     the sessions working and the cost of today (admin-figures.tsx);
//  4. Running as tiles, Finished today with a PR tag, then Recent: one row per session with a
//     chevron to it.
//
// Beside it, the Today column: the approvals waiting and the failed sessions, with the
// budget where an edition tells it. It also holds the sessions and the cost of the day
// wherever the organization's figures do not (a console without them), so each figure is
// told once and none is dropped.
//
// The last-hour lanes are Usage › Timeline; the composer on Sessions starts a session.
// Every figure is a read this page makes for its own regions: the runs Olivares operates
// and the live sessions it observes (one page each) and the pending requests. A read the
// role may not make is not made, and a source with no answer leaves its part out.
import { lazy, Suspense, useMemo, useState } from 'react'
import { LayoutDashboard, Plus } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useNewSession } from '@/components/layout/new-session'
import { Button } from '@/components/ui/button'
import { EmptyState } from '@/components/ui/empty-state'
import { IntelPage } from '@/features/_intel'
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
import { SessionStrip } from '@/features/sessions/session-strip'
import '@/features/sessions/i18n'
import { useUrlStateNotice } from '@/features/shared'
import { EDITION_SLOTS, type DailyBudgetFigure } from '@/features/edition-slots'
import { useAuth } from '@/lib/auth/context'
import { useValidatedUrlState } from '@/lib/hooks/use-url-state'
import { dayCost, failedToday, finishedToday } from './now-sessions'
import { AdminFigures, useShowsAdminFigures } from './admin-figures'
import { NowQueue, useFlaggedRequest, useNeedsYouRows } from './now-queue'
import { AccountLimits } from './account-limits'
import { RecentWork } from './recent-work'
import { RunningTiles } from './running-tiles'
import { TodayColumn } from './today-column'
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
  // THE ORGANIZATION'S FIGURES stay in the main column where they are drawn (admin-figures.tsx,
  // ruling A2 row 2.4): they tell the sessions working now and the cost of today. The Today
  // strip then leaves the cost to them; on a console that draws none it holds the cost too, so
  // each figure is told once and none is dropped. The sessions of today are not a figure of
  // theirs (they tell the ones working now), so the strip holds them in every console: an
  // administrator's strip has the four figures a member's has, not three and an empty cell.
  const organizationFigures = useShowsAdminFigures()
  // THE HOME'S ONE VERB: New session, the shell's own (the start composer on Sessions),
  // for whoever may start a session.
  const newSession = useNewSession()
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
  // they are (EDITIONS P1, P2), so whoever may also add accounts meets them too.
  const showAccounts = can('sessions:own-account:write')

  // Each session once: a working one is a Running row (the strip's own count), every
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
  // Needs you, read once: the strip's count and the section's are this one count.
  const needs = useNeedsYouRows(
    liveAnswer?.items,
    canSessions,
    runsAnswer?.items,
    approvals?.items,
    tileState(sessionsQ),
    pendingApprovals.permitted ? tileState(pendingApprovals.query) : 'ready',
  )

  // THE STRIP (session-strip.tsx), by the Sessions strip's rules: without the run half
  // what runs, failed and cost is not known, a page cut short leaves today's failures and
  // cost out, and the cost is what today's sessions reported.
  // ponytail: running counts the recent run page (30 runs), so past 30 sessions working at
  // once it is a floor; read the Sessions page's working set when a fleet reaches it.
  const exact = !!runsAnswer && !floor(0)
  const today = recentSessions && exact ? dayCost(recentSessions, now) : null
  const sessionsView = viewById('sessions')
  // WHERE MONEY IS TOLD: only where the Usage place opens for the person, the one
  // question every Sessions surface asks. The strip and every session row read it.
  const usagePath = useUsagePath()
  // Each figure of the Today strip opens the page it comes from, where the person may.
  const openable = (id: string) => {
    const view = viewById(id)
    return view && navigable(view) ? view.path : undefined
  }
  const todayLinks = {
    sessions: openable('sessions'),
    costMicroUsd: usagePath ?? undefined,
    approvals: openable('permissions'),
    blocks: openable('audit'),
    failed: openable('sessions'),
  }
  // Today's spend is the organization's Spend figure where it is drawn (the Usage page's:
  // ruling A2 row 2.4). The comparison of spend with the configured daily budget is the Today
  // column's for everyone the edition draws it for, the administrator included:
  // the Spend figure tells the amount, the column tells it against the limit, once.
  const dailyBudget = useDailyBudget()
  const blocks = useBlocksToday(now)
  // The day's figures and their money are drawn for that person only; a person
  // Usage does not open for meets the sections below and no strip.
  const strip =
    recentSessions && usagePath
      ? {
          needYou: needs.count,
          // This list holds the sessions only; the count also holds approvals, so it is text.
          needYouLinked: false,
          running: runsAnswer ? liveSessions.length : null,
          failed: exact ? failedToday(recentSessions, now) : null,
          costMicroUsd: today?.costMicroUsd ?? null,
          listPath:
            sessionsView && navigable(sessionsView) ? sessionsView.path : null,
          usagePath,
        }
      : null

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
        can('sessions:run:write') ? (
          <Button variant="primary" onClick={newSession}>
            <Plus aria-hidden />
            {t('sessions:launch')}
          </Button>
        ) : undefined
      }
      className="gap-0"
    >
      {/* THE FRONT DOOR, in three bands: who it greets, today's figures in one strip, then
          the work that needs the person beside the AI tools they work with. */}
      <div className="flex max-w-6xl flex-col gap-6">
        {/* A line of the page, not a heading: the page's h1 is the place, its sections h2. */}
        <div data-slot="home-greeting" className="flex flex-col gap-1">
          <p className="font-display text-title text-text">{greeting}</p>
          <p className="text-body-l text-text-2">{t('overview.sentence')}</p>
        </div>
        {readsSessions || pendingApprovals.permitted ? (
          <TodayColumn
            budget={dailyBudget}
            links={todayLinks}
            figures={{
              sessions: today?.sessions ?? null,
              costMicroUsd:
                usagePath && !organizationFigures
                  ? (today?.costMicroUsd ?? null)
                  : null,
              approvals: approvals ? approvals.items.length : null,
              blocks,
              failed:
                recentSessions && exact
                  ? failedToday(recentSessions, now)
                  : null,
            }}
          />
        ) : null}
        <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_20rem]">
          <div className="flex min-w-0 flex-col gap-6">
            {showFolders ? <YourFolders /> : null}
            {strip ? <SessionStrip {...strip} className="px-0 pb-0" /> : null}
            {canSessions || pendingApprovals.permitted ? (
              <NowQueue
                needs={needs}
                runs={runsAnswer?.items}
                approvals={approvals?.items}
                flag={flag}
                approvalsState={
                  pendingApprovals.permitted
                    ? tileState(pendingApprovals.query)
                    : 'ready'
                }
              />
            ) : null}
            <AdminFigures
              sessions={
                readsSessions
                  ? {
                      state: recentState,
                      running: recentSessions ? liveSessions.length : null,
                    }
                  : undefined
              }
              spend={
                readsSessions && usagePath
                  ? {
                      state: recentState,
                      costMicroUsd: today?.costMicroUsd ?? null,
                      path: usagePath,
                    }
                  : undefined
              }
            />
            {readsSessions && liveSessions.length > 0 ? (
              <RunningTiles
                title={t('overview.running')}
                sessions={liveSessions}
                openAll={!showRecent && finished.length === 0}
                costs={!!usagePath}
                onOpen={openSession}
              />
            ) : null}
            {readsSessions && finished.length > 0 ? (
              <RecentWork
                titled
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
                titled
                title={t('overview.recent')}
                sessions={earlier}
                state={recentState}
                onOpen={openSession}
                retry={() => void (canRuns ? runsQ : sessionsQ).refetch()}
              />
            ) : null}
          </div>
          {/* The AI tools the person works with, and the limits of their accounts: beside the
              work on a wide screen, under it on a narrow one. */}
          <aside className="flex min-w-0 flex-col gap-6 lg:sticky lg:top-4 lg:self-start">
            {showAccounts ? <YourAccounts /> : null}
            <AccountLimits />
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
