// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The install side of AI tools: review and approve an install, Detect and probe, the
// verification strength, read-only and busy reasons. Each tool's install form lives in its
// Install details sheet, behind the tool's menu (the profile rows are in
// agent-tools-profiles.test.tsx).
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import i18n from 'i18next'
import userEvent from '@testing-library/user-event'
import { beforeEach, expect, it, vi } from 'vitest'
import './i18n'
const { api, auth, toast, updates } = vi.hoisted(() => ({
  updates: { owner: vi.fn(), start: vi.fn() },
  api: {
    inventory: vi.fn(),
    pins: vi.fn().mockResolvedValue({ pins: [] }),
    pin: vi.fn().mockResolvedValue({ ok: true }),
    remove: vi.fn().mockResolvedValue({ ok: true }),
    providers: vi.fn(),
    plan: vi.fn(),
    install: vi.fn(),
    job: vi.fn(),
    detect: vi.fn(),
    modelServers: vi.fn(),
  },
  auth: {
    isSuperadmin: true,
    // These cases are about the install forms: the role reads no accounts or keys.
    can: (() => false) as (permission: string) => boolean,
    activeTenant: null as string | null,
    principal: { user_id: 'root' },
  },
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))
vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  agentToolsApi: api,
}))
vi.mock('./tool-updates-api', () => ({ toolUpdatesApi: updates }))
vi.mock('@/components/ui/toaster', () => ({ toast }))
// The profile rows read each tool's own sign-in status: Claude Code and Codex answer
// "installed, signed in".
const { signIn } = vi.hoisted(() => ({
  signIn: {
    status: vi.fn((driver: string) =>
      Promise.resolve({ driver, installed: true, signed_in: true }),
    ),
  },
}))
vi.mock('@/features/first-hour/api', async (orig) => ({
  ...((await orig()) as object),
  signInApi: signIn,
}))
import { agentOpsApi } from '@/lib/api/sessions/api'
import { consoleApi } from '@/features/console/api'
import { providersApi } from '@/features/providers/api'
import { readinessOf } from '@/features/first-hour/readiness.fixture'
import { http } from '@/lib/api/client'
import { http as apiHttp } from '@/lib/api'
import { ApiError } from '@/lib/api/errors'
import { useTenantStore } from '@/stores/tenant'
import { myVendorKeysApi } from '@/features/providers/my-vendor-keys-api'
import { AgentToolsView } from './agent-tools-view'
import { setEngineTools } from '@/lib/api/sessions/engine-tools'
import engineTools from '@/features/agentops/engine-tools.fixture.json'
import type { ProviderSnapshot } from './api'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

const snap = (driver: string): ProviderSnapshot => ({
  instance: driver,
  driver,
  default: true,
  config_dir: `/home/op/.${driver}`,
  state: 'ready',
  installed: true,
  version: `${driver}-cli 1.2.3`,
  limits: [],
  models: [],
  checked_at: '2026-10-09T10:00:00Z',
  source: `${driver} --version`,
})

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <AgentToolsView />
    </QueryClientProvider>,
  )
}

/** The tool's menu, then Install details: the sheet with its version form and Detect. */
async function openDetails(
  user: ReturnType<typeof userEvent.setup>,
  name: string,
) {
  await user.click(
    await screen.findByRole('button', { name: `Options for ${name}` }),
  )
  await user.click(
    await screen.findByRole('menuitem', { name: 'Install details' }),
  )
  return screen.findByRole('dialog', { name: new RegExp(name) })
}
it('lets native readiness finish before starting optional provider probes', async () => {
  const ready = readinessOf({ claude: 'own_login', codex: 'own_login' })
  let finish!: (value: typeof ready) => void
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockReturnValueOnce(
    new Promise<typeof ready>((resolve) => {
      finish = resolve
    }),
  )
  api.inventory.mockResolvedValue({
    drivers: ['claude', 'codex', 'grok'],
    inventory: {
      installed: [
        {
          driver: 'claude',
          version: '2.1.261',
          state: 'installed',
          executable: '/tools/claude/claude',
        },
      ],
      leftovers: [],
    },
    read_only: false,
    jobs: [],
  })
  mount()
  try {
    await waitFor(() => expect(signIn.status).toHaveBeenCalled())
    expect(api.providers).not.toHaveBeenCalled()
  } finally {
    finish(ready)
  }
  await waitFor(() => expect(api.providers).toHaveBeenCalledTimes(1))
})

it('lets the first native sign-in read finish before starting optional provider probes', async () => {
  const status = { driver: 'claude', installed: true, signed_in: true }
  let finish!: (value: typeof status) => void
  signIn.status.mockImplementation((driver: string) =>
    driver === 'claude'
      ? new Promise<typeof status>((resolve) => {
          finish = resolve
        })
      : Promise.resolve({
          driver,
          installed: true,
          signed_in: true,
        }),
  )
  api.inventory.mockResolvedValue({
    drivers: ['claude', 'codex', 'grok'],
    inventory: {
      installed: [
        {
          driver: 'claude',
          version: '2.1.261',
          state: 'installed',
          executable: '/tools/claude/claude',
        },
      ],
      leftovers: [],
    },
    read_only: false,
    jobs: [],
  })
  mount()
  try {
    await waitFor(() =>
      expect(signIn.status).toHaveBeenCalledWith(
        'claude',
        't1',
        expect.anything(),
      ),
    )
    expect(api.providers).not.toHaveBeenCalled()
  } finally {
    finish(status)
  }
  await waitFor(() => expect(api.providers).toHaveBeenCalledTimes(1))
})

it('keeps tool actions available while provider details refresh and fetches the completed snapshot', async () => {
  api.providers.mockResolvedValueOnce({ providers: [], refreshing: true })
  api.inventory.mockResolvedValue({
    drivers: ['claude'],
    inventory: {
      installed: [
        {
          driver: 'claude',
          version: '2.1.261',
          state: 'installed',
          executable: '/tools/claude/claude',
        },
      ],
      leftovers: [],
    },
    read_only: false,
    jobs: [],
  })
  mount()
  expect(
    await screen.findByRole('button', { name: 'Options for Claude Code' }),
  ).toBeEnabled()
  await waitFor(() => expect(api.providers).toHaveBeenCalledTimes(2), {
    timeout: 2500,
  })
})

// The skills client is the Skills folder's (Engineer), which the Community export
// withholds: no static import of it here. Where the tree holds it, its selection read is this
// mock; where it does not, nothing imports the module and the factory never runs.
const skillsSelection = vi.hoisted(() => vi.fn())
vi.mock('@/features/skills/api', async (orig) => {
  const real = (await orig()) as { skillsApi: object }
  return {
    ...real,
    skillsApi: { ...real.skillsApi, selection: skillsSelection },
  }
})

