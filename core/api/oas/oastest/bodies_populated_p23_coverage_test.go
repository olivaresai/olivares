// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package oastest

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
)

type p23SampleItem struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
}

type p23SamplePayload struct {
	Name       string            `json:"name"`
	Optional   string            `json:"optional,omitempty"`
	Active     bool              `json:"active"`
	Count      int64             `json:"count"`
	Unsigned   uint32            `json:"unsigned"`
	Ratio      float64           `json:"ratio"`
	Ptr        *int              `json:"ptr,omitempty"`
	Tags       []string          `json:"tags"`
	RawBytes   []byte            `json:"raw_bytes"`
	RawJSON    json.RawMessage   `json:"raw_json"`
	Fixed      [2]int            `json:"fixed"`
	Meta       map[string]string `json:"meta"`
	CreatedAt  time.Time         `json:"created_at"`
	Dynamic    any               `json:"dynamic"`
	Items      []p23SampleItem   `json:"items"`
	unexported string
}

type p23PagePayload struct {
	Items api.JSONArray[p23SampleItem] `json:"items"`
	Total int                          `json:"total"`
}

type p23RecursiveNode struct {
	ID   string            `json:"id"`
	Next *p23RecursiveNode `json:"next,omitempty"`
}

type p23AltA struct {
	Kind string `json:"kind"`
	Code int    `json:"code"`
}

type p23AltB struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

func p23JSONResponse(schema map[string]any) map[string]any {
	return map[string]any{
		"content": map[string]any{
			"application/json": map[string]any{
				"schema": schema,
			},
		},
	}
}

