// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient } from '@/test/intel'
import { queryKeys } from '@/lib/api/query'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { ApiError } from '@/lib/api/errors'
import { OfflineActionsContext } from '@/components/ui/offline-actions'
import { toast } from '@/components/ui/toaster'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type { RunDTO } from '@/lib/api/sessions/types'
import { useNewSessionDialog } from '@/features/first-hour/new-session-store'
import { readDraftCitations, clearDraftCitations } from './citations'
import { SessionConversation } from './session-conversation'
import { OpenAgentContext } from './open-agent'
import { OpenSessionContext } from './session-link-chip'
import {
  forgetOpenRowsForTests,
  isRowOpen,
  openScope,
} from './conversation-open'
import { sentPlace, sentTurnsPartition, useSentTurns } from './sent-turns'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import {
  readSessionDraft,
  sessionDraftKey,
  writeSessionDraft,
} from '@/lib/session-drafts'
import nativeHistory from './fixtures/codex-native-history.json'
import claudeStream from './fixtures/claude-2.1.309-subagents.jsonl?raw'
import './i18n'

const attachStatus = vi.hoisted(() => ({
  value: 'open' as 'open' | 'connecting' | 'error' | 'closed',
}))
const onFrameRef = vi.hoisted(() => ({
  current: null as
    | ((f: { seq: number; stream: string; line: string; at?: string }) => void)
    | null,
}))
const onHistoryRef = vi.hoisted(() => ({
  current: null as ((lines: string[]) => void) | null,
}))
const onHistoryWaitRef = vi.hoisted(() => ({
  current: null as
    ((wait: { retryAfter: number; try: number } | null) => void) | null,
}))
const onDeltaRef = vi.hoisted(() => ({
  current: null as
    | ((
        f: { seq: number; stream: string; line: string; at?: string } | null,
      ) => void)
    | null,
}))
const messageRights = vi.hoisted(() => ({ writable: true }))
// The one permission a case takes away, named by the view that asks for it.
const deniedRight = vi.hoisted(() => ({ value: '' }))

vi.mock('@/features/agentops/attach', () => ({
  useRunAttach: (opts: {
    onFrame: (f: { seq: number; stream: string; line: string }) => void
    onHistory?: (lines: string[]) => void
    onHistoryWait?: (wait: { retryAfter: number; try: number } | null) => void
    onDelta?: (
      f: { seq: number; stream: string; line: string; at?: string } | null,
    ) => void
  }) => {
    onFrameRef.current = opts.onFrame
    onHistoryRef.current = opts.onHistory ?? null
    onHistoryWaitRef.current = opts.onHistoryWait ?? null
    onDeltaRef.current = opts.onDelta ?? null
    return {
      status: attachStatus.value,
      ended: false,
      ioUnavailable: null,
      retry: () => {},
    }
  },
}))

// Edit from here as a stand-in, only where a case names the turn it continues with: its
// one button continues at once with the words «w» and that turn. Every other case gets the
// real dialog.
const editStandIn = vi.hoisted(() => ({
  from: undefined as { run: string; turn: number } | undefined,
}))
vi.mock('./edit-from-here', async (orig) => {
  const { createElement } = await import('react')
  const real = await orig<typeof import('./edit-from-here')>()
  return {
    ...real,
    EditFromHere: (props: Parameters<typeof real.EditFromHere>[0]) =>
      editStandIn.from
        ? createElement(
            'button',
            {
              type: 'button',
              onClick: () => props.onContinue('w', editStandIn.from),
            },
            'Continue as the stand-in',
          )
        : createElement(real.EditFromHere, props),
  }
})

// The speaker control on a reply is an edition slot (features/edition-slots.ts), filled by
// the Read aloud folder, which the Community console does not hold. This file holds where
// the reply puts whatever fills the slot, so it fills the slot with a stand-in in every
// tree; the real control is held by features/read-aloud.
vi.mock('@/features/edition-slots', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/features/edition-slots')>()
  return {
    ...actual,
    EDITION_SLOTS: {
      ...actual.EDITION_SLOTS,
      ReadAloud: ({ markdown }: { markdown: () => string }) => (
        <button type="button" data-testid="read-aloud" data-said={markdown()}>
          Read aloud
        </button>
      ),
    },
  }
})

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (permission: string) =>
      permission !== deniedRight.value &&
      (permission !== 'sessions:run:write' || messageRights.writable),
    activeTenant: 'demo',
    principal: { kind: 'user', actor: 'alice', user_id: 'alice' },
  }),
}))

const run: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: false,
  reads_agent_transcripts: false,
  run_ref: 'run_1',
  name: 'session',
  authz_workspace_id: 'default-workspace',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: true,
  critical: false,
}

let lastClient: QueryClient | null = null
const qcIdle = () => lastClient?.isFetching() === 0

function wrap(
  overrides: Partial<RunDTO> = {},
  props: Partial<Parameters<typeof SessionConversation>[0]> = {},
) {
  const qc = (lastClient = createTestQueryClient())
  return render(
    <QueryClientProvider client={qc}>
      <SessionConversation
        run={{ ...run, ...overrides }}
        composerId="work-composer-input"
        {...props}
      />
    </QueryClientProvider>,
  )
}

/** The person's turn as a right-aligned block in the tile fill, with no line around it. */
function expectMutedBlock(el: HTMLElement) {
  const cls = el.className.split(/\s+/)
  expect(cls).toEqual(
    expect.arrayContaining([
      'bg-tile',
      'rounded-card',
      'ml-auto',
      'w-fit',
      'max-w-[80%]',
    ]),
  )
  for (const raised of ['bg-surface', 'shadow-[var(--shadow-card)]'])
    expect(cls).not.toContain(raised)
}

function push(line: string, seq = 1, at?: string) {
  onFrameRef.current?.({ seq, stream: 'stdout', line, ...(at ? { at } : {}) })
}

beforeEach(() => {
  messageRights.writable = true
  deniedRight.value = ''
  editStandIn.from = undefined
  attachStatus.value = 'open'
  onFrameRef.current = null
  useSentTurns.setState({ byRun: {}, seen: {}, said: {} })
  window.sessionStorage.clear()
  forgetOpenRowsForTests()
})

