// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Under the authenticator-code policy, the step-up asks a session for its code
// only when the session has not used it. A session signed in with its code that
// is still refused is being asked for a passkey: choosing Passkey as the extra
// check right after a code sign-in answers step_up_required until a passkey
// ceremony runs on this session. Offering «Sign in again» there only led back to
// the same refusal, and the passkey was never asked.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const authState = vi.hoisted(() => ({
  principal: null as Record<string, unknown> | null,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))

const api = vi.hoisted(() => ({ pivStatus: vi.fn() }))
const totp = vi.hoisted(() => ({ status: vi.fn() }))
// jsdom exposes no WebAuthn API; the support probe says yes so the panel draws
// its ceremony, as a browser with passkeys would.
vi.mock('./webauthn', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, isWebAuthnSupported: () => true }
})
vi.mock('./api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return {
    ...real,
    identityApi: { ...(real.identityApi as object), ...api },
    totpApi: { ...(real.totpApi as object), ...totp },
  }
})

import { AAL, StepUpPanel } from './assurance'

function panel(factor?: 'totp' | 'passkey') {
  return render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <StepUpPanel
        minAal={AAL.HARDWARE}
        currentAal={AAL.PASSWORD}
        action="stepUpPolicy"
        factor={factor}
      />
    </QueryClientProvider>,
  )
}

const signIn = { name: /sign in again/i }
const passkey = { name: /authenticate with passkey/i }

describe('the step-up remedy under the authenticator-code policy', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    api.pivStatus.mockResolvedValue({ presented: false })
    totp.status.mockResolvedValue({ enrolled: true })
  })

  it.each([
    ['signed in with its code', ['pwd', 'totp']],
    ['signed in with a passkey', ['webauthn']],
  ])('asks a session %s for the passkey', async (_, amr) => {
    authState.principal = {
      kind: 'user',
      user_id: 'u1',
      aal: 1,
      amr,
      admin_step_up: 'totp',
      step_up_satisfied: true,
    }
    panel()
    expect(await screen.findByRole('button', passkey)).toBeInTheDocument()
    expect(screen.queryByRole('button', signIn)).not.toBeInTheDocument()
  })

  it('asks a session signed in without its code for the code, in place', async () => {
    authState.principal = {
      kind: 'user',
      user_id: 'u1',
      aal: 1,
      amr: ['pwd'],
      admin_step_up: 'totp',
      step_up_satisfied: false,
    }
    panel()
    expect(
      await screen.findByLabelText('Code from your app, or a recovery code'),
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', signIn)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', passkey)).not.toBeInTheDocument()
  })
})

// An act can ask for the code itself (the admin shell of Olivares AI Business), whatever the
// extra check is and again in a session that used one hours ago. The person who opened the
// console at the IP address of the install guide has no passkey that could work there.
describe('the step-up of an act whose refusal names the factor', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    api.pivStatus.mockResolvedValue({ presented: false })
    totp.status.mockResolvedValue({ enrolled: true })
    authState.principal = {
      kind: 'user',
      user_id: 'u1',
      aal: 1,
      amr: ['pwd', 'totp'],
      admin_step_up: 'none',
      step_up_satisfied: true,
    }
  })
  afterEach(() => vi.restoreAllMocks())
  const code = 'Code from your app, or a recovery code'

  it('takes the code at an IP address, and offers no passkey there', async () => {
    vi.spyOn(window, 'location', 'get').mockReturnValue({
      ...window.location,
      href: 'https://192.0.2.10:8443/app/admin-shell',
    } as Location)
    panel('totp')
    expect(await screen.findByLabelText(code)).toBeInTheDocument()
    expect(screen.queryByRole('button', passkey)).not.toBeInTheDocument()
  })

  it('offers a passkey beside the code at a name, and the way back', async () => {
    const user = userEvent.setup()
    panel('totp')
    expect(await screen.findByLabelText(code)).toBeInTheDocument()
    await user.click(screen.getByRole('button', passkey))
    expect(screen.queryByLabelText(code)).not.toBeInTheDocument()
    expect(screen.getByRole('button', passkey)).toBeInTheDocument()
    await user.click(
      screen.getByRole('button', { name: 'Enter your authenticator code' }),
    )
    expect(await screen.findByLabelText(code)).toBeInTheDocument()
  })

  it('goes straight to the passkey when the refusal names it, under the code policy too', async () => {
    authState.principal = {
      ...authState.principal,
      amr: ['pwd'],
      admin_step_up: 'totp',
      step_up_satisfied: false,
    }
    panel('passkey')
    expect(await screen.findByRole('button', passkey)).toBeInTheDocument()
    expect(screen.queryByLabelText(code)).not.toBeInTheDocument()
  })
})
