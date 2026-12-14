// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// One private home per person on a shared provider profile.
//
// An organization's provider profile (a key from Providers, used by everyone it is assigned to)
// gave every session on it the profile's one HOME and configuration home. OpenCode keeps every
// session's conversation, tool inputs and tool outputs in its database there, so one person's
// session read another person's transcripts and the results of their granted connections.
// Each person who launches a session on a profile that is not their own account now runs it in
// a home of their own for that profile, under their private directory of the accounts root.

// sharedProfileFixture is a node with a data directory (profile homes and accounts root inside
// it, as the engine wires them) and one key-backed profile of driver that nobody owns.
type sharedProfileFixture struct {
	m       *Module
	st      store.Store
	tenant  model.TenantID
	data    string
	profile ProviderProfile
}

func newSharedProfileFixture(t *testing.T, driver string, opts ...Option) *sharedProfileFixture {
	t.Helper()
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := []Option{
		WithConfinement([]string{data}, false),
		WithProviderDriver(NewOpenCodeDriver()), WithProviderDriver(NewCodexDriver()),
		WithProviderSecretVault(newFakeVault()),
	}
	m, st, tenant, _ := newRuntimeHarness(t, append(base, opts...)...)
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.UseProfileHomesRoot(filepath.Join(data, "profile-homes"))
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	kind := ProviderKindOpenAI
	if driver == providerDriverClaude {
		kind = ProviderKindAnthropic
	}
	rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{Kind: kind, DisplayName: "Organization key", APIKey: testProviderKey})
	prof, err := m.CreateProfile(context.Background(), tenant, CreateProfileInput{
		Driver: driver, DisplayName: "Organization " + driver,
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref,
	})
	if err != nil {
		t.Fatalf("create the organization's %s profile: %v", driver, err)
	}
	return &sharedProfileFixture{m: m, st: st, tenant: tenant, data: data, profile: prof}
}

// launch resolves a launch of the shared profile by person, as a launch over the API does.
func (f *sharedProfileFixture) launch(t *testing.T, person string) CreateRunParams {
	t.Helper()
	p := CreateRunParams{ProviderProfileRef: f.profile.Ref, Actor: "user:" + person, ActorKind: model.ActorUser}
	if err := f.m.resolveLaunchProfileInto(context.Background(), f.tenant, &p); err != nil {
		t.Fatalf("%s's launch on the shared profile: %v", person, err)
	}
	return p
}

// personsDir is where person's private directory sits under the accounts root.
func (f *sharedProfileFixture) personsDir(person string) string {
	return filepath.Join(f.data, "accounts", ".persons", f.tenant.String(), person)
}

// launcherHomes is prof with the homes a session launched on it by actor (a "user:<id>" or
// another launch actor) runs in: on a profile the organization shares, that launcher's own
// homes for it, made as the launch makes them; any other profile's own. A fixture a child
// reads from its configuration home is written there.
func launcherHomes(t *testing.T, m *Module, tenant model.TenantID, prof ProviderProfile, actor string) ProviderProfile {
	t.Helper()
	owner := launchHomeOwner(CreateRunParams{Actor: actor, ActorKind: model.ActorUser})
	snap, err := m.sessionHomes(context.Background(), tenant, prof, ProviderHomeSnapshot{ConfigHome: prof.ConfigHome, UserHome: prof.UserHome}, owner)
	if err != nil {
		t.Fatalf("the homes %s launches %s in: %v", actor, prof.Ref, err)
	}
	prof.ConfigHome, prof.UserHome = snap.ConfigHome, snap.UserHome
	return prof
}

// grantsOf is every path a session policy grants, read or write.
func grantsOf(spec LaunchSpec) []string {
	if spec.Confinement == nil {
		return nil
	}
	return append(append([]string{}, spec.Confinement.ReadWrite...), spec.Confinement.ReadOnly...)
}

