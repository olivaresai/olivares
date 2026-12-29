// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// «Stage lines, not only files»: one hunk of a two-hunk file is staged,
// and a staged hunk unstaged, from the Git panel and from the Changes view, by keyboard
// too. The console names the hunk the engine listed; it never sends a patch.
import { QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient } from '@/test/intel'
import { agentOpsApi } from '@/lib/api/sessions/api'
import type { RunDTO, RunGitStatusDTO } from '@/lib/api/sessions/types'
import { gitpublishApi } from '@/features/gitpublish/api'
import { ApiError } from '@/lib/api/errors'
import { SessionGit } from './session-git'
import { SessionChanges } from './session-changes'

let activeTenant = 't1'
let writable = true
let withheld: string[] = []
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant,
    can: (permission: string) => writable && !withheld.includes(permission),
  }),
}))
vi.mock('@/features/navigation/authorization', () => ({
  useViewAccess: () => ({ navigable: () => true }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: {
    gitStatus: vi.fn(),
    gitHunks: vi.fn(),
    gitAction: vi.fn(),
    getRun: vi.fn(),
    changes: vi.fn(),
    changedFile: vi.fn(),
    runCheckpoints: vi.fn(),
    reviewComment: vi.fn(),
    worktreeDiff: vi.fn(),
    worktreeDiffFile: vi.fn(),
  },
}))
vi.mock('@/components/ui/code-diff', () => ({
  CodeDiff: () => <div data-testid="code-diff" />,
}))

const run = {
  run_ref: 'run_1',
  state: 'stopped',
  workspace_path: '/repo',
} as RunDTO
const first = 'a'.repeat(64)
const second = 'b'.repeat(64)
const staged = 'c'.repeat(64)
const status: RunGitStatusDTO = {
  repository: true,
  branch: 'main',
  branches: ['main'],
  writable: true,
  files: [{ path: 'notes.txt', index: 'M', worktree: 'M' }],
  truncated: false,
}
const withHunks: RunGitStatusDTO = {
  ...status,
  hunks: {
    path: 'notes.txt',
    staged: [
      {
        id: staged,
        header: '@@ -10,3 +10,3 @@',
        lines: [' nine', '-ten', '+TEN', ' eleven'],
      },
    ],
    unstaged: [
      {
        id: first,
        header: '@@ -1,3 +1,3 @@',
        lines: [' one', '-two', '+second changed', ' three'],
      },
      {
        id: second,
        header: '@@ -15,3 +15,3 @@',
        lines: [' 17', '-18', '+eighteenth changed', ' 19'],
      },
    ],
    truncated: false,
  },
}

function wrap(node: React.ReactNode) {
  const client = createTestQueryClient()
  const view = render(
    <QueryClientProvider client={client}>{node}</QueryClientProvider>,
  )
  return { ...view, client }
}

beforeEach(() => {
  vi.clearAllMocks()
  activeTenant = 't1'
  writable = true
  withheld = []
  onlineManager.setOnline(true)
  vi.mocked(agentOpsApi.gitStatus).mockResolvedValue(status)
  vi.mocked(agentOpsApi.gitHunks).mockResolvedValue(withHunks)
  vi.mocked(agentOpsApi.gitAction).mockResolvedValue({ ok: true })
  vi.spyOn(gitpublishApi, 'targets').mockResolvedValue({ items: [] })
  vi.spyOn(gitpublishApi, 'intents').mockResolvedValue({ items: [] })
  vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
    available: false,
    turns: [],
    files: [],
    truncated: false,
  })
  vi.mocked(agentOpsApi.changes).mockResolvedValue({
    folder: 'repo',
    files: [
      { path: 'notes.txt', size: 30, modified_at: '2026-10-06T10:00:00Z' },
    ],
    truncated: false,
  })
  vi.mocked(agentOpsApi.worktreeDiff).mockResolvedValue({
    branch: 'main',
    base: 'a',
    head: 'a',
    working_tree: true,
    files: [],
    truncated: false,
  })
  vi.mocked(agentOpsApi.changedFile).mockImplementation(async (_r, path) => ({
    path,
    size: 4,
    text: 'text',
    binary: false,
    truncated: false,
  }))
})

