// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// storeReadingAgents answers for an agent from the store, as the governance module does.
type storeReadingAgents struct {
	st      store.Store
	sponsor string
	stopped bool
	// answered runs after an exchange answer was read and before it is given.
	answered func()
}

func (s *storeReadingAgents) read(ctx context.Context, tenant model.TenantID) error {
	return s.st.View(ctx, tenant, func(sc store.Scope) error { _, err := sc.Org(ctx); return err })
}

func (s *storeReadingAgents) CheckAgentForExchange(ctx context.Context, tenant model.TenantID, _, sponsorRef string) error {
	if err := s.read(ctx, tenant); err != nil {
		return err
	}
	if s.answered != nil {
		s.answered()
	}
	if s.stopped || sponsorRef != s.sponsor {
		return errors.New("the agent may not act for this person")
	}
	return nil
}

func (s *storeReadingAgents) AgentStanding(ctx context.Context, tenant model.TenantID, _ string, _ []string) (bool, string, error) {
	return true, "", s.read(ctx, tenant)
}

func (s *storeReadingAgents) AgentStopped(ctx context.Context, tenant model.TenantID, _ string) (string, error) {
	return "", s.read(ctx, tenant)
}

// A handle bound to an agent asks the lifecycle checker at claim time. The checker reads the
// store, so it is asked before the claim's transaction opens: SQLite has one connection, and a
// question from inside waits for the claim that asks it. The answer holds only for the agent and
// the sponsor it was given for.
func TestVerifyAsksAboutTheAgentBeforeTheClaimOpensTheStore(t *testing.T) {
	f := newDelegFixture(t)
	agents := &storeReadingAgents{st: f.st, sponsor: "sponsor-1"}
	setSponsor := func(ref string) {
		t.Helper()
		if err := f.st.AuthMutate(f.ctx, func(as store.AuthScope) error {
			u, err := as.Users().Get(f.ctx, f.subjectUserID)
			if err != nil {
				return err
			}
			u.ExternalID = ref
			_, err = as.Users().Update(f.ctx, u)
			return err
		}); err != nil {
			t.Fatalf("set the subject's external id: %v", err)
		}
	}
	setSponsor("sponsor-1")
	f.a.SetAgentLifecycleChecker(agents)
	claim := func(nonce string) error {
		t.Helper()
		token, _, err := f.a.MintDelegationHandle(f.ctx, f.admin, auth.MintDelegationRequest{
			SubjectToken: f.subjectSession, PEPServiceID: f.serviceA.ID, Operations: []string{"messages"}, AgentRef: "agent-1",
		})
		if err != nil {
			t.Fatalf("mint a handle for the agent: %v", err)
		}
		ctx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
		defer cancel()
		_, err = f.a.VerifyAndClaimDelegation(ctx, f.pepA, handleProof(token), freshPresented(nonce, "messages"))
		if ctx.Err() != nil {
			t.Fatalf("the claim waited for itself: %v", err)
		}
		return err
	}

	if err := claim("agent-allowed"); err != nil {
		t.Fatalf("claim for an agent that may act: %v", err)
	}
	agents.answered = func() { setSponsor("sponsor-2") }
	if err := claim("agent-moved"); !errors.Is(err, auth.ErrDelegationInvalid) {
		t.Fatalf("claim after the sponsor changed = %v, want ErrDelegationInvalid", err)
	}
	agents.answered = nil
	setSponsor("sponsor-1")
	agents.stopped = true
	if err := claim("agent-stopped"); !errors.Is(err, auth.ErrDelegationInvalid) {
		t.Fatalf("claim for a stopped agent = %v, want ErrDelegationInvalid", err)
	}
}