beforeEach(() => {
  vi.clearAllMocks()
  auth.isSuperadmin = true
  auth.can = () => false
  auth.activeTenant = null
  // This server installed the tools itself, so an update is its reviewed install.
  updates.owner.mockImplementation(async (driver: string) => ({
    driver,
    installed: true,
    owner: 'olivares',
    update_with: 'install',
    live_sessions: 0,
  }))
  api.pins.mockResolvedValue({ pins: [] })
  api.modelServers.mockResolvedValue({ servers: [] })
  vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue({
    items: [],
    has_more: false,
  })
  useTenantStore.setState({ activeTenant: 't1' })
  signIn.status.mockImplementation((driver: string) =>
    Promise.resolve({ driver, installed: true, signed_in: true }),
  )
  vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
    readinessOf({ claude: 'own_login', codex: 'own_login' }),
  )
  api.inventory.mockResolvedValue({
    drivers: ['claude', 'codex', 'grok'],
    inventory: { installed: [], leftovers: [] },
    read_only: false,
    jobs: [],
  })
  // Claude Code and Codex are on this server; Grok Build is not.
  api.providers.mockResolvedValue({
    providers: [snap('claude'), snap('codex')],
  })
  api.plan.mockResolvedValue({
    driver: 'claude',
    version: '2.1.261',
    digest: 'approved-digest',
    verification: 'openpgp',
    executable: '/tools/claude/claude',
  })
  api.install.mockResolvedValue({
    id: 'job1',
    state: 'running',
    driver: 'claude',
    version: '2.1.261',
    progress: 'downloading',
  })
  api.job.mockResolvedValue({
    id: 'job1',
    state: 'succeeded',
    driver: 'claude',
    version: '2.1.261',
    progress: 'placed',
  })
})
it('is headed AI tools, as the navigation names it', async () => {
  mount()
  expect(
    await screen.findByRole('heading', { name: 'AI tools' }),
  ).toBeInTheDocument()
})
// Each person signs in their own account of each tool on AI tools, in every edition: the
// shared-account control is Engineer's, the own account is not.
it('offers a person their own account on AI tools, whoever may also add accounts', async () => {
  auth.isSuperadmin = false
  auth.can = (p: string) =>
    p === 'sessions:account:read' ||
    p === 'sessions:own-account:write' ||
    p === 'sessions:account:write'
  // The write goes to the tenant the person acted in, the session's own (askedIn).
  auth.activeTenant = 't1'
  vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
    items: [],
    has_more: false,
  })
  const post = vi.spyOn(apiHttp, 'post').mockResolvedValue({
    account_ref: 'ppf_root',
    name: 'Mine',
    driver: 'claude',
    owner_id: 'root',
    state: 'active',
  })
  mount()
  const mine = await screen.findByRole('region', { name: 'Your accounts' })
  await userEvent.click(
    await within(mine).findByRole('button', { name: 'Create my account' }),
  )
  expect(post).toHaveBeenCalledWith(
    '/v1/m/sessions/provider-accounts/mine',
    { driver: 'claude' },
    expect.objectContaining({ tenant: 't1' }),
  )
  post.mockRestore()
})

// A person's own vendor keys have a tab on Providers. Who cannot open that page finds them here.
it('holds a person’s own vendor keys only where Providers does not open', async () => {
  auth.isSuperadmin = false
  auth.activeTenant = 't1'
  vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
    items: [],
    has_more: false,
  })
  const list = vi.spyOn(myVendorKeysApi, 'list').mockResolvedValue([])
  vi.spyOn(myVendorKeysApi, 'vendors').mockResolvedValue({
    items: [],
    custom_endpoints_allowed: false,
    policy: { allowed: true },
  })
  const holds = ['sessions:account:read', 'sessions:own-vendor-key:write']
  auth.can = (p: string) => holds.includes(p)
  const { unmount } = mount()
  expect(
    await screen.findByRole('region', { name: 'Your own keys' }),
  ).toBeInTheDocument()
  unmount()

  list.mockClear()
  auth.can = (p: string) => [...holds, 'sessions:provider:read'].includes(p)
  mount()
  await screen.findByRole('heading', { name: 'AI tools' })
  expect(screen.queryByRole('region', { name: 'Your own keys' })).toBeNull()
  expect(list).not.toHaveBeenCalled()
})

it('opens for a member who reads the accounts, and reads no host inventory', async () => {
  // Tools is a team member's place too: the accounts sessions run as (the API keys are
  // the Providers page beside it). The install side (inventory, versions, login probes,
  // sign-in) stays the deployment administrator's, and the page says so instead of
  // refusing the member.
  auth.isSuperadmin = false
  auth.can = (p: string) =>
    p === 'sessions:account:read' || p === 'sessions:provider:read'
  vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.spyOn(providersApi, 'list').mockResolvedValue({
    items: [],
    has_more: false,
  })
  mount()
  const section = await screen.findByRole('region', { name: 'Accounts' })
  expect(
    await within(section).findByText('No provider accounts', { exact: false }),
  ).toBeInTheDocument()
  // One page per concept: the keys and their verb are on Providers, not here again.
  expect(screen.queryByRole('heading', { name: 'API keys' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Add an API key' })).toBeNull()
  expect(providersApi.list).not.toHaveBeenCalled()
  expect(
    screen.getByText(
      'Sessions run as these accounts; the API keys are on Providers. A system administrator installs the tools and signs them in.',
    ),
  ).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull()
  expect(screen.queryByRole('textbox', { name: /source/i })).toBeNull()
  expect(api.inventory).not.toHaveBeenCalled()
  expect(api.providers).not.toHaveBeenCalled()
  expect(api.pins).not.toHaveBeenCalled()
  expect(agentOpsApi.toolsReadiness).not.toHaveBeenCalled()
})
it('previews the verified version before submitting the exact approval and reports the outcome', async () => {
  mount()
  const user = userEvent.setup()
  await openDetails(user, 'Claude Code')
  await user.click(
    await screen.findByRole('button', { name: /review claude code/i }),
  )
  // The review is on the page: the sheet closed to show it.
  expect(await screen.findByText('2.1.261')).toBeInTheDocument()
  expect(api.install).not.toHaveBeenCalled()
  await user.click(
    screen.getByRole('button', { name: /install approved version/i }),
  )
  await waitFor(() =>
    expect(api.install).toHaveBeenCalledWith(
      expect.objectContaining({
        plan_digest: 'approved-digest',
        request_id: expect.any(String),
      }),
      expect.any(Object),
    ),
  )
  expect(await screen.findByText(/installation complete/i)).toBeInTheDocument()
})
it('never offers installation after planning fails', async () => {
  api.plan.mockRejectedValue(new Error('Signature verifier unavailable'))
  mount()
  const user = userEvent.setup()
  await openDetails(user, 'Claude Code')
  await user.click(
    await screen.findByRole('button', { name: /review claude code/i }),
  )
  expect(
    await screen.findByText('Signature verifier unavailable'),
  ).toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: /install approved version/i }),
  ).not.toBeInTheDocument()
})
// acceptance: the release lookup failed for an hour (GitHub's limit for this network) and the page
// offered no way to try again but to start over.
it('offers Retry after planning fails, and plans the same version again', async () => {
  api.plan.mockRejectedValueOnce(new Error('GitHub answered HTTP 403'))
  mount()
  const user = userEvent.setup()
  await openDetails(user, 'Claude Code')
  await user.click(
    await screen.findByRole('button', { name: /review claude code/i }),
  )
  await screen.findByText('GitHub answered HTTP 403')
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  expect(
    await screen.findByRole('button', { name: /install approved version/i }),
  ).toBeInTheDocument()
  expect(api.plan).toHaveBeenCalledTimes(2)
  expect(api.plan.mock.calls[1]).toEqual(api.plan.mock.calls[0])
})
it('keeps the same request ID when retrying an ambiguous install response', async () => {
  api.install
    .mockRejectedValueOnce(new Error('Connection lost'))
    .mockResolvedValue({ id: 'job1', state: 'succeeded' })
  mount()
  const user = userEvent.setup()
  await openDetails(user, 'Claude Code')
  await user.click(
    await screen.findByRole('button', { name: /review claude code/i }),
  )
  await user.click(
    await screen.findByRole('button', { name: /install approved version/i }),
  )
  await screen.findByText('Connection lost')
  await user.click(
    screen.getByRole('button', { name: /install approved version/i }),
  )
  await waitFor(() => expect(api.install).toHaveBeenCalledTimes(2))
  expect(api.install.mock.calls[0][0]).toEqual(api.install.mock.calls[1][0])
})

