// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// N2 — URL drives the mounted Console selection. These tests use the REAL
// @tanstack/react-router (memory history, scrollRestoration as in app/router.tsx)
// so a later navigate()/Back/Forward while ConsoleView stays mounted is the same
// mechanism a browser uses. Tab panels are stubbed: the seam under test is which
// panel a URL selects, not what any panel renders.
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
  type AnyRouter,
} from '@tanstack/react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import './i18n'

vi.mock('./people-tab', () => ({
  PeopleTab: () => <div>PeopleTab mounted</div>,
}))
vi.mock('./agents-tab', () => ({
  AgentsTab: () => <div>AgentsTab mounted</div>,
}))
vi.mock('./console-access-tab', () => ({
  ConsoleAccessTab: () => <div>ConsoleAccessTab mounted</div>,
}))
vi.mock('./scopes-tab', () => ({
  ScopesTab: () => <div>ScopesTab mounted</div>,
}))
vi.mock('./roles-tab', () => ({ RolesTab: () => <div>RolesTab mounted</div> }))
// An installation under Olivares AI Business: every tab opens here (connections-route.test.tsx
// holds the strip below it).
vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => ({
    isSuccess: true,
    isError: false,
    data: { edition: 'business', licensed_edition: 'business' },
  }),
}))
// The sourcescope tabs are its edition's (features/edition-slots.ts): stubbed where they mount.
vi.mock('@/features/edition-slots', async (importOriginal) => ({
  EDITION_SLOTS: {
    ...(await importOriginal<typeof import('@/features/edition-slots')>())
      .EDITION_SLOTS,
    Connections: () => <div>BusinessConnections mounted</div>,
    SourceScopeTabs: {
      Bindings: () => <div>BindingsTab mounted</div>,
      WorkspaceConnectors: () => <div>WorkspaceConnectorsTab mounted</div>,
    },
  },
}))
vi.mock('./agent-secrets-section', () => ({
  AgentSecretsSection: () => <div>AgentSecretsSection mounted</div>,
}))
vi.mock('./secrets-tab', () => ({
  SecretsTab: () => <div>SecretsTab mounted</div>,
}))
vi.mock('./connections-tab', () => ({
  ConnectionsTab: () => <div>ConnectionsTab mounted</div>,
}))
vi.mock('./mcp-gateway-tab', () => ({
  MCPGatewayTab: () => <div>MCPGatewayTab mounted</div>,
}))
vi.mock('./connectors-tab', () => ({
  ConnectorsTab: () => <div>ConnectorsTab mounted</div>,
}))
vi.mock('./api-keys-tab', () => ({
  ApiKeysTab: () => <div>ApiKeysTab mounted</div>,
}))
vi.mock('./license-page', () => ({
  LicenseTab: () => <div>LicenseTab mounted</div>,
}))

import ConsoleView from './console-view'

/** A tenant administrator by default; a test that needs a delegated (workspace) admin flips it.
 * A system administrator too, who alone is offered Console access ( V5).*/
let tenantAdmin = true
let systemAdmin = true
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (permission: string) =>
      permission === 'system:admin'
        ? systemAdmin
        : permission !== 'tenant:admin' || tenantAdmin,
    confinedWorkspace: null,
  }),
}))
vi.mock('@/features/extensions', async (original) => {
  const actual = await original<typeof import('@/features/extensions')>()
  return {
    ...actual,
    PANEL_EXTENSIONS: { ...actual.PANEL_EXTENSIONS, consoleAccess: undefined },
  }
})

/** What Administration still holds for a tenant administrator, in tab order. */
const ALL_TABS = [
  ['access', 'ConsoleAccessTab mounted'],
  ['agents', 'AgentsTab mounted'],
  ['scopes', 'ScopesTab mounted'],
  ['bindings', 'BindingsTab mounted'],
  ['secrets', 'SecretsTab mounted'],
  ['connections', 'ConnectionsTab mounted'],
  ['connectors', 'ConnectorsTab mounted'],
  ['wsConnectors', 'WorkspaceConnectorsTab mounted'],
] as const

