// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// An unshared organization key (shared=false) or a shared key restricted by a stored binding
// stays closed to people it was never assigned to across every license state (Business live,
// license removed, or a build without the license): stored bindings and unshared keys never
// open silently when a license changes.
func TestAnOrganizationsProviderNobodyWasGivenStaysClosedWithoutALicense(t *testing.T) {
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
	tenant := h.createOrg(admin, "larkspur-providers")
	hdr := tenantHdr(tenant)
	olivia := h.userToken(admin, tenant, "olivia.hayes@larkspur.example", auth.RoleEditor)
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 2, true, nil }
	granted := true
	m.rt.ProvidersGranted = func() bool { return granted }
	access := &scopedBindingAccess{}
	m.rt.ProfileAccess = access

	key := h.doJSON("POST", "/v1/m/sessions/providers", admin, map[string]any{
		"kind": "anthropic", "display_name": "Larkspur Anthropic", "api_key": "sk-ant-fixture-0123456789",
		"organization": true, "shared": false,
	}, hdr)
	if key.code != http.StatusCreated {
		t.Fatalf("the organization's key = %d %s", key.code, key.raw)
	}
	onKey := h.doJSON("POST", "/v1/m/sessions/provider-profiles", admin, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": key.body["provider_ref"].(string),
		"display_name": "On the key",
	}, hdr)
	if onKey.code != http.StatusCreated {
		t.Fatalf("a profile on the key = %d %s", onKey.code, onKey.raw)
	}
	profileRef := onKey.body["profile_ref"].(string)
	folder := registerTestWorkspace(t, m, tenant, t.TempDir())
	launch := func(ref string) resp {
		return h.doJSON("POST", "/v1/m/sessions/runs", olivia, map[string]any{
			"transport": "stream-json", "permission_mode": "default", "isolation": "native",
			"provider_profile_ref": ref, "workspace_ref": folder,
		}, hdr)
	}

	// Unshared key: closed with Business live AND after the license is removed.
	if r := launch(profileRef); r.code != http.StatusForbidden {
		t.Fatalf("licensed: Olivia launches on unshared key = %d %s; want 403", r.code, r.raw)
	}
	// Shared key restricted by an allow binding to another person: closed with Business live AND without a license.
	boundKey := h.doJSON("POST", "/v1/m/sessions/providers", admin, map[string]any{
		"kind": "anthropic", "display_name": "Bound Shared Key", "api_key": "sk-ant-fixture-0123456789",
		"organization": true,
	}, hdr)
	if boundKey.code != http.StatusCreated {
		t.Fatalf("bound key = %d %s", boundKey.code, boundKey.raw)
	}
	boundRef := boundKey.body["provider_ref"].(string)
	access.allow(boundRef, model.NewID())
	boundProf := h.doJSON("POST", "/v1/m/sessions/provider-profiles", admin, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": boundRef,
		"display_name": "On bound key",
	}, hdr).body["profile_ref"].(string)

	if r := launch(boundProf); r.code != http.StatusForbidden {
		t.Fatalf("licensed: Olivia launches on bound shared key = %d %s; want 403", r.code, r.raw)
	}
	granted = false
	for name, ref := range map[string]string{"unshared": profileRef, "bound shared": boundProf} {
		if r := launch(ref); r.code != http.StatusForbidden {
			t.Errorf("without a license: Olivia launches on %s key = %d %s; want 403", name, r.code, r.raw)
		}
		if r := h.doJSON("GET", "/v1/m/sessions/provider-profiles/"+ref, olivia, nil, hdr); r.code != http.StatusNotFound {
			t.Errorf("without a license: Olivia reads %s profile = %d; want 404", name, r.code)
		}
	}
}

type providerRuleFixture struct {
	h          *harness
	m          *Module
	tenant     model.TenantID
	hdr        map[string]string
	admin      string
	olive      string
	keyRef     string
	profileRef string
	folder     string
	granted    bool
	access     *scopedBindingAccess
}

func newProviderRuleFixture(t *testing.T, org string) *providerRuleFixture {
	t.Helper()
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
	f := &providerRuleFixture{h: h, m: m, granted: true, access: &scopedBindingAccess{}}
	f.admin = h.adminLogin()
	f.tenant = h.createOrg(f.admin, org)
	f.hdr = tenantHdr(f.tenant)
	f.olive = h.userToken(f.admin, f.tenant, "olivia.hayes@larkspur.example", auth.RoleEditor)
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 2, true, nil }
	m.rt.ProvidersGranted = func() bool { return f.granted }
	m.rt.ProfileAccess = f.access
	authr := auth.NewAuthenticator(h.st, nil)
	m.rt.TenantPeople = func(ctx context.Context, tenant model.TenantID) ([]auth.Person, error) {
		return authr.TenantPeople(ctx, tenant, auth.AAL3)
	}
	m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{f.tenant}, nil }
	key := h.doJSON("POST", "/v1/m/sessions/providers", f.admin, map[string]any{
		"kind": "anthropic", "display_name": "Larkspur Anthropic", "api_key": "sk-ant-fixture-0123456789",
		"organization": true,
	}, f.hdr)
	if key.code != http.StatusCreated {
		t.Fatalf("the organization's key = %d %s", key.code, key.raw)
	}
	f.keyRef = key.body["provider_ref"].(string)
	onKey := h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.admin, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": f.keyRef,
		"display_name": "On the key",
	}, f.hdr)
	if onKey.code != http.StatusCreated {
		t.Fatalf("a profile on the key = %d %s", onKey.code, onKey.raw)
	}
	f.profileRef = onKey.body["profile_ref"].(string)
	f.folder = registerTestWorkspace(t, m, f.tenant, t.TempDir())
	return f
}

