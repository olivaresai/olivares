// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package egressproxy

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/meshobs"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p37Sink struct {
	obs   []model.Observation
	errAt int // 1-based emit call that fails; 0 = never
	err   error
	emits int
}

func (s *p37Sink) Emit(_ context.Context, o model.Observation) error {
	s.emits++
	if s.errAt > 0 && s.emits == s.errAt {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestDescriptorOpenAndAIHostValidationP37(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 2 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Missing path fails Open.
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  "}}); err == nil {
		t.Fatal("Open(empty path) = nil, want error")
	}

	// aiHost table-driven validation.
	cases := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"api.openai.com", "api.openai.com", true},
		{"  API.Anthropic.COM. ", "api.anthropic.com", true},
		{"a-1.b2.example.org", "a-1.b2.example.org", true},
		{"", "", false},
		{"https://api.openai.com", "", false},
		{"api.openai.com:443", "", false},
		{"*.openai.com", "", false},
		{"-bad.example.com", "", false},
		{"bad-.example.com", "", false},
		{"a..b.com", "", false},
		{"caf\u00e9.example.com", "", false},
		{strings.Repeat("a", 64) + ".com", "", false},
		{strings.Repeat("a.", 128) + "com", "", false},
	}
	for _, tc := range cases {
		got, ok := aiHost(tc.in)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("aiHost(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}

	// Invalid ai_hosts fails Open.
	err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":     "/tmp/x.log",
		"ai_hosts": "api.openai.com,*.bad.example",
	}})
	if err == nil || !strings.Contains(err.Error(), "ai_hosts") {
		t.Fatalf("Open(invalid ai_hosts) = %v", err)
	}

	// Valid ai_hosts succeeds.
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":     "/tmp/x.log",
		"ai_hosts": "api.openai.com, API.ANTHROPIC.COM.",
	}}); err != nil {
		t.Fatalf("Open(valid ai_hosts) = %v", err)
	}
	if !src.aiHosts["api.openai.com"] || !src.aiHosts["api.anthropic.com"] {
		t.Fatalf("aiHosts = %+v", src.aiHosts)
	}
}

func TestParseHelpersAndResolveAliasesP37(t *testing.T) {
	// parseLine edge cases.
	for _, bad := range []string{"", "   \t\n", "[1,2,3]", "{not-json", `{"decision":"allow"}`} {
		if _, ok := parseLine([]byte(bad)); ok {
			t.Errorf("parseLine(%q) = ok, want false", bad)
		}
	}

	// Alias resolution precedence and fallback.
	rec, ok := parseLine([]byte(`{"eventTime":"2026-06-01 12:30:45.123","client":"svc-a","authority":"api.example.com","destination_port":"443","method":" POST ","result":"permitted","policy":"allow-ai"}`))
	if !ok {
		t.Fatal("parseLine valid aliases returned false")
	}
	if rec.timestamp != "2026-06-01 12:30:45.123" || rec.identity != "svc-a" || rec.host != "api.example.com" || rec.port != 443 || rec.method != "POST" || rec.decision != "permitted" || rec.reason != "allow-ai" {
		t.Fatalf("resolved record = %+v", rec)
	}

	// firstPort boundaries.
	if got := firstPort(json.Number(""), json.Number("0"), json.Number("-1"), json.Number("70000"), json.Number("abc"), json.Number("8080")); got != 8080 {
		t.Errorf("firstPort = %d, want 8080", got)
	}
	if got := firstPort(json.Number("0"), json.Number("65536")); got != 0 {
		t.Errorf("firstPort out-of-range = %d, want 0", got)
	}

	// classifyVerdict table.
	for _, tok := range []string{"allow", "ALLOWED", "permit", "permitted", "pass", "passed", "ok", "accept", "accepted"} {
		v, ok := classifyVerdict(" " + tok + " ")
		if !ok || v != meshobs.VerdictAllowed {
			t.Errorf("classifyVerdict(%q) = (%v, %v), want Allowed", tok, v, ok)
		}
	}
	for _, tok := range []string{"deny", "DENIED", "block", "blocked", "drop", "dropped", "reject", "rejected", "forbidden"} {
		v, ok := classifyVerdict(tok)
		if !ok || v != meshobs.VerdictDenied {
			t.Errorf("classifyVerdict(%q) = (%v, %v), want Denied", tok, v, ok)
		}
	}
	for _, tok := range []string{"", "unknown", "audit", "shadow"} {
		if v, ok := classifyVerdict(tok); ok || v != meshobs.VerdictUnknown {
			t.Errorf("classifyVerdict(%q) = (%v, %v), want Unknown/false", tok, v, ok)
		}
	}

	// parseTime layouts.
	for _, ts := range []string{
		"2026-06-01T12:00:00.123456Z",
		"2026-06-01T12:00:00+02:00",
		"2026-06-01T12:00:00",
		"2026-06-01 12:00:00",
		"2026-06-01 12:00:00.500",
	} {
		parsed, ok := parseTime(ts)
		if !ok || parsed.IsZero() || parsed.Location() != time.UTC {
			t.Errorf("parseTime(%q) = (%v, %v), want valid UTC", ts, parsed, ok)
		}
	}
	if _, ok := parseTime("   "); ok {
		t.Error("parseTime(blank) = ok, want false")
	}
	if _, ok := parseTime("not-a-date"); ok {
		t.Error("parseTime(invalid) = ok, want false")
	}
}

