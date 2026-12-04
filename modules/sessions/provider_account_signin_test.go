// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// recordingSignIn stands in for the agent tools module: it records who each call named
// and answers as that module does, so the test sees exactly what reached the sign-in.
type recordingSignIn struct {
	mu    sync.Mutex
	calls []string
	// canceled are the accounts whose logins in progress the module was told to stop.
	canceled []string
	// onCancel, when set, runs at each stop, outside the lock: what the account was then.
	onCancel func(tenant model.TenantID, ref string)
	// assigned is the check the last start handed the login, to ask while it runs.
	assigned func(context.Context) bool
}

func (f *recordingSignIn) CancelAccountSignIns(tenant model.TenantID, ref string) {
	f.mu.Lock()
	f.canceled = append(f.canceled, tenant.String()+"/"+ref)
	onCancel := f.onCancel
	f.mu.Unlock()
	if onCancel != nil {
		onCancel(tenant, ref)
	}
}

func (f *recordingSignIn) cancelledAccounts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.canceled)
}

func (f *recordingSignIn) record(w http.ResponseWriter, code int, op, driver, ref, owner, id string) {
	f.mu.Lock()
	f.calls = append(f.calls, op+" "+driver+" "+ref+" "+owner+" "+id)
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"id": "flow-1", "driver": driver, "account_ref": ref, "state": "waiting"})
}

func (f *recordingSignIn) OwnSignInStatus(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext, driver, ref, owner string) {
	f.record(w, 200, "status", driver, ref, owner, "")
}
func (f *recordingSignIn) OwnSignInStart(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext, driver, ref, owner string, stillAssigned func(context.Context) bool) {
	f.mu.Lock()
	f.assigned = stillAssigned
	f.mu.Unlock()
	f.record(w, 202, "start", driver, ref, owner, "")
}
func (f *recordingSignIn) OwnSignInGet(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext, ref, owner, id string) {
	f.record(w, 200, "get", "", ref, owner, id)
}
func (f *recordingSignIn) OwnSignInCode(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext, ref, owner, id string) {
	f.record(w, 202, "code", "", ref, owner, id)
}
func (f *recordingSignIn) OwnSignInCancel(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext, ref, owner, id string) {
	f.record(w, 200, "cancel", "", ref, owner, id)
}

func (f *recordingSignIn) taken() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.calls
	f.calls = nil
	return out
}

