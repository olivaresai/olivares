// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// A session belongs to the person who started it, whatever login it runs on.
// On a login nobody owns (the organization's key the administrators assign, J5) a
// colleague who works in the same folder used to stop, cut, move, commit in, open the app
// of and hand off another person's session, while every read of it answered 404; the
// handoff copied the whole conversation into a new session of the colleague's own. Every
// run route now asks one owner rule (refuseUnreachedRun): the launcher, or an
// administrator under Business oversight; a handoff and a move, which take the
// conversation into another account, are the launcher's only.

// sharedLoginFixture is Ana's running Claude Code session on the organization's login, with
// its conversation stored, in the folder Ana and Luis both work in. Luis is an Editor: he
// holds every permission the run routes ask, so only the owner rule can refuse him.
type sharedLoginFixture struct {
	m                          *Module
	h                          *harness
	admin, launcher, colleague string
	tenant                     model.TenantID
	hdr                        map[string]string
	org, orgOther              string // two logins nobody owns (profile refs)
	homeOther                  string // orgOther's config home, where a handoff writes the transcript
	runRef                     string
}

func newSharedLoginFixture(t *testing.T) *sharedLoginFixture {
	t.Helper()
	fr := &fakeRunner{initSID: moveTestSID}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	f := &sharedLoginFixture{m: m, h: h, admin: admin, tenant: tenant, hdr: tenantHdr(tenant)}
	configA, userA, configB, userB := twoHomes(t)
	profile := func(config, user, name string) string {
		r := h.doJSON("POST", "/v1/m/sessions/provider-profiles", admin,
			map[string]any{"driver": "claude", "config_home": config, "user_home": user, "display_name": name}, f.hdr)
		if r.code != http.StatusCreated {
			t.Fatalf("profile %s = %d %s", name, r.code, r.raw)
		}
		return r.body["profile_ref"].(string)
	}
	f.org, f.orgOther = profile(configA, userA, "Organization key"), profile(configB, userB, "Organization key, second")
	f.homeOther = configB
	for _, ref := range []string{f.org, f.orgOther} {
		prof, err := m.GetProfile(context.Background(), tenant, ref)
		if err != nil || prof.OwnerRef != "" {
			t.Fatalf("profile %s = owner %q, err %v; the fixture needs a login nobody owns", ref, prof.OwnerRef, err)
		}
	}
	f.launcher = h.userToken(admin, tenant, "ana@acme.test", auth.RoleEditor)
	f.colleague = h.userToken(admin, tenant, "luis@acme.test", auth.RoleEditor)
	f.m.rt.ProfileAccess = toolForPeople(t, h, tenant, "claude", admin, f.launcher, f.colleague).withProfiles(f.org, f.orgOther)
	r := h.doJSON("POST", "/v1/m/sessions/runs", f.launcher,
		map[string]any{"transport": "stream-json", "permission_mode": "default", "isolation": "native", "provider_profile_ref": f.org}, f.hdr)
	if r.code != http.StatusCreated {
		t.Fatalf("Ana's launch = %d %s", r.code, r.raw)
	}
	f.runRef = r.body["run_ref"].(string)
	waitFor(t, "session id capture", func() bool {
		d, _ := m.getRun(context.Background(), tenant, f.runRef)
		return d.ClaudeSessionID == moveTestSID
	})
	seedClaudeState(t, configA, moveTestSID)
	return f
}

func (f *sharedLoginFixture) do(token string, c steeringCall) resp {
	return f.h.doJSON(c.method, "/v1/m/sessions/runs/"+f.runRef+c.suffix, token, c.body, f.hdr)
}

