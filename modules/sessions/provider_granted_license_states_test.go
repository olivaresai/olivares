// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Where the organization's providers are granted (Dependencies.ProvidersGranted), an
// organization's key that the administrators shared and assigned to nobody reaches its
// administrators only. The same stored key, read when the rule answers false (no
// license on the server: a store restored without its license, or a build that does
// not carry the rule), must keep refusing the people it was never given to: what was
// refused under the license stays refused.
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
	m.rt.ProfileAccess = &fakeProfileAccess{}

	key := h.doJSON("POST", "/v1/m/sessions/providers", admin, map[string]any{
		"kind": "anthropic", "display_name": "Larkspur Anthropic", "api_key": "sk-ant-fixture-0123456789",
		"organization": true,
	}, hdr)
	if key.code != http.StatusCreated {
		t.Fatalf("the organization's key = %d %s", key.code, key.raw)
	}
	if shared := h.doJSON("PATCH", "/v1/m/sessions/providers/"+key.body["provider_ref"].(string), admin, map[string]any{"shared": true}, hdr); shared.code != http.StatusOK {
		t.Fatalf("share the organization's key = %d %s", shared.code, shared.raw)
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
	launch := func() resp {
		return h.doJSON("POST", "/v1/m/sessions/runs", olivia, map[string]any{
			"transport": "stream-json", "permission_mode": "default", "isolation": "native",
			"provider_profile_ref": profileRef, "workspace_ref": folder,
		}, hdr)
	}

	if r := launch(); r.code != http.StatusForbidden {
		t.Fatalf("licensed: Olivia launches on the key nobody gave her = %d %s; want 403", r.code, r.raw)
	}
	granted = false
	if r := launch(); r.code != http.StatusForbidden {
		t.Errorf("without a license: Olivia launches on the key nobody gave her = %d %s; want 403, as with the license", r.code, r.raw)
	}
	if r := h.doJSON("GET", "/v1/m/sessions/provider-profiles/"+profileRef, olivia, nil, hdr); r.code != http.StatusNotFound {
		t.Errorf("without a license: Olivia reads the profile nobody gave her = %d; want 404, as with the license", r.code)
	}
}

// providerRuleFixture is the fixture of the test above: an organization's Anthropic key the
// administrator shared, a profile on it, and Olivia, an editor nobody gave it to.
type providerRuleFixture struct {
	h            *harness
	m            *Module
	tenant       model.TenantID
	hdr          map[string]string
	admin, olive string
	profileRef   string
	folder       string
	granted      bool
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
	f := &providerRuleFixture{h: h, m: m, granted: true}
	f.admin = h.adminLogin()
	f.tenant = h.createOrg(f.admin, org)
	f.hdr = tenantHdr(f.tenant)
	f.olive = h.userToken(f.admin, f.tenant, "olivia.hayes@larkspur.example", auth.RoleEditor)
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 2, true, nil }
	m.rt.ProvidersGranted = func() bool { return f.granted }
	m.rt.ProfileAccess = &fakeProfileAccess{}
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
	if shared := h.doJSON("PATCH", "/v1/m/sessions/providers/"+key.body["provider_ref"].(string), f.admin, map[string]any{"shared": true}, f.hdr); shared.code != http.StatusOK {
		t.Fatalf("share the organization's key = %d %s", shared.code, shared.raw)
	}
	onKey := h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.admin, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": key.body["provider_ref"].(string),
		"display_name": "On the key",
	}, f.hdr)
	if onKey.code != http.StatusCreated {
		t.Fatalf("a profile on the key = %d %s", onKey.code, onKey.raw)
	}
	f.profileRef = onKey.body["profile_ref"].(string)
	f.folder = registerTestWorkspace(t, m, f.tenant, t.TempDir())
	return f
}

// asBeforeTheFact removes the tenant's stored fact, as in a store an earlier release wrote:
// the fixture's setup ran under Business, which records it.
func (f *providerRuleFixture) asBeforeTheFact(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if err := f.h.st.Mutate(ctx, f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerAssignmentKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{Limit: 10})
		for _, row := range rows {
			if err == nil {
				err = repo.Delete(ctx, model.ID(row.String(model.ColID)))
			}
		}
		return err
	}); err != nil {
		t.Fatalf("remove the stored fact: %v", err)
	}
	f.m.providerFacts.set(f.tenant, false)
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

