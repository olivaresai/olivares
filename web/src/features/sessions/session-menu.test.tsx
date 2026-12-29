// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A SESSION ROW'S ACTIONS: what each item does, against the engine's routes.
// How the menu opens (right-click, `⋯`, Shift+F10) is `work-rail.test.tsx`'s.
import { onlineManager } from '@tanstack/react-query'
import { act, screen, waitFor, within } from '@testing-library/react'
import { labelNodes } from '@/test/node-text'
import type { ReactNode } from 'react'
import userEvent from '@testing-library/user-event'
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  onTestFinished,
  vi,
} from 'vitest'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import type { RunDTO } from '@/lib/api/sessions/types'
import { setKeyOverride } from '@/lib/keybindings/effective'
import { useClientSettings } from '@/features/settings/preferences'
import { usePreferencesStore } from '@/stores/preferences'
import { renderIntel } from '@/test/intel'
import { mergeSessions, type Grants, type UnifiedSession } from './provenance'
import { useSessionMenu } from './session-menu'
import { useTerminalDrawer } from './terminal-drawer'
import type { LiveDTO } from './types'
import './i18n'
import '@/features/agentops/i18n'

const auth = vi.hoisted(() => ({
  activeTenant: 'tnt-demo' as string | null,
  can: (_: string): boolean => true,
  principal: undefined as { user_id: string } | undefined,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))

const toasts = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
  dismiss: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast: toasts }))

const ops = vi.hoisted(() => ({
  rename: vi.fn(),
  resume: vi.fn(),
  generateTitle: vi.fn(),
  archive: vi.fn(),
  unarchive: vi.fn(),
  getRun: vi.fn(),
  messages: vi.fn(),
  cleanup: vi.fn(),
  deleteRun: vi.fn(),
  markUnread: vi.fn(),
  markRead: vi.fn(),
  snooze: vi.fn(),
  unsnooze: vi.fn(),
  markDone: vi.fn(),
  unmarkDone: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', async (importOriginal) => {
  const real = await importOriginal<typeof import('@/lib/api/sessions/api')>()
  return {
    ...real,
    agentOpsApi: { ...(real.agentOpsApi as object), ...ops },
  }
})

const ALL: Grants = {
  liveRead: true,
  runRead: true,
  runWrite: true,
  runAdmin: true,
}

function run(over: Partial<RunDTO> = {}): RunDTO {
  return {
    process_state: 'stopped',
    peers: [],
    reads_conversation: true,
    reads_agent_transcripts: true,
    run_ref: 'run-a',
    name: 'nightly',
    transport: 'stream-json',
    permission_mode: 'default',
    isolation: 'native',
    state: 'stopped',
    last_event_seq: 0,
    pep_provisioned: true,
    record_io: false,
    critical: false,
    provider_driver: 'claude',
    ...over,
  }
}

const launched = (over: Partial<RunDTO> = {}) =>
  mergeSessions([], [run(over)])[0]

const observed: UnifiedSession = mergeSessions(
  [
    {
      session_ref: 'sess-o',
      live_ref: 'lr-o',
      attribution: 'observed',
      cc_state: 'idle',
      input_tokens: 0,
      output_tokens: 0,
      cost_micro_usd: 0,
      event_count: 0,
      tool_call_count: 0,
      first_event_at: '2026-09-18T09:00:00Z',
      last_event_at: '2026-09-18T09:01:00Z',
      duration_seconds: 42,
    } satisfies LiveDTO,
  ],
  [],
)[0]

function Harness({
  session,
  grants = ALL,
  pinned = false,
  onTogglePin = null,
  returnFocus,
}: {
  session: UnifiedSession
  grants?: Grants
  pinned?: boolean
  onTogglePin?: (() => void) | null
  returnFocus?: (address: string) => void
}) {
  const menu = useSessionMenu(grants, returnFocus)
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger>Actions</DropdownMenuTrigger>
        <DropdownMenuContent>
          {menu.items(session, { pinned, onTogglePin })}
        </DropdownMenuContent>
      </DropdownMenu>
      {menu.dialogs}
    </>
  )
}

