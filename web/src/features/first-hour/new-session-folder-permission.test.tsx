// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// the regression: a folder can store the permission its sessions start under. The New session
// form offers it first; the person's own pick wins, and a Full default is offered only to
// someone who may run Full (the engine refuses anyone else).
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const auth = vi.hoisted(() => ({ runAdmin: true }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (permission: string) =>
      permission !== 'sessions:run:admin' || auth.runAdmin,
    isSuperadmin: true,
    activeTenant: 'tnt-a',
  }),
}))
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  useRouterState: () => '',
  useRouter: () => undefined,
}))
const launch = vi.hoisted(() => ({ launchSession: vi.fn() }))
vi.mock('@/features/agentops/session-launch', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  launchSession: launch.launchSession,
}))
vi.mock('./api', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  signInApi: {
    status: (driver: string) =>
      Promise.resolve({ driver, installed: true, signed_in: true }),
  },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import { ApiError } from '@/lib/api/errors'
import { toolName } from '@/lib/api/sessions/engine-tools'
import { orderedSessionTools } from './api'
import { readinessOf } from '@/features/first-hour/readiness.fixture'
import type { WorkspaceDTO } from '@/lib/api/sessions/types'
import { consoleApi } from '@/features/console/api'
import { providersApi } from '@/features/providers/api'
import {
  CLIENT_SETTING_DEFAULTS,
  useClientSettings,
} from '@/features/settings/preferences'
import { useTenantStore } from '@/stores/tenant'
import { StartSessionForm } from './first-hour'

function renderForm(
  folder: Partial<WorkspaceDTO>,
  composer = false,
  onAdvanced?: Parameters<typeof StartSessionForm>[0]['onAdvanced'],
) {
  vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
    items: [
      {
        run_ref: 'run_1',
        state: 'stopped',
        workspace_ref: 'ws_1',
        workspace_path: '/srv/work/repo',
      },
    ],
    has_more: false,
  } as Awaited<ReturnType<typeof agentOpsApi.listRuns>>)
  vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue({
    items: [
      {
        workspace_ref: 'ws_1',
        root_path: '/srv/work/repo',
        state: 'active',
        ...folder,
      },
    ],
    has_more: false,
  } as Awaited<ReturnType<typeof agentOpsApi.listWorkspaces>>)
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <StartSessionForm composer={composer} onAdvanced={onAdvanced} />
    </QueryClientProvider>,
  )
}

// The form's Start, or the composer's Start session.
const started = async () => {
  await userEvent.click(
    await screen.findByRole('button', { name: /^Start( session)?$/ }),
  )
  await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(1))
  return launch.launchSession.mock.calls[0][0].quick
}

beforeEach(() => {
  vi.restoreAllMocks()
  auth.runAdmin = true
  launch.launchSession.mockReset()
  launch.launchSession.mockResolvedValue({ run_ref: 'run_new' })
  useTenantStore.setState({ activeTenant: 'tnt-a' })
  vi.spyOn(providersApi, 'list').mockResolvedValue({
    items: [],
    has_more: false,
  } as Awaited<ReturnType<typeof providersApi.list>>)
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
    readinessOf({ claude: 'own_login' }),
  )
})