func TestSuccessStatusesP23(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		doc  api.ModuleOperationDocumentation
		want []string
	}{
		{
			name: "empty doc defaults to 200",
			doc:  api.ModuleOperationDocumentation{},
			want: []string{"200"},
		},
		{
			name: "filters and sorts 2xx from Responses",
			doc: api.ModuleOperationDocumentation{
				Responses: map[string]any{
					"400": map[string]any{},
					"204": map[string]any{},
					"201": map[string]any{},
					"500": map[string]any{},
					"200": map[string]any{},
				},
			},
			want: []string{"200", "201", "204"},
		},
		{
			name: "falls back to SuccessResponses when Responses is nil",
			doc: api.ModuleOperationDocumentation{
				SuccessResponses: map[string]any{
					"202": map[string]any{},
					"200": map[string]any{},
				},
			},
			want: []string{"200", "202"},
		},
		{
			name: "Responses takes precedence over SuccessResponses",
			doc: api.ModuleOperationDocumentation{
				Responses: map[string]any{
					"201": map[string]any{},
				},
				SuccessResponses: map[string]any{
					"200": map[string]any{},
				},
			},
			want: []string{"201"},
		},
		{
			name: "non-2xx responses yield empty list",
			doc: api.ModuleOperationDocumentation{
				Responses: map[string]any{
					"404": map[string]any{},
					"503": map[string]any{},
				},
			},
			want: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := SuccessStatuses(tc.doc)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("SuccessStatuses() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBodyP23(t *testing.T) {
	t.Parallel()

	wantSchema := map[string]any{
		"type":       "object",
		"properties": map[string]any{"id": map[string]any{"type": "string"}},
	}

	t.Run("extracts schema from Responses", func(t *testing.T) {
		t.Parallel()
		doc := api.ModuleOperationDocumentation{
			Responses: map[string]any{"201": p23JSONResponse(wantSchema)},
		}
		got := Body(doc, "201")
		if !reflect.DeepEqual(got, wantSchema) {
			t.Fatalf("Body() = %#v, want %#v", got, wantSchema)
		}
	})

	t.Run("falls back to SuccessResponses", func(t *testing.T) {
		t.Parallel()
		doc := api.ModuleOperationDocumentation{
			SuccessResponses: map[string]any{"200": p23JSONResponse(wantSchema)},
		}
		got := Body(doc, "200")
		if !reflect.DeepEqual(got, wantSchema) {
			t.Fatalf("Body() = %#v, want %#v", got, wantSchema)
		}
	})

	t.Run("generic 200 has no content", func(t *testing.T) {
		t.Parallel()
		got := Body(api.ModuleOperationDocumentation{}, "200")
		if HasContent(got) {
			t.Fatalf("generic 200 schema %#v should have no content", got)
		}
	})

	t.Run("missing status or malformed nesting returns nil", func(t *testing.T) {
		t.Parallel()
		doc := api.ModuleOperationDocumentation{
			Responses: map[string]any{
				"204": map[string]any{"description": "no content"},
				"200": "not-a-map",
			},
		}
		if got := Body(doc, "204"); got != nil {
			t.Fatalf("Body(204) = %#v, want nil", got)
		}
		if got := Body(doc, "200"); got != nil {
			t.Fatalf("Body(200) = %#v, want nil", got)
		}
		if got := Body(doc, "201"); got != nil {
			t.Fatalf("Body(201) = %#v, want nil", got)
		}
	})
}

func TestHasContentP23(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		schema map[string]any
		want   bool
	}{
		{name: "nil schema", schema: nil, want: false},
		{name: "empty object", schema: map[string]any{"type": "object"}, want: false},
		{name: "empty properties", schema: map[string]any{"properties": map[string]any{}}, want: false},
		{
			name:   "non-empty properties",
			schema: map[string]any{"properties": map[string]any{"id": map[string]any{"type": "string"}}},
			want:   true,
		},
		{
			name:   "empty anyOf",
			schema: map[string]any{"anyOf": []any{}},
			want:   false,
		},
		{
			name: "anyOf with all populated alternatives",
			schema: map[string]any{
				"anyOf": []any{
					map[string]any{"properties": map[string]any{"a": map[string]any{"type": "string"}}},
					map[string]any{"properties": map[string]any{"b": map[string]any{"type": "integer"}}},
				},
			},
			want: true,
		},
		{
			name: "anyOf with one empty alternative",
			schema: map[string]any{
				"anyOf": []any{
					map[string]any{"properties": map[string]any{"a": map[string]any{"type": "string"}}},
					map[string]any{"type": "object"},
				},
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := HasContent(tc.schema); got != tc.want {
				t.Fatalf("HasContent() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPopulatedAndKeysP23(t *testing.T) {
	t.Parallel()

	v := Populated(reflect.TypeFor[p23SamplePayload]()).Interface().(p23SamplePayload)
	if v.Name != "x" || v.Optional != "x" || !v.Active || v.Count != 1 || v.Unsigned != 1 || v.Ratio != 1 {
		t.Fatalf("unexpected scalar values in populated payload: %+v", v)
	}
	if v.Ptr == nil || *v.Ptr != 1 {
		t.Fatalf("expected non-nil pointer with value 1, got %v", v.Ptr)
	}
	if len(v.Tags) != 1 || v.Tags[0] != "x" {
		t.Fatalf("unexpected slice value: %v", v.Tags)
	}
	if string(v.RawBytes) != `"x"` || string(v.RawJSON) != `"x"` {
		t.Fatalf("unexpected byte slice values: %q %q", v.RawBytes, v.RawJSON)
	}
	if v.Fixed != [2]int{1, 1} {
		t.Fatalf("unexpected fixed array: %v", v.Fixed)
	}
	if v.Meta["x"] != "x" {
		t.Fatalf("unexpected map value: %v", v.Meta)
	}
	if !v.CreatedAt.Equal(populatedTime) {
		t.Fatalf("CreatedAt = %v, want %v", v.CreatedAt, populatedTime)
	}
	if v.Dynamic != "x" {
		t.Fatalf("Dynamic = %v, want x", v.Dynamic)
	}
	if v.unexported != "" {
		t.Fatalf("unexported field must remain zero, got %q", v.unexported)
	}

	// Self-recursive struct terminates cleanly at populatedDepth.
	rec := Populated(reflect.TypeFor[p23RecursiveNode]()).Interface().(p23RecursiveNode)
	depth := 0
	for cur := &rec; cur != nil; cur = cur.Next {
		depth++
		if depth > populatedDepth+2 {
			t.Fatalf("recursive population did not terminate within expected depth")
		}
	}

	written := WrittenKeys(t, reflect.TypeFor[p23SampleItem]())
	if !slices.Equal(written, []string{"id", "label"}) {
		t.Fatalf("WrittenKeys() = %v, want [id label]", written)
	}

	always := AlwaysWrittenKeys(t, reflect.TypeFor[p23SampleItem]())
	if !slices.Equal(always, []string{"id"}) {
		t.Fatalf("AlwaysWrittenKeys() = %v, want [id]", always)
	}

	rowKeys := WrittenRowKeys(t, reflect.TypeFor[p23PagePayload]())
	if !slices.Equal(rowKeys, []string{"id", "label"}) {
		t.Fatalf("WrittenRowKeys() = %v, want [id label]", rowKeys)
	}
}

func TestUnpublishedKeysP23(t *testing.T) {
	t.Parallel()

	t.Run("detects missing top-level and row keys", func(t *testing.T) {
		t.Parallel()
		schema := map[string]any{
			"properties": map[string]any{
				"items": map[string]any{
					"items": map[string]any{
						"properties": map[string]any{
							"id": map[string]any{"type": "string"},
						},
					},
				},
			},
		}
		got := UnpublishedKeys(t, schema, reflect.TypeFor[p23PagePayload]())
		want := []string{"items[].label", "total"}
		if !slices.Equal(got, want) {
			t.Fatalf("UnpublishedKeys() = %v, want %v", got, want)
		}
	})

	t.Run("returns empty when all keys are published", func(t *testing.T) {
		t.Parallel()
		schema := map[string]any{
			"properties": map[string]any{
				"id":    map[string]any{"type": "string"},
				"label": map[string]any{"type": "string"},
			},
		}
		if got := UnpublishedKeys(t, schema, reflect.TypeFor[p23SampleItem]()); len(got) != 0 {
			t.Fatalf("UnpublishedKeys() = %v, want empty", got)
		}
	})

	t.Run("handles anyOf alternatives and count mismatches", func(t *testing.T) {
		t.Parallel()
		anyOfSchema := map[string]any{
			"anyOf": []any{
				map[string]any{"properties": map[string]any{"kind": map[string]any{}, "code": map[string]any{}}},
				map[string]any{"properties": map[string]any{"kind": map[string]any{}}},
			},
		}
		got := UnpublishedKeys(t, anyOfSchema, reflect.TypeFor[p23AltA](), reflect.TypeFor[p23AltB]())
		if !slices.Equal(got, []string{"detail"}) {
			t.Fatalf("UnpublishedKeys(anyOf) = %v, want [detail]", got)
		}

		mismatch := UnpublishedKeys(t, anyOfSchema, reflect.TypeFor[p23AltA]())
		if len(mismatch) != 1 || !strings.Contains(mismatch[0], "different number of types") {
			t.Fatalf("UnpublishedKeys(anyOf mismatch) = %v", mismatch)
		}

		nonAnyOfMulti := UnpublishedKeys(t, map[string]any{"properties": map[string]any{}}, reflect.TypeFor[p23AltA](), reflect.TypeFor[p23AltB]())
		if len(nonAnyOfMulti) != 1 || !strings.Contains(nonAnyOfMulti[0], "not anyOf") {
			t.Fatalf("UnpublishedKeys(non-anyOf multi) = %v", nonAnyOfMulti)
		}
	})
}

func TestRequiredP23(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		schema map[string]any
		want   []string
	}{
		{name: "nil schema", schema: nil, want: nil},
		{name: "[]string sorted", schema: map[string]any{"required": []string{"zeta", "alpha", "mid"}}, want: []string{"alpha", "mid", "zeta"}},
		{name: "[]any ignores non-strings and sorts", schema: map[string]any{"required": []any{"b", 42, "a", true}}, want: []string{"a", "b"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := Required(tc.schema); !slices.Equal(got, tc.want) {
				t.Fatalf("Required() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCheckOperationsP23(t *testing.T) {
	t.Parallel()

	docs := map[string]api.ModuleOperationDocumentation{
		"GET /items": {
			Responses: map[string]any{
				"200": p23JSONResponse(map[string]any{
					"properties": map[string]any{
						"id":    map[string]any{"type": "string"},
						"label": map[string]any{"type": "string"},
					},
				}),
			},
		},
		"DELETE /items/{id}": {
			Responses: map[string]any{
				"204": map[string]any{"description": "deleted"},
			},
		},
	}

	CheckOperations(t, func(method, pattern string) (api.ModuleOperationDocumentation, bool) {
		doc, ok := docs[method+" "+pattern]
		return doc, ok
	}, []Operation{
		{
			Method:  "GET",
			Pattern: "/items",
			Bodies:  map[string][]reflect.Type{"200": {reflect.TypeFor[p23SampleItem]()}},
		},
		{
			Method:  "DELETE",
			Pattern: "/items/{id}",
			Bodies:  map[string][]reflect.Type{"204": nil},
		},
	})
}