// TestOwnerSignsInOwnAccountAndNobodyElseReachesIt (J5.4): the person whose own account it
// is starts, reads, completes and cancels its vendor sign-in on its account routes without
// system:admin, and the sign-in is told that person. A colleague gets the 404 an unknown
// account gets; the administrator, who sees the account as metadata, is refused with 403;
// a viewer lacks the permission; an account nobody owns stays the administrators' (409).
// None of them reaches the sign-in, and every answer is no-store.
func TestOwnerSignsInOwnAccountAndNobodyElseReachesIt(t *testing.T) {
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	signIn := &recordingSignIn{}
	m.AccountSignIn = signIn
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "arnela")
	ivan := h.userToken(root, tenant, "ivan@arnela.test", auth.RoleEditor)
	luis := h.userToken(root, tenant, "luis@arnela.test", auth.RoleEditor)
	marta := h.userToken(root, tenant, "marta@arnela.test", auth.RoleAdmin)
	viewer := h.viewerToken(root, tenant, "vera@arnela.test")
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, acctHomeDriver, ivan, luis, marta)
	hdr := tenantHdr(tenant)
	base := "/v1/m/sessions/provider-accounts"

	own := h.doJSON("POST", base+"/mine", ivan, map[string]any{"driver": acctHomeDriver}, hdr)
	if own.code != http.StatusCreated {
		t.Fatalf("Ivan's own account = %d %s, want 201", own.code, own.raw)
	}
	ref, _ := own.body["account_ref"].(string)
	owner, _ := own.body["owner_id"].(string)
	if ref == "" || owner == "" {
		t.Fatalf("Ivan's own account names no reference or owner: %s", own.raw)
	}
	signInPath := base + "/" + ref + "/sign-in"
	steps := []struct {
		method, path string
		body         any
		want         int
		call         string
	}{
		{"GET", signInPath, nil, http.StatusOK, "status " + acctHomeDriver + " " + ref + " " + owner + " "},
		{"POST", signInPath, map[string]any{}, http.StatusAccepted, "start " + acctHomeDriver + " " + ref + " " + owner + " "},
		{"GET", signInPath + "/flow-1", nil, http.StatusOK, "get  " + ref + " " + owner + " flow-1"},
		{"POST", signInPath + "/flow-1/code", map[string]any{"code": "abc"}, http.StatusAccepted, "code  " + ref + " " + owner + " flow-1"},
		{"DELETE", signInPath + "/flow-1", nil, http.StatusOK, "cancel  " + ref + " " + owner + " flow-1"},
	}
	send := func(token, method, path string, body any) resp {
		if body == nil {
			return h.do(method, path, token, hdr)
		}
		return h.doJSON(method, path, token, body, hdr)
	}
	for _, s := range steps {
		r := send(ivan, s.method, s.path, s.body)
		if r.code != s.want {
			t.Fatalf("Ivan %s %s = %d %s, want %d", s.method, s.path, r.code, r.raw, s.want)
		}
		if got := r.header.Get("Cache-Control"); got != "no-store" {
			t.Fatalf("Ivan %s %s Cache-Control = %q, want no-store", s.method, s.path, got)
		}
		if calls := signIn.taken(); len(calls) != 1 || calls[0] != s.call {
			t.Fatalf("Ivan %s %s reached the sign-in as %q, want [%q]", s.method, s.path, calls, s.call)
		}
	}

	// The colleague: the answer an unknown account gets, never one that says it exists.
	concealed := h.do("GET", base+"/"+ref, luis, hdr)
	if concealed.code != http.StatusNotFound {
		t.Fatalf("Luis reads Ivan's account = %d %s, want 404", concealed.code, concealed.raw)
	}
	refusals := []struct {
		who, token string
		want       int
		raw        string
	}{
		{"Luis (another person)", luis, http.StatusNotFound, concealed.raw},
		{"Marta (the administrator)", marta, http.StatusForbidden, ""},
		{"Vera (a viewer)", viewer, http.StatusForbidden, ""},
	}
	for _, who := range refusals {
		for _, s := range steps {
			r := send(who.token, s.method, s.path, s.body)
			if r.code != who.want || (who.raw != "" && r.raw != who.raw) {
				t.Fatalf("%s %s %s = %d %s, want %d %s", who.who, s.method, s.path, r.code, r.raw, who.want, who.raw)
			}
			if got := r.header.Get("Cache-Control"); got != "no-store" {
				t.Fatalf("%s %s %s Cache-Control = %q, want no-store", who.who, s.method, s.path, got)
			}
			if calls := signIn.taken(); len(calls) != 0 {
				t.Fatalf("%s %s %s reached the sign-in: %q", who.who, s.method, s.path, calls)
			}
		}
	}

	// An account nobody owns is signed in by an administrator from AI tools, not here.
	shared := h.doJSON("POST", base, marta, map[string]any{"driver": acctHomeDriver, "name": "shared"}, hdr)
	if shared.code != http.StatusCreated {
		t.Fatalf("Marta's ownerless account = %d %s, want 201", shared.code, shared.raw)
	}
	sharedRef, _ := shared.body["account_ref"].(string)
	if r := h.doJSON("POST", base+"/"+sharedRef+"/sign-in", marta, map[string]any{}, hdr); r.code != http.StatusConflict {
		t.Fatalf("Marta signs in an ownerless account here = %d %s, want 409", r.code, r.raw)
	}
	if calls := signIn.taken(); len(calls) != 0 {
		t.Fatalf("an ownerless account reached the sign-in: %q", calls)
	}

	// A node that runs no sign-in says so to the owner, deny-closed.
	m.AccountSignIn = nil
	if r := h.do("GET", signInPath, ivan, hdr); r.code != http.StatusServiceUnavailable {
		t.Fatalf("Ivan's sign-in status on a node without sign-in = %d %s, want 503", r.code, r.raw)
	}
}

