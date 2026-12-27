// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// checkpointEveryTurn allows a message's snapshot a minute. A test that compares a turn's
// files, or rewinds to it, needs every message's checkpoint complete when it looks: under
// the 400 ms bound as shipped, a loaded runner delays one, and a delayed checkpoint of a
// file the test wrote just before the message fails (it is too near the message to be
// known as the message found it). The numbering no longer shifts either way.
func checkpointEveryTurn(t *testing.T) {
	t.Helper()
	was := checkpointDeadline
	checkpointDeadline = time.Minute
	t.Cleanup(func() { checkpointDeadline = was })
}

// editCheckpointTurns rewrites a live session's turn index as the engine does, under the
// index's lock. The engine keeps how a turn left the folder after the queue already shows the
// turn ended (keepTurnLeft): a test that writes the index without the lock can take the
// temporary file from under it.
func editCheckpointTurns(t *testing.T, m *Module, tenant model.TenantID, runRef string, edit func([]checkpointTurn) []checkpointTurn) {
	t.Helper()
	dir, err := m.checkpointRunDir(tenant, runRef)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testHangBound)
	defer cancel()
	release, err := m.rt.lockRunContext(ctx, checkpointTurnsKey(tenant, runRef))
	if err != nil {
		t.Fatalf("the session's turn index stayed held: %v", err)
	}
	defer release()
	turns, err := readCheckpointTurns(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeCheckpointTurns(dir, edit(turns)); err != nil {
		t.Fatal(err)
	}
}

