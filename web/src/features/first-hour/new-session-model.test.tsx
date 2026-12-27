// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// acceptance: the ordinary New session dialog had no model. A tool on a key now shows the key's
// saved default and the models its last test found, and sends a model only when the user
// picks one; the engine resolves the default itself.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const auth = vi.hoisted(() => ({ providers: true, profiles: true }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 'tnt-a',
    can: (p: string) =>
      p === 'sessions:provider:read'
        ? auth.providers
        : p === 'sessions:profile:read'
          ? auth.profiles
          : true,
    isSuperadmin: true,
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
vi.mock('./api', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  signInApi: {
    status: (driver: string) =>
      Promise.resolve({ driver, installed: true, signed_in: true }),
  },
}))

import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { firstHourKeys } from './api'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type { ProviderRecordDTO } from '@/features/providers/types'
import { ApiError } from '@/lib/api/errors'
import { useTenantStore } from '@/stores/tenant'
import { StartSessionForm } from './first-hour'
import { readinessOf, chooseTool } from './readiness.fixture'
import { useClientSettings } from '@/features/settings/preferences'

function wrap(
  ui: ReactNode,
  qc = new QueryClient({ defaultOptions: { queries: { retry: false } } }),
) {
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

const key = (over: Partial<ProviderRecordDTO> = {}): ProviderRecordDTO => ({
  provider_ref: 'prv-1',
  kind: 'openai',
  display_name: 'Team key',
  state: 'active',
  probe_state: 'ok',
  models: ['gpt-a', 'gpt-b'],
  default_model: 'gpt-b',
  ...over,
})

// The key as the engine's readiness carries it: its saved default and tested models.
const source = (record: ProviderRecordDTO) => ({
  provider_ref: record.provider_ref,
  kind: record.kind,
  display_name: record.display_name,
  default_model: record.default_model ?? undefined,
  models: record.models,
})

// Codex runs on the key; every other tool on its own login.
function given(
  record: ProviderRecordDTO,
  preview: { model_required?: boolean } = {},
  driver: 'codex' | 'grok' = 'codex',
) {
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
    readinessOf({
      claude: 'own_login',
      grok: 'own_login',
      opencode: 'own_login',
      [driver]: { provider: source(record), ...preview },
    }),
  )
}

async function chooseCodex(user: ReturnType<typeof userEvent.setup>) {
  await chooseTool(user, 'Codex')
}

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
  auth.providers = true
  auth.profiles = true
  useTenantStore.setState({ activeTenant: 'tnt-a' })
})

describe('the model and its effort in the start composer', () => {
  it('offers the model and its effort in one pill named by both', async () => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ claude: 'own_login' }),
    )
    vi.spyOn(agentOpsApi, 'previewProfile').mockResolvedValue({
      reason: 'own_login',
      profile: {
        profile_ref: 'ppf_claude',
        driver: 'claude',
        environment_ref: 'xenv_1',
        state: 'active',
        local_environment: true,
        operable: true,
      },
    })
    vi.spyOn(agentOpsApi, 'profileModels').mockResolvedValue({
      profile_ref: 'ppf_claude',
      driver: 'claude',
      state: 'fresh',
      default_model: '',
      free_text: true,
      checked_at: '2026-10-12T10:00:00Z',
      refresh_interval_seconds: 120,
      models: [
        {
          id: 'opus-5-5',
          display_name: 'Claude Opus 5.5',
          is_default: true,
          effort_levels: ['low', 'medium', 'high'],
          default_effort: 'medium',
        },
        {
          id: 'haiku-5-5',
          display_name: 'Claude Haiku 5.5',
          effort_levels: ['low', 'high'],
        },
      ],
    })
    const user = userEvent.setup()
    wrap(<StartSessionForm composer />)
    const pill = await screen.findByRole('button', { name: /^Model: / })
    // No effort control of its own: the effort is a part of the model's pill.
    expect(screen.queryByRole('button', { name: /^Effort: / })).toBeNull()
    await user.click(pill)
    await user.click(await screen.findByText('Claude Haiku 5.5'))
    await user.click(await screen.findByRole('combobox', { name: 'Effort' }))
    await user.click(await screen.findByRole('option', { name: 'High' }))
    await user.keyboard('{Escape}')
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: /^Model: / }),
      ).toHaveAccessibleName('Model: Claude Haiku 5.5, effort High'),
    )
    expect(screen.getByRole('button', { name: /^Model: / })).toHaveTextContent(
      'Claude Haiku 5.5 · High',
    )
    await user.click(screen.getByRole('button', { name: 'Start session' }))
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledOnce())
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      driver: 'claude',
      model: 'haiku-5-5',
      effort: 'high',
    })
  })
})

