// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A first passkey signs in on its own, so a session that has used no second factor
// registers it only with the password proven: the console sends the password the person
// just typed before it asks for the registration options, and asks for it exactly where
// the engine will.
import { describe, expect, it, vi } from 'vitest'

const calls = vi.hoisted(() => [] as string[])
vi.mock('./api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return {
    ...real,
    totpApi: {
      ...(real.totpApi as object),
      confirmPassword: vi.fn(async () => {
        calls.push('confirm')
        return { ok: true }
      }),
    },
    identityApi: {
      ...(real.identityApi as object),
      webauthnRegisterOptions: vi.fn(async () => {
        calls.push('options')
        throw new Error('stop after the options')
      }),
    },
  }
})

import { enrollPasskey, passkeyNeedsPassword } from './enroll-passkey'

const attempt = {
  signal: new AbortController().signal,
  sessionEffects: 'none' as const,
  dispatchGuard: () => {},
  current: () => true,
  retire: () => {},
}

describe('a first passkey and the password', () => {
  it('confirms the typed password before asking for the registration options', async () => {
    calls.length = 0
    await expect(
      enrollPasskey('Laptop', attempt, 'emma-secret'),
    ).rejects.toThrow()
    expect(calls).toEqual(['confirm', 'options'])
  })

  it('asks for the password only of a session that used no second factor', () => {
    expect(passkeyNeedsPassword(['pwd'])).toBe(true)
    expect(passkeyNeedsPassword(['sso'])).toBe(true)
    expect(passkeyNeedsPassword(['pwd', 'totp'])).toBe(false)
    expect(passkeyNeedsPassword(['pwd', 'webauthn'])).toBe(false)
    expect(passkeyNeedsPassword(['piv'])).toBe(false)
    expect(passkeyNeedsPassword(['sso', 'mfa'])).toBe(false)
  })
})
