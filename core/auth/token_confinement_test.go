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

// A token follows the membership of its people at each use: it is confined while its owner,
// or the person it acts for, is, whenever it was issued, on every path that turns the stored
// token into authority. Lifting the confinement gives the token back as it was.
func TestATokenIsConfinedAsItsPeopleAreNow(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { testTokenFollowsMembership(t, testStore(t)) })
	t.Run("postgres", func(t *testing.T) {
		st, _ := openLoginCapabilityPostgres(t)
		testTokenFollowsMembership(t, st)
	})
}

func testTokenFollowsMembership(t *testing.T, st store.Store) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	a := auth.NewAuthenticator(st, nil)
	root := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "acme")
	alpha, beta, wide := model.NewID(), model.NewID(), model.ID("")

	// Two people of the whole organization, each with a token, and a token the second
	// person's exchange made to act for the first.
	people := map[string]model.ID{}
	tokens := map[string]string{}
	for _, email := range []string{"owner@acme.com", "helper@acme.com"} {
		u, err := a.CreateUser(ctx, root, auth.NewUser{
			Email: email, DisplayName: email, Password: "dev-password-1", Tenant: tenant, Role: auth.RoleAdmin,
		})
		if err != nil {
			t.Fatalf("create %s: %v", email, err)
		}
		p, _, err := a.PrincipalForUser(ctx, u.ID.String(), auth.AAL3)
		if err != nil {
			t.Fatal(err)
		}
		token, _, err := a.IssueToken(ctx, p, auth.TokenSpec{Name: email, BoundTenant: tenant, Role: auth.RoleAdmin})
		if err != nil {
			t.Fatalf("issue for %s: %v", email, err)
		}
		people[email], tokens[email] = u.ID, token
	}
	exchanged, err := a.ExchangeToken(ctx, root, auth.ExchangeRequest{
		SubjectToken: tokens["owner@acme.com"], SubjectTokenType: auth.TokenTypeAccessToken,
		ActorToken: tokens["helper@acme.com"], ActorTokenType: auth.TokenTypeAccessToken,
	})
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	place := func(email string, workspace model.ID) {
		t.Helper()
		if _, err := a.GrantMembership(ctx, root, people[email], tenant, auth.RoleAdmin, workspace); err != nil {
			t.Fatalf("place %s in %q: %v", email, workspace, err)
		}
	}
	// where is the workspace each path confines the token to; ok is false when it refuses it.
	where := func(what, token string, want model.ID) {
		t.Helper()
		live, err := a.Authenticate(ctx, token)
		if err != nil {
			t.Fatalf("%s: authenticate: %v", what, err)
		}
		if got, confined := live.ConfinedWorkspaceIn(tenant); got != want || confined == want.IsZero() {
			t.Errorf("%s: authenticated in %q (confined %v), want %q", what, got, confined, want)
		}
		if role, _ := live.RoleIn(tenant); role != auth.RoleAdmin {
			t.Errorf("%s: role = %q, want it unchanged", what, role)
		}
		simulated, found, err := a.PrincipalForToken(ctx, live.CredID)
		if err != nil || !found {
			t.Fatalf("%s: PrincipalForToken = %v, %v", what, found, err)
		}
		if got, _ := simulated.ConfinedWorkspaceIn(tenant); got != want {
			t.Errorf("%s: simulated in %q, want %q", what, got, want)
		}
		if ref, ok := live.Ref(); ok { // a delegated token has no reusable reference
			resolved, err := a.ResolvePrincipalScope(ctx, ref, tenant)
			if err != nil {
				t.Fatalf("%s: resolve: %v", what, err)
			}
			if got, _ := resolved.ConfinedWorkspaceIn(tenant); got != want {
				t.Errorf("%s: resolved in %q, want %q", what, got, want)
			}
		}
		if _, _, err := a.IssueToken(ctx, live, auth.TokenSpec{BoundTenant: tenant, Role: auth.RoleViewer}); errors.Is(err, auth.ErrWorkspaceConfined) == want.IsZero() {
			t.Errorf("%s: issuing from the token = %v, confined to %q", what, err, want)
		}
	}

	where("nobody confined", tokens["owner@acme.com"], wide)
	where("nobody confined, delegated", exchanged.AccessToken, wide)

	place("owner@acme.com", alpha)
	where("its owner confined", tokens["owner@acme.com"], alpha)
	where("another person's token", tokens["helper@acme.com"], wide)
	where("the person it acts for confined", exchanged.AccessToken, alpha)

	place("helper@acme.com", alpha)
	where("both people in one workspace", exchanged.AccessToken, alpha)

	// Two workspaces leave the delegated token nowhere to act.
	place("helper@acme.com", beta)
	if _, err := a.Authenticate(ctx, exchanged.AccessToken); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Errorf("a token whose people are in two workspaces = %v, want ErrUnauthenticated", err)
	}
	where("moved to another workspace", tokens["helper@acme.com"], beta)

	place("owner@acme.com", wide)
	place("helper@acme.com", wide)
	where("confinement lifted", tokens["owner@acme.com"], wide)
	where("confinement lifted, delegated", exchanged.AccessToken, wide)
}
