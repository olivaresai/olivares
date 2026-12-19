// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package bedrockkb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p65KBDoer struct {
	fn func(*http.Request) (*http.Response, error)
}

func (d *p65KBDoer) Do(req *http.Request) (*http.Response, error) {
	return d.fn(req)
}

type p65KBSink struct {
	obs      []model.Observation
	failAt   int
	failWith error
}

func (s *p65KBSink) Emit(_ context.Context, o model.Observation) error {
	if s.failAt > 0 && len(s.obs)+1 == s.failAt {
		return s.failWith
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestOpenValidationDefaultsAndEnvFallbackP65(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 8 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	t.Setenv(envAccessKeyID, "")
	t.Setenv(envSecretAccessKey, "")
	t.Setenv(envSessionToken, "")

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Fatalf("expected error when knowledge_base_id is missing")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgKnowledgeBaseID: "kb-1",
	}}); err == nil {
		t.Fatalf("expected error when credentials are missing")
	}

	t.Setenv(envAccessKeyID, "AKIAENV")
	t.Setenv(envSecretAccessKey, "secret-env")
	t.Setenv(envSessionToken, "tok-env")

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgKnowledgeBaseID: "  kb-env  ",
		cfgRegion:          "eu-west-1",
		cfgMaxResults:      "-2",
		cfgTimeout:         "-5s",
	}}); err != nil {
		t.Fatalf("Open with env fallback failed: %v", err)
	}
	if s.cfg.akid != "AKIAENV" || s.cfg.secret != "secret-env" || s.cfg.token != "tok-env" {
		t.Errorf("unexpected env credentials: %+v", s.cfg)
	}
	if s.cfg.knowledgeBaseID != "kb-env" {
		t.Errorf("knowledgeBaseID = %q, want kb-env", s.cfg.knowledgeBaseID)
	}
	if s.cfg.maxResults != defaultMaxResults || s.cfg.timeout != defaultTimeout {
		t.Errorf("expected defaults for non-positive max_results/timeout, got %d / %v", s.cfg.maxResults, s.cfg.timeout)
	}
	if s.cfg.endpoint != "https://bedrock-agent-runtime.eu-west-1.amazonaws.com" {
		t.Errorf("default endpoint = %q", s.cfg.endpoint)
	}

	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}

func TestSourceRefUniqueSourcesAndHelpersP65(t *testing.T) {
	var rS3, rS3Nil, rWeb, rWebNil, rOther retrieveResult
	rS3.Location.Type = "S3"
	rS3.Location.S3Location = &struct {
		URI string `json:"uri"`
	}{URI: "s3://bucket/a.pdf"}
	rS3Nil.Location.Type = "S3"

	rWeb.Location.Type = "WEB"
	rWeb.Location.WebLocation = &struct {
		URL string `json:"url"`
	}{URL: "https://docs.example.test/guide"}
	rWebNil.Location.Type = "WEB"

	rOther.Location.Type = "CONFLUENCE"

	if sourceRef(rS3) != "s3://bucket/a.pdf" || sourceRef(rS3Nil) != "" {
		t.Errorf("unexpected S3 sourceRef")
	}
	if sourceRef(rWeb) != "https://docs.example.test/guide" || sourceRef(rWebNil) != "" {
		t.Errorf("unexpected WEB sourceRef")
	}
	if sourceRef(rOther) != "" {
		t.Errorf("unexpected unknown type sourceRef")
	}

	results := []retrieveResult{rS3Nil, rS3, rWeb, rS3, rWebNil, rOther}
	uniq := uniqueSources(results)
	if countUniqueSources(results) != 2 || len(uniq) != 2 || uniq[0] != "s3://bucket/a.pdf" || uniq[1] != "https://docs.example.test/guide" {
		t.Errorf("unexpected uniqueSources: %v", uniq)
	}

	h := hashStr("bedrock-test")
	if len(h) != 64 {
		t.Errorf("expected 64-char sha256 hex, got %d chars", len(h))
	}
	if firstNonEmpty("", "", "third", "fourth") != "third" || firstNonEmpty("", "") != "" {
		t.Errorf("unexpected firstNonEmpty behavior")
	}
}

