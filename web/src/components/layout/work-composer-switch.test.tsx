// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Changing the model, the effort or the account of the open session from its message box: what
// the change does is said, in the engine's own answer, before the button that makes it.
import { screen, waitFor, within } from '@testing-library/react'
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
  profileModels: vi.fn(),
  activity: vi.fn(),
  queue: vi.fn(),
  handoffPreview: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: api,
}))
const switchRun = vi.hoisted(() => vi.fn())
vi.mock('@/features/sessions/live-switch-api', async (importOriginal) => ({
  ...(await importOriginal<
    typeof import('@/features/sessions/live-switch-api')
  >()),
  switchRun,
}))
const toasts = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast: toasts }))

import { ApiError } from '@/lib/api/errors'
import { OpenSessionContext } from '@/features/sessions/session-link-chip'
import type { RunDTO } from '@/lib/api/sessions/types'
import { WorkComposer } from './work-composer'

const PROFILE = {
  profile_ref: 'ppf_team',
  driver: 'claude',
  environment_ref: 'env-1',
  display_name: 'Team account',
  state: 'active',
  local_environment: true,
  operable: true,
  provider_kind: 'anthropic',
}
const SPARE = {
  ...PROFILE,
  profile_ref: 'ppf_spare',
  display_name: 'Spare account',
}
const CODEX = {
  ...PROFILE,
  profile_ref: 'ppf_codex',
  driver: 'codex',
  display_name: 'Codex main',
  provider_kind: 'openai',
}

const RUN: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: true,
  reads_agent_transcripts: true,
  run_ref: 'run_live',
  name: 'nightly',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'idle',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: true,
  critical: false,
  provider_driver: 'claude',
  provider_profile_ref: 'ppf_team',
  model_ref: 'opus-5-5',
  effort: 'medium',
}

/** The answer to the question «what would this do», and then to the change itself. */
const answers = (
  answer: Record<string, unknown>,
  made: Record<string, unknown> = answer,
) =>
  switchRun.mockImplementation(async (_run, body: { dry_run?: boolean }) =>
    body.dry_run ? { ...answer, dry_run: true } : made,
  )

const opened = vi.fn()
function show(over: Partial<RunDTO> = {}) {
  renderIntel(
    <OpenSessionContext.Provider value={opened}>
      <WorkComposer attached={{ run: { ...RUN, ...over }, group: 'active' }} />
    </OpenSessionContext.Provider>,
    {
      auth: { activeTenant: 'tnt-a', principal: testUserPrincipal('ana', 1) },
    },
  )
}
type User = ReturnType<typeof userEvent.setup>
const openPanel = async (user: User) =>
  user.click(await screen.findByTestId('composer-tool-model'))
const pickHaiku = async (user: User) => {
  await openPanel(user)
  await user.click(await screen.findByText('Claude Haiku 5.5'))
}
const pickAccount = async (user: User, name: RegExp) => {
  await openPanel(user)
  await user.click(await screen.findByTestId('composer-account'))
  await user.click(await screen.findByRole('option', { name }))
}
const says = () => screen.findByTestId('composer-switch-says')

beforeEach(() => {
  vi.clearAllMocks()
  sessionStorage.clear()
  api.listRuns.mockResolvedValue({ items: [], has_more: false })
  api.listProfiles.mockResolvedValue({ items: [PROFILE], has_more: false })
  api.listAccounts.mockResolvedValue({ items: [], has_more: false })
  api.listWorkspaces.mockResolvedValue({ items: [], has_more: false })
  api.input.mockResolvedValue({ accepted: true })
  api.queue.mockRejectedValue(new Error('no queue'))
  api.activity.mockResolvedValue({
    driver: 'claude',
    transcript: 'read',
    context_tokens: 0,
    compactions: [],
  })
  api.profileModels.mockResolvedValue({
    profile_ref: 'ppf_team',
    driver: 'claude',
    state: 'fresh',
    default_model: '',
    free_text: true,
    checked_at: '2026-10-12T10:00:00Z',
    refresh_interval_seconds: 120,
    models: [
      {
        id: 'opus-5-5',
        display_name: 'Claude Opus 5.5',
        is_default: true,
        effort_levels: ['low', 'medium', 'high'],
      },
      {
        id: 'haiku-5-5',
        display_name: 'Claude Haiku 5.5',
        effort_levels: ['low', 'high'],
      },
    ],
  })
  answers({ mode_applied: 'live_hot', allowed: true })
})

