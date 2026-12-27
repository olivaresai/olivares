// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A person's providers and profiles are their own, the administrator's included: on a
// server that does not share providers, a key a person adds and the profile they make on it
// are theirs. Another person, an organization's owner and the deployment's administrator
// included, neither lists, reads, tests, binds, defaults to nor launches on them; the person
// keeps all of it.

type twoPeopleKeys struct {
	h                    *harness
	m                    *Module
	tenant               model.TenantID
	root, marta, ivan    string
	record, profile, key string
}

func ivanAddsHisOwnKey(t *testing.T) twoPeopleKeys {
	t.Helper()
	m := New(WithProviderSecretVault(newFakeVault()), WithProviderProbe(&fakeProbe{}),
		WithRunner(&fakeRunner{}), WithCredentialSource(&countingCredentialSource{}))
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	m.UseProfileHomesRoot(filepath.Join(t.TempDir(), "profile-homes"))
	if err := m.UsePersonalFilesRoot(filepath.Join(t.TempDir(), "files")); err != nil {
		t.Fatal(err)
	}
	// The tools are installed and signed in nowhere: only a key runs them.
	m.ToolLogin = func(context.Context, model.TenantID, string) (bool, bool, error) { return true, false, nil }
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, false, nil }
	root := h.adminLogin()
	tenant := h.createOrg(root, "two-people")
	marta := h.userToken(root, tenant, "marta@two.test", auth.RoleOwner)
	ivan := h.userToken(root, tenant, "ivan@two.test", auth.RoleEditor)
	hdr := tenantHdr(tenant)
	rec := h.doJSON("POST", "/v1/m/sessions/providers", ivan, map[string]any{
		"kind": "openai", "display_name": "Zen libre de Ivan", "api_key": testProviderKey, "default_model": "ivan-model",
	}, hdr)
	if rec.code != http.StatusCreated {
		t.Fatalf("ivan adds his key = %d %s", rec.code, rec.raw)
	}
	ref := rec.body["provider_ref"].(string)
	prof := h.doJSON("POST", "/v1/m/sessions/provider-profiles", ivan, map[string]any{
		"driver": "codex", "auth_source": AuthSourceManagedInjection, "provider_record_ref": ref,
	}, hdr)
	if prof.code != http.StatusCreated {
		t.Fatalf("ivan's profile on his key = %d %s", prof.code, prof.raw)
	}
	return twoPeopleKeys{h: h, m: m, tenant: tenant, root: root, marta: marta, ivan: ivan,
		record: ref, profile: prof.body["profile_ref"].(string), key: testProviderKey[len(testProviderKey)-4:]}
}

func TestAnAdministratorNeitherListsNorReadsAnotherPersonsKeyOrProfile(t *testing.T) {
	k := ivanAddsHisOwnKey(t)
	hdr := tenantHdr(k.tenant)
	for who, token := range map[string]string{"the organization's owner": k.marta, "the deployment administrator": k.root} {
		providers := k.h.do("GET", "/v1/m/sessions/providers", token, hdr)
		if providers.code != http.StatusOK || strings.Contains(providers.raw, k.record) || strings.Contains(providers.raw, "Zen libre de Ivan") ||
			strings.Contains(providers.raw, "ivan-model") || strings.Contains(providers.raw, k.key) {
			t.Errorf("%s's providers = %d %s, want none of Ivan's", who, providers.code, providers.raw)
		}
		if one := k.h.do("GET", "/v1/m/sessions/providers/"+k.record, token, hdr); one.code != http.StatusNotFound {
			t.Errorf("%s reading Ivan's key = %d %s, want 404", who, one.code, one.raw)
		}
		if tested := k.h.doJSON("POST", "/v1/m/sessions/providers/"+k.record+"/test", token, map[string]any{}, hdr); tested.code != http.StatusNotFound {
			t.Errorf("%s testing Ivan's key = %d %s, want 404", who, tested.code, tested.raw)
		}
		profiles := k.h.do("GET", "/v1/m/sessions/provider-profiles", token, hdr)
		if profiles.code != http.StatusOK || strings.Contains(profiles.raw, k.profile) || strings.Contains(profiles.raw, k.record) {
			t.Errorf("%s's profiles = %d %s, want none of Ivan's", who, profiles.code, profiles.raw)
		}
		if one := k.h.do("GET", "/v1/m/sessions/provider-profiles/"+k.profile, token, hdr); one.code != http.StatusNotFound {
			t.Errorf("%s reading Ivan's profile = %d %s, want 404", who, one.code, one.raw)
		}
	}
	// Ivan keeps all of it.
	if providers := k.h.do("GET", "/v1/m/sessions/providers", k.ivan, hdr); !strings.Contains(providers.raw, k.record) {
		t.Errorf("Ivan's own providers = %d %s, want his key", providers.code, providers.raw)
	}
	if profiles := k.h.do("GET", "/v1/m/sessions/provider-profiles", k.ivan, hdr); !strings.Contains(profiles.raw, k.profile) {
		t.Errorf("Ivan's own profiles = %d %s, want his profile", profiles.code, profiles.raw)
	}
}

