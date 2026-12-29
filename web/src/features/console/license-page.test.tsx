// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClientProvider } from '@tanstack/react-query'
import { readFileSync } from 'node:fs'
import {
  act,
  render as rtlRender,
  screen,
  waitFor,
  within,
  type RenderOptions,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement, ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { PanelExtension } from '@/features/panels'
import { ApiError } from '@/lib/api/errors'
import { queryKeys } from '@/lib/api/query'
import { toast } from '@/components/ui/toaster'
import { preferenceStorage } from '@/lib/preference-storage'
import {
  createTestQueryClient,
  mockAuth,
  testUserPrincipal,
} from '@/test/intel'
import { attestationApi } from '@/features/attestation/api'
import { AuthContext } from '@/lib/auth/context'
import './i18n'

const { api, authState, restart } = vi.hoisted(() => ({
  api: {
    getLicense: vi.fn(),
    getEditionSummary: vi.fn(async () => ({ edition: 'community', needs: [] })),
    getActivation: vi.fn(),
    installLicense: vi.fn(),
    uninstallLicense: vi.fn(),
    previewActivation: vi.fn(),
    applyActivation: vi.fn(),
    effectiveConfig: vi.fn(),
    busSnapshot: vi.fn(),
  },
  restart: { resolve: (_ok: boolean) => {}, calls: 0 },
  authState: {
    isSuperadmin: true,
    principal: { aal: 3 } as { aal?: number } | null,
    can: (_p: string): boolean => true,
  },
}))

// The signed-in person, through the real auth context: every render reads authState.
function TestAuth({ children }: { children: ReactNode }) {
  const value = mockAuth({
    isSuperadmin: authState.isSuperadmin,
    can: authState.can,
    principal: authState.principal
      ? testUserPrincipal('u-licensee', authState.principal.aal ?? 1)
      : null,
  })
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

const render = (ui: ReactElement, options?: RenderOptions) =>
  rtlRender(ui, { wrapper: TestAuth, ...options })

const panels = vi.hoisted(() => ({ licenseCards: [] as PanelExtension[] }))
vi.mock('@/features/extensions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/extensions')>()
  return {
    ...actual,
    PANEL_EXTENSIONS: {
      ...actual.PANEL_EXTENSIONS,
      get licenseCards() {
        return panels.licenseCards
      },
    },
  }
})
vi.mock('@/features/identity/assurance', () => ({
  AAL: { PASSWORD: 1, MFA: 2, HARDWARE: 3 },
  // Passthrough gate (AAL3 enforcement is covered by the backend -race tests).
  RequireAssurance: ({ children }: { children: ReactNode }) => <>{children}</>,
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))
vi.mock('./engine-restart', () => ({
  waitForEngineRestart: () => {
    restart.calls++
    return new Promise<boolean>((r) => {
      restart.resolve = r
    })
  },
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: api }
})

import { consoleKeys } from './api'
import { updatesApi } from '@/features/settings/updates-settings'
import { modulesApi } from '@/features/settings/modules-settings'
import { LicenseTab } from './license-page'
import { EDITION_SLOTS } from '@/features/edition-slots'

// The Business families of the page and the module re-read after an install are the
// LicenseActivation slot's (license-tab.tsx, Business, V15 in ci/edition-paths.tsv): the Community
// export withholds the file, the slot stays empty there, and these cases run where it is filled.
const HAS_ACTIVATION_SLOT = Boolean(EDITION_SLOTS.LicenseActivation)

function wrap(ui: ReactElement) {
  const qc = createTestQueryClient()
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

const validLicense = {
  edition: 'enterprise',
  hot_apply: true,
  status: 'valid',
  source: 'data-dir',
  managed_externally: false,
  licensee: 'Acme Corp',
  plan: 'commercial',
  expires_at: '2027-01-01T00:00:00Z',
  seat_limit: 50,
  seat_limited: true,
  active_users: 12,
}

// The activation families are Olivares AI Business: the tests that open them hold a Business licence.
const businessLicense = { ...validLicense, licensed_edition: 'business' }

const NEXT_STEP =
  'https://docs.olivares.ai/how-to/install-a-license/#3--community--business-in-place'
const PAID_THROUGH = '2026-11-13T12:00:00Z'
const LEASE_UNTIL = '2026-10-16T12:00:00Z'
const day = (iso: string) => new Date(iso).toLocaleDateString('en')
const editionsDoc = readFileSync('../docs/editions.md', 'utf8')

/** The lines the console quotes from docs/editions.md between a summary's markers. */
function quotedSummary(
  edition: 'engineer' | 'business' | 'enterprise',
): string[] {
  const block = new RegExp(
    `<!-- console-${edition}-summary:start -->([\\s\\S]*?)<!-- console-${edition}-summary:end -->`,
  ).exec(editionsDoc)![1]
  return block
    .split('\n')
    .map((line) => line.trim().replace(/^- /, ''))
    .filter(Boolean)
}

afterEach(() => {
  panels.licenseCards = []
  authState.can = () => true
})

beforeEach(() => {
  vi.clearAllMocks()
  authState.isSuperadmin = true
  // The build row reads the engine's verdict on its installed evidence (build-verdict.tsx);
  // unwired here unless a test gives it an answer, so no render reaches the network.
  vi.spyOn(attestationApi, 'components').mockRejectedValue(
    new ApiError(503, 'unavailable', 'installed evidence is not wired'),
  )
  // No NATS on this installation unless a test configures it.
  api.effectiveConfig.mockResolvedValue({ entries: [], strict_violations: [] })
  // Labelled Community 501 — this file is not an Enterprise activation suite.
  api.getActivation.mockRejectedValue(
    new ApiError(
      501,
      'activation_unavailable',
      'Activation is not wired on this deployment.',
    ),
  )
})

describe('LicenseTab', () => {
  // One card holds the licensee, the plan, the term and what the plan includes, quoted from
  // docs/editions.md, while the plan is in effect.
  it('puts what the plan includes on the license card of the build it runs on', async () => {
    api.getLicense.mockResolvedValue({
      ...validLicense,
      licensed_edition: 'business',
      plan: 'business',
    })
    const { container } = wrap(<LicenseTab />)
    expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
    const card = container.querySelector<HTMLElement>(
      '[data-slot="license-facts"][data-kind="current"]',
    )!
    expect(
      within(card).getByRole('heading', { name: 'What the plan includes' }),
    ).toBeInTheDocument()
    expect(
      within(within(card).getByRole('list'))
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual(quotedSummary('business'))
  })

  it.each([
    ['business', 'Olivares AI Business'],
    ['enterprise', 'Olivares AI Business (Olivares AI Enterprise contract)'],
  ])(
    'explains a valid %s credential on Community with one next step',
    async (profile, edition) => {
      api.getLicense.mockResolvedValue({
        ...validLicense,
        edition: 'community',
        support_profile: profile,
        paid_through: PAID_THROUGH,
        expires_at: LEASE_UNTIL,
        lease_until: LEASE_UNTIL,
      })
      wrap(<LicenseTab />)
      expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
      expect(
        screen.getByText(
          `Your license is for ${edition}; this installation runs the Community build.`,
        ),
      ).toBeInTheDocument()
      expect(
        screen.getByRole('link', { name: 'How the switch works' }),
      ).toHaveAttribute('href', NEXT_STEP)
      // What the edition adds is quoted from docs/editions.md, all of it, in order.
      expect(
        within(screen.getByRole('list'))
          .getAllByRole('listitem')
          .map((item) => item.textContent),
      ).toEqual(quotedSummary('business'))
      for (const sentence of quotedSummary('enterprise')) {
        if (profile === 'enterprise') {
          expect(screen.getByText(sentence)).toBeInTheDocument()
        } else {
          expect(screen.queryByText(sentence)).toBeNull()
        }
      }
      // The license term is "Expires"; the 72 h instance lease is its own row.
      const expiry = screen.getByText('Expires').parentElement!
      expect(within(expiry).getByText(day(PAID_THROUGH))).toBeInTheDocument()
      expect(within(expiry).queryByText(day(LEASE_UNTIL))).toBeNull()
      const lease = screen.getByText('Lease until').parentElement!
      expect(within(lease).getByText(day(LEASE_UNTIL))).toBeInTheDocument()
      expect(api.getActivation).not.toHaveBeenCalled()
    },
  )

  it('offers the switch as the one action, with the command for this installation', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      edition: 'community',
      version: '0.4',
      available: '0.4',
      update_available: true,
      running_sessions: 0,
      edition_switch: {
        to: 'business',
        install: 'container',
        command:
          'docker compose exec olivares olivares upgrade --edition business --yes',
        then: 'Then restart the container.',
        console_action: true,
      },
    })
    api.getLicense.mockResolvedValue({
      ...validLicense,
      edition: 'community',
      support_profile: 'business',
    })
    wrap(<LicenseTab />)
    expect(
      await screen.findByRole('button', {
        name: 'Switch to Olivares AI Business',
      }),
    ).toBeEnabled()
    expect(
      screen.getByText(
        'docker compose exec olivares olivares upgrade --edition business --yes',
      ),
    ).toBeInTheDocument()
  })

  // A server activated with a key whose switch stopped: the activation's state is the one next step. The license-file
  // route (the `license connect` form, the download token) and the sentence about asking the package manager under
  // SELinux are not this server's, and the page never shows them beside it (RU-PAID-102, Documents 10).
  it('shows a key activation whose switch stopped with one next step, never the license-file route beside it', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      edition: 'community',
      version: '1.0.2',
      available: '1.0.2',
      update_available: false,
      running_sessions: 0,
      edition_switch: {
        to: 'business',
        install: 'unknown',
        route: 'activate',
        command: 'sudo olivares activate',
        then: 'This server is activated with a key, and the switch to the Olivares AI Business package has not completed.',
        console_action: false,
      },
    })
    api.getLicense.mockResolvedValue({
      ...validLicense,
      edition: 'community',
      licensed_edition: 'business',
      edition_switch_available: false,
      key_activation: {
        edition: 'business',
        state: 'unfinished',
        command: 'sudo olivares activate',
      },
      edition_switch_status: {
        phase: 'failed',
        edition: 'business',
        error_code: 'network_unreachable',
        message:
          "dnf swap failed: exit status 1 (Curl error (7): Couldn't connect to server)",
      },
    })
    wrap(<LicenseTab />)
    expect(
      await screen.findByText(
        /Olivares AI Business is activated, but the last switch to its package could not reach the private package repository/,
      ),
    ).toBeInTheDocument()
    expect(screen.getAllByText('sudo olivares activate')).toHaveLength(1)
    expect(screen.getByText(/Couldn't connect to server/)).toHaveAttribute(
      'lang',
      'en',
    )
    // The build guidance still says what the license is for, without a second route.
    expect(
      screen.getByText(
        'Your license is for Olivares AI Business; this installation runs the Community build.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByLabelText('Business ID')).toBeNull()
    expect(document.body.textContent).not.toMatch(
      /license connect|could not ask the package manager|license status --data-dir|edition-switch|Edition switch failed/,
    )
    expect(document.querySelector(`a[href="${NEXT_STEP}"]`)).toBeNull()
  })

  // An Engineer license on Community was explained as «Business/Enterprise», with
  // the Business list and a «Switch to Olivares AI Business» button.
  it('explains an Engineer license on Community as Engineer, with what Engineer adds and the switch to it', async () => {
    vi.spyOn(updatesApi, 'get').mockResolvedValue({
      edition: 'community',
      version: '0.4',
      available: '0.4',
      update_available: true,
      running_sessions: 0,
      edition_switch: {
        to: 'engineer',
        install: 'binary',
        command: 'olivares upgrade --edition engineer',
        then: 'Then restart the service. Your data stays where it is.',
        console_action: true,
      },
    })
    api.getLicense.mockResolvedValue({
      ...validLicense,
      edition: 'community',
      licensed_edition: 'engineer',
      support_profile: 'engineer',
    })
    wrap(<LicenseTab />)
    expect(
      await screen.findByText(
        'Your license is for Olivares AI Engineer; this installation runs the Community build.',
      ),
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        'Olivares AI Engineer adds (from the edition documentation):',
      ),
    ).toBeInTheDocument()
    // Quoted from docs/editions.md: what an Engineer license includes, and nothing of Business.
    expect(
      within(screen.getByRole('list'))
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual(quotedSummary('engineer'))
    for (const sentence of [
      ...quotedSummary('business'),
      ...quotedSummary('enterprise'),
    ]) {
      expect(screen.queryByText(sentence)).toBeNull()
    }
    expect(
      await screen.findByRole('button', {
        name: 'Switch to Olivares AI Engineer',
      }),
    ).toBeEnabled()
    expect(
      screen.queryByRole('button', { name: 'Switch to Olivares AI Business' }),
    ).toBeNull()
    expect(screen.queryByText(/Business\/Enterprise/)).toBeNull()
  })

  it.each([
    ['engineer', 'Olivares AI Engineer'],
    ['business', 'Olivares AI Business'],
    ['enterprise', 'Olivares AI Business (Olivares AI Enterprise contract)'],
  ])(
    'heads the licensed build with the edition its %s license entitles',
    async (licensed, name) => {
      api.getLicense.mockResolvedValue({
        ...validLicense,
        licensed_edition: licensed,
      })
      wrap(<LicenseTab />)
      expect(
        await screen.findByRole('heading', { level: 3, name }),
      ).toBeInTheDocument()
      if (name !== 'Olivares AI Business')
        expect(
          screen.queryByRole('heading', {
            level: 3,
            name: 'Olivares AI Business',
          }),
        ).toBeNull()
    },
  )

  it.each(['none', 'invalid', 'expired'])(
    'stays silent about an edition move for a %s license',
    async (status) => {
      // Even if the engine's update status names a switch, the view offers none for a license
      // that is not live.
      vi.spyOn(updatesApi, 'get').mockResolvedValue({
        edition: 'community',
        version: '0.4',
        update_available: true,
        running_sessions: 0,
        edition_switch: {
          to: 'business',
          install: 'binary',
          command: 'olivares upgrade --edition business',
          then: 'Then restart the service.',
          console_action: true,
        },
      })
      api.getLicense.mockResolvedValue({
        ...validLicense,
        edition: 'community',
        status,
        support_profile: 'business',
      })
      wrap(<LicenseTab />)
      expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
      expect(
        screen.queryByRole('link', { name: /^How the switch works/ }),
      ).toBeNull()
      expect(screen.queryByRole('button', { name: /^Switch to / })).toBeNull()
      expect(
        screen.getByText(/^Community edition: a license file installed here/),
      ).toBeInTheDocument()
    },
  )

  it('also guides a perpetual commercial license, which is valid with no expiry', async () => {
    api.getLicense.mockResolvedValue({
      ...validLicense,
      edition: 'community',
      status: 'perpetual',
      support_profile: 'business',
    })
    wrap(<LicenseTab />)
    expect(
      await screen.findByRole('link', { name: 'How the switch works' }),
    ).toHaveAttribute('href', NEXT_STEP)
  })

  it('stays silent on the licensed build identified by the enterprise wire value', async () => {
    api.getLicense.mockResolvedValue({
      ...validLicense,
      edition: 'enterprise',
      support_profile: 'business',
    })
    wrap(<LicenseTab />)
    expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: /^How the switch works/ }),
    ).toBeNull()
    expect(
      screen.queryByText(/^Community edition: a license file installed here/),
    ).toBeNull()
  })

  it('withdraws build guidance when the license refresh fails', async () => {
    api.getLicense.mockResolvedValue({
      ...validLicense,
      edition: 'community',
      support_profile: 'business',
    })
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <LicenseTab />
      </QueryClientProvider>,
    )
    expect(
      await screen.findByRole('link', { name: 'How the switch works' }),
    ).toBeInTheDocument()
    api.getLicense.mockRejectedValue(new ApiError(500, 'internal', 'later'))
    await act(() => qc.refetchQueries({ queryKey: consoleKeys.license() }))
    expect(
      await screen.findByText(/could not be refreshed/i),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: /^How the switch works/ }),
    ).toBeNull()
  })

  it.each([
    [
      'a signed profile beats the legacy plan',
      { support_profile: 'business', plan: 'enterprise' },
      'Olivares AI Business',
    ],
    [
      'case and spaces do not matter',
      { support_profile: ' Enterprise ' },
      'Olivares AI Business (Olivares AI Enterprise contract)',
    ],
    [
      'an empty profile falls back to the plan',
      { support_profile: '', plan: 'enterprise' },
      'Olivares AI Business (Olivares AI Enterprise contract)',
    ],
    [
      'the engine names the licensed edition',
      { licensed_edition: 'engineer', plan: 'commercial' },
      'Olivares AI Engineer',
    ],
    [
      "the engine's licensed edition beats the profile",
      { licensed_edition: 'business', support_profile: 'enterprise' },
      'Olivares AI Business',
    ],
    [
      'a signed Engineer profile',
      { support_profile: 'engineer' },
      'Olivares AI Engineer',
    ],
    ['a legacy business plan', { plan: 'business' }, 'Olivares AI Business'],
    [
      'a contract identified by the plan field',
      { plan: 'enterprise' },
      'Olivares AI Business (Olivares AI Enterprise contract)',
    ],
    [
      'a free-form plan is not guessed',
      { plan: 'commercial' },
      'the licensed build',
    ],
    ['no plan at all', { plan: undefined }, 'the licensed build'],
    [
      'an unknown signed profile is not replaced by the plan',
      { support_profile: 'trial', plan: 'enterprise' },
      'the licensed build',
    ],
  ])('names the edition: %s', async (_case, claims, edition) => {
    api.getLicense.mockResolvedValue({
      ...validLicense,
      edition: 'community',
      ...claims,
    })
    wrap(<LicenseTab />)
    expect(
      await screen.findByText(
        `Your license is for ${edition}; this installation runs the Community build.`,
      ),
    ).toBeInTheDocument()
  })

  it('links to the docs heading it names, and the Docker section exists', () => {
    const page = readFileSync(
      '../docs-site/src/content/docs/how-to/install-a-license.md',
      'utf8',
    )
    const heading = /^## (3 · Community → Business, in place)$/m.exec(page)![1]
    const slug = heading
      .toLowerCase()
      .replace(/[^\p{L}\p{N}\s-]/gu, '')
      .replace(/\s/g, '-')
    expect(NEXT_STEP).toBe(
      `https://docs.olivares.ai/how-to/install-a-license/#${slug}`,
    )
    expect(page).toMatch(/^### Docker and Compose$/m)
  })

  it('keeps apply-versus-build detail in a closed, keyboard-openable disclosure', async () => {
    api.getLicense.mockResolvedValue(validLicense)
    const user = userEvent.setup()
    wrap(<LicenseTab />)
    expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
    expect(screen.queryByText(/no data loss/i)).not.toBeInTheDocument()
    const intro = document.querySelector('[data-slot="license-intro-header"] p')
    expect(intro?.textContent ?? '').not.toMatch(/binary swap/i)
    const help = document.querySelector(
      '[data-slot="license-apply-help"]',
    ) as HTMLDetailsElement | null
    expect(help).toBeInstanceOf(HTMLDetailsElement)
    expect(help?.open).toBe(false)
    expect(help?.textContent).toMatch(/not a binary swap or a data upgrade/i)
    expect(help?.textContent).toMatch(
      /a license file installed here shows its details and does not change this build/i,
    )
    expect(help?.textContent).toMatch(/Activate and switch/)
    expect(help?.textContent).not.toMatch(/a verified license is shown/i)
    const summary = help?.querySelector('summary')
    expect(summary).toBeInstanceOf(HTMLElement)
    expect(summary?.tagName).toBe('SUMMARY')
    await user.click(summary as HTMLElement)
    expect(help?.open).toBe(true)
  })

  it('community with no license does not claim a verified license is shown', async () => {
    api.getLicense.mockResolvedValue({
      edition: 'community',
      hot_apply: true,
      status: 'none',
      source: 'none',
      managed_externally: false,
      seat_limit: 0,
      seat_limited: false,
      active_users: 1,
    })
    wrap(<LicenseTab />)
    expect(await screen.findByText('No license')).toBeInTheDocument()
    expect(screen.getByText('Olivares AI Community')).toBeInTheDocument()
    // The note says what happens on this page: a license file changes nothing about the build,
    // the activation key form's Activate and switch does (measured on 1.0.2 packages).
    const note = screen.getByText(
      'Community edition: a license file installed here shows its details and does not change this build. “Activate and switch”, with your activation key, switches this server to the licensed build.',
    )
    expect(note.textContent).not.toMatch(/a verified license is shown/i)
    const help = document.querySelector(
      '[data-slot="license-apply-help"]',
    ) as HTMLDetailsElement | null
    expect(help?.textContent).toMatch(
      /a license file installed here shows its details and does not change this build/i,
    )
    expect(help?.textContent).toMatch(/Activate and switch/)
    expect(help?.textContent).not.toMatch(/a verified license is shown/i)
  })

  it('shows no module matrix of its own and makes no activation read for it', async () => {
    api.getLicense.mockResolvedValue({
      edition: 'community',
      hot_apply: true,
      status: 'none',
      source: 'none',
      managed_externally: false,
      seat_limit: 0,
      seat_limited: false,
      active_users: 1,
    })
    wrap(<LicenseTab />)
    expect(await screen.findByText('No license')).toBeInTheDocument()
    expect(screen.queryByText(/module information is unavailable/i)).toBeNull()
    expect(screen.queryByText(/HTTP 501/)).toBeNull()
    expect(api.getActivation).not.toHaveBeenCalled()
  })

  it('mounts extension cards below the license, each only with its permission', async () => {
    authState.can = (p) => p !== 'fixture:hidden'
    panels.licenseCards = [
      { id: 'shown', Component: () => <p>Fixture card</p> },
      {
        id: 'hidden',
        permission: 'fixture:hidden',
        Component: () => <p>Hidden card</p>,
      },
    ]
    api.getLicense.mockResolvedValue(validLicense)
    wrap(<LicenseTab />)
    expect(await screen.findByText('Fixture card')).toBeInTheDocument()
    expect(screen.queryByText('Hidden card')).not.toBeInTheDocument()
  })

  it('renders the live edition and status, and counts no people', async () => {
    api.getLicense.mockResolvedValue(validLicense)
    wrap(<LicenseTab />)
    expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
    expect(screen.getByText('License valid')).toBeInTheDocument()
    expect(screen.getByText('Olivares AI Business')).toBeInTheDocument()
    // No edition counts people, not as usage and not as a limit, even when
    // an engine of an older build still sends the figures.
    expect(screen.queryByText('Active user accounts')).not.toBeInTheDocument()
    expect(screen.queryByText('12')).not.toBeInTheDocument()
    expect(screen.queryByText('self-hosted: no limit')).not.toBeInTheDocument()
  })

  it('never renders a seat quota, even when the DTO still carries one', async () => {
    // A payload of an older engine may still carry seat_limit on the wire. The panel must
    // ignore it: a limit nothing enforces is the dishonesty B10 removed.
    api.getLicense.mockResolvedValue(validLicense) // seat_limit 50
    wrap(<LicenseTab />)
    expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
    expect(screen.queryByText('12 / 50')).not.toBeInTheDocument()
    expect(screen.queryByText('50')).not.toBeInTheDocument()
    expect(screen.queryByText(/licensed seats/i)).not.toBeInTheDocument()
  })

  it('shows a renewal banner when the license is expired', async () => {
    api.getLicense.mockResolvedValue({ ...validLicense, status: 'expired' })
    wrap(<LicenseTab />)
    expect(
      await screen.findByText(
        /License expired\. After any signed grace, new commercial operations are refused\./,
      ),
    ).toBeInTheDocument()
  })

  // The lease of a license activated on this server (Business/Engineer builds): the engine's
  // sentence is shown as it came, in the warning style, with the words around it localized.
  // An Olivares AI Server whose entitled package channel cannot be read or renewed: the package manager
  // only skips it, so this is where the server says since when and the one command to run.
  describe('entitled package channel', () => {
    const SINCE = '2026-12-10T06:00:00Z'
    const when = new Date(SINCE)
      .toLocaleString('en', { dateStyle: 'medium', timeStyle: 'short' })
      .replace(/\s+/g, ' ')
    const notice = () =>
      document.querySelector<HTMLElement>('[data-slot="license-channel"]')
    const COMMAND =
      "sudo dnf -y --disablerepo='olivares-entitled-*' --enablerepo=olivares --allowerasing upgrade 'olivares*' && sudo olivares license uninstall --data-dir /var/lib/olivares --yes"

    it('says the channel is not renewed, since when, and the command, localizing the action guidance', async () => {
      api.getLicense.mockResolvedValue({
        ...validLicense,
        entitled_channel: {
          state: 'not_renewed',
          action: 'way_back',
          since: SINCE,
          checked_at: '2026-12-10T12:00:00Z',
          reason:
            'the product obtained no credential: outcome refused (licence_revoked)',
          command: COMMAND,
          then: 'Raw server text that is superseded when action is present.',
        },
      })
      wrap(<LicenseTab />)
      expect(await screen.findByText(COMMAND)).toBeInTheDocument()
      expect(notice()).toHaveAttribute('data-state', 'not_renewed')
      expect(notice()).toHaveAttribute('role', 'status')
      expect(
        within(notice()!).getByText('Package channel not renewed'),
      ).toBeInTheDocument()
      expect(within(notice()!).getByText(`Since ${when}.`)).toBeInTheDocument()
      expect(notice()!.textContent).toMatch(/Renew it in the customer portal/)
      expect(notice()!.textContent).not.toMatch(/Raw server text/)
      expect(notice()!.textContent).toMatch(/licence_revoked/)
      expect(notice()!.textContent).toMatch(/operating system's updates go on/)
    })

    it('falls back to server then text when action is omitted', async () => {
      api.getLicense.mockResolvedValue({
        ...validLicense,
        entitled_channel: {
          state: 'not_renewed',
          since: SINCE,
          checked_at: SINCE,
          command: COMMAND,
          then: 'Legacy server guidance.',
        },
      })
      wrap(<LicenseTab />)
      expect(
        await screen.findByText('Legacy server guidance.'),
      ).toBeInTheDocument()
    })

    it('names an unreadable channel as its own state', async () => {
      api.getLicense.mockResolvedValue({
        ...validLicense,
        entitled_channel: {
          state: 'unreadable',
          since: SINCE,
          checked_at: SINCE,
          command: 'sudo systemctl start olivares-edition.service',
        },
      })
      wrap(<LicenseTab />)
      expect(
        await screen.findByText('Package channel cannot be read'),
      ).toBeInTheDocument()
      expect(notice()).toHaveAttribute('data-state', 'unreadable')
      expect(
        within(notice()!).getByText(
          'sudo systemctl start olivares-edition.service',
        ),
      ).toBeInTheDocument()
    })

    it('draws nothing while the channel is read', async () => {
      api.getLicense.mockResolvedValue(validLicense)
      wrap(<LicenseTab />)
      expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
      expect(notice()).toBeNull()
    })
  })

  describe('instance lease renewal', () => {
    const LEASE_END = '2026-11-15T15:00:00Z'
    // Newer ICU puts a narrow no-break space before AM/PM; the DOM text matcher collapses it.
    const when = new Date(LEASE_END)
      .toLocaleString('en', { dateStyle: 'medium', timeStyle: 'short' })
      .replace(/\s+/g, ' ')
    const notice = () =>
      document.querySelector<HTMLElement>('[data-slot="license-renewal"]')

    it('warns with the hours left while a renewal fails, and says when the lease ends', async () => {
      api.getLicense.mockResolvedValue({
        ...validLicense,
        renewal: 'failing',
        renewal_warning:
          'license renewal failed: 61 hours left; connect this server to renew',
        instance_lease_until: LEASE_END,
      })
      wrap(<LicenseTab />)
      expect(
        await screen.findByText(
          'license renewal failed: 61 hours left; connect this server to renew',
        ),
      ).toBeInTheDocument()
      expect(notice()).toHaveAttribute('data-state', 'failing')
      expect(within(notice()!).getByText('Renewal failing')).toBeInTheDocument()
      expect(
        within(notice()!).getByText(`This server's lease ends ${when}.`),
      ).toBeInTheDocument()
      // The status badge is the licence's own state and stays.
      expect(screen.getByText('License valid')).toBeInTheDocument()
    })

    it('says the license was not renewed once the lease ended, with its sentence', async () => {
      api.getLicense.mockResolvedValue({
        ...validLicense,
        renewal: 'not_renewed',
        renewal_warning: 'license not renewed: connect this server to renew',
        instance_lease_until: LEASE_END,
      })
      wrap(<LicenseTab />)
      expect(
        await screen.findByText(
          'license not renewed: connect this server to renew',
        ),
      ).toBeInTheDocument()
      expect(notice()).toHaveAttribute('data-state', 'not_renewed')
      expect(within(notice()!).getByText('Not renewed')).toBeInTheDocument()
      expect(
        within(notice()!).getByText(`This server's lease ended ${when}.`),
      ).toBeInTheDocument()
    })

    it('shows a refusal by the license service as its own state, never telling the operator to connect', async () => {
      api.getLicense.mockResolvedValue({
        ...validLicense,
        renewal: 'refused',
        renewal_warning:
          'license renewal refused by the license service: another server holds the lease of this license',
      })
      wrap(<LicenseTab />)
      expect(
        await screen.findByText(
          'license renewal refused by the license service: another server holds the lease of this license',
        ),
      ).toBeInTheDocument()
      expect(notice()).toHaveAttribute('data-state', 'refused')
      expect(within(notice()!).getByText('Renewal refused')).toBeInTheDocument()
      expect(notice()!.textContent).not.toMatch(/connect this server/)
      // No lease end came with it: no lease line, not a past or a future date.
      expect(within(notice()!).queryByText(/lease end/)).toBeNull()
    })

    it('shows one state when a refusal ended the lease, hiding valid, auto-renewal and provisional lease rows', async () => {
      const warning =
        'license renewal refused by the license service: the license no longer covers this server; since 2026-12-06T22:10:00Z paid features are stopped on this server and everything stored stays readable; check the subscription in your customer portal'
      api.getLicense.mockResolvedValue({
        ...validLicense,
        renewal: 'refused',
        renewal_warning: warning,
        renewed_by: 'service',
        lease_until: LEASE_END,
      })
      wrap(<LicenseTab />)
      expect(await screen.findByText(warning)).toBeInTheDocument()
      expect(
        screen.getByText('No longer covers this server'),
      ).toBeInTheDocument()
      expect(screen.queryByText('License valid')).toBeNull()
      expect(screen.queryByText(/Nothing to do/)).toBeNull()
      expect(screen.queryByText(/renews it by itself/)).toBeNull()
    })

    it('shows one state when a refusal ended the lease of a grace-phase license', async () => {
      const warning =
        'license renewal refused by the license service: the license no longer covers this server; since 2026-12-06T22:10:00Z paid features are stopped on this server and everything stored stays readable; check the subscription in your customer portal'
      api.getLicense.mockResolvedValue({
        ...validLicense,
        status: 'grace',
        renewal: 'refused',
        renewal_warning: warning,
        renewed_by: 'service',
      })
      wrap(<LicenseTab />)
      expect(await screen.findByText(warning)).toBeInTheDocument()
      expect(
        screen.getByText('No longer covers this server'),
      ).toBeInTheDocument()
      expect(screen.queryByText(/Nothing to do/)).toBeNull()
      expect(screen.queryByText(/renews it by itself/)).toBeNull()
    })

    it('shows nothing when the license carries no renewal state', async () => {
      api.getLicense.mockResolvedValue(validLicense)
      wrap(<LicenseTab />)
      expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
      expect(notice()).toBeNull()
    })
  })

  // A server that renews its license itself says «Renewed: paid through <date>» once,
  // when the paid term moved past the one the person last saw on this page.
  describe('renewed by the license service', () => {
    const FIRST = '2026-12-01T00:00:00Z'
    const NEXT = '2027-01-01T00:00:00Z'
    const renewed = () =>
      document.querySelector<HTMLElement>('[data-slot="license-renewed"]')
    const day = (iso: string) =>
      new Date(iso)
        .toLocaleDateString('en', { dateStyle: 'medium' })
        .replace(/\s+/g, ' ')
    const show = async (
      paid: string,
      renewedBy: 'service' | 'file' = 'service',
    ) => {
      api.getLicense.mockResolvedValue({
        ...validLicense,
        renewed_by: renewedBy,
        paid_through: paid,
      })
      const view = wrap(<LicenseTab />)
      expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
      return view
    }
    beforeEach(() => preferenceStorage.removeItem('olivares.notices.dismissed'))

    it('says nothing on the first term seen, the renewal once, then nothing', async () => {
      ;(await show(FIRST)).unmount()
      expect(renewed()).toBeNull()

      const second = await show(NEXT)
      await waitFor(() => expect(renewed()).not.toBeNull())
      expect(renewed()).toHaveAttribute('role', 'status')
      expect(renewed()!.textContent).toBe(`Renewed: paid through ${day(NEXT)}.`)
      second.unmount()

      await show(NEXT)
      expect(renewed()).toBeNull()
    })

    it('says nothing for a license renewed by a file', async () => {
      ;(await show(FIRST, 'file')).unmount()
      await show(NEXT, 'file')
      expect(renewed()).toBeNull()
    })
  })

  // A valid license that opens its edition only on the server it is activated on, read on a
  // server that holds no activation for it (the engine's `activation: not_activated`). Its paid
  // routes answer license_not_activated; the card says why in one sentence with the command that
  // activates it, as `olivares license status` does, and does not stop at "Valid".
  describe('activation', () => {
    const COMMAND =
      'olivares license connect start --data-dir <data directory> --business-id <id> --holder-id <id> --license-id <id>'
    const notice = () =>
      document.querySelector<HTMLElement>('[data-slot="license-activation"]')

    it('says a valid license is not activated on this server, with the command that activates it', async () => {
      api.getLicense.mockResolvedValue({
        ...validLicense,
        activation: 'not_activated',
        activation_command: COMMAND,
      })
      wrap(<LicenseTab />)
      expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
      expect(notice()).not.toBeNull()
      expect(notice()).toHaveAttribute('role', 'status')
      expect(
        within(notice()!).getByText(/not activated on this server/),
      ).toBeInTheDocument()
      expect(within(notice()!).getByText(COMMAND)).toBeInTheDocument()
      // The license itself is valid: the badge keeps its own state.
      expect(screen.getByText('License valid')).toBeInTheDocument()
    })

    it('shows nothing when the license carries no activation state', async () => {
      api.getLicense.mockResolvedValue(validLicense)
      wrap(<LicenseTab />)
      expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
      expect(notice()).toBeNull()
    })
  })

  it('names the paid term and the provisional lease apart, and never labels the lease "Expires"', async () => {
    // A purchase in its refund window: expires_at is the 72 h lease, paid_through the annual term.
    api.getLicense.mockResolvedValue({
      ...validLicense,
      expires_at: '2026-10-15T12:00:00Z',
      paid_through: '2027-10-12T12:00:00Z',
      lease_until: '2026-10-15T12:00:00Z',
    })
    wrap(<LicenseTab />)
    expect(await screen.findByText('Expires')).toBeInTheDocument()
    expect(screen.getByText(/10\/12\/2027/)).toBeInTheDocument()
    const leaseLabel = screen.getByText('Lease until')
    expect(leaseLabel).toBeInTheDocument()
    expect(leaseLabel.closest('details')).toBeNull()
    expect(screen.getByText(/10\/15\/2026/)).toBeInTheDocument()
    // The lease of a connected purchase renews itself; the note asks for nothing.
    expect(
      screen.getByText(
        /A server connected to the license service renews it by itself up to the paid date\./,
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText(/Renew before this date/)).not.toBeInTheDocument()
    expect(screen.queryByText('Paid through')).not.toBeInTheDocument()
  })

  // The summary card says how the next term reaches
  // this server. Renewed by the licence service: nothing to do. Renewed by file: the next term's
  // file, installed before the installed one ends. An engine that says nothing gets no row.
  it('says how the license is renewed: by itself, or by the next license file before its end', async () => {
    api.getLicense.mockResolvedValue({ ...validLicense, renewed_by: 'service' })
    const first = wrap(<LicenseTab />)
    expect(await screen.findByText('Renewal')).toBeInTheDocument()
    expect(
      screen.getByText('By itself, with the license service. Nothing to do.'),
    ).toBeInTheDocument()
    first.unmount()

    api.getLicense.mockResolvedValue({
      ...validLicense,
      renewed_by: 'file',
      expires_at: '2027-01-14T10:00:00Z',
    })
    const second = wrap(<LicenseTab />)
    expect(await screen.findByText('Renewal')).toBeInTheDocument()
    expect(
      screen.getByText(
        `Install the license file for the next term before ${day('2027-01-14T10:00:00Z')}.`,
      ),
    ).toBeInTheDocument()
    second.unmount()

    api.getLicense.mockResolvedValue(validLicense)
    wrap(<LicenseTab />)
    expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
    expect(screen.queryByText('Renewal')).not.toBeInTheDocument()
  })

  it('does not promise a renewal by itself once the license service refused it', async () => {
    api.getLicense.mockResolvedValue({
      ...validLicense,
      renewed_by: 'service',
      renewal: 'refused',
    })
    wrap(<LicenseTab />)
    expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
    expect(
      screen.queryByText('By itself, with the license service. Nothing to do.'),
    ).not.toBeInTheDocument()
  })

  it('does not claim a paid term for an expired licence: its lease end stays the one "Expires" date', async () => {
    // The lease ended unrenewed (a refund looks the same): paid_through is still in the signed
    // credential, but nothing a buyer can rely on any more.
    api.getLicense.mockResolvedValue({
      ...validLicense,
      status: 'expired',
      expires_at: '2026-10-15T12:00:00Z',
      paid_through: '2027-10-12T12:00:00Z',
      lease_until: '2026-10-15T12:00:00Z',
    })
    wrap(<LicenseTab />)
    expect(await screen.findByText('Expires')).toBeInTheDocument()
    expect(screen.getByText(/10\/15\/2026/)).toBeInTheDocument()
    expect(screen.queryByText('Paid through')).not.toBeInTheDocument()
    expect(screen.queryByText('Lease until')).not.toBeInTheDocument()
    expect(
      screen.getByText(
        /License expired\. After any signed grace, new commercial operations are refused\./,
      ),
    ).toBeInTheDocument()
  })

  it('shows only the paid term once the lease is gone, and keeps "Expires" for a flat license', async () => {
    api.getLicense.mockResolvedValue({
      ...validLicense,
      paid_through: '2027-10-12T12:00:00Z',
    })
    const { unmount } = wrap(<LicenseTab />)
    expect(await screen.findByText('Expires')).toBeInTheDocument()
    expect(screen.queryByText('Lease until')).not.toBeInTheDocument()
    unmount()

    api.getLicense.mockResolvedValue(validLicense) // expires_at only
    wrap(<LicenseTab />)
    expect(await screen.findByText('Expires')).toBeInTheDocument()
    expect(screen.queryByText('Paid through')).not.toBeInTheDocument()
  })

  it('disables install and explains when managed out-of-band', async () => {
    api.getLicense.mockResolvedValue({
      ...validLicense,
      managed_externally: true,
      source: 'env-inline',
    })
    wrap(<LicenseTab />)
    expect(await screen.findByText(/managed out-of-band/i)).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /(?:change|install) license/i }),
    ).toBeDisabled()
  })

  // The engine's refusal of a license file, with the remedy it serves for the code.
  const licenseInvalid = () =>
    new ApiError(
      400,
      'license_invalid',
      'Signature verification failed',
      undefined,
      {
        remedy:
          'Check the file with `olivares license verify --file <file>`, then send the whole file again.',
        remedy_key: 'license_invalid',
      },
    )

  it('keeps a refused licence by its field with folded technical details and no technical toast', async () => {
    api.getLicense.mockResolvedValue({ ...validLicense, status: 'none' })
    api.installLicense.mockRejectedValue(licenseInvalid())
    const user = userEvent.setup()
    wrap(<LicenseTab />)
    await user.click(
      await screen.findByRole('button', {
        name: /(?:change|install) license/i,
      }),
    )
    const dialog = await screen.findByRole('dialog')
    const field = within(dialog).getByRole('textbox', { name: /^license/i })
    await user.type(field, 'refused-licence')
    await user.click(within(dialog).getByRole('button', { name: /^install/i }))
    const error = await within(dialog).findByRole('alert')
    expect(field).toHaveAttribute('aria-invalid', 'true')
    expect(field.getAttribute('aria-describedby')).toContain(error.id)
    expect(error).toHaveTextContent(/check the license file/i)
    const details = within(dialog)
      .getByText('Technical details')
      .closest('details')!
    expect(details).not.toHaveAttribute('open')
    expect(details).toHaveTextContent('license_invalid')
    expect(toast.error).not.toHaveBeenCalled()
    await user.type(field, '-corrected')
    expect(within(dialog).queryByRole('alert')).not.toBeInTheDocument()
  })

  // V11: the refusal under the field is one sentence, the command that fixes it, and the
  // technical details folded: all three are the Field's own, not a block beside it.
  it('says what to do with a command under the refusal and folds the details inside the field', async () => {
    api.getLicense.mockResolvedValue({ ...validLicense, status: 'none' })
    api.installLicense.mockRejectedValue(licenseInvalid())
    const user = userEvent.setup()
    wrap(<LicenseTab />)
    await user.click(
      await screen.findByRole('button', {
        name: /(?:change|install) license/i,
      }),
    )
    const dialog = await screen.findByRole('dialog')
    await user.type(
      within(dialog).getByRole('textbox', { name: /^license/i }),
      'refused-licence',
    )
    await user.click(within(dialog).getByRole('button', { name: /^install/i }))
    const error = await within(dialog).findByRole('alert')
    const fix = error.querySelector('[data-slot="field-fix"]') as HTMLElement
    expect(fix).not.toBeNull()
    expect(fix.querySelector('code')).toHaveTextContent(
      'olivares license verify --file <file>',
    )
    const fold = within(dialog)
      .getByText('Technical details')
      .closest('details') as HTMLElement
    expect(fold).toHaveAttribute('data-slot', 'field-details')
    expect(fold.closest('[data-slot="field"]')).not.toBeNull()
    expect(error.contains(fold)).toBe(false)
    expect(fold).toHaveTextContent('license_invalid')
  })

  // The server renews a missing license while its key activation is in effect, so a removal there does not last: the
  // dialog says so, and names the command that ends the license. A license from a file goes for good.
  it.each([
    ['active', true],
    ['unfinished', true],
    ['stopped', false],
    [undefined, false],
  ])(
    'says whether the license comes back after a removal: key activation %s, %s',
    async (state, comesBack) => {
      api.getLicense.mockResolvedValue({
        ...businessLicense,
        ...(state ? { key_activation: { edition: 'business', state } } : {}),
      })
      const user = userEvent.setup()
      wrap(<LicenseTab />)
      await user.click(
        await screen.findByRole('button', { name: 'Remove license' }),
      )
      const dialog = await screen.findByRole('dialog')
      expect(dialog).toHaveAccessibleDescription(
        /^This removes the license for Acme Corp and reverts to the Community edition\./,
      )
      const again =
        /gets its license again within about an hour\. To end the license here, run sudo olivares deactivate on the server\.$/
      if (comesBack) expect(dialog).toHaveAccessibleDescription(again)
      else expect(dialog).not.toHaveAccessibleDescription(again)
    },
  )

  it('retains the acknowledge round-trip when the engine signals a downgrade', async () => {
    // Since B10 no SEAT downgrade exists, but the client half of the contract is kept
    // wired (and inert): if an engine ever answers 409
    // license_downgrade_requires_acknowledge, the panel still pivots to the explicit
    // confirmation instead of a red toast, and echoes the engine's own reason.
    api.getLicense.mockResolvedValue({ ...validLicense, status: 'none' })
    api.installLicense
      .mockRejectedValueOnce(
        new ApiError(
          409,
          'license_downgrade_requires_acknowledge',
          'this change needs an explicit confirmation',
        ),
      )
      .mockResolvedValueOnce({ ...validLicense, status: 'valid' })

    const user = userEvent.setup()
    wrap(<LicenseTab />)
    await user.click(
      await screen.findByRole('button', {
        name: /(?:change|install) license/i,
      }),
    )

    const dialog = await screen.findByRole('dialog')
    await user.type(
      await screen.findByPlaceholderText(/license-blob/i),
      'some-blob',
    )
    // First click → refused → acknowledge step appears.
    await user.click(within(dialog).getByRole('button', { name: /^install/i }))
    await screen.findByText(/needs an explicit confirmation/i)
    expect(api.installLicense).toHaveBeenCalledWith({
      license: 'some-blob',
      acknowledge: false,
    })

    // Second click on "Confirm downgrade" re-submits WITH acknowledge.
    await user.click(
      within(dialog).getByRole('button', { name: /confirm downgrade/i }),
    )
    await waitFor(() =>
      expect(api.installLicense).toHaveBeenCalledWith({
        license: 'some-blob',
        acknowledge: true,
      }),
    )
  })

  it('first license read failure is unavailable, not no-license or generic ErrorState', async () => {
    api.getLicense.mockRejectedValue(
      new ApiError(500, 'internal', 'first synthetic failure'),
    )
    wrap(<LicenseTab />)
    const panel = await waitFor(() => {
      const el = document.querySelector('[data-slot="license-facts-panel"]')
      expect(el).toBeInstanceOf(HTMLElement)
      return el as HTMLElement
    })
    expect(
      within(panel).getByText(/Current license information is unavailable/i),
    ).toBeInTheDocument()
    expect(within(panel).queryByText(/something went wrong/i)).toBeNull()
    expect(within(panel).queryByText('No license')).toBeNull()
    expect(within(panel).queryByText(/Last retrieved/i)).toBeNull()
    expect(
      within(panel).getByRole('button', { name: /retry license status/i }),
    ).toBeInTheDocument()
    expect(
      document.querySelector('[data-slot="license-apply-help"]'),
    ).toBeTruthy()
    expect(panel.getAttribute('data-kind')).toBe('failed')
    expect(panel.getAttribute('data-had-prior')).toBe('false')
  })

  it('failed license refresh keeps last success historic, not current green or generic ErrorState', async () => {
    api.getLicense.mockResolvedValue(validLicense)
    const qc = createTestQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <LicenseTab />
      </QueryClientProvider>,
    )
    expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
    expect(
      document
        .querySelector('[data-slot="license-facts"]')
        ?.getAttribute('data-kind'),
    ).toBe('current')

    api.getLicense.mockRejectedValue(new ApiError(500, 'internal', 'later'))
    await act(() => qc.refetchQueries({ queryKey: consoleKeys.license() }))
    await waitFor(() =>
      expect(qc.getQueryState(consoleKeys.license())?.status).toBe('error'),
    )

    const panel = document.querySelector(
      '[data-slot="license-facts-panel"]',
    ) as HTMLElement
    expect(panel).toBeTruthy()
    expect(within(panel).queryByText(/something went wrong/i)).toBeNull()
    expect(
      within(panel).getByText(/could not be refreshed/i),
    ).toBeInTheDocument()
    expect(within(panel).getByText(/Last retrieved/i)).toBeInTheDocument()
    expect(within(panel).getByText('Acme Corp')).toBeInTheDocument()
    const historic = panel.querySelector(
      '[data-slot="license-facts"][data-kind="historic"]',
    )
    expect(historic).toBeTruthy()
    expect(
      panel.querySelector('[data-slot="license-facts"][data-kind="current"]'),
    ).toBeNull()
    expect(historic?.querySelector('.text-success')).toBeNull()
    expect(
      within(panel).queryByText(/unknown until a verified license/i),
    ).toBeNull()
    expect(
      within(panel).getByRole('button', { name: /retry license status/i }),
    ).toBeInTheDocument()
    expect(api.installLicense).not.toHaveBeenCalled()
  })

  it('license retry after a failed refresh restores current facts from the new GET', async () => {
    api.getLicense.mockResolvedValue(validLicense)
    const qc = createTestQueryClient()
    const user = userEvent.setup()
    render(
      <QueryClientProvider client={qc}>
        <LicenseTab />
      </QueryClientProvider>,
    )
    expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
    api.getLicense.mockRejectedValue(new ApiError(500, 'internal', 'later'))
    await act(() => qc.refetchQueries({ queryKey: consoleKeys.license() }))
    await waitFor(() =>
      expect(qc.getQueryState(consoleKeys.license())?.status).toBe('error'),
    )
    const panel = await waitFor(() => {
      const el = document.querySelector('[data-slot="license-facts-panel"]')
      expect(el).toBeInstanceOf(HTMLElement)
      return el as HTMLElement
    })
    expect(
      within(panel).getByText(/could not be refreshed/i),
    ).toBeInTheDocument()

    const before = api.getLicense.mock.calls.length
    api.getLicense.mockResolvedValue(validLicense)
    await user.click(
      within(panel).getByRole('button', { name: /retry license status/i }),
    )
    await waitFor(() =>
      expect(qc.getQueryState(consoleKeys.license())?.status).toBe('success'),
    )
    expect(api.getLicense.mock.calls.length).toBeGreaterThan(before)
    const restored = document.querySelector(
      '[data-slot="license-facts-panel"]',
    ) as HTMLElement
    expect(
      restored
        .querySelector('[data-slot="license-facts"]')
        ?.getAttribute('data-kind'),
    ).toBe('current')
    expect(within(restored).queryByText(/could not be refreshed/i)).toBeNull()
    expect(within(restored).getByText('Acme Corp')).toBeInTheDocument()
    expect(api.installLicense).not.toHaveBeenCalled()
  })

  it('refuses to render to a non-superadmin', async () => {
    authState.isSuperadmin = false
    wrap(<LicenseTab />)
    expect(
      await screen.findByText(
        /ask a system administrator to view or change it/i,
      ),
    ).toBeInTheDocument()
    expect(api.getLicense).not.toHaveBeenCalled()
  })
  /**
   * ⛔ THE KEY THAT IS INVALIDATED IS NOT THE ONE THAT IS REGISTERED, and the code's own comment
   * claimed the opposite: «server-info drives the read-only Settings>About status too».
   *
   * `useServerInfo` registers `queryKeys.serverInfo`, which is `['server-info']`
   * (`lib/api/query.ts`), and this panel invalidated `['serverInfo']` — another key. `invalidateQueries`
   * matches by PREFIX and these two do not even share the first segment, so the TWO
   * invalidations in the file touched nothing: after installing or removing a license, «About»
   * kept showing the previous edition.
   *
   * THE MUTANT: returning the literal `['serverInfo']`. This cell dies.
   */
  it('instalar una licencia invalida la clave que server-info registra', async () => {
    api.getLicense.mockResolvedValue({ ...validLicense, status: 'none' })
    api.installLicense.mockResolvedValue({ ...validLicense, status: 'valid' })

    const qc = createTestQueryClient()
    qc.setQueryData(queryKeys.serverInfo, { version: 'antes' })
    expect(qc.getQueryState(queryKeys.serverInfo)?.isInvalidated).toBe(false)

    const user = userEvent.setup()
    render(
      <QueryClientProvider client={qc}>
        <LicenseTab />
      </QueryClientProvider>,
    )
    await user.click(
      await screen.findByRole('button', {
        name: /(?:change|install) license/i,
      }),
    )
    const dialog = await screen.findByRole('dialog')
    await user.type(
      await screen.findByPlaceholderText(/license-blob/i),
      'some-blob',
    )
    await user.click(within(dialog).getByRole('button', { name: /^install/i }))

    await waitFor(() =>
      expect(qc.getQueryState(queryKeys.serverInfo)?.isInvalidated).toBe(true),
    )
  })

  it.runIf(HAS_ACTIVATION_SLOT)(
    'installing a license re-reads the modules, so their coverage is current (EU-06)',
    async () => {
      api.getLicense.mockResolvedValue({ ...businessLicense, status: 'none' })
      api.installLicense.mockResolvedValue({
        ...businessLicense,
        status: 'valid',
      })
      const user = userEvent.setup()
      wrap(<LicenseTab />)
      await user.click(
        await screen.findByRole('button', {
          name: /(?:change|install) license/i,
        }),
      )
      const dialog = await screen.findByRole('dialog')
      await user.type(
        await screen.findByPlaceholderText(/license-blob/i),
        'some-blob',
      )
      const readsBefore = api.getActivation.mock.calls.length
      await user.click(
        within(dialog).getByRole('button', { name: /^install/i }),
      )
      await waitFor(() =>
        expect(api.getActivation.mock.calls.length).toBeGreaterThan(
          readsBefore,
        ),
      )
    },
  )
})

