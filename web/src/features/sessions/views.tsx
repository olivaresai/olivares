// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { lazy } from 'react'
import { Activity, Terminal } from 'lucide-react'
import { lazyView } from '@/features/lazy-view'
import { retiredPage } from '@/features/retired-page'
import type { ViewEntry } from '@/features/registry'

//ONE destination for sessions, whichever way they reached the plane: `/sessions`.
// `/agentops` (operate) was a second door into the same room under its own permission; area
// A2 row 2.2 (one page per concept, old routes redirect) retires it: its address, permission
// and place stay published, and a visit lands on `/sessions` (FeatureView.redirectTo). The
// Sessions page of every built-in role is open to whoever may read runs (sessions:live:read
// and sessions:run:read travel together); a custom role holding only the run tier lands on
// that page's own refusal.
const loadSessionsView = () =>
  import('./session-race-route').then((m) => ({
    default: m.RaceAwareSessionsView,
  }))
const SessionsWorkspaceView = lazy(loadSessionsView)

export const VIEWS = [
  {
    order: 50,
    //the one sessions room, under the live-read permission the observed half needs.
    id: 'sessions',
    path: '/sessions',
    navigation: { kind: 'feature', areaId: 'ai', sectionId: 'sessions' },
    helpHref: '/reference/modules/ii-sessions',
    icon: Activity,
    permission: 'sessions:live:read',
    changes: [
      { permission: 'sessions:run:write' },
      { permission: 'sessions:run:admin' },
      { permission: 'sessions:workspace:write' },
    ],
    element: lazyView(SessionsWorkspaceView),
    preload: loadSessionsView,
  },
  {
    order: 300,
    //Claude Code operate portal (FASE V) unified, retired by area A2 row 2.2: its
    // address, its base run-read permission and its place stay published, and a visit lands
    // on `/sessions`, where launch, stop and cleanup gate on sessions:run:write/admin.
    id: 'agentops',
    path: '/agentops',
    doorTo: 'sessions',
    // Retired (area A2, row 2.2): Sessions under a second name. A visit lands on /sessions.
    redirectTo: { to: '/sessions' },
    // The door into the same screen, for a principal who may read only runs.
    navigation: { kind: 'feature', areaId: 'ai', sectionId: 'sessions' },
    helpHref: '/how-to/run-claude-code-with-olivares',
    icon: Terminal,
    permission: 'sessions:run:read',
    changes: [
      { permission: 'sessions:run:write' },
      { permission: 'sessions:run:admin' },
      { permission: 'sessions:workspace:write' },
    ],
    element: retiredPage,
  },
] satisfies ViewEntry[]
