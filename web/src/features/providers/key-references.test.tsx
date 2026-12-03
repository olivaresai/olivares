// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The governed references to provider keys that Providers lists in every edition: they
// ask the list ceiling, say when the list is cut, and show only the masked hint, never a
// secret. Registering one is the models module's (Engineer) control: the console the
// Community export builds has no fill in the edition seam, so the list has no
// "Add reference" (models/edition-key-register.test.tsx holds the control).
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mockAuth, renderIntel, screen } from '@/test/intel'
import '@/features/_intel'
import { AuthContext } from '@/lib/auth/context'
import { useModulesStore } from '@/stores/modules'
import type { ReactElement } from 'react'

const keyReferencesApi = vi.hoisted(() => ({ list: vi.fn() }))
vi.mock('./key-references-api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./key-references-api')>()),
  keyReferencesApi,
}))
// The console the Community export builds: no folder fills the edition seam.
vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: {} }))

import { KeyRefsTable, ProviderKeyReferences } from './key-references'
import type { KeyRef } from './key-references-api'

const keyRefs: KeyRef[] = [
  {
    id: 'key-ci',
    ref_kind: 'api_key',
    provider_ref: 'anthropic',
    ext_id: 'apikey_01',
    name: 'ci-bot key',
    workspace_ref: 'ws_123',
    status: 'active',
    hint: 'sk-ant-…aB12',
    owner_ref: 'team:ci',
    created_at: '2026-06-01T00:00:00Z',
  },
  {
    id: 'key-google',
    ref_kind: 'workspace',
    provider_ref: 'google',
    ext_id: 'projects/olivares-prod',
    name: 'prod workspace',
    workspace_ref: '',
    status: 'active',
    hint: '…prod',
    owner_ref: 'team:platform',
    created_at: '2026-05-20T00:00:00Z',
  },
]

// The person, through the real auth context.
const asPerson = (ui: ReactElement) => (
  <AuthContext.Provider
    value={mockAuth({
      activeTenant: 't1',
      can: (permission) => permission === 'models:keys:read',
    })}
  >
    {ui}
  </AuthContext.Provider>
)

beforeEach(() => {
  keyReferencesApi.list.mockReset()
  keyReferencesApi.list.mockResolvedValue({ items: [], has_more: false })
})
afterEach(() => useModulesStore.getState().setOff([]))

describe('KeyRefsTable — never a secret', () => {
  it('shows only the masked hint, never a usable credential', () => {
    renderIntel(asPerson(<KeyRefsTable keys={keyRefs} />))
    // the masked hint is shown verbatim…
    expect(screen.getByText('sk-ant-…aB12')).toBeInTheDocument()
    // …and there is NO full-length secret anywhere in the DOM
    const fullSecret = /sk-ant-[A-Za-z0-9]{20,}/
    expect(document.body.textContent ?? '').not.toMatch(fullSecret)
    // the external id is a reference, not the key value
    expect(screen.getByText('apikey_01')).toBeInTheDocument()
  })
})

describe('provider key references on Providers', () => {
  it('asks for the ceiling of the engine', async () => {
    renderIntel(asPerson(<ProviderKeyReferences />))
    await screen.findByRole('heading', { name: 'Provider key references' })
    expect(keyReferencesApi.list).toHaveBeenLastCalledWith({ limit: 1000 })
  })

  it('the notice shows only when the list has more', async () => {
    keyReferencesApi.list.mockResolvedValue({ items: keyRefs, has_more: true })
    renderIntel(asPerson(<ProviderKeyReferences />))
    expect(
      await screen.findByText('Loaded 2 keys; there are more'),
    ).toBeVisible()
  })

  it('without has_more there is no notice', async () => {
    keyReferencesApi.list.mockResolvedValue({ items: keyRefs, has_more: false })
    renderIntel(asPerson(<ProviderKeyReferences />))
    expect(await screen.findByText('ci-bot key')).toBeVisible()
    expect(screen.queryByText(/there are more/)).toBeNull()
  })

  it('lists what is stored and offers no way to add one without the fill', async () => {
    keyReferencesApi.list.mockResolvedValue({ items: keyRefs, has_more: false })
    renderIntel(asPerson(<ProviderKeyReferences />))
    expect(await screen.findByText('prod workspace')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Add reference' }),
    ).not.toBeInTheDocument()
  })

  it('reads nothing while the models module is off here (EU18)', () => {
    useModulesStore.getState().setOff(['models'])
    renderIntel(asPerson(<ProviderKeyReferences />))
    expect(
      screen.queryByRole('heading', { name: 'Provider key references' }),
    ).toBeNull()
    expect(keyReferencesApi.list).not.toHaveBeenCalled()
  })
})
