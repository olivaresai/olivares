// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The turns of a session: what each changed, the confirmation before a rewind, the
// message offered again in the message box, and the undo.
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const principal = { kind: 'user', actor: 'user:u1', user_id: 'u1' } as const
const auth = vi.hoisted(() => ({ tenant: 't1' as string | null }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: auth.tenant, principal, can: () => true }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: { runCheckpoints: vi.fn(), rewindRun: vi.fn() },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import type { RunDTO } from '@/lib/api/sessions/types'
import { readSessionDraft, sessionDraftKey } from '@/lib/session-drafts'
import { useTenantStore } from '@/stores/tenant'
import { TurnCheckpoints } from './turn-checkpoints'

const run = { run_ref: 'run_1', state: 'stopped' } as unknown as RunDTO

function show() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <TurnCheckpoints run={run} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  auth.tenant = 't1'
  vi.clearAllMocks()
  sessionStorage.clear()
  vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
    available: true,
    turns: [
      {
        seq: 1,
        prompt: 'add a readme',
        clipped: false,
        at: '2026-11-02T10:00:00Z',
        open: false,
        files: [{ path: 'README.md', status: 'added' }],
        truncated: false,
      },
      {
        seq: 2,
        prompt: 'fix the typo\nin the title',
        clipped: false,
        at: '2026-11-02T10:05:00Z',
        open: true,
        files: [
          { path: 'README.md', status: 'modified' },
          { path: 'src/main.go', status: 'modified' },
        ],
        truncated: false,
      },
    ],
    files: [
      { path: 'README.md', status: 'added' },
      { path: 'src/main.go', status: 'modified' },
    ],
    truncated: false,
  })
  vi.mocked(agentOpsApi.rewindRun).mockImplementation(
    async (_run, seq, to) => ({
      seq,
      to,
      files: [{ path: 'README.md', action: 'removed' }],
    }),
  )
})

/** A turn's own Rewind, named by its turn; the dialog's is plain «Rewind». */
const ROW_REWIND = /^Rewind to before turn \d+$/

