// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ACT RESUMES AFTER A FIRST PASSKEY, TOO. Real use, extra check = Passkey: a person who
// signed in with a password and has no passkey pressed Ctrl+J; the step-up's Authenticate
// answered no_webauthn_credential, the dialog offered the registration, the person
// registered a passkey and authenticated with it, and the dialog closed with no terminal:
// the first refusal had dropped the retry. The act now goes on once, after the in-dialog
// registration, as it does after an authenticator code. Add connector's Save, whose form
// the person reviews again after a first enrollment, keeps its own rule (its journey test).
import { type QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { AuthProvider } from '@/lib/auth/context'
import { configureApiClient } from '@/lib/api/client'
import { queryKeys } from '@/lib/api/query'
import type { Whoami } from '@/lib/api/types'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { createStepUpOwner, useStepUpStore } from '@/stores/step-up'
import { createTestQueryClient } from '@/test/intel'
import { StepUpHost } from './step-up-host'

const principal = (aal: number): Whoami => ({
  user_id: 'u-ava',
  kind: 'user',
  actor: 'u-ava',
  display_name: 'Ava',
  superadmin: true,
  grants: [],
  aal,
  amr: aal >= 3 ? ['pwd', 'webauthn'] : ['pwd'],
  admin_step_up: 'passkey',
})
const bytes = new Uint8Array([1, 2, 3]).buffer
const credential = {
  id: 'key1',
  type: 'public-key',
  rawId: bytes,
  response: {
    clientDataJSON: bytes,
    attestationObject: bytes,
    authenticatorData: bytes,
    signature: bytes,
    userHandle: null,
  },
}
const options = {
  publicKey: {
    challenge: 'AQID',
    rp: { name: 'Fixture' },
    user: { id: 'AQID', name: 'ava', displayName: 'Ava' },
    pubKeyCredParams: [{ type: 'public-key', alg: -7 }],
  },
}
const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
let enrolled: boolean
let serverAal: number
let calls: string[]
let qc: QueryClient

beforeEach(() => {
  enrolled = false
  serverAal = 1
  calls = []
  qc = createTestQueryClient()
  qc.setQueryData(queryKeys.whoami, principal(1))
  useStepUpStore.getState().clear()
  useTenantStore.setState({ activeTenant: 't1' })
  useSessionStore.getState().setSession({
    csrfToken: 'fixture',
    sessionId: 'fixture-session',
    expiresAt: '',
  })
  configureApiClient({
    getToken: () => null,
    getCSRFToken: () => useSessionStore.getState().csrfToken,
    getTenant: () => useTenantStore.getState().activeTenant,
    onUnauthorized: vi.fn(),
    getExpiresAt: () => null,
    refreshSession: async () => false,
  })
  vi.stubGlobal('PublicKeyCredential', function PublicKeyCredential() {})
  Object.defineProperty(navigator, 'credentials', {
    configurable: true,
    value: {
      get: vi.fn().mockResolvedValue(credential),
      create: vi.fn().mockResolvedValue(credential),
    },
  })
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const call = `${init?.method ?? 'GET'} ${url}`
      calls.push(call)
      if (url === '/v1/auth/whoami') return json(principal(serverAal))
      if (url === '/v1/auth/confirm-password') return json({ ok: true })
      if (url.endsWith('/authenticate/options'))
        return enrolled
          ? json(options)
          : json(
              {
                error: {
                  code: 'no_webauthn_credential',
                  message: 'no_webauthn_credential',
                },
              },
              400,
            )
      if (url.endsWith('/register/options')) return json(options)
      if (url.endsWith('/register')) {
        enrolled = true
        return json({ ok: true })
      }
      if (url.endsWith('/authenticate')) {
        serverAal = 3
        return json({ ok: true, aal: 3 })
      }
      if (url === '/v1/auth/webauthn/credentials')
        return json({
          items: enrolled ? [{ id: 'key1', name: 'Laptop' }] : [],
        })
      throw new Error(`Unhandled fixture request: ${call}`)
    }),
  )
})
afterEach(() => {
  cleanup()
  useStepUpStore.getState().clear()
  qc.clear()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

const authenticate = () =>
  screen.getByRole('button', {
    name: /authenticate with (a )?(passkey|security key)/i,
  })

it('opens the terminal by itself once a first passkey is registered and used in the dialog', async () => {
  const openTerminal = vi.fn()
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={qc}>
      <AuthProvider>
        <StepUpHost />
      </AuthProvider>
    </QueryClientProvider>,
  )
  act(() => {
    useStepUpStore.getState().require({
      action: 'terminal',
      owner: createStepUpOwner(qc),
      retry: openTerminal,
    })
  })
  await waitFor(() => expect(authenticate()).toBeEnabled())
  await user.click(authenticate())
  const name = await screen.findByRole('textbox', { name: /passkey name/i })
  // The refusal that offers the registration keeps the act pending: the dialog still says
  // it resumes.
  expect(useStepUpStore.getState().request?.retry).toBeDefined()
  expect(openTerminal).not.toHaveBeenCalled()
  await user.type(name, 'Laptop')
  const password = screen.queryByLabelText('Your password')
  if (password) await user.type(password, 'ava-secret')
  await user.click(screen.getByRole('button', { name: /^register passkey$/i }))
  await screen.findByText(/passkey registered/i)
  expect(openTerminal).not.toHaveBeenCalled()
  await user.click(authenticate())
  await waitFor(() => expect(openTerminal).toHaveBeenCalledTimes(1))
  await waitFor(() => expect(useStepUpStore.getState().request).toBeNull())
  expect(calls).toContain('POST /v1/auth/webauthn/authenticate')
  // Once: a late callback or a second close does not open a second terminal.
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 20))
  })
  expect(openTerminal).toHaveBeenCalledTimes(1)
})
