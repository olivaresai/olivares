// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The first screen before any session: one mark, one heading, one sentence and one next
// step, said to the person who stands there. Only a system administrator installs or
// signs in a tool; anyone else is told who gets it ready.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient, renderWithProviders } from '@/test/intel'

const auth = vi.hoisted(() => ({ superadmin: true }))
// Every right but opening AI tools (sessions:account:read): the composer's note then
// names who gets a tool ready.
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (permission: string) => permission !== 'sessions:account:read',
    isSuperadmin: auth.superadmin,
    activeTenant: 'tnt-a',
  }),
}))
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  useRouterState: () => '',
  useRouter: () => undefined,
}))
const installed = vi.hoisted(() => ({ claude: false }))
vi.mock('./api', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  signInApi: {
    status: (driver: string) =>
      Promise.resolve({
        driver,
        installed: driver === 'claude' && installed.claude,
        signed_in: false,
      }),
  },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import { providersApi } from '@/features/providers/api'
import { http } from '@/lib/api'
import { NetworkError } from '@/lib/api/errors'
import { preferenceStorage } from '@/lib/preference-storage'
import { useTenantStore } from '@/stores/tenant'
import engineTools from '@/features/agentops/engine-tools.fixture.json'
import { setEngineTools } from '@/lib/api/sessions/engine-tools'
import { EngineToolsComing } from '@/lib/api/sessions/engine-tools-coming'
import { NewSessionDialog, WorkStart } from './first-hour'
import { firstHourKeys, sessionTools } from './api'
import { readinessOf } from './readiness.fixture'

const INSTALL_SENTENCE =
  'Olivares runs the official Claude Code on this server.'

beforeEach(() => {
  vi.restoreAllMocks()
  auth.superadmin = true
  installed.claude = false
  useTenantStore.setState({ activeTenant: 'tnt-a' })
  vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
    items: [],
    has_more: false,
  } as Awaited<ReturnType<typeof agentOpsApi.listRuns>>)
  vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue({
    items: [],
    has_more: false,
  } as Awaited<ReturnType<typeof agentOpsApi.listWorkspaces>>)
  vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
    items: [],
    has_more: false,
  })
  // A person who reads no account of the organization reads their own (GET /mine).
  vi.spyOn(agentOpsApi, 'listOwnAccounts').mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'listFolderCandidates').mockResolvedValue({
    tools: [],
    folders: [],
  })
  vi.spyOn(providersApi, 'list').mockResolvedValue({
    items: [],
    has_more: false,
  } as Awaited<ReturnType<typeof providersApi.list>>)
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(readinessOf({}))
})

