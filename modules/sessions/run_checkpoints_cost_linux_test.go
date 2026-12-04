// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"os"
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
