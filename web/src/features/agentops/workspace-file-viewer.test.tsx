// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ComponentProps } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)
const auth = vi.hoisted(() => ({ tenant: 't1' as string | null }))
const TEST_PRINCIPAL = {
  kind: 'user' as const,
  actor: 'alice',
  user_id: 'alice',
}
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: auth.tenant,
    principal: TEST_PRINCIPAL,
    can: () => true,
  }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: {
    readFile: vi.fn(),
    statFile: vi.fn(),
    moveFile: vi.fn(),
    deleteFile: vi.fn(),
  },
}))

vi.mock('@/lib/api/download', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/download')>()),
  downloadBlob: vi.fn(),
}))

import { downloadBlob } from '@/lib/api/download'
import { ApiError } from '@/lib/api/errors'
import { agentOpsApi } from '@/lib/api/sessions/api'
import './i18n'
import type {
  FileReadResponse,
  RunDTO,
  WorkspaceDTO,
} from '@/lib/api/sessions/types'
import {
  clearDraftCitations,
  readDraftCitations,
} from '@/features/sessions/citations'
import { COMPOSER_INPUT_ID } from '@/components/layout/work-composer-id'
import { readSessionDraft, sessionDraftKey } from '@/lib/session-drafts'
import { FileViewer } from './workspace-file-viewer'

const workspace: WorkspaceDTO = {
  workspace_ref: 'ws_1',
  name: 'repo',
  root_path: '/srv/repo',
  mount_mode: 'rw',
  max_read_bytes: 1 << 20,
  dlp_mode: 'off',
  state: 'active',
}

function text(path: string, content: string): FileReadResponse {
  return { path, size: content.length, encoding: 'utf-8', content }
}

function binary(path: string, content: string): FileReadResponse {
  return { path, size: content.length, encoding: 'base64', content }
}

type ViewerProps = Partial<ComponentProps<typeof FileViewer>> & {
  path: string
  file: FileReadResponse
}

function viewerTree(qc: QueryClient, props: ViewerProps) {
  return (
    <QueryClientProvider client={qc}>
      <FileViewer
        workspace={workspace}
        writable={false}
        editing={false}
        editValue=""
        onEdit={() => {}}
        onCancel={() => {}}
        onChange={() => {}}
        onSave={() => {}}
        saving={false}
        onDeleted={() => {}}
        onMoved={() => {}}
        {...props}
      />
    </QueryClientProvider>
  )
}

function show(props: ViewerProps) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const view = render(viewerTree(qc, props))
  return {
    ...view,
    update: (next: ViewerProps) => view.rerender(viewerTree(qc, next)),
  }
}

beforeEach(() => {
  auth.tenant = 't1'
  vi.mocked(agentOpsApi.deleteFile).mockReset()
  vi.mocked(downloadBlob).mockClear()
  vi.mocked(agentOpsApi.statFile).mockClear()
  vi.mocked(agentOpsApi.moveFile).mockClear()
  vi.mocked(agentOpsApi.readFile).mockImplementation(async (_ws, path) =>
    text(path, 'committed\n'),
  )
})

// jsdom has no object URLs: a test that frames a PDF gets counting stand-ins, put back after.
const realObjectUrls = {
  create: URL.createObjectURL,
  revoke: URL.revokeObjectURL,
}
afterEach(() => {
  URL.createObjectURL = realObjectUrls.create
  URL.revokeObjectURL = realObjectUrls.revoke
})

function stubObjectUrls() {
  const made: Blob[] = []
  const revoked: string[] = []
  URL.createObjectURL = ((blob: Blob) => {
    made.push(blob)
    return `blob:pdf-${made.length}`
  }) as typeof URL.createObjectURL
  URL.revokeObjectURL = ((url: string) => {
    revoked.push(url)
  }) as typeof URL.revokeObjectURL
  return { made, revoked }
}