describe('the first screen before any session', () => {
  it('sits under the brand mark: one heading and one sentence', async () => {
    renderWithProviders(<WorkStart />)
    const heading = await screen.findByRole('heading', {
      name: 'What should we work on?',
    })
    const mark = heading.parentElement?.previousElementSibling
    expect(mark?.tagName.toLowerCase()).toBe('svg')
    expect(mark).toHaveAttribute('aria-hidden', 'true')
    expect(screen.getAllByRole('heading')).toHaveLength(1)
  })

  // The empty state's face as the approved empty Sessions draws it (CONCEPT 5, A2): the
  // brand mark at 64 px in the text color, no tile, then the title and the one sentence at
  // the state page's own steps.
  it('draws the state page: the 64 px mark, then the title and the sentence', async () => {
    renderWithProviders(<WorkStart />)
    const heading = await screen.findByRole('heading', {
      name: 'What should we work on?',
    })
    const mark = heading.parentElement?.previousElementSibling
    expect(mark).toHaveClass('size-16', 'text-text')
    expect(
      mark?.parentElement?.querySelector('[data-slot=state-tile]'),
    ).toBeNull()
    expect(heading).toHaveClass('font-extrabold')
    expect(await screen.findByText(INSTALL_SENTENCE)).toHaveClass('text-body-l')
  })

  // The empty state's one action is a pill (CONCEPT 5, the state page's `btn pill`).
  it('makes Start, its one primary, a pill once a tool is ready', async () => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ claude: 'own_login' }),
    )
    renderWithProviders(<WorkStart />)
    const start = await screen.findByRole('button', { name: 'Start session' })
    expect(start).toHaveClass('rounded-full')
  })

  it('makes Install on the card, the one primary before a tool is installed, a pill', async () => {
    renderWithProviders(<WorkStart />)
    const card = await screen.findByTestId('tool-claude')
    expect(
      await within(card).findByRole('button', { name: 'Install' }),
    ).toHaveClass('rounded-full')
  })

  it('makes Sign in on the card, the one primary once the tool is installed, a pill', async () => {
    installed.claude = true
    renderWithProviders(<WorkStart />)
    const card = await screen.findByTestId('tool-claude')
    expect(
      await within(card).findByRole('button', { name: 'Sign in with Claude' }),
    ).toHaveClass('rounded-full')
  })

  // The empty first screen asks one question, and its sentence names the two answers
  // the composer holds: a folder, or none.
  it('asks one question when a tool is ready, and names its two answers', async () => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ claude: 'own_login' }),
    )
    renderWithProviders(<WorkStart />)
    await screen.findByRole('button', { name: 'Start session' })
    expect(
      screen.getByRole('heading', { name: 'What should we work on?' }),
    ).toBeVisible()
    expect(screen.getAllByRole('heading')).toHaveLength(1)
    expect(
      screen.getByText('Choose a folder, or start without one.'),
    ).toBeVisible()
    expect(screen.queryByTestId('tool-claude')).toBeNull()
  })

  it('describes the disabled Start by the one sentence that says what to do first', async () => {
    renderWithProviders(<WorkStart />)
    expect(await screen.findByTestId('tool-claude')).toBeVisible()
    expect(screen.getByText(INSTALL_SENTENCE)).toBeVisible()
    const start = await screen.findByRole('button', { name: 'Start session' })
    expect(start).toBeDisabled()
    expect(start).toHaveAccessibleDescription(
      new RegExp(`^${INSTALL_SENTENCE.replace(/\./g, '\\.')}`),
    )
  })

  // A person with an API key or a model on this server needs no subscription: this screen,
  // the first one after setup, says so before anything is installed, as the checklist does.
  it('offers an API key or a local model beside Install, until a tool can start', async () => {
    const first = renderWithProviders(<WorkStart />)
    expect(await screen.findByTestId('tool-claude')).toBeVisible()
    expect(
      screen.getByRole('link', { name: 'Add an API key' }),
    ).toHaveAttribute(
      'href',
      expect.stringMatching(/^\/providers\?add=anthropic&returnTo=/),
    )
    expect(
      screen.getByRole('link', { name: 'Add a local model' }),
    ).toHaveAttribute(
      'href',
      expect.stringMatching(/^\/providers\?add=ollama&returnTo=/),
    )
    first.unmount()
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ claude: 'own_login' }),
    )
    renderWithProviders(<WorkStart />)
    await screen.findByRole('button', { name: 'Start session' })
    expect(screen.queryByRole('link', { name: 'Add a local model' })).toBeNull()
  })

  it('does not offer someone who cannot install a tool an Install; the composer says who gets it ready', async () => {
    auth.superadmin = false
    renderWithProviders(<WorkStart />)
    const start = await screen.findByRole('button', { name: 'Start session' })
    expect(start).toBeDisabled()
    expect(screen.queryByTestId('tool-claude')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Install' })).toBeNull()
    expect(screen.queryByRole('link', { name: 'Add a local model' })).toBeNull()
    expect(screen.queryByText(INSTALL_SENTENCE)).toBeNull()
    expect(
      screen.getByText(/Ask an administrator to get it ready\./),
    ).toBeVisible()
    expect(start).toHaveAccessibleDescription(
      /^Claude Code has nothing to run on yet\./,
    )
  })

  it('says the folders the tools already worked in in one line under the composer, the list behind Review', async () => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ claude: 'own_login' }),
    )
    vi.spyOn(agentOpsApi, 'listFolderCandidates').mockResolvedValue({
      tools: [{ tool: 'claude', name: 'Claude Code', readable: true }],
      folders: [
        {
          path: '/srv/work/api',
          tool: 'claude',
          last_used: new Date().toISOString(),
          conversations: 4,
          preselected: true,
        },
      ],
    })
    const create = vi.spyOn(agentOpsApi, 'createWorkspace')
    renderWithProviders(<WorkStart />)
    expect(
      await screen.findByText('1 folder your tools already worked in.'),
    ).toBeVisible()
    const review = screen.getByRole('button', { name: 'Review' })
    expect(
      screen.queryByRole('group', { name: 'Bring your folders' }),
    ).toBeNull()
    expect(screen.getAllByRole('heading')).toHaveLength(1)
    const composer = screen.getByRole('textbox', {
      name: 'First message (optional)',
    })
    expect(
      composer.compareDocumentPosition(review) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
    await userEvent.setup().click(review)
    const dialog = await screen.findByRole('dialog', {
      name: 'Bring your folders',
    })
    expect(
      within(dialog).getByRole('checkbox', {
        name: 'Register /srv/work/api (Claude Code)',
      }),
    ).toBeChecked()
    expect(create).not.toHaveBeenCalled()
  })

  it('says nothing about folders when the tools worked in none', async () => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ claude: 'own_login' }),
    )
    renderWithProviders(<WorkStart />)
    await screen.findByRole('button', { name: 'Start session' })
    expect(screen.queryByText(/your tools already worked in/)).toBeNull()
    expect(screen.queryByRole('button', { name: 'Review' })).toBeNull()
  })

  it('says the folders could not be read, with Retry, when the read fails', async () => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ claude: 'own_login' }),
    )
    const read = vi
      .spyOn(agentOpsApi, 'listFolderCandidates')
      .mockRejectedValue(new NetworkError('down'))
    renderWithProviders(<WorkStart />)
    expect(
      await screen.findByText("Could not look for your tools' folders."),
    ).toBeVisible()
    expect(screen.queryByText(/your tools already worked in/)).toBeNull()
    expect(read).toHaveBeenCalledTimes(1)
    await userEvent.setup().click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(read).toHaveBeenCalledTimes(2))
  })

  it('holds a loading line, never a bare spinner, while the engine says which tools can start', async () => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockReturnValue(
      new Promise(() => {}),
    )
    renderWithProviders(<WorkStart />)
    expect(await screen.findByRole('status')).toHaveTextContent('Loading…')
  })
})