// state is the session as its launcher reads it.
func (f *sharedLoginFixture) state(t *testing.T) runDTO {
	t.Helper()
	d, err := f.m.getRun(context.Background(), f.tenant, f.runRef)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// actsOnARun is every route that acts on one run, with a body its handler would take.
func (f *sharedLoginFixture) actsOnARun() []steeringCall {
	return []steeringCall{
		{"stop", "POST", "/stop", nil},
		{"interrupt", "POST", "/interrupt", nil},
		{"task stop", "POST", "/tasks/task-1/stop", nil},
		{"move", "POST", "/move", map[string]any{"provider_profile_ref": f.orgOther}},
		{"handoff", "POST", "/handoff", map[string]any{"provider_profile_ref": f.orgOther}},
		{"git stage", "POST", "/git/stage", map[string]any{"paths": []string{"README.md"}}},
		{"git unstage", "POST", "/git/unstage", map[string]any{"paths": []string{"README.md"}}},
		{"git stage hunk", "POST", "/git/stage", map[string]any{"hunk": map[string]any{"path": "README.md", "id": strings.Repeat("a", 64)}}},
		{"git unstage hunk", "POST", "/git/unstage", map[string]any{"hunk": map[string]any{"path": "README.md", "id": strings.Repeat("a", 64)}}},
		{"git commit", "POST", "/git/commit", map[string]any{"message": "taken over"}},
		{"git branch", "POST", "/git/branch", map[string]any{"name": "taken-over"}},
		{"git init", "POST", "/git/init", nil},
		{"git merge", "POST", "/git/merge", nil},
		{"git resolve", "POST", "/git/resolve", map[string]any{"path": "README.md", "side": "ours"}},
		{"git continue", "POST", "/git/continue", nil},
		{"git abort", "POST", "/git/abort", nil},
		{"git resolve with the agent", "POST", "/git/resolve-with-agent", nil},
		{"rewind", "POST", "/checkpoints/1/rewind", nil},
		{"attachment", "POST", "/attachments", map[string]any{"name": "x.png"}},
		{"preview", "POST", "/preview", map[string]any{"port": 3000}},
		{"commands", "GET", "/commands", nil},
		{"input", "POST", "/input", map[string]any{"text": "continue"}},
		{"queue", "POST", "/queue", map[string]any{"text": "next"}},
		{"resume", "POST", "/resume", nil},
		{"peers", "PUT", "/peers", map[string]any{"peers": []string{}}},
		{"rename", "PUT", "/name", map[string]any{"name": "taken over"}},
		{"title", "POST", "/title", nil},
		{"archive", "POST", "/archive", nil},
		{"cleanup", "POST", "/cleanup", nil},
		{"delete", "DELETE", "", nil},
	}
}

// readsOfARun are reads the colleague was already refused, for the answer to compare.
var readsOfARun = []steeringCall{
	{"get", "GET", "", nil},
	{"messages", "GET", "/messages", nil},
	{"handoff preview", "GET", "/handoff", nil},
	{"events", "GET", "/events", nil},
}

// reachedHandler reports whether a route answered with its handler rather than a refusal of
// the caller: not the concealed 404 (absent, the body a read of an unreached run gets), not
// a 403, not the edition's 501. A handler's own 404 (no process listens on a port) has its
// own body.
func reachedHandler(got, absent resp) bool {
	return got.code != http.StatusForbidden && got.code != http.StatusNotImplemented &&
		(got.code != http.StatusNotFound || got.raw != absent.raw)
}

func TestColleagueCannotActOnAnotherPersonsSessionOnASharedLogin(t *testing.T) {
	f := newSharedLoginFixture(t)
	runs := countRows(t, f.m, f.tenant, runKind)
	// What a run the colleague cannot read answers: the same 404 on every read.
	absent := f.do(f.colleague, readsOfARun[0])
	if absent.code != http.StatusNotFound {
		t.Fatalf("colleague read of Ana's session = %d %s, want 404", absent.code, absent.raw)
	}

	refused := func(who, token string, calls []steeringCall) {
		t.Helper()
		for _, c := range append(append([]steeringCall{}, readsOfARun...), calls...) {
			got := f.do(token, c)
			if got.code != http.StatusNotFound || got.raw != absent.raw {
				t.Errorf("%s: %s = %d %s, want the read's 404 %s", who, c.name, got.code, got.raw, absent.raw)
			}
			if strings.Contains(got.raw, "BLUE-HERON") {
				t.Errorf("%s: %s answered with Ana's conversation: %s", who, c.name, got.raw)
			}
		}
	}
	unchanged := func(who string) {
		t.Helper()
		if d := f.state(t); d.State != stateRunning || d.ProviderProfileRef != f.org || d.Name != "" || d.ArchivedAt != "" {
			t.Errorf("%s changed Ana's session: state %s, profile %s, name %q, archived %q", who, d.State, d.ProviderProfileRef, d.Name, d.ArchivedAt)
		}
		if n := countRows(t, f.m, f.tenant, runKind); n != runs {
			t.Errorf("%s: %d sessions, want %d: a refused handoff started one", who, n, runs)
		}
		// The handoff never copies Ana's conversation anywhere the colleague reaches.
		if files := attachmentsIn(t, f.homeOther); len(files) != 0 {
			t.Errorf("%s: a transcript was written into the target's home: %v", who, files)
		}
		noStateIn(t, f.homeOther)
		mine := f.h.do("GET", "/v1/m/sessions/runs", f.colleague, f.hdr)
		if items, _ := mine.body["items"].([]any); mine.code != http.StatusOK || len(items) != 0 {
			t.Errorf("%s: the colleague's own sessions = %d %s, want none", who, mine.code, mine.raw)
		}
	}

	// Community: the colleague who shares the folder and the login reaches nothing, and neither
	// does the administrator: in Community a session is its launcher's, the administrator's
	// included.
	refused("Community colleague", f.colleague, f.actsOnARun())
	unchanged("Community colleague")
	refused("Community administrator", f.admin, []steeringCall{
		{"stop", "POST", "/stop", nil},
		{"handoff", "POST", "/handoff", map[string]any{"provider_profile_ref": f.orgOther}},
		{"git commit", "POST", "/git/commit", map[string]any{"message": "taken over"}},
	})
	unchanged("Community administrator")

	// Business oversight admits administrators, not every colleague: the Editor is still
	// refused as absent.
	f.m.rt.SteerOthers = steerOthersLicensed
	refused("Business colleague", f.colleague, f.actsOnARun())
	unchanged("Business colleague")

	// The launcher still reaches their own session.
	if got := f.do(f.launcher, readsOfARun[0]); got.code != http.StatusOK {
		t.Fatalf("Ana's read of her session = %d %s", got.code, got.raw)
	}
	if got := f.do(f.launcher, steeringCall{"interrupt", "POST", "/interrupt", nil}); !reachedHandler(got, absent) {
		t.Errorf("Ana's interrupt = %d %s, want her session's own answer", got.code, got.raw)
	}

	// An administrator under oversight still acts on it.
	for _, c := range []steeringCall{
		{"interrupt", "POST", "/interrupt", nil},
		{"preview", "POST", "/preview", map[string]any{"port": 3000}},
		{"git commit", "POST", "/git/commit", map[string]any{"message": "by the administrator"}},
	} {
		if got := f.do(f.admin, c); !reachedHandler(got, absent) {
			t.Errorf("administrator under oversight: %s = %d %s, want the route's own answer", c.name, got.code, got.raw)
		}
	}
	if got := f.do(f.admin, steeringCall{"stop", "POST", "/stop", nil}); got.code != http.StatusOK {
		t.Fatalf("administrator under oversight: stop = %d %s, want 200", got.code, got.raw)
	}
	// But a handoff and a move take the conversation into another account (the target
	// profile's home, a new session the caller launches), so they are the launcher's only,
	// oversight included: the administrator gets the 404 of a session they do not reach, and
	// nothing is copied.
	for _, c := range []steeringCall{
		{"handoff", "POST", "/handoff", map[string]any{"provider_profile_ref": f.orgOther}},
		{"move", "POST", "/move", map[string]any{"provider_profile_ref": f.orgOther}},
	} {
		if got := f.do(f.admin, c); got.code != http.StatusNotFound || got.raw != absent.raw {
			t.Errorf("administrator under oversight: %s = %d %s, want the read's 404 %s", c.name, got.code, got.raw, absent.raw)
		}
	}
	if d := f.state(t); d.ProviderProfileRef != f.org {
		t.Errorf("the administrator's move rebound Ana's session to %s", d.ProviderProfileRef)
	}
	if n := countRows(t, f.m, f.tenant, runKind); n != runs {
		t.Errorf("%d sessions after the administrator's handoff, want %d", n, runs)
	}
	if files := attachmentsIn(t, f.homeOther); len(files) != 0 {
		t.Errorf("the administrator's handoff wrote a transcript into the target's home: %v", files)
	}
	noStateIn(t, f.homeOther)

	// Ana hands her own session off: the launcher keeps both.
	handed := f.do(f.launcher, steeringCall{"handoff", "POST", "/handoff", map[string]any{"provider_profile_ref": f.orgOther}})
	if handed.code != http.StatusCreated || handed.body["handoff_of"] != f.runRef {
		t.Fatalf("Ana's handoff of her session = %d %s, want 201", handed.code, handed.raw)
	}
	newRef, _ := handed.body["run_ref"].(string)
	t.Cleanup(func() {
		f.h.doJSON("POST", "/v1/m/sessions/runs/"+newRef+"/stop", f.launcher, nil, f.hdr)
	})
	files := attachmentsIn(t, f.homeOther)
	if len(files) != 1 {
		t.Fatalf("Ana's handoff wrote %v, want one transcript", files)
	}
	body, err := os.ReadFile(filepath.Join(f.homeOther, handoffAttachmentDir, files[0]))
	if err != nil || !strings.Contains(string(body), "The codename is BLUE-HERON.") {
		t.Fatalf("Ana's handoff transcript = %q, %v", body, err)
	}
	// The colleague still sees neither session.
	for _, ref := range []string{f.runRef, newRef} {
		if got := f.h.do("GET", "/v1/m/sessions/runs/"+ref, f.colleague, f.hdr); got.code != http.StatusNotFound {
			t.Errorf("colleague read of %s = %d %s, want 404", ref, got.code, got.raw)
		}
	}
}
