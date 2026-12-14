// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A control stored under Olivares AI Business that this build cannot enforce is refused: the
// administrator reads what it refuses and the two ways out on every page, and the lift lists
// what is stored before it asks for confirmation. Nothing is drawn for anyone else, nor where
// the edition enforces the control.
import { createTestQueryClient, mockAuth } from '@/test/intel'
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AuthContext, type AuthContextValue } from '@/lib/auth/context'
import type { RestrictionView } from './api'

const { calls } = vi.hoisted(() => ({
  calls: { list: vi.fn(), liftControl: vi.fn() },
}))
vi.mock('./api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./api')>()),
  restrictionsApi: calls,
}))

import { StoredControlsNotice } from './stored-controls-notice'

const toolPins: RestrictionView = {
  restriction: 'tool-pins',
  edition: 'business',
  edition_in_force: false,
  in_force: true,
  lifted: false,
  opens: [],
  scope: 'organization',
  stored: [{ kind: 'tool_pin', ref: 'github__create_issue' }],
  refusal: 'This tool’s definition no longer matches…',
}

const folders: RestrictionView = {
  restriction: 'folders',
  edition: 'engineer',
  edition_in_force: false,
  in_force: true,
  lifted: false,
  opens: [],
}

function renderNotice(admin = true) {
  const qc = createTestQueryClient()
  qc.setDefaultOptions({ queries: { retry: false } })
  const auth = mockAuth({
    activeTenant: 't1',
    activeRole: admin ? 'admin' : 'editor',
    can: () => admin,
  } as unknown as Partial<AuthContextValue>)
  return render(
    <QueryClientProvider client={qc}>
      <AuthContext.Provider value={auth}>
        <StoredControlsNotice />
      </AuthContext.Provider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('StoredControlsNotice', () => {
  it('tells the administrator what is refused and the two ways out', async () => {
    calls.list.mockResolvedValue({ restrictions: [folders, toolPins] })
    renderNotice()
    expect(
      await screen.findByText(
        /no longer matches the one this organization pinned is refused/,
      ),
    ).toBeInTheDocument()
    expect(
      screen.getByText(/install Olivares AI Business, or lift it/),
    ).toBeInTheDocument()
    // Folders have their own notice where folders are drawn: this one names stored controls only.
    expect(screen.getAllByRole('button', { name: 'Lift…' })).toHaveLength(1)
  })

  it('lists what is stored and lifts only on confirmation', async () => {
    calls.list.mockResolvedValue({ restrictions: [toolPins] })
    calls.liftControl.mockResolvedValue({
      ...toolPins,
      in_force: false,
      lifted: true,
    })
    renderNotice()
    await userEvent.click(await screen.findByRole('button', { name: 'Lift…' }))
    expect(await screen.findByText('github__create_issue')).toBeInTheDocument()
    expect(screen.getByText(/Pinned tool/)).toBeInTheDocument()
    expect(screen.getByText(/Nothing stored is deleted/)).toBeInTheDocument()
    expect(calls.liftControl).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'Lift' }))
    await waitFor(() => expect(calls.liftControl).toHaveBeenCalledTimes(1))
    expect(calls.liftControl.mock.calls[0][0]).toBe('tool-pins')
    expect(calls.liftControl.mock.calls[0][1]).toEqual(
      expect.objectContaining({ tenant: 't1' }),
    )
  })

  it('says the login posture lift clears the stored posture', async () => {
    const posture: RestrictionView = {
      restriction: 'login-posture',
      edition: 'business',
      edition_in_force: false,
      in_force: true,
      lifted: false,
      opens: [],
      scope: 'deployment',
      stored: [
        { kind: 'require_sso', ref: 'on' },
        { kind: 'network_allow_cidr', ref: '10.20.0.0/16' },
      ],
      refusal: 'Sign-in is open only to administrators…',
    }
    calls.list.mockResolvedValue({ restrictions: [posture] })
    renderNotice()
    await userEvent.click(await screen.findByRole('button', { name: 'Lift…' }))
    expect(await screen.findByText('10.20.0.0/16')).toBeInTheDocument()
    expect(
      screen.getByText(/The stored posture is cleared/),
    ).toBeInTheDocument()
    expect(screen.queryByText(/Nothing stored is deleted/)).toBeNull()
  })

  it('draws nothing where the edition enforces the control', async () => {
    calls.list.mockResolvedValue({
      restrictions: [{ ...toolPins, edition_in_force: true }],
    })
    const { container } = renderNotice()
    await waitFor(() => expect(calls.list).toHaveBeenCalled())
    expect(container).toBeEmptyDOMElement()
  })

  it('draws nothing when nothing stored is in force', async () => {
    calls.list.mockResolvedValue({
      restrictions: [{ ...toolPins, in_force: false, lifted: true }],
    })
    const { container } = renderNotice()
    await waitFor(() => expect(calls.list).toHaveBeenCalled())
    expect(container).toBeEmptyDOMElement()
  })

  it('reads nothing and draws nothing for someone who is not an administrator', () => {
    const { container } = renderNotice(false)
    expect(calls.list).not.toHaveBeenCalled()
    expect(container).toBeEmptyDOMElement()
  })
})
