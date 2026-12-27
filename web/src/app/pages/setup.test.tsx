// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// First-boot setup creates the first ORGANIZATION and the superadmin that owns it
// in one operation, and answers with both (core/api/handlers_auth.go handleSetup,
// core/api/dto.go setupResponse). The console must SELECT the returned tenant:
// the tenant store is persisted, so by the time the operator finishes signing in
// the client already sends X-Olivares-Tenant and the console opens on a working
// panel. Without this the very first screen after setup is the "no organization"
// gate, for an organization that already exists.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', () => ({
  useRouterState: () => '',
  useNavigate: () => mockNavigate,
  useRouter: () => undefined,
  Navigate: ({ to }: { to: string }) => <div data-testid="navigate">{to}</div>,
  Link: ({ to, children }: { to: string; children: ReactNode }) => (
    <a href={to}>{children}</a>
  ),
}))

// Setup signs the new administrator straight in. By default the sign-in is
// refused here, so the original "go to /login" path stays pinned; the auto
// sign-in test makes it succeed.
const mockLogin = vi.fn()
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ login: (...args: unknown[]) => mockLogin(...args) }),
}))

const mockSetup = vi.fn()
// The host administrator step: unavailable unless a test opens it.
const mockHostAdminState = vi.fn()
const mockCreateHostAdmin = vi.fn()
// What the engine's server info says; a completed setup flips it.
const engine = {
  setupRequired: true,
  backupKeyRequired: false,
  caFingerprint: '',
  passkeyOrigin: '',
  stepUpPolicy: undefined as string | undefined,
}
vi.mock('@/lib/api/endpoints', () => ({
  authApi: {
    setup: (...args: unknown[]) => mockSetup(...args),
    hostAdminState: (...args: unknown[]) => mockHostAdminState(...args),
    createHostAdmin: (...args: unknown[]) => mockCreateHostAdmin(...args),
    serverInfo: () =>
      Promise.resolve({
        version: 'test',
        engine: 'test',
        setup_required: engine.setupRequired,
        backup_key_required: engine.backupKeyRequired,
        ca_fingerprint_sha256: engine.caFingerprint || undefined,
        ca_fingerprint_sha1: engine.caFingerprint ? 'CC:DD' : undefined,
        passkey_origin: engine.passkeyOrigin || undefined,
        ...(engine.stepUpPolicy ? { step_up_policy: engine.stepUpPolicy } : {}),
        backup_key_path: engine.backupKeyRequired
          ? '/var/lib/olivares/dr-recovery.key'
          : undefined,
        license: { status: 'community', licensee: '' },
      }),
  },
}))

import { SetupPage } from './setup'
import { ApiError } from '@/lib/api/errors'
import { LANGUAGE_CODES } from '@/lib/i18n'
import { useTenantStore } from '@/stores/tenant'
import { withEveryLanguage } from '@/test/languages'
import { PROXY_REFUSED, proxyRefusal } from '@/test/proxy-refusal'

withEveryLanguage()

const authLocales = import.meta.glob('@/lib/i18n/locales/*/auth.json', {
  eager: true,
  import: 'default',
}) as Record<string, { setup: Record<string, string> }>

const errorLocales = import.meta.glob('@/lib/i18n/locales/*/errors.json', {
  eager: true,
  import: 'default',
}) as Record<string, { codes: Record<string, string> }>

const TENANT_ID = '018f5a20-0000-7000-8000-00000000beef'

function Wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return <QueryClientProvider client={qc}>{children}</QueryClientProvider>
}

beforeEach(async () => {
  await i18n.changeLanguage('en')
  vi.clearAllMocks()
  engine.setupRequired = true
  engine.backupKeyRequired = false
  engine.caFingerprint = ''
  engine.passkeyOrigin = ''
  engine.stepUpPolicy = undefined
  mockLogin.mockRejectedValue(new Error('sign-in refused'))
  mockHostAdminState.mockResolvedValue({ state: 'unavailable' })
  localStorage.clear()
  useTenantStore.setState({ activeTenant: null })
})

