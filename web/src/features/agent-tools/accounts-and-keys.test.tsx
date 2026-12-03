// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The accounts on AI tools and the API keys on Providers: each part under its own read
// tier. A reader of one sees that part and asks the engine for nothing of the other. A
// profile or binding reader with no account to open them through gets their own list,
// as their doors did.
import {
  renderIntel,
  renderWithProviders,
  testUserPrincipal,
} from '@/test/intel'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const auth = vi.hoisted(() => ({ perms: new Set<string>() }))

import { agentOpsApi } from '@/lib/api/sessions/api'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { keyReferencesApi } from '@/features/providers/key-references-api'
import { useModulesStore } from '@/stores/modules'
import { providersApi } from '@/features/providers/api'
import { ProvidersPage } from '@/features/providers/providers-page'
import { AccountsAndKeys } from './accounts-and-keys'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

const workClaude: ProviderAccountDTO = {
  account_ref: 'ppf_a',
  name: 'work-claude',
  driver: 'claude',
  environment_ref: 'xenv_1',
  state: 'active',
  home_mode: 'adopted',
  home_generation: 0,
  home_relative: '',
  isolation_level: 'shared',
  auth_source: 'provider_account_home',
  identity: '',
  identity_source: 'none',
  created_at: '2026-09-01T10:00:00Z',
  updated_at: '2026-09-01T10:00:00Z',
}

function authForView() {
  return {
    activeTenant: 't1',
    can: (p: string) => auth.perms.has(p),
    isSuperadmin: false,
    principal: testUserPrincipal('u1', 1),
  }
}

function mount(folded = false) {
  return renderWithProviders(<AccountsAndKeys folded={folded} />, {
    auth: authForView(),
  })
}

function mountProviders() {
  return renderIntel(<ProvidersPage />, { auth: authForView() })
}

beforeEach(() => {
  vi.restoreAllMocks()
  vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.spyOn(providersApi, 'list').mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'listBindings').mockResolvedValue({
    items: [],
    has_more: false,
  })
})

