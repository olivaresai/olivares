// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package oas

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

type p19JSONMarshaler struct {
	Raw string
}

func (p19JSONMarshaler) MarshalJSON() ([]byte, error) {
	return []byte(`"custom"`), nil
}

type p19TextMarshaler struct {
	Val string
}

func (p19TextMarshaler) MarshalText() ([]byte, error) {
	return []byte("text"), nil
}

type p19RecursiveNode struct {
	Name  string            `json:"name"`
	Child *p19RecursiveNode `json:"child,omitempty"`
}

type p19EmbeddedBase struct {
	ID    string `json:"id"`
	Extra int    `json:"extra,omitempty"`
}

type p19EmbeddedPtr struct {
	Note string `json:"note"`
}

type p19ClashA struct {
	Dup string
}

type p19ClashB struct {
	Dup string
}

type p19TaggedWinA struct {
	Field string `json:"Field"`
}

type p19TaggedWinB struct {
	Field string
}

func TestBuildersP19(t *testing.T) {
	t.Parallel()

	t.Run("Obj handles empty, pairs, and trailing odd key", func(t *testing.T) {
		t.Parallel()
		empty := Obj()
		if len(empty) != 0 {
			t.Fatalf("Obj() len = %d, want 0", len(empty))
		}
		got := Obj("a", 1, "b", "two", "dangling")
		want := map[string]any{"a": 1, "b": "two"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Obj(...) = %#v, want %#v", got, want)
		}
	})

	t.Run("Enum builds slice of any", func(t *testing.T) {
		t.Parallel()
		if got := Enum(); len(got) != 0 {
			t.Fatalf("Enum() len = %d, want 0", len(got))
		}
		got := Enum("alpha", "beta")
		want := []any{"alpha", "beta"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Enum(...) = %#v, want %#v", got, want)
		}
	})

	t.Run("Param, JSONResp, JSONRespSchema, StillPublished", func(t *testing.T) {
		t.Parallel()
		p := Param("id", "path", "resource id", true, Obj("type", "string"))
		if p["name"] != "id" || p["in"] != "path" || p["required"] != true {
			t.Fatalf("unexpected Param: %#v", p)
		}

		resp := JSONResp("ok")
		content, _ := resp["content"].(map[string]any)
		appJSON, _ := content["application/json"].(map[string]any)
		schema, _ := appJSON["schema"].(map[string]any)
		if resp["description"] != "ok" || schema["type"] != "object" {
			t.Fatalf("unexpected JSONResp: %#v", resp)
		}

		custom := JSONRespSchema("list", Obj("type", "array"))
		cContent, _ := custom["content"].(map[string]any)
		cApp, _ := cContent["application/json"].(map[string]any)
		cSchema, _ := cApp["schema"].(map[string]any)
		if cSchema["type"] != "array" {
			t.Fatalf("unexpected JSONRespSchema: %#v", custom)
		}

		spNil := StillPublished("200", nil)
		if _, hasContent := spNil["content"]; hasContent {
			t.Fatalf("StillPublished with nil content should omit content: %#v", spNil)
		}
		spBody := StillPublished("200", Obj("application/json", Obj()))
		if _, hasContent := spBody["content"]; !hasContent {
			t.Fatalf("StillPublished with non-nil content should include content: %#v", spBody)
		}
	})
}

