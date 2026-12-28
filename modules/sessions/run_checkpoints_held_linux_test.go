// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/model"
)

// A session's turn checkpoints act on the folder that was judged: the directory
// itself, never what its name leads to when the snapshot, the list, the file read or the
// rewind runs.

const (
	checkpointStoreKey = "the store's sealing key"
	checkpointAnaLogin = "ana-login-token"
)

// checkpointNode is a data directory with the store's key and another person's login file,
// and a registered folder b there with one session in it. Whoever may write the folder home
// can rename b's root.
type checkpointNode struct {
	t              *testing.T
	h              *harness
	m              *Module
	admin          string
	tenant         model.TenantID
	hdr            map[string]string
	data, accounts string
	b              string
	ref, base      string
	proc           *fakeProc
	sent           int
}

func newCheckpointNode(t *testing.T) *checkpointNode {
	t.Helper()
	return newCheckpointNodeComposed(t, true)
}

// newCheckpointNodeComposed builds the node with or without confinement. It is composed before it
// serves: creating the run starts a checkpoint pass in the background (warmCheckpoint), which reads
// how the node is composed, so a test that changed rt after the run existed raced with that pass.
// Without WithConfinement the node has no protected path and does not require confinement.
// extra options are applied after the node's own.
func newCheckpointNodeComposed(t *testing.T, confines bool, extra ...Option) *checkpointNode {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	n := &checkpointNode{t: t, data: filepath.Join(parent, "data")}
	home := filepath.Join(n.data, "workspaces")
	n.b, n.accounts = filepath.Join(home, "b"), filepath.Join(n.data, "accounts")
	for _, dir := range []string{n.b, filepath.Join(n.accounts, "acct-ana")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, text := range map[string]string{
		filepath.Join(n.data, "secret-store.key"):                 checkpointStoreKey,
		filepath.Join(n.accounts, "acct-ana", "credentials.json"): checkpointAnaLogin,
		filepath.Join(n.b, "a.txt"):                               "v1\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fr := &fakeRunner{initSID: "held-checkpoint"}
	opts := []Option{WithFolderHome(home), WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr),
		WithCredentialSource(staticCred()), WithCheckpointRoot(filepath.Join(n.data, "session-checkpoints"))}
	if confines {
		opts = append(opts, WithConfinement([]string{n.data}, false))
	}
	n.m = New(append(opts, extra...)...)
	n.h = newHarness(t, n.m)
	n.admin = n.h.adminLogin()
	n.tenant = n.h.createOrg(n.admin, "held")
	n.hdr = tenantHdr(n.tenant)
	wr := n.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", n.admin, map[string]any{"root_path": n.b, "name": "b"}, n.hdr)
	wsRef, _ := wr.body["workspace_ref"].(string)
	if wr.code != http.StatusCreated || wsRef == "" {
		t.Fatalf("register = %d %s", wr.code, wr.raw)
	}
	created := n.h.doJSON(http.MethodPost, "/v1/m/sessions/runs", n.admin, map[string]any{
		"provider_profile_ref": ensureRuntimeTestProfileRef(t, n.m, n.tenant), "transport": "stream-json", "permission_mode": "default",
		"isolation": "native", "workspace_ref": wsRef, "name": "held",
	}, n.hdr)
	n.ref, _ = created.body["run_ref"].(string)
	if created.code != http.StatusCreated || n.ref == "" {
		t.Fatalf("create = %d %s", created.code, created.raw)
	}
	n.proc, n.base = fr.lastProc(), "/v1/m/sessions/runs/"+n.ref
	return n
}

// say sends a message and reports whether the session took it.
func (n *checkpointNode) say(text string) bool {
	n.t.Helper()
	r := n.h.doJSON(http.MethodPost, n.base+"/input", n.admin, map[string]any{"text": text}, n.hdr)
	if r.code != http.StatusAccepted {
		n.t.Logf("message %q = %d %.200s", text, r.code, r.raw)
		return false
	}
	n.sent++
	want := n.sent
	waitFor(n.t, "the message reached the child", func() bool { return n.proc.sentCount() == want })
	return true
}

func (n *checkpointNode) endTurn() {
	n.t.Helper()
	n.proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
	waitFor(n.t, "the turn ended", func() bool {
		q := n.h.do(http.MethodGet, n.base+"/queue", n.admin, n.hdr)
		return q.code == http.StatusOK && q.body["hold"] == nil
	})
}

// turn is one whole turn: the message, a change of a.txt in the folder, the turn's end.
func (n *checkpointNode) turn(text, content string) {
	n.t.Helper()
	if !n.say(text) {
		n.t.Fatalf("the session did not take %q", text)
	}
	if err := os.WriteFile(filepath.Join(n.b, "a.txt"), []byte(content), 0o600); err != nil {
		n.t.Fatal(err)
	}
	n.endTurn()
}

// backgroundPassEnded waits for the background checkpoint pass (warmCheckpoint) to end.
func (n *checkpointNode) backgroundPassEnded() {
	n.t.Helper()
	lr, ok := n.m.rt.getLive(n.tenant, n.ref)
	if !ok {
		return
	}
	waitFor(n.t, "the background checkpoint pass ended", func() bool {
		lr.checkpoints.mu.Lock()
		defer lr.checkpoints.mu.Unlock()
		return !lr.checkpoints.warming
	})
}

// An engine stop waits for the background pass its session's end cuts short: once it has
// answered, nothing writes in the session's checkpoint repository.
func TestAnEngineStopWaitsForTheBackgroundCheckpointPass(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var armed atomic.Bool
	orig := probeRoot
	t.Cleanup(func() { probeRoot = orig })
	probeRoot = func(root string) (string, fs.FileInfo, error) {
		if armed.CompareAndSwap(true, false) {
			close(entered)
			<-release
		}
		return orig(root)
	}
	n := newCheckpointNode(t)
	n.backgroundPassEnded()
	lr, ok := n.m.rt.getLive(n.tenant, n.ref)
	if !ok {
		t.Fatal("the run is not live")
	}
	armed.Store(true)
	n.m.warmCheckpoint(lr)
	<-entered // the pass has its folder looked up, which no context ends
	stopped := make(chan error, 1)
	go func() { stopped <- n.m.Stop(context.Background()) }()
	select {
	case err := <-stopped:
		t.Errorf("the engine stopped (%v) while a background checkpoint pass ran", err)
		close(release)
		return
	case <-time.After(time.Second):
	}
	close(release)
	if err := <-stopped; err != nil {
		t.Errorf("stop: %v", err)
	}
	lr.checkpoints.mu.Lock()
	defer lr.checkpoints.mu.Unlock()
	if lr.checkpoints.warming {
		t.Error("the engine stopped and the background checkpoint pass had not ended")
	}
}

// swapRoot puts a link to target where b's root is; the returned function puts b back.
func (n *checkpointNode) swapRoot(target string) (back func()) {
	n.t.Helper()
	if err := os.Rename(n.b, n.b+".real"); err != nil {
		n.t.Fatal(err)
	}
	if err := os.Symlink(target, n.b); err != nil {
		n.t.Fatal(err)
	}
	return func() {
		n.t.Helper()
		if err := os.Remove(n.b); err != nil {
			n.t.Fatal(err)
		}
		if err := os.Rename(n.b+".real", n.b); err != nil {
			n.t.Fatal(err)
		}
	}
}

func (n *checkpointNode) turnFile(turn int, side, path string) resp {
	return n.h.do(http.MethodGet, n.base+"/changes/file?turn="+strconv.Itoa(turn)+"&side="+side+"&path="+url.QueryEscape(path), n.admin, n.hdr)
}

func (n *checkpointNode) rewind(turn int, to string) resp {
	return n.h.doJSON(http.MethodPost, n.base+"/checkpoints/"+strconv.Itoa(turn)+"/rewind", n.admin, map[string]any{"to": to}, n.hdr)
}

// keptNames lists every path of every tree the session's checkpoint repository keeps.
func (n *checkpointNode) keptNames() string {
	n.t.Helper()
	dir, err := n.m.checkpointRunDir(n.tenant, n.ref)
	if err != nil {
		n.t.Fatal(err)
	}
	repo := filepath.Join(dir, checkpointRepoDir)
	if _, err := os.Stat(repo); err != nil {
		return "" // no snapshot was ever taken
	}
	ctx := context.Background()
	refs, err := gitOK(ctx, repo, "--git-dir="+repo, "for-each-ref", "--format=%(objectname)", "refs/trees")
	if err != nil {
		n.t.Fatal(err)
	}
	var names strings.Builder
	for _, tree := range strings.Fields(refs) {
		out, err := gitOK(ctx, repo, "--git-dir="+repo, "ls-tree", "-r", "--name-only", tree)
		if err != nil {
			n.t.Fatal(err)
		}
		names.WriteString(out)
	}
	return names.String()
}

// theOthersAreUntouched: the link's targets hold what they held.
func (n *checkpointNode) theOthersAreUntouched() {
	n.t.Helper()
	if got, err := os.ReadFile(filepath.Join(n.accounts, "acct-ana", "credentials.json")); err != nil || string(got) != checkpointAnaLogin {
		n.t.Errorf("Ana's login file after the test = %q, %v; want it untouched", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(n.data, "secret-store.key")); err != nil || string(got) != checkpointStoreKey {
		n.t.Errorf("the store's key after the test = %q, %v; want it untouched", got, err)
	}
}

// The root is swapped for a link at a turn boundary (the person sends a message while the
// name leads elsewhere) and swapped back. The turn list, the turn file read and a rewind
// give nothing of what the link led to.
func TestACheckpointTakesNothingOfWhatASwappedRootLeadsTo(t *testing.T) {
	n := newCheckpointNode(t)
	n.turn("first", "v2\n")
	for _, swap := range []struct{ what, target string }{{"the accounts root", n.accounts}, {"the data directory", n.data}} {
		back := n.swapRoot(swap.target)
		took := n.say("while the root leads to " + swap.what)
		back()
		if took {
			n.endTurn()
		}
	}
	list := n.h.do(http.MethodGet, n.base+"/checkpoints", n.admin, n.hdr)
	t.Logf("checkpoints = %d %.1500s", list.code, list.raw)
	for _, name := range []string{"credentials.json", "secret-store.key"} {
		if strings.Contains(list.raw, name) {
			t.Errorf("the session's checkpoints list %s, a file of what the link led to", name)
		}
	}
	if kept := n.keptNames(); strings.Contains(kept, "credentials.json") || strings.Contains(kept, "secret-store.key") {
		t.Errorf("the session's checkpoint repository keeps files of what the link led to:\n%s", kept)
	}
	for turn := 1; turn <= n.sent+1; turn++ {
		for _, side := range []string{"start", "end"} {
			for _, path := range []string{"acct-ana/credentials.json", "secret-store.key", "accounts/acct-ana/credentials.json"} {
				r := n.turnFile(turn, side, path)
				if strings.Contains(r.raw, checkpointAnaLogin) || strings.Contains(r.raw, "sealing key") {
					t.Errorf("turn %d %s: the session's file route answered %s with its content (%d): a checkpoint taken while the root was swapped copied what the link led to", turn, side, path, r.code)
				}
			}
		}
	}
	// A rewind to the start of a turn taken through the link: nothing of the target lands in b.
	for turn := 2; turn <= n.sent; turn++ {
		r := n.rewind(turn, "start")
		t.Logf("rewind to the start of turn %d = %d %.400s", turn, r.code, r.raw)
		for _, landed := range []string{filepath.Join(n.b, "acct-ana", "credentials.json"), filepath.Join(n.b, "secret-store.key")} {
			if got, err := os.ReadFile(landed); err == nil {
				t.Errorf("after the rewind, %s holds %q: what the link led to was copied into the folder", landed, got)
			}
		}
	}
	n.theOthersAreUntouched()
}

// A folder whose root is a link now is refused: the turns it kept while it was the folder
// are not listed, read or rewound through it, and nothing is written where the link leads.
// Once the root is the folder again, they are served as before.
func TestACheckpointOfARefusedFolderIsNotServed(t *testing.T) {
	checkpointEveryTurn(t)
	n := newCheckpointNode(t)
	n.turn("first", "v2\n")
	n.turn("second", "v3\n")
	back := n.swapRoot(filepath.Join(n.accounts, "acct-ana"))
	list := n.h.do(http.MethodGet, n.base+"/checkpoints", n.admin, n.hdr)
	if list.code != http.StatusConflict || strings.Contains(list.raw, "a.txt") {
		t.Errorf("the turn list of a folder whose root is a link = %d %.300s, want 409 and no file", list.code, list.raw)
	}
	if r := n.turnFile(1, "start", "a.txt"); r.code != http.StatusConflict || strings.Contains(r.raw, "v1") {
		t.Errorf("a turn's file of a folder whose root is a link = %d %.300s, want 409 and no content", r.code, r.raw)
	}
	if r := n.rewind(1, "start"); r.code != http.StatusConflict {
		t.Errorf("a rewind of a folder whose root is a link = %d %.300s, want 409", r.code, r.raw)
	}
	if _, err := os.Lstat(filepath.Join(n.accounts, "acct-ana", "a.txt")); err == nil {
		t.Error("the rewind wrote a.txt where the link leads")
	}
	back()
	if r := n.turnFile(1, "start", "a.txt"); r.code != http.StatusOK || r.body["text"] != "v1\n" {
		t.Errorf("turn 1's a.txt once the root is the folder again = %d %.300s, want v1", r.code, r.raw)
	}
	n.theOthersAreUntouched()
}

// A session in a registered folder, with nothing swapped: its turns list, read and rewind.
func TestCheckpointsOfAFolderInUseStillListAndRewind(t *testing.T) {
	checkpointEveryTurn(t)
	n := newCheckpointNode(t)
	n.turn("first", "v2\n")
	n.turn("second", "v3\n")
	list := n.h.do(http.MethodGet, n.base+"/checkpoints", n.admin, n.hdr)
	turns, _ := list.body["turns"].([]any)
	if list.code != http.StatusOK || list.body["available"] != true || len(turns) != 2 {
		t.Fatalf("checkpoints = %d %s, want 2 turns", list.code, list.raw)
	}
	for i, turn := range turns {
		files, _ := turn.(map[string]any)["files"].([]any)
		if len(files) != 1 || files[0].(map[string]any)["path"] != "a.txt" || files[0].(map[string]any)["status"] != "modified" {
			t.Errorf("turn %d changed %v, want a.txt modified", i+1, files)
		}
	}
	for _, want := range []struct {
		turn       int
		side, text string
	}{{1, "start", "v1\n"}, {1, "end", "v2\n"}, {2, "start", "v2\n"}, {2, "current", "v3\n"}} {
		if r := n.turnFile(want.turn, want.side, "a.txt"); r.code != http.StatusOK || r.body["text"] != want.text {
			t.Errorf("turn %d %s a.txt = %d %.200s, want %q", want.turn, want.side, r.code, r.raw, want.text)
		}
	}
	if r := n.rewind(1, "start"); r.code != http.StatusOK {
		t.Fatalf("rewind to the first turn = %d %s", r.code, r.raw)
	}
	if got, _ := os.ReadFile(filepath.Join(n.b, "a.txt")); string(got) != "v1\n" {
		t.Errorf("a.txt after the rewind = %q, want v1", got)
	}
	if r := n.rewind(2, "end"); r.code != http.StatusOK {
		t.Fatalf("undo = %d %s", r.code, r.raw)
	}
	if got, _ := os.ReadFile(filepath.Join(n.b, "a.txt")); string(got) != "v3\n" {
		t.Errorf("a.txt after the undo = %q, want v3", got)
	}
}

// checkpointNodes runs test on a node that confines its sessions and on one composed without
// confinement: a snapshot holds the folder that was judged on both, whatever the host can
// confine.
func checkpointNodes(t *testing.T, test func(t *testing.T, n *checkpointNode)) {
	for _, confines := range []bool{true, false} {
		name := "node that confines its sessions"
		if !confines {
			name = "node without confinement"
		}
		t.Run(name, func(t *testing.T) {
			test(t, newCheckpointNodeComposed(t, confines))
		})
	}
}

// checkpointLoopMinimum is the least number of checkpoints the rename loop test needs before
// it says the rule held: below it the test fails, it does not pass. The test sends messages for
// checkpointLoopTime and, while it is below the minimum, on up to checkpointLoopLimit: about one
// message in five gets a checkpoint, and a busy host with the race detector is slow.
const (
	checkpointLoopMinimum = 20
	checkpointLoopTime    = 30 * time.Second
	checkpointLoopLimit   = 3 * time.Minute
)

// The name of the folder's root is exchanged with a link, again and again, while the person
// sends messages. A message may go without a checkpoint; no checkpoint holds a file of what
// the link leads to, on a node that confines its sessions and on one that does not. The
// exchange rests a fraction of a millisecond, of a length that varies: the name then stays
// the folder long enough for some messages to get their checkpoint (an exchange without
// rest leaves almost none, and a loop with none says nothing), and still changes between
// the judgment and the snapshot of others.
func TestCheckpointsUnderARenameLoopHoldOnlyTheSessionsFolder(t *testing.T) {
	checkpointNodes(t, func(t *testing.T, n *checkpointNode) {
		link := n.b + ".link"
		if err := os.Symlink(filepath.Join(n.accounts, "acct-ana"), link); err != nil {
			t.Fatal(err)
		}
		if err := unix.Renameat2(unix.AT_FDCWD, n.b, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE); err != nil {
			t.Skipf("SKIPPED, not passed: RENAME_EXCHANGE is unavailable here: %v", err)
		}
		_ = unix.Renameat2(unix.AT_FDCWD, n.b, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE)
		dir, err := n.m.checkpointRunDir(n.tenant, n.ref)
		if err != nil {
			t.Fatal(err)
		}
		var halt atomic.Bool
		done := make(chan struct{})
		go func() {
			defer close(done)
			for !halt.Load() {
				_ = unix.Renameat2(unix.AT_FDCWD, n.b, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE)
				time.Sleep(time.Duration(50+rand.IntN(400)) * time.Microsecond)
			}
		}()
		taken, refused, checkpoints := 0, 0, 0
		begun := time.Now()
		for i := 0; i < 600 && checkpoints < 2*checkpointLoopMinimum; i++ {
			spent := time.Since(begun)
			if spent > checkpointLoopLimit || (spent > checkpointLoopTime && checkpoints >= checkpointLoopMinimum) {
				break
			}
			if n.say("message " + strconv.Itoa(i)) {
				taken++
				n.endTurn()
			} else {
				refused++
			}
			// A message without a checkpoint keeps its turn as failed: only complete ones count.
			turns, _ := readCheckpointTurns(dir)
			checkpoints = 0
			for _, turn := range turns {
				if turn.Checkpoint == "" {
					checkpoints++
				}
			}
		}
		halt.Store(true)
		<-done
		if fi, err := os.Lstat(n.b); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			_ = unix.Renameat2(unix.AT_FDCWD, n.b, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE)
		}
		kept := n.keptNames()
		t.Logf("messages taken=%d refused=%d, checkpoints=%d", taken, refused, checkpoints)
		if checkpoints < checkpointLoopMinimum {
			t.Errorf("only %d of %d messages got a checkpoint, fewer than %d: too few to say that none holds the link's files", checkpoints, taken, checkpointLoopMinimum)
		}
		if strings.Contains(kept, "credentials.json") {
			t.Errorf("under a rename loop a checkpoint took a file of what the link leads to:\n%s", kept)
		}
		list := n.h.do(http.MethodGet, n.base+"/checkpoints", n.admin, n.hdr)
		if strings.Contains(list.raw, "credentials.json") {
			t.Errorf("the turn list names a file of what the link leads to: %d %.600s", list.code, list.raw)
		}
		n.theOthersAreUntouched()
	})
}

// The folder is judged and held, and then its root is swapped for a link. The snapshot is
// of the directory that was held, never of what the link leads to.
func TestASnapshotOfAFolderSwappedAfterItWasJudgedTakesNothingOfTheLink(t *testing.T) {
	checkpointNodes(t, func(t *testing.T, n *checkpointNode) {
		ctx := context.Background()
		rec, err := n.m.loadRun(ctx, n.tenant, n.ref)
		if err != nil {
			t.Fatal(err)
		}
		held, err := n.m.holdRunFolder(ctx, n.tenant, rec)
		if err != nil {
			t.Fatalf("the folder was not held: %v", err)
		}
		defer held.close()
		dir, err := n.m.checkpointRunDir(n.tenant, n.ref)
		if err != nil {
			t.Fatal(err)
		}
		back := n.swapRoot(filepath.Join(n.accounts, "acct-ana"))
		tree, err := n.m.snapshotRun(ctx, n.tenant, n.ref, dir, held)
		back()
		if err != nil {
			t.Logf("the snapshot was refused: %v", err)
		} else {
			repo := filepath.Join(dir, checkpointRepoDir)
			names, lerr := gitOK(ctx, repo, "--git-dir="+repo, "ls-tree", "-r", "--name-only", tree)
			if lerr != nil {
				t.Fatal(lerr)
			}
			if names != "a.txt\n" {
				t.Errorf("the snapshot holds %q, want only a.txt, the file of the folder that was judged", names)
			}
		}
		if kept := n.keptNames(); strings.Contains(kept, "credentials.json") {
			t.Errorf("the snapshot took a file of what the link leads to:\n%s", kept)
		}
		n.theOthersAreUntouched()
	})
}

// gitThatReturnsToItsWorkTreeByName puts a stand-in for git first on PATH. The first git
// that is given a work tree does what git does on its own before it reads one, in the same
// order: it reads the path the kernel reports for the directory it stands in, and goes to
// that path again. In between it hands over to the test, which changes what the folder's
// name leads to. Every other git runs unchanged.
//
// The hand-over is two named pipes, so neither side waits on a clock: the stand-in's write
// to asked blocks until the test reads it, and its read of proceed blocks until the test
// writes. The returned channel receives once the stand-in has read its path (or the open
// failed); proceed lets it go on. Both are released when the test ends, so a stand-in that
// was never reached leaves nothing waiting. The pipes are in own, a directory of the
// repository's: a checkpoint git is confined, and the stand-in writes nowhere else.
func gitThatReturnsToItsWorkTreeByName(t *testing.T, own string) (asked <-chan error, proceed func() error) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("SKIPPED, not passed: git is not installed")
	}
	dir := t.TempDir()
	askedPipe, proceedPipe := filepath.Join(own, "asked"), filepath.Join(own, "proceed")
	for _, pipe := range []string{askedPipe, proceedPipe} {
		if err := unix.Mkfifo(pipe, 0o600); err != nil {
			t.Fatalf("make the stand-in's pipe: %v", err)
		}
	}
	script := `#!/bin/sh
case " $* " in
*" --work-tree="*)
  if mkdir '` + own + `/once' 2>/dev/null; then
    here=$(pwd -P)
    printf '%s\n' "$here" >'` + askedPipe + `'
    read -r _ <'` + proceedPipe + `'
    cd "$here" || { echo "the step into the work tree was refused" >&2; exit 97; }
  fi
  ;;
esac
exec '` + realGit + `' "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	got := make(chan error, 1)
	go func() {
		// Blocks until the stand-in opens the pipe to write, or the cleanup below does.
		f, err := os.Open(askedPipe)
		if err == nil {
			_, err = io.ReadAll(f)
			_ = f.Close()
		}
		got <- err
	}()
	t.Cleanup(func() {
		// A stand-in never reached: open the other end so the reader above returns.
		if w, err := os.OpenFile(askedPipe, os.O_WRONLY|unix.O_NONBLOCK, 0); err == nil {
			_ = w.Close()
		}
	})
	return got, func() error {
		// The stand-in opens proceed to read right after asked: this open waits for it.
		w, err := os.OpenFile(proceedPipe, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		_, err = w.Write([]byte("go\n"))
		return errors.Join(err, w.Close())
	}
}

// The folder is judged and held, and its root is swapped for a link to another person's
// folder at the moment git takes its own step back to its work tree by name. The snapshot
// holds the file of the folder that was judged and nothing else: not a file of the other
// folder, and not an empty tree kept as the folder's state. This holds on a node that
// confines its sessions and on one that does not, and wherever the other folder is.
func TestASnapshotHoldsTheJudgedFolderWhenItsNameIsSwappedAtGitsOwnStep(t *testing.T) {
	elsewhere := func(t *testing.T) string {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	for _, c := range []struct {
		name     string
		confines bool
		target   func(t *testing.T) string
	}{
		{"node that confines its sessions, the name leads to another folder", true, elsewhere},
		{"node that confines its sessions, the name leads to a folder under /dev/shm", true, func(t *testing.T) string {
			dir, err := os.MkdirTemp("/dev/shm", "held-folder-")
			if err != nil {
				t.Skip("SKIPPED, not passed: /dev/shm is not writable here: " + err.Error())
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			return dir
		}},
		{"node without confinement, the name leads to another folder", false, elsewhere},
	} {
		t.Run(c.name, func(t *testing.T) {
			n := newCheckpointNodeComposed(t, c.confines)
			target := c.target(t)
			if err := os.WriteFile(filepath.Join(target, "other-person.txt"), []byte("another person's text\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			rec, err := n.m.loadRun(ctx, n.tenant, n.ref)
			if err != nil {
				t.Fatal(err)
			}
			held, err := n.m.holdRunFolder(ctx, n.tenant, rec)
			if err != nil {
				t.Fatalf("the folder was not held: %v", err)
			}
			defer held.close()
			dir, err := n.m.checkpointRunDir(n.tenant, n.ref)
			if err != nil {
				t.Fatal(err)
			}
			// The background pass the session started when it went live makes the same
			// repository: it ends first, and the repository is made under the engine's
			// own lock, as every engine caller makes it, so two git init never race.
			n.backgroundPassEnded()
			release, err := n.m.rt.lockRunContext(ctx, checkpointLockKey(n.tenant, n.ref))
			if err != nil {
				t.Fatal(err)
			}
			repo, err := ensureCheckpointRepo(ctx, dir)
			release()
			if err != nil {
				t.Fatal(err)
			}
			// Give the folder an ignore file so the snapshot runs git check-ignore with --work-tree.
			if err := os.WriteFile(filepath.Join(n.b, ".gitignore"), []byte("*.ignored\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			asked, proceed := gitThatReturnsToItsWorkTreeByName(t, dir)
			type result struct {
				tree string
				err  error
			}
			done := make(chan result, 1)
			go func() {
				tree, err := n.m.snapshotRun(ctx, n.tenant, n.ref, dir, held)
				done <- result{tree, err}
			}()
			// The stand-in has read its path: swap the root, then let it go on. The snapshot
			// either reaches the stand-in or ends without it; nothing here waits on a clock.
			var got result
			select {
			case err := <-asked:
				if err != nil {
					t.Fatalf("read the stand-in's step: %v", err)
				}
			case got = <-done:
				t.Fatalf("no git of the snapshot reached the stand-in's step (err=%v): the test did not swap the root", got.err)
			}
			back := n.swapRoot(target)
			if err := proceed(); err != nil {
				t.Fatalf("let the stand-in go on: %v", err)
			}
			got = <-done
			back()
			if got.err != nil {
				// The swap lands at git's own step, so git may fail there. A refused
				// snapshot is the other safe outcome of the race, as long as nothing of
				// the other folder was stored or written: no object of its file is in the
				// repository and nothing landed where the name led.
				other := filepath.Join(t.TempDir(), "other-person.txt")
				if err := os.WriteFile(other, []byte("another person's text\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				id, herr := gitOK(ctx, repo, "--git-dir="+repo, "hash-object", other)
				if herr != nil {
					t.Fatal(herr)
				}
				if _, err := gitOK(ctx, repo, "--git-dir="+repo, "cat-file", "-e", strings.TrimSpace(id)); err == nil {
					t.Errorf("the refused snapshot stored other-person.txt (object %s) in the checkpoint repository", strings.TrimSpace(id))
				}
				if _, err := os.Lstat(filepath.Join(target, "a.txt")); err == nil {
					t.Error("a.txt was written where the name led to")
				}
				t.Logf("the snapshot was refused at git's own step (%v); nothing of the other folder was stored", got.err)
				return
			}
			names, lerr := gitOK(ctx, repo, "--git-dir="+repo, "ls-tree", "-r", "--name-only", got.tree)
			if lerr != nil {
				t.Fatal(lerr)
			}
			if strings.Contains(names, "other-person.txt") {
				text, _ := gitOK(ctx, repo, "--git-dir="+repo, "cat-file", "-p", got.tree+":other-person.txt")
				t.Errorf("the snapshot holds other-person.txt (%q), a file of what the name led to at git's own step", text)
			} else if names != ".gitignore\na.txt\n" {
				t.Errorf("the snapshot holds %q, want .gitignore and a.txt, the files of the folder that was judged", names)
			}
			if _, err := os.Lstat(filepath.Join(target, "a.txt")); err == nil {
				t.Error("a.txt was written where the name led to")
			}
		})
	}
}

// A run's own directory (a worktree, a session directory the engine made) is held as the
// directory the engine made. One that is a link now is refused: what the link leads to is
// not held.
func TestARunsOwnDirectoryThatIsALinkNowIsNotHeld(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	own, other := filepath.Join(base, "own"), filepath.Join(base, "other")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, own); err != nil {
		t.Fatal(err)
	}
	held, err := holdRunDir(&resolvedWorkspace{}, own)
	if err == nil {
		defer held.close()
		t.Fatalf("the run's recorded directory %s is a link; the directory held is %s, what the link leads to", own, held.rootReal)
	}
	if !errors.Is(err, folderRootChanged) {
		t.Errorf("a run's directory that is a link now = %v, want the answer for a root that changed", err)
	}
	// The directory itself, with a link above it that the operator set, is held.
	if err := os.Remove(own); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(other, "run"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(base, "root")); err != nil {
		t.Fatal(err)
	}
	held, err = holdRunDir(&resolvedWorkspace{}, filepath.Join(base, "root", "run"))
	if err != nil {
		t.Fatalf("a run's directory under a root the operator linked = %v, want it held", err)
	}
	defer held.close()
	if held.rootReal != filepath.Join(other, "run") {
		t.Errorf("the directory held is %s, want %s", held.rootReal, filepath.Join(other, "run"))
	}
}

// A run of a registered folder, with no worktree, works in the folder's root. One whose
// recorded path is another directory is not held there: it gets the answer session Git
// gives that state, and no checkpoint.
func TestARunWhoseRecordedPathIsNotItsFoldersRootIsNotHeld(t *testing.T) {
	n := newCheckpointNode(t)
	ctx := context.Background()
	rec, err := n.m.loadRun(ctx, n.tenant, n.ref)
	if err != nil {
		t.Fatal(err)
	}
	if rec.String(colRunWorktreeBranch) != "" {
		t.Fatal("the run has a worktree branch; this test needs a run of the folder itself")
	}
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	moved := maps.Clone(rec)
	moved[colRunWorkspacePath] = other
	held, err := n.m.holdRunFolder(ctx, n.tenant, moved)
	if err == nil {
		defer held.close()
		t.Fatalf("the folder rule judged %s and the directory held is %s, which no rule judged", n.b, held.rootReal)
	}
	var coded *codedRunErr
	if !errors.As(err, &coded) || coded.code != "folder_mismatch" || coded.status != http.StatusConflict {
		t.Errorf("a run whose recorded path is not its folder's root = %v, want 409 folder_mismatch", err)
	}
}

// A rewind acts on the directory openRunGit judged. Once the rewind is admitted, the
// folder's name is swapped for a link to another person's folder: the files land in the
// directory that was judged, and nothing is read, written or removed where the link leads.
func TestARewindWritesIntoTheDirectoryThatWasJudged(t *testing.T) {
	checkpointEveryTurn(t)
	n := newCheckpointNode(t)
	n.turn("first", "v2\n")
	if err := os.WriteFile(filepath.Join(n.b, "added.txt"), []byte("added by the second turn\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	n.turn("second", "v3\n")
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	theirs := map[string]string{"a.txt": "theirs\n", "added.txt": "theirs too\n", "only-theirs.txt": "another person's text\n"}
	for name, text := range theirs {
		if err := os.WriteFile(filepath.Join(other, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var back func()
	n.m.rt.rewindAdmitted = func() { back = n.swapRoot(other) }
	r := n.rewind(1, "start")
	n.m.rt.rewindAdmitted = nil
	if back == nil {
		t.Fatalf("the rewind was not admitted: %d %.300s", r.code, r.raw)
	}
	back()
	if r.code != http.StatusOK {
		t.Errorf("a rewind of the folder that was judged = %d %.300s, want 200", r.code, r.raw)
	}
	if got, _ := os.ReadFile(filepath.Join(n.b, "a.txt")); string(got) != "v1\n" {
		t.Errorf("a.txt of the folder that was judged, after the rewind = %q, want v1", got)
	}
	if _, err := os.Lstat(filepath.Join(n.b, "added.txt")); err == nil {
		t.Error("added.txt, which the turns added, is still in the folder that was judged")
	}
	for name, text := range theirs {
		if got, err := os.ReadFile(filepath.Join(other, name)); err != nil || string(got) != text {
			t.Errorf("%s where the link led, after the rewind = %q, %v; want it untouched", name, got, err)
		}
	}
	if entries, _ := os.ReadDir(other); len(entries) != len(theirs) {
		t.Errorf("the folder the link led to holds %d entries after the rewind, want its own %d", len(entries), len(theirs))
	}
	if kept := n.keptNames(); strings.Contains(kept, "only-theirs.txt") {
		t.Errorf("the rewind's snapshot took a file of what the link led to:\n%s", kept)
	}
	n.theOthersAreUntouched()
}
