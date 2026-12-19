// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package onepassword

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type doerP46 func(*http.Request) (*http.Response, error)

func (f doerP46) Do(r *http.Request) (*http.Response, error) { return f(r) }

type sinkP46 struct {
	obs []model.Observation
}

func (s *sinkP46) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func jsonRespP46(status int, body string, req *http.Request) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func TestOpenDefaultsClampingAndBaseURLTrimP46(t *testing.T) {
	s := New()
	err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"events_token": "tok-abc",
		"base_url":     "https://events.1password.eu///",
		"lookback":     "-5m",
		"limit":        "0",
		"max_pages":    "-3",
		"timeout":      "15s",
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.baseURL != "https://events.1password.eu" {
		t.Errorf("baseURL = %q, want trailing slashes stripped", s.baseURL)
	}
	if s.lookback != defaultLookback {
		t.Errorf("lookback = %v, want default %v for non-positive value", s.lookback, defaultLookback)
	}
	if s.limit != defaultLimit {
		t.Errorf("limit = %d, want default %d for non-positive value", s.limit, defaultLimit)
	}
	if s.maxPages != defaultMaxPages {
		t.Errorf("maxPages = %d, want default %d for non-positive value", s.maxPages, defaultMaxPages)
	}
	if s.timeout != 15*time.Second {
		t.Errorf("timeout = %v, want 15s", s.timeout)
	}
	if s.client == nil {
		t.Error("expected Open to initialize introspect client")
	}
}

func TestGatherSkipsUnattributableAndRedactsPIIP46(t *testing.T) {
	fixedNow := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	var capturedReq usagesRequest

	s := New()
	s.now = func() time.Time { return fixedNow }
	s.doer = doerP46(func(r *http.Request) (*http.Response, error) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if err := json.Unmarshal(b, &capturedReq); err != nil {
			t.Fatalf("unmarshal request: %v", err)
		}
		return jsonRespP46(http.StatusOK, `{
			"cursor": "",
			"has_more": false,
			"items": [
				{"uuid":"e1","timestamp":"2026-08-10T10:00:00Z","vault_uuid":"v1","item_uuid":"i1","action":"reveal","user":{"uuid":"","name":"No UUID","email":"nouuid@example.test"}},
				{"uuid":"e2","timestamp":"2026-08-10T10:01:00Z","vault_uuid":"v1","item_uuid":"","action":"fill","user":{"uuid":"u2","name":"No Item","email":"noitem@example.test"}},
				{"uuid":"e3","timestamp":"2026-08-10T10:02:00Z","vault_uuid":"vault-9","item_uuid":"item-7","action":"secure-copy","user":{"uuid":"user-42","name":"Alice Example","email":"alice@example.test"}}
			]
		}`, r), nil
	})
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"events_token": "tok-1",
		"lookback":     "2h",
		"limit":        "25",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &sinkP46{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if capturedReq.Limit != 25 || capturedReq.StartTime != "2026-08-10T10:00:00Z" || capturedReq.Cursor != "" {
		t.Errorf("unexpected ResetCursor body: %+v", capturedReq)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("emitted %d observations, want 1: %+v", len(sink.obs), sink.obs)
	}
	edge, ok := sink.obs[0].(model.EdgeObservation)
	if !ok {
		t.Fatalf("observation type = %T, want model.EdgeObservation", sink.obs[0])
	}
	if edge.OriginKind != "identity" || edge.OriginRef != "user-42" {
		t.Errorf("origin = (%q, %q), want (identity, user-42)", edge.OriginKind, edge.OriginRef)
	}
	if strings.Contains(edge.OriginRef, "alice") || strings.Contains(edge.OriginRef, "Alice") {
		t.Errorf("OriginRef leaked PII: %q", edge.OriginRef)
	}
	if edge.ResourceKind != "onepassword.item" || edge.ResourceRef != "vault-9/item-7" {
		t.Errorf("resource = (%q, %q), want (onepassword.item, vault-9/item-7)", edge.ResourceKind, edge.ResourceRef)
	}
	if edge.Mode != model.ModeRead || edge.ToolRef != "secure-copy" || edge.Source != SignalOnePassword || edge.Confidence != model.ConfidenceAttributed {
		t.Errorf("unexpected edge metadata: %+v", edge)
	}
}

