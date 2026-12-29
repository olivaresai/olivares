// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A session that is given secrets can ask the person for the administrative step-up before it
// starts (403 step_up_required): resumed, resumed when its limit resets, resumed to carry out
// its plan, handed off to another tool, or imported. Each control offers the ceremony and does
// the same once it is done; any other refusal keeps its own words.
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { clientAtEdition } from '@/test/edition-tree'
import { renderIntel } from '@/test/intel'

const api = vi.hoisted(() => ({
  resume: vi.fn(),
  resumeAtReset: vi.fn(),
  input: vi.fn(),
  inputText: vi.fn(),
  limitResumeSettings: vi.fn(),
  listProfiles: vi.fn(),
  handoffPreview: vi.fn(),
  handoff: vi.fn(),
  stop: vi.fn(),
  listWorkspaces: vi.fn(),
  createRun: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => ({
  ...(await orig<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: api,
}))
vi.mock('@/features/agentops/turn-interrupt', () => ({
  useTurnInterrupt: () => ({
    offered: false,
    allowed: false,
    pending: false,
    fenceUnavailable: false,
    interrupt: vi.fn(),
  }),
}))
const toast = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast }))

import { http } from '@/lib/api'
import { ApiError } from '@/lib/api/errors'
import type { RunDTO } from '@/lib/api/sessions/types'
import { useStepUpStore } from '@/stores/step-up'
import { useTenantStore } from '@/stores/tenant'
import { ConversationCard } from './conversation-cards'
import { ImportConversations } from './import-conversations'
import { RunActions } from './run-actions'
import { LimitNotice } from './session-limit'
import { MoveSessionDialog } from './session-move'

const run = (over: Partial<RunDTO> = {}) =>
  ({
    run_ref: 'run_1',
    state: 'stopped',
    transport: 'stream-json',
    provider_driver: 'claude',
    claude_session_id: 'sid-1',
    ...over,
  }) as unknown as RunDTO

const actions = (compact: boolean) => (
  <RunActions
    run={run()}
    caps={[{ id: 'resume', available: true }]}
    compact={compact}
    onClose={vi.fn()}
  />
)

type User = ReturnType<typeof userEvent.setup>

const chooseAccountB = async (user: User) => {
  await user.click(await screen.findByRole('combobox', { name: 'Account' }))
  await user.click(await screen.findByRole('option', { name: /Account B/ }))
}

const controls: {
  name: string
  ui: ReactElement
  button: string
  call: 'resume' | 'resumeAtReset' | 'handoff' | 'createRun'
  /** What the person chooses before the button can be pressed. */
  choose?: (user: User) => Promise<void>
}[] = [
  {
    name: 'Resume in the thread header',
    ui: actions(true),
    button: 'Resume',
    call: 'resume',
  },
  {
    name: 'Resume on the session card',
    ui: actions(false),
    button: 'Resume',
    call: 'resume',
  },
  {
    name: 'Resume at reset',
    ui: (
      <LimitNotice
        run={run({
          limit: {
            kind: 'usage',
            resets_at: new Date(Date.now() + 90 * 60_000).toISOString(),
            account_ref: 'ppf_a',
          },
        })}
        caps={[{ id: 'resume', available: true }]}
      />
    ),
    button: 'Resume at reset',
    call: 'resumeAtReset',
  },
  {
    name: 'Implement on a plan',
    ui: (
      <ConversationCard
        card={{ kind: 'plan', plan: '1. Read\n2. Change' }}
        run={run({ state: 'idle', permission_mode: 'plan' })}
        answerable
      />
    ),
    button: 'Implement',
    call: 'resume',
  },
  {
    name: 'A handoff to another tool',
    ui: (
      <MoveSessionDialog
        run={run({ provider_driver: 'codex', provider_profile_ref: 'ppf_a' })}
        onClose={vi.fn()}
      />
    ),
    button: 'Start new session',
    call: 'handoff',
    choose: chooseAccountB,
  },
  {
    name: 'A handoff of a session that is still running',
    ui: (
      <MoveSessionDialog
        run={run({
          state: 'running',
          provider_driver: 'codex',
          provider_profile_ref: 'ppf_a',
        })}
        onClose={vi.fn()}
      />
    ),
    button: 'Start new session',
    call: 'handoff',
    choose: chooseAccountB,
  },
  {
    name: 'An imported conversation',
    ui: <ImportConversations onClose={vi.fn()} onImported={vi.fn()} />,
    button: 'Import',
    call: 'createRun',
    choose: async (user) =>
      user.click(
        await screen.findByRole('button', { name: /Remember the orchard/ }),
      ),
  },
]

