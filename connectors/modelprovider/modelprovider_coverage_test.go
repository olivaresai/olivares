// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package modelprovider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type covDoerFunc func(*http.Request) (*http.Response, error)

func (f covDoerFunc) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func covJSONResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestCovEmbeddingsClientConfigAndDefaults(t *testing.T) {
	var gotAuth string
	doer := covDoerFunc(func(req *http.Request) (*http.Response, error) {
		gotAuth = req.Header.Get("Authorization")
		return covJSONResponse(http.StatusOK, `{"data":[{"index":0,"embedding":[0.5,1.5]}],"model":"embed-v1"}`), nil
	})

	c := NewEmbeddingsClient(EmbeddingsConfig{
		BaseURL: "https://api.example.com",
		APIKey:  "test-api-key",
		Model:   "embed-v1",
		Dim:     2,
		Doer:    doer,
	})
	if c.Model() != "embed-v1" {
		t.Fatalf("Model() = %q, want %q", c.Model(), "embed-v1")
	}
	if c.Dim() != 2 {
		t.Fatalf("Dim() = %d, want 2", c.Dim())
	}

	vecs, err := c.Embed(context.Background(), []string{"hello"})
	if err != nil {
		t.Fatalf("Embed() unexpected error: %v", err)
	}
	if len(vecs) != 1 || len(vecs[0]) != 2 || vecs[0][0] != 0.5 || vecs[0][1] != 1.5 {
		t.Fatalf("Embed() = %v, want [[0.5 1.5]]", vecs)
	}
	if gotAuth != "Bearer test-api-key" {
		t.Fatalf("Authorization = %q, want %q", gotAuth, "Bearer test-api-key")
	}

	// Explicit AuthNone suppresses the Authorization header.
	gotAuth = "sentinel"
	cNone := NewEmbeddingsClient(EmbeddingsConfig{
		BaseURL: "https://local.example.com",
		APIKey:  "ignored-key",
		Model:   "local-embed",
		Scheme:  AuthNone,
		Doer:    doer,
	})
	if _, err := cNone.Embed(context.Background(), []string{"hello"}); err != nil {
		t.Fatalf("Embed(AuthNone) unexpected error: %v", err)
	}
	if gotAuth != "" {
		t.Fatalf("Authorization with AuthNone = %q, want empty", gotAuth)
	}
}

func TestCovEmbeddingsClientEmbedReorderingAndRequestBody(t *testing.T) {
	var gotPath string
	var gotPayload map[string]any
	doer := covDoerFunc(func(req *http.Request) (*http.Response, error) {
		gotPath = req.URL.Path
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		if err := json.Unmarshal(raw, &gotPayload); err != nil {
			t.Fatalf("unmarshal request body: %v", err)
		}
		// Return vectors out of input order to verify index reordering.
		return covJSONResponse(http.StatusOK, `{"data":[{"index":1,"embedding":[3.0,4.0]},{"index":0,"embedding":[1.0,2.0]}],"model":"embed-v2"}`), nil
	})

	c := NewEmbeddingsClient(EmbeddingsConfig{
		BaseURL: "https://api.example.com",
		APIKey:  "key",
		Model:   "embed-v2",
		Dim:     2,
		Doer:    doer,
	})
	vecs, err := c.Embed(context.Background(), []string{"first", "second"})
	if err != nil {
		t.Fatalf("Embed() unexpected error: %v", err)
	}
	if gotPath != "/v1/embeddings" {
		t.Fatalf("path = %q, want /v1/embeddings", gotPath)
	}
	if gotPayload["model"] != "embed-v2" {
		t.Fatalf("request model = %v, want embed-v2", gotPayload["model"])
	}
	if len(vecs) != 2 || vecs[0][0] != 1.0 || vecs[0][1] != 2.0 || vecs[1][0] != 3.0 || vecs[1][1] != 4.0 {
		t.Fatalf("reordered vectors = %v, want [[1 2] [3 4]]", vecs)
	}
}

func TestCovEmbeddingsClientEmbedEdgeCases(t *testing.T) {
	// Zero-value client fails cleanly.
	var unconfigured EmbeddingsClient
	if _, err := unconfigured.Embed(context.Background(), []string{"text"}); err == nil {
		t.Fatal("expected error for nil client, got nil")
	}

	// Empty input returns (nil, nil) without issuing an HTTP request.
	called := false
	c := NewEmbeddingsClient(EmbeddingsConfig{
		BaseURL: "https://api.example.com",
		Model:   "embed-v1",
		Dim:     0,
		Doer: covDoerFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			return covJSONResponse(http.StatusOK, `{"data":[{"index":0,"embedding":[1,2,3]}]}`), nil
		}),
	})
	vecs, err := c.Embed(context.Background(), nil)
	if err != nil || vecs != nil {
		t.Fatalf("Embed(nil) = (%v, %v), want (nil, nil)", vecs, err)
	}
	if called {
		t.Fatal("Doer should not be called for empty input")
	}

	// Dim == 0 accepts any returned dimension.
	vecs, err = c.Embed(context.Background(), []string{"one"})
	if err != nil {
		t.Fatalf("Embed with dim=0 error: %v", err)
	}
	if len(vecs) != 1 || len(vecs[0]) != 3 {
		t.Fatalf("Embed with dim=0 = %v, want 1 vector of length 3", vecs)
	}
}

func TestCovEmbeddingsClientEmbedValidationErrors(t *testing.T) {
	cases := []struct {
		name      string
		dim       int
		texts     []string
		respBody  string
		doerErr   error
		wantSubsq string
	}{
		{
			name:      "count_mismatch",
			dim:       2,
			texts:     []string{"a", "b"},
			respBody:  `{"data":[{"index":0,"embedding":[1,2]}]}`,
			wantSubsq: "returned 1 vectors for 2 inputs",
		},
		{
			name:      "negative_index",
			dim:       2,
			texts:     []string{"a"},
			respBody:  `{"data":[{"index":-1,"embedding":[1,2]}]}`,
			wantSubsq: "out of range",
		},
		{
			name:      "out_of_range_index",
			dim:       2,
			texts:     []string{"a"},
			respBody:  `{"data":[{"index":2,"embedding":[1,2]}]}`,
			wantSubsq: "out of range",
		},
		{
			name:      "duplicate_index",
			dim:       2,
			texts:     []string{"a", "b"},
			respBody:  `{"data":[{"index":0,"embedding":[1,2]},{"index":0,"embedding":[3,4]}]}`,
			wantSubsq: "duplicate embedding index",
		},
		{
			name:      "dim_mismatch",
			dim:       4,
			texts:     []string{"a"},
			respBody:  `{"data":[{"index":0,"embedding":[1,2]}]}`,
			wantSubsq: "embedding dim 2 != configured 4",
		},
		{
			name:      "transport_error",
			dim:       2,
			texts:     []string{"a"},
			doerErr:   errors.New("dial refused"),
			wantSubsq: "dial refused",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := NewEmbeddingsClient(EmbeddingsConfig{
				BaseURL: "https://api.example.com",
				Model:   "embed-test",
				Dim:     tc.dim,
				Doer: covDoerFunc(func(req *http.Request) (*http.Response, error) {
					if tc.doerErr != nil {
						return nil, tc.doerErr
					}
					return covJSONResponse(http.StatusOK, tc.respBody), nil
				}),
			})
			_, err := c.Embed(context.Background(), tc.texts)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSubsq)
			}
			if !strings.Contains(err.Error(), tc.wantSubsq) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantSubsq)
			}
		})
	}
}
