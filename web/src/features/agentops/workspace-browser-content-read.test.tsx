// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A person who may list a folder but not read its files (sessions:workspace-content:read)
// sees the files and is offered no read that would answer 403:
// opening a file reads nothing and says why, and no download is offered.
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, expect, it, vi } from 'vitest'
import { createTestQueryClient } from '@/test/intel'
import { fakeRouter } from '@/test/fake-router'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    can: (permission: string) =>
      permission !== 'sessions:workspace-content:read',
  }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: {
    listFiles: vi.fn(),
    listWorkspaces: vi.fn(),
    getWorkspace: vi.fn(),
    readFile: vi.fn(),
    writeFile: vi.fn(),
    statFile: vi.fn(),
  },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import type { WorkspaceDTO } from '@/lib/api/sessions/types'
import { WorkspaceBrowser } from './workspace-browser'

const workspace: WorkspaceDTO = {
  workspace_ref: 'ws_1',
  name: 'repo',
  root_path: '/srv/repo',
  mount_mode: 'rw',
  max_read_bytes: 1 << 20,
  dlp_mode: 'off',
  state: 'active',
}

beforeEach(() => {
  fakeRouter.reset('/workspaces')
  vi.clearAllMocks()
  vi.mocked(agentOpsApi.listFiles).mockImplementation(async (_ws, params) => ({
    path: params?.path ?? '',
    has_more: false,
    entries: [
      {
        name: 'docs',
        path: 'docs',
        type: 'dir',
        size: 0,
        mode: '0755',
        mtime: '2026-10-24T10:00:00Z',
      },
      {
        name: 'README.md',
        path: 'README.md',
        type: 'file',
        size: 10,
        mode: '0644',
        mtime: '2026-10-24T10:00:00Z',
      },
    ],
  }))
})

it('lists the folder, reads no file and offers no download without the content read', async () => {
  const qc = createTestQueryClient()
  render(
    <QueryClientProvider client={qc}>
      <WorkspaceBrowser workspace={workspace} />
    </QueryClientProvider>,
  )
  const user = userEvent.setup()
  await user.click(await screen.findByText('README.md'))
  expect(
    await screen.findByText(/can see this folder's files but not open them/),
  ).toBeInTheDocument()
  expect(agentOpsApi.readFile).not.toHaveBeenCalled()
  expect(screen.queryByRole('button', { name: /^Download/ })).toBeNull()
  expect(screen.queryByRole('checkbox')).toBeNull()
})
