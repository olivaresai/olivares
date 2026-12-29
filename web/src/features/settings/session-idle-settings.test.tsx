// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'
import { SessionIdleSettings, sessionIdleApi } from './session-idle-settings'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    principal: { actor: 'user:admin' },
    isSuperadmin: true,
    can: () => true,
  }),
}))
afterEach(() => vi.restoreAllMocks())

it('sets the idle stop as boxed rows: a switch, then the minutes', async () => {
  vi.spyOn(sessionIdleApi, 'get').mockResolvedValue({ idle_stop_minutes: 0 })
  renderIntel(<SessionIdleSettings />)
  const group = await screen.findByRole('region', { name: 'Idle stop' })
  const stop = within(group).getByRole('switch', { name: 'Stop idle sessions' })
  const minutes = within(group).getByLabelText('Stop after minutes in idle')
  expect(stop).not.toBeChecked()
  expect(minutes).toHaveAccessibleDescription(/^Use 0 to turn off/)
  // On asks for the minutes; nothing is saved until they are valid.
  await userEvent.click(stop)
  expect(stop).toBeChecked()
  expect(minutes).toHaveValue(null)
  const disabledApply = screen.getByRole('button', { name: 'Apply' })
  expect(disabledApply).toBeDisabled()
  expect(disabledApply).toHaveAccessibleDescription(/^Use 0 to turn off/)
  await userEvent.click(stop)
  expect(minutes).toHaveValue(0)
  const enabledApply = screen.getByRole('button', { name: 'Apply' })
  expect(enabledApply).toBeEnabled()
  expect(enabledApply).not.toHaveAttribute('aria-describedby')
})

it('starts off and saves one instance-wide idle window with privileged mutation', async () => {
  vi.spyOn(sessionIdleApi, 'get').mockResolvedValue({ idle_stop_minutes: 0 })
  const save = vi
    .spyOn(sessionIdleApi, 'save')
    .mockResolvedValue({ idle_stop_minutes: 6 })
  renderIntel(<SessionIdleSettings />)
  const input = await screen.findByLabelText('Stop after minutes in idle')
  expect(input).toHaveValue(0)
  await userEvent.clear(input)
  await userEvent.type(input, '6')
  await userEvent.click(screen.getByRole('button', { name: 'Apply' }))
  await waitFor(() =>
    expect(save).toHaveBeenCalledWith(
      { idle_stop_minutes: 6 },
      expect.objectContaining({
        signal: expect.any(AbortSignal),
        dispatchGuard: expect.any(Function),
      }),
    ),
  )
  expect(input).toHaveValue(6)
})

it('says on the row that a value was not saved', async () => {
  vi.spyOn(sessionIdleApi, 'get').mockResolvedValue({ idle_stop_minutes: 0 })
  vi.spyOn(sessionIdleApi, 'save').mockRejectedValue(new Error('disk full'))
  renderIntel(<SessionIdleSettings />)
  const input = await screen.findByLabelText('Stop after minutes in idle')
  expect(screen.queryByRole('alert')).toBeNull()
  await userEvent.clear(input)
  await userEvent.type(input, '30')
  await userEvent.click(screen.getByRole('button', { name: 'Apply' }))
  expect(await screen.findByText('Not saved. Try again.')).toHaveAttribute(
    'role',
    'alert',
  )
  expect(input).toHaveValue(30)
})

// Nothing here promises a wake the engine does not do: the row follows the engine's contract.
it.each([true, false])(
  'says a message wakes a session only where the engine does it: %s',
  async (messageWakes) => {
    vi.spyOn(sessionIdleApi, 'get').mockResolvedValue({ idle_stop_minutes: 30 })
    renderIntel(<SessionIdleSettings messageWakes={messageWakes} />)
    await screen.findByRole('switch', { name: 'Stop idle sessions' })
    const row = screen.queryByText('Wake when someone writes')
    if (messageWakes) expect(row).toBeVisible()
    else expect(row).toBeNull()
  },
)
