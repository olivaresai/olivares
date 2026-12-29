// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// sessionRouteCensus records the routes the module registers, with their permission and
// whether they name one run.
type sessionRouteCensus map[string]struct {
	perm auth.Permission
	run  bool
}

func (c sessionRouteCensus) Handle(method, pattern string, perm auth.Permission, _ api.ModuleHandler) {
	c[method+" "+pattern] = struct {
		perm auth.Permission
		run  bool
	}{perm, false}
}

func (c sessionRouteCensus) HandleEntity(method, pattern string, perm auth.Permission, ref api.EntityRef, _ api.ModuleHandler) {
	c[method+" "+pattern] = struct {
		perm auth.Permission
		run  bool
	}{perm, ref.Kind == runKind}
}

// sessionReadRoutes are the module's reads of a session and of what it observes: every GET
// that names one run, whatever its permission, and every GET under the run read, output read
// or live read permission.
func sessionReadRoutes(m *Module) []string {
	c := sessionRouteCensus{}
	m.APIRoutes(c)
	var out []string
	for route, r := range c {
		if !strings.HasPrefix(route, "GET ") {
			continue
		}
		if r.run || r.perm == permRunRead || r.perm == permRunOutput || r.perm == permLiveRead {
			out = append(out, strings.TrimPrefix(route, "GET "))
		}
	}
	sort.Strings(out)
	return out
}

// sessionReadExceptions are reads in that census that are not one person's session: what
// they answer is ruled elsewhere.
var sessionReadExceptions = map[string]string{
	"/git-attribution-settings": "the organization's commit attribution setting",
	"/limit-resume-settings":    "the organization's resume-after-limit setting",
	"/tools":                    "the catalog of tools a session can name",
	"/usage":                    "usage totals; the own-runs rule is pinned in runtime_usage_read_test.go",
	"/usage/connections":        "the connections each person used, from the record: their own for anyone, another person's only for an administrator under the edition, as on /usage; pinned in runtime_usage_read_test.go (TestConnectionUsage_PerPersonFromTheRecord)",
	"/usage/secrets":            "the caller's own uses of the secrets the store opened for them, an administrator's included; pinned in runtime_usage_read_test.go (TestSecretUsageListsOnlyTheCallersOwnUses)",
	"/usage/limits":             "each person's spend limits: their own for anyone, another person's only for an administrator; pinned in usage_limits_test.go (TestPersonLimits_OwnForEveryoneOthersForTheAdministratorAndTheirSpendAtBusiness)",
	"/push/key":                 "the server's public Web Push key",
	"/quick-commands":           "the prompts the caller saved for themselves; no session is read; pinned in quick_commands_test.go (TestAPersonKeepsTheirOwnCommands)",
	"/email":                    "the caller's own account address for session mail; no session is read",
	"/conversation-candidates":  "conversations stored in the tool accounts the caller may use; one a session of this server had is offered to that session's launcher only (TestColleagueCannotImportAnotherPersonsConversation)",
	"/cockpit":                  "the caller's own sessions in work only, an administrator's included; the own-sessions rule is pinned in runs_in_work_test.go (TestTheCockpitListsOnlyThePersonsOwnSessionsInWork)",
	// A seeded session here is in a registered folder, where these answer not found to its launcher too.
	"/runs/{ref}/terminals":              "the terminal of a session in a folder of its own, its launcher's alone and not found for anyone else; pinned in run_new_folder_terminal_linux_test.go (TestRunNewFolderSessionOpensItsTerminal)",
	"/runs/{ref}/terminals/{tid}/stream": "the output of that terminal, its opener's alone; pinned in run_new_folder_terminal_linux_test.go (TestRunNewFolderSessionOpensItsTerminal)",
}

// sharingRefusals are the routes shareRoutes registers: in the Community build, every route the
// Business build serves for sharing, each answering the edition refusal without reading a
// session (share_routes_noenterprise.go); in the licensed build none, since the overlay
// registers them. A census of the routes on a session asks each one for that refusal.
func sharingRefusals(m *Module) map[string]bool {
	c := sessionRouteCensus{}
	m.shareRoutes(c)
	out := map[string]bool{}
	for route := range c {
		out[route] = true
	}
	return out
}

