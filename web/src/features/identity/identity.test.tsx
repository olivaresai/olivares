// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement, ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ADMIN_READS } from '@/features/navigation/admin-reads.fixture'
import { ApiError } from '@/lib/api/errors'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { useSessionStore } from '@/stores/session'
import './i18n'

// --- mocks (hoisted so the vi.mock factories below can reference them) -------

const { api, mockNavigate, authState } = vi.hoisted(() => ({
  api: {
    identities: vi.fn(),
    groups: vi.fn(),
    audit: vi.fn(),
    auditHead: vi.fn(),
    pivStatus: vi.fn(),
    webauthnRegisterOptions: vi.fn(),
    webauthnRegister: vi.fn(),
    webauthnCredentials: vi.fn(),
    webauthnDelete: vi.fn(),
    webauthnRename: vi.fn(),
    webauthnAuthOptions: vi.fn(),
    webauthnAuthenticate: vi.fn(),
  },
  mockNavigate: vi.fn(),
  authState: {
    activeTenant: 't1' as string | null,
    principal: null as {
      aal?: number
      amr?: string[]
      kind?: string
      user_id?: string
      actor?: string
      authentication_configuration?: { piv_configured: boolean }
    } | null,
    can: (_p: string): boolean => true,
  },
}))

vi.mock('@tanstack/react-router', () => ({ useNavigate: () => mockNavigate }))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
// These cases are the Business console: the navigation and the route gate read the edition
// held here from the same answer. The single sign-on and SCIM panel's own cases ship with it,
// in federation.test.tsx.
vi.mock('@/lib/hooks/use-server-info', () => ({
  useCommunityBuild: () => false,
  useServerInfo: () => ({
    isSuccess: true,
    data: {
      version: 'v-test-identity',
      engine: 'sqlite',
      setup_required: false,
      edition: 'business',
      licensed_edition: 'business',
      license: { status: 'valid', licensee: 'Identity fixture' },
    },
  }),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, identityApi: api }
})
// The WIF graph renders a WebGL SigmaGraph; stub it so the live-graph path is testable
// in jsdom (every other export of the shared barrel is preserved).
vi.mock('@/features/shared', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/shared')>()),
  SigmaGraph: ({
    children,
    ariaLabel,
  }: {
    children?: ReactNode
    ariaLabel?: string
  }) => (
    <div data-testid="wif-graph-canvas" aria-label={ariaLabel}>
      {children}
    </div>
  ),
}))

// Import AFTER mocks are declared.
import { NhiRosterTab } from './inventory-roster'
import { PrivilegedLoginTab } from './privileged-login'

const empty = { items: [], has_more: false }
const ROSTER_FILTER_CURSOR_CONTRACT =
  'NHI_ROSTER_FILTER_CURSOR_CONTRACT: principal filter must not assert an empty roster while matching identities remain on unloaded pages'
const ROSTER_MATCH_STOP_CONTRACT =
  'NHI_ROSTER_MATCH_STOP_CONTRACT: principal filter must stop auto-follow after a loaded page contains a match'
function wrap(ui: ReactElement, qc?: QueryClient) {
  const client =
    qc ?? new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>)
}

beforeEach(() => {
  authState.principal = null
  authState.can = () => true
  useSessionStore.setState({ credentialGeneration: 0 })
  api.identities.mockResolvedValue(empty)
  api.groups.mockResolvedValue(empty)
  api.audit.mockResolvedValue(empty)
  api.auditHead.mockResolvedValue(0)
  api.pivStatus.mockRejectedValue(new ApiError(404, 'not_found', 'pending'))
  api.webauthnCredentials.mockResolvedValue({ items: [] })
})

afterEach(() => {
  vi.clearAllMocks()
})

