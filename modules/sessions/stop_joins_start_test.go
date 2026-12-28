// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// The engine closes the store once its modules have stopped. What Start left running beside it reads
// that store, so Stop ends it and waits: a store that closed without an error has no reader left.
func TestStopWaitsForWhatStartLeftRunning(t *testing.T) {
	m, _, _, _ := newRuntimeHarness(t)
	var logs bytes.Buffer
	m.log = slog.New(slog.NewTextHandler(&logs, nil))
	background := []string{"nameRefusedFolders", "maskForwardedValuesLeftBefore"}
	entered := make(chan string, len(background))
	var mu sync.Mutex
	var ended []string
	m.rt.ApprovalRecoveryTenants = func(ctx context.Context) ([]model.TenantID, error) {
		pcs := make([]uintptr, 8)
		frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
		caller, _ := frames.Next()
		i := slices.IndexFunc(background, func(name string) bool { return strings.HasSuffix(caller.Function, "."+name) })
		if i < 0 {
			return nil, nil // Start itself asks
		}
		entered <- background[i]
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond) // a store call that is ending
		mu.Lock()
		ended = append(ended, background[i])
		mu.Unlock()
		return nil, ctx.Err()
	}
	if err := m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range background {
		select {
		case <-entered:
		case <-time.After(30 * time.Second):
			t.Fatal("Start did not run its background work")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, name := range background {
		if !slices.Contains(ended, name) {
			t.Errorf("Stop returned while %s was still running", name)
		}
	}
	if strings.Contains(logs.String(), "cannot read the registered folders at start") {
		t.Errorf("a stop was logged as a failure to read the folders:\n%s", logs.String())
	}
}

// Background work that outlives the stop's bound reads a store that is about to close: Stop says so.
func TestStopSaysThatBackgroundWorkIsStillRunning(t *testing.T) {
	m, _, _, _ := newRuntimeHarness(t)
	if err := m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	m.startRunFollowUp(func() { <-release })
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := m.Stop(ctx)
	close(release)
	m.rt.followWG.Wait()
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "background work was still running") {
		t.Fatalf("Stop = %v, want the background work that was still running", err)
	}
}