// Two people on one shared profile, for each of Claude Code, Codex and OpenCode: each has
// a HOME and a configuration home of their own (inside their private directory, 0700), the
// session of one is granted nothing of the other's or of the profile's shared home, and its
// tool's state variables (the configuration home, OpenCode's XDG directories) name its own.
func TestSharedProfileGivesEachPersonTheirOwnToolState(t *testing.T) {
	for _, driver := range []string{providerDriverClaude, providerDriverCodex, providerDriverOpenCode} {
		t.Run(driver, func(t *testing.T) {
			f := newSharedProfileFixture(t, driver)
			ivan, pedro := model.NewID().String(), model.NewID().String()
			a, b := f.launch(t, ivan), f.launch(t, pedro)
			homeA, homeB := a.ProviderHome, b.ProviderHome
			if homeA.UserHome == homeB.UserHome || homeA.ConfigHome == homeB.ConfigHome {
				t.Fatalf("two people on one profile share HOME %q and configuration home %q", homeB.UserHome, homeB.ConfigHome)
			}
			for who, home := range map[string]*ProviderHomeSnapshot{ivan: homeA, pedro: homeB} {
				for _, dir := range []string{home.UserHome, home.ConfigHome} {
					if dir == f.profile.UserHome || dir == f.profile.ConfigHome || within(f.profile.UserHome, dir) {
						t.Fatalf("a launch runs in the profile's shared home %q", dir)
					}
					if !within(f.personsDir(who), dir) {
						t.Fatalf("the launch's home %q is not inside the launcher's private directory %q", dir, f.personsDir(who))
					}
					info, err := os.Lstat(dir)
					if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
						t.Fatalf("home %q = %v, %v; want a private directory (0700)", dir, info, err)
					}
				}
				if !within(home.UserHome, home.ConfigHome) {
					t.Fatalf("the configuration home %q is not inside its HOME %q", home.ConfigHome, home.UserHome)
				}
			}

			workdir := t.TempDir()
			b.WorkspaceDir = workdir
			spec := f.m.childSpec(b, childDecision{})
			if spec.Confinement == nil {
				spec.Confinement = f.m.sessionConfinement(workdir, homeB, PresetAsk)
			}
			for _, grant := range grantsOf(spec) {
				for _, foreign := range []string{homeA.UserHome, homeA.ConfigHome, f.profile.UserHome, f.profile.ConfigHome} {
					if pathsOverlap(grant, foreign) {
						t.Fatalf("Pedro's session is granted %q, which reaches %q (Ivan's or the shared home)", grant, foreign)
					}
				}
			}
			env := envMap(spec.Env)
			if env[envUserHome] != homeB.UserHome {
				t.Fatalf("Pedro's session runs with HOME=%q, want his own %q", env[envUserHome], homeB.UserHome)
			}
			for _, name := range []string{f.m.configHomeEnvForDriver(driver), envXDGDataHome, envXDGConfigHome, envXDGStateHome, envXDGCacheHome} {
				value, set := env[name]
				if !set {
					continue
				}
				if !within(homeB.UserHome, value) {
					t.Fatalf("Pedro's session has %s=%q, outside his own home %q", name, value, homeB.UserHome)
				}
			}
		})
	}
}