async function openMenu(props: Parameters<typeof Harness>[0]) {
  const user = userEvent.setup()
  const { unmount } = renderIntel(<Harness {...props} />)
  await user.click(screen.getByRole('button', { name: 'Actions' }))
  return { user, unmount, menu: screen.getByRole('menu') }
}

const item = (menu: HTMLElement, name: string | RegExp) =>
  within(menu).getByRole('menuitem', { name })

/** Chooses a title style from the open Regenerate title submenu by the keyboard: jsdom reports
 * every pointer at (0, 0), which reads to a submenu as the pointer leaving it before it reaches
 * an item, and closes it. */
async function chooseTitleStyle(
  user: ReturnType<typeof userEvent.setup>,
  style: string,
) {
  const radio = await screen.findByRole('menuitemradio', { name: style })
  act(() => radio.focus())
  await user.keyboard('{Enter}')
}

beforeEach(() => {
  vi.resetAllMocks()
  auth.activeTenant = 'tnt-demo'
  auth.can = () => true
  auth.principal = undefined
  usePreferencesStore.setState({ titleStyle: 'sentence' })
  useClientSettings.setState({ keyOverrides: {} })
})

// `userEvent.setup()` puts its own clipboard on `navigator`: what was copied is read there.
const copied = () => navigator.clipboard.readText()

describe('the session menu — what a row can do', () => {
  it('offers every action for a launched session, in one menu', async () => {
    const { menu } = await openMenu({
      session: launched(),
      onTogglePin: vi.fn(),
    })
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((el) => el.textContent?.replace(/P$/, '')),
    ).toEqual([
      'Rename…',
      'Regenerate title',
      'Pin',
      'Mark unread',
      'Snooze for 1 hour',
      'Snooze for 1 day',
      'Snooze for 1 week',
      'Mark done',
      'Archive',
      'Copy link',
      'Copy session id',
      'Copy transcript',
      'Export as Markdown',
      'Delete…',
    ])
  })

  it('wakes a session that sleeps, first in the menu, and only for whoever it is theirs', async () => {
    const asleep = { hibernated: true, reason: 'idle_policy' }
    auth.principal = { user_id: 'u-ana' }
    const mine = launched({
      ...asleep,
      acts_for: { kind: 'user', user_id: 'u-ana' },
    } as Partial<RunDTO>)
    const own = await openMenu({ session: mine })
    expect(within(own.menu).getAllByRole('menuitem')[0]).toHaveTextContent(
      /^Wake$/,
    )
    await own.user.click(item(own.menu, 'Wake'))
    expect(ops.resume).toHaveBeenCalledWith('run-a', undefined, {
      tenant: 'tnt-demo',
    })
    own.unmount()

    // Another person's, one a person stopped, and one this person may not write to.
    for (const props of [
      {
        session: launched({
          ...asleep,
          acts_for: { kind: 'user', user_id: 'u-marc' },
        } as Partial<RunDTO>),
      },
      { session: launched() },
      { session: mine, grants: { ...ALL, runWrite: false } },
    ]) {
      const other = await openMenu(props)
      expect(within(other.menu).queryByRole('menuitem', { name: 'Wake' })).toBe(
        null,
      )
      other.unmount()
    }
  })

  it('sends the person’s own marks from the row, the thread header’s way', async () => {
    const fresh = await openMenu({ session: launched() })
    await fresh.user.click(item(fresh.menu, 'Mark unread'))
    expect(ops.markUnread).toHaveBeenCalledWith('run-a', { tenant: 'tnt-demo' })
    fresh.unmount()

    // The engine answers a snooze with the mark it set; the Undo notice reads it.
    ops.snooze.mockResolvedValue({
      run_ref: 'run-a',
      snoozed_until: '2030-01-02T09:00:00Z',
      done: false,
    })
    const day = await openMenu({ session: launched() })
    await day.user.click(item(day.menu, 'Snooze for 1 day'))
    expect(ops.snooze).toHaveBeenCalledWith('run-a', expect.any(String), {
      tenant: 'tnt-demo',
    })
    day.unmount()

    const done = await openMenu({ session: launched() })
    await done.user.click(item(done.menu, 'Mark done'))
    expect(ops.markDone).toHaveBeenCalledWith('run-a', { tenant: 'tnt-demo' })
    done.unmount()

    // A session already marked offers the way back from each mark.
    const marked = await openMenu({
      session: launched({
        unread: true,
        done: true,
        snoozed_until: '2030-01-02T09:00:00Z',
      }),
    })
    const offered = within(marked.menu)
      .getAllByRole('menuitem')
      .map((el) => el.textContent)
    expect(offered).toEqual(
      expect.arrayContaining(['Mark read', 'Unsnooze', 'Mark not done']),
    )
    for (const gone of [
      'Mark unread',
      'Snooze for 1 hour',
      'Snooze for 1 day',
      'Snooze for 1 week',
      'Mark done',
    ])
      expect(offered).not.toContain(gone)
    await marked.user.click(item(marked.menu, 'Mark read'))
    expect(ops.markRead).toHaveBeenCalledWith('run-a', { tenant: 'tnt-demo' })
  })

  it('offers only the copies for a session Olivares observes and did not start', async () => {
    // No run: the engine keeps a name, an archive mark and a record only for a run.
    const { menu } = await openMenu({ session: observed })
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((el) => el.textContent),
    ).toEqual(['Copy link', 'Copy session id'])
  })

  it('leaves out what the person may not do', async () => {
    const { menu } = await openMenu({
      session: launched(),
      grants: { ...ALL, runWrite: false, runAdmin: false },
    })
    expect(within(menu).queryByRole('menuitem', { name: 'Rename…' })).toBeNull()
    expect(within(menu).queryByRole('menuitem', { name: 'Archive' })).toBeNull()
    expect(within(menu).queryByRole('menuitem', { name: /Delete/ })).toBeNull()
  })

  it('offers rename and archive to a writer, and delete only to an administrator', async () => {
    const { menu } = await openMenu({
      session: launched(),
      grants: { ...ALL, runAdmin: false },
    })
    expect(item(menu, 'Rename…')).toBeInTheDocument()
    expect(item(menu, 'Archive')).toBeInTheDocument()
    expect(within(menu).queryByRole('menuitem', { name: /Delete/ })).toBeNull()
  })

  it('offers no transcript to a person who may not read the session’s run', async () => {
    const { menu } = await openMenu({
      session: launched(),
      grants: { ...ALL, runRead: false },
    })
    expect(
      within(menu).queryByRole('menuitem', { name: 'Copy transcript' }),
    ).toBeNull()
    expect(item(menu, 'Copy link')).toBeInTheDocument()
  })
})

