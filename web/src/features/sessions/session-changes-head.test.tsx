// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The Session changes pane against git HEAD: a changed file opens under its row, on the lines
// that differ from HEAD when HEAD has the file, else as its current text; Maximize and View
// diff read it large, over the thread.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  File,
  FileBraces,
  FileCog,
  FileImage,
  FileText,
  type LucideIcon,
} from 'lucide-react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const auth = vi.hoisted(() => ({ canReadContent: true }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    can: (permission: string) =>
      permission !== 'sessions:workspace-content:read' || auth.canReadContent,
  }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: {
    changes: vi.fn(),
    changedFile: vi.fn(),
    runCheckpoints: vi.fn(),
    reviewComment: vi.fn(),
    gitStatus: vi.fn(),
    worktreeDiff: vi.fn(),
    worktreeDiffFile: vi.fn(),
  },
}))
vi.mock('@/components/ui/code-diff', () => ({
  CodeDiff: ({
    original,
    modified,
  }: {
    original: string
    modified: string
  }) => (
    <div data-testid="code-diff">
      <span data-testid="diff-original">{original}</span>
      <span data-testid="diff-modified">{modified}</span>
    </div>
  ),
}))

import { ApiError } from '@/lib/api/errors'
import { agentOpsApi } from '@/lib/api/sessions/api'
import type { RunDTO, RunWorktreeDiffDTO } from '@/lib/api/sessions/types'
import { useReviewedStore } from '@/stores/reviewed'
import { SessionChanges } from './session-changes'

const run = { run_ref: 'run_1', state: 'stopped' } as unknown as RunDTO

function file(path: string, text: string) {
  return { path, size: text.length, text, binary: false, truncated: false }
}

function show(shown: RunDTO = run) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <SessionChanges run={shown} />
    </QueryClientProvider>,
  )
  return qc
}

// Every request has been answered and rendered: what is absent now is absent for good.
const settled = (qc: QueryClient) =>
  waitFor(() => expect(qc.isFetching()).toBe(0))

// The lines of the file open under its row: its text alone stands there until what it is
// compared with is read.
const linesRead = (text: string) =>
  waitFor(() =>
    expect(screen.getByTestId('changes-file')).toHaveTextContent(text),
  )

function notFound() {
  return new ApiError(404, 'not_found', 'the file is not in HEAD')
}

beforeEach(() => {
  vi.clearAllMocks()
  auth.canReadContent = true
  useReviewedStore.setState({ marks: [] })
  vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
    branch: 'main',
    branches: ['main'],
    files: [],
    truncated: false,
    writable: true,
  })
  vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
    available: false,
    turns: [],
    files: [],
    truncated: false,
  })
  vi.mocked(agentOpsApi.changes).mockResolvedValue({
    folder: 'repo',
    files: [
      { path: 'README.md', size: 30, modified_at: '2026-10-06T10:00:00Z' },
      { path: 'new.txt', size: 9, modified_at: '2026-10-06T10:01:00Z' },
    ],
    truncated: false,
  })
})