// TestOwnSignInRefusesAWithdrawnTool (review of, finding 1): «granted, or it does not
// exist». Once an administrator withdraws the tool from Ivan, his own account's sign-in
// refuses him exactly as creating the account and launching on it do (403, the
// assignment's own answer), and never runs the tool's login. Stopping a login already
// running stays open to him.
func TestOwnSignInRefusesAWithdrawnTool(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	signIn := &recordingSignIn{}
	m.AccountSignIn = signIn
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "arnela")
	ivan := h.userToken(root, tenant, "ivan@arnela.test", auth.RoleEditor)
	hdr := tenantHdr(tenant)
	base := "/v1/m/sessions/provider-accounts"
	access := &fakeProfileAccess{}
	access.grantBearer(t, h, tenant, ivan, "tool:"+acctHomeDriver)
	m.rt.ProfileAccess = access

	own := h.doJSON("POST", base+"/mine", ivan, map[string]any{"driver": acctHomeDriver}, hdr)
	if own.code != http.StatusCreated {
		t.Fatalf("own account = %d %s", own.code, own.raw)
	}
	ref := own.body["account_ref"].(string)
	if r := h.do("GET", base+"/"+ref+"/sign-in", ivan, hdr); r.code != http.StatusOK {
		t.Fatalf("before the withdrawal: status = %d %s, want 200", r.code, r.raw)
	}
	_ = signIn.taken()

	// The administrator withdraws the tool from Ivan.
	access.deny("tool:" + acctHomeDriver)

	create := h.doJSON("POST", base+"/mine", ivan, map[string]any{"driver": acctHomeDriver}, hdr)
	if create.code != http.StatusForbidden {
		t.Fatalf("baseline: own-account create after withdrawal = %d %s, want 403", create.code, create.raw)
	}
	launch := h.doJSON("POST", "/v1/m/sessions/runs", ivan, map[string]any{"provider_profile_ref": ref, "transport": "stream-json", "permission_mode": "default", "isolation": "native"}, hdr)
	if launch.code != http.StatusForbidden {
		t.Fatalf("baseline: launch on own account after withdrawal = %d %s, want 403", launch.code, launch.raw)
	}
	_ = signIn.taken()

	for _, s := range []struct {
		method, path string
		body         any
	}{
		{"GET", base + "/" + ref + "/sign-in", nil},
		{"POST", base + "/" + ref + "/sign-in", map[string]any{}},
		{"GET", base + "/" + ref + "/sign-in/flow-1", nil},
		{"POST", base + "/" + ref + "/sign-in/flow-1/code", map[string]any{"code": "abc"}},
	} {
		var r resp
		if s.body == nil {
			r = h.do(s.method, s.path, ivan, hdr)
		} else {
			r = h.doJSON(s.method, s.path, ivan, s.body, hdr)
		}
		if r.code != http.StatusForbidden || r.raw != create.raw {
			t.Errorf("after withdrawal: %s %s = %d %s, want the create's 403 %s", s.method, s.path, r.code, r.raw, create.raw)
		}
		if calls := signIn.taken(); len(calls) != 0 {
			t.Errorf("after withdrawal: %s %s reached the sign-in: %q", s.method, s.path, calls)
		}
	}
	// He can still stop a login already running.
	if r := h.do("DELETE", base+"/"+ref+"/sign-in/flow-1", ivan, hdr); r.code != http.StatusOK {
		t.Fatalf("after withdrawal: cancel = %d %s, want 200", r.code, r.raw)
	}
	if calls := signIn.taken(); len(calls) != 1 || calls[0] != "cancel  "+ref+" "+own.body["owner_id"].(string)+" flow-1" {
		t.Fatalf("after withdrawal: cancel reached the sign-in as %q", calls)
	}
}

// TestRetiringOrClaimingAnAccountStopsItsSignIns (review of, finding 2): a login in
// progress never outlives a change of whose account it is. Retiring an account stops its
// logins (a person is removed only after their own accounts are retired, so their removal
// stops them too), and claiming an ownerless account stops the operator's logins on it, so
// no operator's code lands in what is now a person's own home.
func TestRetiringOrClaimingAnAccountStopsItsSignIns(t *testing.T) {
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	signIn := &recordingSignIn{}
	m.AccountSignIn = signIn
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "arnela")
	ivan := h.userToken(root, tenant, "ivan@arnela.test", auth.RoleEditor)
	marta := h.userToken(root, tenant, "marta@arnela.test", auth.RoleAdmin)
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, acctHomeDriver, ivan, marta)
	hdr := tenantHdr(tenant)
	base := "/v1/m/sessions/provider-accounts"

	own := h.doJSON("POST", base+"/mine", ivan, map[string]any{"driver": acctHomeDriver}, hdr)
	if own.code != http.StatusCreated {
		t.Fatalf("Ivan's own account = %d %s", own.code, own.raw)
	}
	ref := own.body["account_ref"].(string)
	if r := h.do("POST", "/v1/m/sessions/provider-profiles/"+ref+"/retire", marta, hdr); r.code != http.StatusOK {
		t.Fatalf("Marta retires Ivan's account = %d %s, want 200", r.code, r.raw)
	}
	if got := signIn.cancelledAccounts(); !slices.Contains(got, tenant.String()+"/"+ref) {
		t.Fatalf("retiring Ivan's account stopped the logins of %q, want %s among them", got, ref)
	}

	// A login nobody owns, as an upgrade leaves it (not a shared provider: that one is never
	// claimed). With two people only an administrator sees it, so Marta claims it.
	legacy, err := m.CreateProviderAccount(context.Background(), auth.Principal{}, tenant, CreateProviderAccountInput{Driver: acctHomeDriver, Name: "legacy"})
	if err != nil {
		t.Fatal(err)
	}
	before := len(signIn.cancelledAccounts())
	if r := h.doJSON("POST", base+"/"+legacy.Ref+"/claim", marta, map[string]any{}, hdr); r.code != http.StatusOK || r.body["owner_id"] == "" {
		t.Fatalf("Marta claims the ownerless account = %d %s, want 200 with her as owner", r.code, r.raw)
	}
	if got := signIn.cancelledAccounts(); !slices.Contains(got[before:], tenant.String()+"/"+legacy.Ref) {
		t.Fatalf("claiming the ownerless account stopped the logins of %q, want %s among them", got[before:], legacy.Ref)
	}
	// A claim asked again changes nothing, and stops nothing of its new owner's.
	before = len(signIn.cancelledAccounts())
	if r := h.doJSON("POST", base+"/"+legacy.Ref+"/claim", marta, map[string]any{}, hdr); r.code != http.StatusOK {
		t.Fatalf("Marta's claim again = %d %s, want 200", r.code, r.raw)
	}
	if got := signIn.cancelledAccounts(); len(got) != before {
		t.Fatalf("a repeated claim stopped the logins of %q", got[before:])
	}
}

