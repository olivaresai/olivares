// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import "testing"

// withoutEditionRouteGate lets behavior tests exercise features independently of
// their edition placement. Call before boot, and never from a parallel test:
// the gate belongs to the process and is restored after the engine closes.
func withoutEditionRouteGate(t *testing.T) {
	t.Helper()
	gate, registered := thisEdition.routeGate, thisEdition.registeredRouteGate
	thisEdition.routeGate, thisEdition.registeredRouteGate = nil, nil
	t.Cleanup(func() { thisEdition.routeGate, thisEdition.registeredRouteGate = gate, registered })
}

// withLiveEdition gives the engine, until the test ends, edition as the live edition of the
// licensed choices it asks at the moment of the call (editionPorts.grantEdition), such as
// signing in a shared provider (EDITIONS.md P5). A behavior test of such a choice names its
// edition here; without it the engine answers as Community does, with the refusal that names
// the edition. Call before boot, and never from a parallel test.
func withLiveEdition(t *testing.T, edition string) {
	t.Helper()
	previous := thisEdition.grantEdition
	thisEdition.grantEdition = func() string { return edition }
	t.Cleanup(func() { thisEdition.grantEdition = previous })
}