describe('SessionChanges — against git HEAD', () => {
  it('asks the engine for HEAD of the opened file and offers its diff', async () => {
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) =>
        opts?.rev === 'HEAD'
          ? file(path, '# Title\n')
          : file(path, '# Title\nchanged by the agent\n'),
    )
    const user = userEvent.setup()
    show()
    await user.click(await screen.findByText('README.md'))
    // Under its row: what HEAD holds, then what the agent wrote.
    await linesRead('# Title+changed by the agent')
    expect(screen.queryByRole('dialog')).toBeNull()
    // Large, the two texts side by side.
    await user.click(screen.getByRole('button', { name: 'Maximize' }))
    expect(
      screen.getByRole('button', { name: 'Copy README.md' }),
    ).toBeInTheDocument()
    await screen.findByTestId('diff-original')
    expect(screen.getByTestId('diff-original')).toHaveTextContent(/^# Title$/)
    expect(screen.getByTestId('diff-modified')).toHaveTextContent(
      'changed by the agent',
    )
    expect(agentOpsApi.changedFile).toHaveBeenCalledWith(
      'run_1',
      'README.md',
      expect.objectContaining({ rev: 'HEAD' }),
    )
  })

  it('shows a file HEAD does not have as plain text, with no switch and no error', async () => {
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) => {
        if (opts?.rev === 'HEAD') throw notFound()
        return file(path, 'created by the agent\n')
      },
    )
    const user = userEvent.setup()
    const qc = show()
    await user.click(await screen.findByText('new.txt'))
    expect(await screen.findByTestId('changes-file')).toHaveTextContent(
      'created by the agent',
    )
    await waitFor(() =>
      expect(agentOpsApi.changedFile).toHaveBeenCalledWith(
        'run_1',
        'new.txt',
        expect.objectContaining({ rev: 'HEAD' }),
      ),
    )
    await settled(qc)
    expect(
      screen.queryByRole('button', { name: 'Changes since HEAD' }),
    ).toBeNull()
    expect(screen.queryByText(/could not|error/i)).toBeNull()
  })

  it('says the comparison could not be made when HEAD fails for another reason', async () => {
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) => {
        if (opts?.rev === 'HEAD')
          throw new ApiError(500, 'internal', 'filesystem error')
        return file(path, 'current\n')
      },
    )
    const user = userEvent.setup()
    const qc = show()
    await user.click(await screen.findByText('README.md'))
    await settled(qc)
    expect(
      await screen.findByText(
        'The changes could not be read. Try again in a moment.',
      ),
    ).toBeInTheDocument()
    expect(screen.getByTestId('changes-file')).toHaveTextContent('current')
    expect(
      screen.queryByRole('button', { name: 'Changes since HEAD' }),
    ).toBeNull()
  })

  it('does not ask HEAD about a binary or cut-off file, which cannot be compared', async () => {
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) =>
        opts?.rev === 'HEAD'
          ? file(path, 'unexpected')
          : {
              ...file(path, 'cut text'),
              truncated: path === 'README.md',
              binary: path === 'new.txt',
            },
    )
    const user = userEvent.setup()
    const qc = show()
    await user.click(await screen.findByText('README.md'))
    await screen.findByTestId('changes-file')
    await settled(qc)
    await user.click(await screen.findByText('new.txt'))
    await screen.findByText(/binary/i)
    await settled(qc)
    expect(agentOpsApi.changedFile).not.toHaveBeenCalledWith(
      expect.anything(),
      expect.anything(),
      expect.objectContaining({ rev: 'HEAD' }),
    )
  })

  it('opens each file under its row on its diff, one at a time, and large from there', async () => {
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) =>
        file(path, opts?.rev === 'HEAD' ? 'before\n' : 'after\n'),
    )
    const user = userEvent.setup()
    show()
    const opener = await screen.findByRole('button', { name: /README.md/ })
    expect(opener).toHaveAttribute('aria-expanded', 'false')
    await user.click(opener)
    await linesRead('-before+after')
    expect(opener).toHaveAttribute('aria-expanded', 'true')
    const place = document.getElementById(
      opener.getAttribute('aria-controls') ?? '',
    )
    expect(place).toContainElement(screen.getByTestId('changes-file'))
    // Large, and back: the file is still open under its row, which has the focus.
    await user.click(screen.getByRole('button', { name: 'Maximize' }))
    expect(await screen.findByTestId('code-diff')).toBeInTheDocument()
    await user.keyboard('{Escape}')
    await waitFor(() => expect(opener).toHaveFocus())
    expect(screen.queryByTestId('code-diff')).toBeNull()
    await linesRead('-before+after')
    // Another file takes its place; a second click on it folds it.
    const other = screen.getByRole('button', { name: /new.txt/ })
    await user.click(other)
    expect(other).toHaveAttribute('aria-expanded', 'true')
    expect(opener).toHaveAttribute('aria-expanded', 'false')
    await linesRead('-before+after')
    await user.click(other)
    expect(screen.queryByTestId('changes-file')).toBeNull()
  })

  it('says a file reads the same as before when no line of it changed', async () => {
    vi.mocked(agentOpsApi.changedFile).mockImplementation(async (_run, path) =>
      file(path, 'the same\n'),
    )
    const user = userEvent.setup()
    show()
    await user.click(await screen.findByText('README.md'))
    expect(
      await screen.findByText('The file reads the same as before.'),
    ).toBeVisible()
  })

  it('draws the first lines of a long diff, says how many there are and opens it large', async () => {
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) =>
        file(
          path,
          opts?.rev === 'HEAD'
            ? ''
            : Array.from({ length: 1204 }, (_, i) => `line ${i + 1}\n`).join(
                '',
              ),
        ),
    )
    const user = userEvent.setup()
    show()
    await user.click(await screen.findByText('README.md'))
    const all = await screen.findByRole('button', {
      name: 'Show all · 1,204 lines',
    })
    const lines = screen.getByTestId('changes-file')
    expect(lines.children).toHaveLength(200)
    expect(lines).toHaveTextContent('+line 200')
    expect(lines).not.toHaveTextContent('+line 201')
    await user.click(all)
    expect(
      await screen.findByRole('dialog', { name: 'README.md' }),
    ).toBeInTheDocument()
  })

  it('offers no diff against a truncated side, which would compare cut texts', async () => {
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) => ({
        ...file(path, opts?.rev === 'HEAD' ? 'head part' : 'current part'),
        truncated: opts?.rev === 'HEAD',
      }),
    )
    const user = userEvent.setup()
    const qc = show()
    await user.click(await screen.findByText('README.md'))
    await screen.findByTestId('changes-file')
    await waitFor(() =>
      expect(agentOpsApi.changedFile).toHaveBeenCalledTimes(2),
    )
    await settled(qc)
    expect(
      screen.queryByRole('button', { name: 'Changes since HEAD' }),
    ).toBeNull()
  })
})

// V2: the Git panel's View diff opens a file here, on its diff.
describe('SessionChanges — a diff asked for by the Git panel', () => {
  it('opens the asked file on its diff', async () => {
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) =>
        opts?.rev === 'HEAD'
          ? file(path, '# Title\n')
          : file(path, '# Title\nchanged\n'),
    )
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={qc}>
        <SessionChanges
          run={run}
          openRequest={{ run: 'run_1', path: 'new.txt', n: 1 }}
        />
      </QueryClientProvider>,
    )
    expect(await screen.findByTestId('code-diff')).toBeInTheDocument()
    expect(agentOpsApi.changedFile).toHaveBeenCalledWith(
      'run_1',
      'new.txt',
      expect.anything(),
    )
  })
})

