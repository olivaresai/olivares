// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    can: () => true,
    principal: { user_id: 'u1', aal: 1 },
  }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: {
    createRun: vi.fn(),
    getRun: vi.fn(),
    listWorkspaces: vi.fn(),
    listProfiles: vi.fn(),
    profileLaunchReadiness: vi.fn(),
    profileModels: vi.fn(),
    input: vi.fn(),
    inputText: vi.fn(),
  },
}))
// An edition can limit what a session may do, and Start waits for that limit. Here every
// permission is allowed.
vi.mock('@/features/agentops/permission-restriction', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  usePermissionRestriction: () => ({ allows: () => true }),
}))
// The Run on control is a build-time seam, so this file mounts a stand-in for it.
vi.mock('@/features/extensions', async (orig) => ({
  ...(await orig<typeof import('@/features/extensions')>()),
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
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock('@tanstack/react-router', async (orig) => ({
  ...(await orig<typeof import('@tanstack/react-router')>()),
  useNavigate: () => vi.fn(),
}))

import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { fixtureReadiness } from './launch-readiness.fixture'
import { RunCreateDialog } from './run-create-dialog'
import type { ProviderProfileDTO } from '@/lib/api/sessions/types'

const homeA: ProviderProfileDTO = {
  profile_ref: 'ppf_a',
  driver: 'claude',
  environment_ref: 'xenv_1',
  display_name: 'Home A',
  state: 'active',
  local_environment: true,
  operable: true,
}

const PAGE = 'https://github.com/acme/widgets/issues/17'
const FIELD = 'GitHub issue or pull request'

function wrap() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <RunCreateDialog open onOpenChange={vi.fn()} />
    </QueryClientProvider>,
  )
}

const posted = () =>
  vi.mocked(agentOpsApi.createRun).mock.calls[0][0] as unknown as Record<
    string,
    unknown
  >

async function openAdvanced(user: ReturnType<typeof userEvent.setup>) {
  const toggle = await screen.findByRole('button', { name: 'Advanced options' })
  if (toggle.getAttribute('aria-expanded') !== 'true') await user.click(toggle)
  expect(
    await screen.findByText('Local requirements checked'),
  ).toBeInTheDocument()
}

async function chooseFolder(user: ReturnType<typeof userEvent.setup>) {
  await openAdvanced(user)
  await user.click(screen.getByLabelText('Folder'))
  await user.click(
    await screen.findByRole('option', { name: /Project folder/ }),
  )
}

const worktree = () =>
  screen.queryByRole('checkbox', { name: 'Work in a new git worktree' })
const page = () => screen.queryByRole('textbox', { name: FIELD })

beforeEach(() => {
  vi.clearAllMocks()
  useSessionStore.setState({ credentialGeneration: 1 })
  useTenantStore.setState({ activeTenant: 't1' })
  vi.mocked(agentOpsApi.listWorkspaces).mockResolvedValue({
    items: [
      {
        workspace_ref: 'folder-a',
        name: 'Project folder',
        state: 'active',
        root_path: '/project',
        mount_mode: 'rw',
        max_read_bytes: 1024,
        dlp_mode: 'off',
      },
    ],
    has_more: false,
  })
  vi.mocked(agentOpsApi.listProfiles).mockResolvedValue({
    items: [homeA],
    has_more: false,
  })
  vi.mocked(agentOpsApi.profileLaunchReadiness).mockImplementation(
    async (ref: string) => fixtureReadiness({ profile_ref: ref }),
  )
  vi.mocked(agentOpsApi.createRun).mockResolvedValue({
    run_ref: 'run_1',
    provider_driver: 'claude',
  } as never)
  vi.mocked(agentOpsApi.input).mockResolvedValue({ accepted: true } as never)
})

// Real use: a session that runs on a node was refused, because the form still sent a folder of
// this server.
describe('RunCreateDialog — a session that runs on a node', () => {
  it('takes no folder, worktree or page of this server, and brings them back with it', async () => {
    const user = userEvent.setup()
    wrap()
    await chooseFolder(user)
    await user.click(worktree()!)
    await user.type(page()!, PAGE)

    await user.click(screen.getByRole('button', { name: 'Pick node-remote' }))
    const folder = screen.getByLabelText('Folder')
    expect(folder).toHaveTextContent('A new folder for this session')
    expect(worktree()).toBeNull()
    expect(page()).toBeNull()
    await user.click(folder)
    expect(
      (await screen.findAllByRole('option')).map((o) => o.textContent),
    ).toEqual(['A new folder for this session'])
    await user.keyboard('{Enter}')

    await user.click(screen.getByRole('button', { name: 'Pick this server' }))
    expect(folder).toHaveTextContent(/Project folder/)
    expect(worktree()).toBeChecked()
    expect(page()).toHaveValue(PAGE)

    await user.click(screen.getByRole('button', { name: 'Pick node-remote' }))
    await user.click(screen.getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(agentOpsApi.createRun).toHaveBeenCalledOnce())
    expect(posted()).toMatchObject({ run_on: 'node-remote', workspace_ref: '' })
    expect(posted()).not.toHaveProperty('worktree')
    expect(posted()).not.toHaveProperty('source_url')
  })
})
