// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// A turn's checkpoint is never skipped on a loaded host: a snapshot that passes
// checkpointDeadline goes on after the message, the turn is listed at once as delayed, and
// it becomes an ordinary turn when the snapshot completes. A rewind refuses it until then,
// and a delayed snapshot that cannot say how the folder was at the message is listed as
// failed, never served as if it were exact.
//
// The slow step is injected (checkpointStep), not load: the message's snapshot waits, past
// the deadline, at one step: before it reads the files ("read"), before it judges one
// directory of the folder ("dir", by its path), or between a directory's listing and the
// stat of its names ("list", by the directory's path, "." for the root), or before the
// folder is held ("hold").

// slowSnapshots makes each message's snapshot wait at the step stage (of the directory
// name, for "dir") while hold is set, until release lets it go on.
func (n *checkpointNode) slowSnapshots(stage, name string) (hold func(), release func()) {
	var held atomic.Bool
	gate := make(chan struct{})
	n.m.rt.checkpointStep = func(gotStage, gotName string) {
		if gotStage == stage && gotName == name && held.Load() {
			<-gate
		}
	}
	return func() { held.Store(true) }, func() { held.Store(false); close(gate) }
}

// aged waits until every path of the folder was last changed (its ctime) longer ago than
// the snapshot's racy window: a delayed snapshot trusts only what last changed that far
// before the message.
func (n *checkpointNode) aged() {
	n.t.Helper()
	var last time.Time
	err := filepath.WalkDir(n.b, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if changed, ok := stampChangeTime(fileChangeStamp(info)); ok && changed.After(last) {
			last = changed
		}
		return nil
	})
	if err != nil {
		n.t.Fatal(err)
	}
	if wait := time.Until(last.Add(checkpointRacyWindow + 200*time.Millisecond)); wait > 0 {
		time.Sleep(wait)
	}
}

// noCache drops what the last snapshot read, so the next one reads every file itself.
func (n *checkpointNode) noCache() {
	n.t.Helper()
	n.checkpointIdle()
	dir, err := n.m.checkpointRunDir(n.tenant, n.ref)
	if err != nil {
		n.t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, checkpointCacheFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		n.t.Fatal(err)
	}
}

// write puts text at rel in the folder, making its directories.
func (n *checkpointNode) write(rel, text string) {
	n.t.Helper()
	full := filepath.Join(n.b, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		n.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o600); err != nil {
		n.t.Fatal(err)
	}
}

// fork asks for a fork of the session at turn, as its launcher does, and returns the error
// code it is refused with ("" when it is not).
func (n *checkpointNode) fork(turn int) string {
	n.t.Helper()
	ctx := context.Background()
	rec, err := n.m.loadRun(ctx, n.tenant, n.ref)
	if err != nil {
		n.t.Fatal(err)
	}
	launcher, err := model.ParseID(rec.String(colRunLauncherUserID))
	if err != nil {
		n.t.Fatalf("the run names no launcher: %v", err)
	}
	_, err = n.m.forkCheckpoint(ctx, n.tenant, CreateRunParams{WorkspaceRef: rec.String(colWorkspaceRef),
		FromCheckpoint: &RunCheckpointRef{Run: n.ref, Turn: turn}, queuedCredential: launchCredential(launcher)})
	var coded *codedRunErr
	if errors.As(err, &coded) {
		return coded.code
	}
	if err != nil {
		n.t.Fatalf("fork at turn %d = %v, want a coded refusal or none", turn, err)
	}
	return ""
}

// delayedThenEnded waits for turn seq's delayed checkpoint to end and returns its state.
func (n *checkpointNode) delayedThenEnded(seq int) string {
	n.t.Helper()
	waitFor(n.t, "the delayed checkpoint ended", func() bool { return n.turnState(seq) != "delayed" })
	return n.turnState(seq)
}

// checkpointTurns lists the session's turns as the route answers them.
func (n *checkpointNode) checkpointTurns() []map[string]any {
	n.t.Helper()
	list := n.h.do(http.MethodGet, n.base+"/checkpoints", n.admin, n.hdr)
	if list.code != http.StatusOK {
		n.t.Fatalf("checkpoints = %d %.300s", list.code, list.raw)
	}
	raw, _ := list.body["turns"].([]any)
	turns := make([]map[string]any, 0, len(raw))
	for _, t := range raw {
		turns = append(turns, t.(map[string]any))
	}
	return turns
}

