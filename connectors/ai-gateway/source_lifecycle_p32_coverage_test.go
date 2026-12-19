// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package aigateway

import (
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p32Sink struct {
	samples []model.CostSample
	errAt   int
	err     error
}

func (s *p32Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil && len(s.samples) == s.errAt {
		return s.err
	}
	if cs, ok := obs.(model.CostSample); ok {
		s.samples = append(s.samples, cs)
	}
	return nil
}

func p32WriteGzip(t *testing.T, dst string, body []byte) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatalf("create %s: %v", dst, err)
	}
	defer func() { _ = f.Close() }()
	gz := gzip.NewWriter(f)
	if _, err := gz.Write(body); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
}

func TestDescriptorAndLifecycleP32(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name {
		t.Fatalf("Descriptor.Name = %q, want %q", d.Name, Name)
	}
	if d.Version == "" || d.APIVersion != sdk.APIVersion {
		t.Fatalf("Descriptor version/api = %q/%q, want non-empty/%q", d.Version, d.APIVersion, sdk.APIVersion)
	}
	if d.Type != sdk.TypeSource {
		t.Fatalf("Descriptor.Type = %q, want %q", d.Type, sdk.TypeSource)
	}
	if d.Title == "" || d.Description == "" {
		t.Fatalf("Descriptor title/description must be non-empty: %+v", d)
	}
	if len(d.ConfigFields) != 1 || d.ConfigFields[0].Key != "path" || !d.ConfigFields[0].Required {
		t.Fatalf("Descriptor.ConfigFields = %+v, want single required path field", d.ConfigFields)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "   \t  "}}); err == nil {
		t.Fatal("Open with whitespace-only path should error")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  /tmp/example.jsonl  "}}); err != nil {
		t.Fatalf("Open with padded path: %v", err)
	}
	if s.path != "/tmp/example.jsonl" {
		t.Fatalf("Open did not trim path: got %q", s.path)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestClockFallbackAndOverrideP32(t *testing.T) {
	s := New()
	before := time.Now().Add(-time.Second)
	got := s.clock()
	after := time.Now().Add(time.Second)
	if got.Before(before) || got.After(after) {
		t.Fatalf("default clock %v outside [%v, %v]", got, before, after)
	}

	fixed := time.Date(2026, 7, 1, 9, 30, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if !s.clock().Equal(fixed) {
		t.Fatalf("injected clock = %v, want %v", s.clock(), fixed)
	}
}

func TestIsUsageFileP32(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"usage.json", true},
		{"usage.jsonl", true},
		{"usage.ndjson", true},
		{"access.log", true},
		{"usage.json.gz", true},
		{"usage.jsonl.gz", true},
		{"usage.ndjson.gz", true},
		{"access.log.gz", true},
		{"notes.txt", false},
		{"config.yaml", false},
		{"archive.gz", false},
		{"usage.JSON", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isUsageFile(tc.name); got != tc.want {
			t.Errorf("isUsageFile(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestListFilesAndReadRecordsP32(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested.jsonl"), 0o755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}
	for name, content := range map[string]string{
		"b.jsonl":  `{"gen_ai.response.model":"claude-sonnet-4-20250514","gen_ai.provider.name":"anthropic","gen_ai.usage.input_tokens":10,"gen_ai.usage.output_tokens":5}` + "\n",
		"a.ndjson": `{"gen_ai.response.model":"gpt-4o-mini","gen_ai.provider.name":"openai","gen_ai.usage.input_tokens":20,"gen_ai.usage.output_tokens":8}` + "\n",
		"skip.txt": "ignored",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	p32WriteGzip(t, filepath.Join(dir, "c.log.gz"), []byte(`{"gen_ai.response.model":"claude-opus-4-20250514","gen_ai.provider.name":"anthropic","gen_ai.usage.input_tokens":30,"gen_ai.usage.output_tokens":12}`))

	s := New()
	s.path = dir
	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles dir: %v", err)
	}
	wantFiles := []string{
		filepath.Join(dir, "a.ndjson"),
		filepath.Join(dir, "b.jsonl"),
		filepath.Join(dir, "c.log.gz"),
	}
	if len(files) != len(wantFiles) {
		t.Fatalf("listFiles = %v, want %v", files, wantFiles)
	}
	for i := range wantFiles {
		if files[i] != wantFiles[i] {
			t.Errorf("files[%d] = %q, want %q", i, files[i], wantFiles[i])
		}
	}

	s.path = filepath.Join(dir, "does-not-exist")
	if _, err := s.listFiles(); err == nil {
		t.Fatal("listFiles on missing path should error")
	}

	if _, err := readRecords(filepath.Join(dir, "missing.jsonl")); err == nil {
		t.Fatal("readRecords on missing file should error")
	}

	badGz := filepath.Join(dir, "corrupt.jsonl.gz")
	if err := os.WriteFile(badGz, []byte("not-a-gzip-stream"), 0o600); err != nil {
		t.Fatalf("write corrupt gz: %v", err)
	}
	if _, err := readRecords(badGz); err == nil {
		t.Fatal("readRecords on corrupt .gz should error")
	}
}

func TestGatherOrderClockCancellationAndSinkErrorP32(t *testing.T) {
	dir := t.TempDir()
	// Record without timestamp should pick up the injected clock.
	line1 := `{"gen_ai.response.model":"claude-sonnet-4-20250514","gen_ai.provider.name":"anthropic","gen_ai.usage.input_tokens":100,"gen_ai.usage.output_tokens":40}` + "\n"
	line2 := `{"gen_ai.response.model":"gpt-4o-mini","gen_ai.provider.name":"openai","gen_ai.usage.input_tokens":200,"gen_ai.usage.output_tokens":50,"llm_cost_micro_usd":9900}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "01.jsonl"), []byte(line1), 0o600); err != nil {
		t.Fatalf("write 01.jsonl: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "02.jsonl"), []byte(line2), 0o600); err != nil {
		t.Fatalf("write 02.jsonl: %v", err)
	}

	fixed := time.Date(2026, 8, 15, 14, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p32Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.samples) != 2 {
		t.Fatalf("got %d samples, want 2", len(sink.samples))
	}
	if sink.samples[0].ModelRef != "claude-sonnet-4-20250514" || !sink.samples[0].OccurredAt.Equal(fixed) {
		t.Errorf("sample[0] = %+v, want claude-sonnet-4-20250514 at %v", sink.samples[0], fixed)
	}
	if sink.samples[1].Provenance != model.ProvenanceBilled || sink.samples[1].CostMicroUSD != 9900 {
		t.Errorf("sample[1] = %+v, want billed 9900", sink.samples[1])
	}

	// Sink error propagation.
	wantErr := errors.New("sink failed")
	errSink := &p32Sink{errAt: 1, err: wantErr}
	if err := s.Gather(context.Background(), errSink); !errors.Is(err, wantErr) {
		t.Fatalf("Gather with failing sink = %v, want %v", err, wantErr)
	}

	// Pre-canceled context stops before reading files.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &p32Sink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather with canceled ctx = %v, want context.Canceled", err)
	}
}
