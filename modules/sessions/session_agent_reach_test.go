// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// A session has itself and what it started, down to the deepest start there is, whoever of
// them started it. Anything else of its launcher's, the session that started one included,
// waits for a person, and their approval of one session opens neither another nor the list.
func TestASessionHasWhatItStartedAndAsksForTheRest(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	luis, _ := x.people(t)
	m, tenant := x.f.h.m, x.f.tenant
	below := []string{x.f.run, x.startAs(t, luis, "below-1"), x.startAs(t, luis, "below-2"), x.startAs(t, luis, "below-3")}
	for depth := 1; depth < len(below); depth++ {
		relation := []string{AgentRelationSibling, AgentRelationChild}[depth%2]
		if err := m.RecordAgentStart(t.Context(), tenant, x.session, AgentStartGrant{ParentRunRef: below[depth-1], Root: x.f.run, Depth: depth}, below[depth], relation); err != nil {
			t.Fatal(err)
		}
	}
	if len(below)-1 != MaxDelegationDepth {
		t.Fatalf("the chain holds %d starts, want the %d a session may lead to", len(below)-1, MaxDelegationDepth)
	}
	other := x.startAs(t, luis, "beside")

	// waits reports whether every way to ref waits for a person, or none does.
	waits := func(ctx context.Context, ref string) bool {
		t.Helper()
		_, read := m.AgentSession(ctx, tenant, x.session, luis, ref, false)
		_, act := m.AgentSession(ctx, tenant, x.session, luis, ref, true)
		_, messages := m.AgentMessages(ctx, tenant, x.session, luis, ref, 10, 0, 0)
		asked := 0
		for what, err := range map[string]error{"read": read, "act": act, "messages": messages} {
			var ask *AgentReachApproval
			switch {
			case errors.As(err, &ask) && ask.Target.RunRef == ref:
				asked++
			case err != nil && what != "messages":
				t.Fatalf("%s of %s = %v", what, ref, err)
			}
		}
		if asked != 0 && asked != 3 {
			t.Fatalf("%d of the 3 ways to %s wait for a person", asked, ref)
		}
		return asked == 3
	}
	for _, ref := range below {
		if waits(t.Context(), ref) {
			t.Errorf("%s, in the calling session's own tree, waits for a person", ref)
		}
	}
	for _, ref := range []string{other, x.luisPeer} {
		if !waits(t.Context(), ref) {
			t.Errorf("%s, which the calling session did not start, waits for nobody", ref)
		}
	}
	for approved, opens := range map[string]bool{other: true, x.luisPeer: false, "": false} {
		if waits(WithAgentReachApproved(t.Context(), &AgentReachApproval{Target: AgentSession{RunRef: approved}}), other) == opens {
			t.Errorf("an approval of %q opens %s: %t, want %t", approved, other, !opens, opens)
		}
	}

	page, err := m.AgentSessions(t.Context(), tenant, x.session, luis, AgentSessionFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, s := range page.Items {
		listed = append(listed, s.RunRef)
	}
	slices.Sort(listed)
	slices.Sort(below)
	if !slices.Equal(listed, below) {
		t.Errorf("the calling session lists %v, want its own tree %v", listed, below)
	}
	var ask *AgentReachApproval
	if _, err := m.AgentSessions(WithAgentReachApproved(t.Context(), &AgentReachApproval{Target: AgentSession{RunRef: other}}), tenant, x.session, luis, AgentSessionFilter{All: true}); !errors.As(err, &ask) {
		t.Errorf("an approval of one session lists all of them: %v", err)
	}
}
