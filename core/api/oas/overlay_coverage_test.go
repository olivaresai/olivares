// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package oas

import (
	"reflect"
	"slices"
	"testing"
)

func TestBuilders_Coverage(t *testing.T) {
	obj := Obj("a", 1, "b", "two")
	if obj["a"] != 1 || obj["b"] != "two" {
		t.Fatalf("Obj() = %#v", obj)
	}

	enum := Enum("one", "two")
	if !reflect.DeepEqual(enum, []any{"one", "two"}) {
		t.Fatalf("Enum() = %#v", enum)
	}

	p := Param("limit", "query", "max rows", false, Obj("type", "integer"))
	if p["name"] != "limit" || p["in"] != "query" || p["required"] != false {
		t.Fatalf("Param() = %#v", p)
	}

	resp := JSONResp("ok")
	if resp["description"] != "ok" {
		t.Fatalf("JSONResp() = %#v", resp)
	}
	content := resp["content"].(map[string]any)
	appJSON := content["application/json"].(map[string]any)
	if appJSON["schema"].(map[string]any)["type"] != "object" {
		t.Fatalf("JSONResp schema = %#v", appJSON["schema"])
	}

	stillNoContent := StillPublished("200", nil)
	if _, hasContent := stillNoContent["content"]; hasContent {
		t.Fatal("StillPublished with nil content should omit content key")
	}
	stillWithContent := StillPublished("200", Obj("application/json", Obj("schema", Obj("type", "object"))))
	if _, hasContent := stillWithContent["content"]; !hasContent {
		t.Fatal("StillPublished with content should include content key")
	}
}

func TestOverlayMergesPropertiesAndRequired_Coverage(t *testing.T) {
	derived := Obj(
		"type", "object",
		"properties", Obj(
			"id", Obj("type", "string"),
			"count", Obj("type", "integer"),
			"items", Obj("type", "array", "items", Obj("type", "string")),
			"custom", Obj(), // any-value schema
		),
		"required", []string{"id", "count"},
	)

	handwritten := Obj(
		"type", "object",
		"description", "enriched object",
		"additionalProperties", false,
		"properties", Obj(
			"count", Obj("type", "number", "minimum", 0), // number over integer is permitted
			"items", Obj("type", "array", "items", Obj("type", "string", "enum", Enum("a", "b"))),
			"custom", Obj("type", "string", "format", "date-time"),
		),
		"required", []any{"id", "count", "optional_field"},
	)

	out := Overlay(derived, handwritten)

	if out["description"] != "enriched object" || out["additionalProperties"] != false {
		t.Fatalf("top-level keys not overlaid: %#v", out)
	}

	props := out["properties"].(map[string]any)
	if props["id"].(map[string]any)["type"] != "string" {
		t.Fatalf("unmentioned derived property id lost: %#v", props["id"])
	}
	if props["count"].(map[string]any)["type"] != "number" || props["count"].(map[string]any)["minimum"] != 0 {
		t.Fatalf("count property not overlaid: %#v", props["count"])
	}
	itemSchema := props["items"].(map[string]any)["items"].(map[string]any)
	if !reflect.DeepEqual(itemSchema["enum"], []any{"a", "b"}) {
		t.Fatalf("array item schema not overlaid: %#v", itemSchema)
	}
	if props["custom"].(map[string]any)["format"] != "date-time" {
		t.Fatalf("any-value property not replaced by handwritten schema: %#v", props["custom"])
	}

	// Required list stays bound to what the derived type guarantees, preserving []any shape.
	req, ok := out["required"].([]any)
	if !ok || !reflect.DeepEqual(req, []any{"count", "id"}) {
		t.Fatalf("required = %#v, want [count id]", out["required"])
	}
}

func TestOverlayRequiredOnUntypedAndEmpty_Coverage(t *testing.T) {
	// Over a derived schema without properties, handwritten required stands.
	out := Overlay(Obj("type", "object"), Obj("required", []string{"b", "a", "a"}))
	got, ok := out["required"].([]string)
	if !ok || !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("required on untyped = %#v, want [a b]", out["required"])
	}

	// When derived has properties but no required fields, required is deleted.
	outEmpty := Overlay(
		Obj("type", "object", "properties", Obj("x", Obj("type", "string"))),
		Obj("required", []string{"x"}),
	)
	if _, exists := outEmpty["required"]; exists {
		t.Fatalf("expected required to be deleted, got %#v", outEmpty["required"])
	}
}

func TestOverlayNullableAlternatives_Coverage(t *testing.T) {
	// Handwritten nullable over non-null derived is looser and allowed.
	derived := Obj(
		"type", "object",
		"properties", Obj("note", Obj("type", "string")),
	)
	handwritten := Obj(
		"type", "object",
		"properties", Obj(
			"note", Obj("anyOf", []any{
				Obj("type", "string", "maxLength", 100),
				Obj("type", "null"),
			}),
		),
	)
	out := Overlay(derived, handwritten)
	note := out["properties"].(map[string]any)["note"].(map[string]any)
	alts := note["anyOf"].([]any)
	if len(alts) != 2 {
		t.Fatalf("anyOf len = %d, want 2", len(alts))
	}
	if alts[0].(map[string]any)["maxLength"] != 100 || alts[1].(map[string]any)["type"] != "null" {
		t.Fatalf("unexpected overlaid anyOf: %#v", alts)
	}
}

func TestOverlayPanicsOnContradictions_Coverage(t *testing.T) {
	cases := []struct {
		name        string
		derived     map[string]any
		handwritten map[string]any
	}{
		{
			name:        "mismatched scalar types",
			derived:     Obj("type", "string"),
			handwritten: Obj("type", "integer"),
		},
		{
			name: "forbidding null on nullable derived property",
			derived: Obj(
				"type", "object",
				"properties", Obj("v", Obj("anyOf", []any{Obj("type", "string"), Obj("type", "null")})),
			),
			handwritten: Obj(
				"type", "object",
				"properties", Obj("v", Obj("type", "string")),
			),
		},
		{
			name: "different number of anyOf shapes",
			derived: Obj(
				"type", "object",
				"properties", Obj("v", Obj("anyOf", []any{Obj("type", "string"), Obj("type", "integer")})),
			),
			handwritten: Obj(
				"type", "object",
				"properties", Obj("v", Obj("anyOf", []any{Obj("type", "string")})),
			),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("expected Overlay to panic on contradiction")
				}
			}()
			Overlay(tc.derived, tc.handwritten)
		})
	}
}

func TestInternalHelpers_Coverage(t *testing.T) {
	if !isAnyValue(Obj("description", "free-form")) {
		t.Fatal("schema with only description should be any-value")
	}
	if isAnyValue(Obj("type", "string")) {
		t.Fatal("typed schema should not be any-value")
	}
	if got := requiredNames([]any{"z", 123, "a", "z"}); !slices.Equal(got, []string{"a", "z"}) {
		t.Fatalf("requiredNames() = %#v, want [a z]", got)
	}
	shapes, null, anyOf := alternatives(Obj("type", "null"))
	if len(shapes) != 1 || !null || anyOf {
		t.Fatalf("alternatives(null) = (%d, %v, %v)", len(shapes), null, anyOf)
	}
}
