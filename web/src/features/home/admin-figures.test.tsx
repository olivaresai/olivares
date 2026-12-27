// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, screen, userEvent, waitFor } from '@/test/intel'
import { expectNoRawI18nKeys } from '@/test/i18n-keys'
import { authApi } from '@/lib/api/endpoints'
import { consoleApi } from '@/features/console/api'
import { useModulesStore } from '@/stores/modules'
import { AdminFigures } from './admin-figures'
import './i18n'

const authState = vi.hoisted(() => ({
  can: (_p: string): boolean => true,
  activeTenant: 'demo' as string | null,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))

afterEach(() => {
  useModulesStore.setState({ off: new Set() })
  vi.restoreAllMocks()
  authState.can = () => true
  authState.activeTenant = 'demo'
})

const DAY = 24 * 60 * 60 * 1000
const inDays = (n: number) => new Date(Date.now() + n * DAY).toISOString()

/** server-info of the licensed build (its build string is "enterprise") or of Community. */
const serverInfo = (
  license: Record<string, unknown>,
  over: Record<string, unknown> = {},
) =>
  vi.spyOn(authApi, 'serverInfo').mockResolvedValue({
    version: '1.0',
    engine: 'sqlite',
    setup_required: false,
    edition: 'enterprise',
    licensed_edition: 'business',
    license: { licensee: 'Acme', ...license },
    ...over,
  } as never)

const members = (n: number) =>
  vi.spyOn(consoleApi, 'memberRoster').mockResolvedValue({
    items: Array.from({ length: n }, (_, i) => ({ user_id: `u${i}` })),
    has_more: false,
  } as never)

const figure = (name: RegExp) => screen.findByRole('link', { name })

describe('Overview: the license and the people, for an administrator', () => {
  it('names the licensed edition and when it runs out, and opens Settings › Edition', async () => {
    serverInfo({ status: 'valid', expires_at: inDays(200) })
    members(3)
    const { container } = renderIntel(<AdminFigures />)
    expect(
      await screen.findByRole('heading', { name: 'Your organization' }),
    ).toBeInTheDocument()
    const license = await figure(
      /^License\s+Olivares AI Business\s*Valid until /,
    )
    expect(license).toHaveAttribute('href', '/settings?section=edition')
    const people = await figure(/^People\s+3\s*Members of this organization$/)
    expect(people).toHaveAttribute('href', '/identity')
    expectNoRawI18nKeys(container)
  })

  it('says a licensed build without a license opens Business once one is added', async () => {
    serverInfo({ status: 'none' }, { licensed_edition: 'community' })
    members(1)
    renderIntel(<AdminFigures />)
    await figure(
      /^License\s+No license\s*A license opens Olivares AI Engineer or Business: Settings › Edition\.$/,
    )
  })

  it('warns before the license runs out, and says when it has', async () => {
    // Only a licence nothing on this server renews (renewed_by file) warns before its end
    // (8dd7eb8c): one the licence service renews has nothing to do and says Valid until.
    serverInfo({ status: 'valid', expires_at: inDays(10), renewed_by: 'file' })
    members(1)
    const first = renderIntel(<AdminFigures />)
    expect(
      await figure(/^License\s+Olivares AI Business\s*Expires on /),
    ).toBeInTheDocument()
    first.unmount()
    vi.restoreAllMocks()
    serverInfo({
      status: 'valid',
      expires_at: inDays(10),
      renewed_by: 'service',
    })
    members(1)
    const renewed = renderIntel(<AdminFigures />)
    expect(
      await figure(/^License\s+Olivares AI Business\s*Valid until /),
    ).toBeInTheDocument()
    renewed.unmount()
    vi.restoreAllMocks()
    serverInfo({
      status: 'expired',
      expires_at: inDays(-3),
      grace_until: inDays(4),
    })
    members(1)
    renderIntel(<AdminFigures />)
    expect(
      await figure(/^License\s+Olivares AI Business\s*Expired on /),
    ).toBeInTheDocument()
  })

  it('shows the people figure loading, and a failed read with Retry', async () => {
    serverInfo({ status: 'valid' })
    let refuse: (e: Error) => void = () => {}
    const read = vi
      .spyOn(consoleApi, 'memberRoster')
      .mockImplementationOnce(
        () => new Promise<never>((_, reject) => (refuse = reject)),
      )
      .mockResolvedValue({
        items: [{ user_id: 'u1' }],
        has_more: false,
      } as never)
    const { container } = renderIntel(<AdminFigures />)
    await waitFor(() =>
      expect(container.querySelector('[aria-busy="true"]')).not.toBeNull(),
    )
    refuse(new Error('down'))
    // The strip may hold other figures (health, findings) with a Retry of their own: this is the
    // People figure's.
    const people = (
      await screen.findByText('The member list could not be read.')
    ).closest('[data-slot="figure"]') as HTMLElement
    await userEvent
      .setup()
      .click(people.querySelector('button') as HTMLButtonElement)
    expect(
      await figure(/^People\s+1\s*Members of this organization$/),
    ).toBeInTheDocument()
    expect(read).toHaveBeenCalledTimes(2)
  })

  it('draws nothing on a Community build, and reads no member list', async () => {
    const info = serverInfo({ status: 'none' }, { edition: 'community' })
    const read = members(2)
    const { container } = renderIntel(<AdminFigures />)
    await waitFor(() => expect(info).toHaveBeenCalled())
    expect(container).toBeEmptyDOMElement()
    expect(read).not.toHaveBeenCalled()
  })

  it('draws nothing for a person who may read neither, and reads nothing', async () => {
    authState.can = () => false
    const info = serverInfo({ status: 'valid' })
    const read = members(2)
    const { container } = renderIntel(<AdminFigures />)
    await waitFor(() => expect(info).toHaveBeenCalled())
    expect(container).toBeEmptyDOMElement()
    expect(read).not.toHaveBeenCalled()
  })

  it('leaves the license unlinked for a tenant administrator, who cannot open Edition', async () => {
    authState.can = (p) => p === 'tenant:admin'
    serverInfo({ status: 'valid' })
    const read = members(2)
    renderIntel(<AdminFigures />)
    expect(await screen.findByText('Valid')).toBeInTheDocument()
    expect(screen.queryByRole('link')).toBeNull()
    expect(read).not.toHaveBeenCalled()
  })
})

// ROW 2.4 (enterprise, the owner's ruling of 2026-11-15): ONE admin Overview holds the
// license, health, people, sessions, spend and findings. Health and findings come from their
// own folders (health/overview-figure, security/overview-figure, with their tests); sessions
// and spend are what the page already holds. A role that may not read one gets no tile.
describe('Overview: sessions and spend, from what the page already reads', () => {
  const base = () => {
    serverInfo({ status: 'valid' })
    members(1)
  }

  it('shows the sessions working now and opens Sessions, and the cost of today and opens Usage', async () => {
    base()
    renderIntel(
      <AdminFigures
        sessions={{ state: 'ready', running: 2 }}
        spend={{ state: 'ready', costMicroUsd: 1_500_000, path: '/usage' }}
      />,
    )
    const sessions = await figure(/^Sessions\s+2\s*Working now$/)
    expect(sessions).toHaveAttribute('href', '/sessions')
    const spend = await figure(/^Spend\s+\$1\.50\s*Spent today by sessions$/)
    expect(spend).toHaveAttribute('href', '/usage')
  })

  it('shows both loading, and a failed read as a line, never a figure', async () => {
    base()
    const { rerender } = renderIntel(
      <AdminFigures
        sessions={{ state: 'loading', running: null }}
        spend={{ state: 'loading', costMicroUsd: null, path: '/usage' }}
      />,
    )
    await screen.findByRole('heading', { name: 'Your organization' })
    // Each of the two is loading; the strip's other figures (health, findings, people) may be
    // too, and are not this case's to count.
    for (const label of ['Sessions', 'Spend'])
      expect(
        screen
          .getByText(label)
          .closest('[data-slot="figure"]')!
          .querySelector('[aria-busy="true"]'),
      ).not.toBeNull()
    rerender(
      <AdminFigures
        sessions={{ state: 'unavailable', running: null }}
        spend={{ state: 'unavailable', costMicroUsd: null, path: '/usage' }}
      />,
    )
    expect(
      await screen.findByText('Sessions could not be read.'),
    ).toBeInTheDocument()
    expect(screen.getByText('Spend could not be read.')).toBeInTheDocument()
  })

  it('draws neither tile for a person the page gives no sessions or no Usage', async () => {
    base()
    renderIntel(<AdminFigures />)
    await figure(/^People\s+1\s*Members of this organization$/)
    expect(screen.queryByRole('link', { name: /^Sessions/ })).toBeNull()
    expect(screen.queryByRole('link', { name: /^Spend/ })).toBeNull()
  })
})