describe('FileViewer rendered documents', () => {
  it('renders an .htm file in a frame with no script and no origin', async () => {
    show({ path: 'page.htm', file: text('page.htm', '<h1>Page</h1>') })

    const frame = await screen.findByTitle('HTML preview: page.htm')
    expect(frame).toHaveAttribute('sandbox', '')
    expect(frame).toHaveAttribute('srcdoc', expect.stringContaining('<h1>'))
    expect(frame).not.toHaveAttribute('src')
  })

  it('renders a .markdown file as Markdown', async () => {
    show({
      path: 'notes.markdown',
      file: text('notes.markdown', '# Guide\n'),
    })

    expect(
      await screen.findByRole('heading', { name: 'Guide', level: 2 }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('textbox')).toBeNull()
  })

  it('never paints HTML written inside Markdown as elements', async () => {
    const doc = '# Guide\n\n<img src="x" alt="planted" onerror="alert(1)">\n'
    show({ path: 'a.md', file: text('a.md', doc) })

    expect(
      await screen.findByRole('heading', { name: 'Guide', level: 2 }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('img', { name: 'planted' })).toBeNull()
  })

  it('renders a PDF in a frame on a blob URL of its bytes, and still offers it to download', async () => {
    const { made, revoked } = stubObjectUrls()
    const pdf = binary('docs/guide.pdf', btoa('%PDF-1.7 hello'))
    const { container, unmount } = show({
      path: 'docs/guide.pdf',
      file: { ...pdf, size: 2048 },
    })

    // The viewer is the browser's own: the frame carries no srcdoc and no sandbox (a
    // sandboxed frame cannot start it), and the bytes are typed application/pdf, so
    // a file named .pdf that holds HTML is never read as HTML.
    const frame = await screen.findByTitle('PDF preview: docs/guide.pdf')
    expect(frame.tagName).toBe('IFRAME')
    expect(frame).toHaveAttribute('src', 'blob:pdf-1')
    expect(frame).not.toHaveAttribute('srcdoc')
    expect(frame).not.toHaveAttribute('sandbox')
    expect(container.querySelectorAll('embed, object')).toHaveLength(0)
    expect(made).toHaveLength(1)
    expect(made[0]!.type).toBe('application/pdf')
    expect(made[0]!.size).toBe('%PDF-1.7 hello'.length)

    // The file stays reachable by name and size, and by download, where a browser
    // has no inline viewer.
    const note = screen.getByText(
      'If the PDF does not show above, download the file to read it.',
    ).parentElement!
    expect(within(note).getByTitle('docs/guide.pdf')).toBeVisible()
    expect(within(note).getByText('2 KiB')).toBeVisible()
    expect(downloadBlob).not.toHaveBeenCalled()
    const user = userEvent.setup()
    await user.click(within(note).getByRole('button', { name: 'Download' }))
    expect(downloadBlob).toHaveBeenCalledTimes(1)
    const [blob, name] = vi.mocked(downloadBlob).mock.calls[0]!
    expect(name).toBe('guide.pdf')
    expect(blob.type).toBe('application/octet-stream')
    expect(blob.size).toBe('%PDF-1.7 hello'.length)

    // Leaving the file releases the URL.
    expect(revoked).toEqual([])
    unmount()
    expect(revoked).toEqual(['blob:pdf-1'])
  })

  it('makes one blob per PDF and releases the last when another file is opened', async () => {
    const { revoked } = stubObjectUrls()
    const view = show({
      path: 'a.pdf',
      file: binary('a.pdf', btoa('%PDF-1.7 a')),
    })
    expect(await screen.findByTitle('PDF preview: a.pdf')).toHaveAttribute(
      'src',
      'blob:pdf-1',
    )
    view.update({ path: 'b.pdf', file: binary('b.pdf', btoa('%PDF-1.7 b')) })
    expect(await screen.findByTitle('PDF preview: b.pdf')).toHaveAttribute(
      'src',
      'blob:pdf-2',
    )
    expect(revoked).toEqual(['blob:pdf-1'])
  })

  it('shows no viewer for a PDF whose bytes do not decode, and keeps the Download note', async () => {
    const { made } = stubObjectUrls()
    show({ path: 'bad.pdf', file: binary('bad.pdf', '%%% not base64 %%%') })

    const frame = await screen.findByTitle('PDF preview: bad.pdf')
    expect(frame).not.toHaveAttribute('src')
    expect(made).toHaveLength(0)
    const note = screen.getByText(
      'If the PDF does not show above, download the file to read it.',
    ).parentElement!
    expect(within(note).getByRole('button', { name: 'Download' })).toBeVisible()
  })

  it('never offers a PDF cut at the read limit as if it were whole', () => {
    const { made } = stubObjectUrls()
    const pdf = binary('docs/guide.pdf', btoa('%PDF-1.7 cut'))
    const { container } = show({
      path: 'docs/guide.pdf',
      file: { ...pdf, size: 12 << 20, truncated: true },
    })

    // The toolbar names the path too: the box is the one that says the limit.
    const limit = screen.getByText(/read limit of 1 MiB/)
    expect(limit).toBeVisible()
    const note = limit.parentElement!
    expect(within(note).getByTitle('docs/guide.pdf')).toBeVisible()
    expect(within(note).getByText('12 MiB')).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Download' })).toBeNull()
    expect(container.querySelector('iframe, embed, object')).toBeNull()
    // A cut file is no document: nothing is framed and no URL is made for it.
    expect(made).toHaveLength(0)
  })
})

describe('FileViewer download', () => {
  it('offers no Download for a text file cut at the read limit', () => {
    show({
      path: 'big.log',
      file: {
        ...text('big.log', 'first lines'),
        size: 9 << 20,
        truncated: true,
      },
    })

    expect(screen.getByText(/read limit of 1 MiB/)).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Download' })).toBeNull()
    expect(screen.queryByRole('button', { name: /more/i })).toBeNull()
  })
})

describe('FileViewer writes', () => {
  const cut = {
    ...text('big.md', '# The first part'),
    size: 9 << 20,
    truncated: true,
  }

  it('offers no Edit for a file cut at the read limit, so nothing replaces it', () => {
    const onEdit = vi.fn()
    show({ path: 'big.md', file: cut, writable: true, onEdit })

    expect(screen.getByText(/read limit of 1 MiB/)).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull()
    expect(onEdit).not.toHaveBeenCalled()
  })

  it('offers no Save for a cut file even with a draft open', () => {
    const onSave = vi.fn()
    show({ path: 'big.md', file: cut, writable: true, editing: true, onSave })

    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeVisible()
    expect(onSave).not.toHaveBeenCalled()
  })

  it('keeps Move and Delete in the menu of a cut file, but no Download', async () => {
    const user = userEvent.setup()
    show({ path: 'big.md', file: cut, writable: true })

    await user.click(screen.getByRole('button', { name: 'More actions' }))
    const menu = await screen.findByRole('menu')
    expect(within(menu).getByRole('menuitem', { name: /Move/ })).toBeVisible()
    expect(within(menu).getByRole('menuitem', { name: 'Delete' })).toBeVisible()
    expect(
      within(menu).queryByRole('menuitem', { name: 'Download' }),
    ).toBeNull()
  })
})

describe('FileViewer move', () => {
  it('refuses to move onto a name that exists, sending no move', async () => {
    vi.mocked(agentOpsApi.statFile).mockResolvedValue({
      name: 'b.md',
      path: 'b.md',
      type: 'file',
      size: 1,
      mode: '0644',
      mtime: '2026-11-11T00:00:00Z',
    })
    const user = userEvent.setup()
    show({ path: 'a.md', file: text('a.md', '# A\n'), writable: true })
    await user.click(screen.getByRole('button', { name: /Move/ }))
    const dialog = await screen.findByRole('dialog')
    const to = within(dialog).getByRole('textbox')
    await user.clear(to)
    await user.type(to, 'b.md')
    await user.click(within(dialog).getByRole('button', { name: /Move/ }))

    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'b.md already exists in this folder.',
    )
    expect(to).toHaveFocus()
    expect(to).toHaveAttribute('aria-invalid', 'true')
    expect(to).toHaveAccessibleDescription(
      'b.md already exists in this folder.',
    )
    expect(agentOpsApi.moveFile).not.toHaveBeenCalled()
  })

  it('says the name is taken when the engine refuses the move', async () => {
    vi.mocked(agentOpsApi.statFile).mockRejectedValue(
      new ApiError(404, 'not_found', 'missing'),
    )
    vi.mocked(agentOpsApi.moveFile).mockRejectedValue(
      new ApiError(409, 'conflict', 'A file with this name already exists.'),
    )
    const user = userEvent.setup()
    show({ path: 'a.md', file: text('a.md', '# A\n'), writable: true })
    await user.click(screen.getByRole('button', { name: /Move/ }))
    const dialog = await screen.findByRole('dialog')
    const to = within(dialog).getByRole('textbox')
    await user.clear(to)
    await user.type(to, 'b.md')
    await user.click(within(dialog).getByRole('button', { name: /Move/ }))

    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'b.md already exists in this folder.',
    )
    expect(to).toHaveFocus()
  })

  it('moves nothing when it cannot tell whether the name is free', async () => {
    vi.mocked(agentOpsApi.statFile).mockRejectedValue(
      new ApiError(500, 'internal', 'stat failed'),
    )
    const user = userEvent.setup()
    show({ path: 'a.md', file: text('a.md', '# A\n'), writable: true })
    await user.click(screen.getByRole('button', { name: /Move/ }))
    const dialog = await screen.findByRole('dialog')
    const to = within(dialog).getByRole('textbox')
    await user.clear(to)
    await user.type(to, 'b.md')
    const move = within(dialog).getByRole('button', { name: /Move/ })
    await user.click(move)

    await waitFor(() => expect(agentOpsApi.statFile).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(move).toBeEnabled())
    expect(agentOpsApi.moveFile).not.toHaveBeenCalled()
  })
})

