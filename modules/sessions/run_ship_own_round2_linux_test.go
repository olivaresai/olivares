// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

func (f *shipFolder) sessionIn(who shipPerson, name, wsRef string) *shipSession {
	f.t.Helper()
	f.fr.mu.Lock()
	f.fr.initSID = "ship-" + name
	f.fr.mu.Unlock()
	created := f.h.doJSON(http.MethodPost, "/v1/m/sessions/runs", who.token, map[string]any{
		"provider_profile_ref": ensureRuntimeTestProfileRef(f.t, f.m, f.tenant), "transport": "stream-json", "permission_mode": "default",
		"isolation": "native", "workspace_ref": wsRef, "name": name,
	}, f.hdr)
	ref, _ := created.body["run_ref"].(string)
	ws, _ := created.body["authz_workspace_id"].(string)
	if created.code != http.StatusCreated || ref == "" || ws == "" {
		f.t.Fatalf("create %s = %d %s", name, created.code, created.raw)
	}
	return &shipSession{f: f, who: who, ref: ref, base: "/v1/m/sessions/runs/" + ref, workspace: model.ID(ws), proc: f.fr.lastProc()}
}

func (f *shipFolder) remoteSession(who shipPerson, name string) *shipSession {
	f.t.Helper()
	f.fr.mu.Lock()
	f.fr.initSID = "ship-rc-" + name
	f.fr.mu.Unlock()
	created := f.h.doJSON(http.MethodPost, "/v1/m/sessions/runs", who.token, map[string]any{
		"provider_profile_ref": ensureRuntimeTestProfileRef(f.t, f.m, f.tenant), "transport": string(TransportRemoteControl), "permission_mode": "default",
		"isolation": "native", "workspace_ref": f.wsRef, "name": name,
	}, f.hdr)
	ref, _ := created.body["run_ref"].(string)
	ws, _ := created.body["authz_workspace_id"].(string)
	if created.code != http.StatusCreated || ref == "" || ws == "" {
		f.t.Fatalf("create remote %s = %d %s", name, created.code, created.raw)
	}
	return &shipSession{f: f, who: who, ref: ref, base: "/v1/m/sessions/runs/" + ref, workspace: model.ID(ws), proc: f.fr.lastProc()}
}

// B1 (known-path writes): another person's Files write during Ana's turn is left out as
// other_session (unnamed); Ana's own Files write during her turn is left out as outside_session.
func TestShipRound2B1FilesRouteWritesDuringTurn(t *testing.T) {
	f := newShipFolder(t)
	ana := f.session(f.ana, "ana")
	ana.begin("write a.txt")
	hdr := tenantHdr(f.tenant)
	hdr["If-None-Match"] = "*"
	if w := f.h.do(http.MethodPut, "/v1/m/sessions/workspaces/"+f.wsRef+"/files/raw?path=bea-files.txt", f.bea.token, hdr); w.code >= 300 {
		t.Fatalf("Bea PUT files/raw = %d %s", w.code, w.raw)
	}
	if w := f.h.do(http.MethodPut, "/v1/m/sessions/workspaces/"+f.wsRef+"/files/raw?path=ana-files.txt", f.ana.token, hdr); w.code >= 300 {
		t.Fatalf("Ana PUT files/raw = %d %s", w.code, w.raw)
	}
	f.write("a.txt", "Ana's\n")
	ana.end()

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's change")
	if err != nil {
		t.Fatalf("Ana ships: %v", err)
	}
	if got := f.committed(); !slices.Equal(got, []string{"a.txt"}) {
		t.Fatalf("committed = %v, want only a.txt", got)
	}
	byPath := map[string]gitpublish.LeftChange{}
	for _, l := range head.LeftOut {
		byPath[l.Path] = l
	}
	if l := byPath["bea-files.txt"]; l.Reason != gitpublish.LeftOtherSession || l.SessionName != "" || l.SessionRun != "" {
		t.Fatalf("bea-files.txt = %+v, want unnamed other_session", l)
	}
	if l := byPath["ana-files.txt"]; l.Reason != gitpublish.LeftOutsideSession {
		t.Fatalf("ana-files.txt = %+v, want outside_session", l)
	}
}

