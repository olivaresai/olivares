// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { act } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { renderIntel, screen, waitFor, within } from '@/test/intel'
import { ApiError } from '@/lib/api/errors'
import { formatDate, formatDateTime } from '@/lib/format'
import { authApi } from '@/lib/api/endpoints'
import { consoleApi, type HealthSummaryDTO } from '@/features/console/api'
import { buttonVariants } from '@/components/ui/button'
import { cn } from '@/lib/utils'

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
  UpdatesSettings,
  updatesApi,
  type EngineUpdate,
} from './updates-settings'

const available: EngineUpdate = {
  edition: 'community',
  version: '0.2',
  channel: 'stable',
  available: '0.3',
  update_available: true,
  released_at: '2026-10-16T00:00:00Z',
  notes: 'Adds the Updates page.\nFixes a typo.',
  security: true,
  advisories: ['CVE-2026-0001'],
  running_sessions: 2,
}

beforeEach(() => {
  vi.restoreAllMocks()
  // The engine's automatic check (health summary): none has run unless a test says so.
  vi.spyOn(consoleApi, 'healthSummary').mockResolvedValue(
    {} as HealthSummaryDTO,
  )
})

describe('Settings > Updates', () => {
  it('does not claim a verified signature or publication date when release metadata is absent', async () => {
    const get = vi.spyOn(updatesApi, 'get').mockResolvedValue({
      edition: 'enterprise',
      version: '0.10',
      update_available: false,
      check_error: 'The signed release could not be checked.',
      running_sessions: 0,
    })
    renderIntel(<UpdatesSettings />)
    const facts = await screen.findByRole('list', { name: 'Release' })
    expect(within(facts).getByText('Release signature')).toBeVisible()
    expect(within(facts).getAllByText('Not reported')).toHaveLength(2)
    expect(within(facts).queryByText('Signed')).not.toBeInTheDocument()
    expect(
      screen.getByRole('heading', { name: 'How updating works' }),
    ).toBeVisible()
    expect(
      screen.getByRole('link', { name: 'Rollback instructions' }),
    ).toHaveAttribute(
      'href',
      'https://docs.olivares.ai/how-to/upgrade-and-rollback/',
    )
    get.mockResolvedValue({
      ...available,
      manifest_verified: true,
    })
    await userEvent
      .setup()
      .click(screen.getByRole('button', { name: 'Check again' }))
    expect(await within(facts).findByText('Signed')).toBeVisible()
  })

  it('names the running version, the newest release, its notes and the way to update', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue(available)
    renderIntel(<UpdatesSettings />)
    expect(await screen.findByText('Update available')).toBeInTheDocument()
    const facts = screen.getByRole('list', { name: 'Release' })
    expect(within(facts).getByText('0.2')).toBeInTheDocument()
    expect(within(facts).getByText('0.3')).toBeInTheDocument()
    expect(within(facts).getByText('stable')).toBeInTheDocument()
    expect(within(facts).getByText('Olivares AI Community')).toBeInTheDocument()
    expect(screen.getByText(/Adds the Updates page\./)).toBeInTheDocument()
    expect(screen.getByText('CVE-2026-0001')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Update to 0.3' })).toBeEnabled()
  })

  it('shows what the pre-upgrade check found with the check that ran it', async () => {
    const warning =
      'folder refused at every use (organization acme, folder /srv/old): it lies outside the data directory'
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      ...available,
      checked_at: '2026-11-18T07:00:00Z',
      warnings: [warning],
    })
    renderIntel(<UpdatesSettings />)
    const precheck = await screen.findByRole('region', {
      name: 'Before this update',
    })
    expect(within(precheck).getByText(warning)).toBeInTheDocument()
    expect(
      within(precheck).queryByText(
        'The check found nothing to fix before installing.',
      ),
    ).toBeNull()
  })

  it('says the pre-upgrade check found nothing only after a check that ran', async () => {
    const get = vi.spyOn(updatesApi, 'get').mockResolvedValue({
      ...available,
      checked_at: '2026-11-18T07:00:00Z',
    })
    const { unmount } = renderIntel(<UpdatesSettings />)
    const precheck = await screen.findByRole('region', {
      name: 'Before this update',
    })
    expect(
      within(precheck).getByText(
        'The check found nothing to fix before installing.',
      ),
    ).toBeInTheDocument()
    unmount()

    // Before any check, and when the check could not run, the page claims nothing.
    for (const update of [
      available,
      {
        ...available,
        checked_at: '2026-11-18T07:00:00Z',
        check_error: 'fetch manifest: 404 Not Found',
      },
    ]) {
      get.mockResolvedValue(update)
      const view = renderIntel(<UpdatesSettings />)
      expect(await screen.findByText('0.2')).toBeInTheDocument()
      expect(
        screen.queryByRole('region', { name: 'Before this update' }),
      ).toBeNull()
      view.unmount()
    }
  })

  it('offers nothing to install when the engine is on the newest release', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      ...available,
      version: '0.3',
      update_available: false,
      security: false,
      advisories: [],
    })
    renderIntel(<UpdatesSettings />)
    expect(await screen.findByText('Up to date')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Update to/ })).toBeNull()
  })

  it('keeps the running version and says why when the channel cannot be checked', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      edition: 'community',
      version: '0.2',
      channel: '',
      update_available: false,
      check_error: 'fetch manifest: 404 Not Found',
      running_sessions: 0,
    })
    renderIntel(<UpdatesSettings />)
    expect(
      await screen.findByText('fetch manifest: 404 Not Found'),
    ).toBeInTheDocument()
    expect(screen.getByText('Could not check for updates')).toBeInTheDocument()
    expect(screen.getByText('0.2')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Update to/ })).toBeNull()
    expect(screen.getByRole('button', { name: 'Check again' })).toBeEnabled()
  })

  it('says so when this engine cannot update from the console', async () => {
    vi.spyOn(updatesApi, 'get').mockRejectedValue(
      new ApiError(501, 'updates_unavailable', 'unavailable'),
    )
    renderIntel(<UpdatesSettings />)
    expect(
      await screen.findByText(
        'Updates cannot be installed from the console on this engine. Run olivares upgrade on the server.',
      ),
    ).toBeInTheDocument()
  })

  it('asks first, says how many sessions stop, installs, waits for the engine and reads the new version', async () => {
    const get = vi.spyOn(updatesApi, 'get').mockResolvedValue(available)
    const apply = vi
      .spyOn(updatesApi, 'apply')
      .mockResolvedValue({ ...available, restarting: true })
    const user = userEvent.setup()
    renderIntel(<UpdatesSettings />)
    await user.click(
      await screen.findByRole('button', { name: 'Update to 0.3' }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByText(/2 running sessions stop/),
    ).toBeInTheDocument()
    expect(apply).not.toHaveBeenCalled()
    await user.click(
      within(dialog).getByRole('button', { name: 'Install and restart' }),
    )
    await waitFor(() => expect(apply).toHaveBeenCalledTimes(1))
    expect(
      await screen.findByText('Restarting the engine…'),
    ).toBeInTheDocument()
    // Until the engine is back the page does not claim to be current, and does not offer
    // the install a second time.
    expect(screen.queryByText('Up to date')).toBeNull()
    expect(screen.getByRole('button', { name: 'Update to 0.3' })).toBeDisabled()
    const reads = get.mock.calls.length
    get.mockResolvedValue({
      ...available,
      version: '0.3',
      update_available: false,
    })
    await act(async () => restart.resolve(true))
    await waitFor(() => expect(get.mock.calls.length).toBeGreaterThan(reads))
    expect(await screen.findByText('Up to date')).toBeInTheDocument()
    expect(screen.queryByText('Restarting the engine…')).toBeNull()
  })

  it('shows the refusal and installs nothing when upgrade refuses', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue(available)
    vi.spyOn(updatesApi, 'apply').mockRejectedValue(
      new ApiError(
        409,
        'update_refused',
        'update refused: /usr/bin is not writable',
      ),
    )
    const user = userEvent.setup()
    renderIntel(<UpdatesSettings />)
    await user.click(
      await screen.findByRole('button', { name: 'Update to 0.3' }),
    )
    await user.click(
      within(await screen.findByRole('dialog')).getByRole('button', {
        name: 'Install and restart',
      }),
    )
    expect(
      await screen.findByText('update refused: /usr/bin is not writable'),
    ).toBeInTheDocument()
    expect(screen.queryByText('Restarting the engine…')).toBeNull()
  })

  it('waits for the engine instead of calling it refused when the answer to an apply is lost', async () => {
    const get = vi.spyOn(updatesApi, 'get').mockResolvedValue(available)
    vi.spyOn(updatesApi, 'apply').mockRejectedValue(
      new TypeError('Failed to fetch'),
    )
    const user = userEvent.setup()
    renderIntel(<UpdatesSettings />)
    await user.click(
      await screen.findByRole('button', { name: 'Update to 0.3' }),
    )
    await user.click(
      within(await screen.findByRole('dialog')).getByRole('button', {
        name: 'Install and restart',
      }),
    )
    expect(
      await screen.findByText('Restarting the engine…'),
    ).toBeInTheDocument()
    expect(screen.queryByRole('alert')).toBeNull()
    const reads = get.mock.calls.length
    await act(async () => restart.resolve(true))
    await waitFor(() => expect(get.mock.calls.length).toBeGreaterThan(reads))
  })

  it('says when the engine has not come back on the new version', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue(available)
    vi.spyOn(updatesApi, 'apply').mockResolvedValue({
      ...available,
      restarting: true,
    })
    const user = userEvent.setup()
    renderIntel(<UpdatesSettings />)
    await user.click(
      await screen.findByRole('button', { name: 'Update to 0.3' }),
    )
    await user.click(
      within(await screen.findByRole('dialog')).getByRole('button', {
        name: 'Install and restart',
      }),
    )
    await screen.findByText('Restarting the engine…')
    await act(async () => restart.resolve(false))
    expect(
      await screen.findByText(/has not come back on the new version yet/),
    ).toBeInTheDocument()
  })

  it('says a newer binary is installed and waits for a restart', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      ...available,
      update_available: false,
      restart_required: true,
    })
    renderIntel(<UpdatesSettings />)
    expect(
      await screen.findByText(/Restart the engine with its service manager/),
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Update to/ })).toBeNull()
  })
})

