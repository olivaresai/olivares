// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Non-administrator New session flow for shared organization providers, own keys, both, and none:
//   - Only a shared organization provider (with an unnamed profile, or ready via readiness with no
//     profile yet): offered and preselected in Tool and account, Start enabled, launches cleanly.
//   - Only the person's own key: offered and preselected, Start enabled, launches on their own key.
//   - Both a shared organization provider and the person's own key: both offered and usable, and
//     the one the engine's readiness names preselected.
//   - A key that was revoked or switched off: neither a profile nor an account on it can be
//     chosen, whatever the state of the profile says.
//   - None (or only a closed/unassigned organization provider omitted by the engine): not offered
//     anywhere, Start disabled, and the status tells the person what to do.
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AuthContext } from '@/lib/auth/context'
import {
  createTestQueryClient,
  mockAuth,
  testUserPrincipal,
} from '@/test/intel'

vi.mock('@/features/agentops/launch-identity', () => ({
  LaunchPreflight: () => <p>Launch policy fixture</p>,
}))

const editorDenied = new Set([
  'sessions:profile:admin',
  'sessions:provider:admin',
  'sessions:run:admin',
  'sessions:workspace:admin',
])

const navigate = vi.hoisted(() => vi.fn())
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => navigate,
  useRouterState: () => '',
}))

const launch = vi.hoisted(() => ({ launchSession: vi.fn() }))
vi.mock('@/features/agentops/session-launch', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  launchSession: launch.launchSession,
}))