// Every session driver that binds to an organization key isolates HOME, configuration home,
// confinement grants, and tool state environment variables per person.
func TestSharedProfileIsolatesToolStateForEveryKeyBackedDriver(t *testing.T) {
	checked := 0
	for _, facts := range driverfacts.All() {
		if !facts.Session || len(facts.Bindings) == 0 {
			continue
		}
		checked++
		t.Run(facts.Key, func(t *testing.T) {
			data, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			opts := []Option{
				WithConfinement([]string{data}, false),
				WithProviderDriver(NewOpenCodeDriver()),
				WithProviderDriver(NewCodexDriver()),
				WithProviderDriver(NewGeminiDriver()),
				WithProviderDriver(NewCursorDriver()),
				WithProviderDriver(NewGrokDriver()),
				WithProviderSecretVault(newFakeVault()),
			}
			for _, key := range ACPDriverKeys() {
				if d, derr := NewACPDriver(key); derr == nil {
					opts = append(opts, WithProviderDriver(d))
				}
			}
			m, _, tenant, _ := newRuntimeHarness(t, opts...)
			m.UseExecutionEnvironmentRef(testEnvRef)
			m.UseProfileHomesRoot(filepath.Join(data, "profile-homes"))
			m.UseAccountsRoot(filepath.Join(data, "accounts"))
			in := CreateProviderRecordInput{Kind: facts.Bindings[0].Kind, DisplayName: "Org " + facts.Key, APIKey: testProviderKey}
			if in.Kind == ProviderKindOpenAICompatible {
				in.BaseURL = "https://lab.example/v1"
			}
			rec := mustCreateRecord(t, m, tenant, in)
			prof, err := m.CreateProfile(context.Background(), tenant, CreateProfileInput{
				Driver: facts.Key, DisplayName: "Org " + facts.Key,
				AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref,
			})
			if err != nil {
				t.Fatalf("create shared profile for %s: %v", facts.Key, err)
			}
			ivan, pedro := model.NewID().String(), model.NewID().String()
			launch := func(person string) CreateRunParams {
				p := CreateRunParams{ProviderProfileRef: prof.Ref, Actor: "user:" + person, ActorKind: model.ActorUser}
				if err := m.resolveLaunchProfileInto(context.Background(), tenant, &p); err != nil {
					t.Fatalf("%s launch on %s: %v", person, facts.Key, err)
				}
				return p
			}
			a, b := launch(ivan), launch(pedro)
			if a.ProviderHome.UserHome == b.ProviderHome.UserHome || a.ProviderHome.ConfigHome == b.ProviderHome.ConfigHome {
				t.Fatalf("%s: two people share HOME %q or ConfigHome %q", facts.Key, b.ProviderHome.UserHome, b.ProviderHome.ConfigHome)
			}
			if pathsOverlap(a.ProviderHome.UserHome, b.ProviderHome.UserHome) || pathsOverlap(prof.UserHome, b.ProviderHome.UserHome) {
				t.Fatalf("%s: Pedro's home %q overlaps Ivan's %q or shared %q", facts.Key, b.ProviderHome.UserHome, a.ProviderHome.UserHome, prof.UserHome)
			}
			workdir := t.TempDir()
			b.WorkspaceDir = workdir
			spec := m.childSpec(b, childDecision{})
			if spec.Confinement == nil {
				t.Fatalf("%s: childSpec returned nil Confinement", facts.Key)
			}
			grants := grantsOf(spec)
			if len(grants) == 0 {
				t.Fatalf("%s: childSpec confinement has no grants", facts.Key)
			}
			hasOwnHomeGrant := false
			for _, grant := range grants {
				if within(b.ProviderHome.UserHome, grant) || grant == b.ProviderHome.UserHome {
					hasOwnHomeGrant = true
				}
				for _, foreign := range []string{a.ProviderHome.UserHome, a.ProviderHome.ConfigHome, prof.UserHome, prof.ConfigHome} {
					if pathsOverlap(grant, foreign) {
						t.Fatalf("%s: Pedro's session is granted %q, overlapping %q", facts.Key, grant, foreign)
					}
				}
			}
			if !hasOwnHomeGrant {
				t.Fatalf("%s: Pedro's confinement grants %v never include his own home %q", facts.Key, grants, b.ProviderHome.UserHome)
			}
			env := envMap(spec.Env)
			if env[envUserHome] != b.ProviderHome.UserHome {
				t.Fatalf("%s: HOME=%q, want %q", facts.Key, env[envUserHome], b.ProviderHome.UserHome)
			}
			if facts.ConfigHomeEnv != "" {
				value, set := env[facts.ConfigHomeEnv]
				if !set || value == "" {
					t.Fatalf("%s: expected %s to be set in child env, got %v", facts.Key, facts.ConfigHomeEnv, env)
				}
				if !within(b.ProviderHome.UserHome, value) {
					t.Fatalf("%s: %s=%q outside Pedro's home %q", facts.Key, facts.ConfigHomeEnv, value, b.ProviderHome.UserHome)
				}
			}
			xdgVars := []string{envXDGDataHome, envXDGConfigHome, envXDGStateHome, envXDGCacheHome}
			for _, name := range xdgVars {
				value, set := env[name]
				if facts.Key == providerDriverOpenCode && (!set || value == "") {
					t.Fatalf("%s: expected %s to be set in child env", facts.Key, name)
				}
				if set && !within(b.ProviderHome.UserHome, value) {
					t.Fatalf("%s: %s=%q outside Pedro's home %q", facts.Key, name, value, b.ProviderHome.UserHome)
				}
			}
		})
	}
	if checked < 9 {
		t.Fatalf("checked only %d key-backed session drivers, want at least 9", checked)
	}
}

