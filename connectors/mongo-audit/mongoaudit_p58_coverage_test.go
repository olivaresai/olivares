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

type p58Sink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *p58Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestCommandToModeAllCommandsAndUnknownP58(t *testing.T) {
	reads := []string{"find", "aggregate", "count", "distinct", "getMore", "listCollections", "listIndexes"}
	for _, cmd := range reads {
		if got := commandToMode(cmd); got != model.ModeRead {
			t.Errorf("commandToMode(%q) = %q, want %q", cmd, got, model.ModeRead)
		}
	}

	writes := []string{
		"insert", "update", "delete", "findAndModify", "create",
		"createIndexes", "drop", "dropDatabase", "renameCollection",
	}
	for _, cmd := range writes {
		if got := commandToMode(cmd); got != model.ModeWrite {
			t.Errorf("commandToMode(%q) = %q, want %q", cmd, got, model.ModeWrite)
		}
	}

	unknowns := []string{"", "FIND", "serverStatus", "ping", "hello"}
	for _, cmd := range unknowns {
		if got := commandToMode(cmd); got != model.ModeUnknown {
			t.Errorf("commandToMode(%q) = %q, want %q", cmd, got, model.ModeUnknown)
		}
	}
}

func TestResourceForAndOriginRefBoundariesP58(t *testing.T) {
	resCases := []struct {
		ns       string
		wantKind string
		wantRef  string
	}{
		{"app.users", "mongo.collection", "app.users"},
		{" app.users.archive ", "mongo.collection", "app.users.archive"},
		{"app.", "mongo.database", "app"},
		{"admin", "mongo.database", "admin"},
		{"   ", "mongo.database", ""},
	}
	for _, tc := range resCases {
		kind, ref := resourceFor(tc.ns)
		if kind != tc.wantKind || ref != tc.wantRef {
			t.Errorf("resourceFor(%q) = (%q, %q), want (%q, %q)", tc.ns, kind, ref, tc.wantKind, tc.wantRef)
		}
	}

	originCases := []struct {
		name  string
		users []mongoUser
		want  string
	}{
		{name: "empty", users: nil, want: ""},
		{name: "blank_user", users: []mongoUser{{User: "  ", DB: "admin"}}, want: ""},
		{name: "user_without_db", users: []mongoUser{{User: "svc_reader", DB: " "}}, want: "svc_reader"},
		{name: "user_with_db", users: []mongoUser{{User: "analyst", DB: "admin"}}, want: "analyst@admin"},
		{name: "multiple_takes_first", users: []mongoUser{{User: "first", DB: "app"}, {User: "second", DB: "admin"}}, want: "first@app"},
	}
	for _, tc := range originCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := originRef(tc.users); got != tc.want {
				t.Fatalf("originRef(%+v) = %q, want %q", tc.users, got, tc.want)
			}
		})
	}
}

