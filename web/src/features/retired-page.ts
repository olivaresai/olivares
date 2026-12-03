// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The page of a retired door (FeatureView.redirectTo): nothing. The router redirects before it
// would mount (app/routes.tsx), so no address renders a second copy of a page that has one.
import type { ReactNode } from 'react'

export const retiredPage = (): ReactNode => null
