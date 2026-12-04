// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { restoreTenant, tenantPreferenceHome } from './tenant-preference'
import { savedViewsApi } from '@/features/saved-views/api'
import { disablePush } from '@/features/settings/web-push'
import {
  CLIENT_SETTING_DEFAULTS,
  START_PAGE_IDS,
  useClientSettings,
} from '@/features/settings/preferences'
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { authApi } from '@/lib/api/endpoints'
import { notifyUnauthorized } from '@/lib/api/client'
import { ApiError, NetworkError } from '@/lib/api/errors'
import { networkErrorText } from '@/lib/api/network-error-text'
import { toast } from '@/components/ui/toaster'
import { dismissAllNotices } from '@/lib/notify'
import { useTranslation } from 'react-i18next'
import { queryKeys } from '@/lib/api/query'
import { isolateCacheOnPrincipalChange } from '@/lib/api/principal-cache-isolation'
import { moduleOn } from '@/stores/modules'
import type {
  Grant,
  LoginRequest,
  LoginResponse,
  LoginResult,
  Whoami,
} from '@/lib/api/types'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import {
  clearExpiredStashes,
  clearSessionDrafts,
  keepSessionDraftsOf,
} from '@/lib/session-drafts'
import { observeStepUpContext } from '@/stores/step-up'
import { can as rbacCan, confinedWorkspaceIn, roleInTenant } from './rbac'

export type AuthStatus = 'anonymous' | 'loading' | 'authenticated' | 'error'

export interface AuthContextValue {
  status: AuthStatus
  /** The authenticated principal (identity + grants), or null. */
  principal: Whoami | null
  /** Tenant grants of the principal. */
  grants: Grant[]
  /** The currently selected tenant id (X-Olivares-Tenant), or null. */
  activeTenant: string | null
  /** The principal's role in the active tenant, or null. */
  activeRole: string | null
  /**
   * The workspace the principal's membership in the ACTIVE tenant is confined to, or
   * null when the membership is tenant-wide.
   *
   * `can()` already accounts for the part of confinement that is a property of the
   * permission. This is here for the part that is NOT a permission at all: a handful of
   * server rules are `role AND NOT confined` (consoleviews' delete-any is the one that
   * bit us), and no permission set can express a role gate. A view that mirrors one of
   * those MUST consult this, or it offers a confined admin an action the server refuses.
   */
  confinedWorkspace: string | null
  isSuperadmin: boolean
  /** True once whoami has resolved a principal. */
  isAuthenticated: boolean
  /** Membership of the effective permission set the ENGINE computed for this
   *  principal in the target tenant. Hides/disables actions; it never grants. */
  can: (permission: string, opts?: { tenant?: string | null }) => boolean
  /** Exchange credentials for a session and load the principal — or return
   *  the pending second-factor challenge the login must complete . */
  login: (req: LoginRequest) => Promise<LoginResult>
  /** Adopt an already-verified session envelope (the second-factor completion
   *  paths): store it and load the principal, exactly like login's session leg. */
  adoptSession: (res: LoginResponse) => Promise<void>
  /** Confirm server revocation before clearing client state. */
  logout: () => Promise<void>
  /** Select the active tenant (org switcher). */
  setActiveTenant: (tenant: string | null) => void
}

/** Exported for the test render helper (src/test/intel.tsx), which signs a view in
 *  through this real context instead of replacing this module. */
// eslint-disable-next-line react-refresh/only-export-components
export const AuthContext = createContext<AuthContextValue | null>(null)

/** How long before the deadline it renews, and the floor between two attempts. */
const REFRESH_MARGIN_MS = 60_000
const REFRESH_FLOOR_MS = 5_000

function credentialGuard(
  generation = useSessionStore.getState().credentialGeneration,
) {
  return () => {
    if (useSessionStore.getState().credentialGeneration !== generation)
      throw new DOMException('Session ended.', 'AbortError')
  }
}

const principalKey = (p: Whoami) => `${p.kind}:${p.user_id}`

