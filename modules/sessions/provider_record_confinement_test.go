// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// deptProviderAccess models real department- and group-scoped provider assignments on the
// mounted SQLite server: a principal may use an organization provider key or profile only
// when an active allow assignment names their confining department, one of their directory
// groups, or them directly, and no tool restriction excludes them.
type deptProviderAccess struct {
	mu          sync.Mutex
	keyDepts    map[string][]model.ID // provider_ref / profile_ref -> allowed department/group IDs
	toolDepts   map[string][]model.ID // driver -> allowed department/group IDs (empty = open)
	memberDepts map[model.ID][]model.ID
}

func (a *deptProviderAccess) hasAny(p auth.Principal, tenant model.TenantID, allowed []model.ID) bool {
	if len(allowed) == 0 {
		return false
	}
	if ws, ok := p.ConfinedWorkspaceIn(tenant); ok && slices.Contains(allowed, ws) {
		return true
	}
	for _, g := range a.memberDepts[p.UserID] {
		if slices.Contains(allowed, g) {
			return true
		}
	}
	return false
}

func (a *deptProviderAccess) MayUse(_ context.Context, tenant model.TenantID, p auth.Principal, profileRef, driver string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if driver != "" {
		if allowed := a.toolDepts[driver]; len(allowed) > 0 && !a.hasAny(p, tenant, allowed) {
			return false, nil
		}
	}
	if profileRef != "" {
		if allowed := a.keyDepts[profileRef]; len(allowed) > 0 && !a.hasAny(p, tenant, allowed) {
			return false, nil
		}
	}
	return true, nil
}

func (a *deptProviderAccess) Limited(_ context.Context, _ model.TenantID, _ auth.Principal, profileRef, driver string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.keyDepts[profileRef]) > 0 || len(a.toolDepts[driver]) > 0, nil
}

func (*deptProviderAccess) Forbidden(context.Context, model.TenantID, auth.Principal, string) (bool, error) {
	return false, nil
}

func (a *deptProviderAccess) Assigned(_ context.Context, tenant model.TenantID, p auth.Principal, profileRef string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hasAny(p, tenant, a.keyDepts[profileRef]), nil
}

