// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  createTestQueryClient,
  renderIntel,
  screen,
  userEvent,
  within,
} from '@/test/intel'
import { governanceApi } from '@/features/governance/api'
import { ApiError } from '@/lib/api/errors'
import { useModulesStore } from '@/stores/modules'
import { useWorkspaceStore } from '@/stores/workspace'
import { gitpublishApi, gitpublishKeys } from './api'
import { GitPublicationView } from './gitpublish-view'
import type { HostPullRequest, PublicationTarget } from './types'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: 'tenant-1', can: () => true }),
}))

const github: PublicationTarget = {
  id: 'tg-1',
  workspace_id: 'ws-1',
  host: 'github',
  repository: 'acme/app',
  push_prefix: 'agents/',
  merge_bases: ['main'],
  version: 2,
}

const opened: HostPullRequest = {
  number: 12,
  title: 'Opened on the host',
  state: 'open',
  url: 'https://github.com/acme/app/pull/12',
  head_ref: 'feature/a',
  base_ref: 'main',
  updated_at: '2026-11-14T10:00:00Z',
}
const draft: HostPullRequest = {
  number: 11,
  title: 'Still a draft',
  state: 'draft',
  url: 'https://github.com/acme/app/pull/11',
  head_ref: 'agents/b',
  base_ref: 'main',
}

beforeEach(() => {
  vi.restoreAllMocks()
  useWorkspaceStore.getState().setActiveWorkspace('ws-1', 'Agents')
  useModulesStore.getState().setOff([])
  vi.spyOn(gitpublishApi, 'targets').mockResolvedValue({ items: [github] })
  // The console opened nothing: every pull request below comes from the host.
  vi.spyOn(gitpublishApi, 'intents').mockResolvedValue({ items: [] })
  vi.spyOn(governanceApi, 'listApprovals').mockResolvedValue({
    items: [],
    has_more: false,
  })
})

async function showPullRequests() {
  await userEvent.click(
    await screen.findByRole('radio', { name: 'Pull requests' }),
  )
}

