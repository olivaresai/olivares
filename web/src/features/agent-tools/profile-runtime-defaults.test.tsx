// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The model and effort a profile's new sessions start on, in its runtime: chosen from the
// profile's live catalog, saved on the profile, withdrawn back to the tool's own, refused in
// the engine's words, and read as text by a person who may not change the profile.
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient } from '@/test/intel'
import './i18n'

const auth = vi.hoisted(() => ({
  isSuperadmin: false,
  can: (_permission: string): boolean => true,
  activeTenant: 't1' as string | null,
  principal: { kind: 'user', user_id: 'u1', aal: 1 },
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import type {
  ProfileModelCatalogDTO,
  ProviderAccountDTO,
} from '@/lib/api/sessions/types'
import { ApiError } from '@/lib/api/errors'
import { useTenantStore } from '@/stores/tenant'
import { ProfileRuntime, ProfileRuntimeSummary } from './profile-runtime'

const account = (
  over: Partial<ProviderAccountDTO> = {},
): ProviderAccountDTO => ({
  account_ref: 'ppf_x',
  name: 'codex-a',
  driver: 'codex',
  environment_ref: 'xenv_1',
  state: 'active',
  home_mode: 'managed',
  home_generation: 1,
  home_relative: '',
  isolation_level: 'shared',
  auth_source: 'provider_account_home',
  identity: '',
  identity_source: 'none',
  created_at: '2026-11-30T10:00:00Z',
  updated_at: '2026-11-30T10:00:00Z',
  ...over,
})

const codexCatalog = (
  over: Partial<ProfileModelCatalogDTO> = {},
): ProfileModelCatalogDTO => ({
  profile_ref: 'ppf_x',
  driver: 'codex',
  state: 'fresh',
  models: [
    {
      id: 'gpt-5.5-codex',
      display_name: 'GPT-5.5 Codex',
      is_default: true,
      effort_levels: ['medium', 'high'],
      default_effort: 'medium',
    },
    {
      id: 'gpt-5.4-mini',
      display_name: 'GPT-5.4 mini',
      effort_levels: ['low', 'medium'],
      default_effort: 'low',
    },
  ],
  default_model: 'gpt-5.5-codex',
  free_text: true,
  checked_at: '2026-11-30T10:00:00Z',
  refresh_interval_seconds: 120,
  ...over,
})

function mount(node: ReactNode) {
  return render(
    <QueryClientProvider client={createTestQueryClient()}>
      {node}
    </QueryClientProvider>,
  )
}

async function pickModel(
  user: ReturnType<typeof userEvent.setup>,
  runtime: HTMLElement,
  name: string,
) {
  await user.click(within(runtime).getByRole('button', { name: 'Model' }))
  const list = await screen.findByRole('listbox')
  await user.click(await within(list).findByText(name))
}

async function pickEffort(
  user: ReturnType<typeof userEvent.setup>,
  runtime: HTMLElement,
  name: string,
) {
  const effort = within(runtime).getByLabelText('Effort')
  await waitFor(() => expect(effort).toBeEnabled())
  await user.click(effort)
  await user.click(await screen.findByRole('option', { name }))
}

beforeEach(() => {
  vi.clearAllMocks()
  auth.isSuperadmin = false
  auth.can = () => true
  useTenantStore.setState({ activeTenant: 't1' })
  vi.spyOn(agentOpsApi, 'profileModels').mockResolvedValue(codexCatalog())
  vi.spyOn(agentOpsApi, 'patchProfile').mockResolvedValue({} as never)
})

describe("a profile's defaults for its new sessions", () => {
  it('saves the model and effort a Codex profile starts its new sessions on', async () => {
    const user = userEvent.setup()
    mount(<ProfileRuntime account={account()} />)
    const runtime = await screen.findByRole('region', { name: 'Runtime' })
    expect(within(runtime).getByText('New sessions start on')).toBeVisible()
    // The picker names the tool's own default: that is what "Default" saves back.
    await waitFor(() =>
      expect(
        within(runtime).getByRole('button', { name: 'Model' }),
      ).toHaveTextContent('Default (GPT-5.5 Codex)'),
    )
    expect(
      within(runtime).queryByRole('button', { name: 'Save model and effort' }),
    ).toBeNull()
    await pickModel(user, runtime, 'GPT-5.4 mini')
    await pickEffort(user, runtime, 'Low')
    await user.click(
      within(runtime).getByRole('button', { name: 'Save model and effort' }),
    )
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_x',
        { default_model: 'gpt-5.4-mini', default_effort: 'low' },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it("withdraws them back to the tool's own default", async () => {
    vi.mocked(agentOpsApi.profileModels).mockResolvedValue(
      codexCatalog({
        profile_default_model: 'gpt-5.4-mini',
        profile_default_effort: 'low',
      }),
    )
    const user = userEvent.setup()
    mount(
      <ProfileRuntime
        account={account({
          default_model: 'gpt-5.4-mini',
          default_effort: 'low',
        })}
      />,
    )
    const runtime = await screen.findByRole('region', { name: 'Runtime' })
    await waitFor(() =>
      expect(
        within(runtime).getByRole('button', { name: 'Model' }),
      ).toHaveTextContent('GPT-5.4 mini'),
    )
    // The tool's default, never the profile's own, even while the profile declares one.
    await pickModel(user, runtime, 'Default (GPT-5.5 Codex)')
    await user.click(
      within(runtime).getByRole('button', { name: 'Save model and effort' }),
    )
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_x',
        // An effort is a level of a model: one the tool's default does not take goes too.
        { default_model: '', default_effort: '' },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it("says the engine's refusal in its own words", async () => {
    vi.mocked(agentOpsApi.patchProfile).mockRejectedValueOnce(
      new ApiError(
        422,
        'unprocessable',
        'driver codex takes no effort at launch, so a default_effort would never be applied',
      ),
    )
    const user = userEvent.setup()
    mount(<ProfileRuntime account={account()} />)
    const runtime = await screen.findByRole('region', { name: 'Runtime' })
    await pickModel(user, runtime, 'GPT-5.4 mini')
    await user.click(
      within(runtime).getByRole('button', { name: 'Save model and effort' }),
    )
    expect(await within(runtime).findByRole('alert')).toHaveTextContent(
      'driver codex takes no effort at launch',
    )
  })

  // As the engine: who may only launch on a profile nobody owns does not change how it
  // launches (403), so its defaults are read there, and only its owner or an administrator
  // of the profiles changes them.
  it('shows the defaults of a shared profile as text to whoever may only launch on it', async () => {
    auth.can = (permission) => permission !== 'sessions:profile:admin'
    mount(
      <ProfileRuntime
        account={account({
          default_model: 'gpt-5.4-mini',
          default_effort: 'low',
        })}
      />,
    )
    const runtime = await screen.findByRole('region', { name: 'Runtime' })
    expect(within(runtime).getByText('New sessions start on')).toBeVisible()
    expect(within(runtime).getByText('gpt-5.4-mini')).toBeVisible()
    expect(within(runtime).getByText('Low')).toBeVisible()
    expect(within(runtime).queryByRole('button', { name: 'Model' })).toBeNull()
    expect(within(runtime).queryByLabelText('Effort')).toBeNull()
    expect(agentOpsApi.profileModels).not.toHaveBeenCalled()
  })

  it('lets the owner of a profile set its defaults without administering the profiles', async () => {
    auth.can = (permission) => permission !== 'sessions:profile:admin'
    const user = userEvent.setup()
    mount(<ProfileRuntime account={account({ owner_id: 'u1' })} />)
    const runtime = await screen.findByRole('region', { name: 'Runtime' })
    await pickModel(user, runtime, 'GPT-5.4 mini')
    await user.click(
      within(runtime).getByRole('button', { name: 'Save model and effort' }),
    )
    await waitFor(() =>
      expect(agentOpsApi.patchProfile).toHaveBeenCalledWith(
        'ppf_x',
        { default_model: 'gpt-5.4-mini', default_effort: '' },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('offers them on a Claude Code profile too, beside its own runtime', async () => {
    vi.mocked(agentOpsApi.profileModels).mockResolvedValue(
      codexCatalog({ driver: 'claude', profile_ref: 'ppf_b' }),
    )
    mount(
      <ProfileRuntime
        account={account({ account_ref: 'ppf_b', driver: 'claude' })}
      />,
    )
    const runtime = await screen.findByRole('region', { name: 'Runtime' })
    expect(within(runtime).getByText('New sessions start on')).toBeVisible()
    expect(
      within(runtime).getByRole('textbox', { name: 'Auto-compact after' }),
    ).toBeInTheDocument()
  })

  it('offers none for a tool whose launch takes no effort', () => {
    // Not an administrator of the organization either, who also lists the GPUs here.
    auth.can = (permission) => permission !== 'tenant:admin'
    mount(
      <ProfileRuntime
        account={account({ driver: 'gemini-cli', name: 'gemini-a' })}
      />,
    )
    expect(screen.queryByRole('region', { name: 'Runtime' })).toBeNull()
    expect(agentOpsApi.profileModels).not.toHaveBeenCalled()
  })

  it('reads them as text for a person who may read the profile and not change it', () => {
    const { rerender } = render(
      <ProfileRuntimeSummary
        account={account({
          default_model: 'gpt-5.4-mini',
          default_effort: 'low',
        })}
      />,
    )
    let runtime = screen.getByRole('region', { name: 'Runtime' })
    expect(within(runtime).getByText('gpt-5.4-mini')).toBeVisible()
    expect(within(runtime).getByText('Low')).toBeVisible()
    expect(within(runtime).queryByRole('button')).toBeNull()
    rerender(<ProfileRuntimeSummary account={account()} />)
    runtime = screen.getByRole('region', { name: 'Runtime' })
    expect(within(runtime).getByText('Model for new sessions')).toBeVisible()
    expect(within(runtime).getAllByText("The tool's default")).toHaveLength(2)
    expect(agentOpsApi.patchProfile).not.toHaveBeenCalled()
  })
})
