// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Money and the word for it show only where Usage opens for the person. Under a lapsed
// license that page opens for the stored limits alone and tells no figure, so no figure and
// no link to it stands anywhere else. A member, who reads no provider account, reads their
// usage without its cost.
import { expect, it, vi } from 'vitest'
import {
  createTestQueryClient,
  mockAuth,
  renderHook,
  withTestLicense,
} from '@/test/intel'
import { QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { AuthContext } from '@/lib/auth/context'
import { isRegistered } from '@/test/edition-tree'

vi.mock('@/features/navigation/authorization', async (importOriginal) => ({
  ...(await importOriginal<
    typeof import('@/features/navigation/authorization')
  >()),
  useViewAccess: () => ({
    state: () => 'allowed',
    navigable: () => true,
    listed: () => true,
  }),
}))

import { useUsagePath } from './session-meter'

function pathAt(
  edition: 'community' | 'engineer',
  can: (permission: string) => boolean = () => true,
) {
  const client = withTestLicense(createTestQueryClient(), edition)
  const auth = mockAuth({ can })
  return renderHook(() => useUsagePath(), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>
        <AuthContext.Provider value={auth}>{children}</AuthContext.Provider>
      </QueryClientProvider>
    ),
  }).result.current
}

// The Usage page is a folder placed above Community: a Community console registers none.
it('leads to Usage only while its edition is held', () => {
  expect(pathAt('engineer')).toBe(isRegistered('usage') ? '/usage' : null)
  expect(pathAt('community')).toBeNull()
})

it('leads nowhere for a person who reads no provider account', () => {
  expect(pathAt('engineer', (p) => p !== 'sessions:account:read')).toBeNull()
})
