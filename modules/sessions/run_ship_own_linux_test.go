// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// shipFolder is one registered Git folder shared by two people, Ana and Bea: each has a
// session of their own in the folder itself, with no worktree, as the console launches
// one by default.
type shipFolder struct {
	t        *testing.T
	h        *harness
	m        *Module
	fr       *fakeRunner
	tenant   model.TenantID
	hdr      map[string]string
	folder   string
	wsRef    string
	ana, bea shipPerson
}

type shipPerson struct {
	token string
	user  auth.Principal
}

// shipSession is one person's live session in the shared folder.
type shipSession struct {
	f         *shipFolder
	who       shipPerson
	ref, base string
	workspace model.ID
	proc      *fakeProc
	sent      int
}

func newShipFolder(t *testing.T) *shipFolder {
	t.Helper()
	confine.RequireLandlock(t, 0)
	checkpointEveryTurn(t) // these tests write as soon as the message is taken
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("SKIPPED, not passed: git is not installed")
	}
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(parent, "data")
	home := filepath.Join(data, "workspaces")
	f := &shipFolder{t: t, folder: filepath.Join(home, "shared")}
	if err := os.MkdirAll(f.folder, 0o700); err != nil {
		t.Fatal(err)
	}
	worktreeGitOut(t, f.folder, "init", "-q", "-b", "main")
	fixtureWrite(t, f.folder, "README", "the shared folder\n")
	worktreeGitOut(t, f.folder, "add", ".")
	worktreeGitOut(t, f.folder, "commit", "-q", "-m", "base")
	f.fr = &fakeRunner{}
	f.m = New(WithFolderHome(home), WithSessionWorkspaceRoot(t.TempDir()), WithRunner(f.fr),
		WithCredentialSource(staticCred()), WithCheckpointRoot(filepath.Join(data, "session-checkpoints")),
		WithConfinement([]string{data}, false))
	f.h = newHarness(t, f.m)
	admin := f.h.adminLogin()
	f.tenant = f.h.createOrg(admin, "ship-own")
	f.hdr = tenantHdr(f.tenant)
	authn := auth.NewAuthenticator(f.h.st, nil)
	person := func(token, name, email string) shipPerson {
		p, err := authn.Authenticate(context.Background(), token)
		if err != nil {
			t.Fatal(err)
		}
		return shipPerson{token: token, user: auth.Principal{Kind: auth.KindUser, UserID: p.UserID, DisplayName: name, Email: email}}
	}
	f.ana = person(f.h.userToken(admin, f.tenant, "ana@ship.test", auth.RoleAdmin), "Ana Lima", "ana@ship.test")
	f.bea = person(f.h.userToken(admin, f.tenant, "bea@ship.test", auth.RoleAdmin), "Bea Ortiz", "bea@ship.test")
	wr := f.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", f.ana.token, map[string]any{"root_path": f.folder, "name": "shared"}, f.hdr)
	f.wsRef, _ = wr.body["workspace_ref"].(string)
	if wr.code != http.StatusCreated || f.wsRef == "" {
		t.Fatalf("register = %d %s", wr.code, wr.raw)
	}
	return f
}

// session launches who's session in the shared folder.
func (f *shipFolder) session(who shipPerson, name string) *shipSession {
	f.t.Helper()
	f.fr.mu.Lock()
	f.fr.initSID = "ship-" + name
	f.fr.mu.Unlock()
	created := f.h.doJSON(http.MethodPost, "/v1/m/sessions/runs", who.token, map[string]any{
		"provider_profile_ref": ensureRuntimeTestProfileRef(f.t, f.m, f.tenant), "transport": "stream-json", "permission_mode": "default",
		"isolation": "native", "workspace_ref": f.wsRef, "name": name,
	}, f.hdr)
	ref, _ := created.body["run_ref"].(string)
	ws, _ := created.body["authz_workspace_id"].(string)
	if created.code != http.StatusCreated || ref == "" || ws == "" {
		f.t.Fatalf("create %s = %d %s", name, created.code, created.raw)
	}
	return &shipSession{f: f, who: who, ref: ref, base: "/v1/m/sessions/runs/" + ref, workspace: model.ID(ws), proc: f.fr.lastProc()}
}

