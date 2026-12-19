// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/eventbus/natsbus"
	"github.com/olivaresai/olivares/core/metrics"
	"github.com/olivaresai/olivares/sdk/event"
)

type stubSubscription struct{}

func (stubSubscription) Unsubscribe() {}

type plainStubBus struct {
	subscribeCalls int
}

func (b *plainStubBus) Publish(context.Context, event.Event) error { return nil }
func (b *plainStubBus) Subscribe([]event.Type, event.Handler) (eventbus.Subscription, error) {
	b.subscribeCalls++
	return stubSubscription{}, nil
}
func (b *plainStubBus) Close() error { return nil }

type namedStubBus struct {
	plainStubBus
	namedCalls int
	lastName   string
}

func (b *namedStubBus) SubscribeNamed(name string, _ []event.Type, _ event.Handler) (eventbus.Subscription, error) {
	b.namedCalls++
	b.lastName = name
	return stubSubscription{}, nil
}

type classedStubBus struct {
	namedStubBus
	classCalls int
	lastClass  eventbus.DeliveryClass
	lastName   string
}

func (b *classedStubBus) SubscribeClass(class eventbus.DeliveryClass, name string, _ []event.Type, _ event.Handler) (eventbus.Subscription, error) {
	b.classCalls++
	b.lastClass = class
	b.lastName = name
	return stubSubscription{}, nil
}

type fullStatsStubBus struct {
	plainStubBus
	stats   eventbus.Stats
	bridge  natsbus.BridgeStats
	durable eventbus.DurableStats
}

func (b *fullStatsStubBus) BusStats() eventbus.Stats       { return b.stats }
func (b *fullStatsStubBus) Bridge() natsbus.BridgeStats    { return b.bridge }
func (b *fullStatsStubBus) Durable() eventbus.DurableStats { return b.durable }

func TestSubscribeClassedFallbackChainCoverage(t *testing.T) {
	t.Run("prefers ClassSubscriber", func(t *testing.T) {
		bus := &classedStubBus{}
		if _, err := subscribeClassed(bus, eventbus.ClassTelemetry, "otel", nil, nil); err != nil {
			t.Fatalf("subscribeClassed error: %v", err)
		}
		if bus.classCalls != 1 || bus.lastClass != eventbus.ClassTelemetry || bus.lastName != "otel" {
			t.Errorf("got classCalls=%d class=%v name=%q", bus.classCalls, bus.lastClass, bus.lastName)
		}
		if bus.namedCalls != 0 || bus.subscribeCalls != 0 {
			t.Errorf("unexpected fallback calls: named=%d plain=%d", bus.namedCalls, bus.subscribeCalls)
		}
	})

	t.Run("falls back to NamedSubscriber", func(t *testing.T) {
		bus := &namedStubBus{}
		if _, err := subscribeClassed(bus, eventbus.ClassState, "audit", nil, nil); err != nil {
			t.Fatalf("subscribeClassed error: %v", err)
		}
		if bus.namedCalls != 1 || bus.lastName != "audit" || bus.subscribeCalls != 0 {
			t.Errorf("got namedCalls=%d name=%q plain=%d", bus.namedCalls, bus.lastName, bus.subscribeCalls)
		}
	})

	t.Run("falls back to plain Subscribe", func(t *testing.T) {
		bus := &plainStubBus{}
		if _, err := subscribeClassed(bus, eventbus.ClassEnforcement, "plain", nil, nil); err != nil {
			t.Fatalf("subscribeClassed error: %v", err)
		}
		if bus.subscribeCalls != 1 {
			t.Errorf("got subscribeCalls=%d, want 1", bus.subscribeCalls)
		}
	})
}

