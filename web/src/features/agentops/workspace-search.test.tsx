// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { act, fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'

const navigateMock = vi.fn()
let route: { pathname: string; search: Record<string, unknown> } = {
  pathname: '/home',
  search: {},
}
vi.mock('@tanstack/react-router', () => ({
  useRouterState: ({ select }: { select: (s: unknown) => unknown }) =>
    select({ location: route }),
  useNavigate: () => navigateMock,
}))

const auth = vi.hoisted(() => ({ granted: new Set<string>() }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 'tnt-1',
    principal: { kind: 'user', user_id: 'u1' },
    can: (permission: string) => auth.granted.has(permission),
  }),
}))

import { GlobalShortcuts } from '@/components/layout/shortcuts'
import { resolveBinding } from '@/lib/keybindings/model'
import { KEYBINDINGS } from '@/lib/keybindings/table'
import { useWorkspaceSearchStore } from '@/stores/workspace-search'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { WorkspaceSearchDialog } from './workspace-search'

const goToFile = { key: 'p', ctrlKey: true, altKey: true }
const searchFiles = { key: 'f', ctrlKey: true, shiftKey: true }

function folders(...refs: string[]) {
  return {
    items: refs.map((ref) => ({
      workspace_ref: ref,
      name: ref,
      root_path: `/srv/${ref}`,
      state: 'active',
    })),
    has_more: false,
  } as never
}

function answer(
  over: Partial<{
    in: 'name' | 'content'
    matches: unknown[]
    truncated: boolean
    query: string
  }> = {},
) {
  return {
    query: 'main',
    in: 'name',
    matches: [],
    truncated: false,
    ...over,
  } as never
}

let list: ReturnType<typeof vi.spyOn>
let search: ReturnType<typeof vi.spyOn>

function mount() {
  return renderIntel(
    <>
      <GlobalShortcuts />
      <WorkspaceSearchDialog />
    </>,
  )
}

/** Open a mode by its key and type a query into the dialog. */
async function typeQuery(
  key: typeof goToFile | typeof searchFiles,
  name: string,
  query: string,
) {
  const user = userEvent.setup()
  fireEvent.keyDown(window, key)
  const field = await screen.findByRole('combobox', { name })
  await user.type(field, query)
  return user
}

beforeEach(() => {
  auth.granted = new Set([
    'sessions:workspace:read',
    'sessions:workspace-content:read',
    'sessions:run:read',
  ])
  route = { pathname: '/home', search: {} }
  list = vi
    .spyOn(agentOpsApi, 'listWorkspaces')
    .mockResolvedValue(folders('ws-a'))
  vi.spyOn(agentOpsApi, 'getWorkspace').mockRejectedValue(
    new Error('Folder unavailable'),
  )
  search = vi.spyOn(agentOpsApi, 'searchFiles').mockResolvedValue(answer())
})

afterEach(() => {
  vi.restoreAllMocks()
  navigateMock.mockReset()
  window.localStorage.clear()
  useWorkspaceSearchStore.setState({ open: false, mode: 'name', opener: null })
  document.body
    .querySelectorAll('[data-test-fixture]')
    .forEach((node) => node.remove())
})

