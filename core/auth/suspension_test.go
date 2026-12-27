// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// The agent answers for what its sessions do, and a session answers for itself only when no
// agent runs it: a person's own session never suspends the person.
func TestSuspensionSubjectIsTheAgentAndElseTheSession(t *testing.T) {
	for _, tc := range []struct{ agent, session, want string }{
		{"billing-bot", "osn_1", "billing-bot"},
		{"billing-bot", "", "billing-bot"},
		{"", "osn_1", "session:osn_1"},
		{" ", " osn_1 ", "session:osn_1"},
		{"", "", ""},
	} {
		if got := auth.SuspensionSubject(tc.agent, tc.session); got != tc.want {
			t.Errorf("SuspensionSubject(%q, %q) = %q, want %q", tc.agent, tc.session, got, tc.want)
		}
	}
}
