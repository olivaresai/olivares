// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package vectorindex

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type p37ErrDoer struct {
	err error
}

func (d p37ErrDoer) Do(*http.Request) (*http.Response, error) {
	return nil, d.err
}

func TestOpenValidationP37(t *testing.T) {
	cases := []struct {
		name    string
		cfg     Config
		wantErr string
	}{
		{
			name:    "missing_dsn",
			cfg:     Config{Kind: "qdrant", DSN: "   "},
			wantErr: "requires a DSN",
		},
		{
			name:    "unknown_kind",
			cfg:     Config{Kind: "chroma", DSN: "http://localhost:8000"},
			wantErr: "unknown backend",
		},
		{
			name:    "invalid_namespace_leading_digit",
			cfg:     Config{Kind: "qdrant", DSN: "http://localhost:6333", Namespace: "1bad"},
			wantErr: "invalid namespace",
		},
		{
			name:    "invalid_namespace_hyphen",
			cfg:     Config{Kind: "qdrant", DSN: "http://localhost:6333", Namespace: "bad-ns"},
			wantErr: "invalid namespace",
		},
		{
			name:    "invalid_namespace_too_long",
			cfg:     Config{Kind: "qdrant", DSN: "http://localhost:6333", Namespace: "a" + strings.Repeat("b", 48)},
			wantErr: "invalid namespace",
		},
		{
			name:    "pgvector_bad_dsn",
			cfg:     Config{Kind: "pgvector", DSN: "://not-a-valid-dsn"},
			wantErr: "pgvector pool",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := Open(tc.cfg)
			if err == nil {
				_ = b.Close()
				t.Fatalf("Open(%+v) = nil error, want substring %q", tc.cfg, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Open(%+v) error = %q, want substring %q", tc.cfg, err.Error(), tc.wantErr)
			}
		})
	}

	// Valid trimmed kind and default namespace / timeout.
	for _, kind := range []string{" QDRANT ", "Pinecone", " weaviate", "MILVUS "} {
		b, err := Open(Config{Kind: kind, DSN: "http://127.0.0.1:9999/"})
		if err != nil {
			t.Fatalf("Open(%q) unexpected error: %v", kind, err)
		}
		if err := b.Close(); err != nil {
			t.Fatalf("Close(%q) unexpected error: %v", kind, err)
		}
	}
}