describe('SetupPage', () => {
  it.each(LANGUAGE_CODES)(
    'renders the recovery key path in %s',
    async (lng) => {
      await i18n.changeLanguage(lng)
      engine.backupKeyRequired = true
      render(<SetupPage />, { wrapper: Wrapper })
      expect(
        await screen.findByTitle('/var/lib/olivares/dr-recovery.key'),
      ).toHaveTextContent('/var/lib/olivares/dr-recovery.key')
    },
  )
  it('requires the appliance recovery key to be saved before setup finishes', async () => {
    engine.backupKeyRequired = true
    const user = userEvent.setup()
    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    expect(
      screen.getByTitle('/var/lib/olivares/dr-recovery.key'),
    ).toHaveTextContent('/var/lib/olivares/dr-recovery.key')
    const submit = screen.getByRole('button', { name: /create administrator/i })
    expect(submit).toBeDisabled()
    await user.click(
      screen.getByRole('checkbox', { name: /saved.*recovery key/i }),
    )
    await user.click(submit)
    await waitFor(() =>
      expect(mockSetup).toHaveBeenCalledWith(
        expect.objectContaining({ backup_key_saved: true }),
      ),
    )
    await waitFor(() =>
      expect(mockNavigate).toHaveBeenCalledWith({
        to: '/login',
        search: { returnTo: '/sessions' },
      }),
    )
  })
  // The first administrator gives their name, as every person added later does,
  // so people read «Emma Carter invited you», never «Administrator».
  it('asks the first administrator their name and sends it with setup', async () => {
    const user = userEvent.setup()
    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    const name = screen.getByLabelText('Your name')
    expect(name).toHaveAccessibleDescription(
      'People see it where you invite them or act. Left empty, you appear as «Administrator».',
    )
    await user.type(name, '  Emma Carter ')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'emma.carter@larkspur.example',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )
    await waitFor(() =>
      expect(mockSetup).toHaveBeenCalledWith(
        expect.objectContaining({
          display_name: 'Emma Carter',
          email: 'emma.carter@larkspur.example',
        }),
      ),
    )
  })
  it('selects the organization setup returned, so the console lands usable', async () => {
    const user = userEvent.setup()
    mockSetup.mockResolvedValue({
      id: 'u-1',
      email: 'admin@example.com',
      status: 'active',
      is_superadmin: true,
      created_at: '2026-08-05T10:00:00Z',
      organization: {
        id: TENANT_ID,
        tenant_id: TENANT_ID,
        name: 'Default Organization',
        slug: 'default',
        status: 'active',
        created_at: '2026-08-05T10:00:00Z',
      },
    })

    render(<SetupPage />, { wrapper: Wrapper })

    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )

    await waitFor(() => expect(mockSetup).toHaveBeenCalledTimes(1))
    // The tenant the ENGINE reported — never one the console assembled.
    await waitFor(() =>
      expect(useTenantStore.getState().activeTenant).toBe(TENANT_ID),
    )
    expect(mockNavigate).toHaveBeenCalledWith({
      to: '/login',
      search: { returnTo: '/sessions' },
    })
  })

  it('signs the new administrator in with what they typed and opens the setup wizard', async () => {
    engine.caFingerprint = 'AA:BB' // the server's own authority serves this page
    const user = userEvent.setup()
    mockSetup.mockResolvedValue({
      id: 'u-1',
      email: 'admin@example.com',
      status: 'active',
      is_superadmin: true,
      created_at: '2026-08-05T10:00:00Z',
    })
    mockLogin.mockResolvedValue({
      token: 'session',
      session_id: 's',
      expires_at: '',
    })

    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )

    // The address step comes first; Continue hands over to adding the first person.
    await user.click(await screen.findByRole('button', { name: /continue/i }))
    expect(
      await screen.findByRole('link', { name: /add a person/i }),
    ).toHaveAttribute('href', '/identity?action=invite')
    // A person who uses the server alone is not stopped here: one link into the product.
    expect(
      screen.getByRole('link', { name: "Skip — I'll add people later" }),
    ).toHaveAttribute('href', '/sessions')
    expect(mockLogin).toHaveBeenCalledWith({
      email: 'admin@example.com',
      password: 'correct-horse-battery',
    })
    expect(mockNavigate).not.toHaveBeenCalledWith({
      to: '/login',
      search: { returnTo: '/sessions' },
    })
  })

  // On a seedless appliance image the new product administrator makes their
  // host account next, for Cockpit and SSH, with the token they already typed.
  it('makes the host account for Cockpit and SSH right after the first administrator', async () => {
    const user = userEvent.setup()
    mockSetup.mockResolvedValue({
      id: 'u-1',
      email: 'admin@example.com',
      status: 'active',
      is_superadmin: true,
      created_at: '2026-08-05T10:00:00Z',
    })
    mockLogin.mockResolvedValue({
      token: 'session',
      session_id: 's',
      expires_at: '',
    })
    mockHostAdminState.mockResolvedValue({ state: 'open' })
    mockCreateHostAdmin.mockResolvedValue({ account: 'ana' })

    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )

    expect(
      await screen.findByRole('heading', { name: /host account/i }),
    ).toBeInTheDocument()
    expect(
      screen.getByText(/cockpit at https:\/\/.*:9090.*ssh/i),
    ).toBeInTheDocument()
    expect(screen.getByText(/olivares-management/i)).toBeInTheDocument()
    // The token is the one typed above: the step does not ask for it again.
    expect(screen.queryByLabelText(/setup token/i)).not.toBeInTheDocument()
    await user.type(screen.getByLabelText(/account name/i), 'ana')
    await user.type(screen.getByLabelText(/^password$/i), 'short')
    await user.type(screen.getByLabelText(/repeat the password/i), 'short')
    await user.click(
      screen.getByRole('button', { name: /make the host account/i }),
    )
    expect(mockCreateHostAdmin).not.toHaveBeenCalled()

    const hostPassword = 'host-pass-' + 'x'.repeat(8)
    await user.clear(screen.getByLabelText(/^password$/i))
    await user.type(screen.getByLabelText(/^password$/i), hostPassword)
    await user.clear(screen.getByLabelText(/repeat the password/i))
    await user.type(screen.getByLabelText(/repeat the password/i), hostPassword)
    await user.click(
      screen.getByRole('button', { name: /make the host account/i }),
    )
    await waitFor(() =>
      expect(mockCreateHostAdmin).toHaveBeenCalledWith({
        token: 'olv_tok',
        account: 'ana',
        password: hostPassword,
      }),
    )
  })

  // journey 1: the first administrator is created in the browser and lands in the
  // product. The browser is on the server's own machine (jsdom is on localhost) and no
  // local authority serves the page, so the address step has nothing to offer it.
  it('lands the new administrator in the product when the address step has nothing to offer', async () => {
    const user = userEvent.setup()
    mockSetup.mockResolvedValue({
      id: 'u-1',
      email: 'admin@example.com',
      status: 'active',
      is_superadmin: true,
      created_at: '2026-08-05T10:00:00Z',
    })
    mockLogin.mockResolvedValue({
      token: 'session',
      session_id: 's',
      expires_at: '',
    })

    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )

    await waitFor(() =>
      expect(mockNavigate).toHaveBeenCalledWith({ to: '/sessions' }),
    )
    expect(screen.queryByRole('button', { name: /continue/i })).toBeNull()
    expect(mockNavigate).not.toHaveBeenCalledWith({
      to: '/login',
      search: { returnTo: '/sessions' },
    })
  })

  // /onboarding loads lazily, so this page is still mounted when its refreshed server
  // info says setup is done; the submitter's own navigation decides, not the door.
  it('keeps the new administrator on the way to the setup wizard while it loads', async () => {
    engine.caFingerprint = 'AA:BB' // the server's own authority serves this page
    const user = userEvent.setup()
    mockSetup.mockImplementation(() => {
      engine.setupRequired = false
      return Promise.resolve({
        id: 'u-1',
        email: 'admin@example.com',
        status: 'active',
        is_superadmin: true,
        created_at: '2026-08-05T10:00:00Z',
      })
    })
    mockLogin.mockResolvedValue({
      token: 'session',
      session_id: 's',
      expires_at: '',
    })

    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )

    // The address step comes first; Continue hands over to adding the first person.
    await user.click(await screen.findByRole('button', { name: /continue/i }))
    expect(
      await screen.findByRole('link', { name: /add a person/i }),
    ).toHaveAttribute('href', '/identity?action=invite')
    // Let the server-info refresh that follows the navigation settle.
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(screen.queryByTestId('navigate')).toBeNull()
    expect(mockNavigate).not.toHaveBeenCalledWith({
      to: '/login',
      search: { returnTo: '/sessions' },
    })
  })

  it('fills the token from the startup panel link and removes it from the address', async () => {
    window.history.replaceState(null, '', '/setup#token=olst_FROMTHELINK')
    render(<SetupPage />, { wrapper: Wrapper })
    expect(await screen.findByLabelText(/setup token/i)).toHaveValue(
      'olst_FROMTHELINK',
    )
    expect(window.location.hash).toBe('')
    expect(window.location.pathname).toBe('/setup')
  })

  it('downloads the certificate from the address step and offers no company-certificate link', async () => {
    engine.caFingerprint = 'AA:BB'
    const user = userEvent.setup()
    mockSetup.mockResolvedValue({
      id: 'u-1',
      email: 'a@example.com',
      status: 'active',
      is_superadmin: true,
      created_at: '2026-08-05T10:00:00Z',
    })
    mockLogin.mockResolvedValue({ token: 's', session_id: 's', expires_at: '' })
    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'a@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )
    const download = await screen.findByRole('link', {
      name: /download the certificate/i,
    })
    expect(download).toHaveAttribute('href', '/v1/server/ca.crt')
    expect(download).toHaveAttribute('download')
    // The fingerprint and the sentence that says what to compare it with sit beside the download.
    expect(screen.getByText('SHA-256 AA:BB')).toBeInTheDocument()
    expect(screen.getByText('SHA-1 CC:DD')).toBeInTheDocument()
    expect(
      screen.getByText(
        /compare these fingerprints with the ones it printed with its setup token/i,
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText(/company's certificate/i)).toBeNull()
  })

  it('asks for the 8 characters its help text promises', async () => {
    const user = userEvent.setup()
    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'a@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'short')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )
    // The field's error sits in a span inside its alert (the shared Field primitive).
    const said = await screen.findByText(/use at least 8 characters/i)
    expect(said.closest('[role="alert"]')).not.toBeNull()
    expect(mockSetup).not.toHaveBeenCalled()
  })

  it('keeps the error of the token field in its description', async () => {
    const user = userEvent.setup()
    render(<SetupPage />, { wrapper: Wrapper })
    const token = await screen.findByLabelText(/setup token/i)
    await user.clear(token)
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )
    await waitFor(() =>
      expect(token.getAttribute('aria-describedby')).toMatch(/error/),
    )
    expect(token.getAttribute('aria-describedby')).toContain(
      'setup-token-where',
    )
  })

  it('sends a visitor who arrives after setup to the sign-in page', async () => {
    engine.setupRequired = false
    render(<SetupPage />, { wrapper: Wrapper })
    expect((await screen.findByTestId('navigate')).textContent).toBe('/login')
  })

  it('opens the setup wizard when the session travels in the browser cookie', async () => {
    engine.caFingerprint = 'AA:BB' // the server's own authority serves this page
    const user = userEvent.setup()
    mockSetup.mockResolvedValue({
      id: 'u-1',
      email: 'admin@example.com',
      status: 'active',
      is_superadmin: true,
      created_at: '2026-08-05T10:00:00Z',
    })
    mockLogin.mockResolvedValue({
      csrf_token: 'c',
      session_id: 's',
      expires_at: '',
    })

    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )

    // The address step comes first; Continue hands over to adding the first person.
    await user.click(await screen.findByRole('button', { name: /continue/i }))
    expect(
      await screen.findByRole('link', { name: /add a person/i }),
    ).toHaveAttribute('href', '/identity?action=invite')
    expect(mockNavigate).not.toHaveBeenCalledWith({
      to: '/login',
      search: { returnTo: '/sessions' },
    })
  })

  it('falls back to the sign-in page when the new session needs a second factor', async () => {
    const user = userEvent.setup()
    mockSetup.mockResolvedValue({
      id: 'u-1',
      email: 'admin@example.com',
      status: 'active',
      is_superadmin: true,
      created_at: '2026-08-05T10:00:00Z',
    })
    mockLogin.mockResolvedValue({ mfa_required: true, mfa_token: 'm' })

    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )

    await waitFor(() =>
      expect(mockNavigate).toHaveBeenCalledWith({
        to: '/login',
        search: { returnTo: '/sessions' },
      }),
    )
  })

  it('leaves the selection empty when setup reports no organization', async () => {
    const user = userEvent.setup()
    // An engine that answers without an organization is not a reason to invent a
    // tenant id: the console proceeds with none and the gate takes over.
    mockSetup.mockResolvedValue({
      id: 'u-1',
      email: 'admin@example.com',
      status: 'active',
      is_superadmin: true,
      created_at: '2026-08-05T10:00:00Z',
    })

    render(<SetupPage />, { wrapper: Wrapper })

    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )

    await waitFor(() =>
      expect(mockNavigate).toHaveBeenCalledWith({
        to: '/login',
        search: { returnTo: '/sessions' },
      }),
    )
    expect(useTenantStore.getState().activeTenant).toBeNull()
  })

  //the wizard is the FIRST screen of a self-hosted install, and a first boot
  // that fails by CONFIGURATION must say what to configure. The engine now answers
  // 501 cross_tenant_admin_pool_not_configured instead of a mute 500 (core/api/
  // errors.go), but the console renders `errors:codes.<code>` and falls back to
  // "Something went wrong." for a code it has no entry for — so a backend fix alone
  // would still have reached the operator as the generic string.
  it('tells the operator what to provision when the engine has no cross-tenant admin pool', async () => {
    const user = userEvent.setup()
    mockSetup.mockRejectedValue(
      new ApiError(
        501,
        'cross_tenant_admin_pool_not_configured',
        'This deployment has no cross-tenant admin database pool.',
      ),
    )

    render(<SetupPage />, { wrapper: Wrapper })

    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )

    // The two things the operator has to DO — provision the role, then point the
    // server at it. Without both, the screen is sympathy rather than a remedy.
    //
    // The command is asserted, not just a filename: the first draft of this remedy
    // named deploy/postgres/01-app-role.sql, whose admin-role block is commented out
    // end to end, so following the screen got you nothing (F8).
    const shown = await screen.findByText(/--admin-dsn/)
    expect(shown.textContent).toMatch(/olivares db init/)
    // The engine's own first remedy (core/api/errors.go): install the tenant inventory on
    // the database it already uses; the admin role stays the alternative.
    expect(shown.textContent).toMatch(/--install-directory-inventory/)
    expect(shown.textContent).toMatch(/--admin-role/)
    expect(shown.textContent).toMatch(/NOSUPERUSER BYPASSRLS/)
    // Both commands read as commands, with no backtick left on the screen.
    expect(shown.textContent).not.toContain('`')
    expect(
      [...shown.querySelectorAll('code')].map((c) => c.textContent),
    ).toEqual([
      'olivares db init --superuser-dsn <superuser DSN> --data-dir <data directory> --install-directory-inventory',
      'olivares db init --superuser-dsn <dsn> --admin-role olivares_admin --admin-password-file <file>',
    ])
    expect(screen.queryByText(/Something went wrong/i)).toBeNull()
  })

  //: the engine prints the token on its STARTUP OUTPUT (cmd/olivares/cmd_serve.go
  // announceSetup), not in its structured log. A terminal shows it, but a container
  // keeps it in `docker logs` and the packaged service in the journal, and the README
  // Compose path takes a replacement from `first-boot --new-token`. The screen used
  // to name only the terminal and to say the token was "not written to the log".
  it('says where the setup token is on every install path', async () => {
    render(<SetupPage />, { wrapper: Wrapper })
    const field = await screen.findByLabelText(/setup token/i)
    const hintId = field.getAttribute('aria-describedby')!.split(' ')[0]
    const hint = document.getElementById(hintId)!.textContent!
    // The commands read as commands, not as text between backticks.
    expect(hint).not.toContain('`')
    const codes = [...document.getElementById(hintId)!.querySelectorAll('code')]
    // One exact command per install, as the README and the install guides give it: a
    // package mints the token as root (the journal never shows it), Alpine's OpenRC writes it
    // to the server's log, a container prints it in its first start's log, and the Server
    // leaves it root-only on the machine.
    expect(codes.map((c) => c.textContent)).toEqual([
      'sudo olivares first-boot --data-dir=/var/lib/olivares --new-token',
      "sudo sed -n '/FIRST-BOOT SETUP/,/========================/p' /var/log/olivares.log",
      "docker logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'",
      'docker exec olivares olivares first-boot --new-token',
      'sudo cat /var/lib/olivares-appliance/setup-token',
    ])
    expect(hint).not.toMatch(/journalctl/)
    expect(hint).toMatch(/journal never shows the token/i)
    expect(hint).toMatch(/Olivares AI Server/)
    expect(screen.queryByText(/printed when it first started/i)).toBeNull()
    expect(screen.queryByText(/not written to the log/i)).toBeNull()
    expect(screen.queryByText(/terminal where Olivares started/i)).toBeNull()
  })

  it('points a rejected token at the replacement first-boot prints', async () => {
    const user = userEvent.setup()
    mockSetup.mockRejectedValue(new ApiError(403, 'forbidden', 'forbidden'))

    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olst_old')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )

    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toMatch(/mint a replacement on the server/)
    expect(alert.textContent).not.toContain('`')
    expect(
      [...alert.querySelectorAll('code')].map((c) => c.textContent),
    ).toEqual([
      'sudo olivares first-boot --data-dir=/var/lib/olivares --new-token',
      'docker exec olivares olivares first-boot --new-token',
    ])
    // V11: the refusal is the token field's own error: the sentence, the command that
    // fixes it, and the technical details folded under it (closed, outside the alert).
    const field = alert.closest('[data-slot="field"]') as HTMLElement
    expect(field).toContainElement(screen.getByLabelText(/setup token/i))
    expect(alert.querySelector('[data-slot="field-fix"] code')).not.toBeNull()
    const fold = field.querySelector(
      'details[data-slot="field-details"]',
    ) as HTMLElement
    expect(fold).not.toHaveAttribute('open')
    expect(fold).toHaveTextContent('POST /v1/setup · 403 · forbidden')
    expect(alert.contains(fold)).toBe(false)
    // One alert on the page: the refusal is not said a second time at the form's foot.
    expect(screen.getAllByRole('alert')).toHaveLength(1)
  })

  // Only the engine's plain `forbidden` is the token refusal (core/api/handlers_auth.go
  // handleSetup). A 403 with its own code, such as residency_violation from provisioning
  // the first organization, is not a token problem and must not send the operator to
  // mint one.
  it('keeps the token advice for the token refusal only', async () => {
    const user = userEvent.setup()
    mockSetup.mockRejectedValue(
      new ApiError(403, 'residency_violation', 'residency violation'),
    )

    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olst_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )

    expect((await screen.findByRole('alert')).textContent).not.toMatch(
      /setup token/i,
    )
  })

  // Behind a reverse proxy the server does not trust, setup is refused before the token is
  // read: a new token would not help, and the page used to send people to mint one.
  it('says the reverse proxy, not the token, when the server does not trust it', async () => {
    const user = userEvent.setup()
    mockSetup.mockRejectedValue(proxyRefusal())

    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olst_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent(PROXY_REFUSED)
    expect(alert).toHaveTextContent('OLIVARES_LOGIN_TRUSTED_PROXIES')
    expect(alert).not.toHaveTextContent(/setup token|first-boot/i)
    expect(screen.getAllByRole('alert')).toHaveLength(1)
  })

  // The command is not translated, so every locale must name it.
  it('names the replacement token command in every locale', () => {
    expect(Object.keys(authLocales).sort()).toEqual(
      LANGUAGE_CODES.map((l) => `/src/lib/i18n/locales/${l}/auth.json`).sort(),
    )
    for (const [file, { setup }] of Object.entries(authLocales)) {
      for (const command of [
        '`sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`',
        '`docker exec olivares olivares first-boot --new-token`',
      ])
        expect(
          setup.invalidTokenFix,
          `${file} setup.invalidTokenFix`,
        ).toContain(command)
      // The sentence is the error; the command belongs to the fix under it.
      expect(setup.invalidToken, `${file} setup.invalidToken`).not.toContain(
        '`',
      )
    }
  })

  //: a token file the engine cannot read is not a wrong token. The engine answers
  // 503 setup_token_unreadable; without a catalog entry the screen would fall back to
  // "Something went wrong.", and the token advice would send the operator to retype it.
  it('names the remedy when the engine cannot read its setup token', async () => {
    const user = userEvent.setup()
    mockSetup.mockRejectedValue(
      new ApiError(503, 'setup_token_unreadable', 'setup token unreadable'),
    )

    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olst_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )

    const alert = await screen.findByRole('alert')
    const shown = alert.textContent
    expect(shown).toMatch(/cannot read its setup token file/)
    expect(shown).not.toContain('`')
    expect(alert.querySelector('code')!.textContent).toBe(
      'olivares first-boot --data-dir <data directory> --new-token',
    )
    expect(shown).not.toMatch(/Something went wrong/i)
  })

  it('names the same unreadable-token command in every locale', () => {
    expect(Object.keys(errorLocales).sort()).toEqual(
      LANGUAGE_CODES.map(
        (l) => `/src/lib/i18n/locales/${l}/errors.json`,
      ).sort(),
    )
    for (const [file, { codes }] of Object.entries(errorLocales))
      expect(
        codes.setup_token_unreadable,
        `${file} codes.setup_token_unreadable`,
      ).toContain(
        '`olivares first-boot --data-dir <data directory> --new-token`',
      )
  })

  // The engine names the first organization "Default Organization" when setup sends no
  // name (core/api/handlers_auth.go firstOrgNaming), and the console shows the stored
  // name as is: a Spanish setup left a Spanish sidebar with one English label.
  // The page sends the name in the language the person set up in; English sends none, so
  // the engine's published default (name and "default" handle) stays what it was.
  describe('first organization name', () => {
    afterEach(async () => {
      await i18n.changeLanguage('en')
    })

    async function submitSetup() {
      const user = userEvent.setup()
      mockSetup.mockResolvedValue({
        id: 'u-1',
        email: 'admin@example.com',
        status: 'active',
        is_superadmin: true,
        created_at: '2026-08-05T10:00:00Z',
      })
      render(<SetupPage />, { wrapper: Wrapper })
      await user.type(
        await screen.findByLabelText(i18n.t('auth:setup.token')),
        'olv_tok',
      )
      await user.type(
        screen.getByLabelText(i18n.t('auth:setup.email')),
        'admin@example.com',
      )
      await user.type(
        screen.getByLabelText(i18n.t('auth:setup.password')),
        'correct-horse-battery',
      )
      await user.click(
        screen.getByRole('button', { name: i18n.t('auth:setup.submit') }),
      )
      await waitFor(() => expect(mockSetup).toHaveBeenCalledTimes(1))
      return mockSetup.mock.calls[0]![0] as Record<string, unknown>
    }

    it.each(['en', 'en-US'])(
      'sends no name in %s, so the engine default stays',
      async (lng) => {
        await i18n.changeLanguage(lng)
        const sent = await submitSetup()
        expect(sent).toStrictEqual({
          token: 'olv_tok',
          email: 'admin@example.com',
          password: 'correct-horse-battery',
        })
      },
    )

    // A catalog that has not loaded answers with the English text; that must not
    // reach the engine as a name (it would take the handle "default-organization").
    it('sends no name when the language catalog did not load', async () => {
      await i18n.changeLanguage('es')
      i18n.removeResourceBundle('es', 'auth')
      try {
        const sent = await submitSetup()
        expect(sent).not.toHaveProperty('organization')
      } finally {
        i18n.addResourceBundle(
          'es',
          'auth',
          authLocales['/src/lib/i18n/locales/es/auth.json']!,
        )
      }
    })

    it.each(LANGUAGE_CODES.filter((l) => l !== 'en'))(
      'sends the organization name in %s, not the English default',
      async (lng) => {
        await i18n.changeLanguage(lng)
        const sent = await submitSetup()
        const expected =
          authLocales[`/src/lib/i18n/locales/${lng}/auth.json`]!.setup
            .organization
        expect(expected, `${lng} setup.organization`).toBeTruthy()
        expect(sent.organization).toBe(expected)
        expect(sent.organization).not.toBe('Default Organization')
      },
    )
  })
})

