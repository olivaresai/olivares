// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	gpmod "github.com/olivaresai/olivares/modules/gitpublish"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// e2eShipHost is an in-memory Git host for wiring sessions and gitpublish end-to-end over
// the real HTTP POST /v1/m/gitpublish/targets/{id}/ships route.
type e2eShipHost struct {
	mu      sync.Mutex
	refs    map[string]string
	trees   map[string]string
	changes []gp.Change
	nextNum int
}

func (h *e2eShipHost) Mint(context.Context, gp.Effect) (gp.Token, error) {
	return gp.NewToken(gp.NewSecret("e2e-token")), nil
}
func (h *e2eShipHost) Release(context.Context, gp.Token) error { return nil }
func (h *e2eShipHost) Ref(_ context.Context, _ gp.Token, branch string) (gp.RefObservation, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	sha, ok := h.refs[branch]
	if !ok {
		return gp.RefObservation{State: gp.RefNotFoundOrHidden}, nil
	}
	return gp.RefObservation{State: gp.RefPresent, SHA: sha}, nil
}
func (h *e2eShipHost) Branch(_ context.Context, _ gp.Token, branch string) (gp.BranchInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, exists := h.refs[branch]
	return gp.BranchInfo{Default: "main", Exists: exists}, nil
}
func (h *e2eShipHost) CommitTree(_ context.Context, _ gp.Token, sha string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.trees[sha], nil
}
func (h *e2eShipHost) OpenChanges(_ context.Context, _ gp.Token, head, base string) ([]gp.Change, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []gp.Change
	for _, c := range h.changes {
		if c.Open && c.HeadRef == head && c.BaseRef == base {
			out = append(out, c)
		}
	}
	return out, nil
}
func (h *e2eShipHost) GetChange(_ context.Context, _ gp.Token, number int) (gp.Change, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.changes {
		if c.Number == number {
			return c, nil
		}
	}
	return gp.Change{}, gp.ErrLookupIncomplete
}
func (h *e2eShipHost) CreateChange(_ context.Context, _ gp.Token, spec gp.ChangeSpec) (gp.Change, gp.Result) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextNum++
	ch := gp.Change{Number: h.nextNum, HeadRef: spec.Head, BaseRef: spec.Base, HeadSHA: h.refs[spec.Head], Open: true}
	h.changes = append(h.changes, ch)
	return ch, gp.Result{Class: gp.Applied}
}
func (h *e2eShipHost) MergeChange(context.Context, gp.Token, int, string, string) (gp.MergeOutcome, gp.Result) {
	return gp.MergeOutcome{}, gp.Result{Class: gp.Rejected}
}
func (h *e2eShipHost) PushTarget(gp.Token) (string, string, gp.Secret) {
	return "https://git.example.test/acme/shared.git", "https", gp.NewSecret("")
}

type e2eShipCustody struct {
	host *e2eShipHost
	repo string
}

func (c *e2eShipCustody) CredentialBinding(context.Context, model.TenantID, model.ID, string) (gpmod.CredentialBinding, error) {
	return gpmod.CredentialBinding{ID: "cb-1", Version: 1, Host: "github", AllowedOwners: []string{"acme"}}, nil
}
func (c *e2eShipCustody) RepositoryBinding(context.Context, model.TenantID, model.ID, string) (gpmod.RepositoryBinding, error) {
	return gpmod.RepositoryBinding{ID: "rb-1", Version: 1, RepoID: "repo-1", Owner: "acme", Name: "shared", LocalPath: c.repo}, nil
}
func (c *e2eShipCustody) OpenHost(context.Context, model.TenantID, gpmod.CredentialBinding, gpmod.RepositoryBinding) (gp.Host, error) {
	return c.host, nil
}
func (c *e2eShipCustody) RepositoryWebBase(context.Context, model.TenantID, model.ID, string) (string, error) {
	return "https://git.example.test", nil
}

type e2eShipGit struct {
	t    *testing.T
	host *e2eShipHost
}