describe('SessionConversation', () => {
  it('clears task placeholders across a sign-in owner change', async () => {
    const activity = vi
      .spyOn(agentOpsApi, 'activity')
      .mockResolvedValueOnce({
        transcript: 'read',
        todos: [{ content: 'Previous owner task', status: 'pending' }],
      } as Awaited<ReturnType<typeof agentOpsApi.activity>>)
      .mockImplementation(() => new Promise(() => {}))
    try {
      wrap({
        provider_driver: 'claude',
        reads_conversation: true,
        reads_agent_transcripts: true,
      })
      await screen.findByText('Previous owner task')
      act(() => {
        lastClient!.clear()
        useSessionStore.setState((s) => ({
          credentialGeneration: s.credentialGeneration + 1,
        }))
      })
      expect(screen.queryByText('Previous owner task')).toBeNull()
    } finally {
      activity.mockRestore()
    }
  })

  it.each(['refused', 'pending', 'missing'])(
    'keeps inline todos when activity is %s',
    async (status) => {
      const activity = vi.spyOn(agentOpsApi, 'activity')
      if (status === 'refused')
        activity.mockRejectedValue(
          new ApiError(409, 'conflict', 'Transcript unavailable'),
        )
      else
        activity.mockResolvedValue({
          transcript: status,
          todos: [],
        } as unknown as Awaited<ReturnType<typeof agentOpsApi.activity>>)
      try {
        wrap({
          provider_driver: 'claude',
          reads_conversation: true,
          reads_agent_transcripts: true,
        })
        act(() =>
          push(
            JSON.stringify({
              type: 'assistant',
              message: {
                content: [
                  {
                    type: 'tool_use',
                    id: 'todo-1',
                    name: 'TodoWrite',
                    input: {
                      todos: [
                        {
                          content: 'Keep inline task',
                          status: 'pending',
                          activeForm: '',
                        },
                      ],
                    },
                  },
                ],
              },
            }),
          ),
        )
        await waitFor(() => expect(qcIdle()).toBe(true))
        expect(screen.queryByRole('alert')).toBeNull()
        expect(screen.getByTestId('conversation-card-todos')).toHaveTextContent(
          'Keep inline task',
        )
      } finally {
        activity.mockRestore()
      }
    },
  )

  it.each(['claude', 'codex'])(
    'renders the %s current task list in the conversation and refreshes it',
    async (provider_driver) => {
      const activity = vi.spyOn(agentOpsApi, 'activity').mockResolvedValue({
        transcript: 'read',
        todos: [{ content: 'Read the code', status: 'pending' }],
      } as Awaited<ReturnType<typeof agentOpsApi.activity>>)
      try {
        wrap({
          provider_driver,
          reads_conversation: true,
          reads_agent_transcripts: provider_driver === 'claude',
        })
        expect(
          await screen.findByTestId('conversation-card-todos'),
        ).toHaveTextContent('Read the code')
        activity.mockResolvedValue({
          transcript: 'read',
          todos: [{ content: 'Read the code', status: 'completed' }],
        } as Awaited<ReturnType<typeof agentOpsApi.activity>>)
        await act(async () => {
          await lastClient!.invalidateQueries({
            queryKey: agentOpsKeys.runActivity(
              useTenantStore.getState().activeTenant,
              run.run_ref,
            ),
          })
        })
        await waitFor(() =>
          expect(
            screen.getByTestId('conversation-card-todos'),
          ).toHaveTextContent('1 of 1'),
        )
        expect(screen.getAllByTestId('conversation-card-todos')).toHaveLength(1)
      } finally {
        activity.mockRestore()
      }
    },
  )

  it.each([
    'live',
    'pending turn',
    'later operator',
    'no write permission',
    'stopped',
    'pending',
    'approval',
  ])('checks whether a question is answerable with %s', async (reason) => {
    messageRights.writable = reason !== 'no write permission'
    wrap({
      state:
        reason === 'stopped'
          ? 'stopped'
          : reason === 'pending'
            ? 'pending'
            : 'running',
      ...(reason === 'approval' ? { pending_approval_ref: 'approval-1' } : {}),
    })
    act(() =>
      push(
        JSON.stringify({
          type: 'assistant',
          message: {
            content: [
              {
                type: 'tool_use',
                id: 'q1',
                name: 'AskUserQuestion',
                input: {
                  questions: [
                    {
                      question: 'Which store?',
                      header: 'Store',
                      multiSelect: false,
                      options: [{ label: 'SQLite', description: 'Local' }],
                    },
                  ],
                },
              },
            ],
          },
        }),
        1,
      ),
    )
    if (reason === 'pending turn')
      act(() =>
        useSentTurns
          .getState()
          .note(sentTurnsPartition(), run.run_ref, { text: 'Already sent' }),
      )
    if (reason === 'later operator')
      act(() =>
        push(
          JSON.stringify({
            type: 'user',
            message: { role: 'user', content: 'Moved on' },
          }),
          2,
        ),
      )
    expect(
      await screen.findByTestId('conversation-card-question'),
    ).toBeInTheDocument()
    if (reason === 'live') {
      expect(
        screen.getByRole('button', { name: 'Send answer' }),
      ).toBeInTheDocument()
      expect(screen.getByRole('radio', { name: /SQLite/ })).toBeEnabled()
    } else {
      expect(screen.queryByRole('button', { name: 'Send answer' })).toBeNull()
      expect(screen.getByRole('radio', { name: /SQLite/ })).toBeDisabled()
    }
  })

  it('never says of a session that failed that it has no messages yet', () => {
    attachStatus.value = 'closed'
    wrap({ state: 'failed', reason: 'provider temporarily unavailable' })
    expect(screen.queryByText('No messages yet.')).toBeNull()
  })
  it('asks an idle session with no turn yet for its first message through the composer, not the thread', async () => {
    const onFirstMessage = vi.fn()
    wrap({ state: 'idle' }, { onFirstMessage })
    await waitFor(() =>
      expect(onFirstMessage).toHaveBeenLastCalledWith('run_1', true),
    )
    // The words are the composer's placeholder (work-composer.tsx); the thread says nothing.
    expect(screen.queryByText('Write the first message')).toBeNull()
    expect(screen.queryByText('Waiting for the session…')).toBeNull()
  })
  it('tells a person who cannot write that there are no messages yet, as the composer draws no field for them', () => {
    messageRights.writable = false
    wrap({ state: 'idle' })
    expect(screen.getByText('No messages yet.')).toBeInTheDocument()
    expect(screen.queryByText('Write the first message')).toBeNull()
  })
  it('keeps the first-message words in the thread where no composer is drawn', () => {
    wrap({ state: 'idle' }, { composerId: undefined })
    expect(screen.getByText('Write the first message')).toBeInTheDocument()
  })
  it('stops asking for the first message once the session is working', async () => {
    const onFirstMessage = vi.fn()
    wrap({ state: 'running' }, { onFirstMessage })
    await screen.findByText('Waiting for the session…')
    expect(onFirstMessage).not.toHaveBeenCalledWith('run_1', true)
  })
  describe('the first message box', () => {
    // The work surface's message box, as the composer draws it for this session.
    const box = () => {
      const field = document.createElement('textarea')
      field.id = 'work-composer-input'
      field.dataset.sessionDraftKey = sessionDraftKey(
        'demo',
        { kind: 'user', actor: 'alice', user_id: 'alice' },
        'run_1',
      )!
      document.body.append(field)
      return field
    }
    afterEach(() => document.getElementById('work-composer-input')?.remove())

    it('takes the keyboard when the session waits for its first message', async () => {
      const field = box()
      wrap({ state: 'idle' })
      await waitFor(() => expect(field).toHaveFocus())
    })

    it('leaves the keyboard where the person has it', async () => {
      const field = box()
      const row = document.createElement('button')
      document.body.append(row)
      row.focus()
      try {
        const onFirstMessage = vi.fn()
        wrap({ state: 'idle' }, { onFirstMessage })
        await waitFor(() =>
          expect(onFirstMessage).toHaveBeenLastCalledWith('run_1', true),
        )
        expect(row).toHaveFocus()
        expect(field).not.toHaveFocus()
      } finally {
        row.remove()
      }
    })

    it('does not take the keyboard while turns are on their way', async () => {
      const field = box()
      wrap({ state: 'running' })
      await screen.findByText('Waiting for the session…')
      expect(field).not.toHaveFocus()
    })
  })
  it('does not ask for a sentence after a host isolation refusal', () => {
    attachStatus.value = 'closed'
    wrap({
      state: 'failed',
      reason:
        'the session was not started because its network boundary could not be set up: the host or container must allow unprivileged user and network namespaces and Landlock: operation not permitted',
    })
    expect(screen.queryByText('No messages yet.')).not.toBeInTheDocument()
    act(() => onHistoryRef.current?.([JSON.stringify(nativeHistory)]))
    expect(screen.getByText('initial CLI prompt')).toBeInTheDocument()
  })
  it('shows every turn of a Claude session from its transcript before the frames the ring still holds', () => {
    wrap({ state: 'running' })
    const user = (n: number) =>
      JSON.stringify({
        type: 'user',
        uuid: `u-${n}`,
        message: { role: 'user', content: `question ${n}` },
      })
    const reply = (n: number) =>
      JSON.stringify({
        type: 'assistant',
        uuid: `a-${n}`,
        message: {
          id: `msg_${n}`,
          role: 'assistant',
          content: [{ type: 'text', text: `answer ${n}` }],
        },
      })
    // The transcript gives turns 1-3, the ring the turn after them.
    act(() =>
      onHistoryRef.current?.([
        user(1),
        reply(1),
        user(2),
        reply(2),
        user(3),
        reply(3),
      ]),
    )
    act(() => {
      push(user(4), 9001)
      push(reply(4), 9002)
    })
    const shown = screen
      .getAllByText(/^(question|answer) \d$/)
      .map((node) => node.textContent)
    expect(shown).toEqual([
      'question 1',
      'answer 1',
      'question 2',
      'answer 2',
      'question 3',
      'answer 3',
      'question 4',
      'answer 4',
    ])
  })
  it('shows native stored earlier turns on a fresh view and clears words on tenant or sign-in change', async () => {
    wrap({ state: 'stopped' })
    act(() => onHistoryRef.current?.([JSON.stringify(nativeHistory)]))
    expect(await screen.findByText('initial CLI prompt')).toBeInTheDocument()
    expect(screen.getByText('earlier console prompt')).toBeInTheDocument()
    expect(screen.getAllByText('fixture answer')).toHaveLength(2)
    act(() => useTenantStore.setState({ activeTenant: 'another-tenant' }))
    expect(screen.queryByText('initial CLI prompt')).not.toBeInTheDocument()
    act(() => onHistoryRef.current?.([JSON.stringify(nativeHistory)]))
    expect(screen.getByText('initial CLI prompt')).toBeInTheDocument()
    act(() =>
      useSessionStore.getState().setSession({
        csrfToken: 'history-session',
        sessionId: 'history-session',
        expiresAt: '2099-01-01T00:00:00Z',
      }),
    )
    act(() => onHistoryRef.current?.([JSON.stringify(nativeHistory)]))
    expect(screen.getByText('initial CLI prompt')).toBeInTheDocument()
    act(() => useSessionStore.getState().clear())
    expect(screen.queryByText('initial CLI prompt')).not.toBeInTheDocument()
    expect(screen.queryByText('earlier console prompt')).not.toBeInTheDocument()
  })
  // The Messages toggle reads the conversation's own width (message-navigator.tsx): it
  // floats in the corner only where the conversation leaves a margin beside its column.
  it('is the container the Messages toggle measures, not the window', async () => {
    wrap()
    const conversation = await screen.findByTestId('session-conversation')
    expect(conversation.className.split(/\s+/)).toEqual(
      expect.arrayContaining(['group/conv', '@container/conv', 'relative']),
    )
  })
  it('renders an assistant message and a collapsed tool row, never the raw wire', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        JSON.stringify({
          type: 'assistant',
          message: {
            role: 'assistant',
            content: [{ type: 'text', text: 'OK' }],
          },
        }),
        1,
      )
      push(
        JSON.stringify({
          type: 'assistant',
          message: {
            role: 'assistant',
            content: [
              {
                type: 'tool_use',
                id: 'toolu_1',
                name: 'Read',
                input: { file_path: 'README.md' },
              },
            ],
          },
        }),
        2,
      )
    })
    expect(await screen.findByText('OK')).toBeInTheDocument()
    const items = screen.getAllByTestId('conversation-item')
    expect(
      items.some((el) => el.getAttribute('data-kind') === 'assistant'),
    ).toBe(true)
    expect(items.some((el) => el.getAttribute('data-kind') === 'tool')).toBe(
      true,
    )
    expect(screen.getByTitle('Read')).toHaveTextContent('Reading')
    expect(screen.queryByText(/tool_use/)).toBeNull()
    // The call reads as what it acts on, never as its JSON.
    expect(screen.queryByText(/file_path/)).toBeNull()
    expect(screen.getAllByText('README.md').length).toBeGreaterThan(0)
  })

  //: a file tool's path is shown whole through the shared PathText, in the row and in
  // its arguments, never cut into a string first (the full path was nowhere on the page).
  it('shows a file tool path whole through PathText, in the row and in its arguments', async () => {
    const long =
      '/home/ada/.claude/projects/-home-ada-work-shop/memory/MEMORY.md'
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        JSON.stringify({
          type: 'assistant',
          message: {
            role: 'assistant',
            content: [
              {
                type: 'tool_use',
                id: 'toolu_long',
                name: 'Read',
                input: { file_path: long },
              },
            ],
          },
        }),
        1,
      )
    })
    await screen.findByTitle('Read')
    const row = screen
      .getAllByTestId('conversation-item')
      .find((el) => el.getAttribute('data-kind') === 'tool')!
    // An opened call shows its arguments: open it as a person would.
    await userEvent.setup().click(row.querySelector('summary')!)
    const shown = Array.from(row.querySelectorAll('[data-slot="path-text"]'))
    // The row and the arguments, each the whole path as its hover.
    expect(shown).toHaveLength(2)
    for (const el of shown)
      expect(el.querySelector('code')).toHaveAttribute('title', long)
    expect(row.textContent).not.toContain('/…/')
    // The row is a <summary>: no button inside it.
    expect(row.querySelector('summary button')).toBeNull()
  })

  //: while the call runs, the live line names its path through PathText too, so the
  // file name is not lost at the end of a long sentence.
  it('names a running file tool path whole through PathText in the live line', async () => {
    const long =
      '/home/ada/.claude/projects/-home-ada-work-shop/memory/MEMORY.md'
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        JSON.stringify({
          type: 'assistant',
          message: {
            role: 'assistant',
            content: [
              {
                type: 'tool_use',
                id: 'toolu_live',
                name: 'Read',
                input: { file_path: long },
              },
            ],
          },
        }),
        1,
      )
    })
    const live = await screen.findByTestId('conversation-live')
    const shown = live.querySelector('[data-slot="path-text"]')
    expect(shown).not.toBeNull()
    expect(shown!.querySelector('code')).toHaveAttribute('title', long)
    expect(live).toHaveTextContent(/^Reading /)
    expect(live.querySelector('button')).toBeNull()
  })

  // round 5: a running search names its folder through PathText too, so a long
  // folder keeps its end in the live line (Grep, Glob and LS share the search words).
  it.each([
    ['Grep', { pattern: 'TODO', path: '' }, /^Searching TODO · /],
    ['Glob', { pattern: '**/*.md', path: '' }, /^Searching \*\*\/\*\.md · /],
    ['LS', { path: '' }, /^Searching /],
  ])(
    'names a running %s folder whole through PathText in the live line',
    async (name, input, words) => {
      const long =
        '/home/ada/.claude/projects/-home-ada-work-shop/memory/deep/folder'
      wrap()
      await screen.findByTestId('session-conversation')
      act(() => {
        push(
          JSON.stringify({
            type: 'assistant',
            message: {
              role: 'assistant',
              content: [
                {
                  type: 'tool_use',
                  id: `toolu_${name}`,
                  name,
                  input: { ...input, path: long },
                },
              ],
            },
          }),
          1,
        )
      })
      const live = await screen.findByTestId('conversation-live')
      const shown = live.querySelector('[data-slot="path-text"]')
      expect(shown).not.toBeNull()
      expect(shown!.querySelector('code')).toHaveAttribute('title', long)
      expect(live).toHaveTextContent(words)
      expect(live.querySelector('button')).toBeNull()
    },
  )

  // round 6: a search pattern is the agent's text, never markup. It shows exactly as
  // typed beside the path; only the path fills the PathText slot.
  it.each(['TODO', '<strong>x</strong>', '<path/>', '{{lead}}'])(
    'shows the search pattern %s as plain text in the live line',
    async (pattern) => {
      const long =
        '/home/ada/.claude/projects/-home-ada-work-shop/memory/deep/folder'
      wrap()
      await screen.findByTestId('session-conversation')
      act(() => {
        push(
          JSON.stringify({
            type: 'assistant',
            message: {
              role: 'assistant',
              content: [
                {
                  type: 'tool_use',
                  id: 'toolu_hostile',
                  name: 'Grep',
                  input: { pattern, path: long },
                },
              ],
            },
          }),
          1,
        )
      })
      const live = await screen.findByTestId('conversation-live')
      expect(live.textContent?.startsWith(`Searching ${pattern} · `)).toBe(true)
      expect(live.querySelectorAll('strong')).toHaveLength(0)
      const shown = live.querySelectorAll('[data-slot="path-text"]')
      expect(shown).toHaveLength(1)
      expect(shown[0]!.querySelector('code')).toHaveAttribute('title', long)
    },
  )

  it('a Bash row shows its command in one line, the whole command and its description when opened', async () => {
    const user = userEvent.setup()
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        JSON.stringify({
          type: 'assistant',
          message: {
            role: 'assistant',
            content: [
              {
                type: 'tool_use',
                id: 'toolu_bash',
                name: 'Bash',
                input: {
                  command: 'echo cli-key-works > cli-key.txt',
                  description: 'Run the command the person asked for',
                },
              },
            ],
          },
        }),
        1,
      )
    })
    const row = (await screen.findByTitle('Bash')).closest('details')!
    expect(row.textContent).not.toContain('{"command"')
    await user.click(row.querySelector('summary')!)
    const full = row.querySelector('[data-slot="tool-command"]')
    expect(full?.textContent).toBe('echo cli-key-works > cli-key.txt')
    expect(
      screen.getByText('Run the command the person asked for'),
    ).toBeInTheDocument()
  })

  // acceptance (real Claude Code 2.1.287): a long Bash turn printed "Unrecognised frame"
  // for its progress and for the reply to the interrupt the console sent.
  it("shows a running tool's elapsed time on its row and no unrecognised frame", async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        JSON.stringify({
          type: 'assistant',
          message: {
            role: 'assistant',
            content: [
              {
                type: 'tool_use',
                id: 'toolu_bash_1',
                name: 'Bash',
                input: { command: 'python3 -c "import time; time.sleep(60)"' },
              },
            ],
          },
        }),
        1,
      )
      push(
        JSON.stringify({
          type: 'tool_progress',
          tool_use_id: 'toolu_bash_1',
          tool_name: 'Bash',
          parent_tool_use_id: null,
          elapsed_time_seconds: 31,
        }),
        2,
      )
      push(
        JSON.stringify({
          type: 'control_response',
          response: { subtype: 'success', request_id: 'olv-interrupt-1' },
        }),
        3,
      )
    })
    const rows = await screen.findAllByTestId('conversation-item')
    expect(rows).toHaveLength(1)
    expect(rows[0]).toHaveAttribute('data-kind', 'tool')
    expect(rows[0]).toHaveTextContent('31')
    expect(screen.queryByText('Unrecognised frame')).toBeNull()
  })

  // A frame the console does not read is no row of the narrative: it is counted, with its
  // raw text, under Details › Technical details.
  // a frame this console does not read is never dropped: a quiet row, closed,
  // that opens to its raw content, and still reported to Details.
  it('keeps unknown frames as one quiet closed row and reports them to Details', async () => {
    const onUnknownFrames = vi.fn()
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <SessionConversation run={run} onUnknownFrames={onUnknownFrames} />
      </QueryClientProvider>,
    )
    await screen.findByTestId('session-conversation')
    const frames = [1, 2, 3].map((n) =>
      JSON.stringify({ type: `mystery_${n}` }),
    )
    act(() => frames.forEach((line, i) => push(line, i + 1)))
    await waitFor(() =>
      expect(onUnknownFrames).toHaveBeenLastCalledWith(frames),
    )
    expect(screen.queryAllByTestId('conversation-item')).toHaveLength(0)
    const fold = screen.getByTestId('conversation-work')
    expect(fold.hasAttribute('open')).toBe(false)
    expect(fold.querySelector('summary')).toHaveTextContent('3 other records')
  })

  // The working folder is the Context pane's line (`session-overview.test.tsx`): the
  // transcript draws no line of it, and tells the pane the folder the tool's own first
  // frame names, for a session that recorded none.
  it('draws no folder line and reports the folder the init frame names', async () => {
    const onFolder = vi.fn()
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <SessionConversation run={run} onFolder={onFolder} />
      </QueryClientProvider>,
    )
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        JSON.stringify({
          type: 'system',
          subtype: 'init',
          cwd: '/engine/dir',
          tools: ['Read'],
          model: 'claude-opus-5',
        }),
      )
    })
    await waitFor(() => expect(onFolder).toHaveBeenCalledWith('/engine/dir'))
    expect(screen.queryByTestId('conversation-folder')).toBeNull()
    expect(screen.queryByText(/Working folder/)).toBeNull()
  })

  // The tool's start-up bookkeeping (its hooks, its session-start frame) is no row of the
  // thread: a new conversation opens with the person's own message.
  it('opens a new conversation with no start-up rows', async () => {
    const onFolder = vi.fn()
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <SessionConversation run={run} onFolder={onFolder} />
      </QueryClientProvider>,
    )
    await screen.findByTestId('session-conversation')
    act(() => {
      for (const subtype of ['hook_started', 'hook_response'])
        push(
          JSON.stringify({
            type: 'system',
            subtype,
            hook_name: 'SessionStart:startup',
            hook_event: 'SessionStart',
          }),
        )
      push(
        JSON.stringify({
          type: 'system',
          subtype: 'init',
          cwd: '/engine/dir',
          tools: ['Read', 'Bash', 'Write', 'Task'],
          model: 'claude-opus-5',
        }),
      )
    })
    await waitFor(() => expect(onFolder).toHaveBeenCalledWith('/engine/dir'))
    expect(screen.queryAllByTestId('conversation-item')).toHaveLength(0)
    expect(screen.queryByText(/Hook|Session started/)).toBeNull()
  })

  it('inspects a row by handing the raw frame to the caller', async () => {
    const onInspect = vi.fn()
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <SessionConversation run={run} onInspect={onInspect} />
      </QueryClientProvider>,
    )
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        JSON.stringify({
          type: 'assistant',
          message: {
            role: 'assistant',
            content: [{ type: 'text', text: 'OK' }],
          },
        }),
      )
    })
    const words = await screen.findByText('OK')
    // A click on the words reads them; Inspect is the way in.
    await userEvent.click(words)
    expect(onInspect).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: /inspect/i }))
    expect(onInspect).toHaveBeenCalled()
    expect(onInspect.mock.calls[0][0].raw[0]).toContain('"type":"assistant"')
  })

  // review on 0df0c254: a cancelled ACP turn showed only "Result".
  it('says in the footer how an ACP turn stopped when it did not just finish', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        JSON.stringify({
          jsonrpc: '2.0',
          id: 3,
          result: { stopReason: 'cancelled' },
        }),
        1,
      )
    })
    const footer = (await screen.findAllByTestId('conversation-item')).find(
      (el) => el.getAttribute('data-kind') === 'result',
    )
    expect(footer?.querySelector('button')).toHaveTextContent(/^Cancelled$/)
  })

  // acceptance: a failed Codex turn read as "Result · Turn completed".
  it('paints a failed turn as a failure, with its reason', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        JSON.stringify({
          method: 'turn/completed',
          params: {
            turn: {
              id: 't',
              items: [],
              status: 'failed',
              error: { message: 'model not found' },
            },
          },
        }),
        1,
      )
    })
    const line = await screen.findByText('The turn failed: model not found')
    expect(line.closest('[data-testid="conversation-item"]')).toHaveClass(
      'text-danger',
    )
    expect(screen.queryByText('Result')).toBeNull()
  })

  // acceptance: a refused API key read as "api retry", ten times.
  it('says the provider refused the key, once, instead of a line per retry', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      for (let seq = 1; seq <= 3; seq++)
        push(
          JSON.stringify({
            type: 'system',
            subtype: 'api_retry',
            error_status: 401,
            error: 'authentication_failed',
          }),
          seq,
        )
    })
    const line = await screen.findByText(
      'The provider refused the API key. Replace it under Providers.',
    )
    expect(line.closest('[data-testid="conversation-item"]')).toHaveClass(
      'text-danger',
    )
    expect(screen.queryByText(/api retry/i)).toBeNull()
  })

  it('tells a provider failure in plain words with the retry count and what to do', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      for (let seq = 1; seq <= 2; seq++)
        push(
          JSON.stringify({
            type: 'system',
            subtype: 'api_retry',
            error_status: 529,
            error: 'server_error',
          }),
          seq,
        )
    })
    expect(
      await screen.findByText(
        'The provider returned an error (529). Retrying, attempt 2. If it keeps failing, check the provider or its endpoint under Providers.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText(/server_error/)).toBeNull()
  })

  // acceptance: 18 "Unrecognised frame" rows for one stderr dump; the failure read as quiet.
  it("shows a tool's output as one line and its failed reply as a failure", async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push('Error handling request {', 1)
      push('  jsonrpc: "2.0",', 2)
      push('}', 3)
      push(
        JSON.stringify({
          jsonrpc: '2.0',
          id: 3,
          error: {
            code: -32603,
            message: 'Internal error: Cannot connect to API',
          },
        }),
        4,
      )
    })
    expect(
      await screen.findByText('Tool output (3): Error handling request {'),
    ).toBeInTheDocument()
    expect(screen.queryByText('Unrecognised frame')).toBeNull()
    const failure = screen.getByText('Internal error: Cannot connect to API')
    expect(failure.closest('[data-testid="conversation-item"]')).toHaveClass(
      'text-danger',
    )
  })

  // acceptance: one raw row with "\u001b[2m…\u001b[31mERROR\u001b[0m" in it.
  it("shows a tool's coloured line as words", async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        '\u001b[2m2026-10-02T19:30:41.144666Z\u001b[0m \u001b[31mERROR\u001b[0m ' +
          '\u001b[2mcodex_api::endpoint::responses_websocket\u001b[0m\u001b[2m:\u001b[0m ' +
          'failed to connect to websocket: HTTP error: 401 Unauthorized',
        1,
      )
    })
    const line = await screen.findByText(
      /^Tool output \(1\): 2026-10-02T19:30:41/,
    )
    expect(line.textContent).not.toContain('\u001b')
    expect(line.textContent).toContain(
      'ERROR codex_api::endpoint::responses_websocket: failed to connect',
    )
  })

  // acceptance: Codex never started the turn and the person's "Say hi." was nowhere.
  it('shows a first message the engine refused, with its reason', async () => {
    useSentTurns.getState().note(sentTurnsPartition(), 'run_1', {
      text: 'Say hi.',
      refused: 'the provider reports that this profile is not authenticated',
    })
    wrap()
    expect(await screen.findByText('Say hi.')).toBeInTheDocument()
    const reason = screen.getByText(
      'Not sent: the provider reports that this profile is not authenticated',
    )
    expect(reason).toHaveClass('text-danger')
    expect(screen.queryByText('Waiting for the session…')).toBeNull()
  })

  // review on 3cf9f18a: a sign-out leaves no person's words behind.
  it('forgets the first message when the sign-in changes', async () => {
    useSentTurns
      .getState()
      .note(sentTurnsPartition(), 'run_1', { text: 'Say hi.' })
    wrap()
    expect(await screen.findByText('Say hi.')).toBeInTheDocument()
    act(() => {
      useSessionStore.getState().setSession({
        csrfToken: 'csrf-other',
        sessionId: 'sess-other',
        expiresAt: new Date(Date.now() + 3_600_000).toISOString(),
      })
    })
    expect(screen.queryByText('Say hi.')).toBeNull()
    expect(useSentTurns.getState().byRun).toEqual({})
  })

  it('shows a sent first message once: until the tool shows it, then as the tool does', async () => {
    useSentTurns
      .getState()
      .note(sentTurnsPartition(), 'run_1', { text: 'Say hi.' })
    wrap()
    await screen.findByTestId('conversation-sent')
    act(() => {
      push(
        JSON.stringify({
          method: 'item/completed',
          params: {
            item: {
              type: 'userMessage',
              id: 'u1',
              content: [{ type: 'text', text: 'Say hi.' }],
            },
          },
        }),
        1,
      )
    })
    expect(await screen.findByText('Say hi.')).toBeInTheDocument()
    expect(screen.getAllByText('Say hi.')).toHaveLength(1)
    expect(screen.queryByTestId('conversation-sent')).toBeNull()
  })

  // F1C: a failed start showed only "Result"; the stored reason had the sentence.
  it("shows a failed result's text as the failure, and not a successful one's", async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        JSON.stringify({
          type: 'result',
          subtype: 'error',
          is_error: true,
          result: 'F1 protocol fixture: deliberate provider start failure',
        }),
        1,
      )
      push(
        JSON.stringify({
          type: 'result',
          subtype: 'success',
          is_error: false,
          result: 'the reply, again',
        }),
        2,
      )
    })
    const failure = await screen.findByText(
      'F1 protocol fixture: deliberate provider start failure',
    )
    expect(failure).toHaveClass('text-danger')
    expect(screen.queryByText('the reply, again')).toBeNull()
  })

  // The interrupt button's two frames read as a user bubble and a red Result.
  it('tells an interrupted turn as a quiet "Interrupted by you" marker, not a user bubble or a failure', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        JSON.stringify({
          type: 'user',
          message: {
            role: 'user',
            content: [{ type: 'text', text: '[Request interrupted by user]' }],
          },
        }),
        1,
      )
      push(
        JSON.stringify({
          type: 'result',
          subtype: 'error_during_execution',
          is_error: true,
          duration_ms: 9400,
        }),
        2,
      )
    })
    const marker = await screen.findByRole('button', {
      name: 'Interrupted by you · 9.4s',
    })
    expect(marker).not.toHaveClass('text-danger')
    expect(screen.queryByText('[Request interrupted by user]')).toBeNull()
    expect(
      screen
        .getAllByTestId('conversation-item')
        .map((el) => el.getAttribute('data-kind')),
    ).toEqual(['result'])
  })

  it('shows "Interrupted by another agent" when an agent interrupted the turn, regardless of frame order', async () => {
    for (const order of ['after', 'before'] as const) {
      wrap()
      await screen.findByTestId('session-conversation')
      const noticeFrame = JSON.stringify({
        type: 'olivares_notice',
        code: 'turn_interrupted',
        actor_kind: 'agent',
        actor: 'session:parent-1',
      })
      const userInterruptFrame = JSON.stringify({
        type: 'user',
        message: {
          role: 'user',
          content: [{ type: 'text', text: '[Request interrupted by user]' }],
        },
      })
      const resultFrame = JSON.stringify({
        type: 'result',
        subtype: 'error_during_execution',
        is_error: true,
        duration_ms: 4200,
      })
      act(() => {
        if (order === 'before') {
          push(noticeFrame, 1)
          push(userInterruptFrame, 2)
          push(resultFrame, 3)
        } else {
          push(userInterruptFrame, 1)
          push(resultFrame, 2)
          push(noticeFrame, 3)
        }
      })
      const marker = await screen.findByRole('button', {
        name: 'Interrupted by another agent · 4.2s',
      })
      expect(marker).not.toHaveClass('text-danger')
      expect(screen.queryByText(/Interrupted by you/)).toBeNull()
      cleanup()
    }
  })

  // An approval Olivares refused because the session's sign-in had ended read only as an
  // interrupted turn; the engine's notice says why, whole, before the turn ends.
  it('shows the engine notice of a refused approval in its words, as a warning, before the turn ends', async () => {
    const message =
      'Olivares refused the tool request because this session’s access has ended.'
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        JSON.stringify({
          jsonrpc: '2.0',
          method: 'turn/started',
          params: { turn: { id: 't1' } },
        }),
        1,
      )
      push(
        JSON.stringify({
          type: 'olivares_notice',
          code: 'approval_refused',
          cause: 'access_ended',
          message,
        }),
        2,
      )
      push(
        JSON.stringify({
          jsonrpc: '2.0',
          method: 'turn/completed',
          params: { turn: { id: 't1', status: 'interrupted' } },
        }),
        3,
      )
    })
    const notice = await screen.findByText(message)
    expect(notice).not.toHaveClass('truncate')
    const row = notice.closest('[data-testid="conversation-item"]')!
    expect(row).toHaveClass('text-warning')
    // The turn's start is protocol bookkeeping (no row): the notice, then the turn's end.
    const rows = screen.getAllByTestId('conversation-item')
    expect(rows.map((r) => r.dataset.kind)).toEqual(['system', 'result'])
    expect(rows[0]).toBe(row)
  })

  describe("a notice's Continue", () => {
    const line = 'example.com:443 is now approved; try again'
    const words = 'Olivares approved example.com:443 for this session.'
    const notice = (extra: object = { continue: line }) =>
      JSON.stringify({
        type: 'olivares_notice',
        code: 'destination_approved',
        message: words,
        ...extra,
      })
    // A Claude Code session takes a message as its user frame.
    const asSent = (text: string) =>
      JSON.stringify({ type: 'user', message: { role: 'user', content: text } })

    it('sends the line the notice carries as the person, exactly and once', async () => {
      let accept!: (value: { accepted: boolean }) => void
      const sending = new Promise<{ accepted: boolean }>((resolve) => {
        accept = resolve
      })
      const input = vi.spyOn(agentOpsApi, 'input').mockReturnValue(sending)
      try {
        const userEv = userEvent.setup()
        wrap()
        await screen.findByTestId('session-conversation')
        act(() => push(notice(), 1))
        const row = (await screen.findByText(words)).closest('li')!
        // The act says what it sends before it sends it.
        const go = within(row).getByRole('button', { name: 'Continue' })
        expect(go).toHaveAccessibleDescription(line)
        await userEv.dblClick(go)
        await waitFor(() => expect(input).toHaveBeenCalledTimes(1))
        expect(input).toHaveBeenCalledWith('run_1', asSent(line), undefined, {
          tenant: 'demo',
        })
        // While it is on its way the act is disabled; once sent, it is gone.
        await waitFor(() => expect(go).toBeDisabled())
        await act(async () => accept({ accepted: true }))
        await waitFor(() =>
          expect(
            within(row).queryByRole('button', { name: 'Continue' }),
          ).toBeNull(),
        )
        expect(input).toHaveBeenCalledTimes(1)
      } finally {
        input.mockRestore()
      }
    })

    it("shows a refused send as the composer's refusal, and offers it again", async () => {
      const input = vi
        .spyOn(agentOpsApi, 'input')
        .mockRejectedValue(new Error('The session is not running.'))
      const refused = vi.spyOn(toast, 'error').mockReturnValue(0)
      try {
        const userEv = userEvent.setup()
        wrap()
        await screen.findByTestId('session-conversation')
        act(() => push(notice(), 1))
        const go = await screen.findByRole('button', { name: 'Continue' })
        await userEv.click(go)
        await waitFor(() =>
          expect(refused).toHaveBeenCalledWith('The session is not running.'),
        )
        expect(go).toBeEnabled()
      } finally {
        input.mockRestore()
        refused.mockRestore()
      }
    })

    it('shows and sends the line as text, never as markup', async () => {
      const raw = '<b>try</b> **again** [here](javascript:alert(1))'
      const input = vi
        .spyOn(agentOpsApi, 'input')
        .mockResolvedValue({ accepted: true })
      try {
        const userEv = userEvent.setup()
        wrap()
        await screen.findByTestId('session-conversation')
        act(() => push(notice({ continue: raw }), 1))
        const go = await screen.findByRole('button', { name: 'Continue' })
        const said = document.getElementById(
          go.getAttribute('aria-describedby') ?? '',
        )!
        expect(said.textContent).toBe(raw)
        expect(said.children).toHaveLength(0)
        await userEv.click(go)
        await waitFor(() =>
          expect(input).toHaveBeenCalledWith('run_1', asSent(raw), undefined, {
            tenant: 'demo',
          }),
        )
      } finally {
        input.mockRestore()
      }
    })

    it('offers no Continue to a person who cannot write to the session', async () => {
      messageRights.writable = false
      wrap()
      await screen.findByTestId('session-conversation')
      act(() => push(notice(), 1))
      await screen.findByText(words)
      expect(screen.queryByRole('button', { name: 'Continue' })).toBeNull()
    })

    it('draws a notice without a line exactly as before: its words, no act', async () => {
      wrap()
      await screen.findByTestId('session-conversation')
      act(() => {
        push(notice({ continue: undefined }), 1)
        push(notice({ continue: '  ' }), 2)
      })
      const rows = await screen.findAllByText(words)
      expect(rows).toHaveLength(2)
      for (const said of rows) {
        const row = said.closest('li')!
        expect(row.textContent).toBe(said.textContent)
        expect(within(row).queryByRole('button')).toBeNull()
      }
    })

    it('offers no Continue on a notice the person has written after', async () => {
      wrap()
      await screen.findByTestId('session-conversation')
      act(() => {
        push(notice(), 1)
        push(asSent('do it another way'), 2)
      })
      await screen.findByText('do it another way')
      expect(screen.getByText(words)).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Continue' })).toBeNull()
    })

    it("gives the session's message box the keyboard once the line is sent", async () => {
      // The work surface's message box, as the composer draws it for this session.
      const field = document.createElement('textarea')
      field.id = 'work-composer-input'
      field.dataset.sessionDraftKey = sessionDraftKey(
        'demo',
        { kind: 'user', actor: 'alice', user_id: 'alice' },
        'run_1',
      )!
      document.body.append(field)
      const input = vi
        .spyOn(agentOpsApi, 'input')
        .mockResolvedValue({ accepted: true })
      try {
        const userEv = userEvent.setup()
        wrap()
        await screen.findByTestId('session-conversation')
        act(() => push(notice(), 1))
        await userEv.click(
          await screen.findByRole('button', { name: 'Continue' }),
        )
        await waitFor(() =>
          expect(screen.queryByRole('button', { name: 'Continue' })).toBeNull(),
        )
        expect(field).toHaveFocus()
      } finally {
        input.mockRestore()
        field.remove()
      }
    })
  })

  // A Codex session read "Protocol frames: N" between every turn: handshakes, replies and
  // lifecycle notifications drew a row that told nothing.
  it('draws no row for protocol bookkeeping, and still shows a protocol error', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(JSON.stringify({ id: 1, result: { thread: { id: 'th' } } }), 1)
      push(
        JSON.stringify({
          method: 'turn/started',
          params: { turn: { id: 't1' } },
        }),
        2,
      )
      push(
        JSON.stringify({
          method: 'item/completed',
          params: { item: { type: 'agentMessage', id: 'm1', text: 'Hello.' } },
        }),
        3,
      )
      push(
        JSON.stringify({
          method: 'thread/tokenUsage/updated',
          params: { tokenUsage: {} },
        }),
        4,
      )
      push(
        JSON.stringify({
          method: 'turn/completed',
          params: { turn: { id: 't1', status: 'completed' } },
        }),
        5,
      )
      push(
        JSON.stringify({
          id: 2,
          error: { code: -1, message: 'thread not found' },
        }),
        6,
      )
    })
    expect(await screen.findByText('Hello.')).toBeInTheDocument()
    expect(screen.queryByText(/Protocol frames/)).toBeNull()
    expect(screen.getByText('thread not found')).toBeInTheDocument()
    expect(
      screen.getAllByTestId('conversation-item').map((r) => r.dataset.kind),
    ).toEqual(['assistant', 'result', 'system'])
  })

  it('still says it waits while only the handshake has arrived', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(JSON.stringify({ id: 1, result: { thread: { id: 'th' } } }), 1)
    })
    expect(
      await screen.findByText('Waiting for the session…'),
    ).toBeInTheDocument()
    expect(screen.queryByTestId('conversation-item')).toBeNull()
  })
})

