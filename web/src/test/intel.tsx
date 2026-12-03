// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The console's test render helpers. i18n is initialized globally by
// src/test/setup.ts, so components render real English copy.
//
// renderWithProviders is the one way to render a view: a query
// client that never retries (or the one the test passes), the signed-in principal
// through the REAL auth context (`auth`, filled by mockAuth), and the route of the fake
// router (`route`, for a file that mocks '@tanstack/react-router' with
// fakeRouterModule()). Prefer it to a hand-built QueryClient and to a vi.mock of
// '@/lib/auth/context'; src/test/test-hygiene.census.test.ts holds both counts down.
//
// renderIntel adds what the intelligence kit needs: a TooltipProvider for
// HashChip / IntegrityBadge tooltips and the page-actions host AppLayout mounts.
import { queryKeys, TenantStampedMutationCache } from '@/lib/api/query'
import type { ReactElement, ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, type RenderOptions } from '@testing-library/react'
import { PageActionsProvider } from '@/components/ui/page-actions'
import { TooltipProvider } from '@/components/ui/tooltip'
import type { Whoami } from '@/lib/api/types'
import { AuthContext, type AuthContextValue } from '@/lib/auth/context'
import { fakeRouter } from './fake-router'

/** A query client that never retries — tests resolve/throw once, deterministically. */
export function createTestQueryClient(): QueryClient {
  return new QueryClient({
    // As the console's: every mutation stamped with the tenant it was asked in.
    mutationCache: new TenantStampedMutationCache(),
    defaultOptions: {
      queries: { retry: false, gcTime: 0, staleTime: 0 },
      mutations: { retry: false },
    },
  })
}

/** Seed the real server-info query with the edition of a licensed test server. */
export function withTestLicense(
  client: QueryClient,
  edition: 'community' | 'engineer' | 'business',
): QueryClient {
  // A lazy edition slot subscribes after its module loads. Keep the supplied answer
  // available even when the rest of this test client collects unused queries immediately.
  client.setQueryDefaults(queryKeys.serverInfo, { gcTime: Infinity })
  client.setQueryData(queryKeys.serverInfo, {
    edition: 'enterprise',
    licensed_edition: edition,
    license: { status: edition === 'community' ? 'expired' : 'valid' },
  })
  return client
}

function Wrapper({
  children,
  queryClient,
}: {
  children: ReactNode
  queryClient: QueryClient
}) {
  return (
    <QueryClientProvider client={queryClient}>
      <TooltipProvider delayDuration={0}>
        {/* The same host AppLayout mounts, so a view under test puts its tab's verb
            in the page header here exactly as it does in the console. Without it the
            verb would render in place and a test would prove the wrong DOM. */}
        <PageActionsProvider>{children}</PageActionsProvider>
      </TooltipProvider>
    </QueryClientProvider>
  )
}

/** A user principal with no grants. Each test supplies its session assurance. */
export function testUserPrincipal(userId: string, aal: number): Whoami {
  return {
    kind: 'user',
    user_id: userId,
    actor: userId,
    display_name: userId,
    superadmin: false,
    grants: [],
    aal,
  }
}

/**
 * A whole auth context value: a signed-in tenant member who may do everything, with
 * no superadmin flag, role or workspace confinement unless the test gives them.
 */
export function mockAuth(
  overrides: Partial<AuthContextValue> = {},
): AuthContextValue {
  return {
    status: 'authenticated',
    principal: null,
    grants: [],
    activeTenant: 'demo',
    activeRole: null,
    confinedWorkspace: null,
    isSuperadmin: false,
    isAuthenticated: true,
    can: () => true,
    login: async () => {
      throw new Error('mockAuth: give the test its own login')
    },
    adoptSession: async () => {},
    logout: async () => {},
    setActiveTenant: () => {},
    ...overrides,
  }
}

export interface ProvidersOptions extends Omit<RenderOptions, 'wrapper'> {
  /** The principal, through the real auth context. Without it the view is not
   *  signed in through this helper (a file that still mocks the auth module works). */
  auth?: Partial<AuthContextValue>
  /** The fake router's URL; the file mocks '@tanstack/react-router' with
   *  fakeRouterModule(). */
  route?: string
  queryClient?: QueryClient
}

export function renderWithProviders(
  ui: ReactElement,
  { auth, route, queryClient, ...rest }: ProvidersOptions = {},
) {
  const client = queryClient ?? createTestQueryClient()
  const value = auth ? mockAuth(auth) : null
  if (route !== undefined) fakeRouter.reset(route)
  return render(ui, {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>
        {value ? (
          <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
        ) : (
          children
        )}
      </QueryClientProvider>
    ),
    ...rest,
  })
}

export function renderIntel(
  ui: ReactElement,
  opts: {
    queryClient?: QueryClient
    /** The principal, through the real auth context, as renderWithProviders takes it. */
    auth?: Partial<AuthContextValue>
  } & Omit<RenderOptions, 'wrapper'> = {},
) {
  const { queryClient = createTestQueryClient(), auth, ...rest } = opts
  const value = auth ? mockAuth(auth) : null
  return render(ui, {
    wrapper: ({ children }) => (
      <Wrapper queryClient={queryClient}>
        {value ? (
          <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
        ) : (
          children
        )}
      </Wrapper>
    ),
    ...rest,
  })
}

/**
 * A ready auth value for `vi.mock('@/lib/auth/context', () => ({ useAuth: () => ... }))`.
 * `can` allows everything by default; pass `{ can: () => false }` to assert that a
 * write action is gated. Keep this inline-spreadable (no external refs) so it can be
 * used inside a hoisted vi.mock factory.
 */
export const DEFAULT_AUTH = {
  status: 'authenticated' as const,
  principal: { superadmin: true, grants: [] } as unknown,
  grants: [] as unknown[],
  activeTenant: 'demo',
  activeRole: 'owner',
  isSuperadmin: true,
  isAuthenticated: true,
  can: () => true,
  login: async () => {},
  logout: async () => {},
  setActiveTenant: () => {},
}

export {
  act,
  cleanup,
  configure,
  createEvent,
  fireEvent,
  logRoles,
  prettyDOM,
  render,
  renderHook,
  screen,
  waitFor,
  waitForElementToBeRemoved,
  within,
  type RenderOptions,
  type RenderResult,
} from '@testing-library/react'
export { default as userEvent } from '@testing-library/user-event'
