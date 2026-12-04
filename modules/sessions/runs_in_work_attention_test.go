// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import "testing"

// runAttention is the console's one rule of what a run needs from its person
// (web/src/features/sessions/provenance.ts runWantsAPerson, isWorkingRun), for the states of
// a run in work: the counts the cockpit answers and the state each card says agree.
func TestRunAttentionIsTheConsolesRule(t *testing.T) {
	for _, c := range []struct {
		dto  runDTO
		want string
	}{
		{runDTO{State: stateRunning}, attentionWorking},
		{runDTO{State: statePending}, attentionWorking},
		{runDTO{State: stateIdle}, attentionIdle},
		{runDTO{State: stateWaitingApproval}, attentionNeedsYou},
		{runDTO{State: stateRunning, PendingApprovalRef: "apr"}, attentionNeedsYou},
		{runDTO{State: stateIdle, NeedsPerson: &needsPersonDTO{Code: "denials"}}, attentionNeedsYou},
		{runDTO{State: stateRunning, ProviderAuthState: "required"}, attentionNeedsYou},
	} {
		if got := runAttention(c.dto); got != c.want {
			t.Errorf("runAttention(state %s, pending %q, needs %v, auth %q) = %q, want %q",
				c.dto.State, c.dto.PendingApprovalRef, c.dto.NeedsPerson != nil, c.dto.ProviderAuthState, got, c.want)
		}
	}
}