// The terminal is a verb of the session: the menu and the palette, which lists the session's
// verbs, open it, for a session in a registered folder and for one in a folder
// of its own («A new folder for this session»).
describe('the session menu — the terminal', () => {
  afterEach(() => useTerminalDrawer.getState().setOpen('run-a', false))

  it('opens the terminal of a session in a folder of its own', async () => {
    const { user, menu } = await openMenu({
      session: launched({
        state: 'running',
        workspace_path: '/var/lib/olivares/session-workspaces/run-a',
      }),
    })
    await user.click(item(menu, /^Open terminal/))
    expect(useTerminalDrawer.getState().open['run-a']).toBe(true)
  })

  it('offers it for a session in a registered folder, and not without the terminal right', async () => {
    const inFolder = launched({
      state: 'running',
      workspace_ref: 'ws-demo',
      workspace_path: '/srv/work/demo',
    })
    const first = await openMenu({ session: inFolder })
    expect(item(first.menu, /^Open terminal/)).toBeInTheDocument()
    first.unmount()
    auth.can = (permission: string) => permission !== 'sessions:terminal:write'
    const { menu } = await openMenu({ session: inFolder })
    expect(
      within(menu).queryByRole('menuitem', { name: /^Open terminal/ }),
    ).toBeNull()
  })
})

