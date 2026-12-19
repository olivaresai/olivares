// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cohere

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p38Sink struct {
	obs []model.Observation
	err error
}

func (s *p38Sink) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func p38Clock() time.Time {
	return time.Date(2026, 7, 15, 10, 30, 0, 0, time.UTC)
}

func TestCohereOpenConfigAndCloseP38(t *testing.T) {
	cases := []struct {
		name         string
		settings     map[string]string
		wantBaseURL  string
		wantMaxPages int
		wantCred     string
	}{
		{
			name:         "defaults when empty",
			settings:     map[string]string{},
			wantBaseURL:  defaultBaseURL,
			wantMaxPages: defaultMaxPages,
			wantCred:     "",
		},
		{
			name: "trims trailing slashes on base_url",
			settings: map[string]string{
				"base_url":  "https://proxy.example.test///",
				"max_pages": "7",
				"api_key":   "test-cohere-cred",
			},
			wantBaseURL:  "https://proxy.example.test",
			wantMaxPages: 7,
			wantCred:     "test-cohere-cred",
		},
		{
			name: "zero and negative max_pages revert to default",
			settings: map[string]string{
				"max_pages": "0",
			},
			wantBaseURL:  defaultBaseURL,
			wantMaxPages: defaultMaxPages,
		},
		{
			name: "negative max_pages reverts to default",
			settings: map[string]string{
				"max_pages": "-5",
			},
			wantBaseURL:  defaultBaseURL,
			wantMaxPages: defaultMaxPages,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			if err := s.Open(context.Background(), sdk.Config{Settings: tc.settings}); err != nil {
				t.Fatalf("Open returned error: %v", err)
			}
			if s.baseURL != tc.wantBaseURL {
				t.Errorf("baseURL = %q, want %q", s.baseURL, tc.wantBaseURL)
			}
			if s.maxPages != tc.wantMaxPages {
				t.Errorf("maxPages = %d, want %d", s.maxPages, tc.wantMaxPages)
			}
			if s.credential != tc.wantCred {
				t.Errorf("credential = %q, want %q", s.credential, tc.wantCred)
			}
			if s.client == nil {
				t.Error("expected non-nil client after Open")
			}
			if err := s.Close(context.Background()); err != nil {
				t.Errorf("Close returned error: %v", err)
			}
		})
	}
}

func TestCohereGatherOfflineAndErrorPropagationP38(t *testing.T) {
	t.Run("offline emits nothing", func(t *testing.T) {
		s := New()
		s.now = p38Clock
		if err := s.Open(context.Background(), sdk.Config{}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &p38Sink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		if len(sink.obs) != 0 {
			t.Fatalf("got %d observations, want 0", len(sink.obs))
		}
	})

	t.Run("online emits coverage caveat with clock timestamp", func(t *testing.T) {
		s := New()
		s.now = p38Clock
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "test-cred"}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &p38Sink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		if len(sink.obs) != 1 {
			t.Fatalf("got %d observations, want 1", len(sink.obs))
		}
		f, ok := sink.obs[0].(model.FindingReport)
		if !ok {
			t.Fatalf("expected FindingReport, got %T", sink.obs[0])
		}
		if f.Kind != "posture" || f.SubjectKind != subjectCoverage || f.SubjectRef != "cohere" {
			t.Errorf("unexpected finding header: %+v", f)
		}
		if !f.OccurredAt.Equal(p38Clock()) {
			t.Errorf("OccurredAt = %v, want %v", f.OccurredAt, p38Clock())
		}
		if f.DetailHash == "" {
			t.Error("expected non-empty DetailHash")
		}
	})

	t.Run("sink error propagates", func(t *testing.T) {
		wantErr := errors.New("sink failure")
		s := New()
		s.now = p38Clock
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "test-cred"}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &p38Sink{err: wantErr}
		if err := s.Gather(context.Background(), sink); !errors.Is(err, wantErr) {
			t.Fatalf("Gather error = %v, want %v", err, wantErr)
		}
	})
}

