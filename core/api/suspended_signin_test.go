// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestASuspendedPersonsSignInAnswers401OnEveryRoute (dev, the owner's rule): a sign-in
// session of a person the request's organization has suspended authenticates nothing there,
// self-only routes included (whoami, own sign-ins), not only the routes that need a grant.
// Solo is an account acme holds, so Solo signs in scoped to acme: a suspension there refuses
// that sign-in on every route, with or without the organization named. Ivan is a deployment
// account in two organizations, so his sign-in is account-wide: it is refused in the one that
// suspended him and keeps working in the other. Lifting the suspension gives the same sign-ins
// back.
func TestASuspendedPersonsSignInAnswers401OnEveryRoute(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.adminLogin()
	acme := h.createOrg(admin, "acme")
	globex := h.createOrg(admin, "globex")
	solo := h.onboardPassword(admin, acme, "solo@acme.test", auth.RoleEditor, "password-123")
	// A deployment account (not held by one organization) signs in account-wide, not scoped.
	ivan := h.createDeploymentUser(admin, "ivan@acme.test", "password-123")
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		for _, tenant := range []model.TenantID{acme, globex} {
			if _, err := as.Memberships().Create(ctx, model.Membership{UserID: ivan, TargetTenantID: tenant, Role: auth.RoleEditor}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	soloSignIn := h.login("solo@acme.test", "password-123")
	ivanSignIn := h.login("ivan@acme.test", "password-123")

	type call struct {
		who, signIn, path string
		hdr               map[string]string
	}
	selfOnly := []string{"/v1/auth/whoami", "/v1/auth/sessions"}
	var refused, kept []call
	for _, path := range selfOnly {
		refused = append(refused,
			call{"Solo", soloSignIn, path, nil},
			call{"Solo", soloSignIn, path, tenantHdr(acme)},
			call{"Ivan", ivanSignIn, path, tenantHdr(acme)})
		kept = append(kept,
			call{"Ivan", ivanSignIn, path, tenantHdr(globex)})
	}
	refused = append(refused,
		call{"Solo", soloSignIn, "/v1/members", tenantHdr(acme)}, // needs a grant
		call{"Ivan", ivanSignIn, "/v1/members", tenantHdr(acme)})
	kept = append(kept, call{"Ivan", ivanSignIn, "/v1/members", tenantHdr(globex)})

	before := map[int]int{}
	for i, c := range append(append([]call{}, refused...), kept...) {
		r := h.do(http.MethodGet, c.path, c.signIn, nil, c.hdr)
		if r.code == http.StatusUnauthorized {
			t.Fatalf("before any suspension: %s's sign-in on GET %s %v = 401 %s, want it authenticated", c.who, c.path, c.hdr, r.raw)
		}
		before[i] = r.code
	}

	for _, user := range []model.ID{solo, ivan} {
		if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
			_, err := as.TenantExclusions().Create(ctx, model.TenantExclusion{UserID: user, TargetTenantID: acme, Kind: model.ExclusionSuspend})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range refused {
		if r := h.do(http.MethodGet, c.path, c.signIn, nil, c.hdr); r.code != http.StatusUnauthorized {
			t.Errorf("suspended in acme: %s's sign-in on GET %s %v = %d %s, want 401", c.who, c.path, c.hdr, r.code, r.raw)
		}
	}
	for _, c := range kept {
		if r := h.do(http.MethodGet, c.path, c.signIn, nil, c.hdr); r.code == http.StatusUnauthorized {
			t.Errorf("suspended in acme only: %s's sign-in on GET %s %v = 401 %s, want it still authenticated in globex", c.who, c.path, c.hdr, r.raw)
		}
	}

	// Reactivation: the suspension rows go, and the same sign-ins answer as before.
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		rows, _, err := as.TenantExclusions().List(ctx, model.Query{})
		if err != nil {
			return err
		}
		for _, x := range rows {
			if x.Kind == model.ExclusionSuspend {
				if err := as.TenantExclusions().Delete(ctx, x.ID); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for i, c := range append(append([]call{}, refused...), kept...) {
		if r := h.do(http.MethodGet, c.path, c.signIn, nil, c.hdr); r.code != before[i] {
			t.Errorf("reactivated: %s's sign-in on GET %s %v = %d %s, want %d as before", c.who, c.path, c.hdr, r.code, r.raw, before[i])
		}
	}
}

// suspendIn writes the suspension the Business build's suspend writes.
func suspendIn(t *testing.T, h *harness, user model.ID, tenant model.TenantID) {
	t.Helper()
	ctx := context.Background()
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.TenantExclusions().Create(ctx, model.TenantExclusion{UserID: user, TargetTenantID: tenant, Kind: model.ExclusionSuspend})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// TestASuspendedSuperadminIsRefusedInTheSuspendingOrganization (dev review B1): a
// superadmin's sign-in and their superadmin token keep the system role, so neither is refused
// at authentication, but a request that names the organization that suspended the holder
// answers 401 for both. Another organization, and a request naming none, answer as before.
func TestASuspendedSuperadminIsRefusedInTheSuspendingOrganization(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.adminLogin()
	acme := h.createOrg(admin, "acme")
	globex := h.createOrg(admin, "globex")
	super, err := h.authr.Authenticate(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	superToken, _, err := h.authr.IssueToken(ctx, super, auth.TokenSpec{Name: "ops", Superadmin: true})
	if err != nil {
		t.Fatal(err)
	}
	credentials := map[string]string{"the superadmin's sign-in": admin, "the superadmin's token": superToken}
	whoami := func(token string, hdr map[string]string) resp {
		return h.do(http.MethodGet, "/v1/auth/whoami", token, nil, hdr)
	}
	for who, token := range credentials {
		if r := whoami(token, tenantHdr(acme)); r.code == http.StatusUnauthorized {
			t.Fatalf("before the suspension: %s on whoami in acme = 401 %s, want it authenticated", who, r.raw)
		}
	}

	suspendIn(t, h, super.UserID, acme)
	for who, token := range credentials {
		if r := whoami(token, tenantHdr(acme)); r.code != http.StatusUnauthorized {
			t.Errorf("suspended in acme: %s on whoami in acme = %d %s, want 401", who, r.code, r.raw)
		}
		if r := h.do(http.MethodGet, "/v1/members", token, nil, tenantHdr(acme)); r.code != http.StatusUnauthorized {
			t.Errorf("suspended in acme: %s on members in acme = %d %s, want 401", who, r.code, r.raw)
		}
		if r := whoami(token, tenantHdr(globex)); r.code == http.StatusUnauthorized {
			t.Errorf("suspended in acme only: %s on whoami in globex = 401 %s, want it authenticated", who, r.raw)
		}
		if r := whoami(token, nil); r.code == http.StatusUnauthorized {
			t.Errorf("suspended in acme only: %s on whoami naming no organization = 401 %s, want it authenticated", who, r.raw)
		}
	}
}

// TestAuthZenMCPClientOfASuspendedPersonIsDenied (dev review B2): an AuthZEN evaluation
// whose subject is an mcp_client resolved by the person's IdP external id is a request acting
// for that person. In the organization that suspended them it answers decision false, as the
// same person named by user id does; reactivation gives the decision back.
func TestAuthZenMCPClientOfASuspendedPersonIsDenied(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	editorID, _ := h.authzMember(admin, "ed@acme.io", "editorpass1", auth.RoleEditor, tenant)
	h.mutateUser(model.ID(editorID), func(u *model.User) { u.ExternalID = "idp-ed-42" })
	eval := func(typ, id string) resp {
		return h.do("POST", "/access/v1/evaluation", admin, map[string]any{
			"subject": map[string]any{"type": typ, "id": id}, "action": map[string]any{"name": "agent:write"},
			"resource": map[string]any{"type": "agent"},
		}, tenantHdr(tenant))
	}
	subjects := map[string][2]string{"the mcp_client": {auth.COAZSubjectMCPClient, "idp-ed-42"}, "the user": {"user", editorID}}
	for who, s := range subjects {
		if r := eval(s[0], s[1]); r.code != http.StatusOK || r.body["decision"] != true {
			t.Fatalf("before the suspension: %s agent:write = %d decision=%v, want 200/true", who, r.code, r.body["decision"])
		}
	}
	suspendIn(t, h, model.ID(editorID), tenant)
	for who, s := range subjects {
		if r := eval(s[0], s[1]); r.code != http.StatusOK || r.body["decision"] != false {
			t.Errorf("suspended: %s agent:write = %d decision=%v, want 200/false", who, r.code, r.body["decision"])
		}
	}
}
