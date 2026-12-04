// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ACTION RESUMES, AS THE DIALOG SAYS. Real use: an administrator who signed in with a
// password and has an authenticator pressed Add provider; the step-up said «Complete the
// step-up below and the action resumes», offered only «Sign in again», and the provider was
// never added. The code is now taken in the dialog, and the same request is sent again in
// the same session, with what the person typed.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

const authState = vi.hoisted(() => ({
  principal: null as Record<string, unknown> | null,
  logout: vi.fn(),
  activeTenant: 't1',
  can: () => true,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
const totp = vi.hoisted(() => ({
  status: vi.fn(),
  stepUp: vi.fn(),
  confirmPassword: vi.fn(),
}))
vi.mock('@/features/identity/api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, totpApi: { ...(real.totpApi as object), ...totp } }
})
const who = vi.hoisted(() => ({ whoami: vi.fn() }))
vi.mock('@/lib/api/endpoints', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, authApi: { ...(real.authApi as object), ...who } }
})

import { ApiError } from '@/lib/api/errors'
import { queryKeys } from '@/lib/api/query'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { useStepUpStore } from '@/stores/step-up'
import { StepUpHost } from './step-up-host'

const PASSWORD_ONLY = {
  kind: 'user',
  user_id: 'u-emma',
  actor: 'user:u-emma',
  aal: 1,
  amr: ['pwd'],
  admin_step_up: 'totp',
  step_up_satisfied: false,
}

const add = vi.fn()

function AddProvider() {
  const mutation = usePrivilegedMutation<{ name: string }, unknown>({
    stepUpAction: 'providers',
    mutationFn: (vars) => add(vars),
    successMessage: 'Provider added',
  })
  return (
    <button onClick={() => mutation.mutate({ name: 'Larkspur OpenAI' })}>
      Add provider
    </button>
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  authState.principal = { ...PASSWORD_ONLY }
  totp.status.mockResolvedValue({ enrolled: true })
  totp.confirmPassword.mockResolvedValue({ ok: true })
  totp.stepUp.mockImplementation(async () => {
    authState.principal = {
      ...PASSWORD_ONLY,
      amr: ['pwd', 'totp'],
      step_up_satisfied: true,
    }
    return { ok: true }
  })
  who.whoami.mockImplementation(async () => authState.principal)
  add
    .mockRejectedValueOnce(
      new ApiError(403, 'step_up_required', 'step-up required'),
    )
    .mockResolvedValue({ ok: true })
})
afterEach(() => useStepUpStore.getState().clear())

it('sends the refused action again, as typed, once the code is taken in the dialog', async () => {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  qc.setQueryData(queryKeys.whoami, authState.principal)
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={qc}>
      <AddProvider />
      <StepUpHost />
    </QueryClientProvider>,
  )
  await user.click(screen.getByRole('button', { name: 'Add provider' }))
  expect(
    await screen.findByText(
      'Registering or withdrawing a provider credential needs a code from your authenticator app on this server. Enter the code it shows now; the action then goes on.',
    ),
  ).toBeInTheDocument()
  await user.type(screen.getByLabelText('Your password'), 'emma-secret')
  await user.type(
    screen.getByLabelText('Code from your app, or a recovery code'),
    '123456',
  )
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  await waitFor(() => expect(add).toHaveBeenCalledTimes(2))
  expect(add).toHaveBeenLastCalledWith({ name: 'Larkspur OpenAI' })
  expect(authState.logout).not.toHaveBeenCalled()
  await waitFor(() => expect(useStepUpStore.getState().request).toBeNull())
})
