// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package oastest

import (
	"encoding/json"
	"io"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
)

type sampleRow struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
}

type samplePage struct {
	Items []sampleRow `json:"items"`
	Total int         `json:"total"`
	Next  *string     `json:"next,omitempty"`
}

type sampleAllKinds struct {
	Str      string          `json:"str"`
	Flag     bool            `json:"flag"`
	Num      int64           `json:"num"`
	UNum     uint32          `json:"unum"`
	Flt      float64         `json:"flt"`
	When     time.Time       `json:"when"`
	Raw      json.RawMessage `json:"raw"`
	Bytes    []byte          `json:"bytes"`
	Arr      [2]int          `json:"arr"`
	Dict     map[string]int  `json:"dict"`
	Ptr      *string         `json:"ptr"`
	Any      any             `json:"any"`
	NonEmpty io.Reader       `json:"-"`
	hidden   string
}

type recursiveNode struct {
	Name string         `json:"name"`
	Next *recursiveNode `json:"next,omitempty"`
}

type altA struct {
	Kind  string `json:"kind"`
	Value int    `json:"value"`
}

type altB struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

func jsonSchemaResp(schema map[string]any) map[string]any {
	return map[string]any{
		"description": "ok",
		"content": map[string]any{
			"application/json": map[string]any{
				"schema": schema,
			},
		},
	}
}

func TestPopulatedCoversAllKindsAndStopsAtDepthLimit(t *testing.T) {
	v := Populated(reflect.TypeFor[sampleAllKinds]()).Interface().(sampleAllKinds)

	if v.Str != "x" {
		t.Errorf("Str = %q, want %q", v.Str, "x")
	}
	if !v.Flag {
		t.Error("Flag = false, want true")
	}
	if v.Num != 1 || v.UNum != 1 || v.Flt != 1 {
		t.Errorf("numbers = (%d, %d, %v), want (1, 1, 1)", v.Num, v.UNum, v.Flt)
	}
	if !v.When.Equal(populatedTime) {
		t.Errorf("When = %v, want %v", v.When, populatedTime)
	}
	if string(v.Raw) != `"x"` {
		t.Errorf("Raw = %q, want %q", string(v.Raw), `"x"`)
	}
	if string(v.Bytes) != `"x"` {
		t.Errorf("Bytes = %q, want %q", string(v.Bytes), `"x"`)
	}
	if v.Arr != [2]int{1, 1} {
		t.Errorf("Arr = %v, want [1 1]", v.Arr)
	}
	if v.Dict["x"] != 1 {
		t.Errorf("Dict = %v, want map[x:1]", v.Dict)
	}
	if v.Ptr == nil || *v.Ptr != "x" {
		t.Errorf("Ptr = %v, want pointer to \"x\"", v.Ptr)
	}
	if v.Any != "x" {
		t.Errorf("Any = %v, want \"x\"", v.Any)
	}
	if v.NonEmpty != nil {
		t.Errorf("NonEmpty interface = %v, want nil", v.NonEmpty)
	}
	if v.hidden != "" {
		t.Errorf("unexported field hidden = %q, want empty", v.hidden)
	}

	// Ensure populated struct with json.RawMessage marshals cleanly as JSON.
	if _, err := json.Marshal(v); err != nil {
		t.Fatalf("json.Marshal(Populated(sampleAllKinds)): %v", err)
	}

	// Recursive types must terminate without overflowing the stack.
	rec := Populated(reflect.TypeFor[recursiveNode]()).Interface().(recursiveNode)
	if rec.Name != "x" || rec.Next == nil {
		t.Fatalf("recursive Populated did not populate root: %+v", rec)
	}
	depth := 0
	for cur := rec.Next; cur != nil; cur = cur.Next {
		depth++
		if depth > populatedDepth+2 {
			t.Fatalf("recursive Populated exceeded expected depth bound %d", populatedDepth)
		}
	}
}

