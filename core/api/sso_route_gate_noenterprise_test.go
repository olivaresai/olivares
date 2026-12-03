// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api_test

// unlicensedRouteGate is the route gate the Community engine is built with: none. Its
// handlers for routes placed above Community refuse by themselves.
func unlicensedRouteGate() func(method, pattern string) error { return nil }