export function AuthProvider({ children }: { children: ReactNode }) {
  const { t } = useTranslation('errors')
  const queryClient = useQueryClient()
  // Observe transitions synchronously, including movements React batches into A→A.
  // This retires only step-up intent; HTTP defaults and other caches stay unchanged.
  useLayoutEffect(() => observeStepUpContext(queryClient), [queryClient])
  // What was read or started for one principal leaves the query client when the principal
  // changes: sign-out, expiry, revocation, a terminal 401, another sign-in, here
  // or in another tab (lib/auth/principal-sync).
  // A layout effect, so it is subscribed before any child's effect sends a request.
  useLayoutEffect(
    () => isolateCacheOnPrincipalChange(queryClient),
    [queryClient],
  )
  const ready = useSessionStore((s) => s.ready)
  const token = useSessionStore((s) => s.csrfToken)
  const setSession = useSessionStore((s) => s.setSession)
  const clearSession = useSessionStore((s) => s.clear)
  const activeTenant = useTenantStore((s) => s.activeTenant)
  const setActiveTenantStore = useTenantStore((s) => s.setActiveTenant)
  const clearTenant = useTenantStore((s) => s.clear)
  // Held true while login() owns the first whoami. Otherwise `enabled: !!token`
  // starts a GET the moment setSession lands, and the login navigation (or a
  // competing fetchQuery) aborts it — console-walk records
  // GET /v1/auth/whoami net::ERR_ABORTED on the login step.
  const [loginInFlight, setLoginInFlight] = useState(false)
  const adoptionSequence = useRef(0)
  // The principal whose saved organization this tab has applied. Renewals keep it,
  // so every renewal path (timer, API client, 401) leaves the tab's choice alone.
  const restoredFor = useRef<string | null>(null)

  // Load the principal whenever a token is present. A 401 here means the token was
  // revoked/expired — the client's onUnauthorized hook clears the session, so the
  // query simply disables and the app returns to the anonymous state.
  const whoami = useQuery({
    queryKey: queryKeys.whoami,
    queryFn: async () => {
      const guard = credentialGuard(
        useSessionStore.getState().credentialGeneration,
      )
      const result = await authApi.whoami()
      guard()
      // Another principal than the one recorded for this credential empties the cache.
      useSessionStore.getState().setPrincipal(principalKey(result))
      if (restoredFor.current !== principalKey(result)) {
        const current = useTenantStore.getState().activeTenant
        const tenant = await restoreTenant(result, guard, current)
        guard()
        // A choice made while the preference was read wins over the saved one.
        if (useTenantStore.getState().activeTenant === current)
          setActiveTenantStore(tenant)
        restoredFor.current = principalKey(result)
      }
      return result
    },
    enabled: !!token && !loginInFlight,
    staleTime: 60_000,
  })

  // Drop the ended session's identity before a later login enables this query.
  const signedOut = !token
  useLayoutEffect(() => {
    if (!signedOut) return
    // Notices belong to the person who was signed in: an error toast never expires and its
    // description can carry the first person's data, so none outlives the session.
    dismissAllNotices()
    restoredFor.current = null
    queryClient.removeQueries({ queryKey: queryKeys.whoami, exact: true })
  }, [signedOut, queryClient])

  const principal = token ? (whoami.data ?? null) : null
  // Drafts set aside a day ago are nobody's to read: gone as the console loads.
  useEffect(clearExpiredStashes, [])
  // Drafts are their writer's: once a person is signed in on this tab, what another
  // person left in its drafts, histories and drafts set aside goes (sign-out clears all).
  const draftKind = principal?.kind
  const draftActor = principal?.actor
  const draftUser = principal?.user_id
  useEffect(() => {
    if (draftKind && draftActor && draftUser)
      keepSessionDraftsOf({
        kind: draftKind,
        actor: draftActor,
        user_id: draftUser,
      })
  }, [draftKind, draftActor, draftUser])
  // Memoize so the array identity is stable per principal (keeps the tenant effect
  // and the context value from recomputing every render).
  const grants = useMemo(() => principal?.grants ?? [], [principal])

  // Resolve a sensible active tenant: a single-membership principal defaults to it;
  // a stale/invalid selection (not in grants, non-superadmin) is dropped.
  useEffect(() => {
    if (!principal) return
    const tenantIds = grants.map((g) => g.tenant)
    if (
      activeTenant &&
      !principal.superadmin &&
      !tenantIds.includes(activeTenant)
    ) {
      setActiveTenantStore(null)
      return
    }
    if (!activeTenant && tenantIds.length >= 1) {
      setActiveTenantStore(tenantIds[0] ?? null)
    }
  }, [principal, grants, activeTenant, setActiveTenantStore])

  const expiresAt = useSessionStore((s) => s.expiresAt)

  /**
   * ⛔ PROACTIVE, NOT REACTIVE — and the ENGINE decides, not a preference.
   *
   * The obvious shape is «on a 401, refresh and retry». It does not work here: `/v1/auth/refresh`
   * renews THE SESSION THAT CALLS IT (`core/api/openapi.go:184`), so it needs a still-valid
   * credential. When the 401 arrives the token is already dead and the refresh would be rejected
   * just the same: a round trip would be spent to fail a second time and throw the user out anyway,
   * with the recovery path right in front of them.
   *
   * So the console renews BEFORE the deadline it already knows: `expires_at` has been stored since
   * login (below, in `login`) and nobody read it.
   *
   * THREE GUARDS, each for a way of going wrong, not for a feature:
   *
   *  · An UNREADABLE expiry schedules nothing. `Date.parse` of a malformed value gives NaN, the
   *    arithmetic on NaN is still NaN and `setTimeout` treats NaN as 0 — that is, a
   *    storm of refreshes born from a bad string. That is why it is checked, not coerced.
   *  · An ALREADY EXPIRED session does not refresh. There is nothing to renew, the engine would reject it, and the
   *    401 of the next request already clears the session — which is the behavior that existed
   *    before this and is kept.
   *  · A REJECTED refresh does not reschedule. Retrying is how a dead session turns into
   *    a loop of requests against an engine that already said no. That outcome belongs to the
   *    401 path, which is the only place that clears the session.
   *
   * And the floor: when the remaining life is already inside the margin the refresh is immediate, but
   * never earlier than REFRESH_FLOOR_MS, so that a skewed clock producing almost-past
   * expiries costs one call every few seconds and not a spin.
   */
  useEffect(() => {
    if (!token || !expiresAt) return
    const deadline = Date.parse(expiresAt)
    if (!Number.isFinite(deadline)) return
    const remaining = deadline - Date.now()
    if (remaining <= 0) return
    const delay = Math.max(remaining - REFRESH_MARGIN_MS, REFRESH_FLOOR_MS)

    let cancelled = false
    let timer = 0

    // ⛔ FOURTH GUARD, and the only one you cannot see by reading the code: `setTimeout` STORES THE DELAY IN
    //    A SIGNED 32-BIT INTEGER. A value above 2,147,483,647 ms (24.9 days) does NOT
    //    wait any longer: **it overflows and fires immediately**. It is not theoretical — it is how I found it.
    //
    //    Measured on 2026-08-18 in the accessibility harness: with a session seeded at
    //    `expires_at: 2030-01-01` the requested delay is 106,444,800,000 ms, **50 times the maximum**, and
    //    the refresh went out at STARTUP. In the harness that emptied the session and **56 of 58 routes
    //    rendered the sign-in screen with the gate green**.
    //
    //    And in production it is worse than a confused harness: a refresh that succeeds returns another distant
    //    expiry, which overflows again, which fires right away again. **A hot loop of
    //    renewals against the engine**, not a visible failure. The likelihood is not exotic: a
    //    session of more than 25 days is enough, which is what any «remember me» asks for.
    //
    //    ⇒ It is re-armed in stages. Each hop waits as much as fits, and when it expires it checks against the
    //      CLOCK —not against an accumulated counter— whether it is due; that way a suspended laptop does not
    //      shift the deadline either.
    const MAX_TIMEOUT_MS = 2_147_483_647
    const armar = (ms: number) => {
      timer = window.setTimeout(
        () => {
          if (cancelled) return
          const restante = deadline - REFRESH_MARGIN_MS - Date.now()
          if (restante > 0) return armar(Math.max(restante, REFRESH_FLOOR_MS))
          void (async () => {
            try {
              const res = await authApi.refresh()
              if (cancelled) return
              setSession({
                csrfToken: res.csrf_token,
                sessionId: res.session_id,
                expiresAt: res.expires_at,
              })
            } catch {
              // Deliberate, terminal silence: see the third guard above.
            }
          })()
        },
        Math.min(ms, MAX_TIMEOUT_MS),
      )
    }
    armar(delay)

    return () => {
      cancelled = true
      window.clearTimeout(timer)
    }
  }, [token, expiresAt, setSession])

  // The session leg every credential path shares: password, and the two
  // second-factor completions (code / recovery code / first-factor activation)
  // that hand back the same envelope.
  const adoptSession = useCallback(
    async (res: LoginResponse) => {
      const sequence = ++adoptionSequence.current
      // Disable the observer first so setSession cannot start a second GET.
      setLoginInFlight(true)
      const over = useSessionStore.getState().sessionId
      // A sign-in, whatever this tab held before: every other tab hears of it.
      setSession(
        {
          csrfToken: res.csrf_token,
          sessionId: res.session_id,
          expiresAt: res.expires_at,
        },
        { signIn: true },
      )
      // A sign-in over another live session: until whoami answers for this one, the cached
      // identity is the previous person's, and the routes, mounted again for the new
      // principal, must not paint under it.
      if (over !== null && over !== res.session_id)
        queryClient.removeQueries({ queryKey: queryKeys.whoami, exact: true })
      const generation = useSessionStore.getState().credentialGeneration
      const isCurrent = () =>
        adoptionSequence.current === sequence &&
        useSessionStore.getState().credentialGeneration === generation
      try {
        // This response belongs to the installed credential. The shared
        // client's refresh and 401 effects cannot act on a later credential.
        const principal = await authApi.whoami({
          sessionEffects: 'none',
          dispatchGuard: () => {
            if (!isCurrent())
              throw new DOMException('Session adoption ended.', 'AbortError')
          },
        })
        if (!isCurrent()) return
        // Learned before any read of the adopted principal is filed in the cache.
        useSessionStore.getState().setPrincipal(principalKey(principal))
        const guard = () => {
          if (!isCurrent())
            throw new DOMException('Session adoption ended.', 'AbortError')
        }
        const restored = await restoreTenant(principal, guard)
        if (!isCurrent()) return
        setActiveTenantStore(restored)
        restoredFor.current = principalKey(principal)
        // The login redirect reads this preference before the authenticated shell mounts.
        // Read it under the adopted credential, never from the previous user's store.
        useClientSettings.setState({
          startPage: CLIENT_SETTING_DEFAULTS.startPage,
        })
        const selected = useTenantStore.getState().activeTenant
        const tenant =
          selected &&
          (principal.superadmin ||
            principal.grants.some((g) => g.tenant === selected))
            ? selected
            : principal.grants[0]?.tenant
        if (principal.kind === 'user' && tenant && moduleOn('consoleviews')) {
          try {
            const state = await savedViewsApi.uiState({
              tenant,
              signal: AbortSignal.timeout(5000),
              sessionEffects: 'none',
              dispatchGuard: () => {
                if (!isCurrent())
                  throw new DOMException(
                    'Session adoption ended.',
                    'AbortError',
                  )
              },
            })
            if (!isCurrent()) return
            const raw = state.preferences?.['olivares.settings']
            const choice: unknown = raw
              ? JSON.parse(raw)?.state?.startPage
              : undefined
            const startPage =
              START_PAGE_IDS.find((id) => id === choice) ??
              CLIENT_SETTING_DEFAULTS.startPage
            useClientSettings.setState({ startPage })
          } catch {
            // Unavailable personal settings do not prevent sign-in; the default start page is.
          }
        }
        if (!isCurrent()) return
        queryClient.setQueryData(queryKeys.whoami, principal)
      } catch (error) {
        if (!isCurrent()) return
        if (error instanceof ApiError && error.isUnauthenticated)
          notifyUnauthorized()
        throw error
      } finally {
        // An earlier adoption must not enable the observer while the newer
        // adoption still owns its first whoami request.
        if (adoptionSequence.current === sequence) setLoginInFlight(false)
      }
    },
    [setSession, queryClient, setActiveTenantStore],
  )

  const login = useCallback(
    async (req: LoginRequest): Promise<LoginResult> => {
      const res = await authApi.login(req)
      if ('csrf_token' in res && res.csrf_token) {
        await adoptSession(res)
        return res
      }
      return res
    },
    [adoptSession],
  )

  const logout = useCallback(async () => {
    try {
      // The device deletion needs the current session; stop browser delivery before
      // revoking it so a shared device cannot receive this person's session names. A
      // browser that refuses must never keep the person from signing out.
      await disablePush().catch(() => undefined)
      await authApi.logout()
    } catch (error) {
      // A failed revocation must not look like logout: the cookie would sign the
      // operator back in on reload. A 401 confirms that the server session has ended.
      if (!(error instanceof ApiError && error.isUnauthenticated)) {
        if (error instanceof NetworkError) {
          const text = networkErrorText(t)
          toast.error(text.title, { description: text.description })
        } else toast.error(t('network.title'))
        return
      }
    }
    // Sign-out forgets every draft and terminal list; an ended session
    // (useSessionStore.ended) keeps only the tab's unsent draft; cookie recovery
    // that finds no session clears credentials only.
    // Clearing the session ends the principal, which empties the query client
    // (isolateCacheOnPrincipalChange) exactly as an expiry or a revocation does.
    clearSessionDrafts()
    clearSession()
    clearTenant()
  }, [clearSession, clearTenant, t])

  const tenantSaves = useRef(Promise.resolve())
  const setActiveTenant = useCallback(
    (tenant: string | null) => {
      if (
        !principal ||
        loginInFlight ||
        useSessionStore.getState().csrfToken !== token ||
        (tenant &&
          !principal.superadmin &&
          !grants.some((g) => g.tenant === tenant))
      )
        return
      setActiveTenantStore(tenant)
      // The choice is saved in consoleviews; with it off there is nothing to save, and no failure to report.
      if (principal.kind !== 'user' || !moduleOn('consoleviews')) return
      const generation = useSessionStore.getState().credentialGeneration
      const guard = credentialGuard(generation)
      tenantSaves.current = tenantSaves.current
        .then(async () => {
          const home = await tenantPreferenceHome(principal, guard)
          if (!home) return
          await savedViewsApi.saveUiState(
            {
              preferences: {
                'olivares.tenant': JSON.stringify({
                  state: { activeTenant: tenant },
                  version: 0,
                }),
              },
            },
            {
              // The choice lives in one fixed row of the person's (their first organization),
              // whichever organization the session is in: a declared cross-tenant write.
              tenant: home,
              crossTenant: true,
              signal: AbortSignal.timeout(5000),
              sessionEffects: 'none',
              dispatchGuard: guard,
            },
          )
        })
        .catch(() => {
          if (useSessionStore.getState().credentialGeneration === generation)
            toast.error(t('nav:personal.saveFailed'))
        })
    },
    [principal, grants, setActiveTenantStore, t, token, loginInFlight],
  )

  const can = useCallback(
    (permission: string, opts?: { tenant?: string | null }) =>
      rbacCan(permission, {
        principal,
        tenant: opts?.tenant !== undefined ? opts.tenant : activeTenant,
      }),
    [principal, activeTenant],
  )

  const status: AuthStatus = useMemo(() => {
    if (!ready) return 'loading'
    if (!token) return 'anonymous'
    if (whoami.isError) return 'error'
    if (principal) return 'authenticated'
    return 'loading'
  }, [ready, token, whoami.isError, principal])

  const value = useMemo<AuthContextValue>(
    () => ({
      status,
      principal,
      grants,
      activeTenant,
      activeRole: roleInTenant(principal, activeTenant),
      confinedWorkspace: confinedWorkspaceIn(principal, activeTenant),
      isSuperadmin: !!principal?.superadmin,
      isAuthenticated: !!principal,
      can,
      login,
      adoptSession,
      logout,
      setActiveTenant,
    }),
    [
      status,
      principal,
      grants,
      activeTenant,
      can,
      login,
      adoptSession,
      logout,
      setActiveTenant,
    ],
  )

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

// eslint-disable-next-line react-refresh/only-export-components
export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext)
  if (!ctx) throw new Error('useAuth must be used within <AuthProvider>')
  return ctx
}