func TestAnAdministratorNeitherDefaultsToNorBindsAnotherPersonsKey(t *testing.T) {
	k := ivanAddsHisOwnKey(t)
	hdr := tenantHdr(k.tenant)
	for who, token := range map[string]string{"the organization's owner": k.marta, "the deployment administrator": k.root} {
		resolve := k.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", token, map[string]any{"driver": "codex"}, hdr)
		if strings.Contains(resolve.raw, k.record) || strings.Contains(resolve.raw, k.profile) || strings.Contains(resolve.raw, "ivan-model") {
			t.Errorf("%s's default for Codex = %d %s, want nothing of Ivan's", who, resolve.code, resolve.raw)
		}
		ready := k.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", token, hdr)
		if strings.Contains(ready.raw, k.record) || strings.Contains(ready.raw, "ivan-model") {
			t.Errorf("%s's readiness = %d %s, want nothing of Ivan's", who, ready.code, ready.raw)
		}
		made := k.h.doJSON("POST", "/v1/m/sessions/provider-profiles", token, map[string]any{
			"driver": "codex", "auth_source": AuthSourceManagedInjection, "provider_record_ref": k.record,
		}, hdr)
		if made.code != http.StatusForbidden && made.code != http.StatusNotFound {
			t.Errorf("%s making a profile on Ivan's key = %d %s, want 403 or 404", who, made.code, made.raw)
		}
	}
	// Ivan's own default is his own key.
	resolve := k.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", k.ivan, map[string]any{"driver": "codex"}, hdr)
	if !strings.Contains(resolve.raw, k.profile) {
		t.Errorf("Ivan's default for Codex = %d %s, want his own profile", resolve.code, resolve.raw)
	}
}

// A person's home ("My files") is theirs: nobody else's folder list holds it while they work
// in the organization, an administrator included, so no composer offers or fills in another
// person's folder. Only a leaver's home is found by the administrators
// (TestAnAdministratorFindsOnlyTheHomesOfPeopleWhoLeft).
func TestAnAdministratorDoesNotListAnotherPersonsHome(t *testing.T) {
	k := ivanAddsHisOwnKey(t)
	hdr := tenantHdr(k.tenant)
	luis := k.h.userToken(k.root, k.tenant, "luis@two.test", auth.RoleEditor)
	own := k.h.do("GET", "/v1/m/sessions/workspaces", k.ivan, hdr)
	var home, root string
	for _, item := range own.body["items"].([]any) {
		folder := item.(map[string]any)
		if folder["name"] == personalFolderName {
			home, _ = folder["workspace_ref"].(string)
			root, _ = folder["root_path"].(string)
		}
	}
	if home == "" {
		t.Fatalf("Ivan's folders = %d %s, want his own home", own.code, own.raw)
	}
	for who, token := range map[string]string{"another person": luis, "the organization's owner": k.marta, "the deployment administrator": k.root} {
		got := k.h.do("GET", "/v1/m/sessions/workspaces", token, hdr)
		if got.code != http.StatusOK || strings.Contains(got.raw, home) || (root != "" && strings.Contains(got.raw, root)) {
			t.Errorf("%s's folders = %d %s, want no trace of Ivan's home", who, got.code, got.raw)
		}
	}
}

// A person's own key is theirs to disable, enable and revoke: nobody else sees it, so nobody
// else could. The administrator is refused as for any key they cannot see.
func TestAPersonDisablesAndRevokesTheirOwnKey(t *testing.T) {
	k := ivanAddsHisOwnKey(t)
	hdr := tenantHdr(k.tenant)
	listed := k.h.do("GET", "/v1/m/sessions/providers/"+k.record, k.ivan, hdr)
	if listed.code != http.StatusOK || listed.body["own"] != true {
		t.Fatalf("Ivan's own key = %d %s, want it marked his own", listed.code, listed.raw)
	}
	for who, token := range map[string]string{"the organization's owner": k.marta, "the deployment administrator": k.root} {
		if r := k.h.doJSON("POST", "/v1/m/sessions/providers/"+k.record+"/revoke", token, map[string]any{}, hdr); r.code != http.StatusNotFound && r.code != http.StatusForbidden {
			t.Errorf("%s revoking Ivan's key = %d %s, want 404 or 403", who, r.code, r.raw)
		}
	}
	for _, state := range []string{"disabled", "active"} {
		if r := k.h.doJSON("PATCH", "/v1/m/sessions/providers/"+k.record, k.ivan, map[string]any{"state": state}, hdr); r.code != http.StatusOK || r.body["state"] != state {
			t.Fatalf("Ivan sets his own key %s = %d %s", state, r.code, r.raw)
		}
	}
	if r := k.h.doJSON("POST", "/v1/m/sessions/providers/"+k.record+"/revoke", k.ivan, map[string]any{}, hdr); r.code != http.StatusOK || r.body["state"] != ProviderRecordRevoked {
		t.Fatalf("Ivan revokes his own key = %d %s, want 200 revoked", r.code, r.raw)
	}
}