function locationOf(router: AnyRouter) {
  const loc = router.state.location
  return {
    pathname: loc.pathname,
    search: loc.searchStr,
    hash: loc.hash,
    href: loc.href,
  }
}

/** Resolves once the router has emitted `onRendered` for this path (+ optional search). */
function rendered(
  router: AnyRouter,
  pathname: string,
  searchIncludes?: string,
) {
  return new Promise<void>((resolve) => {
    const unsubscribe = router.subscribe('onRendered', (event) => {
      const loc = event.toLocation
      if (loc.pathname !== pathname) return
      if (searchIncludes && !loc.searchStr.includes(searchIncludes)) return
      unsubscribe()
      resolve()
    })
  })
}

function makeRouter(initialEntries: string[]) {
  const rootRoute = createRootRoute({ component: () => <Outlet /> })
  const consoleRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: '/console',
    validateSearch: (raw: Record<string, unknown>) => ({
      tab: typeof raw.tab === 'string' ? raw.tab : undefined,
      focus: typeof raw.focus === 'string' ? raw.focus : undefined,
    }),
    component: () => <ConsoleView />,
  })
  const homeRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: '/',
    component: () => <h1>home</h1>,
  })
  // The places that now own the tabs Administration used to repeat.
  // MCP & skills' alias for the old MCP gateway tab is the app routes' (TAB_ALIASES).
  const owners = ['/identity', '/settings', '/permissions'].map((path) =>
    createRoute({
      getParentRoute: () => rootRoute,
      path,
      component: () => <h1>{path}</h1>,
    }),
  )
  return createRouter({
    routeTree: rootRoute.addChildren([consoleRoute, homeRoute, ...owners]),
    history: createMemoryHistory({ initialEntries }),
    scrollRestoration: true,
  })
}

async function mount(initialEntries: string[]) {
  const router = makeRouter(initialEntries)
  await act(async () => {
    render(<RouterProvider router={router} />)
  })
  return router
}

afterEach(() => {
  tenantAdmin = true
  systemAdmin = true
  window.history.replaceState(null, '', '/')
})

