// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClientProvider } from '@tanstack/react-query'
import i18n from 'i18next'
import {
  Component,
  Fragment,
  lazy,
  Suspense,
  useEffect,
  useLayoutEffect,
  useState,
  type ErrorInfo,
  type ReactNode,
} from 'react'
import { TooltipProvider } from '@/components/ui/tooltip'
import { toast, Toaster } from '@/components/ui/toaster'
import { TenantMovedNotice } from '@/components/layout/tenant-moved-notice'
import { apiFetch, configureApiClient } from '@/lib/api/client'
import { createQueryClient } from '@/lib/api/query'
import { isolateCacheOnTenantChange } from '@/lib/api/tenant-cache-isolation'
import {
  restoreOnPageLoad,
  retryWhileUnreachable,
} from '@/lib/auth/browser-session'
import { serverInfoQuery } from '@/lib/hooks/use-server-info'
import { AuthProvider } from '@/lib/auth/context'
import {
  principalSettling,
  syncPrincipalAcrossTabs,
} from '@/lib/auth/principal-sync'
import { AuthBoundaryCustody } from '@/lib/api/sessions/auth-boundary'
import {
  createBoundaryErrorId,
  isChunkLoadError,
  rememberComponentStack,
  reportBoundaryError,
} from '@/lib/errors/report-boundary-error'
import { useSyncModulesNotEnabled } from '@/stores/modules'
import { useSessionStore } from '@/stores/session'
import { useStepUpStore } from '@/stores/step-up'
import { useTenantStore } from '@/stores/tenant'
import { useWorkspaceStore } from '@/stores/workspace'
import { ReloadNotice } from './reload-notice'

const loadStepUpHost = () =>
  lazy(() =>
    import('@/components/layout/step-up-host').then((m) => ({
      default: m.StepUpHost,
    })),
  )
let StepUpHost = loadStepUpHost()

/** The step-up dialog stands outside every route, so no route's boundary holds its failure: a
 * chunk that could not be fetched took the whole console off the screen, with what the person
 * had typed. Here the request ends unmet, as when the dialog is closed, and the page stays. */
class StepUpBoundary extends Component<
  { children: ReactNode },
  { failed: boolean }
> {
  state = { failed: false }
  static getDerivedStateFromError() {
    return { failed: true }
  }
  componentDidCatch(error: unknown, info: ErrorInfo) {
    rememberComponentStack(error, info)
    reportBoundaryError(createBoundaryErrorId(), error)
    // React.lazy keeps a failed import: the next request fetches it again.
    StepUpHost = loadStepUpHost()
    const said = isChunkLoadError(error) ? 'network' : 'serverError'
    toast.error(i18n.t(`errors:${said}.title`), {
      description: i18n.t(`errors:${said}.description`),
    })
    // Without a request this boundary is not drawn either: the next one starts afresh.
    useStepUpStore.getState().clear()
  }
  render() {
    return this.state.failed ? null : this.props.children
  }
}

function LazyStepUpHost() {
  const request = useStepUpStore((s) => s.request)
  if (!request || request.enrollment === 'connector-add') return null
  return (
    <StepUpBoundary>
      <Suspense fallback={null}>
        <StepUpHost />
      </Suspense>
    </StepUpBoundary>
  )
}

// Wire the thin HTTP client to the stores ONCE at module load (outside React) so its
// getters always read the latest token/tenant, and an authenticated 401 clears the
// session — a route guard then redirects to /login (see AppLayout). Reading via
// getState() keeps the client decoupled from React and trivially testable.
configureApiClient({
  getToken: () => null,
  getCSRFToken: () => useSessionStore.getState().csrfToken,
  getTenant: () => useTenantStore.getState().activeTenant,
  onUnauthorized: () => {
    useSessionStore.getState().ended()
    useWorkspaceStore.getState().clear()
  },
  // ⛔ AN EXPIRED SESSION IS NOT A REVOKED ONE, AND UNTIL NOW THE CONSOLE TREATED THEM THE
  //    SAME: any authenticated 401 cleared the session and sent the operator to /login,
  //    losing whatever they had half-filled. `POST /v1/auth/refresh` has existed in the
  //    engine all along (core/api/handlers_auth.go:269) and nothing here called it.
  //
  //    The call is AUTHENTICATED — it rotates the CALLING session's credential — and the
  //    client refuses to refresh in response to this path's own 401, so there is no
  //    recursion. A non-200 (an API-token principal gets 400, a dead session 401) resolves
  //    false and the old clear-and-redirect happens exactly as before.
  getExpiresAt: () => useSessionStore.getState().expiresAt,
  // An answer read for one principal is never handed to code running for the next.
  getPrincipalEpoch: () => useSessionStore.getState().principalEpoch,
  // A tab that asks the engine whose session the cookie holds paints no answer meanwhile.
  getPrincipalSettling: principalSettling,
  refreshSession: async () => {
    try {
      const s = await apiFetch<{
        csrf_token: string
        session_id: string
        expires_at: string
      }>('/v1/auth/refresh', { method: 'POST' })
      if (!s?.csrf_token) return false
      useSessionStore.getState().setSession({
        csrfToken: s.csrf_token,
        sessionId: s.session_id,
        expiresAt: s.expires_at,
      })
      return true
    } catch {
      return false
    }
  },
})

