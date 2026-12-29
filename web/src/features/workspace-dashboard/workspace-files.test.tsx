// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fakeRouter } from '@/test/fake-router'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

const granted = vi.hoisted(() => ({ denied: new Set<string>() }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    can: (permission: string) => !granted.denied.has(permission),
    principal: { aal: 1 },
  }),
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
  Toaster: () => null,
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: {
    listWorkspaces: vi.fn(),
    getWorkspace: vi.fn(),
    listRuns: vi.fn(),
    gitStatus: vi.fn(),
    listFiles: vi.fn(),
    readFile: vi.fn(),
    writeFile: vi.fn(),
    createWorkspace: vi.fn(),
    renameWorkspace: vi.fn(),
    deleteWorkspace: vi.fn(),
  },
}))
vi.mock('@/features/agentops/workspace-file-viewer', async (orig) => ({
  ...(await orig<typeof import('@/features/agentops/workspace-file-viewer')>()),
  FileViewer: ({ path }: { path: string }) => (
    <div data-testid="viewer">{path}</div>
  ),
}))
vi.mock('./workspace-dashboard-view', () => ({
  WorkspaceDashboardView: () => <h1>The overview</h1>,
}))
vi.mock('@/features/files/folder-backups-api', async (orig) => ({
  ...(await orig<typeof import('@/features/files/folder-backups-api')>()),
  folderBackupsApi: {
    list: vi.fn(),
    restore: vi.fn(),
  },
}))

// The edition seam: granting a folder to a person is Engineer's (T8). The Community console
// fills nothing.
const slots = vi.hoisted(() => ({}) as Record<string, unknown>)
vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: slots }))

import { folderBackupsApi } from '@/features/files/folder-backups-api'
import { agentOpsApi } from '@/lib/api/sessions/api'
import type { FileEntry, WorkspaceDTO } from '@/lib/api/sessions/types'
import { ApiError } from '@/lib/api/errors'
import { useSessionStore } from '@/stores/session'
import { WorkspaceView } from './workspace-files'

function folder(ref: string, name: string, root: string): WorkspaceDTO {
  return {
    workspace_ref: ref,
    name,
    root_path: root,
    mount_mode: 'rw',
    max_read_bytes: 1 << 20,
    dlp_mode: 'off',
    state: 'active',
  }
}

const REPO = folder('ws_repo', 'acme-app', '/srv/repo')
const LAB = folder('ws_lab', 'lab', '/srv/lab')
const WORKTREE = folder('ws_tree', 'calc', '/srv/worktrees/run-1')

function entry(path: string, type = 'file'): FileEntry {
  return {
    name: path.split('/').pop()!,
    path,
    type,
    size: 10,
    mode: '0644',
    mtime: '2026-11-09T10:00:00Z',
  }
}

const FILES: Record<string, FileEntry[]> = {
  '': [entry('src', 'dir'), entry('README.md')],
  src: [entry('src/deep', 'dir'), entry('src/calc.py')],
  'src/deep': [entry('src/deep/leaf.py')],
}

function show(url = '/workspace') {
  fakeRouter.reset(url)
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <WorkspaceView />
    </QueryClientProvider>,
  )
  return qc
}

const param = (key: string) =>
  new URLSearchParams(fakeRouter.searchStr()).get(key)
const tree = () => screen.findByRole('tree', { name: 'Files' })
const row = (name: string) => screen.findByRole('treeitem', { name })

beforeEach(() => {
  granted.denied.clear()
  vi.clearAllMocks()
  vi.mocked(folderBackupsApi.list).mockResolvedValue({
    items: [],
    can_restore: false,
  })
  vi.mocked(agentOpsApi.listWorkspaces).mockResolvedValue({
    items: [REPO, WORKTREE, LAB],
    has_more: false,
  })
  vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
    items: [
      {
        run_ref: 'run_1',
        workspace_ref: 'ws_repo',
        workspace_path: '/srv/worktrees/run-1',
        worktree_branch: 'review/calc',
      },
      {
        run_ref: 'run_2',
        workspace_ref: 'ws_repo',
        workspace_path: '/srv/worktrees/run-2',
        worktree_branch: 'docs/install',
      },
      { run_ref: 'run_3', workspace_ref: 'ws_lab' },
    ],
    has_more: false,
  } as never)
  vi.mocked(agentOpsApi.gitStatus).mockImplementation(
    async (ref: string) =>
      ({
        branch: 'x',
        branches: [],
        files:
          ref === 'run_1' ? [] : [{ path: 'a', index: ' ', worktree: 'M' }],
        truncated: false,
        writable: true,
      }) as never,
  )
  vi.mocked(agentOpsApi.listFiles).mockImplementation(async (_ref, params) => ({
    path: params?.path ?? '',
    has_more: false,
    entries: FILES[params?.path ?? ''] ?? [],
  }))
  vi.mocked(agentOpsApi.readFile).mockImplementation(async (_ref, path) => ({
    path,
    size: 5,
    encoding: 'utf-8',
    content: 'hello',
  }))
})