describe('SessionChanges — file kinds', () => {
  it("marks each changed file with its kind's icon, by its extension", async () => {
    vi.mocked(agentOpsApi.changes).mockResolvedValue({
      folder: 'repo',
      files: [
        'main.go',
        'package.json',
        'logo.png',
        'LICENSE',
        'Procfile',
        '.env',
        '.gitignore',
      ].map((path) => ({
        path,
        size: 1,
        modified_at: '2026-10-06T10:00:00Z',
      })),
      truncated: false,
    })
    show()
    // The shapes lucide draws for an icon, to tell one glyph from another.
    const shapes = (Icon: LucideIcon) =>
      render(<Icon />).container.querySelector('svg')!.innerHTML
    const glyph = async (path: string) =>
      (await screen.findByText(path)).closest('button')!.querySelector('svg')!
    const drawn = async (path: string) => (await glyph(path)).innerHTML
    // A language with a glyph of its own (Go) is told by its kind; the others by lucide's shapes.
    expect(await glyph('main.go')).toHaveAttribute('data-file-kind', 'go')
    expect(await drawn('package.json')).toBe(shapes(FileBraces))
    expect(await drawn('logo.png')).toBe(shapes(FileImage))
    // A license is text by its well-known name.
    expect(await drawn('LICENSE')).toBe(shapes(FileText))
    // A name the table does not know keeps the plain file glyph.
    expect(await drawn('Procfile')).toBe(shapes(File))
    // A dotfile is named by its extension alone.
    expect(await drawn('.env')).toBe(shapes(FileCog))
    expect(await drawn('.gitignore')).toBe(shapes(FileCog))
  })
})

it('opens a file diff and scopes two edits to the latest or a chosen turn', async () => {
  vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
    available: true,
    turns: [1, 2].map((seq) => ({
      seq,
      prompt: `Edit ${seq}`,
      clipped: false,
      at: '2026-11-07T10:00:00Z',
      open: seq === 2,
      truncated: false,
      files: [{ path: 'README.md', status: 'modified' as const }],
    })),
    files: [{ path: 'README.md', status: 'modified' }],
    truncated: false,
  })
  vi.mocked(agentOpsApi.changedFile).mockImplementation(
    async (_run, path, opts) => {
      const query = opts as { turn?: number; side?: string; rev?: string }
      return file(
        path,
        query.turn === 1 && query.side === 'start'
          ? 'initial\n'
          : (query.turn === 1 && query.side === 'end') ||
              (query.turn === 2 && query.side === 'start')
            ? 'first edit\n'
            : 'second edit\n',
      )
    },
  )
  const user = userEvent.setup()
  show()
  await user.click(
    await within(await screen.findByTestId('changes-list')).findByText(
      'README.md',
    ),
  )
  await linesRead('-initial+second edit')
  await user.selectOptions(
    screen.getByRole('combobox', { name: 'Changes scope' }),
    'latest',
  )
  await user.click(
    await within(await screen.findByTestId('changes-list')).findByText(
      'README.md',
    ),
  )
  await linesRead('-first edit+second edit')
  await user.selectOptions(
    screen.getByRole('combobox', { name: 'Changes scope' }),
    '1',
  )
  await user.click(
    await within(await screen.findByTestId('changes-list')).findByText(
      'README.md',
    ),
  )
  await linesRead('-initial+first edit')
})

it('reviews turn 2 in a wide dialog and sends its line and version to the session', async () => {
  const turn = (seq: number, path: string) => ({
    seq,
    prompt: `Turn ${seq}`,
    clipped: false,
    at: '2026-11-09T12:00:00Z',
    open: false,
    files: [{ path, status: 'modified' as const }],
    truncated: false,
  })
  vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
    available: true,
    turns: [turn(1, 'one.txt'), turn(2, 'two.txt')],
    files: [turn(1, 'one.txt'), turn(2, 'two.txt')].flatMap((t) => t.files),
    truncated: false,
  })
  vi.mocked(agentOpsApi.changedFile).mockImplementation(
    async (_run, path, opts) =>
      file(path, opts?.side === 'start' ? 'before\n' : 'after\n'),
  )
  vi.mocked(agentOpsApi.reviewComment).mockResolvedValue({ accepted: true })
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <SessionChanges run={{ ...run, state: 'running' }} />
    </QueryClientProvider>,
  )
  const user = userEvent.setup()
  await screen.findByRole('option', { name: 'Turn 2' })
  await user.selectOptions(
    screen.getByRole('combobox', { name: 'Changes scope' }),
    '2',
  )
  expect(screen.queryByText('one.txt')).toBeNull()
  await user.click(await screen.findByText('two.txt'))
  await linesRead('-before+after')
  await user.click(screen.getByRole('button', { name: 'Maximize' }))
  expect(
    await screen.findByRole('dialog', { name: 'two.txt' }),
  ).toBeInTheDocument()
  await screen.findByTestId('code-diff')
  expect(agentOpsApi.changedFile).toHaveBeenCalledWith(
    'run_1',
    'two.txt',
    expect.objectContaining({ turn: 2, side: 'start' }),
  )
  expect(agentOpsApi.changedFile).toHaveBeenCalledWith(
    'run_1',
    'two.txt',
    expect.objectContaining({ turn: 2, side: 'end' }),
  )
  await user.click(screen.getByLabelText('Reviewed'))
  await user.click(screen.getByRole('button', { name: 'Maximize' }))
  expect(screen.getByRole('button', { name: 'Restore size' })).toBeVisible()
  await user.type(screen.getByLabelText('Line'), '1')
  await user.type(
    screen.getByLabelText('Comment'),
    'Please explain this change',
  )
  await user.click(screen.getByRole('button', { name: 'Send to the session' }))
  await waitFor(() =>
    expect(agentOpsApi.reviewComment).toHaveBeenCalledWith(
      'run_1',
      expect.any(Object),
      { path: 'two.txt', line: 1, side: 'modified' },
      undefined,
      { tenant: 't1' },
    ),
  )
  expect(
    JSON.stringify(vi.mocked(agentOpsApi.reviewComment).mock.calls.at(-1)?.[1]),
  ).toContain('two.txt, line 1')
  await user.click(screen.getByRole('button', { name: 'All changes' }))
  const listed = within(await screen.findByTestId('changes-list'))
  const two = listed.getByRole('button', { name: /two\.txt/ })
  expect(within(two).getByText('Reviewed')).toBeInTheDocument()
  await user.click(await screen.findByText('two.txt'))
  expect(await screen.findByLabelText('Reviewed')).toBeChecked()
  vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
    branch: 'main',
    branches: ['main'],
    writable: true,
    truncated: false,
    files: [
      { path: 'deleted.txt', index: ' ', worktree: 'D' },
      { path: 'untracked.txt', index: '?', worktree: '?' },
    ],
  })
  vi.mocked(agentOpsApi.changedFile).mockImplementation(
    async (_run, path, opts) => {
      if (
        (path === 'deleted.txt' && !opts?.rev) ||
        (path === 'untracked.txt' && opts?.rev === 'HEAD')
      )
        throw notFound()
      return file(path, opts?.rev === 'HEAD' ? 'removed text\n' : 'new text\n')
    },
  )
  await user.selectOptions(
    screen.getByRole('combobox', { name: 'Changes scope' }),
    'working',
  )
  await user.click(await screen.findByText('deleted.txt'))
  await linesRead('-removed text')
  expect(screen.getByTestId('changes-file').children).toHaveLength(1)
  await user.click(await screen.findByText('untracked.txt'))
  await linesRead('+new text')
  expect(screen.getByTestId('changes-file').children).toHaveLength(1)
})