// Reset workspace selection when the tenant changes — a workspace id is
// meaningless across tenants.
let prevTenant = useTenantStore.getState().activeTenant
useTenantStore.subscribe((s) => {
  if (s.activeTenant !== prevTenant) {
    prevTenant = s.activeTenant
    useWorkspaceStore.getState().clear()
  }
})

/** Which engine modules run here, known app-wide and not only inside the shell: a sign-in
 * adopts its session on /login, before the shell mounts, and reads consoleviews there. */
function ModulesSync() {
  useSyncModulesNotEnabled()
  return null
}

/** Everything the routes render belongs to one principal. When the principal changes ('s
 * `principalEpoch`), the routed tree is mounted again, so no component keeps in its own state
 * what it read for the previous person, and a view that stays on screen repaints from an empty
 * cache instead of holding its last rows. A renewal does not move the epoch. */
function PrincipalScope({ children }: { children: ReactNode }) {
  const epoch = useSessionStore((s) => s.principalEpoch)
  return <Fragment key={epoch}>{children}</Fragment>
}

/** App-wide providers: server-state (TanStack Query), identity (AuthProvider),
 * tooltips, the toast surface and the step-up ceremony host. i18n is initialized
 * as a side-effect import in main.tsx before this renders.
 *
 * StepUpHost sits INSIDE AuthProvider on purpose: the ceremony reads the session
 * assurance and re-reads whoami after the backend elevates it. AuthBoundaryCustody sits
 * there too: it needs the principal, and it must see every authority-boundary move of the
 * page load, not only those made while a provider screen is open. */
export function Providers({ children }: { children: ReactNode }) {
  const [queryClient] = useState(() => createQueryClient())
  // ⛔ THE KEY IS COMPUTED AT RENDER TIME AND THE HEADER IS READ AT SEND TIME. A tenant change can fit
  //    between those two instants, and the new tenant's response would be stored under the old one's key —
  //    where it would be shown on return, without re-requesting it, because `staleTime` is 30 s. The
  //    subscription above cannot prevent it: it lives outside React and does not reach this client.
  useEffect(() => isolateCacheOnTenantChange(queryClient), [queryClient])
  // A sign-out or another person's sign-in in another tab ends this tab's principal too.
  // A layout effect: listening before page-load recovery sends anything.
  useLayoutEffect(syncPrincipalAcrossTabs, [])
  useEffect(() => {
    // The same server-info read the shell makes (one request): a clean install with no
    // administrator has no session to restore, so the restore is not sent (first-hour check).
    // An engine that is slow or restarting leaves the shell on its "can't reach the engine"
    // screen; the retry runs until the engine answers.
    const stop = new AbortController()
    void restoreOnPageLoad(() => queryClient.fetchQuery(serverInfoQuery))
      .catch(() => {
        useSessionStore.setState({ ready: true })
      })
      .then(() => retryWhileUnreachable(stop.signal))
    return () => stop.abort()
  }, [queryClient])
  return (
    <QueryClientProvider client={queryClient}>
      <ModulesSync />
      <AuthProvider>
        <AuthBoundaryCustody />
        <TooltipProvider delayDuration={300}>
          <PrincipalScope>{children}</PrincipalScope>
          <Toaster />
          <LazyStepUpHost />
          <TenantMovedNotice />
          <ReloadNotice />
        </TooltipProvider>
      </AuthProvider>
    </QueryClientProvider>
  )
}