describe('the /workspace folders column', () => {
  it('loads later registered folders through the cursor contract', async () => {
    vi.mocked(agentOpsApi.listWorkspaces)
      .mockResolvedValueOnce({
        items: [REPO],
        has_more: true,
        cursor: 'after-repo',
      })
      .mockResolvedValueOnce({ items: [LAB], has_more: false })
    const user = userEvent.setup()
    show()
    await user.click(await screen.findByRole('button', { name: 'Load more' }))
    expect(await screen.findByText('lab')).toBeInTheDocument()
    expect(agentOpsApi.listWorkspaces).toHaveBeenLastCalledWith(
      expect.objectContaining({ pagination: 'cursor', cursor: 'after-repo' }),
      expect.objectContaining({ tenant: 't1' }),
    )
  })

  it('lists each folder with its worktree count and opens the first one', async () => {
    show()
    const folders = await screen.findByRole('navigation', { name: 'Folders' })
    const first = await within(folders).findByRole('button', {
      name: /acme-app/,
    })
    expect(first).toHaveAttribute('aria-current', 'true')
    expect(first).toHaveTextContent('2')
    await tree()
    expect(agentOpsApi.listFiles).toHaveBeenCalledWith(
      'ws_repo',
      expect.objectContaining({ path: undefined }),
    )
    expect(within(folders).queryByRole('button', { name: /^calc/ })).toBeNull()
  })

  it('shows the selected folder worktrees indented, with their branch and git state', async () => {
    show()
    const folders = await screen.findByRole('navigation', { name: 'Folders' })
    const registered = await within(folders).findByRole('button', {
      name: /review\/calc/,
    })
    expect(await within(folders).findByTitle('docs/install')).toBeVisible()
    expect(
      await within(folders).findByText('No uncommitted changes'),
    ).toBeInTheDocument()
    expect(
      await within(folders).findByText('Uncommitted changes: 1'),
    ).toBeInTheDocument()
    expect(agentOpsApi.gitStatus).toHaveBeenCalledTimes(2)

    const user = userEvent.setup()
    await user.click(registered)
    await waitFor(() => expect(param('workspace')).toBe('ws_tree'))
  })

  it('names each worktree state in a word beside its branch, never a dot alone', async () => {
    show()
    const folders = await screen.findByRole('navigation', { name: 'Folders' })
    for (const [branch, word] of [
      ['review/calc', 'Clean'],
      ['docs/install', 'Changed'],
    ]) {
      const name = await within(folders).findByTitle(branch)
      expect(name.closest('[data-slot="tag"]')).not.toBeNull()
      const row = name.closest('li')!
      const state = await within(row).findByText(word)
      expect(state).toBeVisible()
      expect(state.closest('[data-slot="status-chip"]')).not.toBeNull()
    }
  })

  it('gives folder and worktree rows a 44 px target on a phone', async () => {
    show()
    const folders = await screen.findByRole('navigation', { name: 'Folders' })
    for (const name of [/^lab/, /review\/calc/])
      expect(await within(folders).findByRole('button', { name })).toHaveClass(
        'max-md:min-h-11',
      )
  })

  // An administrator's listing holds the «My files» of the people who left, to manage: Files
  // offers only the folders whose files are theirs, and opens on their own «My files».
  it("opens on the person's own «My files» and offers no other person's", async () => {
    const home = (ref: string, root: string, owner: string, own: boolean) => ({
      ...folder(ref, 'My files', root),
      owner_name: owner,
      personal: true,
      personal_kind: own ? ('own' as const) : ('other' as const),
      access: own ? ('work' as const) : ('manage' as const),
    })
    vi.mocked(agentOpsApi.listWorkspaces).mockResolvedValue({
      items: [
        home('ws_olivia', '/data/files/olivia', 'Olivia Hayes', false),
        home('ws_noah', '/data/files/noah', 'Noah Bennett', false),
        { ...LAB, access: 'read' },
        home('ws_emma', '/data/files/emma', 'Emma Carter', true),
      ],
      has_more: false,
    })
    show()
    const folders = await screen.findByRole('navigation', { name: 'Folders' })
    const mine = await within(folders).findByRole('button', {
      name: /My files/,
    })
    expect(
      within(folders).getAllByRole('button', { name: /My files/ }),
    ).toEqual([mine])
    expect(mine).toHaveAttribute('aria-current', 'true')
    expect(within(folders).getByRole('button', { name: /^lab/ })).toBeVisible()
    await tree()
    expect(agentOpsApi.listFiles).toHaveBeenCalledWith(
      'ws_emma',
      expect.objectContaining({ path: undefined }),
    )
    expect(agentOpsApi.listFiles).not.toHaveBeenCalledWith(
      'ws_olivia',
      expect.anything(),
    )
  })

  it('tells two folders of one name apart by their path', async () => {
    vi.mocked(agentOpsApi.listWorkspaces).mockResolvedValue({
      items: [
        folder('ws_a', 'reports', '/srv/finance/reports'),
        folder('ws_b', 'reports', '/srv/legal/reports'),
      ],
      has_more: false,
    })
    show()
    const folders = await screen.findByRole('navigation', { name: 'Folders' })
    expect(
      await within(folders).findByRole('button', {
        name: 'reports · /srv/finance/reports',
      }),
    ).toBeVisible()
    expect(
      within(folders).getByRole('button', {
        name: 'reports · /srv/legal/reports',
      }),
    ).toBeVisible()
  })

  it('selects another folder, leaving the old file behind', async () => {
    const user = userEvent.setup()
    show('/workspace?workspace=ws_repo&file=README.md')
    const folders = await screen.findByRole('navigation', { name: 'Folders' })
    await user.click(
      await within(folders).findByRole('button', { name: /^lab/ }),
    )
    await waitFor(() => expect(param('workspace')).toBe('ws_lab'))
    expect(param('file')).toBeNull()
  })
})

