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
)

// The session tools act in channels as the session's own communication identity: the
// principal its bearer authenticates as, rebuilt from the credential's id and binding,
// and nothing else.
func TestCommunicationSessionPrincipalIsTheBearersAndOnlyWhileItIs(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	tenant := provisionTenant(t, st, "communication-session-principal")
	clock := newStepClock()
	a := auth.NewAuthenticator(st, clock)
	actor := communicationSessionSystemActor(t)
	spec := communicationSessionSpec(t, st, tenant)
	issued, err := a.IssueCommunicationSessionCredential(ctx, actor, spec)
	if err != nil {
		t.Fatal(err)
	}
	bearer, err := a.Authenticate(ctx, issued.Token)
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.CommunicationSessionPrincipal(ctx, actor, issued.ID, spec)
	if err != nil {
		t.Fatalf("the live credential's principal: %v", err)
	}
	gotRef, gotOK := got.Ref()
	bearerRef, bearerOK := bearer.Ref()
	if !got.IsCommunicationSessionCredential() || !gotOK || !bearerOK || gotRef != bearerRef ||
		got.SessionIdentity != bearer.SessionIdentity || got.SessionRunRef != bearer.SessionRunRef ||
		got.SessionFence != bearer.SessionFence || got.SessionWorkspaceID != bearer.SessionWorkspaceID ||
		got.AgentIdentity != bearer.AgentIdentity || got.Actor() != bearer.Actor() {
		t.Fatalf("rebuilt principal differs from the bearer's: %+v vs %+v", got, bearer)
	}

	// Only the engine asks, and only for one credential.
	if _, err := a.CommunicationSessionPrincipal(ctx, bearer, issued.ID, spec); !errors.Is(err, auth.ErrRoleCeiling) {
		t.Fatalf("a non-system caller = %v, want the role ceiling", err)
	}
	if _, err := a.CommunicationSessionPrincipal(ctx, actor, "", spec); !errors.Is(err, auth.ErrRoleCeiling) {
		t.Fatalf("no id = %v, want the role ceiling", err)
	}
	// Another binding, another credential or none at all: unauthenticated.
	for name, mutate := range map[string]func(*auth.CommunicationSessionCredentialSpec){
		"workspace": func(s *auth.CommunicationSessionCredentialSpec) { s.WorkspaceID = model.NewID() },
		"session":   func(s *auth.CommunicationSessionCredentialSpec) { s.SessionRef = "osn_" + model.NewID().String() },
		"run":       func(s *auth.CommunicationSessionCredentialSpec) { s.RunRef = model.NewID().String() },
		"agent":     func(s *auth.CommunicationSessionCredentialSpec) { s.AgentRef = "agent:" + model.NewID().String() },
		"fence":     func(s *auth.CommunicationSessionCredentialSpec) { s.ClaimFence++ },
	} {
		crossed := spec
		mutate(&crossed)
		if _, err := a.CommunicationSessionPrincipal(ctx, actor, issued.ID, crossed); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("crossed %s = %v, want unauthenticated", name, err)
		}
	}
	if _, err := a.CommunicationSessionPrincipal(ctx, actor, model.NewID(), spec); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("an unknown credential = %v, want unauthenticated", err)
	}
	// Reading it changes nothing: the bearer still authenticates.
	if _, err := a.Authenticate(ctx, issued.Token); err != nil {
		t.Fatalf("the read harmed the bearer: %v", err)
	}
	// Expired, then revoked: gone, as the bearer is.
	clock.advance(auth.DefaultCommunicationSessionCredentialTTL + time.Second)
	if _, err := a.CommunicationSessionPrincipal(ctx, actor, issued.ID, spec); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("an expired credential = %v, want unauthenticated", err)
	}
	renewed, err := a.IssueCommunicationSessionCredential(ctx, actor, spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RevokeCommunicationSessionCredential(ctx, actor, renewed.ID, spec); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CommunicationSessionPrincipal(ctx, actor, renewed.ID, spec); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("a revoked credential = %v, want unauthenticated", err)
	}
}
