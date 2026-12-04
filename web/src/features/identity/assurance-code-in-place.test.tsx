// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Under the authenticator-code extra check, a person signed in with only a password is
// asked for the code WHERE the act asked, and the act goes on in the same session: the
// panel names the act, takes the code (or a recovery code), and one with no authenticator
// yet sets it up right there. Nobody is sent to sign in again, and nothing a factor
// guards passes without one.
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const authState = vi.hoisted(() => ({
  principal: null as Record<string, unknown> | null,
  logout: vi.fn(),
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))

const totp = vi.hoisted(() => ({
  status: vi.fn(),
  stepUp: vi.fn(),
  confirmPassword: vi.fn(),
  enrol: vi.fn(),
  activate: vi.fn(),
}))
vi.mock('./api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, totpApi: { ...(real.totpApi as object), ...totp } }
})
const who = vi.hoisted(() => ({ whoami: vi.fn() }))
vi.mock('@/lib/api/endpoints', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, authApi: { ...(real.authApi as object), ...who } }
})

import { ApiError } from '@/lib/api/errors'
import { createTestQueryClient } from '@/test/intel'
import { AAL, RequireAssurance } from './assurance'

const PASSWORD_ONLY = {
  kind: 'user',
  user_id: 'u-liam',
  actor: 'user:u-liam',
  aal: 1,
  amr: ['pwd'],
  admin_step_up: 'totp',
  step_up_satisfied: false,
}
const STEPPED_UP = {
  ...PASSWORD_ONLY,
  amr: ['pwd', 'totp'],
  step_up_satisfied: true,
}

function gate() {
  return render(
    <QueryClientProvider client={createTestQueryClient()}>
      <RequireAssurance minAal={AAL.HARDWARE} action="invitePerson">
        <p>The invite form</p>
      </RequireAssurance>
    </QueryClientProvider>,
  )
}

describe('the authenticator-code step-up, where the act asked', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    authState.principal = { ...PASSWORD_ONLY }
    // The engine answers the session as it now is: stepped up once a code was taken.
    who.whoami.mockImplementation(async () => authState.principal)
    const stepped = async () => {
      authState.principal = { ...STEPPED_UP }
      return { ok: true }
    }
    totp.stepUp.mockImplementation(stepped)
    totp.confirmPassword.mockResolvedValue({ ok: true })
    totp.activate.mockImplementation(async () => {
      await stepped()
      return { recovery_codes: ['AAAA-BBBB-CCCC', 'DDDD-EEEE-FFFF'] }
    })
    totp.enrol.mockResolvedValue({
      secret: 'JBSWY3DPEHPK3PXP',
      uri: 'otpauth://totp/x',
      algorithm: 'SHA1',
      digits: 6,
      period: 30,
      qr_png_base64: 'iVBORw0KGgo=',
    })
  })

  it('names the act, takes the code in place and lets the act go on', async () => {
    totp.status.mockResolvedValue({ enrolled: true })
    const user = userEvent.setup()
    gate()
    expect(
      await screen.findByText(
        'Inviting a person needs a code from your authenticator app on this server. Enter the code it shows now; the action then goes on.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText('The invite form')).toBeNull()
    expect(screen.queryByRole('button', { name: /sign in again/i })).toBeNull()
    await user.type(screen.getByLabelText('Your password'), 'liam-secret')
    await user.type(
      screen.getByLabelText('Code from your app, or a recovery code'),
      '123456',
    )
    await user.click(screen.getByRole('button', { name: 'Confirm' }))
    expect(await screen.findByText('The invite form')).toBeInTheDocument()
    expect(totp.confirmPassword).toHaveBeenCalledWith({
      password: 'liam-secret',
    })
    expect(totp.stepUp).toHaveBeenCalledWith({ code: '123456' })
    expect(authState.logout).not.toHaveBeenCalled()
  })

  it('keeps the act closed after a refused code, and says so', async () => {
    totp.status.mockResolvedValue({ enrolled: true })
    totp.stepUp.mockRejectedValueOnce(
      new ApiError(403, 'totp_code_refused', 'the code was not accepted'),
    )
    const user = userEvent.setup()
    gate()
    await user.type(await screen.findByLabelText('Your password'), 'x')
    await user.type(
      screen.getByLabelText('Code from your app, or a recovery code'),
      '000000',
    )
    await user.click(screen.getByRole('button', { name: 'Confirm' }))
    expect(
      await screen.findByText(
        'That code was not accepted. Enter the code your app shows now, or an unused recovery code.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText('The invite form')).toBeNull()
  })

  it('sets up the authenticator in place for a person who has none, then lets the act go on', async () => {
    totp.status.mockResolvedValue({ enrolled: false })
    const user = userEvent.setup()
    gate()
    expect(
      await screen.findByText(
        'Inviting a person needs a code from an authenticator app on this server, and your account has none yet. Set one up here; the action then goes on.',
      ),
    ).toBeInTheDocument()
    // The password first: the setup counts for this session only with it.
    expect(
      screen.queryByRole('button', { name: 'Set up authenticator app' }),
    ).toBeNull()
    await user.type(screen.getByLabelText('Your password'), 'liam-secret')
    await user.click(screen.getByRole('button', { name: 'Confirm password' }))
    await user.click(
      await screen.findByRole('button', { name: 'Set up authenticator app' }),
    )
    expect(await screen.findByText('JBSWY3DPEHPK3PXP')).toBeInTheDocument()
    await user.type(screen.getByLabelText(/code/i), '654321')
    await user.click(screen.getByRole('button', { name: /activate/i }))
    // The recovery codes are shown once, before the act goes on.
    expect(await screen.findByText('AAAA-BBBB-CCCC')).toBeInTheDocument()
    expect(screen.queryByText('The invite form')).toBeNull()
    await user.click(
      screen.getByRole('button', { name: 'I saved them, go on' }),
    )
    await waitFor(() =>
      expect(screen.getByText('The invite form')).toBeInTheDocument(),
    )
    expect(totp.activate).toHaveBeenCalledWith({ code: '654321' })
    expect(authState.logout).not.toHaveBeenCalled()
  })
})