func TestRetrieveRequestSigningAndErrorPathsP65(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAccessKeyID:     "AKIATEST",
		cfgSecretAccessKey: "secret-key",
		cfgSessionToken:    "sts-tok",
		cfgRegion:          "us-west-2",
		cfgKnowledgeBaseID: "kb-sign",
		cfgMaxResults:      "7",
		cfgEndpoint:        "https://bedrock.local.test///",
	}}); err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	var capturedReq *http.Request
	var capturedBody []byte
	s.SetDoer(&p65KBDoer{fn: func(req *http.Request) (*http.Response, error) {
		capturedReq = req
		capturedBody, _ = io.ReadAll(req.Body)
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"retrievalResults":[]}`)),
			Header:     make(http.Header),
		}, nil
	}})

	res, err := s.retrieve(context.Background(), "ping")
	if err != nil {
		t.Fatalf("retrieve failed: %v", err)
	}
	if len(res) != 0 {
		t.Errorf("expected 0 results, got %d", len(res))
	}
	if capturedReq.Method != http.MethodPost || capturedReq.URL.String() != "https://bedrock.local.test/knowledgebases/kb-sign/retrieve" {
		t.Errorf("unexpected request: %s %s", capturedReq.Method, capturedReq.URL.String())
	}
	if !strings.HasPrefix(capturedReq.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
		t.Errorf("missing SigV4 Authorization header: %q", capturedReq.Header.Get("Authorization"))
	}
	if capturedReq.Header.Get("X-Amz-Security-Token") != "sts-tok" {
		t.Errorf("missing X-Amz-Security-Token header: %q", capturedReq.Header.Get("X-Amz-Security-Token"))
	}
	var sent map[string]any
	if err := json.Unmarshal(capturedBody, &sent); err != nil {
		t.Fatalf("Unmarshal sent body: %v", err)
	}

	// Non-200 status error.
	s.SetDoer(&p65KBDoer{fn: func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(`{}`)), Header: make(http.Header)}, nil
	}})
	if _, err := s.retrieve(context.Background(), "ping"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("expected 403 error, got %v", err)
	}

	// Invalid JSON response error.
	s.SetDoer(&p65KBDoer{fn: func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{bad-json`)), Header: make(http.Header)}, nil
	}})
	if _, err := s.retrieve(context.Background(), "ping"); err == nil || !strings.Contains(err.Error(), "decode response") {
		t.Errorf("expected decode response error, got %v", err)
	}

	// Transport error.
	netErr := errors.New("dial timeout")
	s.SetDoer(&p65KBDoer{fn: func(*http.Request) (*http.Response, error) {
		return nil, netErr
	}})
	if _, err := s.retrieve(context.Background(), "ping"); !errors.Is(err, netErr) {
		t.Errorf("expected transport error, got %v", err)
	}
}

func TestGatherFailureHealthFindingAndSinkErrorsP65(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAccessKeyID:     "AKIATEST",
		cfgSecretAccessKey: "secret-key",
		cfgKnowledgeBaseID: "kb-err",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Transport failure emits Medium health finding and returns nil when sink succeeds.
	s.SetDoer(&p65KBDoer{fn: func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection reset")
	}})
	sink := &p65KBSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather on retrieve error should emit health finding and return nil, got %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("expected 1 health finding, got %d", len(sink.obs))
	}
	f, ok := sink.obs[0].(model.FindingReport)
	if !ok || f.Kind != "health" || f.Severity != model.SeverityMedium || f.SubjectRef != "kb-err" {
		t.Errorf("unexpected health finding: %+v", sink.obs[0])
	}

	// Sink failure on summary finding returns error.
	s.SetDoer(&p65KBDoer{fn: func(*http.Request) (*http.Response, error) {
		body := `{"retrievalResults":[{"location":{"type":"S3","s3Location":{"uri":"s3://b/1"}}}]}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBufferString(body)), Header: make(http.Header)}, nil
	}})
	emitErr := errors.New("sink full")
	if err := s.Gather(context.Background(), &p65KBSink{failAt: 1, failWith: emitErr}); !errors.Is(err, emitErr) {
		t.Errorf("expected sink error on finding, got %v", err)
	}
	// Sink failure on edge emission returns error.
	if err := s.Gather(context.Background(), &p65KBSink{failAt: 2, failWith: emitErr}); !errors.Is(err, emitErr) {
		t.Errorf("expected sink error on edge, got %v", err)
	}
}

func TestGatherWebAndS3MixedSourcesP65(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAccessKeyID:     "AKIATEST",
		cfgSecretAccessKey: "secret-key",
		cfgKnowledgeBaseID: "kb-mix",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.SetDoer(&p65KBDoer{fn: func(*http.Request) (*http.Response, error) {
		payload := `{"retrievalResults":[
			{"location":{"type":"S3","s3Location":{"uri":"s3://docs/handbook.pdf"}}},
			{"location":{"type":"WEB","webLocation":{"url":"https://wiki.example.test/ai"}}},
			{"location":{"type":"WEB","webLocation":{"url":"https://wiki.example.test/ai"}}},
			{"location":{"type":"SHAREPOINT"}}
		]}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(payload)), Header: make(http.Header)}, nil
	}})

	sink := &p65KBSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.obs) != 3 {
		t.Fatalf("expected 1 finding + 2 unique edges, got %d", len(sink.obs))
	}
	f, ok := sink.obs[0].(model.FindingReport)
	if !ok || f.Title != "KB kb-mix: 4 results returned, 2 unique sources" {
		t.Errorf("unexpected summary finding: %+v", sink.obs[0])
	}
	e1, ok1 := sink.obs[1].(model.EdgeObservation)
	e2, ok2 := sink.obs[2].(model.EdgeObservation)
	if !ok1 || !ok2 || e1.ResourceRef != "s3://docs/handbook.pdf" || e2.ResourceRef != "https://wiki.example.test/ai" || e1.Mode != "retrieval" {
		t.Errorf("unexpected edges: %+v, %+v", sink.obs[1], sink.obs[2])
	}
}
