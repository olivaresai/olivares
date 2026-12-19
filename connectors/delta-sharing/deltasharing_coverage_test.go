// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package deltasharing

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type covSink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *covSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestCoverageNewAndClose(t *testing.T) {
	s := New()
	if !s.follow {
		t.Error("New().follow = false, want true")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close returned unexpected error: %v", err)
	}
}

func TestCoverageOpenValidationAndDefaults(t *testing.T) {
	ctx := context.Background()
	if err := New().Open(ctx, sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil {
		t.Fatal("Open with whitespace-only path should fail")
	}

	sDefault := New()
	if err := sDefault.Open(ctx, sdk.Config{Settings: map[string]string{"path": " /tmp/ds.ndjson "}}); err != nil {
		t.Fatalf("Open default: %v", err)
	}
	if sDefault.path != "/tmp/ds.ndjson" || !sDefault.follow {
		t.Errorf("got path=%q follow=%v, want /tmp/ds.ndjson true", sDefault.path, sDefault.follow)
	}

	sBatch := New()
	if err := sBatch.Open(ctx, sdk.Config{Settings: map[string]string{
		"path":            "/tmp/ds.ndjson",
		"follow":          "false",
		"shared_accounts": "partner-pool",
	}}); err != nil {
		t.Fatalf("Open batch: %v", err)
	}
	if sBatch.follow {
		t.Error("follow = true, want false")
	}
	if got := sBatch.shared.ConfidenceFor("partner-pool"); got != model.ConfidenceApproximate {
		t.Errorf("shared confidence = %q, want approximate", got)
	}
}

func TestCoverageBuildEdgeRejectionsAndSuccess(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            "unused",
		"follow":          "false",
		"shared_accounts": "partner-pool",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Share-level attributed read.
	shareEdge, ok := s.buildEdge(entry{
		Timestamp: "2026-06-04T09:15:01Z",
		Recipient: "acme-corp",
		Share:     "sales_share",
		Action:    "listShares",
	})
	if !ok {
		t.Fatal("buildEdge(share-level) returned ok=false")
	}
	if shareEdge.ResourceKind != resourceKindShare || shareEdge.ResourceRef != "sales_share" ||
		shareEdge.Mode != model.ModeRead || shareEdge.Confidence != model.ConfidenceAttributed ||
		shareEdge.Source != SignalDeltaSharing || shareEdge.ToolRef != "listShares" {
		t.Errorf("unexpected share edge: %+v", shareEdge)
	}

	// Table-scoped shared recipient with unknown action.
	tableEdge, ok := s.buildEdge(entry{
		Timestamp: "2026-06-04T11:15:01+02:00",
		Recipient: "partner-pool",
		Share:     "sales_share",
		Schema:    "public",
		Table:     "orders",
		Action:    "customAction",
	})
	if !ok {
		t.Fatal("buildEdge(table-scoped) returned ok=false")
	}
	wantTS := time.Date(2026, 6, 4, 9, 15, 1, 0, time.UTC)
	if tableEdge.ResourceKind != resourceKindTable || tableEdge.ResourceRef != "sales_share.public.orders" ||
		tableEdge.Mode != model.ModeUnknown || tableEdge.Confidence != model.ConfidenceApproximate ||
		tableEdge.ToolRef != "customAction" || !tableEdge.ObservedAt.Equal(wantTS) {
		t.Errorf("unexpected table edge: %+v", tableEdge)
	}

	rejections := []struct {
		name string
		e    entry
	}{
		{"missing recipient", entry{Timestamp: "2026-06-04T09:15:01Z", Share: "s", Action: "listShares"}},
		{"invalid timestamp", entry{Timestamp: "bad", Recipient: "r", Share: "s", Action: "listShares"}},
		{"missing share", entry{Timestamp: "2026-06-04T09:15:01Z", Recipient: "r", Action: "listShares"}},
	}
	for _, tc := range rejections {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := s.buildEdge(tc.e); ok {
				t.Errorf("buildEdge(%s) = ok=true, want false", tc.name)
			}
		})
	}
}

func TestCoverageIsTableScopedAndParseEntryEdgeCases(t *testing.T) {
	if !isTableScoped(entry{Table: "q3"}) {
		t.Error("isTableScoped should be true when Table is non-empty")
	}
	if isTableScoped(entry{Share: "s", Schema: "p"}) {
		t.Error("isTableScoped should be false when Table is empty")
	}
	if _, ok := parseEntry([]byte(`{"recipient":"r","share":"s","action":"   "}`)); ok {
		t.Error("parseEntry should reject whitespace-only action")
	}
	if _, ok := parseEntry(nil); ok {
		t.Error("parseEntry should reject empty input")
	}
}

func TestCoverageGatherEdgeCases(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "audit.ndjson")
	content := "{bad json\n" +
		`{"timestamp":"2026-06-04T09:15:01Z","recipient":"acme","share":"s"}` + "\n" +
		`{"timestamp":"2026-06-04T09:15:01Z","share":"s","action":"listShares"}` + "\n" +
		`{"timestamp":"2026-06-04T09:15:01Z","recipient":"acme","share":"s","schema":"pub","table":"t","action":"queryTable"}` + "\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   p,
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &covSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 1 || sink.edges[0].ResourceRef != "s.pub.t" {
		t.Fatalf("unexpected edges: %+v", sink.edges)
	}

	wantErr := errors.New("emit error")
	if err := s.Gather(context.Background(), &covSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Errorf("Gather sink error = %v, want %v", err, wantErr)
	}

	sMissing := New()
	if err := sMissing.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   filepath.Join(dir, "missing.ndjson"),
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open missing: %v", err)
	}
	if err := sMissing.Gather(context.Background(), &covSink{}); err == nil {
		t.Error("Gather on missing file should return error")
	}
}
