// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  createMemoryHistory,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { beforeEach, expect, it, vi } from 'vitest'

vi.mock('@/lib/api/client', () => ({
  http: { post: vi.fn().mockResolvedValue(undefined) },
}))

const transport = vi.hoisted(
  (): {
    unavailable: boolean
    pending: boolean
    attempts: number
    error: unknown
  } => ({
    unavailable: true,
    pending: false,
    attempts: 0,
    error: new Error('Shell chunk transport fixture'),
  }),
)
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    // Fail the import transport, retaining the installed router's real lazy
    // component, route matching, pending state and error boundary.
    lazyRouteComponent: (
      importer: () => Promise<Record<string, () => ReactNode>>,
      name: string,
    ) =>
      actual.lazyRouteComponent(async () => {
        transport.attempts++
        // A chunk still on the wire: the import never settles.
        if (transport.pending) await new Promise(() => {})
        if (transport.unavailable) throw transport.error
        return importer()
      }, name),
  }
})
vi.mock('@/components/layout/app-layout', async () => {
  const { Outlet } = await import('@tanstack/react-router')
  return {
    AppLayout: () => (
      <>
        <p>Shell ready</p>
        <Outlet />
      </>
    ),
  }
})
vi.mock('./pages/settings', () => ({
  SettingsPage: () => <p>Settings screen</p>,
}))

beforeEach(() => {
  vi.resetModules()
  transport.unavailable = true
  transport.pending = false
  transport.attempts = 0
  transport.error = new Error('Shell chunk transport fixture')
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
})

it.each([
  ['Error', new Error('Shell chunk transport fixture')],
  ['string', 'private transport detail'],
  ['object', { message: 'private transport detail' }],
])(
  'offers translated recovery and reloads the document after a shell import throws an %s',
  async (_, error) => {
    transport.error = error
    const { routeTree } = await import('./routes')
    const user = userEvent.setup()
    const reload = vi.fn()
    const realLocation = window.location
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: { ...realLocation, reload },
    })
    try {
      const router = createRouter({
        routeTree,
        history: createMemoryHistory({
          initialEntries: ['/settings?tab=profile'],
        }),
        defaultPendingMs: 0,
        defaultPendingMinMs: 0,
      })
      await router.load()
      render(<RouterProvider router={router} />)
      expect(
        await screen.findByRole('heading', { name: 'This view crashed' }),
      ).toBeInTheDocument()
      expect(screen.queryByText('Settings screen')).not.toBeInTheDocument()
      expect(screen.getByRole('alert')).toHaveTextContent('This view crashed')
      expect(
        screen.queryByText(
          /private transport detail|Shell chunk transport fixture/,
        ),
      ).not.toBeInTheDocument()
      await user.tab()
      expect(screen.getByRole('button', { name: 'Retry' })).toHaveFocus()
      await user.keyboard('{Enter}')
      expect(reload).toHaveBeenCalledTimes(1)
      expect(transport.attempts).toBe(1)
      expect(router.state.location.href).toBe('/settings?tab=profile')
    } finally {
      Object.defineProperty(window, 'location', {
        configurable: true,
        value: realLocation,
      })
      vi.restoreAllMocks()
    }
  },
)

// What a cold load of a page waits for is one round of code, not one after another: the shell,
// the permission gate and the page itself are asked for at once.
it("asks for a page's code while the gate around it is still on the wire", async () => {
  transport.unavailable = false
  let arrive = () => {}
  const onTheWire = new Promise<void>((resolve) => {
    arrive = resolve
  })
  const pageAsked = vi.fn()
  vi.doMock('@/components/layout/require-permission', async () => {
    await onTheWire
    return {
      RequirePermission: ({ children }: { children: ReactNode }) => (
        <>{children}</>
      ),
    }
  })
  vi.doMock('@/features/sessions/session-race-route', () => {
    pageAsked()
    return { RaceAwareSessionsView: () => <p>Sessions page</p> }
  })
  try {
    const { routeTree } = await import('./routes')
    const router = createRouter({
      routeTree,
      history: createMemoryHistory({ initialEntries: ['/sessions'] }),
    })
    const loaded = router.load()
    await vi.waitFor(() => {
      expect(pageAsked).toHaveBeenCalledTimes(1)
      expect(transport.attempts).toBe(1)
    })
    arrive()
    await loaded
  } finally {
    arrive()
    vi.doUnmock('@/components/layout/require-permission')
    vi.doUnmock('@/features/sessions/session-race-route')
  }
})

// The public pages a person meets once are their own chunks (routes.tsx): they have no shell
// around them, so the page itself shows that it is loading and, when its chunk cannot load,
// the translated recovery instead of a blank screen.
const PUBLIC_PAGES = [
  '/setup',
  '/accept-invite',
  '/choose-password',
  '/trust',
  '/pair',
]

it.each(PUBLIC_PAGES)('shows a loading state while %s loads', async (path) => {
  transport.pending = true
  const { routeTree } = await import('./routes')
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: [path] }),
    defaultPendingMs: 0,
    defaultPendingMinMs: 0,
  })
  render(<RouterProvider router={router} />)
  expect(await screen.findByRole('status')).toBeInTheDocument()
  expect(transport.attempts).toBeGreaterThan(0)
})

it.each(PUBLIC_PAGES)(
  'offers recovery and reloads when %s cannot load its chunk',
  async (path) => {
    transport.error = new Error(
      'Failed to fetch dynamically imported module: http://127.0.0.1/assets/a.js',
    )
    const { routeTree } = await import('./routes')
    const user = userEvent.setup()
    const reload = vi.fn()
    const realLocation = window.location
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: { ...realLocation, reload },
    })
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
    try {
      const router = createRouter({
        routeTree,
        history: createMemoryHistory({ initialEntries: [path] }),
        defaultPendingMs: 0,
        defaultPendingMinMs: 0,
      })
      await router.load()
      render(<RouterProvider router={router} />)
      expect(
        await screen.findByRole('heading', { name: 'This view crashed' }),
      ).toBeInTheDocument()
      // The router reloads once by itself the first time a module is not found (keyed by the
      // message in sessionStorage); what this test holds is that Retry reloads too.
      reload.mockClear()
      await user.click(screen.getByRole('button', { name: 'Retry' }))
      expect(reload).toHaveBeenCalledTimes(1)
    } finally {
      Object.defineProperty(window, 'location', {
        configurable: true,
        value: realLocation,
      })
      errorSpy.mockRestore()
    }
  },
)