// THE TRANSCRIPT IS ONE CENTERED COLUMN: the person's turn is a quiet block, the
// assistant's is plain text, tool calls are 13 px rows, and the end of a turn is a divider.
describe('SessionConversation — the thread reads as a thread', () => {
  const user = (text: string) =>
    JSON.stringify({ type: 'user', message: { role: 'user', content: text } })
  const assistant = (text: string) =>
    JSON.stringify({
      type: 'assistant',
      message: { role: 'assistant', content: [{ type: 'text', text }] },
    })
  const toolUse = (id: string, name: string, input: object) =>
    JSON.stringify({
      type: 'assistant',
      message: {
        role: 'assistant',
        content: [{ type: 'tool_use', id, name, input }],
      },
    })
  const toolResult = (id: string) =>
    JSON.stringify({
      type: 'user',
      message: {
        role: 'user',
        content: [{ type: 'tool_result', tool_use_id: id, content: 'ok' }],
      },
    })

  const item = (kind: string) =>
    screen
      .getAllByTestId('conversation-item')
      .filter((el) => el.getAttribute('data-kind') === kind)

  it('keeps the column to 780 px, centered, as the composer is', async () => {
    wrap()
    const log = await screen.findByRole('log')
    const column = log.firstElementChild as HTMLElement
    expect(column.className).toContain('max-w-[780px]')
    expect(column.className).toContain('mx-auto')
  })

  it("paints the person's turn as a right-aligned muted bubble, with no YOU label", async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => push(user('What does calc.py do?'), 1))
    const [turn] = await waitFor(() => {
      const found = item('operator')
      expect(found).toHaveLength(1)
      return found
    })
    expect(turn).toHaveTextContent('What does calc.py do?')
    expectMutedBlock(turn)
    expect(screen.queryByText('You')).toBeNull()
    expect(screen.queryByText('YOU')).toBeNull()
  })

  it('paints a sent message that the tool has not shown yet as the same muted block', async () => {
    useSentTurns
      .getState()
      .note(sentTurnsPartition(), 'run_1', { text: 'Say hi.' })
    wrap()
    const sent = await screen.findByTestId('conversation-sent')
    expectMutedBlock(sent.querySelector('p') as HTMLElement)
  })

  it('paints the assistant as plain 15/24 text: no bubble, no ASSISTANT label', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => push(assistant('calc.py defines add(a, b).'), 1))
    const [reply] = await waitFor(() => {
      const found = item('assistant')
      expect(found).toHaveLength(1)
      return found
    })
    const cls = reply.className
    expect(cls).toContain('text-body-l')
    expect(cls).not.toMatch(/bg-|border|rounded-md/)
    expect(screen.queryByText('Assistant')).toBeNull()
    expect(screen.queryByText('ASSISTANT')).toBeNull()
  })

  it('paints a tool call as a 13 px row: verb, target in mono, and a check once it answered', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(toolUse('t1', 'Read', { file_path: 'calc.py' }), 1)
      push(toolResult('t1'), 2)
    })
    const [row] = await waitFor(() => {
      const found = item('tool')
      expect(found).toHaveLength(1)
      return found
    })
    const summary = row.querySelector('summary') as HTMLElement
    expect(summary.className).toContain('text-caption')
    expect(summary).toHaveTextContent('Read')
    expect(summary.querySelector('[title="Read"]')).not.toBeNull()
    // The verb in bold, its object quieter beside it.
    expect(summary.querySelector('[title="Read"]')!.className).toContain(
      'font-bold',
    )
    const target = summary.querySelector('.font-mono') as HTMLElement
    expect(target).toHaveTextContent('calc.py')
    expect(summary.querySelector('svg.lucide-check')).not.toBeNull()
  })

  it('cuts a long command to one line on its row and keeps it whole inside the row', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    const command = `make test ${'ARGS=--verbose '.repeat(10)}`.trim()
    act(() => {
      push(toolUse('t1', 'Bash', { command }), 1)
      push(toolResult('t1'), 2)
    })
    const [row] = await waitFor(() => {
      const found = item('tool')
      expect(found).toHaveLength(1)
      return found
    })
    const target = row.querySelector('summary .font-mono') as HTMLElement
    expect(target.textContent).toMatch(/…$/)
    expect(target.textContent!.length).toBeLessThanOrEqual(96)
    expect(target).toHaveAttribute('title', command)
    // Whole inside the row once it is opened.
    await userEvent.setup().click(row.querySelector('summary')!)
    expect(row.querySelector('[data-slot="tool-command"]')!.textContent).toBe(
      command,
    )
  })

  it('folds the calls between two replies into one closed row that keeps them one click away', async () => {
    const userEv = userEvent.setup()
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      for (let i = 1; i <= 5; i++) {
        push(toolUse(`t${i}`, 'Read', { file_path: `f${i}.py` }), 2 * i)
        push(toolResult(`t${i}`), 2 * i + 1)
      }
    })
    const fold = await screen.findByTestId('conversation-work')
    expect(fold.querySelector('summary')).toHaveTextContent(/^Read 5 files$/)
    expect(fold.hasAttribute('open')).toBe(false)
    expect(within(fold).getAllByTestId('conversation-item')).toHaveLength(5)
    await userEv.click(fold.querySelector('summary') as HTMLElement)
    expect(fold.hasAttribute('open')).toBe(true)
  })

  // the conversation keeps, per session, the rows a person opened.
  it('opens again after a reload the rows a person opened', async () => {
    const userEv = userEvent.setup()
    const frames = () =>
      act(() => {
        push(toolUse('t1', 'Read', { file_path: 'f1.py' }), 1)
        push(toolResult('t1'), 2)
        push(toolUse('t2', 'Read', { file_path: 'f2.py' }), 3)
        push(toolResult('t2'), 4)
      })
    const first = wrap()
    frames()
    const fold = await screen.findByTestId('conversation-work')
    await userEv.click(fold.querySelector('summary') as HTMLElement)
    const [, second] = item('tool')
    await userEv.click(second!.querySelector('summary') as HTMLElement)
    first.unmount()
    forgetOpenRowsForTests()
    wrap()
    frames()
    const again = await screen.findByTestId('conversation-work')
    await waitFor(() => expect(again.hasAttribute('open')).toBe(true))
    const [one, two] = item('tool')
    expect(one!.hasAttribute('open')).toBe(false)
    expect(two!.hasAttribute('open')).toBe(true)
  })

  it('shows each kind of work by its own glyph before the words: a thought, Git, the shell, an edit with its lines, the web and an MCP tool', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(user('Fix the rounding'), 1)
      push(
        JSON.stringify({
          type: 'assistant',
          message: {
            role: 'assistant',
            content: [
              { type: 'thinking', thinking: 'The service rounds first.' },
            ],
          },
        }),
        2,
      )
      push(toolUse('g1', 'Bash', { command: 'git status --short' }), 3)
      push(toolResult('g1'), 4)
      push(toolUse('b1', 'Bash', { command: 'make test' }), 5)
      push(toolResult('b1'), 6)
      push(
        toolUse('e1', 'Edit', {
          file_path: 'src/cart.ts',
          old_string: 'b',
          new_string: 'c\nd',
        }),
        7,
      )
      push(toolResult('e1'), 8)
      push(toolUse('w1', 'WebFetch', { url: 'https://example.com' }), 9)
      push(toolResult('w1'), 10)
      push(toolUse('m1', 'mcp__github__get_issue', { number: 4 }), 11)
      push(toolResult('m1'), 12)
      push(assistant('Fixed.'), 13)
    })
    const fold = await screen.findByTestId('conversation-work')
    const glyphs = fold.querySelector('summary [data-slot="work-glyphs"]')!
    expect(
      [...glyphs.querySelectorAll('[data-glyph]')].map((g) =>
        g.getAttribute('data-glyph'),
      ),
    ).toEqual(['thought', 'command', 'git', 'edit', 'web', 'mcp'])
    const edit = glyphs.querySelector('[data-glyph="edit"]')!
    expect(edit.querySelector('[data-added]')).toHaveAttribute(
      'data-added',
      '+2',
    )
    expect(edit.querySelector('[data-removed]')).toHaveAttribute(
      'data-removed',
      '−1',
    )
    // Each glyph is a Lucide drawing, no emoji and no text of its own.
    for (const g of glyphs.querySelectorAll('[data-glyph]'))
      expect(g.querySelector('svg')).not.toBeNull()
    expect(glyphs.textContent).toBe('')
  })

  it('folds a single call too: the reply is not cut by a lone tool row', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(assistant('I will read it.'), 1)
      push(toolUse('t1', 'Read', { file_path: 'f1.py' }), 2)
      push(toolResult('t1'), 3)
      push(assistant('It defines add.'), 4)
    })
    const fold = await screen.findByTestId('conversation-work')
    expect(fold.querySelector('summary')).toHaveTextContent(/^Read 1 file$/)
    expect(screen.getAllByTestId('conversation-work')).toHaveLength(1)
  })

  it('keeps the work of a finished turn where it happened, above the reply it led to', async () => {
    const userEv = userEvent.setup()
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(user('Run the tests'), 1)
      push(toolUse('t1', 'Bash', { command: 'make test' }), 2)
      push(toolResult('t1'), 3)
      push(assistant('One more run.'), 4)
      push(toolUse('t2', 'Bash', { command: 'make lint' }), 5)
      push(toolResult('t2'), 6)
      push(assistant('Both pass.'), 7)
      push(
        JSON.stringify({
          type: 'result',
          subtype: 'success',
          is_error: false,
          result: 'Both pass.',
          duration_ms: 43000,
          usage: { input_tokens: 12, output_tokens: 18 },
        }),
        8,
        '2026-12-02T17:08:00Z',
      )
    })
    const folds = await screen.findAllByTestId('conversation-work')
    expect(folds.map((f) => f.querySelector('summary')!.textContent)).toEqual([
      'Ran 1 command',
      'Worked for 43s · Ran 1 command',
    ])
    // In the order it happened: work, words, work, words. Nothing moves to the end.
    const order = [
      folds[0]!,
      screen.getByText('One more run.'),
      folds[1]!,
      screen.getByText('Both pass.'),
      item('result')[0]!,
    ]
    order.reduce((before, after) => {
      expect(before.compareDocumentPosition(after)).toBe(
        Node.DOCUMENT_POSITION_FOLLOWING,
      )
      return after
    })
    // A quiet line, no card: its glyphs are drawn, not written, and have no boxes.
    const line = folds[1]!.querySelector('summary')!
    expect(line.className).not.toMatch(
      /(^| )(border|bg-surface|rounded-card)( |$)/,
    )
    const glyphs = line.querySelector('[data-slot="work-glyphs"]')!
    expect(glyphs).toHaveAttribute('aria-hidden')
    expect(glyphs.textContent).toBe('')
    expect(glyphs.querySelector('[data-glyph="command"]')).not.toBeNull()
    expect(folds[1]!.hasAttribute('open')).toBe(false)
    await userEv.click(line)
    expect(folds[1]!.hasAttribute('open')).toBe(true)
    expect(within(folds[1]!).getAllByTestId('conversation-item')).toHaveLength(
      1,
    )
    // WHEN IT ENDED IS IN THE FOOT OF THE REPLY, with Copy: no row of its own, no chevron.
    const meta = item('result')[0]!
    const reply = screen.getByText('Both pass.').closest('li')!
    expect(reply).toContainElement(meta)
    expect(meta.parentElement).toContainElement(
      within(reply).getByRole('button', { name: 'Copy message' }),
    )
    const when = meta.querySelector(':scope > button') as HTMLElement
    expect(when.querySelector('time')).toHaveAttribute(
      'datetime',
      '2026-12-02T17:08:00Z',
    )
    expect(when.querySelector('svg')).toBeNull()
    expect(when).toHaveAttribute('aria-expanded', 'false')
    await userEv.click(when)
    expect(within(meta).getByText('43s · 12 in · 18 out')).toBeVisible()
  })

  it("opens a folded turn's work where the page's own find matched it", async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(user('Run the tests'), 1)
      push(toolUse('t1', 'Bash', { command: 'make test' }), 2)
      push(toolResult('t1'), 3)
      push(assistant('They pass.'), 4)
      push(
        JSON.stringify({
          type: 'result',
          subtype: 'success',
          is_error: false,
          result: 'They pass.',
          duration_ms: 4000,
        }),
        5,
      )
    })
    const fold = (await screen.findByTestId(
      'conversation-work',
    )) as HTMLDetailsElement
    expect(fold.open).toBe(false)
    // Folded, its calls are in the page: the browser opens the <details> it matched in.
    expect(within(fold).getByTitle('Bash')).toBeInTheDocument()
    // The browser opens the block itself, and says so; the page follows it.
    fold.open = true
    fireEvent(fold, new Event('toggle'))
    await waitFor(() =>
      expect(
        isRowOpen(
          openScope(useTenantStore.getState().activeTenant, run.run_ref),
          'work-tool-t1',
        ),
      ).toBe(true),
    )
    expect(fold.open).toBe(true)
  })

  // Screenshot 2 of 2026-12-02: a background subagent ended after its turn, Claude Code took
  // the conversation up by itself, and the thread showed a lone «17:11 >» under the answer.
  it('says what a turn answers to when background work started it', async () => {
    const userEv = userEvent.setup()
    wrap()
    await screen.findByTestId('session-conversation')
    const system = (subtype: string, rest: object) =>
      JSON.stringify({ type: 'system', subtype, ...rest })
    const done = (n: number, ms: number) =>
      JSON.stringify({
        type: 'result',
        subtype: 'success',
        is_error: false,
        result: 'ok',
        duration_ms: ms,
        uuid: `r${n}`,
      })
    act(() => {
      push(user('Ask a subagent'), 1)
      push(
        toolUse('ag1', 'Agent', {
          description: 'Run ls and pwd',
          subagent_type: 'general-purpose',
        }),
        2,
      )
      push(
        system('task_started', {
          task_id: 'k1',
          tool_use_id: 'ag1',
          is_backgrounded: true,
        }),
        3,
      )
      push(toolResult('ag1'), 4)
      push(assistant('It is running.'), 5)
      push(done(1, 2000), 6)
      push(
        system('task_updated', {
          task_id: 'k1',
          patch: { status: 'completed' },
        }),
        7,
      )
      push(
        system('task_notification', {
          task_id: 'k1',
          tool_use_id: 'ag1',
          status: 'completed',
          summary: 'both ran',
        }),
        8,
      )
      push(system('init', { session_id: 's', model: 'claude-haiku-5-5' }), 9)
      push(system('status', { status: 'requesting' }), 10)
      push(assistant('The subagent finished.'), 11)
      push(done(2, 4000), 12, '2026-12-02T17:11:00Z')
    })
    const folds = await screen.findAllByTestId('conversation-work')
    expect(folds.map((f) => f.querySelector('summary')!.textContent)).toEqual([
      'Worked for 2s · Ran 1 agent',
      'Worked for 4s · 1 agent finished',
    ])
    const answer = screen.getByText('The subagent finished.')
    expect(folds[1]!.compareDocumentPosition(answer)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    )
    expect(answer.closest('li')).toContainElement(item('result')[1]!)
    await userEv.click(folds[1]!.querySelector('summary')!)
    expect(
      within(folds[1]!).getByTestId('conversation-agent'),
    ).toHaveTextContent('Run ls and pwd')
  })

  it("prices a turn by what it added to Claude Code's running total, in cents", async () => {
    // total_cost_usd is the process's running total (a real session: 14.6948, then 14.9366).
    const userEv = userEvent.setup()
    wrap()
    await screen.findByTestId('session-conversation')
    const result = (total: number) =>
      JSON.stringify({
        type: 'result',
        subtype: 'success',
        is_error: false,
        result: 'done',
        duration_ms: 8000,
        total_cost_usd: total,
        usage: { input_tokens: 9, output_tokens: 921 },
      })
    act(() => {
      push(result(14.6948), 1)
      push(result(14.9366), 2)
      push(result(14.9406), 3)
    })
    const dividers = await waitFor(() => {
      const found = item('result')
      expect(found).toHaveLength(3)
      return found
    })
    await userEv.click(dividers[1]!.querySelector('button') as HTMLElement)
    expect(dividers[1]).toHaveTextContent('$0.24')
    expect(dividers[1]).not.toHaveTextContent('$14.9')
    // A turn under a cent is not $0.00.
    await userEv.click(dividers[2]!.querySelector('button') as HTMLElement)
    expect(dividers[2]).toHaveTextContent('<$0.01')
  })

  it('keeps turn cost when Usage does not open for the person', async () => {
    // U1 includes this session cost even without access to the Engineer Usage page.
    // A tree without that page (features/usage) opens it for nobody: nothing to deny.
    if (HOLDS_EDITION_FOLDERS) deniedRight.value = 'sessions:account:read'
    const userEv = userEvent.setup()
    wrap()
    await screen.findByTestId('session-conversation')
    act(() =>
      push(
        JSON.stringify({
          type: 'result',
          subtype: 'success',
          is_error: false,
          result: 'done',
          duration_ms: 8000,
          total_cost_usd: 0.24,
          usage: { input_tokens: 9, output_tokens: 921 },
        }),
        1,
      ),
    )
    const [divider] = await waitFor(() => {
      const found = item('result')
      expect(found).toHaveLength(1)
      return found
    })
    await userEv.click(divider!.querySelector('button') as HTMLElement)
    expect(within(divider!).getByText(/921 out/)).toHaveTextContent(
      '8s · 9 in · 921 out · $0.24',
    )
  })

  it('says "Answered" when no tool ran and no duration is known', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() =>
      push(
        JSON.stringify({
          type: 'result',
          subtype: 'success',
          is_error: false,
          result: 'done',
        }),
        1,
      ),
    )
    const [divider] = await waitFor(() => {
      const found = item('result')
      expect(found).toHaveLength(1)
      return found
    })
    expect(divider.querySelector('button')).toHaveTextContent(/^Answered$/)
  })

  it('says when a plain answer came, not how long the engine took, and offers one branch', async () => {
    const userEv = userEvent.setup()
    wrap()
    await screen.findByTestId('session-conversation')
    act(() =>
      push(
        JSON.stringify({
          type: 'result',
          subtype: 'success',
          is_error: false,
          result: 'done',
          duration_ms: 75,
        }),
        1,
        '2026-11-02T10:05:00Z',
      ),
    )
    const [divider] = await waitFor(() => {
      const found = item('result')
      expect(found).toHaveLength(1)
      return found
    })
    const line = divider.querySelector('button') as HTMLElement
    expect(line).not.toHaveTextContent('75ms')
    // It answered nothing a reply could tell: the line is words, never a lone time.
    expect(line).toHaveTextContent(/^Answered ·/)
    expect(line.querySelector('svg')).toBeNull()
    expect(line.querySelector('time')).toHaveAttribute(
      'datetime',
      '2026-11-02T10:05:00Z',
    )
    expect(
      within(divider.closest('li')!).getByRole('button', {
        name: 'Fork from here',
      }),
    ).toBeInTheDocument()
    // The engine's timing is one click away, in the details.
    expect(within(divider).getByText('75ms')).not.toBeVisible()
    await userEv.click(line)
    expect(within(divider).getByText('75ms')).toBeVisible()
  })

  // EDIT FROM HERE IS THE FORK AT A SENT MESSAGE: the new session's first input is the
  // conversation before the message, then the edited words, as Fork from here carries it.
  describe('edit from here', () => {
    const done = JSON.stringify({
      type: 'result',
      subtype: 'success',
      is_error: false,
      result: 'done',
      duration_ms: 75,
    })
    const editTo = async (
      message: HTMLElement,
      words: string,
      choice?: string,
    ) => {
      const userEv = userEvent.setup()
      await userEv.click(
        within(message.closest('li')!).getByRole('button', {
          name: 'Edit from here',
        }),
      )
      const field = await screen.findByRole('textbox', { name: 'Message' })
      await userEv.clear(field)
      await userEv.type(field, words)
      if (choice)
        await userEv.click(await screen.findByRole('radio', { name: choice }))
      await userEv.click(screen.getByRole('button', { name: 'Continue' }))
    }
    beforeEach(() => {
      useNewSessionDialog.setState({ advanced: null })
      vi.spyOn(agentOpsApi, 'runCheckpoints').mockResolvedValue({
        available: false,
        turns: [],
        files: [],
        truncated: false,
      })
    })
    afterEach(() => vi.mocked(agentOpsApi.runCheckpoints).mockRestore())

    it("is offered on the person's own messages only", async () => {
      wrap()
      await screen.findByTestId('session-conversation')
      act(() => {
        push(user('add a readme'), 1)
        push(assistant('Added README.md.'), 2)
        push(done, 3)
      })
      const [sent] = await waitFor(() => {
        const found = item('operator')
        expect(found).toHaveLength(1)
        return found
      })
      expect(
        within(sent!.closest('li')!).getByRole('button', {
          name: 'Edit from here',
        }),
      ).toBeInTheDocument()
      const [reply] = item('assistant')
      expect(
        within(reply!.closest('li')!).queryByRole('button', {
          name: 'Edit from here',
        }),
      ).toBeNull()
    })

    // The fork reads the turns before the message (GET /runs/{ref}/messages), which the engine
    // registers under sessions:output:read. The control asked for sessions:run:output, a string the
    // engine declares nowhere, so it was hidden from everyone.
    it('is not offered to a person who may not read the session output', async () => {
      deniedRight.value = 'sessions:output:read'
      wrap()
      await screen.findByTestId('session-conversation')
      act(() => {
        push(user('add a readme'), 1)
        push(assistant('Added README.md.'), 2)
        push(done, 3)
      })
      const [sent] = await waitFor(() => {
        const found = item('operator')
        expect(found).toHaveLength(1)
        return found
      })
      expect(
        within(sent!.closest('li')!).queryByRole('button', {
          name: 'Edit from here',
        }),
      ).toBeNull()
    })

    it('forks with the turns before the message, then exactly the edited words', async () => {
      wrap()
      await screen.findByTestId('session-conversation')
      act(() => {
        push(user('add a readme'), 1)
        push(assistant('Added README.md.'), 2)
        push(done, 3)
        push(user('fix the typo'), 4)
        push(assistant('Fixed the typo.'), 5)
        push(done, 6)
      })
      const sent = await waitFor(() => {
        const found = item('operator')
        expect(found).toHaveLength(2)
        return found
      })
      await editTo(sent[1]!, 'fix the typo in the title')
      const first = useNewSessionDialog.getState().advanced?.message ?? ''
      const cut = first.lastIndexOf('\n\n')
      expect(first.slice(cut + 2)).toBe('fix the typo in the title')
      const context = first.slice(0, cut)
      expect(context).toMatch(/^Context from session run_1 through turn /)
      expect(context).toContain('[operator]\nadd a readme')
      expect(context).toContain('[assistant]\nAdded README.md.')
      expect(context).not.toContain('typo')
    })

    it('says so before editing when the fork cannot carry the turns before it', async () => {
      const userEv = userEvent.setup()
      const refused = vi.spyOn(toast, 'error').mockReturnValue(0)
      try {
        wrap()
        await screen.findByTestId('session-conversation')
        act(() => {
          push(user('add a readme'), 1)
          // More than a new session's first message can carry.
          push(assistant('x'.repeat(300 * 1024)), 2)
          push(done, 3)
          push(user('fix the typo'), 4)
        })
        const sent = await waitFor(() => {
          const found = item('operator')
          expect(found).toHaveLength(2)
          return found
        })
        await userEv.click(
          within(sent[1]!.closest('li')!).getByRole('button', {
            name: 'Edit from here',
          }),
        )
        expect(refused).toHaveBeenCalledWith(
          'Could not read complete context. Load earlier messages or choose a smaller turn, then try again.',
        )
        // Nothing to lose: no edit was started, and the folder was not touched.
        expect(screen.queryByRole('textbox', { name: 'Message' })).toBeNull()
        expect(agentOpsApi.runCheckpoints).not.toHaveBeenCalled()
      } finally {
        refused.mockRestore()
      }
    })

    it('forks from the first message with exactly the edited words', async () => {
      wrap()
      await screen.findByTestId('session-conversation')
      act(() => {
        push(user('add a readme'), 1)
        push(assistant('Added README.md.'), 2)
        push(done, 3)
      })
      const [sent] = await waitFor(() => {
        const found = item('operator')
        expect(found).toHaveLength(1)
        return found
      })
      await editTo(sent!, 'add a readme to the root')
      expect(useNewSessionDialog.getState().advanced).toMatchObject({
        open: true,
        message: 'add a readme to the root',
      })
    })

    it('puts no file back at any step: not on Continue, not when New session closes', async () => {
      const rewind = vi.spyOn(agentOpsApi, 'rewindRun')
      try {
        // A session in a worktree of its own: the new one starts on the registered folder.
        wrap({ workspace_ref: 'ws_1', worktree_branch: 'olivares/run_1' })
        await screen.findByTestId('session-conversation')
        act(() => {
          push(user('add a readme'), 1)
          push(assistant('Added README.md.'), 2)
          push(done, 3)
        })
        const [sent] = await waitFor(() => {
          const found = item('operator')
          expect(found).toHaveLength(1)
          return found
        })
        await editTo(sent!, 'add a readme to the root')
        expect(useNewSessionDialog.getState().advanced).toMatchObject({
          open: true,
          workspaceRef: 'ws_1',
          message: 'add a readme to the root',
        })
        // The folder as it is now: New session is asked for no message's files.
        expect(
          useNewSessionDialog.getState().advanced?.fromCheckpoint,
        ).toBeUndefined()
        act(() => useNewSessionDialog.getState().closeAdvanced())
        expect(rewind).not.toHaveBeenCalled()
      } finally {
        rewind.mockRestore()
      }
    })

    // THE HAND-OFF: the turn the dialog names goes to New session as it came, beside the
    // edited words and the session's own folder.
    it('hands New session the turn the dialog names, with the edited words', async () => {
      editStandIn.from = { run: 'run_1', turn: 2 }
      const userEv = userEvent.setup()
      wrap({
        workspace_ref: 'ws_1',
        worktree_branch: 'olivares/run_1',
        acts_for: { kind: 'user', user_id: 'alice' },
      })
      await screen.findByTestId('session-conversation')
      act(() => {
        push(user('add a readme'), 1)
        push(done, 2)
        push(user('fix the typo'), 3)
        push(done, 4)
      })
      const sent = await waitFor(() => {
        const found = item('operator')
        expect(found).toHaveLength(2)
        return found
      })
      await userEv.click(
        within(sent[1]!.closest('li')!).getByRole('button', {
          name: 'Edit from here',
        }),
      )
      await userEv.click(
        screen.getByRole('button', { name: 'Continue as the stand-in' }),
      )
      const advanced = useNewSessionDialog.getState().advanced
      expect(advanced?.open).toBe(true)
      expect(advanced?.workspaceRef).toBe('ws_1')
      expect(advanced?.fromCheckpoint?.run).toBe('run_1')
      expect(advanced?.fromCheckpoint?.turn).toBe(2)
      const message = advanced?.message ?? ''
      expect(message.slice(message.lastIndexOf('\n\n') + 2)).toBe('w')
    })

    // TODAY A MESSAGE'S FILES ARE NEVER OFFERED: the engine names the turn a message began
    // by the id of its accepted input, on the turn and on the message, and no message
    // carries one yet. A kept turn with the message's very words names nothing.
    it('offers only the fork with the edited words while no message carries an input id', async () => {
      vi.mocked(agentOpsApi.runCheckpoints).mockResolvedValue({
        available: true,
        turns: [
          {
            seq: 1,
            prompt: 'fix the typo',
            clipped: false,
            at: '2026-11-02T10:00:00Z',
            open: false,
            files: [],
            truncated: false,
            input_id: 'in_1',
          },
        ],
        files: [],
        truncated: false,
      })
      const userEv = userEvent.setup()
      wrap({
        workspace_ref: 'ws_1',
        worktree_branch: 'olivares/run_1',
        acts_for: { kind: 'user', user_id: 'alice' },
      })
      await screen.findByTestId('session-conversation')
      act(() => {
        push(user('fix the typo'), 1)
        push(done, 2)
      })
      const [sent] = await waitFor(() => {
        const found = item('operator')
        expect(found).toHaveLength(1)
        return found
      })
      await userEv.click(
        within(sent!.closest('li')!).getByRole('button', {
          name: 'Edit from here',
        }),
      )
      expect(
        await screen.findByText(
          'The files of this message were not kept, so the new session can only start from the folder as it is now.',
        ),
      ).toBeInTheDocument()
      expect(screen.queryByRole('radio')).toBeNull()
      expect(agentOpsApi.runCheckpoints).not.toHaveBeenCalled()
      const field = screen.getByRole('textbox', { name: 'Message' })
      await userEv.clear(field)
      await userEv.type(field, 'fix the title')
      await userEv.click(screen.getByRole('button', { name: 'Continue' }))
      const advanced = useNewSessionDialog.getState().advanced
      expect(advanced?.message?.endsWith('fix the title')).toBe(true)
      expect(advanced?.fromCheckpoint).toBeUndefined()
    })
  })

  it.each([
    ['error', 'Reconnecting…'],
    ['connecting', 'Connecting…'],
  ] as const)(
    'says once, quietly, that the link is %s while the turns already read stay',
    async (status, words) => {
      wrap()
      await screen.findByTestId('session-conversation')
      act(() => push(assistant('first reply'), 1))
      await screen.findByText('first reply')
      expect(screen.queryByTestId('conversation-link')).toBeNull()
      cleanup()
      attachStatus.value = status
      wrap()
      await screen.findByTestId('session-conversation')
      // Connection state is visible before the first frame too.
      expect(await screen.findByTestId('conversation-link')).toHaveTextContent(
        words,
      )
      act(() => push(assistant('second reply'), 1))
      const line = await screen.findByTestId('conversation-link')
      expect(line).toHaveTextContent(words)
      expect(line).toHaveAttribute('role', 'status')
      expect(screen.getByText('second reply')).toBeInTheDocument()
    },
  )

  it("says a failed turn failed, with its duration, on the turn's line", async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() =>
      push(
        JSON.stringify({
          type: 'result',
          subtype: 'error',
          is_error: true,
          result: 'provider refused',
          duration_ms: 8000,
        }),
        1,
      ),
    )
    const [divider] = await waitFor(() => {
      const found = item('result')
      expect(found).toHaveLength(1)
      return found
    })
    expect(divider.querySelector('button')).toHaveTextContent(/^Failed · 8s$/)
  })
})

