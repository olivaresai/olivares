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

type sinkP60 struct {
	samples []model.CostSample
	err     error
}

func (s *sinkP60) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if cs, ok := o.(model.CostSample); ok {
		s.samples = append(s.samples, cs)
	}
	return nil
}

func int64PtrP60(v int64) *int64       { return &v }
func float64PtrP60(v float64) *float64 { return &v }

func TestRecordsFromBytesShapesP60(t *testing.T) {
	if recs := recordsFromBytes([]byte("  \n\t ")); len(recs) != 0 {
		t.Fatalf("empty input = %+v, want empty", recs)
	}

	arr := `[{"gen_ai.response.model":"m1","gen_ai.usage.input_tokens":10},{"response_model":"m2","llm_output_token":20}]`
	if recs := recordsFromBytes([]byte(arr)); len(recs) != 2 {
		t.Fatalf("JSON array count = %d, want 2", len(recs))
	}

	ndjson := "\nnot-json\n{\"gen_ai.request.model\":\"m3\",\"gen_ai.usage.total_tokens\":5}\n{bad}\n"
	if recs := recordsFromBytes([]byte(ndjson)); len(recs) != 1 || recs[0].modelRef() != "m3" {
		t.Fatalf("NDJSON parse = %+v, want 1 record m3", recs)
	}

	prettyObj := "{\n  \"gen_ai.request.model\": \"m4\",\n  \"gen_ai.usage.input_tokens\": 7\n}"
	if recs := recordsFromBytes([]byte(prettyObj)); len(recs) != 1 || recs[0].modelRef() != "m4" {
		t.Fatalf("multiline single object = %+v, want 1 record m4", recs)
	}
}

func TestUsageRecordResolutionPrecedenceP60(t *testing.T) {
	r := usageRecord{
		GenAIProviderName:        " Anthropic ",
		MetaBackendName:          "bedrock-east",
		GenAIResponseModel:       "resp-m",
		GenAIRequestModel:        "req-m",
		GenAIOriginalModel:       "orig-m",
		MetaResponseModel:        "meta-resp",
		MetaModelOverride:        "meta-over",
		GenAIInputTokens:         int64PtrP60(-5),
		MetaInputToken:           int64PtrP60(120),
		GenAIOutputTokens:        int64PtrP60(40),
		MetaOutputToken:          int64PtrP60(99),
		MetaTotalToken:           int64PtrP60(160),
		MetaCachedInputToken:     int64PtrP60(30),
		GenAICacheCreationTokens: int64PtrP60(15),
	}
	if got := r.providerRef(); got != "anthropic" {
		t.Errorf("providerRef = %q, want anthropic", got)
	}
	r.GenAIProviderName = "  "
	if got := r.providerRef(); got != "bedrock-east" {
		t.Errorf("providerRef fallback = %q, want bedrock-east", got)
	}

	if got := r.modelRef(); got != "resp-m" {
		t.Errorf("modelRef[0] = %q, want resp-m", got)
	}
	r.GenAIResponseModel = ""
	if got := r.modelRef(); got != "req-m" {
		t.Errorf("modelRef[1] = %q, want req-m", got)
	}
	r.GenAIRequestModel = ""
	if got := r.modelRef(); got != "orig-m" {
		t.Errorf("modelRef[2] = %q, want orig-m", got)
	}
	r.GenAIOriginalModel = ""
	if got := r.modelRef(); got != "meta-resp" {
		t.Errorf("modelRef[3] = %q, want meta-resp", got)
	}
	r.MetaResponseModel = ""
	if got := r.modelRef(); got != "meta-over" {
		t.Errorf("modelRef[4] = %q, want meta-over", got)
	}
	r.MetaModelOverride = ""
	if got := r.modelRef(); got != "" {
		t.Errorf("modelRef empty = %q, want empty", got)
	}

	if r.inputTokens() != 120 || r.outputTokens() != 40 || r.totalTokens() != 160 ||
		r.cacheReadTokens() != 30 || r.cacheCreationTokens() != 15 {
		t.Fatalf("token counts wrong: in=%d out=%d tot=%d cr=%d cc=%d",
			r.inputTokens(), r.outputTokens(), r.totalTokens(), r.cacheReadTokens(), r.cacheCreationTokens())
	}
	if got := firstNonNeg(nil, int64PtrP60(-1)); got != 0 {
		t.Errorf("firstNonNeg all invalid = %d, want 0", got)
	}
}

