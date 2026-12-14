// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func previewShipLists(t *testing.T, f *shipFolder, s *shipSession) ([]string, map[string]string) {
	t.Helper()
	resp := f.h.do(http.MethodGet, s.base+"/git?ship=1", s.who.token, f.hdr)
	if resp.code != http.StatusOK {
		t.Fatalf("GET %s/git?ship=1 = %d %s", s.base, resp.code, resp.raw)
	}
	ship, _ := resp.body["ship"].(map[string]any)
	if ship == nil {
		t.Fatalf("missing ship preview in %s", resp.raw)
	}
	rawCommit, _ := ship["commit"].([]any)
	commit := make([]string, 0, len(rawCommit))
	for _, v := range rawCommit {
		commit = append(commit, v.(string))
	}
	rawLeft, _ := ship["left_out"].([]any)
	left := make(map[string]string, len(rawLeft))
	for _, item := range rawLeft {
		m, _ := item.(map[string]any)
		p, _ := m["path"].(string)
		r, _ := m["reason"].(string)
		left[p] = r
	}
	return commit, left
}

// Trailing-zero subsecond timestamps and exact-second boundaries must never cause
// folder_activity SQL text comparisons to drop another person's write or exact-since row.
func TestShipFolderActivityFixedWidthTimestampDoesNotDropTrailingZeroes(t *testing.T) {
	t.Run("trailing_zero_subsecond", func(t *testing.T) {
		f := newShipFolder(t)
		base := time.Now().UTC().Truncate(time.Second).Add(2 * time.Second)
		clk := &testClock{now: base.Add(500000123 * time.Nanosecond)}
		f.m.clock = clk
		ana := f.session(f.ana, "ana")

		ana.begin("write a.txt")
		clk.set(base.Add(550123456 * time.Nanosecond))
		hdr := tenantHdr(f.tenant)
		hdr["If-None-Match"] = "*"
		if w := f.h.do(http.MethodPut, "/v1/m/sessions/workspaces/"+f.wsRef+"/files/raw?path=bea-files.txt", f.bea.token, hdr); w.code >= 300 {
			t.Fatalf("Bea PUT files/raw = %d %s", w.code, w.raw)
		}
		clk.set(base.Add(600123456 * time.Nanosecond))
		f.write("a.txt", "Ana's\n")
		ana.end()

		clk.set(base.Add(time.Second))
		head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's change")
		if err != nil {
			t.Fatalf("Ana ships: %v", err)
		}
		if got := f.committed(); !slices.Equal(got, []string{"a.txt"}) {
			t.Fatalf("committed = %v (head.Paths=%v, head.LeftOut=%+v), want only [a.txt]", got, head.Paths, head.LeftOut)
		}
		found := false
		for _, l := range head.LeftOut {
			if l.Path == "bea-files.txt" && l.Reason == gitpublish.LeftOtherSession && l.SessionName == "" {
				found = true
			}
		}
		if !found {
			t.Fatalf("bea-files.txt not in left_out as unnamed other_session: %+v", head.LeftOut)
		}
	})

	t.Run("exact_second_and_equal_since", func(t *testing.T) {
		f := newShipFolder(t)
		base := time.Now().UTC().Truncate(time.Second).Add(2 * time.Second)
		clk := &testClock{now: base}
		f.m.clock = clk
		ana := f.session(f.ana, "ana")

		// Turn starts at an exact second boundary (.000000000Z), and Bea writes both at
		// ended_at == since and 200ms later within the same second.
		ana.begin("write a.txt")
		hdr := tenantHdr(f.tenant)
		hdr["If-None-Match"] = "*"
		if w := f.h.do(http.MethodPut, "/v1/m/sessions/workspaces/"+f.wsRef+"/files/raw?path=equal-since.txt", f.bea.token, hdr); w.code >= 300 {
			t.Fatalf("Bea PUT equal-since.txt = %d %s", w.code, w.raw)
		}
		clk.set(base.Add(200 * time.Millisecond))
		if w := f.h.do(http.MethodPut, "/v1/m/sessions/workspaces/"+f.wsRef+"/files/raw?path=same-second.txt", f.bea.token, hdr); w.code >= 300 {
			t.Fatalf("Bea PUT same-second.txt = %d %s", w.code, w.raw)
		}
		clk.set(base.Add(400 * time.Millisecond))
		f.write("a.txt", "Ana's\n")
		ana.end()

		clk.set(base.Add(time.Second))
		head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana's change")
		if err != nil {
			t.Fatalf("Ana ships: %v", err)
		}
		if got := f.committed(); !slices.Equal(got, []string{"a.txt"}) {
			t.Fatalf("committed = %v (head.LeftOut=%+v), want only [a.txt]", got, head.LeftOut)
		}
		left := map[string]gitpublish.LeftChange{}
		for _, l := range head.LeftOut {
			left[l.Path] = l
		}
		for _, p := range []string{"equal-since.txt", "same-second.txt"} {
			l, ok := left[p]
			if !ok || l.Reason != gitpublish.LeftOtherSession || l.SessionName != "" {
				t.Fatalf("%s left_out = %+v, want unnamed other_session", p, left)
			}
		}
	})
}

