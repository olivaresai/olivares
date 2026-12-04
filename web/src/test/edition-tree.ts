// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { createTestQueryClient } from './intel'
import { queryKeys } from '@/lib/api/query'
import type { QueryClient } from '@tanstack/react-query'
import type { Edition } from '@/components/ui/edition-note'
import type { ServerInfo } from '@/lib/api/types'
import { FEATURE_VIEWS } from '@/features/registry'

/**
 * WHICH CONSOLE A TEST RUNS IN. A console folder placed
 * above Community declares its views in `edition-views.tsx`, and the export withholds it:
 * the Community console registers none of those views. This development tree and the
 * licensed build hold the folders and register every view.
 *
 * A test that pins a page of a higher edition states it for the tree that holds it
 * (`registered(id)`), and states what Community shows where it does not, so each tree's
 * run checks its own console instead of skipping.
 */
export { HOLDS_EDITION_FOLDERS } from './edition-folders'

/** Whether this console registers the view. */
export function isRegistered(id: string): boolean {
  return FEATURE_VIEWS.some((view) => view.id === id)
}

/** An answered licence for tests that exercise a paid view's separate permission gate. */
export function serverInfoWithLicense(licensedEdition: Edition) {
  return {
    version: '1.0',
    engine: 'sqlite',
    setup_required: false,
    edition: licensedEdition === 'community' ? 'community' : 'enterprise',
    licensed_edition: licensedEdition,
    license: {
      status: licensedEdition === 'community' ? 'none' : 'valid',
      licensee: licensedEdition === 'community' ? '' : 'Test organization',
    },
  } satisfies ServerInfo
}

export function clientAtEdition(
  edition: Edition,
  client: QueryClient = createTestQueryClient(),
) {
  client.setQueryDefaults(queryKeys.serverInfo, { gcTime: Infinity })
  client.setQueryData(queryKeys.serverInfo, serverInfoWithLicense(edition))
  return client
}
