// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A SWITCH OF TENANT ENDS EVERYTHING OPENED IN THE PREVIOUS ONE.
//
// The signed-in shell belongs to one tenant: switching unmounts it, routed view, dialogs and all,
// so a form filled in tenant A cannot be submitted in B; and a write already asked in A (pressed
// offline, or waiting inside its mutation) is refused by the client, never sent to B. The view
// below is written as the console's ~170 recorded mutations are: it reads the tenant from nowhere,
// and its writes name none. The real client, the real tenant store and the console's query client
// decide.
import {
  QueryClientProvider,
  onlineManager,
  useMutation,
} from '@tanstack/react-query'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState, type ComponentProps, type ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from '@/components/ui/dialog'
import { http } from '@/lib/api/client'
import { tenantSession, jsonResponse } from '@/test/tenant-session'
import { createTestQueryClient } from '@/test/intel'
import { useTenantStore } from '@/stores/tenant'
import engineTools from '@/features/agentops/engine-tools.fixture.json'

const auth = vi.hoisted(() => ({
  status: 'authenticated',
  activeTenant: 'tenant-A' as string | null,
  grants: [{ tenant: 'tenant-A' }, { tenant: 'tenant-B' }],
  can: (_permission: string) => false,
}))
const gate = vi.hoisted(() => ({ wait: Promise.resolve() }))

/** A routed view as the recorded ones are written: no tenant read, none named on its writes. */
function ProbeView() {
  const [note, setNote] = useState('')
  const [open, setOpen] = useState(false)
  const save = useMutation({
    mutationFn: (body: string) => http.post('/v1/m/probe/form', { body }),
  })
  const archive = useMutation({
    mutationFn: async () => {
      await gate.wait
      return http.post('/v1/m/probe/archive', {})
    },
  })
  const confirm = useMutation({
    mutationFn: () => http.post('/v1/m/probe/dialog', {}),
  })
  return (
    <div data-testid="routed-content">
      <label>
        Note
        <input value={note} onChange={(e) => setNote(e.target.value)} />
      </label>
      <button type="button" onClick={() => save.mutate(note)}>
        Save note
      </button>
      <button type="button" onClick={() => archive.mutate()}>
        Archive
      </button>
      <button type="button" onClick={() => setOpen(true)}>
        Open dialog
      </button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <DialogTitle>Confirm probe</DialogTitle>
          <DialogDescription>
            Writes in the tenant it was opened in.
          </DialogDescription>
          <button type="button" onClick={() => confirm.mutate()}>
            Confirm
          </button>
        </DialogContent>
      </Dialog>
    </div>
  )
}

vi.mock('@tanstack/react-router', () => ({
  useRouterState: ({
    select,
  }: {
    select: (s: {
      location: { pathname: string; href: string }
      resolvedLocation: { href: string }
    }) => unknown
  }) =>
    select({
      location: { pathname: '/probe', href: '/probe' },
      resolvedLocation: { href: '/probe' },
    }),
  useNavigate: () => vi.fn(),
  useRouter: () => ({
    state: {
      location: { href: '/probe' },
      resolvedLocation: { href: '/probe' },
    },
  }),
  Outlet: () => <ProbeView />,
  Link: ({ children, to, ...props }: ComponentProps<'a'> & { to?: string }) => (
    <a href={to} {...props}>
      {children}
    </a>
  ),
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))
vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => ({
    isPending: false,
    data: { setup_required: false },
  }),
}))
vi.mock('./sidebar', () => ({
  Sidebar: () => <nav data-slot="sidebar" />,
  NavigationDrawer: () => null,
  PhoneNavigation: () => null,
}))
vi.mock('./topbar', () => ({ Topbar: () => <header data-slot="topbar" /> }))
vi.mock('./status-bar', () => ({ StatusBar: () => <footer /> }))
vi.mock('./command-menu', () => ({ CommandMenu: () => null }))
vi.mock('./shortcuts', () => ({ GlobalShortcuts: () => null }))
vi.mock('./session-notifications', () => ({ SessionNotifications: () => null }))
vi.mock('@/features/agent-tools/account-marks', () => ({
  AccountMarksProvider: ({ children }: { children: ReactNode }) => (
    <>{children}</>
  ),
}))
vi.mock('./destination-sections', () => ({ DestinationSections: () => null }))
vi.mock('./tenant-gate', () => ({
  TenantGate: ({ children }: { children: ReactNode }) => <>{children}</>,
}))
vi.mock('./title-gate', () => ({
  TitleGate: ({ children }: { children: ReactNode }) => <>{children}</>,
}))
vi.mock('@/features/navigation/permitted-visit', () => ({
  SettingsVisit: () => null,
}))
vi.mock('@/features/navigation/personal-navigation', () => ({
  usePersonalNavigation: () => null,
  PersonalNavigationProvider: ({ children }: { children: ReactNode }) => (
    <>{children}</>
  ),
}))