describe("a folder's default permission in the New session form", () => {
  // A folder granted to read starts a Read only session and no other: the engine refuses the
  // rest with folder_read_only, and the form says so and offers Read only in one click.
  it('offers Read only when the folder was granted to read', async () => {
    launch.launchSession.mockRejectedValueOnce(
      new ApiError(
        403,
        'folder_read_only',
        'you can read this folder but not change it',
      ),
    )
    renderForm({})
    expect(await started()).toMatchObject({ permission: 'editsAndCommands' })
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent(
      'You can read this folder but not change it. Start it Read only:',
    )
    await userEvent.click(
      within(alert).getByRole('button', { name: 'Read only' }),
    )
    await userEvent.click(
      await screen.findByRole('button', { name: /^Start( session)?$/ }),
    )
    await waitFor(() => expect(launch.launchSession).toHaveBeenCalledTimes(2))
    expect(launch.launchSession.mock.calls[1][0].quick).toMatchObject({
      permission: 'readOnly',
    })
  })

  it('starts under the folder default and says so', async () => {
    renderForm({ default_permission: 'supervised' })
    expect(
      await screen.findByText("Starts as Supervised, this folder's default."),
    ).toBeInTheDocument()
    expect(await started()).toMatchObject({
      workspace_ref: 'ws_1',
      permission: 'ask',
    })
  })

  it('starts under the usual default when the folder has none, and says nothing', async () => {
    renderForm({})
    await screen.findByRole('button', { name: 'Start' })
    expect(screen.queryByText(/this folder's default/)).toBeNull()
    expect(await started()).toMatchObject({ permission: 'editsAndCommands' })
  })

  it("lets the person's own pick win over the folder default", async () => {
    const user = userEvent.setup()
    renderForm({ default_permission: 'supervised' })
    const access = await screen.findByRole('combobox', {
      name: 'What the agent may do',
    })
    expect(access).toHaveTextContent('Supervised')
    await user.click(access)
    await user.click(await screen.findByRole('option', { name: 'Read only' }))
    expect(await started()).toMatchObject({ permission: 'readOnly' })
  })

  it('offers a Full default to someone who may run Full, and says it plainly', async () => {
    renderForm({ default_permission: 'full' })
    expect(
      await screen.findByText("Starts as Full, this folder's default."),
    ).toBeInTheDocument()
    expect(await started()).toMatchObject({ permission: 'full' })
  })

  it('never starts someone in Auto they may not run: the usual default applies', async () => {
    auth.runAdmin = false
    renderForm({ default_permission: 'auto' })
    await screen.findByRole('button', { name: 'Start' })
    expect(screen.queryByText(/this folder's default/)).toBeNull()
    expect(await started()).toMatchObject({ permission: 'editsAndCommands' })
  })

  it('never starts someone in Full they may not run: the usual default applies', async () => {
    auth.runAdmin = false
    renderForm({ default_permission: 'full' })
    await screen.findByRole('button', { name: 'Start' })
    expect(screen.queryByText(/this folder's default/)).toBeNull()
    expect(await started()).toMatchObject({ permission: 'editsAndCommands' })
  })
})

// V9: Settings › Permissions keeps the permission a person's new sessions start under.
// A folder's own stored permission is more specific and still wins; the person's pick
// in the form wins over both.
describe("a person's own default permission in the New session form", () => {
  beforeEach(() => {
    useClientSettings.setState({ ...CLIENT_SETTING_DEFAULTS })
  })

  it('starts under the person default and says so', async () => {
    useClientSettings.getState().setDefaultPermission('read-only')
    renderForm({})
    expect(
      await screen.findByText('Starts as Read only, your default.'),
    ).toBeInTheDocument()
    expect(await started()).toMatchObject({ permission: 'readOnly' })
  })

  it('starts the composer under it too', async () => {
    useClientSettings.getState().setDefaultPermission('supervised')
    renderForm({}, true)
    await screen.findByRole('button', { name: 'Start session' })
    expect(await started()).toMatchObject({ permission: 'ask' })
  })

  it("lets the folder's stored permission win over it", async () => {
    useClientSettings.getState().setDefaultPermission('read-only')
    renderForm({ default_permission: 'supervised' })
    expect(
      await screen.findByText("Starts as Supervised, this folder's default."),
    ).toBeInTheDocument()
    expect(screen.queryByText(/your default/)).toBeNull()
    expect(await started()).toMatchObject({ permission: 'ask' })
  })

  it("lets the person's pick in the form win over it", async () => {
    const user = userEvent.setup()
    useClientSettings.getState().setDefaultPermission('read-only')
    renderForm({})
    const access = await screen.findByRole('combobox', {
      name: 'What the agent may do',
    })
    expect(access).toHaveTextContent('Read only')
    await user.click(access)
    await user.click(await screen.findByRole('option', { name: 'Supervised' }))
    expect(await started()).toMatchObject({ permission: 'ask' })
  })

  it('never starts someone in a permission they may not run', async () => {
    auth.runAdmin = false
    useClientSettings.getState().setDefaultPermission('full')
    renderForm({})
    await screen.findByRole('button', { name: 'Start' })
    expect(screen.queryByText(/your default/)).toBeNull()
    expect(await started()).toMatchObject({ permission: 'editsAndCommands' })
  })

  it('says a Full default plainly to someone who may run it', async () => {
    useClientSettings.getState().setDefaultPermission('full')
    renderForm({})
    expect(
      await screen.findByText('Starts as Full, your default.'),
    ).toBeInTheDocument()
    expect(await started()).toMatchObject({ permission: 'full' })
  })

  it('ignores a stored default that is not one of the six', async () => {
    useClientSettings.getState().setDefaultPermission('nonsense')
    renderForm({})
    await screen.findByRole('button', { name: 'Start' })
    expect(screen.queryByText(/your default/)).toBeNull()
    expect(await started()).toMatchObject({ permission: 'editsAndCommands' })
  })
})

describe('the first view of the New session form', () => {
  it('shows the tool as marks, folder and access as one dropdown each, with Start across the form', async () => {
    renderForm({})
    // The tool is one segmented control of its marks (see the next case), not a dropdown.
    expect(
      within(await screen.findByRole('radiogroup', { name: 'Tool' })).getByRole(
        'radio',
        { name: 'Claude Code' },
      ),
    ).toBeChecked()
    expect(screen.queryByRole('combobox', { name: 'Tool' })).toBeNull()
    // The folder is the same dropdown in every state: no text with a Change folder link.
    expect(screen.getByRole('combobox', { name: 'Folder' })).toHaveTextContent(
      '/srv/work/repo',
    )
    expect(screen.queryByRole('button', { name: 'Change folder' })).toBeNull()
    // Access is on the first view with its current value, not behind More options.
    expect(
      screen.getByRole('combobox', { name: 'What the agent may do' }),
    ).toHaveTextContent('Edit files and run commands')
    expect(screen.getByRole('button', { name: 'Start' })).toHaveClass('w-full')
  })
})

describe('the tool segmented control of the New session form', () => {
  it('is one radio per session tool, each drawn with its real mark, primary tools first', async () => {
    // The form's order (orderedSessionTools): the launch order first (Claude Code,
    // Antigravity, OpenCode), the ACP Registry tools last. A tool that gains a session
    // driver gains its radio here.
    const NAMES = orderedSessionTools().map(toolName)
    expect(NAMES.slice(0, 3)).toEqual([
      'Claude Code',
      'Antigravity',
      'OpenCode',
    ])
    renderForm({})
    const group = await screen.findByRole('radiogroup', { name: 'Tool' })
    const radios = within(group).getAllByRole('radio')
    expect(radios).toHaveLength(NAMES.length)
    NAMES.forEach((name, i) => expect(radios[i]).toHaveAccessibleName(name))
    for (const radio of radios)
      expect(within(radio).getByTestId('tool-mark')).toBeInTheDocument()
    expect(
      within(group).getByRole('radio', { name: 'Claude Code' }),
    ).toBeChecked()
  })

  it('fits six tools on one row: marks only, the chosen tool also says its name', async () => {
    renderForm({})
    const group = await screen.findByRole('radiogroup', { name: 'Tool' })
    // One row that never wraps: the group is an inline flex of fixed-size marks.
    expect(group.className).toContain('inline-flex')
    expect(group.className).toContain('max-w-full')
    expect(group.className).not.toContain('flex-wrap')
    // Only the chosen tool's name is drawn, and not on a phone; the rest is for a reader.
    const drawn = (name: string) =>
      within(group)
        .getByRole('radio', { name })
        .querySelector('[data-tool-name]') as HTMLElement
    expect(drawn('Claude Code').className).toContain('max-sm:sr-only')
    expect(drawn('Claude Code').className).not.toMatch(/(^|\s)sr-only/)
    expect(drawn('Codex').className).toMatch(/(^|\s)sr-only/)
  })

  it('moves the choice with a click and with the arrow keys, and starts on the chosen tool', async () => {
    const user = userEvent.setup()
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ claude: 'own_login', antigravity: 'own_login' }),
    )
    renderForm({})
    const group = await screen.findByRole('radiogroup', { name: 'Tool' })
    await user.click(within(group).getByRole('radio', { name: 'Antigravity' }))
    expect(
      within(group).getByRole('radio', { name: 'Antigravity' }),
    ).toBeChecked()
    expect(
      within(group).getByRole('radio', { name: 'Claude Code' }),
    ).not.toBeChecked()
    await user.keyboard('{ArrowLeft}')
    expect(
      within(group).getByRole('radio', { name: 'Claude Code' }),
    ).toBeChecked()
    await user.keyboard('{ArrowRight}')
    expect(await started()).toMatchObject({ driver: 'antigravity' })
  })
})

describe('the permissions in the New session picker', () => {
  const openPicker = async () => {
    const user = userEvent.setup()
    await user.click(
      await screen.findByRole('combobox', { name: 'What the agent may do' }),
    )
    return { user, list: await screen.findByRole('listbox') }
  }

  it('lists the six permissions from the least to the most, and says what the chosen one does', async () => {
    renderForm({})
    const { user, list } = await openPicker()
    expect(
      within(list)
        .getAllByRole('option')
        .map((o) => o.textContent),
    ).toEqual([
      'Read only',
      'Supervised',
      'Auto-accept edits',
      'Edit files and run commands',
      'Auto',
      'Full',
    ])
    expect(
      within(list).getByRole('option', { name: 'Edit files and run commands' }),
    ).toHaveAttribute('aria-selected', 'true')
    // Full is shown plainly, in the warning style.
    expect(within(list).getByRole('option', { name: 'Full' })).toHaveClass(
      'text-warning',
    )
    await user.click(within(list).getByRole('option', { name: 'Supervised' }))
    expect(
      screen.getByRole('combobox', { name: 'What the agent may do' }),
    ).toHaveAccessibleDescription(
      'Asks before every action that is not a read.',
    )
  })

  it('offers Full and Auto only to someone who may run them', async () => {
    // Both let the tool act without a person approving each call; the engine refuses
    // them to anyone who does not run sessions as an administrator.
    auth.runAdmin = false
    renderForm({})
    const { list } = await openPicker()
    expect(within(list).queryByRole('option', { name: 'Full' })).toBeNull()
    expect(within(list).queryByRole('option', { name: 'Auto' })).toBeNull()
    expect(within(list).getAllByRole('option')).toHaveLength(4)
  })

  it('says a tool without an automatic mode will ask, in its own name', async () => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ codex: 'own_login' }),
    )
    renderForm({})
    const { user, list } = await openPicker()
    expect(screen.queryByText(/has no automatic mode/)).toBeNull()
    await user.click(within(list).getByRole('option', { name: 'Auto' }))
    expect(
      await screen.findByText(
        'Codex has no automatic mode: it will ask before each action.',
      ),
    ).toBeInTheDocument()
    expect(await started()).toMatchObject({
      driver: 'codex',
      permission: 'auto',
    })
  })

  it('says nothing of the kind for Claude Code, which has one', async () => {
    renderForm({})
    const { user, list } = await openPicker()
    await user.click(within(list).getByRole('option', { name: 'Auto' }))
    expect(screen.queryByText(/has no automatic mode/)).toBeNull()
    expect(await started()).toMatchObject({
      driver: 'claude',
      permission: 'auto',
    })
  })
})

