// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A tenant's own secret list is cached under its tenant: two tenants never share the entry, so
// a switch cannot serve one tenant's secret names under the other's header. The deployment-wide
// store keeps its tenant-free key (its route is a superadmin surface).
import { describe, expect, it } from 'vitest'
import { consoleKeys } from './api'

describe('consoleKeys for secrets', () => {
  it('keys a tenant secret list by its tenant', () => {
    expect(consoleKeys.tenantSecrets('t1')).not.toEqual(
      consoleKeys.tenantSecrets('t2'),
    )
    expect(consoleKeys.tenantSecrets('t1')).toContain('t1')
  })

  it('keeps the shape the callers and their invalidations use', () => {
    expect(consoleKeys.tenantSecrets('t1')).toEqual([
      'console',
      'secrets',
      'tenant',
      't1',
    ])
    expect(consoleKeys.secrets()).toEqual(['console', 'secrets'])
  })
})