// A person who is removed takes their own keys with them: the removal's retirement step
// revokes every key they added as their own, which nobody else could use or revoke.
func TestRemovingAPersonRevokesTheirOwnKeys(t *testing.T) {
	k := ivanAddsHisOwnKey(t)
	ctx := context.Background()
	ivan, err := auth.NewAuthenticator(k.h.st, nil).Authenticate(ctx, k.ivan)
	if err != nil {
		t.Fatal(err)
	}
	if err := k.m.Data.Mutate(ctx, k.tenant, func(sc store.Scope) error {
		_, _, err := k.m.removedPersonWithin(ctx, sc, k.tenant, ivan.UserID)
		return err
	}); err != nil {
		t.Fatalf("the removal's retirement of Ivan: %v", err)
	}
	if rec, err := k.m.GetProviderRecord(ctx, k.tenant, k.record); err != nil || rec.State != ProviderRecordRevoked {
		t.Fatalf("Ivan's key after his removal = %+v %v, want revoked", rec, err)
	}
	if !slices.Contains(k.m.RetirementCovers(), "sessions.provider_record.owner_ref") {
		t.Fatal("the retirement step does not declare the key's owner column")
	}
}

// A start that cannot find what it names says which, never a bare «not found»: an AI tool
// account that is gone says what to do, and a folder that is not the caller's (another
// person's home, which does not exist for them) is answered as a folder never registered.
func TestAStartThatCannotFindItsAccountOrFolderSaysWhichAndWhatToDo(t *testing.T) {
	k := ivanAddsHisOwnKey(t)
	hdr := tenantHdr(k.tenant)
	launch := func(token string, body map[string]any) resp {
		body["transport"], body["permission_mode"], body["isolation"] = "stream-json", "default", "native"
		return k.h.doJSON("POST", "/v1/m/sessions/runs", token, body, hdr)
	}
	gone := launch(k.ivan, map[string]any{"provider_profile_ref": profileRefPrefix + model.NewID().String()})
	if gone.code != http.StatusNotFound || !strings.Contains(gone.raw, "AI tool account chosen for this session no longer exists") ||
		!strings.Contains(gone.raw, "Providers") {
		t.Errorf("a start on an account that is gone = %d %s, want which and what to do", gone.code, gone.raw)
	}
	var home string
	for _, item := range k.h.do("GET", "/v1/m/sessions/workspaces", k.ivan, hdr).body["items"].([]any) {
		if folder := item.(map[string]any); folder["name"] == personalFolderName {
			home, _ = folder["workspace_ref"].(string)
		}
	}
	if home == "" {
		t.Fatal("Ivan has no home")
	}
	org := mustCreateRecord(t, k.m, k.tenant, CreateProviderRecordInput{Kind: ProviderKindAnthropic, DisplayName: "Org", APIKey: testProviderKey})
	mine := k.h.doJSON("POST", "/v1/m/sessions/provider-profiles", k.marta, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": org.Ref,
	}, hdr)
	if mine.code != http.StatusCreated {
		t.Fatalf("Marta's profile = %d %s", mine.code, mine.raw)
	}
	// Ivan's home is not Marta's to know of: her start there is answered as a start in a
	// folder never registered, which names the input.
	got := launch(k.marta, map[string]any{"provider_profile_ref": mine.body["profile_ref"], "workspace_ref": home})
	unknown := launch(k.marta, map[string]any{"provider_profile_ref": mine.body["profile_ref"], "workspace_ref": "ws_never_issued"})
	if got.code != http.StatusBadRequest || !strings.Contains(got.raw, "workspace_ref") || got.raw != unknown.raw {
		t.Errorf("Marta's start in Ivan's home = %d %s, want the answer of a folder never registered (%d %s)", got.code, got.raw, unknown.code, unknown.raw)
	}
}

// A key nobody owns (one a token of the engine's own added) is its administrators', deny
// closed: a person who is no administrator neither lists, reads, tests, binds nor defaults to
// it until an administrator gives it to them. It is never everyone's.
func TestAnOwnerlessKeyIsTheAdministratorsOnly(t *testing.T) {
	k := ivanAddsHisOwnKey(t)
	hdr := tenantHdr(k.tenant)
	org := mustCreateRecord(t, k.m, k.tenant, CreateProviderRecordInput{Kind: "openai", DisplayName: "Org key", APIKey: testProviderKey})
	if providers := k.h.do("GET", "/v1/m/sessions/providers", k.ivan, hdr); providers.code != http.StatusOK ||
		strings.Contains(providers.raw, org.Ref) || strings.Contains(providers.raw, "Org key") {
		t.Errorf("Ivan's providers = %d %s, want no key nobody owns", providers.code, providers.raw)
	}
	if one := k.h.do("GET", "/v1/m/sessions/providers/"+org.Ref, k.ivan, hdr); one.code != http.StatusNotFound {
		t.Errorf("Ivan reading the key nobody owns = %d %s, want 404", one.code, one.raw)
	}
	if tested := k.h.doJSON("POST", "/v1/m/sessions/providers/"+org.Ref+"/test", k.ivan, map[string]any{}, hdr); tested.code != http.StatusNotFound {
		t.Errorf("Ivan testing the key nobody owns = %d %s, want 404", tested.code, tested.raw)
	}
	made := k.h.doJSON("POST", "/v1/m/sessions/provider-profiles", k.ivan, map[string]any{
		"driver": "codex", "auth_source": AuthSourceManagedInjection, "provider_record_ref": org.Ref,
	}, hdr)
	if made.code != http.StatusForbidden && made.code != http.StatusNotFound {
		t.Errorf("Ivan putting a profile on the key nobody owns = %d %s, want 403 or 404", made.code, made.raw)
	}
	// The administrators keep it.
	for who, token := range map[string]string{"the organization's owner": k.marta, "the deployment administrator": k.root} {
		if providers := k.h.do("GET", "/v1/m/sessions/providers", token, hdr); !strings.Contains(providers.raw, org.Ref) {
			t.Errorf("%s's providers = %d %s, want the key nobody owns", who, providers.code, providers.raw)
		}
	}
}

