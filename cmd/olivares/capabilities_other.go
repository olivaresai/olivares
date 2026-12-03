// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package main

// keepCapabilitiesToSelf has nothing to do outside Linux: no service manager there gives the
// engine a capability its programs would inherit.
func keepCapabilitiesToSelf() error { return nil }
