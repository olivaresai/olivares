// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestSSOJITUsesConfiguredDefaultRole (step 5 of the SSO default-role work): a person an organization's
// provider provisions on their first sign-in joins with the role that provider names,
// and with viewer when it names none.
func TestSSOJITUsesConfiguredDefaultRole(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	for _, tc := range []struct{ slug, domain, configured, want string }{
		{"jit-editor", "editor.test", auth.RoleEditor, auth.RoleEditor},
		{"jit-member", "member.test", auth.RoleMember, auth.RoleMember},
		{"jit-default", "default.test", "", auth.RoleViewer},
	} {
		tenant := provisionTenant(t, st, tc.slug)
		id := seedConfig(t, st, tenant, "default", "https://idp."+tc.domain, tc.domain)
		if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
			c, err := as.FederationConfigs().Get(ctx, id)
			if err != nil {
				return err
			}
			c.DefaultRole = tc.configured
			_, err = as.FederationConfigs().Update(ctx, c)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		email := "first@" + tc.domain
		if _, _, err := a.CompleteSSO(ctx, auth.FederatedIdentity{Email: email, Subject: "sub-" + tc.slug}, "10.0.0.9", tenant, false); err != nil {
			t.Fatalf("%s: first sign-in: %v", tc.slug, err)
		}
		if role := jitMembershipRole(t, st, email, tenant); role != tc.want {
			t.Errorf("%s: provisioned role = %q, want %q", tc.slug, role, tc.want)
		}
	}
}

// TestSSODefaultRoleIsNeverOwnerNorAboveTheWriter: the provider's default role is a
// built-in role below owner, written only by someone whose own role covers it, and
// only on an organization's provider (the deployment's provider grants no membership).
func TestSSODefaultRoleIsNeverOwnerNorAboveTheWriter(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	svc := auth.NewFederationService(st, fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, fedTestMultiIDP{})
	super := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "role-writer")
	role := func(r string) *string { return &r }

	put := func(actor auth.Principal, scope model.TenantID, r *string) (auth.FederationConfigView, error) {
		in := oidcDomains("https://idp.writer.test", true, "writer.test")
		in.DefaultRole = r
		return svc.PutConfigIdP(ctx, actor, scope, "default", in)
	}
	for _, bad := range []string{auth.RoleOwner, "chief"} {
		if _, err := put(fedTestActor(), tenant, role(bad)); !errors.Is(err, auth.ErrBadFederationConfig) {
			t.Fatalf("default role %q: err = %v, want ErrBadFederationConfig", bad, err)
		}
	}
	if _, err := put(fedTestActor(), auth.GlobalFederationScope, role(auth.RoleEditor)); !errors.Is(err, auth.ErrBadFederationConfig) {
		t.Fatalf("default role on the deployment's provider: err = %v, want ErrBadFederationConfig", err)
	}
	v, err := put(fedTestActor(), tenant, role(auth.RoleEditor))
	if err != nil || v.DefaultRole != auth.RoleEditor {
		t.Fatalf("editor: view role %q, err %v", v.DefaultRole, err)
	}
	if v, err = put(fedTestActor(), tenant, nil); err != nil || v.DefaultRole != auth.RoleEditor {
		t.Fatalf("omitted keeps the stored role: got %q, err %v", v.DefaultRole, err)
	}
	if v, err = put(fedTestActor(), tenant, role("")); err != nil || v.DefaultRole != auth.RoleViewer {
		t.Fatalf("blank resets to viewer: got %q, err %v", v.DefaultRole, err)
	}

	// An editor of the organization cannot make strangers administrators.
	if _, err := a.CreateUser(ctx, super, auth.NewUser{Email: "ed@writer.test", Password: "editorpass1", Tenant: tenant, Role: auth.RoleEditor}); err != nil {
		t.Fatal(err)
	}
	tok, _, err := a.Login(ctx, "ed@writer.test", "editorpass1", "1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	editor, err := a.Authenticate(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := put(editor, tenant, role(auth.RoleAdmin)); !errors.Is(err, auth.ErrRoleCeiling) {
		t.Fatalf("editor writing default role admin: err = %v, want ErrRoleCeiling", err)
	}
}

func jitMembershipRole(t *testing.T, st store.Store, email string, tenant model.TenantID) string {
	t.Helper()
	var role string
	if err := st.AuthView(context.Background(), func(as store.AuthScope) error {
		users, _, err := as.Users().List(context.Background(), model.Query{Filters: []model.Filter{{Column: "email", Op: model.OpEq, Value: email}}, Limit: 1})
		if err != nil || len(users) != 1 {
			return err
		}
		ms, _, err := as.Memberships().List(context.Background(), model.Query{Filters: []model.Filter{
			{Column: "user_id", Op: model.OpEq, Value: users[0].ID.String()},
			{Column: "target_tenant_id", Op: model.OpEq, Value: tenant.String()},
		}, Limit: 1})
		if err == nil && len(ms) == 1 {
			role = ms[0].Role
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return role
}