describe('ConsoleView — mounted URL continuity (real router)', () => {
  it('follows PUSH ?tab=scopes then ?tab=secrets while still mounted; Back/Forward match', async () => {
    const router = await mount(['/console?tab=agents'])
    expect(screen.getByText('AgentsTab mounted')).toBeInTheDocument()
    expect(screen.getAllByRole('tab')).toHaveLength(ALL_TABS.length)

    let done = rendered(router, '/console', 'tab=scopes')
    await act(async () => {
      await router.navigate({
        to: '/console',
        search: { tab: 'scopes' },
      } as never)
      await done
    })
    expect(screen.getByText('ScopesTab mounted')).toBeInTheDocument()
    expect(screen.queryByText('AgentsTab mounted')).toBeNull()
    expect(locationOf(router).search).toContain('tab=scopes')

    done = rendered(router, '/console', 'tab=secrets')
    await act(async () => {
      await router.navigate({
        to: '/console',
        search: { tab: 'secrets' },
      } as never)
      await done
    })
    expect(screen.getByText('SecretsTab mounted')).toBeInTheDocument()
    expect(screen.queryByText('ScopesTab mounted')).toBeNull()

    done = rendered(router, '/console', 'tab=scopes')
    await act(async () => {
      router.history.back()
      await done
    })
    expect(screen.getByText('ScopesTab mounted')).toBeInTheDocument()
    expect(locationOf(router).search).toContain('tab=scopes')

    done = rendered(router, '/console', 'tab=agents')
    await act(async () => {
      router.history.back()
      await done
    })
    expect(screen.getByText('AgentsTab mounted')).toBeInTheDocument()
    expect(locationOf(router).search).toContain('tab=agents')

    done = rendered(router, '/console', 'tab=scopes')
    await act(async () => {
      router.history.forward()
      await done
    })
    expect(screen.getByText('ScopesTab mounted')).toBeInTheDocument()

    done = rendered(router, '/console', 'tab=secrets')
    await act(async () => {
      router.history.forward()
      await done
    })
    expect(screen.getByText('SecretsTab mounted')).toBeInTheDocument()
  })

  it('user tab clicks REPLACE, so Back leaves the view instead of walking tabs', async () => {
    const user = userEvent.setup()
    const router = await mount(['/', '/console?tab=agents'])
    expect(screen.getByText('AgentsTab mounted')).toBeInTheDocument()

    let done = rendered(router, '/console', 'tab=scopes')
    await user.click(screen.getByRole('tab', { name: /workspaces/i }))
    await act(() => done)
    expect(screen.getByText('ScopesTab mounted')).toBeInTheDocument()

    done = rendered(router, '/console', 'tab=bindings')
    await user.click(screen.getByRole('tab', { name: /source bindings/i }))
    await act(() => done)
    expect(screen.getByText('BindingsTab mounted')).toBeInTheDocument()

    done = rendered(router, '/')
    await act(async () => {
      router.history.back()
      await done
    })
    expect(screen.getByRole('heading', { name: 'home' })).toBeInTheDocument()
    expect(screen.queryByRole('tablist')).toBeNull()
    expect(locationOf(router).pathname).toBe('/')
  })

  it('preserves unrelated search and hash across a user tab click', async () => {
    const user = userEvent.setup()
    const router = await mount(['/console?tab=agents&focus=svc_pool#panel-x'])
    expect(screen.getByText('AgentsTab mounted')).toBeInTheDocument()
    expect(
      locationOf(router).hash === '#panel-x' ||
        locationOf(router).hash === 'panel-x',
    ).toBe(true)

    const done = rendered(router, '/console', 'tab=secrets')
    await user.click(screen.getByRole('tab', { name: /secrets/i }))
    await act(() => done)
    expect(screen.getByText('SecretsTab mounted')).toBeInTheDocument()
    const loc = locationOf(router)
    expect(loc.search).toContain('tab=secrets')
    expect(loc.search).toContain('focus=svc_pool')
    expect(loc.hash === '#panel-x' || loc.hash === 'panel-x').toBe(true)
  })

  it('invalid ?tab= falls back to the first tab (Access), clears only tab, keeps unrelated search/hash, does not loop', async () => {
    const router = await mount([
      '/console?tab=not-a-tab&focus=svc_pool#panel-x',
    ])
    await act(async () => {})
    expect(screen.getByText('ConsoleAccessTab mounted')).toBeInTheDocument()
    const loc = locationOf(router)
    expect(loc.search).not.toContain('tab=not-a-tab')
    expect(loc.search).toContain('focus=svc_pool')
    expect(loc.hash === '#panel-x' || loc.hash === 'panel-x').toBe(true)
    // Cleanup is a replace: staying on /console, not bouncing through another entry.
    expect(loc.pathname).toBe('/console')
    expect(screen.getAllByRole('tab')).toHaveLength(ALL_TABS.length)
  })

  it.each(ALL_TABS)(
    'router PUSH to ?tab=%s selects that panel while Console stays mounted',
    async (id, mounted) => {
      const router = await mount(['/console'])
      expect(screen.getByText('ConsoleAccessTab mounted')).toBeInTheDocument()
      const done = rendered(router, '/console', `tab=${id}`)
      await act(async () => {
        await router.navigate({
          to: '/console',
          search: { tab: id },
        } as never)
        await done
      })
      expect(screen.getByText(mounted)).toBeInTheDocument()
      expect(screen.getAllByRole('tab')).toHaveLength(ALL_TABS.length)
    },
  )
})