const badgeFixture = vi.hoisted(() => ({ edition: null as string | null }))
vi.mock('./use-edition-badge', () => ({
  useEditionBadge: () => ({ edition: badgeFixture.edition, shown: true }),
}))
it('includes the commercial badge in Edition and license', async () => {
  badgeFixture.edition = 'business'
  api.getLicense.mockResolvedValue(businessLicense)
  wrap(<LicenseTab />)
  expect(
    await screen.findByLabelText('Olivares AI Business'),
  ).toBeInTheDocument()
})

afterEach(() => {
  badgeFixture.edition = null
})

it('shows the renewal failure and recovery action supplied by the engine', async () => {
  const message =
    'License renewal could not reach the service; restore the connection so automatic renewal can retry.'
  api.getLicense.mockResolvedValue({
    ...validLicense,
    renewal_diagnostic: message,
  })
  wrap(<LicenseTab />)
  expect(await screen.findByText(message)).toBeInTheDocument()
})

// The Edition page (C21a, V10, V12, V14): a summary card, the build facts, and a
// refusal that says its one sentence, the command that finds the cause, and folds the rest.
describe('the Edition page: summary card, build facts, refusal', () => {
  const FINGERPRINT = 'a1b2c3d4'.repeat(8)
  const VERIFY = 'olivares license verify --file ./customer.license'
  const withInfo = (license: Record<string, unknown>) => {
    const qc = createTestQueryClient()
    qc.setQueryData(queryKeys.serverInfo, {
      version: '1.0',
      build: {
        commit: 'abc1234',
        date: '2026-11-01',
        os: 'linux',
        arch: 'amd64',
      },
    })
    api.getLicense.mockResolvedValue(license)
    return render(
      <QueryClientProvider client={qc}>
        <LicenseTab />
      </QueryClientProvider>,
    )
  }

  // V10: the card names the edition in the display face, says the licence is valid, and
  // holds the organization, whether it is active on this server, and the renewal date.
  it('summarizes the edition in the display face, with its state, organization and term', async () => {
    api.getLicense.mockResolvedValue(validLicense)
    wrap(<LicenseTab />)
    const card = (
      await screen.findByText('License valid')
    ).closest<HTMLElement>('[data-slot="license-facts"]')!
    expect(within(card).getByRole('heading', { level: 3 })).toHaveClass(
      'font-display',
    )
    expect(within(card).getByText('Acme Corp')).toBeInTheDocument()
    expect(within(card).getByText('Expires')).toBeInTheDocument()
    expect(
      within(card).getByRole('button', { name: /change license/i }),
    ).toBeInTheDocument()
  })

  // A license is active on one server at a time and nothing counts servers. The engine sends
  // active_on_this_server only while an instance lease runs here (never
  // offline, never in Community); the card then says so, with no number in any form.
  describe('activation on this server', () => {
    const card = async () =>
      (await screen.findByText('License valid')).closest<HTMLElement>(
        '[data-slot="license-facts"]',
      )!

    it('says the license is active on this server while a lease runs here', async () => {
      api.getLicense.mockResolvedValue({
        ...validLicense,
        active_on_this_server: true,
      })
      wrap(<LicenseTab />)
      const label = within(await card()).getByText('Activation')
      expect(
        within(label.closest('div')!).getByText('Active on this server'),
      ).toBeVisible()
    })

    it('shows no row when the engine does not say so: offline, no lease, Community', async () => {
      api.getLicense.mockResolvedValue(validLicense)
      wrap(<LicenseTab />)
      const facts = await card()
      expect(within(facts).queryByText('Activation')).toBeNull()
      expect(within(facts).queryByText('Active on this server')).toBeNull()
    })

    it('never counts instances or servers, even from an engine that still sends a count', async () => {
      api.getLicense.mockResolvedValue({
        ...validLicense,
        active_on_this_server: true,
        instances: { active: 2, limit: 5 },
      } as typeof validLicense)
      wrap(<LicenseTab />)
      const facts = await card()
      expect(within(facts).getByText('Active on this server')).toBeVisible()
      expect(within(facts).queryByText('Instances')).toBeNull()
      expect(within(facts).queryByText(/\b2\b.*\b5\b/)).toBeNull()
      expect(within(facts).queryByText(/no limit/)).toBeNull()
    })
  })

  it('says only what the status says when the license is not valid', async () => {
    api.getLicense.mockResolvedValue({ ...validLicense, status: 'expired' })
    wrap(<LicenseTab />)
    expect(await screen.findByText('Expired')).toBeInTheDocument()
    expect(screen.queryByText('License valid')).not.toBeInTheDocument()
  })

  // V12: the build row says the engine's verdict on this build's installed signed evidence
  // (GET /v1/attestation/components, its engine row), beside where a person checks a download.
  it('says the engine verified this build, with the key that signed it, in the build row', async () => {
    vi.spyOn(attestationApi, 'components').mockResolvedValue({
      trust: { established: false, release: null },
      components: [
        {
          id: 'olivares',
          kind: 'engine',
          name: 'Olivares AI',
          version: '1.0',
          status: 'verified_production',
          reason: 'ok',
          observations: null,
        },
      ],
      read_at: '2026-11-18T00:00:00Z',
    })
    withInfo({ ...validLicense, license_fingerprint: FINGERPRINT })
    const line = await screen.findByTestId('build-verdict')
    expect(line).toHaveTextContent('Verified with the release key')
    // In the build row, beside the version it speaks of.
    const buildRow = line.closest<HTMLElement>('[data-slot="boxed-list-row"]')!
    expect(within(buildRow).getByText('Build')).toBeInTheDocument()
    expect(within(buildRow).getByText('1.0')).toBeInTheDocument()
    expect(screen.queryByText('Releases are signed.')).toBeNull()
    expect(
      screen.getByRole('link', { name: 'How to verify a release' }),
    ).toBeInTheDocument()
  })

  // Where the verdict was not read, the row says only that releases are signed, and where a
  // person checks a download: it claims nothing about this build.
  it('says that releases are signed and where to verify one, and claims nothing about this build', async () => {
    withInfo({ ...validLicense, license_fingerprint: FINGERPRINT })
    expect(await screen.findByText('Releases are signed.')).toBeInTheDocument()
    expect(screen.queryByTestId('build-verdict')).toBeNull()
    expect(
      screen.getByRole('link', { name: 'How to verify a release' }),
    ).toHaveAttribute(
      'href',
      'https://docs.olivares.ai/how-to/verify-a-release/',
    )
    expect(
      screen.queryByText('Build signature not reported'),
    ).not.toBeInTheDocument()
    expect(screen.getByText('abc1234')).toBeInTheDocument()
  })

  it('copies the whole license fingerprint', async () => {
    const user = userEvent.setup()
    withInfo({ ...validLicense, license_fingerprint: FINGERPRINT })
    await screen.findByText(FINGERPRINT)
    await user.click(
      screen.getByRole('button', { name: 'Copy License fingerprint' }),
    )
    expect(await navigator.clipboard.readText()).toBe(FINGERPRINT)
  })

  // Business-hours email support is Olivares AI Business: the row and its
  // address are drawn only where a Business license is in effect on a licensed build.
  it('names support during the grace period of a Business license', async () => {
    withInfo({
      ...validLicense,
      licensed_edition: 'business',
      status: 'grace',
      support_tier: 'business',
    })
    expect(await screen.findByText('Support')).toBeInTheDocument()
  })

  it('names support and where to write under a Business license', async () => {
    withInfo({
      ...validLicense,
      licensed_edition: 'business',
      support_tier: 'business',
    })
    const support = (await screen.findByText('Support')).closest<HTMLElement>(
      '[data-slot="boxed-list-row"]',
    )!
    expect(within(support).getByText('business')).toBeInTheDocument()
    expect(
      within(support).getByRole('link', { name: 'enterprise@olivares.ai' }),
    ).toHaveAttribute('href', 'mailto:enterprise@olivares.ai')
  })

  it.each([
    [
      'a Community build',
      { edition: 'community', status: 'none', source: 'none' },
    ],
    ['an Engineer license', { licensed_edition: 'engineer' }],
    [
      'an expired Business license',
      { licensed_edition: 'business', status: 'expired' },
    ],
    [
      'an invalid Business license',
      { licensed_edition: 'business', status: 'invalid' },
    ],
    [
      'a Business license that is not activated',
      { licensed_edition: 'business', status: 'none' },
    ],
  ])('promises no email support on %s', async (_, over) => {
    withInfo({ ...validLicense, ...over })
    await screen.findByRole('link', { name: 'How to verify a release' })
    expect(screen.queryByText('Support')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: 'enterprise@olivares.ai' }),
    ).not.toBeInTheDocument()
  })

  // V14: one sentence under the field; the command that finds the cause; the rest folded.
  const refuse = async (error: ApiError) => {
    api.getLicense.mockResolvedValue({ ...validLicense, status: 'none' })
    api.installLicense.mockRejectedValue(error)
    const user = userEvent.setup()
    wrap(<LicenseTab />)
    await user.click(
      await screen.findByRole('button', {
        name: /(?:change|install) license/i,
      }),
    )
    const dialog = await screen.findByRole('dialog')
    await user.type(
      within(dialog).getByRole('textbox', { name: /^license/i }),
      'refused-licence',
    )
    await user.click(within(dialog).getByRole('button', { name: /^install/i }))
    await within(dialog).findByRole('alert')
    return dialog
  }

  it('gives a refused license the command that says why, outside the folded details', async () => {
    const dialog = await refuse(
      new ApiError(400, 'license_invalid', 'Signature verification failed'),
    )
    const command = within(dialog).getByText(VERIFY)
    expect(command.closest('details')).toBeNull()
    expect(
      within(dialog).getByText('Technical details').closest('details'),
    ).not.toHaveAttribute('open')
    expect(within(dialog).getAllByRole('alert')).toHaveLength(1)
  })

  it('offers no license command for a failure that is not a refusal of the license', async () => {
    const dialog = await refuse(new ApiError(500, 'internal', 'boom'))
    expect(within(dialog).queryByText(VERIFY)).not.toBeInTheDocument()
  })

  // C21: no ampersand pairs and no raw words of the engine in the page's names; no
  // «Source none» row when nothing is installed.
  it('names the page in plain words and shows no «Source none» for an empty Community build', async () => {
    api.getLicense.mockResolvedValue({
      edition: 'community',
      hot_apply: true,
      status: 'none',
      source: 'none',
      managed_externally: false,
    })
    wrap(<LicenseTab />)
    await screen.findByRole('button', { name: /install license/i })
    expect(screen.queryByText('Source')).not.toBeInTheDocument()
    expect(screen.queryByText(/\bnone\b/i)).not.toBeInTheDocument()
    const settings = (await import('@/lib/i18n/locales/en/settings.json'))
      .default
    const consoleEn = (await import('./i18n/en.json')).default
    for (const name of [
      settings.nav.edition,
      settings.nav.modules,
      consoleEn.license.title,
      consoleEn.license.install,
      consoleEn.license.change,
    ])
      expect(name).not.toMatch(/ & | \/ /)
  })
})

