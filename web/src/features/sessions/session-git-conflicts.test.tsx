// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// «Resolve conflicts»: a paused merge, rebase or cherry-pick shows in the Git panel with
// its files in conflict; each opens with its base, ours and theirs, is resolved by a
// side, by choosing per conflict or by editing, and the operation is continued or
// aborted.
import {
  QueryClient,
  QueryClientProvider,
  onlineManager,
} from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { EditorView } from '@codemirror/view'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { agentOpsApi } from '@/lib/api/sessions/api'
import type { RunDTO, RunGitStatusDTO } from '@/lib/api/sessions/types'
import { gitpublishApi } from '@/features/gitpublish/api'
import { ApiError } from '@/lib/api/errors'
import { SessionGit } from './session-git'

let activeTenant = 't1'
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant, can: () => true }),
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

const run = {
  run_ref: 'run_1',
  state: 'stopped',
  workspace_path: '/repo',
} as RunDTO
const paused: RunGitStatusDTO = {
  repository: true,
  branch: 'main',
  branches: ['main', 'other'],
  writable: true,
  files: [
    { path: 'README.md', index: 'U', worktree: 'U' },
    { path: 'done.txt', index: 'M', worktree: ' ' },
  ],
  truncated: false,
  operation: { kind: 'merge' },
}
const working = [
  'top\n',
  '<<<<<<< HEAD\n',
  'ours line\n',
  '=======\n',
  'theirs line\n',
  '>>>>>>> other\n',
  'bottom\n',
].join('')
const withConflict: RunGitStatusDTO = {
  ...paused,
  conflict: {
    path: 'README.md',
    text: true,
    base: 'top\nbase line\nbottom\n',
    ours: 'top\nours line\nbottom\n',
    theirs: 'top\ntheirs line\nbottom\n',
    working,
  },
}

