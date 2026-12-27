// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A test file can end while an import it started is still loading: a React.lazy view its last test
// rendered, which nothing awaits. The console tests share workers (isolate: false), so such an import
// used to go on in the module graph of a later file. What it loaded there before that file's mocks was
// bound to the real modules: a file that mocks lib/auth/context failed every test with "useAuth must be
// used within <AuthProvider>", at random, and passed alone.
import { describe, expect, it, TestRunner, vi } from 'vitest'
import { resetFileModules } from './isolate-reset'

describe('the end of a test file', () => {
  it('waits for an import nobody awaited, so the next file gets its own mocks', async ({
    task,
  }) => {
    // The file that ends: an import in flight, then the afterAll hooks of the setup files.
    const late = import('../../e2e-visual/routes')
    const { afterAll } = TestRunner.getSuiteHooks(task.file)
    for (const hook of afterAll.toReversed()) await hook(task.file)

    // The next file of the worker: setup.ts sweeps, what was in flight lands, its mocks register.
    resetFileModules({ preserveSetup: true })
    await late
    vi.doMock('../features/extension-routes', () => ({
      EXTENSION_ROUTES: [{ path: '/next-file-fixture' }],
      ANONYMOUS_EXTENSION_ROUTES: [],
    }))

    const { AUTH_ROUTES } = await import('../../e2e-visual/routes')
    expect(AUTH_ROUTES).toContain('/next-file-fixture')
  })
})