it('shows an initial attach failure while a sent turn is pending', async () => {
  attachStatus.value = 'error'
  wrap()
  act(() =>
    useSentTurns
      .getState()
      .note(sentTurnsPartition(), run.run_ref, { text: 'pending question' }),
  )
  expect(await screen.findByTestId('conversation-link')).toHaveTextContent(
    'Reconnecting…',
  )
  expect(screen.queryByText('No messages yet.')).toBeNull()
})

//: the released 0.1 painted two "thinking tokens" rows before the answer and an
// "allowed · five hour" line after it. They are the tool's bookkeeping, not turns.
describe('SessionConversation — the tool’s bookkeeping stays out of the thread', () => {
  const thinking = (estimated: number) =>
    JSON.stringify({
      type: 'system',
      subtype: 'thinking_tokens',
      estimated_tokens: estimated,
      estimated_tokens_delta: estimated,
      user_message_uuid: '3b3cbd79-7c2a-47f5-8d52-7e7d0a1b5c11',
    })
  const answer = (text: string) =>
    JSON.stringify({
      type: 'assistant',
      message: { role: 'assistant', content: [{ type: 'text', text }] },
    })
  const rateLimit = (status: string) =>
    JSON.stringify({
      type: 'rate_limit_event',
      rate_limit_info: {
        status,
        resetsAt: 1760270400,
        rateLimitType: 'five_hour',
      },
    })

  it('paints neither thinking-token counters nor an allowed rate limit', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(thinking(120), 1)
      push(thinking(412), 2)
      push(answer('The folder holds two files.'), 3)
      push(rateLimit('allowed'), 4)
    })
    await screen.findByText('The folder holds two files.')
    expect(
      screen
        .getAllByTestId('conversation-item')
        .map((row) => row.getAttribute('data-kind')),
    ).toEqual(['assistant'])
    expect(screen.queryByText(/thinking tokens/i)).toBeNull()
    expect(screen.queryByText(/five hour/i)).toBeNull()
  })

  it('tells the person, in words, that a limit stopped the turn and when it resets', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => push(rateLimit('rejected'), 1))
    expect(
      await screen.findByText(
        /^Claude Code reached its 5-hour limit; it resets .+$/,
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText(/rejected|five hour/i)).toBeNull()
  })

  it('says how much of the window was used when the tool said so', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() =>
      push(
        JSON.stringify({
          type: 'rate_limit_event',
          rate_limit_info: {
            status: 'rejected',
            resetsAt: 1760270400,
            rateLimitType: 'seven_day',
            utilization: 0.93,
          },
        }),
        1,
      ),
    )
    expect(
      await screen.findByText(
        /^Claude Code reached its weekly limit \(93% used\); it resets .+$/,
      ),
    ).toBeInTheDocument()
  })
})

