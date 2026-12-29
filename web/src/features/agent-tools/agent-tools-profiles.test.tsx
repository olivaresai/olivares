// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// AI tools, one boxed list per installed tool: a row per profile (a provider account), the
// default login as the first profile, tools that are not installed on one line with an
// Install menu, and the install details behind the tool's menu. The page names no tool of
// its own: the tools are whatever the engine's inventory lists.
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import {
  createTestQueryClient,
  withTestLicense,
  renderWithProviders,
  testUserPrincipal,
} from '@/test/intel'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'
import { http, type RequestOptions } from '@/lib/api/client'
import type { RunUsageDTO } from '@/lib/api/sessions/types'
import './i18n'

const { api, auth, signIn, providers, ownSignIn } = vi.hoisted(() => ({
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
  },
  signIn: {
    status: vi.fn(),
    start: vi.fn(),
    get: vi.fn(),
    code: vi.fn(),
    cancel: vi.fn(),
  },
  providers: { list: vi.fn() },
  ownSignIn: {
    status: vi.fn(),
    start: vi.fn(),
    get: vi.fn(),
    code: vi.fn(),
    cancel: vi.fn(),
  },
}))
// Where the Usage place opens for the person: the one place money is told.
const usagePath = vi.hoisted(() => ({ value: null as string | null }))
vi.mock('@/features/sessions/session-meter', async (orig) => ({
  ...((await orig()) as object),
  useUsagePath: () => usagePath.value,
}))
vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  agentToolsApi: api,
}))
// This server installed the tools itself, so an update is its reviewed install.
vi.mock('./tool-updates-api', () => ({
  toolUpdatesApi: {
    owner: async (driver: string) => ({
      driver,
      installed: true,
      owner: 'olivares',
      update_with: 'install',
      live_sessions: 0,
    }),
  },
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))
vi.mock('@/features/first-hour/api', async (orig) => ({
  ...((await orig()) as object),
  signInApi: signIn,
  ownSignInApi: () => ownSignIn,
}))
vi.mock('@/features/providers/api', async (orig) => ({
  ...((await orig()) as object),
  providersApi: providers,
}))

// Exercise the spend reader supplied by this build; the other profile cases use the shared controls.
vi.mock('@/features/edition-slots', async (importOriginal) => {
  const { EDITION_SLOTS } =
    await importOriginal<typeof import('@/features/edition-slots')>()
  return { EDITION_SLOTS: { useSpend: EDITION_SLOTS.useSpend } }
})

import { agentOpsApi } from '@/lib/api/sessions/api'
import { keyReferencesApi } from '@/features/providers/key-references-api'
import type {
  ProviderAccountDTO,
  ProviderProfileDTO,
} from '@/lib/api/sessions/types'
import { readinessOf } from '@/features/first-hour/readiness.fixture'
import { firstHourKeys } from '@/features/first-hour/api'
import { ApiError } from '@/lib/api/errors'
import { useTenantStore } from '@/stores/tenant'
import { AgentToolsView } from './agent-tools-view'
import type { ProviderSnapshot } from './api'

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

// A profile as the engine lists it. `account_name` is the name of a profile that is an
// account; the default login is the profile without one.
const profile = (
  ref: string,
  accountName?: string,
  over: Partial<ProviderProfileDTO> = {},
): ProviderProfileDTO => ({
  profile_ref: ref,
  driver: 'claude',
  environment_ref: 'xenv_1',
  state: 'active',
  local_environment: true,
  operable: true,
  auth_source: 'provider_account_home',
  ...(accountName ? { account_name: accountName } : {}),
  ...over,
})

function mount(
  qc = createTestQueryClient(),
  edition: 'pending' | 'community' | 'engineer' = 'engineer',
) {
  if (edition !== 'pending') withTestLicense(qc, edition)
  return renderWithProviders(<AgentToolsView />, {
    queryClient: qc,
    auth: {
      ...auth,
      principal: {
        ...testUserPrincipal('root', 1),
        superadmin: auth.isSuperadmin,
      },
    },
  })
}

beforeEach(() => {
  // AI tools also lists the provider key references; this role reads them too.
  vi.spyOn(keyReferencesApi, 'list').mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.clearAllMocks()
  auth.can = () => true
  auth.isSuperadmin = true
  usagePath.value = null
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

it('lets the profile list finish before starting optional provider probes', async () => {
  const accounts = page([account('ppf_b', 'claude-b')])
  let finish!: (value: typeof accounts) => void
  vi.spyOn(agentOpsApi, 'listAccounts').mockReturnValueOnce(
    new Promise<typeof accounts>((resolve) => {
      finish = resolve
    }),
  )
  mount()
  try {
    const claude = await screen.findByTestId('tool-claude')
    await within(claude).findByText('Account · signed in')
    expect(api.providers).not.toHaveBeenCalled()
  } finally {
    finish(accounts)
  }
  await screen.findByTestId('profile-claude-b')
  await waitFor(() => expect(api.providers).toHaveBeenCalledTimes(1))
})

it('lets named profile native sign-in finish before starting optional provider probes', async () => {
  const status = { driver: 'claude', installed: true, signed_in: false }
  let finish!: (value: typeof status) => void
  signIn.status.mockImplementation(
    (driver: string, _tenant: unknown, _signal: unknown, ref?: string) =>
      ref === 'ppf_b'
        ? new Promise<typeof status>((resolve) => {
            finish = resolve
          })
        : Promise.resolve({ driver, installed: true, signed_in: true }),
  )
  mount()
  try {
    await waitFor(() =>
      expect(signIn.status).toHaveBeenCalledWith(
        'claude',
        't1',
        expect.anything(),
        'ppf_b',
        expect.anything(),
      ),
    )
    expect(api.providers).not.toHaveBeenCalled()
  } finally {
    finish(status)
  }
  await waitFor(() => expect(api.providers).toHaveBeenCalledTimes(1))
})

it('keeps optional probes behind native status created by a completed profile list', async () => {
  const accounts = page([account('ppf_b', 'claude-b')])
  const status = { driver: 'claude', installed: true, signed_in: false }
  let finishList!: (value: typeof accounts) => void
  let finishStatus!: (value: typeof status) => void
  vi.spyOn(agentOpsApi, 'listAccounts').mockReturnValueOnce(
    new Promise<typeof accounts>((resolve) => {
      finishList = resolve
    }),
  )
  signIn.status.mockImplementation(
    (driver: string, _tenant: unknown, _signal: unknown, ref?: string) =>
      ref === 'ppf_b'
        ? new Promise<typeof status>((resolve) => {
            finishStatus = resolve
          })
        : Promise.resolve({ driver, installed: true, signed_in: true }),
  )
  mount()
  try {
    const claude = await screen.findByTestId('tool-claude')
    await within(claude).findByText('Account · signed in')
    expect(api.providers).not.toHaveBeenCalled()
    finishList(accounts)
    await waitFor(() =>
      expect(signIn.status).toHaveBeenCalledWith(
        'claude',
        't1',
        expect.anything(),
        'ppf_b',
        expect.anything(),
      ),
    )
    expect(api.providers).not.toHaveBeenCalled()
  } finally {
    finishList(accounts)
    finishStatus?.(status)
  }
  await waitFor(() => expect(api.providers).toHaveBeenCalledTimes(1))
  expect(agentOpsApi.listAccounts).toHaveBeenCalledTimes(1)
})

it('keeps a completed absence answer visible while provider details refresh', async () => {
  api.providers.mockResolvedValue({
    providers: [
      snap('claude'),
      snap('grok', { installed: false, state: 'not_installed' }),
    ],
    refreshing: true,
  })
  mount()
  expect(await screen.findByTestId('not-installed')).toHaveTextContent(
    'Not installed: Grok Build',
  )
  expect(screen.getByRole('button', { name: 'Install' })).toBeEnabled()
})

it('keeps host presence unknown while a cold provider snapshot is refreshing', async () => {
  api.providers.mockResolvedValueOnce({ providers: [], refreshing: true })
  mount()
  await waitFor(() => expect(api.providers).toHaveBeenCalledTimes(1))
  expect(screen.getByTestId('tool-claude')).toBeInTheDocument()
  expect(screen.queryByTestId('not-installed')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Install' }),
  ).not.toBeInTheDocument()
  expect(await screen.findByTestId('tool-codex')).toBeInTheDocument()
  expect(await screen.findByTestId('not-installed')).toHaveTextContent(
    'Not installed: Grok Build',
  )
})

describe('AI tools: one boxed list per installed tool', () => {
  it('marks only the account whose own home is signed in as ready', async () => {
    signIn.status.mockImplementation(
      (driver: string, _tenant: unknown, _signal: unknown, ref?: string) =>
        Promise.resolve({
          driver,
          installed: true,
          signed_in: ref === 'ppf_b',
        }),
    )
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(readinessOf({}))
    mount()
    const row = await screen.findByTestId('profile-claude-b')
    expect(await within(row).findByText('Ready')).toBeInTheDocument()
    expect(within(row).getByText('Account · signed in')).toBeInTheDocument()
    const tool = await screen.findByTestId('tool-claude')
    const defaultRow = within(tool).getByTestId('profile-default')
    expect(
      await within(defaultRow).findByText('Account · not signed in'),
    ).toBeInTheDocument()
    expect(within(defaultRow).queryByText('Ready')).toBeNull()
    expect(signIn.status).toHaveBeenCalledWith(
      'claude',
      't1',
      expect.anything(),
      'ppf_b',
      expect.anything(),
    )
  })

  it('shows signed-out Codex as ready on its resolved API key without asking for sign-in', async () => {
    signIn.status.mockImplementation((driver: string) =>
      Promise.resolve({ driver, installed: true, signed_in: false }),
    )
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({
        codex: {
          provider: {
            provider_ref: 'prv_codex',
            kind: 'openai_compatible',
            display_name: 'W320 stub',
          },
        },
      }),
    )
    // The tool's own account probe still says signed out: session readiness wins.
    api.providers.mockResolvedValue({
      providers: [
        snap('codex', {
          state: 'not_signed_in',
          next_command: 'codex login --device-auth',
        }),
      ],
    })
    providers.list.mockResolvedValue(page([]))
    mount()
    const codex = await screen.findByTestId('tool-codex')
    const row = await within(codex).findByTestId('profile-default')
    expect(
      await within(row).findByText('API key · W320 stub'),
    ).toBeInTheDocument()
    expect(within(row).getByText('Ready')).toBeInTheDocument()
    expect(within(codex).queryByText(/not signed in/i)).toBeNull()
    expect(within(codex).queryByRole('button', { name: /^Sign in/ })).toBeNull()
    expect(within(codex).queryByText(/codex login/)).toBeNull()

    await userEvent.click(
      within(row).getByRole('button', { name: /^Default sign-in/ }),
    )
    const sheet = await screen.findByRole('dialog', { name: 'Default sign-in' })
    expect(within(sheet).getByText('API key · W320 stub')).toBeInTheDocument()
    expect(within(sheet).getByText('Ready')).toBeInTheDocument()
    expect(within(sheet).queryByRole('button', { name: /^Sign in/ })).toBeNull()
  })

  it('keeps sign-in available when Codex has only a refused API key', async () => {
    signIn.status.mockImplementation((driver: string) =>
      Promise.resolve({ driver, installed: true, signed_in: false }),
    )
    const answer = readinessOf({
      codex: {
        provider: { provider_ref: 'prv_codex', kind: 'openai' },
        refused: true,
      },
    })
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(answer)
    const qc = createTestQueryClient()
    mount(qc)
    const codex = await screen.findByTestId('tool-codex')
    const row = await within(codex).findByTestId('profile-default')
    expect(
      await within(row).findByText('Account · not signed in'),
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(qc.getQueryData(firstHourKeys.readiness('t1'))).toEqual(answer),
    )
    expect(
      within(row).getByRole('button', { name: /^Sign in/ }),
    ).toBeInTheDocument()
    expect(within(row).queryByText('Ready')).toBeNull()
    expect(within(row).queryByText(/API key/)).toBeNull()
  })

  it('lists a row per profile with how it signs in and one state', async () => {
    mount()
    const claude = await screen.findByTestId('tool-claude')
    expect(
      within(claude).getByRole('heading', { name: 'Claude Code' }),
    ).toBeInTheDocument()
    expect(within(claude).getByText('2.1.295')).toBeInTheDocument()
    // The tenant's default login first, then the named profiles.
    const default_ = await within(claude).findByTestId('profile-default')
    expect(
      within(default_).getByText('Account · signed in'),
    ).toBeInTheDocument()
    expect(within(default_).getByText('Ready')).toBeInTheDocument()
    const second = await within(claude).findByTestId('profile-claude-b')
    expect(
      await within(second).findByText('Account · not signed in'),
    ).toBeInTheDocument()
    expect(
      within(second).getByRole('button', { name: /^Sign in/ }),
    ).toBeInTheDocument()
    const third = await within(claude).findByTestId('profile-claude-c')
    expect(
      within(third).getByText('API key · Local stub · sk-…7f2a'),
    ).toBeInTheDocument()
    expect(within(third).getByText('Ready')).toBeInTheDocument()
  })

  // The default sign-in's 5-hour and weekly windows, as the engine's readiness
  // answer carries them, on its row and in its sheet, as a named account's are.
  it("shows the default sign-in's share of the week and of five hours", async () => {
    const answer = readinessOf({ claude: 'own_login', codex: 'own_login' })
    const observed = new Date().toISOString()
    const resets = new Date(Date.now() + 2 * 3600_000).toISOString()
    answer.tools = answer.tools.map((tool) =>
      tool.driver === 'claude'
        ? {
            ...tool,
            usage: [
              {
                window: 'five_hour',
                label: '5-hour',
                utilization: 8,
                resets_at: resets,
                observed_at: observed,
              },
              {
                window: 'seven_day',
                label: 'Weekly',
                utilization: 63,
                observed_at: observed,
              },
            ],
          }
        : tool,
    )
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(answer)
    const user = userEvent.setup()
    mount()
    const claude = await screen.findByTestId('tool-claude')
    const row = await within(claude).findByTestId('profile-default')
    expect(await within(row).findByText(/63% of the week/)).toBeInTheDocument()
    expect(within(row).getByText(/8% of 5 hours/)).toBeInTheDocument()
    await user.click(
      within(row).getByRole('button', { name: /^Default sign-in/ }),
    )
    // The sheet names every window, with its figure, its pace while the window runs (8% used
    // with 60% of five hours gone) and when it resets.
    const sheet = await screen.findByRole('dialog', { name: 'Default sign-in' })
    expect(within(sheet).getByText('Weekly 63%')).toBeInTheDocument()
    expect(within(sheet).getByText(/^5-hour 8%/)).toBeInTheDocument()
    expect(within(sheet).getByTestId('usage-pace')).toHaveTextContent(
      'Under pace',
    )
    expect(within(sheet).getByText(/^Resets /)).toBeInTheDocument()
  })

  // A person's own login is theirs to read and sign in (its own routes); the operator's
  // routes refuse it, so the row says whose it is instead of «not readable».
  it("says another person's own account is theirs to sign in, and does not ask for it", async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([account('ppf_n', 'noah-claude', { owner_id: 'u_noah' })]),
    )
    mount()
    const claude = await screen.findByTestId('tool-claude')
    const row = await within(claude).findByTestId('profile-noah-claude')
    expect(
      await within(row).findByText('Account · its owner signs it in'),
    ).toBeInTheDocument()
    expect(within(row).queryByText(/not readable/)).toBeNull()
    expect(signIn.status).not.toHaveBeenCalledWith(
      'claude',
      expect.anything(),
      expect.anything(),
      'ppf_n',
      expect.anything(),
    )
  })

  // The plan the tool reports for the default sign-in, as its vendor names it.
  it('names the plan of the default sign-in, as its tool reports it', async () => {
    signIn.status.mockImplementation(
      (driver: string, _tenant: unknown, _signal: unknown, ref?: string) =>
        Promise.resolve({
          driver,
          installed: true,
          signed_in: ref !== 'ppf_b',
          account: 'emma.carter@larkspur.example',
          ...(ref ? {} : { plan: 'pro' }),
        }),
    )
    mount()
    const claude = await screen.findByTestId('tool-claude')
    const row = await within(claude).findByTestId('profile-default')
    expect(
      await within(row).findByText(
        'Account · signed in · Claude Pro · emma.carter@larkspur.example',
      ),
    ).toBeInTheDocument()
  })

  it('says which account a signed-in profile is signed in as, as its tool reports it', async () => {
    signIn.status.mockImplementation(
      (driver: string, _tenant: unknown, _signal: unknown, ref?: string) =>
        Promise.resolve({
          driver,
          installed: true,
          signed_in: ref !== 'ppf_b',
          account: 'someone@example.test',
        }),
    )
    mount()
    const claude = await screen.findByTestId('tool-claude')
    const row = await within(claude).findByTestId('profile-default')
    expect(
      await within(row).findByText(
        'Account · signed in · someone@example.test',
      ),
    ).toBeInTheDocument()
  })

  it('names the account on a signed-in named profile, none on a signed-out one, and keeps a cut line whole in its title', async () => {
    signIn.status.mockImplementation(
      (driver: string, _tenant: unknown, _signal: unknown, ref?: string) =>
        Promise.resolve({
          driver,
          installed: true,
          signed_in: ref !== 'ppf_b',
          account: 'someone@example.test',
        }),
    )
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([account('ppf_b', 'claude-b'), account('ppf_d', 'claude-d')]),
    )
    mount()
    const named = await screen.findByTestId('profile-claude-d')
    const line = await within(named).findByText(
      'Account · signed in · someone@example.test',
    )
    expect(line).toHaveAttribute(
      'title',
      'Account · signed in · someone@example.test',
    )
    const signedOut = await screen.findByTestId('profile-claude-b')
    await within(signedOut).findByText('Account · not signed in')
    expect(within(signedOut).queryByText(/someone@example\.test/)).toBeNull()
  })

  // A person's own profiles are every edition's: in Community, where nothing
  // fills the edition seam, Add profile makes another profile of theirs, never one nobody
  // owns (P5), and asks nothing about it.
  const addsOwnProfile = async (
    dialog: HTMLElement,
    user: ReturnType<typeof userEvent.setup>,
    post: ReturnType<typeof vi.spyOn>,
    driver: string,
  ) => {
    expect(
      within(dialog).queryByRole('radiogroup', { name: 'Whose' }),
    ).toBeNull()
    await user.click(
      within(dialog).getByRole('button', { name: 'Create and sign in' }),
    )
    await waitFor(() => expect(post).toHaveBeenCalled())
    const [path, body] = post.mock.calls[0]!
    expect(path).toBe('/v1/m/sessions/provider-accounts/mine')
    expect(body).toEqual({
      driver,
      name: expect.any(String),
      idempotency_key: expect.any(String),
      new_profile: true,
    })
  }

  it('lets the administrator add another profile of their own to a tool, from its row and from the header', async () => {
    const post = vi
      .spyOn(http, 'post')
      .mockResolvedValue(account('ppf_emma2', 'claude-b', { owner_id: 'root' }))
    const user = userEvent.setup()
    mount()
    const claude = await screen.findByTestId('tool-claude')
    // Installing and signing in the tools is every edition's: no license sentence above the
    // installed tools. The edition is named only on the row of a closed capability: inside the
    // Accounts part (an account nobody owns) and on the Skills row of what a new session
    // receives (the Skills capability), below the tools.
    expect(screen.queryByText(/Add a license/)).toBeNull()
    const accounts = screen.queryByRole('region', { name: 'Accounts' })
    const skills = screen
      .queryByRole('heading', { level: 3, name: 'Skills' })
      ?.closest('li')
    for (const named of screen.queryAllByText(/Olivares AI Engineer/)) {
      expect(!!accounts?.contains(named) || !!skills?.contains(named)).toBe(
        true,
      )
    }
    expect(
      screen.getByRole('button', { name: 'Add profile' }),
    ).toBeInTheDocument()
    await user.click(
      within(claude).getByRole('button', {
        name: 'Add profile to Claude Code',
      }),
    )
    const dialog = await screen.findByRole('dialog', { name: 'Add a profile' })
    await addsOwnProfile(dialog, user, post, 'claude')
  })

  it('lets a Developer add another profile of their own from the header, to a tool they may start', async () => {
    // A Developer: they make their own accounts, never one nobody owns, and the install
    // side of the page is the deployment administrator's.
    auth.isSuperadmin = false
    auth.can = (permission) => permission !== 'sessions:account:write'
    const post = vi
      .spyOn(http, 'post')
      .mockResolvedValue(
        account('ppf_noah2', 'codex-b', { driver: 'codex', owner_id: 'root' }),
      )
    const user = userEvent.setup()
    mount()
    await user.click(await screen.findByRole('button', { name: 'Add profile' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Codex' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a profile' })
    await addsOwnProfile(dialog, user, post, 'codex')
  })

  it('does not ask the sign-in status of an installed tool that has no sign-in of its own', async () => {
    // The route refuses Qwen Code (400): asking it on every load of AI tools only made errors.
    api.inventory.mockResolvedValue({
      drivers: ['claude', 'qwen-code'],
      inventory: {
        installed: [
          {
            driver: 'claude',
            version: '2.1.295',
            state: 'installed',
            executable: '/tools/claude/claude',
          },
          {
            driver: 'qwen-code',
            version: '0.28.4',
            state: 'installed',
            executable: '/tools/qwen-code/qwen',
          },
        ],
        leftovers: [],
      },
      read_only: false,
      jobs: [],
    })
    mount()
    await screen.findByTestId('tool-qwen-code')
    await waitFor(() =>
      expect(signIn.status).toHaveBeenCalledWith(
        'claude',
        expect.anything(),
        expect.anything(),
      ),
    )
    expect(
      signIn.status.mock.calls.filter(([driver]) => driver === 'qwen-code'),
    ).toEqual([])
  })

  it('offers a tool with no sign-in of its own only an API key in Add profile, and starts no sign-in for it', async () => {
    // Qwen Code runs on a key: an account of it would start a sign-in the engine refuses (400).
    auth.isSuperadmin = false
    auth.can = (permission) => permission !== 'sessions:account:write'
    const post = vi.spyOn(http, 'post')
    const user = userEvent.setup()
    mount()
    await user.click(await screen.findByRole('button', { name: 'Add profile' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Qwen Code' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a profile' })
    const method = within(dialog).getByRole('radiogroup', {
      name: 'Signs in with',
    })
    expect(
      within(method).getByRole('radio', { name: 'Account' }),
    ).toHaveAttribute('aria-disabled', 'true')
    expect(
      within(method).getByRole('radio', { name: 'API key' }),
    ).toHaveAttribute('aria-checked', 'true')
    expect(
      within(dialog).getByText('Qwen Code runs on an API key, not a sign-in.'),
    ).toBeInTheDocument()
    expect(
      within(dialog).queryByRole('button', { name: 'Create and sign in' }),
    ).toBeNull()
    expect(post).not.toHaveBeenCalled()
  })

  it("opens the settings of a Developer's own account from Your accounts: its runtime and its models", async () => {
    // Not the deployment administrator: the tool boxes are not theirs, their own account is.
    auth.isSuperadmin = false
    auth.can = (permission) => permission !== 'sessions:account:write'
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_m', 'claude-mine', {
          owner_id: 'root',
          auto_compact_window: 300000,
        }),
      ]),
    )
    const user = userEvent.setup()
    try {
      mount()
      const mine = await screen.findByRole('region', { name: 'Your accounts' })
      await user.click(
        await within(mine).findByRole('button', {
          name: 'Settings for Claude Code',
        }),
      )
      const sheet = await screen.findByRole('dialog', { name: 'claude-mine' })
      const runtime = await within(sheet).findByRole('region', {
        name: 'Runtime',
      })
      expect(
        within(runtime).getByRole('textbox', { name: 'Auto-compact after' }),
      ).toHaveValue('300000')
      // The executable is the deployment administrator's choice: not offered here.
      expect(
        within(runtime).queryByRole('button', { name: 'Choose executable' }),
      ).toBeNull()
    } finally {
      auth.isSuperadmin = true
    }
  })

  it('names the edition to a person who is not an administrator only inside the Accounts part', async () => {
    // A developer on a Community server with no license sees no install side: the page is the
    // Accounts part, and any sentence about the edition is inside it, never above it.
    auth.isSuperadmin = false
    try {
      mount()
      const accounts = await screen.findByRole('region', { name: 'Accounts' })
      for (const named of screen.queryAllByText(
        /Olivares AI Engineer|Add a license|Ask an administrator/,
      )) {
        expect(accounts.contains(named)).toBe(true)
      }
    } finally {
      auth.isSuperadmin = true
    }
  })

  it('shows the default login as the first profile of a tool that has no named one', async () => {
    mount()
    const codex = await screen.findByTestId('tool-codex')
    expect(
      await within(codex).findByTestId('profile-default'),
    ).toHaveTextContent('Default sign-in')
    expect(within(codex).getByText('0.162.0')).toBeInTheDocument()
  })

  // The server's own login is not how people sign in: its row says so, and where each person
  // signs in their own account, so one vendor subscription is not taken for everyone's.
  it("says the default sign-in is the server's own and that each person signs in their own", async () => {
    mount()
    const codex = await screen.findByTestId('tool-codex')
    await within(codex).findByTestId('profile-default')
    expect(
      within(codex).getByText(
        /This server's own sign-in\. Each person signs in their own account under Your accounts; a vendor subscription is never shared between people\./,
      ),
    ).toBeInTheDocument()
  })

  it("shows an account's 5-hour and weekly use on its row, and nothing for one that reported none", async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_b', 'claude-b', {
          usage: [
            {
              window: 'five_hour',
              label: '5-hour',
              utilization: 41,
              observed_at: '2026-10-29T10:00:00Z',
            },
            {
              window: 'seven_day',
              label: 'Weekly',
              utilization: 17,
              observed_at: '2026-10-29T10:00:00Z',
            },
          ],
        }),
        account('ppf_c', 'claude-c'),
      ]),
    )
    mount()
    const claude = await screen.findByTestId('tool-claude')
    expect(
      await within(claude).findByTestId('profile-claude-b'),
    ).toHaveTextContent('17% of the week · 41% of 5 hours')
    // As A2 draws it: the limit sits at the right of the row, beside its state, not
    // under the name inside the button that opens the profile.
    const row = within(claude).getByTestId('profile-claude-b')
    const usage = within(row).getByTestId('account-usage')
    expect(within(row).getAllByRole('button')[0].contains(usage)).toBe(false)
    const state = within(row).getByRole('button', { name: /^Sign in/ })
    expect(
      usage.compareDocumentPosition(state) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
    expect(
      within(claude).getByTestId('profile-claude-c'),
    ).not.toHaveTextContent('%')
    expect(within(claude).getByTestId('profile-default')).not.toHaveTextContent(
      '%',
    )
  })

  it("names an account's plan after its sign-in, only while it is signed in", async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_b', 'claude-b', { plan: 'max' }),
        account('ppf_e', 'claude-e', { plan: 'max' }),
        account('ppf_f', 'claude-f'),
      ]),
    )
    mount()
    const claude = await screen.findByTestId('tool-claude')
    expect(
      await within(claude).findByTestId('profile-claude-e'),
    ).toHaveTextContent('Account · signed in · Claude Max')
    // ppf_b is signed out here: a plan the tool reported before is not shown.
    expect(
      await within(claude).findByTestId('profile-claude-b'),
    ).not.toHaveTextContent('max')
    expect(within(claude).getByTestId('profile-claude-f')).toHaveTextContent(
      'Account · signed in',
    )
  })

  it("names an account's plan as its vendor does, never the raw token", async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_e', 'claude-e', { plan: 'max' }),
        account('ppf_x', 'codex-x', { driver: 'codex', plan: 'pro' }),
        account('ppf_y', 'codex-y', { driver: 'codex', plan: 'promax' }),
      ]),
    )
    mount()
    const claude = await screen.findByTestId('tool-claude')
    expect(
      await within(claude).findByTestId('profile-claude-e'),
    ).toHaveTextContent('Account · signed in · Claude Max')
    const codex = await screen.findByTestId('tool-codex')
    expect(
      await within(codex).findByTestId('profile-codex-x'),
    ).toHaveTextContent('Account · signed in · ChatGPT Pro')
    // A plan no table names keeps the vendor and capitalizes the tool's value.
    expect(
      await within(codex).findByTestId('profile-codex-y'),
    ).toHaveTextContent('Account · signed in · ChatGPT Promax')
  })

  it('tells the default login from the profile names the engine gives: the one without a name', async () => {
    // The profile without an account name is the default login, even when a named profile
    // sits on an adopted home: the shape of the account no longer decides.
    vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue(
      page([
        profile('ppf_d'),
        profile('ppf_x', 'claude'),
        profile('ppf_b', 'claude-b'),
      ]),
    )
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_x', 'claude', { home_mode: 'adopted' }),
        account('ppf_b', 'claude-b'),
      ]),
    )
    mount()
    const claude = await screen.findByTestId('tool-claude')
    await waitFor(() =>
      expect(
        within(claude)
          .getAllByTestId(/^profile-/)
          .map((row) => row.getAttribute('data-testid')),
      ).toEqual(['profile-default', 'profile-claude', 'profile-claude-b']),
    )
    expect(within(claude).getByTestId('profile-default')).toHaveTextContent(
      'Default sign-in',
    )
  })

  it('keeps the shape rule when no profile carries a name, an engine before names', async () => {
    vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue(
      page([profile('ppf_d'), profile('ppf_b')]),
    )
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([account('ppf_b', 'claude', { home_mode: 'adopted' })]),
    )
    mount()
    const claude = await screen.findByTestId('tool-claude')
    expect(
      await within(claude).findByText('Account · not signed in'),
    ).toBeInTheDocument()
    expect(within(claude).getAllByTestId('profile-claude')).toHaveLength(1)
    expect(within(claude).queryByTestId('profile-default')).toBeNull()
  })

  it('lists the default login once when a named profile adopted it', async () => {
    // Its sign-in state differs from the default login's: the row that settles is the
    // named profile's own.
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([account('ppf_b', 'claude', { home_mode: 'adopted' })]),
    )
    mount()
    const claude = await screen.findByTestId('tool-claude')
    expect(
      await within(claude).findByText('Account · not signed in'),
    ).toBeInTheDocument()
    expect(within(claude).getAllByTestId('profile-claude')).toHaveLength(1)
  })

  it("names the default login by what it is, so it never repeats a profile's name", async () => {
    // Two named profiles that happen to be called claude and claude-b, and a default login
    // that is signed out: three rows, three different names.
    signIn.status.mockImplementation(
      (driver: string, _t: unknown, _s: unknown, ref?: string) =>
        Promise.resolve({ driver, installed: true, signed_in: !!ref }),
    )
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([account('ppf_x', 'claude'), account('ppf_b', 'claude-b')]),
    )
    mount()
    const claude = await screen.findByTestId('tool-claude')
    await waitFor(() =>
      expect(
        within(claude)
          .getAllByTestId(/^profile-/)
          .map((row) => row.getAttribute('data-testid')),
      ).toEqual(['profile-default', 'profile-claude', 'profile-claude-b']),
    )
    const names = within(claude)
      .getAllByTestId(/^profile-/)
      .map((row) => within(row).getAllByRole('button')[0].textContent)
    expect(names[0]).toMatch(/^Default sign-in/)
    expect(new Set(names).size).toBe(3)
    expect(names[1]).toMatch(/^claude/)
    expect(names[1]).not.toMatch(/Default/)
  })

  it('says in one quiet line when the profiles could not be read, with Retry', async () => {
    const read = vi
      .spyOn(agentOpsApi, 'listAccounts')
      .mockRejectedValueOnce(new ApiError(500, 'internal', 'boom'))
    mount()
    const note = await screen.findByText('The profiles could not be read.')
    expect(note.closest('[role="status"]')).not.toBeNull()
    expect(screen.getAllByText('The profiles could not be read.')).toHaveLength(
      1,
    )
    read.mockResolvedValue(page([account('ppf_b', 'claude-b')]))
    // Your accounts reads the same list and says its own failure: Retry is the line's.
    await userEvent.click(
      within(note.closest('[role="status"]') as HTMLElement).getByRole(
        'button',
        {
          name: 'Retry',
        },
      ),
    )
    expect(await screen.findByTestId('profile-claude-b')).toBeInTheDocument()
    expect(screen.queryByText('The profiles could not be read.')).toBeNull()
  })

  it('says when there are more profiles than the page could read', async () => {
    const read = vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [account('ppf_b', 'claude-b')],
      has_more: true,
      cursor: 'next',
    })
    mount()
    expect(
      await screen.findByText('Some profiles are not shown.'),
    ).toBeInTheDocument()
    // It stops at a bound instead of reading for ever.
    expect(read.mock.calls.length).toBeLessThanOrEqual(25)
  })

  it('lists active and switched-off profiles, never a removed one', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_b', 'claude-b'),
        account('ppf_d', 'claude-d', { state: 'disabled' }),
        account('ppf_r', 'claude-r', { state: 'retired' }),
      ]),
    )
    mount()
    expect(await screen.findByTestId('profile-claude-b')).toBeInTheDocument()
    // A switched-off profile stays on the page, so it can be switched back on.
    const off = await screen.findByTestId('profile-claude-d')
    expect(
      within(off).getByRole('switch', {
        name: 'Use claude-d for new sessions',
      }),
    ).not.toBeChecked()
    expect(screen.queryByTestId('profile-claude-r')).toBeNull()
  })

  it('puts the arrow last in a row, after the state and the Sign in button', async () => {
    mount()
    const row = await screen.findByTestId('profile-claude-b')
    await within(row).findByRole('button', { name: /^Sign in/ })
    expect(row.lastElementChild).toHaveAttribute('data-slot', 'row-arrow')
    expect(
      within(row)
        .getAllByRole('button')
        .map((b) => b.textContent),
    ).toEqual([
      expect.stringMatching(/^claude-b/),
      expect.stringMatching(/^Sign in/),
    ])
  })

  it('puts a tool that is not installed on one line with an Install menu, and plans its install', async () => {
    mount()
    expect(await screen.findByTestId('not-installed')).toHaveTextContent(
      'Not installed: Grok Build',
    )
    expect(screen.queryByTestId('tool-grok')).toBeNull()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: /^Install/ }))
    await user.click(
      await screen.findByRole('menuitem', { name: 'Install Grok Build' }),
    )
    await waitFor(() =>
      expect(api.plan.mock.calls[0]).toEqual(['grok', 'stable']),
    )
    expect(
      await screen.findByRole('button', { name: 'Install approved version' }),
    ).toBeInTheDocument()
  })

  // On a WSL2 host: an own account whose tool is not installed said "Not installed" and
  // a command, and the install was the small menu at the top. Its row installs it now.
  it('installs a tool from the row of an account that says it is not installed', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_g', 'grok-mine', { driver: 'grok', owner_id: 'root' }),
      ]),
    )
    ownSignIn.status.mockResolvedValue({
      driver: 'grok',
      installed: false,
      signed_in: false,
    })
    const user = userEvent.setup()
    mount()
    const mine = await screen.findByRole('region', { name: 'Your accounts' })
    expect(
      await within(mine).findByText('olivares tool install grok'),
    ).toBeInTheDocument()
    await user.click(
      within(mine).getByRole('button', { name: 'Install Grok Build' }),
    )
    await waitFor(() =>
      expect(api.plan.mock.calls[0]).toEqual(['grok', 'stable']),
    )
    expect(
      await screen.findByRole('button', { name: 'Install approved version' }),
    ).toBeInTheDocument()
  })

  it('updates Your accounts from Not installed to Sign in when an install finishes', async () => {
    let installed = false
    api.inventory.mockImplementation(() =>
      Promise.resolve({
        drivers: ['claude', 'codex'],
        inventory: {
          installed: installed
            ? [
                {
                  driver: 'codex',
                  version: '0.174.0',
                  state: 'installed',
                  executable: '/tools/codex/codex',
                },
              ]
            : [],
          leftovers: [],
        },
        read_only: false,
        jobs: [],
      }),
    )
    api.plan.mockResolvedValue({
      driver: 'codex',
      version: '0.174.0',
      digest: 'd-codex',
      verification: 'github-release-sha256',
      executable: '/tools/codex/codex',
    })
    api.install.mockImplementation(() => {
      installed = true
      return Promise.resolve({
        id: 'job-codex',
        state: 'succeeded',
        driver: 'codex',
        version: '0.174.0',
        progress: 'done',
      })
    })
    api.job.mockResolvedValue({
      id: 'job-codex',
      state: 'succeeded',
      driver: 'codex',
      version: '0.174.0',
      progress: 'done',
    })
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([account('ppf_cx', 'codex', { driver: 'codex', owner_id: 'root' })]),
    )
    ownSignIn.status.mockImplementation(() =>
      Promise.resolve({
        driver: 'codex',
        installed,
        signed_in: false,
      }),
    )
    const user = userEvent.setup()
    const qc = createTestQueryClient()
    qc.setDefaultOptions({
      queries: { retry: false, gcTime: 0, staleTime: 30_000 },
    })
    mount(qc)
    const mine = await screen.findByRole('region', { name: 'Your accounts' })
    expect(await within(mine).findByText('Not installed')).toBeInTheDocument()
    await user.click(
      within(mine).getByRole('button', { name: 'Install Codex' }),
    )
    await user.click(
      await screen.findByRole('button', { name: 'Install approved version' }),
    )
    expect(await screen.findByText(/Installation complete/)).toBeInTheDocument()
    expect(
      await within(mine).findByRole('button', {
        name: 'Sign in with ChatGPT',
      }),
    ).toBeInTheDocument()
    expect(within(mine).queryByText('Not installed')).toBeNull()
  })

  it('refreshes Your accounts sign-in status when Refresh is clicked', async () => {
    let installed = false
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([account('ppf_cx', 'codex', { driver: 'codex', owner_id: 'root' })]),
    )
    ownSignIn.status.mockImplementation(() =>
      Promise.resolve({
        driver: 'codex',
        installed,
        signed_in: false,
      }),
    )
    const user = userEvent.setup()
    const qc = createTestQueryClient()
    qc.setDefaultOptions({
      queries: { retry: false, gcTime: 0, staleTime: 30_000 },
    })
    mount(qc)
    const mine = await screen.findByRole('region', { name: 'Your accounts' })
    expect(await within(mine).findByText('Not installed')).toBeInTheDocument()
    installed = true
    await user.click(screen.getByRole('button', { name: 'Refresh' }))
    expect(
      await within(mine).findByRole('button', {
        name: 'Sign in with ChatGPT',
      }),
    ).toBeInTheDocument()
    expect(within(mine).queryByText('Not installed')).toBeNull()
  })

  it('offers the install on the row to the deployment administrator alone', async () => {
    auth.isSuperadmin = false
    auth.can = (permission) => permission !== 'sessions:account:write'
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_g', 'grok-mine', { driver: 'grok', owner_id: 'root' }),
      ]),
    )
    ownSignIn.status.mockResolvedValue({
      driver: 'grok',
      installed: false,
      signed_in: false,
    })
    try {
      mount()
      const mine = await screen.findByRole('region', { name: 'Your accounts' })
      expect(
        await within(mine).findByText('olivares tool install grok'),
      ).toBeInTheDocument()
      expect(
        within(mine).queryByRole('button', { name: 'Install Grok Build' }),
      ).toBeNull()
      expect(api.plan).not.toHaveBeenCalled()
    } finally {
      auth.isSuperadmin = true
    }
  })

  it('keeps paths, the probe command and the install log out of the page', async () => {
    api.job.mockResolvedValue({
      id: 'job1',
      state: 'succeeded',
      driver: 'claude',
      version: '2.1.295',
      progress: 'fetched 162956804 bytes sha256 4f57',
    })
    api.inventory.mockResolvedValue({
      drivers: ['claude'],
      inventory: { installed: [], leftovers: [] },
      read_only: false,
      jobs: [{ id: 'job1' }],
    })
    mount()
    await screen.findByTestId('tool-claude')
    expect(await screen.findByText(/Installation complete/)).toBeInTheDocument()
    expect(screen.queryByText('/home/op/.claude')).toBeNull()
    expect(screen.queryByText(/claude --version/)).toBeNull()
    expect(screen.queryByText(/fetched 162956804/)).toBeNull()
    const user = userEvent.setup()
    await user.click(
      screen.getByRole('button', { name: 'Options for Claude Code' }),
    )
    await user.click(
      await screen.findByRole('menuitem', { name: 'Install details' }),
    )
    const sheet = await screen.findByRole('dialog', {
      name: /Claude Code/,
    })
    expect(within(sheet).getByText('/home/op/.claude')).toBeInTheDocument()
    expect(within(sheet).getByText(/fetched 162956804/)).toBeInTheDocument()
    expect(
      within(sheet).getByRole('textbox', { name: 'Version for Claude Code' }),
    ).toBeInTheDocument()
  })

  //: the accounts, their profiles and bindings are on Tools itself, so the tool menu
  // no longer sends a person to another page for them.
  it('offers Update and Install details from the tool menu, and no page elsewhere for its profiles', async () => {
    api.plan.mockResolvedValue({
      driver: 'claude',
      version: '2.1.300',
      digest: 'd2',
      verification: 'openpgp',
      executable: '/tools/claude/claude',
    })
    mount()
    await screen.findByTestId('tool-claude')
    const user = userEvent.setup()
    await user.click(
      screen.getByRole('button', { name: 'Options for Claude Code' }),
    )
    expect(
      await screen.findByRole('menuitem', { name: 'Install details' }),
    ).toBeInTheDocument()
    expect(screen.getAllByRole('menuitem').map((m) => m.textContent)).toEqual([
      'Update',
      'Install details',
    ])
    await user.click(screen.getByRole('menuitem', { name: 'Update' }))
    await waitFor(() =>
      expect(api.plan.mock.calls[0]).toEqual(['claude', 'latest']),
    )
  })

  it('names no tool of its own: a tool the engine lists is a box, with its profiles', async () => {
    api.inventory.mockResolvedValue({
      drivers: ['acme-agent'],
      inventory: { installed: [], leftovers: [] },
      read_only: false,
      jobs: [],
    })
    api.providers.mockResolvedValue({ providers: [snap('acme-agent')] })
    signIn.status.mockRejectedValue(
      new ApiError(
        400,
        'bad_request',
        'Choose claude, codex, grok or opencode.',
      ),
    )
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_g', 'acme-agent', {
          driver: 'acme-agent',
          auth_source: 'managed_injection',
          provider_record_ref: 'prv_1',
        }),
      ]),
    )
    mount()
    const box = await screen.findByTestId('tool-acme-agent')
    expect(
      within(box).getByRole('heading', { name: 'acme-agent' }),
    ).toBeInTheDocument()
    // A tool with no login of its own gets no default-login row: one row, the profile.
    await waitFor(() =>
      expect(within(box).getAllByTestId('profile-acme-agent')).toHaveLength(1),
    )
    expect(
      await within(box).findByText('API key · Local stub · sk-…7f2a'),
    ).toBeInTheDocument()
  })
})