// Directory/file conflicts with left-out HEAD or staged index paths must be excluded in both
// preview and CommitRun so left-out files and staged entries are never deleted or wiped.
func TestShipDFConflictFileToDirectoryKeepsLeftOutAndStaged(t *testing.T) {
	f := newShipFolder(t)
	f.write("foo", "orig\n")
	worktreeGitOut(t, f.folder, "add", "foo")
	worktreeGitOut(t, f.folder, "-c", "user.name=Init", "-c", "user.email=init@ship.test", "commit", "-q", "-m", "add foo")

	// Bea stages a new version of foo and keeps it staged.
	f.write("foo", "bea staged version\n")
	worktreeGitOut(t, f.folder, "add", "foo")
	beaBlob := strings.TrimSpace(worktreeGitOut(t, f.folder, "rev-parse", ":foo"))

	ana := f.session(f.ana, "ana")
	ana.turn("replace foo with foo/bar.txt and write ok.txt", func() {
		if err := os.Remove(filepath.Join(f.folder, "foo")); err != nil {
			t.Fatal(err)
		}
		f.write("foo/bar.txt", "ana\n")
		f.write("ok.txt", "safe\n")
	})

	prevCommit, prevLeft := previewShipLists(t, f, ana)
	if !slices.Equal(prevCommit, []string{"ok.txt"}) {
		t.Fatalf("preview commit = %v, want [ok.txt]", prevCommit)
	}
	if prevLeft["foo"] != gitpublish.LeftOutsideSession || prevLeft["foo/bar.txt"] != gitpublish.LeftOutsideSession {
		t.Fatalf("preview left_out = %+v, want foo and foo/bar.txt as outside_session", prevLeft)
	}

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana ships around staged foo")
	if err != nil {
		t.Fatalf("CommitRun = %v", err)
	}
	if !head.Committed || !slices.Equal(head.Paths, []string{"ok.txt"}) || !slices.Equal(f.committed(), []string{"ok.txt"}) {
		t.Fatalf("head.Paths=%v committed=%v, want [ok.txt]", head.Paths, f.committed())
	}
	if got := strings.TrimSpace(worktreeGitOut(t, f.folder, "cat-file", "-p", "HEAD:foo")); got != "orig" {
		t.Fatalf("HEAD:foo = %q, want orig", got)
	}
	if got := strings.TrimSpace(worktreeGitOut(t, f.folder, "rev-parse", ":foo")); got != beaBlob {
		t.Fatalf("staged :foo = %q, want %q", got, beaBlob)
	}
	gotLeft := map[string]string{}
	for _, l := range head.LeftOut {
		gotLeft[l.Path] = l.Reason
	}
	if gotLeft["foo"] != gitpublish.LeftOutsideSession || gotLeft["foo/bar.txt"] != gitpublish.LeftOutsideSession {
		t.Fatalf("CommitRun left_out = %+v, want foo and foo/bar.txt as outside_session", head.LeftOut)
	}
}