describe('a worktree from the New session form', () => {
  it('starts on the current checkout unless the person asks for a new worktree', async () => {
    renderForm({})
    await screen.findByRole('button', { name: 'Start' })
    expect(await started()).not.toHaveProperty('worktree')
  })

  // dev V3: Settings › New sessions «Work on a new branch» is where the form starts.
  it('starts on a new worktree when the person made it their default', async () => {
    useClientSettings.setState({
      ...CLIENT_SETTING_DEFAULTS,
      defaultWorktree: true,
    })
    renderForm({})
    expect(
      await screen.findByRole('radio', { name: 'New worktree' }),
    ).toBeChecked()
    expect(await started()).toMatchObject({ worktree: true })
    useClientSettings.setState({ ...CLIENT_SETTING_DEFAULTS })
  })

  it('lets the person start on the current checkout over that default', async () => {
    const user = userEvent.setup()
    useClientSettings.setState({
      ...CLIENT_SETTING_DEFAULTS,
      defaultWorktree: true,
    })
    renderForm({})
    await user.click(
      await screen.findByRole('radio', { name: 'Current checkout' }),
    )
    expect(await started()).not.toHaveProperty('worktree')
    useClientSettings.setState({ ...CLIENT_SETTING_DEFAULTS })
  })

  it('starts on a new worktree, from the branch the person names', async () => {
    const user = userEvent.setup()
    renderForm({})
    await screen.findByRole('button', { name: 'Start' })
    await user.click(await screen.findByRole('radio', { name: 'New worktree' }))
    await user.type(
      await screen.findByRole('textbox', { name: 'Start from' }),
      'release-0.9',
    )
    expect(await started()).toMatchObject({
      worktree: true,
      worktreeFrom: 'release-0.9',
    })
  })

  it('offers the same choice from the composer pill', async () => {
    const user = userEvent.setup()
    renderForm({}, true)
    await user.click(
      await screen.findByRole('button', {
        name: /Working copy: Current checkout/,
      }),
    )
    await user.click(await screen.findByRole('radio', { name: 'New worktree' }))
    expect(
      await screen.findByRole('textbox', { name: 'Start from' }),
    ).toBeVisible()
    expect(
      screen.getByRole('button', { name: /Working copy: New worktree/ }),
    ).toBeVisible()
  })

  it("hands the composer's working copy to More options", async () => {
    const user = userEvent.setup()
    const onAdvanced = vi.fn()
    renderForm({}, true, onAdvanced)
    const moreOptions = async () => {
      await user.click(await screen.findByRole('button', { name: /^Folder: / }))
      await user.click(
        await screen.findByRole('menuitem', { name: 'More options' }),
      )
    }
    // The folder's checkout: More options opens on it, asking for no worktree.
    await moreOptions()
    expect(onAdvanced.mock.calls[0][0]).not.toHaveProperty('worktree')
    await user.click(
      screen.getByRole('button', { name: /Working copy: Current checkout/ }),
    )
    await user.click(await screen.findByRole('radio', { name: 'New worktree' }))
    await user.type(
      await screen.findByRole('textbox', { name: 'Start from' }),
      'release-0.9',
    )
    await user.keyboard('{Escape}')
    // A new worktree: More options opens on that one, not on the checkout.
    await moreOptions()
    expect(onAdvanced.mock.calls[1][0]).toMatchObject({
      workspaceRef: 'ws_1',
      worktree: true,
      worktreeFrom: 'release-0.9',
    })
  })

  it("hands the form's working copy to the advanced launch", async () => {
    const user = userEvent.setup()
    const onAdvanced = vi.fn()
    // More options lists the secrets and credentials a session may get.
    vi.spyOn(consoleApi, 'listSecrets').mockResolvedValue({
      sealer_available: true,
      secrets: [],
    } as Awaited<ReturnType<typeof consoleApi.listSecrets>>)
    renderForm({}, false, onAdvanced)
    await screen.findByRole('button', { name: 'Start' })
    await user.click(await screen.findByRole('radio', { name: 'New worktree' }))
    await user.click(screen.getByRole('button', { name: 'More options' }))
    await user.click(
      await screen.findByRole('button', { name: 'Advanced launch options' }),
    )
    // At the folder's current commit: the form names no start point.
    expect(onAdvanced.mock.calls[0][0]).toMatchObject({
      workspaceRef: 'ws_1',
      worktree: true,
    })
    expect(onAdvanced.mock.calls[0][0]).not.toHaveProperty('worktreeFrom')
  })
})

