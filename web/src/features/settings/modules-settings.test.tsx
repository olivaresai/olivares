// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { act } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import {
  createTestQueryClient,
  renderIntel as renderWithClient,
  screen,
  waitFor,
  within,
} from '@/test/intel'
import { toast } from '@/components/ui/toaster'
import { ApiError } from '@/lib/api/errors'
import { authApi } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api'
import { consoleApi, consoleKeys } from '@/features/console/api'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: 't1', can: () => true }),
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
  Toaster: () => null,
}))
const restart = vi.hoisted(() => ({ resolve: (_ok: boolean) => {} }))
vi.mock('@/features/console/engine-restart', () => ({
  waitForEngineRestart: () =>
    new Promise<boolean>((r) => {
      restart.resolve = r
    }),
}))

import {
  ModulesSettings,
  TurnOnModule,
  TurnOnPage,
  moduleRowState,
  modulesApi,
  type ModuleSelection,
} from './modules-settings'

function renderIntel(
  ui: Parameters<typeof renderWithClient>[0],
  options?: Parameters<typeof renderWithClient>[1],
) {
  const client = options?.queryClient ?? createTestQueryClient()
  if (client.getQueryData(queryKeys.serverInfo) === undefined) {
    client.setQueryData(queryKeys.serverInfo, {
      edition: 'enterprise',
      licensed_edition: 'business',
      license: { status: 'valid' },
    })
  }
  return renderWithClient(ui, { ...options, queryClient: client })
}

const catalog: ModuleSelection = {
  modules: [
    {
      name: 'sessions',
      selected: true,
      running: true,
      always_on: true,
      applies_live: true,
    },
    { name: 'finops', selected: true, running: true, applies_live: true },
    { name: 'inventory', selected: false, running: false, applies_live: true },
    {
      name: 'eventing',
      selected: false,
      running: true,
      required_by: ['orchestration'],
      applies_live: false,
    },
    { name: 'health', selected: true, running: false, applies_live: true },
  ],
  running_sessions: 0,
}

beforeEach(() => {
  vi.restoreAllMocks()
  vi.spyOn(modulesApi, 'get').mockResolvedValue(structuredClone(catalog))
})

