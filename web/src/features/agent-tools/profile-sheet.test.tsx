// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The profile sheet (the arrow of a row): rename a profile, switch it between its own
// account and an API key, sign it in again, remove it. Renaming needs the newer engine; an
// older one is told apart by its answer and the old name stays, said out loud.
import { onlineManager, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient } from '@/test/intel'
import './i18n'

const { api, auth, signIn, providers } = vi.hoisted(() => ({
  api: {
    inventory: vi.fn(),
    pins: vi.fn().mockResolvedValue({ pins: [] }),
    providers: vi.fn(),
    plan: vi.fn(),
    install: vi.fn(),
    job: vi.fn(),
    detect: vi.fn(),
  },
  auth: {
    isSuperadmin: true,
    can: (_permission: string): boolean => true,
    activeTenant: 't1' as string | null,
    principal: { user_id: 'root', aal: 1 },
  },
  signIn: {
    status: vi.fn(),
    start: vi.fn(),
    get: vi.fn(),
    code: vi.fn(),
    cancel: vi.fn(),
  },
  providers: { list: vi.fn() },
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))
vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  agentToolsApi: api,
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))
vi.mock('@/features/first-hour/api', async (orig) => ({
  ...((await orig()) as object),
  signInApi: signIn,
}))
vi.mock('@/features/providers/api', async (orig) => ({
  ...((await orig()) as object),
  providersApi: providers,
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { readinessOf } from '@/features/first-hour/readiness.fixture'
import { ApiError } from '@/lib/api/errors'
import { useTenantStore } from '@/stores/tenant'
import { AccountBadge, AccountMarksProvider } from './account-marks'
import { AgentToolsView } from './agent-tools-view'
import type { ProviderSnapshot } from './api'
import { choosableExecutables } from './inventory'
import { useAccountRow } from './profile-row'
import { ProfileRuntime, ProfileRuntimeSummary } from './profile-runtime'
import { ProfileSheet } from './profile-sheet'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

const snap = (driver: string, over: Partial<ProviderSnapshot> = {}) =>
  ({
    instance: driver,
    driver,
    default: true,
    config_dir: `/home/op/.${driver}`,
    state: 'ready',
    installed: true,
    version: `${driver}-cli 1.2.3`,
    limits: [],
    models: [],
    checked_at: '2026-10-09T10:00:00Z',
    source: `${driver} --version`,
    ...over,
  }) satisfies ProviderSnapshot

const account = (
  ref: string,
  name: string,
  over: Partial<ProviderAccountDTO> = {},
): ProviderAccountDTO => ({
  account_ref: ref,
  name,
  driver: 'claude',
  environment_ref: 'xenv_1',
  state: 'active',
  home_mode: 'managed',
  home_generation: 1,
  home_relative: '',
  isolation_level: 'shared',
  auth_source: 'provider_account_home',
  identity: '',
  identity_source: 'none',
  created_at: '2026-10-01T10:00:00Z',
  updated_at: '2026-10-01T10:00:00Z',
  ...over,
})

const page = <T,>(items: T[]) => ({ items, has_more: false })

/** The sheet of one account, as its row opens it. */
function SheetOf({ account }: { account: ProviderAccountDTO }) {
  const model = useAccountRow(account)
  return (
    <ProfileSheet
      toolName="Claude Code"
      model={model}
      account={account}
      onOpenChange={() => {}}
      onSignIn={() => {}}
    />
  )
}

function mount(elsewhere?: ReactNode) {
  const qc = createTestQueryClient()
  return render(
    <QueryClientProvider client={qc}>
      <AgentToolsView />
      {elsewhere}
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  auth.can = () => true
  auth.isSuperadmin = true
  useTenantStore.setState({ activeTenant: 't1' })
  api.inventory.mockResolvedValue({
    drivers: ['claude', 'codex', 'grok'],
    inventory: {
      installed: [
        {
          driver: 'claude',
          version: '2.1.295',
          state: 'installed',
          executable: '/tools/claude/claude',
        },
      ],
      leftovers: [],
    },
    read_only: false,
    jobs: [],
  })
  api.providers.mockResolvedValue({
    providers: [
      snap('claude', { version: '2.1.295 (Claude Code)' }),
      snap('codex', { version: 'codex-cli 0.162.0' }),
      snap('grok', { installed: false, state: 'not_installed', version: '' }),
    ],
  })
  api.plan.mockResolvedValue({
    driver: 'grok',
    version: 'stable',
    digest: 'd1',
    verification: 'none-origin-only',
    executable: '/tools/grok/grok',
  })
  signIn.status.mockImplementation(
    (driver: string, _tenant: unknown, _signal: unknown, ref?: string) =>
      Promise.resolve({
        driver,
        installed: driver !== 'grok',
        signed_in: ref !== 'ppf_b',
      }),
  )
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
    readinessOf({ claude: 'own_login', codex: 'own_login' }),
  )
  vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
    page([
      account('ppf_b', 'claude-b'),
      account('ppf_c', 'claude-c', {
        auth_source: 'managed_injection',
        provider_record_ref: 'prv_1',
      }),
    ]),
  )
  providers.list.mockResolvedValue(
    page([
      {
        provider_ref: 'prv_1',
        kind: 'anthropic',
        display_name: 'Local stub',
        key_hint: 'sk-…7f2a',
        state: 'active',
      },
    ]),
  )
})

async function openSheet(
  user: ReturnType<typeof userEvent.setup>,
  name: string,
  id = name,
) {
  const row = await within(
    await screen.findByTestId('tool-claude'),
  ).findByTestId(`profile-${id}`)
  await user.click(
    within(row).getByRole('button', { name: new RegExp(`^${name}`) }),
  )
  return screen.findByRole('dialog', { name })
}

beforeEach(() => {
  vi.spyOn(agentOpsApi, 'patchAccountMetadata').mockImplementation(
    async (ref, body) => account(ref, body.name ?? 'claude-b'),
  )
  vi.spyOn(agentOpsApi, 'patchProfile').mockResolvedValue({} as never)
  vi.spyOn(agentOpsApi, 'retireProfile').mockResolvedValue({} as never)
})

describe('Profile sheet', () => {
  it('renames a profile in place with the new name sent to the engine', async () => {
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-b')
    const name = within(sheet).getByRole('textbox', { name: 'Name' })
    expect(name).toHaveValue('claude-b')
    expect(
      within(sheet).queryByRole('button', { name: 'Save name' }),
    ).toBeNull()
    await user.clear(name)
    await user.type(name, 'work')
    await user.click(within(sheet).getByRole('button', { name: 'Save name' }))
    await waitFor(() =>
      expect(agentOpsApi.patchAccountMetadata).toHaveBeenCalledWith(
        'ppf_b',
        { name: 'work' },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('edits the display name and color in place, and the row wears them with no reload', async () => {
    // The engine keeps what it was sent; the list and the single read answer from it.
    let stored = account('ppf_b', 'claude-b')
    vi.spyOn(agentOpsApi, 'listAccounts').mockImplementation(async () =>
      page([stored, account('ppf_c', 'claude-c')]),
    )
    vi.spyOn(agentOpsApi, 'getAccount').mockImplementation(async () => stored)
    vi.spyOn(agentOpsApi, 'patchAccountMetadata').mockImplementation(
      async (_ref, body) => {
        stored = {
          ...stored,
          ...(body.display_name !== undefined && {
            display_name: body.display_name,
          }),
          ...(body.accent !== undefined && { accent: body.accent }),
        }
        return stored
      },
    )
    const user = userEvent.setup()
    // A badge elsewhere in the console (Sessions, the header, Now): the same component.
    mount(
      <AccountMarksProvider>
        <div data-testid="elsewhere">
          <AccountBadge profileRef="ppf_b" />
        </div>
      </AccountMarksProvider>,
    )
    const sheet = await openSheet(user, 'claude-b')
    await user.click(
      within(sheet).getByRole('button', { name: 'Edit label and color' }),
    )
    await user.type(
      await within(sheet).findByRole('textbox', { name: 'Display name' }),
      'Research',
    )
    await user.selectOptions(
      within(sheet).getByRole('combobox', { name: 'Color' }),
      'purple',
    )
    await user.click(within(sheet).getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(agentOpsApi.patchAccountMetadata).toHaveBeenCalledWith(
        'ppf_b',
        { display_name: 'Research', accent: 'purple' },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
    const row = within(await screen.findByTestId('tool-claude')).getByTestId(
      'profile-claude-b',
    )
    await waitFor(() =>
      expect(
        within(row).getByText('Research', { ignore: '.sr-only' }),
      ).toBeTruthy(),
    )
    expect(row.querySelector('[data-provider-accent="purple"]')).not.toBeNull()
    const elsewhere = screen.getByTestId('elsewhere')
    await waitFor(() =>
      expect(within(elsewhere).getByText('Research')).toBeTruthy(),
    )
    expect(
      elsewhere.querySelector('[data-provider-accent="purple"]'),
    ).not.toBeNull()
  })

  it('offers the new colors of the palette in the editor', async () => {
    vi.spyOn(agentOpsApi, 'getAccount').mockResolvedValue(
      account('ppf_b', 'claude-b'),
    )
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-b')
    await user.click(
      within(sheet).getByRole('button', { name: 'Edit label and color' }),
    )
    const color = await within(sheet).findByRole('combobox', { name: 'Color' })
    expect(
      within(color)
        .getAllByRole('option')
        .map((o) => o.textContent),
    ).toEqual([
      'Default',
      'Orange',
      'Green',
      'Amber',
      'Red',
      'Blue',
      'Purple',
      'Pink',
      'Teal',
      'Slate',
    ])
  })

  it.each([400, 422])(
    "shows the engine's own message when it answers %i, and keeps the old name",
    async (status) => {
      vi.spyOn(agentOpsApi, 'patchAccountMetadata').mockRejectedValue(
        new ApiError(status, 'bad_request', 'The name is not allowed here.'),
      )
      const user = userEvent.setup()
      mount()
      const sheet = await openSheet(user, 'claude-b')
      const name = within(sheet).getByRole('textbox', { name: 'Name' })
      await user.clear(name)
      await user.type(name, 'work')
      await user.click(within(sheet).getByRole('button', { name: 'Save name' }))
      expect(
        await within(sheet).findByText('The name is not allowed here.'),
      ).toBeInTheDocument()
      expect(
        within(sheet).queryByText('Renaming needs a newer engine.'),
      ).toBeNull()
      expect(name).toHaveValue('claude-b')
    },
  )

  it('says so when an older engine ignores the new name', async () => {
    vi.spyOn(agentOpsApi, 'patchAccountMetadata').mockResolvedValue(
      account('ppf_b', 'claude-b'),
    )
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-b')
    const name = within(sheet).getByRole('textbox', { name: 'Name' })
    await user.clear(name)
    await user.type(name, 'work')
    await user.click(within(sheet).getByRole('button', { name: 'Save name' }))
    expect(
      await within(sheet).findByText('Renaming needs a newer engine.'),
    ).toBeInTheDocument()
  })

  it('says a name that is taken is taken', async () => {
    vi.spyOn(agentOpsApi, 'patchAccountMetadata').mockRejectedValue(
      new ApiError(409, 'conflict', 'That account name is taken.'),
    )
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-b')
    const name = within(sheet).getByRole('textbox', { name: 'Name' })
    await user.clear(name)
    await user.type(name, 'work')
    await user.click(within(sheet).getByRole('button', { name: 'Save name' }))
    expect(
      await within(sheet).findByText('That name is already taken.'),
    ).toBeInTheDocument()
  })

  it('does not send a name the engine would refuse', async () => {
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-b')
    const name = within(sheet).getByRole('textbox', { name: 'Name' })
    await user.clear(name)
    await user.type(name, 'Work Claude')
    expect(
      within(sheet).getByRole('button', { name: 'Save name' }),
    ).toBeDisabled()
    expect(
      within(sheet).getByText(
        'Use lowercase letters, digits and dashes, starting with a letter.',
      ),
    ).toBeInTheDocument()
  })

  it('switches an account profile to an API key with the existing profile update', async () => {
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-b')
    expect(within(sheet).getByRole('radio', { name: 'Account' })).toBeChecked()
    await user.click(within(sheet).getByRole('radio', { name: 'API key' }))
    const save = within(sheet).getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()
    await user.selectOptions(
      within(sheet).getByRole('combobox', { name: 'API key' }),
      'Local stub (sk-…7f2a)',
    )
    await user.click(save)
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_b',
        { auth_source: 'managed_injection', provider_record_ref: 'prv_1' },
        expect.anything(),
      ),
    )
  })

  it('switches a key profile back to its own account, unbinding the key', async () => {
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-c')
    expect(within(sheet).getByRole('radio', { name: 'API key' })).toBeChecked()
    await user.click(within(sheet).getByRole('radio', { name: 'Account' }))
    await user.click(within(sheet).getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_c',
        { auth_source: 'provider_account_home', provider_record_ref: '' },
        expect.anything(),
      ),
    )
  })

  it('switches a profile off and on from its row, and a switched-off profile stays listed', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_b', 'claude-b'),
        account('ppf_d', 'claude-d', { state: 'disabled' }),
      ]),
    )
    const user = userEvent.setup()
    mount()
    const claude = await screen.findByTestId('tool-claude')
    const on = await within(claude).findByRole('switch', {
      name: 'Use claude-b for new sessions',
    })
    expect(on).toBeChecked()
    await user.click(on)
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_b',
        { state: 'disabled' },
        expect.anything(),
      ),
    )
    const off = within(claude).getByRole('switch', {
      name: 'Use claude-d for new sessions',
    })
    expect(off).not.toBeChecked()
    await user.click(off)
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_d',
        { state: 'active' },
        expect.anything(),
      ),
    )
  })

  it("manages a profile's models: hide one, move one, add one the tool does not list", async () => {
    // The list is the person's preference: it needs a user principal to be kept.
    const principal = auth.principal
    auth.principal = { kind: 'user', user_id: 'root', aal: 1 } as never
    try {
      vi.spyOn(agentOpsApi, 'profileModels').mockResolvedValue({
        profile_ref: 'ppf_b',
        driver: 'claude',
        state: 'fresh',
        models: [
          {
            id: 'claude-opus-5-5',
            display_name: 'Claude Opus 5.5',
            supports_fast_mode: true,
          },
          { id: 'claude-sonnet-5-5', display_name: 'Claude Sonnet 5.5' },
        ],
        default_model: '',
        free_text: true,
        checked_at: '2026-11-09T10:00:00Z',
        refresh_interval_seconds: 120,
      })
      const user = userEvent.setup()
      mount()
      const sheet = await openSheet(user, 'claude-b')
      const models = await within(sheet).findByRole('region', {
        name: 'Models',
      })
      expect(within(models).getByText('Fast mode')).toBeInTheDocument()
      const order = () =>
        within(models)
          .getAllByRole('switch')
          .map((s) => s.getAttribute('aria-label'))

      await user.click(
        within(models).getByRole('switch', { name: 'Show Claude Sonnet 5.5' }),
      )
      expect(
        within(models).getByRole('switch', { name: 'Show Claude Sonnet 5.5' }),
      ).not.toBeChecked()

      await user.click(
        within(models).getByRole('button', {
          name: 'Move Claude Sonnet 5.5 up',
        }),
      )
      expect(order()).toEqual([
        'Show Claude Sonnet 5.5',
        'Show Claude Opus 5.5',
      ])

      await user.type(
        within(models).getByRole('textbox', { name: 'Add custom model' }),
        'my-model',
      )
      await user.click(within(models).getByRole('button', { name: 'Add' }))
      expect(
        within(models).getByRole('switch', { name: 'Show My Model' }),
      ).toBeChecked()
      await user.click(
        within(models).getByRole('button', { name: 'Remove My Model' }),
      )
      expect(
        within(models).queryByRole('switch', { name: 'Show My Model' }),
      ).toBeNull()
    } finally {
      auth.principal = principal
    }
  })

  it('shows a model an administrator withheld from everyone as off and locked, and says so', async () => {
    const principal = auth.principal
    auth.principal = { kind: 'user', user_id: 'root', aal: 1 } as never
    try {
      vi.spyOn(agentOpsApi, 'withheldModels').mockResolvedValue([
        {
          id: 'g1',
          subject_kind: 'everyone',
          subject_ref: '*',
          target_kind: 'model',
          target_ref: 'claude-sonnet-5-5',
          effect: 'forbid',
        },
      ])
      vi.spyOn(agentOpsApi, 'profileModels').mockResolvedValue({
        profile_ref: 'ppf_b',
        driver: 'claude',
        state: 'fresh',
        models: [
          { id: 'claude-opus-5-5', display_name: 'Claude Opus 5.5' },
          { id: 'claude-sonnet-5-5', display_name: 'Claude Sonnet 5.5' },
        ],
        default_model: '',
        free_text: true,
        checked_at: '2026-11-09T10:00:00Z',
        refresh_interval_seconds: 120,
      })
      const user = userEvent.setup()
      mount()
      const sheet = await openSheet(user, 'claude-b')
      const models = await within(sheet).findByRole('region', {
        name: 'Models',
      })
      // The person's own switch can only narrow what the organization offers: it cannot
      // turn a withheld model on.
      const withheld = await within(models).findByRole('switch', {
        name: 'Show Claude Sonnet 5.5',
      })
      await waitFor(() => expect(withheld).toBeDisabled())
      expect(withheld).not.toBeChecked()
      expect(
        within(models).getByText('Withheld for everyone by an administrator'),
      ).toBeInTheDocument()
      const offered = within(models).getByRole('switch', {
        name: 'Show Claude Opus 5.5',
      })
      expect(offered).toBeEnabled()
      expect(offered).toBeChecked()
    } finally {
      auth.principal = principal
    }
  })

  // A reader who reads no model-access grants still sees the models the engine
  // marks as not theirs to run, off and locked, with the engine's own reason.
  it('shows a model the engine marks as not assigned to the reader as off and locked', async () => {
    const principal = auth.principal
    auth.principal = { kind: 'user', user_id: 'root', aal: 1 } as never
    try {
      vi.spyOn(agentOpsApi, 'withheldModels').mockResolvedValue([])
      vi.spyOn(agentOpsApi, 'profileModels').mockResolvedValue({
        profile_ref: 'ppf_b',
        driver: 'claude',
        state: 'fresh',
        models: [
          { id: 'claude-opus-5-5', display_name: 'Claude Opus 5.5' },
          {
            id: 'claude-sonnet-5-5',
            display_name: 'Claude Sonnet 5.5',
            withheld: true,
          },
        ],
        default_model: '',
        free_text: true,
        checked_at: '2026-11-09T10:00:00Z',
        refresh_interval_seconds: 120,
      })
      const user = userEvent.setup()
      mount()
      const sheet = await openSheet(user, 'claude-b')
      const models = await within(sheet).findByRole('region', {
        name: 'Models',
      })
      const marked = await within(models).findByRole('switch', {
        name: 'Show Claude Sonnet 5.5',
      })
      expect(marked).toBeDisabled()
      expect(marked).not.toBeChecked()
      expect(
        within(models).getByText('Not assigned to you'),
      ).toBeInTheDocument()
      expect(
        within(models).queryByText('Withheld for everyone by an administrator'),
      ).toBeNull()
      expect(
        within(models).getByRole('switch', { name: 'Show Claude Opus 5.5' }),
      ).toBeEnabled()
    } finally {
      auth.principal = principal
    }
  })

  it("sets a Claude profile's auto-compact window, refusing a value outside the tool's range", async () => {
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-b')
    const runtime = await within(sheet).findByRole('region', {
      name: 'Runtime',
    })
    const field = within(runtime).getByRole('textbox', {
      name: 'Auto-compact after',
    })
    await user.type(field, '5000')
    expect(
      within(runtime).getByText(
        'Enter a whole number from 100000 to 1000000, or leave it empty.',
      ),
    ).toBeInTheDocument()
    expect(within(runtime).getByRole('button', { name: 'Save' })).toBeDisabled()
    await user.clear(field)
    await user.type(field, '250000')
    await user.click(within(runtime).getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_b',
        { auto_compact_window: 250000 },
        expect.anything(),
      ),
    )
  })

  it('saves launch arguments for the tenant it was opened in, and says a refusal in the engine words', async () => {
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-b')
    const runtime = await within(sheet).findByRole('region', {
      name: 'Runtime',
    })
    const field = within(runtime).getByRole('textbox', {
      name: 'Launch arguments',
    })
    await user.type(field, '--max-turns 40')
    await user.click(
      within(runtime).getByRole('button', { name: 'Save launch arguments' }),
    )
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_b',
        { launch_args: ['--max-turns', '40'] },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
    vi.mocked(agentOpsApi.patchProfile).mockRejectedValueOnce(
      new ApiError(
        422,
        'unprocessable',
        'launch argument "--add-dir" is refused: it gives the session another directory',
      ),
    )
    await user.clear(field)
    await user.type(field, '--add-dir /')
    await user.click(
      within(runtime).getByRole('button', { name: 'Save launch arguments' }),
    )
    expect(
      await within(runtime).findByText(
        'launch argument "--add-dir" is refused: it gives the session another directory',
      ),
    ).toBeInTheDocument()
  })

  // The profile's environment variables, a per-instance environment,
  // each on the engine's allow-list; a typing slip is said here, a refusal in the engine's words.
  it('saves environment variables for the tenant it was opened in, and says a slip or a refusal', async () => {
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-b')
    const runtime = await within(sheet).findByRole('region', {
      name: 'Runtime',
    })
    const field = within(runtime).getByRole('textbox', {
      name: 'Environment variables',
    })
    const saveButton = () =>
      within(runtime).getByRole('button', {
        name: 'Save environment variables',
      })
    await user.type(field, 'MAX_THINKING_TOKENS')
    await user.click(saveButton())
    expect(
      await within(runtime).findByText(
        'Write each variable as NAME=value, separated by spaces.',
      ),
    ).toBeInTheDocument()
    expect(agentOpsApi.patchProfile).not.toHaveBeenCalled()
    await user.clear(field)
    await user.type(field, 'MAX_THINKING_TOKENS=8000 DISABLE_TELEMETRY=1')
    await user.click(saveButton())
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_b',
        {
          launch_env: { MAX_THINKING_TOKENS: '8000', DISABLE_TELEMETRY: '1' },
        },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
    vi.mocked(agentOpsApi.patchProfile).mockRejectedValueOnce(
      new ApiError(
        422,
        'unprocessable',
        'environment variable "ANTHROPIC_BASE_URL" is refused: it changes where the tool\'s traffic goes',
      ),
    )
    await user.clear(field)
    await user.type(field, 'ANTHROPIC_BASE_URL=https://elsewhere.example')
    await user.click(saveButton())
    expect(
      await within(runtime).findByText(
        'environment variable "ANTHROPIC_BASE_URL" is refused: it changes where the tool\'s traffic goes',
      ),
    ).toBeInTheDocument()
  })

  // A write paused offline is refused across a tenant switch: the privileged hook's guard
  // stops it before it is sent (use-privileged-mutation.ts, attempt.dispatchGuard), as the
  // paused removal below. Without the guard the write goes out on resume, so this test asks
  // that nothing was sent at all and that the write ended refused, not merely that nothing
  // reached the tenant switched to.
  it('sends no paused launch arguments once the tenant changes: the guard refuses them', async () => {
    const user = userEvent.setup()
    const qc = createTestQueryClient()
    const tree = () => (
      <QueryClientProvider client={qc}>
        <AgentToolsView />
      </QueryClientProvider>
    )
    const view = render(tree())
    try {
      const sheet = await openSheet(user, 'claude-b')
      const runtime = await within(sheet).findByRole('region', {
        name: 'Runtime',
      })
      await user.type(
        within(runtime).getByRole('textbox', { name: 'Launch arguments' }),
        '--max-turns 40',
      )
      onlineManager.setOnline(false)
      await user.click(
        within(runtime).getByRole('button', {
          name: 'Save launch arguments',
        }),
      )
      expect(agentOpsApi.patchProfile).not.toHaveBeenCalled()
      // The click left the write queued, waiting for the network.
      expect(qc.getMutationCache().findAll({ status: 'pending' })).toHaveLength(
        1,
      )

      auth.activeTenant = 't2'
      act(() => useTenantStore.setState({ activeTenant: 't2' }))
      view.rerender(tree())
      act(() => onlineManager.setOnline(true))
      // The queued write has settled: refused at dispatch, never sent.
      await waitFor(() =>
        expect(qc.getMutationCache().findAll({ status: 'pending' })).toEqual(
          [],
        ),
      )
      expect(agentOpsApi.patchProfile).not.toHaveBeenCalled()
      expect(qc.getMutationCache().findAll({ status: 'success' })).toEqual([])
      expect(qc.getMutationCache().findAll({ status: 'error' })).toHaveLength(1)
    } finally {
      onlineManager.setOnline(true)
      auth.activeTenant = 't1'
      useTenantStore.setState({ activeTenant: 't1' })
    }
  })

  it('lets a superadmin choose the executable from what the engine detected', async () => {
    api.detect.mockResolvedValue({
      candidates: [
        {
          path: '/usr/local/bin/claude',
          match: 'unverified',
          executable: true,
        },
        {
          path: '/srv/olivares/tools/claude/2.1.300/claude',
          match: 'registered',
          executable: true,
        },
        { path: '/opt/broken/claude', match: 'damaged', executable: false },
      ],
    })
    vi.spyOn(agentOpsApi, 'profileConfiguration').mockResolvedValue({
      profile_ref: 'ppf_b',
      driver: 'claude',
      binary_path: '/usr/local/bin/claude',
    } as never)
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-b')
    const runtime = await within(sheet).findByRole('region', {
      name: 'Runtime',
    })
    await user.click(
      within(runtime).getByRole('button', { name: 'Choose executable' }),
    )
    const select = await within(runtime).findByRole('combobox', {
      name: 'Executable',
    })
    expect(select).toHaveValue('/usr/local/bin/claude')
    expect(
      within(select).queryByRole('option', { name: '/opt/broken/claude' }),
    ).toBeNull()
    expect(api.detect).toHaveBeenCalledWith('claude', expect.anything())
    await user.selectOptions(
      select,
      '/srv/olivares/tools/claude/2.1.300/claude',
    )
    await user.click(
      within(runtime).getByRole('button', { name: 'Save executable' }),
    )
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_b',
        { binary_path: '/srv/olivares/tools/claude/2.1.300/claude' },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  // Only a superadmin reaches the tool boxes; the runtime section itself offers the
  // executable choice to nobody else.
  it('offers the executable choice to superadmins only', async () => {
    auth.isSuperadmin = false
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <ProfileRuntime account={account('ppf_b', 'claude-b')} />
      </QueryClientProvider>,
    )
    const runtime = await screen.findByRole('region', { name: 'Runtime' })
    expect(
      within(runtime).getByRole('textbox', { name: 'Launch arguments' }),
    ).toBeInTheDocument()
    expect(
      within(runtime).queryByRole('button', { name: 'Choose executable' }),
    ).toBeNull()
    expect(api.detect).not.toHaveBeenCalled()
  })

  // The engine applies a binary path and a configuration directory to any tool, and owns
  // Codex's launch end to end (app-server): a Codex profile has those two, never Claude
  // Code's own rows (auto-compact, launch arguments and variables, idle compaction).
  it('gives a Codex profile its runtime: the executable a superadmin chooses and its configuration directory', async () => {
    api.detect.mockResolvedValue({
      candidates: [
        { path: '/usr/local/bin/codex', match: 'unverified', executable: true },
        {
          path: '/srv/olivares/tools/codex/0.162.0/codex',
          match: 'registered',
          executable: true,
        },
      ],
    })
    vi.spyOn(agentOpsApi, 'profileConfiguration').mockResolvedValue({
      profile_ref: 'ppf_x',
      driver: 'codex',
    } as never)
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue(
      page([
        account('ppf_b', 'claude-b'),
        account('ppf_x', 'codex-a', {
          driver: 'codex',
          config_dir: '/srv/olivares/accounts/x/.codex',
        }),
      ]),
    )
    const user = userEvent.setup()
    mount()
    const row = await within(
      await screen.findByTestId('tool-codex'),
    ).findByTestId('profile-codex-a')
    await user.click(within(row).getByRole('button', { name: /^codex-a/ }))
    const sheet = await screen.findByRole('dialog', { name: 'codex-a' })
    const runtime = await within(sheet).findByRole('region', {
      name: 'Runtime',
    })
    for (const claudeOnly of [
      'Auto-compact after',
      'Launch arguments',
      'Environment variables',
      'Compact when idle for',
    ])
      expect(
        within(runtime).queryByRole('textbox', { name: claudeOnly }),
      ).toBeNull()
    expect(
      within(runtime).getByTitle('/srv/olivares/accounts/x/.codex'),
    ).toBeVisible()
    await user.click(
      within(runtime).getByRole('button', { name: 'Choose executable' }),
    )
    const select = await within(runtime).findByRole('combobox', {
      name: 'Executable',
    })
    expect(api.detect).toHaveBeenCalledWith('codex', expect.anything())
    await user.selectOptions(select, '/srv/olivares/tools/codex/0.162.0/codex')
    await user.click(
      within(runtime).getByRole('button', { name: 'Save executable' }),
    )
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_x',
        { binary_path: '/srv/olivares/tools/codex/0.162.0/codex' },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  // A Codex profile's runtime holds only what the reader may see: the model and effort its
  // new sessions start on, and for its owner who is no superadmin the configuration
  // directory, never the executable.
  it('gives a Codex profile its session defaults, and shows its owner the configuration directory', async () => {
    auth.isSuperadmin = false
    const qc = createTestQueryClient()
    const { rerender } = render(
      <QueryClientProvider client={qc}>
        <ProfileRuntime
          account={account('ppf_x', 'codex-a', { driver: 'codex' })}
        />
      </QueryClientProvider>,
    )
    const defaults = await screen.findByRole('region', { name: 'Runtime' })
    expect(within(defaults).getByText('New sessions start on')).toBeVisible()
    expect(within(defaults).queryByText('Configuration directory')).toBeNull()
    rerender(
      <QueryClientProvider client={qc}>
        <ProfileRuntime
          account={account('ppf_x', 'codex-a', {
            driver: 'codex',
            config_dir: '/home/olivia/.codex',
          })}
        />
      </QueryClientProvider>,
    )
    const runtime = await screen.findByRole('region', { name: 'Runtime' })
    expect(within(runtime).getByTitle('/home/olivia/.codex')).toBeVisible()
    expect(
      within(runtime).queryByRole('button', { name: 'Choose executable' }),
    ).toBeNull()
    expect(api.detect).not.toHaveBeenCalled()
  })

  it('sets how long a session may stay idle before it is compacted', async () => {
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-b')
    const runtime = await within(sheet).findByRole('region', {
      name: 'Runtime',
    })
    const field = within(runtime).getByRole('textbox', {
      name: 'Compact when idle for',
    })
    await user.type(field, '2000')
    expect(
      within(runtime).getByText(
        'Enter a whole number of minutes from 1 to 1440, or leave it empty.',
      ),
    ).toBeInTheDocument()
    await user.clear(field)
    await user.type(field, '45')
    await user.click(
      within(runtime).getByRole('button', { name: 'Save idle compaction' }),
    )
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_b',
        { idle_compact_minutes: 45 },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('shows the configuration directory when the engine gives it, and nothing when it does not', async () => {
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue(
      page([
        account('ppf_b', 'claude-b', {
          config_dir: '/srv/olivares/accounts/b/.claude',
        }),
        account('ppf_c', 'claude-c'),
      ]),
    )
    const user = userEvent.setup()
    mount()
    let sheet = await openSheet(user, 'claude-b')
    let runtime = await within(sheet).findByRole('region', { name: 'Runtime' })
    expect(within(runtime).getByText('Configuration directory')).toBeVisible()
    // The whole path is PathText's: cut in its middle on screen, whole in its title.
    expect(
      within(runtime).getByTitle('/srv/olivares/accounts/b/.claude'),
    ).toBeVisible()
    await user.keyboard('{Escape}')
    sheet = await openSheet(user, 'claude-c')
    runtime = await within(sheet).findByRole('region', { name: 'Runtime' })
    expect(within(runtime).queryByText('Configuration directory')).toBeNull()
  })

  it('shows a person who may read a profile and not change it its runtime, as text', async () => {
    auth.isSuperadmin = false
    auth.can = (permission) =>
      !permission.endsWith(':write') && !permission.endsWith(':admin')
    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <SheetOf
          account={account('ppf_b', 'claude-b', {
            auto_compact_window: 300000,
            launch_args: ['--max-turns', '40'],
            launch_env: { MAX_THINKING_TOKENS: '8000', DISABLE_TELEMETRY: '1' },
            idle_compact_minutes: 90,
            config_dir: '/home/olivia/.claude',
          })}
        />
      </QueryClientProvider>,
    )
    const sheet = await screen.findByRole('dialog', { name: 'claude-b' })
    const runtime = within(sheet).getByRole('region', { name: 'Runtime' })
    // What the engine applies to the profile's new sessions, read and never changed here.
    expect(within(runtime).queryByRole('textbox')).toBeNull()
    // The one control is the path's own Copy: nothing saves or chooses.
    expect(
      within(runtime)
        .queryAllByRole('button')
        .map((button) => button.getAttribute('aria-label')),
    ).toEqual(['Copy /home/olivia/.claude'])
    expect(within(runtime).getByText('300,000 tokens')).toBeVisible()
    expect(within(runtime).getByText('--max-turns 40')).toBeVisible()
    expect(
      within(runtime).getByText('DISABLE_TELEMETRY=1 MAX_THINKING_TOKENS=8000'),
    ).toBeVisible()
    expect(within(runtime).getByText('90 minutes')).toBeVisible()
    expect(within(runtime).getByTitle('/home/olivia/.claude')).toBeVisible()
    expect(agentOpsApi.patchProfile).not.toHaveBeenCalled()
  })

  it('says the tool default for each runtime setting a profile does not declare', () => {
    render(<ProfileRuntimeSummary account={account('ppf_c', 'claude-c')} />)
    const runtime = screen.getByRole('region', { name: 'Runtime' })
    // The model and the effort of new sessions, and the auto-compact window.
    expect(within(runtime).getAllByText("The tool's default")).toHaveLength(3)
    expect(within(runtime).getAllByText('None')).toHaveLength(2)
    expect(within(runtime).getByText('Never')).toBeVisible()
    expect(within(runtime).queryByText('Configuration directory')).toBeNull()
  })

  it('shows the reader of a Codex profile its session defaults and its configuration directory', async () => {
    const { rerender } = render(
      <ProfileRuntimeSummary
        account={account('ppf_x', 'codex-a', { driver: 'codex' })}
      />,
    )
    const defaults = screen.getByRole('region', { name: 'Runtime' })
    expect(within(defaults).getAllByText("The tool's default")).toHaveLength(2)
    expect(within(defaults).queryByText('Configuration directory')).toBeNull()
    rerender(
      <ProfileRuntimeSummary
        account={account('ppf_x', 'codex-a', {
          driver: 'codex',
          config_dir: '/home/olivia/.codex',
        })}
      />,
    )
    const runtime = await screen.findByRole('region', { name: 'Runtime' })
    expect(within(runtime).getByTitle('/home/olivia/.codex')).toBeVisible()
    // The engine takes none of Claude Code's runtime settings for Codex: none is listed.
    expect(within(runtime).queryByText('Auto-compact after')).toBeNull()
    expect(within(runtime).queryByText('Launch arguments')).toBeNull()
  })

  it('removes a profile after a confirmation, through the retire route', async () => {
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-b')
    await user.click(
      within(sheet).getByRole('button', { name: 'Remove profile' }),
    )
    expect(agentOpsApi.retireProfile).not.toHaveBeenCalled()
    const confirm = await screen.findByRole('dialog', {
      name: 'Remove claude-b?',
    })
    await user.click(
      within(confirm).getByRole('button', { name: 'Remove profile' }),
    )
    await waitFor(() =>
      expect(agentOpsApi.retireProfile).toHaveBeenCalledWith(
        'ppf_b',
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  // A REMOVAL PAUSED OFFLINE NEVER LANDS IN THE TENANT SWITCHED TO: the privileged
  // hook's attempt is bound to the tenant of the click and refuses to resume after a
  // switch, and the request names the tenant of the click.
  it('sends no paused removal into the tenant switched to', async () => {
    const user = userEvent.setup()
    const qc = createTestQueryClient()
    const tree = () => (
      <QueryClientProvider client={qc}>
        <AgentToolsView />
      </QueryClientProvider>
    )
    const view = render(tree())
    const sheet = await openSheet(user, 'claude-b')
    await user.click(
      within(sheet).getByRole('button', { name: 'Remove profile' }),
    )
    const confirm = await screen.findByRole('dialog', {
      name: 'Remove claude-b?',
    })
    onlineManager.setOnline(false)
    try {
      await user.click(
        within(confirm).getByRole('button', { name: 'Remove profile' }),
      )
      expect(agentOpsApi.retireProfile).not.toHaveBeenCalled()
      // The click left the write paused, waiting for the network.
      expect(qc.getMutationCache().findAll({ status: 'pending' })).not.toEqual(
        [],
      )

      auth.activeTenant = 't2'
      act(() => useTenantStore.setState({ activeTenant: 't2' }))
      view.rerender(tree())
      act(() => onlineManager.setOnline(true))
      // The paused write has settled (refused at dispatch) or was dropped
      // with its boundary: a signal to wait on. A fixed sleep can end before
      // a loaded runner resumes the write, and then proves nothing.
      await waitFor(() =>
        expect(qc.getMutationCache().findAll({ status: 'pending' })).toEqual(
          [],
        ),
      )

      expect(agentOpsApi.retireProfile).not.toHaveBeenCalledWith(
        'ppf_b',
        expect.objectContaining({ tenant: 't2' }),
      )
      expect(agentOpsApi.retireProfile).not.toHaveBeenCalled()
    } finally {
      onlineManager.setOnline(true)
      auth.activeTenant = 't1'
    }
  })

  it('offers no Remove to a person who may not retire profiles', async () => {
    auth.can = (permission) => permission !== 'sessions:profile:admin'
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'claude-b')
    expect(
      within(sheet).queryByRole('button', { name: 'Remove profile' }),
    ).toBeNull()
  })

  it('shows the default login with its state and Sign in again, and nothing to rename or remove', async () => {
    const user = userEvent.setup()
    mount()
    const sheet = await openSheet(user, 'Default sign-in', 'default')
    expect(within(sheet).getByText('Account · signed in')).toBeInTheDocument()
    expect(
      within(sheet).getByRole('button', { name: 'Sign in again' }),
    ).toBeInTheDocument()
    expect(within(sheet).queryByRole('textbox', { name: 'Name' })).toBeNull()
    expect(
      within(sheet).queryByRole('button', { name: 'Remove profile' }),
    ).toBeNull()
  })
})

describe('choosableExecutables', () => {
  const found = (
    path: string,
    match: string,
    origin: string,
    executable = true,
  ) => ({ path, match, origin, executable })

  it('offers only what the engine treats as the tool', () => {
    const claude = [
      found('/srv/tools/claude/2.1.300/claude', 'registered', 'managed'),
      found('/srv/tools/claude/2.1.299/claude', 'unverified', 'managed'),
      found('/usr/local/bin/claude', 'unregistered-observed', 'path'),
      found('/opt/broken/claude', 'damaged', 'default'),
      found('/opt/plain/claude', 'registered', 'default', false),
    ]
    expect(choosableExecutables('claude', claude)).toEqual([
      '/srv/tools/claude/2.1.300/claude',
      '/usr/local/bin/claude',
    ])
  })

  it("offers Cursor's generic `agent` only from a managed install", () => {
    const cursor = [
      found('/srv/tools/cursor/2026.10.22/agent', 'registered', 'managed'),
      found('/usr/bin/agent', 'unregistered-observed', 'path'),
    ]
    expect(choosableExecutables('cursor', cursor)).toEqual([
      '/srv/tools/cursor/2026.10.22/agent',
    ])
  })
})
