// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ONE RENDER HELPER. A test that renders a console view gets the
// query client, the signed-in principal and the route from here, through the real
// providers — not a QueryClient it builds by hand and a vi.mock of the app's own auth
// module that only knows the two fields the test thought of.
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { describe, expect, it, vi } from 'vitest'
import { useAuth } from '@/lib/auth/context'
import {
  createTestQueryClient,
  mockAuth,
  renderWithProviders,
  screen,
} from './intel'

function Who() {
  const { activeTenant, can, isSuperadmin } = useAuth()
  const role = can('catalog:entry:admin') ? 'admin' : 'reader'
  return <p>{`${activeTenant}:${role}:${isSuperadmin ? 'super' : 'member'}`}</p>
}

describe('renderWithProviders', () => {
  it('gives the view a query client that does not retry', async () => {
    const fail = vi.fn(async () => {
      throw new Error('down')
    })
    function Reads() {
      const q = useQuery({ queryKey: ['x'], queryFn: fail })
      return <p>{q.isError ? 'failed' : 'loading'}</p>
    }
    renderWithProviders(<Reads />)
    expect(await screen.findByText('failed')).toBeVisible()
    expect(fail).toHaveBeenCalledTimes(1)
  })

  it('uses the query client a test passes', () => {
    const queryClient = createTestQueryClient()
    function Same() {
      return <p>{useQueryClient() === queryClient ? 'same' : 'other'}</p>
    }
    renderWithProviders(<Same />, { queryClient })
    expect(screen.getByText('same')).toBeVisible()
  })

  it('signs in through the real auth context, a plain member by default', () => {
    renderWithProviders(<Who />, { auth: { activeTenant: 't1' } })
    expect(screen.getByText('t1:admin:member')).toBeVisible()
  })

  it('takes the principal a test describes', () => {
    renderWithProviders(<Who />, {
      auth: { activeTenant: 't2', can: () => false, isSuperadmin: true },
    })
    expect(screen.getByText('t2:reader:super')).toBeVisible()
  })
})

describe('mockAuth', () => {
  it('fills every field of the auth context, so a view never reads undefined', () => {
    const auth = mockAuth({ activeTenant: 't9' })
    expect(auth.activeTenant).toBe('t9')
    expect(auth.status).toBe('authenticated')
    expect(auth.grants).toEqual([])
    expect(auth.confinedWorkspace).toBeNull()
    expect(auth.can('anything')).toBe(true)
  })
})