import { Toaster } from '@/components/ui/toaster'
import { AppLayout } from './app-layout'
import { TenantMovedNotice } from './tenant-moved-notice'

const session = tenantSession()

/** The shell in tenant-A, its engine-tools read answered, the probe view painted. */
async function shellInA() {
  session.answer((req) =>
    req.url === '/v1/m/sessions/tools' ? jsonResponse(engineTools) : undefined,
  )
  const client = createTestQueryClient()
  // As app/providers.tsx mounts them: the shell, and outside it the notice and the toaster.
  render(
    <QueryClientProvider client={client}>
      <AppLayout />
      <TenantMovedNotice />
      <Toaster />
    </QueryClientProvider>,
  )
  await screen.findByTestId('routed-content')
}

/** The person picks tenant-B: the store the client reads, and the session the shell reads. */
function switchToB() {
  auth.activeTenant = 'tenant-B'
  act(() => useTenantStore.getState().setActiveTenant('tenant-B'))
}

const probeWrites = () =>
  session.writes().filter((r) => r.url.startsWith('/v1/m/probe/'))

afterEach(() => {
  auth.activeTenant = 'tenant-A'
  gate.wait = Promise.resolve()
  onlineManager.setOnline(true)
})

describe('a switch of tenant', () => {
  it('unmounts a form filled in the previous tenant: nothing filled there is left to submit', async () => {
    const user = userEvent.setup()
    await shellInA()
    await user.type(screen.getByLabelText('Note'), 'filled in A')
    switchToB()
    expect(await screen.findByLabelText('Note')).toHaveValue('')
    expect(probeWrites()).toEqual([])
  })

  it('closes a dialog opened in the previous tenant', async () => {
    const user = userEvent.setup()
    await shellInA()
    await user.click(screen.getByRole('button', { name: 'Open dialog' }))
    expect(screen.getByRole('dialog', { name: 'Confirm probe' })).toBeVisible()
    switchToB()
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(probeWrites()).toEqual([])
  })

  it('refuses an inline action pressed offline in the previous tenant, never sending it to the next', async () => {
    const user = userEvent.setup()
    await shellInA()
    onlineManager.setOnline(false)
    await user.click(screen.getByRole('button', { name: 'Save note' }))
    switchToB()
    act(() => onlineManager.setOnline(true))
    await new Promise((r) => setTimeout(r, 50))
    expect(probeWrites()).toEqual([])
  })

  // The remount itself. The view that asked is gone and a new one stands in its
  // place; the mutation it left paused resumes, is refused, and the person is told.
  it('refuses a paused mutation resumed after the shell remounted in another tenant, and says so', async () => {
    const user = userEvent.setup()
    await shellInA()
    await user.type(screen.getByLabelText('Note'), 'filled in A')
    onlineManager.setOnline(false)
    await user.click(screen.getByRole('button', { name: 'Save note' }))
    switchToB()
    // A new view, mounted for tenant-B: what was filled in A is not in it.
    expect(await screen.findByLabelText('Note')).toHaveValue('')
    act(() => onlineManager.setOnline(true))
    expect(
      await screen.findByText(
        'This action was for tenant-A; you switched to tenant-B; nothing was sent.',
      ),
    ).toBeVisible()
    expect(probeWrites()).toEqual([])
  })

  it('refuses an action asked in the previous tenant that was still waiting inside its mutation', async () => {
    let release!: () => void
    gate.wait = new Promise<void>((r) => (release = r))
    const user = userEvent.setup()
    await shellInA()
    await user.click(screen.getByRole('button', { name: 'Archive' }))
    switchToB()
    release()
    await new Promise((r) => setTimeout(r, 50))
    expect(probeWrites()).toEqual([])
  })

  it('leaves the same actions working in the tenant switched to', async () => {
    const user = userEvent.setup()
    await shellInA()
    switchToB()
    const note = await screen.findByLabelText('Note')
    await user.type(note, 'filled in B')
    await user.click(screen.getByRole('button', { name: 'Save note' }))
    await user.click(screen.getByRole('button', { name: 'Archive' }))
    await waitFor(() =>
      expect(probeWrites()).toEqual([
        { method: 'POST', url: '/v1/m/probe/form', tenant: 'tenant-B' },
        { method: 'POST', url: '/v1/m/probe/archive', tenant: 'tenant-B' },
      ]),
    )
  })
})