// expectSharingRefusal asks route ("METHOD pattern"), its {ref} given ref and its other
// parameters a placeholder, as the holder of token, and wants the edition refusal of sharing,
// with nothing of the session named sessionName in the answer.
func expectSharingRefusal(t *testing.T, h *harness, token string, hdr map[string]string, route, ref, sessionName string) {
	t.Helper()
	method, pattern, _ := strings.Cut(route, " ")
	path := routeParam.ReplaceAllStringFunc(pattern, func(param string) string {
		if param == "{ref}" {
			return ref
		}
		return "x1"
	})
	got := h.doJSON(method, "/v1/m/sessions"+path, token, map[string]any{}, hdr)
	if got.code != http.StatusForbidden || !strings.Contains(got.raw, `"edition_required"`) {
		t.Errorf("%s %s = %d %s, want the edition refusal of sharing", method, path, got.code, got.raw)
	}
	if strings.Contains(got.raw, sessionName) {
		t.Errorf("%s %s answered with the session: %s", method, path, got.raw)
	}
}

// TestEditorCannotReadColleagueRunOutput (B1 step 6): a session's output
// is its launcher's. Every read and stream route of a session the module registers is asked:
// Ana reads her own (the answer is not 404, so the route is reached past the owner rule),
// and Luis, an editor who holds sessions:output:read, gets it as absent, the 404 of a run
// that does not exist, or not at all in a list, a search or a stream. A route the census
// finds that is neither asked here nor named as an exception fails. Under Business oversight
// an administrator reads Ana's session, and Luis still does not.
func TestEditorCannotReadColleagueRunOutput(t *testing.T) {
	requireGit(t)
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	marta := h.adminLogin()
	tenant := h.createOrg(marta, "acme")
	person := func(email string) (id, token string) {
		t.Helper()
		created := h.doJSON("POST", "/v1/users", marta, map[string]any{
			"email": email, "password": email + "-password1", "tenant": tenant.String(), "role": auth.RoleEditor,
		}, nil)
		if created.code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", email, created.code, created.raw)
		}
		login := h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": email + "-password1"}, nil)
		if login.code != http.StatusOK {
			t.Fatalf("%s login = %d %s", email, login.code, login.raw)
		}
		return created.body["id"].(string), login.body["token"].(string)
	}
	anaID, ana := person("ana-s6@test.io")
	luisID, luis := person("luis-s6@test.io")
	// Ana's session works in a Git folder with a committed README, so the routes that read its
	// folder (changes, outputs, Git state, diff) answer her; Luis's own session is the control
	// of the streams.
	folder := t.TempDir()
	gitEnv := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid"}
	if err := os.WriteFile(filepath.Join(folder, "README"), []byte("ana's work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "README"}, {"commit", "-q", "-m", "first"}} {
		if out, err := runGit(t, gitEnv, folder, args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	// An edit since the commit gives the diff of one file something to show her.
	if err := os.WriteFile(filepath.Join(folder, "README"), []byte("ana's work, edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A registered folder: the diff of one file reads only a folder the server knows.
	registered := h.doJSON("POST", "/v1/m/sessions/workspaces", marta, map[string]any{"root_path": folder}, tenantHdr(tenant))
	if registered.code != http.StatusCreated {
		t.Fatalf("register Ana's folder = %d %s", registered.code, registered.raw)
	}
	// A session's own Git folder, for /runs/{ref}/git-trust (which serves only a run's own folder).
	ownFolder := t.TempDir()
	if err := os.WriteFile(filepath.Join(ownFolder, "README"), []byte("ana's own folder\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "README"}, {"commit", "-q", "-m", "first"}} {
		if out, err := runGit(t, gitEnv, ownFolder, args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	seedUsageRuns(t, h, tenant, []model.Record{
		{colRunLauncherUserID: anaID, colRunWorkspacePath: folder, colWorkspaceRef: registered.body["workspace_ref"].(string), colRunName: "ana-quarterly-close"},
		{colRunLauncherUserID: luisID, colRunName: "luis-own"},
		{colRunLauncherUserID: anaID, colRunWorkspacePath: ownFolder, colRunWorkspaceDirOwned: true, colRunName: "ana-own-folder"},
	})
	const anaRun, luisRun, anaOwnRun = "run-usage-0000", "run-usage-0001", "run-usage-0002"
	anaLive := seedLiveRow(t, h.st, tenant, "ana-live-session", anaRun)

	points := map[string]string{
		"/runs/{ref}":                         "/runs/" + anaRun,
		"/runs/{ref}/events":                  "/runs/" + anaRun + "/events",
		"/runs/{ref}/changes":                 "/runs/" + anaRun + "/changes",
		"/runs/{ref}/changes/file":            "/runs/" + anaRun + "/changes/file?path=README",
		"/runs/{ref}/outputs":                 "/runs/" + anaRun + "/outputs",
		"/runs/{ref}/outputs/file":            "/runs/" + anaRun + "/outputs/file?path=README",
		"/runs/{ref}/checkpoints":             "/runs/" + anaRun + "/checkpoints",
		"/runs/{ref}/git":                     "/runs/" + anaRun + "/git",
		"/runs/{ref}/git-trust":               "/runs/" + anaOwnRun + "/git-trust",
		"/runs/{ref}/diff":                    "/runs/" + anaRun + "/diff",
		"/runs/{ref}/diff/file":               "/runs/" + anaRun + "/diff/file?path=README",
		"/runs/{ref}/preview":                 "/runs/" + anaRun + "/preview",
		"/runs/{ref}/handoff":                 "/runs/" + anaRun + "/handoff",
		"/runs/{ref}/activity":                "/runs/" + anaRun + "/activity",
		"/runs/{ref}/activity/agents/{agent}": "/runs/" + anaRun + "/activity/agents/agent-1",
		"/runs/{ref}/messages":                "/runs/" + anaRun + "/messages",
		"/runs/{ref}/queue":                   "/runs/" + anaRun + "/queue",
		"/runs/{ref}/attachments/{id}":        "/runs/" + anaRun + "/attachments/att-1",
		"/runs/{ref}/commands":                "/runs/" + anaRun + "/commands",
		"/live/{ref}":                         "/live/ana-live-session",
		"/live/{ref}/timeline":                "/live/ana-live-session/timeline",
		"/live/by-id/{live_ref}":              "/live/by-id/" + anaLive,
		"/live/by-id/{live_ref}/timeline":     "/live/by-id/" + anaLive + "/timeline",

		"/runs/{ref}/activity/calls/{call}":         "/runs/" + anaRun + "/activity/calls/toolu_log",
		"/runs/{ref}/activity/agents/{agent}/lines": "/runs/" + anaRun + "/activity/agents/a1/lines",
	}
	// Asked below as lists or streams.
	asked := map[string]bool{
		"/runs": true, "/live": true, "/stream": true, "/runs/{ref}/attach": true,
		"/runs/{ref}/activity/agents/{agent}/stream": true,
	}
	for route := range points {
		asked[route] = true
	}
	refusals := sharingRefusals(m)
	var refused []string
	for _, route := range sessionReadRoutes(m) {
		if refusals["GET "+route] {
			refused = append(refused, "GET "+route)
			continue
		}
		if _, exception := sessionReadExceptions[route]; !asked[route] && !exception {
			t.Errorf("GET %s reads a session and is neither asked by this test nor named as an exception", route)
		}
	}

	ts := httptest.NewServer(h.srv.Handler())
	defer ts.Close()
	// status of a GET that may be a stream: a stream that is admitted never ends, so it is
	// asked with a deadline and only its status is read.
	status := func(path, token string) int {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/v1/m/sessions"+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Olivares-Tenant", tenant.String())
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	luisRefused := func(who string) {
		t.Helper()
		// A sharing read the Community build refuses reads no session: Luis gets the refusal.
		for _, route := range refused {
			expectSharingRefusal(t, h, luis, tenantHdr(tenant), route, anaRun, "ana-quarterly-close")
		}
		for route, path := range points {
			if code := h.do("GET", "/v1/m/sessions"+path, luis, tenantHdr(tenant)).code; code != http.StatusNotFound {
				t.Errorf("%s: Luis GET %s (%s) on Ana's session = %d, want 404", who, route, path, code)
			}
		}
		for _, path := range []string{"/runs/" + anaRun + "/attach", "/runs/" + anaRun + "/activity/agents/a1/stream", "/stream?run_ref=" + anaRun} {
			if code := status(path, luis); code != http.StatusNotFound {
				t.Errorf("%s: Luis GET %s = %d, want 404", who, path, code)
			}
		}
		if r := h.do("GET", "/v1/m/sessions/runs", luis, tenantHdr(tenant)); r.code != http.StatusOK || runItemsOf(t, r)[anaRun] != nil {
			t.Errorf("%s: Luis's run list = %d %s, want Ana's session left out", who, r.code, r.raw)
		}
		if r := h.do("GET", "/v1/m/sessions/live", luis, tenantHdr(tenant)); r.code != http.StatusOK || liveItemsOf(r)[anaLive] != nil {
			t.Errorf("%s: Luis's live list = %d %s, want Ana's row left out", who, r.code, r.raw)
		}
		if r := h.do("GET", "/v1/search?q=ana-quarterly", luis, tenantHdr(tenant)); strings.Contains(r.raw, anaRun) {
			t.Errorf("%s: Luis's search = %d %s, want Ana's session left out", who, r.code, r.raw)
		}
		for _, pin := range []string{"/runs/" + anaRun + "/pin", "/live/by-id/" + anaLive + "/pin"} {
			if code := h.do("POST", "/v1/m/sessions"+pin, luis, tenantHdr(tenant)).code; code != http.StatusNotFound {
				t.Errorf("%s: Luis POST %s = %d, want 404", who, pin, code)
			}
		}
		// The tenant's stream carries Ana's row to her and to nobody else: published first,
		// it would be the first frame Luis hears; his own run's frame is.
		reader := streamConnected(t, (&streamConfinementFixture{harness: h, server: ts}).get(t, "stream", luis, tenant))
		h.m.broker.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: anaLive, RunRef: anaRun, CurrentResource: "s6-ana"}})
		h.m.broker.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: "luis-row", RunRef: luisRun, CurrentResource: "s6-luis"}})
		if dto := streamSession(t, reader); dto.CurrentResource != "s6-luis" {
			t.Errorf("%s: Luis's tenant stream carried %q first, want his own row (s6-luis)", who, dto.CurrentResource)
		}
	}

	// Ana reads her own: every route is reached past the owner rule. A 409 or 503 is a route
	// that answered her (a seeded row has no provider home, this harness no Git confinement).
	for route, path := range points {
		if code := h.do("GET", "/v1/m/sessions"+path, ana, tenantHdr(tenant)).code; code == http.StatusNotFound {
			t.Errorf("Ana GET %s (%s) on her own session = 404: the route does not reach her session", route, path)
		}
	}
	for _, path := range []string{"/runs/" + anaRun + "/attach", "/runs/" + anaRun + "/activity/agents/a1/stream", "/stream?run_ref=" + anaRun} {
		if code := status(path, ana); code == http.StatusNotFound {
			t.Errorf("Ana GET %s = 404", path)
		}
	}
	if r := h.do("GET", "/v1/m/sessions/runs", ana, tenantHdr(tenant)); runItemsOf(t, r)[anaRun] == nil {
		t.Errorf("Ana's run list = %d %s, want her session", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/m/sessions/live", ana, tenantHdr(tenant)); liveItemsOf(r)[anaLive] == nil {
		t.Errorf("Ana's live list = %d %s, want her row", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/search?q=ana-quarterly", ana, tenantHdr(tenant)); !strings.Contains(r.raw, anaRun) {
		t.Errorf("Ana's search = %d %s, want her session", r.code, r.raw)
	}
	reader := streamConnected(t, (&streamConfinementFixture{harness: h, server: ts}).get(t, "stream", ana, tenant))
	h.m.broker.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: anaLive, RunRef: anaRun, CurrentResource: "s6-ana-own"}})
	if dto := streamSession(t, reader); dto.CurrentResource != "s6-ana-own" {
		t.Errorf("Ana's tenant stream carried %q, want her own row", dto.CurrentResource)
	}

	luisRefused("Community")

	m.rt.SteerOthers = steerOthersLicensed
	if r := h.do("GET", "/v1/m/sessions/runs/"+anaRun, marta, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Errorf("an administrator under Business oversight GET Ana's session = %d %s, want 200", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/m/sessions/runs/"+anaRun+"/events", marta, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Errorf("an administrator under Business oversight GET Ana's events = %d %s, want 404 (content withheld)", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/m/sessions/runs/"+anaRun+"/commands", marta, tenantHdr(tenant)); r.code == http.StatusNotFound {
		t.Errorf("an administrator under Business oversight GET Ana's commands = 404, want it read")
	}
	luisRefused("Business oversight")
}