func TestSchemaForPrimitivesAndCollectionsP19(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		typ  reflect.Type
		want map[string]any
	}{
		{"bool", reflect.TypeFor[bool](), Obj("type", "boolean")},
		{"int", reflect.TypeFor[int](), Obj("type", "integer", "format", "int64")},
		{"int64", reflect.TypeFor[int64](), Obj("type", "integer", "format", "int64")},
		{"uint", reflect.TypeFor[uint](), Obj("type", "integer", "format", "int64")},
		{"uint64", reflect.TypeFor[uint64](), Obj("type", "integer", "format", "int64")},
		{"uintptr", reflect.TypeFor[uintptr](), Obj("type", "integer", "format", "int64")},
		{"int8", reflect.TypeFor[int8](), Obj("type", "integer", "format", "int32")},
		{"int16", reflect.TypeFor[int16](), Obj("type", "integer", "format", "int32")},
		{"int32", reflect.TypeFor[int32](), Obj("type", "integer", "format", "int32")},
		{"uint8", reflect.TypeFor[uint8](), Obj("type", "integer", "format", "int32")},
		{"uint16", reflect.TypeFor[uint16](), Obj("type", "integer", "format", "int32")},
		{"uint32", reflect.TypeFor[uint32](), Obj("type", "integer", "format", "int32")},
		{"float32", reflect.TypeFor[float32](), Obj("type", "number")},
		{"float64", reflect.TypeFor[float64](), Obj("type", "number")},
		{"string", reflect.TypeFor[string](), Obj("type", "string")},
		{"bytes", reflect.TypeFor[[]byte](), Obj("type", "string", "format", "byte")},
		{"time", reflect.TypeFor[time.Time](), Obj("type", "string", "format", "date-time")},
		{"ptr_string", reflect.TypeFor[*string](), Obj("type", "string")},
		{"slice_int32", reflect.TypeFor[[]int32](), Obj("type", "array", "items", Obj("type", "integer", "format", "int32"))},
		{"array_bool", reflect.TypeFor[[2]bool](), Obj("type", "array", "items", Obj("type", "boolean"))},
		{"map_string", reflect.TypeFor[map[string]float64](), Obj("type", "object", "additionalProperties", Obj("type", "number"))},
		{"json_raw", reflect.TypeFor[json.RawMessage](), Obj()},
		{"custom_json_marshaler", reflect.TypeFor[p19JSONMarshaler](), Obj()},
		{"custom_text_marshaler", reflect.TypeFor[p19TextMarshaler](), Obj("type", "string")},
		{"any_interface", reflect.TypeFor[any](), Obj()},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := SchemaOf(tc.typ)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("SchemaOf(%s) = %#v, want %#v", tc.typ, got, tc.want)
			}
		})
	}
}

func TestSchemaForStructTagRulesP19(t *testing.T) {
	t.Parallel()

	type sample struct {
		p19EmbeddedBase
		*p19EmbeddedPtr
		p19ClashA
		p19ClashB
		p19TaggedWinA
		p19TaggedWinB
		unexported int     //nolint:unused // intentional unexported field for reflection test
		Skipped    string  `json:"-"`
		QuotedNum  int64   `json:"quoted_num,string"`
		OmitZero   string  `json:"omit_zero,omitzero"`
		Nullable   *string `json:"nullable"`
		OptPtr     *string `json:"opt_ptr,omitempty"`
		BadTag     string  `json:"bad\"tag"` //nolint:staticcheck // intentional malformed json tag test
	}

	got := SchemaFor[sample]()
	props, ok := got["properties"].(map[string]any)
	if !ok {
		t.Fatalf("properties missing: %#v", got)
	}

	for _, forbidden := range []string{"unexported", "Skipped", "Dup"} {
		if _, exists := props[forbidden]; exists {
			t.Fatalf("unexpected property %q in %#v", forbidden, props)
		}
	}
	if !reflect.DeepEqual(props["quoted_num"], Obj("type", "string")) {
		t.Fatalf("quoted_num = %#v, want string", props["quoted_num"])
	}
	wantNullable := Obj("anyOf", []any{Obj("type", "string"), Obj("type", "null")})
	if !reflect.DeepEqual(props["nullable"], wantNullable) {
		t.Fatalf("nullable = %#v, want %#v", props["nullable"], wantNullable)
	}
	if !reflect.DeepEqual(props["opt_ptr"], Obj("type", "string")) {
		t.Fatalf("opt_ptr = %#v, want non-nullable string", props["opt_ptr"])
	}
	if _, ok := props["BadTag"]; !ok {
		t.Fatalf("invalid json tag should fall back to Go field name BadTag: %#v", props)
	}
	if _, ok := props["note"]; !ok {
		t.Fatalf("embedded pointer field note should be present: %#v", props)
	}
	if _, ok := props["Field"]; !ok {
		t.Fatalf("tagged embedded field should beat untagged at same depth: %#v", props)
	}

	req, _ := got["required"].([]string)
	wantReq := []string{"BadTag", "Field", "id", "nullable", "quoted_num"}
	if !reflect.DeepEqual(req, wantReq) {
		t.Fatalf("required = %#v, want %#v", req, wantReq)
	}
}

func TestSchemaForRecursiveStructP19(t *testing.T) {
	t.Parallel()

	got := SchemaFor[p19RecursiveNode]()
	props, _ := got["properties"].(map[string]any)
	child, _ := props["child"].(map[string]any)
	if !reflect.DeepEqual(child, Obj("type", "object")) {
		t.Fatalf("recursive child schema = %#v, want open object", child)
	}
}

