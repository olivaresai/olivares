// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ACCOUNT MENU: identity, Settings, the theme, Help for this page and the version.
// It is not a second navigation: All areas and favorites retired with the one left
// navigation (0.5), and the engine's state is read in the status bar.
import type { ComponentProps } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { renderIntel, screen } from '@/test/intel'

// A page every console registers (Permissions, with its own documentation page): the
// routine policies page this case first read is an edition page the export withholds.
const router = vi.hoisted(() => ({ pathname: '/permissions' }))
const role = vi.hoisted(() => ({ active: 'owner' }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    principal: { actor: 'user:ada', display_name: 'Ada', superadmin: false },
    isSuperadmin: false,
    activeRole: role.active,
    activeTenant: 't1',
    grants: [{ tenant: 't1', role: 'owner' }],
    setActiveTenant: () => {},
    can: () => true,
    logout: vi.fn(),
  }),
}))
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  // No router in this test: the keyboard help's AppLink renders its plain-anchor fallback.
  useRouter: () => undefined,
  useRouterState: ({ select }: { select: (s: unknown) => unknown }) =>
    select({ location: { pathname: router.pathname, search: {} } }),
  Link: ({
    children,
    to,
    activeOptions,
    activeProps,
    ...props
  }: ComponentProps<'a'> & {
    to?: string
    activeOptions?: unknown
    activeProps?: unknown
  }) => {
    void activeOptions
    void activeProps
    return (
      <a href={to} {...props}>
        {children}
      </a>
    )
  },
}))
vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => ({ data: { version: '0.4' } }),
}))

import i18n from '@/lib/i18n'
import { useCommandStore } from '@/stores/command'
import { useThemeStore } from '@/stores/theme'
import { act, waitFor, within } from '@testing-library/react'
import { useClientSettings } from '@/features/settings/preferences'
import { setKeyOverride } from '@/lib/keybindings/effective'
import { GlobalShortcuts } from './shortcuts'
import { THEME_OPTIONS } from './theme-toggle'
import { UserMenu } from './user-menu'

afterEach(() => {
  role.active = 'owner'
  router.pathname = '/permissions'
  useCommandStore.getState().setHelpOpen(false)
  useClientSettings.setState({ keyOverrides: {} })
})

describe('the account menu', () => {
  // Real use: a person added as a Developer read «Ivan Ruiz · editor» on the account button.
  it("names the person's role by its name in the open sidebar, never by its stored word", () => {
    role.active = 'editor'
    renderIntel(<UserMenu expanded />)
    const trigger = screen.getByRole('button', { name: /, Account$/ })
    expect(trigger).toHaveTextContent('Developer')
    expect(trigger).not.toHaveTextContent('editor')
    expect(trigger).toHaveAccessibleName('AD, Ada, Developer, Account')
  })

  it('names the account button in a tooltip that keeps inside the window, not a native title', async () => {
    const user = userEvent.setup()
    renderIntel(<UserMenu />)
    const trigger = screen.getByRole('button', { name: /, Account$/ })
    // A native title is drawn by the browser, wherever it falls: at the window's right
    // edge it was cut to "Ac". The console's tooltip flips and shifts to stay inside.
    expect(trigger).not.toHaveAttribute('title')
    await user.hover(trigger)
    expect(await screen.findByRole('tooltip')).toHaveTextContent('Account')
  })

  it('is no second navigation: no All areas and no favorites (0.5)', async () => {
    const user = userEvent.setup()
    renderIntel(<UserMenu />)
    await user.click(screen.getByRole('button', { name: /, Account$/ }))
    const items = screen.getAllByRole('menuitem').map((i) => i.textContent)
    expect(items).not.toContain('All areas')
    expect(items.some((i) => /favorites/i.test(i ?? ''))).toBe(false)
    expect(screen.getByRole('menuitem', { name: 'Settings' })).toBeVisible()
  })

  it("opens this page's documentation in a new tab", async () => {
    const user = userEvent.setup()
    renderIntel(<UserMenu />)
    await user.click(screen.getByRole('button', { name: /, Account$/ }))
    const help = screen.getByRole('menuitem', {
      name: 'Open documentation for this view',
    })
    expect(help).toHaveAttribute('target', '_blank')
    expect(help.getAttribute('rel')).toContain('noreferrer')
    expect(help.getAttribute('href')).toMatch(
      /^https:\/\/docs\.olivares\.ai\/.+\/$/,
    )
  })

  it('opens the keyboard help the top bar no longer paints', async () => {
    const user = userEvent.setup()
    renderIntel(<UserMenu />)
    await user.click(screen.getByRole('button', { name: /, Account$/ }))
    await user.click(
      await screen.findByRole('menuitem', { name: 'Keyboard shortcuts' }),
    )
    expect(useCommandStore.getState().helpOpen).toBe(true)
  })

  // A menu item that has a key shows it at its right: the key that fires now, the
  // person's own from Settings › Keyboard. The name stays the item's words.
  it('shows the key that opens the keyboard help beside its item', async () => {
    const user = userEvent.setup()
    renderIntel(<UserMenu />)
    await user.click(screen.getByRole('button', { name: /, Account$/ }))
    const item = await screen.findByRole('menuitem', {
      name: 'Keyboard shortcuts',
    })
    const keys = () =>
      within(item)
        .getAllByText(/./, { selector: 'kbd' })
        .map((kbd) => kbd.textContent)
    expect(keys()).toEqual(['?'])
    act(() => setKeyOverride('help.toggle|', 'Alt+h'))
    expect(keys()).toEqual(['Alt', 'H'])
  })

  it('moves focus into the keyboard help, and back to the account button when it closes', async () => {
    const user = userEvent.setup()
    renderIntel(
      <>
        <UserMenu />
        <GlobalShortcuts />
      </>,
    )
    const account = screen.getByRole('button', { name: /, Account$/ })
    await user.click(account)
    await user.click(
      await screen.findByRole('menuitem', { name: 'Keyboard shortcuts' }),
    )
    const help = await screen.findByRole('dialog')
    await waitFor(() =>
      expect(help).toContainElement(document.activeElement as HTMLElement),
    )
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(account).toHaveFocus())
  })

  it("leaves the engine's state to the status bar", async () => {
    const user = userEvent.setup()
    renderIntel(<UserMenu />)
    await user.click(screen.getByRole('button', { name: /, Account$/ }))
    expect(screen.getByRole('menu')).toBeVisible()
    expect(screen.queryByRole('status')).toBeNull()
  })

  it('names the version the engine runs', async () => {
    const user = userEvent.setup()
    renderIntel(<UserMenu />)
    await user.click(screen.getByRole('button', { name: /, Account$/ }))
    expect(screen.getByRole('menu')).toHaveTextContent('Version 0.4')
  })

  it('carries the theme the top bar no longer does', async () => {
    useThemeStore.getState().setTheme('light')
    const user = userEvent.setup()
    renderIntel(<UserMenu />)
    await user.click(screen.getByRole('button', { name: /, Account$/ }))
    const themes = await screen.findAllByRole('menuitemradio')
    expect(themes.map((item) => item.textContent)).toEqual(
      THEME_OPTIONS.map((o) => i18n.t(`common:${o.labelKey}`)),
    )
    expect(
      screen.getByRole('menuitemradio', { name: 'Light' }),
    ).toHaveAttribute('aria-checked', 'true')
    await user.click(screen.getByRole('menuitemradio', { name: 'Dark' }))
    expect(useThemeStore.getState().theme).toBe('dark')
  })
})
