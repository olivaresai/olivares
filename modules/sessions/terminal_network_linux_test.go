// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"crypto/sha256"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// sessionLauncher is the person who started the sessions the tests seed.
var sessionLauncher = model.NewID()

// seedSessionIn seeds runRef as a launch leaves the row of a session started in the
// registered folder folderRef by launcher: the run names its folder by the folder's ref
// (colWorkspaceRef), and its lineage (colRunAuthzWorkspaceID) is the CORE workspace its
// session identity resolves to (resolveRunAuthzWorkspace: the tenant's default here), never
// the folder's own record id. Those are two id spaces (dev).
func seedSessionIn(t *testing.T, st store.Store, tenant model.TenantID, runRef, folderRef string, launcher model.ID) {
	t.Helper()
	ctx := context.Background()
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		core, err := sc.DefaultWorkspace(ctx)
		if err != nil {
			return err
		}
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{colRunRef: runRef, colState: stateRunning,
			colTransport: string(TransportStreamJSON), colPermissionMode: "default",
			colIsolation: string(IsolationNative), colLastEventSeq: int64(0),
			colWorkspaceRef: folderRef, colRunAuthzWorkspaceID: core.ID.String(),
			colRunLauncherUserID: launcher.String()})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// liveSessionIn registers runRef as a running session of the folder, started by launcher,
// whose agent was launched under network (nil: the host's network), as a launch leaves it
// (companionSpec).
func liveSessionIn(t *testing.T, m *Module, st store.Store, tenant model.TenantID, folder workspaceDTO, runRef string, launcher model.ID, network *egress.Policy) {
	t.Helper()
	seedSessionIn(t, st, tenant, runRef, folder.WorkspaceRef, launcher)
	m.rt.putLive(&liveRun{tenant: tenant, runRef: runRef, transport: TransportStreamJSON, ring: newOutputRing(8, 1024),
		companion: companionSpec(LaunchSpec{NetworkPolicy: network})})
	t.Cleanup(func() { m.rt.dropLive(tenant, runRef) })
}

// A terminal opened from a session has the network of that session's agent, never more:
// the agent's own policy, without what only the agent's proxy holds.
func TestTerminalNetworkIsTheSessionAgents(t *testing.T) {
	m, tenant, st, folder := terminalHarness(t)
	ctx := context.Background()
	ws, err := m.resolveLaunchWorkspace(ctx, tenant, folder.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ws.close)
	agent := &egress.Policy{
		Providers: []string{"https://api.example.test/"}, PublicProviders: []string{"https://registry.example.test/"},
		Granted: []string{"https://granted.example.test:443"}, CredentialSHA256: sha256.Sum256([]byte("token")),
		ProviderKey: []byte("held-key"), Secrets: []egress.SecretDoor{{}},
		OnRefusal: func(egress.Refusal) error { return nil },
	}
	liveSessionIn(t, m, st, tenant, folder, "run-bound", sessionLauncher, agent)
	liveSessionIn(t, m, st, tenant, folder, "run-unconfined", sessionLauncher, nil)
	seedSessionIn(t, st, tenant, "run-stopped", folder.WorkspaceRef, sessionLauncher)
	// A session of another folder has the same core workspace (the tenant's default): only
	// the folder it was started in tells it apart.
	other := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	liveSessionIn(t, m, st, tenant, other, "run-elsewhere", sessionLauncher, &egress.Policy{Providers: []string{"https://api.example.test/"}})
	// A session of another organization, even one that names this folder's ref, is not found here.
	var otherOrg model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		org, err := sys.CreateOrg(ctx, model.Org{Name: "other", Slug: "other", Status: model.StatusActive})
		otherOrg = org.TenantID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	seedSessionIn(t, st, otherOrg, "run-other-org", folder.WorkspaceRef, sessionLauncher)

	got, err := m.terminalNetwork(ctx, tenant, ws, "run-bound", sessionLauncher)
	if err != nil || got == nil {
		t.Fatalf("a terminal of a record-bound session: %v, %v; want the agent's policy", got, err)
	}
	if !slices.Equal(got.Providers, agent.Providers) || !slices.Equal(got.PublicProviders, agent.PublicProviders) ||
		!slices.Equal(got.Granted, agent.Granted) || got.CredentialSHA256 != agent.CredentialSHA256 || got.Offline {
		t.Fatalf("the terminal's network %+v is not the agent's %+v", got, agent)
	}
	if got.ProviderKey != nil || got.Secrets != nil || got.OnRefusal != nil {
		t.Fatalf("the terminal's network holds what only the agent's proxy may: %+v", got)
	}
	if name := terminalNetworkName(got); name != "organization" {
		t.Fatalf("record-bound session: the ledger records the network as %q, want organization", name)
	}

	// No session, or a native session with no policy, gives the shell a policy held to
	// no host (the organization's network from a namespace of its own), never the host's network.
	for _, unconfined := range []string{"", "run-unconfined"} {
		got, err := m.terminalNetwork(ctx, tenant, ws, unconfined, sessionLauncher)
		if err != nil || got == nil || !got.Open || got.Offline || len(got.Providers)+len(got.PublicProviders)+len(got.Tunnels)+len(got.Controls) != 0 {
			t.Fatalf("session %q: %+v, %v; want a policy held to no host, never the host's network", unconfined, got, err)
		}
		if name := terminalNetworkName(got); name != "organization" {
			t.Fatalf("session %q: the ledger records the network as %q, want organization", unconfined, name)
		}
	}
	if got, err := m.terminalNetwork(ctx, tenant, ws, "run-stopped", sessionLauncher); err != nil || got == nil || !got.Offline {
		t.Fatalf("a terminal of a session that is not running: %+v, %v; want no network", got, err)
	} else if name := terminalNetworkName(got); name != "none" {
		t.Fatalf("stopped session: the ledger records the network as %q, want none", name)
	}
	for _, foreign := range []string{"run-elsewhere", "run-other-org", "run-missing"} {
		var re *runErr
		if _, err := m.terminalNetwork(ctx, tenant, ws, foreign, sessionLauncher); !errors.As(err, &re) || re.status != http.StatusNotFound {
			t.Fatalf("session %q of no session of this folder: %v; want not found", foreign, err)
		}
	}
	// The session is its launcher's: another person, or no person, opens no terminal from it.
	for _, opener := range []model.ID{model.NewID(), ""} {
		var re *runErr
		if _, err := m.terminalNetwork(ctx, tenant, ws, "run-bound", opener); !errors.As(err, &re) || re.status != http.StatusNotFound {
			t.Fatalf("a terminal opened by %q from another person's session: %v; want not found", opener, err)
		}
	}
}