describe("the start composer's More options, held", () => {
  it('is reached by arrow key, says why, and opens nothing', async () => {
    const user = userEvent.setup()
    const onAdvanced = vi.fn()
    renderForm({}, true, onAdvanced)
    await user.click(await screen.findByRole('button', { name: /^Folder: / }))
    await user.click(
      await screen.findByRole('menuitemradio', { name: 'Another folder…' }),
    )
    await user.type(
      await screen.findByRole('textbox', { name: 'Folder' }),
      '/srv/work/new-place',
    )
    await user.click(screen.getByRole('button', { name: /^Folder: / }))
    const more = await screen.findByRole('menuitem', { name: /^More options/ })
    for (let i = 0; i < 10 && document.activeElement !== more; i++)
      await user.keyboard('{ArrowDown}')
    expect(more).toHaveFocus()
    expect(more).toHaveAttribute('aria-disabled', 'true')
    expect(more).toHaveTextContent(
      'Start here to keep the folder you typed, or pick it from the folder list to open more options.',
    )
    await user.keyboard('{Enter}')
    await user.keyboard(' ')
    await user.click(more)
    expect(onAdvanced).not.toHaveBeenCalled()
    expect(more).toBeVisible()
  })
})

describe('what the New session form hands to its More options', () => {
  it('the words, the folder and what the agent may do, from the form', async () => {
    const user = userEvent.setup()
    const onAdvanced = vi.fn()
    vi.spyOn(consoleApi, 'listSecrets').mockResolvedValue({
      sealer_available: true,
      secrets: [],
    } as Awaited<ReturnType<typeof consoleApi.listSecrets>>)
    renderForm({}, false, onAdvanced)
    await screen.findByRole('button', { name: 'Start' })
    await user.type(
      screen.getByRole('textbox', { name: 'First message (optional)' }),
      'look at the logs',
    )
    await user.click(
      screen.getByRole('combobox', { name: 'What the agent may do' }),
    )
    await user.click(await screen.findByRole('option', { name: 'Supervised' }))
    await user.click(screen.getByRole('button', { name: 'More options' }))
    await user.click(
      await screen.findByRole('button', { name: 'Advanced launch options' }),
    )
    expect(onAdvanced.mock.calls[0][0]).toMatchObject({
      message: 'look at the logs',
      workspaceRef: 'ws_1',
      permission: 'ask',
    })
  })

  it("the words, the folder and the folder's permission, from the composer", async () => {
    const user = userEvent.setup()
    const onAdvanced = vi.fn()
    renderForm({ default_permission: 'supervised' }, true, onAdvanced)
    await user.type(
      await screen.findByRole('textbox', { name: 'First message (optional)' }),
      'fix the build',
    )
    await user.click(await screen.findByRole('button', { name: /^Folder: / }))
    await user.click(
      await screen.findByRole('menuitem', { name: 'More options' }),
    )
    expect(onAdvanced.mock.calls[0][0]).toMatchObject({
      message: 'fix the build',
      workspaceRef: 'ws_1',
      permission: 'ask',
    })
  })
})