func TestShipDFConflictDirectoryToFileKeepsLeftOutChild(t *testing.T) {
	f := newShipFolder(t)
	f.write("dir/a.txt", "a\n")
	f.write("dir/b.txt", "b\n")
	worktreeGitOut(t, f.folder, "add", "dir/a.txt", "dir/b.txt")
	worktreeGitOut(t, f.folder, "-c", "user.name=Init", "-c", "user.email=init@ship.test", "commit", "-q", "-m", "add dir")

	// Bea edits dir/b.txt outside Ana's turn so dir/b.txt must stay in HEAD.
	f.write("dir/b.txt", "bea edited\n")

	ana := f.session(f.ana, "ana")
	ana.turn("replace dir/ with file dir and write ok.txt", func() {
		if err := os.RemoveAll(filepath.Join(f.folder, "dir")); err != nil {
			t.Fatal(err)
		}
		f.write("dir", "ana file\n")
		f.write("ok.txt", "safe\n")
	})

	prevCommit, prevLeft := previewShipLists(t, f, ana)
	if !slices.Equal(prevCommit, []string{"dir/a.txt", "ok.txt"}) {
		t.Fatalf("preview commit = %v, want [dir/a.txt ok.txt]", prevCommit)
	}
	if prevLeft["dir"] != gitpublish.LeftOutsideSession || prevLeft["dir/b.txt"] != gitpublish.LeftOutsideSession {
		t.Fatalf("preview left_out = %+v, want dir and dir/b.txt as outside_session", prevLeft)
	}

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana ships around dir/b.txt")
	if err != nil {
		t.Fatalf("CommitRun = %v", err)
	}
	if !head.Committed || !slices.Equal(head.Paths, []string{"dir/a.txt", "ok.txt"}) {
		t.Fatalf("head.Paths = %v, want [dir/a.txt ok.txt]", head.Paths)
	}
	if slices.Contains(head.Paths, "dir/b.txt") || slices.Contains(head.Paths, "dir") {
		t.Fatalf("head.Paths must not touch dir or dir/b.txt: %v", head.Paths)
	}
	if got := strings.TrimSpace(worktreeGitOut(t, f.folder, "cat-file", "-p", "HEAD:dir/b.txt")); got != "b" {
		t.Fatalf("HEAD:dir/b.txt = %q, want b", got)
	}
}

