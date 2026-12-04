//go:build !enterprise && !licensedspec

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import "github.com/olivaresai/olivares/core/api"

// registerRoutinePolicyRoutes registers nothing: routine policies are Olivares AI Engineer
// (EDITIONS R6) and the Community build does not carry them. The licensed build and the binary
// the whole documents are printed from (-tags licensedspec) mount them (routines.go). The route gate answers their
// paths from its table (403 edition_required, Engineer), so a published URL never turns into
// a 404, and no handler of this build refuses them itself.
func (m *Module) registerRoutinePolicyRoutes(reg api.RouteRegistrar) {}
