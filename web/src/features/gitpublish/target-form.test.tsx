// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { beforeEach, expect, it, vi } from 'vitest'
import {
  act,
  renderIntel,
  screen,
  testUserPrincipal,
  userEvent,
  waitFor,
} from '@/test/intel'
import { ApiError } from '@/lib/api/errors'
import { useStepUpStore } from '@/stores/step-up'
import { gitpublishApi } from './api'
import { TargetFormDialog } from './target-form'
import type { PublicationTarget } from './types'

// An administrator of tenant-1 at the step-up a forge write asks, through the real auth context.
const auth = {
  activeTenant: 'tenant-1',
  principal: testUserPrincipal('admin-1', 3),
}

const made: PublicationTarget = {
  id: 'tg-9',
  workspace_id: 'ws-1',
  host: 'forgejo',
  push_prefix: 'agents/',
  merge_bases: ['main'],
  version: 1,
}

beforeEach(() => {
  vi.restoreAllMocks()
})

// The administrator picks the forge an administrator approved and its repository by
// name; the ids the engine takes are shown and sent, never typed by hand.
it('creates a target from the bindings approved for the workspace', async () => {
  const list = vi.spyOn(gitpublishApi, 'bindings').mockResolvedValue({
    items: [
      {
        id: '01a1f833-2682-7e33-b360-e02e52824f30',
        name: 'forge',
        host: 'forgejo',
        owner: 'larkspur',
        repositories: [
          {
            id: '01a1f833-2682-7e33-b360-e02e52824f30:larkspur/finance-reports',
            repository: 'larkspur/finance-reports',
          },
        ],
      },
    ],
  })
  const create = vi.spyOn(gitpublishApi, 'createTarget').mockResolvedValue(made)
  const user = userEvent.setup()
  renderIntel(<TargetFormDialog workspaceId="ws-1" onClose={() => {}} />, {
    auth,
  })
  await waitFor(() => expect(list).toHaveBeenCalledWith('ws-1'))
  const [credential, repository] = await screen.findAllByRole('combobox')
  await user.click(credential!)
  await user.click(
    await screen.findByRole('option', {
      name: /forge · forgejo · 01a1f833-2682-7e33-b360-e02e52824f30/,
    }),
  )
  // Its one repository is chosen with it, its id in view.
  expect(repository).toHaveTextContent(
    'larkspur/finance-reports · 01a1f833-2682-7e33-b360-e02e52824f30:larkspur/finance-reports',
  )
  await user.type(screen.getByPlaceholderText('agents/'), 'agents/')
  await user.click(screen.getByRole('button', { name: 'Create target' }))
  await waitFor(() => expect(create).toHaveBeenCalled())
  expect(create.mock.calls[0]![0]).toEqual({
    workspace_id: 'ws-1',
    credential_binding_id: '01a1f833-2682-7e33-b360-e02e52824f30',
    repository_binding_id:
      '01a1f833-2682-7e33-b360-e02e52824f30:larkspur/finance-reports',
    push_prefix: 'agents/',
    merge_bases: [],
  })
})

it('says how a Git host is approved when none is', async () => {
  vi.spyOn(gitpublishApi, 'bindings').mockResolvedValue({ items: [] })
  renderIntel(<TargetFormDialog workspaceId="ws-1" onClose={() => {}} />, {
    auth,
  })
  expect(
    await screen.findByText(/No Git host is approved for this workspace/),
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Create target' })).toBeDisabled()
})

it('keeps the typed ids when the engine cannot list the bindings', async () => {
  vi.spyOn(gitpublishApi, 'bindings').mockRejectedValue(
    new ApiError(503, 'authority_unavailable', 'authority_unavailable'),
  )
  renderIntel(<TargetFormDialog workspaceId="ws-1" onClose={() => {}} />, {
    auth,
  })
  await waitFor(() =>
    expect(screen.getAllByRole('textbox').length).toBeGreaterThanOrEqual(3),
  )
  expect(screen.queryByRole('combobox')).toBeNull()
})

// No workspace chosen yet: the form offers the choice, instead of sending the
// administrator to a menu that has none.
it('lets the administrator choose the workspace of a new target', async () => {
  const consoleModule = await import('@/features/console/api')
  vi.spyOn(consoleModule.consoleApi, 'listWorkspaces').mockResolvedValue({
    items: [
      { id: 'ws-1', name: 'Default' },
      { id: 'ws-2', name: 'Research' },
    ],
  } as never)
  const list = vi.spyOn(gitpublishApi, 'bindings').mockResolvedValue({
    items: [],
  })
  const user = userEvent.setup()
  renderIntel(<TargetFormDialog onClose={() => {}} />, { auth })
  const picker = await screen.findByRole('combobox', { name: 'Workspace' })
  expect(list).not.toHaveBeenCalled()
  expect(
    screen.queryByText(/No Git host is approved for this workspace/),
  ).toBeNull()
  await user.click(picker)
  await user.click(await screen.findByRole('option', { name: 'Research' }))
  await waitFor(() => expect(list).toHaveBeenCalledWith('ws-2'))
  expect(
    await screen.findByText(/No Git host is approved for this workspace/),
  ).toBeVisible()
})

// The target is read again while the administrator confirms it is them. The save still names the
// version it was pressed on, so the engine refuses it instead of losing what somebody else saved.
it('sends the version that was pressed when the extra check ends after another save', async () => {
  vi.spyOn(gitpublishApi, 'bindings').mockResolvedValue({ items: [] })
  const update = vi
    .spyOn(gitpublishApi, 'updateTarget')
    .mockRejectedValueOnce(new ApiError(403, 'step_up_required', 'Confirm.'))
    .mockRejectedValueOnce(new ApiError(409, 'conflict', 'conflict'))
  const user = userEvent.setup()
  const form = renderIntel(
    <TargetFormDialog target={made} onClose={() => {}} />,
    { auth },
  )
  await user.click(await screen.findByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(useStepUpStore.getState().request?.retry).toBeTypeOf('function'),
  )
  form.rerender(
    <TargetFormDialog
      target={{ ...made, merge_bases: ['main', 'release'], version: 2 }}
      onClose={() => {}}
    />,
  )
  act(() => useStepUpStore.getState().request?.retry?.())
  await waitFor(() => expect(update).toHaveBeenCalledTimes(2))
  expect(update.mock.calls.map(([, body]) => body.expected_version)).toEqual([
    1, 1,
  ])
})

// Somebody else saved while the form was open and the sheet behind has read it. The fields are
// still the older ones, so the save names the version they came from and the engine refuses it.
it('sends the version the form was opened with, not a newer one read behind it', async () => {
  vi.spyOn(gitpublishApi, 'bindings').mockResolvedValue({ items: [] })
  const update = vi
    .spyOn(gitpublishApi, 'updateTarget')
    .mockRejectedValue(new ApiError(409, 'conflict', 'conflict'))
  const user = userEvent.setup()
  const form = renderIntel(
    <TargetFormDialog target={made} onClose={() => {}} />,
    { auth },
  )
  await screen.findByRole('button', { name: 'Save changes' })
  form.rerender(
    <TargetFormDialog
      target={{ ...made, merge_bases: ['main', 'release'], version: 2 }}
      onClose={() => {}}
    />,
  )
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
  expect(update.mock.calls[0]![1]).toMatchObject({
    expected_version: 1,
    merge_bases: ['main'],
  })
})
