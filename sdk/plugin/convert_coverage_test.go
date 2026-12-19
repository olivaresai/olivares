// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"reflect"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
	pb "github.com/olivaresai/olivares/sdk/plugin/genpb/olivaresv1"
)

func TestSliceAndMapNormalizationCoverage(t *testing.T) {
	t.Run("labelsFromPB", func(t *testing.T) {
		if got := labelsFromPB(nil); got != nil {
			t.Errorf("labelsFromPB(nil) = %v, want nil", got)
		}
		if got := labelsFromPB(map[string]string{}); got != nil {
			t.Errorf("labelsFromPB(empty) = %v, want nil", got)
		}
		in := map[string]string{"env": "prod"}
		if got := labelsFromPB(in); !reflect.DeepEqual(got, in) {
			t.Errorf("labelsFromPB(non-empty) = %v, want %v", got, in)
		}
	})

	t.Run("stringsFromPB", func(t *testing.T) {
		if got := stringsFromPB(nil); got != nil {
			t.Errorf("stringsFromPB(nil) = %v, want nil", got)
		}
		if got := stringsFromPB([]string{}); got != nil {
			t.Errorf("stringsFromPB(empty) = %v, want nil", got)
		}
		in := []string{"a", "b"}
		if got := stringsFromPB(in); !reflect.DeepEqual(got, in) {
			t.Errorf("stringsFromPB(non-empty) = %v, want %v", got, in)
		}
	})

	t.Run("bytesFromPB", func(t *testing.T) {
		if got := bytesFromPB(nil); got != nil {
			t.Errorf("bytesFromPB(nil) = %v, want nil", got)
		}
		if got := bytesFromPB([]byte{}); got != nil {
			t.Errorf("bytesFromPB(empty) = %v, want nil", got)
		}
		in := []byte("hello")
		if got := bytesFromPB(in); !reflect.DeepEqual(got, in) {
			t.Errorf("bytesFromPB(non-empty) = %q, want %q", got, in)
		}
	})
}

func TestDescriptorAndConfigNilSafetyCoverage(t *testing.T) {
	if got := descriptorFromPB(nil); !reflect.DeepEqual(got, sdk.Descriptor{}) {
		t.Errorf("descriptorFromPB(nil) = %+v, want zero Descriptor", got)
	}

	cfgFromNil := configFromPB(nil)
	if cfgFromNil.Settings == nil || len(cfgFromNil.Settings) != 0 {
		t.Errorf("configFromPB(nil).Settings = %v, want non-nil empty map", cfgFromNil.Settings)
	}

	cfgFromEmptyPB := configFromPB(&pb.Config{})
	if cfgFromEmptyPB.Settings == nil || len(cfgFromEmptyPB.Settings) != 0 {
		t.Errorf("configFromPB(empty).Settings = %v, want non-nil empty map", cfgFromEmptyPB.Settings)
	}

	origCfg := sdk.Config{Settings: map[string]string{"k": "v"}}
	if got := configFromPB(configToPB(origCfg)); !reflect.DeepEqual(got, origCfg) {
		t.Errorf("config round-trip = %+v, want %+v", got, origCfg)
	}
}

func TestBudgetEvidencePBConversionIsolationCoverage(t *testing.T) {
	if budgetEvidenceToPB(nil) != nil {
		t.Error("budgetEvidenceToPB(nil) must return nil")
	}
	if budgetEvidenceFromPB(nil) != nil {
		t.Error("budgetEvidenceFromPB(nil) must return nil")
	}

	orig := &model.BudgetAlertEvidenceSummary{
		SchemaVersion: 2,
		AlertID:       "future-alert-id",
		AmountClass:   "lower_bound",
		Crossing:      "proven",
		Causes:        []string{"cost_read_failed", "window_invalid"},
		DigestVersion: 1,
	}
	wire := budgetEvidenceToPB(orig)
	orig.Causes[0] = "mutated_orig"
	if wire.GetCauses()[0] != "cost_read_failed" {
		t.Errorf("budgetEvidenceToPB aliased Causes slice: %v", wire.GetCauses())
	}

	back := budgetEvidenceFromPB(wire)
	wire.Causes[1] = "mutated_wire"
	if back.Causes[1] != "window_invalid" {
		t.Errorf("budgetEvidenceFromPB aliased Causes slice: %v", back.Causes)
	}
	if back.SchemaVersion != 2 || back.AlertID != "future-alert-id" || back.DigestVersion != 1 {
		t.Errorf("budgetEvidenceFromPB lost fields: %+v", back)
	}
}

