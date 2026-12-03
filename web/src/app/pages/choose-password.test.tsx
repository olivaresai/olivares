// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Release gate J2.3: a person whose password an
// administrator typed chooses their own, and then works. The page runs here
// under the real AuthProvider and a real router, next to a console route that
// holds app-layout.tsx's guard verbatim; only the engine's answers are doubles.
// Measured on 26f1c44f: after the 204 the console went to / and straight back to
// /choose-password, and a reload kept the person there.
import { afterEach, expect, it, vi } from 'vitest'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Navigate,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import {
  cleanup,
  createTestQueryClient,
  renderIntel,
  screen,
  userEvent,
  waitFor,
} from '@/test/intel'
import { AuthProvider, useAuth } from '@/lib/auth/context'
import type { Whoami } from '@/lib/api/types'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'

const engine = vi.hoisted(() => ({
  whoami: vi.fn(),
  post: vi.fn(),
}))
vi.mock('@/lib/api/endpoints', async (original) => ({
  ...(await original<typeof import('@/lib/api/endpoints')>()),
  authApi: { whoami: engine.whoami },
}))
vi.mock('@/lib/api/client', async (original) => {
  const real = await original<typeof import('@/lib/api/client')>()
  return { ...real, http: { ...real.http, post: engine.post } }
})

import { ChoosePasswordPage } from './choose-password'

const TENANT = 't-people'
const luis = (mustChange: boolean): Whoami => ({
  kind: 'user',
  user_id: 'luis',
  actor: 'user:luis',
  display_name: 'Luis',
  superadmin: false,
  grants: [{ tenant: TENANT, role: 'viewer', permissions: [] }],
  ...(mustChange ? { password_change_required: true } : {}),
})

// app-layout.tsx's guard, verbatim: the console's shell sends a session that
// still holds a typed password to /choose-password.
function Console() {
  const { principal } = useAuth()
  if (principal?.password_change_required)
    return <Navigate to="/choose-password" replace />
  return <p>console</p>
}

function mount(at: string) {
  useSessionStore.setState({
    csrfToken: 'fixture-only-session',
    sessionId: 'fixture-only-session-id',
    expiresAt: null,
    ready: true,
  })
  useTenantStore.getState().setActiveTenant(TENANT)
  const qc = createTestQueryClient()
  qc.setDefaultOptions({
    queries: { retry: false, gcTime: Infinity, staleTime: Infinity },
  })
  const root = createRootRoute({
    component: () => (
      <AuthProvider>
        <Outlet />
      </AuthProvider>
    ),
  })
  const home = createRoute({
    getParentRoute: () => root,
    path: '/',
    component: Console,
  })
  const choose = createRoute({
    getParentRoute: () => root,
    path: '/choose-password',
    component: ChoosePasswordPage,
  })
  const router = createRouter({
    routeTree: root.addChildren([home, choose]),
    history: createMemoryHistory({ initialEntries: [at] }),
  })
  renderIntel(<RouterProvider router={router} />, { queryClient: qc })
  return router
}

afterEach(() => {
  cleanup()
  useSessionStore.getState().clear()
  useTenantStore.getState().clear()
  vi.clearAllMocks()
})

it('J2.3: after choosing their own password (204) the person reaches the console and stays there', async () => {
  engine.whoami.mockResolvedValue(luis(true))
  // The engine clears the mark in the same write as the new password.
  engine.post.mockImplementation(async (path: string) => {
    if (path === '/v1/account/password')
      engine.whoami.mockResolvedValue(luis(false))
    return undefined
  })
  const router = mount('/choose-password')

  await userEvent.type(
    await screen.findByLabelText('Current password'),
    'typed-by-admin-1',
  )
  await userEvent.type(
    screen.getByLabelText('New password'),
    'chosen-by-person-1',
  )
  await userEvent.type(
    screen.getByLabelText('Confirm new password'),
    'chosen-by-person-1',
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Save and continue' }),
  )

  expect(await screen.findByText('console')).toBeInTheDocument()
  expect(engine.post).toHaveBeenCalledWith('/v1/account/password', {
    current_password: 'typed-by-admin-1',
    new_password: 'chosen-by-person-1',
  })
  // No bounce: the console is still where the person is once everything settled.
  await new Promise((resolve) => setTimeout(resolve, 50))
  expect(router.state.location.pathname).toBe('/')
  expect(screen.queryByLabelText('Current password')).toBeNull()
})

it('J2.3: a reload of /choose-password once the password is their own opens the console', async () => {
  engine.whoami.mockResolvedValue(luis(false))
  const router = mount('/choose-password')

  expect(await screen.findByText('console')).toBeInTheDocument()
  await waitFor(() => expect(router.state.location.pathname).toBe('/'))
})

it('J2.3: while the typed password is held the page stays, and the console route sends the person back to it', async () => {
  engine.whoami.mockResolvedValue(luis(true))
  const router = mount('/')

  expect(await screen.findByLabelText('Current password')).toBeInTheDocument()
  expect(router.state.location.pathname).toBe('/choose-password')
  expect(screen.queryByText('console')).toBeNull()
})

// V12: a public single-card page is one sheet on the frame, the same one /login,
// /accept-invite and /pair draw, with its h1 and its form inside.
it('V12: the page is the one auth sheet on the frame, not a second kind of card', async () => {
  engine.whoami.mockResolvedValue(luis(true))
  mount('/choose-password')

  const field = await screen.findByLabelText('Current password')
  const sheets = document.querySelectorAll('[data-slot="auth-sheet"]')
  expect(sheets).toHaveLength(1)
  expect(sheets[0]).toContainElement(field)
  expect(sheets[0]).toContainElement(screen.getByRole('heading', { level: 1 }))
  expect(document.querySelector('[data-slot="card"]')).toBeNull()
})