func TestHelpersP37(t *testing.T) {
	t.Run("safeIdent", func(t *testing.T) {
		cases := []struct {
			in   string
			want bool
		}{
			{"", false},
			{"a", true},
			{"Z", true},
			{"knowledge_ann", true},
			{"A1_b2", true},
			{"_leading", false},
			{"9leading", false},
			{"has space", false},
			{"has-dash", false},
			{"a" + strings.Repeat("x", 47), true},
			{"a" + strings.Repeat("x", 48), false},
		}
		for _, tc := range cases {
			if got := safeIdent(tc.in); got != tc.want {
				t.Errorf("safeIdent(%q) = %v, want %v", tc.in, got, tc.want)
			}
		}
	})

	t.Run("capN", func(t *testing.T) {
		cases := []struct {
			in   int
			want int
		}{
			{-5, 10},
			{0, 10},
			{1, 1},
			{42, 42},
			{1000, 1000},
			{5000, 1000},
		}
		for _, tc := range cases {
			if got := capN(tc.in); got != tc.want {
				t.Errorf("capN(%d) = %d, want %d", tc.in, got, tc.want)
			}
		}
	})

	t.Run("encodeVector", func(t *testing.T) {
		if got := encodeVector(nil); got != "[]" {
			t.Errorf("encodeVector(nil) = %q, want []", got)
		}
		if got := encodeVector([]float32{1, -0.5, 2.25}); got != "[1,-0.5,2.25]" {
			t.Errorf("encodeVector = %q, want [1,-0.5,2.25]", got)
		}
	})

	t.Run("vectorDim", func(t *testing.T) {
		if _, err := vectorDim(nil, nil); err == nil {
			t.Fatal("vectorDim(nil, nil) = nil, want error")
		}
		d, err := vectorDim([]float32{1, 2, 3}, nil)
		if err != nil || d != 3 {
			t.Fatalf("vectorDim(3, nil) = (%d, %v), want (3, nil)", d, err)
		}
		_, err = vectorDim([]float32{1, 2}, []Candidate{{ID: "c1", Vector: []float32{1, 2, 3}}})
		if err == nil || !strings.Contains(err.Error(), "c1") {
			t.Fatalf("vectorDim mismatch = %v, want error mentioning c1", err)
		}
	})

	t.Run("unquoteID", func(t *testing.T) {
		cases := []struct {
			raw  json.RawMessage
			want string
		}{
			{json.RawMessage(`"chunk-1"`), "chunk-1"},
			{json.RawMessage(` "chunk\"2" `), `chunk"2`},
			{json.RawMessage(`12345`), "12345"},
			{json.RawMessage(`"bad\escape"`), `bad\escape`},
		}
		for _, tc := range cases {
			if got := unquoteID(tc.raw); got != tc.want {
				t.Errorf("unquoteID(%s) = %q, want %q", string(tc.raw), got, tc.want)
			}
		}
	})

	t.Run("milvusEscapeAndFilter", func(t *testing.T) {
		if got := milvusEscape(`a\"b`); got != `a\\\"b` {
			t.Errorf("milvusEscape = %q, want %q", got, `a\\\"b`)
		}
		got := milvusIDFilter([]Candidate{{ID: "id1"}, {ID: `id"2`}})
		want := `id in ["id1","id\"2"]`
		if got != want {
			t.Errorf("milvusIDFilter = %q, want %q", got, want)
		}
	})

	t.Run("mustJSON", func(t *testing.T) {
		if got := mustJSON(map[string]int{"a": 1}); got != `{"a":1}` {
			t.Errorf("mustJSON = %q, want {\"a\":1}", got)
		}
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("mustJSON(chan) did not panic")
			}
		}()
		_ = mustJSON(make(chan int))
	})
}

func TestPgBackendEarlyGuardsP37(t *testing.T) {
	b := &pgBackend{tbl: "knowledge_ann", to: time.Second}
	if err := b.Close(); err != nil {
		t.Fatalf("Close with nil pool: %v", err)
	}
	res, err := b.Rank(context.Background(), []float32{1, 0}, nil, 5)
	if err != nil || res != nil {
		t.Fatalf("Rank(empty candidates) = (%v, %v), want (nil, nil)", res, err)
	}
	_, err = b.Rank(context.Background(), []float32{1, 0}, []Candidate{{ID: "c1", Vector: []float32{1}}}, 5)
	if err == nil || !strings.Contains(err.Error(), "dimension") {
		t.Fatalf("Rank(dim mismatch) = %v, want dimension error", err)
	}
}

