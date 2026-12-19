// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package snowflakeaudit

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type sinkP46 struct {
	edges []model.EdgeObservation
}

func (s *sinkP46) Emit(_ context.Context, o model.Observation) error {
	if e, ok := o.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestParseRowAndDescriptorContractP46(t *testing.T) {
	if _, ok := parseRow([]byte("")); ok {
		t.Error("empty line must fail parseRow")
	}
	if _, ok := parseRow([]byte("{broken")); ok {
		t.Error("malformed JSON must fail parseRow")
	}

	row, ok := parseRow([]byte(`{"QUERY_START_TIME":"2026-08-12T10:00:00Z","USER_NAME":"ANALYST_1","ROLE_NAME":"ANALYST","DIRECT_OBJECTS_ACCESSED":[{"objectName":"DB.SCH.T1","columns":[{"columnName":"ID"}]}]}`))
	if !ok {
		t.Fatal("expected valid ACCESS_HISTORY JSON to parse")
	}
	if row.UserName != "ANALYST_1" || row.RoleName != "ANALYST" || len(row.DirectObjectsAccessed) != 1 {
		t.Errorf("unexpected parsed row: %+v", row)
	}

	desc := New().Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 3 {
		t.Errorf("unexpected descriptor: %+v", desc)
	}
	if desc.ConfigFields[0].Key != "path" || !desc.ConfigFields[0].Required {
		t.Errorf("first ConfigField = %+v, want required path", desc.ConfigFields[0])
	}
}

func TestBuildEdgesOrderTrimmingAndMultipleColumnsP46(t *testing.T) {
	s := New()
	row := accessRow{
		QueryStartTime: "2026-08-12 03:00:00 -0700",
		UserName:       "  SVC_REPORTING  ",
		DirectObjectsAccessed: []accessObject{
			{
				ObjectName: "  PROD.SALES.ORDERS  ",
				Columns:    []accessColumn{{ColumnName: "ORDER_ID"}, {ColumnName: "AMOUNT"}},
			},
		},
		BaseObjectsAccessed: []accessObject{
			{ObjectName: "PROD.RAW.ORDERS_RAW"},
		},
		ObjectsModified: []accessObject{
			{ObjectName: "PROD.MART.DAILY_REV"},
		},
	}

	edges := s.buildEdges(row)
	if len(edges) != 4 {
		t.Fatalf("got %d edges, want 4: %+v", len(edges), edges)
	}
	wantTS := time.Date(2026, 8, 12, 10, 0, 0, 0, time.UTC)

	if edges[0].OriginRef != "SVC_REPORTING" || edges[0].ResourceKind != kindColumn || edges[0].ResourceRef != "PROD.SALES.ORDERS.ORDER_ID" || edges[0].ToolRef != toolDirect || edges[0].Mode != model.ModeRead || edges[0].Confidence != model.ConfidenceAttributed || !edges[0].ObservedAt.Equal(wantTS) {
		t.Errorf("edge[0] = %+v", edges[0])
	}
	if edges[1].ResourceKind != kindColumn || edges[1].ResourceRef != "PROD.SALES.ORDERS.AMOUNT" || edges[1].ToolRef != toolDirect {
		t.Errorf("edge[1] = %+v", edges[1])
	}
	if edges[2].ResourceKind != kindTable || edges[2].ResourceRef != "PROD.RAW.ORDERS_RAW" || edges[2].ToolRef != toolBase || edges[2].Mode != model.ModeRead {
		t.Errorf("edge[2] = %+v", edges[2])
	}
	if edges[3].ResourceKind != kindTable || edges[3].ResourceRef != "PROD.MART.DAILY_REV" || edges[3].ToolRef != toolModified || edges[3].Mode != model.ModeWrite || edges[3].Source != SignalSnowflakeAccessHistory {
		t.Errorf("edge[3] = %+v", edges[3])
	}
}

func TestBuildEdgesSharedUserAndEmptyBucketsP46(t *testing.T) {
	s := New()
	s.shared = identity.ParseSharedAccounts("SHARED_SVC")

	// Empty buckets yield no edges.
	if edges := s.buildEdges(accessRow{
		QueryStartTime: "2026-08-12T10:00:00Z",
		UserName:       "DEDICATED_USER",
	}); len(edges) != 0 {
		t.Fatalf("expected 0 edges for empty buckets, got %+v", edges)
	}

	// Shared USER_NAME with empty ROLE_NAME flips confidence to approximate.
	edges := s.buildEdges(accessRow{
		QueryStartTime:  "2026-08-12T10:00:00Z",
		UserName:        "SHARED_SVC",
		ObjectsModified: []accessObject{{ObjectName: "DB.S.TARGET"}},
	})
	if len(edges) != 1 || edges[0].Confidence != model.ConfidenceApproximate || edges[0].Mode != model.ModeWrite {
		t.Errorf("unexpected shared-user edge: %+v", edges)
	}
}

func TestParseTimeOffsetNormalizationAndGatherBatchP46(t *testing.T) {
	cases := []struct {
		in   string
		want time.Time
	}{
		{"2026-08-12 03:00:00 -0700", time.Date(2026, 8, 12, 10, 0, 0, 0, time.UTC)},
		{"2026-08-12 15:30:00.500 +0530", time.Date(2026, 8, 12, 10, 0, 0, 500000000, time.UTC)},
		{"2026-08-12T02:00:00-08:00", time.Date(2026, 8, 12, 10, 0, 0, 0, time.UTC)},
	}
	for _, tc := range cases {
		got, ok := parseTime(tc.in)
		if !ok || !got.Equal(tc.want) || got.Location() != time.UTC {
			t.Errorf("parseTime(%q) = (%v, %v), want %v UTC", tc.in, got, ok, tc.want)
		}
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "access_history.ndjson")
	content := `{"QUERY_START_TIME":"2026-08-12T10:00:00Z","USER_NAME":"BI_AGENT","DIRECT_OBJECTS_ACCESSED":[{"objectName":"DB.SCH.T","columns":[{"columnName":"C1"}]}],"OBJECTS_MODIFIED":[{"objectName":"DB.SCH.OUT"}]}` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": path}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &sinkP46{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 2 {
		t.Fatalf("got %d edges, want 2: %+v", len(sink.edges), sink.edges)
	}

	sMissing := New()
	if err := sMissing.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(dir, "missing.ndjson")}}); err != nil {
		t.Fatalf("Open missing: %v", err)
	}
	if err := sMissing.Gather(context.Background(), &sinkP46{}); err == nil {
		t.Fatal("Gather on missing file must return error")
	}
}