// A run no person launched (an agent's work) is not given the shared home either: it gets a
// home of its own, apart from every person's.
func TestSharedProfileAgentRunGetsAHomeOfItsOwn(t *testing.T) {
	f := newSharedProfileFixture(t, providerDriverOpenCode)
	agent := "agent:" + model.NewID().String()
	p := CreateRunParams{ProviderProfileRef: f.profile.Ref, Actor: agent, ActorKind: model.ActorAgent, AgentRef: agent}
	if err := f.m.resolveLaunchProfileInto(context.Background(), f.tenant, &p); err != nil {
		t.Fatalf("an agent's launch on the shared profile: %v", err)
	}
	person := f.launch(t, model.NewID().String())
	if p.ProviderHome.UserHome == f.profile.UserHome || within(f.profile.UserHome, p.ProviderHome.UserHome) {
		t.Fatalf("an agent's run is given the profile's shared home %q", p.ProviderHome.UserHome)
	}
	if pathsOverlap(p.ProviderHome.UserHome, person.ProviderHome.UserHome) {
		t.Fatalf("an agent's run home %q reaches a person's %q", p.ProviderHome.UserHome, person.ProviderHome.UserHome)
	}
	if info, err := os.Lstat(p.ProviderHome.UserHome); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the agent's home = %v, %v; want a private directory", info, err)
	}
}

// sharedHTTPFixture is the shared Claude Code profile behind the API, with two people of the
// organization (editors) who may run sessions on it.
type sharedHTTPFixture struct {
	*sharedProfileFixture
	h           *harness
	fr          *fakeRunner
	hdr         map[string]string
	ivan, pedro string
	workspace   string
}

func newSharedHTTPFixture(t *testing.T) *sharedHTTPFixture {
	t.Helper()
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fr := &fakeRunner{initSID: moveTestSID}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithConfinement([]string{data}, false), WithRunner(fr),
		WithCredentialSource(staticCred()), WithProviderSecretVault(newFakeVault()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.UseProfileHomesRoot(filepath.Join(data, "profile-homes"))
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	rec := mustCreateRecord(t, m, tenant, anthropicInput("Organization key"))
	shared := true
	if _, err := m.PatchProviderRecord(context.Background(), tenant, rec.Ref, ProviderRecordPatch{Shared: &shared, Actor: testActor()}); err != nil {
		t.Fatal(err)
	}
	prof, err := m.CreateProfile(context.Background(), tenant, CreateProfileInput{
		Driver: providerDriverClaude, DisplayName: "Organization", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref,
	})
	if err != nil {
		t.Fatal(err)
	}
	f := &sharedHTTPFixture{
		sharedProfileFixture: &sharedProfileFixture{m: m, st: h.st, tenant: tenant, data: data, profile: prof},
		h:                    h, fr: fr, hdr: tenantHdr(tenant),
		ivan:  h.userToken(admin, tenant, "ivan@acme.invalid", auth.RoleEditor),
		pedro: h.userToken(admin, tenant, "pedro@acme.invalid", auth.RoleEditor),
	}
	f.workspace = registerTestWorkspace(t, m, tenant, t.TempDir())
	return f
}

// start launches a session on the shared profile as token and returns its run and its spec.
func (f *sharedHTTPFixture) start(t *testing.T, token string) (string, LaunchSpec) {
	t.Helper()
	before := launchCount(f.fr)
	r := f.h.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{
		"provider_profile_ref": f.profile.Ref, "workspace_ref": f.workspace, "transport": "stream-json",
		"isolation": "native", "permission_mode": "default",
	}, f.hdr)
	ref, _ := r.body["run_ref"].(string)
	if r.code != http.StatusCreated || ref == "" || launchCount(f.fr) != before+1 {
		t.Fatalf("launch on the shared profile = %d %s", r.code, r.raw)
	}
	return ref, f.fr.lastSpec()
}

