// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudebatch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p63BatchDoer func(*http.Request) (*http.Response, error)

func (f p63BatchDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

type p63BatchSink struct {
	obs []model.Observation
	err error
}

func (s *p63BatchSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, obs)
	return nil
}

func p63BatchResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestClaudeBatchDescriptorOpenAndFormattersP63(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 7 {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}

	// Malformed batch_policy fails Open
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"batch_policy": "{not-json",
	}}); err == nil || !strings.Contains(err.Error(), "malformed batch_policy") {
		t.Fatalf("Open malformed policy = %v", err)
	}

	// Valid config
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url":          "https://anthropic.example.test",
		"anthropic_version": "2024-01-01",
		"org_ref":           "acme-org",
		"max_pages":         "5",
		"upload_ttl":        "48h",
		"batch_policy":      `{"allowed_models":["claude-sonnet-4"],"max_lines":100,"allowed_creators":["u1"]}`,
	}}); err != nil {
		t.Fatalf("Open valid: %v", err)
	}
	if src.baseURL != "https://anthropic.example.test" || src.version != "2024-01-01" || src.orgRef != "acme-org" || src.maxPages != 5 || src.uploadTTL != 48*time.Hour {
		t.Fatalf("unexpected parsed config: %+v", src)
	}
	if src.policy == nil || src.policy.MaxLines != 100 {
		t.Fatalf("unexpected policy: %+v", src.policy)
	}

	// Formatting helpers
	if got := formatBytes(512); got != "512 B" {
		t.Fatalf("formatBytes(512) = %q", got)
	}
	if got := formatBytes(2 << 10); got != "2.0 KiB" {
		t.Fatalf("formatBytes(2KiB) = %q", got)
	}
	if got := formatBytes(3 << 20); got != "3.0 MiB" {
		t.Fatalf("formatBytes(3MiB) = %q", got)
	}
	if got := formatBytes(4 << 30); got != "4.0 GiB" {
		t.Fatalf("formatBytes(4GiB) = %q", got)
	}
	if got := formatDuration(45 * time.Minute); got != "45m" {
		t.Fatalf("formatDuration(45m) = %q", got)
	}
	if got := formatDuration(5 * time.Hour); got != "5h" {
		t.Fatalf("formatDuration(5h) = %q", got)
	}
	if got := formatDuration(72 * time.Hour); got != "3d" {
		t.Fatalf("formatDuration(72h) = %q", got)
	}
	fallback := time.Date(2026, 6, 25, 0, 0, 0, 0, time.UTC)
	if got := parseTime("bad", fallback); !got.Equal(fallback) {
		t.Fatalf("parseTime(bad) = %v, want %v", got, fallback)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestClaudeBatchOfflineGatherP63(t *testing.T) {
	src := New()
	src.now = func() time.Time { return time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC) }
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"org_ref": "org-offline",
	}}); err != nil {
		t.Fatalf("Open offline: %v", err)
	}
	sink := &p63BatchSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather offline: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("len(obs) = %d, want 1", len(sink.obs))
	}
	f, ok := sink.obs[0].(model.FindingReport)
	if !ok || f.Kind != findingKindPosture || f.Severity != model.SeverityLow || f.SubjectRef != "org-offline" {
		t.Fatalf("unexpected offline finding: %+v", sink.obs[0])
	}
}

func TestClaudeBatchPolicyEnforcementAndEdgeEmissionP63(t *testing.T) {
	src := New()
	src.now = func() time.Time { return time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC) }
	src.policy = &batchPolicy{MaxLines: 10, AllowedModels: []string{"m1"}, AllowedCreators: []string{"u1"}}

	batches := []batchEntry{
		{ID: ""}, // skipped
		{
			ID:            "msgbatch_ok",
			RequestCounts: requestCounts{Succeeded: 6, Errored: 4}, // total 10 == limit, no violation
			CreatedAt:     "2026-06-25T10:00:00Z",
		},
		{
			ID:            "msgbatch_over",
			RequestCounts: requestCounts{Processing: 2, Succeeded: 5, Errored: 3, Canceled: 1, Expired: 1}, // total 12 > 10
			CreatedAt:     "2026-06-25T11:00:00Z",
		},
	}

	sink := &p63BatchSink{}
	if err := src.gatherBatchPolicy(context.Background(), sink, batches); err != nil {
		t.Fatalf("gatherBatchPolicy: %v", err)
	}
	// One violation emits 1 FindingReport + 1 EdgeObservation
	if len(sink.obs) != 2 {
		t.Fatalf("len(obs) = %d, want 2", len(sink.obs))
	}
	f, ok := sink.obs[0].(model.FindingReport)
	if !ok || f.Kind != findingKindPolicyViolation || f.SubjectRef != "msgbatch_over" || f.Severity != model.SeverityMedium {
		t.Fatalf("unexpected violation finding: %+v", sink.obs[0])
	}
	e, ok := sink.obs[1].(model.EdgeObservation)
	if !ok || e.OriginRef != "msgbatch_over" || e.ResourceRef != "max_lines" || e.Source != model.SignalPolicy {
		t.Fatalf("unexpected violation edge: %+v", sink.obs[1])
	}
}