function wrap() {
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

/** The editor of the resolved text, as its label finds it. */
const editor = (dialog: HTMLElement) =>
  EditorView.findFromDOM(
    within(dialog).getByRole('textbox', { name: 'Result' }),
  )!
const write = (view: EditorView, text: string) =>
  act(() =>
    view.dispatch({
      changes: { from: 0, to: view.state.doc.length, insert: text },
    }),
  )

async function openConflict(user: ReturnType<typeof userEvent.setup>) {
  await user.click(
    await screen.findByRole('button', { name: 'Resolve README.md' }),
  )
  return screen.findByRole('dialog', { name: 'README.md' })
}

beforeEach(() => {
  vi.clearAllMocks()
  activeTenant = 't1'
  onlineManager.setOnline(true)
  vi.mocked(agentOpsApi.gitStatus).mockResolvedValue(paused)
  vi.mocked(agentOpsApi.gitHunks).mockResolvedValue(withConflict)
  vi.mocked(agentOpsApi.gitAction).mockResolvedValue({ ok: true })
  vi.spyOn(gitpublishApi, 'targets').mockResolvedValue({ items: [] })
  vi.spyOn(gitpublishApi, 'intents').mockResolvedValue({ items: [] })
})

describe('Git panel: resolve conflicts', () => {
  it('shows the paused merge, its file in conflict, and holds Continue until it is resolved', async () => {
    wrap()
    expect(
      await screen.findByText('A merge is paused on conflicts.'),
    ).toBeVisible()
    const list = screen.getByRole('list', { name: 'In conflict' })
    expect(within(list).getByText('README.md')).toBeVisible()
    // A file in conflict is not offered as staged or unstaged.
    expect(
      screen.queryByRole('button', { name: 'Unstage README.md' }),
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Continue merge' }),
    ).toHaveAttribute('aria-disabled', 'true')
    expect(
      screen.getByText('Resolve every file in conflict first.'),
    ).toBeInTheDocument()
  })

  it('names a paused rebase and a paused cherry-pick', async () => {
    vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
      ...paused,
      operation: { kind: 'rebase' },
    })
    const { unmount } = wrap()
    expect(
      await screen.findByText('A rebase is paused on conflicts.'),
    ).toBeVisible()
    unmount()
    vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
      ...paused,
      operation: { kind: 'cherry-pick' },
    })
    wrap()
    expect(
      await screen.findByText('A cherry-pick is paused on conflicts.'),
    ).toBeVisible()
  })

  it('shows base, ours and theirs, and resolves by choosing per conflict', async () => {
    const user = userEvent.setup()
    wrap()
    const dialog = await openConflict(user)
    expect(agentOpsApi.gitHunks).toHaveBeenCalledWith(
      'run_1',
      'README.md',
      expect.anything(),
    )
    expect(
      within(dialog).getByRole('region', { name: 'Base' }),
    ).toHaveTextContent('base line')
    expect(
      within(dialog).getByRole('region', { name: 'Ours (current)' }),
    ).toHaveTextContent('ours line')
    expect(
      within(dialog).getByRole('region', { name: 'Theirs (incoming)' }),
    ).toHaveTextContent('theirs line')
    const result = editor(dialog)
    expect(result.state.doc.toString()).toBe(working)
    // Markers left: nothing is marked resolved yet.
    const mark = within(dialog).getByRole('button', { name: 'Mark resolved' })
    expect(mark).toHaveAttribute('aria-disabled', 'true')
    const region = within(dialog).getByRole('group', { name: 'Conflict 1' })
    await user.click(within(region).getByRole('radio', { name: 'Both' }))
    expect(result.state.doc.toString()).toBe(
      'top\nours line\ntheirs line\nbottom\n',
    )
    await user.click(mark)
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

  it('resolves by editing the result by hand, from the keyboard', async () => {
    const user = userEvent.setup()
    wrap()
    const resolve = await screen.findByRole('button', {
      name: 'Resolve README.md',
    })
    resolve.focus()
    await user.keyboard('{Enter}')
    const dialog = await screen.findByRole('dialog', { name: 'README.md' })
    write(editor(dialog), 'written by hand')
    within(dialog).getByRole('button', { name: 'Mark resolved' }).focus()
    await user.keyboard('{Enter}')
    await waitFor(() =>
      expect(agentOpsApi.gitAction).toHaveBeenCalledWith(
        'run_1',
        'resolve',
        { path: 'README.md', content: 'written by hand' },
        expect.anything(),
      ),
    )
  })

  it('keeps the line endings of the file, in the lines chosen and in the ones edited', async () => {
    const crlf = working.replaceAll('\n', '\r\n')
    vi.mocked(agentOpsApi.gitHunks).mockResolvedValue({
      ...withConflict,
      conflict: { ...withConflict.conflict!, working: crlf },
    })
    const user = userEvent.setup()
    wrap()
    const dialog = await openConflict(user)
    await user.click(within(dialog).getByRole('radio', { name: 'Both' }))
    const view = editor(dialog)
    act(() => view.dispatch({ changes: { from: 0, insert: 'first\n' } }))
    await user.click(
      within(dialog).getByRole('button', { name: 'Mark resolved' }),
    )
    await waitFor(() =>
      expect(agentOpsApi.gitAction).toHaveBeenCalledWith(
        'run_1',
        'resolve',
        {
          path: 'README.md',
          content: 'first\r\ntop\r\nours line\r\ntheirs line\r\nbottom\r\n',
        },
        expect.anything(),
      ),
    )
  })

  it('takes one side for the whole file, and offers only that for a binary file', async () => {
    vi.mocked(agentOpsApi.gitHunks).mockResolvedValue({
      ...paused,
      conflict: {
        path: 'README.md',
        text: false,
        base: null,
        ours: null,
        theirs: null,
        working: null,
      },
    })
    const user = userEvent.setup()
    wrap()
    const dialog = await openConflict(user)
    expect(
      within(dialog).getByText(
        'This file is binary, too large or not a regular file: choose a side.',
      ),
    ).toBeVisible()
    expect(within(dialog).queryByLabelText('Result')).not.toBeInTheDocument()
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Take theirs for the whole file',
      }),
    )
    await waitFor(() =>
      expect(agentOpsApi.gitAction).toHaveBeenCalledWith(
        'run_1',
        'resolve',
        { path: 'README.md', side: 'theirs' },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('continues once every file is resolved', async () => {
    vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
      ...paused,
      files: [{ path: 'README.md', index: 'M', worktree: ' ' }],
    })
    const user = userEvent.setup()
    wrap()
    expect(
      await screen.findByText(
        'Every conflict is resolved. Continue to finish.',
      ),
    ).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Continue merge' }))
    await waitFor(() =>
      expect(agentOpsApi.gitAction).toHaveBeenCalledWith(
        'run_1',
        'continue',
        {},
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('says why the engine did not continue', async () => {
    vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
      ...paused,
      operation: { kind: 'rebase' },
      files: [],
    })
    vi.mocked(agentOpsApi.gitAction).mockRejectedValue(
      new ApiError(409, 'runs_programs', 'continuing would run a command'),
    )
    const user = userEvent.setup()
    wrap()
    await user.click(
      await screen.findByRole('button', { name: 'Continue rebase' }),
    )
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Continuing would run a command or merge program the session chose. Continue it in a terminal.',
    )
  })

  it('aborts only after it is confirmed', async () => {
    const user = userEvent.setup()
    wrap()
    await user.click(await screen.findByRole('button', { name: 'Abort merge' }))
    expect(agentOpsApi.gitAction).not.toHaveBeenCalled()
    const confirm = await screen.findByRole('dialog', {
      name: 'Abort the merge?',
    })
    await user.click(within(confirm).getByRole('button', { name: 'Abort' }))
    await waitFor(() =>
      expect(agentOpsApi.gitAction).toHaveBeenCalledWith(
        'run_1',
        'abort',
        {},
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('never sends a resolution made offline to another tenant', async () => {
    const user = userEvent.setup()
    const { rerender, client } = wrap()
    const dialog = await openConflict(user)
    const take = within(dialog).getByRole('button', {
      name: 'Take ours for the whole file',
    })
    onlineManager.setOnline(false)
    try {
      await user.click(take)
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
