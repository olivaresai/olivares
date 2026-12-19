// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azureactivity

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type p27AzureSink struct {
	obs []model.Observation
}

func (s *p27AzureSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func TestCCTokenSourceCachingAndErrors_P27Coverage(t *testing.T) {
	// Default token URL derivation from tenant.
	tsDef := newCCTokenSource("tenant-123", "cid", "csec", "", http.DefaultClient)
	if tsDef.tokenURL != loginEndpoint+"/tenant-123/oauth2/v2.0/token" {
		t.Fatalf("default tokenURL = %q", tsDef.tokenURL)
	}

	// Caching, expiry refresh, short TTL floor (ttl/2), default 1h TTL when expires_in <= 0.
	var calls atomic.Int32
	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("scope") != managementScope {
			http.Error(w, "bad form params", http.StatusBadRequest)
			return
		}
		switch mode {
		case "ok":
			n := calls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "tok-" + string(rune('0'+n)),
				"expires_in":   120,
			})
		case "short_ttl":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "tok-short",
				"expires_in":   30, // < tokenSkew (60s), triggers life = ttl/2
			})
		case "zero_ttl":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "tok-zero",
				"expires_in":   0, // falls back to 1h
			})
		case "http401":
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		case "empty":
			_ = json.NewEncoder(w).Encode(map[string]any{"expires_in": 60})
		default:
			_, _ = w.Write([]byte("{bad"))
		}
	}))
	defer srv.Close()

	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	ts := newCCTokenSource("t1", "cid", "super-secret-value", srv.URL, srv.Client())
	ts.now = func() time.Time { return now }

	mode = "ok"
	tok1, err := ts.token(context.Background())
	if err != nil || tok1 != "tok-1" {
		t.Fatalf("first token = %q, %v", tok1, err)
	}
	// Cached hit before expiry.
	now = now.Add(30 * time.Second)
	tokCached, err := ts.token(context.Background())
	if err != nil || tokCached != "tok-1" || calls.Load() != 1 {
		t.Fatalf("cached token = %q, calls=%d, err=%v", tokCached, calls.Load(), err)
	}
	// Past expiry (120s - 60s skew = 60s) -> refreshes.
	now = now.Add(45 * time.Second)
	tok2, err := ts.token(context.Background())
	if err != nil || tok2 != "tok-2" || calls.Load() != 2 {
		t.Fatalf("refreshed token = %q, calls=%d, err=%v", tok2, calls.Load(), err)
	}

	// Short TTL and zero TTL branches.
	for _, m := range []string{"short_ttl", "zero_ttl"} {
		mode = m
		tsFresh := newCCTokenSource("t1", "cid", "csec", srv.URL, srv.Client())
		tsFresh.now = func() time.Time { return now }
		if tok, err := tsFresh.token(context.Background()); err != nil || tok == "" {
			t.Fatalf("mode %s token = %q, %v", m, tok, err)
		}
	}

	// Error branches never leak client_secret.
	for _, m := range []string{"http401", "empty", "badjson"} {
		mode = m
		tsErr := newCCTokenSource("t1", "cid", "super-secret-value", srv.URL, srv.Client())
		_, err := tsErr.token(context.Background())
		if err == nil {
			t.Errorf("mode %s expected error", m)
		} else if strings.Contains(err.Error(), "super-secret-value") {
			t.Errorf("mode %s error leaked secret: %v", m, err)
		}
	}
}

func TestGatherActivityPaginationOrderingAndTruncation_P27Coverage(t *testing.T) {
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/subscriptions/sub-1/") && r.URL.Query().Get("page") == "":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []activityEvent{
					{
						EventTimestamp:       "2026-07-01T11:30:00Z",
						OperationName:        localizedValue{Value: "Microsoft.CognitiveServices/accounts/write"},
						ResourceProviderName: localizedValue{Value: "Microsoft.CognitiveServices"},
						Status:               localizedValue{Value: "Succeeded"},
						Caller:               "alice@example.com",
						Claims:               map[string]string{oidClaim: "oid-alice"},
					},
					{
						// Non-succeeded status is skipped.
						EventTimestamp: "2026-07-01T11:31:00Z",
						OperationName:  localizedValue{Value: "Microsoft.Storage/storageAccounts/read"},
						Status:         localizedValue{Value: "Started"},
						Caller:         "bob@example.com",
					},
				},
				"nextLink": srvURL + "/subscriptions/sub-1/providers/microsoft.insights/eventtypes/management/values?page=2",
			})
		case strings.Contains(r.URL.Path, "/subscriptions/sub-1/") && r.URL.Query().Get("page") == "2":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []activityEvent{
					{
						EventTimestamp: "2026-07-01T11:10:00Z",
						OperationName:  localizedValue{Value: "Microsoft.Authorization/roleAssignments/read"},
						Status:         localizedValue{Value: "Succeeded"},
						Caller:         "carol@example.com",
					},
				},
				// Still has a nextLink when maxPages == 2 -> triggers truncation coverage finding!
				"nextLink": srvURL + "/subscriptions/sub-1/providers/microsoft.insights/eventtypes/management/values?page=3",
			})
		case strings.Contains(r.URL.Path, "/subscriptions/sub-2/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []activityEvent{
					{
						EventTimestamp: "2026-07-01T11:20:00Z",
						OperationName:  localizedValue{Value: "Microsoft.CognitiveServices/accounts/write"},
						Status:         localizedValue{Value: "Succeeded"},
						Claims:         map[string]string{"appid": "app-1"},
					},
				},
			})
		default:
			http.Error(w, "unexpected "+r.URL.String(), http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	s := &Source{
		cfg: config{
			tokens:             staticTokenSource{tok: "arm-tok"},
			tenantID:           "tenant-1",
			managementEndpoint: srv.URL,
			lookback:           time.Hour,
			maxEvents:          10,
			maxPages:           2,
		},
		client: srv.Client(),
	}

	var sink p27AzureSink
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	if err := s.gatherActivity(context.Background(), &sink, []string{"sub-1", "sub-2"}, at); err != nil {
		t.Fatalf("gatherActivity: %v", err)
	}
	var edges []model.EdgeObservation
	var findings []model.FindingReport
	for _, o := range sink.obs {
		switch v := o.(type) {
		case model.EdgeObservation:
			edges = append(edges, v)
		case model.FindingReport:
			findings = append(findings, v)
		}
	}
	if len(edges) != 3 {
		t.Fatalf("got %d edges, want 3", len(edges))
	}
	if len(findings) != 1 || findings[0].SubjectKind != subjectActivity {
		t.Fatalf("expected 1 truncation coverage finding, got %+v", findings)
	}
	// Deterministic sort: ResourceRef ascending.
	if edges[0].ResourceRef > edges[1].ResourceRef || edges[1].ResourceRef > edges[2].ResourceRef {
		t.Fatalf("edges not deterministically sorted by ResourceRef: %+v", edges)
	}

	// Canceled context returns ctx.Err().
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.activityForSubscription(cctx, "sub-1", "filter", 5); err == nil {
		t.Fatal("expected error on canceled context")
	}
}