it('offers a backup and rollback guidance before installing the signed update', async () => {
  vi.spyOn(updatesApi, 'get').mockResolvedValue(available)
  const apply = vi.spyOn(updatesApi, 'apply')
  const user = userEvent.setup()
  renderIntel(<UpdatesSettings />)
  await user.click(await screen.findByRole('button', { name: 'Update to 0.3' }))
  const dialog = await screen.findByRole('dialog')
  expect(
    within(dialog).getByRole('link', { name: 'Create a backup' }),
  ).toHaveAttribute('href', '/backups')
  expect(
    within(dialog).getByRole('link', { name: 'Rollback instructions' }),
  ).toHaveAttribute(
    'href',
    'https://docs.olivares.ai/how-to/upgrade-and-rollback/',
  )
  expect(apply).not.toHaveBeenCalled()
})

describe('Updates: the release block', () => {
  it('offers Update as a secondary action in the content, with no header primary', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue(available)
    const { default: UpdatesView } = await import('./updates-view')
    renderIntel(<UpdatesView />)
    const update = await screen.findByRole('button', { name: 'Update to 0.3' })
    expect(update.className).toBe(
      cn(buttonVariants({ variant: 'secondary', size: 'sm' })),
    )
    // In the release block, never in the page's header.
    expect(update.closest('[data-slot="card"]')).not.toBeNull()
    const header = document.querySelector('[data-slot="page-header"]')
    expect(header).not.toBeNull()
    expect(within(header as HTMLElement).queryAllByRole('button')).toHaveLength(
      0,
    )
    // No primary anywhere on the page: the update is not the one thing to do here.
    for (const button of screen.getAllByRole('button'))
      expect(button.className).not.toBe(
        cn(buttonVariants({ variant: 'primary' })),
      )
  })

  it('names the release, marks a verified one Signed, and keeps what is new to five lines', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      ...available,
      manifest_verified: true,
      notes: ['One', 'Two', 'Three', 'Four', 'Five', 'Six', 'Seven'].join('\n'),
    })
    renderIntel(<UpdatesSettings />)
    expect(
      await screen.findByRole('heading', { name: '0.3 is available' }),
    ).toBeInTheDocument()
    const facts = screen.getByRole('list', { name: 'Release' })
    expect(within(facts).getByText('Signed')).toBeVisible()
    const whatsNew = screen.getByRole('list', { name: "What's new" })
    expect(within(whatsNew).getAllByRole('listitem')).toHaveLength(5)
    expect(within(whatsNew).queryByText('Six')).toBeNull()
  })

  it('gives the way back as one paragraph with its command', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue(available)
    renderIntel(<UpdatesSettings />)
    const steps = await screen.findByRole('region', {
      name: 'How updating works',
    })
    expect(within(steps).getAllByRole('listitem')).toHaveLength(3)
    expect(
      within(steps).getByText('sudo olivares upgrade rollback'),
    ).toBeVisible()
  })

  // The Edition fact names what this person bought. The engine's build string is
  // "enterprise" for every licensed edition; server-info's licensed_edition says which.
  it.each<[string, 'community' | 'enterprise', string, string]>([
    [
      'an Engineer license on the licensed build',
      'enterprise',
      'engineer',
      'Olivares AI Engineer',
    ],
    [
      'a Business license on the licensed build',
      'enterprise',
      'business',
      'Olivares AI Business',
    ],
    [
      'an Enterprise license on the licensed build',
      'enterprise',
      'enterprise',
      'Olivares AI Business (Olivares AI Enterprise contract)',
    ],
    [
      'the licensed build with no live license',
      'enterprise',
      'community',
      'Olivares AI Community',
    ],
    [
      'a Community build holding an Engineer license',
      'community',
      'engineer',
      'Olivares AI Community',
    ],
  ])('names the edition: %s', async (_case, build, licensed, name) => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      ...available,
      edition: build,
    })
    vi.spyOn(authApi, 'serverInfo').mockResolvedValue({
      edition: build,
      licensed_edition: licensed,
    } as Awaited<ReturnType<typeof authApi.serverInfo>>)
    renderIntel(<UpdatesSettings />)
    const facts = await screen.findByRole('list', { name: 'Release' })
    const edition = within(facts).getByText('Edition').parentElement!
    await waitFor(() => expect(edition).toHaveTextContent(`Edition${name}`))
  })
})

