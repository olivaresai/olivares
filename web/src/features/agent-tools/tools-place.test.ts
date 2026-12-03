// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE TOOLS PLACE. Which sign-in or key a session runs as was one idea on seven
// screens. The account, profile and binding addresses are retired doors into AI tools: each
// keeps its url and its own read tier, and lands on that one room (area A2, row 2.2), never
// a second copy of it. The API key page is the Providers page beside it: one page per
// concept, never one screen under two names.
import type { ReactElement } from 'react'
import { describe, expect, it } from 'vitest'
import { FEATURE_VIEWS, type FeatureView } from '@/features/registry'

const viewAt = (path: string): FeatureView => {
  const view = FEATURE_VIEWS.find((v) => v.path === path)
  if (!view) throw new Error(`no view at ${path}`)
  return view
}

/** The component a view's route mounts, under its Suspense boundary. */
const room = (view: FeatureView) =>
  (view.element() as ReactElement<{ children: ReactElement }>).props.children
    .type

describe('the Tools place', () => {
  const tools = viewAt('/agent-tools')

  it('opens for every principal who reads the tool accounts, not only a deployment administrator', () => {
    expect(tools.permission).toBe('sessions:account:read')
  })

  it('/providers is the Providers page beside AI tools, under its own read tier', () => {
    const tab = viewAt('/providers')
    expect(tab.permission).toBe('sessions:provider:read')
    // A tab beside AI tools, not a door: navigation lists it with the room open.
    expect(tab.doorTo).toBeUndefined()
    // Its own page: the keys, not the tools and profiles under a second name.
    expect(room(tab)).not.toBe(room(tools))
  })

  it.each([
    ['/provider-accounts', 'sessions:account:read'],
    ['/provider-profiles', 'sessions:profile:write'],
    ['/provider-bindings', 'sessions:profile-binding:read'],
  ])('%s keeps its own tier and redirects to Tools', (path, permission) => {
    const door = viewAt(path)
    expect(door.permission).toBe(permission)
    expect(door.doorTo).toBe('agent-tools')
    expect(door.redirectTo).toEqual({ to: '/agent-tools' })
    // It mounts no copy of the room.
    expect(door.element).not.toBe(tools.element)
    expect(door.element()).toBeNull()
  })
})