it('keeps a file marked reviewed after a reload until its content changes', async () => {
  let text = '# Title\nchanged\n'
  vi.mocked(agentOpsApi.changedFile).mockImplementation(
    async (_run, path, opts) =>
      file(path, opts?.rev === 'HEAD' ? '# Title\n' : text),
  )
  const user = userEvent.setup()
  const open = async () => {
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const view = render(
      <QueryClientProvider client={qc}>
        <SessionChanges run={run} />
      </QueryClientProvider>,
    )
    await user.click(await screen.findByText('README.md'))
    await screen.findByLabelText('Reviewed')
    return view
  }
  let view = await open()
  await user.click(screen.getByLabelText('Reviewed'))
  view.unmount()
  view = await open()
  expect(screen.getByLabelText('Reviewed')).toBeChecked()
  view.unmount()
  text = '# Title\nchanged again\n'
  vi.mocked(agentOpsApi.changes).mockResolvedValue({
    folder: 'repo',
    files: [
      { path: 'README.md', size: 36, modified_at: '2026-10-06T10:05:00Z' },
    ],
    truncated: false,
  })
  await open()
  expect(screen.getByLabelText('Reviewed')).not.toBeChecked()
})

// The list says which files the person already reviewed, from the same mark the diff
// sets, so a reload or a second look at the list does not send them back through each.
describe('SessionChanges — reviewed files in the list', () => {
  const mount = () => {
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    return render(
      <QueryClientProvider client={qc}>
        <SessionChanges run={run} />
      </QueryClientProvider>,
    )
  }
  const row = async (name: RegExp) => {
    const list = await screen.findByTestId('changes-list')
    return within(list).findByRole('button', { name })
  }

  it('marks a reviewed file on its row, after a reload too, until it is written again', async () => {
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) =>
        file(path, opts?.rev === 'HEAD' ? '# Title\n' : '# Title\nedit\n'),
    )
    const user = userEvent.setup()
    let view = mount()
    expect(within(await row(/README\.md/)).queryByText('Reviewed')).toBeNull()

    await user.click(await row(/README\.md/))
    await user.click(await screen.findByLabelText('Reviewed'))

    expect(within(await row(/README\.md/)).getByText('Reviewed')).toBeVisible()
    expect(within(await row(/new\.txt/)).queryByText('Reviewed')).toBeNull()
    view.unmount()
    view = mount()
    expect(within(await row(/README\.md/)).getByText('Reviewed')).toBeVisible()
    view.unmount()
    vi.mocked(agentOpsApi.changes).mockResolvedValue({
      folder: 'repo',
      files: [
        { path: 'README.md', size: 31, modified_at: '2026-10-06T10:07:00Z' },
        { path: 'new.txt', size: 9, modified_at: '2026-10-06T10:01:00Z' },
      ],
      truncated: false,
    })
    mount()
    expect(within(await row(/README\.md/)).queryByText('Reviewed')).toBeNull()
  })

  it('marks a reviewed file on its row of the working tree', async () => {
    vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
      branch: 'main',
      branches: ['main'],
      writable: true,
      truncated: false,
      files: [
        { path: 'README.md', index: ' ', worktree: 'M' },
        { path: 'new.txt', index: '?', worktree: '?' },
      ],
    })
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) =>
        file(path, opts?.rev === 'HEAD' ? '# Title\n' : '# Title\nedit\n'),
    )
    const user = userEvent.setup()
    mount()
    await user.selectOptions(
      await screen.findByRole('combobox', { name: 'Changes scope' }),
      'working',
    )

    await user.click(await row(/README\.md/))
    await user.click(await screen.findByLabelText('Reviewed'))

    expect(within(await row(/README\.md/)).getByText('Reviewed')).toBeVisible()
    expect(within(await row(/new\.txt/)).queryByText('Reviewed')).toBeNull()
  })

  // Every scope, marked and read again with nothing changed: still marked, on the
  // row and in the diff.
  it.each([
    ['since the session started', 'session'],
    ['in the working tree', 'working'],
    ['in the latest turn', 'latest'],
    ['in a past turn', '1'],
  ])('keeps a mark %s after a reload, nothing changed', async (_, scope) => {
    const turn = (seq: number, open: boolean) => ({
      seq,
      prompt: `Turn ${seq}`,
      clipped: false,
      at: '2026-10-06T10:00:00Z',
      open,
      files: [
        {
          path: 'README.md',
          status: 'modified' as const,
          added: 1,
          removed: 0,
        },
      ],
      truncated: false,
    })
    vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
      available: true,
      turns: [turn(1, false), turn(2, true)],
      files: turn(2, true).files,
      truncated: false,
    })
    vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
      branch: 'main',
      branches: ['main'],
      writable: true,
      truncated: false,
      files: [{ path: 'README.md', index: ' ', worktree: 'M' }],
    })
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) =>
        file(
          path,
          opts?.rev === 'HEAD' || opts?.side === 'start'
            ? '# Title\n'
            : '# Title\nedit\n',
        ),
    )
    const user = userEvent.setup()
    const scoped = async () => {
      const view = mount()
      await screen.findByRole('option', { name: 'Turn 1' })
      await user.selectOptions(
        screen.getByRole('combobox', { name: 'Changes scope' }),
        scope,
      )
      return view
    }
    const view = await scoped()
    await user.click(await row(/README\.md/))
    await user.click(await screen.findByLabelText('Reviewed'))
    view.unmount()
    await scoped()

    expect(
      await within(await row(/README\.md/)).findByText('Reviewed'),
    ).toBeVisible()
    await user.click(await row(/README\.md/))
    expect(await screen.findByLabelText('Reviewed')).toBeChecked()
  })

  // The folder's read stops walking a large tree, so it may not list a file Git sees
  // changed: nothing then says when the file was last written.
  describe('a file the folder read gives no write time', () => {
    let text = 'export const x = 1\n'
    beforeEach(() => {
      text = 'export const x = 1\n'
      vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
        branch: 'main',
        branches: ['main'],
        writable: true,
        truncated: false,
        files: [{ path: 'web/x.tsx', index: ' ', worktree: 'M' }],
      })
      vi.mocked(agentOpsApi.changedFile).mockImplementation(
        async (_run, path, opts) =>
          file(path, opts?.rev === 'HEAD' ? 'export const x = 0\n' : text),
      )
    })
    const open = async (user: ReturnType<typeof userEvent.setup>) => {
      const view = mount()
      await user.selectOptions(
        await screen.findByRole('combobox', { name: 'Changes scope' }),
        'working',
      )
      await user.click(await row(/x\.tsx/))
      await screen.findByLabelText('Reviewed')
      return view
    }

    it('drops its mark once the agent writes it again, though Git still says M', async () => {
      const user = userEvent.setup()
      const view = await open(user)
      await user.click(screen.getByLabelText('Reviewed'))
      view.unmount()
      text = 'export const x = 2\n'
      await open(user)

      expect(screen.getByLabelText('Reviewed')).not.toBeChecked()
    })

    it('shows no mark on its row, and keeps it in its diff for the same text', async () => {
      const user = userEvent.setup()
      const view = await open(user)
      await user.click(screen.getByLabelText('Reviewed'))

      expect(within(await row(/x\.tsx/)).queryByText('Reviewed')).toBeNull()
      view.unmount()
      await open(user)
      expect(screen.getByLabelText('Reviewed')).toBeChecked()
    })
  })
})

