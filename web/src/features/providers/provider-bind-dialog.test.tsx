// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, expect, it, vi } from 'vitest'
import './i18n'
const { api, auth, edition } = vi.hoisted(() => ({
  api: { listProfiles: vi.fn(), getProfile: vi.fn(), patchProfile: vi.fn() },
  auth: { can: () => true, activeTenant: 'tenant', principal: null },
  // The edition this server holds: Community unless a test says Engineer.
  edition: { engineer: false },
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))
vi.mock('@/features/edition-slots', async (original) => {
  const actual = await original<typeof import('@/features/edition-slots')>()
  return {
    EDITION_SLOTS: new Proxy(actual.EDITION_SLOTS, {
      get: (slots, name) =>
        name === 'sharedProfileCreate'
          ? edition.engineer
            ? () => Promise.resolve({} as never)
            : undefined
          : Reflect.get(slots, name),
    }),
  }
})
vi.mock('@/features/console/commercial-edition', async (original) => ({
  ...(await original<typeof import('@/features/console/commercial-edition')>()),
  useLicensedCapability: () => ({
    readsStored: edition.engineer,
    canAuthor: edition.engineer,
  }),
}))
vi.mock('@/lib/api/sessions/api', async (original) => ({
  ...(await original<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: api,
}))
import { useNewSessionDialog } from '@/features/first-hour/new-session-store'
import engineTools from '@/features/agentops/engine-tools.fixture.json'
import { setEngineTools } from '@/lib/api/sessions/engine-tools'
import { EngineToolsComing } from '@/lib/api/sessions/engine-tools-coming'
import { createTestQueryClient, renderWithProviders } from '@/test/intel'
import { ProviderBindDialog } from './provider-bind-dialog'
const profile = {
  profile_ref: 'pp_codex',
  driver: 'codex',
  display_name: 'Local agent',
  state: 'active',
  local_environment: true,
  operable: true,
  environment_ref: 'env1',
}
beforeEach(() => {
  vi.clearAllMocks()
  auth.can = () => true
  api.listProfiles.mockResolvedValue({
    items: [
      profile,
      {
        ...profile,
        profile_ref: 'pp_claude',
        driver: 'claude',
        display_name: 'Other agent',
      },
    ],
    has_more: false,
  })
  api.getProfile.mockResolvedValue(profile)
  api.patchProfile.mockResolvedValue(profile)
})
function show() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <ProviderBindDialog
        record={{
          default_model: null,
          provider_ref: 'prv_local',
          kind: 'ollama',
          display_name: 'Ollama local',
          state: 'active',
        }}
        open
        onOpenChange={() => {}}
      />
    </QueryClientProvider>,
  )
}
it('binds only a compatible profile through the existing managed provider contract', async () => {
  show()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('combobox'))
  await user.click(await screen.findByRole('option', { name: /Local agent/ }))
  expect(
    screen.queryByRole('option', { name: /Other agent/ }),
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Use with an account' }))
  await waitFor(() =>
    expect(api.patchProfile).toHaveBeenCalledWith(
      'pp_codex',
      {
        provider_record_ref: 'prv_local',
        auth_source: 'managed_injection',
      },
      expect.objectContaining({ dispatchGuard: expect.any(Function) }),
    ),
  )
  // The profile is checked in the tenant it is bound in.
  expect(api.getProfile).toHaveBeenCalledWith(
    'pp_codex',
    expect.objectContaining({ tenant: 'tenant' }),
  )
})
it('rechecks profile state before changing a binding', async () => {
  show()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('combobox'))
  await user.click(await screen.findByRole('option', { name: /Local agent/ }))
  api.getProfile.mockResolvedValue({ ...profile, state: 'retired' })
  await user.click(screen.getByRole('button', { name: 'Use with an account' }))
  await waitFor(() => expect(api.getProfile).toHaveBeenCalled())
  expect(api.patchProfile).not.toHaveBeenCalled()
})

it('offers a profile that is an account by its account name, never its reference', async () => {
  api.listProfiles.mockResolvedValue({
    items: [
      {
        profile_ref: 'pp_account',
        driver: 'codex',
        account_name: 'codex-b',
        state: 'active',
        local_environment: true,
        operable: true,
        environment_ref: 'env1',
      },
    ],
    has_more: false,
  })
  show()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('combobox'))
  expect(
    await screen.findByRole('option', { name: /^codex-b/ }),
  ).toBeInTheDocument()
  expect(
    screen.queryByRole('option', { name: /pp_account/ }),
  ).not.toBeInTheDocument()
})

// HU-R33: the console offered a local Ollama endpoint to Codex only, while OpenCode is the
// local default and the engine binds both (recordServesDriver).
it('offers an OpenCode profile for a local endpoint, and still a Codex one', async () => {
  api.listProfiles.mockResolvedValue({
    items: [
      profile,
      {
        ...profile,
        profile_ref: 'pp_opencode',
        driver: 'opencode',
        display_name: 'OpenCode agent',
      },
    ],
    has_more: false,
  })
  show()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('combobox'))
  expect(
    await screen.findByRole('option', { name: /OpenCode agent/ }),
  ).toBeInTheDocument()
  expect(
    screen.getByRole('option', { name: /Local agent/ }),
  ).toBeInTheDocument()
})