describe('what the agent may do, in the start composer', () => {
  it('says in one sentence what the session may do, under the composer', async () => {
    const user = userEvent.setup()
    renderForm({}, true)
    const pill = await screen.findByRole('button', {
      name: 'What the agent may do: Edit files and run commands',
    })
    const sentence = screen.getByText(
      'Reads, edits files and runs commands without asking. Other tools are refused.',
    )
    expect(pill).toHaveAccessibleDescription(sentence.textContent!)
    // Under the field and its pills.
    expect(
      pill.compareDocumentPosition(sentence) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
    await user.click(pill)
    await user.click(
      await screen.findByRole('menuitemradio', { name: 'Read only' }),
    )
    expect(
      screen.getByText('Reads and plans. Every change is refused.'),
    ).toBeVisible()
  })

  it('shows it on a pill and starts under the one the person picks', async () => {
    const user = userEvent.setup()
    renderForm({}, true)
    await user.click(
      await screen.findByRole('button', {
        name: 'What the agent may do: Edit files and run commands',
      }),
    )
    await user.click(
      await screen.findByRole('menuitemradio', { name: 'Supervised' }),
    )
    expect(
      screen.getByRole('button', { name: 'What the agent may do: Supervised' }),
    ).toBeVisible()
    expect(await started()).toMatchObject({ permission: 'ask' })
  })

  it('offers Full and Auto only to someone who may run them', async () => {
    auth.runAdmin = false
    const user = userEvent.setup()
    renderForm({}, true)
    await user.click(
      await screen.findByRole('button', { name: /^What the agent may do: / }),
    )
    expect(
      await screen.findByRole('menuitemradio', { name: 'Read only' }),
    ).toBeVisible()
    expect(screen.queryByRole('menuitemradio', { name: 'Full' })).toBeNull()
    expect(screen.queryByRole('menuitemradio', { name: 'Auto' })).toBeNull()
  })
})
