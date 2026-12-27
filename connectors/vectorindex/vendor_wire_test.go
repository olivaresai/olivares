// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package vectorindex

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// weaviateStandIn answers as Weaviate documents: GraphQL refuses a quoted key or
// operator (that is JSON), a multi-tenant collection refuses a Get that names no
// tenant, and an object written twice under one id is one object.
type weaviateStandIn struct {
	tenants map[string]bool
	objects map[string]string // id -> cid
	noID    int               // objects written without an id: each is a new one
	refuse  string            // when set, every object is refused with this message
}

var (
	quotedGraphQL = regexp.MustCompile(`"(path|operator|operands|valueText)"\s*:|operator:\s*"`)
	filterIDs     = regexp.MustCompile(`path: \["id"\], operator: Equal, valueText: "([0-9a-f-]{36})"`)
	getTenant     = regexp.MustCompile(`tenant: "([^"]+)"`)
)

func (h *weaviateStandIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	gqlError := func(msg string) { reply(map[string]any{"errors": []any{map[string]any{"message": msg}}}) }
	switch r.URL.Path {
	case "/v1/schema":
		reply(map[string]any{})
	case "/v1/schema/KnowledgeAnn/tenants":
		var in []struct{ Name string }
		_ = json.Unmarshal(raw, &in)
		for _, t := range in {
			h.tenants[t.Name] = true
		}
		reply(in)
	case "/v1/batch/objects":
		var in struct {
			Objects []struct {
				ID         string
				Properties struct{ Cid string }
			}
		}
		_ = json.Unmarshal(raw, &in)
		out := []any{}
		for _, o := range in.Objects {
			switch {
			case h.refuse != "":
				out = append(out, map[string]any{"result": map[string]any{
					"status": "FAILED", "errors": map[string]any{"error": []any{map[string]any{"message": h.refuse}}},
				}})
			case o.ID == "":
				h.noID++
			default:
				h.objects[o.ID] = o.Properties.Cid
			}
		}
		reply(out)
	case "/v1/graphql":
		var in struct{ Query string }
		_ = json.Unmarshal(raw, &in)
		if quotedGraphQL.MatchString(in.Query) {
			gqlError("Syntax Error GraphQL request: Expected Name, found String")
			return
		}
		if len(h.tenants) > 0 {
			m := getTenant.FindStringSubmatch(in.Query)
			if m == nil || !h.tenants[m[1]] {
				gqlError("class KnowledgeAnn has multi-tenancy enabled, but request was without tenant")
				return
			}
		}
		rows := []any{}
		for _, m := range filterIDs.FindAllStringSubmatch(in.Query, -1) {
			if cid, ok := h.objects[m[1]]; ok {
				rows = append(rows, map[string]any{"cid": cid, "_additional": map[string]any{"id": m[1], "distance": 0.25}})
			}
		}
		reply(map[string]any{"data": map[string]any{"Get": map[string]any{"KnowledgeAnn": rows}}})
	default:
		http.NotFound(w, r)
	}
}

func TestWeaviateSearchesAsDocumented(t *testing.T) {
	for _, namespace := range []string{"", "acme"} {
		t.Run("namespace="+namespace, func(t *testing.T) {
			h := &weaviateStandIn{tenants: map[string]bool{}, objects: map[string]string{}}
			srv := httptest.NewServer(h)
			defer srv.Close()
			b, err := Open(Config{Kind: "weaviate", DSN: srv.URL, Namespace: namespace, Doer: srv.Client()})
			if err != nil {
				t.Fatal(err)
			}
			cands := []Candidate{
				{ID: "0197f3a0-1111-7abc-8def-000000000001", Vector: []float32{1, 0}},
				{ID: "not-a-uuid", Vector: []float32{0, 1}},
			}
			for i := range 2 {
				got, err := b.Rank(context.Background(), []float32{1, 0}, cands, 5)
				if err != nil {
					t.Fatalf("Rank %d: %v", i, err)
				}
				if len(got) != 2 || got[0].ID != cands[0].ID || got[1].ID != cands[1].ID || got[0].Score != 0.75 {
					t.Fatalf("Rank %d = %+v, want both candidates by chunk id", i, got)
				}
			}
			if h.noID != 0 || len(h.objects) != 2 {
				t.Fatalf("stored %d objects with an id and %d without, want 2 and 0", len(h.objects), h.noID)
			}
			if (namespace != "") != h.tenants[namespace] {
				t.Fatalf("tenants = %v, want only the configured one", h.tenants)
			}
		})
	}
}