describe('the session menu — rename', () => {
  it('stores the new name on the server', async () => {
    ops.rename.mockResolvedValue(run({ name: 'release prep' }))
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Rename…'))
    const dialog = await screen.findByRole('dialog')
    const field = within(dialog).getByRole('textbox', { name: 'Name' })
    expect(field).toHaveValue('nightly')
    await user.clear(field)
    await user.type(field, '  release prep {Enter}')
    await waitFor(() =>
      expect(ops.rename).toHaveBeenCalledWith('run-a', 'release prep', {
        tenant: 'tnt-demo',
      }),
    )
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('says why when the engine refuses the name, and keeps the dialog', async () => {
    const { ApiError } = await import('@/lib/api/errors')
    ops.rename.mockRejectedValue(
      new ApiError(400, 'bad_request', 'the name is too long'),
    )
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Rename…'))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(toasts.error).toHaveBeenCalledWith('the name is too long'),
    )
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  // A rename paused offline goes to the tenant it was saved in: the tenant travels in
  // the mutation's variables, not in the closure react-query refreshes on a render.
  it('keeps the tenant a paused rename was saved in across a switch', async () => {
    ops.rename.mockResolvedValue(run({ name: 'release prep' }))
    const user = userEvent.setup()
    const session = launched()
    const view = renderIntel(<Harness session={session} />)
    await user.click(screen.getByRole('button', { name: 'Actions' }))
    await user.click(item(screen.getByRole('menu'), 'Rename…'))
    const dialog = await screen.findByRole('dialog')
    const field = within(dialog).getByRole('textbox', { name: 'Name' })
    await user.clear(field)
    onlineManager.setOnline(false)
    try {
      await user.type(field, 'release prep{Enter}')
      expect(ops.rename).not.toHaveBeenCalled()

      auth.activeTenant = 'tnt-other'
      view.rerender(<Harness session={session} />)
      act(() => onlineManager.setOnline(true))

      await waitFor(() =>
        expect(ops.rename).toHaveBeenCalledWith('run-a', 'release prep', {
          tenant: 'tnt-demo',
        }),
      )
    } finally {
      onlineManager.setOnline(true)
    }
  })
})

describe('the session menu — regenerate title', () => {
  it('cuts the title again in the style chosen, and remembers the style', async () => {
    ops.generateTitle.mockResolvedValue(run({ title: 'Refactor the auth…' }))
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Regenerate title'))
    // The style already kept is the one marked.
    expect(
      await screen.findByRole('menuitemradio', { name: 'Normal' }),
    ).toBeChecked()
    await chooseTitleStyle(user, 'Short')
    await waitFor(() =>
      expect(ops.generateTitle).toHaveBeenCalledWith(
        'run-a',
        {
          style: 'short',
        },
        { tenant: 'tnt-demo' },
      ),
    )
    expect(usePreferencesStore.getState().titleStyle).toBe('short')
  })

  it('asks again when the style that is already kept is chosen again', async () => {
    ops.generateTitle.mockResolvedValue(run({ title: 'Plan' }))
    usePreferencesStore.setState({ titleStyle: 'long' })
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Regenerate title'))
    await chooseTitleStyle(user, 'Long')
    await waitFor(() =>
      expect(ops.generateTitle).toHaveBeenCalledWith(
        'run-a',
        {
          style: 'long',
        },
        { tenant: 'tnt-demo' },
      ),
    )
  })

  it('says why the engine declined, in the engine’s words', async () => {
    const { ApiError } = await import('@/lib/api/errors')
    ops.generateTitle.mockRejectedValue(
      new ApiError(409, 'conflict', 'this session has no message with words'),
    )
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Regenerate title'))
    await chooseTitleStyle(user, 'Short')
    await waitFor(() =>
      expect(toasts.error).toHaveBeenCalledWith(
        'this session has no message with words',
      ),
    )
  })

  it('is left out for a session whose tool keeps its record another way', async () => {
    // The engine reads the first message from Claude Code's and Codex's own records
    // only; for an OpenCode session the item could only fail.
    const opencode = await openMenu({
      session: launched({
        provider_driver: 'opencode',
        reads_conversation: false,
        reads_agent_transcripts: false,
      }),
    })
    expect(
      within(opencode.menu).queryByRole('menuitem', {
        name: 'Regenerate title',
      }),
    ).toBeNull()
    opencode.unmount()
    const codex = await openMenu({
      session: launched({
        provider_driver: 'codex',
        reads_conversation: true,
        reads_agent_transcripts: false,
      }),
    })
    expect(
      within(codex.menu).getByRole('menuitem', { name: 'Regenerate title' }),
    ).toBeInTheDocument()
  })

  it('is left out without the write permission or without the output permission', async () => {
    const readOnly = await openMenu({
      session: launched(),
      grants: { ...ALL, runWrite: false },
    })
    expect(
      within(readOnly.menu).queryByRole('menuitem', {
        name: 'Regenerate title',
      }),
    ).toBeNull()
    readOnly.unmount()
    // The title is cut from the conversation: the engine asks for output read as well.
    auth.can = (permission) => permission !== 'sessions:output:read'
    const noOutput = await openMenu({ session: launched() })
    expect(
      within(noOutput.menu).queryByRole('menuitem', {
        name: 'Regenerate title',
      }),
    ).toBeNull()
  })
})

describe('the session menu — pin and archive', () => {
  it('pins and unpins through the caller', async () => {
    const onTogglePin = vi.fn()
    const { user, menu } = await openMenu({
      session: launched(),
      pinned: true,
      onTogglePin,
    })
    await user.click(item(menu, /Unpin/))
    expect(onTogglePin).toHaveBeenCalledTimes(1)
  })

  // The key beside Pin is the one that pins now: the person's own from Settings › Keyboard.
  it("shows the person's own key beside a menu item after they change it", async () => {
    const { menu } = await openMenu({
      session: launched(),
      onTogglePin: vi.fn(),
    })
    const keys = () =>
      Array.from(
        item(menu, /^Pin/).querySelectorAll('kbd'),
        (kbd) => kbd.textContent,
      )
    expect(keys()).toEqual(['P'])
    act(() => void setKeyOverride('rail.pin|railFocused', 'Alt+p'))
    expect(keys()).toEqual(['Alt', 'P'])
  })

  it('archives a session, and brings an archived one back', async () => {
    ops.archive.mockResolvedValue(run({ archived_at: '2026-10-21T12:00:00Z' }))
    const first = await openMenu({ session: launched() })
    await first.user.click(item(first.menu, 'Archive'))
    await waitFor(() =>
      expect(ops.archive).toHaveBeenCalledWith('run-a', { tenant: 'tnt-demo' }),
    )
    await waitFor(() =>
      expect(toasts.success).toHaveBeenCalledWith(
        'Archived "nightly"',
        expect.objectContaining({ duration: 5000 }),
      ),
    )
    first.unmount()

    ops.unarchive.mockResolvedValue(run())
    const second = await openMenu({
      session: launched({ archived_at: '2026-10-21T12:00:00Z' }),
    })
    await second.user.click(item(second.menu, 'Unarchive'))
    await waitFor(() =>
      expect(ops.unarchive).toHaveBeenCalledWith('run-a', {
        tenant: 'tnt-demo',
      }),
    )
  })

  const ARCHIVED = '2026-10-21T12:00:00Z'

  /** Archives the session and returns the notice's Undo action. */
  async function archiveAndGetUndo() {
    ops.archive.mockResolvedValue(run({ archived_at: ARCHIVED }))
    ops.unarchive.mockResolvedValue(run())
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Archive'))
    await waitFor(() => expect(toasts.success).toHaveBeenCalled())
    const [, options] = toasts.success.mock.calls.at(-1) as [
      string,
      { duration: number; action: { label: ReactNode; onClick: () => void } },
    ]
    return options
  }

  it('offers Undo on the archive for 5 seconds, and Undo brings it back', async () => {
    const options = await archiveAndGetUndo()
    expect(options.duration).toBe(5000)
    const label = labelNodes(options.action.label)
    // The first child is exactly «Undo», and the keys that do the same follow it.
    expect(label.firstChild?.textContent).toBe('Undo')
    expect(label.firstElementChild).toHaveAttribute('data-slot', 'command-keys')
    expect(label.childNodes).toHaveLength(2)
    ops.getRun.mockResolvedValue(run({ archived_at: ARCHIVED }))
    // The notice outlives a switch of organization: Undo still brings back the session it
    // archived, in the organization it lives in.
    auth.activeTenant = 'tnt-other'
    options.action.onClick()
    await waitFor(() =>
      expect(ops.unarchive).toHaveBeenCalledWith('run-a', {
        tenant: 'tnt-demo',
      }),
    )
    expect(ops.getRun).toHaveBeenCalledWith('run-a', { tenant: 'tnt-demo' })
  })

  it('refuses Undo, and overwrites nothing, when the session changed meanwhile', async () => {
    const options = await archiveAndGetUndo()
    // Another device brought it back and archived it again: not the archive this notice made.
    ops.getRun.mockResolvedValue(run({ archived_at: '2026-10-21T12:00:09Z' }))
    options.action.onClick()
    await waitFor(() =>
      expect(toasts.warning).toHaveBeenCalledWith(
        'This session changed; nothing was undone',
      ),
    )
    expect(ops.unarchive).not.toHaveBeenCalled()
  })

  it('gives focus back to the list once an archived row has left it', async () => {
    // The row leaves the list only when the list is read again, after the menu closed:
    // focus that fell to the page then goes to the list, by the row's address.
    let answer = (_: RunDTO) => {}
    ops.archive.mockReturnValue(
      new Promise<RunDTO>((resolve) => {
        answer = resolve
      }),
    )
    const returnFocus = vi.fn()
    const { user, menu } = await openMenu({
      session: launched(),
      returnFocus,
    })
    await user.click(item(menu, 'Archive'))
    // The row the menu gave focus back to is gone by the time the engine answers.
    ;(document.activeElement as HTMLElement | null)?.blur()
    answer(run({ archived_at: '2026-10-21T12:00:00Z' }))
    await waitFor(() => expect(returnFocus).toHaveBeenCalledWith('run:run-a'))
  })
})

describe('the session menu — copy', () => {
  it('copies a link that opens this session', async () => {
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Copy link'))
    await waitFor(async () =>
      expect(await copied()).toBe(
        `${window.location.origin}/sessions?session=run%3Arun-a`,
      ),
    )
  })

  it('copies the id the CLI and the API take: the run’s, not the tool’s own', async () => {
    const { user, menu } = await openMenu({
      session: launched({ claude_session_id: 'sess-tool-1' }),
    })
    await user.click(item(menu, 'Copy session id'))
    await waitFor(async () => expect(await copied()).toBe('run-a'))
  })

  it('copies an observed session’s own reference, as it has no run', async () => {
    const { user, menu } = await openMenu({ session: observed })
    await user.click(item(menu, 'Copy session id'))
    await waitFor(async () => expect(await copied()).toBe('sess-o'))
  })

  it('says how many transcript records it could not read, instead of plain Copied', async () => {
    ops.messages.mockResolvedValue({
      driver: 'claude',
      transcript: 'read',
      total: 1,
      unreadable: 2,
      items: [{ id: 1, role: 'user', first_line: 'hi', text: 'hi' }],
    })
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Copy transcript'))
    await waitFor(() =>
      expect(toasts.success).toHaveBeenCalledWith(
        'Copied. 2 records of the transcript could not be read and are not in it.',
      ),
    )
    expect(await copied()).toBe('You:\nhi\n')
  })

  it('copies a message a page cut at 64 KiB whole, read again by id', async () => {
    const page = {
      driver: 'claude',
      transcript: 'read',
      total: 2,
      items: [
        {
          id: 1,
          role: 'user',
          first_line: 'log',
          text: 'log [...]',
          clipped: true,
        },
        { id: 2, role: 'assistant', first_line: 'ok', text: 'ok' },
      ],
    }
    ops.messages.mockImplementation(async (_ref: string, q: { id?: number }) =>
      q.id === 1
        ? {
            ...page,
            items: [
              { id: 1, role: 'user', first_line: 'log', text: 'log whole' },
            ],
          }
        : page,
    )
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Copy transcript'))
    await waitFor(() => expect(toasts.success).toHaveBeenCalled())
    expect(toasts.warning).not.toHaveBeenCalled()
    expect(ops.messages).toHaveBeenCalledWith('run-a', { id: 1 })
    expect(await copied()).toBe('You:\nlog whole\n\nClaude Code:\nok\n')
  })

  it('says which messages stay cut at 64 KiB, instead of plain Copied', async () => {
    ops.messages.mockResolvedValue({
      driver: 'claude',
      transcript: 'read',
      total: 2,
      items: [
        {
          id: 1,
          role: 'user',
          first_line: 'log',
          text: 'log [...]',
          clipped: true,
        },
        { id: 2, role: 'assistant', first_line: 'ok', text: 'ok' },
      ],
    })
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Copy transcript'))
    await waitFor(() =>
      expect(toasts.warning).toHaveBeenCalledWith(
        'Some messages are longer than 64 KiB and were cut short in the copy; each one ends in [...].',
      ),
    )
    expect(await copied()).toBe('You:\nlog [...]\n\nClaude Code:\nok\n')
  })

  it('refuses a transcript whose next page is the page it just read', async () => {
    ops.messages.mockResolvedValue({
      driver: 'claude',
      transcript: 'read',
      total: 2,
      items: [{ id: 1, role: 'user', first_line: 'a', text: 'a' }],
      next: '1',
    })
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Copy transcript'))
    await waitFor(() =>
      expect(toasts.error).toHaveBeenCalledWith(
        'The transcript changed while it was being copied. Try again.',
      ),
    )
    expect(ops.messages).toHaveBeenCalledTimes(2)
    expect(await copied()).toBe('')
  })

  it('refuses to copy first lines when the engine sent no whole texts', async () => {
    // An engine that ignores `text=1` answers the index: pasting it as the transcript
    // would be a shorter conversation that says it is the whole one.
    ops.messages.mockResolvedValue({
      driver: 'claude',
      transcript: 'read',
      total: 1,
      items: [{ id: 1, role: 'user', first_line: 'fix it' }],
    })
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Copy transcript'))
    await waitFor(() =>
      expect(toasts.error).toHaveBeenCalledWith(
        'The engine sent only the first line of each message, so the transcript was not copied.',
      ),
    )
    expect(await copied()).toBe('')
  })

  it('refuses a transcript that stops being readable after its first page', async () => {
    ops.messages
      .mockResolvedValueOnce({
        driver: 'claude',
        transcript: 'read',
        total: 2,
        items: [{ id: 1, role: 'user', first_line: 'a', text: 'a' }],
        next: '1',
      })
      .mockResolvedValueOnce({
        driver: 'claude',
        transcript: 'missing',
        total: 0,
        items: [],
      })
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Copy transcript'))
    await waitFor(() =>
      expect(toasts.error).toHaveBeenCalledWith(
        'The transcript changed while it was being copied. Try again.',
      ),
    )
    expect(await copied()).toBe('')
  })

  it('copies the whole transcript as text, every page of it', async () => {
    ops.messages
      .mockResolvedValueOnce({
        driver: 'claude',
        transcript: 'read',
        total: 3,
        items: [
          { id: 1, role: 'user', first_line: 'fix it', text: 'fix it' },
          {
            id: 2,
            role: 'assistant',
            first_line: 'Done.',
            text: 'Done.\nTwo files.',
          },
        ],
        next: '2',
      })
      .mockResolvedValueOnce({
        driver: 'claude',
        transcript: 'read',
        total: 3,
        items: [{ id: 3, role: 'user', first_line: 'thanks', text: 'thanks' }],
      })
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Copy transcript'))
    await waitFor(async () =>
      expect(await copied()).toBe(
        'You:\nfix it\n\nClaude Code:\nDone.\nTwo files.\n\nYou:\nthanks\n',
      ),
    )
    expect(ops.messages).toHaveBeenNthCalledWith(1, 'run-a', {
      role: 'all',
      order: 'asc',
      text: 1,
      limit: 50,
      cursor: undefined,
    })
    expect(ops.messages).toHaveBeenNthCalledWith(2, 'run-a', {
      role: 'all',
      order: 'asc',
      text: 1,
      limit: 50,
      cursor: '2',
    })
  })

  it('says so when the tool has written no transcript, and copies nothing', async () => {
    ops.messages.mockResolvedValue({
      driver: 'claude',
      transcript: 'pending',
      total: 0,
      items: [],
    })
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Copy transcript'))
    await waitFor(() =>
      expect(toasts.error).toHaveBeenCalledWith(
        "This session's tool has not written a transcript to copy yet.",
      ),
    )
    expect(await copied()).toBe('')
  })

  it('exports the transcript as a Markdown file, each message under its heading', async () => {
    ops.messages.mockResolvedValue({
      driver: 'claude',
      transcript: 'read',
      total: 2,
      items: [
        { id: 1, role: 'user', first_line: 'hi', text: 'hi' },
        { id: 2, role: 'assistant', first_line: 'ok', text: 'ok' },
      ],
    })
    const files: Blob[] = []
    const made = vi.spyOn(URL, 'createObjectURL').mockImplementation((file) => {
      files.push(file as Blob)
      return 'blob:export'
    })
    const revoked = vi
      .spyOn(URL, 'revokeObjectURL')
      .mockImplementation(() => {})
    onTestFinished(() => {
      made.mockRestore()
      revoked.mockRestore()
    })
    let savedAs = ''
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(function (this: HTMLAnchorElement) {
        savedAs = this.download
      })
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Export as Markdown'))
    await waitFor(() => expect(savedAs).toBe('nightly.md'))
    expect(files).toHaveLength(1)
    expect(files[0]!.type).toBe('text/markdown')
    expect(await files[0]!.text()).toBe(
      '## You\n\nhi\n\n## Claude Code\n\nok\n',
    )
    click.mockRestore()
  })
})

describe('the session menu — delete', () => {
  it('asks first, then cleans up and deletes a stopped session', async () => {
    ops.cleanup.mockResolvedValue(run({ state: 'cleaned' }))
    ops.deleteRun.mockResolvedValue({ deleted: true })
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Delete…'))
    const dialog = await screen.findByRole('dialog')
    expect(ops.deleteRun).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    await waitFor(() =>
      expect(ops.deleteRun).toHaveBeenCalledWith('run-a', {
        tenant: 'tnt-demo',
      }),
    )
    expect(ops.cleanup).toHaveBeenCalledWith('run-a', false, {
      tenant: 'tnt-demo',
    })
  })

  it('retries only the delete when the cleanup before it went through', async () => {
    // Released but not deleted: a second cleanup would be refused (state=cleaned), so
    // the retry must not ask for one.
    const { ApiError } = await import('@/lib/api/errors')
    ops.cleanup.mockResolvedValue(run({ state: 'cleaned' }))
    ops.deleteRun
      .mockRejectedValueOnce(new ApiError(500, 'internal', 'live rows remain'))
      .mockResolvedValueOnce({ deleted: true })
    const { user, menu } = await openMenu({ session: launched() })
    await user.click(item(menu, 'Delete…'))
    const dialog = await screen.findByRole('dialog')
    const confirm = within(dialog).getByRole('button', { name: 'Delete' })
    await user.click(confirm)
    await waitFor(() =>
      expect(toasts.error).toHaveBeenCalledWith('live rows remain'),
    )
    await user.click(confirm)
    await waitFor(() => expect(ops.deleteRun).toHaveBeenCalledTimes(2))
    expect(ops.cleanup).toHaveBeenCalledTimes(1)
  })

  it('does not offer Delete on a running session: it says to stop it first', async () => {
    const { menu } = await openMenu({ session: launched({ state: 'running' }) })
    const del = item(menu, /Delete/)
    expect(del).toHaveAttribute('aria-disabled', 'true')
    expect(del).toHaveTextContent('Stop it first')
  })
})

describe('conversation verbs offered by the palette and menu', () => {
  it('withholds unsupported transcript and title actions', async () => {
    const { menu } = await openMenu({
      session: launched({
        provider_driver: 'opencode',
        reads_conversation: false,
        reads_agent_transcripts: false,
      }),
    })
    for (const name of [
      'Copy transcript',
      'Export as Markdown',
      'Regenerate title',
    ]) {
      expect(within(menu).queryByRole('menuitem', { name })).toBeNull()
    }
    expect(
      within(menu).getByRole('menuitem', { name: 'Rename…' }),
    ).toBeVisible()
  })

  it('withholds transcript actions without output permission', async () => {
    auth.can = (permission) => permission !== 'sessions:output:read'
    const { menu } = await openMenu({ session: launched() })
    expect(
      within(menu).queryByRole('menuitem', { name: 'Copy transcript' }),
    ).toBeNull()
    expect(
      within(menu).queryByRole('menuitem', { name: 'Export as Markdown' }),
    ).toBeNull()
  })
})
