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

// A person removed from one organization who still belongs to another: reconstructing
// their authority in the organization that removed them is an established loss
// (auth.TenantAccessLost), still refused by every consumer that reads it as unavailable
// evidence, while the other organization keeps them and their credential still signs in.
// Evidence that cannot be read (here, a question whose deadline passed) is no loss.
func TestResolvePrincipalScopeTellsATenantLossFromEvidenceThatCannotBeRead(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	orgA := provisionTenant(t, st, "loss-a")
	orgB := provisionTenant(t, st, "loss-b")
	u, err := a.CreateUser(ctx, super, auth.NewUser{
		Email: "two.orgs@loss.test", Password: "two-orgs-pass-123", Tenant: orgA, Role: auth.RoleEditor,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.Memberships().Create(ctx, model.Membership{UserID: u.ID, TargetTenantID: orgB, Role: auth.RoleEditor})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	tok, _, err := a.Login(ctx, "two.orgs@loss.test", "two-orgs-pass-123", "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.Authenticate(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	ref, ok := p.Ref()
	if !ok {
		t.Fatal("the session principal carries no credential reference")
	}
	resolve := func(tenant model.TenantID) error {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, err := a.ResolvePrincipalScope(rctx, ref, tenant)
		return err
	}
	if err := resolve(orgA); err != nil {
		t.Fatalf("before the removal, the person's authority in A = %v", err)
	}

	if err := a.RemoveMember(ctx, super, orgA, u.ID); err != nil {
		t.Fatal(err)
	}

	err = resolve(orgA)
	if !auth.TenantAccessLost(err) || !errors.Is(err, auth.ErrPrincipalTenantAccessLost) {
		t.Errorf("removed from A, their authority in A = %v, want an established loss", err)
	}
	if !errors.Is(err, auth.ErrPrincipalEvidenceUnavailable) {
		t.Errorf("the loss %v no longer reads as unavailable evidence: every existing consumer's answer would change", err)
	}
	if err := resolve(orgB); err != nil {
		t.Errorf("removed from A, their authority in B = %v, want it kept", err)
	}
	if _, err := a.Authenticate(ctx, tok); err != nil {
		t.Errorf("removed from A, their credential no longer signs in to B: %v", err)
	}

	// A question that cannot be answered proves nothing about the person.
	expired, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel()
	_, err = a.ResolvePrincipalScope(expired, ref, orgB)
	if err == nil {
		t.Fatal("a question whose deadline passed was answered")
	}
	if auth.TenantAccessLost(err) {
		t.Errorf("evidence that could not be read = %v, read as a loss", err)
	}
	if !errors.Is(err, auth.ErrPrincipalEvidenceUnavailable) {
		t.Errorf("evidence that could not be read = %v, want unavailable", err)
	}
}