describe('the open session changes its model, effort or account', () => {
  it('says that nothing restarts, changes only when asked, and keeps the message', async () => {
    const user = userEvent.setup()
    show()
    const field = screen.getByRole('textbox', { name: 'Session turn' })
    await user.type(field, 'and now the tests')
    await pickHaiku(user)
    expect(await says()).toHaveTextContent(
      'From the next message. Nothing restarts.',
    )
    // Only the question went out so far, with what changes and nothing else.
    expect(switchRun).toHaveBeenCalledOnce()
    expect(switchRun).toHaveBeenCalledWith(
      'run_live',
      { model: 'haiku-5-5', dry_run: true },
      expect.objectContaining({ tenant: 'tnt-a' }),
    )
    await user.click(screen.getByTestId('composer-switch'))
    await waitFor(() =>
      expect(switchRun).toHaveBeenLastCalledWith(
        'run_live',
        { model: 'haiku-5-5' },
        { tenant: 'tnt-a' },
      ),
    )
    expect(toasts.success).toHaveBeenCalledWith(
      'Changed. It applies from your next message.',
    )
    await waitFor(() =>
      expect(screen.queryByTestId('composer-switch')).toBeNull(),
    )
    expect(field).toHaveValue('and now the tests')
  })

  it('says that the tool restarts on the same conversation', async () => {
    answers({ mode_applied: 'in_place_relaunch', allowed: true })
    const user = userEvent.setup()
    show()
    await openPanel(user)
    await user.click(await screen.findByLabelText('Effort'))
    await user.click(await screen.findByRole('option', { name: 'High' }))
    expect(await says()).toHaveTextContent(
      'The tool restarts and goes on with the same conversation.',
    )
    await user.click(screen.getByTestId('composer-switch'))
    await waitFor(() =>
      expect(switchRun).toHaveBeenLastCalledWith(
        'run_live',
        { effort: 'high' },
        { tenant: 'tnt-a' },
      ),
    )
    expect(toasts.success).toHaveBeenCalledWith(
      'Changed. The session goes on with the same conversation.',
    )
  })

  it('asks for the approval a change needs, and says it waits', async () => {
    answers(
      {
        mode_applied: 'in_place_relaunch',
        allowed: false,
        refusal_code: 'approval_required',
        refusal_reason: 'approval required',
      },
      {
        mode_applied: 'in_place_relaunch',
        allowed: true,
        waiting_approval: true,
        resume_approval_ref: 'apr_1',
      },
    )
    const user = userEvent.setup()
    show()
    await pickHaiku(user)
    expect(await says()).toHaveTextContent('Someone has to approve it first.')
    await user.click(screen.getByRole('button', { name: 'Ask for approval' }))
    await waitFor(() =>
      expect(toasts.success).toHaveBeenCalledWith(
        'Asked for approval. The session goes on with the change once it is approved.',
      ),
    )
  })

  it('says why the engine refuses, before any click, and offers a new session', async () => {
    answers({
      mode_applied: 'in_place_relaunch',
      allowed: false,
      refusal_code: 'template_pins_model',
      refusal_reason: 'the template pins the model',
    })
    const user = userEvent.setup()
    show()
    await pickHaiku(user)
    expect(await says()).toHaveTextContent(
      'The template this session started from sets its model.',
    )
    expect(screen.queryByTestId('composer-switch')).toBeNull()
    expect(screen.getByTestId('composer-new-with-choice')).toBeEnabled()
  })

  it("says a refusal it has no words for in the engine's own", async () => {
    answers({
      mode_applied: 'in_place_relaunch',
      allowed: false,
      refusal_code: 'something_new',
      refusal_reason: 'this account is not assigned to you',
    })
    const user = userEvent.setup()
    show()
    await pickHaiku(user)
    expect(await says()).toHaveTextContent(
      'this account is not assigned to you',
    )
  })

  it('keeps the choice and says why when the change itself is refused', async () => {
    switchRun.mockImplementation(async (_run, body: { dry_run?: boolean }) => {
      if (body.dry_run) return { mode_applied: 'live_hot', allowed: true }
      throw new ApiError(409, 'conflict', 'the session is starting')
    })
    const user = userEvent.setup()
    show()
    await pickHaiku(user)
    await user.click(await screen.findByTestId('composer-switch'))
    await waitFor(() =>
      expect(toasts.error).toHaveBeenCalledWith('the session is starting'),
    )
    expect(screen.getByTestId('composer-switch')).toBeEnabled()
  })

  it('offers only a new session on an engine that cannot change one', async () => {
    switchRun.mockRejectedValue(new ApiError(404, 'not_found', 'Not found'))
    const user = userEvent.setup()
    show()
    await pickHaiku(user)
    expect(await screen.findByText(/^This session keeps/)).toBeVisible()
    expect(screen.queryByTestId('composer-switch')).toBeNull()
    expect(screen.getByTestId('composer-new-with-choice')).toBeEnabled()
  })
})

