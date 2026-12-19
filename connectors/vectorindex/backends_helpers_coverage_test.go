// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package vectorindex

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCapNCoverage(t *testing.T) {
	tests := []struct {
		name string
		topK int
		want int
	}{
		{name: "negative defaults to 10", topK: -5, want: 10},
		{name: "zero defaults to 10", topK: 0, want: 10},
		{name: "within range preserved", topK: 25, want: 25},
		{name: "upper boundary preserved", topK: 1000, want: 1000},
		{name: "above upper boundary clamped", topK: 5000, want: 1000},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := capN(tc.topK); got != tc.want {
				t.Errorf("capN(%d) = %d, want %d", tc.topK, got, tc.want)
			}
		})
	}
}

func TestSafeIdentBoundariesCoverage(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{name: "single letter", in: "a", want: true},
		{name: "max length 48", in: "a" + strings.Repeat("b", 47), want: true},
		{name: "exceeds max length 49", in: "a" + strings.Repeat("b", 48), want: false},
		{name: "leading underscore rejected", in: "_abc", want: false},
		{name: "leading digit rejected", in: "0abc", want: false},
		{name: "uppercase and digits and underscore", in: "A_09_z", want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := safeIdent(tc.in); got != tc.want {
				t.Errorf("safeIdent(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestMilvusFilterAndEscapeCoverage(t *testing.T) {
	escapeTests := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain uuid", in: "chunk-1", want: "chunk-1"},
		{name: "double quote escaped", in: `a"b`, want: `a\"b`},
		{name: "backslash escaped", in: `a\b`, want: `a\\b`},
		{name: "backslash and quote escaped", in: `a\"b`, want: `a\\\"b`},
	}
	for _, tc := range escapeTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := milvusEscape(tc.in); got != tc.want {
				t.Errorf("milvusEscape(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	filterTests := []struct {
		name       string
		candidates []Candidate
		want       string
	}{
		{
			name:       "empty candidates",
			candidates: nil,
			want:       "id in []",
		},
		{
			name:       "multiple candidates with injection attempt",
			candidates: []Candidate{{ID: "c1"}, {ID: `c2" or 1==1`}},
			want:       `id in ["c1","c2\" or 1==1"]`,
		},
	}
	for _, tc := range filterTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := milvusIDFilter(tc.candidates); got != tc.want {
				t.Errorf("milvusIDFilter() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUnquoteIDAndMustJSONCoverage(t *testing.T) {
	idTests := []struct {
		name string
		raw  json.RawMessage
		want string
	}{
		{name: "quoted uuid string", raw: json.RawMessage(`"uuid-123"`), want: "uuid-123"},
		{name: "quoted string with escape", raw: json.RawMessage(`"a\"b"`), want: `a"b`},
		{name: "numeric id", raw: json.RawMessage(` 42 `), want: "42"},
		{name: "malformed quoted fallback strips quotes", raw: json.RawMessage(`"bad\escape"`), want: `bad\escape`},
		{name: "empty raw", raw: json.RawMessage(``), want: ""},
	}
	for _, tc := range idTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := unquoteID(tc.raw); got != tc.want {
				t.Errorf("unquoteID(%s) = %q, want %q", string(tc.raw), got, tc.want)
			}
		})
	}

	if got := mustJSON(map[string]any{"k": "v"}); got != `{"k":"v"}` {
		t.Errorf("mustJSON() = %q, want %q", got, `{"k":"v"}`)
	}
}

func TestOpenHTTPBackendsAndEmptyRankCoverage(t *testing.T) {
	tests := []struct {
		name      string
		kind      string
		namespace string
	}{
		{name: "qdrant default namespace", kind: "QDRANT", namespace: ""},
		{name: "pinecone custom namespace", kind: "pinecone", namespace: "tenant_a"},
		{name: "weaviate default namespace", kind: "Weaviate", namespace: DefaultNamespace},
		{name: "weaviate custom tenant namespace", kind: "weaviate", namespace: "tenant_b"},
		{name: "milvus default namespace", kind: "milvus", namespace: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b, err := Open(Config{
				Kind:      tc.kind,
				DSN:       "http://127.0.0.1:9999/",
				Namespace: tc.namespace,
			})
			if err != nil {
				t.Fatalf("Open(%q) unexpected error: %v", tc.kind, err)
			}
			got, err := b.Rank(t.Context(), []float32{1, 0}, nil, 5)
			if err != nil || got != nil {
				t.Errorf("Rank with empty candidates = (%v, %v), want (nil, nil)", got, err)
			}
			if err := b.Close(); err != nil {
				t.Errorf("Close() error: %v", err)
			}
		})
	}
}