func TestGatherDirectoryAIHostsAndErrorsP37(t *testing.T) {
	dir := t.TempDir()
	// Ignored extension and subdirectory.
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte(`{"host":"ignored.example","decision":"allow"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	log1 := strings.Join([]string{
		"",
		"not json",
		`{"host":"api.openai.com","decision":"allow","port":443,"method":"POST"}`,
		`{"ts":"2026-06-01T10:00:00Z","host":"blocked.example.com","decision":"deny","reason":"not allowlisted"}`,
		`{"host":"unknown.example.com","decision":"audit"}`,
	}, "\n")
	if err := os.WriteFile(filepath.Join(dir, "a.jsonl"), []byte(log1), 0o600); err != nil {
		t.Fatal(err)
	}

	fixedNow := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixedNow }
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":     dir,
		"ai_hosts": "api.openai.com",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p37Sink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}

	var sawAIEdge, sawDenyFinding, sawCollectionReport bool
	for _, o := range sink.obs {
		switch v := o.(type) {
		case model.EdgeObservation:
			if v.Source == SignalAIEndpoint {
				sawAIEdge = true
				if !v.ObservedAt.IsZero() {
					t.Errorf("AI edge without log timestamp should have zero ObservedAt, got %v", v.ObservedAt)
				}
			}
		case model.FindingReport:
			sawDenyFinding = true
		case model.InventoryCollectionReport:
			sawCollectionReport = true
			if v.State != "unknown" || v.Reason != "scope_unproven" {
				t.Errorf("unexpected collection report: %+v", v)
			}
		}
	}
	if !sawAIEdge || !sawDenyFinding || !sawCollectionReport {
		t.Fatalf("missing expected observations: ai=%v deny=%v report=%v (total=%d)", sawAIEdge, sawDenyFinding, sawCollectionReport, len(sink.obs))
	}

	// Missing path with ai_hosts emits unavailable collection report instead of returning PathError.
	srcMissing := New()
	srcMissing.now = func() time.Time { return fixedNow }
	_ = srcMissing.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":     filepath.Join(dir, "does-not-exist.jsonl"),
		"ai_hosts": "api.openai.com",
	}})
	missSink := &p37Sink{}
	if err := srcMissing.Gather(context.Background(), missSink); err != nil {
		t.Fatalf("Gather missing path with ai_hosts: %v", err)
	}
	if len(missSink.obs) != 1 {
		t.Fatalf("expected 1 unavailable report, got %d", len(missSink.obs))
	}
	rep, ok := missSink.obs[0].(model.InventoryCollectionReport)
	if !ok || rep.State != "unavailable" || rep.Reason != "gather_error" {
		t.Fatalf("unexpected missing report: %+v", missSink.obs[0])
	}

	// Sink error is preserved even with ai_hosts set.
	failSink := &p37Sink{errAt: 1, err: errors.New("sink boom")}
	if err := src.Gather(context.Background(), failSink); err == nil || !strings.Contains(err.Error(), "sink boom") {
		t.Fatalf("expected sink error preserved, got %v", err)
	}

	// Canceled context stops Gather without emitting collection report.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelSink := &p37Sink{}
	if err := src.Gather(cctx, cancelSink); err == nil {
		t.Fatal("Gather(canceled) = nil, want error")
	}
	if len(cancelSink.obs) != 0 {
		t.Fatalf("expected 0 observations on canceled ctx, got %d", len(cancelSink.obs))
	}
}