// The plan's capabilities that start off are hidden from navigation until a module is turned
// on, so Settings › Edition names them and points to Settings › Modules. Which edition holds a
// module is the module spec's, never the page's: knowledge is Olivares AI
// Engineer (R11-R13) and finops, Cost, is Olivares AI Business (U5). The four activation
// families are Business: an Engineer licence is not shown them as «not included».
describe('Settings › Edition and the plan modules that are off', () => {
  const engineerLicense = {
    ...validLicense,
    licensed_edition: 'engineer',
    plan: 'engineer',
  }
  const businessLicense = {
    ...validLicense,
    licensed_edition: 'business',
    plan: 'business',
  }
  const mod = (name: string, on: boolean) => ({
    name,
    selected: on,
    running: on,
    applies_live: true,
  })
  const families = {
    edition: 'enterprise',
    restart_required: false,
    presets: [],
    families: [
      {
        key: 'regulated',
        title: 'Regulated Operations',
        addons: ['rtbf-depth'],
        active: [],
      },
    ],
    addons: [
      {
        key: 'rtbf-depth',
        title: 'RTBF depth',
        summary: 'RTBF depth summary.',
        env: '',
        preset: 'regulated',
        family: 'regulated',
        state: 'available',
        license_covered: false,
      },
    ],
  }
  const notice = () =>
    document.querySelector<HTMLElement>('[data-slot="included-modules-off"]')

  beforeEach(() => {
    api.getActivation.mockResolvedValue(families)
  })

  it("names an Engineer plan's modules that are off, and only those, with the way to Settings › Modules", async () => {
    vi.spyOn(modulesApi, 'get').mockResolvedValue({
      running_sessions: 0,
      modules: [
        mod('knowledge', false),
        mod('finops', false),
        mod('skills', true),
        mod('sessions', true),
      ],
    })
    api.getLicense.mockResolvedValue(engineerLicense)
    wrap(<LicenseTab />)
    await waitFor(() => expect(notice()).not.toBeNull())
    expect(notice()).toHaveTextContent('Knowledge')
    expect(notice()).not.toHaveTextContent('Cost')
    expect(
      within(notice()!).getByRole('link', {
        name: 'Turn on in Settings › Modules',
      }),
    ).toHaveAttribute('href', '/settings?section=modules')
  })

  it("names a Business plan's modules that are off, Engineer's included", async () => {
    vi.spyOn(modulesApi, 'get').mockResolvedValue({
      running_sessions: 0,
      modules: [mod('knowledge', false), mod('finops', false)],
    })
    api.getLicense.mockResolvedValue(businessLicense)
    wrap(<LicenseTab />)
    await waitFor(() => expect(notice()).not.toBeNull())
    expect(notice()).toHaveTextContent('Knowledge')
    expect(notice()).toHaveTextContent('Cost')
  })

  it('names a module turned on that waits for the next start as that, never as turned off', async () => {
    vi.spyOn(modulesApi, 'get').mockResolvedValue({
      running_sessions: 1,
      modules: [
        mod('knowledge', false),
        {
          name: 'eventing',
          selected: true,
          running: false,
          applies_live: false,
        },
      ],
    })
    api.getLicense.mockResolvedValue(businessLicense)
    wrap(<LicenseTab />)
    await waitFor(() => expect(notice()).not.toBeNull())
    expect(notice()).toHaveTextContent('Knowledge')
    expect(notice()).not.toHaveTextContent('Eventing')
    expect(
      screen.getByText(
        'Turned on, and running from the next start of the engine: Eventing.',
      ),
    ).toBeVisible()
  })

  it('says nothing when every module of the plan is on', async () => {
    const read = vi.spyOn(modulesApi, 'get').mockResolvedValue({
      running_sessions: 0,
      modules: [mod('knowledge', true), mod('finops', true)],
    })
    api.getLicense.mockResolvedValue(businessLicense)
    wrap(<LicenseTab />)
    await waitFor(() => expect(read).toHaveBeenCalled())
    await screen.findByText('License valid')
    expect(notice()).toBeNull()
  })

  it('reads no modules and says nothing on Community', async () => {
    const read = vi.spyOn(modulesApi, 'get').mockResolvedValue({
      running_sessions: 0,
      modules: [mod('knowledge', false)],
    })
    api.getLicense.mockResolvedValue({
      ...validLicense,
      edition: 'community',
      status: 'none',
      source: 'none',
    })
    wrap(<LicenseTab />)
    await screen.findByRole('button', { name: /(?:change|install) license/i })
    expect(read).not.toHaveBeenCalled()
    expect(notice()).toBeNull()
  })

  it('shows an Engineer licence no Business family as «not included»', async () => {
    vi.spyOn(modulesApi, 'get').mockResolvedValue({
      running_sessions: 0,
      modules: [],
    })
    api.getLicense.mockResolvedValue(engineerLicense)
    wrap(<LicenseTab />)
    await screen.findByText('License valid')
    await waitFor(() => expect(api.getLicense).toHaveBeenCalled())
    expect(screen.queryByText('What your license includes')).toBeNull()
    expect(screen.queryByText(/This license does not include/)).toBeNull()
    expect(screen.queryByText('Regulated Operations')).toBeNull()
  })

  it.runIf(HAS_ACTIVATION_SLOT)(
    'keeps the activation families for a Business licence',
    async () => {
      vi.spyOn(modulesApi, 'get').mockResolvedValue({
        running_sessions: 0,
        modules: [],
      })
      api.getLicense.mockResolvedValue(businessLicense)
      wrap(<LicenseTab />)
      expect(
        await screen.findByText('What your license includes'),
      ).toBeInTheDocument()
      expect(
        await screen.findByText('Regulated Operations'),
      ).toBeInTheDocument()
    },
  )
})

