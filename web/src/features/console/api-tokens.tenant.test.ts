// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// An API token issued or revoked in one tenant is never issued or revoked in another: asked in A
// and held while the client renews the credential, during which the person switches to B, the
// write is refused, not replayed in B. The token tab itself is part of the
// signed-in shell, which a switch unmounts (app-layout.tenant.test.tsx).
import { describe, expect, it } from 'vitest'
import { TenantMovedError } from '@/lib/auth/asked-in'
import { tenantSession } from '@/test/tenant-session'
import { consoleApi } from './api'

const session = tenantSession()

describe('API tokens across a switch of tenant', () => {
  it('refuses an issue asked in A once the person switched to B', async () => {
    session.switchDuringRenewal('tenant-B')
    await expect(
      consoleApi.issueToken({ name: 'ci', scopes: [] } as never),
    ).rejects.toBeInstanceOf(TenantMovedError)
    expect(session.writes().map((r) => r.tenant)).toEqual(['tenant-A'])
  })

  it('refuses a revocation asked in A once the person switched to B', async () => {
    session.switchDuringRenewal('tenant-B')
    await expect(consoleApi.revokeToken('tok_1')).rejects.toBeInstanceOf(
      TenantMovedError,
    )
    expect(session.writes().map((r) => r.tenant)).toEqual(['tenant-A'])
  })
})