it('shows the lines added and removed beside each changed file', async () => {
  vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
    available: true,
    files: [
      { path: 'README.md', status: 'modified', added: 1, removed: 1 },
      { path: 'new.txt', status: 'added', added: 1 },
    ],
    truncated: false,
    turns: [
      {
        seq: 1,
        prompt: 'Turn 1',
        clipped: false,
        at: '2026-11-09T12:00:00Z',
        open: true,
        files: [
          { path: 'README.md', status: 'modified', added: 1, removed: 1 },
          { path: 'new.txt', status: 'added', added: 1 },
        ],
        truncated: false,
      },
    ],
  })
  show()
  const list = await screen.findByTestId('changes-list')
  const readme = within(list).getByText('README.md').closest('button')!
  expect(readme).toHaveTextContent('+1')
  expect(readme).toHaveTextContent('−1')
  const added = within(list).getByText('new.txt').closest('button')!
  expect(added).toHaveTextContent('+1')
  expect(added).not.toHaveTextContent('−')
})

it('shows the line counts returned for ordinary session changes without a status', async () => {
  vi.mocked(agentOpsApi.changes).mockResolvedValue({
    folder: 'repo',
    files: [
      {
        path: 'README.md',
        size: 30,
        modified_at: '2026-11-14T00:00:00Z',
        added: 2,
        removed: 1,
      },
    ],
    truncated: false,
  })
  show()
  const row = await screen.findByRole('button', { name: /README\.md/ })
  expect(row).toHaveTextContent('+2')
  expect(row).toHaveTextContent('−1')
})

