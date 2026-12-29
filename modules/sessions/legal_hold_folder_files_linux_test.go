// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A legal hold keeps a folder's files from every program the server starts in it, not only
// from the server's own file routes: a terminal, an agent's tools, the console's Git and the
// engine-side file writes of an ACP agent all see the held folder read-only, and a program
// that was already writing it when the hold was placed is ended. The tests start real shells
// under the real confinement; nothing stands in for the kernel.

// folderHolds is a hold gate that holds the folders named in refs, or every folder when all is
// set. It is safe for the concurrent checks a launch and a sweep make.
type folderHolds struct {
	mu   sync.Mutex
	all  bool
	refs map[string]bool
	err  error
}

func (g *folderHolds) Check(_ context.Context, _ model.TenantID, kind, ref string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.err != nil {
		return false, g.err
	}
	return g.all || (kind == holdSubjectFolder && g.refs[ref]), nil
}

func (g *folderHolds) hold(refs ...string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.refs == nil {
		g.refs = map[string]bool{}
	}
	for _, r := range refs {
		g.refs[r] = true
	}
}

func (g *folderHolds) holdAll() { g.mu.Lock(); g.all = true; g.mu.Unlock() }

func (g *folderHolds) fail(err error) { g.mu.Lock(); g.err = err; g.mu.Unlock() }

