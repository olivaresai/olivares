// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestRevokingAnAccountsTokensKeepsTheNamedOne: the tokens an account owns in an organization
// end there, except the one the caller names; those of another organization are not touched.
func TestRevokingAnAccountsTokensKeepsTheNamedOne(t *testing.T) {
	ctx := context.Background()
	st := openConsentStore(t, store.EngineSQLite)
	a := NewAuthenticator(st, nil)
	acme, globex := consentTenant(t, st, "acme"), consentTenant(t, st, "globex")
	admin := consentSuperadmin(t, ctx, a)
	issue := func(name string, tenant model.TenantID) model.ID {
		t.Helper()
		_, tok, err := a.IssueToken(ctx, admin, TokenSpec{Name: name, BoundTenant: tenant, Role: RoleAdmin})
		if err != nil {
			t.Fatalf("issue %s: %v", name, err)
		}
		return tok.ID
	}
	named, ended, elsewhere := issue("named", acme), issue("ended", acme), issue("elsewhere", globex)
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		return revokeTenantTokens(ctx, as, admin, admin.UserID, acme, named)
	}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]struct {
		id      model.ID
		revoked bool
	}{"the named token": {named, false}, "the other token": {ended, true}, "the other organization's token": {elsewhere, false}} {
		if tok, err := a.GetToken(ctx, want.id); err != nil || tok.Revoked != want.revoked {
			t.Errorf("%s: revoked = %t, %v; want %t", name, tok.Revoked, err, want.revoked)
		}
	}
}