// Reads without line counts show none, rather than a misleading «+0 −0».
it('writes no line counts on rows whose read has none', async () => {
  vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
    branch: 'main',
    branches: ['main'],
    writable: true,
    truncated: false,
    files: [{ path: 'README.md', index: ' ', worktree: 'M' }],
  })
  const user = userEvent.setup()
  show()
  const folder = await screen.findByTestId('changes-list')
  expect(within(folder).getByText('README.md')).toBeInTheDocument()
  expect(folder).not.toHaveTextContent(/[+−]\d/)

  await user.selectOptions(
    screen.getByRole('combobox', { name: 'Changes scope' }),
    'working',
  )

  await screen.findByRole('button', { name: /README\.md/ })
  expect(screen.getByTestId('changes-list')).not.toHaveTextContent(/[+−]\d/)
})

// A session that works in its Git folder directly offers its uncommitted changes against
// the folder's last commit, in the same view as a worktree branch; a folder that is not a
// Git repository (404) keeps the scopes it has today.
describe('SessionChanges — a session in its own Git folder', () => {
  const inFolder = { ...run, workspace_path: '/srv/repo' } as RunDTO
  const scopes = () =>
    screen.getAllByRole('option').map((option) => option.textContent)

  it('does not ask a plain folder for a Git diff', async () => {
    vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
      branch: '',
      branches: [],
      files: [],
      truncated: false,
      writable: true,
      repository: false,
    } as Awaited<ReturnType<typeof agentOpsApi.gitStatus>>)
    const qc = show(inFolder)
    await settled(qc)
    expect(agentOpsApi.worktreeDiff).not.toHaveBeenCalled()
    expect(screen.queryByRole('combobox')).toBeNull()
    expect(
      screen.getByText(/This folder is not a Git repository/),
    ).toBeVisible()
  })

  it('offers its uncommitted changes against the last commit', async () => {
    vi.mocked(agentOpsApi.worktreeDiff).mockResolvedValue({
      branch: 'main',
      base: '0123456789abcdef0123456789abcdef01234567',
      head: '',
      working_tree: true,
      files: [{ path: 'notes.txt', status: 'added' }],
      truncated: false,
    })
    const user = userEvent.setup()
    show(inFolder)

    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Changes scope' }),
      await screen.findByRole('option', { name: 'Uncommitted changes' }),
    )

    const range = await screen.findByTestId('branch-changes-range')
    expect(range).toHaveTextContent('Since the last commit on main.')
    expect(
      within(screen.getByTestId('branch-changes-list')).getByText('notes.txt'),
    ).toBeInTheDocument()
  })

  it('offers it for a folder with no commit yet, to say so', async () => {
    vi.mocked(agentOpsApi.worktreeDiff).mockRejectedValue(
      new ApiError(
        409,
        'no_commit',
        'this folder has no commit yet to compare with',
      ),
    )
    const user = userEvent.setup()
    show(inFolder)

    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Changes scope' }),
      await screen.findByRole('option', { name: 'Uncommitted changes' }),
    )

    expect(
      await screen.findByText(
        'This folder has no commit yet, so there is nothing to compare with.',
      ),
    ).toBeInTheDocument()
  })

  // Before its first commit only Git's status lists the files the folder held
  // before the session: the Working tree stays beside «Uncommitted changes».
  it('keeps the Working tree, listing its files, in a folder with no commit yet', async () => {
    vi.mocked(agentOpsApi.worktreeDiff).mockRejectedValue(
      new ApiError(
        409,
        'no_commit',
        'this folder has no commit yet to compare with',
      ),
    )
    vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
      branch: 'main',
      branches: ['main'],
      writable: true,
      truncated: false,
      files: [{ path: 'draft.md', index: '?', worktree: '?' }],
    })
    const user = userEvent.setup()
    const qc = show(inFolder)

    await settled(qc)
    expect(scopes()).toEqual([
      'Since session started',
      'Working tree',
      'Uncommitted changes',
      'Latest turn',
    ])
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Changes scope' }),
      'working',
    )
    expect(await screen.findByText('draft.md')).toBeInTheDocument()
  })

  it('keeps the scopes of today for a folder that is not a Git repository', async () => {
    vi.mocked(agentOpsApi.worktreeDiff).mockRejectedValue(
      new ApiError(
        404,
        'not_found',
        'this session has no worktree of its own to compare',
      ),
    )
    const qc = show(inFolder)

    await waitFor(() => expect(agentOpsApi.worktreeDiff).toHaveBeenCalled())
    await settled(qc)
    expect(scopes()).toEqual([
      'Since session started',
      'Working tree',
      'Latest turn',
    ])
  })

  // The folder's Git status and its diff against the last commit compare the same
  // thing: the folder's uncommitted work is one scope, «Uncommitted changes».
  it('offers its uncommitted work as one scope, and no turn before the first', async () => {
    vi.mocked(agentOpsApi.worktreeDiff).mockResolvedValue({
      branch: 'main',
      base: '0123456789abcdef0123456789abcdef01234567',
      head: '',
      working_tree: true,
      files: [],
      truncated: false,
    })
    const qc = show(inFolder)

    await settled(qc)
    expect(scopes()).toEqual(['Since session started', 'Uncommitted changes'])
  })

  it('names its only scope, with no picker, in a folder that is not a Git repository', async () => {
    vi.mocked(agentOpsApi.worktreeDiff).mockRejectedValue(
      new ApiError(404, 'not_a_git_repository', 'not a Git repository'),
    )
    const qc = show(inFolder)

    await settled(qc)
    expect(screen.queryByRole('combobox')).toBeNull()
    expect(screen.getByText('Since session started')).toBeInTheDocument()
    expect(
      screen.getByText(
        'This folder is not a Git repository. The files the session changed are still listed.',
      ),
    ).toBeInTheDocument()
    expect(
      within(screen.getByTestId('changes-list')).getByText('README.md'),
    ).toBeInTheDocument()
  })

  it('stops reading the Git status of a folder that is not a Git repository', async () => {
    vi.useFakeTimers()
    try {
      vi.mocked(agentOpsApi.gitStatus).mockRejectedValue(
        new ApiError(404, 'not_a_git_repository', 'not a Git repository'),
      )
      show({ ...run, state: 'running' } as RunDTO)
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0)
      })
      const scope = screen.getByRole('combobox', { name: 'Changes scope' })
      fireEvent.change(scope, { target: { value: 'working' } })
      // Past two polls of a working session: no read makes it a repository.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(12_000)
      })
      expect(agentOpsApi.gitStatus).toHaveBeenCalledTimes(1)
      expect(
        screen.getByText(
          'This folder is not a Git repository. The files the session changed are still listed.',
        ),
      ).toBeInTheDocument()
      expect(
        within(screen.getByTestId('changes-list')).getByText('README.md'),
      ).toBeInTheDocument()
      expect(screen.queryByText(/could not be read/)).toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })

  it('stops asking Git for its status once Uncommitted changes stands for it', async () => {
    vi.useFakeTimers()
    try {
      let answer: (diff: RunWorktreeDiffDTO) => void = () => {}
      vi.mocked(agentOpsApi.worktreeDiff).mockReturnValue(
        new Promise<RunWorktreeDiffDTO>((resolve) => {
          answer = resolve
        }),
      )
      vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
        branch: 'main',
        branches: ['main'],
        writable: true,
        truncated: false,
        files: [],
      })
      show({ ...inFolder, state: 'running' } as RunDTO)
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0)
      })
      const scope = screen.getByRole('combobox', { name: 'Changes scope' })
      fireEvent.change(scope, { target: { value: 'working' } })
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0)
      })
      expect(agentOpsApi.gitStatus).toHaveBeenCalledTimes(1)
      // The folder's diff answers: the Working tree is no longer a scope.
      await act(async () => {
        answer({
          branch: 'main',
          base: '0123456789abcdef0123456789abcdef01234567',
          head: '',
          working_tree: true,
          files: [],
          truncated: false,
        })
        await vi.advanceTimersByTimeAsync(12_000)
      })
      expect(scopes()).not.toContain('Working tree')
      expect(agentOpsApi.gitStatus).toHaveBeenCalledTimes(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('keeps saying a Git status read failed when the engine names no reason', async () => {
    vi.mocked(agentOpsApi.gitStatus).mockRejectedValue(
      new ApiError(404, 'not_found', 'not found'),
    )
    const user = userEvent.setup()
    show()
    await user.selectOptions(
      await screen.findByRole('combobox', { name: 'Changes scope' }),
      'working',
    )

    expect(
      await screen.findByText(
        'The changes could not be read. Try again in a moment.',
      ),
    ).toBeInTheDocument()
  })
})

