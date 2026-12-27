// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package vectorindex

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type p68VIDoer func(*http.Request) (*http.Response, error)

func (f p68VIDoer) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func p68VIResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestOpenValidationAndHelpersP68(t *testing.T) {
	if _, err := Open(Config{Kind: "qdrant", DSN: "http://qdrant:6333", Namespace: "1invalid"}); err == nil {
		t.Fatal("namespace starting with digit should fail")
	}
	if _, err := Open(Config{Kind: "qdrant", DSN: "http://qdrant:6333", Namespace: "bad-dash"}); err == nil {
		t.Fatal("namespace with dash should fail")
	}
	if _, err := Open(Config{Kind: "qdrant", DSN: "http://qdrant:6333", Namespace: "a" + strings.Repeat("b", 48)}); err == nil {
		t.Fatal("namespace longer than 48 chars should fail")
	}
	if _, err := Open(Config{Kind: "qdrant", DSN: "   "}); err == nil {
		t.Fatal("empty DSN should fail")
	}
	if _, err := Open(Config{Kind: "unknown", DSN: "http://example:1234"}); err == nil {
		t.Fatal("unknown backend kind should fail")
	}

	if capN(-5) != 10 || capN(0) != 10 || capN(42) != 42 || capN(5000) != 1000 {
		t.Fatalf("capN boundaries unexpected: %d %d %d %d", capN(-5), capN(0), capN(42), capN(5000))
	}
	if got := encodeVector([]float32{1, -0.5, 0.25}); got != "[1,-0.5,0.25]" {
		t.Fatalf("encodeVector = %q, want [1,-0.5,0.25]", got)
	}
	if _, err := vectorDim(nil, []Candidate{{ID: "c1", Vector: []float32{1}}}); err == nil {
		t.Fatal("empty query vector should fail vectorDim")
	}
	if _, err := vectorDim([]float32{1, 2}, []Candidate{{ID: "c1", Vector: []float32{1}}}); err == nil {
		t.Fatal("mismatched candidate dimension should fail vectorDim")
	}
	if d, err := vectorDim([]float32{1, 2}, []Candidate{{ID: "c1", Vector: []float32{3, 4}}}); err != nil || d != 2 {
		t.Fatalf("valid vectorDim = (%d, %v), want (2, nil)", d, err)
	}
}

func TestQdrantCollection409DimMismatchAndUnquoteIDP68(t *testing.T) {
	if got := unquoteID(json.RawMessage(`"chunk-1"`)); got != "chunk-1" {
		t.Fatalf("unquoteID string = %q", got)
	}
	if got := unquoteID(json.RawMessage(`12345`)); got != "12345" {
		t.Fatalf("unquoteID number = %q", got)
	}

	var upserts int
	b, err := Open(Config{
		Kind:      "qdrant",
		DSN:       "http://qdrant.local:6333/",
		Namespace: "docs_p68",
		APIKey:    "qd-secret-p68",
		Doer: p68VIDoer(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("api-key") != "qd-secret-p68" {
				t.Fatalf("missing api-key header: %q", req.Header.Get("api-key"))
			}
			switch {
			case req.Method == http.MethodPut && req.URL.Path == "/collections/docs_p68":
				return p68VIResp(409, `{"status":{"error":"already exists"}}`), nil
			case req.Method == http.MethodPost && req.URL.Path == "/collections/docs_p68/points":
				return p68VIResp(200, `{"result":[{"id":"c1"}]}`), nil
			case req.Method == http.MethodPut && req.URL.Path == "/collections/docs_p68/points":
				upserts++
				return p68VIResp(200, `{"status":"ok"}`), nil
			case req.Method == http.MethodPost && req.URL.Path == "/collections/docs_p68/points/search":
				return p68VIResp(200, `{"result":[{"id":"c1","score":0.98}]}`), nil
			default:
				return p68VIResp(404, `unexpected`), nil
			}
		}),
	})
	if err != nil {
		t.Fatalf("Open qdrant: %v", err)
	}

	// Empty candidates short-circuit without HTTP calls.
	if res, err := b.Rank(context.Background(), []float32{1, 0}, nil, 5); err != nil || res != nil {
		t.Fatalf("empty candidates Rank = (%v, %v)", res, err)
	}

	// Warm corpus (c1 already exists) skips upsert and tolerates 409 collection create.
	res, err := b.Rank(context.Background(), []float32{1, 0}, []Candidate{{ID: "c1", Vector: []float32{1, 0}}}, 5)
	if err != nil {
		t.Fatalf("Rank warm: %v", err)
	}
	if len(res) != 1 || res[0].ID != "c1" || upserts != 0 {
		t.Fatalf("Rank warm = %+v, upserts=%d", res, upserts)
	}

	// Second call with different dimension fails fast.
	if _, err := b.Rank(context.Background(), []float32{1, 0, 0}, []Candidate{{ID: "c1", Vector: []float32{1, 0, 0}}}, 5); err == nil || !strings.Contains(err.Error(), "built for dim 2, got 3") {
		t.Fatalf("dim mismatch err = %v", err)
	}
}