// A container session whose tool has no egress policy (a tool signed in with its own login)
// runs on the container's own network, which the container runner decides on its own copy of
// the launch (containerRunner.Launch: engineLoopbackPolicy, or the runtime's default
// network), never on the host's loopback. The live session keeps no policy for it, so a shell
// on the host cannot be put under that network: the terminal is refused, never given the
// host's network. A native session with no policy (none is launched so) gives the
// shell the folder's own network, held to no host, never the host's.
func TestTerminalOfAContainerSessionWithoutAPolicyIsRefused(t *testing.T) {
	m, tenant, st, folder := terminalHarness(t)
	ctx := context.Background()
	ws, err := m.resolveLaunchWorkspace(ctx, tenant, folder.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ws.close)
	for _, isolation := range []Isolation{IsolationContainer, IsolationSandbox} {
		runRef := "run-" + string(isolation)
		seedSessionIn(t, st, tenant, runRef, folder.WorkspaceRef, sessionLauncher)
		m.rt.putLive(&liveRun{tenant: tenant, runRef: runRef, transport: TransportStreamJSON, ring: newOutputRing(8, 1024),
			companion: companionSpec(LaunchSpec{Isolation: isolation})})
		t.Cleanup(func() { m.rt.dropLive(tenant, runRef) })

		var re *runErr
		if got, err := m.terminalNetwork(ctx, tenant, ws, runRef, sessionLauncher); !errors.As(err, &re) || re.status != http.StatusBadGateway {
			t.Fatalf("a terminal of a %s session with no policy: %+v, %v; want 502, never the host's network", isolation, got, err)
		}
		term, err := m.startSessionTerminal(ctx, tenant, folder.WorkspaceRef, runRef, sessionLauncher, terminalWho1, 24, 80)
		if err == nil {
			term.close("test")
			t.Fatalf("a terminal of a %s session with no policy started on the host's network", isolation)
		}
	}
	if n := len(m.terminals.byID); n != 0 {
		t.Fatalf("a refused start left %d shells", n)
	}
	liveSessionIn(t, m, st, tenant, folder, "run-native", sessionLauncher, nil)
	if got, err := m.terminalNetwork(ctx, tenant, ws, "run-native", sessionLauncher); err != nil || got == nil || !got.Open {
		t.Fatalf("a native session with no policy: %+v, %v; want a policy held to no host, never the host's network", got, err)
	}
}

