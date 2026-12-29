// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Updating a tool its own installer put on the server: who installed it and the command the
// server runs, the sessions the update waits for, the engine's refusal in its words, and the
// installer's output. A tool that cannot be updated from here gives the reason and the command.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { waitFor } from '@testing-library/react'
import { renderIntel, screen, userEvent, within } from '@/test/intel'
import { ApiError } from '@/lib/api/errors'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)
const http = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('@/lib/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/client')>()
  return { ...actual, http: { ...actual.http, ...http } }
})

import type { ToolJob } from './api'
import { ToolUpdateDialog } from './tool-update'
import { toolUpdatesApi } from './tool-updates-api'
import './i18n'

const PATH = '/v1/m/agenttools/updates'
const codex = {
  driver: 'codex',
  installed: true,
  owner: 'npm' as const,
  update_with: 'owner' as const,
  program: '/usr/local/bin/codex',
  package: '@openai/codex',
  version: '0.161.0',
  command: 'npm install -g @openai/codex@latest',
  live_sessions: 0,
  pinned: false,
}
const jobOf = (id: string, over: Partial<ToolJob> = {}): ToolJob => ({
  id,
  kind: 'update',
  driver: 'codex',
  version: '0.161.0',
  from_version: '0.161.0',
  state: 'running',
  progress: '',
  ...over,
})

const props = {
  name: 'Codex',
  checking: false,
  onCheck: vi.fn(),
  onStarted: vi.fn(),
  onClose: vi.fn(),
}
const open = (
  update: Parameters<typeof ToolUpdateDialog>[0]['update'],
  over: Partial<Parameters<typeof ToolUpdateDialog>[0]> = {},
) =>
  renderIntel(<ToolUpdateDialog {...props} update={update} {...over} />, {
    auth: { activeTenant: 't1' },
  })

beforeEach(() => {
  vi.clearAllMocks()
  http.post.mockImplementation(
    async (_path: string, body: { request_id: string }) =>
      jobOf(body.request_id),
  )
})

describe('the update of a tool its own installer put here', () => {
  it('asks the engine who installed the tool', async () => {
    http.get.mockResolvedValue(codex)
    await expect(toolUpdatesApi.owner('codex')).resolves.toMatchObject(codex)
    expect(http.get).toHaveBeenCalledWith(
      PATH,
      expect.objectContaining({ query: { driver: 'codex' } }),
    )
  })

  it('names the installer, the version and the command, and starts the update once', async () => {
    const user = userEvent.setup()
    const { rerender } = open(codex)
    const dialog = screen.getByRole('dialog', { name: 'Update Codex' })
    expect(within(dialog).getByText('npm · @openai/codex')).toBeVisible()
    expect(within(dialog).getByText('0.161.0')).toBeVisible()
    expect(within(dialog).getByText(codex.command)).toBeVisible()
    await user.click(within(dialog).getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(props.onStarted).toHaveBeenCalled())
    expect(http.post).toHaveBeenCalledTimes(1)
    const [path, body, options] = http.post.mock.calls[0]!
    expect(path).toBe(PATH)
    expect(body).toEqual({ driver: 'codex', request_id: expect.any(String) })
    expect(options).toMatchObject({ tenant: 't1' })
    // What the installer writes, then the version it moved to, as the page reads the job.
    rerender(
      <ToolUpdateDialog
        {...props}
        update={codex}
        job={jobOf(body.request_id, { progress: 'added 1 package' })}
      />,
    )
    // The command's Copy has a status of its own: the update's is in its own region.
    const state = () =>
      within(
        within(dialog).getByRole('region', { name: 'Latest update' }),
      ).getByRole('status')
    expect(state()).toHaveTextContent('Updating…')
    expect(within(dialog).getByText('added 1 package')).toBeVisible()
    expect(within(dialog).queryByRole('button', { name: 'Update' })).toBeNull()
    rerender(
      <ToolUpdateDialog
        {...props}
        update={codex}
        job={jobOf(body.request_id, { state: 'succeeded', version: '0.162.0' })}
      />,
    )
    expect(state()).toHaveTextContent('Update complete · 0.161.0 → 0.162.0')
  })

  it("does not take another job of the page for this dialog's", () => {
    open(codex, { job: jobOf('another', { state: 'failed' }) })
    expect(screen.queryByText(/Update failed/)).toBeNull()
    expect(screen.getByRole('button', { name: 'Update' })).toBeEnabled()
  })

  it('waits for the sessions that use the tool, and asks again on request', async () => {
    const user = userEvent.setup()
    open({ ...codex, live_sessions: 2 })
    const update = screen.getByRole('button', { name: 'Update' })
    expect(update).toBeDisabled()
    expect(update).toHaveAccessibleDescription(
      '2 running sessions use Codex. The update waits until they end.',
    )
    await user.click(screen.getByRole('button', { name: 'Check again' }))
    expect(props.onCheck).toHaveBeenCalledTimes(1)
  })

  it("says the engine's refusal in the dialog and keeps the same request for the next press", async () => {
    http.post.mockRejectedValueOnce(
      new ApiError(
        409,
        'tool_in_use',
        'Codex was not updated, and its running sessions were not touched.',
      ),
    )
    const user = userEvent.setup()
    open(codex)
    const update = screen.getByRole('button', { name: 'Update' })
    await user.click(update)
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Codex was not updated, and its running sessions were not touched.',
    )
    expect(props.onStarted).not.toHaveBeenCalled()
    await user.click(update)
    await waitFor(() => expect(props.onStarted).toHaveBeenCalled())
    expect(http.post.mock.calls[1]![1]).toEqual(http.post.mock.calls[0]![1])
  })

  it('gives the reason and the command of a tool that is not updated from here', () => {
    open({
      driver: 'codex',
      installed: true,
      owner: 'homebrew',
      update_with: 'none',
      package: 'codex',
      command: 'brew upgrade codex',
      reason: 'Homebrew pins codex. Run brew unpin first.',
      live_sessions: 3,
      pinned: true,
    })
    const dialog = screen.getByRole('dialog', { name: 'Update Codex' })
    expect(dialog).toHaveAccessibleDescription(
      'Homebrew pins codex. Run brew unpin first.',
    )
    expect(within(dialog).getByText('Run this on the server')).toBeVisible()
    expect(within(dialog).getByText('brew upgrade codex')).toBeVisible()
    // A version nobody vouches for is not named, and nothing here updates it.
    expect(within(dialog).queryByText('Version on this server')).toBeNull()
    expect(within(dialog).queryByText(/running sessions/)).toBeNull()
    expect(within(dialog).queryByRole('button', { name: 'Update' })).toBeNull()
  })
})
