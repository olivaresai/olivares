// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package entraagent

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/httpx"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type sliceSinkP42 struct {
	obs []model.Observation
	err error
}

func (s *sliceSinkP42) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestSignInConfidenceNormalizationP42(t *testing.T) {
	t.Parallel()

	cases := []struct {
		agentType string
		want      model.Confidence
	}{
		{"agenticAppInstance", model.ConfidenceAttributed},
		{"  AGENTICAPPINSTANCE  ", model.ConfidenceAttributed},
		{"agentIDuser", model.ConfidenceAttributed},
		{"AgentIdentity", model.ConfidenceAttributed},
		{"agentIdentityBlueprintPrincipal", model.ConfidenceApproximate},
		{"", model.ConfidenceApproximate},
		{"unknown", model.ConfidenceApproximate},
	}
	for _, tc := range cases {
		if got := signInConfidence(tc.agentType); got != tc.want {
			t.Errorf("signInConfidence(%q) = %v, want %v", tc.agentType, got, tc.want)
		}
	}
}

func TestCollectPagesPaginationCapAndCancelP42(t *testing.T) {
	t.Parallel()

	var srvURL string
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/p1":
			_, _ = w.Write([]byte(`{"@odata.nextLink":"` + srvURL + `/p2","value":[{"id":"a"}]}`))
		case "/p2":
			_, _ = w.Write([]byte(`{"@odata.nextLink":"` + srvURL + `/p3","value":[{"id":"b"}]}`))
		case "/p3":
			_, _ = w.Write([]byte(`{"value":[{"id":"c"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	type itemP42 struct {
		ID string `json:"id"`
	}

	cl := httpx.New(srv.URL, srv.Client(), httpx.Bearer("tok-p42"), nil)

	// Cap at 2 pages stops before /p3.
	items, err := collectPages[itemP42](context.Background(), cl, "/p1", nil, 2)
	if err != nil {
		t.Fatalf("collectPages capped: %v", err)
	}
	if len(items) != 2 || items[0].ID != "a" || items[1].ID != "b" || hits != 2 {
		t.Fatalf("capped result = (%+v, hits=%d), want [a b] with 2 hits", items, hits)
	}

	// Uncapped follows all 3 pages.
	hits = 0
	all, err := collectPages[itemP42](context.Background(), cl, "/p1", nil, 5)
	if err != nil || len(all) != 3 || all[2].ID != "c" {
		t.Fatalf("full pagination = (%+v, %v), want 3 items", all, err)
	}

	// Canceled context fails before issuing any request.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := collectPages[itemP42](ctx, cl, "/p1", nil, 5); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled collectPages err = %v, want context.Canceled", err)
	}
}

func TestGatherSignInsFilteringAndSinkErrorP42(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"value":[
			{"id":"fail-status","createdDateTime":"2026-07-04T10:00:00Z","servicePrincipalId":"sp-1","resourceId":"res-1","status":{"errorCode":50076},"agent":{"agentType":"AgentIdentity"}},
			{"id":"missing-sp","createdDateTime":"2026-07-04T10:00:00Z","servicePrincipalId":"","resourceId":"res-1","status":{"errorCode":0}},
			{"id":"missing-res","createdDateTime":"2026-07-04T10:00:00Z","servicePrincipalId":"sp-1","resourceId":"","status":{"errorCode":0}},
			{"id":"bad-time","createdDateTime":"not-a-timestamp","servicePrincipalId":"sp-1","resourceId":"res-1","status":{"errorCode":0}},
			{"id":"valid-1","createdDateTime":"2026-07-04T12:00:00+02:00","servicePrincipalId":"sp-valid","resourceId":"res-valid","status":{"errorCode":0},"agent":{"agentType":"agentIDuser"}}
		]}`))
	}))
	defer srv.Close()

	cl := httpx.New(srv.URL, srv.Client(), httpx.Bearer("tok-p42"), nil)

	src := New()
	src.maxPages = 3
	now := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)

	sink := &sliceSinkP42{}
	if err := src.gatherSignIns(context.Background(), sink, cl, now); err != nil {
		t.Fatalf("gatherSignIns: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("emitted %d observations, want 1", len(sink.obs))
	}
	edge, ok := sink.obs[0].(model.EdgeObservation)
	if !ok {
		t.Fatalf("observation type = %T, want EdgeObservation", sink.obs[0])
	}
	if edge.OriginRef != "sp-valid" || edge.ResourceKind != resEntraApp || edge.ResourceRef != "res-valid" {
		t.Errorf("unexpected edge refs: %+v", edge)
	}
	if edge.Mode != model.ModeUnknown || edge.Source != signalEntraAgentSignIn || edge.Confidence != model.ConfidenceAttributed {
		t.Errorf("unexpected edge metadata: %+v", edge)
	}
	wantAt := time.Date(2026, 7, 4, 10, 0, 0, 0, time.UTC)
	if !edge.ObservedAt.Equal(wantAt) || edge.ObservedAt.Location() != time.UTC {
		t.Errorf("ObservedAt = %v, want %v UTC", edge.ObservedAt, wantAt)
	}

	// Sink error propagates.
	emitErr := errors.New("sink failed")
	if err := src.gatherSignIns(context.Background(), &sliceSinkP42{err: emitErr}, cl, now); !errors.Is(err, emitErr) {
		t.Errorf("sink error = %v, want %v", err, emitErr)
	}
}

func TestOpenConfigNormalizationAndDescriptorP42(t *testing.T) {
	t.Parallel()

	src := New()
	err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"tenant_id":       "  tenant-1  ",
		"client_id":       "  client-1  ",
		"base_url":        "https://graph.microsoft.us///",
		"max_pages":       "-10",
		"signin_filter":   "   ",
		"signin_lookback": "-5m",
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src.tenantID != "tenant-1" || src.clientID != "client-1" {
		t.Errorf("trimmed ids = (%q, %q)", src.tenantID, src.clientID)
	}
	if src.baseURL != "https://graph.microsoft.us" {
		t.Errorf("baseURL = %q, want trailing slashes trimmed", src.baseURL)
	}
	if src.maxPages != defaultMaxPages {
		t.Errorf("maxPages = %d, want default %d", src.maxPages, defaultMaxPages)
	}
	if src.signInFilter != defaultSignInFilter {
		t.Errorf("signInFilter = %q, want default", src.signInFilter)
	}
	if src.signInLookback != defaultSignInLookback {
		t.Errorf("signInLookback = %v, want default %v", src.signInLookback, defaultSignInLookback)
	}

	d := src.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	foundSecret := false
	for _, f := range d.ConfigFields {
		if f.Key == "client_secret" {
			foundSecret = f.Secret
		}
	}
	if !foundSecret {
		t.Error("client_secret config field must be marked Secret")
	}
	if err := src.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}
	if !strings.Contains(d.Description, "read-only") {
		t.Errorf("Descriptor description should note read-only: %q", d.Description)
	}
}