// Root 22:12Z (FH d4af6c7a): OpenCode is held to a vendor key only at the vendor's own
// address, so a key with a custom base URL is not offered to an OpenCode profile.
it('offers an OpenCode profile for a vendor key only at its own address', async () => {
  const opencode = {
    ...profile,
    profile_ref: 'pp_opencode',
    driver: 'opencode',
    display_name: 'OpenCode agent',
  }
  api.listProfiles.mockResolvedValue({ items: [opencode], has_more: false })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const key = {
    default_model: null,
    provider_ref: 'prv_key',
    kind: 'anthropic' as const,
    display_name: 'Anthropic key',
    state: 'active' as const,
  }
  const view = render(
    <QueryClientProvider client={client}>
      <ProviderBindDialog record={key} open onOpenChange={() => {}} />
    </QueryClientProvider>,
  )
  const user = userEvent.setup()
  await user.click(await screen.findByRole('combobox'))
  expect(
    await screen.findByRole('option', { name: /OpenCode agent/ }),
  ).toBeInTheDocument()
  view.unmount()
  render(
    <QueryClientProvider client={client}>
      <ProviderBindDialog
        record={{ ...key, base_url: 'https://gateway.example/v1' }}
        open
        onOpenChange={() => {}}
      />
    </QueryClientProvider>,
  )
  expect(
    await screen.findByText(
      "No account of a tool that runs on Anthropic key yet. Start a session on this key: the tool's account is set up when the session starts.",
    ),
  ).toBeInTheDocument()
  expect(screen.queryByRole('option', { name: /OpenCode agent/ })).toBeNull()
})

it('announces a refused bind inside the dialog', async () => {
  api.patchProfile.mockRejectedValue(new Error('the engine refused the bind'))
  show()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('combobox'))
  await user.click(await screen.findByRole('option', { name: /Local agent/ }))
  await user.click(screen.getByRole('button', { name: 'Use with an account' }))
  expect(
    await within(screen.getByRole('dialog')).findByRole('alert'),
  ).toHaveTextContent('the engine refused the bind')
})

// A Community developer's own key, before the first session: no account of a tool exists
// yet. The dialog names the step every edition has (a session on this key sets the tool's
// account up), and never sends the person to a page placed above Community (adding an
// account nobody owns is shared providers, Olivares AI Engineer).
it('offers a session on the key when no account runs on it yet, and no Engineer page', async () => {
  api.listProfiles.mockResolvedValue({ items: [], has_more: false })
  useNewSessionDialog.setState({ open: false, draft: null, advanced: null })
  const closed = vi.fn()
  const client = createTestQueryClient()
  render(
    <QueryClientProvider client={client}>
      <ProviderBindDialog
        record={{
          default_model: null,
          provider_ref: 'prv_zen',
          kind: 'anthropic',
          display_name: 'My key',
          state: 'active',
        }}
        open
        onOpenChange={closed}
      />
    </QueryClientProvider>,
  )
  const dialog = await screen.findByRole('dialog')
  expect(
    await within(dialog).findByText(
      "No account of a tool that runs on My key yet. Start a session on this key: the tool's account is set up when the session starts.",
    ),
  ).toBeInTheDocument()
  // No empty list to choose from, no dead primary action, no link to a paid page.
  expect(within(dialog).queryByRole('combobox')).not.toBeInTheDocument()
  expect(
    within(dialog).queryByRole('button', { name: 'Use with an account' }),
  ).not.toBeInTheDocument()
  expect(within(dialog).queryAllByRole('link')).toEqual([])
  expect(dialog).not.toHaveTextContent(/Provider profiles|AI tools/)
  const user = userEvent.setup()
  await user.click(
    within(dialog).getByRole('button', { name: 'Start a session' }),
  )
  expect(closed).toHaveBeenCalledWith(false)
  expect(useNewSessionDialog.getState()).toMatchObject({
    open: true,
    draft: { tool: 'claude' },
  })
})

// Which accounts run on the key is the engine's tool table's to say, and the console paints
// before the table is here (engine-tools-coming.ts).
it("does not say that no account runs on the key before the engine's tool table is here", async () => {
  setEngineTools([])
  const view = (coming: boolean) => (
    <EngineToolsComing.Provider value={coming}>
      <ProviderBindDialog
        record={{
          default_model: null,
          provider_ref: 'prv_local',
          kind: 'ollama',
          display_name: 'Ollama local',
          state: 'active',
        }}
        open
        onOpenChange={() => {}}
      />
    </EngineToolsComing.Provider>
  )
  const queryClient = createTestQueryClient()
  const { rerender } = renderWithProviders(view(true), { queryClient })
  await waitFor(() =>
    expect(
      queryClient
        .getQueryCache()
        .findAll({ predicate: (query) => query.state.status === 'success' }),
    ).not.toHaveLength(0),
  )
  // Drawn with the accounts' answer in hand.
  rerender(view(true))
  expect(screen.queryByText(/^No account of a tool that runs on/)).toBeNull()
  expect(screen.queryByRole('combobox')).toBeNull()

  setEngineTools(engineTools.tools)
  rerender(view(false))
  expect(await screen.findByRole('combobox')).toBeVisible()
})

it('offers AI tools only where an account can be added there (Olivares AI Engineer)', async () => {
  edition.engineer = true
  try {
    api.listProfiles.mockResolvedValue({ items: [], has_more: false })
    show()
    const link = await screen.findByRole('link', { name: 'Open AI tools' })
    expect(link).toHaveAttribute('href', '/agent-tools')
    expect(
      screen.getByRole('button', { name: 'Start a session' }),
    ).toBeInTheDocument()
  } finally {
    edition.engineer = false
  }
})

it('names the account list and each account’s tool by its product name', async () => {
  show()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('combobox', { name: 'Account' }))
  expect(
    await screen.findByRole('option', { name: 'Local agent · Codex' }),
  ).toBeInTheDocument()
})
