// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { onlineManager, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useRef } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient } from '@/test/intel'
import { OfflineActionsContext } from '@/components/ui/offline-actions'
import { useTenantStore } from '@/stores/tenant'
import { onTenantMoved, type TenantMovedError } from '@/lib/api/tenant-stamp'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { PassageNotes } from './passage-notes'
import type { RunDTO, WorkspaceDTO } from '@/lib/api/sessions/types'
import './i18n'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ can: () => true }),
}))

const workspace: WorkspaceDTO = {
  workspace_ref: 'ws-1',
  root_path: '/work/shop',
  mount_mode: 'rw',
  max_read_bytes: 1048576,
  dlp_mode: 'off',
  state: 'active',
}
const live: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: true,
  reads_agent_transcripts: true,
  run_ref: 'r-1',
  name: 'alpha',
  workspace_ref: 'ws-1',
  provider_driver: 'claude',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: false,
  critical: false,
}

function Rendered() {
  const ref = useRef<HTMLElement | null>(null)
  return (
    <>
      <article ref={ref}>
        <p>The checkout keeps the old postal rule.</p>
      </article>
      <PassageNotes
        workspace={workspace}
        path="docs/guide.md"
        container={ref}
      />
    </>
  )
}

describe('PassageNotes — notes on a Markdown passage, sent to a session', () => {
  // vi.spyOn on a method that is already a spy returns that spy with its calls:
  // each test starts from the real methods, so no call leaks into the next.
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('quotes the selected passage with its note and sends them to a live session of the workspace', async () => {
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [live, { ...live, run_ref: 'r-2', workspace_ref: 'ws-other' }],
      has_more: false,
    })
    const input = vi
      .spyOn(agentOpsApi, 'input')
      .mockResolvedValue({ accepted: true })
    const user = userEvent.setup()
    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <Rendered />
      </QueryClientProvider>,
    )
    const range = document.createRange()
    range.selectNodeContents(
      screen.getByText('The checkout keeps the old postal rule.'),
    )
    window.getSelection()!.removeAllRanges()
    window.getSelection()!.addRange(range)
    await user.click(screen.getByRole('button', { name: 'Add a note' }))
    await user.type(
      screen.getByRole('textbox', { name: 'Note' }),
      'Validate Canadian codes too.',
    )
    await user.click(screen.getByRole('button', { name: 'Add' }))
    // Only the live session of this workspace is offered.
    const target = await screen.findByRole('combobox', {
      name: 'Send notes to',
    })
    expect(target.querySelectorAll('option')).toHaveLength(1)
    await user.click(screen.getByRole('button', { name: 'Send' }))
    await waitFor(() => expect(input).toHaveBeenCalledTimes(1))
    const [ref, line] = input.mock.calls[0]!
    expect(ref).toBe('r-1')
    const text = JSON.parse(line).message.content as string
    expect(text).toBe(
      'Notes on docs/guide.md:\n\n> The checkout keeps the old postal rule.\n\nValidate Canadian codes too.',
    )
  })

  // A person goes on reading while a turn is on its way. The note that they add then was not
  // in that turn: it stays in the list and goes with the next one.
  it('keeps a note that was added while the others were being sent', async () => {
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [live],
      has_more: false,
    })
    let taken = () => {}
    const input = vi.spyOn(agentOpsApi, 'input').mockImplementation(
      () =>
        new Promise((resolve) => {
          taken = () => resolve({ accepted: true })
        }),
    )
    const user = userEvent.setup()
    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <Rendered />
      </QueryClientProvider>,
    )
    const add = async (note: string) => {
      const range = document.createRange()
      range.selectNodeContents(
        screen.getByText('The checkout keeps the old postal rule.'),
      )
      window.getSelection()!.removeAllRanges()
      window.getSelection()!.addRange(range)
      await user.click(screen.getByRole('button', { name: 'Add a note' }))
      await user.type(screen.getByRole('textbox', { name: 'Note' }), note)
      await user.click(screen.getByRole('button', { name: 'Add' }))
    }
    await add('The first note.')
    await user.click(await screen.findByRole('button', { name: 'Send' }))
    await waitFor(() => expect(input).toHaveBeenCalledTimes(1))
    await add('The second note.')
    await act(async () => taken())

    await waitFor(() => expect(screen.queryByText(/The first note/)).toBeNull())
    expect(screen.getByText(/The second note/)).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Send' }))
    await waitFor(() => expect(input).toHaveBeenCalledTimes(2))
    const text = JSON.parse(input.mock.calls[1]![1]).message.content as string
    expect(text).toContain('The second note.')
    expect(text).not.toContain('The first note.')
  })

  // «Add a note» only reads the browser's text selection, so it is not an action
  // the offline gate turns off; sending the notes is, and stays gated.
  it('keeps «Add a note» on while the engine cannot be reached', async () => {
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [live],
      has_more: false,
    })
    const user = userEvent.setup()
    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <OfflineActionsContext.Provider
          value={{ reason: 'Off while offline', lineId: 'offline-line' }}
        >
          <Rendered />
        </OfflineActionsContext.Provider>
      </QueryClientProvider>,
    )
    const range = document.createRange()
    range.selectNodeContents(
      screen.getByText('The checkout keeps the old postal rule.'),
    )
    window.getSelection()!.removeAllRanges()
    window.getSelection()!.addRange(range)
    const add = screen.getByRole('button', { name: 'Add a note' })
    expect(add).not.toHaveAttribute('aria-disabled')
    await user.click(add)
    expect(screen.getByRole('textbox', { name: 'Note' })).toBeVisible()
  })

  // Notes paused offline go to the session and the tenant they were sent from: both
  // travel in the mutation's variables, not in the closure react-query refreshes.
  // Notes asked in t1 are never sent after the person switched to t2 — not
  // to t2, and not to t1 behind their back either: the resumed send is refused, and said.
  it('refuses paused notes resumed after a switch of tenant', async () => {
    useTenantStore.setState({ activeTenant: 't1' })
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [live],
      has_more: false,
    })
    const input = vi
      .spyOn(agentOpsApi, 'input')
      .mockResolvedValue({ accepted: true })
    const user = userEvent.setup()
    const qc = createTestQueryClient()
    const tree = () => (
      <QueryClientProvider client={qc}>
        <Rendered />
      </QueryClientProvider>
    )
    const view = render(tree())
    const range = document.createRange()
    range.selectNodeContents(
      screen.getByText('The checkout keeps the old postal rule.'),
    )
    window.getSelection()!.removeAllRanges()
    window.getSelection()!.addRange(range)
    await user.click(screen.getByRole('button', { name: 'Add a note' }))
    await user.type(screen.getByRole('textbox', { name: 'Note' }), 'Check.')
    await user.click(screen.getByRole('button', { name: 'Add' }))
    await screen.findByRole('combobox', { name: 'Send notes to' })
    onlineManager.setOnline(false)
    try {
      await user.click(screen.getByRole('button', { name: 'Send' }))
      expect(input).not.toHaveBeenCalled()

      const refused = new Promise<TenantMovedError>((resolve) => {
        const off = onTenantMoved((err) => {
          off()
          resolve(err)
        })
      })
      act(() => useTenantStore.setState({ activeTenant: 't2' }))
      view.rerender(tree())
      act(() => onlineManager.setOnline(true))

      // Refused, and said: asked in t1, the session in t2.
      expect(await refused).toMatchObject({ askedIn: 't1', current: 't2' })
      expect(input).not.toHaveBeenCalled()
    } finally {
      onlineManager.setOnline(true)
      useTenantStore.setState({ activeTenant: null })
    }
  })
})
