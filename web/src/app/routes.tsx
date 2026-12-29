// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQueryClient } from '@tanstack/react-query'
import {
  createRootRoute,
  createRoute,
  Navigate,
  Outlet,
  redirect,
  lazyRouteComponent,
  type ErrorComponentProps,
} from '@tanstack/react-router'
import { createElement, lazy, Suspense, type ReactNode } from 'react'
import { LookContext } from '@/components/layout/console-look'
import { useDocumentTitle } from '@/components/layout/document-title'
import { Spinner } from '@/components/ui/spinner'
import { ViewLoading } from '@/features/lazy-view'
import {
  FEATURE_VIEWS,
  ROUTE_ALIASES,
  TAB_ALIASES,
  type FeatureView,
} from '@/features/registry'
import { ANONYMOUS_VIEWS } from '@/features/anonymous-registry'
import { CONSOLE_LOOK } from '@/features/extensions'
import { useStandIn } from '@/features/navigation/places'
import { MOVED_SECTIONS } from '@/features/settings/moved-sections'
import { rememberComponentStack } from '@/lib/errors/report-boundary-error'
import { LoginPage, permitsNow, startPath } from './pages/login'
import { isSsoRefusal, type SsoRefusal } from './pages/login-sso-refusal'
import { useEngineToolsComing } from '@/lib/api/sessions/engine-tools-coming'
import { useAuth } from '@/lib/auth/context'
import { NotFoundInShell, NotFoundPage } from './pages/not-found'
import { RouteErrorPage } from './pages/route-error'

// Settings embeds the console's license panel, and that graph (with its locale
// bundles) must not load on first paint: code-split it like the feature views.
const SettingsPage = lazy(() =>
  import('./pages/settings').then((m) => ({ default: m.SettingsPage })),
)

type RequirePermissionComponent =
  typeof import('@/components/layout/require-permission').RequirePermission
let resolvedRequirePermission: RequirePermissionComponent | null = null
let pendingRequirePermission: Promise<{
  default: RequirePermissionComponent
}> | null = null

function loadRequirePermission() {
  if (!pendingRequirePermission) {
    const imported = import('@/components/layout/require-permission')
    pendingRequirePermission = imported.then(
      (m) => {
        resolvedRequirePermission = m.RequirePermission
        return { default: m.RequirePermission }
      },
      (err) => {
        pendingRequirePermission = null
        throw err
      },
    )
  }
  return pendingRequirePermission
}

const LazyRequirePermission = lazy(loadRequirePermission)

/** The shell, with the gate of its pages: the two load at once, and the page's own code
 * beside them (`preload`, in its route's beforeLoad). None waits for another: a wait for the
 * gate in the shell's beforeLoad held back the other two, on every cold load. The shell opens
 * without the gate if only that failed, and RequirePermissionGate asks for it again. */
const AppLayout = lazyRouteComponent(async () => {
  const [shell] = await Promise.all([
    import('@/components/layout/app-layout'),
    loadRequirePermission().catch(() => {}),
  ])
  return shell
}, 'AppLayout')

function RequirePermissionGate({
  view,
  children,
}: {
  view: FeatureView
  children: ReactNode
}) {
  if (resolvedRequirePermission) {
    return createElement(resolvedRequirePermission, { view, children })
  }
  return (
    <Suspense fallback={<ViewLoading />}>
      <LazyRequirePermission view={view}>{children}</LazyRequirePermission>
    </Suspense>
  )
}

// The public pages a person meets once (the first administrator, an invitation, a password to
// choose, trusting the server, pairing a device) are code-split too: their feature bundles
// (identity, server-trust, account-setup), in eleven languages, were 500 KB of JSON before the
// first paint of every page, the sign-in included. Their titles come from foundation
// namespaces (document-title).
const SetupPage = lazyRouteComponent(() => import('./pages/setup'), 'SetupPage')
const AcceptInvitePage = lazyRouteComponent(
  () => import('./pages/accept-invite'),
  'AcceptInvitePage',
)
const ChoosePasswordPage = lazyRouteComponent(
  () => import('./pages/choose-password'),
  'ChoosePasswordPage',
)
const TrustPage = lazyRouteComponent(() => import('./pages/trust'), 'TrustPage')
const AcceptPairingPage = lazyRouteComponent(
  () => import('./pages/accept-pairing'),
  'AcceptPairingPage',
)

const StatusPage = lazy(() =>
  import('@/features/operations/status-page').then((m) => ({
    default: m.StatusPage,
  })),
)

/**
 * The route tree is GENERATED from the feature registry: the public auth routes,
 * then the authenticated shell (AppLayout, a pathless layout route that guards) with
 * one child route per FEATURE_VIEW. Each feature route wraps its element in
 * RequirePermission so a deep-link is RBAC-checked, not just hidden in the nav.–
 * only edit the registry — never this file or the shell.
 */