// B1 (terminal & SFTP presences): another person's open terminal or SFTP connection during
// Ana's turn leaves that turn's paths out as other_person (unnamed); the shipper's own open
// terminal changes nothing (works both with one person and with two).
func TestShipRound2B1TerminalAndSFTPPresence(t *testing.T) {
	f := newShipFolder(t)
	ana := f.session(f.ana, "ana")

	// Ana's own open terminal during her turn changes nothing: a.txt ships cleanly.
	if err := f.m.recordFolderActivity(t.Context(), f.tenant, folderActivity{
		Folder: f.folder, Actor: f.ana.user.Actor(), User: f.ana.user.UserID, Source: "terminal:ana-term-1", Started: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	ana.turn("write a.txt with own terminal open", func() { f.write("a.txt", "Ana's\n") })
	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana with own terminal")
	if err != nil {
		t.Fatalf("Ana ships with own terminal: %v", err)
	}
	if !head.Committed || !slices.Equal(f.committed(), []string{"a.txt"}) {
		t.Fatalf("with own terminal open: committed=%v head=%+v, want a.txt", f.committed(), head)
	}

	// Bea's open terminal during Ana's turn makes that turn's paths unprovable (other_person).
	if err := f.m.recordFolderActivity(t.Context(), f.tenant, folderActivity{
		Folder: f.folder, Actor: f.bea.user.Actor(), User: f.bea.user.UserID, Source: "terminal:bea-term-1", Started: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	ana.turn("write b.txt while Bea has terminal", func() { f.write("b.txt", "during Bea's terminal\n") })
	head, err = f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana during Bea terminal")
	if err != nil {
		t.Fatalf("Ana ships during Bea terminal: %v", err)
	}
	if head.Committed || len(head.LeftOut) != 1 || head.LeftOut[0].Path != "b.txt" ||
		head.LeftOut[0].Reason != gitpublish.LeftOtherPerson || head.LeftOut[0].SessionName != "" {
		t.Fatalf("during Bea's terminal: head=%+v, want b.txt left out as unnamed other_person", head)
	}
	if err := f.m.endFolderActivity(t.Context(), f.tenant, "terminal:bea-term-1"); err != nil {
		t.Fatal(err)
	}

	// Bea's open writable SFTP connection during Ana's next turn also leaves it out as other_person.
	if err := f.m.recordFolderActivity(t.Context(), f.tenant, folderActivity{
		Folder: f.folder, Actor: f.bea.user.Actor(), User: f.bea.user.UserID, Source: "sftp:bea-sftp-1", Started: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	ana.turn("write c.txt while Bea has SFTP", func() { f.write("c.txt", "during Bea's SFTP\n") })
	head, err = f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana during Bea SFTP")
	if err != nil {
		t.Fatalf("Ana ships during Bea SFTP: %v", err)
	}
	if head.Committed {
		t.Fatalf("committed during Bea's SFTP: %+v", head)
	}
	foundC := false
	for _, l := range head.LeftOut {
		if l.Path == "c.txt" && l.Reason == gitpublish.LeftOtherPerson && l.SessionName == "" {
			foundC = true
		}
	}
	if !foundC {
		t.Fatalf("left_out = %+v, want c.txt as other_person", head.LeftOut)
	}
	if err := f.m.endFolderActivity(t.Context(), f.tenant, "sftp:bea-sftp-1"); err != nil {
		t.Fatal(err)
	}

	// After Bea closes both, a new turn by Ana (still with Ana's own terminal open) ships cleanly.
	time.Sleep(5 * time.Millisecond)
	ana.turn("write d.txt after Bea closed", func() { f.write("d.txt", "Ana after Bea\n") })
	head, err = f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana after Bea closed")
	if err != nil {
		t.Fatalf("Ana ships after Bea closed: %v", err)
	}
	if !head.Committed || !slices.Equal(f.committed(), []string{"d.txt"}) {
		t.Fatalf("after Bea closed: committed=%v head=%+v, want d.txt", f.committed(), head)
	}
}

// B2 (overlapping folders): Bea registers a nested folder inside Ana's; Bea's session and
// Bea's Files write inside that nested folder are both seen by Ana's ship.
func TestShipRound2B2NestedRegisteredFolderSessionAndFiles(t *testing.T) {
	f := newShipFolder(t)
	sub := filepath.Join(f.folder, "web")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	wr := f.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", f.bea.token, map[string]any{"root_path": sub, "name": "web"}, f.hdr)
	subRef, _ := wr.body["workspace_ref"].(string)
	if wr.code != http.StatusCreated || subRef == "" {
		t.Fatalf("Bea registers nested folder = %d %s", wr.code, wr.raw)
	}
	ana := f.session(f.ana, "ana")
	bea := f.sessionIn(f.bea, "bea-web", subRef)
	ana.begin("write a.txt")
	bea.begin("write web/b.txt")
	f.write("web/b.txt", "Bea's\n")
	f.write("a.txt", "Ana's\n")
	bea.end()
	ana.end()

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's change")
	if err != nil {
		t.Fatalf("Ana ships: %v", err)
	}
	if head.Committed || slices.Contains(f.committed(), "web/b.txt") {
		t.Fatalf("nested session overlap not caught: committed=%v head=%+v", f.committed(), head)
	}

	// Next turn: Bea writes web/c.txt via the nested folder's Files route during Ana's turn.
	time.Sleep(5 * time.Millisecond)
	ana.begin("write d.txt")
	hdr := tenantHdr(f.tenant)
	hdr["If-None-Match"] = "*"
	if w := f.h.do(http.MethodPut, "/v1/m/sessions/workspaces/"+subRef+"/files/raw?path=c.txt", f.bea.token, hdr); w.code >= 300 {
		t.Fatalf("Bea nested PUT files/raw = %d %s", w.code, w.raw)
	}
	f.write("d.txt", "Ana's d\n")
	ana.end()

	head, err = f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's d")
	if err != nil {
		t.Fatalf("Ana ships d.txt: %v", err)
	}
	if !head.Committed || !slices.Equal(f.committed(), []string{"d.txt"}) {
		t.Fatalf("nested Files write: committed=%v head=%+v, want only d.txt", f.committed(), head)
	}
	foundWebC := false
	for _, l := range head.LeftOut {
		if l.Path == "web/c.txt" && l.Reason == gitpublish.LeftOtherSession && l.SessionName == "" {
			foundWebC = true
		}
	}
	if !foundWebC {
		t.Fatalf("left_out = %+v, want web/c.txt as unnamed other_session", head.LeftOut)
	}
}

// B3: another person's staged-only version of notes.md is never overwritten when Ana's turn
// edits notes.md; index and work tree remain untouched.
func TestShipRound2B3StagedOnlyVersionNeverOverwritten(t *testing.T) {
	f := newShipFolder(t)
	f.write("notes.md", "one\n")
	worktreeGitOut(t, f.folder, "add", "notes.md")
	worktreeGitOut(t, f.folder, "commit", "-q", "-m", "notes")
	ana := f.session(f.ana, "ana")
	f.write("notes.md", "one\nBea's staged line\n")
	worktreeGitOut(t, f.folder, "add", "notes.md")
	f.write("notes.md", "one\n")
	stagedBefore := worktreeGitOut(t, f.folder, "ls-files", "-s", "--", "notes.md")
	ana.turn("change notes.md and a.txt", func() {
		f.write("notes.md", "one\nAna's line\n")
		f.write("a.txt", "Ana's file\n")
	})

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's change")
	if err != nil {
		t.Fatalf("Ana ships: %v", err)
	}
	stagedAfter := worktreeGitOut(t, f.folder, "ls-files", "-s", "--", "notes.md")
	if stagedAfter != stagedBefore {
		t.Fatalf("Bea's staged index entry changed:\nbefore: %s\nafter:  %s", stagedBefore, stagedAfter)
	}
	if !head.Committed || !slices.Equal(f.committed(), []string{"a.txt"}) {
		t.Fatalf("committed = %v, want only a.txt", f.committed())
	}
	if len(head.LeftOut) != 1 || head.LeftOut[0].Path != "notes.md" || head.LeftOut[0].Reason != gitpublish.LeftOutsideSession {
		t.Fatalf("left_out = %+v, want notes.md as outside_session", head.LeftOut)
	}
}

// B4: the commit holds the judged snapshot entries byte for byte, never what a concurrent
// writer puts in the work tree between any two steps of CommitRun.
func TestShipRound2B4WriterBetweenEveryTwoSteps(t *testing.T) {
	for _, stepName := range []string{"after-judge", "after-begin-write", "after-build-spec"} {
		t.Run(stepName, func(t *testing.T) {
			f := newShipFolder(t)
			ana := f.session(f.ana, "ana")
			ana.turn("write a.txt", func() { f.write("a.txt", "Ana's judged bytes\n") })
			f.m.rt.shipStep = func(step string) {
				if step == stepName {
					f.write("a.txt", "Ana's judged bytes\nBea's late write at "+stepName+"\n")
				}
			}
			t.Cleanup(func() { f.m.rt.shipStep = nil })

			head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's change")
			if err != nil {
				t.Fatalf("Ana ships (%s): %v", stepName, err)
			}
			if !head.Committed || !slices.Equal(f.committed(), []string{"a.txt"}) {
				t.Fatalf("committed = %v (%+v)", f.committed(), head)
			}
			if got := worktreeGitOut(t, f.folder, "show", "HEAD:a.txt"); got != "Ana's judged bytes" {
				t.Fatalf("HEAD:a.txt = %q, want Ana's judged bytes only", got)
			}
			// The late write stays in the work tree and shows as an uncommitted modification.
			if got := f.read("a.txt"); !strings.Contains(got, "Bea's late write") {
				t.Fatalf("work tree lost late write: %q", got)
			}
			if st := worktreeGitOut(t, f.folder, "status", "--porcelain", "--", "a.txt"); !strings.HasPrefix(st, " M ") && !strings.HasPrefix(st, "M ") {
				t.Fatalf("status after late write = %q, want modified", st)
			}
		})
	}
}

// N3: a file turned into a directory ships cleanly while another person's file in that
// directory stays untracked.
func TestShipRound2N3FileTurnedIntoDirectory(t *testing.T) {
	f := newShipFolder(t)
	f.write("build", "a file\n")
	worktreeGitOut(t, f.folder, "add", "build")
	worktreeGitOut(t, f.folder, "commit", "-q", "-m", "build file")
	ana := f.session(f.ana, "ana")
	ana.turn("make build a directory", func() {
		if err := os.Remove(filepath.Join(f.folder, "build")); err != nil {
			t.Fatal(err)
		}
		f.write("build/a.js", "Ana's\n")
	})
	f.write("build/b.js", "Bea's\n")

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Replace build file with dir")
	if err != nil {
		t.Fatalf("Ana ships: %v", err)
	}
	if !head.Committed || len(head.LeftOut) != 1 || head.LeftOut[0].Path != "build/b.js" {
		t.Fatalf("head = %+v, want committed with build/b.js left out", head)
	}
	if got := f.committed(); !slices.Equal(got, []string{"build", "build/a.js"}) {
		t.Fatalf("committed = %v, want [build build/a.js]", got)
	}
	if got := f.uncommitted(); !slices.Equal(got, []string{"build/b.js"}) {
		t.Fatalf("uncommitted = %v, want [build/b.js]", got)
	}
}

// N4: a remote-control session ships its work using its launch-to-ship windows; a
// pre-1.0.2 remote-control session with no windows lists paths as unknown; an incomplete
// earlier turn causes a later-touched path without a clean chain to report unknown.
func TestShipRound2N4RemoteControlAndUnknownReasons(t *testing.T) {
	f := newShipFolder(t)
	rc := f.remoteSession(f.ana, "rc-ana")
	f.write("rc1.txt", "first remote change\n")

	// Preview while live sees rc1.txt as ready to commit.
	prev := f.h.do(http.MethodGet, rc.base+"/git?ship=1", f.ana.token, f.hdr)
	if prev.code != http.StatusOK {
		t.Fatalf("rc preview = %d %s", prev.code, prev.raw)
	}
	ship, _ := prev.body["ship"].(map[string]any)
	commitList, _ := ship["commit"].([]any)
	if len(commitList) != 1 || commitList[0] != "rc1.txt" {
		t.Fatalf("rc preview commit = %v, want [rc1.txt]", commitList)
	}

	// Ship while live commits rc1.txt and advances the window.
	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, rc.workspace, rc.ref, "RC ship 1")
	if err != nil {
		t.Fatalf("RC ship 1: %v", err)
	}
	if !head.Committed || !slices.Equal(f.committed(), []string{"rc1.txt"}) {
		t.Fatalf("RC ship 1 committed=%v head=%+v", f.committed(), head)
	}

	// Second change, then stop, then ship: closes window cleanly and commits rc2.txt.
	f.write("rc2.txt", "second remote change\n")
	if r := f.h.doJSON(http.MethodPost, rc.base+"/stop", f.ana.token, map[string]any{}, f.hdr); r.code >= 300 {
		t.Fatalf("stop rc = %d %s", r.code, r.raw)
	}
	head, err = f.m.CommitRun(t.Context(), f.ana.user, f.tenant, rc.workspace, rc.ref, "RC ship 2")
	if err != nil {
		t.Fatalf("RC ship 2: %v", err)
	}
	if !head.Committed || !slices.Equal(f.committed(), []string{"rc2.txt"}) {
		t.Fatalf("RC ship 2 committed=%v head=%+v", f.committed(), head)
	}

	// Pre-1.0.2 remote-control session (no windows.json): paths are unknown.
	rcOld := f.remoteSession(f.ana, "rc-old")
	dirOld, err := f.m.checkpointRunDir(f.tenant, rcOld.ref)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dirOld, shipWindowsFile))
	f.write("legacy.txt", "legacy\n")
	head, err = f.m.CommitRun(t.Context(), f.ana.user, f.tenant, rcOld.workspace, rcOld.ref, "Legacy RC")
	if err != nil {
		t.Fatalf("Legacy RC ship: %v", err)
	}
	if head.Committed || len(head.LeftOut) != 1 || head.LeftOut[0].Path != "legacy.txt" || head.LeftOut[0].Reason != gitpublish.LeftUnknown {
		t.Fatalf("legacy RC = %+v, want legacy.txt unknown", head)
	}
	_ = os.Remove(filepath.Join(f.folder, "legacy.txt"))

	// N4 wrong-reason fix: pre-1.0.2 incomplete turn + complete 1.0.2 turn on same file -> unknown.
	ana := f.session(f.ana, "ana-upgrade")
	// Turn 1 writes evolved.txt; then strip Left/LeftAt to represent a pre-1.0.2 turn record.
	ana.turn("create evolved.txt", func() { f.write("evolved.txt", "from turn 1\n") })
	dir, err := f.m.checkpointRunDir(f.tenant, ana.ref)
	if err != nil {
		t.Fatal(err)
	}
	turns, err := readCheckpointTurns(dir)
	if err != nil || len(turns) != 1 {
		t.Fatalf("read turns = %v (%d)", err, len(turns))
	}
	turns[0].Left = ""
	turns[0].LeftAt = ""
	if err := writeCheckpointTurns(dir, turns); err != nil {
		t.Fatal(err)
	}
	// Turn 2 (1.0.2): edits evolved.txt again, complete.
	ana.turn("edit evolved.txt", func() { f.write("evolved.txt", "from turn 1\nand turn 2\n") })
	head, err = f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Upgraded session")
	if err != nil {
		t.Fatalf("upgraded ship: %v", err)
	}
	if head.Committed || len(head.LeftOut) != 1 || head.LeftOut[0].Path != "evolved.txt" || head.LeftOut[0].Reason != gitpublish.LeftUnknown {
		t.Fatalf("upgraded session = %+v, want evolved.txt as unknown (not outside_session)", head)
	}
}

// N5: another person's untracked nested repository does not refuse Ana's ship of a.txt.
func TestShipRound2N5OtherPersonsNestedRepoDoesNotRefuse(t *testing.T) {
	f := newShipFolder(t)
	nested := filepath.Join(f.folder, "bea-subrepo")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	worktreeGitOut(t, nested, "init", "-q", "-b", "main")
	fixtureWrite(t, nested, "x.txt", "x\n")
	worktreeGitOut(t, nested, "add", "x.txt")
	worktreeGitOut(t, nested, "commit", "-q", "-m", "init")

	ana := f.session(f.ana, "ana")
	ana.turn("write a.txt", func() { f.write("a.txt", "Ana's\n") })
	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana ships beside nested repo")
	if err != nil {
		t.Fatalf("Ana ship refused because of Bea's nested repo: %v", err)
	}
	if !head.Committed || !slices.Equal(f.committed(), []string{"a.txt"}) {
		t.Fatalf("committed = %v, want only a.txt", f.committed())
	}
}

// N7: preview rejects a reader who is not the session's person, and never blocks on
// checkpointLockKey (the lock turns need).
func TestShipRound2N7PreviewAuthAndLockFree(t *testing.T) {
	f := newShipFolder(t)
	ana := f.session(f.ana, "ana")
	ana.turn("write a.txt", func() { f.write("a.txt", "Ana's\n") })

	// Bea cannot trigger a ship preview of Ana's session (concealed 404 or refused 403).
	if resp := f.h.do(http.MethodGet, ana.base+"/git?ship=1", f.bea.token, f.hdr); resp.code != http.StatusForbidden && resp.code != http.StatusNotFound {
		t.Fatalf("Bea preview of Ana's session = %d %s, want 403 or 404", resp.code, resp.raw)
	}

	// Hold checkpointLockKey (as an active turn does) and verify Ana's preview completes without blocking.
	release, err := f.m.rt.lockRunContext(t.Context(), checkpointLockKey(f.tenant, ana.ref))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	done := make(chan int, 1)
	go func() {
		resp := f.h.do(http.MethodGet, ana.base+"/git?ship=1", f.ana.token, f.hdr)
		done <- resp.code
	}()
	select {
	case code := <-done:
		if code != http.StatusOK {
			t.Fatalf("preview while checkpoint lock held = %d, want 200", code)
		}
	case <-time.After(180 * time.Second):
		t.Fatal("ship preview blocked on checkpointLockKey")
	}
}

// N10: a repository with eol=crlf ships this session's work with Git's conversion applied.
func TestShipRound2N10EOLCRLFConversion(t *testing.T) {
	f := newShipFolder(t)
	f.write(".gitattributes", "*.txt text eol=crlf\n")
	worktreeGitOut(t, f.folder, "add", ".gitattributes")
	worktreeGitOut(t, f.folder, "commit", "-q", "-m", "gitattributes")
	ana := f.session(f.ana, "ana")
	ana.turn("write crlf.txt", func() { f.write("crlf.txt", "line1\r\nline2\r\n") })

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "CRLF file")
	if err != nil {
		t.Fatalf("CRLF ship: %v", err)
	}
	if !head.Committed || !slices.Equal(f.committed(), []string{"crlf.txt"}) {
		t.Fatalf("committed = %v (%+v), want crlf.txt", f.committed(), head)
	}
	if got := worktreeGitOut(t, f.folder, "cat-file", "-p", "HEAD:crlf.txt"); got != "line1\nline2" {
		t.Fatalf("HEAD:crlf.txt = %q, want LF-normalized", got)
	}
	if got := worktreeGitOut(t, f.folder, "status", "--porcelain"); got != "" {
		t.Fatalf("status after CRLF ship = %q, want clean", got)
	}
}

// Push preview: recorded ship commits distinguish this session's commits from other commits
// already on the branch, and another person's author name is never exposed.
func TestShipRound2PushPreviewAndAuthorPrivacy(t *testing.T) {
	seen := recordGitStarts(t)
	f := newShipFolder(t)
	worktreeGitOut(t, f.folder, "checkout", "-q", "-b", "olivares/push-preview")
	ana := f.session(f.ana, "ana")

	// Bea makes a commit on the branch (not by Ana's session).
	f.write("bea-committed.txt", "Bea's commit\n")
	worktreeGitOut(t, f.folder, "add", "bea-committed.txt")
	worktreeGitOut(t, f.folder, "-c", "user.name=Bea Ortiz", "-c", "user.email=bea@ship.test", "commit", "-q", "-m", "Bea's branch commit")

	// Ana's session ships one commit (recorded in sessions_run_ship_commits).
	// Also verify every checkpoint git started during CommitRun (including cat-file --batch)
	// enters confine.CheckpointGitDomain for SELinux enforcing hosts.
	ana.turn("write a1.txt", func() { f.write("a1.txt", "Ana 1\n") })
	if _, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's first ship"); err != nil {
		t.Fatal(err)
	}
	sawCatFile := false
	for _, g := range seen() {
		if g.under(f.m.rt.checkpointRoot) {
			if g.domain != confine.CheckpointGitDomain {
				t.Fatalf("checkpoint git %q started in domain %q, want %s", g.args, g.domain, confine.CheckpointGitDomain)
			}
			if slices.Contains(g.args, "cat-file") {
				sawCatFile = true
			}
		}
	}
	if !sawCatFile {
		t.Fatalf("expected CommitRun to read judged blobs through checkpoint cat-file --batch")
	}

	// Ana makes a second change, not yet shipped.
	ana.turn("write a2.txt", func() { f.write("a2.txt", "Ana 2\n") })
	prev := f.h.do(http.MethodGet, ana.base+"/git?ship=1&base=main", f.ana.token, f.hdr)
	if prev.code != http.StatusOK {
		t.Fatalf("preview = %d %s", prev.code, prev.raw)
	}
	ship, _ := prev.body["ship"].(map[string]any)
	push, _ := ship["push"].(map[string]any)
	if push == nil || int(push["ahead"].(float64)) != 2 || int(push["other_commits"].(float64)) != 1 {
		t.Fatalf("push preview = %v, want ahead=2 other_commits=1", push)
	}
	commits, _ := push["commits"].([]any)
	if len(commits) != 2 {
		t.Fatalf("commits = %v", commits)
	}
	// Newest commit is Ana's recorded ship commit.
	c0, _ := commits[0].(map[string]any)
	if c0["by_this_session"] != true || c0["yours"] != true || c0["author"] != "Ana Lima" {
		t.Fatalf("commit[0] = %v, want Ana's own recorded commit", c0)
	}
	// Older commit is Bea's: not by this session, and Bea is NEVER named.
	c1, _ := commits[1].(map[string]any)
	if c1["by_this_session"] != false || c1["yours"] != nil || c1["author"] != nil || strings.Contains(fmt.Sprint(c1), "Bea Ortiz") {
		t.Fatalf("commit[1] = %v, want unnamed commit by another person", c1)
	}
}