// heldFolderFiles writes three files the tests then try to destroy.
func heldFolderFiles(t *testing.T, root string) {
	t.Helper()
	for name, body := range map[string]string{"a.txt": "held-a\n", "b.txt": "held-b\n", "c.txt": "held-c\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// assertHeldFolderIntact fails unless the three files are there with their content and
// nothing was added.
func assertHeldFolderIntact(t *testing.T, root string) {
	t.Helper()
	for name, body := range map[string]string{"a.txt": "held-a\n", "b.txt": "held-b\n", "c.txt": "held-c\n"} {
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(got) != body {
			t.Errorf("held %s = %q, %v; want %q", name, got, err, body)
		}
	}
	for _, name := range []string{"c.moved", "new.txt"} {
		if _, err := os.Lstat(filepath.Join(root, name)); err == nil {
			t.Errorf("%s appeared in the held folder", name)
		}
	}
}

// destroyHeldFiles is every way a shell changes a folder's files: delete, overwrite, truncate,
// move and create.
const destroyHeldFiles = "rm -f a.txt; echo CHANGED > b.txt; truncate -s 0 b.txt; : > c.txt; mv c.txt c.moved; touch new.txt; echo tried-$((6*7))\r"

func heldTerminalHarness(t *testing.T, gate *folderHolds) (*Module, model.TenantID) {
	t.Helper()
	m, _, tenant, _ := newRuntimeHarness(t, WithConfinement([]string{t.TempDir()}, false), WithHoldGate(gate))
	m.UseAccountsRoot(t.TempDir())
	return m, tenant
}

func requireConfinedTerminal(t *testing.T, term *terminal) {
	t.Helper()
	if term.confinement.Mode == confine.ModeNone {
		confine.RequireConfined(t, fmt.Errorf("the terminal started with no confinement: %s", term.confinement.Reason))
	}
}

// A terminal opened on a held folder by its owner or an editor starts (people keep reading), and nothing it runs deletes, changes, moves or adds a file.
func TestTerminalInAHeldFolderCannotChangeIt(t *testing.T) {
	gate := &folderHolds{}
	m, tenant := heldTerminalHarness(t, gate)
	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	heldFolderFiles(t, folder.RootPath)
	gate.hold(folder.WorkspaceRef)

	term := startTestTerminal(t, m, tenant, folder.WorkspaceRef)
	requireConfinedTerminal(t, term)
	if err := term.send(context.Background(), "cat b.txt; "+destroyHeldFiles); err != nil {
		t.Fatal(err)
	}
	out := readUntil(t, term, "tried-42")
	assertHeldFolderIntact(t, folder.RootPath)
	if !strings.Contains(out, "held-b") {
		t.Errorf("the terminal could not read the held folder: %q", out)
	}
}

// A tenant-wide hold covers every folder, as it does for the files API.
func TestTerminalUnderAnOrganizationHoldCannotChangeItsFolder(t *testing.T) {
	gate := &folderHolds{}
	m, tenant := heldTerminalHarness(t, gate)
	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	heldFolderFiles(t, folder.RootPath)
	gate.holdAll()

	term := startTestTerminal(t, m, tenant, folder.WorkspaceRef)
	requireConfinedTerminal(t, term)
	if err := term.send(context.Background(), destroyHeldFiles); err != nil {
		t.Fatal(err)
	}
	readUntil(t, term, "tried-42")
	assertHeldFolderIntact(t, folder.RootPath)
}

// A folder registered around a held folder reaches the held files through its own grant: it is
// read-only too while the hold lasts, and a folder no hold touches stays writable.
func TestTerminalInAFolderAroundAHeldFolderCannotChangeIt(t *testing.T) {
	gate := &folderHolds{}
	m, tenant := heldTerminalHarness(t, gate)
	parent := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	childRoot := filepath.Join(parent.RootPath, "matter")
	if err := os.Mkdir(childRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	child := mkWorkspace(t, m, tenant, CreateWorkspaceParams{RootPath: childRoot})
	other := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	heldFolderFiles(t, childRoot)
	gate.hold(child.WorkspaceRef)

	term := startTestTerminal(t, m, tenant, parent.WorkspaceRef)
	requireConfinedTerminal(t, term)
	if err := term.send(context.Background(), "cd matter && "+destroyHeldFiles); err != nil {
		t.Fatal(err)
	}
	readUntil(t, term, "tried-42")
	assertHeldFolderIntact(t, childRoot)

	free := startTestTerminal(t, m, tenant, other.WorkspaceRef)
	if err := free.send(context.Background(), "touch free.txt; echo wrote-$?\r"); err != nil {
		t.Fatal(err)
	}
	readUntil(t, free, "wrote-0")
}

// A hold that cannot be ruled out keeps the folder: no terminal starts with a grant to write
// it, as the files API refuses with 503 legal_hold_unavailable.
func TestATerminalOnAFolderWhoseHoldCannotBeReadDoesNotStart(t *testing.T) {
	gate := &folderHolds{}
	m, tenant := heldTerminalHarness(t, gate)
	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	gate.fail(errors.New("the hold table cannot be read"))
	_, err := m.startTerminal(context.Background(), tenant, folder.WorkspaceRef, terminalWho1, 24, 80)
	if !isLegalHoldUnavailableErr(err) {
		t.Fatalf("startTerminal under an unreadable hold table = %v, want 503 legal_hold_unavailable", err)
	}
}

// An agent of any driver launched in a held folder gets the read-only preset, its launch
// requires confinement and truncate protection, and the engine-side file scope ACP writes go through is none.
func TestAnAgentLaunchedInAHeldFolderIsReadOnly(t *testing.T) {
	for _, held := range []bool{false, true} {
		t.Run(fmt.Sprintf("held=%v", held), func(t *testing.T) {
			gate := &folderHolds{}
			session := newFakeTurnSession()
			var launched DriverLaunch
			driver := readOnlyLaunchDriver{fakeTurnDriver{session: session}, &launched}
			m, _, tenant, _ := newRuntimeHarness(t, WithRunner(&fakeRunner{}),
				WithCredentialSource(staticCred()), WithProviderDriver(driver),
				WithConfinement([]string{t.TempDir()}, false), WithHoldGate(gate))
			m.UseExecutionEnvironmentRef(testEnvRef)
			ws, err := m.createWorkspace(t.Context(), tenant, CreateWorkspaceParams{
				RootPath: t.TempDir(), MountMode: mountRW, Actor: "user:u1", ActorKind: model.ActorUser,
			})
			if err != nil {
				t.Fatal(err)
			}
			if held {
				gate.hold(ws.WorkspaceRef)
			}
			profile := mustCreateProfile(t, m, tenant, CreateProfileInput{
				Driver: driver.Key(), ConfigHome: t.TempDir(), UserHome: t.TempDir(),
				DisplayName: "held folder", AuthSource: AuthSourceAccountHome,
			})
			run := startReachRun(t, m, tenant, profile, ws.WorkspaceRef, "default")
			defer stopReachRun(t, m, tenant, run)
			want := PresetAsk
			if held {
				want = PresetReadOnly
			}
			if launched.Preset != want || session.cfg.Preset != want {
				t.Fatalf("driver launch=%q session=%q, want %q", launched.Preset, session.cfg.Preset, want)
			}

			resolved, err := m.resolveLaunchWorkspace(t.Context(), tenant, ws.WorkspaceRef)
			if err != nil {
				t.Fatal(err)
			}
			defer resolved.close()
			p := CreateRunParams{Isolation: IsolationNative, ProviderHome: &ProviderHomeSnapshot{Driver: providerDriverOpenCode}}
			spec := m.childSpec(p, childDecision{ws: resolved})
			if held {
				if spec.files != nil {
					t.Fatalf("an ACP agent in a held folder got an engine-side file scope %+v", spec.files)
				}
				if !spec.ConfinementRequired || !spec.ConfinementRequireTruncateProtection {
					t.Fatalf("a held launch required confinement=%v truncate protection=%v; want both",
						spec.ConfinementRequired, spec.ConfinementRequireTruncateProtection)
				}
			} else if spec.files == nil {
				t.Fatal("an ACP agent in a folder no hold covers got no file scope")
			}
		})
	}
}

// The console's Git (a branch switch once rewrote a held file): under a
// hold, switching branches, staging and committing are refused with 423 legal_hold and the
// held file keeps its content; reading the status still works.
func TestConsoleGitChangesNothingInAHeldFolder(t *testing.T) {
	confine.RequireLandlock(t, 0)
	gate := &folderHolds{}
	repo := gitRepoFixture(t)
	worktreeGitOut(t, repo, "switch", "-q", "-c", "side")
	fixtureWrite(t, repo, "README", "on-side\n")
	worktreeGitOut(t, repo, "commit", "-q", "-am", "side")
	worktreeGitOut(t, repo, "switch", "-q", "main")
	fixtureWrite(t, repo, "README", "held content\n")

	m := New(WithConfinement([]string{t.TempDir()}, true), WithCheckpointRoot(t.TempDir()), WithHoldGate(gate))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "held-git")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	wsRef := registerTestWorkspace(t, m, tenant, repo)
	seedLaunchTargetRun(t, m, tenant, workspace, "held-git-run", nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = repo
		rec[colWorkspaceRef] = wsRef
		rec[colState] = stateStopped
	})
	gate.hold(wsRef)

	g, _, release, err := m.openRunGit(t.Context(), tenant, "held-git-run")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := g.status(t.Context()); err != nil {
		t.Fatalf("reading the status of a held folder: %v", err)
	}
	p := auth.Principal{Kind: auth.KindUser, DisplayName: "Held Person", Email: "held@example.invalid"}
	for name, change := range map[string]func() error{
		"switch": func() error { return g.branch(t.Context(), "side", false) },
		"create": func() error { return g.branch(t.Context(), "other", true) },
		"stage":  func() error { return g.stage(t.Context(), []string{"README"}, false) },
		"commit": func() error { return g.commit(t.Context(), "held", p) },
	} {
		if err := change(); statusOf(err) != http.StatusLocked || !isLegalHoldErr(err) {
			t.Errorf("%s in a held folder = %v, want 423 legal_hold", name, err)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "README")); string(got) != "held content\n" {
		t.Fatalf("a held file was rewritten by the console's Git: %q", got)
	}
	if branch := worktreeGitOut(t, repo, "branch", "--show-current"); branch != "main" {
		t.Fatalf("the held folder's branch is %q, want main", branch)
	}
}

// A companion starts later than its session, so it asks the hold itself: in a held folder a
// companion of a session that can change the folder is refused (that session is being
// stopped), and a companion of a read-only session starts confined with truncation stopped.
// A folder no hold covers starts either.
func TestACompanionInAHeldFolderStartsOnlyReadOnly(t *testing.T) {
	gate := &folderHolds{}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()),
		WithConfinement([]string{t.TempDir()}, false), WithHoldGate(gate))
	root := t.TempDir()
	ws, err := m.createWorkspace(t.Context(), tenant, CreateWorkspaceParams{
		RootPath: root, MountMode: mountRW, Actor: "user:u1", ActorKind: model.ActorUser,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := func(readOnly bool) (*fakeRunner, error) {
		runner := &fakeRunner{}
		c := companionRunner{m: m, tenant: tenant, folder: ws.WorkspaceRef, runner: runner, readOnly: readOnly}
		proc, err := c.Launch(t.Context(), LaunchSpec{Program: "/bin/true", Dir: root})
		if proc != nil {
			proc.Stop(t.Context())
		}
		return runner, err
	}
	if runner, err := start(false); err != nil || len(runner.specs) != 1 || runner.specs[0].ConfinementRequireTruncateProtection {
		t.Fatalf("a companion in a folder no hold covers: err %v, specs %d", err, len(runner.specs))
	}
	gate.hold(ws.WorkspaceRef)
	if runner, err := start(false); !isLegalHoldErr(err) || len(runner.specs) != 0 {
		t.Fatalf("a companion of a writable session in a held folder: err %v, launched %d, want 423 legal_hold and nothing started", err, len(runner.specs))
	}
	runner, err := start(true)
	if err != nil || len(runner.specs) != 1 {
		t.Fatalf("a companion of a read-only session in a held folder: err %v, launched %d", err, len(runner.specs))
	}
	if spec := runner.specs[0]; !spec.ConfinementRequired || !spec.ConfinementRequireTruncateProtection {
		t.Fatalf("a held companion required confinement=%v truncate protection=%v, want both", spec.ConfinementRequired, spec.ConfinementRequireTruncateProtection)
	}
}