// A refused existence probe must stop the call: writing after it added every
// candidate again on each query.
func TestWeaviateWritesNothingAfterARefusedProbe(t *testing.T) {
	wrote := false
	w, _ := newWeaviate(t, func(_, path string, _ map[string]any) (int, any) {
		switch path {
		case "/v1/graphql":
			return 200, map[string]any{"errors": []any{map[string]any{"message": "no such class"}}}
		case "/v1/batch/objects":
			wrote = true
			return 200, []any{}
		}
		return 200, nil
	})
	_, err := w.Rank(context.Background(), []float32{1, 0}, []Candidate{{ID: "a", Vector: []float32{1, 0}}}, 1)
	if err == nil || !strings.Contains(err.Error(), "no such class") || wrote {
		t.Fatalf("err = %v, wrote = %v; want the refusal and no write", err, wrote)
	}
}

func TestWeaviateSaysWhenAVectorWasNotStored(t *testing.T) {
	h := &weaviateStandIn{tenants: map[string]bool{}, objects: map[string]string{}, refuse: "vector lengths don't match"}
	srv := httptest.NewServer(h)
	defer srv.Close()
	b, _ := Open(Config{Kind: "weaviate", DSN: srv.URL, Doer: srv.Client()})
	_, err := b.Rank(context.Background(), []float32{1, 0}, []Candidate{{ID: "a", Vector: []float32{1, 0}}}, 1)
	if err == nil || !strings.Contains(err.Error(), "vector lengths don't match") {
		t.Fatalf("err = %v, want Weaviate's reason", err)
	}
}

// Pinecone's fetch is GET /vectors/fetch?ids=…&ids=…; there is no POST.
func TestPineconeFetchesAsDocumented(t *testing.T) {
	stored := map[string]bool{}
	upserts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /vectors/fetch":
			ids := r.URL.Query()["ids"]
			if len(ids) == 0 || len(ids) > pineconeFetchBatch || r.URL.Query().Get("namespace") != "acme" {
				http.Error(w, "bad fetch", http.StatusBadRequest)
				return
			}
			got := map[string]any{}
			for _, id := range ids {
				if stored[id] {
					got[id] = map[string]any{"id": id}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"vectors": got})
		case "POST /vectors/upsert":
			var in struct {
				Vectors []struct{ ID string }
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			for _, v := range in.Vectors {
				stored[v.ID] = true
				upserts++
			}
			_, _ = io.WriteString(w, `{}`)
		case "POST /query":
			_, _ = io.WriteString(w, `{"matches":[{"id":"c0","score":0.9}]}`)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()
	b, err := Open(Config{Kind: "pinecone", DSN: srv.URL, Namespace: "acme", Doer: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	cands := make([]Candidate, pineconeFetchBatch+50)
	for i := range cands {
		cands[i] = Candidate{ID: "c" + strings.Repeat("x", i), Vector: []float32{1, 0}}
	}
	for i := range 2 {
		if _, err := b.Rank(context.Background(), []float32{1, 0}, cands, 1); err != nil {
			t.Fatalf("Rank %d: %v", i, err)
		}
	}
	if upserts != len(cands) {
		t.Fatalf("upserted %d vectors over two queries, want each of the %d once", upserts, len(cands))
	}
}