const show = (ui: ReactElement) =>
  renderIntel(ui, {
    auth: { activeTenant: 't1', can: () => true },
    queryClient: clientAtEdition('business'),
  })

beforeEach(() => {
  vi.clearAllMocks()
  useStepUpStore.getState().clear()
  useTenantStore.setState({ activeTenant: 't1' })
  api.limitResumeSettings.mockResolvedValue({ automatic: false })
  api.input.mockResolvedValue({ accepted: true })
  api.listProfiles.mockResolvedValue({
    items: [
      {
        profile_ref: 'ppf_b',
        driver: 'claude',
        environment_ref: 'env1',
        display_name: 'Account B',
        state: 'active',
        local_environment: true,
        operable: true,
      },
    ],
    has_more: false,
  })
  api.handoffPreview.mockResolvedValue({
    summary: 'The task: migrate the schema.',
    source_driver: 'codex',
    turns: 4,
    transcript_bytes: 2048,
  })
  api.listWorkspaces.mockResolvedValue({
    items: [
      {
        workspace_ref: 'ws-orchard',
        root_path: '/work/orchard',
        state: 'active',
      },
    ],
    has_more: false,
  })
  vi.spyOn(http, 'get').mockResolvedValue({
    items: [
      {
        provider_profile_ref: 'ppf_a',
        conversation_id: 'conversation-1',
        title: 'Remember the orchard',
        folder: '/work/orchard',
        modified: '2026-11-07T00:00:00Z',
      },
    ],
  })
})

afterEach(() => useStepUpStore.getState().clear())

describe.each(controls)('$name', ({ ui, button, call, choose }) => {
  const press = async () => {
    const user = userEvent.setup()
    show(ui)
    await choose?.(user)
    const control = await screen.findByRole('button', { name: button })
    await waitFor(() => expect(control).toBeEnabled())
    await user.click(control)
  }

  it('offers the step-up the session asks for, and does the same once it is done', async () => {
    api[call]
      .mockRejectedValueOnce(
        new ApiError(403, 'step_up_required', 'Complete the step-up first.'),
      )
      .mockResolvedValueOnce(run({ state: 'running' }))
    await press()
    await waitFor(() =>
      expect(useStepUpStore.getState().request?.action).toBe('sessions'),
    )
    expect(api[call]).toHaveBeenCalledOnce()
    expect(api.input).not.toHaveBeenCalled()
    // The engine asks before it stops a session it hands off; the console stops none itself.
    expect(api.stop).not.toHaveBeenCalled()
    expect(toast.error).not.toHaveBeenCalled()
    expect(screen.queryByText('Complete the step-up first.')).toBeNull()

    await act(async () => {
      useStepUpStore.getState().request?.retry?.()
    })
    await waitFor(() => expect(api[call]).toHaveBeenCalledTimes(2))
    // What is asked for: an attempt's own signal and guard do not serialize.
    const [first, second] = api[call].mock.calls.map((asked) =>
      JSON.stringify(asked),
    )
    expect(second).toBe(first)
    expect(second).toContain('"tenant":"t1"')
    expect(useStepUpStore.getState().request).toBeNull()
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('says any other refusal in its own words, with no step-up', async () => {
    api[call].mockRejectedValueOnce(
      new ApiError(409, 'conflict', 'The session is already running.'),
    )
    await press()
    await waitFor(() =>
      expect(
        [...toast.error.mock.calls.flat(), document.body.textContent].join(' '),
      ).toContain('The session is already running.'),
    )
    expect(useStepUpStore.getState().request).toBeNull()
    expect(api[call]).toHaveBeenCalledOnce()
  })
})
