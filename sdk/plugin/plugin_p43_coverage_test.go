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

func TestTimestampAndNilHelpersP43(t *testing.T) {
	t.Parallel()
	if got := tsToPB(time.Time{}); got != nil {
		t.Fatalf("tsToPB(zero) = %v, want nil", got)
	}
	if got := tsFromPB(nil); !got.IsZero() {
		t.Fatalf("tsFromPB(nil) = %v, want zero time", got)
	}
	now := time.Date(2026, 12, 15, 4, 30, 0, 123456000, time.UTC)
	if got := tsFromPB(tsToPB(now)); !got.Equal(now) {
		t.Fatalf("timestamp round-trip = %v, want %v", got, now)
	}

	if got := labelsFromPB(map[string]string{}); got != nil {
		t.Fatalf("labelsFromPB(empty) = %v, want nil", got)
	}
	if got := stringsFromPB([]string{}); got != nil {
		t.Fatalf("stringsFromPB(empty) = %v, want nil", got)
	}
	if got := bytesFromPB([]byte{}); got != nil {
		t.Fatalf("bytesFromPB(empty) = %v, want nil", got)
	}
	if got := bytesFromPB([]byte("ok")); string(got) != "ok" {
		t.Fatalf("bytesFromPB(non-empty) = %q, want ok", got)
	}
}

func TestDescriptorAndConfigNilBoundaryP43(t *testing.T) {
	t.Parallel()
	if got := descriptorFromPB(nil); !reflect.DeepEqual(got, sdk.Descriptor{}) {
		t.Fatalf("descriptorFromPB(nil) = %+v, want zero Descriptor", got)
	}
	cfgNil := configFromPB(nil)
	if cfgNil.Settings == nil || len(cfgNil.Settings) != 0 {
		t.Fatalf("configFromPB(nil) = %+v, want non-nil empty map", cfgNil)
	}
	cfgEmpty := configFromPB(&pb.Config{})
	if cfgEmpty.Settings == nil || len(cfgEmpty.Settings) != 0 {
		t.Fatalf("configFromPB(empty) = %+v, want non-nil empty map", cfgEmpty)
	}
	inCfg := sdk.Config{Settings: map[string]string{"region": "eu-west-1"}}
	outCfg := configFromPB(configToPB(inCfg))
	if !reflect.DeepEqual(outCfg, inCfg) {
		t.Fatalf("config round-trip = %+v, want %+v", outCfg, inCfg)
	}
	if got := notificationActionsToPB(nil); got != nil {
		t.Fatalf("notificationActionsToPB(nil) = %v, want nil", got)
	}
	if got := notificationActionsFromPB([]*pb.NotificationAction{}); got != nil {
		t.Fatalf("notificationActionsFromPB(empty) = %v, want nil", got)
	}
}

func TestBudgetEvidenceAndNotificationRoundTripP43(t *testing.T) {
	t.Parallel()
	if budgetEvidenceToPB(nil) != nil || budgetEvidenceFromPB(nil) != nil {
		t.Fatal("nil budget evidence must remain nil across conversion")
	}
	inBudget := &model.BudgetAlertEvidenceSummary{
		SchemaVersion: 1,
		AlertID:       "alert-p43",
		AmountClass:   "hard",
		Crossing:      "exceeded",
		Causes:        []string{"tokens", "tool_calls"},
		DigestVersion: 1,
	}
	pbBudget := budgetEvidenceToPB(inBudget)
	inBudget.Causes[0] = "mutated"
	outBudget := budgetEvidenceFromPB(pbBudget)
	if outBudget.Causes[0] != "tokens" || outBudget.AlertID != "alert-p43" || outBudget.DigestVersion != 1 {
		t.Fatalf("budget evidence round-trip mismatch: %+v", outBudget)
	}

	when := time.Date(2026, 12, 15, 5, 0, 0, 0, time.UTC)
	inNote := sdk.Notification{
		Type:     "budget.alert",
		Title:    "Limit crossed",
		Body:     "Daily cap reached",
		Severity: model.SeverityHigh,
		Tenant:   "tenant-p43",
		Fields:   map[string]string{"budget": "prod"},
		Time:     when,
		Actions: []sdk.NotificationAction{
			{Label: "Acknowledge", ID: "ack", Value: "1", Style: "primary"},
		},
	}
	outNote := notificationFromPB(notificationToPB(inNote))
	if !reflect.DeepEqual(outNote, inNote) {
		t.Fatalf("notification round-trip mismatch:\n got  %+v\n want %+v", outNote, inNote)
	}
}

