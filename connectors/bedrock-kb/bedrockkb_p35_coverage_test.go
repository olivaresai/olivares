// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package bedrockkb

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p35BedrockSink struct {
	obs      []model.Observation
	failAt   int // 1-based Emit call index to fail; 0 disables
	emitErr  error
	callStep int
}

func (s *p35BedrockSink) Emit(_ context.Context, o model.Observation) error {
	s.callStep++
	if s.failAt > 0 && s.callStep == s.failAt {
		return s.emitErr
	}
	s.obs = append(s.obs, o)
	return nil
}

type p35ErrDoer struct {
	err error
}

func (d p35ErrDoer) Do(*http.Request) (*http.Response, error) {
	return nil, d.err
}

func TestBedrockKBHelpersAndDeduplicationP35(t *testing.T) {
	t.Run("sourceRef and uniqueSources", func(t *testing.T) {
		var rS3, rS3Dup, rS3Nil, rWeb, rWebNil, rUnknown retrieveResult
		rS3.Location.Type = "S3"
		rS3.Location.S3Location = &struct {
			URI string `json:"uri"`
		}{URI: "s3://bucket/a.pdf"}

		rS3Dup.Location.Type = "S3"
		rS3Dup.Location.S3Location = &struct {
			URI string `json:"uri"`
		}{URI: "s3://bucket/a.pdf"}

		rS3Nil.Location.Type = "S3"

		rWeb.Location.Type = "WEB"
		rWeb.Location.WebLocation = &struct {
			URL string `json:"url"`
		}{URL: "https://docs.example.com/guide"}

		rWebNil.Location.Type = "WEB"
		rUnknown.Location.Type = "SHAREPOINT"

		all := []retrieveResult{rS3, rS3Dup, rS3Nil, rWeb, rWebNil, rUnknown}
		got := uniqueSources(all)
		if len(got) != 2 || got[0] != "s3://bucket/a.pdf" || got[1] != "https://docs.example.com/guide" {
			t.Fatalf("uniqueSources = %v", got)
		}
		if countUniqueSources(all) != 2 {
			t.Fatalf("countUniqueSources = %d, want 2", countUniqueSources(all))
		}
	})

	t.Run("hashStr and firstNonEmpty", func(t *testing.T) {
		h := hashStr("bedrock-kb-p35")
		if len(h) != 64 || strings.Trim(h, "0123456789abcdef") != "" {
			t.Fatalf("unexpected hashStr: %q", h)
		}
		if got := firstNonEmpty("", "second", "third"); got != "second" {
			t.Fatalf("firstNonEmpty = %q, want second", got)
		}
		if got := firstNonEmpty("", ""); got != "" {
			t.Fatalf("firstNonEmpty empty = %q", got)
		}
	})
}

func TestBedrockKBOpenValidationAndDefaultsP35(t *testing.T) {
	t.Setenv(envAccessKeyID, "")
	t.Setenv(envSecretAccessKey, "")
	t.Setenv(envSessionToken, "")

	s := New()
	if d := s.Descriptor(); d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) != 8 {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Fatal("expected error when knowledge_base_id is missing")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgKnowledgeBaseID: "KB12345",
	}}); err == nil {
		t.Fatal("expected error when credentials are missing")
	}

	// Env fallback + non-positive max_results/timeout clamping + default endpoint.
	t.Setenv(envAccessKeyID, "AKIA"+"EXAMPLE123")
	t.Setenv(envSecretAccessKey, "secret-value")
	t.Setenv(envSessionToken, "tok-value")
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgKnowledgeBaseID: "KB12345",
		cfgRegion:          "eu-west-1",
		cfgMaxResults:      "-3",
		cfgTimeout:         "-1s",
	}}); err != nil {
		t.Fatalf("Open with env fallback: %v", err)
	}
	if s.cfg.maxResults != defaultMaxResults || s.cfg.timeout != defaultTimeout {
		t.Fatalf("expected defaults clamped, got maxResults=%d timeout=%v", s.cfg.maxResults, s.cfg.timeout)
	}
	if s.cfg.endpoint != "https://bedrock-agent-runtime.eu-west-1.amazonaws.com" {
		t.Fatalf("unexpected default endpoint: %q", s.cfg.endpoint)
	}
	if s.cfg.token != "tok-value" {
		t.Fatalf("expected env session token, got %q", s.cfg.token)
	}
}