describe('Git panel: stage lines, not only files', () => {
  it('reads no hunk until the file is opened, then stages only the first of two', async () => {
    const user = userEvent.setup()
    wrap(<SessionGit run={run} />)
    const show = await screen.findByRole('button', {
      name: 'Show the changes of notes.txt, not staged',
    })
    expect(show).toHaveAttribute('aria-expanded', 'false')
    expect(agentOpsApi.gitHunks).not.toHaveBeenCalled()
    await user.click(show)
    expect(show).toHaveAttribute('aria-expanded', 'true')
    const changes = await screen.findByRole('group', {
      name: 'Changes in notes.txt',
    })
    expect(within(changes).getByText('+second changed')).toBeVisible()
    expect(within(changes).getByText('+eighteenth changed')).toBeVisible()
    // The staged side lists its own hunk only where it was opened.
    expect(within(changes).queryByText('+TEN')).not.toBeInTheDocument()
    await user.click(
      within(changes).getByRole('button', {
        name: 'Stage change 1 of notes.txt',
      }),
    )
    await waitFor(() =>
      expect(agentOpsApi.gitAction).toHaveBeenCalledWith(
        'run_1',
        'stage',
        { hunk: { path: 'notes.txt', id: first } },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
    expect(agentOpsApi.gitAction).toHaveBeenCalledTimes(1)
    expect(agentOpsApi.gitHunks).toHaveBeenCalledWith(
      'run_1',
      'notes.txt',
      expect.anything(),
    )
    // The panel and the hunks are read again after the write.
    await waitFor(() =>
      expect(vi.mocked(agentOpsApi.gitHunks).mock.calls.length).toBe(2),
    )
  })

  it('unstages a staged hunk, by keyboard alone', async () => {
    const user = userEvent.setup()
    wrap(<SessionGit run={run} />)
    const show = await screen.findByRole('button', {
      name: 'Show the changes of notes.txt, staged',
    })
    show.focus()
    await user.keyboard('{Enter}')
    const changes = await screen.findByRole('group', {
      name: 'Changes in notes.txt',
    })
    expect(within(changes).getByText('+TEN')).toBeVisible()
    expect(
      within(changes).queryByText('+second changed'),
    ).not.toBeInTheDocument()
    const unstage = within(changes).getByRole('button', {
      name: 'Unstage change 1 of notes.txt',
    })
    unstage.focus()
    await user.keyboard(' ')
    await waitFor(() =>
      expect(agentOpsApi.gitAction).toHaveBeenCalledWith(
        'run_1',
        'unstage',
        { hunk: { path: 'notes.txt', id: staged } },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('says a file without hunks is staged whole', async () => {
    vi.mocked(agentOpsApi.gitHunks).mockResolvedValue({
      ...status,
      hunks: { path: 'notes.txt', staged: [], unstaged: [], truncated: false },
    })
    const user = userEvent.setup()
    wrap(<SessionGit run={run} />)
    await user.click(
      await screen.findByRole('button', {
        name: 'Show the changes of notes.txt, not staged',
      }),
    )
    expect(
      await screen.findByText(
        'This file is staged whole: it is new, deleted, binary or untracked.',
      ),
    ).toBeVisible()
  })

  it('reads the hunks again when the one chosen changed', async () => {
    vi.mocked(agentOpsApi.gitAction).mockRejectedValue(
      new ApiError(409, 'hunk_changed', 'that change is no longer the same'),
    )
    const user = userEvent.setup()
    wrap(<SessionGit run={run} />)
    await user.click(
      await screen.findByRole('button', {
        name: 'Show the changes of notes.txt, not staged',
      }),
    )
    await user.click(
      await screen.findByRole('button', {
        name: 'Stage change 2 of notes.txt',
      }),
    )
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'The file changed after its changes were read. They were read again: choose the change again.',
    )
    await waitFor(() =>
      expect(vi.mocked(agentOpsApi.gitHunks).mock.calls.length).toBe(2),
    )
  })

  it('offers no hunk write to a person who cannot write', async () => {
    writable = false
    const user = userEvent.setup()
    wrap(<SessionGit run={run} />)
    await user.click(
      await screen.findByRole('button', {
        name: 'Show the changes of notes.txt, not staged',
      }),
    )
    expect(
      await screen.findByRole('button', {
        name: 'Stage change 1 of notes.txt',
      }),
    ).toBeDisabled()
  })

  it('sends a hunk staged offline to the tenant it was staged in', async () => {
    const user = userEvent.setup()
    const { rerender, client } = wrap(<SessionGit run={run} />)
    await user.click(
      await screen.findByRole('button', {
        name: 'Show the changes of notes.txt, not staged',
      }),
    )
    const stage = await screen.findByRole('button', {
      name: 'Stage change 1 of notes.txt',
    })
    onlineManager.setOnline(false)
    try {
      await user.click(stage)
      expect(agentOpsApi.gitAction).not.toHaveBeenCalled()
      activeTenant = 't2'
      rerender(
        <QueryClientProvider client={client}>
          <SessionGit run={run} />
        </QueryClientProvider>,
      )
    } finally {
      onlineManager.setOnline(true)
    }
    // Once the paused write settles, it went to the tenant it was made in, or nowhere.
    await waitFor(() =>
      expect(
        client
          .getMutationCache()
          .getAll()
          .every((m) => m.state.status !== 'pending'),
      ).toBe(true),
    )
    for (const call of vi.mocked(agentOpsApi.gitAction).mock.calls)
      expect(call[3]).toEqual(expect.objectContaining({ tenant: 't1' }))
  })
})

describe('Changes view: stage lines, not only files', () => {
  it('stages one hunk of the opened file', async () => {
    const user = userEvent.setup()
    wrap(<SessionChanges run={run} />)
    await user.click(
      (await screen.findAllByRole('button', { name: /notes\.txt/ }))[0]!,
    )
    // One change at a time is staged in the large view.
    await user.click(await screen.findByRole('button', { name: 'Maximize' }))
    const show = await screen.findByRole('button', {
      name: 'Stage changes one by one',
    })
    expect(agentOpsApi.gitHunks).not.toHaveBeenCalled()
    await user.click(show)
    const changes = await screen.findByRole('group', {
      name: 'Changes in notes.txt',
    })
    // Both sides of the file, each with its own action.
    expect(within(changes).getByText('+TEN')).toBeVisible()
    await user.click(
      within(changes).getByRole('button', {
        name: 'Stage change 2 of notes.txt',
      }),
    )
    await waitFor(() =>
      expect(agentOpsApi.gitAction).toHaveBeenCalledWith(
        'run_1',
        'stage',
        { hunk: { path: 'notes.txt', id: second } },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
    expect(
      within(changes).getByRole('button', {
        name: 'Unstage change 1 of notes.txt',
      }),
    ).toBeInTheDocument()
  })

  it('gates hunk writes on sessions:git:write rather than sessions:run:write', async () => {
    const user = userEvent.setup()
    withheld = ['sessions:run:write']
    const { unmount } = wrap(<SessionGit run={run} />)
    await user.click(
      await screen.findByRole('button', {
        name: 'Show the changes of notes.txt, not staged',
      }),
    )
    expect(
      await screen.findByRole('button', {
        name: 'Stage change 1 of notes.txt',
      }),
    ).toBeEnabled()
    unmount()

    withheld = ['sessions:git:write']
    wrap(<SessionGit run={run} />)
    await user.click(
      await screen.findByRole('button', {
        name: 'Show the changes of notes.txt, not staged',
      }),
    )
    expect(
      await screen.findByRole('button', {
        name: 'Stage change 1 of notes.txt',
      }),
    ).toBeDisabled()
  })
})