// dev row 2: a fresh install offers the person's existing projects and recent
// conversations during first run, each skippable. The conversations are the ones the
// palette's import reads (Claude Code and Codex, a managed account or this server's
// own login); Review opens that same import.
describe('the conversations the tools already had', () => {
  const candidates = (n: number) => ({
    items: Array.from({ length: n }, (_, i) => ({
      provider_profile_ref: '',
      conversation_id: `conv-${i}`,
      folder: '/srv/work/api',
      title: `Conversation ${i}`,
      modified: new Date().toISOString(),
    })),
  })

  beforeEach(() => {
    preferenceStorage.removeItem('olivares.bring-conversations.skipped')
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ claude: 'own_login' }),
    )
  })

  it('offers them in one line under the composer; Review opens the import', async () => {
    const get = vi.spyOn(http, 'get').mockResolvedValue(candidates(2))
    const onImport = vi.fn()
    renderWithProviders(<WorkStart onImport={onImport} />)
    expect(
      await screen.findByText('2 recent conversations your tools already had.'),
    ).toBeVisible()
    expect(get).toHaveBeenCalledWith(
      '/v1/m/sessions/conversation-candidates',
      expect.objectContaining({ tenant: 'tnt-a' }),
    )
    expect(screen.getAllByRole('heading')).toHaveLength(1)
    await userEvent
      .setup()
      .click(screen.getByRole('button', { name: 'Review' }))
    expect(onImport).toHaveBeenCalledTimes(1)
  })

  it('is skipped with Not now, and stays skipped', async () => {
    vi.spyOn(http, 'get').mockResolvedValue(candidates(1))
    const first = renderWithProviders(<WorkStart onImport={() => {}} />)
    expect(
      await screen.findByText('1 recent conversation your tools already had.'),
    ).toBeVisible()
    await userEvent
      .setup()
      .click(screen.getByRole('button', { name: 'Not now' }))
    expect(screen.queryByText(/recent conversation/)).toBeNull()
    first.unmount()
    renderWithProviders(<WorkStart onImport={() => {}} />)
    await screen.findByRole('button', { name: 'Start session' })
    expect(screen.queryByText(/recent conversation/)).toBeNull()
  })

  it('says nothing, and reads nothing, for someone who cannot import', async () => {
    const get = vi.spyOn(http, 'get').mockResolvedValue(candidates(3))
    renderWithProviders(<WorkStart />)
    await screen.findByRole('button', { name: 'Start session' })
    expect(screen.queryByText(/recent conversation/)).toBeNull()
    expect(get).not.toHaveBeenCalledWith(
      '/v1/m/sessions/conversation-candidates',
      expect.anything(),
    )
  })

  it('keeps both first-run skips with the person', () => {
    for (const key of [
      'olivares.bring-folders.skipped',
      'olivares.bring-conversations.skipped',
    ]) {
      preferenceStorage.setItem(key, 'true')
      expect(preferenceStorage.getItem(key)).toBe('true')
      preferenceStorage.removeItem(key)
    }
  })

  it('says nothing when the tools had none', async () => {
    vi.spyOn(http, 'get').mockResolvedValue(candidates(0))
    renderWithProviders(<WorkStart onImport={() => {}} />)
    await screen.findByRole('button', { name: 'Start session' })
    expect(screen.queryByText(/recent conversation/)).toBeNull()
  })
})