it('states the verification strength of an installed tool before planning', async () => {
  api.inventory.mockResolvedValue({
    drivers: ['claude', 'codex'],
    verification_levels: {
      claude: 'openpgp',
      codex: 'sigstore-cosign',
    },
    inventory: { installed: [], leftovers: [] },
    read_only: false,
    jobs: [],
  })
  mount()
  const user = userEvent.setup()
  const claude = await openDetails(user, 'Claude Code')
  expect(
    within(claude).getByText('Publisher-signed release (OpenPGP).'),
  ).toBeInTheDocument()
  await user.keyboard('{Escape}')
  const codex = await openDetails(user, 'Codex')
  expect(
    within(codex).getByText(
      'Package digest and publisher signatures verified.',
    ),
  ).toBeInTheDocument()
  expect(api.plan).not.toHaveBeenCalled()
})

// OpenCode 2.4.4 is a major this version does not support (its sessions fail): latest plans
// the newest supported release, and the review says so before anything is installed.
it('says at approval that the newest release is not supported yet and which one installs', async () => {
  api.inventory.mockResolvedValue({
    drivers: ['claude', 'opencode'],
    verification_levels: {
      claude: 'openpgp',
      opencode: 'github-release-sha256',
    },
    inventory: { installed: [], leftovers: [] },
    read_only: false,
    jobs: [],
  })
  api.providers.mockResolvedValue({
    providers: [snap('claude'), snap('opencode')],
  })
  api.plan.mockResolvedValue({
    driver: 'opencode',
    version: '1.19.6',
    digest: 'o1',
    verification: 'github-release-sha256',
    executable: '/tools/opencode/1.19.6-linux-x64/bin/opencode',
    document: { newest_unsupported: '2.4.4' },
  })
  mount()
  const user = userEvent.setup()
  const sheet = await openDetails(user, 'OpenCode')
  await user.click(
    within(sheet).getByRole('button', { name: /review opencode/i }),
  )
  const approval = await screen.findByRole('heading', {
    name: 'Review installation',
  })
  const section = approval.closest('section') as HTMLElement
  expect(within(section).getByRole('note')).toHaveTextContent(
    'OpenCode 2.4.4 is the newest release, and this version of Olivares AI does not support it yet. It installs 1.19.6, the newest supported release.',
  )
})
it('says in words that an exact version above the supported range is not supported yet', async () => {
  api.inventory.mockResolvedValue({
    drivers: ['claude', 'opencode'],
    verification_levels: {
      claude: 'openpgp',
      opencode: 'github-release-sha256',
    },
    inventory: { installed: [], leftovers: [] },
    read_only: false,
    jobs: [],
  })
  api.providers.mockResolvedValue({
    providers: [snap('claude'), snap('opencode')],
  })
  api.plan.mockRejectedValue(
    new ApiError(
      422,
      'version_unsupported',
      'OpenCode 2.4.4 is not supported by this release yet',
    ),
  )
  mount()
  const user = userEvent.setup()
  const sheet = await openDetails(user, 'OpenCode')
  const version = within(sheet).getByRole('textbox', {
    name: 'Version for OpenCode',
  })
  await user.clear(version)
  await user.type(version, '2.4.4')
  await user.click(
    within(sheet).getByRole('button', { name: /review opencode/i }),
  )
  expect(
    await screen.findByText(
      'This version of Olivares AI does not support OpenCode 2.4.4 yet. Install latest to get the newest supported release.',
    ),
  ).toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: /install approved version/i }),
  ).not.toBeInTheDocument()
})

// Cursor publishes no checksum or signature, so the installer reports `origin-tarball`. The
// details sheet and the approval that runs the unsigned package must say so in words, not
// print the key.
it('states that the Cursor CLI package has no publisher signature, in the details and at approval', async () => {
  api.inventory.mockResolvedValue({
    drivers: ['claude', 'cursor'],
    verification_levels: { claude: 'openpgp', cursor: 'origin-tarball' },
    inventory: { installed: [], leftovers: [] },
    read_only: false,
    jobs: [],
  })
  api.providers.mockResolvedValue({
    providers: [snap('claude'), snap('cursor')],
  })
  api.plan.mockResolvedValue({
    driver: 'cursor',
    version: '2026.10.22-27dcf5f',
    digest: 'c1',
    verification: 'origin-tarball',
    executable: '/tools/cursor/lib/agent/agent',
  })
  const label =
    'Official HTTPS origin; digest recorded at install; no publisher signature.'
  mount()
  const user = userEvent.setup()
  const sheet = await openDetails(user, 'Cursor CLI')
  expect(within(sheet).getByText(label)).toBeInTheDocument()
  expect(sheet).not.toHaveTextContent('verification.origin-tarball')
  await user.click(
    within(sheet).getByRole('button', { name: /review cursor cli/i }),
  )
  // The review replaces the sheet: the approval is on the page, and it is where the
  // administrator decides to run the unsigned package.
  const approval = await screen.findByRole('heading', {
    name: 'Review installation',
  })
  const section = approval.closest('section') as HTMLElement
  expect(within(section).getByText(label)).toBeInTheDocument()
  expect(section).not.toHaveTextContent(/\borigin-tarball\b/)
})

it('requires an explicit path action to probe an unregistered CLI version', async () => {
  api.detect
    .mockResolvedValueOnce({
      candidates: [
        {
          path: '/usr/local/bin/claude',
          match: 'unregistered-observed',
          executable: true,
          probe_skipped: 'Not executed without explicit selection',
        },
      ],
    })
    .mockResolvedValueOnce({
      candidates: [
        {
          path: '/usr/local/bin/claude',
          match: 'unregistered-observed',
          executable: true,
          version: '2.1.261',
        },
      ],
    })
  const user = userEvent.setup()
  mount()
  await openDetails(user, 'Claude Code')
  await user.click(
    await screen.findByRole('button', { name: 'Detect Claude Code' }),
  )
  expect(
    await screen.findByText('Not executed without explicit selection'),
  ).toBeInTheDocument()
  expect(api.detect).toHaveBeenCalledTimes(1)
  await user.click(
    screen.getByRole('button', {
      name: 'Probe version at /usr/local/bin/claude',
    }),
  )
  await waitFor(() => expect(api.detect).toHaveBeenCalledTimes(2))
  expect(await screen.findByText(/2.1.261/)).toBeInTheDocument()
})

