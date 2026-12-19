// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package icebergcatalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type covIcebergSink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *covIcebergSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestIcebergCatalogBuildEdgesEdgeCasesCoverage(t *testing.T) {
	s := &Source{shared: identity.ParseSharedAccounts("role:shared")}

	t.Run("unparseable snapshot_at returns false", func(t *testing.T) {
		if edges, ok := s.buildEdges(snapshot{SnapshotAt: "not-a-time"}); ok || len(edges) != 0 {
			t.Errorf("buildEdges(bad time) = (%+v, %v), want (nil, false)", edges, ok)
		}
	})

	t.Run("skips blank principals, blank tables, and metadata privileges", func(t *testing.T) {
		snap := snapshot{
			SnapshotAt: "2026-06-03T14:05:00Z",
			Grants: []grant{
				{Principal: "", Table: "cat.ns.t1", Privilege: "TABLE_READ_DATA"},
				{Principal: "role:a", Table: "", Privilege: "TABLE_READ_DATA"},
				{Principal: "role:a", Table: "cat.ns.t1", Privilege: "TABLE_DROP"},
				{Principal: "role:shared", Table: "cat.ns.t1", Privilege: " TABLE_READ_DATA "},
				{Principal: "role:dedicated", Table: "cat.ns.t2", Privilege: "TABLE_WRITE_DATA"},
			},
			VendedCredentials: []vendedCredential{
				{Principal: "", Table: "cat.ns.t1", Privileges: []string{"TABLE_READ_DATA"}},
				{Principal: "vended:1", Table: "", Privileges: []string{"TABLE_READ_DATA"}},
				{Principal: "vended:2", Table: "cat.ns.t3", Privileges: []string{"TABLE_CREATE", " TABLE_WRITE_DATA "}},
			},
		}
		edges, ok := s.buildEdges(snap)
		if !ok {
			t.Fatal("expected ok=true")
		}
		if len(edges) != 3 {
			t.Fatalf("len(edges) = %d, want 3 (edges=%+v)", len(edges), edges)
		}
		if edges[0].OriginRef != "role:shared" || edges[0].Confidence != model.ConfidenceApproximate || edges[0].ToolRef != "TABLE_READ_DATA" || edges[0].Mode != model.ModeRead {
			t.Errorf("edge[0] = %+v", edges[0])
		}
		if edges[1].OriginRef != "role:dedicated" || edges[1].Confidence != model.ConfidenceAttributed || edges[1].Mode != model.ModeWrite {
			t.Errorf("edge[1] = %+v", edges[1])
		}
		if edges[2].OriginRef != "vended:2" || edges[2].Confidence != model.ConfidenceApproximate || edges[2].ToolRef != "TABLE_WRITE_DATA" || edges[2].ResourceRef != "cat.ns.t3" {
			t.Errorf("edge[2] = %+v", edges[2])
		}
	})
}

func TestIcebergCatalogGatherAndCloseErrorsCoverage(t *testing.T) {
	dir := t.TempDir()

	t.Run("Close returns nil", func(t *testing.T) {
		if err := New().Close(context.Background()); err != nil {
			t.Errorf("Close() = %v, want nil", err)
		}
	})

	t.Run("Gather missing file returns error", func(t *testing.T) {
		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"path": filepath.Join(dir, "missing.json"),
		}}); err != nil {
			t.Fatal(err)
		}
		if err := s.Gather(context.Background(), &covIcebergSink{}); err == nil {
			t.Fatal("Gather(missing) = nil, want error")
		}
	})

	t.Run("Gather invalid JSON returns parse error", func(t *testing.T) {
		bad := filepath.Join(dir, "bad.json")
		if err := os.WriteFile(bad, []byte("{broken"), 0o600); err != nil {
			t.Fatal(err)
		}
		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": bad}}); err != nil {
			t.Fatal(err)
		}
		err := s.Gather(context.Background(), &covIcebergSink{})
		if err == nil || !strings.Contains(err.Error(), "parse snapshot") {
			t.Fatalf("Gather(bad JSON) = %v, want parse snapshot error", err)
		}
	})

	t.Run("Gather propagates sink error and canceled context", func(t *testing.T) {
		good := filepath.Join(dir, "good.json")
		payload := `{"snapshot_at":"2026-06-03T14:05:00Z","grants":[{"principal":"role:a","table":"c.n.t","privilege":"TABLE_READ_DATA"}]}`
		if err := os.WriteFile(good, []byte(payload), 0o600); err != nil {
			t.Fatal(err)
		}
		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": good}}); err != nil {
			t.Fatal(err)
		}

		wantErr := errors.New("sink boom")
		if err := s.Gather(context.Background(), &covIcebergSink{err: wantErr}); !errors.Is(err, wantErr) {
			t.Fatalf("Gather(err sink) = %v, want %v", err, wantErr)
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := s.Gather(ctx, &covIcebergSink{}); err == nil {
			t.Fatal("Gather(canceled) = nil, want error")
		}
	})
}
