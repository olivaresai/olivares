// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// «Resolve with the agent»: while a merge, rebase or cherry-pick is paused on conflicts,
// one action asks the session's tool to resolve them; what it wrote in the folder is
// then reviewed as a diff against ours or theirs before the file is marked resolved.
import {
  QueryClient,
  QueryClientProvider,
  onlineManager,
} from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { agentOpsApi } from '@/lib/api/sessions/api'
import type { RunDTO, RunGitStatusDTO } from '@/lib/api/sessions/types'
import { gitpublishApi } from '@/features/gitpublish/api'
import { ApiError } from '@/lib/api/errors'
import { SessionGit } from './session-git'

let activeTenant = 't1'
let permitted = true
let withheld: string[] = []
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant,
    can: (permission: string) => permitted && !withheld.includes(permission),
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
  },
}))
vi.mock('@/components/ui/code-diff', () => ({
  CodeDiff: ({
    original,
    modified,
    originalLabel,
    modifiedLabel,
  }: {
    original: string
    modified: string
    originalLabel: string
    modifiedLabel: string
  }) => (
    <div data-testid="code-diff">
      <span data-testid="diff-original" aria-label={originalLabel}>
        {original}
      </span>
      <span data-testid="diff-modified" aria-label={modifiedLabel}>
        {modified}
      </span>
    </div>
  ),
}))

const live = {
  run_ref: 'run_1',
  state: 'idle',
  workspace_path: '/repo',
} as RunDTO
const paused: RunGitStatusDTO = {
  repository: true,
  branch: 'main',
  branches: ['main', 'other'],
  writable: true,
  files: [
    { path: 'README.md', index: 'U', worktree: 'U' },
    { path: 'notes.txt', index: 'A', worktree: 'A' },
  ],
  truncated: false,
  operation: { kind: 'merge' },
}
const resolvedInFolder: RunGitStatusDTO = {
  ...paused,
  conflict: {
    path: 'README.md',
    text: true,
    base: 'top\nbase line\nbottom\n',
    ours: 'top\nours line\nbottom\n',
    theirs: 'top\ntheirs line\nbottom\n',
    working: 'top\nours line\ntheirs line\nbottom\n',
  },
}

function wrap(run: RunDTO = live) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={client}>
      <SessionGit run={run} />
    </QueryClientProvider>,
  )
  return { ...view, client }
}

beforeEach(() => {
  vi.clearAllMocks()
  activeTenant = 't1'
  permitted = true
  withheld = []
  onlineManager.setOnline(true)
  vi.mocked(agentOpsApi.gitStatus).mockResolvedValue(paused)
  vi.mocked(agentOpsApi.gitHunks).mockResolvedValue(resolvedInFolder)
  vi.mocked(agentOpsApi.gitAction).mockResolvedValue({ ok: true })
  vi.spyOn(gitpublishApi, 'targets').mockResolvedValue({ items: [] })
  vi.spyOn(gitpublishApi, 'intents').mockResolvedValue({ items: [] })
})

