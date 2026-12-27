// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// scopedBindingAccess mirrors modules/sourcescope's ProfileAccess semantics for
// unbound, allow-bound, and forbid-bound sources (profiles, provider keys, and tools):
//   - An unbound source returns MayUse=true, Limited=false, Assigned=false.
//   - A source with allow bindings returns MayUse=true and Assigned=true only for
//     its allow-bound users (unless also forbidden).
//   - A forbid binding refuses that user regardless of allow bindings.
type scopedBindingAccess struct {
	mu     sync.Mutex
	allows map[string]map[model.ID]bool // source key -> allowed user IDs
	forbid map[string]map[model.ID]bool // source key -> forbidden user IDs
}

func newScopedBindingAccess() *scopedBindingAccess {
	return &scopedBindingAccess{
		allows: map[string]map[model.ID]bool{},
		forbid: map[string]map[model.ID]bool{},
	}
}

func (a *scopedBindingAccess) allow(source string, users ...model.ID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.allows == nil {
		a.allows = map[string]map[model.ID]bool{}
	}
	if a.allows[source] == nil {
		a.allows[source] = map[model.ID]bool{}
	}
	for _, u := range users {
		a.allows[source][u] = true
	}
}

func (a *scopedBindingAccess) revokeAllows(source string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.allows, source)
}

func (a *scopedBindingAccess) deny(source string, users ...model.ID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.forbid == nil {
		a.forbid = map[string]map[model.ID]bool{}
	}
	if a.forbid[source] == nil {
		a.forbid[source] = map[model.ID]bool{}
	}
	for _, u := range users {
		a.forbid[source][u] = true
	}
}

func (a *scopedBindingAccess) mayUseSource(tenant model.TenantID, source string, p auth.Principal) bool {
	if source == "" {
		return true
	}
	if a.forbid[source][p.UserID] {
		return false
	}
	if allowed := a.allows[source]; len(allowed) > 0 {
		if allowed[p.UserID] {
			return true
		}
		// Match sourcescope: unconfined tenant administrators reach allow-bound sources
		// (forbid above still applies), while an empty unprivileged principal is refused.
		if _, confined := p.ConfinedWorkspaceIn(tenant); !confined && !p.UserID.IsZero() {
			if p.Superadmin {
				return true
			}
			if role, ok := p.RoleIn(tenant); ok && (role == auth.RoleAdmin || role == auth.RoleOwner) {
				return true
			}
		}
		return false
	}
	return true
}

func (a *scopedBindingAccess) MayUse(_ context.Context, tenant model.TenantID, p auth.Principal, profileRef, driver string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if driver != "" && !a.mayUseSource(tenant, "tool:"+driver, p) {
		return false, nil
	}
	if profileRef != "" && !a.mayUseSource(tenant, profileRef, p) {
		return false, nil
	}
	return true, nil
}

func (a *scopedBindingAccess) Limited(_ context.Context, _ model.TenantID, _ auth.Principal, profileRef, driver string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	check := func(s string) bool {
		return s != "" && (len(a.allows[s]) > 0 || len(a.forbid[s]) > 0)
	}
	return check(profileRef) || check("tool:"+driver), nil
}

func (a *scopedBindingAccess) Forbidden(_ context.Context, _ model.TenantID, p auth.Principal, profileRef string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.forbid[profileRef][p.UserID], nil
}

func (a *scopedBindingAccess) Assigned(_ context.Context, _ model.TenantID, p auth.Principal, profileRef string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.forbid[profileRef][p.UserID] {
		return false, nil
	}
	return a.allows[profileRef][p.UserID], nil
}

func (a *scopedBindingAccess) AssignedTool(ctx context.Context, tenant model.TenantID, p auth.Principal, driver string) (bool, error) {
	return a.Assigned(ctx, tenant, p, "tool:"+driver)
}

type editionProviderFixture struct {
	t      *testing.T
	h      *harness
	m      *Module
	runner *fakeRunner
	access *scopedBindingAccess
	tenant model.TenantID
	hdr    map[string]string
	folder string

	owner, luka, clara, mia string
	lukaID, claraID, miaID  model.ID

	orgKeysErr   error
	businessLive bool
}

func newEditionProviderFixture(t *testing.T, org string) *editionProviderFixture {
	t.Helper()
	runner := &fakeRunner{}
	m := New(
		WithSessionWorkspaceRoot(t.TempDir()),
		WithRunner(runner),
		WithCredentialSource(staticCred()),
		WithProviderSecretVault(newFakeVault()),
	)
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.UseProfileHomesRoot(filepath.Join(t.TempDir(), "profile-homes"))
	m.UseToolLoginsRoot(filepath.Join(t.TempDir(), "tool-logins"))
	acctHomeRoot(t, m)
	m.ToolLogin = func(context.Context, model.TenantID, string) (bool, bool, error) { return true, false, nil }
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, false, nil }

	h := newHarness(t, m)
	access := newScopedBindingAccess()
	f := &editionProviderFixture{
		t:      t,
		h:      h,
		m:      m,
		runner: runner,
		access: access,
	}
	f.owner = h.adminLogin()
	f.tenant = h.createOrg(f.owner, org)
	f.hdr = tenantHdr(f.tenant)
	f.luka = h.userToken(f.owner, f.tenant, "luka@acme.example", auth.RoleEditor)
	f.clara = h.userToken(f.owner, f.tenant, "clara@acme.example", auth.RoleEditor)
	f.mia = h.userToken(f.owner, f.tenant, "mia@acme.example", auth.RoleViewer)

	authr := auth.NewAuthenticator(h.st, nil)
	mustID := func(tok string) model.ID {
		p, err := authr.Authenticate(t.Context(), tok)
		if err != nil || p.UserID.IsZero() {
			t.Fatalf("authenticate fixture user: %v", err)
		}
		return p.UserID
	}
	f.lukaID = mustID(f.luka)
	f.claraID = mustID(f.clara)
	f.miaID = mustID(f.mia)

	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 4, true, nil }
	m.rt.ProfileAccess = access
	m.rt.OrganizationKeys = func() error { return f.orgKeysErr }
	m.rt.ProvidersEdition = func() bool { return f.businessLive }
	m.rt.TenantPeople = func(ctx context.Context, tenant model.TenantID) ([]auth.Person, error) {
		return authr.TenantPeople(ctx, tenant, auth.AAL3)
	}
	m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{f.tenant}, nil }
	f.folder = registerTestWorkspace(t, m, f.tenant, t.TempDir())
	return f
}

func (f *editionProviderFixture) setCommunity() {
	f.orgKeysErr = api.EditionRouteRefusal(license.EditionCommunity, http.MethodPost, "/v1/m/sessions/provider-accounts")
	f.businessLive = false
}

func (f *editionProviderFixture) setEngineer() {
	f.orgKeysErr = nil
	f.businessLive = false
}

func (f *editionProviderFixture) setBusiness() {
	f.orgKeysErr = nil
	f.businessLive = true
}

func (f *editionProviderFixture) listProfileRefs(tok string) []string {
	f.t.Helper()
	r := f.h.do("GET", "/v1/m/sessions/provider-profiles", tok, f.hdr)
	if r.code != http.StatusOK {
		f.t.Fatalf("GET /v1/m/sessions/provider-profiles = %d %s, want 200", r.code, r.raw)
	}
	var refs []string
	for _, it := range r.body["items"].([]any) {
		refs = append(refs, it.(map[string]any)["profile_ref"].(string))
	}
	return refs
}

func (f *editionProviderFixture) listProviderRefs(tok string) []string {
	f.t.Helper()
	r := f.h.do("GET", "/v1/m/sessions/providers", tok, f.hdr)
	if r.code != http.StatusOK {
		f.t.Fatalf("GET /v1/m/sessions/providers = %d %s, want 200", r.code, r.raw)
	}
	var refs []string
	for _, it := range r.body["items"].([]any) {
		refs = append(refs, it.(map[string]any)["provider_ref"].(string))
	}
	return refs
}

func (f *editionProviderFixture) launch(tok, profileRef string) resp {
	body := map[string]any{
		"transport":       "stream-json",
		"permission_mode": "default",
		"isolation":       "native",
		"workspace_ref":   f.folder,
	}
	if profileRef != "" {
		body["provider_profile_ref"] = profileRef
	}
	return f.h.doJSON("POST", "/v1/m/sessions/runs", tok, body, f.hdr)
}

