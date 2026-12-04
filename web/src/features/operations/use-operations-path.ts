// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useViewAccess } from '@/features/navigation/authorization'
import { viewById } from '@/features/navigation/model'

/** The Operations page's path when the person may open it, else null. Now and Health >
 *  System link to it, so neither names a page the route would then refuse: the answer is
 *  the navigation's one gate (its permission, its edition and its module). */
export function useOperationsPath(): string | null {
  const { navigable } = useViewAccess()
  const view = viewById('operations')
  return view && navigable(view) ? view.path : null
}
