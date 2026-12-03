// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { ContactRound, IdCard, Link2 } from 'lucide-react'
import { retiredPage } from '@/features/retired-page'
import type { ViewEntry } from '@/features/registry'

// The profile, binding and account addresses are retired doors into Tools (area A2, row 2.2:
// one page per concept, old routes redirect): an account and its profile are one reference,
// and its settings and bindings are in its detail there. Each keeps its url, its OWN read
// tier and its place (the route census, the navigation and the module spec name them), and a
// visit lands on AI tools with its query and anchor (FeatureView.redirectTo); none mounts a
// second copy of the room.
export const VIEWS = [
  {
    order: 340,
    // The profile managing tier's door. A profile is read in its account's detail on
    // Tools; a person who manages profiles without account read gets the profile list
    // there on its own. Reading profiles alone is the member's set (core/auth
    // permission.go): they launch with them in New session and have no Tools (J6,
    // EDITIONS.md I10), so the door asks for the tier that changes one.
    id: 'providerProfiles',
    path: '/provider-profiles',
    navigation: {
      kind: 'feature',
      areaId: 'ai',
      sectionId: 'environments',
    },
    helpHref: '/reference/modules/ii-sessions',
    icon: IdCard,
    permission: 'sessions:profile:write',
    changes: [{ permission: 'sessions:profile:admin' }],
    doorTo: 'agent-tools',
    // The same room, so the same column.
    column: 'doc',
    redirectTo: { to: '/agent-tools' },
    element: retiredPage,
  },
  {
    order: 350,
    // The binding tier's door, independent of the profile tiers. An account's bindings
    // are in its detail on Tools; a reader without profile read gets the bindings table
    // there on its own. Bind and revoke gate on their own write/admin tiers.
    id: 'providerBindings',
    path: '/provider-bindings',
    navigation: {
      kind: 'feature',
      areaId: 'ai',
      sectionId: 'environments',
    },
    helpHref: '/reference/modules/ii-sessions',
    icon: Link2,
    permission: 'sessions:profile-binding:read',
    changes: [
      { permission: 'sessions:profile-binding:write' },
      { permission: 'sessions:profile-binding:admin' },
    ],
    doorTo: 'agent-tools',
    // The same room, so the same column.
    column: 'doc',
    redirectTo: { to: '/agent-tools' },
    element: retiredPage,
  },
  {
    order: 360,
    // The account tier's door. Creating or adopting an account still needs account
    // write, and choosing from profiles needs profile read inside it.
    id: 'providerAccounts',
    path: '/provider-accounts',
    navigation: {
      kind: 'feature',
      areaId: 'ai',
      sectionId: 'environments',
    },
    helpHref: '/reference/modules/ii-sessions',
    icon: ContactRound,
    permission: 'sessions:account:read',
    changes: [{ permission: 'sessions:account:write' }],
    doorTo: 'agent-tools',
    // The same room, so the same column.
    column: 'doc',
    redirectTo: { to: '/agent-tools' },
    element: retiredPage,
  },
] satisfies ViewEntry[]