// THE ENTRY SHOWN IS THE ENTRY ACTED ON. A symbolic link opens under its own name and a
// name may begin or end with a space: Delete and Move send that name untouched, so the
// engine acts on that entry, never on what a link leads to or on the file beside it whose
// name has no space.
describe('FileViewer delete and move name the entry shown', () => {
  it.each(['latest.log', 'a.txt ', ' b.txt', 'docs/current link'])(
    'deletes %j by the name shown',
    async (path) => {
      vi.mocked(agentOpsApi.deleteFile).mockResolvedValue({ deleted: true })
      const onDeleted = vi.fn()
      const user = userEvent.setup()
      show({ path, file: text(path, 'shown\n'), writable: true, onDeleted })
      await user.click(screen.getByRole('button', { name: 'More actions' }))
      await user.click(
        within(await screen.findByRole('menu')).getByRole('menuitem', {
          name: 'Delete',
        }),
      )
      await user.click(
        within(await screen.findByRole('dialog')).getByRole('button', {
          name: 'Delete',
        }),
      )
      await waitFor(() => expect(onDeleted).toHaveBeenCalledOnce())
      expect(agentOpsApi.deleteFile).toHaveBeenCalledExactlyOnceWith(
        'ws_1',
        path,
        false,
        { tenant: 't1' },
      )
    },
  )

  it.each(['latest.log', 'a.txt ', ' b.txt'])(
    'moves %j by the name shown',
    async (path) => {
      vi.mocked(agentOpsApi.statFile).mockRejectedValue(
        new ApiError(404, 'not_found', 'missing'),
      )
      vi.mocked(agentOpsApi.moveFile).mockResolvedValue({ moved: true })
      const onMoved = vi.fn()
      const user = userEvent.setup()
      show({ path, file: text(path, 'shown\n'), writable: true, onMoved })
      await user.click(screen.getByRole('button', { name: 'More actions' }))
      await user.click(
        within(await screen.findByRole('menu')).getByRole('menuitem', {
          name: /Move/,
        }),
      )
      const dialog = await screen.findByRole('dialog')
      const to = within(dialog).getByRole('textbox')
      await user.clear(to)
      await user.type(to, 'renamed.log')
      await user.click(within(dialog).getByRole('button', { name: /Move/ }))

      await waitFor(() => expect(onMoved).toHaveBeenCalledWith('renamed.log'))
      expect(agentOpsApi.moveFile).toHaveBeenCalledExactlyOnceWith(
        'ws_1',
        path,
        'renamed.log',
        { tenant: 't1' },
      )
    },
  )

  it('never moves a name that ends in a space onto the file beside it', async () => {
    // The destination a person types is trimmed; the name shown is not. Left as it
    // opens, the destination of "a.txt " is "a.txt", which exists: nothing is moved.
    vi.mocked(agentOpsApi.statFile).mockResolvedValue({
      name: 'a.txt',
      path: 'a.txt',
      type: 'file',
      size: 1,
      mode: '0644',
      mtime: '2026-11-11T00:00:00Z',
    })
    vi.mocked(agentOpsApi.moveFile).mockResolvedValue({ moved: true })
    const user = userEvent.setup()
    show({ path: 'a.txt ', file: text('a.txt ', 'spaced\n'), writable: true })
    await user.click(screen.getByRole('button', { name: /Move/ }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByRole('textbox')).toHaveValue('a.txt ')
    await user.click(within(dialog).getByRole('button', { name: /Move/ }))

    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'a.txt already exists in this folder.',
    )
    expect(agentOpsApi.statFile).toHaveBeenCalledWith('ws_1', 'a.txt')
    expect(agentOpsApi.moveFile).not.toHaveBeenCalled()
  })
})