// turn is one whole turn of the session: the message, what the tool writes in the folder
// while it runs (write), and the turn's end, once the engine kept the turn.
func (s *shipSession) turn(text string, write func()) {
	s.f.t.Helper()
	s.begin(text)
	write()
	s.end()
}

// begin sends a message and waits until the engine kept its turn.
func (s *shipSession) begin(text string) {
	s.f.t.Helper()
	r := s.f.h.doJSON(http.MethodPost, s.base+"/input", s.who.token, map[string]any{"text": text}, s.f.hdr)
	if r.code != http.StatusAccepted {
		s.f.t.Fatalf("message %q = %d %.300s", text, r.code, r.raw)
	}
	s.sent++
	want := s.sent
	waitFor(s.f.t, "the message reached the tool", func() bool { return s.proc.sentCount() == want })
	waitFor(s.f.t, "the turn was kept", func() bool {
		list := s.f.h.do(http.MethodGet, s.base+"/checkpoints", s.who.token, s.f.hdr)
		turns, _ := list.body["turns"].([]any)
		return list.code == http.StatusOK && len(turns) == want
	})
}

// end ends the tool's turn and waits until the engine kept how the turn left the folder.
func (s *shipSession) end() {
	s.f.t.Helper()
	s.proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
	waitTurnLeft(s.f.t, s.f.m, s.f.tenant, s.ref, s.sent)
}

func (f *shipFolder) write(rel, body string) {
	f.t.Helper()
	fixtureWrite(f.t, f.folder, rel, body)
}

func (f *shipFolder) read(rel string) string {
	f.t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.folder, rel))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(raw)
}

// committed lists the files the folder's last commit changed.
func (f *shipFolder) committed() []string {
	f.t.Helper()
	out := worktreeGitOut(f.t, f.folder, "show", "--name-only", "--format=", "HEAD")
	files := strings.Fields(out)
	slices.Sort(files)
	return files
}

// uncommitted lists the folder's changes Git still shows as not committed.
func (f *shipFolder) uncommitted() []string {
	f.t.Helper()
	var out []string
	for _, line := range strings.Split(worktreeGitOut(f.t, f.folder, "status", "--porcelain=v1", "--untracked-files=all"), "\n") {
		if len(line) > 3 {
			out = append(out, line[3:])
		}
	}
	slices.Sort(out)
	return out
}

// THE REVIEWER'S REPRO (two people, one registered folder, no worktree): Bea's session
// writes b.txt and stops; Ana's session writes a.txt; Ana ships. The commit holds Ana's
// a.txt alone, authored by Ana; Bea's b.txt is still in the folder, uncommitted, byte for
// byte. Before, Ship committed every change of the folder as the person shipping.
func TestShipCommitsOnlyTheShippingSessionsChangesInASharedFolder(t *testing.T) {
	f := newShipFolder(t)
	bea := f.session(f.bea, "bea")
	ana := f.session(f.ana, "ana")
	const beaText = "Bea's work, not finished\n"
	bea.turn("write b.txt", func() { f.write("b.txt", beaText) })
	if r := f.h.doJSON(http.MethodPost, bea.base+"/stop", f.bea.token, map[string]any{}, f.hdr); r.code >= 300 {
		t.Fatalf("stop Bea's session = %d %s", r.code, r.raw)
	}
	ana.turn("write a.txt", func() { f.write("a.txt", "Ana's work\n") })

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's change")
	if err != nil {
		t.Fatalf("Ana ships: %v", err)
	}
	if !head.Committed {
		t.Fatalf("Ana's ship committed nothing: %+v", head)
	}
	if got := f.committed(); !slices.Equal(got, []string{"a.txt"}) {
		t.Fatalf("Ana's commit holds %v, want only her a.txt", got)
	}
	if got := worktreeGitOut(t, f.folder, "log", "-1", "--format=%an <%ae>"); got != "Ana Lima <ana@ship.test>" {
		t.Fatalf("the commit is authored by %q, want Ana", got)
	}
	if got := f.uncommitted(); !slices.Equal(got, []string{"b.txt"}) {
		t.Fatalf("uncommitted after Ana's ship = %v, want Bea's b.txt", got)
	}
	if got := f.read("b.txt"); got != beaText {
		t.Fatalf("Bea's b.txt = %q, want it untouched", got)
	}
	// Ana is told what was left out and why; Bea's session is not named to her.
	if !slices.Equal(head.Paths, []string{"a.txt"}) || len(head.LeftOut) != 1 ||
		head.LeftOut[0] != (gitpublish.LeftChange{Path: "b.txt", Reason: gitpublish.LeftOutsideSession}) {
		t.Fatalf("answer = %+v", head)
	}
}

