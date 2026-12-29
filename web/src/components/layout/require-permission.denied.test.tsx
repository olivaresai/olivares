// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A DEEP LINK TO A PAGE THE ENGINE REFUSES ( V5, V3). The navigation never shows
// this door; a person who follows a link to it reads which page, their role, and who grants
// access: whoever holds membership:write with a role that covers theirs (an owner or an
// administrator; an owner alone for an administrator). The Community console identifies the grantor.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, screen } from '@/test/intel'

vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => ({
    isSuccess: true,
    data: { edition: 'community', licensed_edition: 'community' },
  }),
}))

vi.mock('@tanstack/react-router', () => ({
  useRouterState: ({
    select,
  }: {
    select: (s: { location: { searchStr: string } }) => unknown
  }) => select({ location: { searchStr: '' } }),
}))
const held = vi.hoisted(() => ({ role: 'editor' as string | null }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    activeRole: held.role,
    isSuperadmin: false,
    principal: { kind: 'user', user_id: 'viewer' },
    can: (permission: string) => permission === 'consoleviews:view:read',
  }),
}))
vi.mock('@/features/navigation/authorization', () => ({
  useRouteAccess: () => ({ kind: 'forbidden', observed: undefined }),
}))
vi.mock('@/features/navigation/permitted-visit', () => ({
  PermittedVisit: () => null,
}))

import { FEATURE_VIEWS } from '@/features/registry'
import { RequirePermission } from './require-permission'

const view = (id: string) => FEATURE_VIEWS.find((v) => v.id === id)!

afterEach(() => {
  held.role = 'editor'
})

describe('no permission on a deep link', () => {
  it('names the role and who grants it, in the Community console', () => {
    renderIntel(
      <RequirePermission view={view('providers')}>
        <p>The screen</p>
      </RequirePermission>,
    )
    const state = screen.getByRole('status')
    expect(state).toHaveTextContent('Providers is not in your role')
    expect(state).toHaveTextContent(
      'Your current role is Developer. Your access does not allow you to open Providers. An owner or administrator of this organization can grant it.',
    )
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.queryByRole('link')).toBeNull()
    expect(screen.queryByText('The screen')).toBeNull()
  })

  it('stands off the edges where the page brings its own padding, and only there', () => {
    const padded = (id: string) => {
      const { unmount } = renderIntel(
        <RequirePermission view={view(id)}>
          <p>The screen</p>
        </RequirePermission>,
      )
      const around = screen.getByRole('status').closest('.p-4')
      unmount()
      return around !== null
    }
    // Sessions divides the viewport into panes (page-frames.tsx, the work frame).
    expect(padded('agentops')).toBe(true)
    expect(padded('providers')).toBe(false)
  })

  it('does not diagnose a role mismatch when an owner is refused, and names another owner', () => {
    held.role = 'owner'
    renderIntel(
      <RequirePermission view={view('providers')}>
        <p>The screen</p>
      </RequirePermission>,
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      'Your current role is Owner. Your access does not allow you to open Providers. Another owner of this organization can review your access.',
    )
    expect(screen.queryByText(/does not include/)).toBeNull()
    expect(screen.queryByText(/administrator of this/)).toBeNull()
  })

  // An administrator cannot grant a role above their own (core/auth RoleCovers): only an
  // owner can widen an administrator's access.
  it('an administrator is sent to an owner, not to another administrator', () => {
    held.role = 'admin'
    renderIntel(
      <RequirePermission view={view('providers')}>
        <p>The screen</p>
      </RequirePermission>,
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      'Your current role is Admin. Your access does not allow you to open Providers. An owner of this organization can grant it.',
    )
    expect(screen.queryByText(/administrator of this/)).toBeNull()
  })

  it.each([
    ['viewer', 'Viewer'],
    ['member', 'Member'],
  ])('a %s is sent to an owner or administrator', (role, label) => {
    held.role = role
    renderIntel(
      <RequirePermission view={view('providers')}>
        <p>The screen</p>
      </RequirePermission>,
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      `Your current role is ${label}. Your access does not allow you to open Providers. An owner or administrator of this organization can grant it.`,
    )
  })

  // The capture of the row is the security area's own page: the kill switch, which every
  // edition holds (ci/edition-paths.tsv: web/src/features/killswitch/ is community).
  it('the kill switch reached by a deep link names the page, the role and the grantor', () => {
    renderIntel(
      <RequirePermission view={view('killswitch')}>
        <p>The screen</p>
      </RequirePermission>,
    )
    const state = screen.getByRole('status')
    expect(state).toHaveTextContent('Kill switch is not in your role')
    expect(state).toHaveTextContent(
      'Your current role is Developer. Your access does not allow you to open Kill switch. An owner or administrator of this organization can grant it.',
    )
    expect(screen.queryByText('The screen')).toBeNull()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('a person with no role here is told who can give one', () => {
    held.role = null
    renderIntel(
      <RequirePermission view={view('providers')}>
        <p>The screen</p>
      </RequirePermission>,
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      'You have no role in this organization. Ask an owner or administrator of this organization to grant access to Providers.',
    )
    expect(screen.queryByRole('button')).toBeNull()
  })
})