// TestProviderRecordOwnerLineageStoreEdgeCases complements
// TestConfinedPersonReadsToolReadinessAndOwnKeysOnly at the real SQLite store seam by
// pinning hostile-filter overwrite, adopted engine key concealment, Get/Delete ErrNotFound
// on organization/adopted/peer rows, empty-string owner refusal, and fenced own-row writes.
func TestProviderRecordOwnerLineageStoreEdgeCases(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	f.authr.SetMemberRoleGate(func() error { return nil })
	WithProviderSecretVault(newFakeVault())(f.m)
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "record-owner-lineage")

	ctx := t.Context()
	var financeWS model.ID
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Finance", Slug: "finance", Status: model.StatusActive})
		if err != nil {
			return err
		}
		financeWS = ws.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	owenTok := f.memberAs(t, admin, tenant, "owen@lineage.test", financeWS, auth.RoleEditor)
	leoTok := f.memberAs(t, admin, tenant, "leo@lineage.test", financeWS, auth.RoleEditor)
	owenP, err := f.authr.Authenticate(ctx, owenTok)
	if err != nil {
		t.Fatal(err)
	}
	leoP, err := f.authr.Authenticate(ctx, leoTok)
	if err != nil {
		t.Fatal(err)
	}

	orgRec := mustCreateRecord(t, f.m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindAnthropic, DisplayName: "Org Anthropic", APIKey: testProviderKey,
	})
	adoptedRec := mustCreateRecord(t, f.m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindOpenAI, DisplayName: "Adopted Engine Key", APIKey: testProviderKey,
		ownerAccount: "ppf_adopted_owner_account",
	})
	owenRec := mustCreateRecord(t, f.m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindOpenAI, DisplayName: "Owen Key", APIKey: testProviderKey,
		ownerPerson: owenP.UserID.String(),
	})
	leoRec := mustCreateRecord(t, f.m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindAnthropic, DisplayName: "Leo Key", APIKey: testProviderKey,
		ownerPerson: leoP.UserID.String(),
	})

	// Hostile filter naming Leo's owner_person is overwritten to Owen's own boundary, and
	// Get on org, adopted engine, and peer rows answers ErrNotFound while own row answers.
	if err := f.st.View(ctx, tenant, func(raw store.Scope) error {
		sc, err := store.ConfineWorkspaceFor(ctx, raw, financeWS, owenP.UserID)
		if err != nil {
			return err
		}
		repo, err := sc.Ext(providerRecordKind)
		if err != nil {
			return err
		}
		hostile, _, err := repo.List(ctx, model.Query{
			Filters: []model.Filter{eq(colPROwnerPerson, leoP.UserID.String())},
			Limit:   50,
		})
		if err != nil {
			return err
		}
		if len(hostile) != 1 || hostile[0].String(colPRRef) != owenRec.Ref {
			t.Fatalf("confined Owen hostile-filter list = %d rows, want only %s (never adopted/org/Leo)", len(hostile), owenRec.Ref)
		}
		if _, err := repo.Get(ctx, owenRec.ID); err != nil {
			t.Fatalf("confined Owen Get(own) = %v, want nil", err)
		}
		for name, id := range map[string]model.ID{"org": orgRec.ID, "adopted": adoptedRec.ID, "leo": leoRec.ID} {
			if _, err := repo.Get(ctx, id); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("confined Owen Get(%s) = %v, want ErrNotFound", name, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("confined person view failed: %v", err)
	}

	// Fenced own-row write succeeds; empty-string owner_person is refused with
	// ErrWorkspaceConfinement; Delete on org/adopted/peer rows answers ErrNotFound.
	confinedMutate := func(body func(store.Scope) error) error {
		return f.st.Mutate(ctx, tenant, func(raw store.Scope) error {
			sc, err := store.ConfineWorkspaceFor(ctx, raw, financeWS, owenP.UserID)
			if err != nil {
				return err
			}
			return body(sc)
		})
	}
	if err := auth.FencedWrite(ctx, f.m.standingFor(ctx), tenant, []model.ID{owenP.UserID}, auth.FenceDirectory, confinedMutate,
		func(sc store.Scope, _ bool) error {
			repo, err := sc.Ext(providerRecordKind)
			if err != nil {
				return err
			}
			ownRef := newProviderRecordRef()
			if _, err := repo.Create(ctx, model.Record{
				colPRRef: ownRef, colPRKind: ProviderKindAnthropic, colPRDisplayName: "Owen Second Key",
				colPRSecretRef: "providers/" + ownRef, colPRState: ProviderRecordActive,
				colPRNameSlot:   ownedProviderNameSlot(ProviderKindAnthropic, "Owen Second Key", owenP.UserID.String()),
				colPRProbeState: ProbeNever, colPROwnerPerson: owenP.UserID.String(),
			}); err != nil {
				t.Errorf("confined Owen Create(own) = %v, want nil", err)
			}
			ref := newProviderRecordRef()
			if _, err := repo.Create(ctx, model.Record{
				colPRRef: ref, colPRKind: ProviderKindAnthropic, colPRDisplayName: "smuggled-empty",
				colPRSecretRef: "providers/" + ref, colPRState: ProviderRecordActive,
				colPRNameSlot:   activeProviderNameSlot(ProviderKindAnthropic, "smuggled-empty"),
				colPRProbeState: ProbeNever, colPROwnerPerson: "",
			}); !errors.Is(err, store.ErrWorkspaceConfinement) {
				t.Errorf("confined Owen Create(empty owner) = %v, want ErrWorkspaceConfinement", err)
			}
			for name, id := range map[string]model.ID{"org": orgRec.ID, "adopted": adoptedRec.ID, "leo": leoRec.ID} {
				if err := repo.Delete(ctx, id); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("confined Owen Delete(%s) = %v, want ErrNotFound", name, err)
				}
			}
			return nil
		}); err != nil {
		t.Fatalf("confined person mutate check failed: %v", err)
	}
}

// TestConfinedDepartmentReadinessLaunchAndRefusals proves the Business department-assigned
// provider journey on the real SQLite store and mounted HTTP API, plus all remaining refusals:
//   - confined member (Olivia), confined developer (Owen), and confined department admin (Priya)
//     in Finance each get 200 readiness with ONLY Finance's assigned provider (plus Owen's own
//     key), resolve their prepared profile via GET preview, and launch a run (201) on it, while
//     remaining refused on what is the organization's (POST /provider-profiles/resolve, an
//     organization key, POST /runs without a profile or a key of their own) and direct reads of
//     the organization's keys; the profile assigned to their department they do read, and a
//     provider of their own is theirs to add (TestAPersonOfADepartmentAddsTheirOwnProvider);
//   - person A vs person B (same department and across departments) cannot read, list, or
//     learn of each other's provider keys, accounts, or profiles;
//   - unassigned organization providers (even shared: true under Business provider grants) and
//     other departments' providers are never returned;
//   - a person in two departments sees both departments' providers and no third department's;
//   - a person in no department sees no unassigned organization providers and only their own keys.
func TestConfinedDepartmentReadinessLaunchAndRefusals(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	f.authr.SetMemberRoleGate(func() error { return nil })
	WithProviderSecretVault(newFakeVault())(f.m)
	WithProviderProbe(&fakeProbe{result: ProviderProbeResult{Models: []string{"finance-model"}}})(f.m)
	WithProviderDriver(NewCodexDriver())(f.m)
	WithRunner(&fakeRunner{})(f.m)
	WithCredentialSource(staticCred())(f.m)
	WithSessionWorkspaceRoot(t.TempDir())(f.m)
	f.m.UseExecutionEnvironmentRef(testEnvRef)
	f.m.UseProfileHomesRoot(t.TempDir())
	f.m.UseToolLoginsRoot(t.TempDir())
	acctHomeRoot(t, f.m)
	f.m.rt.OrganizationKeys = func() error { return nil }
	f.m.rt.ProvidersGranted = func() bool { return true }
	stub := &loginStub{installed: map[string]bool{"claude": true, "codex": true}}
	f.m.ToolLogin = stub.status

	access := &deptProviderAccess{
		keyDepts:    map[string][]model.ID{},
		toolDepts:   map[string][]model.ID{},
		memberDepts: map[model.ID][]model.ID{},
	}
	f.m.rt.ProfileAccess = access

	admin := f.adminLogin()
	tenant := f.createOrg(admin, "confined-readiness")
	hdr := tenantHdr(tenant)
	ctx := t.Context()

	var finance, legal, operations model.ID
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		for slug, dst := range map[string]*model.ID{"finance": &finance, "legal": &legal, "operations": &operations} {
			ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive})
			if err != nil {
				return err
			}
			*dst = ws.ID
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Organization providers: one assigned to Finance (Anthropic), one to Operations (OpenAI),
	// one to Legal (Anthropic), and one unshared unassigned organization key (closed under the
	// per-key rule, whereas a shared unassigned key stays open to everyone per docs/editions.md).
	createOrgKey := func(kind, name string, shared bool) ProviderRecord {
		t.Helper()
		rec := mustCreateRecord(t, f.m, tenant, CreateProviderRecordInput{
			Kind: kind, DisplayName: name, APIKey: testProviderKey,
		})
		if shared {
			yes := true
			if _, err := f.m.PatchProviderRecord(ctx, tenant, rec.Ref, ProviderRecordPatch{Shared: &yes}); err != nil {
				t.Fatal(err)
			}
		}
		return rec
	}
	finKey := createOrgKey(ProviderKindAnthropic, "Finance Models", false)
	opsKey := createOrgKey(ProviderKindOpenAI, "Operations Models", false)
	legKey := createOrgKey(ProviderKindAnthropic, "Legal Models", false)
	unassignedKey := createOrgKey(ProviderKindOpenAI, "Unassigned Org OpenAI", false)

	// Prepared profiles on the org keys (as the product prepares assigned providers).
	makeKeyProfile := func(driver string, rec ProviderRecord) ProviderProfile {
		t.Helper()
		p, err := f.m.CreateProfile(ctx, tenant, CreateProfileInput{
			Driver: driver, EnvironmentRef: testEnvRef, AuthSource: AuthSourceManagedInjection,
			ProviderRecordRef: rec.Ref, DisplayName: rec.DisplayName,
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	finProf := makeKeyProfile("claude", finKey)
	opsProf := makeKeyProfile("codex", opsKey)
	legProf := makeKeyProfile("claude", legKey)
	unassignedProf := makeKeyProfile("codex", unassignedKey)

	// Assign each department's provider key and profile.
	access.keyDepts[finKey.Ref] = []model.ID{finance}
	access.keyDepts[finProf.Ref] = []model.ID{finance}
	access.keyDepts[opsKey.Ref] = []model.ID{operations}
	access.keyDepts[opsProf.Ref] = []model.ID{operations}
	access.keyDepts[legKey.Ref] = []model.ID{legal}
	access.keyDepts[legProf.Ref] = []model.ID{legal}

	// People:
	// - olivia: confined member in Finance
	// - owen: confined developer (editor) in Finance (colleague of Olivia; adds own OpenAI key & account)
	// - priya: confined department administrator (admin) in Finance
	// - ava: confined member in Legal
	// - leo: confined editor in Legal (adds own OpenAI key & account)
	// - dana: confined member in Finance AND also a member of Operations (two departments)
	// - nadia: unconfined member in NO department (no assignments)
	// - sam: unconfined editor in NO department (adds own Anthropic key)
	// - alex: unconfined administrator in NO department
	oliviaTok := f.memberAs(t, admin, tenant, "olivia@corp.test", finance, auth.RoleMember)
	owenTok := f.memberAs(t, admin, tenant, "owen@corp.test", finance, auth.RoleEditor)
	priyaTok := f.memberAs(t, admin, tenant, "priya@corp.test", finance, auth.RoleAdmin)
	avaTok := f.memberAs(t, admin, tenant, "ava@corp.test", legal, auth.RoleMember)
	leoTok := f.memberAs(t, admin, tenant, "leo@corp.test", legal, auth.RoleEditor)
	danaTok := f.memberAs(t, admin, tenant, "dana@corp.test", finance, auth.RoleMember)
	nadiaTok := f.memberAs(t, admin, tenant, "nadia@corp.test", "", auth.RoleMember)
	samTok := f.memberAs(t, admin, tenant, "sam@corp.test", "", auth.RoleEditor)
	alexTok := f.memberAs(t, admin, tenant, "alex@corp.test", "", auth.RoleAdmin)

	userIDOf := func(tok string) model.ID {
		t.Helper()
		p, err := f.authr.Authenticate(ctx, tok)
		if err != nil {
			t.Fatal(err)
		}
		return p.UserID
	}
	owenID, leoID, danaID, samID := userIDOf(owenTok), userIDOf(leoTok), userIDOf(danaTok), userIDOf(samTok)
	access.memberDepts[danaID] = []model.ID{finance, operations}

	// Personal keys and personal accounts for Owen (Finance), Leo (Legal), and Sam (no dept).
	owenKey := mustCreateRecord(t, f.m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindOpenAI, DisplayName: "Owen Personal OpenAI", APIKey: testProviderKey,
		ownerPerson: owenID.String(),
	})
	leoKey := mustCreateRecord(t, f.m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindOpenAI, DisplayName: "Leo Personal OpenAI", APIKey: testProviderKey,
		ownerPerson: leoID.String(),
	})
	samKey := mustCreateRecord(t, f.m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindAnthropic, DisplayName: "Sam Personal Anthropic", APIKey: testProviderKey,
		ownerPerson: samID.String(),
	})
	adminP, err := f.authr.Authenticate(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	createOwnAccount := func(who string, ownerID model.ID, driver string) string {
		t.Helper()
		acct, err := f.m.CreateProviderAccount(ctx, adminP, tenant, CreateProviderAccountInput{
			Driver: driver, EnvironmentRef: testEnvRef, Owner: ownerID,
		})
		if err != nil {
			t.Fatalf("%s CreateProviderAccount = %v", who, err)
		}
		return acct.Ref
	}
	owenAcct := createOwnAccount("owen", owenID, "codex")
	leoAcct := createOwnAccount("leo", leoID, "codex")

	type toolRow struct {
		Driver   string `json:"driver"`
		Ready    bool   `json:"ready"`
		Reason   string `json:"reason"`
		Code     string `json:"code"`
		Provider *struct {
			ProviderRef string `json:"provider_ref"`
			DisplayName string `json:"display_name"`
		} `json:"provider"`
	}
	readiness := func(who, tok string) (map[string]toolRow, string) {
		t.Helper()
		r := f.do(http.MethodGet, "/v1/m/sessions/provider-profiles/readiness", tok, hdr)
		if r.code != http.StatusOK {
			t.Fatalf("%s GET /provider-profiles/readiness = %d %s, want 200", who, r.code, r.raw)
		}
		var parsed struct {
			Tools []toolRow `json:"tools"`
		}
		if err := json.Unmarshal([]byte(r.raw), &parsed); err != nil {
			t.Fatalf("%s decode readiness: %v (%s)", who, err, r.raw)
		}
		out := make(map[string]toolRow, len(parsed.Tools))
		for _, tr := range parsed.Tools {
			out[tr.Driver] = tr
		}
		return out, r.raw
	}
	assertReadyProvider := func(who string, tools map[string]toolRow, raw, driver, wantRef string) {
		t.Helper()
		tr, ok := tools[driver]
		if !ok || !tr.Ready || tr.Provider == nil || tr.Provider.ProviderRef != wantRef {
			t.Errorf("%s readiness[%s] = %+v (present=%v), want ready on %s; raw=%s", who, driver, tr, ok, wantRef, raw)
		}
	}
	assertNotReady := func(who string, tools map[string]toolRow, raw, driver string) {
		t.Helper()
		if tr, ok := tools[driver]; ok && tr.Ready {
			t.Errorf("%s readiness[%s] is ready (%+v), want not ready; raw=%s", who, driver, tr, raw)
		}
	}
	assertNeverMentions := func(who, raw string, forbidden ...string) {
		t.Helper()
		for _, secret := range forbidden {
			if strings.Contains(raw, secret) {
				t.Errorf("%s response disclosed %q: %s", who, secret, raw)
			}
		}
	}

	// 1. Confined Finance member Olivia, developer Owen, and department admin Priya:
	// all three get 200 readiness with Finance Models on claude, resolve finProf via GET
	// preview, start a session on finProf (201), and remain refused on what is the
	// organization's (POST /provider-profiles/resolve, POST /providers for the organization,
	// POST /runs without profile) and direct reads of the organization's key.
	oliviaTools, oliviaRaw := readiness("Finance member Olivia", oliviaTok)
	assertReadyProvider("Finance member Olivia", oliviaTools, oliviaRaw, "claude", finKey.Ref)
	assertNotReady("Finance member Olivia", oliviaTools, oliviaRaw, "codex")
	assertNeverMentions("Finance member Olivia", oliviaRaw,
		owenKey.Ref, owenKey.DisplayName, leoKey.Ref, leoKey.DisplayName,
		opsKey.Ref, opsKey.DisplayName, legKey.Ref, legKey.DisplayName,
		unassignedKey.Ref, unassignedKey.DisplayName, samKey.Ref)

	priyaTools, priyaRaw := readiness("Finance dept admin Priya", priyaTok)
	assertReadyProvider("Finance dept admin Priya", priyaTools, priyaRaw, "claude", finKey.Ref)
	assertNotReady("Finance dept admin Priya", priyaTools, priyaRaw, "codex")
	assertNeverMentions("Finance dept admin Priya", priyaRaw,
		owenKey.Ref, owenKey.DisplayName, leoKey.Ref, leoKey.DisplayName,
		opsKey.Ref, opsKey.DisplayName, legKey.Ref, legKey.DisplayName,
		unassignedKey.Ref, unassignedKey.DisplayName, samKey.Ref)

	for _, caller := range []struct {
		who          string
		tok          string
		providerCode int
		unassignedOK bool
	}{
		{"Finance member Olivia", oliviaTok, http.StatusForbidden, false},
		{"Finance developer Owen", owenTok, http.StatusNotFound, true},
		{"Finance dept admin Priya", priyaTok, http.StatusNotFound, false},
	} {
		prev := f.do(http.MethodGet, "/v1/m/sessions/provider-profiles/resolve?driver=claude", caller.tok, hdr)
		if prev.code != http.StatusOK || !strings.Contains(prev.raw, finProf.Ref) {
			t.Errorf("%s preview claude = %d %s, want 200 with %s", caller.who, prev.code, prev.raw, finProf.Ref)
		}
		if !caller.unassignedOK {
			// Nothing of Codex reaches them: they are told to sign in an account of their own or
			// ask an administrator, as any member is, whatever other departments hold.
			if r := f.do(http.MethodGet, "/v1/m/sessions/provider-profiles/resolve?driver=codex", caller.tok, hdr); r.code != http.StatusConflict || errCodeOf(r) != resolveCodeSignInRequired || strings.Contains(r.raw, "workspace_confined") {
				t.Errorf("%s preview codex = %d %s, want 409 %s", caller.who, r.code, r.raw, resolveCodeSignInRequired)
			}
		}
		if r := f.doJSON(http.MethodPost, "/v1/m/sessions/runs", caller.tok, map[string]any{
			"provider_profile_ref": finProf.Ref, "transport": "stream-json", "permission_mode": "default", "isolation": "native",
		}, hdr); r.code != http.StatusCreated {
			t.Errorf("%s POST /runs with prepared %s = %d %s, want 201", caller.who, finProf.Ref, r.code, r.raw)
		}
		if r := f.doJSON(http.MethodPost, "/v1/m/sessions/runs", caller.tok, map[string]any{
			"transport": "stream-json", "permission_mode": "default", "isolation": "native",
		}, hdr); r.code != http.StatusBadRequest {
			t.Errorf("%s POST /runs without profile = %d %s, want 400 (no profile write under confinement)", caller.who, r.code, r.raw)
		}
		if r := f.doJSON(http.MethodPost, "/v1/m/sessions/provider-profiles/resolve", caller.tok, map[string]any{"driver": "claude"}, hdr); r.code != http.StatusForbidden {
			t.Errorf("%s POST /provider-profiles/resolve = %d %s, want 403", caller.who, r.code, r.raw)
		}
		if r := f.doJSON(http.MethodPost, "/v1/m/sessions/providers", caller.tok, map[string]any{
			"kind": "anthropic", "display_name": caller.who + " org", "api_key": testProviderKey, "organization": true,
		}, hdr); r.code != http.StatusForbidden {
			t.Errorf("%s POST /providers (org) = %d %s, want 403", caller.who, r.code, r.raw)
		}
		if r := f.do(http.MethodGet, "/v1/m/sessions/providers/"+finKey.Ref, caller.tok, hdr); r.code != caller.providerCode {
			t.Errorf("%s GET /providers/%s (org key) = %d %s, want %d", caller.who, finKey.Ref, r.code, r.raw, caller.providerCode)
		}
		// The profile their department was assigned is theirs to read, as the preview names it:
		// itself, its models, its readiness and its place in the list. Any other stays unknown.
		for route, want := range map[string]string{"": finProf.Ref, "/models": "finance-model", "/launch-readiness": "", "/host-tools": ""} {
			if r := f.do(http.MethodGet, "/v1/m/sessions/provider-profiles/"+finProf.Ref+route, caller.tok, hdr); r.code != http.StatusOK || !strings.Contains(r.raw, want) {
				t.Errorf("%s GET /provider-profiles/<assigned>%s = %d %s, want 200 with %q", caller.who, route, r.code, r.raw, want)
			}
			for name, other := range map[string]string{"operations": opsProf.Ref, "legal": legProf.Ref, "unassigned": unassignedProf.Ref} {
				if r := f.do(http.MethodGet, "/v1/m/sessions/provider-profiles/"+other+route, caller.tok, hdr); r.code != http.StatusNotFound {
					t.Errorf("%s GET /provider-profiles/<%s>%s = %d %s, want 404", caller.who, name, route, r.code, r.raw)
				}
			}
		}
		if r := f.do(http.MethodGet, "/v1/m/sessions/provider-profiles", caller.tok, hdr); r.code != http.StatusOK || !strings.Contains(r.raw, finProf.Ref) {
			t.Errorf("%s GET /provider-profiles = %d %s, want 200 with the assigned %s", caller.who, r.code, r.raw, finProf.Ref)
		} else {
			assertNeverMentions(caller.who+" GET /provider-profiles", r.raw, opsProf.Ref, legProf.Ref, unassignedProf.Ref, leoAcct)
		}
	}
	// The refusal names the rule to a person whose role includes the permission: their
	// placement, which an administrator can find and change.
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/provider-profiles/resolve", owenTok, map[string]any{"driver": "claude"}, hdr); !strings.Contains(r.raw, "you are placed in a department") {
		t.Errorf("Owen POST /provider-profiles/resolve = %d %s, want the placement in a department named", r.code, r.raw)
	}
	// THE PROFILE SET-UP AND THE ORGANIZATION'S KEYS ARE NO DOORS OF A PERSON PLACED IN A
	// DEPARTMENT. whoami leaves these permissions out of their grant (auth.ConfinementRemoves)
	// because every route and check that asks them refuses them: each acts on what belongs to
	// the whole organization. The console reads the set and asks none of these: it starts on the
	// profile an administrator prepared (the preview, a read).
	refused := []auth.Permission{permProfileWrite, permProviderAdmin}
	census := sessionRouteCensus{}
	f.m.APIRoutes(census)
	doors := map[auth.Permission][]string{}
	for route, r := range census {
		if slices.Contains(refused, r.perm) {
			doors[r.perm] = append(doors[r.perm], route)
		}
	}
	sort.Strings(doors[permProfileWrite])
	if len(doors[permProfileWrite]) < 3 {
		t.Fatalf("routes asking %s = %v, want at least 3", permProfileWrite, doors[permProfileWrite])
	}
	fill := strings.NewReplacer("{ref}", "none-such", "{id}", "signin-none", "{driver}", "claude")
	for _, caller := range []struct{ who, tok string }{
		{"Finance member Olivia", oliviaTok}, {"Finance developer Owen", owenTok}, {"Finance dept admin Priya", priyaTok},
	} {
		granted := whoamiPerms(t, f, caller.tok, hdr)
		for _, perm := range refused {
			if granted[string(perm)] {
				t.Errorf("%s whoami grants %s, which every route of it refuses them", caller.who, perm)
			}
			for _, route := range doors[perm] {
				method, path, _ := strings.Cut(route, " ")
				if r := f.doJSON(method, "/v1/m/sessions"+fill.Replace(path), caller.tok, map[string]any{"driver": "claude"}, hdr); r.code != http.StatusForbidden {
					t.Errorf("%s %s = %d %s, want 403", caller.who, route, r.code, r.raw)
				}
			}
		}
		if !granted[string(permRunWrite)] || !granted[string(permProfileRead)] {
			t.Errorf("%s whoami lacks %s or %s: the launch on a prepared profile must stay", caller.who, permRunWrite, permProfileRead)
		}
	}
	// In no department, an editor's role sets profiles up and an administrator's also holds the
	// organization's keys.
	for _, caller := range []struct {
		who, tok string
		holds    []auth.Permission
	}{
		{"Sam (an editor in no department)", samTok, []auth.Permission{permProfileWrite}},
		{"Alex (an administrator in no department)", alexTok, refused},
	} {
		granted := whoamiPerms(t, f, caller.tok, hdr)
		for _, perm := range caller.holds {
			if !granted[string(perm)] {
				t.Errorf("%s whoami lacks %s; the removal must touch confined grants only", caller.who, perm)
			}
		}
	}
	if r := f.do(http.MethodGet, "/v1/m/sessions/providers", oliviaTok, hdr); r.code != http.StatusForbidden {
		t.Errorf("Olivia GET /providers = %d %s, want 403", r.code, r.raw)
	}
	if r := f.do(http.MethodGet, "/v1/m/sessions/providers", priyaTok, hdr); r.code != http.StatusOK {
		t.Errorf("Priya GET /providers = %d %s, want 200 (empty own list)", r.code, r.raw)
	} else {
		assertNeverMentions("Priya GET /providers", r.raw, finKey.Ref, opsKey.Ref, legKey.Ref, unassignedKey.Ref, owenKey.Ref, leoKey.Ref, samKey.Ref)
	}

	// 2. Confined Finance editor Owen (Person A) vs colleague Olivia and Legal editor Leo (Person B):
	// Owen sees Finance Models for claude AND his own OpenAI key for codex; never Leo's or org keys.
	owenTools, owenRaw := readiness("Finance editor Owen", owenTok)
	assertReadyProvider("Finance editor Owen", owenTools, owenRaw, "claude", finKey.Ref)
	assertReadyProvider("Finance editor Owen", owenTools, owenRaw, "codex", owenKey.Ref)
	assertNeverMentions("Finance editor Owen", owenRaw,
		leoKey.Ref, leoKey.DisplayName, opsKey.Ref, legKey.Ref, unassignedKey.Ref, samKey.Ref)

	// Owen's own key listing / get / accounts / profiles never disclose Leo's, Sam's, or other dept keys/profiles.
	if r := f.do(http.MethodGet, "/v1/m/sessions/providers", owenTok, hdr); r.code != http.StatusOK {
		t.Errorf("Owen GET /providers = %d %s, want 200", r.code, r.raw)
	} else {
		if !strings.Contains(r.raw, owenKey.Ref) {
			t.Errorf("Owen GET /providers omitted his own key %s: %s", owenKey.Ref, r.raw)
		}
		assertNeverMentions("Owen GET /providers", r.raw,
			leoKey.Ref, samKey.Ref, finKey.Ref, opsKey.Ref, legKey.Ref, unassignedKey.Ref)
	}
	for name, ref := range map[string]string{
		"leo personal key": leoKey.Ref, "sam personal key": samKey.Ref,
		"ops org key": opsKey.Ref, "legal org key": legKey.Ref, "unassigned org key": unassignedKey.Ref,
	} {
		if r := f.do(http.MethodGet, "/v1/m/sessions/providers/"+ref, owenTok, hdr); r.code != http.StatusNotFound {
			t.Errorf("Owen GET /providers/%s (%s) = %d %s, want 404", ref, name, r.code, r.raw)
		}
	}
	if r := f.do(http.MethodGet, "/v1/m/sessions/provider-accounts", owenTok, hdr); r.code != http.StatusOK {
		t.Errorf("Owen GET /provider-accounts = %d %s, want 200", r.code, r.raw)
	} else {
		if !strings.Contains(r.raw, owenAcct) {
			t.Errorf("Owen GET /provider-accounts omitted his own account %s: %s", owenAcct, r.raw)
		}
		assertNeverMentions("Owen GET /provider-accounts", r.raw, leoAcct, finProf.Ref, opsProf.Ref, legProf.Ref, unassignedProf.Ref)
	}
	if r := f.do(http.MethodGet, "/v1/m/sessions/provider-accounts/"+leoAcct, owenTok, hdr); r.code != http.StatusNotFound {
		t.Errorf("Owen GET /provider-accounts/%s (Leo's account) = %d %s, want 404", leoAcct, r.code, r.raw)
	}
	if r := f.do(http.MethodGet, "/v1/m/sessions/provider-profiles", owenTok, hdr); r.code != http.StatusOK {
		t.Errorf("Owen GET /provider-profiles = %d %s, want 200", r.code, r.raw)
	} else {
		assertNeverMentions("Owen GET /provider-profiles", r.raw, leoAcct, opsProf.Ref, legProf.Ref, unassignedProf.Ref)
	}
	for name, ref := range map[string]string{"leo account": leoAcct, "ops profile": opsProf.Ref, "legal profile": legProf.Ref, "unassigned profile": unassignedProf.Ref} {
		if r := f.do(http.MethodGet, "/v1/m/sessions/provider-profiles/"+ref, owenTok, hdr); r.code != http.StatusNotFound {
			t.Errorf("Owen GET /provider-profiles/%s (%s) = %d %s, want 404", ref, name, r.code, r.raw)
		}
	}

	// Same-department colleague Olivia cannot list or read Owen's personal account or profile.
	if r := f.do(http.MethodGet, "/v1/m/sessions/provider-profiles", oliviaTok, hdr); r.code != http.StatusOK {
		t.Errorf("Olivia GET /provider-profiles = %d %s, want 200", r.code, r.raw)
	} else {
		assertNeverMentions("Olivia GET /provider-profiles", r.raw, owenAcct, leoAcct, opsProf.Ref, legProf.Ref, unassignedProf.Ref)
	}
	for name, ref := range map[string]string{"owen account": owenAcct, "leo account": leoAcct, "ops profile": opsProf.Ref, "legal profile": legProf.Ref, "unassigned profile": unassignedProf.Ref} {
		if r := f.do(http.MethodGet, "/v1/m/sessions/provider-profiles/"+ref, oliviaTok, hdr); r.code != http.StatusNotFound {
			t.Errorf("Olivia GET /provider-profiles/%s (%s) = %d %s, want 404", ref, name, r.code, r.raw)
		}
	}

	// Legal member Ava: sees Legal Models on claude, NEVER Finance/Operations/unassigned/Leo/Owen keys.
	avaTools, avaRaw := readiness("Legal member Ava", avaTok)
	assertReadyProvider("Legal member Ava", avaTools, avaRaw, "claude", legKey.Ref)
	assertNotReady("Legal member Ava", avaTools, avaRaw, "codex")
	assertNeverMentions("Legal member Ava", avaRaw,
		finKey.Ref, finKey.DisplayName, opsKey.Ref, opsKey.DisplayName,
		unassignedKey.Ref, unassignedKey.DisplayName, owenKey.Ref, leoKey.Ref, samKey.Ref)

	// Legal editor Leo sees Legal Models + his own OpenAI key; never Owen's or Finance's.
	leoTools, leoRaw := readiness("Legal editor Leo", leoTok)
	assertReadyProvider("Legal editor Leo", leoTools, leoRaw, "claude", legKey.Ref)
	assertReadyProvider("Legal editor Leo", leoTools, leoRaw, "codex", leoKey.Ref)
	assertNeverMentions("Legal editor Leo", leoRaw, owenKey.Ref, finKey.Ref, opsKey.Ref, unassignedKey.Ref, samKey.Ref)
	if r := f.do(http.MethodGet, "/v1/m/sessions/providers/"+owenKey.Ref, leoTok, hdr); r.code != http.StatusNotFound {
		t.Errorf("Leo GET /providers/%s (Owen's key) = %d %s, want 404", owenKey.Ref, r.code, r.raw)
	}

	// 3. Person in TWO departments (Dana: Finance + Operations):
	// sees Finance Models (claude) AND Operations Models (codex); NEVER Legal, unassigned, or personal keys.
	danaTools, danaRaw := readiness("Two-department member Dana", danaTok)
	assertReadyProvider("Two-department member Dana", danaTools, danaRaw, "claude", finKey.Ref)
	assertReadyProvider("Two-department member Dana", danaTools, danaRaw, "codex", opsKey.Ref)
	assertNeverMentions("Two-department member Dana", danaRaw,
		legKey.Ref, legKey.DisplayName, unassignedKey.Ref, unassignedKey.DisplayName,
		owenKey.Ref, leoKey.Ref, samKey.Ref)

	// 4. People in NO department:
	// - Nadia (member, no assignments, no own key): 200 with zero ready tools, never sees unassigned shared org key.
	nadiaTools, nadiaRaw := readiness("No-department member Nadia", nadiaTok)
	assertNotReady("No-department member Nadia", nadiaTools, nadiaRaw, "claude")
	assertNotReady("No-department member Nadia", nadiaTools, nadiaRaw, "codex")
	assertNeverMentions("No-department member Nadia", nadiaRaw,
		finKey.Ref, opsKey.Ref, legKey.Ref, unassignedKey.Ref, owenKey.Ref, leoKey.Ref, samKey.Ref)

	// - Sam (editor, no department, owns Sam Personal Anthropic): 200 with ONLY Sam's key on claude,
	//   never unassigned shared org key, never any department key, never Owen's or Leo's key.
	samTools, samRaw := readiness("No-department editor Sam", samTok)
	assertReadyProvider("No-department editor Sam", samTools, samRaw, "claude", samKey.Ref)
	assertNotReady("No-department editor Sam", samTools, samRaw, "codex")
	assertNeverMentions("No-department editor Sam", samRaw,
		finKey.Ref, opsKey.Ref, legKey.Ref, unassignedKey.Ref, owenKey.Ref, leoKey.Ref)
	for name, ref := range map[string]string{"owen key": owenKey.Ref, "leo key": leoKey.Ref, "unassigned org key": unassignedKey.Ref} {
		if r := f.do(http.MethodGet, "/v1/m/sessions/providers/"+ref, samTok, hdr); r.code != http.StatusNotFound {
			t.Errorf("Sam GET /providers/%s (%s) = %d %s, want 404", ref, name, r.code, r.raw)
		}
	}
	if r := f.do(http.MethodGet, "/v1/m/sessions/providers", samTok, hdr); r.code != http.StatusOK {
		t.Errorf("Sam GET /providers = %d %s, want 200", r.code, r.raw)
	} else {
		if !strings.Contains(r.raw, samKey.Ref) {
			t.Errorf("Sam GET /providers omitted his own key %s: %s", samKey.Ref, r.raw)
		}
		assertNeverMentions("Sam GET /providers", r.raw, owenKey.Ref, leoKey.Ref, finKey.Ref, opsKey.Ref, legKey.Ref, unassignedKey.Ref)
	}
	if r := f.do(http.MethodGet, "/v1/m/sessions/provider-accounts/mine", samTok, hdr); r.code != http.StatusOK {
		t.Errorf("Sam GET /provider-accounts/mine = %d %s, want 200", r.code, r.raw)
	} else {
		assertNeverMentions("Sam GET /provider-accounts/mine", r.raw, owenAcct, leoAcct)
	}
	for name, ref := range map[string]string{"owen account": owenAcct, "leo account": leoAcct} {
		if r := f.do(http.MethodGet, "/v1/m/sessions/provider-profiles/"+ref, samTok, hdr); r.code != http.StatusNotFound {
			t.Errorf("Sam GET /provider-profiles/%s (%s) = %d %s, want 404", ref, name, r.code, r.raw)
		}
	}

	// 5. Tool restriction (restrict claude to Finance only): Legal member Ava still gets 200
	// (not 403 workspace_confined) via visibleOrOwnKey, with claude withheld.
	access.mu.Lock()
	access.toolDepts["claude"] = []model.ID{finance}
	access.mu.Unlock()
	avaAfterTools, avaAfterRaw := readiness("Legal member Ava after claude restricted", avaTok)
	assertNotReady("Legal member Ava after claude restricted", avaAfterTools, avaAfterRaw, "claude")
	assertNotReady("Legal member Ava after claude restricted", avaAfterTools, avaAfterRaw, "codex")
	assertNeverMentions("Legal member Ava after claude restricted", avaAfterRaw, finKey.Ref, opsKey.Ref, legKey.Ref, unassignedKey.Ref, owenKey.Ref, leoKey.Ref)
}

// whoamiPerms is the permission set whoami reports for the caller's one grant.
func whoamiPerms(t *testing.T, f *streamConfinementFixture, tok string, hdr map[string]string) map[string]bool {
	t.Helper()
	who := f.do(http.MethodGet, "/v1/auth/whoami", tok, hdr)
	grants, _ := who.body["grants"].([]any)
	if who.code != http.StatusOK || len(grants) != 1 {
		t.Fatalf("whoami = %d %s, want one grant", who.code, who.raw)
	}
	grant, _ := grants[0].(map[string]any)
	perms, _ := grant["permissions"].([]any)
	out := make(map[string]bool, len(perms))
	for _, p := range perms {
		if s, ok := p.(string); ok {
			out[s] = true
		}
	}
	return out
}
