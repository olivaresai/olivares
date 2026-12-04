// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { lazy } from 'react'
import { ScanFace, ShieldQuestionMark, ShieldCheck } from 'lucide-react'
import { lazyView } from '@/features/lazy-view'
import type { ViewEntry } from '@/features/registry'

const GovernanceView = lazy(() => import('./governance-view'))
const IdentitiesPage = lazy(() => import('./identities-page'))
const AgentRiskPage = lazy(() => import('./agent-risk-page'))

export const VIEWS = [
  {
    order: 180,
    id: 'permissions',
    path: '/permissions',
    navigation: {
      kind: 'feature',
      areaId: 'security-identity',
      sectionId: 'access',
    },
    helpHref: '/reference/modules/vi-governance',
    icon: ShieldCheck,
    permission: 'governance:identity:read',
    changes: [
      { permission: 'governance:approval:write' },
      { permission: 'governance:approval:admin' },
      { permission: 'governance:policy:admin' },
      { permission: 'governance:identity:admin' },
      { permission: 'governance:agent-risk:write' },
      { permission: 'governance:agent-risk:admin' },
    ],
    element: lazyView(GovernanceView),
  },
  // Row 2, one job per page: the identity inventory (People) and agent risk
  // (Security) left the Permissions page; /permissions?tab= sends their old links here.
  {
    order: 181,
    id: 'identities',
    path: '/identities',
    navigation: {
      kind: 'feature',
      areaId: 'security-identity',
      sectionId: 'access',
    },
    helpHref: '/reference/modules/vi-governance',
    icon: ScanFace,
    permission: 'governance:identity:read',
    changes: [{ permission: 'governance:identity:admin' }],
    element: lazyView(IdentitiesPage),
  },
  {
    order: 182,
    id: 'agentRisk',
    path: '/agent-risk',
    navigation: {
      kind: 'feature',
      areaId: 'security-identity',
      sectionId: 'access',
    },
    helpHref: '/reference/modules/vi-governance',
    icon: ShieldQuestionMark,
    permission: 'governance:agent-risk:read',
    changes: [
      { permission: 'governance:agent-risk:write' },
      { permission: 'governance:agent-risk:admin' },
    ],
    element: lazyView(AgentRiskPage),
  },
] satisfies ViewEntry[]