describe('the two chords', () => {
  it('searches the current folder even when it is outside the first page', async () => {
    route = { pathname: '/workspace', search: { workspace: 'ws-b' } }
    vi.mocked(agentOpsApi.getWorkspace).mockResolvedValue({
      workspace_ref: 'ws-b',
      name: 'ws-b',
      state: 'active',
    } as never)
    mount()
    await typeQuery(goToFile, 'Go to file', 'readme')
    await waitFor(() =>
      expect(search).toHaveBeenCalledWith(
        'ws-b',
        expect.anything(),
        expect.anything(),
      ),
    )
  })

  it('resolve from the table, and the browser keeps Print', () => {
    const context = { fileSearch: true }
    expect(resolveBinding(KEYBINDINGS, goToFile, context)).toBe('files.goTo')
    expect(resolveBinding(KEYBINDINGS, searchFiles, context)).toBe(
      'files.search',
    )
    expect(
      resolveBinding(KEYBINDINGS, { key: 'p', ctrlKey: true }, context),
    ).toBeNull()
    expect(resolveBinding(KEYBINDINGS, goToFile, {})).toBeNull()
  })

  it('opens the name mode on one key and the content mode on the other', async () => {
    mount()
    fireEvent.keyDown(window, goToFile)
    expect(
      await screen.findByRole('dialog', { name: 'Go to file' }),
    ).toBeInTheDocument()
    act(() => useWorkspaceSearchStore.getState().close())
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
    )
    fireEvent.keyDown(window, searchFiles)
    expect(
      await screen.findByRole('dialog', { name: 'Search in files' }),
    ).toBeInTheDocument()
  })

  it('opens while typing in a field, like the palette', async () => {
    renderIntel(
      <>
        <input aria-label="field" />
        <GlobalShortcuts />
        <WorkspaceSearchDialog />
      </>,
    )
    fireEvent.keyDown(screen.getByLabelText('field'), goToFile)
    expect(
      await screen.findByRole('dialog', { name: 'Go to file' }),
    ).toBeInTheDocument()
  })

  it('does nothing without the permission', () => {
    auth.granted.delete('sessions:workspace:read')
    mount()
    fireEvent.keyDown(window, goToFile)
    expect(useWorkspaceSearchStore.getState().open).toBe(false)
  })

  it('does not read folders when a queued open outlives its permission', () => {
    auth.granted.delete('sessions:workspace:read')
    useWorkspaceSearchStore.getState().show('name')
    mount()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(list).not.toHaveBeenCalled()
  })

  it('keeps content search closed without folder content read while name search stays open', async () => {
    auth.granted.delete('sessions:workspace-content:read')
    mount()
    fireEvent.keyDown(window, searchFiles)
    expect(useWorkspaceSearchStore.getState().open).toBe(false)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    act(() => useWorkspaceSearchStore.getState().show('content'))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(search).not.toHaveBeenCalled()
    act(() => useWorkspaceSearchStore.getState().close())
    fireEvent.keyDown(window, goToFile)
    expect(
      await screen.findByRole('dialog', { name: 'Go to file' }),
    ).toBeInTheDocument()
  })

  it('does nothing while a modal is open', () => {
    const modal = document.createElement('div')
    modal.setAttribute('role', 'dialog')
    modal.setAttribute('data-state', 'open')
    modal.setAttribute('data-test-fixture', '')
    document.body.appendChild(modal)
    mount()
    fireEvent.keyDown(window, searchFiles)
    expect(useWorkspaceSearchStore.getState().open).toBe(false)
  })
})

describe('searching', () => {
  it('sends what was typed to the name search', async () => {
    mount()
    await typeQuery(goToFile, 'Go to file', 'main')
    await waitFor(() =>
      expect(search).toHaveBeenLastCalledWith(
        'ws-a',
        expect.objectContaining({ q: 'main', in: 'name' }),
        expect.objectContaining({ tenant: 'tnt-1' }),
      ),
    )
  })

  it('searches a single character, including a Chinese word', async () => {
    mount()
    await typeQuery(searchFiles, 'Search in files', '水')
    await waitFor(() =>
      expect(search).toHaveBeenLastCalledWith(
        'ws-a',
        expect.objectContaining({ q: '水', in: 'content' }),
        expect.anything(),
      ),
    )
  })

  it('says when the result limit cuts the search', async () => {
    search.mockResolvedValue(
      answer({
        matches: [{ path: 'src/main.go', name: 'main.go' }],
        truncated: true,
      }),
    )
    mount()
    await typeQuery(goToFile, 'Go to file', 'main')
    expect(
      await screen.findByText('Showing the first results'),
    ).toBeInTheDocument()
  })

  it('says when nothing matched', async () => {
    mount()
    await typeQuery(goToFile, 'Go to file', 'zzz')
    expect(await screen.findByText(/Nothing matched/)).toBeInTheDocument()
  })

  it('offers a retry when the search fails', async () => {
    search.mockRejectedValueOnce(new Error('boom'))
    mount()
    const user = await typeQuery(goToFile, 'Go to file', 'main')
    await user.click(await screen.findByRole('button', { name: 'Retry' }))
    expect(await screen.findByText(/Nothing matched/)).toBeInTheDocument()
  })

  it('does not offer folder registration to a reader with no folders', async () => {
    list.mockResolvedValue(folders())
    mount()
    fireEvent.keyDown(window, goToFile)
    expect(await screen.findByText(/No folder to search/)).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Add a folder' }),
    ).not.toBeInTheDocument()
  })

  it('emphasizes the match with elements, never with HTML', async () => {
    search.mockResolvedValue(
      answer({
        in: 'content',
        query: 'needle',
        matches: [
          {
            path: 'a.html',
            name: 'a.html',
            line: 7,
            text: '<img src=x onerror=alert(1)> a NEEDLE here',
          },
        ],
      }),
    )
    mount()
    await typeQuery(searchFiles, 'Search in files', 'needle')
    const mark = await screen.findByText('NEEDLE')
    expect(mark.tagName).toBe('MARK')
    expect(mark.parentElement?.textContent).toBe(
      '<img src=x onerror=alert(1)> a NEEDLE here',
    )
    expect(document.querySelector('img')).toBeNull()
  })
})