func createOrgKeyAndProfile(t *testing.T, f *editionProviderFixture, name, driver, kind string) (string, string) {
	t.Helper()
	kr := f.h.doJSON("POST", "/v1/m/sessions/providers", f.owner, map[string]any{
		"kind": kind, "display_name": name, "api_key": testProviderKey, "organization": true,
	}, f.hdr)
	if kr.code != http.StatusCreated {
		t.Fatalf("create %s = %d %s", name, kr.code, kr.raw)
	}
	keyRef := kr.body["provider_ref"].(string)
	pr := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.owner, map[string]any{
		"driver": driver, "display_name": name + " profile", "auth_source": AuthSourceManagedInjection, "provider_record_ref": keyRef,
	}, f.hdr)
	if pr.code != http.StatusCreated {
		t.Fatalf("create profile %s = %d %s", name, pr.code, pr.raw)
	}
	return keyRef, pr.body["profile_ref"].(string)
}

// TestEngineerSharedProviderOpenAcrossEditionsAndStates verifies the complete pure per-key
// matrix across Community, Engineer, Business, downgrades, upgrades, and suspended people:
//   - Community: creating an organization provider is refused (403 edition_required naming
//     Olivares AI Engineer); a legacy ownerless key stays admin-only; a person's own key is private.
//   - Engineer -> Community downgrade: a previously shared organization key returns 403
//     edition_required naming Olivares AI Engineer to non-admins; admins still read, use, and
//     revoke; renewing back to Engineer reopens it automatically.
//   - Engineer: organization:true creates shared=true open immediately; optional "shared":false
//     creates closed atomically; personal "shared":true refused 409; internal shared=NULL stays
//     admin-only; explicitly unsharing closes with a 403 that never mentions "department admin";
//     personal key stays private.
//   - Business (pure per-key rule): shared=true unassigned keys are open; assigning key A
//     restricts ONLY key A while key B stays open; assigning an AI tool never closes a provider
//     key; forbid is absolute; shared=false/NULL stays closed except explicit assignees; 403 on
//     Business names "department admin or owner".
//   - Business -> Engineer downgrade & legacy 1.0.x row: stored per-key allow/forbid bindings
//     keep applying directly from the store; legacy tenant-wide row no longer overrides shared=true
//     unassigned keys; GET /restrictions/providers reports in_force=false, opens=[]; POST /lift
//     clears a legacy row and audits sessions.providers.lifted, returning 409 nothing_to_lift when
//     no legacy row exists.
//   - Startup upgrade visibility: adoptPerKeySharingOnStart writes one audit record
//     (sessions.providers.shared_open_on_start) per tenant naming count and provider_refs of open
//     shared unassigned keys (excluding assigned/unshared keys, no key material).
//   - Suspended person: refused on resolve, list, read, and launch even on an open Engineer key.
func TestEngineerSharedProviderOpenAcrossEditionsAndStates(t *testing.T) {
	t.Run("community stays unchanged", func(t *testing.T) {
		f := newEditionProviderFixture(t, "comm-org")
		f.setCommunity()

		create := f.h.doJSON("POST", "/v1/m/sessions/providers", f.owner, map[string]any{
			"kind": "anthropic", "display_name": "Org key", "api_key": testProviderKey, "organization": true,
		}, f.hdr)
		if create.code != http.StatusForbidden || !strings.Contains(create.raw, "edition_required") {
			t.Fatalf("Community POST organization provider = %d %s, want 403 edition_required", create.code, create.raw)
		}

		// A legacy ownerless key (shared=NULL) stays admin-only on Community and names Engineer,
		// never "department admin".
		legacy := mustCreateRecord(t, f.m, f.tenant, anthropicInput("Legacy ownerless"))
		prof := mustCreateProfile(t, f.m, f.tenant, CreateProfileInput{
			Driver: "claude", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: legacy.Ref, DisplayName: "Legacy profile",
		})
		for who, tok := range map[string]string{"luka": f.luka, "mia": f.mia} {
			if r := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+prof.Ref, tok, f.hdr); r.code != http.StatusNotFound {
				t.Errorf("Community %s GET legacy profile = %d %s, want 404", who, r.code, r.raw)
			}
			if slices.Contains(f.listProfileRefs(tok), prof.Ref) {
				t.Errorf("Community %s lists legacy profile %s", who, prof.Ref)
			}
		}
		if r := f.launch(f.luka, prof.Ref); r.code != http.StatusForbidden || !strings.Contains(r.raw, "edition_required") || strings.Contains(strings.ToLower(r.raw), "department admin") {
			t.Errorf("Community luka launch on legacy key = %d %s, want 403 edition_required without department admin", r.code, r.raw)
		}
	})

	t.Run("engineer to community refuses non-admins with edition_required, keeps admin control, and renewing reopens", func(t *testing.T) {
		f := newEditionProviderFixture(t, "eng-to-comm")
		f.setEngineer()

		keyRef, profRef := createOrgKeyAndProfile(t, f, "Shared Org Key", "claude", "anthropic")
		if r := f.launch(f.luka, profRef); r.code != http.StatusCreated {
			t.Fatalf("Engineer baseline luka launch = %d %s, want 201", r.code, r.raw)
		}

		// License falls to Community: non-admins are refused 403 edition_required naming
		// Olivares AI Engineer; hidden from lists and reads.
		f.setCommunity()
		for who, tok := range map[string]string{"luka": f.luka, "mia": f.mia} {
			if r := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+profRef, tok, f.hdr); r.code != http.StatusNotFound {
				t.Errorf("Engineer->Community %s GET profile = %d %s, want 404", who, r.code, r.raw)
			}
			if r := f.h.do("GET", "/v1/m/sessions/providers/"+keyRef, tok, f.hdr); r.code != http.StatusNotFound {
				t.Errorf("Engineer->Community %s GET key = %d %s, want 404", who, r.code, r.raw)
			}
			if slices.Contains(f.listProfileRefs(tok), profRef) {
				t.Errorf("Engineer->Community %s lists profile %s", who, profRef)
			}
			if slices.Contains(f.listProviderRefs(tok), keyRef) {
				t.Errorf("Engineer->Community %s lists key %s", who, keyRef)
			}
		}
		for _, r := range []resp{
			f.launch(f.luka, profRef),
			f.launch(f.luka, ""),
			f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", f.luka, f.hdr),
		} {
			if r.code != http.StatusForbidden || !strings.Contains(r.raw, "edition_required") || !strings.Contains(r.raw, "Olivares AI Engineer") {
				t.Errorf("Engineer->Community luka = %d %s, want 403 edition_required naming Olivares AI Engineer", r.code, r.raw)
			}
		}

		// Administrators still read, list, and launch on the key during the Community lapse.
		if r := f.h.do("GET", "/v1/m/sessions/providers/"+keyRef, f.owner, f.hdr); r.code != http.StatusOK {
			t.Errorf("Engineer->Community owner GET key = %d %s, want 200", r.code, r.raw)
		}
		if r := f.launch(f.owner, profRef); r.code != http.StatusCreated {
			t.Errorf("Engineer->Community owner launch = %d %s, want 201", r.code, r.raw)
		}

		// Renewing back to Engineer reopens immediately for non-admins.
		f.setEngineer()
		if r := f.launch(f.luka, profRef); r.code != http.StatusCreated {
			t.Errorf("renewed Engineer luka launch = %d %s, want 201", r.code, r.raw)
		}
		if r := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", f.mia, f.hdr); r.code != http.StatusOK {
			t.Errorf("renewed Engineer mia resolve = %d %s, want 200", r.code, r.raw)
		}

		// Fall back to Community and verify administrator can still revoke the key.
		f.setCommunity()
		if r := f.h.doJSON("POST", "/v1/m/sessions/providers/"+keyRef+"/revoke", f.owner, map[string]any{}, f.hdr); r.code != http.StatusOK {
			t.Errorf("Engineer->Community owner revoke key = %d %s, want 200", r.code, r.raw)
		}
	})

	t.Run("engineer unassigned organization provider is open, shared=false creates closed, and personal stays private", func(t *testing.T) {
		f := newEditionProviderFixture(t, "eng-org")
		f.setEngineer()

		// POST organization:true defaults shared=true with no second PATCH call.
		created := f.h.doJSON("POST", "/v1/m/sessions/providers", f.owner, map[string]any{
			"kind": "anthropic", "display_name": "Org key J5", "api_key": testProviderKey, "organization": true,
		}, f.hdr)
		if created.code != http.StatusCreated {
			t.Fatalf("Engineer POST organization provider = %d %s, want 201", created.code, created.raw)
		}
		if created.body["own"] == true || created.body["shared"] != true {
			t.Fatalf("Engineer organization provider = %v, want own=false and shared=true", created.body)
		}
		keyRef := created.body["provider_ref"].(string)

		profResp := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.owner, map[string]any{
			"driver": "claude", "display_name": "Org key J5", "auth_source": AuthSourceManagedInjection, "provider_record_ref": keyRef,
		}, f.hdr)
		if profResp.code != http.StatusCreated {
			t.Fatalf("Engineer POST provider-profile = %d %s, want 201", profResp.code, profResp.raw)
		}
		profRef := profResp.body["profile_ref"].(string)

		// Every person of the server (editors luka, clara; viewer mia) can resolve, list, and read.
		for who, tok := range map[string]string{"owner": f.owner, "luka": f.luka, "clara": f.clara, "mia": f.mia} {
			if r := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", tok, f.hdr); r.code != http.StatusOK || r.body["reason"] != ResolveAPIKey {
				t.Errorf("Engineer %s resolve preview = %d %s, want 200 reason=%s", who, r.code, r.raw, ResolveAPIKey)
			}
			if r := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+profRef, tok, f.hdr); r.code != http.StatusOK {
				t.Errorf("Engineer %s GET profile = %d %s, want 200", who, r.code, r.raw)
			}
			if !slices.Contains(f.listProfileRefs(tok), profRef) {
				t.Errorf("Engineer %s profile list omits %s", who, profRef)
			}
			if r := f.h.do("GET", "/v1/m/sessions/providers/"+keyRef, tok, f.hdr); r.code != http.StatusOK {
				t.Errorf("Engineer %s GET provider = %d %s, want 200", who, r.code, r.raw)
			}
			if !slices.Contains(f.listProviderRefs(tok), keyRef) {
				t.Errorf("Engineer %s provider list omits %s", who, keyRef)
			}
		}

		// Editors launch sessions on it (both naming the profile and using default resolve).
		for who, tok := range map[string]string{"luka": f.luka, "clara": f.clara} {
			if r := f.launch(tok, profRef); r.code != http.StatusCreated {
				t.Errorf("Engineer %s launch naming profile = %d %s, want 201", who, r.code, r.raw)
			}
			if r := f.launch(tok, ""); r.code != http.StatusCreated {
				t.Errorf("Engineer %s default launch = %d %s, want 201", who, r.code, r.raw)
			}
			// Non-admins still cannot modify or unshare the organization provider.
			if r := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+keyRef, tok, map[string]any{"shared": false}, f.hdr); r.code != http.StatusForbidden {
				t.Errorf("Engineer %s PATCH organization provider = %d %s, want 403", who, r.code, r.raw)
			}
		}

		// Creating an organization key with "shared": false closes it atomically from creation.
		closedCreated := f.h.doJSON("POST", "/v1/m/sessions/providers", f.owner, map[string]any{
			"kind": "openai", "display_name": "Closed Org Key", "api_key": testProviderKey, "organization": true, "shared": false,
		}, f.hdr)
		if closedCreated.code != http.StatusCreated || closedCreated.body["shared"] == true {
			t.Fatalf("POST organization:true shared:false = %d %s, want 201 shared=false", closedCreated.code, closedCreated.raw)
		}
		closedKeyRef := closedCreated.body["provider_ref"].(string)
		closedProfRef := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.owner, map[string]any{
			"driver": "codex", "display_name": "Closed Codex", "auth_source": AuthSourceManagedInjection, "provider_record_ref": closedKeyRef,
		}, f.hdr).body["profile_ref"].(string)
		if r := f.h.do("GET", "/v1/m/sessions/providers/"+closedKeyRef, f.luka, f.hdr); r.code != http.StatusNotFound {
			t.Errorf("luka GET shared:false org key = %d %s, want 404", r.code, r.raw)
		}
		if r := f.launch(f.luka, closedProfRef); r.code != http.StatusForbidden || strings.Contains(strings.ToLower(r.raw), "department admin") {
			t.Errorf("luka launch shared:false org key = %d %s, want 403 without department admin", r.code, r.raw)
		}

		// Passing "shared": true on a personal key is refused 409.
		badPersonal := f.h.doJSON("POST", "/v1/m/sessions/providers", f.luka, map[string]any{
			"kind": "openai", "display_name": "Luka bad shared personal", "api_key": testProviderKey, "shared": true,
		}, f.hdr)
		if badPersonal.code != http.StatusConflict {
			t.Errorf("POST personal shared:true = %d %s, want 409", badPersonal.code, badPersonal.raw)
		}

		// A person's own provider stays strictly private (even from administrators).
		ownResp := f.h.doJSON("POST", "/v1/m/sessions/providers", f.luka, map[string]any{
			"kind": "openai", "display_name": "Luka personal OpenAI", "api_key": testProviderKey,
		}, f.hdr)
		if ownResp.code != http.StatusCreated || ownResp.body["own"] != true {
			t.Fatalf("Engineer luka personal provider = %d %s, want 201 own=true", ownResp.code, ownResp.raw)
		}
		ownKeyRef := ownResp.body["provider_ref"].(string)
		for who, tok := range map[string]string{"owner": f.owner, "clara": f.clara, "mia": f.mia} {
			if r := f.h.do("GET", "/v1/m/sessions/providers/"+ownKeyRef, tok, f.hdr); r.code != http.StatusNotFound {
				t.Errorf("Engineer %s GET luka personal key = %d %s, want 404", who, r.code, r.raw)
			}
			if slices.Contains(f.listProviderRefs(tok), ownKeyRef) {
				t.Errorf("Engineer %s lists luka personal key %s", who, ownKeyRef)
			}
		}

		// Explicitly stopping sharing closes it to non-admins, and the 403 must NOT send
		// people to a "department admin" on Engineer.
		if r := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+keyRef, f.owner, map[string]any{"shared": false}, f.hdr); r.code != http.StatusOK || r.body["shared"] == true {
			t.Fatalf("Engineer owner unshare = %d %s, want 200 shared=false", r.code, r.raw)
		}
		// Both viewer mia and editor luka (holding neither own key nor own signed-in login)
		// get 403 sending them to an administrator (never "department admin") on resolve and launch.
		for who, tok := range map[string]string{"mia": f.mia, "luka": f.luka} {
			if r := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", tok, f.hdr); r.code != http.StatusForbidden || strings.Contains(strings.ToLower(r.raw), "department admin") || !strings.Contains(strings.ToLower(r.raw), "ask an administrator for access") {
				t.Errorf("Engineer unshared %s resolve = %d %s, want 403 naming administrator without department admin", who, r.code, r.raw)
			}
		}
		for who, tok := range map[string]string{"luka": f.luka, "mia": f.mia} {
			if gr := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+profRef, tok, f.hdr); gr.code != http.StatusNotFound {
				t.Errorf("Engineer unshared %s GET profile = %d %s, want 404", who, gr.code, gr.raw)
			}
		}
		if lr := f.launch(f.luka, profRef); lr.code != http.StatusForbidden || strings.Contains(strings.ToLower(lr.raw), "department admin") || !strings.Contains(strings.ToLower(lr.raw), "ask an administrator for access") {
			t.Errorf("Engineer unshared luka launch = %d %s, want 403 naming administrator without department admin", lr.code, lr.raw)
		}

		// An ownerless key created internally without shared=true (shared=NULL) stays
		// administrator-only (deny closed) until an administrator explicitly shares it.
		internalKey := mustCreateRecord(t, f.m, f.tenant, CreateProviderRecordInput{
			Kind: ProviderKindAnthropic, DisplayName: "Internal Engine Key", APIKey: testProviderKey,
		})
		internalProf := mustCreateProfile(t, f.m, f.tenant, CreateProfileInput{
			Driver: "claude", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: internalKey.Ref, DisplayName: "Internal Engine Profile",
		})
		if r := f.h.do("GET", "/v1/m/sessions/providers/"+internalKey.Ref, f.luka, f.hdr); r.code != http.StatusNotFound {
			t.Errorf("Engineer unshared internal key GET by luka = %d %s, want 404", r.code, r.raw)
		}
		if r := f.launch(f.luka, internalProf.Ref); r.code != http.StatusForbidden || strings.Contains(strings.ToLower(r.raw), "department admin") {
			t.Errorf("Engineer unshared internal key launch by luka = %d %s, want 403 without department admin", r.code, r.raw)
		}
	})

	t.Run("business pure per-key rule: unassigned shared keys stay open, assigning one key or a tool never closes another", func(t *testing.T) {
		f := newEditionProviderFixture(t, "biz-org")
		f.setBusiness()

		keyRef, profRef := createOrgKeyAndProfile(t, f, "Business Anthropic", "claude", "anthropic")
		otherKeyRef, otherProfRef := createOrgKeyAndProfile(t, f, "Business Second Anthropic", "claude", "anthropic")

		// Pre-1.0.6 style unshared key (shared=NULL) stays closed to non-admins until shared or assigned.
		nullKey := mustCreateRecord(t, f.m, f.tenant, anthropicInput("Pre-upgrade NULL key"))
		nullProf := mustCreateProfile(t, f.m, f.tenant, CreateProfileInput{
			Driver: "claude", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: nullKey.Ref, DisplayName: "Pre-upgrade NULL profile",
		})
		if r := f.launch(f.luka, nullProf.Ref); r.code != http.StatusForbidden {
			t.Errorf("Business NULL key luka launch = %d %s, want 403", r.code, r.raw)
		}

		// Business with NO assignments at all: both shared keys open to every person of the server.
		for who, tok := range map[string]string{"luka": f.luka, "clara": f.clara} {
			if r := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", tok, f.hdr); r.code != http.StatusOK {
				t.Errorf("Business no-assignments %s resolve = %d %s, want 200", who, r.code, r.raw)
			}
			if r := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+profRef, tok, f.hdr); r.code != http.StatusOK {
				t.Errorf("Business no-assignments %s GET profile = %d %s, want 200", who, r.code, r.raw)
			}
			if r := f.launch(tok, profRef); r.code != http.StatusCreated {
				t.Errorf("Business no-assignments %s launch = %d %s, want 201", who, r.code, r.raw)
			}
		}

		// Assigning an AI tool ("gemini") to luka NEVER closes Anthropic/OpenAI provider keys for clara.
		f.access.allow("tool:gemini", f.lukaID)
		if r := f.launch(f.clara, profRef); r.code != http.StatusCreated {
			t.Errorf("Business after assigning unrelated tool: clara launch profRef = %d %s, want 201", r.code, r.raw)
		}
		if r := f.launch(f.clara, otherProfRef); r.code != http.StatusCreated {
			t.Errorf("Business after assigning unrelated tool: clara launch otherProfRef = %d %s, want 201", r.code, r.raw)
		}

		// Assign ONLY keyRef to luka:
		//   - luka reaches keyRef/profRef;
		//   - clara is refused keyRef/profRef with Business's "department admin or owner" message;
		//   - the OTHER unassigned shared key (otherKeyRef/otherProfRef) stays OPEN to BOTH luka and clara!
		f.access.allow(keyRef, f.lukaID)
		if r := f.launch(f.luka, profRef); r.code != http.StatusCreated {
			t.Errorf("Business assigned luka launch = %d %s, want 201", r.code, r.raw)
		}
		if r := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", f.luka, f.hdr); r.code != http.StatusOK {
			t.Errorf("Business assigned luka resolve = %d %s, want 200", r.code, r.raw)
		}
		if r := f.launch(f.clara, profRef); r.code != http.StatusForbidden || !strings.Contains(r.raw, "department admin or owner") {
			t.Errorf("Business unassigned clara launch = %d %s, want 403 naming department admin or owner", r.code, r.raw)
		}
		if r := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+profRef, f.clara, f.hdr); r.code != http.StatusNotFound {
			t.Errorf("Business unassigned clara GET profile = %d %s, want 404", r.code, r.raw)
		}
		for who, tok := range map[string]string{"luka": f.luka, "clara": f.clara} {
			if r := f.launch(tok, otherProfRef); r.code != http.StatusCreated {
				t.Errorf("Business other unassigned shared profile %s launch = %d %s, want 201", who, r.code, r.raw)
			}
			if r := f.h.do("GET", "/v1/m/sessions/providers/"+otherKeyRef, tok, f.hdr); r.code != http.StatusOK {
				t.Errorf("Business other unassigned shared key %s GET = %d %s, want 200", who, r.code, r.raw)
			}
		}

		// Forbid is absolute: forbidding luka on otherKeyRef refuses luka while clara stays open.
		f.access.deny(otherKeyRef, f.lukaID)
		if r := f.launch(f.luka, otherProfRef); r.code != http.StatusForbidden {
			t.Errorf("Business forbidden luka launch otherProfRef = %d %s, want 403", r.code, r.raw)
		}
		if r := f.launch(f.clara, otherProfRef); r.code != http.StatusCreated {
			t.Errorf("Business non-forbidden clara launch otherProfRef = %d %s, want 201", r.code, r.raw)
		}
	})

	t.Run("business to engineer downgrade keeps per-key bindings directly and retires legacy row cleanly", func(t *testing.T) {
		f := newEditionProviderFixture(t, "biz-to-eng")
		f.setBusiness()

		openKey, openProf := createOrgKeyAndProfile(t, f, "Unbound Org Key", "claude", "anthropic")
		financeKey, financeProf := createOrgKeyAndProfile(t, f, "Finance Restricted Key", "claude", "anthropic")
		forbidKey, forbidProf := createOrgKeyAndProfile(t, f, "Forbid Clara Key", "claude", "anthropic")

		f.access.allow(financeKey, f.lukaID)
		f.access.deny(forbidKey, f.claraID)

		// Simulate a legacy 1.0.x sessions_provider_assignment row written before upgrade.
		if err := f.m.writeProviderAssignment(t.Context(), f.tenant, "edition"); err != nil {
			t.Fatalf("seed legacy row: %v", err)
		}

		// Downgrade license from Business to Engineer.
		f.setEngineer()

		// Under pure per-key rule:
		// - openKey/openProf (shared=true, no binding) is open to everyone despite legacy row;
		// - financeKey/financeProf (allow luka) stays open to luka and CLOSED to clara;
		// - forbidKey/forbidProf (forbid clara) stays open to luka and CLOSED to clara.
		for who, tok := range map[string]string{"luka": f.luka, "clara": f.clara} {
			if r := f.launch(tok, openProf); r.code != http.StatusCreated {
				t.Errorf("Business->Engineer %s launch openProf = %d %s, want 201", who, r.code, r.raw)
			}
		}
		if r := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+openProf, f.mia, f.hdr); r.code != http.StatusOK {
			t.Errorf("Business->Engineer mia GET openProf = %d %s, want 200", r.code, r.raw)
		}
		if r := f.launch(f.luka, financeProf); r.code != http.StatusCreated {
			t.Errorf("Business->Engineer luka launch financeProf = %d %s, want 201", r.code, r.raw)
		}
		if r := f.launch(f.clara, financeProf); r.code != http.StatusForbidden || strings.Contains(strings.ToLower(r.raw), "department admin") {
			t.Errorf("Business->Engineer clara launch financeProf = %d %s, want 403 without department admin", r.code, r.raw)
		}
		if r := f.h.do("GET", "/v1/m/sessions/providers/"+financeKey, f.clara, f.hdr); r.code != http.StatusNotFound {
			t.Errorf("Business->Engineer clara GET financeKey = %d %s, want 404", r.code, r.raw)
		}
		if r := f.launch(f.luka, forbidProf); r.code != http.StatusCreated {
			t.Errorf("Business->Engineer luka launch forbidProf = %d %s, want 201", r.code, r.raw)
		}
		if r := f.launch(f.clara, forbidProf); r.code != http.StatusForbidden {
			t.Errorf("Business->Engineer clara launch forbidProf = %d %s, want 403", r.code, r.raw)
		}
		if r := f.h.do("GET", "/v1/m/sessions/providers/"+forbidKey, f.clara, f.hdr); r.code != http.StatusNotFound {
			t.Errorf("Business->Engineer clara GET forbidKey = %d %s, want 404", r.code, r.raw)
		}

		// Legacy /restrictions/providers routes stay answering without contract break:
		// preview reports in_force=false, opens=[]; lift clears the legacy row once and then
		// reports 409 nothing_to_lift on a repeat call.
		preview := f.h.do("GET", "/v1/m/sessions/restrictions/providers", f.owner, f.hdr)
		if preview.code != http.StatusOK || preview.body["in_force"] != false || preview.body["edition_in_force"] != false {
			t.Fatalf("GET restrictions/providers = %d %s, want 200 in_force=false edition_in_force=false", preview.code, preview.raw)
		}
		if opens, _ := preview.body["opens"].([]any); len(opens) != 0 {
			t.Errorf("GET restrictions/providers opens = %v, want empty", opens)
		}
		lift := f.h.doJSON("POST", "/v1/m/sessions/restrictions/providers/lift", f.owner, map[string]any{"confirm": true}, f.hdr)
		if lift.code != http.StatusOK || lift.body["lifted"] != true {
			t.Fatalf("POST lift on legacy row = %d %s, want 200 lifted=true", lift.code, lift.raw)
		}
		repeat := f.h.doJSON("POST", "/v1/m/sessions/restrictions/providers/lift", f.owner, map[string]any{"confirm": true}, f.hdr)
		if repeat.code != http.StatusConflict || !strings.Contains(repeat.raw, "nothing_to_lift") {
			t.Errorf("repeat POST lift = %d %s, want 409 nothing_to_lift", repeat.code, repeat.raw)
		}
		_ = openKey

		// Revoking the leftover allow binding on financeKey opens it to clara too.
		f.access.revokeAllows(financeKey)
		if r := f.launch(f.clara, financeProf); r.code != http.StatusCreated {
			t.Errorf("after revoking leftover financeKey binding clara launch = %d %s, want 201", r.code, r.raw)
		}
	})

	t.Run("startup audit records open shared unassigned keys once per tenant with no key material", func(t *testing.T) {
		f := newEditionProviderFixture(t, "startup-audit")
		f.setBusiness()

		openKey, _ := createOrgKeyAndProfile(t, f, "Open Shared Key", "claude", "anthropic")
		assignedKey, _ := createOrgKeyAndProfile(t, f, "Assigned Key", "claude", "anthropic")
		f.access.allow(assignedKey, f.lukaID)
		_ = mustCreateRecord(t, f.m, f.tenant, anthropicInput("Unshared NULL Key"))

		f.m.adoptPerKeySharingOnStart(t.Context())

		var events []map[string]any
		if err := f.h.st.View(t.Context(), f.tenant, func(sc store.Scope) error {
			cw, ok := sc.Audit().(store.CanonicalWalker)
			if !ok {
				t.Fatalf("audit store does not implement CanonicalWalker")
			}
			return cw.WalkCanonical(t.Context(), 1, func(ev model.AuditEvent, metaCanonical string, _ []byte) error {
				if ev.Action == "sessions.providers.shared_open_on_start" {
					var meta map[string]any
					if err := json.Unmarshal([]byte(metaCanonical), &meta); err != nil {
						return err
					}
					events = append(events, meta)
				}
				return nil
			})
		}); err != nil {
			t.Fatalf("walk audit: %v", err)
		}
		if len(events) != 1 {
			t.Fatalf("sessions.providers.shared_open_on_start count = %d, want 1", len(events))
		}
		meta := events[0]
		if got, _ := meta["count"].(float64); got != 1 {
			if gotInt, ok := meta["count"].(int); !ok || gotInt != 1 {
				t.Errorf("audit count = %v (%T), want 1", meta["count"], meta["count"])
			}
		}
		var refs []string
		switch v := meta["provider_refs"].(type) {
		case []string:
			refs = v
		case []any:
			for _, it := range v {
				refs = append(refs, it.(string))
			}
		}
		if !slices.Equal(refs, []string{openKey}) {
			t.Errorf("audit provider_refs = %v, want [%s] (excluding assigned %s and unshared)", refs, openKey, assignedKey)
		}
		if strings.Contains(strings.Join(refs, ","), testProviderKey) {
			t.Errorf("audit leaked key material")
		}
	})

	t.Run("suspended person is refused on open engineer shared provider", func(t *testing.T) {
		f := newEditionProviderFixture(t, "eng-suspended")
		f.setEngineer()

		keyRef, profRef := createOrgKeyAndProfile(t, f, "Shared Org Key", "claude", "anthropic")

		if err := f.h.st.AuthMutate(t.Context(), func(as store.AuthScope) error {
			_, err := as.TenantExclusions().Create(t.Context(), model.TenantExclusion{
				UserID: f.lukaID, TargetTenantID: f.tenant, Kind: model.ExclusionSuspend,
			})
			return err
		}); err != nil {
			t.Fatalf("suspend luka: %v", err)
		}

		for _, req := range []struct {
			name, method, path string
			body               any
		}{
			{"resolve", "GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", nil},
			{"list profiles", "GET", "/v1/m/sessions/provider-profiles", nil},
			{"read profile", "GET", "/v1/m/sessions/provider-profiles/" + profRef, nil},
			{"list providers", "GET", "/v1/m/sessions/providers", nil},
			{"read provider", "GET", "/v1/m/sessions/providers/" + keyRef, nil},
			{"launch", "POST", "/v1/m/sessions/runs", map[string]any{
				"transport": "stream-json", "permission_mode": "default", "isolation": "native",
				"workspace_ref": f.folder, "provider_profile_ref": profRef,
			}},
		} {
			r := f.h.doJSON(req.method, req.path, f.luka, req.body, f.hdr)
			if r.code != http.StatusUnauthorized && r.code != http.StatusForbidden {
				t.Errorf("suspended luka %s = %d %s, want 401 or 403", req.name, r.code, r.raw)
			}
		}
	})
}

