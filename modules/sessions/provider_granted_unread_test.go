// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// Where the organization's providers are granted (Olivares AI Business), an assignment that
// cannot be read grants nothing and is said as the internal failure it is: 503 «provider
// profile assignment could not be read», as everywhere else, never «not assigned» (a 403 that
// sends the person to ask for access they may already have) and never the 404 a refusal
// hides behind. It holds for a key's profile (ownerAccess), for the key itself
// (grantedKey, requireRecordAccess) and for a subscription seat nobody owns (assignedSeat).
func TestAGrantedProviderWhoseAssignmentCannotBeReadIsA503(t *testing.T) {
	m := New(
		WithSessionWorkspaceRoot(t.TempDir()),
		WithRunner(&fakeRunner{}),
		WithCredentialSource(staticCred()),
		WithProviderSecretVault(newFakeVault()),
	)
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	acctHomeRoot(t, m)
	m.UseProfileHomesRoot(filepath.Join(t.TempDir(), "profile-homes"))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "larkspur-unread")
	hdr := tenantHdr(tenant)
	olivia := h.userToken(admin, tenant, "olivia.hayes@larkspur.example", auth.RoleEditor)
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 2, true, nil }

	key := h.doJSON("POST", "/v1/m/sessions/providers", admin, map[string]any{
		"kind": "anthropic", "display_name": "Larkspur Anthropic", "api_key": "sk-ant-fixture-0123456789", "organization": true, "shared": false,
	}, hdr)
	if key.code != http.StatusCreated {
		t.Fatalf("the organization's key = %d %s", key.code, key.raw)
	}
	keyRef := key.body["provider_ref"].(string)
	onKey := h.doJSON("POST", "/v1/m/sessions/provider-profiles", admin, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": keyRef, "display_name": "On the key",
	}, hdr)
	if onKey.code != http.StatusCreated {
		t.Fatalf("a profile on the key = %d %s", onKey.code, onKey.raw)
	}
	profileRef := onKey.body["profile_ref"].(string)
	seat := h.doJSON("POST", "/v1/m/sessions/provider-accounts", admin, map[string]any{"driver": "claude", "name": "seat-one"}, hdr)
	if seat.code != http.StatusCreated {
		t.Fatalf("a subscription seat nobody owns = %d %s", seat.code, seat.raw)
	}
	seatRef := seat.body["account_ref"].(string)
	folder := registerTestWorkspace(t, m, tenant, t.TempDir())

	m.rt.ProvidersGranted = func() bool { return true }
	access := &fakeProfileAccess{}
	m.rt.ProfileAccess = access
	launch := func() resp {
		return h.doJSON("POST", "/v1/m/sessions/runs", olivia, map[string]any{
			"transport": "stream-json", "permission_mode": "default", "isolation": "native",
			"provider_profile_ref": profileRef, "workspace_ref": folder,
		}, hdr)
	}

	// Read, and assigned to nobody: refused as not assigned, and hidden.
	if r := launch(); r.code != http.StatusForbidden {
		t.Fatalf("a launch on a key nobody assigned them = %d %s, want 403", r.code, r.raw)
	}
	for _, path := range []string{"provider-profiles/" + profileRef, "providers/" + keyRef, "provider-profiles/" + seatRef} {
		if r := h.doJSON("GET", "/v1/m/sessions/"+path, olivia, nil, hdr); r.code != http.StatusNotFound {
			t.Errorf("GET %s, assigned to nobody = %d %s, want 404", path, r.code, r.raw)
		}
	}

	// Unreadable: the failure, everywhere.
	access.setErr(errors.New("assignment store unavailable"))
	if r := launch(); r.code != http.StatusServiceUnavailable {
		t.Errorf("a launch whose assignment could not be read = %d %s, want 503", r.code, r.raw)
	}
	for _, path := range []string{"provider-profiles/" + profileRef, "providers/" + keyRef, "provider-profiles/" + seatRef, "provider-profiles"} {
		if r := h.doJSON("GET", "/v1/m/sessions/"+path, olivia, nil, hdr); r.code != http.StatusServiceUnavailable {
			t.Errorf("GET %s with an unreadable assignment = %d %s, want 503 (never 403, never 404)", path, r.code, r.raw)
		}
	}
}