describe('TurnCheckpoints', () => {
  it('lists the turns newest first, confirms a rewind, offers the message again and undoes it', async () => {
    const user = userEvent.setup()
    show()

    const rows = await screen.findAllByTestId('turn-checkpoint')
    // A timeline headed by its count; what a rewind does is said where it is confirmed.
    expect(screen.getByRole('heading', { name: 'Turns 2' })).toBeInTheDocument()
    expect(screen.queryByText(/Rewind puts the files back/)).toBeNull()
    expect(rows[0]).toHaveTextContent('fix the typo')
    expect(rows[0]).toHaveTextContent('Turn 2')
    expect(rows[0]).toHaveTextContent('Files changed: 2')
    expect(rows[1]).toHaveTextContent('add a readme')

    // Turn 1: the files of turn 1 and of every later turn are what it touches.
    await user.click(
      screen.getByRole('button', { name: 'Rewind to before turn 1' }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveTextContent('Rewind to before turn 1?')
    expect(dialog).toHaveTextContent('Files touched: 2')
    expect(dialog).toHaveTextContent('The tool keeps its conversation')
    await user.click(within(dialog).getByRole('button', { name: 'Rewind' }))

    expect(agentOpsApi.rewindRun).toHaveBeenCalledWith(
      'run_1',
      1,
      'start',
      expect.anything(),
    )
    const draft = sessionDraftKey('t1', principal, 'run_1')
    expect(readSessionDraft(draft)).toBe('add a readme')

    // Undo: the folder as turn 2 left it.
    await user.click(
      await screen.findByRole('button', { name: 'Undo the rewind' }),
    )
    expect(agentOpsApi.rewindRun).toHaveBeenLastCalledWith(
      'run_1',
      2,
      'end',
      expect.anything(),
    )
  })

  // A REWIND PAUSED OFFLINE NEVER PUTS BACK A FOLDER OF THE TENANT SWITCHED TO: the
  // privileged hook's attempt is bound to the tenant of the click and refuses to
  // resume after a switch, and the request names the tenant of the click.
  it('sends no paused rewind into the tenant switched to', async () => {
    useTenantStore.setState({ activeTenant: 't1' })
    const user = userEvent.setup()
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const tree = () => (
      <QueryClientProvider client={qc}>
        <TurnCheckpoints run={run} />
      </QueryClientProvider>
    )
    const view = render(tree())
    await screen.findAllByTestId('turn-checkpoint')
    await user.click(
      screen.getByRole('button', { name: 'Rewind to before turn 1' }),
    )
    const dialog = await screen.findByRole('dialog')
    onlineManager.setOnline(false)
    try {
      await user.click(within(dialog).getByRole('button', { name: 'Rewind' }))
      expect(agentOpsApi.rewindRun).not.toHaveBeenCalled()
      // The click left the write paused, waiting for the network.
      expect(qc.getMutationCache().findAll({ status: 'pending' })).not.toEqual(
        [],
      )

      auth.tenant = 't2'
      act(() => useTenantStore.setState({ activeTenant: 't2' }))
      view.rerender(tree())
      act(() => onlineManager.setOnline(true))
      // The paused write has settled (refused at dispatch) or was dropped
      // with its boundary: a signal to wait on. A fixed sleep can end before
      // a loaded runner resumes the write, and then proves nothing.
      await waitFor(() =>
        expect(qc.getMutationCache().findAll({ status: 'pending' })).toEqual(
          [],
        ),
      )

      expect(agentOpsApi.rewindRun).not.toHaveBeenCalledWith(
        'run_1',
        1,
        'start',
        expect.objectContaining({ tenant: 't2' }),
      )
      expect(agentOpsApi.rewindRun).not.toHaveBeenCalled()
    } finally {
      onlineManager.setOnline(true)
      useTenantStore.setState({ activeTenant: null })
    }
  })

  it('says a turn whose files could not be read, with no file list', async () => {
    vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
      available: true,
      turns: [
        {
          seq: 1,
          prompt: 'add a readme',
          clipped: false,
          at: '2026-11-02T10:00:00Z',
          open: false,
          files: [{ path: 'README.md', status: 'added' }],
          truncated: false,
        },
        {
          seq: 2,
          prompt: 'fix the typo',
          clipped: false,
          at: '2026-11-02T10:05:00Z',
          open: true,
          files: [],
          truncated: false,
          files_unreadable: true,
        },
      ],
      files: [],
      truncated: false,
    })
    show()

    const rows = await screen.findAllByTestId('turn-checkpoint')
    expect(rows).toHaveLength(2)
    expect(rows[0]).toHaveTextContent('Turn 2')
    expect(rows[0]).toHaveTextContent(
      'The files of this turn could not be read',
    )
    expect(rows[0]).not.toHaveTextContent('Files changed')
    expect(within(rows[0]).queryByText('Files')).toBeNull()
    // The turn before it keeps its list.
    expect(rows[1]).toHaveTextContent('Files changed: 1')
    expect(rows[1]).not.toHaveTextContent('could not be read')
  })

  it('says a delayed and a failed checkpoint, and offers no rewind while one is delayed', async () => {
    vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
      available: true,
      turns: [
        {
          seq: 1,
          prompt: 'add a readme',
          clipped: false,
          at: '2026-11-02T10:00:00Z',
          open: false,
          files: [{ path: 'README.md', status: 'added' }],
          truncated: false,
          checkpoint: 'complete',
        },
        {
          seq: 2,
          prompt: 'stopped',
          clipped: false,
          at: '2026-11-02T10:05:00Z',
          open: false,
          files: [],
          truncated: false,
          files_unreadable: true,
          checkpoint: 'failed',
          checkpoint_reason: 'a stop, interrupt, resume or cleanup came first',
        },
        {
          seq: 3,
          prompt: 'slow',
          clipped: false,
          at: '2026-11-02T10:10:00Z',
          open: true,
          files: [],
          truncated: false,
          files_unreadable: true,
          checkpoint: 'delayed',
        },
      ],
      files: [],
      truncated: false,
    })
    show()

    const rows = await screen.findAllByTestId('turn-checkpoint')
    expect(rows[0]).toHaveTextContent('Checkpoint delayed')
    expect(rows[1]).toHaveTextContent('No checkpoint')
    expect(rows[2]).toHaveTextContent('Files changed: 1')
    // The engine refuses every rewind while a checkpoint is delayed.
    for (const button of screen.getAllByRole('button', { name: ROW_REWIND }))
      expect(button).toBeDisabled()
  })

  it('offers a rewind to a complete turn, never to a failed one', async () => {
    vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
      available: true,
      turns: [
        {
          seq: 1,
          prompt: 'add a readme',
          clipped: false,
          at: '2026-11-02T10:00:00Z',
          open: true,
          files: [{ path: 'README.md', status: 'added' }],
          truncated: false,
          checkpoint: 'complete',
        },
        {
          seq: 2,
          prompt: 'stopped',
          clipped: false,
          at: '2026-11-02T10:05:00Z',
          open: true,
          files: [],
          truncated: false,
          files_unreadable: true,
          checkpoint: 'failed',
        },
      ],
      files: [],
      truncated: false,
    })
    show()

    await screen.findAllByTestId('turn-checkpoint')
    const [failed, complete] = screen.getAllByRole('button', {
      name: ROW_REWIND,
    })
    expect(failed).toBeDisabled()
    expect(complete).toBeEnabled()
  })

  it('holds the undo while a checkpoint is delayed', async () => {
    const user = userEvent.setup()
    show()
    await user.click(
      await screen.findByRole('button', { name: 'Rewind to before turn 1' }),
    )
    const dialog = await screen.findByRole('dialog')
    // What the list says once the rewind is made: a newer turn's checkpoint is delayed.
    vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
      available: true,
      turns: [
        {
          seq: 1,
          prompt: 'add a readme',
          clipped: false,
          at: '2026-11-02T10:00:00Z',
          open: false,
          files: [{ path: 'README.md', status: 'added' }],
          truncated: false,
          checkpoint: 'complete',
        },
        {
          seq: 2,
          prompt: 'slow',
          clipped: false,
          at: '2026-11-02T10:05:00Z',
          open: true,
          files: [],
          truncated: false,
          files_unreadable: true,
          checkpoint: 'delayed',
        },
      ],
      files: [],
      truncated: false,
    })
    await user.click(within(dialog).getByRole('button', { name: 'Rewind' }))
    await vi.waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Undo the rewind' }),
      ).toBeDisabled(),
    )
  })

  it('shows nothing for a session whose folder cannot be checkpointed', async () => {
    vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
      available: false,
      reason: 'the session folder is gone',
      turns: [],
      files: [],
      truncated: false,
    })
    show()
    await vi.waitFor(() =>
      expect(agentOpsApi.runCheckpoints).toHaveBeenCalled(),
    )
    expect(screen.queryByTestId('turn-checkpoints')).toBeNull()
  })
})