func TestOverlayMergingAndRequiredP19(t *testing.T) {
	t.Parallel()

	t.Run("merges properties, items, anyOf, and respects derived required", func(t *testing.T) {
		t.Parallel()
		derived := Obj(
			"type", "object",
			"properties", Obj(
				"count", Obj("type", "integer", "format", "int64"),
				"status", Obj("type", "string"),
				"tags", Obj("type", "array", "items", Obj("type", "string")),
				"opt", Obj("type", "string"),
				"meta", Obj(),
			),
			"required", []string{"count", "status"},
		)
		hand := Obj(
			"type", "object",
			"additionalProperties", false,
			"properties", Obj(
				"count", Obj("type", "number", "minimum", 0),
				"status", Obj("anyOf", []any{Obj("type", "string", "enum", Enum("ok", "err")), Obj("type", "null")}),
				"tags", Obj("type", "array", "items", Obj("type", "string", "minLength", 1)),
				"meta", Obj("type", "object", "description", "freeform"),
			),
			"required", []any{"count", "opt", "status"},
		)

		got := Overlay(derived, hand)
		if got["additionalProperties"] != false {
			t.Fatalf("additionalProperties not preserved: %#v", got)
		}
		if !reflect.DeepEqual(got["required"], []any{"count", "status"}) {
			t.Fatalf("required = %#v, want derived required as []any", got["required"])
		}
		props := got["properties"].(map[string]any)
		if props["opt"] == nil {
			t.Fatalf("unmentioned derived property opt was lost")
		}
		tags := props["tags"].(map[string]any)
		items := tags["items"].(map[string]any)
		if items["minLength"] != 1 {
			t.Fatalf("array items not overlaid: %#v", tags)
		}
		meta := props["meta"].(map[string]any)
		if meta["description"] != "freeform" {
			t.Fatalf("any-value derived property not replaced by handwritten: %#v", meta)
		}
	})

	t.Run("nil derived and untyped derived keep handwritten required", func(t *testing.T) {
		t.Parallel()
		got := Overlay(nil, Obj("type", "object", "required", []string{"b", "a", "a"}))
		if !reflect.DeepEqual(got["required"], []string{"a", "b"}) {
			t.Fatalf("required = %#v, want [a b]", got["required"])
		}
	})

	t.Run("empty derived required deletes required key", func(t *testing.T) {
		t.Parallel()
		derived := Obj("type", "object", "properties", Obj("x", Obj("type", "string")))
		got := Overlay(derived, Obj("type", "object", "required", []string{"x"}))
		if _, exists := got["required"]; exists {
			t.Fatalf("expected required to be deleted when derived has none: %#v", got)
		}
	})
}

func TestOverlayContradictionPanicsP19(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		derived map[string]any
		hand    map[string]any
	}{
		{
			name:    "mismatched top-level type",
			derived: Obj("type", "string"),
			hand:    Obj("type", "integer"),
		},
		{
			name:    "forbids null on nullable derived property",
			derived: Obj("type", "object", "properties", Obj("a", Obj("anyOf", []any{Obj("type", "string"), Obj("type", "null")}))),
			hand:    Obj("type", "object", "properties", Obj("a", Obj("type", "string"))),
		},
		{
			name:    "mismatched anyOf shape count",
			derived: Obj("type", "object", "properties", Obj("a", Obj("anyOf", []any{Obj("type", "string"), Obj("type", "integer")}))),
			hand:    Obj("type", "object", "properties", Obj("a", Obj("anyOf", []any{Obj("type", "string")}))),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			defer func() {
				if r := recover(); r == nil {
					t.Fatalf("expected panic for %s, got none", tc.name)
				}
			}()
			_ = Overlay(tc.derived, tc.hand)
		})
	}
}

func TestInternalHelpersP19(t *testing.T) {
	t.Parallel()

	if validTagName("") || validTagName("bad,name") || validTagName("bad\"quote") {
		t.Fatal("validTagName accepted invalid tag")
	}
	if !validTagName("valid_name-1.0") {
		t.Fatal("validTagName rejected valid tag")
	}

	if got := requiredNames([]any{"z", 42, "a", "z"}); !reflect.DeepEqual(got, []string{"a", "z"}) {
		t.Fatalf("requiredNames = %#v, want [a z]", got)
	}
	if !isAnyValue(Obj("description", "open")) {
		t.Fatal("expected schema without type/anyOf/properties/items to be any value")
	}
	if isAnyValue(Obj("type", "string")) {
		t.Fatal("typed schema should not be any value")
	}

	shapes, null, isAnyOf := alternatives(Obj("type", "null"))
	if len(shapes) != 1 || !null || isAnyOf {
		t.Fatalf("alternatives(null) = (%d, %v, %v), want (1, true, false)", len(shapes), null, isAnyOf)
	}
}
