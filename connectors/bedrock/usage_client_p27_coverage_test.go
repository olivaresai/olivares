// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package bedrock

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type p27BedrockSink struct {
	obs []model.Observation
}

func (s *p27BedrockSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func TestUsageParsingAndSampleHelpers_P27Coverage(t *testing.T) {
	// parseInvocationLogs: JSON array, NDJSON with blank/bad lines, single object, invalid.
	arrData := []byte(`[{"modelId":"anthropic.claude-3-5-sonnet-20241022-v2:0","input":{"inputTokenCount":100},"output":{"outputTokenCount":20}}]`)
	if recs := parseInvocationLogs(arrData); len(recs) != 1 || recs[0].Input.InputTokenCount != 100 {
		t.Fatalf("parseInvocationLogs(array) = %+v", recs)
	}

	ndjson := []byte("\n  \n{\"modelId\":\"us.anthropic.claude-3-5-haiku-20241022-v1:0\",\"input\":{\"inputTokenCount\":50}}\n{bad json}\n{\"modelId\":\"\"}\n")
	if recs := parseInvocationLogs(ndjson); len(recs) != 1 || recs[0].Input.InputTokenCount != 50 {
		t.Fatalf("parseInvocationLogs(ndjson) = %+v", recs)
	}

	single := []byte("{\n  \"modelId\": \"amazon.nova-pro-v1:0\",\n  \"output\": {\"outputTokenCount\": 40}\n}")
	if recs := parseInvocationLogs(single); len(recs) != 1 || recs[0].Output.OutputTokenCount != 40 {
		t.Fatalf("parseInvocationLogs(single) = %+v", recs)
	}

	if recs := parseInvocationLogs([]byte("not json")); len(recs) != 0 {
		t.Fatalf("parseInvocationLogs(invalid) = %+v, want nil/empty", recs)
	}

	// parseLogTime: valid RFC3339, RFC3339Nano, blank, invalid.
	if ts, ok := parseLogTime("2026-07-01T10:00:00Z"); !ok || ts.Year() != 2026 {
		t.Errorf("parseLogTime(RFC3339) = %v, %v", ts, ok)
	}
	if ts, ok := parseLogTime(" 2026-07-01T10:00:00.123456Z "); !ok || ts.Nanosecond() != 123456000 {
		t.Errorf("parseLogTime(RFC3339Nano) = %v, %v", ts, ok)
	}
	if _, ok := parseLogTime("   "); ok {
		t.Error("parseLogTime(blank) = true")
	}
	if _, ok := parseLogTime("not-a-timestamp"); ok {
		t.Error("parseLogTime(invalid) = true")
	}

	// usageSample: unusable, zero tokens, fallback time, valid timestamp + actor ARN.
	fallback := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	if _, ok := usageSample(invocationLog{}, fallback); ok {
		t.Error("usageSample(empty) = ok, want false")
	}
	if _, ok := usageSample(invocationLog{ModelID: "amazon.nova-pro-v1:0"}, fallback); ok {
		t.Error("usageSample(zero tokens) = ok, want false")
	}

	var rec invocationLog
	rec.ModelID = "us.anthropic.claude-3-5-sonnet-20241022-v2:0"
	rec.Timestamp = "2026-07-01T11:30:00Z"
	rec.Identity.ARN = "arn:aws:sts::123456789012:assumed-role/dev/alice"
	rec.Input.InputTokenCount = 200
	rec.Output.OutputTokenCount = 80
	cs, ok := usageSample(rec, fallback)
	if !ok {
		t.Fatal("usageSample(valid) = false")
	}
	if cs.ProviderRef != ProviderBedrock || cs.CostMicroUSD != 0 || cs.InputTokens != 200 || cs.OutputTokens != 80 || cs.Provenance != model.ProvenanceEstimated {
		t.Fatalf("usageSample(valid) = %+v", cs)
	}
	if cs.OccurredAt.Hour() != 11 || cs.Actor == "" {
		t.Fatalf("usageSample timestamp/actor = %v / %q", cs.OccurredAt, cs.Actor)
	}

	rec.Timestamp = "bad-ts"
	csFallback, ok := usageSample(rec, fallback)
	if !ok || !csFallback.OccurredAt.Equal(fallback) {
		t.Fatalf("usageSample fallback time = %v, want %v", csFallback.OccurredAt, fallback)
	}
}

func TestGatherUsageFilesAndListLogFiles_P27Coverage(t *testing.T) {
	dir := t.TempDir()
	// Plain .json file
	plainPath := filepath.Join(dir, "01.json")
	if err := os.WriteFile(plainPath, []byte(`{"modelId":"amazon.nova-pro-v1:0","input":{"inputTokenCount":120}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Gzipped .json.gz file
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write([]byte(`[{"modelId":"anthropic.claude-3-5-haiku-20241022-v1:0","output":{"outputTokenCount":75}}]`))
	_ = gzw.Close()
	gzPath := filepath.Join(dir, "02.json.gz")
	if err := os.WriteFile(gzPath, gzBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	// Non-matching file and subdirectory should be skipped
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("ignored"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}

	files, err := listLogFiles(dir)
	if err != nil || len(files) != 2 || files[0] != plainPath || files[1] != gzPath {
		t.Fatalf("listLogFiles(dir) = %v, %v", files, err)
	}
	singleFiles, err := listLogFiles(plainPath)
	if err != nil || len(singleFiles) != 1 || singleFiles[0] != plainPath {
		t.Fatalf("listLogFiles(file) = %v, %v", singleFiles, err)
	}
	if _, err := listLogFiles(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("listLogFiles(missing) expected error")
	}

	s := &Source{cfg: config{usageLogPath: dir}}
	var sink p27BedrockSink
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	if err := s.gatherUsageFiles(context.Background(), &sink, at); err != nil {
		t.Fatalf("gatherUsageFiles: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("emitted %d observations, want 2", len(sink.obs))
	}

	// Bad gzip file returns error.
	badGz := filepath.Join(dir, "03.json.gz")
	if err := os.WriteFile(badGz, []byte("not-gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.gatherUsageFile(context.Background(), &sink, badGz, at); err == nil {
		t.Fatal("gatherUsageFile(bad gzip) expected error")
	}
}

func TestGatherUsageCloudWatchAndClient_P27Coverage(t *testing.T) {
	if got := reqPathForError("/guardrails?nextToken=secret-cursor"); got != "/guardrails" {
		t.Fatalf("reqPathForError = %q", got)
	}
	if got := reqPathForError("/guardrails"); got != "/guardrails" {
		t.Fatalf("reqPathForError(no query) = %q", got)
	}

	// CloudWatch multi-page pagination + max_events partial-coverage finding.
	var pageCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.Header.Get("X-Amz-Target") == cwLogsTarget:
			n := pageCount.Add(1)
			if n == 1 {
				_ = json.NewEncoder(w).Encode(filterLogEventsResponse{
					Events: []filteredLogEvent{{
						Timestamp: time.Date(2026, 7, 1, 11, 0, 0, 0, time.UTC).UnixMilli(),
						Message:   `{"modelId":"amazon.nova-pro-v1:0","input":{"inputTokenCount":10}}`,
					}},
					NextToken: "tok-2",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(filterLogEventsResponse{
				Events: []filteredLogEvent{{
					Timestamp: time.Date(2026, 7, 1, 11, 5, 0, 0, time.UTC).UnixMilli(),
					Message:   `{"modelId":"amazon.nova-pro-v1:0","output":{"outputTokenCount":20}}`,
				}},
				NextToken: "tok-3",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/ok":
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
		case r.Method == http.MethodGet && r.URL.Path == "/bad-json":
			_, _ = w.Write([]byte("{invalid"))
		case r.Method == http.MethodGet && r.URL.Path == "/err":
			http.Error(w, "denied", http.StatusForbidden)
		default:
			http.Error(w, "unexpected", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	s := &Source{
		cfg: config{
			creds:           awsCreds{akid: "AKIAEXAMPLE", secret: "secret"},
			region:          "us-east-1",
			usageLogGroup:   "/aws/bedrock/invocations",
			cwLogsEndpoint:  srv.URL,
			bedrockEndpoint: srv.URL,
			usageLookback:   time.Hour,
			maxEvents:       2, // stops after 2 events while tok-3 is pending
		},
		client: srv.Client(),
	}
	var sink p27BedrockSink
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	if err := s.gatherUsageCloudWatch(context.Background(), &sink, at); err != nil {
		t.Fatalf("gatherUsageCloudWatch: %v", err)
	}
	// Expect 2 CostSamples + 1 partial-coverage FindingReport.
	var costs, findings int
	for _, o := range sink.obs {
		switch o.(type) {
		case model.CostSample:
			costs++
		case model.FindingReport:
			findings++
		}
	}
	if costs != 2 || findings != 1 {
		t.Fatalf("got costs=%d findings=%d, want 2 and 1", costs, findings)
	}

	// cloudWatchPartial with empty token is a no-op.
	if err := s.cloudWatchPartial(context.Background(), &sink, "", 2, "none", at); err != nil {
		t.Fatalf("cloudWatchPartial empty token: %v", err)
	}
	if len(sink.obs) != 3 {
		t.Fatalf("empty-token cloudWatchPartial should not emit; obs=%d", len(sink.obs))
	}

	// bedrockGet success, non-200 status (scrubs query string), and decode error.
	var out map[string]string
	if err := s.bedrockGet(context.Background(), "/ok", &out); err != nil || out["status"] != "ok" {
		t.Fatalf("bedrockGet(/ok) = %v, %v", out, err)
	}
	if err := s.bedrockGet(context.Background(), "/err?nextToken=secret", &out); err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "403") {
		t.Fatalf("bedrockGet(/err) = %v", err)
	}
	if err := s.bedrockGet(context.Background(), "/bad-json?nextToken=secret", &out); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("bedrockGet(/bad-json) = %v", err)
	}
	// awsJSONPost non-200 error path.
	if err := s.awsJSONPost(context.Background(), srv.URL, "Other.Target", cwLogsSigningService, "us-east-1", map[string]string{}, &out); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("awsJSONPost(400) = %v", err)
	}
}