func (f *sharedHTTPFixture) stop(t *testing.T, token, run string) {
	t.Helper()
	if r := f.h.doJSON("POST", "/v1/m/sessions/runs/"+run+"/stop", token, nil, f.hdr); r.code != http.StatusOK {
		t.Fatalf("stop = %d %s", r.code, r.raw)
	}
}

// Over the API: Ivan's and Pedro's sessions on the organization's profile get each their own
// HOME and configuration home; Pedro's session is granted nothing of Ivan's; Pedro cannot read
// Ivan's session or its conversation; and Pedro's resume runs in his own home again.
func TestSharedProfileOverTheAPIKeepsEachPersonsSessionToThemselves(t *testing.T) {
	f := newSharedHTTPFixture(t)
	ivanRun, ivanSpec := f.start(t, f.ivan)
	pedroRun, pedroSpec := f.start(t, f.pedro)
	ivanEnv, pedroEnv := envMap(ivanSpec.Env), envMap(pedroSpec.Env)
	ivanConfig := ivanEnv[envClaudeConfigDir]
	if ivanConfig == "" || ivanConfig == pedroEnv[envClaudeConfigDir] || ivanEnv[envUserHome] == pedroEnv[envUserHome] {
		t.Fatalf("both sessions run with %s=%q and HOME=%q: one profile's tool state for two people",
			envClaudeConfigDir, pedroEnv[envClaudeConfigDir], pedroEnv[envUserHome])
	}
	for _, grant := range grantsOf(pedroSpec) {
		for _, foreign := range []string{ivanConfig, ivanEnv[envUserHome], f.profile.ConfigHome, f.profile.UserHome} {
			if pathsOverlap(grant, foreign) {
				t.Fatalf("Pedro's session is granted %q, which reaches %q", grant, foreign)
			}
		}
	}
	// What Ivan's tool wrote is in Ivan's configuration home, and nothing of it reaches Pedro.
	if err := os.MkdirAll(filepath.Join(ivanConfig, "projects"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"runs/" + ivanRun, "runs/" + ivanRun + "/messages", "runs/" + ivanRun + "/activity"} {
		if r := f.h.do("GET", "/v1/m/sessions/"+path, f.pedro, f.hdr); r.code != http.StatusNotFound {
			t.Errorf("Pedro reads %s = %d %s, want 404", path, r.code, r.raw)
		}
	}

	f.stop(t, f.pedro, pedroRun)
	if r := f.h.doJSON("POST", "/v1/m/sessions/runs/"+pedroRun+"/resume", f.pedro, nil, f.hdr); r.code != http.StatusOK {
		t.Fatalf("Pedro's resume = %d %s", r.code, r.raw)
	}
	resumed := envMap(f.fr.lastSpec().Env)
	if resumed[envUserHome] != pedroEnv[envUserHome] || resumed[envClaudeConfigDir] != pedroEnv[envClaudeConfigDir] {
		t.Fatalf("Pedro's resume runs with HOME=%q %s=%q, want his own %q %q", resumed[envUserHome],
			envClaudeConfigDir, resumed[envClaudeConfigDir], pedroEnv[envUserHome], pedroEnv[envClaudeConfigDir])
	}
}

// A run stored before the fix names the profile's shared home. Its resume is refused, with the
// reason, and nothing is launched: it is never given the shared home again.
func TestSharedProfileOldRunOnTheSharedHomeIsNotResumedOnIt(t *testing.T) {
	f := newSharedHTTPFixture(t)
	run, _ := f.start(t, f.pedro)
	f.stop(t, f.pedro, run)
	setRunColumns(t, f.m, f.tenant, run, model.Record{
		colRunProfileConfigHome: f.profile.ConfigHome, colRunProfileUserHome: f.profile.UserHome,
	})
	launches := launchCount(f.fr)
	r := f.h.doJSON("POST", "/v1/m/sessions/runs/"+run+"/resume", f.pedro, nil, f.hdr)
	if r.code != http.StatusConflict || !strings.Contains(r.raw, "shared") {
		t.Fatalf("resume of a run stored on the shared home = %d %s, want 409 naming the shared home", r.code, r.raw)
	}
	if launchCount(f.fr) != launches {
		t.Fatal("a refused resume launched a child")
	}
	for _, spec := range f.fr.specs[launches:] {
		for _, grant := range grantsOf(spec) {
			if pathsOverlap(grant, f.profile.UserHome) {
				t.Fatalf("a resume was granted the shared home %q", grant)
			}
		}
	}
}

// The upgrade: a server that ran sessions in a shared profile home holds every person's
// transcripts there. At start the engine moves that tool state where no session is granted
// (a private directory beside the profile homes), leaves the profile an empty home, writes one
// audit record naming the profile and where its state went, and does it once.
func TestSharedProfileUpgradeRetiresTheSharedToolState(t *testing.T) {
	f := newSharedProfileFixture(t, providerDriverOpenCode)
	f.m.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{f.tenant}, nil }
	db := filepath.Join(f.profile.UserHome, ".local", "share", "opencode", "opencode.db")
	if err := os.MkdirAll(filepath.Dir(db), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db, []byte("ivan: facturas"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := f.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(db); err == nil {
		t.Fatal("the shared profile home still holds the sessions' tool state after the engine started")
	}
	for _, dir := range []string{f.profile.UserHome, f.profile.ConfigHome} {
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatalf("the profile's home %q after the retirement = %v, %v; want it there, empty and private", dir, info, err)
		}
	}
	records := retirementRecords(t, f)
	if len(records) != 1 {
		t.Fatalf("retirement records = %d, want 1", len(records))
	}
	where, _ := records[0].Meta["retired_to"].(string)
	if records[0].Meta["profile_ref"] != f.profile.Ref || where == "" {
		t.Fatalf("the record names %v, want the profile and where its state went", records[0].Meta)
	}
	if got, err := os.ReadFile(filepath.Join(where, ".local", "share", "opencode", "opencode.db")); err != nil || string(got) != "ivan: facturas" {
		t.Fatalf("the retired state = %q, %v; want it kept, not deleted", got, err)
	}
	if within(f.profile.UserHome, where) || within(filepath.Join(f.data, "accounts"), where) {
		t.Fatalf("the retired state %q is inside a home a session is given", where)
	}
	_ = filepath.WalkDir(where, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && path == where {
			if info, _ := d.Info(); info.Mode().Perm() != 0o700 {
				t.Errorf("the retired directory %q has mode %v, want 0700", path, info.Mode().Perm())
			}
		}
		return nil
	})
	// A launch afterwards does not see it, and the next start retires nothing more.
	p := f.launch(t, model.NewID().String())
	if pathsOverlap(p.ProviderHome.UserHome, where) {
		t.Fatalf("a launch is given the retired state %q", where)
	}
	again := restartModule(t, f.m, f.st, f.tenant, WithProviderDriver(NewOpenCodeDriver()))
	again.UseProfileHomesRoot(f.m.profileHomesRoot)
	again.UseAccountsRoot(filepath.Join(f.data, "accounts"))
	if err := again.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(retirementRecords(t, f)); n != 1 {
		t.Fatalf("retirement records after a second start = %d, want still 1", n)
	}
}