describe('opening a result', () => {
  const contentHit = answer({
    in: 'content',
    query: 'main',
    matches: [
      { path: 'src/main.go', name: 'main.go', line: 12, text: 'func main()' },
    ],
  })

  it('opens a content hit at its line', async () => {
    search.mockResolvedValue(contentHit)
    mount()
    const user = await typeQuery(searchFiles, 'Search in files', 'main')
    await user.click(await screen.findByRole('option', { name: /func main/ }))
    expect(navigateMock).toHaveBeenCalledWith({
      to: '/workspace',
      search: { workspace: 'ws-a', file: 'src/main.go', line: 12 },
    })
    expect(useWorkspaceSearchStore.getState().open).toBe(false)
  })

  it('opens a name hit without a line', async () => {
    search.mockResolvedValue(
      answer({ matches: [{ path: 'src/main.go', name: 'main.go' }] }),
    )
    mount()
    const user = await typeQuery(goToFile, 'Go to file', 'main')
    await user.click(await screen.findByRole('option', { name: /main\.go/ }))
    expect(navigateMock).toHaveBeenCalledWith({
      to: '/workspace',
      search: { workspace: 'ws-a', file: 'src/main.go' },
    })
  })

  it('stays on the session and shows the file in its pane', async () => {
    route = {
      pathname: '/sessions',
      search: { session: 'run:r1', line: 3 },
    }
    list.mockResolvedValue(folders('ws-a', 'ws-b'))
    vi.spyOn(agentOpsApi, 'getRun').mockResolvedValue({
      run_ref: 'r1',
      workspace_ref: 'ws-b',
    } as never)
    search.mockResolvedValue(
      answer({ matches: [{ path: 'src/main.go', name: 'main.go' }] }),
    )
    mount()
    const user = await typeQuery(goToFile, 'Go to file', 'main')
    await user.click(await screen.findByRole('option', { name: /main\.go/ }))
    expect(navigateMock).toHaveBeenCalledWith({
      to: '/sessions',
      search: {
        session: 'run:r1',
        panel: 'files',
        workspace: 'ws-b',
        file: 'src/main.go',
      },
    })
  })
})