it('shows a top-level detection failure instead of claiming no executable exists', async () => {
  api.detect.mockResolvedValueOnce({
    candidates: [],
    probe_error: 'Host inventory could not be read',
  })
  const user = userEvent.setup()
  mount()
  await openDetails(user, 'Claude Code')
  await user.click(
    await screen.findByRole('button', { name: 'Detect Claude Code' }),
  )
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Host inventory could not be read',
  )
  expect(
    screen.queryByText('No host executable detected.'),
  ).not.toBeInTheDocument()
})

it('reports a failed selected probe without a completion toast', async () => {
  api.detect
    .mockResolvedValueOnce({
      candidates: [
        {
          path: '/usr/local/bin/claude',
          match: 'unregistered-observed',
          executable: true,
        },
      ],
    })
    .mockResolvedValueOnce({
      candidates: [],
      probe_error: 'The selected host probe failed',
    })
  const user = userEvent.setup()
  mount()
  await openDetails(user, 'Claude Code')
  await user.click(
    await screen.findByRole('button', { name: 'Detect Claude Code' }),
  )
  await user.click(
    await screen.findByRole('button', {
      name: 'Probe version at /usr/local/bin/claude',
    }),
  )
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'The selected host probe failed',
  )
  expect(toast.success).not.toHaveBeenCalled()
})

it.each([
  { probe_error: 'probe exited 1: broken runtime' },
  { probe_skipped: 'refused: selected executable is not safe to run' },
])('preserves the selected candidate failure reason: %o', async (failure) => {
  const path = '/usr/local/bin/claude'
  api.detect
    .mockResolvedValueOnce({
      candidates: [{ path, match: 'unregistered-observed', executable: true }],
    })
    .mockResolvedValueOnce({
      candidates: [
        { path, match: 'unregistered-observed', executable: true, ...failure },
      ],
      probe_error:
        'One or more selected probes failed. Inspect each candidate’s reason.',
    })
  const user = userEvent.setup()
  mount()
  await openDetails(user, 'Claude Code')
  await user.click(
    await screen.findByRole('button', { name: 'Detect Claude Code' }),
  )
  await user.click(
    await screen.findByRole('button', { name: `Probe version at ${path}` }),
  )
  expect(await screen.findByRole('alert')).toHaveTextContent(
    failure.probe_error ?? failure.probe_skipped!,
  )
  expect(toast.success).not.toHaveBeenCalled()
})

// EU18/EU20 (WEB 01f5fe2b): the page maps a failed read like every other panel. A
// refused inventory says the person has no access, not that the engine failed.
it('says the person has no access when the inventory read is refused', async () => {
  api.inventory.mockRejectedValue(
    new ApiError(
      403,
      'forbidden',
      'A system administrator session is required.',
    ),
  )
  mount()
  expect(
    await screen.findByText('You do not have access to AI tools.'),
  ).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /try again|retry/i })).toBeNull()
})

// EU on RC10: Claude Code showed "Installed" in its card and "No managed installation"
// below it. A tool on the server that Olivares did not install now says so, in its details.
it('says a tool found on the server was not installed by Olivares', async () => {
  const user = userEvent.setup()
  mount()
  const claude = await openDetails(user, 'Claude Code')
  expect(
    within(claude).getByText('Installed on this server, not by Olivares'),
  ).toBeInTheDocument()
  expect(within(claude).queryByText('No managed installation')).toBeNull()
})

//: OpenCode installed with npm, outside Olivares: it is a tool box with its own
// sign-in, not an "Install OpenCode" line.
it.each([
  ['grok', 'Grok Build'],
  ['opencode', 'OpenCode'],
])(
  'lists %s found on the server as installed outside Olivares, with its sign-in',
  async (driver, name) => {
    api.inventory.mockResolvedValue({
      drivers: [driver],
      inventory: { installed: [], leftovers: [] },
      read_only: false,
      jobs: [],
    })
    api.providers.mockResolvedValue({ providers: [snap(driver)] })
    signIn.status.mockImplementation((d: string) =>
      Promise.resolve({ driver: d, installed: true, signed_in: false }),
    )
    const user = userEvent.setup()
    mount()
    const box = await screen.findByTestId(`tool-${driver}`)
    expect(
      await within(box).findByText('Account · not signed in'),
    ).toBeInTheDocument()
    expect(
      within(box).getByRole('button', { name: /^sign in/i }),
    ).toBeInTheDocument()
    expect(screen.queryByTestId('not-installed')).toBeNull()
    const details = await openDetails(user, name)
    expect(
      within(details).getByText('Installed on this server, not by Olivares'),
    ).toBeInTheDocument()
  },
)

// The tools and their names are the engine's (GET /v1/m/sessions/tools): a row the engine
// adds to its driver table is listed and named here with no console change.
it('names a tool the engine adds to its table, with no console change', async () => {
  setEngineTools([
    ...engineTools.tools,
    {
      key: 'hermes',
      name: 'Hermes Agent',
      name_stem: 'hermes',
      vendor: 'nous',
      monogram: 'HA',
      color: '#888892',
      session: true,
      bindings: [{ kind: 'openai', egress: 'configured-endpoint' }],
      assigned_skill_kinds: [],
    },
  ])
  api.inventory.mockResolvedValue({
    drivers: ['hermes'],
    inventory: { installed: [], leftovers: [] },
    read_only: false,
    jobs: [],
  })
  api.providers.mockResolvedValue({ providers: [snap('hermes')] })
  mount()
  expect(await screen.findByTestId('tool-hermes')).toBeInTheDocument()
  expect(
    await screen.findByRole('button', { name: 'Options for Hermes Agent' }),
  ).toBeInTheDocument()
})

// A status that cannot be read is said in the row, not shown as signed out; Refresh asks
// the tool again.
it('says when the login of a tool cannot be read, and Refresh asks again', async () => {
  api.inventory.mockResolvedValue({
    drivers: ['opencode'],
    inventory: { installed: [], leftovers: [] },
    read_only: false,
    jobs: [],
  })
  api.providers.mockResolvedValue({ providers: [snap('opencode')] })
  signIn.status.mockRejectedValue(
    new ApiError(500, 'internal', 'status failed'),
  )
  mount()
  expect(await screen.findByText('Account · not readable')).toBeInTheDocument()
  expect(await screen.findByText('status failed')).toBeVisible()
  expect(screen.queryByRole('button', { name: /^sign in/i })).toBeNull()
  const calls = signIn.status.mock.calls.length
  await userEvent.click(screen.getByRole('button', { name: 'Refresh' }))
  await waitFor(() =>
    expect(signIn.status.mock.calls.length).toBeGreaterThan(calls),
  )
})

// The first-hour tool card must show the safe reason the server already returned.
it('shows why an installed tool probe could not be read', async () => {
  api.inventory.mockResolvedValue({
    drivers: ['opencode'],
    inventory: {
      installed: [
        { driver: 'opencode', version: '1.19.0', state: 'installed' },
      ],
      leftovers: [],
    },
    read_only: false,
    jobs: [],
  })
  api.providers.mockResolvedValue({
    providers: [
      {
        ...snap('opencode'),
        state: 'error',
        error: 'opencode --version: permission denied',
      },
    ],
  })
  mount()
  expect(
    await screen.findByText('opencode --version: permission denied'),
  ).toBeVisible()
})