// The Ship dialog reads the same judgment through the API (GET git?ship=1) before the
// ship: what it would commit and, apart, what it would leave out and why.
func TestShipPreviewThroughTheAPIListsBothSides(t *testing.T) {
	f := newShipFolder(t)
	bea := f.session(f.bea, "bea")
	ana := f.session(f.ana, "ana")
	bea.turn("write b.txt", func() { f.write("b.txt", "Bea's\n") })
	ana.turn("write a.txt", func() { f.write("a.txt", "Ana's\n") })

	got := f.h.do(http.MethodGet, ana.base+"/git?ship=1", f.ana.token, f.hdr)
	if got.code != http.StatusOK {
		t.Fatalf("preview = %d %s", got.code, got.raw)
	}
	ship, _ := got.body["ship"].(map[string]any)
	commit, _ := ship["commit"].([]any)
	left, _ := ship["left_out"].([]any)
	if len(commit) != 1 || commit[0] != "a.txt" || len(left) != 1 {
		t.Fatalf("preview = %s", got.raw)
	}
	row, _ := left[0].(map[string]any)
	if row["path"] != "b.txt" || row["reason"] != gitpublish.LeftOutsideSession || row["session_name"] != nil || row["session_run"] != nil {
		t.Fatalf("left out = %v", row)
	}
	// Without ship=1 the Git pane's status is as before: no ship field.
	if plain := f.h.do(http.MethodGet, ana.base+"/git", f.ana.token, f.hdr); plain.code != http.StatusOK || plain.body["ship"] != nil {
		t.Fatalf("plain status = %d %s", plain.code, plain.raw)
	}
	// Reading the preview changed nothing in the folder.
	if got := f.uncommitted(); !slices.Equal(got, []string{"a.txt", "b.txt"}) {
		t.Fatalf("uncommitted after the preview = %v", got)
	}
}

// When nothing the session changed is left to commit, the ship commits nothing and says
// so, with no Git error; the folder's other changes stay where they are.
func TestShipWithNothingOfTheSessionsCommitsNothing(t *testing.T) {
	f := newShipFolder(t)
	bea := f.session(f.bea, "bea")
	ana := f.session(f.ana, "ana")
	bea.turn("write b.txt", func() { f.write("b.txt", "Bea's\n") })
	before := worktreeGitOut(t, f.folder, "rev-parse", "HEAD")

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's change")
	if err != nil {
		t.Fatalf("Ana ships: %v", err)
	}
	if head.Committed || len(head.Paths) != 0 || head.Commit != before || len(head.LeftOut) != 1 || head.LeftOut[0].Path != "b.txt" {
		t.Fatalf("answer = %+v, want no commit and b.txt left out", head)
	}
	if got := f.uncommitted(); !slices.Equal(got, []string{"b.txt"}) {
		t.Fatalf("uncommitted = %v", got)
	}
}

