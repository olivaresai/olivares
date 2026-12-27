// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  QueryClient,
  QueryClientProvider,
  onlineManager,
} from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement, ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import './i18n'

const { api, mcp, runs, authState } = vi.hoisted(() => ({
  api: {
    listSecrets: vi.fn(),
    putSecret: vi.fn(),
    deleteSecret: vi.fn(),
    listSources: vi.fn(),
    listMembers: vi.fn(),
  },
  mcp: { get: vi.fn() },
  runs: { listRuns: vi.fn() },
  authState: {
    activeTenant: 't1' as string | null,
    activeRole: 'owner' as string | null,
    isSuperadmin: true,
    principal: { aal: 3 } as { aal?: number } | null,
    can: (_p: string): boolean => true,
  },
}))

vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
vi.mock('@/features/identity/assurance', () => ({
  AAL: { PASSWORD: 1, MFA: 2, HARDWARE: 3 },
  // Passthrough gate (AAL3 enforcement is covered by the backend -race tests).
  RequireAssurance: ({ children }: { children: ReactNode }) => <>{children}</>,
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: api }
})
vi.mock('./mcp-gateway-api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./mcp-gateway-api')>()
  return { ...actual, mcpGatewayApi: mcp }
})
vi.mock('@/lib/api/sessions/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/sessions/api')>()
  return { ...actual, agentOpsApi: runs }
})

import { ApiError } from '@/lib/api/errors'
import { SecretsTab } from './secrets-tab'

