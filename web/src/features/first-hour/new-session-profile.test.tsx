// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A tool with several profiles: the New session dialog offers a profile select, defaulting
// to the profile used most recently that is ready, else the first ready one. A tool with
// one profile hides the select and still carries a named account's reference.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from '@/lib/i18n'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/features/agentops/launch-identity', () => ({
  LaunchPreflight: () => <p>Launch policy fixture</p>,
}))

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: () => true,
    isSuperadmin: true,
    activeTenant: 'tnt-a',
    principal: { user_id: 'u1', aal: 1 },
  }),
}))
const navigate = vi.hoisted(() => vi.fn())
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => navigate,
  useRouterState: () => '',
  useRouter: () => undefined,
}))
const launch = vi.hoisted(() => ({ launchSession: vi.fn() }))
vi.mock('@/features/agentops/session-launch', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  launchSession: launch.launchSession,
}))
const signedIn = vi.hoisted(() => ({
  refs: new Set<string>(),
  default: true,
  /** The person's own accounts, as their own routes answer them. */
  own: new Map<string, boolean>(),
  operatorAsked: [] as string[],
}))
vi.mock('./api', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  signInApi: {
    status: (driver: string, _t: unknown, _s: unknown, ref?: string) => {
      if (ref) signedIn.operatorAsked.push(ref)
      return Promise.resolve({
        driver,
        installed: true,
        signed_in: ref ? signedIn.refs.has(ref) : signedIn.default,
      })
    },
  },
  ownSignInApi: (ref: string) => ({
    status: (driver: string) =>
      Promise.resolve({
        driver,
        installed: true,
        signed_in: signedIn.own.get(ref) ?? false,
        ...(signedIn.own.get(ref)
          ? {}
          : {
              last_signed_in_at: '2026-11-21T14:00:00Z',
              ended_reason: 'credential_refused',
            }),
      }),
  }),
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import type {
  ProviderAccountDTO,
  ProviderProfileDTO,
  RunDTO,
} from '@/lib/api/sessions/types'
import { providersApi } from '@/features/providers/api'
import type { ProviderRecordDTO } from '@/features/providers/types'
import { toast } from '@/components/ui/toaster'
import { useTenantStore } from '@/stores/tenant'
import { NewSessionDialog, StartSessionForm, WorkStart } from './first-hour'
import { firstHourKeys } from './api'
import { readinessOf, chooseTool } from './readiness.fixture'
import { useClientSettings } from '@/features/settings/preferences'
import { SessionDefaultsSettings } from '@/features/settings/session-defaults-settings'

function wrap(
  ui: ReactNode,
  qc = new QueryClient({ defaultOptions: { queries: { retry: false } } }),
) {
  return {
    ...render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>),
    qc,
  }
}

const account = (
  ref: string,
  name: string,
  driver = 'claude',
): ProviderAccountDTO => ({
  account_ref: ref,
  name,
  driver,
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
})

const profile = (ref: string, accountName?: string): ProviderProfileDTO => ({
  profile_ref: ref,
  driver: 'claude',
  environment_ref: 'xenv_1',
  state: 'active',
  local_environment: true,
  operable: true,
  auth_source: 'provider_account_home',
  ...(accountName ? { account_name: accountName } : {}),
})

const run = (ref: string, profile: string, driver = 'claude') =>
  ({
    run_ref: ref,
    state: 'completed',
    provider_profile_ref: profile,
    provider_driver: driver,
  }) as unknown as RunDTO

beforeEach(() => {
  useClientSettings.getState().restore()
  vi.restoreAllMocks()
  vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue({
    items: [
      {
        workspace_ref: 'ws_fixture',
        mount_mode: 'rw',
        max_read_bytes: 1048576,
        dlp_mode: 'off',
        root_path: '/srv/work/project',
        state: 'active',
      },
    ],
    has_more: false,
  })
  launch.launchSession.mockReset()
  launch.launchSession.mockResolvedValue({ run_ref: 'run_1' })
  signedIn.refs = new Set(['ppf_b', 'ppf_c'])
  signedIn.default = true
  signedIn.own = new Map()
  signedIn.operatorAsked = []
  useTenantStore.setState({ activeTenant: 'tnt-a' })
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
    readinessOf({ claude: 'own_login', codex: 'own_login' }),
  )
  vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
    items: [account('ppf_b', 'claude-b'), account('ppf_c', 'claude-c')],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
    items: [],
    has_more: false,
  })
})

