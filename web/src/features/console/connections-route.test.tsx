// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { act, cleanup, render, screen } from '@testing-library/react'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  redirect,
  RouterProvider,
} from '@tanstack/react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ROUTE_ALIASES } from '@/features/registry'
import { AuthContext } from '@/lib/auth/context'
import { mockAuth } from '@/test/intel'
import './i18n'

vi.mock('./agents-tab', () => ({
  AgentsTab: () => <div>AgentsTab mounted</div>,
}))
vi.mock('./console-access-tab', () => ({
  ConsoleAccessTab: () => <div>ConsoleAccessTab mounted</div>,
}))
vi.mock('./scopes-tab', () => ({
  ScopesTab: () => <div>ScopesTab mounted</div>,
}))
vi.mock('./roles-tab', () => ({
  RolesTab: () => <div>RolesTab mounted</div>,
}))
vi.mock('./agent-secrets-section', () => ({
  AgentSecretsSection: () => <div>AgentSecretsSection mounted</div>,
}))
vi.mock('./secrets-tab', () => ({
  SecretsTab: () => <div>SecretsTab mounted</div>,
}))
vi.mock('./connectors-tab', () => ({
  ConnectorsTab: () => <div>ConnectorsTab mounted</div>,
}))

// The Business build's Connections fill. connections-tab reads its slot once, when its module
// loads, so the fill is in the mock itself; the Community build's empty slot is
// connections-tab.test.tsx's case.
vi.mock('@/features/edition-slots', () => ({
  EDITION_SLOTS: {
    Connections: () => <div>BusinessConnections mounted</div>,
    SourceScopeTabs: {
      Bindings: () => <div>BindingsTab mounted</div>,
      WorkspaceConnectors: () => <div>WorkspaceConnectorsTab mounted</div>,
    },
  },
}))

const serverInfo = vi.hoisted(() => ({
  info: {
    isSuccess: true,
    isError: false,
    data: { edition: 'community' } as {
      edition?: string
      licensed_edition?: string
    },
  },
}))
vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => serverInfo.info,
}))

let tenantAdmin = true
let systemAdmin = true
vi.mock('@/features/extensions', async (original) => {
  const actual = await original<typeof import('@/features/extensions')>()
  return {
    ...actual,
    PANEL_EXTENSIONS: { ...actual.PANEL_EXTENSIONS, consoleAccess: undefined },
  }
})

import ConsoleView from './console-view'

function holds(edition: string, licensed?: string) {
  serverInfo.info = {
    isSuccess: true,
    isError: false,
    data: {
      edition,
      ...(licensed ? { licensed_edition: licensed } : {}),
    },
  }
}

function makeRouter(initialEntries: string[]) {
  const rootRoute = createRootRoute({ component: () => <Outlet /> })
  const consoleRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: '/console',
    validateSearch: (raw: Record<string, unknown>) => ({
      tab: typeof raw.tab === 'string' ? raw.tab : undefined,
    }),
    component: () => <ConsoleView />,
  })
  const aliases = ROUTE_ALIASES.filter((a) => a.to === '/console')
  const aliasRoutes = aliases.map((a) =>
    createRoute({
      getParentRoute: () => rootRoute,
      path: a.from,
      beforeLoad: () => {
        throw redirect({
          to: a.to as never,
          search: ((prev: Record<string, unknown>) => ({
            ...prev,
            ...a.search,
          })) as never,
          hash: a.hash ?? true,
          replace: true,
        })
      },
    }),
  )
  return createRouter({
    routeTree: rootRoute.addChildren([consoleRoute, ...aliasRoutes]),
    history: createMemoryHistory({ initialEntries }),
    scrollRestoration: true,
  })
}

async function mount(initialEntries: string[]) {
  const router = makeRouter(initialEntries)
  const auth = mockAuth({
    can: (permission: string) =>
      permission === 'system:admin'
        ? systemAdmin
        : permission !== 'tenant:admin' || tenantAdmin,
    isSuperadmin: systemAdmin,
    confinedWorkspace: null,
  })
  await act(async () => {
    render(
      <AuthContext.Provider value={auth}>
        <RouterProvider router={router} />
      </AuthContext.Provider>,
    )
  })
  return router
}

afterEach(() => {
  tenantAdmin = true
  systemAdmin = true
  holds('community')
  window.localStorage.clear()
  window.history.replaceState(null, '', '/')
})

describe('Administration > Connections (/connections)', () => {
  it('reaches the Connections tab from /connections and names Olivares AI Business in Community', async () => {
    holds('community')
    const router = await mount(['/connections'])

    expect(router.state.location.pathname).toBe('/console')
    expect(router.state.location.searchStr).toContain('tab=connections')
    expect(screen.getByRole('tab', { name: 'Connections' })).toHaveAttribute(
      'aria-selected',
      'true',
    )
    expect(
      screen.getByRole('heading', { level: 2, name: 'Connections' }),
    ).toBeInTheDocument()
    const note = screen.getByRole('status')
    expect(note).toHaveAttribute('data-slot', 'edition-note')
    expect(note).toHaveTextContent(
      /Registering connections and granting them is part of Olivares AI Business\./,
    )
  })

  it('names Olivares AI Business under an Olivares AI Engineer license too', async () => {
    holds('business', 'engineer')
    const router = await mount(['/connections'])

    expect(router.state.location.pathname).toBe('/console')
    expect(router.state.location.searchStr).toContain('tab=connections')
    expect(screen.getByRole('tab', { name: 'Connections' })).toHaveAttribute(
      'aria-selected',
      'true',
    )
    expect(screen.queryByText('BusinessConnections mounted')).toBeNull()
    const note = screen.getByRole('status')
    expect(note).toHaveAttribute('data-slot', 'edition-note')
    expect(note).toHaveTextContent(/Olivares AI Business/)
  })

  it('mounts the Business Connections surface when licensed for Olivares AI Business', async () => {
    holds('business', 'business')
    await mount(['/connections'])

    expect(screen.getByRole('tab', { name: 'Connections' })).toHaveAttribute(
      'aria-selected',
      'true',
    )
    expect(screen.getByText('BusinessConnections mounted')).toBeInTheDocument()
  })

  it('leaves Connections out of the strip where it opens nothing, and keeps it where it opens', async () => {
    holds('business', 'engineer')
    await mount(['/console?tab=agents'])
    expect(screen.getByRole('tab', { name: 'Connectors' })).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Connections' })).toBeNull()
    cleanup()

    holds('business', 'business')
    await mount(['/console?tab=agents'])
    expect(screen.getByRole('tab', { name: 'Connections' })).toBeInTheDocument()
    cleanup()

    // Not a setting this person can open, whatever the license.
    systemAdmin = false
    await mount(['/console?tab=agents'])
    expect(screen.queryByRole('tab', { name: 'Connections' })).toBeNull()
  })

  it('tells a non-system administrator that Connections is a setting of the whole installation', async () => {
    systemAdmin = false
    await mount(['/connections'])

    expect(screen.getByRole('tab', { name: 'Connections' })).toHaveAttribute(
      'aria-selected',
      'true',
    )
    expect(screen.getByRole('status')).toHaveAttribute(
      'data-slot',
      'system-admin-only',
    )
  })
})