describe('the /workspace folder grant', () => {
  function Grant({ folder }: { folder: { ref: string; name: string } }) {
    return (
      <button type="button">
        Grant {folder.name} ({folder.ref})
      </button>
    )
  }

  it('draws the edition seam on the folder shown, with its resource and name', async () => {
    slots.FolderGrant = Grant
    vi.mocked(agentOpsApi.listWorkspaces).mockResolvedValue({
      items: [{ ...REPO, resource_id: 'res-repo' }, WORKTREE, LAB],
      has_more: false,
    })
    show()
    expect(
      await screen.findByRole('button', { name: 'Grant acme-app (res-repo)' }),
    ).toBeInTheDocument()
    delete slots.FolderGrant
  })

  it('draws nothing where the seam is not filled, or the folder names no resource', async () => {
    show()
    await tree()
    expect(screen.queryByRole('button', { name: /^Grant/ })).toBeNull()
    cleanup()
    slots.FolderGrant = Grant
    show()
    await tree()
    expect(screen.queryByRole('button', { name: /^Grant/ })).toBeNull()
    delete slots.FolderGrant
  })
})

describe('the /workspace folder header', () => {
  // The pre-RC4 gallery: the header printed the host directory of the folder
  // (/tmp/hj…/repos/storefront-web, and My files' owner account path), not its name.
  it('names the folder it shows, never its directory on the server', async () => {
    show()
    await tree()
    const header = screen.getByText('acme-app', { selector: 'p' })
    expect(header).toBeVisible()
    expect(screen.queryByText('/srv/repo')).toBeNull()
  })
})

