// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// accountClaimBeforeWrite runs claim once, just before the next write transaction:
// a person's claim committed between a route's decision and its write.
type accountClaimBeforeWrite struct {
	api.ModuleData
	claim func()
}

func (d *accountClaimBeforeWrite) Mutate(ctx context.Context, tenant model.TenantID, write func(store.Scope) error) error {
	if d.claim != nil {
		claim := d.claim
		d.claim = nil
		claim()
	}
	return d.ModuleData.Mutate(ctx, tenant, write)
}

// ownerlessLogin is a stored tool login nobody owns yet, in the server's account home:
// the kind of login a person can claim as their own.
func ownerlessLogin(t *testing.T, m *Module, tenant model.TenantID) ProviderAccount {
	t.Helper()
	a, err := m.CreateProviderAccount(context.Background(), auth.Principal{}, tenant, CreateProviderAccountInput{Driver: acctHomeDriver, Name: "team-login"})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// The metadata route decides on the owner it reads before its write. A claim committed between
// that decision and the write makes the account another person's own: the administrator's
// rename is refused, the row and the audit are unchanged, and the owner can still relabel it.
func TestAccountMetadataChecksTheCurrentOwnerWhenWriting(t *testing.T) {
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "account-owner")
	owner := h.userToken(root, tenant, "holder@fixture.invalid", auth.RoleAdmin)
	p, err := auth.NewAuthenticator(h.st, nil).Authenticate(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	const base = "/v1/m/sessions/provider-accounts/"
	profile := ownerlessLogin(t, m, tenant)
	path := base + profile.Ref
	hdr := tenantHdr(tenant)
	data := m.Data
	defer func() { m.Data = data }()
	m.Data = &accountClaimBeforeWrite{ModuleData: data, claim: func() {
		got := h.doJSON("POST", path+"/claim", owner, map[string]any{}, hdr)
		if got.code != http.StatusOK || got.body["owner_id"] != p.UserID.String() {
			t.Fatalf("claiming the account before the metadata write returned %d", got.code)
		}
	}}
	n := len(acctAuditsOf(t, m, tenant, "sessions.provider_account.metadata_updated"))
	body := map[string]any{"display_name": "New label"}
	got := h.doJSON("PATCH", path, root, body, hdr)
	row := acctRow(t, m, tenant, profile.Ref)
	if got.code != http.StatusForbidden || row.String(colPPOwnerRef) != p.UserID.String() ||
		row.String(colPPDisplayName) == "New label" || len(acctAuditsOf(t, m, tenant, "sessions.provider_account.metadata_updated")) != n {
		t.Fatalf("account changed after a different person claimed it, status %d", got.code)
	}
	m.Data = data
	if got = h.doJSON("PATCH", path, owner, body, hdr); got.code != http.StatusOK || got.body["display_name"] != "New label" {
		t.Fatalf("owner's update returned %d", got.code)
	}
}

// The profile PATCH decides on the owner it reads before its write. A claim committed between
// that decision and the write makes the profile another person's own login: the earlier
// editor's change is refused as a profile it cannot reach, the new owner's profile keeps its
// configuration, and the new owner can still change it.
func TestProfilePatchRechecksTheOwnerWhenWriting(t *testing.T) {
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "profile-owner")
	owner := h.userToken(root, tenant, "holder@fixture.invalid", auth.RoleAdmin)
	person, err := auth.NewAuthenticator(h.st, nil).Authenticate(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	hdr := tenantHdr(tenant)
	profile := ownerlessLogin(t, m, tenant)
	account := "/v1/m/sessions/provider-accounts/" + profile.Ref
	path := "/v1/m/sessions/provider-profiles/" + profile.Ref
	if got := h.doJSON("PATCH", path, root, map[string]any{"display_name": "Before"}, hdr); got.code != http.StatusOK {
		t.Fatalf("editing the unclaimed profile returned %d", got.code)
	}
	data := m.Data
	defer func() { m.Data = data }()
	m.Data = &accountClaimBeforeWrite{ModuleData: data, claim: func() {
		got := h.doJSON("POST", account+"/claim", owner, map[string]any{}, hdr)
		if got.code != http.StatusOK || got.body["owner_id"] != person.UserID.String() {
			t.Fatalf("claiming the profile before the edit's write returned %d", got.code)
		}
	}}
	got := h.doJSON("PATCH", path, root, map[string]any{"display_name": "Changed by the previous editor"}, hdr)
	row := acctRow(t, m, tenant, profile.Ref)
	if got.code != http.StatusNotFound || row.String(colPPOwnerRef) != person.UserID.String() || row.String(colPPDisplayName) != "Before" {
		t.Fatalf("edit after another person's claim returned %d, owner %q, display name %q", got.code, row.String(colPPOwnerRef), row.String(colPPDisplayName))
	}
	m.Data = data
	if got := h.doJSON("PATCH", path, root, map[string]any{"display_name": "Again"}, hdr); got.code != http.StatusNotFound {
		t.Fatalf("the previous editor's next edit returned %d, want 404", got.code)
	}
	if got := h.doJSON("PATCH", path, owner, map[string]any{"display_name": "Mine"}, hdr); got.code != http.StatusOK || got.body["display_name"] != "Mine" {
		t.Fatalf("the owner's edit returned %d", got.code)
	}
}