func TestInventoryObservationPBConversionCoverage(t *testing.T) {
	when := time.Date(2026, 9, 10, 14, 0, 0, 0, time.UTC)

	t.Run("collection_start_value_and_pointer", func(t *testing.T) {
		start := model.InventoryCollectionStart{
			Scope: model.InventoryScope{
				Contract:  model.AzureInventoryContract,
				Family:    "azure.resource",
				Selectors: []string{"sub-a", "sub-b"},
			},
			ObservedAt: when,
		}
		for _, in := range []model.Observation{start, &start} {
			wire, err := observationToPB(in)
			if err != nil {
				t.Fatalf("observationToPB(%T): %v", in, err)
			}
			got, err := observationFromPB(wire)
			if err != nil {
				t.Fatalf("observationFromPB: %v", err)
			}
			if !reflect.DeepEqual(got, start) {
				t.Errorf("round-trip = %+v, want %+v", got, start)
			}
		}
	})

	t.Run("collection_member_value_and_pointer", func(t *testing.T) {
		member := model.InventoryCollectionMember{
			Edge: model.EdgeObservation{
				OriginKind:   "azure.subscription",
				OriginRef:    "sub-a",
				ResourceKind: "azure.resource",
				ResourceRef:  "/subscriptions/sub-a/resourcegroups/rg1",
				Mode:         model.ModeRead,
				Source:       model.SignalSource("azure"),
				Confidence:   model.ConfidenceAttributed,
				ObservedAt:   when,
			},
		}
		for _, in := range []model.Observation{member, &member} {
			wire, err := observationToPB(in)
			if err != nil {
				t.Fatalf("observationToPB(%T): %v", in, err)
			}
			got, err := observationFromPB(wire)
			if err != nil {
				t.Fatalf("observationFromPB: %v", err)
			}
			if !reflect.DeepEqual(got, member) {
				t.Errorf("round-trip = %+v, want %+v", got, member)
			}
		}
	})

	t.Run("collection_report_value_and_pointer", func(t *testing.T) {
		report := model.InventoryCollectionReport{
			State:          "complete",
			Reason:         "exhausted",
			RequestedScope: "req-hash",
			FulfilledScope: "req-hash",
			Count:          12,
			ObservedUntil:  when,
		}
		for _, in := range []model.Observation{report, &report} {
			wire, err := observationToPB(in)
			if err != nil {
				t.Fatalf("observationToPB(%T): %v", in, err)
			}
			got, err := observationFromPB(wire)
			if err != nil {
				t.Fatalf("observationFromPB: %v", err)
			}
			if !reflect.DeepEqual(got, report) {
				t.Errorf("round-trip = %+v, want %+v", got, report)
			}
		}
	})

	t.Run("nil_inventory_pointers_rejected", func(t *testing.T) {
		var nilStart *model.InventoryCollectionStart
		var nilMember *model.InventoryCollectionMember
		var nilReport *model.InventoryCollectionReport
		for _, obs := range []model.Observation{nilStart, nilMember, nilReport} {
			if _, err := observationToPB(obs); err == nil {
				t.Errorf("observationToPB(%T(nil)) = nil error, want error", obs)
			}
		}
	})

	t.Run("malformed_inventory_wire_messages_rejected", func(t *testing.T) {
		badWire := []*pb.Observation{
			{Payload: &pb.Observation_CollectionStart{CollectionStart: nil}},
			{Payload: &pb.Observation_CollectionStart{CollectionStart: &pb.InventoryCollectionStart{Scope: nil}}},
			{Payload: &pb.Observation_CollectionMember{CollectionMember: nil}},
			{Payload: &pb.Observation_CollectionMember{CollectionMember: &pb.InventoryCollectionMember{Edge: nil}}},
			{Payload: &pb.Observation_CollectionReport{CollectionReport: nil}},
		}
		for i, wire := range badWire {
			if _, err := observationFromPB(wire); err == nil {
				t.Errorf("case %d: observationFromPB(%+v) = nil error, want error", i, wire)
			}
		}
	})
}

func TestContentDeltaMetaAndNilFromPBCoverage(t *testing.T) {
	if got := contentDocRefFromPB(nil); !reflect.DeepEqual(got, sdk.DocRef{}) {
		t.Errorf("contentDocRefFromPB(nil) = %+v, want zero", got)
	}
	if got := contentDocumentFromPB(nil); !reflect.DeepEqual(got, sdk.Document{}) {
		t.Errorf("contentDocumentFromPB(nil) = %+v, want zero", got)
	}
	if got := contentACLResultFromPB(nil); !reflect.DeepEqual(got, sdk.ACLResult{}) {
		t.Errorf("contentACLResultFromPB(nil) = %+v, want zero", got)
	}

	changeInvalidCases := []struct {
		name string
		in   *pb.ContentChange
	}{
		{name: "nil_change", in: nil},
		{name: "empty_kind", in: &pb.ContentChange{Ref: &pb.ContentDocRef{DocId: "d1"}}},
		{name: "nil_ref", in: &pb.ContentChange{Kind: string(sdk.ChangeContent)}},
	}
	for _, tc := range changeInvalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := contentChangeFromPB(tc.in); ok {
				t.Errorf("contentChangeFromPB(%+v) = ok, want false", tc.in)
			}
		})
	}

	t.Run("applyContentDeltaMetaFromPB_precedence_and_cursor_fallback", func(t *testing.T) {
		var page sdk.DeltaPage
		applyContentDeltaMetaFromPB(&page, nil)
		if page.NextToken != "" || page.ResumeToken != "" || page.Expired {
			t.Errorf("nil change mutated page: %+v", page)
		}

		applyContentDeltaMetaFromPB(&page, &pb.ContentChange{
			Cursor:    "legacy-cursor",
			NextToken: "page-2",
		})
		if page.NextToken != "page-2" || page.ResumeToken != "legacy-cursor" || page.Expired {
			t.Errorf("cursor fallback failed: %+v", page)
		}

		metaWire := contentDeltaPageMetaToPB(sdk.DeltaPage{
			NextToken:   "page-3",
			ResumeToken: "resume-3",
			Expired:     true,
		})
		applyContentDeltaMetaFromPB(&page, metaWire)
		if page.NextToken != "page-3" || page.ResumeToken != "resume-3" || !page.Expired {
			t.Errorf("meta wire apply failed: %+v", page)
		}
	})
}
