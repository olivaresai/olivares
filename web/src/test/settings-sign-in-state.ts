// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { vi } from 'vitest'

// The state the sign-in settings fixture (settings-sign-in.tsx) mocks the page's sources with.
// It is a module of its own, read by each vi.mock factory through an import, because Vitest
// refuses to export a vi.hoisted value from the fixture that declares the mocks.

export const oneKey = {
  items: [
    {
      id: 'key-one',
      name: 'My laptop',
      created_at: '2026-10-01T00:00:00Z',
    },
  ],
}

export const state = {
  admin: true,
  build: 'community',
  tier: 'community' as string | undefined,
  status: 'none' as string | undefined,
  success: true,
  satisfied: true,
  amr: ['pwd'] as string[],
  providers: [] as Array<{ label: string; start_url: string }>,
  // An organization admin who is not a system admin, when a case says so (undefined: as admin).
  tenantAdmin: undefined as boolean | undefined,
  // An organization admin placed in a department, when a case says so: the engine leaves the
  // reads of the whole organization, its API keys among them, out of what they hold.
  department: false,
  // A Business licence that reads single sign-on, when a case says so (undefined: the server
  // facts above decide, through the real licence hook).
  business: undefined as boolean | undefined,
}

// The stored sign-in policy a Business build reads (its shape is the licensed client's, so the
// Business suite that wires this read names it; the Community cases only count that it is not read).
export const readPolicy = vi.fn<() => Promise<unknown>>()
