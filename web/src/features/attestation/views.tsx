// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { lazy } from 'react'
import { PackageCheck } from 'lucide-react'
import { lazyView } from '@/features/lazy-view'
import type { ViewEntry } from '@/features/registry'

const AttestationView = lazy(() =>
  import('./attestation-view').then((m) => ({
    default: m.AttestationView,
  })),
)

export const VIEWS = [
  {
    order: 630,
    id: 'attestation',
    path: '/attestation',
    navigation: {
      kind: 'feature',
      areaId: 'observation',
      sectionId: 'audit-recordings',
    },
    helpHref: '/how-to/verify-a-release',
    icon: PackageCheck,
    permission: 'observability:attestation:read',
    // The proof of origin of the running binary is in every edition (EDITIONS V9),
    // though its namespace, observability, is Engineer's: the engine keeps its one read open
    // below Engineer (core/api openRoutes) and every edition carries its code
    // (modules/attestation), so the view opens while the namespace runs, offers to turn it on
    // while it is off, never says the edition line, and navigation lists it at every edition.
    readsBelow: true,
    listedBelow: true,
    element: lazyView(AttestationView),
  },
] satisfies ViewEntry[]
