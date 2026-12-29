// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { onlineManager } from '@tanstack/react-query'
import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'
import { stubViewportWidth } from '@/test/viewport'
import { clearSessionDrafts, sessionDraftKey } from '@/lib/session-drafts'
import {
  addDraftCitation,
  buildAssistantCitation,
  parseAssistantCitations,
  serializeCitations,
} from '@/features/sessions/citations'

const auth = vi.hoisted(() => ({
  activeTenant: 'tnt-demo' as string | null,
  principal: { kind: 'user', actor: 'user:alice', user_id: 'alice' } as {
    kind: PrincipalKind
    actor: string
    user_id: string
  } | null,
  grants: [] as { tenant: string; tenant_name?: string }[],
  can: (_: string): boolean => true,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))

const api = vi.hoisted(() => ({
  listProfiles: vi.fn(),
  listWorkspaces: vi.fn(),
  input: vi.fn(),
  inputText: vi.fn(),
  inputWithAttachments: vi.fn(),
  uploadAttachment: vi.fn(),
  attachmentImage: vi.fn(),
  getRun: vi.fn(),
  profileModels: vi.fn(),
  activity: vi.fn(),
  queue: vi.fn(),
  queueAdd: vi.fn(),
  queueEdit: vi.fn(),
  queueOrder: vi.fn(),
  queueRemove: vi.fn(),
  queueSteer: vi.fn(),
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

import { sendMode } from '@/features/agentops/run-queue'
import type { RunDTO, RunQueueDTO } from '@/lib/api/sessions/types'
import type { PrincipalKind } from '@/lib/api/types'
import { OfflineActionsContext } from '@/components/ui/offline-actions'
import { WorkComposer } from './work-composer'

const RUNNING: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: true,
  reads_agent_transcripts: true,
  run_ref: 'run_live',
  name: 'nightly',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: true,
  critical: false,
  provider_driver: 'claude',
  provider_profile_ref: 'ppf_team',
}

const item = (
  id: string,
  text: string,
  attachments?: { id: string; media_type: string }[],
) => ({
  id,
  text,
  ...(attachments ? { attachments } : {}),
  queued_by: 'user:alice',
  queued_at: '2026-10-29T10:00:00Z',
})

const queueOf = (over: Partial<RunQueueDTO> = {}): RunQueueDTO => ({
  run_ref: RUNNING.run_ref,
  items: [],
  hold: 'turn',
  can_steer: true,
  ...over,
})

beforeEach(() => {
  vi.clearAllMocks()
  clearSessionDrafts()
  sessionStorage.clear()
  auth.activeTenant = 'tnt-demo'
  auth.can = () => true
  api.listProfiles.mockResolvedValue({ items: [], has_more: false })
  api.listWorkspaces.mockResolvedValue({ items: [], has_more: false })
  api.input.mockResolvedValue({ accepted: true })
  api.inputText.mockResolvedValue({ accepted: true })
  api.inputWithAttachments.mockResolvedValue({ accepted: true })
  api.uploadAttachment.mockResolvedValue({
    id: 'att_1',
    media_type: 'image/png',
    bytes: 4,
  })
  api.attachmentImage.mockResolvedValue(
    new Blob([new Uint8Array([137, 80, 78, 71])], { type: 'image/png' }),
  )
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
  api.profileModels.mockResolvedValue({ models: [] })
  api.queue.mockResolvedValue(queueOf())
  api.queueAdd.mockResolvedValue(item('q1', 'x'))
})

afterEach(() => vi.restoreAllMocks())

describe('sendMode', () => {
  const cases: [string, RunQueueDTO | undefined, boolean, 'queue' | 'send'][] =
    [
      ['an engine without a queue sends', undefined, false, 'send'],
      ['a turn running queues', queueOf(), false, 'queue'],
      ['a turn running, steered, sends into it', queueOf(), true, 'send'],
      [
        'a turn running in a tool that cannot steer queues even when steered',
        queueOf({ can_steer: false }),
        true,
        'queue',
      ],
      [
        'an idle session with nothing waiting sends',
        queueOf({ hold: undefined }),
        false,
        'send',
      ],
      [
        'messages already waiting keep the order, so a plain Enter queues',
        queueOf({ hold: undefined, items: [item('a', 'a')] }),
        false,
        'queue',
      ],
      [
        'a limit with nothing waiting sends, as it always did',
        queueOf({ hold: 'limit' }),
        false,
        'send',
      ],
    ]
  it.each(cases)('%s', (_name, queue, steer, want) => {
    expect(sendMode(queue, steer)).toBe(want)
  })
})

describe('the composer while the tool works', () => {
  const composer = (run = RUNNING) => (
    <WorkComposer attached={{ run, group: 'active' }} />
  )
  const field = () => screen.getByRole('textbox', { name: 'Session turn' })

  it('lines the message up on the server instead of sending it, and clears the field', async () => {
    const user = userEvent.setup()
    renderIntel(composer())
    await waitFor(() => expect(api.queue).toHaveBeenCalled())
    await user.type(field(), 'then run the linter')
    await user.keyboard('{Enter}')
    await waitFor(() =>
      expect(api.queueAdd).toHaveBeenCalledWith(
        'run_live',
        'then run the linter',
        { tenant: 'tnt-demo' },
      ),
    )
    expect(api.input).not.toHaveBeenCalled()
    expect(api.inputText).not.toHaveBeenCalled()
    await waitFor(() => expect(field()).toHaveValue(''))
  })

  it('steers on Ctrl+Enter: the message goes into the running turn and nothing is queued', async () => {
    const user = userEvent.setup()
    renderIntel(composer())
    await waitFor(() => expect(api.queue).toHaveBeenCalled())
    await user.type(field(), 'stop and use the other branch')
    await user.keyboard('{Control>}{Enter}{/Control}')
    await waitFor(() => expect(api.input).toHaveBeenCalledOnce())
    expect(api.queueAdd).not.toHaveBeenCalled()
  })

  it('queues on Ctrl+Enter when the tool takes no message into a running turn', async () => {
    api.queue.mockResolvedValue(queueOf({ can_steer: false }))
    const user = userEvent.setup()
    renderIntel(composer())
    await waitFor(() => expect(api.queue).toHaveBeenCalled())
    await user.type(field(), 'later')
    await user.keyboard('{Control>}{Enter}{/Control}')
    await waitFor(() => expect(api.queueAdd).toHaveBeenCalledOnce())
    expect(api.input).not.toHaveBeenCalled()
  })

  it('sends as it always did when the engine has no queue', async () => {
    api.queue.mockRejectedValue(new Error('404'))
    const user = userEvent.setup()
    renderIntel(composer())
    await user.type(field(), 'plain')
    await user.keyboard('{Enter}')
    await waitFor(() => expect(api.input).toHaveBeenCalledOnce())
    expect(api.queueAdd).not.toHaveBeenCalled()
  })

  it('sends when nothing is running or waiting', async () => {
    api.queue.mockResolvedValue(queueOf({ hold: undefined }))
    const user = userEvent.setup()
    renderIntel(composer({ ...RUNNING, state: 'idle' }))
    await user.type(field(), 'next')
    await user.keyboard('{Enter}')
    await waitFor(() => expect(api.input).toHaveBeenCalledOnce())
    expect(api.queueAdd).not.toHaveBeenCalled()
  })

  it('asks the engine, not the card: a turn begun a moment ago still reads idle on screen', async () => {
    const user = userEvent.setup()
    renderIntel(composer({ ...RUNNING, state: 'idle' }))
    await waitFor(() => expect(api.queue).toHaveBeenCalled())
    await user.type(field(), 'quick follow-up')
    await user.keyboard('{Enter}')
    await waitFor(() =>
      expect(api.queueAdd).toHaveBeenCalledWith('run_live', 'quick follow-up', {
        tenant: 'tnt-demo',
      }),
    )
    expect(api.input).not.toHaveBeenCalled()
  })

  // Business oversight reaches another person's session for what it is: its queue is theirs
  // (the engine answers 404, readsContent), so a message to it is sent directly.
  it("sends to another person's session directly, never reading or filling its queue", async () => {
    const user = userEvent.setup()
    renderIntel(
      composer({
        ...RUNNING,
        acts_for: { kind: 'user', user_id: 'bob', name: 'Bob' },
      }),
    )
    await user.type(field(), 'please pause here')
    await user.keyboard('{Enter}')
    await waitFor(() => expect(api.input).toHaveBeenCalledOnce())
    expect(api.queue).not.toHaveBeenCalled()
    expect(api.queueAdd).not.toHaveBeenCalled()
  })

  // Every run carries the workspace role it works under (`work_scope`); that is not a work
  // item. Only the work stamps make a session answer on the fenced plane (a real run found
  // the composer treating the role as a work item and never queueing).
  it('queues in an ordinary session, whatever workspace role it carries', async () => {
    const user = userEvent.setup()
    renderIntel(
      composer({
        ...RUNNING,
        work_scope: { role: 'worker', workspace_id: 'ws-1' },
      }),
    )
    await waitFor(() => expect(api.queue).toHaveBeenCalled())
    await user.type(field(), 'in a scoped session')
    await user.keyboard('{Enter}')
    await waitFor(() =>
      expect(api.queueAdd).toHaveBeenCalledWith(
        'run_live',
        'in a scoped session',
        { tenant: 'tnt-demo' },
      ),
    )
    expect(api.input).not.toHaveBeenCalled()
  })

  it('does not queue in a session started by a work item: the engine refuses it there', async () => {
    const user = userEvent.setup()
    renderIntel(composer({ ...RUNNING, work_item_id: 'wi-1' }))
    await user.type(field(), 'through the lease')
    await user.keyboard('{Enter}')
    await waitFor(() => expect(api.input).toHaveBeenCalledOnce())
    expect(api.queue).not.toHaveBeenCalled()
    expect(api.queueAdd).not.toHaveBeenCalled()
  })

  it('keeps the words and says so when the queue refuses the message', async () => {
    api.queueAdd.mockRejectedValue(new Error('the queue is full'))
    const user = userEvent.setup()
    renderIntel(composer())
    await waitFor(() => expect(api.queue).toHaveBeenCalled())
    await user.type(field(), 'keep these words')
    await user.keyboard('{Enter}')
    await waitFor(() => expect(toasts.error).toHaveBeenCalled())
    expect(field()).toHaveValue('keep these words')
  })

  // A phone has no line of keys under the field: its empty field says them.
  it('says what Enter does in a phone’s empty field while a turn runs', async () => {
    stubViewportWidth(390)
    try {
      renderIntel(composer())
      await waitFor(() =>
        expect(field()).toHaveAttribute(
          'placeholder',
          expect.stringContaining('Ctrl+Enter'),
        ),
      )
      expect(screen.queryByTestId('composer-keys')).not.toBeInTheDocument()
    } finally {
      stubViewportWidth(1440)
    }
  })

  it('queues a message together with attached images instead of bypassing the queue', async () => {
    const user = userEvent.setup()
    renderIntel(composer())
    await waitFor(() => expect(api.queue).toHaveBeenCalled())
    const file = new File([new Uint8Array([137, 80, 78, 71])], 'shot.png', {
      type: 'image/png',
    })
    await user.upload(screen.getByTestId('attach-input'), file)
    await waitFor(() => expect(api.uploadAttachment).toHaveBeenCalledOnce())
    await screen.findByTestId('attachment-tray')
    await user.type(field(), 'inspect this screenshot next')
    await user.keyboard('{Enter}')
    await waitFor(() =>
      expect(api.queueAdd).toHaveBeenCalledWith(
        'run_live',
        'inspect this screenshot next',
        { tenant: 'tnt-demo', attachments: ['att_1'] },
      ),
    )
    expect(api.inputWithAttachments).not.toHaveBeenCalled()
    expect(api.input).not.toHaveBeenCalled()
    await waitFor(() =>
      expect(screen.queryByTestId('attachment-tray')).not.toBeInTheDocument(),
    )
  })

  it('shows structured citation chips in the composer, serializes them on queue, and clears them', async () => {
    const user = userEvent.setup()
    const key = sessionDraftKey('tnt-demo', auth.principal, 'run_live')!
    addDraftCitation(
      key,
      buildAssistantCitation(
        'm1',
        'Context before. Core rule. After.',
        'Core rule.',
      ),
    )
    addDraftCitation(
      key,
      buildAssistantCitation('m2', 'Second detail here.', 'Second detail'),
    )
    renderIntel(composer())
    await waitFor(() => expect(api.queue).toHaveBeenCalled())
    expect(screen.getAllByTestId('composer-citation-chip')).toHaveLength(2)
    await user.type(field(), 'please verify both')
    await user.keyboard('{Enter}')
    await waitFor(() => expect(api.queueAdd).toHaveBeenCalledOnce())
    const sentText = api.queueAdd.mock.calls[0]![1] as string
    const parsed = parseAssistantCitations(sentText)
    expect(parsed.hasCitations).toBe(true)
    expect(parsed.citations.map((c) => c.id)).toEqual([
      'assistant-quote-1',
      'assistant-quote-2',
    ])
    expect(parsed.citations.map((c) => c.citation.text)).toEqual([
      'Core rule.',
      'Second detail',
    ])
    await waitFor(() =>
      expect(
        screen.queryByTestId('composer-citation-tray'),
      ).not.toBeInTheDocument(),
    )
  })
})

describe('the queue above the composer', () => {
  const composer = () => (
    <WorkComposer attached={{ run: RUNNING, group: 'active' }} />
  )
  const rows = () => screen.getAllByTestId('composer-queue-item')

  beforeEach(() => {
    api.queue.mockResolvedValue(
      queueOf({
        items: [item('a', 'run the tests'), item('b', 'then the linter')],
      }),
    )
  })

  it('lists the messages in order, with why the first has not gone', async () => {
    renderIntel(composer())
    await screen.findByTestId('composer-queue')
    expect(
      rows().map(
        (r) => within(r).getByText(/run the tests|then the linter/).textContent,
      ),
    ).toEqual(['run the tests', 'then the linter'])
    expect(screen.getByTestId('composer-queue-hold')).toHaveTextContent(
      'The tool is working. The first message goes when its turn ends.',
    )
  })

  it('moves a message later by asking the engine for the new order', async () => {
    api.queueOrder.mockResolvedValue(
      queueOf({
        items: [item('b', 'then the linter'), item('a', 'run the tests')],
      }),
    )
    const user = userEvent.setup()
    renderIntel(composer())
    await screen.findByTestId('composer-queue')
    await user.click(
      within(rows()[0]).getByRole('button', { name: 'Move later' }),
    )
    await waitFor(() =>
      expect(api.queueOrder).toHaveBeenCalledWith('run_live', ['b', 'a'], {
        tenant: 'tnt-demo',
      }),
    )
    await waitFor(() =>
      expect(
        within(rows()[0]).getByText('then the linter'),
      ).toBeInTheDocument(),
    )
  })

  it('cannot move the first earlier or the last later', async () => {
    renderIntel(composer())
    await screen.findByTestId('composer-queue')
    expect(
      within(rows()[0]).getByRole('button', { name: 'Move earlier' }),
    ).toBeDisabled()
    expect(
      within(rows()[1]).getByRole('button', { name: 'Move later' }),
    ).toBeDisabled()
  })

  it('edits a message in place and saves the new words', async () => {
    api.queueEdit.mockResolvedValue(item('a', 'run all the tests'))
    const user = userEvent.setup()
    renderIntel(composer())
    await screen.findByTestId('composer-queue')
    await user.click(
      within(rows()[0]).getByRole('button', { name: 'Edit message' }),
    )
    const box = screen.getByRole('textbox', { name: 'Edit the queued message' })
    await user.clear(box)
    await user.type(box, 'run all the tests')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(api.queueEdit).toHaveBeenCalledWith(
        'run_live',
        'a',
        'run all the tests',
        { tenant: 'tnt-demo' },
      ),
    )
  })

  // Enter in the edit box saves through `actions.edit.mutate`, with no Button
  // clicked; once the engine cannot be reached it does not.
  it('does not save an edit from the keyboard while the engine cannot be reached', async () => {
    api.queueEdit.mockResolvedValue(item('a', 'run all the tests'))
    const user = userEvent.setup()
    const Shell = ({ off }: { off: boolean }) => (
      <OfflineActionsContext.Provider
        value={
          off ? { reason: 'Off while offline', lineId: 'offline-line' } : null
        }
      >
        {composer()}
      </OfflineActionsContext.Provider>
    )
    const view = renderIntel(<Shell off={false} />)
    await screen.findByTestId('composer-queue')
    await user.click(
      within(rows()[0]).getByRole('button', { name: 'Edit message' }),
    )
    const box = screen.getByRole('textbox', { name: 'Edit the queued message' })
    await user.clear(box)
    await user.type(box, 'run all the tests')
    view.rerender(<Shell off />)
    await user.keyboard('{Enter}')
    expect(api.queueEdit).not.toHaveBeenCalled()
    // The edit is still open, with its words.
    expect(
      screen.getByRole('textbox', { name: 'Edit the queued message' }),
    ).toHaveValue('run all the tests')
  })

  it('removes a message without sending it', async () => {
    api.queueRemove.mockResolvedValue(
      queueOf({ items: [item('b', 'then the linter')] }),
    )
    const user = userEvent.setup()
    renderIntel(composer())
    await screen.findByTestId('composer-queue')
    await user.click(
      within(rows()[0]).getByRole('button', { name: 'Remove message' }),
    )
    await waitFor(() =>
      expect(api.queueRemove).toHaveBeenCalledWith('run_live', 'a', {
        tenant: 'tnt-demo',
      }),
    )
    expect(api.queueSteer).not.toHaveBeenCalled()
    await waitFor(() => expect(rows()).toHaveLength(1))
  })

  // A removal paused offline removes the message from the queue of the tenant it was
  // asked in: the tenant travels in the mutation's variables, not in the closure
  // react-query refreshes on a render.
  it('keeps the tenant a paused removal was asked in across a switch', async () => {
    api.queueRemove.mockResolvedValue(
      queueOf({ items: [item('b', 'then the linter')] }),
    )
    const user = userEvent.setup()
    const view = renderIntel(composer())
    await screen.findByTestId('composer-queue')
    const remove = within(rows()[0]).getByRole('button', {
      name: 'Remove message',
    })
    onlineManager.setOnline(false)
    try {
      await user.click(remove)
      expect(api.queueRemove).not.toHaveBeenCalled()

      auth.activeTenant = 'tnt-other'
      view.rerender(composer())
      act(() => onlineManager.setOnline(true))

      await waitFor(() =>
        expect(api.queueRemove).toHaveBeenCalledWith('run_live', 'a', {
          tenant: 'tnt-demo',
        }),
      )
    } finally {
      onlineManager.setOnline(true)
    }
  })

  it('steers one message into the running turn', async () => {
    api.queueSteer.mockResolvedValue({ accepted: true })
    const user = userEvent.setup()
    renderIntel(composer())
    await screen.findByTestId('composer-queue')
    await user.click(
      within(rows()[1]).getByRole('button', { name: 'Steer now' }),
    )
    await waitFor(() =>
      expect(api.queueSteer).toHaveBeenCalledWith('run_live', 'b', {
        tenant: 'tnt-demo',
      }),
    )
  })

  it('offers no Steer now where the tool takes no message into a running turn', async () => {
    api.queue.mockResolvedValue(
      queueOf({ can_steer: false, items: [item('a', 'run the tests')] }),
    )
    renderIntel(composer())
    await screen.findByTestId('composer-queue')
    expect(
      screen.queryByRole('button', { name: 'Steer now' }),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Send now' }),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Interrupt & send now' }),
    ).not.toBeInTheDocument()
  })

  it('offers Interrupt & send now for ACP drivers without mid-turn steer', async () => {
    api.queue.mockResolvedValue(
      queueOf({
        can_steer: false,
        can_interrupt_and_send: true,
        items: [item('a', 'urgent pivot')],
      }),
    )
    api.queueSteer.mockResolvedValue({ accepted: true })
    const user = userEvent.setup()
    renderIntel(composer())
    await screen.findByTestId('composer-queue')
    await user.click(
      screen.getByRole('button', { name: 'Interrupt & send now' }),
    )
    await waitFor(() =>
      expect(api.queueSteer).toHaveBeenCalledWith('run_live', 'a', {
        tenant: 'tnt-demo',
        interrupt: true,
      }),
    )
  })

  it('renders queued attachment thumbnails and lets edit remove an attachment', async () => {
    api.queue.mockResolvedValue(
      queueOf({
        items: [
          item('a', 'check these files', [
            { id: 'att_1', media_type: 'image/png' },
            { id: 'att_2', media_type: 'application/pdf' },
          ]),
        ],
      }),
    )
    api.queueEdit.mockResolvedValue(
      item('a', 'check these files', [
        { id: 'att_2', media_type: 'application/pdf' },
      ]),
    )
    const user = userEvent.setup()
    renderIntel(composer())
    await screen.findByTestId('composer-queue')
    await screen.findByRole('button', { name: 'Open Image 1 full size' })
    expect(
      screen.getByTestId('composer-queue-attachment-file'),
    ).toHaveTextContent('PDF')

    await user.click(
      within(rows()[0]).getByRole('button', { name: 'Edit message' }),
    )
    await user.click(
      screen.getByRole('button', { name: 'Remove attachment 1' }),
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(api.queueEdit).toHaveBeenCalledWith(
        'run_live',
        'a',
        'check these files',
        { tenant: 'tnt-demo', attachments: ['att_2'] },
      ),
    )
  })

  it('renders queued messages with serialized citations as inline chips without raw JSON', async () => {
    const wire = serializeCitations('Compare this against main.', [
      {
        id: 'c1',
        citation: buildAssistantCitation(
          'm9',
          'Strict invariant.',
          'Strict invariant.',
        ),
      },
    ])
    api.queue.mockResolvedValue(queueOf({ items: [item('a', wire)] }))
    renderIntel(composer())
    const row = await screen.findByTestId('composer-queue-item')
    expect(within(row).getByTestId('message-citation-chip')).toHaveTextContent(
      '“Strict invariant.”',
    )
    expect(row).toHaveTextContent('Compare this against main.')
    expect(row.textContent).not.toContain('<assistant_citations>')
  })

  it('allows saving a queued message when body text is cleared but citations or attachments remain', async () => {
    const citedOnly = serializeCitations('', [
      {
        id: 'c1',
        citation: buildAssistantCitation(
          'm9',
          'Strict invariant.',
          'Strict invariant.',
        ),
      },
    ])
    const wire = serializeCitations('Compare this against main.', [
      {
        id: 'c1',
        citation: buildAssistantCitation(
          'm9',
          'Strict invariant.',
          'Strict invariant.',
        ),
      },
    ])
    api.queue.mockResolvedValue(
      queueOf({
        items: [
          item('a', wire),
          item('b', 'with attachment', [
            { id: 'att_1', media_type: 'application/pdf' },
          ]),
        ],
      }),
    )
    api.queueEdit.mockResolvedValue(item('a', citedOnly))
    const user = userEvent.setup()
    renderIntel(composer())
    await screen.findByTestId('composer-queue')

    await user.click(
      within(rows()[0]).getByRole('button', { name: 'Edit message' }),
    )
    const box = screen.getByRole('textbox', { name: 'Edit the queued message' })
    await user.clear(box)
    const saveBtn = screen.getByRole('button', { name: 'Save' })
    expect(saveBtn).toBeEnabled()
    await user.click(saveBtn)
    await waitFor(() =>
      expect(api.queueEdit).toHaveBeenCalledWith('run_live', 'a', citedOnly, {
        tenant: 'tnt-demo',
      }),
    )

    api.queueEdit.mockResolvedValue(
      item('b', '', [{ id: 'att_1', media_type: 'application/pdf' }]),
    )
    await user.click(
      within(rows()[1]).getByRole('button', { name: 'Edit message' }),
    )
    const box2 = screen.getByRole('textbox', {
      name: 'Edit the queued message',
    })
    await user.clear(box2)
    const saveBtn2 = screen.getByRole('button', { name: 'Save' })
    expect(saveBtn2).toBeEnabled()
    await user.click(saveBtn2)
    await waitFor(() =>
      expect(api.queueEdit).toHaveBeenCalledWith('run_live', 'b', '', {
        tenant: 'tnt-demo',
      }),
    )
  })

  it('offers Send now, not Steer now, while the queue waits on something else', async () => {
    api.queue.mockResolvedValue(
      queueOf({ hold: 'limit', items: [item('a', 'run the tests')] }),
    )
    renderIntel(composer())
    await screen.findByTestId('composer-queue')
    expect(screen.getByTestId('composer-queue-hold')).toHaveTextContent(
      "The account's limit ended the last turn. The queue is kept.",
    )
    expect(screen.getByRole('button', { name: 'Send now' })).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Steer now' }),
    ).not.toBeInTheDocument()
  })

  it('says under the field which key waits for the turn and which one goes in now', async () => {
    renderIntel(composer())
    const field = screen.getByRole('textbox', { name: 'Session turn' })
    await waitFor(() =>
      expect(field).toHaveAccessibleDescription(
        'Enter after this turn Ctrl+Enter now',
      ),
    )
    // The keys take the field's second row, so the composer does not grow. Its placeholder
    // keeps to the first one: wrapped, it would give the field that row back.
    expect(field).toHaveAttribute('rows', '1')
    expect(field).toHaveClass(
      'min-h-11.5',
      'text-body-l',
      'text-ellipsis',
      'placeholder:truncate',
    )
    // It stays while the person types, which a placeholder does not.
    await userEvent.setup().type(field, 'and the linter')
    expect(screen.getByTestId('composer-keys')).toBeVisible()
  })

  it('names one key where the tool takes no message into a running turn', async () => {
    api.queue.mockResolvedValue(queueOf({ can_steer: false }))
    renderIntel(composer())
    expect(await screen.findByTestId('composer-keys')).toHaveTextContent(
      /^Enter after this turn$/,
    )
  })

  it('names no key while nothing runs', async () => {
    api.queue.mockResolvedValue(queueOf({ hold: undefined }))
    renderIntel(composer())
    await waitFor(() => expect(api.queue).toHaveBeenCalled())
    expect(screen.queryByTestId('composer-keys')).not.toBeInTheDocument()
    expect(
      screen.getByRole('textbox', { name: 'Session turn' }),
    ).toHaveAttribute('rows', '2')
  })

  it('shows nothing when the queue is empty', async () => {
    api.queue.mockResolvedValue(queueOf())
    renderIntel(composer())
    await waitFor(() => expect(api.queue).toHaveBeenCalled())
    expect(screen.queryByTestId('composer-queue')).not.toBeInTheDocument()
  })

  // A send the engine could not make is said, and Send now sends it again.
  it('says a message the engine could not hand over was not sent, and offers Send now', async () => {
    api.queue.mockResolvedValue(
      queueOf({
        hold: undefined,
        items: [item('a', 'READ README.md')],
        error: 'the server could not hand it to the session; send it again',
      }),
    )
    api.queueSteer.mockResolvedValue({ accepted: true })
    const user = userEvent.setup()
    renderIntel(composer())
    const error = await screen.findByTestId('composer-queue-error')
    expect(error).toHaveTextContent(
      'Not sent: the server could not hand it to the session; send it again',
    )
    expect(error).toHaveClass('text-danger')
    await user.click(screen.getByRole('button', { name: 'Send now' }))
    await waitFor(() =>
      expect(api.queueSteer).toHaveBeenCalledWith(
        RUNNING.run_ref,
        'a',
        expect.objectContaining({ tenant: 'tnt-demo' }),
      ),
    )
  })
})

// A first message typed while the launch waits is in the session's queue on the server;
// the composer shows it there in every state but released.
describe.each([
  [
    'waiting_approval',
    'approval',
    'Waiting for an approval. The queue is kept.',
  ],
  [
    'pending',
    'starting',
    'The session is starting. The first message goes once it runs.',
  ],
] as const)('the queue of a launch that is %s', (state, hold, words) => {
  it('shows the first message and why it has not gone', async () => {
    api.queue.mockResolvedValue(
      queueOf({ hold, items: [item('a', 'READ README.md')] }),
    )
    renderIntel(
      <WorkComposer
        attached={{ run: { ...RUNNING, state }, group: 'active' }}
      />,
    )
    await screen.findByTestId('composer-queue')
    expect(api.queue).toHaveBeenCalledWith(RUNNING.run_ref, expect.anything())
    expect(screen.getByText('READ README.md')).toBeInTheDocument()
    expect(screen.getByTestId('composer-queue-hold')).toHaveTextContent(words)
  })
})
