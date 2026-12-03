// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A PERSON WITH NO ORGANIZATION IS ASKED NOTHING THAT BELONGS TO ONE. Settings stays open
// to a principal that belongs to no organization (the user menu points there), and a read
// of /v1/m/... is tenant-scoped: the engine resolves it in an organization this person
// has not got. The New sessions rows asked for the tools' readiness and the accounts
// before any organization was active; the enterprise console's tenant gate caught it
// (tenant-gate.test.tsx «still lets /settings through — and that page asks for nothing
// either»). Every read of these rows waits for an active organization.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, renderIntel, waitFor } from '@/test/intel'
import { useTenantStore } from '@/stores/tenant'
import { SessionDefaultsSettings } from './session-defaults-settings'

// A system administrator who belongs to no organization yet holds the reads these rows
// ask for, and only those (`held`): the gate under test is the organization, not a permission.
const auth = vi.hoisted(() => {
  const held = new Set<string>()
  return { tenant: null as string | null, held }
})
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: auth.tenant,
    principal: { user_id: 'u1', aal: 1, superadmin: true, grants: [] },
    isSuperadmin: true,
    can: (permission: string) => auth.held.has(permission),
  }),
}))

let paths: string[] = []

async function settle() {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 150))
  })
}

beforeEach(() => {
  paths = []
  auth.held.clear()
  for (const permission of [
    'sessions:account:read',
    'sessions:profile:read',
    'sessions:workspace:read',
  ])
    auth.held.add(permission)
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
    paths.push(String(input).split('?')[0])
    return new Response(
      JSON.stringify({ items: [], has_more: false, tools: [] }),
    )
  })
})
afterEach(() => {
  vi.restoreAllMocks()
  useTenantStore.setState({ activeTenant: null })
})

describe('the New sessions defaults in Settings', () => {
  it('ask for nothing at all of someone who holds none of the permissions, in an organization', async () => {
    auth.held.clear()
    auth.tenant = 'tenant-a'
    useTenantStore.setState({ activeTenant: 'tenant-a' })
    renderIntel(<SessionDefaultsSettings />)
    await settle()
    expect(
      paths.filter((path) => path.startsWith('/v1/m/sessions/accounts')),
    ).toEqual([])
    expect(
      paths.filter((path) => path.startsWith('/v1/m/sessions/workspaces')),
    ).toEqual([])
  })

  it('ask for nothing tenant-scoped while no organization is active', async () => {
    auth.tenant = null
    useTenantStore.setState({ activeTenant: null })
    renderIntel(<SessionDefaultsSettings />)
    await settle()
    expect(paths.filter((path) => path.startsWith('/v1/m/'))).toEqual([])
  })

  it('read the tools and the accounts once an organization is active', async () => {
    auth.tenant = 'tenant-a'
    useTenantStore.setState({ activeTenant: 'tenant-a' })
    renderIntel(<SessionDefaultsSettings />)
    await waitFor(() =>
      expect(paths).toContain('/v1/m/sessions/provider-profiles/readiness'),
    )
  })
})
