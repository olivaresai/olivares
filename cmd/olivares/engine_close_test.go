// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

// closeStuckSource is a source whose Gather does not end when the runtime cancels it: the
// shape of a module or source still working when the engine is asked to close.
type closeStuckSource struct {
	entered chan struct{}
	release chan struct{}
}

func (s *closeStuckSource) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{Name: "test.close-stuck", Type: sdk.TypeSource, APIVersion: sdk.APIVersion}
}
func (s *closeStuckSource) Open(context.Context, sdk.Config) error { return nil }
func (s *closeStuckSource) Gather(context.Context, sdk.Sink) error {
	close(s.entered)
	<-s.release
	return nil
}
func (s *closeStuckSource) Close(context.Context) error { return nil }

// Close waits for the runtime to stop, up to runtimeStopBound, and when something did not stop
// it returns that error: the store is closed (no new work is admitted) but never reported as
// closed clean while a writer is alive. A reopen after a Close that returned nil met
// SQLITE_BUSY in the race sweep: Close used to give the runtime 5 s and drop its result.
func TestEngineCloseReportsWorkThatDidNotStop(t *testing.T) {
	dir := t.TempDir()
	eng, err := boot(context.Background(), bootConfig{DataDir: dir, Engine: "sqlite", DSN: filepath.Join(dir, "olivares.db"),
		Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	src := &closeStuckSource{entered: make(chan struct{}), release: make(chan struct{})}
	defer close(src.release)
	if err := eng.rt.AddSourceLive(context.Background(), src, sdk.Config{}, "tenant", 0); err != nil {
		_ = eng.Close()
		t.Fatal(err)
	}
	select {
	case <-src.entered:
	case <-time.After(testHangBound):
		_ = eng.Close()
		t.Fatal("the stuck source's Gather never ran")
	}
	// A loop of the engine's own that ignores its cancellation, holding the store meanwhile.
	release := make(chan struct{})
	defer close(release)
	_ = eng.hostMetricsLoop.stop(context.Background()) // the test's loop takes its place
	eng.hostMetricsLoop = newEngineLoop("a test loop that ignores cancellation")
	eng.hostMetricsLoop.Go(func(context.Context) { <-release })
	started := time.Now()
	err = eng.Close()
	// The loops' share is half the bound; the runtime's sources then wait half of the rest.
	if elapsed, least := time.Since(started), runtimeStopBound/2; elapsed < least {
		t.Errorf("Close returned after %s, before the loops' share %s: it did not wait for its loop", elapsed, least)
	}
	if err == nil {
		t.Fatal("Close returned nil with a source still running: a clean close a writer contradicts")
	}
	for _, want := range []string{"the sources did not stop within the stop bound",
		"a test loop that ignores cancellation did not stop within the stop bound"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Close = %v, want it to name %q", err, want)
		}
	}
}

// One loop of the engine's that ignores its cancellation takes only the loops' share of the stop
// bound: the runtime still starts with the rest and stops its modules, which Close does not
// report. Before, the loop used the whole bound, the runtime started on an ended context, and
// every module's Stop was abandoned before it ran and named as not stopped. One run takes about
// runtimeStopBound/2 (15 s).
func TestEngineCloseStopsTheModulesAfterALoopThatDidNotStop(t *testing.T) {
	dir := t.TempDir()
	eng, err := boot(context.Background(), bootConfig{DataDir: dir, Engine: "sqlite", DSN: filepath.Join(dir, "olivares.db"),
		Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	modules := 0
	for _, c := range eng.rt.Status() {
		if c.Type == sdk.TypeModule && c.Status == runtime.StatusRunning {
			modules++
		}
	}
	if modules == 0 {
		_ = eng.Close()
		t.Fatal("the engine runs no module: the test would prove nothing")
	}
	release := make(chan struct{})
	defer close(release)
	_ = eng.hostMetricsLoop.stop(context.Background()) // the test's loop takes its place
	eng.hostMetricsLoop = newEngineLoop("a test loop that ignores cancellation")
	eng.hostMetricsLoop.Go(func(context.Context) { <-release })
	started := time.Now()
	err = eng.Close()
	elapsed := time.Since(started)
	if err == nil || !strings.Contains(err.Error(), "a test loop that ignores cancellation did not stop within the stop bound") {
		t.Fatalf("Close = %v, want the loop named", err)
	}
	if strings.Contains(err.Error(), "runtime: module ") || strings.Contains(err.Error(), "the sources did not stop") {
		t.Fatalf("Close = %v: the runtime was left no time after the loop, and its modules were reported", err)
	}
	if elapsed >= runtimeStopBound {
		t.Errorf("Close took %s, the whole stop bound %s: the loop was not held to its share", elapsed, runtimeStopBound)
	}
}

// Close stops every loop the engine started that uses the store and waits for it before it closes
// the store: a loop still reading when Close is called (the retirement pump's first pass reads the
// store at once) makes Close wait. Close then returns nil and the store is free: leaving WAL, which
// needs the store to itself, succeeds at once. Before, Close canceled the retirement pump and never
// waited, so a nil Close could leave a reader holding the store.
func TestEngineCloseWaitsForItsLoopsBeforeTheStore(t *testing.T) {
	dir := t.TempDir()
	dsn := filepath.Join(dir, "olivares.db")
	eng, err := boot(context.Background(), bootConfig{DataDir: dir, Engine: "sqlite", DSN: dsn,
		Version: "test", ServeMode: true, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	reading := make(chan struct{})
	finished := make(chan struct{})
	_ = eng.hostMetricsLoop.stop(context.Background()) // the test's loop takes its place
	eng.hostMetricsLoop = newEngineLoop("a test loop reading the store")
	eng.hostMetricsLoop.Go(func(ctx context.Context) {
		defer close(finished)
		_ = eng.store.System(context.Background(), func(store.SystemScope) error {
			close(reading)
			<-ctx.Done()
			time.Sleep(300 * time.Millisecond) // still in its read after it was canceled
			return nil
		})
	})
	select {
	case <-reading:
	case <-time.After(testHangBound):
		_ = eng.Close()
		t.Fatal("the test loop never started its read")
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("Close = %v, want nil: the loop ended inside the bound", err)
	}
	select {
	case <-finished:
	default:
		t.Fatal("Close returned while the loop was still reading the store")
	}
	if err := execOnClosedStore(dsn, "PRAGMA journal_mode=DELETE"); err != nil {
		t.Fatalf("the store is not free right after a Close that returned nil: %v", err)
	}
}
