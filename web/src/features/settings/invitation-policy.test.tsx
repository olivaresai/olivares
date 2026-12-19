// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'
import { InvitationPolicy, invitationPolicyApi } from './invitation-policy'
import signIn from './sign-in-settings.tsx?raw'
import access from '../console/console-access-tab.tsx?raw'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    principal: { actor: 'user:admin' },
    isSuperadmin: true,
    can: () => true,
  }),
}))
afterEach(() => vi.restoreAllMocks())

// Area 4954 row V5 (Administration): the invitations policy is a boxed group beside the console
// exposure, one row: how many days an invitation stays valid, 1 to 30.
it('shows the days an invitation stays valid as a boxed row of its own', async () => {
  vi.spyOn(invitationPolicyApi, 'get').mockResolvedValue({ ttl_days: 7 })
  renderIntel(<InvitationPolicy />)
  const group = await screen.findByRole('region', { name: 'Invitations' })
  const days = within(group).getByLabelText('Days an invitation stays valid')
  expect(days).toHaveValue(7)
  expect(days).toHaveAccessibleDescription(/^1 to 30 days/)
})

it('saves the window with the privileged mutation and keeps it', async () => {
  vi.spyOn(invitationPolicyApi, 'get').mockResolvedValue({ ttl_days: 7 })
  const save = vi
    .spyOn(invitationPolicyApi, 'save')
    .mockResolvedValue({ ttl_days: 14 })
  renderIntel(<InvitationPolicy />)
  const input = await screen.findByLabelText('Days an invitation stays valid')
  await userEvent.clear(input)
  await userEvent.type(input, '14')
  await userEvent.click(screen.getByRole('button', { name: 'Apply' }))
  await waitFor(() =>
    expect(save).toHaveBeenCalledWith(
      { ttl_days: 14 },
      expect.objectContaining({
        signal: expect.any(AbortSignal),
        dispatchGuard: expect.any(Function),
      }),
    ),
  )
  expect(input).toHaveValue(14)
})

it('offers Apply only for a whole number of days from 1 to 30', async () => {
  vi.spyOn(invitationPolicyApi, 'get').mockResolvedValue({ ttl_days: 7 })
  renderIntel(<InvitationPolicy />)
  const input = await screen.findByLabelText('Days an invitation stays valid')
  for (const bad of ['0', '31', '2.5']) {
    await userEvent.clear(input)
    await userEvent.type(input, bad)
    const apply = screen.getByRole('button', { name: 'Apply' })
    expect(apply).toBeDisabled()
    expect(apply).toHaveAccessibleDescription(/^1 to 30 days/)
    expect(input).toHaveAttribute('aria-invalid', 'true')
  }
  await userEvent.clear(input)
  await userEvent.type(input, '30')
  const apply = screen.getByRole('button', { name: 'Apply' })
  expect(apply).toBeEnabled()
  expect(apply).not.toHaveAttribute('aria-describedby')
})

it('sits in People › Administration after the console exposure, no longer in Sign-in settings (#4954 V5)', () => {
  const exposure = access.indexOf('<ConsoleExposure />')
  const policy = access.indexOf('<InvitationPolicy />')
  expect(exposure).toBeGreaterThan(-1)
  expect(policy).toBeGreaterThan(exposure)
  expect(signIn).not.toContain('<InvitationPolicy />')
  expect(signIn).not.toContain('<ConsoleExposure />')
})