/** A public page has no shell around it: the page itself shows that its chunk is loading. */
function PageLoading() {
  return (
    <div className="flex min-h-screen items-center justify-center">
      <Spinner />
    </div>
  )
}

function ShellError({ error }: ErrorComponentProps) {
  // A failed browser import stays cached for this document. Use the error
  // page's reload recovery so Retry fetches the shell in a fresh module map.
  return <RouteErrorPage error={error} />
}

/** A view that throws renders this in the shell's content area: the sidebar
 * and top bar stay, and Retry re-mounts the view instead of reloading. Retry
 * drops every inactive query (the crashed view's among them, plus any other
 * view's not on screen, which refetch on their next visit), so the re-mount
 * fetches fresh data instead of rendering the cached reply that crashed it. */
function ViewError({ error, reset }: ErrorComponentProps) {
  const queryClient = useQueryClient()
  const retry = () => {
    queryClient.removeQueries({ type: 'inactive' })
    reset()
  }
  return <RouteErrorPage error={error} reset={retry} embedded />
}

/** The look an administrator gave the console, where the edition has one to give. */
const useLook = CONSOLE_LOOK?.useLook ?? (() => undefined)

/** The root of every route, public or shell: it names the page in the document title, and gives
 * the look's brand to the places that show one. */
function RootLayout() {
  useDocumentTitle(useLook())
  return (
    <LookContext value={CONSOLE_LOOK}>
      <Outlet />
    </LookContext>
  )
}

export const rootRoute = createRootRoute({
  component: RootLayout,
  notFoundComponent: NotFoundPage,
  errorComponent: RouteErrorPage,
  onCatch: rememberComponentStack,
})

const loginRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/login',
  // returnTo: the page asked for. sso: why a sign-in through the organization's identity
  // provider could not start, as the engine sends a browser back here with it.
  validateSearch: (
    search: Record<string, unknown>,
  ): { returnTo?: string; sso?: SsoRefusal } => ({
    ...(typeof search.returnTo === 'string'
      ? { returnTo: search.returnTo }
      : {}),
    ...(isSsoRefusal(search.sso) ? { sso: search.sso } : {}),
  }),
  component: LoginPage,
})
const setupRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/setup',
  component: SetupPage,
  pendingComponent: PageLoading,
})
//public invite-acceptance leg — the accept_url the engine emails
// (core/api/handlers_onboarding.go) lands here; the invitee has no session.
const acceptInviteRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/accept-invite',
  component: AcceptInvitePage,
  pendingComponent: PageLoading,
})

// A session still holding a password an administrator typed lands here and
// nowhere else (app-layout.tsx); the engine refuses its other requests.
const choosePasswordRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/choose-password',
  component: ChoosePasswordPage,
  pendingComponent: PageLoading,
})

// Public: a person trusts the server's own authority before anyone signs in.
const trustRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/trust',
  component: TrustPage,
  pendingComponent: PageLoading,
})

const acceptPairingRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/pair',
  component: AcceptPairingPage,
  pendingComponent: PageLoading,
})

//public status page — no authentication required.
const statusPageRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/status-page',
  component: () => (
    <Suspense fallback={<PageLoading />}>
      <StatusPage />
    </Suspense>
  ),
})

// Pathless layout route: renders the authenticated shell and guards its children.
const appRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: 'app',
  component: AppLayout,
  pendingComponent: ViewLoading,
  errorComponent: ShellError,
  onCatch: rememberComponentStack,
})

function SettingsAtAddress() {
  useEngineToolsComing() // as ViewAtAddress
  return (
    <Suspense fallback={<ViewLoading />}>
      <SettingsPage />
    </Suspense>
  )
}

const settingsRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '/settings',
  // A section another place now holds (MOVED_SECTIONS) lands there, with the rest of the
  // query and the hash, replacing the old entry as an alias does.
  beforeLoad: ({ search }) => {
    const { section, ...rest } = search as Record<string, unknown>
    const to =
      typeof section === 'string' && Object.hasOwn(MOVED_SECTIONS, section)
        ? MOVED_SECTIONS[section]
        : undefined
    if (to) throw redirect({ to, search: rest, hash: true, replace: true })
  },
  component: SettingsAtAddress,
  errorComponent: ViewError,
  onCatch: rememberComponentStack,
})

/**
 * Where an address lands when it moved: the new path, the query it carried with the alias's
 * own added (a retired `tab` dropped), and the alias's anchor or the old one. `replace`, so
 * Back returns where the person came from.
 */
function landing(
  to: string,
  extra: Readonly<Record<string, string>> | undefined,
  hash: string | undefined,
  drop?: string,
) {
  return redirect({
    to: to as never,
    search: ((prev: Record<string, unknown>) => {
      const kept = { ...prev }
      if (drop) delete kept[drop]
      return { ...kept, ...extra }
    }) as never,
    hash: hash ?? true,
    replace: true,
  })
}

