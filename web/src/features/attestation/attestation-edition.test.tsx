// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// SUPPLY CHAIN ON A COMMUNITY BUILD. The proof of origin of the running binary is in every
// edition and part of the floor (an internal design note (not shipped) V9). Its namespace is the observability
// module's, which the module spec places at Engineer, and the engine keeps this one read open
// below it (core/api openRoutes); a Community administrator may also turn the namespace on
// (core/api moduleAboveEdition). So the page never says the edition line: while the namespace
// runs it is the page, and while it is off it is the page that turns it on.
import { cleanup, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { DEFAULT_AUTH, renderIntel } from '@/test/intel'

vi.mock('@/lib/hooks/use-server-info', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/hooks/use-server-info')>()),
  useServerInfo: () => ({ isSuccess: true, data: { edition: 'community' } }),
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    ...DEFAULT_AUTH,
    principal: { kind: 'user', user_id: 'u-1', superadmin: true, grants: [] },
    isSuperadmin: true,
    confinedWorkspace: null,
  }),
}))
vi.mock('@/lib/auth/capabilities', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/auth/capabilities')>()),
  useCapability: () => ({ access: 'unknown', permit: null, question: null }),
}))
vi.mock('@/features/navigation/authorization', async (importOriginal) => ({
  ...(await importOriginal<
    typeof import('@/features/navigation/authorization')
  >()),
  useRouteAccess: () => ({ kind: 'permitted', observed: null }),
}))
vi.mock('@/features/navigation/permitted-visit', () => ({
  PermittedVisit: () => null,
}))
vi.mock('@tanstack/react-router', () => ({
  useRouterState: ({ select }: { select: (s: unknown) => unknown }) =>
    select({ location: { pathname: '/attestation', searchStr: '' } }),
  useRouter: () => undefined,
}))

import { RequirePermission } from '@/components/layout/require-permission'
import { FEATURE_VIEWS } from '@/features/registry'
import { useModulesStore } from '@/stores/modules'

const attestation = () => FEATURE_VIEWS.find((v) => v.id === 'attestation')!

function page() {
  return renderIntel(
    <RequirePermission view={attestation()}>
      <p>The screen</p>
    </RequirePermission>,
  )
}

afterEach(() => {
  cleanup()
  useModulesStore.getState().setOff([])
})

describe('Supply chain on a Community build', () => {
  it('is the page while its namespace runs, without the edition line', () => {
    page()
    expect(screen.getByText('The screen')).toBeInTheDocument()
    expect(screen.queryByText(/is part of Olivares AI/)).toBeNull()
  })

  it('offers to turn its namespace on while it is off, never the edition line', () => {
    useModulesStore.getState().setOff(['observability'])
    const { container } = page()
    expect(screen.queryByText(/is part of Olivares AI/)).toBeNull()
    expect(screen.queryByText('The screen')).toBeNull()
    expect(
      container.querySelector('[data-slot="module-not-enabled"]'),
    ).not.toBeNull()
  })
})