// TestRetireDisableAndClaimStopLoginsBeforeTheirWrite ( B, C): a retire, a disable
// and a claim stop the account's logins before their write as well as after it, so no
// login that started earlier is left to take a code in the window between the commit and
// the stop that follows it.
func TestRetireDisableAndClaimStopLoginsBeforeTheirWrite(t *testing.T) {
	const inWrite = "inside an uncommitted write"
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	signIn := &recordingSignIn{}
	m.AccountSignIn = signIn
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "arnela")
	ivan := h.userToken(root, tenant, "ivan@arnela.test", auth.RoleEditor)
	marta := h.userToken(root, tenant, "marta@arnela.test", auth.RoleAdmin)
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, acctHomeDriver, ivan, marta)
	hdr := tenantHdr(tenant)
	base := "/v1/m/sessions/provider-accounts"

	// seen is what the account was at each stop, in order. A stop made inside the write's
	// own transaction cannot read the store (SQLite has one connection), so the read is
	// bounded and a stop that waits it out is one the write has not committed yet.
	var seen []string
	signIn.onCancel = func(tn model.TenantID, ref string) {
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer cancel()
		p, err := m.GetProfile(ctx, tn, ref)
		if ctx.Err() != nil {
			seen = append(seen, inWrite)
			return
		}
		if err != nil {
			seen = append(seen, "unreadable: "+err.Error())
			return
		}
		seen = append(seen, p.State+" owner="+p.OwnerRef)
	}
	firstStop := func(what string) string {
		t.Helper()
		if len(seen) < 2 {
			t.Fatalf("%s stopped the account's logins %d time(s) (%q), want once before its write and once after", what, len(seen), seen)
		}
		return seen[0]
	}

	own := h.doJSON("POST", base+"/mine", ivan, map[string]any{"driver": acctHomeDriver}, hdr)
	if own.code != http.StatusCreated {
		t.Fatalf("Ivan's own account = %d %s", own.code, own.raw)
	}
	ref, owner := own.body["account_ref"].(string), own.body["owner_id"].(string)
	seen = nil
	if r := h.do("POST", "/v1/m/sessions/provider-profiles/"+ref+"/retire", marta, hdr); r.code != http.StatusOK {
		t.Fatalf("Marta retires Ivan's account = %d %s", r.code, r.raw)
	}
	if got, want := firstStop("the retire"), ProfileActive+" owner="+owner; got != want {
		t.Fatalf("the retire first stopped the logins of an account that was %q, want %q (before the write)", got, want)
	}

	disabled, err := m.CreateProviderAccount(context.Background(), auth.Principal{}, tenant, CreateProviderAccountInput{Driver: acctHomeDriver, Name: "to-disable"})
	if err != nil {
		t.Fatal(err)
	}
	seen = nil
	if r := h.doJSON("PATCH", "/v1/m/sessions/provider-profiles/"+disabled.Ref, marta, map[string]any{"state": ProfileDisabled}, hdr); r.code != http.StatusOK {
		t.Fatalf("Marta disables the account = %d %s", r.code, r.raw)
	}
	if got, want := firstStop("the disable"), ProfileActive+" owner="; got != want {
		t.Fatalf("the disable first stopped the logins of an account that was %q, want %q (before the write)", got, want)
	}
	if !slices.Contains(signIn.cancelledAccounts(), tenant.String()+"/"+disabled.Ref) {
		t.Fatalf("disabling the account stopped the logins of %q, want %s among them", signIn.cancelledAccounts(), disabled.Ref)
	}

	legacy, err := m.CreateProviderAccount(context.Background(), auth.Principal{}, tenant, CreateProviderAccountInput{Driver: acctHomeDriver, Name: "legacy"})
	if err != nil {
		t.Fatal(err)
	}
	seen = nil
	if r := h.doJSON("POST", base+"/"+legacy.Ref+"/claim", marta, map[string]any{}, hdr); r.code != http.StatusOK {
		t.Fatalf("Marta claims the ownerless account = %d %s", r.code, r.raw)
	}
	// The claim stops inside its transaction, after its checks: the account then is still
	// ownerless, or the read waits for that transaction to commit.
	if got, want := firstStop("the claim"), ProfileActive+" owner="; got != want && got != inWrite {
		t.Fatalf("the claim first stopped the logins of an account that was %q, want %q or %q (before the write)", got, want, inWrite)
	}
}