// acceptance (RC10): after Review -> Install, the sign-in row kept "Not installed" next to
// "Installed" until a reload. A finished install reads the tools' own status again.
it('reads the tool status again when an install finishes', async () => {
  const user = userEvent.setup()
  mount()
  await openDetails(user, 'Claude Code')
  await user.click(
    await screen.findByRole('button', { name: /review claude code/i }),
  )
  await screen.findByText('2.1.261')
  const before = signIn.status.mock.calls.filter(([d]) => d === 'claude').length
  await user.click(
    screen.getByRole('button', { name: /install approved version/i }),
  )
  expect(await screen.findByText(/installation complete/i)).toBeInTheDocument()
  await waitFor(() =>
    expect(
      signIn.status.mock.calls.filter(([d]) => d === 'claude').length,
    ).toBeGreaterThan(before),
  )
})

it('reads the inventory again when an install from the Install menu finishes', async () => {
  api.plan.mockResolvedValue({
    driver: 'grok',
    version: 'stable',
    digest: 'g1',
    verification: 'none-origin-only',
    executable: '/tools/grok/grok',
  })
  api.job.mockResolvedValue({
    id: 'job1',
    state: 'succeeded',
    driver: 'grok',
    version: 'stable',
    progress: 'placed',
  })
  const user = userEvent.setup()
  mount()
  await user.click(await screen.findByRole('button', { name: /^Install/ }))
  await user.click(
    await screen.findByRole('menuitem', { name: 'Install Grok Build' }),
  )
  const before = api.inventory.mock.calls.length
  await user.click(
    await screen.findByRole('button', { name: 'Install approved version' }),
  )
  await waitFor(() =>
    expect(api.inventory.mock.calls.length).toBeGreaterThan(before),
  )
})

it('explains why an empty version cannot be reviewed and clears the reason after entry', async () => {
  const user = userEvent.setup()
  mount()
  const sheet = await openDetails(user, 'Claude Code')
  const version = within(sheet).getByRole('textbox', {
    name: 'Version for Claude Code',
  })
  const review = within(sheet).getByRole('button', {
    name: 'Review Claude Code install',
  })
  await user.clear(version)
  expect(review).toBeDisabled()
  expect(review).toHaveAccessibleDescription(
    'Enter a version to review the installation.',
  )
  expect(
    within(sheet).getByText('Enter a version to review the installation.'),
  ).toBeVisible()
  await user.type(version, 'stable')
  expect(review).toBeEnabled()
  expect(review).not.toHaveAttribute('aria-describedby')
})

it.each(['read-only', 'installing'])(
  'explains why review actions are disabled while %s',
  async (state) => {
    if (state === 'read-only')
      api.inventory.mockResolvedValue({
        drivers: ['claude'],
        inventory: { installed: [], leftovers: [] },
        read_only: true,
        jobs: [],
      })
    if (state === 'installing') {
      api.inventory.mockResolvedValue({
        drivers: ['claude'],
        inventory: { installed: [], leftovers: [] },
        read_only: false,
        jobs: [{ id: 'job1' }],
      })
      api.job.mockResolvedValue({
        id: 'job1',
        state: 'running',
        driver: 'claude',
        version: '2.1.261',
        progress: 'downloading',
      })
    }
    const user = userEvent.setup()
    mount()
    const sheet = await openDetails(user, 'Claude Code')
    const review = within(sheet).getByRole('button', {
      name: 'Review Claude Code install',
    })
    const reason =
      state === 'read-only'
        ? 'This server is read-only. Installation is disabled.'
        : 'Installing…'
    await waitFor(() => expect(review).toBeDisabled())
    expect(review).toHaveAccessibleDescription(reason)
    for (const button of within(sheet).getAllByRole('button'))
      expect(button).toHaveAccessibleName()
  },
)

it('says the release is being verified while a review is planned', async () => {
  api.plan.mockImplementationOnce(() => new Promise(() => {}))
  const user = userEvent.setup()
  mount()
  await openDetails(user, 'Claude Code')
  await user.click(
    await screen.findByRole('button', { name: 'Review Claude Code install' }),
  )
  expect(
    await screen.findByText('Verifying release selection…', {
      selector: '[role=status]',
    }),
  ).toBeVisible()
})

it('explains review actions while an approved installation is starting', async () => {
  api.install.mockImplementationOnce(() => new Promise(() => {}))
  const user = userEvent.setup()
  mount()
  await openDetails(user, 'Claude Code')
  await user.click(
    await screen.findByRole('button', { name: 'Review Claude Code install' }),
  )
  await user.click(
    await screen.findByRole('button', { name: 'Install approved version' }),
  )
  const sheet = await openDetails(user, 'Claude Code')
  const review = within(sheet).getByRole('button', {
    name: 'Review Claude Code install',
  })
  await waitFor(() => expect(review).toBeDisabled())
  expect(review).toHaveAccessibleDescription('Starting…')
})

it('reads only the default logins without an organization', async () => {
  useTenantStore.setState({ activeTenant: null })
  mount()
  await screen.findByTestId('tool-claude')
  expect(api.providers).toHaveBeenCalledWith(null, expect.anything(), true)
})

it('names each tool once when both the login snapshots and the install inventory list it', async () => {
  const tools = {
    claude: 'Claude Code',
    codex: 'Codex',
    grok: 'Grok Build',
    opencode: 'OpenCode',
    ollama: 'Ollama',
  }
  api.inventory.mockResolvedValue({
    drivers: Object.keys(tools),
    inventory: { installed: [], leftovers: [] },
    read_only: false,
    jobs: [],
  })
  api.providers.mockResolvedValue({
    providers: Object.keys(tools)
      .filter((driver) => driver !== 'ollama')
      .map((driver) => ({
        ...snap(driver),
        state: 'not_installed' as const,
        installed: false,
        version: '',
      })),
  })
  mount()
  const line = await screen.findByTestId('not-installed')
  for (const name of Object.values(tools)) {
    expect(line.textContent?.split(name).length).toBe(2)
  }
  expect(screen.queryByRole('heading', { name: 'Providers' })).toBeNull()
})

it.each([
  ['grok', 'Grok Build', 'stable'],
  ['opencode', 'OpenCode', 'latest'],
  ['ollama', 'Ollama', 'latest'],
])(
  'offers %s its next install step from the Install menu, without opening details',
  async (driver, name, version) => {
    api.inventory.mockResolvedValue({
      drivers: [driver],
      inventory: { installed: [], leftovers: [] },
      read_only: false,
      jobs: [],
    })
    api.providers.mockResolvedValue({ providers: [] })
    const user = userEvent.setup()
    mount()
    await user.click(await screen.findByRole('button', { name: /^Install/ }))
    await user.click(
      await screen.findByRole('menuitem', { name: `Install ${name}` }),
    )
    await waitFor(() => expect(api.plan).toHaveBeenCalledWith(driver, version))
    expect(api.install).not.toHaveBeenCalled()
  },
)