describe('accounts on AI tools', () => {
  it('an account-only reader gets the accounts and no key request', async () => {
    auth.perms = new Set(['sessions:account:read'])
    mount()
    expect(
      await screen.findByRole('heading', { name: 'Accounts' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'API keys' })).toBeNull()
    expect(agentOpsApi.listAccounts).toHaveBeenCalled()
    expect(providersApi.list).not.toHaveBeenCalled()
  })

  it('leaves the API keys to Providers: an account and key reader gets the accounts and no key request', async () => {
    auth.perms = new Set(['sessions:account:read', 'sessions:provider:read'])
    mount()
    expect(
      await screen.findByRole('heading', { name: 'Accounts' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'API keys' })).toBeNull()
    expect(providersApi.list).not.toHaveBeenCalled()
  })

  it('a key-only reader gets the API keys on Providers and no account request', async () => {
    auth.perms = new Set(['sessions:provider:read'])
    mountProviders()
    expect(
      await screen.findByRole('heading', { name: 'API keys' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Accounts' })).toBeNull()
    expect(providersApi.list).toHaveBeenCalled()
    expect(agentOpsApi.listAccounts).not.toHaveBeenCalled()
  })

  it('folded, the accounts are read only once opened', async () => {
    // A deployment administrator already has every account as a row of its tool.
    auth.perms = new Set(['sessions:account:read'])
    mount(true)
    const summary = screen.getByText(
      'All accounts: details, labels and bindings',
    )
    // The section is titled; its list is neither shown nor read until opened.
    expect(
      screen.getByRole('heading', { name: 'Accounts' }),
    ).toBeInTheDocument()
    expect(screen.queryByText(/^Tool accounts in this organization/)).toBeNull()
    expect(agentOpsApi.listAccounts).not.toHaveBeenCalled()
    await userEvent.setup().click(summary)
    expect(
      await screen.findByText('No provider accounts', { exact: false }),
    ).toBeInTheDocument()
    expect(agentOpsApi.listAccounts).toHaveBeenCalled()
    // Closing it again keeps the list (and any open detail or draft) mounted.
    await userEvent.setup().click(summary)
    expect(
      screen.getByText('No provider accounts', { exact: false }),
    ).toBeInTheDocument()
  })

  // The list used to be a page of its own and reached the fold. On AI tools it shares
  // the screen with the tools: one account row must not push them a screen down.
  it.each([
    ['empty', []],
    ['with one account', [workClaude]],
  ])(
    'the account list (%s) takes its own height, not the screen',
    async (_, items) => {
      auth.perms = new Set(['sessions:account:read'])
      vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
        items,
        has_more: false,
      })
      const { container } = mount()
      await screen.findByRole('heading', { name: 'Accounts' })
      await (items.length
        ? screen.findByText('work-claude')
        : screen.findByText('No provider accounts', { exact: false }))
      const regions = container.querySelectorAll('[data-slot="table-region"]')
      expect(regions.length).toBeGreaterThan(0)
      for (const region of regions)
        expect(region.className).not.toMatch(/100svh/)
    },
  )

  it('a profile-only reader gets the profiles, and nothing of accounts, keys or bindings', async () => {
    auth.perms = new Set(['sessions:profile:read'])
    mount()
    expect(
      await screen.findByRole('heading', { name: 'Provider profiles' }),
    ).toBeInTheDocument()
    expect(
      await screen.findByText('No provider profiles', { exact: false }),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('heading', { name: 'Source bindings' }),
    ).toBeNull()
    expect(agentOpsApi.listAccounts).not.toHaveBeenCalled()
    expect(providersApi.list).not.toHaveBeenCalled()
    expect(agentOpsApi.listBindings).not.toHaveBeenCalled()
  })

  it('a binding-only reader gets the source bindings, and nothing of profiles, accounts or keys', async () => {
    auth.perms = new Set(['sessions:profile-binding:read'])
    mount()
    expect(
      await screen.findByRole('heading', { name: 'Source bindings' }),
    ).toBeInTheDocument()
    expect(
      await screen.findByText('No source bindings', { exact: false }),
    ).toBeInTheDocument()
    expect(agentOpsApi.listBindings).toHaveBeenCalled()
    expect(agentOpsApi.listProfiles).not.toHaveBeenCalled()
    expect(agentOpsApi.listAccounts).not.toHaveBeenCalled()
    expect(providersApi.list).not.toHaveBeenCalled()
  })

  it('an account reader without profile read keeps the source bindings, which no account detail can show them', async () => {
    auth.perms = new Set([
      'sessions:account:read',
      'sessions:profile-binding:read',
    ])
    mount()
    expect(
      await screen.findByRole('heading', { name: 'Accounts' }),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('heading', { name: 'Source bindings' }),
    ).toBeInTheDocument()
    expect(agentOpsApi.listBindings).toHaveBeenCalled()
  })

  it('a reader of accounts and profiles finds profiles and bindings in each account, not again on the page', async () => {
    auth.perms = new Set([
      'sessions:account:read',
      'sessions:profile:read',
      'sessions:profile-binding:read',
    ])
    mount()
    expect(
      await screen.findByRole('heading', { name: 'Accounts' }),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('heading', { name: 'Provider profiles' }),
    ).toBeNull()
    expect(
      screen.queryByRole('heading', { name: 'Source bindings' }),
    ).toBeNull()
    expect(agentOpsApi.listProfiles).not.toHaveBeenCalled()
    expect(agentOpsApi.listBindings).not.toHaveBeenCalled()
  })

  it('a reader of none of them is told so and sends nothing', () => {
    auth.perms = new Set(['sessions:run:read'])
    mount()
    expect(screen.getByRole('status')).toHaveTextContent(
      'Your role cannot read the accounts of this organization.',
    )
    expect(screen.queryByRole('heading')).toBeNull()
    expect(agentOpsApi.listAccounts).not.toHaveBeenCalled()
    expect(providersApi.list).not.toHaveBeenCalled()
    expect(agentOpsApi.listProfiles).not.toHaveBeenCalled()
    expect(agentOpsApi.listBindings).not.toHaveBeenCalled()
  })
})

describe('provider key references on Providers', () => {
  it('a key-reference reader finds them here, at their anchor', async () => {
    auth.perms = new Set(['sessions:provider:read', 'models:keys:read'])
    const keys = vi
      .spyOn(keyReferencesApi, 'list')
      .mockResolvedValue({ items: [], has_more: false })
    mountProviders()
    const heading = await screen.findByRole('heading', {
      name: 'Provider key references',
    })
    expect(heading.closest('#provider-key-references')).not.toBeNull()
    expect(keys).toHaveBeenCalled()
  })

  it('a reader without key-reference read gets no part and no request', async () => {
    auth.perms = new Set(['sessions:provider:read'])
    const keys = vi.spyOn(keyReferencesApi, 'list')
    mountProviders()
    await screen.findByRole('heading', { name: 'API keys' })
    expect(
      screen.queryByRole('heading', { name: 'Provider key references' }),
    ).not.toBeInTheDocument()
    expect(keys).not.toHaveBeenCalled()
  })

  it('removes cached masked references as soon as the read permission is lost', async () => {
    auth.perms = new Set(['sessions:provider:read', 'models:keys:read'])
    const keys = vi.spyOn(keyReferencesApi, 'list').mockResolvedValue({
      items: [
        {
          id: 'ref1',
          ref_kind: 'api_key',
          provider_ref: 'personal',
          ext_id: '',
          name: 'Build service',
          workspace_ref: '',
          status: 'active',
          hint: '••••7890',
          owner_ref: '',
          created_at: '',
        },
      ],
      has_more: false,
    })
    const view = mountProviders()
    await screen.findByText('Build service')
    auth.perms.delete('models:keys:read')
    keys.mockClear()
    view.rerender(<ProvidersPage />)
    expect(screen.queryByText('Build service')).toBeNull()
    expect(
      screen.queryByRole('heading', { name: 'Provider key references' }),
    ).toBeNull()
    expect(keys).not.toHaveBeenCalled()
  })

  // The references are the models module's reads: with that module off on this node the
  // engine answers them module_not_enabled, so Providers neither asks for them nor shows them.
  it('leaves masked key references unread on Providers while the models module is off', async () => {
    auth.perms = new Set(['sessions:provider:read', 'models:keys:read'])
    useModulesStore.setState({ off: new Set(['models']) })
    const keys = vi
      .spyOn(keyReferencesApi, 'list')
      .mockResolvedValue({ items: [], has_more: false })
    try {
      mountProviders()
      await screen.findByRole('heading', { name: 'API keys' })
      expect(
        screen.queryByRole('heading', { name: 'Provider key references' }),
      ).toBeNull()
      expect(keys).not.toHaveBeenCalled()
    } finally {
      useModulesStore.setState({ off: new Set<string>() })
    }
  })
})

// The references were on AI tools under the account tier; Providers needs the key tier.
// Nobody who read them there loses them: a reader who cannot open Providers keeps them
// on AI tools, and only there.
describe('provider key references for a reader who cannot open Providers', () => {
  it('stay on AI tools, at their anchor', async () => {
    auth.perms = new Set(['sessions:account:read', 'models:keys:read'])
    const keys = vi
      .spyOn(keyReferencesApi, 'list')
      .mockResolvedValue({ items: [], has_more: false })
    mount()
    const heading = await screen.findByRole('heading', {
      name: 'Provider key references',
    })
    expect(heading.closest('#provider-key-references')).not.toBeNull()
    expect(keys).toHaveBeenCalled()
  })

  it('are not shown twice to a reader who can open Providers: one line leads there, at their anchor', async () => {
    auth.perms = new Set([
      'sessions:account:read',
      'sessions:provider:read',
      'models:keys:read',
    ])
    const keys = vi.spyOn(keyReferencesApi, 'list')
    mount()
    await screen.findByRole('heading', { name: 'Accounts' })
    expect(
      screen.queryByRole('heading', { name: 'Provider key references' }),
    ).not.toBeInTheDocument()
    expect(keys).not.toHaveBeenCalled()
    const line = screen.getByText(/API keys and their references are on/)
    expect(line.closest('#provider-key-references')).not.toBeNull()
    expect(
      within(line).getByRole('link', { name: 'Providers' }),
    ).toHaveAttribute('href', '/providers')
  })

  it('with models off, AI tools neither reads the masked references nor promises them', async () => {
    useModulesStore.setState({ off: new Set(['models']) })
    const keys = vi
      .spyOn(keyReferencesApi, 'list')
      .mockResolvedValue({ items: [], has_more: false })
    try {
      auth.perms = new Set(['sessions:account:read', 'models:keys:read'])
      const { unmount } = mount()
      await screen.findByRole('heading', { name: 'Accounts' })
      expect(
        screen.queryByRole('heading', { name: 'Provider key references' }),
      ).toBeNull()
      expect(keys).not.toHaveBeenCalled()
      unmount()
      auth.perms = new Set([
        'sessions:account:read',
        'sessions:provider:read',
        'models:keys:read',
      ])
      const second = mount()
      expect(await screen.findByText(/^API keys are on/)).toBeInTheDocument()
      expect(screen.queryByText(/their references/)).toBeNull()
      expect(keys).not.toHaveBeenCalled()
      second.unmount()
      auth.perms = new Set(['sessions:account:read', 'sessions:provider:read'])
      mount()
      expect(await screen.findByText(/^API keys are on/)).toBeInTheDocument()
      expect(screen.queryByText(/their references/)).toBeNull()
      expect(keys).not.toHaveBeenCalled()
    } finally {
      useModulesStore.setState({ off: new Set<string>() })
    }
  })
})