func TestPineconeNamespaceAndWarmSyncP68(t *testing.T) {
	var seenNamespaces []string
	var upsertedIDs []string
	b, err := Open(Config{
		Kind:      "pinecone",
		DSN:       "https://idx.example.pinecone.io",
		Namespace: "tenant_a",
		APIKey:    "pc-secret-p68",
		Doer: p68VIDoer(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Api-Key") != "pc-secret-p68" {
				t.Fatalf("Api-Key header = %q", req.Header.Get("Api-Key"))
			}
			var payload map[string]any
			if req.Body != nil {
				_ = json.NewDecoder(req.Body).Decode(&payload)
			}
			if ns, ok := payload["namespace"].(string); ok {
				seenNamespaces = append(seenNamespaces, ns)
			} else if ns := req.URL.Query().Get("namespace"); ns != "" {
				seenNamespaces = append(seenNamespaces, ns)
			}
			switch req.URL.Path {
			case "/vectors/fetch":
				return p68VIResp(200, `{"vectors":{"c1":{}}}`), nil
			case "/vectors/upsert":
				for _, v := range payload["vectors"].([]any) {
					m := v.(map[string]any)
					upsertedIDs = append(upsertedIDs, m["id"].(string))
				}
				return p68VIResp(200, `{"upsertedCount":1}`), nil
			case "/query":
				return p68VIResp(200, `{"matches":[{"id":"c2","score":0.91}]}`), nil
			default:
				return p68VIResp(500, `err echoing pc-secret-p68`), nil
			}
		}),
	})
	if err != nil {
		t.Fatalf("Open pinecone: %v", err)
	}

	scored, err := b.Rank(context.Background(), []float32{0.5, 0.5}, []Candidate{
		{ID: "c1", Vector: []float32{0.5, 0.5}},
		{ID: "c2", Vector: []float32{0.4, 0.6}},
	}, 3)
	if err != nil {
		t.Fatalf("pinecone Rank: %v", err)
	}
	if len(scored) != 1 || scored[0].ID != "c2" {
		t.Fatalf("scored = %+v", scored)
	}
	if len(upsertedIDs) != 1 || upsertedIDs[0] != "c2" {
		t.Fatalf("upsertedIDs = %v, want [c2]", upsertedIDs)
	}
	if len(seenNamespaces) != 3 {
		t.Fatalf("expected namespace on fetch/upsert/query, got %v", seenNamespaces)
	}

	// Verify error redaction on non-2xx.
	bErr, _ := Open(Config{
		Kind:   "pinecone",
		DSN:    "https://idx.example.pinecone.io",
		APIKey: "pc-secret-p68",
		Doer: p68VIDoer(func(*http.Request) (*http.Response, error) {
			return p68VIResp(401, `bad key pc-secret-p68`), nil
		}),
	})
	err = bErr.(*pinecone).call(context.Background(), http.MethodPost, "/query", map[string]any{}, nil)
	if err == nil || strings.Contains(err.Error(), "pc-secret-p68") {
		t.Fatalf("pinecone error leaked secret or was nil: %v", err)
	}
}