// turnState is what the list says of turn seq's checkpoint.
func (n *checkpointNode) turnState(seq int) string {
	n.t.Helper()
	for _, t := range n.checkpointTurns() {
		if t["seq"] == float64(seq) {
			state, _ := t["checkpoint"].(string)
			return state
		}
	}
	n.t.Fatalf("the list has no turn %d", seq)
	return ""
}

func (n *checkpointNode) seqs() []float64 {
	var out []float64
	for _, t := range n.checkpointTurns() {
		out = append(out, t["seq"].(float64))
	}
	return out
}

func TestDelayedCheckpointCompletesAfterTheTurnAndKeepsItsNumber(t *testing.T) {
	n := newCheckpointNode(t)
	hold, release := n.slowSnapshots("read", "")
	n.warmed()
	n.turn("first", "v2\n")
	n.checkpointIdle()
	n.aged()
	lr, ok := n.m.rt.getLive(n.tenant, n.ref)
	if !ok {
		t.Fatal("the run is not live")
	}

	hold()
	start := time.Now()
	if !n.say("second") {
		t.Fatal("the session did not take the second message")
	}
	if took := time.Since(start); took > checkpointDeadline+time.Second {
		t.Errorf("a message whose snapshot is slow took %s to reach the tool, want about the %s deadline", took, checkpointDeadline)
	}
	if told := checkpointNotices(lr, "checkpoint_delayed"); told != 1 {
		t.Errorf("the conversation was told %d times that the checkpoint is delayed, want once", told)
	}
	if told := checkpointNotices(lr, "checkpoint_not_taken"); told != 0 {
		t.Errorf("the conversation was told %d times that the turn has no checkpoint, want never", told)
	}
	n.endTurn()

	if got := n.seqs(); len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("turns while the checkpoint is delayed = %v, want [1 2]", got)
	}
	if state := n.turnState(2); state != "delayed" {
		t.Errorf("turn 2 while its snapshot runs is %q, want delayed", state)
	}
	if state := n.turnState(1); state != "complete" {
		t.Errorf("turn 1 is %q, want complete", state)
	}
	r := n.rewind(2, "start")
	if r.code != http.StatusConflict || answeredCode(r.body) != "checkpoint_delayed" {
		t.Errorf("rewind to a delayed turn = %d %.300s, want 409 checkpoint_delayed", r.code, r.raw)
	}
	// Any delayed checkpoint refuses every rewind: the state before a rewind is kept as the
	// newest turn's end, which the delayed turn has not got yet.
	if r := n.rewind(1, "start"); r.code != http.StatusConflict || answeredCode(r.body) != "checkpoint_delayed" {
		t.Errorf("rewind to turn 1 while turn 2 is delayed = %d %.300s, want 409 checkpoint_delayed", r.code, r.raw)
	}
	if r := n.turnFile(2, "start", "a.txt"); r.code != http.StatusConflict || answeredCode(r.body) != "checkpoint_delayed" {
		t.Errorf("turn 2's start while delayed = %d %.300s, want 409 checkpoint_delayed", r.code, r.raw)
	}
	if r := n.turnFile(1, "end", "a.txt"); r.code != http.StatusConflict || answeredCode(r.body) != "checkpoint_delayed" {
		t.Errorf("turn 1's end, which is delayed turn 2's start = %d %.300s, want 409 checkpoint_delayed", r.code, r.raw)
	}
	if code := n.fork(2); code != "checkpoint_delayed" {
		t.Errorf("fork at a delayed turn refused with %q, want checkpoint_delayed", code)
	}
	if got := readFile(t, filepath.Join(n.b, "a.txt")); got != "v2\n" {
		t.Fatalf("a refused rewind changed a.txt to %q", got)
	}

	release()
	waitFor(t, "turn 2's delayed checkpoint completed", func() bool { return n.turnState(2) == "complete" })
	n.checkpointIdle()
	n.turn("third", "v3\n")
	n.checkpointIdle()
	if got := n.seqs(); len(got) != 3 || got[2] != 3 {
		t.Fatalf("turns after the delayed checkpoint completed = %v, want [1 2 3]", got)
	}
	if r := n.rewind(2, "start"); r.code != http.StatusOK {
		t.Fatalf("rewind to the completed turn = %d %.300s, want 200", r.code, r.raw)
	}
	if got := readFile(t, filepath.Join(n.b, "a.txt")); got != "v2\n" {
		t.Errorf("a.txt after the rewind to turn 2's start = %q, want the folder as turn 2 found it (v2)", got)
	}
}