describe('Settings > Modules (ARCH C1)', () => {
  // The real edition answer (no mock of it here: the MODULE_EDITIONS suite
  // below reads the same hook from the server's facts).
  it('omits paid module controls and the activation read until server-info succeeds', async () => {
    vi.spyOn(authApi, 'serverInfo').mockImplementation(
      () => new Promise(() => {}),
    )
    const activation = vi.spyOn(consoleApi, 'getActivation')
    const queryClient = createTestQueryClient()
    queryClient.setQueryData(consoleKeys.activation(), {
      addons: [],
      families: [{ title: 'Regulated Operations', modules: ['sessions'] }],
    })
    renderWithClient(<ModulesSettings />, { queryClient })
    await screen.findByRole('switch', { name: 'Sessions' })
    expect(screen.queryByRole('switch', { name: 'Cost' })).toBeNull()
    expect(screen.queryByText('Regulated Operations')).toBeNull()
    expect(activation).not.toHaveBeenCalled()
  })

  it('withholds the link to enable dependencies while the licence is pending', () => {
    vi.spyOn(authApi, 'serverInfo').mockImplementation(
      () => new Promise(() => {}),
    )
    const queryClient = createTestQueryClient()
    queryClient.setQueryData(['settings', 'modules'], {
      modules: [{ name: 'finops', requires: ['inventory'], running: false }],
    })
    const select = vi.spyOn(modulesApi, 'select')
    renderWithClient(<TurnOnPage module="finops" />, { queryClient })
    expect(screen.queryByRole('link')).toBeNull()
    expect(screen.queryByRole('button')).toBeNull()
    expect(select).not.toHaveBeenCalled()
  })

  it('does not offer to enable a module above the running edition', () => {
    const queryClient = createTestQueryClient()
    queryClient.setQueryData(queryKeys.serverInfo, {
      version: 'test',
      engine: 'olivares',
      setup_required: false,
      license: { status: 'none', licensee: '' },
      edition: 'community',
    })
    renderIntel(<TurnOnModule module="inventory" />, { queryClient })
    expect(screen.queryByRole('button', { name: /Turn on/ })).toBeNull()
    expect(screen.getByText(/Engineer/)).toBeVisible()
  })

  it('a failed module read offers recovery before turning anything on', async () => {
    vi.mocked(modulesApi.get).mockRejectedValueOnce(
      new ApiError(500, 'internal_error', 'internal failure'),
    )
    const select = vi.spyOn(modulesApi, 'select')
    renderIntel(<TurnOnPage module="sessions" />)
    const retry = await screen.findByRole('button', { name: 'Retry' })
    expect(screen.queryByRole('button', { name: 'Turn on' })).toBeNull()
    expect(screen.queryByText('internal failure')).toBeNull()
    expect(select).not.toHaveBeenCalled()
    await userEvent.setup().click(retry)
    expect(await screen.findByRole('button', { name: 'Turn on' })).toBeVisible()
  })

  it('says each module’s state from what is chosen and what runs', () => {
    expect(catalog.modules.map(moduleRowState)).toEqual([
      'alwaysOn',
      'on',
      'off',
      'keptOn',
      'needsRestart',
    ])
  })

  it('lists every module with a line, a switch and its state; always-on cannot be turned off', async () => {
    renderIntel(<ModulesSettings />)
    await screen.findByRole('switch', { name: 'Sessions' })
    const list = screen.getByRole('region', { name: 'Modules' })
    const sessions = within(list).getByRole('switch', { name: 'Sessions' })
    expect(sessions).toBeChecked()
    expect(sessions).toBeDisabled()
    expect(
      within(list).getByText('Spend, budgets and forecasts.'),
    ).toBeVisible()
    expect(within(list).getByText('Needs restart')).toBeInTheDocument()
    expect(
      within(list).getByText('Kept on: needed by Orchestration.'),
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /apply/i })).toBeDisabled()
    expect(
      screen.getByRole('button', { name: /apply/i }),
    ).toHaveAccessibleDescription(
      'No changes to apply. Turn a module on or off first.',
    )
  })

  // V8: a module that is off is dimmed in the list and still says «Off»; the
  // dimming never carries the meaning alone and never reaches the switch.
  it('dims a module that is off in the list, keeps its word «Disabled» and its switch', async () => {
    renderIntel(<ModulesSettings />)
    await screen.findByRole('switch', { name: 'Inventory' })
    const list = screen.getByRole('region', { name: 'Modules' })
    const off = list.querySelector<HTMLElement>('[data-module="inventory"]')!
    const on = list.querySelector<HTMLElement>('[data-module="finops"]')!
    expect(off).toHaveAttribute('data-state', 'off')
    expect(on).toHaveAttribute('data-state', 'on')
    expect(within(off).getByText('Disabled')).toBeVisible()
    expect(off.querySelector('[data-slot="module-name"]')).toHaveClass(
      'text-text-2',
    )
    expect(on.querySelector('[data-slot="module-name"]')).toHaveClass(
      'text-text',
    )
    expect(off.className).not.toMatch(/opacity/)
    expect(within(off).getByRole('switch')).not.toHaveClass('opacity-50')
  })

  it('applies the chosen set, waits for the restart, then reads the result', async () => {
    const select = vi
      .spyOn(modulesApi, 'select')
      .mockResolvedValue({ ...structuredClone(catalog), restarting: true })
    const user = userEvent.setup()
    renderIntel(<ModulesSettings />)
    await user.click(await screen.findByRole('switch', { name: 'Inventory' }))
    expect(
      within(
        screen.getByRole('switch', { name: 'Inventory' }).closest('li')!,
      ).getByText('On after Apply'),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('switch', { name: 'Cost' }))
    await user.click(screen.getByRole('button', { name: 'Apply 2 changes' }))
    await waitFor(() =>
      expect(select).toHaveBeenCalledWith(['inventory', 'health']),
    )
    expect(
      await screen.findByText('Restarting the engine…'),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /apply/i }),
    ).toHaveAccessibleDescription('Restarting the engine…')
    const reads = vi.mocked(modulesApi.get).mock.calls.length
    await act(async () => restart.resolve(true))
    await waitFor(() =>
      expect(vi.mocked(modulesApi.get).mock.calls.length).toBeGreaterThan(
        reads,
      ),
    )
  })

  it('applies at once while sessions run: no warning is asked first', async () => {
    vi.mocked(modulesApi.get).mockResolvedValue({
      ...structuredClone(catalog),
      running_sessions: 2,
    })
    const select = vi
      .spyOn(modulesApi, 'select')
      .mockResolvedValue(structuredClone(catalog))
    const user = userEvent.setup()
    renderIntel(<ModulesSettings />)
    await user.click(await screen.findByRole('switch', { name: 'Inventory' }))
    await user.click(screen.getByRole('button', { name: 'Apply 1 change' }))
    await waitFor(() =>
      expect(select).toHaveBeenCalledWith(['finops', 'inventory', 'health']),
    )
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(screen.queryByText('Restarting the engine…')).toBeNull()
  })

  it('a module that holds data says what stops when it is off (holds_data)', async () => {
    vi.spyOn(modulesApi, 'get').mockResolvedValue({
      running_sessions: 0,
      modules: [
        {
          name: 'finops',
          selected: true,
          running: true,
          holds_data: true,
          applies_live: true,
        },
        {
          name: 'voice',
          selected: false,
          running: false,
          holds_data: true,
          applies_live: true,
        },
        {
          name: 'security',
          selected: true,
          running: false,
          holds_data: true,
          applies_live: true,
        },
        { name: 'deploy', selected: false, running: false, applies_live: true },
        {
          name: 'compliance',
          selected: false,
          running: true,
          holds_data: true,
          required_by: ['reporting'],
          applies_live: true,
        },
      ],
    })
    const user = userEvent.setup()
    renderIntel(<ModulesSettings />)
    const voice = (
      await screen.findByRole('switch', { name: 'Voice' })
    ).closest('li')!
    expect(
      within(voice).getByText(
        'Its data is kept, but nothing uses it while the module is off.',
      ),
    ).toBeInTheDocument()
    expect(
      screen.getByText('Findings are no longer collected.'),
    ).toBeInTheDocument()
    expect(screen.queryByText('Budgets are no longer enforced.')).toBeNull()
    await user.click(screen.getByRole('switch', { name: 'Cost' }))
    expect(
      screen.getByText('Budgets are no longer enforced.'),
    ).toBeInTheDocument()
    const deploy = screen.getByRole('switch', { name: 'Deploy' }).closest('li')!
    expect(within(deploy).queryByText(/no longer|nothing uses/)).toBeNull()
    // Kept on by Reports: it runs, so its data is still used (08b capture).
    const compliance = screen
      .getByRole('switch', { name: 'Compliance' })
      .closest('li')!
    expect(within(compliance).getByText('Kept on')).toBeInTheDocument()
    expect(
      within(compliance).queryByText('Controls are no longer monitored.'),
    ).toBeNull()
  })

  it('a module an active add-on runs is locked on and says which add-on (activated_by)', async () => {
    // The add-on's name comes from the activation catalog (synthetic title here).
    vi.spyOn(consoleApi, 'getActivation').mockResolvedValue({
      edition: 'business',
      restart_required: false,
      addons: [
        {
          key: 'addon_airs',
          title: 'Synthetic add-on title',
          summary: '',
          env: '',
          preset: 'regulated',
          state: 'active',
        },
      ],
      presets: [],
    })
    vi.spyOn(modulesApi, 'get').mockResolvedValue({
      running_sessions: 0,
      modules: [
        {
          name: 'inferenceproxy',
          selected: false,
          running: true,
          holds_data: true,
          activated_by: ['addon_airs'],
          applies_live: true,
        },
        { name: 'finops', selected: true, running: true, applies_live: true },
      ],
    })
    renderIntel(<ModulesSettings />)
    const proxy = await screen.findByRole('switch', { name: 'Inference proxy' })
    expect(proxy).toBeChecked()
    expect(proxy).toBeDisabled()
    const row = proxy.closest('li')!
    expect(
      await within(row).findByText(
        'Enabled by Synthetic add-on title. It stays on while that add-on is active.',
      ),
    ).toBeInTheDocument()
    expect(within(row).getByText('Add-on')).toBeInTheDocument()
    expect(within(row).queryByText('On after Apply')).toBeNull()
    expect(within(row).queryByText(/no longer|nothing uses/)).toBeNull()
    expect(screen.getByRole('button', { name: /apply/i })).toBeDisabled()
  })

  // dev V17 (CONCEPT §4.11, capture 80): «a notice that turning off keeps data» is the
  // shared Notice, with Apply as its one action, not a hand-drawn box.
  it('says that turning a module off keeps its data in the shared notice, Apply its action', async () => {
    renderIntel(<ModulesSettings />)
    await screen.findByRole('switch', { name: 'Sessions' })
    const notice = screen
      .getByText('Turning a module off keeps its data.')
      .closest('[data-slot="notice"]')
    expect(notice).not.toBeNull()
    expect(notice).toHaveAttribute('data-tone', 'neutral')
    const action = within(notice as HTMLElement).getByRole('button', {
      name: /apply/i,
    })
    expect(action.closest('[data-slot="notice-action"]')).not.toBeNull()
  })

  it('an engine without module selection says so plainly', async () => {
    vi.spyOn(modulesApi, 'get').mockRejectedValue(
      new ApiError(501, 'not_implemented', 'not wired'),
    )
    renderIntel(<ModulesSettings />)
    expect(
      await screen.findByText('Modules cannot be chosen on this engine.'),
    ).toBeInTheDocument()
  })
})

