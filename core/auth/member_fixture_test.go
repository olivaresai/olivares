// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// mustMember creates a password-bearing user and, when role is non-empty,
// grants it role in tenant. It returns the user id and a fresh session
// principal (re-login after changing grants — principals are snapshots).
func mustMember(t *testing.T, ctx context.Context, a *auth.Authenticator, super auth.Principal, tenant model.TenantID, email, role string) (model.ID, auth.Principal) {
	t.Helper()
	in := auth.NewUser{Email: email, Password: "password-123"}
	if role != "" {
		in.Tenant, in.Role = tenant, role
	}
	u, err := a.CreateUser(ctx, super, in)
	if err != nil {
		t.Fatalf("create %s: %v", email, err)
	}
	return u.ID, loginPrincipal(t, ctx, a, email)
}

// loginPrincipal logs email in and authenticates the minted session.
func loginPrincipal(t *testing.T, ctx context.Context, a *auth.Authenticator, email string) auth.Principal {
	t.Helper()
	tok, _, err := a.Login(ctx, email, "password-123", "10.1.1.1")
	if err != nil {
		t.Fatalf("login %s: %v", email, err)
	}
	p, err := a.Authenticate(ctx, tok)
	if err != nil {
		t.Fatalf("authenticate %s: %v", email, err)
	}
	return p
}