describe('the open pull requests on the host', () => {
  it('lists every open pull request the host shows, with its state and link, though none was opened here', async () => {
    const read = vi
      .spyOn(gitpublishApi, 'pullRequests')
      .mockResolvedValue({ items: [opened, draft], has_more: false })
    const client = createTestQueryClient()
    renderIntel(<GitPublicationView />, { queryClient: client })
    await screen.findByRole('table', { name: 'Publication targets' })
    // Opening the page reads no host: only the Pull requests view does.
    expect(read).not.toHaveBeenCalled()
    await showPullRequests()
    const table = await screen.findByRole('table', {
      name: 'Open on the host',
    })
    const rows = within(table).getAllByRole('row').slice(1)
    expect(rows).toHaveLength(2)
    const link = within(rows[0]!).getByRole('link', {
      name: '#12 Opened on the host',
    })
    expect(link).toHaveAttribute('href', 'https://github.com/acme/app/pull/12')
    expect(link).toHaveAttribute('target', '_blank')
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    expect(rows[0]).toHaveTextContent('feature/a → main')
    expect(within(rows[0]!).getByText('Open')).toBeVisible()
    expect(within(rows[0]!).getByText('acme/app, under agents/')).toBeVisible()
    expect(
      within(rows[1]!).getByRole('link', { name: '#11 Still a draft' }),
    ).toHaveAttribute('href', 'https://github.com/acme/app/pull/11')
    expect(within(rows[1]!).getByText('Draft')).toBeVisible()
    expect(read).toHaveBeenCalledWith('tg-1')
    // The list is the tenant's: its key names the tenant it was read in.
    expect(
      client.getQueryData(gitpublishKeys.pullRequests('tenant-1', 'tg-1')),
    ).toEqual({ items: [opened, draft], has_more: false })
  })

  it('reads no plain Git remote, which has no pull requests, and lists one pull request once', async () => {
    const plain: PublicationTarget = { ...github, id: 'tg-3', host: 'git' }
    const twin: PublicationTarget = {
      ...github,
      id: 'tg-2',
      push_prefix: 'bots/',
    }
    vi.spyOn(gitpublishApi, 'targets').mockResolvedValue({
      items: [github, twin, plain],
    })
    const read = vi
      .spyOn(gitpublishApi, 'pullRequests')
      .mockResolvedValue({ items: [opened], has_more: false })
    renderIntel(<GitPublicationView />)
    await showPullRequests()
    const table = await screen.findByRole('table', {
      name: 'Open on the host',
    })
    expect(within(table).getAllByRole('row').slice(1)).toHaveLength(1)
    expect(read.mock.calls.map(([id]) => id).sort()).toEqual(['tg-1', 'tg-2'])
  })

  it('says the host has more than it lists', async () => {
    vi.spyOn(gitpublishApi, 'pullRequests').mockResolvedValue({
      items: [opened],
      has_more: true,
    })
    renderIntel(<GitPublicationView />)
    await showPullRequests()
    expect(
      await screen.findByText(
        'The host has more open pull requests: these are the 1 updated last.',
      ),
    ).toBeVisible()
  })

  it('says none is open when the host lists none', async () => {
    vi.spyOn(gitpublishApi, 'pullRequests').mockResolvedValue({
      items: [],
      has_more: false,
    })
    renderIntel(<GitPublicationView />)
    await showPullRequests()
    expect(
      await screen.findByText('No pull request is open on the host'),
    ).toBeVisible()
  })

  it.each([
    [
      502,
      'host_credential_refused',
      'The host refused the credential of acme/app, under agents/',
    ],
    [
      503,
      'host_rate_limited',
      'The host of acme/app, under agents/ is limiting requests',
    ],
    [
      502,
      'host_unavailable',
      'The host of acme/app, under agents/ could not be reached',
    ],
    [
      422,
      'binding_not_approved',
      'The open pull requests of acme/app, under agents/ could not be read',
    ],
  ])('names a %i %s, never an empty list', async (status, code, title) => {
    vi.spyOn(gitpublishApi, 'pullRequests').mockRejectedValue(
      new ApiError(status, code, code),
    )
    renderIntel(<GitPublicationView />)
    await showPullRequests()
    expect(await screen.findByText(title)).toBeVisible()
    expect(
      screen.queryByText('No pull request is open on the host'),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('table', { name: 'Open on the host' }),
    ).not.toBeInTheDocument()
  })

  it('offers Retry on a failed host read, and reads the host again', async () => {
    const read = vi
      .spyOn(gitpublishApi, 'pullRequests')
      .mockRejectedValueOnce(
        new ApiError(502, 'host_unavailable', 'host_unavailable'),
      )
      .mockResolvedValue({ items: [opened], has_more: false })
    renderIntel(<GitPublicationView />)
    await showPullRequests()
    await screen.findByText(
      'The host of acme/app, under agents/ could not be reached',
    )
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(
      await screen.findByRole('table', { name: 'Open on the host' }),
    ).toBeVisible()
    expect(read).toHaveBeenCalledTimes(2)
  })

  it('says a refused read is about access, calm and without Retry', async () => {
    vi.spyOn(gitpublishApi, 'pullRequests').mockRejectedValue(
      new ApiError(403, 'forbidden', 'forbidden'),
    )
    renderIntel(<GitPublicationView />)
    await showPullRequests()
    expect(
      await screen.findByText(
        'You do not have access to acme/app, under agents/.',
      ),
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Retry' }),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText('No pull request is open on the host'),
    ).not.toBeInTheDocument()
  })

  it('says the module is off, not that the read failed, when the engine answers module_not_enabled (EU20)', async () => {
    vi.spyOn(gitpublishApi, 'pullRequests').mockRejectedValue(
      new ApiError(404, 'module_not_enabled', 'module_not_enabled'),
    )
    renderIntel(<GitPublicationView />)
    await showPullRequests()
    expect(
      await screen.findByText(/is not enabled on this installation/),
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Retry' }),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText('No pull request is open on the host'),
    ).not.toBeInTheDocument()
  })
})
