// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { ApiError } from '@/lib/api/errors'
import type { StepUpAttempt } from '@/stores/step-up'
import { identityApi, isContractPending, totpApi } from './api'
import { decodeCreationOptions, encodeAttestation } from './webauthn'

export class RegistrationOutcomeUnknown extends Error {}

/** Whether this session registers a passkey only with the password proven: it has used
 * no second factor itself (the engine's rule, core/auth/password_confirm.go). */
export function passkeyNeedsPassword(
  amr: readonly string[] | undefined,
): boolean {
  const m = amr ?? []
  return !(
    m.includes('totp') ||
    m.includes('webauthn') ||
    m.includes('piv') ||
    (m.includes('sso') && m.includes('mfa'))
  )
}
export function canEnrollPasskey(): boolean {
  return (
    typeof window.PublicKeyCredential === 'function' &&
    typeof navigator.credentials?.create === 'function'
  )
}

/** Mechanism shared with additional-key registration. The server decides whether
 * this is a first credential or requires AAL3. Success never authenticates.
 * An unknown finish result must not resend the attestation or begin automatically.
 * A first passkey, which signs in on its own, is registered only with the password
 * proven in this session: `password` is the one the person just typed, confirmed first
 * (POST /v1/auth/confirm-password).
 */
export async function enrollPasskey(
  name: string,
  attempt: StepUpAttempt,
  password?: string,
): Promise<void> {
  attempt.dispatchGuard()
  if (password) {
    await totpApi.confirmPassword({ password })
    attempt.dispatchGuard()
  }
  const options = await identityApi.webauthnRegisterOptions(attempt)
  attempt.dispatchGuard()
  const credential = (await navigator.credentials.create({
    publicKey: decodeCreationOptions(options.publicKey),
    signal: attempt.signal,
  })) as PublicKeyCredential | null
  attempt.dispatchGuard()
  if (!credential)
    throw new DOMException('Registration dismissed', 'NotAllowedError')
  const attestation = encodeAttestation(credential)
  try {
    const result = await identityApi.webauthnRegister(
      attestation,
      name.trim(),
      attempt,
    )
    attempt.dispatchGuard()
    if (result?.ok !== true) throw new RegistrationOutcomeUnknown()
  } catch (err) {
    attempt.dispatchGuard()
    // A definite client/verification refusal is recoverable with a new challenge.
    // Server/network/empty finish responses cannot establish non-persistence.
    if (
      isContractPending(err) ||
      (err instanceof ApiError && err.status >= 400 && err.status < 500)
    )
      throw err
    throw new RegistrationOutcomeUnknown()
  }
}