// On an edition that shares (Engineer), a key a person who is no administrator adds is still
// theirs: adding a key shares nothing. Sharing is the deliberate act (a shared account), and
// only what it shares is open to the others.
func TestOnASharingEditionAKeyIsStillItsAddersOwn(t *testing.T) {
	k := ivanAddsHisOwnKey(t)
	hdr := tenantHdr(k.tenant)
	luis := k.h.userToken(k.root, k.tenant, "luis@two.test", auth.RoleEditor)
	if mine := k.h.do("GET", "/v1/m/sessions/providers/"+k.record, k.ivan, hdr); mine.code != http.StatusOK || mine.body["own"] != true {
		t.Fatalf("Ivan's key = %d %s, want it his own", mine.code, mine.raw)
	}
	for who, token := range map[string]string{"the organization's owner": k.marta, "another person": luis} {
		if providers := k.h.do("GET", "/v1/m/sessions/providers", token, hdr); strings.Contains(providers.raw, k.record) {
			t.Errorf("%s's providers = %d %s, want none of Ivan's", who, providers.code, providers.raw)
		}
	}
	orgRec := k.h.doJSON("POST", "/v1/m/sessions/providers", k.marta, map[string]any{
		"kind": "anthropic", "display_name": "Org Anthropic", "api_key": testProviderKey, "organization": true,
	}, hdr)
	if orgRec.code != http.StatusCreated {
		t.Fatalf("create org key = %d %s", orgRec.code, orgRec.raw)
	}
	orgRef := orgRec.body["provider_ref"].(string)
	if sh := k.h.doJSON("PATCH", "/v1/m/sessions/providers/"+orgRef, k.marta, map[string]any{"shared": true}, hdr); sh.code != http.StatusOK {
		t.Fatalf("share org key = %d %s", sh.code, sh.raw)
	}
	shared := k.h.doJSON("POST", "/v1/m/sessions/provider-accounts", k.marta, map[string]any{
		"driver": acctHomeDriver, "name": "team", "provider_record_ref": orgRef, "shared": true,
	}, hdr)
	if shared.code != http.StatusCreated {
		t.Fatalf("the share act = %d %s", shared.code, shared.raw)
	}
	ref, _ := shared.body["account_ref"].(string)
	if got := k.h.do("GET", "/v1/m/sessions/provider-accounts/"+ref, luis, hdr); got.code != http.StatusOK {
		t.Errorf("another person reading the shared account = %d %s, want it shared", got.code, got.raw)
	}
	if providers := k.h.do("GET", "/v1/m/sessions/providers", luis, hdr); strings.Contains(providers.raw, k.record) {
		t.Errorf("after the share act, another person's providers = %s, want still none of Ivan's", providers.raw)
	}
}

// A session of one person never launches with another person's key, also when that key is
// the one the server would pick by default: the organization's owner and the deployment
// administrator, starting with no account named (the server-wide default) or naming the other
// person's own profile, start nothing on it. Its owner starts on it as before.
func TestASessionNeverLaunchesWithAnotherPersonsKey(t *testing.T) {
	f := newLaunchPeople(t)
	h, runner, root, marta, ivan, hdr := f.h, f.runner, f.root, f.marta, f.ivan, f.hdr
	// Claude Code, the server's default tool, on an Anthropic key: the key the default would take.
	rec := h.doJSON("POST", "/v1/m/sessions/providers", ivan, map[string]any{
		"kind": "anthropic", "display_name": "Ivan's Anthropic", "api_key": testProviderKey,
	}, hdr)
	if rec.code != http.StatusCreated {
		t.Fatalf("ivan adds his key = %d %s", rec.code, rec.raw)
	}
	prof := h.doJSON("POST", "/v1/m/sessions/provider-profiles", ivan, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": rec.body["provider_ref"],
	}, hdr)
	if prof.code != http.StatusCreated {
		t.Fatalf("ivan's profile on his key = %d %s", prof.code, prof.raw)
	}
	launch := func(token string, body map[string]any) resp {
		body["transport"], body["permission_mode"], body["isolation"] = "stream-json", "default", "native"
		return h.doJSON("POST", "/v1/m/sessions/runs", token, body, hdr)
	}
	for who, token := range map[string]string{"the organization's owner": marta, "the deployment administrator": root} {
		for what, body := range map[string]map[string]any{
			"with no account named (the server's default)": {},
			"naming Ivan's own profile":                    {"provider_profile_ref": prof.body["profile_ref"]},
		} {
			before := launchCount(runner)
			got := launch(token, body)
			if got.code == http.StatusCreated || launchCount(runner) != before {
				t.Errorf("%s starting %s = %d %s, want nothing started on Ivan's key", who, what, got.code, got.raw)
			}
		}
	}
	before := launchCount(runner)
	if own := launch(ivan, map[string]any{"provider_profile_ref": prof.body["profile_ref"]}); own.code != http.StatusCreated || launchCount(runner) != before+1 {
		t.Fatalf("Ivan starting on his own key = %d %s, want it started", own.code, own.raw)
	}
}

