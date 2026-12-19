// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudebatch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p37Sink struct {
	obs   []model.Observation
	errAt int
	err   error
	count int
}

func (s *p37Sink) Emit(_ context.Context, o model.Observation) error {
	s.count++
	if s.errAt > 0 && s.count == s.errAt {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestDescriptorOpenAndHelpersP37(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) < 7 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Malformed batch_policy fails Open.
	err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"batch_policy": "{not-json",
	}})
	if err == nil || !strings.Contains(err.Error(), "malformed batch_policy") {
		t.Fatalf("Open(bad policy) = %v", err)
	}

	// Offline mode (empty admin_key) emits single offline posture finding.
	srcOffline := New()
	fixed := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	srcOffline.now = func() time.Time { return fixed }
	if err := srcOffline.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"org_ref": "acme-org",
	}}); err != nil {
		t.Fatalf("Open offline: %v", err)
	}
	sink := &p37Sink{}
	if err := srcOffline.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather offline: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("offline obs count = %d, want 1", len(sink.obs))
	}
	f, ok := sink.obs[0].(model.FindingReport)
	if !ok || f.Kind != findingKindPosture || f.Severity != model.SeverityLow || f.SubjectRef != "acme-org" {
		t.Fatalf("unexpected offline finding: %+v", sink.obs[0])
	}

	// Helper coverage: formatBytes, formatDuration, parseTime, requestCounts.totalLines, toSet.
	byteCases := []struct {
		in   int64
		want string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{2048, "2.0 KiB"},
		{3 * (1 << 20), "3.0 MiB"},
		{2 * (1 << 30), "2.0 GiB"},
	}
	for _, tc := range byteCases {
		if got := formatBytes(tc.in); got != tc.want {
			t.Errorf("formatBytes(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}

	durCases := []struct {
		in   time.Duration
		want string
	}{
		{45 * time.Minute, "45m"},
		{3 * time.Hour, "3h"},
		{72 * time.Hour, "3d"},
	}
	for _, tc := range durCases {
		if got := formatDuration(tc.in); got != tc.want {
			t.Errorf("formatDuration(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if got := parseTime("", fixed); !got.Equal(fixed) {
		t.Errorf("parseTime(empty) = %v, want %v", got, fixed)
	}
	if got := parseTime("invalid", fixed); !got.Equal(fixed) {
		t.Errorf("parseTime(invalid) = %v, want %v", got, fixed)
	}
	if got := parseTime("2026-06-15T08:00:00+02:00", fixed); got.Hour() != 6 || got.Location() != time.UTC {
		t.Errorf("parseTime(offset) = %v", got)
	}

	rc := requestCounts{Processing: 1, Succeeded: 2, Errored: 3, Canceled: 4, Expired: 5}
	if got := rc.totalLines(); got != 15 {
		t.Errorf("totalLines() = %d, want 15", got)
	}
	set := toSet([]string{"a", "b"})
	if len(set) != 2 {
		t.Errorf("toSet len = %d, want 2", len(set))
	}
	if emptySet := toSet(nil); emptySet == nil || len(emptySet) != 0 {
		t.Errorf("toSet(nil) = %#v, want empty non-nil map", emptySet)
	}
}

func TestGatherPaginationPolicyRetentionAndErrorsP37(t *testing.T) {
	var batchPages, filePages int
	var gotVersion, gotKey string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotVersion = r.Header.Get("anthropic-version")
		gotKey = r.Header.Get("x-api-key")
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case batchesPath:
			batchPages++
			if r.URL.Query().Get("after_id") == "" {
				_, _ = io.WriteString(w, `{
					"data": [
						{"id": "", "processing_status": "ended"},
						{
							"id": "msgbatch_1",
							"processing_status": "ended",
							"request_counts": {"succeeded": 120, "errored": 5},
							"created_at": "2026-06-24T10:00:00Z",
							"ended_at": "2026-06-24T11:00:00Z"
						}
					],
					"has_more": true,
					"last_id": "msgbatch_1"
				}`)
				return
			}
			_, _ = io.WriteString(w, `{
				"data": [
					{
						"id": "msgbatch_2",
						"processing_status": "in_progress",
						"request_counts": {"processing": 10},
						"created_at": "2026-06-25T09:00:00Z"
					}
				],
				"has_more": false,
				"last_id": "msgbatch_2"
			}`)
		case filesPath:
			filePages++
			if r.URL.Query().Get("after_id") == "" {
				_, _ = io.WriteString(w, `{
					"data": [
						{"id": "", "filename": "ignored.jsonl"},
						{
							"id": "file_old",
							"filename": "prompts.jsonl",
							"size_bytes": 2048,
							"purpose": "batch",
							"created_at": "2026-05-01T00:00:00Z"
						}
					],
					"has_more": true,
					"last_id": "file_old"
				}`)
				return
			}
			secretFilename := "export_AKIA" + "IOSFODNN7EXAMPLE.jsonl"
			_, _ = io.WriteString(w, `{
				"data": [
					{
						"id": "file_secret",
						"filename": "`+secretFilename+`",
						"size_bytes": 512,
						"purpose": "batch",
						"created_at": "2026-06-25T11:00:00Z"
					}
				],
				"has_more": false,
				"last_id": "file_secret"
			}`)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	src := New()
	src.SetTestTransport(srv.Client())
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"admin_key":         "sk-" + "ant-" + "admin-p37",
		"base_url":          srv.URL,
		"anthropic_version": "2024-01-01",
		"org_ref":           "org-p37",
		"max_pages":         "5",
		"upload_ttl":        "240h",
		"batch_policy":      `{"allowed_models":["claude-opus-4-8"],"max_lines":100,"allowed_creators":["user_1"]}`,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p37Sink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if batchPages != 2 || filePages != 2 {
		t.Fatalf("pagination counts: batchPages=%d filePages=%d, want 2/2", batchPages, filePages)
	}
	if gotVersion != "2024-01-01" || gotKey != "sk-"+"ant-"+"admin-p37" {
		t.Fatalf("headers: version=%q key=%q", gotVersion, gotKey)
	}

	counts := map[string]int{}
	var sawSecretElev, sawPolicyEdge bool
	for _, o := range sink.obs {
		switch v := o.(type) {
		case model.FindingReport:
			counts[v.Kind]++
			if v.Kind == findingKindFileInventory && v.SubjectRef == "file_secret" && v.Severity == model.SeverityMedium {
				sawSecretElev = true
			}
		case model.EdgeObservation:
			if v.ResourceKind == "anthropic.batch_policy" && v.ResourceRef == "max_lines" && v.OriginRef == "msgbatch_1" {
				sawPolicyEdge = true
			}
		}
	}
	if counts[findingKindBatchInventory] != 2 || counts[findingKindPolicyViolation] != 1 ||
		counts[findingKindFileInventory] != 2 || counts[findingKindRetentionExpired] != 1 ||
		counts[findingKindPosture] != 1 {
		t.Fatalf("unexpected finding counts: %+v", counts)
	}
	if !sawSecretElev || !sawPolicyEdge {
		t.Fatalf("expected secret elevation (%v) and policy edge (%v)", sawSecretElev, sawPolicyEdge)
	}

	// Sink error propagation.
	failSink := &p37Sink{errAt: 1, err: errors.New("sink failed")}
	if err := src.Gather(context.Background(), failSink); err == nil || !strings.Contains(err.Error(), "sink failed") {
		t.Fatalf("expected sink error, got %v", err)
	}

	// Zero upload_ttl disables retention findings.
	srcNoTTL := New()
	srcNoTTL.uploadTTL = 0
	noTTLSink := &p37Sink{}
	if err := srcNoTTL.gatherRetention(context.Background(), noTTLSink, []fileEntry{{ID: "f1", CreatedAt: "2020-01-01T00:00:00Z"}}); err != nil {
		t.Fatalf("gatherRetention(0 TTL): %v", err)
	}
	if len(noTTLSink.obs) != 0 {
		t.Fatalf("expected 0 findings with 0 TTL, got %d", len(noTTLSink.obs))
	}

	// Canceled context aborts fetchBatches.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := src.Gather(cctx, &p37Sink{}); err == nil {
		t.Fatal("Gather(canceled) = nil, want error")
	}
}
