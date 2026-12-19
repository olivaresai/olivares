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

func TestClassifyActionAllTokensAndUnknownP58(t *testing.T) {
	readTokens := []string{
		"listShares", "getShare",
		"listSchemas", "listTables", "listAllTables",
		"getTableVersion", "getMetadata",
		"queryTable", "getTableData",
	}
	for _, tok := range readTokens {
		if got := classifyAction(tok); got != model.ModeRead {
			t.Errorf("classifyAction(%q) = %q, want %q", tok, got, model.ModeRead)
		}
	}

	unknownTokens := []string{"", "getTableMetadata", "writeTable", "QUERYTABLE"}
	for _, tok := range unknownTokens {
		if got := classifyAction(tok); got != model.ModeUnknown {
			t.Errorf("classifyAction(%q) = %q, want %q", tok, got, model.ModeUnknown)
		}
	}
}

func TestParseEntryTrimmingAndValidationP58(t *testing.T) {
	if _, ok := parseEntry([]byte("{not-json")); ok {
		t.Fatal("parseEntry accepted malformed JSON")
	}
	if _, ok := parseEntry([]byte(`{"timestamp":"2026-06-03T10:00:00Z","recipient":"partner","share":"s","action":"   "}`)); ok {
		t.Fatal("parseEntry accepted whitespace-only action")
	}

	e, ok := parseEntry([]byte(`{"timestamp":"2026-06-03T10:00:00Z","recipient":" partner-a ","share":" finance ","schema":" pub ","table":" ledger ","action":" queryTable "}`))
	if !ok {
		t.Fatal("parseEntry rejected valid entry")
	}
	if e.Recipient != "partner-a" || e.Share != "finance" || e.Schema != "pub" || e.Table != "ledger" || e.Action != "queryTable" {
		t.Fatalf("unexpected trimmed entry: %+v", e)
	}
	if !isTableScoped(e) {
		t.Fatal("expected table-scoped entry to report isTableScoped=true")
	}
	e.Table = ""
	if isTableScoped(e) {
		t.Fatal("expected share-only entry to report isTableScoped=false")
	}
}

func TestResolveResourceAndParseTimeP58(t *testing.T) {
	if _, _, ok := resolveResource(entry{Share: "", Schema: "s", Table: "t"}); ok {
		t.Fatal("resolveResource should fail when share is empty")
	}

	kind, ref, ok := resolveResource(entry{Share: "analytics", Schema: "core", Table: "events"})
	if !ok || kind != resourceKindTable || ref != "analytics.core.events" {
		t.Fatalf("resolveResource(table) = (%q, %q, %v)", kind, ref, ok)
	}

	kind, ref, ok = resolveResource(entry{Share: "analytics"})
	if !ok || kind != resourceKindShare || ref != "analytics" {
		t.Fatalf("resolveResource(share) = (%q, %q, %v)", kind, ref, ok)
	}

	want := time.Date(2026, 6, 3, 10, 23, 45, 500000000, time.UTC)
	got, ok := parseTime(" 2026-06-03T12:23:45.5+02:00 ")
	if !ok || !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("parseTime offset = (%v, %v), want %v UTC", got, ok, want)
	}
	if _, ok := parseTime("2026-06-03 10:23:45"); ok {
		t.Fatal("parseTime accepted unsupported layout")
	}
}

func TestBuildEdgeRejectionsAndSharedConfidenceP58(t *testing.T) {
	src := New()
	src.shared = identity.ParseSharedAccounts("shared-partner")

	rejects := []entry{
		{Timestamp: "2026-06-03T10:23:45Z", Recipient: "", Share: "s", Action: "getShare"},
		{Timestamp: "not-a-time", Recipient: "p", Share: "s", Action: "getShare"},
		{Timestamp: "2026-06-03T10:23:45Z", Recipient: "p", Share: "", Action: "getShare"},
	}
	for i, e := range rejects {
		if _, ok := src.buildEdge(e); ok {
			t.Errorf("reject case %d unexpectedly emitted edge", i)
		}
	}

	edge, ok := src.buildEdge(entry{
		Timestamp: "2026-06-03T10:23:45Z",
		Recipient: "shared-partner",
		Share:     "rev",
		Schema:    "public",
		Table:     "invoices",
		Action:    "customAction",
	})
	if !ok {
		t.Fatal("expected buildEdge to succeed")
	}
	if edge.Confidence != model.ConfidenceApproximate || edge.Mode != model.ModeUnknown ||
		edge.ResourceKind != resourceKindTable || edge.ResourceRef != "rev.public.invoices" ||
		edge.Source != SignalDeltaSharing || edge.ToolRef != "customAction" {
		t.Fatalf("unexpected edge: %+v", edge)
	}
}

func TestGatherMixedBatchAndSinkErrorP58(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 3 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": " "}}); err == nil {
		t.Fatal("expected Open to fail on whitespace path")
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	dir := t.TempDir()
	logPath := filepath.Join(dir, "ds.ndjson")
	content := "bad-json\n" +
		`{"timestamp":"2026-06-03T10:23:45Z","recipient":"","share":"s1","action":"listSchemas"}` + "\n" +
		`{"timestamp":"2026-06-03T10:23:45Z","recipient":"partner-1","share":"s1","action":"listSchemas"}` + "\n" +
		`{"timestamp":"2026-06-03T10:23:46Z","recipient":"partner-1","share":"s1","schema":"sc","table":"tb","action":"queryTable"}` + "\n"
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
	if len(sink.edges) != 2 || sink.edges[0].ResourceKind != resourceKindShare || sink.edges[1].ResourceKind != resourceKindTable {
		t.Fatalf("unexpected gathered edges: %+v", sink.edges)
	}

	wantErr := errors.New("sink error")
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