describe('AI tools: a profile row', () => {
  it('is called by its display name with its accent dot, and keeps the account name beside the sign-in', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_b', 'claude-b', {
          display_name: 'Research',
          accent: 'purple',
        }),
        account('ppf_c', 'claude-c'),
      ]),
    )
    mount()
    const claude = await screen.findByTestId('tool-claude')
    const row = await within(claude).findByTestId('profile-claude-b')
    expect(
      within(row).getByText('Research', { ignore: '.sr-only' }),
    ).toBeInTheDocument()
    expect(row.querySelector('[data-provider-accent="purple"]')).not.toBeNull()
    expect(row).toHaveTextContent('claude-b')
    // A profile with neither is the row it always was.
    const plain = within(claude).getByTestId('profile-claude-c')
    expect(within(plain).getByText('claude-c')).toBeInTheDocument()
    expect(plain.querySelector('[data-provider-accent]')).toBeNull()
  })

  it('opens the profile sheet from the arrow, with its reference under Details', async () => {
    mount()
    const row = await screen.findByTestId('profile-claude-b')
    const user = userEvent.setup()
    await user.click(within(row).getByRole('button', { name: /^claude-b/ }))
    const sheet = await screen.findByRole('dialog', { name: 'claude-b' })
    expect(within(sheet).getByText('Claude Code')).toBeInTheDocument()
    await user.click(within(sheet).getByText('Details'))
    expect(within(sheet).getByText('ppf_b')).toBeInTheDocument()
  })

  // A person's own account answers its owner on its own routes; the operator's route
  // refuses it (409 account_owned), which read as "not readable" on the person's own row.
  it("reads the person's own account on its owner's route", async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([account('ppf_m', 'claude-mine', { owner_id: 'root' })]),
    )
    ownSignIn.status.mockResolvedValue({
      driver: 'claude',
      installed: true,
      signed_in: true,
    })
    mount()
    const row = await screen.findByTestId('profile-claude-mine')
    await waitFor(() => expect(row).toHaveTextContent('Account · signed in'))
    expect(ownSignIn.status).toHaveBeenCalled()
    expect(
      signIn.status.mock.calls.some((call) => call.includes('ppf_m')),
    ).toBe(false)
  })

  // The address the tool's login answers becomes a link only when it is a web address.
  it('offers no sign-in link for an address that is not a web address', async () => {
    const flow = {
      id: 'si1',
      driver: 'claude',
      account_ref: 'ppf_b',
      state: 'needs_code',
      url: 'javascript:alert(1)',
    }
    signIn.start.mockResolvedValue(flow)
    signIn.get.mockResolvedValue(flow)
    mount()
    const row = await screen.findByTestId('profile-claude-b')
    const user = userEvent.setup()
    await user.click(
      await within(row).findByRole('button', { name: /^Sign in/ }),
    )
    const dialog = await screen.findByRole('dialog', { name: /^Sign in to/ })
    await waitFor(() => expect(signIn.start).toHaveBeenCalledTimes(1))
    // The flow is drawn: its code field is there, its link is not.
    await within(dialog).findByLabelText(/^Code from the sign-in page/)
    expect(
      within(dialog).queryByRole('link', { name: 'Open the sign-in page' }),
    ).not.toBeInTheDocument()
  })

  it("starts the tool's own sign-in in the profile's home from the Sign in button", async () => {
    signIn.start.mockResolvedValue({
      id: 'si1',
      driver: 'claude',
      account_ref: 'ppf_b',
      state: 'needs_code',
      url: 'https://claude.ai/oauth/authorize?x=1',
    })
    signIn.get.mockResolvedValue({
      id: 'si1',
      driver: 'claude',
      account_ref: 'ppf_b',
      state: 'needs_code',
      url: 'https://claude.ai/oauth/authorize?x=1',
    })
    mount()
    const row = await screen.findByTestId('profile-claude-b')
    const user = userEvent.setup()
    await user.click(
      await within(row).findByRole('button', { name: /^Sign in/ }),
    )
    const dialog = await screen.findByRole('dialog', {
      name: /Sign in to Claude Code as claude-b/,
    })
    await waitFor(() => expect(signIn.start).toHaveBeenCalledTimes(1))
    expect(signIn.start.mock.calls[0].slice(0, 3)).toEqual([
      'claude',
      't1',
      'ppf_b',
    ])
    expect(
      await within(dialog).findByRole('link', {
        name: 'Open the sign-in page',
      }),
    ).toHaveAttribute('href', 'https://claude.ai/oauth/authorize?x=1')
  })
})

