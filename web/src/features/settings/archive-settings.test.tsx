// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Settings › Archive: archived sessions have a home. It lists them (the engine's
// archived filter, in the person's organization), restores one and deletes one, and
// every write lands in the organization that asked for it, even after a switch.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query'
import i18n from 'i18next'
import type { RunDTO } from '@/lib/api/sessions/types'

let activeTenant: string | null = 't1'
let perms = new Set([
  'sessions:run:read',
  'sessions:run:write',
  'sessions:run:admin',
])
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant, can: (p: string) => perms.has(p) }),
}))

const listRuns = vi.fn()
const unarchive = vi.fn()
const cleanup = vi.fn()
const deleteRun = vi.fn()
vi.mock('@/lib/api/sessions/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/sessions/api')>()
  return {
    ...actual,
    agentOpsApi: {
      ...actual.agentOpsApi,
      listRuns: (...a: unknown[]) => listRuns(...a),
      unarchive: (...a: unknown[]) => unarchive(...a),
      cleanup: (...a: unknown[]) => cleanup(...a),
      deleteRun: (...a: unknown[]) => deleteRun(...a),
    },
  }
})

const { ArchiveSettings } = await import('./archive-settings')

const run = (ref: string, over: Partial<RunDTO> = {}) =>
  ({
    run_ref: ref,
    name: `Session ${ref}`,
    state: 'stopped',
    transport: 'stream-json',
    archived_at: '2026-11-10T10:00:00Z',
    ...over,
  }) as unknown as RunDTO

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const tree = () => (
    <QueryClientProvider client={qc}>
      <ArchiveSettings />
    </QueryClientProvider>
  )
  return { ...render(tree()), tree, qc }
}

beforeEach(async () => {
  await i18n.changeLanguage('en')
  activeTenant = 't1'
  perms = new Set([
    'sessions:run:read',
    'sessions:run:write',
    'sessions:run:admin',
  ])
  onlineManager.setOnline(true)
  listRuns.mockReset().mockResolvedValue({
    items: [
      run('run-old', { archived_at: '2026-11-01T10:00:00Z' }),
      run('run-new', { archived_at: '2026-11-12T10:00:00Z' }),
    ],
    has_more: false,
  })
  unarchive.mockReset().mockResolvedValue(run('run-new'))
  cleanup.mockReset().mockResolvedValue(run('run-new', { state: 'cleaned' }))
  deleteRun.mockReset().mockResolvedValue({ deleted: true })
})

describe('Settings › Archive', () => {
  it('lists the archived sessions of this organization, newest archive first', async () => {
    mount()
    const list = await screen.findByLabelText('Archive')
    expect(
      within(list)
        .getAllByText(/^Session /)
        .map((n) => n.textContent),
    ).toEqual(['Session run-new', 'Session run-old'])
    expect(listRuns).toHaveBeenCalledWith(
      { archived: 'true', pagination: 'cursor', limit: 100 },
      expect.objectContaining({ tenant: 't1' }),
    )
  })

  it('restores a session in the organization that asked', async () => {
    const user = userEvent.setup()
    mount()
    await user.click(
      await screen.findByRole('button', { name: 'Restore Session run-new' }),
    )
    await waitFor(() =>
      expect(unarchive).toHaveBeenCalledWith('run-new', { tenant: 't1' }),
    )
  })

  it('keeps the organization of a restore paused offline across a switch', async () => {
    const user = userEvent.setup()
    const view = mount()
    const restore = await screen.findByRole('button', {
      name: 'Restore Session run-new',
    })
    onlineManager.setOnline(false)
    await user.click(restore)
    expect(unarchive).not.toHaveBeenCalled()
    activeTenant = 't2'
    view.rerender(view.tree())
    act(() => onlineManager.setOnline(true))
    await waitFor(() =>
      expect(unarchive).toHaveBeenCalledWith('run-new', { tenant: 't1' }),
    )
  })

  it('deletes a session through the confirmation, in the organization that asked', async () => {
    const user = userEvent.setup()
    mount()
    await user.click(
      await screen.findByRole('button', { name: 'Delete Session run-new' }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(deleteRun).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    await waitFor(() =>
      expect(deleteRun).toHaveBeenCalledWith('run-new', { tenant: 't1' }),
    )
    expect(cleanup).toHaveBeenCalledWith('run-new', false, { tenant: 't1' })
  })

  it('keeps the organization of a delete paused offline across a switch', async () => {
    const user = userEvent.setup()
    const view = mount()
    await user.click(
      await screen.findByRole('button', { name: 'Delete Session run-new' }),
    )
    const dialog = await screen.findByRole('dialog')
    onlineManager.setOnline(false)
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    expect(cleanup).not.toHaveBeenCalled()
    activeTenant = 't2'
    view.rerender(view.tree())
    act(() => onlineManager.setOnline(true))
    await waitFor(() =>
      expect(deleteRun).toHaveBeenCalledWith('run-new', { tenant: 't1' }),
    )
    expect(cleanup).toHaveBeenCalledWith('run-new', false, { tenant: 't1' })
  })

  it('refreshes the lists of the organization a delete was asked in', async () => {
    const user = userEvent.setup()
    const view = mount()
    const refresh = vi.spyOn(view.qc, 'invalidateQueries')
    await user.click(
      await screen.findByRole('button', { name: 'Delete Session run-new' }),
    )
    const dialog = await screen.findByRole('dialog')
    onlineManager.setOnline(false)
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    activeTenant = 't2'
    view.rerender(view.tree())
    act(() => onlineManager.setOnline(true))
    await waitFor(() =>
      expect(refresh).toHaveBeenCalledWith({ queryKey: ['agentops', 't1'] }),
    )
    expect(refresh).not.toHaveBeenCalledWith({
      queryKey: ['agentops', 't2'],
    })
  })

  it('offers Restore and Delete only to who may do them', async () => {
    perms = new Set(['sessions:run:read'])
    mount()
    expect(await screen.findByText('Session run-new')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Restore/ })).toBeNull()
    expect(screen.queryByRole('button', { name: /^Delete/ })).toBeNull()
  })

  it('says when nothing is archived', async () => {
    listRuns.mockResolvedValue({ items: [], has_more: false })
    mount()
    expect(await screen.findByText(/Nothing is archived/)).toBeInTheDocument()
  })

  it('reads the next page of the archive on Show more', async () => {
    const user = userEvent.setup()
    listRuns
      .mockResolvedValueOnce({
        items: [run('run-a')],
        has_more: true,
        cursor: 'c1',
      })
      .mockResolvedValueOnce({ items: [run('run-b')], has_more: false })
    mount()
    await user.click(await screen.findByRole('button', { name: 'Show more' }))
    expect(await screen.findByText('Session run-b')).toBeInTheDocument()
    expect(listRuns).toHaveBeenLastCalledWith(
      { archived: 'true', pagination: 'cursor', limit: 100, cursor: 'c1' },
      expect.objectContaining({ tenant: 't1' }),
    )
    expect(
      screen.queryByRole('button', { name: 'Show more' }),
    ).not.toBeInTheDocument()
  })
})