// TestOwnSignInAsksWhileItRunsWhetherTheToolIsStillAssigned ( D): a login started on
// a person's own account is handed the check of the tool's assignment, so a withdrawal
// made while it runs (a device login needs no further request) is seen by it.
func TestOwnSignInAsksWhileItRunsWhetherTheToolIsStillAssigned(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	signIn := &recordingSignIn{}
	m.AccountSignIn = signIn
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "arnela")
	ivan := h.userToken(root, tenant, "ivan@arnela.test", auth.RoleEditor)
	hdr := tenantHdr(tenant)
	base := "/v1/m/sessions/provider-accounts"
	access := &fakeProfileAccess{}
	access.grantBearer(t, h, tenant, ivan, "tool:"+acctHomeDriver)
	m.rt.ProfileAccess = access

	own := h.doJSON("POST", base+"/mine", ivan, map[string]any{"driver": acctHomeDriver}, hdr)
	if own.code != http.StatusCreated {
		t.Fatalf("own account = %d %s", own.code, own.raw)
	}
	ref := own.body["account_ref"].(string)
	if r := h.doJSON("POST", base+"/"+ref+"/sign-in", ivan, map[string]any{}, hdr); r.code != http.StatusAccepted {
		t.Fatalf("start = %d %s", r.code, r.raw)
	}
	signIn.mu.Lock()
	assigned := signIn.assigned
	signIn.mu.Unlock()
	if assigned == nil {
		t.Fatal("the start handed the login no way to ask whether the tool is still assigned")
	}
	if !assigned(context.Background()) {
		t.Fatal("before the withdrawal the login is told the tool is not assigned")
	}
	access.deny("tool:" + acctHomeDriver)
	if assigned(context.Background()) {
		t.Fatal("after the withdrawal the login is told the tool is still assigned")
	}
}

// TestRefusedClaimLeavesTheAccountsLoginRunning ( B): a claim the account refuses
// (here, the person already owns an account of that tool) changes nothing, so it does not
// stop the login an operator has in progress on that account.
func TestRefusedClaimLeavesTheAccountsLoginRunning(t *testing.T) {
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	signIn := &recordingSignIn{}
	m.AccountSignIn = signIn
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "arnela")
	marta := h.userToken(root, tenant, "marta@arnela.test", auth.RoleAdmin)
	hdr := tenantHdr(tenant)
	base := "/v1/m/sessions/provider-accounts"

	if own := h.doJSON("POST", base+"/mine", marta, map[string]any{"driver": acctHomeDriver}, hdr); own.code != http.StatusCreated {
		t.Fatalf("Marta's own account = %d %s", own.code, own.raw)
	}
	legacy, err := m.CreateProviderAccount(context.Background(), auth.Principal{}, tenant, CreateProviderAccountInput{Driver: acctHomeDriver, Name: "legacy"})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if r := h.doJSON("POST", base+"/"+legacy.Ref+"/claim", marta, map[string]any{}, hdr); r.code != http.StatusConflict {
			t.Fatalf("Marta claims an account of a tool she already has = %d %s, want 409", r.code, r.raw)
		}
	}
	if got := signIn.cancelledAccounts(); slices.Contains(got, tenant.String()+"/"+legacy.Ref) {
		t.Fatalf("a refused claim stopped the logins of %q; the operator's login on %s must keep running", got, legacy.Ref)
	}
}
