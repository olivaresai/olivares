// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package runtime_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
	"github.com/olivaresai/olivares/sdk/model"
)

// slowModule takes its time for each edge, as a module that writes to the store does.
type slowModule struct {
	stopModule
	each    time.Duration
	handled atomic.Int64
}

func (m *slowModule) Init(_ context.Context, host sdk.Host) error {
	_, err := host.Subscribe([]event.Type{event.TypeEdgeObserved}, func(context.Context, event.Event) error {
		time.Sleep(m.each)
		m.handled.Add(1)
		return nil
	})
	return err
}

func stopWithQueue(t *testing.T, each, bound time.Duration, events int) (handled int64, took time.Duration, log string) {
	t.Helper()
	var out bytes.Buffer
	rt := runtime.New(runtime.Options{Logger: slog.New(slog.NewTextHandler(&out, nil))})
	m := &slowModule{stopModule: stopModule{name: "slow.module"}, each: each}
	if err := rt.AddModule(m, sdk.Config{}); err != nil {
		t.Fatal(err)
	}
	if err := rt.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	for range events {
		if err := rt.Ingest(context.Background(), "t", "s", model.EdgeObservation{OriginRef: "a", ResourceRef: "r", Mode: model.ModeRead, Source: model.SignalOTEL, ObservedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	start := time.Now()
	if err := rt.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	return m.handled.Load(), time.Since(start), out.String()
}

// An event that the runtime took is handled before the modules stop.
func TestStopLetsTheModulesHandleWhatWasTaken(t *testing.T) {
	const events = 100
	if handled, _, log := stopWithQueue(t, 5*time.Millisecond, 30*time.Second, events); handled != events {
		t.Fatalf("the module handled %d of %d events before it stopped\n%s", handled, events, log)
	}
}

// A queue that cannot be emptied in time does not hold the stop, and the log says how many events
// are lost.
func TestStopSaysHowManyEventsItLeft(t *testing.T) {
	handled, took, log := stopWithQueue(t, 100*time.Millisecond, 2*time.Second, 100)
	if handled >= 100 || took > 2*time.Second {
		t.Fatalf("Stop took %s and the module handled %d events, want it to give up within the bound", took, handled)
	}
	if !strings.Contains(log, "events they did not handle are lost") || !strings.Contains(log, "events=") {
		t.Fatalf("the log does not say how many events are lost:\n%s", log)
	}
}