it('lists a tool a login snapshot names even when the inventory does not', async () => {
  api.inventory.mockResolvedValue({
    drivers: ['claude'],
    inventory: { installed: [], leftovers: [] },
    read_only: false,
    jobs: [],
  })
  api.providers.mockResolvedValue({
    providers: [snap('claude'), snap('gemini-cli')],
  })
  mount()
  expect(await screen.findByTestId('tool-gemini-cli')).toBeInTheDocument()
  expect(
    within(screen.getByTestId('tool-gemini-cli')).getByRole('heading', {
      name: 'Gemini CLI',
    }),
  ).toBeInTheDocument()
})

it('lists the installed tools in the launch order, an ACP Registry tool saying so on its own row', async () => {
  // The engine's order (its driver table) is not the page's.
  const engine = [
    'claude',
    'codex',
    'grok',
    'opencode',
    'gemini-cli',
    'cursor',
    'antigravity',
    'qwen-code',
    'mistral-vibe',
    'kimi-code',
  ]
  api.inventory.mockResolvedValue({
    drivers: engine,
    inventory: { installed: [], leftovers: [] },
    read_only: false,
    jobs: [],
  })
  api.providers.mockResolvedValue({ providers: engine.map(snap) })
  const { container } = mount()
  await screen.findByTestId('tool-kimi-code')
  expect(
    [
      ...container.querySelectorAll('[role="region"][data-testid^="tool-"]'),
    ].map((row) => row.getAttribute('data-testid')),
  ).toEqual([
    'tool-claude',
    'tool-antigravity',
    'tool-opencode',
    'tool-kimi-code',
    'tool-codex',
    'tool-grok',
    'tool-qwen-code',
    'tool-mistral-vibe',
    'tool-cursor',
    'tool-gemini-cli',
  ])
  const registry = ['kimi-code', 'qwen-code', 'mistral-vibe', 'gemini-cli']
  for (const driver of engine) {
    const label = within(screen.getByTestId(`tool-${driver}`)).queryByText(
      'ACP Registry',
    )
    if (registry.includes(driver)) expect(label).toBeInTheDocument()
    else expect(label).toBeNull()
  }
  expect(screen.queryByRole('heading', { name: 'ACP Registry' })).toBeNull()
})

it('reviews a catalog-admitted tool from its source URL through the existing plan', async () => {
  const user = userEvent.setup()
  api.inventory.mockResolvedValue({
    drivers: [],
    inventory: { installed: [], leftovers: [] },
    read_only: false,
    jobs: [],
  })
  api.plan.mockResolvedValue({
    driver: 'declared-fixture-mcp',
    version: '1.0.0',
    digest: 'fixture-digest',
    verification: 'catalog-sha256',
    executable: '/tools/fixture-mcp',
  })
  mount()
  await user.click(await screen.findByText('Install from a URL'))
  await user.type(
    await screen.findByLabelText('Git or release URL'),
    'https://tools.example/fixture.tar.gz',
  )
  await user.type(screen.getByLabelText('Pinned version'), '1.0.0')
  const review = screen.getByRole('button', { name: 'Review installation' })
  expect(review).toBeEnabled()
  expect(review).not.toHaveAttribute('aria-describedby')
  await user.click(review)
  await waitFor(() =>
    expect(api.plan).toHaveBeenCalledWith(
      '',
      '1.0.0',
      undefined,
      undefined,
      'https://tools.example/fixture.tar.gz',
    ),
  )
  expect(await screen.findByText(/Catalog-pinned SHA-256/)).toBeInTheDocument()
  expect(api.install).not.toHaveBeenCalled()
  await user.click(
    screen.getByRole('button', { name: /install approved version/i }),
  )
  await waitFor(() =>
    expect(api.install).toHaveBeenCalledWith(
      expect.objectContaining({
        plan_digest: 'fixture-digest',
        request_id: expect.any(String),
      }),
      expect.any(Object),
    ),
  )
  expect(await screen.findByText(/installation complete/i)).toBeInTheDocument()
  expect(api.job).toHaveBeenCalled()
})

// The release first hour opens AI tools on a fresh install while the inventory is read,
// and again while an install runs: the URL form's primary action says why it waits.
it.each([
  ['the inventory is read', 'Reading…'],
  ['an install runs', 'Installing…'],
  [
    'no organization is chosen',
    'Select an organization to use its admitted tools.',
  ],
])(
  'says next to Review installation why it is disabled while %s',
  async (state, reason) => {
    if (state === 'the inventory is read')
      api.inventory.mockImplementation(() => new Promise(() => {}))
    if (state === 'an install runs') {
      api.inventory.mockResolvedValue({
        drivers: ['claude'],
        inventory: { installed: [], leftovers: [] },
        read_only: false,
        jobs: [{ id: 'job1' }],
      })
      api.job.mockResolvedValue({
        id: 'job1',
        state: 'running',
        driver: 'claude',
        version: '2.1.261',
        progress: 'downloading',
      })
    }
    if (state === 'no organization is chosen')
      useTenantStore.setState({ activeTenant: null })
    const user = userEvent.setup()
    mount()
    await user.click(await screen.findByText('Install from a URL'))
    const review = screen.getByRole('button', { name: 'Review installation' })
    await waitFor(() => expect(review).toHaveAccessibleDescription(reason))
    expect(review).toBeDisabled()
    expect(
      within(review.closest('form')!).getByText(reason, { exact: true }),
    ).toBeVisible()
  },
)

it('keeps a removed tool reachable when its workspace still has a stored pin', async () => {
  useTenantStore.setState({ activeTenant: 'tenant-a' })
  api.pins.mockResolvedValue({
    pins: [{ driver: 'codex', workspace_ref: 'folder-a', version: '0.1' }],
  })
  api.inventory.mockResolvedValue({
    drivers: ['codex'],
    inventory: { installed: [], leftovers: [] },
    jobs: [],
    read_only: false,
  })
  api.providers.mockResolvedValue({ providers: [], refreshing: false })
  vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue({
    items: [{ workspace_ref: 'folder-a', name: 'Research' }],
    has_more: false,
  } as Awaited<ReturnType<typeof agentOpsApi.listWorkspaces>>)
  const user = userEvent.setup()
  mount()
  await openDetails(user, 'Codex')
  await screen.findByRole('option', { name: 'Research' })
  await user.selectOptions(screen.getByLabelText('Workspace'), 'folder-a')
  expect(screen.getByLabelText('Session version')).toHaveValue('0.1')
  await user.selectOptions(screen.getByLabelText('Session version'), '')
  await user.click(screen.getByRole('button', { name: 'Save version' }))
  await user.click(screen.getByRole('button', { name: 'Confirm version' }))
  await waitFor(() =>
    expect(api.pin).toHaveBeenCalledWith(
      'tenant-a',
      { driver: 'codex', workspace_ref: 'folder-a', version: '' },
      expect.any(Object),
    ),
  )
})