// The shell of a terminal opened from a session runs in that session's network boundary: it
// does not reach a host the agent may not. A terminal of the folder alone does not reach it
// either: an address on the host's own loopback is not the organization's network.
func TestTerminalOfABoundSessionDoesNotReachOtherHosts(t *testing.T) {
	if s := confine.Probe(); s.Mode != confine.ModeLandlock {
		t.Fatal("this security reproducer requires Landlock: " + s.Reason)
	}
	a := newTerminalAPI(t)
	var forbiddenRequests atomic.Int32
	allowed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer allowed.Close()
	_, port, err := net.SplitHostPort(allowed.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.2", port))
	if err != nil {
		t.Fatal(err)
	}
	forbidden := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		forbiddenRequests.Add(1)
	}))
	_ = forbidden.Listener.Close()
	forbidden.Listener = listener
	forbidden.Start()
	defer forbidden.Close()
	folder := workspaceDTO{WorkspaceRef: a.ref, ResourceID: a.folderID(t)}
	liveSessionIn(t, a.h.m, a.h.st, a.tenant, folder, "run-bound", a.person(t, a.admin), &egress.Policy{Providers: []string{allowed.URL}})

	// bash's /dev/tcp is a direct connection, as any tool in the shell would make. The
	// answer is spelled apart so the echoed command line never matches it.
	probe := "(exec 3<>/dev/tcp/127.0.0.2/" + port + " && printf 'GET / HTTP/1.0\\r\\n\\r\\n' >&3 && cat <&3 >/dev/null) 2>/dev/null && echo reach=y\"\"es || echo reach=n\"\"o\r"
	try := func(body map[string]any, want string) {
		t.Helper()
		started := a.h.doJSON(http.MethodPost, a.path(""), a.admin, body, tenantHdr(a.tenant))
		if started.code != http.StatusCreated {
			t.Fatalf("start %v = %d %s", body, started.code, started.raw)
		}
		id, _ := started.body["terminal"].(string)
		out, cancel := a.stream(t, a.admin, id, 0)
		defer cancel()
		if in := a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin, map[string]any{"data": probe}, tenantHdr(a.tenant)); in.code != http.StatusOK {
			t.Fatalf("input = %d %s", in.code, in.raw)
		}
		collect(t, out, want)
	}

	try(map[string]any{"rows": 24, "cols": 80, "session": "run-bound"}, "reach=no")
	if n := forbiddenRequests.Load(); n != 0 {
		t.Fatalf("the terminal of a session bound to %s reached %s (%d requests)", allowed.URL, forbidden.URL, n)
	}
	// The terminal of the folder alone no longer has the host's network.
	try(map[string]any{"rows": 24, "cols": 80}, "reach=no")
	if n := forbiddenRequests.Load(); n != 0 {
		t.Fatalf("the folder's own terminal reached %s on the host's loopback (%d requests)", forbidden.URL, n)
	}
}

// folderID is the registered folder's id, the one a session in it is authorized by.
func (a *terminalAPI) folderID(t *testing.T) model.ID {
	t.Helper()
	got := a.h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+a.ref, a.admin, tenantHdr(a.tenant))
	id, _ := got.body["resource_id"].(string)
	if got.code != http.StatusOK || id == "" {
		t.Fatalf("folder = %d %s", got.code, got.raw)
	}
	return model.ID(id)
}

// person is the account behind token: the person a session it starts is launched by.
func (a *terminalAPI) person(t *testing.T, token string) model.ID {
	t.Helper()
	p, err := auth.NewAuthenticator(a.h.st, nil).Authenticate(context.Background(), token)
	if err != nil || p.UserID.IsZero() {
		t.Fatalf("the person of a token: %v", err)
	}
	return p.UserID
}

