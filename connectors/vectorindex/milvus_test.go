// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package vectorindex

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
)

func newMilvus(t *testing.T, fn func(method, path string, body map[string]any) (int, any)) (*milvus, *fakeDoer) {
	t.Helper()
	d := &fakeDoer{fn: fn}
	b, err := openMilvus(Config{Kind: "milvus", DSN: "http://milvus:19530", Namespace: DefaultNamespace, Timeout: defaultTimeout, Doer: d})
	if err != nil {
		t.Fatal(err)
	}
	return b.(*milvus), d
}

func TestMilvusRankHonorsCandidateSetAndMapsScores(t *testing.T) {
	m, d := newMilvus(t, func(method, path string, body map[string]any) (int, any) {
		switch {
		case method == http.MethodPost && path == "/v2/vectordb/collections/create":
			return http.StatusOK, map[string]any{"code": 0}
		case method == http.MethodPost && path == "/v2/vectordb/entities/get":
			return http.StatusOK, map[string]any{"code": 0, "data": []any{}}
		case method == http.MethodPost && path == "/v2/vectordb/entities/upsert":
			return http.StatusOK, map[string]any{"code": 0}
		case method == http.MethodPost && path == "/v2/vectordb/entities/search":
			return http.StatusOK, map[string]any{
				"code": 0,
				"data": []any{
					map[string]any{"id": "a", "distance": 0.98},
					map[string]any{"id": "c", "distance": 0.71},
				},
			}
		}
		t.Fatalf("unexpected %s %s", method, path)
		return 500, nil
	})

	cands := []Candidate{
		{ID: "a", Vector: []float32{1, 0, 0}},
		{ID: "b", Vector: []float32{0, 1, 0}},
		{ID: "c", Vector: []float32{0.9, 0.1, 0}},
	}
	got, err := m.Rank(context.Background(), []float32{1, 0, 0}, cands, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "c" {
		t.Fatalf("rank = %+v, want [a c]", got)
	}
	if got[0].Score != 0.98 {
		t.Fatalf("score not mapped through: %v", got[0].Score)
	}

	// Verify the search carried a governance filter restricting to candidate IDs.
	for i := len(d.reqs) - 1; i >= 0; i-- {
		if d.reqs[i].path == "/v2/vectordb/entities/search" {
			filter, ok := d.reqs[i].body["filter"].(string)
			if !ok || filter == "" {
				t.Fatal("search request carried no filter — governance candidate set not enforced")
			}
			if !strings.Contains(filter, `"a"`) || !strings.Contains(filter, `"b"`) || !strings.Contains(filter, `"c"`) {
				t.Fatalf("filter %q does not contain all candidate IDs", filter)
			}
			if !strings.HasPrefix(filter, "id in [") {
				t.Fatalf("filter %q does not start with 'id in ['", filter)
			}
			break
		}
	}
}

func TestMilvusRankUpsertsOnlyMissing(t *testing.T) {
	var upsertedCount int
	m, _ := newMilvus(t, func(method, path string, body map[string]any) (int, any) {
		switch path {
		case "/v2/vectordb/collections/create":
			return http.StatusOK, map[string]any{"code": 65535, "message": "collection already exists"}
		case "/v2/vectordb/entities/get":
			return http.StatusOK, map[string]any{
				"code": 0,
				"data": []any{map[string]any{"id": "a"}},
			}
		case "/v2/vectordb/entities/upsert":
			if data, ok := body["data"].([]any); ok {
				upsertedCount = len(data)
			}
			return http.StatusOK, map[string]any{"code": 0}
		case "/v2/vectordb/entities/search":
			return http.StatusOK, map[string]any{
				"code": 0,
				"data": []any{map[string]any{"id": "a", "distance": 1.0}},
			}
		}
		t.Fatalf("unexpected %s %s", method, path)
		return 500, nil
	})
	_, err := m.Rank(context.Background(), []float32{1, 0}, []Candidate{
		{ID: "a", Vector: []float32{1, 0}}, {ID: "b", Vector: []float32{0, 1}},
	}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if upsertedCount != 1 {
		t.Fatalf("upserted %d vectors, want 1 (only b — a already exists)", upsertedCount)
	}
}

func TestMilvusDenyClosedOnBackendError(t *testing.T) {
	m, _ := newMilvus(t, func(method, path string, _ map[string]any) (int, any) {
		switch path {
		case "/v2/vectordb/collections/create":
			return http.StatusOK, map[string]any{"code": 0}
		case "/v2/vectordb/entities/get":
			return http.StatusOK, map[string]any{"code": 0, "data": []any{}}
		case "/v2/vectordb/entities/upsert":
			return http.StatusOK, map[string]any{"code": 0}
		case "/v2/vectordb/entities/search":
			return http.StatusOK, map[string]any{"code": 1, "message": "internal error"}
		}
		return 200, nil
	})
	if _, err := m.Rank(context.Background(), []float32{1, 0}, []Candidate{{ID: "a", Vector: []float32{1, 0}}}, 5); err == nil {
		t.Fatal("a backend error must fail the rank (deny-closed), not return empty results")
	}
}

func TestMilvusEmptyCandidates(t *testing.T) {
	m, _ := newMilvus(t, func(_, _ string, _ map[string]any) (int, any) {
		t.Fatal("no API call expected for empty candidates")
		return 500, nil
	})
	got, err := m.Rank(context.Background(), []float32{1, 0}, nil, 5)
	if err != nil || got != nil {
		t.Fatalf("empty candidates should return nil, nil; got %+v, %v", got, err)
	}
}

func TestMilvusIDFilterEscaping(t *testing.T) {
	cands := []Candidate{
		{ID: `normal-id`},
		{ID: `id"with"quotes`},
		{ID: `id\with\backslash`},
	}
	got := milvusIDFilter(cands)
	want := `id in ["normal-id","id\"with\"quotes","id\\with\\backslash"]`
	if got != want {
		t.Fatalf("milvusIDFilter =\n  %s\nwant\n  %s", got, want)
	}
}

func TestMilvusDefaultAndInjectedClientHardening(t *testing.T) {
	b, err := openMilvus(Config{Kind: "milvus", DSN: "http://milvus:19530", Namespace: DefaultNamespace})
	if err != nil {
		t.Fatal(err)
	}
	m := b.(*milvus)
	hc, ok := m.doer.(*http.Client)
	if !ok || hc == http.DefaultClient {
		t.Fatalf("nil doer must build a dedicated *http.Client, got %T", m.doer)
	}
	if hc.Timeout != defaultTimeout || m.to != defaultTimeout {
		t.Fatalf("default timeouts = (%v, %v), want %v", hc.Timeout, m.to, defaultTimeout)
	}
	if hc.Transport == nil || hc.Transport == http.DefaultTransport {
		t.Fatal("milvus default client must use a dedicated hardened transport")
	}
	if defaultMilvusHTTPTransport.ResponseHeaderTimeout != 0 {
		t.Fatalf("milvus transport = %+v, want no wait shorter than the operator's OLIVARES_VECTOR_TIMEOUT", hc.Transport)
	}

	var attacked atomic.Bool
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attacked.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer attacker.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, attacker.URL+"/exfil", http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	b2, err := openMilvus(Config{Kind: "milvus", DSN: redirector.URL, Namespace: DefaultNamespace, APIKey: "milvus-secret", Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b2.Rank(context.Background(), []float32{1, 0}, []Candidate{{ID: "a", Vector: []float32{1, 0}}}, 5); err == nil {
		t.Error("milvus followed a cross-origin redirect without error")
	}
	if attacked.Load() {
		t.Fatal("milvus forwarded Bearer token to cross-origin redirect target")
	}

	injected := &http.Client{}
	b3, err := openMilvus(Config{Kind: "milvus", DSN: redirector.URL, Namespace: DefaultNamespace, Timeout: 7 * time.Second, Doer: injected})
	if err != nil {
		t.Fatal(err)
	}
	hc3 := b3.(*milvus).doer.(*http.Client)
	if hc3.Timeout != 7*time.Second {
		t.Fatalf("hardened injected timeout = %v, want 7s", hc3.Timeout)
	}
	if injected.Timeout != 0 || injected.CheckRedirect != nil || injected.Transport != nil {
		t.Fatal("caller's injected *http.Client was mutated")
	}
}

// ownDoer is a doer that is no *http.Client.
type ownDoer func(*http.Request) (*http.Response, error)

func (d ownDoer) Do(req *http.Request) (*http.Response, error) { return d(req) }

// The index is never sent a private key, whichever client it was opened with.
func TestMilvusRefusesAPrivateKeyWhicheverDoerItHas(t *testing.T) {
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(der)

	var received atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		received.Add(1)
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer server.Close()
	complete := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	for name, doer := range map[string]Doer{"none": nil, "a complete client": complete, "a doer of its own": ownDoer(complete.Do)} {
		open := func(apiKey string) *milvus {
			b, err := openMilvus(Config{Kind: "milvus", DSN: server.URL, Namespace: DefaultNamespace, APIKey: apiKey, Doer: doer})
			if err != nil {
				t.Fatal(err)
			}
			return b.(*milvus)
		}
		err := open(key).call(context.Background(), http.MethodPost, "/v2/vectordb/entities/get", struct{}{}, nil)
		if !errors.Is(err, keyguard.ErrPrivateKey) || strings.Contains(err.Error(), key[:16]) {
			t.Errorf("%s: a key as the API key = %v; want it refused, saying nothing of the key", name, err)
		}
		if received.Load() != 0 {
			t.Fatalf("%s: the index received %d requests that carry the key", name, received.Load())
		}
		if err := open("token").call(context.Background(), http.MethodPost, "/v2/vectordb/entities/get", struct{}{}, nil); err != nil {
			t.Errorf("%s: a token = %v; want it sent", name, err)
		}
		received.Store(0)
	}
}
