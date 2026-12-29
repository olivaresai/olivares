// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The message box of a session that sleeps: open, with the words that say a message wakes it,
// and honest about a wake that waits for a person's approval.
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, testUserPrincipal } from '@/test/intel'

const api = vi.hoisted(() => ({
  listRuns: vi.fn(),
  listProfiles: vi.fn(),
  listAccounts: vi.fn(),
  listWorkspaces: vi.fn(),
  getRun: vi.fn(),
  input: vi.fn(),
  resume: vi.fn(),
  commands: vi.fn(),
  profileModels: vi.fn(),
  activity: vi.fn(),
  queue: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: api,
}))
const toasts = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast: toasts }))

import { useSentTurns } from '@/features/sessions/sent-turns'
import type { RunDTO } from '@/lib/api/sessions/types'
import { WorkComposer } from './work-composer'

const ASLEEP = {
  process_state: 'stopped',
  peers: [],
  reads_conversation: true,
  reads_agent_transcripts: true,
  run_ref: 'run_asleep',
  name: 'nightly',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'stopped',
  reason: 'idle_policy',
  hibernated: true,
  claude_session_id: 'conversation-1',
  last_event_seq: 9,
  pep_provisioned: true,
  record_io: true,
  critical: false,
  provider_driver: 'claude',
  provider_profile_ref: 'ppf_team',
  model_ref: 'opus-5-5',
} as RunDTO

function show(over: Record<string, unknown> = {}) {
  return renderIntel(
    <WorkComposer
      attached={{ run: { ...ASLEEP, ...over } as RunDTO, group: 'settled' }}
    />,
    {
      auth: { activeTenant: 'tnt-a', principal: testUserPrincipal('ana', 1) },
    },
  )
}
const field = () => screen.getByRole('textbox', { name: 'Session turn' })
const sentHere = () =>
  (useSentTurns.getState().byRun[ASLEEP.run_ref] ?? []).length

beforeEach(() => {
  vi.clearAllMocks()
  sessionStorage.clear()
  useSentTurns.setState({ byRun: {}, seen: {}, said: {} })
  api.listRuns.mockResolvedValue({ items: [], has_more: false })
  api.listProfiles.mockResolvedValue({ items: [], has_more: false })
  api.listAccounts.mockResolvedValue({ items: [], has_more: false })
  api.listWorkspaces.mockResolvedValue({ items: [], has_more: false })
  api.profileModels.mockResolvedValue({ models: [] })
  api.queue.mockRejectedValue(new Error('no queue'))
  api.activity.mockResolvedValue({
    driver: 'claude',
    transcript: 'read',
    context_tokens: 0,
    compactions: [],
  })
  api.input.mockResolvedValue({ accepted: true, woke: true })
})

describe('a session that sleeps wakes with a message', () => {
  it('keeps its message box open and says what a message does, in no engine word', () => {
    const { container } = show()
    expect(field()).toBeEnabled()
    expect(field()).toHaveAttribute('placeholder', 'Send a message to wake it')
    expect(container.textContent).not.toMatch(/hibernat|idle_policy/i)
  })

  it('sends the message itself, with nothing to resume first', async () => {
    const user = userEvent.setup()
    show()
    await user.type(field(), 'go on with the tests{Enter}')
    await waitFor(() => expect(api.input).toHaveBeenCalledOnce())
    expect(api.input.mock.calls[0]![0]).toBe('run_asleep')
    expect(String(api.input.mock.calls[0]![1])).toContain(
      'go on with the tests',
    )
    expect(api.resume).not.toHaveBeenCalled()
    await waitFor(() => expect(field()).toHaveValue(''))
    expect(toasts.error).not.toHaveBeenCalled()
  })

  it('shows no sent message, and no failure, when the wake waits for an approval', async () => {
    api.input.mockResolvedValue({
      accepted: false,
      waking: true,
      resume_approval_ref: 'apr_1',
      approval_url: '/approvals/apr_1',
      stashed: true,
    })
    const user = userEvent.setup()
    show()
    await user.type(field(), 'deploy it{Enter}')
    await waitFor(() => expect(api.input).toHaveBeenCalledOnce())
    // The engine keeps the message in the session's queue, which is where it shows.
    await waitFor(() => expect(sentHere()).toBe(0))
    expect(field()).toHaveValue('')
    expect(toasts.error).not.toHaveBeenCalled()
  })

  it('gives the words back when the engine neither took nor kept them', async () => {
    api.input.mockResolvedValue({ accepted: false, waking: true })
    const user = userEvent.setup()
    show()
    await user.type(field(), 'deploy it{Enter}')
    await waitFor(() => expect(toasts.error).toHaveBeenCalledOnce())
    expect(field()).toHaveValue('deploy it')
  })

  it('says why the kept message has not gone', async () => {
    api.queue.mockResolvedValue({
      run_ref: ASLEEP.run_ref,
      items: [
        {
          id: 'q1',
          text: 'deploy it',
          queued_by: 'user:ana',
          queued_at: '2026-12-26T10:00:00Z',
        },
      ],
      hold: 'stopped',
      can_steer: false,
    })
    const { unmount } = show({ resume_approval_ref: 'apr_1' })
    expect(await screen.findByTestId('composer-queue-hold')).toHaveTextContent(
      'Waiting for an approval. The queue is kept.',
    )
    unmount()
    show()
    expect(await screen.findByTestId('composer-queue-hold')).toHaveTextContent(
      'The session is asleep. The queue is kept.',
    )
  })
})

describe('a session that does not sleep is not woken by typing', () => {
  it.each([
    ['one a person stopped', { hibernated: undefined, reason: '' }],
    ['one whose tool takes its own messages', { transport: 'remote-control' }],
  ])('%s keeps its message box closed', (_what, over) => {
    show(over)
    expect(field()).toBeDisabled()
    expect(field()).not.toHaveAttribute(
      'placeholder',
      'Send a message to wake it',
    )
  })
})
