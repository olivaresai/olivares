// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ADMINISTRATION IS OFFERED TO WHOEVER CAN OPEN SOMETHING THERE. An edition that asks the
// engine about one department (PANEL_EXTENSIONS.consoleAccess) has no question while the
// person has chosen none, and the page is then a choice of department. A member or a viewer
// who administers no department was let through to that choice: an empty page, with «People»
// in their menu leading to it.
import { QueryClientProvider } from '@tanstack/react-query'
import { renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AuthContext } from '@/lib/auth/context'
import { useWorkspaceStore } from '@/stores/workspace'
import {
  createTestQueryClient,
  mockAuth,
  testUserPrincipal,
} from '@/test/intel'

vi.mock('@/features/extensions', async (orig) => {
  const real = (await orig()) as { PANEL_EXTENSIONS: object }
  const ask = (workspace: string | null) =>
    workspace
      ? {
          kind: 'surface',
          operation: 'POST /v1/agents',
          workspaceId: workspace,
        }
      : null
  return {
    ...real,
    PANEL_EXTENSIONS: {
      ...real.PANEL_EXTENSIONS,
      consoleAccess: { capability: { surface: ask, deepLink: ask } },
    },
  }
})

// The engine's answer about the department that is asked: this person administers it.
vi.mock('@/lib/auth/capabilities', async (orig) => ({
  ...((await orig()) as object),
  useCapability: (q: object | null) => ({
    access: q ? 'reachable' : 'unknown',
    permit: null,
    question: q,
  }),
}))

import { FEATURE_VIEWS } from '@/features/registry'
import { useRouteAccess, useViewAccess } from './authorization'

const view = FEATURE_VIEWS.find((v) => v.id === 'console')!

/** What the console offers a person who has this role and these permissions. */
function door(role: string, permissions: string[]) {
  const client = createTestQueryClient()
  const auth = mockAuth({
    principal: {
      ...testUserPrincipal('ana', 1),
      grants: [{ tenant: 't1', role, permissions }],
    },
    activeTenant: 't1',
    activeRole: role,
    can: (permission) => permissions.includes(permission),
  })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <AuthContext.Provider value={auth}>{children}</AuthContext.Provider>
    </QueryClientProvider>
  )
  const { result } = renderHook(
    () => ({ access: useViewAccess(), route: useRouteAccess(view, '') }),
    { wrapper },
  )
  return {
    offered: result.current.access.navigable(view),
    route: result.current.route.kind,
  }
}

describe('Administration for a person who has chosen no department', () => {
  beforeEach(() => useWorkspaceStore.setState({ activeWorkspace: null }))

  it.each([
    ['member', ['sessions:run:write']],
    ['viewer', ['agent:read', 'tenant:read']],
  ])('is not offered to a %s and refuses its address', (role, permissions) => {
    expect(view.capability).toBeDefined()
    expect(door(role, permissions)).toEqual({
      offered: false,
      route: 'forbidden',
    })
  })

  it.each([
    ['an editor', 'editor', ['agent:read', 'agent:write']],
    [
      'a viewer who administers a department',
      'viewer',
      ['agent:read', 'governance:rbac:admin'],
    ],
    ['an administrator', 'admin', ['tenant:admin', 'agent:write']],
  ])('is offered to %s', (_who, role, permissions) => {
    expect(door(role, permissions)).toEqual({
      offered: true,
      route: 'permitted',
    })
  })

  it('is what the engine says once a department is chosen', () => {
    useWorkspaceStore.setState({
      activeWorkspace: '0192f2c0-aaaa-7000-8000-000000000001',
    })
    expect(door('viewer', ['agent:read'])).toEqual({
      offered: true,
      route: 'permitted',
    })
  })
})
