// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Settings › Folders holds, beside the administrator's own «My files», those of the people who
// left (the engine lists an active person's to nobody else), so an administrator finds a
// leaver's and deregisters it: each is named after the person who owns it, and one the
// administrator only manages offers no Browse files, since its files are its owner's alone.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, expect, it, vi } from 'vitest'
import { fakeRouter } from '@/test/fake-router'
import { renderWithProviders, testUserPrincipal } from '@/test/intel'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)
const api = vi.hoisted(() => ({
  listWorkspaces: vi.fn(),
  deleteWorkspace: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, agentOpsApi: { ...(real.agentOpsApi as object), ...api } }
})

import type { WorkspaceDTO } from '@/lib/api/sessions/types'
import { useTenantStore } from '@/stores/tenant'
import { WorkspacesPanel } from './workspaces-panel'

function home(
  ref: string,
  owner: string,
  personal: 'own' | 'other',
): WorkspaceDTO {
  return {
    workspace_ref: ref,
    name: 'My files',
    root_path: `/var/lib/olivares/files/${ref}`,
    mount_mode: 'rw',
    max_read_bytes: 1024,
    dlp_mode: 'off',
    state: 'active',
    owner_name: owner,
    personal: true,
    personal_kind: personal,
    access: personal === 'own' ? 'work' : 'manage',
  }
}

beforeEach(() => {
  fakeRouter.reset('/workspaces')
  vi.clearAllMocks()
  useTenantStore.setState({ activeTenant: 't1' })
  api.listWorkspaces.mockResolvedValue({
    items: [
      home('ws_emma', 'Emma Carter', 'own'),
      home('ws_olivia', 'Olivia Hayes', 'other'),
      home('ws_sophia', 'Sophia Reed', 'other'),
    ],
    has_more: false,
  })
  api.deleteWorkspace.mockResolvedValue({ deleted: true })
})

it('lists the «My files» of people who left by their owner and deregisters one', async () => {
  renderWithProviders(<WorkspacesPanel />, {
    auth: { activeTenant: 't1', principal: testUserPrincipal('emma', 1) },
  })
  const rowOf = async (name: string) =>
    (await screen.findByText(name, { exact: true })).closest('tr')!
  const mine = await rowOf('My files')
  const olivia = await rowOf('My files · Olivia Hayes')
  const sophia = await rowOf('My files · Sophia Reed')
  expect(
    within(mine).getByRole('button', { name: 'Browse files' }),
  ).toBeVisible()
  for (const row of [olivia, sophia])
    expect(
      within(row).queryByRole('button', { name: 'Browse files' }),
    ).toBeNull()
  const user = userEvent.setup()
  await user.click(within(sophia).getByRole('button', { name: 'Deregister' }))
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('button', { name: 'Deregister' }))
  await waitFor(() =>
    expect(api.deleteWorkspace).toHaveBeenCalledWith(
      'ws_sophia',
      expect.objectContaining({ tenant: 't1' }),
    ),
  )
})

it('says a «My files» is listed because its person left, and that the files stay theirs', async () => {
  api.listWorkspaces.mockResolvedValue({
    items: [
      home('ws_emma', 'Emma Carter', 'own'),
      { ...home('ws_olivia', 'Olivia Hayes', 'other'), owner_left: true },
    ],
    has_more: false,
  })
  renderWithProviders(<WorkspacesPanel />, {
    auth: { activeTenant: 't1', principal: testUserPrincipal('emma', 1) },
  })
  const olivia = (
    await screen.findByText('My files · Olivia Hayes', { exact: true })
  ).closest('tr')!
  expect(
    within(olivia).getByText(
      'Left the organization. Listed to deregister; the files stay theirs.',
    ),
  ).toBeVisible()
  const mine = screen.getByText('My files', { exact: true }).closest('tr')!
  expect(within(mine).queryByText(/Left the organization/)).toBeNull()
})
