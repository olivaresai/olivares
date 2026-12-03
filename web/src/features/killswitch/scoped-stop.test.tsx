// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A9 row 9.2: the console stops one person's, one group's, one provider's or one node's
// sessions, with the reference the engine needs and the reason the review reads.
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient } from '@/test/intel'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (p: string) => p === 'governance:killswitch:admin',
    activeTenant: 't1',
  }),
}))

import { consoleApi } from '@/features/console/api'
import { useTenantStore } from '@/stores/tenant'
import { killswitchApi } from './api'
import { StopScopedAction } from './engage-card'
import type { KillSwitchDTO } from './types'

function renderAction() {
  const qc = createTestQueryClient()
  render(
    <QueryClientProvider client={qc}>
      <StopScopedAction />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  useTenantStore.setState({ activeTenant: 't1' })
  vi.spyOn(consoleApi, 'listMembers').mockResolvedValue({ items: [] } as never)
})
afterEach(() => vi.restoreAllMocks())

describe('the scoped stop of sessions', () => {
  it('stops one node’s sessions with its name and the reason', async () => {
    const engage = vi
      .spyOn(killswitchApi, 'engage')
      .mockResolvedValue({ id: 'ks-9', scope_kind: 'node' } as KillSwitchDTO)
    const user = userEvent.setup()
    renderAction()
    await user.click(screen.getByRole('button', { name: /stop sessions of/i }))
    const dialog = await screen.findByRole('dialog')
    const confirm = within(dialog).getByRole('button', {
      name: /stop these sessions/i,
    })
    // No reference, no stop: the engine refuses a scoped stop without one.
    expect(confirm).toBeDisabled()
    await user.click(within(dialog).getByRole('radio', { name: 'Node' }))
    expect(
      within(dialog).getByText(/the name of the node the sessions run on/i),
    ).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText(/reference/i), ' node-7 ')
    await user.type(within(dialog).getByLabelText(/reason/i), 'disk leak')
    await user.click(confirm)
    expect(engage).toHaveBeenCalledWith(
      {
        scope_kind: 'node',
        scope_ref: 'node-7',
        reason: 'disk leak',
      },
      { tenant: 't1' },
    )
  })

  it('offers the four subjects and starts with a person', async () => {
    const user = userEvent.setup()
    renderAction()
    await user.click(screen.getByRole('button', { name: /stop sessions of/i }))
    const dialog = await screen.findByRole('dialog')
    const radios = within(dialog).getAllByRole('radio')
    expect(radios.map((r) => r.textContent)).toEqual([
      'Person',
      'Group',
      'Provider',
      'Node',
    ])
    expect(
      within(dialog).getByRole('radio', { name: 'Person' }),
    ).toHaveAttribute('aria-checked', 'true')
  })
})