const profileSelect = () => screen.findByRole('combobox', { name: 'Account' })

describe('the profile in the New session dialog', () => {
  it('falls back from a saved tool whose named account is signed out', async () => {
    vi.mocked(agentOpsApi.toolsReadiness).mockResolvedValue(
      readinessOf({ claude: 'own_login' }),
    )
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [account('ppf_z', 'codex-z', 'codex')],
      has_more: false,
    })
    useClientSettings.setState({
      sessionDefaults: {
        tool: 'codex',
        account: 'ppf_z',
        model: '',
        effort: '',
        folder: '',
      },
    })
    wrap(<StartSessionForm />)
    await waitFor(() =>
      expect(screen.getByRole('radio', { name: 'Claude Code' })).toBeChecked(),
    )
    expect(
      screen.getByText(/saved default.*no longer available/i),
    ).toBeVisible()
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Start' })).toBeEnabled(),
    )
  })
  it('saves session defaults from Settings and resets each choice', async () => {
    const user = userEvent.setup()
    wrap(<SessionDefaultsSettings />)
    const tool = await screen.findByRole('combobox', { name: 'Default tool' })
    await user.click(tool)
    await user.click(await screen.findByRole('option', { name: 'Codex' }))
    expect(useClientSettings.getState().sessionDefaults.tool).toBe('codex')
    await user.click(
      screen.getByRole('button', { name: 'Changed · reset: Default tool' }),
    )
    expect(useClientSettings.getState().sessionDefaults.tool).toBe('')
  })
  it('starts with the saved account instead of the recent account', async () => {
    useClientSettings.setState({
      sessionDefaults: {
        tool: 'claude',
        account: 'ppf_c',
        model: '',
        effort: '',
        folder: '',
      },
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [run('recent', 'ppf_b')],
      has_more: false,
    })
    wrap(<NewSessionDialog open onOpenChange={vi.fn()} />)
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Start session' }),
      ).toBeEnabled(),
    )
    const start = screen.getByRole('button', { name: 'Start session' })
    await userEvent.setup().click(start)
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalled())
    expect(launch.launchSession.mock.calls[0][0].quick.profileRef).toBe('ppf_c')
  })
  it('explains an unavailable saved account and uses the first ready choice', async () => {
    useClientSettings.setState({
      sessionDefaults: {
        tool: 'claude',
        account: 'removed',
        model: '',
        effort: '',
        folder: '',
      },
    })
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [run('recent', 'ppf_c')],
      has_more: false,
    })
    wrap(<NewSessionDialog open onOpenChange={vi.fn()} />)
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Start session' }),
      ).toBeEnabled(),
    )
    expect(
      screen.getByText(/saved default.*no longer available/i),
    ).toBeVisible()
    const start = screen.getByRole('button', { name: 'Start session' })
    await userEvent.setup().click(start)
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalled())
    expect(
      launch.launchSession.mock.calls[0][0].quick.profileRef,
    ).toBeUndefined()
  })
  it('hides speed capabilities for a named provider-bound account', async () => {
    const user = userEvent.setup()
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [
        {
          ...account('ppf_b', 'claude-b'),
          auth_source: 'managed_injection',
          provider_record_ref: 'prv_bound',
        },
      ],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'profileModels').mockResolvedValue({
      profile_ref: 'ppf_b',
      driver: 'claude',
      state: 'fresh',
      default_model: 'claude-opus-5-5',
      free_text: true,
      checked_at: '',
      refresh_interval_seconds: 120,
      models: [{ id: 'claude-opus-5-5', supports_fast_mode: true }],
    })
    wrap(<StartSessionForm />)
    await user.click(await profileSelect())
    await user.click(screen.getByRole('option', { name: 'claude-b' }))
    await waitFor(() => expect(agentOpsApi.profileModels).toHaveBeenCalled())
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Model' })).toHaveTextContent(
        'Claude Opus 5.5',
      ),
    )
    expect(screen.queryByLabelText('Fast mode')).toBeNull()
  })
  it('shows nothing new for a tool with one profile', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [account('ppf_x', 'codex-b', 'codex')],
      has_more: false,
    })
    wrap(<StartSessionForm />)
    await screen.findByRole('radiogroup', { name: 'Tool' })
    // Claude Code has only its default login: no select. (The one account is Codex's.)
    await waitFor(() => expect(agentOpsApi.listAccounts).toHaveBeenCalled())
    expect(screen.queryByRole('combobox', { name: 'Account' })).toBeNull()
  })

  it('offers the profiles of the chosen tool and starts on the first ready one when none ran yet', async () => {
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    const select = await profileSelect()
    // The default login is the first profile of the tool, and is not named after it.
    expect(select).toHaveTextContent('Default sign-in')
    await user.click(select)
    expect(
      (await screen.findAllByRole('option')).map((o) => o.textContent),
    ).toEqual(['Default sign-in', 'claude-b', 'claude-c'])
    await user.keyboard('{Escape}')
    await user.click(screen.getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    // The default login is picked by the engine's own rule: no profile named.
    expect(launch.launchSession.mock.calls[0][0].quick).not.toHaveProperty(
      'profileRef',
    )
  })

  it('offers each account by its display name, with its accent dot, in the list and in the select', async () => {
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [
        account('ppf_b', 'claude-b'),
        {
          ...account('ppf_c', 'claude-c'),
          display_name: 'Research',
          accent: 'teal',
        },
      ],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    const select = await profileSelect()
    await user.click(select)
    const options = await screen.findAllByRole('option')
    expect(options.map((o) => o.textContent)).toEqual([
      'Default sign-in',
      'claude-b',
      'Research',
    ])
    expect(
      options[2].querySelector('[data-provider-accent="teal"]'),
    ).not.toBeNull()
    expect(options[1].querySelector('[data-provider-accent]')).toBeNull()
    await user.click(options[2])
    await waitFor(() => expect(select).toHaveTextContent('Research'))
    expect(select.querySelector('[data-provider-accent="teal"]')).not.toBeNull()
  })

  it('tells accounts that share a display name apart by their account name', async () => {
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [
        { ...account('ppf_b', 'claude-b'), display_name: 'Work' },
        { ...account('ppf_c', 'claude-c'), display_name: 'Work' },
      ],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    await user.click(await profileSelect())
    expect(
      (await screen.findAllByRole('option')).map((o) => o.textContent),
    ).toEqual(['Default sign-in', 'Work · claude-b', 'Work · claude-c'])
  })

  it('does not let an account called like the default login pass for it', async () => {
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [
        { ...account('ppf_b', 'claude-b'), display_name: 'Default sign-in' },
        account('ppf_c', 'claude-c'),
      ],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    await user.click(await profileSelect())
    expect(
      (await screen.findAllByRole('option')).map((o) => o.textContent),
    ).toEqual(['Default sign-in', 'Default sign-in · claude-b', 'claude-c'])
  })

  it('defaults to the profile that ran most recently, and starts on it', async () => {
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [run('r2', 'ppf_c'), run('r1', 'ppf_b')],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    const select = await profileSelect()
    await waitFor(() => expect(select).toHaveTextContent('claude-c'))
    await user.click(screen.getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      driver: 'claude',
      profileRef: 'ppf_c',
    })
  })

  it('skips a profile that is not signed in, and says so in the list', async () => {
    signedIn.refs = new Set(['ppf_b'])
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [run('r2', 'ppf_c'), run('r1', 'ppf_b')],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    const select = await profileSelect()
    // claude-c ran last but is signed out: the most recent ready one is claude-b.
    await waitFor(() => expect(select).toHaveTextContent('claude-b'))
    await user.click(select)
    const option = await screen.findByRole('option', { name: /claude-c/ })
    expect(option).toHaveTextContent('Not signed in')
    expect(option).toHaveAttribute('aria-disabled', 'true')
  })

  // A person's own account whose sign-in the vendor revoked: read on its own routes, it is
  // not offered as ready, and the operator's routes (which refuse it) are never asked.
  it('does not offer an own account whose sign-in ended, read on its own routes', async () => {
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [
        account('ppf_b', 'claude-b'),
        { ...account('ppf_c', 'claude-c'), owner_id: 'u1' },
      ],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    await user.click(await profileSelect())
    const option = await screen.findByRole('option', { name: /claude-c/ })
    await waitFor(() => expect(option).toHaveTextContent('Not signed in'))
    expect(option).toHaveAttribute('aria-disabled', 'true')
    expect(signedIn.operatorAsked).not.toContain('ppf_c')
  })

  // The engine lists other people's sign-ins for an administrator, as metadata, and refuses a
  // session on them. The form offered one, and preselected it when it came first.
  it('does not offer the sign-in of another person to an administrator', async () => {
    signedIn.refs = new Set(['ppf_b'])
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [
        { ...account('ppf_liam', 'liam-claude'), owner_id: 'u_liam' },
        account('ppf_b', 'claude-b'),
        account('ppf_c', 'claude-c'),
      ],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    const select = await profileSelect()
    await user.click(select)
    const names = (await screen.findAllByRole('option')).map(
      (o) => o.textContent,
    )
    expect(names.some((n) => n?.includes('claude-b'))).toBe(true)
    expect(names.some((n) => n?.includes('liam-claude'))).toBe(false)
    expect(select).not.toHaveTextContent('liam-claude')
  })

  // An administrator's list of sessions holds other people's too. The newest one, on Liam's own
  // sign-in, was read as one on the default login, which then came before the account the
  // administrator used last.
  it('does not take the default login for the sign-in of another person who ran last', async () => {
    signedIn.refs = new Set(['ppf_b', 'ppf_c'])
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [
        { ...account('ppf_liam', 'liam-claude'), owner_id: 'u_liam' },
        account('ppf_b', 'claude-b'),
        account('ppf_c', 'claude-c'),
      ],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [run('r2', 'ppf_liam'), run('r1', 'ppf_c')],
      has_more: false,
    })
    wrap(<StartSessionForm />)
    const select = await profileSelect()
    await waitFor(() => expect(select).toHaveTextContent('claude-c'))
  })

  it('reads the profile names the engine gives: the unnamed profile is the default login', async () => {
    signedIn.refs = new Set(['ppf_x', 'ppf_b'])
    vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
      items: [
        profile('ppf_d'),
        profile('ppf_x', 'claude'),
        profile('ppf_b', 'claude-b'),
      ],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [
        { ...account('ppf_x', 'claude'), home_mode: 'adopted' },
        account('ppf_b', 'claude-b'),
      ],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    const select = await profileSelect()
    await user.click(select)
    expect(
      (await screen.findAllByRole('option')).map((o) => o.textContent),
    ).toEqual(['Default sign-in', 'claude', 'claude-b'])
  })

  it('ignores sessions that ran on a profile that has been removed', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [
        account('ppf_b', 'claude-b'),
        { ...account('ppf_c', 'claude-c'), state: 'retired' },
      ],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [run('r2', 'ppf_c'), run('r1', 'ppf_b')],
      has_more: false,
    })
    wrap(<StartSessionForm />)
    const select = await profileSelect()
    // claude-c ran last but is gone, and its sessions do not count for the default
    // login: the most recent ready profile is claude-b.
    await waitFor(() => expect(select).toHaveTextContent('claude-b'))
  })

  // With several sign-ins the advanced launch opened on "Select a profile";
  // it opens on the one this form shows.
  it('hands the advanced launch the sign-in the form shows', async () => {
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [run('r2', 'ppf_c'), run('r1', 'ppf_b')],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'profileModels').mockResolvedValue({
      profile_ref: 'ppf_c',
      driver: 'claude',
      state: 'fresh',
      default_model: '',
      free_text: true,
      checked_at: '2026-10-12T10:00:00Z',
      refresh_interval_seconds: 120,
      models: [],
    })
    const onAdvanced = vi.fn()
    const user = userEvent.setup()
    wrap(<StartSessionForm onAdvanced={onAdvanced} />)
    await waitFor(async () =>
      expect(await profileSelect()).toHaveTextContent('claude-c'),
    )
    await user.click(screen.getByRole('button', { name: 'More options' }))
    await user.click(
      await screen.findByRole('button', { name: 'Advanced launch options' }),
    )
    expect(onAdvanced).toHaveBeenCalledWith({
      driver: 'claude',
      profileRef: 'ppf_c',
      model: '',
      effort: '',
      // What the form shows goes with it: its words, folder and permission.
      message: '',
      workspaceRef: 'ws_fixture',
      permission: 'editsAndCommands',
    })
  })

  it('starts on a ready profile when the default login is not ready', async () => {
    signedIn.default = false
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({
        codex: 'own_login',
      }),
    )
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    // Codex is the only tool ready on its own, so the dialog opens on it.
    await chooseTool(user, 'Claude Code')
    const select = await profileSelect()
    await waitFor(() => expect(select).toHaveTextContent('claude-b'))
    const start = screen.getByRole('button', { name: 'Start' })
    await waitFor(() => expect(start).toBeEnabled())
    await user.click(start)
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      profileRef: 'ppf_b',
    })
  })

  it('hides the select again for a tool with one profile', async () => {
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    await profileSelect()
    await chooseTool(user, 'Codex')
    await waitFor(() =>
      expect(screen.queryByRole('combobox', { name: 'Account' })).toBeNull(),
    )
    expect(screen.getByRole('radio', { name: 'Codex' })).toBeChecked()
  })

  it('starts on the sole adopted account when only that account is signed in', async () => {
    signedIn.default = false
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ codex: 'own_login' }),
    )
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [{ ...account('ppf_b', 'claude-b'), home_mode: 'adopted' }],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    await chooseTool(user, 'Claude Code')
    const start = screen.getByRole('button', { name: 'Start' })
    await waitFor(() => expect(start).toBeEnabled())
    expect(screen.queryByRole('combobox', { name: 'Account' })).toBeNull()
    await user.click(start)
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      driver: 'claude',
      profileRef: 'ppf_b',
    })
  })

  it('refuses the sole signed-out account even when the default login is ready', async () => {
    signedIn.refs.clear()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [{ ...account('ppf_b', 'claude-b'), home_mode: 'adopted' }],
      has_more: false,
    })
    wrap(<StartSessionForm />)
    await screen.findByRole('radiogroup', { name: 'Tool' })
    await waitFor(() => expect(agentOpsApi.listAccounts).toHaveBeenCalled())
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Start' })).toBeDisabled(),
    )
    expect(launch.launchSession).not.toHaveBeenCalled()
  })

  it('disables Start when the selected account signs out while the default stays ready', async () => {
    const { qc } = wrap(<StartSessionForm />)
    const select = await profileSelect()
    await waitFor(() => expect(select).toHaveTextContent('Default sign-in'))
    expect(screen.getByRole('button', { name: 'Start' })).toBeEnabled()
    // Keep the user's explicit selection through the status refresh.
    const user = userEvent.setup()
    await user.click(select)
    await user.click(await screen.findByRole('option', { name: 'claude-b' }))
    await waitFor(() => expect(select).toHaveTextContent('claude-b'))
    signedIn.refs.delete('ppf_b')
    await qc.invalidateQueries({
      predicate: (q) => q.queryKey.includes('account-sign-in'),
    })
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Start' })).toBeDisabled(),
    )
    expect(launch.launchSession).not.toHaveBeenCalled()
  })

  it('offers the signed-in account when no tool has a ready default login', async () => {
    signedIn.default = false
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(readinessOf({}))
    const user = userEvent.setup()
    wrap(<NewSessionDialog open onOpenChange={() => {}} />)
    await screen.findByRole('radiogroup', { name: 'Tool' })
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Start session' }),
      ).toBeEnabled(),
    )
    await user.click(screen.getByRole('button', { name: 'Start session' }))
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      profileRef: 'ppf_b',
    })
  })

  //: with nothing ready, the New session dialog holds one sign-in card per tool.
  // "Use an API key instead" turns the card's sheet into the key field in place: the
  // page and the dialog stay (the old link reloaded and lost both).
  it('keeps the New session dialog when the sheet turns into the key field', async () => {
    signedIn.default = false
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(readinessOf({}))
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [],
      has_more: false,
    })
    const onOpenChange = vi.fn()
    const user = userEvent.setup()
    wrap(<NewSessionDialog open onOpenChange={onOpenChange} />)
    const dialog = await screen.findByRole('dialog', { name: 'New session' })
    const card = await within(dialog).findByTestId('tool-claude')
    // The sheet appears once the card's status is read.
    const useKey = await within(card).findByRole('button', {
      name: 'Use an API key instead',
    })
    // The control is a button in the sheet, not a link that reloads the page.
    expect(
      within(card).queryByRole('link', { name: 'Use an API key instead' }),
    ).not.toBeInTheDocument()
    await user.click(useKey)
    // The dialog and the card stayed: the sheet itself became the key field.
    expect(
      screen.getByRole('dialog', { name: 'New session' }),
    ).toBeInTheDocument()
    expect(onOpenChange).not.toHaveBeenCalled()
    expect(within(card).getByText('Anthropic')).toBeInTheDocument()
    const key = within(card).getByLabelText(/^API key/)
    await waitFor(() => expect(key).toHaveFocus())
  })

  // review: closing the dialog mid-write unmounted the form, retired its step-up
  // owner, and the write then finished with no toast, no refresh and no error report.
  it.each([
    ['stored', 'success'],
    ['refused', 'error'],
  ] as const)(
    'holds the New session dialog open while the key is being %s, then reports it',
    async (outcome, intent) => {
      signedIn.default = false
      vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(readinessOf({}))
      vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
        items: [],
        has_more: false,
      })
      const announced = vi.spyOn(toast, intent).mockReturnValue('test-toast')
      let settle!: () => void
      vi.spyOn(providersApi, 'create').mockImplementation(
        () =>
          new Promise<ProviderRecordDTO>((resolve, reject) => {
            settle = () =>
              outcome === 'stored'
                ? resolve({
                    provider_ref: 'prv-a',
                    kind: 'anthropic',
                    display_name: 'Anthropic',
                    state: 'active',
                  } as ProviderRecordDTO)
                : reject(new Error('upstream refused the key'))
          }),
      )
      const onOpenChange = vi.fn()
      const user = userEvent.setup()
      wrap(<NewSessionDialog open onOpenChange={onOpenChange} />)
      const dialog = await screen.findByRole('dialog', { name: 'New session' })
      const card = await within(dialog).findByTestId('tool-claude')
      await user.click(
        await within(card).findByRole('button', {
          name: 'Use an API key instead',
        }),
      )
      await user.type(within(card).getByLabelText(/^API key/), 'sk-pending')
      // Escape in the same tick as the click, before the pending write has re-rendered
      // anything (real use on the binary hit that gap): the dialog stays.
      fireEvent.click(
        within(card).getByRole('button', { name: 'Add provider' }),
      )
      fireEvent.keyDown(document.activeElement ?? document.body, {
        key: 'Escape',
      })
      expect(onOpenChange).not.toHaveBeenCalled()
      await waitFor(() => expect(settle).toBeDefined())
      // The outcome reaches the person, and the dialog closes as before. A refusal is
      // said inside the dialog, which hides the toast from screen readers.
      await act(async () => settle())
      if (outcome === 'stored') {
        await waitFor(() =>
          expect(announced).toHaveBeenCalledWith('Provider added.', undefined),
        )
      } else {
        expect(await within(card).findByRole('alert')).toHaveTextContent(
          'upstream refused the key',
        )
        expect(announced).not.toHaveBeenCalled()
      }
      await user.keyboard('{Escape}')
      await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false))
    },
  )

  it('waits for account discovery before enabling Start from the default login', async () => {
    let finish!: (
      answer: Awaited<ReturnType<typeof agentOpsApi.listAccounts>>,
    ) => void
    vi.spyOn(agentOpsApi, 'listAccounts').mockImplementation(
      () =>
        new Promise((resolve) => {
          finish = resolve
        }),
    )
    signedIn.refs.clear()
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    qc.setQueryData(
      firstHourKeys.readiness('tnt-a'),
      readinessOf({ claude: 'own_login' }),
    )
    wrap(<StartSessionForm />, qc)
    await waitFor(() => expect(agentOpsApi.listAccounts).toHaveBeenCalled())
    try {
      await screen.findByRole('combobox', { name: 'Folder' })
      expect(screen.getByRole('button', { name: 'Start' })).toBeDisabled()
    } finally {
      finish({
        items: [{ ...account('ppf_b', 'claude-b'), home_mode: 'adopted' }],
        has_more: false,
      })
    }
    await screen.findByText(/claude-b.*not signed in/i)
    expect(screen.getByRole('button', { name: 'Start' })).toBeDisabled()
    expect(launch.launchSession).not.toHaveBeenCalled()
  })
})

