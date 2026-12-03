// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Releasing a session that has a git worktree: the engine removes the worktree and its
// branch by itself when the branch is merged and the worktree is clean, and refuses
// otherwise. The release dialog offers the person's confirmation to discard unmerged or
// uncommitted work, only for a session that has a worktree, and unticked it sends the
// release the engine has always accepted.
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const auth = vi.hoisted(() => ({ tenant: 't1' as string | null }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: auth.tenant, can: () => true }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: {
    cleanup: vi.fn(),
    deleteRun: vi.fn(),
    stop: vi.fn(),
    resume: vi.fn(),
  },
}))
vi.mock('@/features/agentops/turn-interrupt', () => ({
  useTurnInterrupt: () => ({
    offered: false,
    allowed: false,
    pending: false,
    fenceUnavailable: false,
    interrupt: vi.fn(),
  }),
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import type { RunDTO } from '@/lib/api/sessions/types'
import type { Capability } from './provenance'
import { RunActions } from './run-actions'

const caps: Capability[] = [
  { id: 'cleanup', available: true },
  { id: 'delete', available: true },
]
const stopped = {
  run_ref: 'run_1',
  state: 'stopped',
  transport: 'stream-json',
} as unknown as RunDTO
const withWorktree = { ...stopped, worktree_branch: 'olivares/ab12cd34' }

function show(run: RunDTO) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <RunActions run={run} caps={caps} onClose={vi.fn()} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  auth.tenant = 't1'
  vi.clearAllMocks()
  vi.mocked(agentOpsApi.cleanup).mockResolvedValue({} as never)
  vi.mocked(agentOpsApi.deleteRun).mockResolvedValue({ deleted: true })
})

async function openCleanup(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: 'Clean up' }))
  return within(await screen.findByRole('dialog'))
}

describe('RunActions — a session with a git worktree', () => {
  it('releases without the confirmation unless the person ticks it', async () => {
    const user = userEvent.setup()
    show(withWorktree as RunDTO)
    const dialog = await openCleanup(user)
    expect(
      dialog.getByRole('checkbox', {
        name: 'Also discard the worktree and branch olivares/ab12cd34',
      }),
    ).not.toBeChecked()
    await user.click(dialog.getByRole('button', { name: 'Clean up' }))
    await waitFor(() =>
      expect(agentOpsApi.cleanup).toHaveBeenCalledWith('run_1', false, {
        tenant: 't1',
      }),
    )
  })

  it('sends the confirmation when the person ticks it', async () => {
    const user = userEvent.setup()
    show(withWorktree as RunDTO)
    const dialog = await openCleanup(user)
    await user.click(
      dialog.getByRole('checkbox', {
        name: 'Also discard the worktree and branch olivares/ab12cd34',
      }),
    )
    await user.click(dialog.getByRole('button', { name: 'Clean up' }))
    await waitFor(() =>
      expect(agentOpsApi.cleanup).toHaveBeenCalledWith('run_1', true, {
        tenant: 't1',
      }),
    )
  })

  it('carries the same confirmation into Delete, which releases first', async () => {
    const user = userEvent.setup()
    show(withWorktree as RunDTO)
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    const dialog = within(await screen.findByRole('dialog'))
    await user.click(
      dialog.getByRole('checkbox', {
        name: 'Also discard the worktree and branch olivares/ab12cd34',
      }),
    )
    await user.click(dialog.getByRole('button', { name: 'Delete' }))
    await waitFor(() =>
      expect(agentOpsApi.cleanup).toHaveBeenCalledWith('run_1', true, {
        tenant: 't1',
      }),
    )
    await waitFor(() =>
      expect(agentOpsApi.deleteRun).toHaveBeenCalledWith('run_1', {
        tenant: 't1',
      }),
    )
  })

  it('offers no discard for a session that is already cleaned', async () => {
    const user = userEvent.setup()
    show({ ...withWorktree, state: 'cleaned' } as RunDTO)
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    const dialog = within(await screen.findByRole('dialog'))
    expect(dialog.queryByRole('checkbox')).not.toBeInTheDocument()
    await user.click(dialog.getByRole('button', { name: 'Delete' }))
    await waitFor(() =>
      expect(agentOpsApi.deleteRun).toHaveBeenCalledWith('run_1', {
        tenant: 't1',
      }),
    )
    expect(agentOpsApi.cleanup).not.toHaveBeenCalled()
  })

  it('deletes without a second clean up once the session it shows is released', async () => {
    // The dialog stays mounted beside the card's buttons: Clean up first, then Delete,
    // reads the run's state as it is NOW, not as it was when the card first drew. A
    // second clean up of a released session is refused (state=cleaned), and Delete
    // would never reach the engine.
    const user = userEvent.setup()
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const view = (run: RunDTO) => (
      <QueryClientProvider client={qc}>
        <RunActions run={run} caps={caps} onClose={vi.fn()} />
      </QueryClientProvider>
    )
    const { rerender } = render(view(withWorktree as RunDTO))
    rerender(view({ ...withWorktree, state: 'cleaned' } as RunDTO))
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    const dialog = within(await screen.findByRole('dialog'))
    expect(dialog.queryByRole('checkbox')).not.toBeInTheDocument()
    await user.click(dialog.getByRole('button', { name: 'Delete' }))
    await waitFor(() =>
      expect(agentOpsApi.deleteRun).toHaveBeenCalledWith('run_1', {
        tenant: 't1',
      }),
    )
    expect(agentOpsApi.cleanup).not.toHaveBeenCalled()
  })

  it('offers nothing about worktrees to a session that has none', async () => {
    const user = userEvent.setup()
    show(stopped)
    const dialog = await openCleanup(user)
    expect(dialog.queryByRole('checkbox')).not.toBeInTheDocument()
    await user.click(dialog.getByRole('button', { name: 'Clean up' }))
    await waitFor(() =>
      expect(agentOpsApi.cleanup).toHaveBeenCalledWith('run_1', false, {
        tenant: 't1',
      }),
    )
  })
})

