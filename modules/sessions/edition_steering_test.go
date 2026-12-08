// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Steering your own session is Community; steering a session another person started is
// Business oversight (docs/editions.md, "Steer a session"). The steering routes ask for
// sessions:run:write as ever; on top of that, the run routes' owner rule answers anyone but
// the launcher 404, the answer their reads get, unless an engine with the Business seam
// (Dependencies.SteerOthers) admits an administrator (sessions:run:admin) under oversight.

// steeringFixture is a journey engine with an administrator, a viewer and two editors.
type steeringFixture struct {
	t                               *testing.T
	m                               *Module
	h                               *harness
	admin, viewer, owner, colleague string
	tenant                          model.TenantID
	workspaceRef, profileRef        any
}

func newSteeringFixture(t *testing.T) *steeringFixture {
	t.Helper()
	m, h, admin, tenant := journeyOnProductionTransport(t)
	if m.rt.ProfileAccess == nil {
		m.rt.ProfileAccess = unrestrictedProfileAccess{}
	}
	wr := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": t.TempDir(), "name": "ws-steer"}, tenantHdr(tenant))
	if wr.code != http.StatusCreated {
		t.Fatalf("workspace = %d %s", wr.code, wr.raw)
	}
	return &steeringFixture{
		t: t, m: m, h: h, admin: admin, tenant: tenant,
		viewer:       h.viewerToken(admin, tenant, "viewer@steer.test"),
		owner:        h.userToken(admin, tenant, "owner@steer.test", auth.RoleEditor),
		colleague:    h.userToken(admin, tenant, "colleague@steer.test", auth.RoleEditor),
		workspaceRef: wr.body["workspace_ref"], profileRef: ensureRuntimeTestProfileRef(t, m, tenant),
	}
}

// launch starts a session as the holder of token and returns its run_ref.
func (f *steeringFixture) launch(token string) string {
	f.t.Helper()
	created := f.h.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{
		"workspace_ref": f.workspaceRef, "provider_profile_ref": f.profileRef,
		"transport": "stream-json", "isolation": "native", "permission_mode": "default",
	}, tenantHdr(f.tenant))
	if created.code != http.StatusCreated {
		f.t.Fatalf("launch = %d %s", created.code, created.raw)
	}
	ref, _ := created.body["run_ref"].(string)
	if ref == "" {
		f.t.Fatalf("launch returned no run_ref: %s", created.raw)
	}
	return ref
}

type steeringCall struct {
	name, method, suffix string
	body                 any
}

var steeringCalls = []steeringCall{
	{"input", "POST", "/input", map[string]any{"line": `{"type":"user","message":{"role":"user","content":"continue"}}`}},
	{"resume", "POST", "/resume", nil},
	{"peers", "PUT", "/peers", map[string]any{"peers": []string{}}},
	{"rename", "PUT", "/name", map[string]any{"name": "x"}},
	{"archive", "POST", "/archive", nil},
	{"unarchive", "DELETE", "/archive", nil},
}

func (f *steeringFixture) do(token, ref string, c steeringCall) resp {
	return f.h.doJSON(c.method, "/v1/m/sessions/runs/"+ref+c.suffix, token, c.body, tenantHdr(f.tenant))
}

// requireAbsent fails unless got is the answer a run the caller does not reach gets: the
// 404 of its reads.
func requireAbsent(t *testing.T, who, call string, got resp) {
	t.Helper()
	errBody, _ := got.body["error"].(map[string]any)
	if got.code != http.StatusNotFound || errBody["message"] != "not found" {
		t.Errorf("%s: %s = %d %s, want the 404 of a session they do not reach", who, call, got.code, got.raw)
	}
}

// requireReached fails when the route answered with the role check (403) or the edition
// refusal (501) instead of its own handler.
func requireReached(t *testing.T, who, call string, got resp) {
	t.Helper()
	if got.code == http.StatusNotImplemented || got.code == http.StatusForbidden {
		t.Errorf("%s: %s = %d %s, want the route's own answer", who, call, got.code, got.raw)
	}
}

