// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package event_test

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/event"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestGuardrailObservedEnvelope(t *testing.T) {
	payload := event.ObservedText{
		Surface:     "tool_args",
		Text:        "redacted excerpt",
		AgentRef:    "agent-7",
		SessionRef:  "sess-9",
		ResourceRef: "db.orders",
	}
	e := event.GuardrailObserved("tenant-1", "proxy-1", payload)

	if e.Type != event.TypeGuardrailObserved {
		t.Fatalf("Type = %q, want %q", e.Type, event.TypeGuardrailObserved)
	}
	if e.Tenant != "tenant-1" || e.Source != "proxy-1" {
		t.Fatalf("Tenant/Source = (%q, %q), want (tenant-1, proxy-1)", e.Tenant, e.Source)
	}
	if e.ID != "" || !e.Time.IsZero() {
		t.Fatalf("expected unset ID and Time, got ID=%q Time=%v", e.ID, e.Time)
	}
	got, ok := event.ObservedTextOf(e)
	if !ok || got != payload {
		t.Fatalf("ObservedTextOf = (%+v, %v), want (%+v, true)", got, ok, payload)
	}
}

func TestObservedTextOf(t *testing.T) {
	sample := event.ObservedText{
		Surface:  "output",
		Text:     "bounded summary",
		AgentRef: "agent-1",
	}

	cases := []struct {
		name   string
		ev     event.Event
		want   event.ObservedText
		wantOK bool
	}{
		{
			name:   "value payload",
			ev:     event.Event{Type: event.TypeGuardrailObserved, Payload: sample},
			want:   sample,
			wantOK: true,
		},
		{
			name:   "pointer payload",
			ev:     event.Event{Type: event.TypeGuardrailObserved, Payload: &sample},
			want:   sample,
			wantOK: true,
		},
		{
			name:   "wrong event type",
			ev:     event.Event{Type: event.TypeFindingReported, Payload: sample},
			wantOK: false,
		},
		{
			name:   "nil payload",
			ev:     event.Event{Type: event.TypeGuardrailObserved, Payload: nil},
			wantOK: false,
		},
		{
			name:   "mismatched payload type",
			ev:     event.Event{Type: event.TypeGuardrailObserved, Payload: "raw string"},
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := event.ObservedTextOf(tc.ev)
			if ok != tc.wantOK {
				t.Fatalf("ObservedTextOf ok = %v, want %v", ok, tc.wantOK)
			}
			if got != tc.want {
				t.Fatalf("ObservedTextOf value = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestSourceRegistrationValidAndClone(t *testing.T) {
	cases := []struct {
		name string
		reg  event.SourceRegistration
		want bool
	}{
		{
			name: "valid minimal",
			reg:  event.SourceRegistration{SourceID: "src-1", SourceRevision: 1, EnvironmentRef: "env-1"},
			want: true,
		},
		{
			name: "valid with binding",
			reg:  event.SourceRegistration{SourceID: "src-1", SourceRevision: 4, EnvironmentRef: "env-1", BindingRef: "bind-2"},
			want: true,
		},
		{
			name: "missing source id",
			reg:  event.SourceRegistration{SourceRevision: 1, EnvironmentRef: "env-1"},
			want: false,
		},
		{
			name: "zero revision",
			reg:  event.SourceRegistration{SourceID: "src-1", SourceRevision: 0, EnvironmentRef: "env-1"},
			want: false,
		},
		{
			name: "negative revision",
			reg:  event.SourceRegistration{SourceID: "src-1", SourceRevision: -1, EnvironmentRef: "env-1"},
			want: false,
		},
		{
			name: "missing environment ref",
			reg:  event.SourceRegistration{SourceID: "src-1", SourceRevision: 1},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.reg.Valid(); got != tc.want {
				t.Fatalf("Valid() = %v, want %v", got, tc.want)
			}
		})
	}

	var nilReg *event.SourceRegistration
	if nilReg.Clone() != nil {
		t.Fatal("nil SourceRegistration.Clone() must return nil")
	}

	orig := &event.SourceRegistration{
		BindingRef:     "bind-1",
		SourceID:       "src-1",
		SourceRevision: 2,
		EnvironmentRef: "env-1",
	}
	cloned := orig.Clone()
	if cloned == nil || *cloned != *orig {
		t.Fatalf("Clone() = %+v, want %+v", cloned, orig)
	}
	orig.BindingRef = "mutated"
	if cloned.BindingRef != "bind-1" {
		t.Fatal("Clone() aliased original SourceRegistration")
	}
}

func TestFromObservationCostAndFindingAccessors(t *testing.T) {
	when := time.Date(2026, 7, 4, 15, 0, 0, 0, time.UTC)

	cost := model.CostSample{
		ProviderRef:  "anthropic",
		ModelRef:     "claude-sonnet-4",
		CostMicroUSD: 1200,
		OccurredAt:   when,
	}
	for _, obs := range []model.Observation{cost, &cost} {
		ev := event.FromObservation("t1", "finops", obs)
		if ev.Type != event.TypeCostSampled || !ev.Time.Equal(when) {
			t.Fatalf("unexpected cost event envelope: %+v", ev)
		}
		got, ok := event.CostOf(ev)
		if !ok || got.ProviderRef != "anthropic" || got.CostMicroUSD != 1200 {
			t.Fatalf("CostOf failed: ok=%v got=%+v", ok, got)
		}
		if _, ok := event.FindingOf(ev); ok {
			t.Error("FindingOf on cost event should be false")
		}
	}

	directCostPtr := event.Event{Type: event.TypeCostSampled, Payload: &cost}
	if got, ok := event.CostOf(directCostPtr); !ok || got.CostMicroUSD != 1200 {
		t.Fatalf("CostOf failed on direct pointer payload: ok=%v got=%+v", ok, got)
	}
	if _, ok := event.CostOf(event.Event{Type: event.TypeCostSampled, Payload: "bad"}); ok {
		t.Error("CostOf must reject mismatched payload")
	}

	finding := model.FindingReport{
		Kind:        "secret_exposure",
		Severity:    model.SeverityHigh,
		SubjectKind: "agent",
		SubjectRef:  "agent-1",
		OccurredAt:  when,
	}
	for _, obs := range []model.Observation{finding, &finding} {
		ev := event.FromObservation("t1", "sec", obs)
		if ev.Type != event.TypeFindingReported || !ev.Time.Equal(when) {
			t.Fatalf("unexpected finding event envelope: %+v", ev)
		}
		got, ok := event.FindingOf(ev)
		if !ok || got.Kind != "secret_exposure" || got.Severity != model.SeverityHigh {
			t.Fatalf("FindingOf failed: ok=%v got=%+v", ok, got)
		}
		if _, ok := event.MetricOf(ev); ok {
			t.Error("MetricOf on finding event should be false")
		}
	}

	directFindingPtr := event.Event{Type: event.TypeFindingReported, Payload: &finding}
	if got, ok := event.FindingOf(directFindingPtr); !ok || got.Kind != "secret_exposure" {
		t.Fatalf("FindingOf failed on direct pointer payload: ok=%v got=%+v", ok, got)
	}
	if _, ok := event.FindingOf(event.Event{Type: event.TypeFindingReported, Payload: 123}); ok {
		t.Error("FindingOf must reject mismatched payload")
	}
}

func TestInventoryMemberDigest(t *testing.T) {
	if got := event.InventoryMemberDigest(event.Event{Type: event.TypeCostSampled, Payload: model.CostSample{}}); got != "" {
		t.Fatalf("InventoryMemberDigest on non-edge event = %q, want empty", got)
	}

	utc := time.Date(2026, 7, 5, 10, 0, 0, 0, time.UTC)
	plusTwo := utc.In(time.FixedZone("UTC+2", 2*3600))

	base := event.Event{
		ID:     "evt-1",
		Type:   event.TypeEdgeObserved,
		Tenant: "tenant-1",
		Source: "azure-src",
		Time:   utc,
		Payload: model.EdgeObservation{
			OriginKind:   "azure.subscription",
			OriginRef:    "sub-1",
			ResourceKind: "azure.resource",
			ResourceRef:  "/subscriptions/sub-1/providers/test/things/a",
			Mode:         model.ModeRead,
			Source:       "azure",
			ObservedAt:   utc,
			Labels:       nil,
		},
	}

	sameSemantic := base
	sameSemantic.Time = plusTwo
	sameSemantic.Payload = model.EdgeObservation{
		OriginKind:   "azure.subscription",
		OriginRef:    "sub-1",
		ResourceKind: "azure.resource",
		ResourceRef:  "/subscriptions/sub-1/providers/test/things/a",
		Mode:         model.ModeRead,
		Source:       "azure",
		ObservedAt:   plusTwo,
		Labels:       map[string]string{},
	}

	d1 := event.InventoryMemberDigest(base)
	d2 := event.InventoryMemberDigest(sameSemantic)
	if len(d1) != 64 {
		t.Fatalf("digest length = %d, want 64", len(d1))
	}
	if d1 != d2 {
		t.Fatalf("canonical UTC/empty-labels digests differed: %s vs %s", d1, d2)
	}

	mutated := base
	mutated.ID = "evt-2"
	if d3 := event.InventoryMemberDigest(mutated); d3 == d1 {
		t.Fatal("digest did not change when event ID changed")
	}
}