describe('Git panel: resolve conflicts with the agent', () => {
  it("asks the session's tool once, sending no text of its own", async () => {
    const user = userEvent.setup()
    wrap()
    await user.click(
      await screen.findByRole('button', { name: 'Resolve with the agent' }),
    )
    await waitFor(() =>
      expect(agentOpsApi.gitAction).toHaveBeenCalledWith(
        'run_1',
        'resolve-with-agent',
        {},
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
    expect(agentOpsApi.gitAction).toHaveBeenCalledTimes(1)
    expect(
      await screen.findByText(
        "Sent to the session's tool. When it has answered, open each file to review its change, then mark it resolved.",
      ),
    ).toBeVisible()
  })

  it('says why the agent cannot be asked', async () => {
    const user = userEvent.setup()
    const { unmount } = wrap({ ...live, state: 'stopped' })
    const ask = await screen.findByRole('button', {
      name: 'Resolve with the agent',
    })
    expect(ask).toHaveAttribute('aria-disabled', 'true')
    expect(ask).toHaveAccessibleDescription(
      'Resume the session to ask its tool.',
    )
    await user.click(ask)
    expect(agentOpsApi.gitAction).not.toHaveBeenCalled()
    unmount()

    permitted = false
    wrap()
    expect(
      await screen.findByRole('button', { name: 'Resolve with the agent' }),
    ).toHaveAccessibleDescription('You cannot send this session a message.')
  })

  it('says why the engine did not send it', async () => {
    vi.mocked(agentOpsApi.gitAction).mockRejectedValue(
      new ApiError(409, 'no_conflict', 'no file is in conflict'),
    )
    const user = userEvent.setup()
    wrap()
    await user.click(
      await screen.findByRole('button', { name: 'Resolve with the agent' }),
    )
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'No file is in conflict any more.',
    )
  })

  it("shows the folder's resolution as a diff against ours or theirs before it is marked resolved", async () => {
    const user = userEvent.setup()
    wrap()
    await user.click(
      await screen.findByRole('button', { name: 'Resolve README.md' }),
    )
    const dialog = await screen.findByRole('dialog', { name: 'README.md' })
    const review = await within(dialog).findByRole('region', {
      name: 'Change in the folder',
    })
    expect(within(review).getByTestId('diff-original')).toHaveTextContent(
      'top ours line bottom',
    )
    expect(within(review).getByTestId('diff-modified')).toHaveTextContent(
      'top ours line theirs line bottom',
    )
    await user.click(
      within(review).getByRole('radio', { name: 'Theirs (incoming)' }),
    )
    expect(within(review).getByTestId('diff-original')).toHaveTextContent(
      'top theirs line bottom',
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Mark resolved' }),
    )
    await waitFor(() =>
      expect(agentOpsApi.gitAction).toHaveBeenCalledWith(
        'run_1',
        'resolve',
        {
          path: 'README.md',
          content: 'top\nours line\ntheirs line\nbottom\n',
        },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('shows no review while the folder still has conflict markers', async () => {
    vi.mocked(agentOpsApi.gitHunks).mockResolvedValue({
      ...resolvedInFolder,
      conflict: {
        ...resolvedInFolder.conflict!,
        working: 'top\n<<<<<<< HEAD\na\n=======\nb\n>>>>>>> other\nbottom\n',
      },
    })
    const user = userEvent.setup()
    wrap()
    await user.click(
      await screen.findByRole('button', { name: 'Resolve README.md' }),
    )
    const dialog = await screen.findByRole('dialog', { name: 'README.md' })
    await within(dialog).findByLabelText('Result')
    expect(
      within(dialog).queryByRole('region', { name: 'Change in the folder' }),
    ).not.toBeInTheDocument()
  })

  it('never sends a request made offline to another tenant', async () => {
    const user = userEvent.setup()
    const { rerender, client } = wrap()
    const ask = await screen.findByRole('button', {
      name: 'Resolve with the agent',
    })
    onlineManager.setOnline(false)
    try {
      await user.click(ask)
      expect(agentOpsApi.gitAction).not.toHaveBeenCalled()
      activeTenant = 't2'
      rerender(
        <QueryClientProvider client={client}>
          <SessionGit run={live} />
        </QueryClientProvider>,
      )
    } finally {
      onlineManager.setOnline(true)
    }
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

  it('requires sessions:git:write for manual resolution and both grants for agent resolution', async () => {
    const user = userEvent.setup()
    withheld = ['sessions:run:write']
    const { unmount } = wrap()
    const askOnlyGit = await screen.findByRole('button', {
      name: 'Resolve with the agent',
    })
    expect(askOnlyGit).toHaveAttribute('aria-disabled', 'true')
    expect(askOnlyGit).toHaveAccessibleDescription(
      'You cannot send this session a message.',
    )
    await user.click(screen.getByRole('button', { name: 'Resolve README.md' }))
    const dialog = await screen.findByRole('dialog', { name: 'README.md' })
    expect(
      within(dialog).getByRole('button', {
        name: 'Take ours for the whole file',
      }),
    ).toBeEnabled()
    await user.click(within(dialog).getByRole('button', { name: 'Close' }))
    unmount()

    withheld = ['sessions:git:write']
    wrap()
    const askNoGit = await screen.findByRole('button', {
      name: 'Resolve with the agent',
    })
    expect(askNoGit).toHaveAttribute('aria-disabled', 'true')
    await user.click(screen.getByRole('button', { name: 'Resolve README.md' }))
    const roDialog = await screen.findByRole('dialog', { name: 'README.md' })
    expect(
      within(roDialog).getByRole('button', {
        name: 'Take ours for the whole file',
      }),
    ).toBeDisabled()
  })
})
