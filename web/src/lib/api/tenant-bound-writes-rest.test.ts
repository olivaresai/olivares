// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Writes that bind the tenant but have no console caller yet: each one sends
// the tenant it is handed, not the one the client would read when the request
// starts. The client's fallback points at B; every request must say A.
// The paid features' writes are proved in their own folders
// (features/{evals,finops,reporting}/tenant-bound-writes.test.ts), which the
// export withholds with them.
import { describe, expect, it } from 'vitest'
import {
  expectEachSendsTenantA,
  expectOnlyTenantA,
  recordTenantWrites,
  tenantA,
} from '@/test/tenant-writes'
import { agentsApi } from './endpoints'

const sent = recordTenantWrites()

describe('writes with no console caller send their captured tenant', () => {
  it('agents: create and update', async () => {
    await expectEachSendsTenantA(sent, [
      () => agentsApi.create({} as never, tenantA),
      () => agentsApi.update('a-1', {} as never, tenantA),
    ])
    expectOnlyTenantA(sent, 2)
  })
})

describe('destructive writes without a console caller', () => {
  it('agents remove deletes in the captured tenant', async () => {
    await expectEachSendsTenantA(sent, [() => agentsApi.remove('a-1', tenantA)])
    expect(sent).toEqual([
      {
        method: 'DELETE',
        url: expect.stringContaining('/v1/agents/a-1'),
        tenant: 'tenant-A',
      },
    ])
  })
})
