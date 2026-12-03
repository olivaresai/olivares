// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A MEMBER WHO TYPES THE ADDRESS OF AN ADMINISTRATION PAGE IS REFUSED (the member-role work,
// and the row it added). member-places.test.tsx shows the member is offered no such page; an absent link
// proves nothing, so here every registered page the member is not offered is opened by its
// URL through the route gate RequirePermission applies (useRouteAccess), with the engine's
// own member role as whoami reports it. A page that asks the engine (a capability view) gets
// the engine's refusal: cmd/olivares member_refused_noenterprise_test.go pins that the engine
// refuses the member every route whose permission the role lacks.
import { renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Whoami } from '@/lib/api/types'
import { FEATURE_VIEWS } from '@/features/registry'
import { useWorkspaceStore } from '@/stores/workspace'

const member = vi.hoisted(() => ({
  whoami: {
    kind: 'user',
    user_id: 'ana',
    display_name: 'Ana',
    actor: 'user:ana',
    superadmin: false,
    // The engine's member role, core/auth/permission.go memberModulePerms.
    grants: [
      {
        tenant: 't1',
        role: 'member',
        permissions: [
          'sessions:workspace:read',
          'sessions:workspace:write',
          'sessions:run:read',
          'sessions:run:write',
          'sessions:stop:write',
          'sessions:output:read',
          'sessions:live:read',
          'sessions:profile:read',
          'governance:session-secret:read',
          'consoleviews:view:read',
        ],
      },
    ],
  } as Whoami,
  asked: [] as string[],
}))

vi.mock('@/lib/auth/context', async () => {
  const { can } = await import('@/lib/auth/rbac')
  return {
    useAuth: () => ({
      can: (p: string) => can(p, { principal: member.whoami, tenant: 't1' }),
      principal: member.whoami,
      activeTenant: 't1',
      confinedWorkspace: null,
    }),
  }
})

// What the engine answers a member's capability question: its route refuses them.
vi.mock('@/lib/auth/capabilities', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return {
    ...real,
    useCapability: (q: { kind: string; operation: string } | null) => {
      if (!q) return { access: 'unknown', permit: null, question: null }
      member.asked.push(q.operation)
      return { access: 'denied', permit: null, question: q }
    },
  }
})

import { can } from '@/lib/auth/rbac'
import { useRouteAccess } from './authorization'
import { isAuthorized, permissionGate, viewById } from './model'
import { PLACES, placePages, sidebarPlaces } from './places'

const gate = permissionGate((p) =>
  can(p, { principal: member.whoami, tenant: 't1' }),
)

/** The places of the member's sidebar. */
const listed = new Set(sidebarPlaces(gate).map((p) => p.id))

/**
 * Every page the member is offered: the pages of every place and of Settings, and the page
 * a place of theirs opens on when it has no row of pages (Overview, at /now).
 */
const offered = new Set<string>([
  ...[...PLACES.map((p) => p.id), 'settings' as const].flatMap((id) =>
    placePages(id, gate).map((p) => p.id),
  ),
  ...PLACES.filter((p) => listed.has(p.id)).flatMap((p) =>
    p.views.filter((id) => viewById(id)?.navigation.kind === 'root'),
  ),
])
// A door into a page the member is offered opens that same screen, which is why the list
// leaves the door out (model.ts isListed): it is theirs, never an administration page.
for (const v of FEATURE_VIEWS)
  if (v.doorTo && offered.has(v.doorTo) && isAuthorized(v, gate))
    offered.add(v.id)

const others = FEATURE_VIEWS.filter((v) => !offered.has(v.id))

describe('a member who opens a page by its address', () => {
  beforeEach(() => {
    member.asked = []
    // A folder is selected, so a page that asks the engine has its question to ask.
    useWorkspaceStore.setState({
      activeWorkspace: '0192f2c0-aaaa-7000-8000-000000000001',
    })
  })

  it('is offered only their own pages', () => {
    expect([...offered]).toEqual(
      expect.arrayContaining(['home', 'workspaceDashboard', 'sessions']),
    )
    expect(others.length).toBeGreaterThan(20)
  })

  it.each(others.map((v) => [v.id, v.path, v] as const))(
    'is refused %s at %s',
    (_id, _path, view) => {
      // Every page a member is not offered declares what opens it: none is open to anyone.
      expect(view.permission ?? view.capability).toBeTruthy()
      const { result } = renderHook(() => useRouteAccess(view, ''))
      expect(result.current.kind).not.toBe('permitted')
      if (view.capability) expect(member.asked.length).toBeGreaterThan(0)
    },
  )
})