// Regression tests covering upgraded Business servers, legacy rows, leftover bindings, and downgrades:

func assertProviderDoors(t *testing.T, f *editionProviderFixture, label, keyRef, profRef string, wantOpen bool) {
	t.Helper()
	for who, tok := range map[string]string{"luka(editor)": f.luka, "mia(viewer)": f.mia} {
		res := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=claude", tok, f.hdr)
		read := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+profRef, tok, f.hdr)
		readKey := f.h.do("GET", "/v1/m/sessions/providers/"+keyRef, tok, f.hdr)
		listed := slices.Contains(f.listProfileRefs(tok), profRef)
		listedKey := slices.Contains(f.listProviderRefs(tok), keyRef)
		if wantOpen {
			if res.code != http.StatusOK || read.code != http.StatusOK || readKey.code != http.StatusOK || !listed || !listedKey {
				t.Errorf("%s %s: want open, got resolve=%d read=%d readKey=%d listed=%v listedKey=%v",
					label, who, res.code, read.code, readKey.code, listed, listedKey)
			}
		} else {
			if res.code == http.StatusOK || read.code == http.StatusOK || readKey.code == http.StatusOK || listed || listedKey {
				t.Errorf("%s %s: want closed, got resolve=%d read=%d readKey=%d listed=%v listedKey=%v",
					label, who, res.code, read.code, readKey.code, listed, listedKey)
			}
		}
	}
	named := f.launch(f.luka, profRef)
	dflt := f.launch(f.luka, "")
	if wantOpen {
		if named.code != http.StatusCreated || dflt.code != http.StatusCreated {
			t.Errorf("%s luka launch: want 201/201, got named=%d %s | default=%d %s", label, named.code, named.raw, dflt.code, dflt.raw)
		}
	} else {
		if named.code == http.StatusCreated || dflt.code == http.StatusCreated {
			t.Errorf("%s luka launch: want refused, got named=%d | default=%d", label, named.code, dflt.code)
		}
	}
}

