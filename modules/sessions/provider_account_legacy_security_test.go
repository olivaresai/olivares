// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestOwnerlessAccountCreationRequiresEngineer(t *testing.T) {
	{
		err := api.EditionRouteRefusal("community", "POST", "/v1/m/sessions/provider-accounts")
		refusal, ok := err.(*api.EditionRequiredError)
		if !ok || refusal.Edition != "engineer" {
			t.Errorf("ownerless create refusal = %v, want Engineer", err)
		}
	}
	for _, route := range []struct{ edition, method, path string }{
		{"engineer", "POST", "/v1/m/sessions/provider-accounts"},
		{"community", "POST", "/v1/m/sessions/provider-accounts/mine"},
		{"community", "GET", "/v1/m/sessions/provider-accounts"},
	} {
		if err := api.EditionRouteRefusal(route.edition, route.method, route.path); err != nil {
			t.Errorf("%+v: %v", route, err)
		}
	}
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m, func(o *api.Options) {
		o.EditionRouteGate = func(method, pattern string) error { return api.EditionRouteRefusal("community", method, pattern) }
	})
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "edition")
	r := h.doJSON("POST", "/v1/m/sessions/provider-accounts", root, map[string]any{"driver": acctHomeDriver}, tenantHdr(tenant))
	if r.code != http.StatusForbidden || !strings.Contains(r.raw, "edition_required") || !strings.Contains(r.raw, "Engineer") {
		t.Errorf("Community ownerless create = %d %s", r.code, r.raw)
	}
	if r := h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", root, map[string]any{"driver": acctHomeDriver}, tenantHdr(tenant)); r.code != http.StatusCreated {
		t.Errorf("Community own create = %d %s", r.code, r.raw)
	}

}