// /setup is one centred 400 px card, like every public page
// (login, invitation, pairing): the shell's one sheet, on every step of the way.
describe('one centred card', () => {
  function expectOneSheet() {
    const sheets = document.querySelectorAll('[data-slot="auth-sheet"]')
    expect(sheets).toHaveLength(1)
    expect(document.querySelectorAll('[data-slot="card"]')).toHaveLength(0)
    expect(sheets[0]).toContainElement(
      screen.getByRole('heading', { level: 1 }),
    )
  }

  it('holds the account form, token and backup key confirmation included', async () => {
    engine.backupKeyRequired = true
    render(<SetupPage />, { wrapper: Wrapper })
    await screen.findByLabelText(/setup token/i)
    expectOneSheet()
    const sheet = document.querySelector('[data-slot="auth-sheet"]')!
    expect(sheet).toContainElement(screen.getByLabelText(/setup token/i))
    expect(sheet).toContainElement(screen.getByRole('checkbox'))
    expect(sheet).toContainElement(
      screen.getByRole('button', { name: /create administrator/i }),
    )
  })

  it('holds the address step and the person step', async () => {
    engine.caFingerprint = 'AA:BB'
    const user = userEvent.setup()
    mockSetup.mockResolvedValue({
      id: 'u-1',
      email: 'admin@example.com',
      status: 'active',
      is_superadmin: true,
      created_at: '2026-08-05T10:00:00Z',
    })
    mockLogin.mockResolvedValue({ token: 's', session_id: 's', expires_at: '' })
    render(<SetupPage />, { wrapper: Wrapper })
    await user.type(await screen.findByLabelText(/setup token/i), 'olv_tok')
    await user.type(
      screen.getByLabelText(/administrator email/i),
      'admin@example.com',
    )
    await user.type(screen.getByLabelText(/password/i), 'correct-horse-battery')
    await user.click(
      screen.getByRole('button', { name: /create administrator/i }),
    )
    await screen.findByRole('link', { name: /download the certificate/i })
    expectOneSheet()
    await user.click(screen.getByRole('button', { name: /continue/i }))
    await screen.findByRole('link', { name: /add a person/i })
    expectOneSheet()
  })

  it('suppresses PasskeyAddressNotice on localhost Day-1 setup when step-up policy is none, and shows it when enabled', async () => {
    engine.passkeyOrigin = 'https://olivares.local:8443'
    engine.stepUpPolicy = 'none'
    const first = render(<SetupPage />, { wrapper: Wrapper })
    await screen.findByLabelText(/setup token/i)
    expect(screen.queryByTestId('passkey-address-notice')).toBeNull()
    first.unmount()

    // Absent policy (fresh Day-1 boot) on localhost also suppresses the notice.
    engine.stepUpPolicy = undefined
    const second = render(<SetupPage />, { wrapper: Wrapper })
    await screen.findByLabelText(/setup token/i)
    expect(screen.queryByTestId('passkey-address-notice')).toBeNull()
    second.unmount()

    // When step-up policy is enabled, the notice renders for another origin.
    engine.stepUpPolicy = 'passkey'
    render(<SetupPage />, { wrapper: Wrapper })
    expect(
      await screen.findByTestId('passkey-address-notice'),
    ).toBeInTheDocument()
  })

  it('always warns on /setup opened by an IP address even when step-up policy is none', async () => {
    const originalLocation = window.location
    const setHref = (href: string) => {
      Object.defineProperty(window, 'location', {
        configurable: true,
        value: new URL(href),
      })
      Object.defineProperty(window, 'isSecureContext', {
        configurable: true,
        value: true,
      })
    }
    try {
      setHref('https://192.168.1.50:8443/setup')
      // Fresh Day-1 setup with passkey_origin declared and no step-up policy yet.
      engine.passkeyOrigin = 'https://ai.larkspur.example:8443'
      engine.stepUpPolicy = undefined
      const withOrigin = render(<SetupPage />, { wrapper: Wrapper })
      const notice = await screen.findByTestId('passkey-address-notice')
      expect(notice).toBeInTheDocument()
      expect(screen.getByTestId('passkey-address-full-name')).toHaveAttribute(
        'href',
        'https://ai.larkspur.example:8443/setup',
      )
      withOrigin.unmount()

      // Fresh Day-1 setup opened by IP when passkey_origin is not yet declared.
      engine.passkeyOrigin = ''
      engine.stepUpPolicy = 'none'
      const withoutOrigin = render(<SetupPage />, { wrapper: Wrapper })
      expect(
        await screen.findByTestId('passkey-address-notice'),
      ).toBeInTheDocument()
      withoutOrigin.unmount()
    } finally {
      Object.defineProperty(window, 'location', {
        configurable: true,
        value: originalLocation,
      })
    }
  })
})