// Engineer: organization key is open immediately on create and stays open after PATCH shared=true.
func TestEngineerSharedProviderOpenOnCreateAndPatch(t *testing.T) {
	f := newEditionProviderFixture(t, "probe-eng")
	f.setEngineer()
	keyRef, profRef := createOrgKeyAndProfile(t, f, "Org key", "claude", "anthropic")
	assertProviderDoors(t, f, "engineer on create", keyRef, profRef, true)
	if r := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+keyRef, f.owner, map[string]any{"shared": true}, f.hdr); r.code != http.StatusOK {
		t.Fatalf("PATCH shared=true = %d %s", r.code, r.raw)
	}
	assertProviderDoors(t, f, "engineer after PATCH", keyRef, profRef, true)
}

// Business, no assignment: organization key is open immediately and after PATCH shared=true.
func TestBusinessUnassignedSharedProviderOpenOnCreateAndPatch(t *testing.T) {
	f := newEditionProviderFixture(t, "probe-biz")
	f.setBusiness()
	keyRef, profRef := createOrgKeyAndProfile(t, f, "Org key", "claude", "anthropic")
	if r := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+keyRef, f.owner, map[string]any{"shared": true}, f.hdr); r.code != http.StatusOK {
		t.Fatalf("PATCH shared=true = %d %s", r.code, r.raw)
	}
	assertProviderDoors(t, f, "business-0 after PATCH", keyRef, profRef, true)
}