// launchPeople is a server that starts sessions (a stub runner) with an organization's owner,
// Marta, and a person who is no administrator, Ivan.
type launchPeople struct {
	h                       *harness
	m                       *Module
	runner                  *fakeRunner
	root, marta, ivan, luis string
	tenant                  model.TenantID
	hdr                     map[string]string
}

func newLaunchPeople(t *testing.T) launchPeople {
	t.Helper()
	runner := &fakeRunner{}
	m := New(WithProviderSecretVault(newFakeVault()), WithProviderProbe(&fakeProbe{}),
		WithRunner(runner), WithCredentialSource(&countingCredentialSource{}), WithSessionWorkspaceRoot(t.TempDir()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	m.UseProfileHomesRoot(filepath.Join(t.TempDir(), "profile-homes"))
	if err := m.UsePersonalFilesRoot(filepath.Join(t.TempDir(), "files")); err != nil {
		t.Fatal(err)
	}
	m.ToolLogin = func(context.Context, model.TenantID, string) (bool, bool, error) { return true, false, nil }
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, false, nil }
	root := h.adminLogin()
	tenant := h.createOrg(root, "two-people")
	return launchPeople{h: h, m: m, runner: runner, root: root, tenant: tenant, hdr: tenantHdr(tenant),
		marta: h.userToken(root, tenant, "marta@two.test", auth.RoleOwner),
		ivan:  h.userToken(root, tenant, "ivan@two.test", auth.RoleEditor),
		luis:  h.userToken(root, tenant, "luis@two.test", auth.RoleEditor)}
}

func (f launchPeople) launch(token string, body map[string]any) resp {
	body["transport"], body["permission_mode"], body["isolation"] = "stream-json", "default", "native"
	return f.h.doJSON("POST", "/v1/m/sessions/runs", token, body, f.hdr)
}

func (f launchPeople) listsKey(token, ref string) bool {
	return strings.Contains(f.h.do("GET", "/v1/m/sessions/providers", token, f.hdr).raw, ref)
}

// From Engineer an administrator adds an organization key, an explicit choice: on Engineer it
// is shared with everyone on the server by default, so everyone lists it and launches on it;
// only an administrator can stop sharing or re-share it, and a person's own key is never
// shared, an administrator's own included.
func TestEngineerSharesAnOrganizationKeyAndAMemberLaunchesOnIt(t *testing.T) {
	f := newLaunchPeople(t)
	org := f.h.doJSON("POST", "/v1/m/sessions/providers", f.marta, map[string]any{
		"kind": "anthropic", "display_name": "Org key", "api_key": testProviderKey, "organization": true,
	}, f.hdr)
	if org.code != http.StatusCreated || org.body["own"] == true || org.body["shared"] != true {
		t.Fatalf("Marta adds an organization key = %d %s, want it nobody's own and shared", org.code, org.raw)
	}
	ref := org.body["provider_ref"].(string)
	if !f.listsKey(f.ivan, ref) {
		t.Error("Ivan is not shown the organization key on Engineer")
	}
	before := launchCount(f.runner)
	if got := f.launch(f.ivan, map[string]any{}); got.code != http.StatusCreated || launchCount(f.runner) != before+1 {
		t.Fatalf("Ivan's default start on the organization key = %d %s, want it started", got.code, got.raw)
	}
	if got := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+ref, f.ivan, map[string]any{"shared": false}, f.hdr); got.code != http.StatusForbidden {
		t.Errorf("Ivan unsharing the organization key = %d %s, want 403", got.code, got.raw)
	}
	if got := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+ref, f.marta, map[string]any{"shared": false}, f.hdr); got.code != http.StatusOK || got.body["shared"] == true {
		t.Fatalf("Marta stops sharing the organization key = %d %s", got.code, got.raw)
	}
	if f.listsKey(f.ivan, ref) {
		t.Error("Ivan is shown the organization key after sharing stopped")
	}
	before = launchCount(f.runner)
	if got := f.launch(f.ivan, map[string]any{}); got.code == http.StatusCreated || launchCount(f.runner) != before {
		t.Errorf("Ivan's default start after sharing stopped = %d %s, want nothing started on it", got.code, got.raw)
	}
	if got := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+ref, f.marta, map[string]any{"shared": true}, f.hdr); got.code != http.StatusOK || got.body["shared"] != true {
		t.Fatalf("Marta shares the organization key again = %d %s", got.code, got.raw)
	}
	if !f.listsKey(f.ivan, ref) {
		t.Error("Ivan is not shown the re-shared organization key")
	}
	before = launchCount(f.runner)
	if got := f.launch(f.ivan, map[string]any{}); got.code != http.StatusCreated || launchCount(f.runner) != before+1 {
		t.Fatalf("Ivan's default start on the re-shared key = %d %s, want it started", got.code, got.raw)
	}
	// A person's own key is never shared, an administrator's own included.
	own := f.h.doJSON("POST", "/v1/m/sessions/providers", f.marta, map[string]any{
		"kind": "openai", "display_name": "Marta's own", "api_key": testProviderKey,
	}, f.hdr)
	if own.code != http.StatusCreated || own.body["own"] != true {
		t.Fatalf("Marta's own key = %d %s", own.code, own.raw)
	}
	if got := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+own.body["provider_ref"].(string), f.marta, map[string]any{"shared": true}, f.hdr); got.code != http.StatusConflict {
		t.Errorf("sharing Marta's own key = %d %s, want 409", got.code, got.raw)
	}
	if f.listsKey(f.ivan, own.body["provider_ref"].(string)) || f.listsKey(f.luis, own.body["provider_ref"].(string)) {
		t.Error("another person is shown Marta's own key")
	}
}