describe('ConsoleView — tabs another place owns (0.5 Admin fold)', () => {
  it('offers a tenant administrator no tab that People & groups, License or MCP & skills holds', async () => {
    await mount(['/console'])
    const names = screen.getAllByRole('tab').map((tab) => tab.textContent)
    for (const gone of [
      'People',
      'Identity provider',
      'Roles',
      'API keys',
      'Edition',
      'MCP gateway',
    ])
      expect(names).not.toContain(gone)
  })

  it('opens on Access, then the tabs a small team needs first: agents, secrets and connectors', async () => {
    await mount(['/console'])
    const names = screen.getAllByRole('tab').map((tab) => tab.textContent)
    expect(names.slice(0, 4)).toEqual([
      'Access',
      'Agents',
      'Secrets',
      'Connectors',
    ])
    expect(screen.getByText('ConsoleAccessTab mounted')).toBeInTheDocument()
  })

  it('offers Access to a system administrator only: anyone else opens on Agents, and a link to it too', async () => {
    systemAdmin = false
    try {
      const router = await mount(['/console?tab=access'])
      const names = screen.getAllByRole('tab').map((tab) => tab.textContent)
      expect(names).not.toContain('Access')
      expect(screen.getByText('AgentsTab mounted')).toBeInTheDocument()
      expect(screen.queryByText('ConsoleAccessTab mounted')).toBeNull()
      expect(locationOf(router).pathname).toBe('/console')
    } finally {
      systemAdmin = true
    }
  })

  // Each lands on the page that holds it now, at the anchor that page gives it, or with
  // the old anchor where the page gives none (People, the edition).
  it.each([
    ['people', '/identity', '', 'panel-x'],
    ['sso', '/settings', 'section=signIn', 'single-sign-on'],
    ['roles', '/permissions', 'tab=policies', 'delegation'],
    ['apiKeys', '/settings', 'section=signIn', 'api-keys'],
    ['license', '/settings', 'section=edition', 'panel-x'],
  ])(
    'sends an old ?tab=%s link to %s with its other query, replacing the entry',
    async (tab, pathname, owned, hash) => {
      const router = await mount([
        '/',
        `/console?tab=${tab}&focus=svc_pool#panel-x`,
      ])
      await act(async () => {})
      const loc = locationOf(router)
      expect(loc.pathname).toBe(pathname)
      if (owned) expect(loc.search).toContain(owned)
      expect(loc.search).toContain('focus=svc_pool')
      expect(loc.search).not.toContain(`tab=${tab}`)
      expect(loc.hash === `#${hash}` || loc.hash === hash).toBe(true)
      // A replace: Back returns where the link was followed from, not to the old address.
      const done = rendered(router, '/')
      await act(async () => {
        router.history.back()
        await done
      })
      expect(locationOf(router).pathname).toBe('/')
    },
  )

  it('keeps an old ?tab=people address for a principal not (yet) answered as a tenant administrator', async () => {
    // The Business authority answers after the first render: clearing the tab as refused
    // would lose the link before the redirect could follow it.
    // A delegated administrator, who is not a system administrator either.
    tenantAdmin = false
    systemAdmin = false
    const router = await mount(['/console?tab=people&focus=svc_pool'])
    await act(async () => {})
    expect(screen.getByText('AgentsTab mounted')).toBeInTheDocument()
    expect(locationOf(router).pathname).toBe('/console')
    expect(locationOf(router).search).toContain('tab=people')
  })

  it('keeps Roles & delegation in Administration for a workspace (delegated) administrator', async () => {
    tenantAdmin = false
    const router = await mount(['/console?tab=roles'])
    await act(async () => {})
    expect(screen.getByText('RolesTab mounted')).toBeInTheDocument()
    expect(locationOf(router).pathname).toBe('/console')
    expect(screen.getByRole('tab', { name: /^roles$/i })).toBeInTheDocument()
  })
})