describe('the /workspace file tree', () => {
  // Git's own store is not the folder's files: a clone's .git is not listed.
  it('does not list .git', async () => {
    vi.mocked(agentOpsApi.listFiles).mockImplementation(
      async (_ref, params) => ({
        path: params?.path ?? '',
        has_more: false,
        entries:
          (params?.path ?? '') === ''
            ? [entry('.git', 'dir'), ...FILES['']]
            : (FILES[params?.path ?? ''] ?? []),
      }),
    )
    show()
    await tree()
    expect(await row('README.md')).toBeInTheDocument()
    expect(screen.queryByRole('treeitem', { name: '.git' })).toBeNull()
  })

  it('expands a folder in place, listing that level on demand', async () => {
    const user = userEvent.setup()
    show()
    expect(await tree()).toBeInTheDocument()
    expect(agentOpsApi.listFiles).toHaveBeenCalledTimes(1)
    const src = await row('src')
    expect(src).toHaveAttribute('aria-expanded', 'false')

    await user.click(within(src).getByText('src'))
    expect(await row('calc.py')).toHaveAttribute('aria-level', '2')
    expect(src).toHaveAttribute('aria-expanded', 'true')
    expect(await row('README.md')).toBeInTheDocument()
    expect(agentOpsApi.listFiles).toHaveBeenCalledWith(
      'ws_repo',
      expect.objectContaining({ path: 'src' }),
    )
    expect(param('path')).toBe('src')
  })

  it('walks a level through its keyset pages', async () => {
    vi.mocked(agentOpsApi.listFiles).mockImplementation(async (_ref, params) =>
      params?.cursor
        ? { path: '', has_more: false, entries: [entry('z.txt')] }
        : {
            path: '',
            has_more: true,
            cursor: 'after-a',
            entries: [entry('a.txt')],
          },
    )
    const user = userEvent.setup()
    show()
    await user.click(await screen.findByRole('button', { name: 'Load more' }))
    expect(await row('z.txt')).toBeInTheDocument()
    expect(agentOpsApi.listFiles).toHaveBeenLastCalledWith(
      'ws_repo',
      expect.objectContaining({ cursor: 'after-a' }),
    )
  })

  it('moves with the arrow keys and opens with Enter', async () => {
    const user = userEvent.setup()
    show()
    const files = await tree()
    await row('README.md')
    act(() => files.focus())
    expect(files).toHaveAttribute(
      'aria-activedescendant',
      (await row('src')).id,
    )

    await user.keyboard('{ArrowRight}')
    expect(await row('calc.py')).toBeInTheDocument()
    await user.keyboard('{ArrowDown}{ArrowDown}')
    expect(files).toHaveAttribute(
      'aria-activedescendant',
      (await row('calc.py')).id,
    )

    await user.keyboard('{Enter}')
    await waitFor(() => expect(param('file')).toBe('src/calc.py'))
    expect(await row('calc.py')).toHaveAttribute('aria-selected', 'true')

    await user.keyboard('{ArrowLeft}')
    expect(files).toHaveAttribute(
      'aria-activedescendant',
      (await row('src')).id,
    )
    await user.keyboard('{ArrowLeft}')
    await waitFor(() =>
      expect(screen.queryByRole('treeitem', { name: 'calc.py' })).toBeNull(),
    )

    await user.keyboard('{End}')
    expect(files).toHaveAttribute(
      'aria-activedescendant',
      (await row('README.md')).id,
    )
    await user.keyboard('{Home}')
    expect(files).toHaveAttribute(
      'aria-activedescendant',
      (await row('src')).id,
    )
  })

  it('ticks the row in focus with Space, among the folder shown', async () => {
    const user = userEvent.setup()
    show()
    const files = await tree()
    await row('README.md')
    act(() => files.focus())
    await user.keyboard('{End} ')
    expect(
      await screen.findByRole('button', { name: 'Download selected (1)' }),
    ).toBeInTheDocument()
  })
})

