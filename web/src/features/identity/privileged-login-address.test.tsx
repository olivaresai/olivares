// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SIGN-IN PANEL ASKS THE SAME ADDRESS POLICY THE STEP-UP DOES. On the Server ISO
// at https://olivares:8443 (the bare LAN name) «Register passkey» was offered, the
// engine refused (503 webauthn_relying_party_unusable: a single label is no relying
// party) and the panel said «your browser may not support WebAuthn». The server names
// where its passkeys work (server-info passkey_origin): the panel says so, links it,
// and does not offer the click the browser refuses.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ReactElement } from 'react'
import { ApiError } from '@/lib/api/errors'

const { api, authState, serverInfo, enroll, toast } = vi.hoisted(() => ({
  api: { webauthnCredentials: vi.fn() },
  authState: { activeTenant: 't1', principal: null, can: () => true },
  serverInfo: { data: undefined as { passkey_origin?: string } | undefined },
  enroll: { enrollPasskey: vi.fn(), canEnrollPasskey: vi.fn(() => true) },
  toast: { error: vi.fn(), success: vi.fn() },
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => serverInfo,
}))
vi.mock('@/components/ui/toaster', () => ({ toast }))
vi.mock('@/features/identity/enroll-passkey', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, ...enroll }
})
vi.mock('@/features/identity/api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, identityApi: { ...(real.identityApi as object), ...api } }
})
import { PasskeysManagementSection } from '@/features/identity/privileged-login'
import { en } from '@/features/identity/i18n'

const declared = 'https://olivares.local:8443'

function at(href: string) {
  vi.spyOn(window, 'location', 'get').mockReturnValue({
    ...window.location,
    href,
  } as Location)
  Object.defineProperty(window, 'isSecureContext', {
    value: true,
    configurable: true,
  })
  vi.stubGlobal('PublicKeyCredential', function () {} as unknown)
  Object.defineProperty(navigator, 'credentials', {
    value: {
      get: () => Promise.resolve(null),
      create: () => Promise.resolve(null),
    },
    configurable: true,
  })
}

function wrap(node: ReactElement = <PasskeysManagementSection />) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}>{node}</QueryClientProvider>)
}

const register = () =>
  screen.findByRole('button', { name: en.login.passkeys.register })

beforeEach(() => {
  vi.clearAllMocks()
  api.webauthnCredentials.mockResolvedValue({ items: [] })
  serverInfo.data = { passkey_origin: declared }
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('the Sign-in passkey panel and the address passkeys work at', () => {
  it('at the bare host name: names the full name, links this page there, offers no registration', async () => {
    at('https://olivares:8443/settings?section=signIn')
    wrap()
    expect(await register()).toBeDisabled()
    const link = screen.getByTestId('passkey-address-full-name')
    expect(link).toHaveTextContent(declared)
    expect(link).toHaveAttribute('href', `${declared}/settings?section=signIn`)
    expect(
      screen.getByText(en.assurance.address.fullNameBody),
    ).toBeInTheDocument()
  })

  it('at the LAN address the banner prints: the same', async () => {
    at('https://192.168.77.80:8443/settings?section=signIn')
    wrap()
    expect(await register()).toBeDisabled()
    expect(screen.getByTestId('passkey-address-full-name')).toHaveAttribute(
      'href',
      `${declared}/settings?section=signIn`,
    )
  })

  it('at the declared name: no notice, and registration is offered', async () => {
    at(`${declared}/settings?section=signIn`)
    wrap()
    expect(await register()).toBeEnabled()
    expect(screen.queryByTestId('passkey-address-notice')).toBeNull()
  })

  it('a 503 webauthn_relying_party_unusable is the address state, never «your browser may not support WebAuthn»', async () => {
    at(`${declared}/settings?section=signIn`)
    enroll.enrollPasskey.mockRejectedValue(
      new ApiError(503, 'webauthn_relying_party_unusable', 'no relying party'),
    )
    wrap()
    fireEvent.click(await register())
    const dialog = await screen.findByRole('dialog')
    // A session that used no factor proves the password with its first passkey.
    fireEvent.change(
      within(dialog).getByLabelText(en.assurance.passwordLabel),
      {
        target: { value: 'emma-secret' },
      },
    )
    const buttons = Array.from(dialog.querySelectorAll('button')).filter(
      (b) => b.textContent === en.login.passkeys.register,
    )
    fireEvent.click(buttons[buttons.length - 1])
    expect(
      await screen.findByText(en.assurance.relyingPartyUnusable),
    ).toBeInTheDocument()
    await waitFor(() => expect(enroll.enrollPasskey).toHaveBeenCalled())
    expect(toast.error).not.toHaveBeenCalledWith(
      en.login.passkeys.registerFailed,
    )
  })
})