func (f *providerRuleFixture) launch() resp {
	return f.h.doJSON("POST", "/v1/m/sessions/runs", f.olive, map[string]any{
		"transport": "stream-json", "permission_mode": "default", "isolation": "native",
		"provider_profile_ref": f.profileRef, "workspace_ref": f.folder,
	}, f.hdr)
}

func (f *providerRuleFixture) lift(token string, confirm bool) resp {
	return f.h.doJSON("POST", "/v1/m/sessions/restrictions/providers/lift", token, map[string]any{"confirm": confirm}, f.hdr)
}

func liftErrorCode(r resp) string {
	e, _ := r.body["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

// Legacy 1.0.x sessions_provider_assignment rows no longer close shared unassigned keys
// (per-key bindings replaced the blanket tenant row). The preview and lift routes stay
// answering without breaking the API contract: GET returns in_force=false with opens=[],
// non-admins are refused (403), unconfirmed lift is refused (400), lifting a legacy row
// succeeds (200 lifted=true) and records sessions.providers.lifted in the audit log, and
// lifting again returns 409 nothing_to_lift.
func TestAnAdministratorLiftsTheStoredProviderAssignmentBelowBusiness(t *testing.T) {
	f := newProviderRuleFixture(t, "larkspur-lift")
	// Seed a legacy 1.0.5 row.
	if err := f.m.writeProviderAssignment(t.Context(), f.tenant, "edition"); err != nil {
		t.Fatalf("seed legacy row: %v", err)
	}
	// Shared unassigned key stays open despite the legacy row (even under Business).
	if r := f.launch(); r.code != http.StatusCreated {
		t.Fatalf("shared unassigned key with legacy row = %d %s; want 201", r.code, r.raw)
	}
	if r := f.h.doJSON("GET", "/v1/m/sessions/restrictions/providers", f.admin, nil, f.hdr); r.code != http.StatusOK || r.body["edition_in_force"] != true || r.body["in_force"] != false {
		t.Errorf("under Business GET restrictions/providers = %d %s; want edition_in_force=true in_force=false", r.code, r.raw)
	}

	f.granted = false
	if r := f.h.doJSON("GET", "/v1/m/sessions/restrictions/providers", f.olive, nil, f.hdr); r.code != http.StatusForbidden {
		t.Errorf("Olivia (editor) reads the provider restriction = %d; want 403", r.code)
	}
	if r := f.lift(f.olive, true); r.code != http.StatusForbidden {
		t.Errorf("Olivia (editor) lifts the provider restriction = %d %s; want 403", r.code, r.raw)
	}
	preview := f.h.doJSON("GET", "/v1/m/sessions/restrictions/providers", f.admin, nil, f.hdr)
	if preview.code != http.StatusOK || preview.body["in_force"] != false || preview.body["edition"] != "business" || preview.body["edition_in_force"] != false {
		t.Fatalf("without a license GET restrictions/providers = %d %s; want in_force=false, edition_in_force=false", preview.code, preview.raw)
	}
	if opens, _ := preview.body["opens"].([]any); len(opens) != 0 {
		t.Errorf("legacy row preview opens = %v; want []", opens)
	}
	if r := f.lift(f.admin, false); r.code != http.StatusBadRequest || liftErrorCode(r) != codeConfirmationRequired {
		t.Errorf("an unconfirmed lift = %d %s; want 400 %s", r.code, r.raw, codeConfirmationRequired)
	}
	if r := f.lift(f.admin, true); r.code != http.StatusOK || r.body["lifted"] != true {
		t.Fatalf("the administrator lifts the legacy row = %d %s; want 200, lifted", r.code, r.raw)
	}
	if actors := auditedBy(t, f.h.st, f.tenant, "sessions.providers.lifted"); len(actors) != 1 || !strings.HasPrefix(actors[0], "user:") {
		t.Errorf("the audit log records the lift under %v; want one record under the administrator", actors)
	}
	if r := f.lift(f.admin, true); r.code != http.StatusConflict || liftErrorCode(r) != codeNothingToLift {
		t.Errorf("a second lift = %d %s; want 409 %s", r.code, r.raw, codeNothingToLift)
	}
	// Returning to Business never writes the legacy row again.
	f.granted = true
	if r := f.launch(); r.code != http.StatusCreated {
		t.Errorf("returning to Business on shared unassigned key = %d %s; want 201", r.code, r.raw)
	}
	if state, err := f.m.providerAssignmentState(t.Context(), f.tenant); err != nil || state != providersLifted {
		t.Errorf("state after returning to Business = %v, %v; want providersLifted (never rewritten)", state, err)
	}
}

// Without a license the edition shares no organization key, so one nobody shared refuses a member
// with the edition that would share it. That refusal is about the key alone: the administrator
// still reads what is stored, and the member starts nothing on that key.
func TestAnUnsharedKeyNeverClosesTheStoredRestrictionsWithoutALicense(t *testing.T) {
	f := newProviderRuleFixture(t, "larkspur-unshared")
	unshared := mustCreateRecord(t, f.m, f.tenant, anthropicInput("Larkspur finance"))
	kept := mustCreateProfile(t, f.m, f.tenant, CreateProfileInput{
		Driver: "claude", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: unshared.Ref,
	})
	f.granted = false
	f.m.rt.OrganizationKeys = func() error {
		return api.EditionRouteRefusal(license.EditionCommunity, http.MethodPost, "/v1/m/sessions/provider-accounts")
	}
	if r := f.h.doJSON("GET", "/v1/m/sessions/restrictions", f.admin, nil, f.hdr); r.code != http.StatusOK || !strings.Contains(r.raw, `"restriction":"providers"`) {
		t.Errorf("without a license the administrator reads the stored restrictions = %d %s; want 200 with the providers", r.code, r.raw)
	}
	if r := f.h.doJSON("GET", "/v1/m/sessions/restrictions/providers", f.admin, nil, f.hdr); r.code != http.StatusOK || r.body["in_force"] != false {
		t.Errorf("without a license the provider restriction = %d %s; want 200, not in force: each key holds its own", r.code, r.raw)
	}
	f.profileRef = kept.Ref
	if r := f.launch(); r.code != http.StatusForbidden {
		t.Errorf("without a license Olivia launches on the unshared key = %d %s; want 403", r.code, r.raw)
	}
}

// First-start upgrade visibility audit: at the first start after upgrading, for each tenant
// that holds active shared organization keys with no allow bindings, the engine writes ONE
// audit record naming count and provider_refs (never key material), skips keys that are
// unshared or restricted by an allow binding, and does not duplicate the audit entry on
// subsequent restarts.
func TestFirstStartAuditsOpenSharedProvidersOncePerTenant(t *testing.T) {
	ctx := context.Background()
	f := newProviderRuleFixture(t, "larkspur-start-audit")
	// Add a second shared key with an allow binding (should NOT be listed) and an unshared key (should NOT be listed).
	boundKey := f.h.doJSON("POST", "/v1/m/sessions/providers", f.admin, map[string]any{
		"kind": "openai", "display_name": "Bound Key", "api_key": "sk-ant-fixture-bound-00000000", "organization": true,
	}, f.hdr).body["provider_ref"].(string)
	f.access.allow(boundKey, model.NewID())
	unsharedKey := f.h.doJSON("POST", "/v1/m/sessions/providers", f.admin, map[string]any{
		"kind": "xai", "display_name": "Closed Key", "api_key": "sk-ant-fixture-closed-00000000", "organization": true, "shared": false,
	}, f.hdr).body["provider_ref"].(string)

	f.m.adoptPerKeySharingOnStart(ctx)
	f.m.adoptPerKeySharingOnStart(ctx) // idempotent on second start

	var events []map[string]any
	if err := f.h.st.View(ctx, f.tenant, func(sc store.Scope) error {
		cw, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatalf("audit store does not implement CanonicalWalker")
		}
		return cw.WalkCanonical(ctx, 1, func(ev model.AuditEvent, metaCanonical string, _ []byte) error {
			if ev.Action == actionSharedProvidersOpenOnStart {
				var meta map[string]any
				if err := json.Unmarshal([]byte(metaCanonical), &meta); err != nil {
					return err
				}
				events = append(events, meta)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("startup audit events = %d, want 1", len(events))
	}
	meta := events[0]
	if gotCount := meta["count"]; gotCount != float64(1) && gotCount != 1 {
		t.Errorf("audit count = %v, want 1", gotCount)
	}
	var refs []string
	switch v := meta["provider_refs"].(type) {
	case []string:
		refs = v
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				refs = append(refs, s)
			}
		}
	}
	if !slices.Equal(refs, []string{f.keyRef}) {
		t.Errorf("audit provider_refs = %v, want [%s] (excluding bound %s and unshared %s)", refs, f.keyRef, boundKey, unsharedKey)
	}
}
