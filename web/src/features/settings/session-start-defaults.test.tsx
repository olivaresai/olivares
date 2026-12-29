// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// dev V3 (CONCEPT §4.11, capture 73): Settings › New sessions also holds the permission
// a new session starts under and whether it works on a new branch. The permission is the
// same choice as Settings › Permissions (one stored value); the form reads both.
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const auth = vi.hoisted(() => ({ runAdmin: true }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (permission: string) =>
      permission !== 'sessions:run:admin' || auth.runAdmin,
  }),
}))
import { renderIntel } from '@/test/intel'
import { CLIENT_SETTING_DEFAULTS, useClientSettings } from './preferences'
import { SessionStartDefaults } from './session-defaults-settings'

beforeEach(() => {
  auth.runAdmin = true
  useClientSettings.setState({ ...CLIENT_SETTING_DEFAULTS })
})

describe('Settings › New sessions: how a session starts', () => {
  it('shows the usual permission and says what it does', async () => {
    renderIntel(<SessionStartDefaults />)
    const permission = await screen.findByRole('combobox', {
      name: 'Default permission',
    })
    expect(permission).toHaveTextContent('Edit files and run commands')
    expect(
      screen.getByText(
        'Reads, edits files and runs commands without asking. Other tools are refused.',
      ),
    ).toBeVisible()
  })

  it('keeps the chosen permission where Settings › Permissions and the form read it', async () => {
    const user = userEvent.setup()
    renderIntel(<SessionStartDefaults />)
    await user.click(
      await screen.findByRole('combobox', { name: 'Default permission' }),
    )
    await user.click(await screen.findByRole('option', { name: 'Supervised' }))
    expect(useClientSettings.getState().defaultPermission).toBe('supervised')
    expect(
      screen.getByText('Asks before every action that is not a read.'),
    ).toBeVisible()
    // Back to the usual one: no choice is stored, as Settings › Permissions does.
    await user.click(
      screen.getByRole('button', {
        name: 'Changed · reset: Default permission',
      }),
    )
    expect(useClientSettings.getState().defaultPermission).toBe('')
  })

  it('offers Full and Auto only to someone who may run them', async () => {
    auth.runAdmin = false
    const user = userEvent.setup()
    renderIntel(<SessionStartDefaults />)
    await user.click(
      await screen.findByRole('combobox', { name: 'Default permission' }),
    )
    const list = await screen.findByRole('listbox')
    expect(within(list).queryByRole('option', { name: 'Full' })).toBeNull()
    expect(within(list).queryByRole('option', { name: 'Auto' })).toBeNull()
    expect(within(list).getAllByRole('option')).toHaveLength(4)
  })

  it('turns a new branch for each session on and off', async () => {
    const user = userEvent.setup()
    renderIntel(<SessionStartDefaults />)
    const worktree = await screen.findByRole('switch', {
      name: 'Work on a new branch',
    })
    expect(worktree).not.toBeChecked()
    await user.click(worktree)
    expect(useClientSettings.getState().defaultWorktree).toBe(true)
    expect(worktree).toBeChecked()
    await user.click(worktree)
    expect(useClientSettings.getState().defaultWorktree).toBe(false)
  })
})