describe('AI tools: the profile row', () => {
  const week = (utilization: number) => ({
    window: 'seven_day',
    label: 'Weekly',
    utilization,
    observed_at: '2026-10-29T10:00:00Z',
  })

  it('names the switch by what it decides, whether it is on or off', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_e', 'claude-e'),
        account('ppf_d', 'claude-d', { state: 'disabled' }),
      ]),
    )
    mount()
    expect(
      await within(await screen.findByTestId('profile-claude-e')).findByRole(
        'switch',
        { name: 'Use claude-e for new sessions' },
      ),
    ).toBeChecked()
    expect(
      within(screen.getByTestId('profile-claude-d')).getByRole('switch', {
        name: 'Use claude-d for new sessions',
      }),
    ).not.toBeChecked()
  })

  it('draws no money on a profile where Usage does not open', async () => {
    // No read gives a key profile's spend: a row that runs on a key shows its key and
    // state, never an amount.
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_c', 'claude-c', {
          auth_source: 'managed_injection',
          provider_record_ref: 'prv_1',
          usage: [week(12)],
        }),
      ]),
    )
    mount()
    const row = await screen.findByTestId('profile-claude-c')
    await within(row).findByText('API key · Local stub · sk-…7f2a')
    expect(row.textContent).not.toMatch(/[$€£¥]|USD|today/i)
  })

  const keyed = () =>
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_c', 'claude-c', {
          auth_source: 'managed_injection',
          provider_record_ref: 'prv_1',
        }),
        account('ppf_d', 'claude-d', {
          auth_source: 'managed_injection',
          provider_record_ref: 'prv_1',
        }),
      ]),
    )
  const total = (over: Record<string, unknown>) => ({
    runs: 1,
    input_tokens: null,
    output_tokens: null,
    runs_without_tokens: 1,
    runs_without_cost: 0,
    ...over,
  })

  it('tells a key profile what it spent in 30 days, from one read for the tenant, where Usage opens', async () => {
    usagePath.value = '/usage'
    keyed()
    const read = observeUsageRequest().mockResolvedValue({
      group_by: 'account',
      scope: 'all',
      items: [total({ key: 'ppf_c', runs: 4, cost_micro_usd: 4_200_000 })],
    })
    mount()
    const c = await screen.findByTestId('profile-claude-c')
    if (!HOLDS_EDITION_FOLDERS) {
      expect(c.textContent).not.toMatch(/[$€£¥]|30 days/)
      expect(read).not.toHaveBeenCalled()
      return
    }
    expect(await within(c).findByText('$4.20 in 30 days')).toBeInTheDocument()
    // A profile with no run in the window had no sessions: not $0.00.
    const d = screen.getByTestId('profile-claude-d')
    expect(within(d).getByText('No sessions in 30 days')).toBeInTheDocument()
    expect(read).toHaveBeenCalledTimes(1)
    expect(read).toHaveBeenCalledWith(
      {
        group_by: 'account',
        since: expect.stringMatching(/^\d{4}-\d\d-\d\dT00:00:00Z$/),
      },
      expect.objectContaining({ tenant: 't1' }),
    )
  })

  it('shows no amount, and reads no usage, where Usage does not open', async () => {
    keyed()
    const read = observeUsageRequest().mockResolvedValue({
      group_by: 'account',
      items: [total({ key: 'ppf_c', runs: 4, cost_micro_usd: 4_200_000 })],
    })
    mount()
    const row = await screen.findByTestId('profile-claude-c')
    await within(row).findByText('API key · Local stub · sk-…7f2a')
    expect(read).not.toHaveBeenCalled()
    expect(row.textContent).not.toMatch(/[$€£¥]|30 days/)
  })

  it('shows no amount for a person the engine gives no cost to', async () => {
    usagePath.value = '/usage'
    keyed()
    const read = observeUsageRequest().mockResolvedValue({
      group_by: 'account',
      items: [total({ key: 'ppf_c', runs: 4 })],
    })
    mount()
    const row = await screen.findByTestId('profile-claude-c')
    if (!HOLDS_EDITION_FOLDERS) {
      expect(row.textContent).not.toMatch(/[$€£¥]|30 days/)
      expect(read).not.toHaveBeenCalled()
      return
    }
    await waitFor(() => expect(read).toHaveBeenCalled())
    await within(row).findByText('API key · Local stub · sk-…7f2a')
    expect(row.textContent).not.toMatch(/[$€£¥]|30 days/)
  })

  it('says it is the person’s own sessions when the engine totaled only those, below Business', async () => {
    usagePath.value = '/usage'
    keyed()
    const read = observeUsageRequest().mockResolvedValue({
      group_by: 'account',
      scope: 'own',
      items: [total({ key: 'ppf_c', runs: 4, cost_micro_usd: 4_200_000 })],
    })
    mount()
    const c = await screen.findByTestId('profile-claude-c')
    if (!HOLDS_EDITION_FOLDERS) {
      expect(c.textContent).not.toMatch(/[$€£¥]|30 days/)
      expect(read).not.toHaveBeenCalled()
      return
    }
    expect(
      await within(c).findByText('Your sessions: $4.20 in 30 days'),
    ).toBeInTheDocument()
    // A profile others ran is not «unused»: they ran no sessions with it.
    const d = screen.getByTestId('profile-claude-d')
    expect(
      within(d).getByText('You ran no sessions in 30 days'),
    ).toBeInTheDocument()
    expect(screen.queryByText('No sessions in 30 days')).toBeNull()
  })

  it.each(['pending', 'community'] as const)(
    'withholds spend and sends no usage read with a %s licence',
    async (edition) => {
      usagePath.value = '/usage'
      keyed()
      const read = observeUsageRequest().mockResolvedValue({
        group_by: 'account',
        items: [total({ key: 'ppf_c', runs: 4 })],
      })
      mount(createTestQueryClient(), edition)
      const row = await screen.findByTestId('profile-claude-c')
      expect(row.textContent).not.toMatch(/[$€£¥]|30 days/)
      expect(read).not.toHaveBeenCalled()
    },
  )

  it('takes a read that names no scope as the person’s own, never as everyone’s', async () => {
    usagePath.value = '/usage'
    keyed()
    const read = observeUsageRequest().mockResolvedValue({
      group_by: 'account',
      items: [],
    })
    mount()
    const d = await screen.findByTestId('profile-claude-d')
    if (!HOLDS_EDITION_FOLDERS) {
      expect(d.textContent).not.toMatch(/[$€£¥]|30 days/)
      expect(read).not.toHaveBeenCalled()
      return
    }
    expect(
      await within(d).findByText('You ran no sessions in 30 days'),
    ).toBeInTheDocument()
    expect(screen.queryByText('No sessions in 30 days')).toBeNull()
  })

  it('offers Sign in on a signed-out profile row, in words and amber', async () => {
    mount()
    const row = await screen.findByTestId('profile-claude-b')
    // The state is a word with its dot, in the warning tone, never colour alone.
    const chip = await within(row).findByText('Signed out')
    const state = chip.closest('[data-slot="status-chip"]')!
    expect(state.querySelector('[data-slot="status-dot"]')).toHaveClass(
      'bg-warn',
    )
    // The way back is a quiet button beside the word, not a second filled one.
    const button = within(row).getByRole('button', {
      name: /^Sign in\s*claude-b$/,
    })
    expect(button).toHaveClass('bg-transparent')
    expect(
      chip.compareDocumentPosition(button) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
    // A signed-in profile says neither.
    const ready = within(screen.getByTestId('tool-claude')).getByTestId(
      'profile-default',
    )
    expect(within(ready).queryByText('Signed out')).toBeNull()
  })

  it('says Expired for a profile signed in here before whose tool now says signed out, and when it last was', async () => {
    // The time comes with the sign-in status read (the Community path), not the account DTO.
    signIn.status.mockImplementation(
      (driver: string, _tenant: unknown, _signal: unknown, ref?: string) =>
        Promise.resolve({
          driver,
          installed: true,
          signed_in: ref === 'ppf_e',
          ...(ref === 'ppf_b' || ref === 'ppf_e'
            ? { last_signed_in_at: '2026-10-20T12:00:00Z' }
            : {}),
        }),
    )
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account('ppf_b', 'claude-b'),
        account('ppf_e', 'claude-e'),
        account('ppf_f', 'claude-f'),
      ]),
    )
    mount()
    const row = await screen.findByTestId('profile-claude-b')
    const chip = await within(row).findByText('Expired')
    expect(
      chip
        .closest('[data-slot="status-chip"]')!
        .querySelector('[data-slot="status-dot"]'),
    ).toHaveClass('bg-warn')
    expect(
      within(row).getByText(
        'Account · signed out; last signed in Oct 20, 2026',
      ),
    ).toBeInTheDocument()
    expect(within(row).queryByText('Signed out')).toBeNull()
    expect(
      within(row).getByRole('button', { name: /^Sign in\s*claude-b$/ }),
    ).toBeInTheDocument()
    // The same account still signed in is not expired, whatever its sign-in time.
    const live = await screen.findByTestId('profile-claude-e')
    await within(live).findByText('Ready')
    expect(within(live).queryByText('Expired')).toBeNull()
    // Signed out with no recorded sign-in says only that.
    const never = await screen.findByTestId('profile-claude-f')
    expect(await within(never).findByText('Signed out')).toBeInTheDocument()
    expect(within(never).queryByText('Expired')).toBeNull()
  })

  it('titles the sign-in dialog with the tool and the profile it signs in', async () => {
    signIn.start.mockResolvedValue({
      id: 'si1',
      driver: 'claude',
      account_ref: 'ppf_b',
      state: 'needs_code',
      url: 'https://claude.ai/oauth/authorize?x=1',
    })
    signIn.get.mockResolvedValue({
      id: 'si1',
      driver: 'claude',
      account_ref: 'ppf_b',
      state: 'needs_code',
      url: 'https://claude.ai/oauth/authorize?x=1',
    })
    mount()
    const row = await screen.findByTestId('profile-claude-b')
    await userEvent
      .setup()
      .click(await within(row).findByRole('button', { name: /^Sign in/ }))
    expect(
      await screen.findByRole('dialog', {
        name: 'Sign in to Claude Code as claude-b',
      }),
    ).toBeInTheDocument()
  })
})

/** Observe the usage read at the HTTP boundary in either build, including its absence. */
function observeUsageRequest() {
  const usage =
    vi.fn<
      (
        query: RequestOptions['query'],
        options: RequestOptions,
      ) => Promise<RunUsageDTO>
    >()
  const get = http.get
  const transport = vi
    .spyOn(http, 'get')
    .mockImplementation(
      <T,>(path: string, options?: Omit<RequestOptions, 'method' | 'body'>) => {
        if (path !== '/v1/m/sessions/usage') return get<T>(path, options)
        const { query, ...request } = options ?? {}
        return usage(query, request) as Promise<T>
      },
    )
  onTestFinished(() => {
    transport.mockRestore()
  })
  return usage
}
