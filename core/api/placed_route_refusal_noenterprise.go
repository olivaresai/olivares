// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api

// placedRouteRefusal is the refusal the route gate gives, below its edition, for the
// placedRoutes row of capability. A build that does not carry the handlers of a placed
// route's verbs answers them with it, so a caller gets the same refusal whether the
// gate ran first or not. An unknown capability is a programming error: it panics when
// the package initializes, so no build ships with it.
func placedRouteRefusal(capability string) *EditionRequiredError {
	for _, r := range placedRoutes {
		if r.capability == capability {
			return &EditionRequiredError{Edition: r.edition, Capability: r.capability, title: r.title}
		}
	}
	panic("api: no placed route has the capability " + capability)
}
