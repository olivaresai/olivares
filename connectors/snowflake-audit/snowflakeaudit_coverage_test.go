// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package snowflakeaudit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type covSink struct {
	obs []model.Observation
	err error
}

func (s *covSink) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestCoverageOpenDefaultsAndClose(t *testing.T) {
	s := New()
	if s.follow {
		t.Fatal("New().follow = true, want false")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil {
		t.Fatal("Open with blank path = nil, want error")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            "  /tmp/access_history.ndjson  ",
		"follow":          "true",
		"shared_accounts": "SHARED_ROLE",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/tmp/access_history.ndjson" || !s.follow {
		t.Fatalf("opened source = path:%q follow:%v", s.path, s.follow)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestCoverageNonEmptyColumns(t *testing.T) {
	if got := nonEmptyColumns(nil); len(got) != 0 {
		t.Fatalf("nonEmptyColumns(nil) = %v, want empty", got)
	}
	got := nonEmptyColumns([]accessColumn{
		{ColumnName: "  "},
		{ColumnName: " EMAIL "},
		{ColumnName: ""},
		{ColumnName: "ID"},
	})
	if len(got) != 2 || got[0] != "EMAIL" || got[1] != "ID" {
		t.Fatalf("nonEmptyColumns = %v, want [EMAIL ID]", got)
	}
}

func TestCoverageBuildEdgesSkipsBucketsAndRoleConfidence(t *testing.T) {
	s := New()
	s.shared = identity.ParseSharedAccounts("ETL_POOL_ROLE")

	// Invalid timestamp -> nil.
	if edges := s.buildEdges(accessRow{QueryStartTime: "bad", UserName: "U1"}); len(edges) != 0 {
		t.Fatalf("invalid time edges = %+v, want nil", edges)
	}
	// Blank user -> nil.
	if edges := s.buildEdges(accessRow{QueryStartTime: "2026-06-03T10:00:00Z", UserName: "  "}); len(edges) != 0 {
		t.Fatalf("blank user edges = %+v, want nil", edges)
	}

	// Valid row spanning all three buckets + blank object name skipped + shared role flips confidence.
	row := accessRow{
		QueryStartTime: "2026-06-03 10:23:45.123 +0000",
		UserName:       "SVC_USER",
		RoleName:       "ETL_POOL_ROLE",
		DirectObjectsAccessed: []accessObject{
			{ObjectName: "  "},
			{ObjectName: "DB.SCH.T1", Columns: []accessColumn{{ColumnName: "C1"}, {ColumnName: " "}}},
		},
		BaseObjectsAccessed: []accessObject{
			{ObjectName: "DB.SCH.BASE_T"},
		},
		ObjectsModified: []accessObject{
			{ObjectName: "DB.SCH.OUT_T", Columns: []accessColumn{{ColumnName: "W1"}}},
		},
	}
	edges := s.buildEdges(row)
	if len(edges) != 3 {
		t.Fatalf("edges = %d, want 3 (%+v)", len(edges), edges)
	}
	if edges[0].ResourceKind != kindColumn || edges[0].ResourceRef != "DB.SCH.T1.C1" ||
		edges[0].Mode != model.ModeRead || edges[0].ToolRef != toolDirect ||
		edges[0].Confidence != model.ConfidenceApproximate {
		t.Errorf("direct edge = %+v", edges[0])
	}
	if edges[1].ResourceKind != kindTable || edges[1].ResourceRef != "DB.SCH.BASE_T" ||
		edges[1].Mode != model.ModeRead || edges[1].ToolRef != toolBase {
		t.Errorf("base edge = %+v", edges[1])
	}
	if edges[2].ResourceKind != kindColumn || edges[2].ResourceRef != "DB.SCH.OUT_T.W1" ||
		edges[2].Mode != model.ModeWrite || edges[2].ToolRef != toolModified {
		t.Errorf("modified edge = %+v", edges[2])
	}
}

func TestCoverageEmitAndGatherErrorPropagation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "export.ndjson")
	content := "not-json\n" +
		`{"QUERY_START_TIME":"2026-06-03T10:00:00Z","USER_NAME":"U1","DIRECT_OBJECTS_ACCESSED":[{"objectName":"DB.S.T"}]}` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   path,
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	wantErr := errors.New("sink failed")
	if err := s.Gather(context.Background(), &covSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}
}

func TestCoverageParseTimeAllLayouts(t *testing.T) {
	for _, in := range []string{
		"2026-06-03 10:23:45.123456789 +0000",
		"2026-06-03 10:23:45.123 +0000",
		"2026-06-03 10:23:45 +0000",
		"2026-06-03T10:23:45.123Z",
		"  2026-06-03T10:23:45Z  ",
	} {
		got, ok := parseTime(in)
		if !ok || got.Location() != time.UTC {
			t.Errorf("parseTime(%q) = (%v, %v), want UTC ok=true", in, got, ok)
		}
	}
	if _, ok := parseTime(""); ok {
		t.Error("parseTime(\"\") = true, want false")
	}
}
