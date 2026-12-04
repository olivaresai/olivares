// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// lockedBuffer is a log sink safe for the test's reads.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// serve waits for the loops it runs beside its listeners (the SIGHUP reload, the MCP gateway's
// task sweep) only within what is left of the drain's budget: a loop that ends in time is waited
// for; one still running when the budget is spent is named at WARN and the wait takes no more time.
func TestServeLoopsWaitWithinTheDrain(t *testing.T) {
	var logs lockedBuffer
	log := slog.New(slog.NewTextHandler(&logs, nil))

	ending := make(chan struct{})
	go func() {
		time.Sleep(100 * time.Millisecond)
		close(ending)
	}()
	waitServeLoops(time.Now().Add(shutdownDrainBudget), log, serveLoop{"a loop that ends", ending}, serveLoop{"a loop never started", nil})
	select {
	case <-ending:
	default:
		t.Fatal("waitServeLoops returned before a loop that ends inside the drain had ended")
	}
	if strings.Contains(logs.String(), "did not stop") {
		t.Fatalf("a loop that ended in time was reported: %s", logs.String())
	}

	stuck := make(chan struct{})
	defer close(stuck)
	spent := time.Now().Add(-time.Second) // the drain's deadline has already passed
	started := time.Now()
	waitServeLoops(spent, log, serveLoop{"a loop that ignores its cancellation", stuck})
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("waitServeLoops waited %s past a drain budget already spent: time of its own", elapsed)
	}
	if !strings.Contains(logs.String(), "a loop that ignores its cancellation did not stop") {
		t.Fatalf("the loop still running was not named: %s", logs.String())
	}
}