func (g *e2eShipGit) Fetch(_ context.Context, repo, source, commit string) error {
	worktreeGitOut(g.t, repo, "fetch", "--quiet", source, commit)
	return nil
}
func (g *e2eShipGit) CommitTree(_ context.Context, repo, commit string) (string, error) {
	return worktreeGitOut(g.t, repo, "rev-parse", commit+"^{tree}"), nil
}
func (g *e2eShipGit) PathsChanged(_ context.Context, repo, from, to string, paths []string) (bool, error) {
	changed, err := g.ChangedPaths(context.Background(), repo, from, to, false)
	if err != nil {
		return false, err
	}
	for _, p := range changed {
		for _, want := range paths {
			if strings.HasPrefix(p, want) {
				return true, nil
			}
		}
	}
	return false, nil
}
func (g *e2eShipGit) ChangedPaths(_ context.Context, repo, from, to string, _ bool) ([]string, error) {
	var out string
	switch from {
	case "":
		out = worktreeGitOut(g.t, repo, "diff-tree", "--no-commit-id", "--name-only", "-r", "--root", to)
	case to:
		return nil, nil
	default:
		out = worktreeGitOut(g.t, repo, "diff", "--name-only", from+".."+to)
	}
	if strings.TrimSpace(out) == "" {
		return nil, nil
	}
	return strings.Split(strings.TrimSpace(out), "\n"), nil
}
func (g *e2eShipGit) ReplayedPaths(context.Context, string, string, string) ([]string, error) {
	return nil, errors.New("a ship rebases nothing")
}
func (g *e2eShipGit) Push(_ context.Context, r gp.PushRequest) (gp.Result, error) {
	branch := strings.TrimPrefix(r.Ref, "refs/heads/")
	tree := worktreeGitOut(g.t, r.RepoPath, "rev-parse", r.Commit+"^{tree}")
	g.host.mu.Lock()
	g.host.refs[branch] = r.Commit
	g.host.trees[r.Commit] = tree
	g.host.mu.Unlock()
	return gp.Result{Class: gp.Applied}, nil
}

func (g *e2eShipGit) RemoteHeads(context.Context, gp.RemoteRef) ([]string, error) {
	g.host.mu.Lock()
	defer g.host.mu.Unlock()
	heads := []string{}
	for _, sha := range g.host.refs {
		heads = append(heads, sha)
	}
	return heads, nil
}

type e2eShipGate struct{}

func (e2eShipGate) Authorize(context.Context, model.TenantID, gpmod.GateRequest) (gpmod.GateDecision, error) {
	return gpmod.GateDecision{State: gpmod.GateGranted}, nil
}