// A person who is no administrator adds keys for themselves only: asking for an organization
// key is refused, and nothing is stored.
func TestOnlyAnAdministratorAddsAnOrganizationKey(t *testing.T) {
	f := newLaunchPeople(t)
	got := f.h.doJSON("POST", "/v1/m/sessions/providers", f.ivan, map[string]any{
		"kind": "anthropic", "display_name": "Not mine to give", "api_key": testProviderKey, "organization": true,
	}, f.hdr)
	if got.code != http.StatusForbidden {
		t.Fatalf("Ivan adding an organization key = %d %s, want 403", got.code, got.raw)
	}
	if f.listsKey(f.marta, "Not mine to give") || f.listsKey(f.ivan, "Not mine to give") {
		t.Fatal("the refused organization key was stored")
	}
}

// Another person's profile on their own API key stays concealed on the configuration route
// too: an organization owner and a superadmin alike get 404 without paths, while the profile's
// owner (even as an editor) reads their own configuration with homes.
func TestASuperadminDoesNotReadAnotherPersonsKeyProfileConfiguration(t *testing.T) {
	k := ivanAddsHisOwnKey(t)
	hdr := tenantHdr(k.tenant)
	// Editor Ivan reads his own key-backed profile configuration (200 with homes).
	ivanOwn := k.h.do("GET", "/v1/m/sessions/provider-profiles/"+k.profile+"/configuration", k.ivan, hdr)
	if ivanOwn.code != http.StatusOK || ivanOwn.body["config_home"] == "" || ivanOwn.body["user_home"] == "" {
		t.Fatalf("editor Ivan reading his own key-backed profile configuration = %d %s, want 200 with homes", ivanOwn.code, ivanOwn.raw)
	}
	for who, token := range map[string]string{"the organization's owner": k.marta, "the deployment administrator": k.root} {
		got := k.h.do("GET", "/v1/m/sessions/provider-profiles/"+k.profile+"/configuration", token, hdr)
		if got.code != http.StatusNotFound {
			t.Errorf("%s reading Ivan's key-backed profile configuration = %d %s, want 404", who, got.code, got.raw)
		}
		if strings.Contains(got.raw, "config_home") || strings.Contains(got.raw, "user_home") {
			t.Errorf("%s leaked paths for Ivan's key-backed profile: %s", who, got.raw)
		}
	}
	// Marta adds her own key-backed profile: she reads her own configuration, while root
	// (a superadmin who does not own Marta's key) still gets 404 without paths.
	martaRec := k.h.doJSON("POST", "/v1/m/sessions/providers", k.marta, map[string]any{
		"kind": "openai", "display_name": "Marta's key", "api_key": testProviderKey,
	}, hdr)
	if martaRec.code != http.StatusCreated {
		t.Fatalf("Marta adds her key = %d %s", martaRec.code, martaRec.raw)
	}
	martaProf := k.h.doJSON("POST", "/v1/m/sessions/provider-profiles", k.marta, map[string]any{
		"driver": "codex", "auth_source": AuthSourceManagedInjection, "provider_record_ref": martaRec.body["provider_ref"],
	}, hdr)
	if martaProf.code != http.StatusCreated {
		t.Fatalf("Marta creates her profile = %d %s", martaProf.code, martaProf.raw)
	}
	martaRef := martaProf.body["profile_ref"].(string)
	own := k.h.do("GET", "/v1/m/sessions/provider-profiles/"+martaRef+"/configuration", k.marta, hdr)
	if own.code != http.StatusOK || own.body["config_home"] == "" || own.body["user_home"] == "" {
		t.Fatalf("Marta reading her own key-backed profile configuration = %d %s, want 200 with homes", own.code, own.raw)
	}
	if rootRead := k.h.do("GET", "/v1/m/sessions/provider-profiles/"+martaRef+"/configuration", k.root, hdr); rootRead.code != http.StatusNotFound {
		t.Errorf("superadmin reading Marta's key-backed profile configuration = %d %s, want 404", rootRead.code, rootRead.raw)
	}
	// Superadmin still reads their own personal key-backed profile configuration (200 with homes).
	rootRec := k.h.doJSON("POST", "/v1/m/sessions/providers", k.root, map[string]any{
		"kind": "openai", "display_name": "Admin's key", "api_key": testProviderKey,
	}, hdr)
	if rootRec.code != http.StatusCreated {
		t.Fatalf("root adds their key = %d %s", rootRec.code, rootRec.raw)
	}
	rootProf := k.h.doJSON("POST", "/v1/m/sessions/provider-profiles", k.root, map[string]any{
		"driver": "codex", "auth_source": AuthSourceManagedInjection, "provider_record_ref": rootRec.body["provider_ref"],
	}, hdr)
	if rootProf.code != http.StatusCreated {
		t.Fatalf("root creates their profile = %d %s", rootProf.code, rootProf.raw)
	}
	rootOwn := k.h.do("GET", "/v1/m/sessions/provider-profiles/"+rootProf.body["profile_ref"].(string)+"/configuration", k.root, hdr)
	if rootOwn.code != http.StatusOK || rootOwn.body["config_home"] == "" || rootOwn.body["user_home"] == "" {
		t.Fatalf("superadmin reading their own key-backed profile configuration = %d %s, want 200 with homes", rootOwn.code, rootOwn.raw)
	}
}

