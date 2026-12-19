// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cohere

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p65CohereDoer struct {
	fn func(*http.Request) (*http.Response, error)
}

func (d *p65CohereDoer) Do(req *http.Request) (*http.Response, error) {
	return d.fn(req)
}

type p65CohereSink struct {
	obs []model.Observation
}

func (s *p65CohereSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func p65CohereResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestOpenDefaultsAndOfflineBehaviorP65(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 3 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	at := time.Date(2026, 6, 28, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return at }

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url":  "https://cohere.example.test///",
		"max_pages": "0",
	}}); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if s.baseURL != "https://cohere.example.test" {
		t.Errorf("baseURL = %q, want trimmed", s.baseURL)
	}
	if s.maxPages != defaultMaxPages {
		t.Errorf("maxPages = %d, want default %d", s.maxPages, defaultMaxPages)
	}

	sink := &p65CohereSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("offline Gather failed: %v", err)
	}
	if len(sink.obs) != 0 {
		t.Errorf("expected 0 offline observations, got %d", len(sink.obs))
	}

	cat, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("offline Snapshot failed: %v", err)
	}
	if cat.Provider.Ref != modelprovider.ProviderCohere || cat.Provider.BaseURL != "https://cohere.example.test" {
		t.Errorf("unexpected catalog provider: %+v", cat.Provider)
	}
	if len(cat.Models) != len(declaredModelIDs) {
		t.Errorf("expected %d declared models, got %d", len(declaredModelIDs), len(cat.Models))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}

func TestFamilyForLongestPrefixAndBuildDeclaredModelP65(t *testing.T) {
	if !hasPrefix("command-r-plus-08-2024", "command-r-plus") || hasPrefix("cmd", "command") {
		t.Errorf("unexpected hasPrefix result")
	}

	fPlus, ok := familyFor("command-r-plus-08-2024")
	if !ok || fPlus.prefix != "command-r-plus" || fPlus.pricing.InputPerMTokUSD != 2.5 {
		t.Errorf("command-r-plus match = (%+v, %v)", fPlus, ok)
	}
	fBase, ok := familyFor("command-r-08-2024")
	if !ok || fBase.prefix != "command-r" || fBase.pricing.InputPerMTokUSD != 0.15 {
		t.Errorf("command-r match = (%+v, %v)", fBase, ok)
	}
	if _, ok := familyFor("unknown-experimental-v1"); ok {
		t.Errorf("expected unknown model to return ok=false")
	}

	known := buildDeclaredModel("command-a", "Command A")
	if known.Pricing == nil || known.ContextWindow != 256000 || known.CapabilitySource != "declared" {
		t.Errorf("unexpected declared known model: %+v", known)
	}
	unknown := buildDeclaredModel("custom-model", "Custom")
	if unknown.Pricing != nil || unknown.ContextWindow != 0 || len(unknown.Capabilities) != 0 {
		t.Errorf("unexpected declared unknown model: %+v", unknown)
	}
}

func TestLiveCapabilitiesAndMergeCapsP65(t *testing.T) {
	if caps := liveCapabilities([]string{"embed", "rerank", "generate"}); len(caps) != 0 {
		t.Errorf("non-chat endpoints should yield 0 caps, got %v", caps)
	}
	chat := liveCapabilities([]string{"chat"})
	if len(chat) != 2 || chat[0] != modelprovider.CapStreaming || chat[1] != modelprovider.CapToolUse {
		t.Errorf("chat endpoints got %v", chat)
	}

	merged := mergeCaps(chat, chatCaps)
	if len(merged) != 3 || merged[0] != modelprovider.CapStreaming || merged[1] != modelprovider.CapToolUse || merged[2] != modelprovider.CapStructuredOutputs {
		t.Errorf("mergeCaps = %v", merged)
	}
}