func TestWrittenKeysAlwaysWrittenKeysAndWrittenRowKeys(t *testing.T) {
	pageType := reflect.TypeFor[samplePage]()

	gotWritten := WrittenKeys(t, pageType)
	wantWritten := []string{"items", "next", "total"}
	if !slices.Equal(gotWritten, wantWritten) {
		t.Errorf("WrittenKeys = %v, want %v", gotWritten, wantWritten)
	}

	gotAlways := AlwaysWrittenKeys(t, pageType)
	wantAlways := []string{"items", "total"}
	if !slices.Equal(gotAlways, wantAlways) {
		t.Errorf("AlwaysWrittenKeys = %v, want %v", gotAlways, wantAlways)
	}

	gotRow := WrittenRowKeys(t, pageType)
	wantRow := []string{"id", "label"}
	if !slices.Equal(gotRow, wantRow) {
		t.Errorf("WrittenRowKeys = %v, want %v", gotRow, wantRow)
	}
}

func TestSuccessStatuses(t *testing.T) {
	cases := []struct {
		name string
		doc  api.ModuleOperationDocumentation
		want []string
	}{
		{
			name: "nil responses defaults to 200",
			doc:  api.ModuleOperationDocumentation{},
			want: []string{"200"},
		},
		{
			name: "success responses sorted and filtered to 2xx",
			doc: api.ModuleOperationDocumentation{
				SuccessResponses: map[string]any{
					"204": map[string]any{},
					"200": map[string]any{},
					"400": map[string]any{},
					"201": map[string]any{},
				},
			},
			want: []string{"200", "201", "204"},
		},
		{
			name: "Responses takes precedence over SuccessResponses",
			doc: api.ModuleOperationDocumentation{
				SuccessResponses: map[string]any{
					"200": map[string]any{},
				},
				Responses: map[string]any{
					"202": map[string]any{},
					"404": map[string]any{},
				},
			},
			want: []string{"202"},
		},
		{
			name: "no 2xx statuses returns empty",
			doc: api.ModuleOperationDocumentation{
				Responses: map[string]any{
					"400": map[string]any{},
					"500": map[string]any{},
				},
			},
			want: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SuccessStatuses(tc.doc)
			if !slices.Equal(got, tc.want) {
				t.Errorf("SuccessStatuses = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBody(t *testing.T) {
	schema200 := map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}}
	schema201 := map[string]any{"type": "object", "properties": map[string]any{"created": map[string]any{"type": "boolean"}}}

	t.Run("nil doc falls back to generic 200 schema", func(t *testing.T) {
		got := Body(api.ModuleOperationDocumentation{}, "200")
		if got == nil {
			t.Fatal("Body(empty, \"200\") = nil, want generic schema")
		}
		if HasContent(got) {
			t.Errorf("generic 200 schema unexpectedly has content: %v", got)
		}
		if got201 := Body(api.ModuleOperationDocumentation{}, "201"); got201 != nil {
			t.Errorf("Body(empty, \"201\") = %v, want nil", got201)
		}
	})

	t.Run("reads from SuccessResponses", func(t *testing.T) {
		doc := api.ModuleOperationDocumentation{
			SuccessResponses: map[string]any{
				"200": jsonSchemaResp(schema200),
				"204": map[string]any{"description": "no content"},
			},
		}
		if got := Body(doc, "200"); got == nil || !HasContent(got) {
			t.Errorf("Body(200) = %v, want populated schema", got)
		}
		if got := Body(doc, "204"); got != nil {
			t.Errorf("Body(204) = %v, want nil", got)
		}
	})

	t.Run("Responses takes precedence over SuccessResponses", func(t *testing.T) {
		doc := api.ModuleOperationDocumentation{
			SuccessResponses: map[string]any{
				"201": jsonSchemaResp(schema200),
			},
			Responses: map[string]any{
				"201": jsonSchemaResp(schema201),
			},
		}
		got := Body(doc, "201")
		props, _ := got["properties"].(map[string]any)
		if _, ok := props["created"]; !ok {
			t.Errorf("Body(201) = %v, want schema201 with \"created\" property", got)
		}
	})
}

func TestHasContent(t *testing.T) {
	populated := map[string]any{"properties": map[string]any{"id": map[string]any{"type": "string"}}}
	empty := map[string]any{"type": "object"}

	cases := []struct {
		name   string
		schema map[string]any
		want   bool
	}{
		{name: "nil schema", schema: nil, want: false},
		{name: "empty object", schema: empty, want: false},
		{name: "empty properties map", schema: map[string]any{"properties": map[string]any{}}, want: false},
		{name: "object with properties", schema: populated, want: true},
		{name: "anyOf all populated", schema: map[string]any{"anyOf": []any{populated, populated}}, want: true},
		{name: "anyOf one empty", schema: map[string]any{"anyOf": []any{populated, empty}}, want: false},
		{name: "anyOf empty slice", schema: map[string]any{"anyOf": []any{}}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasContent(tc.schema); got != tc.want {
				t.Errorf("HasContent = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestUnpublishedKeys(t *testing.T) {
	pageSchemaFull := map[string]any{
		"properties": map[string]any{
			"items": map[string]any{
				"type": "array",
				"items": map[string]any{
					"properties": map[string]any{
						"id":    map[string]any{"type": "string"},
						"label": map[string]any{"type": "string"},
					},
				},
			},
			"next":  map[string]any{"type": "string"},
			"total": map[string]any{"type": "integer"},
		},
	}

	t.Run("all top-level and row keys published", func(t *testing.T) {
		got := UnpublishedKeys(t, pageSchemaFull, reflect.TypeFor[samplePage]())
		if len(got) != 0 {
			t.Errorf("UnpublishedKeys = %v, want empty", got)
		}
	})

	t.Run("detects missing top-level and nested row keys", func(t *testing.T) {
		partial := map[string]any{
			"properties": map[string]any{
				"items": map[string]any{
					"type": "array",
					"items": map[string]any{
						"properties": map[string]any{
							"id": map[string]any{"type": "string"},
						},
					},
				},
				"total": map[string]any{"type": "integer"},
			},
		}
		got := UnpublishedKeys(t, partial, reflect.TypeFor[samplePage]())
		want := []string{"items[].label", "next"}
		if !slices.Equal(got, want) {
			t.Errorf("UnpublishedKeys = %v, want %v", got, want)
		}
	})

	t.Run("anyOf checks each alternative in order", func(t *testing.T) {
		anyOfSchema := map[string]any{
			"anyOf": []any{
				map[string]any{"properties": map[string]any{"kind": map[string]any{}, "value": map[string]any{}}},
				map[string]any{"properties": map[string]any{"kind": map[string]any{}, "reason": map[string]any{}}},
			},
		}
		if got := UnpublishedKeys(t, anyOfSchema, reflect.TypeFor[altA](), reflect.TypeFor[altB]()); len(got) != 0 {
			t.Errorf("UnpublishedKeys(matching anyOf) = %v, want empty", got)
		}
		if got := UnpublishedKeys(t, anyOfSchema, reflect.TypeFor[altA]()); len(got) == 0 {
			t.Error("UnpublishedKeys(mismatched anyOf count) = empty, want mismatch diagnostic")
		}
	})

	t.Run("non-anyOf with multiple types reports mismatch", func(t *testing.T) {
		got := UnpublishedKeys(t, pageSchemaFull, reflect.TypeFor[altA](), reflect.TypeFor[altB]())
		if len(got) == 0 {
			t.Error("UnpublishedKeys(non-anyOf, 2 types) = empty, want diagnostic")
		}
	})
}

func TestCheckOperations(t *testing.T) {
	docs := map[string]api.ModuleOperationDocumentation{
		"GET /items": {
			SuccessResponses: map[string]any{
				"200": jsonSchemaResp(map[string]any{
					"properties": map[string]any{
						"items": map[string]any{
							"items": map[string]any{
								"properties": map[string]any{
									"id":    map[string]any{},
									"label": map[string]any{},
								},
							},
						},
						"next":  map[string]any{},
						"total": map[string]any{},
					},
				}),
			},
		},
		"DELETE /items/{id}": {
			SuccessResponses: map[string]any{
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
			Bodies:  map[string][]reflect.Type{"200": {reflect.TypeFor[samplePage]()}},
		},
		{
			Method:  "DELETE",
			Pattern: "/items/{id}",
			Bodies:  map[string][]reflect.Type{"204": nil},
		},
	})
}

func TestRequired(t *testing.T) {
	cases := []struct {
		name   string
		schema map[string]any
		want   []string
	}{
		{
			name:   "missing required",
			schema: map[string]any{},
			want:   nil,
		},
		{
			name:   "string slice sorted",
			schema: map[string]any{"required": []string{"total", "items"}},
			want:   []string{"items", "total"},
		},
		{
			name:   "any slice sorted and ignores non-strings",
			schema: map[string]any{"required": []any{"z", 42, "a"}},
			want:   []string{"a", "z"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Required(tc.schema)
			if !slices.Equal(got, tc.want) {
				t.Errorf("Required = %v, want %v", got, tc.want)
			}
		})
	}
}
