// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const granted = vi.hoisted(() => ({ denied: new Set<string>() }))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
  Toaster: () => null,
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: {
    getWorkspaceRemote: vi.fn(),
    setWorkspaceRemote: vi.fn(),
    deleteWorkspaceRemote: vi.fn(),
  },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import type { WorkspaceDTO } from '@/lib/api/sessions/types'
import { ApiError } from '@/lib/api/errors'
import {
  createTestQueryClient,
  renderWithProviders,
  testUserPrincipal,
} from '@/test/intel'
import { readAgain } from '@/test/read-again'
import { FolderRemoteDialog } from './folder-remote'

const BOOKS: WorkspaceDTO = {
  workspace_ref: 'ws-books',
  name: 'books',
  root_path: '/srv/books',
  mount_mode: 'rw',
  max_read_bytes: 1 << 20,
  dlp_mode: 'off',
  state: 'active',
}

// The signed-in person, through the real auth context: what they may do is what granted allows.
function show(queryClient = createTestQueryClient()) {
  renderWithProviders(
    <FolderRemoteDialog tenant="t1" folder={BOOKS} onClose={() => {}} />,
    {
      queryClient,
      auth: {
        activeTenant: 't1',
        can: (permission: string) => !granted.denied.has(permission),
        principal: testUserPrincipal('u-folder', 1),
      },
    },
  )
}

beforeEach(() => {
  granted.denied.clear()
  vi.clearAllMocks()
})

describe("a folder's own remote", () => {
  it('lets its registrar set it, with a token that is not shown again', async () => {
    vi.mocked(agentOpsApi.getWorkspaceRemote).mockResolvedValue({
      workspace_ref: 'ws-books',
      pull_requests: false,
      can_set: true,
    })
    vi.mocked(agentOpsApi.setWorkspaceRemote).mockResolvedValue({
      workspace_ref: 'ws-books',
      remote: 'https://git.brezo.test/team/books.git',
      kind: 'gitea',
      base: 'main',
      pull_requests: true,
      can_set: true,
    })
    const user = userEvent.setup()
    show()
    const dialog = await screen.findByRole('dialog')
    const initialSave = await within(dialog).findByRole('button', {
      name: 'Save',
    })
    expect(initialSave).toBeDisabled()
    expect(initialSave).toHaveAccessibleDescription(
      'Enter a repository URL and a token to save the remote.',
    )
    await user.type(
      await within(dialog).findByLabelText('Repository'),
      'https://git.brezo.test/team/books.git',
    )
    const missingTokenSave = within(dialog).getByRole('button', {
      name: 'Save',
    })
    expect(missingTokenSave).toBeDisabled()
    expect(missingTokenSave).toHaveAccessibleDescription(
      'Enter a token to save the remote.',
    )
    const token = within(dialog).getByLabelText('Token')
    expect(token).toHaveAttribute('type', 'password')
    await user.type(token, 'glpat-secret')
    const readySave = within(dialog).getByRole('button', { name: 'Save' })
    expect(readySave).toBeEnabled()
    expect(readySave).not.toHaveAttribute('aria-describedby')
    await user.click(readySave)
    await waitFor(() =>
      expect(agentOpsApi.setWorkspaceRemote).toHaveBeenCalledWith(
        'ws-books',
        {
          remote: 'https://git.brezo.test/team/books.git',
          kind: 'gitea',
          base: 'main',
          credential: 'glpat-secret',
        },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('keeps what is typed when the remote cannot be read again for the moment', async () => {
    vi.mocked(agentOpsApi.getWorkspaceRemote).mockResolvedValue({
      workspace_ref: 'ws-books',
      pull_requests: false,
      can_set: true,
    })
    const client = createTestQueryClient()
    show(client)
    await userEvent.type(
      await screen.findByLabelText('Repository'),
      'https://git.brezo.test/team/books.git',
    )
    vi.mocked(agentOpsApi.getWorkspaceRemote).mockRejectedValue(
      new ApiError(503, 'unavailable', 'Restarting'),
    )
    await readAgain(client)
    expect(screen.getByLabelText('Repository')).toHaveValue(
      'https://git.brezo.test/team/books.git',
    )
  })

  it('shows another person where the folder publishes, and nothing to change', async () => {
    granted.denied.add('sessions:workspace:admin')
    vi.mocked(agentOpsApi.getWorkspaceRemote).mockResolvedValue({
      workspace_ref: 'ws-books',
      remote: 'https://git.brezo.test/team/books.git',
      kind: 'git',
      base: 'main',
      pull_requests: false,
      can_set: false,
    })
    show()
    expect(
      await screen.findByText(
        'That server takes the push only; no pull request is opened.',
      ),
    ).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Change' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Remove' })).toBeNull()
    expect(screen.queryByLabelText('Token')).toBeNull()
  })

  it('lets an administrator of folders remove any folder remote', async () => {
    vi.mocked(agentOpsApi.getWorkspaceRemote).mockResolvedValue({
      workspace_ref: 'ws-books',
      remote: 'https://github.com/ivan/notes.git',
      kind: 'github',
      base: 'main',
      pull_requests: true,
      can_set: false,
    })
    vi.mocked(agentOpsApi.deleteWorkspaceRemote).mockResolvedValue({
      workspace_ref: 'ws-books',
      pull_requests: false,
      can_set: false,
    })
    const user = userEvent.setup()
    show()
    await user.click(await screen.findByRole('button', { name: 'Remove' }))
    await waitFor(() =>
      expect(agentOpsApi.deleteWorkspaceRemote).toHaveBeenCalledWith(
        'ws-books',
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
    expect(screen.queryByRole('button', { name: 'Change' })).toBeNull()
  })
})