func TestMeterPricingClampingAndUnknownModelP65(t *testing.T) {
	if got := maxInt64(-5, 0); got != 0 {
		t.Errorf("maxInt64(-5,0) = %d, want 0", got)
	}
	if got := maxInt64(42, 0); got != 42 {
		t.Errorf("maxInt64(42,0) = %d, want 42", got)
	}

	at := time.Date(2026, 6, 28, 15, 30, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return at }

	// Zero time uses connector clock; negative tokens clamp to 0.
	cs, ok := s.Meter("command-r", -100, 1_000_000, time.Time{})
	if !ok {
		t.Fatalf("expected command-r to be priced")
	}
	if !cs.OccurredAt.Equal(at) {
		t.Errorf("OccurredAt = %v, want %v", cs.OccurredAt, at)
	}
	if cs.InputTokens != 0 || cs.OutputTokens != 1_000_000 || cs.CostMicroUSD != 600_000 {
		t.Errorf("unexpected clamped CostSample: %+v", cs)
	}

	// Unknown model is unpriced (ok=false, CostMicroUSD=0).
	uCS, uOK := s.Meter("mystery-model", 500_000, 500_000, at)
	if uOK || uCS.CostMicroUSD != 0 || uCS.Provenance != model.ProvenanceEstimated {
		t.Errorf("unexpected unknown model CostSample: %+v ok=%v", uCS, uOK)
	}
}

func TestLiveSnapshotPaginationContextCancelAndErrorsP65(t *testing.T) {
	at := time.Date(2026, 6, 28, 18, 0, 0, 0, time.UTC)
	var pagesSeen []string
	s := New()
	s.now = func() time.Time { return at }
	s.doer = &p65CohereDoer{fn: func(req *http.Request) (*http.Response, error) {
		tok := req.URL.Query().Get("page_token")
		pagesSeen = append(pagesSeen, tok)
		if tok == "" {
			return p65CohereResp(http.StatusOK, `{"models":[
				{"name":"","endpoints":["chat"],"context_length":100},
				{"name":"command-a-03-2025","endpoints":["chat"],"context_length":0,"is_deprecated":false}
			],"next_page_token":"p2"}`), nil
		}
		return p65CohereResp(http.StatusOK, `{"models":[
			{"name":"custom-ft-model","endpoints":["embed"],"context_length":4096,"is_deprecated":true}
		],"next_page_token":""}`), nil
	}}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":   "live-key",
		"max_pages": "5",
	}}); err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	cat, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("live Snapshot failed: %v", err)
	}
	if len(pagesSeen) != 2 || pagesSeen[0] != "" || pagesSeen[1] != "p2" {
		t.Errorf("unexpected pagesSeen: %v", pagesSeen)
	}
	if len(cat.Models) != 2 {
		t.Fatalf("expected 2 models (blank skipped), got %d", len(cat.Models))
	}
	if cat.Models[0].ContextWindow != 256000 || cat.Models[0].Pricing == nil || cat.Models[0].CapabilitySource != "live" {
		t.Errorf("expected fallback context 256000 and pricing for command-a, got %+v", cat.Models[0])
	}
	if cat.Models[1].Pricing != nil || !cat.Models[1].Deprecated || cat.Models[1].ContextWindow != 4096 {
		t.Errorf("expected nil pricing and deprecated=true for custom-ft-model, got %+v", cat.Models[1])
	}

	// Online Gather emits coverage caveat.
	sink := &p65CohereSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("online Gather failed: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("expected 1 coverage finding, got %d", len(sink.obs))
	}

	// Canceled context fails Snapshot before HTTP call.
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Snapshot(cancelCtx); !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got %v", err)
	}

	// Transport error propagates from Snapshot.
	netErr := errors.New("connection refused")
	s.doer = &p65CohereDoer{fn: func(*http.Request) (*http.Response, error) {
		return nil, netErr
	}}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "live-key"}}); err != nil {
		t.Fatalf("re-Open failed: %v", err)
	}
	if _, err := s.Snapshot(context.Background()); !errors.Is(err, netErr) {
		t.Errorf("expected transport error, got %v", err)
	}
}