func TestUpgradeSharedLoginBecomesAdminOnlyWhenTwoPeople(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	ana := h.adminLogin()
	tenant := h.createOrg(ana, "legacy")
	hdr := tenantHdr(tenant)
	// Seed stored data through the domain operation: this is an upgrade, not a new HTTP create.
	a, err := m.CreateProviderAccount(context.Background(), auth.Principal{}, tenant, CreateProviderAccountInput{Driver: acctHomeDriver, Name: "legacy"})
	if err != nil {
		t.Fatal(err)
	}
	base := "/v1/m/sessions/provider-accounts"
	if r := h.do("GET", base+"/"+a.Ref, ana, hdr); r.code != http.StatusOK {
		t.Fatalf("one person read = %d %s", r.code, r.raw)
	}
	launch := h.doJSON("POST", "/v1/m/sessions/runs", ana, map[string]any{"provider_profile_ref": a.Ref, "transport": "stream-json", "permission_mode": "default", "isolation": "native"}, hdr)
	if launch.code != http.StatusCreated {
		t.Errorf("one person launch = %d %s", launch.code, launch.raw)
	}
	if ref, ok := launch.body["run_ref"].(string); ok {
		_, _ = m.stopRun(context.Background(), tenant, ref, "", model.ActorUser)
	}
	luis := h.userToken(ana, tenant, "luis@legacy.test", auth.RoleEditor)
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, acctHomeDriver, ana, luis)
	for _, path := range []string{base + "/" + a.Ref, "/v1/m/sessions/provider-profiles/" + a.Ref, "/v1/m/sessions/provider-profiles/" + a.Ref + "/launch-readiness", "/v1/m/sessions/provider-profiles/" + a.Ref + "/host-tools", "/v1/m/sessions/provider-profiles/" + a.Ref + "/models"} {
		if r := h.do("GET", path, luis, hdr); r.code != http.StatusNotFound {
			t.Errorf("Luis read = %d %s, want 404", r.code, r.raw)
		}
	}
	for _, path := range []string{base, "/v1/m/sessions/provider-profiles"} {
		if r := h.do("GET", path, luis, hdr); r.code != http.StatusOK || listed(r, a.Ref) {
			t.Errorf("Luis list = %d %s, want no stored account", r.code, r.raw)
		}
	}
	if r := h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", luis, map[string]any{"driver": acctHomeDriver, "account": a.Ref}, hdr); r.code != http.StatusNotFound {
		t.Errorf("Luis resolves login = %d %s", r.code, r.raw)
	}
	count := m.ActiveUserCount
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 1, false, nil }
	if r := h.do("GET", base+"/"+a.Ref, luis, hdr); r.code != http.StatusOK {
		t.Errorf("single-person member read = %d %s", r.code, r.raw)
	}
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 0, false, errors.New("directory unavailable") }
	if r := h.do("GET", base+"/"+a.Ref, luis, hdr); r.code != http.StatusNotFound {
		t.Errorf("unreadable directory read = %d %s", r.code, r.raw)
	}
	m.ActiveUserCount = nil
	if r := h.do("GET", base+"/"+a.Ref, luis, hdr); r.code != http.StatusNotFound {
		t.Errorf("unwired directory read = %d %s", r.code, r.raw)
	}
	m.ActiveUserCount = count
	if r := h.do("GET", base+"/"+a.Ref, ana, hdr); r.code != http.StatusOK {
		t.Errorf("administrator read = %d %s", r.code, r.raw)
	}
	if r := h.doJSON("POST", "/v1/m/sessions/runs", luis, map[string]any{"provider_profile_ref": a.Ref, "transport": "stream-json", "permission_mode": "default", "isolation": "native"}, hdr); r.code != http.StatusForbidden {
		t.Errorf("Luis launches stored account = %d %s, want 403", r.code, r.raw)
	}
	if r := h.doJSON("POST", base+"/"+a.Ref+"/claim", luis, map[string]any{}, hdr); r.code != http.StatusNotFound {
		t.Errorf("Luis claims held login = %d %s", r.code, r.raw)
	}
	var other model.ID
	if err := h.st.AuthView(context.Background(), func(as store.AuthScope) error {
		users, _, err := as.Users().List(context.Background(), model.Query{Limit: 10})
		for _, u := range users {
			if u.Email == "luis@legacy.test" {
				other = u.ID
			}
		}
		return err
	}); err != nil || other.IsZero() {
		t.Fatalf("Luis identity: %v", err)
	}
	var busy model.Record
	if err := m.Data.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		busy, err = repo.Create(context.Background(), model.Record{colRunRef: "run_" + model.NewID().String(), colTransport: string(TransportStreamJSON), colPermissionMode: "default", colIsolation: string(IsolationNative), colState: statePending, colLastEventSeq: int64(0), colRunProfileID: a.Ref, colRunLauncherUserID: other.String()})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if r := h.doJSON("POST", base+"/"+a.Ref+"/claim", ana, map[string]any{}, hdr); r.code != http.StatusConflict {
		t.Errorf("claim while Luis uses login = %d %s, want 409", r.code, r.raw)
	}
	if err := m.Data.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		busy[colState] = stateStopped
		busy[colRuntimeLaunchID] = model.NewID().String()
		busy, err = repo.Update(context.Background(), busy)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if r := h.doJSON("POST", base+"/"+a.Ref+"/claim", ana, map[string]any{}, hdr); r.code != http.StatusConflict {
		t.Errorf("claim with outstanding launch = %d %s", r.code, r.raw)
	}
	if err := m.Data.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		busy[colRuntimeLaunchID] = nil
		busy, err = repo.Update(context.Background(), busy)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if r := h.doJSON("POST", base+"/"+a.Ref+"/claim", ana, map[string]any{}, hdr); r.code != http.StatusOK || r.body["owner_id"] == "" {
		t.Errorf("explicit claim = %d %s, want 200 with owner", r.code, r.raw)
	}

	if r := h.doJSON("POST", base+"/"+a.Ref+"/claim", ana, map[string]any{}, hdr); r.code != http.StatusOK {
		t.Errorf("claim retry = %d %s", r.code, r.raw)
	}
	if got := acctAuditsOf(t, m, tenant, "sessions.provider_account.claim"); len(got) != 1 {
		t.Errorf("claim audit events = %d, want one", len(got))
	}
	after, err := m.GetProfile(context.Background(), tenant, a.Ref)
	if err != nil || after.OwnerRef == "" || after.ConfigHome != a.ConfigHome || after.UserHome != a.UserHome {
		t.Errorf("claim changed home or failed to bind owner: %+v %v", after, err)
	}
	// A launch authorized before the claim must not commit afterward.
	err = m.Data.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		return m.accountOwnerUnchangedWithin(context.Background(), sc, tenant, CreateRunParams{ProviderHome: &ProviderHomeSnapshot{ProfileID: a.Ref, AuthSource: AuthSourceAccountHome}})
	})
	if err != ErrProfileNotAssigned {
		t.Errorf("stale launch after claim = %v", err)
	}
	if r := h.doJSON("POST", base+"/mine", ana, map[string]any{"driver": acctHomeDriver}, hdr); r.code != http.StatusOK || r.body["account_ref"] != a.Ref {
		t.Errorf("mine after claim = %d %s", r.code, r.raw)
	}

	// A restart loses the local process handle, but not an unconfirmed exit in the ledger.
	uncertain, err := m.CreateProviderAccount(context.Background(), auth.Principal{}, tenant, CreateProviderAccountInput{Driver: "codex", Name: "uncertain"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Data.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		ref := model.NewID().String()
		if _, err := repo.Create(context.Background(), model.Record{colRunRef: ref, colTransport: string(TransportStreamJSON), colPermissionMode: "default", colIsolation: string(IsolationNative), colState: stateFailed, colLastEventSeq: int64(0), colRunProfileID: uncertain.Ref, colRunLauncherUserID: other.String()}); err != nil {
			return err
		}
		_, err = appendRunEvent(context.Background(), sc, runEventInput{runRef: ref, event: "failed", toState: stateFailed, at: m.now(), terminalEvidence: &runtimeTerminalEvidence{observation: obsHandleLostUnconfirmed}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if r := h.doJSON("POST", base+"/"+uncertain.Ref+"/claim", ana, map[string]any{}, hdr); r.code != http.StatusConflict {
		t.Errorf("claim after unconfirmed exit = %d %s, want 409", r.code, r.raw)
	}

}

func TestEngineerSharedAccountAssignedMemberAccess(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()), WithProviderSecretVault(newFakeVault()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	h := newHarness(t, m, func(o *api.Options) {
		o.EditionRouteGate = func(method, pattern string) error { return api.EditionRouteRefusal("engineer", method, pattern) }
	})
	acctHomeRoot(t, m)
	ana := h.adminLogin()
	tenant := h.createOrg(ana, "engineer-shared")
	hdr := tenantHdr(tenant)
	luis := h.userToken(ana, tenant, "luis@shared.test", auth.RoleEditor)
	base := "/v1/m/sessions/provider-accounts"
	// Sharing a vendor own-login subscription is refused; Engineer shared accounts run on organization keys, cloud routes or local models.
	if refused := h.doJSON("POST", base, ana, map[string]any{"driver": acctHomeDriver, "name": "shared-login", "shared": true}, hdr); refused.code != http.StatusConflict {
		t.Fatalf("shared own-login = %d %s, want 409", refused.code, refused.raw)
	}
	orgKey := h.doJSON("POST", "/v1/m/sessions/providers", ana, map[string]any{
		"kind": "anthropic", "display_name": "Team Anthropic", "api_key": "sk-ant-team-0123456789", "organization": true,
	}, hdr)
	if orgKey.code != http.StatusCreated {
		t.Fatalf("create org key = %d %s", orgKey.code, orgKey.raw)
	}
	keyRef := orgKey.body["provider_ref"].(string)
	if sh := h.doJSON("PATCH", "/v1/m/sessions/providers/"+keyRef, ana, map[string]any{"shared": true}, hdr); sh.code != http.StatusOK {
		t.Fatalf("share org key = %d %s", sh.code, sh.raw)
	}
	created := h.doJSON("POST", base, ana, map[string]any{"driver": acctHomeDriver, "name": "team", "provider_record_ref": keyRef, "shared": true}, hdr)
	if created.code != http.StatusCreated {
		t.Fatalf("create shared = %d %s", created.code, created.raw)
	}
	ref := created.body["account_ref"].(string)
	access := &fakeProfileAccess{}
	access.grantBearer(t, h, tenant, luis, ref, "tool:"+acctHomeDriver)
	access.limit(ref) // Assignment port grants this member access to the limited profile.
	m.rt.ProfileAccess = access
	if r := h.do("GET", base+"/"+ref, luis, hdr); r.code != http.StatusOK {
		t.Errorf("assigned read = %d %s", r.code, r.raw)
	}
	if r := h.do("GET", base, luis, hdr); r.code != http.StatusOK || !listed(r, ref) {
		t.Errorf("assigned list = %d %s", r.code, r.raw)
	}
	launch := func(ref string) resp {
		return h.doJSON("POST", "/v1/m/sessions/runs", luis, map[string]any{"provider_profile_ref": ref, "transport": "stream-json", "permission_mode": "default", "isolation": "native"}, hdr)
	}
	r := launch(ref)
	if r.code != http.StatusCreated {
		t.Errorf("assigned launch = %d %s, want 201", r.code, r.raw)
	}
	if run, ok := r.body["run_ref"].(string); ok {
		_, _ = m.stopRun(context.Background(), tenant, run, "", model.ActorUser)
	}
	if claim := h.doJSON("POST", base+"/"+ref+"/claim", luis, map[string]any{}, hdr); claim.code != http.StatusConflict {
		t.Errorf("claim team account = %d %s, want 409", claim.code, claim.raw)
	}
	access.deny(ref)
	if r := launch(ref); r.code != http.StatusForbidden {
		t.Errorf("unassigned launch = %d %s", r.code, r.raw)
	}
	access.deny()
	own := h.doJSON("POST", base+"/mine", ana, map[string]any{"driver": acctHomeDriver}, hdr)
	if own.code != http.StatusCreated {
		t.Fatalf("own create = %d %s", own.code, own.raw)
	}
	if r := launch(own.body["account_ref"].(string)); r.code != http.StatusForbidden {
		t.Errorf("another person's own launch = %d %s", r.code, r.raw)
	}
}

// An ownerless tool login that an administrator assigned (to a department, a group or a
// person) is used by its assignees on a server with several people: the assignment is the
// administrator's decision to share it. A login nobody was assigned stays administrator-only,
// and so does one that only its tool was assigned: the profile has to be assigned too.
func TestAssignedLegacyLoginStaysUsableByItsAssignees(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	ana := h.adminLogin()
	tenant := h.createOrg(ana, "assigned-legacy")
	hdr := tenantHdr(tenant)
	luis := h.userToken(ana, tenant, "luis@assigned.test", auth.RoleEditor)
	seed := func(name string) ProviderAccount {
		t.Helper()
		a, err := m.CreateProviderAccount(context.Background(), auth.Principal{}, tenant, CreateProviderAccountInput{Driver: acctHomeDriver, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	assigned, forOthers, toolOnly, forbidOnly := seed("assigned"), seed("others"), seed("tool-only"), seed("forbid-only")
	access := &fakeProfileAccess{}
	access.grantBearer(t, h, tenant, luis, assigned.Ref, "tool:"+acctHomeDriver)
	access.limit(assigned.Ref, forOthers.Ref, "tool:"+acctHomeDriver)
	access.deny(forOthers.Ref)
	access.bindOnly(forbidOnly.Ref)
	m.rt.ProfileAccess = access
	base := "/v1/m/sessions/provider-accounts"
	launch := func(ref string) resp {
		return h.doJSON("POST", "/v1/m/sessions/runs", luis, map[string]any{"provider_profile_ref": ref, "transport": "stream-json", "permission_mode": "default", "isolation": "native"}, hdr)
	}

	if r := h.do("GET", base+"/"+assigned.Ref, luis, hdr); r.code != http.StatusOK {
		t.Errorf("assignee reads the assigned login = %d %s, want 200", r.code, r.raw)
	}
	if r := h.do("GET", base, luis, hdr); r.code != http.StatusOK || !listed(r, assigned.Ref) {
		t.Errorf("assignee lists = %d %s, want the assigned login", r.code, r.raw)
	}
	r := launch(assigned.Ref)
	if r.code != http.StatusCreated {
		t.Errorf("assignee launches the assigned login = %d %s, want 201", r.code, r.raw)
	}
	run, _ := r.body["run_ref"].(string)
	t.Cleanup(func() { _, _ = m.stopRun(context.Background(), tenant, run, "", model.ActorUser) })

	// Assigned to someone else: absent for Luis, and refused.
	if r := h.do("GET", base+"/"+forOthers.Ref, luis, hdr); r.code != http.StatusNotFound {
		t.Errorf("read of a login assigned to others = %d %s, want 404", r.code, r.raw)
	}
	if r := launch(forOthers.Ref); r.code != http.StatusForbidden {
		t.Errorf("launch of a login assigned to others = %d %s, want 403", r.code, r.raw)
	}
	// Only the tool is assigned: the profile is not, so the login stays administrator-only.
	if r := h.do("GET", base+"/"+toolOnly.Ref, luis, hdr); r.code != http.StatusNotFound {
		t.Errorf("read of a login whose tool alone is assigned = %d %s, want 404", r.code, r.raw)
	}
	if r := launch(toolOnly.Ref); r.code != http.StatusForbidden {
		t.Errorf("launch of a login whose tool alone is assigned = %d %s, want 403", r.code, r.raw)
	}
	// Only a forbid binds the profile (it names someone else): nothing was assigned, so the
	// login stays the administrators', though the resolver calls it bound and lets anyone use it.
	if r := h.do("GET", base+"/"+forbidOnly.Ref, luis, hdr); r.code != http.StatusNotFound {
		t.Errorf("read of a login only a forbid binds = %d %s, want 404", r.code, r.raw)
	}
	if r := launch(forbidOnly.Ref); r.code != http.StatusForbidden {
		t.Errorf("launch of a login only a forbid binds = %d %s, want 403", r.code, r.raw)
	}
	// The launcher keeps control of their own run after the assignment is withdrawn, and when
	// the person count cannot be read.
	if run != "" {
		access.limit()
		count := m.ActiveUserCount
		m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 0, false, errors.New("directory unavailable") }
		if r := h.doJSON("POST", "/v1/m/sessions/runs/"+run+"/stop", luis, map[string]any{}, hdr); r.code < 200 || r.code > 299 {
			t.Errorf("launcher stops their own run after the assignment was withdrawn = %d %s, want 2xx", r.code, r.raw)
		}
		m.ActiveUserCount = count
		access.grantBearer(t, h, tenant, luis, assigned.Ref, "tool:"+acctHomeDriver)
		access.limit(assigned.Ref, forOthers.Ref, "tool:"+acctHomeDriver)
	}
	// An assignment that cannot be read refuses; it never opens the login.
	access.setErr(errors.New("assignments unavailable"))
	if r := h.do("GET", base+"/"+assigned.Ref, luis, hdr); r.code == http.StatusOK {
		t.Errorf("read with unreadable assignments = %d %s, want a refusal", r.code, r.raw)
	}
	access.setErr(nil)
	if r := h.do("GET", base+"/"+assigned.Ref, ana, hdr); r.code != http.StatusOK {
		t.Errorf("administrator read = %d %s", r.code, r.raw)
	}
}