// A path both sessions wrote is left out: the engine holds Ana's version of it, but Ana's
// turn started from Bea's, and committing Ana's would commit Bea's work under Ana's name.
func TestShipLeavesOutAPathBothSessionsWrote(t *testing.T) {
	f := newShipFolder(t)
	bea := f.session(f.bea, "bea")
	ana := f.session(f.ana, "ana")
	bea.turn("start notes.txt", func() { f.write("notes.txt", "Bea's notes\n") })
	ana.turn("rewrite notes.txt, write a.txt", func() {
		f.write("notes.txt", "Bea's notes\nAna's line\n")
		f.write("a.txt", "Ana's\n")
	})

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's change")
	if err != nil {
		t.Fatalf("Ana ships: %v", err)
	}
	if got := f.committed(); !head.Committed || !slices.Equal(got, []string{"a.txt"}) {
		t.Fatalf("commit holds %v (%+v), want only a.txt", got, head)
	}
	if got := f.uncommitted(); !slices.Equal(got, []string{"notes.txt"}) {
		t.Fatalf("uncommitted = %v, want notes.txt", got)
	}
	if f.read("notes.txt") != "Bea's notes\nAna's line\n" {
		t.Fatalf("notes.txt changed: %q", f.read("notes.txt"))
	}
}

// A change made outside Olivares (an editor, a terminal) after the session's turn is not
// the session's: a file the turn wrote and someone edited since is left out with the
// file no turn wrote, and nothing is committed on a guess.
func TestShipLeavesOutAChangeMadeOutsideOlivares(t *testing.T) {
	f := newShipFolder(t)
	ana := f.session(f.ana, "ana")
	ana.turn("write a.txt and b.txt", func() {
		f.write("a.txt", "Ana's\n")
		f.write("b.txt", "Ana's too\n")
	})
	f.write("a.txt", "Ana's\nedited in an editor\n")
	f.write("editor.txt", "made in a terminal\n")

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's change")
	if err != nil {
		t.Fatalf("Ana ships: %v", err)
	}
	if got := f.committed(); !head.Committed || !slices.Equal(got, []string{"b.txt"}) {
		t.Fatalf("commit holds %v (%+v), want only b.txt", got, head)
	}
	for _, l := range head.LeftOut {
		if l.Reason != gitpublish.LeftOutsideSession {
			t.Fatalf("left out %+v, want outside_session", l)
		}
	}
	if got := f.uncommitted(); !slices.Equal(got, []string{"a.txt", "editor.txt"}) || len(head.LeftOut) != 2 {
		t.Fatalf("uncommitted = %v, left out %+v", got, head.LeftOut)
	}
}

// While another session of the folder works during this session's turn, the engine
// cannot tell whose a change is: it is left out. Another person's session is not named;
// one's own other session is.
func TestShipLeavesOutWhatChangedWhileAnotherSessionWorked(t *testing.T) {
	f := newShipFolder(t)
	ana := f.session(f.ana, "ana")
	bea := f.session(f.bea, "bea")
	mine := f.session(f.ana, "ana-docs")
	ana.begin("write a.txt")
	bea.begin("write b.txt")
	f.write("a.txt", "Ana's\n")
	f.write("b.txt", "Bea's\n")
	bea.end()
	ana.end()

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's change")
	if err != nil {
		t.Fatalf("Ana ships: %v", err)
	}
	if head.Committed || len(head.LeftOut) != 2 {
		t.Fatalf("answer = %+v, want nothing committed and both left out", head)
	}
	for _, l := range head.LeftOut {
		if l.Reason != gitpublish.LeftOtherSession || l.SessionName != "" || l.SessionRun != "" {
			t.Fatalf("left out %+v, want other_session with no session named", l)
		}
	}

	// Ana's own other session, working during her turn, is named to her.
	ana.begin("write c.txt")
	mine.begin("write d.txt")
	f.write("c.txt", "Ana's\n")
	mine.end()
	ana.end()
	head, err = f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's change")
	if err != nil {
		t.Fatalf("Ana ships again: %v", err)
	}
	named := false
	for _, l := range head.LeftOut {
		if l.Path == "c.txt" {
			named = l.Reason == gitpublish.LeftOtherSession && l.SessionRun == mine.ref && l.SessionName == "ana-docs"
		}
	}
	if head.Committed || !named {
		t.Fatalf("answer = %+v, want c.txt left out naming Ana's session ana-docs", head)
	}
	if got := f.uncommitted(); !slices.Equal(got, []string{"a.txt", "b.txt", "c.txt"}) {
		t.Fatalf("uncommitted = %v", got)
	}
}