// Upgraded Business with legacy 1.0.x tenant row and no assignments:
// pure per-key rule ignores the legacy tenant-wide row so shared unassigned keys are open.
func TestUpgradedBusinessWithLegacyRowAndNoAssignmentOpensSharedProvider(t *testing.T) {
	f := newEditionProviderFixture(t, "probe-biz-upg")
	f.setBusiness()
	if err := f.m.writeProviderAssignment(t.Context(), f.tenant, "edition"); err != nil {
		t.Fatalf("simulate 1.0.5 start: %v", err)
	}
	keyRef, profRef := createOrgKeyAndProfile(t, f, "Org key", "claude", "anthropic")
	assertProviderDoors(t, f, "upgraded business-0", keyRef, profRef, true)
}

// Engineer with leftover key allow binding for clara: luka and mia stay refused while clara launches.
func TestEngineerLeftoverKeyBindingKeepsKeyRestricted(t *testing.T) {
	f := newEditionProviderFixture(t, "probe-eng-left")
	f.setEngineer()
	keyRef, profRef := createOrgKeyAndProfile(t, f, "Org key", "claude", "anthropic")
	f.access.allow(keyRef, f.claraID)
	assertProviderDoors(t, f, "engineer leftover key allow(clara)", keyRef, profRef, false)
	if r := f.launch(f.clara, profRef); r.code != http.StatusCreated {
		t.Errorf("engineer leftover key allow(clara): clara launch = %d %s, want 201", r.code, r.raw)
	}
}

