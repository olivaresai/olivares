// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { http } from '@/lib/api'
import { ApiError, NetworkError } from '@/lib/api/errors'
import type { WorkspaceDTO } from '@/lib/api/sessions/types'
import {
  renderIntel,
  screen,
  testUserPrincipal,
  userEvent,
  waitFor,
  within,
} from '@/test/intel'
import { FolderRestore } from './folder-restore'

const toast = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
  info: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast, Toaster: () => null }))

const BOOKS: WorkspaceDTO = {
  workspace_ref: 'ws books',
  name: 'books',
  root_path: '/srv/books',
  mount_mode: 'rw',
  max_read_bytes: 1 << 20,
  dlp_mode: 'off',
  state: 'active',
}
const LIST = '/v1/m/sessions/workspaces/ws%20books/backups'
const RESTORE = '/v1/m/sessions/workspaces/ws%20books/restore'

const NEWEST = {
  backup: 'nightly-2.drbundle',
  created_at: '2026-12-25T03:00:00Z',
  files: 12,
  size_bytes: 3456,
}
const OLDER = {
  backup: 'nightly-1.drbundle',
  created_at: '2026-12-24T03:00:00Z',
  files: 11,
  size_bytes: 3000,
}
const COPY = {
  workspace_ref: 'ws books',
  backup: NEWEST.backup,
  path: 'restored-20261225',
  files: 12,
  size_bytes: 3456,
  links_left_out: 0,
  links: [] as { path: string; target: string }[],
  entries_left_out: 0,
}

const get = vi.spyOn(http, 'get')
const post = vi.spyOn(http, 'post')
const denied = new Set<string>()

const show = (folder: Partial<WorkspaceDTO> = {}, onOpenCopy = vi.fn()) => {
  renderIntel(
    <FolderRestore
      tenant="t1"
      folder={{ ...BOOKS, ...folder }}
      onOpenCopy={onOpenCopy}
    />,
    {
      auth: {
        activeTenant: 't1',
        can: (permission: string) => !denied.has(permission),
        principal: testUserPrincipal('u-books', 1),
      },
    },
  )
  return onOpenCopy
}
const open = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.click(
    await screen.findByRole('button', { name: 'Restore from backup' }),
  )
  return screen.findByRole('dialog', { name: 'Restore books from a backup' })
}

beforeEach(() => {
  denied.clear()
  vi.clearAllMocks()
  get.mockResolvedValue({ items: [NEWEST, OLDER], can_restore: true })
  post.mockResolvedValue(COPY)
})

