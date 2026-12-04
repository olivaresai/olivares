// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func workSessionEdgePrincipals(
	t *testing.T,
) (*auth.Authenticator, model.TenantID, string, auth.Principal, string, auth.Principal) {
	t.Helper()
	ctx := context.Background()
	st, err := coreengine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		org, err := sys.CreateOrg(ctx, model.Org{Name: "work edge", Slug: "work-edge", Status: model.StatusActive})
		tenant = org.TenantID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	a := auth.NewAuthenticator(st, nil)
	admin := auth.ScopedPrincipal(model.NewID(), "edge admin", tenant, auth.RoleAdmin)
	ordinaryToken, _, err := a.IssueToken(ctx, admin, auth.TokenSpec{
		Name: "edge ordinary", BoundTenant: tenant, Role: auth.RoleViewer,
	})
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := a.Authenticate(ctx, ordinaryToken)
	if err != nil {
		t.Fatal(err)
	}
	system, err := auth.NewSystemOperator("test:sessions-runtime", "exercise purpose-restricted protocol edges")
	if err != nil {
		t.Fatal(err)
	}
	issued, err := a.IssueWorkSessionCredential(ctx, system, auth.WorkSessionCredentialSpec{
		Tenant: tenant, SessionRef: "osn_" + model.NewID().String(),
		RunRef: model.NewID().String(), ClaimFence: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	work, err := a.Authenticate(ctx, issued.Token)
	if err != nil {
		t.Fatal(err)
	}
	return a, tenant, ordinaryToken, ordinary, issued.Token, work
}
