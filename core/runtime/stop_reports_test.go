// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package runtime_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/sdk"
)

// stopModule is a module whose Stop does what the test says: wait for its context to end
// (a module that outlives the stop bound), panic, or return at once.
type stopModule struct {
	name    string
	outlive bool
	panics  bool
	stopped atomic.Bool
}

func (m *stopModule) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{Name: m.name, Type: sdk.TypeModule, APIVersion: sdk.APIVersion}
}
func (m *stopModule) Init(context.Context, sdk.Host) error { return nil }
func (m *stopModule) Start(context.Context) error          { return nil }
func (m *stopModule) Stop(ctx context.Context) error {
	defer m.stopped.Store(true)
	if m.panics {
		panic("stop boom")
	}
	if m.outlive {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

// hungModule's Stop ignores its context: it returns only when the test releases it.
type hungModule struct {
	name    string
	release chan struct{}
}

func (m *hungModule) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{Name: m.name, Type: sdk.TypeModule, APIVersion: sdk.APIVersion}
}
func (m *hungModule) Init(context.Context, sdk.Host) error { return nil }
func (m *hungModule) Start(context.Context) error          { return nil }
func (m *hungModule) Stop(context.Context) error {
	<-m.release
	return nil
}

// stuckSource is a source whose Gather does not end when its context does, until released.
type stuckSource struct {
	entered chan struct{}
	release chan struct{}
}

func (s *stuckSource) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{Name: "stuck.source", Type: sdk.TypeSource, APIVersion: sdk.APIVersion}
}
func (s *stuckSource) Open(context.Context, sdk.Config) error { return nil }
func (s *stuckSource) Gather(context.Context, sdk.Sink) error {
	close(s.entered)
	<-s.release
	return nil
}
func (s *stuckSource) Close(context.Context) error { return nil }

// Stop names what did not stop instead of returning nil: a module whose Stop outlived the bound,
// a module whose Stop panicked, sources whose goroutines outlived it. The teardown still runs to
// its end, so a module after the one that failed is still stopped. A caller that closes the store
// next (the engine's Close) must not report that close as clean.
func TestStopNamesWhatDidNotStop(t *testing.T) {
	for _, c := range []struct {
		name string
		mod  *stopModule
		want string
	}{
		{"a module whose Stop outlives the bound", &stopModule{name: "slow.module", outlive: true}, "module slow.module did not stop"},
		{"a module whose Stop panics", &stopModule{name: "panicky.module", panics: true}, "module panicky.module did not stop"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rt := runtime.New(runtime.Options{Logger: quiet()})
			// Registered first, so it stops LAST (reverse order): the clean one before it still stops.
			clean := &stopModule{name: "clean.module"}
			if err := rt.AddModule(c.mod, sdk.Config{}); err != nil {
				t.Fatal(err)
			}
			if err := rt.AddModule(clean, sdk.Config{}); err != nil {
				t.Fatal(err)
			}
			if err := rt.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := rt.Stop(ctx)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Stop = %v, want an error naming %q", err, c.want)
			}
			if c.mod.outlive && !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Stop = %v, want it to wrap the bound's deadline", err)
			}
			if !clean.stopped.Load() {
				t.Error("the teardown did not run to its end: the clean module was not stopped")
			}
			// The failing module's Stop was called. One that outlives the bound is abandoned at
			// the bound, which is what Stop promises, and returns on its own once its context
			// ends, possibly just after Stop did: wait for that, bounded, rather than read it
			// at once.
			for deadline := time.Now().Add(testHangBound); !c.mod.stopped.Load(); time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the failing module's Stop was never called, or never returned")
				}
			}
			if again := rt.Stop(context.Background()); again != nil {
				t.Errorf("a second Stop = %v, want the no-op nil", again)
			}
		})
	}

	t.Run("a module whose Stop ignores its context and never returns", func(t *testing.T) {
		rt := runtime.New(runtime.Options{Logger: quiet()})
		hung := &hungModule{name: "hung.module", release: make(chan struct{})}
		defer close(hung.release)
		clean := &stopModule{name: "clean.module"}
		// Registered last, so it stops FIRST; the hung one after it holds Stop only until the bound.
		if err := rt.AddModule(hung, sdk.Config{}); err != nil {
			t.Fatal(err)
		}
		if err := rt.AddModule(clean, sdk.Config{}); err != nil {
			t.Fatal(err)
		}
		if err := rt.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		const bound = time.Second
		ctx, cancel := context.WithTimeout(context.Background(), bound)
		defer cancel()
		started := time.Now()
		err := rt.Stop(ctx)
		if elapsed := time.Since(started); elapsed > testHangBound {
			t.Fatalf("Stop waited %s for a module that never returns", elapsed)
		}
		if err == nil || !strings.Contains(err.Error(), "module hung.module did not stop") || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Stop = %v, want the hung module named, past the bound", err)
		}
		if !clean.stopped.Load() {
			t.Error("the module before the hung one was not stopped")
		}
	})

	// A source that ignores cancellation takes only its share of the bound: the module after
	// it still gets time to stop, inside the bound, and is not reported. Before, the source
	// used the whole bound and the module's Stop started on an ended context, abandoned before
	// it ran and still running when Stop returned.
	t.Run("sources that outlive the bound", func(t *testing.T) {
		rt := runtime.New(runtime.Options{Logger: quiet()})
		clean := &stopModule{name: "clean.module"}
		if err := rt.AddModule(clean, sdk.Config{}); err != nil {
			t.Fatal(err)
		}
		if err := rt.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		src := &stuckSource{entered: make(chan struct{}), release: make(chan struct{})}
		if err := rt.AddSourceLive(context.Background(), src, sdk.Config{}, "tenant", 0); err != nil {
			t.Fatal(err)
		}
		defer close(src.release)
		select {
		case <-src.entered:
		case <-time.After(testHangBound):
			t.Fatal("the source's Gather never ran")
		}
		const bound = time.Second
		ctx, cancel := context.WithTimeout(context.Background(), bound)
		defer cancel()
		started := time.Now()
		err := rt.Stop(ctx)
		if err == nil || !strings.Contains(err.Error(), "the sources did not stop within the stop bound") ||
			!errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Stop = %v, want the sources named, wrapping the bound's deadline", err)
		}
		if strings.Contains(err.Error(), "clean.module") {
			t.Errorf("Stop = %v: the module that stops at once is reported as not stopped", err)
		}
		if !clean.stopped.Load() {
			t.Error("Stop returned before the module after the stuck source had stopped")
		}
		if elapsed := time.Since(started); elapsed > testHangBound {
			t.Errorf("Stop took %s for a bound of %s", elapsed, bound)
		}
	})

	t.Run("a clean stop is nil", func(t *testing.T) {
		rt := runtime.New(runtime.Options{Logger: quiet()})
		if err := rt.AddModule(&stopModule{name: "clean.module"}, sdk.Config{}); err != nil {
			t.Fatal(err)
		}
		if err := rt.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := rt.Stop(context.Background()); err != nil {
			t.Fatalf("Stop = %v, want nil", err)
		}
	})
}
