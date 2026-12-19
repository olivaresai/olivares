// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package aigateway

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

type stubSink struct {
	samples []model.CostSample
	err     error
}

func (s *stubSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if cs, ok := obs.(model.CostSample); ok {
		s.samples = append(s.samples, cs)
	}
	return nil
}

func int64Ptr(v int64) *int64       { return &v }
func float64Ptr(v float64) *float64 { return &v }

func TestRecordsFromBytesCoverage(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantCount int
	}{
		{name: "empty", data: "   \n  ", wantCount: 0},
		{
			name:      "json array",
			data:      `[{"gen_ai.response.model":"m1","gen_ai.usage.input_tokens":10},{"gen_ai.response.model":"m2","gen_ai.usage.output_tokens":5}]`,
			wantCount: 2,
		},
		{
			name:      "ndjson skips blank comments and malformed lines",
			data:      "\nnot-json\n{\"gen_ai.response.model\":\"m1\",\"gen_ai.usage.input_tokens\":10}\n{broken\n{\"response_model\":\"m2\",\"llm_output_token\":3}\n",
			wantCount: 2,
		},
		{
			name:      "pretty printed single object fallback",
			data:      "{\n  \"gen_ai.response.model\": \"m1\",\n  \"gen_ai.usage.input_tokens\": 42\n}",
			wantCount: 1,
		},
		{name: "malformed array", data: "[{broken", wantCount: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := recordsFromBytes([]byte(tc.data))
			if len(got) != tc.wantCount {
				t.Fatalf("len(recordsFromBytes) = %d, want %d", len(got), tc.wantCount)
			}
		})
	}
}

func TestUsageRecordResolversCoverage(t *testing.T) {
	providerTests := []struct {
		name string
		rec  usageRecord
		want string
	}{
		{name: "genai lowercased wins", rec: usageRecord{GenAIProviderName: "  Anthropic ", MetaBackendName: "fallback"}, want: "anthropic"},
		{name: "fallback to backend name", rec: usageRecord{MetaBackendName: "  bedrock-us  "}, want: "bedrock-us"},
		{name: "empty", rec: usageRecord{}, want: ""},
	}
	for _, tc := range providerTests {
		t.Run("provider/"+tc.name, func(t *testing.T) {
			if got := tc.rec.providerRef(); got != tc.want {
				t.Errorf("providerRef = %q, want %q", got, tc.want)
			}
		})
	}

	modelTests := []struct {
		name string
		rec  usageRecord
		want string
	}{
		{name: "response model first", rec: usageRecord{GenAIResponseModel: "r", GenAIRequestModel: "q", MetaResponseModel: "mr"}, want: "r"},
		{name: "request model second", rec: usageRecord{GenAIRequestModel: "q", GenAIOriginalModel: "o"}, want: "q"},
		{name: "original model third", rec: usageRecord{GenAIOriginalModel: "o", MetaResponseModel: "mr"}, want: "o"},
		{name: "meta response fourth", rec: usageRecord{MetaResponseModel: "mr", MetaModelOverride: "mo"}, want: "mr"},
		{name: "meta override fifth", rec: usageRecord{MetaModelOverride: "  mo  "}, want: "mo"},
		{name: "empty", rec: usageRecord{}, want: ""},
	}
	for _, tc := range modelTests {
		t.Run("model/"+tc.name, func(t *testing.T) {
			if got := tc.rec.modelRef(); got != tc.want {
				t.Errorf("modelRef = %q, want %q", got, tc.want)
			}
		})
	}

	// Token resolution skips negative values and falls back to metadata keys.
	rec := usageRecord{
		GenAIInputTokens:         int64Ptr(-5),
		MetaInputToken:           int64Ptr(120),
		GenAIOutputTokens:        nil,
		MetaOutputToken:          int64Ptr(30),
		GenAITotalTokens:         int64Ptr(150),
		MetaCachedInputToken:     int64Ptr(40),
		GenAICacheCreationTokens: int64Ptr(-1),
		MetaCacheCreationToken:   int64Ptr(15),
	}
	if rec.inputTokens() != 120 || rec.outputTokens() != 30 || rec.totalTokens() != 150 {
		t.Errorf("tokens = (%d,%d,%d), want (120,30,150)", rec.inputTokens(), rec.outputTokens(), rec.totalTokens())
	}
	if rec.cacheReadTokens() != 40 || rec.cacheCreationTokens() != 15 {
		t.Errorf("cache tokens = (%d,%d), want (40,15)", rec.cacheReadTokens(), rec.cacheCreationTokens())
	}
	if got := firstNonNeg(nil, int64Ptr(-2)); got != 0 {
		t.Errorf("firstNonNeg all invalid = %d, want 0", got)
	}
}

