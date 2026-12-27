// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE FIRST DAY OF A PERSON WHO WAS GIVEN A PASSWORD. The engine refuses their every other
// request until they choose their own, and the console never sends a refused read again by
// itself (lib/api/query.ts). The shell asked for the tool table on its way to
// /choose-password, so the person came back to a console with no AI tool in it, and no
// session to start, until they reloaded the page. The shell, the page, the auth provider,
// the router, the API client and the query client are the console's own; the engine is a double.
import { useQuery } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Navigate,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'

// What the shell draws around the work has its own tests; only the work is drawn here.
vi.mock('@/components/layout/app-frame', () => ({
  AppFrame: ({ children }: { children: ReactNode }) => <main>{children}</main>,
}))
vi.mock('@/components/layout/session-notifications', () => ({
  SessionNotifications: () => null,
}))
vi.mock('@/components/layout/title-gate', () => ({
  TitleGate: ({ children }: { children: ReactNode }) => <>{children}</>,
}))
vi.mock('@/features/agent-tools/account-marks', () => ({
  AccountMarksProvider: ({ children }: { children: ReactNode }) => (
    <>{children}</>
  ),
}))
vi.mock('@/features/console/preferences-sync', () => ({
  PreferencesSync: ({ children }: { children: ReactNode }) => <>{children}</>,
}))
vi.mock('@/features/console/pane-widths-sync', () => ({
  PaneWidthsSync: () => null,
}))
vi.mock('@/features/navigation/permitted-visit', () => ({
  SettingsVisit: () => null,
  PermittedVisit: () => null,
}))
vi.mock('@/features/navigation/personal-navigation', () => ({
  usePersonalNavigation: () => null,
  PersonalNavigationProvider: ({ children }: { children: ReactNode }) => (
    <>{children}</>
  ),
}))

import { AppLayout } from '@/components/layout/app-layout'
import engineTools from '@/features/agentops/engine-tools.fixture.json'
import { createQueryClient } from '@/lib/api/query'
import { engineToolsQuery } from '@/lib/api/sessions/api'
import type { Whoami } from '@/lib/api/types'
import { AuthProvider, useAuth } from '@/lib/auth/context'
import { useSessionStore } from '@/stores/session'
import { cleanup, renderIntel, screen, userEvent } from '@/test/intel'
import { jsonResponse, tenantSession } from '@/test/tenant-session'
import { ChoosePasswordPage } from './choose-password'

const session = tenantSession()

const ana: Whoami = {
  kind: 'user',
  user_id: 'ana',
  actor: 'user:ana',
  display_name: 'Ana',
  superadmin: false,
  grants: [
    {
      tenant: 'tenant-A',
      role: 'member',
      permissions: ['sessions:live:read', 'sessions:run:read'],
    },
  ],
}

/** The engine while Ana's account holds a password someone else typed, and once it holds
 * Ana's own (core/api passwordChangeAllows). Returns the requests it refused meanwhile. */
function engine(): string[] {
  const refused: string[] = []
  let typed = true
  session.answer(({ method, url }) => {
    if (url === '/v1/server-info') return jsonResponse({ edition: 'community' })
    if (url === '/v1/auth/whoami')
      return jsonResponse({
        ...ana,
        ...(typed ? { password_change_required: true } : {}),
      })
    if (method === 'POST' && url === '/v1/account/password') {
      typed = false
      return new Response(null, { status: 204 })
    }
    if (typed) {
      refused.push(url)
      return jsonResponse(
        {
          error: {
            code: 'password_change_required',
            message: 'Choose your own password first.',
          },
        },
        403,
      )
    }
    return url === '/v1/m/sessions/tools'
      ? jsonResponse(engineTools)
      : undefined
  })
  return refused
}

/** A view of the shell: it reads the tools as the status bar and the AI tools page do. */
function Work() {
  const { activeTenant } = useAuth()
  const tools = useQuery(engineToolsQuery(activeTenant))
  if (tools.isError) return <p>AI tools not read</p>
  return <p>{tools.data?.map((tool) => tool.name).join(', ')}</p>
}

/** The console as Ana's sign-in leaves it: on Sessions, under the shell. */
function openConsole() {
  useSessionStore.setState({
    csrfToken: 'fixture-only-session',
    sessionId: 'fixture-only-session-id',
    expiresAt: null,
    ready: true,
  })
  const root = createRootRoute({
    component: () => (
      <AuthProvider>
        <Outlet />
      </AuthProvider>
    ),
  })
  const shell = createRoute({
    getParentRoute: () => root,
    id: 'app',
    component: AppLayout,
  })
  const start = createRoute({
    getParentRoute: () => shell,
    path: '/',
    component: () => <Navigate to={'/sessions' as never} replace />,
  })
  const sessions = createRoute({
    getParentRoute: () => shell,
    path: '/sessions',
    component: Work,
  })
  const choose = createRoute({
    getParentRoute: () => root,
    path: '/choose-password',
    component: ChoosePasswordPage,
  })
  const router = createRouter({
    routeTree: root.addChildren([shell.addChildren([start, sessions]), choose]),
    history: createMemoryHistory({ initialEntries: ['/sessions'] }),
  })
  // The console's own client: the rule about refused reads lives in it.
  renderIntel(<RouterProvider router={router} />, {
    queryClient: createQueryClient(),
  })
}

afterEach(() => {
  cleanup()
  useSessionStore.getState().clear()
})

it('has the AI tools as soon as the person has chosen their own password, without a reload', async () => {
  const refused = engine()
  openConsole()

  await userEvent.type(
    await screen.findByLabelText('Current password'),
    'typed-by-admin-1',
  )
  await userEvent.type(screen.getByLabelText('New password'), 'chosen-by-ana-1')
  await userEvent.type(
    screen.getByLabelText('Confirm new password'),
    'chosen-by-ana-1',
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Save and continue' }),
  )

  expect(await screen.findByText(/Claude Code/)).toBeInTheDocument()
  // Nothing the shell reads was asked while the engine refuses it, so nothing is left refused.
  expect(refused).toEqual([])
})
