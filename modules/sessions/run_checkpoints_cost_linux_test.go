// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A checkpoint starts with every message: its cost is what the person waits before the tool
// gets the message. The cost in a small registered folder, with the folder judged and held
// for each one, is logged, and it stays far below the snapshot's deadline.
func TestACheckpointOfASmallFolderIsTakenQuickly(t *testing.T) {
	n := newCheckpointNode(t)
	ctx := context.Background()
	rec, err := n.m.loadRun(ctx, n.tenant, n.ref)
	if err != nil {
		t.Fatal(err)
	}
	const messages = 21
	took := make([]time.Duration, 0, messages)
	for i := 0; i < messages; i++ {
		if err := os.WriteFile(filepath.Join(n.b, "a.txt"), []byte(strconv.Itoa(i)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		keep := n.m.beginCheckpoint(ctx, n.tenant, n.ref, "message", "", rec)
		took = append(took, time.Since(start))
		keep(keepNotTaken)
	}
	if kept := n.keptNames(); !strings.Contains(kept, "a.txt") {
		t.Fatalf("no checkpoint was taken, so nothing was measured: %q", kept)
	}
	slices.Sort(took)
	t.Logf("beginCheckpoint over %d messages: fastest %s, median %s, slowest %s", messages, took[0], took[messages/2], took[messages-1])
	if median := took[messages/2]; median > 2*time.Second {
		t.Errorf("a checkpoint of a one-file folder takes %s (median), want it far below its %s deadline", median, checkpointDeadline)
	}
}

// Each git the engine starts is confined, so each one costs a start of the engine's own
// program besides git's, and a message waits for all of a snapshot's. A session's first
// snapshot takes three (the repository, the snapshot, its ref) and a later one two.
func TestACheckpointStartsFewGits(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("SKIPPED, not passed: git is not installed")
	}
	ctx, folder, dir := context.Background(), t.TempDir(), t.TempDir()
	root, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	starts := recordGitStarts(t)
	last := snapshotCache{Entries: map[string]snapshotEntry{}}
	for i, want := range []int{3, 2} {
		if err := os.WriteFile(filepath.Join(folder, "a.txt"), []byte(strconv.Itoa(i)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := len(starts())
		repo, err := ensureCheckpointRepo(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		tree, now, err := snapshotFolder(ctx, dir, repo, root, last, nil)
		if err != nil {
			t.Fatal(err)
		}
		if ran := starts()[before:]; len(ran) != want {
			t.Errorf("snapshot %d started %d gits, want %d: %v", i+1, len(ran), want, ran)
		}
		// The tree the snapshot names is the one git holds, with the file as it is now.
		held, err := gitOK(checkpointGit(ctx, repo), repo, "--git-dir="+repo, "rev-parse", "--verify", checkpointSnapRef+"^{tree}")
		if err != nil || strings.TrimSpace(held) != tree {
			t.Errorf("snapshot %d named tree %s, git holds %s (%v)", i+1, tree, strings.TrimSpace(held), err)
		}
		if text, err := gitOK(checkpointGit(ctx, repo), repo, "--git-dir="+repo, "cat-file", "-p", tree+":a.txt"); err != nil || text != strconv.Itoa(i)+"\n" {
			t.Errorf("snapshot %d holds a.txt = %q (%v), want %d", i+1, text, err, i)
		}
		last = now
	}
}
