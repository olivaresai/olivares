// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Navigation loads inside the registry's own load. The registry gathers every views.tsx
// (import.meta.glob, eager), a view's preload imports its page, and the sessions page
// reaches navigation through sessions-workspace-view.tsx → navigation/authorization.ts →
// navigation/model.ts. Loaded that way, navigation reads nothing of the registry until it
// is used. A read while it loaded met a registry not yet built (FEATURE_VIEWS undefined),
// and settings/sections.test.ts failed to import in the full Vitest run.
import { afterEach, describe, expect, it, vi } from 'vitest'

afterEach(() => {
  vi.doUnmock('@/features/registry')
  vi.resetModules()
})

describe('navigation, loaded before the registry is built', () => {
  it('reads nothing of the registry while it loads, on the sessions page path', async () => {
    vi.resetModules()
    // The registry as a module still loading sees it: no binding is initialized yet.
    // Vitest throws on a read of any name this mock does not export.
    vi.doMock('@/features/registry', () => ({}))
    await expect(import('@/features/navigation/model')).resolves.toBeDefined()
    await expect(
      import('@/features/navigation/authorization'),
    ).resolves.toBeDefined()
    await expect(
      import('@/features/sessions/sessions-workspace-view'),
    ).resolves.toBeDefined()
  })

  it('lists the registry views once the registry is built', async () => {
    const { navViews, navViewById } =
      await import('@/features/navigation/model')
    const { FEATURE_VIEWS } = await import('@/features/registry')
    expect(navViews().length).toBeGreaterThanOrEqual(FEATURE_VIEWS.length)
    expect(navViewById('sessions')?.path).toBe('/sessions')
  })
})