describe('a module above this server’s edition (MODULE_EDITIONS)', () => {
  // server-info is already answered when the page mounts, as it is in the console.
  const renderOn = (facts: Record<string, unknown>) => {
    const queryClient = createTestQueryClient()
    queryClient.setQueryData(queryKeys.serverInfo, {
      version: 'test',
      engine: 'olivares',
      setup_required: false,
      license: { status: 'none', licensee: '' },
      ...facts,
    })
    renderIntel(<ModulesSettings />, { queryClient })
  }
  const rowOf = (name: string) =>
    screen.getByRole('switch', { name }).closest('li')!

  it('a Community server tags an Engineer module and will not turn it on', async () => {
    renderOn({ edition: 'community' })
    await screen.findByRole('switch', { name: 'Inventory' })
    const inventory = rowOf('Inventory')
    expect(within(inventory).getByText('Olivares AI Engineer')).toBeVisible()
    expect(within(inventory).getByRole('switch')).toBeDisabled()
    // One line says what the tag means.
    expect(screen.getByText(/A module tagged with an edition/)).toBeVisible()
    // A Business module that is on already says its edition and can be turned off.
    expect(
      within(rowOf('Cost')).getByText('Olivares AI Business'),
    ).toBeVisible()
    expect(screen.getByRole('switch', { name: 'Cost' })).toBeEnabled()
    // A module of every edition says none.
    expect(within(rowOf('Sessions')).queryByText(/Olivares AI/)).toBeNull()
  })

  // Every Business module of the engine's list, those without a title of their own included.
  const businessModules = {
    orchestration: 'Orchestration',
    redteam: 'Red team',
    deploy: 'Deploy',
    compliance: 'Compliance',
    finops: 'Cost',
    posture: 'Posture export',
    recording: 'Recording',
    reporting: 'Reports',
    adoption: 'Adoption',
    catalog: 'Catalog',
    siemforward: 'SIEM forwarding',
  }
  const engineer = { edition: 'enterprise', licensed_edition: 'engineer' }
  const listing = (state: Partial<ModuleSelection['modules'][number]>) =>
    vi.mocked(modulesApi.get).mockResolvedValue({
      modules: Object.keys(businessModules).map((name) => ({
        name,
        selected: false,
        running: false,
        applies_live: true,
        ...state,
      })),
      running_sessions: 0,
    })

  it.each(Object.entries(businessModules))(
    'an Engineer server says %s is Business and will not turn it on',
    async (module, name) => {
      vi.spyOn(consoleApi, 'getActivation').mockRejectedValue(new Error('none'))
      listing({})
      renderOn(engineer)
      const off = await screen.findByRole('switch', { name })
      expect(off.closest('li')).toHaveAttribute('data-module', module)
      expect(
        within(rowOf(name)).getByText('Olivares AI Business'),
      ).toBeVisible()
      expect(off).not.toBeChecked()
      expect(off).toBeDisabled()
    },
  )

  it('an Engineer server can still turn off each Business module that is on', async () => {
    vi.spyOn(consoleApi, 'getActivation').mockRejectedValue(new Error('none'))
    listing({ selected: true, running: true })
    renderOn(engineer)
    await screen.findByRole('switch', { name: 'Cost' })
    for (const name of Object.values(businessModules)) {
      expect(
        within(rowOf(name)).getByText('Olivares AI Business'),
      ).toBeVisible()
      expect(screen.getByRole('switch', { name })).toBeEnabled()
    }
  })

  it.each(Object.keys(businessModules))(
    'the page of %s names Business on an Engineer server and offers no turn-on',
    (module) => {
      const queryClient = createTestQueryClient()
      queryClient.setQueryData(queryKeys.serverInfo, {
        version: 'test',
        engine: 'olivares',
        setup_required: false,
        license: { status: 'valid', licensee: '' },
        ...engineer,
      })
      renderIntel(<TurnOnModule module={module} />, { queryClient })
      expect(screen.queryByRole('button', { name: /Turn on/ })).toBeNull()
      expect(screen.getByText(/Olivares AI Business/)).toBeVisible()
    },
  )

  it('a module above the edition that is already on can still be turned off', async () => {
    renderOn({ edition: 'community' })
    const select = vi
      .spyOn(modulesApi, 'select')
      .mockResolvedValue(structuredClone(catalog))
    const user = userEvent.setup()
    const health = await screen.findByRole('switch', { name: 'Health' })
    expect(
      within(rowOf('Health')).getByText('Olivares AI Engineer'),
    ).toBeVisible()
    expect(health).toBeEnabled()
    await user.click(health)
    expect(health).not.toBeChecked()
    // Off in the draft, it can be turned back on before Apply.
    expect(health).toBeEnabled()
    await user.click(screen.getByRole('button', { name: 'Apply 1 change' }))
    await waitFor(() => expect(select).toHaveBeenCalledWith(['finops']))
  })

  it('a server whose license holds every edition shows no tag and no line', async () => {
    // A commercial build also reads the activation catalog; none here.
    vi.spyOn(consoleApi, 'getActivation').mockRejectedValue(new Error('none'))
    renderOn({ edition: 'enterprise', licensed_edition: 'business' })
    await screen.findByRole('switch', { name: 'Inventory' })
    for (const name of ['Inventory', 'Cost']) {
      expect(screen.getByRole('switch', { name })).toBeEnabled()
      expect(within(rowOf(name)).queryByText(/Olivares AI/)).toBeNull()
    }
    expect(screen.queryByText(/A module tagged with an edition/)).toBeNull()
  })

  it('an Engineer server tags only the modules above it', async () => {
    vi.spyOn(consoleApi, 'getActivation').mockRejectedValue(new Error('none'))
    renderOn(engineer)
    await screen.findByRole('switch', { name: 'Inventory' })
    expect(within(rowOf('Inventory')).queryByText(/Olivares AI/)).toBeNull()
    expect(
      within(rowOf('Cost')).getByText('Olivares AI Business'),
    ).toBeVisible()
    expect(screen.getByText(/A module tagged with an edition/)).toBeVisible()
  })
})

