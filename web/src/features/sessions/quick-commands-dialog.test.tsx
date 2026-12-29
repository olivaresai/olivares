// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The saved prompts, a person's own and their folder's: read, saved, changed and removed here.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, testUserPrincipal } from '@/test/intel'

const quick = vi.hoisted(() => ({
  list: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  remove: vi.fn(),
}))
vi.mock('./quick-commands-api', async (orig) => ({
  ...(await orig<typeof import('./quick-commands-api')>()),
  quickCommandsApi: quick,
}))
const toasts = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }))
vi.mock('@/components/ui/toaster', () => ({ toast: toasts }))

import { ApiError } from '@/lib/api/errors'
import { QUICK_COMMAND_PROMPT_BYTES } from './quick-commands-api'
import { QuickCommandsDialog } from './quick-commands-dialog'

const saved = (id: string, name: string, version = 1) => ({
  id,
  name,
  prompt: `${name}, please.`,
  version,
  created_at: '2026-12-20T09:00:00Z',
  updated_at: '2026-12-20T09:00:00Z',
})
const FOLDER = { ref: 'ws_1', name: 'accounting' }

const show = (
  over: Partial<Parameters<typeof QuickCommandsDialog>[0]> = {},
  can: (permission: string) => boolean = () => true,
) => {
  const onClose = vi.fn()
  renderIntel(
    <QuickCommandsDialog folder={FOLDER} onClose={onClose} {...over} />,
    { auth: { activeTenant: 'tnt-a', can } },
  )
  return onClose
}
const rows = () => screen.findAllByTestId('quick-command')

beforeEach(() => {
  vi.clearAllMocks()
  quick.list.mockImplementation(async (folder?: string) => ({
    items:
      folder === undefined
        ? [saved('qc_own', 'Weekly notes', 3)]
        : [saved('qc_folder', 'Check the books')],
  }))
  quick.update.mockResolvedValue(saved('qc_own', 'Weekly notes', 4))
  quick.remove.mockResolvedValue(undefined)
})

describe('QuickCommandsDialog', () => {
  it("lists the person's own and the folder's under their names", async () => {
    show()
    expect(await screen.findByRole('heading', { name: 'Yours' })).toBeVisible()
    expect(
      await screen.findByRole('heading', { name: 'Shared in accounting' }),
    ).toBeVisible()
    expect((await rows()).map((r) => r.textContent)).toEqual([
      expect.stringContaining('Weekly notes, please.'),
      expect.stringContaining('Check the books, please.'),
    ])
  })

  it('changes one on top of the version that was read', async () => {
    const user = userEvent.setup()
    show()
    await user.click(
      await screen.findByRole('button', { name: 'Edit “Weekly notes”' }),
    )
    const name = await screen.findByRole('textbox', { name: 'Name' })
    await user.clear(name)
    await user.type(name, 'Friday notes')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(quick.update).toHaveBeenCalledWith(
        undefined,
        'qc_own',
        {
          name: 'Friday notes',
          prompt: 'Weekly notes, please.',
          version: 3,
        },
        { tenant: 'tnt-a' },
      ),
    )
    // Back on the list, read again.
    expect(await screen.findByText('Quick commands')).toBeVisible()
  })

  it("keeps the words and says the engine's sentence when it refuses", async () => {
    quick.create.mockRejectedValue(
      new ApiError(409, 'conflict', 'a quick command has that name already'),
    )
    const user = userEvent.setup()
    const onClose = show({ words: 'Close the week.' })
    await user.type(
      await screen.findByRole('textbox', { name: 'Name' }),
      'Weekly notes',
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'a quick command has that name already',
    )
    expect(screen.getByRole('textbox', { name: 'Prompt' })).toHaveValue(
      'Close the week.',
    )
    expect(onClose).not.toHaveBeenCalled()
  })

  it('keeps what was typed when Escape closes it, and forgets it once saved', async () => {
    quick.create.mockResolvedValue(saved('qc_new', 'Close the week'))
    const user = userEvent.setup()
    const open = () =>
      renderIntel(<QuickCommandsDialog folder={FOLDER} onClose={vi.fn()} />, {
        auth: { activeTenant: 'tnt-a', principal: testUserPrincipal('u-1', 2) },
      })
    const newOne = async () =>
      user.click(
        await screen.findByRole('button', { name: 'New quick command' }),
      )
    const name = () => screen.findByRole('textbox', { name: 'Name' })
    const prompt = () => screen.findByRole('textbox', { name: 'Prompt' })

    const first = open()
    await newOne()
    await user.type(await name(), 'Close the week')
    await user.type(await prompt(), 'Close the books of this week.')
    await user.keyboard('{Escape}')
    first.unmount()

    const second = open()
    await newOne()
    expect(await name()).toHaveValue('')
    for (const restore of await screen.findAllByRole('button', {
      name: 'Bring it back',
    }))
      await user.click(restore)
    expect(await name()).toHaveValue('Close the week')
    expect(await prompt()).toHaveValue('Close the books of this week.')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(quick.create).toHaveBeenCalledTimes(1))
    await newOne()
    expect(screen.queryByRole('button', { name: 'Bring it back' })).toBeNull()
    second.unmount()
  })

  it('does not send a prompt longer than the engine keeps, and says how long it may be', async () => {
    show({ words: 'x'.repeat(QUICK_COMMAND_PROMPT_BYTES + 1) })
    await userEvent
      .setup()
      .type(await screen.findByRole('textbox', { name: 'Name' }), 'Long')
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(
      screen.getByText(/^A quick command holds up to 16/),
    ).toBeInTheDocument()
  })

  it('deletes one only after it is asked twice', async () => {
    const user = userEvent.setup()
    show()
    await user.click(
      await screen.findByRole('button', { name: 'Delete “Check the books”' }),
    )
    expect(quick.remove).not.toHaveBeenCalled()
    const row = (await rows()).find((r) =>
      r.textContent?.includes('Check the books'),
    )!
    // The focus is on the answer that keeps it.
    expect(within(row).getByRole('button', { name: 'Cancel' })).toHaveFocus()
    await user.click(within(row).getByRole('button', { name: 'Delete' }))
    await waitFor(() =>
      expect(quick.remove).toHaveBeenCalledWith('ws_1', 'qc_folder', {
        tenant: 'tnt-a',
      }),
    )
  })

  it("does not offer changes to the folder's without the right to write in it", async () => {
    show({}, (permission) => permission !== 'sessions:workspace:write')
    await screen.findByText('Check the books')
    expect(
      screen.queryByRole('button', { name: 'Edit “Check the books”' }),
    ).toBeNull()
    expect(
      screen.getByRole('button', { name: 'Edit “Weekly notes”' }),
    ).toBeVisible()
  })

  it('says a library that could not be read could not, not that it is empty', async () => {
    quick.list.mockRejectedValue(new ApiError(404, 'not_found', 'Not found'))
    show({ folder: undefined })
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'They could not be read.',
    )
    expect(screen.queryByText('None saved yet.')).toBeNull()
  })
})