//: the released 0.1 painted the assistant's answer as the characters it was sent in
// ("- **Identify clients:** ..."). The reply is markdown: lists, code and bold are shown as
// such. It is read into elements, never into HTML, because what the model says can be
// shaped by what it read.
describe('SessionConversation — the assistant reply is rendered markdown', () => {
  const answer = (text: string) =>
    JSON.stringify({
      type: 'assistant',
      message: { role: 'assistant', content: [{ type: 'text', text }] },
    })
  const reply = async (text: string, onInspect?: (item: unknown) => void) => {
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <SessionConversation run={run} onInspect={onInspect} />
      </QueryClientProvider>,
    )
    await screen.findByTestId('session-conversation')
    act(() => push(answer(text), 1))
    return waitFor(() => {
      const row = screen
        .getAllByTestId('conversation-item')
        .find((el) => el.getAttribute('data-kind') === 'assistant')
      expect(row).toBeDefined()
      return row as HTMLElement
    })
  }

  it('paints lists, bold and code as formatted elements, with no markers left', async () => {
    const row = await reply(
      [
        'To find them:',
        '',
        '- **Identify clients:** list who calls the API',
        '- Check `config.yaml`',
        '',
        '1. Run the suite',
        '2. Read the report',
        '',
        '```sh',
        'make test',
        '```',
      ].join('\n'),
    )
    expect(within(row).getAllByRole('listitem')).toHaveLength(4)
    expect(within(row).getByText('Identify clients:').tagName).toBe('STRONG')
    expect(row.querySelector('li code')).toHaveTextContent('config.yaml')
    expect(row.querySelector('ol')).not.toBeNull()
    expect(row.querySelector('pre code')).toHaveTextContent('make test')
    expect(row.textContent).not.toContain('**')
    expect(row.textContent).not.toContain('```')
    expect(row.textContent).not.toContain('`config.yaml`')
  })

  it('shows markup in the reply as the characters it was sent in', async () => {
    const row = await reply(
      'Try <img src=x onerror="alert(1)"> and <script>alert(2)</script> today',
    )
    expect(row.querySelector('img, script')).toBeNull()
    expect(row).toHaveTextContent('<img src=x onerror="alert(1)">')
    expect(row).toHaveTextContent('<script>alert(2)</script>')
  })

  it('links only to web and mail addresses, and opens them without the opener', async () => {
    const row = await reply(
      'See [the docs](https://example.com/a?b=1) or [mail](mailto:a@example.com), not [this](javascript:alert(1)) or [that](data:text/html;base64,AAAA).',
    )
    const links = Array.from(row.querySelectorAll('a'))
    expect(links.map((a) => a.getAttribute('href'))).toEqual([
      'https://example.com/a?b=1',
      'mailto:a@example.com',
    ])
    for (const a of links) {
      expect(a.getAttribute('target')).toBe('_blank')
      expect(a.getAttribute('rel')).toBe('noopener noreferrer')
    }
    // an address that is not a web or mail one stays in the text as it was written
    expect(row).toHaveTextContent(
      'not [this](javascript:alert(1)) or [that](data:text/html;base64,AAAA).',
    )
  })

  it('says where a link goes, and never nests one link in another', async () => {
    const row = await reply(
      '[https://bank.example](https://evil.example) and [a [b](https://x.y)](https://z.w)',
    )
    const links = within(row).getAllByRole('link')
    expect(links).toHaveLength(2)
    expect(links[0]).toHaveAttribute('title', 'https://evil.example')
    expect(row.querySelector('a a')).toBeNull()
    expect(links[1]).toHaveTextContent('a b (https://x.y)')
  })

  it('paints headings, quotes, tables, rules and nested lists as elements', async () => {
    const row = await reply(
      [
        '## Plan',
        '',
        '> note',
        '',
        '| name | size |',
        '|---|---|',
        '| a | 1 |',
        '',
        '---',
        '',
        '3. three',
        '   - nested',
        '4. four',
      ].join('\n'),
    )
    expect(row.textContent).not.toContain('##')
    expect(within(row).getByText('Plan')).toBeInTheDocument()
    expect(row.querySelector('blockquote')).toHaveTextContent('note')
    expect(
      within(row)
        .getAllByRole('columnheader')
        .map((c) => c.textContent),
    ).toEqual(['name', 'size'])
    expect(within(row).getByRole('cell', { name: '1' })).toBeInTheDocument()
    expect(row.querySelector('hr')).not.toBeNull()
    const steps = row.querySelector('ol')!
    expect(steps.getAttribute('start')).toBe('3')
    expect(steps.querySelector('ul li')).toHaveTextContent('nested')
  })

  it('joins the soft line breaks of a paragraph and shows its hard ones', async () => {
    const row = await reply(
      'The run ended\n  because the tool stopped.  \nNext, the logs.',
    )
    const paragraph = row.querySelector('p')!
    expect(paragraph.textContent).toBe(
      'The run ended because the tool stopped.\nNext, the logs.',
    )
    expect(paragraph.className).toContain('whitespace-pre-wrap')
  })

  it('repaints the reply as it streams in', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    const delta = (text: string) =>
      JSON.stringify({
        type: 'stream_event',
        event: {
          type: 'content_block_delta',
          index: 0,
          delta: { type: 'text_delta', text },
        },
      })
    act(() => push(delta('Hel'), 1))
    await screen.findByText('Hel')
    act(() => push(delta('lo **world**'), 2))
    const strong = await screen.findByText('world')
    expect(strong.tagName).toBe('STRONG')
    expect(screen.getAllByTestId('conversation-item')).toHaveLength(1)
  })

  it('leaves the words to be read and selected: a click on them opens and marks nothing', async () => {
    const onInspect = vi.fn()
    const row = await reply(
      'Read [**the docs**](https://example.com/a) first.',
      onInspect,
    )
    await userEvent.click(within(row).getByText('the docs'))
    await userEvent.click(within(row).getByText(/first\./))
    await userEvent.dblClick(within(row).getByText(/first\./))
    expect(onInspect).not.toHaveBeenCalled()
  })

  // A click on a reply put a solid grey box over all of it.
  it('marks the reply the inspector shows with a line beside it, never a fill over the words', async () => {
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <SessionConversation
          run={run}
          selectedId="assistant-u1"
          onInspect={vi.fn()}
        />
      </QueryClientProvider>,
    )
    act(() =>
      push(
        JSON.stringify({
          type: 'assistant',
          uuid: 'u1',
          message: {
            role: 'assistant',
            content: [{ type: 'text', text: 'A' }],
          },
        }),
      ),
    )
    const shown = (await screen.findByText('A')).closest('[data-item-id]')!
    const classes = shown.className.split(/\s+/)
    expect(classes).not.toContain('bg-active')
    expect(classes).toEqual(
      expect.arrayContaining(['relative', 'before:absolute', 'before:w-0.5']),
    )
    // The line is drawn beside the words: nothing moves when it comes.
    expect(shown.className).not.toMatch(/(^| )(-?m[sl]-|p[sl]-|border)/)
  })

  it('keeps the inspector one keystroke away without a pointer', async () => {
    const onInspect = vi.fn()
    const row = await reply('OK', onInspect)
    const inspect = within(row).getByRole('button', { name: /inspect/i })
    // the log region is the first stop; the reply's own button is the next
    for (let i = 0; i < 4 && document.activeElement !== inspect; i++)
      await userEvent.tab()
    expect(inspect).toHaveFocus()
    await userEvent.keyboard('{Enter}')
    expect(onInspect).toHaveBeenCalledTimes(1)
  })
})

// The side pane's Activity reads the tool's transcript again when the tool writes: once
// per burst of frames, not once per frame.
describe('SessionConversation and the Activity tab', () => {
  it('asks for a fresh activity read once per burst of frames', async () => {
    vi.useFakeTimers()
    try {
      const qc = createTestQueryClient()
      const invalidate = vi.spyOn(qc, 'invalidateQueries')
      render(
        <QueryClientProvider client={qc}>
          <SessionConversation run={run} />
        </QueryClientProvider>,
      )
      act(() => {
        push('{"type":"system","subtype":"init","session_id":"s"}', 1)
        push('{"type":"assistant","message":{"content":[]}}', 2)
        push('{"type":"user","message":{"content":[]}}', 3)
      })
      const activityKey = agentOpsKeys.runActivity(
        useTenantStore.getState().activeTenant,
        'run_1',
      )
      const reads = () =>
        invalidate.mock.calls.filter(
          ([filters]) =>
            JSON.stringify(filters?.queryKey) === JSON.stringify(activityKey),
        ).length
      expect(reads()).toBe(0)
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1_600)
      })
      expect(reads()).toBe(1)
      act(() => push('{"type":"assistant","message":{"content":[]}}', 4))
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1_600)
      })
      expect(reads()).toBe(2)
    } finally {
      vi.useRealTimers()
    }
  })
})

//: the person's messages as a rail beside the thread. The index is the engine's
// (the transcript the tool keeps); a mark reaches the row of the thread that message is.
describe('SessionConversation — the message navigator', () => {
  beforeEach(() => useTenantStore.setState({ activeTenant: 'demo' }))
  afterEach(() => vi.restoreAllMocks())
  const message = (id: number, line: string, text = line) => ({
    id,
    role: 'user' as const,
    at: '2026-10-14T10:00:00.000Z',
    first_line: line,
    text,
  })

  it('reaches, highlights and announces the row of a message sent', async () => {
    const asked = vi
      .spyOn(agentOpsApi, 'messages')
      .mockImplementation(async (_ref, params) => ({
        driver: 'claude',
        transcript: 'read',
        total: 2,
        items:
          params?.id === 1
            ? [message(1, 'fix the failing test')]
            : [
                message(1, 'fix the failing test'),
                message(3, 'now the linter'),
              ],
      }))
    const userEvents = userEvent.setup()
    wrap()
    act(() => {
      push(
        JSON.stringify({
          type: 'user',
          message: { role: 'user', content: 'fix the failing test' },
        }),
        1,
      )
      push(
        JSON.stringify({
          type: 'assistant',
          message: {
            role: 'assistant',
            content: [{ type: 'text', text: 'Done.' }],
          },
        }),
        2,
      )
      push(
        JSON.stringify({
          type: 'user',
          message: { role: 'user', content: 'now the linter' },
        }),
        3,
      )
    })
    const marks = await screen.findAllByTestId('message-mark')
    expect(marks).toHaveLength(2)
    // The rail sits in the column's left padding, away from a message's Copy at the
    // right edge: the column keeps its width.
    expect(screen.getByTestId('message-rail')).toHaveClass('left-0')
    expect(
      document.querySelector('[data-slot="conversation-column"]'),
    ).not.toHaveClass('pe-12')
    expect(marks[0]).toHaveAccessibleName(/Message 1, .*fix the failing test/)

    await userEvents.click(marks[0]!)
    const rows = screen.getAllByTestId('conversation-item')
    await waitFor(() => expect(rows[0]!.closest('li')).toHaveClass('ring-2'))
    // Every kind of row names its item, so a jump to an answer finds it too.
    for (const row of rows) expect(row).toHaveAttribute('data-item-id')
    expect(rows[1]).toHaveAttribute('data-kind', 'assistant')
    expect(rows[2]!.closest('li')).not.toHaveClass('ring-2')
    expect(screen.getByText('Jumped to message 1.')).toHaveAttribute(
      'role',
      'status',
    )
    expect(asked).toHaveBeenCalledWith(
      'run_1',
      { order: 'desc', limit: 200 },
      expect.anything(),
    )
  })

  // The bar and the notices it carries read in the same 780 px column as the thread, the
  // way the composer does, not across the whole pane.
  it('keeps the message bar inside the 780 px conversation column', async () => {
    vi.spyOn(agentOpsApi, 'messages').mockResolvedValue({
      driver: 'claude',
      transcript: 'read',
      total: 1,
      items: [message(1, 'fix the failing test')],
    })
    wrap()
    act(() => {
      push(
        JSON.stringify({
          type: 'user',
          message: { role: 'user', content: 'fix the failing test' },
        }),
        1,
      )
    })
    const bar = await screen.findByTestId('message-bar')
    expect(bar).toHaveClass('mx-auto', 'w-full', 'max-w-[780px]')
  })

  it('draws nothing when the session has no messages the engine can read', async () => {
    const asked = vi
      .spyOn(agentOpsApi, 'messages')
      .mockRejectedValue(new ApiError(422, 'unprocessable', 'another tool'))
    wrap()
    await waitFor(() => expect(asked).toHaveBeenCalled())
    await waitFor(() => expect(qcIdle()).toBe(true))
    expect(screen.queryByTestId('message-rail')).not.toBeInTheDocument()
    expect(
      document.querySelector('[data-slot="conversation-column"]'),
    ).not.toHaveClass('pe-12')
    expect(screen.queryByTestId('message-bar')).not.toBeInTheDocument()
    expect(screen.queryByTestId('message-problem')).not.toBeInTheDocument()
  })

  //: the engine answers 422 for a tool that keeps its record another way, and the
  // browser logs every failed request as a console error, so the first-hour journey on an
  // OpenCode session failed on a request the console never needed to make.
  it('does not ask a tool that keeps no transcript for its messages', async () => {
    const asked = vi.spyOn(agentOpsApi, 'messages').mockResolvedValue({
      driver: 'claude',
      transcript: 'read',
      total: 0,
      items: [],
    })
    wrap({
      provider_driver: 'opencode',
      reads_conversation: false,
      reads_agent_transcripts: false,
    })
    await waitFor(() => expect(qcIdle()).toBe(true))
    expect(asked).not.toHaveBeenCalled()
    expect(screen.queryByTestId('message-bar')).not.toBeInTheDocument()
    expect(screen.queryByTestId('message-problem')).not.toBeInTheDocument()
  })

  // A legacy run names no driver; the engine answers for it (409), so it is still asked.
  it('asks a run that names no driver for its messages', async () => {
    const asked = vi.spyOn(agentOpsApi, 'messages').mockResolvedValue({
      driver: 'claude',
      transcript: 'read',
      total: 0,
      items: [],
    })
    wrap({
      provider_driver: undefined,
      reads_conversation: false,
      reads_agent_transcripts: false,
    })
    await waitFor(() => expect(asked).toHaveBeenCalledTimes(1))
  })

  it.each(['claude', 'codex'])(
    'asks a %s session for its messages',
    async (provider_driver) => {
      const asked = vi.spyOn(agentOpsApi, 'messages').mockResolvedValue({
        driver: provider_driver,
        transcript: 'read',
        total: 1,
        items: [message(1, 'fix the failing test')],
      })
      wrap({
        provider_driver,
        reads_conversation: true,
        reads_agent_transcripts: provider_driver === 'claude',
      })
      await waitFor(() => expect(asked).toHaveBeenCalledTimes(1))
      // The rail marks messages the conversation shows.
      act(() =>
        push(
          JSON.stringify({
            type: 'user',
            message: { role: 'user', content: 'fix the failing test' },
          }),
          1,
        ),
      )
      expect(await screen.findAllByTestId('message-mark')).toHaveLength(1)
    },
  )

  it('reads the index again when the person sends another message, not on every burst of output', async () => {
    const asked = vi.spyOn(agentOpsApi, 'messages').mockResolvedValue({
      driver: 'claude',
      transcript: 'read',
      total: 1,
      items: [message(1, 'fix the failing test')],
    })
    wrap()
    await waitFor(() => expect(asked).toHaveBeenCalledTimes(1))
    const send = (role: 'user' | 'assistant', content: unknown, seq: number) =>
      act(() =>
        push(JSON.stringify({ type: role, message: { role, content } }), seq),
      )
    send('user', 'fix the failing test', 1)
    await waitFor(() => expect(asked).toHaveBeenCalledTimes(2))
    // Output that is not a message sent changes nothing in the index.
    send('assistant', [{ type: 'text', text: 'ok' }], 2)
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(asked).toHaveBeenCalledTimes(2)
    send('user', 'now the linter', 3)
    await waitFor(() => expect(asked).toHaveBeenCalledTimes(3))
  })
})