describe('which folder', () => {
  beforeEach(() => {
    list.mockResolvedValue(folders('ws-a', 'ws-b', 'ws-c'))
  })

  async function searchedFolder() {
    await waitFor(() => expect(search).toHaveBeenCalled())
    return search.mock.lastCall?.[0]
  }

  it('prefers the folder of the URL', async () => {
    route = { pathname: '/workspace', search: { workspace: 'ws-c' } }
    mount()
    await typeQuery(goToFile, 'Go to file', 'x')
    expect(await searchedFolder()).toBe('ws-c')
  })

  it('then the folder of the session being viewed', async () => {
    route = { pathname: '/sessions', search: { session: 'live:l1' } }
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [{ run_ref: 'r1', workspace_ref: 'ws-b' }],
      has_more: false,
    } as never)
    mount()
    await typeQuery(goToFile, 'Go to file', 'x')
    expect(await searchedFolder()).toBe('ws-b')
  })

  it('remembers the folder chosen, and otherwise takes the first', async () => {
    mount()
    const user = await typeQuery(goToFile, 'Go to file', 'x')
    expect(await searchedFolder()).toBe('ws-a')

    await user.click(screen.getByRole('combobox', { name: 'Folder' }))
    await user.click(await screen.findByRole('option', { name: 'ws-c' }))
    await waitFor(() => expect(search.mock.lastCall?.[0]).toBe('ws-c'))

    act(() => useWorkspaceSearchStore.getState().close())
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
    )
    search.mockClear()
    await typeQuery(goToFile, 'Go to file', 'y')
    expect(await searchedFolder()).toBe('ws-c')
  })

  it('loads the next page of folders instead of stopping at the first page', async () => {
    list
      .mockResolvedValueOnce({
        ...(folders('ws-a') as object),
        has_more: true,
        cursor: 'next-folder',
      })
      .mockResolvedValueOnce(folders('ws-b'))
    mount()
    const user = await typeQuery(goToFile, 'Go to file', 'x')
    await user.click(await screen.findByRole('button', { name: 'Load more' }))
    await waitFor(() =>
      expect(list).toHaveBeenLastCalledWith(
        expect.objectContaining({
          pagination: 'cursor',
          cursor: 'next-folder',
        }),
        expect.anything(),
      ),
    )
    await user.click(screen.getByRole('combobox', { name: 'Folder' }))
    await user.click(await screen.findByRole('option', { name: 'ws-b' }))
    await waitFor(() => expect(search.mock.lastCall?.[0]).toBe('ws-b'))
  })

  it('hides the selector with a single folder', async () => {
    list.mockResolvedValue(folders('ws-a'))
    mount()
    await typeQuery(goToFile, 'Go to file', 'x')
    await waitFor(() => expect(search).toHaveBeenCalled())
    expect(
      screen.queryByRole('combobox', { name: 'Folder' }),
    ).not.toBeInTheDocument()
  })

  // An administrator's listing holds the «My files» of the people who left, to manage: the
  // search offers only the folders whose files are the person's, and opens on their own «My files».
  it("opens on the person's own «My files» and offers no other person's", async () => {
    const home = (ref: string, owner: string, own: boolean) => ({
      workspace_ref: ref,
      name: 'My files',
      root_path: `/data/files/${ref}`,
      state: 'active',
      owner_name: owner,
      personal: true,
      personal_kind: own ? 'own' : 'other',
      access: own ? 'work' : 'manage',
    })
    list.mockResolvedValue({
      items: [
        home('ws-olivia', 'Olivia Hayes', false),
        {
          workspace_ref: 'ws-lab',
          name: 'ws-lab',
          root_path: '/srv/ws-lab',
          state: 'active',
          access: 'read',
        },
        home('ws-emma', 'Emma Carter', true),
        home('ws-noah', 'Noah Bennett', false),
      ],
      has_more: false,
    } as never)
    mount()
    const user = await typeQuery(goToFile, 'Go to file', 'x')
    expect(await searchedFolder()).toBe('ws-emma')
    expect(search).not.toHaveBeenCalledWith(
      'ws-olivia',
      expect.anything(),
      expect.anything(),
    )
    await user.click(screen.getByRole('combobox', { name: 'Folder' }))
    expect(
      (await screen.findAllByRole('option')).map((o) => o.textContent),
    ).toEqual(['ws-lab', 'My files'])
  })

  it('tells two folders of one name apart', async () => {
    list.mockResolvedValue({
      items: [
        {
          workspace_ref: 'ws-fin',
          name: 'reports',
          root_path: '/srv/finance/reports',
          state: 'active',
        },
        {
          workspace_ref: 'ws-legal',
          name: 'reports',
          root_path: '/srv/legal/reports',
          state: 'active',
        },
      ],
      has_more: false,
    } as never)
    mount()
    const user = await typeQuery(goToFile, 'Go to file', 'x')
    await user.click(await screen.findByRole('combobox', { name: 'Folder' }))
    await user.click(
      await screen.findByRole('option', {
        name: 'reports · /srv/legal/reports',
      }),
    )
    await waitFor(() => expect(search.mock.lastCall?.[0]).toBe('ws-legal'))
    expect(screen.getByRole('combobox', { name: 'Folder' })).toHaveTextContent(
      'reports · /srv/legal/reports',
    )
  })
})

it('gives focus back to what had it on close', async () => {
  renderIntel(
    <>
      <button type="button">before</button>
      <GlobalShortcuts />
      <WorkspaceSearchDialog />
    </>,
  )
  const opener = screen.getByRole('button', { name: 'before' })
  opener.focus()
  fireEvent.keyDown(opener, goToFile)
  await screen.findByRole('dialog', { name: 'Go to file' })
  fireEvent.keyDown(document.activeElement ?? document.body, {
    key: 'Escape',
  })
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
  )
  await waitFor(() => expect(opener).toHaveFocus())
})