describe('ADM-IDN-02 — NHI roster', () => {
  it('shows a Claude api_key NHI converged by external_id and deep-links to the access map', async () => {
    const user = userEvent.setup()
    api.identities.mockResolvedValue({
      items: [
        {
          id: 'i1',
          ref: 'apikey_abc123',
          name: 'ci-key',
          kind: 'api_key',
          source: 'anthropic',
          principal_type: 'nhi',
          disabled: false,
        },
      ],
      has_more: false,
    })
    wrap(<NhiRosterTab />)
    const cell = await screen.findByText('apikey_abc123')
    expect(cell).toBeInTheDocument()

    await user.click(cell)
    const sheet = await screen.findByRole('dialog')
    expect(
      within(sheet).getByText(/converges by its external ID/i),
    ).toBeInTheDocument()
    // The access map is a page of features/access-map (EDITIONS M1): a tree without it
    // tells the identity and offers no door to the map.
    if (!HOLDS_EDITION_FOLDERS) {
      expect(
        within(sheet).queryByRole('button', { name: /view in access map/i }),
      ).toBeNull()
      expect(mockNavigate).not.toHaveBeenCalled()
      return
    }
    const link = within(sheet).getByRole('button', {
      name: /view in access map/i,
    })
    await user.click(link)
    expect(mockNavigate).toHaveBeenCalledWith(
      expect.objectContaining({
        to: '/access-map',
        search: { focus: 'apikey_abc123' },
      }),
    )
  })

  it("offers an editor no access map from the roster: the map's read is for administrators", async () => {
    authState.can = (p) => !ADMIN_READS.has(p)
    const user = userEvent.setup()
    api.identities.mockResolvedValue({
      items: [
        {
          id: 'i1',
          ref: 'apikey_abc123',
          name: 'ci-key',
          kind: 'api_key',
          source: 'anthropic',
          principal_type: 'nhi',
          disabled: false,
        },
      ],
      has_more: false,
    })
    wrap(<NhiRosterTab />)
    await user.click(await screen.findByText('apikey_abc123'))
    const sheet = await screen.findByRole('dialog')
    // The identity itself is still told; only the door to the map is gone.
    expect(
      within(sheet).getByText(/converges by its external ID/i),
    ).toBeInTheDocument()
    expect(
      within(sheet).queryByRole('button', { name: /view in access map/i }),
    ).toBeNull()
  })

  it('offers every identity kind Community produces in the kind filter', async () => {
    const user = userEvent.setup()
    api.identities.mockReset()
    api.identities.mockResolvedValue({ items: [], has_more: false })
    wrap(<NhiRosterTab />)

    await user.click(screen.getByRole('combobox', { name: 'Filter by kind' }))
    // credential (the access-map bridge), agent_nhi (a minted per-agent NHI) and nhi
    // (a bind by directory ref) are what Community writes; a filter that lacks them
    // answers "No identities yet" over rows that exist.
    for (const kind of ['credential', 'agent_nhi', 'nhi']) {
      expect(screen.getByRole('option', { name: kind })).toBeInTheDocument()
    }
    await user.click(screen.getByRole('option', { name: 'agent_nhi' }))
    await waitFor(() =>
      expect(api.identities).toHaveBeenLastCalledWith(
        expect.objectContaining({ kind: 'agent_nhi' }),
      ),
    )
  })

  it('shows an account state the source never reported as unknown, in the table and the detail', async () => {
    const user = userEvent.setup()
    api.identities.mockReset()
    api.identities.mockResolvedValue({
      items: [
        {
          id: 'i-bridge',
          ref: 'agent_bridge',
          kind: 'service_account',
          principal_type: 'nhi',
          disabled: null,
        },
      ],
      has_more: false,
    })
    wrap(<NhiRosterTab />)

    const row = (await screen.findAllByText('agent_bridge'))[0].closest('tr')!
    expect(within(row).getByText(/^unknown$/i)).toBeInTheDocument()
    expect(within(row).queryByText(/^active$/i)).toBeNull()

    await user.click(within(row).getAllByText('agent_bridge')[0])
    const sheet = await screen.findByRole('dialog')
    expect(within(sheet).getByText(/^unknown$/i)).toBeInTheDocument()
    expect(within(sheet).queryByText(/^active$/i)).toBeNull()
  })

  it('walks cursor pages instead of presenting the first roster page as complete', async () => {
    api.identities.mockReset()
    api.identities.mockImplementation(async (params?: { cursor?: string }) =>
      params?.cursor === 'roster-page-2'
        ? {
            items: [
              {
                id: 'i2',
                ref: 'svac_second',
                kind: 'service_account',
                principal_type: 'nhi',
                disabled: false,
              },
            ],
            has_more: false,
          }
        : {
            items: [
              {
                id: 'i1',
                ref: 'apikey_first',
                kind: 'api_key',
                principal_type: 'nhi',
                disabled: false,
              },
            ],
            cursor: 'roster-page-2',
            has_more: true,
          },
    )
    wrap(<NhiRosterTab />)

    expect(await screen.findAllByText('apikey_first')).toHaveLength(2)
    await userEvent.click(screen.getByRole('button', { name: 'Load more' }))
    expect(await screen.findAllByText('svac_second')).toHaveLength(2)
    expect(api.identities).toHaveBeenLastCalledWith(
      expect.objectContaining({ cursor: 'roster-page-2', limit: 50 }),
    )
  })

  // The roster is Security › Identities' one list of identities: it says, as that page's own
  // table did, that a search reads only the rows loaded while more pages exist.
  it('says the search covers only the loaded rows while more pages exist', async () => {
    api.identities.mockReset()
    api.identities.mockImplementation(async (params?: { cursor?: string }) =>
      params?.cursor === 'roster-page-2'
        ? { items: [], has_more: false }
        : {
            items: [
              {
                id: 'i1',
                ref: 'apikey_first',
                kind: 'api_key',
                principal_type: 'nhi',
                disabled: false,
              },
            ],
            cursor: 'roster-page-2',
            has_more: true,
          },
    )
    wrap(<NhiRosterTab />)

    expect(await screen.findAllByText('apikey_first')).toHaveLength(2)
    expect(
      screen.getByText(
        'Search covers only the rows loaded so far; load more to read further.',
      ),
    ).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Load more' }))
    await waitFor(() =>
      expect(
        screen.queryByText(/Search covers only the rows loaded/),
      ).toBeNull(),
    )
  })

  it('auto-follows cursor pages until a client-only principal filter finds a match', async () => {
    const user = userEvent.setup()
    api.identities.mockReset()
    api.identities.mockImplementation(async (params?: { cursor?: string }) => {
      if (params?.cursor === 'human-page') {
        return {
          items: [
            {
              id: 'human-2',
              ref: 'human_second',
              kind: 'member',
              principal_type: 'human',
              disabled: false,
            },
          ],
          has_more: false,
        }
      }
      if (params?.cursor === 'nhi-page-2') {
        return {
          items: [
            {
              id: 'nhi-2',
              ref: 'nhi_second',
              kind: 'service_account',
              principal_type: 'nhi',
              disabled: false,
            },
          ],
          cursor: 'human-page',
          has_more: true,
        }
      }
      return {
        items: [
          {
            id: 'nhi-1',
            ref: 'nhi_first',
            kind: 'api_key',
            principal_type: 'nhi',
            disabled: false,
          },
        ],
        cursor: 'nhi-page-2',
        has_more: true,
      }
    })
    wrap(<NhiRosterTab />)

    await screen.findAllByText('nhi_first')
    await user.click(
      screen.getByRole('combobox', { name: 'Filter by person or tool' }),
    )
    await user.click(screen.getByRole('option', { name: 'Human' }))

    await waitFor(() =>
      expect(
        api.identities,
        ROSTER_FILTER_CURSOR_CONTRACT,
      ).toHaveBeenLastCalledWith(
        expect.objectContaining({ cursor: 'human-page', limit: 50 }),
      ),
    )
    expect(api.identities, ROSTER_FILTER_CURSOR_CONTRACT).toHaveBeenCalledTimes(
      3,
    )
    expect(
      (await screen.findAllByText('human_second')).length,
      ROSTER_FILTER_CURSOR_CONTRACT,
    ).toBeGreaterThan(0)
  })

  it('does not auto-follow after the loaded pages already contain a match', async () => {
    const user = userEvent.setup()
    api.identities.mockReset()
    api.identities.mockImplementation(async (params?: { cursor?: string }) =>
      params?.cursor === 'unused-page'
        ? { items: [], has_more: false }
        : {
            items: [
              {
                id: 'nhi-1',
                ref: 'nhi_first',
                kind: 'api_key',
                principal_type: 'nhi',
                disabled: false,
              },
            ],
            cursor: 'unused-page',
            has_more: true,
          },
    )
    wrap(<NhiRosterTab />)

    await screen.findAllByText('nhi_first')
    await user.click(
      screen.getByRole('combobox', { name: 'Filter by person or tool' }),
    )
    await user.click(screen.getByRole('option', { name: 'Non-human' }))
    await waitFor(() =>
      expect(
        screen.getByRole('combobox', { name: 'Filter by person or tool' }),
        ROSTER_MATCH_STOP_CONTRACT,
      ).toHaveTextContent('Non-human'),
    )
    await act(async () => {
      await Promise.resolve()
    })

    expect(api.identities, ROSTER_MATCH_STOP_CONTRACT).toHaveBeenCalledTimes(1)
  })

  it('shows the honest empty response after filtered cursor pages are exhausted', async () => {
    const user = userEvent.setup()
    api.identities.mockReset()
    api.identities.mockImplementation(async (params?: { cursor?: string }) =>
      params?.cursor === 'terminal-page'
        ? {
            items: [
              {
                id: 'nhi-2',
                ref: 'nhi_second',
                kind: 'service_account',
                principal_type: 'nhi',
                disabled: false,
              },
            ],
            has_more: false,
          }
        : {
            items: [
              {
                id: 'nhi-1',
                ref: 'nhi_first',
                kind: 'api_key',
                principal_type: 'nhi',
                disabled: false,
              },
            ],
            cursor: 'terminal-page',
            has_more: true,
          },
    )
    wrap(<NhiRosterTab />)

    await screen.findAllByText('nhi_first')
    await user.click(
      screen.getByRole('combobox', { name: 'Filter by person or tool' }),
    )
    await user.click(screen.getByRole('option', { name: 'Human' }))

    await waitFor(() =>
      expect(
        api.identities,
        ROSTER_FILTER_CURSOR_CONTRACT,
      ).toHaveBeenCalledTimes(2),
    )
    expect(
      screen.getByText('No identities yet'),
      ROSTER_FILTER_CURSOR_CONTRACT,
    ).toBeInTheDocument()
  })

  it('stops auto-follow on a failed cursor page and retries only on request', async () => {
    const user = userEvent.setup()
    let retryRequested = false
    let cursorCalls = 0
    api.identities.mockReset()
    api.identities.mockImplementation(async (params?: { cursor?: string }) => {
      if (params?.cursor === 'human-page') {
        cursorCalls += 1
        if (!retryRequested) {
          throw new ApiError(500, 'internal', 'roster cursor unavailable')
        }
        return {
          items: [
            {
              id: 'human-2',
              ref: 'human_after_retry',
              kind: 'member',
              principal_type: 'human',
              disabled: false,
            },
          ],
          has_more: false,
        }
      }
      return {
        items: [
          {
            id: 'nhi-1',
            ref: 'nhi_first',
            kind: 'api_key',
            principal_type: 'nhi',
            disabled: false,
          },
        ],
        cursor: 'human-page',
        has_more: true,
      }
    })
    wrap(<NhiRosterTab />)

    await screen.findAllByText('nhi_first')
    await user.click(
      screen.getByRole('combobox', { name: 'Filter by person or tool' }),
    )
    await user.click(screen.getByRole('option', { name: 'Human' }))

    // The failed read names the list it could not load (its table label).
    expect(
      await screen.findByText('Could not load Non-human and human identities'),
    ).toBeInTheDocument()
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(cursorCalls, ROSTER_FILTER_CURSOR_CONTRACT).toBe(1)

    retryRequested = true
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() =>
      expect(cursorCalls, ROSTER_FILTER_CURSOR_CONTRACT).toBe(2),
    )
    expect(
      (await screen.findAllByText('human_after_retry')).length,
      ROSTER_FILTER_CURSOR_CONTRACT,
    ).toBeGreaterThan(0)
  })
})

describe('Local privileged login (fail-closed)', () => {
  it('keeps passkey actions closed when the credential inventory read fails', async () => {
    authState.principal = { aal: 3, amr: ['webauthn'] }
    api.webauthnCredentials.mockReset()
    api.webauthnCredentials.mockRejectedValue(
      new ApiError(500, 'internal', 'inventory unavailable'),
    )
    wrap(<PrivilegedLoginTab />)

    const heading = await screen.findByText('Registered passkeys')
    const card = heading.closest('[data-slot="card"]') as HTMLElement
    expect(
      await within(card).findByText('Something went wrong'),
    ).toBeInTheDocument()
    expect(
      within(card).queryByText('No passkeys registered'),
    ).not.toBeInTheDocument()
    expect(
      within(card).queryByRole('button', { name: 'Register passkey' }),
    ).not.toBeInTheDocument()

    await userEvent.click(within(card).getByRole('button', { name: 'Retry' }))
    await waitFor(() =>
      expect(api.webauthnCredentials).toHaveBeenCalledTimes(2),
    )
  })
})
