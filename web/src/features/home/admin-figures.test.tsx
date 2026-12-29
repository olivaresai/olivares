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
import { LicenseBox } from './license-box'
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

describe('Overview: the license, for an administrator', () => {
  const box = () => screen.findByRole('region', { name: 'License' })

  it('names the licensed edition, whom it is made out to and when it runs out, and opens Settings › Edition', async () => {
    serverInfo({ status: 'valid', expires_at: inDays(200) })
    const { container } = renderIntel(<LicenseBox />)
    const license = await box()
    expect(license).toHaveTextContent('Olivares AI Business')
    expect(license).toHaveTextContent('Licensed to Acme')
    expect(license).toHaveTextContent(/Valid until /)
    expect(screen.getByRole('link', { name: 'Edition' })).toHaveAttribute(
      'href',
      '/settings?section=edition',
    )
    // Nothing to do about it: the box keeps the plain line of every other one.
    expect(license.querySelector('[data-tone]')).toBeNull()
    expectNoRawI18nKeys(container)
  })

  it('says a licensed build without a license opens its editions once one is added', async () => {
    serverInfo({ status: 'none' }, { licensed_edition: 'community' })
    renderIntel(<LicenseBox />)
    const license = await box()
    expect(license).toHaveTextContent('No license')
    expect(license).toHaveTextContent(
      'A license opens Olivares AI Engineer or Business: Settings › Edition.',
    )
    expect(license).not.toHaveTextContent(/Licensed to/)
    expect(license.querySelector('[data-tone="warn"]')).not.toBeNull()
  })

  // Only a license nothing on this server renews (renewed_by file) warns before its end: one
  // the license service renews has nothing to do and says Valid until.
  it.each([
    [
      'a file about to end',
      { status: 'valid', expires_at: inDays(10), renewed_by: 'file' },
      /Expires on /,
      'warn',
    ],
    [
      'one the service renews',
      { status: 'valid', expires_at: inDays(10), renewed_by: 'service' },
      /Valid until /,
      null,
    ],
    [
      'one in grace',
      { status: 'grace', expires_at: inDays(-3), grace_until: inDays(4) },
      /In grace until /,
      'warn',
    ],
    [
      'one that ended',
      { status: 'expired', expires_at: inDays(-3) },
      /Expired on /,
      'bad',
    ],
    ['one that does not verify', { status: 'invalid' }, /Not valid/, 'bad'],
  ] as const)('says the state of %s', async (_, license, words, tone) => {
    serverInfo(license)
    renderIntel(<LicenseBox />)
    const region = await box()
    expect(region).toHaveTextContent(words)
    expect(
      region.querySelector('[data-slot="card"]')!.getAttribute('data-tone'),
    ).toBe(tone)
  })

  it('leaves it unlinked for a tenant administrator, who cannot open Edition', async () => {
    authState.can = (p) => p === 'tenant:admin'
    serverInfo({ status: 'valid' })
    renderIntel(<LicenseBox />)
    expect(await screen.findByText('Valid')).toBeInTheDocument()
    expect(screen.queryByRole('link')).toBeNull()
  })

  it.each([
    ['on a Community build', { edition: 'community' }, (): boolean => true],
    ['for a person who administers nothing', {}, (): boolean => false],
  ] as const)('draws nothing %s', async (_, over, can) => {
    authState.can = can
    const info = serverInfo({ status: 'none' }, over)
    const { container } = renderIntel(<LicenseBox />)
    await waitFor(() => expect(info).toHaveBeenCalled())
    expect(container).toBeEmptyDOMElement()
  })
})

describe('Overview: the organization, for an administrator', () => {
  it('counts its people and opens People, and leaves the license to its own box', async () => {
    serverInfo({ status: 'valid' })
    members(3)
    const { container } = renderIntel(<AdminFigures />)
    expect(
      await screen.findByRole('heading', { name: 'Your organization' }),
    ).toBeInTheDocument()
    const people = await figure(/^People\s+3\s*Members of this organization$/)
    expect(people).toHaveAttribute('href', '/identity')
    // What works now and what it cost are the day's sentence.
    for (const told of [/^License/, /^Sessions/, /^Spend/])
      expect(screen.queryByRole('link', { name: told })).toBeNull()
    expectNoRawI18nKeys(container)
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
})