func TestUsageRecordCostAndHasUsageCoverage(t *testing.T) {
	tests := []struct {
		name      string
		rec       usageRecord
		wantMicro int64
		wantOK    bool
		wantUsage bool
	}{
		{
			name:      "direct micro usd wins over decimal usd",
			rec:       usageRecord{CostMicroUSD: int64Ptr(500), CostUSD: float64Ptr(1.5)},
			wantMicro: 500,
			wantOK:    true,
			wantUsage: true,
		},
		{
			name:      "zero micro usd is authoritative",
			rec:       usageRecord{CostMicroUSD: int64Ptr(0)},
			wantMicro: 0,
			wantOK:    true,
			wantUsage: true,
		},
		{
			name:      "negative micro usd falls back to decimal usd with rounding",
			rec:       usageRecord{CostMicroUSD: int64Ptr(-1), CostUSD: float64Ptr(0.0012346)},
			wantMicro: 1235,
			wantOK:    true,
			wantUsage: true,
		},
		{
			name:      "negative decimal usd rejected",
			rec:       usageRecord{CostUSD: float64Ptr(-0.5)},
			wantMicro: 0,
			wantOK:    false,
			wantUsage: false,
		},
		{
			name:      "total tokens alone counts as usage",
			rec:       usageRecord{GenAITotalTokens: int64Ptr(77)},
			wantMicro: 0,
			wantOK:    false,
			wantUsage: true,
		},
		{
			name:      "empty record has no usage",
			rec:       usageRecord{},
			wantMicro: 0,
			wantOK:    false,
			wantUsage: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			micro, ok := tc.rec.cost()
			if micro != tc.wantMicro || ok != tc.wantOK {
				t.Errorf("cost() = (%d, %v), want (%d, %v)", micro, ok, tc.wantMicro, tc.wantOK)
			}
			if got := tc.rec.hasUsage(); got != tc.wantUsage {
				t.Errorf("hasUsage() = %v, want %v", got, tc.wantUsage)
			}
		})
	}
}

func TestParseTimeAndOccurredAtCoverage(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantOK   bool
		wantUnix int64
	}{
		{name: "rfc3339", input: "2026-06-01T10:00:00Z", wantOK: true, wantUnix: 1780308000},
		{name: "rfc3339nano", input: "2026-06-01T10:00:00.123456Z", wantOK: true, wantUnix: 1780308000},
		{name: "unix seconds", input: "1780308000", wantOK: true, wantUnix: 1780308000},
		{name: "unix millis", input: "1780308000000", wantOK: true, wantUnix: 1780308000},
		{name: "empty", input: "   ", wantOK: false},
		{name: "unparseable", input: "not-a-time", wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseTime(tc.input)
			if ok != tc.wantOK {
				t.Fatalf("parseTime(%q) ok = %v, want %v", tc.input, ok, tc.wantOK)
			}
			if tc.wantOK && got.Unix() != tc.wantUnix {
				t.Errorf("parseTime(%q).Unix() = %d, want %d", tc.input, got.Unix(), tc.wantUnix)
			}
		})
	}

	// occurredAt precedence: StartTime > Timestamp > Time.
	rec := usageRecord{StartTime: "bad", Timestamp: "1780308000", Time: "1780309000"}
	got, ok := rec.occurredAt()
	if !ok || got.Unix() != 1780308000 {
		t.Fatalf("occurredAt = (%v, %v), want unix 1780308000", got, ok)
	}
	if _, ok := (usageRecord{}).occurredAt(); ok {
		t.Fatal("empty record occurredAt = true, want false")
	}
}

func TestBuildSampleFileHelpersAndGatherErrorsCoverage(t *testing.T) {
	now := time.Date(2026, 6, 2, 8, 30, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return now }

	if d := s.Descriptor(); d.Name != Name || d.Type != sdk.TypeSource {
		t.Errorf("unexpected descriptor: %+v", d)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close = %v, want nil", err)
	}

	// Missing model or usage returns false.
	if _, ok := s.buildSample(usageRecord{GenAIInputTokens: int64Ptr(10)}); ok {
		t.Error("buildSample without model = true, want false")
	}
	if _, ok := s.buildSample(usageRecord{GenAIResponseModel: "m1"}); ok {
		t.Error("buildSample without usage = true, want false")
	}

	// Missing timestamp falls back to injected clock; decimal cost sets Billed.
	sample, ok := s.buildSample(usageRecord{
		GenAIProviderName:  "Anthropic",
		GenAIResponseModel: "claude-opus-4",
		CostUSD:            float64Ptr(0.05),
	})
	if !ok {
		t.Fatal("buildSample with cost = false, want true")
	}
	if !sample.OccurredAt.Equal(now) || sample.Provenance != model.ProvenanceBilled || sample.CostMicroUSD != 50000 {
		t.Errorf("unexpected sample: %+v", sample)
	}

	// isUsageFile checks supported suffixes and .gz variants.
	fileTests := []struct {
		name string
		want bool
	}{
		{"a.json", true},
		{"a.jsonl", true},
		{"a.ndjson", true},
		{"a.log", true},
		{"a.jsonl.gz", true},
		{"a.log.gz", true},
		{"a.yaml", false},
		{"a.txt.gz", false},
	}
	for _, tc := range fileTests {
		if got := isUsageFile(tc.name); got != tc.want {
			t.Errorf("isUsageFile(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skip.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "usage.ndjson"), []byte(`{"gen_ai.response.model":"m1","gen_ai.usage.input_tokens":5}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatal(err)
	}
	wantErr := errors.New("sink error")
	if err := s.Gather(context.Background(), &stubSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &stubSink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}

	// Corrupt .gz file returns error.
	badGz := filepath.Join(dir, "bad.jsonl.gz")
	if err := os.WriteFile(badGz, []byte("not-gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRecords(badGz); err == nil {
		t.Fatal("readRecords on corrupt gz = nil, want error")
	}

	// Missing path returns error.
	missing := New()
	_ = missing.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(dir, "nope.jsonl")}})
	if err := missing.Gather(context.Background(), &stubSink{}); err == nil {
		t.Fatal("Gather on missing path = nil, want error")
	}
}
