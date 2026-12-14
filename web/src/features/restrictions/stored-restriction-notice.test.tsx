// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A restriction stored under an edition keeps holding without its license: the administrator
// reads what is in force and the two ways out, and the lift says what opens and to whom before
// it asks for confirmation. Under the edition nothing is drawn.
import { createTestQueryClient, mockAuth } from '@/test/intel'
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AuthContext, type AuthContextValue } from '@/lib/auth/context'
import type { RestrictionView } from './api'

const { calls } = vi.hoisted(() => ({
  calls: { get: vi.fn(), lift: vi.fn() },
}))
vi.mock('./api', () => ({ restrictionsApi: calls }))

import { StoredRestrictionNotice } from './stored-restriction-notice'

const inForce: RestrictionView = {
  restriction: 'folders',
  edition: 'engineer',
  edition_in_force: false,
  in_force: true,
  lifted: false,
  opens: [
    {
      kind: 'folder',
      ref: 'res-accounting',
      name: 'accounting',
      people: [{ user_id: 'u-nora', name: 'Nora Diaz', access: 'work' }],
    },
  ],
}

function renderNotice(kind: 'folders' | 'providers' = 'folders') {
  const qc = createTestQueryClient()
  qc.setDefaultOptions({ queries: { retry: false } })
  const auth = mockAuth({
    activeTenant: 't1',
    activeRole: 'admin',
    can: () => true,
  } as unknown as Partial<AuthContextValue>)
  return render(
    <QueryClientProvider client={qc}>
      <AuthContext.Provider value={auth}>
        <StoredRestrictionNotice kind={kind} />
      </AuthContext.Provider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('StoredRestrictionNotice', () => {
  it('tells the administrator what is in force and the two ways out', async () => {
    calls.get.mockResolvedValue(inForce)
    renderNotice()
    expect(
      await screen.findByText(/Folders stay restricted as they were/),
    ).toBeInTheDocument()
    expect(
      screen.getByText(/install the license, or lift the restriction/),
    ).toBeInTheDocument()
    expect(calls.get).toHaveBeenCalledWith('folders', expect.anything())
  })

  it('says what opens and to whom, and lifts only on confirmation', async () => {
    calls.get.mockResolvedValue(inForce)
    calls.lift.mockResolvedValue({
      ...inForce,
      in_force: false,
      lifted: true,
    })
    renderNotice()
    await userEvent.click(await screen.findByRole('button', { name: 'Lift…' }))
    expect(await screen.findByText(/Nora Diaz \(work\)/)).toBeInTheDocument()
    expect(
      screen.getByText(/only installing it restores the restriction/),
    ).toBeInTheDocument()
    expect(calls.lift).not.toHaveBeenCalled()
    await userEvent.click(
      screen.getByRole('button', { name: 'Lift for the organization' }),
    )
    await waitFor(() => expect(calls.lift).toHaveBeenCalledTimes(1))
    expect(calls.lift.mock.calls[0][0]).toBe('folders')
    expect(calls.lift.mock.calls[0][1]).toEqual(
      expect.objectContaining({ tenant: 't1' }),
    )
    expect(
      await screen.findByText(/An administrator lifted the folder restriction/),
    ).toBeInTheDocument()
  })

  it('draws nothing under the edition', async () => {
    calls.get.mockResolvedValue({
      ...inForce,
      restriction: 'providers',
      edition: 'business',
      edition_in_force: true,
    })
    const { container } = renderNotice('providers')
    await waitFor(() => expect(calls.get).toHaveBeenCalled())
    expect(container).toBeEmptyDOMElement()
  })

  it('draws nothing when no stored restriction is in force', async () => {
    calls.get.mockResolvedValue({ ...inForce, in_force: false, opens: [] })
    const { container } = renderNotice()
    await waitFor(() => expect(calls.get).toHaveBeenCalled())
    expect(container).toBeEmptyDOMElement()
  })
})