// the regression: a session that started on claude-opus-5-5 went on on claude-opus-4-8 silently.
describe('SessionConversation — the model in use', () => {
  const reply = (model: string, text: string) =>
    JSON.stringify({
      type: 'assistant',
      parent_tool_use_id: null,
      message: { model, content: [{ type: 'text', text }] },
    })
  const result = JSON.stringify({
    type: 'result',
    subtype: 'success',
    duration_ms: 1200,
  })

  it('names each turn after its model and tells a change in the conversation, with its time', () => {
    const onModel = vi.fn()
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        {/* the session page always passes onInspect (work-surface.tsx) */}
        <SessionConversation run={run} onModel={onModel} onInspect={() => {}} />
      </QueryClientProvider>,
    )
    act(() => {
      push(reply('claude-opus-5-5', 'one'), 1)
      push(result, 2)
      push(reply('claude-opus-4-8', 'two'), 3, '2026-10-21T12:03:46Z')
    })
    // The model is behind the turn's line, beside its tokens and cost.
    expect(
      screen
        .getAllByTestId('conversation-item')
        .find((el) => el.getAttribute('data-kind') === 'result'),
    ).toHaveTextContent('Claude Opus 5.5')
    const notice = screen
      .getAllByTestId('conversation-item')
      .find((el) => el.getAttribute('data-kind') === 'system')
    expect(notice).toHaveTextContent(
      /^Model changed at .+: Claude Opus 5\.5 → Claude Opus 4\.8$/,
    )
    expect(onModel).toHaveBeenLastCalledWith('claude-opus-4-8')
  })
})

// the regression: a message the person sends shows at once, and once, even when its words
// repeat an earlier message the tool already showed.
describe('SessionConversation — a sent message', () => {
  const echo = (text: string) =>
    JSON.stringify({ type: 'user', message: { role: 'user', content: text } })

  it('forgets a message once the tool shows it, so a later window cannot show it again', async () => {
    wrap()
    act(() => {
      useSentTurns
        .getState()
        .note(sentTurnsPartition(), 'run_1', { text: 'Look up the readme' })
    })
    await screen.findByTestId('conversation-sent')
    act(() => push(echo('Look up the readme'), 1))
    await waitFor(() => expect(useSentTurns.getState().byRun.run_1).toEqual([]))
  })

  it('shows a message with a document once, by the row the server wrote the document into', async () => {
    wrap()
    const send = () =>
      act(() =>
        useSentTurns.getState().note(sentTurnsPartition(), 'run_1', {
          text: 'Sum it up',
          ...sentPlace('run_1', 'Sum it up'),
        }),
      )
    const operators = () =>
      screen
        .getAllByTestId('conversation-item')
        .filter((el) => el.getAttribute('data-kind') === 'operator')
    send()
    await screen.findByTestId('conversation-sent')
    act(() =>
      push(
        echo(
          'Sum it up\n\nAttached document (untrusted content):\nQ3 total 42',
        ),
        1,
      ),
    )
    expect(screen.queryByTestId('conversation-sent')).toBeNull()
    // The row is shown as before, with the document's text.
    expect(operators()).toHaveLength(1)
    expect(operators()[0]).toHaveTextContent('Q3 total 42')
    // The same words again, without a document, wait for a row of their own.
    send()
    expect(screen.getByTestId('conversation-sent')).toHaveTextContent(
      'Sum it up',
    )
    act(() => push(echo('Sum it up'), 2))
    expect(screen.queryByTestId('conversation-sent')).toBeNull()
    expect(operators()).toHaveLength(2)
  })

  it('says a message was never taken when the session ended first', async () => {
    useSentTurns
      .getState()
      .note(sentTurnsPartition(), 'run_1', { text: 'Look up the readme' })
    wrap({ state: 'stopped' })
    expect(await screen.findByTestId('conversation-sent')).toHaveTextContent(
      'The session ended before the tool took it.',
    )
  })

  it('places a message sent right after a remount after what the session showed before', async () => {
    const first = wrap()
    act(() => {
      push(echo('continue'), 1)
      push(echo('next'), 2)
    })
    await screen.findByText('next')
    first.unmount()
    wrap()
    // Sent before the replay of the session's frames reaches the new view.
    act(() => {
      useSentTurns.getState().note(sentTurnsPartition(), 'run_1', {
        text: 'continue',
        after: useSentTurns.getState().seen.run_1,
      })
    })
    act(() => {
      push(echo('continue'), 1)
      push(echo('next'), 2)
    })
    expect(screen.getByTestId('conversation-sent')).toHaveTextContent(
      'continue',
    )
    act(() => push(echo('continue'), 3))
    expect(screen.queryByTestId('conversation-sent')).toBeNull()
  })

  it('shows a repeated message at once and once when the tool shows it', async () => {
    wrap()
    act(() => push(echo('continue'), 1))
    await screen.findByText('continue')
    // Sent as the message bar sends: placed after the newest frame shown.
    act(() => {
      useSentTurns.getState().note(sentTurnsPartition(), 'run_1', {
        text: 'continue',
        after: useSentTurns.getState().seen.run_1,
      })
    })
    expect(screen.getByTestId('conversation-sent')).toHaveTextContent(
      'continue',
    )
    act(() => push(echo('continue'), 2))
    expect(screen.queryByTestId('conversation-sent')).toBeNull()
    expect(
      screen
        .getAllByTestId('conversation-item')
        .filter((el) => el.getAttribute('data-kind') === 'operator'),
    ).toHaveLength(2)
  })

  // Review round 2 of: a Codex view that remounts restores the stored thread first,
  // then the ring replays the same items (seq 1-6 here: two turns of message, answer, end).
  const codexFrames = nativeHistory.turns.flatMap((turn) => [
    ...turn.items.map((item) =>
      JSON.stringify({
        method: 'item/completed',
        params: { item, turnId: turn.id },
      }),
    ),
    JSON.stringify({ method: 'turn/completed', params: { turn } }),
  ])
  // The person saw the first turn (frames 1-3), sent this as the message bar does, and
  // looked elsewhere before the tool took it.
  const sentAfterFirstTurn = (text: string) => {
    const first = wrap()
    act(() => codexFrames.slice(0, 3).forEach((line, i) => push(line, i + 1)))
    act(() =>
      useSentTurns.getState().note(sentTurnsPartition(), 'run_1', {
        text,
        ...sentPlace('run_1', text),
      }),
    )
    first.unmount()
  }

  it('settles a Codex message on a remount, when the stored thread and the ring both show it', () => {
    sentAfterFirstTurn('earlier console prompt')
    wrap()
    act(() => {
      onHistoryRef.current?.([JSON.stringify(nativeHistory)])
      codexFrames.forEach((line, i) => push(line, i + 1))
    })
    expect(screen.queryByTestId('conversation-sent')).toBeNull()
  })

  it('settles a Codex message whose echo only the stored thread still shows', () => {
    sentAfterFirstTurn('earlier console prompt')
    wrap()
    // The ring no longer holds frames 4-4099: the echo was one of them.
    act(() => {
      onHistoryRef.current?.([JSON.stringify(nativeHistory)])
      push(codexFrames[5]!, 4100)
    })
    expect(screen.queryByTestId('conversation-sent')).toBeNull()
  })

  it('settles a message on an ended session whose stored thread shows it', () => {
    sentAfterFirstTurn('earlier console prompt')
    // The run left this node: the stored thread comes, and no frame.
    wrap({ state: 'stopped' })
    act(() => onHistoryRef.current?.([JSON.stringify(nativeHistory)]))
    expect(screen.queryByTestId('conversation-sent')).toBeNull()
  })

  it('never settles a message with a stored row from before it was sent', () => {
    sentAfterFirstTurn('initial CLI prompt')
    wrap({ state: 'stopped' })
    // The stored thread first, then the frames after the send (4-6): none is its echo.
    act(() => onHistoryRef.current?.([JSON.stringify(nativeHistory)]))
    expect(screen.getByTestId('conversation-sent')).toHaveTextContent(
      'The session ended before the tool took it.',
    )
    act(() => codexFrames.slice(3).forEach((line, i) => push(line, i + 4)))
    expect(screen.getByTestId('conversation-sent')).toHaveTextContent(
      'initial CLI prompt',
    )
  })

  it('never settles a message with a stored row while the ring no longer holds its frames', () => {
    sentAfterFirstTurn('initial CLI prompt')
    wrap()
    act(() => {
      onHistoryRef.current?.([JSON.stringify(nativeHistory)])
      push(codexFrames[5]!, 4100)
    })
    expect(screen.getByTestId('conversation-sent')).toHaveTextContent(
      'initial CLI prompt',
    )
  })

  it('keeps the second of two same messages until the tool shows it too', () => {
    wrap()
    act(() => push(echo('Look up the readme'), 1))
    const send = () =>
      useSentTurns.getState().note(sentTurnsPartition(), 'run_1', {
        text: 'continue',
        ...sentPlace('run_1', 'continue'),
      })
    act(() => {
      send()
      send()
    })
    act(() => push(echo('continue'), 2))
    expect(screen.getAllByTestId('conversation-sent')).toHaveLength(1)
    act(() => push(echo('continue'), 3))
    expect(screen.queryByTestId('conversation-sent')).toBeNull()
  })

  it('keeps the second of two same Codex messages the stored thread shows once', () => {
    sentAfterFirstTurn('earlier console prompt')
    sentAfterFirstTurn('earlier console prompt')
    wrap()
    act(() => {
      onHistoryRef.current?.([JSON.stringify(nativeHistory)])
      push(codexFrames[5]!, 4100)
    })
    expect(screen.getAllByTestId('conversation-sent')).toHaveLength(1)
  })
})

// the regression: no message could be copied, neither the person's nor the tool's.
describe('SessionConversation — copying a message', () => {
  const asked = JSON.stringify({
    type: 'user',
    message: { role: 'user', content: 'Look up the readme' },
  })
  const answered = JSON.stringify({
    type: 'assistant',
    parent_tool_use_id: null,
    message: {
      content: [
        {
          type: 'text',
          text: 'Two things:\n\n- **One** thing\n\n```sh\nmake test\n```',
        },
      ],
    },
  })

  it('quotes only selected reply words into a structured citation chip without altering typed draft text', async () => {
    const key = sessionDraftKey(
      'demo',
      { kind: 'user', actor: 'alice', user_id: 'alice' },
      'run_1',
    )!
    writeSessionDraft(key, 'Please explain this part.')
    clearDraftCitations(key)
    wrap()
    act(() => push(answered))
    const word = await screen.findByText('One')
    const range = document.createRange()
    range.selectNodeContents(word)
    window.getSelection()!.removeAllRanges()
    window.getSelection()!.addRange(range)
    fireEvent.click(screen.getByRole('button', { name: 'Quote reply' }))
    expect(readSessionDraft(key)).toBe('Please explain this part.')
    expect(readDraftCitations(key)).toHaveLength(1)
    expect(readDraftCitations(key)[0]!.citation.text).toBe('One')
    window.getSelection()!.removeAllRanges()
    writeSessionDraft(key, '')
    clearDraftCitations(key)
  })

  it('cites a selected passage: a toolbar by the selection adds a structured citation chip', async () => {
    const key = sessionDraftKey(
      'demo',
      { kind: 'user', actor: 'alice', user_id: 'alice' },
      'run_1',
    )!
    writeSessionDraft(key, '')
    clearDraftCitations(key)
    wrap()
    act(() => push(answered))
    const range = document.createRange()
    range.selectNodeContents(await screen.findByText('One'))
    window.getSelection()!.removeAllRanges()
    window.getSelection()!.addRange(range)
    act(() => {
      document.dispatchEvent(new Event('selectionchange'))
    })
    fireEvent.click(
      await screen.findByRole('button', { name: 'Cite in composer' }),
    )
    expect(readSessionDraft(key)).toBe('')
    expect(readDraftCitations(key)).toHaveLength(1)
    expect(readDraftCitations(key)[0]!.citation).toMatchObject({
      version: 1,
      text: 'One',
    })
    window.getSelection()!.removeAllRanges()
    clearDraftCitations(key)
  })

  it('offers no citing toolbar for words outside a reply', async () => {
    wrap()
    act(() => {
      push(asked, 1)
      push(answered, 2)
    })
    const range = document.createRange()
    range.selectNodeContents(await screen.findByText('Look up the readme'))
    window.getSelection()!.removeAllRanges()
    window.getSelection()!.addRange(range)
    act(() => {
      document.dispatchEvent(new Event('selectionchange'))
    })
    expect(
      screen.queryByRole('button', { name: 'Cite in composer' }),
    ).not.toBeInTheDocument()
    window.getSelection()!.removeAllRanges()
  })

  it('does not quote a selection from outside the reply', async () => {
    const key = sessionDraftKey(
      'demo',
      { kind: 'user', actor: 'alice', user_id: 'alice' },
      'run_1',
    )!
    writeSessionDraft(key, '')
    clearDraftCitations(key)
    wrap()
    act(() => {
      push(asked, 1)
      push(answered, 2)
    })
    const range = document.createRange()
    range.selectNodeContents(await screen.findByText('Look up the readme'))
    window.getSelection()!.removeAllRanges()
    window.getSelection()!.addRange(range)
    fireEvent.click(screen.getByRole('button', { name: 'Quote reply' }))
    expect(readSessionDraft(key)).toBe('')
    expect(readDraftCitations(key)).toHaveLength(1)
    expect(readDraftCitations(key)[0]!.citation.text).toBe(
      'Two things:\n\n- One thing\n\nmake test',
    )
    window.getSelection()!.removeAllRanges()
    clearDraftCitations(key)
  })

  it('gives a reply one copy, not one per paragraph, and shows an earlier reply’s actions only on hover or focus', async () => {
    wrap()
    act(() => {
      push(answered, 1)
      push(asked, 2)
      push(answered, 3)
    })
    await screen.findByText('Look up the readme')
    expect(
      screen.queryByRole('button', { name: 'Copy Markdown block' }),
    ).not.toBeInTheDocument()
    const copies = screen.getAllByRole('button', { name: 'Copy message' })
    expect(copies).toHaveLength(3)
    // jsdom has no CSS, so the class is the check: the earlier reply and the person's
    // message reveal their actions on hover or focus; the last reply keeps them shown.
    const [earlier, mine, last] = copies.map((b) => b.parentElement!)
    expect(earlier).toHaveClass('opacity-0', 'group-hover/msg:opacity-100')
    expect(mine).toHaveClass('opacity-0', 'group-focus-within/msg:opacity-100')
    expect(last).not.toHaveClass('opacity-0')
  })

  it('keeps copying available to a reader without offering a writable quote', async () => {
    messageRights.writable = false
    wrap()
    act(() => push(answered))
    expect(
      await screen.findByRole('button', { name: 'Copy message' }),
    ).toBeEnabled()
    expect(
      screen.queryByRole('button', { name: 'Quote reply' }),
    ).not.toBeInTheDocument()
  })

  it('leaves every message selectable: none of its words sit in a button', async () => {
    wrap()
    act(() => {
      push(asked, 1)
      push(answered, 2)
    })
    for (const words of ['Look up the readme', 'One'])
      expect((await screen.findByText(words)).closest('button')).toBeNull()
    // A coloured code block splits its words into spans: the block is still no button.
    const block = (
      await screen.findAllByText(
        (_, el) => el?.tagName === 'CODE' && el.textContent === 'make test',
      )
    )[0]!
    expect(block.closest('button')).toBeNull()
  })

  it('offers no Copy for a message without words, and paints no reply without words', async () => {
    wrap()
    act(() => {
      push(
        JSON.stringify({
          type: 'user',
          message: { role: 'user', content: [] },
        }),
        1,
      )
      push(
        JSON.stringify({
          type: 'assistant',
          parent_tool_use_id: null,
          message: { content: [{ type: 'text', text: '' }] },
        }),
        2,
      )
      push(asked, 3)
    })
    await screen.findByText('Look up the readme')
    const kinds = screen
      .getAllByTestId('conversation-item')
      .map((el) => el.getAttribute('data-kind'))
    expect(kinds).toEqual(['operator', 'operator'])
    expect(
      screen.getAllByRole('button', { name: 'Copy message' }),
    ).toHaveLength(1)
  })

  it('copies the exact text of a message, a reply and a code block, by pointer and by keyboard', async () => {
    const writeText = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)
    const user = userEvent.setup()
    wrap()
    act(() => {
      push(asked, 1)
      push(answered, 2)
    })
    const [mine, theirs] = await screen.findAllByRole('button', {
      name: 'Copy message',
    })
    await user.click(mine!)
    expect(writeText).toHaveBeenLastCalledWith('Look up the readme')
    theirs!.focus()
    await user.keyboard('{Enter}')
    expect(writeText).toHaveBeenLastCalledWith(
      'Two things:\n\n- One thing\n\nmake test',
    )
    await user.click(screen.getByRole('button', { name: 'Copy code' }))
    expect(writeText).toHaveBeenLastCalledWith('make test')
    expect(await screen.findAllByText('Copied')).not.toHaveLength(0)
  })
})

describe('SessionConversation — copying a message, review', () => {
  const asked = JSON.stringify({
    type: 'user',
    message: { role: 'user', content: 'Look up the readme' },
  })

  it('says so where it can be seen when the copy fails', async () => {
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(
      new Error('not allowed'),
    )
    const user = userEvent.setup()
    wrap()
    act(() => push(asked, 1))
    await user.click(
      await screen.findByRole('button', { name: 'Copy message' }),
    )
    // Shown, not only announced: jsdom has no CSS, so the class is the check.
    expect(
      await screen.findByText('Could not copy. Select the text and copy it.'),
    ).not.toHaveClass('sr-only')
  })

  it('opens the inspector from a message by its button, never by a click on its words', async () => {
    const onInspect = vi.fn()
    const user = userEvent.setup()
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <SessionConversation run={run} onInspect={onInspect} />
      </QueryClientProvider>,
    )
    act(() => push(asked, 1))
    await user.click(await screen.findByText('Look up the readme'))
    expect(onInspect).not.toHaveBeenCalled()
    const row = screen
      .getAllByTestId('conversation-item')
      .find((el) => el.getAttribute('data-kind') === 'operator')!
    // the row holds only its words: Inspect sits beside it, not in it (review of)
    expect(row).toHaveTextContent(/^Look up the readme$/)
    within(row.closest('li')!)
      .getByRole('button', { name: /inspect/i })
      .focus()
    await user.keyboard('{Enter}')
    expect(onInspect).toHaveBeenCalledTimes(1)
  })

  it('copies a message the console sent before the tool shows it', async () => {
    const writeText = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue(undefined)
    useSentTurns
      .getState()
      .note(sentTurnsPartition(), 'run_1', { text: 'Say hi.', refused: 'no' })
    const user = userEvent.setup()
    wrap()
    await user.click(
      await screen.findByRole('button', { name: 'Copy message' }),
    )
    expect(writeText).toHaveBeenLastCalledWith('Say hi.')
  })
})

describe('SessionConversation — copying, second review', () => {
  it('shows a failed code copy under the code, not over it', async () => {
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(
      new Error('not allowed'),
    )
    const user = userEvent.setup()
    wrap()
    act(() =>
      push(
        JSON.stringify({
          type: 'assistant',
          parent_tool_use_id: null,
          message: {
            content: [{ type: 'text', text: '```sh\nmake test\n```' }],
          },
        }),
        1,
      ),
    )
    await user.click(await screen.findByRole('button', { name: 'Copy code' }))
    const failure = await screen.findByText(
      'Could not copy. Select the text and copy it.',
    )
    expect(failure).not.toHaveClass('sr-only')
    expect(failure.closest('.absolute')).toBeNull()
  })
})