function wrap(ui: ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

const oneSecret = {
  secrets: [
    {
      name: 'gdrive/token',
      hint: 'a1b2c3',
      description: 'Drive OAuth token',
      created_at: '2026-06-01T00:00:00Z',
      updated_at: '2026-06-10T00:00:00Z',
    },
  ],
  sealer_available: true,
}

beforeEach(() => {
  vi.clearAllMocks()
  authState.isSuperadmin = true
  authState.activeTenant = 't1'
  authState.can = () => true
  api.listSecrets.mockResolvedValue({ secrets: [], sealer_available: true })
  api.listSources.mockResolvedValue({ sources: [] })
  api.listMembers.mockResolvedValue({ items: [], has_more: false })
  mcp.get.mockResolvedValue({ servers: [] })
  runs.listRuns.mockResolvedValue({ items: [], has_more: false })
})

describe('SecretsTab', () => {
  it('shows the reported last use, person and session separately from current references', async () => {
    api.listSecrets.mockResolvedValue({
      ...oneSecret,
      secrets: [
        {
          ...oneSecret.secrets[0],
          last_used_at: '2026-06-12T12:00:00Z',
          used_by: 'engine',
          last_used_by_person: 'person-marta',
          last_used_in_session: 'session-accounting',
        },
      ],
    })
    const { container } = wrap(<SecretsTab />)
    await screen.findByRole('columnheader', { name: 'Last used' })
    expect(await screen.findByText('Person: person-marta')).toBeInTheDocument()
    expect(screen.getByText('Session: session-accounting')).toBeInTheDocument()
    expect(
      container.querySelector('time[datetime="2026-06-12T12:00:00Z"]'),
    ).toBeInTheDocument()
  })

  it('names the person who last used a secret by email, as its grants do', async () => {
    api.listMembers.mockResolvedValue({
      items: [{ user_id: 'person-marta', email: 'marta@example.test' }],
      has_more: false,
    })
    api.listSecrets.mockResolvedValue({
      ...oneSecret,
      secrets: [
        {
          ...oneSecret.secrets[0],
          last_used_at: '2026-06-12T12:00:00Z',
          used_by: 'person',
          last_used_by_person: 'person-marta',
        },
      ],
    })
    wrap(<SecretsTab />)
    expect(
      await screen.findByText('Person: marta@example.test'),
    ).toBeInTheDocument()
    expect(screen.queryByText(/person-marta/)).not.toBeInTheDocument()
  })

  it('names a person past the first page of the organization who last used a secret, by name and address', async () => {
    api.listMembers.mockImplementation(
      async (_secondFactors?: boolean, cursor?: string) =>
        cursor === 'page-2'
          ? {
              items: [
                {
                  user_id: 'person-noah',
                  email: 'noah@example.test',
                  display_name: 'Noah Bennett',
                },
              ],
              has_more: false,
            }
          : {
              items: [{ user_id: 'person-marta', email: 'marta@example.test' }],
              has_more: true,
              cursor: 'page-2',
            },
    )
    api.listSecrets.mockResolvedValue({
      ...oneSecret,
      secrets: [
        {
          ...oneSecret.secrets[0],
          last_used_at: '2026-06-12T12:00:00Z',
          used_by: 'person',
          last_used_by_person: 'person-noah',
        },
      ],
    })
    wrap(<SecretsTab />)
    expect(
      await screen.findByText('Person: Noah Bennett · noah@example.test'),
    ).toBeInTheDocument()
    expect(screen.queryByText(/person-noah/)).not.toBeInTheDocument()
  })

  it('gives the focus back to what opened a dialog when it closes: New secret, Rotate and Delete', async () => {
    api.listSecrets.mockResolvedValue(oneSecret)
    const user = userEvent.setup()
    wrap(<SecretsTab />)
    // New secret, closed with Escape.
    const add = await screen.findByRole('button', { name: 'New secret' })
    await user.click(add)
    expect(
      await screen.findByRole('dialog', { name: 'New secret' }),
    ).toBeInTheDocument()
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(add).toHaveFocus())
    // Rotate, closed with its Cancel.
    const rotate = screen.getByRole('button', { name: 'Rotate' })
    await user.click(rotate)
    const dialog = await screen.findByRole('dialog', { name: 'Rotate secret' })
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(rotate).toHaveFocus())
    // Delete, closed with Escape.
    const remove = screen.getByRole('button', { name: 'Delete' })
    await user.click(remove)
    expect(
      await screen.findByRole('dialog', { name: 'Delete secret' }),
    ).toBeInTheDocument()
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(remove).toHaveFocus())
  })

  it('says why no secret can be stored when the server lost the key they are sealed under', async () => {
    const remedy =
      'The key the stored secrets are sealed under is lost on the server: its file is empty or missing, as a power cut leaves it. Stored secrets cannot be opened and none can be saved. An administrator runs olivares doctor on the server: it names the file, what is lost and the one command that starts over.'
    api.listSecrets.mockResolvedValue({
      ...oneSecret,
      sealer_available: false,
      sealer_remedy: remedy,
      sealer_remedy_key: 'secret_store_key_lost',
    })
    wrap(<SecretsTab />)
    expect(await screen.findByText(remedy)).toBeInTheDocument()
    expect(
      screen.queryByText(/Configure a sealer backend/),
    ).not.toBeInTheDocument()
  })

  it('does not call missing last-use metadata never used', async () => {
    api.listSecrets.mockResolvedValue(oneSecret)
    wrap(<SecretsTab />)
    expect(await screen.findByText('No use reported')).toBeInTheDocument()
    expect(screen.queryByText(/never used/i)).not.toBeInTheDocument()
  })

  it('shows an engine opening without inventing a person or a session', async () => {
    api.listSecrets.mockResolvedValue({
      ...oneSecret,
      secrets: [
        {
          ...oneSecret.secrets[0],
          last_used_at: '2026-06-12T12:00:00Z',
          used_by: 'engine',
        },
      ],
    })
    wrap(<SecretsTab />)
    expect(await screen.findByText('Engine')).toBeInTheDocument()
    expect(screen.queryByText(/^Person:/)).not.toBeInTheDocument()
    expect(screen.queryByText(/^Session:/)).not.toBeInTheDocument()
  })

  it('admits tenant admins without global authority and reads the captured tenant', async () => {
    authState.isSuperadmin = false
    wrap(<SecretsTab scope="tenant" />)
    await screen.findByRole('button', { name: /new secret/i })
    expect(api.listSecrets).toHaveBeenCalledWith(
      'tenant',
      expect.objectContaining({
        tenant: 't1',
        signal: expect.any(AbortSignal),
      }),
    )
  })

  it('does not read tenant secrets for a viewer or without an active tenant', async () => {
    authState.can = () => false
    const view = wrap(<SecretsTab scope="tenant" />)
    expect(api.listSecrets).not.toHaveBeenCalled()
    view.unmount()
    authState.can = () => true
    authState.activeTenant = null
    wrap(<SecretsTab scope="tenant" />)
    expect(api.listSecrets).not.toHaveBeenCalled()
  })

  it('restricts tenant names and drops credential mutation variables when its form closes', async () => {
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    api.putSecret.mockResolvedValue({
      name: 'mcp/upstream',
      hint: 'fixture-hint',
    })
    render(
      <QueryClientProvider client={qc}>
        <SecretsTab scope="tenant" />
      </QueryClientProvider>,
    )
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: /new secret/i }))
    const form = screen.getByRole('dialog')
    const name = within(form).getByLabelText(/^name/i)
    expect(name).toHaveValue('mcp/')
    await user.clear(name)
    await user.type(name, 'provider/foreign')
    await user.type(within(form).getByLabelText(/^value/i), 'fixture-value')
    expect(
      within(form).getByRole('button', { name: /save secret/i }),
    ).toBeDisabled()
    await user.clear(name)
    await user.type(name, 'mcp/upstream')
    await user.click(within(form).getByRole('button', { name: /save secret/i }))
    await waitFor(() => expect(form).not.toBeInTheDocument())
    expect(api.putSecret).toHaveBeenCalledWith(
      expect.objectContaining({ name: 'mcp/upstream', value: 'fixture-value' }),
      'tenant',
      expect.objectContaining({
        tenant: 't1',
        dispatchGuard: expect.any(Function),
      }),
    )
    expect(qc.getMutationCache().getAll()).toHaveLength(0)
  })

  it('is superadmin-only', async () => {
    authState.isSuperadmin = false
    wrap(<SecretsTab />)
    expect(
      await screen.findByText(
        /ask a system administrator to view or change it/i,
      ),
    ).toBeInTheDocument()
    expect(api.listSecrets).not.toHaveBeenCalled()
  })

  it('lists a secret masked, with its hint and a copyable reference', async () => {
    api.listSecrets.mockResolvedValue(oneSecret)
    wrap(<SecretsTab />)
    const folder = await screen.findByRole('rowgroup', { name: 'gdrive/' })
    expect(within(folder).getByText('token')).toBeInTheDocument()
    // The non-secret fingerprint is shown so an admin can tell a secret is set.
    expect(within(folder).getByText('a1b2c3')).toBeInTheDocument()
    expect(within(folder).getByText('••••••••')).toBeInTheDocument()
    expect(within(folder).getByText(/value hidden/i)).toBeInTheDocument()
    expect(within(folder).getByText('Drive OAuth token')).toBeInTheDocument()
    expect(
      within(folder).getByRole('button', { name: /store:gdrive\/token/ }),
    ).toBeInTheDocument()
  })

  // A secret is of one of two kinds, and every secret this panel holds is the one agents
  // use: it says so in the person's words, in each place the panel serves and in the
  // dialog that enters one, and nothing in it reads a value back.
  it('says the kind of secret it holds: agents use it; nobody reads it', async () => {
    const kind =
      'Agents use it; nobody reads it: the engine opens these secrets to use them, and no one reads them back, administrators included.'
    api.listSecrets.mockResolvedValue(oneSecret)
    const user = userEvent.setup()
    const view = wrap(<SecretsTab />)
    const folder = await screen.findByRole('rowgroup', { name: 'gdrive/' })
    expect(screen.getByText(kind)).toBeInTheDocument()
    expect(
      within(folder).queryByRole('button', { name: /reveal|show|read/i }),
    ).toBeNull()
    await user.click(screen.getByRole('button', { name: /new secret/i }))
    expect(
      within(await screen.findByRole('dialog')).getByText(kind),
    ).toBeInTheDocument()
    view.unmount()

    authState.isSuperadmin = false
    api.listSecrets.mockResolvedValue({ secrets: [], sealer_available: true })
    for (const namespace of ['env/', 'mcp/', 'credential/'] as const) {
      const panel = wrap(<SecretsTab scope="tenant" namespace={namespace} />)
      expect(await screen.findByText(/no secrets yet/i)).toBeInTheDocument()
      expect(screen.getByText(kind)).toBeInTheDocument()
      panel.unmount()
    }
  })

  it('never renders a value, even one a server would wrongly send', async () => {
    api.listSecrets.mockResolvedValue({
      secrets: [{ name: 'a/b', hint: 'h1', value: 'fixture-DO-NOT-SHOW' }],
      sealer_available: true,
    })
    wrap(<SecretsTab />)
    await screen.findByRole('rowgroup', { name: 'a/' })
    expect(document.body.textContent).not.toContain('fixture-DO-NOT-SHOW')
  })

  it('shows slash names as folders and flat names at the top level', async () => {
    api.listSecrets.mockResolvedValue({
      secrets: [
        { name: 'dev/db/password', hint: 'd1' },
        { name: 'flat-token', hint: 'f1' },
        { name: 'prod/db/password', hint: 'p1' },
      ],
      sealer_available: true,
    })
    wrap(<SecretsTab />)
    const prod = await screen.findByRole('rowgroup', { name: 'prod/db/' })
    const dev = screen.getByRole('rowgroup', { name: 'dev/db/' })
    const root = screen.getByRole('rowgroup', { name: /top level/i })
    expect(within(prod).getByText('prod/db/')).toBeInTheDocument()
    expect(within(prod).getByText('password')).toBeInTheDocument()
    expect(within(prod).getByText('p1')).toBeInTheDocument()
    expect(within(dev).getByText('password')).toBeInTheDocument()
    expect(within(dev).getByText('d1')).toBeInTheDocument()
    expect(
      within(root).getByRole('button', { name: /store:flat-token/ }),
    ).toBeInTheDocument()
    expect(
      within(prod).getByRole('button', { name: /store:prod\/db\/password/ }),
    ).toBeInTheDocument()
  })

  it('lists the connectors that reference a secret and external references read-only', async () => {
    api.listSecrets.mockResolvedValue({
      secrets: [
        { name: 'prod/db/password', hint: 'p1' },
        { name: 'unused', hint: 'u1' },
      ],
      sealer_available: true,
    })
    api.listSources.mockResolvedValue({
      sources: [
        {
          name: 'warehouse',
          tenant: 't',
          enabled: true,
          status: 'running',
          config: {
            password: 'store:prod/db/password',
            token: 'vault:kv/warehouse#token',
          },
        },
      ],
    })
    wrap(<SecretsTab />)
    const prod = await screen.findByRole('rowgroup', { name: 'prod/db/' })
    expect(await within(prod).findByText('warehouse')).toBeInTheDocument()
    const root = screen.getByRole('rowgroup', { name: /top level/i })
    expect(
      within(root).getByText(/no connector in the source roster/i),
    ).toBeInTheDocument()
    // The global store reads only its own roster.
    expect(runs.listRuns).not.toHaveBeenCalled()
    expect(mcp.get).not.toHaveBeenCalled()
    const external = screen.getByRole('region', {
      name: /external references/i,
    })
    expect(
      within(external).getByRole('button', {
        name: /vault:kv\/warehouse#token/,
      }),
    ).toBeInTheDocument()
    expect(
      within(external).getByRole('cell', { name: /read-only/i }),
    ).toBeInTheDocument()
    expect(within(external).getByText('vault:')).toBeInTheDocument()
    // Read-only: nothing to rotate or delete there.
    expect(
      within(external).queryByRole('button', { name: /rotate|delete/i }),
    ).toBeNull()
  })

  it('says used-by could not be checked instead of "not referenced" when the roster fails', async () => {
    api.listSecrets.mockResolvedValue(oneSecret)
    api.listSources.mockRejectedValue(new Error('roster unavailable'))
    wrap(<SecretsTab />)
    expect(await screen.findByText(/could not be checked/i)).toBeInTheDocument()
    expect(screen.queryByText(/no connector/i)).toBeNull()
  })

  it('says the roster is not in this build when it answers 501', async () => {
    api.listSecrets.mockResolvedValue(oneSecret)
    api.listSources.mockRejectedValue(
      new ApiError(501, 'source_roster_unavailable', 'not wired'),
    )
    wrap(<SecretsTab />)
    expect(
      await screen.findByText(/not available in this build/i),
    ).toBeInTheDocument()
  })

  it('says nothing about use until the roster answers', async () => {
    api.listSecrets.mockResolvedValue(oneSecret)
    api.listSources.mockReturnValue(new Promise(() => {}))
    wrap(<SecretsTab />)
    const folder = await screen.findByRole('rowgroup', { name: 'gdrive/' })
    expect(within(folder).getByText(/checking/i)).toBeInTheDocument()
    expect(within(folder).queryByText(/no connector/i)).toBeNull()
  })

  it('lists the sessions that receive a session secret, and says when older ones were not read', async () => {
    authState.isSuperadmin = false
    api.listSecrets.mockResolvedValue({
      secrets: [{ name: 'env/api', hint: 'e1' }],
      sealer_available: true,
    })
    runs.listRuns.mockResolvedValue({
      items: [
        {
          run_ref: 'run_1',
          name: 'nightly',
          secret_env: [{ env: 'API', secret: 'env/api' }],
        },
      ],
      has_more: true,
    })
    wrap(<SecretsTab scope="tenant" namespace="env/" />)
    const env = await screen.findByRole('rowgroup', { name: 'env/' })
    expect(await within(env).findByText('nightly')).toBeInTheDocument()
    expect(runs.listRuns).toHaveBeenCalledWith(
      { limit: 500 },
      expect.objectContaining({ tenant: 't1' }),
    )
    expect(api.listSources).not.toHaveBeenCalled()
    expect(mcp.get).not.toHaveBeenCalled()
  })

  it('says an unused session secret was looked for only among the recent sessions', async () => {
    authState.isSuperadmin = false
    api.listSecrets.mockResolvedValue({
      secrets: [{ name: 'env/old', hint: 'o1' }],
      sealer_available: true,
    })
    runs.listRuns.mockResolvedValue({ items: [], has_more: true })
    const view = wrap(<SecretsTab scope="tenant" namespace="env/" />)
    expect(
      await screen.findByText(/no session among the 500 most recent/i),
    ).toBeInTheDocument()
    view.unmount()
    runs.listRuns.mockResolvedValue({ items: [], has_more: false })
    wrap(<SecretsTab scope="tenant" namespace="env/" />)
    expect(await screen.findByText(/^no session$/i)).toBeInTheDocument()
    expect(screen.queryByText(/500 most recent/i)).toBeNull()
  })

  it('serves the credential/ namespace a session launch names', async () => {
    authState.isSuperadmin = false
    api.listSecrets.mockResolvedValue({
      secrets: [
        { name: 'credential/prod-db', hint: 'p1' },
        { name: 'env/nightly', hint: 'n1' },
      ],
      sealer_available: true,
    })
    wrap(<SecretsTab scope="tenant" namespace="credential/" />)
    const ns = await screen.findByRole('rowgroup', { name: 'credential/' })
    expect(within(ns).getByText('prod-db')).toBeInTheDocument()
    expect(within(ns).queryByText('nightly')).toBeNull()
    expect(
      screen.getByText(/names begin with credential\//i),
    ).toBeInTheDocument()
  })

  it('names the edition of the managed roster without reading it', async () => {
    api.listSecrets.mockResolvedValue({
      secrets: [{ name: 'mcp/github', hint: 'm1' }],
      sealer_available: true,
    })
    wrap(<SecretsTab scope="tenant" />)
    const folder = await screen.findByRole('rowgroup', { name: 'mcp/' })
    expect(
      await within(folder).findByText(/Olivares AI Engineer/i),
    ).toBeInTheDocument()
    expect(mcp.get).not.toHaveBeenCalled()
  })

  it('shows an empty state when there are no secrets', async () => {
    wrap(<SecretsTab />)
    expect(await screen.findByText(/no secrets yet/i)).toBeInTheDocument()
  })

  it('explains an empty tenant panel in its own terms, not connector configs', async () => {
    authState.isSuperadmin = false
    const view = wrap(<SecretsTab scope="tenant" namespace="env/" />)
    expect(await screen.findByText(/no secrets yet/i)).toBeInTheDocument()
    expect(screen.getByText(/give it to a session/i)).toBeInTheDocument()
    expect(screen.queryByText(/connector/i)).toBeNull()
    view.unmount()
    wrap(<SecretsTab scope="tenant" />)
    expect(await screen.findByText(/no secrets yet/i)).toBeInTheDocument()
    expect(screen.getByText(/from an MCP server/i)).toBeInTheDocument()
    expect(screen.queryByText(/connector/i)).toBeNull()
  })

  it('names the sessions that receive a session secret when deleting it, and says they cannot resume', async () => {
    authState.isSuperadmin = false
    api.listSecrets.mockResolvedValue({
      secrets: [{ name: 'env/api', hint: 'e1' }],
      sealer_available: true,
    })
    runs.listRuns.mockResolvedValue({
      items: [
        {
          run_ref: 'run_1',
          name: 'nightly',
          secret_env: [{ env: 'API', secret: 'env/api' }],
        },
      ],
      has_more: false,
    })
    api.deleteSecret.mockResolvedValue(undefined)
    const user = userEvent.setup()
    wrap(<SecretsTab scope="tenant" namespace="env/" />)
    const env = await screen.findByRole('rowgroup', { name: 'env/' })
    await within(env).findByText('nightly')
    await user.click(within(env).getByRole('button', { name: /delete/i }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('nightly')).toBeInTheDocument()
    expect(within(dialog).getByText(/cannot be resumed/i)).toBeInTheDocument()
    expect(within(dialog).queryByText(/connector/i)).toBeNull()
    // Deleting stays possible: a missing secret refuses the resume by name.
    await user.click(within(dialog).getByRole('button', { name: /delete/i }))
    await waitFor(() =>
      expect(api.deleteSecret).toHaveBeenCalledWith(
        'env/api',
        'tenant',
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('says in the delete confirmation when the sessions could not be checked', async () => {
    authState.isSuperadmin = false
    api.listSecrets.mockResolvedValue({
      secrets: [{ name: 'env/api', hint: 'e1' }],
      sealer_available: true,
    })
    runs.listRuns.mockRejectedValue(new Error('runs unavailable'))
    const user = userEvent.setup()
    wrap(<SecretsTab scope="tenant" namespace="env/" />)
    const env = await screen.findByRole('rowgroup', { name: 'env/' })
    await within(env).findByText(/could not be checked/i)
    await user.click(within(env).getByRole('button', { name: /delete/i }))
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByRole('group', { name: /used by/i }),
    ).toHaveTextContent(/could not be checked/i)
    expect(within(dialog).queryByText(/no session/i)).toBeNull()
  })

  it('creates a secret with a name + value (PUT)', async () => {
    api.putSecret.mockResolvedValue({
      name: 'slack/webhook',
      hint: 'ff00aa',
      description: 'Alerts',
      created_at: '',
      updated_at: '',
    })
    const user = userEvent.setup()
    wrap(<SecretsTab />)
    await user.click(await screen.findByRole('button', { name: /new secret/i }))
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText(/^name/i), 'slack/webhook')
    const value = within(dialog).getByLabelText(/^value/i)
    expect(value).toHaveAttribute('type', 'password')
    await user.type(value, 's3cr3t-value')
    await user.type(within(dialog).getByLabelText(/description/i), 'Alerts')
    await user.click(
      within(dialog).getByRole('button', { name: /save secret/i }),
    )
    await waitFor(() =>
      expect(api.putSecret).toHaveBeenCalledWith(
        {
          name: 'slack/webhook',
          value: 's3cr3t-value',
          description: 'Alerts',
        },
        undefined,
        { tenant: 't1' },
      ),
    )
  })

  it('stores env/NAME whether the session store name is typed as env/NAME or NAME, and never stores env/env/', async () => {
    authState.isSuperadmin = false
    api.putSecret.mockImplementation(async (body: { name: string }) => ({
      name: body.name,
      hint: 'e1f2a3',
      description: '',
      created_at: '',
      updated_at: '',
    }))
    const user = userEvent.setup()
    wrap(<SecretsTab scope="tenant" namespace="env/" />)

    // Typing env/BILLING_API_TOKEN without clearing first keeps one env/ prefix.
    await user.click(await screen.findByRole('button', { name: /new secret/i }))
    let dialog = screen.getByRole('dialog')
    let name = within(dialog).getByLabelText(/^name/i)
    expect(name).toHaveValue('')
    await user.type(name, 'env/BILLING_API_TOKEN')
    await user.type(
      within(dialog).getByLabelText(/^value/i),
      'fixture-billing-token',
    )
    await user.click(
      within(dialog).getByRole('button', { name: /save secret/i }),
    )
    await waitFor(() => expect(dialog).not.toBeInTheDocument())
    expect(api.putSecret).toHaveBeenLastCalledWith(
      expect.objectContaining({
        name: 'env/BILLING_API_TOKEN',
        value: 'fixture-billing-token',
      }),
      'tenant',
      expect.objectContaining({ tenant: 't1' }),
    )

    // Typing BILLING_API_TOKEN alone also stores env/BILLING_API_TOKEN, while
    // an explicit env/env/… name refuses to save.
    await user.click(screen.getByRole('button', { name: /new secret/i }))
    dialog = screen.getByRole('dialog')
    name = within(dialog).getByLabelText(/^name/i)
    await user.type(
      within(dialog).getByLabelText(/^value/i),
      'fixture-billing-token',
    )
    await user.type(name, 'env/env/BILLING_API_TOKEN')
    expect(
      within(dialog).getByRole('button', { name: /save secret/i }),
    ).toBeDisabled()
    await user.clear(name)
    await user.type(name, 'BILLING_API_TOKEN')
    await user.click(
      within(dialog).getByRole('button', { name: /save secret/i }),
    )
    await waitFor(() => expect(dialog).not.toBeInTheDocument())
    expect(api.putSecret).toHaveBeenLastCalledWith(
      expect.objectContaining({
        name: 'env/BILLING_API_TOKEN',
        value: 'fixture-billing-token',
      }),
      'tenant',
      expect.objectContaining({ tenant: 't1' }),
    )
    expect(api.putSecret).not.toHaveBeenCalledWith(
      expect.objectContaining({
        name: expect.stringMatching(/^env\/env\//),
      }),
      expect.anything(),
      expect.anything(),
    )
  })

  it('rotates an existing secret with a blank value to keep it (PUT)', async () => {
    api.listSecrets.mockResolvedValue(oneSecret)
    api.putSecret.mockResolvedValue(oneSecret.secrets[0])
    const user = userEvent.setup()
    wrap(<SecretsTab />)
    await user.click(await screen.findByRole('button', { name: /rotate/i }))
    const dialog = await screen.findByRole('dialog')
    // The value input is blank on edit and the name is immutable (disabled).
    const valueInput = within(dialog).getByLabelText(
      /^value/i,
    ) as HTMLInputElement
    expect(valueInput.value).toBe('')
    expect(valueInput).toHaveAttribute('type', 'password')
    expect(within(dialog).getByLabelText(/^name/i)).toBeDisabled()
    // Edit the description only, leaving the value blank → value kept.
    const desc = within(dialog).getByLabelText(/description/i)
    await user.clear(desc)
    await user.type(desc, 'Rotated label')
    await user.click(within(dialog).getByRole('button', { name: /^rotate$/i }))
    await waitFor(() =>
      expect(api.putSecret).toHaveBeenCalledWith(
        {
          name: 'gdrive/token',
          value: '',
          description: 'Rotated label',
        },
        undefined,
        { tenant: 't1' },
      ),
    )
  })

  it('deletes a secret after confirmation (DELETE)', async () => {
    api.listSecrets.mockResolvedValue(oneSecret)
    api.deleteSecret.mockResolvedValue(undefined)
    const user = userEvent.setup()
    wrap(<SecretsTab />)
    await user.click(await screen.findByRole('button', { name: /delete/i }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/connector config/i)).toBeInTheDocument()
    expect(
      await within(dialog).findByText(/no connector in the source roster/i),
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: /delete/i }))
    await waitFor(() =>
      expect(api.deleteSecret).toHaveBeenCalledWith('gdrive/token', undefined, {
        tenant: 't1',
      }),
    )
  })
})

// scripts/check-tenant-bound-writes.sh: a write paused offline and resumed
// after a tenant switch goes out with the tenant that started it, never the
// new one. The global store's tab is not keyed by the tenant, so it stays
// mounted across the switch and its paused delete resumes.
describe('SecretsTab — a paused write keeps its tenant', () => {
  afterEach(() => {
    onlineManager.setOnline(true)
    authState.activeTenant = 't1'
  })

  it('deletes the global secret with the tenant that asked', async () => {
    api.listSecrets.mockResolvedValue(oneSecret)
    api.deleteSecret.mockResolvedValue(undefined)
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const tree = () => (
      <QueryClientProvider client={qc}>
        <SecretsTab />
      </QueryClientProvider>
    )
    const view = render(tree())
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: /delete/i }))
    const dialog = await screen.findByRole('dialog')
    onlineManager.setOnline(false)
    await user.click(within(dialog).getByRole('button', { name: /delete/i }))
    expect(api.deleteSecret).not.toHaveBeenCalled()

    authState.activeTenant = 't2'
    view.rerender(tree())
    act(() => onlineManager.setOnline(true))
    await waitFor(() =>
      expect(api.deleteSecret).toHaveBeenCalledWith('gdrive/token', undefined, {
        tenant: 't1',
      }),
    )
    expect(api.deleteSecret).not.toHaveBeenCalledWith(
      'gdrive/token',
      undefined,
      expect.objectContaining({ tenant: 't2' }),
    )
  })
})