func runShipEndToEndTwoPeople(t *testing.T, cfg store.Config) {
	t.Helper()
	confine.RequireLandlock(t, 0)
	checkpointEveryTurn(t) // the test writes as soon as the message is taken
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("SKIPPED, not passed: git is not installed")
	}
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(parent, "data")
	home := filepath.Join(data, "workspaces")
	folder := filepath.Join(home, "shared")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	worktreeGitOut(t, folder, "init", "-q", "-b", "main")
	fixtureWrite(t, folder, "README", "the shared folder\n")
	worktreeGitOut(t, folder, "add", ".")
	worktreeGitOut(t, folder, "commit", "-q", "-m", "base")
	baseCommit := worktreeGitOut(t, folder, "rev-parse", "HEAD")
	baseTree := worktreeGitOut(t, folder, "rev-parse", "HEAD^{tree}")
	worktreeGitOut(t, folder, "checkout", "-q", "-b", "olivares/ana-work")

	managed := filepath.Join(parent, "managed.git")
	worktreeGitOut(t, parent, "init", "--bare", "-q", managed)
	worktreeGitOut(t, managed, "fetch", "--quiet", folder, "refs/heads/main:refs/heads/main")

	fr := &fakeRunner{}
	m := New(WithFolderHome(home), WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr),
		WithCredentialSource(staticCred()), WithCheckpointRoot(filepath.Join(data, "session-checkpoints")),
		WithConfinement([]string{data}, false))
	host := &e2eShipHost{refs: map[string]string{"main": baseCommit}, trees: map[string]string{baseCommit: baseTree}}
	gpm := gpmod.New(gpmod.Options{
		ScanSecrets: func(context.Context, string, string, []string) ([]gpmod.FoundSecret, error) { return nil, nil },
		Custody:     &e2eShipCustody{host: host, repo: managed},
		Git:         &e2eShipGit{t: t, host: host},
	})

	ctx := context.Background()
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	st, err := engine.Open(ctx, cfg, func(reg store.ExtensionRegistry) error {
		if err := m.RegisterSchema(reg); err != nil {
			return err
		}
		return gpm.RegisterSchema(reg)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.System(ctx, func(sys store.SystemScope) error { _, e := sys.EnsureSystemTenant(ctx); return e }); err != nil {
		t.Fatal(err)
	}
	md := api.NewModuleData(st)
	m.UseData(md)
	gpm.UseData(md)
	bindStoreStanding(m, st)
	stopModuleAtCleanup(t, m)

	_, priv, _ := ed25519.GenerateKey(nil)
	signer, _ := audit.NewSigner(priv)
	tok := secure.NewSetupToken(filepath.Join(t.TempDir(), "setup.token"))
	plaintext, _, err := tok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	authorizer := auth.NewAuthorizer(nil)
	authenticator := auth.NewAuthenticator(st, nil)
	WithWorkAuthorizer(authorizer)(m)
	personNames := map[model.ID]PersonName{}
	var personNamesMu sync.Mutex
	m.UseOwnerNames(func(_ context.Context, _ model.TenantID, users []model.ID) (map[model.ID]PersonName, error) {
		personNamesMu.Lock()
		defer personNamesMu.Unlock()
		out := map[model.ID]PersonName{}
		for _, id := range users {
			if pn, ok := personNames[id]; ok {
				out[id] = pn
			}
		}
		return out, nil
	})
	gpm.UseAuthority(authenticator, authorizer)
	gpm.UseSessions(m)
	gpm.UseSessionWork(m)
	gpm.UseShipGate(e2eShipGate{})

	opts := api.Options{
		Store: st, Authenticator: authenticator, Authorizer: authorizer, PrincipalEvidenceProducer: authenticator,
		Signer: signer, SetupToken: tok, Version: "test", Modules: []api.Module{m, gpm},
	}
	m.ActiveUserCount = authenticator.ActiveUserCount
	m.UsePeopleWhoLeft(authenticator.PeopleWhoLeft)
	m.UseActorRoles(storeActorRoles(st))
	srv, err := api.New(opts)
	if err != nil {
		t.Fatal(err)
	}

	h := &harness{t: t, m: m, srv: srv, st: st, setupTok: plaintext}
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "ship-e2e")
	hdr := tenantHdr(tenant)
	person := func(token, name, email string) shipPerson {
		p, err := authenticator.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		personNamesMu.Lock()
		personNames[p.UserID] = PersonName{DisplayName: name, Email: email}
		personNamesMu.Unlock()
		return shipPerson{token: token, user: auth.Principal{Kind: auth.KindUser, UserID: p.UserID, DisplayName: name, Email: email}}
	}
	ana := person(h.userToken(admin, tenant, "ana@ship.test", auth.RoleAdmin), "Ana Lima", "ana@ship.test")
	bea := person(h.userToken(admin, tenant, "bea@ship.test", auth.RoleAdmin), "Bea Ortiz", "bea@ship.test")
	wr := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", ana.token, map[string]any{"root_path": folder, "name": "shared"}, hdr)
	wsRef, _ := wr.body["workspace_ref"].(string)
	if wr.code != http.StatusCreated || wsRef == "" {
		t.Fatalf("register workspace = %d %s", wr.code, wr.raw)
	}

	// Create publication target for the shared folder's authz workspace.
	f := &shipFolder{t: t, h: h, m: m, fr: fr, tenant: tenant, hdr: hdr, folder: folder, wsRef: wsRef, ana: ana, bea: bea}
	beaRun := f.session(bea, "bea")
	anaRun := f.session(ana, "ana")

	tgResp := h.doJSON(http.MethodPost, "/v1/m/gitpublish/targets", ana.token, map[string]any{
		"workspace_id":          anaRun.workspace.String(),
		"credential_binding_id": "cb-1",
		"repository_binding_id": "rb-1",
		"push_prefix":           "olivares/",
		"merge_bases":           []string{"main"},
	}, hdr)
	targetID, _ := tgResp.body["id"].(string)
	if tgResp.code != http.StatusCreated || targetID == "" {
		t.Fatalf("create target = %d %s", tgResp.code, tgResp.raw)
	}

	// Bea writes b.txt. While the branch is still at main and Ana has written nothing yet,
	// Ana's ship returns 409 nothing_of_this_session carrying left_out (N11).
	beaRun.turn("write b.txt", func() { f.write("b.txt", "Bea's work\n") })
	ship0 := h.doJSON(http.MethodPost, "/v1/m/gitpublish/targets/"+targetID+"/ships", ana.token, map[string]any{
		"operation_id": "e2e-ship-0",
		"session_run":  anaRun.ref,
		"message":      "Nothing yet",
		"title":        "Nothing yet",
		"base":         "main",
	}, hdr)
	if ship0.code != http.StatusConflict || ship0.body["reason"] != "nothing_of_this_session" {
		t.Fatalf("ship with only Bea's file = %d %s, want 409 nothing_of_this_session", ship0.code, ship0.raw)
	}
	left0, _ := ship0.body["left_out"].([]any)
	if len(left0) != 1 || left0[0].(map[string]any)["path"] != "b.txt" {
		t.Fatalf("409 left_out = %v, want [b.txt]", left0)
	}

	// Now Ana writes a.txt and ships through POST /v1/m/gitpublish/targets/{id}/ships.
	anaRun.turn("write a.txt", func() { f.write("a.txt", "Ana's work\n") })

	shipResp := h.doJSON(http.MethodPost, "/v1/m/gitpublish/targets/"+targetID+"/ships", ana.token, map[string]any{
		"operation_id": "e2e-ship-1",
		"session_run":  anaRun.ref,
		"message":      "Ana's E2E change",
		"title":        "Ana's E2E change",
		"base":         "main",
	}, hdr)
	if shipResp.code != http.StatusOK || shipResp.body["state"] != "shipped" || shipResp.body["committed"] != true {
		t.Fatalf("POST ships = %d %s", shipResp.code, shipResp.raw)
	}
	if got := f.committed(); !slices.Equal(got, []string{"a.txt"}) {
		t.Fatalf("E2E commit holds %v, want only a.txt", got)
	}
	if got := f.uncommitted(); !slices.Equal(got, []string{"b.txt"}) {
		t.Fatalf("E2E uncommitted = %v, want b.txt", got)
	}
	if strings.Contains(shipResp.raw, "Bea Ortiz") {
		t.Fatalf("E2E ship response leaked Bea's name: %s", shipResp.raw)
	}
	if host.refs["olivares/ana-work"] != shipResp.body["commit"] {
		t.Fatalf("host ref = %q, want %v", host.refs["olivares/ana-work"], shipResp.body["commit"])
	}
}

func TestShipEndToEndTwoPeopleSQLite(t *testing.T) {
	runShipEndToEndTwoPeople(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
}

func TestShipEndToEndTwoPeoplePostgres(t *testing.T) {
	if !enginetest.PostgresAvailable(t) {
		t.Skip("SKIPPED, not passed: PostgreSQL not configured")
	}
	pg := enginetest.IsolatedPostgres(t)
	runShipEndToEndTwoPeople(t, store.Config{Engine: store.EnginePostgres, DSN: pg.App, Debug: true})
}