// Everything a new server needs is said in order, each step a link to its page: the tool
// alone does not start a session (olivares).
describe('what a new server still needs', () => {
  const list = () =>
    screen.findByRole('list', { name: 'Before the first session' })

  it.each([
    ['the start composer', () => <WorkStart />],
    [
      'the New session dialog',
      () => <NewSessionDialog open onOpenChange={() => {}} />,
    ],
  ])('names the tool, the model and the folder in %s', async (_, view) => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf(
        Object.fromEntries(
          sessionTools().map((driver) => [
            driver,
            { code: 'tool_not_installed', message: 'not installed' },
          ]),
        ),
      ),
    )
    renderWithProviders(view())
    const steps = within(await list()).getAllByRole('listitem')
    expect(
      steps.map((step) => {
        const link = within(step).getByRole('link')
        return [link.textContent, link.getAttribute('href')]
      }),
    ).toEqual([
      ['Install a tool', '/agent-tools'],
      ['Connect it to a model', '/providers'],
      ['Add a folder (optional)', '/workspace'],
    ])
    expect(steps[2]).toHaveTextContent(/write access to it.*SELinux/)
    expect(within(await list()).queryByText('Done')).toBeNull()
  })

  it('marks the tool done once one is installed', async () => {
    renderWithProviders(<WorkStart />)
    const [tool, model] = within(await list()).getAllByRole('listitem')
    expect(within(tool).getByText('Done')).toBeVisible()
    expect(within(model).queryByText('Done')).toBeNull()
  })

  it('goes once a tool can start, and is not drawn for someone who cannot take the steps', async () => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ claude: 'own_login' }),
    )
    const ready = renderWithProviders(<WorkStart />)
    await screen.findByText('Choose a folder, or start without one.')
    expect(
      screen.queryByRole('list', { name: 'Before the first session' }),
    ).toBeNull()
    ready.unmount()
    auth.superadmin = false
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(readinessOf({}))
    renderWithProviders(<WorkStart />)
    await screen.findByText(/Ask an administrator to get it ready\./)
    expect(
      screen.queryByRole('list', { name: 'Before the first session' }),
    ).toBeNull()
  })
})