func TestObservationInventoryAndPointerErrorsP43(t *testing.T) {
	t.Parallel()
	when := time.Date(2026, 12, 15, 5, 1, 0, 0, time.UTC)
	start := model.InventoryCollectionStart{
		Scope:      model.InventoryScope{Contract: "c1", Family: "iam", Selectors: []string{"prod"}},
		ObservedAt: when,
	}
	member := model.InventoryCollectionMember{
		Edge: model.EdgeObservation{OriginKind: "agent", OriginRef: "a1", ResourceKind: "db", ResourceRef: "r1", Mode: model.ModeRead},
	}
	report := model.InventoryCollectionReport{
		State: "complete", Reason: "ok", RequestedScope: "prod", FulfilledScope: "prod", Count: 3, ObservedUntil: when,
	}

	for _, obs := range []model.Observation{start, &start, member, &member, report, &report} {
		wire, err := observationToPB(obs)
		if err != nil {
			t.Fatalf("observationToPB(%T): %v", obs, err)
		}
		back, err := observationFromPB(wire)
		if err != nil {
			t.Fatalf("observationFromPB(%T): %v", obs, err)
		}
		if back.ObservationType() != obs.ObservationType() {
			t.Fatalf("type changed: %q -> %q", obs.ObservationType(), back.ObservationType())
		}
	}

	for _, bad := range []model.Observation{
		(*model.InventoryCollectionStart)(nil),
		(*model.InventoryCollectionMember)(nil),
		(*model.InventoryCollectionReport)(nil),
	} {
		if _, err := observationToPB(bad); err == nil {
			t.Fatalf("expected error for nil %T", bad)
		}
	}

	for _, badWire := range []*pb.Observation{
		{},
		{Payload: &pb.Observation_CollectionStart{CollectionStart: &pb.InventoryCollectionStart{}}},
		{Payload: &pb.Observation_CollectionMember{CollectionMember: &pb.InventoryCollectionMember{}}},
		{Payload: &pb.Observation_CollectionReport{CollectionReport: nil}},
	} {
		if _, err := observationFromPB(badWire); err == nil {
			t.Fatalf("expected error decoding invalid wire observation %+v", badWire)
		}
	}
}

func TestContentConversionAndDeltaMetaP43(t *testing.T) {
	t.Parallel()
	if got := contentDocRefFromPB(nil); !reflect.DeepEqual(got, sdk.DocRef{}) {
		t.Fatalf("contentDocRefFromPB(nil) = %+v", got)
	}
	if got := contentDocumentFromPB(nil); !reflect.DeepEqual(got, sdk.Document{}) {
		t.Fatalf("contentDocumentFromPB(nil) = %+v", got)
	}
	if got := contentACLResultFromPB(nil); !reflect.DeepEqual(got, sdk.ACLResult{}) {
		t.Fatalf("contentACLResultFromPB(nil) = %+v", got)
	}

	when := time.Date(2026, 12, 15, 5, 2, 0, 0, time.UTC)
	doc := sdk.Document{
		Source:         sdk.SourceKind("confluence"),
		DocID:          "doc-43",
		Title:          "Runbook",
		Body:           []byte("hello"),
		ContentType:    "text/plain",
		ACL:            []string{"group:eng"},
		Classification: "internal",
		SpaceRef:       "ENG",
		ModifiedAt:     when,
		Attributes:     map[string]string{"owner": "platform"},
		ExternalLabels: []string{"verified"},
	}
	if got := contentDocumentFromPB(contentDocumentToPB(doc)); !reflect.DeepEqual(got, doc) {
		t.Fatalf("document round-trip mismatch:\n got  %+v\n want %+v", got, doc)
	}

	acl := sdk.ACLResult{ACL: []string{"user:alice"}, ExternalLabels: []string{"sec"}, Classification: "restricted"}
	if got := contentACLResultFromPB(contentACLResultToPB(acl)); !reflect.DeepEqual(got, acl) {
		t.Fatalf("ACL round-trip mismatch: %+v vs %+v", got, acl)
	}

	if _, ok := contentChangeFromPB(nil); ok {
		t.Fatal("nil change should return ok=false")
	}
	metaOnly := contentDeltaPageMetaToPB(sdk.DeltaPage{NextToken: "n1", ResumeToken: "r1", Expired: true})
	if _, ok := contentChangeFromPB(metaOnly); ok {
		t.Fatal("meta-only change should return ok=false")
	}

	change := sdk.Change{
		DocRef:     sdk.DocRef{DocID: "doc-43", Title: "Runbook", ContentType: "text/plain", ModifiedAt: when},
		ChangeKind: sdk.ChangeKind("updated"),
	}
	wireChange := contentChangeToPB(change, sdk.DeltaPage{NextToken: "next-2", ResumeToken: "res-2", Expired: false})
	gotChange, ok := contentChangeFromPB(wireChange)
	if !ok || !reflect.DeepEqual(gotChange, change) {
		t.Fatalf("contentChangeFromPB = (%+v, %t), want (%+v, true)", gotChange, ok, change)
	}

	var page sdk.DeltaPage
	applyContentDeltaMetaFromPB(&page, nil)
	applyContentDeltaMetaFromPB(&page, &pb.ContentChange{Cursor: "legacy-cur", NextToken: "tok-1"})
	if page.ResumeToken != "legacy-cur" || page.NextToken != "tok-1" || page.Expired {
		t.Fatalf("after legacy cursor meta: %+v", page)
	}
	applyContentDeltaMetaFromPB(&page, &pb.ContentChange{Cursor: "ignored", ResumeToken: "new-res", Expired: true})
	if page.ResumeToken != "new-res" || !page.Expired {
		t.Fatalf("after ResumeToken precedence meta: %+v", page)
	}
}
