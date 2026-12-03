// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE EMPTY STATE HAS ITS ONE ACTION ( V1). The verdict on f8f16fe4 saw an empty
// Providers list with a title and a sentence and no action inside it: the verb sat in the
// page header. While the list is empty its state carries the verb as the screen's one
// primary, and the header's copy is secondary; with keys, the header's is the primary.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { agentOpsApi } from '@/lib/api/sessions/api'
import './i18n'

const { providersApi } = vi.hoisted(() => ({
  providersApi: { list: vi.fn() },
}))

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: () => true,
    activeTenant: 't1',
    principal: null,
  }),
}))
vi.mock('@/lib/hooks/use-is-phone', () => ({ useIsPhone: () => false }))
vi.mock('@/features/identity/assurance', () => ({
  AAL: { PASSWORD: 1, MFA: 2, HARDWARE: 3 },
  RequireAssurance: ({ children }: { children: ReactNode }) => <>{children}</>,
}))
vi.mock('@tanstack/react-router', async () => ({
  ...(await import('@/test/fake-router')).fakeRouterModule(),
  useNavigate: () => vi.fn(),
  Link: ({ to, children }: { to: string; children: ReactNode }) => (
    <a href={to}>{children}</a>
  ),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return {
    ...actual,
    providersApi: { ...actual.providersApi, ...providersApi },
  }
})
vi.mock('./key-references', () => ({
  ProviderKeyReferences: () => null,
}))

import { ProvidersPage } from './providers-page'

const PRIMARY = 'bg-accent'

function page() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <ProvidersPage />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
    items: [],
    has_more: false,
  })
})

describe('Providers: the empty state has its one action', () => {
  it('an empty list draws the verb inside its state as the one primary', async () => {
    providersApi.list.mockResolvedValue({ items: [] })
    page()
    const inState = await screen.findByRole('button', {
      name: 'Add your first provider',
    })
    expect(inState).toHaveClass(PRIMARY)
    expect(
      screen.getByRole('button', { name: 'Add an API key' }),
    ).not.toHaveClass(PRIMARY)
    expect(
      screen
        .getAllByRole('button')
        .filter((b) => b.classList.contains(PRIMARY)),
    ).toHaveLength(1)
  })

  it('with keys, the header keeps the primary and no empty state shows', async () => {
    providersApi.list.mockResolvedValue({
      items: [
        {
          provider_ref: 'prv_1',
          kind: 'anthropic',
          display_name: 'Anthropic (prod)',
          key_hint: '…ABCD',
          state: 'active',
        },
      ],
    })
    page()
    await screen.findByText('Anthropic (prod)')
    expect(screen.getByRole('button', { name: 'Add an API key' })).toHaveClass(
      PRIMARY,
    )
    expect(
      screen.queryByRole('button', { name: 'Add your first provider' }),
    ).toBeNull()
  })
})