// Below Business a stored provider assignment keeps holding, and only an administrator of the
// organization lifts it: GET says what opens and to whom, POST with its confirmation lifts it
// and the audit log records it under that administrator. The organization's key is then
// reached as below Business (a key an administrator shared is everyone's). Under
// Business the lift is refused and the rule writes the fact again: Olivia is refused, and
// stays refused when the license goes once more.
func TestAnAdministratorLiftsTheStoredProviderAssignmentBelowBusiness(t *testing.T) {
	f := newProviderRuleFixture(t, "larkspur-lift")
	if r := f.launch(); r.code != http.StatusForbidden {
		t.Fatalf("under Business Olivia launches on the key nobody gave her = %d %s; want 403", r.code, r.raw)
	}
	if r := f.h.doJSON("GET", "/v1/m/sessions/restrictions/providers", f.admin, nil, f.hdr); r.code != http.StatusOK || r.body["edition_in_force"] != true {
		t.Errorf("under Business the provider restriction reads %d %s; want the edition in force", r.code, r.raw)
	}
	if r := f.lift(f.admin, true); r.code != http.StatusConflict || liftErrorCode(r) != codeEditionInForce {
		t.Errorf("under Business a lift = %d %s; want 409 %s", r.code, r.raw, codeEditionInForce)
	}

	f.granted = false
	if r := f.launch(); r.code != http.StatusForbidden {
		t.Fatalf("without a license Olivia launches on the key nobody gave her = %d %s; want 403", r.code, r.raw)
	}
	if r := f.h.doJSON("GET", "/v1/m/sessions/restrictions/providers", f.olive, nil, f.hdr); r.code != http.StatusForbidden {
		t.Errorf("Olivia (editor) reads the provider restriction = %d; want 403", r.code)
	}
	if r := f.lift(f.olive, true); r.code != http.StatusForbidden {
		t.Errorf("Olivia (editor) lifts the provider restriction = %d %s; want 403", r.code, r.raw)
	}
	preview := f.h.doJSON("GET", "/v1/m/sessions/restrictions/providers", f.admin, nil, f.hdr)
	if preview.code != http.StatusOK || preview.body["in_force"] != true || preview.body["edition"] != "business" || preview.body["edition_in_force"] != false {
		t.Fatalf("without a license the provider restriction reads %d %s; want in force, below Business", preview.code, preview.raw)
	}
	if got := openedTo(preview.body)[f.profileRef]; got["olivia.hayes@larkspur.example"] != "use" {
		t.Errorf("the lift opens the profile on the key to %v; want Olivia, to use", got)
	}
	if r := f.lift(f.admin, false); r.code != http.StatusBadRequest || liftErrorCode(r) != codeConfirmationRequired {
		t.Errorf("an unconfirmed lift = %d %s; want 400 %s", r.code, r.raw, codeConfirmationRequired)
	}
	if r := f.launch(); r.code != http.StatusForbidden {
		t.Fatalf("an unconfirmed lift opened the key to Olivia: %d", r.code)
	}
	if r := f.lift(f.admin, true); r.code != http.StatusOK || r.body["lifted"] != true {
		t.Fatalf("the administrator lifts the provider restriction = %d %s; want 200, lifted", r.code, r.raw)
	}
	if actors := auditedBy(t, f.h.st, f.tenant, "sessions.providers.lifted"); len(actors) != 1 || !strings.HasPrefix(actors[0], "user:") {
		t.Errorf("the audit log records the lift under %v; want one record under the administrator", actors)
	}
	if r := f.launch(); r.code != http.StatusCreated {
		t.Errorf("after the lift Olivia launches on the shared key = %d %s; want 201, as below Business", r.code, r.raw)
	}
	if r := f.lift(f.admin, true); r.code != http.StatusConflict || liftErrorCode(r) != codeNothingToLift {
		t.Errorf("a second lift = %d %s; want 409 %s", r.code, r.raw, codeNothingToLift)
	}

	// Business again: the rule applies and is stored again.
	f.granted = true
	if r := f.launch(); r.code != http.StatusForbidden {
		t.Errorf("under Business again Olivia launches = %d %s; want 403", r.code, r.raw)
	}
	f.granted = false
	if r := f.launch(); r.code != http.StatusForbidden {
		t.Errorf("once Business restored it, without a license Olivia launches = %d %s; want 403", r.code, r.raw)
	}
}