// newSessionTerminalAPI is newTerminalAPI whose sessions start through the engine's own
// start path, with a stand-in for the agent's process.
func newSessionTerminalAPI(t *testing.T) *terminalAPI {
	t.Helper()
	return newTerminalAPI(t, WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
}

// registerFolder registers another folder in tenant, as the console does, and returns its ref.
func (a *terminalAPI) registerFolder(t *testing.T, tenant model.TenantID) string {
	t.Helper()
	r := a.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", a.admin, map[string]any{"root_path": t.TempDir()}, tenantHdr(tenant))
	ref, _ := r.body["workspace_ref"].(string)
	if r.code != http.StatusCreated || ref == "" {
		t.Fatalf("register folder = %d %s", r.code, r.raw)
	}
	return ref
}

// launch starts a session in the registered folder folderRef of tenant as token's person,
// with the console's own request, and returns its run_ref.
func (a *terminalAPI) launch(t *testing.T, token string, tenant model.TenantID, folderRef string) string {
	t.Helper()
	r := a.h.doJSON(http.MethodPost, "/v1/m/sessions/runs", token, map[string]any{
		"provider_profile_ref": ensureRuntimeTestProfileRef(t, a.h.m, tenant), "workspace_ref": folderRef,
		"transport": "stream-json", "permission_mode": "default", "isolation": "native",
	}, tenantHdr(tenant))
	ref, _ := r.body["run_ref"].(string)
	if r.code != http.StatusCreated || ref == "" {
		t.Fatalf("start a session in %s = %d %s", folderRef, r.code, r.raw)
	}
	t.Cleanup(func() { a.h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/stop", token, nil, tenantHdr(tenant)) })
	return ref
}

// openFrom asks for a terminal of the folder opened from session ("" for none), as token's person.
func (a *terminalAPI) openFrom(token, session string) resp {
	body := map[string]any{"rows": 24, "cols": 80}
	if session != "" {
		body["session"] = session
	}
	return a.h.doJSON(http.MethodPost, a.path(""), token, body, tenantHdr(a.tenant))
}

// dev: on a fresh server a terminal opened from a session in a registered folder
// answered 404 and never started, because the run's CORE workspace (its lineage) was compared
// with the folder's own record id. The session is started and the terminal opened with the
// console's own requests, and the shell answers.
func TestTerminalAPIOpensFromASessionStartedInTheFolder(t *testing.T) {
	if s := confine.Probe(); s.Mode != confine.ModeLandlock {
		t.Fatal("a terminal of a session is put under the session's network boundary, which requires Landlock: " + s.Reason)
	}
	a := newSessionTerminalAPI(t)
	runRef := a.launch(t, a.admin, a.tenant, a.ref)
	rec, err := a.h.m.loadRun(context.Background(), a.tenant, runRef)
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.String(colWorkspaceRef); got != a.ref {
		t.Fatalf("the session names the folder %q, want %q", got, a.ref)
	}
	t.Logf("the session's core workspace %q; the folder's record %q", rec.String(colRunAuthzWorkspaceID), a.folderID(t))

	started := a.openFrom(a.admin, runRef)
	if started.code != http.StatusCreated {
		t.Fatalf("a terminal opened from the session %s of its own folder = %d %s, want 201", runRef, started.code, started.raw)
	}
	id, _ := started.body["terminal"].(string)
	if term := a.h.m.terminals.get(id); term == nil || term.session != runRef {
		t.Fatalf("the terminal %q is not the session's: %+v", id, term)
	}
	out, cancel := a.stream(t, a.admin, id, 0)
	defer cancel()
	if in := a.h.doJSON(http.MethodPost, a.path("/"+id+"/input"), a.admin, map[string]any{"data": "echo ans-$((6*7))\r"}, tenantHdr(a.tenant)); in.code != http.StatusOK {
		t.Fatalf("input = %d %s", in.code, in.raw)
	}
	collect(t, out, "ans-42")
	// The console lists the session's terminals by the session.
	listed := a.h.do(http.MethodGet, a.path("?session="+runRef), a.admin, tenantHdr(a.tenant))
	if items, _ := listed.body["items"].([]any); listed.code != http.StatusOK || len(items) != 1 {
		t.Fatalf("the session's terminals = %d %s, want the one opened", listed.code, listed.raw)
	}
}

// A terminal is opened only from the caller's own session of this folder. A session of
// another folder (the same core workspace), another person's session in this folder, a
// session of another organization and a session that does not exist all get the same 404,
// and no shell starts.
func TestTerminalAPIRefusesASessionThatIsNotTheCallersInThisFolder(t *testing.T) {
	a := newSessionTerminalAPI(t)
	editor := a.h.userToken(a.admin, a.tenant, "e@terminals.test", auth.RoleEditor)
	mine := a.launch(t, a.admin, a.tenant, a.ref)
	elsewhere := a.launch(t, a.admin, a.tenant, a.registerFolder(t, a.tenant))
	otherOrg := a.h.createOrg(a.admin, "terminals-other")
	foreign := a.launch(t, a.admin, otherOrg, a.registerFolder(t, otherOrg))

	for _, c := range []struct{ what, token, session string }{
		{"a session of another folder", a.admin, elsewhere},
		{"a session of another organization", a.admin, foreign},
		{"a session that does not exist", a.admin, "run-missing"},
		{"another person's session in this folder", editor, mine},
	} {
		if r := a.openFrom(c.token, c.session); r.code != http.StatusNotFound {
			t.Errorf("a terminal opened from %s = %d %s, want 404", c.what, r.code, r.raw)
		}
	}
	if n := len(a.h.m.terminals.byID); n != 0 {
		t.Fatalf("a refused start left %d shells", n)
	}
	// The refused person holds the folder's rights: a terminal of the folder alone opens.
	if r := a.openFrom(editor, ""); r.code != http.StatusCreated {
		t.Fatalf("the editor's terminal of the folder = %d %s, want 201", r.code, r.raw)
	}
}
