// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// busHost puts a module on a real bus and keeps what the bus accepted from it.
type busHost struct {
	capturingHost
	bus eventbus.Bus
}

func (h *busHost) Publish(ctx context.Context, e event.Event) error {
	if err := h.bus.Publish(ctx, e); err != nil {
		return err
	}
	return h.capturingHost.Publish(ctx, e)
}

func (h *busHost) Subscribe(types []event.Type, handler event.Handler) (func(), error) {
	sub, err := h.bus.Subscribe(types, handler)
	if err != nil {
		return nil, err
	}
	return sub.Unsubscribe, nil
}

// reactDuringOutage puts m on a bus whose queue holds one event and delivers first. The store
// fails its first write once more findings wait than the queue holds, and works from then on. It
// returns when m has also reacted to later and has stopped, or fails when m takes no more events.
func reactDuringOutage(t *testing.T, m *Module, st store.Store, first, later event.Event) *busHost {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	bus := eventbus.NewInProc(eventbus.Options{Buffer: 1, Logger: slog.New(slog.DiscardHandler)})
	defer func() { _ = bus.Close() }()
	stats := bus.(eventbus.StatsProvider).BusStats
	wait := func(what string, done func() bool) {
		t.Helper()
		for !done() {
			if ctx.Err() != nil {
				t.Fatalf("timed out: %s", what)
			}
			time.Sleep(time.Millisecond)
		}
	}

	writing, storeIsBack := make(chan struct{}), make(chan struct{})
	m.UseData(api.NewModuleData(&failingWrites{Store: st, before: func(attempt int) error {
		if attempt > 1 {
			return nil
		}
		close(writing)
		select {
		case <-storeIsBack:
		case <-ctx.Done():
		}
		return store.ErrStoreUnavailable
	}}))
	host := &busHost{bus: bus}
	if err := m.Init(ctx, host); err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(ctx, first); err != nil {
		t.Fatal(err)
	}
	select {
	case <-writing:
	case <-ctx.Done():
		t.Fatal("the module did not react to the first finding")
	}

	other := event.FromObservation(first.Tenant, "test", sdkmodel.FindingReport{Kind: "unrelated", Severity: sdkmodel.SeverityInfo})
	published := make(chan error, 1)
	go func() {
		for _, e := range []event.Event{other, other, other, later} {
			if err := bus.Publish(ctx, e); err != nil {
				published <- err
				return
			}
		}
		published <- nil
	}()
	wait("the queue did not fill", func() bool { return stats().PublishBlocked > 0 })
	close(storeIsBack)
	if err := <-published; err != nil {
		t.Fatalf("the module takes no more findings after the outage: %v", err)
	}
	wait("the module did not finish its reactions", func() bool { s := stats(); return s.Handled == s.Enqueued })
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	return host
}

// Only the module itself empties its queue, so a reaction that waited for room in it for its own
// finding would never end, and no later revocation would be applied.
func TestNHIRevocationAfterAnOutageFilledTheQueue(t *testing.T) {
	f := newNHIEvidenceFixture(t, "", "", nil)
	revocation := func(ref string) event.Event {
		f.seedLifecycle(t, newLifecycleRecord(ref, "vault", ""))
		return event.FromObservation(f.tenant.String(), "ssf", sdkmodel.FindingReport{
			Kind: "caep_credential_revoked", SubjectKind: "identity", SubjectRef: ref,
		})
	}
	host := reactDuringOutage(t, f.m, f.base, revocation("nhi:first"), revocation("nhi:later"))
	for _, ref := range []string{"nhi:first", "nhi:later"} {
		if got := readEnforce(t, f.base, f.tenant, ref); got != enforceBlocked {
			t.Errorf("%s is %q, want %q", ref, got, enforceBlocked)
		}
		if n := evidenceFindings(&host.capturingHost, "nhi_external_revoke_blocked", ref); n != 1 {
			t.Errorf("the block of %s must give one finding, got %d", ref, n)
		}
	}
}

// stuckHost accepts an event only when the publisher gives up.
type stuckHost struct{ capturingHost }

func (h *stuckHost) Publish(ctx context.Context, _ event.Event) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestReactionHostGivesUpWhenTheStopEnds(t *testing.T) {
	h := newReactionHost(&stuckHost{})
	ended, end := context.WithCancel(context.Background())
	end()
	if err := h.Publish(ended, event.Event{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("a publish outside a reaction must be the caller's own, got %v", err)
	}
	if err := h.Publish(context.WithValue(ended, inReaction{}, true), event.Event{}); err != nil {
		t.Fatalf("a reaction must not wait for its publish, got %v", err)
	}
	if h.ctx.Err() != nil {
		t.Fatal("the publish of a reaction must outlive the reaction")
	}
	done := make(chan struct{})
	go func() { h.finish(ended); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatal("a publish nobody takes keeps the module from stopping")
	}
}
