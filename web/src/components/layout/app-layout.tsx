// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { AccountMarksProvider } from '@/features/agent-tools/account-marks'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { NewSessionHost } from '@/features/first-hour/new-session-host'
import { PreferencesSync } from '@/features/console/preferences-sync'
import { PaneWidthsSync } from '@/features/console/pane-widths-sync'
import { SettingsVisit } from '@/features/navigation/permitted-visit'
import { PersonalNavigationProvider } from '@/features/navigation/personal-navigation'
import { engineFavorites } from '@/features/saved-views/api'
import { sessionsApi, sessionsKeys } from '@/features/sessions/api'
import { WORKING_SET_PAGE_LIMIT } from '@/features/sessions/session-groups'
import {
  agentOpsApi,
  agentOpsKeys,
  engineToolsQuery,
} from '@/lib/api/sessions/api'
import { boundaryEpochFor } from '@/lib/api/sessions/auth-boundary'
import { EngineToolsComing } from '@/lib/api/sessions/engine-tools-coming'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Navigate,
  Outlet,
  useNavigate,
  useRouter,
  useRouterState,
} from '@tanstack/react-router'
import { Suspense, lazy, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { PageActionsProvider } from '@/components/ui/page-actions'
import { LicenseExpiryNotice } from '@/features/console/license-expiry-notice'
import { StoredControlsNotice } from '@/features/restrictions/stored-controls-notice'
import { useAuth } from '@/lib/auth/context'
import { isSignInPath } from '@/lib/auth/return-path'
import { useMinWidth } from '@/lib/hooks/use-min-width'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { useCommandStore } from '@/stores/command'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { useWorkspaceSearchStore } from '@/stores/workspace-search'
import { AppFrame } from './app-frame'
import { BrandMark } from './brand'
import { ShellSuspense } from '@/features/lazy-view'
import { BusinessRows } from './business-rows'
import { EngineUnreachable } from './engine-unreachable'
import { EngineOfflineLine, EngineOfflineProvider } from './engine-offline'
import { GlobalShortcuts } from './shortcuts'
import { RouteFrame } from './page-frames'
import { SidePanelProvider } from './side-panel'
import { TitleGate } from './title-gate'
import { NavigationDrawer, Sidebar, PhoneNavigation } from './sidebar'
import { TenantGate } from './tenant-gate'
import { Topbar } from './topbar'
import { TopbarSearchProvider } from './topbar-search'
import { SessionNotifications } from './session-notifications'
import { StatusBar } from './status-bar'
import { useRouteFocus } from './use-route-focus'

/** How long the shell may wait before its splash shows anything: a faster boot paints only
 * the frame's color, never a mark that blinks away (the console's loading rule). */
const SPLASH_DELAY_MS = 300

/** The wait for the sign-in and the person's one organization: the shell's frame, then the
 * brand mark and one status line. Nothing moves, so there is nothing for reduced motion to stop;
 * `aria-busy` marks the wait for whoever waits on the console to settle. */
function Splash() {
  const { t } = useTranslation('common')
  const [shown, setShown] = useState(false)
  useEffect(() => {
    const timer = setTimeout(() => setShown(true), SPLASH_DELAY_MS)
    return () => clearTimeout(timer)
  }, [])
  return (
    <div
      aria-busy="true"
      className="flex min-h-svh flex-col items-center justify-center gap-3 bg-frame"
    >
      {shown ? <BrandMark className="size-7 text-foreground" /> : null}
      <p role="status" className="text-caption text-text-2">
        {shown ? t('states.loading') : ''}
      </p>
    </div>
  )
}

/**
 * AppLayout is the authenticated shell and the auth GUARD for everything under it:
 * while the principal loads it shows a splash; if there is no session it redirects
 * to /login (the api client's onUnauthorized clears an expired session, which lands
 * here). Authenticated, it renders the frame (app-frame.tsx): the left navigation, the top
 * bar and the routed work, plus the always-mounted ⌘K palette and, below 761 px, the
 * navigation drawer the phone bar's More opens.
 *
 * THE SHELL CONTRACT (0.5, after console Estate):
 *
 *   left navigation │ top bar 52 px: title · pages · search · notifications
 *   ──────────────────────────────────────────────────────────────
 *   work — the whole remaining canvas [+ the side panel a page declares]
 *   ──────────────────────────────────────────────────────────────
 *   status bar 28 px: engine · open sessions · usage · stops … Stop all · edition
 *
 * ⛔ THE SHELL HAS NO ACTION BAR, AND REMOVING IT WAS THE POINT.
 *    Until 2026-09-18 a `ShellLauncher` sat below `main` on every authenticated route:
 *    a name field, two pickers, a verb and a scope line, about 90 px tall. Its
 *    requirement was right — *starting work is never more than one gesture away* — and
 *    its UNIT was wrong. The console has 77 routes and about 60 of them cannot start a
 *    session; the bar spent 90 px of all 77 viewports to serve 17.
 *
 *    A correction to that reading while we are here, with the file:line, because a
 *    mechanism nobody re-checks gets repeated: the bar was recorded as
 *    *"fixed to the bottom of the viewport"* and occluding content. It was not fixed — it was a
 *    `shrink-0` sibling AFTER a `flex-1 overflow-y-auto` main, so its bounds never
 *    overlapped anything. The sliced rows in those captures are a SCROLL BOUNDARY,
 *    which is what the bottom edge of a scroll container looks like. The defect was
 *    real and its remedy is the same; the defect was the 90 px, not an overlay.
 *
 * ⇒ WHERE THE REQUIREMENT WENT, because it was not dropped:
 *    · the ⌘K palette carries `Start a session` — always mounted, zero pixels;
 *    · the two screens where starting work IS the work (`/`, `/sessions`) mount the
 *      same component, renamed `WorkComposer`, INSIDE their work region, next to the
 *      list it will add to. That is what the composer in the reference does, and it is
 *      something a bar docked to the viewport cannot be.
 *
 * ⛔ AND `main` CARRIES NO PADDING AND NO WIDTH ANY MORE. It used to wrap every route
 *    in `mx-auto max-w-page px-4 py-5`, which silently made every route a DOCUMENT: a
 *    route that wanted to divide the viewport into panes had to fight a frame it did
 *    not ask for (the work surface's `xl:h-[60dvh]` was exactly that fight). The two
 *    frames are now declared, and a route picks one: `ConsolePage` (document) or
 *    `WorkPane` (work). See components/layout/page-frames.tsx.
 */
/** The ONE guard for a signed-out browser: it decides once per signed-out state
 * where to go, and navigates once. First boot goes straight to the setup wizard;
 * otherwise sign-in, carrying the page that was asked for (never a sign-in page,
 * which would bring the person back to sign-in after signing in). Returns the
 * destination while one is pending, so the shell paints nothing else. */
function useSignedOutRoute(status: string, engineUnreachable: boolean) {
  const navigate = useNavigate()
  const router = useRouter()
  // Recovery that could not reach the engine is not "signed out": no redirect (AppLayout
  // shows the engine screen and recovery retries).
  const signedOut =
    (status === 'anonymous' || status === 'error') && !engineUnreachable
  const serverInfo = useServerInfo()
  const decided = signedOut && !serverInfo.isPending
  const target = !decided
    ? null
    : serverInfo.data?.setup_required
      ? '/setup'
      : '/login'
  useEffect(() => {
    if (target === '/setup') navigate({ to: '/setup', replace: true })
    else if (target === '/login') {
      // The page the person asked for, read ONCE, when the decision is made (this effect
      // runs once per signed-out state). The committed location, or before the router
      // commits its first one, the live one: with the HttpOnly cookie restore the
      // signed-out answer can come first, and RC10 sent a deep link to /login with no
      // returnTo (SC on 6e97de81). Read here and not at render: the guard's own
      // redirect moves the live location, and re-reading it on render redirected again
      // with a longer returnTo, forever (refresh 02, acceptance). A sign-in page is never
      // returned to.
      const { resolvedLocation, location } = router.state
      const requested = resolvedLocation?.href ?? location.href
      const returnTo =
        requested && !isSignInPath(requested) ? requested : undefined
      navigate({
        to: '/login',
        search: returnTo ? { returnTo } : {},
        replace: true,
      })
    }
  }, [target, navigate, router])
  return signedOut ? (target ?? 'pending') : null
}

/** Ask Olivares fills this slot where the console carries it (features/edition-slots.ts). */
const AskPanel = EDITION_SLOTS.ask?.Panel

const LazyCommandMenu = lazy(() =>
  import('./command-menu').then((m) => ({ default: m.CommandMenu })),
)

/** Mount the command palette chunk only once the palette or workspace search is opened. */
function CommandMenuHost() {
  const commandOpen = useCommandStore((s) => s.open)
  const searchOpen = useWorkspaceSearchStore((s) => s.open)
  const [mounted, setMounted] = useState(false)
  if (!mounted && (commandOpen || searchOpen)) setMounted(true)
  if (!mounted) return null
  return (
    <Suspense fallback={null}>
      <LazyCommandMenu />
    </Suspense>
  )
}

/**
 * The signed-in shell, whole, belongs to one tenant. A switch of tenant
 * unmounts it and mounts it again for the new one: every routed view, dialog, sheet, side panel
 * and overlay opened in the previous tenant is gone, so nothing filled in there can be submitted
 * in the next. A write already asked is refused by the client (lib/api/tenant-stamp.ts).
 */
export function AppLayout() {
  const tenant = useTenantStore((s) => s.activeTenant)
  return <TenantShell key={tenant ?? ''} />
}

function TenantShell() {
  const { status, activeTenant, grants, principal, can } = useAuth()
  const queryClient = useQueryClient()
  const credentialGeneration = useSessionStore((s) => s.credentialGeneration)
  // Until the person has chosen their own password the engine refuses every read below, and a
  // refused read is not asked again by itself (lib/api/query.ts): the shell, which sends them
  // to choose it first, asks for nothing on the way.
  const answered =
    status === 'authenticated' && !principal?.password_change_required
  // The engine's tool table (engine-tools.ts): every tool name, list and binding rule below
  // answers from it. The shell does not wait for it, since the server checks each installed
  // release before it answers: what needs a tool fills in when the table is here
  // (EngineToolsComing); a failed read is said in the status bar, with Retry.
  const tools = useQuery(engineToolsQuery(answered ? activeTenant : null))
  // The person's one organization is about to be chosen (AuthProvider).
  const organizationComing =
    status === 'authenticated' && !activeTenant && grants.length === 1
  // The frame is a function of the ROUTE, resolved here and not declared by each view:
  // how the viewport is divided is the shell's decision (page-frames.tsx).
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  // Start the /sessions initial reads while the view's own code loads, so the sessions view
  // paints its interactive controls without a second serial round trip.
  useEffect(() => {
    if (
      !answered ||
      !activeTenant ||
      pathname !== '/sessions' ||
      typeof can !== 'function'
    )
      return
    const epoch = boundaryEpochFor(
      principal?.user_id ?? null,
      activeTenant,
      credentialGeneration,
    )
    if (can('sessions:live:read')) {
      void queryClient.prefetchQuery({
        queryKey: sessionsKeys.liveScoped(activeTenant, epoch, {
          limit: WORKING_SET_PAGE_LIMIT,
        }),
        queryFn: ({ signal }) =>
          sessionsApi.live(
            { limit: WORKING_SET_PAGE_LIMIT },
            { tenant: activeTenant, signal },
          ),
      })
    }
    if (can('sessions:run:read')) {
      void queryClient.prefetchQuery({
        queryKey: agentOpsKeys.runsScoped(activeTenant, epoch, {
          limit: WORKING_SET_PAGE_LIMIT,
        }),
        queryFn: ({ signal }) =>
          agentOpsApi.listRuns(
            { limit: WORKING_SET_PAGE_LIMIT },
            { tenant: activeTenant, signal },
          ),
      })
    }
  }, [
    answered,
    activeTenant,
    pathname,
    principal?.user_id,
    credentialGeneration,
    can,
    queryClient,
  ])
  useRouteFocus(pathname)
  // Where a signed-out browser goes, and the page it returns to (read in the guard's
  // effect, once).
  const engineUnreachable = useSessionStore((s) => s.engineUnreachable)
  const signInRoute = useSignedOutRoute(status, engineUnreachable)
  // The drawer exists only where the column does not: widening the window closes it.
  const [drawer, setDrawer] = useState(false)
  // The drawer has no trigger of its own: closing it puts focus back on the bar's More.
  const more = useRef<HTMLButtonElement>(null)
  const wide = useMinWidth(761)
  if (wide && drawer) setDrawer(false)
  if (engineUnreachable) return <EngineUnreachable />
  // The engine answers nothing else until the person chooses their own password.
  if (principal?.password_change_required)
    return <Navigate to="/choose-password" replace />
  if (status === 'loading' || signInRoute || organizationComing)
    return <Splash />

  return (
    <EngineToolsComing.Provider value={tools.isLoading}>
      <PersonalNavigationProvider engineFavorites={engineFavorites}>
        <EngineOfflineProvider>
          <SessionNotifications />
          {/* One read of the accounts: every list that names a session wears its account
              (dot and short label) from it, and so does the New session picker's host. */}
          <AccountMarksProvider>
            <PreferencesSync>
              <PaneWidthsSync />
              <SidePanelProvider>
                <TopbarSearchProvider>
                  <PageActionsProvider shell>
                    <TitleGate>
                      <AppFrame
                        sidebar={<Sidebar />}
                        notice={<EngineOfflineLine />}
                        topbar={<Topbar />}
                        statusBar={<StatusBar />}
                        overlays={
                          <>
                            <NavigationDrawer
                              open={drawer}
                              onOpenChange={setDrawer}
                              returnFocus={more}
                            />
                            <PhoneNavigation
                              onMore={() => setDrawer(true)}
                              moreRef={more}
                            />
                            <CommandMenuHost />
                            {AskPanel ? <AskPanel /> : null}
                            <GlobalShortcuts />
                            <NewSessionHost />
                          </>
                        }
                      >
                        <LicenseExpiryNotice />
                        <StoredControlsNotice />
                        {/* No active tenant ⇒ the routed view is never mounted, so it cannot
                    fire the tenant-scoped reads the engine would answer with 400
                    "tenant required". See TenantGate. */}
                        {/* One host per page for the verb a TABBED screen declares from
                    inside its active tab. It wraps the routed content, so the header and
                    the tab that fills its primary-action slot share it. */}
                        <RouteFrame pathname={pathname}>
                          <TenantGate>
                            <ShellSuspense>
                              <Outlet />
                              <BusinessRows />
                            </ShellSuspense>
                            <SettingsVisit />
                          </TenantGate>
                        </RouteFrame>
                      </AppFrame>
                    </TitleGate>
                  </PageActionsProvider>
                </TopbarSearchProvider>
              </SidePanelProvider>
            </PreferencesSync>
          </AccountMarksProvider>
        </EngineOfflineProvider>
      </PersonalNavigationProvider>
    </EngineToolsComing.Provider>
  )
}