describe('the /workspace preview', () => {
  it('selects a file in the URL and shows its breadcrumb above the preview', async () => {
    const user = userEvent.setup()
    show('/workspace?path=src')
    await user.click(within(await row('calc.py')).getByText('calc.py'))
    await waitFor(() => expect(param('file')).toBe('src/calc.py'))
    expect(await screen.findByTestId('viewer')).toHaveTextContent('src/calc.py')

    const crumbs = screen.getByRole('navigation', { name: 'Files' })
    expect(within(crumbs).getByText('calc.py')).toHaveAttribute(
      'aria-current',
      'page',
    )
    await user.click(within(crumbs).getByRole('button', { name: 'src' }))
    await waitFor(() => expect(param('file')).toBeNull())
    expect(param('path')).toBe('src')
  })

  it('keeps the open file mounted when the credential renews, and reads again under it', async () => {
    show('/workspace?workspace=ws_repo&file=README.md')
    const viewer = await screen.findByTestId('viewer')
    const reads = vi.mocked(agentOpsApi.listWorkspaces).mock.calls.length
    act(() =>
      useSessionStore.setState((s) => ({
        credentialGeneration: s.credentialGeneration + 1,
      })),
    )
    await waitFor(() =>
      expect(
        vi.mocked(agentOpsApi.listWorkspaces).mock.calls.length,
      ).toBeGreaterThan(reads),
    )
    expect(viewer).toBeInTheDocument()
    expect(screen.getByTestId('viewer')).toBe(viewer)
  })

  it('opens a deep link in its folder and reveals the file', async () => {
    show('/workspace?workspace=ws_lab&file=src/deep/leaf.py')
    expect(await screen.findByTestId('viewer')).toHaveTextContent(
      'src/deep/leaf.py',
    )
    expect(await row('leaf.py')).toHaveAttribute('aria-selected', 'true')
    for (const path of ['src', 'src/deep'])
      expect(agentOpsApi.listFiles).toHaveBeenCalledWith(
        'ws_lab',
        expect.objectContaining({ path }),
      )
    const folders = screen.getByRole('navigation', { name: 'Folders' })
    expect(
      within(folders).getByRole('button', { name: /^lab/ }),
    ).toHaveAttribute('aria-current', 'true')
  })

  it('fetches the next pages of a level until a deep link file is revealed', async () => {
    vi.mocked(agentOpsApi.listFiles).mockImplementation(async (_ref, params) =>
      params?.cursor
        ? { path: '', has_more: false, entries: [entry('late.txt')] }
        : {
            path: '',
            has_more: true,
            cursor: 'next',
            entries: [entry('early.txt')],
          },
    )
    show('/workspace?workspace=ws_lab&file=late.txt')
    expect(await row('late.txt')).toHaveAttribute('aria-selected', 'true')
  })
})

describe('the /workspace git letters', () => {
  function status(files: object[], truncated = false) {
    vi.mocked(agentOpsApi.gitStatus).mockResolvedValue({
      branch: 'review/calc',
      branches: [],
      files,
      truncated,
      writable: true,
    } as never)
  }

  it('names each changed file with git words: conflict, untracked, modified', async () => {
    vi.mocked(agentOpsApi.listFiles).mockResolvedValue({
      path: '',
      has_more: false,
      entries: [
        entry('both.md'),
        entry('notes', 'dir'),
        entry('edit.md'),
        entry('odd.md'),
      ],
    })
    status([
      { path: 'both.md', index: 'U', worktree: 'U' },
      { path: 'notes/', index: '?', worktree: '?' },
      { path: 'edit.md', index: ' ', worktree: 'M' },
      { path: 'odd.md', index: 'R', worktree: ' ' },
    ])
    show('/workspace?workspace=ws_tree')

    const mark = async (name: string, word: string) =>
      within(await row(name)).findByRole('img', { name: word })
    expect(await mark('both.md', 'In conflict')).toHaveTextContent('UU')
    expect(await mark('notes', 'Untracked')).toHaveTextContent('??')
    expect(await mark('edit.md', 'Modified (not staged)')).toHaveTextContent(
      'M',
    )
    // A code the map does not know reads as its letters, never as a wrong word.
    expect(await mark('odd.md', 'R')).toHaveAttribute('title', 'R')
    expect(screen.queryByText(/Not every changed file/)).toBeNull()
  })

  it('puts a dot beside each letter, toned by the state: conflict and deletion bad, new ok, changed warn', async () => {
    vi.mocked(agentOpsApi.listFiles).mockResolvedValue({
      path: '',
      has_more: false,
      entries: [
        entry('both.md'),
        entry('gone.md'),
        entry('fresh.md'),
        entry('edit.md'),
        entry('odd.md'),
      ],
    })
    status([
      { path: 'both.md', index: 'U', worktree: 'U' },
      { path: 'gone.md', index: ' ', worktree: 'D' },
      { path: 'fresh.md', index: '?', worktree: '?' },
      { path: 'edit.md', index: ' ', worktree: 'M' },
      { path: 'odd.md', index: 'R', worktree: ' ' },
    ])
    show('/workspace?workspace=ws_tree')

    const dot = async (name: string) => {
      const mark = await within(await row(name)).findByRole('img')
      // The dot is decoration inside the mark: the letters and the words stay.
      expect(mark.textContent).not.toBe('')
      return mark.querySelector('[data-slot="status-dot"]')
    }
    expect(await dot('both.md')).toHaveClass('bg-bad')
    expect(await dot('gone.md')).toHaveClass('bg-bad')
    expect(await dot('fresh.md')).toHaveClass('bg-ok')
    expect(await dot('edit.md')).toHaveClass('bg-warn')
    // A code the map does not know is a neutral dot, never a wrong colour.
    expect(await dot('odd.md')).toHaveClass('bg-text-3')
  })

  it('says in one line when git listed only part of the changes', async () => {
    status([{ path: 'README.md', index: ' ', worktree: 'M' }], true)
    show('/workspace?workspace=ws_tree')

    expect(
      await screen.findByText(
        'Not every changed file is marked: Git listed only part of the changes.',
      ),
    ).toBeVisible()
  })

  it('marks nothing in a folder that is not a session worktree', async () => {
    show('/workspace?workspace=ws_lab')
    expect(await row('README.md')).toBeInTheDocument()
    expect(screen.queryByRole('img', { name: /working tree/ })).toBeNull()
  })
})