// A non-administrator who adds their own API key and has not yet created a profile still sees
// the tools that key runs in readiness, previews them, and resolves a profile on their own
// key when no organization tool assignments exist. An explicit tool forbid still refuses them,
// and nobody else sees or defaults to their key.
func TestAMemberWithOwnKeyAndNoProfileYetResolvesAndSeesToolReadiness(t *testing.T) {
	f := newLaunchPeople(t)
	access := new(fakeProfileAccess)
	f.m.rt.ProfileAccess = access

	rec := f.h.doJSON("POST", "/v1/m/sessions/providers", f.ivan, map[string]any{
		"kind": "openai_compatible", "display_name": "Ivan Lab Key",
		"base_url": "http://127.0.0.1:11434/v1", "api_key": testProviderKey, "default_model": "lab-model",
	}, f.hdr)
	if rec.code != http.StatusCreated {
		t.Fatalf("Ivan adds his key = %d %s", rec.code, rec.raw)
	}
	keyRef := rec.body["provider_ref"].(string)

	ready := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", f.ivan, f.hdr)
	if ready.code != http.StatusOK {
		t.Fatalf("Ivan readiness = %d %s", ready.code, ready.raw)
	}
	tools, _ := ready.body["tools"].([]any)
	var opencodeReady map[string]any
	for _, raw := range tools {
		entry, _ := raw.(map[string]any)
		if entry["driver"] == providerDriverOpenCode {
			opencodeReady = entry
		}
	}
	if opencodeReady == nil || opencodeReady["ready"] != true || opencodeReady["reason"] != ResolveAPIKey {
		t.Errorf("Ivan readiness for opencode with own key and no profile = %v (all=%s), want ready api_key", opencodeReady, ready.raw)
	}
	if prov, _ := opencodeReady["provider"].(map[string]any); prov == nil || prov["provider_ref"] != keyRef {
		t.Errorf("Ivan readiness provider = %v, want %s", opencodeReady, keyRef)
	}

	preview := f.h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver=opencode", f.ivan, f.hdr)
	if preview.code != http.StatusOK || preview.body["reason"] != ResolveAPIKey {
		t.Errorf("Ivan preview for opencode = %d %s, want 200 api_key", preview.code, preview.raw)
	}
	if prov, _ := preview.body["provider"].(map[string]any); prov == nil || prov["provider_ref"] != keyRef {
		t.Errorf("Ivan preview provider = %s, want %s", preview.raw, keyRef)
	}

	resolved := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", f.ivan, map[string]any{"driver": "opencode"}, f.hdr)
	if resolved.code != http.StatusOK || resolved.body["reason"] != ResolveAPIKey {
		t.Fatalf("Ivan resolve for opencode = %d %s, want 200 api_key", resolved.code, resolved.raw)
	}
	profileObj, _ := resolved.body["profile"].(map[string]any)
	profileRef, _ := profileObj["profile_ref"].(string)
	if profileRef == "" || resolved.body["created"] != true {
		t.Fatalf("Ivan resolve did not create his own profile: %s", resolved.raw)
	}

	// Nobody else sees or defaults to Ivan's key or newly created profile.
	for who, token := range map[string]string{"owner": f.marta, "superadmin": f.root, "another member": f.luis} {
		r := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", token, f.hdr)
		if strings.Contains(r.raw, keyRef) || strings.Contains(r.raw, "Ivan Lab Key") {
			t.Errorf("%s readiness leaked Ivan's key: %s", who, r.raw)
		}
		if g := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+profileRef, token, f.hdr); g.code != http.StatusNotFound {
			t.Errorf("%s reading Ivan's resolved profile = %d %s, want 404", who, g.code, g.raw)
		}
	}

	// An explicit tool forbid still refuses Ivan even with his own key.
	access.deny("tool:opencode")
	for _, tc := range []struct {
		name   string
		method string
		path   string
		body   map[string]any
	}{
		{"preview", "GET", "/v1/m/sessions/provider-profiles/resolve?driver=opencode", nil},
		{"resolve", "POST", "/v1/m/sessions/provider-profiles/resolve", map[string]any{"driver": "opencode"}},
	} {
		var r resp
		if tc.body != nil {
			r = f.h.doJSON(tc.method, tc.path, f.ivan, tc.body, f.hdr)
		} else {
			r = f.h.do(tc.method, tc.path, f.ivan, f.hdr)
		}
		if r.code != http.StatusForbidden {
			t.Errorf("forbidden tool %s = %d %s, want 403", tc.name, r.code, r.raw)
		}
	}
	forbiddenReady := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", f.ivan, f.hdr)
	if strings.Contains(forbiddenReady.raw, `"driver":"opencode"`) {
		t.Errorf("forbidden tool still appeared in Ivan's readiness: %s", forbiddenReady.raw)
	}
}

