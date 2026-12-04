// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package runtime_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
)

// workerModule is a module with background work of its own (a sweep, a worker)
// that it begins in Start and that pauses while the module is off.
type workerModule struct {
	name                    string
	starts, pauses, resumes atomic.Int32
	pauseErr                error
}

func (m *workerModule) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{Name: m.name, Type: sdk.TypeModule, APIVersion: sdk.APIVersion}
}

func (m *workerModule) Init(context.Context, sdk.Host) error { return nil }

func (m *workerModule) Start(context.Context) error {
	m.starts.Add(1)
	return nil
}

func (m *workerModule) Stop(context.Context) error { return nil }

func (m *workerModule) Pause(context.Context) error {
	if m.pauseErr != nil {
		return m.pauseErr
	}
	m.pauses.Add(1)
	return nil
}

func (m *workerModule) Resume(context.Context) error {
	m.resumes.Add(1)
	return nil
}

// Turning a module off in a running engine pauses the background work it began in
// Start, and turning it on again resumes it: Start runs once, and a module that
// was never started is not paused or resumed.
func TestTurningAModuleOffPausesItsWorkers(t *testing.T) {
	bus := eventbus.NewInProc(eventbus.Options{Logger: quiet()})
	t.Cleanup(func() { _ = bus.Close() })
	rt := runtime.New(runtime.Options{Logger: quiet(), Bus: bus})
	booted := &workerModule{name: "booted"}
	later := &workerModule{name: "later"}
	if err := rt.AddModule(booted, sdk.Config{}); err != nil {
		t.Fatal(err)
	}
	if err := rt.AddDormantModule(later, sdk.Config{}); err != nil {
		t.Fatal(err)
	}
	if err := rt.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Stop(context.Background()) })
	counts := func(m *workerModule) [3]int32 {
		return [3]int32{m.starts.Load(), m.pauses.Load(), m.resumes.Load()}
	}
	for _, step := range []struct {
		m      *workerModule
		active bool
		want   [3]int32 // starts, pauses, resumes
	}{
		{booted, false, [3]int32{1, 1, 0}},
		{booted, true, [3]int32{1, 1, 1}},
		{booted, true, [3]int32{1, 1, 1}}, // no change: nothing runs again
		{later, true, [3]int32{1, 0, 0}},  // the first turn-on starts it
		{later, false, [3]int32{1, 1, 0}},
		{later, true, [3]int32{1, 1, 1}},
	} {
		if err := rt.SetModuleActive(t.Context(), step.m.name, step.active); err != nil {
			t.Fatalf("SetModuleActive(%s, %v) = %v", step.m.name, step.active, err)
		}
		if got := counts(step.m); got != step.want {
			t.Fatalf("after %s active=%v: starts, pauses, resumes = %v, want %v", step.m.name, step.active, got, step.want)
		}
	}

	// A module that cannot pause stays on: its routes and events keep the state
	// its workers are in, and the change is refused.
	booted.pauseErr = errors.New("busy")
	if err := rt.SetModuleActive(t.Context(), booted.name, false); err == nil {
		t.Fatal("a module that could not pause was reported off")
	}
	for _, cs := range rt.Status() {
		if cs.Name == booted.name && cs.Status != runtime.StatusRunning {
			t.Fatalf("%s after a refused pause = %s, want running", cs.Name, cs.Status)
		}
	}
}

// refusingModule subscribes to edge observations and refuses to pause; while it
// refuses, an event is published.
type refusingModule struct {
	bus eventbus.Bus
	got chan event.Event
}

func (m *refusingModule) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{Name: "refusing", Type: sdk.TypeModule, APIVersion: sdk.APIVersion}
}

func (m *refusingModule) Init(_ context.Context, host sdk.Host) error {
	_, err := host.Subscribe([]event.Type{event.TypeEdgeObserved}, func(_ context.Context, e event.Event) error {
		m.got <- e
		return nil
	})
	return err
}

func (m *refusingModule) Start(context.Context) error { return nil }

func (m *refusingModule) Stop(context.Context) error { return nil }

func (m *refusingModule) Pause(ctx context.Context) error {
	if err := m.bus.Publish(ctx, event.Event{ID: "during-pause", Type: event.TypeEdgeObserved}); err != nil {
		return err
	}
	return errors.New("busy")
}

func (m *refusingModule) Resume(context.Context) error { return nil }

// A module that refuses to pause never went off, so it loses no event: an event
// published while it was deciding is delivered to it.
func TestARefusedPauseDropsNoEvent(t *testing.T) {
	bus := eventbus.NewInProc(eventbus.Options{Logger: quiet()})
	t.Cleanup(func() { _ = bus.Close() })
	rt := runtime.New(runtime.Options{Logger: quiet(), Bus: bus})
	m := &refusingModule{bus: bus, got: make(chan event.Event, 4)}
	if err := rt.AddModule(m, sdk.Config{}); err != nil {
		t.Fatal(err)
	}
	if err := rt.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Stop(context.Background()) })
	if err := rt.SetModuleActive(t.Context(), "refusing", false); err == nil {
		t.Fatal("a module that refused to pause was reported off")
	}
	select {
	case e := <-m.got:
		if e.ID != "during-pause" {
			t.Fatalf("delivered %q, want the event published during the refused pause", e.ID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the event published while the module refused to pause was dropped")
	}
}