it('shows edition preflight in the quick form before More options opens', async () => {
  wrap(<StartSessionForm />)
  expect(await screen.findByText('Launch policy fixture')).toBeVisible()
  expect(screen.getByRole('button', { name: 'More options' })).toHaveAttribute(
    'aria-expanded',
    'false',
  )
})

describe('the usage of the accounts in the New session dialog', () => {
  const windows = (five: number, week: number, resets_at?: string) => [
    {
      window: 'five_hour',
      label: '5-hour',
      utilization: five,
      observed_at: '2026-10-29T10:00:00Z',
      ...(resets_at ? { resets_at } : {}),
    },
    {
      window: 'seven_day',
      label: 'Weekly',
      utilization: week,
      observed_at: '2026-10-29T10:00:00Z',
    },
  ]

  it('shows each account its 5-hour and weekly use, and marks the chosen one at its limit before Start', async () => {
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [
        { ...account('ppf_b', 'claude-b'), usage: windows(40, 10) },
        {
          ...account('ppf_c', 'claude-c'),
          usage: windows(100, 62, '2030-01-01T10:00:00Z'),
        },
      ],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    await user.click(await profileSelect())
    expect(
      await screen.findByRole('option', { name: /claude-b/ }),
    ).toHaveTextContent('10% of the week · 40% of 5 hours')
    expect(screen.getByRole('option', { name: /claude-c/ })).toHaveTextContent(
      '62% of the week · 100% of 5 hours',
    )
    // The default login's tool reported no windows here: no figure, never 0 %.
    expect(
      screen.getByRole('option', { name: 'Default sign-in' }),
    ).not.toHaveTextContent('%')

    // At its limit a first turn fails: the row is last, says when it resets, and cannot
    // be picked.
    const options = screen.getAllByRole('option')
    const atLimit = screen.getByRole('option', { name: /claude-c/ })
    expect(options.at(-1)).toBe(atLimit)
    expect(atLimit).toHaveTextContent(/5-hour limit reached, resets /)
    expect(atLimit).toHaveAttribute('aria-disabled', 'true')
    expect(
      screen.getByRole('option', { name: /claude-b/ }),
    ).not.toHaveAttribute('aria-disabled', 'true')
  })

  // The default sign-in is offered with its own share of the week and of five
  // hours, which the engine's readiness answer carries for the tool's own login.
  it("shows the default sign-in's 5-hour and weekly use, as an account's", async () => {
    const answer = readinessOf({ claude: 'own_login' })
    answer.tools = answer.tools.map((tool) =>
      tool.driver === 'claude' ? { ...tool, usage: windows(8, 63) } : tool,
    )
    vi.mocked(agentOpsApi.toolsReadiness).mockResolvedValue(answer)
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [{ ...account('ppf_b', 'claude-b'), usage: windows(40, 10) }],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    await user.click(await profileSelect())
    expect(
      await screen.findByRole('option', { name: /^Default sign-in/ }),
    ).toHaveTextContent('63% of the week · 8% of 5 hours')
  })

  // V11: at session start too, when a window resets: the share's title, and read aloud.
  it('says when each window of an account resets, at session start', async () => {
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [
        {
          ...account('ppf_b', 'claude-b'),
          usage: windows(42, 17, '2030-01-01T16:41:00Z'),
        },
      ],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    await user.click(await profileSelect())
    const option = await screen.findByRole('option', { name: /claude-b/ })
    expect(option).toHaveTextContent(/42% of 5 hours\. 5-hour resets /)
    expect(
      within(option).getByTestId('account-usage').getAttribute('title'),
    ).toMatch(/^5-hour resets /)
  })

  it('never preselects an account at its limit, even the one that ran last', async () => {
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [
        {
          ...account('ppf_c', 'claude-c'),
          usage: windows(10, 100, '2030-01-01T10:00:00Z'),
        },
        { ...account('ppf_b', 'claude-b'), usage: windows(40, 10) },
      ],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [run('r2', 'ppf_c'), run('r1', 'ppf_b')],
      has_more: false,
    })
    wrap(<StartSessionForm />)
    const select = await profileSelect()
    await waitFor(() => expect(select).toHaveTextContent('claude-b'))
    expect(select).not.toHaveTextContent('claude-c')
  })

  it("names the composer's account on its pill with its share of the week", async () => {
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [
        { ...account('ppf_b', 'claude-b'), usage: windows(40, 10) },
        account('ppf_c', 'claude-c'),
      ],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [run('r1', 'ppf_b')],
      has_more: false,
    })
    wrap(<WorkStart />)
    const pill = await screen.findByRole('button', {
      name: 'Tool and account: Claude Code · claude-b',
    })
    // The vendor mark names the tool; the pill's room goes to the account and its week.
    expect(pill).toHaveTextContent('claude-b')
    expect(pill).toHaveTextContent('10% of the week')
    expect(pill).not.toHaveTextContent('5 hours')
    expect(pill).not.toHaveTextContent('Claude Code')
  })

  it('puts the account name first and keeps its week share beside it, never over it', async () => {
    const long = 'research-team-shared-account-with-a-very-long-name-0123456789'
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [
        { ...account('ppf_b', long), usage: windows(39, 79) },
        account('ppf_c', 'claude-c'),
      ],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [run('r1', 'ppf_b')],
      has_more: false,
    })
    wrap(<WorkStart />)
    const pill = await screen.findByRole('button', {
      name: `Tool and account: Claude Code · ${long}`,
    })
    // The account name is the first text and the week share the second.
    const [name, week] = Array.from(pill.querySelectorAll('span')).filter(
      (el) => el.textContent,
    )
    expect(name).toHaveTextContent(long)
    expect(week).toHaveTextContent('79% of the week')
    // Room is taken from the name, never from the share: the name truncates (it can shrink
    // below its text) and the share keeps its own width, so the two cannot overlap.
    expect(name?.className.split(/\s+/)).toContain('truncate')
    expect(week?.className.split(/\s+/)).toContain('shrink-0')
    // The whole name stays reachable when it is cut: the pill's title carries it.
    expect(pill).toHaveAttribute(
      'title',
      `Tool and account: Claude Code · ${long}`,
    )
    // The five-hour share is in the list, not on the pill.
    expect(pill).not.toHaveTextContent('39%')
  })

  it('says nothing about usage for an account whose tool reported none', async () => {
    const user = userEvent.setup()
    wrap(<StartSessionForm />)
    await user.click(await profileSelect())
    expect(
      await screen.findByRole('option', { name: 'claude-b' }),
    ).toBeVisible()
    expect(screen.queryByText(/%/)).toBeNull()
    expect(screen.queryByText(/limit reached/)).toBeNull()
  })
})