func TestSteeringAnotherPersonsSessionRequiresBusiness(t *testing.T) {
	f := newSteeringFixture(t)
	ref := f.launch(f.owner)

	// Business: an administrator under oversight steers it; a colleague who is not one
	// does not reach it, as they do not read it.
	f.m.rt.SteerOthers = steerOthersLicensed
	if got := f.do(f.admin, ref, steeringCalls[0]); got.code != http.StatusAccepted {
		t.Errorf("Business administrator: input = %d %s, want 202", got.code, got.raw)
	}
	for _, c := range steeringCalls[1:] {
		requireReached(t, "Business administrator", c.name, f.do(f.admin, ref, c))
	}
	for _, c := range steeringCalls {
		requireAbsent(t, "Business colleague", c.name, f.do(f.colleague, ref, c))
	}

	// Community: the launcher steers their own session.
	f.m.rt.SteerOthers = nil
	if got := f.do(f.owner, ref, steeringCalls[0]); got.code != http.StatusAccepted {
		t.Errorf("Community launcher: input = %d %s, want 202", got.code, got.raw)
	}
	for _, c := range steeringCalls[1:] {
		requireReached(t, "Community launcher", c.name, f.do(f.owner, ref, c))
	}
	// Community: the colleague and the administrator are refused on every call, as absent.
	for _, c := range steeringCalls {
		requireAbsent(t, "Community colleague", c.name, f.do(f.colleague, ref, c))
		requireAbsent(t, "Community administrator", c.name, f.do(f.admin, ref, c))
	}
	// A viewer, whose role refuses every call, is told what its read tells: the session it
	// did not start is absent (404), never a 403 that tells it exists nor an edition refusal.
	for _, c := range steeringCalls {
		requireAbsent(t, "viewer", c.name, f.do(f.viewer, ref, c))
	}
}

// steerOthersLicensed is the Business seam under a license that covers steering.
func steerOthersLicensed() error { return nil }

// A Business build asks its gate on every administrator's call: without a license that
// covers oversight, the administrator does not reach another person's session (404, as
// their reads) and the call never runs, while the launcher still steers their own session.
func TestSteeringAnotherPersonsSessionNeedsALiveLicence(t *testing.T) {
	f := newSteeringFixture(t)
	ref := f.launch(f.owner)
	asked := 0
	f.m.rt.SteerOthers = func() error {
		asked++
		return license.AddonRequired("session-steering", "steer-others")
	}
	// Every call asks the gate: whether the administrator reaches the session decides both
	// the admission and how a refusal would be told (403 or the read's 404).
	for _, c := range steeringCalls {
		before := asked
		requireAbsent(t, "unlicensed administrator", c.name, f.do(f.admin, ref, c))
		if asked == before {
			t.Errorf("unlicensed administrator: %s did not ask the gate", c.name)
		}
	}
	if got := f.do(f.owner, ref, steeringCalls[0]); got.code != http.StatusAccepted {
		t.Errorf("unlicensed launcher: input = %d %s, want 202", got.code, got.raw)
	}
	for _, c := range steeringCalls[1:] {
		requireReached(t, "unlicensed launcher", c.name, f.do(f.owner, ref, c))
	}
}

// The refusal comes before the handler reads its body: a colleague who sends images, a
// fenced input or a malformed message hears the 404 of a session they do not reach, not
// the images path or a 400, and a run that does not exist is the route's own 404.
func TestSteeringRefusalComesBeforeTheHandlerReadsTheBody(t *testing.T) {
	f := newSteeringFixture(t)
	ref := f.launch(f.owner)
	for name, body := range map[string]any{
		"images":       map[string]any{"text": "look", "attachments": []map[string]any{{"id": "att_1"}}},
		"fenced input": map[string]any{"text": "go", "work_lease_fence": 7},
		"bad fence":    map[string]any{"work_lease_fence": -1},
		"empty":        map[string]any{},
	} {
		got := f.do(f.colleague, ref, steeringCall{"input", "POST", "/input", body})
		requireAbsent(t, "Community colleague, "+name, "input", got)
	}
	for _, c := range steeringCalls {
		if got := f.do(f.colleague, "no-such-run", c); got.code != http.StatusNotFound {
			t.Errorf("unknown run: %s = %d %s, want 404", c.name, got.code, got.raw)
		}
	}
}