// A license that lapsed keeps the Business rule on (Dependencies.ProvidersGranted) while the
// edition is not in force (ProvidersEdition): the restriction holds, and the administrator
// may lift it, as after a trial that ended.
func TestALapsedLicenseKeepsProvidersGrantedAndTheAdministratorMayLiftIt(t *testing.T) {
	f := newProviderRuleFixture(t, "larkspur-lapse")
	edition := false
	f.m.rt.ProvidersEdition = func() bool { return edition }
	if r := f.launch(); r.code != http.StatusForbidden {
		t.Fatalf("under a lapsed license Olivia launches on the key nobody gave her = %d %s; want 403", r.code, r.raw)
	}
	if r := f.lift(f.admin, true); r.code != http.StatusOK || r.body["lifted"] != true {
		t.Fatalf("under a lapsed license the administrator lifts = %d %s; want 200", r.code, r.raw)
	}
	if r := f.launch(); r.code != http.StatusCreated {
		t.Errorf("after the lift under a lapsed license Olivia launches = %d %s; want 201", r.code, r.raw)
	}
	edition = true
	if r := f.launch(); r.code != http.StatusForbidden {
		t.Errorf("once the license is live again Olivia launches = %d %s; want 403", r.code, r.raw)
	}
}

// An existing store gets the fact at start (recordProviderAssignment): a tenant that holds a
// provider grant gets it whatever the license, and keeps the rule with no license; meeting
// the step twice writes one row; a tenant an administrator lifted keeps its lift. A tenant
// with no grant, started with no license, cannot be known: it gets nothing, and its shared key
// is reached as below Business.
func TestAnExistingStoreRecordsWhereProvidersAreAssignedAtStart(t *testing.T) {
	ctx := context.Background()
	f := newProviderRuleFixture(t, "larkspur-start")
	f.granted = false
	f.asBeforeTheFact(t)
	held := true
	f.m.rt.ProviderGrantsStored = func(context.Context, model.TenantID) (bool, error) { return held, nil }

	unknown := newProviderRuleFixture(t, "larkspur-unknown")
	unknown.granted = false
	unknown.asBeforeTheFact(t)
	unknown.m.rt.ProviderGrantsStored = func(context.Context, model.TenantID) (bool, error) { return false, nil }
	unknown.m.recordProviderAssignment(ctx)
	if r := unknown.launch(); r.code != http.StatusCreated {
		t.Errorf("a tenant with no grant, started with no license, Olivia launches on the shared key = %d %s; want 201 (it cannot be known)", r.code, r.raw)
	}

	f.m.recordProviderAssignment(ctx)
	f.m.recordProviderAssignment(ctx)
	if r := f.launch(); r.code != http.StatusForbidden {
		t.Fatalf("a tenant that holds a provider grant, no license: Olivia launches on the key nobody gave her = %d %s; want 403", r.code, r.raw)
	}
	rows := 0
	if err := f.h.st.View(ctx, f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerAssignmentKind)
		if err != nil {
			return err
		}
		list, _, err := repo.List(ctx, model.Query{Limit: 10})
		rows = len(list)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Errorf("the start met twice wrote %d rows; want 1", rows)
	}
	if r := f.lift(f.admin, true); r.code != http.StatusOK {
		t.Fatalf("the administrator lifts = %d %s", r.code, r.raw)
	}
	f.m.recordProviderAssignment(ctx)
	if r := f.launch(); r.code != http.StatusCreated {
		t.Errorf("after a lift and another start Olivia launches = %d %s; want 201 (the lift holds below the edition)", r.code, r.raw)
	}
}

// Another node memoized the tenant under Business; the license goes, an administrator lifts on
// this one, the license comes back. The first decision below the edition forgets the memo, so
// the edition's return writes the fact again, and a later lapse does not reopen the providers.
func TestTheEditionsReturnWritesTheFactAgainAfterALiftElsewhere(t *testing.T) {
	f := newProviderRuleFixture(t, "larkspur-memo")
	edition := true
	f.m.rt.ProvidersEdition = func() bool { return edition }
	if r := f.launch(); r.code != http.StatusForbidden {
		t.Fatalf("under Business Olivia launches on the key nobody gave her = %d %s; want 403", r.code, r.raw)
	}
	edition, f.granted = false, false
	if r := f.lift(f.admin, true); r.code != http.StatusOK || r.body["lifted"] != true {
		t.Fatalf("below the edition the administrator lifts = %d %s; want 200", r.code, r.raw)
	}
	// The memo another node kept from before the lift.
	f.m.providerFacts.set(f.tenant, true)
	if r := f.launch(); r.code != http.StatusCreated {
		t.Fatalf("after the lift Olivia launches = %d %s; want 201", r.code, r.raw)
	}
	edition, f.granted = true, true
	if r := f.launch(); r.code != http.StatusForbidden {
		t.Fatalf("under Business again Olivia launches = %d %s; want 403", r.code, r.raw)
	}
	edition, f.granted = false, false
	if r := f.launch(); r.code != http.StatusForbidden {
		t.Errorf("when the license goes again Olivia launches = %d %s; want 403: the edition's return wrote the fact again", r.code, r.raw)
	}
}
