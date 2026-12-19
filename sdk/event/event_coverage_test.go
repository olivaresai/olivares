// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package event_test

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/event"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestSourceRegistrationValidAndCloneCoverage(t *testing.T) {
	cases := []struct {
		name string
		reg  event.SourceRegistration
		want bool
	}{
		{
			name: "valid_minimal",
			reg:  event.SourceRegistration{SourceID: "src-1", SourceRevision: 1, EnvironmentRef: "env-local"},
			want: true,
		},
		{
			name: "valid_with_binding_ref",
			reg:  event.SourceRegistration{BindingRef: "bind-9", SourceID: "src-1", SourceRevision: 7, EnvironmentRef: "env-local"},
			want: true,
		},
		{
			name: "missing_source_id",
			reg:  event.SourceRegistration{SourceRevision: 1, EnvironmentRef: "env-local"},
			want: false,
		},
		{
			name: "zero_revision",
			reg:  event.SourceRegistration{SourceID: "src-1", SourceRevision: 0, EnvironmentRef: "env-local"},
			want: false,
		},
		{
			name: "negative_revision",
			reg:  event.SourceRegistration{SourceID: "src-1", SourceRevision: -2, EnvironmentRef: "env-local"},
			want: false,
		},
		{
			name: "missing_environment_ref",
			reg:  event.SourceRegistration{SourceID: "src-1", SourceRevision: 1},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.reg.Valid(); got != tc.want {
				t.Errorf("SourceRegistration(%+v).Valid() = %v, want %v", tc.reg, got, tc.want)
			}
			orig := tc.reg
			cloned := orig.Clone()
			if cloned == nil {
				t.Fatal("Clone() returned nil for non-nil receiver")
			}
			if *cloned != orig {
				t.Errorf("Clone() = %+v, want %+v", *cloned, orig)
			}
			orig.SourceID = "mutated"
			if cloned.SourceID == "mutated" {
				t.Error("Clone() aliased original struct")
			}
		})
	}

	var nilReg *event.SourceRegistration
	if nilReg.Clone() != nil {
		t.Error("nil SourceRegistration.Clone() must return nil")
	}
}

func TestTypeForObservationCoverage(t *testing.T) {
	cases := []struct {
		name string
		obs  model.Observation
		want event.Type
	}{
		{name: "edge_value", obs: model.EdgeObservation{}, want: event.TypeEdgeObserved},
		{name: "edge_ptr", obs: &model.EdgeObservation{}, want: event.TypeEdgeObserved},
		{name: "cost_value", obs: model.CostSample{}, want: event.TypeCostSampled},
		{name: "cost_ptr", obs: &model.CostSample{}, want: event.TypeCostSampled},
		{name: "finding_value", obs: model.FindingReport{}, want: event.TypeFindingReported},
		{name: "finding_ptr", obs: &model.FindingReport{}, want: event.TypeFindingReported},
		{name: "metric_value", obs: model.MetricSample{}, want: event.TypeMetricSampled},
		{name: "metric_ptr", obs: &model.MetricSample{}, want: event.TypeMetricSampled},
		{name: "inventory_start_unmapped", obs: model.InventoryCollectionStart{}, want: ""},
		{name: "inventory_member_unmapped", obs: model.InventoryCollectionMember{}, want: ""},
		{name: "inventory_report_unmapped", obs: model.InventoryCollectionReport{}, want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := event.TypeForObservation(tc.obs); got != tc.want {
				t.Errorf("TypeForObservation(%T) = %q, want %q", tc.obs, got, tc.want)
			}
		})
	}
}