// A launch by API token is the token owner's session: another account is refused, and the
// owner's own login steers it.
func TestSteeringATokenLaunchedSessionBelongsToTheTokenOwner(t *testing.T) {
	f := newSteeringFixture(t)
	issued := f.h.doJSON("POST", "/v1/tokens", f.admin, map[string]any{"name": "ci", "tenant": f.tenant.String(), "role": auth.RoleEditor}, nil)
	token, _ := issued.body["token"].(string)
	if issued.code != http.StatusCreated || token == "" {
		t.Fatalf("token = %d %s", issued.code, issued.raw)
	}
	ref := f.launch(token)
	for _, c := range steeringCalls {
		requireAbsent(t, "colleague on a token launch", c.name, f.do(f.colleague, ref, c))
	}
	if got := f.do(f.admin, ref, steeringCalls[0]); got.code != http.StatusAccepted {
		t.Errorf("token owner's login: input = %d %s, want 202", got.code, got.raw)
	}
}

// runLauncher and foreignSteering compare accounts, not credentials: the launcher's own API
// token is the launcher, a resume does not hand the session to the resumer, and a session
// the engine cannot attribute to an account is not "another person's".
func TestForeignSteeringComparesAccounts(t *testing.T) {
	a, b := model.NewID(), model.NewID()
	user := func(id model.ID) auth.Principal {
		return auth.Principal{Kind: auth.KindUser, UserID: id, CredID: model.NewID()}
	}
	token := func(owner model.ID) auth.Principal {
		return auth.Principal{Kind: auth.KindToken, UserID: owner, CredID: model.NewID()}
	}
	for _, c := range []struct {
		name     string
		holder   string // claim_holder
		launcher string // launcher_user_id
		caller   auth.Principal
		want     bool
	}{
		{"same login", "user:" + a.String(), a.String(), user(a), false},
		{"other login", "user:" + a.String(), a.String(), user(b), true},
		{"row from before the launcher stamp: same login", "user:" + a.String(), "", user(a), false},
		{"row from before the launcher stamp: other login", "user:" + a.String(), "", user(b), true},
		{"launcher's own token", "user:" + a.String(), a.String(), token(a), false},
		{"other account's token", "user:" + a.String(), a.String(), token(b), true},
		{"standalone token on a user's session", "user:" + a.String(), a.String(), token(""), false},
		{"token launch, owner logs in", "token:" + model.NewID().String(), a.String(), user(a), false},
		{"token launch, other login", "token:" + model.NewID().String(), a.String(), user(b), true},
		{"token launch before the stamp: nobody to compare", "token:" + model.NewID().String(), "", user(a), false},
		{"resumed by another account: still the launcher's", "user:" + b.String(), a.String(), user(a), false},
		{"resumed by another account: the resumer is not the launcher", "user:" + b.String(), a.String(), user(b), true},
		{"launched by an agent or work lease", "agent:build", "", user(a), false},
		{"no recorded launcher", "", "", user(a), false},
	} {
		rec := model.Record{colClaimHolder: c.holder}
		if c.launcher != "" {
			rec[colRunLauncherUserID] = c.launcher
		}
		if got := foreignSteering(runLauncher(rec), c.caller); got != c.want {
			t.Errorf("%s: foreignSteering = %v, want %v", c.name, got, c.want)
		}
	}
}

