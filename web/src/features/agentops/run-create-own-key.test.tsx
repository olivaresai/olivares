// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A person who added their own provider key (Providers) starts a session from the New
// session form in one step: the engine sets the tool's account up at Start. The advanced
// launch behind More options must offer the same: the ready tool on that key is an Account
// choice, Start is enabled, and the launch asks the engine for the account the form's
// Start gets (POST provider-profiles/resolve) before it creates the session. It never
// reads «No account yet» while a tool is ready to run on the person's key.
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ComponentProps } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const perms = vi.hoisted(() => ({ denied: new Set<string>() }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    can: (perm: string) => !perms.denied.has(perm),
  }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return {
    ...real,
    agentOpsApi: {
      createRun: vi.fn(),
      listWorkspaces: vi.fn(),
      listProfiles: vi.fn(),
      listAccounts: vi.fn(),
      profileLaunchReadiness: vi.fn(),
      profileModels: vi.fn(),
      previewProfile: vi.fn(),
      resolveProfile: vi.fn(),
      toolsReadiness: vi.fn(),
    },
  }
})
vi.mock('@tanstack/react-router', async (orig) => ({
  ...(await orig<typeof import('@tanstack/react-router')>()),
  useNavigate: () => vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

import { readinessOf } from '@/features/first-hour/readiness.fixture'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { createTestQueryClient } from '@/test/intel'
import { fixtureReadiness } from './launch-readiness.fixture'
import { RunCreateDialog } from './run-create-dialog'
import type {
  CreateRunRequest,
  ProviderProfileDTO,
  ResolveProviderSource,
} from '@/lib/api/sessions/types'

const zen: ResolveProviderSource = {
  provider_ref: 'prv_zen',
  kind: 'openai_compatible',
  display_name: 'OpenCode Zen',
  default_model: 'zen-large',
  models: ['zen-large', 'zen-small'],
}

// The account the engine sets up at Start for OpenCode on that key.
const created: ProviderProfileDTO = {
  profile_ref: 'ppf_zen',
  driver: 'opencode',
  environment_ref: 'xenv_1',
  display_name: 'OpenCode Zen',
  state: 'active',
  local_environment: true,
  operable: true,
  provider_record_ref: 'prv_zen',
}

function wrap(props: Partial<ComponentProps<typeof RunCreateDialog>> = {}) {
  const qc = createTestQueryClient()
  return render(
    <QueryClientProvider client={qc}>
      <RunCreateDialog open onOpenChange={vi.fn()} {...props} />
    </QueryClientProvider>,
  )
}

const start = () => screen.getByRole('button', { name: 'Start' })
const posted = () =>
  vi.mocked(agentOpsApi.createRun).mock.calls[0][0] as CreateRunRequest

beforeEach(() => {
  vi.clearAllMocks()
  perms.denied.clear()
  vi.mocked(agentOpsApi.listWorkspaces).mockResolvedValue({
    items: [],
    has_more: false,
  })
  // A Community developer before the first session: no account yet.
  vi.mocked(agentOpsApi.listProfiles).mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
    items: [],
    has_more: false,
  } as never)
  // OpenCode is ready on the person's own key, as the New session form's Start sees it.
  vi.mocked(agentOpsApi.toolsReadiness).mockResolvedValue(
    readinessOf({ opencode: { provider: zen } }),
  )
  vi.mocked(agentOpsApi.resolveProfile).mockResolvedValue({
    reason: 'api_key',
    provider: zen,
    profile: created,
    created: true,
  })
  vi.mocked(agentOpsApi.profileLaunchReadiness).mockImplementation(
    async (ref: string) =>
      fixtureReadiness({ profile_ref: ref, configuration_state: 'ready' }),
  )
  vi.mocked(agentOpsApi.createRun).mockResolvedValue({} as never)
})

describe('RunCreateDialog — a tool on the person’s own key starts in one step', () => {
  it('offers the key as the account, enables Start and launches on the account the engine sets up', async () => {
    const user = userEvent.setup()
    wrap({ initialDriver: 'opencode' })
    await waitFor(() =>
      expect(screen.getByLabelText('Account')).toHaveTextContent(
        'OpenCode Zen · OpenCode',
      ),
    )
    expect(screen.queryByText(/No account yet/)).not.toBeInTheDocument()
    expect(
      screen.getByText('Its account is set up when the session starts.'),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('heading', { name: 'New OpenCode session' }),
    ).toBeInTheDocument()
    await waitFor(() => expect(start()).toBeEnabled())

    await user.type(screen.getByLabelText('First message (optional)'), 'Hello')
    await user.click(start())
    await waitFor(() => expect(agentOpsApi.createRun).toHaveBeenCalledOnce())
    // The account comes from the engine's one rule, before the session is created.
    expect(agentOpsApi.resolveProfile).toHaveBeenCalledWith(
      'opencode',
      expect.objectContaining({ tenant: 't1' }),
    )
    expect(
      vi.mocked(agentOpsApi.resolveProfile).mock.invocationCallOrder[0],
    ).toBeLessThan(vi.mocked(agentOpsApi.createRun).mock.invocationCallOrder[0])
    // The launch the New session form sends for the same choice.
    expect(posted()).toMatchObject({
      provider_profile_ref: 'ppf_zen',
      transport: 'stream-json',
      isolation: 'native',
      workspace_ref: '',
    })
    // No model picked: the engine starts on the key's saved default.
    expect(posted().model ?? '').toBe('')
  })

  it('is the only choice without a handed tool, and the key’s tested models are offered', async () => {
    const user = userEvent.setup()
    wrap()
    await waitFor(() => expect(start()).toBeEnabled())
    expect(screen.getByLabelText('Account')).toHaveTextContent(
      'OpenCode Zen · OpenCode',
    )
    await user.click(screen.getByRole('combobox', { name: 'Model' }))
    const list = await screen.findByRole('listbox')
    expect(
      within(list).getByRole('option', { name: 'Default (zen-large)' }),
    ).toBeInTheDocument()
    await user.click(within(list).getByRole('option', { name: 'zen-small' }))
    await user.click(start())
    await waitFor(() => expect(agentOpsApi.createRun).toHaveBeenCalledOnce())
    expect(posted()).toMatchObject({
      provider_profile_ref: 'ppf_zen',
      model: 'zen-small',
    })
  })

  it('waits for a model on a key that has no default, and says so beside Start', async () => {
    vi.mocked(agentOpsApi.toolsReadiness).mockResolvedValue(
      readinessOf({
        opencode: {
          provider: { ...zen, default_model: '' },
          model_required: true,
        },
      }),
    )
    const user = userEvent.setup()
    wrap({ initialDriver: 'opencode' })
    await waitFor(() =>
      expect(start()).toHaveAccessibleDescription(
        'Choose a model: this key has no default model.',
      ),
    )
    expect(start()).toBeDisabled()
    await user.click(screen.getByRole('combobox', { name: 'Model' }))
    await user.click(await screen.findByRole('option', { name: 'zen-large' }))
    await waitFor(() => expect(start()).toBeEnabled())
    await user.click(start())
    await waitFor(() => expect(agentOpsApi.createRun).toHaveBeenCalledOnce())
    expect(posted().model).toBe('zen-large')
  })

  it('lists the accounts the person has beside the ready tool that has none', async () => {
    const claude: ProviderProfileDTO = {
      ...created,
      profile_ref: 'ppf_claude',
      driver: 'claude',
      display_name: 'Work',
      provider_record_ref: undefined,
    }
    vi.mocked(agentOpsApi.listProfiles).mockResolvedValue({
      items: [claude],
      has_more: false,
    })
    vi.mocked(agentOpsApi.toolsReadiness).mockResolvedValue(
      readinessOf({ claude: 'own_login', opencode: { provider: zen } }),
    )
    vi.mocked(agentOpsApi.previewProfile).mockResolvedValue({
      reason: 'own_login',
      profile: claude,
    })
    const user = userEvent.setup()
    wrap({ initialDriver: 'opencode' })
    // The form's own tool is the default, as its Start would run it.
    await waitFor(() =>
      expect(screen.getByLabelText('Account')).toHaveTextContent(
        'OpenCode Zen · OpenCode',
      ),
    )
    await user.click(screen.getByLabelText('Account'))
    const list = await screen.findByRole('listbox')
    expect(
      within(list).getByRole('option', { name: /Work · Claude Code/ }),
    ).toBeInTheDocument()
    // Claude Code has an account: it is not offered a second time as a tool.
    expect(
      within(list).queryByRole('option', { name: /Default sign-in/ }),
    ).not.toBeInTheDocument()
    await user.click(within(list).getByRole('option', { name: /Work/ }))
    await waitFor(() => expect(start()).toBeEnabled())
    await user.click(start())
    await waitFor(() => expect(agentOpsApi.createRun).toHaveBeenCalledOnce())
    expect(agentOpsApi.resolveProfile).not.toHaveBeenCalled()
    expect(posted().provider_profile_ref).toBe('ppf_claude')
  })

  it('reads no readiness beside the only account until the list opens, and keeps that account', async () => {
    const work: ProviderProfileDTO = {
      ...created,
      profile_ref: 'ppf_work',
      driver: 'claude',
      display_name: 'Work',
      provider_record_ref: undefined,
    }
    vi.mocked(agentOpsApi.listProfiles).mockResolvedValue({
      items: [work],
      has_more: false,
    })
    const user = userEvent.setup()
    wrap()
    await waitFor(() =>
      expect(screen.getByLabelText('Account')).toHaveTextContent(/Work/),
    )
    expect(agentOpsApi.toolsReadiness).not.toHaveBeenCalled()
    await user.click(screen.getByLabelText('Account'))
    expect(
      await screen.findByRole('option', { name: 'OpenCode Zen · OpenCode' }),
    ).toBeInTheDocument()
    await user.keyboard('{Escape}')
    expect(screen.getByLabelText('Account')).toHaveTextContent(/Work/)
  })

  it('still says «No account yet» when no tool is ready and there is no account', async () => {
    vi.mocked(agentOpsApi.toolsReadiness).mockResolvedValue(readinessOf({}))
    wrap()
    await waitFor(() =>
      expect(start()).toHaveAccessibleDescription(
        'No account yet. Add a provider first. Open Providers',
      ),
    )
    expect(start()).toBeDisabled()
  })

  it('offers no tool whose account Start could not set up', async () => {
    perms.denied.add('sessions:profile:write')
    wrap({ initialDriver: 'opencode' })
    await waitFor(() =>
      expect(start()).toHaveAccessibleDescription(
        'No account yet. Add a provider first. Open Providers',
      ),
    )
    expect(agentOpsApi.resolveProfile).not.toHaveBeenCalled()
  })
})