func TestBedrockKBGatherHTTPAndErrorBranchesP35(t *testing.T) {
	t.Run("happy path emits summary finding and deduplicated edges", func(t *testing.T) {
		var sawAuth, sawPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawAuth = r.Header.Get("Authorization")
			sawPath = r.URL.Path
			_, _ = w.Write([]byte(`{
				"retrievalResults":[
					{"content":{"text":"c1"},"location":{"type":"S3","s3Location":{"uri":"s3://b/doc1.pdf"}},"score":0.9},
					{"content":{"text":"c2"},"location":{"type":"S3","s3Location":{"uri":"s3://b/doc1.pdf"}},"score":0.8},
					{"content":{"text":"c3"},"location":{"type":"WEB","webLocation":{"url":"https://kb.example/a"}},"score":0.7}
				]
			}`))
		}))
		defer srv.Close()

		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			cfgAccessKeyID:     "AKIA" + "EXAMPLE123",
			cfgSecretAccessKey: "secret-p35",
			cfgKnowledgeBaseID: "KB999",
			cfgEndpoint:        srv.URL,
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}

		sink := &p35BedrockSink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		if !strings.HasPrefix(sawAuth, "AWS4-HMAC-SHA256 ") || sawPath != "/knowledgebases/KB999/retrieve" {
			t.Fatalf("unexpected request: auth=%q path=%q", sawAuth, sawPath)
		}
		if len(sink.obs) != 3 {
			t.Fatalf("expected 1 finding + 2 unique edges, got %d", len(sink.obs))
		}
		fr, ok := sink.obs[0].(model.FindingReport)
		if !ok || fr.Kind != "knowledge_retrieval" || fr.Severity != model.SeverityInfo {
			t.Fatalf("unexpected summary finding: %#v", sink.obs[0])
		}

		// Sink error on finding and on first edge must propagate.
		wantErr := errors.New("sink failed")
		if err := s.Gather(context.Background(), &p35BedrockSink{failAt: 1, emitErr: wantErr}); !errors.Is(err, wantErr) {
			t.Fatalf("expected finding emit error, got %v", err)
		}
		if err := s.Gather(context.Background(), &p35BedrockSink{failAt: 2, emitErr: wantErr}); !errors.Is(err, wantErr) {
			t.Fatalf("expected edge emit error, got %v", err)
		}
	})

	t.Run("HTTP error, bad JSON, and transport error emit health Medium finding", func(t *testing.T) {
		cases := []struct {
			name   string
			status int
			body   string
			doer   Doer
		}{
			{name: "http 403", status: http.StatusForbidden, body: `{"message":"denied"}`},
			{name: "malformed json", status: http.StatusOK, body: `{broken`},
			{name: "transport error", doer: p35ErrDoer{err: errors.New("connection refused")}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()

				s := New()
				if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
					cfgAccessKeyID:     "AKIA" + "EXAMPLE123",
					cfgSecretAccessKey: "secret-p35",
					cfgKnowledgeBaseID: "KBERR",
					cfgEndpoint:        srv.URL,
				}}); err != nil {
					t.Fatalf("Open: %v", err)
				}
				if tc.doer != nil {
					s.SetDoer(tc.doer)
				}

				sink := &p35BedrockSink{}
				if err := s.Gather(context.Background(), sink); err != nil {
					t.Fatalf("Gather: %v", err)
				}
				if len(sink.obs) != 1 {
					t.Fatalf("expected 1 health finding, got %d", len(sink.obs))
				}
				fr, ok := sink.obs[0].(model.FindingReport)
				if !ok || fr.Kind != "health" || fr.Severity != model.SeverityMedium {
					t.Fatalf("unexpected health finding: %#v", sink.obs[0])
				}
			})
		}
	})
}