describe('the /workspace states', () => {
  it('ends a folder the person cannot see in the no-access state', async () => {
    vi.mocked(agentOpsApi.getWorkspace).mockRejectedValue(
      new ApiError(404, 'not_found', 'missing'),
    )
    const user = userEvent.setup()
    show('/workspace?workspace=ws_gone&file=a.txt')
    expect(await screen.findByText('You cannot open this folder')).toBeVisible()
    expect(screen.queryByRole('tree')).toBeNull()

    await user.click(screen.getByRole('button', { name: 'Show my folders' }))
    await waitFor(() => expect(param('workspace')).toBeNull())
    expect(param('file')).toBeNull()
    expect(await tree()).toBeInTheDocument()
  })

  it('opens a folder outside the listed page from its reference', async () => {
    vi.mocked(agentOpsApi.getWorkspace).mockResolvedValue(
      folder('ws_far', 'far', '/srv/far'),
    )
    show('/workspace?workspace=ws_far')
    expect(await tree()).toBeInTheDocument()
    expect(agentOpsApi.listFiles).toHaveBeenCalledWith(
      'ws_far',
      expect.anything(),
    )
  })

  it('teaches the page when there is no folder and offers Add folder', async () => {
    vi.mocked(agentOpsApi.listWorkspaces).mockResolvedValue({
      items: [],
      has_more: false,
    })
    show()
    expect(await screen.findByText('No folders yet')).toBeVisible()
    expect(screen.getAllByRole('button', { name: 'Add folder' })).toHaveLength(
      1,
    )
    expect(screen.queryByRole('tree')).toBeNull()
  })

  it('says the folders could not load and asks again', async () => {
    vi.mocked(agentOpsApi.listWorkspaces).mockRejectedValueOnce(
      new Error('boom'),
    )
    const user = userEvent.setup()
    show()
    expect(
      await screen.findByText('The folders could not be loaded.'),
    ).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await tree()).toBeInTheDocument()
  })

  it('offers Add folder as the one primary to a person who may register folders', async () => {
    const primaries = () =>
      [...document.querySelectorAll('a, button')].filter((el) =>
        el.classList.contains('bg-accent'),
      )
    show()
    await tree()
    expect(primaries()).toHaveLength(1)
    expect(primaries()[0]).toHaveAccessibleName('Add folder')
    cleanup()

    vi.mocked(agentOpsApi.listWorkspaces).mockResolvedValue({
      items: [],
      has_more: false,
    })
    show()
    expect(await screen.findByText('No folders yet')).toBeVisible()
    expect(primaries()).toHaveLength(1)
    expect(primaries()[0]).toHaveAccessibleName('Add folder')
  })

  it('offers Add folder only to who may register one', async () => {
    granted.denied.add('sessions:workspace:admin')
    show()
    await tree()
    expect(screen.queryByRole('button', { name: 'Add folder' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Rename' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Remove' })).toBeNull()
  })

  // Journey 4, Community: the administrator registers a folder of the server
  // from Files in one step, whatever other page their role opens. It used to hang on the
  // retired /agentops view, the run-read door of the Sessions page.
  it('offers Add folder to an administrator of folders who reads no sessions', async () => {
    granted.denied.add('sessions:run:read')
    granted.denied.add('sessions:live:read')
    show()
    await tree()
    expect(screen.getByRole('button', { name: 'Add folder' })).toBeVisible()
  })

  it('registers a server folder in place and opens it', async () => {
    const BOOKS = folder('ws_books', 'contabilidad', '/srv/contabilidad')
    vi.mocked(agentOpsApi.createWorkspace).mockResolvedValue(BOOKS)
    const user = userEvent.setup()
    show()
    await tree()
    await user.click(screen.getByRole('button', { name: 'Add folder' }))
    const dialog = await screen.findByRole('dialog', {
      name: 'Add a folder of this server',
    })
    await user.type(
      within(dialog).getByLabelText('Folder on the server'),
      '/srv/contabilidad',
    )
    await user.type(within(dialog).getByLabelText('Name'), 'contabilidad')
    vi.mocked(agentOpsApi.listWorkspaces).mockResolvedValue({
      items: [REPO, WORKTREE, LAB, BOOKS],
      has_more: false,
    })
    await user.click(within(dialog).getByRole('button', { name: 'Add folder' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(agentOpsApi.createWorkspace).toHaveBeenCalledWith(
      expect.objectContaining({
        root_path: '/srv/contabilidad',
        name: 'contabilidad',
        mount_mode: 'rw',
        dlp_mode: 'off',
      }),
      expect.objectContaining({ tenant: 't1' }),
    )
    await waitFor(() => expect(param('workspace')).toBe('ws_books'))
  })

  it('keeps the dialog and its path when the engine refuses the folder', async () => {
    vi.mocked(agentOpsApi.createWorkspace).mockRejectedValue(
      new ApiError(
        400,
        'bad_request',
        'The folder /var/lib/olivares is where this server keeps its own data, so it cannot be registered.',
      ),
    )
    const user = userEvent.setup()
    show()
    await tree()
    await user.click(screen.getByRole('button', { name: 'Add folder' }))
    const dialog = await screen.findByRole('dialog')
    await user.type(
      within(dialog).getByLabelText('Folder on the server'),
      '/var/lib/olivares',
    )
    await user.click(within(dialog).getByRole('button', { name: 'Add folder' }))
    await waitFor(() => expect(agentOpsApi.createWorkspace).toHaveBeenCalled())
    expect(screen.getByRole('dialog')).toBeVisible()
    expect(within(dialog).getByLabelText('Folder on the server')).toHaveValue(
      '/var/lib/olivares',
    )
  })

  it('shows SELinux labeling guidance inline inside the dialog on 403 folder_selinux_denied', async () => {
    const command =
      "sudo semanage fcontext -a -t olivares_workspace_t '/srv/unlabeled(/.*)?' && sudo restorecon -Rv /srv/unlabeled"
    vi.mocked(agentOpsApi.createWorkspace).mockRejectedValue(
      new ApiError(
        403,
        'folder_selinux_denied',
        'SELinux on this server does not let Olivares access /srv/unlabeled',
        'req-selinux-add',
        {
          folder: '/srv/unlabeled',
          selinux_type: 'var_t',
          required_type: 'olivares_workspace_t',
          command,
          action: 'add',
        },
      ),
    )
    const user = userEvent.setup()
    show()
    await tree()
    await user.click(screen.getByRole('button', { name: 'Add folder' }))
    const dialog = await screen.findByRole('dialog')
    await user.type(
      within(dialog).getByLabelText('Folder on the server'),
      '/srv/unlabeled',
    )
    await user.click(within(dialog).getByRole('button', { name: 'Add folder' }))
    const alert = await within(dialog).findByTestId('selinux-folder-refusal')
    expect(alert).toBeVisible()
    expect(alert).toHaveTextContent('SELinux blocks access to this folder')
    expect(alert).toHaveTextContent('/srv/unlabeled')
    expect(alert).toHaveTextContent('var_t')
    expect(alert).toHaveTextContent('olivares_workspace_t')
    expect(alert).toHaveTextContent(command)
    expect(alert).not.toHaveTextContent(/not authorized/i)
  })

  it('shows SELinux labeling guidance when opening a folder fails with 424 folder_selinux_denied', async () => {
    const command =
      "sudo semanage fcontext -a -t olivares_workspace_t '/srv/repo(/.*)?' && sudo restorecon -Rv /srv/repo"
    vi.mocked(agentOpsApi.listFiles).mockRejectedValue(
      new ApiError(
        424,
        'folder_selinux_denied',
        'SELinux on this server does not let Olivares open /srv/repo',
        'req-selinux-open',
        {
          folder: '/srv/repo',
          selinux_type: 'var_t',
          required_type: 'olivares_workspace_t',
          command,
          action: 'open',
        },
      ),
    )
    show()
    const alert = await screen.findByTestId('selinux-folder-refusal')
    expect(alert).toBeVisible()
    expect(alert).toHaveTextContent('SELinux blocks access to this folder')
    expect(alert).toHaveTextContent('/srv/repo')
    expect(alert).toHaveTextContent('var_t')
    expect(alert).toHaveTextContent('olivares_workspace_t')
    expect(alert).toHaveTextContent(command)
  })

  it('renames and removes the folder shown', async () => {
    vi.mocked(agentOpsApi.renameWorkspace).mockResolvedValue({
      ...LAB,
      name: 'Lab 2026',
      backup: false,
      data_class: 'internal',
      personal: false,
      read_only_folders: [],
      resource_id: 'res_ws_lab',
      retention_days: 0,
      setup_approved: false,
      setup_command: '',
      setup_command_sha256: '',
    })
    vi.mocked(agentOpsApi.deleteWorkspace).mockResolvedValue({ deleted: true })
    const user = userEvent.setup()
    show('/workspace?workspace=ws_lab')
    await tree()
    await user.click(screen.getByRole('button', { name: 'Rename' }))
    const rename = await screen.findByRole('dialog', { name: 'Rename folder' })
    const name = within(rename).getByLabelText('Name')
    expect(name).toHaveValue('lab')
    await user.clear(name)
    await user.type(name, 'Lab 2026')
    await user.click(within(rename).getByRole('button', { name: 'Rename' }))
    await waitFor(() =>
      expect(agentOpsApi.renameWorkspace).toHaveBeenCalledWith(
        'ws_lab',
        'Lab 2026',
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())

    await user.click(screen.getByRole('button', { name: 'Remove' }))
    const remove = await screen.findByRole('dialog', { name: 'Remove lab?' })
    expect(remove).toHaveTextContent(
      'Its files stay on the server as they are.',
    )
    await user.click(within(remove).getByRole('button', { name: 'Remove' }))
    await waitFor(() =>
      expect(agentOpsApi.deleteWorkspace).toHaveBeenCalledWith(
        'ws_lab',
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
    await waitFor(() => expect(param('workspace')).toBeNull())
  })

  it("offers no rename or removal of a person's own folder", async () => {
    vi.mocked(agentOpsApi.listWorkspaces).mockResolvedValue({
      items: [
        {
          ...folder('ws_mine', 'My files', '/var/lib/olivares/files/u1'),
          personal: true,
        },
      ],
      has_more: false,
    })
    show()
    await tree()
    expect(screen.getByRole('button', { name: 'Add folder' })).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Rename' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Remove' })).toBeNull()
  })

  it('leaves out worktrees when the person may not read sessions', async () => {
    granted.denied.add('sessions:run:read')
    show()
    await tree()
    expect(agentOpsApi.listRuns).not.toHaveBeenCalled()
    expect(screen.queryByText('review/calc')).toBeNull()
  })

  it('draws Restore from backup beside the folder actions when the server allows restoring it', async () => {
    vi.mocked(folderBackupsApi.list).mockResolvedValue({
      items: [
        {
          backup: 'olivares-backup-20261225T120000Z.tar.zst',
          created_at: '2026-12-25T12:00:00Z',
          files: 12,
          size_bytes: 4096,
        },
      ],
      can_restore: true,
    })
    show()
    await tree()
    expect(
      await screen.findByRole('button', { name: 'Restore from backup' }),
    ).toBeVisible()
  })
})

describe('the /workspace overview', () => {
  it('keeps the workspace overview behind ?tab=overview and returns to the files', async () => {
    const user = userEvent.setup()
    show('/workspace?tab=overview')
    expect(
      await screen.findByRole('heading', { name: 'The overview' }),
    ).toBeVisible()
    expect(screen.queryByRole('tree')).toBeNull()

    await user.click(screen.getByRole('button', { name: 'Files' }))
    expect(await tree()).toBeInTheDocument()
    expect(param('tab')).toBeNull()
  })

  it('reaches the overview from the files', async () => {
    const user = userEvent.setup()
    show()
    await tree()
    await user.click(screen.getByRole('button', { name: 'Overview' }))
    expect(
      await screen.findByRole('heading', { name: 'The overview' }),
    ).toBeVisible()
    expect(param('tab')).toBe('overview')
  })

  it('opens the overview for who may not read session folders', async () => {
    granted.denied.add('sessions:workspace:read')
    show()
    expect(
      await screen.findByRole('heading', { name: 'The overview' }),
    ).toBeVisible()
    expect(agentOpsApi.listWorkspaces).not.toHaveBeenCalled()
  })
})