// A DELETE PAUSED OFFLINE DELETES IN THE TENANT IT WAS CONFIRMED IN, and a move moves
// there. The tenant travels in the mutation's variables, not in the closure
// react-query refreshes on a render, so a switch in between cannot move either.
describe('FileViewer — a paused write keeps its tenant', () => {
  it('deletes in the tenant Delete was confirmed in', async () => {
    vi.mocked(agentOpsApi.deleteFile).mockResolvedValue({ deleted: true })
    const user = userEvent.setup()
    const props = { path: 'a.md', file: text('a.md', '# A\n'), writable: true }
    const view = show(props)
    await user.click(screen.getByRole('button', { name: 'More actions' }))
    await user.click(
      within(await screen.findByRole('menu')).getByRole('menuitem', {
        name: 'Delete',
      }),
    )
    const dialog = await screen.findByRole('dialog')
    onlineManager.setOnline(false)
    try {
      await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
      expect(agentOpsApi.deleteFile).not.toHaveBeenCalled()

      auth.tenant = 't2'
      view.update(props)
      act(() => onlineManager.setOnline(true))

      await waitFor(() =>
        expect(agentOpsApi.deleteFile).toHaveBeenCalledWith(
          'ws_1',
          'a.md',
          false,
          { tenant: 't1' },
        ),
      )
    } finally {
      onlineManager.setOnline(true)
    }
  })
})