describe('restoring a folder from a backup', () => {
  it.each([
    ['who may see the backups and not restore', { items: [NEWEST] }],
    ['a server that keeps no backups', new ApiError(501, 'module_error', '')],
    ['who may not see them', new ApiError(403, 'forbidden', '')],
  ])('draws no button for %s', async (_, answer) => {
    if (answer instanceof ApiError) get.mockRejectedValue(answer)
    else get.mockResolvedValue({ ...answer, can_restore: false })
    show()
    await waitFor(() => expect(get).toHaveBeenCalledTimes(1))
    await Promise.resolve()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('asks nothing of a read-only folder, or for a person who may not write', () => {
    show({ mount_mode: 'ro' })
    denied.add('sessions:workspace:write')
    show()
    expect(get).not.toHaveBeenCalled()
  })

  it('takes the newest backup and the server’s own name, and opens the copy', async () => {
    const user = userEvent.setup()
    const opened = show()
    const dialog = await open(user)
    expect(get).toHaveBeenCalledWith(
      LIST,
      expect.objectContaining({ tenant: 't1' }),
    )
    const choices = within(dialog).getAllByRole('radio')
    expect(choices).toHaveLength(2)
    expect(choices[0]).toBeChecked()
    expect(choices[0]).toHaveAccessibleName(/nightly-2\.drbundle.*Files: 12/)
    await user.click(within(dialog).getByRole('button', { name: 'Restore' }))
    expect(
      await screen.findByRole('dialog', { name: 'The files are back' }),
    ).toHaveTextContent('restored-20261225')
    expect(post).toHaveBeenCalledWith(
      RESTORE,
      { backup: NEWEST.backup },
      expect.objectContaining({ tenant: 't1' }),
    )
    // Nothing was left out, so nothing says it was.
    expect(screen.queryByText(/left out/i)).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Open the subfolder' }))
    expect(opened).toHaveBeenCalledWith('restored-20261225')
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('sends the backup, the subfolder and the passphrase the person chose', async () => {
    const user = userEvent.setup()
    show()
    const dialog = await open(user)
    await user.click(within(dialog).getAllByRole('radio')[1]!)
    await user.type(
      within(dialog).getByLabelText('New subfolder (optional)'),
      ' from-monday ',
    )
    const passphrase = within(dialog).getByLabelText('Passphrase (optional)')
    expect(passphrase).toHaveAttribute('type', 'password')
    await user.type(passphrase, 'a secret ')
    await user.click(within(dialog).getByRole('button', { name: 'Restore' }))
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        RESTORE,
        { backup: OLDER.backup, to: 'from-monday', passphrase: 'a secret ' },
        expect.anything(),
      ),
    )
  })

  it('shows progress without a figure while the copy is made, and stays open', async () => {
    let answer = (_: typeof COPY) => {}
    post.mockReturnValue(
      new Promise((resolve) => {
        answer = resolve as typeof answer
      }) as never,
    )
    const user = userEvent.setup()
    show()
    const dialog = await open(user)
    await user.click(within(dialog).getByRole('button', { name: 'Restore' }))
    const progress = await within(dialog).findByRole('progressbar', {
      name: 'Restoring the files',
    })
    expect(progress).not.toHaveAttribute('aria-valuenow')
    expect(
      within(dialog).getByRole('button', { name: 'Cancel' }),
    ).toBeDisabled()
    expect(
      within(dialog).getByRole('button', { name: 'Restore' }),
    ).toBeDisabled()
    await user.keyboard('{Escape}')
    expect(dialog).toBeInTheDocument()
    answer(COPY)
    expect(await screen.findByText('restored-20261225')).toBeInTheDocument()
  })

  it('names the links it left out, and says how many are named', async () => {
    post.mockResolvedValue({
      ...COPY,
      links_left_out: 3,
      links: [{ path: 'docs/latest', target: '../v2' }],
      entries_left_out: 4,
    })
    const user = userEvent.setup()
    show()
    await user.click(
      within(await open(user)).getByRole('button', { name: 'Restore' }),
    )
    const links = await screen.findByRole('region', {
      name: 'Links left out and where they lead',
    })
    expect(links).toHaveTextContent('docs/latest→../v2')
    expect(screen.getByRole('dialog')).toHaveTextContent(
      'Symbolic links left out: 3. A restore never writes links. Make again the ones you need. Named here: 1.',
    )
    expect(
      screen.getByText('Left out because this folder does not expose them: 4'),
    ).toBeInTheDocument()
  })

  it('says why no link is named in another person’s own folder', async () => {
    post.mockResolvedValue({ ...COPY, links_left_out: 2 })
    const user = userEvent.setup()
    show()
    await user.click(
      within(await open(user)).getByRole('button', { name: 'Restore' }),
    )
    expect(
      await screen.findByText(/Symbolic links left out: 2\./),
    ).toHaveTextContent(/the folder is another person's own/)
    expect(screen.queryByRole('region', { name: /Links left out/ })).toBeNull()
  })

  it('says that no backup holds the folder yet', async () => {
    get.mockResolvedValue({ items: [], can_restore: true })
    const user = userEvent.setup()
    show()
    const dialog = await open(user)
    expect(
      await within(dialog).findByText('No backup holds this folder yet'),
    ).toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: 'Restore' })).toBeNull()
  })

  it.each([
    [500, 'The server could not read the backup'],
    [501, 'This server keeps no backups to restore from.'],
    [503, 'The server could not record the restore in its ledger'],
    [507, 'The server has no room for the copy'],
    [409, 'Another folder is being restored right now'],
    [404, 'That backup is gone'],
    [502, 'it is not known whether the copy was made'],
  ])('says what a %i means and keeps the form', async (status, words) => {
    post.mockRejectedValue(new ApiError(status, 'module_error', 'engine words'))
    const user = userEvent.setup()
    show()
    const dialog = await open(user)
    await user.click(within(dialog).getByRole('button', { name: 'Restore' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(words)
    expect(
      within(dialog).getByRole('button', { name: 'Restore' }),
    ).toBeEnabled()
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('never says that nothing was written when no answer came', async () => {
    post.mockRejectedValue(new NetworkError('offline'))
    const user = userEvent.setup()
    show()
    const dialog = await open(user)
    await user.click(within(dialog).getByRole('button', { name: 'Restore' }))
    const alert = await within(dialog).findByRole('alert')
    expect(alert).toHaveTextContent('it is not known whether the copy was made')
    expect(alert).not.toHaveTextContent('Nothing was')
  })

  it.each([
    [400, 'New subfolder (optional)', 'That is not a new subfolder'],
    [409, 'New subfolder (optional)', 'That subfolder already exists'],
    [422, 'Passphrase (optional)', 'The backup did not open'],
  ])('puts a %i on the field it is about', async (status, label, words) => {
    post.mockRejectedValue(new ApiError(status, 'module_error', 'engine words'))
    const user = userEvent.setup()
    show()
    const dialog = await open(user)
    await user.type(
      within(dialog).getByLabelText('New subfolder (optional)'),
      'taken',
    )
    await user.click(within(dialog).getByRole('button', { name: 'Restore' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(words)
    expect(within(dialog).getByLabelText(label)).toHaveAccessibleDescription(
      expect.stringContaining(words),
    )
  })

  it('leaves a refusal by role to its own words', async () => {
    post.mockRejectedValue(new ApiError(403, 'forbidden', 'forbidden'))
    const user = userEvent.setup()
    show()
    const dialog = await open(user)
    await user.click(within(dialog).getByRole('button', { name: 'Restore' }))
    await waitFor(() => expect(toast.warning).toHaveBeenCalled())
    expect(within(dialog).queryByRole('alert')).toBeNull()
  })
})