// The other direction of the same rule: a key the organization's owner adds for herself is
// hers, and a person who is no administrator (Ivan) neither lists, reads, tests, binds nor
// defaults to it, and starts no session on it, with no account named or naming her profile.
// Marta keeps all of it.
func TestAMemberNeitherSeesNorRunsOnTheOwnersOwnKey(t *testing.T) {
	f := newLaunchPeople(t)
	rec := f.h.doJSON("POST", "/v1/m/sessions/providers", f.marta, map[string]any{
		"kind": "anthropic", "display_name": "Stub de Marta", "api_key": testProviderKey, "default_model": "marta-model",
	}, f.hdr)
	if rec.code != http.StatusCreated || rec.body["own"] != true {
		t.Fatalf("Marta adds her own key = %d %s", rec.code, rec.raw)
	}
	ref := rec.body["provider_ref"].(string)
	prof := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.marta, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": ref,
	}, f.hdr)
	if prof.code != http.StatusCreated {
		t.Fatalf("Marta's profile on her key = %d %s", prof.code, prof.raw)
	}
	profile := prof.body["profile_ref"].(string)
	hint := testProviderKey[len(testProviderKey)-4:]
	carries := func(raw string) bool {
		return strings.Contains(raw, ref) || strings.Contains(raw, profile) || strings.Contains(raw, "Stub de Marta") ||
			strings.Contains(raw, "marta-model") || strings.Contains(raw, hint)
	}
	if got := f.h.do("GET", "/v1/m/sessions/providers", f.ivan, f.hdr); got.code != http.StatusOK || carries(got.raw) {
		t.Errorf("Ivan's providers = %d %s, want none of Marta's", got.code, got.raw)
	}
	if got := f.h.do("GET", "/v1/m/sessions/providers/"+ref, f.ivan, f.hdr); got.code != http.StatusNotFound || carries(got.raw) {
		t.Errorf("Ivan reading Marta's key = %d %s, want 404", got.code, got.raw)
	}
	if got := f.h.doJSON("POST", "/v1/m/sessions/providers/"+ref+"/test", f.ivan, map[string]any{}, f.hdr); got.code != http.StatusNotFound {
		t.Errorf("Ivan testing Marta's key = %d %s, want 404", got.code, got.raw)
	}
	if got := f.h.do("GET", "/v1/m/sessions/provider-profiles", f.ivan, f.hdr); got.code != http.StatusOK || carries(got.raw) {
		t.Errorf("Ivan's profiles = %d %s, want none of Marta's", got.code, got.raw)
	}
	if got := f.h.do("GET", "/v1/m/sessions/provider-profiles/"+profile, f.ivan, f.hdr); got.code != http.StatusNotFound {
		t.Errorf("Ivan reading Marta's profile = %d %s, want 404", got.code, got.raw)
	}
	if got := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", f.ivan, map[string]any{"driver": "claude"}, f.hdr); carries(got.raw) {
		t.Errorf("Ivan's default for Claude Code = %d %s, want nothing of Marta's", got.code, got.raw)
	}
	if got := f.h.do("GET", "/v1/m/sessions/provider-profiles/readiness", f.ivan, f.hdr); carries(got.raw) {
		t.Errorf("Ivan's readiness = %d %s, want nothing of Marta's", got.code, got.raw)
	}
	made := f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", f.ivan, map[string]any{
		"driver": "claude", "auth_source": AuthSourceManagedInjection, "provider_record_ref": ref,
	}, f.hdr)
	if made.code != http.StatusForbidden && made.code != http.StatusNotFound {
		t.Errorf("Ivan making a profile on Marta's key = %d %s, want 403 or 404", made.code, made.raw)
	}
	for what, body := range map[string]map[string]any{
		"with no account named (the server's default)": {},
		"naming Marta's own profile":                   {"provider_profile_ref": profile},
	} {
		before := launchCount(f.runner)
		if got := f.launch(f.ivan, body); got.code == http.StatusCreated || launchCount(f.runner) != before {
			t.Errorf("Ivan starting %s = %d %s, want nothing started on Marta's key", what, got.code, got.raw)
		}
	}
	before := launchCount(f.runner)
	if own := f.launch(f.marta, map[string]any{"provider_profile_ref": profile}); own.code != http.StatusCreated || launchCount(f.runner) != before+1 {
		t.Fatalf("Marta starting on her own key = %d %s, want it started", own.code, own.raw)
	}
}