func TestRegisterBusMetricsCoverage(t *testing.T) {
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)

	t.Run("non-StatsProvider bus registers no bus families", func(t *testing.T) {
		reg := metrics.New("dev", now)
		registerBusMetrics(reg, &plainStubBus{})
		var buf bytes.Buffer
		if err := reg.WritePrometheus(&buf); err != nil {
			t.Fatalf("WritePrometheus error: %v", err)
		}
		if strings.Contains(buf.String(), "olivares_eventbus_") {
			t.Errorf("unexpected eventbus metrics for non-StatsProvider bus:\n%s", buf.String())
		}
	})

	t.Run("exports base, bridge, and durable metrics with aggregation and escaping", func(t *testing.T) {
		bus := &fullStatsStubBus{
			stats: eventbus.Stats{
				Subscribers: []eventbus.SubscriberStats{
					{Name: "", Class: eventbus.ClassEnforcement, Depth: 0, Capacity: 64},
					{Name: "alpha", Class: eventbus.ClassEnforcement, Depth: 3, Capacity: 128},
					{Name: "alpha", Class: eventbus.ClassEnforcement, Depth: 9, Capacity: 256},
					{Name: "esc\"line\n\\sub", Class: eventbus.ClassTelemetry, Depth: 2, Capacity: 32},
				},
				PublishBlocked:   11,
				Dropped:          2,
				DroppedTelemetry: 5,
				DroppedNotify:    4,
				HandlerErrors:    7,
			},
			bridge: natsbus.BridgeStats{
				Connected:     true,
				PendingMsgs:   15,
				Dropped:       3,
				PublishErrors: 1,
				DecodeErrors:  2,
			},
			durable: eventbus.DurableStats{
				Connected:     true,
				Leading:       true,
				StreamPending: 42,
				Published:     100,
				PublishErrors: 1,
				Injected:      95,
				DedupSkipped:  4,
				InjectErrors:  2,
				DecodeErrors:  1,
				KVErrors:      3,
				NoDedupID:     0,
			},
		}

		reg := metrics.New("dev", now)
		registerBusMetrics(reg, bus)
		var buf bytes.Buffer
		if err := reg.WritePrometheus(&buf); err != nil {
			t.Fatalf("WritePrometheus error: %v", err)
		}
		out := buf.String()

		enfClass := eventbus.ClassEnforcement.String()
		telClass := eventbus.ClassTelemetry.String()
		wantLines := []string{
			`olivares_eventbus_queue_depth{subscriber="alpha",class="` + enfClass + `"} 9`,
			`olivares_eventbus_queue_depth{subscriber="anonymous",class="` + enfClass + `"} 0`,
			`olivares_eventbus_queue_depth{subscriber="esc\"line\n\\sub",class="` + telClass + `"} 2`,
			`olivares_eventbus_queue_capacity{subscriber="alpha",class="` + enfClass + `"} 256`,
			`olivares_eventbus_publish_blocked_total 11`,
			`olivares_eventbus_publish_dropped_total 2`,
			`olivares_eventbus_dropped_telemetry_total 5`,
			`olivares_eventbus_dropped_notify_total 4`,
			`olivares_eventbus_handler_errors_total 7`,
			`olivares_eventbus_bridge_connected 1`,
			`olivares_eventbus_bridge_pending_messages 15`,
			`olivares_eventbus_bridge_dropped_total 3`,
			`olivares_eventbus_bridge_publish_errors_total 1`,
			`olivares_eventbus_bridge_decode_errors_total 2`,
			`olivares_durablebus_connected 1`,
			`olivares_durablebus_leading 1`,
			`olivares_durablebus_stream_pending 42`,
			`olivares_durablebus_published_total 100`,
			`olivares_durablebus_publish_errors_total 1`,
			`olivares_durablebus_injected_total 95`,
			`olivares_durablebus_dedup_skipped_total 4`,
			`olivares_durablebus_inject_errors_total 2`,
			`olivares_durablebus_decode_errors_total 1`,
			`olivares_durablebus_kv_errors_total 3`,
			`olivares_durablebus_no_dedup_id_total 0`,
		}
		for _, want := range wantLines {
			if !strings.Contains(out, want) {
				t.Errorf("metrics output missing %q", want)
			}
		}

		// Verify deterministic subscriber ordering: alpha before anonymous before esc...
		alphaIdx := strings.Index(out, `olivares_eventbus_queue_depth{subscriber="alpha"`)
		anonIdx := strings.Index(out, `olivares_eventbus_queue_depth{subscriber="anonymous"`)
		escIdx := strings.Index(out, `olivares_eventbus_queue_depth{subscriber="esc\"line\n\\sub"`)
		if alphaIdx < 0 || alphaIdx >= anonIdx || anonIdx >= escIdx {
			t.Errorf("subscriber gauges not deterministically sorted: alpha=%d anon=%d esc=%d", alphaIdx, anonIdx, escIdx)
		}
	})

	t.Run("disconnected bridge and standby durable render 0 gauges", func(t *testing.T) {
		bus := &fullStatsStubBus{
			bridge:  natsbus.BridgeStats{Connected: false},
			durable: eventbus.DurableStats{Connected: false, Leading: false},
		}
		reg := metrics.New("dev", now)
		registerBusMetrics(reg, bus)
		var buf bytes.Buffer
		if err := reg.WritePrometheus(&buf); err != nil {
			t.Fatalf("WritePrometheus error: %v", err)
		}
		out := buf.String()
		for _, want := range []string{
			"olivares_eventbus_bridge_connected 0",
			"olivares_durablebus_connected 0",
			"olivares_durablebus_leading 0",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("metrics output missing %q", want)
			}
		}
	})
}