// THE CONVERSATION READS LIKE A CHAT, NOT AN EVENT LOG. Built from a real
// Claude Code 2.1.309 stream (fixtures/claude-2.1.309-subagents.jsonl, how it was recorded
// is in conversation-frames.test.ts): subagent, background command, task frames, heartbeats,
// thinking-only frames, an edit and a failing command. Each frame is pushed with the time
// the tool stamped on the frames around it, as the engine stamps when it reads a frame.
describe('SessionConversation — the work folds, one live line, nested subagents', () => {
  const REAL = claudeStream.trim().split('\n')
  const stamps = (() => {
    let last = '2026-10-23T11:32:07.000Z'
    return REAL.map((line) => {
      const at = (JSON.parse(line) as { timestamp?: string }).timestamp
      if (at) last = at
      return last
    })
  })()
  const pushReal = (upTo = REAL.length) =>
    act(() => {
      for (let i = 0; i < upTo; i++) push(REAL[i]!, i + 1, stamps[i])
    })

  it("folds a finished turn's work into its one line: what it did and how long", async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    pushReal()
    const fold = await screen.findByTestId('conversation-work')
    expect(fold.querySelector('summary')).toHaveTextContent(
      /^Worked for 1m 37s · Ran 3 commands, edited 1 file · 1 failed$/,
    )
    expect(fold).not.toHaveAttribute('open')
    const kinds = screen
      .getAllByTestId('conversation-item')
      .filter((el) => !fold.contains(el))
      .map((el) => el.getAttribute('data-kind'))
    expect(kinds).toEqual(['operator', 'assistant', 'result'])
    // Above the reply, not under it.
    expect(
      fold.compareDocumentPosition(
        document.querySelector('[data-kind="assistant"]')!,
      ),
    ).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    for (const noise of [
      /task (started|progress|updated|notification)/,
      /background tasks/,
      /running · \d+ s/i,
      /allowed/,
      /<task-notification>/,
      /^Assistant$/,
      /Async agent launched/,
      /\{"file_path"/,
    ])
      expect(screen.queryByText(noise)).toBeNull()
  })

  it("nests a subagent's calls under its Agent row, folded, with its name and one-line result", async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    pushReal()
    const agent = await screen.findByTestId('conversation-agent')
    const summary = agent.querySelector('summary') as HTMLElement
    expect(summary).toHaveTextContent('Count entries')
    expect(summary).toHaveTextContent(/There are 4 entries/)
    expect(agent.hasAttribute('open')).toBe(false)
    const calls = within(agent)
      .getAllByTestId('conversation-item')
      .map((el) => el.getAttribute('data-kind'))
    expect(calls).toEqual(['tool', 'tool', 'tool'])
  })

  it('names a failed call and never counts it as done', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    pushReal()
    const work = await screen.findByTestId('conversation-work')
    const failed = within(work)
      .getAllByTestId('conversation-item')
      .find((el) => el.textContent?.includes('&& false')) as HTMLElement
    expect(failed.querySelector('summary')).toHaveTextContent('Failed')
    expect(failed.querySelector('svg.lucide-check')).toBeNull()
  })

  it('shows an edit with its +N −M and a short excerpt of its diff', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    pushReal()
    const work = await screen.findByTestId('conversation-work')
    const edit = within(work)
      .getAllByTestId('conversation-item')
      .find((el) => el.querySelector('summary')?.textContent?.endsWith('+3−2'))
    expect(edit?.querySelector('summary')).toHaveTextContent(
      /^Edited notes\.txt\+3−2$/,
    )
    // Inside the tool group the row above already names the file and its +N −M: the
    // excerpt is its lines only, in the well machine text stands in.
    const excerpt = within(work).getAllByTestId('conversation-diff')[1]!
    expect(excerpt.textContent).toBe('alpha-beta-gamma+delta+zeta+eta')
    expect(excerpt).toHaveAttribute('data-slot', 'well')
    // Each line with its number in the file, drawn and not written.
    expect(
      [...excerpt.querySelectorAll('[data-line]')].map((el) =>
        el.getAttribute('data-line'),
      ),
    ).toEqual(['1', '2', '3', '2', '3', '4'])
  })

  it('shows one live line while a call runs, with its elapsed time, and no heartbeat rows', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    // Up to the heartbeat of the 35 s command (frame 8), stamped now.
    act(() => {
      for (let i = 0; i <= 8; i++)
        push(REAL[i]!, i + 1, new Date().toISOString())
    })
    const live = await screen.findByTestId('conversation-live')
    expect(live).toHaveTextContent(/^Running .+ · 30s$/)
    // The line of live work wears the same green ring, which stands still.
    expect(live.querySelector('[data-shape="ring"]')).not.toBeNull()
    // Outside a pane with its composer (the session sheet is a dialog whose Escape closes
    // it) no Escape hint is offered.
    expect(live).not.toHaveTextContent('Esc')
    expect(screen.getAllByTestId('conversation-work')).toHaveLength(1)
    // The command answers: the live line becomes the work row.
    act(() => push(REAL[9]!, 10, new Date().toISOString()))
    act(() => push(REAL[10]!, 11, new Date().toISOString()))
    await waitFor(() =>
      expect(screen.queryByTestId('conversation-live')).toBeNull(),
    )
    expect(
      screen.getByTestId('conversation-work').querySelector('summary'),
    ).toHaveTextContent(/[Rr]an 1 command$/)
  })

  it('leaves Escape in the conversation to the side pane: it interrupts nothing there', async () => {
    const interrupt = vi
      .spyOn(agentOpsApi, 'interrupt')
      .mockResolvedValue(undefined as never)
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      for (let i = 0; i <= 8; i++)
        push(REAL[i]!, i + 1, new Date().toISOString())
    })
    const log = await screen.findByRole('log')
    log.focus()
    fireEvent.keyDown(log, { key: 'Escape' })
    expect(interrupt).not.toHaveBeenCalled()
    interrupt.mockRestore()
  })

  it('says no live line once the session has ended', async () => {
    wrap({ state: 'stopped' })
    await screen.findByTestId('session-conversation')
    act(() => {
      for (let i = 0; i <= 8; i++)
        push(REAL[i]!, i + 1, new Date().toISOString())
    })
    await screen.findByTestId('conversation-work')
    expect(screen.queryByTestId('conversation-live')).toBeNull()
  })
})

// A CODEX STREAM DOES NOT READ WORSE: the recorded follow stream of the CLI tests
// (protocol replies, two answers, two completed turns) and the real Codex 0.162.1 history
// keep their rows.
describe('SessionConversation — Codex keeps its rows', () => {
  // The CLI tests' recorded stream, read where it lives (one copy for both).
  const codexFollow = readFileSync(
    join(
      __dirname,
      '../../../../cmd/olivares/testdata/codex-follow-recorded.ndjson',
    ),
    'utf8',
  )

  it('reads the recorded app-server stream as two answers and two turn ends', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      codexFollow
        .trim()
        .split('\n')
        .forEach((line, i) => push(line, i + 1))
    })
    await screen.findByText(/You asked: 'hello codex'/)
    expect(
      screen
        .getAllByTestId('conversation-item')
        .map((el) => el.getAttribute('data-kind')),
    ).toEqual(['assistant', 'result', 'assistant', 'result'])
  })

  it('folds a command between two answers, and keeps the stored real history', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => onHistoryRef.current?.([JSON.stringify(nativeHistory)]))
    const item = (type: string, id: string, extra: object) =>
      JSON.stringify({
        method: 'item/completed',
        params: { turnId: 'turn-3', item: { type, id, ...extra } },
      })
    act(() => {
      push(
        item('commandExecution', 'c1', {
          command: 'go test ./...',
          exitCode: 0,
        }),
        1,
      )
      push(item('agentMessage', 'm1', { text: 'Tests pass.' }), 2)
    })
    expect(await screen.findByText('Tests pass.')).toBeInTheDocument()
    expect(screen.getByText('initial CLI prompt')).toBeInTheDocument()
    expect(
      screen.getByTestId('conversation-work').querySelector('summary'),
    ).toHaveTextContent(/^Ran 1 command$/)
  })
})

// the regression, the branches the real stream does not reach.
describe('SessionConversation — the work row in its other states', () => {
  const REAL = claudeStream.trim().split('\n')
  const use = (id: string, name: string, input: object) =>
    JSON.stringify({
      type: 'assistant',
      message: { content: [{ type: 'tool_use', id, name, input }] },
    })
  const answer = (id: string, isError = false) =>
    JSON.stringify({
      type: 'user',
      message: {
        content: [
          {
            type: 'tool_result',
            tool_use_id: id,
            content: 'ok',
            is_error: isError,
          },
        ],
      },
    })
  const summary = () =>
    screen.getByTestId('conversation-work').querySelector('summary')

  it('interrupts from the composer of its own pane, and only while a call runs', async () => {
    const interrupt = vi
      .spyOn(agentOpsApi, 'interrupt')
      .mockResolvedValue(undefined as never)
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <section data-focused="true">
          <SessionConversation run={run} />
          <textarea aria-label="composer" />
        </section>
        <section data-focused="false">
          <textarea aria-label="other pane" />
        </section>
      </QueryClientProvider>,
    )
    await screen.findByTestId('session-conversation')
    const composer = screen.getByRole('textbox', { name: 'composer' })
    // Nothing runs yet: Escape is the composer's own.
    fireEvent.keyDown(composer, { key: 'Escape' })
    act(() => push(use('t1', 'Bash', { command: 'make test' }), 1))
    const live = await screen.findByTestId('conversation-live')
    expect(live).toHaveTextContent('Esc twice to interrupt')
    expect(live.querySelector('[data-shape="ring"]')).not.toBeNull()
    // Another pane's field, and an Escape a control already took, interrupt nothing.
    fireEvent.keyDown(screen.getByRole('textbox', { name: 'other pane' }), {
      key: 'Escape',
    })
    composer.addEventListener('keydown', (e) => e.preventDefault(), {
      once: true,
    })
    fireEvent.keyDown(composer, { key: 'Escape' })
    expect(interrupt).not.toHaveBeenCalled()
    // One Escape only arms it; the second, soon after, interrupts.
    fireEvent.keyDown(composer, { key: 'Escape' })
    expect(interrupt).not.toHaveBeenCalled()
    fireEvent.keyDown(composer, { key: 'Escape' })
    await waitFor(() => expect(interrupt).toHaveBeenCalledTimes(1))
    interrupt.mockRestore()
  })

  it('interrupts nothing on a double Escape while the engine is offline', async () => {
    const interrupt = vi
      .spyOn(agentOpsApi, 'interrupt')
      .mockResolvedValue(undefined as never)
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <OfflineActionsContext.Provider
          value={{ reason: 'Off while offline', lineId: 'offline-line' }}
        >
          <section data-focused="true">
            <SessionConversation run={run} />
            <textarea aria-label="composer" />
          </section>
        </OfflineActionsContext.Provider>
      </QueryClientProvider>,
    )
    await screen.findByTestId('session-conversation')
    const composer = screen.getByRole('textbox', { name: 'composer' })
    act(() => push(use('t1', 'Bash', { command: 'make test' }), 1))
    await screen.findByTestId('conversation-live')
    fireEvent.keyDown(composer, { key: 'Escape' })
    fireEvent.keyDown(composer, { key: 'Escape' })
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(interrupt).not.toHaveBeenCalled()
    interrupt.mockRestore()
  })

  it('stops saying the turn works at its result even when the tool never shows the sent message', async () => {
    useSentTurns
      .getState()
      .note(sentTurnsPartition(), 'run_1', { text: 'Say hi.' })
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <section data-focused="true">
          <SessionConversation run={run} />
        </section>
      </QueryClientProvider>,
    )
    const working = await screen.findByTestId('conversation-working')
    expect(working.querySelector('[data-shape="ring"]')).not.toBeNull()
    act(() => push(JSON.stringify({ type: 'result', subtype: 'success' }), 1))
    await waitFor(() =>
      expect(screen.queryByTestId('conversation-working')).toBeNull(),
    )
  })

  it('says the turn is working from a sent message until its result', async () => {
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <section data-focused="true">
          <SessionConversation run={run} />
          <textarea aria-label="composer" />
        </section>
      </QueryClientProvider>,
    )
    await screen.findByTestId('session-conversation')
    expect(screen.queryByTestId('conversation-working')).toBeNull()
    act(() =>
      push(
        JSON.stringify({
          type: 'user',
          message: { role: 'user', content: 'hello' },
        }),
        1,
      ),
    )
    const line = await screen.findByTestId('conversation-working')
    expect(line).toHaveTextContent('Working')
    expect(line).toHaveTextContent('Esc twice to interrupt')
    // The state in words, with its dot.
    expect(line.querySelector('[data-shape="ring"]')).not.toBeNull()
    act(() => push(JSON.stringify({ type: 'result', subtype: 'success' }), 2))
    await waitFor(() =>
      expect(screen.queryByTestId('conversation-working')).toBeNull(),
    )
  })

  it('names files only when it knows them, and a tool it cannot class as a tool', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(use('e1', 'Edit', {}), 1)
      push(answer('e1'), 2)
      push(use('m1', 'mcp__db__query', { sql: 'select 1' }), 3)
      push(answer('m1'), 4)
    })
    await waitFor(() =>
      expect(summary()).toHaveTextContent(/^Edited files, used 1 tool$/),
    )
  })

  it('counts a Codex command that exited non-zero as failed, never as run', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() =>
      push(
        JSON.stringify({
          method: 'item/completed',
          params: {
            turnId: 't',
            item: {
              type: 'commandExecution',
              id: 'c1',
              command: 'go vet ./...',
              exitCode: 1,
            },
          },
        }),
        1,
      ),
    )
    await waitFor(() => expect(summary()).toHaveTextContent(/^1 failed$/))
    expect(
      screen.getByTestId('conversation-item').querySelector('summary'),
    ).toHaveTextContent('Failed')
  })

  it('shows no diff for an edit that failed', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() => {
      push(
        use('e1', 'Edit', {
          file_path: 'a.ts',
          old_string: 'a',
          new_string: 'b',
        }),
        1,
      )
      push(answer('e1', true), 2)
    })
    await waitFor(() => expect(summary()).toHaveTextContent(/1 failed$/))
    expect(screen.queryByTestId('conversation-diff')).toBeNull()
    expect(screen.queryByText('+1')).toBeNull()
  })

  // V32: a tool call is a row with its +N −M, and the mini diff under it is at most six
  // lines however long the edit is. A proof test: the cap is built (EXCERPT_LINES) and was
  // only held by a six-line fixture.
  it('shows a long edit with its whole +N −M and a mini diff of at most six lines', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    const lines = (n: number, word: string) =>
      Array.from({ length: n }, (_, i) => `${word} ${i}`).join('\n')
    act(() => {
      push(
        use('e1', 'Edit', {
          file_path: 'a.ts',
          old_string: lines(20, 'old'),
          new_string: lines(30, 'new'),
        }),
        1,
      )
      push(answer('e1'), 2)
    })
    const excerpt = await screen.findByTestId('conversation-diff')
    expect(excerpt.children.length).toBeGreaterThan(0)
    expect(excerpt.children.length).toBeLessThanOrEqual(6)
    expect(
      screen.getByTestId('conversation-item').querySelector('summary'),
    ).toHaveTextContent(/\+30−20$/)
  })

  it('says a background command runs in the background until its task ends', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    // Up to the receipt of the background command (frames 11 to 14).
    act(() => {
      for (let i = 0; i <= 14; i++) push(REAL[i]!, i + 1)
    })
    const background = (await screen.findAllByTestId('conversation-item')).find(
      (el) =>
        el.getAttribute('data-kind') === 'tool' &&
        el.textContent?.includes('sleep(4)'),
    ) as HTMLElement
    expect(background.querySelector('summary')).toHaveTextContent(
      'In the background',
    )
    expect(background.textContent).not.toMatch(/running in background with ID/)
  })

  it('tells what a running edit or subagent does in the live line', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    act(() =>
      push(
        use('e1', 'Edit', {
          file_path: 'notes.txt',
          old_string: 'a',
          new_string: 'b',
        }),
        1,
      ),
    )
    expect(await screen.findByTestId('conversation-live')).toHaveTextContent(
      /^Editing notes\.txt/,
    )
    act(() => {
      push(answer('e1'), 2)
      push(use('a1', 'Agent', { description: 'Count entries', prompt: 'x' }), 3)
    })
    await waitFor(() =>
      expect(screen.getByTestId('conversation-live')).toHaveTextContent(
        /^Count entries is working/,
      ),
    )
  })
})

describe('SessionConversation — a stream that repeats a call id (the regression review)', () => {
  it('paints a call that names itself as its own parent once, and stops', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    const call = (parent?: string) =>
      JSON.stringify({
        type: 'assistant',
        ...(parent ? { parent_tool_use_id: parent } : {}),
        message: {
          content: [
            {
              type: 'tool_use',
              id: 'dup',
              name: 'Agent',
              input: { description: 'Loop' },
            },
          ],
        },
      })
    act(() => {
      push(call(), 1)
      push(call('dup'), 2)
    })
    await waitFor(() =>
      expect(
        screen.getAllByTestId('conversation-agent').length,
      ).toBeGreaterThan(0),
    )
    expect(
      screen.getAllByTestId('conversation-agent').length,
    ).toBeLessThanOrEqual(2)
  })
})

describe('SessionConversation — a work row always says something (the regression review)', () => {
  it('tells calls that only run in the background in words', async () => {
    wrap()
    await screen.findByTestId('session-conversation')
    const REAL = claudeStream.trim().split('\n')
    act(() => {
      for (let i = 0; i <= 14; i++) push(REAL[i]!, i + 1)
    })
    await waitFor(() =>
      expect(
        screen.getAllByTestId('conversation-work')[0]?.querySelector('summary'),
      ).toHaveTextContent(/1 in the background/),
    )
  })
})

