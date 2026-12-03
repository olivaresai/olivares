// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import "testing"

// A Community build runs without communication session credentials (K3, Engineer): its
// offline boots leave a live session and its work bearer alone, and its serve start
// reads the orphan as stopped and revokes the bearer.
func TestBootNonServeLeavesLiveSessionsAndWorkCredentials(t *testing.T) {
	assertNonServeBootsLeaveALiveSession(t, false)
}
