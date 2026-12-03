// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A passkey set up after this session signed in meets the extra check for it only once
// the session proves the password: when the engine says so, the ceremony asks for the
// password in place, then offers to authenticate again.
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'

const PASSWORD_ONLY = {
  kind: 'user',
  user_id: 'u-emma',
  aal: 1,
  amr: ['pwd'],
  admin_step_up: 'passkey',
  step_up_satisfied: false,
}
vi.mock('./webauthn', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, isWebAuthnSupported: () => true }
})
const api = vi.hoisted(() => ({
  pivStatus: vi.fn(),
  webauthnAuthOptions: vi.fn(),
}))
const totp = vi.hoisted(() => ({ confirmPassword: vi.fn() }))
vi.mock('./api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return {
    ...real,
    identityApi: { ...(real.identityApi as object), ...api },
    totpApi: { ...(real.totpApi as object), ...totp },
  }
})

import { ApiError } from '@/lib/api/errors'
import { renderWithProviders } from '@/test/intel'
import { AAL, StepUpPanel } from './assurance'

it('asks for the password in place when the passkey needs it, then offers to authenticate again', async () => {
  api.pivStatus.mockResolvedValue({ presented: false })
  api.webauthnAuthOptions.mockRejectedValue(
    new ApiError(403, 'password_confirmation_required', 'confirm'),
  )
  totp.confirmPassword.mockResolvedValue({ ok: true })
  const user = userEvent.setup()
  renderWithProviders(
    <StepUpPanel
      minAal={AAL.HARDWARE}
      currentAal={AAL.PASSWORD}
      action="terminal"
    />,
    { auth: { principal: PASSWORD_ONLY as never } },
  )
  await user.click(
    await screen.findByRole('button', { name: /authenticate with passkey/i }),
  )
  expect(
    await screen.findByText(
      'This passkey was set up after you signed in, so it counts once you confirm your password. Enter it below, then authenticate again.',
    ),
  ).toBeInTheDocument()
  await user.type(screen.getByLabelText('Your password'), 'emma-secret')
  await user.click(screen.getByRole('button', { name: 'Confirm password' }))
  expect(
    await screen.findByText(
      'Password confirmed. Authenticate with your passkey to continue.',
    ),
  ).toBeInTheDocument()
  expect(totp.confirmPassword).toHaveBeenCalledWith({ password: 'emma-secret' })
})