// An address no page answers (a typo, a Business page in Community) lands in the shell's
// content area, so the navigation stays; signed out, the guard sends the visitor to sign in
// first. The root notFoundComponent stays the full page for what reaches it without a shell.
// A retired tab still lands where it moved when this console does not mount the page it
// left (TAB_ALIASES): provider keys left Models, which the Community console does not
// carry, for AI tools, which every console does.
const unknownRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '$',
  beforeLoad: ({ location, search }) => {
    const path = location.pathname.replace(/\/+$/, '')
    const asked = (search as Record<string, unknown>).tab
    const moved = TAB_ALIASES.find((a) => a.path === path && a.tab === asked)
    if (moved) throw landing(moved.to, moved.search, moved.hash, 'tab')
  },
  component: NotFoundInShell,
})

/** The page at a view's address: the view under its own gate, or, where the view does not
 * open at the edition held here, the page that yields its address to it, under that page's
 * own gate (useStandIn). */
function ViewAtAddress({ view }: { view: FeatureView }) {
  // The router does not draw a page again with the shell: a page drawn before the engine's
  // tool table was here takes the tools' names from this read when it arrives.
  useEngineToolsComing()
  const shown = useStandIn()(view) ?? view
  return (
    <RequirePermissionGate key={shown.id} view={shown}>
      {shown.element()}
    </RequirePermissionGate>
  )
}

const featureRoutes = FEATURE_VIEWS.map((view) =>
  createRoute({
    getParentRoute: () => appRoute,
    path: view.path,
    // A retired tab of this page lands on the place that holds it now (TAB_ALIASES).
    beforeLoad: ({ search }) => {
      // A retired door lands on the one page that holds its concept (FeatureView.redirectTo).
      if (view.redirectTo)
        throw landing(view.redirectTo.to, view.redirectTo.search, undefined)
      const asked = (search as Record<string, unknown>).tab
      const moved = TAB_ALIASES.find(
        (a) => a.path === view.path && a.tab === asked,
      )
      if (moved) throw landing(moved.to, moved.search, moved.hash, 'tab')
      void view.preload?.().catch(() => {})
    },
    // The WHOLE view, not just its permission string: a view whose authority is a
    // registered capability question needs its declaration, and one whose url names a
    // single entity needs the location. Both are read inside the gate, so this map stays
    // the one-line wiring it has always been.
    component: () => <ViewAtAddress view={view} />,
    errorComponent: ViewError,
    onCatch: rememberComponentStack,
  }),
)

const anonymousFeatureRoutes = ANONYMOUS_VIEWS.map((view) =>
  createRoute({
    getParentRoute: () => rootRoute,
    path: view.path,
    component: () => view.element(),
  }),
)

/**
 * — retired paths keep resolving. Each ROUTE_ALIASES entry mounts a real route that
 * redirects instead of falling through to NotFoundPage, so an operator's bookmark and a
 * runbook's deep link survive a view moving. `replace` keeps the dead url out of history:
 * Back should return where the operator came from, not bounce through the redirect again.
 *
 * The retired area directories (`/areas/<id>`) are the aliases today, and
 * registry.route-conservation.test.ts pins that every alias target resolves, so this can
 * never mount a redirect into a 404.
 */
const aliasRoutes = ROUTE_ALIASES.map((a) =>
  createRoute({
    getParentRoute: () => appRoute,
    path: a.from,
    beforeLoad: () => {
      // `search: true` / `hash: true` CARRY THE STATE ACROSS. Without them the redirect
      // keeps the path and drops everything after it, and this repo treats search params
      // as canonical shareable state (lib/hooks/use-url-state.ts) — so a bookmarked
      // /audit?from=…&to=… would land on a bare /audit and quietly show a different
      // result set. Preserving the path while losing the query is not conservation.
      throw a.search || a.hash
        ? landing(a.to, a.search, a.hash)
        : redirect({ to: a.to, search: true, hash: true, replace: true })
    },
  }),
)

/**
 * `/` is the start page: the stored start page, which is the work surface until the person
 * chooses another. Now lives at its own address, so the sidebar's Now link stays put.
 */
function StartPageRedirect() {
  const { can } = useAuth()
  const queryClient = useQueryClient()
  return <Navigate to={startPath(permitsNow(queryClient, can))} replace />
}

const startRoute = createRoute({
  getParentRoute: () => appRoute,
  path: '/',
  component: StartPageRedirect,
})

export const routeTree = rootRoute.addChildren([
  loginRoute,
  setupRoute,
  acceptInviteRoute,
  choosePasswordRoute,
  trustRoute,
  acceptPairingRoute,
  statusPageRoute,
  ...anonymousFeatureRoutes,
  appRoute.addChildren([
    startRoute,
    settingsRoute,
    ...featureRoutes,
    ...aliasRoutes,
    unknownRoute,
  ]),
])
