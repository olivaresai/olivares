// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { lazy } from 'react'
import { ShieldHalf } from 'lucide-react'
import { lazyView } from '@/features/lazy-view'
import type { ViewEntry } from '@/features/registry'

const PostureView = lazy(() => import('./posture-view'))

/** The security page of a Community console: the posture of this installation (Security
 * area, row 1; CONCEPT.md §1.3, Seguridad › Postura `/security`, Community). A tree that
 * holds the Engineer security folder (features/security, ci/edition-paths.tsv) answers
 * /security with that page, which shows this posture with its findings: this view yields
 * the address to it (`yieldsTo`, features/registry.tsx), and stands in for it where the
 * edition held here does not open that page. The export withholds that folder, so a
 * Community console answers /security here. */
export const VIEWS = [
  {
    order: 481,
    id: 'securityPosture',
    path: '/security',
    yieldsTo: 'security',
    navigation: {
      kind: 'feature',
      areaId: 'security-identity',
      sectionId: 'defense',
    },
    helpHref: '/explanation/security/security-model',
    icon: ShieldHalf,
    // The engine's read asks the ledger's read permission (GET /v1/security/posture).
    permission: 'audit:read',
    element: lazyView(PostureView),
  },
] satisfies ViewEntry[]
