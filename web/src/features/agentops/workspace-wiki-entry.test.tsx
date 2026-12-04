// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { renderWithProviders } from '@/test/intel'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'
import { fakeRouter } from '@/test/fake-router'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: {
    listWorkspaces: async () => ({
      items: [
        {
          workspace_ref: 'ws_1',
          name: 'Research',
          root_path: '/srv/research',
          mount_mode: 'rw',
          state: 'active',
        },
      ],
      has_more: false,
    }),
    getWorkspace: async () => ({ read_only_folders: [] }),
    listFiles: async () => ({ entries: [], has_more: false }),
  },
}))
import { WorkspacesPanel } from './workspaces-panel'

it('offers Wiki beside Files when a registered workspace opens', async () => {
  fakeRouter.reset('/workspaces')
  renderWithProviders(<WorkspacesPanel />, {
    auth: {
      activeTenant: 't1',
      can: (permission) => permission === 'sessions:workspace:read',
    },
  })
  await userEvent
    .setup()
    .click(await screen.findByRole('button', { name: 'Browse files' }))
  expect(await screen.findByRole('tab', { name: 'Wiki' })).toBeInTheDocument()
  expect(screen.getByRole('tab', { name: 'Files' })).toHaveAttribute(
    'aria-selected',
    'true',
  )
})