describe('FileViewer source view', () => {
  it('counts the lines of a whole text file beside its path', () => {
    show({ path: 'a.txt', file: text('a.txt', 'one\ntwo\nthree\n') })
    expect(screen.getByText('Lines: 3')).toBeVisible()
  })

  it('counts no lines of a file cut at the read limit', () => {
    const cut = { ...text('a.txt', 'one\ntwo'), size: 9 << 20, truncated: true }
    show({ path: 'a.txt', file: cut })
    expect(screen.getByText(/read limit of 1 MiB/)).toBeVisible()
    expect(screen.queryByText(/^Lines:/)).toBeNull()
  })

  it('counts no lines of a binary file', () => {
    show({ path: 'blob.bin', file: binary('blob.bin', 'AAECAw==') })
    expect(screen.getByText(/Binary file/)).toBeVisible()
    expect(screen.queryByText(/^Lines:/)).toBeNull()
  })

  it('wraps long lines and never scrolls sideways', () => {
    const path = `${'deeply/nested/'.repeat(12)}long-line.txt`
    const line = `${'word '.repeat(40)}${'x'.repeat(200)}`
    const { container } = show({ path, file: text(path, `${line}\n`) })

    // A line longer than the pane wraps inside it, an unbroken run included (CodeMirror's
    // cm-lineWrapping breaks anywhere); the browser test measures it at 1440 and 390 px.
    expect(container.querySelector('.cm-content')).toHaveClass(
      'cm-lineWrapping',
    )
    // The path above the file is cut in its middle, never wrapped or widened.
    const breadcrumb = screen.getAllByTitle(path)[0]!
    expect(breadcrumb).not.toHaveClass('break-all')
    expect(breadcrumb.firstElementChild).toHaveClass('truncate')
  })

  it('numbers the lines of a read-only file', async () => {
    show({ path: 'a.txt', file: text('a.txt', 'one\ntwo\nthree') })

    expect(await screen.findByText('3')).toBeInTheDocument()
  })

  it('highlights a line range, renders clickable breadcrumbs and toolbar toggles (V8)', async () => {
    const user = userEvent.setup()
    const onNavigateFolder = vi.fn()
    const writeText = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)
    const { container } = show({
      path: 'web/src/features/sessions/path-chip.tsx',
      file: text(
        'web/src/features/sessions/path-chip.tsx',
        'line 1\nline 2\nline 3\nline 4\nline 5\n',
      ),
      line: 2,
      endLine: 4,
      onNavigateFolder,
    })

    // Highlighted line range marks lines 2..4.
    await waitFor(() => {
      const highlighted = container.querySelectorAll(
        '[data-highlighted-line="true"]',
      )
      expect(highlighted.length).toBe(3)
    })

    // Clickable breadcrumbs navigate folders.
    const nav = screen.getByRole('navigation', { name: 'File path' })
    await user.click(within(nav).getByRole('button', { name: 'sessions' }))
    expect(onNavigateFolder).toHaveBeenCalledWith('web/src/features/sessions')

    // Copy path button copies the workspace-relative file path.
    await user.click(screen.getByRole('button', { name: 'Copy path' }))
    await waitFor(() =>
      expect(writeText).toHaveBeenLastCalledWith(
        'web/src/features/sessions/path-chip.tsx',
      ),
    )

    // Word wrap toggle switches cm-lineWrapping off and back on.
    const wrapButton = screen.getByRole('button', { name: 'Toggle word wrap' })
    expect(wrapButton).toHaveAttribute('aria-pressed', 'true')
    expect(container.querySelector('.cm-content')).toHaveClass(
      'cm-lineWrapping',
    )
    await user.click(wrapButton)
    expect(wrapButton).toHaveAttribute('aria-pressed', 'false')
    expect(container.querySelector('.cm-content')).not.toHaveClass(
      'cm-lineWrapping',
    )

    // External editor selector button sits beside Open in editor.
    expect(
      screen.getByRole('button', { name: 'Open in another editor' }),
    ).toBeInTheDocument()
  })

  it('opens an inline gutter + comment form and injects a structured citation into the active session composer (V8)', async () => {
    const user = userEvent.setup()
    const activeRun: RunDTO = {
      run_ref: 'run_v8_1',
      workspace_ref: 'ws_1',
      state: 'idle',
      created_at: '2026-12-01T18:00:00Z',
    } as RunDTO
    const draftKey = sessionDraftKey('t1', TEST_PRINCIPAL, 'run_v8_1')!
    clearDraftCitations(draftKey)

    const composer = document.createElement('textarea')
    composer.id = COMPOSER_INPUT_ID
    composer.dataset.sessionDraftKey = draftKey
    document.body.appendChild(composer)

    try {
      const { container } = show({
        path: 'src/path-chip.tsx',
        file: text(
          'src/path-chip.tsx',
          'const a = 1\nconst b = 2\nconst c = 3\n',
        ),
        activeRun,
      })

      const line2Btn = await waitFor(() => {
        const btn = container.querySelector<HTMLButtonElement>(
          'button[data-testid="code-gutter-comment"][data-line="2"]',
        )
        expect(btn).not.toBeNull()
        return btn!
      })
      await user.click(line2Btn)

      const form = await screen.findByTestId('file-line-comment-form')
      expect(form).toHaveTextContent('src/path-chip.tsx:L2')
      const noteBox = within(form).getByLabelText(
        'Comment for the active session',
      )
      await user.type(noteBox, 'Use Tooltip here')
      await user.click(
        within(form).getByRole('button', { name: 'Add to composer' }),
      )

      const citations = readDraftCitations(draftKey)
      expect(citations).toHaveLength(1)
      expect(citations[0]?.citation.text).toContain('src/path-chip.tsx:L2')
      expect(citations[0]?.citation.text).toContain('const b = 2')
      expect(readSessionDraft(draftKey)).toContain('Use Tooltip here')
    } finally {
      clearDraftCitations(draftKey)
      composer.remove()
    }
  })
})
