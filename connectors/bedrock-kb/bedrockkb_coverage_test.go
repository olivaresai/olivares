// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package bedrockkb

import (
	"bytes"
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

type rawDoer struct {
	fn func(req *http.Request) (*http.Response, error)
}

func (d *rawDoer) Do(req *http.Request) (*http.Response, error) {
	return d.fn(req)
}

type failingSink struct {
	failOn int
	count  int
}

func (s *failingSink) Emit(_ context.Context, _ model.Observation) error {
	s.count++
	if s.count == s.failOn {
		return errors.New("sink write failed")
	}
	return nil
}

func TestDescriptorAndCloseCoverage(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name {
		t.Fatalf("Name = %q, want %q", desc.Name, Name)
	}
	if desc.Type != sdk.TypeSource {
		t.Fatalf("Type = %q, want %q", desc.Type, sdk.TypeSource)
	}
	if len(desc.ConfigFields) != 8 {
		t.Fatalf("ConfigFields len = %d, want 8", len(desc.ConfigFields))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
}

func TestOpenDefaultsAndEnvFallbacksCoverage(t *testing.T) {
	t.Setenv(envAccessKeyID, "AKIAENV")
	t.Setenv(envSecretAccessKey, "envsecret")
	t.Setenv(envSessionToken, "envtoken")

	cases := []struct {
		name           string
		settings       map[string]string
		wantRegion     string
		wantEndpoint   string
		wantMaxResults int
		wantTimeout    time.Duration
		wantToken      string
	}{
		{
			name: "env fallback and defaults",
			settings: map[string]string{
				cfgKnowledgeBaseID: "kb-env",
			},
			wantRegion:     defaultRegion,
			wantEndpoint:   "https://bedrock-agent-runtime.us-east-1.amazonaws.com",
			wantMaxResults: defaultMaxResults,
			wantTimeout:    defaultTimeout,
			wantToken:      "envtoken",
		},
		{
			name: "non-positive max_results and timeout clamped to defaults",
			settings: map[string]string{
				cfgKnowledgeBaseID: "kb-clamp",
				cfgRegion:          "eu-west-1",
				cfgMaxResults:      "-3",
				cfgTimeout:         "-5s",
			},
			wantRegion:     "eu-west-1",
			wantEndpoint:   "https://bedrock-agent-runtime.eu-west-1.amazonaws.com",
			wantMaxResults: defaultMaxResults,
			wantTimeout:    defaultTimeout,
			wantToken:      "envtoken",
		},
		{
			name: "explicit custom endpoint and settings",
			settings: map[string]string{
				cfgAccessKeyID:     "AKIACUSTOM",
				cfgSecretAccessKey: "customsecret",
				cfgSessionToken:    "customtoken",
				cfgKnowledgeBaseID: "kb-custom",
				cfgRegion:          "ap-south-1",
				cfgMaxResults:      "10",
				cfgTimeout:         "12s",
				cfgEndpoint:        "https://kb.internal.example/",
			},
			wantRegion:     "ap-south-1",
			wantEndpoint:   "https://kb.internal.example/",
			wantMaxResults: 10,
			wantTimeout:    12 * time.Second,
			wantToken:      "customtoken",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			if err := s.Open(context.Background(), sdk.Config{Settings: tc.settings}); err != nil {
				t.Fatalf("Open() unexpected error: %v", err)
			}
			if s.cfg.region != tc.wantRegion {
				t.Fatalf("region = %q, want %q", s.cfg.region, tc.wantRegion)
			}
			if s.cfg.endpoint != tc.wantEndpoint {
				t.Fatalf("endpoint = %q, want %q", s.cfg.endpoint, tc.wantEndpoint)
			}
			if s.cfg.maxResults != tc.wantMaxResults {
				t.Fatalf("maxResults = %d, want %d", s.cfg.maxResults, tc.wantMaxResults)
			}
			if s.cfg.timeout != tc.wantTimeout {
				t.Fatalf("timeout = %v, want %v", s.cfg.timeout, tc.wantTimeout)
			}
			if s.cfg.token != tc.wantToken {
				t.Fatalf("token = %q, want %q", s.cfg.token, tc.wantToken)
			}
		})
	}
}

func TestSourceRefAndUniqueSourcesCoverage(t *testing.T) {
	makeS3 := func(uri string) retrieveResult {
		var r retrieveResult
		r.Location.Type = "S3"
		r.Location.S3Location = &struct {
			URI string `json:"uri"`
		}{URI: uri}
		return r
	}
	makeWeb := func(u string) retrieveResult {
		var r retrieveResult
		r.Location.Type = "WEB"
		r.Location.WebLocation = &struct {
			URL string `json:"url"`
		}{URL: u}
		return r
	}

	var nilS3 retrieveResult
	nilS3.Location.Type = "S3"

	var nilWeb retrieveResult
	nilWeb.Location.Type = "WEB"

	var unknownLoc retrieveResult
	unknownLoc.Location.Type = "SHAREPOINT"

	cases := []struct {
		name string
		in   retrieveResult
		want string
	}{
		{"s3 location", makeS3("s3://b/k"), "s3://b/k"},
		{"web location", makeWeb("https://docs.example/a"), "https://docs.example/a"},
		{"nil s3 pointer", nilS3, ""},
		{"nil web pointer", nilWeb, ""},
		{"unknown type", unknownLoc, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sourceRef(tc.in); got != tc.want {
				t.Fatalf("sourceRef() = %q, want %q", got, tc.want)
			}
		})
	}

	results := []retrieveResult{
		makeS3("s3://b/a"),
		makeWeb("https://docs.example/a"),
		makeS3("s3://b/a"),
		nilS3,
		unknownLoc,
	}
	got := uniqueSources(results)
	if len(got) != 2 || got[0] != "s3://b/a" || got[1] != "https://docs.example/a" {
		t.Fatalf("uniqueSources() = %v, want [s3://b/a https://docs.example/a]", got)
	}
	if countUniqueSources(results) != 2 {
		t.Fatalf("countUniqueSources() = %d, want 2", countUniqueSources(results))
	}
}

