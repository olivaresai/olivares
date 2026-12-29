// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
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
import {
  DEFAULT_PERMISSION,
  PERMISSION_CHOICES,
  PERMISSION_MODE,
  PERMISSION_NAME,
} from '@/features/agentops/session-launch'
import firstHour from '@/features/first-hour/i18n/en.json'
import { renderIntel } from '@/test/intel'
import { CLIENT_SETTING_DEFAULTS, useClientSettings } from './preferences'
import { PermissionModesSettings } from './permission-modes-settings'
import table from './permission-modes.gen.json'

const rowOf = (name: string) => table.modes.find((m) => m.name === name)

// The engine writes this table from the code that builds each tool's launch (the Go test
// TestPermissionTable_PublishedFilesAreCurrent keeps the file current). What the console
// sends and says has to be what the table says, or a person is told one thing and
// handed another.
describe('the permissions table and the console', () => {
  it('lists every choice the picker offers once, under the engine name', () => {
    expect(table.modes.map((m) => m.name)).toEqual(
      PERMISSION_CHOICES.map((c) => PERMISSION_NAME[c]),
    )
  })

  it('sends the permission_mode the table names for each choice', () => {
    for (const choice of PERMISSION_CHOICES)
      expect(PERMISSION_MODE[choice], choice).toBe(
        rowOf(PERMISSION_NAME[choice])?.mode,
      )
  })

  it('says the names and what each does in the words the engine writes', () => {
    for (const choice of PERMISSION_CHOICES) {
      const row = rowOf(PERMISSION_NAME[choice])
      expect(firstHour.permission[choice], choice).toBe(row?.label)
      expect(firstHour.permissionSummary[choice], choice).toBe(row?.summary)
    }
  })

  it('names every permission of the table, and what it does, in every language', () => {
    const locales = import.meta.glob<{
      permission: Record<string, string>
      permissionSummary: Record<string, string>
    }>('@/features/first-hour/i18n/*.json', { eager: true, import: 'default' })
    expect(Object.keys(locales).length).toBeGreaterThanOrEqual(9)
    for (const [file, bundle] of Object.entries(locales)) {
      const labels = PERMISSION_CHOICES.map((c) => bundle.permission?.[c])
      const summaries = PERMISSION_CHOICES.map(
        (c) => bundle.permissionSummary?.[c],
      )
      for (const [i, choice] of PERMISSION_CHOICES.entries()) {
        expect(labels[i]?.trim(), `${file} permission.${choice}`).toBeTruthy()
        expect(
          summaries[i]?.trim(),
          `${file} permissionSummary.${choice}`,
        ).toBeTruthy()
      }
      // Six names a person tells apart: no two permissions share one.
      expect(new Set(labels).size, file).toBe(table.modes.length)
    }
  })

  it('marks the quick-start default, and it is never Full', () => {
    expect(
      table.modes.filter((m) => 'default' in m).map((m) => m.name),
    ).toEqual([PERMISSION_NAME[DEFAULT_PERMISSION]])
    expect(DEFAULT_PERMISSION).not.toBe('full')
  })
})

describe('Settings → Permissions', () => {
  const DETAILS = 'What each permission hands each tool'
  const openDetails = async () => {
    const summary = screen.getByText(DETAILS, { selector: 'summary' })
    await userEvent.setup().click(summary)
  }

  // Six sentences to read; the flags a tool is handed wait until asked for.
  it('says each permission in one sentence and keeps the flags folded', () => {
    renderIntel(<PermissionModesSettings />)
    const list = screen.getByRole('list', { name: 'Permissions' })
    const items = within(list).getAllByRole('listitem')
    expect(items).toHaveLength(table.modes.length)
    for (const [i, choice] of PERMISSION_CHOICES.entries()) {
      expect(items[i]).toHaveTextContent(firstHour.permission[choice])
      expect(items[i]).toHaveTextContent(firstHour.permissionSummary[choice])
      expect(items[i]).not.toHaveTextContent('--')
    }
    expect(screen.getByTestId('permission-row-supervised')).not.toBeVisible()
    expect(
      screen.getByText(/olivares session start --permission/),
    ).not.toBeVisible()
  })

  it('opens what each tool receives on demand', async () => {
    renderIntel(<PermissionModesSettings />)
    await openDetails()
    expect(screen.getByTestId('permission-row-supervised')).toBeVisible()
    expect(
      screen.getByText(/olivares session start --permission/),
    ).toBeVisible()
  })

  // The table is wider than a phone, so it scrolls sideways; a keyboard reaches it.
  it('scrolls inside a labelled region that the keyboard can focus', async () => {
    renderIntel(<PermissionModesSettings />)
    await openDetails()
    const region = screen.getByRole('region', { name: /permission/i })
    expect(region).toHaveAttribute('tabindex', '0')
    expect(within(region).getByRole('table')).toBeInTheDocument()
  })

  it('has a row for each permission and a column for each tool', async () => {
    renderIntel(<PermissionModesSettings />)
    await openDetails()
    expect(screen.getAllByRole('row')).toHaveLength(1 + table.modes.length)
    expect(
      screen.getAllByRole('columnheader').map((h) => h.textContent),
    ).toEqual([
      'Permission',
      'Claude Code',
      'Codex',
      'OpenCode',
      'Grok Build',
      'Antigravity',
    ])
  })

  it('says what a tool receives in its own words', async () => {
    renderIntel(<PermissionModesSettings />)
    await openDetails()
    const supervised = screen.getByTestId('permission-row-supervised')
    expect(
      within(supervised).getByText('--permission-mode default'),
    ).toBeVisible()
    expect(within(supervised).getByText('approval untrusted')).toBeVisible()
  })

  it('says where a tool has no such mode and asks instead', async () => {
    renderIntel(<PermissionModesSettings />)
    await openDetails()
    const auto = screen.getByTestId('permission-row-auto')
    // Claude Code has an automatic mode; the other four tools ask.
    expect(within(auto).getByText('--permission-mode auto')).toBeVisible()
    expect(
      within(auto).getAllByText('No automatic mode: asks as in Supervised'),
    ).toHaveLength(4)
    expect(
      within(screen.getByTestId('permission-row-supervised')).queryByText(
        /No automatic mode/,
      ),
    ).toBeNull()
  })

  it('says that a tool other than Claude Code asks Olivares, not you', () => {
    renderIntel(<PermissionModesSettings />)
    expect(
      screen.getByText(
        /For tools other than Claude Code, Olivares answers each approval the tool asks for, by the permission/,
      ),
    ).toBeInTheDocument()
  })

  it('names the default and shows Full in the warning style', () => {
    renderIntel(<PermissionModesSettings />)
    const items = screen.getAllByRole('listitem')
    const defaults = screen.getAllByText('Default')
    expect(defaults).toHaveLength(1)
    const at = PERMISSION_CHOICES.indexOf(DEFAULT_PERMISSION)
    expect(items[at]).toContainElement(defaults[0])
    const full = items[PERMISSION_CHOICES.indexOf('full')]
    expect(within(full).getByText('Full')).toHaveClass('text-warning')
  })
})