// Engineer -> Community lapse on a shared organization key: closed to non-admins.
func TestEngineerToCommunityLapseClosesSharedProvider(t *testing.T) {
	f := newEditionProviderFixture(t, "probe-eng-comm")
	f.setEngineer()
	keyRef, profRef := createOrgKeyAndProfile(t, f, "Org key", "claude", "anthropic")
	f.setCommunity()
	assertProviderDoors(t, f, "engineer->community shared", keyRef, profRef, false)
}

// B1: A non-admin editor cannot bind their personal profile onto an organization key via
// PATCH, and even a pre-existing stored personal profile bound to an organization key is
// judged at every use (launch and /models?refresh=true) by the same organization-key rule
// under unshare (shared=false), Engineer -> Community lapse, and Business forbid.
func TestPersonalProfileCannotBindOrBypassOrgKeyControls(t *testing.T) {
	f := newEditionProviderFixture(t, "b1-personal-bind")
	f.m.rt.ProviderProbe = &fakeProbe{result: ProviderProbeResult{Models: []string{"claude-sonnet-4-5"}}}
	f.setEngineer()
	keyRef, _ := createOrgKeyAndProfile(t, f, "Org Anthropic", "claude", "anthropic")

	ownAcct := f.h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", f.luka, map[string]any{"driver": "claude"}, f.hdr)
	if ownAcct.code != http.StatusCreated {
		t.Fatalf("luka create own account = %d %s", ownAcct.code, ownAcct.raw)
	}
	ownProfRef := ownAcct.body["account_ref"].(string)

	// 1. Direct PATCH binding a personal profile onto an organization key is refused.
	patch := f.h.doJSON("PATCH", "/v1/m/sessions/provider-profiles/"+ownProfRef, f.luka, map[string]any{
		"auth_source":         AuthSourceManagedInjection,
		"provider_record_ref": keyRef,
	}, f.hdr)
	if patch.code == http.StatusOK {
		t.Fatalf("PATCH personal profile onto org key = %d %s, want refusal", patch.code, patch.raw)
	}

	// 2. Defense in depth: seed a stored personal profile row bound to the org key and verify
	// all three controls (unshare, Engineer -> Community lapse, Business forbid) hold at both
	// launch (POST /runs) and model refresh (GET /provider-profiles/{ref}/models?refresh=true).
	if err := f.h.st.Mutate(t.Context(), f.tenant, func(sc store.Scope) error {
		rec, err := findProfileRec(t.Context(), sc, ownProfRef)
		if err != nil {
			return err
		}
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		rec[colPPAuthSource] = AuthSourceManagedInjection
		rec[colPPProviderRecordRef] = keyRef
		_, err = repo.Update(t.Context(), rec)
		return err
	}); err != nil {
		t.Fatalf("seed legacy personal->org binding: %v", err)
	}

	assertBlocked := func(label string, wantLaunchCode int) {
		t.Helper()
		if lr := f.launch(f.luka, ownProfRef); lr.code != wantLaunchCode {
			t.Errorf("%s: luka launch on personal->org profile = %d %s, want %d", label, lr.code, lr.raw, wantLaunchCode)
		}
		if mr := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+ownProfRef+"/models?refresh=true", f.luka, f.hdr); mr.code == http.StatusOK {
			t.Errorf("%s: luka GET /models?refresh=true on personal->org profile = %d %s, want refused", label, mr.code, mr.raw)
		}
	}

	// (a) Unshare: shared = false.
	if r := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+keyRef, f.owner, map[string]any{"shared": false}, f.hdr); r.code != http.StatusOK {
		t.Fatalf("unshare org key = %d %s", r.code, r.raw)
	}
	assertBlocked("after unshare (shared=false)", http.StatusForbidden)

	// (b) Re-share on Engineer, then lapse Engineer -> Community.
	if r := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+keyRef, f.owner, map[string]any{"shared": true}, f.hdr); r.code != http.StatusOK {
		t.Fatalf("re-share org key = %d %s", r.code, r.raw)
	}
	f.setCommunity()
	assertBlocked("after Engineer->Community lapse", http.StatusForbidden)

	// (c) Business with allow(clara) + explicit forbid(luka).
	f.setBusiness()
	f.access.allow(keyRef, f.claraID)
	f.access.deny(keyRef, f.lukaID)
	assertBlocked("under Business forbid(luka)", http.StatusForbidden)
}

// B2: After an Engineer -> Community lapse, non-admins continue listing their own personal
// profiles, accounts, and keys with 200 OK while inaccessible organization rows are filtered
// out (and SharedProfilesUsableBy returns no error).
func TestCommunityLapseListsOwnProfilesAndAccountsWithout403(t *testing.T) {
	f := newEditionProviderFixture(t, "b2-lapse-list")
	f.setEngineer()
	orgKeyRef, orgProfRef := createOrgKeyAndProfile(t, f, "Org Anthropic", "claude", "anthropic")
	orgAcct := f.h.doJSON("POST", "/v1/m/sessions/provider-accounts", f.owner, map[string]any{
		"driver": "claude", "name": "team-acct", "provider_record_ref": orgKeyRef, "shared": true,
	}, f.hdr)
	if orgAcct.code != http.StatusCreated {
		t.Fatalf("create org shared account = %d %s", orgAcct.code, orgAcct.raw)
	}
	orgAcctRef := orgAcct.body["account_ref"].(string)

	ownKey := f.h.doJSON("POST", "/v1/m/sessions/providers", f.luka, map[string]any{
		"kind": "openai", "display_name": "Luka OpenAI", "api_key": testProviderKey,
	}, f.hdr)
	if ownKey.code != http.StatusCreated {
		t.Fatalf("luka create own key = %d %s", ownKey.code, ownKey.raw)
	}
	ownKeyRef := ownKey.body["provider_ref"].(string)
	ownAcct := f.h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", f.luka, map[string]any{"driver": "claude"}, f.hdr)
	if ownAcct.code != http.StatusCreated {
		t.Fatalf("luka create own account = %d %s", ownAcct.code, ownAcct.raw)
	}
	ownAcctRef := ownAcct.body["account_ref"].(string)

	f.setCommunity()

	// Non-admin lists return 200 OK with caller's own items and omitting org items.
	profs := f.listProfileRefs(f.luka)
	if !slices.Contains(profs, ownAcctRef) || slices.Contains(profs, orgProfRef) || slices.Contains(profs, orgAcctRef) {
		t.Errorf("lapsed luka profiles = %v, want own %s and no org %s/%s", profs, ownAcctRef, orgProfRef, orgAcctRef)
	}
	keys := f.listProviderRefs(f.luka)
	if !slices.Contains(keys, ownKeyRef) || slices.Contains(keys, orgKeyRef) {
		t.Errorf("lapsed luka providers = %v, want own %s and no org %s", keys, ownKeyRef, orgKeyRef)
	}
	acctsResp := f.h.do("GET", "/v1/m/sessions/provider-accounts", f.luka, f.hdr)
	if acctsResp.code != http.StatusOK {
		t.Fatalf("lapsed luka GET /provider-accounts = %d %s, want 200", acctsResp.code, acctsResp.raw)
	}
	if !strings.Contains(acctsResp.raw, ownAcctRef) || strings.Contains(acctsResp.raw, orgAcctRef) {
		t.Errorf("lapsed luka accounts = %s, want own %s and no org %s", acctsResp.raw, ownAcctRef, orgAcctRef)
	}
	// Viewer mia (no own items) also gets 200 empty lists, never 403.
	if got := f.listProfileRefs(f.mia); len(got) != 0 {
		t.Errorf("lapsed mia profiles = %v, want empty 200", got)
	}
	if miaAccts := f.h.do("GET", "/v1/m/sessions/provider-accounts", f.mia, f.hdr); miaAccts.code != http.StatusOK {
		t.Errorf("lapsed mia GET /provider-accounts = %d %s, want 200", miaAccts.code, miaAccts.raw)
	}
	// SharedProfilesUsableBy (/v1/reach) omits org profiles without returning an error.
	lukaPrincipal, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(t.Context(), f.luka)
	if err != nil {
		t.Fatalf("authenticate luka: %v", err)
	}
	usable, err := f.m.SharedProfilesUsableBy(t.Context(), f.tenant, lukaPrincipal)
	if err != nil || len(usable) != 0 {
		t.Errorf("lapsed SharedProfilesUsableBy(luka) = %+v, %v; want empty, nil error", usable, err)
	}
}