// The shell paints before the engine's tool table is here (engine-tools-coming.ts), and the
// readiness answer can come first: every list of tools is then empty, and an empty list
// says «no tool» only once the table has been read.
describe("while the engine's tool table is on its way", () => {
  const NO_TOOL = 'Install and sign in a tool first.'
  const at = (coming: boolean, view: ReactElement) => (
    <EngineToolsComing.Provider value={coming}>
      {view}
    </EngineToolsComing.Provider>
  )
  // The readiness answer is held from the first render, the table is not.
  const answered = (answers: Parameters<typeof readinessOf>[0]) => {
    const queryClient = createTestQueryClient()
    queryClient.setQueryData(
      firstHourKeys.readiness('tnt-a'),
      readinessOf(answers),
    )
    setEngineTools([])
    return { queryClient }
  }

  it('the first screen loads its composer and names no missing tool, then fills in', async () => {
    const { rerender } = renderWithProviders(
      at(true, <WorkStart />),
      answered({ claude: 'own_login' }),
    )
    expect(
      screen.getByRole('heading', { name: 'What should we work on?' }),
    ).toBeVisible()
    expect(screen.getByRole('status')).toHaveTextContent('Loading…')
    expect(screen.queryByText(NO_TOOL)).toBeNull()
    expect(screen.queryByText(INSTALL_SENTENCE)).toBeNull()
    expect(screen.queryByTestId('tool-claude')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Install' })).toBeNull()

    setEngineTools(engineTools.tools)
    rerender(at(false, <WorkStart />))
    expect(
      await screen.findByRole('button', { name: 'Start session' }),
    ).toBeVisible()
    expect(screen.queryByText(NO_TOOL)).toBeNull()
  })

  it('says that no tool is ready once the table is here and none is', async () => {
    const { rerender } = renderWithProviders(
      at(true, <WorkStart />),
      answered({}),
    )
    expect(screen.queryByTestId('tool-claude')).toBeNull()

    setEngineTools(engineTools.tools)
    rerender(at(false, <WorkStart />))
    expect(await screen.findByTestId('tool-claude')).toBeVisible()
  })

  it('the New session dialog loads, and offers no tool to install', async () => {
    renderWithProviders(
      at(true, <NewSessionDialog open onOpenChange={() => {}} />),
      answered({ claude: 'own_login' }),
    )
    expect(await screen.findByRole('status')).toHaveTextContent('Loading…')
    expect(screen.queryByRole('button', { name: 'Install' })).toBeNull()
    expect(screen.queryByText(NO_TOOL)).toBeNull()
  })
})

describe('the New session dialog with no tool ready', () => {
  it('tells someone who cannot install a tool who gets it ready, with no Install', async () => {
    auth.superadmin = false
    renderWithProviders(<NewSessionDialog open onOpenChange={() => {}} />)
    expect(
      await screen.findByText(/Ask an administrator to get it ready\./),
    ).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Install' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Start session' })).toBeDisabled()
  })

  it('holds a loading line while the engine says which tools can start', async () => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockReturnValue(
      new Promise(() => {}),
    )
    renderWithProviders(<NewSessionDialog open onOpenChange={() => {}} />)
    expect(await screen.findByRole('status')).toHaveTextContent('Loading…')
  })

  it('still offers a system administrator the tools to install', async () => {
    renderWithProviders(<NewSessionDialog open onOpenChange={() => {}} />)
    expect(
      await screen.findAllByRole('button', { name: 'Install' }),
    ).not.toHaveLength(0)
  })

  // The pill is the empty state's: a dialog's Start and its cards keep the button's shape.
  it('keeps the button shape: no pill in the dialog', async () => {
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ claude: 'own_login' }),
    )
    renderWithProviders(<NewSessionDialog open onOpenChange={() => {}} />)
    const start = await screen.findByRole('button', { name: 'Start session' })
    expect(start).not.toHaveClass('rounded-full')
  })
})