// Opening Updates asks the release channel nothing: the engine answers what it knows
// and its last check. «Check again» is the one act that asks the channel.
describe('Settings > Updates: the channel is asked only on request', () => {
  it('opens on the last check, and asks the channel only from Check again', async () => {
    const get = vi.spyOn(updatesApi, 'get').mockResolvedValue({
      edition: 'community',
      version: '0.2',
      update_available: false,
      running_sessions: 0,
    })
    renderIntel(<UpdatesSettings />)
    expect(await screen.findByText('Not checked yet')).toBeInTheDocument()
    expect(screen.queryByText('Up to date')).toBeNull()
    expect(get).toHaveBeenCalledTimes(1)
    expect(get.mock.calls[0]).toEqual([])

    get.mockResolvedValue({
      ...available,
      version: '0.3',
      update_available: false,
      checked_at: '2026-11-16T08:00:00Z',
    })
    await userEvent
      .setup()
      .click(screen.getByRole('button', { name: 'Check again' }))
    expect(await screen.findByText('Up to date')).toBeInTheDocument()
    expect(get).toHaveBeenLastCalledWith({ check: true })
    expect(
      screen.getByText(`Checked ${formatDateTime('2026-11-16T08:00:00Z')}`),
    ).toBeInTheDocument()
  })

  // A check that fails says so: the status the page opened on stays, and the failure
  // is told where an apply's refusal is, not swallowed when the spinner stops.
  it.each([
    [
      'the engine answers 503',
      new ApiError(503, 'unavailable', 'The release channel is unreachable.'),
      'The release channel is unreachable.',
    ],
    [
      'the request never arrives',
      new TypeError('Failed to fetch'),
      'The update status could not be read. Try again.',
    ],
  ])('tells a failed Check again when %s', async (_case, failure, told) => {
    const get = vi.spyOn(updatesApi, 'get').mockResolvedValue({
      edition: 'community',
      version: '0.2',
      update_available: false,
      running_sessions: 0,
    })
    renderIntel(<UpdatesSettings />)
    expect(await screen.findByText('Not checked yet')).toBeInTheDocument()

    get.mockRejectedValue(failure)
    await userEvent
      .setup()
      .click(screen.getByRole('button', { name: 'Check again' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(told)
    expect(get).toHaveBeenLastCalledWith({ check: true })
    expect(screen.getByText('Not checked yet')).toBeInTheDocument()
  })
})

// Operations announces the release the engine's automatic check found (the health
// summary's update status), and opening Updates said "Not checked yet": two checks, and
// the page read only its own. It names that release with the time of that check.
describe('Settings > Updates: the automatic check', () => {
  const running: EngineUpdate = {
    edition: 'community',
    version: '1.0.4',
    update_available: false,
    running_sessions: 0,
  }
  const autoCheck = (
    over: Partial<NonNullable<HealthSummaryDTO['update']>> = {},
  ) =>
    vi.spyOn(consoleApi, 'healthSummary').mockResolvedValue({
      update: {
        enabled: true,
        channel: 'stable',
        current_version: '1.0.4',
        available: true,
        up_to_date: false,
        latest_version: '1.0.5',
        checked_at: '2026-12-17T09:00:00Z',
        ...over,
      },
    } as HealthSummaryDTO)
  const FOUND = `The automatic check on ${formatDateTime('2026-12-17T09:00:00Z')} found 1.0.5. Use Check again to see what's new and install it.`

  it('names the release the automatic check found, with the time of that check', async () => {
    const get = vi.spyOn(updatesApi, 'get').mockResolvedValue(running)
    autoCheck()
    renderIntel(<UpdatesSettings />)
    expect(await screen.findByText('1.0.5 is available')).toBeInTheDocument()
    expect(screen.getByText('Update available')).toBeInTheDocument()
    expect(screen.getByText(FOUND)).toBeInTheDocument()
    expect(screen.queryByText('Not checked yet')).toBeNull()
    // Still nothing asked of the channel: the automatic check is the engine's own.
    expect(get).toHaveBeenCalledTimes(1)
    expect(get.mock.calls[0]).toEqual([])
  })

  it('keeps a later check from this page over an older automatic one', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      ...running,
      channel: 'stable',
      available: '1.0.4',
      checked_at: '2026-12-17T10:00:00Z',
    })
    const summary = autoCheck()
    renderIntel(<UpdatesSettings />)
    expect(await screen.findByText('Up to date')).toBeInTheDocument()
    await waitFor(() => expect(summary).toHaveBeenCalled())
    await act(async () => {
      await summary.mock.results[0]?.value
    })
    expect(screen.getByText('Up to date')).toBeInTheDocument()
    expect(screen.queryByText(FOUND)).toBeNull()
  })

  it('does not name a release found for a version this engine no longer runs', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      ...running,
      version: '1.0.5',
    })
    const summary = autoCheck({ current_version: '1.0.4' })
    renderIntel(<UpdatesSettings />)
    expect(await screen.findByText('Not checked yet')).toBeInTheDocument()
    await waitFor(() => expect(summary).toHaveBeenCalled())
    await act(async () => {
      await summary.mock.results[0]?.value
    })
    expect(screen.getByText('Not checked yet')).toBeInTheDocument()
    expect(screen.queryByText(/The automatic check/)).toBeNull()
  })

  it('hides stale release details from an earlier manual check when the automatic one is newer', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      ...running,
      channel: 'stable',
      available: '1.0.4',
      checked_at: '2026-12-17T08:00:00Z',
      released_at: '2026-12-10T00:00:00Z',
      manifest_verified: true,
      security: true,
      advisories: ['CVE-2026-0001'],
      notes: 'Previous release note.',
    })
    autoCheck()
    renderIntel(<UpdatesSettings />)
    expect(await screen.findByText('1.0.5 is available')).toBeInTheDocument()
    expect(screen.getByText('Update available')).toBeInTheDocument()
    expect(screen.getByText(FOUND)).toBeInTheDocument()
    expect(
      screen.queryByText(`Checked ${formatDateTime('2026-12-17T08:00:00Z')}`),
    ).toBeNull()
    expect(screen.queryByText('Security release')).toBeNull()
    const facts = screen.getByRole('list', { name: 'Release' })
    expect(within(facts).queryByText('Newest release')).toBeNull()
    expect(
      within(facts).queryByText(formatDate('2026-12-10T00:00:00Z')),
    ).toBeNull()
    expect(within(facts).queryByText('Signed')).toBeNull()
    expect(within(facts).getAllByText('Not reported')).toHaveLength(2)
    expect(
      screen.queryByRole('region', { name: 'Before this update' }),
    ).toBeNull()
    expect(screen.queryByText('CVE-2026-0001')).toBeNull()
    expect(screen.queryByText('Previous release note.')).toBeNull()
  })

  it('prefers a newer automatic finding over an earlier failed manual check', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      ...running,
      checked_at: '2026-12-17T08:00:00Z',
      check_error: 'fetch manifest: 404 Not Found',
    })
    autoCheck()
    renderIntel(<UpdatesSettings />)
    expect(await screen.findByText('1.0.5 is available')).toBeInTheDocument()
    expect(screen.getByText('Update available')).toBeInTheDocument()
    expect(screen.getByText(FOUND)).toBeInTheDocument()
    expect(screen.queryByText('Could not check for updates')).toBeNull()
    expect(screen.queryByText('fetch manifest: 404 Not Found')).toBeNull()
    expect(
      screen.queryByText(`Checked ${formatDateTime('2026-12-17T08:00:00Z')}`),
    ).toBeNull()
  })
})