func TestMilvusFilterEscapingAndAPICodesP68(t *testing.T) {
	if got := milvusEscape(`a"b\c`); got != `a\"b\\c` {
		t.Fatalf("milvusEscape = %q", got)
	}
	filter := milvusIDFilter([]Candidate{{ID: "id-1"}, {ID: `id-"2"`}})
	if filter != `id in ["id-1","id-\"2\""]` {
		t.Fatalf("milvusIDFilter = %q", filter)
	}

	var searchCode int
	b, err := Open(Config{
		Kind:      "milvus",
		DSN:       "http://milvus.local:19530",
		Namespace: "col_p68",
		APIKey:    "mv-tok",
		Doer: p68VIDoer(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/v2/vectordb/collections/create":
				return p68VIResp(200, `{"code":65535,"message":"collection already exists"}`), nil
			case "/v2/vectordb/entities/get":
				return p68VIResp(200, `{"code":0,"data":[{"id":"c1"}]}`), nil
			case "/v2/vectordb/entities/search":
				if searchCode != 0 {
					return p68VIResp(200, `{"code":700,"message":"search failed"}`), nil
				}
				return p68VIResp(200, `{"code":0,"data":[{"id":"c1","distance":0.88}]}`), nil
			default:
				return p68VIResp(404, `not found`), nil
			}
		}),
	})
	if err != nil {
		t.Fatalf("Open milvus: %v", err)
	}

	scored, err := b.Rank(context.Background(), []float32{1, 2}, []Candidate{{ID: "c1", Vector: []float32{1, 2}}}, 2)
	if err != nil || len(scored) != 1 || scored[0].Score != 0.88 {
		t.Fatalf("milvus Rank = (%+v, %v)", scored, err)
	}

	searchCode = 700
	if _, err := b.Rank(context.Background(), []float32{1, 2}, []Candidate{{ID: "c1", Vector: []float32{1, 2}}}, 2); err == nil || !strings.Contains(err.Error(), "code 700") {
		t.Fatalf("milvus non-zero search code err = %v", err)
	}

	if _, err := b.Rank(context.Background(), []float32{1, 2, 3}, []Candidate{{ID: "c1", Vector: []float32{1, 2, 3}}}, 2); err == nil || !strings.Contains(err.Error(), "built for dim 2, got 3") {
		t.Fatalf("milvus dim mismatch err = %v", err)
	}
}

func TestConcurrentQdrantEnsureCollectionP68(t *testing.T) {
	var createCalls atomic.Int32
	b, err := Open(Config{
		Kind:      "qdrant",
		DSN:       "http://qdrant.local:6333",
		Namespace: "concurrent_p68",
		Doer: p68VIDoer(func(req *http.Request) (*http.Response, error) {
			switch {
			case req.Method == http.MethodPut && req.URL.Path == "/collections/concurrent_p68":
				createCalls.Add(1)
				return p68VIResp(200, `{"result":true}`), nil
			case req.Method == http.MethodPost && req.URL.Path == "/collections/concurrent_p68/points":
				return p68VIResp(200, `{"result":[{"id":"c1"}]}`), nil
			case req.Method == http.MethodPost && req.URL.Path == "/collections/concurrent_p68/points/search":
				return p68VIResp(200, `{"result":[{"id":"c1","score":1.0}]}`), nil
			default:
				return p68VIResp(404, `not found`), nil
			}
		}),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, rerr := b.Rank(context.Background(), []float32{1, 0}, []Candidate{{ID: "c1", Vector: []float32{1, 0}}}, 1)
			if rerr != nil {
				errs <- rerr
				return
			}
			if len(res) != 1 || res[0].ID != "c1" {
				errs <- context.DeadlineExceeded
			}
		}()
	}
	wg.Wait()
	close(errs)
	for rerr := range errs {
		t.Fatalf("concurrent Rank error: %v", rerr)
	}
	if got := createCalls.Load(); got != 1 {
		t.Fatalf("ensureCollection PUT called %d times, want 1", got)
	}
	if err := b.Close(); err != nil {
		t.Fatalf("Close 1: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatalf("Close 2: %v", err)
	}
}
