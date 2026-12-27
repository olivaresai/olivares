// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The setup wizard is three steps — install a tool, sign it in, start a session —
// and nothing in it is blocked behind a step-up or demands optional work.
import { FEATURE_EXTENSIONS } from '@/features/extensions'
import { preferenceStorage } from '@/lib/preference-storage'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const editionCards = vi.hoisted(() => ({
  panels: [] as {
    id: string
    permission: string
    Component: () => ReactNode
  }[],
}))
vi.mock('@/features/extensions', async (original) => {
  const real = await original<typeof import('@/features/extensions')>()
  return {
    ...real,
    PANEL_EXTENSIONS: {
      ...real.PANEL_EXTENSIONS,
      get onboardingCards() {
        return editionCards.panels
      },
    },
  }
})

const business = FEATURE_EXTENSIONS.some((view) => view.id === 'finops')
const auth = vi.hoisted(() => ({
  admin: true,
  activeTenant: null as string | null,
}))

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: () => auth.admin,
    isSuperadmin: auth.admin,
    activeTenant: auth.activeTenant,
  }),
}))
const navigate = vi.hoisted(() => vi.fn())
vi.mock('@tanstack/react-router', async () => ({
  ...(await import('@/test/fake-router')).fakeRouterModule(),
  useNavigate: () => navigate,
  // The policy page's Tabs strip consults useRouter; there is no RouterProvider here.
  useRouter: () => undefined,
}))
// One sign-in status per session tool the engine drives, so none answers undefined.
const status = vi.hoisted(() => ({
  claude: { driver: 'claude', installed: false, signed_in: false },
  codex: { driver: 'codex', installed: false, signed_in: false },
  antigravity: { driver: 'antigravity', installed: false, signed_in: false },
  grok: { driver: 'grok', installed: false, signed_in: false },
  opencode: { driver: 'opencode', installed: false, signed_in: false },
  'gemini-cli': { driver: 'gemini-cli', installed: false, signed_in: false },
  cursor: { driver: 'cursor', installed: false, signed_in: false },
}))
const launch = vi.hoisted(() => ({ launchSession: vi.fn() }))
vi.mock('@/features/agentops/session-launch', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  launchSession: launch.launchSession,
}))
// Tool and preset selection assumes the engine permits the offered presets.
vi.mock('@/features/agentops/permission-restriction', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  usePermissionRestriction: () => ({ allows: () => true }),
}))
vi.mock('@/features/first-hour/api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return {
    ...real,
    signInApi: {
      status: (d: keyof typeof status) => Promise.resolve(status[d]),
      start: vi.fn(),
      get: vi.fn(),
      code: vi.fn(),
      cancel: vi.fn(),
    },
  }
})

import { agentOpsApi } from '@/lib/api/sessions/api'
import { setEngineTools } from '@/lib/api/sessions/engine-tools'
import engineTools from '@/features/agentops/engine-tools.fixture.json'
import type { ResolveProviderSource } from '@/lib/api/sessions/types'
import { signInApi, type SessionTool } from '@/features/first-hour/api'
import { postureApi, type SecurityPosture } from '@/features/posture/api'
import {
  readinessOf,
  chooseTool,
} from '@/features/first-hour/readiness.fixture'
import { NewSessionDialog } from '@/features/first-hour/first-hour'
import { useModulesStore } from '@/stores/modules'
import type { Edition } from '@/components/ui/edition-note'
import { COST_VIEW } from '@/features/registry'
import { clientAtEdition, isRegistered } from '@/test/edition-tree'
import { viewById } from '@/features/navigation/model'
import { OnboardingView } from './onboarding-view'

const DISMISS_KEY = 'olivares.onboarding.dismissed'

/** The engine's answer: the tool runs on this key (refused at its last test, or not). */
function runsOnKey(
  driver: SessionTool,
  provider: ResolveProviderSource,
  refused = false,
) {
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
    readinessOf({ [driver]: { provider, refused } }),
  )
}