func TestPineconeLifecycleAndErrorsP37(t *testing.T) {
	var fetchCalls, upsertCalls, queryCalls int
	var gotNS string
	var gotAPIKey string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAPIKey = r.Header.Get("Api-Key")
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if ns, ok := payload["namespace"].(string); ok {
			gotNS = ns
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/vectors/fetch":
			fetchCalls++
			if fetchCalls == 1 {
				_, _ = io.WriteString(w, `{"vectors":{"c1":{}}}`)
			} else {
				_, _ = io.WriteString(w, `{"vectors":{"c1":{},"c2":{}}}`)
			}
		case "/vectors/upsert":
			upsertCalls++
			_, _ = io.WriteString(w, `{"upsertedCount":1}`)
		case "/query":
			queryCalls++
			_, _ = io.WriteString(w, `{"matches":[{"id":"c2","score":0.95},{"id":"c1","score":0.5}]}`)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	b, err := Open(Config{
		Kind:      "pinecone",
		DSN:       srv.URL,
		Namespace: "tenant_alpha",
		APIKey:    "pc-secret-xyz",
		Doer:      srv.Client(),
	})
	if err != nil {
		t.Fatalf("Open pinecone: %v", err)
	}
	defer func() { _ = b.Close() }()

	cands := []Candidate{
		{ID: "c1", Vector: []float32{1, 0}},
		{ID: "c2", Vector: []float32{0, 1}},
	}
	got, err := b.Rank(context.Background(), []float32{0, 1}, cands, 2)
	if err != nil {
		t.Fatalf("Rank #1: %v", err)
	}
	if len(got) != 2 || got[0].ID != "c2" || got[0].Score != 0.95 {
		t.Fatalf("Rank #1 = %+v", got)
	}
	if gotAPIKey != "pc-secret-xyz" || gotNS != "tenant_alpha" {
		t.Fatalf("header/namespace mismatch: apiKey=%q ns=%q", gotAPIKey, gotNS)
	}
	if fetchCalls != 1 || upsertCalls != 1 || queryCalls != 1 {
		t.Fatalf("calls after #1: fetch=%d upsert=%d query=%d", fetchCalls, upsertCalls, queryCalls)
	}

	// Second call: all candidates already present -> no upsert.
	if _, err := b.Rank(context.Background(), []float32{0, 1}, cands, 0); err != nil {
		t.Fatalf("Rank #2: %v", err)
	}
	if upsertCalls != 1 {
		t.Fatalf("expected warm corpus to skip upsert, got upsertCalls=%d", upsertCalls)
	}

	// Empty candidates returns nil, nil.
	if res, err := b.Rank(context.Background(), []float32{0, 1}, nil, 5); err != nil || res != nil {
		t.Fatalf("Rank empty = (%v, %v), want (nil, nil)", res, err)
	}

	// Transport error and HTTP error redaction.
	errBackend, _ := Open(Config{Kind: "pinecone", DSN: srv.URL, Doer: p37ErrDoer{err: errors.New("dial boom")}})
	if _, err := errBackend.Rank(context.Background(), []float32{1}, []Candidate{{ID: "c1", Vector: []float32{1}}}, 1); err == nil || !strings.Contains(err.Error(), "dial boom") {
		t.Fatalf("expected transport error, got %v", err)
	}

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "invalid key pc-secret-999")
	}))
	defer errSrv.Close()
	bErr, _ := Open(Config{Kind: "pinecone", DSN: errSrv.URL, APIKey: "pc-secret-999", Doer: errSrv.Client()})
	_, err = bErr.Rank(context.Background(), []float32{1}, []Candidate{{ID: "c1", Vector: []float32{1}}}, 1)
	if err == nil || !strings.Contains(err.Error(), "status 401") || strings.Contains(err.Error(), "pc-secret-999") {
		t.Fatalf("expected redacted 401 error, got %v", err)
	}
}