func TestHelpersCoverage(t *testing.T) {
	if got := firstNonEmpty("", "", "third", "fourth"); got != "third" {
		t.Fatalf("firstNonEmpty() = %q, want third", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty(empty) = %q, want empty", got)
	}
	h := hashStr("hello")
	if len(h) != 64 {
		t.Fatalf("hashStr() len = %d, want 64", len(h))
	}
	if h != hashStr("hello") {
		t.Fatal("hashStr() must be deterministic")
	}
}

func TestRetrieveErrorsAndSinkPropagationCoverage(t *testing.T) {
	t.Run("transport error emits health finding", func(t *testing.T) {
		s := New()
		err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			cfgAccessKeyID:     "AKIA",
			cfgSecretAccessKey: "SEC",
			cfgSessionToken:    "TOK",
			cfgKnowledgeBaseID: "kb-net",
			cfgEndpoint:        "https://kb.example/",
		}})
		if err != nil {
			t.Fatal(err)
		}
		var gotURL, gotToken string
		s.SetDoer(&rawDoer{fn: func(req *http.Request) (*http.Response, error) {
			gotURL = req.URL.String()
			gotToken = req.Header.Get("X-Amz-Security-Token")
			return nil, errors.New("dial timeout")
		}})

		sink := &fakeSink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather() error: %v", err)
		}
		if gotURL != "https://kb.example/knowledgebases/kb-net/retrieve" {
			t.Fatalf("URL = %q", gotURL)
		}
		if gotToken != "TOK" {
			t.Fatalf("X-Amz-Security-Token = %q, want TOK", gotToken)
		}
		if len(sink.observations) != 1 {
			t.Fatalf("expected 1 health finding, got %d", len(sink.observations))
		}
	})

	t.Run("invalid JSON response emits health finding", func(t *testing.T) {
		s := newTestSource(t, "kb-badjson", nil)
		s.SetDoer(&rawDoer{fn: func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("{invalid")),
				Header:     make(http.Header),
			}, nil
		}})
		sink := &fakeSink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather() error: %v", err)
		}
		f, ok := sink.observations[0].(model.FindingReport)
		if !ok || f.Kind != "health" {
			t.Fatalf("expected health finding, got %#v", sink.observations[0])
		}
	})

	t.Run("sink error on finding and on edge", func(t *testing.T) {
		body := `{"retrievalResults":[{"location":{"type":"WEB","webLocation":{"url":"https://docs.example/1"}}}]}`
		for _, failOn := range []int{1, 2} {
			s := newTestSource(t, "kb-sink", nil)
			s.SetDoer(&rawDoer{fn: func(_ *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewBufferString(body)),
					Header:     make(http.Header),
				}, nil
			}})
			if err := s.Gather(context.Background(), &failingSink{failOn: failOn}); err == nil {
				t.Fatalf("expected sink error when failing on emit #%d", failOn)
			}
		}
	})
}