describe("the New session dialog's answers", () => {
  it('sit on their own band: the key that starts, Cancel, and Start at its own width', async () => {
    const onOpenChange = vi.fn()
    const user = userEvent.setup()
    wrap(<NewSessionDialog open onOpenChange={onOpenChange} />)
    const dialog = await screen.findByRole('dialog', { name: 'New session' })
    // Held, Start sits inside the reason's wrapper; ready, it is its own node again, so
    // it is taken once ready.
    await waitFor(() =>
      expect(
        within(dialog).getByRole('button', { name: 'Start session' }),
      ).toBeEnabled(),
    )
    const start = within(dialog).getByRole('button', { name: 'Start session' })
    // The band is the row the dialog's Cancel sits in: Start and the key share it.
    const cancel = within(dialog).getByRole('button', { name: 'Cancel' })
    const band = cancel.parentElement as HTMLElement
    expect(band).toContainElement(start)
    expect(start).not.toHaveClass('w-full')
    expect(band).toHaveTextContent('Enter to start')
    expect(within(band).getByText('Enter').tagName).toBe('KBD')
    await user.click(cancel)
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it('name Ctrl+Enter when the person sends with it', async () => {
    useClientSettings.setState({ sendKey: 'modEnter' })
    wrap(<NewSessionDialog open onOpenChange={vi.fn()} />)
    const dialog = await screen.findByRole('dialog', { name: 'New session' })
    await within(dialog).findByRole('button', { name: 'Start session' })
    const cancel = within(dialog).getByRole('button', { name: 'Cancel' })
    expect(cancel.parentElement).toHaveTextContent('Ctrl+Enter to start')
  })

  it("name the start key in the reader's language", async () => {
    // language-data: the German names of the Enter and Ctrl keys
    const [enter, ctrl] = ['Eingabe', 'Strg']
    useClientSettings.setState({ sendKey: 'modEnter' })
    await act(() => i18n.changeLanguage('de'))
    try {
      wrap(<NewSessionDialog open onOpenChange={vi.fn()} />)
      const dialog = await screen.findByRole('dialog')
      await waitFor(() =>
        expect(within(dialog).getByText(`${ctrl}+${enter}`).tagName).toBe(
          'KBD',
        ),
      )
      useClientSettings.setState({ sendKey: 'enter' })
      await waitFor(() =>
        expect(within(dialog).getByText(enter).tagName).toBe('KBD'),
      )
    } finally {
      await act(() => i18n.changeLanguage('en'))
    }
  })

  it('leave the form outside a dialog as it was: Start across the form', async () => {
    wrap(<StartSessionForm />)
    const start = await screen.findByRole('button', { name: 'Start' })
    expect(start).toHaveClass('w-full')
    expect(start.closest('[data-slot=dialog-footer]')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull()
  })

  it('come after one sentence on what the session may do, in the secondary text', async () => {
    wrap(<NewSessionDialog open onOpenChange={vi.fn()} />)
    expect(
      await screen.findByText(
        'Reads, edits files and runs commands without asking. Other tools are refused.',
      ),
    ).toHaveClass('text-text-2')
  })
})