func TestQdrantLifecycleAndErrorsP37(t *testing.T) {
	var createCalls, upsertCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("api-key") != "qd-key-1" {
			http.Error(w, "missing api-key", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/collections/knowledge_ann":
			createCalls++
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"status":{"error":"already exists"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/collections/knowledge_ann/points":
			_, _ = io.WriteString(w, `{"result":[{"id":"c1"}]}`)
		case r.Method == http.MethodPut && r.URL.Path == "/collections/knowledge_ann/points":
			upsertCalls++
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/collections/knowledge_ann/points/search":
			_, _ = io.WriteString(w, `{"result":[{"id":42,"score":0.88},{"id":"c1","score":0.77}]}`)
		default:
			http.Error(w, "unexpected", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	b, err := Open(Config{Kind: "qdrant", DSN: srv.URL, APIKey: "qd-key-1", Doer: srv.Client()})
	if err != nil {
		t.Fatalf("Open qdrant: %v", err)
	}
	cands := []Candidate{
		{ID: "c1", Vector: []float32{1, 0}},
		{ID: "42", Vector: []float32{0, 1}},
	}
	got, err := b.Rank(context.Background(), []float32{0, 1}, cands, 2)
	if err != nil {
		t.Fatalf("Rank: %v", err)
	}
	if len(got) != 2 || got[0].ID != "42" || got[1].ID != "c1" {
		t.Fatalf("Rank = %+v", got)
	}
	if createCalls != 1 || upsertCalls != 1 {
		t.Fatalf("calls: create=%d upsert=%d", createCalls, upsertCalls)
	}

	// Second call with different dimension must fail in ensureCollection.
	_, err = b.Rank(context.Background(), []float32{1, 0, 0}, []Candidate{{ID: "c3", Vector: []float32{1, 0, 0}}}, 1)
	if err == nil || !strings.Contains(err.Error(), "built for dim 2, got 3") {
		t.Fatalf("expected dim mismatch error, got %v", err)
	}

	// Decode error path.
	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			_, _ = io.WriteString(w, `{}`)
			return
		}
		_, _ = io.WriteString(w, `{not-json`)
	}))
	defer badJSON.Close()
	bBad, _ := Open(Config{Kind: "qdrant", DSN: badJSON.URL, Doer: badJSON.Client()})
	if _, err := bBad.Rank(context.Background(), []float32{1}, []Candidate{{ID: "c1", Vector: []float32{1}}}, 1); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("expected decode error, got %v", err)
	}
}

func TestMilvusLifecycleAndErrorsP37(t *testing.T) {
	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer milvus-tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v2/vectordb/collections/create":
			if mode == "create_err" {
				_, _ = io.WriteString(w, `{"code":500,"message":"quota exceeded"}`)
				return
			}
			_, _ = io.WriteString(w, `{"code":65535,"message":"collection already exists"}`)
		case "/v2/vectordb/entities/get":
			_, _ = io.WriteString(w, `{"code":0,"data":[{"id":"c1"}]}`)
		case "/v2/vectordb/entities/upsert":
			if mode == "upsert_err" {
				_, _ = io.WriteString(w, `{"code":101,"message":"upsert failed"}`)
				return
			}
			_, _ = io.WriteString(w, `{"code":0}`)
		case "/v2/vectordb/entities/search":
			if mode == "search_err" {
				_, _ = io.WriteString(w, `{"code":102,"message":"search failed"}`)
				return
			}
			_, _ = io.WriteString(w, `{"code":0,"data":[{"id":"c2","distance":0.91}]}`)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cands := []Candidate{
		{ID: "c1", Vector: []float32{1, 0}},
		{ID: "c2", Vector: []float32{0, 1}},
	}

	b, err := Open(Config{Kind: "milvus", DSN: srv.URL, APIKey: "milvus-tok", Doer: srv.Client()})
	if err != nil {
		t.Fatalf("Open milvus: %v", err)
	}
	got, err := b.Rank(context.Background(), []float32{0, 1}, cands, 2)
	if err != nil || len(got) != 1 || got[0].ID != "c2" {
		t.Fatalf("Rank milvus = (%+v, %v)", got, err)
	}

	// Dimension mismatch on ready collection.
	if _, err := b.Rank(context.Background(), []float32{1}, []Candidate{{ID: "c1", Vector: []float32{1}}}, 1); err == nil || !strings.Contains(err.Error(), "built for dim 2, got 1") {
		t.Fatalf("expected dim mismatch, got %v", err)
	}

	// Non-zero code errors.
	for _, tc := range []struct {
		mode string
		want string
	}{
		{"create_err", "create collection: code 500"},
		{"upsert_err", "upsert: code 101"},
		{"search_err", "search: code 102"},
	} {
		mode = tc.mode
		b2, _ := Open(Config{Kind: "milvus", DSN: srv.URL, APIKey: "milvus-tok", Doer: srv.Client()})
		_, err := b2.Rank(context.Background(), []float32{0, 1}, cands, 2)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("mode %s: err = %v, want %q", tc.mode, err, tc.want)
		}
	}
}