func TestParseTimeLayoutsAndOffsetsP58(t *testing.T) {
	wantBase := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
	valid := []struct {
		in   string
		want time.Time
	}{
		{"2026-06-03T10:23:45.806Z", wantBase.Add(806 * time.Millisecond)},
		{" 2026-06-03T10:23:45Z ", wantBase},
		{"2026-06-03T10:23:45.806+0000", wantBase.Add(806 * time.Millisecond)},
		{"2026-06-03T04:53:45-0530", wantBase},
		{"2026-06-03T12:23:45+02:00", wantBase},
	}
	for _, tc := range valid {
		got, ok := parseTime(tc.in)
		if !ok {
			t.Fatalf("parseTime(%q) failed", tc.in)
		}
		if !got.Equal(tc.want) || got.Location() != time.UTC {
			t.Errorf("parseTime(%q) = %v (%v), want %v (UTC)", tc.in, got, got.Location(), tc.want)
		}
	}

	for _, bad := range []string{"", "   ", "2026-06-03 10:23:45", "invalid"} {
		if _, ok := parseTime(bad); ok {
			t.Errorf("parseTime(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestBuildEdgeFilteringAndSharedConfidenceP58(t *testing.T) {
	src := New()
	src.shared = identity.ParseSharedAccounts("shared_svc,pool@admin")

	rejectLines := []string{
		"{bad-json",
		`{"atype":"authenticate","ts":{"$date":"2026-06-03T10:23:45Z"},"users":[{"user":"u","db":"admin"}],"param":{"command":"find","ns":"app.c"},"result":0}`,
		`{"atype":"authCheck","ts":{"$date":"2026-06-03T10:23:45Z"},"users":[{"user":"u","db":"admin"}],"param":{"command":"find","ns":"app.c"},"result":13}`,
		`{"atype":"authCheck","ts":{"$date":"2026-06-03T10:23:45Z"},"users":[],"param":{"command":"find","ns":"app.c"},"result":0}`,
		`{"atype":"authCheck","ts":{"$date":"bad"},"users":[{"user":"u","db":"admin"}],"param":{"command":"find","ns":"app.c"},"result":0}`,
	}
	for i, line := range rejectLines {
		if _, ok := src.buildEdge([]byte(line)); ok {
			t.Errorf("reject line %d unexpectedly produced an edge", i)
		}
	}

	// Match shared account by bare user name.
	edge, ok := src.buildEdge([]byte(`{"atype":"authCheck","ts":{"$date":"2026-06-03T10:23:45.100+0000"},"users":[{"user":"shared_svc","db":"app"}],"param":{"command":"insert","ns":"app.orders"},"result":0}`))
	if !ok {
		t.Fatal("expected valid authCheck to emit edge")
	}
	if edge.OriginRef != "shared_svc@app" || edge.Confidence != model.ConfidenceApproximate || edge.Mode != model.ModeWrite {
		t.Fatalf("unexpected edge: %+v", edge)
	}

	// Match shared account by full user@db reference, database-level namespace, unknown command.
	edge, ok = src.buildEdge([]byte(`{"atype":"authCheck","ts":{"$date":"2026-06-03T10:23:45Z"},"users":[{"user":"pool","db":"admin"}],"param":{"command":"customOp","ns":"admin"},"result":0}`))
	if !ok {
		t.Fatal("expected valid database-level authCheck to emit edge")
	}
	if edge.ResourceKind != "mongo.database" || edge.ResourceRef != "admin" || edge.Mode != model.ModeUnknown || edge.Confidence != model.ConfidenceApproximate {
		t.Fatalf("unexpected edge: %+v", edge)
	}
}

func TestGatherMixedLinesAndSinkErrorP58(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 3 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  "}}); err == nil {
		t.Fatal("expected Open to reject blank path")
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}

	dir := t.TempDir()
	logPath := filepath.Join(dir, "mongo.ndjson")
	content := "not-json\n" +
		`{"atype":"authCheck","ts":{"$date":"2026-06-03T10:23:45Z"},"users":[{"user":"alice","db":"admin"}],"param":{"command":"find","ns":"shop.items"},"result":13}` + "\n" +
		`{"atype":"authCheck","ts":{"$date":"2026-06-03T10:23:46Z"},"users":[{"user":"alice","db":"admin"}],"param":{"command":"find","ns":"shop.items"},"result":0}` + "\n"
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   logPath,
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p58Sink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 1 || sink.edges[0].ResourceRef != "shop.items" || sink.edges[0].Source != SignalMongoAudit {
		t.Fatalf("unexpected edges: %+v", sink.edges)
	}

	wantErr := errors.New("emit failed")
	if err := src.Gather(context.Background(), &p58Sink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   filepath.Join(dir, "missing.ndjson"),
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open missing path: %v", err)
	}
	if err := src.Gather(context.Background(), &p58Sink{}); err == nil {
		t.Fatal("expected Gather to fail on missing file")
	}
}