// The Changes list as direction A2 draws it (CONCEPT §4.5): one boxed list named with its
// count, a row per file that is one button, its counts in words for a screen reader, and
// the «cut» line under the list rather than in it.
describe('SessionChanges — the list', () => {
  const counted = (
    path: string,
    status: 'added' | 'modified' | 'deleted',
    added?: number,
    removed?: number,
  ) => ({ path, status, added, removed })

  it('lists the changed files as one boxed list, each with its counts and its mark', async () => {
    const files = [
      counted('README.md', 'modified', 2, 1),
      counted('src/new.ts', 'added', 3, 0),
      counted('docs/old.md', 'deleted', 0, 4),
    ]
    vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
      available: true,
      turns: [
        {
          seq: 1,
          prompt: 'Edit',
          clipped: false,
          at: '2026-11-07T10:00:00Z',
          open: false,
          truncated: false,
          files,
        },
      ],
      files,
      truncated: true,
    })
    vi.mocked(agentOpsApi.changes).mockResolvedValue({
      folder: 'repo',
      files: files.map((f) => ({
        path: f.path,
        size: 9,
        modified_at: '2026-11-07T10:00:00Z',
      })),
      truncated: false,
    })
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) =>
        file(path, opts?.side === 'start' ? 'old\n' : 'new\n'),
    )
    const user = userEvent.setup()
    show()

    const list = await screen.findByRole('list', { name: 'Changed files, 3' })
    expect(list).toHaveAttribute('data-slot', 'boxed-list')
    const rows = within(list).getAllByRole('listitem')
    expect(rows).toHaveLength(3)
    for (const row of rows) {
      expect(row).toHaveAttribute('data-slot', 'boxed-list-row')
      // One tab stop per row: the row is its one button.
      expect(within(row).getAllByRole('button')).toHaveLength(1)
    }
    // The counts are read in words, never as the signs alone.
    const readme = within(rows[0]).getByRole('button')
    expect(readme).toHaveAccessibleName(/README\.md.*2 added, 1 removed/)
    expect(within(rows[1]).getByRole('button')).toHaveAccessibleName(/3 added$/)
    expect(within(rows[2]).getByRole('button')).toHaveAccessibleName(
      /4 removed$/,
    )
    // The cut listing is said under the list, not as one of its rows.
    const cut = screen.getByText('Showing the newest 3 files.')
    expect(list).not.toContainElement(cut)

    await user.click(readme)
    await user.click(await screen.findByLabelText('Reviewed'))
    await user.click(readme)
    const marked = within(
      await screen.findByRole('list', { name: 'Changed files, 3' }),
    ).getAllByRole('listitem')
    expect(within(marked[0]).getByText('Reviewed')).toBeVisible()
    expect(within(marked[1]).queryByText('Reviewed')).toBeNull()
  })

  it('opens the diff on the first changed file from View diff', async () => {
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) =>
        file(
          path,
          opts?.rev === 'HEAD' ? `${path} at HEAD\n` : `${path} now\n`,
        ),
    )
    const user = userEvent.setup()
    show()

    await screen.findByRole('list', { name: 'Changed files, 2' })
    await user.click(screen.getByRole('button', { name: 'View diff' }))
    expect(
      await screen.findByRole('dialog', { name: 'README.md' }),
    ).toBeInTheDocument()
    expect(await screen.findByTestId('diff-modified')).toHaveTextContent(
      'README.md now',
    )
    // Inside the diff, the scope's files: the next one opens without leaving it.
    await user.click(screen.getByRole('combobox', { name: 'File' }))
    await user.click(await screen.findByRole('option', { name: 'new.txt' }))
    expect(
      await screen.findByRole('dialog', { name: 'new.txt' }),
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(screen.getByTestId('diff-modified')).toHaveTextContent(
        'new.txt now',
      ),
    )
  })

  it('says why View diff cannot open a scope with no changed file', async () => {
    vi.mocked(agentOpsApi.changes).mockResolvedValue({
      folder: 'repo',
      files: [],
      truncated: false,
    })
    const user = userEvent.setup()
    show()

    const view = await screen.findByRole('button', { name: 'View diff' })
    expect(view).toHaveAttribute('aria-disabled', 'true')
    expect(view).toHaveAccessibleDescription('No file changed in this scope.')
    await user.click(view)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('says a turn whose files could not be read instead of listing none', async () => {
    vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
      available: true,
      turns: [
        {
          seq: 1,
          prompt: 'one',
          clipped: false,
          at: '2026-11-09T12:00:00Z',
          open: true,
          files: [],
          truncated: false,
          files_unreadable: true,
        },
      ],
      files: [],
      truncated: false,
    })
    const user = userEvent.setup()
    show()

    await screen.findByRole('option', { name: 'Turn 1' })
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Changes scope' }),
      '1',
    )
    expect(await screen.findByTestId('turn-unreadable')).toHaveTextContent(
      'The files of this turn could not be read',
    )
    expect(screen.queryByTestId('changes-list')).toBeNull()
    expect(screen.queryByText('No file has changed yet.')).toBeNull()
  })
})

