// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// the `?tab=` seam on the control console.
//
// This console owns the source→scope bindings, so it is where the access map sends an
// operator who has just seen a least-privilege finding. The tab used to be local state
// seeded at 'people': the link arrived and the operator landed on the wrong surface, which
// is the same "leads nowhere" the map itself suffered from.
//
// ⚠ — the tab names below are the SEAM's, not the map's routing. The map sends a
// `scoped_grant` edge to ?tab=bindings (NOT to roles — that is the unrelated RBAC
// system), and sends a pending finding NOWHERE at all, because the engine does not say
// which of its three conditions is unresolved.
//
// The eleven tabs are stubbed on purpose — what is under test is WHICH tab a URL selects,
// not what any tab renders. Mounting the real ones would drag in their API mocks and make
// this case fail for reasons that have nothing to do with the seam.
//
// THE SPY IS CAPTURED, and that is the whole point of this edit. This file used to
// mock `useNavigate: () => vi.fn()`, minting a FRESH mock on every call, so nothing the view
// navigated to could ever be observed. Measured: deleting the URL write from setTab
// (console-view.tsx) left the ENTIRE web suite — 164 files, 1644 tests — green. The seam was
// documented, shipped, and pinned by nothing.
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useEffect as reactUseEffect, useState as reactUseState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { PageActionsProvider } from '@/components/ui/page-actions'
import { clippingAncestors } from '@/test/clipping'
import { stubViewportWidth } from '@/test/viewport'
import './i18n'

const navigate = vi.fn()
// useValidatedUrlState follows the location, so the mock has to be able to MOVE
// it: a stub that always answers '' would wipe the tab the URL just seeded
// (observability.test.tsx). Listeners let a later router navigation
// re-render the still-mounted Console — the N2 defect initialTab() missed.
const routerState = vi.hoisted(() => ({
  listeners: new Set<() => void>(),
}))
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => navigate,
  useRouterState: ({ select }: { select: (s: unknown) => unknown }) => {
    const [, force] = reactUseState(0)
    reactUseEffect(() => {
      const fn = () => force((n) => n + 1)
      routerState.listeners.add(fn)
      return () => {
        routerState.listeners.delete(fn)
      }
    }, [])
    return select({
      location: {
        pathname: window.location.pathname,
        searchStr: window.location.search,
      },
    })
  },
  // No RouterProvider in this test: the shared Tabs strip consults useRouter, and the real
  // hook answers undefined here (console-tab-scroll-restoration R2, 2026-09-06).
  useRouter: () => undefined,
}))

function setSearchStr(next: string) {
  window.history.replaceState(
    null,
    '',
    `${window.location.pathname}${next}${window.location.hash}`,
  )
  for (const fn of routerState.listeners) fn()
}

// Each factory is written out in full: vi.mock is hoisted above every top-level
// binding, so a shared helper is not in scope by the time it runs.
vi.mock('./people-tab', () => ({
  PeopleTab: () => <div>PeopleTab mounted</div>,
}))
// The agents stub DECLARES A VERB, which the others do not: the real tab fills the
// header's primary slot through `PagePrimaryAction` (agents-tab.tsx), and that verb is
// the one a phone reaches through the disclosure. A stub with no control leaves the
// control row empty, the disclosure unrendered, and the phone case untestable here.
vi.mock('./agents-tab', async () => {
  const { PagePrimaryAction } = await import('@/components/ui/page-actions')
  return {
    AgentsTab: () => (
      <>
        <div>AgentsTab mounted</div>
        <PagePrimaryAction>
          <button type="button">New agent</button>
        </PagePrimaryAction>
      </>
    ),
  }
})
vi.mock('./scopes-tab', () => ({
  ScopesTab: () => <div>ScopesTab mounted</div>,
}))
vi.mock('./roles-tab', () => ({ RolesTab: () => <div>RolesTab mounted</div> }))
vi.mock('./console-access-tab', () => ({
  ConsoleAccessTab: () => <div>ConsoleAccessTab mounted</div>,
}))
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

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ can: () => true, confinedWorkspace: null }),
}))
vi.mock('@/features/extensions', async (original) => {
  const actual = await original<typeof import('@/features/extensions')>()
  return {
    ...actual,
    PANEL_EXTENSIONS: { ...actual.PANEL_EXTENSIONS, consoleAccess: undefined },
  }
})

function renderAt(search: string) {
  window.history.replaceState({}, '', `/console${search}`)
  return render(<ConsoleView />)
}