func TestCohereSnapshotLiveHTTPServerP38(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != defaultModelsPath {
			t.Errorf("path = %s, want %s", r.URL.Path, defaultModelsPath)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-live-token" {
			t.Errorf("Authorization = %q, want Bearer test-live-token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		token := r.URL.Query().Get("page_token")
		switch token {
		case "":
			_ = json.NewEncoder(w).Encode(modelsResponse{
				Models: []modelEntry{
					{Name: "", Endpoints: []string{"chat"}}, // empty name skipped
					{Name: "command-r-plus-08-2024", Endpoints: []string{"chat"}, ContextLength: 0, IsDeprecated: false},
					{Name: "custom-ft-model", Endpoints: []string{"embed"}, ContextLength: 4096, Finetuned: true, IsDeprecated: true},
				},
				NextPageToken: "tok-2",
			})
		case "tok-2":
			_ = json.NewEncoder(w).Encode(modelsResponse{
				Models: []modelEntry{
					{Name: "command-a-03-2025", Endpoints: []string{"chat", "generate"}, ContextLength: 262144},
				},
				NextPageToken: "tok-3",
			})
		default:
			_ = json.NewEncoder(w).Encode(modelsResponse{
				Models: []modelEntry{
					{Name: "should-not-reach", Endpoints: []string{"chat"}},
				},
			})
		}
	}))
	defer srv.Close()

	s := New()
	s.now = p38Clock
	err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":   "test-live-token",
		"base_url":  srv.URL,
		"max_pages": "2",
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	cat, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2 (capped by max_pages)", calls.Load())
	}
	if len(cat.Models) != 3 {
		t.Fatalf("models = %d, want 3 (empty name skipped, page 3 capped)", len(cat.Models))
	}

	// command-r-plus-08-2024 inherits declared context window (128000) when API reports 0.
	crp, ok := cat.FindModel("command-r-plus-08-2024")
	if !ok {
		t.Fatal("command-r-plus-08-2024 missing")
	}
	if crp.ContextWindow != 128000 {
		t.Errorf("ContextWindow = %d, want 128000 fallback", crp.ContextWindow)
	}
	if crp.Pricing == nil || crp.Pricing.InputPerMTokUSD != 2.5 {
		t.Errorf("unexpected pricing: %+v", crp.Pricing)
	}
	if !crp.HasCapability(modelprovider.CapStructuredOutputs) {
		t.Errorf("expected structured_outputs merged from declared family, got %v", crp.Capabilities)
	}

	// custom-ft-model has no declared family -> nil pricing, deprecated preserved.
	ft, ok := cat.FindModel("custom-ft-model")
	if !ok {
		t.Fatal("custom-ft-model missing")
	}
	if ft.Pricing != nil {
		t.Errorf("uncataloged model pricing = %+v, want nil", ft.Pricing)
	}
	if !ft.Deprecated || ft.ContextWindow != 4096 {
		t.Errorf("unexpected ft model fields: %+v", ft)
	}

	// command-a-03-2025 keeps live non-zero context window instead of declared 256000.
	ca, ok := cat.FindModel("command-a-03-2025")
	if !ok {
		t.Fatal("command-a-03-2025 missing")
	}
	if ca.ContextWindow != 262144 {
		t.Errorf("ContextWindow = %d, want 262144 from live API", ca.ContextWindow)
	}
}