// B3: One rule shared by checkProviderAssignment and ownerAccess:
//   - Creating a shared provider account on an unshared org key returns 409 Conflict.
//   - Upgrading from 1.0.5 Engineer (real SQLite state: org key with shared=NULL + active
//     shared_provider=true account) migrates the key to shared=true idempotently with an
//     audit entry (sessions.providers.shared_account_key_migrated, no secret material),
//     keeping the shared account usable by non-admins after upgrade.
//   - Explicitly stopping sharing (shared=false) persists across restarts (migration never
//     overrides explicit false), closes every door on the shared account, and never leaks
//     admin ToolLogin readiness or AccountUsage windows to non-admins.
func TestSharedAccountSingleRuleMigrationAndNoAdminUsageLeak(t *testing.T) {
	f := newEditionProviderFixture(t, "b3-shared-acct")
	f.setEngineer()

	// 1. Creating a shared account on an explicitly unshared org key is refused with 409.
	closedKey := f.h.doJSON("POST", "/v1/m/sessions/providers", f.owner, map[string]any{
		"kind": "anthropic", "display_name": "Closed Org Key", "api_key": testProviderKey, "organization": true, "shared": false,
	}, f.hdr)
	if closedKey.code != http.StatusCreated {
		t.Fatalf("create closed org key = %d %s", closedKey.code, closedKey.raw)
	}
	closedKeyRef := closedKey.body["provider_ref"].(string)
	if badAcct := f.h.doJSON("POST", "/v1/m/sessions/provider-accounts", f.owner, map[string]any{
		"driver": "claude", "name": "dead-team", "provider_record_ref": closedKeyRef, "shared": true,
	}, f.hdr); badAcct.code != http.StatusConflict {
		t.Errorf("POST shared account on unshared key = %d %s, want 409", badAcct.code, badAcct.raw)
	}

	// 2. Simulate a real 1.0.5 Engineer database before upgrade: org key has shared=NULL and
	// an active shared provider account (shared_provider=true) is bound to it.
	legacyKey := mustCreateRecord(t, f.m, f.tenant, CreateProviderRecordInput{
		Kind: ProviderKindAnthropic, DisplayName: "Legacy 1.0.5 Org Key", APIKey: testProviderKey,
	})
	legacyAcct, err := f.m.CreateProviderAccount(t.Context(), auth.Principal{Superadmin: true}, f.tenant, CreateProviderAccountInput{
		Driver: "claude", Name: "team-105", ProviderRecordRef: legacyKey.Ref, SharedProvider: true,
	})
	if err != nil {
		t.Fatalf("seed 1.0.5 shared account: %v", err)
	}

	// First startup after upgrade migrates legacyKey.shared from NULL -> true and audits it.
	f.m.adoptPerKeySharingOnStart(t.Context())
	// Second startup is idempotent (no duplicate audit event).
	f.m.adoptPerKeySharingOnStart(t.Context())

	migratedRec, err := f.m.GetProviderRecord(t.Context(), f.tenant, legacyKey.Ref)
	if err != nil || !migratedRec.Shared {
		t.Fatalf("after upgrade migration, legacyKey = %+v, err=%v; want shared=true", migratedRec, err)
	}
	migMetas := f.auditMetas(actionSharedAccountKeyMigrated)
	if len(migMetas) != 1 {
		t.Fatalf("migration audit count = %d, want 1 (idempotent)", len(migMetas))
	}
	if !strings.Contains(migMetas[0], legacyKey.Ref) || !strings.Contains(migMetas[0], legacyAcct.Ref) || strings.Contains(migMetas[0], testProviderKey) {
		t.Errorf("migration audit meta = %s, want key=%s account=%s and no secret", migMetas[0], legacyKey.Ref, legacyAcct.Ref)
	}

	// Non-admin editor luka uses the upgraded 1.0.5 shared account end-to-end.
	if r := f.h.do("GET", "/v1/m/sessions/provider-accounts/"+legacyAcct.Ref, f.luka, f.hdr); r.code != http.StatusOK {
		t.Errorf("post-upgrade luka GET shared account = %d %s, want 200", r.code, r.raw)
	}
	if r := f.launch(f.luka, legacyAcct.Ref); r.code != http.StatusCreated {
		t.Errorf("post-upgrade luka launch shared account = %d %s, want 201", r.code, r.raw)
	}

	// 3. Admin stops sharing on legacyKey (explicit shared=false); restart must NOT undo it,
	// and readiness must NOT leak admin ToolLogin or AccountUsage windows and must still show
	// luka's own personal Anthropic key.
	if r := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+legacyKey.Ref, f.owner, map[string]any{"shared": false}, f.hdr); r.code != http.StatusOK {
		t.Fatalf("stop sharing legacyKey = %d %s", r.code, r.raw)
	}
	f.m.adoptPerKeySharingOnStart(t.Context())
	afterRestart, err := f.m.GetProviderRecord(t.Context(), f.tenant, legacyKey.Ref)
	if err != nil || afterRestart.Shared {
		t.Fatalf("explicit shared=false must survive restart, got shared=%v err=%v", afterRestart.Shared, err)
	}

	// Wire admin ToolLogin as signed-in with usage windows, and give luka his own Anthropic key.
	f.m.ToolLogin = func(context.Context, model.TenantID, string) (bool, bool, error) { return true, true, nil }
	resets := time.Now().Add(2 * time.Hour).UTC()
	f.m.rt.AccountUsage = func(context.Context, model.TenantID, string, string, bool) []AccountUsage {
		return []AccountUsage{{Window: "five_hour", Label: "5h", Utilization: 87, ResetsAt: &resets, ObservedAt: time.Now().UTC()}}
	}
	lukaOwnKey := f.h.doJSON("POST", "/v1/m/sessions/providers", f.luka, map[string]any{
		"kind": "anthropic", "display_name": "Luka Own Anthropic", "api_key": testProviderKey,
	}, f.hdr)
	if lukaOwnKey.code != http.StatusCreated {
		t.Fatalf("luka own key = %d %s", lukaOwnKey.code, lukaOwnKey.raw)
	}
	lukaOwnKeyRef := lukaOwnKey.body["provider_ref"].(string)

	// Viewer mia (no own key): must NOT see admin own_login or usage window.
	miaReady := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", f.mia, f.hdr)
	if miaReady.code != http.StatusOK {
		t.Fatalf("mia readiness = %d %s", miaReady.code, miaReady.raw)
	}
	if strings.Contains(miaReady.raw, `"own_login"`) || strings.Contains(miaReady.raw, `"utilization"`) || strings.Contains(miaReady.raw, "87") {
		t.Errorf("mia readiness leaked admin own_login/usage on unshared shared-account key: %s", miaReady.raw)
	}

	// Editor luka: readiness must show his own Anthropic key, never admin own_login or usage.
	lukaReady := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", f.luka, f.hdr)
	if lukaReady.code != http.StatusOK {
		t.Fatalf("luka readiness = %d %s", lukaReady.code, lukaReady.raw)
	}
	if strings.Contains(lukaReady.raw, `"own_login"`) || strings.Contains(lukaReady.raw, `"utilization"`) {
		t.Errorf("luka readiness leaked admin own_login/usage: %s", lukaReady.raw)
	}
	if !strings.Contains(lukaReady.raw, lukaOwnKeyRef) {
		t.Errorf("luka readiness hid his own Anthropic key %s: %s", lukaOwnKeyRef, lukaReady.raw)
	}
	if lr := f.launch(f.luka, legacyAcct.Ref); lr.code != http.StatusForbidden {
		t.Errorf("luka launch unshared account = %d %s, want 403", lr.code, lr.raw)
	}
}