function wrap(ui: ReactNode, edition?: Edition) {
  const qc = edition
    ? clientAtEdition(edition)
    : new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

beforeEach(() => {
  editionCards.panels = []
  preferenceStorage.clear()
  useModulesStore.getState().setOff([])
  auth.admin = true
  auth.activeTenant = null
  for (const s of Object.values(status)) {
    s.installed = false
    s.signed_in = false
  }
  // What a tool runs on is the engine's answer (GET provider-profiles/readiness): its
  // own login once the stub says so; every other tool has nothing to run on yet.
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockImplementation(async () =>
    readinessOf(
      Object.fromEntries(
        Object.values(status)
          .filter((s) => s.installed && s.signed_in)
          .map((s) => [s.driver, 'own_login' as const]),
      ),
    ),
  )
  // The New session dialog also waits for the account list and the profiles behind it
  // (useProfileList); with them unstubbed it stays on its spinner. A fresh install has
  // no named accounts and no profiles.
  vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
    items: [],
    has_more: false,
  })
})

describe('the setup wizard', () => {
  it('is three steps, and a fresh install offers to install a tool', async () => {
    wrap(<OnboardingView />)
    expect(screen.getByText('Install an AI tool')).toBeInTheDocument()
    expect(screen.getByText('Sign in to it')).toBeInTheDocument()
    expect(screen.getByText('Start a session')).toBeInTheDocument()
    // Both cards, however their two status answers are batched into renders.
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: 'Install' })).toHaveLength(
        3,
      ),
    )
    expect(screen.queryByText(/step-up|AAL3|passkey/i)).not.toBeInTheDocument()
  })

  // A container without the image's seccomp profile starts no session: the guide says so before
  // the person reaches its third step.
  it('says first that no session can start here, with the setting that allows it', async () => {
    auth.activeTenant = 't1'
    vi.spyOn(postureApi, 'get').mockResolvedValue({
      confinement: {
        available: ['native'],
        folder: { mode: 'landlock', abi: 7, reason: '' },
        launches_refused: false,
        mounts: {
          state: 'unanswered',
          reason: 'operation not permitted',
          remedy: 'start the container with the seccomp profile',
        },
      },
    } as SecurityPosture)
    wrap(<OnboardingView />)
    const notice = await screen.findByText(
      'Sessions cannot start on this server yet',
    )
    expect(
      screen.getByText(
        'To allow it: start the container with the seccomp profile.',
      ),
    ).toBeVisible()
    expect(
      notice.compareDocumentPosition(screen.getByText('Install an AI tool')) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
  })

  /**
   * ONE ORANGE PER FIRST SCREEN (the regression's console rule 2026-10-17): the
   * tool rows install in the secondary style. The setup guide is a settings page, and
   * settings carry no orange: its Start is secondary too.
   */
  it('installs every offered tool in the secondary style', async () => {
    wrap(<OnboardingView />)
    const installs = await screen.findAllByRole('button', { name: 'Install' })
    expect(installs.length).toBeGreaterThanOrEqual(2)
    for (const button of installs) {
      expect(button.className).not.toContain('bg-accent')
    }
  })

  it('has one secondary action on the current step, and closes the done ones', async () => {
    status.claude = { driver: 'claude', installed: true, signed_in: true }
    wrap(<OnboardingView />)
    const start = await screen.findByRole('button', { name: 'Start' })
    expect(start.className).not.toContain('bg-accent')
    expect(
      screen.getByRole('region', { name: 'Start a session' }),
    ).toHaveAttribute('aria-current', 'step')
    // The done steps say what they did, with no action left in them.
    const install = screen.getByRole('region', {
      name: 'Install an AI tool',
    })
    expect(install).not.toHaveAttribute('aria-current')
    expect(within(install).getByText('Claude Code')).toBeVisible()
    expect(within(install).getByRole('img', { name: 'Done' })).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Install' })).toBeNull()
    expect(screen.queryByRole('button', { name: /^Sign in/ })).toBeNull()
  })

  it('shows the progress as a meter, the current step open and the later ones closed', async () => {
    wrap(<OnboardingView />)
    expect(
      await screen.findByRole('meter', { name: '0 of 3 done' }),
    ).toHaveAttribute('aria-valuenow', '0')
    expect(
      screen.getByRole('region', { name: 'Install an AI tool' }),
    ).toHaveAttribute('aria-current', 'step')
    for (const name of ['Sign in to it', 'Start a session']) {
      const later = screen.getByRole('region', { name })
      expect(later).not.toHaveAttribute('aria-current')
      expect(within(later).queryByRole('button')).toBeNull()
      expect(within(later).queryByRole('textbox')).toBeNull()
    }
  })

  // The 26.10.0 wizard showed seven steps, three of them behind a passkey, for a
  // workspace that already existed, a second administrator, a source and a
  // managed-settings policy. None of that is needed for the first session.
  it('asks only for what the first session needs; the rest are optional links', async () => {
    const { container } = wrap(<OnboardingView />, 'business')
    expect(await screen.findByText('0 of 3 done')).toBeInTheDocument()
    expect(
      screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent),
    ).toEqual([
      'Install an AI tool',
      'Sign in to it',
      'Start a session',
      'Next, when you need them',
    ])
    expect(container.textContent).not.toMatch(
      /first workspace|invite an administrator|first source|policy enforcement|managed-settings|provider profile|privileged read|audit ledger|step-up|\bAAL\d|passkey|security key|\bpending\b|of \d+ verified/i,
    )
    // The console links only to pages it carries: the Community console registers neither
    // the policy page nor Capabilities nor a cost view (edition folders), the full map does.
    for (const [name, href] of [
      ['Invite people', '/identity'],
      [
        'Connect an identity provider',
        '/settings?section=signIn#single-sign-on',
      ],
      ...(isRegistered('claudePolicy')
        ? [['Set policies', '/claude-policy?tab=managed-settings']]
        : []),
      ...(isRegistered('capabilities')
        ? [['Add MCP servers', '/capabilities?tab=servers']]
        : []),
      ...(COST_VIEW
        ? [
            [
              business ? 'Set budgets' : 'Budgets',
              business ? '/finops' : '/stored-budgets',
            ],
          ]
        : []),
    ])
      expect(screen.getByRole('link', { name })).toHaveAttribute('href', href)
  })

  // Single sign-on is Business: a Community or Engineer server is not told to connect an
  // identity provider it cannot use.
  it.each(['community', 'engineer'] as const)(
    'does not suggest an identity provider on %s',
    (edition) => {
      wrap(<OnboardingView />, edition)
      const next = screen.getByRole('region', {
        name: 'Next, when you need them',
      })
      expect(
        within(next).queryByRole('link', {
          name: 'Connect an identity provider',
        }),
      ).toBeNull()
      expect(
        within(next).getByRole('link', { name: 'Invite people' }),
      ).toHaveAttribute('href', '/identity')
    },
  )

  it('does not offer the Business budgets link on a Community server', () => {
    wrap(<OnboardingView />, 'community')
    const next = screen.getByRole('region', {
      name: 'Next, when you need them',
    })
    expect(
      within(next).queryByRole('link', {
        name: business ? 'Set budgets' : 'Budgets',
      }),
    ).toBeNull()
  })

  // A fresh install runs without Cost (finops), whose page then shows only "Cost is not
  // enabled on this installation": the wizard does not offer a page with nothing on it.
  it('does not offer a next step whose module is off', () => {
    useModulesStore.getState().setOff(['finops', 'claude-policy'])
    wrap(<OnboardingView />, 'business')
    const next = screen.getByRole('region', {
      name: 'Next, when you need them',
    })
    expect(
      within(next)
        .getAllByRole('link')
        .map((a) => a.textContent),
    ).toEqual([
      'Invite people',
      'Connect an identity provider',
      ...(isRegistered('capabilities') ? ['Add MCP servers'] : []),
    ])
  })

  // A key or a local model needs no Claude Code or Codex install first. Each link opens
  // the Providers form on that provider, which brings the person back here once the new
  // provider passes its test.
  it('offers an API key or a local model before any tool is installed', async () => {
    wrap(<OnboardingView />)
    const install = screen.getByRole('region', {
      name: 'Install an AI tool',
    })
    expect(
      await within(install).findByRole('link', { name: 'Add an API key' }),
    ).toHaveAttribute(
      'href',
      expect.stringMatching(/^\/providers\?add=anthropic&returnTo=/),
    )
    expect(
      within(install).getByRole('link', { name: 'Add a local model' }),
    ).toHaveAttribute(
      'href',
      expect.stringMatching(/^\/providers\?add=ollama&returnTo=/),
    )
  })

  it('offers the tool its own sign-in once it is installed', async () => {
    const user = userEvent.setup()
    status.claude = { driver: 'claude', installed: true, signed_in: false }
    wrap(<OnboardingView />)
    expect(
      await screen.findByRole('button', { name: 'Sign in with Claude' }),
    ).toBeInTheDocument()
    // acceptance,: the key form opens in the sheet, on the provider this tool runs
    // on — no page link, no reload.
    await user.click(
      screen.getByRole('button', { name: 'Use an API key instead' }),
    )
    expect(screen.getByText('Anthropic')).toBeInTheDocument()
    expect(screen.getByLabelText(/^API key/)).toHaveFocus()
    // A local model stays offered until a tool can start a session.
    expect(
      await screen.findByRole('link', { name: 'Add a local model' }),
    ).toHaveAttribute(
      'href',
      expect.stringMatching(/^\/providers\?add=ollama&/),
    )
  })

  it('names the key the engine will use when the tool is not signed in', async () => {
    status.claude = { driver: 'claude', installed: true, signed_in: false }
    runsOnKey('claude', {
      provider_ref: 'prv_a',
      kind: 'anthropic',
      display_name: 'Team key',
    })
    wrap(<OnboardingView />)
    expect(
      await screen.findByText('Uses your API key: Team key'),
    ).toBeInTheDocument()
    expect(
      await screen.findByRole('button', { name: 'Start' }),
    ).toBeInTheDocument()
  })

  // EU on RC10: a keyless local Ollama endpoint read "Uses your API key: EU local Ollama".
  it('names a local model server as one, not as an API key', async () => {
    status.codex = { driver: 'codex', installed: true, signed_in: false }
    runsOnKey('codex', {
      provider_ref: 'prv_local',
      kind: 'ollama',
      display_name: 'EU local Ollama',
    })
    wrap(<OnboardingView />)
    expect(
      await screen.findByText('Uses the local model server: EU local Ollama'),
    ).toBeInTheDocument()
    expect(screen.queryByText(/Uses your API key/)).toBeNull()
  })

  // acceptance: after the key test said "Refused", the wizard counted step 2 as done and the
  // row said "Uses your API key".
  it('says the key was refused, and does not count it as signed in', async () => {
    status.claude = { driver: 'claude', installed: true, signed_in: false }
    runsOnKey(
      'claude',
      {
        provider_ref: 'prv_a',
        kind: 'anthropic',
        display_name: 'Team key',
      },
      true,
    )
    wrap(<OnboardingView />)
    expect(
      await screen.findByText(
        'The API key Team key was refused. Replace it under Providers.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText('Uses your API key: Team key')).toBeNull()
    expect(screen.getByText('1 of 3 done')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Start' })).toBeNull()
  })

  // Root 19:15Z: a session that failed counted as "Start a session" done.
  it('waits while it reads what the tools run on, instead of saying none is ready', async () => {
    status.codex = { driver: 'codex', installed: true, signed_in: false }
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockImplementation(
      () => new Promise(() => {}),
    )
    wrap(<OnboardingView />)
    expect(
      await screen.findAllByRole('status', { name: /^Loading/ }),
    ).not.toHaveLength(0)
    expect(screen.queryByText(/of 3 done/)).toBeNull()
    expect(screen.queryByText('Install and sign in a tool first.')).toBeNull()
    expect(screen.queryByRole('link', { name: 'Add a local model' })).toBeNull()
  })

  it('counts a tool that can start a session as installed, whichever it is', async () => {
    // Claude Code and Codex are not installed; OpenCode runs on the local Ollama.
    runsOnKey('opencode', {
      provider_ref: 'prv_ollama',
      kind: 'ollama',
    })
    wrap(<OnboardingView />)
    expect(await screen.findByText('2 of 3 done')).toBeInTheDocument()
    expect(screen.queryByText('Install a tool first.')).toBeNull()
    // Something can start a session: no other way to run one is offered.
    expect(screen.queryByRole('link', { name: 'Add a local model' })).toBeNull()
  })

  // A session tool the engine lists beyond the ones whose sign-in the guide
  // relays makes the install step done with no tool to name: the step says its
  // own sentence then, never an empty line.
  it('says its own sentence when the tool that can start has no card here', async () => {
    setEngineTools([
      ...engineTools.tools,
      {
        key: 'later-tool',
        name: 'Later Tool',
        name_stem: 'later',
        vendor: 'later',
        monogram: 'LT',
        color: '#5B6B7B',
        session: true,
        bindings: [],
        assigned_skill_kinds: [],
      },
    ])
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({ 'later-tool': 'own_login' }),
    )
    wrap(<OnboardingView />)
    expect(await screen.findByText('2 of 3 done')).toBeInTheDocument()
    const install = screen.getByRole('region', {
      name: 'Install an AI tool',
    })
    expect(
      within(install).getByText(
        'Olivares runs the official Claude Code, Antigravity, or OpenCode on this server. One is enough.',
      ),
    ).toBeVisible()
  })

  // The step named "Claude Code or Codex" while its cards offered Claude Code, Antigravity
  // and OpenCode: the sentence names the tools the step offers, as their cards name them.
  it('names in its sentence the tools the install step offers', async () => {
    wrap(<OnboardingView />)
    const install = screen.getByRole('region', {
      name: 'Install an AI tool',
    })
    expect(
      within(install).getByText(
        'Olivares runs the official Claude Code, Antigravity, or OpenCode on this server. One is enough.',
      ),
    ).toBeVisible()
    for (const tool of ['claude', 'antigravity', 'opencode'])
      expect(await within(install).findByTestId(`tool-${tool}`)).toBeVisible()
    expect(within(install).queryByText(/Codex/)).toBeNull()
  })

  // A status that could not be read is unknown, never "no": no card says Not installed
  // or offers Install over a tool that may already be there; each says its read failed.
  it('says neither Not installed nor Install when the tool status cannot be read', async () => {
    const toolStatus = vi
      .spyOn(signInApi, 'status')
      .mockRejectedValue(new Error('engine unreachable'))
    wrap(<OnboardingView />)
    const install = screen.getByRole('region', {
      name: 'Install an AI tool',
    })
    expect(
      await within(install).findAllByText(
        /The tool's status could not be read\./,
      ),
    ).toHaveLength(3)
    expect(screen.queryByText('Not installed')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Install' })).toBeNull()
    expect(
      within(install).getAllByRole('button', { name: 'Try again' }),
    ).toHaveLength(3)
    toolStatus.mockRestore()
  })

  it.each([
    ['opencode', 'ok'],
    ['grok', 'ok'],
    ['opencode', 'refused'],
    ['grok', 'refused'],
  ] as const)(
    'shows installed %s while its provider is checked, then reports %s readiness',
    async (driver, probeState) => {
      const toolStatus = vi
        .spyOn(signInApi, 'status')
        .mockImplementation(async (tool) => ({
          driver: tool,
          installed: tool === driver,
          signed_in: false,
        }))
      let finishCheck!: () => void
      const checking = new Promise<void>((resolve) => {
        finishCheck = resolve
      })
      vi.spyOn(agentOpsApi, 'toolsReadiness').mockImplementation(async () => {
        await checking
        return readinessOf({
          [driver]: {
            provider: {
              provider_ref: 'prv_local',
              kind: 'ollama',
              display_name: 'Local model',
            },
            refused: probeState === 'refused',
          },
        })
      })
      wrap(<OnboardingView />)
      const install = screen.getByRole('region', {
        name: 'Install an AI tool',
      })
      // The install step is done: it names the tool it found.
      expect(
        await within(install).findByText(
          driver === 'grok' ? 'Grok Build' : 'OpenCode',
        ),
      ).toBeInTheDocument()
      expect(screen.queryByText('Install a tool first.')).toBeNull()
      expect(screen.queryByRole('button', { name: 'Start' })).toBeNull()
      finishCheck()
      const ready = probeState === 'ok'
      expect(
        await screen.findByText(`${ready ? 2 : 1} of 3 done`),
      ).toBeInTheDocument()
      const signIn = screen.getByRole('region', { name: 'Sign in to it' })
      if (ready) {
        expect(
          within(signIn).getByText('Uses the local model server: Local model'),
        ).toBeInTheDocument()
        expect(
          screen.getByRole('button', { name: 'Start' }),
        ).toBeInTheDocument()
      } else {
        // The sign-in step is still the current one: its card says why.
        expect(within(signIn).getByTestId(`tool-${driver}`)).toBeInTheDocument()
        expect(
          within(signIn).getByText(/Local model was refused/),
        ).toBeInTheDocument()
        expect(screen.queryByRole('button', { name: 'Start' })).toBeNull()
      }
      toolStatus.mockRestore()
    },
  )

  it('does not count a failed session as started', async () => {
    status.codex = { driver: 'codex', installed: true, signed_in: true }
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [{ run_ref: 'r1', state: 'failed' }],
      has_more: false,
    } as never)
    wrap(<OnboardingView />)
    expect(await screen.findByText('2 of 3 done')).toBeInTheDocument()
  })

  it('starts a session once a tool is signed in', async () => {
    const user = userEvent.setup()
    status.codex = { driver: 'codex', installed: true, signed_in: true }
    wrap(<OnboardingView />)
    expect(
      await screen.findByRole('button', { name: 'Start' }),
    ).toBeInTheDocument()
    // The folder is chosen, not typed or defaulted: Start waits for the choice.
    const folder = await screen.findByRole('combobox', { name: 'Folder' })
    expect(folder).toHaveTextContent('Choose a folder')
    expect(screen.queryByRole('textbox', { name: 'Folder' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Start' })).toBeDisabled()
    await user.click(folder)
    await user.click(
      await screen.findByRole('option', {
        name: 'A new folder for this session',
      }),
    )
    expect(screen.getByRole('button', { name: 'Start' })).toBeEnabled()
    expect(
      screen.getByLabelText('First message (optional)'),
    ).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Add an API key' })).toBeNull()
  })

  it('lists the optional areas as links, not pending steps', () => {
    wrap(<OnboardingView />)
    expect(screen.getByRole('link', { name: 'Invite people' })).toHaveAttribute(
      'href',
      '/identity',
    )
    expect(screen.queryByText(/pending/i)).not.toBeInTheDocument()
  })

  it('is forbidden to a non-administrator', () => {
    auth.admin = false
    wrap(<OnboardingView />)
    expect(screen.queryByText('Install an AI tool')).not.toBeInTheDocument()
  })

  it('remembers Dismiss and opens again', async () => {
    const user = userEvent.setup()
    wrap(<OnboardingView />)
    await user.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(preferenceStorage.getItem(DISMISS_KEY)).toBe('true')
    await user.click(
      screen.getByRole('button', { name: 'Open the setup guide' }),
    )
    expect(preferenceStorage.getItem(DISMISS_KEY)).toBeNull()
    expect(screen.getByText('Install an AI tool')).toBeInTheDocument()
  })
})

// 09 IP journey: with Claude Code ready and Codex refused, the open New session
// dialog asked GET resolve for Codex about 1,700 times and never showed its form.
// A refused tool is asked again when the form mounts its query, and that refetch
// put the dialog back to loading, which unmounted the form: one request per round
// trip. It waits only for the first answer, now one read for every tool.
describe('the New session dialog', () => {
  it('shows the form with one tool ready and asks again at most once', async () => {
    status.claude = { driver: 'claude', installed: true, signed_in: true }
    const preview = vi.mocked(agentOpsApi.toolsReadiness)
    const before = preview.mock.calls.length
    wrap(<NewSessionDialog open onOpenChange={() => {}} />)
    expect(
      await screen.findByRole('button', { name: 'Start session' }),
    ).toBeInTheDocument()
    await new Promise((r) => setTimeout(r, 300))
    const asked = preview.mock.calls.length - before
    await new Promise((r) => setTimeout(r, 300))
    expect(preview.mock.calls.length - before).toBe(asked)
    // One read answers every tool the engine drives: at most the first and one refetch.
    expect(asked).toBeLessThanOrEqual(2)
    expect(
      screen.getByRole('button', { name: 'Start session' }),
    ).toBeInTheDocument()
  })
})

// acceptance: the simple dialog had the presets and no tool choice, so Grok Build or OpenCode
// could not be started from it. Every tool the engine drives is offered; one that cannot
// start says why, in the engine's own sentence; the presets are the same for every tool.
describe('the New session dialog: tool and preset', () => {
  // Root, 09b capture review: three "Install X first" lines showed at once. Only the
  // chosen tool's reason shows, with the way to AI tools; Start waits for a ready tool.
  it('offers every tool; the chosen one that cannot start says why, once', async () => {
    const user = userEvent.setup()
    status.claude = { driver: 'claude', installed: true, signed_in: true }
    wrap(<NewSessionDialog open onOpenChange={() => {}} />)
    const tool = await screen.findByRole('radiogroup', { name: 'Tool' })
    expect(
      within(tool).getByRole('radio', { name: 'Claude Code' }),
    ).toBeChecked()
    const options = within(tool).getAllByRole('radio')
    // The 1.0 launch order; Gemini CLI is retired from New session (Antigravity replaced it).
    expect(options).toHaveLength(12)
    ;[
      'Claude Code',
      'Antigravity',
      'OpenCode',
      'Kimi Code',
      'Codex',
      'Grok Build',
      'Qwen Code',
      'Mistral Vibe',
      'Cursor CLI',
      'Muse Code',
      'GLM Agent',
      'GitHub Copilot',
    ].forEach((name, i) => expect(options[i]).toHaveAccessibleName(name))
    expect(screen.queryByText(/nothing to run on yet/)).toBeNull()
    await chooseTool(user, 'Grok Build')
    expect(screen.getAllByText(/nothing to run on yet/)).toHaveLength(1)
    expect(
      screen.getByText('Grok Build has nothing to run on yet.'),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Open AI tools' }),
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Start session' })).toBeDisabled()
  })

  it('has one expander: Advanced launch options is inside More options', async () => {
    const user = userEvent.setup()
    status.claude = { driver: 'claude', installed: true, signed_in: true }
    const onAdvanced = vi.fn()
    wrap(
      <NewSessionDialog open onOpenChange={() => {}} onAdvanced={onAdvanced} />,
    )
    await screen.findByRole('button', { name: 'Start session' })
    expect(
      screen.queryByRole('button', { name: 'Advanced launch options' }),
    ).toBeNull()
    await user.click(screen.getByRole('button', { name: 'More options' }))
    await user.click(
      screen.getByRole('button', { name: 'Advanced launch options' }),
    )
    expect(onAdvanced).toHaveBeenCalled()
  })

  it('a ready Grok Build is picked and starts with the chosen preset', async () => {
    const user = userEvent.setup()
    vi.mocked(agentOpsApi.toolsReadiness).mockResolvedValue(
      readinessOf({ claude: 'own_login', grok: 'own_login' }),
    )
    launch.launchSession.mockResolvedValue({ run_ref: 'run_g' })
    wrap(<NewSessionDialog open onOpenChange={() => {}} />)
    await chooseTool(user, 'Grok Build')
    await user.click(
      screen.getByRole('combobox', { name: 'What the agent may do' }),
    )
    await user.click(await screen.findByRole('option', { name: 'Read only' }))
    await user.click(screen.getByRole('combobox', { name: 'Folder' }))
    await user.click(
      await screen.findByRole('option', {
        name: 'A new folder for this session',
      }),
    )
    await user.click(screen.getByRole('button', { name: 'Start session' }))
    expect(launch.launchSession).toHaveBeenCalledWith(
      expect.objectContaining({
        quick: expect.objectContaining({
          driver: 'grok',
          permission: 'readOnly',
        }),
      }),
      expect.objectContaining({
        signal: expect.any(AbortSignal),
        dispatchGuard: expect.any(Function),
      }),
    )
    // SC 59 item 2: the new session opens on its conversation, also on a phone.
    await waitFor(() =>
      expect(navigate).toHaveBeenCalledWith({
        to: '/sessions',
        search: { session: 'run:run_g', pane: 'narrative' },
      }),
    )
  })
})

// WEB and ID on 09b: a refused tool (409, nothing to run on yet) was asked again at
// every mount, each answer a console error. A tool with nothing to run on is data in
// the one readiness answer now: a remount asks that one read again, never once per tool.
describe('a tool with nothing to run on yet', () => {
  it('is part of one read per mount, through remounts', async () => {
    status.claude = { driver: 'claude', installed: true, signed_in: true }
    status.codex = { driver: 'codex', installed: true, signed_in: false }
    const readiness = vi.mocked(agentOpsApi.toolsReadiness)
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const mount = () =>
      render(
        <QueryClientProvider client={qc}>
          <NewSessionDialog open onOpenChange={() => {}} />
        </QueryClientProvider>,
      )
    const before = readiness.mock.calls.length
    const first = mount()
    expect(
      await screen.findByRole('button', { name: 'Start session' }),
    ).toBeInTheDocument()
    first.unmount()
    mount()
    expect(
      await screen.findByRole('button', { name: 'Start session' }),
    ).toBeInTheDocument()
    expect(readiness.mock.calls.length - before).toBeLessThanOrEqual(2)
  })
})

it('offers the edition setup checklist beside the shared first hour', async () => {
  editionCards.panels = [
    {
      id: 'setup-fixture',
      permission: 'system:admin',
      Component: () => <p>Edition setup fixture</p>,
    },
  ]
  wrap(<OnboardingView />)
  expect(await screen.findByText('Edition setup fixture')).toBeInTheDocument()
})

// V15 (dev): Settings › Setup is a progress meter over a boxed checklist, and it is the
// page of the console's own setup address, mounted in Settings, never a second copy.
describe('Settings › Setup: a progress meter and a boxed checklist', () => {
  const STEPS = ['Install an AI tool', 'Sign in to it', 'Start a session']

  it('holds the three steps as the rows of one boxed list, under the meter', async () => {
    wrap(<OnboardingView />)
    const meter = await screen.findByRole('meter', { name: '0 of 3 done' })
    const lists = STEPS.map((name) =>
      screen.getByRole('region', { name }).closest('[data-slot="boxed-list"]'),
    )
    expect(lists[0]).not.toBeNull()
    expect(new Set(lists).size).toBe(1)
    expect(
      lists[0]!.querySelectorAll('[data-slot="boxed-list-row"]'),
    ).toHaveLength(STEPS.length)
    // The meter comes before the list it counts.
    expect(
      meter.compareDocumentPosition(lists[0]!) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
  })

  it('moves the meter with the steps done', async () => {
    status.claude.installed = true
    status.claude.signed_in = true
    wrap(<OnboardingView />)
    expect(
      await screen.findByRole('meter', { name: '2 of 3 done' }),
    ).toHaveAttribute('aria-valuenow', '67')
  })

  // Settings mounts `viewById('onboarding').element()` for its Setup section
  // (app/pages/settings.tsx): that element is this page.
  it('is the page Settings mounts for its Setup section', async () => {
    wrap(<>{viewById('onboarding')!.element()}</>)
    expect(
      await screen.findByRole('meter', { name: '0 of 3 done' }),
    ).toBeInTheDocument()
    for (const name of STEPS)
      expect(screen.getByRole('region', { name })).toBeInTheDocument()
  })
})