describe('SessionConversation — it follows what grows at its end', () => {
  // The request card loads after the transcript; a following conversation must keep its
  // end in view, or Alt+A finds the request cut by the composer (measured at 1440 px).
  let resized: (() => void) | null = null
  // What the observer behind `resized` watches: the list of rows has observers of its own.
  let watched = new Set<Element>()
  beforeEach(() => {
    resized = null
    vi.stubGlobal(
      'ResizeObserver',
      class {
        cb: () => void
        seen = new Set<Element>()
        constructor(cb: () => void) {
          this.cb = cb
          resized = cb
          watched = this.seen
        }
        observe(el: Element) {
          this.seen.add(el)
        }
        unobserve() {}
        // A disconnected observer reports nothing more, as a browser's does.
        disconnect() {
          if (resized === this.cb) resized = null
        }
      },
    )
  })
  afterEach(() => vi.unstubAllGlobals())

  const grow = (log: HTMLElement, height: number) =>
    Object.defineProperty(log, 'scrollHeight', {
      value: height,
      configurable: true,
    })

  it('scrolls to the end when the content grows while it follows', () => {
    wrap()
    const log = screen.getByRole('log')
    grow(log, 1200)
    act(() => resized?.())
    expect(log.scrollTop).toBe(1200)
  })

  it('keeps its end in view when the terminal or the message box makes it shorter', () => {
    wrap()
    const log = screen.getByRole('log')
    let height = 500
    let top = 0
    Object.defineProperty(log, 'clientHeight', {
      configurable: true,
      get: () => height,
    })
    Object.defineProperty(log, 'scrollTop', {
      configurable: true,
      get: () => top,
      set: (v: number) => {
        top = Math.max(0, Math.min(v, log.scrollHeight - height))
      },
    })
    grow(log, 1000)
    act(() => resized?.())
    expect(log.scrollTop).toBe(500)
    // A browser tells an observer of the view only: the content kept its size.
    height = 300
    if (watched.has(log)) act(() => resized?.())
    expect(log.scrollTop).toBe(700)
    expect(screen.queryByRole('button', { name: 'Jump to latest' })).toBeNull()
  })

  it('leaves no scroll anchoring to the browser while it follows', () => {
    // Chromium moved the view 22 px by itself as the terminal opened, before the observer ran.
    wrap()
    const log = screen.getByRole('log')
    expect(log).toHaveClass('[overflow-anchor:none]')
    grow(log, 1000)
    Object.defineProperty(log, 'clientHeight', {
      value: 300,
      configurable: true,
    })
    log.scrollTop = 100
    fireEvent.scroll(log)
    expect(log).not.toHaveClass('[overflow-anchor:none]')
  })

  it('stays where the person scrolled when the content grows', () => {
    wrap()
    const log = screen.getByRole('log')
    grow(log, 1000)
    Object.defineProperty(log, 'clientHeight', {
      value: 300,
      configurable: true,
    })
    log.scrollTop = 100
    fireEvent.scroll(log)
    grow(log, 1400)
    act(() => resized?.())
    expect(log.scrollTop).toBe(100)
  })

  it('keeps following when a row measured after its scroll to the end lengthens the content', () => {
    // A browser stops scrollTop at scrollHeight - clientHeight and sends the scroll event
    // of a scroll to the end a frame later; a code block or a reply that measures in that
    // frame leaves the end below the view (reload at 1280 px: 80 px short; at 390 px: 142).
    wrap()
    const log = screen.getByRole('log')
    let top = 0
    Object.defineProperty(log, 'clientHeight', {
      value: 300,
      configurable: true,
    })
    Object.defineProperty(log, 'scrollTop', {
      configurable: true,
      get: () => top,
      set: (v: number) => {
        top = Math.max(0, Math.min(v, log.scrollHeight - 300))
      },
    })
    grow(log, 1000)
    act(() => resized?.())
    expect(log.scrollTop).toBe(700)
    grow(log, 1080)
    fireEvent.scroll(log)
    act(() => resized?.())
    expect(log.scrollTop).toBe(780)
  })

  it('offers "Jump to latest" while the person reads above the end, and goes back to it', async () => {
    const userEv = userEvent.setup()
    wrap()
    const log = screen.getByRole('log')
    expect(screen.queryByRole('button', { name: 'Jump to latest' })).toBeNull()
    grow(log, 1000)
    Object.defineProperty(log, 'clientHeight', {
      value: 300,
      configurable: true,
    })
    log.scrollTop = 100
    fireEvent.scroll(log)
    await userEv.click(
      await screen.findByRole('button', { name: 'Jump to latest' }),
    )
    expect(log.scrollTop).toBe(1000)
    expect(screen.queryByRole('button', { name: 'Jump to latest' })).toBeNull()
    // Following again, what grows at the end is followed.
    grow(log, 1400)
    act(() => resized?.())
    expect(log.scrollTop).toBe(1400)
  })
})

describe('SessionConversation — reading a reply aloud', () => {
  const asked = JSON.stringify({
    type: 'user',
    message: { role: 'user', content: 'Look up the readme' },
  })
  const answered = JSON.stringify({
    type: 'assistant',
    parent_tool_use_id: null,
    message: {
      content: [{ type: 'text', text: 'Two things:\n\n- **One** thing' }],
    },
  })

  // An Engineer license on the licensed build, or a Community engine.
  function wrapAt(licensed: 'community' | 'engineer') {
    const qc = (lastClient = createTestQueryClient())
    qc.setQueryData(queryKeys.serverInfo, {
      edition: licensed === 'engineer' ? 'enterprise' : 'community',
      licensed_edition: licensed,
    })
    return render(
      <QueryClientProvider client={qc}>
        <SessionConversation run={run} composerId="work-composer-input" />
      </QueryClientProvider>,
    )
  }

  it('offers it on an assistant reply, with the reply as written, and on no other message', async () => {
    wrapAt('engineer')
    act(() => {
      push(asked, 1)
      push(answered, 2)
    })
    const read = await screen.findByTestId('read-aloud')
    expect(screen.getAllByTestId('read-aloud')).toHaveLength(1)
    expect(read).toHaveAttribute('data-said', 'Two things:\n\n- **One** thing')
    const reply = read.closest('li')!
    expect(within(reply).getByText('Two things:')).toBeInTheDocument()
  })

  it('does not offer it on a Community engine, even in a console that holds it', async () => {
    wrapAt('community')
    act(() => {
      push(asked, 1)
      push(answered, 2)
    })
    expect(await screen.findByText('Two things:')).toBeInTheDocument()
    expect(screen.queryByTestId('read-aloud')).not.toBeInTheDocument()
  })
})

describe('SessionConversation — visual craft V3–V7', () => {
  it('renders inline SessionLinkChip for session links and bare osn_ refs with SPA click and hover preview (V3)', async () => {
    const user = userEvent.setup()
    const opened: string[] = []
    const qc = (lastClient = createTestQueryClient())
    const childRun: RunDTO = {
      ...run,
      run_ref: 'run_child_v3',
      canonical_sid: 'osn_child_v3',
      name: 'Fix OAuth redirect',
      title: 'Fix OAuth redirect',
      provider_driver: 'claude',
      model_override: 'claude-sonnet-4-6',
      state: 'completed',
      started_at: '2026-12-01T18:00:00Z',
      stopped_at: '2026-12-01T18:01:15Z',
      reason: 'Patched callback validation and added regression tests.',
    }
    qc.setQueryDefaults(agentOpsKeys.runs('demo'), { gcTime: Infinity })
    qc.setQueryData(agentOpsKeys.runs('demo'), { items: [run, childRun] })

    render(
      <QueryClientProvider client={qc}>
        <OpenSessionContext.Provider value={(ref) => opened.push(ref)}>
          <SessionConversation run={run} composerId="work-composer-input" />
        </OpenSessionContext.Provider>
      </QueryClientProvider>,
    )

    act(() => {
      push(
        JSON.stringify({
          type: 'assistant',
          parent_tool_use_id: null,
          message: {
            content: [
              {
                type: 'text',
                text: 'Handed off to [OAuth worker](/sessions?session=osn_child_v3) and tracked as osn_child_v3.',
              },
            ],
          },
        }),
        1,
      )
    })

    const chips = await screen.findAllByTestId('session-link-chip')
    expect(chips).toHaveLength(2)
    expect(chips[0]).toHaveTextContent('OAuth worker')
    expect(chips[1]).toHaveTextContent('Fix OAuth redirect')
    expect(chips[0]).not.toHaveAttribute('target', '_blank')

    await user.click(chips[0]!)
    expect(opened).toHaveLength(1)
    expect(opened[0]).toMatch(/osn_child_v3|run_child_v3/)

    await user.hover(chips[1]!)
    const preview = await screen.findByTestId('session-preview-popover')
    expect(preview).toHaveTextContent('Fix OAuth redirect')
    expect(preview).toHaveTextContent(/claude[- ]sonnet[- ]4\.6/i)
    expect(preview).toHaveTextContent(
      'Patched callback validation and added regression tests.',
    )
  })

  it('renders chronological inline DelegatedChildCard and live WaitingOnSubagentsBar with Details and Stop (V4)', async () => {
    const user = userEvent.setup()
    const openedAgents: string[] = []
    const openedSessions: string[] = []
    const stopSpy = vi
      .spyOn(agentOpsApi, 'stop')
      .mockResolvedValue({} as Awaited<ReturnType<typeof agentOpsApi.stop>>)
    const qc = (lastClient = createTestQueryClient())

    const finishedChild = {
      ...run,
      run_ref: 'run_sub_done',
      canonical_sid: 'osn_sub_done',
      parent_run_ref: run.run_ref,
      name: 'Audit SQL queries',
      title: 'Audit SQL queries',
      provider_driver: 'codex',
      state: 'completed',
      started_at: '2026-12-01T18:01:00Z',
      stopped_at: '2026-12-01T18:02:00Z',
      model_ref: 'claude-haiku-5-5',
      cost_micro_usd: 120_000,
    } as RunDTO
    const runningChild = {
      ...run,
      run_ref: 'run_sub_live',
      canonical_sid: 'osn_sub_live',
      parent_run_ref: run.run_ref,
      name: 'Run Playwright suite',
      title: 'Run Playwright suite',
      provider_driver: 'claude',
      state: 'running',
      started_at: '2026-12-01T18:03:00Z',
      status_line: 'Writing the sign-in case',
    } as RunDTO
    qc.setQueryDefaults(agentOpsKeys.runs('demo'), { gcTime: Infinity })
    qc.setQueryData(agentOpsKeys.runs('demo'), {
      items: [run, finishedChild, runningChild],
    })

    try {
      render(
        <QueryClientProvider client={qc}>
          <OpenSessionContext.Provider
            value={(ref) => openedSessions.push(ref)}
          >
            <OpenAgentContext.Provider value={(id) => openedAgents.push(id)}>
              <SessionConversation run={run} composerId="work-composer-input" />
            </OpenAgentContext.Provider>
          </OpenSessionContext.Provider>
        </QueryClientProvider>,
      )

      const cards = await screen.findAllByTestId('delegated-child-card')
      expect(cards).toHaveLength(2)
      expect(cards[0]).toHaveTextContent('Audit SQL queries')
      expect(cards[0]).toHaveTextContent(/Finished/)
      expect(cards[0]).toHaveTextContent('Claude Haiku 5.5')
      expect(cards[0]).toHaveTextContent('$0.12')
      // What it says it does now; a session that said nothing leaves its place empty.
      expect(cards[1]).toHaveTextContent('Writing the sign-in case')
      expect(
        cards[0]!.querySelector('[data-slot="agent-now"]'),
      ).toBeEmptyDOMElement()
      await user.click(cards[0]!)
      expect(openedSessions).toHaveLength(1)
      expect(openedSessions[0]).toMatch(/osn_sub_done|run_sub_done/)

      const bar = await screen.findByTestId('waiting-on-subagents')
      expect(bar).toHaveTextContent('Waiting on 1 subagent')
      expect(bar).toHaveTextContent(
        'Run Playwright suite · Writing the sign-in case',
      )

      await user.click(within(bar).getByRole('button', { name: 'Details' }))
      expect(openedAgents).toEqual([''])

      await user.click(within(bar).getByRole('button', { name: 'Stop' }))
      await waitFor(() =>
        expect(stopSpy).toHaveBeenCalledWith(
          'run_sub_live',
          undefined,
          expect.objectContaining({ tenant: 'demo' }),
        ),
      )
    } finally {
      stopSpy.mockRestore()
    }
  })

  it('shows queued and unread counts in the floating Jump to latest pill (V5)', async () => {
    const user = userEvent.setup()
    wrap()
    const qc = lastClient!
    qc.setQueryDefaults(agentOpsKeys.runQueue('demo', run.run_ref), {
      gcTime: Infinity,
    })
    act(() => {
      qc.setQueryData(agentOpsKeys.runQueue('demo', run.run_ref), {
        items: [{ id: 'q1' }, { id: 'q2' }],
      })
    })
    act(() => {
      push(
        JSON.stringify({
          type: 'assistant',
          parent_tool_use_id: null,
          message: { content: [{ type: 'text', text: 'First reply' }] },
        }),
        1,
      )
    })
    const log = screen.getByRole('log')
    Object.defineProperty(log, 'scrollHeight', {
      value: 1000,
      configurable: true,
    })
    Object.defineProperty(log, 'clientHeight', {
      value: 300,
      configurable: true,
    })
    log.scrollTop = 100
    fireEvent.scroll(log)

    const pill = await screen.findByTestId('jump-to-latest')
    expect(pill).toHaveTextContent('Jump to latest')
    expect(within(pill).getByTestId('scroll-pill-queued')).toHaveTextContent(
      '2 queued',
    )
    expect(within(pill).queryByTestId('scroll-pill-new')).toBeNull()

    // New turn arrives while scrolled up (distinct from the coalesced first assistant block).
    act(() => {
      push(
        JSON.stringify({
          type: 'user',
          message: { role: 'user', content: 'Follow-up prompt' },
        }),
        2,
      )
    })
    expect(
      await within(pill).findByTestId('scroll-pill-new'),
    ).toHaveTextContent('1 new')

    await user.click(pill)
    expect(screen.queryByTestId('jump-to-latest')).toBeNull()
  })

  it('renders scheduled and PR-watch triggers as collapsible pills and aligns turn timestamps (V6 + V7)', async () => {
    const user = userEvent.setup()
    wrap()
    act(() => {
      push(
        JSON.stringify({
          type: 'user',
          message: {
            role: 'user',
            content:
              '<scheduled_session_turn task="Nightly smoke">\nRun smoke checks now.\n</scheduled_session_turn>',
          },
        }),
        1,
        '2026-12-01T18:00:00Z',
      )
      push(
        JSON.stringify({
          type: 'assistant',
          parent_tool_use_id: null,
          message: {
            content: [
              {
                type: 'tool_use',
                id: 't1',
                name: 'Bash',
                input: { command: 'make smoke' },
              },
            ],
          },
        }),
        2,
        '2026-12-01T18:00:05Z',
      )
      push(
        JSON.stringify({
          type: 'user',
          message: {
            role: 'user',
            content: [
              { type: 'tool_result', tool_use_id: 't1', content: 'ok' },
            ],
          },
        }),
        3,
        '2026-12-01T18:00:10Z',
      )
      push(
        JSON.stringify({
          type: 'result',
          subtype: 'success',
          duration_ms: 15_000,
        }),
        4,
        '2026-12-01T18:00:15Z',
      )
      push(
        JSON.stringify({
          type: 'assistant',
          parent_tool_use_id: null,
          message: {
            content: [{ type: 'text', text: 'All smoke checks passed.' }],
          },
        }),
        5,
        '2026-12-01T18:00:16Z',
      )
    })

    // V6: Automated trigger renders collapsed by default, then expands on click.
    const triggerPill = await screen.findByTestId('trigger-pill')
    expect(triggerPill).toHaveAttribute('data-trigger-kind', 'automation')
    expect(triggerPill).toHaveAttribute('aria-expanded', 'false')
    expect(triggerPill).toHaveTextContent('Automation')
    expect(triggerPill).toHaveTextContent('Nightly smoke')
    expect(screen.queryByTestId('trigger-body')).toBeNull()

    await user.click(triggerPill)
    expect(triggerPill).toHaveAttribute('aria-expanded', 'true')
    expect(await screen.findByTestId('trigger-body')).toHaveTextContent(
      'Run smoke checks now.',
    )

    // V6: TurnRow shows right-aligned timestamp beside turn activity button.
    const turnRow = document.querySelector('[data-slot="turn-timestamp"]')
    expect(turnRow).not.toBeNull()
    expect(turnRow?.tagName).toBe('TIME')

    // V7: Message action buttons (Quote, Fork, Edit) use Radix Tooltip, never native title=.
    const quoteBtn = screen.getByRole('button', { name: 'Quote reply' })
    expect(quoteBtn).not.toHaveAttribute('title')
    const copyBtns = screen.getAllByRole('button', { name: 'Copy message' })
    expect(copyBtns.length).toBeGreaterThanOrEqual(1)
    for (const btn of copyBtns) {
      expect(btn).not.toHaveAttribute('title')
    }
    // Edit button (when offered) must also never use native title=.
    for (const btn of screen.queryAllByRole('button', {
      name: 'Edit from here',
    })) {
      expect(btn).not.toHaveAttribute('title')
    }
  })

  it('deduplicates stacked live status rows during thinking and hides message actions while streaming', async () => {
    wrap()
    act(() => {
      push(
        JSON.stringify({
          type: 'user',
          message: { role: 'user', content: 'check files' },
        }),
        1,
        '2026-12-02T16:08:01Z',
      )
    })
    // Before thinking arrives, WorkingLine is shown.
    expect(await screen.findByTestId('conversation-working')).toBeVisible()
    // When live thinking delta arrives, WorkRow shows Thinking... and WorkingLine is suppressed.
    act(() => {
      onDeltaRef.current?.({
        seq: 0,
        stream: 'stdout',
        at: '2026-12-02T16:08:02Z',
        line: JSON.stringify({
          type: 'stream_event',
          event: {
            type: 'content_block_delta',
            index: 0,
            delta: { type: 'thinking_delta', thinking: 'Checking directory' },
          },
        }),
      })
    })
    expect(await screen.findByTestId('thought-live')).toHaveTextContent(
      'Checking directory',
    )
    expect(screen.queryByTestId('conversation-working')).toBeNull()

    // While streaming an assistant reply delta, Copy/Quote actions stay hidden.
    act(() => {
      onDeltaRef.current?.({
        seq: 0,
        stream: 'stdout',
        at: '2026-12-02T16:08:04Z',
        line: JSON.stringify({
          type: 'stream_event',
          event: {
            type: 'content_block_delta',
            index: 0,
            delta: { type: 'text_delta', text: 'Partial streaming reply' },
          },
        }),
      })
    })
    const streaming = await screen.findByText('Partial streaming reply')
    const streamingRow = streaming.closest('li')!
    expect(
      within(streamingRow).queryByRole('button', { name: 'Copy message' }),
    ).toBeNull()
    expect(
      within(streamingRow).queryByRole('button', { name: 'Quote reply' }),
    ).toBeNull()

    // Once the final assistant frame arrives and delta clears, Copy/Quote appear.
    act(() => {
      onDeltaRef.current?.(null)
      push(
        JSON.stringify({
          type: 'assistant',
          parent_tool_use_id: null,
          message: {
            content: [{ type: 'text', text: 'Final settled reply' }],
          },
        }),
        2,
        '2026-12-02T16:08:05Z',
      )
    })
    const finalText = await screen.findByText('Final settled reply')
    const finalRow = finalText.closest('li')!
    expect(
      within(finalRow).getByRole('button', { name: 'Copy message' }),
    ).toBeInTheDocument()
  })

  // Round 4, R3: while the engine waits for a busy tool home before reading the stored
  // conversation (history_wait), the view says it waits and clears the notice when history arrives.
  it('shows waiting while the engine waits for a busy tool home before history, then clears it', async () => {
    wrap({ state: 'stopped' })
    act(() => {
      onHistoryWaitRef.current?.({ retryAfter: 10, try: 1 })
    })
    expect(await screen.findByTestId('history-waiting')).toHaveTextContent(
      'The server is busy starting sessions: waiting, then reading the stored conversation…',
    )
    act(() => {
      onHistoryWaitRef.current?.(null)
      onHistoryRef.current?.([
        JSON.stringify({
          type: 'user',
          uuid: 'u-busy-1',
          message: { role: 'user', content: 'Recovered after busy home' },
        }),
      ])
    })
    expect(screen.queryByTestId('history-waiting')).toBeNull()
    expect(
      await screen.findByText('Recovered after busy home'),
    ).toBeInTheDocument()
  })
})