// An administrator under Business oversight stops or interrupts another person's session,
// and the audit ledger names whose session it was: the launcher's account sits beside the
// actor (a login or another account's API token), so no join to the launch entry is needed
// (a token launch's actor is the token, not the account). The launcher's own stop names
// nobody.
func TestForeignStopAndInterruptNameTheLauncherInTheAudit(t *testing.T) {
	f := newSteeringFixture(t)
	f.m.rt.SteerOthers = steerOthersLicensed
	foreign, own, byToken := f.launch(f.owner), f.launch(f.owner), f.launch(f.owner)
	issued := f.h.doJSON("POST", "/v1/tokens", f.admin, map[string]any{"name": "ops", "tenant": f.tenant.String(), "role": auth.RoleAdmin}, nil)
	token, _ := issued.body["token"].(string)
	if issued.code != http.StatusCreated || token == "" {
		t.Fatalf("token = %d %s", issued.code, issued.raw)
	}
	rec, err := f.m.loadRun(t.Context(), f.tenant, foreign)
	if err != nil {
		t.Fatal(err)
	}
	launcher := rec.String(colRunLauncherUserID)
	if launcher == "" {
		t.Fatal("the launch stamped no launcher account")
	}
	// Meta is nil on every audit read path, so it is observed as appended.
	var drafts []model.AuditDraft
	awaitRunFollowUps(f.m)
	original := f.m.Data
	f.m.Data = idlePolicyAuditFaultData{ModuleData: original, seen: &drafts}
	t.Cleanup(func() { awaitRunFollowUps(f.m); f.m.Data = original })
	// The interrupting entry is written before the turn is touched, whatever the answer.
	f.do(f.admin, foreign, steeringCall{"interrupt", "POST", "/interrupt", nil})
	for who, ref := range map[string]string{f.admin: foreign, f.owner: own, token: byToken} {
		if got := f.do(who, ref, steeringCall{"stop", "POST", "/stop", nil}); got.code != http.StatusOK {
			t.Fatalf("stop = %d %s", got.code, got.raw)
		}
	}
	foreignID := model.ID(storedRunIDForTest(t, f.h.st, f.tenant, foreign))
	ownID := model.ID(storedRunIDForTest(t, f.h.st, f.tenant, own))
	byTokenID := model.ID(storedRunIDForTest(t, f.h.st, f.tenant, byToken))
	for _, c := range []struct {
		action string
		target model.ID
		want   any
	}{
		{"sessions.run.interrupting", foreignID, launcher},
		{"sessions.run.stopping", foreignID, launcher},
		{"sessions.run.stopping", ownID, nil},
		{"sessions.run.stopping", byTokenID, launcher}, // the launcher of all three runs
	} {
		n := 0
		for _, d := range drafts {
			if d.Action != c.action || d.TargetID != c.target {
				continue
			}
			n++
			if got := d.Meta["launcher_user_id"]; got != c.want {
				t.Errorf("%s by %s: launcher_user_id = %v, want %v", c.action, d.Actor, got, c.want)
			}
		}
		if n == 0 {
			t.Errorf("no %s entry on %s", c.action, c.target)
		}
	}
}

// A run with no live process (a launch still waiting for approval) is stopped straight to
// stopped, without a stopping entry; a colleague's stop of it names the launcher too.
func TestForeignStopOfAWaitingLaunchNamesTheLauncherInTheAudit(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()), WithLaunchGate(&controlledLaunchApproval{}))
	run, err := createProfiledTestRun(t, m, t.Context(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: "user:launcher", ActorKind: model.ActorUser,
	})
	if err != nil || run.State != stateWaitingApproval {
		t.Fatalf("parked launch = %q, err %v, want waiting_approval", run.State, err)
	}
	var drafts []model.AuditDraft
	awaitRunFollowUps(m)
	original := m.Data
	m.Data = idlePolicyAuditFaultData{ModuleData: original, seen: &drafts}
	t.Cleanup(func() { awaitRunFollowUps(m); m.Data = original })
	if _, err := m.stopRun(t.Context(), tenant, run.RunRef, "user:colleague", model.ActorUser); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, d := range drafts {
		if d.Action != "sessions.run.stopped" {
			continue
		}
		n++
		if got := d.Meta["launcher_user_id"]; got != "launcher" {
			t.Errorf("stopped by %s: launcher_user_id = %v, want launcher", d.Actor, got)
		}
	}
	if n == 0 {
		t.Error("no sessions.run.stopped entry")
	}
}