func TestDelayedCheckpointThatCannotBeExactIsListedFailed(t *testing.T) {
	n := newCheckpointNode(t)
	hold, release := n.slowSnapshots("read", "")
	n.warmed()
	n.turn("first", "v2\n")
	n.checkpointIdle()
	lr, ok := n.m.rt.getLive(n.tenant, n.ref)
	if !ok {
		t.Fatal("the run is not live")
	}

	// a.txt changes just before the message, so the delayed snapshot reads it (no earlier
	// read is kept for it) after the message went on; and the tool changes it again before
	// that read. What the snapshot would read is not known to be the folder the message
	// found.
	if err := os.WriteFile(filepath.Join(n.b, "a.txt"), []byte("edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hold()
	if !n.say("second") {
		t.Fatal("the session did not take the second message")
	}
	if err := os.WriteFile(filepath.Join(n.b, "a.txt"), []byte("agent\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	release()
	if state := n.delayedThenEnded(2); state != "failed" {
		t.Fatalf("turn 2, whose folder changed before its delayed snapshot read it, is %q, want failed", state)
	}
	for _, turn := range n.checkpointTurns() {
		if turn["seq"] == float64(2) {
			if reason, _ := turn["checkpoint_reason"].(string); reason == "" {
				t.Errorf("failed turn 2 says no reason: %v", turn)
			}
		}
	}
	if told := checkpointNotices(lr, "checkpoint_failed"); told != 1 {
		t.Errorf("the conversation was told %d times that the delayed checkpoint failed, want once", told)
	}
	n.endTurn()
	n.checkpointIdle()
	r := n.rewind(2, "start")
	if r.code != http.StatusConflict || answeredCode(r.body) != "checkpoint_failed" {
		t.Errorf("rewind to a failed turn = %d %.300s, want 409 checkpoint_failed", r.code, r.raw)
	}
	if r := n.turnFile(2, "start", "a.txt"); r.code != http.StatusConflict || answeredCode(r.body) != "checkpoint_failed" {
		t.Errorf("a failed turn's start = %d %.300s, want 409 checkpoint_failed", r.code, r.raw)
	}
	if code := n.fork(2); code != "checkpoint_failed" {
		t.Errorf("fork at a failed turn refused with %q, want checkpoint_failed", code)
	}

	// The next turn keeps its number, and turn 2's changes are counted in turn 1.
	n.turn("third", "v3\n")
	n.checkpointIdle()
	if got := n.seqs(); len(got) != 3 || got[2] != 3 {
		t.Fatalf("turns after a failed checkpoint = %v, want [1 2 3]", got)
	}
	if r := n.rewind(1, "start"); r.code != http.StatusOK {
		t.Fatalf("rewind to turn 1 = %d %.300s, want 200", r.code, r.raw)
	}
	if got := readFile(t, filepath.Join(n.b, "a.txt")); got != "v1\n" {
		t.Errorf("a.txt after the rewind to turn 1's start = %q, want v1", got)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A file the cache keeps without a read is judged as one read after the message: a pass that
// cached a file changed just before (or after) the message must not make a delayed
// snapshot keep it.
func TestADelayedSnapshotJudgesAFileItKeepsFromTheCache(t *testing.T) {
	f := newTreeFixture(t)
	f.write("a.txt", "as it was\n", 0o644)
	time.Sleep(checkpointRacyWindow + 200*time.Millisecond) // the folder is old
	f.write("a.txt", "changed by the tool\n", 0o644)        // the file is not, nor is its inode new
	f.engine()
	// That pass's read is trusted by the next snapshot, as one made long after the write.
	cacheFile := filepath.Join(filepath.Dir(f.repo), checkpointCacheFile)
	raw, err := os.ReadFile(cacheFile)
	if err != nil {
		t.Fatal(err)
	}
	var cache snapshotCache
	if err := json.Unmarshal(raw, &cache); err != nil {
		t.Fatal(err)
	}
	entry := cache.Entries["a.txt"]
	if entry.OID == "" {
		t.Fatalf("the pass kept no read of a.txt: %s", raw)
	}
	entry.Seen = entry.MTime + int64(checkpointRacyWindow+time.Second)
	cache.Entries["a.txt"] = entry
	if raw, err = json.Marshal(cache); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cacheFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	held, err := holdRunDir(&resolvedWorkspace{}, f.folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.close()
	// The next snapshot keeps a.txt from the cache, without a read: what the cache says of
	// it comes back as it was seeded (a read would stamp it seen now).
	dir := filepath.Dir(f.repo)
	_, kept, err := snapshotFolder(context.Background(), dir, f.repo, held.root, readSnapshotCache(context.Background(), dir, f.repo), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := kept.Entries["a.txt"]; got.OID != entry.OID || got.Seen != entry.Seen {
		t.Fatalf("a.txt was read again (%+v), not kept from the cache (%+v): the test needs the reuse", got, entry)
	}
	info, err := os.Lstat(filepath.Join(f.folder, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	changed, ok := stampChangeTime(fileChangeStamp(info))
	if !ok {
		t.Fatal("no change time for a.txt")
	}
	var wentOn atomic.Int64
	wentOn.Store(changed.Add(time.Second).UnixNano()) // the message went on a second after the change
	if tree, err := watchedSnapshot(context.Background(), f.repo, held, true, &snapshotWatch{wentOn: &wentOn}); !errors.Is(err, errFolderMovedOn) {
		t.Errorf("a delayed snapshot of a file changed just before the message, kept from the cache = %q, %v; want errFolderMovedOn", tree, err)
	}
}

// What a delayed snapshot reads after the message must be what the message found: a file
// the tool changes, or removes, after the message and before the read fails the turn.
func TestADelayedSnapshotKeepsNoFileThatChangedBeforeItsRead(t *testing.T) {
	for name, change := range map[string]func(n *checkpointNode){
		"changed": func(n *checkpointNode) { n.write("c.txt", "the tool's\n") },
		"removed": func(n *checkpointNode) {
			if err := os.Remove(filepath.Join(n.b, "c.txt")); err != nil {
				n.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			n := newCheckpointNode(t)
			hold, release := n.slowSnapshots("read", "")
			n.warmed()
			n.write("c.txt", "as the message found it\n")
			n.aged()
			n.noCache()
			hold()
			if !n.say("go") {
				t.Fatal("the session did not take the message")
			}
			change(n)
			release()
			if state := n.delayedThenEnded(1); state != "failed" {
				t.Errorf("turn 1, whose c.txt was %s after the message and before its delayed read, is %q, want failed", name, state)
			}
		})
	}
}

// A directory the delayed snapshot opens after the message must be the one its listing saw:
// one replaced by a link to another directory of the folder fails the turn.
func TestADelayedSnapshotFailsWhenADirectoryBecomesALink(t *testing.T) {
	n := newCheckpointNode(t)
	hold, release := n.slowSnapshots("dir", "build")
	n.warmed()
	n.write("build/x.txt", "built\n")
	n.write("dist/y.txt", "shipped\n")
	n.aged()
	hold()
	if !n.say("go") {
		t.Fatal("the session did not take the message")
	}
	if err := os.Rename(filepath.Join(n.b, "build"), filepath.Join(n.b, "build.old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dist", filepath.Join(n.b, "build")); err != nil {
		t.Fatal(err)
	}
	release()
	if state := n.delayedThenEnded(1); state != "failed" {
		t.Errorf("turn 1, whose build/ became a link to dist/ before its delayed snapshot opened it, is %q, want failed", state)
	}
}

// A plain directory that becomes a repository after the message is not what the message
// found: the delayed snapshot fails the turn rather than keep only its place.
func TestADelayedSnapshotFailsWhenAFolderBecomesARepository(t *testing.T) {
	n := newCheckpointNode(t)
	hold, release := n.slowSnapshots("dir", "sub")
	n.warmed()
	n.write("sub/z.txt", "plain files\n")
	n.aged()
	hold()
	if !n.say("go") {
		t.Fatal("the session did not take the message")
	}
	if out, err := exec.Command("git", "init", "-q", filepath.Join(n.b, "sub")).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	release()
	if state := n.delayedThenEnded(1); state != "failed" {
		t.Errorf("turn 1, whose sub/ became a repository before its delayed snapshot judged it, is %q, want failed", state)
	}
}

// A delayed turn whose snapshot no longer runs (the engine restarted, or the session ended)
// reads as failed, and a rewind to it is refused.
func TestADelayedTurnWithNoSnapshotRunningReadsFailed(t *testing.T) {
	n := newCheckpointNode(t)
	n.warmed()
	n.turn("first", "v2\n")
	n.checkpointIdle()
	dir, err := n.m.checkpointRunDir(n.tenant, n.ref)
	if err != nil {
		t.Fatal(err)
	}
	turns, err := readCheckpointTurns(dir)
	if err != nil || len(turns) != 1 {
		t.Fatalf("turns = %v, %v, want 1", turns, err)
	}
	turns = append(turns, checkpointTurn{Seq: 2, Prompt: "before the restart", At: turns[0].At, Checkpoint: checkpointDelayed})
	if err := writeCheckpointTurns(dir, turns); err != nil {
		t.Fatal(err)
	}
	for _, turn := range n.checkpointTurns() {
		if turn["seq"] == float64(2) {
			if turn["checkpoint"] != "failed" || turn["checkpoint_reason"] == nil {
				t.Errorf("a delayed turn with no snapshot running = %v, want failed with a reason", turn)
			}
		}
	}
	if r := n.rewind(2, "start"); r.code != http.StatusConflict || answeredCode(r.body) != "checkpoint_failed" {
		t.Errorf("rewind to it = %d %.300s, want 409 checkpoint_failed", r.code, r.raw)
	}
	if r := n.rewind(1, "start"); r.code != http.StatusOK {
		t.Errorf("rewind to turn 1 = %d %.300s, want 200: nothing is delayed", r.code, r.raw)
	}
}

// Whether a directory is a nested repository is asked of the directory the walk holds: a
// parent replaced after the message, by a link to a folder whose same-named directory is a
// repository, must not turn the folder the message found into a repository's place.
func TestADelayedSnapshotFailsWhenAParentIsReplacedAfterTheMessage(t *testing.T) {
	n := newCheckpointNode(t)
	hold, release := n.slowSnapshots("dir", "a/sub")
	n.warmed()
	n.write("a/sub/z.txt", "plain files\n") // a holds only sub
	n.write("b/sub/.git/HEAD", "ref: refs/heads/main\n")
	n.aged()
	hold()
	if !n.say("go") {
		t.Fatal("the session did not take the message")
	}
	if err := os.Rename(filepath.Join(n.b, "a"), filepath.Join(n.b, "a.old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("b", filepath.Join(n.b, "a")); err != nil {
		t.Fatal(err)
	}
	release()
	if state := n.delayedThenEnded(1); state != "failed" {
		t.Errorf("turn 1, whose a/ was replaced by a link to b/ (where sub is a repository) before its delayed snapshot judged a/sub, is %q, want failed", state)
	}
}

// Whether a directory is a repository is read from its .git and the HEAD in it. After the
// message, HEAD appearing in a .git that had none, or going from one, changes the answer:
// the delayed snapshot must judge what it read the answer from, and fail the turn.
func TestADelayedSnapshotFailsWhenARepositorysHeadChangesAfterTheMessage(t *testing.T) {
	for name, tc := range map[string]struct {
		before bool // sub/.git/HEAD is there at the message
		change func(n *checkpointNode)
	}{
		"added": {false, func(n *checkpointNode) { n.write("sub/.git/HEAD", "ref: refs/heads/main\n") }},
		"removed": {true, func(n *checkpointNode) {
			if err := os.Remove(filepath.Join(n.b, "sub", ".git", "HEAD")); err != nil {
				n.t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			n := newCheckpointNode(t)
			hold, release := n.slowSnapshots("dir", "sub")
			n.warmed()
			n.write("sub/z.txt", "plain files\n")
			if err := os.MkdirAll(filepath.Join(n.b, "sub", ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.before {
				n.write("sub/.git/HEAD", "ref: refs/heads/main\n")
			}
			n.aged()
			hold()
			if !n.say("go") {
				t.Fatal("the session did not take the message")
			}
			tc.change(n)
			release()
			if state := n.delayedThenEnded(1); state != "failed" {
				t.Errorf("turn 1, whose sub/.git/HEAD was %s before its delayed snapshot judged sub, is %q, want failed", name, state)
			}
		})
	}
}

// A message whose delivery is not known (a panic before the tool's answer) keeps its turn,
// as failed and why, so the numbers of the turns after it hold.
func TestAMessageWhoseDeliveryIsNotKnownKeepsAFailedTurn(t *testing.T) {
	n := newCheckpointNode(t)
	n.warmed()
	n.turn("first", "v2\n")
	n.checkpointIdle()
	ctx := context.Background()
	rec, err := n.m.loadRun(ctx, n.tenant, n.ref)
	if err != nil {
		t.Fatal(err)
	}
	n.m.beginCheckpoint(ctx, n.tenant, n.ref, "lost", "", rec)(keepUnknown)
	turns := n.checkpointTurns()
	if len(turns) != 2 || turns[1]["seq"] != float64(2) || turns[1]["checkpoint"] != "failed" || turns[1]["checkpoint_reason"] == nil {
		t.Errorf("the turns after a message whose delivery is not known = %v, want turn 2, failed with a reason", turns)
	}
}

// A .git/HEAD that is a link is read through it. Whether the directory is a repository is
// then what the link leads to: a delayed snapshot judges each part of that path under .git
// (never following another link), and fails the turn only when one of them is not as the
// message found it. A ref written after the message, where HEAD's link leads, turns a plain
// folder into a repository: that fails the turn. With nothing written, the same folder is
// complete. A HEAD whose link leads to another link is not judged, and fails.
func TestADelayedSnapshotJudgesWhatAHeadLinkLeadsTo(t *testing.T) {
	for name, tc := range map[string]struct {
		head   string                  // what sub/.git/HEAD links to; "" is refs/x
		before func(n *checkpointNode) // before the message
		after  func(n *checkpointNode) // after the message, before the delayed snapshot judges sub
		want   string
	}{
		"the ref it leads to is written after the message": {
			after: func(n *checkpointNode) { n.write("sub/.git/refs/x", "ref: refs/heads/main\n") },
			want:  "failed",
		},
		"nothing is written after the message": {want: "complete"},
		"the ref it leads to is itself a link": {
			before: func(n *checkpointNode) {
				if err := os.Symlink("y", filepath.Join(n.b, "sub", ".git", "refs", "x")); err != nil {
					n.t.Fatal(err)
				}
			},
			want: "failed",
		},
		// p is a link to refs/heads: HEAD is read at refs/heads/../q, which is refs/q, while
		// the path cleaned by its letters alone is q. A ref written at refs/q after the message
		// turns sub into a repository where nothing at q changed. A target that is not
		// already clean is not judged, and fails.
		"its target is not clean and passes through a link": {
			head: "p/../q",
			before: func(n *checkpointNode) {
				if err := os.MkdirAll(filepath.Join(n.b, "sub", ".git", "refs", "heads"), 0o755); err != nil {
					n.t.Fatal(err)
				}
				if err := os.Symlink("refs/heads", filepath.Join(n.b, "sub", ".git", "p")); err != nil {
					n.t.Fatal(err)
				}
			},
			after: func(n *checkpointNode) { n.write("sub/.git/refs/q", "ref: refs/heads/main\n") },
			want:  "failed",
		},
	} {
		t.Run(name, func(t *testing.T) {
			head := tc.head
			if head == "" {
				head = "refs/x"
			}
			n := newCheckpointNode(t)
			hold, release := n.slowSnapshots("dir", "sub")
			n.warmed()
			n.write("sub/z.txt", "plain files\n")
			if err := os.MkdirAll(filepath.Join(n.b, "sub", ".git", "refs"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(head, filepath.Join(n.b, "sub", ".git", "HEAD")); err != nil {
				t.Fatal(err)
			}
			if tc.before != nil {
				tc.before(n)
			}
			n.aged()
			hold()
			if !n.say("go") {
				t.Fatal("the session did not take the message")
			}
			if tc.after != nil {
				tc.after(n)
			}
			release()
			if state := n.delayedThenEnded(1); state != tc.want {
				t.Errorf("turn 1, whose sub/.git/HEAD is a link to %s (%s), is %q, want %s", head, name, state, tc.want)
			}
		})
	}
}

// A .git that is itself a link makes its directory no repository, whatever it leads to
// (nestedRepository), so the directory is walked as plain files. A delayed snapshot judges
// that link as it judges any link, by its own stamp, and never reads through it: an old
// link whose target's HEAD changes after the message is complete, and a link made after the
// message fails the turn.
func TestADelayedSnapshotJudgesALinkedGitAsAnEntry(t *testing.T) {
	for name, tc := range map[string]struct {
		linkBefore bool // sub/.git is a link at the message; else it is made after
		want       string
	}{
		"an old link, its target's HEAD rewritten after the message": {true, "complete"},
		"a link made after the message":                              {false, "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			n := newCheckpointNode(t)
			hold, release := n.slowSnapshots("dir", "sub")
			n.warmed()
			// vault/ is left out of every snapshot, so only the question asked through the
			// link can see its HEAD change.
			n.write(".gitignore", "/vault\n")
			n.write("vault/HEAD", "ref: refs/heads/main\n")
			n.write("sub/z.txt", "plain files\n")
			link := func() {
				if err := os.Symlink("../vault", filepath.Join(n.b, "sub", ".git")); err != nil {
					t.Fatal(err)
				}
			}
			if tc.linkBefore {
				link()
			}
			n.aged()
			hold()
			if !n.say("go") {
				t.Fatal("the session did not take the message")
			}
			if tc.linkBefore {
				n.write("vault/HEAD", "ref: refs/heads/other\n")
			} else {
				link()
			}
			release()
			if state := n.delayedThenEnded(1); state != tc.want {
				t.Errorf("turn 1, whose sub/.git is a link to ../vault (%s), is %q, want %s", name, state, tc.want)
			}
		})
	}
}

// What a name is, stat'ed after the message, is judged by its directory: a file replaced
// by a fifo between the listing and the stat fails the turn rather than be left out.
func TestADelayedSnapshotFailsWhenAFileBecomesAFifo(t *testing.T) {
	n := newCheckpointNode(t)
	hold, release := n.slowSnapshots("list", ".")
	n.warmed()
	n.write("c.txt", "as the message found it\n")
	n.aged()
	hold()
	if !n.say("go") {
		t.Fatal("the session did not take the message")
	}
	c := filepath.Join(n.b, "c.txt")
	if err := os.Remove(c); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(c, 0o600); err != nil {
		t.Fatal(err)
	}
	release()
	if state := n.delayedThenEnded(1); state != "failed" {
		t.Errorf("turn 1, whose c.txt became a fifo between its delayed listing and stat, is %q, want failed", state)
	}
}

// A delayed snapshot whose hold of the folder lands after the message went on cannot vouch
// for the folder: a directory above the root swapped since would leave the root and its
// files unchanged. The turn is failed.
func TestADelayedSnapshotHeldAfterTheMessageFails(t *testing.T) {
	n := newCheckpointNode(t)
	hold, release := n.slowSnapshots("hold", "")
	n.warmed()
	n.aged()
	hold()
	if !n.say("go") {
		t.Fatal("the session did not take the message")
	}
	release()
	if state := n.delayedThenEnded(1); state != "failed" {
		t.Errorf("turn 1, whose folder was held only after the message went on, is %q, want failed", state)
	}
}
