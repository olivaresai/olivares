// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import "testing"

// A session that runs without ceilings always says why: one the server configures no ceiling for
// says that; a child that is no session (a terminal) says nothing of them; a session whose scope
// found a reason keeps it.
func TestASessionWithNoCeilingsConfiguredSaysSo(t *testing.T) {
	if got := sessionScopeReason(LaunchSpec{NoCeilings: true}, ""); got != noCeilingsConfigured {
		t.Errorf("a session with no ceiling configured: %q, want %q", got, noCeilingsConfigured)
	}
	if got := sessionScopeReason(LaunchSpec{}, ""); got != "" {
		t.Errorf("a terminal: %q, want nothing", got)
	}
	const missing = "the session runs without its memory and task ceilings: this host runs OpenRC, not systemd"
	if got := sessionScopeReason(LaunchSpec{MemoryMax: "50%", TasksMax: "16384"}, missing); got != missing {
		t.Errorf("a session whose scope found a reason: %q, want %q", got, missing)
	}
}