beforeEach(() => {
  window.history.replaceState({}, '', '/console')
  navigate.mockClear()
})

describe('ConsoleView — ?tab= deep link', () => {
  it('sends ?tab=roles to Rules › Permissions for a tenant administrator, keeping the rest of the address', () => {
    // One navigation: roles and delegation are Rules › Permissions' for a tenant
    // administrator; Administration keeps them only for a delegated (workspace) one.
    renderAt('?tab=roles&focus=svc_pool')
    expect(screen.queryByText('RolesTab mounted')).toBeNull()
    expect(screen.queryByRole('tablist')).toBeNull()
    expect(navigate).toHaveBeenCalledTimes(1)
    const arg = navigate.mock.calls[0]![0] as {
      to: string
      search: (p: Record<string, unknown>) => Record<string, unknown>
      replace: boolean
      hash: unknown
    }
    expect(arg).toMatchObject({
      to: '/permissions',
      replace: true,
      hash: 'delegation',
    })
    expect(arg.search({ tab: 'roles', focus: 'svc_pool' })).toEqual({
      focus: 'svc_pool',
      tab: 'policies',
    })
  })

  it('opens the source-bindings surface the access map actually links to (?tab=bindings)', () => {
    renderAt('?tab=bindings')
    expect(screen.getByText('BindingsTab mounted')).toBeInTheDocument()
  })

  it('falls back to Console access with no tab parameter, for a system administrator', () => {
    // Non-firing direction: a seam that honoured ANY value would pass the cases above
    // while breaking every plain visit to /console. People › Administration opens on who
    // reaches the console ( V5).
    renderAt('')
    expect(screen.getByText('ConsoleAccessTab mounted')).toBeInTheDocument()
  })

  it('falls back to Console access for a tab that does not exist', () => {
    // An unknown value must not render an empty shell — the operator gets the default
    // surface, not a blank console.
    renderAt('?tab=not-a-tab')
    expect(screen.getByText('ConsoleAccessTab mounted')).toBeInTheDocument()
  })

  it('puts the tab strip on the same line as the title', () => {
    // Header 48 + one 36 px title+tabs row + thead ≈ first tbody ≤ 136.
    // A gap-6 stack of title then tabs then content is what measured y=272.
    renderAt('?tab=agents')
    const chrome = screen
      .getByRole('tablist')
      .closest('[data-slot="work-chrome"]')
    expect(chrome).toBeTruthy()
    expect(chrome).toContainElement(screen.getByRole('heading', { level: 1 }))
  })

  /**
   * ⛔ THE PANEL IS PAINTED AND UNTOUCHABLE WHEN THE ROW CLIPS IT. The chrome row was
   *    `h-9 … overflow-hidden` and the disclosure opens its panel `absolute top-full`
   *    INSIDE it: measured at 390×844, the panel's box ran y 98→136 inside a row that
   *    ended at 100, `elementFromPoint` at its centre answered a `th`, and New agent —
   *    the verb this screen exists for — could not be pressed. `aria-expanded` was true
   *    and the panel carried no `hidden` class, which is all the round-3 oracle asked.
   *
   *    The provider is what a phone really has: `AppLayout` mounts it, and without it the
   *    tab's verb renders inside the tab instead of in the header. The walk is over
   *    CLASSES because jsdom loads no stylesheet (`@/test/clipping`); the computed
   *    overflow and the hit test are measured by `code-r4/probe/panel.mjs`.
   */
  it('phone: nothing between the open panel and the page clips it', async () => {
    const user = userEvent.setup()
    stubViewportWidth(390)
    window.history.replaceState({}, '', '/console?tab=agents')
    render(
      <PageActionsProvider>
        <ConsoleView />
      </PageActionsProvider>,
    )
    const toggle = await screen.findByTestId('page-actions-toggle')
    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    const panel = document.querySelector(
      '[data-slot="page-actions"]',
    ) as HTMLElement
    // Joined, so a failure NAMES the element that cut the panel on its one line.
    expect(clippingAncestors(panel).join(' | ')).toBe('')
    expect(
      within(panel).getByRole('button', { name: 'New agent' }),
    ).toBeInTheDocument()
    stubViewportWidth(1440)
  })

  it.each([
    ['access', 'ConsoleAccessTab mounted'],
    ['agents', 'AgentsTab mounted'],
    ['scopes', 'ScopesTab mounted'],
    ['bindings', 'BindingsTab mounted'],
    ['secrets', 'SecretsTab mounted'],
    ['connections', 'ConnectionsTab mounted'],
    ['connectors', 'ConnectorsTab mounted'],
    ['wsConnectors', 'WorkspaceConnectorsTab mounted'],
  ] as const)('opens ?tab=%s', (id, mounted) => {
    renderAt(`?tab=${id}`)
    expect(screen.getByText(mounted)).toBeInTheDocument()
    expect(screen.getAllByRole('tab')).toHaveLength(8)
  })
})

