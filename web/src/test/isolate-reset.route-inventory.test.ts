// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// e2e-visual/routes.ts sits outside src/ and builds its route inventories, when it is imported, from
// src/features/extension-routes.ts, which a test file may mock. The console tests share workers
// (isolate: false), so resetFileModules must drop that module between files: kept, it hands the next
// file in the worker the inventory the mock gave it, and the accessibility coverage guard then counts
// fixture routes as mounted.
import { describe, expect, it, vi } from 'vitest'
import { resetFileModules } from './isolate-reset'

describe('resetFileModules', () => {
  it('drops the e2e-visual route inventory that a mocked extension-routes built', async () => {
    vi.doMock('../features/extension-routes', () => ({
      EXTENSION_ROUTES: [{ path: '/reset-auth-fixture' }],
      ANONYMOUS_EXTENSION_ROUTES: [{ path: '/reset-sign-in-fixture' }],
    }))
    const mocked = await import('../../e2e-visual/routes')
    expect(mocked.PUBLIC_ROUTES).toContain('/reset-sign-in-fixture')
    expect(mocked.AUTH_ROUTES).toContain('/reset-auth-fixture')

    // What setup.ts runs between two files of one worker.
    resetFileModules()

    const fresh = await import('../../e2e-visual/routes')
    expect(fresh).not.toBe(mocked)
    expect(fresh.PUBLIC_ROUTES).not.toContain('/reset-sign-in-fixture')
    expect(fresh.AUTH_ROUTES).not.toContain('/reset-auth-fixture')
  })
})