// A RELEASE OR A DELETE PAUSED OFFLINE ACTS IN THE TENANT IT WAS CONFIRMED IN. The
// mutation starts only when the network is back, with the newest render's closure: the
// tenant travels in its variables, so a switch in between cannot move it.
describe('RunActions — a paused release or delete keeps its tenant', () => {
  function mount(run: RunDTO) {
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const tree = () => (
      <QueryClientProvider client={qc}>
        <RunActions run={run} caps={caps} onClose={vi.fn()} />
      </QueryClientProvider>
    )
    const view = render(tree())
    return { rerender: () => view.rerender(tree()) }
  }

  it('cleans up in the tenant Clean up was confirmed in', async () => {
    const user = userEvent.setup()
    const { rerender } = mount(stopped)
    onlineManager.setOnline(false)
    try {
      const dialog = await openCleanup(user)
      await user.click(dialog.getByRole('button', { name: 'Clean up' }))
      expect(agentOpsApi.cleanup).not.toHaveBeenCalled()

      auth.tenant = 't2'
      rerender()
      act(() => onlineManager.setOnline(true))

      await waitFor(() =>
        expect(agentOpsApi.cleanup).toHaveBeenCalledWith('run_1', false, {
          tenant: 't1',
        }),
      )
    } finally {
      onlineManager.setOnline(true)
    }
  })

  it('releases and deletes in the tenant Delete was confirmed in', async () => {
    const user = userEvent.setup()
    const { rerender } = mount(stopped)
    onlineManager.setOnline(false)
    try {
      await user.click(screen.getByRole('button', { name: 'Delete' }))
      const dialog = within(await screen.findByRole('dialog'))
      await user.click(dialog.getByRole('button', { name: 'Delete' }))
      expect(agentOpsApi.deleteRun).not.toHaveBeenCalled()

      auth.tenant = 't2'
      rerender()
      act(() => onlineManager.setOnline(true))

      await waitFor(() =>
        expect(agentOpsApi.deleteRun).toHaveBeenCalledWith('run_1', {
          tenant: 't1',
        }),
      )
      expect(agentOpsApi.cleanup).toHaveBeenCalledWith('run_1', false, {
        tenant: 't1',
      })
    } finally {
      onlineManager.setOnline(true)
    }
  })
})