func TestGatherPaginationCapAndPostErrorP46(t *testing.T) {
	t.Run("stops at maxPages when has_more stays true", func(t *testing.T) {
		var calls int
		var bodies []usagesRequest
		s := New()
		s.doer = doerP46(func(r *http.Request) (*http.Response, error) {
			calls++
			var req usagesRequest
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &req)
			bodies = append(bodies, req)
			return jsonRespP46(http.StatusOK, `{"cursor":"cur-next","has_more":true,"items":[]}`, r), nil
		})
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"events_token": "tok-1",
			"max_pages":    "2",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := s.Gather(context.Background(), &sinkP46{}); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		if calls != 2 {
			t.Fatalf("calls = %d, want 2", calls)
		}
		if bodies[0].Cursor != "" || bodies[1].Cursor != "cur-next" || bodies[1].Limit != 0 {
			t.Errorf("unexpected page request sequence: %+v", bodies)
		}
	})

	t.Run("HTTP error propagates from Gather", func(t *testing.T) {
		s := New()
		s.doer = doerP46(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("upstream unavailable")
		})
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"events_token": "tok-1",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := s.Gather(context.Background(), &sinkP46{}); err == nil {
			t.Fatal("expected Gather to propagate transport error")
		}
	})
}

func TestPostJSONHeadersTimeoutAndTokenRedactionP46(t *testing.T) {
	t.Run("sets headers and applies deadline when timeout > 0", func(t *testing.T) {
		var hasDeadline bool
		var ct, accept, auth string
		s := New()
		s.token = "secret-tok-xyz"
		s.timeout = 5 * time.Second
		s.doer = doerP46(func(r *http.Request) (*http.Response, error) {
			_, hasDeadline = r.Context().Deadline()
			ct = r.Header.Get("Content-Type")
			accept = r.Header.Get("Accept")
			auth = r.Header.Get("Authorization")
			return jsonRespP46(http.StatusOK, `{"cursor":"","has_more":false,"items":[]}`, r), nil
		})
		var out usagesResponse
		if err := s.postJSON(context.Background(), "/api/v2/itemusages", usagesRequest{Limit: 1}, &out); err != nil {
			t.Fatalf("postJSON: %v", err)
		}
		if !hasDeadline {
			t.Error("expected context deadline when timeout > 0")
		}
		if ct != "application/json" || accept != "application/json" || auth != "Bearer secret-tok-xyz" {
			t.Errorf("headers = (%q, %q, %q)", ct, accept, auth)
		}
	})

	t.Run("no deadline added when timeout == 0", func(t *testing.T) {
		var hasDeadline bool
		s := New()
		s.timeout = 0
		s.doer = doerP46(func(r *http.Request) (*http.Response, error) {
			_, hasDeadline = r.Context().Deadline()
			return jsonRespP46(http.StatusOK, `{"cursor":"","has_more":false,"items":[]}`, r), nil
		})
		var out usagesResponse
		if err := s.postJSON(context.Background(), "/api/v2/itemusages", usagesRequest{Limit: 1}, &out); err != nil {
			t.Fatalf("postJSON: %v", err)
		}
		if hasDeadline {
			t.Error("expected no deadline when timeout == 0")
		}
	})

	t.Run("non-2xx redacts reflected bearer token", func(t *testing.T) {
		const secret = "op-ev" + "ents-secret-token-98765"
		s := New()
		s.token = secret
		s.doer = doerP46(func(r *http.Request) (*http.Response, error) {
			return jsonRespP46(http.StatusUnauthorized, `{"error":"bad token `+secret+`"}`, r), nil
		})
		var out usagesResponse
		err := s.postJSON(context.Background(), "/api/v2/itemusages", usagesRequest{Limit: 1}, &out)
		if err == nil {
			t.Fatal("expected error for 401")
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error leaked bearer token: %v", err)
		}
	})
}
