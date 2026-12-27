// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A KEY DRAWS THE FIELD AND NOTHING ELSE: the composer's pickers and buttons are drawn again only
// when what they show changes (the first word, the last one gone, a "/" or an "@" being typed).
import { act, fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  createTestQueryClient,
  renderIntel,
  testUserPrincipal,
  withTestLicense,
} from '@/test/intel'
import {
  clearSessionDrafts,
  readSessionDraft,
  rememberPrompt,
  sessionDraftKey,
} from '@/lib/session-drafts'
import {
  addDraftCitation,
  buildAssistantCitation,
} from '@/features/sessions/citations'
import type { RunDTO } from '@/lib/api/sessions/types'

const api = vi.hoisted(() => ({
  listRuns: vi.fn(),
  listProfiles: vi.fn(),
  listWorkspaces: vi.fn(),
  input: vi.fn(),
  profileModels: vi.fn(),
  activity: vi.fn(),
  queue: vi.fn(),
  commands: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/sessions/api')>()),
  agentOpsApi: api,
}))

// The Context button stands in the row beside the pickers and Send, and the composer draws it
// itself: it is drawn exactly as often as they are.
const row = vi.hoisted(() => ({ draws: 0 }))
vi.mock('@/features/sessions/context-controls', () => ({
  ContextControls: () => {
    row.draws += 1
    return null
  },
}))

import { WorkComposer } from './work-composer'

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
}
const ALICE = testUserPrincipal('alice', 1)
const KEY = sessionDraftKey('tnt-demo', ALICE, RUN.run_ref)!
const WORDS = 'a long thread keeps every key within a frame'

const field = () =>
  screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Session turn' })
const send = () => screen.getByTestId('composer-send')

/** The composer with its reads answered, so nothing but the keys draws it. */
async function open(principal: typeof ALICE | null = ALICE) {
  // server-info is asked again a second after it fails, and the composer is drawn when that
  // ends: unanswered, it lands on whichever key is typed then.
  const queryClient = withTestLicense(createTestQueryClient(), 'community')
  const view = renderIntel(
    <WorkComposer attached={{ run: RUN, group: 'active' }} />,
    { queryClient, auth: { activeTenant: 'tnt-demo', principal } },
  )
  await waitFor(() => {
    expect(api.listProfiles).toHaveBeenCalled()
    expect(api.activity).toHaveBeenCalled()
    expect(api.profileModels).toHaveBeenCalled()
  })
  await act(async () => {
    await new Promise((done) => setTimeout(done, 50))
  })
  expect(queryClient.isFetching()).toBe(0)
  return view
}

/** How often the row is drawn for each key of `text`. */
async function drawsPerKey(
  user: ReturnType<typeof userEvent.setup>,
  text: string,
) {
  const draws: number[] = []
  for (const key of text) {
    const before = row.draws
    await user.keyboard(key)
    draws.push(row.draws - before)
  }
  return draws
}

beforeEach(() => {
  vi.clearAllMocks()
  clearSessionDrafts()
  sessionStorage.clear()
  localStorage.clear()
  api.listRuns.mockResolvedValue({ items: [], has_more: false })
  api.listProfiles.mockResolvedValue({ items: [], has_more: false })
  api.listWorkspaces.mockResolvedValue({ items: [], has_more: false })
  api.input.mockResolvedValue({ accepted: true })
  api.queue.mockRejectedValue(new Error('no queue'))
  api.commands.mockResolvedValue({ reported: true, commands: [] })
  api.activity.mockResolvedValue({
    driver: 'claude',
    transcript: 'read',
    context_tokens: 0,
    compactions: [],
    todos: [],
    agents: [],
    tasks: [],
    files: [],
    skills: [],
    mcp_servers: [],
  })
  api.profileModels.mockResolvedValue({
    profile_ref: 'ppf_team',
    driver: 'claude',
    state: 'fresh',
    default_model: '',
    free_text: true,
    checked_at: '2026-10-12T10:00:00Z',
    refresh_interval_seconds: 120,
    models: [],
  })
})

describe('typing in the composer', () => {
  it('draws the pickers and buttons for the first character and for no other', async () => {
    const user = userEvent.setup()
    await open()
    expect(send()).toBeDisabled()
    await user.click(field())
    const [first, ...rest] = await drawsPerKey(user, WORDS)
    expect(first).toBeGreaterThan(0)
    expect(rest).toEqual(rest.map(() => 0))
    expect(field()).toHaveValue(WORDS)
    expect(readSessionDraft(KEY)).toBe(WORDS)
    expect(send()).toBeEnabled()
    // The last character gone, Send is quiet again.
    await user.clear(field())
    expect(send()).toBeDisabled()
  })

  it('draws them for no key while passages are cited', async () => {
    const quoted = 'The build is green.'
    addDraftCitation(KEY, buildAssistantCitation('msg-1', quoted, quoted))
    const user = userEvent.setup()
    await open()
    expect(screen.getAllByTestId('composer-citation-chip')).toHaveLength(1)
    await user.click(field())
    const [, ...rest] = await drawsPerKey(user, WORDS)
    expect(rest).toEqual(rest.map(() => 0))
    expect(screen.getAllByTestId('composer-citation-chip')).toHaveLength(1)
  })

  it('does the same where a draft has no address to be saved under', async () => {
    const user = userEvent.setup()
    await open(null)
    await user.click(field())
    const [, ...rest] = await drawsPerKey(user, WORDS)
    expect(rest).toEqual(rest.map(() => 0))
    expect(field()).toHaveValue(WORDS)
    await user.keyboard('{Enter}')
    await waitFor(() => expect(api.input).toHaveBeenCalledOnce())
    expect(JSON.stringify(api.input.mock.calls[0])).toContain(WORDS)
    expect(field()).toHaveValue('')
  })

  it('writes where the caret is, in the middle of the words too', async () => {
    const user = userEvent.setup()
    await open()
    await user.type(field(), 'one three')
    field().setSelectionRange(4, 4)
    await user.keyboard('two ')
    expect(field()).toHaveValue('one two three')
    expect(field().selectionStart).toBe(8)
  })

  it('sends nothing with the Enter that chooses a character of an IME composition', async () => {
    await open()
    fireEvent.compositionStart(field())
    fireEvent.change(field(), { target: { value: '日本' } })
    fireEvent.keyDown(field(), { key: 'Enter', isComposing: true })
    expect(api.input).not.toHaveBeenCalled()
    expect(field()).toHaveValue('日本')
    fireEvent.compositionEnd(field())
    fireEvent.keyDown(field(), { key: 'Enter' })
    await waitFor(() => expect(api.input).toHaveBeenCalledOnce())
    expect(JSON.stringify(api.input.mock.calls[0])).toContain('日本')
  })

  it('opens the "/" list as it is typed and recalls the last prompt with ArrowUp', async () => {
    rememberPrompt(KEY, 'run the tests')
    const user = userEvent.setup()
    await open()
    await user.click(field())
    await user.keyboard('{ArrowUp}')
    expect(field()).toHaveValue('run the tests')
    await user.keyboard('{ArrowDown}')
    expect(field()).toHaveValue('')
    await user.keyboard('/')
    await waitFor(() => expect(api.commands).toHaveBeenCalled())
    expect(field()).toHaveAttribute('aria-autocomplete', 'list')
    await user.keyboard(' ')
    expect(field()).not.toHaveAttribute('aria-autocomplete')
  })
})