func TestUsageRecordCostAndTimestampsP60(t *testing.T) {
	if m, ok := (usageRecord{CostMicroUSD: int64PtrP60(500), CostUSD: float64PtrP60(1.0)}).cost(); !ok || m != 500 {
		t.Fatalf("CostMicroUSD precedence = (%d, %v), want (500, true)", m, ok)
	}
	if m, ok := (usageRecord{CostUSD: float64PtrP60(0.0123456)}).cost(); !ok || m != 12346 {
		t.Fatalf("CostUSD rounding = (%d, %v), want (12346, true)", m, ok)
	}
	if _, ok := (usageRecord{CostMicroUSD: int64PtrP60(-1), CostUSD: float64PtrP60(-0.5)}).cost(); ok {
		t.Fatal("negative costs must yield ok=false")
	}

	if !(usageRecord{MetaTotalToken: int64PtrP60(10)}).hasUsage() {
		t.Error("total-only record should report hasUsage=true")
	}
	if !(usageRecord{CostMicroUSD: int64PtrP60(0)}).hasUsage() {
		t.Error("zero authoritative cost should report hasUsage=true")
	}
	if (usageRecord{}).hasUsage() {
		t.Error("empty record should report hasUsage=false")
	}

	t1, ok := (usageRecord{StartTime: "2026-03-01T10:00:00.123456789Z", Timestamp: "1700000000"}).occurredAt()
	if !ok || t1.Nanosecond() != 123456789 {
		t.Fatalf("RFC3339Nano = (%v, %v)", t1, ok)
	}
	t2, ok := (usageRecord{Timestamp: "1700000000"}).occurredAt()
	if !ok || t2.Unix() != 1700000000 {
		t.Fatalf("unix seconds = (%v, %v)", t2, ok)
	}
	t3, ok := (usageRecord{Time: "1700000000500"}).occurredAt()
	if !ok || t3.UnixMilli() != 1700000000500 {
		t.Fatalf("unix millis = (%v, %v)", t3, ok)
	}
	if _, ok := (usageRecord{Time: "not-a-time"}).occurredAt(); ok {
		t.Fatal("invalid time must return ok=false")
	}
}

func TestBuildSampleProvenanceAndClockP60(t *testing.T) {
	fixed := time.Date(2026, 8, 15, 11, 22, 33, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }

	if _, ok := s.buildSample(usageRecord{GenAIInputTokens: int64PtrP60(10)}); ok {
		t.Fatal("missing model must be skipped")
	}
	if _, ok := s.buildSample(usageRecord{GenAIResponseModel: "claude-sonnet-4"}); ok {
		t.Fatal("missing usage must be skipped")
	}

	est, ok := s.buildSample(usageRecord{
		GenAIProviderName:        "Anthropic",
		GenAIResponseModel:       "claude-sonnet-4",
		GenAIInputTokens:         int64PtrP60(100),
		GenAIOutputTokens:        int64PtrP60(50),
		GenAICachedInputTokens:   int64PtrP60(25),
		GenAICacheCreationTokens: int64PtrP60(10),
	})
	if !ok || est.Provenance != model.ProvenanceEstimated || est.Gateway != GatewayEnvoyAI ||
		est.CacheReadTokens != 25 || est.CacheCreation5mTokens != 10 || !est.OccurredAt.Equal(fixed) {
		t.Fatalf("estimated sample wrong: (%+v, %v)", est, ok)
	}

	billed, ok := s.buildSample(usageRecord{
		MetaBackendName:   "vertex",
		MetaResponseModel: "claude-opus-4",
		MetaInputToken:    int64PtrP60(200),
		CostMicroUSD:      int64PtrP60(9500),
		StartTime:         "2026-08-15T12:00:00Z",
	})
	if !ok || billed.Provenance != model.ProvenanceBilled || billed.CostMicroUSD != 9500 || billed.ProviderRef != "vertex" {
		t.Fatalf("billed sample wrong: (%+v, %v)", billed, ok)
	}
}

func TestGatherDirectoryGzipAndErrorsP60(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) != 1 {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": " "}}); err == nil {
		t.Fatal("Open with blank path must error")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	for _, tc := range []struct {
		name string
		want bool
	}{
		{"a.json", true},
		{"a.jsonl.gz", true},
		{"a.ndjson", true},
		{"a.log.gz", true},
		{"a.txt", false},
		{"a.txt.gz", false},
	} {
		if got := isUsageFile(tc.name); got != tc.want {
			t.Errorf("isUsageFile(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "01.json"), []byte(`{"gen_ai.response.model":"m1","gen_ai.usage.input_tokens":11}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skip.txt"), []byte(`{"gen_ai.response.model":"m9","gen_ai.usage.input_tokens":99}`), 0o600); err != nil {
		t.Fatal(err)
	}

	gzPath := filepath.Join(dir, "02.jsonl.gz")
	f, err := os.Create(gzPath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	if _, err := gw.Write([]byte("{\"gen_ai.response.model\":\"m2\",\"gen_ai.usage.output_tokens\":22}\n")); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatal(err)
	}
	sink := &sinkP60{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.samples) != 2 || sink.samples[0].ModelRef != "m1" || sink.samples[1].ModelRef != "m2" {
		t.Fatalf("samples = %+v, want [m1 m2]", sink.samples)
	}

	// Sink error propagation.
	wantErr := errors.New("sink error")
	if err := s.Gather(context.Background(), &sinkP60{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("sink err = %v, want %v", err, wantErr)
	}

	// Canceled context.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &sinkP60{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled err = %v, want context.Canceled", err)
	}

	// Corrupt gzip file.
	badGz := filepath.Join(dir, "bad.jsonl.gz")
	if err := os.WriteFile(badGz, []byte("not-gzip-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": badGz}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Gather(context.Background(), &sinkP60{}); err == nil {
		t.Fatal("corrupt gzip must error")
	}
}
