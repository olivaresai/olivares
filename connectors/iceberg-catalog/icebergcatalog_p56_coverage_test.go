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
	"time"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type sinkFuncP56 func(ctx context.Context, obs model.Observation) error

func (f sinkFuncP56) Emit(ctx context.Context, obs model.Observation) error {
	return f(ctx, obs)
}

func TestPrivilegeToModeWhitespaceAndUnknownP56(t *testing.T) {
	cases := []struct {
		in       string
		wantMode model.AccessMode
		wantOK   bool
	}{
		{"TABLE_READ_DATA", model.ModeRead, true},
		{"  TABLE_WRITE_DATA \t ", model.ModeWrite, true},
		{"table_read_data", "", false},
		{"TABLE_CREATE", "", false},
		{"TABLE_DROP", "", false},
		{"TABLE_READ_PROPERTIES", "", false},
		{"", "", false},
	}

	for _, tc := range cases {
		mode, ok := privilegeToMode(tc.in)
		if mode != tc.wantMode || ok != tc.wantOK {
			t.Fatalf("privilegeToMode(%q) = (%q, %v), want (%q, %v)", tc.in, mode, ok, tc.wantMode, tc.wantOK)
		}
	}
}

func TestParseTimeLayoutsAndNormalizationP56(t *testing.T) {
	ts1, ok := parseTime("  2026-07-01T14:30:00.123456789+02:00  ")
	if !ok {
		t.Fatal("parseTime(RFC3339Nano with offset) returned ok=false")
	}
	want1 := time.Date(2026, 7, 1, 12, 30, 0, 123456789, time.UTC)
	if !ts1.Equal(want1) || ts1.Location() != time.UTC {
		t.Fatalf("ts1 = %v (%v), want %v (UTC)", ts1, ts1.Location(), want1)
	}

	ts2, ok := parseTime("2026-07-01T12:30:00Z")
	if !ok || !ts2.Equal(time.Date(2026, 7, 1, 12, 30, 0, 0, time.UTC)) {
		t.Fatalf("parseTime(RFC3339) = (%v, %v)", ts2, ok)
	}

	for _, bad := range []string{"", "   ", "2026-07-01", "not-a-timestamp"} {
		if _, ok := parseTime(bad); ok {
			t.Fatalf("parseTime(%q) returned ok=true, want false", bad)
		}
	}
}

func TestBuildEdgesFilteringAndAttributionP56(t *testing.T) {
	s := New()
	s.shared = identity.ParseSharedAccounts("role:pooled_etl")

	if _, ok := s.buildEdges(snapshot{SnapshotAt: "invalid-time"}); ok {
		t.Fatal("buildEdges accepted invalid snapshot_at")
	}

	snap := snapshot{
		SnapshotAt: "2026-07-01T15:00:00Z",
		Grants: []grant{
			{Principal: "", Table: "cat.ns.t1", Privilege: "TABLE_READ_DATA"},
			{Principal: "role:a", Table: "", Privilege: "TABLE_READ_DATA"},
			{Principal: "role:a", Table: "cat.ns.t1", Privilege: "TABLE_CREATE"},
			{Principal: "role:analyst", Table: "cat.ns.t1", Privilege: " TABLE_READ_DATA "},
			{Principal: "role:pooled_etl", Table: "cat.ns.t2", Privilege: "TABLE_WRITE_DATA"},
		},
		VendedCredentials: []vendedCredential{
			{Principal: "", Table: "cat.ns.t1", Privileges: []string{"TABLE_READ_DATA"}},
			{Principal: "vended:1", Table: "", Privileges: []string{"TABLE_READ_DATA"}},
			{Principal: "vended:2", Table: "cat.ns.t3", Privileges: []string{"TABLE_DROP", " TABLE_WRITE_DATA "}},
		},
	}

	edges, ok := s.buildEdges(snap)
	if !ok {
		t.Fatal("buildEdges returned ok=false for valid snapshot")
	}
	if len(edges) != 3 {
		t.Fatalf("edges len = %d, want 3: %+v", len(edges), edges)
	}

	if edges[0].OriginRef != "role:analyst" || edges[0].Confidence != model.ConfidenceAttributed || edges[0].ToolRef != "TABLE_READ_DATA" || edges[0].Mode != model.ModeRead {
		t.Fatalf("edge[0] = %+v", edges[0])
	}
	if edges[1].OriginRef != "role:pooled_etl" || edges[1].Confidence != model.ConfidenceApproximate || edges[1].Mode != model.ModeWrite {
		t.Fatalf("edge[1] = %+v", edges[1])
	}
	if edges[2].OriginRef != "vended:2" || edges[2].Confidence != model.ConfidenceApproximate || edges[2].ToolRef != "TABLE_WRITE_DATA" || edges[2].ResourceKind != resourceKind {
		t.Fatalf("edge[2] = %+v", edges[2])
	}
}

func TestOpenFollowAndGatherErrorPathsP56(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil || !strings.Contains(err.Error(), "path is required") {
		t.Fatalf("Open(whitespace path) err = %v", err)
	}

	dir := t.TempDir()
	missingPath := filepath.Join(dir, "missing.json")
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            missingPath,
		"follow":          "true",
		"shared_accounts": "role:shared",
	}}); err != nil {
		t.Fatalf("Open(valid): %v", err)
	}
	if !s.follow {
		t.Fatal("follow flag was not parsed as true")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	noopSink := sinkFuncP56(func(context.Context, model.Observation) error { return nil })
	if err := s.Gather(context.Background(), noopSink); err == nil {
		t.Fatal("Gather on missing file succeeded, want error")
	}

	badJSONPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badJSONPath, []byte(`{"snapshot_at":`), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	s.path = badJSONPath
	if err := s.Gather(context.Background(), noopSink); err == nil || !strings.Contains(err.Error(), "parse snapshot") {
		t.Fatalf("Gather on malformed JSON err = %v", err)
	}

	validPath := filepath.Join(dir, "valid.json")
	payload := `{"snapshot_at":"2026-07-01T15:00:00Z","grants":[{"principal":"role:a","table":"cat.ns.t","privilege":"TABLE_READ_DATA"}]}`
	if err := os.WriteFile(validPath, []byte(payload), 0o600); err != nil {
		t.Fatalf("WriteFile valid: %v", err)
	}
	s.path = validPath

	sinkErr := errors.New("sink unavailable")
	if err := s.Gather(context.Background(), sinkFuncP56(func(context.Context, model.Observation) error {
		return sinkErr
	})); !errors.Is(err, sinkErr) {
		t.Fatalf("Gather sink error = %v, want sinkErr", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, noopSink); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled ctx = %v, want context.Canceled", err)
	}
}

func TestReadFileCappedSuccessAndMissingFileP56(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "snap.json")
	want := []byte(`{"snapshot_at":"2026-07-01T00:00:00Z"}`)
	if err := os.WriteFile(p, want, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := readFileCapped(p)
	if err != nil {
		t.Fatalf("readFileCapped(valid): %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("readFileCapped = %q, want %q", string(got), string(want))
	}

	if _, err := readFileCapped(filepath.Join(dir, "nope.json")); err == nil {
		t.Fatal("readFileCapped(missing) succeeded, want error")
	}
}