// V9: the six permissions are a radio list; the one chosen is the permission new
// sessions start under (the New session form reads it).
describe('Settings → Permissions: the default for new sessions', () => {
  beforeEach(() => {
    auth.runAdmin = true
    useClientSettings.setState({ ...CLIENT_SETTING_DEFAULTS })
  })
  const group = () =>
    screen.getByRole('radiogroup', { name: 'Default permission' })

  it('is a radio list of the six permissions, the usual default checked', () => {
    renderIntel(<PermissionModesSettings />)
    const radios = within(group()).getAllByRole('radio')
    expect(radios).toHaveLength(6)
    for (const choice of PERMISSION_CHOICES) {
      const radio = within(group()).getByRole('radio', {
        name: firstHour.permission[choice],
      })
      expect(radio).toHaveAccessibleDescription(
        firstHour.permissionSummary[choice],
      )
      expect(radio).toHaveProperty('checked', choice === DEFAULT_PERMISSION)
    }
  })

  it('keeps the choice as the permission new sessions start under', async () => {
    const user = userEvent.setup()
    renderIntel(<PermissionModesSettings />)
    await user.click(within(group()).getByRole('radio', { name: 'Read only' }))
    expect(useClientSettings.getState().defaultPermission).toBe(
      PERMISSION_NAME.readOnly,
    )
    expect(
      within(group()).getByRole('radio', { name: 'Read only' }),
    ).toBeChecked()
  })

  it('clears the choice when the usual default is chosen again', async () => {
    const user = userEvent.setup()
    useClientSettings.getState().setDefaultPermission(PERMISSION_NAME.readOnly)
    renderIntel(<PermissionModesSettings />)
    expect(
      within(group()).getByRole('radio', { name: 'Read only' }),
    ).toBeChecked()
    await user.click(
      within(group()).getByRole('radio', {
        name: 'Edit files and run commands',
      }),
    )
    expect(useClientSettings.getState().defaultPermission).toBe('')
  })

  it('moves with the arrow keys', async () => {
    const user = userEvent.setup()
    useClientSettings.getState().setDefaultPermission(PERMISSION_NAME.readOnly)
    renderIntel(<PermissionModesSettings />)
    within(group()).getByRole('radio', { name: 'Read only' }).focus()
    await user.keyboard('{ArrowDown}')
    expect(useClientSettings.getState().defaultPermission).toBe(
      PERMISSION_NAME.ask,
    )
  })

  it('offers Full and Auto only to someone who may run them', () => {
    auth.runAdmin = false
    renderIntel(<PermissionModesSettings />)
    expect(within(group()).getByRole('radio', { name: 'Full' })).toBeDisabled()
    expect(within(group()).getByRole('radio', { name: 'Auto' })).toBeDisabled()
    expect(
      within(group()).getByRole('radio', { name: 'Supervised' }),
    ).toBeEnabled()
  })

  it('shows a stored choice that is not one of the six as the usual default', () => {
    useClientSettings.getState().setDefaultPermission('nonsense')
    renderIntel(<PermissionModesSettings />)
    expect(
      within(group()).getByRole('radio', {
        name: 'Edit files and run commands',
      }),
    ).toBeChecked()
  })
})