func TestFromObservationAndExtractorsCoverage(t *testing.T) {
	when := time.Date(2026, 7, 15, 12, 30, 0, 0, time.UTC)

	t.Run("cost_value_and_pointer", func(t *testing.T) {
		sample := model.CostSample{
			ProviderRef:  "openai",
			ModelRef:     "gpt-5",
			InputTokens:  120,
			OutputTokens: 45,
			CostMicroUSD: 800,
			OccurredAt:   when,
		}
		for _, obs := range []model.Observation{sample, &sample} {
			e := event.FromObservation("tenant-a", "cost-src", obs)
			if e.Type != event.TypeCostSampled || !e.Time.Equal(when) {
				t.Fatalf("unexpected envelope: %+v", e)
			}
			got, ok := event.CostOf(e)
			if !ok || got.ModelRef != "gpt-5" || got.CostMicroUSD != 800 {
				t.Errorf("CostOf = (%+v, %v), want model gpt-5", got, ok)
			}
		}
		directPtr := event.Event{Type: event.TypeCostSampled, Payload: &sample}
		if got, ok := event.CostOf(directPtr); !ok || got.ProviderRef != "openai" {
			t.Errorf("CostOf(direct ptr) = (%+v, %v)", got, ok)
		}
		badPayload := event.Event{Type: event.TypeCostSampled, Payload: "not-a-cost"}
		if _, ok := event.CostOf(badPayload); ok {
			t.Error("CostOf must reject wrong payload type")
		}
	})

	t.Run("finding_value_and_pointer", func(t *testing.T) {
		finding := model.FindingReport{
			Kind:       "policy_violation",
			Severity:   model.SeverityHigh,
			Title:      "Unapproved tool",
			OccurredAt: when,
		}
		for _, obs := range []model.Observation{finding, &finding} {
			e := event.FromObservation("tenant-a", "sec-src", obs)
			if e.Type != event.TypeFindingReported || !e.Time.Equal(when) {
				t.Fatalf("unexpected envelope: %+v", e)
			}
			got, ok := event.FindingOf(e)
			if !ok || got.Kind != "policy_violation" || got.Severity != model.SeverityHigh {
				t.Errorf("FindingOf = (%+v, %v)", got, ok)
			}
		}
		directPtr := event.Event{Type: event.TypeFindingReported, Payload: &finding}
		if got, ok := event.FindingOf(directPtr); !ok || got.Title != "Unapproved tool" {
			t.Errorf("FindingOf(direct ptr) = (%+v, %v)", got, ok)
		}
		badPayload := event.Event{Type: event.TypeFindingReported, Payload: 123}
		if _, ok := event.FindingOf(badPayload); ok {
			t.Error("FindingOf must reject wrong payload type")
		}
	})

	t.Run("metric_direct_pointer_and_mismatch", func(t *testing.T) {
		m := &model.MetricSample{Name: "requests.count", Value: 7, OccurredAt: when}
		directPtr := event.Event{Type: event.TypeMetricSampled, Payload: m}
		if got, ok := event.MetricOf(directPtr); !ok || got.Name != "requests.count" || got.Value != 7 {
			t.Errorf("MetricOf(direct ptr) = (%+v, %v)", got, ok)
		}
		wrongType := event.Event{Type: event.TypeEdgeObserved, Payload: m}
		if _, ok := event.MetricOf(wrongType); ok {
			t.Error("MetricOf must reject wrong event type")
		}
		badPayload := event.Event{Type: event.TypeMetricSampled, Payload: model.EdgeObservation{}}
		if _, ok := event.MetricOf(badPayload); ok {
			t.Error("MetricOf must reject wrong payload type")
		}
	})
}

func TestInventoryMemberDigestCoverage(t *testing.T) {
	utc := time.Date(2026, 8, 1, 9, 15, 0, 0, time.UTC)
	plusTwo := utc.In(time.FixedZone("UTC+2", 2*3600))
	reg := &event.SourceRegistration{SourceID: "src-1", SourceRevision: 2, EnvironmentRef: "env-1"}

	base := event.Event{
		ID:                 "evt-1",
		Type:               event.TypeEdgeObserved,
		Tenant:             "tenant-1",
		Source:             "azure-src",
		SourceRegistration: reg,
		Time:               utc,
		Payload: model.EdgeObservation{
			OriginKind:   "azure.subscription",
			OriginRef:    "sub-1",
			ResourceKind: "azure.resource",
			ResourceRef:  "/subscriptions/sub-1/resourcegroups/rg",
			Mode:         model.ModeRead,
			ObservedAt:   utc,
		},
	}

	dBase := event.InventoryMemberDigest(base)
	if len(dBase) != 64 {
		t.Fatalf("digest length = %d, want 64 (%q)", len(dBase), dBase)
	}

	t.Run("equivalent_timezone_and_empty_labels_match", func(t *testing.T) {
		equiv := base
		equiv.Time = plusTwo
		equiv.Payload = model.EdgeObservation{
			OriginKind:   "azure.subscription",
			OriginRef:    "sub-1",
			ResourceKind: "azure.resource",
			ResourceRef:  "/subscriptions/sub-1/resourcegroups/rg",
			Mode:         model.ModeRead,
			ObservedAt:   plusTwo,
			Labels:       map[string]string{},
		}
		if got := event.InventoryMemberDigest(equiv); got != dBase {
			t.Errorf("equivalent event digest = %q, want %q", got, dBase)
		}
	})

	t.Run("non_edge_event_returns_empty", func(t *testing.T) {
		costEvt := event.FromObservation("tenant-1", "src", model.CostSample{ModelRef: "m1"})
		if got := event.InventoryMemberDigest(costEvt); got != "" {
			t.Errorf("non-edge digest = %q, want empty", got)
		}
	})

	t.Run("different_id_changes_digest", func(t *testing.T) {
		changed := base
		changed.ID = "evt-2"
		if got := event.InventoryMemberDigest(changed); got == dBase || got == "" {
			t.Errorf("changed ID digest = %q, want distinct non-empty digest", got)
		}
	})

	t.Run("non_empty_labels_changes_digest", func(t *testing.T) {
		changed := base
		edge := base.Payload.(model.EdgeObservation)
		edge.Labels = map[string]string{"env": "prod"}
		changed.Payload = edge
		if got := event.InventoryMemberDigest(changed); got == dBase || got == "" {
			t.Errorf("labeled edge digest = %q, want distinct non-empty digest", got)
		}
	})
}