func TestCohereSnapshotErrorAndCanceledContextP38(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"message":"unavailable"}`))
	}))
	defer srv.Close()

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":  "test-cred",
		"base_url": srv.URL,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := s.Snapshot(context.Background()); err == nil {
		t.Fatal("expected error on HTTP 503")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Snapshot(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Snapshot error = %v, want context.Canceled", err)
	}
}

func TestCohereSnapshotOfflineDeclaredCatalogP38(t *testing.T) {
	s := New()
	s.now = p38Clock
	if err := s.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	cat, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(cat.Models) != len(declaredModelIDs) {
		t.Fatalf("models = %d, want %d", len(cat.Models), len(declaredModelIDs))
	}
	for _, m := range cat.Models {
		if m.CapabilitySource != "declared" {
			t.Errorf("model %q CapabilitySource = %q, want declared", m.Ref, m.CapabilitySource)
		}
		if m.Pricing == nil {
			t.Errorf("declared model %q missing pricing", m.Ref)
		}
	}
}

func TestCohereMeterEdgeCasesP38(t *testing.T) {
	s := New()
	s.now = p38Clock
	explicitAt := time.Date(2026, 7, 16, 8, 0, 0, 0, time.UTC)

	cases := []struct {
		name         string
		modelName    string
		inTok        int64
		outTok       int64
		at           time.Time
		wantOK       bool
		wantMicroUSD int64
		wantIn       int64
		wantOut      int64
		wantAt       time.Time
	}{
		{
			name:         "longest prefix command-r-plus beats command-r",
			modelName:    "command-r-plus-08-2024",
			inTok:        1_000_000,
			outTok:       500_000,
			at:           explicitAt,
			wantOK:       true,
			wantMicroUSD: 7_500_000,
			wantIn:       1_000_000,
			wantOut:      500_000,
			wantAt:       explicitAt,
		},
		{
			name:         "negative tokens clamped to zero and zero time uses clock",
			modelName:    "command-r",
			inTok:        -100,
			outTok:       -200,
			at:           time.Time{},
			wantOK:       true,
			wantMicroUSD: 0,
			wantIn:       0,
			wantOut:      0,
			wantAt:       p38Clock(),
		},
		{
			name:         "rerank-v3.5 input only pricing",
			modelName:    "rerank-v3.5",
			inTok:        1_000_000,
			outTok:       500_000,
			at:           explicitAt,
			wantOK:       true,
			wantMicroUSD: 2_000_000,
			wantIn:       1_000_000,
			wantOut:      500_000,
			wantAt:       explicitAt,
		},
		{
			name:         "uncataloged model returns ok false and zero cost",
			modelName:    "unknown-custom-model",
			inTok:        10_000,
			outTok:       5_000,
			at:           explicitAt,
			wantOK:       false,
			wantMicroUSD: 0,
			wantIn:       10_000,
			wantOut:      5_000,
			wantAt:       explicitAt,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cs, ok := s.Meter(tc.modelName, tc.inTok, tc.outTok, tc.at)
			if ok != tc.wantOK {
				t.Errorf("ok = %v, want %v", ok, tc.wantOK)
			}
			if cs.CostMicroUSD != tc.wantMicroUSD {
				t.Errorf("CostMicroUSD = %d, want %d", cs.CostMicroUSD, tc.wantMicroUSD)
			}
			if cs.InputTokens != tc.wantIn || cs.OutputTokens != tc.wantOut {
				t.Errorf("tokens = (%d, %d), want (%d, %d)", cs.InputTokens, cs.OutputTokens, tc.wantIn, tc.wantOut)
			}
			if !cs.OccurredAt.Equal(tc.wantAt) {
				t.Errorf("OccurredAt = %v, want %v", cs.OccurredAt, tc.wantAt)
			}
			if cs.CostType != costTypeCohere || cs.Provenance != model.ProvenanceEstimated {
				t.Errorf("unexpected attribution: CostType=%q Provenance=%q", cs.CostType, cs.Provenance)
			}
		})
	}
}

func TestCohereHelpersMergeCapsAndHasPrefixP38(t *testing.T) {
	merged := mergeCaps(
		[]modelprovider.Capability{modelprovider.CapStreaming, modelprovider.CapToolUse},
		[]modelprovider.Capability{modelprovider.CapToolUse, modelprovider.CapStructuredOutputs},
	)
	if len(merged) != 3 {
		t.Fatalf("mergeCaps len = %d, want 3 (%v)", len(merged), merged)
	}
	if merged[0] != modelprovider.CapStreaming || merged[1] != modelprovider.CapToolUse || merged[2] != modelprovider.CapStructuredOutputs {
		t.Errorf("mergeCaps order = %v", merged)
	}
	if !hasPrefix("embed-v4.0", "embed-v4.0") || hasPrefix("embed", "embed-v4.0") {
		t.Error("hasPrefix boundary check failed")
	}
	if maxInt64(-5, 0) != 0 || maxInt64(42, 0) != 42 {
		t.Error("maxInt64 check failed")
	}
	if desc := New().Descriptor(); !strings.Contains(desc.Title, "Cohere") || desc.APIVersion != sdk.APIVersion {
		t.Errorf("unexpected descriptor: %+v", desc)
	}
}