it('starts with the installed tool and its sign-in, before what a new session receives', async () => {
  // «Installed here» reads the organization's workspace and what it hands a session: it
  // shows for a signed-in organization, so this case has one, and answers its reads.
  auth.activeTenant = 't1'
  vi.spyOn(consoleApi, 'listWorkspaces').mockResolvedValue({
    items: [],
  } as never)
  vi.spyOn(agentOpsApi, 'previewProfile').mockResolvedValue({
    reason: 'own_login',
  } as never)
  skillsSelection.mockResolvedValue({
    digest: 'd',
    members: [],
  } as never)
  api.inventory.mockResolvedValue({
    drivers: ['claude'],
    inventory: {
      installed: [
        {
          driver: 'claude',
          version: '2.1.261',
          state: 'installed',
          executable: '/tools/claude/claude',
        },
      ],
      leftovers: [],
    },
    read_only: false,
    jobs: [],
  })
  mount()
  const tool = await screen.findByTestId('tool-claude')
  const installed = await screen.findByTestId('installed-here')
  expect(
    tool.compareDocumentPosition(installed) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy()
})

it('names a model server that is not installed in the one Not installed line, not in a card of its own', async () => {
  api.modelServers.mockResolvedValue({
    servers: [
      {
        kind: 'vllm',
        name: 'vLLM',
        installed: false,
        state: 'stopped',
        models: [],
      },
    ],
  })
  mount()
  await waitFor(() =>
    expect(screen.getByTestId('not-installed')).toHaveTextContent('vLLM'),
  )
  expect(screen.queryByTestId('model-server-vllm')).toBeNull()
})

it('says which program a missing model server is looked for as, and offers no Install menu with nothing to install', async () => {
  api.inventory.mockResolvedValue({
    drivers: ['claude'],
    inventory: {
      installed: [
        {
          driver: 'claude',
          version: '2.1.261',
          state: 'installed',
          executable: '/tools/claude/claude',
        },
      ],
      leftovers: [],
    },
    read_only: false,
    jobs: [],
  })
  api.modelServers.mockResolvedValue({
    servers: [
      {
        kind: 'vllm',
        name: 'vLLM',
        installed: false,
        state: 'stopped',
        models: [],
      },
    ],
  })
  mount()
  await waitFor(() =>
    expect(screen.getByTestId('not-installed')).toHaveTextContent(
      "Olivares looks for vllm on this server's PATH.",
    ),
  )
  expect(screen.queryByRole('button', { name: 'Install' })).toBeNull()
})

/** Claude Code 2.1.261 is installed here; `newest` is what the engine's cache says. */
function claudeInstalled(newest?: Record<string, unknown>) {
  api.inventory.mockResolvedValue({
    drivers: ['claude'],
    inventory: {
      installed: [
        {
          driver: 'claude',
          version: '2.1.261',
          state: 'installed',
          executable: '/tools/claude/claude',
        },
      ],
      leftovers: [],
    },
    read_only: false,
    jobs: [],
    ...(newest ? { newest_releases: newest } : {}),
  })
}

it('says «Update to x» when a newer release exists and reviews that exact release', async () => {
  claudeInstalled({
    claude: { version: '2.1.300', checked_at: '2026-11-15T10:00:00Z' },
  })
  mount()
  const user = userEvent.setup()
  const box = await screen.findByTestId('tool-claude')
  await user.click(
    await within(box).findByRole('button', { name: 'Update to 2.1.300' }),
  )
  await waitFor(() =>
    expect(api.plan).toHaveBeenCalledWith('claude', '2.1.300'),
  )
})

// A tool npm, Homebrew or its vendor put on the server is updated by that installer: nothing
// is planned here, and the page follows the update's job as it follows an install's.
it('updates a tool its own installer put here with that installer, and follows the job', async () => {
  claudeInstalled({
    claude: { version: '2.1.300', checked_at: '2026-11-15T10:00:00Z' },
  })
  updates.owner.mockResolvedValue({
    driver: 'claude',
    installed: true,
    owner: 'npm',
    update_with: 'owner',
    package: '@anthropic-ai/claude-code',
    version: '2.1.261',
    command: 'npm install -g @anthropic-ai/claude-code@latest',
    live_sessions: 0,
  })
  const job = (id: string, state: string, version: string) => ({
    id,
    kind: 'update',
    driver: 'claude',
    version,
    from_version: '2.1.261',
    state,
    progress: 'changed 1 package',
  })
  updates.start.mockImplementation(async (body: { request_id: string }) =>
    job(body.request_id, 'running', '2.1.261'),
  )
  api.job.mockImplementation(async (id: string) =>
    job(id, 'succeeded', '2.1.300'),
  )
  mount()
  const user = userEvent.setup()
  const box = await screen.findByTestId('tool-claude')
  await user.click(
    await within(box).findByRole('button', { name: 'Update to 2.1.300' }),
  )
  const dialog = await screen.findByRole('dialog', {
    name: 'Update Claude Code',
  })
  expect(updates.owner).toHaveBeenCalledWith('claude')
  await user.click(within(dialog).getByRole('button', { name: 'Update' }))
  expect(await within(dialog).findByText(/Update complete/)).toHaveTextContent(
    'Update complete · 2.1.261 → 2.1.300',
  )
  expect(within(dialog).getByText('changed 1 package')).toBeVisible()
  expect(api.plan).not.toHaveBeenCalled()
  // The footer's own Close; the dialog's X carries the same name.
  await user.click(within(dialog).getAllByRole('button', { name: 'Close' })[0])
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(
    screen.getByRole('region', { name: 'Latest update' }),
  ).toHaveTextContent('Update complete · Claude Code · 2.1.261 → 2.1.300')
})

it('says why the owner of a tool could not be read, and asks again', async () => {
  claudeInstalled({
    claude: { version: '2.1.300', checked_at: '2026-11-15T10:00:00Z' },
  })
  updates.owner.mockRejectedValueOnce(new Error('The tool did not answer.'))
  mount()
  const user = userEvent.setup()
  const box = await screen.findByTestId('tool-claude')
  await user.click(
    await within(box).findByRole('button', { name: 'Update to 2.1.300' }),
  )
  expect(await screen.findByText('The tool did not answer.')).toBeVisible()
  expect(api.plan).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  await waitFor(() =>
    expect(api.plan).toHaveBeenCalledWith('claude', '2.1.300'),
  )
})

it('offers no update when the installed release is the newest one', async () => {
  claudeInstalled({
    claude: { version: '2.1.261', checked_at: '2026-11-15T10:00:00Z' },
  })
  mount()
  const user = userEvent.setup()
  const box = await screen.findByTestId('tool-claude')
  await user.click(
    await within(box).findByRole('button', {
      name: 'Options for Claude Code',
    }),
  )
  await screen.findByRole('menuitem', { name: 'Install details' })
  expect(screen.queryByRole('menuitem', { name: 'Update' })).toBeNull()
  expect(within(box).queryByRole('button', { name: /^Update to/ })).toBeNull()
})

// After «Update to x» installs x beside the older version, the box names x and offers no
// update to it: the newest installed version is the tool's, in either order on disk.
it('names the newest of two installed versions and offers no update to one already installed', async () => {
  for (const order of [
    ['2.1.261', '2.1.300'],
    ['2.1.300', '2.1.261'],
  ]) {
    api.inventory.mockResolvedValue({
      drivers: ['claude'],
      inventory: {
        installed: order.map((version) => ({
          driver: 'claude',
          version,
          state: 'installed',
          executable: `/tools/claude/${version}/claude`,
        })),
        leftovers: [],
      },
      read_only: false,
      jobs: [],
      newest_releases: {
        claude: { version: '2.1.300', checked_at: '2026-11-21T12:32:16Z' },
      },
    })
    const view = mount()
    const box = await screen.findByTestId('tool-claude')
    expect(await within(box).findByText('2.1.300')).toBeInTheDocument()
    expect(within(box).queryByText('2.1.261')).toBeNull()
    expect(within(box).queryByRole('button', { name: /^Update to/ })).toBeNull()
    view.unmount()
  }
})

it('keeps Update in the menu while the newest release is not known', async () => {
  claudeInstalled({
    claude: {
      checked_at: '2026-11-15T10:00:00Z',
      error: 'release channel unreachable',
    },
  })
  mount()
  const user = userEvent.setup()
  const box = await screen.findByTestId('tool-claude')
  expect(within(box).queryByRole('button', { name: /^Update to/ })).toBeNull()
  await user.click(
    await within(box).findByRole('button', {
      name: 'Options for Claude Code',
    }),
  )
  await user.click(await screen.findByRole('menuitem', { name: 'Update' }))
  await waitFor(() => expect(api.plan).toHaveBeenCalledWith('claude', 'latest'))
})

// A tool installed before its sessions exist (the engine lists it with session false)
// has no profiles, sign-in or folder pins: the page shows its install and asks nothing
// about logins for it.
it('asks nothing about logins for an installed tool that runs no sessions', async () => {
  setEngineTools(
    engineTools.tools.map((t) =>
      t.key === 'antigravity' ? { ...t, session: false } : t,
    ),
  )
  api.inventory.mockResolvedValue({
    drivers: ['claude', 'antigravity'],
    inventory: {
      installed: [
        {
          driver: 'claude',
          version: '2.1.261',
          state: 'installed',
          executable: '/tools/claude/claude',
        },
        {
          driver: 'antigravity',
          version: '1.5.0',
          state: 'installed',
          executable:
            '/tools/antigravity/1.5.0-linux-x86_64/bin/agy_acp_server.par',
        },
      ],
      leftovers: [],
    },
    read_only: false,
    jobs: [],
  })
  api.providers.mockResolvedValue({ providers: [snap('claude')] })
  mount()
  expect(
    await screen.findByRole('button', { name: 'Options for Antigravity' }),
  ).toBeInTheDocument()
  await waitFor(() =>
    expect(
      signIn.status.mock.calls.some(([driver]) => driver === 'claude'),
    ).toBe(true),
  )
  expect(
    signIn.status.mock.calls.some(([driver]) => driver === 'antigravity'),
  ).toBe(false)
})

// The release a new session of a tool runs is outside the range this release supports: the
// tool's row says so in the reader's language, naming the release and the range from the
// engine's fields, and a supported release says nothing. It informs only.
it("says in the row when the installed release is outside the supported range, in the reader's language", async () => {
  auth.activeTenant = 'tnt-a'
  const tools = engineTools.tools.map((tool) =>
    tool.key === 'claude'
      ? {
          ...tool,
          compatibility: 'unsupported',
          compatibility_version: '1.0.0',
          compatibility_note: 'engine sentence in English',
          supported_from: '2.1.275',
          supported_below: '3.0.0',
        }
      : tool.key === 'codex'
        ? {
            ...tool,
            compatibility: 'supported',
            compatibility_version: '0.162.1',
            supported_from: '0.162.1',
            supported_below: '1.0.0',
          }
        : tool,
  )
  const original = http.get.bind(http)
  const get = vi
    .spyOn(http, 'get')
    .mockImplementation(((path: string, ...rest: unknown[]) =>
      path === '/v1/m/sessions/tools'
        ? Promise.resolve({ tools })
        : (original as (...a: unknown[]) => unknown)(path, ...rest)) as never)
  api.inventory.mockResolvedValue({
    drivers: ['claude', 'codex'],
    inventory: {
      installed: [
        {
          driver: 'claude',
          version: '1.0.0',
          state: 'installed',
          executable: '/tools/claude/claude',
        },
        {
          driver: 'codex',
          version: '0.162.1',
          state: 'installed',
          executable: '/tools/codex/codex',
        },
      ],
      leftovers: [],
    },
    read_only: false,
    jobs: [],
  })
  api.providers.mockResolvedValue({ providers: [] })
  try {
    const { unmount } = mount()
    const advisory = await screen.findByTestId('compatibility-claude')
    // An item of the tool's list that keeps its own role; the advisory is announced from
    // inside it.
    expect(advisory.tagName).toBe('LI')
    expect(advisory).not.toHaveAttribute('role')
    expect(within(advisory).getByRole('status')).toHaveTextContent(
      'Claude Code 1.0.0 is outside what this release supports (2.1.275 up to, not including, 3.0.0). Sessions still start on it but may fail. Install a supported version.',
    )
    expect(
      within(screen.getByTestId('tool-claude')).getByTestId(
        'compatibility-claude',
      ),
    ).toBe(advisory)
    expect(screen.queryByTestId('compatibility-codex')).toBeNull()
    expect(screen.queryByText('engine sentence in English')).toBeNull()
    expect(get).toHaveBeenCalledWith('/v1/m/sessions/tools')
    unmount()

    await act(() => i18n.changeLanguage('de'))
    mount()
    expect(await screen.findByTestId('compatibility-claude')).toHaveTextContent(
      'Claude Code 1.0.0 liegt außerhalb dessen, was diese Version unterstützt (2.1.275 bis ausschließlich 3.0.0).',
    )
  } finally {
    await act(() => i18n.changeLanguage('en'))
    get.mockRestore()
  }
})

it('hides retired uninstalled Gemini CLI from Not installed and the Install menu while offering Antigravity', async () => {
  const user = userEvent.setup()
  api.inventory.mockResolvedValue({
    drivers: ['claude', 'antigravity', 'gemini-cli'],
    inventory: {
      installed: [
        {
          driver: 'claude',
          version: '2.1.0',
          state: 'installed',
          executable: '/tools/claude/claude',
        },
      ],
      leftovers: [],
    },
    read_only: false,
    jobs: [],
  })
  api.providers.mockResolvedValue({
    providers: [
      snap('claude'),
      { ...snap('antigravity'), installed: false, state: 'not_installed' },
      { ...snap('gemini-cli'), installed: false, state: 'not_installed' },
    ],
  })
  mount()
  const notInstalled = await screen.findByTestId('not-installed')
  expect(notInstalled).toHaveTextContent('Antigravity')
  expect(notInstalled).not.toHaveTextContent('Gemini CLI')

  await user.click(
    within(notInstalled).getByRole('button', { name: 'Install' }),
  )
  expect(
    await screen.findByRole('menuitem', { name: 'Install Antigravity' }),
  ).toBeInTheDocument()
  expect(
    screen.queryByRole('menuitem', { name: 'Install Gemini CLI' }),
  ).toBeNull()
})

it('keeps its heading screen-reader-only and reserves loading space while inventory loads', async () => {
  api.inventory.mockImplementation(() => new Promise(() => {}))
  mount()
  const heading = await screen.findByRole('heading', {
    level: 1,
    name: 'AI tools',
  })
  expect(heading).toHaveClass('sr-only')
  expect(screen.getByTestId('agent-tools-loading')).toBeInTheDocument()
})