func TestCleanupQueueRequiresOwnershipOrLiveOversight(t *testing.T) {
	f := newSteeringFixture(t)
	otherTenant := f.h.createOrg(f.admin, "other-cleanup")
	ctx := t.Context()
	authenticator := auth.NewAuthenticator(f.h.st, nil)
	admin, err := authenticator.Authenticate(ctx, f.admin)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := authenticator.Authenticate(ctx, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	if auth.PersonRefFromActor(admin.Actor()).Compare(auth.PersonRefOf(admin)) != auth.PersonSame {
		t.Fatal("legacy claim must identify the administrator performing teardown")
	}
	const marker = "queued fixture message"
	// Persist a stopped session in the same folder as the HTTP fixture. Legacy
	// records predate the launcher stamp and may still have queued messages.
	seed := func(launcher string, legacy bool) string {
		t.Helper()
		ref := f.launch(launcher)
		if got := f.do(launcher, ref, steeringCall{"stop", "POST", "/stop", nil}); got.code != http.StatusOK {
			t.Fatalf("stop returned %d", got.code)
		}
		if got := f.do(launcher, ref, steeringCall{"queue", "POST", "/queue", map[string]any{"text": marker}}); got.code != http.StatusCreated {
			t.Fatalf("queue returned %d", got.code)
		}
		if legacy {
			err := f.h.st.Mutate(ctx, f.tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(runKind)
				if err != nil {
					return err
				}
				rec, err := findRunRec(ctx, repo, ref)
				if err != nil {
					return err
				}
				rec[colRunLauncherUserID] = nil
				rec[colClaimHolder] = admin.Actor()
				_, err = repo.Update(ctx, rec)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		return ref
	}
	foreign := seed(f.owner, false)
	for _, state := range []string{"none", "engineer", "lapsed"} {
		t.Run(state, func(t *testing.T) {
			f.m.rt.SteerOthers = nil
			if state != "none" {
				f.m.rt.SteerOthers = func() error { return license.AddonRequired("session-steering", "steer-others") }
			}
			for _, query := range []string{"", "?person=" + owner.UserID.String()} {
				got := f.do(f.admin, foreign, steeringCall{"cleanup", "POST", "/cleanup" + query, nil})
				if got.code != http.StatusNotFound || strings.Contains(got.raw, marker) {
					t.Fatalf("foreign cleanup returned %d or exposed queue content", got.code)
				}
				got = f.do(f.admin, seed(f.owner, true), steeringCall{"cleanup", "POST", "/cleanup" + query, nil})
				if got.code != http.StatusOK || got.body["state"] != stateCleaned || got.body["discarded_queue"] != nil || strings.Contains(got.raw, marker) {
					t.Fatalf("legacy teardown returned %d or exposed queue content", got.code)
				}
			}
			got := f.do(f.owner, seed(f.owner, false), steeringCall{"cleanup", "POST", "/cleanup", nil})
			assertCleanupQueue(t, got, marker)
			assertCleanupQueue(t, f.do(f.admin, seed(f.admin, false), steeringCall{"cleanup", "POST", "/cleanup", nil}), marker)
		})
	}
	f.m.rt.SteerOthers = steerOthersLicensed
	path := "/v1/m/sessions/runs/" + foreign + "/cleanup"
	if got := f.h.doJSON("POST", path, f.admin, nil, tenantHdr(otherTenant)); got.code != http.StatusNotFound || strings.Contains(got.raw, marker) {
		t.Fatalf("cross-tenant cleanup returned %d or exposed queue content", got.code)
	}
	if got := f.h.doJSON("POST", path, f.admin, nil, tenantHdr(f.tenant)); got.code != http.StatusOK || got.body["state"] != stateCleaned || got.body["discarded_queue"] != nil || strings.Contains(got.raw, marker) {
		t.Fatalf("oversight cleanup returned %d or exposed queue content: %s", got.code, got.raw)
	}
}

func assertCleanupQueue(t *testing.T, got resp, text string) {
	t.Helper()
	items, _ := got.body["discarded_queue"].([]any)
	if got.code != http.StatusOK || len(items) != 1 || items[0].(map[string]any)["text"] != text {
		t.Fatalf("authorized cleanup returned %d and %d queued items", got.code, len(items))
	}
}
