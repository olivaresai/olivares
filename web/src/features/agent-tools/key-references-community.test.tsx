// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE COMMUNITY CONSOLE KEEPS THE KEY REFERENCES (EDITIONS P7, version 1.4): a person's own
// provider key is every edition's (P1) and stays in the server (P3), so its masked reference
// is shown where the provider is: Providers (P1) carries them, and AI tools keeps them for a
// reader of models:keys:read who cannot open Providers. A console that holds no edition
// fill still shows them.
import { renderWithProviders, testUserPrincipal } from '@/test/intel'
import { screen } from '@testing-library/react'
import type { ReactElement } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: {} }))
const auth = vi.hoisted(() => ({ perms: new Set<string>() }))
vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

import { agentOpsApi } from '@/lib/api/sessions/api'
import { keyReferencesApi } from '@/features/providers/key-references-api'
import { providersApi } from '@/features/providers/api'
import { ProvidersPage } from '@/features/providers/providers-page'
import { AccountsAndKeys } from './accounts-and-keys'

function authForView() {
  return {
    activeTenant: 't1',
    can: (p: string) => auth.perms.has(p),
    isSuperadmin: false,
    principal: testUserPrincipal('u1', 1),
  }
}

function mount(node: ReactElement) {
  return renderWithProviders(node, { auth: authForView() })
}

beforeEach(() => {
  vi.restoreAllMocks()
  vi.spyOn(providersApi, 'list').mockResolvedValue({
    items: [],
    has_more: false,
  })
  for (const read of ['listAccounts', 'listProfiles', 'listBindings'] as const)
    vi.spyOn(agentOpsApi, read).mockResolvedValue({
      items: [],
      has_more: false,
    })
})

describe('a console that holds no edition fill (the Community build)', () => {
  it('Providers shows the API keys and the key references, at their anchor', async () => {
    auth.perms = new Set(['sessions:provider:read', 'models:keys:read'])
    const keys = vi
      .spyOn(keyReferencesApi, 'list')
      .mockResolvedValue({ items: [], has_more: false })
    mount(<ProvidersPage />)
    await screen.findByRole('heading', { name: 'API keys' })
    const heading = await screen.findByRole('heading', {
      name: 'Provider key references',
    })
    expect(heading.closest('#provider-key-references')).not.toBeNull()
    expect(keys).toHaveBeenCalled()
  })

  it('AI tools shows them to a reader who cannot open Providers', async () => {
    auth.perms = new Set(['sessions:account:read', 'models:keys:read'])
    const keys = vi
      .spyOn(keyReferencesApi, 'list')
      .mockResolvedValue({ items: [], has_more: false })
    mount(<AccountsAndKeys />)
    await screen.findByRole('heading', { name: 'Accounts' })
    const heading = await screen.findByRole('heading', {
      name: 'Provider key references',
    })
    expect(heading.closest('#provider-key-references')).not.toBeNull()
    expect(keys).toHaveBeenCalled()
  })
})
