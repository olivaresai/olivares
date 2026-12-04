// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A message waits for its checkpoint under the run's lock, and a stop waits for the same
// lock. The wait has a ceiling far below what a person tolerates: past it the message goes
// to the tool and its checkpoint is delayed, and the conversation says so. A stop issued
// while the message waits is not held behind the snapshot: it ends it, however long the
// snapshot was allowed, and the message is delivered without a checkpoint just before the
// stop.
//
// The folder holds one file of 64 GiB (nothing on disk): reading it cannot finish in any
// deadline a message could afford.
func TestCheckpointNeverDelaysTheTurnOrTheStop(t *testing.T) {
	t.Run("the bound as shipped", func(t *testing.T) {
		messageAndStop(t)
	})
	t.Run("a snapshot allowed a minute", func(t *testing.T) {
		was := checkpointDeadline
		checkpointDeadline = time.Minute
		t.Cleanup(func() { checkpointDeadline = was })
		messageAndStop(t)
	})
}

// messageAndStop sends a message into a folder whose snapshot cannot finish and stops the
// session while the snapshot runs: both answer in under a second, and the conversation is
// told once that the turn has no checkpoint (the stop came while the message waited) or
// that it is delayed (the deadline passed first).
func messageAndStop(t *testing.T) {
	n := newCheckpointNode(t)
	n.checkpointIdle()
	if err := sparseFile(filepath.Join(n.b, "disk.img"), int64(64)<<30); err != nil {
		t.Skipf("SKIPPED, not passed: no file of 64 GiB can be made here: %v", err)
	}
	lr, ok := n.m.rt.getLive(n.tenant, n.ref)
	if !ok {
		t.Fatal("the run is not live")
	}
	type answer struct {
		code int
		took time.Duration
	}
	messaged := make(chan answer, 1)
	go func() {
		start := time.Now()
		r := n.h.doJSON(http.MethodPost, n.base+"/input", n.admin, map[string]any{"text": "hello"}, n.hdr)
		messaged <- answer{r.code, time.Since(start)}
	}()
	// The snapshot is running when the stop comes.
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	stop := n.h.do(http.MethodPost, n.base+"/stop", n.admin, n.hdr)
	stopTook := time.Since(start)
	if stop.code != http.StatusOK {
		t.Fatalf("stop = %d %.200s", stop.code, stop.raw)
	}
	if stopTook > time.Second {
		t.Errorf("a stop issued during the message's snapshot took %s, want under 1 s", stopTook)
	}

	got := <-messaged
	if got.code != http.StatusAccepted {
		t.Fatalf("message = %d, want 202 (the stop came after it was taken)", got.code)
	}
	if got.took > time.Second {
		t.Errorf("a message into a folder whose snapshot cannot finish took %s to reach the tool, want under 1 s", got.took)
	}
	if told := checkpointNotices(lr, "checkpoint_not_taken") + checkpointNotices(lr, "checkpoint_delayed"); told != 1 {
		t.Errorf("the conversation was told %d times that the turn has no checkpoint or a delayed one, want once", told)
	}
	n.checkpointIdle()
	// The turn keeps its number, listed as failed and why.
	turns := n.checkpointTurns()
	if len(turns) != 1 || turns[0]["seq"] != float64(1) || turns[0]["checkpoint"] != "failed" || turns[0]["checkpoint_reason"] == nil {
		t.Errorf("the turns after a stop during the message's snapshot = %v, want turn 1, failed with a reason", turns)
	}
}

// The message's own snapshot re-reads only what changed since the background pass that
// runs after every turn: a folder whose first read passes the
// bound gets a delayed checkpoint for the message that finds it cold, and the next
// message's is read within the bound.
func TestCheckpointWarmPassBringsTheNextMessageWithinTheBound(t *testing.T) {
	n := newCheckpointNode(t)
	n.warmed()
	// A file older than the snapshot's racy window, so a pass that read it may trust its
	// stat afterwards. 4 GiB, nothing on disk: git hashes every byte of it, which takes
	// seconds on any host, so the cold read cannot fit in the bound.
	big := filepath.Join(n.b, "disk.img")
	if err := sparseFile(big, int64(4)<<30); err != nil {
		t.Skipf("SKIPPED, not passed: no file of 4 GiB can be made here: %v", err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(big, old, old); err != nil {
		t.Fatal(err)
	}
	lr, ok := n.m.rt.getLive(n.tenant, n.ref)
	if !ok {
		t.Fatal("the run is not live")
	}

	if !n.say("cold") {
		t.Fatal("the session did not take the first message")
	}
	if told := checkpointNotices(lr, "checkpoint_delayed"); told != 1 {
		t.Fatalf("the first message into the cold folder was told %d times that its checkpoint is delayed, want once (the cold read fit in %s on this host?)", told, checkpointDeadline)
	}
	n.endTurn()
	// The large file was written just before the message, so the delayed snapshot cannot
	// keep it (it fails); the pass after the turn's end reads it once.
	waitFor(t, "a background pass read the large file", func() bool {
		return strings.Contains(n.snapshotCache(), `"disk.img"`)
	})
	n.checkpointIdle()

	start := time.Now()
	if !n.say("warm") {
		t.Fatal("the session did not take the second message")
	}
	took := time.Since(start)
	if told := checkpointNotices(lr, "checkpoint_delayed"); told != 1 {
		t.Errorf("the second message, after the background pass, was told its checkpoint is delayed (it took %s)", took)
	}
	list := n.h.do(http.MethodGet, n.base+"/checkpoints", n.admin, n.hdr)
	turns, _ := list.body["turns"].([]any)
	if list.code != http.StatusOK || len(turns) != 2 {
		t.Fatalf("checkpoints = %d %.300s, want two turns: the cold message's and the second", list.code, list.raw)
	}
	if second, _ := turns[1].(map[string]any); second["seq"] != float64(2) || second["checkpoint"] != "complete" {
		t.Errorf("the second message's turn = %v, want turn 2 with a complete checkpoint", second)
	}
	if took > time.Second {
		t.Errorf("the second message took %s to reach the tool, want under 1 s", took)
	}
}

// checkpointNotices counts the conversation's checkpoint notices of code.
func checkpointNotices(lr *liveRun, code string) int {
	told := 0
	for _, f := range lr.ring.readFrom(0).frames {
		var notice struct{ Type, Code, Message string }
		if json.Unmarshal(f.Data, &notice) == nil && notice.Type == "olivares_notice" && notice.Code == code &&
			strings.Contains(notice.Message, "checkpoint") {
			told++
		}
	}
	return told
}

// snapshotCache is what the session's last snapshot read, as kept for the next one.
func (n *checkpointNode) snapshotCache() string {
	n.t.Helper()
	dir, err := n.m.checkpointRunDir(n.tenant, n.ref)
	if err != nil {
		n.t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, checkpointCacheFile))
	return string(raw)
}

// warmed waits for the background pass that starts when the session goes live to end: it
// has read the folder as it was made, before the test adds to it.
func (n *checkpointNode) warmed() {
	n.t.Helper()
	waitFor(n.t, "the pass at the session's start read the folder", func() bool {
		return strings.Contains(n.snapshotCache(), `"a.txt"`)
	})
	n.checkpointIdle()
}

// checkpointIdle waits until nothing holds the session's checkpoint repository.
func (n *checkpointNode) checkpointIdle() {
	n.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testHangBound)
	defer cancel()
	release, err := n.m.rt.lockRunContext(ctx, checkpointLockKey(n.tenant, n.ref))
	if err != nil {
		n.t.Fatalf("the session's checkpoint repository stayed held: %v", err)
	}
	release()
}