// The regression, measured at 1440 px in the Changes tab: the folder's name and the
// comparison shared one line and both were cut («Changes i…», «Since session starte»).
// jsdom has no layout, so the classes are the check.
describe('SessionChanges — the heading in a narrow rail', () => {
  it('puts the comparison under the folder, whole, rather than cut both', async () => {
    vi.mocked(agentOpsApi.changedFile).mockImplementation(
      async (_run, path, opts) =>
        file(path, opts?.rev === 'HEAD' ? 'before\n' : 'after\n'),
    )
    const user = userEvent.setup()
    show()
    const heading = await screen.findByTestId('changes-heading')
    const title = await within(heading).findByRole('heading', {
      name: 'Changes in repo',
    })
    const picker = within(heading).getByRole('combobox', {
      name: 'Changes scope',
    })
    expect(picker).toHaveDisplayValue('Since session started')
    // The line breaks before the picker when both do not fit: the folder's name with its
    // icon is one group as wide as its words, cut only when it alone is wider than the line.
    expect(heading).toHaveClass('flex-wrap')
    const folder = title.parentElement as HTMLElement
    expect(folder.parentElement).toBe(heading)
    expect(folder).toHaveClass('flex-auto', 'min-w-0')
    expect(title).toHaveClass('min-w-0', 'truncate')
    expect(title).not.toHaveClass('flex-1')
    // The picker may take the whole line it wraps to: no share of the line holds it.
    expect(picker).toHaveClass('max-w-full')
    expect(picker).not.toHaveClass('max-w-[60%]')
    // Over a diff it keeps to 60% of the dialog, as before.
    await user.click(await screen.findByRole('button', { name: /README.md/ }))
    await user.click(await screen.findByRole('button', { name: 'Maximize' }))
    expect(await screen.findByTestId('code-diff')).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: 'Changes scope' })).toHaveClass(
      'max-w-[60%]',
    )
  })
})

describe('SessionChanges — without folder content read', () => {
  it('lists changed paths without offering file open or diff when folder content read is denied', async () => {
    auth.canReadContent = false
    const user = userEvent.setup()
    const folderRun = { ...run, workspace_ref: 'ws_1' } as unknown as RunDTO
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={qc}>
        <SessionChanges
          run={folderRun}
          openRequest={{ run: 'run_1', path: 'README.md', n: 1 }}
        />
      </QueryClientProvider>,
    )
    const list = await screen.findByTestId('changes-list')
    expect(within(list).getByText('README.md')).toBeInTheDocument()
    expect(within(list).queryByRole('button')).toBeNull()
    expect(screen.queryByRole('button', { name: 'View diff' })).toBeNull()
    await user.click(within(list).getByText('README.md'))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(agentOpsApi.changedFile).not.toHaveBeenCalled()
  })
})