it('explains Apply while module choices are loading', () => {
  vi.spyOn(modulesApi, 'get').mockImplementation(() => new Promise(() => {}))
  renderIntel(<ModulesSettings />)
  expect(
    screen.getByRole('button', { name: 'Apply' }),
  ).toHaveAccessibleDescription('Loading…')
})

it('explains Apply after a module read failure', async () => {
  vi.spyOn(modulesApi, 'get').mockRejectedValue(new Error('offline'))
  renderIntel(<ModulesSettings />)
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Apply' }),
    ).toHaveAccessibleDescription(
      'The module list could not be read. Try again.',
    ),
  )
})

it('says a failed read once, as the alert: no status beside it repeats it', async () => {
  vi.spyOn(modulesApi, 'get').mockRejectedValue(new Error('offline'))
  renderIntel(<ModulesSettings />)
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'The module list could not be read.',
  )
  expect(
    screen
      .queryAllByRole('status')
      .filter((s) => s.textContent?.includes('could not be read')),
  ).toHaveLength(0)
  // Apply still gives it as its reason.
  expect(
    screen.getByRole('button', { name: 'Apply' }),
  ).toHaveAccessibleDescription('The module list could not be read. Try again.')
})

it('shows the list loading as skeleton rows, not a spinner over nothing', () => {
  vi.spyOn(modulesApi, 'get').mockImplementation(() => new Promise(() => {}))
  renderIntel(<ModulesSettings />)
  const loading = document.querySelector(
    '[data-slot="state-block"][data-state="loading"]',
  )
  expect(loading).toHaveAttribute('role', 'status')
})