describe('the accounts the open session can go on with', () => {
  beforeEach(() => {
    api.listProfiles.mockResolvedValue({
      items: [PROFILE, SPARE, CODEX],
      has_more: false,
    })
  })

  it('goes on with another account of the same tool', async () => {
    answers({ mode_applied: 'in_place_relaunch', allowed: true })
    const user = userEvent.setup()
    show()
    await pickAccount(user, /Spare account/)
    await says()
    expect(switchRun).toHaveBeenLastCalledWith(
      'run_live',
      {
        provider_profile_ref: 'ppf_spare',
        model: 'opus-5-5',
        effort: 'medium',
        dry_run: true,
      },
      expect.objectContaining({ tenant: 'tnt-a' }),
    )
  })

  it('has the summary read before another tool goes on, and opens the new session', async () => {
    api.handoffPreview.mockResolvedValue({
      summary: 'The task: migrate the schema.',
      source_driver: 'claude',
      turns: 4,
      transcript_bytes: 2048,
    })
    answers(
      { mode_applied: 'handoff_created', allowed: true },
      {
        mode_applied: 'handoff_created',
        allowed: true,
        handoff: { ...RUN, run_ref: 'run_next', summary_state: 'delivered' },
      },
    )
    const user = userEvent.setup()
    show()
    await pickAccount(user, /Codex main/)
    expect(await says()).toHaveTextContent(
      'A new session goes on from a summary that you read first.',
    )
    await user.click(screen.getByRole('button', { name: 'Read the summary…' }))
    const dialog = await screen.findByRole('dialog', {
      name: 'Move this session',
    })
    expect(within(dialog).getByText(/Codex main/)).toBeVisible()
    const summary = await within(dialog).findByDisplayValue(
      'The task: migrate the schema.',
    )
    await user.type(summary, ' Start with users.')
    // Nothing was made yet: only the question.
    expect(
      switchRun.mock.calls.every(
        ([, body]) => (body as { dry_run?: boolean }).dry_run,
      ),
    ).toBe(true)
    await user.click(
      within(dialog).getByRole('button', { name: 'Start new session' }),
    )
    await waitFor(() =>
      expect(switchRun).toHaveBeenLastCalledWith(
        'run_live',
        {
          provider_profile_ref: 'ppf_codex',
          summary: 'The task: migrate the schema. Start with users.',
        },
        { tenant: 'tnt-a' },
      ),
    )
    await waitFor(() => expect(opened).toHaveBeenCalled())
    expect(opened.mock.calls[0][0]).toBe('run:run_next')
  })

  it('closes an account that is at its limit', async () => {
    api.listAccounts.mockResolvedValue({
      items: [
        {
          account_ref: 'ppf_spare',
          driver: 'claude',
          name: 'spare',
          state: 'active',
          usage: [{ window: 'week', utilization: 100 }],
        },
      ],
      has_more: false,
    })
    const user = userEvent.setup()
    show()
    await openPanel(user)
    await user.click(await screen.findByTestId('composer-account'))
    await waitFor(() =>
      expect(
        screen.getByRole('option', { name: /Spare account/ }),
      ).toHaveAttribute('aria-disabled', 'true'),
    )
  })

  it('keeps a session that was given secrets on its account, and says so', async () => {
    const user = userEvent.setup()
    show({ secret_env: [{ env: 'TOKEN', secret: 'deploy' }] })
    await openPanel(user)
    expect(await screen.findByTestId('composer-account')).toBeDisabled()
    expect(
      screen.getByText(
        'This session was given secrets, so it stays on its account.',
      ),
    ).toBeVisible()
  })

  it("asks nothing of another person's session", async () => {
    const user = userEvent.setup()
    show({ acts_for: { kind: 'user', user_id: 'ben' } })
    await openPanel(user)
    expect(screen.queryByTestId('composer-account')).toBeNull()
    expect(switchRun).not.toHaveBeenCalled()
  })
})