// An upgrade from a release where Business kept every organization provider closed until it was
// assigned: a shared account on a key nobody ever shared stays closed, for good, whichever
// license the server runs next, and the person it was assigned to keeps it.
func TestUpgradeKeepsClosedWhatBusinessHeldClosed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		row   bool // the stored row of later 1.0.z; 1.0.0 had none and read the live license
		start func(*editionProviderFixture)
	}{
		{"business in force, from 1.0.0 with no stored row", false, (*editionProviderFixture).setBusiness},
		{"business in force, stored row", true, (*editionProviderFixture).setBusiness},
		{"back on engineer, stored row", true, (*editionProviderFixture).setEngineer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEditionProviderFixture(t, "upgrade-held-closed")
			tc.start(f)
			key := mustCreateRecord(t, f.m, f.tenant, CreateProviderRecordInput{
				Kind: ProviderKindAnthropic, DisplayName: "Finance Anthropic", APIKey: testProviderKey,
			})
			account, err := f.m.CreateProviderAccount(t.Context(), auth.Principal{Superadmin: true}, f.tenant, CreateProviderAccountInput{
				Driver: "claude", Name: "finance", ProviderRecordRef: key.Ref, SharedProvider: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			f.access.allow(account.Ref, f.claraID)
			if tc.row {
				if err := f.m.writeProviderAssignment(t.Context(), f.tenant, "edition"); err != nil {
					t.Fatal(err)
				}
			}
			f.m.adoptPerKeySharingOnStart(t.Context())
			// The next starts, on Engineer, decide nothing again.
			f.setEngineer()
			f.m.adoptPerKeySharingOnStart(t.Context())

			if rec, err := f.m.GetProviderRecord(t.Context(), f.tenant, key.Ref); err != nil || rec.Shared {
				t.Fatalf("key after the upgrade: shared=%v, %v; want closed", rec.Shared, err)
			}
			if r := f.launch(f.clara, account.Ref); r.code != http.StatusCreated {
				t.Errorf("clara, assigned, launches = %d %s; want 201", r.code, r.raw)
			}
			// Removing the assignment does not open what was never shared.
			f.access.revokeAllows(account.Ref)
			if r := f.launch(f.luka, account.Ref); r.code != http.StatusForbidden {
				t.Errorf("luka launches = %d %s; want 403", r.code, r.raw)
			}
			if r := f.h.do("GET", "/v1/m/sessions/providers/"+key.Ref, f.luka, f.hdr); r.code != http.StatusNotFound {
				t.Errorf("luka reads the key = %d %s; want 404", r.code, r.raw)
			}
			if got := auditedBy(t, f.h.st, f.tenant, actionSharedProvidersOpenOnStart); len(got) != 0 {
				t.Errorf("nothing opened, and the audit log says so %d times", len(got))
			}
		})
	}
}

// auditMetas is the stored meta of each audit entry of action.
func (f *editionProviderFixture) auditMetas(action string) []string {
	f.t.Helper()
	var metas []string
	if err := f.h.st.View(f.t.Context(), f.tenant, func(sc store.Scope) error {
		cw, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("the audit store does not implement CanonicalWalker")
		}
		return cw.WalkCanonical(f.t.Context(), 1, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action == action {
				metas = append(metas, meta)
			}
			return nil
		})
	}); err != nil {
		f.t.Fatalf("walk audit: %v", err)
	}
	return metas
}

// Sharing is per key, so the upgrade opens every other profile of the key it stores as shared.
// The administrator is told which, once, in the audit log and in the server's log; a profile
// whose assignment refuses people stays refused and is not named.
func TestUpgradeNamesTheProfilesItOpens(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  func(*editionProviderFixture) string // the key as the earlier release stored it
	}{
		{"engineer, a shared account on a key never set as shared", func(f *editionProviderFixture) string {
			f.setEngineer()
			key := mustCreateRecord(t, f.m, f.tenant, CreateProviderRecordInput{
				Kind: ProviderKindAnthropic, DisplayName: "Team Anthropic", APIKey: testProviderKey,
			})
			if _, err := f.m.CreateProviderAccount(t.Context(), auth.Principal{Superadmin: true}, f.tenant, CreateProviderAccountInput{
				Driver: "claude", Name: "team", ProviderRecordRef: key.Ref, SharedProvider: true,
			}); err != nil {
				t.Fatal(err)
			}
			return key.Ref
		}},
		{"business, a shared key its tenant-wide rule held closed", func(f *editionProviderFixture) string {
			f.setBusiness()
			key := f.h.doJSON("POST", "/v1/m/sessions/providers", f.owner, map[string]any{
				"kind": "anthropic", "display_name": "Team Anthropic", "api_key": testProviderKey, "organization": true,
			}, f.hdr)
			if key.code != http.StatusCreated {
				t.Fatalf("create the key = %d %s", key.code, key.raw)
			}
			if err := f.m.writeProviderAssignment(t.Context(), f.tenant, "edition"); err != nil {
				t.Fatal(err)
			}
			return key.body["provider_ref"].(string)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEditionProviderFixture(t, "upgrade-names-opened")
			var logs bytes.Buffer
			f.m.log = slog.New(slog.NewTextHandler(&logs, nil))
			key := tc.key(f)
			profile := func(name string) string {
				r := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.owner, map[string]any{
					"driver": "claude", "display_name": name, "auth_source": AuthSourceManagedInjection, "provider_record_ref": key,
				}, f.hdr)
				if r.code != http.StatusCreated {
					t.Fatalf("create %s = %d %s", name, r.code, r.raw)
				}
				return r.body["profile_ref"].(string)
			}
			night, finance := profile("Night builds"), profile("Finance")
			f.access.allow(finance, f.claraID)

			f.m.adoptPerKeySharingOnStart(t.Context())
			f.m.adoptPerKeySharingOnStart(t.Context())

			if r := f.launch(f.luka, night); r.code != http.StatusCreated {
				t.Errorf("luka launches the opened profile = %d %s; want 201", r.code, r.raw)
			}
			if r := f.launch(f.luka, finance); r.code != http.StatusForbidden {
				t.Errorf("luka launches the profile assigned to clara = %d %s; want 403", r.code, r.raw)
			}
			metas := f.auditMetas(actionProfilesOpenedByUpgrade)
			if len(metas) != 1 {
				t.Fatalf("audit entries = %q, want one", metas)
			}
			var lines []string
			for _, line := range strings.Split(logs.String(), "\n") {
				if strings.Contains(line, "the upgrade opened provider profiles") {
					lines = append(lines, line)
				}
			}
			if len(lines) != 1 {
				t.Fatalf("log lines = %q, want one", lines)
			}
			for where, text := range map[string]string{"audit": metas[0], "log": lines[0]} {
				if !strings.Contains(text, night) || !strings.Contains(text, "Night builds") {
					t.Errorf("%s does not name the opened profile: %s", where, text)
				}
				if strings.Contains(text, finance) || strings.Contains(text, testProviderKey) {
					t.Errorf("%s names a profile that stayed closed, or the key: %s", where, text)
				}
			}
		})
	}
}

// B5: ProviderRecordDTO.open_to_everyone is true for active unassigned shared org keys,
// becomes false once an allow binding restricts the key, and returns to true when unbound.
func TestProviderOpenToEveryoneReflectsBindings(t *testing.T) {
	f := newEditionProviderFixture(t, "b5-open-flag")
	f.setBusiness()
	keyRef, _ := createOrgKeyAndProfile(t, f, "Org Anthropic", "claude", "anthropic")

	getOpen := func() bool {
		t.Helper()
		r := f.h.do("GET", "/v1/m/sessions/providers/"+keyRef, f.owner, f.hdr)
		if r.code != http.StatusOK {
			t.Fatalf("GET provider = %d %s", r.code, r.raw)
		}
		v, _ := r.body["open_to_everyone"].(bool)
		return v
	}
	if !getOpen() {
		t.Fatalf("unassigned shared org key open_to_everyone = false, want true")
	}
	f.access.allow(keyRef, f.claraID)
	if getOpen() {
		t.Fatalf("allow-bound org key open_to_everyone = true, want false")
	}
	f.access.revokeAllows(keyRef)
	if !getOpen() {
		t.Fatalf("unbound shared org key open_to_everyone = false, want true")
	}
}
