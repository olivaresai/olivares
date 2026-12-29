// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// What a request was admitted to is asked again once, except the one thing that the request itself may
// move or delete: after that, a person whose right rests on where the thing is would seem to have lost it.
func TestAStandingWatchKeepsWhatCanBeAskedAgain(t *testing.T) {
	me := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	other := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID()}
	all := auth.Request{Principal: me, Permission: "agent:read", Resource: auth.ResourceAttrs{Kind: "agent"}}
	one := auth.Request{Principal: me, Permission: "agent:write", Resource: auth.ResourceAttrs{Kind: "agent", ID: model.NewID().String()}}
	anothers := auth.Request{Principal: other, Permission: "agent:read", Resource: auth.ResourceAttrs{Kind: "agent"}}
	for _, tc := range []struct {
		name  string
		reads bool
		want  int
	}{{"a request that reads", true, 2}, {"a request that changes something", false, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			w := &standingWatch{held: me, reads: tc.reads}
			ctx := context.WithValue(t.Context(), standingWatchKey{}, w)
			for _, req := range []auth.Request{all, one, all, anothers} {
				noteStandingAdmission(ctx, req)
			}
			if len(w.admitted) != tc.want {
				t.Errorf("%d questions to ask again, want %d: %+v", len(w.admitted), tc.want, w.admitted)
			}
		})
	}
	noteStandingAdmission(t.Context(), all) // a context without a watch
}

// The question that is asked again is the one that was answered: the collection of a dedicated orchestration
// credential is decided in its own workspace, and without a workspace a confined credential's write is
// forbidden, so that its request would end although nothing changed.
func TestAStandingWatchAsksTheQuestionThatWasDecided(t *testing.T) {
	st, tenant, workspace, _ := confineTestFixture(t)
	orchestrator := orchestrationPrincipal(t, st, tenant, workspace)
	s := &Server{authz: auth.NewAuthorizer(nil), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, perm := range []auth.Permission{"sessions:work:read", "sessions:work:write"} {
		w := &standingWatch{held: orchestrator}
		ctx := context.WithValue(t.Context(), standingWatchKey{}, w)
		if _, err := s.admit(ctx, auth.Request{
			Principal: orchestrator, Permission: perm, Tenant: tenant, Resource: auth.ResourceFor(perm),
		}, errForbidden, ungovernedRoute); err != nil {
			t.Fatalf("%s: %v", perm, err)
		}
		if len(w.admitted) != 1 || w.admitted[0].Resource.WorkspaceID != workspace {
			t.Errorf("%s is asked again about %+v, want workspace %s", perm, w.admitted, workspace)
		}
	}
}