// A session's turns, over the real routes: each message is a turn, the list says
// what each turn changed, and a rewind puts the folder back as it was before a turn, or
// undoes that.
func TestTurnCheckpointsListWhatEachTurnChangedAndRewindTheFolder(t *testing.T) {
	checkpointEveryTurn(t)
	h, fr, admin, tenant := attachHTTPHarness(t, WithCheckpointRoot(t.TempDir()))
	fr.initSID = "checkpoint-session"
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json", "name": "checkpoints"})
	proc := fr.lastProc()
	base := "/v1/m/sessions/runs/" + ref
	run := h.do("GET", base, admin, tenantHdr(tenant))
	folder, _ := run.body["workspace_path"].(string)
	if folder == "" {
		t.Fatalf("run has no folder: %s", run.raw)
	}
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(folder, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(folder, filepath.FromSlash(name)))
		if err != nil {
			return "<missing>"
		}
		return string(b)
	}
	idle := func() {
		t.Helper()
		waitFor(t, "the turn ended", func() bool {
			q := h.do("GET", base+"/queue", admin, tenantHdr(tenant))
			return q.code == http.StatusOK && q.body["hold"] == nil
		})
	}
	say := func(text string, sent int) {
		t.Helper()
		if r := h.doJSON("POST", base+"/input", admin, map[string]any{"text": text}, tenantHdr(tenant)); r.code != http.StatusAccepted {
			t.Fatalf("message %q = %d %s", text, r.code, r.raw)
		}
		waitFor(t, "the message reached the child", func() bool { return proc.sentCount() == sent })
	}
	endTurn := func() {
		proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
		idle()
	}
	rewind := func(seq, to string) resp {
		return h.doJSON("POST", base+"/checkpoints/"+seq+"/rewind", admin, map[string]any{"to": to}, tenantHdr(tenant))
	}
	files := func(turn any) map[string]string {
		out := map[string]string{}
		for _, f := range turn.(map[string]any)["files"].([]any) {
			f := f.(map[string]any)
			out[f["path"].(string)] = f["status"].(string)
		}
		return out
	}

	// What the folder held before the session did anything.
	write("a.txt", "x\nv1\n")
	write("keep/b.txt", "b1")

	say("first", 1)
	if r := rewind("1", "start"); r.code != http.StatusConflict {
		t.Fatalf("rewind while the turn runs = %d %s, want 409", r.code, r.raw)
	}
	write("a.txt", "x\nv2\n")
	write("new.txt", "n\n")
	endTurn()

	// One turn so far: it and the whole session count the same lines.
	counts := func(list []any) map[string][2]any {
		out := map[string][2]any{}
		for _, f := range list {
			f := f.(map[string]any)
			out[f["path"].(string)] = [2]any{f["added"], f["removed"]}
		}
		return out
	}
	one := h.do("GET", base+"/checkpoints", admin, tenantHdr(tenant))
	oneTurns, _ := one.body["turns"].([]any)
	sessionFiles, _ := one.body["files"].([]any)
	want := map[string][2]any{"a.txt": {1.0, 1.0}, "new.txt": {1.0, 0.0}}
	if len(oneTurns) != 1 || !maps.Equal(counts(oneTurns[0].(map[string]any)["files"].([]any)), want) ||
		!maps.Equal(counts(sessionFiles), want) || one.body["truncated"] != false {
		t.Fatalf("checkpoints after one turn = %s, want a.txt +1 -1 and new.txt +1 in the turn and the session", one.raw)
	}

	say("second", 2)
	write("a.txt", "x\nv3\n")
	if err := os.Remove(filepath.Join(folder, "keep", "b.txt")); err != nil {
		t.Fatal(err)
	}
	endTurn()

	list := h.do("GET", base+"/checkpoints", admin, tenantHdr(tenant))
	turns, _ := list.body["turns"].([]any)
	if list.code != http.StatusOK || list.body["available"] != true || len(turns) != 2 {
		t.Fatalf("checkpoints = %d %s, want 2 turns", list.code, list.raw)
	}
	first, second := turns[0].(map[string]any), turns[1].(map[string]any)
	if first["prompt"] != "first" || second["prompt"] != "second" || first["open"] != false || second["open"] != true {
		t.Fatalf("turns = %s, want first (closed) and second (open)", list.raw)
	}
	if got := files(first); len(got) != 2 || got["a.txt"] != "modified" || got["new.txt"] != "added" {
		t.Fatalf("first turn changed %v, want a.txt modified and new.txt added", got)
	}
	if got := files(second); len(got) != 2 || got["a.txt"] != "modified" || got["keep/b.txt"] != "deleted" {
		t.Fatalf("second turn changed %v, want a.txt modified and keep/b.txt deleted", got)
	}

	// Before the first turn: the folder is as the person left it.
	if r := rewind("1", "start"); r.code != http.StatusOK {
		t.Fatalf("rewind to the first turn = %d %s", r.code, r.raw)
	}
	if got := []string{read("a.txt"), read("new.txt"), read("keep/b.txt")}; got[0] != "x\nv1\n" || got[1] != "<missing>" || got[2] != "b1" {
		t.Fatalf("after the rewind a.txt, new.txt, keep/b.txt = %q, want v1, missing, b1", got)
	}
	// Undo: the folder as the second turn left it.
	if r := rewind("2", "end"); r.code != http.StatusOK {
		t.Fatalf("undo = %d %s", r.code, r.raw)
	}
	if got := []string{read("a.txt"), read("new.txt"), read("keep/b.txt")}; got[0] != "x\nv3\n" || got[1] != "n\n" || got[2] != "<missing>" {
		t.Fatalf("after the undo a.txt, new.txt, keep/b.txt = %q, want v3, n, missing", got)
	}

	// The ledger holds both rewinds.
	rewinds := 0
	ctx := context.Background()
	if err := h.m.Data.View(ctx, tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
			if strings.HasSuffix(ev.Action, ".git-rewind") {
				rewinds++
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if rewinds != 2 {
		t.Fatalf("ledger holds %d rewinds, want 2", rewinds)
	}
}

func TestLineTurnCheckpointsAndRewind(t *testing.T) {
	checkpointEveryTurn(t)
	h, fr, admin, tenant := attachHTTPHarness(t, WithCheckpointRoot(t.TempDir()))
	fr.initSID = "line-checkpoint-session"
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json"})
	proc := fr.lastProc()
	base := "/v1/m/sessions/runs/" + ref
	run := h.do("GET", base, admin, tenantHdr(tenant))
	folder := run.body["workspace_path"].(string)
	file := filepath.Join(folder, "note.txt")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	send := func(body map[string]any, sent int) {
		t.Helper()
		if r := h.doJSON("POST", base+"/input", admin, body, tenantHdr(tenant)); r.code != http.StatusAccepted {
			t.Fatalf("input = %d %s", r.code, r.raw)
		}
		waitFor(t, "input reached the child", func() bool { return proc.sentCount() == sent })
	}
	line := func(text string) map[string]any {
		return map[string]any{"line": `{"type":"user","message":{"role":"user","content":"` + text + `"}}`}
	}
	write("before")
	sent := 0
	for i, text := range []string{"first", "second", "third"} {
		body := line(text)
		// The text route also encodes a Claude user frame; it must keep only one checkpoint.
		if i == 1 {
			body = map[string]any{"text": text}
		}
		sent++
		send(body, sent)
		if i == 0 {
			sent++
			send(line("steer"), sent)
		}
		write(text)
		if i == 0 {
			proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
		}
		proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
		waitFor(t, "turn ended", func() bool {
			q := h.do("GET", base+"/queue", admin, tenantHdr(tenant))
			return q.code == http.StatusOK && q.body["hold"] == nil
		})
	}
	list := h.do("GET", base+"/checkpoints", admin, tenantHdr(tenant))
	turns, _ := list.body["turns"].([]any)
	if list.code != http.StatusOK || list.body["available"] != true || len(turns) != 3 {
		t.Fatalf("checkpoints = %d %s, want 3 turns", list.code, list.raw)
	}
	for i, text := range []string{"first", "second", "third"} {
		if turns[i].(map[string]any)["prompt"] != text {
			t.Fatalf("turn %d prompt = %v, want %q", i+1, turns[i], text)
		}
	}
	if r := h.doJSON("POST", base+"/checkpoints/1/rewind", admin, map[string]any{"to": "start"}, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("rewind = %d %s", r.code, r.raw)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "before" {
		t.Fatalf("rewound file = %q, %v; want before", got, err)
	}
}

// claudeReplay is Claude Code's replay of the message line it read (--replay-user-messages):
// the same message and uuid, in its own envelope.
func claudeReplay(t *testing.T, line []byte) []byte {
	t.Helper()
	var sent struct {
		Message json.RawMessage `json:"message"`
		UUID    string          `json:"uuid"`
	}
	if err := json.Unmarshal(line, &sent); err != nil {
		t.Fatalf("the child was given %q: %v", line, err)
	}
	uuid, _ := json.Marshal(sent.UUID)
	return []byte(`{"type":"user","message":` + string(sent.Message) + `,"session_id":"s","parent_tool_use_id":null,"uuid":` + string(uuid) + `,"isReplay":true}`)
}

// «Edit from here»: the turn a message began and that message in the
// conversation name the same accepted input, so the console finds the message's own turn
// by its id instead of counting.
func TestATurnAndItsMessageNameTheSameInput(t *testing.T) {
	checkpointEveryTurn(t)
	h, fr, admin, tenant := attachHTTPHarness(t, WithCheckpointRoot(t.TempDir()))
	fr.initSID = "input-id-session"
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json"})
	proc := fr.lastProc()
	base := "/v1/m/sessions/runs/" + ref
	if r := h.doJSON("POST", base+"/input", admin, map[string]any{"text": "go"}, tenantHdr(tenant)); r.code != http.StatusAccepted {
		t.Fatalf("message = %d %s", r.code, r.raw)
	}
	waitFor(t, "the message reached the child", func() bool { return proc.sentCount() == 1 })
	proc.mu.Lock()
	line := proc.sent[0]
	proc.mu.Unlock()
	proc.out <- OutputFrame{Stream: streamStdout, Data: claudeReplay(t, line)}
	lr, ok := h.m.rt.getLive(tenant, ref)
	if !ok {
		t.Fatal("the run has no live handle")
	}
	var echoed string
	waitFor(t, "the replay in the stream", func() bool {
		for _, f := range lr.ring.readFrom(0).frames {
			var frame struct {
				Type     string `json:"type"`
				IsReplay bool   `json:"isReplay"`
				InputID  string `json:"input_id"`
			}
			if json.Unmarshal(f.Data, &frame) == nil && frame.Type == "user" && frame.IsReplay {
				echoed = frame.InputID
				return true
			}
		}
		return false
	})
	list := h.do("GET", base+"/checkpoints", admin, tenantHdr(tenant))
	turns, _ := list.body["turns"].([]any)
	if list.code != http.StatusOK || len(turns) != 1 {
		t.Fatalf("checkpoints = %d %s, want one turn", list.code, list.raw)
	}
	if id, _ := turns[0].(map[string]any)["input_id"].(string); id == "" || id != echoed {
		t.Fatalf("the turn names input %q and its message %q: want the same id", id, echoed)
	}
}

// The trace: «go» begins turn 1; «go» sent into the running turn begins
// none; the turn is interrupted; a third «go» goes before the interrupted turn's end is
// read. The engine keeps no turn while an accepted turn's end is unread, so the third
// message keeps none, turn 1 keeps every change until its end, and an edit of the second
// or the third message finds no turn rather than another one's files.
func TestAMessageBeforeTheInterruptedTurnsEndKeepsNoTurn(t *testing.T) {
	checkpointEveryTurn(t)
	h, fr, admin, tenant := attachHTTPHarness(t, WithCheckpointRoot(t.TempDir()))
	fr.initSID = "interrupted-checkpoint-session"
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json"})
	proc := fr.lastProc()
	base := "/v1/m/sessions/runs/" + ref
	folder := h.do("GET", base, admin, tenantHdr(tenant)).body["workspace_path"].(string)
	say := func() <-chan resp {
		done := make(chan resp, 1)
		go func() {
			done <- h.doJSON("POST", base+"/input", admin, map[string]any{"text": "go"}, tenantHdr(tenant))
		}()
		return done
	}
	accepted := func(done <-chan resp) {
		t.Helper()
		if r := <-done; r.code != http.StatusAccepted {
			t.Fatalf("message = %d %s", r.code, r.raw)
		}
	}
	accepted(say())
	waitFor(t, "the first message reached the child", func() bool { return proc.sentCount() == 1 })
	accepted(say())
	waitFor(t, "the second message reached the child", func() bool { return proc.sentCount() == 2 })
	seen := claudeProtocolStub(t, proc, "success")
	if r := h.doJSON("POST", base+"/interrupt", admin, nil, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("interrupt = %d %s", r.code, r.raw)
	}
	<-seen
	third := say()
	if err := os.WriteFile(filepath.Join(folder, "late.txt"), []byte("written before the turn ended\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The interrupted turn's end, read after the third message was taken (the engine
	// holds its write until that end; nothing outside shows the request has reached
	// that wait, so the end comes a moment later); then the second's and the third's.
	time.Sleep(300 * time.Millisecond)
	proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
	accepted(third)
	waitFor(t, "the third message reached the child", func() bool { return proc.sentCount() == 4 })
	proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
	proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
	waitFor(t, "the turns ended", func() bool {
		q := h.do("GET", base+"/queue", admin, tenantHdr(tenant))
		return q.code == http.StatusOK && q.body["hold"] == nil
	})
	proc.mu.Lock()
	first := proc.sent[0]
	proc.mu.Unlock()
	var sent struct {
		UUID string `json:"uuid"`
	}
	_ = json.Unmarshal(first, &sent)
	list := h.do("GET", base+"/checkpoints", admin, tenantHdr(tenant))
	turns, _ := list.body["turns"].([]any)
	if list.code != http.StatusOK || len(turns) != 1 {
		t.Fatalf("checkpoints = %d %s, want only the first message's turn", list.code, list.raw)
	}
	turn := turns[0].(map[string]any)
	if id, _ := turn["input_id"].(string); id == "" || id != sent.UUID {
		t.Fatalf("the turn names input %q, want the first message's %q", id, sent.UUID)
	}
	if files, _ := turn["files"].([]any); len(files) != 1 || files[0].(map[string]any)["path"] != "late.txt" {
		t.Fatalf("turn 1 changed %v, want late.txt", turn["files"])
	}
}

// «Edit from here» on a session in its own worktree: a fork at its second
// message starts in a new worktree that holds the files of that moment, the source's
// checkpoint before that message, not the registered folder's checkout. Only the source's
// launcher forks it; anyone else, like a missing session or turn, gets 404.
func TestForkOfAWorktreeSessionStartsAtItsCheckpoint(t *testing.T) {
	testForkStartsAtTheCheckpoint(t, true)
}

// The same fork of a session that ran in the registered folder itself: the fork gets its own
// worktree at that message, and the shared folder is left as it is, never rewound.
func TestForkOfARegisteredFolderSessionLeavesTheFolder(t *testing.T) {
	testForkStartsAtTheCheckpoint(t, false)
}

func testForkStartsAtTheCheckpoint(t *testing.T, sourceInWorktree bool) {
	checkpointEveryTurn(t)
	repo := gitRepoFixture(t)
	cpRoot := t.TempDir()
	fr := &fakeRunner{initSID: "sess-fork-source"}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()), WithCheckpointRoot(cpRoot))
	if err := m.UseSessionWorktrees(t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "fork")
	wr := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": repo, "name": "repo"}, tenantHdr(tenant))
	ws, _ := wr.body["workspace_ref"].(string)
	if wr.code != http.StatusCreated || ws == "" {
		t.Fatalf("workspace = %d %s", wr.code, wr.raw)
	}
	create := func(extra map[string]any) resp {
		t.Helper()
		body := map[string]any{"provider_profile_ref": ensureRuntimeTestProfileRef(t, m, tenant), "transport": "stream-json", "permission_mode": "default",
			"isolation": "native", "workspace_ref": ws, "worktree": true}
		for k, v := range extra {
			body[k] = v
		}
		return h.doJSON("POST", "/v1/m/sessions/runs", admin, body, tenantHdr(tenant))
	}
	src := create(map[string]any{"name": "source", "worktree": sourceInWorktree})
	ref, _ := src.body["run_ref"].(string)
	folder, _ := src.body["workspace_path"].(string)
	if src.code != http.StatusCreated || folder == "" || (folder == repo) == sourceInWorktree {
		t.Fatalf("source in a worktree = %d %s", src.code, src.raw)
	}
	proc := fr.lastProc()
	base := "/v1/m/sessions/runs/" + ref
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	say := func(text string, sent int) {
		t.Helper()
		if r := h.doJSON("POST", base+"/input", admin, map[string]any{"text": text}, tenantHdr(tenant)); r.code != http.StatusAccepted {
			t.Fatalf("message %q = %d %s", text, r.code, r.raw)
		}
		waitFor(t, "the message reached the child", func() bool { return proc.sentCount() == sent })
	}
	endTurn := func() {
		t.Helper()
		proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
		waitFor(t, "the turn ended", func() bool {
			q := h.do("GET", base+"/queue", admin, tenantHdr(tenant))
			return q.code == http.StatusOK && q.body["hold"] == nil
		})
	}
	say("first", 1)
	write("a.txt", "after the first message\n")
	write("b.txt", "made by the first message\n")
	endTurn()
	say("second", 2)
	write("a.txt", "after the second message\n")
	if err := os.Remove(filepath.Join(folder, "b.txt")); err != nil {
		t.Fatal(err)
	}
	write("c.txt", "made by the second message\n")
	endTurn()

	fr.initSID = "sess-fork"
	fork := create(map[string]any{"name": "fork", "from_checkpoint": map[string]any{"run": ref, "turn": 2}})
	forked, _ := fork.body["workspace_path"].(string)
	if fork.code != http.StatusCreated || forked == "" || forked == folder || forked == repo {
		t.Fatalf("fork at the second message = %d %s, want a new worktree", fork.code, fork.raw)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(forked, name))
		if err != nil {
			return "<missing>"
		}
		return string(b)
	}
	if a, b, c := read("a.txt"), read("b.txt"), read("c.txt"); a != "after the first message\n" || b != "made by the first message\n" || c != "<missing>" {
		t.Fatalf("the fork holds a=%q b=%q c=%q, want the files as the second message found them", a, b, c)
	}
	if a, err := os.ReadFile(filepath.Join(folder, "a.txt")); err != nil || string(a) != "after the second message\n" {
		t.Fatalf("the source's folder holds a=%q (%v) after the fork, want it untouched", a, err)
	}
	if _, err := os.Stat(filepath.Join(folder, "c.txt")); err != nil {
		t.Fatalf("the source's folder lost c.txt to the fork: %v", err)
	}

	// Another person's session answers as a missing one, and so does a turn it never had.
	rec, err := m.loadRun(context.Background(), tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		from map[string]any
	}{
		{"a missing session", map[string]any{"run": "no-such-run", "turn": 1}},
		{"a turn it never had", map[string]any{"run": ref, "turn": 9}},
	} {
		if r := create(map[string]any{"from_checkpoint": c.from}); r.code != http.StatusNotFound {
			t.Errorf("fork from %s = %d %s, want 404", c.name, r.code, r.raw)
		}
	}
	// Each answer the console acts on has its own code, so it never reads a message.
	if r := create(map[string]any{"from_checkpoint": map[string]any{"run": ref, "turn": 9}}); answeredCode(r.body) != "checkpoint_not_found" {
		t.Errorf("fork from a turn it never had answers %s, want code checkpoint_not_found", r.raw)
	}
	editCheckpointTurns(t, m, tenant, ref, func(turns []checkpointTurn) []checkpointTurn {
		if len(turns) < 2 {
			t.Fatalf("turns = %v, want 2", turns)
		}
		turns[1].Start = strings.Repeat("a", len(turns[1].Start)) // a tree the repository no longer has
		return turns
	})
	if r := create(map[string]any{"from_checkpoint": map[string]any{"run": ref, "turn": 2}}); r.code != http.StatusInternalServerError || answeredCode(r.body) != "checkpoint_files_gone" {
		t.Errorf("fork from a pruned checkpoint = %d %s, want 500 checkpoint_files_gone", r.code, r.raw)
	}
	plain := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": t.TempDir(), "name": "plain"}, tenantHdr(tenant))
	pr, _ := plain.body["workspace_ref"].(string)
	if r := create(map[string]any{"workspace_ref": pr}); r.code != http.StatusUnprocessableEntity || answeredCode(r.body) != "not_a_git_repository" {
		t.Errorf("a worktree in a folder that is not a Git repository = %d %s, want 422 not_a_git_repository", r.code, r.raw)
	}
	if err := m.Data.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec[colRunLauncherUserID] = model.NewID().String()
		_, err = runs.Update(context.Background(), rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if r := create(map[string]any{"from_checkpoint": map[string]any{"run": ref, "turn": 2}}); r.code != http.StatusNotFound {
		t.Fatalf("fork of another person's session = %d %s, want 404", r.code, r.raw)
	}
}

// answeredCode is the code of an error answer, which the API nests under "error".
func answeredCode(body map[string]any) any {
	e, _ := body["error"].(map[string]any)
	return e["code"]
}

// One turn whose snapshot is gone must not take the list down with it: the list
// still answers 200 with every turn, the turn that cannot be read has no files and says
// so, and the turns before it keep theirs.
func TestTurnCheckpointsAnswerWhenOneTurnCannotBeRead(t *testing.T) {
	checkpointEveryTurn(t)
	cpRoot := t.TempDir()
	h, fr, admin, tenant := attachHTTPHarness(t, WithCheckpointRoot(cpRoot))
	fr.initSID = "unreadable-turn-session"
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json"})
	proc := fr.lastProc()
	base := "/v1/m/sessions/runs/" + ref
	run := h.do("GET", base, admin, tenantHdr(tenant))
	folder, _ := run.body["workspace_path"].(string)
	if folder == "" {
		t.Fatalf("run has no folder: %s", run.raw)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	say := func(text string, sent int) {
		t.Helper()
		if r := h.doJSON("POST", base+"/input", admin, map[string]any{"text": text}, tenantHdr(tenant)); r.code != http.StatusAccepted {
			t.Fatalf("message %q = %d %s", text, r.code, r.raw)
		}
		waitFor(t, "the message reached the child", func() bool { return proc.sentCount() == sent })
	}
	say("first", 1)
	write("a.txt", "made by the first message\n")
	proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
	waitFor(t, "the turn ended", func() bool {
		q := h.do("GET", base+"/queue", admin, tenantHdr(tenant))
		return q.code == http.StatusOK && q.body["hold"] == nil
	})
	say("second", 2)
	write("b.txt", "made by the second message\n")

	// The snapshot the second (open) turn starts from is no longer in the repository.
	editCheckpointTurns(t, h.m, tenant, ref, func(turns []checkpointTurn) []checkpointTurn {
		if len(turns) != 2 {
			t.Fatalf("turns = %v, want 2", turns)
		}
		turns[1].Start = strings.Repeat("a", len(turns[1].Start))
		return turns
	})

	list := h.do("GET", base+"/checkpoints", admin, tenantHdr(tenant))
	if list.code != http.StatusOK || list.body["available"] != true {
		t.Fatalf("checkpoints = %d %s, want 200 with the turns", list.code, list.raw)
	}
	got, _ := list.body["turns"].([]any)
	if len(got) != 2 {
		t.Fatalf("turns = %s, want both", list.raw)
	}
	first, second := got[0].(map[string]any), got[1].(map[string]any)
	firstFiles, _ := first["files"].([]any)
	if first["prompt"] != "first" || len(firstFiles) != 1 || first["files_unreadable"] != nil {
		t.Fatalf("first turn = %v, want its a.txt and no marker", first)
	}
	secondFiles, ok := second["files"].([]any)
	if second["prompt"] != "second" || !ok || len(secondFiles) != 0 || second["files_unreadable"] != true {
		t.Fatalf("second turn = %v, want no files and files_unreadable true", second)
	}
}

// A turn's side of a file is served for what the session's turns list (a closed turn's
// files, and what the session changed from its first checkpoint to now) and for nothing else
// of the folder: a file no turn changed answers, at any
// side, as a file the folder does not hold.
func TestATurnServesOnlyTheFilesTheSessionChanged(t *testing.T) {
	checkpointEveryTurn(t)
	h, fr, admin, tenant := attachHTTPHarness(t, WithCheckpointRoot(t.TempDir()))
	fr.initSID = "turn-reads"
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json", "name": "turn reads"})
	proc := fr.lastProc()
	base := "/v1/m/sessions/runs/" + ref
	run := h.do("GET", base, admin, tenantHdr(tenant))
	folder, _ := run.body["workspace_path"].(string)
	if folder == "" {
		t.Fatalf("run has no folder: %s", run.raw)
	}
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(folder, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	say := func(text string, sent int) {
		t.Helper()
		if r := h.doJSON("POST", base+"/input", admin, map[string]any{"text": text}, tenantHdr(tenant)); r.code != http.StatusAccepted {
			t.Fatalf("message %q = %d %s", text, r.code, r.raw)
		}
		waitFor(t, "the message reached the child", func() bool { return proc.sentCount() == sent })
	}
	endTurn := func() {
		proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
		waitFor(t, "the turn ended", func() bool {
			q := h.do("GET", base+"/queue", admin, tenantHdr(tenant))
			return q.code == http.StatusOK && q.body["hold"] == nil
		})
	}
	side := func(turn int, side, path string) resp {
		t.Helper()
		return h.do("GET", base+"/changes/file?turn="+strconv.Itoa(turn)+"&side="+side+"&path="+url.QueryEscape(path), admin, tenantHdr(tenant))
	}
	want := func(r resp, code int, what string) {
		t.Helper()
		if r.code != code {
			t.Fatalf("%s = %d %s, want %d", what, r.code, r.raw, code)
		}
		if code == http.StatusNotFound && strings.Contains(r.raw, "untouched") {
			t.Fatalf("%s refused but carried the file: %s", what, r.raw)
		}
	}

	write("a.txt", "v1\n")
	write("keep/b.txt", "b1\n")
	write("other.txt", "untouched\n")
	say("first", 1)
	write("a.txt", "v2\n")
	endTurn()
	// The open turn lists what changed from its start to now.
	want(side(1, "start", "a.txt"), http.StatusOK, "the first turn's start of a file it changed")
	want(side(1, "current", "a.txt"), http.StatusOK, "the current side of a file the first turn changed")
	want(side(1, "start", "other.txt"), http.StatusNotFound, "the first turn's start of a file no turn changed")
	want(side(1, "current", "other.txt"), http.StatusNotFound, "the current side of a file no turn changed")

	say("second", 2)
	if err := os.Remove(filepath.Join(folder, "keep", "b.txt")); err != nil {
		t.Fatal(err)
	}
	endTurn()
	// The first turn is closed with its files; the session's changes now hold the deletion.
	want(side(1, "end", "a.txt"), http.StatusOK, "the closed first turn's end of a file it changed")
	want(side(2, "start", "keep/b.txt"), http.StatusOK, "the second turn's start of a file it deleted")
	want(side(1, "start", "other.txt"), http.StatusNotFound, "the closed first turn's start of a file no turn changed")
	want(side(2, "end", "other.txt"), http.StatusNotFound, "the second turn's end of a file no turn changed")
	want(side(2, "current", "other.txt"), http.StatusNotFound, "the current side of a file no turn changed, after two turns")
}
