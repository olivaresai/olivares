// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Where a build mounts a Run on control, the node it picks goes with the Advanced handover
// (new-session-model.test.tsx and new-session-profile.test.tsx pin that an unset node is left
// out of it), and the session starts there in a new folder, never in one of this server. The
// control is a build-time seam, so this file mounts a stand-in for it.
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderWithProviders } from '@/test/intel'

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  useRouterState: () => '',
  useRouter: () => undefined,
}))
vi.mock('./api', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  signInApi: {
    status: (driver: string) =>
      Promise.resolve({ driver, installed: true, signed_in: true }),
  },
}))
// An edition can limit what a session may do, and Start waits for that limit. Here every
// permission is allowed.
vi.mock('@/features/agentops/permission-restriction', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  usePermissionRestriction: () => ({ allows: () => true }),
}))
vi.mock('@/features/extensions', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  RUN_ON_EXTENSION: ({ onChange }: { onChange: (node: string) => void }) => (
    <>
      <button type="button" onClick={() => onChange('node-remote')}>
        Pick node-remote
      </button>
      <button type="button" onClick={() => onChange('')}>
        Pick this server
      </button>
    </>
  ),
}))

import { useClientSettings } from '@/features/settings/preferences'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { useTenantStore } from '@/stores/tenant'
import { StartSessionForm } from './first-hour'
import { readinessOf, chooseTool } from './readiness.fixture'

const AUTH = {
  activeTenant: 'tnt-a',
  can: () => true,
  isSuperadmin: true,
}

beforeEach(() => {
  vi.restoreAllMocks()
  useTenantStore.setState({ activeTenant: 'tnt-a' })
})

describe('the Run on node in the Advanced handover', () => {
  it('goes with the tool for a tool on a key', async () => {
    const user = userEvent.setup()
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({
        claude: 'own_login',
        grok: 'own_login',
        opencode: 'own_login',
        codex: {
          provider: {
            provider_ref: 'prv-1',
            kind: 'openai',
            display_name: 'Team key',
            default_model: 'gpt-b',
            models: ['gpt-a', 'gpt-b'],
          },
        },
      }),
    )
    const onAdvanced = vi.fn()
    renderWithProviders(<StartSessionForm onAdvanced={onAdvanced} />, {
      auth: AUTH,
    })
    await chooseTool(user, 'Codex')
    await user.click(screen.getByRole('button', { name: 'Pick node-remote' }))
    await user.click(screen.getByRole('button', { name: 'More options' }))
    await user.click(
      await screen.findByRole('button', { name: 'Advanced launch options' }),
    )
    // No folder is registered here: the form's words and permission go with the node.
    expect(onAdvanced).toHaveBeenCalledExactlyOnceWith({
      driver: 'codex',
      runOn: 'node-remote',
      message: '',
      permission: 'editsAndCommands',
    })
  })

  it('goes with the sign-in the form shows', async () => {
    const user = userEvent.setup()
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({
        claude: 'own_login',
        grok: 'own_login',
        opencode: 'own_login',
        codex: 'own_login',
      }),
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
    const onAdvanced = vi.fn()
    renderWithProviders(<StartSessionForm onAdvanced={onAdvanced} />, {
      auth: AUTH,
    })
    await chooseTool(user, 'Claude Code')
    await user.click(screen.getByRole('button', { name: 'Pick node-remote' }))
    await user.click(screen.getByRole('button', { name: 'More options' }))
    await user.click(
      await screen.findByRole('button', { name: 'Advanced launch options' }),
    )
    expect(onAdvanced).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        driver: 'claude',
        profileRef: 'ppf_claude',
        runOn: 'node-remote',
      }),
    )
  })
})

// Real use: the folder stayed on «My files», and the engine refused the start, because a
// folder of this server does not exist on the node.
describe('the folder of a session that runs on a node', () => {
  const folder = (workspace_ref: string, name: string) => ({
    workspace_ref,
    name,
    root_path: `/srv/${workspace_ref}`,
    state: 'active',
  })

  it('is a new one there, and the folder chosen before is back with this server', async () => {
    const user = userEvent.setup()
    const defaults = {
      tool: '',
      account: '',
      model: '',
      effort: '',
      folder: 'ws_mine',
    }
    useClientSettings.setState({ sessionDefaults: defaults })
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({
        claude: 'own_login',
        grok: 'own_login',
        opencode: 'own_login',
        codex: 'own_login',
      }),
    )
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [],
      has_more: false,
    })
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue({
      items: [
        folder('ws_mine', 'My files'),
        folder('ws_payments', 'payments-api'),
      ],
      has_more: false,
    } as Awaited<ReturnType<typeof agentOpsApi.listWorkspaces>>)
    vi.spyOn(agentOpsApi, 'resolveProfile').mockResolvedValue({
      profile: { profile_ref: 'ppf_claude' },
    } as Awaited<ReturnType<typeof agentOpsApi.resolveProfile>>)
    const createRun = vi.spyOn(agentOpsApi, 'createRun').mockResolvedValue({
      run_ref: 'run_1',
      state: 'running',
    } as Awaited<ReturnType<typeof agentOpsApi.createRun>>)
    renderWithProviders(<StartSessionForm />, { auth: AUTH })
    await chooseTool(user, 'Claude Code')
    const picker = await screen.findByRole('combobox', { name: 'Folder' })
    expect(picker).toHaveTextContent('My files')
    await user.click(picker)
    await user.click(
      await screen.findByRole('option', { name: 'payments-api' }),
    )
    expect(picker).toHaveTextContent('payments-api')

    await user.click(screen.getByRole('button', { name: 'Pick node-remote' }))
    expect(picker).toHaveTextContent('A new folder for this session')
    await user.click(picker)
    expect(
      (await screen.findAllByRole('option')).map((o) => o.textContent),
    ).toEqual(['A new folder for this session'])
    await user.keyboard('{Escape}')

    await user.click(screen.getByRole('button', { name: 'Pick this server' }))
    expect(picker).toHaveTextContent('payments-api')

    await user.click(screen.getByRole('button', { name: 'Pick node-remote' }))
    await user.click(screen.getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(createRun).toHaveBeenCalledOnce())
    expect(createRun.mock.calls[0]![0]).toMatchObject({
      run_on: 'node-remote',
      workspace_ref: '',
      new_folder: true,
    })
    // The folder kept for the next start is one of this server: this start changes none.
    await waitFor(() =>
      expect(useClientSettings.getState().sessionDefaults).toMatchObject({
        tool: 'claude',
        folder: 'ws_mine',
      }),
    )
    useClientSettings.setState({ sessionDefaults: { ...defaults, folder: '' } })
  })
})