// Malformed JSON in folder_activity.paths must fail closed as an unknown-path presence, never
// as an empty known-path list that matches nothing.
func TestShipFolderActivityMalformedPathsFailClosed(t *testing.T) {
	f := newShipFolder(t)
	base := time.Now().UTC().Truncate(time.Second).Add(2 * time.Second)
	clk := &testClock{now: base}
	f.m.clock = clk
	ana := f.session(f.ana, "ana")

	ana.begin("write a.txt")
	clk.advance(50 * time.Millisecond)
	if err := f.m.Data.Mutate(t.Context(), f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(folderActivityKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(t.Context(), model.Record{
			colActivityFolder:  f.folder,
			colActivityPaths:   "not-valid-json",
			colActivityActor:   f.bea.user.Actor(),
			colActivityUser:    f.bea.user.UserID.String(),
			colActivitySource:  "files:write",
			colActivityNode:    engineNode(),
			colActivityBoot:    engineBoot,
			colActivityStarted: model.NewTimestamp(clk.get()).String(),
			colActivityEnded:   model.NewTimestamp(clk.get()).String(),
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	var loaded []folderActivity
	if err := f.m.Data.View(t.Context(), f.tenant, func(sc store.Scope) error {
		var err error
		loaded, err = f.m.folderActivitySince(t.Context(), sc, base)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 1 || loaded[0].Paths != nil {
		t.Fatalf("loaded activities = %+v, want 1 activity with nil Paths", loaded)
	}

	clk.advance(50 * time.Millisecond)
	f.write("a.txt", "Ana's\n")
	ana.end()

	clk.advance(time.Second)
	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana ships during malformed activity")
	if err != nil {
		t.Fatalf("CommitRun = %v", err)
	}
	if head.Committed || len(head.LeftOut) != 1 || head.LeftOut[0].Path != "a.txt" || head.LeftOut[0].Reason != gitpublish.LeftOtherPerson {
		t.Fatalf("head = %+v, want a.txt left out as other_person", head)
	}
}

// Files writes through an internal symlink directory record the resolved path so Ship leaves
// the tracked target file out instead of committing another person's write.
func TestShipFilesWriteThroughInternalSymlinkLeavesOut(t *testing.T) {
	f := newShipFolder(t)
	if err := os.MkdirAll(filepath.Join(f.folder, "realdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("realdir", filepath.Join(f.folder, "link")); err != nil {
		t.Fatal(err)
	}
	worktreeGitOut(t, f.folder, "add", "link")
	worktreeGitOut(t, f.folder, "commit", "-q", "-m", "add internal symlink")

	ana := f.session(f.ana, "ana")
	ana.begin("write a.txt")
	hdr := tenantHdr(f.tenant)
	hdr["If-None-Match"] = "*"
	if w := f.h.do(http.MethodPut, "/v1/m/sessions/workspaces/"+f.wsRef+"/files/raw?path=link/b.txt", f.bea.token, hdr); w.code >= 300 {
		t.Fatalf("Bea PUT link/b.txt = %d %s", w.code, w.raw)
	}
	f.write("a.txt", "Ana's\n")
	ana.end()

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ana ships beside symlink write")
	if err != nil {
		t.Fatalf("CommitRun = %v", err)
	}
	if !head.Committed || !slices.Equal(f.committed(), []string{"a.txt"}) {
		t.Fatalf("committed = %v (head.LeftOut=%+v), want only [a.txt]", f.committed(), head.LeftOut)
	}
	found := false
	for _, l := range head.LeftOut {
		if l.Path == "realdir/b.txt" && l.Reason == gitpublish.LeftOtherSession {
			found = true
		}
	}
	if !found {
		t.Fatalf("realdir/b.txt not left out as other_session: %+v", head.LeftOut)
	}
}

// Symlinks (mode 120000) must never pass through Git text/eol/ident attribute filters.
func TestShipSymlinkExemptFromAttributeConversions(t *testing.T) {
	f := newShipFolder(t)
	f.write(".gitattributes", "* text=auto eol=crlf\n* ident\n")
	worktreeGitOut(t, f.folder, "add", ".gitattributes")
	worktreeGitOut(t, f.folder, "commit", "-q", "-m", "attributes")

	const target = "dir-$Id$\r-target"
	ana := f.session(f.ana, "ana")
	ana.turn("create symlink and crlf note", func() {
		if err := os.Symlink(target, filepath.Join(f.folder, "sym")); err != nil {
			t.Fatal(err)
		}
		f.write("note.txt", "one\r\ntwo\r\n")
	})

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Ship symlink and note")
	if err != nil {
		t.Fatalf("CommitRun = %v", err)
	}
	if !head.Committed || !slices.Equal(f.committed(), []string{"note.txt", "sym"}) {
		t.Fatalf("committed = %v (%+v), want [note.txt sym]", f.committed(), head)
	}
	if ls := worktreeGitOut(t, f.folder, "ls-tree", "HEAD", "--", "sym"); !strings.HasPrefix(ls, "120000 ") {
		t.Fatalf("ls-tree HEAD sym = %q, want 120000", ls)
	}
	if got := worktreeGitOut(t, f.folder, "cat-file", "-p", "HEAD:sym"); got != target {
		t.Fatalf("HEAD:sym = %q, want exact target %q", got, target)
	}
	if got := worktreeGitOut(t, f.folder, "cat-file", "-p", "HEAD:note.txt"); got != "one\ntwo" {
		t.Fatalf("HEAD:note.txt = %q, want LF-normalized", got)
	}
	if st := worktreeGitOut(t, f.folder, "status", "--porcelain"); st != "" {
		t.Fatalf("status = %q, want clean", st)
	}
}

// Invoking resolve-with-agent dispatches a turn to the session rather than modifying the
// work tree directly, so it must not create a worktree activity window that blocks that turn.
func TestShipResolveWithAgentDoesNotSelfBlock(t *testing.T) {
	if worktreeGitOp("resolve-with-agent") {
		t.Fatal("worktreeGitOp(\"resolve-with-agent\") = true, want false")
	}
	if !worktreeGitOp("checkout") {
		t.Fatal("worktreeGitOp(\"checkout\") = false, want true")
	}
	f := newShipFolder(t)
	ana := f.session(f.ana, "ana")
	if err := f.m.sealWorkspaceMutation(t.Context(), f.tenant, wsMutationInput{
		workspaceID:  ana.workspace,
		workspaceRef: f.wsRef,
		folder:       f.folder,
		op:           "git-resolve-with-agent",
		path:         ana.ref,
		actor:        f.ana.user.Actor(),
		actorKind:    f.ana.user.ActorKind(),
	}); err != nil {
		t.Fatal(err)
	}
	ana.turn("resolve conflict in a.txt", func() { f.write("a.txt", "resolved\n") })

	head, err := f.m.CommitRun(t.Context(), f.ana.user, f.tenant, ana.workspace, ana.ref, "Commit resolved change")
	if err != nil {
		t.Fatalf("CommitRun = %v", err)
	}
	if !head.Committed || !slices.Equal(f.committed(), []string{"a.txt"}) {
		t.Fatalf("committed = %v (head.LeftOut=%+v), want [a.txt]", f.committed(), head.LeftOut)
	}
}
