// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package example_test

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/connectors/example"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p66Sink struct {
	obs    []model.Observation
	onEmit func(n int, obs model.Observation) error
}

func (s *p66Sink) Emit(_ context.Context, obs model.Observation) error {
	s.obs = append(s.obs, obs)
	if s.onEmit != nil {
		return s.onEmit(len(s.obs), obs)
	}
	return nil
}

func TestDescriptorAndDefaultsP66(t *testing.T) {
	src := example.New()
	desc := src.Descriptor()

	if desc.Name != example.Name {
		t.Fatalf("Descriptor.Name = %q, want %q", desc.Name, example.Name)
	}
	if desc.Version != "0.1.0" {
		t.Fatalf("Descriptor.Version = %q, want 0.1.0", desc.Version)
	}
	if desc.APIVersion != sdk.APIVersion {
		t.Fatalf("Descriptor.APIVersion = %q, want %q", desc.APIVersion, sdk.APIVersion)
	}
	if desc.Type != sdk.TypeSource {
		t.Fatalf("Descriptor.Type = %q, want %q", desc.Type, sdk.TypeSource)
	}
	if len(desc.ConfigFields) != 2 {
		t.Fatalf("len(ConfigFields) = %d, want 2", len(desc.ConfigFields))
	}
	if desc.ConfigFields[0].Key != "count" || desc.ConfigFields[0].Type != sdk.FieldInt || desc.ConfigFields[0].Default != "1" {
		t.Fatalf("unexpected count field: %+v", desc.ConfigFields[0])
	}
	if desc.ConfigFields[1].Key != "resource" || desc.ConfigFields[1].Type != sdk.FieldString || desc.ConfigFields[1].Default != "demo.customers" {
		t.Fatalf("unexpected resource field: %+v", desc.ConfigFields[1])
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close returned unexpected error: %v", err)
	}
}

func TestOpenOverridesAndFallbackDefaultsP66(t *testing.T) {
	// Invalid count and empty resource preserve defaults (count=1, resource=demo.customers).
	src := example.New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"count":    "not-an-int",
		"resource": "",
	}}); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	sink := &p66Sink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather failed: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("emitted %d observations, want 1", len(sink.obs))
	}
	edge, ok := sink.obs[0].(model.EdgeObservation)
	if !ok || edge.ResourceRef != "demo.customers" {
		t.Fatalf("unexpected observation: %#v", sink.obs[0])
	}

	// Explicit count=0 emits nothing.
	zeroSrc := example.New()
	if err := zeroSrc.Open(context.Background(), sdk.Config{Settings: map[string]string{"count": "0"}}); err != nil {
		t.Fatalf("Open(count=0) failed: %v", err)
	}
	zeroSink := &p66Sink{}
	if err := zeroSrc.Gather(context.Background(), zeroSink); err != nil {
		t.Fatalf("Gather(count=0) failed: %v", err)
	}
	if len(zeroSink.obs) != 0 {
		t.Fatalf("emitted %d observations for count=0, want 0", len(zeroSink.obs))
	}
}

func TestGatherEmitsExpectedEdgeObservationsP66(t *testing.T) {
	src := example.New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"count":    "3",
		"resource": "analytics.events",
	}}); err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	sink := &p66Sink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather failed: %v", err)
	}
	if len(sink.obs) != 3 {
		t.Fatalf("emitted %d observations, want 3", len(sink.obs))
	}
	for i, raw := range sink.obs {
		edge, ok := raw.(model.EdgeObservation)
		if !ok {
			t.Fatalf("obs[%d] has unexpected type %T", i, raw)
		}
		if edge.OriginKind != "agent" || edge.OriginRef != "claude-code" {
			t.Errorf("obs[%d] origin = (%q, %q), want (agent, claude-code)", i, edge.OriginKind, edge.OriginRef)
		}
		if edge.ResourceKind != "demo.table" || edge.ResourceRef != "analytics.events" {
			t.Errorf("obs[%d] resource = (%q, %q), want (demo.table, analytics.events)", i, edge.ResourceKind, edge.ResourceRef)
		}
		if edge.Mode != model.ModeRead || edge.Source != model.SignalOTEL || edge.Confidence != model.ConfidenceApproximate || edge.ToolRef != "demo.query" {
			t.Errorf("obs[%d] fields unexpected: %+v", i, edge)
		}
		if edge.ObservedAt.IsZero() {
			t.Errorf("obs[%d] ObservedAt is zero", i)
		}
	}
}

func TestGatherHonorsContextCancellationP66(t *testing.T) {
	src := example.New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"count": "5"}}); err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	// Pre-canceled context stops before emitting anything.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	sink := &p66Sink{}
	if err := src.Gather(canceledCtx, sink); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather on canceled ctx = %v, want context.Canceled", err)
	}
	if len(sink.obs) != 0 {
		t.Fatalf("emitted %d observations on canceled ctx, want 0", len(sink.obs))
	}

	// Mid-flight cancellation after 2nd emit stops further emissions.
	midCtx, midCancel := context.WithCancel(context.Background())
	midSink := &p66Sink{
		onEmit: func(n int, _ model.Observation) error {
			if n == 2 {
				midCancel()
			}
			return nil
		},
	}
	if err := src.Gather(midCtx, midSink); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather mid-flight cancel = %v, want context.Canceled", err)
	}
	if len(midSink.obs) != 2 {
		t.Fatalf("emitted %d observations before cancel, want 2", len(midSink.obs))
	}
}

func TestGatherPropagatesSinkErrorAndCloseP66(t *testing.T) {
	src := example.New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"count": "4"}}); err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	sentinel := errors.New("sink unavailable")
	sink := &p66Sink{
		onEmit: func(n int, _ model.Observation) error {
			if n == 2 {
				return sentinel
			}
			return nil
		},
	}
	if err := src.Gather(context.Background(), sink); !errors.Is(err, sentinel) {
		t.Fatalf("Gather error = %v, want %v", err, sentinel)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("emitted %d observations before sink error, want 2", len(sink.obs))
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := src.Close(canceledCtx); err != nil {
		t.Fatalf("Close with canceled ctx = %v, want nil", err)
	}
}
