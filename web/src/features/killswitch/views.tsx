// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { lazy } from 'react'
import { OctagonAlert } from 'lucide-react'
import { lazyView } from '@/features/lazy-view'
import type { ViewEntry } from '@/features/registry'

// Estate kill switch console (one-click emergency stop, dual-control
// re-enable, forced post-review, evidence pack; the guardian rules where a licensed
// build adds them).
const KillswitchView = lazy(() => import('./killswitch-view'))

export const VIEWS = [
  {
    order: 270,
    id: 'killswitch',
    path: '/killswitch',
    navigation: {
      kind: 'feature',
      areaId: 'security-identity',
      sectionId: 'defense',
    },
    helpHref: '/how-to/cookbook/kill-switch-drill',
    icon: OctagonAlert,
    // The page that engages and releases stops is the administrator's. The stop's state
    // stays readable on governance:killswitch:read: the status line and a session's
    // governance panel say why sessions stopped.
    permission: 'governance:killswitch:admin',
    // ⌘K "Stop all agents" (console remake 26.10, CONCEPT-IA command menu): opens the
    // stop-all confirmation; engaging stays that confirmation's own button.
    commandActions: [
      { id: 'engage', permission: 'governance:killswitch:admin' },
    ],
    element: lazyView(KillswitchView),
  },
] satisfies ViewEntry[]