describe('the model in the New session dialog', () => {
  it('starts on the saved usable tool and tested model with nothing chosen', async () => {
    given(key())
    useClientSettings.setState({
      sessionDefaults: {
        tool: 'codex',
        account: '',
        model: 'gpt-a',
        effort: '',
        folder: '',
      },
    })
    wrap(<StartSessionForm />)
    const start = await screen.findByRole('button', { name: 'Start' })
    await waitFor(() => expect(start).toBeEnabled())
    await userEvent.setup().click(start)
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalled())
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      driver: 'codex',
      model: 'gpt-a',
    })
  })
  it.each([
    {
      driver: 'claude',
      tool: 'Claude Code',
      label: 'Fast mode',
      option: 'On',
      speed: { fastMode: true },
    },
    {
      driver: 'claude',
      tool: 'Claude Code',
      label: 'Fast mode',
      option: 'Off',
      speed: { fastMode: false },
    },
    {
      driver: 'codex',
      tool: 'Codex',
      label: 'Service tier',
      option: 'priority',
      speed: { serviceTier: 'priority' },
    },
  ])(
    'chooses $label $option on New session with More options closed',
    async ({ driver, tool, label, option, speed }) => {
      const user = userEvent.setup()
      vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
        readinessOf({ claude: 'own_login', codex: 'own_login' }),
      )
      vi.spyOn(agentOpsApi, 'previewProfile').mockImplementation(async (d) => ({
        reason: 'own_login',
        profile: {
          profile_ref: `ppf_${d}`,
          driver: d,
          environment_ref: 'xenv_1',
          state: 'active',
          local_environment: true,
          operable: true,
        },
      }))
      vi.spyOn(agentOpsApi, 'profileModels').mockResolvedValue({
        profile_ref: `ppf_${driver}`,
        driver,
        state: 'fresh',
        default_model: 'current-model',
        free_text: true,
        checked_at: '',
        refresh_interval_seconds: 120,
        models: [
          {
            id: 'current-model',
            supports_fast_mode: true,
            service_tiers: ['priority'],
          },
        ],
      })
      wrap(<StartSessionForm />)
      await chooseTool(user, tool)
      await user.click(await screen.findByLabelText(label))
      await user.click(screen.getByRole('option', { name: option }))
      expect(
        screen.getByRole('button', { name: 'More options' }),
      ).toHaveAttribute('aria-expanded', 'false')
      await user.click(screen.getByRole('button', { name: 'Start' }))
      await waitFor(() => expect(launch.launchSession).toHaveBeenCalledOnce())
      expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
        driver,
        ...speed,
      })
    },
  )
  it("shows the bound key's saved default and its tested models", async () => {
    const user = userEvent.setup()
    given(key())
    wrap(<StartSessionForm />)
    await chooseCodex(user)
    const model = await screen.findByRole('combobox', { name: 'Model' })
    expect(model).toHaveTextContent('Default (gpt-b)')
    // The model runs on the chosen tool: its mark stands beside it, as beside the account.
    expect(within(model).getByTestId('tool-mark')).toHaveAttribute(
      'data-vendor',
      'openai',
    )
    expect(
      screen.getByText("Models that passed this key's last connection test."),
    ).toBeInTheDocument()
    await user.click(model)
    expect(
      (await screen.findAllByRole('option')).map((o) => o.textContent),
    ).toEqual(['Default (gpt-b)', 'gpt-a', 'gpt-b'])
    await user.click(screen.getByRole('option', { name: 'gpt-a' }))
    await user.click(screen.getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      driver: 'codex',
      model: 'gpt-a',
    })
  })

  it("offers the tool's own default when the key has none, and sends no model for it", async () => {
    const user = userEvent.setup()
    given(key({ default_model: null }))
    wrap(<StartSessionForm />)
    await chooseCodex(user)
    expect(
      await screen.findByRole('combobox', { name: 'Model' }),
    ).toHaveTextContent('Codex default')
    await user.click(screen.getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).not.toHaveProperty(
      'model',
    )
  })

  // acceptance: on a key never launched, the person had to fail once ("Choose a model…") before
  // a Codex profile existed. The choice now shows at once and the first Start carries it.
  it('asks for a model at once on a never-launched key that needs one, and the first Start sends it', async () => {
    const user = userEvent.setup()
    given(key({ default_model: null }), { model_required: true })
    wrap(<StartSessionForm />)
    await chooseCodex(user)
    const model = await screen.findByRole('combobox', { name: 'Model' })
    expect(screen.getByRole('button', { name: 'Start' })).toBeDisabled()
    await user.click(model)
    expect(
      (await screen.findAllByRole('option')).map((o) => o.textContent),
    ).toEqual(['gpt-a', 'gpt-b'])
    await user.click(screen.getByRole('option', { name: 'gpt-b' }))
    await user.click(screen.getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      driver: 'codex',
      model: 'gpt-b',
    })
  })

  // A Start that cannot act says beside it what is missing.
  it('says beside the disabled Start that the key needs a model', async () => {
    const user = userEvent.setup()
    given(key({ default_model: null }), { model_required: true })
    wrap(<StartSessionForm />)
    await chooseCodex(user)
    await screen.findByRole('combobox', { name: 'Model' })
    const start = screen.getByRole('button', { name: 'Start' })
    expect(start).toBeDisabled()
    expect(start).toHaveAccessibleDescription(
      'Choose a model: this key has no default model.',
    )
    await user.click(screen.getByRole('combobox', { name: 'Model' }))
    await user.click(await screen.findByRole('option', { name: 'gpt-a' }))
    // DisabledReason renders the bare control once it can act: query it again.
    const ready = screen.getByRole('button', { name: 'Start' })
    expect(ready).toBeEnabled()
    expect(ready).not.toHaveAccessibleDescription()
  })

  it('says beside the disabled Start that no model of the key passed its test', async () => {
    const user = userEvent.setup()
    given(
      key({ default_model: null, models: [] }),
      { model_required: true },
      'grok',
    )
    wrap(<StartSessionForm />)
    await chooseTool(user, 'Grok Build')
    await screen.findByRole('combobox', { name: 'Model' })
    expect(
      screen.getByRole('button', { name: 'Start' }),
    ).toHaveAccessibleDescription(
      'No model of this key has passed its connection test yet: test the key in Providers.',
    )
  })

  // review on 5f26d195: a forgotten pick made the Select uncontrolled, so it kept showing the
  // old model with Start disabled, and picking it again changed nothing.
  it('forgets a required pick across two tools on keys, and takes it again', async () => {
    const user = userEvent.setup()
    const warn = vi.spyOn(console, 'warn')
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({
        codex: {
          provider: source(key({ default_model: null, models: ['gpt-a'] })),
          model_required: true,
        },
        claude: {
          provider: source(
            key({
              provider_ref: 'prv-2',
              kind: 'anthropic',
              models: ['claude-x'],
            }),
          ),
        },
        grok: 'own_login',
        opencode: 'own_login',
      }),
    )
    wrap(<StartSessionForm />)
    await chooseCodex(user)
    await user.click(await screen.findByRole('combobox', { name: 'Model' }))
    await user.click(await screen.findByRole('option', { name: 'gpt-a' }))
    await chooseTool(user, 'Claude Code')
    await chooseCodex(user)
    const model = await screen.findByRole('combobox', { name: 'Model' })
    expect(model).not.toHaveTextContent('gpt-a')
    expect(screen.getByRole('button', { name: 'Start' })).toBeDisabled()
    await user.click(model)
    await user.click(await screen.findByRole('option', { name: 'gpt-a' }))
    expect(model).toHaveTextContent('gpt-a')
    expect(screen.getByRole('button', { name: 'Start' })).toBeEnabled()
    // The Select stayed controlled throughout: an uncontrolled one keeps its old choice.
    expect(warn.mock.calls.flat().join(' ')).not.toMatch(
      /from controlled to uncontrolled/,
    )
  })

  // review on f50c84fc: with no tested model and no saved default, a key that needs a model
  // could only fail. Start waits, and the way to test the key is offered.
  it('sends to Providers to test a key that needs a model and has none tested', async () => {
    const user = userEvent.setup()
    given(
      key({ default_model: null, models: [] }),
      { model_required: true },
      'grok',
    )
    wrap(<StartSessionForm />)
    await chooseTool(user, 'Grok Build')
    expect(
      await screen.findByRole('combobox', { name: 'Model' }),
    ).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Start' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Open Providers' }))
    expect(navigate).toHaveBeenCalledWith({ to: '/providers' })
    expect(launch.launchSession).not.toHaveBeenCalled()
  })

  it('the key composer offers documented models and efforts before a connection test', async () => {
    const user = userEvent.setup()
    given(key({ default_model: 'saved-model', models: [] }))
    useClientSettings.setState({
      sessionDefaults: {
        tool: 'codex',
        account: '',
        model: '',
        effort: 'high',
        folder: '',
      },
    })
    const models = vi.spyOn(agentOpsApi, 'profileModels')
    wrap(<StartSessionForm composer />)
    await user.click(
      await screen.findByRole('button', { name: /^Tool and account: / }),
    )
    await user.click(
      await screen.findByRole('menuitemradio', { name: 'Codex' }),
    )
    // One pill for the model and its effort, named by both.
    const pill = screen.getByRole('button', { name: /^Model:/ })
    expect(pill).toBeEnabled()
    expect(pill).toHaveAccessibleName(
      'Model: Default (saved-model), effort High',
    )
    await user.click(pill)
    expect(
      await screen.findByRole('menuitemradio', {
        name: 'Default (saved-model)',
      }),
    ).toBeVisible()
    expect(
      screen.getByRole('menuitemradio', { name: 'saved-model' }),
    ).toBeVisible()
    for (const model of [
      'gpt-6-astra',
      'gpt-6.1-sol',
      'gpt-6.1-terra',
      'gpt-6-luna',
    ]) {
      expect(screen.getByRole('menuitemradio', { name: model })).toBeVisible()
    }
    await user.click(screen.getByRole('menuitemradio', { name: 'gpt-6.1-sol' }))
    await user.click(screen.getByRole('button', { name: /^Model:/ }))
    await user.click(screen.getByRole('menuitemradio', { name: 'High' }))
    expect(
      screen.getByRole('button', { name: /^Model:/ }),
    ).toHaveAccessibleName('Model: gpt-6.1-sol, effort High')
    await user.click(screen.getByRole('button', { name: 'Start session' }))
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      driver: 'codex',
      model: 'gpt-6.1-sol',
      effort: 'high',
    })
    expect(models).not.toHaveBeenCalled()
  })

  it('the composer says why Start waits for a key with no tested model, and the way to Providers', async () => {
    const user = userEvent.setup()
    given(
      key({ default_model: null, models: [] }),
      { model_required: true },
      'grok',
    )
    wrap(<StartSessionForm composer />)
    await user.click(
      await screen.findByRole('button', { name: /^Tool and account: / }),
    )
    await user.click(
      await screen.findByRole('menuitemradio', { name: 'Grok Build' }),
    )
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Start session' }),
      ).toHaveAccessibleDescription(
        'No model of this key has passed its connection test yet: test the key in Providers. Open Providers',
      ),
    )
    expect(screen.getByRole('button', { name: 'Start session' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Open Providers' }))
    expect(navigate).toHaveBeenCalledWith({ to: '/providers' })
  })

  it("offers no key model list on the tool's own login: its models are the tool's own catalog", async () => {
    given(key())
    wrap(<StartSessionForm />)
    await screen.findByRole('radiogroup', { name: 'Tool' })
    expect(screen.queryByRole('combobox', { name: 'Model' })).toBeNull()
    expect(await screen.findByRole('button', { name: 'Model' })).toBeVisible()
  })

  //: model and effort were two "advanced" steps away; the person looking for them
  // opened the raw stdin line instead. They are on the form itself, from the tool's own list.
  it("chooses the own-login tool's model and effort on the form, with More options closed", async () => {
    const user = userEvent.setup()
    given(key())
    vi.spyOn(agentOpsApi, 'previewProfile').mockResolvedValue({
      reason: 'own_login',
      profile: {
        profile_ref: 'ppf_claude',
        driver: 'claude',
        environment_ref: 'xenv_1',
        state: 'active',
        local_environment: true,
        operable: true,
      },
    })
    const models = vi.spyOn(agentOpsApi, 'profileModels').mockResolvedValue({
      profile_ref: 'ppf_claude',
      driver: 'claude',
      state: 'fresh',
      default_model: '',
      free_text: true,
      checked_at: '2026-10-12T10:00:00Z',
      refresh_interval_seconds: 120,
      models: [
        {
          id: 'opus-5-5',
          display_name: 'Claude Opus 5.5',
          is_default: true,
          effort_levels: ['low', 'medium', 'high'],
        },
        {
          id: 'haiku-5-5',
          display_name: 'Claude Haiku 5.5',
          effort_levels: ['low', 'high'],
        },
      ],
    })
    wrap(<StartSessionForm />)
    await chooseTool(user, 'Claude Code')
    expect(
      screen.getByRole('button', { name: 'More options' }),
    ).toHaveAttribute('aria-expanded', 'false')
    const modelButton = await screen.findByRole('button', { name: 'Model' })
    expect(within(modelButton).getByTestId('tool-mark')).toHaveAttribute(
      'data-vendor',
      'claude',
    )
    await user.click(modelButton)
    await user.click(await screen.findByText('Claude Haiku 5.5'))
    await user.click(screen.getByLabelText('Effort'))
    await user.click(await screen.findByRole('option', { name: 'High' }))
    await user.click(screen.getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).toMatchObject({
      driver: 'claude',
      model: 'haiku-5-5',
      effort: 'high',
    })
    expect(models).toHaveBeenCalledWith(
      'ppf_claude',
      expect.objectContaining({ tenant: 'tnt-a' }),
    )
  })

  // The advanced launch opened on "Select a profile" while this form already
  // showed the sign-in it would use. It opens on the same sign-in, model and effort.
  it('hands the advanced launch the sign-in, model and effort the form shows', async () => {
    const user = userEvent.setup()
    given(key())
    vi.spyOn(agentOpsApi, 'previewProfile').mockResolvedValue({
      reason: 'own_login',
      profile: {
        profile_ref: 'ppf_claude',
        driver: 'claude',
        environment_ref: 'xenv_1',
        state: 'active',
        local_environment: true,
        operable: true,
      },
    })
    vi.spyOn(agentOpsApi, 'profileModels').mockResolvedValue({
      profile_ref: 'ppf_claude',
      driver: 'claude',
      state: 'fresh',
      default_model: '',
      free_text: true,
      checked_at: '2026-10-12T10:00:00Z',
      refresh_interval_seconds: 120,
      models: [
        {
          id: 'haiku-5-5',
          display_name: 'Claude Haiku 5.5',
          effort_levels: ['low', 'high'],
        },
      ],
    })
    const onAdvanced = vi.fn()
    wrap(<StartSessionForm onAdvanced={onAdvanced} />)
    await chooseTool(user, 'Claude Code')
    await user.click(await screen.findByRole('button', { name: 'Model' }))
    await user.click(await screen.findByText('Claude Haiku 5.5'))
    await user.click(screen.getByLabelText('Effort'))
    await user.click(await screen.findByRole('option', { name: 'High' }))
    await user.click(screen.getByRole('button', { name: 'More options' }))
    await user.click(
      await screen.findByRole('button', { name: 'Advanced launch options' }),
    )
    expect(onAdvanced).toHaveBeenCalledWith({
      driver: 'claude',
      profileRef: 'ppf_claude',
      model: 'haiku-5-5',
      effort: 'high',
      // What the form shows goes with it: its words, folder and permission.
      message: '',
      workspaceRef: 'ws_fixture',
      permission: 'editsAndCommands',
    })
  })

  it('hands the advanced launch no sign-in for a tool on a key: it has no profile before its first launch', async () => {
    const user = userEvent.setup()
    given(key())
    const onAdvanced = vi.fn()
    wrap(<StartSessionForm onAdvanced={onAdvanced} />)
    await chooseCodex(user)
    await user.click(screen.getByRole('button', { name: 'More options' }))
    await user.click(
      await screen.findByRole('button', { name: 'Advanced launch options' }),
    )
    expect(onAdvanced).toHaveBeenCalledWith({
      driver: 'codex',
      message: '',
      workspaceRef: 'ws_fixture',
      permission: 'editsAndCommands',
    })
  })

  it.each(['key-backed', 'not-ready'] as const)(
    'hands over no sign-in despite a cached reuse profile for a %s tool',
    async (state) => {
      const user = userEvent.setup()
      const qc = new QueryClient({
        defaultOptions: { queries: { retry: false } },
      })
      const boundary = renderHook(useAuthBoundary, {
        wrapper: ({ children }) => (
          <QueryClientProvider client={qc}>{children}</QueryClientProvider>
        ),
      })
      const { tenant, epoch } = boundary.result.current
      boundary.unmount()
      const reuseKey = [
        ...agentOpsKeys.boundaryScope(tenant, epoch),
        'reuse-profile',
        'codex',
      ]
      qc.setQueryData(reuseKey, {
        reason: 'own_login',
        profile: { profile_ref: 'ppf_codex', driver: 'codex', state: 'active' },
      })
      const readiness = readinessOf({
        claude: 'own_login',
        ...(state === 'key-backed'
          ? { codex: { provider: source(key()) } }
          : {}),
      })
      qc.setQueryData(firstHourKeys.readiness(tenant), readiness)
      vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(readiness)
      vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
        items: [],
        has_more: false,
      })
      const preview = vi
        .spyOn(agentOpsApi, 'previewProfile')
        .mockResolvedValue({ reason: 'own_login' })
      const models = vi.spyOn(agentOpsApi, 'profileModels')
      const onAdvanced = vi.fn()
      wrap(<StartSessionForm onAdvanced={onAdvanced} />, qc)
      await chooseCodex(user)
      await user.click(screen.getByRole('button', { name: 'More options' }))
      await user.click(
        await screen.findByRole('button', { name: 'Advanced launch options' }),
      )
      expect(onAdvanced).toHaveBeenCalledExactlyOnceWith({
        driver: 'codex',
        message: '',
        workspaceRef: 'ws_fixture',
        permission: 'editsAndCommands',
      })
      expect(preview).not.toHaveBeenCalledWith('codex', expect.anything())
      expect(models).not.toHaveBeenCalled()
      expect(qc.getQueryData(reuseKey)).toMatchObject({
        profile: { profile_ref: 'ppf_codex' },
      })
    },
  )

  it('sends no model and no effort when both are left on the tool default', async () => {
    const user = userEvent.setup()
    given(key())
    vi.spyOn(agentOpsApi, 'previewProfile').mockResolvedValue({
      reason: 'own_login',
      profile: {
        profile_ref: 'ppf_claude',
        driver: 'claude',
        environment_ref: 'xenv_1',
        state: 'active',
        local_environment: true,
        operable: true,
      },
    })
    vi.spyOn(agentOpsApi, 'profileModels').mockResolvedValue({
      profile_ref: 'ppf_claude',
      driver: 'claude',
      state: 'fresh',
      default_model: '',
      free_text: true,
      checked_at: '2026-10-12T10:00:00Z',
      refresh_interval_seconds: 120,
      models: [{ id: 'opus-5-5', is_default: true }],
    })
    wrap(<StartSessionForm />)
    await chooseTool(user, 'Claude Code')
    await user.click(screen.getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    const quick = launch.launchSession.mock.calls[0][0].quick
    expect(quick).not.toHaveProperty('model')
    expect(quick).not.toHaveProperty('effort')
  })

  it('asks for no profile and no catalog without the right to read profiles', async () => {
    auth.profiles = false
    given(key())
    const preview = vi.spyOn(agentOpsApi, 'previewProfile')
    const models = vi.spyOn(agentOpsApi, 'profileModels')
    wrap(<StartSessionForm />)
    await screen.findByRole('radiogroup', { name: 'Tool' })
    expect(await screen.findByRole('button', { name: 'Model' })).toBeVisible()
    expect(preview).not.toHaveBeenCalled()
    expect(models).not.toHaveBeenCalled()
  })

  it("drops the effort when the key's model goes back to a default that names none", async () => {
    const user = userEvent.setup()
    given(key({ default_model: null }))
    wrap(<StartSessionForm />)
    await chooseCodex(user)
    await user.click(await screen.findByRole('combobox', { name: 'Model' }))
    await user.click(await screen.findByRole('option', { name: 'gpt-a' }))
    await user.click(screen.getByLabelText('Effort'))
    await user.click(await screen.findByRole('option', { name: 'High' }))
    await user.click(screen.getByRole('combobox', { name: 'Model' }))
    await user.click(
      await screen.findByRole('option', { name: 'Codex default' }),
    )
    expect(screen.getByLabelText('Effort')).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
    expect(launch.launchSession.mock.calls[0][0].quick).not.toHaveProperty(
      'effort',
    )
  })

  it('offers the effort of the key model once one is chosen, and none before', async () => {
    const user = userEvent.setup()
    given(key({ default_model: null }), { model_required: true })
    wrap(<StartSessionForm />)
    await chooseCodex(user)
    await screen.findByRole('combobox', { name: 'Model' })
    expect(screen.getByLabelText('Effort')).toBeDisabled()
    await user.click(screen.getByRole('combobox', { name: 'Model' }))
    await user.click(await screen.findByRole('option', { name: 'gpt-a' }))
    expect(screen.getByLabelText('Effort')).toBeEnabled()
  })

  // ARCH.C3: the key's models come with the engine's answer, so a person who may start
  // sessions but not open Providers picks a model too, instead of a Start that fails for
  // want of one. Only the way to Providers stays behind its permission.
  it('offers the model choice without Providers access, but not the way to Providers', async () => {
    const user = userEvent.setup()
    auth.providers = false
    given(
      key({ default_model: null, models: [] }),
      { model_required: true },
      'grok',
    )
    wrap(<StartSessionForm />)
    await chooseTool(user, 'Grok Build')
    expect(
      await screen.findByRole('combobox', { name: 'Model' }),
    ).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Start' })).toBeDisabled()
    expect(screen.queryByRole('button', { name: 'Open Providers' })).toBeNull()
  })

  it('forgets a chosen model when the tool changes', async () => {
    const user = userEvent.setup()
    given(key())
    wrap(<StartSessionForm />)
    await chooseCodex(user)
    await user.click(await screen.findByRole('combobox', { name: 'Model' }))
    await user.click(await screen.findByRole('option', { name: 'gpt-a' }))
    await chooseTool(user, 'Claude Code')
    await chooseCodex(user)
    expect(
      await screen.findByRole('combobox', { name: 'Model' }),
    ).toHaveTextContent('Default (gpt-b)')
  })

  it("shows the engine's sentence and the way to Providers when the saved default is unavailable", async () => {
    const user = userEvent.setup()
    given(key())
    launch.launchSession.mockRejectedValue(
      new ApiError(
        409,
        'provider_default_model_unavailable',
        'The saved default model gpt-b is not available on Team key.',
      ),
    )
    wrap(<StartSessionForm />)
    await chooseCodex(user)
    await screen.findByRole('combobox', { name: 'Model' })
    await user.click(screen.getByRole('button', { name: 'Start' }))
    expect(
      await screen.findByText(/The saved default model gpt-b is not available/),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Open Providers' }))
    expect(navigate).toHaveBeenCalledWith({ to: '/providers' })
  })
})

//: Start is disabled while the chosen tool cannot start; the reason is the sentence
// under the tool choice, and Start must name it (first-hour run 37903242313).
describe('Start for a tool that cannot start yet', () => {
  it('is disabled and described by the not-ready sentence', async () => {
    const user = userEvent.setup()
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({
        claude: 'own_login',
        opencode: {
          code: 'tool_not_installed',
          message: 'Install OpenCode first, under AI tools.',
        },
      }),
    )
    wrap(<StartSessionForm />)
    await chooseTool(user, 'OpenCode')
    // Read Start again on each try: it remounts once the folder settles.
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Start' }),
      ).toHaveAccessibleDescription(
        /^Install OpenCode first, under AI tools\./,
      ),
    )
    expect(screen.getByRole('button', { name: 'Start' })).toBeDisabled()
  })
})