func TestWeaviateLifecycleAndErrorsP37(t *testing.T) {
	var gqlCalls int
	var gotTenant string
	var gotSchemaMT bool
	var returnGQLErr bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTenant = r.Header.Get("X-Weaviate-Tenant")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/schema":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			_, gotSchemaMT = body["multiTenancyConfig"]
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"error":[{"message":"already exists"}]}`)
		case "/v1/graphql":
			gqlCalls++
			if returnGQLErr {
				_, _ = io.WriteString(w, `{"errors":[{"message":"bad where filter"}]}`)
				return
			}
			if gqlCalls%2 == 1 {
				// syncMissing probe
				_, _ = io.WriteString(w, `{"data":{"Get":{"KnowledgeAnn":[]}}}`)
				return
			}
			// nearVector search (distance 0.2 -> similarity 0.8)
			_, _ = io.WriteString(w, `{"data":{"Get":{"KnowledgeAnn":[{"cid":"c1","_additional":{"id":"u1","distance":0.2}}]}}}`)
		case "/v1/batch/objects":
			_, _ = io.WriteString(w, `[]`)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	b, err := Open(Config{
		Kind:      "weaviate",
		DSN:       srv.URL,
		Namespace: "tenant_blue",
		APIKey:    "wv-key-1",
		Doer:      srv.Client(),
	})
	if err != nil {
		t.Fatalf("Open weaviate: %v", err)
	}

	// Single candidate exercises single-condition where filter (not Or).
	got, err := b.Rank(context.Background(), []float32{1, 0}, []Candidate{{ID: "c1", Vector: []float32{1, 0}}}, 1)
	if err != nil {
		t.Fatalf("Rank single: %v", err)
	}
	if len(got) != 1 || got[0].ID != "c1" || math.Abs(got[0].Score-0.8) > 1e-9 {
		t.Fatalf("Rank single = %+v", got)
	}
	if gotTenant != "tenant_blue" || !gotSchemaMT {
		t.Fatalf("multi-tenancy mismatch: tenant=%q schemaMT=%v", gotTenant, gotSchemaMT)
	}

	// Multiple candidates exercises Or filter; dim mismatch fails.
	if _, err := b.Rank(context.Background(), []float32{1}, []Candidate{{ID: "c1", Vector: []float32{1}}}, 1); err == nil || !strings.Contains(err.Error(), "built for dim 2, got 1") {
		t.Fatalf("expected dim mismatch, got %v", err)
	}

	// GraphQL error returned by search.
	gqlCalls = 1 // next call is search after probe
	b2, _ := Open(Config{Kind: "weaviate", DSN: srv.URL, Doer: srv.Client()})
	returnGQLErr = false
	// Warm up schema, then trigger GraphQL error on search via a dedicated server.
	gqlErrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/schema":
			_, _ = io.WriteString(w, `{}`)
		case "/v1/graphql":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if strings.Contains(body["query"], "nearVector") {
				_, _ = io.WriteString(w, `{"errors":[{"message":"syntax boom"}]}`)
				return
			}
			_, _ = io.WriteString(w, `{"data":{"Get":{"KnowledgeAnn":[{"cid":"c1"},{"cid":"c2"}]}}}`)
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	defer gqlErrSrv.Close()
	_ = b2.Close()
	b3, _ := Open(Config{Kind: "weaviate", DSN: gqlErrSrv.URL, Doer: gqlErrSrv.Client()})
	_, err = b3.Rank(context.Background(), []float32{1, 0}, []Candidate{
		{ID: "c1", Vector: []float32{1, 0}},
		{ID: "c2", Vector: []float32{0, 1}},
	}, 2)
	if err == nil || !strings.Contains(err.Error(), "syntax boom") {
		t.Fatalf("expected GraphQL error, got %v", err)
	}
}
