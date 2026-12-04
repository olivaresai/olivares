// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/store"
)

// closeHangGuard is how long a test waits for a Close that must return within a bound of a few
// milliseconds before it says Close hung. It never paces the test: a Close that returns ends
// the wait at once.
const closeHangGuard = 30 * time.Second

// closeReturns runs closeFn and returns its error, failing the test if it does not return.
func closeReturns(t *testing.T, what string, closeFn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- closeFn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(closeHangGuard):
		t.Fatalf("%s did not return: a step that does not finish holds Close", what)
		return nil
	}
}

// A step of Close that does not return within its bound is named in the error and left behind,
// and Close goes on: the steps released with it still run. A step's own error is returned with
// its name, and steps that all return give nil. No assertion depends on a step finishing within
// the 20 ms bound: a step that must finish is asserted in a call bounded by the hang guard, or
// waited for on a channel.
func TestCloseWithinNamesAStepThatDoesNotReturnAndGoesOn(t *testing.T) {
	failing := closeStep{"the failing exporter", func() error { return errors.New("flush refused") }}
	quick := closeStep{"the quick broker", func() error { return nil }}
	err := closeReturns(t, "closeWithin", func() error { return closeWithin(closeHangGuard, failing, quick) })
	switch {
	case err == nil || !strings.Contains(err.Error(), "the failing exporter") || !strings.Contains(err.Error(), "flush refused"):
		t.Errorf("closeWithin = %v, want the failing step's error with its name", err)
	case strings.Contains(err.Error(), "the quick broker") || strings.Contains(err.Error(), "did not close"):
		t.Errorf("closeWithin = %v, names a step that closed", err)
	}
	if err := closeReturns(t, "closeWithin", func() error { return closeWithin(closeHangGuard, quick) }); err != nil {
		t.Errorf("closeWithin of steps that all close = %v, want nil", err)
	}

	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	ran := make(chan struct{})
	err = closeReturns(t, "closeWithin", func() error {
		return closeWithin(20*time.Millisecond,
			closeStep{"the stuck pool", func() error { <-release; return nil }},
			closeStep{"the released broker", func() error { close(ran); return nil }},
		)
	})
	if err == nil || !strings.Contains(err.Error(), "the stuck pool did not close within 20ms") {
		t.Errorf("closeWithin = %v, want the stuck step named with its bound", err)
	}
	select {
	case <-ran:
	case <-time.After(closeHangGuard):
		t.Error("a step released beside a stuck one did not run")
	}
}

// blockingBus is a bus whose Close does not return until released, as an in-process bus whose
// subscriber's handler ignores the bus context.
type blockingBus struct {
	eventbus.Bus
	release, closed chan struct{}
}

func (b blockingBus) Close() error {
	<-b.release
	defer close(b.closed)
	if b.Bus != nil {
		return b.Bus.Close()
	}
	return nil
}

// blockingCloseStore is a store whose Close does not return until released, as a database whose
// queries in flight do not end.
type blockingCloseStore struct {
	store.Store
	release, closed chan struct{}
}

func (s blockingCloseStore) Close() error {
	<-s.release
	defer close(s.closed)
	return s.Store.Close()
}

// The engine's Close bounds the bus's close and the store's: a bus whose handler never returns
// and a store whose queries never end are named in Close's error, and Close returns within the
// bounds injected here instead of holding the stop until the supervisor kills the process.
func TestEngineCloseGoesOnPastABusAndAStoreThatDoNotClose(t *testing.T) {
	data := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	eng, err := boot(ctx, bootConfig{Engine: "sqlite", DSN: filepath.Join(data, "olivares.db"), DataDir: data, Version: "close-test", Logger: discardLog(), NoIngest: true})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	// The cleanup releases the stuck closes and waits for them, so the real bus and store
	// are closed before the data directory is removed.
	release, busClosed, storeClosed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		close(release)
		for _, closed := range []chan struct{}{busClosed, storeClosed} {
			select {
			case <-closed:
			case <-time.After(closeHangGuard):
				t.Error("a released close did not finish")
			}
		}
	})
	eng.bus = blockingBus{Bus: eng.bus, release: release, closed: busClosed}
	eng.store = blockingCloseStore{Store: eng.store, release: release, closed: storeClosed}
	eng.releaseBound, eng.storeCloseBound = 20*time.Millisecond, 20*time.Millisecond

	err = closeReturns(t, "the engine's Close", eng.Close)
	if err == nil {
		t.Fatal("Close = nil, want the bus and the store named")
	}
	for _, want := range []string{"the event bus did not close within 20ms", "the store did not close within 20ms"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Close = %v, want %q", err, want)
		}
	}
}
