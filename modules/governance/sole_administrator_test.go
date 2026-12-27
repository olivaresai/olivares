// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

// TestSoleAdministratorIsAnAdministratorNobodyElseCanApproveFor: what asks it skips a second
// person's approval, so every doubt answers false. In an organization where nobody counts as
// administrator, whoever holds a lesser role is not its only one. Nobody else is in the store,
// so each answer below is the rule's its name says.
func TestSoleAdministratorIsAnAdministratorNobodyElseCanApproveFor(t *testing.T) {
	tenant, other := model.NewTenantID(), model.NewTenantID()
	person := func(in model.TenantID, role string) auth.Principal {
		p := auth.ScopedPrincipal(model.NewID(), "", in, role)
		p.UserID = model.NewID()
		return p
	}
	superadmin := person(other, auth.RoleViewer)
	superadmin.Superadmin = true
	unread := errors.New("the store is not there")
	h := newHarness(t)
	h.useApprovalAuthority()

	for _, tc := range []struct {
		name      string
		principal auth.Principal
		count     int64
		err       error
		want      bool
	}{
		{"the only administrator", person(tenant, auth.RoleAdmin), 1, nil, true},
		{"the superadmin of a server nobody else administers", superadmin, 1, nil, true},
		{"one administrator of two", person(tenant, auth.RoleAdmin), 2, nil, false},
		{"an editor, with one administrator", person(tenant, auth.RoleEditor), 1, nil, false},
		{"an editor, with no administrator", person(tenant, auth.RoleEditor), 0, nil, false},
		{"a custom role, with no administrator", person(tenant, "helpdesk"), 0, nil, false},
		{"the administrator of another organization", person(other, auth.RoleAdmin), 1, nil, false},
		{"a token no person stands behind", auth.ScopedPrincipal(model.NewID(), "", tenant, auth.RoleAdmin), 1, nil, false},
		{"administrators that could not be counted", person(tenant, auth.RoleAdmin), 0, unread, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.gov.UseApprovalCapacity(func(context.Context, model.TenantID) (int64, error) { return tc.count, tc.err })
			got, err := h.gov.SoleAdministrator(context.Background(), tenant, tc.principal)
			if got != tc.want || !errors.Is(err, tc.err) {
				t.Fatalf("SoleAdministrator = %t, %v; want %t, %v", got, err, tc.want, tc.err)
			}
		})
	}

	// Where nothing counts the administrators, or nothing tells who may approve, nobody is the
	// only one.
	uncounted, unlisted := governance.New(), governance.New()
	uncounted.UseApprovalAuthority(h.authr, auth.NewAuthorizer(nil))
	unlisted.UseApprovalCapacity(func(context.Context, model.TenantID) (int64, error) { return 1, nil })
	for name, m := range map[string]*governance.Module{"a count": uncounted, "an approval authority": unlisted} {
		if got, err := m.SoleAdministrator(context.Background(), tenant, person(tenant, auth.RoleAdmin)); got || err != nil {
			t.Fatalf("without %s SoleAdministrator = %t, %v; want false", name, got, err)
		}
	}
}

// TestSoleAdministratorIsNotAloneWithADelegatedApprover: a person who does not administer the
// organization decides its approvals by a custom role that holds governance:approval:admin (the
// delegated-approvals guide), or by a policy. The only administrator then has somebody to ask.
func TestSoleAdministratorIsNotAloneWithADelegatedApprover(t *testing.T) {
	const decides = `action == Action::"governance:approval:admin", resource`
	for _, tc := range []struct {
		name string
		// role gives the other person the custom role; policy is a Cedar policy about them.
		role   bool
		policy func(user string) string
		want   bool
		doubt  bool
	}{
		{name: "nobody else decides", want: true},
		{name: "a custom role decides", role: true},
		{name: "a policy lets somebody decide", policy: func(u string) string {
			return `permit(principal in User::"` + u + `", ` + decides + `);`
		}},
		{name: "a policy refuses whoever holds the role", role: true, want: true, policy: func(u string) string {
			return `forbid(principal in User::"` + u + `", ` + decides + `);`
		}},
		{name: "a policy fails for whoever holds the role", role: true, doubt: true, policy: func(u string) string {
			return `forbid(principal in User::"` + u + `", ` + decides + `) when { resource.absent == "x" };`
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.useApprovalAuthority()
			h.gov.UseApprovalCapacity(h.authr.ApprovalCapacity)
			ctx, admin := context.Background(), h.adminLogin()
			tenant := h.createOrg(admin, "delegated")
			other, _ := h.roleUser(admin, tenant, "approver@delegated.io", auth.RoleViewer)
			if tc.role {
				if err := governance.SeedStoredAuthorizationForTest(ctx, h.st, tenant, map[model.Kind][]model.Record{
					"governance.custom_role": {{"name": "approver", "permissions": `["governance:approval:admin"]`, "groups": `[]`, "created_by": "fixture"}},
				}); err != nil {
					t.Fatal(err)
				}
				createGrant(t, h, admin, tenant, map[string]any{
					"subject_kind": "user", "subject_ref": other, "role": "approver", "role_custom": true, "scope_tree": "tenant",
				})
			}
			if tc.policy != nil {
				if tc.doubt {
					// A stored policy from an earlier version that fails at evaluation time is
					// seeded directly so publish-time schema validation does not refuse it first.
					h.storeGrant(tenant, tc.policy(other))
				} else {
					h.publishGrant(admin, tenant, tc.policy(other))
				}
			}
			root, err := h.authr.Authenticate(ctx, admin)
			if err != nil {
				t.Fatal(err)
			}

			got, err := h.gov.SoleAdministrator(ctx, tenant, root)
			if got != tc.want || (err != nil) != tc.doubt {
				t.Fatalf("SoleAdministrator = %t, %v; want %t, a doubt: %t", got, err, tc.want, tc.doubt)
			}
		})
	}
}

// TestSoleAdministratorFailsClosedWhenApproversCannotBeListed: the administrators were counted
// and the people were not read.
func TestSoleAdministratorFailsClosedWhenApproversCannotBeListed(t *testing.T) {
	h := newHarness(t)
	h.useApprovalAuthority()
	h.gov.UseApprovalCapacity(func(context.Context, model.TenantID) (int64, error) { return 1, nil })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "unread")
	root, err := h.authr.Authenticate(context.Background(), admin)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := h.gov.SoleAdministrator(context.Background(), tenant, root); !got || err != nil {
		t.Fatalf("SoleAdministrator = %t, %v; want true while the people can be read", got, err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := h.gov.SoleAdministrator(ended, tenant, root); got || err == nil {
		t.Fatalf("SoleAdministrator = %t, %v; want false and why", got, err)
	}
}
