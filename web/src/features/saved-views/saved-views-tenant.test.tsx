// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A saved view belongs to one tenant: it can be shared with that tenant's members.
// A save or a delete paused offline and resumed after a tenant switch must still
// go out under the tenant it was asked in: the client pins the active tenant when
// the request STARTS, so the tenant has to travel with the mutation's variables.
// The list it refreshes is that tenant's too.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { onlineManager } from '@tanstack/react-query'
import {
  act,
  createTestQueryClient,
  renderIntel,
  screen,
  userEvent,
  waitFor,
} from '@/test/intel'
import type { SavedView } from './types'

let activeTenant: string | null = 't1'
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant,
    activeRole: 'editor',
    confinedWorkspace: null,
    isSuperadmin: false,
    can: () => true,
  }),
}))

const api = vi.hoisted(() => ({
  list: vi.fn(),
  create: vi.fn(),
  delete: vi.fn(),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, savedViewsApi: { ...actual.savedViewsApi, ...api } }
})

const { SavedViewsMenu } = await import('./saved-views-menu')
const { savedViewsKeys } = await import('./api')

const mine: SavedView = {
  id: 'view-mine',
  feature_id: 'audit',
  name: 'My investigation',
  params: { actor: 'user:alice' },
  owner: 'user:alice',
  shared: false,
  mine: true,
  created_at: '2026-07-24T10:00:00Z',
  updated_at: '2026-07-24T10:00:00Z',
}

const menu = (
  <SavedViewsMenu
    featureId="audit"
    params={{ actor: 'user:alice' }}
    onApply={() => {}}
  />
)

beforeEach(() => {
  vi.clearAllMocks()
  activeTenant = 't1'
  onlineManager.setOnline(true)
  api.list.mockResolvedValue({ items: [mine] })
  api.create.mockResolvedValue(mine)
  api.delete.mockResolvedValue(undefined)
})

describe('a paused saved-view write', () => {
  it('saves in the tenant that started it after a tenant switch', async () => {
    const user = userEvent.setup()
    const queryClient = createTestQueryClient()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const view = renderIntel(menu, { queryClient })
    await user.click(await screen.findByRole('button', { name: 'Saved views' }))
    await user.click(
      await screen.findByRole('menuitem', { name: 'Save current view…' }),
    )
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'Hunt')

    onlineManager.setOnline(false)
    await user.click(screen.getByRole('button', { name: 'Save view' }))
    expect(api.create).not.toHaveBeenCalled()

    activeTenant = 't2'
    view.rerender(menu)
    act(() => onlineManager.setOnline(true))

    await waitFor(() =>
      expect(api.create).toHaveBeenCalledWith(
        {
          feature_id: 'audit',
          name: 'Hunt',
          params: { actor: 'user:alice' },
          shared: false,
        },
        { tenant: 't1' },
      ),
    )
    await waitFor(() =>
      expect(invalidate).toHaveBeenCalledWith({
        queryKey: savedViewsKeys.list('t1', 'audit'),
      }),
    )
    expect(invalidate).not.toHaveBeenCalledWith({
      queryKey: savedViewsKeys.list('t2', 'audit'),
    })
  })

  it('deletes in the tenant that started it after a tenant switch', async () => {
    const user = userEvent.setup()
    const queryClient = createTestQueryClient()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const view = renderIntel(menu, { queryClient })
    await user.click(await screen.findByRole('button', { name: 'Saved views' }))
    await user.click(
      await screen.findByRole('menuitem', {
        name: 'Delete saved view My investigation',
      }),
    )
    await screen.findByRole('heading', { name: 'Delete saved view?' })

    onlineManager.setOnline(false)
    await user.click(screen.getByRole('button', { name: 'Delete view' }))
    expect(api.delete).not.toHaveBeenCalled()

    activeTenant = 't2'
    view.rerender(menu)
    act(() => onlineManager.setOnline(true))

    await waitFor(() =>
      expect(api.delete).toHaveBeenCalledWith('view-mine', { tenant: 't1' }),
    )
    await waitFor(() =>
      expect(invalidate).toHaveBeenCalledWith({
        queryKey: savedViewsKeys.list('t1', 'audit'),
      }),
    )
    expect(invalidate).not.toHaveBeenCalledWith({
      queryKey: savedViewsKeys.list('t2', 'audit'),
    })
  })
})