it('says a failed read with Retry, and Retry reads the list again', async () => {
  const get = vi
    .spyOn(modulesApi, 'get')
    .mockRejectedValueOnce(new Error('offline'))
    .mockResolvedValue(structuredClone(catalog))
  renderIntel(<ModulesSettings />)
  const alert = await screen.findByRole('alert')
  expect(alert).toHaveTextContent('The module list could not be read.')
  await userEvent.click(within(alert).getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
  expect(
    await screen.findByRole('switch', { name: /inventory/i }),
  ).toBeInTheDocument()
})

it('explains Apply during saving and removes the idle reason when a choice changes', async () => {
  vi.spyOn(modulesApi, 'select').mockImplementation(() => new Promise(() => {}))
  const user = userEvent.setup()
  renderIntel(<ModulesSettings />)
  await user.click(await screen.findByRole('switch', { name: 'Inventory' }))
  const apply = screen.getByRole('button', { name: 'Apply 1 change' })
  expect(apply).toBeEnabled()
  expect(apply).not.toHaveAttribute('aria-describedby')
  await user.click(apply)
  await waitFor(() => expect(apply).toBeDisabled())
  expect(apply).toHaveAccessibleDescription('Saving module selection…')
})

it('Turn on applies at once while sessions run: no warning is asked first', async () => {
  vi.mocked(modulesApi.get).mockResolvedValue({
    ...structuredClone(catalog),
    running_sessions: 3,
  })
  const select = vi
    .spyOn(modulesApi, 'select')
    .mockResolvedValue(structuredClone(catalog))
  const user = userEvent.setup()
  renderIntel(<TurnOnModule module="inventory" />)
  await user.click(screen.getByRole('button', { name: 'Turn on Inventory' }))
  await waitFor(() =>
    expect(select).toHaveBeenCalledWith(['finops', 'health', 'inventory']),
  )
  expect(screen.queryByRole('dialog')).toBeNull()
})

it('Turn on applies at once when no session runs', async () => {
  const select = vi
    .spyOn(modulesApi, 'select')
    .mockResolvedValue({ ...structuredClone(catalog), restarting: true })
  const user = userEvent.setup()
  renderIntel(<TurnOnModule module="inventory" />)
  await user.click(screen.getByRole('button', { name: 'Turn on Inventory' }))
  await waitFor(() =>
    expect(select).toHaveBeenCalledWith(['finops', 'health', 'inventory']),
  )
  expect(screen.queryByRole('dialog')).toBeNull()
})

describe('what a module change does now, as the engine answers it', () => {
  const savedForNextStart = new ApiError(
    503,
    'modules_restart_unavailable',
    'The module change is saved. It applies the next time the engine starts; no running session was stopped.',
  )
  beforeEach(() => {
    vi.mocked(toast.success).mockClear()
    vi.mocked(toast.error).mockClear()
  })

  it('applied at once: says so, and that no session stopped', async () => {
    vi.spyOn(modulesApi, 'select').mockResolvedValue(structuredClone(catalog))
    const user = userEvent.setup()
    renderIntel(<ModulesSettings />)
    await user.click(await screen.findByRole('switch', { name: 'Inventory' }))
    await user.click(screen.getByRole('button', { name: 'Apply 1 change' }))
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith(
        'Applied. No session was stopped.',
        undefined,
      ),
    )
    expect(screen.queryByText('Restarting the engine…')).toBeNull()
  })

  it('taken for the next start: a success that says when it applies, and stays said', async () => {
    const waiting = structuredClone(catalog)
    for (const m of waiting.modules)
      if (m.name === 'inventory') m.selected = true
    vi.spyOn(modulesApi, 'select').mockResolvedValue({
      ...waiting,
      restart_required: true,
      running_sessions: 1,
    })
    const user = userEvent.setup()
    renderIntel(<ModulesSettings />)
    await user.click(await screen.findByRole('switch', { name: 'Inventory' }))
    await user.click(screen.getByRole('button', { name: 'Apply 1 change' }))
    const said =
      'Saved. It applies the next time the engine starts; no running session was stopped.'
    expect(await screen.findByText(said)).toBeVisible()
    expect(toast.success).toHaveBeenCalledWith(said, undefined)
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByText('Restarting the engine…')).toBeNull()
    expect(
      screen.getByRole('switch', { name: 'Inventory' }).closest('li'),
    ).toHaveAttribute('data-state', 'needsRestart')
  })

  it('could not follow it now: says it is saved, as an alert, and reads the list again', async () => {
    vi.spyOn(modulesApi, 'select').mockRejectedValue(savedForNextStart)
    const user = userEvent.setup()
    renderIntel(<ModulesSettings />)
    await user.click(await screen.findByRole('switch', { name: 'Inventory' }))
    const reads = vi.mocked(modulesApi.get).mock.calls.length
    await user.click(screen.getByRole('button', { name: 'Apply 1 change' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Saved. It applies the next time the engine starts; no running session was stopped.',
    )
    // The list is read again after the answer: Apply reads nothing before it.
    await waitFor(() =>
      expect(vi.mocked(modulesApi.get).mock.calls.length).toBeGreaterThan(
        reads,
      ),
    )
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('applied at once: re-reads server-info, so the navigation and the module’s page follow it without a reload', async () => {
    vi.spyOn(modulesApi, 'select').mockResolvedValue(structuredClone(catalog))
    const queryClient = createTestQueryClient()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const user = userEvent.setup()
    renderIntel(<TurnOnModule module="inventory" />, { queryClient })
    await user.click(screen.getByRole('button', { name: 'Turn on Inventory' }))
    await waitFor(() =>
      expect(invalidate).toHaveBeenCalledWith({
        queryKey: queryKeys.serverInfo,
      }),
    )
    expect(screen.queryByText('Restarting the engine…')).toBeNull()
  })

  it('not saved: says nothing changed as an alert', async () => {
    vi.spyOn(modulesApi, 'select').mockRejectedValue(
      new ApiError(503, 'modules_not_recorded', 'not recorded'),
    )
    const user = userEvent.setup()
    renderIntel(<ModulesSettings />)
    await user.click(await screen.findByRole('switch', { name: 'Inventory' }))
    await user.click(screen.getByRole('button', { name: 'Apply 1 change' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'The module selection could not be saved. Nothing changed.',
    )
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('Turn on taken for the next start: says when it applies in place of the button', async () => {
    vi.spyOn(modulesApi, 'select').mockResolvedValue({
      ...structuredClone(catalog),
      restart_required: true,
    })
    const user = userEvent.setup()
    renderIntel(<TurnOnModule module="inventory" />)
    await user.click(screen.getByRole('button', { name: 'Turn on Inventory' }))
    expect(
      await screen.findByText(
        'Saved. It applies the next time the engine starts; no running session was stopped.',
      ),
    ).toBeVisible()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Turn on Inventory' }),
    ).toBeNull()
  })

  it('Turn on that runs at once says so, although a module changed before still waits', async () => {
    const answer = structuredClone(catalog)
    for (const module of answer.modules)
      if (module.name === 'inventory') {
        module.selected = true
        module.running = true
      }
    vi.spyOn(modulesApi, 'select').mockResolvedValue({
      ...answer,
      restart_required: true,
    })
    const user = userEvent.setup()
    renderIntel(<TurnOnModule module="inventory" />)
    await user.click(screen.getByRole('button', { name: 'Turn on Inventory' }))
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith(
        'Applied. No session was stopped.',
        undefined,
      ),
    )
    expect(
      screen.queryByText(/applies the next time the engine starts/),
    ).toBeNull()
  })

  it('Turn on that could not be followed now: says so in place of the button', async () => {
    vi.spyOn(modulesApi, 'select').mockRejectedValue(savedForNextStart)
    const user = userEvent.setup()
    renderIntel(<TurnOnModule module="inventory" />)
    await user.click(screen.getByRole('button', { name: 'Turn on Inventory' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Saved. It applies the next time the engine starts; no running session was stopped.',
    )
    expect(
      screen.queryByRole('button', { name: 'Turn on Inventory' }),
    ).toBeNull()
  })
})

describe('when the restart does not end cleanly', () => {
  const restartingCatalog = () => ({
    ...structuredClone(catalog),
    restarting: true,
  })

  it('Turn on says the engine is still restarting after the wait gives up, and re-reads the modules anyway', async () => {
    vi.spyOn(modulesApi, 'select').mockResolvedValue(restartingCatalog())
    const queryClient = createTestQueryClient()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const user = userEvent.setup()
    renderIntel(<TurnOnModule module="inventory" />, { queryClient })
    await user.click(screen.getByRole('button', { name: 'Turn on Inventory' }))
    expect(
      await screen.findByText('Restarting the engine…'),
    ).toBeInTheDocument()
    await act(async () => restart.resolve(false))
    expect(
      await screen.findByText('Still restarting. Reload the page.'),
    ).toBeInTheDocument()
    expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.serverInfo })
  })

  it('Turn on still re-reads server-info when the page is left during the restart', async () => {
    vi.spyOn(modulesApi, 'select').mockResolvedValue(restartingCatalog())
    const queryClient = createTestQueryClient()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const user = userEvent.setup()
    const view = renderIntel(<TurnOnModule module="inventory" />, {
      queryClient,
    })
    await user.click(screen.getByRole('button', { name: 'Turn on Inventory' }))
    await screen.findByText('Restarting the engine…')
    view.unmount()
    expect(invalidate).not.toHaveBeenCalledWith({
      queryKey: queryKeys.serverInfo,
    })
    await act(async () => restart.resolve(true))
    expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.serverInfo })
  })

  it('Apply says the engine is still restarting after the wait gives up', async () => {
    vi.spyOn(modulesApi, 'select').mockResolvedValue(restartingCatalog())
    const user = userEvent.setup()
    renderIntel(<ModulesSettings />)
    await user.click(await screen.findByRole('switch', { name: 'Inventory' }))
    await user.click(screen.getByRole('button', { name: 'Apply 1 change' }))
    await screen.findByText('Restarting the engine…')
    await act(async () => restart.resolve(false))
    expect(
      await screen.findByText('Still restarting. Reload the page.'),
    ).toBeInTheDocument()
  })
})

describe('says before a change whether it applies now or at the next start (applies_live)', () => {
  const live: ModuleSelection = {
    modules: [
      { name: 'finops', selected: false, running: false, applies_live: true },
      { name: 'eventing', selected: true, running: true, applies_live: false },
      {
        name: 'health',
        selected: false,
        running: false,
        applies_live: undefined as unknown as boolean,
      },
    ],
    running_sessions: 1,
  }
  beforeEach(() => {
    vi.mocked(modulesApi.get).mockResolvedValue(structuredClone(live))
  })

  it('a row that will change says when its change applies', async () => {
    const user = userEvent.setup()
    renderIntel(<ModulesSettings />)
    const cost = await screen.findByRole('switch', { name: 'Cost' })
    const costRow = cost.closest('li')!
    // Nothing is said before the row changes.
    expect(within(costRow).queryByText('Applies now')).toBeNull()
    await user.click(cost)
    expect(within(costRow).getByText('Applies now')).toBeInTheDocument()
    const eventing = screen.getByRole('switch', { name: 'Eventing' })
    await user.click(eventing)
    expect(
      within(eventing.closest('li')!).getByText('Applies at the next start'),
    ).toBeInTheDocument()
    // Turned back, the row says nothing again.
    await user.click(cost)
    expect(within(costRow).queryByText('Applies now')).toBeNull()
  })

  it('a module applied at the next start holds back no other: each pending row says its own', async () => {
    const user = userEvent.setup()
    renderIntel(<ModulesSettings />)
    const cost = await screen.findByRole('switch', { name: 'Cost' })
    await user.click(cost)
    const eventing = screen.getByRole('switch', { name: 'Eventing' })
    await user.click(eventing)
    expect(
      within(cost.closest('li')!).getByText('Applies now'),
    ).toBeInTheDocument()
    expect(
      within(eventing.closest('li')!).getByText('Applies at the next start'),
    ).toBeInTheDocument()
  })

  it('a save applied in part says so, and each row says whether it runs or needs the restart', async () => {
    vi.spyOn(modulesApi, 'select').mockResolvedValue({
      ...structuredClone(live),
      modules: [
        { name: 'finops', selected: true, running: true, applies_live: true },
        {
          name: 'eventing',
          selected: false,
          running: true,
          applies_live: false,
        },
      ],
      restart_required: true,
    })
    const user = userEvent.setup()
    renderIntel(<ModulesSettings />)
    await user.click(await screen.findByRole('switch', { name: 'Cost' }))
    await user.click(screen.getByRole('switch', { name: 'Eventing' }))
    await user.click(screen.getByRole('button', { name: 'Apply 2 changes' }))
    const said =
      'Applied. What is marked “Needs restart” applies the next time the engine starts; no running session was stopped.'
    expect(await screen.findByText(said)).toBeVisible()
    expect(toast.success).toHaveBeenCalledWith(said, undefined)
    const row = (name: string) =>
      screen.getByRole('switch', { name }).closest('li')!
    expect(row('Cost')).toHaveAttribute('data-state', 'on')
    expect(row('Eventing')).toHaveAttribute('data-state', 'needsRestart')
    expect(within(row('Eventing')).getByText('Needs restart')).toBeVisible()
  })

  it('an engine that does not say when a change applies: the row says nothing about it', async () => {
    const user = userEvent.setup()
    renderIntel(<ModulesSettings />)
    const health = await screen.findByRole('switch', { name: 'Health' })
    await user.click(health)
    const row = health.closest('li')!
    expect(within(row).queryByText('Applies now')).toBeNull()
    expect(within(row).queryByText('Applies at the next start')).toBeNull()
  })

  it('a module’s own page says when Turn on applies, before it is pressed', async () => {
    const { unmount } = renderIntel(<TurnOnPage module="finops" />)
    expect(
      await screen.findByRole('button', { name: 'Turn on' }),
    ).toBeInTheDocument()
    expect(screen.getByText('Applies now')).toBeInTheDocument()
    unmount()
    vi.mocked(modulesApi.get).mockResolvedValue({
      running_sessions: 0,
      modules: [
        {
          name: 'eventing',
          selected: false,
          running: false,
          applies_live: false,
        },
      ],
    })
    renderIntel(<TurnOnPage module="eventing" />)
    expect(
      await screen.findByText('Applies at the next start'),
    ).toBeInTheDocument()
  })
})

// V16: the modules are grouped by the area of their page, one boxed list per area,
// each row with its switch; a Business module is tagged and never shows On on Community.
describe('Settings > Modules: groups by area, Business tagged', () => {
  const renderWith = (
    modules: ModuleSelection['modules'],
    facts: Record<string, unknown> = {},
    activation?: Awaited<ReturnType<typeof consoleApi.getActivation>>,
  ) => {
    vi.spyOn(modulesApi, 'get').mockResolvedValue({
      running_sessions: 0,
      modules,
    })
    // A Community build answers 501 here; a Business build answers families.
    // Mocked in every case so the block does not depend on the environment.
    if (activation) {
      vi.spyOn(consoleApi, 'getActivation').mockResolvedValue(activation)
    } else {
      vi.spyOn(consoleApi, 'getActivation').mockRejectedValue(
        new ApiError(501, 'not_implemented', 'not in this build'),
      )
    }
    const queryClient = createTestQueryClient()
    queryClient.setQueryData(queryKeys.serverInfo, {
      version: 'test',
      engine: 'olivares',
      setup_required: false,
      license: { status: 'none', licensee: '' },
      edition: 'community',
      ...facts,
    })
    renderIntel(<ModulesSettings />, { queryClient })
  }
  const areaOf = (switchName: string | RegExp) =>
    screen
      .getByRole('switch', { name: switchName })
      .closest('section')!
      .querySelector('h3')!.textContent

  it('lists each module under the area of its page, in the order of the navigation, and a module with no page under System', async () => {
    renderWith([
      {
        name: 'sessions',
        selected: true,
        running: true,
        always_on: true,
        applies_live: true,
      },
      {
        name: 'no-such-page-module',
        selected: false,
        running: false,
        applies_live: true,
      },
    ])
    await screen.findByRole('switch', { name: 'Sessions' })
    expect(areaOf('Sessions')).toBe('AI')
    expect(areaOf(/no.such.page.module/i)).toBe('System & settings')
    const headings = within(screen.getByRole('region', { name: 'Modules' }))
      .getAllByRole('heading', { level: 3 })
      .map((h) => h.textContent)
    expect(headings).toEqual(['AI', 'System & settings'])
  })

  it('lists every module once, none dropped for want of an area', async () => {
    renderWith(structuredClone(catalog).modules)
    await screen.findByRole('switch', { name: 'Sessions' })
    expect(
      within(screen.getByRole('region', { name: 'Modules' })).getAllByRole(
        'switch',
      ),
    ).toHaveLength(catalog.modules.length)
  })

  it('tags a Business module on Community, off and unable to be turned on', async () => {
    renderWith([
      { name: 'adoption', selected: false, running: false, applies_live: true },
    ])
    const adoption = (
      await screen.findByRole('switch', { name: 'Adoption' })
    ).closest('li')!
    expect(within(adoption).getByText('Olivares AI Business')).toBeVisible()
    expect(within(adoption).getByRole('switch')).not.toBeChecked()
    expect(within(adoption).getByRole('switch')).toBeDisabled()
    expect(within(adoption).queryByText('On')).toBeNull()
  })

  it('tags a module with the family that sells it, and no other row', async () => {
    renderWith(
      [
        { name: 'finops', selected: true, running: true, applies_live: true },
        {
          name: 'sessions',
          selected: true,
          running: true,
          always_on: true,
          applies_live: true,
        },
      ],
      { edition: 'business' },
      {
        edition: 'business',
        restart_required: false,
        addons: [],
        presets: [],
        families: [
          {
            key: 'regulated',
            title: 'Regulated Operations',
            addons: [],
            active: [],
            modules: ['finops'],
          },
        ],
      },
    )
    const finops = (
      await screen.findByRole('switch', { name: 'Cost' })
    ).closest('li')!
    expect(
      await within(finops).findByText('Regulated Operations'),
    ).toBeVisible()
    const sessions = screen
      .getByRole('switch', { name: 'Sessions' })
      .closest('li')!
    expect(within(sessions).queryByText('Regulated Operations')).toBeNull()
  })

  it('shows no family badge on a Community build, which makes no activation read', async () => {
    renderWith([
      { name: 'finops', selected: true, running: true, applies_live: true },
      {
        name: 'sessions',
        selected: true,
        running: true,
        always_on: true,
        applies_live: true,
      },
    ])
    await screen.findByRole('switch', { name: 'Cost' })
    // The read is disabled on Community (modules-settings.tsx:217-222), so it is never made.
    expect(vi.mocked(consoleApi.getActivation)).not.toHaveBeenCalled()
    expect(screen.queryByText('Regulated Operations')).toBeNull()
    expect(
      within(
        screen.getByRole('switch', { name: 'Cost' }).closest('li')!,
      ).queryByText(/Regulated|Identity|Compliance/),
    ).toBeNull()
  })

  it('shows Unavailable and a localized reason when Documents lacks its converter', async () => {
    expect(
      moduleRowState({
        name: 'documents',
        selected: true,
        running: false,
        applies_live: true,
        unavailable_code: 'converter_missing',
        unavailable_reason: 'raw English text from engine',
      }),
    ).toBe('unavailable')
    renderWith([
      {
        name: 'documents',
        selected: true,
        running: false,
        applies_live: true,
        unavailable_code: 'converter_missing',
        unavailable_reason: 'raw English text from engine',
      },
      {
        name: 'sessions',
        selected: true,
        running: true,
        always_on: true,
        applies_live: true,
      },
    ])
    const row = (
      await screen.findByRole('switch', { name: 'Documents' })
    ).closest('li')!
    expect(row).toHaveAttribute('data-state', 'unavailable')
    expect(within(row).getByText('Unavailable')).toBeVisible()
    expect(within(row).getByText(/olivares-documents/i)).toBeVisible()
    expect(within(row).queryByText('raw English text from engine')).toBeNull()
  })
})