describe('ConsoleView — URL drives the mounted selection', () => {
  it('follows a later router navigation without remounting', () => {
    // THE N2 DEFECT: initialTab() seeded useState once. A later ?tab= change
    // with Console still mounted left the old panel on screen.
    const { unmount } = renderAt('?tab=agents')
    expect(screen.getByText('AgentsTab mounted')).toBeInTheDocument()
    expect(screen.queryByText('ScopesTab mounted')).toBeNull()

    act(() => setSearchStr('?tab=scopes'))
    expect(screen.getByText('ScopesTab mounted')).toBeInTheDocument()
    expect(screen.queryByText('AgentsTab mounted')).toBeNull()

    act(() => setSearchStr('?tab=secrets'))
    expect(screen.getByText('SecretsTab mounted')).toBeInTheDocument()
    expect(screen.queryByText('ScopesTab mounted')).toBeNull()
    unmount()
  })

  it('clears an invalid tab with replace, preserving unrelated search', () => {
    renderAt('?tab=not-a-tab&focus=svc_pool')
    expect(screen.getByText('ConsoleAccessTab mounted')).toBeInTheDocument()
    expect(navigate).toHaveBeenCalledTimes(1)
    const arg = navigate.mock.calls[0]![0] as {
      search: (p: Record<string, unknown>) => Record<string, unknown>
      replace: boolean
      resetScroll: boolean
    }
    expect(arg.replace).toBe(true)
    expect(arg.resetScroll).toBe(false)
    expect(arg.search({ tab: 'not-a-tab', focus: 'svc_pool' })).toEqual({
      tab: undefined,
      focus: 'svc_pool',
    })
  })
})

describe('ConsoleView — the URL follows a manual tab change', () => {
  it('writes the new tab, REPLACING the history entry rather than pushing one', async () => {
    // `replace: true` is not decoration: the console has six tabs, and pushing an entry
    // per click turns Back into a walk through them instead of a way out of the view.
    const user = userEvent.setup()
    renderAt('')
    await user.click(screen.getByRole('tab', { name: /bindings/i }))

    expect(navigate).toHaveBeenCalledTimes(1)
    const arg = navigate.mock.calls[0]![0] as {
      search: (p: Record<string, unknown>) => Record<string, unknown>
      replace: boolean
      resetScroll: boolean
    }
    expect(arg.replace).toBe(true)
    expect(arg.search({})).toEqual({ tab: 'bindings' })
    // And OUT of scroll restoration: a tab switch is not a page change. Without this the
    // router wrote a stale cached scrollLeft back onto the tab strip after render and
    // scrolled the window to the top (console-tab-scroll-restoration, 2026-09-06).
    expect(arg.resetScroll).toBe(false)
    expect((navigate.mock.calls[0]![0] as { hash?: unknown }).hash).toBe(true)
  })

  it('PRESERVES the parameters already on the URL instead of clearing them', async () => {
    // The updater is a function for exactly this reason. Returning a bare `{tab}` would
    // silently drop every other consumer's query state on the first tab click.
    const user = userEvent.setup()
    renderAt('?tab=agents')
    await user.click(screen.getByRole('tab', { name: /secrets/i }))

    const arg = navigate.mock.calls[0]![0] as {
      search: (p: Record<string, unknown>) => Record<string, unknown>
    }
    expect(arg.search({ focus: 'svc_pool', tab: 'agents' })).toEqual({
      focus: 'svc_pool',
      tab: 'secrets',
    })
  })

  it('does NOT navigate on the initial deep-linked render', async () => {
    // Non-firing direction: a seam that wrote the URL while reading it would fight the
    // caller's own navigation and could loop.
    renderAt('?tab=bindings')
    expect(navigate).not.toHaveBeenCalled()
  })
})

// The Secrets tab holds the secrets agents use and who they are granted
// to, above the deployment's store.
describe('ConsoleView — the Secrets tab', () => {
  it('holds the secrets that agents use and the store', () => {
    renderAt('?tab=secrets')
    expect(screen.getByText('AgentSecretsSection mounted')).toBeInTheDocument()
    expect(screen.getByText('SecretsTab mounted')).toBeInTheDocument()
  })
})
