// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package governance_test

// confinedCollectionRoutes are the core collections a confined administrator creates in
// this build. Creating an agent group is Business; the licensed build adds it
// (collection_creation_routes_enterprise_test.go).
var confinedCollectionRoutes = []string{"agents"}
