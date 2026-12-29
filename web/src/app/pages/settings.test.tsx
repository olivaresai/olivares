// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { preferenceStorage } from '@/lib/preference-storage'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import i18n from 'i18next'
import { LANGUAGE_CODES } from '@/lib/i18n'
import { KEYBINDINGS } from '@/lib/keybindings/table'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { SETTINGS_SECTIONS } from '@/features/settings/sections'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { expectNoRawI18nKeys } from '@/test/i18n-keys'
import {
  readStoredThemeForTest,
  resolveDark,
  useThemeStore,
  type Theme,
} from '@/stores/theme'
import { usePreferencesStore } from '@/stores/preferences'
import { useClientSettings } from '@/features/settings/preferences'
import { useModulesStore } from '@/stores/modules'
import { FEATURE_VIEWS } from '@/features/registry'
import { renderIntel as render } from '@/test/intel'
import { consoleApi, type LicenseStatusDTO } from '@/features/console/api'
import { updatesApi } from '@/features/settings/use-engine-update'
import { ApiError } from '@/lib/api/errors'
import '@/features/console/i18n'

// The module list has its own tests (features/settings/modules-settings.test.tsx); here it
// only has to be where a system administrator finds it. The module's API stays real: the
// Edition page reads the module list through it.
vi.mock('@/features/settings/modules-settings', async (importOriginal) => ({
  ...(await importOriginal<
    typeof import('@/features/settings/modules-settings')
  >()),
  ModulesSettings: () => <section aria-label="Modules list" />,
}))

// The Session idle form has its own tests (features/settings/session-idle-settings.test.tsx);
// here it only has to be where a system administrator finds it.
vi.mock('@/features/settings/session-idle-settings', () => ({
  SessionIdleSettings: () => <section aria-label="Session idle panel" />,
}))

const auth = vi.hoisted(() => ({
  denied: new Set<string>(),
  isSuperadmin: true,
}))
vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)
import { fakeRouter } from '@/test/fake-router'
import { SettingsSectionNavigation } from '@/components/layout/settings-section-navigation'

// Setup is a room with its own tests; here it only has to open INSIDE Settings.
// What a person keeps of their own has its own tests; here, who is shown which.
vi.mock('@/features/home/your-accounts', () => ({
  YourAccounts: () => <section aria-label="Your accounts" />,
}))
vi.mock('@/features/providers/my-vendor-keys', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  MyVendorKeys: () => <section aria-label="Your vendor keys" />,
}))
vi.mock('@/features/onboarding/index', () => ({
  OnboardingView: () => (
    <section aria-label="Setup wizard">
      <input aria-label="Setup note" />
    </section>
  ),
}))
// Whether setup is done has its own tests (features/first-hour/setup-progress.test.ts).
const setup = vi.hoisted(() => ({ done: false }))
vi.mock('@/features/first-hour/setup-progress', () => ({
  useSetupDone: (enabled: boolean) => enabled && setup.done,
  // The New sessions defaults, which a search lists beside every other section, read
  // which tools are ready; their own tests give it an answer. Here it is the shape of
  // the real query before its first answer: pending, not fetched, no error.
  useToolsReadiness: () => ({
    data: undefined,
    isPending: true,
    isFetched: false,
    isError: false,
    error: null,
  }),
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (permission: string) => !auth.denied.has(permission),
    principal: {
      actor: 'user:01a10672-test',
      email: 'admin@example.com',
      display_name: 'Admin Operator',
    },
    isSuperadmin: auth.isSuperadmin,
    activeRole: 'owner',
    grants: [{ tenant: 'tenant-a' }, { tenant: 'tenant-b' }],
  }),
}))

const server = vi.hoisted(() => ({
  edition: 'community' as string | undefined,
  /** The edition the live license entitles (server-info `licensed_edition`). */
  licensedEdition: undefined as LicenseStatusDTO['licensed_edition'],
  license: { status: 'none', licensee: '' },
  build: undefined as
    { commit: string; date: string; os: string; arch: string } | undefined,
}))
vi.mock('@/lib/hooks/use-server-info', () => ({
  // server-info has answered, as a successful query does: data with isSuccess. Without
  // isSuccess the console counts the licence as pending and closes what it gates.
  useServerInfo: () => ({
    isSuccess: true,
    data: {
      version: 'v-test-settings',
      engine: 'sqlite',
      setup_required: false,
      edition: server.edition,
      licensed_edition: server.licensedEdition,
      license: server.license,
      build: server.build,
    },
  }),
}))

import { SettingsPage as SettingsContent } from './settings'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

function SettingsPage() {
  return (
    <>
      <SettingsSectionNavigation />
      <SettingsContent />
    </>
  )
}

// Deployment is a Business page; only a Business build registers it.
const businessDeploy = FEATURE_VIEWS.some((view) => view.id === 'deploy')

beforeEach(async () => {
  badgeFixture.edition = null
  vi.restoreAllMocks()
  fakeRouter.reset('/settings')
  server.license = { status: 'none', licensee: '' }
  server.licensedEdition = undefined
  server.build = undefined
  auth.denied.clear()
  auth.isSuperadmin = true
  vi.spyOn(consoleApi, 'getLicense').mockImplementation(async () => ({
    edition: server.edition ?? 'community',
    licensed_edition: server.licensedEdition,
    hot_apply: true,
    status: 'valid',
    source: 'data-dir',
    managed_externally: false,
    licensee: 'Settings License Owner',
  }))
  vi.spyOn(consoleApi, 'getActivation').mockRejectedValue(
    new ApiError(
      501,
      'activation_unavailable',
      'Activation is not wired on this deployment.',
    ),
  )
  useModulesStore.setState({ off: new Set() })
  localStorage.clear()
  document.documentElement.classList.remove('dark', 'black')
  // A fresh profile: whatever the store reads with nothing stored.
  const fresh = readStoredThemeForTest()
  useThemeStore.setState({
    theme: fresh,
    resolved: resolveDark(fresh) ? 'dark' : 'light',
    defaultTheme: 'system',
  })
  usePreferencesStore.setState({
    density: 'comfortable',
    densityChosen: false,
    defaultDensity: 'comfortable',
    reduceMotion: false,
    font: 'default',
    fontSize: 'default',
    moreContrast: false,
    openCockpitFirst: false,
    showSessionsAs: 'cards',
  })
  setup.done = false
  useClientSettings.setState({
    clock: '24',
    startPage: 'sessions',
    confirmStop: true,
    editor: 'vscode',
    editorSsh: '',
  })
  await i18n.changeLanguage('en')
  localStorage.removeItem('olivares.lang')
})

/** One choice of a named row: Theme and Font both have a «System». */
const choiceOf = (group: string, name: string) =>
  within(screen.getByRole('radiogroup', { name: group })).getByRole('radio', {
    name,
  })

