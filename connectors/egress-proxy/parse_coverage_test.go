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

type errSink struct {
	err error
}

func (e errSink) Emit(_ context.Context, _ model.Observation) error {
	return e.err
}

type collectSink struct {
	obs []model.Observation
}

func (c *collectSink) Emit(_ context.Context, o model.Observation) error {
	c.obs = append(c.obs, o)
	return nil
}

func TestEgressProxyDescriptorCoverage(t *testing.T) {
	d := New().Descriptor()
	if d.Name != Name {
		t.Errorf("Name = %q, want %q", d.Name, Name)
	}
	if d.Type != sdk.TypeSource {
		t.Errorf("Type = %q, want %q", d.Type, sdk.TypeSource)
	}
	if len(d.ConfigFields) != 2 {
		t.Errorf("ConfigFields len = %d, want 2", len(d.ConfigFields))
	}
}

func TestEgressProxyAIHostCoverage(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		want   string
		wantOK bool
	}{
		{name: "simple", in: "api.example.com", want: "api.example.com", wantOK: true},
		{name: "uppercase and trailing dot", in: "  API.EXAMPLE.COM.  ", want: "api.example.com", wantOK: true},
		{name: "digits and hyphen", in: "a1-b2.c3.local", want: "a1-b2.c3.local", wantOK: true},
		{name: "empty", in: "   ", wantOK: false},
		{name: "leading hyphen", in: "-bad.example.com", wantOK: false},
		{name: "trailing hyphen", in: "bad-.example.com", wantOK: false},
		{name: "empty label", in: "a..b.com", wantOK: false},
		{name: "label too long", in: strings.Repeat("a", 64) + ".com", wantOK: false},
		{name: "host too long", in: strings.Repeat("a.", 127) + "com", wantOK: false},
		{name: "underscore rejected", in: "bad_host.example.com", wantOK: false},
		{name: "non-ascii rejected", in: "ex\u00e4mple.com", wantOK: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := aiHost(tc.in)
			if ok != tc.wantOK || got != tc.want {
				t.Errorf("aiHost(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestEgressProxyClassifyVerdictCoverage(t *testing.T) {
	tests := []struct {
		in     string
		want   meshobs.Verdict
		wantOK bool
	}{
		{"allow", meshobs.VerdictAllowed, true},
		{"ALLOWED", meshobs.VerdictAllowed, true},
		{" permit ", meshobs.VerdictAllowed, true},
		{"permitted", meshobs.VerdictAllowed, true},
		{"pass", meshobs.VerdictAllowed, true},
		{"passed", meshobs.VerdictAllowed, true},
		{"ok", meshobs.VerdictAllowed, true},
		{"accept", meshobs.VerdictAllowed, true},
		{"accepted", meshobs.VerdictAllowed, true},
		{"deny", meshobs.VerdictDenied, true},
		{"DENIED", meshobs.VerdictDenied, true},
		{"block", meshobs.VerdictDenied, true},
		{"blocked", meshobs.VerdictDenied, true},
		{"drop", meshobs.VerdictDenied, true},
		{"dropped", meshobs.VerdictDenied, true},
		{"reject", meshobs.VerdictDenied, true},
		{"rejected", meshobs.VerdictDenied, true},
		{"forbidden", meshobs.VerdictDenied, true},
		{"", meshobs.VerdictUnknown, false},
		{"audit", meshobs.VerdictUnknown, false},
	}
	for _, tc := range tests {
		got, ok := classifyVerdict(tc.in)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("classifyVerdict(%q) = (%v, %v), want (%v, %v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestEgressProxyParseTimeAndPrimitivesCoverage(t *testing.T) {
	timeTests := []struct {
		name   string
		in     string
		wantOK bool
	}{
		{name: "rfc3339nano", in: "2026-06-06T12:00:00.123456Z", wantOK: true},
		{name: "rfc3339", in: "2026-06-06T12:00:00+02:00", wantOK: true},
		{name: "bare iso", in: "2026-06-06T12:00:00", wantOK: true},
		{name: "space datetime", in: "2026-06-06 12:00:00", wantOK: true},
		{name: "space millis", in: "2026-06-06 12:00:00.250", wantOK: true},
		{name: "empty", in: "   ", wantOK: false},
		{name: "invalid", in: "yesterday", wantOK: false},
	}
	for _, tc := range timeTests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseTime(tc.in)
			if ok != tc.wantOK {
				t.Errorf("parseTime(%q) ok = %v, want %v", tc.in, ok, tc.wantOK)
			}
			if ok && got.Location() != time.UTC {
				t.Errorf("parseTime(%q) location = %v, want UTC", tc.in, got.Location())
			}
		})
	}

	if got := firstNonEmpty("", "  ", "  second ", "third"); got != "second" {
		t.Errorf("firstNonEmpty = %q, want second", got)
	}
	if got := firstNonEmpty("", "   "); got != "" {
		t.Errorf("firstNonEmpty all blank = %q, want empty", got)
	}

	portTests := []struct {
		name string
		vals []json.Number
		want int
	}{
		{name: "valid first", vals: []json.Number{"443", "80"}, want: 443},
		{name: "skip zero and negative", vals: []json.Number{"0", "-1", "8080"}, want: 8080},
		{name: "skip overflow and garbage", vals: []json.Number{"70000", "abc", "", "65535"}, want: 65535},
		{name: "all invalid", vals: []json.Number{"0", "99999"}, want: 0},
	}
	for _, tc := range portTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := firstPort(tc.vals...); got != tc.want {
				t.Errorf("firstPort(%v) = %d, want %d", tc.vals, got, tc.want)
			}
		})
	}

	if got := string(trimSpaceBytes([]byte(" \t\r\nhello\n\r\t "))); got != "hello" {
		t.Errorf("trimSpaceBytes = %q, want hello", got)
	}
	if got := string(trimSpaceBytes([]byte("   \t\n"))); got != "" {
		t.Errorf("trimSpaceBytes blank = %q, want empty", got)
	}
}