// retirementRecords are the audit events that retired a profile's shared tool state.
func retirementRecords(t *testing.T, f *sharedProfileFixture) []model.AuditEvent {
	t.Helper()
	var out []model.AuditEvent
	ctx := context.Background()
	if err := f.st.View(ctx, f.tenant, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("canonical audit read unavailable")
		}
		// A walked event carries no Meta; its stored canonical metadata is the record.
		return walker.WalkCanonical(ctx, 0, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != "sessions.provider_profile.shared_home_retired" {
				return nil
			}
			if err := json.Unmarshal([]byte(meta), &ev.Meta); err != nil {
				return err
			}
			out = append(out, ev)
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// An OpenCode session on a profile the organization shares starts in the launcher's own home:
// the launch prepares OpenCode's configuration folder there through the path every launch
// takes (mintLaunchAuthority), and the session's view covers the persons tree so that only
// the launcher's own home is reachable in it. On an installed node the launcher's home is
// labeled for the tools (olivares_person_tool_home_t) while the persons tree around it stays
// out of every tool's reach; a launch that could not write the stub refused the session.
func TestSharedProfileOpenCodeLaunchPreparesTheLaunchersOwnHome(t *testing.T) {
	f := newSharedProfileFixture(t, providerDriverOpenCode)
	ivan, pedro := model.NewID().String(), model.NewID().String()
	a, b := f.launch(t, ivan), f.launch(t, pedro)

	cred, env, err := f.m.mintLaunchAuthority(context.Background(), f.tenant, "", a)
	if err != nil {
		t.Fatalf("Ivan's OpenCode launch on the shared profile: %v", err)
	}
	for _, name := range []string{"package.json", "package-lock.json"} {
		path := filepath.Join(a.ProviderHome.ConfigHome, name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			t.Fatalf("the launch did not prepare %s in the launcher's own configuration folder: %v, %v", path, info, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(b.ProviderHome.ConfigHome, "package.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Ivan's launch prepared Pedro's configuration folder: %v", err)
	}

	accounts, err := filepath.EvalSymlinks(filepath.Join(f.data, "accounts"))
	if err != nil {
		t.Fatal(err)
	}
	persons := filepath.Join(accounts, ".persons")
	a.WorkspaceDir = t.TempDir()
	spec := f.m.childSpec(a, childDecision{cred: cred, providerEnv: env})
	if spec.Confinement == nil {
		t.Fatal("an OpenCode session in a folder has no confinement policy")
	}
	// The runner covers what the launch names (Module.launch, procRunner.command).
	roots, done := f.m.PersonsRoots().start()
	defer done()
	covers, uncovered, err := personsCover(spec, *spec.Confinement, roots)
	if err == nil && len(uncovered) > 0 {
		t.Fatalf("the runner could not cover %+v", uncovered)
	}
	if err != nil {
		t.Fatalf("the runner refused the session's persons cover: %v", err)
	}
	var cover *confine.DirIsolate
	for i, iso := range covers {
		if iso.Root == persons {
			cover = &covers[i]
		}
	}
	if cover == nil {
		t.Fatalf("the session's view does not cover the persons tree %q: %+v", persons, covers)
	}
	if cover.Keep != a.ProviderHome.UserHome {
		t.Fatalf("the cover keeps %q, want only Ivan's own home %q", cover.Keep, a.ProviderHome.UserHome)
	}
	for _, foreign := range []string{b.ProviderHome.UserHome, b.ProviderHome.ConfigHome, f.personsDir(pedro)} {
		if pathsOverlap(cover.Keep, foreign) {
			t.Fatalf("Ivan's session keeps %q in view, which reaches Pedro's %q", cover.Keep, foreign)
		}
	}
	for _, grant := range grantsOf(spec) {
		if pathsOverlap(grant, b.ProviderHome.UserHome) {
			t.Fatalf("Ivan's session is granted %q, which reaches Pedro's home", grant)
		}
	}
}