vi.mock('./api', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  signInApi: {
    status: (driver: string) =>
      Promise.resolve({ driver, installed: true, signed_in: false }),
  },
  ownSignInApi: () => ({
    status: (driver: string) =>
      Promise.resolve({ driver, installed: true, signed_in: false }),
  }),
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import type {
  ProviderAccountDTO,
  ProviderProfileDTO,
} from '@/lib/api/sessions/types'
import { useTenantStore } from '@/stores/tenant'
import { StartSessionForm } from './first-hour'
import { readinessOf } from './readiness.fixture'

function wrap(ui: ReactNode) {
  const qc = createTestQueryClient()
  return render(
    <AuthContext.Provider
      value={mockAuth({
        can: (p: string) => !editorDenied.has(p),
        isSuperadmin: false,
        activeTenant: 'tnt-eng',
        principal: testUserPrincipal('u-luka', 1),
      })}
    >
      <QueryClientProvider client={qc}>{ui}</QueryClientProvider>
    </AuthContext.Provider>,
  )
}

const unsignedAccount: ProviderAccountDTO = {
  account_ref: 'ppf_acct_claude',
  name: 'claude',
  driver: 'claude',
  environment_ref: 'xenv_1',
  state: 'active',
  home_mode: 'managed',
  home_generation: 1,
  home_relative: '',
  isolation_level: 'dedicated',
  auth_source: 'provider_account_home',
  identity: '',
  identity_source: '',
  created_at: '',
  updated_at: '',
  owner_id: 'u-luka',
}

const sharedUnnamedProfile: ProviderProfileDTO = {
  profile_ref: 'ppf_shared_5919',
  driver: 'claude',
  environment_ref: 'xenv_1',
  display_name: 'Org shared 5919',
  state: 'active',
  local_environment: true,
  operable: true,
  auth_source: 'managed_injection',
  provider_record_ref: 'prv_shared_5919',
}

const ownUnnamedProfile: ProviderProfileDTO = {
  profile_ref: 'ppf_own_luka',
  driver: 'claude',
  environment_ref: 'xenv_1',
  display_name: 'Luka Anthropic',
  state: 'active',
  local_environment: true,
  operable: true,
  auth_source: 'managed_injection',
  provider_record_ref: 'prv_own_luka',
}

/** What the engine's readiness says of the person's own key. */
const ownProvider = {
  provider_ref: 'prv_own_luka',
  kind: 'anthropic',
  display_name: 'Luka Anthropic',
  default_model: 'claude-sonnet-4-6',
  models: ['claude-sonnet-4-6'],
}

beforeEach(() => {
  vi.restoreAllMocks()
  useTenantStore.setState({ activeTenant: 'tnt-eng' })
  launch.launchSession.mockReset()
  launch.launchSession.mockResolvedValue({ run_ref: 'run_1' })
  vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue({
    items: [
      {
        workspace_ref: 'ws_1',
        name: 'Project',
        mount_mode: 'rw',
        max_read_bytes: 1048576,
        dlp_mode: 'off',
        root_path: '/srv/work/project',
        state: 'active',
      },
    ],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'profileModels').mockResolvedValue({
    profile_ref: 'ppf_shared_5919',
    driver: 'claude',
    state: 'fresh',
    default_model: 'lab-double-1',
    free_text: true,
    checked_at: '2026-12-21T00:00:00Z',
    refresh_interval_seconds: 120,
    models: [
      { id: 'lab-double-1', display_name: 'Lab Double 1', is_default: true },
    ],
  })
})

describe('Non-administrator New session flow for shared organization providers and own keys', () => {
  it('(i) offers and preselects an open shared organization provider profile even alongside an unsigned-in tool account', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [unsignedAccount],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
      items: [sharedUnnamedProfile],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({
        claude: {
          provider: {
            provider_ref: 'prv_shared_5919',
            kind: 'anthropic',
            display_name: 'Org shared 5919',
            default_model: 'lab-double-1',
            models: ['lab-double-1'],
          },
        },
      }),
    )

    const user = userEvent.setup()
    wrap(<StartSessionForm composer />)

    const pill = await screen.findByRole('button', {
      name: /Tool and account: Claude Code · Org shared 5919/,
    })
    expect(pill).toBeVisible()
    const start = screen.getByRole('button', { name: 'Start session' })
    await waitFor(() => expect(start).toBeEnabled())
    await user.click(start)

    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      driver: 'claude',
      profileRef: 'ppf_shared_5919',
    })
  })

  it('(i-b) offers an open shared organization key by name even before a profile exists on it', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [unsignedAccount],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
      items: [],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({
        claude: {
          provider: {
            provider_ref: 'prv_shared_5919',
            kind: 'anthropic',
            display_name: 'Org shared 5919',
            default_model: 'lab-double-1',
            models: ['lab-double-1'],
          },
        },
      }),
    )

    const user = userEvent.setup()
    wrap(<StartSessionForm composer />)

    const pill = await screen.findByRole('button', {
      name: /^Tool and account: /,
    })
    await waitFor(() => expect(pill).toHaveTextContent('Org shared 5919'))
    const start = screen.getByRole('button', { name: 'Start session' })
    await waitFor(() => expect(start).toBeEnabled())
    await user.click(start)
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      driver: 'claude',
    })
  })

  it('(ii) offers and launches when the person holds only their own API key', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
      items: [ownUnnamedProfile],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({
        claude: {
          provider: {
            provider_ref: 'prv_own_luka',
            kind: 'anthropic',
            display_name: 'Luka Anthropic',
            default_model: 'claude-sonnet-4-6',
            models: ['claude-sonnet-4-6'],
          },
        },
      }),
    )

    const user = userEvent.setup()
    wrap(<StartSessionForm composer />)

    const pill = await screen.findByRole('button', {
      name: /Tool and account: Claude Code · Luka Anthropic/,
    })
    expect(pill).toBeVisible()
    const start = screen.getByRole('button', { name: 'Start session' })
    await waitFor(() => expect(start).toBeEnabled())
    await user.click(start)

    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      driver: 'claude',
      profileRef: 'ppf_own_luka',
    })
  })

  it('(iii) lists both the shared organization provider and the person’s own key when both exist', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [unsignedAccount],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
      items: [sharedUnnamedProfile, ownUnnamedProfile],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({
        claude: {
          provider: {
            provider_ref: 'prv_own_luka',
            kind: 'anthropic',
            display_name: 'Luka Anthropic',
          },
        },
      }),
    )

    const user = userEvent.setup()
    wrap(<StartSessionForm composer />)

    const pill = await screen.findByRole('button', {
      name: /^Tool and account: /,
    })
    await user.click(pill)
    const menu = await screen.findByRole('menu')
    expect(within(menu).getByText('Org shared 5919')).toBeVisible()
    expect(within(menu).getByText('Luka Anthropic')).toBeVisible()
  })

  it('(iii-b) starts on the key the engine names when both exist, whichever is listed first', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [unsignedAccount],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
      items: [sharedUnnamedProfile, ownUnnamedProfile],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ claude: { provider: ownProvider } }),
    )

    const user = userEvent.setup()
    wrap(<StartSessionForm composer />)

    const pill = await screen.findByRole('button', {
      name: /Tool and account: Claude Code · Luka Anthropic/,
    })
    expect(pill).toBeVisible()
    const start = screen.getByRole('button', { name: 'Start session' })
    await waitFor(() => expect(start).toBeEnabled())
    await user.click(start)

    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      driver: 'claude',
      profileRef: 'ppf_own_luka',
    })
  })

  it.each(['revoked', 'disabled'])(
    '(v) offers neither a profile nor an account on a key that is %s',
    async (provider_state) => {
      vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
        items: [
          {
            ...unsignedAccount,
            account_ref: 'ppf_acct_team',
            name: 'team',
            display_name: 'Team account',
            owner_id: undefined,
            auth_source: 'managed_injection',
            provider_record_ref: 'prv_shared_5919',
            provider_state,
          },
        ],
        has_more: false,
      })
      vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
        items: [
          { ...sharedUnnamedProfile, provider_state },
          { ...ownUnnamedProfile, provider_state: 'active' },
        ],
        has_more: false,
      })
      vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
        readinessOf({ claude: { provider: ownProvider } }),
      )

      const user = userEvent.setup()
      wrap(<StartSessionForm composer />)

      const pill = await screen.findByRole('button', {
        name: /Tool and account: Claude Code · Luka Anthropic/,
      })
      await user.click(pill)
      const menu = await screen.findByRole('menu')
      expect(within(menu).getByText('Luka Anthropic')).toBeVisible()
      expect(within(menu).queryByText(/Org shared 5919/)).toBeNull()
      expect(
        within(menu).getByRole('menuitemradio', {
          name: 'Team account · Needs a key',
        }),
      ).toHaveAttribute('aria-disabled', 'true')
    },
  )

  it('(v-b) leaves Start disabled when the only key was revoked', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
      items: [{ ...sharedUnnamedProfile, provider_state: 'revoked' }],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue({
      tools: [
        {
          driver: 'claude',
          ready: false,
          code: 'nothing_to_run_on',
          message:
            'Sign in to Claude Code under AI tools, or add an Anthropic key under Providers.',
        },
      ],
    })

    wrap(<StartSessionForm composer />)

    expect(
      await screen.findByText(
        /Sign in to Claude Code under AI tools, or add an Anthropic key under Providers\./,
      ),
    ).toBeVisible()
    expect(screen.queryByText('Org shared 5919')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Start session' })).toBeDisabled()
  })

  it('(iv) offers no closed/unassigned organization provider and explains what to do when nothing is ready', async () => {
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
      items: [unsignedAccount],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
      items: [],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue({
      tools: [
        {
          driver: 'claude',
          ready: false,
          code: 'nothing_to_run_on',
          message:
            'Sign in to Claude Code under AI tools, or add an Anthropic key under Providers.',
        },
      ],
    })

    wrap(<StartSessionForm composer />)

    const note = await screen.findByText(
      /Sign in to Claude Code under AI tools, or add an Anthropic key under Providers\./,
    )
    expect(note).toBeVisible()
    expect(screen.queryByText('Org shared 5919')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Start session' })).toBeDisabled()
  })
})