func TestEgressProxyResolveAndListFilesAndErrorsCoverage(t *testing.T) {
	raw := rawRecord{
		EventTime: "2026-06-06T12:00:00Z",
		Client:    "agent-1",
		Authority: "svc.example.com",
		DestPrt2:  json.Number("8443"),
		Method:    "  GET ",
		Result:    "denied",
		Policy:    "egress-block",
	}
	rec := raw.resolve()
	if rec.timestamp != "2026-06-06T12:00:00Z" || rec.identity != "agent-1" || rec.host != "svc.example.com" ||
		rec.port != 8443 || rec.method != "GET" || rec.decision != "denied" || rec.reason != "egress-block" {
		t.Errorf("unexpected resolved record: %+v", rec)
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"b.jsonl", "a.log", "c.json", "d.ndjson", "ignore.txt"} {
		content := `{"host":"ok.example","decision":"allow"}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatal(err)
	}
	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles: %v", err)
	}
	if len(files) != 4 {
		t.Fatalf("listFiles returned %d files (%v), want 4", len(files), files)
	}
	if filepath.Base(files[0]) != "a.log" || filepath.Base(files[3]) != "d.ndjson" {
		t.Errorf("files not sorted: %v", files)
	}

	sink := &collectSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather dir: %v", err)
	}
	if len(sink.obs) != 4 {
		t.Errorf("dir Gather emitted %d observations, want 4", len(sink.obs))
	}

	// Sink error must propagate even when ai_hosts is configured.
	sAI := New()
	if err := sAI.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":     filepath.Join(dir, "a.log"),
		"ai_hosts": "ok.example",
	}}); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("sink failed")
	if err := sAI.Gather(context.Background(), errSink{err: boom}); !errors.Is(err, boom) {
		t.Errorf("Gather sink error = %v, want %v", err, boom)
	}

	// Canceled context returns ctx.Err().
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sAI.Gather(canceled, sink); !errors.Is(err, context.Canceled) {
		t.Errorf("Gather canceled = %v, want context.Canceled", err)
	}
}