describe('Settings', () => {
  it('opens the shared license status and actions as Settings › Edition, with the Settings list beside it', async () => {
    fakeRouter.reset('/settings' + '?section=edition')
    render(<SettingsPage />)
    expect(
      await screen.findByText('Settings License Owner'),
    ).toBeInTheDocument()
    // An installed license offers Change (not Install) beside Remove (license-tab.tsx).
    expect(
      screen.getByRole('button', { name: 'Change license' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Install license' })).toBeNull()
    expect(
      screen.getByRole('button', { name: 'Remove license' }),
    ).toBeInTheDocument()
    // Edition is a section of Settings (0.7): its row is the current one.
    const list = screen.getByRole('navigation', { name: 'Settings sections' })
    expect(
      within(list).getByRole('button', { name: 'Edition' }),
    ).toHaveAttribute('aria-current', 'page')
  })

  it('shows the module switches in Settings › Modules and none in Settings › Edition', async () => {
    fakeRouter.reset('/settings' + '?section=modules')
    const { unmount } = render(<SettingsPage />)
    expect(
      screen.getByRole('heading', { level: 1, name: 'Modules' }),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('region', { name: 'Modules list' }),
    ).toBeInTheDocument()
    const list = screen.getByRole('navigation', { name: 'Settings sections' })
    expect(
      within(list).getByRole('button', { name: 'Modules' }),
    ).toHaveAttribute('aria-current', 'page')
    unmount()

    fakeRouter.reset('/settings' + '?section=edition')
    render(<SettingsPage />)
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Edition' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Modules list' })).toBeNull()
  })

  it('names Edition and Modules with one noun each, and no empty license source (C21)', async () => {
    vi.spyOn(consoleApi, 'getLicense').mockResolvedValue({
      edition: 'community',
      hot_apply: true,
      status: 'none',
      source: 'none',
      managed_externally: false,
    })
    fakeRouter.reset('/settings' + '?section=edition')
    render(<SettingsPage />)
    expect(
      await screen.findByRole('heading', { level: 2, name: 'License' }),
    ).toBeInTheDocument()
    // The License heading is drawn while the read is pending; the actions follow it.
    expect(
      await screen.findByRole('button', { name: 'Install license' }),
    ).toBeInTheDocument()
    // No section or action is named with an ampersand pair. «Identity & Scale» is the name of a
    // license family (docs/editions.md) that the Community page lists (C21a), not a section's.
    expect(
      screen
        .queryAllByText(/ & |Install \/ update/)
        .filter((el) => el.textContent !== 'Identity & Scale'),
    ).toHaveLength(0)
    expect(screen.queryByText('Source')).toBeNull()
    // A module is named as the page it serves: capabilities is Extensions. The page
    // is Engineer's (features/capabilities) and its label ships with it: the
    // Community export withholds that folder, and has no page to name.
    if (HOLDS_EDITION_FOLDERS)
      expect(i18n.t('modules.names.capabilities', { ns: 'settings' })).toBe(
        i18n.t('items.capabilities', { ns: 'nav' }),
      )
  })

  it('lists no room another place of the sidebar holds (0.5 fold)', () => {
    render(<SettingsPage />)
    const list = screen.getByRole('navigation', { name: 'Settings sections' })
    for (const name of [
      'AI tools',
      'Workspaces',
      'Deploy and updates',
      'Updates',
    ])
      expect(within(list).queryByRole('button', { name })).toBeNull()
    // No row of the list leaves /settings.
    expect(within(list).getByRole('link', { name: 'Vault' })).toHaveAttribute(
      'href',
      '/vault',
    )
  })

  it('keeps the license superadmin gate in Settings', async () => {
    auth.isSuperadmin = false
    fakeRouter.reset('/settings' + '?section=edition')
    render(<SettingsPage />)
    expect(
      screen.getByText(/ask a system administrator to view or change it/i),
    ).toBeInTheDocument()
    expect(consoleApi.getLicense).not.toHaveBeenCalled()
    expect(screen.getByText('Olivares AI Community')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Install license' })).toBeNull()
  })

  it.each(['License', 'Edition'])(
    'finds the license section in Settings search for %s',
    async (term) => {
      fakeRouter.reset('/settings' + `?q=${term}`)
      render(<SettingsPage />)
      expect(screen.getByRole('link', { name: 'Edition' })).toHaveAttribute(
        'href',
        '/settings?section=edition',
      )
    },
  )

  const spanishEditionLabel = 'Edición' // language-data: Spanish expected label
  it('finds the license section in Settings search without diacritics in Spanish', async () => {
    await i18n.changeLanguage('es')
    fakeRouter.reset('/settings' + '?q=edicion')
    render(<SettingsPage />)
    expect(
      screen.getByRole('link', { name: spanishEditionLabel }),
    ).toHaveAttribute('href', '/settings?section=edition')
  })

  it('opens a setting selected by navigation while the settings page is already mounted', async () => {
    window.history.replaceState(null, '', '/settings')
    fakeRouter.reset('/settings' + '')
    const view = render(<SettingsPage />)
    expect(
      screen.getByRole('radiogroup', { name: 'Theme' }),
    ).toBeInTheDocument()
    fakeRouter.reset('/settings' + '?section=keyboard')
    view.rerender(<SettingsPage />)
    expect(screen.getByText('New session')).toBeInTheDocument()
    expect(
      screen.queryByRole('radiogroup', { name: 'Theme' }),
    ).not.toBeInTheDocument()
    fakeRouter.reset('/settings' + '')
    view.rerender(<SettingsPage />)
    expect(
      screen.getByRole('radiogroup', { name: 'Theme' }),
    ).toBeInTheDocument()
  })

  it('places General in titled groups of boxed rows', () => {
    render(<SettingsPage />)
    const appearance = screen.getByRole('region', { name: 'Appearance' })
    expect(
      within(appearance).getByRole('radiogroup', { name: 'Theme' }),
    ).toBeVisible()
    expect(within(appearance).getByText('Reduce motion')).toBeVisible()
    const language = screen.getByRole('region', { name: 'Language and region' })
    expect(within(language).getByText('Time')).toBeVisible()
    expect(
      screen.getByRole('region', { name: 'When the console opens' }),
    ).toHaveTextContent('Start page')
    expect(
      screen.getByRole('region', { name: 'Code editor' }),
    ).toHaveTextContent('Editor for file links')
  })

  it('opens the notification choices, Setup wizard and named keyboard shortcuts', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    expect(screen.getByRole('button', { name: 'Notifications' })).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Session defaults' }),
    ).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'New sessions' })).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Notifications' }))
    expect(screen.getByRole('heading', { name: 'Notifications' })).toBeVisible()
    for (const event of ['Needs you', 'Finished', 'Failed'])
      for (const channel of ['Console', 'Browser'])
        expect(
          screen.getByRole('switch', { name: `${event} — ${channel}` }),
        ).toBeVisible()
    // Setup is a section of Settings, never a link out of it.
    expect(screen.queryByRole('link', { name: 'Setup' })).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Setup' }))
    expect(
      await screen.findByRole('region', { name: 'Setup wizard' }),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Keyboard' }))
    expect(screen.getByText('New session')).toBeInTheDocument()
    expect(screen.queryByText(/keys\.command\./)).not.toBeInTheDocument()
  })

  it.each(LANGUAGE_CODES)(
    'names every shortcut in %s without fallback',
    (lng) => {
      for (const { command } of KEYBINDINGS) {
        const key = `keys.command.${command}`
        const label = i18n.t(key, { lng, ns: 'common', fallbackLng: false })
        expect(label, `${lng}: ${key}`).not.toBe(key)
        expect(label.trim(), `${lng}: ${key}`).not.toBe('')
      }
    },
  )

  it.each(LANGUAGE_CODES)(
    'renders Keyboard without raw keys in %s',
    async (lng) => {
      await i18n.changeLanguage(lng)
      const user = userEvent.setup()
      const { container } = render(<SettingsPage />)
      await user.click(
        screen.getByRole('button', {
          name: i18n.t('nav.keyboard', { ns: 'settings' }),
        }),
      )
      expectNoRawI18nKeys(container)
      const open = screen.getAllByText(i18n.t('keys.command.rail.open'))
      expect(open).toHaveLength(1)
      const row = open[0]!.closest<HTMLElement>('[role="listitem"]')!
      expect(within(row).getByText('Enter')).toBeInTheDocument()
      expect(within(row).getByText('Space')).toBeInTheDocument()
    },
  )

  it('lists the keys in titled boxed groups, one cap per key as the help does', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'Keyboard' }))
    const general = screen.getByRole('region', { name: 'General' })
    const palette = within(general)
      .getByText('Open the command palette')
      .closest<HTMLElement>('[role="listitem"]')!
    const kbds = palette.querySelectorAll('kbd')
    const caps = Array.from(kbds, (kbd) => kbd.textContent)
    expect(caps).toStrictEqual(['Ctrl', 'k'])
    expect(within(palette).queryByText('Mod+k')).toBeNull()
    expect(
      screen.getByRole('region', { name: 'Starting a session' }),
    ).toBeVisible()
  })

  it('changes a row by pressing its new keys, and says what it recorded', async () => {
    useClientSettings.setState({ keyOverrides: {} })
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'Keyboard' }))
    await user.click(
      screen.getByRole('button', {
        name: 'Change the keys of Open the command palette',
      }),
    )
    expect(
      screen.getByRole('textbox', {
        name: 'Press the new keys for Open the command palette',
      }),
    ).toHaveFocus()
    await user.keyboard('{Control>}{Shift>}P{/Shift}{/Control}')
    expect(useClientSettings.getState().keyOverrides).toStrictEqual({
      'palette.open|': 'Mod+Shift+p',
    })
    expect(
      screen.getByText('Open the command palette: Ctrl+Shift+P.'),
    ).toHaveAttribute('role', 'status')
    const general = screen.getByRole('region', { name: 'General' })
    const row = within(general)
      .getByText('Open the command palette')
      .closest<HTMLElement>('[role="listitem"]')!
    const kbds = row.querySelectorAll('kbd')
    const caps = Array.from(kbds, (kbd) => kbd.textContent)
    expect(caps).toStrictEqual(['Ctrl', 'Shift', 'p'])
    expect(
      screen.getByRole('button', {
        name: 'Change the keys of Open the command palette',
      }),
    ).toHaveFocus()
  })

  it('says to press the new keys in a status while a row records', async () => {
    useClientSettings.setState({ keyOverrides: {} })
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'Keyboard' }))
    await user.click(
      screen.getByRole('button', {
        name: 'Change the keys of Open the command palette',
      }),
    )
    expect(
      screen.getByText('Open the command palette: press the new keys.'),
    ).toHaveAttribute('role', 'status')
  })

  it('rebinds an action and keeps it after a reload', async () => {
    useClientSettings.setState({ keyOverrides: {} })
    const user = userEvent.setup()
    const { unmount } = render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'Keyboard' }))
    await user.click(
      screen.getByRole('button', {
        name: 'Change the keys of Open the command palette',
      }),
    )
    await user.keyboard('{Control>}{Shift>}P{/Shift}{/Control}')
    const saved = preferenceStorage.getItem('olivares.settings')
    expect(saved).toContain('Mod+Shift+p')
    unmount()
    // A reload: the page's memory is gone, the stored settings are read back.
    useClientSettings.setState({ keyOverrides: {} })
    preferenceStorage.setItem('olivares.settings', saved!)
    await useClientSettings.persist.rehydrate()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'Keyboard' }))
    const row = within(screen.getByRole('region', { name: 'General' }))
      .getByText('Open the command palette')
      .closest<HTMLElement>('[role="listitem"]')!
    const caps = Array.from(row.querySelectorAll('kbd'), (k) => k.textContent)
    expect(caps).toStrictEqual(['Ctrl', 'Shift', 'p'])
  })

  it('gives a row back its own keys with Backspace while it records', async () => {
    useClientSettings.setState({
      keyOverrides: { 'palette.open|': 'Mod+Shift+p' },
    })
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'Keyboard' }))
    await user.click(
      screen.getByRole('button', {
        name: 'Change the keys of Open the command palette',
      }),
    )
    await user.keyboard('{Backspace}')
    expect(useClientSettings.getState().keyOverrides).toStrictEqual({})
    expect(screen.queryByRole('textbox')).toBeNull()
    expect(
      screen.getByRole('button', {
        name: 'Change the keys of Open the command palette',
      }),
    ).toHaveFocus()
  })

  it('opens the recorder from the keyboard, and Escape cancels without becoming the key', async () => {
    useClientSettings.setState({ keyOverrides: {} })
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'Keyboard' }))
    const change = screen.getByRole('button', {
      name: 'Change the keys of Open the command palette',
    })
    change.focus()
    await user.keyboard('{Enter}')
    expect(
      screen.getByRole('textbox', {
        name: 'Press the new keys for Open the command palette',
      }),
    ).toHaveFocus()
    await user.keyboard('{Escape}')
    expect(useClientSettings.getState().keyOverrides).toStrictEqual({})
    expect(screen.queryByRole('textbox')).toBeNull()
    expect(
      screen.getByText('Open the command palette: keys not changed.'),
    ).toHaveAttribute('role', 'status')
    expect(
      screen.getByRole('button', {
        name: 'Change the keys of Open the command palette',
      }),
    ).toHaveFocus()
  })

  it('refuses keys another row of the same context uses, and keys the browser keeps', async () => {
    useClientSettings.setState({ keyOverrides: {} })
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'Keyboard' }))
    await user.click(
      screen.getByRole('button', {
        name: 'Change the keys of Show these shortcuts',
      }),
    )
    await user.keyboard('{Control>}k{/Control}')
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Ctrl+K already does Open the command palette. Choose other keys, or change that command first.',
    )
    await user.keyboard('{Control>}w{/Control}')
    expect(screen.getByRole('alert')).toHaveTextContent(
      'The browser keeps Ctrl+W: the console never receives it. Press other keys.',
    )
    await user.keyboard('{Control>}{PageDown}{/Control}')
    expect(screen.getByRole('alert')).toHaveTextContent(
      'The browser keeps Ctrl+PageDown: the console never receives it. Press other keys.',
    )
    expect(
      screen.getByRole('textbox', {
        name: 'Press the new keys for Show these shortcuts',
      }),
    ).toHaveFocus()
    expect(useClientSettings.getState().keyOverrides).toStrictEqual({})
  })

  it('records an Alt letter as the layout types it, by its key only when none is typed', async () => {
    useClientSettings.setState({ keyOverrides: {} })
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'Keyboard' }))
    const field = () =>
      screen.getByRole('textbox', { name: /^Press the new keys for / })
    await user.click(
      screen.getByRole('button', {
        name: 'Change the keys of Open the command palette',
      }),
    )
    // QWERTZ: the key in the place of QWERTY's Y types z.
    fireEvent.keyDown(field(), { key: 'z', code: 'KeyY', altKey: true })
    expect(useClientSettings.getState().keyOverrides['palette.open|']).toBe(
      'Alt+z',
    )
    await user.click(
      screen.getByRole('button', {
        name: 'Change the keys of Show these shortcuts',
      }),
    )
    // Option on a Mac types π for P: the chord names the key.
    fireEvent.keyDown(field(), { key: 'π', code: 'KeyP', altKey: true })
    expect(useClientSettings.getState().keyOverrides['help.toggle|']).toBe(
      'Alt+p',
    )
  })

  it('keeps a captured key from every other keyboard handler', async () => {
    useClientSettings.setState({ keyOverrides: {} })
    const heard = vi.fn()
    window.addEventListener('keydown', heard)
    try {
      const user = userEvent.setup()
      render(<SettingsPage />)
      await user.click(screen.getByRole('button', { name: 'Keyboard' }))
      await user.click(
        screen.getByRole('button', {
          name: 'Change the keys of Open the command palette',
        }),
      )
      const field = screen.getByRole('textbox', {
        name: 'Press the new keys for Open the command palette',
      })
      fireEvent.keyDown(field, {
        key: 'P',
        code: 'KeyP',
        ctrlKey: true,
        shiftKey: true,
      })
      expect(useClientSettings.getState().keyOverrides['palette.open|']).toBe(
        'Mod+Shift+p',
      )
      expect(heard).not.toHaveBeenCalled()
    } finally {
      window.removeEventListener('keydown', heard)
    }
  })

  it('lets Shift+Tab leave the field, which cancels the change', async () => {
    useClientSettings.setState({ keyOverrides: {} })
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'Keyboard' }))
    await user.click(
      screen.getByRole('button', {
        name: 'Change the keys of Open the command palette',
      }),
    )
    const field = { name: 'Press the new keys for Open the command palette' }
    expect(screen.getByRole('textbox', field)).toHaveFocus()
    await user.keyboard('{Shift>}{Tab}{/Shift}')
    expect(screen.queryByRole('textbox', field)).toBeNull()
    expect(useClientSettings.getState().keyOverrides).toStrictEqual({})
  })

  it('resets a row unless its keys are taken, and every row at once', async () => {
    useClientSettings.setState({
      keyOverrides: { 'palette.open|': 'Mod+Shift+p', 'help.toggle|': 'Mod+k' },
    })
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'Keyboard' }))
    await user.click(
      screen.getByRole('button', {
        name: 'Changed · reset: Open the command palette',
      }),
    )
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Ctrl+K already does Show these shortcuts. Choose other keys, or change that command first.',
    )
    expect(useClientSettings.getState().keyOverrides).toStrictEqual({
      'palette.open|': 'Mod+Shift+p',
      'help.toggle|': 'Mod+k',
    })
    await user.click(
      screen.getByRole('button', {
        name: 'Changed · reset: Show these shortcuts',
      }),
    )
    expect(useClientSettings.getState().keyOverrides).toStrictEqual({
      'palette.open|': 'Mod+Shift+p',
    })
    await user.click(screen.getByRole('button', { name: 'Reset all keys' }))
    expect(useClientSettings.getState().keyOverrides).toStrictEqual({})
  })

  it('asks before Restore all defaults, and says it resets your own keys too', async () => {
    useClientSettings.setState({
      keyOverrides: { 'palette.open|': 'Mod+Shift+p' },
    })
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(
      screen.getByRole('button', { name: 'Restore all defaults' }),
    )
    const dialog = await screen.findByRole('dialog', {
      name: 'Restore all defaults?',
    })
    expect(dialog).toHaveTextContent('the keys you changed in Keyboard')
    expect(useClientSettings.getState().keyOverrides).toStrictEqual({
      'palette.open|': 'Mod+Shift+p',
    })
    await user.click(
      within(dialog).getByRole('button', { name: 'Restore all defaults' }),
    )
    expect(useClientSettings.getState().keyOverrides).toStrictEqual({})
  })

  it('says Restore all defaults resets your notification choices before it does', async () => {
    useClientSettings.setState({
      notificationEvents: { needsYou: true, finished: false, failed: true },
    })
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(
      screen.getByRole('button', { name: 'Restore all defaults' }),
    )
    const dialog = await screen.findByRole('dialog', {
      name: 'Restore all defaults?',
    })
    expect(dialog).toHaveTextContent('notification')
    await user.click(
      within(dialog).getByRole('button', { name: 'Restore all defaults' }),
    )
    expect(useClientSettings.getState().notificationEvents.finished).toBe(true)
  })

  it('shows Changed · reset only on a value that differs, and reset restores it', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    expect(
      screen.queryByRole('button', { name: /Changed · reset/ }),
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('radio', { name: 'Compact' }))
    const markers = screen.getAllByRole('button', { name: /Changed · reset/ })
    expect(markers).toHaveLength(1)
    await user.click(markers[0]!)
    expect(usePreferencesStore.getState().density).toBe('comfortable')
    expect(
      screen.queryByRole('button', { name: /Changed · reset/ }),
    ).not.toBeInTheDocument()
  })

  it('writes theme, density and language', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)

    async function chooseTheme(code: Theme, label: string, witness?: string) {
      await user.click(choiceOf('Theme', label))
      expect(useThemeStore.getState().theme, witness).toBe(code)
      expect(localStorage.getItem('olivares.theme')).toBe(code)
      expect(document.documentElement.classList.contains('dark')).toBe(
        resolveDark(code),
      )
      expect(document.documentElement.classList.contains('black')).toBe(
        code === 'black',
      )
    }
    await chooseTheme(
      'light',
      'Light',
      'settings theme/light Fired: setTheme did not receive light',
    )
    await chooseTheme('dark', 'Dark')
    await chooseTheme('black', 'Black')
    await chooseTheme('system', 'System')

    await user.click(screen.getByRole('radio', { name: 'Compact' }))
    expect(
      usePreferencesStore.getState().density,
      'settings density/compact Fired: setDensity did not receive compact',
    ).toBe('compact')
    await user.click(screen.getByRole('radio', { name: 'Comfortable' }))
    expect(usePreferencesStore.getState().density).toBe('comfortable')

    const trigger = screen.getByRole('combobox', { name: 'Language' })
    await user.click(trigger)
    const listbox = await screen.findByRole('listbox')
    expect(
      within(listbox)
        .getAllByRole('option')
        .map((option) => option.textContent?.trim()),
    ).toEqual([
      'English',
      // language-data-begin: the Spanish endonym of the language option
      'Español',
      // language-data-end
      '中文',
      '日本語',
      'Deutsch',
      'Русский',
      'Français',
      'Italiano',
      '한국어',
      'Українська',
      'Português',
    ])
    // prettier-ignore
    const spanishName = 'Español' // language-data: native language name
    await user.click(within(listbox).getByRole('option', { name: spanishName }))
    await waitFor(() =>
      expect(
        i18n.resolvedLanguage,
        'settings language/es Fired: setLanguage did not resolve es',
      ).toBe('es'),
    )
    expect(document.documentElement.lang).toBe('es')
    expect(preferenceStorage.getItem('olivares.lang')).toBe('es')

    await user.click(trigger)
    await user.click(
      within(await screen.findByRole('listbox')).getByRole('option', {
        name: 'Deutsch',
      }),
    )
    await waitFor(() => expect(i18n.resolvedLanguage).toBe('de'))
    expect(document.documentElement.lang).toBe('de')
    expect(preferenceStorage.getItem('olivares.lang')).toBe('de')

    await user.click(trigger)
    await user.click(
      within(await screen.findByRole('listbox')).getByRole('option', {
        name: 'Italiano',
      }),
    )
    await waitFor(() => expect(i18n.resolvedLanguage).toBe('it'))
    expect(document.documentElement.lang).toBe('it')
    expect(preferenceStorage.getItem('olivares.lang')).toBe('it')

    await user.click(trigger)
    await user.click(
      within(await screen.findByRole('listbox')).getByRole('option', {
        name: '한국어',
      }),
    )
    await waitFor(() => expect(i18n.resolvedLanguage).toBe('ko'))
    expect(document.documentElement.lang).toBe('ko')
    expect(preferenceStorage.getItem('olivares.lang')).toBe('ko')

    await user.click(trigger)
    await user.click(
      within(await screen.findByRole('listbox')).getByRole('option', {
        name: 'Українська',
      }),
    )
    await waitFor(() => expect(i18n.resolvedLanguage).toBe('uk'))
    expect(document.documentElement.lang).toBe('uk')
    expect(preferenceStorage.getItem('olivares.lang')).toBe('uk')

    await user.click(trigger)
    await user.click(
      within(await screen.findByRole('listbox')).getByRole('option', {
        name: 'Português',
      }),
    )
    await waitFor(() => expect(i18n.resolvedLanguage).toBe('pt'))
    expect(document.documentElement.lang).toBe('pt')
    expect(preferenceStorage.getItem('olivares.lang')).toBe('pt')
  })

  it('focuses search on / and filters to Reduce motion', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.keyboard('/')
    const search = screen.getByRole('searchbox')
    expect(search).toHaveFocus()
    await user.type(search, 'motion')
    expect(screen.getByText('Reduce motion')).toBeInTheDocument()
    expect(screen.queryByText('Density')).not.toBeInTheDocument()
    expect(
      screen.queryByText(/Records and exports stay in UTC/),
    ).not.toBeInTheDocument()
  })

  // the regression: the search input drops its own outline, so its field draws the 2 px focus
  // ring, inside its boundary as every field's ring is (A2's focus rule: offset -2 px).
  it('rings the search field in the focus color while the search has keyboard focus', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.keyboard('/')
    const field = screen.getByRole('searchbox')
    expect(field).toHaveFocus()
    expect(field).toHaveClass('focus-ring')
  })

  it('moves over the four themes with the arrows, Home and End, focus following', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('radio', { name: 'Dark' }))
    await user.keyboard('{ArrowRight}')
    expect(useThemeStore.getState().theme).toBe('black')
    expect(screen.getByRole('radio', { name: 'Black' })).toHaveFocus()
    expect(screen.getByRole('radio', { name: 'Black' })).toHaveAttribute(
      'aria-checked',
      'true',
    )
    // Past the last it wraps to the first.
    await user.keyboard('{ArrowRight}')
    expect(useThemeStore.getState().theme).toBe('system')
    await user.keyboard('{End}')
    expect(useThemeStore.getState().theme).toBe('black')
    await user.keyboard('{ArrowLeft}')
    expect(useThemeStore.getState().theme).toBe('dark')
    await user.keyboard('{Home}')
    expect(useThemeStore.getState().theme).toBe('system')
    expect(choiceOf('Theme', 'System')).toHaveFocus()
  })

  it('treats System as the theme default: no marker, and reset returns to it', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    expect(choiceOf('Theme', 'System')).toBeChecked()
    expect(
      screen.queryByRole('button', { name: /Changed · reset/ }),
    ).not.toBeInTheDocument()
    expect(
      screen.getByText(
        'System follows your device; light, dark and black stay as they are.',
      ),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('radio', { name: 'Dark' }))
    await user.click(screen.getByRole('button', { name: /Changed · reset/ }))
    expect(useThemeStore.getState().theme).toBe('system')
    // No choice of their own is left behind: a default that changes later reaches them.
    expect(localStorage.getItem('olivares.theme')).toBeNull()
    expect(
      screen.queryByRole('button', { name: /Changed · reset/ }),
    ).not.toBeInTheDocument()
  })

  it('goes back to the defaults of the server, where it has its own', async () => {
    useThemeStore.getState().setDefaultTheme('black')
    usePreferencesStore.getState().setDefaultDensity('compact')
    const user = userEvent.setup()
    render(<SettingsPage />)
    expect(choiceOf('Theme', 'Black')).toBeChecked()
    expect(choiceOf('Density', 'Compact')).toBeChecked()
    expect(
      screen.queryByRole('button', { name: /Changed · reset/ }),
    ).not.toBeInTheDocument()
    await user.click(choiceOf('Theme', 'Light'))
    await user.click(choiceOf('Density', 'Comfortable'))
    const markers = screen.getAllByRole('button', { name: /Changed · reset/ })
    expect(markers).toHaveLength(2)
    await user.click(markers[0]!)
    expect(useThemeStore.getState().theme).toBe('black')
    await user.click(
      screen.getByRole('button', { name: 'Restore all defaults' }),
    )
    await user.click(
      within(
        await screen.findByRole('dialog', { name: 'Restore all defaults?' }),
      ).getByRole('button', { name: 'Restore all defaults' }),
    )
    expect(choiceOf('Theme', 'Black')).toBeChecked()
    expect(choiceOf('Density', 'Compact')).toBeChecked()
    expect(localStorage.getItem('olivares.theme')).toBeNull()
    expect(usePreferencesStore.getState().densityChosen).toBe(false)
  })

  it('lets the person choose the send key and what it does while the tool works', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('radio', { name: 'Ctrl+Enter' }))
    await user.click(screen.getByRole('radio', { name: 'Steer the turn' }))
    expect(useClientSettings.getState()).toMatchObject({
      sendKey: 'modEnter',
      sendWhileRunning: 'steer',
    })
    await user.click(
      screen.getByRole('button', { name: 'Restore all defaults' }),
    )
    await user.click(
      within(
        await screen.findByRole('dialog', { name: 'Restore all defaults?' }),
      ).getByRole('button', { name: 'Restore all defaults' }),
    )
    expect(useClientSettings.getState()).toMatchObject({
      sendKey: 'enter',
      sendWhileRunning: 'queue',
    })
  })

  it("names the send keys in the reader's language, as the composer's sentences do", async () => {
    // language-data: the German names of the Enter and Ctrl keys
    const [enter, ctrl] = ['Eingabe', 'Strg']
    await i18n.changeLanguage('de')
    render(<SettingsPage />)
    expect(screen.getByRole('radio', { name: enter })).toBeInTheDocument()
    expect(
      screen.getByRole('radio', { name: `${ctrl}+${enter}` }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('radio', { name: 'Enter' })).toBeNull()
  })

  it('restores every default from the top of the page', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('radio', { name: 'Light' }))
    await user.click(screen.getByRole('radio', { name: 'Compact' }))
    await user.click(screen.getByRole('radio', { name: '12-hour' }))
    await user.click(screen.getByRole('switch', { name: 'Reduce motion' }))
    useClientSettings.setState({ editor: 'zed', editorSsh: 'me@devbox' })
    await user.click(
      screen.getByRole('button', { name: 'Restore all defaults' }),
    )
    await user.click(
      within(
        await screen.findByRole('dialog', { name: 'Restore all defaults?' }),
      ).getByRole('button', { name: 'Restore all defaults' }),
    )
    expect(useThemeStore.getState().theme).toBe('system')
    expect(usePreferencesStore.getState().density).toBe('comfortable')
    expect(usePreferencesStore.getState().reduceMotion).toBe(false)
    expect(useClientSettings.getState().clock).toBe('24')
    expect(useClientSettings.getState().startPage).toBe('sessions')
    expect(useClientSettings.getState().confirmStop).toBe(true)
    expect(useClientSettings.getState().editor).toBe('vscode')
    expect(useClientSettings.getState().editorSsh).toBe('')
    await waitFor(() => expect(i18n.resolvedLanguage).toBe('en'))
    expect(
      screen.queryByRole('button', { name: /Changed · reset/ }),
    ).not.toBeInTheDocument()
  })

  it('changes the font size and the contrast in Appearance, on the page itself', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    const appearance = screen.getByRole('region', { name: 'Appearance' })
    await user.click(within(appearance).getByRole('radio', { name: 'Larger' }))
    expect(usePreferencesStore.getState().fontSize).toBe('larger')
    expect(document.documentElement.dataset.fontSize).toBe('larger')
    await user.click(
      within(appearance).getByRole('switch', { name: 'More contrast' }),
    )
    expect(usePreferencesStore.getState().moreContrast).toBe(true)
    expect(document.documentElement.dataset.contrast).toBe('more')
    // Kept with the other preferences, in the person's server row.
    expect(
      JSON.parse(preferenceStorage.getItem('olivares.prefs') ?? '{}').state,
    ).toMatchObject({ fontSize: 'larger', moreContrast: true })
    expect(
      within(appearance).getAllByRole('button', { name: /Changed · reset/ }),
    ).toHaveLength(2)
    await user.click(
      screen.getByRole('button', { name: 'Restore all defaults' }),
    )
    await user.click(
      within(
        await screen.findByRole('dialog', { name: 'Restore all defaults?' }),
      ).getByRole('button', { name: 'Restore all defaults' }),
    )
    expect(usePreferencesStore.getState().fontSize).toBe('default')
    expect(document.documentElement.dataset.fontSize).toBe('default')
    expect(document.documentElement.hasAttribute('data-contrast')).toBe(false)
  })

  it('changes the font at once, keeps it over a reload, and restores it', async () => {
    const user = userEvent.setup()
    const first = render(<SettingsPage />)
    const font = (name: string) => choiceOf('Font', name)
    expect(font('Default')).toBeChecked()
    await user.click(font('System'))
    expect(document.documentElement.dataset.font).toBe('system')
    await user.click(font('Monospace'))
    expect(document.documentElement.dataset.font).toBe('mono')
    first.unmount()

    // A reload: the store and the document start from nothing and read the person's row.
    const saved = preferenceStorage.getItem('olivares.prefs')!
    usePreferencesStore.setState({ font: 'default' })
    document.documentElement.removeAttribute('data-font')
    preferenceStorage.setItem('olivares.prefs', saved)
    await usePreferencesStore.persist.rehydrate()
    render(<SettingsPage />)
    expect(font('Monospace')).toBeChecked()
    expect(document.documentElement.dataset.font).toBe('mono')

    await user.click(
      screen.getByRole('button', { name: 'Restore all defaults' }),
    )
    await user.click(
      within(
        await screen.findByRole('dialog', { name: 'Restore all defaults?' }),
      ).getByRole('button', { name: 'Restore all defaults' }),
    )
    expect(font('Default')).toBeChecked()
    expect(document.documentElement.dataset.font).toBe('default')
  })

  it('finds font size and contrast from the settings search', async () => {
    fakeRouter.reset('/settings?q=contrast')
    render(<SettingsPage />)
    expect(
      await screen.findByRole('switch', { name: 'More contrast' }),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('radiogroup', { name: 'Density' }),
    ).not.toBeInTheDocument()
  })

  it('finds a setting by its name wherever it is, in the group of its section', async () => {
    fakeRouter.reset('/settings?q=sample ratio')
    const view = render(<SettingsPage />)
    const found = screen.getByRole('region', { name: 'System administration' })
    expect(
      within(found).getByRole('link', { name: 'Tracing' }),
    ).toHaveAttribute('href', '/settings?section=tracing')
    expect(within(found).getByText('Sample ratio (0–1)')).toBeVisible()
    view.unmount()

    // A word that names General and none of its rows still leads there.
    fakeRouter.reset('/settings?q=appearance')
    const general = render(<SettingsPage />)
    expect(screen.getByRole('link', { name: 'General' })).toHaveAttribute(
      'href',
      '/settings?section=general',
    )
    general.unmount()

    fakeRouter.reset('/settings?q=no such setting')
    render(<SettingsPage />)
    expect(screen.getByText('No setting matches.')).toBeVisible()
  })

  it('finds no administrator section for a person who is not one', () => {
    auth.isSuperadmin = false
    fakeRouter.reset('/settings?q=sample ratio')
    render(<SettingsPage />)
    expect(screen.queryByRole('link', { name: 'Tracing' })).toBeNull()
    expect(screen.getByText('No setting matches.')).toBeVisible()
  })

  it('draws each theme sample with the values of the tokens', () => {
    const css = readFileSync(
      join(process.cwd(), 'src/styles/tokens.css'),
      'utf8',
    )
    // As the browser writes a color back, so a hex and an rgb() compare.
    const painted = (color: string) => {
      const probe = document.createElement('span')
      probe.style.background = color
      return probe.style.background
    }
    render(<SettingsPage />)
    for (const [theme, block] of [
      ['light', ':root'],
      ['dark', '.dark'],
      ['black', '.dark.black'],
    ] as const) {
      const at = css.indexOf(`\n${block} {`)
      const rule = css.slice(at, css.indexOf('\n}', at))
      const preview = document.getElementById(`theme-${theme}`)!
      const sample = Array.from(
        preview.querySelectorAll<HTMLElement>('[style]'),
        (part) => part.style.background,
      )
      for (const token of ['frame', 'canvas', 'surface'])
        expect(sample, `${theme}: ${token}`).toContain(
          painted(new RegExp(`--${token}: ([^;]+);`).exec(rule)![1]!),
        )
      // The accent is the token itself, so a sample has the one the console has.
      expect(preview.querySelectorAll('.bg-accent')).toHaveLength(1)
    }
  })

  it('chooses the editor that file links open, and resets to VS Code', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    const choice = screen.getByRole('combobox', {
      name: 'Editor for file links',
    })
    expect(choice).toHaveTextContent('VS Code')
    await user.click(choice)
    await user.click(await screen.findByRole('option', { name: 'GoLand' }))
    expect(useClientSettings.getState().editor).toBe('goland')
    await user.click(screen.getByRole('button', { name: /Changed · reset/ }))
    expect(useClientSettings.getState().editor).toBe('vscode')
  })

  it('keeps the SSH host the editor connects with, and resets it to empty', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.type(
      screen.getByRole('textbox', { name: 'SSH host for the editor' }),
      'me@devbox',
    )
    expect(useClientSettings.getState().editorSsh).toBe('me@devbox')
    await user.click(screen.getByRole('button', { name: /Changed · reset/ }))
    expect(useClientSettings.getState().editorSsh).toBe('')
  })

  it('keeps Restore all in the General header, never portaled into a top bar', () => {
    // The top bar has no page slot since; a stray one must not pull the button out.
    const bar = document.createElement('header')
    bar.dataset.slot = 'topbar'
    bar.innerHTML = '<div data-slot="page-actions"></div>'
    document.body.append(bar)
    try {
      render(<SettingsPage />)
      const button = screen.getByRole('button', {
        name: 'Restore all defaults',
      })
      expect(bar.contains(button)).toBe(false)
    } finally {
      bar.remove()
    }
  })

  it('names the edition once, and on Community lists what Engineer and Business add', async () => {
    // Settings › Edition opens this address.
    fakeRouter.reset('/settings' + '?section=edition')
    server.edition = 'community'
    const { unmount } = render(<SettingsPage />)
    expect(
      screen.getByRole('heading', { level: 1, name: 'Edition' }),
    ).toBeInTheDocument()
    expect(await screen.findByText('Olivares AI Community')).toBeInTheDocument()
    // The lists quote the summaries in docs/editions.md, not a console catalogue.
    const engineer = screen.getByRole('heading', {
      name: 'Olivares AI Engineer adds',
    })
    const adds = screen.getByRole('heading', {
      name: 'Olivares AI Business adds',
    })
    // Engineer comes first: the edition above Community, then the one above it.
    const headings = screen.getAllByRole('heading')
    expect(headings.indexOf(engineer)).toBeLessThan(headings.indexOf(adds))
    const lines = (heading: HTMLElement) => {
      const items = heading.parentElement?.querySelectorAll('li') ?? []
      return [...items].map((li) => li.textContent)
    }
    expect(lines(engineer)).toEqual(__EDITION_SUMMARIES__.engineer)
    expect(lines(adds)).toEqual(__EDITION_SUMMARIES__.business)
    // Commercial license is Engineer's line, not Business's.
    expect(lines(engineer).join(' ')).toContain('Commercial license')
    expect(lines(adds).join(' ')).not.toContain('commercial license')
    expect(
      screen.getByText(__EDITION_SUMMARIES__.enterprise[0]),
    ).toBeInTheDocument()
    expect(screen.queryByText('Tool pins')).toBeNull()
    unmount()

    // A Business build (the engine's "enterprise" build string) is named Business and
    // lists nothing it lacks.
    server.edition = 'enterprise'
    render(<SettingsPage />)
    expect(await screen.findByText('Olivares AI Business')).toBeInTheDocument()
    expect(
      screen.queryByRole('heading', { name: 'Olivares AI Business adds' }),
    ).toBeNull()
    expect(
      screen.queryByRole('heading', { name: 'Olivares AI Engineer adds' }),
    ).toBeNull()
    server.edition = 'community'
  })

  // C21a row 11 «Lo que activa la licencia: four families with state». A Community build has no
  // activation read (501), so for Business/Enterprise licenses the page lists the four families
  // itself from LicenseStatus.addons; Engineer and unlicensed Community installs never see
  // "Not in your license" Business family rows.
  describe('Settings › Edition on Community: what the license activates', () => {
    const FAMILIES = [
      'Regulated Operations',
      'AI Runtime Security',
      'Compliance Packs',
      'Identity & Scale',
    ]
    const licenseWith = (
      addons?: LicenseStatusDTO['addons'],
      tier: LicenseStatusDTO['licensed_edition'] = 'business',
    ) => {
      server.licensedEdition = tier
      return vi.spyOn(consoleApi, 'getLicense').mockResolvedValue({
        edition: 'community',
        licensed_edition: tier,
        hot_apply: true,
        status: 'valid',
        source: 'data-dir',
        managed_externally: false,
        licensee: 'Families Fixture',
        ...(addons ? { addons } : {}),
      })
    }
    const listed = async () => {
      fakeRouter.reset('/settings' + '?section=edition')
      render(<SettingsPage />)
      const heading = await screen.findByRole('heading', {
        name: 'What your license activates',
      })
      return within(heading.closest('section')!)
    }

    it('lists the four families in one boxed list for a Business license, none held without them in the license', async () => {
      licenseWith()
      const list = await listed()
      const rows = list.getAllByRole('listitem')
      expect(rows.map((row) => row.querySelector('span')?.textContent)).toEqual(
        FAMILIES,
      )
      for (const row of rows)
        expect(within(row).getByText('Not in your license')).toBeVisible()
      expect(list.queryByText(/^In your license/)).toBeNull()
    })

    it('lists the four families for an Enterprise contract license as well', async () => {
      licenseWith(['regulated'], 'enterprise')
      const list = await listed()
      expect(list.getAllByRole('listitem')).toHaveLength(4)
      expect(
        list.getByText('In your license; runs in Olivares AI Business'),
      ).toBeVisible()
    })

    it.each([
      ['an Engineer license', 'engineer'],
      ['a Community installation with no commercial license', 'community'],
      ['an unlicensed Community installation', undefined],
    ] as const)(
      'hides the Business families list on %s',
      async (_label, tier) => {
        licenseWith(undefined, tier)
        fakeRouter.reset('/settings' + '?section=edition')
        render(<SettingsPage />)
        await screen.findByRole('heading', {
          name: 'Olivares AI Engineer adds',
        })
        expect(
          screen.queryByRole('heading', {
            name: 'What your license activates',
          }),
        ).toBeNull()
        expect(screen.queryByText('Not in your license')).toBeNull()
      },
    )

    it('says which family the license holds, and that it runs in Olivares AI Business', async () => {
      licenseWith(['identity-scale'])
      const list = await listed()
      const rows = list.getAllByRole('listitem')
      expect(
        within(rows[3]).getByText(
          'In your license; runs in Olivares AI Business',
        ),
      ).toBeVisible()
      for (const row of rows.slice(0, 3))
        expect(within(row).getByText('Not in your license')).toBeVisible()
    })

    it('reads a family id it does not list as nothing, never as a fifth family', async () => {
      // A family a newer engine may add: outside the four this console's contract names.
      const newer: string = 'invented-family'
      licenseWith([newer] as LicenseStatusDTO['addons'])
      const list = await listed()
      expect(list.getAllByRole('listitem')).toHaveLength(4)
      expect(list.queryByText(/^In your license/)).toBeNull()
    })

    it('is not drawn for a person who cannot read the license, and reads nothing for them', async () => {
      auth.isSuperadmin = false
      licenseWith(['regulated'])
      fakeRouter.reset('/settings' + '?section=edition')
      render(<SettingsPage />)
      await screen.findByText('Olivares AI Community')
      expect(
        screen.queryByRole('heading', { name: 'What your license activates' }),
      ).toBeNull()
      expect(consoleApi.getLicense).not.toHaveBeenCalled()
    })

    it('is not drawn on a Business build, whose activation list holds the families', async () => {
      server.edition = 'enterprise'
      licenseWith(['regulated'])
      fakeRouter.reset('/settings' + '?section=edition')
      render(<SettingsPage />)
      // The license panel is drawn (its heading names the edition the installation holds).
      await screen.findAllByRole('heading', { level: 3 })
      expect(
        screen.queryByRole('heading', { name: 'What your license activates' }),
      ).toBeNull()
      server.edition = 'community'
    })
  })

  // On the licensed build an Engineer license read «Business» in Settings › Edition
  // and About, because both named the build. Each names the edition the installation holds.
  it.each([
    ['community', undefined, 'Olivares AI Community'],
    ['enterprise', 'engineer', 'Olivares AI Engineer'],
    ['enterprise', 'business', 'Olivares AI Business'],
    [
      'enterprise',
      'enterprise',
      'Olivares AI Business (Olivares AI Enterprise contract)',
    ],
  ] as const)(
    'names a %s build with a %s license %s, on the license panel, the Edition row and About',
    async (build, licensed, name) => {
      server.edition = build
      server.licensedEdition = licensed
      // A system administrator reads it at the head of the license panel.
      fakeRouter.reset('/settings' + '?section=edition')
      const panel = render(<SettingsPage />)
      expect(
        await screen.findByRole('heading', { level: 3, name }),
      ).toBeInTheDocument()
      panel.unmount()

      // Everyone else reads the Edition row.
      auth.isSuperadmin = false
      fakeRouter.reset('/settings' + '?section=edition')
      const row = render(<SettingsPage />)
      const term = await screen.findByText('Edition', { selector: 'dt' })
      expect(term.nextElementSibling?.textContent).toBe(name)
      row.unmount()

      // About signs the product with it, as the status bar does.
      auth.isSuperadmin = true
      fakeRouter.reset('/settings')
      const user = userEvent.setup()
      render(<SettingsPage />)
      await user.click(screen.getByRole('button', { name: 'About' }))
      expect(
        await screen.findByText(`${name} v-test-settings`),
      ).toBeInTheDocument()
      server.edition = 'community'
    },
  )

  it('shows this installation on About', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'About' }))
    expect(
      screen.queryByText('v-test-settings'),
      'settings about Effect: owned panel was not mounted',
    ).not.toBeNull()
    expect(screen.getByText('Admin Operator')).toBeInTheDocument()
  })
  it('shows Community without license placeholders and identifies the signed-in person', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'About' }))
    expect(
      screen.getByText('Community edition — no license needed'),
    ).toBeInTheDocument()
    expect(screen.queryByText('Licensed to')).not.toBeInTheDocument()
    expect(screen.queryByText('License status')).not.toBeInTheDocument()
    expect(screen.getByText('Admin Operator')).toBeInTheDocument()
    expect(screen.getByText('admin@example.com')).toBeInTheDocument()
    expect(screen.getByText('user:01a10672-test')).toBeVisible()
  })

  // A2's About: the product at the head, then titled groups of boxed facts; only the
  // version and the principal ID are copied, the two a person pastes into a report.
  it('places About in titled boxed groups, with a copy for the version and the ID only', async () => {
    server.build = {
      commit: '97307a8c0ffee1234567890abcdef1234567890a',
      date: '2026-11-06T10:00:00Z',
      os: 'linux',
      arch: 'amd64',
    }
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'About' }))
    expect(
      screen.getByText('Olivares AI Community v-test-settings'),
    ).toBeInTheDocument()
    expect(screen.getByText('Built Nov 6, 2026 · linux/amd64')).toBeVisible()
    const installation = screen.getByRole('region', {
      name: 'This installation',
    })
    expect(within(installation).getByTestId('about-version')).toHaveTextContent(
      /^v-test-settings$/,
    )
    expect(within(installation).getByText('97307a8')).toBeVisible()
    expect(within(installation).getByText('sqlite')).toBeVisible()
    const you = screen.getByRole('region', { name: 'You' })
    expect(within(you).getByText('Admin Operator')).toBeVisible()
    const copies = screen
      .getAllByRole('button', { name: /^Copy / })
      .map((button) => button.getAttribute('aria-label'))
    expect(copies).toStrictEqual(['Copy Version', 'Copy Principal ID'])
  })

  it('links the notices of the third-party software this console ships', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'About' }))
    const notices = screen.getByRole('region', { name: 'Third-party software' })
    const links = within(notices)
      .getAllByRole('link')
      .map((link) => [
        link.textContent,
        link.getAttribute('aria-label'),
        link.getAttribute('href'),
      ])
    expect(links).toStrictEqual([
      [
        'Package notices',
        'Package notices, for Console packages',
        '/licenses/console.json',
      ],
      [
        'SIL OFL 1.1',
        'SIL OFL 1.1, for Inter, Space Grotesk and JetBrains Mono',
        '/licenses/fonts/OFL.txt',
      ],
      [
        'Apache 2.0',
        'Apache 2.0, for ACP Registry',
        '/licenses/acp-registry/LICENSE.txt',
      ],
      ['MIT', 'MIT, for Lobe Icons', '/licenses/lobe-icons/LICENSE.txt'],
      [
        'CC0 1.0',
        'CC0 1.0, for Simple Icons',
        '/licenses/simple-icons/LICENSE.txt',
      ],
      ['MIT', 'MIT, for Whisper', '/licenses/whisper/Whisper-MIT.txt'],
    ])
  })

  it('offers a system administrator the channel and the step to a newer release', async () => {
    const get = vi.spyOn(updatesApi, 'get').mockResolvedValue({
      edition: 'community',
      version: 'v-test-settings',
      channel: 'stable',
      available: '0.11',
      update_available: true,
      running_sessions: 0,
    })
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'About' }))
    expect(
      await screen.findByRole('link', { name: 'Update to 0.11' }),
    ).toHaveAttribute('href', '/updates')
    expect(screen.getByText('stable')).toBeVisible()
    expect(get).toHaveBeenCalledTimes(1)
  })

  it('offers no step to a newer release when the engine runs the newest', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      edition: 'community',
      version: 'v-test-settings',
      channel: 'stable',
      update_available: false,
      running_sessions: 0,
    })
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'About' }))
    expect(await screen.findByText('stable')).toBeVisible()
    expect(screen.queryByRole('link', { name: /^Update to / })).toBeNull()
  })

  it('reads no update facts for a person who is not a system administrator', async () => {
    auth.isSuperadmin = false
    const get = vi.spyOn(updatesApi, 'get')
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'About' }))
    expect(screen.getByText('Admin Operator')).toBeVisible()
    expect(get).not.toHaveBeenCalled()
    expect(screen.queryByRole('link', { name: /^Update to / })).toBeNull()
  })

  it('links the proof of origin only for a person who may open it', async () => {
    const user = userEvent.setup()
    const { unmount } = render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'About' }))
    expect(
      screen.getByRole('link', { name: 'Check the proof of origin' }),
    ).toHaveAttribute('href', '/attestation')
    unmount()
    auth.denied.add('observability:attestation:read')
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: 'About' }))
    expect(
      screen.queryByRole('link', { name: 'Check the proof of origin' }),
    ).toBeNull()
  })

  it.each(['valid', 'expired'])(
    'preserves the %s license and its owner on About',
    async (status) => {
      server.license = { status, licensee: 'Example Organization' }
      const user = userEvent.setup()
      render(<SettingsPage />)
      await user.click(screen.getByRole('button', { name: 'About' }))
      expect(screen.getByText(status)).toBeInTheDocument()
      expect(screen.getByText('Example Organization')).toBeInTheDocument()
      expect(screen.queryByText(/no license needed/)).not.toBeInTheDocument()
    },
  )

  it('opens ?section=setup on load, with its row marked current', async () => {
    fakeRouter.reset('/settings' + '?section=setup')
    render(<SettingsPage />)
    expect(
      await screen.findByRole('region', { name: 'Setup wizard' }),
    ).toBeVisible()
    expect(screen.getByRole('button', { name: 'Setup' })).toHaveAttribute(
      'aria-current',
      'page',
    )
  })

  it('offers Setup only where its page opens, and an address to it otherwise says it is for a system administrator, not General', () => {
    auth.denied.add('system:admin')
    fakeRouter.reset('/settings' + '?section=setup')
    render(<SettingsPage />)
    expect(screen.queryByRole('button', { name: 'Setup' })).toBeNull()
    expect(screen.queryByRole('region', { name: 'Setup wizard' })).toBeNull()
    expect(screen.getByRole('heading', { name: 'Setup' })).toBeInTheDocument()
    expect(
      screen.getByText(/ask a system administrator to view or change it/i),
    ).toBeInTheDocument()
    expect(screen.queryByRole('radiogroup', { name: 'Theme' })).toBeNull()
    // The list does not say General is the page while another page's notice shows.
    expect(screen.getByRole('button', { name: 'General' })).not.toHaveAttribute(
      'aria-current',
    )
    // the regression: Permissions is open to everyone, under the person's own group.
    expect(
      screen.getByRole('button', { name: 'Permissions' }),
    ).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'You' })).toBeInTheDocument()
  })

  it('takes Setup out of the list once setup is done, and still opens it by its address', () => {
    setup.done = true
    const view = render(<SettingsPage />)
    expect(screen.queryByRole('button', { name: 'Setup' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Edition' })).toBeVisible()
    view.unmount()
    fakeRouter.reset('/settings' + '?section=setup')
    render(<SettingsPage />)
    expect(screen.getByRole('region', { name: 'Setup wizard' })).toBeVisible()
    setup.done = false
  })

  it('shows search results, not the hosted section, while the search holds a query', async () => {
    fakeRouter.reset('/settings' + '?section=setup&q=theme')
    const view = render(<SettingsPage />)
    expect(
      await screen.findByRole('radiogroup', { name: 'Theme' }),
    ).toBeVisible()
    expect(screen.queryByRole('region', { name: 'Setup wizard' })).toBeNull()
    fakeRouter.reset('/settings' + '?section=setup')
    view.rerender(<SettingsPage />)
    expect(
      await screen.findByRole('region', { name: 'Setup wizard' }),
    ).toBeVisible()
  })

  it('keeps what was typed in the open section while a search is over it', async () => {
    fakeRouter.reset('/settings' + '?section=setup')
    const view = render(<SettingsPage />)
    await userEvent
      .setup()
      .type(await screen.findByRole('textbox', { name: 'Setup note' }), 'Draft')
    fakeRouter.reset('/settings' + '?section=setup&q=theme')
    view.rerender(<SettingsPage />)
    expect(
      await screen.findByRole('radiogroup', { name: 'Theme' }),
    ).toBeVisible()
    expect(screen.queryByRole('textbox', { name: 'Setup note' })).toBeNull()
    fakeRouter.reset('/settings' + '?section=setup')
    view.rerender(<SettingsPage />)
    expect(
      await screen.findByRole('textbox', { name: 'Setup note' }),
    ).toHaveValue('Draft')
  })

  it('offers as a start page only pages this installation runs', async () => {
    const user = userEvent.setup()
    const startPages = async () => {
      await user.click(screen.getByRole('combobox', { name: 'Start page' }))
      const options = within(await screen.findByRole('listbox'))
        .getAllByRole('option')
        .map((option) => option.textContent?.trim())
      await user.keyboard('{Escape}')
      return options
    }
    const all = render(<SettingsPage />)
    expect(await startPages()).toEqual([
      'Overview',
      'Sessions',
      'Workspace',
      'Providers',
      ...(businessDeploy ? ['Deployment'] : []),
    ])
    all.unmount()

    useModulesStore.getState().setOff(['deploy'])
    render(<SettingsPage />)
    expect(await startPages()).not.toContain('Deployment')
  })
})

// The Cockpit is Engineer's: the two rows about it are drawn where the edition has it, so a
// Community server, and a tree without its folder, says nothing of it.
describe('Settings > the Cockpit', () => {
  const engineer = () => {
    server.edition = 'enterprise'
    server.licensedEdition = 'engineer'
    server.license = { status: 'valid', licensee: '' }
  }
  afterEach(() => {
    server.edition = 'community'
  })

  it('has no row on a server without it', () => {
    render(<SettingsPage />)
    expect(
      screen.queryByRole('switch', { name: 'Open the Cockpit first' }),
    ).toBeNull()
    expect(
      screen.queryByRole('radiogroup', { name: 'Show sessions as' }),
    ).toBeNull()
  })

  it.runIf(HOLDS_EDITION_FOLDERS)(
    'opens first as the start page, whichever of the two rows says so',
    async () => {
      engineer()
      const user = userEvent.setup()
      render(<SettingsPage />)
      const appearance = screen.getByRole('region', { name: 'Appearance' })
      const first = within(appearance).getByRole('switch', {
        name: 'Open the Cockpit first',
      })
      const start = screen.getByRole('combobox', { name: 'Start page' })
      expect(first).not.toBeChecked()
      await user.click(first)
      expect(first).toBeChecked()
      expect(start).toHaveTextContent('Cockpit')
      expect(useClientSettings.getState().startPage).toBe('sessionsInWork')
      expect(usePreferencesStore.getState().openCockpitFirst).toBe(true)

      await user.click(start)
      await user.click(await screen.findByRole('option', { name: 'Overview' }))
      expect(first).not.toBeChecked()
      expect(usePreferencesStore.getState().openCockpitFirst).toBe(false)
    },
  )

  it.runIf(HOLDS_EDITION_FOLDERS)(
    'draws the sessions as cards, rows or terminals, and restores cards',
    async () => {
      engineer()
      const user = userEvent.setup()
      render(<SettingsPage />)
      const shapes = screen.getByRole('radiogroup', {
        name: 'Show sessions as',
      })
      await user.click(within(shapes).getByRole('radio', { name: 'Terminals' }))
      expect(usePreferencesStore.getState().showSessionsAs).toBe('terminals')
      await user.click(
        screen.getByRole('button', { name: 'Restore all defaults' }),
      )
      await user.click(
        within(
          await screen.findByRole('dialog', { name: 'Restore all defaults?' }),
        ).getByRole('button', { name: 'Restore all defaults' }),
      )
      expect(usePreferencesStore.getState().showSessionsAs).toBe('cards')
    },
  )
})

const badgeFixture = vi.hoisted(() => ({ edition: null as string | null }))
vi.mock('@/features/console/use-edition-badge', () => ({
  useEditionBadge: () => ({
    edition: badgeFixture.edition,
    shown: true,
    canSave: true,
    setShown: async () => {},
    saving: false,
    saveError: false,
    loadError: false,
  }),
}))

it('shows the active commercial badge and one visibility setting in Edition', async () => {
  badgeFixture.edition = 'enterprise'
  fakeRouter.reset('/settings' + '?section=edition')
  render(<SettingsPage />)
  expect(
    screen.getByLabelText(
      'Olivares AI Business (Olivares AI Enterprise contract)',
    ),
  ).toBeInTheDocument()
  expect(
    screen.getByRole('switch', { name: 'Show edition badge' }),
  ).toBeChecked()
})

describe('Settings > section list', () => {
  const label = (id: string) => i18n.t(`nav.${id}`, { ns: 'settings' })
  // A hosted page is listed only where that page opens: those rows are tested above. A
  // section that asks a permission of its own (My accounts) is listed only for its holders:
  // features/settings/sections.test.ts holds who that is.
  const own = SETTINGS_SECTIONS.filter(
    (s) => !('view' in s) && !('requires' in s),
  )
  // A section an edition folder fills (Report signing is Reporting's, Business) is
  // listed where the tree holds that folder: the Community export withholds Business-only
  // slots while keeping Community slots such as Dictation. Only the licensed build has the
  // console's appearance, whose folder is in its overlay.
  const offered = own.filter(
    (s) =>
      !('slot' in s) ||
      Boolean(EDITION_SLOTS[s.slot]) ||
      (HOLDS_EDITION_FOLDERS && s.id !== 'consoleAppearance'),
  )

  it.each(offered.map((s) => s.id))('lists %s for an administrator', (id) => {
    render(<SettingsPage />)
    expect(screen.getByRole('button', { name: label(id) })).toBeVisible()
  })

  it.each(own.map((s) => [s.id, s.adminOnly] as const))(
    'lists %s for anyone else only when it is not administrator-only',
    (id, adminOnly) => {
      auth.isSuperadmin = false
      render(<SettingsPage />)
      const row = screen.queryByRole('button', { name: label(id) })
      if (adminOnly) expect(row).toBeNull()
      else expect(row).toBeVisible()
    },
  )

  // A person confined to one department keeps vendor keys of their own and no account.
  it.each([true, false])(
    'shows the vendor keys in My accounts, and the accounts only to whoever may make one (%s)',
    (makes) => {
      auth.isSuperadmin = false
      if (!makes) auth.denied.add('sessions:own-account:write')
      fakeRouter.reset('/settings' + '?section=accounts')
      render(<SettingsPage />)
      expect(
        screen.getByRole('heading', { level: 1, name: label('accounts') }),
      ).toBeInTheDocument()
      expect(
        screen.getByRole('region', { name: 'Your vendor keys' }),
      ).toBeInTheDocument()
      expect(
        screen.queryAllByRole('region', { name: 'Your accounts' }),
      ).toHaveLength(makes ? 1 : 0)
    },
  )

  // The list draws its three groups by itself; the search groups by the section's own word.
  it('lists every section under the group it names', () => {
    render(<SettingsPage />)
    for (const { id, group } of offered) {
      const row = screen.getByRole('button', { name: label(id) })
      expect(row.closest('section'), id).toHaveTextContent(
        i18n.t(`groups.${group}`, { ns: 'settings' }),
      )
    }
  })

  it('opens Session idle by its row, under the section title', async () => {
    const user = userEvent.setup()
    render(<SettingsPage />)
    await user.click(screen.getByRole('button', { name: label('sessionIdle') }))
    expect(
      screen.getByRole('region', { name: 'Session idle panel' }),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('heading', { level: 1, name: label('sessionIdle') }),
    ).toBeInTheDocument()
  })

  // Every section of Settings is titled by the page's one h1, as its siblings are: Tracing
  // drew an h2 of its own instead, so its address had no page title at all.
  it('opens Tracing from its address under the section title', () => {
    fakeRouter.reset('/settings' + '?section=tracing')
    render(<SettingsPage />)
    expect(
      screen.getByRole('heading', { level: 1, name: label('tracing') }),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('heading', { level: 2, name: label('tracing') }),
    ).toBeNull()
  })

  it('opens Dictation in Community Settings for non-admin users with mic toggle, hold-to-talk, and mic test', () => {
    auth.isSuperadmin = false
    fakeRouter.reset('/settings' + '?section=dictation')
    render(<SettingsPage />)
    expect(
      screen.getByRole('heading', { level: 1, name: label('dictation') }),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('heading', { level: 2, name: label('dictation') }),
    ).toBeNull()
    expect(
      screen.getByRole('switch', { name: 'Dictation in the message box' }),
    ).toBeInTheDocument()
    expect(screen.getByText('Hold to talk')).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Try it' })).toBeInTheDocument()
  })

  it('opens Session idle from its address for an administrator', () => {
    fakeRouter.reset('/settings' + '?section=sessionIdle')
    render(<SettingsPage />)
    expect(
      screen.getByRole('region', { name: 'Session idle panel' }),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: label('sessionIdle') }),
    ).toHaveAttribute('aria-current', 'page')
  })

  it.each(SETTINGS_SECTIONS.filter((s) => s.adminOnly).map((s) => s.id))(
    'says the address of %s is for a system administrator, not General, when the person is not one',
    (id) => {
      auth.isSuperadmin = false
      fakeRouter.reset('/settings' + `?section=${id}`)
      render(<SettingsPage />)
      expect(
        screen.getByRole('heading', {
          name: i18n.t(`nav.${id}`, { ns: 'settings' }),
        }),
      ).toBeInTheDocument()
      expect(
        screen.getByText(/ask a system administrator to view or change it/i),
      ).toBeInTheDocument()
      expect(
        screen.queryByRole('heading', {
          name: i18n.t('general.title', { ns: 'settings' }),
        }),
      ).toBeNull()
    },
  )

  it.each(['sessionDefaults', 'nothing-here'])(
    'opens General for the unknown address ?section=%s',
    (id) => {
      fakeRouter.reset('/settings' + `?section=${id}`)
      render(<SettingsPage />)
      expect(
        screen.getByRole('heading', {
          name: i18n.t('general.title', { ns: 'settings' }),
        }),
      ).toBeInTheDocument()
      expect(
        screen.getByRole('button', { name: label('general') }),
      ).toHaveAttribute('aria-current', 'page')
    },
  )
})