func TestClaudeBatchRetentionAndSecretFilenameScanP63(t *testing.T) {
	now := time.Date(2026, 6, 25, 12, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return now }
	src.uploadTTL = 24 * time.Hour

	files := []fileEntry{
		{ID: ""}, // skipped
		{
			ID:        "file_fresh",
			Filename:  "clean-prompts.jsonl",
			Purpose:   "batch",
			SizeBytes: 2048,
			CreatedAt: "2026-06-25T06:00:00Z", // 6h old (within 24h TTL)
		},
		{
			ID:        "file_stale_secret",
			Filename:  "export-AKIA" + "IOSFODNN7EXAMPLE.jsonl",
			Purpose:   "batch",
			SizeBytes: 4096,
			CreatedAt: "2026-06-20T12:00:00Z", // 5d old (expired)
		},
	}

	invSink := &p63BatchSink{}
	if err := src.gatherFileInventory(context.Background(), invSink, files); err != nil {
		t.Fatalf("gatherFileInventory: %v", err)
	}
	if len(invSink.obs) != 2 {
		t.Fatalf("len(invSink.obs) = %d, want 2", len(invSink.obs))
	}
	f0 := invSink.obs[0].(model.FindingReport)
	f1 := invSink.obs[1].(model.FindingReport)
	if f0.Severity != model.SeverityInfo || f1.Severity != model.SeverityMedium || strings.Contains(f1.Title, "AKIA"+"IOSFODNN7EXAMPLE") {
		t.Fatalf("unexpected file inventory severities/redaction: f0=%+v f1=%+v", f0, f1)
	}

	retSink := &p63BatchSink{}
	if err := src.gatherRetention(context.Background(), retSink, files); err != nil {
		t.Fatalf("gatherRetention: %v", err)
	}
	if len(retSink.obs) != 1 {
		t.Fatalf("len(retSink.obs) = %d, want 1", len(retSink.obs))
	}
	rf := retSink.obs[0].(model.FindingReport)
	if rf.Kind != findingKindRetentionExpired || rf.SubjectRef != "file_stale_secret" {
		t.Fatalf("unexpected retention finding: %+v", rf)
	}

	// Non-positive uploadTTL disables retention checks
	src.uploadTTL = 0
	retSink2 := &p63BatchSink{}
	if err := src.gatherRetention(context.Background(), retSink2, files); err != nil || len(retSink2.obs) != 0 {
		t.Fatalf("disabled TTL gatherRetention = (%v, %d obs)", err, len(retSink2.obs))
	}
}

func TestClaudeBatchFullGatherPaginationAndErrorsP63(t *testing.T) {
	src := New()
	batchCalls := 0
	fileCalls := 0
	src.SetTestTransport(p63BatchDoer(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case batchesPath:
			batchCalls++
			if batchCalls == 1 {
				return p63BatchResp(http.StatusOK, `{"data":[{"id":"b1","processing_status":"ended","request_counts":{"succeeded":5},"created_at":"2026-06-25T01:00:00Z"}],"has_more":true,"last_id":"b1"}`), nil
			}
			return p63BatchResp(http.StatusOK, `{"data":[{"id":"b2","processing_status":"in_progress","request_counts":{"processing":50},"created_at":"2026-06-25T02:00:00Z"}],"has_more":false,"last_id":"b2"}`), nil
		case filesPath:
			fileCalls++
			return p63BatchResp(http.StatusOK, `{"data":[{"id":"f1","filename":"data.jsonl","purpose":"batch","size_bytes":100,"created_at":"2026-05-01T00:00:00Z"}],"has_more":false,"last_id":"f1"}`), nil
		default:
			return p63BatchResp(http.StatusNotFound, `{}`), nil
		}
	}))

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"admin_key":    "sk-" + "ant-" + "admin-test",
		"batch_policy": `{"max_lines":20}`,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p63BatchSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if batchCalls != 2 || fileCalls != 1 {
		t.Fatalf("batchCalls=%d fileCalls=%d, want 2 and 1", batchCalls, fileCalls)
	}
	// Expect: 2 batch_inventory + 1 policy_violation finding + 1 policy edge + 1 file_inventory + 1 retention_expired + 1 posture = 7
	if len(sink.obs) != 7 {
		t.Fatalf("len(obs) = %d, want 7", len(sink.obs))
	}

	// Sink error propagates cleanly
	wantErr := errors.New("sink failed")
	if err := src.Gather(context.Background(), &p63BatchSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink error = %v, want %v", err, wantErr)
	}
}
