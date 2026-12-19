// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mongoaudit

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
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  "}}); err == nil {
		t.Fatal("Open with blank path = nil, want error")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            " /var/log/mongodb/audit.json ",
		"follow":          "false",
		"shared_accounts": "app_svc",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/var/log/mongodb/audit.json" || s.follow {
		t.Fatalf("opened source = path:%q follow:%v", s.path, s.follow)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestCoverageBuildEdgeRejections(t *testing.T) {
	s := New()
	cases := []struct {
		name string
		line string
	}{
		{"invalid json", "not-json"},
		{"non-authCheck atype", `{"atype":"authenticate","ts":{"$date":"2026-06-03T10:23:45Z"},"users":[{"user":"u","db":"admin"}],"param":{"command":"find","ns":"db.c"},"result":0}`},
		{"denied result", `{"atype":"authCheck","ts":{"$date":"2026-06-03T10:23:45Z"},"users":[{"user":"u","db":"admin"}],"param":{"command":"find","ns":"db.c"},"result":13}`},
		{"no users", `{"atype":"authCheck","ts":{"$date":"2026-06-03T10:23:45Z"},"users":[],"param":{"command":"find","ns":"db.c"},"result":0}`},
		{"blank user", `{"atype":"authCheck","ts":{"$date":"2026-06-03T10:23:45Z"},"users":[{"user":"  ","db":"admin"}],"param":{"command":"find","ns":"db.c"},"result":0}`},
		{"invalid timestamp", `{"atype":"authCheck","ts":{"$date":"bad-ts"},"users":[{"user":"u","db":"admin"}],"param":{"command":"find","ns":"db.c"},"result":0}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if edge, ok := s.buildEdge([]byte(tc.line)); ok {
				t.Fatalf("buildEdge = %+v, want ok=false", edge)
			}
		})
	}
}

func TestCoverageBuildEdgeModesResourcesAndSharedConfidence(t *testing.T) {
	s := New()
	s.shared = identity.ParseSharedAccounts("pool_user")

	// Read on collection with bare user matching shared_accounts.
	readLine := `{"atype":"authCheck","ts":{"$date":"2026-06-03T10:23:45-0000"},"users":[{"user":"pool_user","db":"admin"}],"param":{"command":"find","ns":"sales.orders"},"result":0}`
	e, ok := s.buildEdge([]byte(readLine))
	if !ok {
		t.Fatal("buildEdge(read) = false, want true")
	}
	if e.OriginRef != "pool_user@admin" || e.ResourceKind != "mongo.collection" || e.ResourceRef != "sales.orders" ||
		e.Mode != model.ModeRead || e.Confidence != model.ConfidenceApproximate || e.Source != SignalMongoAudit {
		t.Fatalf("read edge = %+v", e)
	}

	// Write on database-scoped namespace with user without DB.
	writeLine := `{"atype":"authCheck","ts":{"$date":"2026-06-03T10:23:45Z"},"users":[{"user":"writer","db":""}],"param":{"command":"dropDatabase","ns":"staging"},"result":0}`
	e2, ok := s.buildEdge([]byte(writeLine))
	if !ok {
		t.Fatal("buildEdge(write) = false, want true")
	}
	if e2.OriginRef != "writer" || e2.ResourceKind != "mongo.database" || e2.ResourceRef != "staging" ||
		e2.Mode != model.ModeWrite || e2.Confidence != model.ConfidenceAttributed {
		t.Fatalf("write edge = %+v", e2)
	}

	// Unknown command emits ModeUnknown.
	unkLine := `{"atype":"authCheck","ts":{"$date":"2026-06-03T10:23:45.123Z"},"users":[{"user":"ops","db":"admin"}],"param":{"command":"serverStatus","ns":"admin"},"result":0}`
	e3, ok := s.buildEdge([]byte(unkLine))
	if !ok || e3.Mode != model.ModeUnknown || e3.ToolRef != "serverStatus" {
		t.Fatalf("unknown command edge = %+v ok=%v", e3, ok)
	}
}

func TestCoverageParseTimeAllLayouts(t *testing.T) {
	for _, in := range []string{
		"2026-06-03T10:23:45.123456Z",
		"2026-06-03T10:23:45Z",
		"  2026-06-03T10:23:45.500+0000  ",
		"2026-06-03T12:23:45+0200",
	} {
		got, ok := parseTime(in)
		if !ok || got.Location() != time.UTC {
			t.Errorf("parseTime(%q) = (%v, %v), want UTC ok=true", in, got, ok)
		}
	}
}

func TestCoverageGatherSinkError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.json")
	line := `{"atype":"authCheck","ts":{"$date":"2026-06-03T10:23:45Z"},"users":[{"user":"u","db":"admin"}],"param":{"command":"find","ns":"db.col"},"result":0}` + "\n"
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   path,
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	wantErr := errors.New("sink error")
	if err := s.Gather(context.Background(), &covSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}
}