// NATS configured and a server that delivers inside itself: said on the license page, which is
// blamed only when its own status says so.
describe('Settings › Edition and events outside NATS', () => {
  const title = 'Events are delivered inside this server, not through NATS'
  const natsConfigured = (key: string) =>
    api.effectiveConfig.mockResolvedValue({
      entries: [{ key, source: 'env', redacted: true, value: '' }],
      strict_violations: [],
    })
  const inProcess = { dropped: 0, enqueued: 0, handled: 0, subscribers: [] }

  it.each([
    ['expired', 'the license on this server has expired'],
    ['none', 'there is no license on this server'],
    ['valid', 'Restart the server to deliver events through NATS'],
    ['grace', 'Restart the server to deliver events through NATS'],
  ])('under a license %s it says what to do', async (status, says) => {
    natsConfigured('OLIVARES_DURABLE_BUS_CONFIG')
    api.busSnapshot.mockResolvedValue(inProcess)
    api.getLicense.mockResolvedValue({ ...validLicense, status })
    wrap(<LicenseTab />)
    const notice = (await screen.findByText(title)).closest(
      '[data-slot="license-events"]',
    )!
    expect(notice).toHaveTextContent(says)
    if (status !== 'expired' && status !== 'none')
      expect(notice).not.toHaveTextContent(/license/i)
  })

  it('says nothing while the server holds a bridge, connected or not', async () => {
    natsConfigured('OLIVARES_BUS_CONFIG')
    api.busSnapshot.mockResolvedValue({
      ...inProcess,
      bridge: { connected: false },
    })
    api.getLicense.mockResolvedValue({ ...validLicense, status: 'expired' })
    wrap(<LicenseTab />)
    await waitFor(() => expect(api.busSnapshot).toHaveBeenCalled())
    expect(screen.queryByText(title)).toBeNull()
  })

  it('asks for no bus where NATS is not configured', async () => {
    api.getLicense.mockResolvedValue(validLicense)
    wrap(<LicenseTab />)
    expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
    await waitFor(() => expect(api.effectiveConfig).toHaveBeenCalled())
    expect(api.busSnapshot).not.toHaveBeenCalled()
    expect(screen.queryByText(title)).toBeNull()
  })

  it('makes neither read for a person who does not administer the installation', async () => {
    authState.can = (p) => p !== 'system:admin'
    api.getLicense.mockResolvedValue(validLicense)
    wrap(<LicenseTab />)
    expect(await screen.findByText('Acme Corp')).toBeInTheDocument()
    expect(api.effectiveConfig).not.toHaveBeenCalled()
  })
})
